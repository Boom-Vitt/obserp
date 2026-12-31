package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/Boom-Vitt/obserp/internal/update"
)

func TestMobileInstanceBootstrapAndSPA(t *testing.T) {
	t.Setenv("OBSERP_MOBILE_LOCAL_ONLY", "1")
	dataDir := t.TempDir()
	inst, err := StartMobileInstance(dataDir)
	if err != nil {
		t.Fatalf("StartMobileInstance failed: %v", err)
	}

	if inst.Version() != update.AppVersion {
		t.Fatalf("expected version %q, got %q", update.AppVersion, inst.Version())
	}
	if !strings.HasPrefix(inst.BaseURL(), "http://127.0.0.1:") {
		t.Fatalf("expected loopback base URL, got %q", inst.BaseURL())
	}

	// 1. Version & health endpoints work without auth.
	verResp, err := http.Get(inst.BaseURL() + "/api/mobile/version")
	if err != nil {
		t.Fatalf("GET /api/mobile/version failed: %v", err)
	}
	defer verResp.Body.Close()
	if verResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /api/mobile/version, got %d", verResp.StatusCode)
	}
	var verPayload map[string]any
	if err := json.NewDecoder(verResp.Body).Decode(&verPayload); err != nil {
		t.Fatalf("decode version payload: %v", err)
	}
	if verPayload["version"] != update.AppVersion {
		t.Fatalf("expected payload version %q, got %v", update.AppVersion, verPayload["version"])
	}

	// 2. Rejects missing or wrong bootstrap token.
	badResp, err := http.Get(inst.BaseURL() + "/auth/mobile-bootstrap?token=wrong")
	if err != nil {
		t.Fatalf("GET invalid bootstrap failed: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid token, got %d", badResp.StatusCode)
	}

	// 3. One-time valid bootstrap with WKWebView/WebView Fetch-Metadata headers mints CookieVault session and redirects to Cream Ledger SPA.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := &http.Client{Jar: jar}

	entryURL := inst.EntryURL()
	bootReq, err := http.NewRequest(http.MethodGet, entryURL, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	bootReq.Header.Set("Sec-Fetch-Site", "none")
	bootReq.Header.Set("Sec-Fetch-Mode", "navigate")
	bootReq.Header.Set("Sec-Fetch-Dest", "document")
	bootResp, err := client.Do(bootReq)
	if err != nil {
		t.Fatalf("GET EntryURL failed: %v", err)
	}
	spaBody, _ := io.ReadAll(bootResp.Body)
	_ = bootResp.Body.Close()
	if bootResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after redirect to /, got %d", bootResp.StatusCode)
	}
	if !strings.Contains(string(spaBody), "obserp") {
		t.Fatalf("expected embedded Cream Ledger SPA HTML")
	}

	// 4. Replaying the consumed bootstrap token is strictly refused (single-use).
	noRedirectClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	replayResp, err := noRedirectClient.Get(entryURL)
	if err != nil {
		t.Fatalf("replay GET failed: %v", err)
	}
	_ = replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on token replay, got %d", replayResp.StatusCode)
	}
	if !strings.HasSuffix(inst.EntryURL(), "/") {
		t.Fatalf("expected EntryURL after bootstrap to point to /, got %q", inst.EntryURL())
	}

	// 5. Only the local device owner is provisioned, with standard non-clinical owner access.
	if len(inst.rt.memAuth.users) != 1 {
		t.Fatal("blank local workspace created extra accounts")
	}
	for _, permission := range inst.rt.memAuth.memberships[fixtureUserID].Permissions {
		if strings.HasPrefix(permission, "clinic:") {
			t.Fatal("blank local owner gained clinical access")
		}
	}
	sessResp, err := client.Get(inst.BaseURL() + "/api/auth/session")
	if err != nil {
		t.Fatalf("GET /api/auth/session failed: %v", err)
	}
	defer sessResp.Body.Close()
	if sessResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /api/auth/session, got %d", sessResp.StatusCode)
	}
	var sess map[string]any
	if err := json.NewDecoder(sessResp.Body).Decode(&sess); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if sess["authenticated"] != true || sess["email"] != localOwnerEmail {
		t.Fatalf("unexpected session payload: %+v", sess)
	}

	// 6. Blank local mobile store starts empty (0 seeded sample rows) and persists user-created rows across restarts.
	clientsRes := doSameOriginReq(t, client, http.MethodGet, inst.BaseURL(), "/api/v2/commercial/clients", nil, nil)
	clientsBody := readAllClose(t, clientsRes)
	var listPayload struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(clientsBody, &listPayload); err != nil || len(listPayload.Items) != 0 {
		t.Fatalf("expected 0 initial clients in blank store, got %d body=%s", len(listPayload.Items), clientsBody)
	}
	invRes := doSameOriginReq(t, client, http.MethodGet, inst.BaseURL(), "/api/v2/finance/invoices", nil, nil)
	invBody := readAllClose(t, invRes)
	var invPayload struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(invBody, &invPayload); err != nil || len(invPayload.Items) != 0 {
		t.Fatalf("expected 0 initial invoices in blank store, got %d body=%s", len(invPayload.Items), invBody)
	}

	createRes := doSameOriginReq(t, client, http.MethodPost, inst.BaseURL(), "/api/v2/commercial/clients", map[string]string{
		"name":  "User Entered Client",
		"email": "user@example.th",
	}, nil)
	_ = createRes.Body.Close()
	if createRes.StatusCode != http.StatusOK && createRes.StatusCode != http.StatusCreated {
		t.Fatalf("expected client create success, got %d", createRes.StatusCode)
	}
	_ = inst.Stop()

	// Restart in same dataDir and confirm persistence without demo seeding.
	inst2, err := StartMobileInstance(dataDir)
	if err != nil {
		t.Fatalf("restart StartMobileInstance failed: %v", err)
	}
	defer func() { _ = inst2.Stop() }()

	jar2, _ := cookiejar.New(nil)
	client2 := &http.Client{Jar: jar2}
	bootReq2, _ := http.NewRequest(http.MethodGet, inst2.EntryURL(), nil)
	bootReq2.Header.Set("Sec-Fetch-Site", "none")
	bootReq2.Header.Set("Sec-Fetch-Mode", "navigate")
	bootReq2.Header.Set("Sec-Fetch-Dest", "document")
	r2, err := client2.Do(bootReq2)
	if err != nil {
		t.Fatalf("second bootstrap failed: %v", err)
	}
	_ = r2.Body.Close()

	afterRes := doSameOriginReq(t, client2, http.MethodGet, inst2.BaseURL(), "/api/v2/commercial/clients", nil, nil)
	afterBody := readAllClose(t, afterRes)
	if !strings.Contains(string(afterBody), "User Entered Client") {
		t.Fatalf("expected persisted client across restart, got %s", afterBody)
	}
}

