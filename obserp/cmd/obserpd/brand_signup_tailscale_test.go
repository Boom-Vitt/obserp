package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func makeTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 244, G: 118, B: 33, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSignupBrandAndTailscaleWorkflows(t *testing.T) {
	t.Parallel()
	// The shell fixture uses the real CLI executor. Waiting for its process
	// cannot advance the test clock or trip the CLI deadlines on a busy host.
	synctest.Test(t, testSignupBrandAndTailscaleWorkflows)
}

func testSignupBrandAndTailscaleWorkflows(t *testing.T) {
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(77),
	}, "127.0.0.1:3100")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	rt.photoReviewer = fixturePhotoReview

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	// Keep the transport inside the test clock, where its connections were opened.
	client := ts.Client()
	client.Timeout = 20 * time.Second

	// 1. Signup status open initially.
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/signup-status", nil, nil)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"open":true`) {
		t.Fatalf("signup-status = (%d, %s)", res.StatusCode, body)
	}

	// 2. Reject weak password and duplicate email.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email":    "weak@siam.test",
		"password": "short",
		"org_name": "Weak Co",
	}, nil)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on weak password, got %d", res.StatusCode)
	}

	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email":    fixtureEmail,
		"password": "Valid-Sovereign-2026!",
		"org_name": "Dup Co",
	}, nil)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on existing email, got %d", res.StatusCode)
	}

	// 3. Valid signup provisions workspace + issues session cookie.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email":    "founder@siamroast.test",
		"password": "Siam-Roast-Password-2026!",
		"org_name": "Siam Roast Co.",
		"segment":  "business",
	}, nil)
	signupBody := readAllClose(t, res)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: code=%d body=%s", res.StatusCode, signupBody)
	}
	var signed struct {
		Authenticated bool   `json:"authenticated"`
		OrgID         string `json:"org_id"`
		OrgName       string `json:"org_name"`
	}
	if err := json.Unmarshal(signupBody, &signed); err != nil || !signed.Authenticated || signed.OrgID == "" || signed.OrgName != "Siam Roast Co." {
		t.Fatalf("unexpected signup body: %s (%v)", signupBody, err)
	}
	cookies := res.Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected vault session cookie on signup")
	}
	cookie := cookies[0]

	// 4. Reject SVG logo upload; accept valid PNG + company rename.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/workspace/brand", map[string]any{
		"logo_base64": "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)),
	}, cookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting SVG logo, got %d", res.StatusCode)
	}

	pngBytes := makeTestPNG(t)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/workspace/brand", map[string]any{
		"name":        "Siam Roast Flagship",
		"logo_base64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	}, cookie)
	brandBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(brandBody), `"has_logo":true`) || !strings.Contains(string(brandBody), "Siam Roast Flagship") {
		t.Fatalf("brand update = (%d, %s)", res.StatusCode, brandBody)
	}

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/brand/logo", nil, cookie)
	gotLogo := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || res.Header.Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(gotLogo, pngBytes) {
		t.Fatalf("GET brand logo = (%d, nosniff=%q, len=%d)", res.StatusCode, res.Header.Get("X-Content-Type-Options"), len(gotLogo))
	}

	// Clear logo returns 404 on subsequent fetch.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/workspace/brand", map[string]any{"clear_logo": true}, cookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clear logo status = %d", res.StatusCode)
	}
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/brand/logo", nil, cookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after clearing logo, got %d", res.StatusCode)
	}

	// 5. Non-admin staff member gets 403 on brand/serve/pair mutations.
	staffID := uuid.NewString()
	staffPassHash, err := nativeauth.HashPasswordArgon2id("Staff-Pass-2026!")
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID:            staffID,
		Email:         "staff@siamroast.test",
		EncryptedPass: staffPassHash,
	}, fixtureMembership{
		UserID:  staffID,
		OrgID:   signed.OrgID,
		OrgName: "Siam Roast Flagship",
		Role:    erpwire.Member,
	}, nil, nil)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]any{
		"email":    "staff@siamroast.test",
		"password": "Staff-Pass-2026!",
	}, nil)
	_ = readAllClose(t, res)
	staffCookies := res.Cookies()
	if len(staffCookies) == 0 {
		t.Fatal("expected vault session cookie on staff login")
	}
	staffCookie := staffCookies[0]

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/acl", nil, cookie)
	aclBody := string(readAllClose(t, res))
	if res.StatusCode != http.StatusOK || !strings.Contains(aclBody, staffID) ||
		!strings.Contains(aclBody, "Technology Operations") || strings.Contains(aclBody, fixtureUserID) {
		t.Fatalf("owner ACL returned unexpected workspace directory: %d %s", res.StatusCode, aclBody)
	}

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/acl", nil, staffCookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("member ACL status = %d", res.StatusCode)
	}

	for _, forbiddenPath := range []string{"/api/v2/workspace/brand", "/api/v2/network/tailscale/serve", "/api/v2/network/tailscale/pair"} {
		fRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, forbiddenPath, map[string]any{"name": "Hack"}, staffCookie)
		_ = readAllClose(t, fRes)
		if fRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for member on %s, got %d", forbiddenPath, fRes.StatusCode)
		}
	}

	// 6. Tailscale discovery + Serve setup + single-use pairing QR + device list & revoke.
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "served")
	cliScript := filepath.Join(dir, "tailscale")
	scriptBody := `#!/bin/sh
if [ "$1" = "status" ] && [ "$2" = "--json" ]; then
  printf '{"BackendState":"Running","MagicDNSSuffix":"tailnet-siam.ts.net","Self":{"Online":true,"HostName":"siam-mac","DNSName":"siam-mac.tailnet-siam.ts.net.","TailscaleIPs":["100.64.0.42"]}}\n'
  exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "status" ] && [ "$3" = "--json" ]; then
  if [ -f "` + stateFile + `" ]; then
    printf '{"TCP":{"443":{"HTTPS":true}},"Web":{"siam-mac.tailnet-siam.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:3100"}}}}}\n'
  else
    printf '{}\n'
  fi
  exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "--bg" ]; then
  : > "` + stateFile + `"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(cliScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	rt.env.TailscaleCLI = bundle.TailscaleCLI(cliScript)

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/network/tailscale", nil, cookie)
	tsBefore := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(tsBefore), `"running":true`) || !strings.Contains(string(tsBefore), `"serve_ready":false`) {
		t.Fatalf("tailscale status before = (%d, %s)", res.StatusCode, tsBefore)
	}

	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/network/tailscale/serve", map[string]any{"port": 443}, cookie)
	tsAfter := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(tsAfter), `"serve_ready":true`) || !strings.Contains(string(tsAfter), "https://siam-mac.tailnet-siam.ts.net") {
		t.Fatalf("tailscale serve = (%d, %s)", res.StatusCode, tsAfter)
	}

	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/network/tailscale/pair", map[string]any{}, cookie)
	pairBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("pair failed: code=%d body=%s", res.StatusCode, pairBody)
	}
	var pairPayload struct {
		PairingURI string `json:"pairing_uri"`
		Origin     string `json:"origin"`
	}
	if err := json.Unmarshal(pairBody, &pairPayload); err != nil || !strings.HasPrefix(pairPayload.PairingURI, "bbn-pair://redeem?") {
		t.Fatalf("unexpected pair payload: %s", pairBody)
	}
	parsedURI, err := url.Parse(pairPayload.PairingURI)
	if err != nil {
		t.Fatal(err)
	}
	rawToken := parsedURI.Query().Get("token")
	if rawToken == "" {
		t.Fatalf("missing token in pairing URI %s", pairPayload.PairingURI)
	}

	// Redeem token once -> 201; replay -> 401.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/network/tailscale/pair/redeem", map[string]any{
		"token":       rawToken,
		"device_name": "Owner iPhone 16",
		"platform":    "ios",
	}, nil)
	redeemBody := readAllClose(t, res)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("redeem = (%d, %s)", res.StatusCode, redeemBody)
	}
	var redeemed struct {
		Device pairedDeviceRecord `json:"device"`
	}
	if err := json.Unmarshal(redeemBody, &redeemed); err != nil || redeemed.Device.ID == "" {
		t.Fatalf("unexpected redeem payload: %s", redeemBody)
	}

	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/network/tailscale/pair/redeem", map[string]any{
		"token": rawToken,
	}, nil)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed pair token, got %d", res.StatusCode)
	}

	// A member's phone pairs from a QR the owner issues; the pairing completes without the member ever reading the list.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/network/tailscale/pair", map[string]any{}, cookie)
	memberPairBody := readAllClose(t, res)
	var memberPair struct {
		PairingURI string `json:"pairing_uri"`
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(memberPairBody, &memberPair) != nil {
		t.Fatalf("pair for the member's phone = (%d, %s)", res.StatusCode, memberPairBody)
	}
	memberURI, err := url.Parse(memberPair.PairingURI)
	if err != nil {
		t.Fatal(err)
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/network/tailscale/pair/redeem", map[string]any{
		"token": memberURI.Query().Get("token"), "device_name": "Staff Pixel 9", "platform": "android",
	}, nil)
	if body := readAllClose(t, res); res.StatusCode != http.StatusCreated {
		t.Fatalf("member's phone redeem = (%d, %s)", res.StatusCode, body)
	}

	// The list names phones and this Mac's address: owner and network roles read it, a plain member gets 403
	// (a record names who issued its token, not whose phone it is) and a status that says the list is not theirs.
	netID := uuid.NewString()
	netHash, err := nativeauth.HashPasswordArgon2id("Network-Pass-2026!")
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: netID, Email: "network@siamroast.test", EncryptedPass: netHash}, fixtureMembership{
		UserID: netID, OrgID: signed.OrgID, OrgName: "Siam Roast Flagship", Role: erpwire.Member, Permissions: []string{"network:access"},
		RoleGrants: []erpwire.RoleGrant{{RoleKey: "technology_ops", Permissions: []string{"network:access"}}},
	}, nil, nil)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]any{
		"email": "network@siamroast.test", "password": "Network-Pass-2026!",
	}, nil)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusOK || len(res.Cookies()) == 0 {
		t.Fatalf("network role login = %d", res.StatusCode)
	}
	netCookie := res.Cookies()[0]
	for _, who := range []struct {
		name   string
		cookie *http.Cookie
		sees   bool
	}{
		{"owner", cookie, true},
		{"network role", netCookie, true},
		{"plain member", staffCookie, false},
	} {
		res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/network/tailscale/devices", nil, who.cookie)
		list := string(readAllClose(t, res))
		named := strings.Contains(list, "Owner iPhone 16") && strings.Contains(list, "Staff Pixel 9")
		if who.sees && (res.StatusCode != http.StatusOK || !named) {
			t.Fatalf("%s list devices = (%d, %s), want both phones", who.name, res.StatusCode, list)
		}
		if !who.sees && (res.StatusCode != http.StatusForbidden || strings.Contains(list, "iPhone") || strings.Contains(list, "Pixel") || strings.Contains(list, "ts.net")) {
			t.Fatalf("%s list devices = (%d, %s), want 403 with no device", who.name, res.StatusCode, list)
		}
		res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/network/tailscale", nil, who.cookie)
		status := string(readAllClose(t, res))
		want := `"can_view_devices":false`
		if who.sees {
			want = `"can_view_devices":true`
		}
		if res.StatusCode != http.StatusOK || !strings.Contains(status, want) {
			t.Fatalf("%s tailscale status = (%d, %s), want can_view_devices %v", who.name, res.StatusCode, status, who.sees)
		}
	}

	// List and revoke paired device.
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/network/tailscale/devices", nil, cookie)
	devBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(devBody), "Owner iPhone 16") {
		t.Fatalf("list devices = (%d, %s)", res.StatusCode, devBody)
	}

	res = doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/network/tailscale/devices?id="+redeemed.Device.ID, nil, cookie)
	revBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || strings.Contains(string(revBody), "Owner iPhone 16") {
		t.Fatalf("revoke device = (%d, %s)", res.StatusCode, revBody)
	}

	// 7. Locking signup returns open:false and 403 on /api/auth/signup.
	rt.memAuth.SetSignupClosed(true)
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/signup-status", nil, nil)
	closedBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(closedBody), `"open":false`) {
		t.Fatalf("expected open:false after lock, got (%d, %s)", res.StatusCode, closedBody)
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email":    "late@siam.test",
		"password": "Late-Valid-Password-2026!",
		"org_name": "Late Co",
	}, nil)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 after lock, got %d", res.StatusCode)
	}
}
