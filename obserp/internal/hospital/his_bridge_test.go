package hospital

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"
)

const (
	tHospital = "DGH9"
	tDay      = "2026-12-21"
)

func tCharge(ref, encounter, costCenter string, class RevenueClass, payers ...PayerAmount) Charge {
	return Charge{TxnRef: ref, EncounterRef: encounter, CostCenter: costCenter, RevenueClass: class, Payers: payers}
}

func tBatch(control string, charges ...Charge) Batch {
	return Batch{HospitalID: tHospital, SendingApp: "HIS", MsgControlID: control, BusinessDate: tDay, Charges: charges}
}

// tFirstBatch is a split-payer medical charge and a 7% retail sale: 11,070.00 THB.
func tFirstBatch() Batch {
	total := int64(1_107_000)
	b := tBatch("M1",
		tCharge("T1", "AN1", "WARD5", "", PayerAmount{PayerInsurer, 800_000}, PayerAmount{PayerSelfPay, 200_000}),
		tCharge("T2", "VN1", "RETAIL-OTC", RevRetail, PayerAmount{PayerSelfPay, 107_000}),
	)
	b.ControlTotalSatang = &total
	return b
}

func tBalances(t *testing.T, l *Ledger, asOf string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	var sum int64
	for _, row := range l.TrialBalance(tHospital, asOf) {
		out[row.Account] = row.BalanceSatang
		sum += row.BalanceSatang
		if row.AccountName == "" {
			t.Errorf("account %s has no name", row.Account)
		}
	}
	if sum != 0 {
		t.Fatalf("trial balance does not sum to zero: %d (%v)", sum, out)
	}
	return out
}

func TestHospitalMoneyRounding(t *testing.T) {
	cases := []struct{ amount, num, den, want int64 }{
		{5, 1, 2, 3}, {-5, 1, 2, -3}, {1, 1, 3, 0}, {2, 1, 3, 1}, {-2, 1, 3, -1},
		{107_000, 10000, 10700, 100_000}, {0, 7, 9, 0}, {MaxSatang, 10000, 10000, MaxSatang},
	}
	for _, c := range cases {
		if got, err := mulDivHalfUp(c.amount, c.num, c.den); err != nil || got != c.want {
			t.Errorf("mulDivHalfUp(%d,%d,%d) = %d, %v; want %d", c.amount, c.num, c.den, got, err, c.want)
		}
	}
	if _, err := mulDivHalfUp(1, 1, 0); !errors.Is(err, ErrBadRatio) {
		t.Errorf("zero denominator: %v", err)
	}
	if _, err := mulDivHalfUp(1, -1, 2); !errors.Is(err, ErrBadRatio) {
		t.Errorf("negative numerator: %v", err)
	}
	if _, err := mulDivHalfUp(math.MaxInt64, 2, 1); !errors.Is(err, ErrAmountRange) {
		t.Errorf("overflow: %v", err)
	}
	if got := ratioBps(8_999_999, 10_000_000); got != 8999 {
		t.Errorf("ratioBps truncates: got %d", got)
	}
	if ratioBps(MaxSatang, MaxSatang) != 10000 || ratioBps(1, 0) != 0 {
		t.Error("ratioBps bounds")
	}
	if _, err := addSatang(MaxSatang, 1); !errors.Is(err, ErrAmountRange) {
		t.Errorf("addSatang range: %v", err)
	}
	if _, err := addSatang(math.MaxInt64, math.MaxInt64); !errors.Is(err, ErrAmountRange) {
		t.Errorf("addSatang operand overflow: %v", err)
	}
	if _, err := addSatang(10, math.MaxInt64); !errors.Is(err, ErrAmountRange) {
		t.Errorf("addSatang right operand overflow: %v", err)
	}
}

