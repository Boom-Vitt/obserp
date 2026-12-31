package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// startCRMTestPostgres gives the test its own database on the binary's shared cluster
// (shared_pg_test.go); tdb.config points the daemon's DataDir, DB URLs and settings at it.
func startCRMTestPostgres(t *testing.T) (context.Context, testDatabase, *pgxpool.Pool) {
	t.Helper()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if os.Getenv("OBSERP_PG_BIN") == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to run native CRM proofs")
	}
	if layout, err := bundle.Discover(bundleDir); err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	tdb := useTestDatabase(t)
	tdb.env = testEnv()
	tdb.env.PublicOrigin, tdb.env.AllowSignup, tdb.env.MFAOptional = "", "1", "1"
	tdb.env.TailscaleCLI, tdb.env.InboxKey = "none", ""

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	adminPool, err := pgxpool.New(ctx, tdb.adminURL)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	if _, err := adminPool.Exec(ctx, `UPDATE private.authentication_policy SET totp_required = false WHERE singleton`); err != nil {
		t.Fatalf("configure optional auth policy: %v", err)
	}

	return ctx, tdb, adminPool
}

func TestInboxMetaPostgresHTTPProof(t *testing.T) {
	ctx, tdb, adminPool := startCRMTestPostgres(t)
	orgA := uuid.NewString()
	orgB := uuid.NewString()
	ownerAID := uuid.NewString()
	adminAID := uuid.NewString()
	acctAID := uuid.NewString()
	ownerBID := uuid.NewString()
	password := "Inbox-PG-Proof-2026!"
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}

	for _, o := range []struct {
		id, name, slug string
	}{
		{orgA, "Inbox Proof Alpha", "inbox-alpha-" + orgA[:8]},
		{orgB, "Inbox Proof Beta", "inbox-beta-" + orgB[:8]},
	} {
		if _, err := adminPool.Exec(ctx, `INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, $2, $3)`, o.id, o.name, o.slug); err != nil {
			t.Fatalf("seed org %s: %v", o.name, err)
		}
	}
	for _, u := range []struct {
		id, email, orgID, role string
	}{
		{ownerAID, "owner-a@inbox.test", orgA, "owner"},
		{adminAID, "admin-a@inbox.test", orgA, "admin"},
		{acctAID, "acct-a@inbox.test", orgA, "accountant"},
		{ownerBID, "owner-b@inbox.test", orgB, "owner"},
	} {
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`, u.id, u.email, passHash); err != nil {
			t.Fatalf("seed user %s: %v", u.email, err)
		}
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO public.memberships (org_id, user_id, role)
			VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, u.orgID, u.id, u.role); err != nil {
			t.Fatalf("seed membership %s: %v", u.email, err)
		}
	}

	var igGraphCalls atomic.Int32
	var revokeIGOnFetch atomic.Bool
	var syncRound atomic.Int32
	syncRound.Store(1)
	now := time.Now().UTC().Truncate(time.Second)
	recentISO := now.Add(-10 * time.Minute).Format(time.RFC3339)

	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v24.0/200222":
			_, _ = w.Write([]byte(`{"id":"200222","name":"PG Alpha Page","instagram_business_account":{"id":"900333","username":"pg_alpha_ig"}}`))
		case r.URL.Path == "/v24.0/300333":
			_, _ = w.Write([]byte(`{"id":"300333","name":"PG Beta Page"}`))
		case r.URL.Path == "/v24.0/200222/subscribed_apps" || r.URL.Path == "/v24.0/300333/subscribed_apps":
			_, _ = w.Write([]byte(`{"success":true}`))
		case r.URL.Path == "/v24.0/200222/conversations":
			n := syncRound.Load()
			if r.URL.Query().Get("platform") == "instagram" {
				igGraphCalls.Add(1)
				if revokeIGOnFetch.Load() {
					_, _ = adminPool.Exec(ctx, `DELETE FROM public.inbox_meta_accounts WHERE account_id = '900333'`)
				}
				_, _ = w.Write([]byte(fmt.Sprintf(`{"data":[{"id":"ig_conv_pg","participants":{"data":[{"id":"ig_buyer_pg","name":"Ploy Dropped PG","username":"ploy_pg"}]},"messages":{"data":[
					{"id":"m_ig_pg_%d","message":"IG PG msg never persist","created_time":"%s","from":{"id":"ig_buyer_pg","name":"Ploy Dropped PG"}}
				]}}]}`, n, recentISO)))
				return
			}
			_, _ = w.Write([]byte(fmt.Sprintf(`{"data":[{"id":"fb_conv_pg","participants":{"data":[{"id":"psid_pg","name":"Somchai Retained PG"},{"id":"200222","name":"PG Alpha Page"}]},"messages":{"data":[
				{"id":"m_fb_pg_%d","message":"Messenger PG retained %d","created_time":"%s","from":{"id":"psid_pg","name":"Somchai Retained PG"}}
			]}}]}`, n, n, recentISO)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graphSrv.Close()

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		CookieMasterKey: testDaemonKey(72),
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

	login := func(email string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": email, "password": password,
		}, nil)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("login %s: %d %s", email, res.StatusCode, body)
		}
		cookie := findSessionCookie(res, rt.vault.Name())
		if cookie == nil {
			t.Fatalf("missing session cookie for %s", email)
		}
		return cookie
	}

	cookieOwnerA := login("owner-a@inbox.test")
	cookieAdminA := login("admin-a@inbox.test")
	cookieAcctA := login("acct-a@inbox.test")
	cookieOwnerB := login("owner-b@inbox.test")

	// 1. F1 effective access on real PostgreSQL (private.inbox_access + RBAC my_permissions).
	checkSession := func(cookie *http.Cookie, want bool) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, cookie)
		body := string(readAllClose(t, res))
		if res.StatusCode != http.StatusOK || !strings.Contains(body, fmt.Sprintf(`"inbox_access":%t`, want)) {
			t.Fatalf("/api/auth/session want inbox_access=%t, got %d %s", want, res.StatusCode, body)
		}
	}
	checkSession(cookieOwnerA, true)
	checkSession(cookieAcctA, false)
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookieAcctA); res.StatusCode != http.StatusForbidden {
		_ = readAllClose(t, res)
		t.Fatalf("accountant overview = %d, want 403", res.StatusCode)
	} else {
		_ = readAllClose(t, res)
	}

	// Admin A succeeds before crm_inbox:access revocation.
	checkSession(cookieAdminA, true)
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookieAdminA); res.StatusCode != http.StatusOK {
		_ = readAllClose(t, res)
		t.Fatalf("admin overview before revoke = %d, want 200", res.StatusCode)
	} else {
		_ = readAllClose(t, res)
	}

	// Revoke Admin A's RBAC role holding crm_inbox:access while retaining memberships.role='admin'.
	if _, err := adminPool.Exec(ctx, `DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, orgA, adminAID); err != nil {
		t.Fatalf("revoke admin user_roles: %v", err)
	}
	checkSession(cookieAdminA, false)
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v2/commercial/inbox/overview", nil},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/config", map[string]any{"verify_token": "tok_denied"}},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/authorize", map[string]any{"origin": "http://localhost:3200"}},
		{http.MethodGet, "/api/v2/commercial/inbox/meta/poll?poll_token=dummy", nil},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/complete", map[string]any{"code": "x", "state": strings.Repeat("a", 20)}},
		{http.MethodPost, "/api/v2/commercial/inbox/meta/select", map[string]any{"pick_token": "p", "page_id": "200222"}},
	} {
		res := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, tc.body, cookieAdminA)
		_ = readAllClose(t, res)
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("revoked staff %s %s = %d, want 403", tc.method, tc.path, res.StatusCode)
		}
	}

	// 2. Connect Org A (200222 + IG 900333) and Org B (300333) against real PostgreSQL.
	connectPage := func(cookie *http.Cookie, pageID string) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/meta/config", map[string]any{
			"app_id":            "1109462245209840",
			"app_secret":        "shared_pg_secret",
			"page_id":           pageID,
			"page_access_token": "tok_" + pageID,
		}, cookie)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("connect %s failed: %d %s", pageID, res.StatusCode, body)
		}
	}
	connectPage(cookieOwnerA, "200222")
	connectPage(cookieOwnerB, "300333")

	// Pre-sync IG ownership drop (retain 200222, delete 900333).
	if _, err := adminPool.Exec(ctx, `DELETE FROM public.inbox_meta_accounts WHERE account_id = '900333'`); err != nil {
		t.Fatalf("delete 900333: %v", err)
	}
	sync1 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/sync", map[string]any{}, cookieOwnerA)
	sync1Body := string(readAllClose(t, sync1))
	if sync1.StatusCode != http.StatusOK || !strings.Contains(sync1Body, `"synced":1`) || igGraphCalls.Load() != 0 {
		t.Fatalf("PG pre-revoked IG sync = (%d, %s, igCalls=%d)", sync1.StatusCode, sync1Body, igGraphCalls.Load())
	}

	// In-flight IG ownership drop during Graph fetch.
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO public.inbox_meta_accounts (account_id, org_id, connection_id)
		SELECT '900333', org_id, id FROM public.inbox_connections WHERE org_id = $1::uuid AND channel = 'meta'
		ON CONFLICT (account_id) DO NOTHING`, orgA); err != nil {
		t.Fatalf("re-insert 900333: %v", err)
	}
	syncRound.Store(2)
	revokeIGOnFetch.Store(true)
	sync2 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/sync", map[string]any{}, cookieOwnerA)
	sync2Body := string(readAllClose(t, sync2))
	if sync2.StatusCode != http.StatusOK || !strings.Contains(sync2Body, `"synced":1`) || igGraphCalls.Load() != 1 {
		t.Fatalf("PG in-flight revoked IG sync = (%d, %s, igCalls=%d)", sync2.StatusCode, sync2Body, igGraphCalls.Load())
	}

	var pgFBCount, pgIGCount, pgIGProfileCount int
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM public.inbox_messages WHERE org_id = $1::uuid AND platform_id LIKE 'm_fb_pg_%'`, orgA).Scan(&pgFBCount); err != nil {
		t.Fatal(err)
	}
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM public.inbox_messages WHERE org_id = $1::uuid AND (platform_id LIKE 'm_ig_%' OR body LIKE '%IG PG%')`, orgA).Scan(&pgIGCount); err != nil {
		t.Fatal(err)
	}
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM public.inbox_identities WHERE org_id = $1::uuid AND (conversation_id LIKE 'ig:%' OR display_name LIKE '%Ploy Dropped%')`, orgA).Scan(&pgIGProfileCount); err != nil {
		t.Fatal(err)
	}
	if pgFBCount != 2 || pgIGCount != 0 || pgIGProfileCount != 0 {
		t.Fatalf("PG sync counts mismatch: fb=%d ig=%d igProf=%d", pgFBCount, pgIGCount, pgIGProfileCount)
	}

	// 3. Multi-account webhook batches + idempotent retry + mixed rejections + keyed post-release 404 on PG.
	var keyA string
	if err := adminPool.QueryRow(ctx, `SELECT webhook_key FROM public.inbox_connections WHERE org_id = $1::uuid AND channel = 'meta'`, orgA).Scan(&keyA); err != nil || keyA == "" {
		t.Fatalf("load webhook_key A: %v %q", err, keyA)
	}

	sendWebhook := func(queryKey, entriesJSON string) int {
		t.Helper()
		payload := []byte(`{"object":"page","entry":` + entriesJSON + `}`)
		mac := hmac.New(sha256.New, []byte("shared_pg_secret"))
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
		`{"id":"200222","messaging":[{"sender":{"id":"psid_hook_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_pg_a1","text":"PG webhook A"}}]},` +
		`{"id":"300333","messaging":[{"sender":{"id":"psid_hook_b"},"recipient":{"id":"300333"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_pg_b1","text":"PG webhook B"}}]}]`

	if st := sendWebhook("", twoPageBatch); st != http.StatusOK {
		t.Fatalf("PG unkeyed two-page batch = %d, want 200", st)
	}
	if st := sendWebhook("", twoPageBatch); st != http.StatusOK {
		t.Fatalf("PG unkeyed two-page retry = %d, want 200", st)
	}

	mixedUnowned := `[` +
		`{"id":"200222","messaging":[{"sender":{"id":"psid_hook_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_pg_block_unowned","text":"blocked"}}]},` +
		`{"id":"999888","messaging":[{"sender":{"id":"psid_hook_x"},"recipient":{"id":"999888"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_pg_block_x","text":"blocked"}}]}]`
	if st := sendWebhook("", mixedUnowned); st != http.StatusNotFound {
		t.Fatalf("PG unkeyed mixed unowned batch = %d, want 404", st)
	}

	keyedMixed := `[` +
		`{"id":"200222","messaging":[{"sender":{"id":"psid_hook_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_pg_block_keyed_a","text":"blocked"}}]},` +
		`{"id":"300333","messaging":[{"sender":{"id":"psid_hook_b"},"recipient":{"id":"300333"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_pg_block_keyed_b","text":"blocked"}}]}]`
	if st := sendWebhook(keyA, keyedMixed); st != http.StatusNotFound {
		t.Fatalf("PG keyed mixed batch = %d, want 404", st)
	}

	// Simulate account 200222 release while Org A's inbox_connections.enabled remains true -> old ?key=keyA returns 404.
	if _, err := adminPool.Exec(ctx, `DELETE FROM public.inbox_meta_accounts WHERE account_id = '200222'`); err != nil {
		t.Fatalf("release 200222: %v", err)
	}
	releasedSingle := `[{"id":"200222","messaging":[{"sender":{"id":"psid_hook_a"},"recipient":{"id":"200222"},"timestamp":` + tsMillis + `,"message":{"mid":"mid_pg_released","text":"released"}}]}]`
	if st := sendWebhook(keyA, releasedSingle); st != http.StatusNotFound {
		t.Fatalf("PG keyed post-release delivery = %d, want 404", st)
	}

	var hookACount, hookBCount int
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM public.inbox_messages WHERE org_id = $1::uuid AND platform_id LIKE 'mid_pg_%'`, orgA).Scan(&hookACount); err != nil {
		t.Fatal(err)
	}
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM public.inbox_messages WHERE org_id = $1::uuid AND platform_id LIKE 'mid_pg_%'`, orgB).Scan(&hookBCount); err != nil {
		t.Fatal(err)
	}
	if hookACount != 1 || hookBCount != 1 {
		t.Fatalf("PG webhook counts mismatch (retry or blocked batch wrote): orgA=%d orgB=%d", hookACount, hookBCount)
	}

	// LINE OA on PostgreSQL: the owner connects the channel, a bad X-Line-Signature stores nothing, and a signed
	// delivery (sent twice, as LINE redelivers) makes exactly one LINE thread with a first-response timer.
	lineSecret, lineToken, wrongLineSecret := lineTestCredentials(t)
	newFakeLineServer(t, lineToken)
	cfgRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/inbox/line/config",
		map[string]string{"channel_secret": lineSecret, "access_token": lineToken}, cookieOwnerA)
	var lineCfg struct {
		Enabled     bool   `json:"enabled"`
		WebhookPath string `json:"webhook_path"`
	}
	if body := readAllClose(t, cfgRes); cfgRes.StatusCode != http.StatusOK || json.Unmarshal(body, &lineCfg) != nil || !lineCfg.Enabled {
		t.Fatalf("PG LINE config: %d %s", cfgRes.StatusCode, body)
	}
	lineBody := lineEvents(0, lineMessage(time.Now().UnixMilli(), "Upgcustomer", `{"id":"pg-line-1","type":"text","text":"สวัสดี"}`))
	postLine := func(sig string) int {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+lineCfg.WebhookPath, bytes.NewReader(lineBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Line-Signature", sig)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	lineCounts := func() (threads, messages, raw int) {
		if err := adminPool.QueryRow(ctx, `
			SELECT count(DISTINCT i.thread_id), count(m.id), (SELECT count(*) FROM public.inbox_raw_events r JOIN public.inbox_connections rc ON rc.id = r.connection_id WHERE rc.org_id = $1::uuid AND rc.channel = 'line')
			FROM public.inbox_connections c
			LEFT JOIN public.inbox_identities i ON i.connection_id = c.id
			LEFT JOIN public.inbox_messages m ON m.identity_id = i.id
			WHERE c.org_id = $1::uuid AND c.channel = 'line'`, orgA).Scan(&threads, &messages, &raw); err != nil {
			t.Fatal(err)
		}
		return
	}
	if st := postLine(lineSignature(wrongLineSecret, lineBody)); st != http.StatusUnauthorized {
		t.Fatalf("PG LINE bad signature = %d, want 401", st)
	}
	if th, msgs, raw := lineCounts(); th != 0 || msgs != 0 || raw != 0 {
		t.Fatalf("PG LINE bad signature stored threads=%d messages=%d raw=%d", th, msgs, raw)
	}
	for range 2 {
		if st := postLine(lineSignature(lineSecret, lineBody)); st != http.StatusOK {
			t.Fatalf("PG LINE signed delivery = %d", st)
		}
	}
	if th, msgs, _ := lineCounts(); th != 1 || msgs != 1 {
		t.Fatalf("PG LINE signed delivery made threads=%d messages=%d, want 1 and 1", th, msgs)
	}
	ovRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/inbox/overview", nil, cookieOwnerA)
	ovBody := readAllClose(t, ovRes)
	if ovRes.StatusCode != http.StatusOK || !strings.Contains(string(ovBody), `"platform":"line"`) || !strings.Contains(string(ovBody), `"first_response_due_at":"20`) {
		t.Fatalf("PG overview lacks the LINE thread and its timer: %d %s", ovRes.StatusCode, ovBody)
	}

	// CRM row ownership on PostgreSQL through the compat store, the crm_row_owner policies and the telesale triggers.
	crmUsers := map[string]string{}
	for _, u := range []struct{ name, role string }{{"sales-a", "sales"}, {"sales-b", "sales"}, {"tele-a", "telesale"}, {"tele-b", "telesale"}, {"crm-mgr", "crm_manager"}, {"desk", "pos_clinic_desk"}, {"buyer", "buyer"}, {"member", "member"}} {
		id := uuid.NewString()
		crmUsers[u.name] = id
		for _, stmt := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data) VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`, []any{id, u.name + "@inbox.test", passHash}},
			{`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, []any{orgA, id}},
			{`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, []any{orgA, id}},
			{`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3)`, []any{orgA, id, u.role}},
		} {
			if _, err := adminPool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
				t.Fatalf("seed %s: %v", u.name, err)
			}
		}
	}
	crm := func(user, method, path string, body any) (int, string) {
		res := doSameOriginReq(t, client, method, ts.URL, path, body, login(user+"@inbox.test"))
		return res.StatusCode, string(readAllClose(t, res))
	}
	createdID := func(code int, body string) string {
		var out struct {
			Item map[string]any `json:"item"`
		}
		if code != http.StatusCreated || json.Unmarshal([]byte(body), &out) != nil || out.Item["id"] == nil {
			t.Fatalf("PG create: %d %s", code, body)
		}
		return fmt.Sprint(out.Item["id"])
	}
	createdID(crm("sales-a", http.MethodPost, "/api/v2/commercial/deals", map[string]any{"title": "PG Deal A", "value_satang": 100, "owner_name": "A"}))
	dealB := createdID(crm("sales-b", http.MethodPost, "/api/v2/commercial/deals", map[string]any{"title": "PG Deal B", "value_satang": 200, "owner_name": "B"}))
	if _, err := adminPool.Exec(ctx, `WITH c AS (INSERT INTO public.clients (org_id, owner, name) VALUES ($1, $2, 'Buyer fixture') RETURNING id)
		INSERT INTO public.deals (org_id, client_id, owner, title) SELECT $1, id, $2, 'Buyer fixture' FROM c`, orgA, crmUsers["buyer"]); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		role, route string
		want        int
	}{
		{"buyer", "deals", 403}, {"buyer", "clients", 403},
		{"sales-a", "pos", 403}, {"desk", "pos", 200},
		{"desk", "clients", 200}, {"sales-a", "telesale", 200}, {"member", "telesale", 403}, {"tele-a", "telesale", 200},
	} {
		code, body := crm(tc.role, http.MethodGet, "/api/v2/commercial/"+tc.route, nil)
		if code != tc.want || (code == http.StatusForbidden && (strings.Contains(body, "Buyer fixture") || strings.Contains(body, `"items"`))) {
			t.Errorf("GET %s as %s: status %d, want %d and scoped response", tc.route, tc.role, code, tc.want)
		}
	}
	if code, body := crm("sales-a", http.MethodGet, "/api/v2/commercial/deals", nil); code != http.StatusOK || !strings.Contains(body, "PG Deal A") || strings.Contains(body, "PG Deal B") {
		t.Fatalf("PG sales-a deals: %d %s", code, body)
	}
	if code, body := crm("sales-a", http.MethodPatch, "/api/v2/commercial/deals", map[string]any{"id": dealB, "stage": "won"}); code != http.StatusNotFound {
		t.Fatalf("PG sales-a edited sales-b deal: %d %s", code, body)
	}
	if code, body := crm("crm-mgr", http.MethodGet, "/api/v2/commercial/deals", nil); code != http.StatusOK || !strings.Contains(body, "PG Deal A") || !strings.Contains(body, "PG Deal B") {
		t.Fatalf("PG crm-mgr deals: %d %s", code, body)
	}
	createdID(crm("sales-a", http.MethodPost, "/api/v2/commercial/clients", map[string]any{"name": "PG Client of A", "phone": "0812345678"}))
	if code, body := crm("sales-b", http.MethodGet, "/api/v2/commercial/clients", nil); code != http.StatusOK || strings.Contains(body, "PG Client of A") {
		t.Fatalf("PG sales-b clients: %d %s", code, body)
	}

	var contactID string
	if err := adminPool.QueryRow(ctx, `
		WITH c AS (INSERT INTO public.clients (org_id, name) VALUES ($1::uuid, 'PG Lead Co') RETURNING id)
		INSERT INTO public.contacts (org_id, client_id, name, phone) SELECT $1::uuid, c.id, 'PG Lead', '0811111111' FROM c RETURNING id::text`, orgA).Scan(&contactID); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	item := createdID(crm("crm-mgr", http.MethodPost, "/api/v2/commercial/telesale?view=queue", map[string]any{"contact_id": contactID, "agent_id": crmUsers["tele-a"], "priority": 10}))
	if code, body := crm("tele-a", http.MethodGet, "/api/v2/commercial/telesale?view=queue", nil); code != http.StatusOK || !strings.Contains(body, item) {
		t.Fatalf("PG tele-a queue: %d %s", code, body)
	}
	if code, body := crm("tele-b", http.MethodGet, "/api/v2/commercial/telesale?view=queue", nil); code != http.StatusOK || strings.Contains(body, item) {
		t.Fatalf("PG tele-b sees tele-a's queue: %d %s", code, body)
	}
	if code, body := crm("tele-b", http.MethodPost, "/api/v2/commercial/telesale", map[string]any{"queue_id": item, "number": "0811111111", "disposition": "no_answer"}); code != http.StatusNotFound {
		t.Fatalf("PG tele-b logged on tele-a's lead: %d %s", code, body)
	}
	callback := time.Now().UTC().Add(26 * time.Hour).Truncate(time.Second).Format(time.RFC3339)
	if code, body := crm("tele-a", http.MethodPost, "/api/v2/commercial/telesale", map[string]any{"queue_id": item, "number": "0811111111", "disposition": "callback", "callback_at": callback}); code != http.StatusCreated {
		t.Fatalf("PG tele-a callback: %d %s", code, body)
	}
	var nextCall time.Time
	var outcome, agent string
	if err := adminPool.QueryRow(ctx, `SELECT q.next_call_at, c.outcome, c.agent_id::text FROM public.telesale_queue q JOIN public.telesale_calls c ON c.queue_id = q.id WHERE q.id = $1::uuid`, item).Scan(&nextCall, &outcome, &agent); err != nil {
		t.Fatalf("PG callback rows: %v", err)
	}
	if nextCall.UTC().Format(time.RFC3339) != callback || outcome != "callback" || agent != crmUsers["tele-a"] {
		t.Fatalf("PG callback stored next=%s outcome=%s agent=%s", nextCall, outcome, agent)
	}

	// Read-only telesale (crm_inbox without edit) opens a thread. Its read marker is
	// refused by the action trigger; that must not abort the read (was HTTP 500, 25P02).
	var lineThread string
	if err := adminPool.QueryRow(ctx, `SELECT DISTINCT i.thread_id::text FROM public.inbox_identities i
		JOIN public.inbox_connections c ON c.org_id = i.org_id AND c.id = i.connection_id
		WHERE c.org_id = $1::uuid AND c.channel = 'line'`, orgA).Scan(&lineThread); err != nil {
		t.Fatalf("find LINE thread: %v", err)
	}
	threadPath := "/api/v2/commercial/inbox/thread?thread_id=" + lineThread
	reads := func(userID string) (n int) {
		if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM public.inbox_reads WHERE thread_id = $1::uuid AND user_id = $2::uuid`, lineThread, userID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if code, body := crm("tele-a", http.MethodGet, threadPath, nil); code != http.StatusOK || !strings.Contains(body, `"direction":"in"`) {
		t.Fatalf("PG telesale thread read: %d %s", code, body)
	}
	if reads(crmUsers["tele-a"]) != 0 {
		t.Fatal("read-only telesale wrote a read marker")
	}
	ownerThread := doSameOriginReq(t, client, http.MethodGet, ts.URL, threadPath, nil, cookieOwnerA)
	if body := readAllClose(t, ownerThread); ownerThread.StatusCode != http.StatusOK || reads(ownerAID) != 1 {
		t.Fatalf("PG owner thread read: %d %s", ownerThread.StatusCode, body)
	}
	crossOrg := doSameOriginReq(t, client, http.MethodGet, ts.URL, threadPath, nil, cookieOwnerB)
	if body := readAllClose(t, crossOrg); crossOrg.StatusCode != http.StatusNotFound || strings.Contains(string(body), `"messages"`) {
		t.Fatalf("PG other-org thread read: %d %s", crossOrg.StatusCode, body)
	}
	if _, err := adminPool.Exec(ctx, `UPDATE public.inbox_threads SET assigned_to = $2::uuid WHERE id = $1::uuid`, lineThread, crmUsers["tele-b"]); err != nil {
		t.Fatal(err)
	}
	if code, body := crm("tele-a", http.MethodGet, threadPath, nil); code != http.StatusNotFound || strings.Contains(body, `"messages"`) {
		t.Fatalf("PG telesale read a peer's thread: %d %s", code, body)
	}
	if code, body := crm("tele-b", http.MethodGet, threadPath, nil); code != http.StatusOK {
		t.Fatalf("PG assignee thread read: %d %s", code, body)
	}
}
