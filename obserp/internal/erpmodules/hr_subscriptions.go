package erpmodules

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"time"
)

// Thai payroll rules from January 2026.
const (
	// SSOWageCeilingSatang is the Social Security Act s.33 wage ceiling from
	// 1 January 2026 (it was 15,000 THB).
	SSOWageCeilingSatang = 17_500_00
	// SSOWageFloorSatang is the lowest wage contributions are computed on.
	SSOWageFloorSatang = 1_650_00
	// SSORateBps is each party's contribution rate: 5% from employee and employer.
	SSORateBps = 500
	// SSOMaxContributionSatang is the most either party pays in a month: 5% of 17,500 THB.
	SSOMaxContributionSatang = 875_00

	personalAllowanceSatang   = 60_000_00
	expenseDeductionCapSatang = 100_000_00 // the 50% employment-expense deduction stops here

	// Overtime and holiday rates under the Labour Protection Act s.61-63, in
	// basis points of the hourly wage.
	OTWeekdayBps   = 15_000 // overtime on a working day: 1.5x
	HolidayWorkBps = 20_000 // work on a holiday: 2x, of which a monthly salary already pays 1x
	HolidayOTBps   = 30_000 // overtime on a holiday: 3x

	maxMonthlySalarySatang = 100_000_000_00 // 100 million THB keeps every annual sum far inside int64
	maxOTMinutes           = 31 * 24 * 60
)

// pitBrackets is the Revenue Code s.48 progressive scale on annual net income.
var pitBrackets = []struct{ upTo, bps int64 }{
	{150_000_00, 0}, {300_000_00, 500}, {500_000_00, 1_000}, {750_000_00, 1_500},
	{1_000_000_00, 2_000}, {2_000_000_00, 2_500}, {5_000_000_00, 3_000}, {1 << 62, 3_500},
}

// OTRate is one overtime multiplier, in basis points of the hourly wage.
type OTRate struct {
	Kind    string `json:"kind"`
	RateBps int64  `json:"rate_bps"`
}

var otRates = []OTRate{{"weekday_ot", OTWeekdayBps}, {"holiday_work", HolidayWorkBps}, {"holiday_ot", HolidayOTBps}}

// Birth-related leave types under the Labour Protection Act (No. 9) B.E. 2568.
const (
	LeaveMaternity   = "maternity"
	LeavePaternity   = "paternity"
	LeaveNewbornCare = "newborn_care"
)

// HR, subscription and document refusals.
var (
	ErrPayrollPeriod   = refusal(ErrRejected, "payroll_period_unsupported", "the 2026 payroll rules cover periods 2026-01 to 2028-12")
	ErrPayrollLines    = refusal(ErrInvalid, "invalid_payroll_lines", "a payroll run needs 1-500 lines with each employee once")
	ErrSalaryRange     = refusal(ErrInvalid, "invalid_salary", "a monthly salary must be at least 1,650 THB and at most 100 million THB")
	ErrUnknownEmployee = refusal(ErrNotFound, "unknown_employee", "no employee has that id")
	ErrMaternityCap    = refusal(ErrRejected, "leave_cap_exceeded", "maternity leave is capped at 120 days per birth (LPA No. 9 B.E. 2568)")
	ErrPaternityCap    = refusal(ErrRejected, "leave_cap_exceeded", "paternity leave is capped at 15 days per birth (LPA No. 9 B.E. 2568)")
	ErrNewbornCareCap  = refusal(ErrRejected, "leave_cap_exceeded", "newborn care leave is capped at 15 days per birth (LPA No. 9 B.E. 2568)")
	ErrUnknownDocument = refusal(ErrNotFound, "unknown_document", "no controlled document has that code and version")
	ErrDraftPending    = refusal(ErrConflict, "draft_pending", "the document already has a version awaiting approval or activation")
	ErrVersionState    = refusal(ErrConflict, "version_state", "that version is not in the state this step needs")
	ErrSelfApproval    = refusal(ErrRejected, "self_approval", "the author of a version cannot approve it")
	ErrEffectiveDate   = refusal(ErrRejected, "effective_before_approval", "a version cannot take effect before it was approved")
	ErrBadHash         = refusal(ErrInvalid, "invalid_hash", "content_sha256 must be 64 lowercase hex characters")
)

// LeaveRule is one birth-related entitlement of LPA No. 9, counted per birth.
type LeaveRule struct {
	Type             string `json:"type"`
	CapDays          int    `json:"cap_days"`
	EmployerPaidDays int    `json:"employer_paid_days"`
	PayBps           int64  `json:"pay_bps"` // share of the daily wage the employer pays on paid days
	capErr           *Error
}

// leaveRules: maternity 120 days with the first 60 paid by the employer (the
// rest falls to social security), paternity 15 paid days, and 15 days at half
// pay to care for a newborn who is ill.
var leaveRules = []LeaveRule{
	{LeaveMaternity, 120, 60, 10_000, ErrMaternityCap},
	{LeavePaternity, 15, 15, 10_000, ErrPaternityCap},
	{LeaveNewbornCare, 15, 15, 5_000, ErrNewbornCareCap},
}

// Employee is one person on the roster; demo names are synthetic.
type Employee struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Position            string `json:"position"`
	Department          string `json:"department"`
	MonthlySalarySatang int64  `json:"monthly_salary_satang"`
}

// PayrollLineRequest is one employee's month: salary plus overtime minutes.
type PayrollLineRequest struct {
	EmployeeRef         string `json:"employee_ref"`
	MonthlySalarySatang int64  `json:"monthly_salary_satang"`
	OTWeekdayMinutes    int64  `json:"ot_weekday_minutes,omitempty"`
	HolidayWorkMinutes  int64  `json:"holiday_work_minutes,omitempty"`
	HolidayOTMinutes    int64  `json:"holiday_ot_minutes,omitempty"`
}

