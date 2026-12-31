package erpmodules

import (
	"slices"
	"testing"
)

func slip(t *testing.T, l PayrollLineRequest) Payslip {
	t.Helper()
	l.EmployeeRef = "EMP-T"
	run := must[PayrollRun](t)(CalculatePayroll(PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{l}}))
	return run.Payslips[0]
}

func TestSSOSection33CeilingIs17500BahtFrom2026(t *testing.T) {
	if SSOMaxContributionSatang != SSOWageCeilingSatang*SSORateBps/bpsDenominator {
		t.Fatal("the 875 THB maximum is not 5% of the 17,500 THB ceiling")
	}
	for _, c := range []struct{ salary, base, sso int64 }{
		{1_650_00, 1_650_00, 83_00},    // the floor: 82.50 rounds up to whole baht
		{9_989_00, 9_989_00, 499_00},   // 499.45 rounds down
		{10_010_00, 10_010_00, 501_00}, // 500.50 rounds up
		{15_000_00, 15_000_00, 750_00}, // the old ceiling is no longer a cap
		{17_499_00, 17_499_00, 875_00}, // 874.95 rounds up
		{17_500_00, 17_500_00, 875_00}, // exactly the ceiling
		{17_501_00, 17_500_00, 875_00},
		{30_000_00, 17_500_00, 875_00},
		{180_000_00, 17_500_00, 875_00},
	} {
		p := slip(t, PayrollLineRequest{MonthlySalarySatang: c.salary})
		if p.SSOWageBaseSatang != c.base || p.SSOEmployeeSatang != c.sso || p.SSOEmployerSatang != c.sso {
			t.Errorf("salary %d: base %d, employee %d, employer %d; want %d and %d each",
				c.salary, p.SSOWageBaseSatang, p.SSOEmployeeSatang, p.SSOEmployerSatang, c.base, c.sso)
		}
	}
}

func TestPND1WithholdingUsesTheProgressiveScale(t *testing.T) {
	// salary -> annual taxable income and monthly withholding, worked by hand:
	// income x 12, less 50% expenses (max 100,000), 60,000 personal and 12 months of SSO.
	for _, c := range []struct{ salary, taxable, wht int64 }{
		{15_000_00, 21_000_00, 0},
		{17_500_00, 39_500_00, 0},
		{30_000_00, 189_500_00, 164_58},       // 39,500 x 5% = 1,975 / 12
		{100_000_00, 1_029_500_00, 10_197_92}, // 122,375 / 12
		{180_000_00, 1_989_500_00, 30_197_92}, // 362,375 / 12
	} {
		p := slip(t, PayrollLineRequest{MonthlySalarySatang: c.salary})
		if p.AnnualTaxableIncomeSatang != c.taxable || p.WHTSatang != c.wht || p.NetPaySatang != c.salary-p.SSOEmployeeSatang-c.wht {
			t.Errorf("salary %d: taxable %d wht %d net %d; want taxable %d wht %d", c.salary, p.AnnualTaxableIncomeSatang, p.WHTSatang, p.NetPaySatang, c.taxable, c.wht)
		}
	}
	for net, want := range map[int64]int64{
		0: 0, 150_000_00: 0, 150_001_00: 5, // one baht into the 5% band is 5 satang
		300_000_00: 7_500_00, 500_000_00: 27_500_00, 750_000_00: 65_000_00,
		1_000_000_00: 115_000_00, 2_000_000_00: 365_000_00, 5_000_000_00: 1_265_000_00, 5_000_001_00: 1_265_000_35,
	} {
		if got := annualTax(net); got != want {
			t.Errorf("annualTax(%d) = %d, want %d", net, got, want)
		}
	}
}

