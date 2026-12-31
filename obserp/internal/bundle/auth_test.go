package bundle

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAuthDBURLSetsTheAuthSearchPath(t *testing.T) {
	t.Setenv("OBSERP_PG_PORT", "54329")
	got := authDBURL()
	if !strings.Contains(got, "options=-csearch_path%3Dauth%2Cpublic") {
		t.Fatal(got)
	}
	if strings.Contains(localDBURL(), "search_path") {
		t.Fatal(localDBURL())
	}
}

func TestAuthBootstrapCreatesThePostgresRole(t *testing.T) {
	sql := strings.Join(authBootstrapSQL(), "\n")
	if !strings.Contains(sql, "create extension if not exists pgcrypto") {
		t.Fatal("pgcrypto missing")
	}
	if !strings.Contains(sql, "create schema if not exists auth") {
		t.Fatal("auth schema missing")
	}
	if !strings.Contains(sql, "create role postgres nologin") {
		t.Fatal("postgres role missing")
	}
}

func TestMintRoleJWTSignsTheRole(t *testing.T) {
	token, err := mintRoleJWT("test-secret", "anon")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[2] == "" {
		t.Fatalf("token = %s", token)
	}
	if strings.Contains(token, "service_role") {
		t.Fatal("anon token must not carry the service role")
	}
}

func TestEnsureLocalKeysStayOnDisk(t *testing.T) {
	dir := t.TempDir()
	first, err := ensureLocalKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.anon == "" || first.service == "" || first.secret == "" {
		t.Fatal("missing key material")
	}
	if first.anon == first.service {
		t.Fatal("anon and service tokens must differ")
	}
	info, err := os.Stat(filepath.Join(dir, "service.key"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("service key mode = %o", info.Mode().Perm())
	}
	second, err := ensureLocalKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second.secret != first.secret || second.anon != first.anon {
		t.Fatal("a second launch must keep the same local keys")
	}
}

func TestEnsureLocalKeysDifferPerDataDirectory(t *testing.T) {
	first, err := ensureLocalKeys(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second, err := ensureLocalKeys(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if first.secret == second.secret || len(first.secret) != 64 {
		t.Fatal("each install must get its own 32-byte jwt secret")
	}
}

func TestLocalServicesUseAuthenticatedPrivateDatabaseRoles(t *testing.T) {
	t.Setenv("OBSERP_PG_PORT", "54329")
	isolatedPorts(t)
	credentials, err := loadDBCredentials(filepath.Join(t.TempDir(), "pg"), true)
	if err != nil {
		t.Fatal(err)
	}
	rememberCredentials(pgAddr(), credentials)
	secret := "install-specific-secret"
	groups := [][]string{
		authProcessEnv("/opt/boombignose/migrations", secret),
		postgrestProcessEnv(secret),
	}
	if !slices.Contains(groups[1], "PGRST_DB_SCHEMAS=public") {
		t.Fatal("REST must expose only application tables; storage uses its own API")
	}
	for _, env := range groups {
		text := strings.Join(env, "\n")
		if strings.Contains(text, "0.0.0.0") || strings.Contains(strings.ToLower(text), "password") {
			t.Fatal("service environment violated the private endpoint policy")
		}
		for _, line := range env {
			equals := strings.Index(line, "=")
			raw := line[equals+1:]
			if !strings.Contains(raw, "://") {
				continue
			}
			parsed, err := url.Parse(raw)
			if err != nil {
				t.Fatal("invalid service connection URL")
			}
			if parsed.Scheme == "pg-functions" {
				if raw != "pg-functions://postgres/public/installation_before_user_created" {
					t.Fatal("unexpected database hook")
				}
				continue
			}
			if parsed.Scheme == "postgres" {
				password, set := parsed.User.Password()
				if !set || password == "" || parsed.User.Username() == "boombignose" {
					t.Fatal("service database connection is not an authenticated non-superuser role")
				}
			}
			if parsed.Hostname() != "" && parsed.Hostname() != "127.0.0.1" {
				t.Fatalf("url host = %s", parsed.Hostname())
			}
		}
	}
	auth := strings.Join(groups[0], "\n")
	if !strings.Contains(auth, "GOTRUE_API_HOST=127.0.0.1") || !strings.Contains(auth, "GOTRUE_JWT_SECRET="+secret) || !strings.Contains(auth, "GOTRUE_SITE_URL=http://127.0.0.1:3100") {
		t.Fatal("explicit Auth process configuration missing")
	}
	if !strings.Contains(auth, "GOTRUE_RATE_LIMIT_HEADER=X-BBN-Client-IP") {
		t.Fatal("Auth limiter identity must be configured")
	}
	rest := strings.Join(groups[1], "\n")
	if !strings.Contains(rest, "PGRST_SERVER_HOST=127.0.0.1") || !strings.Contains(rest, "PGRST_JWT_SECRET="+secret) {
		t.Fatal("explicit PostgREST process configuration missing")
	}
	if localAPIListenAddr() != "127.0.0.1:"+apiPort() {
		t.Fatal(localAPIListenAddr())
	}
}

func TestAuthProxyRebuildsClientIdentity(t *testing.T) {
	token, err := nativeAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, peer, proof, want string }{
		{"untrusted direct client", "198.51.100.7:1234", token, "198.51.100.7"},
		{"loopback caller without proof", "127.0.0.1:1234", "caller-value", "127.0.0.1"},
		{"authenticated Next hop", "127.0.0.1:1234", token, "203.0.113.8"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got http.Header
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone(); w.WriteHeader(204) }))
			defer upstream.Close()
			u, _ := url.Parse(upstream.URL)
			r := httptest.NewRequest("GET", "http://launcher/auth/v1/health", nil)
			r.RemoteAddr = test.peer
			for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "CF-Connecting-IP", "True-Client-IP"} {
				r.Header.Set(name, "caller-value")
			}
			r.Header.Set(clientIPHeader, "203.0.113.8")
			r.Header.Set(proxyTokenHeader, test.proof)
			rec := httptest.NewRecorder()
			newPrefixProxy("/auth/v1", u).ServeHTTP(rec, r)
			if rec.Code != 204 || got.Get(clientIPHeader) != test.want || got.Get("X-Forwarded-For") != test.want {
				t.Fatal("server identity missing or incorrect")
			}
			for _, name := range []string{"Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "CF-Connecting-IP", "True-Client-IP", proxyTokenHeader} {
				if got.Get(name) != "" {
					t.Errorf("caller header %s survived", name)
				}
			}
		})
	}
}

