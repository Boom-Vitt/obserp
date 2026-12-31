package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedRowFFixtureInventory(rt *daemonRuntime, now time.Time) {
	bangkok := time.FixedZone("ICT", 7*3600)
	nearExp := now.In(bangkok).AddDate(0, 0, 18).Format(time.DateOnly)
	if now.Year() == 2026 && now.Month() == 12 && now.Day() == 7 {
		nearExp = "2026-12-25"
	}

	invRows := []erpwire.Row{
		{
			"id": "prod-ceft-1g", "org_id": fixtureOrgID, "sku": "DRG-CEFT-1G",
			"name": "เซฟไตรอะโซน 1 กรัม ชนิดฉีด (ยาสมมติ)", "qty_on_hand": 90,
			"warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": true, "under_reorder": false, "reorder_min": 20,
			"expiring_lots": []map[string]any{
				{"lot_number": "LOT-DRG-06", "expiry_date": nearExp, "quantity": 90, "expired": false},
			},
		},
		{
			"id": "prod-epi-1mg", "org_id": fixtureOrgID, "sku": "DRG-EPI-1MG",
			"name": "อะดรีนาลีน 1 มก./มล. ชนิดฉีดฉุกเฉิน (ยาสมมติ)", "qty_on_hand": 18,
			"warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": false, "under_reorder": true, "reorder_min": 40,
			"expiring_lots": []map[string]any{},
		},
		{
			"id": "prod-mask-n95", "org_id": fixtureOrgID, "sku": "SUP-MASK-N95",
			"name": "หน้ากากกรองอนุภาคทางการแพทย์ N95 (เวชภัณฑ์สมมติ)", "qty_on_hand": 22,
			"warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": false, "under_reorder": true, "reorder_min": 50,
			"expiring_lots": []map[string]any{},
		},
	}
	prodRows := []erpwire.Row{
		{"id": "prod-ceft-1g", "org_id": fixtureOrgID, "sku": "DRG-CEFT-1G", "name": "เซฟไตรอะโซน 1 กรัม ชนิดฉีด (ยาสมมติ)", "unit_price_satang": int64(8500), "unit": "vial"},
		{"id": "prod-epi-1mg", "org_id": fixtureOrgID, "sku": "DRG-EPI-1MG", "name": "อะดรีนาลีน 1 มก./มล. ชนิดฉีดฉุกเฉิน (ยาสมมติ)", "unit_price_satang": int64(4500), "unit": "amp"},
		{"id": "prod-mask-n95", "org_id": fixtureOrgID, "sku": "SUP-MASK-N95", "name": "หน้ากากกรองอนุภาคทางการแพทย์ N95 (เวชภัณฑ์สมมติ)", "unit_price_satang": int64(3500), "unit": "piece"},
	}
	for i := 1; i <= 18; i++ {
		pid := fmt.Sprintf("prod-fill-%02d", i)
		sku := fmt.Sprintf("SUP-FILL-%02d", i)
		name := fmt.Sprintf("เวชภัณฑ์ทั่วไปรายการที่ %02d สำหรับตรวจผู้ป่วยนอก (ชุดข้อมูลสาธิต)", i)
		invRows = append(invRows, erpwire.Row{
			"id": pid, "org_id": fixtureOrgID, "sku": sku, "name": name, "qty_on_hand": 100 + i,
			"warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": false, "under_reorder": false, "reorder_min": 10,
			"expiring_lots": []map[string]any{},
		})
		prodRows = append(prodRows, erpwire.Row{
			"id": pid, "org_id": fixtureOrgID, "sku": sku, "name": name, "unit_price_satang": int64(12000), "unit": "box",
		})
	}

	rt.memERP.mu.Lock()
	defer rt.memERP.mu.Unlock()
	rt.memERP.tables["warehouses"] = []erpwire.Row{
		{"id": "wh-b1", "org_id": fixtureOrgID, "code": "WH-B1", "name": "คลังพัสดุ สาขา 1", "city": "Bangkok", "capacity_pct": 68},
	}
	rt.memERP.tables["inventory_items"] = invRows
	rt.memERP.tables["products"] = prodRows
}

func readRowFSSE(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("POST /api/v2/ai/chat status=%d body=%s", res.StatusCode, string(raw))
	}
	var out strings.Builder
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var ev map[string]any
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "token" {
			s, _ := ev["delta"].(string)
			out.WriteString(s)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read SSE: %v", err)
	}
	return out.String()
}

