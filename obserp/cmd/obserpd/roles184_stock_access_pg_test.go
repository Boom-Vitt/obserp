package main

import (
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

// TestRoles184StockAccessPG pins the owner's stock rule (12-07): ordinary staff (base member) and dpo get no
// stock list and no stock tool; warehouse, drug store, internal audit, production planner, managers, admin and
// owner keep stock view; sales keeps the product catalog but sees no lots or warehouses through the tool.
func TestRoles184StockAccessPG(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/roles184_stock_access.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	const toolPath = "/api/v2/test/roles184-stock-tool"
	const tool = "list_inventory_products"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			routes[toolPath] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				aCtx, actor, err := rt.actorResolver(r)
				if err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				// Report whether chat offers the tool, then what a forced call returns.
				_, _ = fmt.Fprintf(w, "offered=%t\n", slices.Contains(rt.availableAgentToolNames(aCtx, r, actor), tool))
				var tracker agent.TaintTracker
				out, _, _, _ := rt.executeAgentTool(aCtx, r, actor, &tracker, nil, rt.now(), tool, `{}`)
				_, _ = io.WriteString(w, out)
			})
		}}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'r184s%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(rt.server)
	defer server.Close()
	names := map[int]string{10: "owner", 11: "member", 12: "dpo", 13: "warehouse", 14: "drug_store", 15: "internal_audit",
		16: "production_planner", 17: "dept_manager", 18: "admin", 19: "sales"}
	cookies := map[int]*http.Cookie{}
	for n := range names {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("r184s%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		cookies[n] = findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != 200 || cookies[n] == nil {
			t.Fatalf("login %s returned %d", names[n], res.StatusCode)
		}
	}
	get := func(user int, path string) (int, string) {
		t.Helper()
		r, err := http.NewRequest("GET", server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookies[user])
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(readAllClose(t, res))
	}
	route := func(user int, path string, allowed bool, want string) {
		t.Helper()
		code, body := get(user, path)
		switch {
		case allowed && (code != 200 || !strings.Contains(body, want)):
			t.Errorf("%s GET %s = %d, want 200 with %q: %.300s", names[user], path, code, want, body)
		case !allowed && code != http.StatusForbidden:
			t.Errorf("%s GET %s = %d, want 403: %.300s", names[user], path, code, body)
		}
	}
	toolOut := func(user int, offered bool, lots bool) {
		t.Helper()
		_, body := get(user, toolPath)
		if got := strings.HasPrefix(body, "offered=true\n"); got != offered {
			t.Errorf("%s: chat offers %s = %t, want %t", names[user], tool, got, offered)
		}
		for _, stock := range []string{"LOT-N95-30D", "WH-R184"} {
			if strings.Contains(body, stock) != lots {
				t.Errorf("%s: %s output has %s = %t, want %t: %.400s", names[user], tool, stock, !lots, lots, body)
			}
		}
	}
	for _, n := range []int{11, 12} { // ordinary staff and dpo: no stock, no lots, no catalog
		for _, p := range []string{"/api/v2/ops/products", "/api/v2/ops/inventory", "/api/v2/ops/warehouse"} {
			route(n, p, false, "")
		}
		toolOut(n, false, false)
		if _, body := get(n, toolPath); strings.Contains(body, "N95") {
			t.Errorf("%s: %s output names the product: %.400s", names[n], tool, body)
		}
	}
	for _, n := range []int{10, 13, 14, 15, 16, 17, 18} { // stock keepers and managers: stock view
		route(n, "/api/v2/ops/inventory", true, "N95 mask R184")
		route(n, "/api/v2/ops/warehouse", true, "WH-R184")
		toolOut(n, true, true)
	}
	route(19, "/api/v2/ops/products", true, "N95 mask R184") // sales keeps the catalog, not stock
	route(19, "/api/v2/ops/inventory", false, "")
	route(19, "/api/v2/ops/warehouse", false, "")
	toolOut(19, true, false)
}
