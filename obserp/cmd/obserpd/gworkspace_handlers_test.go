package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/gworkspace"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const gwTestFixturePass = "test-sovereign-pass-2026!"

// A synthetic national ID with a valid Mod-11 check digit, and a fake HN.
const gwTestPHIBody = "ผู้ป่วย HN-1234567 เลขบัตรประชาชน 1-1017-00230-70-8"

func gwLogin(t *testing.T, client *http.Client, baseURL, email, password string) *http.Cookie {
	t.Helper()
	res := doSameOriginReq(t, client, http.MethodPost, baseURL, "/api/auth/login", map[string]string{
		"email": email, "password": password,
	}, nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login as %s returned %d", email, res.StatusCode)
	}
	cookie := findSessionCookie(res, kernel.DefaultCookieName)
	if cookie == nil {
		t.Fatalf("login as %s set no session cookie", email)
	}
	return cookie
}

// gwAddStaff adds a non-admin member, optionally linked to a Google user ID.
func gwAddStaff(t *testing.T, rt *daemonRuntime, email, password, googleUserID string) string {
	t.Helper()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	var idents []nativeauth.IdentityRecord
	if googleUserID != "" {
		idents = []nativeauth.IdentityRecord{{ID: googleUserID, UserID: id, Provider: "google", Email: email, EmailVerified: true}}
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: id, Email: email, EncryptedPass: hash},
		fixtureMembership{UserID: id, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member, Permissions: []string{"clients:access"}}, nil, idents)
	return id
}

func gwJSON(t *testing.T, res *http.Response, wantStatus int) map[string]any {
	t.Helper()
	raw, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != wantStatus {
		t.Fatalf("%s %s = %d, want %d (body %s)", res.Request.Method, res.Request.URL.Path, res.StatusCode, wantStatus, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("response is not JSON: %s", raw)
	}
	return out
}

func TestGWorkspaceEndpointsFailClosed(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 5 * time.Second}
	dlpBody := map[string]string{"subject": "x", "body": gwTestPHIBody}

	// No session: 401 on both routes, and the guard is not even consulted.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, gwStatusPath, nil},
		{http.MethodPost, gwDLPCheckPath, dlpBody},
	} {
		res := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, tc.body, nil)
		if out := gwJSON(t, res, http.StatusUnauthorized); out["error"] != "authentication_required" || len(out) != 1 {
			t.Fatalf("unauthenticated %s %s leaked %v", tc.method, tc.path, out)
		}
	}

	// A forged or garbage cookie is still unauthenticated.
	forged := &http.Cookie{Name: kernel.DefaultCookieName, Value: "v1.forged.cookie"}
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, gwStatusPath, nil, forged)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized && res.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged cookie returned %d, want 401/400", res.StatusCode)
	}

	// A signed-in member below owner/admin: 403.
	gwAddStaff(t, rt, "clerk@creamledger.local", "Clerk-Pass-2026!", "")
	staff := gwLogin(t, client, ts.URL, "clerk@creamledger.local", "Clerk-Pass-2026!")
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, gwStatusPath, nil, staff)
	gwJSON(t, res, http.StatusForbidden)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, gwDLPCheckPath, dlpBody, staff)
	gwJSON(t, res, http.StatusForbidden)

	// Owner: allowed, but only with the right method, and a cross-site POST is refused.
	owner := gwLogin(t, client, ts.URL, fixtureEmail, gwTestFixturePass)
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, gwStatusPath, nil, owner)
	// The PHI drafts posted above without a session or as a member never reached the guard.
	if out := gwJSON(t, res, http.StatusOK); out["dlp_guard"].(map[string]any)["blocked_total"] != float64(0) ||
		out["audit"].(map[string]any)["entries"] != float64(0) {
		t.Fatalf("refused callers reached the guard: %v", out)
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, gwStatusPath, map[string]string{}, owner)
	gwJSON(t, res, http.StatusMethodNotAllowed)
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, gwDLPCheckPath, nil, owner)
	gwJSON(t, res, http.StatusMethodNotAllowed)

	csrf, _ := http.NewRequest(http.MethodPost, ts.URL+gwDLPCheckPath, strings.NewReader(`{"subject":"x","body":"y"}`))
	csrf.Header.Set("Origin", "https://evil.example")
	csrf.Header.Set("Sec-Fetch-Site", "cross-site")
	csrf.Header.Set("Content-Type", "application/json")
	csrf.AddCookie(owner)
	csrfRes, err := client.Do(csrf)
	if err != nil {
		t.Fatal(err)
	}
	_ = csrfRes.Body.Close()
	if csrfRes.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site dlp-check returned %d, want 403", csrfRes.StatusCode)
	}
}