func TestRowFStockExpiryReorderToolAndChatFlow(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu       sync.Mutex
		offered  []string
		lastTool string
	)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
			return
		case "/v1/chat/completions":
		default:
			http.NotFound(w, r)
			return
		}
		var req struct {
			Messages []map[string]any `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		offered = nil
		for _, tool := range req.Tools {
			offered = append(offered, tool.Function.Name)
		}
		var userMsg, toolMsg string
		for _, m := range req.Messages {
			content, _ := m["content"].(string)
			switch m["role"] {
			case "user":
				userMsg = content
			case "tool":
				toolMsg = content
			}
		}
		if toolMsg != "" {
			lastTool = toolMsg
		}
		canStock := slices.Contains(offered, "list_inventory_products")
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(userMsg, "ใกล้หมดอายุ") && canStock && toolMsg == "" {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_stock","type":"function","function":{"name":"list_inventory_products","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		var reply string
		if strings.Contains(userMsg, "ใกล้หมดอายุ") && toolMsg != "" {
			var parsed struct {
				NearExpiry []struct {
					Lot    string `json:"lot_number"`
					Name   string `json:"name"`
					Expiry string `json:"expiry_date"`
					Qty    int64  `json:"quantity"`
				} `json:"near_expiry_lots"`
				UnderReorder []struct {
					Name string `json:"name"`
					Qty  int64  `json:"qty_on_hand"`
					Min  int64  `json:"reorder_min"`
				} `json:"under_reorder_items"`
			}
			_ = json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(toolMsg, "<untrusted_erp_data>\n"), "\n</untrusted_erp_data>")), &parsed)
			var parts []string
			for _, lot := range parsed.NearExpiry {
				parts = append(parts, fmt.Sprintf("%s %s หมดอายุ %s คงเหลือ %d", lot.Lot, lot.Name, lot.Expiry, lot.Qty))
			}
			for _, item := range parsed.UnderReorder {
				parts = append(parts, fmt.Sprintf("%s คงเหลือ %d ต่ำกว่าจุดสั่งซื้อ %d", item.Name, item.Qty, item.Min))
			}
			reply = strings.Join(parts, "; ")
		} else {
			reply = "ขออภัย คุณไม่มีสิทธิ์เข้าถึงข้อมูลคลังสินค้าและล็อตยา"
		}
		delta, _ := json.Marshal(reply)
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":`+string(delta)+`}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer stub.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = stub.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	fixedNow := time.Date(2026, 12, 7, 10, 0, 0, 0, time.FixedZone("ICT", 7*3600))
	seedRowFFixtureInventory(rt, fixedNow)

	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	memberWithInv := mustFrontierActor(t, uuid.NewString(), fixtureOrgID, fixtureOrgName, erpwire.Member,
		erpwire.RoleGrant{RoleKey: "member", Permissions: []string{"inventory:access", "assistant:access"}},
	)
	staffWithoutInv := mustFrontierActor(t, uuid.NewString(), fixtureOrgID, fixtureOrgName, erpwire.Member,
		erpwire.RoleGrant{RoleKey: "hr", Permissions: []string{"hr:access", "assistant:access"}},
	)

	var tracker agent.TaintTracker
	rawTool, summary, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, fixedNow, "list_inventory_products", `{}`)
	if !ok {
		t.Fatalf("owner list_inventory_products failed: %s", rawTool)
	}
	if len(rawTool) > maxToolResultBytes || strings.Contains(rawTool, `"truncated":true`) {
		t.Fatalf("row f tool output exceeded byte limit or truncated (len=%d): %s", len(rawTool), rawTool)
	}
	var invPayload struct {
		NearExpiry []struct {
			SKU    string `json:"sku"`
			Name   string `json:"name"`
			Lot    string `json:"lot_number"`
			Expiry string `json:"expiry_date"`
			Qty    int64  `json:"quantity"`
		} `json:"near_expiry_lots"`
		UnderReorder []struct {
			SKU       string `json:"sku"`
			Name      string `json:"name"`
			Qty       int64  `json:"qty_on_hand"`
			Min       int64  `json:"reorder_min"`
			Shortfall int64  `json:"shortfall"`
		} `json:"under_reorder_items"`
	}
	if err := json.Unmarshal([]byte(rawTool), &invPayload); err != nil {
		t.Fatalf("unmarshal row f payload: %v (%s)", err, rawTool)
	}
	if len(invPayload.NearExpiry) != 1 || invPayload.NearExpiry[0].Lot != "LOT-DRG-06" ||
		invPayload.NearExpiry[0].Expiry != "2026-12-25" || invPayload.NearExpiry[0].Qty != 90 {
		t.Fatalf("near_expiry_lots = %+v (summary=%s)", invPayload.NearExpiry, summary)
	}
	if len(invPayload.UnderReorder) != 2 ||
		invPayload.UnderReorder[0].SKU != "DRG-EPI-1MG" || invPayload.UnderReorder[0].Qty != 18 || invPayload.UnderReorder[0].Min != 40 ||
		invPayload.UnderReorder[1].SKU != "SUP-MASK-N95" || invPayload.UnderReorder[1].Qty != 22 || invPayload.UnderReorder[1].Min != 50 {
		t.Fatalf("under_reorder_items mismatch: %+v", invPayload.UnderReorder)
	}

	// Member with inventory:access is allowed (matches /inventory); role without inventory:access is refused.
	if _, _, _, ok := rt.executeAgentTool(t.Context(), nil, memberWithInv, &tracker, nil, fixedNow, "list_inventory_products", `{}`); !ok {
		t.Fatal("member with inventory:access must be allowed list_inventory_products")
	}
	if _, reason, _, ok := rt.executeAgentTool(t.Context(), nil, staffWithoutInv, &tracker, nil, fixedNow, "list_inventory_products", `{}`); ok || reason != "role_unauthorized" {
		t.Fatalf("staff without inventory:access ok=%v reason=%q, want role_unauthorized", ok, reason)
	}
	// A selected branch no longer narrows the offer (#1006); the module grant decides it.
	if tools := rt.availableAgentToolNames(t.Context(), nil, memberWithInv); !slices.Contains(tools, "list_inventory_products") {
		t.Fatalf("tools = %v, want list_inventory_products offered", tools)
	}

	// HTTP /api/v2/ai/chat verification: owner + member(inventory:access) get exact answer across org-wide & branch-selected modes; role without inventory:access is refused.
	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)
	rowFQuestion := "ยาหรือเวชภัณฑ์ล็อตไหนใกล้หมดอายุ และรายการไหนต่ำกว่าจุดสั่งซื้อ"
	for _, branch := range []string{"", "00001"} {
		if branch != "" {
			mem, _ := rt.memAuth.membership(fixtureUserID)
			mem.OperatingSite = branch
			mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(mem.Role), Permissions: mem.Permissions, OrgWideSites: []string{"00001"}}}
			rt.memAuth.SetMembership(mem)
		}
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3-9b-gguf", "scope": "erp", "message": rowFQuestion,
		}, ownerCookie)
		ans := readRowFSSE(t, res)
		for _, want := range []string{"LOT-DRG-06", "เซฟไตรอะโซน", "2026-12-25", "90", "อะดรีนาลีน", "18", "40", "N95", "22", "50"} {
			if !strings.Contains(ans, want) {
				t.Fatalf("branch=%q row f answer %q missing %q (tool=%s)", branch, ans, want, lastTool)
			}
		}
	}
	if mem, ok := rt.memAuth.membership(fixtureUserID); ok {
		mem.OperatingSite = ""
		mem.RoleGrants = nil
		rt.memAuth.SetMembership(mem)
	}

	_, memberInvID := addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "rowf-invmember@creamledger.local", "Inv-Pass-2026!", erpwire.Member)
	if mem, ok := rt.memAuth.membership(memberInvID); ok {
		mem.Permissions = []string{"inventory:access", "assistant:access"}
		mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: "member", Permissions: mem.Permissions}}
		rt.memAuth.SetMembership(mem)
	}
	memberInvCookie := loginUserForFrontier(t, client, ts.URL, "rowf-invmember@creamledger.local", "Inv-Pass-2026!")
	memberRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model": "qwen3-9b-gguf", "scope": "erp", "message": rowFQuestion,
	}, memberInvCookie)
	memberAns := readRowFSSE(t, memberRes)
	for _, want := range []string{"LOT-DRG-06", "อะดรีนาลีน", "N95"} {
		if !strings.Contains(memberAns, want) {
			t.Fatalf("member with inventory:access answer %q missing %q", memberAns, want)
		}
	}

	_, hrID := addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "rowf-hrstaff@creamledger.local", "Hr-Pass-2026!", erpwire.Member)
	if mem, ok := rt.memAuth.membership(hrID); ok {
		mem.Permissions = []string{"hr:access", "assistant:access"}
		mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: "hr", Permissions: mem.Permissions}}
		rt.memAuth.SetMembership(mem)
	}
	hrCookie := loginUserForFrontier(t, client, ts.URL, "rowf-hrstaff@creamledger.local", "Hr-Pass-2026!")
	hrRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model": "qwen3-9b-gguf", "scope": "erp", "message": rowFQuestion,
	}, hrCookie)
	hrAns := readRowFSSE(t, hrRes)
	if !strings.Contains(hrAns, "ไม่มีสิทธิ์เข้าถึง") {
		t.Fatalf("staff without inventory:access answer = %q, want refusal", hrAns)
	}
	mu.Lock()
	offeredSnap := append([]string(nil), offered...)
	mu.Unlock()
	if slices.Contains(offeredSnap, "list_inventory_products") {
		t.Fatalf("staff without inventory:access must not be offered list_inventory_products: %v", offeredSnap)
	}
}

func TestRowFInventorySignalsPostgres(t *testing.T) {
	env := testEnv()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if bundleDir == "" {
		const appBundle = "/Applications/obserp.app/Contents/Resources/bundle"
		if info, err := os.Stat(filepath.Join(appBundle, "postgres", "bin")); err == nil && info.IsDir() {
			bundleDir = appBundle
		}
	}
	if bundleDir == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE or install /Applications/obserp.app to run PostgreSQL row f test")
	}
	if os.Getenv("OBSERP_PG_BIN") == "" {
		if info, err := os.Stat(filepath.Join(bundleDir, "postgres", "bin", "postgres")); err == nil && !info.IsDir() {
			t.Setenv("OBSERP_PG_BIN", filepath.Join(bundleDir, "postgres", "bin"))
		}
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}

	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp("", "obserp-rowf-pg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(base)
	})
	pgData := filepath.Join(base, "pg")
	dfDir := filepath.Join(base, "df")
	for _, dir := range []string{pgData, dfDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Before the stop cleanup: cleanups run last-in first-out, and StopPostgres reads this port.
	t.Setenv("OBSERP_PG_PORT", port)
	t.Cleanup(func() {
		_ = bundle.StopPostgres(layout, pgData)
		_ = os.RemoveAll(pgData + ".secrets")
	})

	env.PublicOrigin = ""
	env.AllowSignup = "1"
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	t.Setenv("DATA_FACTORY_HOME", dfDir)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if err := bundle.EnsurePostgres(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsurePostgres: %v", err)
	}
	if err := bundle.EnsureSlimDatabase(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsureSlimDatabase: %v", err)
	}

	adminPwBytes, err := os.ReadFile(filepath.Join(pgData+".secrets", "admin.password"))
	if err != nil {
		t.Fatalf("read admin.password: %v", err)
	}
	adminURL := fmt.Sprintf("postgresql://boombignose:%s@127.0.0.1:%s/boombignose?sslmode=disable", strings.TrimSpace(string(adminPwBytes)), port)
	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	jwtSecret, err := bundle.ReadLocalJWTSecret(pgData)
	if err != nil {
		t.Fatalf("ReadLocalJWTSecret: %v", err)
	}

	orgID := uuid.NewString()
	memberID := uuid.NewString()
	noInvID := uuid.NewString()
	memberSid := uuid.NewString()
	noInvSid := uuid.NewString()
	whID := uuid.NewString()
	ceftID, epiID, n95ID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	expDate := time.Now().In(time.FixedZone("ICT", 7*3600)).AddDate(0, 0, 18).Format(time.DateOnly)

	for _, s := range []struct {
		q    string
		args []any
	}{
		{`DO $$ BEGIN IF to_regclass($q$private.authentication_policy$q$) IS NOT NULL THEN UPDATE private.authentication_policy SET totp_required = false WHERE singleton; END IF; END $$`, nil},
		{`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_app_meta_data, raw_user_meta_data)
		  VALUES ($1::uuid, 'rowf-member@hospital.test', crypt('RowF-Pass-2026!', gen_salt('bf', 10)), now(), '{"provider":"email","providers":["email"]}', '{}'),
		         ($2::uuid, 'rowf-noinv@hospital.test', crypt('RowF-Pass-2026!', gen_salt('bf', 10)), now(), '{"provider":"email","providers":["email"]}', '{}')`, []any{memberID, noInvID}},
		{`INSERT INTO auth.sessions (id, user_id, aal, not_after, created_at, updated_at)
		  VALUES ($1::uuid, $2::uuid, 'aal1', now() + interval '1 hour', now(), now()),
		         ($3::uuid, $4::uuid, 'aal1', now() + interval '1 hour', now(), now())`, []any{memberSid, memberID, noInvSid, noInvID}},
		{`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'RowF PG Hospital', 'rowf-pg-' || $1)`, []any{orgID}},
		{`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member'), ($1::uuid, $3::uuid, 'member')`, []any{orgID, memberID, noInvID}},
		{`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, []any{orgID, noInvID}},
		// Stock is for the warehouse role, not the base member role (owner 2026-12-07, access-rights decision on stock levels).
		{`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, 'warehouse'), ($1::uuid, $3::uuid, 'hr') ON CONFLICT DO NOTHING`, []any{orgID, memberID, noInvID}},
		{`INSERT INTO public.warehouses (id, org_id, code, name, address, is_default, active)
		  VALUES ($1::uuid, $2::uuid, 'WH-B1', 'คลังพัสดุ สาขา 1', 'Bangkok', false, true)`, []any{whID, orgID}},
		{`INSERT INTO public.products (id, org_id, sku, name, type, unit, list_price_satang, is_stockable, reorder_min)
		  VALUES ($1::uuid, $4::uuid, 'DRG-CEFT-1G', 'เซฟไตรอะโซน 1 กรัม ชนิดฉีด (ยาสมมติ)', 'goods', 'vial', 8500, true, 20),
		         ($2::uuid, $4::uuid, 'DRG-EPI-1MG', 'อะดรีนาลีน 1 มก./มล. ชนิดฉีดฉุกเฉิน (ยาสมมติ)', 'goods', 'amp', 4500, true, 40),
		         ($3::uuid, $4::uuid, 'SUP-MASK-N95', 'หน้ากากกรองอนุภาคทางการแพทย์ N95 (เวชภัณฑ์สมมติ)', 'goods', 'piece', 3500, true, 0)`,
			[]any{ceftID, epiID, n95ID, orgID}},
		{`INSERT INTO public.warehouse_reorder_rules (org_id, product_id, warehouse_id, reorder_min, reorder_max, active)
		  VALUES ($1::uuid, $2::uuid, $3::uuid, 50, 200, true)`, []any{orgID, n95ID, whID}},
		{`INSERT INTO public.stock_moves (org_id, product_id, warehouse_id, kind, quantity, unit_cost_satang, source_type, source_id, note, balance_after, average_cost_after)
		  VALUES ($1::uuid, $2::uuid, $5::uuid, 'receipt', 90, 5000, 'adjustment', $6::uuid, 'ceft', 0, 0),
		         ($1::uuid, $3::uuid, $5::uuid, 'receipt', 18, 3000, 'adjustment', $7::uuid, 'epi', 0, 0),
		         ($1::uuid, $4::uuid, $5::uuid, 'receipt', 22, 2000, 'adjustment', $8::uuid, 'n95', 0, 0)`,
			[]any{orgID, ceftID, epiID, n95ID, whID, uuid.NewString(), uuid.NewString(), uuid.NewString()}},
		{`INSERT INTO public.stock_lots (org_id, product_id, warehouse_id, lot_number, expiry_date, quantity)
		  VALUES ($1::uuid, $2::uuid, $3::uuid, 'LOT-DRG-06', $4::date, 90)`, []any{orgID, ceftID, whID, expDate}},
	} {
		if _, err := adminPool.Exec(ctx, s.q, s.args...); err != nil {
			t.Fatalf("seed PG row f (%s): %v", s.q, err)
		}
	}

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		DataDir:         pgData,
		DataFactoryDir:  dfDir,
		CookieMasterKey: testDaemonKey(33),
	}, "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()

	svc, err := nativeauth.NewService(nativeauth.ServiceConfig{
		Store:    rt.authStore,
		HS256Key: jwtSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(uid, email, sid string) (context.Context, *http.Request, erpwire.Actor) {
		tok, err := svc.MintAccessJWT(
			nativeauth.UserRecord{ID: uid, Email: email},
			nativeauth.SessionRecord{ID: sid, UserID: uid, AAL: erpwire.AAL1},
		)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v2/ai/chat", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		aCtx, actor, err := rt.actorResolver(req)
		if err != nil {
			t.Fatalf("actorResolver (%s): %v", email, err)
		}
		return aCtx, req, actor
	}

	mCtx, mReq, mActor := resolve(memberID, "rowf-member@hospital.test", memberSid)
	var tracker agent.TaintTracker
	out, _, _, ok := rt.executeAgentTool(mCtx, mReq, mActor, &tracker, nil, time.Now(), "list_inventory_products", `{}`)
	if !ok {
		t.Fatalf("PG member with inventory:access failed list_inventory_products: %s", out)
	}
	for _, want := range []string{"LOT-DRG-06", expDate, "อะดรีนาลีน", "หน้ากากกรองอนุภาคทางการแพทย์ N95", "คลังพัสดุ สาขา 1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("PG list_inventory_products missing %q: %s", want, out)
		}
	}

	nCtx, nReq, nActor := resolve(noInvID, "rowf-noinv@hospital.test", noInvSid)
	if _, reason, _, ok := rt.executeAgentTool(nCtx, nReq, nActor, &tracker, nil, time.Now(), "list_inventory_products", `{}`); ok || reason != "role_unauthorized" {
		t.Fatalf("PG user without inventory:access ok=%v reason=%q, want role_unauthorized", ok, reason)
	}
}

type failingInventoryStore struct {
	erpwire.Store
	err error
}

func (s *failingInventoryStore) Read(ctx context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return s.Store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		return fn(&failingInventoryReadTx{ReadTx: tx, err: s.err})
	})
}

type failingInventoryReadTx struct {
	erpwire.ReadTx
	err error
}

func (tx *failingInventoryReadTx) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	if q.Table == "inventory_items" {
		return erpwire.Selection{}, tx.err
	}
	return tx.ReadTx.Select(ctx, q)
}

func TestRowFListInventoryProductsReadError(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var seenToolErr bool
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
			return
		case "/v1/chat/completions":
		default:
			http.NotFound(w, r)
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Name    string `json:"name"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		if len(body.Messages) == 0 {
			http.Error(w, "empty messages", http.StatusBadRequest)
			return
		}
		last := body.Messages[len(body.Messages)-1]
		if last.Role != "tool" {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_stock","type":"function","function":{"name":"list_inventory_products","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		if strings.Contains(last.Content, `"inventory_unreadable"`) {
			seenToolErr = true
			delta, _ := json.Marshal("ไม่สามารถอ่านข้อมูลสต็อกจากฐานข้อมูลได้ในขณะนี้ จึงยังไม่สามารถระบุรายการใกล้หมดอายุหรือต่ำกว่าจุดสั่งซื้อได้")
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":`+string(delta)+`}}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"ไม่มีรายการต่ำกว่าจุดสั่งซื้อ"}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer stub.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = stub.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	rt.erpStore = &failingInventoryStore{
		Store: rt.erpStore,
		err:   errors.New(`pq: relation "erp_inventory_item_directory" failed at /var/pg/data`),
	}

	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	var tracker agent.TaintTracker
	raw, summary, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, time.Now(), "list_inventory_products", `{}`)
	if ok || summary != "inventory read failed" {
		t.Fatalf("expected failure when inventory_items read fails; got ok=%v summary=%q raw=%s", ok, summary, raw)
	}
	var errResp map[string]any
	if err := json.Unmarshal([]byte(raw), &errResp); err != nil {
		t.Fatalf("unmarshal error payload: %v (%s)", err, raw)
	}
	if errResp["error"] != "inventory_unreadable" {
		t.Fatalf("error payload = %v, want inventory_unreadable", errResp)
	}
	if strings.Contains(raw, "erp_inventory_item_directory") || strings.Contains(raw, "/var/pg") {
		t.Fatalf("failed read leaked raw SQL or file path to model: %s", raw)
	}
	if strings.Contains(raw, "under_reorder_items") || strings.Contains(raw, "near_expiry_lots") {
		t.Fatalf("failed read must not emit stock lists: %s", raw)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model": "qwen3-9b-gguf", "scope": "erp", "message": "ยาหรือเวชภัณฑ์ล็อตไหนใกล้หมดอายุ และรายการไหนต่ำกว่าจุดสั่งซื้อ",
	}, ownerCookie)
	ans := readRowFSSE(t, res)
	if !seenToolErr || !strings.Contains(ans, "ไม่สามารถอ่านข้อมูลสต็อก") {
		t.Fatalf("expected chat answer reporting unreadable stock (seenToolErr=%v): %q", seenToolErr, ans)
	}
}

