package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// The executive planner on migrated PostgreSQL: an owner or admin without a binding is org-wide under
// private.erp_scope_allows, so it plans for every site and team; a bound site_exec keeps only the
// pair its binding signs; a role without planner rights is refused.
func TestPlannerOwnerScopesNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/planner_scopes.sql")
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
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'planner%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(58)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	org := "c0580000-0000-4000-8000-000000000001"
	users := map[string]string{"owner": "planner10", "admin": "planner11", "exec": "planner12", "buyer": "planner14"}
	cookies := map[string]*http.Cookie{}
	for who, login := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": login + "@synthetic.invalid", "password": password}, nil)
		readAllClose(t, res)
		if cookies[who] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[who] == nil {
			t.Fatalf("login %s returned %d", who, res.StatusCode)
		}
	}
	call := func(who, method, path, body string, want int) []byte {
		t.Helper()
		r, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookies[who])
		r.AddCookie(&http.Cookie{Name: "active_org", Value: org})
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		raw := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s %s %s = %d, want %d: %s", who, method, path, res.StatusCode, want, raw)
		}
		return raw
	}
	type plannerRead struct {
		Scopes []struct {
			Site      string
			Team      string
			CanCreate bool `json:"can_create"`
		}
		Plans []struct{ ID, Title string }
	}
	read := func(who string) (out plannerRead, pairs string) {
		t.Helper()
		if err := json.Unmarshal(call(who, "GET", "/api/v2/ops/plans", "", 200), &out); err != nil {
			t.Fatal(err)
		}
		var list []string
		for _, s := range out.Scopes {
			list = append(list, fmt.Sprintf("%s/%s:%t", s.Site, s.Team, s.CanCreate))
		}
		return out, strings.Join(list, " ")
	}
	for _, who := range []string{"owner", "admin"} {
		if _, got := read(who); got != "N/FIN:true N/OPS:true S/FIN:true S/OPS:true" {
			t.Fatalf("%s scopes %q, want every site and team", who, got)
		}
	}
	if _, got := read("exec"); got != "N/OPS:true" {
		t.Fatalf("site_exec scopes %q, want only its signed N/OPS", got)
	}
	call("buyer", "GET", "/api/v2/ops/plans", "", 403)

	step := `[{"id":"s1","title":"ตรวจรับเครื่องมือแพทย์","person":"c0580000-0000-4000-8000-000000000013","team":"OPS"}]`
	call("owner", "POST", "/api/v2/ops/plans", `{"revision":0,"title":"SWEEP-แผนสาขาเหนือ","site":"N","team":"OPS","shared":true,"steps":`+step+`,"edges":[]}`, 201)
	if plans, _ := read("owner"); len(plans.Plans) != 1 || plans.Plans[0].Title != "SWEEP-แผนสาขาเหนือ" {
		t.Fatalf("owner's saved plan after reload: %+v", plans.Plans)
	}
	call("buyer", "POST", "/api/v2/ops/plans", `{"revision":0,"title":"x","site":"N","team":"OPS","shared":true,"steps":`+step+`,"edges":[]}`, 403)

	// Archiving a plan is for the owner and admins alone; an archived plan leaves the list and can no longer
	// be opened or saved, and the audit log names who archived it.
	plans, _ := read("owner")
	archive := `{"id":"` + plans.Plans[0].ID + `"}`
	call("exec", "POST", "/api/v2/ops/plans/archive", archive, 403)
	call("buyer", "POST", "/api/v2/ops/plans/archive", archive, 403)
	call("admin", "POST", "/api/v2/ops/plans/archive", `{"id":"c0580000-0000-4000-8000-000000000999"}`, 404)
	call("owner", "POST", "/api/v2/ops/plans/archive", archive, 200)
	call("owner", "POST", "/api/v2/ops/plans/archive", archive, 200) // already archived: no second audit entry
	if plans, _ := read("admin"); len(plans.Plans) != 0 {
		t.Fatalf("archived plan still listed: %+v", plans.Plans)
	}
	call("owner", "GET", "/api/v2/ops/plans?id="+plans.Plans[0].ID, "", 403)
	call("owner", "PUT", "/api/v2/ops/plans?id="+plans.Plans[0].ID, `{"revision":1,"title":"SWEEP-แผนสาขาเหนือ","site":"N","team":"OPS","shared":true,"steps":`+step+`,"edges":[]}`, 403)
	var audit string
	if err := db.QueryRow(ctx, `select string_agg(entity||':'||right(actor_id::text,2)||':'||summary, ' ') from public.audit_log
		where action='archived' and entity_id=$1::uuid`, plans.Plans[0].ID).Scan(&audit); err != nil || audit != "plan:10:Archived plan SWEEP-แผนสาขาเหนือ" {
		t.Fatalf("plan archive audit %q (%v)", audit, err)
	}
}
