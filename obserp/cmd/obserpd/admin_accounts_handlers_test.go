package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAdminAccountLifecycle(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	c := &http.Client{}
	owner := loginUserForFrontier(t, c, ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	call := accountCaller(t, ts)
	const accounts = "/api/v2/workspace/accounts"
	const policy = "/api/v2/workspace/it-policy"
	const bots = "/api/v2/ai/bots"
	addBotTestMember(t, rt, "it-admin@test.local", "IT-Staff-2026!", "technology_ops", []string{"assistant:access", "assistant:create"})
	it := loginUserForFrontier(t, c, ts.URL, "it-admin@test.local", "IT-Staff-2026!")
	staff := map[string]any{"name": "Staff", "email": "staff@test.local", "roles": []string{"sales"}, "base_role": "member", "credential_mode": "temp_password", "mfa_mode": "enroll_first_login"}
	call(it, "POST", accounts, staff, 403)
	call(it, "PATCH", policy, map[string]any{"it_can_create_staff_accounts": true}, 403)
	call(owner, "PATCH", policy, map[string]any{"it_can_create_staff_accounts": true, "it_can_create_bots": false}, 200)
	call(it, "POST", bots, map[string]any{"name": "Denied"}, 403)
	staff["roles"] = []string{"technology_ops"}
	call(it, "POST", accounts, staff, 403)
	staff["roles"] = []string{"sales"}
	staff["bot_ids"] = []string{uuid.NewString()}
	call(it, "POST", accounts, staff, 403)
	delete(staff, "bot_ids")
	created := call(it, "POST", accounts, staff, 201)
	password := created["temp_password"].(string)
	if validateSignupPassword(password) != "" {
		t.Fatal("weak temporary password")
	}
	id := created["member"].(map[string]any)["id"].(string)
	call(owner, "POST", accounts, staff, 409)
	user := loginUserForFrontier(t, c, ts.URL, "staff@test.local", password)
	sibling := loginUserForFrontier(t, c, ts.URL, "staff@test.local", password)
	if call(user, "GET", "/api/auth/session", nil, 200)["must_change_password"] != true {
		t.Fatal("missing first-login flag")
	}
	call(user, "GET", bots, nil, 403)
	call(user, "POST", "/api/auth/change-password", map[string]any{"new_password": "Staff-Changed-2026!"}, 200)
	if call(user, "GET", "/api/auth/session", nil, 200)["must_change_password"] != false {
		t.Fatal("first-login flag remained")
	}
	call(sibling, "GET", "/api/auth/session", nil, 401)
	call(user, "GET", accounts, nil, 403)
	call(owner, "PATCH", accounts+"/"+id+"/roles", map[string]any{"roles": []string{"warehouse"}, "base_role": "member"}, 200)
	if call(owner, "PATCH", accounts+"/"+id+"/status", map[string]any{"active": false}, 200)["sessions_revoked"].(float64) < 1 {
		t.Fatal("session remained")
	}
	call(user, "GET", "/api/auth/session", nil, 401)
	call(owner, "PATCH", accounts+"/"+id+"/status", map[string]any{"active": true}, 200)
	if call(owner, "PATCH", accounts+"/"+fixtureUserID+"/status", map[string]any{"active": false}, 422)["error"] != "demote_owner_before_suspend" {
		t.Error("owner must be demoted before suspension")
	}
	if call(owner, "PATCH", accounts+"/"+fixtureUserID+"/roles", map[string]any{"base_role": "member", "roles": []string{"member"}}, 422)["error"] != "last_owner_protected" {
		t.Error("last owner demotion allowed")
	}
	staff["email"] = "invite@test.local"
	staff["credential_mode"] = "invite_link"
	staff["mfa_mode"] = "exempt_demo_guest"
	call(it, "POST", accounts, staff, 403)
	call(owner, "POST", accounts, staff, 403)
	staff["mfa_mode"] = "enroll_first_login"
	invite := call(owner, "POST", accounts, staff, 201)
	if invite["invite_path"] != "/invite#token="+invite["invite_token"].(string) {
		t.Error("invite must use URL fragment")
	}
	redeem := map[string]any{"token": invite["invite_token"], "new_password": "Invited-Staff-2026!"}
	call(nil, "POST", "/api/auth/invite/redeem", redeem, 200)
	call(nil, "POST", "/api/auth/invite/redeem", redeem, 422)
	call(it, "GET", "/api/v2/workspace/it-audit", nil, 403)
	call(owner, "GET", "/api/v2/workspace/it-audit", nil, 200)
	guest := loginUserForFrontier(t, c, ts.URL, "invite@test.local", "Invited-Staff-2026!")
	rt.memAuth.SetTOTPRequired(true)
	if info := call(guest, "GET", "/api/auth/session", nil, 401); info["error"] != "enrollment_required" {
		t.Fatal("enrollment required")
	}
}

func accountCaller(t *testing.T, ts *httptest.Server) func(*http.Cookie, string, string, any, int) map[string]any {
	c := ts.Client()
	return func(cookie *http.Cookie, method, path string, body any, status int) map[string]any {
		t.Helper()
		r := doSameOriginReq(t, c, method, ts.URL, path, body, cookie)
		raw := readAllClose(t, r)
		if r.StatusCode != status {
			t.Fatalf("%s %s = %d want %d", method, path, r.StatusCode, status)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
}

func TestAdminAccountNativePostgres(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/owner_grants.sql")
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
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email='g2o10@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	call := accountCaller(t, ts)
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, "g2o10@synthetic.invalid", password)
	const accounts = "/api/v2/workspace/accounts"
	const bots = "/api/v2/ai/bots"
	call(owner, "PATCH", "/api/v2/workspace/it-policy", map[string]bool{"it_can_train_bots": false}, 200)
	itReq := map[string]any{"name": "IT admin", "email": "new-it@synthetic.invalid", "base_role": "member", "roles": []string{"technology_ops"}, "credential_mode": "invite_link", "mfa_mode": "enroll_first_login"}
	invite := call(owner, "POST", accounts, itReq, 201)
	call(nil, "POST", "/api/auth/invite/redeem", map[string]any{"token": invite["invite_token"], "new_password": "Native-IT-2026!"}, 200)
	it := loginUserForFrontier(t, ts.Client(), ts.URL, itReq["email"].(string), "Native-IT-2026!")
	const draft = "/api/v2/erp/dms/draft"
	dmsInput := map[string]any{"code": "SOP-TEST", "version": 1, "title": "Procedure", "department": "OPS", "body": "Synthetic"}
	call(it, "POST", draft, dmsInput, 403)
	call(owner, "POST", draft, map[string]string{"version": "bad"}, 400)
	if out := call(owner, "POST", draft, dmsInput, 501); len(out) != 1 || out["error"] != "dms_publication_unavailable" {
		t.Fatal("expected a sanitized unavailable response")
	}
	flags := call(it, "GET", bots, nil, 200)
	if flags["can_create"] != true || flags["is_it_admin"] != true || flags["can_publish"] != false {
		t.Fatal("wrong IT flags")
	}
	itBot := call(it, "POST", bots, map[string]string{"name": "Governed"}, 201)["item"].(map[string]any)["id"].(string)
	call(it, "PATCH", bots+"/"+itBot, map[string]any{"revision": 0, "name": "IT edited"}, 200)
	call(it, "DELETE", bots+"/"+itBot, nil, 200)
	bot := call(owner, "POST", bots, map[string]string{"name": "Private by default"}, 201)["item"].(map[string]any)["id"].(string)
	req := map[string]any{"name": "IT", "email": "new-staff@synthetic.invalid", "base_role": "member", "roles": []string{"sales"}, "credential_mode": "temp_password", "mfa_mode": "enroll_first_login", "bot_ids": []string{bot}}
	created := call(owner, "POST", accounts, req, 201)
	call(owner, "POST", accounts, req, 409)
	member := created["member"].(map[string]any)
	id := member["id"].(string)
	if member["must_change_password"] != true || len(member["bot_ids"].([]any)) != 1 {
		t.Fatal("missing initial grants or gate")
	}
	user := loginUserForFrontier(t, ts.Client(), ts.URL, req["email"].(string), created["temp_password"].(string))
	sibling := loginUserForFrontier(t, ts.Client(), ts.URL, req["email"].(string), created["temp_password"].(string))
	siblingID := call(sibling, "GET", "/api/auth/session", nil, 200)["session_id"]
	call(user, "GET", bots, nil, 403)
	call(user, "POST", "/api/auth/change-password", map[string]string{"new_password": "Native-Changed-2026!"}, 200)
	call(user, "GET", bots+"/"+bot, nil, 200)
	call(sibling, "GET", "/api/auth/session", nil, 401)
	var activeTokens int
	if err := db.QueryRow(ctx, "select count(*) from auth.refresh_tokens where session_id=$1 and not revoked", siblingID).Scan(&activeTokens); err != nil || activeTokens != 0 {
		t.Fatalf("sibling refresh tokens still active: %d, %v", activeTokens, err)
	}
	call(owner, "PUT", bots+"/"+bot+"/acl", map[string]any{"entries": []any{}}, 200)
	call(user, "GET", bots+"/"+bot, nil, 404)
	call(owner, "PATCH", accounts+"/"+id+"/roles", map[string]any{"base_role": "member", "roles": []string{"warehouse"}}, 200)
	state := call(owner, "PATCH", accounts+"/"+id+"/status", map[string]bool{"active": false}, 200)
	if state["sessions_revoked"].(float64) < 1 {
		t.Fatal("no sessions revoked")
	}
	call(user, "GET", "/api/auth/session", nil, 401)
	call(owner, "PATCH", accounts+"/"+id+"/status", map[string]bool{"active": true}, 200)
	link := call(owner, "POST", accounts+"/"+id+"/reset-password", map[string]string{"credential_mode": "invite_link"}, 200)
	if link["invite_path"] != "/invite#token="+link["invite_token"].(string) {
		t.Error("reset link must use URL fragment")
	}
	redeem := map[string]any{"token": link["invite_token"], "new_password": "Reset-Native-2026!"}
	call(nil, "POST", "/api/auth/invite/redeem", redeem, 200)
	call(nil, "POST", "/api/auth/invite/redeem", redeem, 422)
	if len(call(owner, "GET", "/api/v2/workspace/it-audit?limit=50", nil, 200)["items"].([]any)) < 6 {
		t.Fatal("missing governance audit")
	}
}

func TestITPolicyExemptionsAreMemberOnly(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	call := accountCaller(t, ts)
	for _, role := range []string{"owner", "admin", "technology_ops"} {
		base := role
		if role == "technology_ops" {
			base = "member"
		}
		call(owner, "POST", "/api/v2/workspace/accounts", map[string]any{"email": "restricted@test.local", "name": "Denied", "base_role": base, "roles": []string{role}, "mfa_mode": "exempt_demo_guest", "credential_mode": "invite_link"}, 403)
	}
	id := addBotTestMember(t, rt, "restricted@test.local", "Restricted-Staff-2026!", "technology_ops", []string{"assistant:access"})
	rt.memAuth.mu.Lock()
	for _, uid := range []string{id, fixtureUserID} {
		u := rt.memAuth.users[uid]
		u.MFAMode = nativeauth.GuestMFA
		rt.memAuth.users[uid] = u
	}
	rt.memAuth.mu.Unlock()
	rt.memAuth.SetTOTPRequired(true)
	for email, pass := range map[string]string{"restricted@test.local": "Restricted-Staff-2026!", fixtureEmail: "test-sovereign-pass-2026!"} {
		res := call(nil, "POST", "/api/auth/login", map[string]string{"email": email, "password": pass}, 403)
		if res["error"] != "mfa_required" || res["mfa_mode"] != "enroll_first_login" {
			t.Fatal("privileged exemption accepted")
		}
	}
}

func TestAdminAccountOwnerMustBeDemotedBeforeSuspend(t *testing.T) {
	_, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	call := accountCaller(t, ts)
	const accounts = "/api/v2/workspace/accounts"
	req := map[string]any{"name": "Second owner", "email": "second-owner@test.local", "base_role": "owner", "roles": []string{"owner"}, "credential_mode": "invite_link", "mfa_mode": "enroll_first_login"}
	res := call(owner, "POST", accounts, req, 201)
	if res["invite_path"] != "/invite#token="+res["invite_token"].(string) {
		t.Error("invite must use URL fragment")
	}
	id := res["member"].(map[string]any)["id"].(string)
	call(nil, "POST", "/api/auth/invite/redeem", map[string]any{"token": res["invite_token"], "new_password": "Owner-Joined-2026!"}, 200)
	if call(owner, "PATCH", accounts+"/"+id+"/status", map[string]bool{"active": false}, 422)["error"] != "demote_owner_before_suspend" {
		t.Fatal("wrong owner suspension error")
	}
	call(owner, "PATCH", accounts+"/"+id+"/roles", map[string]any{"base_role": "member", "roles": []string{"sales"}}, 200)
	call(owner, "PATCH", accounts+"/"+id+"/status", map[string]bool{"active": false}, 200)
}

func TestAdminAccountUnsupportedStore(t *testing.T) {
	rt := daemonRuntime{authStore: &memoryAuthStore{}}
	a := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	r := httptest.NewRequest("POST", "/api/v2/workspace/accounts", nil)
	w := httptest.NewRecorder()
	rt.workspaceAccounts(r.Context(), w, r, a, "accounts", defaultITPolicy(), time.Now())
	var body map[string]string
	if w.Code != http.StatusServiceUnavailable || json.Unmarshal(w.Body.Bytes(), &body) != nil || body["error"] != "auth_unavailable" {
		t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
	}
}

func TestG22AdminSpeedACL(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	call := accountCaller(t, ts)
	call(owner, "PATCH", "/api/v2/workspace/it-policy", map[string]bool{"it_can_train_bots": false, "it_can_manage_external_apis": false}, 200)
	bot := call(owner, "GET", "/api/v2/ai/bots", nil, 200)["items"].([]any)[0].(map[string]any)["id"].(string)
	for _, role := range []string{"admin", "member", "internal_audit", "grp_exec", "grp_cfo", "site_exec"} {
		t.Run(role, func(t *testing.T) {
			email := role + "@speed.local"
			uid := addBotTestMember(t, rt, email, "Staff-Role-2026!", role, []string{"assistant:access"})
			if role == "admin" {
				rt.memAuth.mu.Lock()
				m := rt.memAuth.memberships[uid]
				m.Role = erpwire.Admin
				rt.memAuth.memberships[uid] = m
				rt.memAuth.mu.Unlock()
			}
			user := loginUserForFrontier(t, ts.Client(), ts.URL, email, "Staff-Role-2026!")
			call := accountCaller(t, ts)
			want := 200
			if role == "member" || role == "internal_audit" {
				want = 403
			}
			for _, p := range []string{"analytics/speed", "analytics/baselines", "feedback/summary"} {
				call(user, "GET", "/api/v2/ai/"+p, nil, want)
			}
			if role != "admin" {
				want = 403
				call(user, "PUT", "/api/v2/ai/analytics/baselines", map[string]any{}, 403)
			}
			for _, p := range []string{"data-factory/ingest", "data-factory/connectors", "bots/" + bot + "/versions"} {
				call(user, "GET", "/api/v2/ai/"+p, nil, want)
			}
		})
	}
}

func TestG22AdminDirectoryAndAudit(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	call := accountCaller(t, ts)
	uid := addBotTestMember(t, rt, "scope@directory.local", "Staff-Role-2026!", "member", []string{"assistant:access"})
	call(owner, "PATCH", "/api/v2/workspace/it-policy", map[string]bool{"it_can_train_bots": false}, 200)
	if stringValue(call(owner, "GET", "/api/v2/workspace/it-audit", nil, 200)["items"].([]any)[0].(map[string]any)["actor_name"]) == "" {
		t.Error("missing audit name")
	}
	rt.memERP.mu.Lock()
	rt.memERP.tables["staff_role_bindings"] = []erpwire.Row{{"org_id": fixtureOrgID, "user_id": uid, "active": true, "site_codes": []string{"NORTH"}}, {"org_id": fixtureOrgID, "user_id": uid, "active": false, "site_codes": []string{"OLD"}}}
	bot := uuid.NewString()
	rt.memERP.tables["ai_bots"] = append(rt.memERP.tables["ai_bots"], erpwire.Row{"org_id": fixtureOrgID, "visibility": "org", "id": bot})
	rt.memERP.mu.Unlock()
	dir := call(owner, "GET", "/api/v2/workspace/accounts", nil, 200)
	for _, raw := range dir["members"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == uid {
			if sites := parseJSONStringSlice(m["site_codes"]); len(sites) != 1 || sites[0] != "NORTH" {
				t.Error("wrong sites", sites)
			}
			if !slices.Contains(parseJSONStringSlice(m["bot_ids"]), bot) {
				t.Error("org bot missing")
			}
			return
		}
	}
	t.Fatal("missing member")
}

func TestG22PublicationWithholdingAndAudit(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	t.Run("Publication", func(t *testing.T) {
		call := accountCaller(t, ts)
		const path = "/api/v2/erp/dms/publications"
		if call(owner, "GET", "/api/auth/session", nil, 200)["has_published_documents"] != false {
			t.Error("expected publication flag false")
		}
		if items, ok := call(owner, "GET", path, nil, 200)["items"].([]any); !ok || len(items) != 0 {
			t.Fatal(items)
		}
		seedPublicationSignature(rt, "SOP-PHA-003", 1, -500)
		seedPublicationSignature(rt, "SOP-PHA-003", 3, -10)
		seedPublicationSignature(rt, "UNKNOWN", 1, -100)
		if call(owner, "GET", "/api/auth/session", nil, 200)["has_published_documents"] != false {
			t.Error("unmatched or superseded signatures counted as publications")
		}
		seedPublicationSignature(rt, "SOP-PHA-003", 2, -110)
		if call(owner, "GET", "/api/auth/session", nil, 200)["has_published_documents"] != true {
			t.Error("missing publications")
		}
		got := call(owner, "GET", path, nil, 200)["items"].([]any)
		if len(got) != 1 || got[0].(map[string]any)["id"] != "SOP-PHA-003:2" || got[0].(map[string]any)["department"] != "PHARMACY" {
			t.Fatal(got)
		}
	})
	t.Run("Withholding", func(t *testing.T) {
		got := accountCaller(t, ts)(owner, "GET", "/api/v2/erp/tax/withholding", nil, 200)
		if got["period"] != rt.now().In(bangkokTime).Format("2006-01") {
			t.Fatal(got)
		}
	})
	t.Run("Audit", func(t *testing.T) {
		if _, ok := accountCaller(t, ts)(owner, "GET", "/api/v2/orm/audit", nil, 200)["items"].([]any); !ok {
			t.Error("missing audit array")
		}
	})
}

// Match the demonstration book's signed content, including its revision date.
func seedPublicationSignature(rt *daemonRuntime, code string, version, day int) {
	rt.memERP.mu.Lock()
	defer rt.memERP.mu.Unlock()
	rt.memERP.tables["dms_document_versions"] = append(rt.memERP.tables["dms_document_versions"], erpwire.Row{
		"org_id": fixtureOrgID, "document_code": code, "version": version, "approved_by": fixtureUserID,
		"content_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("demo:%s:%d", code, day)))),
	})
}

func TestG22PublicationDepartment(t *testing.T) {
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	member := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Member, erpwire.RoleGrant{RoleKey: "quality_dms", Permissions: []string{"dms:access"}, DepartmentCodes: []string{"ICU", "ER"}})
	seedPublicationSignature(rt, "SOP-PHA-003", 2, -110) // active, different department
	seedPublicationSignature(rt, "SOP-ER-007", 1, -2)    // approved, not activated
	seedPublicationSignature(rt, "SOP-ICU-001", 2, -2)   // draft
	payload := map[string]any{}
	if err := rt.addCustomSession(t.Context(), member, payload); err != nil || payload["has_published_documents"] != false {
		t.Errorf("no active publication in scope, got %v, %v", payload, err)
	}
	seedPublicationSignature(rt, "SOP-ICU-001", 1, -410)
	items, err := rt.approvedDocuments(t.Context(), nil, member, false)
	if err != nil || len(items) != 1 || items[0]["id"] != "SOP-ICU-001:1" || items[0]["department"] != "ICU" {
		t.Fatalf("publications = %v, %v", items, err)
	}
}

func TestG22SessionPublicationFailure(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://localhost/unused?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close() // Fail BeginTx without connecting to a database.
	rt := daemonRuntime{now: time.Now, appPool: pool}
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	payload := map[string]any{}
	if err := rt.addCustomSession(t.Context(), owner, payload); err != nil || payload["has_published_documents"] != false {
		t.Fatalf("optional publication lookup failed session: %v, %v", payload, err)
	}
}

func TestG22AdminPrivateIngest(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	uid := addBotTestMember(t, rt, "admin@review.local", "Staff-Role-2026!", "admin", []string{"assistant:access"})
	m, _ := rt.memAuth.membership(uid)
	m.Role = erpwire.Admin
	rt.memAuth.SetMembership(m)
	admin := loginUserForFrontier(t, ts.Client(), ts.URL, "admin@review.local", "Staff-Role-2026!")
	call := accountCaller(t, ts)
	const path = "/api/v2/ai/data-factory/ingest"
	a := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	rt.recordChatToDataFactory(a, "", "What are opening hours?", "Nine", true)
	rt.dfJobWG.Wait()
	items := call(owner, "GET", path, nil, 200)["items"].([]any)
	if len(items) != 1 {
		t.Fatal(items)
	}
	item := path + "/" + items[0].(map[string]any)["id"].(string)
	check := func(count, status int) {
		t.Helper()
		if got := len(call(admin, "GET", path, nil, 200)["items"].([]any)); got != count {
			t.Errorf("admin saw %d examples, want %d", got, count)
		}
		call(admin, "PATCH", item, erpwire.Row{"status": "approved"}, status)
	}
	check(0, 404)
	call(owner, "PATCH", item, erpwire.Row{"share_with_org": true}, 200)
	check(1, 200)
	call(owner, "PATCH", "/api/v2/workspace/it-policy", erpwire.Row{"it_can_view_staff_chats_redacted": false}, 200)
	check(0, 404)
}

func TestG22PublicationSignaturesPostgres(t *testing.T) {
	if os.Getenv("OBSERP_PG_BIN") == "" || os.Getenv("OBSERP_NATIVE_TEST_BUNDLE") == "" {
		t.Skip("requires migrated native PostgreSQL")
	}
	ctx := t.Context()
	db := useTestDatabase(t)
	admin, err := pgxpool.New(ctx, db.adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	app, err := pgxpool.New(ctx, db.appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	org, one, two := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("insert into auth.users(id) values($1),($2)", one, two)
	exec("insert into auth.sessions(id,user_id,created_at,updated_at) select id,id,now(),now() from auth.users where id in ($1,$2)", one, two)
	session := func(user string) context.Context {
		return kernel.WithSession(ctx, kernel.SessionTokens{SessionID: user, UserID: user, AccessToken: "test"})
	}
	exec("insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) select gen_random_uuid(),id,'totp','verified',now(),now() from auth.users where id in ($1,$2)", one, two)
	exec("insert into public.organizations(id,name,slug) values($1,'DMS','publication-test')", org)
	exec("insert into public.memberships(org_id,user_id,role) values($1,$2,'member'),($1,$3,'owner')", org, one, two)
	exec("insert into public.user_roles(org_id,user_id,role_key) values($1,$2,'quality_dms')", org, one)
	rt := daemonRuntime{now: time.Now, appPool: app}
	registerERPParityRoutes(map[string]http.Handler{}, &rt, true)
	author := mustFrontierActor(t, one, org, "DMS", erpwire.Member, erpwire.RoleGrant{RoleKey: "quality_dms", Permissions: []string{"dms:access", "dms:create"}})
	checker := mustFrontierActor(t, two, org, "DMS", erpwire.Owner, ownerGrant())
	sign := func(actor erpwire.Actor, sql string) {
		t.Helper()
		if err := rt.withInboxAuthTx(session(actor.UserID()), nil, actor, false, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, org)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	sign(author, `insert into public.dms_document_versions(org_id,document_code,version,content_sha256) values
		($1,'UNKNOWN',1,repeat('b',64)), ($1,'SOP-PHA-003',1,encode(sha256('demo:SOP-PHA-003:-500'),'hex')),
		($1,'SOP-ER-007',1,encode(sha256('demo:SOP-ER-007:-2'),'hex')), ($1,'SOP-ICU-001',1,repeat('a',64)),
		($1,'SOP-PHA-003',2,encode(sha256('demo:SOP-PHA-003:-110'),'hex'))`)
	sign(checker, `update public.dms_document_versions set approved_by=auth.uid() where org_id=$1 and version=1`)
	if items, err := rt.approvedDocuments(session(two), nil, checker, true); err != nil || len(items) != 0 {
		t.Errorf("unmatched approval published: %v %v", items, err)
	}
	sign(checker, `update public.dms_document_versions set approved_by=auth.uid() where org_id=$1 and version=2`)
	if items, err := rt.approvedDocuments(session(two), nil, checker, false); err != nil || len(items) != 1 || items[0]["id"] != "SOP-PHA-003:2" || items[0]["department"] != "PHARMACY" {
		t.Fatalf("active signatures: %v %v", items, err)
	}
}
