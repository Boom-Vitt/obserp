package hospital

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

var tDemoAsOf = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC) // 10:00 in Bangkok

func tDemoOverview(t *testing.T) (*Book, Overview) {
	t.Helper()
	book, err := NewDemoBook(tDemoAsOf)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := book.Overview(tDemoAsOf)
	if err != nil {
		t.Fatal(err)
	}
	return book, ov
}

func TestHospitalDemoOverviewTiesOutEveryEntity(t *testing.T) {
	book, ov := tDemoOverview(t)
	wantIDs := []string{"DGH9", "DGH1", "DGH3", "DGH8", "DGH-RIVERSIDE2", "DGH-SEASIDE", "PARKSIDE", "LONGSTAY", "DGH-NEW"}
	if len(ov.Entities) != len(wantIDs) || !ov.Demo || ov.AsOf != "2026-12-21" || ov.Persistence != "memory" {
		t.Fatalf("overview header = %d entities, demo %v, as of %s", len(ov.Entities), ov.Demo, ov.AsOf)
	}
	rules := map[string]bool{}
	var revenue, receivable, his, wip int64
	for i, e := range ov.Entities {
		if e.ID != wantIDs[i] || e.NameEN == "" || e.NameTH == "" {
			t.Errorf("entity %d = %+v", i, e.Entity)
		}
		if tie := e.TieOut; !tie.Tied || tie.DiffSatang != 0 || tie.HISNetSatang != tie.ERPGLSatang || tie.HISNetSatang <= 0 || tie.MessagesRejected != 0 {
			t.Errorf("%s does not tie out: %+v", e.ID, tie)
		}
		if e.RevenueSatang != e.ExemptRevenueSatang+e.VatableRevenueSatang || e.ReceivableSatang != e.RevenueSatang+e.OutputVATSatang {
			t.Errorf("%s: receivable %d is not revenue %d plus VAT %d", e.ID, e.ReceivableSatang, e.RevenueSatang, e.OutputVATSatang)
		}
		if e.MixedVAT == nil || e.MixedVAT.OutputVATSatang != e.OutputVATSatang {
			t.Errorf("%s: mixed VAT does not use the GL's output VAT: %+v", e.ID, e.MixedVAT)
		} else {
			rules[e.MixedVAT.Rule] = true
		}
		var sum int64
		for _, row := range book.Ledger.TrialBalance(e.ID, "") {
			sum += row.BalanceSatang
		}
		if sum != 0 {
			t.Errorf("%s: trial balance is off by %d", e.ID, sum)
		}
		revenue += e.RevenueSatang
		receivable += e.ReceivableSatang
		his += e.TieOut.HISNetSatang
		if e.IPDWIP != nil {
			wip += e.IPDWIP.TotalSatang
			if e.IPDWIP.Period != "2026-11" || e.IPDWIP.AccrualDate != "2026-11-30" || e.IPDWIP.ReversalDate != "2026-12-01" {
				t.Errorf("%s: WIP = %+v", e.ID, e.IPDWIP)
			}
		}
	}
	// The demonstration shows all three outcomes of the 90% rule.
	if !rules[VATRuleApportioned] || !rules[VATRuleExempt90] || !rules[VATRuleVatable90] {
		t.Errorf("VAT rules shown = %v", rules)
	}
	g := ov.Consolidated
	if g.ID != EntityGroup || g.RevenueSatang != revenue || g.ReceivableSatang != receivable || !g.TieOut.Tied ||
		g.TieOut.HISNetSatang != his || g.TieOut.ERPGLSatang != his || g.IPDWIP.TotalSatang != wip || g.MixedVAT != nil {
		t.Fatalf("consolidated = %+v", g)
	}
	// The first hospital carries the seeded replay; longstay invoices post once each.
	if ov.Entities[0].TieOut.MessagesPosted != 3 || ov.Entities[0].TieOut.DuplicatesIgnored != 1 || ov.Entities[7].TieOut.MessagesPosted != 26 {
		t.Errorf("message counters = %+v / %+v", ov.Entities[0].TieOut, ov.Entities[7].TieOut)
	}
	if e := ov.Entities[8]; e.Status != EntityPreOpening || !e.Simulated {
		t.Errorf("new hospital = %+v", e.Entity)
	}
}