func TestOvertimeRatesAndTheirWithholding(t *testing.T) {
	// 24,000 THB a month is 100 THB an hour.
	for _, c := range []struct {
		l    PayrollLineRequest
		want int64
	}{
		{PayrollLineRequest{OTWeekdayMinutes: 120}, 300_00},   // 2 h x 1.5
		{PayrollLineRequest{HolidayWorkMinutes: 480}, 800_00}, // 8 h x the 1x added to the salaried holiday
		{PayrollLineRequest{HolidayOTMinutes: 60}, 300_00},    // 1 h x 3
		{PayrollLineRequest{OTWeekdayMinutes: 1}, 2_50},       // 1.5 x 100 / 60, exact
		{PayrollLineRequest{OTWeekdayMinutes: 120, HolidayWorkMinutes: 480, HolidayOTMinutes: 60}, 1_400_00},
	} {
		c.l.MonthlySalarySatang = 24_000_00
		if p := slip(t, c.l); p.OTPaySatang != c.want || p.GrossSatang != 24_000_00+c.want || p.SSOEmployeeSatang != 875_00 {
			t.Errorf("%+v: OT %d gross %d sso %d, want OT %d and SSO on salary only", c.l, p.OTPaySatang, p.GrossSatang, p.SSOEmployeeSatang, c.want)
		}
	}
	// Overtime is irregular pay: 1,875 THB of it adds its own 93.75 THB of tax
	// this month instead of being annualised.
	p := slip(t, PayrollLineRequest{MonthlySalarySatang: 30_000_00, OTWeekdayMinutes: 600})
	if p.OTPaySatang != 1_875_00 || p.WHTSatang != 164_58+93_75 || p.AnnualTaxSatang != 1_975_00 {
		t.Fatalf("OT payslip = %+v", p)
	}

	run := must[PayrollRun](t)(CalculatePayroll(PayrollRequest{Period: "2028-12", Lines: []PayrollLineRequest{
		{EmployeeRef: "A", MonthlySalarySatang: 15_000_00}, {EmployeeRef: "B", MonthlySalarySatang: 30_000_00},
	}}))
	if run.SSOEmployeeSatang != 1_625_00 || run.SSOEmployerSatang != 1_625_00 || run.WHTSatang != 164_58 || run.GrossSatang != 45_000_00 ||
		run.NetPaySatang != 45_000_00-1_625_00-164_58 {
		t.Fatalf("run totals = %+v", run)
	}
	for _, c := range []struct {
		req  PayrollRequest
		want error
	}{
		{PayrollRequest{Period: "2025-12", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 15_000_00}}}, ErrPayrollPeriod},
		{PayrollRequest{Period: "2029-01", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 15_000_00}}}, ErrPayrollPeriod},
		{PayrollRequest{Period: "2026-13", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 15_000_00}}}, ErrBadPeriod},
		{PayrollRequest{Period: "2026-12"}, ErrPayrollLines},
		{PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 1}, {EmployeeRef: "A", MonthlySalarySatang: 1}}}, ErrSalaryRange},
		{PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 9_000_00}, {EmployeeRef: "A", MonthlySalarySatang: 9_000_00}}}, ErrPayrollLines},
		{PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 1_649_99}}}, ErrSalaryRange},
		{PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: maxMonthlySalarySatang + 1}}}, ErrSalaryRange},
		{PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 9_000_00, OTWeekdayMinutes: -1}}}, ErrBadQuantity},
		{PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "A", MonthlySalarySatang: 9_000_00, HolidayOTMinutes: maxOTMinutes + 1}}}, ErrBadQuantity},
		{PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "Somchai Jaidee", MonthlySalarySatang: 9_000_00}}}, ErrBadReference},
	} {
		_, err := CalculatePayroll(c.req)
		wantErr(t, err, c.want)
	}
	// The largest accepted month still computes exactly.
	big := slip(t, PayrollLineRequest{MonthlySalarySatang: maxMonthlySalarySatang, OTWeekdayMinutes: maxOTMinutes, HolidayWorkMinutes: maxOTMinutes, HolidayOTMinutes: maxOTMinutes})
	if big.NetPaySatang <= 0 || big.WHTSatang <= 0 || big.GrossSatang != maxMonthlySalarySatang+big.OTPaySatang {
		t.Fatalf("largest payslip = %+v", big)
	}
}

