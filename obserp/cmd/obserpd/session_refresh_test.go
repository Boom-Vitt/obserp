package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/gorilla/websocket"
)

type refreshUserLookupStore struct {
	*memoryAuthStore
	lookupErr  error
	sessionErr error
}

func (s *refreshUserLookupStore) GetSession(ctx context.Context, id string) (nativeauth.SessionRecord, error) {
	if s.sessionErr != nil {
		return nativeauth.SessionRecord{}, s.sessionErr
	}
	return s.memoryAuthStore.GetSession(ctx, id)
}

func (s *refreshUserLookupStore) GetUserByID(ctx context.Context, userID string) (nativeauth.UserRecord, error) {
	if s.lookupErr != nil {
		return nativeauth.UserRecord{}, s.lookupErr
	}
	return s.memoryAuthStore.GetUserByID(ctx, userID)
}

func TestSessionRefreshUserLookupFailure(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store := &refreshUserLookupStore{memoryAuthStore: newMemoryAuthStore("")}
	user := nativeauth.UserRecord{ID: fixtureUserID, Email: fixtureEmail}
	store.AddUser(user, fixtureMembership{}, nil, nil)
	ctx := context.Background()
	notAfter := now.Add(24 * time.Hour)
	session := nativeauth.SessionRecord{ID: "refresh-test-session", UserID: user.ID, AAL: erpwire.AAL1, NotAfter: &notAfter}
	if err := store.CreateSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	svc, err := nativeauth.NewService(nativeauth.ServiceConfig{Store: store, HS256Key: testDaemonKey(12), Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	refreshToken, err := svc.IssueRefreshToken(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	vault, err := kernel.NewCookieVault(testDaemonKey(11), kernel.CookieVaultOptions{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	auth, err := newAuthHandlers(authHandlerConfig{Svc: svc, Store: store, Vault: vault, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1:13199"
	srv, err := kernel.NewServer(kernel.Config{
		AllowedHosts: []string{"127.0.0.1"},
		Now:          clock,
		Vault:        vault,
		Refresh:      auth.refreshSession,
		NativeRoutes: map[string]http.Handler{"/api/auth/session": http.HandlerFunc(auth.handleSession)},
	})
	if err != nil {
		t.Fatal(err)
	}
	value, err := vault.Seal(kernel.SessionTokens{
		AccessToken:      "old-access-token",
		RefreshToken:     refreshToken,
		UserID:           user.ID,
		SessionID:        session.ID,
		IssuedAt:         now,
		ExpiresAt:        now.Add(15 * time.Minute),
		RefreshExpiresAt: notAfter,
	}, host)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(16 * time.Minute)
	get := func(cookieValue string) *http.Response {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+"/api/auth/session", nil)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(&http.Cookie{Name: vault.Name(), Value: cookieValue})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Result()
	}

	store.lookupErr = context.DeadlineExceeded
	res := get(value)
	if res.StatusCode != http.StatusServiceUnavailable || res.Header.Get("Set-Cookie") != "" {
		t.Errorf("temporary lookup failure: status=%d, Set-Cookie present=%v, want 503 with cookie retained", res.StatusCode, res.Header.Get("Set-Cookie") != "")
	}
	if _, _, err := svc.Refresh(ctx, session.ID, user.ID, refreshToken); err != store.lookupErr {
		t.Fatalf("Refresh returned %v, want original lookup error %v", err, store.lookupErr)
	}

	store.lookupErr = nil
	res = get(value)
	fresh := findSessionCookie(res, vault.Name())
	if res.StatusCode != http.StatusOK || fresh == nil || fresh.MaxAge <= 0 {
		t.Fatalf("retry: status=%d, refreshed cookie=%v, want 200 and a live cookie", res.StatusCode, fresh != nil)
	}
	tokens, err := vault.Open(fresh.Value, host, now)
	if err != nil || tokens.RefreshToken == "" || tokens.RefreshToken == refreshToken {
		t.Fatalf("retry should rotate the refresh token, cookie open error=%v", err)
	}

	for _, which := range []string{"session", "user"} {
		t.Run("fresh_cookie_"+which+"_lookup", func(t *testing.T) {
			if which == "session" {
				store.sessionErr = context.DeadlineExceeded
			} else {
				store.lookupErr = context.DeadlineExceeded
			}
			res := get(fresh.Value)
			store.sessionErr, store.lookupErr = nil, nil
			if res.StatusCode != 503 || res.Header.Get("Set-Cookie") != "" {
				t.Fatalf("lookup failure status=%d cleared=%v", res.StatusCode, res.Header.Get("Set-Cookie") != "")
			}
		})
	}
	// A cached successful rotation cannot bypass later definitive denials.
	expectCleared := func(label string) {
		t.Helper()
		res := get(value)
		cookie := findSessionCookie(res, vault.Name())
		if res.StatusCode != http.StatusUnauthorized || cookie == nil || cookie.MaxAge >= 0 {
			t.Fatalf("%s: status=%d, cookie cleared=%v, want 401 and cleared cookie", label, res.StatusCode, cookie != nil && cookie.MaxAge < 0)
		}
	}
	store.lookupErr = fmt.Errorf("user lookup: %w", nativeauth.ErrInvalidCredentials)
	expectCleared("missing or deleted user")
	store.lookupErr = nil
	user.BannedUntil = &notAfter
	store.AddUser(user, fixtureMembership{}, nil, nil)
	expectCleared("banned user")
	user.BannedUntil = nil
	store.AddUser(user, fixtureMembership{}, nil, nil)
	if err := store.RevokeSession(ctx, session.ID, now); err != nil {
		t.Fatal(err)
	}
	expectCleared("revoked session")
}

func TestSocketAuthenticationOutcomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"identity store unavailable", erpwire.ErrAuthUnavailable, http.StatusServiceUnavailable},
		{"step up required", erpwire.ErrStepUpRequired, http.StatusForbidden},
		{"signed out", erpwire.ErrUnauthenticated, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ts := startBoundTestDaemon(t, daemonConfig{ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
				rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
					return r.Context(), erpwire.Actor{}, tc.err
				}
			}})
			req, err := http.NewRequest(http.MethodGet, ts.URL+"/ws", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", ts.URL)
			res, err := ts.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != tc.status {
				t.Errorf("got %d, want %d", res.StatusCode, tc.status)
			}
		})
	}
}

// Exercise ordinary requests at the JWT second boundary and a socket-first reconnect.
func TestSessionRefreshDirectReconnect(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"jwt_second_boundary", "expiry_during_dispatch", "sleep_during_read", "websocket_first"} {
		t.Run(mode, func(t *testing.T) {
			var clock atomic.Int64
			start := time.Date(2026, 12, 3, 9, 0, 0, 800_000_000, time.UTC)
			clock.Store(start.UnixNano())
			now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
			var delay atomic.Bool
			rt, ts := startBoundTestDaemon(t, daemonConfig{Now: now, ConfigureRoutes: func(_ *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
				overview := routes["/api/v2/erp/overview"]
				routes["/api/v2/erp/overview"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if delay.Swap(false) {
						if mode == "sleep_during_read" {
							clock.Add(int64(time.Hour))
						} else {
							clock.Add(int64(300 * time.Millisecond))
						}
					}
					overview.ServeHTTP(w, r)
				})
			}})
			res := doSameOriginReq(t, ts.Client(), http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": fixtureEmail, "password": "test-sovereign-pass-2026!"}, nil)
			res.Body.Close()
			cookie := findSessionCookie(res, rt.vault.Name())
			if cookie == nil {
				t.Fatal("missing login cookie")
			}
			if mode == "websocket_first" {
				clock.Add(int64(16 * time.Minute))
				headers := http.Header{"Origin": {ts.URL}, "Sec-Fetch-Site": {"same-origin"}, "Cookie": {cookie.Name + "=" + cookie.Value}}
				conn, r, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", headers)
				if err != nil {
					if r != nil {
						r.Body.Close()
						t.Fatalf("upgrade returned %d", r.StatusCode)
					}
					t.Fatal(err)
				}
				conn.Close()
				cookie = findSessionCookie(r, rt.vault.Name())
				if cookie == nil {
					t.Fatal("upgrade omitted rotated cookie")
				}
			} else {
				deadline := start.Truncate(time.Second).Add(15 * time.Minute)
				if mode == "expiry_during_dispatch" {
					deadline = deadline.Add(-100 * time.Millisecond)
					delay.Store(true)
				}
				if mode == "sleep_during_read" {
					deadline = start.Add(time.Minute)
					delay.Store(true)
				}
				clock.Store(deadline.UnixNano())
			}
			res = doSameOriginReq(t, ts.Client(), http.MethodGet, ts.URL, "/api/v2/erp/overview", nil, cookie)
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatalf("overview returned %d", res.StatusCode)
			}
			if mode == "sleep_during_read" && (res.Request.Response == nil || res.Request.Response.StatusCode != http.StatusTemporaryRedirect || findSessionCookie(res, rt.vault.Name()) == nil) {
				t.Fatal("read did not renew after wake")
			}
			if mode == "jwt_second_boundary" && findSessionCookie(res, rt.vault.Name()) == nil {
				t.Fatal("missing refresh at JWT expiry")
			}
		})
	}
}