func TestHospitalDemoOverviewEnginesAndDeterminism(t *testing.T) {
	_, ov := tDemoOverview(t)
	if ov.DoctorFees == nil || len(ov.DoctorFees.Doctors) != 5 || len(ov.DoctorFees.Totals) != 3 {
		t.Fatalf("doctor fees = %+v", ov.DoctorFees)
	}
	ph := ov.Pharmacy
	if ph.Lots != 9 || len(ph.StockLevels) != 5 || len(ph.ExpiryAlerts) != 4 || !ph.ExpiryAlerts[0].Expired || ph.ExpiryAlerts[0].DaysLeft != -1 {
		t.Fatalf("pharmacy = %+v", ph)
	}
	// Insulin: 335 vials stocked, 6 issued: 65 boxes of 5 and 4 loose, at 995.00 a vial.
	if insulin := ph.StockLevels[3]; insulin.QtyBase != 329 || insulin.Packs != 65 || insulin.LooseBase != 4 || insulin.ValueSatang == nil || *insulin.ValueSatang != 327_355_00 {
		t.Errorf("insulin level = %+v", insulin)
	}
	wantRecall := RecallNotice{LotNo: "KET-2509", DrugCode: demoDrugCode(3), QuarantinedQtyBase: 20, IssuedQtyBase: 20,
		Issued: []RecallIssue{{"AN261221-0002", 12}, {"AN261221-0004", 8}}}
	if len(ph.Recalls) != 1 || !reflect.DeepEqual(ph.Recalls[0], wantRecall) {
		t.Errorf("recall = %+v", ph.Recalls)
	}
	if len(ph.ColdChainAlerts) != 1 {
		t.Fatalf("cold chain = %+v", ph.ColdChainAlerts)
	}
	if a := ph.ColdChainAlerts[0]; a.Location != "FRIDGE-PH-02" || a.Open || a.DurationSeconds != 3600 || a.MinMilliC != 8400 || a.MaxMilliC != 9100 || a.Readings != 3 {
		t.Errorf("fridge excursion = %+v", a)
	}
	ls := ov.Longstay
	if ls == nil || len(ls.Invoices) != 26 || ls.AvailableUnitDays != 40*31 || ls.OccupiedUnitDays != 24*31+27+20 || ls.OccupancyBps != 6379 {
		t.Fatalf("longstay = %+v", ls)
	}
	if e := ov.Entities[7]; e.ReceivableSatang != ls.TotalSatang || e.VatableRevenueSatang != ls.VatableSatang || e.OutputVATSatang != ls.VATSatang {
		t.Errorf("longstay GL %d/%d/%d differs from its billing run %d/%d/%d", e.ReceivableSatang, e.VatableRevenueSatang, e.OutputVATSatang, ls.TotalSatang, ls.VatableSatang, ls.VATSatang)
	}

	first, _ := json.Marshal(ov)
	_, again := tDemoOverview(t)
	second, _ := json.Marshal(again)
	if !bytes.Equal(first, second) {
		t.Error("two demo books differ")
	}
	// No amount may leave the server as a float.
	dec := json.NewDecoder(bytes.NewReader(first))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if n, ok := tok.(json.Number); ok && strings.ContainsAny(n.String(), ".eE") {
			t.Fatalf("non-integer number %s in the overview", n)
		}
	}
}

