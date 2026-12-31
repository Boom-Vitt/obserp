package hospital

import (
	"errors"
	"fmt"
	"time"
)

// IncomeType is the Revenue Code Sec. 40 class of a doctor's contract.
type IncomeType string

const (
	Income401 IncomeType = "40(1)" // salaried employment
	Income402 IncomeType = "40(2)" // shift work or hire of work under the hospital's direction
	Income406 IncomeType = "40(6)" // independent medical profession
)

// Payee kinds.
const (
	PayeeIndividual = "INDIVIDUAL"
	PayeeJuristic   = "JURISTIC"
)

// Cash-collection states of a doctor's share.
const (
	DFAccrued       = "ACCRUED"        // billed to a self-pay patient, not collected yet
	DFHeldInsurance = "HELD_INSURANCE" // billed to a third-party payer, not collected yet
	DFPayable       = "PAYABLE"        // collected, so it is paid to the doctor this period
)

// Withholding methods and returns.
const (
	WHTFlat3Percent  = "FLAT_3_PERCENT"
	WHTProgressive   = "SEC_50_1_PROGRESSIVE"
	FormPND1         = "PND.1"
	FormPND3         = "PND.3"
	FormPND53        = "PND.53"
	whtFlatBps       = 300
	expense406Bps    = 6000       // medical profession: 60% deemed expense, no cap
	expenseEmployBps = 5000       // Sec. 42 bis: 50% deemed expense ...
	expenseEmployCap = 100_000_00 // ... capped at 100,000 THB for 40(1) and 40(2) together
	personalAllow    = 60_000_00  // personal allowance, the default when none is given
	maxDFDoctors     = 2000
	maxDFLines       = 20000
)

// pitBands are the resident personal income tax bands: ceiling of net income in
// satang (0 = no ceiling) and the rate in basis points.
var pitBands = []struct{ upTo, bps int64 }{
	{150_000_00, 0}, {300_000_00, 500}, {500_000_00, 1000}, {750_000_00, 1500},
	{1_000_000_00, 2000}, {2_000_000_00, 2500}, {5_000_000_00, 3000}, {0, 3500},
}

// tawiItem is the income row of Form 50 Tawi each income type is reported on.
var tawiItem = map[IncomeType]string{Income401: "1", Income402: "2", Income406: "5"}

var (
	ErrDFInput = errors.New("hospital: the doctor-fee request is incomplete or out of range")
	ErrDFTiers = errors.New("hospital: tiers need rising ceilings, rates of 0 to 10000 bps and an open last tier")
)

// DFTier is one band of a tiered revenue split.
type DFTier struct {
	UpToSatang int64 `json:"up_to_satang"` // cumulative fee revenue ceiling in the period; 0 on the last tier
	DoctorBps  int64 `json:"doctor_bps"`
}

// DFLine is the doctor-fee revenue of one encounter.
type DFLine struct {
	EncounterRef string    `json:"encounter_ref"`
	PayerType    PayerType `json:"payer_type"`
	FeeSatang    int64     `json:"fee_satang"`
	Collected    bool      `json:"collected"`
}

// DFContract is one income stream of a doctor for the period.
type DFContract struct {
	IncomeType         IncomeType `json:"income_type"`
	Tiers              []DFTier   `json:"tiers,omitempty"`
	GuaranteeMinSatang int64      `json:"guarantee_min_satang,omitempty"`
	FixedSatang        int64      `json:"fixed_satang,omitempty"` // salary or shift pay of the period
	Lines              []DFLine   `json:"lines,omitempty"`
}

// DFDoctor is one payee. DoctorRef is a staff reference, never a patient key.
type DFDoctor struct {
	DoctorRef string `json:"doctor_ref"`
	PayeeKind string `json:"payee_kind,omitempty"` // default INDIVIDUAL
	// AnnualAllowanceSatang is the allowance total for Sec. 50(1); default 60,000 THB.
	AnnualAllowanceSatang int64        `json:"annual_allowance_satang,omitempty"`
	Contracts             []DFContract `json:"contracts"`
}

// DFRequest asks for the doctor fees of one period.
type DFRequest struct {
	Period         string     `json:"period"`                     // YYYY-MM
	PeriodsPerYear int64      `json:"periods_per_year,omitempty"` // default 12
	Doctors        []DFDoctor `json:"doctors"`
}

