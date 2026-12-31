package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func ensureInboxSecretsBundle(t *testing.T) {
	t.Helper()
	if strings.TrimSpace(os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")) != "" {
		return
	}
	pgBin := strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))
	if pgBin == "" {
		t.Skip("set OBSERP_PG_BIN to run native Postgres proof")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp("", "inbox-secrets-bundle-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	stagePG := filepath.Join(base, "postgres")
	stageMig := filepath.Join(stagePG, "migrations")
	if err := os.MkdirAll(stageMig, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "obserpd"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	pgRoot := filepath.Dir(pgBin)
	for _, sub := range []string{"bin", "lib", "share", "include"} {
		src := filepath.Join(pgRoot, sub)
		if _, statErr := os.Stat(src); statErr == nil {
			if err := os.Symlink(src, filepath.Join(stagePG, sub)); err != nil {
				t.Fatal(err)
			}
		}
	}
	copyFile := func(src, dst string) {
		raw, rErr := os.ReadFile(src)
		if rErr != nil {
			t.Fatal(rErr)
		}
		if wErr := os.WriteFile(dst, raw, 0o600); wErr != nil {
			t.Fatal(wErr)
		}
	}
	copyFile(filepath.Join(repoRoot, "packaging", "postgres", "prelude-after-auth.sql"), filepath.Join(stagePG, "prelude-after-auth.sql"))
	entries, err := os.ReadDir(filepath.Join(repoRoot, "db", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			copyFile(filepath.Join(repoRoot, "db", "migrations", entry.Name()), filepath.Join(stageMig, entry.Name()))
		}
	}
	t.Setenv("OBSERP_NATIVE_TEST_BUNDLE", base)
}

func assertInboxOverviewRoleShape(
	t *testing.T,
	who string,
	raw []byte,
	expectManage bool,
	expectConfigured bool,
	expectEnabled bool,
	expectStatus string,
	placeholderWebhookKey string,
	placeholderVerifyToken string,
) {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("%s decode overview failed: %v", who, err)
	}
	canManage, ok := payload["can_manage"].(bool)
	if !ok || canManage != expectManage {
		t.Fatalf("%s can_manage = %v (ok=%v), want %v", who, payload["can_manage"], ok, expectManage)
	}
	metaMap, ok := payload["meta"].(map[string]any)
	if !ok {
		t.Fatalf("%s overview meta missing or non-object", who)
	}
	if gotCfg, ok := metaMap["configured"].(bool); !ok || gotCfg != expectConfigured {
		t.Fatalf("%s meta.configured = %v (ok=%v), want %v", who, metaMap["configured"], ok, expectConfigured)
	}
	if gotEn, ok := metaMap["enabled"].(bool); !ok || gotEn != expectEnabled {
		t.Fatalf("%s meta.enabled = %v (ok=%v), want %v", who, metaMap["enabled"], ok, expectEnabled)
	}
	if gotSt, ok := metaMap["status"].(string); !ok || gotSt != expectStatus {
		t.Fatalf("%s meta.status = %q (ok=%v), want %q", who, metaMap["status"], ok, expectStatus)
	}

	if !expectManage {
		if _, hasKey := metaMap["webhook_key"]; hasKey {
			t.Fatalf("%s non-manager meta unexpectedly contains webhook_key field", who)
		}
		if _, hasTok := metaMap["verify_token"]; hasTok {
			t.Fatalf("%s non-manager meta unexpectedly contains verify_token field", who)
		}
		keys := make([]string, 0, len(metaMap))
		for k := range metaMap {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"configured", "enabled", "status"}) {
			t.Fatalf("%s non-manager meta keys = %v, want [configured enabled status]", who, keys)
		}
		if placeholderWebhookKey != "" && bytes.Contains(raw, []byte(placeholderWebhookKey)) {
			t.Fatalf("%s non-manager overview raw response leaked webhook key", who)
		}
		if placeholderVerifyToken != "" && bytes.Contains(raw, []byte(placeholderVerifyToken)) {
			t.Fatalf("%s non-manager overview raw response leaked verify token", who)
		}
		return
	}

	if expectConfigured {
		whVal, hasKey := metaMap["webhook_key"].(string)
		if !hasKey || whVal == "" || (placeholderWebhookKey != "" && whVal != placeholderWebhookKey) {
			t.Fatalf("%s manager overview missing or mismatched webhook_key", who)
		}
		vtVal, hasTok := metaMap["verify_token"].(string)
		if !hasTok || vtVal == "" || (placeholderVerifyToken != "" && vtVal != placeholderVerifyToken) {
			t.Fatalf("%s manager overview missing or mismatched verify_token", who)
		}
	}
}

func assertInboxForbiddenRefusalText(t *testing.T, who string, status int, raw []byte) {
	t.Helper()
	if status != http.StatusForbidden {
		t.Fatalf("%s overview = %d, want 403", who, status)
	}
	var errPayload struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &errPayload); err != nil {
		t.Fatalf("%s decode 403 payload: %v", who, err)
	}
	if strings.Contains(errPayload.Message, "member") {
		t.Fatalf("%s 403 refusal message still mentions member: %q", who, errPayload.Message)
	}
	for _, wantRole := range []string{"owner", "admin", "crm_manager", "sales", "telesale", "contact_center", "front-desk"} {
		if !strings.Contains(errPayload.Message, wantRole) {
			t.Fatalf("%s 403 refusal message missing allowed role %q: %q", who, wantRole, errPayload.Message)
		}
	}
}

