package hospital

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	WorkflowDoctorFee    = "doctor_fee"
	WorkflowMixedVAT     = "mixed_vat"
	WorkflowDispense     = "dispense"
	WorkflowLongstay     = "longstay"
	WorkflowAmortise     = "amortise"
	WorkflowVoidAmortise = "void_amortisation"
	maxWorkflowRecords   = 10_000
)

var (
	ErrWorkflowConflict = errors.New("hospital: this record is already saved")
	ErrWorkflowNotFound = errors.New("hospital: referenced record does not exist")
	ErrWorkflowInput    = errors.New("hospital: invalid record setup or posting date")
	ErrPrepaidBalance   = errors.New("hospital: prepaid balance cannot cover this period")
)

func WorkflowSite(kind, branch string) string {
	switch kind {
	case WorkflowMixedVAT:
		return branch
	case WorkflowLongstay, WorkflowAmortise, WorkflowVoidAmortise:
		return "LONGSTAY"
	}
	return ""
}

type WorkflowRecord struct {
	Site        string        `json:"site_code,omitempty"`
	Ref         string        `json:"ref"`
	Kind        string        `json:"kind"`
	Period      string        `json:"period,omitempty"`
	Status      string        `json:"status,omitempty"`
	TotalSatang int64         `json:"total_satang"`
	TaxSatang   int64         `json:"tax_satang"`
	Picks       []Pick        `json:"picks,omitempty"`
	Journal     *JournalEntry `json:"journal,omitempty"`
	Details     any           `json:"details,omitempty"`
}

type workflowBook struct {
	mu         sync.Mutex
	records    []WorkflowRecord
	seen       map[[2]string]bool
	agreements map[string]longstayAgreement
	feePeriods map[[2]string]bool
}

type longstayAgreement struct {
	Contract LongstayContract
	Received string
	Balance  int64
}

func newWorkflowBook() workflowBook {
	return workflowBook{
		seen: make(map[[2]string]bool), agreements: make(map[string]longstayAgreement), feePeriods: make(map[[2]string]bool),
	}
}

func (b *Book) workflowRecords() []WorkflowRecord {
	b.workflows.mu.Lock()
	defer b.workflows.mu.Unlock()
	records := b.workflows.records
	out := slices.Clone(records[max(0, len(records)-100):])
	for i := range out {
		out[i].Details = nil
	}
	slices.Reverse(out)
	return out
}

func decodeWorkflow[T any](payload []byte) (T, error) {
	var req T
	d := json.NewDecoder(bytes.NewReader(payload))
	d.DisallowUnknownFields()
	if len(payload) == 0 || payload[0] != '{' || d.Decode(&req) != nil {
		return req, ErrWorkflowInput
	}
	return req, nil
}

func (b *Book) RecordWorkflow(kind string, payload []byte, now time.Time) (WorkflowRecord, error) {
	state := &b.workflows
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.records) >= maxWorkflowRecords {
		return WorkflowRecord{}, ErrLedgerFull
	}
	record, err := b.applyWorkflow(kind, payload, now)
	if err != nil {
		return WorkflowRecord{}, err
	}
	record.Kind = kind
	state.records = append(state.records, record)
	state.seen[[2]string{kind, record.Ref}] = true
	return record, nil
}

func (b *Book) requireNew(kind, ref string) error {
	if b.workflows.seen[[2]string{kind, ref}] {
		return ErrWorkflowConflict
	}
	return nil
}