// DFContractResult is the split, hold and tax of one contract.
type DFContractResult struct {
	IncomeType           IncomeType `json:"income_type"`
	RevenueSatang        int64      `json:"revenue_satang"`
	DoctorShareSatang    int64      `json:"doctor_share_satang"`
	HospitalShareSatang  int64      `json:"hospital_share_satang"`
	AccruedSatang        int64      `json:"accrued_satang"`
	HeldInsuranceSatang  int64      `json:"held_insurance_satang"`
	PayableShareSatang   int64      `json:"payable_share_satang"`
	GuaranteeTopUpSatang int64      `json:"guarantee_top_up_satang"`
	FixedSatang          int64      `json:"fixed_satang"`
	// PayableGrossSatang is what is paid, and so taxed, this period:
	// fixed pay, the collected share and the guarantee top-up.
	PayableGrossSatang int64  `json:"payable_gross_satang"`
	WHTSatang          int64  `json:"wht_satang"`
	NetPayableSatang   int64  `json:"net_payable_satang"`
	WHTMethod          string `json:"wht_method"`
	WHTForm            string `json:"wht_form"`
	// The deemed-expense rule the doctor applies on the annual return.
	DeemedExpenseBps       int64 `json:"deemed_expense_bps"`
	DeemedExpenseCapSatang int64 `json:"deemed_expense_cap_satang"` // 0 = no cap
}

// Tawi50Row is one income row of a Form 50 Tawi certificate.
type Tawi50Row struct {
	Item         string     `json:"item"`
	IncomeType   IncomeType `json:"income_type"`
	WHTForm      string     `json:"wht_form"`
	IncomeSatang int64      `json:"income_satang"`
	WHTSatang    int64      `json:"wht_satang"`
}

// Tawi50 is the Form 50 Tawi breakdown of one doctor for the period.
type Tawi50 struct {
	DoctorRef         string      `json:"doctor_ref"`
	Period            string      `json:"period"`
	Rows              []Tawi50Row `json:"rows"`
	TotalIncomeSatang int64       `json:"total_income_satang"`
	TotalWHTSatang    int64       `json:"total_wht_satang"`
}

// DFDoctorResult is one doctor's outcome.
type DFDoctorResult struct {
	DoctorRef          string             `json:"doctor_ref"`
	PayeeKind          string             `json:"payee_kind"`
	Contracts          []DFContractResult `json:"contracts"`
	PayableGrossSatang int64              `json:"payable_gross_satang"`
	WHTSatang          int64              `json:"wht_satang"`
	NetPayableSatang   int64              `json:"net_payable_satang"`
	Tawi50             Tawi50             `json:"tawi_50"`
}

// DFIncomeTotal sums one income type across doctors.
type DFIncomeTotal struct {
	IncomeType         IncomeType `json:"income_type"`
	Contracts          int        `json:"contracts"`
	RevenueSatang      int64      `json:"revenue_satang"`
	PayableGrossSatang int64      `json:"payable_gross_satang"`
	HeldSatang         int64      `json:"held_satang"` // accrued plus held for insurance
	WHTSatang          int64      `json:"wht_satang"`
	NetPayableSatang   int64      `json:"net_payable_satang"`
}

// DFResult is the period's doctor-fee run.
type DFResult struct {
	Period  string           `json:"period"`
	Doctors []DFDoctorResult `json:"doctors"`
	Totals  []DFIncomeTotal  `json:"totals"`
}

