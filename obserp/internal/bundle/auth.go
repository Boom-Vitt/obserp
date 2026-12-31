package bundle

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/launch"
)

const (
	localAPIPort         = "54321"
	localAuthPort        = "54323"
	localRESTPort        = "54324"
	clientIPHeader       = "X-BBN-Client-IP"
	proxyTokenHeader     = "X-BBN-Proxy-Token"
	webAuthnOriginHeader = "X-BBN-WebAuthn-Origin"
)

// Shared only with the child Next process; never an inherited/client credential.
var nativeAuthToken = sync.OnceValues(func() (string, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
})

// EnsureAuth initializes the real Auth schema before applying ERP migrations,
// then starts PostgREST and the loopback gateway. No synthetic Auth fallback.
func EnsureAuth(ctx context.Context, layout Layout, dataDir string) error {
	if layout.Auth == "" || layout.PostgREST == "" {
		return errors.New("native Auth or PostgREST runtime missing; install the complete runtime bundle")
	}
	keys, err := prepareAuthSchema(ctx, layout, dataDir)
	if err != nil {
		return err
	}
	if err := startPostgREST(ctx, layout, dataDir, keys.secret); err != nil {
		return err
	}
	return startLocalAPI(ctx)
}

func prepareAuthSchema(ctx context.Context, layout Layout, dataDir string) (localKeys, error) {
	keys, err := ensureLocalKeys(dataDir)
	if err != nil {
		return localKeys{}, err
	}
	for _, stmt := range authBootstrapSQL() {
		if _, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", stmt); err != nil {
			return localKeys{}, fmt.Errorf("auth bootstrap: %w", err)
		}
	}
	if err := provisionServiceRoles(ctx); err != nil {
		return localKeys{}, err
	}
	if err := startAuthServer(ctx, layout, dataDir, keys.secret); err != nil {
		return localKeys{}, err
	}
	if err := applyMigrations(ctx, layout, pgAddr(), nil); err != nil {
		return localKeys{}, err
	}
	if _, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose",
		"grant anon, authenticated, service_role to boombignose_rest"); err != nil {
		return localKeys{}, err
	}
	return keys, nil
}

type localKeys struct {
	secret  string
	anon    string
	service string
}

func ensureLocalKeys(dataDir string) (localKeys, error) {
	secret, secretErr := privateRead(filepath.Join(dataDir, "jwt.secret"))
	anon, anonErr := privateRead(filepath.Join(dataDir, "anon.key"))
	service, serviceErr := privateRead(filepath.Join(dataDir, "service.key"))
	if secretErr == nil && anonErr == nil && serviceErr == nil {
		if err := ensureInboxWorkerKey(dataDir, strings.TrimSpace(string(secret))); err != nil {
			return localKeys{}, err
		}
		return localKeys{
			secret:  strings.TrimSpace(string(secret)),
			anon:    strings.TrimSpace(string(anon)),
			service: strings.TrimSpace(string(service)),
		}, nil
	}
	if !os.IsNotExist(secretErr) || !os.IsNotExist(anonErr) || !os.IsNotExist(serviceErr) {
		return localKeys{}, errors.New("local signing keys are incomplete or not private; restore the complete key set instead of rotating it")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return localKeys{}, err
	}
	keys := localKeys{secret: hex.EncodeToString(buf)}
	var err error
	keys.anon, err = mintRoleJWT(keys.secret, "anon")
	if err != nil {
		return localKeys{}, err
	}
	keys.service, err = mintRoleJWT(keys.secret, "service_role")
	if err != nil {
		return localKeys{}, err
	}
	if err := writeDataFile(dataDir, "jwt.secret", []byte(keys.secret+"\n")); err != nil {
		return localKeys{}, err
	}
	if err := writeDataFile(dataDir, "anon.key", []byte(keys.anon+"\n")); err != nil {
		return localKeys{}, err
	}
	if err := writeDataFile(dataDir, "service.key", []byte(keys.service+"\n")); err != nil {
		return localKeys{}, err
	}
	if err := ensureInboxWorkerKey(dataDir, keys.secret); err != nil {
		return localKeys{}, err
	}
	return keys, nil
}

// A private application command credential; never an API/AI user's database key.
func ensureInboxWorkerKey(dataDir, secret string) error {
	file := filepath.Join(dataDir, "inbox-worker.key")
	if _, err := privateRead(file); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return errors.New("private inbox command credential is unavailable")
	}
	token, err := mintRoleJWT(secret, "bbn_inbox_worker")
	if err != nil {
		return err
	}
	return writeDataFile(dataDir, "inbox-worker.key", []byte(token+"\n"))
}