func TestRowFFlaggedItemsPastRow100AndBudget(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	var tracker agent.TaintTracker
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.FixedZone("ICT", 7*3600))

	// Part 1: 130 unflagged rows first, then 3 flagged items past row 100.
	invRows := make([]erpwire.Row, 0, 133)
	for i := 0; i < 130; i++ {
		invRows = append(invRows, erpwire.Row{
			"id": fmt.Sprintf("norm-%03d", i), "org_id": fixtureOrgID,
			"sku": fmt.Sprintf("NORM-%03d", i), "name": fmt.Sprintf("เวชภัณฑ์ปกติ %03d", i),
			"qty_on_hand": 100, "warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": false, "under_reorder": false, "reorder_min": 10,
			"expiring_lots": []map[string]any{},
		})
	}
	invRows = append(invRows,
		erpwire.Row{
			"id": "flag-131", "org_id": fixtureOrgID, "sku": "DRG-EXP-131", "name": "ยาหมดอายุแถว 131",
			"qty_on_hand": 50, "warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": true, "near_expiry": false, "under_reorder": false, "reorder_min": 10,
			"expiring_lots": []map[string]any{{"lot_number": "LOT-EXP-131", "expiry_date": "2026-11-30", "quantity": 50, "expired": true}},
		},
		erpwire.Row{
			"id": "flag-132", "org_id": fixtureOrgID, "sku": "DRG-NEAR-132", "name": "ยาใกล้หมดอายุแถว 132",
			"qty_on_hand": 60, "warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": true, "under_reorder": false, "reorder_min": 10,
			"expiring_lots": []map[string]any{{"lot_number": "LOT-NEAR-132", "expiry_date": "2026-12-20", "quantity": 60, "expired": false}},
		},
		erpwire.Row{
			"id": "flag-133", "org_id": fixtureOrgID, "sku": "DRG-LOW-133", "name": "ยาต่ำกว่าจุดสั่งซื้อแถว 133",
			"qty_on_hand": 4, "warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": false, "under_reorder": true, "reorder_min": 25,
			"expiring_lots": []map[string]any{},
		},
	)
	rt.memERP.mu.Lock()
	rt.memERP.tables["inventory_items"] = invRows
	rt.memERP.mu.Unlock()

	for _, args := range []string{`{}`, `{"limit":100}`} {
		raw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "list_inventory_products", args)
		if !ok {
			t.Fatalf("args=%s failed: %s", args, raw)
		}
		if len(raw) > maxToolResultBytes || strings.Contains(raw, `"truncated":true`) {
			t.Fatalf("args=%s exceeded budget (%d bytes): %s", args, len(raw), raw)
		}
		for _, want := range []string{"LOT-EXP-131", "LOT-NEAR-132", "DRG-LOW-133"} {
			if !strings.Contains(raw, want) {
				t.Fatalf("args=%s missed flagged item past row 100 (%q): %s", args, want, raw)
			}
		}
	}

	// Part 2: 120 flagged items (60 expiring lots + 60 under-reorder) exceeding maxToolResultBytes -> stays <= budget with counts.
	manyFlagged := make([]erpwire.Row, 0, 120)
	for i := 0; i < 60; i++ {
		manyFlagged = append(manyFlagged, erpwire.Row{
			"id": fmt.Sprintf("lot-%03d", i), "org_id": fixtureOrgID,
			"sku": fmt.Sprintf("LOT-SKU-%03d", i), "name": fmt.Sprintf("ยาชีววัตถุควบคุมเฉพาะรายการที่ %03d", i),
			"qty_on_hand": 30, "warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": true, "under_reorder": false, "reorder_min": 5,
			"expiring_lots": []map[string]any{
				{"lot_number": fmt.Sprintf("LOT-%03d", i), "expiry_date": "2026-12-28", "quantity": 30, "expired": false},
			},
		})
	}
	for i := 0; i < 60; i++ {
		manyFlagged = append(manyFlagged, erpwire.Row{
			"id": fmt.Sprintf("low-%03d", i), "org_id": fixtureOrgID,
			"sku": fmt.Sprintf("LOW-SKU-%03d", i), "name": fmt.Sprintf("เวชภัณฑ์ห้องฉุกเฉินรายการที่ %03d", i),
			"qty_on_hand": 2, "warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
			"expired": false, "near_expiry": false, "under_reorder": true, "reorder_min": 40,
			"expiring_lots": []map[string]any{},
		})
	}
	rt.memERP.mu.Lock()
	rt.memERP.tables["inventory_items"] = manyFlagged
	rt.memERP.mu.Unlock()

	rawOver, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, now, "list_inventory_products", `{}`)
	if !ok {
		t.Fatalf("manyFlagged list_inventory_products failed: %s", rawOver)
	}
	if len(rawOver) > maxToolResultBytes || strings.Contains(rawOver, `"truncated":true`) {
		t.Fatalf("manyFlagged exceeded byte budget or emitted raw truncation (%d bytes): %s", len(rawOver), rawOver)
	}
	var overPayload struct {
		NearExpiry   []json.RawMessage `json:"near_expiry_lots"`
		UnderReorder []json.RawMessage `json:"under_reorder_items"`
		Counts       struct {
			FlaggedTotal        int `json:"flagged_items_total"`
			ExpiringLotsTotal   int `json:"expiring_lots_total"`
			ExpiringLotsOmitted int `json:"expiring_lots_omitted"`
			UnderReorderTotal   int `json:"under_reorder_total"`
			UnderReorderOmitted int `json:"under_reorder_omitted"`
		} `json:"counts"`
	}
	if err := json.Unmarshal([]byte(rawOver), &overPayload); err != nil {
		t.Fatalf("unmarshal over-budget payload: %v (%s)", err, rawOver)
	}
	if overPayload.Counts.FlaggedTotal != 120 ||
		overPayload.Counts.ExpiringLotsTotal != 60 ||
		overPayload.Counts.UnderReorderTotal != 60 ||
		overPayload.Counts.ExpiringLotsOmitted != 60-len(overPayload.NearExpiry) ||
		overPayload.Counts.UnderReorderOmitted != 60-len(overPayload.UnderReorder) ||
		overPayload.Counts.ExpiringLotsOmitted <= 0 ||
		overPayload.Counts.UnderReorderOmitted <= 0 {
		t.Fatalf("counts mismatch: %+v (listed lots=%d, listed low=%d)", overPayload.Counts, len(overPayload.NearExpiry), len(overPayload.UnderReorder))
	}
}

