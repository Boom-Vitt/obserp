package erpmodules

import (
	"testing"
	"time"
)

func line(account string, debit, credit int64) JournalLine {
	return JournalLine{Account: account, DebitSatang: debit, CreditSatang: credit}
}

func TestJournalEntriesMustBalanceAndUseTheChart(t *testing.T) {
	b := NewBook()
	for name, c := range map[string]struct {
		req  JournalRequest
		want error
	}{
		"unbalanced by one satang": {JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", 100_00, 0), line("4210", 0, 99_99)}}, ErrUnbalanced},
		"one line":                 {JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", 100, 0)}}, ErrJournalLines},
		"both sides on a line":     {JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", 100, 100), line("4210", 0, 0)}}, ErrJournalLines},
		"zero line":                {JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", 100, 0), line("4210", 0, 100), line("5240", 0, 0)}}, ErrJournalLines},
		"negative amount":          {JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", -100, 0), line("4210", 0, -100)}}, ErrJournalLines},
		"unknown account":          {JournalRequest{Date: testToday, Lines: []JournalLine{line("9999", 100, 0), line("4210", 0, 100)}}, ErrUnknownAccount},
		"amount past MaxSatang":    {JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", MaxSatang+1, 0), line("4210", 0, MaxSatang+1)}}, ErrBadAmount},
		"bad date":                 {JournalRequest{Date: "2026-12-32", Lines: []JournalLine{line("1110", 1, 0), line("4210", 0, 1)}}, ErrBadDate},
		"control character memo":   {JournalRequest{Date: testToday, Memo: "a\u0007b", Lines: []JournalLine{line("1110", 1, 0), line("4210", 0, 1)}}, ErrBadText},
		"lines and a reversal":     {JournalRequest{Date: testToday, Reverses: "JE-000001", Lines: []JournalLine{line("1110", 1, 0), line("4210", 0, 1)}}, ErrJournalShape},
	} {
		_, err := b.PostJournal(c.req, testNow)
		if err != c.want {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
	if overviewOf(t, b, testNow).Accounting.JournalCount != 0 {
		t.Fatal("a refused entry was posted")
	}

	lines := []JournalLine{line("1120", 1_070_00, 0), line("4150", 0, 1_000_00), line("2130", 0, 70_00)}
	e := must[JournalEntry](t)(b.PostJournal(JournalRequest{Date: testToday, Memo: "Walk-in aesthetic sale", Lines: lines}, testNow))
	if e.ID != "JE-000001" || e.TotalSatang != 1_070_00 || e.PostedAt.Location().String() != "ICT" || !e.PostedAt.Equal(testNow) {
		t.Fatalf("entry = %+v", e)
	}
	lines[0].DebitSatang = 1 // the caller's slice is not the posted entry
	tb := overviewOf(t, b, testNow).Accounting.TrialBalance
	if !tb.Balanced || tb.TotalDebitSatang != 1_070_00 || tb.Rows[0].Account != "1120" || tb.Rows[0].BalanceSatang != 1_070_00 {
		t.Fatalf("trial balance = %+v", tb)
	}

	// The book's posted total stays inside MaxSatang, so every derived sum is exact.
	full := NewBook()
	must[JournalEntry](t)(full.PostJournal(JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", MaxSatang, 0), line("3110", 0, MaxSatang)}}, testNow))
	_, err := full.PostJournal(JournalRequest{Date: testToday, Lines: []JournalLine{line("1110", 1, 0), line("3110", 0, 1)}}, testNow)
	wantErr(t, err, ErrBookFull)
}

// The journal used to refuse entry 50,001 whatever its size (odoo-bench E13b). It is now bounded by the memory
// its entries hold: ordinary entries keep posting, and a journal holding the old cap's worst case is still full.
func TestJournalAcceptsEntry50001AndKeepsItsMemoryBound(t *testing.T) {
	b := NewBook()
	req := JournalRequest{Date: testToday, Lines: []JournalLine{line("5240", 100, 0), line("1120", 0, 100)}}
	for range 50_000 {
		if _, err := b.PostJournal(req, testNow); err != nil {
			t.Fatal(err)
		}
	}
	if e := must[JournalEntry](t)(b.PostJournal(req, testNow)); e.ID != "JE-050001" {
		t.Fatalf("entry 50,001 = %s", e.ID)
	}

	// The most the old cap admitted, 50,000 entries of 100 lines (5M lines, too slow to post under -race), is
	// still the limit: with 49,999 of them spent, the 50,000th fits and the smallest entry after it does not.
	full := NewBook()
	full.acc.used = journalBudget - (maxEntryLines + entryOverheadLines)
	big := make([]JournalLine, maxEntryLines)
	for i := range big {
		big[i] = line("5240", 100, 0)
		if i%2 == 1 {
			big[i] = line("1120", 0, 100)
		}
	}
	must[JournalEntry](t)(full.PostJournal(JournalRequest{Date: testToday, Lines: big}, testNow))
	_, err := full.PostJournal(req, testNow)
	wantErr(t, err, ErrBookFull)
}

func TestClosedPeriodsRefusePostings(t *testing.T) {
	b := NewBook()
	post := func(date string) error {
		_, err := b.PostJournal(JournalRequest{Date: date, Lines: []JournalLine{line("5240", 500_00, 0), line("1120", 0, 500_00)}}, testNow)
		return err
	}
	if err := post("2026-11-30"); err != nil {
		t.Fatal(err)
	}
	for period, want := range map[string]error{"2026-12": ErrPeriodNotEnded, "2027-01": ErrPeriodNotEnded, "2026-13": ErrBadPeriod, "2026-1": ErrBadPeriod, "": ErrBadPeriod} {
		_, err := b.ClosePeriod(PeriodCloseRequest{Period: period}, testNow)
		wantErr(t, err, want)
	}
	lock := must[PeriodLock](t)(b.ClosePeriod(PeriodCloseRequest{Period: "2026-11"}, testNow))
	if lock.LockDate != "2026-11-30" || lock.AlreadyClosed {
		t.Fatalf("close = %+v", lock)
	}
	// Earlier months are covered by the one lock date; closing again changes nothing.
	for _, period := range []string{"2026-11", "2026-10", "2025-01"} {
		if again := must[PeriodLock](t)(b.ClosePeriod(PeriodCloseRequest{Period: period}, testNow)); !again.AlreadyClosed || again.LockDate != "2026-11-30" {
			t.Fatalf("close %s again = %+v", period, again)
		}
	}
	wantErr(t, post("2026-11-30"), ErrPeriodClosed)
	wantErr(t, post("2026-01-15"), ErrPeriodClosed)
	if err := post("2026-12-01"); err != nil {
		t.Fatalf("first open day refused: %v", err)
	}
	// A month ends at its last day: on that day it cannot close, the next day it can.
	b2 := NewBook()
	_, err := b2.ClosePeriod(PeriodCloseRequest{Period: "2026-11"}, time.Date(2026, 11, 30, 12, 0, 0, 0, bangkok))
	wantErr(t, err, ErrPeriodNotEnded)
	must[PeriodLock](t)(b2.ClosePeriod(PeriodCloseRequest{Period: "2026-11"}, time.Date(2026, 12, 1, 0, 0, 0, 0, bangkok)))

	// The demo locks October: its own history is closed, November is open.
	demo := demoBook(t)
	_, err = demo.PostJournal(JournalRequest{Date: "2026-10-31", Lines: []JournalLine{line("5240", 1, 0), line("1120", 0, 1)}}, testNow)
	wantErr(t, err, ErrPeriodClosed)
	must[JournalEntry](t)(demo.PostJournal(JournalRequest{Date: "2026-11-01", Lines: []JournalLine{line("5240", 1, 0), line("1120", 0, 1)}}, testNow))
}

func TestPostedEntriesAreImmutableAndOnlyReversed(t *testing.T) {
	b := NewBook()
	orig := must[JournalEntry](t)(b.PostJournal(JournalRequest{Date: "2026-11-20", Lines: []JournalLine{
		line("5230", 12_345_67, 0), line("1150", 864_20, 0), line("2110", 0, 13_209_87),
	}}, testNow))
	must[PeriodLock](t)(b.ClosePeriod(PeriodCloseRequest{Period: "2026-11"}, testNow))

	// A reversal into the closed month is refused and leaves the original untouched.
	_, err := b.PostJournal(JournalRequest{Date: "2026-11-30", Reverses: orig.ID}, testNow)
	wantErr(t, err, ErrPeriodClosed)
	rev := must[JournalEntry](t)(b.PostJournal(JournalRequest{Date: testToday, Reverses: orig.ID}, testNow))
	if rev.ReversalOf != orig.ID || rev.Memo != "Reversal of "+orig.ID || rev.TotalSatang != orig.TotalSatang || len(rev.Lines) != 3 {
		t.Fatalf("reversal = %+v", rev)
	}
	for i, l := range rev.Lines {
		if l.Account != orig.Lines[i].Account || l.DebitSatang != orig.Lines[i].CreditSatang || l.CreditSatang != orig.Lines[i].DebitSatang {
			t.Fatalf("reversal line %d = %+v does not mirror %+v", i, l, orig.Lines[i])
		}
	}
	_, err = b.PostJournal(JournalRequest{Date: testToday, Reverses: orig.ID}, testNow)
	wantErr(t, err, ErrAlreadyReversed)
	_, err = b.PostJournal(JournalRequest{Date: testToday, Reverses: "JE-999999"}, testNow)
	wantErr(t, err, ErrUnknownEntry)

	acc := overviewOf(t, b, testNow).Accounting
	if acc.JournalEntries[1].ID != orig.ID || acc.JournalEntries[1].ReversedBy != rev.ID || acc.JournalEntries[1].Lines[0].DebitSatang != 12_345_67 {
		t.Fatalf("original after reversal = %+v", acc.JournalEntries[1])
	}
	for _, row := range acc.TrialBalance.Rows {
		if row.BalanceSatang != 0 {
			t.Errorf("account %s still carries %d after the reversal", row.Account, row.BalanceSatang)
		}
	}
}

func TestBankReconciliationMatchesExactMovements(t *testing.T) {
	b := demoBook(t)
	var payment string
	for _, e := range overviewOf(t, b, testNow).Accounting.JournalEntries {
		if e.Memo == "Payment to Siam Medical Supply" {
			payment = e.ID
		}
	}
	near := must[JournalEntry](t)(b.PostJournal(JournalRequest{Date: testToday, Lines: []JournalLine{line("2110", 845_000_01, 0), line("1120", 0, 845_000_01)}}, testNow))
	noBank := must[JournalEntry](t)(b.PostJournal(JournalRequest{Date: testToday, Lines: []JournalLine{line("5240", 845_000_00, 0), line("2160", 0, 845_000_00)}}, testNow))
	reversed := must[JournalEntry](t)(b.PostJournal(JournalRequest{Date: testToday, Lines: []JournalLine{line("2110", 845_000_00, 0), line("1120", 0, 845_000_00)}}, testNow))
	must[JournalEntry](t)(b.PostJournal(JournalRequest{Date: testToday, Reverses: reversed.ID}, testNow))

	reconcile := func(lineID, entryID string) (BankLine, error) {
		return b.ReconcileBank(BankReconcileRequest{BankLineID: lineID, EntryID: entryID}, testNow)
	}
	for _, c := range []struct {
		line, entry string
		want        error
	}{
		{"BSL-9999", payment, ErrUnknownBankLine},
		{"BSL-0002", "JE-999999", ErrUnknownEntry},
		{"BSL-0002", near.ID, ErrAmountMismatch},
		{"BSL-0002", noBank.ID, ErrAmountMismatch},
		{"BSL-0002", reversed.ID, ErrEntryReversed},
		{"BSL-0001", payment, ErrBankLineReconciled},
	} {
		_, err := reconcile(c.line, c.entry)
		wantErr(t, err, c.want)
	}
	got := must[BankLine](t)(reconcile("BSL-0002", payment))
	if got.EntryID != payment || got.ReconciledOn != testToday || got.AmountSatang != -845_000_00 {
		t.Fatalf("reconciled = %+v", got)
	}
	_, err := reconcile("BSL-0002", payment)
	wantErr(t, err, ErrBankLineReconciled)
	_, err = reconcile("BSL-0004", payment)
	wantErr(t, err, ErrEntryReconciled)
	// A reconciled entry cannot be reversed out from under its bank line.
	_, err = b.PostJournal(JournalRequest{Date: testToday, Reverses: payment}, testNow)
	wantErr(t, err, ErrEntryReconciled)
}

func TestStraightLineDepreciationIsExact(t *testing.T) {
	f := FixedAsset{Code: "FA-T", Name: "Test analyser", Account: "1210", AcquiredOn: "2026-01-15", CostSatang: 1_000_000_01, SalvageSatang: 0, UsefulLifeMonths: 7}
	if err := f.validate(); err != nil {
		t.Fatal(err)
	}
	for asOf, want := range map[string]struct {
		months      int
		accumulated int64
	}{
		"2025-12-31": {0, 0},
		"2026-01-30": {0, 0},
		"2026-01-31": {1, 14_285_714},
		"2026-03-10": {2, 28_571_428},
		"2026-07-30": {6, 85_714_284},
		"2026-07-31": {7, 1_000_000_01},
		"2030-01-01": {7, 1_000_000_01},
	} {
		d := f.Depreciation(asOf)
		if d.MonthsDepreciated != want.months || d.AccumulatedSatang != want.accumulated || d.NetBookValueSatang != f.CostSatang-want.accumulated {
			t.Errorf("as of %s = %+v, want %+v", asOf, d, want)
		}
		if d.MonthlySatang*int64(f.UsefulLifeMonths-1)+d.FinalMonthSatang != f.CostSatang-f.SalvageSatang {
			t.Errorf("schedule does not sum to the depreciable base: %+v", d)
		}
	}
	salvage := f
	salvage.SalvageSatang = 1_00
	if end := salvage.Depreciation("2027-01-01"); end.NetBookValueSatang != 1_00 {
		t.Errorf("net book value at end of life = %d, want the salvage value", end.NetBookValueSatang)
	}
	for _, bad := range []FixedAsset{
		{Code: "FA-1", Name: "x", Account: "1210", AcquiredOn: testToday, CostSatang: 100, SalvageSatang: 100, UsefulLifeMonths: 12},
		{Code: "FA-1", Name: "x", Account: "1210", AcquiredOn: testToday, CostSatang: 100, UsefulLifeMonths: 0},
		{Code: "FA-1", Name: "x", Account: "2110", AcquiredOn: testToday, CostSatang: 100, UsefulLifeMonths: 12},
		{Code: "FA-1", Name: "x", Account: "1210", AcquiredOn: testToday, CostSatang: 0, UsefulLifeMonths: 12},
	} {
		if bad.validate() != ErrBadAsset {
			t.Errorf("validate accepted %+v", bad)
		}
	}
}

func TestCreditNotesTieOutToTheInvoice(t *testing.T) {
	a := &NewBook().acc
	// 7% of 32 satang rounds to 2; three 8-satang credits would round to 1 each.
	inv := must[Invoice](t)(a.issueInvoice("Aesthetic client (demo)", testToday, "4150", 32, true, testNow))
	if inv.VATSatang != 2 || inv.TotalSatang != 34 {
		t.Fatalf("invoice = %+v", inv)
	}
	var vat []int64
	for range 4 {
		cn := must[CreditNote](t)(a.issueCreditNote(inv.No, testToday, "Session cancelled", 8, testNow))
		vat = append(vat, cn.VATSatang)
	}
	if vat[0] != 1 || vat[1] != 1 || vat[2] != 0 || vat[3] != 0 {
		t.Fatalf("credit VAT = %v, want it capped at the invoice's 2 satang", vat)
	}
	if got := a.invoices[0]; got.CreditedSatang != 32 || got.CreditedVATSatang != 2 {
		t.Fatalf("invoice after full credit = %+v", got)
	}
	_, err := a.issueCreditNote(inv.No, testToday, "Again", 1, testNow)
	wantErr(t, err, ErrOverCredit)
	_, err = a.issueCreditNote("INV-99999", testToday, "x", 1, testNow)
	wantErr(t, err, ErrUnknownInvoice)
	_, err = a.issueCreditNote(inv.No, testToday, "x", 0, testNow)
	wantErr(t, err, ErrBadAmount)
	// Fully credited, receivable and output VAT are back to zero.
	for code, want := range map[string]int64{acctReceivable: 0, acctOutputVAT: 0} {
		if tot := a.totals[code]; tot[0]-tot[1] != want {
			t.Errorf("%s balance = %d", code, tot[0]-tot[1])
		}
	}

	// A partial credit on a demo invoice posts Dr returns and VAT, Cr receivable.
	b := demoBook(t)
	cn := must[CreditNote](t)(b.acc.issueCreditNote("INV-00002", testToday, "Goodwill discount", 10_000_00, testNow))
	if cn.VATSatang != 700_00 || cn.TotalSatang != 10_700_00 {
		t.Fatalf("credit note = %+v", cn)
	}
	e := b.acc.entries[b.acc.byID[cn.EntryID]]
	if len(e.Lines) != 3 || e.Lines[0] != line(acctSalesReturns, 10_000_00, 0) || e.Lines[1] != line(acctOutputVAT, 700_00, 0) || e.Lines[2] != line(acctReceivable, 0, 10_700_00) {
		t.Fatalf("credit note entry = %+v", e.Lines)
	}
	// The exempt check-up invoice credits without VAT, and a closed date changes nothing.
	if cn := must[CreditNote](t)(b.acc.issueCreditNote("INV-00001", testToday, "Two employees absent", 1_000_00, testNow)); cn.VATSatang != 0 {
		t.Fatalf("exempt credit = %+v", cn)
	}
	_, err = b.acc.issueCreditNote("INV-00001", "2026-10-15", "Backdated", 1_00, testNow)
	wantErr(t, err, ErrPeriodClosed)
	if b.acc.invoices[0].CreditedSatang != 1_000_00 {
		t.Fatalf("refused credit changed the invoice: %+v", b.acc.invoices[0])
	}
}