// PayrollRequest asks for one month's payslips.
type PayrollRequest struct {
	Period string               `json:"period"` // YYYY-MM
	Lines  []PayrollLineRequest `json:"lines"`
}

// Payslip is one employee's computed month.
type Payslip struct {
	EmployeeRef               string `json:"employee_ref"`
	MonthlySalarySatang       int64  `json:"monthly_salary_satang"`
	OTPaySatang               int64  `json:"ot_pay_satang"`
	GrossSatang               int64  `json:"gross_satang"`
	SSOWageBaseSatang         int64  `json:"sso_wage_base_satang"`
	SSOEmployeeSatang         int64  `json:"sso_employee_satang"`
	SSOEmployerSatang         int64  `json:"sso_employer_satang"`
	AnnualTaxableIncomeSatang int64  `json:"annual_taxable_income_satang"` // salary basis, before overtime
	AnnualTaxSatang           int64  `json:"annual_tax_satang"`            // salary basis, before overtime
	WHTSatang                 int64  `json:"wht_satang"`                   // PND1 withholding for this month
	NetPaySatang              int64  `json:"net_pay_satang"`
}

// PayrollRun is one month's payslips and totals.
type PayrollRun struct {
	Period                   string    `json:"period"`
	Payslips                 []Payslip `json:"payslips"`
	GrossSatang              int64     `json:"gross_satang"`
	SSOEmployeeSatang        int64     `json:"sso_employee_satang"`
	SSOEmployerSatang        int64     `json:"sso_employer_satang"`
	WHTSatang                int64     `json:"wht_satang"`
	NetPaySatang             int64     `json:"net_pay_satang"`
	SSOWageCeilingSatang     int64     `json:"sso_wage_ceiling_satang"`
	SSOMaxContributionSatang int64     `json:"sso_max_contribution_satang"`
}

// LeaveRequest records birth-related leave for a rostered employee.
type LeaveRequest struct {
	EmployeeID     string `json:"employee_id"`
	LeaveType      string `json:"leave_type"`
	StartDate      string `json:"start_date"`
	Days           int    `json:"days"`
	ChildBirthDate string `json:"child_birth_date"` // the birth the entitlement is counted against
}

// LeaveRecord is recorded leave with what the employer pays for it.
type LeaveRecord struct {
	ID                string `json:"id"`
	EmployeeID        string `json:"employee_id"`
	LeaveType         string `json:"leave_type"`
	StartDate         string `json:"start_date"`
	Days              int    `json:"days"`
	ChildBirthDate    string `json:"child_birth_date"`
	EmployerPaidDays  int    `json:"employer_paid_days"`
	PayBps            int64  `json:"pay_bps"`
	EmployerPaySatang int64  `json:"employer_pay_satang"`
	UsedDays          int    `json:"used_days"` // for this birth, this record included
	RemainingDays     int    `json:"remaining_days"`
	RecordedOn        string `json:"recorded_on"`
}

// ShiftDef is one 8-hour shift of the 24/7 roster, in Bangkok time.
type ShiftDef struct {
	Code      string `json:"code"`
	StartHour int    `json:"start_hour"`
	Hours     int    `json:"hours"`
}

var shiftDefs = []ShiftDef{{"morning", 7, 8}, {"afternoon", 15, 8}, {"night", 23, 8}}

// minRestHours is the house rule for rest between two shifts.
const minRestHours = 8

// WardMinimum is the least staff a ward needs per shift: morning, afternoon, night.
type WardMinimum struct {
	Ward string `json:"ward"`
	Min  [3]int `json:"min"`
}

// ShiftAssignment puts one employee on one shift.
type ShiftAssignment struct {
	Date       string `json:"date"`
	Shift      string `json:"shift"`
	Ward       string `json:"ward"`
	EmployeeID string `json:"employee_id"`
}

// CoverageRow compares a ward shift's staff with its minimum.
type CoverageRow struct {
	Date     string `json:"date"`
	Ward     string `json:"ward"`
	Shift    string `json:"shift"`
	Required int    `json:"required"`
	Assigned int    `json:"assigned"`
	Short    bool   `json:"short"`
}

// RosterViolation is one broken roster rule.
type RosterViolation struct {
	Date       string `json:"date"`
	EmployeeID string `json:"employee_id"`
	Rule       string `json:"rule"` // overlapping_shifts, insufficient_rest, on_leave, credential_expired
}

// RosterView is the roster with its coverage and rule checks.
type RosterView struct {
	Shifts       []ShiftDef        `json:"shifts"`
	WardMinimums []WardMinimum     `json:"ward_minimums"`
	Assignments  []ShiftAssignment `json:"assignments"`
	Coverage     []CoverageRow     `json:"coverage"`
	Violations   []RosterViolation `json:"violations"`
}

// Credential is a licence or certificate JCI staff qualification (SQE) tracks.
type Credential struct {
	EmployeeID string `json:"employee_id"`
	Kind       string `json:"kind"` // nursing_license, clinical_privileges, pharmacy_license, bls, acls
	Number     string `json:"number"`
	Expiry     string `json:"expiry"`
}

// CredentialStatus is a credential's expiry state.
type CredentialStatus struct {
	Credential
	DaysLeft int    `json:"days_left"`
	Status   string `json:"status"` // expired, expiring (within 90 days), valid
}

const credentialAlertDays = 90

var subscriptionIntervals = map[string]int{"monthly": 1, "quarterly": 3, "annual": 12}