func TestInboxOverviewChannelSecrets(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	rt := &daemonRuntime{
		env:      *env,
		now:      func() time.Time { return now },
		memInbox: newMemoryInboxStore(),
		inboxKey: testDaemonKey(61),
	}

	makeRoleActor := func(role erpwire.Role, roleKey string, perms []string) erpwire.Actor {
		t.Helper()
		uid := uuid.NewString()
		actor, err := erpwire.BindActor(
			erpwire.VerifiedIdentity{UserID: uid, Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
			erpwire.Membership{
				UserID:      uid,
				OrgID:       fixtureOrgID,
				Role:        role,
				Permissions: perms,
				RoleGrants:  []erpwire.RoleGrant{{RoleKey: roleKey, Permissions: perms}},
			},
			false,
			now,
		)
		if err != nil {
			t.Fatal(err)
		}
		return actor
	}

	actors := map[string]erpwire.Actor{
		"owner":          makeRoleActor(erpwire.Owner, "owner", []string{"crm_inbox:access", "crm_inbox:create", "crm_inbox:edit", "crm_inbox:approve", "crm_inbox:delete"}),
		"admin":          makeRoleActor(erpwire.Admin, "admin", []string{"crm_inbox:access", "crm_inbox:create", "crm_inbox:edit", "crm_inbox:approve", "crm_inbox:delete"}),
		"crm_manager":    makeRoleActor(erpwire.Member, "crm_manager", []string{"crm_inbox:access", "crm_inbox:create", "crm_inbox:edit", "crm_inbox:approve"}),
		"sales":          makeRoleActor(erpwire.Member, "sales", []string{"crm_inbox:access", "crm_inbox:create"}),
		"telesale":       makeRoleActor(erpwire.Member, "telesale", []string{"crm_inbox:access"}),
		"contact_center": makeRoleActor(erpwire.Member, "contact_center", []string{"crm_inbox:access", "crm_inbox:create", "crm_inbox:edit"}),
		"clinic_staff":   makeRoleActor(erpwire.Member, "clinic_staff", []string{"crm_inbox:access", "crm_inbox:create", "crm_inbox:edit", "crm_inbox:approve", "crm_inbox:delete"}),
		"accountant":     makeRoleActor(erpwire.Member, "accountant", []string{"finance:access"}),
	}

	const (
		placeholderWebhookKey  = "placeholder_webhook_key_0123456789abcdef01234567"
		placeholderVerifyToken = "placeholder_verify_tok_example"
	)

	getOverview := func(who string) (int, []byte) {
		t.Helper()
		rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
			return r.Context(), actors[who], nil
		}
		rec := httptest.NewRecorder()
		rt.handleInboxOverview(rec, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/inbox/overview", nil))
		return rec.Code, rec.Body.Bytes()
	}

	// Unconfigured workspace returns configured=false cleanly and omits secret fields from non-managers.
	for _, tc := range []struct {
		who    string
		manage bool
	}{
		{"owner", true},
		{"admin", true},
		{"sales", false},
	} {
		code, raw := getOverview(tc.who)
		if code != http.StatusOK {
			t.Fatalf("unconfigured %s overview = %d", tc.who, code)
		}
		assertInboxOverviewRoleShape(t, "unconfigured/"+tc.who, raw, tc.manage, false, false, "not_configured", placeholderWebhookKey, placeholderVerifyToken)
	}

	connID := uuid.NewString()
	sealed, err := rt.sealCredentials(metaCredentials{
		AppID:           "placeholder-app-id",
		AppSecret:       "placeholder_app_secret_example",
		ConfigID:        "placeholder-config-id",
		VerifyToken:     placeholderVerifyToken,
		PageID:          "placeholder-page-id",
		PageName:        "Placeholder Page",
		PageAccessToken: "placeholder_page_tok_example",
	}, fixtureOrgID, connID)
	if err != nil {
		t.Fatal(err)
	}
	rt.memInbox.mu.Lock()
	rt.memInbox.connections[fixtureOrgID+":meta"] = &memInboxConnection{
		ID:         connID,
		OrgID:      fixtureOrgID,
		Channel:    "meta",
		Enabled:    true,
		Status:     "connected",
		WebhookKey: placeholderWebhookKey,
		Revision:   uuid.NewString(),
	}
	rt.memInbox.credentials[connID] = sealed
	rt.memInbox.mu.Unlock()

	for _, mgr := range []string{"owner", "admin"} {
		code, raw := getOverview(mgr)
		if code != http.StatusOK {
			t.Fatalf("%s overview = %d", mgr, code)
		}
		assertInboxOverviewRoleShape(t, mgr, raw, true, true, true, "connected", placeholderWebhookKey, placeholderVerifyToken)
	}

	for _, nonMgr := range []string{"sales", "contact_center", "clinic_staff", "crm_manager", "telesale"} {
		code, raw := getOverview(nonMgr)
		if code != http.StatusOK {
			t.Fatalf("%s overview = %d", nonMgr, code)
		}
		assertInboxOverviewRoleShape(t, nonMgr, raw, false, true, true, "connected", placeholderWebhookKey, placeholderVerifyToken)
	}

	code, raw := getOverview("accountant")
	assertInboxForbiddenRefusalText(t, "accountant", code, raw)
}

func TestInboxOverviewChannelSecretsPostgres(t *testing.T) {
	ensureInboxSecretsBundle(t)
	ctx, tdb, db := startCRMTestPostgres(t)

	orgID := uuid.NewString()
	ownerID := uuid.NewString()
	adminID := uuid.NewString()
	password := "Inbox-Secrets-PG-2026!"
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}

	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	execSQL(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
		VALUES ($1::uuid, 'secrets-owner@synthetic.invalid', $2, now(), '{"segment":"business"}'::jsonb),
		       ($3::uuid, 'secrets-admin@synthetic.invalid', $2, now(), '{"segment":"business"}'::jsonb)`,
		ownerID, passHash, adminID)
	execSQL(`INSERT INTO public.organizations(id, name, slug) VALUES ($1::uuid, 'Inbox Secrets Proof', $2)`,
		orgID, "inbox-secrets-"+orgID[:8])
	execSQL(`INSERT INTO public.memberships(org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($1::uuid, $3::uuid, 'admin')`,
		orgID, ownerID, adminID)

	roles := []struct {
		key     string
		roleKey string
	}{
		{"sales", "sales"},
		{"contact_center", "contact_center"},
		{"clinic_staff", "clinic_staff"},
		{"accountant", "accountant"},
	}
	for _, r := range roles {
		uid := uuid.NewString()
		execSQL(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`,
			uid, r.key+"-secrets@synthetic.invalid", passHash)
		execSQL(`INSERT INTO public.memberships(org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, orgID, uid)
		execSQL(`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, orgID, uid)
		execSQL(`INSERT INTO public.user_roles(org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3)`, orgID, uid, r.roleKey)
	}

	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v24.0/200222":
			_, _ = w.Write([]byte(`{"id":"200222","name":"Placeholder PG Page"}`))
		case "/v24.0/200222/subscribed_apps":
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		CookieMasterKey: testDaemonKey(64),
	}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	rt.metaGraphBaseURL = graphSrv.URL
	rt.metaHTTPClient = graphSrv.Client()
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	login := func(prefix string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": prefix + "@synthetic.invalid", "password": password,
		}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s failed: %d %s", prefix, res.StatusCode, body)
		}
		return cookie
	}

	cookies := map[string]*http.Cookie{
		"owner":          login("secrets-owner"),
		"admin":          login("secrets-admin"),
		"sales":          login("sales-secrets"),
		"contact_center": login("contact_center-secrets"),
		"clinic_staff":   login("clinic_staff-secrets"),
		"accountant":     login("accountant-secrets"),
	}

	const placeholderVerifyToken = "placeholder_pg_verify_tok_example"
	cfgRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id":            "1109462245209840",
		"app_secret":        "placeholder_pg_app_secret",
		"verify_token":      placeholderVerifyToken,
		"page_id":           "200222",
		"page_access_token": "placeholder_pg_page_tok",
	}, cookies["owner"])
	cfgBody := readAllClose(t, cfgRes)
	if cfgRes.StatusCode != http.StatusOK {
		t.Fatalf("owner meta/config = %d %s", cfgRes.StatusCode, cfgBody)
	}

	var storedWebhookKey string
	if err := db.QueryRow(ctx, `SELECT webhook_key FROM public.inbox_connections WHERE org_id = $1::uuid AND channel = 'meta'`, orgID).Scan(&storedWebhookKey); err != nil || storedWebhookKey == "" {
		t.Fatalf("load stored webhook_key failed: %v", err)
	}

	getOverview := func(who string) (int, []byte) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookies[who])
		return res.StatusCode, readAllClose(t, res)
	}

	for _, mgr := range []string{"owner", "admin"} {
		code, raw := getOverview(mgr)
		if code != http.StatusOK {
			t.Fatalf("PG %s overview = %d", mgr, code)
		}
		assertInboxOverviewRoleShape(t, "pg/"+mgr, raw, true, true, true, "connected", storedWebhookKey, placeholderVerifyToken)
	}

	for _, nonMgr := range []string{"sales", "contact_center", "clinic_staff"} {
		code, raw := getOverview(nonMgr)
		if code != http.StatusOK {
			t.Fatalf("PG %s overview = %d", nonMgr, code)
		}
		assertInboxOverviewRoleShape(t, "pg/"+nonMgr, raw, false, true, true, "connected", storedWebhookKey, placeholderVerifyToken)
	}

	code, raw := getOverview("accountant")
	assertInboxForbiddenRefusalText(t, "pg/accountant", code, raw)
}