func (b *Book) applyWorkflow(kind string, payload []byte, now time.Time) (WorkflowRecord, error) {
	switch kind {
	case WorkflowDoctorFee:
		req, err := decodeWorkflow[struct {
			Ref   string    `json:"ref"`
			Input DFRequest `json:"input"`
		}](payload)
		if err != nil || !refPattern.MatchString(req.Ref) || !validWorkflowPeriod(req.Input.Period) {
			return WorkflowRecord{}, ErrWorkflowInput
		}
		if err := b.requireNew(kind, req.Ref); err != nil {
			return WorkflowRecord{}, err
		}
		result, err := CalculateDF(req.Input)
		if err != nil {
			return WorkflowRecord{}, err
		}
		var gross, withholding int64
		for _, doctor := range result.Doctors {
			if b.workflows.feePeriods[[2]string{result.Period, doctor.DoctorRef}] {
				return WorkflowRecord{}, ErrWorkflowConflict
			}
			gross += doctor.PayableGrossSatang
			withholding += doctor.WHTSatang
		}
		for _, doctor := range result.Doctors {
			b.workflows.feePeriods[[2]string{result.Period, doctor.DoctorRef}] = true
		}
		return WorkflowRecord{
			Ref: req.Ref, Period: result.Period, Status: "statement_saved", Details: result,
			TotalSatang: gross, TaxSatang: withholding,
		}, nil
	case WorkflowMixedVAT:
		req, err := decodeWorkflow[struct {
			Branch string     `json:"branch"`
			Period string     `json:"period"`
			Input  VATRequest `json:"input"`
		}](payload)
		if err != nil || len(req.Branch) != 5 || strings.Trim(req.Branch, "0123456789") != "" || !validWorkflowPeriod(req.Period) {
			return WorkflowRecord{}, ErrWorkflowInput
		}
		ref := req.Branch + ":" + req.Period
		if err := b.requireNew(kind, ref); err != nil {
			return WorkflowRecord{}, err
		}
		result, err := ApportionVAT(req.Input)
		if err != nil {
			return WorkflowRecord{}, err
		}
		return WorkflowRecord{Site: req.Branch, Ref: ref, Period: req.Period, Status: result.Rule, Details: result,
			TotalSatang: result.CommonInputSatang, TaxSatang: result.ClaimableInputVATSatang}, nil
	case WorkflowDispense:
		req, err := decodeWorkflow[struct {
			Ref  string `json:"ref"`
			Drug string `json:"drug_code"`
			Qty  int64  `json:"qty_base"`
		}](payload)
		if err != nil || !refPattern.MatchString(req.Ref) || !ValidDrugCode(req.Drug) {
			return WorkflowRecord{}, ErrWorkflowInput
		}
		if err := b.requireNew(kind, req.Ref); err != nil {
			return WorkflowRecord{}, err
		}
		if b.stock == nil {
			return WorkflowRecord{}, ErrInsufficientStock
		}
		picks, err := b.stock.Issue(req.Drug, req.Qty, req.Ref, BusinessDate(now))
		return WorkflowRecord{Ref: req.Ref, Status: "dispensed", Picks: picks}, err
	case WorkflowLongstay:
		return b.registerLongstay(payload, now)
	case WorkflowAmortise, WorkflowVoidAmortise:
		return b.postLongstay(kind, payload, now)
	default:
		return WorkflowRecord{}, ErrWorkflowInput
	}
}

func validWorkflowPeriod(period string) bool {
	day, err := time.Parse("2006-01", period)
	return err == nil && day.Year() >= 2000 && day.Year() <= 2099
}