// Subscription is a recurring contract, such as a longstay residence package.
type Subscription struct {
	ID           string `json:"id"`
	Customer     string `json:"customer"`
	Plan         string `json:"plan"`
	Interval     string `json:"interval"` // monthly, quarterly or annual
	FeeSatang    int64  `json:"fee_satang"`
	StartDate    string `json:"start_date"`
	Status       string `json:"status"` // active or cancelled
	CyclesBilled int    `json:"cycles_billed"`
}

// SubscriptionInvoice bills one cycle.
type SubscriptionInvoice struct {
	No             string `json:"no"`
	SubscriptionID string `json:"subscription_id"`
	Customer       string `json:"customer"`
	PeriodStart    string `json:"period_start"`
	PeriodEnd      string `json:"period_end"`
	AmountSatang   int64  `json:"amount_satang"`
}

// SubscriptionStatus is a subscription with its next bill and monthly value.
type SubscriptionStatus struct {
	Subscription
	NextBillingDate string `json:"next_billing_date,omitempty"`
	MRRSatang       int64  `json:"mrr_satang"`
}

// SubscriptionsView is recurring revenue: ARR is exact, MRR is ARR / 12 rounded half up.
type SubscriptionsView struct {
	Subscriptions []SubscriptionStatus  `json:"subscriptions"`
	Active        int                   `json:"active"`
	MRRSatang     int64                 `json:"mrr_satang"`
	ARRSatang     int64                 `json:"arr_satang"`
	Invoices      []SubscriptionInvoice `json:"invoices"` // newest first
}

// Controlled document version states.
const (
	DocDraft      = "draft"
	DocApproved   = "approved"
	DocActive     = "active"
	DocSuperseded = "superseded"
)

// reviewIntervalMonths is the house review cycle of an active document.
const reviewIntervalMonths = 12

// DocVersion is one immutable version of a controlled document; only its
// lifecycle fields change, and content changes are new versions.
type DocVersion struct {
	Version       int    `json:"version"`
	Status        string `json:"status"`
	ContentSHA256 string `json:"content_sha256"`
	Author        string `json:"author"`
	Approver      string `json:"approver,omitempty"`
	ApprovedOn    string `json:"approved_on,omitempty"`
	EffectiveOn   string `json:"effective_on,omitempty"`
	ReviewDue     string `json:"review_due,omitempty"`
}

// ControlledDocument is an SOP or policy with its full version history.
type ControlledDocument struct {
	Code       string       `json:"code"`
	Title      string       `json:"title"`
	Department string       `json:"department"`
	Versions   []DocVersion `json:"versions"`
}

// DocumentStatus is a document with its active version and review state.
type DocumentStatus struct {
	ControlledDocument
	ActiveVersion  int    `json:"active_version"` // 0 when none
	PendingVersion int    `json:"pending_version,omitempty"`
	ReviewDue      string `json:"review_due,omitempty"`
	ReviewStatus   string `json:"review_status"` // overdue, due (within 30 days), ok, none
}

// HROverview is the HR, subscription and document part of the overview.
type HROverview struct {
	Employees     []Employee         `json:"employees"`
	Payroll       PayrollRun         `json:"payroll"`
	SavedPayroll  []PayrollRun       `json:"saved_payroll"`
	OTRates       []OTRate           `json:"ot_rates"`
	LeaveRules    []LeaveRule        `json:"leave_rules"`
	Leave         []LeaveRecord      `json:"leave"` // newest first
	Roster        RosterView         `json:"roster"`
	Credentials   []CredentialStatus `json:"credentials"` // soonest expiry first
	Subscriptions SubscriptionsView  `json:"subscriptions"`
	Documents     []DocumentStatus   `json:"documents"`
}

type people struct {
	employees   []Employee
	payroll     []PayrollLineRequest // this month's inputs for the roster
	savedPayroll []PayrollRun
	leave       []LeaveRecord
	wards       []WardMinimum
	shifts      []ShiftAssignment
	credentials []Credential
	subs        []Subscription
	subInvoices []SubscriptionInvoice
	documents   []ControlledDocument
}

// checkPayrollPeriod accepts the months the 17,500 THB ceiling covers.
// shortcut: one rule set from 2026-01; add the next ceiling step before
// accepting periods after 2028.
func checkPayrollPeriod(period string) error {
	if _, err := periodEnd(period); err != nil {
		return err
	}
	if period < "2026-01" || period > "2028-12" {
		return ErrPayrollPeriod
	}
	return nil
}

// CalculatePayroll computes a month's payslips under the 2026 rules. It stores nothing.
func CalculatePayroll(req PayrollRequest) (PayrollRun, error) {
	if err := checkPayrollPeriod(req.Period); err != nil {
		return PayrollRun{}, err
	}
	if len(req.Lines) == 0 || len(req.Lines) > 500 {
		return PayrollRun{}, ErrPayrollLines
	}
	run := PayrollRun{
		Period: req.Period, Payslips: make([]Payslip, 0, len(req.Lines)),
		SSOWageCeilingSatang: SSOWageCeilingSatang, SSOMaxContributionSatang: SSOMaxContributionSatang,
	}
	seen := map[string]bool{}
	for _, l := range req.Lines {
		if err := checkRef(l.EmployeeRef); err != nil {
			return PayrollRun{}, err
		}
		if seen[l.EmployeeRef] {
			return PayrollRun{}, ErrPayrollLines
		}
		seen[l.EmployeeRef] = true
		p, err := payslip(l)
		if err != nil {
			return PayrollRun{}, err
		}
		// At most 500 lines far below MaxSatang each, so the totals stay exact.
		run.Payslips = append(run.Payslips, p)
		run.GrossSatang += p.GrossSatang
		run.SSOEmployeeSatang += p.SSOEmployeeSatang
		run.SSOEmployerSatang += p.SSOEmployerSatang
		run.WHTSatang += p.WHTSatang
		run.NetPaySatang += p.NetPaySatang
	}
	return run, nil
}

