package erpmodules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// testNow is 10:00 in Bangkok on 2026-12-21; the demo locks October 2026.
var testNow = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

const testToday = "2026-12-21"

func demoBook(t *testing.T) *Book {
	t.Helper()
	b, err := NewDemoBook(testNow)
	if err != nil {
		t.Fatalf("NewDemoBook: %v", err)
	}
	return b
}

func overviewOf(t *testing.T, b *Book, now time.Time) Overview {
	t.Helper()
	ov, err := b.Overview(now)
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	return ov
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
}

// assertIntegerJSON walks the encoded value: every number must be a whole
// number inside the safe range, and no list may encode as null.
func assertIntegerJSON(t *testing.T, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(":null")) {
		t.Errorf("a field encodes as null")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		t.Fatal(err)
	}
	var walk func(path string, x any)
	walk = func(path string, x any) {
		switch v := x.(type) {
		case json.Number:
			n, err := v.Int64()
			if err != nil || strings.ContainsAny(v.String(), ".eE") || n > MaxSatang || n < -MaxSatang {
				t.Errorf("%s = %s is not a safe integer", path, v)
			}
		case []any:
			for i, e := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), e)
			}
		case map[string]any:
			for k, e := range v {
				walk(path+"."+k, e)
			}
		}
	}
	walk("$", root)
}

func TestDemoBookSeedsEveryDomain(t *testing.T) {
	ov := overviewOf(t, demoBook(t), testNow)
	if ov.AsOf != testToday || !ov.Demo || ov.Persistence != "memory" {
		t.Fatalf("header = %s %v %s", ov.AsOf, ov.Demo, ov.Persistence)
	}
	assertIntegerJSON(t, ov)

	acc := ov.Accounting
	codes := map[string]bool{}
	for _, a := range acc.ChartOfAccounts {
		if codes[a.Code] || a.NameTH == "" || a.NameEN == "" {
			t.Errorf("account %+v is duplicated or unnamed", a)
		}
		codes[a.Code] = true
	}
	if len(codes) < 35 || acc.LockDate != "2026-10-31" || !acc.TrialBalance.Balanced ||
		acc.TrialBalance.TotalDebitSatang != acc.TrialBalance.TotalCreditSatang || acc.TrialBalance.TotalDebitSatang == 0 {
		t.Fatalf("chart %d, lock %s, trial balance %+v", len(codes), acc.LockDate, acc.TrialBalance)
	}
	if len(acc.BankLines) != 4 || len(acc.FixedAssets) != 4 || len(acc.Invoices) != 2 || len(acc.CreditNotes) != 1 || acc.JournalCount < 10 {
		t.Fatalf("bank %d assets %d invoices %d credits %d journals %d", len(acc.BankLines), len(acc.FixedAssets), len(acc.Invoices), len(acc.CreditNotes), acc.JournalCount)
	}
	// Every seeded reconciliation must be a real match.
	entries := map[string]JournalEntry{}
	for _, e := range acc.JournalEntries {
		entries[e.ID] = e
	}
	for _, l := range acc.BankLines {
		if l.EntryID == "" {
			continue
		}
		var net int64
		for _, jl := range entries[l.EntryID].Lines {
			if jl.Account == acctBank {
				net += jl.DebitSatang - jl.CreditSatang
			}
		}
		if net != l.AmountSatang {
			t.Errorf("bank line %s is matched to %s moving %d, not %d", l.ID, l.EntryID, net, l.AmountSatang)
		}
	}

	sc := ov.SupplyChain
	status := map[string]LotStatus{}
	for _, l := range sc.Lots {
		status[l.LotNo] = l
	}
	if status["CEF-25A"].ExpiryStatus != "expired" || status["CEF-26B"].ExpiryStatus != "expiring" || !status["INS-2607"].Recalled ||
		status["PUMP-SN-24002"].ExpiryStatus != "no_expiry" || len(sc.Warehouses) != 4 || sc.HeldBills != 1 || len(sc.VendorBills) != 2 ||
		len(sc.RFQs) != 2 || len(sc.Blankets) != 2 || len(sc.Reservations) != 4 {
		t.Fatalf("supply chain = %+v", sc)
	}
	if sc.Lots[0].LotNo != "CEF-25A" {
		t.Errorf("lots are not in FEFO order: first is %s", sc.Lots[0].LotNo)
	}

	ops := ov.Operations
	if len(ops.Equipment) != 6 || len(ops.WorkOrders) != 3 || len(ops.Tickets) != 4 || ops.EscalatedTickets != 2 ||
		len(ops.Projects) != 2 || len(ops.ManufacturingOrders) != 2 || len(ops.Vehicles) != 4 || len(ops.Trips) != 1 {
		t.Fatalf("operations = %+v", ops)
	}

	hr := ov.HR
	if len(hr.Employees) != 20 || len(hr.Payroll.Payslips) != 20 || hr.Payroll.Period != "2026-12" || len(hr.Leave) != 4 ||
		len(hr.Roster.Assignments) == 0 || len(hr.Credentials) < 15 || len(hr.Subscriptions.Subscriptions) != 5 || len(hr.Documents) != 4 {
		t.Fatalf("hr = %+v", hr)
	}
	if hr.Payroll.SSOWageCeilingSatang != 17_500_00 || hr.Payroll.SSOMaxContributionSatang != 875_00 {
		t.Fatalf("payroll constants = %d %d", hr.Payroll.SSOWageCeilingSatang, hr.Payroll.SSOMaxContributionSatang)
	}
	for _, p := range hr.Payroll.Payslips {
		if p.SSOEmployeeSatang > 875_00 || p.SSOEmployeeSatang != p.SSOEmployerSatang || p.NetPaySatang != p.GrossSatang-p.SSOEmployeeSatang-p.WHTSatang {
			t.Errorf("payslip %+v breaks the SSO cap or the net-pay identity", p)
		}
	}
}