func TestERPCommandEnablesFixedNativeAuthIngress(t *testing.T) {
	layout := Layout{Node: "/bundle/node", Server: "/bundle with spaces/erp/server.js"}
	cmd, err := ERPCommand(layout, "http://127.0.0.1:3100", []string{"OBSERP_NATIVE=1", "NODE_OPTIONS=untrusted", "OBSERP_AUTH_PROXY_TOKEN=caller-value", "OBSERP_AUTH_TRUST_PROXY=loopback"})
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Join(cmd.Env, "\n")
	if !strings.Contains(env, `NODE_OPTIONS=--require="/bundle with spaces/erp/packaging/native-auth-ingress.cjs"`) || !strings.Contains(env, "OBSERP_AUTH_TRUST_PROXY=loopback") {
		t.Fatal("fixed bundled ingress or explicit proxy mode missing")
	}
	if strings.Contains(env, "untrusted") || strings.Contains(env, "caller-value") {
		t.Fatal("untrusted parent runtime options or credential survived")
	}
	token, err := nativeAuthToken()
	if err != nil || !strings.Contains(env, "OBSERP_AUTH_PROXY_TOKEN="+token) {
		t.Fatal("Next and gateway must share their generated process credential")
	}
}

func TestAuthPasswordThrottleRegression(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(400) }))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	proxy := newPrefixProxy("/auth/v1", u)
	for attempt := 1; attempt <= 6; attempt++ {
		r := httptest.NewRequest("POST", "http://launcher/auth/v1/token?grant_type=password", strings.NewReader(`{"email":"synthetic@example.invalid","password":"incorrect"}`))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "198.51.100.1:1234"
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, r)
		if attempt == 6 && w.Code != 429 {
			t.Fatalf("sixth failed password request: got %d, want 429 before verification", w.Code)
		}
	}
}