func payslip(l PayrollLineRequest) (Payslip, error) {
	salary := l.MonthlySalarySatang
	if salary < SSOWageFloorSatang || salary > maxMonthlySalarySatang {
		return Payslip{}, ErrSalaryRange
	}
	for _, m := range []int64{l.OTWeekdayMinutes, l.HolidayWorkMinutes, l.HolidayOTMinutes} {
		if m < 0 || m > maxOTMinutes {
			return Payslip{}, ErrBadQuantity
		}
	}
	// A monthly employee's hourly wage is salary / 30 days / 8 hours (LPA s.68).
	// Holiday work adds 1x because the monthly salary already pays the holiday.
	otBps := l.OTWeekdayMinutes*OTWeekdayBps + l.HolidayWorkMinutes*(HolidayWorkBps-bpsDenominator) + l.HolidayOTMinutes*HolidayOTBps
	otPay, err := mulDiv(salary, otBps, 30*8*60*bpsDenominator)
	if err != nil {
		return Payslip{}, err
	}
	// Contributions are on wages for normal hours, so overtime is left out, and
	// are whole baht: under 50 satang rounds down, 50 satang or more rounds up.
	base := min(max(salary, SSOWageFloorSatang), SSOWageCeilingSatang)
	ssoBaht, err := mulDiv(base, SSORateBps, bpsDenominator*100)
	if err != nil {
		return Payslip{}, err
	}
	sso := ssoBaht * 100
	// PND1: annualise the salary, tax it on the progressive scale and withhold a
	// twelfth. Overtime is irregular pay, so it is not annualised: this month
	// also withholds the extra annual tax it causes.
	regular := salary * 12
	taxable := taxableIncome(regular, sso*12)
	taxRegular := annualTax(taxable)
	taxWithOT := annualTax(taxableIncome(regular+otPay, sso*12))
	monthly, err := mulDiv(taxRegular, 1, 12)
	if err != nil {
		return Payslip{}, err
	}
	wht := monthly + taxWithOT - taxRegular
	gross := salary + otPay
	return Payslip{
		EmployeeRef: l.EmployeeRef, MonthlySalarySatang: salary, OTPaySatang: otPay, GrossSatang: gross,
		SSOWageBaseSatang: base, SSOEmployeeSatang: sso, SSOEmployerSatang: sso,
		AnnualTaxableIncomeSatang: taxable, AnnualTaxSatang: taxRegular, WHTSatang: wht,
		NetPaySatang: gross - sso - wht,
	}, nil
}

// taxableIncome is annual employment income less the 50% expense deduction
// (at most 100,000 THB), the 60,000 THB personal allowance and the
// employee's social security contributions.
func taxableIncome(income, sso int64) int64 {
	expense := min(income/2, expenseDeductionCapSatang)
	return max(income-expense-personalAllowanceSatang-sso, 0)
}

// annualTax applies the progressive scale, rounding the total half up to the satang.
func annualTax(net int64) int64 {
	var num, lower int64
	for _, b := range pitBrackets {
		if net <= lower {
			break
		}
		num += (min(net, b.upTo) - lower) * b.bps
		lower = b.upTo
	}
	return (num + bpsDenominator/2) / bpsDenominator
}

// RecordLeave records maternity, paternity or newborn-care leave for a rostered
// employee. The LPA No. 9 cap is counted per birth across every record, and the
// employer pays its share of the daily wage (salary / 30) for the paid days
// still left.
func (b *Book) RecordLeave(req LeaveRequest, now time.Time) (LeaveRecord, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.hr.recordLeave(req, BusinessDate(now))
}

func (p *people) recordLeave(req LeaveRequest, today string) (LeaveRecord, error) {
	if err := checkRef(req.EmployeeID); err != nil {
		return LeaveRecord{}, err
	}
	r := slices.IndexFunc(leaveRules, func(r LeaveRule) bool { return r.Type == req.LeaveType })
	if r < 0 {
		return LeaveRecord{}, ErrBadChoice
	}
	if err := checkDate(req.StartDate); err != nil {
		return LeaveRecord{}, err
	}
	if err := checkDate(req.ChildBirthDate); err != nil {
		return LeaveRecord{}, err
	}
	if req.Days < 1 || req.Days > 366 {
		return LeaveRecord{}, ErrBadQuantity
	}
	e := slices.IndexFunc(p.employees, func(e Employee) bool { return e.ID == req.EmployeeID })
	if e < 0 {
		return LeaveRecord{}, ErrUnknownEmployee
	}
	rule := leaveRules[r]
	used, paidUsed := 0, 0
	for _, l := range p.leave {
		if l.EmployeeID == req.EmployeeID && l.LeaveType == req.LeaveType && l.ChildBirthDate == req.ChildBirthDate {
			used += l.Days
			paidUsed += l.EmployerPaidDays
		}
	}
	if used+req.Days > rule.CapDays {
		return LeaveRecord{}, rule.capErr
	}
	if err := room(len(p.leave)); err != nil {
		return LeaveRecord{}, err
	}
	paid := min(req.Days, rule.EmployerPaidDays-paidUsed)
	pay, err := mulDiv(p.employees[e].MonthlySalarySatang, int64(paid)*rule.PayBps, 30*bpsDenominator)
	if err != nil {
		return LeaveRecord{}, err
	}
	rec := LeaveRecord{
		ID: fmt.Sprintf("LV-%05d", len(p.leave)+1), EmployeeID: req.EmployeeID, LeaveType: req.LeaveType,
		StartDate: req.StartDate, Days: req.Days, ChildBirthDate: req.ChildBirthDate,
		EmployerPaidDays: paid, PayBps: rule.PayBps, EmployerPaySatang: pay,
		UsedDays: used + req.Days, RemainingDays: rule.CapDays - used - req.Days, RecordedOn: today,
	}
	p.leave = append(p.leave, rec)
	return rec, nil
}

