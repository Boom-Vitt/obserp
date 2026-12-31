package kernel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testMasterKey(seed byte) []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = seed + byte(i)
	}
	return key
}

func TestPQTLSHandshakeAndTLS12Refusal(t *testing.T) {
	cert, pool, err := SelfSignedLoopbackCert([]string{"127.0.0.1", "localhost"}, time.Hour)
	if err != nil {
		t.Fatalf("SelfSignedLoopbackCert failed: %v", err)
	}
	serverTLS, err := PQServerTLSConfig([]tls.Certificate{cert})
	if err != nil {
		t.Fatalf("PQServerTLSConfig failed: %v", err)
	}
	if _, err := PQServerTLSConfig(nil); err == nil {
		t.Fatal("expected error when no certificates provided")
	}

	srv, err := NewServer(Config{HTTPS: true})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	ts := httptest.NewUnstartedServer(srv)
	ts.TLS = serverTLS
	ts.StartTLS()
	defer ts.Close()

	// Positive test: TLS 1.3 client with PQ curve preference negotiates hybrid ML-KEM.
	clientTLS := PQClientTLSConfig(pool, "127.0.0.1")
	conn, err := tls.Dial("tcp", strings.TrimPrefix(ts.URL, "https://"), clientTLS)
	if err != nil {
		t.Fatalf("PQ TLS 1.3 dial failed: %v", err)
	}
	state := conn.ConnectionState()
	_ = conn.Close()
	if state.Version != tls.VersionTLS13 {
		t.Fatalf("expected TLS 1.3, got %x", state.Version)
	}
	if !IsPostQuantumCurve(state.CurveID) {
		t.Fatalf("expected hybrid ML-KEM curve (X25519MLKEM768), got %v", state.CurveID)
	}

	// Negative test: legacy TLS 1.2 client must be refused.
	legacyTLS := &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS12,
		RootCAs:    pool,
		ServerName: "127.0.0.1",
	}
	if badConn, dialErr := tls.Dial("tcp", strings.TrimPrefix(ts.URL, "https://"), legacyTLS); dialErr == nil {
		_ = badConn.Close()
		t.Fatal("TLS 1.2 client unexpectedly completed handshake")
	}
}

