package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestAIToolsSkipArchivedRowsAndUseThaiStatusLabels(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{BlankStore: true})
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, erpwire.RoleGrant{
		RoleKey:     string(erpwire.Owner),
		Permissions: strings.Fields("finance:access quotes:access expenses:access inventory:access deals:access pos:access products:access hr:access appointments:access"),
	})

	rt.memERP.mu.Lock()
	rt.memERP.tables["expenses"] = []erpwire.Row{
		{"id": "exp-1", "org_id": fixtureOrgID, "claim_no": "EXP-LIVE-1", "category": "travel", "status": "draft", "subtotal_satang": int64(150000), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(150000), "archived_at": nil},
		{"id": "exp-2", "org_id": fixtureOrgID, "claim_no": "EXP-LIVE-2", "category": "supplies", "status": "submitted", "subtotal_satang": int64(250000), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(250000), "archived_at": nil},
		{"id": "exp-3", "org_id": fixtureOrgID, "claim_no": "EXP-LIVE-3", "category": "utilities", "status": "approved", "subtotal_satang": int64(350000), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(350000)},
		{"id": "exp-4", "org_id": fixtureOrgID, "claim_no": "EXP-ARCH-1", "category": "travel", "status": "draft", "subtotal_satang": int64(900000), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(900000), "archived_at": "2026-12-06T12:00:00Z"},
		{"id": "exp-5", "org_id": fixtureOrgID, "claim_no": "EXP-ARCH-2", "category": "travel", "status": "submitted", "subtotal_satang": int64(950000), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(950000), "archived_at": "2026-12-06T13:00:00Z"},
	}
	rt.memERP.tables["products"] = []erpwire.Row{
		{"id": "prod-1", "org_id": fixtureOrgID, "sku": "SKU-ACT-1", "name": "Active Syringe", "unit_price_satang": int64(10000), "unit": "box", "active": true},
		{"id": "prod-2", "org_id": fixtureOrgID, "sku": "SKU-ACT-2", "name": "Active Gauze", "unit_price_satang": int64(20000), "unit": "pack", "active": true},
		{"id": "prod-3", "org_id": fixtureOrgID, "sku": "SKU-ARCH-9", "name": "Archived Mask", "unit_price_satang": int64(99000), "unit": "box", "active": false},
	}
	rt.memERP.tables["invoices"] = []erpwire.Row{
		{"id": "inv-1", "org_id": fixtureOrgID, "doc_no": "INV-1", "client_name": "Clinic A", "status": "paid", "subtotal_satang": int64(100000), "vat_satang": int64(0), "wht_satang": int64(0), "total_satang": int64(100000), "net_satang": int64(100000)},
		{"id": "inv-2", "org_id": fixtureOrgID, "doc_no": "INV-2", "client_name": "Clinic B", "status": "unpaid", "subtotal_satang": int64(50000), "vat_satang": int64(0), "wht_satang": int64(0), "total_satang": int64(50000), "net_satang": int64(50000)},
	}
	rt.memERP.tables["quotes"] = []erpwire.Row{
		{"id": "qt-1", "org_id": fixtureOrgID, "quote_no": "QT-1", "status": "sent", "total_satang": int64(120000)},
	}
	rt.memERP.tables["deals"] = []erpwire.Row{
		{"id": "deal-1", "org_id": fixtureOrgID, "title": "Deal Alpha", "stage": "proposal", "value_satang": int64(300000), "owner_name": "Somchai"},
		{"id": "deal-2", "org_id": fixtureOrgID, "title": "Deal Beta", "stage": "won", "value_satang": int64(400000), "owner_name": "Suda"},
	}
	rt.memERP.tables["telesale_calls"] = []erpwire.Row{
		{"id": "call-1", "org_id": fixtureOrgID, "lead_name": "Lead A", "outcome": "answered", "duration_sec": 45},
	}
	rt.memERP.tables["pos_orders"] = []erpwire.Row{
		{"id": "pos-1", "org_id": fixtureOrgID, "receipt_no": "POS-1", "total_satang": int64(25000), "payment_method": "promptpay", "status": "settled"},
	}
	rt.memERP.tables["appointments"] = []erpwire.Row{
		{"id": "appt-1", "org_id": fixtureOrgID, "client_name": "Client A", "scheduled_at": "2026-12-08T10:00:00Z", "branch_name": "HQ", "status": "scheduled"},
	}
	rt.memERP.mu.Unlock()

	var tracker agent.TaintTracker
	now := time.Now()

	expRaw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "list_expenses", `{}`)
	if !ok {
		t.Fatalf("list_expenses failed: %s", expRaw)
	}
	var expPayload struct {
		StatusFilter string           `json:"status_filter"`
		Total        int64            `json:"total"`
		Count        int              `json:"count"`
		Items        []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(expRaw), &expPayload); err != nil {
		t.Fatalf("decode list_expenses: %v (%s)", err, expRaw)
	}
	if expPayload.Total != 3 || expPayload.Count != 3 || len(expPayload.Items) != 3 {
		t.Fatalf("list_expenses expected total=3 count=3, got total=%d count=%d items=%d (%s)",
			expPayload.Total, expPayload.Count, len(expPayload.Items), expRaw)
	}
	if expPayload.StatusFilter != "all" {
		t.Fatalf("list_expenses status_filter = %q, want all", expPayload.StatusFilter)
	}
	if strings.Contains(expRaw, "EXP-ARCH-") || strings.Contains(expRaw, `"draft"`) || strings.Contains(expRaw, `"submitted"`) || strings.Contains(expRaw, `"approved"`) {
		t.Fatalf("list_expenses leaked archived row or raw English status: %s", expRaw)
	}
	for _, want := range []string{"EXP-LIVE-1", "EXP-LIVE-2", "EXP-LIVE-3", "ร่าง", "ส่งแล้ว", "อนุมัติแล้ว"} {
		if !strings.Contains(expRaw, want) {
			t.Fatalf("list_expenses missing %q in %s", want, expRaw)
		}
	}

	expPendingRaw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "list_expenses", `{"status":"pending"}`)
	if !ok {
		t.Fatalf("list_expenses pending failed: %s", expPendingRaw)
	}
	var pendingPayload struct {
		StatusFilter string           `json:"status_filter"`
		Count        int              `json:"count"`
		Items        []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(expPendingRaw), &pendingPayload); err != nil {
		t.Fatalf("decode pending list_expenses: %v", err)
	}
	if pendingPayload.Count != 2 || pendingPayload.StatusFilter != "pending" {
		t.Fatalf("list_expenses pending got filter=%q count=%d (%s)", pendingPayload.StatusFilter, pendingPayload.Count, expPendingRaw)
	}
	if strings.Contains(expPendingRaw, "EXP-ARCH-") || strings.Contains(expPendingRaw, "EXP-LIVE-3") {
		t.Fatalf("list_expenses pending included archived or approved row: %s", expPendingRaw)
	}

	invProdRaw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "list_inventory_products", `{}`)
	if !ok {
		t.Fatalf("list_inventory_products failed: %s", invProdRaw)
	}
	var invProdPayload struct {
		Products []map[string]any `json:"products"`
	}
	if err := json.Unmarshal([]byte(invProdRaw), &invProdPayload); err != nil {
		t.Fatalf("decode list_inventory_products: %v", err)
	}
	if len(invProdPayload.Products) != 2 || strings.Contains(invProdRaw, "SKU-ARCH-9") {
		t.Fatalf("list_inventory_products must skip archived product: %s", invProdRaw)
	}

	ctxRaw, err := json.Marshal(rt.collectAssistantERPContext(t.Context(), owner))
	if err != nil {
		t.Fatal(err)
	}
	ctxText := string(ctxRaw)
	var ctxPayload struct {
		Products struct {
			Total int64 `json:"total"`
		} `json:"products"`
	}
	if err := json.Unmarshal(ctxRaw, &ctxPayload); err != nil {
		t.Fatalf("decode collectAssistantERPContext: %v", err)
	}
	if ctxPayload.Products.Total != 2 || strings.Contains(ctxText, "SKU-ARCH-9") {
		t.Fatalf("collectAssistantERPContext must exclude archived products: %s", ctxText)
	}
	for _, want := range []string{"เสนอราคา", "ปิดการขายได้", "ชำระแล้ว", "ยังไม่ชำระ", "ส่งแล้ว"} {
		if !strings.Contains(ctxText, want) {
			t.Fatalf("collectAssistantERPContext missing Thai code %q in %s", want, ctxText)
		}
	}

	finRaw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "get_finance_overview", `{}`)
	// pending_claims (payable_baht) counts payment claims, which this fixture has none of; waiting expense claims are
	// pending_expense_claims, submitted and unarchived only (merge decision 20261231099000): EXP-LIVE-2, not EXP-ARCH-2.
	if !ok || !strings.Contains(finRaw, `"payable_baht":"0.00"`) || !strings.Contains(finRaw, `"pending_expense_claims_baht":"2,500.00"`) {
		t.Fatalf("get_finance_overview must exclude archived expense claims from pending_expense_claims: ok=%v res=%s", ok, finRaw)
	}

	invsRaw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "list_invoices", `{}`)
	if !ok || !strings.Contains(invsRaw, `"ชำระแล้ว"`) || !strings.Contains(invsRaw, `"ยังไม่ชำระ"`) || !strings.Contains(invsRaw, `"status_filter":"all"`) {
		t.Fatalf("list_invoices missing Thai statuses: ok=%v res=%s", ok, invsRaw)
	}

	salesRaw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "observe_sales_team", `{}`)
	if !ok || !strings.Contains(salesRaw, `"เสนอราคา"`) || !strings.Contains(salesRaw, `"ปิดการขายได้"`) || !strings.Contains(salesRaw, `"รับสาย"`) {
		t.Fatalf("observe_sales_team missing Thai stage/outcome: ok=%v res=%s", ok, salesRaw)
	}

	teamRaw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "list_team_activity", `{}`)
	if !ok || !strings.Contains(teamRaw, `"ชำระครบแล้ว"`) || !strings.Contains(teamRaw, `"พร้อมเพย์"`) || !strings.Contains(teamRaw, `"นัดแล้ว"`) {
		t.Fatalf("list_team_activity missing Thai status/payment_method: ok=%v res=%s", ok, teamRaw)
	}
}