// shiftSpan is a shift's start and end instant.
func shiftSpan(a ShiftAssignment) (time.Time, time.Time) {
	i := slices.IndexFunc(shiftDefs, func(s ShiftDef) bool { return s.Code == a.Shift })
	start := day(a.Date).Add(time.Duration(shiftDefs[i].StartHour) * time.Hour)
	return start, start.Add(time.Duration(shiftDefs[i].Hours) * time.Hour)
}

func (p *people) assign(a ShiftAssignment) error {
	if err := checkDate(a.Date); err != nil {
		return err
	}
	if !slices.ContainsFunc(shiftDefs, func(s ShiftDef) bool { return s.Code == a.Shift }) ||
		!slices.ContainsFunc(p.wards, func(w WardMinimum) bool { return w.Ward == a.Ward }) {
		return ErrBadChoice
	}
	if !slices.ContainsFunc(p.employees, func(e Employee) bool { return e.ID == a.EmployeeID }) {
		return ErrUnknownEmployee
	}
	p.shifts = append(p.shifts, a)
	return nil
}

// roster checks coverage per ward and shift against the minimums, and per
// employee: overlapping shifts, less than minRestHours between shifts, shifts
// during recorded leave, and shifts worked on an expired credential (reported
// once, on the first such date).
func (p *people) roster() RosterView {
	v := RosterView{
		Shifts: append([]ShiftDef{}, shiftDefs...), WardMinimums: append([]WardMinimum{}, p.wards...),
		Assignments: append([]ShiftAssignment{}, p.shifts...), Coverage: []CoverageRow{}, Violations: []RosterViolation{},
	}
	count := map[[3]string]int{}
	var dates []string
	byEmployee := map[string][]ShiftAssignment{}
	for _, a := range p.shifts {
		count[[3]string{a.Date, a.Ward, a.Shift}]++
		if !slices.Contains(dates, a.Date) {
			dates = append(dates, a.Date)
		}
		byEmployee[a.EmployeeID] = append(byEmployee[a.EmployeeID], a)
	}
	slices.Sort(dates)
	for _, d := range dates {
		for _, w := range p.wards {
			for i, s := range shiftDefs {
				n := count[[3]string{d, w.Ward, s.Code}]
				v.Coverage = append(v.Coverage, CoverageRow{Date: d, Ward: w.Ward, Shift: s.Code, Required: w.Min[i], Assigned: n, Short: n < w.Min[i]})
			}
		}
	}
	for id, shifts := range byEmployee {
		slices.SortFunc(shifts, func(x, y ShiftAssignment) int {
			xs, _ := shiftSpan(x)
			ys, _ := shiftSpan(y)
			return xs.Compare(ys)
		})
		credentialFlagged := false
		for i, a := range shifts {
			if i > 0 {
				_, prevEnd := shiftSpan(shifts[i-1])
				start, _ := shiftSpan(a)
				switch rest := start.Sub(prevEnd); {
				case rest < 0:
					v.Violations = append(v.Violations, RosterViolation{a.Date, id, "overlapping_shifts"})
				case rest < minRestHours*time.Hour:
					v.Violations = append(v.Violations, RosterViolation{a.Date, id, "insufficient_rest"})
				}
			}
			if slices.ContainsFunc(p.leave, func(l LeaveRecord) bool {
				return l.EmployeeID == id && l.StartDate <= a.Date && a.Date <= addDays(l.StartDate, l.Days-1)
			}) {
				v.Violations = append(v.Violations, RosterViolation{a.Date, id, "on_leave"})
			}
			if !credentialFlagged && slices.ContainsFunc(p.credentials, func(c Credential) bool { return c.EmployeeID == id && c.Expiry < a.Date }) {
				v.Violations = append(v.Violations, RosterViolation{a.Date, id, "credential_expired"})
				credentialFlagged = true
			}
		}
	}
	slices.SortFunc(v.Violations, func(x, y RosterViolation) int {
		return cmp.Or(cmp.Compare(x.Date, y.Date), cmp.Compare(x.EmployeeID, y.EmployeeID), cmp.Compare(x.Rule, y.Rule))
	})
	return v
}

func (p *people) addCredential(c Credential) error {
	if err := checkRef(c.EmployeeID); err != nil {
		return err
	}
	if err := checkRef(c.Number); err != nil {
		return err
	}
	if !slices.Contains([]string{"nursing_license", "clinical_privileges", "pharmacy_license", "bls", "acls"}, c.Kind) {
		return ErrBadChoice
	}
	if err := checkDate(c.Expiry); err != nil {
		return err
	}
	p.credentials = append(p.credentials, c)
	return nil
}

func (p *people) addSubscription(s Subscription) error {
	if err := checkRef(s.ID); err != nil {
		return err
	}
	for _, text := range []string{s.Customer, s.Plan} {
		if err := checkText(text, 120); err != nil {
			return err
		}
	}
	if _, ok := subscriptionIntervals[s.Interval]; !ok || (s.Status != "active" && s.Status != "cancelled") {
		return ErrBadChoice
	}
	if s.FeeSatang <= 0 || s.FeeSatang > maxMonthlySalarySatang {
		return ErrBadAmount
	}
	if err := checkDate(s.StartDate); err != nil {
		return err
	}
	s.CyclesBilled = 0
	p.subs = append(p.subs, s)
	return nil
}

