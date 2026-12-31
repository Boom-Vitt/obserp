package erpmodules

import (
	"cmp"
	"slices"
	"time"
)

// PriceToleranceBps is how far a billed unit price may exceed the purchase
// order price before the bill is held: 1%.
const PriceToleranceBps = 100

// lotAlertDays flags lots expiring within this many days.
const lotAlertDays = 90

// Three-way match outcomes.
const (
	BillMatched = "MATCHED"
	BillHeld    = "HELD"
)

// Stock move kinds.
const (
	MoveReceipt  = "receipt"
	MoveTransfer = "transfer"
	MoveIssue    = "issue"
)

// Supply-chain refusals.
var (
	ErrUnknownItem       = refusal(ErrNotFound, "unknown_item", "no item has that SKU")
	ErrUnknownWarehouse  = refusal(ErrNotFound, "unknown_warehouse", "no warehouse has that code")
	ErrUnknownLot        = refusal(ErrNotFound, "unknown_lot", "no lot of that item has that number")
	ErrUnknownPO         = refusal(ErrNotFound, "unknown_purchase_order", "no purchase order has that number")
	ErrLotExpired        = refusal(ErrRejected, "lot_expired", "the lot is past its expiry date and is blocked from issue")
	ErrLotRecalled       = refusal(ErrRejected, "lot_recalled", "the lot is recalled and is blocked from issue")
	ErrInsufficientStock = refusal(ErrRejected, "insufficient_stock", "not enough usable stock: expired, recalled and reserved quantities are excluded")
	ErrSameWarehouse     = refusal(ErrInvalid, "same_warehouse", "a transfer needs two different warehouses")
	ErrSerialQuantity    = refusal(ErrInvalid, "serial_quantity", "serial-numbered units are received and moved one at a time")
	ErrDuplicateLot      = refusal(ErrConflict, "duplicate_lot", "that lot number already exists")
	ErrOverReceipt       = refusal(ErrRejected, "over_receipt", "the receipt exceeds the quantity still open on the purchase order")
	ErrOrderLines        = refusal(ErrInvalid, "invalid_lines", "a document needs 1-100 lines with each SKU once, positive quantities and prices")
	ErrDuplicateBill     = refusal(ErrConflict, "duplicate_bill", "this supplier's bill number has already been entered")
	ErrBadQuotes         = refusal(ErrInvalid, "invalid_quotes", "an RFQ needs 2-20 quotes with a vendor, a unit price and a lead time of 1-365 days")
)

// Warehouse is one stock location.
type Warehouse struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Item is a stocked product. A serial-tracked item has one unit per lot number.
type Item struct {
	SKU            string `json:"sku"`
	Name           string `json:"name"`
	UoM            string `json:"uom"`
	Serial         bool   `json:"serial"`
	UnitCostSatang int64  `json:"unit_cost_satang"`
}

// Lot is one received batch, or one serial number, with its upstream origin.
type Lot struct {
	LotNo      string `json:"lot_no"`
	SKU        string `json:"sku"`
	Expiry     string `json:"expiry,omitempty"` // last usable day; empty never expires
	Supplier   string `json:"supplier"`
	PONo       string `json:"po_no"`
	GRNNo      string `json:"grn_no"`
	ReceivedOn string `json:"received_on"`
	Recalled   bool   `json:"recalled"`
}

func (l Lot) expired(today string) bool { return l.Expiry != "" && l.Expiry < today }

// fefoKey orders lots first-expired-first-out; lots that never expire go last,
// then the oldest receipt, then the lot number. The dates are fixed width, so
// comparing the joined key compares the fields in turn.
func (l Lot) fefoKey() string {
	expiry := l.Expiry
	if expiry == "" {
		expiry = "9999-12-31"
	}
	return expiry + l.ReceivedOn + l.LotNo
}

// StockQuant is the on-hand quantity of one lot in one warehouse.
type StockQuant struct {
	LotNo     string `json:"lot_no"`
	SKU       string `json:"sku"`
	Warehouse string `json:"warehouse"`
	Qty       int64  `json:"qty"`
}

// StockMove is one movement of a lot. Issues name the department, and the
// encounter when there is one, that the stock went to.
type StockMove struct {
	Kind         string `json:"kind"`
	Date         string `json:"date"`
	LotNo        string `json:"lot_no"`
	SKU          string `json:"sku"`
	From         string `json:"from,omitempty"`
	To           string `json:"to,omitempty"`
	Qty          int64  `json:"qty"`
	Department   string `json:"department,omitempty"`
	EncounterRef string `json:"encounter_ref,omitempty"`
}

// POLine is one ordered SKU.
type POLine struct {
	SKU             string `json:"sku"`
	Qty             int64  `json:"qty"`
	UnitPriceSatang int64  `json:"unit_price_satang"`
}

// PurchaseOrder is a confirmed order to one supplier.
type PurchaseOrder struct {
	No       string   `json:"no"`
	Supplier string   `json:"supplier"`
	Date     string   `json:"date"`
	Lines    []POLine `json:"lines"`
}

// ReceiptLine receives one new lot into one warehouse.
type ReceiptLine struct {
	SKU       string `json:"sku"`
	LotNo     string `json:"lot_no"`
	Expiry    string `json:"expiry,omitempty"`
	Warehouse string `json:"warehouse"`
	Qty       int64  `json:"qty"`
}

// GoodsReceipt (GRN) records goods received against a purchase order.
type GoodsReceipt struct {
	No    string        `json:"no"`
	PONo  string        `json:"po_no"`
	Date  string        `json:"date"`
	Lines []ReceiptLine `json:"lines"`
}

// TransferRequest moves part of a lot between warehouses.
type TransferRequest struct {
	LotNo string `json:"lot_no"`
	From  string `json:"from"`
	To    string `json:"to"`
	Qty   int64  `json:"qty"`
}

