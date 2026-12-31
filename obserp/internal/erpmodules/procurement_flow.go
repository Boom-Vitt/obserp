package erpmodules

import (
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

var ErrBudget = refusal(ErrRejected, "budget_exceeded", "the cost centre has insufficient available budget")
var ErrStage = refusal(ErrConflict, "workflow_state", "this operation is unavailable in the current state")
var ErrUnknownRequest = refusal(ErrNotFound, "request_not_found", "the request does not exist")

type RequisitionInput struct {
	ID         string `json:"id"`
	Site       string `json:"site_code"`
	Department string `json:"department_code"`
	SKU        string `json:"sku"`
	Qty        int64  `json:"qty"`
	UnitPrice  int64  `json:"unit_price_satang"`
}
type Requisition struct {
	RequisitionInput
	Year       int    `json:"fiscal_year"`
	Total      int64  `json:"total_satang"`
	Status     string `json:"status"`
	Maker      string `json:"requested_by"`
	Checker    string `json:"approved_by,omitempty"`
	PONo       string `json:"po_no,omitempty"`
	CanApprove bool   `json:"can_approve"`
}
type RequisitionRef struct {
	ID string `json:"id"`
}
type AwardInput struct {
	ID     string  `json:"id"`
	Quotes []Quote `json:"quotes"`
}
type budgetKey struct {
	Site, Department string
	Year             int
}
type budgetBalance struct{ Limit, Committed, Spent int64 }
type budgetChange struct {
	key                   budgetKey
	needed, commit, spend int64
}
type procurement struct {
	requests map[string]Requisition
	orders   map[string]string
	budgets  map[budgetKey]budgetBalance
	external bool
	pending  *budgetChange
}

func newProcurement() procurement {
	return procurement{requests: map[string]Requisition{}, orders: map[string]string{}, budgets: map[budgetKey]budgetBalance{}}
}
func (r Requisition) budget() budgetKey { return budgetKey{r.Site, r.Department, r.Year} }
func (p *procurement) budgetChange(c budgetChange) error {
	if p.external {
		p.pending = &c
		return nil
	}
	b, ok := p.budgets[c.key]
	if !ok || c.needed > b.Limit-b.Spent-b.Committed || b.Committed+c.commit < 0 || c.spend+c.commit > b.Limit-b.Spent-b.Committed {
		return ErrBudget
	}
	b.Committed += c.commit
	b.Spent += c.spend
	p.budgets[c.key] = b
	return nil
}

var (
	OpRequisition        = newOp("request_purchase", (*Book).requestPurchase, func(r Requisition) string { return r.ID })
	OpApproveRequisition = newOp("approve_purchase_request", (*Book).approvePurchaseRequest, func(r Requisition) string { return r.ID })
	OpAward              = newOp("award_purchase_request", (*Book).awardPurchase, func(po PurchaseOrder) string { return po.No })
)

func (b *Book) requestPurchase(req Signed[RequisitionInput], now time.Time) (Requisition, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	in := req.Input
	if len(in.ID) > 37 {
		return Requisition{}, ErrBadReference
	}
	for _, ref := range []string{in.ID, in.Site, in.Department, in.SKU} {
		if err := checkRef(ref); err != nil {
			return Requisition{}, err
		}
	}
	if req.Actor.UserID() != "" {
		if req.Actor.AuthorizeScope("requisitions", "create", in.Site, in.Department, now) != nil &&
			req.Actor.AuthorizeOrgWide("requisitions", "create", "", now) != nil {
			return Requisition{}, erpwire.ErrForbidden
		}
	}
	if _, ok := b.proc.requests[in.ID]; ok {
		return Requisition{}, ErrStage
	}
	if err := room(len(b.proc.requests)); err != nil {
		return Requisition{}, err
	}
	_, known := b.sc.item(in.SKU)
	if !known && (req.CatalogItem == nil || req.CatalogItem.SKU != in.SKU) {
		return Requisition{}, ErrUnknownItem
	}
	if in.Qty <= 0 || in.UnitPrice <= 0 {
		return Requisition{}, ErrBadAmount
	}
	total, err := mulDiv(in.Qty, in.UnitPrice, 1)
	if err != nil {
		return Requisition{}, err
	}
	r := Requisition{RequisitionInput: in, Status: "PENDING", Maker: req.UserID, Total: total, Year: now.In(bangkok).Year()}
	if err = b.proc.budgetChange(budgetChange{key: r.budget(), needed: total}); err != nil {
		return Requisition{}, err
	}
	if !known {
		b.sc.items = append(b.sc.items, *req.CatalogItem)
	}
	b.proc.requests[in.ID] = r
	return r, nil
}
func (r Requisition) approval(actor erpwire.Actor, now time.Time) bool {
	if actor.CheckSoD(erpwire.ApproveRequest, erpwire.SoDRecord{CreatedBy: r.Maker}, now) != nil {
		return false
	}
	return actor.AuthorizeApproval("requisitions", r.Site, r.Department, r.Total, now) == nil
}
func (b *Book) approvePurchaseRequest(req Signed[RequisitionRef], now time.Time) (Requisition, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.proc.requests[req.Input.ID]
	if !ok {
		return Requisition{}, ErrUnknownRequest
	}
	if !req.independent(erpwire.ApproveRequest, r.Maker, false, now) || req.Actor.UserID() != "" && !r.approval(req.Actor, now) {
		return Requisition{}, ErrSeparation
	}
	if r.Status != "PENDING" {
		return Requisition{}, ErrStage
	}
	r.Status = "APPROVED"
	r.Checker = req.UserID
	b.proc.requests[r.ID] = r
	return r, nil
}
func (b *Book) awardPurchase(req Signed[AwardInput], now time.Time) (PurchaseOrder, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.proc.requests[req.Input.ID]
	if !ok {
		return PurchaseOrder{}, ErrUnknownRequest
	}
	if req.Actor.UserID() != "" {
		if err := req.Actor.AuthorizeScope("purchases", "create", r.Site, r.Department, now); err != nil {
			return PurchaseOrder{}, err
		}
	}
	if r.Status != "APPROVED" {
		return PurchaseOrder{}, ErrStage
	}
	quotes := slices.Clone(req.Input.Quotes)
	seen := map[string]bool{}
	for _, q := range quotes {
		v := strings.ToLower(strings.TrimSpace(q.Vendor))
		if seen[v] {
			return PurchaseOrder{}, ErrBadQuotes
		}
		seen[v] = true
	}
	comparison, err := b.sc.compareRFQ(RFQ{No: r.ID, SKU: r.SKU, Qty: r.Qty, Quotes: quotes})
	if err != nil {
		return PurchaseOrder{}, err
	}
	best := comparison.Quotes[0]
	if best.TotalSatang > r.Total {
		return PurchaseOrder{}, ErrBudget
	}
	po := PurchaseOrder{No: "PO-" + r.ID, Supplier: best.Vendor, Date: BusinessDate(now), Lines: []POLine{{SKU: r.SKU, Qty: r.Qty, UnitPriceSatang: best.UnitPriceSatang}}}
	if _, err = b.createPurchaseOrder(po); err != nil {
		return PurchaseOrder{}, err
	}
	if err = b.proc.budgetChange(budgetChange{key: r.budget(), needed: best.TotalSatang, commit: best.TotalSatang}); err != nil {
		b.sc.orders = b.sc.orders[:len(b.sc.orders)-1]
		return PurchaseOrder{}, err
	}
	b.poMakers[po.No] = req.UserID
	b.sc.rfqs = append(b.sc.rfqs, comparison)
	r.PONo = po.No
	r.Status = "ORDERED"
	b.proc.requests[r.ID] = r
	b.proc.orders[po.No] = r.ID
	return po, nil
}
func (b *Book) Requisitions(actor erpwire.Actor, now time.Time) []Requisition {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := []Requisition{}
	for _, r := range b.proc.requests {
		own := actor.UserID() != "" && r.Maker == actor.UserID() && actor.AuthorizeModule("requisitions", "access", now) == nil
		visible := own || actor.AuthorizeScope("requisitions", "access", r.Site, r.Department, now) == nil
		r.CanApprove = r.Status == "PENDING" && r.approval(actor, now)
		if visible || r.CanApprove {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, func(a, b Requisition) int { return strings.Compare(a.ID, b.ID) })
	return rows
}
func (b *Book) scopeOrder(po, module, action string, actor erpwire.Actor, now time.Time) error {
	if r, ok := b.proc.requests[b.proc.orders[po]]; ok && actor.UserID() != "" {
		return actor.AuthorizeScope(module, action, r.Site, r.Department, now)
	}
	return nil
}

func (b *Book) AuthorizeOrder(po, module, action string, a erpwire.Actor, now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scopeOrder(po, module, action, a, now)
}
func (b *Book) visibleOrder(no, module string, allowed func(string, string, string) bool) bool {
	r, ok := b.proc.requests[b.proc.orders[no]]
	return !ok || allowed(module, r.Site, r.Department)
}
func (b *Book) visibleLot(lot string, allowed func(string, string, string) bool) bool {
	i := b.sc.lotIndex(lot)
	return i < 0 || b.visibleOrder(b.sc.lots[i].PONo, "inventory", allowed)
}
func (b *Book) scopeProcurement(ov *Overview, allowed func(string, string, string) bool) {
	if len(b.proc.orders) == 0 {
		return
	}
	// A payment or accrual can also appear in the finance block. Recompute the
	// visible journal totals from postings after dropping inaccessible entries.
	hidden := map[string]bool{}
	for _, v := range b.sc.bills {
		if !b.visibleOrder(v.PONo, "finance", allowed) {
			if v.PaymentEntry != "" {
				hidden[v.PaymentEntry] = true
			}
			if v.BillEntry != "" {
				hidden[v.BillEntry] = true
			}
		}
	}
	if len(hidden) > 0 {
		projected := accounting{totals: map[string][2]int64{}}
		for _, e := range b.acc.entries {
			if hidden[e.ID] {
				continue
			}
			projected.entries = append(projected.entries, e)
			for _, l := range e.Lines {
				sum := projected.totals[l.Account]
				sum[0] += l.DebitSatang
				sum[1] += l.CreditSatang
				projected.totals[l.Account] = sum
			}
		}
		ledger := projected.overview(ov.AsOf)
		ov.Accounting.JournalCount = ledger.JournalCount
		ov.Accounting.JournalEntries = ledger.JournalEntries
		ov.Accounting.TrialBalance = ledger.TrialBalance
		ov.Accounting.BankLines = slices.DeleteFunc(ov.Accounting.BankLines, func(line BankLine) bool { return hidden[line.EntryID] })
	}
	s := &ov.SupplyChain
	s.PurchaseOrders = slices.DeleteFunc(s.PurchaseOrders, func(p PurchaseOrder) bool { return !b.visibleOrder(p.No, "purchases", allowed) })
	s.RFQs = slices.DeleteFunc(s.RFQs, func(q RFQComparison) bool {
		r, ok := b.proc.requests[q.No]
		return ok && !allowed("purchases", r.Site, r.Department)
	})
	s.Receipts = slices.DeleteFunc(s.Receipts, func(g GoodsReceipt) bool { return !b.visibleOrder(g.PONo, "inventory", allowed) })
	s.VendorBills = slices.DeleteFunc(s.VendorBills, func(v VendorBill) bool { return !b.visibleOrder(v.PONo, "finance", allowed) })
	s.HeldBills = 0
	for _, v := range b.sc.bills {
		if v.Status == BillHeld && b.visibleOrder(v.PONo, "finance", allowed) {
			s.HeldBills++
		}
	}
	s.Lots = slices.DeleteFunc(s.Lots, func(l LotStatus) bool { return !b.visibleOrder(l.PONo, "inventory", allowed) })
	s.Stock = slices.DeleteFunc(s.Stock, func(q StockQuant) bool { return !b.visibleLot(q.LotNo, allowed) })
	s.Movements = slices.DeleteFunc(s.Movements, func(m StockMove) bool { return !b.visibleLot(m.LotNo, allowed) })
}

func (b *Book) PaidWithholding(period string, actor erpwire.Actor, now time.Time) []VendorBill {
	b.mu.Lock()
	defer b.mu.Unlock()
	bills := []VendorBill{}
	for _, v := range b.sc.bills {
		if v.Withholding != nil && strings.HasPrefix(v.PaidOn, period+"-") && b.scopeOrder(v.PONo, "finance", "access", actor, now) == nil {
			bills = append(bills, v)
		}
	}
	return bills
}

var OpAllocateBy = newOp("allocate_scoped_stock", (*Book).allocateBy, func(Allocation) string { return "" })

func (b *Book) allocateBy(req Signed[AllocationRequest], now time.Time) (Allocation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Allocation totals include all usable quants in this warehouse and SKU.
	for _, q := range b.sc.quants {
		if q.SKU != req.Input.SKU || q.Warehouse != req.Input.Warehouse || q.Qty == 0 {
			continue
		}
		lot := b.sc.lots[b.sc.lotIndex(q.LotNo)]
		if err := b.scopeOrder(lot.PONo, "inventory", "edit", req.Actor, now); err != nil {
			return Allocation{}, err
		}
	}
	return b.sc.allocate(req.Input, BusinessDate(now))
}
