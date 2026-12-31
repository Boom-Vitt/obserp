package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestInboxCredentialsSealOpenAndMetaOAuthSyncSendFlow(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Verify AES-256-GCM envelope & AAD binding.
	key := testDaemonKey(99)
	sealed, err := sealInboxPayload(key, []byte(`{"appSecret":"topsecret"}`), "org1:conn1")
	if err != nil {
		t.Fatalf("sealInboxPayload: %v", err)
	}
	if len(sealed) < 30 {
		t.Fatalf("expected >= 30 chars ciphertext for SQL check, got %d", len(sealed))
	}
	if _, err := openInboxPayload(key, sealed, "org2:conn1"); err == nil {
		t.Fatal("expected AAD mismatch to fail")
	}
	opened, err := openInboxPayload(key, sealed, "org1:conn1")
	if err != nil || !strings.Contains(string(opened), "topsecret") {
		t.Fatalf("openInboxPayload failed: %v %s", err, opened)
	}

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(88),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// Sign up owner workspace.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email":    "crm@siamroast.test",
		"password": "Siam-Roast-Password-2026!",
		"org_name": "Siam Roasters",
	}, nil)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusCreated || len(res.Cookies()) == 0 {
		t.Fatalf("signup failed: %d", res.StatusCode)
	}
	cookie := res.Cookies()[0]

	testMetaInboxFlow(t, rt, ts, client, cookie, false)
	var who struct {
		OrgID  string `json:"org_id"`
		UserID string `json:"user_id"`
	}
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, cookie)
	if err := json.Unmarshal(readAllClose(t, res), &who); err != nil || who.UserID == "" {
		t.Fatal("missing fixture session")
	}
	mem := fixtureMembership{OrgID: who.OrgID, UserID: who.UserID, Role: erpwire.Member, Permissions: []string{"crm_inbox:access"}}
	rt.memAuth.SetMembership(mem)
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookie)
	var agentView struct {
		CanManage bool           `json:"can_manage"`
		Meta      map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(readAllClose(t, res), &agentView); err != nil || res.StatusCode != http.StatusOK || agentView.CanManage ||
		len(agentView.Meta) != 3 || agentView.Meta["configured"] != true || agentView.Meta["enabled"] != true || agentView.Meta["status"] != "connected" {
		t.Fatalf("non-manager overview must include only configured, enabled, and status; got %d %+v", res.StatusCode, agentView)
	}
	if _, hasKey := agentView.Meta["webhook_key"]; hasKey {
		t.Fatal("non-manager overview must omit webhook_key field")
	}
	if _, hasTok := agentView.Meta["verify_token"]; hasTok {
		t.Fatal("non-manager overview must omit verify_token field")
	}
	mem.Permissions = nil
	rt.memAuth.SetMembership(mem)
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("missing module grant: got %d", res.StatusCode)
	}

}