type cappedPageInventoryStore struct {
	erpwire.Store
	total int64
}

func (s *cappedPageInventoryStore) Read(ctx context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return s.Store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		return fn(&cappedPageInventoryTx{ReadTx: tx, orgID: actor.OrgID(), total: s.total})
	})
}

type cappedPageInventoryTx struct {
	erpwire.ReadTx
	orgID string
	total int64
	calls int
}

func (tx *cappedPageInventoryTx) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	if q.Table != "inventory_items" {
		return tx.ReadTx.Select(ctx, q)
	}
	callNum := tx.calls
	tx.calls++
	tot := tx.total
	row := erpwire.Row{
		"id": fmt.Sprintf("cap-%03d", callNum), "org_id": tx.orgID,
		"sku": fmt.Sprintf("CAP-%03d", callNum), "name": fmt.Sprintf("Stock item %03d", callNum),
		"qty_on_hand": 50, "warehouse_code": "WH-B1", "warehouse_name": "คลังพัสดุ สาขา 1",
		"expired": false, "near_expiry": false, "under_reorder": false, "reorder_min": 5,
		"expiring_lots": []map[string]any{},
	}
	if callNum == maxInventoryEnrichmentPages {
		row["near_expiry"] = true
		row["expiring_lots"] = []map[string]any{
			{"lot_number": "LOT-PAGE-200", "expiry_date": "2026-12-26", "quantity": 50, "expired": false},
		}
	}
	return erpwire.Selection{
		Rows:    []erpwire.Row{row},
		Total:   &tot,
		HasMore: true,
	}, nil
}