func mintRoleJWT(secret, role string) (string, error) {
	if strings.TrimSpace(secret) == "" || strings.TrimSpace(role) == "" {
		return "", errors.New("jwt secret and role are required")
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	now := time.Now().Unix()
	payload := fmt.Sprintf(`{"role":%q,"iss":"supabase","iat":%d,"exp":%d}`, role, now, now+10*365*24*3600)
	body := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(header + "." + body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return header + "." + body + "." + sig, nil
}

// authBootstrapSQL prepares a cluster whose only superuser is boombignose.
// Auth migrations grant to the role named postgres, which initdb does not create.
func authBootstrapSQL() []string {
	return []string{
		"create extension if not exists pgcrypto",
		"create schema if not exists auth",
		"do $$ begin create role postgres nologin; exception when duplicate_object then null; end $$",
	}
}

func authProcessEnv(migrations, secret string) []string {
	cfg, _ := ValidateConfig(localERPOrigin())
	return authProcessEnvFor(migrations, secret, cfg, cfg.AppOrigin(), cfg.AuthPort)
}

func authProcessEnvFor(migrations, secret string, cfg RuntimeConfig, origin, port string) []string {
	external := origin + "/auth/local"
	disableSignup := "true"
	if cfg.SignupAllowed() {
		disableSignup = "false"
	}
	env := []string{
		"GOTRUE_DB_DRIVER=postgres",
		"GOTRUE_DB_DATABASE_URL=" + authDBURL(),
		"DATABASE_URL=" + authDBURL(),
		"GOTRUE_DB_MIGRATIONS_PATH=" + migrations,
		"GOTRUE_JWT_SECRET=" + secret,
		"GOTRUE_JWT_EXP=3600",
		"GOTRUE_API_HOST=127.0.0.1",
		"GOTRUE_API_PORT=" + port,
		"API_EXTERNAL_URL=" + external,
		"GOTRUE_API_EXTERNAL_URL=" + external,
		"GOTRUE_API_API_EXTERNAL_URL=" + external,
		"GOTRUE_SITE_URL=" + origin,
		"GOTRUE_URI_ALLOW_LIST=" + origin + "/auth/confirm",
		"GOTRUE_DISABLE_SIGNUP=" + disableSignup,
		"GOTRUE_HOOK_BEFORE_USER_CREATED_ENABLED=true",
		"GOTRUE_HOOK_BEFORE_USER_CREATED_URI=pg-functions://postgres/public/installation_before_user_created",
		"GOTRUE_JWT_DEFAULT_GROUP_NAME=authenticated",
		"GOTRUE_JWT_AUD=authenticated",
		"GOTRUE_MAILER_AUTOCONFIRM=true",
		"GOTRUE_EXTERNAL_EMAIL_ENABLED=true",
		// Passkeys as a second factor. Both spellings: the server's documentation and its
		// command-line tooling name this setting differently.
		"GOTRUE_MFA_WEB_AUTHN_ENROLL_ENABLED=true",
		"GOTRUE_MFA_WEB_AUTHN_VERIFY_ENABLED=true",
		"GOTRUE_MFA_WEBAUTHN_ENROLL_ENABLED=true",
		"GOTRUE_MFA_WEBAUTHN_VERIFY_ENABLED=true",
		"GOTRUE_MFA_RECOVERY_CODES_ENROLL_ENABLED=true",
		"GOTRUE_MFA_RECOVERY_CODES_VERIFY_ENABLED=true",
		"GOTRUE_RATE_LIMIT_HEADER=" + clientIPHeader,
	}
	env = append(env, webAuthnRelyingParty(origin)...)
	return append(env, googleProviderEnv(os.Getenv("OBSERP_GOOGLE_CLIENT_ID"), os.Getenv("OBSERP_GOOGLE_CLIENT_SECRET"), external)...)
}

// googleProviderEnv turns the operator's own Google OAuth client into auth
// server settings. Both values come from the launcher's environment only; the
// secret goes to the auth process and nowhere else. Google sends the browser
// back to <external>/callback, which the app relays to the auth server.
func googleProviderEnv(clientID, secret, external string) []string {
	clientID, secret = strings.TrimSpace(clientID), strings.TrimSpace(secret)
	if clientID == "" || secret == "" {
		return nil
	}
	return []string{
		"GOTRUE_EXTERNAL_GOOGLE_ENABLED=true",
		"GOTRUE_EXTERNAL_GOOGLE_CLIENT_ID=" + clientID,
		"GOTRUE_EXTERNAL_GOOGLE_SECRET=" + secret,
		"GOTRUE_EXTERNAL_GOOGLE_REDIRECT_URI=" + external + "/callback",
	}
}

// webAuthnRelyingParty names this installation as the passkey relying party.
// A relying party must be a secure DNS origin; numeric addresses are refused.
func webAuthnRelyingParty(origin string) []string {
	host, normal := webAuthnOrigin(origin)
	if host == "" {
		return nil
	}
	return []string{
		// Passkey sign-in (a first step, aal1) shares this relying party with the second-factor passkeys.
		"GOTRUE_PASSKEY_ENABLED=true",
		"GOTRUE_WEBAUTHN_RP_ID=" + host,
		"GOTRUE_WEBAUTHN_RP_DISPLAY_NAME=obserp",
		"GOTRUE_WEBAUTHN_RP_ORIGINS=" + normal,
	}
}

func webAuthnOrigin(origin string) (string, string) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && strings.EqualFold(u.Hostname(), "localhost"))) {
		return "", ""
	}
	// Browsers report a lower-case host and omit the scheme's default port.
	host := strings.ToLower(u.Hostname())
	normal := u.Scheme + "://" + host
	if port := u.Port(); port != "" && !(u.Scheme == "https" && port == "443") && !(u.Scheme == "http" && port == "80") {
		normal += ":" + port
	}
	return host, normal
}