func TestAIToolsPassArchivedPredicatesThroughPGCompat(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	rec := &recordingStore{}
	rt := &daemonRuntime{erpStore: newPGCompatStore(rec)}

	rec.selectRows = []erpwire.Row{{"id": "1", "org_id": fixtureOrgID, "claim_no": "EXP-1", "status": "draft"}}
	if _, _ = rt.readOrgToolRows(t.Context(), actor, "expenses", []string{"id", "status"}, 15); rec.lastSelect.Table != "expense_claims" ||
		!slices.Contains(rec.lastSelect.Where, erpwire.Predicate{Column: "archived_at", Op: erpwire.Is, Value: nil}) {
		t.Fatalf("expenses read did not pass archived_at IS NULL to expense_claims: %+v", rec.lastSelect)
	}

	rec.selectRows = []erpwire.Row{{"id": "2", "org_id": fixtureOrgID, "sku": "SKU-1"}}
	if _, _ = rt.readOrgToolRows(t.Context(), actor, "products", []string{"id", "sku"}, 15); rec.lastSelect.Table != "products" ||
		!slices.Contains(rec.lastSelect.Where, erpwire.Predicate{Column: "active", Op: erpwire.Is, Value: true}) {
		t.Fatalf("products read did not pass active IS TRUE to products: %+v", rec.lastSelect)
	}

	rec.selectRows = []erpwire.Row{{"id": "3", "org_id": fixtureOrgID, "doc_no": "INV-1", "status": "paid"}}
	if _, _ = rt.readOrgToolRows(t.Context(), actor, "invoices", []string{"id", "status"}, 15); rec.lastSelect.Table != "invoices" || len(rec.lastSelect.Where) != 1 {
		t.Fatalf("invoices read expected only org_id predicate, got %+v", rec.lastSelect)
	}
}