// TestSessionRefreshBurstAfterAccessExpiry proves that a burst right after the 15-minute
// access token expires is served without a single 401, that it shares one refresh-token
// rotation, and that revoked, reused, offboarded, tampered, or fully expired sessions
// still fail closed with 401 and a cleared cookie.
func TestSessionRefreshBurstAfterAccessExpiry(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC).UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	advance := func(d time.Duration) { clock.Add(int64(d)) }

	rt, ts := startBoundTestDaemon(t, daemonConfig{Now: now})
	client := &http.Client{Timeout: 10 * time.Second}
	u, _ := url.Parse(ts.URL)
	binding, ok := rt.server.CanonicalHost(u.Host)
	if !ok {
		t.Fatalf("test host %q not canonical", u.Host)
	}
	vault, err := kernel.NewCookieVault(testDaemonKey(11), kernel.CookieVaultOptions{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	open := func(c *http.Cookie) kernel.SessionTokens {
		t.Helper()
		tok, err := vault.Open(c.Value, binding, now())
		if err != nil {
			t.Fatalf("open vault cookie: %v", err)
		}
		return tok
	}
	login := func(email, pass string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": email, "password": pass}, nil)
		_ = res.Body.Close()
		c := findSessionCookie(res, kernel.DefaultCookieName)
		if res.StatusCode != http.StatusOK || c == nil {
			t.Fatalf("login %s: status=%d cookie=%v", email, res.StatusCode, c != nil)
		}
		return c
	}
	// expectDenied asserts 401 plus a cleared vault cookie on the same response.
	expectDenied := func(label string, c *http.Cookie) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/erp/overview", nil, c)
		_ = res.Body.Close()
		cleared := findSessionCookie(res, kernel.DefaultCookieName)
		if res.StatusCode != http.StatusUnauthorized || cleared == nil || cleared.MaxAge >= 0 {
			t.Fatalf("%s: status=%d cleared=%v, want 401 with cleared cookie", label, res.StatusCode, cleared != nil && cleared.MaxAge < 0)
		}
	}

	c0 := login(fixtureEmail, "test-sovereign-pass-2026!")
	t0 := open(c0)
	if t0.RefreshToken == "" || !t0.RefreshExpiresAt.After(t0.ExpiresAt) {
		t.Fatalf("login cookie has no usable refresh token: exp=%v rexp=%v", t0.ExpiresAt, t0.RefreshExpiresAt)
	}
	if c0.MaxAge <= int((15 * time.Minute).Seconds()) {
		t.Fatalf("cookie Max-Age=%d dies with the access token; browser would never send it for refresh", c0.MaxAge)
	}

	// 1. Access token expires; a burst of 10 mixed API calls all carry the stale cookie.
	advance(16 * time.Minute)
	type call struct {
		method, path string
		body         any
	}
	calls := []call{
		{http.MethodGet, "/api/v2/erp/overview", nil},
		{http.MethodGet, "/api/auth/session", nil},
		{http.MethodGet, "/api/v2/finance/invoices", nil},
		{http.MethodPost, "/api/v2/commercial/clients", map[string]string{"name": "Refresh Burst Co", "email": "burst@example.test", "phone": "02-000-0000"}},
		{http.MethodPost, "/api/v2/ai/plan", map[string]any{"conversation_id": "conv-refresh", "prompt": "Check monthly VAT balance"}},
	}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		gate    = make(chan struct{})
		fresh   []*http.Cookie
		unauths int
	)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(c call) {
			defer wg.Done()
			<-gate
			res := doSameOriginReq(t, client, c.method, ts.URL, c.path, c.body, c0)
			_ = res.Body.Close()
			mu.Lock()
			defer mu.Unlock()
			if res.StatusCode == http.StatusUnauthorized {
				unauths++
			}
			if res.StatusCode/100 != 2 {
				t.Errorf("%s %s after access expiry = %d, want 2xx", c.method, c.path, res.StatusCode)
			}
			if sc := findSessionCookie(res, kernel.DefaultCookieName); sc != nil {
				fresh = append(fresh, sc)
			}
		}(calls[i%len(calls)])
	}
	close(gate)
	wg.Wait()
	if unauths != 0 {
		t.Fatalf("burst after access expiry got %d 401s, want 0", unauths)
	}
	if len(fresh) != 10 {
		t.Fatalf("burst returned %d refreshed cookies, want 10", len(fresh))
	}
	t1 := open(fresh[0])
	for _, c := range fresh[1:] {
		if open(c).RefreshToken != t1.RefreshToken {
			t.Fatal("burst forked the refresh chain: responses carry different refresh tokens")
		}
	}
	if t1.RefreshToken == t0.RefreshToken || !t1.ExpiresAt.Equal(now().Add(15*time.Minute)) {
		t.Fatalf("refresh did not rotate: same rt=%v exp=%v", t1.RefreshToken == t0.RefreshToken, t1.ExpiresAt)
	}
	c1 := fresh[0]

	// 2. The refreshed cookie works without another rotation, then rotates again later.
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/erp/overview", nil, c1)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || findSessionCookie(res, kernel.DefaultCookieName) != nil {
		t.Fatalf("fresh cookie: status=%d, unexpected Set-Cookie=%v", res.StatusCode, findSessionCookie(res, kernel.DefaultCookieName) != nil)
	}
	advance(16 * time.Minute)
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/commercial/clients", map[string]string{"name": "Second Rotation Co", "email": "second@example.test", "phone": "02-000-0001"}, c1)
	_ = res.Body.Close()
	c2 := findSessionCookie(res, kernel.DefaultCookieName)
	if res.StatusCode != http.StatusCreated || c2 == nil || open(c2).RefreshToken == t1.RefreshToken {
		t.Fatalf("second rotation: status=%d refreshed=%v", res.StatusCode, c2 != nil)
	}

	// 3. Replaying the already rotated refresh token outside the burst window is a theft
	// signal: 401 + cleared cookie, and the whole session (including c2) is revoked.
	advance(time.Minute)
	expectDenied("reused refresh token", c1)
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/erp/overview", nil, c2)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session after refresh-token reuse = %d, want 401", res.StatusCode)
	}

	// 4. Logged-out (revoked) session: the refresh token is dead too.
	c := login(fixtureEmail, "test-sovereign-pass-2026!")
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/logout", nil, c)
	_ = res.Body.Close()
	advance(16 * time.Minute)
	expectDenied("revoked session", c)

	// 5. Offboarded user (gworkspace revoker bans the user and revokes sessions).
	const (
		offUserID = "55555555-5555-4555-8555-555555555555"
		offEmail  = "offboard@creamledger.local"
		offPass   = "offboard-pass-2026!"
		offGoogle = "google-offboard-1"
	)
	passHash, err := nativeauth.HashPasswordArgon2id(offPass)
	if err != nil {
		t.Fatal(err)
	}
	memAuth := rt.authStore.(*memoryAuthStore)
	memAuth.AddUser(
		nativeauth.UserRecord{ID: offUserID, Email: offEmail, EncryptedPass: passHash},
		fixtureMembership{UserID: offUserID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Owner},
		nil,
		[]nativeauth.IdentityRecord{{ID: offGoogle, UserID: offUserID, Provider: "google", Email: offEmail, EmailVerified: true}},
	)
	c = login(offEmail, offPass)
	advance(16 * time.Minute)
	if r, err := (gwMemoryRevoker{store: memAuth}).DisableGoogleUser(context.Background(), offGoogle, now()); err != nil || !r.Disabled {
		t.Fatalf("offboard: %+v %v", r, err)
	}
	expectDenied("offboarded user", c)

	// 6. Tampered cookie.
	c = login(fixtureEmail, "test-sovereign-pass-2026!")
	tampered := *c
	tampered.Value = c.Value[:len(c.Value)-2] + "AA"
	if tampered.Value == c.Value {
		tampered.Value = c.Value[:len(c.Value)-2] + "BB"
	}
	expectDenied("tampered cookie", &tampered)

	// 7. Refresh token past the session's NotAfter.
	advance(25 * time.Hour)
	expectDenied("expired refresh token", c)
}