// AllocationRequest issues stock from a warehouse to a department, and to one
// encounter when given.
type AllocationRequest struct {
	SKU          string `json:"sku"`
	Qty          int64  `json:"qty"`
	Warehouse    string `json:"warehouse"`
	Department   string `json:"department"`
	EncounterRef string `json:"encounter_ref,omitempty"`
	LotNo        string `json:"lot_no,omitempty"` // issue from this lot only; refused when expired or recalled
}

// Pick is the quantity an issue took from one lot.
type Pick struct {
	LotNo  string `json:"lot_no"`
	Expiry string `json:"expiry,omitempty"`
	Qty    int64  `json:"qty"`
}

// Allocation is a completed FEFO issue.
type Allocation struct {
	SKU                string `json:"sku"`
	Warehouse          string `json:"warehouse"`
	Department         string `json:"department"`
	EncounterRef       string `json:"encounter_ref,omitempty"`
	Date               string `json:"date"`
	Qty                int64  `json:"qty"`
	Picks              []Pick `json:"picks"`
	BlockedExpiredQty  int64  `json:"blocked_expired_qty"` // expired stock FEFO refused to issue
	BlockedRecalledQty int64  `json:"blocked_recalled_qty"`
	RemainingQty       int64  `json:"remaining_qty"` // usable stock left in the warehouse
	ReservedQty        int64  `json:"reserved_qty"`  // of which manufacturing orders hold
}

// RecallIssue is how much of a lot went to one department and encounter.
type RecallIssue struct {
	Department   string `json:"department"`
	EncounterRef string `json:"encounter_ref,omitempty"`
	Qty          int64  `json:"qty"`
}

// RecallTrace follows a lot upstream to its supplier and purchase order and
// downstream through warehouses to the departments and encounters it reached.
type RecallTrace struct {
	Lot         Lot           `json:"lot"`
	ItemName    string        `json:"item_name"`
	Expired     bool          `json:"expired"`
	PODate      string        `json:"po_date"`
	ReceivedQty int64         `json:"received_qty"`
	OnHand      []StockQuant  `json:"on_hand"`
	OnHandQty   int64         `json:"on_hand_qty"`
	Movements   []StockMove   `json:"movements"`
	Issued      []RecallIssue `json:"issued"`
	IssuedQty   int64         `json:"issued_qty"`
}

// BillLine is one line of a supplier's bill.
type BillLine struct {
	SKU             string `json:"sku"`
	Qty             int64  `json:"qty"`
	UnitPriceSatang int64  `json:"unit_price_satang"`
}

// ThreeWayMatchRequest is a supplier bill for goods on one purchase order.
type ThreeWayMatchRequest struct {
	PONo   string     `json:"po_no"`
	BillNo string     `json:"bill_no"`
	Lines  []BillLine `json:"lines"`
}

// MatchLine compares one bill line with its order and receipts.
type MatchLine struct {
	SKU                   string   `json:"sku"`
	OrderedQty            int64    `json:"ordered_qty"`
	ReceivedQty           int64    `json:"received_qty"`
	PreviouslyBilledQty   int64    `json:"previously_billed_qty"`
	BilledQty             int64    `json:"billed_qty"`
	POUnitPriceSatang     int64    `json:"po_unit_price_satang"`
	BilledUnitPriceSatang int64    `json:"billed_unit_price_satang"`
	LineTotalSatang       int64    `json:"line_total_satang"`
	Issues                []string `json:"issues"` // not_on_po, qty_exceeds_received, price_over_tolerance
}

// VendorBill is an evaluated supplier bill; a HELD bill is blocked from payment.
type SupplierWithholding struct {
	Form   string `json:"form"`
	Income string `json:"income_type"`
	Rate   int64  `json:"rate_bps"`
	Base   int64  `json:"base_satang"`
}

type VendorBill struct {
	BillEntry         string               `json:"bill_entry,omitempty"`
	PaidOn            string               `json:"paid_on,omitempty"`
	Withholding       *SupplierWithholding `json:"withholding,omitempty"`
	Withheld          int64                `json:"wht_satang,omitempty"`
	EnteredBy         string               `json:"entered_by,omitempty"`
	PaymentEntry      string               `json:"payment_entry,omitempty"`
	BillNo            string               `json:"bill_no"`
	PONo              string               `json:"po_no"`
	Supplier          string               `json:"supplier"`
	Date              string               `json:"date"`
	Status            string               `json:"status"`
	TotalSatang       int64                `json:"total_satang"`
	PriceToleranceBps int64                `json:"price_tolerance_bps"`
	Lines             []MatchLine          `json:"lines"`
}

// Quote is one vendor's answer to an RFQ.
type Quote struct {
	Vendor          string `json:"vendor"`
	UnitPriceSatang int64  `json:"unit_price_satang"`
	LeadTimeDays    int    `json:"lead_time_days"`
}

// RFQ is a request for quotation sent to several vendors.
type RFQ struct {
	No     string  `json:"no"`
	SKU    string  `json:"sku"`
	Qty    int64   `json:"qty"`
	Quotes []Quote `json:"quotes"`
}

// RankedQuote is a quote with its total and place.
type RankedQuote struct {
	Quote
	TotalSatang int64 `json:"total_satang"`
	Rank        int   `json:"rank"`
}

// RFQComparison ranks an RFQ's quotes: lowest total first, then the shortest lead time.
type RFQComparison struct {
	No                string        `json:"no"`
	SKU               string        `json:"sku"`
	Qty               int64         `json:"qty"`
	Quotes            []RankedQuote `json:"quotes"`
	LowestPriceVendor string        `json:"lowest_price_vendor"`
	FastestVendor     string        `json:"fastest_vendor"`
	SavingSatang      int64         `json:"saving_satang"` // dearest total minus cheapest total
}

// BlanketAgreement is a framework price for a committed quantity over a period.
type BlanketAgreement struct {
	No              string `json:"no"`
	Vendor          string `json:"vendor"`
	SKU             string `json:"sku"`
	UnitPriceSatang int64  `json:"unit_price_satang"`
	CommittedQty    int64  `json:"committed_qty"`
	ReleasedQty     int64  `json:"released_qty"`
	ValidFrom       string `json:"valid_from"`
	ValidTo         string `json:"valid_to"`
}