func postgrestProcessEnv(secret string) []string {
	return []string{
		"PGRST_DB_URI=" + localDBURL(),
		"PGRST_DB_SCHEMAS=public",
		"PGRST_DB_ANON_ROLE=anon",
		"PGRST_JWT_SECRET=" + secret,
		"PGRST_SERVER_HOST=127.0.0.1",
		"PGRST_SERVER_PORT=" + restPort(),
	}
}

func localAPIListenAddr() string {
	return net.JoinHostPort("127.0.0.1", apiPort())
}

func startAuthServer(ctx context.Context, layout Layout, dataDir, secret string) error {
	cfg, err := ValidateConfig(localERPOrigin())
	if err != nil {
		return err
	}
	stopPrimary, err := startAuthInstance(ctx, layout, dataDir, secret, cfg, cfg.AppOrigin(), cfg.AuthPort, "auth")
	if err != nil {
		return err
	}
	// The pinned Auth server has one RP per process; keep existing HTTPS credentials usable.
	if cfg.NeedsLocalAuth() {
		if _, err := startAuthInstance(ctx, layout, dataDir, secret, cfg, cfg.ERPOrigin, cfg.LocalAuthPort, "auth-local"); err != nil {
			stopPrimary()
			return err
		}
	}
	return nil
}

func startAuthInstance(ctx context.Context, layout Layout, dataDir, secret string, cfg RuntimeConfig, origin, port, name string) (func(), error) {
	migrations := filepath.Join(filepath.Dir(layout.Auth), "migrations")
	if _, err := os.Stat(migrations); err != nil {
		return nil, fmt.Errorf("auth migrations: %w", err)
	}
	cmd := Command{
		Name: layout.Auth,
		Dir:  filepath.Dir(layout.Auth),
		Env:  authProcessEnvFor(migrations, secret, cfg, origin, port),
	}
	cmd.Env = append(cmd.Env, copiedProcessEnv()...)
	exited, stop, err := startLogged(ctx, cmd, dataDir, name+".log", name+".pid")
	if err != nil {
		return nil, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var reason string
	err = launch.WaitUntil(waitCtx, 500*time.Millisecond, func() bool {
		ok, why := authReadyAt(waitCtx, port)
		reason = why
		return ok
	}, exited)
	if err != nil {
		stop()
		return nil, fmt.Errorf("%s did not become ready: %s (inspect its private log locally)", name, reason)
	}
	return stop, nil
}

func authReadyAt(ctx context.Context, port string) (bool, string) {
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probe, http.MethodGet, "http://127.0.0.1:"+port+"/health", nil)
	if err != nil {
		return false, err.Error()
	}
	client := http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, "health: " + err.Error()
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("health status %d", resp.StatusCode)
	}
	return true, ""
}