func TestLPANo9BirthLeaveCaps(t *testing.T) {
	b := demoBook(t)
	leave := func(id, kind, birth string, days int) (LeaveRecord, error) {
		return b.RecordLeave(LeaveRequest{EmployeeID: id, LeaveType: kind, StartDate: testToday, Days: days, ChildBirthDate: birth}, testNow)
	}
	// A fresh birth: 121 maternity days are refused; 120 pass with 60 employer-paid.
	_, err := leave("EMP-003", LeaveMaternity, "2026-12-30", 121)
	wantErr(t, err, ErrMaternityCap)
	mat := must[LeaveRecord](t)(leave("EMP-003", LeaveMaternity, "2026-12-30", 120))
	if mat.EmployerPaidDays != 60 || mat.EmployerPaySatang != 60_000_00 || mat.RemainingDays != 0 || mat.PayBps != 10_000 || mat.RecordedOn != testToday {
		t.Fatalf("maternity = %+v", mat) // 30,000 THB / 30 x 60 days
	}
	_, err = leave("EMP-003", LeaveMaternity, "2026-12-30", 1)
	wantErr(t, err, ErrMaternityCap)

	// EMP-014 took 90 days, 60 of them paid: 30 remain, unpaid by the employer.
	_, err = leave("EMP-014", LeaveMaternity, "2026-11-11", 31)
	wantErr(t, err, ErrMaternityCap)
	rest := must[LeaveRecord](t)(leave("EMP-014", LeaveMaternity, "2026-11-11", 30))
	if rest.EmployerPaidDays != 0 || rest.EmployerPaySatang != 0 || rest.UsedDays != 120 {
		t.Fatalf("maternity remainder = %+v", rest)
	}

	// Split maternity: 50 paid days, then 40 days of which 10 are still paid.
	must[LeaveRecord](t)(leave("EMP-004", LeaveMaternity, "2027-02-01", 50))
	split := must[LeaveRecord](t)(leave("EMP-004", LeaveMaternity, "2027-02-01", 40))
	if split.EmployerPaidDays != 10 || split.EmployerPaySatang != 9_500_00 || split.RemainingDays != 30 {
		t.Fatalf("split maternity = %+v", split) // 28,500 / 30 x 10
	}

	// Paternity: 15 paid days per birth.
	_, err = leave("EMP-016", LeavePaternity, "2026-12-20", 16)
	wantErr(t, err, ErrPaternityCap)
	pat := must[LeaveRecord](t)(leave("EMP-016", LeavePaternity, "2026-12-20", 15))
	if pat.EmployerPaidDays != 15 || pat.EmployerPaySatang != 6_000_00 || pat.RemainingDays != 0 {
		t.Fatalf("paternity = %+v", pat) // 12,000 / 30 x 15
	}
	// The cap is per birth, so a second child starts a new entitlement.
	must[LeaveRecord](t)(leave("EMP-016", LeavePaternity, "2028-03-01", 15))

	// Newborn care: 15 days at half pay; EMP-012 already took 5.
	care := must[LeaveRecord](t)(leave("EMP-012", LeaveNewbornCare, "2026-06-04", 10))
	if care.PayBps != 5_000 || care.EmployerPaySatang != 4_083_33 || care.RemainingDays != 0 {
		t.Fatalf("newborn care = %+v", care) // 24,500 / 30 x 10 / 2 = 4,083.333
	}
	_, err = leave("EMP-012", LeaveNewbornCare, "2026-06-04", 1)
	wantErr(t, err, ErrNewbornCareCap)

	for _, c := range []struct {
		req  LeaveRequest
		want error
	}{
		{LeaveRequest{EmployeeID: "EMP-999", LeaveType: LeavePaternity, StartDate: testToday, Days: 1, ChildBirthDate: testToday}, ErrUnknownEmployee},
		{LeaveRequest{EmployeeID: "EMP-016", LeaveType: "sabbatical", StartDate: testToday, Days: 1, ChildBirthDate: testToday}, ErrBadChoice},
		{LeaveRequest{EmployeeID: "EMP-016", LeaveType: LeavePaternity, StartDate: testToday, Days: 0, ChildBirthDate: testToday}, ErrBadQuantity},
		{LeaveRequest{EmployeeID: "EMP-016", LeaveType: LeavePaternity, StartDate: "2026-02-30", Days: 1, ChildBirthDate: testToday}, ErrBadDate},
		{LeaveRequest{EmployeeID: "EMP-016", LeaveType: LeavePaternity, StartDate: testToday, Days: 1}, ErrBadDate},
	} {
		_, err := b.RecordLeave(c.req, testNow)
		wantErr(t, err, c.want)
	}
	rules := overviewOf(t, b, testNow).HR.LeaveRules
	if !slices.EqualFunc(rules, []LeaveRule{{Type: LeaveMaternity, CapDays: 120, EmployerPaidDays: 60, PayBps: 10_000}, {Type: LeavePaternity, CapDays: 15, EmployerPaidDays: 15, PayBps: 10_000}, {Type: LeaveNewbornCare, CapDays: 15, EmployerPaidDays: 15, PayBps: 5_000}},
		func(a, b LeaveRule) bool {
			return a.Type == b.Type && a.CapDays == b.CapDays && a.EmployerPaidDays == b.EmployerPaidDays && a.PayBps == b.PayBps
		}) {
		t.Fatalf("leave rules = %+v", rules)
	}
}