func TestMobileSharedServerProxyOverTLS(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "0"
	// 1. Mock desktop model server behind main server.
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
		case "/v1/chat/completions":
			writeOpenAIReply(w, readOpenAIChat(r).Stream, "ตอบจากเครื่องหลักผ่าน Tailscale Single DB")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL

	// 2. Start main desktop obserpd runtime with blank store and TLS 1.3 serving https://obserp-dev.example.ts.net.
	const tailnetHost = "obserp-dev.example.ts.net"
	const tailnetOrigin = "https://" + tailnetHost
	pass := "test-sovereign-pass-2026!"
	cert, roots, err := kernel.SelfSignedLoopbackCert([]string{tailnetHost}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mainRT, err := buildDaemon(context.Background(), daemonConfig{
		Env:            env,
		TLSCerts:       []tls.Certificate{cert},
		ListenAddr:     "127.0.0.1:3199",
		MemoryFixture:  true,
		BlankStore:     true,
		FixturePass:    pass,
		AllowedHosts:   []string{tailnetHost},
		AllowedOrigins: []string{tailnetOrigin},
	}, "127.0.0.1:3199")
	if err != nil {
		t.Fatalf("build main desktop daemon: %v", err)
	}
	defer mainRT.Close()

	mainTLS := httptest.NewUnstartedServer(mainRT.server)
	mainTLS.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	mainTLS.StartTLS()
	defer mainTLS.Close()

	// Map *.ts.net traffic in mobile's TLS proxy to mainTLS's local address while presenting real *.ts.net Host/Origin.
	mainAddr := mainTLS.Listener.Addr().String()
	baseTr := mainTLS.Client().Transport.(*http.Transport).Clone()
	baseTr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}
	baseTr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, mainAddr)
	}

	mobileCert, mobileRoots, err := kernel.SelfSignedLoopbackCert([]string{"127.0.0.1"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mobileCfg := daemonConfig{
		Env:               env,
		TLSCerts:          []tls.Certificate{mobileCert},
		MainServerOrigin:  tailnetOrigin,
		tailnetHTTPClient: &http.Client{Transport: baseTr, Timeout: 10 * time.Second},
	}
	mobileDir := t.TempDir()
	mobileInst, err := startMobileInstanceWithConfig(mobileDir, mobileCfg, false)
	if err != nil {
		t.Fatalf("startMobileInstanceWithConfig failed: %v", err)
	}
	defer func() { _ = mobileInst.Stop() }()

	if !strings.HasSuffix(mobileInst.EntryURL(), "/") {
		t.Fatalf("shared server mobile EntryURL should point directly to /, got %q", mobileInst.EntryURL())
	}

	localClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: mobileRoots, MinVersion: tls.VersionTLS13}}, Timeout: 10 * time.Second}
	for _, origin := range []string{"https://wrong.example.ts.net", tailnetOrigin} {
		res := doSameOriginReq(t, localClient, http.MethodPost, mobileInst.BaseURL(), "/api/mobile/server", map[string]string{"origin": origin}, nil)
		readAllClose(t, res)
		if (res.StatusCode == http.StatusOK) != (origin == tailnetOrigin) || mobileInst.getServerOrigin() != tailnetOrigin {
			t.Fatalf("unexpected reconnect status %d", res.StatusCode)
		}
	}
	verRes, err := localClient.Get(mobileInst.BaseURL() + "/api/mobile/version")
	if err != nil {
		t.Fatalf("GET /api/mobile/version failed: %v", err)
	}
	verBody := readAllClose(t, verRes)
	if !strings.Contains(string(verBody), `"mode":"shared_tailscale_server"`) {
		t.Fatalf("expected shared_tailscale_server mode, got %s", verBody)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := localClient
	client.Jar = jar

	t.Run("mobile signup completes enrollment on the shared server", func(t *testing.T) {
		signup := doSameOriginReq(t, client, http.MethodPost, mobileInst.BaseURL(), "/api/auth/signup", map[string]string{
			"email": "new-owner@example.invalid", "password": "New-Owner-2026!", "org_name": "Shared workspace",
		}, nil)
		var setup struct {
			Key string `json:"setup_key"`
		}
		body := readAllClose(t, signup)
		if signup.StatusCode != http.StatusForbidden || json.Unmarshal(body, &setup) != nil || setup.Key == "" {
			t.Fatalf("expected mobile enrollment prompt, status %d", signup.StatusCode)
		}
		code, err := nativeauth.GenerateTOTP(setup.Key, time.Now().UTC(), nativeauth.TOTPOptions{})
		if err != nil {
			t.Fatal(err)
		}
		verify := doSameOriginReq(t, client, http.MethodPost, mobileInst.BaseURL(), ownerEnrollmentPath, map[string]string{"code": code}, nil)
		body = readAllClose(t, verify)
		if verify.StatusCode != http.StatusOK || !strings.Contains(string(body), `"aal":"aal2"`) || !strings.Contains(string(body), `"org_name":"Shared workspace"`) {
			t.Fatalf("mobile owner admission failed, status %d", verify.StatusCode)
		}
		logout := doSameOriginReq(t, client, http.MethodPost, mobileInst.BaseURL(), "/api/auth/logout", nil, nil)
		readAllClose(t, logout)
		if logout.StatusCode != http.StatusOK {
			t.Fatalf("mobile logout returned %d", logout.StatusCode)
		}
	})

	// 3. Log in through mobile loopback proxy -> the main server requires TOTP and the fixture owner has no factor, so the
	// phone gets the enrollment step; the verified code stores the HttpOnly session cookie.
	loginRes := doSameOriginReq(t, client, http.MethodPost, mobileInst.BaseURL(), "/api/auth/login", map[string]string{
		"email":    fixtureEmail,
		"password": pass,
	}, nil)
	var enroll struct {
		Key string `json:"setup_key"`
		URI string `json:"otpauth_uri"`
	}
	enrollBody := readAllClose(t, loginRes)
	if loginRes.StatusCode != http.StatusForbidden || json.Unmarshal(enrollBody, &enroll) != nil || enroll.Key == "" ||
		!strings.HasPrefix(enroll.URI, "otpauth://totp/") {
		t.Fatalf("mobile proxy login should start enrollment: status=%d body=%s", loginRes.StatusCode, enrollBody)
	}
	enrollCode, err := nativeauth.GenerateTOTP(enroll.Key, time.Now().UTC(), nativeauth.TOTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	loginRes = doSameOriginReq(t, client, http.MethodPost, mobileInst.BaseURL(), ownerEnrollmentPath, map[string]string{"code": enrollCode}, nil)
	loginBody := readAllClose(t, loginRes)
	if loginRes.StatusCode != http.StatusOK || !strings.Contains(string(loginBody), `"authenticated":true`) ||
		!strings.Contains(string(loginBody), `"aal":"aal2"`) {
		t.Fatalf("mobile proxy enrollment failed: status=%d body=%s", loginRes.StatusCode, loginBody)
	}
	cookie := findSessionCookie(loginRes, kernel.HostCookieName+mobileCookieSuffix(tailnetOrigin))
	if cookie == nil {
		t.Fatal("TLS login returned no host-prefixed session cookie")
	}
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" || cookie.Path != "/" {
		t.Fatalf("TLS login status=%d host-prefixed=true Secure=%t HttpOnly=%t SameSiteStrict=%t hostOnly=%t rootPath=%t", loginRes.StatusCode, cookie.Secure, cookie.HttpOnly, cookie.SameSite == http.SameSiteStrictMode, cookie.Domain == "", cookie.Path == "/")
	}

	// 4. Shared brand endpoint returns main server org profile.
	brandRes := doSameOriginReq(t, client, http.MethodGet, mobileInst.BaseURL(), "/api/v2/workspace/brand", nil, nil)
	brandBody := readAllClose(t, brandRes)
	if brandRes.StatusCode != http.StatusOK || !strings.Contains(string(brandBody), `"org_name"`) {
		t.Fatalf("GET /api/v2/workspace/brand through proxy=%d body=%s", brandRes.StatusCode, brandBody)
	}

	// 5. Mutating POST through mobile proxy writes directly into main server store (Rewritten Origin/CSRF passes).
	addRes := doSameOriginReq(t, client, http.MethodPost, mobileInst.BaseURL(), "/api/v2/commercial/clients", map[string]string{
		"name":  "Shared DB Customer",
		"email": "shared@example.th",
	}, nil)
	addBody := readAllClose(t, addRes)
	if addRes.StatusCode != http.StatusOK && addRes.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v2/commercial/clients through proxy=%d body=%s", addRes.StatusCode, addBody)
	}
	checkRes := doSameOriginReq(t, client, http.MethodGet, mobileInst.BaseURL(), "/api/v2/commercial/clients", nil, nil)
	checkBody := readAllClose(t, checkRes)
	if !strings.Contains(string(checkBody), "Shared DB Customer") {
		t.Fatalf("expected shared DB customer from main server, got %s", checkBody)
	}

	// 6. AI chat streams from main server over Tailscale TLS proxy.
	chatRes := doSameOriginReq(t, client, http.MethodPost, mobileInst.BaseURL(), "/api/v2/ai/chat", map[string]any{
		"scope":   "erp",
		"message": "สวัสดี",
	}, nil)
	defer chatRes.Body.Close()
	if chatRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v2/ai/chat through proxy=%d", chatRes.StatusCode)
	}
	chatRaw, _ := io.ReadAll(chatRes.Body)
	var reply strings.Builder // clients join the token deltas; a Thai answer may arrive in more pieces
	for _, line := range strings.Split(string(chatRaw), "\n") {
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) == nil && ev["type"] == "token" {
			reply.WriteString(toString(ev["delta"]))
		}
	}
	if !strings.Contains(reply.String(), "ตอบจากเครื่องหลักผ่าน Tailscale Single DB") {
		t.Fatalf("expected streamed AI response from main server, got %s", chatRaw)
	}
	// A new embedded kernel serves the SPA with its own vault. A browser still
	// holding the upstream session must reach the same saved record afterwards.
	if err := mobileInst.Stop(); err != nil {
		t.Fatal(err)
	}
	mobileInst, err = startMobileInstanceWithConfig(mobileDir, mobileCfg, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/assistant", "/api/auth/session", "/api/v2/commercial/clients"} {
		res := doSameOriginReq(t, client, http.MethodGet, mobileInst.BaseURL(), path, nil, nil)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK || path == "/api/v2/commercial/clients" && !strings.Contains(string(body), "Shared DB Customer") {
			t.Fatalf("after restart %s status=%d", path, res.StatusCode)
		}
	}

}