// The fixture daemon seeds on whatever day it starts, so the seed must hold on
// month ends, leap days and year boundaries, and degrade (not fail) once the
// payroll rule window has passed.
func TestDemoSeedHoldsOnAwkwardDays(t *testing.T) {
	for _, d := range []string{
		"2026-01-01", "2026-01-31", "2026-02-28", "2026-03-01", "2026-03-31", "2026-12-01",
		"2026-12-31", "2027-01-01", "2028-02-29", "2028-03-01", "2028-12-31", "2029-01-01",
	} {
		now := day(d).Add(3 * time.Hour) // 10:00 in Bangkok
		b, err := NewDemoBook(now)
		if err != nil {
			t.Errorf("seed on %s: %v", d, err)
			continue
		}
		ov := overviewOf(t, b, now)
		payslips := 20
		if d >= "2029" {
			payslips = 0
		}
		if ov.AsOf != d || !ov.Accounting.TrialBalance.Balanced || ov.SupplyChain.HeldBills != 1 || ov.Operations.EscalatedTickets != 2 ||
			len(ov.HR.Roster.Violations) != 2 || len(ov.HR.Payroll.Payslips) != payslips {
			t.Errorf("demo on %s: as_of %s balanced %v held %d escalated %d violations %d payslips %d", d, ov.AsOf,
				ov.Accounting.TrialBalance.Balanced, ov.SupplyChain.HeldBills, ov.Operations.EscalatedTickets,
				len(ov.HR.Roster.Violations), len(ov.HR.Payroll.Payslips))
		}
	}
}

func TestBlankBookHasTheChartAndNothingElse(t *testing.T) {
	ov := overviewOf(t, NewBook(), testNow)
	assertIntegerJSON(t, ov)
	if ov.Demo || len(ov.Accounting.ChartOfAccounts) == 0 || ov.Accounting.JournalCount != 0 || ov.Accounting.LockDate != "" ||
		len(ov.SupplyChain.Lots) != 0 || len(ov.Operations.Equipment) != 0 || len(ov.HR.Employees) != 0 ||
		len(ov.HR.Payroll.Payslips) != 0 || ov.HR.Payroll.SSOWageCeilingSatang != 17_500_00 {
		t.Fatalf("blank overview = %+v", ov)
	}
	// Manual entries work on an empty book: the chart is reference data.
	if _, err := NewBook().PostJournal(JournalRequest{Date: testToday, Lines: []JournalLine{
		{Account: "1110", DebitSatang: 1}, {Account: "3110", CreditSatang: 1},
	}}, testNow); err != nil {
		t.Fatal(err)
	}
}