func (b *Book) registerLongstay(payload []byte, now time.Time) (WorkflowRecord, error) {
	req, err := decodeWorkflow[struct {
		Contract LongstayContract `json:"contract"`
		Received string           `json:"received"`
		Prepaid  int64            `json:"prepaid_satang"`
	}](payload)
	c := req.Contract
	if err != nil || !refPattern.MatchString(c.ContractRef) || !refPattern.MatchString(c.UnitRef) || !refPattern.MatchString(c.PackageCode) ||
		req.Prepaid <= 0 || checkAmount(req.Prepaid) != nil || req.Received > BusinessDate(now) {
		return WorkflowRecord{}, ErrWorkflowInput
	}
	if _, err := parseISODate(req.Received); err != nil || !validWorkflowPeriod(req.Received[:7]) {
		return WorkflowRecord{}, ErrWorkflowInput
	}
	if _, err := parseISODate(c.Start); err != nil || !validWorkflowPeriod(c.Start[:7]) {
		return WorkflowRecord{}, ErrWorkflowInput
	}
	if err := b.requireNew(WorkflowLongstay, c.ContractRef); err != nil {
		return WorkflowRecord{}, err
	}
	if _, err := BillLongstay([]LongstayContract{c}, c.Start[:7], 1); err != nil {
		return WorkflowRecord{}, err
	}
	for _, agreement := range b.workflows.agreements {
		other := agreement.Contract
		if c.UnitRef == other.UnitRef && (c.End == "" || other.Start <= c.End) && (other.End == "" || c.Start <= other.End) {
			return WorkflowRecord{}, ErrLongstayOverlap
		}
	}
	entry, err := b.postLongstayJournal("LS-PREPAY:"+c.ContractRef, req.Received, req.Prepaid, []JournalLine{
		{Account: AcctBank, AccountName: accountNames[AcctBank], DebitSatang: req.Prepaid},
		{Account: AcctUnearnedLongstay, AccountName: accountNames[AcctUnearnedLongstay], CreditSatang: req.Prepaid},
	})
	if err != nil {
		return WorkflowRecord{}, err
	}
	b.workflows.agreements[c.ContractRef] = longstayAgreement{Contract: c, Received: req.Received, Balance: req.Prepaid}
	return WorkflowRecord{Ref: c.ContractRef, Status: "prepaid", TotalSatang: req.Prepaid, Journal: &entry, Details: c}, nil
}

func (b *Book) postLongstay(kind string, payload []byte, now time.Time) (WorkflowRecord, error) {
	req, err := decodeWorkflow[struct {
		ContractRef string `json:"contract_ref"`
		Period      string `json:"period"`
	}](payload)
	if err != nil || !validWorkflowPeriod(req.Period) {
		return WorkflowRecord{}, ErrWorkflowInput
	}
	ref := req.ContractRef + ":" + req.Period
	if err := b.requireNew(kind, ref); err != nil {
		return WorkflowRecord{}, err
	}
	agreement, exists := b.workflows.agreements[req.ContractRef]
	if !exists {
		return WorkflowRecord{}, ErrWorkflowNotFound
	}
	var record WorkflowRecord
	switch kind {
	case WorkflowAmortise:
		month, _ := time.Parse("2006-01", req.Period)
		date := month.AddDate(0, 1, -1).Format(time.DateOnly)
		if date >= BusinessDate(now) || date < agreement.Received {
			return WorkflowRecord{}, ErrWorkflowInput
		}
		run, err := BillLongstay([]LongstayContract{agreement.Contract}, req.Period, 1)
		if err != nil {
			return WorkflowRecord{}, err
		}
		if run.TotalSatang <= 0 || run.TotalSatang > agreement.Balance {
			return WorkflowRecord{}, ErrPrepaidBalance
		}
		lines := []JournalLine{
			{Account: AcctUnearnedLongstay, AccountName: accountNames[AcctUnearnedLongstay], DebitSatang: run.TotalSatang},
		}
		if run.VatableSatang > 0 {
			account := revenueAccount[RevLongstay]
			lines = append(lines, JournalLine{Account: account, AccountName: accountNames[account], CreditSatang: run.VatableSatang})
		}
		if run.ExemptSatang > 0 {
			account := revenueAccount[RevMedical]
			lines = append(lines, JournalLine{Account: account, AccountName: accountNames[account], CreditSatang: run.ExemptSatang})
		}
		if run.VATSatang > 0 {
			lines = append(lines, JournalLine{Account: AcctOutputVAT, AccountName: accountNames[AcctOutputVAT], CreditSatang: run.VATSatang})
		}
		entry, err := b.postLongstayJournal("LS-RECOGNISE:"+ref, date, run.TotalSatang, lines)
		if err != nil {
			return WorkflowRecord{}, err
		}
		agreement.Balance -= run.TotalSatang
		record = WorkflowRecord{Ref: ref, Period: req.Period, Status: "amortised", TotalSatang: run.TotalSatang, TaxSatang: run.VATSatang, Journal: &entry, Details: run}
	case WorkflowVoidAmortise:
		i := slices.IndexFunc(b.workflows.records, func(r WorkflowRecord) bool { return r.Kind == WorkflowAmortise && r.Ref == ref })
		if i < 0 {
			return WorkflowRecord{}, ErrWorkflowNotFound
		}
		original := b.workflows.records[i]
		lines := slices.Clone(original.Journal.Lines)
		for i := range lines {
			lines[i].DebitSatang, lines[i].CreditSatang = lines[i].CreditSatang, lines[i].DebitSatang
		}
		entry, err := b.postLongstayJournal("LS-REVERSE:"+ref, BusinessDate(now), original.TotalSatang, lines)
		if err != nil {
			return WorkflowRecord{}, err
		}
		agreement.Balance += original.TotalSatang
		record = WorkflowRecord{Ref: ref, Period: req.Period, Status: "voided", TotalSatang: original.TotalSatang, TaxSatang: original.TaxSatang, Journal: &entry}
	}
	b.workflows.agreements[req.ContractRef] = agreement
	return record, nil
}