func TestMobileVaultCookieIsScopedToPairedOrigin(t *testing.T) {
	t.Parallel()
	const originA, originB = "https://a.ts.net", "https://b.ts.net"
	in := httptest.NewRequest(http.MethodGet, "https://127.0.0.1/", nil)
	in.AddCookie(&http.Cookie{Name: kernel.HostCookieName + mobileCookieSuffix(originA), Value: "synthetic-A"})
	in.AddCookie(&http.Cookie{Name: kernel.HostCookieName + mobileCookieSuffix(originB), Value: "synthetic-B"})
	in.AddCookie(&http.Cookie{Name: kernel.HostCookieName, Value: "local-vault"})
	out := in.Clone(context.Background())
	forwardMobileCookies(in, out, mobileCookieSuffix(originB))
	cookies := out.Cookies()
	if len(cookies) != 1 || cookies[0].Name != kernel.HostCookieName || cookies[0].Value != "synthetic-B" {
		t.Fatal("wrong paired-origin cookie selection")
	}
}

func TestTailnetRelayOriginsAndAdminBlock(t *testing.T) {
	t.Parallel()
	// 1. Validate strict Tailscale HTTPS *.ts.net origin policy.
	validOrigin, err := validateTailscaleAIOrigin("https://obserp-dev.example.ts.net:3449/")
	if err != nil || validOrigin != "https://obserp-dev.example.ts.net:3449" {
		t.Fatalf("expected valid Tailscale origin, got %q err=%v", validOrigin, err)
	}
	for _, rejected := range []string{
		"http://obserp-dev.example.ts.net:3449", // cleartext refused
		"https://api.openai.com",                                 // public cloud refused
		"https://198.51.100.10:3449",                             // arbitrary IP refused
		"https://user:pass@node.example.ts.net:3449",          // credentials refused
		"https://node.example.ts.net:3449/evil",               // path refused
	} {
		if _, vErr := validateTailscaleAIOrigin(rejected); vErr == nil {
			t.Fatalf("expected %q to be rejected by validateTailscaleAIOrigin", rejected)
		}
	}

	// 2. Mock loopback model server that strictly rejects non-loopback Host headers with 403.
	var mockLoopbackHost string
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != mockLoopbackHost {
			http.Error(w, "non-loopback Host rejected", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M", "SuraponOCR/typhoon-ocr2-0.8b:latest")
		case "/v1/chat/completions":
			writeOpenAIReply(w, readOpenAIChat(r).Stream, "เชื่อมต่อผ่าน Tailscale สำเร็จ ยอดใบแจ้งหนี้ ฿104,000.00 ครับ")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	mockLoopbackHost = strings.TrimPrefix(mockAI.URL, "http://")

	// 3. Wrap the mock in the inference-only Tailscale relay and expose via TLS 1.3.
	relayData := filepath.Join(t.TempDir(), "pg")
	relayToken, err := addAIRelayDeviceToken(relayData, "test-phone")
	if err != nil {
		t.Fatal(err)
	}
	relayHandler, err := newTailnetAIRelayHandler(mockAI.URL, aiRelayTokensPath(relayData))
	if err != nil {
		t.Fatalf("newTailnetAIRelayHandler failed: %v", err)
	}
	tlsRelay := httptest.NewUnstartedServer(relayHandler)
	tlsRelay.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	tlsRelay.StartTLS()
	defer tlsRelay.Close()

	// Verify model-admin endpoints (/api/delete, /api/pull) are blocked with 403 at the relay.
	for _, blocked := range [][2]string{
		{http.MethodDelete, "/api/delete"},
		{http.MethodPost, "/api/pull"},
		{http.MethodPost, "/api/push"},
		{http.MethodPost, "/api/create"},
	} {
		req, _ := http.NewRequest(blocked[0], tlsRelay.URL+blocked[1], strings.NewReader(`{"name":"qwen3.5:9b-q4_K_M"}`))
		req.Header.Set("Authorization", "Bearer "+relayToken)
		res, rErr := tlsRelay.Client().Do(req)
		if rErr != nil {
			t.Fatalf("relay %s %s failed: %v", blocked[0], blocked[1], rErr)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for %s %s, got %d", blocked[0], blocked[1], res.StatusCode)
		}
	}
}

func TestMobileDevTailscalePort3443Origin(t *testing.T) {
	const devOrigin = "https://obserp-dev.example.ts.net:3443"
	valid, err := validateTailscaleOrigin(devOrigin)
	if err != nil || valid != devOrigin {
		t.Fatalf("expected valid dev :3443 Tailscale origin, got %q err=%v", valid, err)
	}
	t.Setenv("OBSERP_TAILSCALE_SERVER_ORIGIN", devOrigin)
	loaded := loadInitialMobileServerOrigin(t.TempDir(), "")
	if loaded != devOrigin {
		t.Fatalf("expected loadInitialMobileServerOrigin=%q, got %q", devOrigin, loaded)
	}
}

func TestTailnetRelayOpenAIv1BlocksAdmin(t *testing.T) {
	t.Parallel()
	var mockLoopbackHost string
	mockLlama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != mockLoopbackHost {
			http.Error(w, "non-loopback Host rejected", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-4b-gguf"},{"id":"nomic-embed-gguf"}]}`)
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			for _, line := range []string{
				`data: {"choices":[{"delta":{"reasoning_content":"Inspecting revenue via llama.cpp..."}}]}`,
				`data: {"choices":[{"delta":{"content":"ยอดขายรวมผ่าน llama.cpp GGUF พร้อมใช้งาน"}}]}`,
				`data: [DONE]`,
			} {
				_, _ = io.WriteString(w, line+"\n\n")
				if flusher != nil {
					flusher.Flush()
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockLlama.Close()
	mockLoopbackHost = strings.TrimPrefix(mockLlama.URL, "http://")

	relayData := filepath.Join(t.TempDir(), "pg")
	relayToken, err := addAIRelayDeviceToken(relayData, "test-phone")
	if err != nil {
		t.Fatal(err)
	}
	relayHandler, err := newTailnetAIRelayHandler(mockLlama.URL, aiRelayTokensPath(relayData))
	if err != nil {
		t.Fatalf("newTailnetAIRelayHandler failed: %v", err)
	}
	tlsRelay := httptest.NewUnstartedServer(relayHandler)
	tlsRelay.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	tlsRelay.StartTLS()
	defer tlsRelay.Close()

	for _, blocked := range [][2]string{
		{http.MethodDelete, "/api/delete"},
		{http.MethodPost, "/api/pull"},
	} {
		req, _ := http.NewRequest(blocked[0], tlsRelay.URL+blocked[1], strings.NewReader(`{"name":"x"}`))
		req.Header.Set("Authorization", "Bearer "+relayToken)
		res, rErr := tlsRelay.Client().Do(req)
		if rErr != nil {
			t.Fatalf("relay %s %s failed: %v", blocked[0], blocked[1], rErr)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for %s %s, got %d", blocked[0], blocked[1], res.StatusCode)
		}
	}
}

func TestFixtureBootstrapRouteOnlyInMemoryFixtureMode(t *testing.T) {
	t.Parallel()
	validTok := strings.Repeat("a", 64)

	// 1. Non-fixture mode or short token (< 32 chars) must never register /auth/fixture-bootstrap.
	prodRoutes := map[string]http.Handler{}
	maybeRegisterFixtureBootstrap(daemonConfig{
		MemoryFixture:         false,
		FixturePass:           "test-sovereign-pass-2026!",
		FixtureBootstrapToken: validTok,
	}, nil, prodRoutes)
	if _, ok := prodRoutes["/auth/fixture-bootstrap"]; ok {
		t.Fatal("fixture bootstrap must never register when MemoryFixture is false")
	}

	shortRoutes := map[string]http.Handler{}
	maybeRegisterFixtureBootstrap(daemonConfig{
		MemoryFixture:         true,
		FixturePass:           "test-sovereign-pass-2026!",
		FixtureBootstrapToken: "too-short-token",
	}, nil, shortRoutes)
	if _, ok := shortRoutes["/auth/fixture-bootstrap"]; ok {
		t.Fatal("fixture bootstrap must not register when token length < 32")
	}

	// 2. Fixture mode with >=32-char token: rejects wrong token, rejects non-loopback host, succeeds once, rejects replay.
	_, ts := startBoundTestDaemon(t, daemonConfig{
		MemoryFixture:         true,
		FixtureBootstrapToken: validTok,
		AllowedHosts:          []string{"obserp-dev.example.ts.net"},
	})

	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	badRes, err := noRedirect.Get(ts.URL + "/auth/fixture-bootstrap?token=wrong")
	if err != nil {
		t.Fatalf("wrong token GET: %v", err)
	}
	_ = badRes.Body.Close()
	if badRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong token, got %d", badRes.StatusCode)
	}

	nonLoopReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/fixture-bootstrap?token="+validTok, nil)
	nonLoopReq.Host = "obserp-dev.example.ts.net"
	nonLoopRes, err := noRedirect.Do(nonLoopReq)
	if err != nil {
		t.Fatalf("non-loopback GET: %v", err)
	}
	_ = nonLoopRes.Body.Close()
	if nonLoopRes.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("expected 421 for non-loopback host, got %d", nonLoopRes.StatusCode)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	okReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/fixture-bootstrap?token="+validTok, nil)
	okReq.Header.Set("Sec-Fetch-Site", "none")
	okReq.Header.Set("Sec-Fetch-Mode", "navigate")
	okReq.Header.Set("Sec-Fetch-Dest", "document")
	okRes, err := client.Do(okReq)
	if err != nil {
		t.Fatalf("valid bootstrap GET: %v", err)
	}
	_ = okRes.Body.Close()
	if okRes.StatusCode != http.StatusSeeOther || okRes.Header.Get("Location") != "/" {
		t.Fatalf("expected 303 -> /, got %d loc=%q", okRes.StatusCode, okRes.Header.Get("Location"))
	}

	// Session cookie minted by bootstrap authenticates /api/auth/session.
	sessRes, err := client.Get(ts.URL + "/api/auth/session")
	if err != nil {
		t.Fatalf("GET /api/auth/session: %v", err)
	}
	sessBody := readAllClose(t, sessRes)
	if sessRes.StatusCode != http.StatusOK || !strings.Contains(string(sessBody), `"authenticated":true`) {
		t.Fatalf("expected authenticated session after bootstrap, got %d %s", sessRes.StatusCode, sessBody)
	}

	// Replay is strictly rejected.
	replayRes, err := noRedirect.Get(ts.URL + "/auth/fixture-bootstrap?token=" + validTok)
	if err != nil {
		t.Fatalf("replay GET: %v", err)
	}
	_ = replayRes.Body.Close()
	if replayRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on replay, got %d", replayRes.StatusCode)
	}
}

func TestMobileInstanceSeedFixtureOptIn(t *testing.T) {
	t.Setenv("OBSERP_MOBILE_LOCAL_ONLY", "1")
	t.Setenv("OBSERP_MOBILE_SEED_FIXTURE", "1")
	inst, err := StartMobileInstance(t.TempDir())
	if err != nil {
		t.Fatalf("StartMobileInstance(seed) failed: %v", err)
	}
	defer func() { _ = inst.Stop() }()

	verRes, err := http.Get(inst.BaseURL() + "/api/mobile/version")
	if err != nil {
		t.Fatalf("GET /api/mobile/version: %v", err)
	}
	verBody := readAllClose(t, verRes)
	if !strings.Contains(string(verBody), `"mode":"embedded_fixture"`) {
		t.Fatalf("expected embedded_fixture mode, got %s", verBody)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	bootReq, _ := http.NewRequest(http.MethodGet, inst.EntryURL(), nil)
	bootReq.Header.Set("Sec-Fetch-Site", "none")
	bootReq.Header.Set("Sec-Fetch-Mode", "navigate")
	bootReq.Header.Set("Sec-Fetch-Dest", "document")
	bootRes, err := client.Do(bootReq)
	if err != nil {
		t.Fatalf("GET EntryURL: %v", err)
	}
	_ = bootRes.Body.Close()
	if bootRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after bootstrap, got %d", bootRes.StatusCode)
	}

	clientsRes := doSameOriginReq(t, client, http.MethodGet, inst.BaseURL(), "/api/v2/commercial/clients", nil, nil)
	clientsBody := readAllClose(t, clientsRes)
	var listPayload struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(clientsBody, &listPayload); err != nil || len(listPayload.Items) == 0 {
		t.Fatalf("expected seeded clients when OBSERP_MOBILE_SEED_FIXTURE=1, got %d body=%s", len(listPayload.Items), clientsBody)
	}
}

// TestMobileColdBootSessionProbeFailsClosedFast covers an unauthenticated shared-server mobile
// cold boot (no OBSERP_MOBILE_LOCAL_ONLY): /api/auth/session must pass the main server's 401
// through, and turn a 5xx, silent, or unreachable main server into a prompt 502
// {"authenticated":false} instead of hanging AuthGate.
func TestMobileColdBootSessionProbeFailsClosedFast(t *testing.T) {
	prev := mobileSessionProbeTimeout
	mobileSessionProbeTimeout = 300 * time.Millisecond
	t.Cleanup(func() { mobileSessionProbeTimeout = prev })

	var mode atomic.Value
	mainTLS := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case "hang":
			<-r.Context().Done()
		case "500":
			w.Header().Set("Set-Cookie", "upstream=1")
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"authenticated":false,"error":"authentication_required"}`)
		}
	}))
	mainTLS.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	mainTLS.StartTLS()
	defer mainTLS.Close()

	mainAddr := mainTLS.Listener.Addr().String()
	var unreachable atomic.Bool
	tr := mainTLS.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.InsecureSkipVerify = true
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		if unreachable.Load() {
			return nil, errors.New("tailscale down")
		}
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, mainAddr)
	}
	inst, err := startMobileInstanceWithConfig(t.TempDir(), daemonConfig{
		MainServerOrigin:  "https://obserp-dev.example.ts.net",
		tailnetHTTPClient: &http.Client{Transport: tr},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inst.Stop() }()

	client := &http.Client{Timeout: 5 * time.Second}
	probe := func(label string, wantStatus int) {
		t.Helper()
		start := time.Now()
		res := doSameOriginReq(t, client, http.MethodGet, inst.BaseURL(), "/api/auth/session", nil, nil)
		body := readAllClose(t, res)
		if took := time.Since(start); took > 3*time.Second {
			t.Fatalf("%s: probe took %v, want a short timeout", label, took)
		}
		if res.StatusCode != wantStatus || !strings.Contains(string(body), `"authenticated":false`) || res.Header.Get("Set-Cookie") != "" {
			t.Fatalf("%s: status=%d body=%s Set-Cookie=%q, want %d authenticated:false JSON", label, res.StatusCode, body, res.Header.Get("Set-Cookie"), wantStatus)
		}
	}
	mode.Store("401")
	probe("no session on main server", http.StatusUnauthorized)
	mode.Store("500")
	probe("main server error", http.StatusBadGateway)
	mode.Store("hang")
	probe("silent main server", http.StatusBadGateway)
	unreachable.Store(true)
	probe("unreachable main server", http.StatusBadGateway)
}

func TestMobileRelayModeFastBootSkipsLocalStores(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	inst, err := startMobileInstanceWithConfig(dataDir, daemonConfig{
		MainServerOrigin: "https://obserp-dev.example.ts.net",
	}, false)
	if err != nil {
		t.Fatalf("startMobileInstanceWithConfig(relay): %v", err)
	}
	defer func() { _ = inst.Stop() }()

	if inst.rt.harnessDB != nil {
		t.Fatal("relay mode must skip openHarnessDB")
	}
	if inst.rt.dataFactory != nil {
		t.Fatal("relay mode must skip DataFactory store & RecoverInterruptedJobs")
	}
	if inst.rt.memAuth != nil || inst.rt.memERP != nil {
		t.Fatal("relay mode must skip Argon2id auth & fixture ERP store seeding")
	}
	if _, statErr := os.Stat(filepath.Join(dataDir, "harness", "mobile.sqlite")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("relay mode must not create harness/mobile.sqlite, stat err=%v", statErr)
	}

	verRes, err := http.Get(inst.BaseURL() + "/api/mobile/version")
	if err != nil {
		t.Fatalf("GET /api/mobile/version: %v", err)
	}
	verBody := readAllClose(t, verRes)
	if verRes.StatusCode != http.StatusOK || !strings.Contains(string(verBody), `"mode":"shared_tailscale_server"`) {
		t.Fatalf("unexpected /api/mobile/version: status=%d body=%s", verRes.StatusCode, verBody)
	}

	spaReq, _ := http.NewRequest(http.MethodGet, inst.BaseURL()+"/", nil)
	spaReq.Header.Set("Sec-Fetch-Site", "none")
	spaReq.Header.Set("Sec-Fetch-Mode", "navigate")
	spaReq.Header.Set("Sec-Fetch-Dest", "document")
	spaRes, err := http.DefaultClient.Do(spaReq)
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_ = readAllClose(t, spaRes)
	if spaRes.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%d, want 200", spaRes.StatusCode)
	}
	if csp := spaRes.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "ws://127.0.0.1:") {
		t.Fatalf("relay SPA CSP must still allow loopback /ws connect-src, got %q", csp)
	}

	// Local-only mode must still build its local stores as before.
	localInst, err := startMobileInstanceWithConfig(t.TempDir(), daemonConfig{
		MobileMode: true,
		BlankStore: true,
	}, true)
	if err != nil {
		t.Fatalf("startMobileInstanceWithConfig(localOnly): %v", err)
	}
	defer func() { _ = localInst.Stop() }()
	if localInst.rt.memAuth == nil || localInst.rt.memERP == nil || localInst.rt.dataFactory == nil {
		t.Fatal("local-only mode must still initialize local auth, ERP, and DataFactory stores")
	}
}

func TestMobileRuntimeStablePreferredPortAndFallback(t *testing.T) {
	t.Setenv("OBSERP_MOBILE_LOCAL_ONLY", "")

	// Pick an unused loopback port dynamically so this test never collides with defaultMobileLoopbackPort or CI hosts.
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe listen: %v", err)
	}
	preferredPort := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	wantOrigin := fmt.Sprintf("http://127.0.0.1:%d", preferredPort)
	dataDir := t.TempDir()

	// 1. First instance binds the exact preferred loopback port.
	inst1, err := StartMobileInstanceWithConfig(dataDir, MobileConfig{PreferredLoopbackPort: preferredPort})
	if err != nil {
		t.Fatalf("StartMobileInstanceWithConfig(preferred): %v", err)
	}
	if inst1.BaseURL() != wantOrigin {
		_ = inst1.Stop()
		t.Fatalf("inst1 BaseURL = %q, want %q", inst1.BaseURL(), wantOrigin)
	}

	// 2. Second instance requesting the same occupied port must fall back cleanly to an ephemeral 127.0.0.1 port.
	inst2, err := StartMobileInstanceWithConfig(t.TempDir(), MobileConfig{PreferredLoopbackPort: preferredPort})
	if err != nil {
		_ = inst1.Stop()
		t.Fatalf("StartMobileInstanceWithConfig(fallback): %v", err)
	}
	u2, err := url.Parse(inst2.BaseURL())
	if err != nil {
		_ = inst2.Stop()
		_ = inst1.Stop()
		t.Fatalf("parse fallback BaseURL %q: %v", inst2.BaseURL(), err)
	}
	p2, err := strconv.Atoi(u2.Port())
	if err != nil || u2.Hostname() != "127.0.0.1" || p2 <= 0 || p2 == preferredPort {
		_ = inst2.Stop()
		_ = inst1.Stop()
		t.Fatalf("fallback BaseURL = %q, want ephemeral 127.0.0.1 port != %d", inst2.BaseURL(), preferredPort)
	}
	_ = inst2.Stop()

	// 3. Stopping inst1 and restarting with the same PreferredLoopbackPort preserves the exact origin.
	if err := inst1.Stop(); err != nil {
		t.Fatalf("inst1.Stop: %v", err)
	}
	inst3, err := StartMobileInstanceWithConfig(dataDir, MobileConfig{PreferredLoopbackPort: preferredPort})
	if err != nil {
		t.Fatalf("StartMobileInstanceWithConfig(restart): %v", err)
	}
	defer func() { _ = inst3.Stop() }()
	if inst3.BaseURL() != wantOrigin {
		t.Fatalf("restarted BaseURL = %q, want %q", inst3.BaseURL(), wantOrigin)
	}

	// 4. Zero-value PreferredLoopbackPort continues to bind an ephemeral 127.0.0.1:0 port.
	inst4, err := StartMobileInstanceWithConfig(t.TempDir(), MobileConfig{PreferredLoopbackPort: 0})
	if err != nil {
		t.Fatalf("StartMobileInstanceWithConfig(ephemeral): %v", err)
	}
	defer func() { _ = inst4.Stop() }()
	u4, err := url.Parse(inst4.BaseURL())
	if err != nil {
		t.Fatalf("parse ephemeral BaseURL %q: %v", inst4.BaseURL(), err)
	}
	p4, err := strconv.Atoi(u4.Port())
	if err != nil || u4.Hostname() != "127.0.0.1" || p4 <= 0 || p4 == preferredPort {
		t.Fatalf("ephemeral BaseURL = %q, want 127.0.0.1:<ephemeral> != %d", inst4.BaseURL(), preferredPort)
	}
}

func TestResolveMobileLoopbackPort(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want int
	}{
		{"", defaultMobileLoopbackPort},
		{"   ", defaultMobileLoopbackPort},
		{"0", 0},
		{"48123", 48123},
		{"1", 1},
		{"65535", 65535},
		{"-1", defaultMobileLoopbackPort},
		{"65536", defaultMobileLoopbackPort},
		{"not-a-port", defaultMobileLoopbackPort},
	}
	for _, tc := range cases {
		if got := resolveMobileLoopbackPort(tc.raw); got != tc.want {
			t.Errorf("resolveMobileLoopbackPort(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestMobileRetiredOriginsRefused(t *testing.T) {
	if _, err := validateTailscaleOrigin("https://erp.test.ts.net:3449"); err == nil {
		t.Fatal("AI relay accepted as ERP server")
	}
	for _, port := range []string{"3447", "10000"} {
		origin := "https://erp.test.ts.net:" + port
		if _, err := validateTailscaleAIOrigin(origin); err == nil {
			t.Fatal("AI relay accepted retired port")
		}
		if _, err := validateTailscaleOrigin(origin); err == nil {
			t.Fatal("accepted retired origin")
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, tailscaleServerOriginFilename), []byte(origin), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("OBSERP_TAILSCALE_SERVER_ORIGIN", origin)
		if got := loadInitialMobileServerOrigin(dir, origin); got == origin {
			t.Fatal("restored retired origin")
		}
	}
}