func TestPasswordLoginAccountIPAndSuccess(t *testing.T) {
	calls := 0
	proxy := limitPasswordLogins(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Test-Success") == "1" {
			w.WriteHeader(200)
		} else {
			w.WriteHeader(400)
		}
	}))
	login := func(account, ip string, success bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://launcher/auth/v1/token?grant_type=password", strings.NewReader(`{"email":`+strconv.Quote(account)+`,"password":"synthetic"}`))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = ip + ":1234"
		if success {
			r.Header.Set("Test-Success", "1")
		}
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, r)
		return w
	}
	for i := 0; i < 5; i++ {
		if login("actor@example.invalid", fmt.Sprintf("198.51.100.%d", i+1), false).Code != 400 {
			t.Fatal("early account block")
		}
	}
	before := calls
	blocked := login(" ACTOR@example.invalid ", "198.51.100.9", true)
	if blocked.Code != 429 || blocked.Header().Get("Retry-After") == "" || calls != before {
		t.Fatal("account lockout must happen before verification")
	}
	for i := 0; i < 50; i++ {
		if login(fmt.Sprintf("ip-%d@example.invalid", i), "198.51.100.50", false).Code != 400 {
			t.Fatal("early IP block")
		}
	}
	before = calls
	if login("ip-next@example.invalid", "198.51.100.50", false).Code != 429 || calls != before {
		t.Fatal("IP lockout must happen before verification")
	}
	for i := 0; i < 4; i++ {
		login("reset@example.invalid", "198.51.100.60", false)
	}
	if login("reset@example.invalid", "198.51.100.60", true).Code != 200 {
		t.Fatal("login should succeed before lockout")
	}
	for i := 0; i < 5; i++ {
		if login("reset@example.invalid", "198.51.100.60", false).Code != 400 {
			t.Fatal("success must reset failures")
		}
	}
	for i := 0; i < 49; i++ {
		login(fmt.Sprintf("ip-reset-%d@example.invalid", i), "198.51.100.70", false)
	}
	if login("ip-reset-success@example.invalid", "198.51.100.70", true).Code != 200 {
		t.Fatal("IP limit blocked before its threshold")
	}
	if login("ip-last@example.invalid", "198.51.100.70", false).Code != 400 {
		t.Fatal("last failure before IP threshold was blocked")
	}
	if login("ip-blocked@example.invalid", "198.51.100.70", true).Code != 429 {
		t.Fatal("success on another account must not clear shared IP failures")
	}
}

func TestPasswordLimiterReservationsExpiryAndCapacity(t *testing.T) {
	now := time.Now()
	l := NewPasswordLimiter(func() time.Time { return now })
	var pending []func(int)
	for i := 0; i < accountFailureLimit; i++ {
		finish, retry, _ := l.Begin("actor", "198.51.100.1")
		if retry != 0 {
			t.Fatal("early block")
		}
		pending = append(pending, finish)
	}
	if _, retry, _ := l.Begin("actor", "198.51.100.2"); retry == 0 {
		t.Fatal("parallel attempts bypassed limit")
	}
	for _, finish := range pending {
		finish(400)
	}
	now = now.Add(loginWindow)
	finish, retry, _ := l.Begin("actor", "198.51.100.1")
	if retry != 0 {
		t.Fatal("window did not expire")
	}
	finish(502)
	if len(l.buckets) != 0 {
		t.Fatal("upstream outages must not count as password failures")
	}
	for i := 0; i < maxLoginBuckets; i++ {
		l.buckets[sha256.Sum256([]byte(strconv.Itoa(i)))] = &loginBucket{failures: 1, expires: now.Add(loginWindow)}
	}
	if _, retry, _ := l.Begin("new", "198.51.100.3"); retry == 0 || len(l.buckets) != maxLoginBuckets {
		t.Fatal("capacity must fail closed without evicting lockouts")
	}
	now = now.Add(loginWindow)
	finish, retry, _ = l.Begin("new", "198.51.100.3")
	if retry != 0 {
		t.Fatal("expired capacity was not reclaimed")
	}
	finish(200)
}

