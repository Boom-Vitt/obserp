package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// Owner decision 2026-12-07 (20261231091000, 20261231091100): staff may not see stock levels. On migrated PostgreSQL
// a plain member gets no stock or lot expiry from the /inventory API, the tables behind it, the AI stock tool or the
// knowledge search, and its session carries no inventory permission (so the route map hides /inventory). The six
// manager roles and the group and site executives read stock and lot expiry and cannot write; the warehouse and drug_store job roles and the owner keep
// what they had.
func TestStaffStockDeniedNative(t *testing.T) {
	t.Parallel()
	// A model endpoint with no models, so the knowledge search never reaches a real local runtime.
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"data":[]}`) }))
	defer stub.Close()

	ctx, tdb, db := startCRMTestPostgres(t)
	tdb.env.AIProvider = "llamacpp"
	tdb.env.AIBaseURL = stub.URL
	seed, err := os.ReadFile("testdata/staff_stock.sql")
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
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'staffstock%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	// The AI stock tool and the knowledge search as a chat turn runs them, for the signed-in caller.
	const probe = "/api/v2/test/stock-tools"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(91), ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
		routes[probe] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqCtx, actor, err := rt.actorResolver(r)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			var tracker agent.TaintTracker
			stock, _, _, _ := rt.executeAgentTool(reqCtx, r, actor, &tracker, &chatMemoryTurn{}, rt.now(), "list_inventory_products", `{}`)
			knowledge, _, _, _ := rt.executeAgentTool(reqCtx, r, actor, &tracker, &chatMemoryTurn{}, rt.now(), "search_knowledge_rag", `{"query":"STK-7731 LOT-7731 สต็อก"}`)
			rpcutil.WriteJSON(w, http.StatusOK, map[string]string{"stock": stock, "knowledge": knowledge})
		})
	}}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	id := func(n int) string { return fmt.Sprintf("c0910000-0000-4000-8000-%012d", n) }
	users := map[string]int{"owner": 10, "member": 11, "dept_manager": 12, "procurement_mgr": 13, "acct_manager": 14,
		"crm_manager": 15, "hr_manager": 16, "project_manager": 17, "warehouse": 18, "drug_store": 19, "grp_exec": 20, "site_exec": 21}
	managers := []string{"dept_manager", "procurement_mgr", "acct_manager", "crm_manager", "hr_manager", "project_manager", "grp_exec", "site_exec"}
	cookies := map[string]*http.Cookie{}
	for who, n := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("staffstock%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		if cookies[who] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[who] == nil {
			t.Fatalf("login %s returned %d", who, res.StatusCode)
		}
	}
	request := func(who, method, path, body string) *http.Request {
		r := httptest.NewRequest(method, server.URL+path, strings.NewReader(body))
		r.RequestURI = ""
		r.AddCookie(cookies[who])
		r.AddCookie(&http.Cookie{Name: "active_org", Value: id(1)})
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	call := func(who, method, path, body string) (int, string) {
		t.Helper()
		res, err := server.Client().Do(request(who, method, path, body))
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(readAllClose(t, res))
	}

	for who := range users {
		sees := who != "member"
		// The /inventory page API.
		if got, body := call(who, "GET", "/api/v2/ops/inventory", ""); (got == 200 && strings.Contains(body, "STK-7731")) != sees || (!sees && got != 403) {
			t.Fatalf("%s GET /api/v2/ops/inventory = %d %s, sees stock %t", who, got, body, sees)
		}
		// The session the route map reads: managers hold inventory access only.
		_, raw := call(who, "GET", "/api/auth/session", "")
		var session struct{ Permissions []string }
		if err := json.Unmarshal([]byte(raw), &session); err != nil {
			t.Fatal(err)
		}
		var inv []string
		for _, p := range session.Permissions {
			if strings.HasPrefix(p, "inventory:") {
				inv = append(inv, p)
			}
		}
		slices.Sort(inv)
		want := map[string]string{"member": "", "owner": "inventory:access inventory:approve inventory:create inventory:delete inventory:edit",
			"warehouse": "inventory:access inventory:create inventory:edit", "drug_store": "inventory:access inventory:create inventory:edit"}[who]
		if slices.Contains(managers, who) {
			want = "inventory:access"
		}
		if got := strings.Join(inv, " "); got != want {
			t.Fatalf("%s session inventory permissions %q, want %q", who, got, want)
		}

		// The stock tables behind every reader, as the signed-in user: stock levels and lot expiry.
		var sessionID string
		if err := db.QueryRow(ctx, "select id::text from auth.sessions where user_id=$1 order by created_at desc limit 1", id(users[who])).Scan(&sessionID); err != nil {
			t.Fatal(err)
		}
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal1"}`, id(users[who]), sessionID)
		var balances, lots, directory int
		if _, err = tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, id(users[who])); err == nil {
			if _, err = tx.Exec(ctx, "set local role authenticated"); err == nil {
				err = tx.QueryRow(ctx, `select (select count(*) from public.stock_balances where quantity=37),
					(select count(*) from public.stock_lots where lot_number='LOT-7731' and expiry_date is not null),
					(select count(*) from public.erp_inventory_item_directory where sku='STK-7731')`).Scan(&balances, &lots, &directory)
			}
		}
		if err != nil {
			t.Fatalf("%s stock read: %v", who, err)
		}
		if n := map[bool]int{true: 1, false: 0}[sees]; balances != n || lots != n || directory != n {
			t.Fatalf("%s reads balances %d, lots %d, directory %d, want %d each", who, balances, lots, directory, n)
		}
		// A manager reads but cannot write stock.
		if slices.Contains(managers, who) {
			if _, err = tx.Exec(ctx, "savepoint w"); err == nil {
				_, err = tx.Exec(ctx, "insert into public.stock_lots(org_id,product_id,warehouse_id,lot_number,quantity) values($1,$2,$3,'LOT-NEW',1)", id(1), id(31), id(30))
			}
			if err == nil {
				t.Fatalf("%s inserted a stock lot", who)
			}
			_, _ = tx.Exec(ctx, "rollback to savepoint w")
			if tag, uErr := tx.Exec(ctx, "update public.stock_balances set quantity=0"); uErr == nil && tag.RowsAffected() != 0 {
				t.Fatalf("%s changed %d stock balances", who, tag.RowsAffected())
			}
		}
		_ = tx.Rollback(ctx)

		// Goods receipt and FEFO allocation stay with warehouse and drug_store: the permission gate runs before the body
		// is read.
		for _, path := range []string{"/api/v2/erp/supply/goods-receipts", "/api/v2/erp/supply/fefo-allocate"} {
			if got, body := call(who, "POST", path, `{}`); (got == 403) != (who == "member" || slices.Contains(managers, who)) {
				t.Fatalf("%s POST %s = %d: %s", who, path, got, body)
			}
		}

		// The AI stock tool and the knowledge search read the same grant.
		code, toolsRaw := call(who, "GET", probe, "")
		var tools struct{ Stock, Knowledge string }
		if err := json.Unmarshal([]byte(toolsRaw), &tools); code != 200 || err != nil {
			t.Fatalf("%s tool probe = %d %s", who, code, toolsRaw)
		}
		var stock struct {
			Inventory  []map[string]any `json:"inventory_items"`
			Warehouses []map[string]any `json:"warehouses"`
		}
		if err := json.Unmarshal([]byte(tools.Stock), &stock); err != nil {
			t.Fatalf("%s stock tool returned %s", who, tools.Stock)
		}
		if (len(stock.Inventory) > 0 && len(stock.Warehouses) > 0 && strings.Contains(tools.Stock, "STK-7731")) != sees {
			t.Fatalf("%s stock tool returned %s, sees stock %t", who, tools.Stock, sees)
		}
		var knowledge struct{ Hits, Citations json.RawMessage }
		if err := json.Unmarshal([]byte(tools.Knowledge), &knowledge); err != nil {
			t.Fatalf("%s knowledge search returned %s", who, tools.Knowledge)
		}
		if found := string(knowledge.Hits) + string(knowledge.Citations); !sees && (strings.Contains(found, "LOT-7731") || strings.Contains(found, "STK-7731") || strings.Contains(found, "ยาทดสอบสต็อก")) {
			t.Fatalf("%s knowledge search returned stock: %s", who, tools.Knowledge)
		}
	}

	// Commander ruling 2026-12-08: managers and executives read stock through an active branch binding only. The group
	// executive bound to 00001 and 00002 sees both stores' stock and not 00003's, on the list and the AI stock tool;
	// a manager or site executive bound to 00001 sees 00001 only; the owner sees all three.
	skus := func(who string) (list, tool []string) {
		t.Helper()
		code, body := call(who, "GET", "/api/v2/ops/inventory", "")
		var page struct{ Items []map[string]any }
		if err := json.Unmarshal([]byte(body), &page); code != 200 || err != nil {
			t.Fatalf("%s GET /api/v2/ops/inventory = %d %s", who, code, body)
		}
		for _, it := range page.Items {
			list = append(list, fmt.Sprint(it["sku"]))
		}
		_, raw := call(who, "GET", probe, "")
		var tools struct{ Stock string }
		var stock struct {
			Inventory []map[string]any `json:"inventory_items"`
		}
		if err := json.Unmarshal([]byte(raw), &tools); err != nil || json.Unmarshal([]byte(tools.Stock), &stock) != nil {
			t.Fatalf("%s tool probe returned %s", who, raw)
		}
		for _, it := range stock.Inventory {
			tool = append(tool, fmt.Sprint(it["sku"]))
		}
		slices.Sort(list)
		slices.Sort(tool)
		return list, tool
	}
	for who, want := range map[string][]string{"owner": {"STK-7731", "STK-7732", "STK-7733"}, "grp_exec": {"STK-7731", "STK-7732"},
		"site_exec": {"STK-7731"}, "dept_manager": {"STK-7731"}} {
		if list, tool := skus(who); !slices.Equal(list, want) || !slices.Equal(tool, want) {
			t.Fatalf("%s sees list %v, tool %v, want %v", who, list, tool, want)
		}
	}
	// Stock only: a manager without finance or purchasing gets no cost, margin or stock value from the list, the AI
	// stock tool or the ERP overview (the overview's item cost on a seeded book: TestERPOverviewStockOnlyReaderSeesNoItemCost).
	for _, who := range []string{"dept_manager", "crm_manager", "hr_manager", "project_manager"} {
		for _, path := range []string{"/api/v2/ops/inventory", probe, "/api/v2/erp/overview"} {
			code, body := call(who, "GET", path, "")
			for _, key := range []string{"cost", "margin", "value_satang"} {
				if code == 200 && strings.Contains(body, key) {
					t.Fatalf("%s GET %s carries %q: %s", who, path, key, body)
				}
			}
		}
	}
}
