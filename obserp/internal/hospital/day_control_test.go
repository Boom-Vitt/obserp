package hospital

import (
	"math"
	"reflect"
	"testing"
)

func controlPayers(self, insurer, sso, nhso int64) []PayerAmount {
	return []PayerAmount{{PayerSelfPay, self}, {PayerInsurer, insurer}, {PayerSSO, sso},
		{PayerNHSO, nhso}, {PayerCSMBS, 0}, {PayerCorporate, 0}}
}

func TestCompareDayOmissionAndReplay(t *testing.T) {
	l := NewLedger()
	for range 2 {
		if _, err := l.Ingest(tFirstBatch()); err != nil {
			t.Fatal(err)
		}
	}
	report := l.TieOut(tHospital, tDay)
	control := DayControl{tHospital, tDay, 2, controlPayers(307_001, 800_000, 0, 0)}
	got, err := CompareDay(control, report)
	want := []PayerDifference{{PayerSelfPay, 307_001, 307_000, 307_000}}
	if !report.Tied || err != nil || got.Matched || got.MessagesExpected != 2 || got.MessagesPosted != 1 ||
		got.DuplicatesIgnored != 1 || !reflect.DeepEqual(got.Differences, want) {
		t.Fatalf("missing message hidden by replay: %+v, %v", got, err)
	}
	control.ByPayer[0].AmountSatang--
	if got, err = CompareDay(control, report); err != nil || got.Matched || len(got.Differences) != 0 {
		t.Fatalf("count alone must block: %+v, %v", got, err)
	}
	control.Messages = 1
	if got, err = CompareDay(control, report); err != nil || !got.Matched || got.DuplicatesIgnored != 1 {
		t.Fatalf("replay added to posted count: %+v, %v", got, err)
	}
	report.MessagesRejected = 1
	if got, err = CompareDay(control, report); err != nil || got.Matched || got.MessagesRejected != 1 {
		t.Fatalf("rejection requires review: %+v, %v", got, err)
	}
}

func TestCompareDaySignedAndOffsetting(t *testing.T) {
	c := DayControl{tHospital, tDay, 2, controlPayers(101, 0, -51, 0)}
	r := TieOutReport{HospitalID: tHospital, BusinessDate: tDay, Tied: true, MessagesPosted: 2,
		HISNetSatang: 50, ERPGLSatang: 50, ByPayer: []PayerTieOut{{PayerSSO, -51, -51, 0}, {PayerSelfPay, 101, 101, 0}}}
	if got, err := CompareDay(c, r); err != nil || !got.Matched {
		t.Fatalf("signed totals: %+v, %v", got, err)
	}
	c.ByPayer = controlPayers(100, 0, -50, 0)
	want := []PayerDifference{{PayerSelfPay, 100, 101, 101}, {PayerSSO, -50, -51, -51}}
	if got, err := CompareDay(c, r); err != nil || got.Matched || !reflect.DeepEqual(got.Differences, want) {
		t.Fatalf("offsetting one-satang differences: %+v, %v", got, err)
	}
	c.ByPayer = controlPayers(0, 0, 0, 50)
	if got, err := CompareDay(c, r); err != nil || got.Matched || len(got.Differences) != 3 {
		t.Fatalf("payers appearing on only one side: %+v, %v", got, err)
	}
	r.ByPayer = []PayerTieOut{{PayerSSO, -51, -50, -1}, {PayerSelfPay, 101, 100, 1}}
	if got, err := CompareDay(c, r); err == nil || got.Matched {
		t.Fatal("trusted tied despite offsetting GL errors")
	}
	r.Tied = false
	if got, err := CompareDay(c, r); err != nil || got.Matched || len(got.Differences) != 3 {
		t.Fatalf("legitimate untied report: %+v, %v", got, err)
	}
}

func TestCompareDayZeroNetNeedsEvidence(t *testing.T) {
	c := DayControl{tHospital, tDay, 2, controlPayers(5, 0, -5, 0)}
	r := TieOutReport{HospitalID: tHospital, BusinessDate: tDay, MessagesPosted: 2, Tied: true,
		ByPayer: []PayerTieOut{{PayerSSO, -5, -5, 0}, {PayerSelfPay, 5, 5, 0}}}
	if got, err := CompareDay(c, r); err != nil || !got.Matched {
		t.Fatalf("zero net with payer balances: %+v, %v", got, err)
	}
	r.ByPayer = nil
	if got, err := CompareDay(c, r); err == nil || got.Matched {
		t.Fatal("zero totals without payer evidence accepted")
	}
	c.ByPayer = controlPayers(0, 0, 0, 0)
	if err := c.Validate(); err == nil {
		t.Fatal("empty control disguised as a zero balance")
	}
}