func TestRosterChecksCoverageRestLeaveAndCredentials(t *testing.T) {
	hr := overviewOf(t, demoBook(t), testNow).HR
	var short []CoverageRow
	for _, c := range hr.Roster.Coverage {
		if c.Short {
			short = append(short, c)
		}
	}
	if len(hr.Roster.Coverage) != 7*2*3 || len(short) != 1 || short[0] != (CoverageRow{"2026-12-24", "ICU", "night", 2, 1, true}) {
		t.Fatalf("coverage gaps = %+v", short)
	}
	if !slices.Equal(hr.Roster.Violations, []RosterViolation{{testToday, "EMP-005", "credential_expired"}, {"2026-12-24", "EMP-010", "insufficient_rest"}}) {
		t.Fatalf("violations = %+v", hr.Roster.Violations)
	}

	p := &people{
		employees:   []Employee{{ID: "N1"}, {ID: "N2"}},
		wards:       []WardMinimum{{"ICU", [3]int{1, 1, 1}}},
		leave:       []LeaveRecord{{EmployeeID: "N2", StartDate: "2026-12-02", Days: 2}},
		credentials: []Credential{{EmployeeID: "N1", Kind: "bls", Number: "B1", Expiry: "2026-12-01"}},
	}
	for _, a := range []ShiftAssignment{
		{"2026-12-01", "afternoon", "ICU", "N1"},
		{"2026-12-01", "afternoon", "ICU", "N1"}, // double-booked
		{"2026-12-02", "morning", "ICU", "N2"},   // on leave
		{"2026-12-01", "night", "ICU", "N2"},
		{"2026-12-02", "morning", "ICU", "N1"}, // expired BLS from the 2nd
	} {
		if err := p.assign(a); err != nil {
			t.Fatal(err)
		}
	}
	got := p.roster().Violations
	want := []RosterViolation{
		{"2026-12-01", "N1", "overlapping_shifts"},
		{"2026-12-02", "N1", "credential_expired"},
		{"2026-12-02", "N2", "insufficient_rest"}, // night ends 07:00, morning starts 07:00
		{"2026-12-02", "N2", "on_leave"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("violations = %+v, want %+v", got, want)
	}
	wantErr(t, p.assign(ShiftAssignment{"2026-12-03", "evening", "ICU", "N1"}), ErrBadChoice)
	wantErr(t, p.assign(ShiftAssignment{"2026-12-03", "night", "ER", "N1"}), ErrBadChoice)
	wantErr(t, p.assign(ShiftAssignment{"2026-12-03", "night", "ICU", "N9"}), ErrUnknownEmployee)

	if hr.Credentials[0].EmployeeID != "EMP-005" || hr.Credentials[0].Status != "expired" || hr.Credentials[1].Status != "expiring" ||
		hr.Credentials[len(hr.Credentials)-1].Status != "valid" || hr.Credentials[1].DaysLeft != 25 {
		t.Fatalf("credentials = %+v", hr.Credentials[:3])
	}
}

func TestSubscriptionBillingAndRecurringRevenue(t *testing.T) {
	b := demoBook(t)
	view := overviewOf(t, b, testNow).HR.Subscriptions
	// ARR: 85,000 x 12 + 120,000 x 12 + 240,000 x 4 + 36,000; the cancelled contract counts for nothing.
	if view.Active != 4 || view.ARRSatang != 3_456_000_00 || view.MRRSatang != 288_000_00 || len(view.Invoices) != 11 {
		t.Fatalf("subscriptions = %+v", view)
	}
	var memory []SubscriptionInvoice
	for _, inv := range b.hr.subInvoices {
		if inv.SubscriptionID == "SUB-0002" {
			memory = append(memory, inv)
		}
	}
	starts := []string{}
	for _, inv := range memory {
		starts = append(starts, inv.PeriodStart+".."+inv.PeriodEnd)
	}
	if !slices.Equal(starts, []string{"2026-08-31..2026-09-29", "2026-09-30..2026-10-30", "2026-10-31..2026-11-29", "2026-11-30..2026-12-30"}) {
		t.Fatalf("month-end cycles = %v", starts)
	}
	if n := must[int](t)(b.hr.runBilling(testToday)); n != 0 {
		t.Fatalf("a second run on the same day billed %d cycles", n)
	}
	if n := must[int](t)(b.hr.runBilling("2027-01-31")); n != 3 { // SUB-0001 Jan 17, SUB-0002 Dec 31 and Jan 31
		t.Fatalf("billing a month on = %d cycles", n)
	}
	if last := b.hr.subInvoices[len(b.hr.subInvoices)-1]; last.PeriodStart != "2027-01-31" || last.PeriodEnd != "2027-02-27" {
		t.Fatalf("last cycle = %+v", last)
	}
	for _, bad := range []Subscription{
		{ID: "S-1", Customer: "x", Plan: "x", Interval: "weekly", FeeSatang: 1, StartDate: testToday, Status: "active"},
		{ID: "S-1", Customer: "x", Plan: "x", Interval: "monthly", FeeSatang: 0, StartDate: testToday, Status: "active"},
		{ID: "S-1", Customer: "x", Plan: "x", Interval: "monthly", FeeSatang: 1, StartDate: testToday, Status: "paused"},
	} {
		if b.hr.addSubscription(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestControlledDocumentLifecycle(t *testing.T) {
	p := &people{}
	h1, h2 := "1111111111111111111111111111111111111111111111111111111111111111", "2222222222222222222222222222222222222222222222222222222222222222"
	v1 := must[DocVersion](t)(p.draftDocument("SOP-T", "Test SOP", "ICU", h1, "EMP-A"))
	if v1.Version != 1 || v1.Status != DocDraft {
		t.Fatalf("v1 = %+v", v1)
	}
	_, err := p.approveDocument("SOP-T", 1, "EMP-A", testToday)
	wantErr(t, err, ErrSelfApproval)
	_, err = p.activateDocument("SOP-T", 1, testToday)
	wantErr(t, err, ErrVersionState)
	must[DocVersion](t)(p.approveDocument("SOP-T", 1, "EMP-B", "2026-12-10"))
	_, err = p.draftDocument("SOP-T", "", "", h2, "EMP-A")
	wantErr(t, err, ErrDraftPending)
	_, err = p.activateDocument("SOP-T", 1, "2026-12-09")
	wantErr(t, err, ErrEffectiveDate)
	active := must[DocVersion](t)(p.activateDocument("SOP-T", 1, "2026-12-15"))
	if active.Status != DocActive || active.ReviewDue != "2027-12-15" {
		t.Fatalf("active = %+v", active)
	}
	_, err = p.approveDocument("SOP-T", 1, "EMP-B", testToday)
	wantErr(t, err, ErrVersionState)

	must[DocVersion](t)(p.draftDocument("SOP-T", "", "", h2, "EMP-C"))
	must[DocVersion](t)(p.approveDocument("SOP-T", 2, "EMP-A", testToday))
	before := documentStatus(p.documents[0], testToday)
	must[DocVersion](t)(p.activateDocument("SOP-T", 2, testToday))
	history := p.documents[0].Versions
	if history[0].Status != DocSuperseded || history[0].ContentSHA256 != h1 || history[1].Status != DocActive || history[1].ContentSHA256 != h2 {
		t.Fatalf("history = %+v", history)
	}
	if before.ActiveVersion != 1 || before.PendingVersion != 2 || before.Versions[1].Status != DocApproved {
		t.Fatalf("a status snapshot changed after the fact: %+v", before)
	}

	_, err = p.approveDocument("SOP-NOPE", 1, "EMP-B", testToday)
	wantErr(t, err, ErrUnknownDocument)
	_, err = p.approveDocument("SOP-T", 3, "EMP-B", testToday)
	wantErr(t, err, ErrUnknownDocument)
	_, err = p.draftDocument("SOP-U", "x", "x", "ABC", "EMP-A")
	wantErr(t, err, ErrBadHash)

	docs := overviewOf(t, demoBook(t), testNow).HR.Documents
	review := map[string]string{}
	for _, d := range docs {
		review[d.Code] = d.ReviewStatus
	}
	if review["SOP-ICU-001"] != "overdue" || review["POL-IPC-002"] != "due" || review["SOP-PHA-003"] != "ok" || review["SOP-ER-007"] != "none" {
		t.Fatalf("review states = %v", review)
	}
	if docs[1].PendingVersion != 2 || docs[1].ActiveVersion != 1 || docs[0].Versions[0].Status != DocSuperseded {
		t.Fatalf("documents = %+v", docs[:2])
	}
}