func TestHospitalIngestPostsBalancedJournalAndTiesOut(t *testing.T) {
	l := NewLedger()
	res, err := l.Ingest(tFirstBatch())
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPosted || res.PostedSatang != 1_107_000 || res.EntryRef != "HIS:DGH9:HIS:M1" || res.BusinessDate != tDay {
		t.Fatalf("result = %+v", res)
	}
	want := []JournalLine{
		{Account: "113001", AccountName: "AR - Self pay", PayerType: PayerSelfPay, DebitSatang: 307_000},
		{Account: "113002", AccountName: "AR - Insurer (GOP)", PayerType: PayerInsurer, DebitSatang: 800_000},
		{Account: "215000", AccountName: "Output VAT", CreditSatang: 7_000},
		{Account: "410000", AccountName: "Revenue - Medical service (VAT exempt)", CostCenter: "WARD5", CreditSatang: 1_000_000},
		{Account: "420200", AccountName: "Revenue - Retail", CostCenter: "RETAIL-OTC", CreditSatang: 100_000},
	}
	if !reflect.DeepEqual(res.Journal.Lines, want) || res.Journal.TotalSatang != 1_107_000 || res.Journal.Date != tDay {
		t.Fatalf("journal = %+v", res.Journal)
	}
	tie := res.TieOut
	if !tie.Tied || tie.HISNetSatang != 1_107_000 || tie.ERPGLSatang != 1_107_000 || tie.DiffSatang != 0 || tie.MessagesPosted != 1 {
		t.Fatalf("tie-out = %+v", tie)
	}
	wantPayers := []PayerTieOut{{PayerSelfPay, 307_000, 307_000, 0}, {PayerInsurer, 800_000, 800_000, 0}}
	if !reflect.DeepEqual(tie.ByPayer, wantPayers) {
		t.Fatalf("by payer = %+v", tie.ByPayer)
	}
	bal := tBalances(t, l, "")
	if bal["113001"] != 307_000 || bal["410000"] != -1_000_000 || bal["215000"] != -7_000 {
		t.Fatalf("balances = %v", bal)
	}
	if got := l.Hospitals(); !reflect.DeepEqual(got, []string{tHospital}) || l.LatestDay(tHospital) != tDay || l.LatestDay("NONE") != "" {
		t.Fatalf("hospitals = %v, latest = %q", got, l.LatestDay(tHospital))
	}
}

func TestHospitalIngestReplayIsIgnoredAndConflictRefused(t *testing.T) {
	l := NewLedger()
	if _, err := l.Ingest(tFirstBatch()); err != nil {
		t.Fatal(err)
	}
	before := tBalances(t, l, "")

	replay, err := l.Ingest(tFirstBatch())
	if err != nil || replay.Status != StatusDuplicate || replay.PostedSatang != 0 || replay.Journal != nil || replay.EntryRef != "HIS:DGH9:HIS:M1" {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	if tie := replay.TieOut; !tie.Tied || tie.HISNetSatang != 1_107_000 || tie.MessagesPosted != 1 || tie.DuplicatesIgnored != 1 {
		t.Fatalf("replay tie-out = %+v", tie)
	}

	// An interface engine that restamps the resend after midnight still replays.
	late := tFirstBatch()
	late.BusinessDate = "2026-12-22"
	if res, err := l.Ingest(late); err != nil || res.Status != StatusDuplicate || res.BusinessDate != tDay || res.TieOut.BusinessDate != tDay {
		t.Fatalf("restamped replay = %+v, %v", res, err)
	}

	// The same key with different money is a different message: refuse it.
	changed := tFirstBatch()
	changed.ControlTotalSatang = nil
	changed.Charges[0].Payers[0].AmountSatang++
	if _, err := l.Ingest(changed); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("conflict = %v", err)
	}
	if after := tBalances(t, l, ""); !reflect.DeepEqual(before, after) {
		t.Fatalf("replays changed the ledger: %v -> %v", before, after)
	}
	if tie := l.TieOut(tHospital, tDay); tie.MessagesRejected != 1 || tie.DuplicatesIgnored != 2 || !tie.Tied {
		t.Fatalf("counters = %+v", tie)
	}
	// The same control ID from another sending system is a different message.
	other := tBatch("M1", tCharge("T1", "AN1", "LAB", "", PayerAmount{PayerSSO, 50}))
	other.SendingApp = "LIS"
	if res, err := l.Ingest(other); err != nil || res.Status != StatusPosted {
		t.Fatalf("other sending app = %+v, %v", res, err)
	}
}

