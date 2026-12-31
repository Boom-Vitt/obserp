package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/update"
)

// MobileInstance hosts an in-process loopback obserpd v2.1.0 sovereign daemon
// for iOS, iPadOS, Android Phone, and Android Tablet native WebView shells.
type MobileInstance struct {
	baseURL        string
	loopbackLeaf   string
	bootstrapToken string
	bootstrapped   *atomic.Bool
	localOnly      bool
	dataDir        string
	reconnectMu    sync.Mutex
	serverMu       sync.RWMutex
	serverOrigin   string
	httpSrv        *http.Server
	serveDone      chan struct{}
	rt             *daemonRuntime
}

const defaultMobileLoopbackPort = 47321
const localOwnerEmail = "device@localhost.invalid"

// MobileConfig configures an embedded mobile loopback runtime.
// Zero-value PreferredLoopbackPort binds an ephemeral 127.0.0.1:0 port so parallel tests never collide.
type MobileConfig struct {
	PreferredLoopbackPort int
}

// resolveMobileLoopbackPort parses OBSERP_MOBILE_LOOPBACK_PORT: empty/invalid defaults to
// defaultMobileLoopbackPort, "0" forces an ephemeral :0 port, and 1..65535 uses that port.
func resolveMobileLoopbackPort(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultMobileLoopbackPort
	}
	port, err := strconv.Atoi(trimmed)
	if err != nil || port < 0 || port > 65535 {
		return defaultMobileLoopbackPort
	}
	return port
}

// listenMobileLoopback tries 127.0.0.1:<preferredPort> first so WKWebView/WebView keeps a stable
// origin for localStorage and IndexedDB across launches, falling back to 127.0.0.1:0 on conflict.
func listenMobileLoopback(preferredPort int) (net.Listener, error) {
	if preferredPort > 0 && preferredPort <= 65535 {
		if ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", preferredPort)); err == nil {
			return ln, nil
		}
	}
	return net.Listen("tcp4", "127.0.0.1:0")
}

// StartMobileInstance launches an isolated 127.0.0.1 ephemeral-port obserpd runtime.
// By default it links directly to the single main obserp server database and its AI
// over private Tailscale TLS 1.3; when OBSERP_MOBILE_LOCAL_ONLY=1 it runs offline
// with a blank persistent local store (or seeded fixture data when OBSERP_MOBILE_SEED_FIXTURE=1).
func StartMobileInstance(dataDir string) (*MobileInstance, error) {
	return StartMobileInstanceWithConfig(dataDir, MobileConfig{})
}

// StartMobileInstanceWithConfig launches a mobile obserpd runtime with explicit MobileConfig.
func StartMobileInstanceWithConfig(dataDir string, mcfg MobileConfig) (*MobileInstance, error) {
	localOnly := strings.TrimSpace(os.Getenv("OBSERP_MOBILE_LOCAL_ONLY")) == "1"
	seedFixture := qaFixtures && strings.TrimSpace(os.Getenv("OBSERP_MOBILE_SEED_FIXTURE")) == "1"
	cfg := daemonConfig{
		MobileMode:      true,
		MobileRelayOnly: !localOnly,
		BlankStore:      localOnly && !seedFixture,
	}
	if localOnly && seedFixture {
		cfg.FixturePack = mobileFixturePack(os.Getenv("OBSERP_MOBILE_FIXTURE_PACK"))
	}
	// WebKit sends the upstream Secure session cookie only on an HTTPS connection.
	if runtime.GOOS == "ios" && !localOnly {
		cert, _, err := kernel.SelfSignedLoopbackCert([]string{"127.0.0.1"}, 365*24*time.Hour)
		if err != nil {
			return nil, err
		}
		cfg.TLSCerts = []tls.Certificate{cert}
	}
	return startMobileInstanceWithOptions(dataDir, cfg, localOnly, mcfg.PreferredLoopbackPort)
}

// mobileFixturePasswordEnabled is set to "1" by -ldflags only in the Debug iOS kernel and the
// Android JNI build (where only a debuggable app can set the env), never in a release iOS kernel.
var mobileFixturePasswordEnabled string

// mobileFixturePasswordOverride lets QA sign in to the seeded offline fixture as any fixture
// user. It never applies to a server-linked or blank (real local) store.
func mobileFixturePasswordOverride(localOnly, seeded bool, raw string) (string, bool) {
	pass := strings.TrimSpace(raw)
	if mobileFixturePasswordEnabled != "1" || !localOnly || !seeded || len(pass) < 16 {
		return "", false
	}
	return pass, true
}