// CalculateDF splits doctor-fee revenue by contract tier, holds the share that
// is not collected yet, and withholds tax by income type: Sec. 40(6) at a flat
// 3% (PND.3, or PND.53 for a juristic payee), Sec. 40(1) and 40(2) by the
// Sec. 50(1) progressive method (PND.1) with their shared 50% / 100,000 THB
// deemed expense.
func CalculateDF(req DFRequest) (DFResult, error) {
	if _, err := time.Parse("2006-01", req.Period); err != nil {
		return DFResult{}, ErrPeriod
	}
	periods := req.PeriodsPerYear
	if periods == 0 {
		periods = 12
	}
	if periods < 1 || periods > 366 || len(req.Doctors) == 0 || len(req.Doctors) > maxDFDoctors {
		return DFResult{}, ErrDFInput
	}
	res := DFResult{Period: req.Period, Doctors: make([]DFDoctorResult, 0, len(req.Doctors))}
	totals := map[IncomeType]*DFIncomeTotal{}
	seenDoctor := map[string]bool{}
	lineBudget := maxDFLines
	var volume int64 // all pay and revenue of the run; inside the safe range, no total can overflow
	for i, doc := range req.Doctors {
		fail := func(err error) (DFResult, error) { return DFResult{}, fmt.Errorf("doctor %d: %w", i+1, err) }
		if doc.PayeeKind == "" {
			doc.PayeeKind = PayeeIndividual
		}
		if !refPattern.MatchString(doc.DoctorRef) || seenDoctor[doc.DoctorRef] || len(doc.Contracts) == 0 ||
			(doc.PayeeKind != PayeeIndividual && doc.PayeeKind != PayeeJuristic) || checkAmount(doc.AnnualAllowanceSatang) != nil {
			return fail(ErrDFInput)
		}
		seenDoctor[doc.DoctorRef] = true
		allowance := doc.AnnualAllowanceSatang
		if allowance == 0 {
			allowance = personalAllow
		}

		out := DFDoctorResult{DoctorRef: doc.DoctorRef, PayeeKind: doc.PayeeKind, Contracts: make([]DFContractResult, 0, len(doc.Contracts))}
		seenType := map[IncomeType]bool{}
		var regular, variable int64 // the doctor's 40(1) and 40(2) pay, pooled for Sec. 50(1)
		for _, c := range doc.Contracts {
			if lineBudget -= len(c.Lines); lineBudget < 0 || seenType[c.IncomeType] {
				return fail(ErrDFInput)
			}
			seenType[c.IncomeType] = true
			cr, err := c.split()
			for _, v := range []int64{cr.RevenueSatang, c.FixedSatang, c.GuaranteeMinSatang} {
				if err == nil {
					volume, err = addSatang(volume, v)
				}
			}
			if err != nil {
				return fail(err)
			}
			switch {
			case c.IncomeType == Income406:
				cr.WHTMethod, cr.WHTForm = WHTFlat3Percent, FormPND3
				if doc.PayeeKind == PayeeJuristic {
					cr.WHTForm = FormPND53
				} else {
					cr.DeemedExpenseBps = expense406Bps
				}
				if cr.WHTSatang, err = mulBps(cr.PayableGrossSatang, whtFlatBps); err != nil {
					return fail(err)
				}
			case doc.PayeeKind == PayeeJuristic:
				return fail(ErrDFInput) // employment income cannot be paid to a company
			default:
				cr.WHTMethod, cr.WHTForm = WHTProgressive, FormPND1
				cr.DeemedExpenseBps, cr.DeemedExpenseCapSatang = expenseEmployBps, expenseEmployCap
				regular += c.FixedSatang
				variable += cr.PayableGrossSatang - c.FixedSatang
			}
			out.Contracts = append(out.Contracts, cr)
		}
		if err := allocateEmploymentWHT(out.Contracts, employmentWHT(regular, variable, periods, allowance)); err != nil {
			return fail(err)
		}

		out.Tawi50 = Tawi50{DoctorRef: doc.DoctorRef, Period: req.Period, Rows: make([]Tawi50Row, 0, len(out.Contracts))}
		for k := range out.Contracts {
			cr := &out.Contracts[k]
			cr.NetPayableSatang = cr.PayableGrossSatang - cr.WHTSatang
			out.PayableGrossSatang += cr.PayableGrossSatang
			out.WHTSatang += cr.WHTSatang
			out.Tawi50.Rows = append(out.Tawi50.Rows, Tawi50Row{
				Item: tawiItem[cr.IncomeType], IncomeType: cr.IncomeType, WHTForm: cr.WHTForm,
				IncomeSatang: cr.PayableGrossSatang, WHTSatang: cr.WHTSatang,
			})
			t := totals[cr.IncomeType]
			if t == nil {
				t = &DFIncomeTotal{IncomeType: cr.IncomeType}
				totals[cr.IncomeType] = t
			}
			t.Contracts++
			t.RevenueSatang += cr.RevenueSatang
			t.PayableGrossSatang += cr.PayableGrossSatang
			t.HeldSatang += cr.AccruedSatang + cr.HeldInsuranceSatang
			t.WHTSatang += cr.WHTSatang
			t.NetPayableSatang += cr.NetPayableSatang
		}
		out.NetPayableSatang = out.PayableGrossSatang - out.WHTSatang
		out.Tawi50.TotalIncomeSatang, out.Tawi50.TotalWHTSatang = out.PayableGrossSatang, out.WHTSatang
		res.Doctors = append(res.Doctors, out)
	}
	res.Totals = []DFIncomeTotal{}
	for _, t := range []IncomeType{Income401, Income402, Income406} {
		if totals[t] != nil {
			res.Totals = append(res.Totals, *totals[t])
		}
	}
	return res, nil
}