func (b *Book) postLongstayJournal(ref, date string, total int64, lines []JournalLine) (JournalEntry, error) {
	b.Ledger.mu.Lock()
	defer b.Ledger.mu.Unlock()
	volume, err := addSatang(b.Ledger.volume, total)
	if err != nil {
		return JournalEntry{}, ErrLedgerFull
	}
	entry := JournalEntry{EntryRef: ref, Date: date, TotalSatang: total, Lines: lines}
	b.Ledger.post("LONGSTAY", entry)
	b.Ledger.volume = volume
	return entry, nil
}

// TaxPeriod projects saved statements and apportionments, including older periods outside the overview window.
type Certificate struct {
	Reference string `json:"reference"`
	Period    string `json:"period"`
	Payee     string `json:"payee_ref"`
	Income    string `json:"income_type"`
	Gross     int64  `json:"gross_satang"`
	WHT       int64  `json:"wht_satang"`
	Form      string `json:"form"`
}
type BranchVAT struct {
	Site string `json:"site_code"`
	VATResult
}
type ReturnTotal struct {
	Gross int64 `json:"gross_satang"`
	WHT   int64 `json:"wht_satang"`
}
type TaxReport struct {
	Returns      map[string]ReturnTotal `json:"returns"`
	Certificates []Certificate          `json:"certificates"`
	PP30         []BranchVAT            `json:"pp30"`
}

func (b *Book) TaxPeriod(period string, fees bool, vat SiteAccess) (TaxReport, error) {
	b.workflows.mu.Lock()
	defer b.workflows.mu.Unlock()
	out := TaxReport{Certificates: []Certificate{}, PP30: []BranchVAT{}}
	if !validWorkflowPeriod(period) {
		return out, ErrWorkflowInput
	}
	for _, v := range b.workflows.records {
		if v.Period != period {
			continue
		}
		switch saved := v.Details.(type) {
		case DFResult:
			if fees {
				for _, d := range saved.Doctors {
					for _, r := range d.Tawi50.Rows {
						out.Certificates = append(out.Certificates, Certificate{v.Ref + "/" + d.DoctorRef, period, d.DoctorRef, string(r.IncomeType), r.IncomeSatang, r.WHTSatang, r.WHTForm})
					}
				}
			}
		case VATResult:
			if vat(v.Site, "") {
				out.PP30 = append(out.PP30, BranchVAT{v.Site, saved})
			}
		}
	}
	return out, nil
}

func (r *TaxReport) TotalReturns() error {
	r.Returns = map[string]ReturnTotal{FormPND1: {}, FormPND3: {}, FormPND53: {}}
	for _, v := range r.Certificates {
		t, ok := r.Returns[v.Form]
		if !ok || v.Gross < 0 || v.WHT < 0 || v.Gross > MaxSatang-t.Gross || v.WHT > MaxSatang-t.WHT {
			return ErrWorkflowInput
		}
		t.Gross += v.Gross
		t.WHT += v.WHT
		r.Returns[v.Form] = t
	}
	return nil
}