func startMobileInstanceWithConfig(dataDir string, baseCfg daemonConfig, localOnly bool) (*MobileInstance, error) {
	return startMobileInstanceWithOptions(dataDir, baseCfg, localOnly, 0)
}

func startMobileInstanceWithOptions(dataDir string, baseCfg daemonConfig, localOnly bool, preferredLoopbackPort int) (*MobileInstance, error) {
	cleanDir := strings.TrimSpace(dataDir)
	if cleanDir == "" {
		cleanDir = filepath.Join(os.TempDir(), fmt.Sprintf("obserp-mobile-%d", os.Getpid()))
	}
	cleanDir = filepath.Clean(cleanDir)
	if err := os.MkdirAll(cleanDir, 0o700); err != nil {
		return nil, fmt.Errorf("create mobile data dir: %w", err)
	}

	var bootstrapToken, fixturePass string
	if localOnly {
		tokBytes := make([]byte, 32)
		if _, err := rand.Read(tokBytes); err != nil {
			return nil, fmt.Errorf("generate bootstrap token: %w", err)
		}
		bootstrapToken = hex.EncodeToString(tokBytes)

		passBytes := make([]byte, 24)
		if _, err := rand.Read(passBytes); err != nil {
			return nil, fmt.Errorf("generate local fixture secret: %w", err)
		}
		fixturePass = hex.EncodeToString(passBytes)
		if pass, ok := mobileFixturePasswordOverride(localOnly, !baseCfg.BlankStore, os.Getenv("OBSERP_MOBILE_FIXTURE_PASSWORD")); ok {
			fixturePass = pass
		}
	}

	ln, err := listenMobileLoopback(preferredLoopbackPort)
	if err != nil {
		return nil, fmt.Errorf("listen loopback: %w", err)
	}
	actualAddr := ln.Addr().String()

	consumed := &atomic.Bool{}

	inst := &MobileInstance{
		baseURL:        "http://" + actualAddr,
		bootstrapToken: bootstrapToken,
		bootstrapped:   consumed,
		localOnly:      localOnly,
		dataDir:        cleanDir,
		serverOrigin:   loadInitialMobileServerOrigin(cleanDir, baseCfg.MainServerOrigin),
	}

	if len(baseCfg.TLSCerts) > 0 {
		inst.baseURL = "https://" + actualAddr
		inst.loopbackLeaf = base64.StdEncoding.EncodeToString(baseCfg.TLSCerts[0].Certificate[0])
	}
	rtCfg := baseCfg
	rtCfg.ListenAddr = actualAddr
	rtCfg.DataDir = cleanDir
	rtCfg.MobileMode = true
	if localOnly {
		rtCfg.MemoryFixture = true
		rtCfg.BlankStore = baseCfg.BlankStore
		rtCfg.FixturePass = fixturePass
		rtCfg.HarnessDBPath = filepath.Join(cleanDir, "harness", "mobile.sqlite")
	} else {
		rtCfg.MobileRelayOnly = true
		rtCfg.MemoryFixture = false
		rtCfg.FixturePass = ""
		rtCfg.HarnessDBPath = ""
	}
	var aiLink *mobileAILink
	rtCfg.ConfigureRoutes = func(rt *daemonRuntime, authH *authHandlers, routes map[string]http.Handler) {
		routes["/api/mobile/version"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !rpcutil.RequireMethod(w, r, http.MethodGet) {
				return
			}
			mode := "shared_tailscale_server"
			if inst.localOnly {
				if rtCfg.BlankStore {
					mode = "embedded_blank"
				} else {
					mode = "embedded_fixture"
				}
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"ok":                  true,
				"app":                 "obserp",
				"version":             update.AppVersion,
				"kernel":              "obserpd",
				"mode":                mode,
				"server_origin":       inst.getServerOrigin(),
				"tailscale_ai_origin": rt.getTailscaleAIOrigin(),
			})
		})

		routes["/api/mobile/server"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
				return
			}
			if r.Method == http.MethodGet {
				rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
					"local_only":     inst.localOnly,
					"server_origin":  inst.getServerOrigin(),
					"default_origin": mobileDefaultOrigin(),
				})
				return
			}
			var req struct {
				Origin string `json:"origin"`
			}
			if err := rpcutil.DecodeJSON(r, 4096, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			if !localOnly {
				if r.Header.Get("Origin") != inst.BaseURL() || !mobileAddress.MatchString(req.Origin) {
					rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_tailscale_origin"})
					return
				}
				updated, err := aiLink.reconnect(r.Context(), req.Origin)
				if err != nil {
					rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "server_not_connected"})
					return
				}
				rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "server_origin": updated})
				return
			}
			updated, sErr := inst.setServerOrigin(req.Origin)
			if sErr != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
					"error":   "invalid_tailscale_origin",
					"message": "Origin must be https://<node>.ts.net[:port] (private Tailscale HTTPS only).",
				})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"ok":            true,
				"server_origin": updated,
			})
		})

		aiLink = newMobileAILink(rt, inst, baseCfg.tailnetHTTPClient)
		routes["/api/mobile/ai-link"] = http.HandlerFunc(aiLink.handle)
		if localOnly {
			routes[aiLinkForwardRoute] = http.HandlerFunc(aiLink.forward)
		}

		if localOnly {
			email := localOwnerEmail
			if !rtCfg.BlankStore {
				email = fixtureEmail
			}
			routes["/auth/mobile-bootstrap"] = newLoopbackBootstrapHandler(authH, bootstrapToken, consumed, email, fixturePass)
		}
	}

	rt, err := buildDaemon(context.Background(), rtCfg, actualAddr)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("build mobile daemon: %w", err)
	}
	inst.rt = rt

	var rootHandler http.Handler = http.HandlerFunc(aiLink.routeLocalOnly)
	if !localOnly {
		mainProxy := newMobileMainServerProxyHandler(inst.getServerOrigin, baseCfg.tailnetHTTPClient)
		rootHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			if p == "/api/mobile/version" || p == "/api/mobile/server" || p == "/api/mobile/ai-link" {
				rt.server.ServeHTTP(w, r)
				return
			}
			if p == "/ws" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/auth/") || strings.HasPrefix(p, "/oauth/") || p == "/healthz" {
				if _, ok := rt.server.CanonicalHost(r.Host); !ok {
					http.Error(w, "untrusted Host header", http.StatusMisdirectedRequest)
					return
				}
				if p == "/api/auth/session" {
					serveMobileSessionProbe(w, r, mainProxy)
					return
				}
				mainProxy.ServeHTTP(w, r)
				return
			}
			rt.server.ServeHTTP(w, r)
		})
	}

	httpSrv := &http.Server{
		Handler:           rootHandler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if len(rtCfg.TLSCerts) > 0 {
		httpSrv.TLSConfig, err = kernel.PQServerTLSConfig(rtCfg.TLSCerts)
		if err != nil {
			_ = ln.Close()
			rt.Close()
			return nil, err
		}
	}
	inst.httpSrv = httpSrv
	inst.serveDone = make(chan struct{})

	go func() {
		defer close(inst.serveDone)
		if httpSrv.TLSConfig != nil {
			_ = httpSrv.ServeTLS(ln, "", "")
		} else {
			_ = httpSrv.Serve(ln)
		}
	}()

	return inst, nil
}