func TestPasswordLimiterPendingWindow(t *testing.T) {
	for _, lateStatus := range []int{200, 401, 503} {
		t.Run(strconv.Itoa(lateStatus), func(t *testing.T) {
			now := time.Unix(1000, 0)
			l := NewPasswordLimiter(func() time.Time { return now })
			begin := func() func(int) {
				t.Helper()
				finish, retry, _ := l.Begin("dummy", "192.0.2.1")
				if retry != 0 {
					t.Fatalf("unexpected cooldown %s", retry)
				}
				return finish
			}
			old := begin()
			now = now.Add(loginWindow)
			begin()(401)
			old(lateStatus)
			for range accountFailureLimit - 1 {
				begin()(401)
			}
			_, retry, scopes := l.Begin("dummy", "192.0.2.1")
			if retry != loginWindow || strings.Join(scopes, ",") != "account" {
				t.Fatalf("new window lost failures, retry=%s scopes=%v", retry, scopes)
			}
			for i := range ipFailureLimit - accountFailureLimit {
				finish, retry, _ := l.Begin(strconv.Itoa(i), "192.0.2.1")
				if retry != 0 {
					t.Fatal("old failure counted against the new IP window")
				}
				finish(401)
			}
			_, retry, scopes = l.Begin("other", "192.0.2.1")
			if retry != loginWindow || strings.Join(scopes, ",") != "ip" {
				t.Fatalf("new IP window lost failures, retry=%s scopes=%v", retry, scopes)
			}
		})
	}
}

func TestPasswordLoginUsesGoTrueCredentialParsing(t *testing.T) {
	for _, test := range []struct{ name, body, contentType string }{
		{"JSON credentials with a form content type", `{"email":"same@example.invalid"}`, "application/x-www-form-urlencoded"},
		{"phone spaces normalize like GoTrue", `{"phone":"+66 81 234 5678"}`, "application/json"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			proxy := limitPasswordLogins(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(103)
				w.WriteHeader(400)
			}))
			for i := 0; i < 6; i++ {
				body := test.body
				if i == 5 && test.name == "phone spaces normalize like GoTrue" {
					body = `{"phone":"66812345678"}`
				}
				r := httptest.NewRequest("POST", "http://launcher/auth/v1/token?grant_type=password&email="+strconv.Itoa(i), strings.NewReader(body))
				r.Header.Set("Content-Type", test.contentType)
				r.RemoteAddr = "198.51.100.1:1234"
				w := httptest.NewRecorder()
				proxy.ServeHTTP(w, r)
				if i == 5 && w.Code != 429 {
					t.Fatal("equivalent provider account bypassed limiter")
				}
			}
			if calls != 5 {
				t.Fatal("lockout must precede verification, including informational responses")
			}
		})
	}
}

// Started only by Vitest to test the actual Next -> Go hop without a database.
func TestNativeAuthProxyFixture(t *testing.T) {
	if os.Getenv("BBN_AUTH_PROXY_FIXTURE") != "1" {
		t.Skip("synthetic gateway integration fixture")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if body.Password == "correct" {
			_, _ = io.WriteString(w, `{"access_token":"synthetic-session"}`)
			return
		}
		w.WriteHeader(400)
		_, _ = io.WriteString(w, `{"error":"upstream diagnostic"}`)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	done := make(chan struct{})
	proxy := newPrefixProxy("/auth/v1", u)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_fixture/stop" {
			close(done)
			w.WriteHeader(204)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer gateway.Close()
	token, err := nativeAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("BBN_AUTH_FIXTURE %s %s\n", gateway.URL, token)
	select {
	case <-done:
	case <-time.After(90 * time.Second):
		t.Fatal("fixture was not stopped")
	}
}

func TestCopiedProcessEnvDropsSecrets(t *testing.T) {
	t.Setenv("HOME", "/tmp/obserp-home")
	t.Setenv("PGPASSWORD", "default-password")
	t.Setenv("DATABASE_URL", "postgres://boombignose:default-password@0.0.0.0/boombignose")
	t.Setenv("GOTRUE_JWT_SECRET", "compiled-secret")
	got := strings.Join(copiedProcessEnv(), "\n")
	if !strings.Contains(got, "HOME=/tmp/obserp-home") {
		t.Fatal(got)
	}
	for _, forbidden := range []string{"PGPASSWORD", "DATABASE_URL", "default-password", "compiled-secret", "0.0.0.0"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("copied env contains %s: %s", forbidden, got)
		}
	}
}

