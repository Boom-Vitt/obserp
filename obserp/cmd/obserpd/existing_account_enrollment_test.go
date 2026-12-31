package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// An account that predates the installation's TOTP policy has no factor. Signing in must lead
// to enrollment, never to an aal1 workspace session.
func TestExistingAccountWithoutFactorEnrollsBeforeAccess(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "0"
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	const pass = "test-sovereign-pass-2026!"
	rt, err := buildDaemon(context.Background(), daemonConfig{Env: env, MemoryFixture: true, FixturePass: pass, FixtureTOTPRequired: true, DataDir: t.TempDir(), Now: clock}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()

	// A member who enrolled earlier (the App Review account) keeps the ordinary code step.
	const memberID = "33333333-3333-4333-8333-333333333333"
	const memberSeed = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	memberHash, err := nativeauth.HashPasswordArgon2id(pass)
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: memberID, Email: "review-member@example.invalid", EncryptedPass: memberHash},
		fixtureMembership{UserID: memberID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member},
		[]nativeauth.MFAFactorRecord{{ID: "44444444-4444-4444-8444-444444444444", UserID: memberID, FactorType: "totp", Status: "verified", TOTPSeed: memberSeed}}, nil)

	request := func(path string, body any, cookie *http.Cookie, want int) (*http.Response, map[string]any) {
		t.Helper()
		method := http.MethodPost
		if body == nil {
			method = http.MethodGet
		}
		res := doSameOriginReq(t, ts.Client(), method, ts.URL, path, body, cookie)
		data := map[string]any{}
		_ = json.Unmarshal(readAllClose(t, res), &data)
		if res.StatusCode != want {
			t.Fatalf("%s status %d, want %d (%v)", path, res.StatusCode, want, data["error"])
		}
		return res, data
	}
	owner := map[string]string{"email": fixtureEmail, "password": pass}

	// 1. Password sign-in without a factor issues only an enrollment ticket.
	res, setup := request("/api/auth/login", owner, nil, http.StatusForbidden)
	key, _ := setup["setup_key"].(string)
	uri, _ := setup["otpauth_uri"].(string)
	ticket := findSessionCookie(res, enrollmentCookie)
	if setup["error"] != "mfa_required" || key == "" || ticket == nil || findSessionCookie(res, rt.vault.Name()) != nil {
		t.Fatalf("existing account signed in without enrollment: %v", setup)
	}
	if !strings.HasPrefix(uri, "otpauth://totp/") || !strings.Contains(uri, "secret="+key) {
		t.Fatalf("enrollment lacks an authenticator link: %q", uri)
	}
	request("/api/v2/erp/overview", nil, ticket, http.StatusUnauthorized)
	request("/api/auth/session", nil, ticket, http.StatusUnauthorized)

	// 2. A wrong code is refused; the right code installs the factor at aal2 with recovery codes.
	request(ownerEnrollmentPath, map[string]string{"code": "000000"}, ticket, http.StatusForbidden)
	code, err := nativeauth.GenerateTOTP(key, now, nativeauth.TOTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	res, data := request(ownerEnrollmentPath, map[string]string{"code": code}, ticket, http.StatusOK)
	vault := findSessionCookie(res, rt.vault.Name())
	recovery, _ := data["recovery_codes"].([]any)
	if vault == nil || data["aal"] != "aal2" || data["role"] != "owner" || data["org_id"] != fixtureOrgID || len(recovery) != 10 {
		t.Fatalf("enrollment did not admit the existing owner: %v", data)
	}
	request("/api/v2/erp/overview", nil, vault, http.StatusOK)
	request(ownerEnrollmentPath, map[string]string{"code": code}, ticket, http.StatusUnauthorized)
	request("/api/auth/logout", map[string]string{}, vault, http.StatusOK)

	// 3. The next sign-in asks for a code; the enrollment code cannot be replayed.
	signIn := func() *http.Cookie {
		t.Helper()
		res, data := request("/api/auth/login", owner, nil, http.StatusOK)
		if data["needs_mfa"] != true || data["setup_key"] != nil {
			t.Fatalf("enrolled owner did not get the code step: %v", data)
		}
		return findSessionCookie(res, rt.vault.Name())
	}
	stepUp := signIn()
	request("/api/v2/erp/overview", nil, stepUp, http.StatusForbidden)
	request("/api/auth/mfa/totp", map[string]string{"code": code}, stepUp, http.StatusConflict)
	request("/api/auth/mfa/totp", map[string]string{"code": "000000"}, stepUp, http.StatusUnauthorized)
	next, _ := nativeauth.GenerateTOTP(key, now.Add(30*time.Second), nativeauth.TOTPOptions{})
	res, data = request("/api/auth/mfa/totp", map[string]string{"code": next}, stepUp, http.StatusOK)
	if data["aal"] != "aal2" {
		t.Fatalf("code step did not reach aal2: %v", data)
	}
	request("/api/v2/erp/overview", nil, findSessionCookie(res, rt.vault.Name()), http.StatusOK)

	// 4. A recovery code works once.
	first, _ := recovery[0].(string)
	stepUp = signIn()
	request("/api/auth/mfa/recovery", map[string]string{"code": "AAAAA-AAAAA"}, stepUp, http.StatusUnauthorized)
	res, data = request("/api/auth/mfa/recovery", map[string]string{"code": strings.ToLower(first)}, stepUp, http.StatusOK)
	if data["aal"] != "aal2" || data["recovery_codes_left"] != float64(9) {
		t.Fatalf("recovery code did not reach aal2: %v", data)
	}
	request("/api/v2/erp/overview", nil, findSessionCookie(res, rt.vault.Name()), http.StatusOK)
	request("/api/auth/mfa/recovery", map[string]string{"code": first}, signIn(), http.StatusUnauthorized)

	// 5. Repeated wrong codes lock the account's code step for a while. The counter is per account,
	// so the spent recovery code refused just above already counts once.
	stepUp = signIn()
	var locked map[string]any
	for i := 0; i < maxSecondStepFailures-2; i++ {
		request("/api/auth/mfa/totp", map[string]string{"code": "000000"}, stepUp, http.StatusUnauthorized)
	}
	_, locked = request("/api/auth/mfa/totp", map[string]string{"code": "000000"}, stepUp, http.StatusTooManyRequests)
	if locked["error"] != "too_many_attempts" || locked["retry_after"] == nil {
		t.Fatalf("lockout lacks a retry time: %v", locked)
	}
	later, _ := nativeauth.GenerateTOTP(key, now.Add(60*time.Second), nativeauth.TOTPOptions{})
	request("/api/auth/mfa/totp", map[string]string{"code": later}, stepUp, http.StatusTooManyRequests)
	request("/api/auth/mfa/recovery", map[string]string{"code": recovery[1].(string)}, stepUp, http.StatusTooManyRequests)
	now = now.Add(secondStepLockout + time.Second)
	afterLock, _ := nativeauth.GenerateTOTP(key, now, nativeauth.TOTPOptions{})
	request("/api/auth/mfa/totp", map[string]string{"code": afterLock}, stepUp, http.StatusOK)

	// 6. The enrolled member is unchanged: code step, then member access.
	member := map[string]string{"email": "review-member@example.invalid", "password": pass}
	res, data = request("/api/auth/login", member, nil, http.StatusOK)
	if data["needs_mfa"] != true || data["setup_key"] != nil {
		t.Fatalf("enrolled member lost the code step: %v", data)
	}
	memberCode, _ := nativeauth.GenerateTOTP(memberSeed, now, nativeauth.TOTPOptions{})
	res, data = request("/api/auth/mfa/totp", map[string]string{"code": memberCode}, findSessionCookie(res, rt.vault.Name()), http.StatusOK)
	if data["aal"] != "aal2" || data["role"] != "member" {
		t.Fatalf("enrolled member sign-in changed: %v", data)
	}
}

