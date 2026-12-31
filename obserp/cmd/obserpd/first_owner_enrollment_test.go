package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

func TestFirstOwnerEnrollmentAdmission(t *testing.T) {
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
		method := http.MethodPost
		if body == nil {
			method = http.MethodGet
		}
		res := doSameOriginReq(t, ts.Client(), method, ts.URL, path, body, cookie)
		data := map[string]any{}
		_ = json.Unmarshal(readAllClose(t, res), &data)
		if res.StatusCode != want {
			t.Fatalf("%s status %d, want %d", path, res.StatusCode, want)
		}
		return res, data
	}
	login := map[string]string{"email": "owner@example.invalid", "password": "Synthetic-Test!98"}
	res, setup := request("/api/auth/signup", map[string]string{"email": login["email"], "password": login["password"], "org_name": "First workspace"}, nil, 403)
	if setup["error"] != "mfa_required" || findSessionCookie(res, rt.vault.Name()) != nil {
		t.Fatal("signup admitted without a factor")
	}
	_, signupStatus := request("/api/auth/signup-status", nil, nil, 200)
	if signupStatus["open"] != false {
		t.Fatal("pristine installation still accepts a second signup")
	}
	firstTicket := findSessionCookie(res, enrollmentCookie)
	request("/api/auth/logout", map[string]string{}, firstTicket, 200)
	request(ownerEnrollmentPath, map[string]string{"code": "invalid"}, firstTicket, 401)
	// Recover by signing in with the password, just as after closing the tab.
	res, setup = request("/api/auth/login", login, nil, 403)
	key, _ := setup["setup_key"].(string)
	ticket := findSessionCookie(res, "obserp_owner_enrollment")
	if key == "" || ticket == nil {
		t.Fatal("missing first-owner enrollment transition")
	}
	const verify = "/api/auth/mfa/totp/enroll"
	request("/api/v2/erp/overview", nil, ticket, 401)
	request(verify, map[string]string{}, ticket, 400)
	request(verify, map[string]string{"code": "invalid"}, ticket, 403)
	code, err := nativeauth.GenerateTOTP(key, now, nativeauth.TOTPOptions{})
	if err != nil {
		t.Fatal("invalid enrollment key")
	}
	request(verify, map[string]string{"code": code}, nil, 401)
	res, data := request(verify, map[string]string{"code": code}, ticket, 200)
	vault := findSessionCookie(res, rt.vault.Name())
	if vault == nil || data["aal"] != "aal2" || data["org_name"] != "First workspace" || data["role"] != "owner" {
		t.Fatal("missing verified owner workspace")
	}
	request("/api/v2/erp/overview", nil, vault, 200)
	request(verify, map[string]string{"code": code}, ticket, 401)
	request("/api/auth/logout", map[string]string{}, vault, 200)
	res, data = request("/api/auth/login", login, nil, 200)
	if data["needs_mfa"] != true || data["setup_key"] != nil {
		t.Fatal("existing owner did not get the ordinary challenge")
	}
	vault = findSessionCookie(res, rt.vault.Name())
	request("/api/v2/erp/overview", nil, vault, 403)
	request("/api/auth/mfa/totp", map[string]string{"code": code}, vault, 409)
	next, err := nativeauth.GenerateTOTP(key, now.Add(30*time.Second), nativeauth.TOTPOptions{})
	if err != nil {
		t.Fatal("failed to generate next test code")
	}
	res, data = request("/api/auth/mfa/totp", map[string]string{"code": next}, vault, 200)
	if data["aal"] != "aal2" || data["org_name"] != "First workspace" {
		t.Fatal("enrolled sign-in lost workspace")
	}
	request("/api/v2/erp/overview", nil, findSessionCookie(res, rt.vault.Name()), 200)
}