func TestGWorkspaceDLPCheckBlocksPHIAllowsDeepLinkAndAudits(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	_, ts := startBoundTestDaemon(t, daemonConfig{DataDir: dataDir})
	client := &http.Client{Timeout: 5 * time.Second}
	owner := gwLogin(t, client, ts.URL, fixtureEmail, gwTestFixturePass)

	// A message with a fake Thai national ID and HN is blocked, and never echoed back.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, gwDLPCheckPath, map[string]string{
		"subject": "แจ้งยอดค้างชำระ", "body": gwTestPHIBody,
	}, owner)
	raw, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	var blocked struct {
		Allowed  bool               `json:"allowed"`
		Findings []phiguard.Finding `json:"findings"`
	}
	if err := json.Unmarshal(raw, &blocked); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("dlp-check = %d %s", res.StatusCode, raw)
	}
	rules := map[string]string{}
	for _, f := range blocked.Findings {
		rules[f.Rule] = f.Field
	}
	if blocked.Allowed || rules[phiguard.RuleThaiNationalID] != "body" || rules[phiguard.RuleHospitalNumber] != "body" {
		t.Fatalf("PHI message was not blocked correctly: %s", raw)
	}
	if strings.Contains(string(raw), "1017") || strings.Contains(string(raw), "1234567") {
		t.Fatalf("dlp-check echoed the blocked content: %s", raw)
	}

	// A clean purchase-order deep link passes.
	subject, body, err := gworkspace.BuildSafeApprovalEmail("PO-2026-000123", "https://erp.hospital.example/approvals/PO-2026-000123")
	if err != nil {
		t.Fatal(err)
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, gwDLPCheckPath, map[string]string{"subject": subject, "body": body}, owner)
	if out := gwJSON(t, res, http.StatusOK); out["allowed"] != true || len(out["findings"].([]any)) != 0 {
		t.Fatalf("clean deep link was blocked: %v", out)
	}

	// Malformed input is refused, not scanned as empty.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, gwDLPCheckPath, map[string]string{"subject": "x", "attachment": "y"}, owner)
	gwJSON(t, res, http.StatusBadRequest)

	// The blocked attempt is on the tamper-evident audit trail, without the content.
	auditPath := filepath.Join(dataDir, "gworkspace", "security-events.jsonl")
	if n, err := gworkspace.VerifyAuditLog(auditPath); err != nil || n != 1 {
		t.Fatalf("VerifyAuditLog = (%d, %v), want (1, nil)", n, err)
	}
	logged, _ := os.ReadFile(auditPath)
	for _, want := range []string{`"event":"dlp_blocked"`, `"outcome":"denied"`, `"channel":"dlp_check"`, fixtureUserID, fixtureOrgID} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("audit entry lacks %s: %s", want, logged)
		}
	}
	if strings.Contains(string(logged), "1017") || strings.Contains(string(logged), "ผู้ป่วย") {
		t.Fatalf("audit entry stored blocked content: %s", logged)
	}

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, gwStatusPath, nil, owner)
	st := gwJSON(t, res, http.StatusOK)
	guard, audit := st["dlp_guard"].(map[string]any), st["audit"].(map[string]any)
	if guard["active"] != true || guard["blocked_total"] != float64(1) {
		t.Fatalf("dlp_guard status = %v", guard)
	}
	head, _ := audit["head"].(string)
	if audit["storage"] != "hash_chained_file" || audit["entries"] != float64(1) || len(head) != 64 || !strings.Contains(string(logged), head) {
		t.Fatalf("audit status = %v, want the head of the file on disk", audit)
	}
}

