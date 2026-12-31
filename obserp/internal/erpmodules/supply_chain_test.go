package erpmodules

import (
	"slices"
	"testing"
	"time"
)

func onHand(b *Book, lotNo, warehouse string) int64 {
	if i := b.sc.quantIndex(lotNo, warehouse); i >= 0 {
		return b.sc.quants[i].Qty
	}
	return 0
}

func TestFEFOPicksTheEarliestUsableLotAndBlocksExpiredStock(t *testing.T) {
	b := demoBook(t)
	alloc := func(req AllocationRequest) (Allocation, error) { return b.AllocateFEFO(req, testNow) }

	// Pharmacy holds CEF-25A (expired 5 days ago), CEF-26B (25 days left), CEF-26C.
	got := must[Allocation](t)(alloc(AllocationRequest{SKU: "MED-CEFT-1G", Qty: 350, Warehouse: "WH-PHARM", Department: "ICU", EncounterRef: "AN-69-0901"}))
	want := []Pick{{"CEF-26B", "2027-01-15", 300}, {"CEF-26C", "2028-06-13", 50}}
	if !slices.Equal(got.Picks, want) || got.BlockedExpiredQty != 20 || got.RemainingQty != 750 || got.Date != testToday {
		t.Fatalf("allocation = %+v", got)
	}
	if onHand(b, "CEF-25A", "WH-PHARM") != 20 || onHand(b, "CEF-26B", "WH-PHARM") != 0 || onHand(b, "CEF-26C", "WH-PHARM") != 750 {
		t.Fatal("stock after the issue is wrong")
	}

	// Naming an expired or recalled lot is a hard block, and nothing moves.
	moves := len(b.sc.moves)
	_, err := alloc(AllocationRequest{SKU: "MED-CEFT-1G", Qty: 1, Warehouse: "WH-PHARM", Department: "ER", LotNo: "CEF-25A"})
	wantErr(t, err, ErrLotExpired)
	_, err = alloc(AllocationRequest{SKU: "MED-INSU-PEN", Qty: 1, Warehouse: "WH-PHARM", Department: "ER", LotNo: "INS-2607"})
	wantErr(t, err, ErrLotRecalled)
	// FEFO skips the recalled insulin; asking for more than the good lot holds fails whole.
	_, err = alloc(AllocationRequest{SKU: "MED-INSU-PEN", Qty: 151, Warehouse: "WH-PHARM", Department: "IPD-MED"})
	wantErr(t, err, ErrInsufficientStock)
	if len(b.sc.moves) != moves || onHand(b, "INS-2609", "WH-PHARM") != 150 {
		t.Fatal("a refused issue moved stock")
	}
	insulin := must[Allocation](t)(alloc(AllocationRequest{SKU: "MED-INSU-PEN", Qty: 150, Warehouse: "WH-PHARM", Department: "IPD-MED"}))
	if len(insulin.Picks) != 1 || insulin.Picks[0].LotNo != "INS-2609" || insulin.BlockedRecalledQty != 36 {
		t.Fatalf("insulin = %+v", insulin)
	}
	// A named lot with too little in that warehouse is refused the same way.
	_, err = alloc(AllocationRequest{SKU: "MED-CEFT-1G", Qty: 751, Warehouse: "WH-PHARM", Department: "ICU", LotNo: "CEF-26C"})
	wantErr(t, err, ErrInsufficientStock)

	// Serial-numbered pumps leave one serial at a time, oldest first.
	pump := must[Allocation](t)(alloc(AllocationRequest{SKU: "EQ-INF-PUMP", Qty: 1, Warehouse: "WH-MAIN", Department: "WARD-5A"}))
	if pump.Picks[0].LotNo != "PUMP-SN-24002" || pump.Picks[0].Expiry != "" {
		t.Fatalf("pump = %+v", pump)
	}
	_, err = alloc(AllocationRequest{SKU: "EQ-INF-PUMP", Qty: 1, Warehouse: "WH-MAIN", Department: "WARD-5A"})
	wantErr(t, err, ErrInsufficientStock)

	for _, c := range []struct {
		req  AllocationRequest
		want error
	}{
		{AllocationRequest{SKU: "NOPE", Qty: 1, Warehouse: "WH-MAIN", Department: "ER"}, ErrUnknownItem},
		{AllocationRequest{SKU: "MED-PARA-500", Qty: 1, Warehouse: "WH-NOPE", Department: "ER"}, ErrUnknownWarehouse},
		{AllocationRequest{SKU: "MED-PARA-500", Qty: 1, Warehouse: "WH-MAIN", Department: "ER", LotNo: "CEF-26C"}, ErrUnknownLot},
		{AllocationRequest{SKU: "MED-PARA-500", Qty: 0, Warehouse: "WH-MAIN", Department: "ER"}, ErrBadQuantity},
		{AllocationRequest{SKU: "MED-PARA-500", Qty: MaxSatang + 1, Warehouse: "WH-MAIN", Department: "ER"}, ErrBadQuantity},
		{AllocationRequest{SKU: "MED-PARA-500", Qty: 1, Warehouse: "WH-MAIN", Department: "Ward 5A"}, ErrBadReference},
		{AllocationRequest{SKU: "MED-PARA-500", Qty: 1, Warehouse: "WH-MAIN", Department: "ER", EncounterRef: "Somchai Jaidee"}, ErrBadReference},
	} {
		_, err := alloc(c.req)
		wantErr(t, err, c.want)
	}
}

