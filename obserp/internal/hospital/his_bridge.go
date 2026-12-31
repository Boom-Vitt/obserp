package hospital

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"sync"
	"time"
)

// PayerType is who owes a charge.
type PayerType string

const (
	PayerSelfPay   PayerType = "SELF_PAY"
	PayerInsurer   PayerType = "INSURER_GOP"
	PayerSSO       PayerType = "SSO"
	PayerNHSO      PayerType = "NHSO_UCEP"
	PayerCSMBS     PayerType = "CSMBS"
	PayerCorporate PayerType = "CORPORATE"
)

// PayerTypes lists every payer in report order.
var PayerTypes = []PayerType{PayerSelfPay, PayerInsurer, PayerSSO, PayerNHSO, PayerCSMBS, PayerCorporate}

// GL accounts the bridge posts to, besides the revenue accounts in revenueAccount.
const (
	AcctAccruedIPD       = "114000"
	AcctOutputVAT        = "215000"
	AcctBank             = "112000"
	AcctUnearnedLongstay = "217000"
)

// arAccount is the receivable control account of each payer.
var arAccount = map[PayerType]string{
	PayerSelfPay:   "113001",
	PayerInsurer:   "113002",
	PayerSSO:       "113003",
	PayerNHSO:      "113004",
	PayerCSMBS:     "113005",
	PayerCorporate: "113006",
}

var accountNames = map[string]string{
	"113001":             "AR - Self pay",
	"113002":             "AR - Insurer (GOP)",
	"113003":             "AR - Social Security Office",
	"113004":             "AR - NHSO (UCEP)",
	"113005":             "AR - CSMBS",
	"113006":             "AR - Corporate",
	"114000":             "Accrued income - IPD unbilled WIP",
	AcctBank:             "Bank",
	AcctUnearnedLongstay: "Unearned Longstay revenue",
	"215000":             "Output VAT",
	"410000":             "Revenue - Medical service (VAT exempt)",
	"420100":             "Revenue - Cosmetic",
	"420200":             "Revenue - Retail",
	"420300":             "Revenue - Cafeteria",
	"420400":             "Revenue - Parking",
	"420500":             "Revenue - Rental",
	"420600":             "Revenue - Longstay",
}

// ChargeType is the kind of a billing line.
type ChargeType string

const (
	ChargeTypeCharge ChargeType = "CHARGE"
	ChargeTypeCredit ChargeType = "CREDIT" // credit note for part of an earlier charge
	ChargeTypeVoid   ChargeType = "VOID"   // reverses whatever is left of an earlier charge
)

// Ingest outcomes.
const (
	StatusPosted    = "posted"
	StatusDuplicate = "duplicate_ignored"
)

const (
	maxBatchCharges   = 5000
	maxLedgerTxns     = 500_000
	maxLedgerMessages = 200_000
	maxLedgerDays     = 4096
)

var (
	ErrBatchHeader         = errors.New("hospital: hospital_id, sending_app, msg_control_id and business_date are required reference codes")
	ErrBatchSize           = errors.New("hospital: a batch needs 1 to 5000 charges")
	ErrChargeRef           = errors.New("hospital: a reference must be a short code without spaces")
	ErrChargeType          = errors.New("hospital: unknown charge type")
	ErrChargeClass         = errors.New("hospital: unknown revenue class")
	ErrPayerSplit          = errors.New("hospital: the payer split needs distinct known payers with positive amounts")
	ErrDuplicateTxn        = errors.New("hospital: txn_ref was already posted")
	ErrUnknownOriginal     = errors.New("hospital: the reversed transaction is unknown")
	ErrCreditMismatch      = errors.New("hospital: the credit belongs to a different encounter than the original")
	ErrCreditExceeds       = errors.New("hospital: the credit exceeds what is left of the original")
	ErrControlTotal        = errors.New("hospital: control_total_satang does not equal the net of the lines")
	ErrIdempotencyConflict = errors.New("hospital: this message key was already posted with different content")
	ErrLedgerFull          = errors.New("hospital: the in-memory ledger is full")
	ErrPeriod              = errors.New("hospital: period must be YYYY-MM")
	ErrDuplicateEncounter  = errors.New("hospital: an encounter appears twice in the census")
	ErrUnbalanced          = errors.New("hospital: journal entry does not balance")
)

