package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

var defaultMobileServerOrigin = "https://obserp-dev.example.ts.net"

const (
	tailscaleServerOriginFilename = "tailscale_server_origin.txt"
	// tailscaleAIRelayPort is where `tailscale serve` publishes the inference relay.
	tailscaleAIRelayPort           = "3449"
	defaultMobileTailscaleAIOrigin = "https://obserp-dev.example.ts.net:" + tailscaleAIRelayPort
	tailscaleAIOriginFilename      = "tailscale_ai_origin.txt"
	// aiRelayTokensFilename, in <data>.secrets, holds the sha256 hex digest of each device token the relay
	// accepts, one per line, optionally followed by a device label. Deleting a line revokes that device.
	aiRelayTokensFilename = "ai_relay_tokens"
)

func aiRelayTokensPath(dataDir string) string {
	return filepath.Join(filepath.Clean(dataDir)+".secrets", aiRelayTokensFilename)
}

// addAIRelayDeviceToken mints a device token and stores only its digest; the caller shows the token once.
func addAIRelayDeviceToken(dataDir, label string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("relay: no data directory for device tokens")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	line := hex.EncodeToString(sum[:])
	if label = strings.Join(strings.Fields(label), "-"); label != "" {
		line += " " + label
	}
	path := aiRelayTokensPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		_ = f.Close()
		return "", err
	}
	return token, f.Close()
}

// aiRelayTokenValid checks the request's bearer token against the digests on disk. The file is read on every
// request so a revoked device is refused at once; a missing or unreadable file accepts nothing.
func aiRelayTokenValid(r *http.Request, tokensPath string) bool {
	auth := r.Header.Get("Authorization")
	if len(auth) <= len("Bearer ") || !strings.EqualFold(auth[:len("Bearer ")], "Bearer ") {
		return false
	}
	token := strings.TrimSpace(auth[len("Bearer "):])
	raw, err := os.ReadFile(tokensPath)
	if token == "" || err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	want := []byte(hex.EncodeToString(sum[:]))
	match := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			match |= subtle.ConstantTimeCompare([]byte(strings.ToLower(fields[0])), want)
		}
	}
	return match == 1
}

// validateTailscaleOrigin enforces strictly private https://*.ts.net[:port] origins
// with no credentials, paths, queries, or fragments.
func validateTailscaleOrigin(raw string) (string, error) {
	return validateTailnetPort(raw, "3443")
}