func TestRowFScanPageCapReportsScannedOfTotal(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	rt.erpStore = &cappedPageInventoryStore{Store: rt.erpStore, total: 500}

	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	var tracker agent.TaintTracker
	raw, summary, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, time.Now(), "list_inventory_products", `{}`)
	if !ok {
		t.Fatalf("capped page scan should return partial result, failed: %s", raw)
	}
	if len(raw) > maxToolResultBytes {
		t.Fatalf("exceeded budget: %d > %d", len(raw), maxToolResultBytes)
	}
	if !strings.Contains(raw, "LOT-PAGE-200") || !strings.Contains(summary, "scanned 201 of 500") {
		t.Fatalf("missing flagged row or scan status in summary=%q raw=%s", summary, raw)
	}
	var payload struct {
		ScanStatus string `json:"scan_status"`
		Counts     struct {
			Scanned int `json:"stock_rows_scanned"`
			Total   int `json:"stock_rows_total"`
		} `json:"counts"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v (%s)", err, raw)
	}
	if payload.ScanStatus != "scanned 201 of 500" || payload.Counts.Scanned != 201 || payload.Counts.Total != 500 {
		t.Fatalf("scan_status=%q counts=%+v, want scanned 201 of 500", payload.ScanStatus, payload.Counts)
	}
}
