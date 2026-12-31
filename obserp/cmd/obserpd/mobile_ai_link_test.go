package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// A local-only phone answers KB/voice questions through the organisation's server, signed in
// as the user's own server session; unlinked or unreachable is a 503 state, never a 401.
func TestMobileLocalOnlyRoutesAIToLinkedServer(t *testing.T) {
	t.Parallel()
	const tailnetHost = "org-mac.example-tail.ts.net"
	const tailnetOrigin = "https://" + tailnetHost
	pass := "test-sovereign-pass-2026!"

	const totpPeriod = 30 * time.Second
	authStart := time.Now()
	var authStep atomic.Int64
	authNow := func() time.Time { return authStart.Add(time.Duration(authStep.Load()) * totpPeriod) }

	var askHits, ocrHits, leakedLinkCookies atomic.Int32
	env := testEnv()
	env.AIBaseURL = closedLoopbackOrigin(t) // the server's own status/models stay hermetic
	mainRT, err := buildDaemon(context.Background(), daemonConfig{
		Env:            env,
		ListenAddr:     "127.0.0.1:3100",
		MemoryFixture:  true,
		BlankStore:     true,
		FixturePass:    pass,
		Now:            authNow,
		AllowedHosts:   []string{tailnetHost},
		AllowedOrigins: []string{tailnetOrigin},
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			routes["/api/v2/ai/kb/ask"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				askHits.Add(1)
				if _, err := r.Cookie(aiLinkCookieName); err == nil {
					leakedLinkCookies.Add(1)
				}
				_, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
				if !ok {
					return
				}
				rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"answer": "ตอบจากเซิร์ฟเวอร์องค์กร", "user_id": actor.UserID()})
			})
			// Receipt OCR and the AI Agent chat run on the org server too.
			routes["/api/v2/ai/ocr/scan"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, _, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), ""); !ok {
					return
				}
				var req map[string]any
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["image_base64"] == nil {
					rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_ocr_payload"})
					return
				}
				ocrHits.Add(1)
				rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"text": "ใบเสร็จรับเงิน รวม 1,070.00 บาท", "engine": "org-server-vlm"})
			})
			routes["/api/v2/ai/chat"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, _, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), ""); !ok {
					return
				}
				w.Header().Set("Content-Type", "application/x-ndjson")
				_, _ = io.WriteString(w, `{"type":"token","delta":"สวัสดีจากเซิร์ฟเวอร์องค์กร"}`+"\n"+`{"type":"done"}`+"\n")
			})
		},
	}, "127.0.0.1:3100")
	if err != nil {
		t.Fatalf("build main daemon: %v", err)
	}
	defer mainRT.Close()
	mainTLS := httptest.NewUnstartedServer(mainRT.server)
	mainTLS.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	mainTLS.StartTLS()
	mainAddr := mainTLS.Listener.Addr().String()
	tr := mainTLS.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.InsecureSkipVerify = true
	var dialMu sync.Mutex
	var foreignDials []string
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != tailnetHost+":443" {
			// Phones never call a model endpoint (e.g. the Mac's :3449 relay) directly.
			dialMu.Lock()
			foreignDials = append(foreignDials, addr)
			dialMu.Unlock()
			return nil, errors.New("test: dial outside the linked org server refused")
		}
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, mainAddr)
	}
	t.Cleanup(func() {
		dialMu.Lock()
		defer dialMu.Unlock()
		if len(foreignDials) > 0 {
			t.Errorf("mobile kernel opened connections outside the linked org server: %v", foreignDials)
		}
	})

	inst, err := startMobileInstanceWithConfig(t.TempDir(), daemonConfig{
		Env:               env,
		MainServerOrigin:  tailnetOrigin,
		tailnetHTTPClient: &http.Client{Transport: tr},
	}, true)
	if err != nil {
		t.Fatalf("start local-only mobile instance: %v", err)
	}
	defer func() { _ = inst.Stop() }()
	base := inst.BaseURL()

	// Signed out on the phone: 401, and nothing reaches the server.
	anon := &http.Client{Timeout: 10 * time.Second}
	if res := doSameOriginReq(t, anon, http.MethodPost, base, "/api/v2/ai/kb/ask", map[string]string{"question": "ลาพักร้อนกี่วัน"}, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed-out ask = %d, want 401", res.StatusCode)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	bootReq, _ := http.NewRequest(http.MethodGet, inst.EntryURL(), nil)
	bootReq.Header.Set("Sec-Fetch-Site", "none")
	bootReq.Header.Set("Sec-Fetch-Mode", "navigate")
	bootReq.Header.Set("Sec-Fetch-Dest", "document")
	bootRes, err := client.Do(bootReq)
	if err != nil || bootRes.StatusCode != http.StatusOK {
		t.Fatalf("local bootstrap failed: %v", err)
	}
	_ = bootRes.Body.Close()

	expectState := func(step, p, want string) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, base, p, map[string]string{"question": "ลาพักร้อนกี่วัน"}, nil)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), `"error":"`+want+`"`) {
			t.Fatalf("%s: %s = %d %s, want 503 %s", step, p, res.StatusCode, body, want)
		}
	}
	linkStatus := func() map[string]any {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, base, "/api/mobile/ai-link", nil, nil)
		var out map[string]any
		if err := json.Unmarshal(readAllClose(t, res), &out); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/mobile/ai-link = %d %v", res.StatusCode, out)
		}
		return out
	}

	// Not linked yet: every AI route reports the unlinked state.
	expectState("unlinked", "/api/v2/ai/kb/ask", "ai_server_unlinked")
	expectState("unlinked", "/api/v2/ai/voice/transcribe", "ai_server_unlinked")
	expectState("unlinked", "/api/v2/ai/ocr/scan", "ai_server_unlinked")
	expectState("unlinked", "/api/v2/ai/chat", "ai_server_unlinked")
	if st := linkStatus(); st["linked"] != false || st["server_origin"] != tailnetOrigin {
		t.Fatalf("unlinked status = %v", st)
	}

	// The org server is a blank install, so its owner enrols TOTP before any sign-in; the link then sends a code.
	// Generate against the server's test clock and advance a step for each new sign-in.
	totpCode := func(seed string) string {
		t.Helper()
		code, err := nativeauth.GenerateTOTP(seed, authNow(), nativeauth.TOTPOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	srv := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	enrolRes := doSameOriginReq(t, srv, http.MethodPost, tailnetOrigin, "/api/auth/login", map[string]string{"email": fixtureEmail, "password": pass}, nil)
	var setup map[string]any
	_ = json.Unmarshal(readAllClose(t, enrolRes), &setup)
	seed, _ := setup["setup_key"].(string)
	if enrolRes.StatusCode != http.StatusForbidden || seed == "" {
		t.Fatalf("server owner enrolment start = %d %v", enrolRes.StatusCode, setup["error"])
	}
	enrolled := doSameOriginReq(t, srv, http.MethodPost, tailnetOrigin, ownerEnrollmentPath, map[string]string{"code": totpCode(seed)}, findSessionCookie(enrolRes, enrollmentCookie))
	if body := readAllClose(t, enrolled); enrolled.StatusCode != http.StatusOK {
		t.Fatalf("server owner enrolment = %d %s", enrolled.StatusCode, body)
	}
	if res := doSameOriginReq(t, client, http.MethodPost, base, "/api/mobile/ai-link", map[string]string{"email": fixtureEmail, "password": pass}, nil); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(readAllClose(t, res)), "ai_link_totp_required") {
		t.Fatalf("link without a code = %d, want 400 ai_link_totp_required", res.StatusCode)
	}

	// A wrong server password is a 400, not a 401 (that would sign the phone out).
	if res := doSameOriginReq(t, client, http.MethodPost, base, "/api/mobile/ai-link", map[string]string{"email": fixtureEmail, "password": "wrong-password-123456"}, nil); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong server password = %d, want 400", res.StatusCode)
	}
	authStep.Add(1)
	linkRes := doSameOriginReq(t, client, http.MethodPost, base, "/api/mobile/ai-link", map[string]string{"email": fixtureEmail, "password": pass, "code": totpCode(seed)}, nil)
	if body := readAllClose(t, linkRes); linkRes.StatusCode != http.StatusOK || !strings.Contains(string(body), `"linked":true`) {
		t.Fatalf("link = %d %s", linkRes.StatusCode, body)
	}
	if st := linkStatus(); st["linked"] != true || st["email"] != fixtureEmail {
		t.Fatalf("linked status = %v", st)
	}

	askRes := doSameOriginReq(t, client, http.MethodPost, base, "/api/v2/ai/kb/ask", map[string]string{"question": "ลาพักร้อนกี่วัน"}, nil)
	if body := readAllClose(t, askRes); askRes.StatusCode != http.StatusOK || !strings.Contains(string(body), "ตอบจากเซิร์ฟเวอร์องค์กร") {
		t.Fatalf("linked ask = %d %s", askRes.StatusCode, body)
	}
	// Receipt OCR from the linked phone is read by the org server and its result comes back.
	ocrRes := doSameOriginReq(t, client, http.MethodPost, base, "/api/v2/ai/ocr/scan", map[string]string{
		"image_base64": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
		"mime_type":    "image/png",
	}, nil)
	if body := readAllClose(t, ocrRes); ocrRes.StatusCode != http.StatusOK || !strings.Contains(string(body), "org-server-vlm") || !strings.Contains(string(body), "1,070.00") {
		t.Fatalf("linked OCR = %d %s", ocrRes.StatusCode, body)
	}
	if ocrHits.Load() != 1 {
		t.Fatalf("OCR reached the org server %d times, want 1", ocrHits.Load())
	}
	chatRes := doSameOriginReq(t, client, http.MethodPost, base, "/api/v2/ai/chat", map[string]any{"scope": "erp", "message": "สวัสดี"}, nil)
	if body := readAllClose(t, chatRes); chatRes.StatusCode != http.StatusOK || !strings.Contains(string(body), "สวัสดีจากเซิร์ฟเวอร์องค์กร") {
		t.Fatalf("linked AI chat = %d %s", chatRes.StatusCode, body)
	}
	// What the /ask page and the shell load around a question: none of it may reach a model endpoint.
	for _, p := range []string{"/api/v2/ai/status", "/api/v2/ai/models"} {
		res := doSameOriginReq(t, client, http.MethodGet, base, p, nil, nil)
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s", p, res.StatusCode, body)
		}
	}
	if leakedLinkCookies.Load() != 0 {
		t.Fatalf("the phone's link cookie reached the server")
	}

	// Other data stays on the phone: the seeded local store has clients, the blank server has none.
	clientsRes := doSameOriginReq(t, client, http.MethodGet, base, "/api/v2/commercial/clients", nil, nil)
	var clients struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(readAllClose(t, clientsRes), &clients); err != nil || len(clients.Items) == 0 {
		t.Fatalf("expected local seeded clients, got %d (%v)", len(clients.Items), err)
	}

	// Paths outside the AI allowlist or not in canonical form never go to the server.
	hits := askHits.Load()
	if res := doSameOriginReq(t, client, http.MethodPost, base, "/api/v2/ai/kb/x/../ask", map[string]string{"question": "x"}, nil); res.StatusCode != http.StatusBadRequest && res.StatusCode != http.StatusNotFound {
		t.Fatalf("non-canonical AI path = %d", res.StatusCode)
	}
	if askHits.Load() != hits {
		t.Fatalf("non-canonical path reached the server")
	}

	// The server session is bound to its origin: pointing the phone elsewhere does not send it.
	if res := doSameOriginReq(t, client, http.MethodPost, base, "/api/mobile/server", map[string]string{"origin": "https://other-node.example-tail.ts.net"}, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("change origin = %d", res.StatusCode)
	}
	expectState("other origin", "/api/v2/ai/kb/ask", "ai_server_unlinked")
	if askHits.Load() != hits {
		t.Fatalf("server cookie was sent after the origin changed")
	}
	if res := doSameOriginReq(t, client, http.MethodPost, base, "/api/mobile/server", map[string]string{"origin": tailnetOrigin}, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("restore origin = %d", res.StatusCode)
	}

	// A server session that ended upstream turns into the unlinked state and clears the link.
	baseURL, _ := url.Parse(base)
	var stale *http.Cookie
	for _, c := range jar.Cookies(&url.URL{Scheme: "http", Host: baseURL.Host, Path: "/api/"}) {
		if c.Name == aiLinkCookieName {
			stale = c
		}
	}
	if stale == nil {
		t.Fatal("link cookie missing from the jar")
	}
	if res := doSameOriginReq(t, client, http.MethodDelete, base, "/api/mobile/ai-link", nil, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("unlink = %d", res.StatusCode)
	}
	expectState("after unlink", "/api/v2/ai/kb/ask", "ai_server_unlinked")
	staleRes := doSameOriginReq(t, client, http.MethodPost, base, "/api/v2/ai/kb/ask", map[string]string{"question": "x"}, &http.Cookie{Name: aiLinkCookieName, Value: stale.Value})
	staleBody := readAllClose(t, staleRes)
	if staleRes.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(staleBody), "server_session_expired") {
		t.Fatalf("revoked server session = %d %s, want 503 server_session_expired", staleRes.StatusCode, staleBody)
	}

	// Server down: unreachable state, and the phone session stays signed in.
	authStep.Add(1)
	relink := doSameOriginReq(t, client, http.MethodPost, base, "/api/mobile/ai-link", map[string]string{"email": fixtureEmail, "password": pass, "code": totpCode(seed)}, nil)
	if relink.StatusCode != http.StatusOK {
		t.Fatalf("relink = %d", relink.StatusCode)
	}
	mainTLS.Close()
	expectState("server down", "/api/v2/ai/kb/ask", "ai_server_unreachable")
	if res := doSameOriginReq(t, client, http.MethodGet, base, "/api/auth/session", nil, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("phone session after server outage = %d, want 200", res.StatusCode)
	}
}