func validateTailnetPort(raw, extraPort string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("tailscale: empty origin")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "https://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("tailscale: invalid URL")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", errors.New("tailscale: origin must use https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("tailscale: origin must not include credentials, query, or fragment")
	}
	if p := strings.TrimSpace(u.Path); p != "" && p != "/" {
		return "", errors.New("tailscale: origin must not include a path")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || !strings.HasSuffix(host, ".ts.net") || len(host) <= len(".ts.net") || strings.HasPrefix(host, ".") {
		return "", errors.New("tailscale: host must be a private *.ts.net Tailscale node")
	}
	port := strings.TrimSpace(u.Port())
	if port != "" && port != "443" && port != extraPort {
		return "", errors.New("tailscale: unsupported port")
	}
	normalizedHost := host
	if port != "" {
		normalizedHost = net.JoinHostPort(host, port)
	}
	return "https://" + normalizedHost, nil
}

func validateTailscaleAIOrigin(raw string) (string, error) {
	return validateTailnetPort(raw, tailscaleAIRelayPort)
}

func isTailscaleAIOrigin(origin string) bool {
	_, err := validateTailscaleAIOrigin(origin)
	return err == nil
}

func loadInitialTailscaleOriginFrom(dataDir, filename, envName, configured, fallback string) string {
	validate := validateTailscaleOrigin
	if filename == tailscaleAIOriginFilename {
		validate = validateTailscaleAIOrigin
	}
	if cleaned, err := validate(configured); err == nil {
		return cleaned
	}
	if dir := strings.TrimSpace(dataDir); dir != "" {
		if raw, err := os.ReadFile(filepath.Join(dir, filename)); err == nil {
			if cleaned, vErr := validate(string(raw)); vErr == nil {
				return cleaned
			}
		}
	}
	if envOrigin := strings.TrimSpace(os.Getenv(envName)); envOrigin != "" {
		if cleaned, err := validate(envOrigin); err == nil {
			return cleaned
		}
	}
	cleaned, _ := validate(fallback)
	return cleaned
}

func loadInitialTailscaleAIOrigin(dataDir, configured string) string {
	return loadInitialTailscaleOriginFrom(
		dataDir,
		tailscaleAIOriginFilename,
		"OBSERP_TAILSCALE_AI_ORIGIN",
		configured,
		defaultMobileTailscaleAIOrigin,
	)
}

func loadInitialMobileServerOrigin(dataDir, configured string) string {
	return loadInitialTailscaleOriginFrom(
		dataDir,
		tailscaleServerOriginFilename,
		"OBSERP_TAILSCALE_SERVER_ORIGIN",
		configured,
		defaultMobileServerOrigin,
	)
}

func rewriteLoopbackOriginHeader(raw, localOrigin, targetSchemeHost string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme+"://"+u.Host != localOrigin || u.User != nil || !isLoopbackListenHost(u.Hostname()) {
		return raw, false
	}
	targetURL, err := url.Parse(targetSchemeHost)
	if err != nil || targetURL.Scheme == "" || targetURL.Host == "" {
		return raw, false
	}
	u.Scheme = targetURL.Scheme
	u.Host = targetURL.Host
	return strings.TrimSuffix(u.String(), "/"), true
}

func cloneTLSTransportForProxy(client *http.Client, allowHTTP2 bool) *http.Transport {
	var tr *http.Transport
	if client != nil {
		if original, ok := client.Transport.(*http.Transport); ok && original != nil {
			tr = original.Clone()
		}
	}
	if tr == nil {
		tr = &http.Transport{
			DialContext:         (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxConnsPerHost:     8,
			MaxIdleConnsPerHost: 4,
		}
	}
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{}
	}
	tr.TLSClientConfig.MinVersion = max(tr.TLSClientConfig.MinVersion, tls.VersionTLS13)
	if tr.TLSClientConfig.ClientSessionCache == nil {
		tr.TLSClientConfig.ClientSessionCache = tls.NewLRUClientSessionCache(32)
	}
	if tr.IdleConnTimeout == 0 {
		tr.IdleConnTimeout = 90 * time.Second
	}
	tr.ResponseHeaderTimeout = 180 * time.Second
	// Use Go's native HTTP/2 transport. A cloned h2 callback could still point
	// at the original client and bypass these connection health checks.
	delete(tr.TLSNextProto, "h2")
	tr.Protocols = new(http.Protocols)
	tr.Protocols.SetHTTP1(true)
	tr.Protocols.SetHTTP2(allowHTTP2)
	tr.ForceAttemptHTTP2 = allowHTTP2
	if allowHTTP2 {
		if tr.HTTP2 == nil {
			tr.HTTP2 = &http.HTTP2Config{}
		}
		tr.HTTP2.SendPingTimeout = 30 * time.Second
		tr.HTTP2.PingTimeout = 15 * time.Second
	}
	return tr
}

type wsAwareTransport struct {
	httpTransport *http.Transport
	wsTransport   *http.Transport
}

func (t *wsAwareTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return t.wsTransport.RoundTrip(r)
	}
	return t.httpTransport.RoundTrip(r)
}

// Keep the embedded kernel's cookies separate from each paired server's cookies.
// Suffixing the name preserves browser enforcement of __Host- and __Secure- prefixes.
func mobileCookieSuffix(origin string) string {
	return fmt.Sprintf("-obserp-%x", sha256.Sum256([]byte(origin)))
}

func forwardMobileCookies(in, out *http.Request, suffix string) {
	out.Header.Del("Cookie")
	for _, c := range in.Cookies() {
		if name, ok := strings.CutSuffix(c.Name, suffix); ok && name != "" {
			c.Name = name
			out.AddCookie(c)
		}
	}
}

func scopeMobileSetCookies(h http.Header, suffix string) {
	raw := h.Values("Set-Cookie")
	h.Del("Set-Cookie")
	for _, line := range raw {
		if name, valueAndAttributes, ok := strings.Cut(line, "="); ok && name != "" {
			h.Add("Set-Cookie", name+suffix+"="+valueAndAttributes)
		}
	}
}

type mobileProxyTarget struct {
	origin           string
	targetURL        *url.URL
	targetSchemeHost string
	cookieSuffix     string
}

type mobileProxyCtxKey struct{}

type mobileProxyReqState struct {
	target      *mobileProxyTarget
	localOrigin string
}