func startPostgREST(ctx context.Context, layout Layout, dataDir, secret string) error {
	cmd := Command{
		Name: layout.PostgREST,
		Dir:  filepath.Dir(layout.PostgREST),
		Env:  postgrestProcessEnv(secret),
	}
	cmd.Env = append(cmd.Env, copiedProcessEnv()...)
	exited, stop, err := startLogged(ctx, cmd, dataDir, "postgrest.log", "postgrest.pid")
	if err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = launch.WaitUntil(waitCtx, 200*time.Millisecond, func() bool {
		ok, _ := launch.Listening("http://127.0.0.1:" + restPort())
		return ok
	}, exited)
	if err != nil {
		if stop != nil {
			stop()
		}
		return errors.New("postgrest did not become ready (inspect the private postgrest.log locally)")
	}
	return nil
}

func localDBURL() string {
	return databaseURL("boombignose_rest")
}

// authDBURL puts the auth schema first. GoTrue queries unqualified table
// names such as identities. The cluster default stays public so ERP
// migrations create their tables there.
func authDBURL() string {
	return databaseURL("boombignose_auth") + "&options=-csearch_path%3Dauth%2Cpublic"
}

func copiedProcessEnv() []string {
	var env []string
	for _, key := range []string{"HOME", "LANG", "TMPDIR", "SystemRoot", "USERPROFILE", "PATH"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func allowLoggedCommand(name string, args []string) (string, error) {
	if strings.ContainsAny(name, "\x00\r\n") || len(args) != 0 {
		return "", errors.New("refusing local api command")
	}
	path := name
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", errors.New("refusing local api command")
		}
		path = abs
	}
	path = filepath.Clean(path)
	switch filepath.Base(path) {
	case "auth", "auth.exe", "postgrest", "postgrest.exe":
		return path, nil
	default:
		return "", errors.New("refusing local api command")
	}
}

func startLogged(ctx context.Context, cmd Command, dataDir, logName, pidName string) (<-chan error, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	bin, err := allowLoggedCommand(cmd.Name, cmd.Args)
	if err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, nil, err
	}
	logFile, err := root.OpenFile(logName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		_ = root.Close()
		return nil, nil, err
	}
	// #nosec G204 -- allowLoggedCommand accepts only the absolute auth/PostgREST binary and no arguments.
	proc := exec.Command(bin)
	proc.Dir = cmd.Dir
	proc.Env = cmd.Env
	serviceLog := redactedServiceLog(logFile, cmd.Env)
	proc.Stdout, proc.Stderr = serviceLog, serviceLog
	if err := proc.Start(); err != nil {
		_ = logFile.Close()
		_ = root.Close()
		return nil, nil, err
	}
	exited := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		err := proc.Wait()
		_ = logFile.Close()
		_ = root.Close()
		close(done)
		exited <- err
		close(exited)
	}()
	stop := sync.OnceFunc(func() { _ = proc.Process.Kill(); <-done })
	if err := stackFromContext(ctx).add(stop); err != nil {
		return nil, nil, err
	}
	if err := writeProcessRecord(dataDir, pidName, proc.Process.Pid); err != nil {
		stop()
		return nil, nil, err
	}
	return exited, stop, nil
}

func startLocalAPI(ctx context.Context) error {
	addr := localAPIListenAddr()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("local api: %w", err)
	}
	authURL, err := url.Parse("http://127.0.0.1:" + authPort())
	if err != nil {
		_ = ln.Close()
		return err
	}
	restURL, err := url.Parse("http://127.0.0.1:" + restPort())
	if err != nil {
		_ = ln.Close()
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("/auth/v1/", newPrefixProxy("/auth/v1", authURL))
	mux.Handle("/rest/v1/", newPrefixProxy("/rest/v1", restURL))
	srv := &http.Server{Handler: nativeAPIRequestGuard(mux), ReadHeaderTimeout: 5 * time.Second}
	apiMu.Lock()
	apiSrv = srv
	apiMu.Unlock()
	if err := stackFromContext(ctx).add(func() {
		_ = srv.Close()
		_ = ln.Close()
		apiMu.Lock()
		if apiSrv == srv {
			apiSrv = nil
		}
		apiMu.Unlock()
	}); err != nil {
		return err
	}
	go func() { _ = srv.Serve(ln) }()
	err = launch.WaitUntil(ctx, 50*time.Millisecond, func() bool {
		ok, _ := launch.Listening("http://" + addr + "/auth/v1/health")
		return ok
	}, nil)
	if err != nil {
		stopLocalAPI()
		return errors.New("local api did not become ready")
	}
	return nil
}