// BlanketStatus is an agreement's consumption as of a date.
type BlanketStatus struct {
	BlanketAgreement
	RemainingQty    int64  `json:"remaining_qty"`
	RemainingSatang int64  `json:"remaining_satang"`
	UtilizationBps  int64  `json:"utilization_bps"`
	DaysToExpiry    int    `json:"days_to_expiry"`
	Status          string `json:"status"` // not_started, active, expiring, exhausted, expired
}

// LotStatus is a lot with its stock and expiry state.
type LotStatus struct {
	Lot
	ItemName     string `json:"item_name"`
	OnHandQty    int64  `json:"on_hand_qty"`
	DaysToExpiry *int   `json:"days_to_expiry,omitempty"`
	ExpiryStatus string `json:"expiry_status"` // expired, expiring (within 90 days), ok, no_expiry
}

// ReservedStock is what manufacturing orders hold of a SKU in a warehouse.
type ReservedStock struct {
	SKU       string `json:"sku"`
	Warehouse string `json:"warehouse"`
	Qty       int64  `json:"qty"`
}

// SupplyOverview is the supply-chain part of the overview.
type SupplyOverview struct {
	Warehouses        []Warehouse     `json:"warehouses"`
	Items             []Item          `json:"items"`
	Lots              []LotStatus     `json:"lots"` // FEFO order
	Stock             []StockQuant    `json:"stock"`
	Reservations      []ReservedStock `json:"reservations"`
	MovementCount     int             `json:"movement_count"`
	Movements         []StockMove     `json:"movements"` // newest first
	PurchaseOrders    []PurchaseOrder `json:"purchase_orders"`
	Receipts          []GoodsReceipt  `json:"receipts"`
	VendorBills       []VendorBill    `json:"vendor_bills"` // newest first
	HeldBills         int             `json:"held_bills"`
	PriceToleranceBps int64           `json:"price_tolerance_bps"`
	RFQs              []RFQComparison `json:"rfqs"`
	Blankets          []BlanketStatus `json:"blanket_agreements"`
}

type supplyChain struct {
	warehouses []Warehouse
	items      []Item
	lots       []Lot // append-only
	quants     []StockQuant
	moves      []StockMove
	orders     []PurchaseOrder
	receipts   []GoodsReceipt
	bills      []VendorBill
	rfqs       []RFQComparison
	blankets   []BlanketAgreement
	reserved   map[[2]string]int64 // (sku, warehouse) held by manufacturing orders
}

func (s *supplyChain) item(sku string) (Item, bool) {
	i := slices.IndexFunc(s.items, func(it Item) bool { return it.SKU == sku })
	if i < 0 {
		return Item{}, false
	}
	return s.items[i], true
}

func (s *supplyChain) lotIndex(lotNo string) int {
	return slices.IndexFunc(s.lots, func(l Lot) bool { return l.LotNo == lotNo })
}

func (s *supplyChain) hasWarehouse(code string) bool {
	return slices.ContainsFunc(s.warehouses, func(w Warehouse) bool { return w.Code == code })
}

func (s *supplyChain) order(no string) (PurchaseOrder, bool) {
	i := slices.IndexFunc(s.orders, func(po PurchaseOrder) bool { return po.No == no })
	if i < 0 {
		return PurchaseOrder{}, false
	}
	return s.orders[i], true
}

func (s *supplyChain) quantIndex(lotNo, warehouse string) int {
	return slices.IndexFunc(s.quants, func(q StockQuant) bool { return q.LotNo == lotNo && q.Warehouse == warehouse })
}

// usable is the unexpired, unrecalled stock of a SKU in a warehouse.
func (s *supplyChain) usable(sku, warehouse, today string) int64 {
	var n int64
	for _, q := range s.quants {
		if q.SKU == sku && q.Warehouse == warehouse {
			if l := s.lots[s.lotIndex(q.LotNo)]; !l.Recalled && !l.expired(today) {
				n += q.Qty
			}
		}
	}
	return n
}

// received sums what the receipts of a purchase order brought in, per SKU.
func (s *supplyChain) received(poNo string) map[string]int64 {
	got := map[string]int64{}
	for _, g := range s.receipts {
		if g.PONo == poNo {
			for _, l := range g.Lines {
				got[l.SKU] += l.Qty
			}
		}
	}
	return got
}

// checkLines validates order or bill lines: 1-100, each SKU once and known,
// positive quantity and price inside the safe range.
func (s *supplyChain) checkLines(lines []POLine) error {
	if len(lines) == 0 || len(lines) > 100 {
		return ErrOrderLines
	}
	seen := map[string]bool{}
	for _, l := range lines {
		if err := checkRef(l.SKU); err != nil {
			return err
		}
		if _, ok := s.item(l.SKU); !ok {
			return ErrUnknownItem
		}
		if seen[l.SKU] || l.Qty <= 0 || l.Qty > MaxSatang || l.UnitPriceSatang <= 0 || l.UnitPriceSatang > MaxSatang {
			return ErrOrderLines
		}
		seen[l.SKU] = true
	}
	return nil
}

func (s *supplyChain) addOrder(po PurchaseOrder) error {
	if err := checkRef(po.No); err != nil {
		return err
	}
	if err := checkText(po.Supplier, 120); err != nil {
		return err
	}
	if err := checkDate(po.Date); err != nil {
		return err
	}
	if err := s.checkLines(po.Lines); err != nil {
		return err
	}
	if _, dup := s.order(po.No); dup {
		return ErrOrderLines
	}
	s.orders = append(s.orders, po)
	return nil
}

