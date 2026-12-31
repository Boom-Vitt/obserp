package erpmodules

import (
	"errors"
	"testing"
	"time"
)

func TestProcureBudgetAndIndependentApproval(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	b, err := NewDemoBook(now)
	if err != nil {
		t.Fatal(err)
	}
	const maker = "11111111-1111-4111-8111-111111111111"
	const approver = "22222222-2222-4222-8222-222222222222"
	req := RequisitionInput{ID: "PR-101", Site: "DGH9", Department: "ICU", SKU: "SUP-GAUZE-4", Qty: 10, UnitPrice: 500}
	b.proc.budgets[budgetKey{"DGH9", "ICU", 2026}] = budgetBalance{Limit: 5000}
	req.Qty++
	if _, err := OpRequisition.Run(b, Signed[RequisitionInput]{UserID: maker, Input: req}, now); !errors.Is(err, ErrBudget) {
		t.Fatalf("over budget: %v", err)
	}
	req.Qty--
	if _, err := OpRequisition.Run(b, Signed[RequisitionInput]{UserID: maker, Input: req}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := OpApproveRequisition.Run(b, Signed[RequisitionRef]{UserID: maker, Input: RequisitionRef{req.ID}}, now); !errors.Is(err, ErrSeparation) {
		t.Fatal(err)
	}
	if _, err := OpApproveRequisition.Run(b, Signed[RequisitionRef]{UserID: approver, Input: RequisitionRef{req.ID}}, now); err != nil {
		t.Fatal(err)
	}
	rfq := AwardInput{ID: req.ID, Quotes: []Quote{{Vendor: "A", UnitPriceSatang: 500, LeadTimeDays: 1}}}
	if _, err := OpAward.Run(b, Signed[AwardInput]{UserID: maker, Input: rfq}, now); err == nil {
		t.Fatal("single bid allowed")
	}
	rfq.Quotes = append(rfq.Quotes, Quote{Vendor: "B", UnitPriceSatang: 510, LeadTimeDays: 1})
	po, err := OpAward.Run(b, Signed[AwardInput]{UserID: maker, Input: rfq}, now)
	if err != nil {
		t.Fatal(err)
	}
	receipt := GoodsReceipt{No: "GRN-101", PONo: po.No, Date: "2026-12-03", Lines: []ReceiptLine{{SKU: req.SKU, LotNo: "LOT-101", Expiry: "2027-12-31", Qty: 10, Warehouse: "WH-MAIN"}}}
	if _, err := OpReceiveBy.Run(b, Signed[GoodsReceipt]{UserID: approver, Input: receipt}, now); err != nil {
		t.Fatal(err)
	}
	bill := ThreeWayMatchRequest{PONo: po.No, BillNo: "B-101", Lines: []BillLine{{SKU: req.SKU, Qty: 10, UnitPriceSatang: 500}}}
	if _, err := OpBillBy.Run(b, Signed[ThreeWayMatchRequest]{UserID: maker, Input: bill}, now); err != nil {
		t.Fatal(err)
	}
	if v := b.proc.budgets[budgetKey{"DGH9", "ICU", 2026}]; v.Spent != 5000 || v.Committed != 0 {
		t.Fatal(v)
	}
	if _, err := OpReleasePayment.Run(b, Signed[PaymentRequest]{UserID: approver, Input: PaymentRequest{PONo: po.No, BillNo: bill.BillNo}}, now); err != nil {
		t.Fatal(err)
	}
}