func TestCompareDayRefusesInvalidEvidence(t *testing.T) {
	for name, change := range map[string]func(*DayControl, *TieOutReport){
		"wrong site":         func(_ *DayControl, r *TieOutReport) { r.HospitalID = "OTHER" },
		"wrong date":         func(_ *DayControl, r *TieOutReport) { r.BusinessDate = "2026-12-22" },
		"invalid site":       func(c *DayControl, r *TieOutReport) { c.HospitalID, r.HospitalID = "bad code", "bad code" },
		"group":              func(c *DayControl, r *TieOutReport) { c.HospitalID, r.HospitalID = EntityGroup, EntityGroup },
		"invalid date":       func(c *DayControl, r *TieOutReport) { c.BusinessDate, r.BusinessDate = "2026-02-29", "2026-02-29" },
		"year zero":          func(c *DayControl, r *TieOutReport) { c.BusinessDate, r.BusinessDate = "0000-01-01", "0000-01-01" },
		"no messages":        func(c *DayControl, _ *TieOutReport) { c.Messages = 0 },
		"excess messages":    func(c *DayControl, _ *TieOutReport) { c.Messages = maxLedgerMessages + 1 },
		"no postings":        func(_ *DayControl, r *TieOutReport) { r.MessagesPosted = 0 },
		"negative replays":   func(_ *DayControl, r *TieOutReport) { r.DuplicatesIgnored = -1 },
		"bad rejections":     func(_ *DayControl, r *TieOutReport) { r.MessagesRejected = -1 },
		"empty control":      func(c *DayControl, _ *TieOutReport) { c.ByPayer = nil },
		"empty ledger":       func(_ *DayControl, r *TieOutReport) { r.ByPayer = nil },
		"unknown control":    func(c *DayControl, _ *TieOutReport) { c.ByPayer[0].PayerType = "OTHER" },
		"unknown ledger":     func(_ *DayControl, r *TieOutReport) { r.ByPayer[0].PayerType = "OTHER" },
		"duplicate control":  func(c *DayControl, _ *TieOutReport) { c.ByPayer = append(c.ByPayer, c.ByPayer[0]) },
		"duplicate ledger":   func(_ *DayControl, r *TieOutReport) { r.ByPayer = append(r.ByPayer, r.ByPayer[0]) },
		"overflow control":   func(c *DayControl, _ *TieOutReport) { c.ByPayer[0].AmountSatang = math.MinInt64 },
		"overflow volume":    func(c *DayControl, _ *TieOutReport) { c.ByPayer[2].AmountSatang = -MaxSatang },
		"omitted zero payer": func(c *DayControl, _ *TieOutReport) { c.ByPayer = c.ByPayer[:5] },
		"overflow ledger":    func(_ *DayControl, r *TieOutReport) { r.ByPayer[0].GLSatang = MaxSatang + 1 },
		"HIS total":          func(_ *DayControl, r *TieOutReport) { r.HISNetSatang++ },
		"GL total":           func(_ *DayControl, r *TieOutReport) { r.ERPGLSatang++ },
		"payer diff":         func(_ *DayControl, r *TieOutReport) { r.ByPayer[0].DiffSatang++ },
		"overall diff":       func(_ *DayControl, r *TieOutReport) { r.DiffSatang++ },
		"false untied":       func(_ *DayControl, r *TieOutReport) { r.Tied = false },
	} {
		t.Run(name, func(t *testing.T) {
			c := DayControl{tHospital, tDay, 1, controlPayers(1, 0, 0, 0)}
			r := TieOutReport{HospitalID: tHospital, BusinessDate: tDay, Tied: true, MessagesPosted: 1,
				HISNetSatang: 1, ERPGLSatang: 1, ByPayer: []PayerTieOut{{PayerSelfPay, 1, 1, 0}}}
			change(&c, &r)
			if got, err := CompareDay(c, r); err == nil || !reflect.DeepEqual(got, DayComparison{}) {
				t.Fatalf("invalid evidence returned %+v, %v", got, err)
			}
		})
	}
}
