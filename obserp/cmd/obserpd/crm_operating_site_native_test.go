package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/modules/commercial"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

func TestCRMOperatingSiteNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/crm_operating_site.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(63)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	id := func(n int) string { return fmt.Sprintf("c0630000-0000-4000-8000-%012d", n) }
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like '%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(rt.server)
	defer server.Close()
	cookies := map[int]*http.Cookie{}
	for _, n := range []int{12, 13, 14, 15} {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("crm%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		cookies[n] = findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != 200 || cookies[n] == nil {
			t.Fatalf("login %d returned %d", n, res.StatusCode)
		}
	}
	call := func(user int, method, path, site, body string, want int) string {
		t.Helper()
		r, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookies[user])
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Content-Type", "application/json")
		if site != "" {
			r.Header.Set(rpcutil.OperatingSiteHeader, site)
		}
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(readAllClose(t, res))
		if res.StatusCode != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, res.StatusCode, want, raw)
		}
		return raw
	}
	choose := func(user int, site string, want int) {
		t.Helper()
		call(user, "PUT", "/api/v2/workspace/branches/current", "", fmt.Sprintf(`{"site_code":%q}`, site), want)
	}
	require := func(got string, present, absent []string) {
		t.Helper()
		for _, v := range present {
			if !strings.Contains(got, v) {
				t.Fatalf("missing %q in %s", v, got)
			}
		}
		for _, v := range absent {
			if strings.Contains(got, v) {
				t.Fatalf("unexpected %q", v)
			}
		}
	}
	// Run table and suggestion queries as the same ordinary, session-backed SQL role.
	signedRows := func(user int, query string, args ...any) []string {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, "set local role authenticated"); err != nil {
			t.Fatal(err)
		}
		claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal1"}`, id(user), id(user+100))
		if _, err = tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, id(user)); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var result []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			result = append(result, v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return result
	}
	siteFigures := func(user int, site string) func() map[string]any {
		var c context.Context
		var a erpwire.Actor
		orig := rt.actorResolver
		defer func() { rt.actorResolver = orig }()
		rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
			rc, actor, err := orig(r)
			if err == nil {
				c, a = context.WithoutCancel(rc), actor
			}
			return rc, actor, err
		}
		r := httptest.NewRequest("GET", server.URL+"/api/v2/ai/conversations", nil)
		r.AddCookie(cookies[user])
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set(rpcutil.OperatingSiteHeader, site)
		rt.server.ServeHTTP(httptest.NewRecorder(), r)
		if c == nil || a.SiteSelection().Site != site {
			t.Fatalf("missing authorized site for %d", user)
		}
		return func() map[string]any { return commercial.SiteFigures(c, rt.erpStore, a, rt.clock(), true, true) }
	}
	if _, err := db.Exec(ctx, "update public.deals set value_satang=1234 where id=$1", id(31)); err != nil {
		t.Fatal(err)
	}
	const base = "/api/v2/commercial/"
	call(12, "POST", base+"clients", "*", `{"name":"Ambiguous","phone":"0810000123"}`, 403)
	choose(12, "DEPOT", 403)
	for _, site := range []string{"NORTH", "SOUTH"} {
		choose(12, site, 200)
		got := siteFigures(12, site)()
		wantClients, wantPipeline := int64(1), "12.34"
		if site == "SOUTH" {
			wantClients, wantPipeline = 202, "0.00"
		}
		if got["client_count"] != wantClients || got["deal_count"] != int64(1) || got["pipeline_baht"] != wantPipeline {
			t.Fatalf("%s CRM figures %v", site, got)
		}
		name, other := "North", "South"
		n, otherN := 1, 2
		if site == "SOUTH" {
			name, other = "South", "North"
			n, otherN = 2, 1
		}
		for _, surface := range []struct{ path, prefix string }{{"clients?q=Client-", "Client-"}, {"deals", "Deal-"}, {"inbox/overview", "Thread-"}} {
			got := call(12, "GET", base+surface.path, site, "", 200)
			want, hidden := []string{surface.prefix + name, surface.prefix + "Shared"}, []string{surface.prefix + other, surface.prefix + "Private", surface.prefix + "Foreign", surface.prefix + "Depot"}
			if surface.prefix == "Deal-" {
				// A telesale has no unassigned deal queue (20261231020300); Client-Shared stays readable through its
				// call-queue item.
				want, hidden = want[:1], append(hidden, "Deal-Shared")
			}
			require(got, want, hidden)
		}
		get := func(path string) string { t.Helper(); return call(12, "GET", base+path, site, "", 200) }
		require(get("telesale?view=queue"), []string{id(40 + n), id(43)}, []string{id(40 + otherN), id(44)})
		require(get("telesale"), []string{id(40 + n), id(43)}, []string{id(40 + otherN), id(44)})
		for _, stmt := range []string{"select name from public.contacts where org_id=$1 order by name", "select name from public.inbox_suggest_contacts($1,$2) order by name"} {
			args := []any{id(1)}
			if strings.Contains(stmt, "suggest_contacts") {
				args = append(args, id(50+n))
			}
			got := signedRows(12, stmt, args...)
			if len(got) != 2 {
				t.Fatalf("%s contact count %d", site, len(got))
			}
			require(strings.Join(got, " "), []string{"Contact-" + name, "Contact-Shared"}, nil)
		}
		if got := signedRows(12, "select name from public.inbox_suggest_contacts($1,$2)", id(1), id(50+otherN)); len(got) != 0 {
			t.Fatal("hidden source thread produced suggestions")
		}
		suggestions := signedRows(12, "select title from public.inbox_suggest_threads($1,$2)", id(1), id(50+n))
		require(strings.Join(suggestions, " "), []string{"Thread-Shared"}, []string{"Thread-" + other, "Thread-Private"})
		contextRows := signedRows(12, "select public.inbox_customer_context($1,$2)::text", id(1), id(53))
		if len(contextRows) != 1 || strings.Contains(contextRows[0], "Order-South") != (site == "SOUTH") {
			t.Fatalf("incorrect %s shared-contact order context", site)
		}
		get("inbox/thread?thread_id=" + id(50+n))
		call(12, "GET", base+"inbox/thread?thread_id="+id(50+otherN), site, "", 404)
		segments := get("crm")
		require(segments, []string{"Workspace contacts", "tag-" + strings.ToLower(name), "tag-shared"}, []string{"tag-private", "tag-foreign", "tag-" + strings.ToLower(other)})
		var overview struct {
			Data struct {
				Segments []struct {
					Name    string
					Matched int
				}
			}
		}
		if err = json.Unmarshal([]byte(segments), &overview); err != nil {
			t.Fatal(err)
		}
		for _, seg := range overview.Data.Segments {
			want := 2
			if seg.Name == "Thread tag" {
				want = 0
				if site == "SOUTH" {
					want = 1
				}
			}
			if seg.Matched != want {
				t.Fatalf("site %s segment %s matched %d, want %d", site, seg.Name, seg.Matched, want)
			}
		}
		if site == "NORTH" {
			require(get("clients"), []string{"Client-North", "Client-Shared", `"total":2`, `"has_more":false`}, []string{"AAA outside page", "sibling-tag"})
		}
		t.Logf("%s search, deals, inbox, contact-derived calls/queue and shared segment counts verified", site)
	}
	call(12, "GET", base+"clients", "NORTH", "", 409)
	call(12, "POST", base+"clients", "NORTH", `{"name":"Stale","phone":"0810000123"}`, 409)
	call(12, "POST", base+"clients", "SOUTH", `{"name":"Mismatch","phone":"0810000123","site_code":"NORTH"}`, 403)
	call(12, "POST", base+"deals", "SOUTH", `{"title":"Mismatch","owner_name":"Tester","value_satang":10,"site_code":"NORTH"}`, 403)
	call(12, "PATCH", base+"deals", "SOUTH", fmt.Sprintf(`{"id":%q,"stage":"won"}`, id(31)), 404)
	for _, site := range []string{"NORTH", "SOUTH"} {
		choose(12, site, 200)
		for _, table := range []string{"clients", "deals"} {
			body := fmt.Sprintf(`{"name":"Created-%s","phone":"0810000123"}`, site)
			if table == "deals" {
				body = fmt.Sprintf(`{"title":"Created-%s","owner_name":"Tester","value_satang":10}`, site)
			}
			got := call(12, "POST", base+table, site, body, 201)
			var created struct{ Item struct{ ID string } }
			if err := json.Unmarshal([]byte(got), &created); err != nil {
				t.Fatal(err)
			}
			var storedSite, owner string
			if err := db.QueryRow(ctx, "select site_code,owner::text from public."+table+" where id=$1", created.Item.ID).Scan(&storedSite, &owner); err != nil || storedSite != site || owner != id(12) {
				t.Fatalf("%s persisted site/owner mismatch: %s %v", table, storedSite, err)
			}
		}
	}
	choose(13, "NORTH", 200)
	require(call(13, "GET", base+"clients?q=Client-", "NORTH", "", 200), []string{"Client-Private", "Client-North", "Client-Shared"}, []string{"Client-South", "Client-Foreign"})
	choose(14, "NORTH", 200)
	require(call(14, "GET", base+"clients", "NORTH", "", 200), []string{"Client-Foreign"}, []string{"Client-North", "Client-South", "Client-Shared"})
	choose(15, "SOUTH", 200)
	if siteFigures(15, "SOUTH")() != nil {
		t.Fatal("unrelated grant exposed site totals")
	}
	call(15, "GET", base+"clients", "SOUTH", "", 403)
	call(15, "GET", base+"crm", "SOUTH", "", 403)
	if rows := signedRows(15, "select name from public.contacts where org_id=$1", id(1)); len(rows) != 0 {
		t.Fatal("unrelated role supplied site for shared contacts")
	}
	choose(15, "NORTH", 200)
	// A telesale with nothing assigned and no call-queue item sees no unassigned client (20261231020300).
	require(call(15, "GET", base+"clients?q=Client-", "NORTH", "", 200), nil, []string{"Client-Shared", "Client-South", "Client-Private"})
	if got := siteFigures(15, "NORTH")(); got["client_count"] != int64(0) || got["deal_count"] != int64(0) {
		t.Fatalf("unassigned CRM figures %v", got)
	}
	previous := siteFigures(12, "SOUTH")
	if previous() == nil {
		t.Fatal("missing CRM figures before revocation")
	}
	// The original requester revokes the signed binding while the tab is open.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "select set_config('request.jwt.claim.sub',$1,true)", id(10)); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "update public.staff_role_bindings set active=false,approved_by=null where org_id=$1 and user_id=$2", id(1), id(12)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if previous() != nil {
		t.Fatal("revoked user retained CRM figures")
	}
	call(12, "GET", base+"clients", "SOUTH", "", 409)
	call(12, "GET", base+"clients", "", "", 403)
	t.Log("Denied stale reads/writes, body site mismatch, cross-site deal edit, and foreign rows. Both create routes persisted the selected site and seller at each sibling.")
}