func testMetaInboxFlow(t *testing.T, rt *daemonRuntime, ts *httptest.Server, client *http.Client, cookie *http.Cookie, popup bool) {
	t.Helper()
	rt.env.TailscaleCLI = "none"
	now := time.Now().UTC().Truncate(time.Second)
	recentISO := now.Add(-15 * time.Minute).Format(time.RFC3339)
	tooOldISO := now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)
	sentMessages := 0

	// Mock Meta Graph API server.
	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v24.0/oauth/access_token":
			if r.URL.Query().Get("grant_type") == "fb_exchange_token" {
				_, _ = w.Write([]byte(`{"access_token":"long_user_tok_987"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"short_user_tok_123"}`))
		case r.URL.Path == "/v24.0/me/accounts":
			_, _ = w.Write([]byte(`{"data":[
				{"id":"100111","name":"Siam First Shop","access_token":"page_tok_1"},
				{"id":"200222","name":"Siam Roasters Official","access_token":"page_tok_2","instagram_business_account":{"id":"900333","username":"siamroasters"}}
			]}`))
		case r.URL.Path == "/v24.0/200222":
			_, _ = w.Write([]byte(`{"id":"200222","name":"Siam Roasters Official","instagram_business_account":{"id":"900333","username":"siamroasters"}}`))
		case r.URL.Path == "/v24.0/200222/subscribed_apps":
			_, _ = w.Write([]byte(`{"success":true}`))
		case r.URL.Path == "/v24.0/200222/conversations":
			plat := r.URL.Query().Get("platform")
			if plat == "instagram" {
				_, _ = w.Write([]byte(`{"data":[{"id":"ig_conv_1","participants":{"data":[{"id":"ig_buyer_7","name":"Ploy IG","username":"ploy_ig"}]},"messages":{"data":[
					{"id":"m_ig_1","message":"สนใจเมล็ดคั่วอ่อนครับ","created_time":"` + recentISO + `","from":{"id":"ig_buyer_7","name":"Ploy IG"}}
				]}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"fb_conv_1","participants":{"data":[{"id":"psid_55","name":"SomchaiFB"},{"id":"200222","name":"Siam Roasters Official"}]},"messages":{"data":[
				{"id":"m_fb_old","message":"ข้อความเก่า 10 วัน","created_time":"` + tooOldISO + `","from":{"id":"psid_55","name":"SomchaiFB"}},
				{"id":"m_fb_1","message":"สวัสดีครับ เปิดกี่โมง","created_time":"` + recentISO + `","from":{"id":"psid_55","name":"SomchaiFB"}},
				{"id":"m_fb_echo","message":"เปิด 8 โมงค่ะ","created_time":"` + recentISO + `","from":{"id":"200222","name":"Siam Roasters Official"}}
			]}}]}`))
		case r.URL.Path == "/v24.0/200222/messages" && r.Method == http.MethodPost:
			sentMessages++
			_, _ = w.Write([]byte(`{"recipient_id":"psid_55","message_id":"mid_out_reply_1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	rt.metaGraphBaseURL = graphSrv.URL
	rt.metaOAuthBaseURL = "https://www.facebook.com"
	rt.metaHTTPClient = graphSrv.Client()
	// 1. Save Meta App credentials + verify overview never leaks secrets.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id":       "1109462245209840",
		"app_secret":   "super_secret_meta_app_key",
		"config_id":    "2550135045508257",
		"verify_token": "verify_local_123",
	}, cookie)
	cfgBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || strings.Contains(string(cfgBody), "super_secret_meta_app_key") {
		t.Fatalf("config = (%d, %s)", res.StatusCode, cfgBody)
	}

	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/authorize", map[string]any{"origin": "https://other.example.test"}, cookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("nonmatching callback origin: %d", res.StatusCode)
	}

	expectedURI := ts.URL + "/crm"
	if popup {
		expectedURI = rt.env.PublicOrigin + metaPopupCallback
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/authorize", map[string]any{
		"origin": ts.URL, "popup": popup,
	}, cookie)
	var authOut struct {
		AuthorizeURL string `json:"authorize_url"`
		RedirectURI  string `json:"redirect_uri"`
		PollToken    string `json:"poll_token"`
	}
	if err := json.Unmarshal(readAllClose(t, res), &authOut); err != nil || res.StatusCode != http.StatusOK || authOut.RedirectURI != expectedURI {
		t.Fatalf("incorrect authorization redirect: %v, %s", err, authOut.RedirectURI)
	}
	authURL, err := url.Parse(authOut.AuthorizeURL)
	if err != nil || authURL.Query().Get("config_id") != "2550135045508257" || authURL.Query().Get("redirect_uri") != expectedURI {
		t.Fatal("incorrect provider authorization URL")
	}
	stateParam := authURL.Query().Get("state")
	var compBody []byte
	if popup {
		if authOut.PollToken == "" || popupState(authOut.PollToken) != stateParam {
			t.Fatal("missing private poll token")
		}
		pollPath := "/api/v2/commercial/inbox/meta/poll?poll_token="
		poll := func(token string, c *http.Cookie) (int, string) {
			resp := doSameOriginReq(t, client, http.MethodGet, ts.URL, pollPath+url.QueryEscape(token), nil, c)
			return resp.StatusCode, string(readAllClose(t, resp))
		}
		if status, body := poll(authOut.PollToken, cookie); status != 200 || !strings.Contains(body, `"pending"`) {
			t.Fatal("popup should be pending")
		}
		if status, _ := poll(stateParam, cookie); status != 404 {
			t.Fatalf("provider state used for polling: %d", status)
		}
		if status, _ := poll(authOut.PollToken, nil); status != 401 {
			t.Fatalf("anonymous poll: %d", status)
		}
		callback := func() *http.Response {
			req, err := http.NewRequest(http.MethodGet, ts.URL+metaPopupCallback+"?state="+url.QueryEscape(stateParam)+"&code=oauth_code_abc", nil)
			if err != nil {
				t.Fatal(err)
			}
			callbackURL, err := url.Parse(expectedURI)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = callbackURL.Host // Serve proxies the public Host to the local daemon.
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			req.Header.Set("Sec-Fetch-Mode", "navigate")
			req.Header.Set("Sec-Fetch-Dest", "document")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			return resp
		}
		res = callback()
		page := string(readAllClose(t, res))
		_, suffix, _ := strings.Cut(page, `<script nonce="`)
		nonce, _, _ := strings.Cut(suffix, `"`)
		if res.StatusCode != 200 || nonce == "" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "'nonce-"+nonce+"'") ||
			!strings.Contains(page, "window.close()") || strings.Contains(page, "oauth_code_abc") {
			t.Fatalf("invalid callback page, status %d", res.StatusCode)
		}
		res = callback()
		_ = readAllClose(t, res)
		if res.StatusCode != 400 {
			t.Fatalf("duplicate callback: %d", res.StatusCode)
		}
		res = doSameOriginReq(t, client, http.MethodGet, ts.URL, pollPath+authOut.PollToken, nil, cookie)
		compBody = readAllClose(t, res)
		if status, body := poll(authOut.PollToken, cookie); status != res.StatusCode || body != string(compBody) {
			t.Fatal("poll retry must deliver the same page picker")
		}
	} else {
		res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/complete", map[string]any{
			"code": "oauth_code_abc", "state": stateParam, "redirect_uri": authOut.RedirectURI,
		}, cookie)
		compBody = readAllClose(t, res)
	}
	if res.StatusCode != http.StatusOK || !strings.Contains(string(compBody), `"status":"choose_page"`) || strings.Contains(string(compBody), "page_tok_") {
		t.Fatalf("complete = (%d, %s)", res.StatusCode, compBody)
	}
	var pickOut struct {
		PickToken string `json:"pick_token"`
	}
	_ = json.Unmarshal(compBody, &pickOut)

	// 4. Select Page 200222 + linked IG 900333.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/select", map[string]any{
		"pick_token": pickOut.PickToken,
		"page_id":    "200222",
	}, cookie)
	selBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(selBody), `"status":"connected"`) || !strings.Contains(string(selBody), "Siam Roasters Official") {
		t.Fatalf("select = (%d, %s)", res.StatusCode, selBody)
	}

	// 5. Pull Sync imports FB + IG messages while skipping >7d messages.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/sync", map[string]any{}, cookie)
	syncBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(syncBody), `"synced":2`) || !strings.Contains(string(syncBody), `"skipped_old":1`) {
		t.Fatalf("sync = (%d, %s)", res.StatusCode, syncBody)
	}

	// 6. Overview lists both threads and hides secrets.
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookie)
	ovBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || strings.Contains(string(ovBody), "page_tok_2") || strings.Contains(string(ovBody), "super_secret_meta_app_key") {
		t.Fatalf("overview leak or error = (%d, %s)", res.StatusCode, ovBody)
	}
	var ov struct {
		Threads []inboxThreadSummary `json:"threads"`
	}
	_ = json.Unmarshal(ovBody, &ov)
	if len(ov.Threads) != 2 {
		t.Fatalf("expected 2 threads, got %d (%s)", len(ov.Threads), ovBody)
	}

	// Find FB thread and load detail + reply.
	var fbThread inboxThreadSummary
	for _, th := range ov.Threads {
		if th.Platform == "fb" {
			fbThread = th
			break
		}
	}
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/thread?thread_id="+fbThread.ID, nil, cookie)
	thBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(thBody), "เปิดกี่โมง") {
		t.Fatalf("thread detail = (%d, %s)", res.StatusCode, thBody)
	}

	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/send", map[string]any{
		"thread_id":   fbThread.ID,
		"identity_id": fbThread.IdentityID,
		"request_id":  uuid.NewString(),
		"body":        "เปิดบริการ 08:00 - 18:00 น. ครับ",
	}, cookie)
	sendBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(sendBody), "mid_out_reply_1") || sentMessages != 1 {
		t.Fatalf("send = (%d, %s, sent=%d)", res.StatusCode, sendBody, sentMessages)
	}

	// 7. Add note and mark closed.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/command", map[string]any{
		"command":   "note",
		"thread_id": fbThread.ID,
		"body":      "ลูกค้าประจำสาขาหลัก",
	}, cookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("note command = %d", res.StatusCode)
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/command", map[string]any{
		"command":   "update",
		"thread_id": fbThread.ID,
		"status":    "closed",
	}, cookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update command = %d", res.StatusCode)
	}

	// 8. Signed Meta Webhook verification check (HMAC-SHA256).
	mac := hmac.New(sha256.New, []byte("super_secret_meta_app_key"))
	hookPayload := []byte(`{"object":"page","entry":[{"id":"200222","messaging":[{"sender":{"id":"psid_99"},"recipient":{"id":"200222"},"timestamp":` +
		jsonNumberMillis(now) + `,"message":{"mid":"mid_hook_1","text":"ทักจาก Webhook"}}]}]}`)
	_, _ = mac.Write(hookPayload)
	reqHook, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/commercial/inbox/meta/webhook", strings.NewReader(string(hookPayload)))
	reqHook.Header.Set("Content-Type", "application/json")
	reqHook.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	hookRes, err := client.Do(reqHook)
	if err != nil {
		t.Fatal(err)
	}
	_ = readAllClose(t, hookRes)
	if hookRes.StatusCode != http.StatusOK {
		t.Fatalf("webhook status = %d", hookRes.StatusCode)
	}
}

