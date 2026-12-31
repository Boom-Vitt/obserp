package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// Commander ruling 2026-12-07 (20261231094300): /inventory on PostgreSQL lists stock on hand per product and
// warehouse, not the product's reorder minimum and home branch; a row follows its warehouse's branch, and a warehouse
// with no branch is for staff not bound to a branch only (owner answer of 2026-12-11 on item 266, reading B;
// 20261231099500, reversing 20261231099100).
func TestInventoryOnHandNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/inventory_on_hand.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'invoh%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	env := *tdb.env
	env.Hospital = "1"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{Env: &env, CookieMasterKey: testDaemonKey(95)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	org := "c0943000-0000-4000-8000-000000000001"
	users := map[string]int{"owner": 10, "warehouse": 11, "member": 12, "nostock": 13, "otherbranch": 14, "drugstore": 15}
	cookies := map[string]*http.Cookie{}
	for who, n := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("invoh%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		if cookies[who] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[who] == nil {
			t.Fatalf("login %s returned %d", who, res.StatusCode)
		}
	}
	type row struct {
		SKU           string  `json:"sku"`
		Warehouse     string  `json:"warehouse_code"`
		WarehouseName string  `json:"warehouse_name"`
		OnHand        float64 `json:"qty_on_hand"`
		UnderReorder  bool    `json:"under_reorder"`
		NearExpiry    bool    `json:"near_expiry"`
		Expired       bool    `json:"expired"`
	}
	list := func(who string) (int, map[string]row, string) {
		t.Helper()
		r := httptest.NewRequest("GET", server.URL+"/api/v2/ops/inventory", nil)
		r.RequestURI = ""
		r.AddCookie(cookies[who])
		r.AddCookie(&http.Cookie{Name: "active_org", Value: org})
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(readAllClose(t, res))
		var body struct{ Items []row }
		_ = json.Unmarshal([]byte(raw), &body)
		out := map[string]row{}
		for _, it := range body.Items {
			out[it.SKU+"@"+it.Warehouse] = it
		}
		return res.StatusCode, out, raw
	}

	// The owner sees every row under the field names the page and the 3D figure read: on hand (not the product's 999
	// reorder minimum), the warehouse, under its own reorder rule, near-expiry and expired lots. The page carries no
	// lot numbers.
	code, rows, raw := list("owner")
	if code != 200 || len(rows) != 3 || strings.Contains(raw, "LOT-") {
		t.Fatalf("owner inventory = %d %s", code, raw)
	}
	if got := rows["P1@W1"]; got.OnHand != 7 || got.WarehouseName != "North store" || !got.UnderReorder || !got.NearExpiry || got.Expired {
		t.Fatalf("P1 in W1 = %+v (%s)", got, raw)
	}
	if got := rows["P1@W2"]; got.OnHand != 40 || got.UnderReorder || got.NearExpiry || !got.Expired {
		t.Fatalf("P1 in W2 = %+v (%s)", got, raw)
	}
	if got, ok := rows["P2@W3"]; !ok || got.OnHand != 3 || got.UnderReorder || got.NearExpiry || got.Expired {
		t.Fatalf("P2 in the no-branch warehouse = %+v (%s)", got, raw)
	}

	// A warehouse role bound to 00001 sees the stock in the 00001 warehouse, though P1's home branch is 00002, and never
	// the 00002 warehouse or the one with no branch (owner answer of 2026-12-11 on item 266).
	if code, rows, raw = list("warehouse"); code != 200 || len(rows) != 1 || rows["P1@W1"].OnHand != 7 {
		t.Fatalf("branch-bound warehouse inventory = %d %s", code, raw)
	}
	// A plain member sees nothing: today's unbound member stock grant is not organisation-wide, so no branch matches
	// and the no-branch warehouse is the owner's and admin's (200, empty); once #999 withdraws that grant, 403.
	if code, rows, raw = list("member"); !(code == 200 && len(rows) == 0) && code != 403 {
		t.Fatalf("plain member inventory = %d %s", code, raw)
	}
	// A caller with no stock grant sees nothing: refused, or an empty list.
	if code, rows, raw = list("nostock"); !(code == 200 && len(rows) == 0) && code != 403 {
		t.Fatalf("no-stock caller inventory = %d %s", code, raw)
	}

	// Lot numbers (commander ruling 2026-12-08) reach only a caller with stock rights on that warehouse, through the
	// store path the AI tools read: expiring lots with stock (expired ones included, not the empty or far lot).
	// The PostgreSQL resolver reads the session the server put in the request context, so capture the actor from a
	// real request through the server (authorizeBusiness resolves before any permission check).
	actorFor := func(who string) (context.Context, erpwire.Actor) {
		t.Helper()
		orig := rt.actorResolver
		var actx context.Context
		var actor erpwire.Actor
		rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
			c, a, err := orig(r)
			if err == nil {
				actx, actor = context.WithoutCancel(c), a
			}
			return c, a, err
		}
		res := doSameOriginReq(t, server.Client(), "GET", server.URL, "/api/v2/hospital/overview", nil, cookies[who])
		readAllClose(t, res)
		rt.actorResolver = orig
		if actor.UserID() == "" {
			t.Fatalf("no actor for %s (%d)", who, res.StatusCode)
		}
		return actx, actor
	}
	lots := func(who string) string {
		t.Helper()
		ctx, actor := actorFor(who)
		got, _ := rt.readOrgToolRows(ctx, actor, "inventory_items", []string{"sku", "warehouse_code", "expiring_lots"}, 50)
		out, _ := json.Marshal(got)
		return string(out)
	}
	if got := lots("owner"); !strings.Contains(got, "LOT-NEAR") || !strings.Contains(got, "LOT-OLD") || strings.Contains(got, "LOT-FAR") || strings.Contains(got, "LOT-EMPTY") {
		t.Fatalf("owner expiring lots = %s", got)
	}
	if got := lots("warehouse"); !strings.Contains(got, "LOT-NEAR") || strings.Contains(got, "LOT-OLD") {
		t.Fatalf("00001 warehouse role expiring lots = %s", got)
	}
	// A plain staff caller gets no lot number through the store path or through the AI stock tool.
	if got := lots("member"); strings.Contains(got, "LOT-") {
		t.Fatalf("plain member expiring lots = %s", got)
	}
	var tracker agent.TaintTracker
	// The tool may name lots to a stock holder (the owner); never to a caller without stock rights.
	for _, who := range []string{"member", "nostock"} {
		ctx, actor := actorFor(who)
		out, _, _, _ := rt.executeAgentTool(ctx, nil, actor, &tracker, nil, time.Now(), "list_inventory_products", `{}`)
		if strings.Contains(out, "LOT-") {
			t.Fatalf("%s inventory tool carries a lot number: %s", who, out)
		}
	}

	get := func(who, path string) (int, string) {
		t.Helper()
		res := doSameOriginReq(t, server.Client(), "GET", server.URL, path, nil, cookies[who])
		return res.StatusCode, string(readAllClose(t, res))
	}
	// Part 2: the recall trace reads the real lot and its moves (receipts and issues by date and quantity) under the
	// same stock rights, with no document note; an unknown lot, or a lot in a warehouse the caller has no stock
	// rights on, is not found.
	for _, who := range []string{"owner", "warehouse"} {
		code, raw := get(who, "/api/v2/erp/supply/recall?lot=LOT-NEAR")
		var trace struct {
			Source string `json:"source"`
			Lots   []struct {
				SKU           string  `json:"sku"`
				WarehouseCode string  `json:"warehouse_code"`
				Quantity      float64 `json:"quantity"`
				Moves         []struct {
					MovedAt  string  `json:"moved_at"`
					Kind     string  `json:"kind"`
					Quantity float64 `json:"quantity"`
				}
			}
		}
		_ = json.Unmarshal([]byte(raw), &trace)
		if code != 200 || trace.Source != "stock" || len(trace.Lots) != 1 || trace.Lots[0].SKU != "P1" ||
			trace.Lots[0].WarehouseCode != "W1" || trace.Lots[0].Quantity != 2 || len(trace.Lots[0].Moves) != 2 ||
			trace.Lots[0].Moves[0].Kind != "receipt" || trace.Lots[0].Moves[0].Quantity != 5 ||
			trace.Lots[0].Moves[1].Kind != "delivery" || trace.Lots[0].Moves[1].Quantity != 3 ||
			!strings.HasPrefix(trace.Lots[0].Moves[0].MovedAt, "2026-11-01T02:00:00") || strings.Contains(raw, "HN-PATIENT") {
			t.Fatalf("%s recall LOT-NEAR = %d %s", who, code, raw)
		}
	}
	// On PostgreSQL a lot number the stock tables do not hold is unknown, a demo book's sample lot (INS-2607) included.
	for _, lot := range []string{"LOT-NOPE", "INS-2607"} {
		if code, raw := get("owner", "/api/v2/erp/supply/recall?lot="+lot); code != 404 || strings.Contains(raw, "supplier") {
			t.Fatalf("recall %s = %d %s", lot, code, raw)
		}
	}
	if code, raw := get("warehouse", "/api/v2/erp/supply/recall?lot=LOT-OLD"); code != 404 {
		t.Fatalf("00001 warehouse role recall of a 00002 lot = %d %s", code, raw)
	}
	for _, who := range []string{"member", "nostock"} {
		if code, raw := get(who, "/api/v2/erp/supply/recall?lot=LOT-NEAR"); (code != 404 && code != 403) || strings.Contains(raw, "LOT-NEAR") {
			t.Fatalf("%s recall LOT-NEAR = %d %s", who, code, raw)
		}
	}

	// The ERP stock panel and the hospital pharmacy panel read the same directory rows: all three for the owner,
	// the 00001 row for the warehouse role.
	onHand := func(who string) []stockRow {
		t.Helper()
		code, raw := get(who, "/api/v2/erp/overview")
		var ov struct {
			SupplyChain struct {
				OnHand []stockRow `json:"on_hand"`
			} `json:"supply_chain"`
		}
		t.Logf("%s: erp overview %d", who, code)
		if code == 403 {
			return nil // no ERP module at all: no overview, so no stock rows
		}
		if err := json.Unmarshal([]byte(raw), &ov); err != nil || code != 200 {
			t.Fatalf("%s erp overview = %d %s", who, code, raw)
		}
		return ov.SupplyChain.OnHand
	}
	// The overview is opened by many roles; without stock rights on a warehouse a caller gets no row for it: no
	// quantity, no flag, no lot date. Plain staff get none, nor does a stock role bound to a branch with no warehouse:
	// the no-branch W3 is not its branch (owner answer of 2026-12-11 on item 266).
	for _, who := range []string{"member", "nostock", "otherbranch"} {
		if got := onHand(who); len(got) != 0 {
			t.Fatalf("%s on hand = %+v", who, got)
		}
		code, raw := get(who, "/api/v2/hospital/overview")
		var hx struct {
			Pharmacy *struct {
				Lots         int               `json:"lots"`
				StockLevels  []json.RawMessage `json:"stock_levels"`
				ExpiryAlerts []json.RawMessage `json:"expiry_alerts"`
			} `json:"pharmacy"`
		}
		_ = json.Unmarshal([]byte(raw), &hx)
		if p := hx.Pharmacy; code == 200 && p != nil && (p.Lots != 0 || len(p.StockLevels) > map[bool]int{true: 1}[who == "otherbranch"] || len(p.ExpiryAlerts) != 0) {
			t.Fatalf("%s pharmacy = %s", who, raw)
		}
		t.Logf("%s: hospital overview %d, pharmacy shown %v", who, code, hx.Pharmacy != nil)
		if code, raw := get(who, "/api/v2/erp/supply/recall?lot=LOT-NEAR"); (code != 404 && code != 403) || strings.Contains(raw, "LOT-NEAR") {
			t.Fatalf("%s recall LOT-NEAR = %d %s", who, code, raw)
		}
	}
	if got := onHand("owner"); len(got) != 3 {
		t.Fatalf("owner on hand = %+v", got)
	}
	// Stock value is cost (value / quantity), so it reaches only finance or purchasing: the owner and the warehouse
	// role (purchases access) get it; a drug_store role with stock rights on 00001 gets the row without the field.
	for who, want := range map[string]bool{"owner": true, "warehouse": true, "drugstore": false} {
		code, raw := get(who, "/api/v2/erp/overview")
		if code != 200 || strings.Contains(raw, `"warehouse_code":"W1"`) != true || strings.Contains(raw, `"value_satang":7000`) != want ||
			(!want && strings.Contains(raw, `"value_satang"`)) {
			t.Fatalf("%s overview stock value (want %v) = %d %s", who, want, code, raw)
		}
		if code, raw := get(who, "/api/v2/hospital/overview"); code == 200 && !want && strings.Contains(raw, `"value_satang"`) {
			t.Fatalf("%s pharmacy carries stock value: %s", who, raw)
		}
		ctx, actor := actorFor(who)
		out, _, _, _ := rt.executeAgentTool(ctx, nil, actor, &tracker, nil, time.Now(), "get_erp_suite_overview", `{}`)
		if strings.Contains(out, "stock_value_") != want {
			t.Fatalf("%s erp overview tool stock value (want %v) = %s", who, want, out)
		}
	}
	// The 00001 role sees W1 only: never the 00002 W2 nor the no-branch W3 (owner answer of 2026-12-11 on item 266).
	if got := onHand("warehouse"); len(got) != 1 || got[0].WarehouseCode != "W1" || got[0].QtyOnHand != 7 || got[0].ReorderMin != 10 || got[0].LotsInStock != 2 ||
		len(got[0].ExpiringLots) != 1 || got[0].ExpiringLots[0].LotNumber != "LOT-NEAR" {
		t.Fatalf("warehouse on hand = %+v", got)
	}
	code, raw = get("owner", "/api/v2/hospital/overview")
	var hx struct {
		Pharmacy struct {
			RealStock   bool `json:"real_stock"`
			Lots        int  `json:"lots"`
			StockLevels []struct {
				DrugCode string `json:"drug_code"`
				QtyBase  int64  `json:"qty_base"`
			} `json:"stock_levels"`
			ExpiryAlerts []struct {
				LotNo   string `json:"lot_no"`
				Expired bool   `json:"expired"`
			} `json:"expiry_alerts"`
		} `json:"pharmacy"`
	}
	_ = json.Unmarshal([]byte(raw), &hx)
	if p := hx.Pharmacy; code != 200 || !p.RealStock || p.Lots != 3 || len(p.StockLevels) != 2 || p.StockLevels[0].DrugCode != "P1" || p.StockLevels[0].QtyBase != 47 ||
		len(p.ExpiryAlerts) != 2 || p.ExpiryAlerts[0].LotNo != "LOT-OLD" || !p.ExpiryAlerts[0].Expired {
		t.Fatalf("owner pharmacy = %d %s", code, raw)
	}
	// The AI overview tool gets counts and flagged rows, and never a lot number.
	for _, who := range []string{"owner", "member", "nostock", "otherbranch"} {
		ctx, actor := actorFor(who)
		out, _, _, _ := rt.executeAgentTool(ctx, nil, actor, &tracker, nil, time.Now(), "get_erp_suite_overview", `{}`)
		// Only flagged rows are listed: P1 (W1, W2); W3's P2 is unflagged, and otherbranch holds no stock.
		if strings.Contains(out, "LOT-") || strings.Contains(out, `"sku":"P`) != (who == "owner") ||
			(who == "owner" && !strings.Contains(out, `"on_hand_rows_count":3`)) {
			t.Fatalf("%s erp overview tool = %s", who, out)
		}
	}
}