// split walks the fee lines through the tiers in the order given. Each line's
// share is rounded on its own, because the share is tracked and released per
// encounter; the hospital keeps the exact remainder.
func (c DFContract) split() (DFContractResult, error) {
	res := DFContractResult{IncomeType: c.IncomeType, FixedSatang: c.FixedSatang}
	if _, known := tawiItem[c.IncomeType]; !known || checkAmount(c.FixedSatang) != nil || checkAmount(c.GuaranteeMinSatang) != nil {
		return res, ErrDFInput
	}
	for i, t := range c.Tiers {
		last := i == len(c.Tiers)-1
		if t.DoctorBps < 0 || t.DoctorBps > bpsDenominator || last != (t.UpToSatang == 0) || t.UpToSatang < 0 || t.UpToSatang > MaxSatang ||
			(i > 0 && !last && t.UpToSatang <= c.Tiers[i-1].UpToSatang) {
			return res, ErrDFTiers
		}
	}
	if len(c.Lines) > 0 && len(c.Tiers) == 0 {
		return res, ErrDFTiers
	}
	tier := 0
	for _, line := range c.Lines {
		if _, known := arAccount[line.PayerType]; !known || !refPattern.MatchString(line.EncounterRef) || line.FeeSatang <= 0 {
			return res, ErrDFInput
		}
		before := res.RevenueSatang
		var err error
		if res.RevenueSatang, err = addSatang(before, line.FeeSatang); err != nil {
			return res, err
		}
		var share int64
		for cum, left := before, line.FeeSatang; left > 0; {
			take := left
			if ceiling := c.Tiers[tier].UpToSatang; ceiling != 0 && cum+take > ceiling {
				take = ceiling - cum
			}
			if take == 0 {
				tier++
				continue
			}
			part, err := mulBps(take, c.Tiers[tier].DoctorBps)
			if err != nil {
				return res, err
			}
			share, cum, left = share+part, cum+take, left-take
		}
		res.DoctorShareSatang += share
		switch {
		case line.Collected:
			res.PayableShareSatang += share
		case line.PayerType == PayerSelfPay:
			res.AccruedSatang += share
		default:
			res.HeldInsuranceSatang += share
		}
	}
	res.HospitalShareSatang = res.RevenueSatang - res.DoctorShareSatang
	if c.GuaranteeMinSatang > res.DoctorShareSatang {
		res.GuaranteeTopUpSatang = c.GuaranteeMinSatang - res.DoctorShareSatang
	}
	payable, err := addSatang(c.FixedSatang, res.PayableShareSatang)
	if err == nil {
		payable, err = addSatang(payable, res.GuaranteeTopUpSatang)
	}
	res.PayableGrossSatang = payable
	return res, err
}

// annualPIT is the progressive tax on a year's net income.
func annualPIT(net int64) int64 {
	var tax, floor int64
	for _, band := range pitBands {
		top := net
		if band.upTo != 0 && top > band.upTo {
			top = band.upTo
		}
		if top > floor {
			part, _ := mulBps(top-floor, band.bps) // cannot fail: the rate is at most 35%
			tax += part
		}
		floor = band.upTo
		if band.upTo == 0 || net <= band.upTo {
			break
		}
	}
	return tax
}

// employmentWHT is the Sec. 50(1) withholding on one period's 40(1)/40(2) pay.
// Regular pay is annualised and its tax spread over the periods; variable pay
// (collected fee share, guarantee top-up) is taxed at once on the extra annual
// tax it causes.
//
// shortcut: the per-period division truncates and the satang left over is not
// carried to the last period of the year; payroll owns that year-end true-up.
func employmentWHT(regular, variable, periods, allowance int64) int64 {
	netOf := func(income int64) int64 {
		expense, _ := mulBps(income, expenseEmployBps) // cannot fail: 50%
		net := income - min(expense, expenseEmployCap) - allowance
		return max(net, 0)
	}
	base := annualPIT(netOf(regular * periods))
	return base/periods + annualPIT(netOf(regular*periods+variable)) - base
}

// allocateEmploymentWHT shares the pooled Sec. 50(1) tax between the doctor's
// 40(1) and 40(2) contracts by pay; the last one takes the remainder.
func allocateEmploymentWHT(contracts []DFContractResult, wht int64) error {
	var pool int64
	last := -1
	for i, c := range contracts {
		if c.WHTMethod == WHTProgressive {
			pool += c.PayableGrossSatang
			last = i
		}
	}
	left := wht
	for i := range contracts {
		c := &contracts[i]
		if c.WHTMethod != WHTProgressive || i == last || pool == 0 {
			continue
		}
		part, err := mulDivHalfUp(wht, c.PayableGrossSatang, pool)
		if err != nil {
			return err
		}
		c.WHTSatang = part
		left -= part
	}
	if last >= 0 {
		contracts[last].WHTSatang = left
	}
	return nil
}