func TestBookOperationsAreAtomicUnderConcurrency(t *testing.T) {
	b := demoBook(t)
	before := overviewOf(t, b, testNow)
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	paternityGranted := 0
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			if _, err := b.PostJournal(JournalRequest{Date: testToday, Lines: []JournalLine{
				{Account: "5240", DebitSatang: 1_000}, {Account: acctBank, CreditSatang: 1_000},
			}}, testNow); err != nil {
				t.Errorf("worker %d journal: %v", w, err)
			}
			if _, err := b.AllocateFEFO(AllocationRequest{SKU: "MED-PARA-500", Qty: 10, Warehouse: "WH-MAIN", Department: "OPD"}, testNow); err != nil {
				t.Errorf("worker %d FEFO: %v", w, err)
			}
			if _, err := b.CreateTicket(TicketRequest{Category: "it", Priority: "low", Location: "OPD", Summary: "Printer jam"}, testNow); err != nil {
				t.Errorf("worker %d ticket: %v", w, err)
			}
			// EMP-017 has 10 paternity days left for this birth: exactly ten workers may win.
			_, err := b.RecordLeave(LeaveRequest{EmployeeID: "EMP-017", LeaveType: LeavePaternity, StartDate: testToday, Days: 1, ChildBirthDate: "2026-12-01"}, testNow)
			switch {
			case err == nil:
				mu.Lock()
				paternityGranted++
				mu.Unlock()
			case !errors.Is(err, ErrPaternityCap):
				t.Errorf("worker %d leave: %v", w, err)
			}
			if _, err := b.Overview(testNow); err != nil {
				t.Errorf("worker %d overview: %v", w, err)
			}
			if _, err := b.TraceLot("INS-2607", testNow); err != nil {
				t.Errorf("worker %d trace: %v", w, err)
			}
		}(w)
	}
	wg.Wait()
	after := overviewOf(t, b, testNow)
	if after.Accounting.JournalCount != before.Accounting.JournalCount+workers || !after.Accounting.TrialBalance.Balanced {
		t.Errorf("journals %d -> %d", before.Accounting.JournalCount, after.Accounting.JournalCount)
	}
	if after.SupplyChain.MovementCount != before.SupplyChain.MovementCount+workers || len(after.Operations.Tickets) != len(before.Operations.Tickets)+workers {
		t.Errorf("moves %d -> %d, tickets %d -> %d", before.SupplyChain.MovementCount, after.SupplyChain.MovementCount, len(before.Operations.Tickets), len(after.Operations.Tickets))
	}
	if paternityGranted != 10 { // the seed already used 5 of the 15 days for this birth
		t.Errorf("granted %d one-day paternity leaves, want exactly the 10 days left under the cap", paternityGranted)
	}
}