func TestCookieVaultSealOpenRotationAndSmuggling(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	vault, err := NewCookieVault(testMasterKey(1), CookieVaultOptions{
		Secure: true,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieVault failed: %v", err)
	}
	if vault.Name() != HostCookieName {
		t.Fatalf("expected %s for Secure vault, got %s", HostCookieName, vault.Name())
	}

	// Reject __Host- prefix when Secure=false.
	if _, err := NewCookieVault(testMasterKey(1), CookieVaultOptions{
		Secure:     false,
		CookieName: HostCookieName,
	}); err == nil {
		t.Fatal("expected error using __Host- without Secure")
	}

	tok := SessionTokens{
		AccessToken:  "eyJ.access.token",
		RefreshToken: "refresh-secret-value",
		UserID:       "11111111-1111-4111-8111-111111111111",
		OrgID:        "22222222-2222-4222-8222-222222222222",
		SessionID:    "33333333-3333-4333-8333-333333333333",
		AAL:          "aal2",
		IssuedAt:     now,
		ExpiresAt:    now.Add(15 * time.Minute),
	}

	rec := httptest.NewRecorder()
	if err := vault.WriteCookie(rec, tok, "127.0.0.1:3100"); err != nil {
		t.Fatalf("WriteCookie failed: %v", err)
	}
	res := rec.Result()
	cookies := res.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 Set-Cookie header, got %d", len(cookies))
	}
	c := cookies[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("unsafe Set-Cookie flags: %+v", c)
	}
	if strings.Contains(c.Value, tok.AccessToken) || strings.Contains(c.Value, tok.RefreshToken) {
		t.Fatal("sealed cookie leaked plaintext tokens")
	}

	// Open with matching binding works.
	opened, err := vault.Open(c.Value, "127.0.0.1:3100", now.Add(time.Minute))
	if err != nil || opened.AccessToken != tok.AccessToken || opened.RefreshToken != tok.RefreshToken {
		t.Fatalf("Open failed: %v %+v", err, opened)
	}

	// Wrong host AAD binding fails.
	if _, err := vault.Open(c.Value, "127.0.0.1:9999", now); !errors.Is(err, ErrInvalidSessionCookie) {
		t.Fatalf("expected ErrInvalidSessionCookie on host mismatch, got %v", err)
	}

	// Tampered ciphertext fails.
	tampered := c.Value[:len(c.Value)-2] + "AA"
	if _, err := vault.Open(tampered, "127.0.0.1:3100", now); !errors.Is(err, ErrInvalidSessionCookie) {
		t.Fatalf("expected ErrInvalidSessionCookie on tampered cookie, got %v", err)
	}

	// Expired session fails.
	if _, err := vault.Open(c.Value, "127.0.0.1:3100", now.Add(16*time.Minute)); !errors.Is(err, ErrExpiredSessionCookie) {
		t.Fatalf("expected ErrExpiredSessionCookie past TTL, got %v", err)
	}

	// Key rotation allows reading cookies sealed under PreviousMasterKeys.
	rotated, err := NewCookieVault(testMasterKey(99), CookieVaultOptions{
		Secure:             true,
		PreviousMasterKeys: [][]byte{testMasterKey(1)},
		Now:                func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieVault rotation failed: %v", err)
	}
	if _, err := rotated.Open(c.Value, "127.0.0.1:3100", now); err != nil {
		t.Fatalf("rotated vault failed to decrypt previous-key cookie: %v", err)
	}

	// Anti-smuggling: duplicate cookie in same Cookie header or split Cookie headers fails.
	reqSameHeader := httptest.NewRequest(http.MethodGet, "https://127.0.0.1:3100/", nil)
	reqSameHeader.Header.Add("Cookie", c.Name+"=attacker; "+c.Name+"="+c.Value)
	if _, err := vault.ReadFromRequest(reqSameHeader, "127.0.0.1:3100", now); !errors.Is(err, ErrDuplicateSessionCookie) {
		t.Fatalf("expected ErrDuplicateSessionCookie for duplicate in header, got %v", err)
	}

	reqSplitHeaders := httptest.NewRequest(http.MethodGet, "https://127.0.0.1:3100/", nil)
	reqSplitHeaders.Header.Add("Cookie", c.Name+"="+c.Value)
	reqSplitHeaders.Header.Add("Cookie", strings.ToUpper(c.Name)+"=attacker")
	if _, err := vault.ReadFromRequest(reqSplitHeaders, "127.0.0.1:3100", now); !errors.Is(err, ErrDuplicateSessionCookie) {
		t.Fatalf("expected ErrDuplicateSessionCookie for split headers, got %v", err)
	}
}

func TestKernelSecurityGuardsAndStranglerProxy(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	vault, err := NewCookieVault(master, CookieVaultOptions{
		Secure: false,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieVault failed: %v", err)
	}

	var gotAuth, gotCookie, gotXFF string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCookie = r.Header.Get("Cookie")
		gotXFF = r.Header.Get("X-Forwarded-For")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "upstream-ok")
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)

	bus := NewWSBus(WSBusOptions{})
	defer bus.Close()

	srv, err := NewServer(Config{
		AllowedHosts: []string{"127.0.0.1", "localhost"},
		Vault:        vault,
		WSBus:        bus,
		Upstream:     upstreamURL,
		HTTPS:        false,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}

	// 1. Verify strict CSP & unique per-request nonces (zero unsafe-eval / script unsafe-inline).
	reqHealth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/healthz", nil)
	rec1 := httptest.NewRecorder()
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec1, reqHealth)
	srv.ServeHTTP(rec2, reqHealth.Clone(reqHealth.Context()))
	csp1 := rec1.Header().Get("Content-Security-Policy")
	csp2 := rec2.Header().Get("Content-Security-Policy")
	if rec1.Code != http.StatusOK || csp1 == "" || csp1 == csp2 {
		t.Fatalf("expected unique CSP nonces on /healthz, code=%d csp1=%q csp2=%q", rec1.Code, csp1, csp2)
	}
	if strings.Contains(csp1, "unsafe-eval") || strings.Contains(csp1, "unsafe-inline") || !strings.Contains(csp1, "frame-ancestors 'none'") {
		t.Fatalf("CSP violated security baseline: %q", csp1)
	}
	if rec1.Header().Get("X-Frame-Options") != "DENY" || rec1.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing defensive security headers")
	}

	// 2. DNS Rebinding Host attack must fail with 421 Misdirected Request.
	for _, badHost := range []string{"evil.attacker.com", "127.0.0.1.evil.com", "localhost.attacker.test", "127.0.0.1@evil.com", ""} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/healthz", nil)
		req.Host = badHost
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusMisdirectedRequest {
			t.Fatalf("DNS rebinding Host %q returned %d, want 421", badHost, rec.Code)
		}
	}

	// 3. Mint sealed session cookie and test CSRF + Smuggling + Upstream Token Injection.
	sealed, err := vault.Seal(SessionTokens{
		AccessToken:  "jwt-access-123",
		RefreshToken: "refresh-never-forwarded",
		UserID:       "11111111-1111-4111-8111-111111111111",
		OrgID:        "22222222-2222-4222-8222-222222222222",
		AAL:          "aal2",
		IssuedAt:     now,
		ExpiresAt:    now.Add(time.Hour),
	}, "127.0.0.1:3100")
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}

	// Cross-site POST / Sec-Fetch-Site forgery -> 403.
	for _, tc := range []struct {
		name   string
		origin string
		sfs    string
	}{
		{name: "cross-site", sfs: "cross-site", origin: "https://evil.test"},
		{name: "same-site", sfs: "same-site", origin: "http://127.0.0.1:3100"},
		{name: "null-origin", sfs: "same-origin", origin: "null"},
		{name: "wrong-port-origin", origin: "http://127.0.0.1:9999"},
		{name: "cookie-without-csrf-headers"},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3100/api/journal", bytes.NewBufferString("{}"))
		req.Header.Set("Cookie", vault.Name()+"="+sealed)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.sfs != "" {
			req.Header.Set("Sec-Fetch-Site", tc.sfs)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("CSRF case %s returned %d, want 403", tc.name, rec.Code)
		}
	}

	// Duplicate cookie smuggling via Server -> 400 Bad Request.
	smuggleReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/api/me", nil)
	smuggleReq.Header.Add("Cookie", vault.Name()+"=forged; "+vault.Name()+"="+sealed)
	smuggleRec := httptest.NewRecorder()
	srv.ServeHTTP(smuggleRec, smuggleReq)
	if smuggleRec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate cookie smuggling returned %d, want 400", smuggleRec.Code)
	}

	// Valid same-origin POST injects Bearer AccessToken, strips vault cookie + X-Forwarded-For.
	validReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3100/api/journal", bytes.NewBufferString("{}"))
	validReq.Header.Set("Origin", "http://127.0.0.1:3100")
	validReq.Header.Set("Sec-Fetch-Site", "same-origin")
	validReq.Header.Set("Cookie", "ui_theme=cream; "+vault.Name()+"="+sealed)
	validReq.Header.Set("Authorization", "Bearer attacker-spoofed")
	validReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	validRec := httptest.NewRecorder()
	srv.ServeHTTP(validRec, validReq)
	if validRec.Code != http.StatusOK {
		t.Fatalf("valid POST failed: %d", validRec.Code)
	}
	if gotAuth != "Bearer jwt-access-123" {
		t.Fatalf("upstream received wrong Authorization: %q", gotAuth)
	}
	if strings.Contains(gotCookie, vault.Name()) || !strings.Contains(gotCookie, "ui_theme=cream") {
		t.Fatalf("vault cookie leaked or ui cookie dropped upstream: %q", gotCookie)
	}
	if strings.Contains(gotAuth, "refresh-never-forwarded") || gotXFF != "" {
		t.Fatalf("refresh token or spoofed XFF leaked upstream: auth=%q xff=%q", gotAuth, gotXFF)
	}
}