func TestHospitalIngestVoidAndCreditReverseExactly(t *testing.T) {
	l := NewLedger()
	if _, err := l.Ingest(tFirstBatch()); err != nil {
		t.Fatal(err)
	}
	res, err := l.Ingest(tBatch("M2",
		Charge{TxnRef: "CN1", Type: ChargeTypeCredit, ReversesTxnRef: "T1", EncounterRef: "AN1", Payers: []PayerAmount{{PayerInsurer, 30_000}}},
		Charge{TxnRef: "V1", Type: ChargeTypeVoid, ReversesTxnRef: "T2", EncounterRef: "VN1"},
	))
	if err != nil {
		t.Fatal(err)
	}
	want := []JournalLine{
		{Account: "113001", AccountName: "AR - Self pay", PayerType: PayerSelfPay, CreditSatang: 107_000},
		{Account: "113002", AccountName: "AR - Insurer (GOP)", PayerType: PayerInsurer, CreditSatang: 30_000},
		{Account: "215000", AccountName: "Output VAT", DebitSatang: 7_000},
		{Account: "410000", AccountName: "Revenue - Medical service (VAT exempt)", CostCenter: "WARD5", DebitSatang: 30_000},
		{Account: "420200", AccountName: "Revenue - Retail", CostCenter: "RETAIL-OTC", DebitSatang: 100_000},
	}
	if res.PostedSatang != -137_000 || !reflect.DeepEqual(res.Journal.Lines, want) {
		t.Fatalf("reversal = %d %+v", res.PostedSatang, res.Journal.Lines)
	}
	if tie := res.TieOut; !tie.Tied || tie.HISNetSatang != 970_000 || tie.ERPGLSatang != 970_000 {
		t.Fatalf("tie-out = %+v", tie)
	}

	// Voiding the rest of T1 takes exactly what is left of each payer.
	res, err = l.Ingest(tBatch("M3", Charge{TxnRef: "V2", Type: ChargeTypeVoid, ReversesTxnRef: "T1", EncounterRef: "AN1"}))
	if err != nil || res.PostedSatang != -970_000 {
		t.Fatalf("void rest = %+v, %v", res, err)
	}
	for account, v := range tBalances(t, l, "") {
		if v != 0 {
			t.Errorf("account %s is %d after everything was reversed", account, v)
		}
	}
	if _, err := l.Ingest(tBatch("M4", Charge{TxnRef: "V3", Type: ChargeTypeVoid, ReversesTxnRef: "T1", EncounterRef: "AN1"})); !errors.Is(err, ErrCreditExceeds) {
		t.Fatalf("second void = %v", err)
	}
}

