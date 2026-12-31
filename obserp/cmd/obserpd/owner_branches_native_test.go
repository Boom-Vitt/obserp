package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// The branch picker on migrated PostgreSQL: a freshly provisioned workspace starts with its head
// office, an unbound owner chooses among every branch (private.erp_scope_allows is org-wide for
// them), a branch-limited employee sees only the branches its bindings sign, and a telesale still
// reads only the deals assigned to it.
func TestOwnerBranchesNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	fresh := uuid.NewString()
	freshSession := uuid.NewString()
	if _, err := db.Exec(ctx, "insert into auth.users(id,email,email_confirmed_at) values($1,'fresh-owner@synthetic.invalid',now())", fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "insert into auth.sessions(id,user_id,aal,not_after) values($1,$2,'aal1',now()+interval '1 hour')", freshSession, fresh); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var freshOrg string
	if _, err = tx.Exec(ctx, "set local role authenticated"); err == nil {
		claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal1"}`, fresh, freshSession)
		_, err = tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, fresh)
	}
	if err == nil {
		err = tx.QueryRow(ctx, "select public.provision_workspace('Fresh company',gen_random_uuid())::text").Scan(&freshOrg)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		t.Fatalf("provision workspace: %v", err)
	}
	seed, err := os.ReadFile("testdata/crm_operating_site.sql")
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
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like '%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	id := func(n int) string { return fmt.Sprintf("c0630000-0000-4000-8000-%012d", n) }
	// 16 is a member holding only the buyer role: no quotes, finance or clients rights.
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{"insert into auth.users(id,email,email_confirmed_at,encrypted_password) values($1,'crm16@synthetic.invalid',now(),$2)", []any{id(16), hash}},
		{"insert into public.memberships(org_id,user_id,role) values($1,$2,'member')", []any{id(1), id(16)}},
		{"delete from public.user_roles where org_id=$1 and user_id=$2", []any{id(1), id(16)}},
		{"insert into public.user_roles(org_id,user_id,role_key) values($1,$2,'buyer')", []any{id(1), id(16)}},
	} {
		if _, err := db.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("buyer fixture: %v", err)
		}
	}
	// 10 is an unbound owner of both fixture workspaces, 13 a crm_manager bound to NORTH and SOUTH,
	// 12 a telesale bound to NORTH and SOUTH.
	users := map[string]struct{ email, org string }{
		"fresh": {"fresh-owner@synthetic.invalid", freshOrg}, "owner": {"crm10@synthetic.invalid", id(1)},
		"employee": {"crm13@synthetic.invalid", id(1)}, "telesale": {"crm12@synthetic.invalid", id(1)},
		"buyer": {"crm16@synthetic.invalid", id(1)},
	}
	cookies := map[string]*http.Cookie{}
	sites := map[string]string{} // the X-Obserp-Operating-Site the UI would send, when set
	for name, u := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": u.email, "password": password}, nil)
		readAllClose(t, res)
		if cookies[name] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[name] == nil {
			t.Fatalf("login %s returned %d", name, res.StatusCode)
		}
	}
	call := func(who, method, path, body string, want int) string {
		t.Helper()
		r, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookies[who])
		r.AddCookie(&http.Cookie{Name: "active_org", Value: users[who].org})
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Obserp-Operating-Org", users[who].org)
		if site := sites[who]; site != "" {
			r.Header.Set("X-Obserp-Operating-Site", site)
		}
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(readAllClose(t, res))
		if res.StatusCode != want {
			t.Fatalf("%s %s %s = %d, want %d: %s", who, method, path, res.StatusCode, want, raw)
		}
		return raw
	}
	// branches renders the picker as "state selected code[*] ...", * marking a selectable branch.
	branches := func(who string) string {
		t.Helper()
		var dir struct {
			Selected  *string `json:"selected_site_code"`
			Selection string
			Branches  []struct {
				Code       string `json:"site_code"`
				Selectable bool
			}
		}
		if err := json.Unmarshal([]byte(call(who, "GET", "/api/v2/workspace/branches", "", 200)), &dir); err != nil {
			t.Fatal(err)
		}
		out := []string{dir.Selection, "-"}
		if dir.Selected != nil {
			out[1] = *dir.Selected
		}
		for _, b := range dir.Branches {
			out = append(out, b.Code+map[bool]string{true: "*"}[b.Selectable])
		}
		return strings.Join(out, " ")
	}
	for who, want := range map[string]string{
		"fresh":    "only_grant 00000 00000*",
		"owner":    "none - DEPOT* MAIN* NORTH* SOUTH*",
		"employee": "none - MAIN NORTH* SOUTH*",
		"telesale": "none - MAIN NORTH* SOUTH*",
	} {
		if got := branches(who); got != want {
			t.Fatalf("%s branches %q, want %q", who, got, want)
		}
	}
	call("owner", "PUT", "/api/v2/workspace/branches/current", `{"site_code":"DEPOT"}`, 200)
	if got := branches("owner"); got != "saved DEPOT DEPOT* MAIN* NORTH* SOUTH*" {
		t.Fatalf("owner after choosing DEPOT: %q", got)
	}
	call("employee", "PUT", "/api/v2/workspace/branches/current", `{"site_code":"DEPOT"}`, 403)

	deals := func(who string) []string {
		t.Helper()
		var list struct {
			Items []struct{ Title string } `json:"items"`
		}
		if err := json.Unmarshal([]byte(call(who, "GET", "/api/v2/commercial/deals", "", 200)), &list); err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, d := range list.Items {
			titles = append(titles, d.Title)
		}
		slices.Sort(titles)
		return titles
	}
	call("telesale", "PUT", "/api/v2/workspace/branches/current", `{"site_code":"NORTH"}`, 200)
	if got := deals("telesale"); !slices.Equal(got, []string{"Deal-North"}) {
		t.Fatalf("telesale deals %v", got)
	}
	// The owner, now at DEPOT, sees that branch's deals and the shared queue, never another workspace's.
	if got := deals("owner"); !slices.Equal(got, []string{"Deal-Depot", "Deal-Shared"}) {
		t.Fatalf("owner deals at DEPOT %v", got)
	}
	// The /clients form posts name, email and period; the sweep's owner create vanished after a reload.
	sites["owner"] = "DEPOT"
	call("owner", "POST", "/api/v2/commercial/clients", `{"name":"Client-Owner-Depot","email":"depot@synthetic.invalid","period":"this_month"}`, 201)
	if got := call("owner", "GET", "/api/v2/commercial/clients", "", 200); !strings.Contains(got, "Client-Owner-Depot") {
		t.Fatalf("owner's new client missing at DEPOT: %s", got)
	}
	// A quote or invoice naming a new client creates that client at the owner's branch. The sweep's
	// owner quote got 403: the client was written without a site, which the CRM guard refuses
	// while a branch choice is saved.
	call("owner", "POST", "/api/v2/finance/quotes", `{"client_name":"Client-Quote-Depot","subtotal_satang":250000}`, 201)
	call("owner", "POST", "/api/v2/finance/invoices", `{"doc_no":"INV-DEPOT-0001","client_name":"Client-Invoice-Depot","subtotal_satang":10000}`, 201)
	for _, name := range []string{"Client-Quote-Depot", "Client-Invoice-Depot"} {
		var site string
		if err := db.QueryRow(ctx, "select coalesce(site_code,'') from public.clients where org_id=$1 and name=$2", id(1), name).Scan(&site); err != nil || site != "DEPOT" {
			t.Fatalf("%s stored at site %q (%v), want DEPOT", name, site, err)
		}
	}
	var quoteID, taxBranch, operatingSite string
	if err := db.QueryRow(ctx, `select q.id, q.branch_code, q.site_code from public.quotes q
		join public.clients c on (c.org_id,c.id)=(q.org_id,q.client_id)
		where q.org_id=$1 and c.name='Client-Quote-Depot'`, id(1)).Scan(&quoteID, &taxBranch, &operatingSite); err != nil || taxBranch != "00000" || operatingSite != "DEPOT" {
		t.Fatalf("quote operating site=%q tax branch=%q err=%v", operatingSite, taxBranch, err)
	}
	checkQuote := func(want bool) {
		t.Helper()
		raw := call("owner", "GET", "/api/v2/finance/quotes?id="+quoteID, "", 200)
		if strings.Contains(raw, quoteID) != want {
			t.Fatalf("DEPOT quote visibility at %q, want %t", sites["owner"], want)
		}
	}
	checkQuote(true)
	call("owner", "PUT", "/api/v2/workspace/branches/current", `{"site_code":"NORTH"}`, 200)
	sites["owner"] = "NORTH"
	checkQuote(false)
	delete(sites, "owner")
	call("buyer", "POST", "/api/v2/finance/quotes", `{"client_name":"Client-Buyer","subtotal_satang":1}`, 403)
	call("owner", "PUT", "/api/v2/workspace/branches/current", `{"site_code":null}`, 200)
	checkQuote(true)
	if got := deals("owner"); !slices.Equal(got, []string{"Deal-Depot", "Deal-North", "Deal-Private", "Deal-Shared", "Deal-South"}) {
		t.Fatalf("owner deals across branches %v", got)
	}
}
