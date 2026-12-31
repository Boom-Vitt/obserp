package hospital

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestHospitalLateMixedPayerAdjustments(t *testing.T) {
	l := NewLedger()
	midnight := time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC)
	saleDay := BusinessDate(midnight.Add(-time.Second))
	creditDay := BusinessDate(midnight)
	voidDay := BusinessDate(midnight.Add(24 * time.Hour))
	if saleDay != tDay || creditDay != "2026-12-22" || voidDay != "2026-12-23" {
		t.Fatalf("Bangkok dates = %s, %s, %s", saleDay, creditDay, voidDay)
	}

	post := func(b Batch, want int64) IngestResult {
		t.Helper()
		got, err := l.Ingest(b)
		if err != nil || got.Status != StatusPosted || got.PostedSatang != want || got.Journal == nil || got.Journal.Date != b.BusinessDate {
			t.Fatalf("post %s/%s = %+v, %v, want %d satang on %s", b.HospitalID, b.MsgControlID, got, err, want, b.BusinessDate)
		}
		return got
	}
	refuse := func(b Batch, want error) {
		t.Helper()
		before := l.TrialBalance(b.HospitalID, "")
		got, err := l.Ingest(b)
		if !errors.Is(err, want) || got.PostedSatang != 0 || got.Journal != nil {
			t.Fatalf("refuse %s = %+v, %v, want %v", b.MsgControlID, got, err, want)
		}
		if after := l.TrialBalance(b.HospitalID, ""); !slices.Equal(before, after) {
			t.Fatalf("refused %s changed balances from %v to %v", b.MsgControlID, before, after)
		}
	}
	checkDay := func(site, day string, posted, duplicates, rejected int, self, insurer int64) {
		t.Helper()
		got := l.TieOut(site, day)
		t.Logf("%s %s posted=%d duplicate=%d rejected=%d HIS=%d GL=%d satang payers=%+v",
			site, day, got.MessagesPosted, got.DuplicatesIgnored, got.MessagesRejected, got.HISNetSatang, got.ERPGLSatang, got.ByPayer)
		want := []PayerTieOut{{PayerSelfPay, self, self, 0}, {PayerInsurer, insurer, insurer, 0}}
		if !got.Tied || got.DiffSatang != 0 || got.HISNetSatang != self+insurer || got.ERPGLSatang != self+insurer ||
			got.MessagesPosted != posted || got.DuplicatesIgnored != duplicates || got.MessagesRejected != rejected || !slices.Equal(got.ByPayer, want) {
			t.Fatalf("%s/%s = %+v, want posted/duplicate/rejected %d/%d/%d and %v", site, day, got, posted, duplicates, rejected, want)
		}
	}

	// Another site already has the same message, encounter and transaction references.
	other := tBatch("SALE", tCharge("T1", "VN1", "OPD", "", PayerAmount{PayerSelfPay, 5_000}, PayerAmount{PayerInsurer, 8_000}))
	other.HospitalID = "TEST-B"
	post(other, 13_000)
	otherBalances := l.TrialBalance(other.HospitalID, "")
	credit := tBatch("RETURN", Charge{TxnRef: "C1", Type: ChargeTypeCredit, ReversesTxnRef: "T1", EncounterRef: "VN1",
		Payers: []PayerAmount{{PayerSelfPay, 1_009}, {PayerInsurer, 2_206}}})
	credit.BusinessDate = creditDay
	refuse(credit, ErrUnknownOriginal)

	// The late sale arrives, then the void beats the credit retry. Its control
	// total covers only the post-credit remainder.
	sale := tBatch("SALE", tCharge("T1", "VN1", "RETAIL-OTC", RevRetail, PayerAmount{PayerSelfPay, 4_002}, PayerAmount{PayerInsurer, 6_699}))
	post(sale, 10_701)
	void := tBatch("CANCEL", Charge{TxnRef: "V1", Type: ChargeTypeVoid, ReversesTxnRef: "T1", EncounterRef: "VN1"})
	remainder := int64(-7_486)
	void.BusinessDate, void.ControlTotalSatang = voidDay, &remainder
	refuse(void, ErrControlTotal)
	credited := post(credit, -3_215)
	voided := post(void, -7_486)

	// Both acknowledgements were lost. Resends on the next day keep their original posting dates.
	replay := func(b Batch, first IngestResult) {
		t.Helper()
		b.BusinessDate = "2026-12-24"
		got, err := l.Ingest(b)
		if err != nil || got.Status != StatusDuplicate || got.EntryRef != first.EntryRef || got.BusinessDate != first.BusinessDate ||
			got.PostedSatang != 0 || got.Journal != nil {
			t.Fatalf("resend %s = %+v, %v", b.MsgControlID, got, err)
		}
	}
	replay(credit, credited)
	replay(void, voided)
	if got := l.TieOut(tHospital, "2026-12-24"); !got.Tied || len(got.ByPayer) != 0 ||
		got.MessagesPosted != 0 || got.DuplicatesIgnored != 0 || got.MessagesRejected != 0 {
		t.Fatalf("resends created activity on a new business day: %+v", got)
	}

	checkDay(tHospital, saleDay, 1, 0, 0, 4_002, 6_699)
	checkDay(tHospital, creditDay, 1, 1, 1, -1_009, -2_206)
	checkDay(tHospital, voidDay, 1, 1, 1, -2_993, -4_493)
	checkDay(other.HospitalID, saleDay, 1, 0, 0, 5_000, 8_000)
	if got := l.TrialBalance(other.HospitalID, ""); !slices.Equal(got, otherBalances) {
		t.Fatalf("other site's balances changed from %v to %v", otherBalances, got)
	}
	if got := tBalances(t, l, creditDay); got[AcctOutputVAT] != -490 || got["420200"] != -6_996 {
		t.Fatalf("after partial credit = %v", got)
	}
	for account, amount := range tBalances(t, l, "") {
		if amount != 0 {
			t.Fatalf("after void and resends %s still holds %d satang", account, amount)
		}
	}
}