func newPrefixProxy(prefix string, upstream *url.URL) http.Handler {
	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{Proxy: nil, ResponseHeaderTimeout: 15 * time.Second},
		Rewrite: func(pr *httputil.ProxyRequest) {
			path := strings.TrimPrefix(pr.In.URL.Path, prefix)
			if path == "" {
				path = "/"
			}
			pr.Out.URL.Path = path
			pr.Out.URL.RawPath = ""
			target := upstream
			if prefix == "/auth/v1" {
				cfg, err := ValidateConfig(localERPOrigin())
				if err == nil && localWebAuthnRequest(pr.In, cfg) {
					target = &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", cfg.LocalAuthPort)}
				}
			}
			pr.SetURL(target)
			pr.Out.Header.Del(webAuthnOriginHeader)
			pr.Out.Header.Del("Cookie")
			ip := authClientIP(pr.In)
			for name := range pr.Out.Header {
				lower := strings.ToLower(name)
				if lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") || lower == "x-real-ip" || lower == "x-client-ip" || lower == "cf-connecting-ip" || lower == "true-client-ip" || lower == strings.ToLower(clientIPHeader) || lower == strings.ToLower(proxyTokenHeader) {
					pr.Out.Header.Del(name)
				}
			}
			pr.Out.Header.Set(clientIPHeader, ip)
			pr.Out.Header.Set("X-Forwarded-For", ip)
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "local api unavailable", http.StatusBadGateway)
		},
	}
	if prefix == "/auth/v1" {
		return limitPasswordLogins(limitOTPVerifications(proxy))
	}
	return proxy
}

func authClientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer := net.ParseIP(host)
	if peer == nil {
		return "unknown"
	}
	token, err := nativeAuthToken()
	if err == nil && peer.IsLoopback() && subtle.ConstantTimeCompare([]byte(r.Header.Get(proxyTokenHeader)), []byte(token)) == 1 {
		if ip := net.ParseIP(r.Header.Get(clientIPHeader)); ip != nil {
			return ip.String()
		}
	}
	return peer.String()
}

func localWebAuthnRequest(r *http.Request, cfg RuntimeConfig) bool {
	_, localOrigin := webAuthnOrigin(cfg.ERPOrigin)
	if !cfg.NeedsLocalAuth() || r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/auth/v1/") || r.Header.Get(webAuthnOriginHeader) != localOrigin {
		return false
	}
	// Only the ceremonies carry a relying party: second-factor challenge/verify, and sign-in passkey options/verify.
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/auth/v1/"), "/")
	if len(parts) != 3 {
		return false
	}
	switch parts[0] {
	case "factors":
		if _, err := uuid.Parse(parts[1]); err != nil || (parts[2] != "challenge" && parts[2] != "verify") {
			return false
		}
	case "passkeys":
		if (parts[1] != "authentication" && parts[1] != "registration") || (parts[2] != "options" && parts[2] != "verify") {
			return false
		}
	default:
		return false
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer := net.ParseIP(host)
	token, err := nativeAuthToken()
	return err == nil && peer != nil && peer.IsLoopback() && subtle.ConstantTimeCompare([]byte(r.Header.Get(proxyTokenHeader)), []byte(token)) == 1
}

var (
	apiMu  sync.Mutex
	apiSrv *http.Server
)

