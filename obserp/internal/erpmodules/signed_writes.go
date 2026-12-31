package erpmodules

import (
	"errors"
	"slices"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

// Signed is persisted in the event log. HTTP handlers decode Input alone and
// supply UserID from the authenticated session.
type Signed[T any] struct {
	UserID                   string        `json:"user_id"`
	Input                    T             `json:"input"`
	SpecialistReviewRequired bool          `json:"specialist_review_required,omitempty"`
	CatalogItem              *Item         `json:"catalog_item,omitempty"`
	Locations                []Warehouse   `json:"locations,omitempty"`
	Actor                    erpwire.Actor `json:"-"`
}

type PaymentRequest struct {
	PONo        string               `json:"po_no"`
	BillNo      string               `json:"bill_no"`
	Withholding *SupplierWithholding `json:"withholding,omitempty"`
}

var ErrSeparation = errors.New("independent verified maker and checker required")
var ErrPaymentReleased = refusal(ErrConflict, "payment_released", "the vendor bill already has a payment")
var ErrBillNotMatched = refusal(ErrRejected, "bill_not_matched", "payment requires a matched vendor bill")
var ErrUnknownBill = refusal(ErrNotFound, "unknown_bill", "the vendor bill does not exist")

// On replay the immutable event contains both the actor and its input. The
// checker must still differ from the maker recorded by the preceding event.
func (req Signed[T]) independent(action, maker string, specialist bool, now time.Time) bool {
	if req.Actor.UserID() != "" {
		return req.Actor.UserID() == req.UserID && req.Actor.CheckSoD(action, erpwire.SoDRecord{CreatedBy: maker, SpecialistReviewRequired: specialist}, now) == nil
	}
	m, e1 := uuid.Parse(maker)
	c, e2 := uuid.Parse(req.UserID)
	return e1 == nil && e2 == nil && m != uuid.Nil && c != uuid.Nil && m != c
}

var (
	OpOrderBy        = newOp("create_purchase_by", (*Book).orderBy, func(p PurchaseOrder) string { return p.No })
	OpReceiveBy      = newOp("receive_purchase_by", (*Book).receiveBy, func(g GoodsReceipt) string { return g.No })
	OpBillBy         = newOp("match_vendor_bill_by", (*Book).billBy, func(v VendorBill) string { return v.BillNo })
	OpReleasePayment = newOp("release_payment", (*Book).releasePayment, func(v VendorBill) string { return v.PaymentEntry })
	OpPreparePayroll = newOp("prepare_payroll", (*Book).preparePayroll, func(p PayrollRun) string { return p.Period })
	OpApprovePayroll = newOp("approve_payroll", (*Book).approvePayroll, func(p PayrollRun) string { return p.Period })
)

func (b *Book) orderBy(req Signed[PurchaseOrder], now time.Time) (PurchaseOrder, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.UserID == "" {
		return PurchaseOrder{}, ErrSeparation
	}
	po, err := b.createPurchaseOrder(req.Input)
	if err == nil {
		b.poMakers[po.No] = req.UserID
	}
	return po, err
}

func (b *Book) receiveBy(req Signed[GoodsReceipt], now time.Time) (GoodsReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.sc.order(req.Input.PONo); !ok {
		return GoodsReceipt{}, ErrUnknownPO
	}
	if err := b.scopeOrder(req.Input.PONo, "inventory", "create", req.Actor, now); err != nil {
		return GoodsReceipt{}, err
	}
	if _, linked := b.proc.orders[req.Input.PONo]; linked {
		for _, line := range req.Input.Lines {
			if line.Expiry == "" {
				return GoodsReceipt{}, ErrBadDate
			}
		}
	}
	if !req.independent(erpwire.ReceiveGRN, b.poMakers[req.Input.PONo], false, now) {
		return GoodsReceipt{}, ErrSeparation
	}
	before := len(b.sc.warehouses)
	for _, w := range req.Locations {
		if !b.sc.hasWarehouse(w.Code) {
			b.sc.warehouses = append(b.sc.warehouses, w)
		}
	}
	g, err := b.receivePurchaseOrder(req.Input)
	if err != nil {
		b.sc.warehouses = b.sc.warehouses[:before]
	}
	return g, err
}

func (b *Book) billBy(req Signed[ThreeWayMatchRequest], now time.Time) (VendorBill, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.UserID == "" {
		return VendorBill{}, ErrSeparation
	}
	if err := b.scopeOrder(req.Input.PONo, "finance", "edit", req.Actor, now); err != nil {
		return VendorBill{}, err
	}
	v, err := b.sc.matchBill(req.Input, BusinessDate(now))
	if err != nil {
		return VendorBill{}, err
	}
	if r, linked := b.proc.requests[b.proc.orders[v.PONo]]; linked && v.Status == BillMatched {
		var reserved int64
		for _, m := range v.Lines {
			reserved += m.BilledQty * m.POUnitPriceSatang
		}
		prior := b.proc.budgets[r.budget()]
		if err := b.proc.budgetChange(budgetChange{key: r.budget(), commit: -reserved, spend: v.TotalSatang}); err != nil {
			b.sc.bills = b.sc.bills[:len(b.sc.bills)-1]
			return VendorBill{}, err
		}
		e, err := b.acc.post(BusinessDate(now), "Vendor bill "+v.BillNo, []JournalLine{{Account: "1140", DebitSatang: v.TotalSatang}, {Account: "2110", CreditSatang: v.TotalSatang}}, "", now)
		if err != nil {
			if !b.proc.external {
				b.proc.budgets[r.budget()] = prior
			}
			b.proc.pending = nil
			b.sc.bills = b.sc.bills[:len(b.sc.bills)-1]
			return VendorBill{}, err
		}
		v.BillEntry = e.ID
	}
	v.EnteredBy = req.UserID
	b.sc.bills[len(b.sc.bills)-1] = v
	return v, nil
}

func (b *Book) releasePayment(req Signed[PaymentRequest], now time.Time) (VendorBill, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.sc.bills {
		v := &b.sc.bills[i]
		if v.PONo != req.Input.PONo || v.BillNo != req.Input.BillNo {
			continue
		}
		if !req.independent(erpwire.ReleasePayment, v.EnteredBy, false, now) {
			return VendorBill{}, ErrSeparation
		}
		if v.PaymentEntry != "" {
			return VendorBill{}, ErrPaymentReleased
		}
		if v.Status != BillMatched {
			return VendorBill{}, ErrBillNotMatched
		}
		if req.Actor.UserID() != "" {
			var err error
			if r, linked := b.proc.requests[b.proc.orders[v.PONo]]; linked {
				err = req.Actor.AuthorizeApproval("finance", r.Site, r.Department, v.TotalSatang, now)
			} else {
				err = req.Actor.WithinApprovalLimit("finance", v.TotalSatang, now)
			}
			if err != nil {
				return VendorBill{}, err
			}
		}
		lines := []JournalLine{{Account: "2110", DebitSatang: v.TotalSatang}, {Account: "1120", CreditSatang: v.TotalSatang}}
		var withheld int64
		if w := req.Input.Withholding; w != nil {
			if !slices.Contains([]string{"PND.3", "PND.53"}, w.Form) || !slices.Contains([]string{"service_40_8", "professional_40_6", "contract_40_7", "rent_40_5", "royalty_40_3", "other"}, w.Income) || !slices.Contains([]int64{100, 200, 300, 500}, w.Rate) || w.Base <= 0 || w.Base > v.TotalSatang {
				return VendorBill{}, ErrBadAmount
			}
			var err error
			withheld, err = mulDiv(w.Base, w.Rate, 10000)
			if err != nil || withheld == 0 {
				return VendorBill{}, ErrBadAmount
			}
			lines[1].CreditSatang -= withheld
			lines = append(lines, JournalLine{Account: "2140", CreditSatang: withheld})
		}
		e, err := b.acc.post(BusinessDate(now), "Vendor payment "+v.BillNo, lines, "", now)
		if err != nil {
			return VendorBill{}, err
		}
		if w := req.Input.Withholding; w != nil {
			copy := *w
			v.Withholding = &copy
			v.Withheld = withheld
		}
		v.PaidOn = BusinessDate(now)
		v.PaymentEntry = e.ID
		return *v, nil
	}
	return VendorBill{}, ErrUnknownBill
}

func (b *Book) preparePayroll(req Signed[PayrollRequest], now time.Time) (PayrollRun, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.UserID == "" {
		return PayrollRun{}, ErrSeparation
	}
	if slices.ContainsFunc(b.hr.savedPayroll, func(p PayrollRun) bool { return p.Period == req.Input.Period }) {
		return PayrollRun{}, ErrDuplicatePayroll
	}
	// Only the preparer may revise a pending draft.
	if draft, ok := b.payrollDrafts[req.Input.Period]; ok && draft.UserID != req.UserID {
		return PayrollRun{}, ErrSeparation
	}
	run, err := CalculatePayroll(req.Input)
	if err != nil {
		return PayrollRun{}, err
	}
	req.Input.Lines = slices.Clone(req.Input.Lines)
	req.Actor = erpwire.Actor{}
	b.payrollDrafts[req.Input.Period] = req
	return run, nil
}

func (b *Book) approvePayroll(req Signed[PayrollRequest], now time.Time) (PayrollRun, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	draft := b.payrollDrafts[req.Input.Period]
	if !req.independent(erpwire.ApprovePayroll, draft.UserID, draft.SpecialistReviewRequired, now) || !slices.Equal(draft.Input.Lines, req.Input.Lines) {
		return PayrollRun{}, ErrSeparation
	}
	run, err := b.savePayroll(draft.Input)
	if err == nil {
		delete(b.payrollDrafts, req.Input.Period)
	}
	return run, err
}
