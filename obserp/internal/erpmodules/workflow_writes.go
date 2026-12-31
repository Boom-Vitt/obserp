package erpmodules

import (
	"slices"
	"time"
)

var (
	ErrDuplicateReceipt = refusal(ErrConflict, "duplicate_receipt", "the goods receipt number already exists")
	ErrDuplicateAsset   = refusal(ErrConflict, "duplicate_asset", "the fixed asset code already exists")
	ErrDepreciation     = refusal(ErrRejected, "nothing_to_depreciate", "there is no unposted depreciation for the period")
	ErrAssetPeriod      = refusal(ErrRejected, "depreciation_period_open", "the depreciation month must have ended")
	ErrDuplicatePayroll = refusal(ErrConflict, "payroll_already_saved", "the payroll period already has a saved run")
)

func (b *Book) CreatePurchaseOrder(po PurchaseOrder, _ time.Time) (PurchaseOrder, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.createPurchaseOrder(po)
}

func (b *Book) createPurchaseOrder(po PurchaseOrder) (PurchaseOrder, error) {
	if err := room(len(b.sc.orders)); err != nil {
		return PurchaseOrder{}, err
	}
	po.Lines = slices.Clone(po.Lines)
	return po, b.sc.addOrder(po)
}

func (b *Book) ReceivePurchaseOrder(receipt GoodsReceipt, _ time.Time) (GoodsReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.receivePurchaseOrder(receipt)
}

func (b *Book) receivePurchaseOrder(receipt GoodsReceipt) (GoodsReceipt, error) {
	if err := room(len(b.sc.receipts)); err != nil {
		return GoodsReceipt{}, err
	}
	if slices.ContainsFunc(b.sc.receipts, func(g GoodsReceipt) bool { return g.No == receipt.No }) {
		return GoodsReceipt{}, ErrDuplicateReceipt
	}
	if err := room(len(b.sc.lots) + len(receipt.Lines) - 1); err != nil {
		return GoodsReceipt{}, err
	}
	receipt.Lines = slices.Clone(receipt.Lines)
	return receipt, b.sc.receive(receipt)
}

type AssetDepreciationRequest struct {
	Code   string `json:"asset_code"`
	Period string `json:"period"`
}

type AssetDepreciationPosting struct {
	Code     string `json:"asset_code"`
	Period   string `json:"period"`
	EntryRef string `json:"entry_ref"`
	Amount   int64  `json:"amount_satang"`
}

// A capitalisation entry records the acquisition against accounts payable.
func (b *Book) RegisterFixedAsset(asset FixedAsset, now time.Time) (FixedAsset, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := asset.validate(); err != nil {
		return FixedAsset{}, err
	}
	if offset := accumulatedDepreciationAccount(asset.Account); offset == "" || asset.AcquiredOn > BusinessDate(now) {
		return FixedAsset{}, ErrBadAsset
	}
	if slices.ContainsFunc(b.acc.assets, func(f FixedAsset) bool { return f.Code == asset.Code }) {
		return FixedAsset{}, ErrDuplicateAsset
	}
	if err := room(len(b.acc.assets)); err != nil {
		return FixedAsset{}, err
	}
	_, err := b.acc.post(asset.AcquiredOn, "Capitalise "+asset.Code, []JournalLine{
		{Account: asset.Account, DebitSatang: asset.CostSatang},
		{Account: "2110", CreditSatang: asset.CostSatang},
	}, "", now)
	if err != nil {
		return FixedAsset{}, err
	}
	b.acc.assets = append(b.acc.assets, asset)
	return asset, nil
}

func accumulatedDepreciationAccount(asset string) string {
	switch asset {
	case "1210":
		return "1211"
	case "1220":
		return "1221"
	case "1230":
		return "1231"
	default:
		return ""
	}
}

func (a *accounting) postedDepreciation(asset FixedAsset) int64 {
	total := a.initialDepreciation[asset.Code]
	for _, p := range a.depreciationPostings[asset.Code] {
		if a.entries[a.byID[p.EntryRef]].ReversedBy == "" {
			total += p.Amount
		}
	}
	return total
}

func (b *Book) PostAssetDepreciation(req AssetDepreciationRequest, now time.Time) (AssetDepreciationPosting, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	end, err := periodEnd(req.Period)
	if err != nil {
		return AssetDepreciationPosting{}, err
	}
	if end >= BusinessDate(now) {
		return AssetDepreciationPosting{}, ErrAssetPeriod
	}
	i := slices.IndexFunc(b.acc.assets, func(asset FixedAsset) bool { return asset.Code == req.Code })
	if i < 0 {
		return AssetDepreciationPosting{}, ErrBadAsset
	}
	asset := b.acc.assets[i]
	offset := accumulatedDepreciationAccount(asset.Account)
	amount := asset.Depreciation(end).AccumulatedSatang - b.acc.postedDepreciation(asset)
	if offset == "" || amount <= 0 {
		return AssetDepreciationPosting{}, ErrDepreciation
	}
	entry, err := b.acc.post(end, "Depreciation "+asset.Code+" "+req.Period, []JournalLine{
		{Account: acctDepreciation, DebitSatang: amount}, {Account: offset, CreditSatang: amount},
	}, "", now)
	if err != nil {
		return AssetDepreciationPosting{}, err
	}
	posting := AssetDepreciationPosting{Code: asset.Code, Period: req.Period, EntryRef: entry.ID, Amount: amount}
	b.acc.depreciationPostings[asset.Code] = append(b.acc.depreciationPostings[asset.Code], posting)
	return posting, nil
}

func (b *Book) SavePayroll(req PayrollRequest, _ time.Time) (PayrollRun, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.savePayroll(req)
}

func (b *Book) savePayroll(req PayrollRequest) (PayrollRun, error) {
	if slices.ContainsFunc(b.hr.savedPayroll, func(run PayrollRun) bool { return run.Period == req.Period }) {
		return PayrollRun{}, ErrDuplicatePayroll
	}
	if err := room(len(b.hr.savedPayroll)); err != nil {
		return PayrollRun{}, err
	}
	run, err := CalculatePayroll(req)
	if err != nil {
		return PayrollRun{}, err
	}
	for _, line := range req.Lines {
		if !slices.ContainsFunc(b.hr.employees, func(employee Employee) bool { return employee.ID == line.EmployeeRef }) {
			return PayrollRun{}, ErrUnknownEmployee
		}
	}
	b.hr.savedPayroll = append(b.hr.savedPayroll, run)
	return run, nil
}