// refPattern keeps every stored reference a short ASCII code: there is no field
// for a name or a note, and no value with spaces or Thai text can pass.
var refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$`)

var drugRefPattern = regexp.MustCompile(`^[0-9]{1,24}$`)

// PayerAmount is one payer's part of a charge.
type PayerAmount struct {
	PayerType    PayerType `json:"payer_type"`
	AmountSatang int64     `json:"amount_satang"`
}

// Charge is one HIS billing line. It carries billing references only.
type Charge struct {
	TxnRef         string       `json:"txn_ref"`
	Type           ChargeType   `json:"type,omitempty"` // default CHARGE
	ReversesTxnRef string       `json:"reverses_txn_ref,omitempty"`
	EncounterRef   string       `json:"encounter_ref"`
	CostCenter     string       `json:"cost_center,omitempty"`
	ChargeCode     string       `json:"charge_code,omitempty"`
	TMTCode        string       `json:"tmt_code,omitempty"`
	RevenueClass   RevenueClass `json:"revenue_class,omitempty"` // default MEDICAL
	// Payers are VAT-inclusive amounts as billed. A VOID carries none.
	Payers []PayerAmount `json:"payers,omitempty"`
}

// Batch is one HIS message: a JSON billing batch or a parsed HL7 DFT^P03.
type Batch struct {
	HospitalID   string `json:"hospital_id"`
	SendingApp   string `json:"sending_app"`
	MsgControlID string `json:"msg_control_id"`
	BusinessDate string `json:"business_date"`
	// ControlTotalSatang, when sent, must equal charges minus credits.
	ControlTotalSatang *int64   `json:"control_total_satang,omitempty"`
	Charges            []Charge `json:"charges"`
}

// JournalLine is one side of a GL posting.
type JournalLine struct {
	Account      string    `json:"account"`
	AccountName  string    `json:"account_name"`
	PayerType    PayerType `json:"payer_type,omitempty"`
	CostCenter   string    `json:"cost_center,omitempty"`
	DebitSatang  int64     `json:"debit_satang"`
	CreditSatang int64     `json:"credit_satang"`
}

// JournalEntry is a balanced GL posting.
type JournalEntry struct {
	EntryRef    string        `json:"entry_ref"`
	Date        string        `json:"date"`
	Lines       []JournalLine `json:"lines"`
	TotalSatang int64         `json:"total_satang"` // total debit, equal to total credit
}

// PayerTieOut compares one payer's HIS total with its AR control account.
type PayerTieOut struct {
	PayerType  PayerType `json:"payer_type"`
	HISSatang  int64     `json:"his_satang"`
	GLSatang   int64     `json:"gl_satang"`
	DiffSatang int64     `json:"diff_satang"`
}

// TieOutReport is the daily HIS-versus-GL control total of one hospital.
type TieOutReport struct {
	HospitalID        string        `json:"hospital_id"`
	BusinessDate      string        `json:"business_date"`
	HISNetSatang      int64         `json:"his_net_satang"`
	ERPGLSatang       int64         `json:"erp_gl_satang"`
	DiffSatang        int64         `json:"diff_satang"`
	Tied              bool          `json:"tied"`
	MessagesPosted    int           `json:"messages_posted"`
	DuplicatesIgnored int           `json:"duplicates_ignored"`
	MessagesRejected  int           `json:"messages_rejected"`
	ByPayer           []PayerTieOut `json:"by_payer"`
}

// IngestResult reports what one message did to the ledger.
type IngestResult struct {
	Status       string `json:"status"`
	HospitalID   string `json:"hospital_id"`
	SendingApp   string `json:"sending_app"`
	MsgControlID string `json:"msg_control_id"`
	// BusinessDate is the day the message is posted under; a replay keeps the original day.
	BusinessDate string `json:"business_date"`
	EntryRef     string `json:"entry_ref"`
	// PostedSatang is the receivable this call added; 0 for a replay.
	PostedSatang int64         `json:"posted_satang"`
	Journal      *JournalEntry `json:"journal,omitempty"`
	TieOut       TieOutReport  `json:"tie_out"`
}

// AccountBalance is one GL account's balance; debit is positive.
type AccountBalance struct {
	Account       string `json:"account"`
	AccountName   string `json:"account_name"`
	BalanceSatang int64  `json:"balance_satang"`
}

// WIPEncounter is one in-house patient's unbilled charges at month end.
type WIPEncounter struct {
	EncounterRef   string `json:"encounter_ref"`
	CostCenter     string `json:"cost_center"`
	UnbilledSatang int64  `json:"unbilled_satang"`
}

// WIPAccrual is the month-end IPD unbilled accrual and its day-1 reversal.
type WIPAccrual struct {
	Status      string       `json:"status"`
	HospitalID  string       `json:"hospital_id"`
	Period      string       `json:"period"`
	Encounters  int          `json:"encounters"`
	TotalSatang int64        `json:"total_satang"`
	Accrual     JournalEntry `json:"accrual"`
	Reversal    JournalEntry `json:"reversal"`
}

type (
	msgKey struct{ hospital, app, control string }
	txnKey struct{ hospital, app, ref string }
	dayKey struct{ hospital, date string }
	glKey  struct{ hospital, date, account string }
	// lineKey groups journal amounts; debit is positive.
	lineKey struct {
		account    string
		payer      PayerType
		costCenter string
	}
)

type txnState struct {
	encounter  string
	class      RevenueClass
	costCenter string
	remaining  map[PayerType]int64
	vat        int64 // output VAT still booked for what remains of the charge
}

type postedMsg struct {
	hash     [sha256.Size]byte
	entryRef string
	date     string
	net      int64
}

type dayStats struct{ posted, duplicates, rejected int }

type wipRecord struct {
	hash    [sha256.Size]byte
	accrual WIPAccrual
}

// Ledger is the idempotent HIS-to-GL bridge.
//
// shortcut: state lives in memory and is capped, so it is lost on restart;
// move it to PostgreSQL tables before a real HIS feed is pointed at it.
type Ledger struct {
	mu    sync.Mutex
	seen  map[msgKey]postedMsg
	txns  map[txnKey]*txnState
	his   map[dayKey]map[PayerType]int64 // what HIS said it billed, summed from the raw lines
	gl    map[glKey]int64                // what the GL holds, summed from posted journal lines
	stats map[dayKey]*dayStats
	wip   map[dayKey]wipRecord // keyed by hospital and period
	// volume is every satang ever posted, debit side. Keeping it inside the
	// safe range bounds every balance and report total, so none can overflow.
	volume int64
}

// NewLedger returns an empty ledger.
func NewLedger() *Ledger {
	return &Ledger{
		seen:  map[msgKey]postedMsg{},
		txns:  map[txnKey]*txnState{},
		his:   map[dayKey]map[PayerType]int64{},
		gl:    map[glKey]int64{},
		stats: map[dayKey]*dayStats{},
		wip:   map[dayKey]wipRecord{},
	}
}

func (b *Batch) validateHeader() error {
	if !refPattern.MatchString(b.HospitalID) || !refPattern.MatchString(b.SendingApp) || !refPattern.MatchString(b.MsgControlID) {
		return ErrBatchHeader
	}
	if _, err := parseISODate(b.BusinessDate); err != nil {
		return ErrBatchHeader
	}
	return nil
}

// validateLines checks every line and fills the defaults, so equal messages hash equal.
func (b *Batch) validateLines() error {
	if len(b.Charges) == 0 || len(b.Charges) > maxBatchCharges {
		return ErrBatchSize
	}
	for i := range b.Charges {
		if err := b.Charges[i].validate(); err != nil {
			return fmt.Errorf("charge %d: %w", i+1, err)
		}
	}
	return nil
}

func (c *Charge) validate() error {
	if c.Type == "" {
		c.Type = ChargeTypeCharge
	}
	if !refPattern.MatchString(c.TxnRef) || !refPattern.MatchString(c.EncounterRef) {
		return ErrChargeRef
	}
	switch c.Type {
	case ChargeTypeCharge:
		if c.RevenueClass == "" {
			c.RevenueClass = RevMedical
		}
		if !c.RevenueClass.valid() {
			return ErrChargeClass
		}
		if c.ReversesTxnRef != "" || !refPattern.MatchString(c.CostCenter) ||
			(c.ChargeCode != "" && !refPattern.MatchString(c.ChargeCode)) ||
			(c.TMTCode != "" && !drugRefPattern.MatchString(c.TMTCode)) {
			return ErrChargeRef
		}
		return validatePayers(c.Payers)
	case ChargeTypeCredit, ChargeTypeVoid:
		if !refPattern.MatchString(c.ReversesTxnRef) {
			return ErrChargeRef
		}
		if c.RevenueClass != "" && !c.RevenueClass.valid() {
			return ErrChargeClass
		}
		if (c.CostCenter != "" && !refPattern.MatchString(c.CostCenter)) ||
			(c.ChargeCode != "" && !refPattern.MatchString(c.ChargeCode)) ||
			(c.TMTCode != "" && !drugRefPattern.MatchString(c.TMTCode)) {
			return ErrChargeRef
		}
		// A reversal inherits class, cost center and codes from its original.
		c.CostCenter, c.ChargeCode, c.TMTCode, c.RevenueClass = "", "", "", ""
		if c.Type == ChargeTypeVoid {
			if len(c.Payers) != 0 {
				return ErrPayerSplit
			}
			return nil
		}
		return validatePayers(c.Payers)
	default:
		return ErrChargeType
	}
}

func validatePayers(payers []PayerAmount) error {
	if len(payers) == 0 || len(payers) > len(PayerTypes) {
		return ErrPayerSplit
	}
	seen := map[PayerType]bool{}
	for _, p := range payers {
		if _, known := arAccount[p.PayerType]; !known || seen[p.PayerType] || p.AmountSatang <= 0 || p.AmountSatang > MaxSatang {
			return ErrPayerSplit
		}
		seen[p.PayerType] = true
	}
	return nil
}

// Ingest posts one HIS message exactly once. A replay of the same
// (hospital_id, sending_app, msg_control_id) posts nothing and reports
// duplicate_ignored; the same key with different lines is refused. A message is
// posted whole or not at all.
func (l *Ledger) Ingest(b Batch) (IngestResult, error) {
	return l.IngestScoped(b, nil)
}

type SiteAccess func(site, department string) bool

var ErrOutsideScope = errors.New("record outside assigned scope")

// IngestScoped resolves reversal departments against the original transaction
// under the same lock as posting. Denied requests do not alter rejection counts.
func (l *Ledger) IngestScoped(b Batch, allowed SiteAccess) (IngestResult, error) {
	if err := b.validateHeader(); err != nil {
		return IngestResult{}, err
	}
	day := dayKey{b.HospitalID, b.BusinessDate}
	l.mu.Lock()
	defer l.mu.Unlock()
	if allowed != nil {
		if !allowed(b.HospitalID, "") {
			return IngestResult{}, ErrOutsideScope
		}
		for _, c := range b.Charges {
			dept := c.CostCenter
			if c.ReversesTxnRef != "" {
				if original := l.txns[txnKey{b.HospitalID, b.SendingApp, c.ReversesTxnRef}]; original != nil {
					dept = original.costCenter
				}
			}
			if !allowed(b.HospitalID, dept) {
				return IngestResult{}, ErrOutsideScope
			}
		}
	}
	res, err := l.ingestLocked(&b, day)
	if err != nil {
		if st := l.day(day); st != nil {
			st.rejected++
		}
		return IngestResult{}, err
	}
	res.HospitalID, res.SendingApp, res.MsgControlID = b.HospitalID, b.SendingApp, b.MsgControlID
	res.TieOut = l.tieOutLocked(dayKey{b.HospitalID, res.BusinessDate})
	return res, nil
}

func (l *Ledger) ingestLocked(b *Batch, day dayKey) (IngestResult, error) {
	if err := b.validateLines(); err != nil {
		return IngestResult{}, err
	}
	// The hash covers the financial lines only: an interface engine may restamp
	// the message time when it resends.
	raw, err := json.Marshal(b.Charges)
	if err != nil {
		return IngestResult{}, err
	}
	hash := sha256.Sum256(raw)
	key := msgKey{b.HospitalID, b.SendingApp, b.MsgControlID}
	if prev, ok := l.seen[key]; ok {
		if prev.hash != hash {
			return IngestResult{}, ErrIdempotencyConflict
		}
		if b.ControlTotalSatang != nil && *b.ControlTotalSatang != prev.net {
			return IngestResult{}, ErrControlTotal
		}
		if st := l.day(dayKey{b.HospitalID, prev.date}); st != nil {
			st.duplicates++
		}
		return IngestResult{Status: StatusDuplicate, BusinessDate: prev.date, EntryRef: prev.entryRef}, nil
	}

	// Work on copies; the ledger changes only after the whole message is accepted.
	overlay := map[txnKey]*txnState{}
	lookup := func(ref string) (*txnState, bool) {
		k := txnKey{b.HospitalID, b.SendingApp, ref}
		if st, ok := overlay[k]; ok {
			return st, true
		}
		st, ok := l.txns[k]
		if !ok {
			return nil, false
		}
		cp := *st
		cp.remaining = make(map[PayerType]int64, len(st.remaining))
		for p, v := range st.remaining {
			cp.remaining[p] = v
		}
		overlay[k] = &cp
		return &cp, true
	}
	lines := map[lineKey]int64{}
	hisDelta := map[PayerType]int64{}
	var net, volume int64
	newTxns := 0
	for i := range b.Charges {
		c := &b.Charges[i]
		sign := int64(1)
		amounts := c.Payers
		var st *txnState
		var left int64 // what remained of the original before this reversal
		if _, exists := lookup(c.TxnRef); exists {
			return IngestResult{}, fmt.Errorf("charge %d: %w", i+1, ErrDuplicateTxn)
		}
		if c.Type == ChargeTypeCharge {
			st = &txnState{encounter: c.EncounterRef, class: c.RevenueClass, costCenter: c.CostCenter, remaining: map[PayerType]int64{}}
			for _, p := range c.Payers {
				st.remaining[p.PayerType] = p.AmountSatang
			}
			overlay[txnKey{b.HospitalID, b.SendingApp, c.TxnRef}] = st
			newTxns++
		} else {
			var ok bool
			if st, ok = lookup(c.ReversesTxnRef); !ok || st.encounter == "" {
				return IngestResult{}, fmt.Errorf("charge %d: %w", i+1, ErrUnknownOriginal)
			}
			if st.encounter != c.EncounterRef {
				return IngestResult{}, fmt.Errorf("charge %d: %w", i+1, ErrCreditMismatch)
			}
			sign = -1
			var rest []PayerAmount
			for _, p := range PayerTypes {
				if st.remaining[p] > 0 {
					rest = append(rest, PayerAmount{PayerType: p, AmountSatang: st.remaining[p]})
					left += st.remaining[p]
				}
			}
			if c.Type == ChargeTypeVoid {
				if amounts = rest; len(amounts) == 0 {
					return IngestResult{}, fmt.Errorf("charge %d: %w", i+1, ErrCreditExceeds)
				}
			}
			for _, p := range amounts {
				if p.AmountSatang > st.remaining[p.PayerType] {
					return IngestResult{}, fmt.Errorf("charge %d: %w", i+1, ErrCreditExceeds)
				}
				st.remaining[p.PayerType] -= p.AmountSatang
			}
			overlay[txnKey{b.HospitalID, b.SendingApp, c.TxnRef}] = &txnState{}
			newTxns++
		}
		var gross int64
		for _, p := range amounts {
			// A void's amounts come from the ledger, so the range check sits here.
			if volume, err = addSatang(volume, p.AmountSatang); err != nil {
				return IngestResult{}, err
			}
			gross += p.AmountSatang
			lines[lineKey{account: arAccount[p.PayerType], payer: p.PayerType}] += sign * p.AmountSatang
			hisDelta[p.PayerType] += sign * p.AmountSatang
		}
		var vat int64
		switch {
		case !st.class.Vatable():
		case c.Type == ChargeTypeCharge:
			exVAT, err := mulDivHalfUp(gross, bpsDenominator, bpsDenominator+VATRateBps)
			if err != nil {
				return IngestResult{}, err
			}
			vat = gross - exVAT
			st.vat = vat
		default:
			// A reversal takes its share of the VAT still booked, so reversing
			// a charge in any number of steps clears its VAT to the satang.
			if vat, err = mulDivHalfUp(st.vat, gross, left); err != nil {
				return IngestResult{}, err
			}
			st.vat -= vat
		}
		lines[lineKey{account: AcctOutputVAT}] -= sign * vat
		lines[lineKey{account: revenueAccount[st.class], costCenter: st.costCenter}] -= sign * (gross - vat)
		net += sign * gross
	}
	if b.ControlTotalSatang != nil && *b.ControlTotalSatang != net {
		return IngestResult{}, ErrControlTotal
	}
	total, err := addSatang(l.volume, volume)
	if err != nil || len(l.txns)+newTxns > maxLedgerTxns || len(l.seen) >= maxLedgerMessages || l.day(day) == nil {
		return IngestResult{}, ErrLedgerFull
	}
	entry, err := newEntry("HIS:"+b.HospitalID+":"+b.SendingApp+":"+b.MsgControlID, b.BusinessDate, lines)
	if err != nil {
		return IngestResult{}, err
	}

	for k, st := range overlay {
		l.txns[k] = st
	}
	if l.his[day] == nil {
		l.his[day] = map[PayerType]int64{}
	}
	for p, v := range hisDelta {
		l.his[day][p] += v
	}
	l.post(b.HospitalID, entry)
	l.volume = total
	l.seen[key] = postedMsg{hash: hash, entryRef: entry.EntryRef, date: b.BusinessDate, net: net}
	l.day(day).posted++
	return IngestResult{Status: StatusPosted, BusinessDate: b.BusinessDate, EntryRef: entry.EntryRef, PostedSatang: net, Journal: &entry}, nil
}

// day returns the counters of one hospital day, or nil once the ledger tracks too many days.
func (l *Ledger) day(k dayKey) *dayStats {
	if st, ok := l.stats[k]; ok {
		return st
	}
	if len(l.stats) >= maxLedgerDays {
		return nil
	}
	st := &dayStats{}
	l.stats[k] = st
	return st
}

// newEntry turns signed amounts (debit positive) into sorted journal lines and
// refuses an entry that does not balance.
func newEntry(ref, date string, amounts map[lineKey]int64) (JournalEntry, error) {
	entry := JournalEntry{EntryRef: ref, Date: date, Lines: []JournalLine{}}
	var sum int64
	for k, v := range amounts {
		sum += v
		if v == 0 {
			continue
		}
		line := JournalLine{Account: k.account, AccountName: accountNames[k.account], PayerType: k.payer, CostCenter: k.costCenter}
		if v > 0 {
			line.DebitSatang = v
			entry.TotalSatang += v
		} else {
			line.CreditSatang = -v
		}
		entry.Lines = append(entry.Lines, line)
	}
	if sum != 0 {
		return JournalEntry{}, ErrUnbalanced
	}
	sort.Slice(entry.Lines, func(i, j int) bool {
		a, b := entry.Lines[i], entry.Lines[j]
		if a.Account != b.Account {
			return a.Account < b.Account
		}
		return a.CostCenter < b.CostCenter
	})
	return entry, nil
}

func (l *Ledger) post(hospitalID string, entry JournalEntry) {
	for _, line := range entry.Lines {
		l.gl[glKey{hospitalID, entry.Date, line.Account}] += line.DebitSatang - line.CreditSatang
	}
}

// TieOut compares what HIS billed on a day with what the receivable control
// accounts hold for that day. The two sides are kept separately, so a posting
// defect or a manual entry on a control account shows as a nonzero diff.
func (l *Ledger) TieOut(hospitalID, date string) TieOutReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tieOutLocked(dayKey{hospitalID, date})
}

func (l *Ledger) tieOutLocked(day dayKey) TieOutReport {
	rep := TieOutReport{HospitalID: day.hospital, BusinessDate: day.date, ByPayer: []PayerTieOut{}}
	if st, ok := l.stats[day]; ok {
		rep.MessagesPosted, rep.DuplicatesIgnored, rep.MessagesRejected = st.posted, st.duplicates, st.rejected
	}
	for _, p := range PayerTypes {
		his := l.his[day][p]
		gl := l.gl[glKey{day.hospital, day.date, arAccount[p]}]
		rep.HISNetSatang += his
		rep.ERPGLSatang += gl
		if his != 0 || gl != 0 {
			rep.ByPayer = append(rep.ByPayer, PayerTieOut{PayerType: p, HISSatang: his, GLSatang: gl, DiffSatang: his - gl})
		}
	}
	rep.DiffSatang = rep.HISNetSatang - rep.ERPGLSatang
	rep.Tied = rep.DiffSatang == 0
	for _, p := range rep.ByPayer {
		rep.Tied = rep.Tied && p.DiffSatang == 0
	}
	return rep
}

// Hospitals lists every hospital the ledger holds postings for.
func (l *Ledger) Hospitals() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := map[string]bool{}
	out := []string{}
	for k := range l.gl {
		if !seen[k.hospital] {
			seen[k.hospital] = true
			out = append(out, k.hospital)
		}
	}
	sort.Strings(out)
	return out
}

// LatestDay returns the last business date a hospital posted a message on, or "".
func (l *Ledger) LatestDay(hospitalID string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	latest := ""
	for k, st := range l.stats {
		if k.hospital == hospitalID && st.posted > 0 && k.date > latest {
			latest = k.date
		}
	}
	return latest
}

// LatestWIP returns a hospital's most recent IPD accrual.
func (l *Ledger) LatestWIP(hospitalID string) (WIPAccrual, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var latest WIPAccrual
	found := false
	for k, rec := range l.wip {
		if k.hospital == hospitalID && (!found || k.date > latest.Period) {
			latest, found = rec.accrual, true
		}
	}
	return latest, found
}

// TrialBalance returns the GL balances of one hospital up to and including
// asOf (YYYY-MM-DD). An empty hospitalID sums every hospital; an empty asOf
// takes every date.
func (l *Ledger) TrialBalance(hospitalID, asOf string) []AccountBalance {
	l.mu.Lock()
	defer l.mu.Unlock()
	sums := map[string]int64{}
	for k, v := range l.gl {
		if (hospitalID == "" || k.hospital == hospitalID) && (asOf == "" || k.date <= asOf) {
			sums[k.account] += v
		}
	}
	out := make([]AccountBalance, 0, len(sums))
	for account, v := range sums {
		out = append(out, AccountBalance{Account: account, AccountName: accountNames[account], BalanceSatang: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Account < out[j].Account })
	return out
}

// AccrueIPDWIP books the month-end accrual for in-house patients who are not
// yet billed (debit accrued income, credit medical revenue, dated the last day
// of the period) together with its reversal dated the first day of the next
// month. It is idempotent per hospital and period.
func (l *Ledger) AccrueIPDWIP(hospitalID, period string, census []WIPEncounter) (WIPAccrual, error) {
	first, err := time.Parse("2006-01", period)
	if err != nil {
		return WIPAccrual{}, ErrPeriod
	}
	if !refPattern.MatchString(hospitalID) {
		return WIPAccrual{}, ErrBatchHeader
	}
	accrual := map[lineKey]int64{}
	reversal := map[lineKey]int64{}
	seen := map[string]bool{}
	var total int64
	for i, e := range census {
		if !refPattern.MatchString(e.EncounterRef) || !refPattern.MatchString(e.CostCenter) {
			return WIPAccrual{}, fmt.Errorf("encounter %d: %w", i+1, ErrChargeRef)
		}
		if seen[e.EncounterRef] {
			return WIPAccrual{}, fmt.Errorf("encounter %d: %w", i+1, ErrDuplicateEncounter)
		}
		if e.UnbilledSatang <= 0 {
			return WIPAccrual{}, fmt.Errorf("encounter %d: %w", i+1, ErrAmountRange)
		}
		seen[e.EncounterRef] = true
		if total, err = addSatang(total, e.UnbilledSatang); err != nil {
			return WIPAccrual{}, err
		}
		revenue := lineKey{account: revenueAccount[RevMedical], costCenter: e.CostCenter}
		accrual[revenue] -= e.UnbilledSatang
		reversal[revenue] += e.UnbilledSatang
	}
	accrual[lineKey{account: AcctAccruedIPD}] = total
	reversal[lineKey{account: AcctAccruedIPD}] = -total
	raw, err := json.Marshal(census)
	if err != nil {
		return WIPAccrual{}, err
	}
	hash := sha256.Sum256(raw)

	l.mu.Lock()
	defer l.mu.Unlock()
	key := dayKey{hospitalID, period}
	if prev, ok := l.wip[key]; ok {
		if prev.hash != hash {
			return WIPAccrual{}, ErrIdempotencyConflict
		}
		dup := prev.accrual
		dup.Status = StatusDuplicate
		return dup, nil
	}
	volume, err := addSatang(l.volume, total)
	if err == nil {
		volume, err = addSatang(volume, total)
	}
	if err != nil {
		return WIPAccrual{}, ErrLedgerFull
	}
	ref := "WIP:" + hospitalID + ":" + period
	out := WIPAccrual{Status: StatusPosted, HospitalID: hospitalID, Period: period, Encounters: len(census), TotalSatang: total}
	if out.Accrual, err = newEntry(ref, first.AddDate(0, 1, -1).Format(time.DateOnly), accrual); err != nil {
		return WIPAccrual{}, err
	}
	if out.Reversal, err = newEntry(ref+":REV", first.AddDate(0, 1, 0).Format(time.DateOnly), reversal); err != nil {
		return WIPAccrual{}, err
	}
	l.post(hospitalID, out.Accrual)
	l.post(hospitalID, out.Reversal)
	l.volume = volume
	l.wip[key] = wipRecord{hash: hash, accrual: out}
	return out, nil
}

// SiteReadable checks every department represented in a site-wide financial total.
// Call after taking the financial snapshot. Ledger transaction history is append-only.
func (l *Ledger) SiteReadable(site string, allowed SiteAccess) bool {
	if allowed == nil {
		return true
	}
	if !allowed(site, "") {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, txn := range l.txns {
		if k.hospital == site && !allowed(site, txn.costCenter) {
			return false
		}
	}
	for k, w := range l.wip {
		if k.hospital == site {
			for _, line := range w.accrual.Accrual.Lines {
				if !allowed(site, line.CostCenter) {
					return false
				}
			}
		}
	}
	return true
}