// One damaged line must not push every later event into memory only.
func TestGWorkspaceAuditLogRecoversFromBrokenChain(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	auditPath := filepath.Join(dataDir, "gworkspace", "security-events.jsonl")
	if err := os.MkdirAll(filepath.Dir(auditPath), 0o700); err != nil {
		t.Fatal(err)
	}
	torn := []byte(`{"prev":"","hash":"00","event":{"at":"2026-12-01T00:0`) // a line cut off mid-write
	if err := os.WriteFile(auditPath, torn, 0o600); err != nil {
		t.Fatal(err)
	}

	_, ts := startBoundTestDaemon(t, daemonConfig{DataDir: dataDir})
	client := &http.Client{Timeout: 5 * time.Second}
	owner := gwLogin(t, client, ts.URL, fixtureEmail, gwTestFixturePass)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, gwDLPCheckPath, map[string]string{"subject": "x", "body": gwTestPHIBody}, owner)
	gwJSON(t, res, http.StatusOK)

	if n, err := gworkspace.VerifyAuditLog(auditPath); err != nil || n != 1 {
		t.Fatalf("VerifyAuditLog = (%d, %v), want the new event persisted in a fresh chain", n, err)
	}
	kept, _ := filepath.Glob(auditPath + ".broken-*")
	if len(kept) != 1 {
		t.Fatalf("damaged file not kept as evidence: %v", kept)
	}
	if raw, _ := os.ReadFile(kept[0]); string(raw) != string(torn) {
		t.Fatalf("evidence file was altered: %q", raw)
	}
}

func gwWriteServiceAccountKey(t *testing.T, mode os.FileMode) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	raw, _ := json.Marshal(map[string]string{
		"type":         "service_account",
		"client_email": "erp-directory@hospital-erp.iam.gserviceaccount.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":    "https://oauth2.googleapis.com/token",
	})
	path := filepath.Join(t.TempDir(), "directory-sa.json")
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGWorkspaceStatusReportsConfigurationWithoutSecrets(t *testing.T) {
	t.Parallel()
	keyFile := gwWriteServiceAccountKey(t, 0o600)
	env := map[string]string{
		"OBSERP_GWORKSPACE_DOMAIN":         "Hospital.example",
		"OBSERP_GWORKSPACE_OIDC_CLIENT_ID": "1234567890-desktop.apps.googleusercontent.com",
		"OBSERP_GWORKSPACE_SA_KEY_FILE":    keyFile,
		"OBSERP_GWORKSPACE_ADMIN_SUBJECT":  "it-admin@hospital.example",
		"OBSERP_GWORKSPACE_SYNC_INTERVAL":  "10m",
		"OBSERP_SMTP_RELAY_HOST":           "smtp-relay.gmail.com",
		"OBSERP_SMTP_RELAY_FROM":           "erp-noreply@hospital.example",
		"OBSERP_SMTP_RELAY_USERNAME":       "erp-relay@hospital.example",
		"OBSERP_SMTP_RELAY_PASSWORD":       "app-password-s3cret",
	}
	_, ts := startBoundTestDaemon(t, daemonConfig{
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			// Handlers only: the polling loop would call Google.
			gw := newGWorkspaceIntegration(rt, func(k string) string { return env[k] })
			routes[gwStatusPath] = http.HandlerFunc(gw.handleStatus)
		},
	})
	client := &http.Client{Timeout: 5 * time.Second}
	owner := gwLogin(t, client, ts.URL, fixtureEmail, gwTestFixturePass)

	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, gwStatusPath, nil, owner)
	raw, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	var st struct {
		Domain string `json:"domain"`
		SSO    struct {
			Mode       string   `json:"mode"`
			Configured bool     `json:"configured"`
			Scopes     []string `json:"scopes"`
			HD         bool     `json:"hosted_domain_enforced"`
			CASA       bool     `json:"casa_assessment_required"`
		} `json:"sso"`
		Sync struct {
			Configured bool   `json:"configured"`
			Error      string `json:"config_error"`
			MatchedBy  string `json:"matched_by"`
			Interval   int    `json:"interval_seconds"`
			LastRunAt  any    `json:"last_run_at"`
		} `json:"directory_sync"`
		Relay struct {
			Configured bool   `json:"configured"`
			Host       string `json:"host"`
			Port       int    `json:"port"`
			StartTLS   bool   `json:"starttls_required"`
			AuthMode   string `json:"auth_mode"`
		} `json:"smtp_relay"`
		Guard struct {
			Active bool     `json:"active"`
			Rules  []string `json:"rules"`
		} `json:"dlp_guard"`
		Restricted []string `json:"restricted_scopes"`
	}
	if err := json.Unmarshal(raw, &st); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d %s", res.StatusCode, raw)
	}
	if st.Domain != "hospital.example" || st.SSO.Mode != "oidc_internal_app" || !st.SSO.Configured || !st.SSO.HD ||
		st.SSO.CASA || strings.Join(st.SSO.Scopes, " ") != "openid email profile" || len(st.Restricted) != 0 {
		t.Fatalf("sso status = %s", raw)
	}
	if !st.Sync.Configured || st.Sync.Error != "" || st.Sync.MatchedBy != "google_user_id" || st.Sync.Interval != 600 || st.Sync.LastRunAt != nil {
		t.Fatalf("directory_sync status = %s", raw)
	}
	if !st.Relay.Configured || st.Relay.Host != "smtp-relay.gmail.com" || st.Relay.Port != 587 || !st.Relay.StartTLS || st.Relay.AuthMode != "smtp_auth" {
		t.Fatalf("smtp_relay status = %s", raw)
	}
	if !st.Guard.Active || len(st.Guard.Rules) != len(phiguard.Rules) {
		t.Fatalf("dlp_guard status = %s", raw)
	}
	for _, secret := range []string{"app-password-s3cret", "erp-relay@", "PRIVATE KEY", keyFile, "googleusercontent", "it-admin@", "iam.gserviceaccount"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("status leaked %q: %s", secret, raw)
		}
	}
}