type mobileMainServerProxy struct {
	getOrigin     func() string
	bufferedProxy *httputil.ReverseProxy
	streamProxy   *httputil.ReverseProxy
	cachedTarget  atomic.Pointer[mobileProxyTarget]
}

func isStreamingProxyRequest(r *http.Request) bool {
	if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") || r.URL.Query().Get("stream") == "1" {
		return true
	}
	p := r.URL.Path
	return p == "/api/v2/ai/chat" || p == "/v1/chat/completions" || strings.HasSuffix(p, "/stream") || strings.HasSuffix(p, "/events")
}

func (p *mobileMainServerProxy) resolveTarget(currentOrigin string) (*mobileProxyTarget, bool) {
	if cached := p.cachedTarget.Load(); cached != nil && cached.origin == currentOrigin {
		return cached, true
	}
	targetURL, err := url.Parse(currentOrigin)
	if err != nil || targetURL.Scheme != "https" || targetURL.Host == "" {
		return nil, false
	}
	targetSchemeHost := targetURL.Scheme + "://" + targetURL.Host
	target := &mobileProxyTarget{
		origin:           currentOrigin,
		targetURL:        targetURL,
		targetSchemeHost: targetSchemeHost,
		cookieSuffix:     mobileCookieSuffix(targetSchemeHost),
	}
	p.cachedTarget.Store(target)
	return target, true
}

func (p *mobileMainServerProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	currentOrigin := strings.TrimSpace(p.getOrigin())
	target, ok := p.resolveTarget(currentOrigin)
	if !ok {
		rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":         "tailscale_server_invalid",
			"server_origin": currentOrigin,
			"message":       "Invalid main server Tailscale HTTPS origin.",
		})
		return
	}
	localOrigin := "http://" + r.Host
	if r.TLS != nil {
		localOrigin = "https://" + r.Host
	}
	req := r.WithContext(context.WithValue(r.Context(), mobileProxyCtxKey{}, mobileProxyReqState{
		target:      target,
		localOrigin: localOrigin,
	}))
	if isStreamingProxyRequest(req) {
		p.streamProxy.ServeHTTP(w, req)
		return
	}
	p.bufferedProxy.ServeHTTP(w, req)
}

func newMobileMainServerProxyHandler(getOrigin func() string, clientOverride *http.Client) http.Handler {
	transport := &wsAwareTransport{
		httpTransport: cloneTLSTransportForProxy(clientOverride, true),
		wsTransport:   cloneTLSTransportForProxy(clientOverride, false),
	}
	buildProxy := func(flushInterval time.Duration) *httputil.ReverseProxy {
		return &httputil.ReverseProxy{
			FlushInterval: flushInterval,
			Transport:     transport,
			Rewrite: func(pr *httputil.ProxyRequest) {
				state, ok := pr.In.Context().Value(mobileProxyCtxKey{}).(mobileProxyReqState)
				if !ok || state.target == nil {
					return
				}
				pr.SetURL(state.target.targetURL)
				pr.Out.Host = state.target.targetURL.Host
				forwardMobileCookies(pr.In, pr.Out, state.target.cookieSuffix)
				pr.Out.Header.Del("X-Forwarded-For")
				pr.Out.Header.Del("X-Forwarded-Host")
				pr.Out.Header.Del("X-Forwarded-Proto")
				pr.Out.Header.Del("Forwarded")
				if orig := pr.In.Header.Get("Origin"); orig != "" {
					if rewritten, ok := rewriteLoopbackOriginHeader(orig, state.localOrigin, state.target.targetSchemeHost); ok {
						pr.Out.Header.Set("Origin", rewritten)
					}
				}
				if ref := pr.In.Header.Get("Referer"); ref != "" {
					if rewritten, ok := rewriteLoopbackOriginHeader(ref, state.localOrigin, state.target.targetSchemeHost); ok {
						pr.Out.Header.Set("Referer", rewritten)
					}
				}
			},
			ModifyResponse: func(resp *http.Response) error {
				if resp.Request != nil {
					if state, ok := resp.Request.Context().Value(mobileProxyCtxKey{}).(mobileProxyReqState); ok && state.target != nil {
						scopeMobileSetCookies(resp.Header, state.target.cookieSuffix)
					}
				}
				return nil
			},
			ErrorHandler: func(rw http.ResponseWriter, req *http.Request, _ error) {
				origin := ""
				if state, ok := req.Context().Value(mobileProxyCtxKey{}).(mobileProxyReqState); ok && state.target != nil {
					origin = state.target.origin
				}
				rpcutil.WriteJSON(rw, http.StatusServiceUnavailable, map[string]any{
					"error":         "tailscale_server_unreachable",
					"server_origin": origin,
					"message":       "Cannot reach main obserp server over Tailscale. Turn Tailscale VPN ON and retry.",
				})
			},
		}
	}
	return &mobileMainServerProxy{
		getOrigin:     getOrigin,
		bufferedProxy: buildProxy(0),
		streamProxy:   buildProxy(-1),
	}
}

