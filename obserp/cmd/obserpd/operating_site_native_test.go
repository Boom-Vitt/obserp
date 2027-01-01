package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Item 63: a main branch with sub-branches, each member's saved operating site,
// and its enforcement on protected reads and writes, through a real daemon and
// PostgreSQL restart. The bundle must carry this branch's migrations.
func TestOperatingSiteNativeRestart(t *testing.T) {
	env := testEnv()
	root := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if root == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE to run the migrated native proof")
	}
	layout, err := bundle.Discover(root)
	if err != nil || layout.Postgres == "" {
		t.Fatalf("native bundle: %v", err)
	}
	ctx := t.Context()
	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_PG_PORT", port)
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.Hospital = "1"
	dir := filepath.Join(t.TempDir(), "pg")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bundle.StopPostgres(layout, dir) })
	if err := bundle.EnsurePostgres(ctx, layout, dir); err != nil {
		t.Fatal(err)
	}
	if err := bundle.EnsureSlimDatabase(ctx, layout, dir); err != nil {
		t.Fatal(err)
	}
	pw, err := os.ReadFile(dir + ".secrets/admin.password")
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, fmt.Sprintf("postgres://boombignose:%s@127.0.0.1:%s/boombignose?sslmode=disable", strings.TrimSpace(string(pw)), port))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var migrated bool
	if err := db.QueryRow(ctx, "select exists(select from public.erp_schema_migrations where filename='20261231006300_operating_site_hierarchy.sql')").Scan(&migrated); err != nil || !migrated {
		t.Fatalf("bundle lacks the operating-site migration: %v", err)
	}
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	code := func(err error) string {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return pgErr.Code
		}
		return fmt.Sprint(err)
	}
	// signed runs one statement in its own transaction as the given user.
	signed := func(user, q string, args ...any) error {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "select set_config('request.jwt.claim.sub',$1,true)", user); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	orgA, orgB, requester, checker := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	execSQL("update private.authentication_policy set totp_required=false where singleton")
	execSQL("insert into public.organizations(id,name,slug) values($1,'Item 63 A','item63-a'),($2,'Item 63 B','item63-b')", orgA, orgB)
	for i, u := range []string{requester, checker} {
		execSQL("insert into auth.users(id,email,email_confirmed_at) values($1,$2,now())", u, fmt.Sprintf("i63-admin%d@synthetic.test", i))
		execSQL("insert into public.memberships(org_id,user_id,role) values($1,$2,'owner')", orgA, u)
	}
	// Sites are created parentless, as existing rows are, then linked.
	execSQL("insert into public.org_sites values($1,'00000','A head office'),($1,'00001','A north'),($1,'00002','A south'),($1,'00009','A depot')", orgA)
	execSQL("update public.org_sites set parent_site_code='00000' where org_id=$1 and site_code in ('00001','00002')", orgA)
	execSQL("insert into public.org_sites values($1,'00000','B head office'),($1,'00005','B only')", orgB)
	execSQL("insert into public.org_branches(org_id,branch_code,name) values($1,'00000','A head office'),($1,'00001','A north'),($1,'00002','A south') on conflict do nothing", orgA)
	execSQL("insert into public.hospital_department_catalog values($1,'ICU','Test ward')", orgA)
	year := time.Now().In(time.FixedZone("ICT", 7*3600)).Year()
	execSQL("insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang) values($1,'00000','ICU',$2,10000000),($1,'00001','ICU',$2,10000000),($1,'00002','ICU',$2,10000000)", orgA, year)
	for _, pair := range [][2]string{{requester, checker}, {checker, requester}} {
		must(signed(pair[0], "insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes) values($1,$2,'owner','{00000}','{}')", orgA, pair[0]))
		must(signed(pair[1], "update public.staff_role_bindings set active=true,approved_by=$3 where org_id=$1 and user_id=$2", orgA, pair[0], pair[1]))
	}
	member := func(roles map[string][]string) (user, session string) {
		t.Helper()
		user, session = uuid.NewString(), uuid.NewString()
		execSQL("insert into auth.users(id,email,email_confirmed_at) values($1,$2,now())", user, user+"@synthetic.test")
		execSQL("insert into public.memberships(org_id,user_id,role) values($1,$2,'member')", orgA, user)
		execSQL("delete from public.user_roles where org_id=$1 and user_id=$2", orgA, user)
		for role, sites := range roles {
			execSQL("insert into public.user_roles(org_id,user_id,role_key) values($1,$2,$3)", orgA, user, role)
			must(signed(requester, "insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes) values($1,$2,$3,$4,'{ICU}')", orgA, user, role, sites))
			must(signed(checker, "update public.staff_role_bindings set active=true,approved_by=$4 where org_id=$1 and user_id=$2 and role_key=$3", orgA, user, role, checker))
		}
		execSQL("insert into auth.sessions(id,user_id,aal,not_after) values($1,$2,'aal1',now()+interval '1 hour')", session, user)
		return user, session
	}
	zero, zeroSession := member(nil)
	// procurement_mgr and buyer read products; dept_requester raises requisitions.
	child, childSession := member(map[string][]string{"procurement_mgr": {"00001"}, "dept_requester": {"00001"}})
	// Parent and sibling grants, on bindings that can be revoked separately.
	multi, multiSession := member(map[string][]string{"procurement_mgr": {"00000"}, "buyer": {"00002"}, "dept_requester": {"00000", "00002"}})
	multiSession2 := uuid.NewString()
	execSQL("insert into auth.sessions(id,user_id,aal,not_after) values($1,$2,'aal1',now()+interval '1 hour')", multiSession2, multi)
	execSQL(`insert into public.products(org_id,sku,name,type,is_stockable,home_branch) values
 ($1,'I63-ORG','Shared item','goods',false,null),($1,'I63-00000','Head office item','goods',false,'00000'),
 ($1,'I63-00001','North item','goods',false,'00001'),($1,'I63-00002','South item','goods',false,'00002'),
 ($1,'I63-GAUZE','Requisitioned gauze','goods',true,null)`, orgA)

	knowledgeUser, knowledgeSession := member(map[string][]string{"member": {"00001", "00002"}, "hr_manager": {"00001"}})
	configureKnowledgeFixtureModel(t, env)
	logins := map[string][2]string{"knowledge": {knowledgeUser, knowledgeSession}, "zero": {zero, zeroSession}, "child": {child, childSession}, "multi": {multi, multiSession}, "tab2": {multi, multiSession2}}
	tokens := map[string]string{}
	var rt *daemonRuntime
	start := func() {
		t.Helper()
		rt, err = buildDaemon(ctx, daemonConfig{Env: env, DataDir: dir, CookieMasterKey: testDaemonKey(63)}, "")
		if err != nil {
			t.Fatal(err)
		}
		secret, err := bundle.ReadLocalJWTSecret(dir)
		if err != nil {
			t.Fatal(err)
		}
		svc, err := nativeauth.NewService(nativeauth.ServiceConfig{Store: rt.authStore, HS256Key: secret})
		if err != nil {
			t.Fatal(err)
		}
		for name, login := range logins {
			tokens[name], err = svc.MintAccessJWT(nativeauth.UserRecord{ID: login[0], Email: login[0] + "@synthetic.test"}, nativeauth.SessionRecord{ID: login[1], UserID: login[0], AAL: erpwire.AAL1})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	start()
	defer func() { rt.Close() }()

	call := func(who, method, path, body, acting string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tokens[who])
		r.Header.Set("Content-Type", "application/json")
		if acting != "" {
			r.Header.Set(rpcutil.OperatingSiteHeader, acting)
		}
		w := httptest.NewRecorder()
		rt.server.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	// branches renders the directory as "state selected [code<parent* ...]"; * marks a choice.
	branches := func(who, method, body string, want int) string {
		t.Helper()
		path := "/api/v2/workspace/branches"
		if method == http.MethodPut {
			path += "/current"
		}
		status, raw := call(who, method, path, body, "")
		if status != want {
			t.Fatalf("%s %s %s = %d %s, want %d", who, method, body, status, raw, want)
		}
		if status != http.StatusOK {
			return ""
		}
		var v struct {
			OrgID    string  `json:"org_id"`
			Selected *string `json:"selected_site_code"`
			State    string  `json:"selection"`
			Remember bool    `json:"remembered"`
			Branches []struct {
				Code       string  `json:"site_code"`
				Name       string  `json:"name"`
				Parent     *string `json:"parent_site_code"`
				Selectable bool    `json:"selectable"`
			} `json:"branches"`
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil || v.OrgID != orgA {
			t.Fatalf("%s branches: %v %s", who, err, raw)
		}
		out := []string{v.State, "-"}
		if v.Remember {
			out[0] += "+remembered"
		}
		if v.Selected != nil {
			out[1] = *v.Selected
		}
		nodes := []string{}
		for _, b := range v.Branches {
			if !strings.HasPrefix(b.Name, "A ") {
				t.Fatalf("%s sees another organization's site: %s", who, raw)
			}
			node := b.Code
			if b.Parent != nil {
				node += "<" + *b.Parent
			}
			if b.Selectable {
				node += "*"
			}
			nodes = append(nodes, node)
		}
		return strings.Join(out, " ") + " [" + strings.Join(nodes, " ") + "]"
	}
	expect := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	// products lists the visible SKUs, or the error status.
	products := func(who, acting string) string {
		t.Helper()
		status, raw := call(who, http.MethodGet, "/api/v2/ops/products", "", acting)
		if status != http.StatusOK {
			return fmt.Sprintf("%d %s", status, strings.TrimSpace(raw))
		}
		seen := []string{}
		for _, sku := range []string{"I63-ORG", "I63-00000", "I63-00001", "I63-00002"} {
			if strings.Contains(raw, `"`+sku+`"`) {
				seen = append(seen, sku)
			}
		}
		return strings.Join(seen, " ")
	}
	var raised int
	// requisition raises one requisition and fails unless the status is want.
	requisition := func(who, site, acting string, want int) {
		t.Helper()
		raised++
		body := fmt.Sprintf(`{"id":"I63-PR-%d","site_code":%q,"department_code":"ICU","sku":"I63-GAUZE","qty":1,"unit_price_satang":100}`, raised, site)
		status, raw := call(who, http.MethodPost, "/api/v2/erp/procurement/requisitions", body, acting)
		if status != want {
			t.Fatalf("%s requisition at %s acting %q = %d %s, want %d", who, site, acting, status, raw, want)
		}
	}
	const stale = `409 {"error":"operating_site_changed"}`

	verifyKnowledgeRestart := exerciseKnowledgeSites(t, &rt, execSQL, call, orgA, orgB, requester, knowledgeUser)

	// Zero grants.
	expect(branches("zero", http.MethodGet, "", 200), "none - []")
	branches("zero", http.MethodPut, `{"site_code":"00000"}`, 403)
	if got := products("zero", ""); !strings.HasPrefix(got, "403") {
		t.Fatalf("zero grants read products: %s", got)
	}

	// Child-only grant.
	expect(branches("child", http.MethodGet, "", 200), "only_grant 00001 [00000 00001<00000*]")
	branches("child", http.MethodPut, `{"site_code":"00000"}`, 403) // a parent link grants nothing
	expect(products("child", ""), "I63-ORG I63-00001")
	expect(products("child", "00001"), "I63-ORG I63-00001")
	requisition("child", "00000", "", 403)
	requisition("child", "00001", "00001", 200)

	// Parent and sibling grants.
	expect(branches("multi", http.MethodGet, "", 200), "none - [00000* 00002<00000*]")
	expect(products("multi", "*"), "I63-ORG I63-00000 I63-00002")
	requisition("multi", "00002", "*", 200)
	branches("multi", http.MethodPut, `{"site_code":"00001"}`, 403)
	branches("multi", http.MethodPut, `{"site_code":"00005"}`, 403)
	branches("multi", http.MethodPut, `{"site_code":"00009"}`, 403)
	expect(branches("multi", http.MethodPut, `{"site_code":"00002"}`, 200), "saved 00002 [00000* 00002<00000*]")
	// The sign-in picker can remember the all-branches view; a later switch keeps the flag.
	expect(branches("multi", http.MethodPut, `{"site_code":null,"remember":true}`, 200), "none+remembered - [00000* 00002<00000*]")
	expect(products("multi", "*"), "I63-ORG I63-00000 I63-00002")
	expect(branches("multi", http.MethodPut, `{"site_code":"00002"}`, 200), "saved+remembered 00002 [00000* 00002<00000*]")
	expect(branches("multi", http.MethodPut, `{"site_code":"00002","remember":false}`, 200), "saved 00002 [00000* 00002<00000*]")

	// Switched and stale tabs.
	expect(products("multi", "*"), stale)
	expect(products("tab2", "*"), stale)
	expect(products("multi", "00002"), "I63-ORG I63-00002")
	expect(branches("tab2", http.MethodGet, "", 200), "saved 00002 [00000* 00002<00000*]")
	// dept_requester covers both sites; the selection leaves only 00002.
	requisition("multi", "00000", "00002", 403)
	requisition("multi", "00002", "00002", 200)
	requisition("multi", "00002", "*", 409)
	// Switch back from the other session; the first tab is now stale.
	expect(branches("tab2", http.MethodPut, `{"site_code":"00000"}`, 200), "saved 00000 [00000* 00002<00000*]")
	expect(products("multi", "00002"), stale)
	expect(products("multi", "00000"), "I63-ORG I63-00000")
	requisition("multi", "00000", "00000", 200)
	requisition("multi", "00002", "00000", 403)
	expect(products("multi", ""), "I63-ORG I63-00000") // legacy callers get the selection too
	expect(branches("multi", http.MethodGet, "", 200), "saved 00000 [00000* 00002<00000*]")
	expect(branches("multi", http.MethodPut, `{"site_code":null}`, 200), "none - [00000* 00002<00000*]")
	expect(products("multi", "*"), "I63-ORG I63-00000 I63-00002")
	expect(branches("multi", http.MethodPut, `{"site_code":"00002"}`, 200), "saved 00002 [00000* 00002<00000*]")

	// Hierarchy integrity and organization isolation.
	for q, want := range map[string]string{
		"update public.org_sites set parent_site_code='00005' where org_id=$1 and site_code='00002'": "23503",
		"update public.org_sites set parent_site_code='00001' where org_id=$1 and site_code='00000'": "23514",
		"update public.org_sites set parent_site_code='00001' where org_id=$1 and site_code='00001'": "23514",
	} {
		if _, err := db.Exec(ctx, q, orgA); code(err) != want {
			t.Fatalf("%s: %v, want %s", q, err, want)
		}
	}
	if got := code(signed(multi, "select public.select_operating_site($1,'00005')", orgB)); got != "42501" {
		t.Fatalf("other organization's choice: %s", got)
	}
	if got := code(signed(multi, "select public.select_operating_site($1,'00001')", orgA)); got != "42501" {
		t.Fatalf("ungranted choice: %s", got)
	}

	// Daemon and database restart.
	rt.Close()
	if err := bundle.StopPostgres(layout, dir); err != nil {
		t.Fatal(err)
	}
	if err := bundle.EnsurePostgres(ctx, layout, dir); err != nil {
		t.Fatal(err)
	}
	db.Reset()
	start()
	verifyKnowledgeRestart()
	expect(branches("multi", http.MethodGet, "", 200), "saved 00002 [00000* 00002<00000*]")
	expect(products("multi", "00002"), "I63-ORG I63-00002")
	// Revoking every binding on the chosen site falls back to the one remaining grant.
	must(signed(requester, "update public.staff_role_bindings set active=false,approved_by=null where org_id=$1 and user_id=$2 and role_key in ('buyer','dept_requester')", orgA, multi))
	expect(branches("multi", http.MethodGet, "", 200), "only_grant 00000 [00000*]")
	expect(products("multi", "00002"), stale)
	expect(products("tab2", "00000"), "I63-ORG I63-00000")
	branches("multi", http.MethodPut, `{"site_code":"00002"}`, 403)
	requisition("multi", "00000", "00000", 403)
}