// runBilling invoices every cycle of an active subscription that has started
// on or before today. Cycle dates count from the start date, so a contract
// starting on the 31st bills on each month's last day without drifting, and a
// second run on the same day bills nothing twice.
func (p *people) runBilling(today string) (int, error) {
	billed := 0
	for i := range p.subs {
		s := &p.subs[i]
		months := subscriptionIntervals[s.Interval]
		for s.Status == "active" {
			start := addMonths(s.StartDate, s.CyclesBilled*months)
			if start > today {
				break
			}
			if err := room(len(p.subInvoices)); err != nil {
				return billed, err
			}
			p.subInvoices = append(p.subInvoices, SubscriptionInvoice{
				No: fmt.Sprintf("SUB-INV-%05d", len(p.subInvoices)+1), SubscriptionID: s.ID, Customer: s.Customer,
				PeriodStart: start, PeriodEnd: addDays(addMonths(s.StartDate, (s.CyclesBilled+1)*months), -1), AmountSatang: s.FeeSatang,
			})
			s.CyclesBilled++
			billed++
		}
	}
	return billed, nil
}

func (p *people) subscriptionsView() SubscriptionsView {
	v := SubscriptionsView{Subscriptions: []SubscriptionStatus{}, Invoices: newest(p.subInvoices, overviewLimit)}
	for _, s := range p.subs {
		st := SubscriptionStatus{Subscription: s}
		if s.Status == "active" {
			months := int64(subscriptionIntervals[s.Interval])
			st.NextBillingDate = addMonths(s.StartDate, s.CyclesBilled*int(months))
			st.MRRSatang = (s.FeeSatang + months/2) / months
			v.ARRSatang += s.FeeSatang * (12 / months)
			v.Active++
		}
		v.Subscriptions = append(v.Subscriptions, st)
	}
	v.MRRSatang = (v.ARRSatang + 6) / 12
	return v
}

var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// draftDocument opens the next version of a document (creating the document on
// its first version). Only one version may be in flight at a time.
func (p *people) draftDocument(code, title, department, contentSHA256, author string) (DocVersion, error) {
	if err := checkRef(code); err != nil {
		return DocVersion{}, err
	}
	if err := checkRef(author); err != nil {
		return DocVersion{}, err
	}
	if !hashPattern.MatchString(contentSHA256) {
		return DocVersion{}, ErrBadHash
	}
	i := slices.IndexFunc(p.documents, func(d ControlledDocument) bool { return d.Code == code })
	if i < 0 {
		if err := checkText(title, 160); err != nil {
			return DocVersion{}, err
		}
		if err := checkText(department, 80); err != nil {
			return DocVersion{}, err
		}
		p.documents = append(p.documents, ControlledDocument{Code: code, Title: title, Department: department})
		i = len(p.documents) - 1
	}
	d := &p.documents[i]
	if slices.ContainsFunc(d.Versions, func(v DocVersion) bool { return v.Status == DocDraft || v.Status == DocApproved }) {
		return DocVersion{}, ErrDraftPending
	}
	v := DocVersion{Version: len(d.Versions) + 1, Status: DocDraft, ContentSHA256: contentSHA256, Author: author}
	d.Versions = append(d.Versions, v)
	return v, nil
}

func (p *people) version(code string, n int) (*ControlledDocument, *DocVersion) {
	i := slices.IndexFunc(p.documents, func(d ControlledDocument) bool { return d.Code == code })
	if i < 0 || n < 1 || n > len(p.documents[i].Versions) {
		return nil, nil
	}
	return &p.documents[i], &p.documents[i].Versions[n-1]
}

// approveDocument is the checker step: someone other than the author approves a draft.
func (p *people) approveDocument(code string, n int, approver, today string) (DocVersion, error) {
	_, v := p.version(code, n)
	if v == nil {
		return DocVersion{}, ErrUnknownDocument
	}
	if err := checkRef(approver); err != nil {
		return DocVersion{}, err
	}
	if v.Status != DocDraft {
		return DocVersion{}, ErrVersionState
	}
	if approver == v.Author {
		return DocVersion{}, ErrSelfApproval
	}
	v.Status, v.Approver, v.ApprovedOn = DocApproved, approver, today
	return *v, nil
}

// activateDocument puts an approved version into force, supersedes the version
// it replaces, and sets the next review date.
func (p *people) activateDocument(code string, n int, effectiveOn string) (DocVersion, error) {
	d, v := p.version(code, n)
	if v == nil {
		return DocVersion{}, ErrUnknownDocument
	}
	if err := checkDate(effectiveOn); err != nil {
		return DocVersion{}, err
	}
	if v.Status != DocApproved {
		return DocVersion{}, ErrVersionState
	}
	if effectiveOn < v.ApprovedOn {
		return DocVersion{}, ErrEffectiveDate
	}
	for j := range d.Versions {
		if d.Versions[j].Status == DocActive {
			d.Versions[j].Status = DocSuperseded
		}
	}
	v.Status, v.EffectiveOn, v.ReviewDue = DocActive, effectiveOn, addMonths(effectiveOn, reviewIntervalMonths)
	return *v, nil
}

func documentStatus(d ControlledDocument, today string) DocumentStatus {
	d.Versions = slices.Clone(d.Versions) // lifecycle fields change later; hand out a copy
	st := DocumentStatus{ControlledDocument: d, ReviewStatus: "none"}
	for _, v := range d.Versions {
		switch v.Status {
		case DocActive:
			st.ActiveVersion, st.ReviewDue = v.Version, v.ReviewDue
		case DocDraft, DocApproved:
			st.PendingVersion = v.Version
		}
	}
	if st.ReviewDue != "" {
		switch left := daysBetween(today, st.ReviewDue); {
		case left < 0:
			st.ReviewStatus = "overdue"
		case left <= 30:
			st.ReviewStatus = "due"
		default:
			st.ReviewStatus = "ok"
		}
	}
	return st
}