func TestWithLocalKeysReplacesThePlaceholder(t *testing.T) {
	t.Setenv("OBSERP_API_PORT", "")
	dir := t.TempDir()
	keys, err := ensureLocalKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	parent := []string{
		"PATH=/usr/bin",
		"NEXT_PUBLIC_SUPABASE_ANON_KEY=local-anon-not-a-secret",
	}
	got := strings.Join(withLocalKeys(parent, dir), "\n")
	if strings.Contains(got, "local-anon-not-a-secret") || !strings.Contains(got, "PATH=/usr/bin") {
		t.Fatalf("env = %s", got)
	}
	if !strings.Contains(got, "NEXT_PUBLIC_SUPABASE_ANON_KEY="+keys.anon) {
		t.Fatal("anon key was not installed")
	}
	if !strings.Contains(got, "http://127.0.0.1:54321") {
		t.Fatal("local api url missing")
	}
}

func TestPrefixProxyStripsTheAuthPrefix(t *testing.T) {
	var got string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := newPrefixProxy("/auth/v1", u)
	req := httptest.NewRequest(http.MethodGet, "http://launcher/auth/v1/health", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got != "/health" {
		t.Fatalf("upstream path = %s", got)
	}
}

func TestPrefixProxyKeepsQueryAndBodyAndReportsOnlyThePeer(t *testing.T) {
	var path, query, host, forwarded, body string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, query, host, forwarded, body = r.URL.Path, r.URL.RawQuery, r.Host, r.Header.Get("X-Forwarded-For"), string(raw)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://launcher/rest/v1/deals?select=id&order=name.asc", strings.NewReader(`{"a":1}`))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("X-Forwarded-For", "203.0.113.9") // a client-supplied value must not be trusted
	rec := httptest.NewRecorder()
	newPrefixProxy("/rest/v1", u).ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || path != "/deals" || query != "select=id&order=name.asc" || host != u.Host || forwarded != "127.0.0.1" || body != `{"a":1}` {
		t.Fatalf("code=%d path=%q query=%q host=%q xff=%q body=%q", rec.Code, path, query, host, forwarded, body)
	}
}

func TestPrefixProxyAnswersBadGatewayWhenTheUpstreamIsDown(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	u, err := url.Parse(down.URL)
	if err != nil {
		t.Fatal(err)
	}
	down.Close()
	rec := httptest.NewRecorder()
	newPrefixProxy("/auth/v1", u).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://launcher/auth/v1/health", nil))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "local api unavailable") {
		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestNativeAPIGuardRejectsBrowserAndNonLoopbackRequests(t *testing.T) {
	calls := 0
	handler := nativeAPIRequestGuard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(204) }))
	for _, test := range []struct {
		peer, host, header, value string
		want                      int
	}{
		{"127.0.0.1:1234", "127.0.0.1:54321", "", "", 204},
		{"[::1]:1234", "localhost:54321", "", "", 204},
		{"198.51.100.1:1234", "localhost", "", "", 403},
		{"127.0.0.1:1234", "untrusted.example", "", "", 403},
		{"127.0.0.1:1234", "localhost", "Origin", "https://untrusted.example", 403},
		{"127.0.0.1:1234", "localhost", "Origin", "null", 403},
		{"127.0.0.1:1234", "localhost", "Sec-Fetch-Site", "cross-site", 403},
		{"127.0.0.1:1234", "localhost", "Sec-Fetch-Mode", "cors", 204},
		{"127.0.0.1:1234", "localhost", "Referer", "https://untrusted.example/", 403},
	} {
		r := httptest.NewRequest("POST", "http://localhost/rest/v1/fixture", strings.NewReader(`{}`))
		r.RemoteAddr, r.Host = test.peer, test.host
		if test.header != "" {
			r.Header.Set(test.header, test.value)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != test.want {
			t.Fatalf("guard status %d, want %d", w.Code, test.want)
		}
	}
	if calls != 3 {
		t.Fatal("a forbidden request reached upstream")
	}
}