func TestHospitalIngestRefusesBadReversals(t *testing.T) {
	credit := func(ref, reverses, encounter string, payer PayerType, amount int64) Charge {
		return Charge{TxnRef: ref, Type: ChargeTypeCredit, ReversesTxnRef: reverses, EncounterRef: encounter, Payers: []PayerAmount{{payer, amount}}}
	}
	cases := []struct {
		name string
		line Charge
		want error
	}{
		{"over the payer's part", credit("C", "T1", "AN1", PayerInsurer, 800_001), ErrCreditExceeds},
		{"payer not on the original", credit("C", "T1", "AN1", PayerSSO, 1), ErrCreditExceeds},
		{"unknown original", credit("C", "NOPE", "AN1", PayerInsurer, 1), ErrUnknownOriginal},
		{"other encounter", credit("C", "T1", "AN2", PayerInsurer, 1), ErrCreditMismatch},
		{"void of unknown", Charge{TxnRef: "V", Type: ChargeTypeVoid, ReversesTxnRef: "NOPE", EncounterRef: "AN1"}, ErrUnknownOriginal},
	}
	for _, c := range cases {
		l := NewLedger()
		if _, err := l.Ingest(tFirstBatch()); err != nil {
			t.Fatal(err)
		}
		before := tBalances(t, l, "")
		// A good line ahead of the bad one must not be posted either.
		_, err := l.Ingest(tBatch("M2", tCharge("T9", "AN9", "LAB", "", PayerAmount{PayerSSO, 5_000}), c.line))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if after := tBalances(t, l, ""); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: a refused message changed the ledger", c.name)
		}
		// Nothing of the refused message stuck: its good line posts later.
		if _, err := l.Ingest(tBatch("M3", tCharge("T9", "AN9", "LAB", "", PayerAmount{PayerSSO, 5_000}))); err != nil {
			t.Errorf("%s: txn_ref of a refused message was burned: %v", c.name, err)
		}
	}

	// A charge and its own credit may travel in one message.
	l := NewLedger()
	res, err := l.Ingest(tBatch("M1",
		tCharge("T1", "AN1", "WARD5", "", PayerAmount{PayerSelfPay, 1_000}),
		credit("C1", "T1", "AN1", PayerSelfPay, 400),
	))
	if err != nil || res.PostedSatang != 600 {
		t.Fatalf("same-message credit = %+v, %v", res, err)
	}

	// Reversals cannot reuse a prior txn_ref, be reversed themselves, or carry free-text PHI.
	if _, err := l.Ingest(tBatch("M2", credit("C1", "T1", "AN1", PayerSelfPay, 100))); !errors.Is(err, ErrDuplicateTxn) {
		t.Fatalf("duplicate credit txn_ref = %v, want ErrDuplicateTxn", err)
	}
	if _, err := l.Ingest(tBatch("M3", credit("C2", "C1", "AN1", PayerSelfPay, 100))); !errors.Is(err, ErrUnknownOriginal) {
		t.Fatalf("reversing a credit = %v, want ErrUnknownOriginal", err)
	}
	phiCredit := credit("C3", "T1", "AN1", PayerSelfPay, 100)
	phiCredit.CostCenter = "สมชาย ใจดี"
	if _, err := l.Ingest(tBatch("M4", phiCredit)); !errors.Is(err, ErrChargeRef) {
		t.Fatalf("PHI in credit cost_center = %v, want ErrChargeRef", err)
	}
	badControl := int64(999)
	replayBadTotal := tBatch("M1",
		tCharge("T1", "AN1", "WARD5", "", PayerAmount{PayerSelfPay, 1_000}),
		credit("C1", "T1", "AN1", PayerSelfPay, 400),
	)
	replayBadTotal.ControlTotalSatang = &badControl
	if _, err := l.Ingest(replayBadTotal); !errors.Is(err, ErrControlTotal) {
		t.Fatalf("replay with wrong control total = %v, want ErrControlTotal", err)
	}
}