// mobileSessionProbeTimeout bounds the AuthGate cold-boot session check, so a silent or
// unreachable main server shows sign-in instead of an endless splash.
var mobileSessionProbeTimeout = 10 * time.Second

// sessionProbeWriter drops a main-server 5xx (or proxy failure) response so the probe can
// answer with a body AuthGate reads as signed out.
type sessionProbeWriter struct {
	http.ResponseWriter
	failed bool
}

func (w *sessionProbeWriter) WriteHeader(code int) {
	if code >= 500 {
		w.failed = true
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *sessionProbeWriter) Write(b []byte) (int, error) {
	if w.failed {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

func serveMobileSessionProbe(w http.ResponseWriter, r *http.Request, mainProxy http.Handler) {
	ctx, cancel := context.WithTimeout(r.Context(), mobileSessionProbeTimeout)
	defer cancel()
	pw := &sessionProbeWriter{ResponseWriter: w}
	mainProxy.ServeHTTP(pw, r.WithContext(ctx))
	if !pw.failed {
		return
	}
	clear(w.Header()) // drop the failed upstream's Content-Length and cookies
	rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]any{
		"authenticated": false,
		"error":         "main_server_unreachable",
	})
}

func mobileDefaultOrigin() string {
	cleaned, _ := validateTailscaleOrigin(defaultMobileServerOrigin)
	return cleaned
}

func (m *MobileInstance) getServerOrigin() string {
	if m == nil {
		return mobileDefaultOrigin()
	}
	m.serverMu.RLock()
	origin := m.serverOrigin
	m.serverMu.RUnlock()
	if origin == "" {
		return mobileDefaultOrigin()
	}
	return origin
}

func (m *MobileInstance) setServerOrigin(raw string) (string, error) {
	if m == nil {
		return "", errors.New("mobile instance not initialized")
	}
	trimmed := strings.TrimSpace(raw)
	cleaned := mobileDefaultOrigin()
	if trimmed != "" && !strings.EqualFold(trimmed, "default") {
		var err error
		cleaned, err = validateTailscaleOrigin(trimmed)
		if err != nil {
			return "", err
		}
	}
	m.serverMu.Lock()
	defer m.serverMu.Unlock()
	if m.dataDir != "" {
		if err := os.MkdirAll(m.dataDir, 0700); err != nil {
			return "", err
		}
		tmp, err := os.CreateTemp(m.dataDir, ".server-origin-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp.Name())
		_, err = tmp.WriteString(cleaned + "\n")
		if closeErr := tmp.Close(); err != nil {
			return "", err
		} else if closeErr != nil {
			return "", closeErr
		}
		if err := os.Rename(tmp.Name(), filepath.Join(m.dataDir, tailscaleServerOriginFilename)); err != nil {
			return "", err
		}
	}
	m.serverOrigin = cleaned
	return cleaned, nil
}

// BaseURL returns the loopback origin (e.g. "http://127.0.0.1:54321").
func (m *MobileInstance) BaseURL() string {
	if m == nil {
		return ""
	}
	return m.baseURL
}

// EntryURL returns the app root (the 3D company scene on a phone) when linked to the shared
// main server, or the one-time bootstrap URL in local-only hermetic test mode.
func (m *MobileInstance) EntryURL() string {
	if m == nil {
		return ""
	}
	if m.localOnly && m.bootstrapped != nil && !m.bootstrapped.Load() {
		return m.baseURL + "/auth/mobile-bootstrap?token=" + m.bootstrapToken
	}
	return m.baseURL + "/"
}

// Version returns the embedded release version matching desktop AppVersion.
func (m *MobileInstance) Version() string {
	return update.AppVersion
}

// Stop gracefully closes the loopback HTTP server and encrypted HarnessDB.
func (m *MobileInstance) Stop() error {
	if m == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := m.httpSrv.Shutdown(ctx)
	// Shutdown can run before Serve registers its listener. Wait for the port to be released.
	select {
	case <-m.serveDone:
	case <-ctx.Done():
		if err == nil {
			err = ctx.Err()
		}
	}
	if m.rt != nil {
		m.rt.Close()
	}
	return err
}

func isLoopbackRequestHost(rawHost string) bool {
	trimmed := strings.TrimSpace(rawHost)
	if trimmed == "" {
		return false
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return isLoopbackListenHost(host)
	}
	return isLoopbackListenHost(trimmed)
}

// newLoopbackBootstrapHandler mints a single-use CookieVault fixture session on loopback only.
func newLoopbackBootstrapHandler(authH *authHandlers, token string, consumed *atomic.Bool, email, fixturePass string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		if !isLoopbackRequestHost(r.Host) {
			rpcutil.WriteJSON(w, http.StatusMisdirectedRequest, map[string]string{"error": "untrusted_host"})
			return
		}
		provided := strings.TrimSpace(r.URL.Query().Get("token"))
		if len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "invalid_bootstrap_token"})
			return
		}
		binding, ok := authH.bindHost(r.Host)
		if !ok {
			rpcutil.WriteJSON(w, http.StatusMisdirectedRequest, map[string]string{"error": "untrusted_host"})
			return
		}
		if !consumed.CompareAndSwap(false, true) {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "bootstrap_token_already_used"})
			return
		}
		res, sErr := authH.svc.SignInPassword(r.Context(), email, fixturePass)
		if sErr != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "bootstrap_signin_failed"})
			return
		}
		orgID := ""
		if authH.resolveOrg != nil {
			orgID = authH.resolveOrg(r.Context(), res.AccessToken, "")
		}
		if cErr := authH.vault.WriteCookie(w, authH.signInTokens(r.Context(), res, orgID), binding); cErr != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "bootstrap_cookie_failed"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

func maybeRegisterFixtureBootstrap(cfg daemonConfig, authH *authHandlers, routes map[string]http.Handler) {
	if !qaFixtures || !cfg.MemoryFixture || cfg.FixturePass == "" {
		return
	}
	bootTok := strings.TrimSpace(cfg.FixtureBootstrapToken)
	if bootTok == "" {
		bootTok = strings.TrimSpace(os.Getenv("OBSERPD_FIXTURE_BOOTSTRAP_TOKEN"))
	}
	if len(bootTok) < 32 {
		return
	}
	routes["/auth/fixture-bootstrap"] = newLoopbackBootstrapHandler(authH, bootTok, &atomic.Bool{}, fixtureEmail, cfg.FixturePass)
}