func jsonNumberMillis(t time.Time) string {
	b, _ := json.Marshal(t.UnixMilli())
	return string(b)
}

func TestInboxRejectsUnreadableStoredKey(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.InboxKey = ""
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "crm-inbox.key"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	rt := &daemonRuntime{env: *env, dataDir: dir}
	if _, err := rt.getInboxAESKey(); err == nil {
		t.Fatal("expected persistent key error")
	}
}

func TestInboxMetaRoutingVerifiedOnlyAndCrossOrgConflict(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var withIG atomic.Bool
	withIG.Store(true)

	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v24.0/200222":
			if withIG.Load() {
				_, _ = w.Write([]byte(`{"id":"200222","name":"Page One","instagram_business_account":{"id":"900333","username":"ig_one"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"200222","name":"Page One"}`))
		case r.URL.Path == "/v24.0/300333":
			_, _ = w.Write([]byte(`{"id":"300333","name":"Page Two"}`))
		case r.URL.Path == "/v24.0/200222/subscribed_apps" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"success":true}`))
		case r.URL.Path == "/v24.0/300333/subscribed_apps" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(77),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	rt.metaGraphBaseURL = graphSrv.URL
	rt.metaHTTPClient = graphSrv.Client()
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	signup := func(email, orgName string) (*http.Cookie, string) {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
			"email":    email,
			"password": "Strong-Password-2026!",
			"org_name": orgName,
		}, nil)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusCreated || len(res.Cookies()) == 0 {
			t.Fatalf("signup %s failed: %d %s", email, res.StatusCode, body)
		}
		var out struct {
			OrgID string `json:"org_id"`
		}
		_ = json.Unmarshal(body, &out)
		return res.Cookies()[0], out.OrgID
	}

	cookie1, org1 := signup("org1-meta@test.local", "Org One")
	cookie2, _ := signup("org2-meta@test.local", "Org Two")

	// Manual instagram_id must be rejected instead of persisted.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"instagram_id": "777888",
	}, cookie1)
	manualBody := readAllClose(t, res)
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(manualBody), "instagram_id_managed_automatically") {
		t.Fatalf("expected 400 rejecting manual instagram_id, got %d %s", res.StatusCode, manualBody)
	}

	// Org 1 connects Page 200222 (verified with IG 900333).
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id":            "1109462245209840",
		"app_secret":        "secret_org1",
		"page_id":           "200222",
		"page_access_token": "page_tok_1",
	}, cookie1)
	conn1Body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(conn1Body), `"instagram_id":"900333"`) {
		t.Fatalf("org1 connect failed: %d %s", res.StatusCode, conn1Body)
	}
	if key200 := rt.routeMetaWebhookAccount(ctx, "200222"); key200 == "" {
		t.Fatal("expected webhook route for page 200222")
	}
	if key900 := rt.routeMetaWebhookAccount(ctx, "900333"); key900 == "" {
		t.Fatal("expected webhook route for linked ig 900333")
	}

	// Refresh same Page when Graph returns NO linked IG: stale IG ID & route must clear (idempotent refresh).
	withIG.Store(false)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"page_id":           "200222",
		"page_access_token": "page_tok_1_refreshed",
	}, cookie1)
	refBody := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || strings.Contains(string(refBody), "900333") {
		t.Fatalf("same-connection refresh should clear stale IG 900333: %d %s", res.StatusCode, refBody)
	}
	if key200 := rt.routeMetaWebhookAccount(ctx, "200222"); key200 == "" {
		t.Fatal("expected page 200222 route preserved after refresh")
	}
	if key900 := rt.routeMetaWebhookAccount(ctx, "900333"); key900 != "" {
		t.Fatalf("expected stale ig route 900333 cleared, got %q", key900)
	}

	// Org 2 cannot hijack Page 200222; must fail 409 without leaking org1 or mutating routing.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id":            "1109462245209840",
		"app_secret":        "secret_org2",
		"page_id":           "200222",
		"page_access_token": "page_tok_hijack",
	}, cookie2)
	hijackBody := readAllClose(t, res)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(hijackBody), "meta_account_conflict") || strings.Contains(string(hijackBody), org1) {
		t.Fatalf("expected sanitized 409 meta_account_conflict, got %d %s", res.StatusCode, hijackBody)
	}

	rt.memInbox.mu.RLock()
	route200 := rt.memInbox.metaAccounts["200222"]
	rt.memInbox.mu.RUnlock()
	if route200.OrgID != org1 {
		t.Fatalf("expected routing owner %s unchanged, got %s", org1, route200.OrgID)
	}

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookie2)
	ov2Body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || strings.Contains(string(ov2Body), `"enabled":true`) {
		t.Fatalf("expected org2 not connected after conflict, got %d %s", res.StatusCode, ov2Body)
	}

	// Already-connected claimant (Org 2 on Page 300333) keeps its prior usable integration
	// intact when attempting a direct switch onto Org 1's Page 200222.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"page_id":           "300333",
		"page_access_token": "page_tok_300",
	}, cookie2)
	conn2Body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(conn2Body), `"enabled":true`) {
		t.Fatalf("org2 connect page 300333 failed: %d %s", res.StatusCode, conn2Body)
	}
	key300Before := rt.routeMetaWebhookAccount(ctx, "300333")
	if key300Before == "" {
		t.Fatal("expected webhook route for org2 page 300333")
	}

	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"page_id":           "200222",
		"page_access_token": "page_tok_hijack_2",
	}, cookie2)
	claimantConflictBody := readAllClose(t, res)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(claimantConflictBody), "meta_account_conflict") || strings.Contains(string(claimantConflictBody), org1) {
		t.Fatalf("expected sanitized 409 meta_account_conflict for connected claimant, got %d %s", res.StatusCode, claimantConflictBody)
	}

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookie2)
	ov2After := string(readAllClose(t, res))
	if res.StatusCode != http.StatusOK || !strings.Contains(ov2After, `"enabled":true`) || !strings.Contains(ov2After, `"status":"connected"`) || !strings.Contains(ov2After, `"page_id":"300333"`) {
		t.Fatalf("expected org2 prior working connection preserved on conflict, got %d %s", res.StatusCode, ov2After)
	}
	if key300After := rt.routeMetaWebhookAccount(ctx, "300333"); key300After != key300Before {
		t.Fatalf("expected org2 webhook route 300333 preserved (%q vs %q)", key300After, key300Before)
	}
	if key200After := rt.routeMetaWebhookAccount(ctx, "200222"); key200After == "" {
		t.Fatal("expected org1 webhook route 200222 untouched")
	}
}

func TestInboxSealKeyPrivateFileEnforcement(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.InboxKey = ""

	newSecDir := func(t *testing.T, perm os.FileMode) (dir, secDir string) {
		t.Helper()
		dir = t.TempDir()
		secDir = filepath.Clean(dir) + ".secrets"
		t.Cleanup(func() { _ = os.RemoveAll(secDir) })
		if perm != 0 {
			if err := os.MkdirAll(secDir, perm); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(secDir, perm); err != nil {
				t.Fatal(err)
			}
		}
		return dir, secDir
	}

	t.Run("creates 0600 key in 0700 secrets dir and reloads identically", func(t *testing.T) {
		dir, secDir := newSecDir(t, 0)
		rt := &daemonRuntime{env: *env, dataDir: dir}
		k1, err := rt.getInboxAESKey()
		if err != nil {
			t.Fatalf("getInboxAESKey create: %v", err)
		}
		if len(k1) != 32 {
			t.Fatalf("expected 32 bytes, got %d", len(k1))
		}
		secInfo, err := os.Lstat(secDir)
		if err != nil || !secInfo.IsDir() || secInfo.Mode().Perm()&0o077 != 0 {
			t.Fatalf("expected 0700 secrets dir, err=%v info=%v", err, secInfo)
		}
		info, err := os.Lstat(filepath.Join(secDir, "crm-inbox.key"))
		if err != nil {
			t.Fatalf("lstat key: %v", err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("expected private mode, got %o", info.Mode().Perm())
		}
		rt.inboxKey = nil
		k2, err := rt.getInboxAESKey()
		if err != nil || !bytes.Equal(k1, k2) {
			t.Fatalf("reload mismatch: err=%v eq=%v", err, bytes.Equal(k1, k2))
		}
	})

	t.Run("rejects symlink key file", func(t *testing.T) {
		dir, secDir := newSecDir(t, 0o700)
		target := filepath.Join(dir, "target.key")
		if err := os.WriteFile(target, testDaemonKey(5), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(secDir, "crm-inbox.key")); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		rt := &daemonRuntime{env: *env, dataDir: dir}
		_, err := rt.getInboxAESKey()
		if err == nil || strings.Contains(err.Error(), "native data requires a private current-user-owned directory") {
			t.Fatalf("expected file-level failure on symlink key, got: %v", err)
		}
	})

	t.Run("rejects world-readable key file", func(t *testing.T) {
		dir, secDir := newSecDir(t, 0o700)
		p := filepath.Join(secDir, "crm-inbox.key")
		if err := os.WriteFile(p, testDaemonKey(6), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		rt := &daemonRuntime{env: *env, dataDir: dir}
		_, err := rt.getInboxAESKey()
		if err == nil || strings.Contains(err.Error(), "native data requires a private current-user-owned directory") {
			t.Fatalf("expected file-level failure on 0644 key, got: %v", err)
		}
	})

	t.Run("rejects wrong-length key file", func(t *testing.T) {
		dir, secDir := newSecDir(t, 0o700)
		p := filepath.Join(secDir, "crm-inbox.key")
		if err := os.WriteFile(p, make([]byte, 16), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o600); err != nil {
			t.Fatal(err)
		}
		rt := &daemonRuntime{env: *env, dataDir: dir}
		_, err := rt.getInboxAESKey()
		if err == nil || !strings.Contains(err.Error(), "invalid private key length") {
			t.Fatalf("expected invalid private key length error, got: %v", err)
		}
	})

	t.Run("rejects loose 0755 secrets directory", func(t *testing.T) {
		dir, _ := newSecDir(t, 0o755)
		rt := &daemonRuntime{env: *env, dataDir: dir}
		_, err := rt.getInboxAESKey()
		if err == nil || !strings.Contains(err.Error(), "refusing to change unrelated permissions") {
			t.Fatalf("expected loose directory error, got: %v", err)
		}
	})

	t.Run("migrates legacy key file, preserves original, and decrypts old ciphertext across restart", func(t *testing.T) {
		dir, secDir := newSecDir(t, 0)
		legacyKey := testDaemonKey(42)
		legacyPath := filepath.Join(dir, "crm-inbox.key")
		if err := os.WriteFile(legacyPath, legacyKey, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(legacyPath, 0o600); err != nil {
			t.Fatal(err)
		}
		oldCiphertext, err := sealInboxPayload(legacyKey, []byte(`{"appSecret":"legacy-page-secret"}`), "org1:conn1")
		if err != nil {
			t.Fatal(err)
		}

		rt1 := &daemonRuntime{env: *env, dataDir: dir}
		k1, err := rt1.getInboxAESKey()
		if err != nil || !bytes.Equal(k1, legacyKey) {
			t.Fatalf("expected exact legacy key migrated, err=%v eq=%v", err, bytes.Equal(k1, legacyKey))
		}
		// Original legacy file must remain preserved untouched.
		origBytes, err := os.ReadFile(legacyPath)
		if err != nil || !bytes.Equal(origBytes, legacyKey) {
			t.Fatalf("legacy key file was not preserved: err=%v eq=%v", err, bytes.Equal(origBytes, legacyKey))
		}
		migratedBytes, err := os.ReadFile(filepath.Join(secDir, "crm-inbox.key"))
		if err != nil || !bytes.Equal(migratedBytes, legacyKey) {
			t.Fatalf("secrets key file mismatch: err=%v eq=%v", err, bytes.Equal(migratedBytes, legacyKey))
		}
		plain1, err := rt1.openCredentials(oldCiphertext, "org1", "conn1")
		if err != nil || plain1.AppSecret != "legacy-page-secret" {
			t.Fatalf("failed to decrypt old ciphertext after upgrade: err=%v appSecret=%q", err, plain1.AppSecret)
		}

		// Simulate process restart with fresh daemonRuntime.
		rt2 := &daemonRuntime{env: *env, dataDir: dir}
		plain2, err := rt2.openCredentials(oldCiphertext, "org1", "conn1")
		if err != nil || plain2.AppSecret != "legacy-page-secret" {
			t.Fatalf("failed to decrypt old ciphertext after restart: err=%v appSecret=%q", err, plain2.AppSecret)
		}
	})

	t.Run("rejects contradictory legacy and secrets key files", func(t *testing.T) {
		dir, secDir := newSecDir(t, 0o700)
		if err := os.WriteFile(filepath.Join(dir, "crm-inbox.key"), testDaemonKey(11), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(secDir, "crm-inbox.key"), testDaemonKey(12), 0o600); err != nil {
			t.Fatal(err)
		}
		rt := &daemonRuntime{env: *env, dataDir: dir}
		_, err := rt.getInboxAESKey()
		if err == nil || !strings.Contains(err.Error(), "contradictory") {
			t.Fatalf("expected contradictory key error, got: %v", err)
		}
	})

	t.Run("rejects unsafe 0644 legacy key without creating secrets copy", func(t *testing.T) {
		dir, secDir := newSecDir(t, 0)
		p := filepath.Join(dir, "crm-inbox.key")
		if err := os.WriteFile(p, testDaemonKey(13), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		rt := &daemonRuntime{env: *env, dataDir: dir}
		if _, err := rt.getInboxAESKey(); err == nil {
			t.Fatal("expected unsafe 0644 legacy key to fail closed")
		}
		if _, statErr := os.Lstat(filepath.Join(secDir, "crm-inbox.key")); !os.IsNotExist(statErr) {
			t.Fatalf("secrets key file should not be created from unsafe legacy key: %v", statErr)
		}
	})
}

func TestInboxSessionEffectiveAccessByRole(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(66),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()

	passHash, err := nativeauth.HashPasswordArgon2id("Role-Pass-2026!")
	if err != nil {
		t.Fatal(err)
	}
	accID := uuid.NewString()
	rt.memAuth.AddUser(
		nativeauth.UserRecord{ID: accID, Email: "acct@test.local", EncryptedPass: passHash},
		fixtureMembership{UserID: accID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Accountant},
		nil,
		nil,
	)

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	checkRole := func(email, pass string, wantInboxAccess bool, wantOverviewStatus int) {
		t.Helper()
		loginRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": email, "password": pass,
		}, nil)
		loginBody := readAllClose(t, loginRes)
		if loginRes.StatusCode != http.StatusOK || len(loginRes.Cookies()) == 0 {
			t.Fatalf("login %s: %d %s", email, loginRes.StatusCode, loginBody)
		}
		cookie := loginRes.Cookies()[0]

		sessRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, cookie)
		sessBody := readAllClose(t, sessRes)
		if sessRes.StatusCode != http.StatusOK {
			t.Fatalf("session %s: %d %s", email, sessRes.StatusCode, sessBody)
		}
		var sessOut struct {
			InboxAccess *bool  `json:"inbox_access"`
			Role        string `json:"role"`
		}
		_ = json.Unmarshal(sessBody, &sessOut)
		if sessOut.InboxAccess == nil || *sessOut.InboxAccess != wantInboxAccess {
			t.Fatalf("%s inbox_access = %v, want explicit %v (body=%s)", email, sessOut.InboxAccess, wantInboxAccess, sessBody)
		}

		ovRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookie)
		_ = readAllClose(t, ovRes)
		if ovRes.StatusCode != wantOverviewStatus {
			t.Fatalf("%s inbox overview = %d, want %d", email, ovRes.StatusCode, wantOverviewStatus)
		}
	}

	checkRole(fixtureEmail, "Owner-Pass-2026!", true, http.StatusOK)
	checkRole("acct@test.local", "Role-Pass-2026!", false, http.StatusForbidden)

	// Missing membership / resolver failure must still emit explicit false (fail closed).
	noOrgID := uuid.NewString()
	rt.memAuth.AddUser(
		nativeauth.UserRecord{ID: noOrgID, Email: "nomem@test.local", EncryptedPass: passHash},
		fixtureMembership{UserID: noOrgID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: ""},
		nil,
		nil,
	)
	checkRole("nomem@test.local", "Role-Pass-2026!", false, http.StatusForbidden)
}

func TestInboxMetaAdminRoutesRequireEffectiveAccess(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(67),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	loginRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": fixtureEmail, "password": "Owner-Pass-2026!",
	}, nil)
	loginBody := readAllClose(t, loginRes)
	if loginRes.StatusCode != http.StatusOK || len(loginRes.Cookies()) == 0 {
		t.Fatalf("login failed: %d %s", loginRes.StatusCode, loginBody)
	}
	cookie := loginRes.Cookies()[0]

	// Allowed staff owner sees inbox_access=true, can_manage=true, and can configure Meta.
	ovOK := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookie)
	ovBody := string(readAllClose(t, ovOK))
	if ovOK.StatusCode != http.StatusOK || !strings.Contains(ovBody, `"can_manage":true`) {
		t.Fatalf("expected owner overview allowed with can_manage=true, got %d %s", ovOK.StatusCode, ovBody)
	}
	cfgOK := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"verify_token": "tok_before_revoke",
	}, cookie)
	_ = readAllClose(t, cfgOK)
	if cfgOK.StatusCode != http.StatusOK {
		t.Fatalf("expected meta/config 200 before revoke, got %d", cfgOK.StatusCode)
	}

	// Simulate effective crm_inbox:access revocation for the staff owner: session/UI and all admin routes must agree (deny 403).
	rt.memInbox.setAccessDenied(fixtureOrgID, fixtureUserID, true)

	sessRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, cookie)
	sessBody := string(readAllClose(t, sessRes))
	if sessRes.StatusCode != http.StatusOK || !strings.Contains(sessBody, `"inbox_access":false`) {
		t.Fatalf("expected inbox_access=false after revoke, got %d %s", sessRes.StatusCode, sessBody)
	}

	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v2/commercial/inbox/overview", nil},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/config", map[string]any{"verify_token": "tok_after_revoke"}},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/authorize", map[string]any{"origin": "http://localhost:3200"}},
		{http.MethodGet, "/api/v2/commercial/inbox/meta/poll?poll_token=dummy", nil},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/complete", map[string]any{"code": "x", "state": strings.Repeat("a", 20)}},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/select", map[string]any{"pick_token": "p", "page_id": "200222"}},
	} {
		res := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, tc.body, cookie)
		_ = readAllClose(t, res)
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s after effective access revoke = %d, want 403", tc.method, tc.path, res.StatusCode)
		}
	}
}

func TestInboxOAuthBindConflictSkipsGraphSubscribeAndPreservesOwner(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var subscribeCalls atomic.Int32
	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v24.0/oauth/access_token":
			if r.URL.Query().Get("grant_type") == "fb_exchange_token" {
				_, _ = w.Write([]byte(`{"access_token":"long_user_tok"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"short_user_tok"}`))
		case r.URL.Path == "/v24.0/me/accounts":
			_, _ = w.Write([]byte(`{"data":[
				{"id":"100111","name":"Other Page","access_token":"tok_100"},
				{"id":"200222","name":"Claimed Page","access_token":"tok_200","instagram_business_account":{"id":"900333","username":"claimed_ig"}}
			]}`))
		case r.URL.Path == "/v24.0/200222":
			_, _ = w.Write([]byte(`{"id":"200222","name":"Claimed Page","instagram_business_account":{"id":"900333","username":"claimed_ig"}}`))
		case r.URL.Path == "/v24.0/200222/subscribed_apps" && r.Method == http.MethodPost:
			subscribeCalls.Add(1)
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(68),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	rt.metaGraphBaseURL = graphSrv.URL
	rt.metaOAuthBaseURL = "https://www.facebook.com"
	rt.metaHTTPClient = graphSrv.Client()
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	signup := func(email, orgName string) (*http.Cookie, string) {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
			"email": email, "password": "Strong-Password-2026!", "org_name": orgName,
		}, nil)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusCreated || len(res.Cookies()) == 0 {
			t.Fatalf("signup %s: %d %s", email, res.StatusCode, body)
		}
		var out struct {
			OrgID string `json:"org_id"`
		}
		_ = json.Unmarshal(body, &out)
		return res.Cookies()[0], out.OrgID
	}

	cookie1, org1 := signup("org1-oauth@test.local", "Owner One")
	cookie2, _ := signup("org2-oauth@test.local", "Claimant Two")

	// Org 1 owns Page 200222 + IG 900333.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id": "1109462245209840", "app_secret": "secret_1",
		"page_id": "200222", "page_access_token": "tok_200_org1",
	}, cookie1)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusOK || subscribeCalls.Load() != 1 {
		t.Fatalf("org1 initial connect failed: status=%d subscribes=%d", res.StatusCode, subscribeCalls.Load())
	}

	// Org 2 runs OAuth and selects conflicting Page 200222; bind must return 409 WITHOUT calling subscribed_apps.
	subscribeCalls.Store(0)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id": "1109462245209840", "app_secret": "secret_2", "config_id": "2550135045508257",
	}, cookie2)
	_ = readAllClose(t, res)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/authorize", map[string]any{
		"origin": ts.URL, "popup": true,
	}, cookie2)
	authBody := readAllClose(t, res)
	var authOut struct {
		AuthorizeURL string `json:"authorize_url"`
		PollToken    string `json:"poll_token"`
	}
	_ = json.Unmarshal(authBody, &authOut)
	stateParam := strings.Split(strings.Split(authOut.AuthorizeURL, "state=")[1], "&")[0]

	cbReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/oauth/meta/callback?code=oauth_code_2&state="+stateParam, nil)
	cbReq.Header.Set("Sec-Fetch-Site", "cross-site")
	cbReq.Header.Set("Sec-Fetch-Mode", "navigate")
	cbReq.Header.Set("Sec-Fetch-Dest", "document")
	cbRes, err := client.Do(cbReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = readAllClose(t, cbRes)

	pollRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/meta/poll?poll_token="+authOut.PollToken, nil, cookie2)
	pollBody := readAllClose(t, pollRes)
	var pickOut struct {
		PickToken string `json:"pick_token"`
	}
	_ = json.Unmarshal(pollBody, &pickOut)
	if pickOut.PickToken == "" {
		t.Fatalf("expected choose_page pick_token, got %s", pollBody)
	}

	selRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/select", map[string]any{
		"pick_token": pickOut.PickToken,
		"page_id":    "200222",
	}, cookie2)
	selBody := readAllClose(t, selRes)
	if selRes.StatusCode != http.StatusConflict || !strings.Contains(string(selBody), "meta_account_conflict") {
		t.Fatalf("expected 409 meta_account_conflict, got %d %s", selRes.StatusCode, selBody)
	}
	if calls := subscribeCalls.Load(); calls != 0 {
		t.Fatalf("subscribed_apps side effect ran before bind commit on conflict: calls=%d, want 0", calls)
	}
	rt.memInbox.mu.RLock()
	ownerAfter := rt.memInbox.metaAccounts["200222"].OrgID
	rt.memInbox.mu.RUnlock()
	if ownerAfter != org1 {
		t.Fatalf("owner changed after conflict: got %s, want %s", ownerAfter, org1)
	}
}

func TestInboxKeyedWebhookAndIngestRequireCurrentAccountOwnership(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v24.0/200222":
			_, _ = w.Write([]byte(`{"id":"200222","name":"Portable Page"}`))
		case r.URL.Path == "/v24.0/200222/subscribed_apps" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(69),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	rt.metaGraphBaseURL = graphSrv.URL
	rt.metaHTTPClient = graphSrv.Client()
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	signup := func(email, orgName string) (*http.Cookie, string) {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
			"email": email, "password": "Strong-Password-2026!", "org_name": orgName,
		}, nil)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusCreated || len(res.Cookies()) == 0 {
			t.Fatalf("signup %s: %d %s", email, res.StatusCode, body)
		}
		var out struct {
			OrgID string `json:"org_id"`
		}
		_ = json.Unmarshal(body, &out)
		return res.Cookies()[0], out.OrgID
	}

	cookieA, orgA := signup("orgA-hook@test.local", "Workspace A")
	cookieB, orgB := signup("orgB-hook@test.local", "Workspace B")

	// Org A connects Page 200222.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id": "1109462245209840", "app_secret": "secret_orgA",
		"page_id": "200222", "page_access_token": "tok_A",
	}, cookieA)
	cfgA := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("orgA connect: %d %s", res.StatusCode, cfgA)
	}
	var connA, revA, keyA string
	rt.memInbox.mu.RLock()
	if c := rt.memInbox.connections[orgA+":meta"]; c != nil {
		connA, revA, keyA = c.ID, c.Revision, c.WebhookKey
	}
	rt.memInbox.mu.RUnlock()
	if connA == "" || keyA == "" {
		t.Fatal("missing orgA connection metadata")
	}

	postWebhook := func(webhookKey, secret, mid, text string) int {
		t.Helper()
		payload := []byte(`{"object":"page","entry":[{"id":"200222","messaging":[{"sender":{"id":"psid_1"},"recipient":{"id":"200222"},"timestamp":` +
			jsonNumberMillis(rt.now().UTC()) + `,"message":{"mid":"` + mid + `","text":"` + text + `"}}]}]}`)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write(payload)
		target := ts.URL + "/api/v2/commercial/inbox/meta/webhook"
		if webhookKey != "" {
			target += "?key=" + webhookKey
		}
		req, _ := http.NewRequest(http.MethodPost, target, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = readAllClose(t, resp)
		return resp.StatusCode
	}

	// While Org A owns Page 200222, explicit ?key=keyA succeeds and ingests.
	if st := postWebhook(keyA, "secret_orgA", "mid_a1", "message for A"); st != http.StatusOK {
		t.Fatalf("keyed webhook for active owner A = %d, want 200", st)
	}

	// Simulate account release while leaving Org A's old connection enabled with old keyA:
	// both keyed webhook and direct write-boundary ingest must reject.
	rt.memInbox.mu.Lock()
	delete(rt.memInbox.metaAccounts, "200222")
	rt.memInbox.mu.Unlock()

	if st := postWebhook(keyA, "secret_orgA", "mid_released", "stale key after release"); st != http.StatusNotFound {
		t.Fatalf("keyed webhook after release = %d, want 404", st)
	}
	if _, err := rt.ingestInboxEvents(ctx, orgA, connA, revA, keyA, "200222", []normalizedInboundEvent{{
		ID: "mid_direct_stale", UserID: "psid_1", ConversationID: "psid_1", Kind: "text", Text: "direct stale", Timestamp: rt.now().UTC().UnixMilli(),
	}}, nil); !errors.Is(err, errMetaAccountNotOwned) {
		t.Fatalf("direct ingestInboxEvents after release = %v, want errMetaAccountNotOwned", err)
	}

	// Transfer Page 200222 to Org B (while Org A's old enabled flag & keyA remain stale in memory):
	// old keyA must still return 404 and never ingest into Org A or Org B, whereas Org B's keyB succeeds.
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id": "1109462245209840", "app_secret": "secret_orgB",
		"page_id": "200222", "page_access_token": "tok_B",
	}, cookieB)
	cfgB := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("orgB connect after release: %d %s", res.StatusCode, cfgB)
	}
	keyB := rt.routeMetaWebhookAccount(ctx, "200222")
	if keyB == "" || keyB == keyA {
		t.Fatalf("unexpected keyB=%q (keyA=%q)", keyB, keyA)
	}

	if st := postWebhook(keyA, "secret_orgA", "mid_old_key_after_transfer", "wrong tenant key"); st != http.StatusNotFound {
		t.Fatalf("old keyA after transfer to B = %d, want 404", st)
	}
	if st := postWebhook(keyB, "secret_orgB", "mid_b1", "message for B keyed"); st != http.StatusOK {
		t.Fatalf("keyed webhook for new owner B = %d, want 200", st)
	}
	if st := postWebhook("", "secret_orgB", "mid_b2", "message for B unkeyed"); st != http.StatusOK {
		t.Fatalf("unkeyed webhook for new owner B = %d, want 200", st)
	}

	rt.memInbox.mu.RLock()
	defer rt.memInbox.mu.RUnlock()
	countMessages := func(orgID string) (int, string) {
		total := 0
		var bodies strings.Builder
		for _, msgs := range rt.memInbox.messages {
			for _, m := range msgs {
				if m.OrgID == orgID {
					total++
					bodies.WriteString(m.Body + "\n")
				}
			}
		}
		return total, bodies.String()
	}
	cntA, bodiesA := countMessages(orgA)
	cntB, bodiesB := countMessages(orgB)
	if cntA != 1 || !strings.Contains(bodiesA, "message for A") || strings.Contains(bodiesA, "stale") || strings.Contains(bodiesA, "wrong tenant") {
		t.Fatalf("orgA messages corrupted: count=%d bodies=%q", cntA, bodiesA)
	}
	if cntB != 2 || !strings.Contains(bodiesB, "message for B keyed") || !strings.Contains(bodiesB, "message for B unkeyed") {
		t.Fatalf("orgB messages mismatch: count=%d bodies=%q", cntB, bodiesB)
	}
}

func TestInboxSyncPerPlatformOwnershipRetainedPageDroppedIG(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var rt *daemonRuntime
	var igGraphCalls atomic.Int32
	var revokeIGOnFetch atomic.Bool
	var fbMsgID atomic.Int32
	fbMsgID.Store(1)

	now := time.Now().UTC().Truncate(time.Second)
	recentISO := now.Add(-10 * time.Minute).Format(time.RFC3339)

	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v24.0/200222":
			_, _ = w.Write([]byte(`{"id":"200222","name":"Siam Roasters","instagram_business_account":{"id":"900333","username":"siamroasters"}}`))
		case r.URL.Path == "/v24.0/200222/subscribed_apps" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"success":true}`))
		case r.URL.Path == "/v24.0/200222/conversations":
			if r.URL.Query().Get("platform") == "instagram" {
				igGraphCalls.Add(1)
				if revokeIGOnFetch.Load() && rt != nil {
					rt.memInbox.mu.Lock()
					delete(rt.memInbox.metaAccounts, "900333")
					rt.memInbox.mu.Unlock()
				}
				n := fbMsgID.Load()
				_, _ = w.Write([]byte(`{"data":[{"id":"ig_conv_drop","participants":{"data":[{"id":"ig_buyer_drop","name":"Ploy Dropped","username":"ploy_drop"}]},"messages":{"data":[
					{"id":"m_ig_drop_` + string(rune('0'+n)) + `","message":"IG message should never persist","created_time":"` + recentISO + `","from":{"id":"ig_buyer_drop","name":"Ploy Dropped"}}
				]}}]}`))
				return
			}
			n := fbMsgID.Load()
			_, _ = w.Write([]byte(`{"data":[{"id":"fb_conv_keep","participants":{"data":[{"id":"psid_keep","name":"Somchai Retained"},{"id":"200222","name":"Siam Roasters"}]},"messages":{"data":[
				{"id":"m_fb_keep_` + string(rune('0'+n)) + `","message":"Messenger retained message","created_time":"` + recentISO + `","from":{"id":"psid_keep","name":"Somchai Retained"}}
			]}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	var err error
	rt, err = buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(70),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	rt.metaGraphBaseURL = graphSrv.URL
	rt.metaHTTPClient = graphSrv.Client()
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	signupRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email": "sync-ig-drop@test.local", "password": "Strong-Password-2026!", "org_name": "Sync Org",
	}, nil)
	signupBody := readAllClose(t, signupRes)
	if signupRes.StatusCode != http.StatusCreated || len(signupRes.Cookies()) == 0 {
		t.Fatalf("signup failed: %d %s", signupRes.StatusCode, signupBody)
	}
	cookie := signupRes.Cookies()[0]
	var signupOut struct {
		OrgID string `json:"org_id"`
	}
	_ = json.Unmarshal(signupBody, &signupOut)
	orgID := signupOut.OrgID

	cfgRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
		"app_id": "1109462245209840", "app_secret": "sync_secret",
		"page_id": "200222", "page_access_token": "page_tok_sync",
	}, cookie)
	cfgBody := readAllClose(t, cfgRes)
	if cfgRes.StatusCode != http.StatusOK || !strings.Contains(string(cfgBody), `"instagram_id":"900333"`) {
		t.Fatalf("meta/config failed: %d %s", cfgRes.StatusCode, cfgBody)
	}

	// Subcase A: IG account 900333 removed before sync while Page 200222 remains owned.
	rt.memInbox.mu.Lock()
	delete(rt.memInbox.metaAccounts, "900333")
	rt.memInbox.mu.Unlock()

	syncRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/sync", map[string]any{}, cookie)
	syncBody := string(readAllClose(t, syncRes))
	if syncRes.StatusCode != http.StatusOK || !strings.Contains(syncBody, `"synced":1`) {
		t.Fatalf("sync pre-revoked IG = (%d, %s), want 200 synced=1", syncRes.StatusCode, syncBody)
	}
	if calls := igGraphCalls.Load(); calls != 0 {
		t.Fatalf("expected 0 IG Graph calls when 900333 already unowned, got %d", calls)
	}

	// Subcase B: IG account 900333 revoked in-flight between Graph fetch and write boundary.
	fbMsgID.Store(2)
	revokeIGOnFetch.Store(true)
	rt.memInbox.mu.Lock()
	if c := rt.memInbox.connections[orgID+":meta"]; c != nil {
		rt.memInbox.metaAccounts["900333"] = memMetaAccountRoute{
			OrgID: orgID, ConnectionID: c.ID, WebhookKey: c.WebhookKey,
		}
	}
	rt.memInbox.mu.Unlock()

	syncRes2 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/sync", map[string]any{}, cookie)
	syncBody2 := string(readAllClose(t, syncRes2))
	if syncRes2.StatusCode != http.StatusOK || !strings.Contains(syncBody2, `"synced":1`) {
		t.Fatalf("sync in-flight revoked IG = (%d, %s), want 200 synced=1 (Messenger only)", syncRes2.StatusCode, syncBody2)
	}
	if igGraphCalls.Load() != 1 {
		t.Fatalf("expected 1 in-flight IG Graph call, got %d", igGraphCalls.Load())
	}

	// Verify only Messenger messages/identities/profiles exist; zero IG messages or profiles persisted.
	rt.memInbox.mu.RLock()
	defer rt.memInbox.mu.RUnlock()
	fbCount := 0
	for _, msgs := range rt.memInbox.messages {
		for _, m := range msgs {
			if m.OrgID != orgID {
				continue
			}
			if strings.Contains(m.Body, "IG message") {
				t.Fatalf("IG message persisted unexpectedly: %+v", m)
			}
			fbCount++
		}
	}
	if fbCount != 2 {
		t.Fatalf("expected 2 Messenger messages, got %d", fbCount)
	}
	for _, idMap := range rt.memInbox.identities {
		for _, ident := range idMap {
			if ident.OrgID == orgID && (strings.HasPrefix(ident.ConversationID, metaIGConvPrefix) || strings.Contains(ident.DisplayName, "Ploy Dropped")) {
				t.Fatalf("IG identity/profile persisted unexpectedly: %+v", ident)
			}
		}
	}
}

func TestInboxWebhookMultiAccountBatchAndIdempotentRetry(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v24.0/200222":
			_, _ = w.Write([]byte(`{"id":"200222","name":"Page Alpha"}`))
		case "/v24.0/300333":
			_, _ = w.Write([]byte(`{"id":"300333","name":"Page Beta"}`))
		case "/v24.0/400444":
			_, _ = w.Write([]byte(`{"id":"400444","name":"Page Gamma"}`))
		case "/v24.0/200222/subscribed_apps", "/v24.0/300333/subscribed_apps", "/v24.0/400444/subscribed_apps":
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		MemoryFixture:   true,
		FixturePass:     "Owner-Pass-2026!",
		CookieMasterKey: testDaemonKey(71),
		DataDir:         t.TempDir(),
	}, "127.0.0.1:3200")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	rt.metaGraphBaseURL = graphSrv.URL
	rt.metaHTTPClient = graphSrv.Client()
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	setupOrg := func(email, orgName, pageID, secret string) (string, string) {
		sRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
			"email": email, "password": "Strong-Password-2026!", "org_name": orgName,
		}, nil)
		sBody := readAllClose(t, sRes)
		if sRes.StatusCode != http.StatusCreated || len(sRes.Cookies()) == 0 {
			t.Fatalf("signup %s: %d %s", email, sRes.StatusCode, sBody)
		}
		var out struct {
			OrgID string `json:"org_id"`
		}
		_ = json.Unmarshal(sBody, &out)
		cRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
			"app_id": "1109462245209840", "app_secret": secret,
			"page_id": pageID, "page_access_token": "tok_" + pageID,
		}, sRes.Cookies()[0])
		cBody := readAllClose(t, cRes)
		if cRes.StatusCode != http.StatusOK {
			t.Fatalf("connect %s: %d %s", pageID, cRes.StatusCode, cBody)
		}
		return out.OrgID, rt.routeMetaWebhookAccount(ctx, pageID)
	}

	orgA, keyA := setupOrg("batch-a@test.local", "Batch Alpha", "200222", "shared_app_secret")
	orgB, _ := setupOrg("batch-b@test.local", "Batch Beta", "300333", "shared_app_secret")
	orgC, _ := setupOrg("batch-c@test.local", "Batch Gamma", "400444", "other_app_secret")

	sendBatch := func(queryKey, secret string, entriesJSON string) int {
		t.Helper()
		payload := []byte(`{"object":"page","entry":` + entriesJSON + `}`)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write(payload)
		target := ts.URL + "/api/v2/commercial/inbox/meta/webhook"
		if queryKey != "" {
			target += "?key=" + queryKey
		}
		req, _ := http.NewRequest(http.MethodPost, target, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = readAllClose(t, resp)
		return resp.StatusCode
	}

	tsMillis := jsonNumberMillis(rt.now().UTC())
	twoPageBatch := `[` +
		`{"id":"200222","messaging":[{"sender":{"id":"psid_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_batch_a1","text":"batch for A"}}]},` +
		`{"id":"300333","messaging":[{"sender":{"id":"psid_b"},"recipient":{"id":"300333"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_batch_b1","text":"batch for B"}}]}]`

	// Two-Page unkeyed batch must ingest BOTH accounts into their respective orgs cleanly.
	if st := sendBatch("", "shared_app_secret", twoPageBatch); st != http.StatusOK {
		t.Fatalf("unkeyed two-page batch = %d, want 200", st)
	}
	// Exact idempotent retry must return 200 without duplicating either org's message.
	if st := sendBatch("", "shared_app_secret", twoPageBatch); st != http.StatusOK {
		t.Fatalf("unkeyed two-page retry = %d, want 200", st)
	}

	// Mixed AppSecret batch [200222 (shared), 400444 (other)] must fail 401 before ANY write.
	mixedSecretBatch := `[` +
		`{"id":"200222","messaging":[{"sender":{"id":"psid_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_blocked_sec_a","text":"should not write"}}]},` +
		`{"id":"400444","messaging":[{"sender":{"id":"psid_c"},"recipient":{"id":"400444"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_blocked_sec_c","text":"should not write"}}]}]`
	if st := sendBatch("", "shared_app_secret", mixedSecretBatch); st != http.StatusUnauthorized {
		t.Fatalf("mixed app-secret batch = %d, want 401", st)
	}

	// Mixed unowned second account [200222, 999888] must fail 404 before ANY write.
	mixedUnownedBatch := `[` +
		`{"id":"200222","messaging":[{"sender":{"id":"psid_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_blocked_unowned_a","text":"should not write"}}]},` +
		`{"id":"999888","messaging":[{"sender":{"id":"psid_x"},"recipient":{"id":"999888"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_blocked_unowned_x","text":"unknown"}}]}]`
	if st := sendBatch("", "shared_app_secret", mixedUnownedBatch); st != http.StatusNotFound {
		t.Fatalf("mixed unowned batch = %d, want 404", st)
	}

	// Explicit keyed ?key=keyA mixed batch [200222, 300333] must fail 404 before ANY write.
	twoPageBlocked := `[` +
		`{"id":"200222","messaging":[{"sender":{"id":"psid_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_blocked_keyed_a","text":"keyed blocked"}}]},` +
		`{"id":"300333","messaging":[{"sender":{"id":"psid_b"},"recipient":{"id":"300333"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_blocked_keyed_b","text":"keyed blocked"}}]}]`
	if st := sendBatch(keyA, "shared_app_secret", twoPageBlocked); st != http.StatusNotFound {
		t.Fatalf("keyed mixed batch = %d, want 404", st)
	}

	rt.memInbox.mu.RLock()
	defer rt.memInbox.mu.RUnlock()
	msgsFor := func(orgID string) []string {
		var out []string
		for _, list := range rt.memInbox.messages {
			for _, m := range list {
				if m.OrgID == orgID {
					out = append(out, m.Body)
				}
			}
		}
		return out
	}
	gotA, gotB, gotC := msgsFor(orgA), msgsFor(orgB), msgsFor(orgC)
	if len(gotA) != 1 || gotA[0] != "batch for A" {
		t.Fatalf("orgA messages mismatch: %v", gotA)
	}
	if len(gotB) != 1 || gotB[0] != "batch for B" {
		t.Fatalf("orgB messages mismatch: %v", gotB)
	}
	if len(gotC) != 0 {
		t.Fatalf("orgC messages should be empty, got: %v", gotC)
	}
}