func TestHospitalIngestValidation(t *testing.T) {
	good := func() Batch { return tBatch("M1", tCharge("T1", "AN1", "WARD5", "", PayerAmount{PayerSelfPay, 100})) }
	wrongTotal := int64(99)
	cases := []struct {
		name   string
		mutate func(*Batch)
		want   error
	}{
		{"no hospital", func(b *Batch) { b.HospitalID = "" }, ErrBatchHeader},
		{"bad date", func(b *Batch) { b.BusinessDate = "21/12/2026" }, ErrBatchHeader},
		{"control id with a space", func(b *Batch) { b.MsgControlID = "M 1" }, ErrBatchHeader},
		{"no charges", func(b *Batch) { b.Charges = nil }, ErrBatchSize},
		{"too many charges", func(b *Batch) { b.Charges = make([]Charge, maxBatchCharges+1) }, ErrBatchSize},
		{"free text in a reference", func(b *Batch) { b.Charges[0].EncounterRef = "สมชาย ใจดี" }, ErrChargeRef},
		{"no cost center", func(b *Batch) { b.Charges[0].CostCenter = "" }, ErrChargeRef},
		{"drug code with letters", func(b *Batch) { b.Charges[0].TMTCode = "12A" }, ErrChargeRef},
		{"charge that reverses", func(b *Batch) { b.Charges[0].ReversesTxnRef = "T0" }, ErrChargeRef},
		{"unknown class", func(b *Batch) { b.Charges[0].RevenueClass = "SPA" }, ErrChargeClass},
		{"unknown type", func(b *Batch) { b.Charges[0].Type = "PAYMENT" }, ErrChargeType},
		{"unknown payer", func(b *Batch) { b.Charges[0].Payers[0].PayerType = "BITCOIN" }, ErrPayerSplit},
		{"zero amount", func(b *Batch) { b.Charges[0].Payers[0].AmountSatang = 0 }, ErrPayerSplit},
		{"negative amount", func(b *Batch) { b.Charges[0].Payers[0].AmountSatang = -5 }, ErrPayerSplit},
		{"amount out of range", func(b *Batch) { b.Charges[0].Payers[0].AmountSatang = MaxSatang + 1 }, ErrPayerSplit},
		{"no payers", func(b *Batch) { b.Charges[0].Payers = nil }, ErrPayerSplit},
		{"payer twice", func(b *Batch) { b.Charges[0].Payers = []PayerAmount{{PayerSSO, 1}, {PayerSSO, 2}} }, ErrPayerSplit},
		{"void with amounts", func(b *Batch) {
			b.Charges[0] = Charge{TxnRef: "V", Type: ChargeTypeVoid, ReversesTxnRef: "T0", EncounterRef: "AN1", Payers: []PayerAmount{{PayerSSO, 1}}}
		}, ErrPayerSplit},
		{"batch total out of range", func(b *Batch) {
			b.Charges = []Charge{
				tCharge("T1", "AN1", "WARD5", "", PayerAmount{PayerSelfPay, MaxSatang}),
				tCharge("T2", "AN1", "WARD5", "", PayerAmount{PayerSelfPay, 1}),
			}
		}, ErrAmountRange},
		{"txn_ref twice in one message", func(b *Batch) { b.Charges = append(b.Charges, b.Charges[0]) }, ErrDuplicateTxn},
		{"control total off by one", func(b *Batch) { b.ControlTotalSatang = &wrongTotal }, ErrControlTotal},
	}
	for _, c := range cases {
		l := NewLedger()
		b := good()
		c.mutate(&b)
		if _, err := l.Ingest(b); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if rows := l.TrialBalance("", ""); len(rows) != 0 {
			t.Errorf("%s: a refused message was posted: %v", c.name, rows)
		}
	}

	l := NewLedger()
	if _, err := l.Ingest(good()); err != nil {
		t.Fatal(err)
	}
	again := good()
	again.MsgControlID = "M2"
	if _, err := l.Ingest(again); !errors.Is(err, ErrDuplicateTxn) {
		t.Fatalf("txn_ref reused by another message: %v", err)
	}
	if tie := l.TieOut(tHospital, tDay); tie.MessagesPosted != 1 || tie.MessagesRejected != 1 || tie.HISNetSatang != 100 || !tie.Tied {
		t.Fatalf("tie-out after a refusal = %+v", tie)
	}
}