func TestExpiryDayIsTheLastUsableDay(t *testing.T) {
	b := NewBook()
	s := &b.sc
	s.warehouses = []Warehouse{{"WH-A", "A"}}
	s.items = []Item{{SKU: "VAC-1", Name: "Vaccine", UoM: "VIAL"}}
	if err := s.addOrder(PurchaseOrder{No: "PO-1", Supplier: "Vendor", Date: "2026-11-01", Lines: []POLine{{"VAC-1", 10, 100}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.receive(GoodsReceipt{No: "GRN-1", PONo: "PO-1", Date: "2026-11-02", Lines: []ReceiptLine{{"VAC-1", "LOT-1", testToday, "WH-A", 10}}}); err != nil {
		t.Fatal(err)
	}
	req := AllocationRequest{SKU: "VAC-1", Qty: 1, Warehouse: "WH-A", Department: "OPD", LotNo: "LOT-1"}
	must[Allocation](t)(b.AllocateFEFO(req, testNow))
	_, err := b.AllocateFEFO(req, testNow.Add(24*time.Hour))
	wantErr(t, err, ErrLotExpired)
	req.LotNo = ""
	_, err = b.AllocateFEFO(req, testNow.Add(24*time.Hour))
	wantErr(t, err, ErrInsufficientStock)
}

func TestManufacturingReservationsHoldStockAgainstIssuesAndTransfers(t *testing.T) {
	b := demoBook(t)
	// The two CSSD pack orders hold every suture in WH-CSSD.
	_, err := b.AllocateFEFO(AllocationRequest{SKU: "SUP-SUTURE-30", Qty: 1, Warehouse: "WH-CSSD", Department: "OR"}, testNow)
	wantErr(t, err, ErrInsufficientStock)
	// Gauze: 5,000 on hand, 2,300 reserved, so 2,700 may leave and no more.
	_, err = b.sc.transfer(TransferRequest{LotNo: "GAU-2610", From: "WH-CSSD", To: "WH-OR", Qty: 2_701}, testToday)
	wantErr(t, err, ErrInsufficientStock)
	must[StockMove](t)(b.sc.transfer(TransferRequest{LotNo: "GAU-2610", From: "WH-CSSD", To: "WH-OR", Qty: 2_700}, testToday))
	if onHand(b, "GAU-2610", "WH-CSSD") != 2_300 || onHand(b, "GAU-2610", "WH-OR") != 2_700 {
		t.Fatal("transfer did not move the stock")
	}
	mo := must[ManufacturingOrder](t)(b.confirmMO("KIT-LAP", 1, "WH-CSSD", testToday))
	if mo.Status != "waiting_components" || mo.Components[0] != (Reservation{"SUP-GAUZE-4", 20, 0}) || mo.Components[3] != (Reservation{"SUP-SUTURE-30", 3, 0}) {
		t.Fatalf("order with no free stock = %+v", mo)
	}
	_, err = b.confirmMO("KIT-NOPE", 1, "WH-CSSD", testToday)
	wantErr(t, err, ErrUnknownBOM)
	_, err = b.confirmMO("KIT-LAP", 0, "WH-CSSD", testToday)
	wantErr(t, err, ErrBadQuantity)
	_, err = b.confirmMO("KIT-LAP", 1, "WH-NOPE", testToday)
	wantErr(t, err, ErrUnknownWarehouse)
	ov := overviewOf(t, b, testNow).Operations.ManufacturingOrders
	if ov[0].Status != "ready" || ov[1].Status != "waiting_components" || ov[1].Components[3].ReservedQty != 180 {
		t.Fatalf("seeded orders = %+v", ov)
	}
}

func TestTransfersAndReceiptsKeepLotsConsistent(t *testing.T) {
	b := demoBook(t)
	s := &b.sc
	for _, c := range []struct {
		req  TransferRequest
		want error
	}{
		{TransferRequest{"GAU-2611", "WH-OR", "WH-OR", 1}, ErrSameWarehouse},
		{TransferRequest{"INS-2607", "WH-MAIN", "WH-PHARM", 1}, ErrLotRecalled},
		{TransferRequest{"GAU-2611", "WH-OR", "WH-MAIN", 1_001}, ErrInsufficientStock},
		{TransferRequest{"PUMP-SN-24002", "WH-MAIN", "WH-OR", 2}, ErrSerialQuantity},
		{TransferRequest{"NOPE", "WH-OR", "WH-MAIN", 1}, ErrUnknownLot},
		{TransferRequest{"GAU-2611", "WH-OR", "WH-NOPE", 1}, ErrUnknownWarehouse},
		{TransferRequest{"GAU-2611", "WH-OR", "WH-MAIN", 0}, ErrBadQuantity},
	} {
		_, err := s.transfer(c.req, testToday)
		wantErr(t, err, c.want)
	}
	// Expired stock may still go to quarantine for destruction.
	must[StockMove](t)(s.transfer(TransferRequest{"CEF-25A", "WH-PHARM", "WH-MAIN", 20}, testToday))
	if onHand(b, "CEF-25A", "WH-MAIN") != 220 {
		t.Fatal("expired stock did not move")
	}

	for _, c := range []struct {
		g    GoodsReceipt
		want error
	}{
		{GoodsReceipt{"GRN-X1", "PO-2026-0140", testToday, []ReceiptLine{{"MED-CEFT-1G", "CEF-X1", "2028-01-01", "WH-MAIN", 1}}}, ErrOverReceipt},
		{GoodsReceipt{"GRN-X2", "PO-2026-0122", testToday, []ReceiptLine{{"MED-PARA-500", "PAR-X2", "2028-01-01", "WH-MAIN", 1}}}, ErrOverReceipt},
		{GoodsReceipt{"GRN-X3", "PO-NOPE", testToday, []ReceiptLine{{"MED-CEFT-1G", "CEF-X3", "", "WH-MAIN", 1}}}, ErrUnknownPO},
		{GoodsReceipt{"GRN-X4", "PO-2026-0131", testToday, []ReceiptLine{{"EQ-INF-PUMP", "CEF-25A", "", "WH-MAIN", 1}}}, ErrDuplicateLot},
	} {
		wantErr(t, s.receive(c.g), c.want)
	}
	if err := s.addOrder(PurchaseOrder{No: "PO-T1", Supplier: "Vendor", Date: testToday, Lines: []POLine{{"EQ-INF-PUMP", 2, 1_00}}}); err != nil {
		t.Fatal(err)
	}
	wantErr(t, s.receive(GoodsReceipt{"GRN-X5", "PO-T1", testToday, []ReceiptLine{{"EQ-INF-PUMP", "SN-X", "", "WH-MAIN", 2}}}), ErrSerialQuantity)
	wantErr(t, s.receive(GoodsReceipt{"GRN-X6", "PO-T1", testToday, []ReceiptLine{{"EQ-INF-PUMP", "SN-X", "", "WH-MAIN", 1}, {"EQ-INF-PUMP", "SN-X", "", "WH-MAIN", 1}}}), ErrDuplicateLot)
	wantErr(t, s.addOrder(PurchaseOrder{No: "PO-T2", Supplier: "Vendor", Date: testToday, Lines: []POLine{{"EQ-INF-PUMP", 1, 1}, {"EQ-INF-PUMP", 1, 1}}}), ErrOrderLines)
}

func TestRecallTraceFollowsTheLotBothWays(t *testing.T) {
	b := demoBook(t)
	tr := must[RecallTrace](t)(b.TraceLot("INS-2607", testNow))
	if !tr.Lot.Recalled || tr.Lot.Supplier != "Chao Phraya Pharma Co., Ltd. (demo)" || tr.Lot.PONo != "PO-2026-0114" || tr.Lot.GRNNo != "GRN-2026-0388" ||
		tr.PODate != "2026-07-24" || tr.ReceivedQty != 150 || tr.ItemName != "Insulin glargine 100 U/mL pen" || tr.Expired {
		t.Fatalf("upstream = %+v", tr)
	}
	if !slices.Equal(tr.OnHand, []StockQuant{{"INS-2607", "MED-INSU-PEN", "WH-MAIN", 50}, {"INS-2607", "MED-INSU-PEN", "WH-PHARM", 36}}) || tr.OnHandQty != 86 {
		t.Fatalf("on hand = %+v", tr.OnHand)
	}
	if !slices.Equal(tr.Issued, []RecallIssue{{"ER", "ER-69-1188", 24}, {"IPD-MED", "AN-69-0533", 40}}) || tr.IssuedQty != 64 {
		t.Fatalf("issued = %+v", tr.Issued)
	}
	kinds := []string{}
	for _, m := range tr.Movements {
		kinds = append(kinds, m.Kind)
	}
	if !slices.Equal(kinds, []string{MoveReceipt, MoveTransfer, MoveIssue, MoveIssue}) || tr.ReceivedQty-tr.IssuedQty != tr.OnHandQty {
		t.Fatalf("movements = %v", tr.Movements)
	}
	if expired := must[RecallTrace](t)(b.TraceLot("CEF-25A", testNow)); !expired.Expired || expired.IssuedQty != 380 {
		t.Fatalf("CEF-25A trace = %+v", expired)
	}
	_, err := b.TraceLot("NOPE-1", testNow)
	wantErr(t, err, ErrUnknownLot)
	_, err = b.TraceLot("../etc", testNow)
	wantErr(t, err, ErrBadReference)
}

func TestThreeWayMatchHoldsMismatchedBills(t *testing.T) {
	b := demoBook(t)
	match := func(po, bill string, lines ...BillLine) (VendorBill, error) {
		return b.MatchVendorBill(ThreeWayMatchRequest{PONo: po, BillNo: bill, Lines: lines}, testNow)
	}
	issues := func(v VendorBill) [][]string {
		var out [][]string
		for _, l := range v.Lines {
			out = append(out, l.Issues)
		}
		return out
	}

	ok := must[VendorBill](t)(match("PO-2026-0122", "SMS-INV-90001", BillLine{"SUP-GAUZE-4", 6_000, 12_50}, BillLine{"SUP-GLOVE-7", 1_000, 9_75}))
	if ok.Status != BillMatched || ok.TotalSatang != 75_000_00+9_750_00 || ok.Supplier != "Siam Medical Supply Co., Ltd. (demo)" || ok.Date != testToday {
		t.Fatalf("matched bill = %+v", ok)
	}
	_, err := match("PO-2026-0122", "SMS-INV-90001", BillLine{"SUP-DRAPE", 1, 85_00})
	wantErr(t, err, ErrDuplicateBill)

	// Quantity: more drapes than received, and gauze that was already billed.
	held := must[VendorBill](t)(match("PO-2026-0122", "SMS-INV-90002", BillLine{"SUP-DRAPE", 401, 85_00}, BillLine{"SUP-GAUZE-4", 1, 12_50}))
	if held.Status != BillHeld || !slices.Equal(issues(held)[0], []string{"qty_exceeds_received"}) ||
		held.Lines[1].PreviouslyBilledQty != 6_000 || !slices.Equal(issues(held)[1], []string{"qty_exceeds_received"}) {
		t.Fatalf("quantity hold = %+v", held)
	}
	// Gloves: 1,000 of 2,000 billed, so 1,000 more match and the 1,001st holds.
	if v := must[VendorBill](t)(match("PO-2026-0122", "SMS-INV-90003", BillLine{"SUP-GLOVE-7", 1_001, 9_75})); v.Status != BillHeld {
		t.Fatalf("over-billed gloves = %+v", v)
	}
	if v := must[VendorBill](t)(match("PO-2026-0122", "SMS-INV-90004", BillLine{"SUP-GLOVE-7", 1_000, 9_75})); v.Status != BillMatched {
		t.Fatalf("remaining gloves = %+v", v)
	}

	// Price: 44.00 THB on the order, so 44.44 is exactly 1% over and 44.45 holds.
	over := must[VendorBill](t)(match("PO-2026-0140", "CPP-INV-6001", BillLine{"MED-CEFT-1G", 800, 44_45}))
	if over.Status != BillHeld || !slices.Equal(issues(over)[0], []string{"price_over_tolerance"}) {
		t.Fatalf("price hold = %+v", over)
	}
	// A held bill consumed nothing, so the corrected bill still matches every unit.
	if v := must[VendorBill](t)(match("PO-2026-0140", "CPP-INV-6002", BillLine{"MED-CEFT-1G", 800, 44_44})); v.Status != BillMatched || v.TotalSatang != 35_552_00 {
		t.Fatalf("price at tolerance = %+v", v)
	}
	// A cheaper price is fine; a SKU that is not on the order is not.
	notOnPO := must[VendorBill](t)(match("PO-2026-0131", "BBM-INV-1", BillLine{"EQ-INF-PUMP", 3, 37_000_00}, BillLine{"SUP-GAUZE-4", 1, 1}))
	if notOnPO.Status != BillHeld || len(notOnPO.Lines[0].Issues) != 0 || !slices.Equal(notOnPO.Lines[1].Issues, []string{"not_on_po"}) {
		t.Fatalf("not on PO = %+v", notOnPO)
	}

	for _, c := range []struct {
		po, bill string
		lines    []BillLine
		want     error
	}{
		{"PO-NOPE", "X-1", []BillLine{{"SUP-GAUZE-4", 1, 1}}, ErrUnknownPO},
		{"PO-2026-0122", "X-2", nil, ErrOrderLines},
		{"PO-2026-0122", "X-3", []BillLine{{"SUP-GAUZE-4", 1, 1}, {"SUP-GAUZE-4", 1, 1}}, ErrOrderLines},
		{"PO-2026-0122", "X-4", []BillLine{{"SUP-GAUZE-4", 0, 1}}, ErrOrderLines},
		{"PO-2026-0122", "X-5", []BillLine{{"NOPE", 1, 1}}, ErrUnknownItem},
		{"PO-2026-0122", "X-6", []BillLine{{"SUP-GAUZE-4", MaxSatang, MaxSatang}}, ErrBadAmount},
		{"PO-2026-0122", "bill no 7", []BillLine{{"SUP-GAUZE-4", 1, 1}}, ErrBadReference},
	} {
		_, err := match(c.po, c.bill, c.lines...)
		wantErr(t, err, c.want)
	}
	if ov := overviewOf(t, b, testNow).SupplyChain; ov.HeldBills != 5 || len(ov.VendorBills) != 9 || ov.VendorBills[0].BillNo != "BBM-INV-1" {
		t.Fatalf("held %d of %d bills, newest %s", ov.HeldBills, len(ov.VendorBills), ov.VendorBills[0].BillNo)
	}
}

func TestRFQComparisonAndBlanketAgreements(t *testing.T) {
	b := demoBook(t)
	gloves := b.sc.rfqs[0]
	if gloves.Quotes[0].Vendor != "Bangkok Surgical Co., Ltd. (demo)" || gloves.Quotes[0].TotalSatang != 182_000_00 || gloves.Quotes[0].Rank != 1 ||
		gloves.LowestPriceVendor != gloves.Quotes[0].Vendor || gloves.FastestVendor != "Eastern Healthcare Co., Ltd. (demo)" || gloves.SavingSatang != 11_000_00 {
		t.Fatalf("glove RFQ = %+v", gloves)
	}
	tie := must[RFQComparison](t)(b.sc.compareRFQ(RFQ{No: "RFQ-T", SKU: "SUP-DRAPE", Qty: 10, Quotes: []Quote{{"Slow", 80_00, 20}, {"Quick", 80_00, 3}}}))
	if tie.Quotes[0].Vendor != "Quick" || tie.SavingSatang != 0 {
		t.Fatalf("tie = %+v", tie)
	}
	for _, bad := range []RFQ{
		{No: "RFQ-T", SKU: "SUP-DRAPE", Qty: 10, Quotes: []Quote{{"Only", 1, 1}}},
		{No: "RFQ-T", SKU: "SUP-DRAPE", Qty: 10, Quotes: []Quote{{"A", 1, 1}, {"B", 1, 0}}},
		{No: "RFQ-T", SKU: "SUP-DRAPE", Qty: 10, Quotes: []Quote{{"A", 1, 1}, {"B", 0, 1}}},
	} {
		_, err := b.sc.compareRFQ(bad)
		wantErr(t, err, ErrBadQuotes)
	}

	a := BlanketAgreement{No: "BA-T", Vendor: "V", SKU: "SUP-GAUZE-4", UnitPriceSatang: 12_00, CommittedQty: 1_000, ReleasedQty: 250, ValidFrom: "2026-01-01", ValidTo: "2026-12-31"}
	for today, want := range map[string]string{"2025-12-31": "not_started", "2026-06-01": "active", "2026-12-01": "expiring", "2027-01-01": "expired"} {
		if st := blanketStatus(a, today); st.Status != want || st.UtilizationBps != 2_500 || st.RemainingSatang != 750*12_00 {
			t.Errorf("on %s: %+v, want %s", today, st, want)
		}
	}
	a.ReleasedQty = a.CommittedQty
	if st := blanketStatus(a, "2026-06-01"); st.Status != "exhausted" || st.RemainingQty != 0 {
		t.Errorf("exhausted = %+v", st)
	}
	bad := a
	bad.ReleasedQty = a.CommittedQty + 1
	wantErr(t, b.sc.addBlanket(bad), ErrBadQuantity)
	bad = a
	bad.ValidTo = "2025-01-01"
	wantErr(t, b.sc.addBlanket(bad), ErrBadDate)
}
