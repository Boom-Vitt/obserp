package main

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/hospital"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// stockRow is one product in one warehouse from the inventory directory (erp_inventory_item_directory).
type stockRow struct {
	SKU           string  `json:"sku"`
	Name          string  `json:"name"`
	WarehouseCode string  `json:"warehouse_code"`
	WarehouseName string  `json:"warehouse_name"`
	QtyOnHand     float64 `json:"qty_on_hand"`
	Unit          string  `json:"unit"`
	ValueSatang   *int64  `json:"value_satang,omitempty"` // nil unless the caller may see stock cost
	LotsInStock   int     `json:"lots_in_stock"`
	ReorderMin    float64 `json:"reorder_min"`
	UnderReorder  bool    `json:"under_reorder"`
	NearExpiry    bool    `json:"near_expiry"`
	Expired       bool    `json:"expired"`
	ExpiringLots  []struct {
		LotNumber  string  `json:"lot_number"`
		ExpiryDate string  `json:"expiry_date"`
		Quantity   float64 `json:"quantity"`
		Expired    bool    `json:"expired"`
	} `json:"expiring_lots"`
}

var stockRowCols = []string{"sku", "name", "warehouse_code", "warehouse_name", "qty_on_hand", "unit", "value_satang",
	"lots_in_stock", "reorder_min", "under_reorder", "near_expiry", "expired", "expiring_lots"}

// stockOnHand reads the organisation's own stock through the inventory directory, so the caller sees exactly the
// warehouses and lots their stock rights allow. Without a PostgreSQL store there is no real stock: ok is false.
func (rt *daemonRuntime) stockOnHand(ctx context.Context, actor erpwire.Actor) (rows []stockRow, ok bool, err error) {
	if rt == nil || rt.appPool == nil || rt.erpStore == nil {
		return nil, false, nil
	}
	var raw []erpwire.Row
	err = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		// shortcut: the first 500 product-warehouse rows; page once an organisation stocks more.
		sel, err := tx.Select(ctx, rpcutil.OrgSelect("inventory_items", stockRowCols, actor, nil, nil, 500, 0, false))
		if err != nil {
			return err
		}
		raw = sel.Rows
		return nil
	})
	if err != nil {
		return nil, true, err
	}
	b, err := json.Marshal(raw)
	if err == nil {
		err = json.Unmarshal(b, &rows)
	}
	if !canSeeStockValue(actor, rt.now()) {
		for i := range rows {
			rows[i].ValueSatang = nil
		}
	}
	return rows, true, err
}

// canSeeStockValue: stock value divided by quantity is the cost, and cost goes only to finance or purchasing
// (commander ruling 2026-12-08). Stock roles see quantities, flags and lots.
func canSeeStockValue(actor erpwire.Actor, now time.Time) bool {
	return actor.AuthorizeModule("finance", "access", now) == nil || actor.AuthorizeModule("purchases", "access", now) == nil
}

// stockSummary is the AI tool's view: counts and the flagged rows, with no lot numbers.
func stockSummary(rows []stockRow) map[string]any {
	var value *int64
	var lots, under, near, expired int
	warehouses := map[string]bool{}
	flagged := []map[string]any{}
	for _, r := range rows {
		if r.ValueSatang != nil {
			value = addSatang(value, *r.ValueSatang)
		}
		lots += r.LotsInStock
		warehouses[r.WarehouseCode] = true
		if r.UnderReorder {
			under++
		}
		if r.NearExpiry {
			near++
		}
		if r.Expired {
			expired++
		}
		if (r.UnderReorder || r.NearExpiry || r.Expired) && len(flagged) < 10 {
			flagged = append(flagged, map[string]any{"sku": r.SKU, "name": r.Name, "warehouse_code": r.WarehouseCode,
				"qty_on_hand": r.QtyOnHand, "unit": r.Unit, "reorder_min": r.ReorderMin, "under_reorder": r.UnderReorder, "near_expiry": r.NearExpiry, "expired": r.Expired})
		}
	}
	out := map[string]any{"on_hand_rows_count": len(rows), "stock_warehouses_count": len(warehouses),
		"lots_in_stock_count": lots, "under_reorder_count": under, "near_expiry_count": near, "expired_count": expired, "flagged": flagged}
	if value != nil {
		out["stock_value_satang"] = *value
	}
	return out
}

func addSatang(total *int64, v int64) *int64 {
	if total == nil {
		return &v
	}
	sum := *total + v
	return &sum
}

// pharmacyFromStock builds the hospital pharmacy panel from real stock: one level per drug code across the
// caller's warehouses, and an expiry alert for each lot within 90 days.
func pharmacyFromStock(rows []stockRow, now time.Time) hospital.PharmacySummary {
	out := hospital.PharmacySummary{StockLevels: []hospital.StockLevel{}, ExpiryAlerts: []hospital.ExpiryAlert{},
		Recalls: []hospital.RecallNotice{}, ColdChainAlerts: []hospital.ColdChainAlert{}, RealStock: true}
	today, _ := time.Parse(time.DateOnly, hospital.BusinessDate(now))
	levels := map[string]*hospital.StockLevel{}
	for _, r := range rows {
		out.Lots += r.LotsInStock
		// shortcut: whole base units; a drug stocked in fractions would need StockLevel to carry decimals.
		qty := int64(math.Round(r.QtyOnHand))
		l := levels[r.SKU]
		if l == nil {
			l = &hospital.StockLevel{DrugCode: r.SKU, Name: r.Name, PackUnit: r.Unit, BaseUnit: r.Unit, BasePerPack: 1}
			levels[r.SKU] = l
		}
		l.QtyBase += qty
		l.Packs += qty
		if r.ValueSatang != nil {
			l.ValueSatang = addSatang(l.ValueSatang, *r.ValueSatang)
		}
		for _, lot := range r.ExpiringLots {
			expiry, err := time.Parse(time.DateOnly, lot.ExpiryDate)
			if err != nil {
				continue
			}
			days := int(expiry.Sub(today).Hours() / 24)
			out.ExpiryAlerts = append(out.ExpiryAlerts, hospital.ExpiryAlert{LotNo: lot.LotNumber, DrugCode: r.SKU,
				Location: r.WarehouseCode, Expiry: lot.ExpiryDate, DaysLeft: days, QtyBase: int64(math.Round(lot.Quantity)),
				Expired: days < 0, Status: hospital.LotAvailable})
		}
	}
	for _, l := range levels {
		out.StockLevels = append(out.StockLevels, *l)
	}
	sort.Slice(out.StockLevels, func(i, j int) bool { return out.StockLevels[i].DrugCode < out.StockLevels[j].DrugCode })
	sort.SliceStable(out.ExpiryAlerts, func(i, j int) bool { return out.ExpiryAlerts[i].DaysLeft < out.ExpiryAlerts[j].DaysLeft })
	return out
}