func (rt *daemonRuntime) getTailscaleAIOrigin() string {
	if rt == nil {
		return defaultMobileTailscaleAIOrigin
	}
	rt.aiOriginMu.RLock()
	cur := rt.tailscaleAIOrigin
	rt.aiOriginMu.RUnlock()
	if cur == "" {
		return defaultMobileTailscaleAIOrigin
	}
	return cur
}

func (rt *daemonRuntime) setTailscaleAIOrigin(raw string) (string, error) {
	if rt == nil || !rt.mobileMode {
		return "", errors.New("ai: desktop mode is locked to loopback AI")
	}
	trimmed := strings.TrimSpace(raw)
	cleaned := defaultMobileTailscaleAIOrigin
	if trimmed != "" && !strings.EqualFold(trimmed, "default") {
		var err error
		cleaned, err = validateTailscaleAIOrigin(trimmed)
		if err != nil {
			return "", err
		}
	}
	if rt.dataDir != "" {
		target := filepath.Join(rt.dataDir, tailscaleAIOriginFilename)
		if err := os.MkdirAll(rt.dataDir, 0o700); err == nil {
			_ = os.WriteFile(target, []byte(cleaned+"\n"), 0o600)
		}
	}
	rt.aiOriginMu.Lock()
	rt.tailscaleAIOrigin = cleaned
	rt.aiOriginMu.Unlock()
	return cleaned, nil
}

// errMobileNoDirectAI: phones never call a model endpoint (no Tailscale AI relay);
// every AI request goes through the linked organisation server (mobile_ai_link.go).
var errMobileNoDirectAI = errors.New("ai: phones reach AI only through the linked organisation server")

type refuseAIRoundTripper struct{}

func (refuseAIRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errMobileNoDirectAI
}

func (rt *daemonRuntime) newAIHTTPClient(origin string, timeout time.Duration) *http.Client {
	if rt != nil && rt.mobileMode {
		return &http.Client{Timeout: timeout, Transport: refuseAIRoundTripper{}}
	}
	return newLoopbackHTTPClient(timeout)
}

func (rt *daemonRuntime) fetchTailscaleBackendAndModels(ctx context.Context, origin string) (localAIBackend, []localModelInfo, error) {
	openAIBackend := localAIBackend{Provider: "llamacpp", Protocol: "openai", Origin: origin}
	if models, err := fetchOpenAIModelsWithClient(ctx, origin, 5500*time.Millisecond, rt.newAIHTTPClient(origin, 6*time.Second)); err == nil {
		for _, m := range models {
			if strings.Contains(strings.ToLower(m.Name), "mlx") {
				openAIBackend.Provider = "mlx"
				break
			}
		}
		return openAIBackend, models, nil
	} else {
		return openAIBackend, nil, err
	}
}

func (rt *daemonRuntime) resolveAIBackendAndModels(ctx context.Context) (backend localAIBackend, models []localModelInfo, privacy string, reason string, err error) {
	if rt == nil || !rt.mobileMode {
		privacy = "on_device_loopback_only"
		b, bErr := rt.resolveLocalAIBackend(ctx)
		if bErr != nil {
			return localAIBackend{}, nil, privacy, "non_loopback_origin_refused", bErr
		}
		models, err = rt.fetchBackendModels(ctx, b)
		if err != nil {
			if bundle.DirectMLXOnly() && errors.Is(err, bundle.ErrLocalModelsDisabled) {
				return b, nil, privacy, "local_models_disabled", err
			}
			return b, nil, privacy, "loopback_unreachable", err
		}
		return b, models, privacy, "", nil
	}

	return localAIBackend{}, nil, "org_server_link", "ai_via_org_server", errMobileNoDirectAI
}