func TestHospitalDemoSampleMessageReplays(t *testing.T) {
	book, ov := tDemoOverview(t)
	batch, err := ParseDFTP03(ov.SampleHL7)
	if err != nil {
		t.Fatal(err)
	}
	before := book.Ledger.TieOut("DGH-NEW", "2026-12-21")
	posted, err := book.Ledger.Ingest(batch)
	// 12,500.00 room (10,000.00 insured) + 1,990.00 drug on SSO + 1,070.00 retail.
	if err != nil || posted.Status != StatusPosted || posted.PostedSatang != 15_560_00 || !posted.TieOut.Tied ||
		posted.TieOut.HISNetSatang != before.HISNetSatang+15_560_00 {
		t.Fatalf("sample = %+v, %v", posted, err)
	}
	replay, err := book.Ledger.Ingest(batch)
	if err != nil || replay.Status != StatusDuplicate || replay.TieOut.HISNetSatang != posted.TieOut.HISNetSatang || replay.TieOut.DuplicatesIgnored != before.DuplicatesIgnored+1 {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	raw, _ := json.Marshal(posted)
	if strings.Contains(string(raw), "PATIENT") || strings.Contains(string(raw), "HN-DEMO") {
		t.Errorf("the sample's PID reached the ledger: %s", raw)
	}
}

func TestHospitalEmptyBookOverview(t *testing.T) {
	book := NewBook()
	ov, err := book.Overview(tDemoAsOf)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ov)
	for _, want := range []string{`"demo":false`, `"entities":[]`, `"payer_mix":[]`, `"by_payer":[]`, `"expiry_alerts":[]`, `"cold_chain_alerts":[]`, `"tied":true`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("empty overview lacks %s: %s", want, raw)
		}
	}
	if ov.DoctorFees != nil || ov.Longstay != nil || ov.SampleHL7 != "" {
		t.Errorf("an empty book shows demo content: %s", raw)
	}
	// A live posting appears as an entity named after its hospital_id.
	if _, err := book.Ledger.Ingest(tFirstBatch()); err != nil {
		t.Fatal(err)
	}
	ov, err = book.Overview(tDemoAsOf)
	if err != nil || len(ov.Entities) != 1 || ov.Entities[0].ID != tHospital || ov.Entities[0].ReceivableSatang != 1_107_000 ||
		ov.Entities[0].MixedVAT.Rule != VATRuleExempt90 || ov.Consolidated.RevenueSatang != 1_100_000 {
		t.Fatalf("live overview = %+v, %v", ov, err)
	}
	// 23:30 UTC is already the next business day in Bangkok.
	if got := BusinessDate(time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)); got != "2026-12-21" {
		t.Errorf("business date = %s", got)
	}

	// Voiding every invoice on a seeded demo entity leaves Overview working with zero revenue.
	demoBook, demoOv := tDemoOverview(t)
	var voids []Charge
	for i, inv := range demoOv.Longstay.Invoices {
		voids = append(voids, Charge{
			TxnRef: fmt.Sprintf("VOID-LS-%d", i+1), Type: ChargeTypeVoid,
			ReversesTxnRef: inv.InvoiceRef + "/V", EncounterRef: inv.ContractRef,
		})
		if inv.ExemptSatang > 0 {
			voids = append(voids, Charge{
				TxnRef: fmt.Sprintf("VOID-LSE-%d", i+1), Type: ChargeTypeVoid,
				ReversesTxnRef: inv.InvoiceRef + "/E", EncounterRef: inv.ContractRef,
			})
		}
	}
	if _, err := demoBook.Ledger.Ingest(Batch{
		HospitalID: "LONGSTAY", SendingApp: "LONGSTAY-BILLING", MsgControlID: "VOID-ALL",
		BusinessDate: demoOv.AsOf, Charges: voids,
	}); err != nil {
		t.Fatalf("voiding all longstay invoices: %v", err)
	}
	afterVoid, err := demoBook.Overview(tDemoAsOf)
	if err != nil {
		t.Fatalf("overview after voiding all longstay revenue: %v", err)
	}
	if ls := afterVoid.Entities[7]; ls.ID != "LONGSTAY" || ls.RevenueSatang != 0 || ls.OutputVATSatang != 0 || !ls.TieOut.Tied {
		t.Fatalf("longstay after full void = %+v", ls)
	}
}