type mockHijackWriter struct {
	*httptest.ResponseRecorder
	hijacked bool
}

func (m *mockHijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	m.hijacked = true
	return nil, nil, nil
}

func TestServerAPIGzipJSONAndStreamingSafety(t *testing.T) {
	largeJSON := `{"items":[` + strings.Repeat(`{"id":"inv-001","customer":"Siam Ledger Co.","amount":"12500.00"},`, 40) + `{"id":"last"}]}`
	smallJSON := `{"ok":true,"count":1}`

	releaseSSE := make(chan struct{})
	releaseNDJSON := make(chan struct{})

	srv, err := NewServer(Config{
		AllowedHosts: []string{"127.0.0.1"},
		NativeRoutes: map[string]http.Handler{
			"/api/v2/large": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(w, largeJSON)
			}),
			"/api/v2/small": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(w, smallJSON)
			}),
			"/api/v2/sse": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				flusher, ok := w.(http.Flusher)
				if !ok {
					t.Errorf("SSE handler lost http.Flusher")
					return
				}
				_, _ = io.WriteString(w, "data: ev1\n\n")
				flusher.Flush()
				select {
				case <-releaseSSE:
				case <-r.Context().Done():
					return
				}
				_, _ = io.WriteString(w, "data: ev2\n\n")
				flusher.Flush()
			}),
			"/api/v2/ndjson": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				flusher, ok := w.(http.Flusher)
				if !ok {
					t.Errorf("NDJSON handler lost http.Flusher")
					return
				}
				_, _ = io.WriteString(w, `{"delta":"`+strings.Repeat("a", 1200)+`"}`+"\n")
				flusher.Flush()
				select {
				case <-releaseNDJSON:
				case <-r.Context().Done():
					return
				}
				_, _ = io.WriteString(w, `{"delta":"done"}`+"\n")
				flusher.Flush()
			}),
			"/api/v2/hijack": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hj, ok := w.(http.Hijacker)
				if !ok {
					http.Error(w, "missing hijacker", http.StatusInternalServerError)
					return
				}
				_, _, _ = hj.Hijack()
			}),
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// 1. >1 KB JSON with Accept-Encoding: gzip is compressed cleanly.
	reqLarge := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/api/v2/large", nil)
	reqLarge.Header.Set("Accept-Encoding", "gzip")
	recLarge := httptest.NewRecorder()
	srv.ServeHTTP(recLarge, reqLarge)
	if recLarge.Code != http.StatusOK {
		t.Fatalf("/api/v2/large status=%d", recLarge.Code)
	}
	if recLarge.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("/api/v2/large Content-Encoding=%q, want gzip", recLarge.Header().Get("Content-Encoding"))
	}
	if vary := recLarge.Header().Get("Vary"); !strings.Contains(vary, "Accept-Encoding") {
		t.Fatalf("/api/v2/large Vary=%q, want Accept-Encoding", vary)
	}
	if recLarge.Body.Len() >= len(largeJSON) {
		t.Fatalf("/api/v2/large compressed len=%d >= raw len=%d", recLarge.Body.Len(), len(largeJSON))
	}
	zr, err := gzip.NewReader(bytes.NewReader(recLarge.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || string(plain) != largeJSON {
		t.Fatalf("gunzipped JSON mismatch: err=%v len=%d want=%d", err, len(plain), len(largeJSON))
	}

	// 2. Without Accept-Encoding (or gzip;q=0) stays uncompressed.
	for _, ae := range []string{"", "gzip;q=0"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/api/v2/large", nil)
		if ae != "" {
			req.Header.Set("Accept-Encoding", ae)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != largeJSON {
			t.Fatalf("/api/v2/large ae=%q: code=%d ce=%q", ae, rec.Code, rec.Header().Get("Content-Encoding"))
		}
	}

	// 3. <=1 KB JSON is NOT compressed even with Accept-Encoding: gzip.
	reqSmall := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/api/v2/small", nil)
	reqSmall.Header.Set("Accept-Encoding", "gzip")
	recSmall := httptest.NewRecorder()
	srv.ServeHTTP(recSmall, reqSmall)
	if recSmall.Code != http.StatusOK || recSmall.Header().Get("Content-Encoding") != "" || recSmall.Body.String() != smallJSON {
		t.Fatalf("/api/v2/small must not gzip: code=%d ce=%q body=%q", recSmall.Code, recSmall.Header().Get("Content-Encoding"), recSmall.Body.String())
	}

	// 4. http.Hijacker is preserved through the middleware.
	hjRec := &mockHijackWriter{ResponseRecorder: httptest.NewRecorder()}
	reqHj := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100/api/v2/hijack", nil)
	reqHj.Header.Set("Accept-Encoding", "gzip")
	srv.ServeHTTP(hjRec, reqHj)
	if !hjRec.hijacked {
		t.Fatal("expected http.Hijacker delegation to succeed")
	}

	// 5. SSE & NDJSON streams are never buffered or gzipped over a live server.
	ts := httptest.NewServer(srv)
	defer ts.Close()
	rawClient := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{DisableCompression: true},
	}

	sseReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v2/sse", nil)
	sseReq.Header.Set("Accept-Encoding", "gzip")
	sseRes, err := rawClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/v2/sse: %v", err)
	}
	defer sseRes.Body.Close()
	if ce := sseRes.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("SSE must not be gzipped, got Content-Encoding=%q", ce)
	}
	sseRdr := bufio.NewReader(sseRes.Body)
	ev1, err := sseRdr.ReadString('\n')
	if err != nil || strings.TrimSpace(ev1) != "data: ev1" {
		t.Fatalf("SSE event 1 did not flush immediately: %q err=%v", ev1, err)
	}
	close(releaseSSE)
	restSSE, _ := io.ReadAll(sseRdr)
	if !strings.Contains(string(restSSE), "data: ev2") {
		t.Fatalf("SSE event 2 missing: %q", restSSE)
	}

	ndReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v2/ndjson", nil)
	ndReq.Header.Set("Accept-Encoding", "gzip")
	ndRes, err := rawClient.Do(ndReq)
	if err != nil {
		t.Fatalf("GET /api/v2/ndjson: %v", err)
	}
	defer ndRes.Body.Close()
	if ce := ndRes.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("NDJSON stream must not be gzipped, got Content-Encoding=%q", ce)
	}
	ndRdr := bufio.NewReader(ndRes.Body)
	nd1, err := ndRdr.ReadString('\n')
	if err != nil || !strings.Contains(nd1, `"delta":"aaaa`) {
		t.Fatalf("NDJSON chunk 1 did not flush immediately: %q err=%v", nd1, err)
	}
	close(releaseNDJSON)
	restND, _ := io.ReadAll(ndRdr)
	if !strings.Contains(string(restND), `"delta":"done"`) {
		t.Fatalf("NDJSON chunk 2 missing: %q", restND)
	}
}