func TestMoneyAndDateHelpers(t *testing.T) {
	for _, c := range []struct{ a, b, c, want int64 }{
		{5, 1, 2, 3}, {-5, 1, 2, -3}, {4, 1, 3, 1}, {7, 1, 3, 2}, {1, 700, 10_000, 0}, {8, 700, 10_000, 1}, {100_000_001, 1, 7, 14_285_714},
	} {
		if got := must[int64](t)(mulDiv(c.a, c.b, c.c)); got != c.want {
			t.Errorf("mulDiv(%d, %d, %d) = %d, want %d", c.a, c.b, c.c, got, c.want)
		}
	}
	if _, err := mulDiv(MaxSatang, 2, 1); err == nil {
		t.Error("mulDiv accepted a result past MaxSatang")
	}
	if _, err := mulDiv(1, 1, 0); err == nil {
		t.Error("mulDiv divided by zero")
	}
	if _, err := addSatang(MaxSatang, 1); err == nil {
		t.Error("addSatang accepted an unsafe sum")
	}
	if _, err := addSatang(1<<62, 1); err == nil {
		t.Error("addSatang accepted an unsafe operand")
	}
	if !overBps(10_101, 10_000, 100) || overBps(10_100, 10_000, 100) || overBps(MaxSatang, MaxSatang, 0) {
		t.Error("overBps tolerance edge is wrong")
	}
	if ratioBps(1, 3) != 3_333 || ratioBps(5, 0) != 0 {
		t.Error("ratioBps")
	}
	for in, want := range map[[2]string]string{
		{"2026-01-31", "1"}: "2026-02-28", {"2028-01-31", "1"}: "2028-02-29", {"2026-08-31", "1"}: "2026-09-30",
		{"2026-03-31", "-1"}: "2026-02-28", {"2026-12-15", "1"}: "2027-01-15", {"2026-01-15", "-13"}: "2024-12-15",
	} {
		var n int
		fmt.Sscan(in[1], &n)
		if got := addMonths(in[0], n); got != want {
			t.Errorf("addMonths(%s, %d) = %s, want %s", in[0], n, got, want)
		}
	}
	for _, bad := range []string{"", "2026-2-01", "2026-02-30", "1999-12-31", "2100-01-01", "2026-12-21T00:00:00Z", " 2026-12-21"} {
		if checkDate(bad) == nil {
			t.Errorf("checkDate accepted %q", bad)
		}
	}
	if daysBetween("2026-12-21", "2027-01-01") != 11 || daysBetween("2026-12-21", "2026-12-16") != -5 || addDays("2028-02-28", 1) != "2028-02-29" {
		t.Error("day arithmetic")
	}
	for _, bad := range []string{"", "-lead", "has space", "x\u0000", strings.Repeat("a", 41), "ไทย"} {
		if checkRef(bad) == nil {
			t.Errorf("checkRef accepted %q", bad)
		}
	}
	for _, bad := range []string{"", "   ", "line\nbreak", "tab\tin", strings.Repeat("ก", 201), "\xff"} {
		if checkText(bad, 200) == nil {
			t.Errorf("checkText accepted %q", bad)
		}
	}
	if checkText("ห้องผ่าตัด 3 - Ward 5A", 200) != nil {
		t.Error("checkText refused ordinary Thai text")
	}
	if got := newest([]int{1, 2, 3}, 2); len(got) != 2 || got[0] != 3 || got[1] != 2 {
		t.Errorf("newest = %v", got)
	}
	if got := newest([]int(nil), 5); got == nil || len(got) != 0 {
		t.Errorf("newest(nil) = %#v, want an empty non-nil slice", got)
	}
}

func TestRefusalsCarryFixedMessagesAndKinds(t *testing.T) {
	for _, e := range []*Error{ErrUnbalanced, ErrPeriodClosed, ErrLotExpired, ErrMaternityCap, ErrPaternityCap, ErrBookFull} {
		if e.Code == "" || e.Msg == "" || !errors.Is(e, e.Kind) {
			t.Errorf("refusal %+v is incomplete", e)
		}
	}
	if !errors.Is(ErrUnbalanced, ErrRejected) || !errors.Is(ErrUnknownLot, ErrNotFound) || !errors.Is(ErrDuplicateBill, ErrConflict) ||
		!errors.Is(ErrBadDate, ErrInvalid) || !errors.Is(ErrBookFull, ErrFull) || errors.Is(ErrBadDate, ErrRejected) {
		t.Error("refusal kinds are mismatched")
	}
	// A refused request with hostile content gets back only fixed text.
	_, err := NewBook().PostJournal(JournalRequest{Date: "<script>", Memo: "<script>"}, testNow)
	if err == nil || strings.Contains(err.Error(), "script") {
		t.Fatalf("err = %v", err)
	}
}