func TestHospitalTieOutDetectsDrift(t *testing.T) {
	l := NewLedger()
	if _, err := l.Ingest(tFirstBatch()); err != nil {
		t.Fatal(err)
	}
	// A manual entry on a receivable control account bypasses the bridge.
	l.gl[glKey{tHospital, tDay, arAccount[PayerSelfPay]}] += 150
	tie := l.TieOut(tHospital, tDay)
	if tie.Tied || tie.DiffSatang != -150 || tie.HISNetSatang != 1_107_000 || tie.ERPGLSatang != 1_107_150 {
		t.Fatalf("drift not reported: %+v", tie)
	}
	if got := tie.ByPayer[0]; got.PayerType != PayerSelfPay || got.DiffSatang != -150 {
		t.Fatalf("drift not attributed to the payer: %+v", tie.ByPayer)
	}
	// Offsetting errors on two payers net to zero but are still not tied.
	l.gl[glKey{tHospital, tDay, arAccount[PayerInsurer]}] -= 150
	if tie := l.TieOut(tHospital, tDay); tie.DiffSatang != 0 || tie.Tied {
		t.Fatalf("offsetting drift read as tied: %+v", tie)
	}
	if empty := l.TieOut("NONE", tDay); !empty.Tied || empty.HISNetSatang != 0 || empty.ByPayer == nil {
		t.Fatalf("empty tie-out = %+v", empty)
	}
}

func TestHospitalIngestConcurrentReplaysPostOnce(t *testing.T) {
	l := NewLedger()
	const workers = 32
	var wg sync.WaitGroup
	posted := make([]int, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			if res, err := l.Ingest(tFirstBatch()); err != nil {
				t.Errorf("shared message: %v", err)
			} else if res.Status == StatusPosted {
				posted[w]++
			}
			own := tBatch(fmt.Sprintf("OWN-%d", w), tCharge(fmt.Sprintf("OWN-T%d", w), "AN7", "LAB", "", PayerAmount{PayerSSO, 1_000}))
			if _, err := l.Ingest(own); err != nil {
				t.Errorf("own message: %v", err)
			}
			_ = l.TieOut(tHospital, tDay)
			_ = l.TrialBalance(tHospital, "")
		}(w)
	}
	wg.Wait()
	total := 0
	for _, n := range posted {
		total += n
	}
	tie := l.TieOut(tHospital, tDay)
	if total != 1 || tie.HISNetSatang != 1_107_000+workers*1_000 || !tie.Tied || tie.MessagesPosted != workers+1 || tie.DuplicatesIgnored != workers-1 {
		t.Fatalf("posted %d times, tie-out %+v", total, tie)
	}
	tBalances(t, l, "")
}