func (p *people) overview(today string) (HROverview, error) {
	ov := HROverview{
		Employees: append([]Employee{}, p.employees...),
		Payroll: PayrollRun{
			Period: today[:7], Payslips: []Payslip{},
			SSOWageCeilingSatang: SSOWageCeilingSatang, SSOMaxContributionSatang: SSOMaxContributionSatang,
		},
		OTRates: append([]OTRate{}, otRates...), LeaveRules: append([]LeaveRule{}, leaveRules...),
		SavedPayroll: newest(p.savedPayroll, overviewLimit),
		Leave: newest(p.leave, overviewLimit), Roster: p.roster(), Credentials: []CredentialStatus{},
		Subscriptions: p.subscriptionsView(), Documents: []DocumentStatus{},
	}
	// Outside the rule window the overview shows an empty run rather than failing.
	if len(p.payroll) > 0 && checkPayrollPeriod(today[:7]) == nil {
		run, err := CalculatePayroll(PayrollRequest{Period: today[:7], Lines: p.payroll})
		if err != nil {
			return HROverview{}, err
		}
		ov.Payroll = run
	}
	for _, c := range p.credentials {
		st := CredentialStatus{Credential: c, DaysLeft: daysBetween(today, c.Expiry), Status: "valid"}
		switch {
		case st.DaysLeft < 0:
			st.Status = "expired"
		case st.DaysLeft <= credentialAlertDays:
			st.Status = "expiring"
		}
		ov.Credentials = append(ov.Credentials, st)
	}
	slices.SortFunc(ov.Credentials, func(x, y CredentialStatus) int {
		return cmp.Or(cmp.Compare(x.Expiry, y.Expiry), cmp.Compare(x.EmployeeID, y.EmployeeID), cmp.Compare(x.Kind, y.Kind))
	})
	for _, d := range p.documents {
		ov.Documents = append(ov.Documents, documentStatus(d, today))
	}
	return ov, nil
}