func stopLocalAPI() {
	apiMu.Lock()
	srv := apiSrv
	apiSrv = nil
	apiMu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func stopExtraPIDs(dataDir string) {
	if dataDir == "" {
		return
	}
	for _, name := range []string{"auth.pid", "auth-local.pid", "postgrest.pid", "llama-server.pid"} {
		stopOnePID(dataDir, name)
	}
}

func stopOnePID(dataDir, name string) {
	stopOwnedProcess(dataDir, name)
}

func withLocalKeys(parent []string, dataDir string) []string {
	// The signing secret reaches the app only from this install's own jwt.secret, never from the launcher's environment.
	parent = dropEnv(parent, map[string]bool{"SUPABASE_JWT_SECRET": true})
	anon, err := readBundleFile(dataDir, "anon.key")
	if err != nil {
		return parent
	}
	service, err := readBundleFile(dataDir, "service.key")
	if err != nil {
		return parent
	}
	out := dropEnv(parent, map[string]bool{
		"NEXT_PUBLIC_SUPABASE_URL":      true,
		"NEXT_PUBLIC_SUPABASE_ANON_KEY": true,
		"SUPABASE_SERVICE_ROLE_KEY":     true,
	})
	out = append(out,
		"NEXT_PUBLIC_SUPABASE_URL=http://127.0.0.1:"+apiPort(),
		"NEXT_PUBLIC_SUPABASE_ANON_KEY="+strings.TrimSpace(string(anon)),
		"SUPABASE_SERVICE_ROLE_KEY="+strings.TrimSpace(string(service)),
	)
	// The app verifies Auth's HS256 access tokens itself with the secret Auth and PostgREST already share (lib/auth/hs256.ts),
	// instead of asking Auth about every page. Server-only: a name without NEXT_PUBLIC_. If the file cannot be read the app
	// is left without it and asks Auth, as before.
	if secret, err := privateRead(filepath.Join(dataDir, "jwt.secret")); err == nil {
		if value := strings.TrimSpace(string(secret)); value != "" {
			out = append(out, "SUPABASE_JWT_SECRET="+value)
		}
	}
	return out
}

func dropEnv(env []string, names map[string]bool) []string {
	out := make([]string, 0, len(env)+4)
	for _, item := range env {
		if key, _, ok := strings.Cut(item, "="); ok && names[key] {
			continue
		}
		out = append(out, item)
	}
	return out
}

func databaseURL(user string) string {
	return (&url.URL{Scheme: "postgres", User: url.UserPassword(user, passwordFor(pgAddr(), user)), Host: pgAddr(), Path: "/boombignose", RawQuery: "sslmode=disable"}).String()
}

func localERPOrigin() string {
	running.Lock()
	defer running.Unlock()
	if life := running.lifecycle; life != nil && life.origin != "" {
		return life.origin
	}
	if value := os.Getenv("OBSERP_ERP_URL"); value != "" {
		return value
	}
	return "http://localhost:3100"
}

func provisionServiceRoles(ctx context.Context) error {
	authPassword := passwordFor(pgAddr(), "boombignose_auth")
	restPassword := passwordFor(pgAddr(), "boombignose_rest")
	if authPassword == "" || restPassword == "" {
		return errors.New("private database credentials are unavailable")
	}
	// Passwords are generated hex, never external SQL input. PostgreSQL's own
	// SCRAM implementation creates/verifies the password representation.
	sql := `do $$ begin create role boombignose_auth login; exception when duplicate_object then null; end $$;
do $$ begin create role boombignose_rest login noinherit; exception when duplicate_object then null; end $$;
alter role boombignose_auth nosuperuser nocreatedb nocreaterole noreplication password '` + authPassword + `';
alter role boombignose_rest nosuperuser nocreatedb nocreaterole noreplication password '` + restPassword + `';
alter schema auth owner to boombignose_auth;
grant usage, create on schema public to boombignose_auth;
do $$ declare r record; begin
for r in select c.relname, c.relkind from pg_class c join pg_namespace n on n.oid=c.relnamespace where n.nspname='auth' and c.relkind in ('r','p','S','v','m') and not (c.relkind='S' and exists (select 1 from pg_depend d where d.classid='pg_class'::regclass and d.objid=c.oid and d.deptype in ('a','i'))) loop
execute format('alter %s auth.%I owner to boombignose_auth', case r.relkind when 'S' then 'sequence' when 'v' then 'view' when 'm' then 'materialized view' else 'table' end, r.relname);
end loop;
for r in select p.oid::regprocedure as signature from pg_proc p join pg_namespace n on n.oid=p.pronamespace where n.nspname='auth' loop
execute format('alter function %s owner to boombignose_auth', r.signature);
end loop;
if exists (select 1 from information_schema.columns where table_schema='public' and table_name='schema_migrations' and column_name='version') then alter table public.schema_migrations owner to boombignose_auth; end if;
end $$;`
	_, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", sql)
	return err
}

// This listener is an internal server-to-server hop, never a browser endpoint.
func nativeAPIRequestGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Node fetch also sends Sec-Fetch-Mode: cors on server requests.
		browser := r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Sec-Fetch-Dest") != "" || r.Header.Get("Referer") != ""
		if !isLoopbackPeer(r.RemoteAddr) || !isLoopbackHostHeader(r.Host) || browser {
			http.Error(w, "unsupported local API request", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