// A vault cookie minted before the policy applied must not keep an aal1 session alive.
func TestPolicyChangeEndsFactorlessSession(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "0"
	const pass = "test-sovereign-pass-2026!"
	rt, err := buildDaemon(context.Background(), daemonConfig{Env: env, MemoryFixture: true, FixturePass: pass, DataDir: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	res := doSameOriginReq(t, ts.Client(), http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": fixtureEmail, "password": pass}, nil)
	readAllClose(t, res)
	vault := findSessionCookie(res, rt.vault.Name())
	if res.StatusCode != http.StatusOK || vault == nil {
		t.Fatalf("optional-policy sign-in changed: %d", res.StatusCode)
	}
	rt.memAuth.SetTOTPRequired(true)
	for path, want := range map[string]int{"/api/auth/session": http.StatusUnauthorized, "/api/v2/erp/overview": http.StatusForbidden} {
		res := doSameOriginReq(t, ts.Client(), http.MethodGet, ts.URL, path, nil, vault)
		readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s status %d, want %d", path, res.StatusCode, want)
		}
	}
}

// A synthetic first owner on a pristine daemon must enroll TOTP before workspace admission, and reaches the
// workspace only after a verified code.
func TestPristineFirstOwnerSignupEnrollsBeforeAdmission(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "0"
	now := time.Now().UTC()
	rt, err := buildDaemon(context.Background(), daemonConfig{Env: env, MemoryFixture: true, BlankStore: true, DataDir: t.TempDir(), Now: func() time.Time { return now }}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	request := func(path string, body any, cookie *http.Cookie, want int) (*http.Response, map[string]any) {
		t.Helper()
		method := http.MethodGet
		if body != nil {
			method = http.MethodPost
		}
		res := doSameOriginReq(t, ts.Client(), method, ts.URL, path, body, cookie)
		data := map[string]any{}
		_ = json.Unmarshal(readAllClose(t, res), &data)
		if res.StatusCode != want {
			t.Fatalf("%s %s status %d, want %d (%v)", method, path, res.StatusCode, want, data["error"])
		}
		return res, data
	}

	_, status := request("/api/auth/signup-status", nil, nil, 200)
	if status["open"] != true {
		t.Fatal("pristine daemon does not accept the first owner")
	}
	res, setup := request("/api/auth/signup", map[string]string{
		"email": "first-owner@example.invalid", "password": "Synthetic-First-Owner!26", "org_name": "Pristine workspace",
	}, nil, 403)
	key, _ := setup["setup_key"].(string)
	uri, _ := setup["otpauth_uri"].(string)
	ticket := findSessionCookie(res, enrollmentCookie)
	if setup["error"] != "mfa_required" || key == "" || !strings.HasPrefix(uri, "otpauth://totp/") || ticket == nil {
		t.Fatalf("signup did not start enrollment: %v", setup)
	}
	if findSessionCookie(res, rt.vault.Name()) != nil {
		t.Fatal("signup issued a session before enrollment")
	}

	// Before the code: no session and no workspace data.
	request("/api/auth/session", nil, ticket, 401)
	request("/api/v2/erp/overview", nil, ticket, 401)
	request("/api/v2/workspace/brand", nil, ticket, 401)
	request(ownerEnrollmentPath, map[string]string{"code": "000000"}, ticket, 403)
	request("/api/v2/erp/overview", nil, ticket, 401)

	code, err := nativeauth.GenerateTOTP(key, now, nativeauth.TOTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	res, admitted := request(ownerEnrollmentPath, map[string]string{"code": code}, ticket, 200)
	vault := findSessionCookie(res, rt.vault.Name())
	codes, _ := admitted["recovery_codes"].([]any)
	if vault == nil || admitted["aal"] != "aal2" || admitted["role"] != "owner" || admitted["org_name"] != "Pristine workspace" || len(codes) != nativeauth.RecoveryCodeCount {
		t.Fatalf("verified code did not admit the owner: %v", admitted)
	}
	_, session := request("/api/auth/session", nil, vault, 200)
	if session["authenticated"] != true || session["aal"] != "aal2" {
		t.Fatalf("admitted session = %v", session)
	}
	request("/api/v2/erp/overview", nil, vault, 200)
	_, brand := request("/api/v2/workspace/brand", nil, vault, 200)
	if brand["org_name"] != "Pristine workspace" {
		t.Fatalf("brand = %v", brand)
	}
	_, status = request("/api/auth/signup-status", nil, nil, 200)
	if status["open"] != false {
		t.Fatal("signup stayed open after the first owner")
	}
}