func TestGWorkspaceSyncConfigFailsClosed(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	good := gwWriteServiceAccountKey(t, 0o600)
	notAKey := filepath.Join(t.TempDir(), "sa.json")
	if err := os.WriteFile(notAKey, []byte(`{"type":"authorized_user"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"no domain":          {map[string]string{"SA_KEY_FILE": good}, "domain_required"},
		"world-readable key": {map[string]string{"DOMAIN": "h.example", "SA_KEY_FILE": gwWriteServiceAccountKey(t, 0o644)}, "service_account_key_permissions"},
		"missing key file":   {map[string]string{"DOMAIN": "h.example", "SA_KEY_FILE": filepath.Join(t.TempDir(), "absent.json")}, "service_account_key_unreadable"},
		"not a service key":  {map[string]string{"DOMAIN": "h.example", "SA_KEY_FILE": notAKey}, "service_account_key_invalid"},
		"interval too short": {map[string]string{"DOMAIN": "h.example", "SA_KEY_FILE": good, "SYNC_INTERVAL": "5s"}, "invalid_sync_interval"},
		"nothing configured": {map[string]string{}, ""},
		"fully configured":   {map[string]string{"DOMAIN": "h.example", "SA_KEY_FILE": good}, ""},
	} {
		gw := newGWorkspaceIntegration(rt, func(k string) string { return tc.env[strings.TrimPrefix(k, "OBSERP_GWORKSPACE_")] })
		wantSyncer := name == "fully configured"
		if gw.syncError != tc.want || (gw.syncer != nil) != wantSyncer {
			t.Errorf("%s: syncError=%q syncer=%v, want %q syncer=%v", name, gw.syncError, gw.syncer != nil, tc.want, wantSyncer)
		}
	}

	// A bad relay setting is reported, never silently "configured".
	gw := newGWorkspaceIntegration(rt, func(k string) string {
		return map[string]string{"OBSERP_SMTP_RELAY_HOST": "smtp-relay.gmail.com", "OBSERP_SMTP_RELAY_FROM": "e@h.example", "OBSERP_SMTP_RELAY_PORT": "465"}[k]
	})
	if gw.relayError != "invalid_relay_config" {
		t.Fatalf("relayError = %q, want invalid_relay_config", gw.relayError)
	}
}

type gwStaticLister struct{ users []gworkspace.OffboardedUser }

func (l *gwStaticLister) ListOffboarded(context.Context) ([]gworkspace.OffboardedUser, error) {
	return l.users, nil
}

func TestGWorkspaceOffboardingRevokesLiveSessionImmediately(t *testing.T) {
	t.Parallel()
	const nurseGoogleID = "110169484474386276334"
	lister := &gwStaticLister{}
	var gw *gworkspaceIntegration
	rt, ts := startBoundTestDaemon(t, daemonConfig{
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			gw = newGWorkspaceIntegration(rt, func(string) string { return "" })
			gw.syncer = &gworkspace.Syncer{Lister: lister, Revoker: newGWorkspaceRevoker(rt), Audit: gw.audit, Now: rt.now}
			routes[gwStatusPath] = http.HandlerFunc(gw.handleStatus)
		},
	})
	client := &http.Client{Timeout: 5 * time.Second}
	nurseID := gwAddStaff(t, rt, "nurse.a@creamledger.local", "Nurse-Pass-2026!", nurseGoogleID)
	clerkID := gwAddStaff(t, rt, "clerk.b@creamledger.local", "Clerk-Pass-2026!", "220000000000000000001")

	owner := gwLogin(t, client, ts.URL, fixtureEmail, gwTestFixturePass)
	nurseLaptop := gwLogin(t, client, ts.URL, "nurse.a@creamledger.local", "Nurse-Pass-2026!")
	nursePhone := gwLogin(t, client, ts.URL, "nurse.a@creamledger.local", "Nurse-Pass-2026!")
	clerk := gwLogin(t, client, ts.URL, "clerk.b@creamledger.local", "Clerk-Pass-2026!")
	status := func(cookie *http.Cookie) int {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/clients", nil, cookie)
		_ = res.Body.Close()
		return res.StatusCode
	}
	for name, cookie := range map[string]*http.Cookie{"owner": owner, "nurse laptop": nurseLaptop, "nurse phone": nursePhone, "clerk": clerk} {
		if got := status(cookie); got != http.StatusOK {
			t.Fatalf("%s session = %d before offboarding, want 200", name, got)
		}
	}

	// IT suspends the nurse in Google Workspace; the next sync pass sees it.
	lister.users = []gworkspace.OffboardedUser{
		{ID: nurseGoogleID, PrimaryEmail: "nurse.a@creamledger.local", Reason: "suspended"},
		{ID: "999000000000000000009", PrimaryEmail: "never-had-erp@creamledger.local", Reason: "deleted"},
	}
	if err := gw.syncer.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}

	// Every session of the suspended account is dead on its very next request.
	if a, b := status(nurseLaptop), status(nursePhone); a != http.StatusUnauthorized || b != http.StatusUnauthorized {
		t.Fatalf("suspended user sessions = %d/%d, want 401/401", a, b)
	}
	relogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": "nurse.a@creamledger.local", "password": "Nurse-Pass-2026!",
	}, nil)
	_ = relogin.Body.Close()
	if relogin.StatusCode == http.StatusOK || findSessionCookie(relogin, kernel.DefaultCookieName) != nil {
		t.Fatalf("suspended user signed in again: %d", relogin.StatusCode)
	}
	// Nobody else is touched.
	if a, b := status(owner), status(clerk); a != http.StatusOK || b != http.StatusOK {
		t.Fatalf("unrelated sessions = %d/%d, want 200/200", a, b)
	}

	events := gw.audit.Recent()
	if len(events) != 1 || events[0].Event != "google_offboarded" || events[0].Outcome != "success" ||
		events[0].TargetID != nurseID || events[0].Meta["sessions_revoked"] != "2" || events[0].Meta["reason"] != "suspended" {
		t.Fatalf("audit events = %+v", events)
	}
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, gwStatusPath, nil, owner)
	sync := gwJSON(t, res, http.StatusOK)["directory_sync"].(map[string]any)
	if sync["configured"] != true || sync["accounts_disabled"] != float64(1) || sync["sessions_revoked"] != float64(2) ||
		sync["offboarded_users"] != float64(2) || sync["unlinked_users"] != float64(1) || sync["last_error"] != "" || sync["last_success_at"] == nil {
		t.Fatalf("directory_sync status = %v", sync)
	}
	if raw, _ := json.Marshal(sync); strings.Contains(string(raw), "nurse.a") {
		t.Fatalf("status leaked an offboarded user's address: %s", raw)
	}

	// A temporary ban already on an account is made permanent, not left to run out.
	soon := rt.now().Add(time.Hour)
	rt.memAuth.mu.Lock()
	clerkUser := rt.memAuth.users[clerkID]
	clerkUser.BannedUntil = &soon
	rt.memAuth.users[clerkID] = clerkUser
	rt.memAuth.mu.Unlock()
	upgraded, err := newGWorkspaceRevoker(rt).DisableGoogleUser(context.Background(), "220000000000000000001", rt.now())
	if err != nil || !upgraded.Disabled || upgraded.LocalUserID != clerkID {
		t.Fatalf("DisableGoogleUser on a temporarily banned account = (%+v, %v)", upgraded, err)
	}
	if got, _ := rt.memAuth.GetUserByID(context.Background(), clerkID); got.BannedUntil == nil || !got.BannedUntil.Equal(gwBannedUntil) {
		t.Fatalf("temporary ban was not made permanent: %+v", got.BannedUntil)
	}

	// The revoker is idempotent and ignores Google IDs with no linked account.
	revoker := newGWorkspaceRevoker(rt)
	if again, err := revoker.DisableGoogleUser(context.Background(), nurseGoogleID, rt.now()); err != nil || again.Disabled || again.SessionsRevoked != 0 || again.LocalUserID != nurseID {
		t.Fatalf("second DisableGoogleUser = (%+v, %v)", again, err)
	}
	if none, err := revoker.DisableGoogleUser(context.Background(), "", rt.now()); err != nil || none != (gworkspace.RevokeResult{}) {
		t.Fatalf("DisableGoogleUser(\"\") = (%+v, %v), want no match", none, err)
	}
}

// TestGWorkspacePGRevokerOnPostgres proves the offboarding SQL against a
// throwaway PostgreSQL in a temp dir (never a shared instance).
func TestGWorkspacePGRevokerOnPostgres(t *testing.T) {
	t.Parallel()
	pgBin := os.Getenv("OBSERP_PG_BIN")
	if pgBin == "" {
		t.Skip("set OBSERP_PG_BIN to test the Google Workspace revoker against PostgreSQL")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	base := t.TempDir()
	dataDir := filepath.Join(base, "pg")
	pgLib := filepath.Join(filepath.Dir(pgBin), "lib")
	pgEnv := append(os.Environ(), "DYLD_LIBRARY_PATH="+pgLib, "DYLD_FALLBACK_LIBRARY_PATH="+pgLib, "LD_LIBRARY_PATH="+pgLib)
	run := func(name string, args ...string) {
		cmd := exec.Command(filepath.Join(pgBin, name), args...)
		cmd.Env = pgEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v\n%s", name, err, out)
		}
	}
	run("initdb", "-D", dataDir, "-U", "boombignose", "--auth=trust", "--encoding=UTF8", "--no-locale")
	run("pg_ctl", "-D", dataDir, "-l", filepath.Join(base, "server.log"), "-w", "-o",
		fmt.Sprintf("-c listen_addresses=127.0.0.1 -c port=%d -c unix_socket_directories=", port), "start")
	t.Cleanup(func() {
		stop := exec.Command(filepath.Join(pgBin, "pg_ctl"), "-D", dataDir, "-m", "fast", "stop")
		stop.Env = pgEnv
		_ = stop.Run()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, fmt.Sprintf("postgres://boombignose@127.0.0.1:%d/postgres?sslmode=disable", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	// Column shapes follow internal/bundle/slim.go.
	const nurse, clerk = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	if _, err := pool.Exec(ctx, `
		CREATE SCHEMA auth;
		CREATE TABLE auth.users (id uuid primary key, email text, encrypted_password text, banned_until timestamptz, deleted_at timestamptz,
			raw_app_meta_data jsonb default '{}'::jsonb);
		CREATE TABLE auth.sessions (id uuid primary key default gen_random_uuid(), user_id uuid not null references auth.users(id),
			aal text default 'aal1', not_after timestamptz, created_at timestamptz default now(), updated_at timestamptz default now());
		CREATE TABLE auth.identities (id uuid primary key default gen_random_uuid(), provider_id text not null default '',
			user_id uuid not null references auth.users(id), identity_data jsonb not null default '{}'::jsonb, provider text not null,
			unique (provider_id, provider));
		INSERT INTO auth.users (id, email) VALUES ('`+nurse+`', 'nurse.a@hospital.example'), ('`+clerk+`', 'clerk.b@hospital.example');
		INSERT INTO auth.identities (provider_id, user_id, provider) VALUES
			('1001', '`+nurse+`', 'google'), ('1002', '`+clerk+`', 'google'), ('1001', '`+clerk+`', 'azure');
		INSERT INTO auth.identities (user_id, provider) VALUES ('`+clerk+`', 'google'); -- provider_id left at its '' default
		INSERT INTO auth.sessions (user_id, not_after) VALUES
			('`+nurse+`', NULL), ('`+nurse+`', now() + interval '1 day'), ('`+nurse+`', now() - interval '1 day'),
			('`+clerk+`', NULL);
	`); err != nil {
		t.Fatalf("create auth schema: %v", err)
	}

	revoker := gwPGRevoker{pool: pool}
	at := time.Now().UTC()
	res, err := revoker.DisableGoogleUser(ctx, "1001", at)
	if err != nil || res != (gworkspace.RevokeResult{LocalUserID: nurse, Disabled: true, SessionsRevoked: 2}) {
		t.Fatalf("DisableGoogleUser = (%+v, %v)", res, err)
	}
	var live, clerkLive int
	var clerkBanned bool
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM auth.sessions WHERE user_id = $1 AND (not_after IS NULL OR not_after > now())),
		       (SELECT count(*) FROM auth.sessions WHERE user_id = $2 AND not_after IS NULL),
		       (SELECT banned_until IS NOT NULL FROM auth.users WHERE id = $2)
	`, nurse, clerk).Scan(&live, &clerkLive, &clerkBanned); err != nil {
		t.Fatal(err)
	}
	if live != 0 || clerkLive != 1 || clerkBanned {
		t.Fatalf("after offboarding: nurse live sessions=%d, clerk live=%d banned=%v", live, clerkLive, clerkBanned)
	}
	// The existing auth store still reads the banned account (a finite ban, not 'infinity').
	store, _ := NewPGAuthStore(pool)
	user, err := store.GetUserByEmail(ctx, "nurse.a@hospital.example")
	if err != nil || user.BannedUntil == nil || !user.BannedUntil.After(at.AddDate(50, 0, 0)) {
		t.Fatalf("banned user = (%+v, %v)", user, err)
	}

	if again, err := revoker.DisableGoogleUser(ctx, "1001", time.Now().UTC()); err != nil || again != (gworkspace.RevokeResult{LocalUserID: nurse}) {
		t.Fatalf("second DisableGoogleUser = (%+v, %v), want no change", again, err)
	}
	if none, err := revoker.DisableGoogleUser(ctx, "9999", at); err != nil || none != (gworkspace.RevokeResult{}) {
		t.Fatalf("unlinked DisableGoogleUser = (%+v, %v)", none, err)
	}
	if inj, err := revoker.DisableGoogleUser(ctx, "1002' OR '1'='1", at); err != nil || inj != (gworkspace.RevokeResult{}) {
		t.Fatalf("hostile id DisableGoogleUser = (%+v, %v)", inj, err)
	}
	// An empty Google ID must not match the identity row whose provider_id is ''.
	if empty, err := revoker.DisableGoogleUser(ctx, "", at); err != nil || empty != (gworkspace.RevokeResult{}) {
		t.Fatalf("empty id DisableGoogleUser = (%+v, %v)", empty, err)
	}

	// A temporary ban already on an account is made permanent, once.
	if _, err := pool.Exec(ctx, `UPDATE auth.users SET banned_until = now() + interval '1 hour' WHERE id = $1`, clerk); err != nil {
		t.Fatal(err)
	}
	if up, err := revoker.DisableGoogleUser(ctx, "1002", at); err != nil || up != (gworkspace.RevokeResult{LocalUserID: clerk, Disabled: true, SessionsRevoked: 1}) {
		t.Fatalf("DisableGoogleUser on a temporarily banned account = (%+v, %v)", up, err)
	}
	var until time.Time
	if err := pool.QueryRow(ctx, `SELECT banned_until FROM auth.users WHERE id = $1`, clerk).Scan(&until); err != nil || !until.Equal(gwBannedUntil) {
		t.Fatalf("banned_until = (%v, %v), want %v", until, err, gwBannedUntil)
	}
	if again, err := revoker.DisableGoogleUser(ctx, "1002", at); err != nil || again != (gworkspace.RevokeResult{LocalUserID: clerk}) {
		t.Fatalf("repeat DisableGoogleUser = (%+v, %v), want no change", again, err)
	}
}