func (rt *daemonRuntime) handleAITailscaleConfig(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		ctx, _, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		if r.Method == http.MethodGet {
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"mobile_mode":      rt.mobileMode,
				"tailscale_origin": rt.getTailscaleAIOrigin(),
				"default_origin":   defaultMobileTailscaleAIOrigin,
			})
			return
		}
		if !rt.mobileMode {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
				"error": "desktop_loopback_locked",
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
		updated, err := rt.setTailscaleAIOrigin(req.Origin)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "invalid_tailscale_origin",
				"message": "Origin must be https://<node>.ts.net[:port] (private Tailscale HTTPS only).",
			})
			return
		}
		b, models, mErr := rt.fetchTailscaleBackendAndModels(ctx, updated)
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"tailscale_origin": updated,
			"provider":         b.Provider,
			"protocol":         b.Protocol,
			"available":        mErr == nil && len(models) > 0,
			"models_count":     len(models),
		})
	}
}

func isAllowedTailnetRelayEndpoint(method, rawPath string) bool {
	cleanPath := "/" + strings.Trim(strings.TrimSpace(rawPath), "/")
	switch method {
	case http.MethodGet, http.MethodHead:
		return cleanPath == "/v1/models" || cleanPath == "/health" || cleanPath == "/props"
	case http.MethodPost:
		return cleanPath == "/v1/chat/completions" || cleanPath == "/v1/embeddings"
	default:
		return false
	}
}

func newTailnetAIRelayHandler(upstreamOrigin, tokensPath string) (http.Handler, error) {
	u, err := url.Parse(strings.TrimSpace(upstreamOrigin))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !isLoopbackListenHost(u.Hostname()) {
		return nil, errors.New("relay: upstream AI origin must be loopback")
	}
	if strings.TrimSpace(tokensPath) == "" {
		return nil, errors.New("relay: device token file required")
	}
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			pr.Out.Host = u.Host
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del("Referer")
			pr.Out.Header.Del("Authorization")
		},
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxConnsPerHost:       8,
			MaxIdleConnsPerHost:   4,
			ResponseHeaderTimeout: 180 * time.Second,
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]string{
				"error": "ai_upstream_unavailable",
			})
		},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !aiRelayTokenValid(r, tokensPath) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="obserp-ai-relay"`)
			rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{
				"error": "device_token_required",
			})
			return
		}
		if !isAllowedTailnetRelayEndpoint(r.Method, r.URL.Path) {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
				"error": "tailnet_relay_forbidden",
			})
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, 8*1024*1024)
		}
		proxy.ServeHTTP(w, r)
	}), nil
}

func resolveRelayUpstreamOrigin(ctx context.Context) (string, error) {
	if rawAI := strings.TrimSpace(os.Getenv("AI_BASE_URL")); rawAI != "" {
		return validateLoopbackAIOrigin(rawAI, defaultLlamaOrigin)
	}
	if rawMLX := strings.TrimSpace(os.Getenv("MLX_HOST")); rawMLX != "" {
		return validateLoopbackAIOrigin(rawMLX, defaultMLXOrigin)
	}
	if probeLoopbackEndpointOK(ctx, defaultLlamaOrigin+"/v1/models") {
		return defaultLlamaOrigin, nil
	}
	if probeLoopbackEndpointOK(ctx, defaultMLXOrigin+"/v1/models") {
		return defaultMLXOrigin, nil
	}
	return defaultLlamaOrigin, nil
}

func runTailnetAIRelay(ctx context.Context, listenAddr, dataDir string) error {
	host, _, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if bundle.DirectMLXOnly() {
		return bundle.ErrDirectMLXOnly
	}
	if err != nil || !isLoopbackListenHost(host) {
		return fmt.Errorf("relay -ai-tailnet-relay must bind to loopback (got %q)", listenAddr)
	}
	if strings.TrimSpace(dataDir) == "" {
		return errors.New("relay: no data directory for device tokens")
	}
	tokensPath := aiRelayTokensPath(dataDir)
	upstream, err := resolveRelayUpstreamOrigin(ctx)
	if err != nil {
		return err
	}
	handler, err := newTailnetAIRelayHandler(upstream, tokensPath)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", strings.TrimSpace(listenAddr))
	if err != nil {
		return fmt.Errorf("relay listen failed: %w", err)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	fmt.Printf("READY RELAY http://%s -> %s (device token required, digests in %s)\n", ln.Addr().String(), upstream, tokensPath)
	_ = os.Stdout.Sync()
	if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return nil
}