// seedPeople builds a 20-person roster with a payroll month that spans the SSO
// ceiling, birth-related leave, a 7-day ICU and ER roster with one gap, one
// short rest and one expired BLS card, credential alerts, longstay
// subscriptions billed to date, and SOPs at every lifecycle step.
func seedPeople(b *Book, now time.Time) error {
	p := &b.hr
	today := BusinessDate(now)
	at := func(days int) string { return addDays(today, days) }
	p.employees = []Employee{
		{"EMP-001", "นพ.อนันต์ ก.", "Physician - internal medicine", "IPD-MED", 180_000_00},
		{"EMP-002", "พว.มาลี ส.", "Registered nurse", "ICU", 32_000_00},
		{"EMP-003", "พว.วรรณา ช.", "Registered nurse", "ICU", 30_000_00},
		{"EMP-004", "พว.นิตยา ร.", "Registered nurse", "ICU", 28_500_00},
		{"EMP-005", "พว.จันทร์เพ็ญ ล.", "Registered nurse", "ICU", 27_000_00},
		{"EMP-006", "พว.ศิริพร อ.", "Registered nurse", "ICU", 26_500_00},
		{"EMP-007", "พว.ปราณี ม.", "Registered nurse", "ICU", 25_000_00},
		{"EMP-008", "พว.อรุณี ท.", "Registered nurse", "ICU", 24_000_00},
		{"EMP-009", "พว.เพ็ญศรี ค.", "Registered nurse", "ICU", 23_500_00},
		{"EMP-010", "พว.กมลวรรณ บ.", "Registered nurse", "ER", 26_000_00},
		{"EMP-011", "พว.ธิดา ว.", "Registered nurse", "ER", 25_500_00},
		{"EMP-012", "พว.เยาวลักษณ์ ศ.", "Registered nurse", "ER", 24_500_00},
		{"EMP-013", "พว.ชลธิชา ห.", "Registered nurse", "ER", 23_500_00},
		{"EMP-014", "พว.สุดา ป.", "Registered nurse", "ICU", 28_500_00},
		{"EMP-015", "ภก.กัญญา ว.", "Pharmacist", "PHARMACY", 45_000_00},
		{"EMP-016", "นายสมศักดิ์ จ.", "Porter", "SUPPORT", 12_000_00},
		{"EMP-017", "นายวิชัย ด.", "Ambulance driver", "FLEET", 15_000_00},
		{"EMP-018", "นางสาวพิมพ์ ร.", "Quality manager", "QUALITY", 65_000_00},
		{"EMP-019", "นายชัย ล.", "Biomedical engineer", "BIOMED", 38_000_00},
		{"EMP-020", "นางสาวอร ม.", "Patient service officer", "OPD", 17_500_00},
	}
	overtime := map[string][3]int64{ // weekday OT, holiday work, holiday OT minutes
		"EMP-002": {960, 0, 0}, "EMP-005": {480, 0, 0}, "EMP-010": {0, 480, 120}, "EMP-011": {0, 480, 0},
	}
	for _, e := range p.employees {
		ot := overtime[e.ID]
		p.payroll = append(p.payroll, PayrollLineRequest{
			EmployeeRef: e.ID, MonthlySalarySatang: e.MonthlySalarySatang,
			OTWeekdayMinutes: ot[0], HolidayWorkMinutes: ot[1], HolidayOTMinutes: ot[2],
		})
	}
	for _, l := range []LeaveRequest{
		{EmployeeID: "EMP-012", LeaveType: LeaveMaternity, StartDate: at(-215), Days: 120, ChildBirthDate: at(-200)},
		{EmployeeID: "EMP-012", LeaveType: LeaveNewbornCare, StartDate: at(-95), Days: 5, ChildBirthDate: at(-200)},
		{EmployeeID: "EMP-014", LeaveType: LeaveMaternity, StartDate: at(-50), Days: 90, ChildBirthDate: at(-40)},
		{EmployeeID: "EMP-017", LeaveType: LeavePaternity, StartDate: at(-18), Days: 5, ChildBirthDate: at(-20)},
	} {
		if _, err := p.recordLeave(l, l.StartDate); err != nil {
			return err
		}
	}
	p.wards = []WardMinimum{{"ICU", [3]int{2, 2, 2}}, {"ER", [3]int{1, 1, 1}}}
	// Rotations that never break the rest rule: eight ICU nurses on
	// M,M,A,A,N,N,off,off and four ER nurses on M,A,N,off, staggered by a day.
	icu := []string{"EMP-002", "EMP-003", "EMP-004", "EMP-005", "EMP-006", "EMP-007", "EMP-008", "EMP-009"}
	er := []string{"EMP-010", "EMP-011", "EMP-012", "EMP-013"}
	icuCycle := []string{"morning", "morning", "afternoon", "afternoon", "night", "night", "", ""}
	erCycle := []string{"morning", "afternoon", "night", ""}
	var plan []ShiftAssignment
	for d := range 7 {
		for k, id := range icu {
			// The gap: a night shift on day 3 left unfilled after a sick call.
			if shift := icuCycle[(d+k)%8]; shift != "" && !(d == 3 && shift == "night" && k == 1) {
				plan = append(plan, ShiftAssignment{at(d), shift, "ICU", id})
			}
		}
		for k, id := range er {
			if shift := erCycle[(d+k)%4]; shift != "" {
				plan = append(plan, ShiftAssignment{at(d), shift, "ER", id})
			}
		}
	}
	// The short rest: EMP-010 works night on day 2 and covers the morning after.
	plan = append(plan, ShiftAssignment{at(3), "morning", "ER", "EMP-010"})
	for _, a := range plan {
		if err := p.assign(a); err != nil {
			return err
		}
	}
	for _, c := range []Credential{
		{"EMP-001", "clinical_privileges", "PRIV-63-0101", at(60)},
		{"EMP-001", "acls", "ACLS-25-3381", at(400)},
		{"EMP-005", "bls", "BLS-24-1102", at(-1)},
		{"EMP-011", "nursing_license", "TNMC-4511-0778", at(25)},
		{"EMP-014", "nursing_license", "TNMC-4605-1290", at(700)},
		{"EMP-015", "pharmacy_license", "PCT-38812", at(1500)},
	} {
		if err := p.addCredential(c); err != nil {
			return err
		}
	}
	for i, id := range append(append([]string{}, icu...), er...) {
		if id == "EMP-011" { // listed above: her licence is up for renewal
			continue
		}
		if err := p.addCredential(Credential{id, "nursing_license", fmt.Sprintf("TNMC-%04d-%04d", 4400+i, 1000+i*37), at(300 + i*90)}); err != nil {
			return err
		}
	}
	month := firstOfMonth(today)
	for _, s := range []Subscription{
		{ID: "SUB-0001", Customer: "Resident R-1001", Plan: "Assisted living - premium suite", Interval: "monthly", FeeSatang: 85_000_00, StartDate: at(-95), Status: "active"},
		{ID: "SUB-0002", Customer: "Resident R-1002", Plan: "Memory care - month-end billing", Interval: "monthly", FeeSatang: 120_000_00, StartDate: addDays(addMonths(month, -3), -1), Status: "active"},
		{ID: "SUB-0003", Customer: "Resident R-1003", Plan: "Post-stroke rehabilitation stay", Interval: "quarterly", FeeSatang: 240_000_00, StartDate: at(-40), Status: "active"},
		{ID: "SUB-0004", Customer: "Wellness member W-2201", Plan: "Executive wellness membership", Interval: "annual", FeeSatang: 36_000_00, StartDate: at(-400), Status: "active"},
		{ID: "SUB-0005", Customer: "Resident R-0998", Plan: "Assisted living - standard room", Interval: "monthly", FeeSatang: 55_000_00, StartDate: at(-300), Status: "cancelled"},
	} {
		if err := p.addSubscription(s); err != nil {
			return err
		}
	}
	if _, err := p.runBilling(today); err != nil {
		return err
	}
	hash := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	}
	type step struct {
		code, title, dept, author, approver string
		approved, effective                 int // days from today; effective 0 means approved only
	}
	for _, s := range []step{
		{"SOP-PHA-003", "High-alert medication double-check", "PHARMACY", "EMP-015", "EMP-018", -500, -490},
		{"SOP-PHA-003", "", "", "EMP-015", "EMP-018", -110, -100},
		{"SOP-ICU-001", "Central line insertion bundle", "ICU", "EMP-002", "EMP-018", -410, -400},
		{"POL-IPC-002", "Hand hygiene policy", "QUALITY", "EMP-018", "EMP-001", -350, -345},
		{"SOP-ER-007", "Adult sepsis bundle", "ER", "EMP-010", "EMP-001", -2, 0},
	} {
		v, err := p.draftDocument(s.code, s.title, s.dept, hash(fmt.Sprintf("demo:%s:%d", s.code, s.approved)), s.author)
		if err != nil {
			return err
		}
		if _, err := p.approveDocument(s.code, v.Version, s.approver, at(s.approved)); err != nil {
			return err
		}
		if s.effective != 0 {
			if _, err := p.activateDocument(s.code, v.Version, at(s.effective)); err != nil {
				return err
			}
		}
	}
	// A revision of the central line SOP waits for its checker.
	_, err := p.draftDocument("SOP-ICU-001", "", "", hash("demo:SOP-ICU-001:v2"), "EMP-002")
	return err
}