// proveBootstrapSurvivesAccessExpiry signs in through a loopback bootstrap URL, then proves a
// 20-request burst at +15m01s is all 200 on one shared refresh rotation and that a second
// rotation at +31m00s still serves 200.
func proveBootstrapSurvivesAccessExpiry(t *testing.T, rt *daemonRuntime, baseURL, bootstrapURL string, now func() time.Time, advance func(time.Duration)) {
	t.Helper()
	u, _ := url.Parse(baseURL)
	binding, ok := rt.server.CanonicalHost(u.Host)
	if !ok {
		t.Fatalf("host %q not canonical", u.Host)
	}
	open := func(c *http.Cookie) kernel.SessionTokens {
		t.Helper()
		tok, err := rt.vault.Open(c.Value, binding, now())
		if err != nil {
			t.Fatalf("open vault cookie: %v", err)
		}
		return tok
	}
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, _ := http.NewRequest(http.MethodGet, bootstrapURL, nil)
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_ = res.Body.Close()
	c0 := findSessionCookie(res, rt.vault.Name())
	if res.StatusCode != http.StatusSeeOther || c0 == nil {
		t.Fatalf("bootstrap: status=%d cookie=%v, want 303 with cookie", res.StatusCode, c0 != nil)
	}
	t0 := open(c0)
	if t0.RefreshToken == "" || !t0.ExpiresAt.Equal(now().Add(15*time.Minute)) || !t0.RefreshExpiresAt.After(t0.ExpiresAt) {
		t.Fatalf("bootstrap cookie: rt=%v exp=%v rexp=%v, want 15m access + refresh token", t0.RefreshToken != "", t0.ExpiresAt, t0.RefreshExpiresAt)
	}

	advance(15*time.Minute + time.Second)
	const burst = 20
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		gate  = make(chan struct{})
		codes = map[int]int{}
		fresh []*http.Cookie
	)
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			res := doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/erp/overview", nil, c0)
			_ = res.Body.Close()
			mu.Lock()
			defer mu.Unlock()
			codes[res.StatusCode]++
			if sc := findSessionCookie(res, rt.vault.Name()); sc != nil {
				fresh = append(fresh, sc)
			}
		}()
	}
	close(gate)
	wg.Wait()
	if codes[http.StatusOK] != burst || len(fresh) != burst {
		t.Fatalf("+15m01s burst: status counts=%v refreshed cookies=%d, want %d/%d 200", codes, len(fresh), burst, burst)
	}
	t1 := open(fresh[0])
	for _, c := range fresh[1:] {
		if open(c).RefreshToken != t1.RefreshToken {
			t.Fatal("burst forked the refresh chain: more than one rotation")
		}
	}
	if t1.RefreshToken == t0.RefreshToken {
		t.Fatal("burst did not rotate the refresh token")
	}

	advance(31*time.Minute - (15*time.Minute + time.Second))
	res = doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/erp/overview", nil, fresh[0])
	_ = res.Body.Close()
	c2 := findSessionCookie(res, rt.vault.Name())
	if res.StatusCode != http.StatusOK || c2 == nil || open(c2).RefreshToken == t1.RefreshToken {
		t.Fatalf("+31m00s: status=%d rotated=%v, want 200 with a second rotation", res.StatusCode, c2 != nil)
	}
}