// receive books a goods receipt: every line becomes a new lot in its
// warehouse, and no SKU may be received past its ordered quantity.
func (s *supplyChain) receive(g GoodsReceipt) error {
	if err := checkRef(g.No); err != nil {
		return err
	}
	if err := checkDate(g.Date); err != nil {
		return err
	}
	po, ok := s.order(g.PONo)
	if !ok {
		return ErrUnknownPO
	}
	if len(g.Lines) == 0 || len(g.Lines) > 100 {
		return ErrOrderLines
	}
	open := map[string]int64{}
	for _, l := range po.Lines {
		open[l.SKU] = l.Qty
	}
	for sku, qty := range s.received(po.No) {
		open[sku] -= qty
	}
	seen := map[string]bool{}
	for _, l := range g.Lines {
		if err := checkRef(l.LotNo); err != nil {
			return err
		}
		item, ok := s.item(l.SKU)
		if !ok {
			return ErrUnknownItem
		}
		if !s.hasWarehouse(l.Warehouse) {
			return ErrUnknownWarehouse
		}
		if l.Expiry != "" {
			if err := checkDate(l.Expiry); err != nil {
				return err
			}
		}
		if l.Qty <= 0 || l.Qty > MaxSatang {
			return ErrBadQuantity
		}
		if item.Serial && l.Qty != 1 {
			return ErrSerialQuantity
		}
		if seen[l.LotNo] || s.lotIndex(l.LotNo) >= 0 {
			return ErrDuplicateLot
		}
		seen[l.LotNo] = true
		if open[l.SKU] < l.Qty {
			return ErrOverReceipt
		}
		open[l.SKU] -= l.Qty
	}
	for _, l := range g.Lines {
		s.lots = append(s.lots, Lot{LotNo: l.LotNo, SKU: l.SKU, Expiry: l.Expiry, Supplier: po.Supplier, PONo: po.No, GRNNo: g.No, ReceivedOn: g.Date})
		s.quants = append(s.quants, StockQuant{LotNo: l.LotNo, SKU: l.SKU, Warehouse: l.Warehouse, Qty: l.Qty})
		s.moves = append(s.moves, StockMove{Kind: MoveReceipt, Date: g.Date, LotNo: l.LotNo, SKU: l.SKU, To: l.Warehouse, Qty: l.Qty})
	}
	s.receipts = append(s.receipts, g)
	return nil
}

// transfer moves part of a lot to another warehouse. Recalled stock stays
// quarantined where it is, and usable stock that manufacturing orders hold
// cannot leave its warehouse.
func (s *supplyChain) transfer(req TransferRequest, today string) (StockMove, error) {
	for _, ref := range []string{req.LotNo, req.From, req.To} {
		if err := checkRef(ref); err != nil {
			return StockMove{}, err
		}
	}
	if req.Qty <= 0 || req.Qty > MaxSatang {
		return StockMove{}, ErrBadQuantity
	}
	if req.From == req.To {
		return StockMove{}, ErrSameWarehouse
	}
	if !s.hasWarehouse(req.From) || !s.hasWarehouse(req.To) {
		return StockMove{}, ErrUnknownWarehouse
	}
	li := s.lotIndex(req.LotNo)
	if li < 0 {
		return StockMove{}, ErrUnknownLot
	}
	lot := s.lots[li]
	if lot.Recalled {
		return StockMove{}, ErrLotRecalled
	}
	if item, _ := s.item(lot.SKU); item.Serial && req.Qty != 1 {
		return StockMove{}, ErrSerialQuantity
	}
	src := s.quantIndex(lot.LotNo, req.From)
	if src < 0 || s.quants[src].Qty < req.Qty {
		return StockMove{}, ErrInsufficientStock
	}
	if !lot.expired(today) && s.usable(lot.SKU, req.From, today)-s.reserved[[2]string{lot.SKU, req.From}] < req.Qty {
		return StockMove{}, ErrInsufficientStock
	}
	if err := room(len(s.moves)); err != nil {
		return StockMove{}, err
	}
	dst := s.quantIndex(lot.LotNo, req.To)
	if dst < 0 {
		dst = len(s.quants)
		s.quants = append(s.quants, StockQuant{LotNo: lot.LotNo, SKU: lot.SKU, Warehouse: req.To})
	}
	s.quants[src].Qty -= req.Qty
	s.quants[dst].Qty += req.Qty
	move := StockMove{Kind: MoveTransfer, Date: today, LotNo: lot.LotNo, SKU: lot.SKU, From: req.From, To: req.To, Qty: req.Qty}
	s.moves = append(s.moves, move)
	return move, nil
}

// AllocateFEFO issues stock first-expired-first-out from one warehouse, all or
// nothing. The date is the server's business date, never the client's, so an
// expired lot cannot be issued by backdating; expired and recalled lots are
// never picked, and stock reserved for manufacturing is left alone.
func (b *Book) AllocateFEFO(req AllocationRequest, now time.Time) (Allocation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sc.allocate(req, BusinessDate(now))
}