func TestHospitalIPDWIPAccrualAndDayOneReversal(t *testing.T) {
	l := NewLedger()
	census := []WIPEncounter{{"AN1", "WARD5", 1_250_050}, {"AN2", "ICU", 4_800_025}, {"AN3", "WARD5", 10}}
	acc, err := l.AccrueIPDWIP(tHospital, "2026-11", census)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Status != StatusPosted || acc.TotalSatang != 6_050_085 || acc.Encounters != 3 {
		t.Fatalf("accrual = %+v", acc)
	}
	wantAccrual := []JournalLine{
		{Account: "114000", AccountName: "Accrued income - IPD unbilled WIP", DebitSatang: 6_050_085},
		{Account: "410000", AccountName: "Revenue - Medical service (VAT exempt)", CostCenter: "ICU", CreditSatang: 4_800_025},
		{Account: "410000", AccountName: "Revenue - Medical service (VAT exempt)", CostCenter: "WARD5", CreditSatang: 1_250_060},
	}
	if acc.Accrual.Date != "2026-11-30" || !reflect.DeepEqual(acc.Accrual.Lines, wantAccrual) {
		t.Fatalf("accrual entry = %+v", acc.Accrual)
	}
	if acc.Reversal.Date != "2026-12-01" || acc.Reversal.TotalSatang != 6_050_085 || acc.Reversal.Lines[0].CreditSatang != 6_050_085 || acc.Reversal.Lines[1].DebitSatang != 4_800_025 {
		t.Fatalf("reversal entry = %+v", acc.Reversal)
	}
	if monthEnd := tBalances(t, l, "2026-11-30"); monthEnd["114000"] != 6_050_085 || monthEnd["410000"] != -6_050_085 {
		t.Fatalf("month end = %v", monthEnd)
	}
	if dayOne := tBalances(t, l, "2026-12-01"); dayOne["114000"] != 0 || dayOne["410000"] != 0 {
		t.Fatalf("day one = %v", dayOne)
	}

	again, err := l.AccrueIPDWIP(tHospital, "2026-11", census)
	if err != nil || again.Status != StatusDuplicate || again.TotalSatang != 6_050_085 {
		t.Fatalf("rerun = %+v, %v", again, err)
	}
	if monthEnd := tBalances(t, l, "2026-11-30"); monthEnd["114000"] != 6_050_085 {
		t.Fatalf("rerun posted twice: %v", monthEnd)
	}
	if _, err := l.AccrueIPDWIP(tHospital, "2026-11", census[:2]); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed census = %v", err)
	}
	if latest, ok := l.LatestWIP(tHospital); !ok || latest.Period != "2026-11" {
		t.Fatalf("latest = %+v, %v", latest, ok)
	}

	leap, err := l.AccrueIPDWIP(tHospital, "2028-02", census[:1])
	if err != nil || leap.Accrual.Date != "2028-02-29" || leap.Reversal.Date != "2028-03-01" {
		t.Fatalf("leap February = %+v, %v", leap, err)
	}
	yearEnd, err := l.AccrueIPDWIP("DGH1", "2026-12", nil)
	if err != nil || yearEnd.Accrual.Date != "2026-12-31" || yearEnd.Reversal.Date != "2027-01-01" || yearEnd.TotalSatang != 0 {
		t.Fatalf("empty December = %+v, %v", yearEnd, err)
	}

	bad := []struct {
		period string
		census []WIPEncounter
		want   error
	}{
		{"2026-13", census, ErrPeriod},
		{"2026-1", census, ErrPeriod},
		{"2026-10", []WIPEncounter{{"AN1", "WARD5", 1}, {"AN1", "ICU", 1}}, ErrDuplicateEncounter},
		{"2026-10", []WIPEncounter{{"AN1", "WARD5", 0}}, ErrAmountRange},
		{"2026-10", []WIPEncounter{{"AN 1", "WARD5", 5}}, ErrChargeRef},
		{"2026-10", []WIPEncounter{{"AN1", "WARD5", MaxSatang}, {"AN2", "WARD5", 1}}, ErrAmountRange},
	}
	for _, c := range bad {
		if _, err := l.AccrueIPDWIP(tHospital, c.period, c.census); !errors.Is(err, c.want) {
			t.Errorf("period %s: err = %v, want %v", c.period, err, c.want)
		}
	}
}

func TestHospitalLongstayInvoicePostsOnce(t *testing.T) {
	run, err := BillLongstay([]LongstayContract{{
		ContractRef: "LSC-1", UnitRef: "LS-01", PackageCode: "LS-CARE", Start: "2026-01-01",
		MonthlyVatableSatang: 8_600_000, MonthlyExemptSatang: 1_800_000,
	}}, "2026-12", 10)
	if err != nil {
		t.Fatal(err)
	}
	l := NewLedger()
	batch := LongstayBatch("LONGSTAY", "2026-12-01", run.Invoices[0])
	first, err := l.Ingest(batch)
	if err != nil || first.Status != StatusPosted || first.PostedSatang != 11_002_000 {
		t.Fatalf("first run = %+v, %v", first, err)
	}
	if second, err := l.Ingest(batch); err != nil || second.Status != StatusDuplicate {
		t.Fatalf("second run = %+v, %v", second, err)
	}
	bal := map[string]int64{}
	for _, row := range l.TrialBalance("LONGSTAY", "") {
		bal[row.Account] = row.BalanceSatang
	}
	// The ledger must recover the invoice's own price and VAT from the gross.
	want := map[string]int64{"113001": 11_002_000, "215000": -602_000, "410000": -1_800_000, "420600": -8_600_000}
	if !reflect.DeepEqual(bal, want) {
		t.Fatalf("balances = %v, want %v", bal, want)
	}
}