func TestFixtureBootstrapSurvivesAccessExpiry(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC).UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	token := strings.Repeat("b", 64)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Now: now, FixtureBootstrapToken: token})
	proveBootstrapSurvivesAccessExpiry(t, rt, ts.URL, ts.URL+"/auth/fixture-bootstrap?token="+token, now, func(d time.Duration) { clock.Add(int64(d)) })
}

func TestMobileBootstrapSurvivesAccessExpiry(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC).UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	inst, err := startMobileInstanceWithConfig(t.TempDir(), daemonConfig{MobileMode: true, Now: now}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inst.Stop() }()
	proveBootstrapSurvivesAccessExpiry(t, inst.rt, inst.BaseURL(), inst.EntryURL(), now, func(d time.Duration) { clock.Add(int64(d)) })
}

// TestSessionLegacyLongCookieWithExpiredAccessToken covers vault cookies minted before the
// bootstrap fix: a 12-hour cookie around a 15-minute access JWT. /api/auth/session must not
// report authenticated with the dead JWT; it refreshes when it can, else clears the cookie.
func TestSessionLegacyLongCookieWithExpiredAccessToken(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC).UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	rt, ts := startBoundTestDaemon(t, daemonConfig{Now: now})
	client := &http.Client{Timeout: 10 * time.Second}
	u, _ := url.Parse(ts.URL)
	binding, _ := rt.server.CanonicalHost(u.Host)

	legacyCookie := func(keepRefresh bool) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": fixtureEmail, "password": "test-sovereign-pass-2026!"}, nil)
		_ = res.Body.Close()
		c := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || c == nil {
			t.Fatalf("login: status=%d", res.StatusCode)
		}
		tok, err := rt.vault.Open(c.Value, binding, now())
		if err != nil {
			t.Fatal(err)
		}
		tok.ExpiresAt = now().Add(12 * time.Hour)
		if !keepRefresh {
			tok.RefreshToken, tok.RefreshExpiresAt = "", time.Time{}
		}
		sealed, err := rt.vault.Seal(tok, binding)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: rt.vault.Name(), Value: sealed}
	}
	noRefresh, withRefresh := legacyCookie(false), legacyCookie(true)
	clock.Add(int64(16 * time.Minute))

	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, noRefresh)
	body := readAllClose(t, res)
	cleared := findSessionCookie(res, rt.vault.Name())
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), `"authenticated":false`) ||
		cleared == nil || cleared.MaxAge >= 0 || !strings.Contains(res.Header.Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("legacy cookie without refresh: status=%d body=%s Set-Cookie=%q, want 401 authenticated:false and Max-Age=0", res.StatusCode, body, res.Header.Get("Set-Cookie"))
	}

	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, withRefresh)
	body = readAllClose(t, res)
	fresh := findSessionCookie(res, rt.vault.Name())
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"authenticated":true`) || fresh == nil || fresh.MaxAge <= 0 {
		t.Fatalf("legacy cookie with refresh: status=%d body=%s, want 200 with a refreshed cookie", res.StatusCode, body)
	}
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/erp/overview", nil, fresh)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("refreshed legacy cookie on /api/v2/erp/overview = %d, want 200", res.StatusCode)
	}
}