func (s *supplyChain) allocate(req AllocationRequest, today string) (Allocation, error) {
	for _, ref := range []string{req.SKU, req.Warehouse, req.Department} {
		if err := checkRef(ref); err != nil {
			return Allocation{}, err
		}
	}
	for _, ref := range []string{req.EncounterRef, req.LotNo} {
		if ref != "" {
			if err := checkRef(ref); err != nil {
				return Allocation{}, err
			}
		}
	}
	if req.Qty <= 0 || req.Qty > MaxSatang {
		return Allocation{}, ErrBadQuantity
	}
	if _, ok := s.item(req.SKU); !ok {
		return Allocation{}, ErrUnknownItem
	}
	if !s.hasWarehouse(req.Warehouse) {
		return Allocation{}, ErrUnknownWarehouse
	}
	if req.LotNo != "" {
		li := s.lotIndex(req.LotNo)
		switch {
		case li < 0 || s.lots[li].SKU != req.SKU:
			return Allocation{}, ErrUnknownLot
		case s.lots[li].Recalled:
			return Allocation{}, ErrLotRecalled
		case s.lots[li].expired(today):
			return Allocation{}, ErrLotExpired
		}
	}
	if err := room(len(s.moves)); err != nil {
		return Allocation{}, err
	}
	out := Allocation{
		SKU: req.SKU, Warehouse: req.Warehouse, Department: req.Department, EncounterRef: req.EncounterRef,
		Date: today, Qty: req.Qty, Picks: []Pick{}, ReservedQty: s.reserved[[2]string{req.SKU, req.Warehouse}],
	}
	var usable int64
	var from []int // quant indexes that may be picked
	for i, q := range s.quants {
		if q.SKU != req.SKU || q.Warehouse != req.Warehouse || q.Qty == 0 {
			continue
		}
		switch lot := s.lots[s.lotIndex(q.LotNo)]; {
		case lot.Recalled:
			out.BlockedRecalledQty += q.Qty
		case lot.expired(today):
			out.BlockedExpiredQty += q.Qty
		default:
			usable += q.Qty
			if req.LotNo == "" || req.LotNo == q.LotNo {
				from = append(from, i)
			}
		}
	}
	if usable-out.ReservedQty < req.Qty {
		return Allocation{}, ErrInsufficientStock
	}
	slices.SortFunc(from, func(x, y int) int {
		return cmp.Compare(s.lots[s.lotIndex(s.quants[x].LotNo)].fefoKey(), s.lots[s.lotIndex(s.quants[y].LotNo)].fefoKey())
	})
	// Plan every pick before touching stock, so a shortfall changes nothing.
	need := req.Qty
	var picked []int
	for _, i := range from {
		if need == 0 {
			break
		}
		take := min(need, s.quants[i].Qty)
		out.Picks = append(out.Picks, Pick{LotNo: s.quants[i].LotNo, Expiry: s.lots[s.lotIndex(s.quants[i].LotNo)].Expiry, Qty: take})
		picked = append(picked, i)
		need -= take
	}
	if need > 0 {
		return Allocation{}, ErrInsufficientStock
	}
	for k, i := range picked {
		s.quants[i].Qty -= out.Picks[k].Qty
		s.moves = append(s.moves, StockMove{
			Kind: MoveIssue, Date: today, LotNo: out.Picks[k].LotNo, SKU: req.SKU, From: req.Warehouse,
			Qty: out.Picks[k].Qty, Department: req.Department, EncounterRef: req.EncounterRef,
		})
	}
	out.RemainingQty = usable - req.Qty
	return out, nil
}