func TestHospitalLedgerVolumeStaysInSafeRange(t *testing.T) {
	l := NewLedger()
	big := func(control, ref string, amount int64) Batch {
		return tBatch(control, tCharge(ref, "AN1", "WARD5", "", PayerAmount{PayerSelfPay, amount}))
	}
	if _, err := l.Ingest(big("M1", "T1", MaxSatang-10)); err != nil {
		t.Fatal(err)
	}
	// Sums across messages can never leave the safe range: the ledger refuses first.
	if _, err := l.Ingest(big("M2", "T2", 11)); !errors.Is(err, ErrLedgerFull) {
		t.Fatalf("over the lifetime volume = %v", err)
	}
	if _, err := l.AccrueIPDWIP(tHospital, "2026-11", []WIPEncounter{{"AN1", "WARD5", 6}}); !errors.Is(err, ErrLedgerFull) {
		t.Fatalf("accrual and reversal over the volume = %v", err)
	}
	if _, err := l.Ingest(big("M3", "T3", 10)); err != nil {
		t.Fatalf("exactly up to the limit = %v", err)
	}
	if bal := tBalances(t, l, ""); bal["113001"] != MaxSatang || bal["410000"] != -MaxSatang {
		t.Fatalf("balances = %v", bal)
	}
	// Voids take their amounts from the ledger, so they are range-checked too.
	voids := NewLedger()
	if _, err := voids.Ingest(tBatch("M1", tCharge("T1", "AN1", "WARD5", "", PayerAmount{PayerSelfPay, MaxSatang/2 + 1}))); err != nil {
		t.Fatal(err)
	}
	if _, err := voids.Ingest(tBatch("M2", Charge{TxnRef: "V1", Type: ChargeTypeVoid, ReversesTxnRef: "T1", EncounterRef: "AN1"})); !errors.Is(err, ErrLedgerFull) {
		t.Fatalf("void past the volume = %v", err)
	}
	if tie := voids.TieOut(tHospital, tDay); !tie.Tied || tie.HISNetSatang != MaxSatang/2+1 {
		t.Fatalf("refused void changed the ledger: %+v", tie)
	}
}

func TestHospitalStepwiseReversalClearsVATExactly(t *testing.T) {
	l := NewLedger()
	// 1,000 satang including VAT: 935 price + 65 VAT.
	if _, err := l.Ingest(tBatch("M1", tCharge("T1", "VN1", "RETAIL-OTC", RevRetail, PayerAmount{PayerSelfPay, 600}, PayerAmount{PayerCorporate, 400}))); err != nil {
		t.Fatal(err)
	}
	if bal := tBalances(t, l, ""); bal["215000"] != -65 || bal["420200"] != -935 {
		t.Fatalf("after the sale = %v", bal)
	}
	credit := func(control string, payer PayerType, amount int64) {
		t.Helper()
		c := Charge{TxnRef: control, Type: ChargeTypeCredit, ReversesTxnRef: "T1", EncounterRef: "VN1", Payers: []PayerAmount{{payer, amount}}}
		if _, err := l.Ingest(tBatch(control, c)); err != nil {
			t.Fatal(err)
		}
	}
	credit("C1", PayerSelfPay, 1)     // 65 x 1/1000 rounds to 0 VAT
	credit("C2", PayerCorporate, 399) // 65 x 399/999 = 25.96 -> 26
	for i := 0; i < 99; i++ {         // ninety-nine one-satang credit notes
		credit(fmt.Sprintf("S%d", i), PayerSelfPay, 1)
	}
	if bal := tBalances(t, l, ""); bal["113001"]+bal["113006"] != 501 {
		t.Fatalf("receivable left = %v", bal)
	}
	if _, err := l.Ingest(tBatch("V", Charge{TxnRef: "V", Type: ChargeTypeVoid, ReversesTxnRef: "T1", EncounterRef: "VN1"})); err != nil {
		t.Fatal(err)
	}
	for account, v := range tBalances(t, l, "") {
		if v != 0 {
			t.Errorf("account %s keeps %d after the charge was fully reversed", account, v)
		}
	}
}