// TraceLot answers a batch recall: where the lot came from, where it is, and
// which departments and encounters received it.
func (b *Book) TraceLot(lotNo string, now time.Time) (RecallTrace, error) {
	if err := checkRef(lotNo); err != nil {
		return RecallTrace{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := &b.sc
	li := s.lotIndex(lotNo)
	if li < 0 {
		return RecallTrace{}, ErrUnknownLot
	}
	lot := s.lots[li]
	item, _ := s.item(lot.SKU)
	po, _ := s.order(lot.PONo)
	t := RecallTrace{
		Lot: lot, ItemName: item.Name, Expired: lot.expired(BusinessDate(now)), PODate: po.Date,
		OnHand: []StockQuant{}, Movements: []StockMove{}, Issued: []RecallIssue{},
	}
	for _, q := range s.quants {
		if q.LotNo == lotNo && q.Qty > 0 {
			t.OnHand = append(t.OnHand, q)
			t.OnHandQty += q.Qty
		}
	}
	issued := map[[2]string]int64{}
	for _, m := range s.moves {
		if m.LotNo != lotNo {
			continue
		}
		t.Movements = append(t.Movements, m)
		switch m.Kind {
		case MoveReceipt:
			t.ReceivedQty += m.Qty
		case MoveIssue:
			issued[[2]string{m.Department, m.EncounterRef}] += m.Qty
			t.IssuedQty += m.Qty
		}
	}
	for k, qty := range issued {
		t.Issued = append(t.Issued, RecallIssue{Department: k[0], EncounterRef: k[1], Qty: qty})
	}
	slices.SortFunc(t.Issued, func(x, y RecallIssue) int {
		return cmp.Or(cmp.Compare(x.Department, y.Department), cmp.Compare(x.EncounterRef, y.EncounterRef))
	})
	return t, nil
}

// MatchVendorBill compares a supplier bill with its purchase order and goods
// receipts. A SKU not on the order, a quantity beyond what was received and not
// yet billed, or a unit price more than PriceToleranceBps over the order puts
// the whole bill on payment hold. Either outcome is recorded, and a supplier's
// bill number is accepted once.
func (b *Book) MatchVendorBill(req ThreeWayMatchRequest, now time.Time) (VendorBill, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sc.matchBill(req, BusinessDate(now))
}

func (s *supplyChain) matchBill(req ThreeWayMatchRequest, today string) (VendorBill, error) {
	if err := checkRef(req.PONo); err != nil {
		return VendorBill{}, err
	}
	if err := checkRef(req.BillNo); err != nil {
		return VendorBill{}, err
	}
	lines := make([]POLine, len(req.Lines))
	for i, l := range req.Lines {
		lines[i] = POLine(l)
	}
	if err := s.checkLines(lines); err != nil {
		return VendorBill{}, err
	}
	po, ok := s.order(req.PONo)
	if !ok {
		return VendorBill{}, ErrUnknownPO
	}
	if slices.ContainsFunc(s.bills, func(v VendorBill) bool { return v.Supplier == po.Supplier && v.BillNo == req.BillNo }) {
		return VendorBill{}, ErrDuplicateBill
	}
	if err := room(len(s.bills)); err != nil {
		return VendorBill{}, err
	}
	received := s.received(po.No)
	billed := map[string]int64{}
	for _, v := range s.bills {
		if v.PONo == po.No && v.Status == BillMatched {
			for _, m := range v.Lines {
				billed[m.SKU] += m.BilledQty
			}
		}
	}
	bill := VendorBill{
		BillNo: req.BillNo, PONo: po.No, Supplier: po.Supplier, Date: today, Status: BillMatched,
		PriceToleranceBps: PriceToleranceBps, Lines: []MatchLine{},
	}
	for _, l := range req.Lines {
		m := MatchLine{SKU: l.SKU, BilledQty: l.Qty, BilledUnitPriceSatang: l.UnitPriceSatang, Issues: []string{}}
		if i := slices.IndexFunc(po.Lines, func(p POLine) bool { return p.SKU == l.SKU }); i < 0 {
			m.Issues = append(m.Issues, "not_on_po")
		} else {
			m.OrderedQty, m.POUnitPriceSatang = po.Lines[i].Qty, po.Lines[i].UnitPriceSatang
			m.ReceivedQty, m.PreviouslyBilledQty = received[l.SKU], billed[l.SKU]
			if l.Qty > m.ReceivedQty-m.PreviouslyBilledQty {
				m.Issues = append(m.Issues, "qty_exceeds_received")
			}
			if overBps(l.UnitPriceSatang, m.POUnitPriceSatang, PriceToleranceBps) {
				m.Issues = append(m.Issues, "price_over_tolerance")
			}
		}
		var err error
		if m.LineTotalSatang, err = mulDiv(l.Qty, l.UnitPriceSatang, 1); err != nil {
			return VendorBill{}, err
		}
		if bill.TotalSatang, err = addSatang(bill.TotalSatang, m.LineTotalSatang); err != nil {
			return VendorBill{}, err
		}
		if len(m.Issues) > 0 {
			bill.Status = BillHeld
		}
		bill.Lines = append(bill.Lines, m)
	}
	s.bills = append(s.bills, bill)
	return bill, nil
}

// compareRFQ ranks quotes by total cost, then lead time, then vendor.
func (s *supplyChain) compareRFQ(r RFQ) (RFQComparison, error) {
	if err := checkRef(r.No); err != nil {
		return RFQComparison{}, err
	}
	if _, ok := s.item(r.SKU); !ok {
		return RFQComparison{}, ErrUnknownItem
	}
	if r.Qty <= 0 || r.Qty > MaxSatang {
		return RFQComparison{}, ErrBadQuantity
	}
	if len(r.Quotes) < 2 || len(r.Quotes) > 20 {
		return RFQComparison{}, ErrBadQuotes
	}
	c := RFQComparison{No: r.No, SKU: r.SKU, Qty: r.Qty}
	for _, q := range r.Quotes {
		if checkText(q.Vendor, 120) != nil || q.UnitPriceSatang <= 0 || q.LeadTimeDays < 1 || q.LeadTimeDays > 365 {
			return RFQComparison{}, ErrBadQuotes
		}
		total, err := mulDiv(r.Qty, q.UnitPriceSatang, 1)
		if err != nil {
			return RFQComparison{}, err
		}
		c.Quotes = append(c.Quotes, RankedQuote{Quote: q, TotalSatang: total})
	}
	slices.SortFunc(c.Quotes, func(x, y RankedQuote) int {
		return cmp.Or(cmp.Compare(x.TotalSatang, y.TotalSatang), cmp.Compare(x.LeadTimeDays, y.LeadTimeDays), cmp.Compare(x.Vendor, y.Vendor))
	})
	fastest := c.Quotes[0]
	for i := range c.Quotes {
		c.Quotes[i].Rank = i + 1
		if c.Quotes[i].LeadTimeDays < fastest.LeadTimeDays {
			fastest = c.Quotes[i]
		}
	}
	c.LowestPriceVendor, c.FastestVendor = c.Quotes[0].Vendor, fastest.Vendor
	c.SavingSatang = c.Quotes[len(c.Quotes)-1].TotalSatang - c.Quotes[0].TotalSatang
	return c, nil
}

func (s *supplyChain) addBlanket(a BlanketAgreement) error {
	if err := checkRef(a.No); err != nil {
		return err
	}
	if err := checkText(a.Vendor, 120); err != nil {
		return err
	}
	if _, ok := s.item(a.SKU); !ok {
		return ErrUnknownItem
	}
	if checkDate(a.ValidFrom) != nil || checkDate(a.ValidTo) != nil || a.ValidTo < a.ValidFrom {
		return ErrBadDate
	}
	if a.CommittedQty <= 0 || a.ReleasedQty < 0 || a.ReleasedQty > a.CommittedQty || a.UnitPriceSatang <= 0 {
		return ErrBadQuantity
	}
	// The committed value must be exact, so every remaining value below it is too.
	if _, err := mulDiv(a.CommittedQty, a.UnitPriceSatang, 1); err != nil {
		return err
	}
	s.blankets = append(s.blankets, a)
	return nil
}

func blanketStatus(a BlanketAgreement, today string) BlanketStatus {
	st := BlanketStatus{
		BlanketAgreement: a, RemainingQty: a.CommittedQty - a.ReleasedQty,
		UtilizationBps: ratioBps(a.ReleasedQty, a.CommittedQty), DaysToExpiry: daysBetween(today, a.ValidTo),
	}
	st.RemainingSatang = st.RemainingQty * a.UnitPriceSatang
	switch {
	case today < a.ValidFrom:
		st.Status = "not_started"
	case st.DaysToExpiry < 0:
		st.Status = "expired"
	case st.RemainingQty == 0:
		st.Status = "exhausted"
	case st.DaysToExpiry <= 30:
		st.Status = "expiring"
	default:
		st.Status = "active"
	}
	return st
}

func (s *supplyChain) overview(today string) SupplyOverview {
	ov := SupplyOverview{
		Warehouses: append([]Warehouse{}, s.warehouses...), Items: append([]Item{}, s.items...),
		Lots: []LotStatus{}, Stock: []StockQuant{}, Reservations: []ReservedStock{},
		MovementCount: len(s.moves), Movements: newest(s.moves, overviewLimit),
		PurchaseOrders: append([]PurchaseOrder{}, s.orders...), Receipts: append([]GoodsReceipt{}, s.receipts...),
		VendorBills: newest(s.bills, overviewLimit), PriceToleranceBps: PriceToleranceBps,
		RFQs: append([]RFQComparison{}, s.rfqs...), Blankets: []BlanketStatus{},
	}
	for _, q := range s.quants {
		if q.Qty > 0 {
			ov.Stock = append(ov.Stock, q)
		}
	}
	for _, l := range s.lots {
		item, _ := s.item(l.SKU)
		st := LotStatus{Lot: l, ItemName: item.Name, ExpiryStatus: "no_expiry"}
		for _, q := range s.quants {
			if q.LotNo == l.LotNo {
				st.OnHandQty += q.Qty
			}
		}
		if l.Expiry != "" {
			left := daysBetween(today, l.Expiry)
			st.DaysToExpiry = &left
			switch {
			case left < 0:
				st.ExpiryStatus = "expired"
			case left <= lotAlertDays:
				st.ExpiryStatus = "expiring"
			default:
				st.ExpiryStatus = "ok"
			}
		}
		ov.Lots = append(ov.Lots, st)
	}
	slices.SortFunc(ov.Lots, func(x, y LotStatus) int { return cmp.Compare(x.fefoKey(), y.fefoKey()) })
	for k, qty := range s.reserved {
		if qty > 0 {
			ov.Reservations = append(ov.Reservations, ReservedStock{SKU: k[0], Warehouse: k[1], Qty: qty})
		}
	}
	slices.SortFunc(ov.Reservations, func(x, y ReservedStock) int {
		return cmp.Or(cmp.Compare(x.SKU, y.SKU), cmp.Compare(x.Warehouse, y.Warehouse))
	})
	for _, v := range s.bills {
		if v.Status == BillHeld {
			ov.HeldBills++
		}
	}
	for _, a := range s.blankets {
		ov.Blankets = append(ov.Blankets, blanketStatus(a, today))
	}
	return ov
}

// seedSupplyChain stocks four warehouses through real purchase orders and
// receipts, then replays transfers, FEFO issues and an insulin recall, so the
// demonstration holds an expired lot, a lot near expiry, a recalled lot that
// reached patients, and bills that match and one that is held.
func seedSupplyChain(b *Book, now time.Time) error {
	s := &b.sc
	today := BusinessDate(now)
	at := func(days int) string { return addDays(today, days) }
	s.warehouses = []Warehouse{
		{"WH-MAIN", "Central store / คลังพัสดุกลาง"},
		{"WH-PHARM", "Pharmacy / ห้องยา"},
		{"WH-OR", "Operating theatre store / คลังห้องผ่าตัด"},
		{"WH-CSSD", "Central sterile supply / หน่วยจ่ายกลาง"},
	}
	s.items = []Item{
		{SKU: "MED-PARA-500", Name: "Paracetamol 500 mg tablet", UoM: "TAB", UnitCostSatang: 85},
		{SKU: "MED-CEFT-1G", Name: "Ceftriaxone 1 g injection", UoM: "VIAL", UnitCostSatang: 45_00},
		{SKU: "MED-INSU-PEN", Name: "Insulin glargine 100 U/mL pen", UoM: "PEN", UnitCostSatang: 395_00},
		{SKU: "SUP-GAUZE-4", Name: "Sterile gauze 4x4 in", UoM: "PACK", UnitCostSatang: 12_50},
		{SKU: "SUP-DRAPE", Name: "Surgical drape", UoM: "EA", UnitCostSatang: 85_00},
		{SKU: "SUP-GLOVE-7", Name: "Sterile surgical glove size 7", UoM: "PAIR", UnitCostSatang: 9_75},
		{SKU: "SUP-SUTURE-30", Name: "Absorbable suture 3-0", UoM: "EA", UnitCostSatang: 120_00},
		{SKU: "EQ-INF-PUMP", Name: "Volumetric infusion pump", UoM: "EA", Serial: true, UnitCostSatang: 38_500_00},
	}
	const siam, chaoPhraya, bkkBio = "Siam Medical Supply Co., Ltd. (demo)", "Chao Phraya Pharma Co., Ltd. (demo)", "Bangkok BioMed Equipment Co., Ltd. (demo)"
	for _, po := range []PurchaseOrder{
		{No: "PO-2026-0101", Supplier: siam, Date: at(-305), Lines: []POLine{{"MED-CEFT-1G", 1_000, 45_00}, {"MED-PARA-500", 20_000, 85}}},
		{No: "PO-2026-0114", Supplier: chaoPhraya, Date: at(-150), Lines: []POLine{{"MED-CEFT-1G", 1_000, 44_50}, {"MED-INSU-PEN", 300, 395_00}}},
		{No: "PO-2026-0122", Supplier: siam, Date: at(-35), Lines: []POLine{{"SUP-GAUZE-4", 6_000, 12_50}, {"SUP-DRAPE", 400, 85_00}, {"SUP-GLOVE-7", 2_000, 9_75}, {"SUP-SUTURE-30", 300, 120_00}}},
		{No: "PO-2026-0131", Supplier: bkkBio, Date: at(-25), Lines: []POLine{{"EQ-INF-PUMP", 3, 38_500_00}}},
		{No: "PO-2026-0140", Supplier: chaoPhraya, Date: at(-12), Lines: []POLine{{"MED-CEFT-1G", 800, 44_00}}},
	} {
		if err := s.addOrder(po); err != nil {
			return err
		}
	}
	receive := func(no, po, date string, lines ...ReceiptLine) func() error {
		return func() error { return s.receive(GoodsReceipt{No: no, PONo: po, Date: date, Lines: lines}) }
	}
	move := func(lot, from, to string, qty int64, date string) func() error {
		return func() error {
			_, err := s.transfer(TransferRequest{LotNo: lot, From: from, To: to, Qty: qty}, date)
			return err
		}
	}
	issue := func(sku string, qty int64, wh, dept, enc, date string) func() error {
		return func() error {
			_, err := s.allocate(AllocationRequest{SKU: sku, Qty: qty, Warehouse: wh, Department: dept, EncounterRef: enc}, date)
			return err
		}
	}
	// Replayed in date order, so every FEFO pick is the one the date would make.
	for _, step := range []func() error{
		receive("GRN-2026-0301", "PO-2026-0101", at(-300),
			ReceiptLine{"MED-CEFT-1G", "CEF-25A", at(-5), "WH-MAIN", 600},
			ReceiptLine{"MED-PARA-500", "PAR-2511", at(60), "WH-PHARM", 10_000},
			ReceiptLine{"MED-PARA-500", "PAR-2602", at(420), "WH-MAIN", 10_000}),
		move("CEF-25A", "WH-MAIN", "WH-PHARM", 400, at(-290)),
		issue("MED-CEFT-1G", 200, "WH-PHARM", "IPD-MED", "AN-69-0412", at(-200)),
		issue("MED-CEFT-1G", 120, "WH-PHARM", "ER", "", at(-160)),
		receive("GRN-2026-0388", "PO-2026-0114", at(-140),
			ReceiptLine{"MED-CEFT-1G", "CEF-26B", at(25), "WH-MAIN", 1_000},
			ReceiptLine{"MED-INSU-PEN", "INS-2607", at(45), "WH-MAIN", 150},
			ReceiptLine{"MED-INSU-PEN", "INS-2609", at(200), "WH-PHARM", 150}),
		move("CEF-26B", "WH-MAIN", "WH-PHARM", 300, at(-120)),
		move("INS-2607", "WH-MAIN", "WH-PHARM", 100, at(-120)),
		issue("MED-INSU-PEN", 40, "WH-PHARM", "IPD-MED", "AN-69-0533", at(-90)),
		issue("MED-INSU-PEN", 24, "WH-PHARM", "ER", "ER-69-1188", at(-60)),
		issue("MED-CEFT-1G", 60, "WH-PHARM", "ICU", "AN-69-0617", at(-50)),
		receive("GRN-2026-0415", "PO-2026-0122", at(-30),
			ReceiptLine{"SUP-GAUZE-4", "GAU-2610", at(700), "WH-CSSD", 5_000},
			ReceiptLine{"SUP-GAUZE-4", "GAU-2611", at(700), "WH-OR", 1_000},
			ReceiptLine{"SUP-DRAPE", "DRP-2610", at(1000), "WH-CSSD", 400},
			ReceiptLine{"SUP-GLOVE-7", "GLV-2610", at(800), "WH-CSSD", 2_000},
			ReceiptLine{"SUP-SUTURE-30", "SUT-2610", at(600), "WH-CSSD", 300}),
		receive("GRN-2026-0422", "PO-2026-0131", at(-20),
			ReceiptLine{"EQ-INF-PUMP", "PUMP-SN-24001", "", "WH-MAIN", 1},
			ReceiptLine{"EQ-INF-PUMP", "PUMP-SN-24002", "", "WH-MAIN", 1},
			ReceiptLine{"EQ-INF-PUMP", "PUMP-SN-24003", "", "WH-MAIN", 1}),
		move("PUMP-SN-24003", "WH-MAIN", "WH-OR", 1, at(-15)),
		issue("MED-PARA-500", 7_500, "WH-PHARM", "OPD", "", at(-12)),
		receive("GRN-2026-0437", "PO-2026-0140", at(-10),
			ReceiptLine{"MED-CEFT-1G", "CEF-26C", at(540), "WH-PHARM", 800}),
		issue("EQ-INF-PUMP", 1, "WH-MAIN", "ICU", "", at(-8)),
	} {
		if err := step(); err != nil {
			return err
		}
	}
	// The manufacturer recalled insulin lot INS-2607 after part of it reached patients.
	s.lots[s.lotIndex("INS-2607")].Recalled = true

	for _, bill := range []ThreeWayMatchRequest{
		{PONo: "PO-2026-0101", BillNo: "SMS-INV-88120", Lines: []BillLine{{"MED-CEFT-1G", 600, 45_00}, {"MED-PARA-500", 20_000, 85}}},
		{PONo: "PO-2026-0114", BillNo: "CPP-INV-5531", Lines: []BillLine{{"MED-CEFT-1G", 1_000, 44_50}, {"MED-INSU-PEN", 300, 409_00}}},
	} {
		if _, err := s.matchBill(bill, at(-5)); err != nil {
			return err
		}
	}
	for _, r := range []RFQ{
		{No: "RFQ-2026-031", SKU: "SUP-GLOVE-7", Qty: 20_000, Quotes: []Quote{{siam, 9_40, 14}, {"Bangkok Surgical Co., Ltd. (demo)", 9_10, 21}, {"Eastern Healthcare Co., Ltd. (demo)", 9_65, 7}}},
		{No: "RFQ-2026-034", SKU: "MED-CEFT-1G", Qty: 5_000, Quotes: []Quote{{chaoPhraya, 43_50, 10}, {siam, 44_20, 5}, {"Global Generic Pharma Co., Ltd. (demo)", 41_90, 30}}},
	} {
		c, err := s.compareRFQ(r)
		if err != nil {
			return err
		}
		s.rfqs = append(s.rfqs, c)
	}
	for _, a := range []BlanketAgreement{
		{No: "BA-2026-001", Vendor: siam, SKU: "SUP-GAUZE-4", UnitPriceSatang: 12_00, CommittedQty: 60_000, ReleasedQty: 41_000, ValidFrom: at(-200), ValidTo: at(165)},
		{No: "BA-2026-002", Vendor: chaoPhraya, SKU: "MED-INSU-PEN", UnitPriceSatang: 389_00, CommittedQty: 3_600, ReleasedQty: 3_300, ValidFrom: at(-340), ValidTo: at(25)},
	} {
		if err := s.addBlanket(a); err != nil {
			return err
		}
	}
	return nil
}
