package kernel

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

type sessionContextKey struct{}

// WithSession attaches the server-verified vault session, including tokens
// rotated by an auth handler during the current request.
func WithSession(ctx context.Context, session SessionTokens) context.Context {
	return context.WithValue(ctx, sessionContextKey{}, session)
}

// SessionFromContext retrieves the verified vault session attached by Server.
func SessionFromContext(ctx context.Context) (SessionTokens, bool) {
	if ctx == nil {
		return SessionTokens{}, false
	}
	s, ok := ctx.Value(sessionContextKey{}).(SessionTokens)
	if !ok || s.AccessToken == "" {
		return SessionTokens{}, false
	}
	return s, true
}

type allowedHostRule struct {
	host        string
	port        string
	requirePort bool
}

type prefixRoute struct {
	prefix  string
	handler http.Handler
}

// Config configures the obserpd front-door HTTP/WS router and security guards.
type Config struct {
	AllowedHosts   []string
	AllowedOrigins []string
	Vault          *CookieVault
	WSBus          *WSBus
	AllowWSConnect bool // allow ws(s)://connect-src in CSP when /ws is proxied externally
	Upstream       *url.URL
	NativeRoutes   map[string]http.Handler
	NativePrefixes map[string]http.Handler
	StaticSPA      http.Handler
	HTTPS          bool
	Now            func() time.Time
	// Refresh renews a session whose access token expired while its sealed refresh
	// token is still valid. Implementations must be safe for concurrent bursts of the
	// same session and wrap definitive denials in ErrInvalidSessionCookie; any other
	// error is treated as transient and leaves the cookie in place.
	Refresh func(ctx context.Context, expired SessionTokens) (SessionTokens, error)
}

// Server enforces Host DNS-rebinding protection, strict per-request CSP nonces,
// Fetch Metadata + Origin CSRF protection, anti-smuggling CookieVault session
// decoding, native Go routes, prefix routes, embedded SPA, /ws dispatch, and strangler proxying.
type Server struct {
	mu             sync.RWMutex
	hostRules      []allowedHostRule
	allowedOrigins map[string]struct{}
	vault          *CookieVault
	wsBus          *WSBus
	allowWSConnect bool
	proxy          *httputil.ReverseProxy
	nativeRoutes   map[string]http.Handler
	nativePrefixes []prefixRoute
	staticSPA      http.Handler
	https          bool
	now            func() time.Time
	refresh        func(ctx context.Context, expired SessionTokens) (SessionTokens, error)
}

// NewServer constructs an obserpd front-door handler with fail-closed defaults.
func NewServer(cfg Config) (*Server, error) {
	hosts := cfg.AllowedHosts
	if len(hosts) == 0 {
		hosts = []string{"127.0.0.1", "localhost", "[::1]"}
	}
	rules := make([]allowedHostRule, 0, len(hosts))
	for _, raw := range hosts {
		host, port, hasPort, err := parseHostToken(raw)
		if err != nil {
			return nil, err
		}
		rules = append(rules, allowedHostRule{
			host:        host,
			port:        port,
			requirePort: hasPort,
		})
	}
	origins := make(map[string]struct{}, len(cfg.AllowedOrigins))
	for _, raw := range cfg.AllowedOrigins {
		norm, err := normalizeOrigin(raw)
		if err != nil {
			return nil, err
		}
		origins[norm] = struct{}{}
	}
	var proxy *httputil.ReverseProxy
	if cfg.Upstream != nil {
		if cfg.Upstream.Scheme != "http" && cfg.Upstream.Scheme != "https" {
			return nil, errors.New("kernel: upstream URL must use http or https")
		}
		if cfg.Upstream.Host == "" || cfg.Upstream.User != nil {
			return nil, errors.New("kernel: invalid upstream URL")
		}
		target := *cfg.Upstream
		vaultName := ""
		if cfg.Vault != nil {
			vaultName = cfg.Vault.Name()
		}
		proxy = &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(&target)
				pr.Out.Host = pr.In.Host
				// Strip untrusted client forwarding headers before proxying upstream.
				pr.Out.Header.Del("X-Forwarded-For")
				pr.Out.Header.Del("X-Forwarded-Host")
				pr.Out.Header.Del("X-Forwarded-Proto")
				pr.Out.Header.Del("Forwarded")
				if sess, ok := SessionFromContext(pr.In.Context()); ok {
					// Keep opaque CookieVault contents out of upstream while passing
					// only the short-lived bearer access token (never RefreshToken).
					if vaultName != "" {
						stripCookieFromHeader(pr.Out.Header, vaultName)
					}
					pr.Out.Header.Set("Authorization", "Bearer "+sess.AccessToken)
				}
			},
		}
	}
	routes := make(map[string]http.Handler, len(cfg.NativeRoutes))
	for p, h := range cfg.NativeRoutes {
		if p == "" || p[0] != '/' || h == nil {
			return nil, errors.New("kernel: invalid native route")
		}
		routes[p] = h
	}
	prefixes := make([]prefixRoute, 0, len(cfg.NativePrefixes))
	for p, h := range cfg.NativePrefixes {
		if len(p) < 2 || p[0] != '/' || p[len(p)-1] != '/' || h == nil {
			return nil, errors.New("kernel: invalid native prefix route")
		}
		prefixes = append(prefixes, prefixRoute{prefix: p, handler: h})
	}
	sort.Slice(prefixes, func(i, j int) bool {
		if len(prefixes[i].prefix) != len(prefixes[j].prefix) {
			return len(prefixes[i].prefix) > len(prefixes[j].prefix)
		}
		return prefixes[i].prefix < prefixes[j].prefix
	})
	clock := cfg.Now
	if clock == nil {
		clock = time.Now
	}
	return &Server{
		hostRules:      rules,
		allowedOrigins: origins,
		vault:          cfg.Vault,
		wsBus:          cfg.WSBus,
		allowWSConnect: cfg.AllowWSConnect,
		proxy:          proxy,
		nativeRoutes:   routes,
		nativePrefixes: prefixes,
		staticSPA:      cfg.StaticSPA,
		https:          cfg.HTTPS,
		now:            clock,
		refresh:        cfg.Refresh,
	}, nil
}

// CanonicalHost validates rawHost against AllowedHosts and returns its canonical lowercase representation.
func (s *Server) CanonicalHost(rawHost string) (string, bool) {
	host, port, hasPort, err := parseHostToken(rawHost)
	if err != nil {
		return "", false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	matched := false
	for _, rule := range s.hostRules {
		if rule.host != host {
			continue
		}
		if rule.requirePort && (!hasPort || rule.port != port) {
			continue
		}
		matched = true
		break
	}
	if !matched {
		return "", false
	}
	return formatCanonicalHost(host, port, hasPort), true
}

// AllowOrigin registers an HTTPS origin (and its host) dynamically at runtime,
// e.g. immediately after enabling Tailscale Serve without restarting the server.
func (s *Server) AllowOrigin(rawOrigin string) error {
	norm, err := normalizeOrigin(rawOrigin)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(norm, "https://") {
		return errors.New("kernel: AllowOrigin requires https origin")
	}
	u, err := url.Parse(norm)
	if err != nil || u.Host == "" {
		return errors.New("kernel: invalid https origin")
	}
	host, port, hasPort, err := parseHostToken(u.Host)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.allowedOrigins == nil {
		s.allowedOrigins = make(map[string]struct{})
	}
	s.allowedOrigins[norm] = struct{}{}
	for _, existing := range s.hostRules {
		if existing.host == host && existing.requirePort == hasPort && existing.port == port {
			return nil
		}
	}
	s.hostRules = append(s.hostRules, allowedHostRule{
		host:        host,
		port:        port,
		requirePort: hasPort,
	})
	return nil
}

// CheckOrigin validates r's Origin header (plus Sec-Fetch-Site) against r's validated Host and AllowedOrigins.
func (s *Server) CheckOrigin(r *http.Request) bool {
	if r == nil {
		return false
	}
	canonicalHost, ok := s.CanonicalHost(r.Host)
	if !ok {
		return false
	}
	if !hasSameOriginFetchSite(r) {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return false
	}
	return s.isAllowedOrigin(origins[0], canonicalHost)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	nonce, err := NewNonce()
	if err != nil {
		http.Error(w, "entropy unavailable", http.StatusInternalServerError)
		return
	}

	// Guard 1: DNS rebinding Host validation before trusting any Host value.
	if len(r.Header.Values("Host")) > 1 {
		ApplySecurityHeaders(w.Header(), nonce, CSPOptions{HTTPS: s.https})
		http.Error(w, "multiple Host headers refused", http.StatusMisdirectedRequest)
		return
	}
	canonicalHost, ok := s.CanonicalHost(r.Host)
	if !ok {
		ApplySecurityHeaders(w.Header(), nonce, CSPOptions{HTTPS: s.https})
		http.Error(w, "untrusted Host header", http.StatusMisdirectedRequest)
		return
	}

	cspOpts := CSPOptions{HTTPS: s.https}
	if s.wsBus != nil || s.allowWSConnect {
		cspOpts.ConnectHost = canonicalHost
	}
	ApplySecurityHeaders(w.Header(), nonce, cspOpts)

	// Guard 2: Cookie vault extraction & duplicate-cookie smuggling check.
	ctx := WithCSPNonce(r.Context(), nonce)
	hasVaultCookie := false
	staleCookie := false
	var expired SessionTokens
	if s.vault != nil {
		sess, err := s.vault.ReadFromRequest(r, canonicalHost, s.now())
		if errors.Is(err, ErrDuplicateSessionCookie) {
			http.Error(w, "duplicate session cookie refused", http.StatusBadRequest)
			return
		}
		if errors.Is(err, ErrExpiredSessionCookie) {
			expired = sess
		}
		if err == nil {
			hasVaultCookie = true
			ctx = WithSession(ctx, sess)
		} else if !errors.Is(err, ErrNoSessionCookie) && len(r.Header.Values("Cookie")) > 0 {
			// Distinguish unrelated cookies vs tampered vault cookie: ReadFromRequest only
			// returns ErrInvalidSessionCookie / ErrExpiredSessionCookie when the vault cookie matched.
			hasVaultCookie = true
			staleCookie = true
		}
	}

	// Guard 3: CSRF / Fetch-Metadata / Cross-Site WebSocket Hijack protection.
	if !s.allowCSRF(r, canonicalHost, hasVaultCookie) {
		http.Error(w, "cross-origin request blocked", http.StatusForbidden)
		return
	}

	// Guard 4: transparent refresh of an expired access token, only after CSRF passed.
	// Tampered, unrefreshable, or denied cookies are cleared; a transient refresh failure
	// keeps the cookie for a retry. The native socket bus forwards Set-Cookie on its 101.
	if staleCookie && (!isWebSocketRequest(r) || (r.URL.Path == "/ws" && s.wsBus != nil)) {
		clearCookie := expired.RefreshToken == ""
		if !clearCookie && s.refresh != nil {
			fresh, err := s.refresh(ctx, expired)
			if err == nil {
				if err = s.vault.WriteCookie(w, fresh, canonicalHost); err == nil {
					ctx = WithSession(ctx, fresh)
				}
			}
			clearCookie = errors.Is(err, ErrInvalidSessionCookie)
			// Public pages and explicit sign-in/out must remain reachable during recovery.
			needsIdentity := strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/auth/logout" && r.URL.Path != "/api/auth/login"
			if err != nil && !clearCookie && (needsIdentity || r.URL.Path == "/ws") {
				log.Printf("kernel: %s %s: 503 (session refresh failed: %v)", r.Method, r.URL.Path, err)
				rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "auth_unavailable"})
				return
			}
		}
		if clearCookie {
			s.vault.ClearCookie(w)
		}
	}

	r = r.WithContext(ctx)
	if shouldGzipAPIResponse(r) {
		gzw := &apiGzipWriter{ResponseWriter: w}
		defer gzw.Close()
		w = gzw
	}
	if sess, ok := SessionFromContext(ctx); ok && sess.RefreshToken != "" && strings.HasPrefix(r.URL.Path, "/api/") && !isWebSocketRequest(r) {
		w = &sessionExpiryWriter{ResponseWriter: w, session: sess, request: r, now: s.now, admissionCookies: w.Header().Values("Set-Cookie")}
	}

	if r.URL.Path == "/healthz" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"ok":true,"kernel":"obserpd"}`))
		}
		return
	}

	if r.URL.Path == "/ws" {
		if s.wsBus == nil {
			http.NotFound(w, r)
			return
		}
		s.wsBus.ServeHTTP(w, r)
		return
	}

	if h, found := s.nativeRoutes[r.URL.Path]; found {
		h.ServeHTTP(w, r)
		return
	}

	for _, pr := range s.nativePrefixes {
		if strings.HasPrefix(r.URL.Path, pr.prefix) {
			pr.handler.ServeHTTP(w, r)
			return
		}
	}

	if s.staticSPA != nil && !strings.HasPrefix(r.URL.Path, "/api/") && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		s.staticSPA.ServeHTTP(w, r)
		return
	}

	if s.proxy != nil {
		s.proxy.ServeHTTP(w, r)
		return
	}

	http.NotFound(w, r)
}

func isWebSocketRequest(r *http.Request) bool {
	return r.URL.Path == "/ws" || strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func (s *Server) allowCSRF(r *http.Request, canonicalHost string, hasVaultCookie bool) bool {
	if isWebSocketRequest(r) {
		if !hasSameOriginFetchSite(r) {
			return false
		}
		origins := r.Header.Values("Origin")
		if len(origins) != 1 || !s.isAllowedOrigin(origins[0], canonicalHost) {
			return false
		}
		return true
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		if !hasSameOriginFetchSite(r) {
			// Allow top-level HTML document navigations (direct user entry, Wails wails:// ->
			// loopback splash handoff, OIDC redirects) while keeping /api/*, /ws, iframes, and
			// subresources fail-closed.
			if !s.isAllowedTopLevelNavigation(r) {
				return false
			}
		}
		// If an Origin header is explicitly sent on a safe request (e.g. XHR), still validate it.
		for _, origin := range r.Header.Values("Origin") {
			if !s.isAllowedOrigin(origin, canonicalHost) {
				return false
			}
		}
		return true
	}

	if !hasSameOriginFetchSite(r) {
		return false
	}

	origins := r.Header.Values("Origin")
	if len(origins) > 0 {
		for _, origin := range origins {
			if !s.isAllowedOrigin(origin, canonicalHost) {
				return false
			}
		}
		return true
	}
	referers := r.Header.Values("Referer")
	if len(referers) > 0 {
		for _, ref := range referers {
			refURL, err := url.Parse(ref)
			if err != nil {
				return false
			}
			origin := refURL.Scheme + "://" + refURL.Host
			if refURL.User != nil || !s.isAllowedOrigin(origin, canonicalHost) {
				return false
			}
		}
		return true
	}
	// If the caller relies on a browser vault cookie (or any Cookie header without Bearer),
	// a mutating request without Sec-Fetch-Site, Origin, or Referer is rejected fail-closed.
	if hasVaultCookie || len(r.Header.Values("Cookie")) > 0 {
		if len(r.Header.Values("Sec-Fetch-Site")) == 1 && strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")) == "same-origin" {
			return true
		}
		return false
	}
	return true
}

func (s *Server) isAllowedTopLevelNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if len(r.Header.Values("Origin")) > 0 {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" || r.URL.Path == "/healthz" {
		return false
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) != 1 {
		return false
	}
	site := strings.TrimSpace(sites[0])
	mode := strings.TrimSpace(r.Header.Get("Sec-Fetch-Mode"))
	dest := strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest"))

	switch site {
	case "none":
		if mode != "" && mode != "navigate" {
			return false
		}
		if dest != "" && dest != "document" {
			return false
		}
		return true
	case "cross-site", "same-site":
		// Allow top-level HTML document navigations only (e.g. Wails wails:// ->
		// loopback handoff, OIDC callback redirects, external links) when serving
		// the unauthenticated static SPA entrypoint. Never allow iframes, subresources,
		// /api/*, /ws, mutating methods, or upstream reverse proxies.
		if s.staticSPA == nil {
			return false
		}
		if mode != "navigate" || dest != "document" {
			return false
		}
		rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if rel != "" && rel != "." && rel != "index.html" && isStaticAssetRequest(rel) {
			return false
		}
		return true
	default:
		return false
	}
}

func (s *Server) isAllowedOrigin(rawOrigin, canonicalHost string) bool {
	norm, err := normalizeOrigin(rawOrigin)
	if err != nil {
		return false
	}
	expectedScheme := "http"
	if s.https {
		expectedScheme = "https"
	}
	if norm == expectedScheme+"://"+canonicalHost {
		return true
	}
	s.mu.RLock()
	_, explicit := s.allowedOrigins[norm]
	s.mu.RUnlock()
	return explicit
}

func normalizeOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "null") || hasControlBytes(raw) {
		return "", errors.New("kernel: invalid origin")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("kernel: invalid origin URL")
	}
	host, port, hasPort, err := parseHostToken(u.Host)
	if err != nil {
		return "", err
	}
	return strings.ToLower(u.Scheme) + "://" + formatCanonicalHost(host, port, hasPort), nil
}

func parseHostToken(raw string) (host, port string, hasPort bool, err error) {
	if raw == "" || len(raw) > 255 || hasControlBytes(raw) || strings.ContainsAny(raw, " \t/@\\?#") {
		return "", "", false, errors.New("kernel: invalid Host header")
	}
	if strings.HasPrefix(raw, "[") {
		if strings.Contains(raw, "]:") {
			h, p, splitErr := net.SplitHostPort(raw)
			if splitErr != nil || !validPort(p) {
				return "", "", false, errors.New("kernel: invalid IPv6 host:port")
			}
			addr, parseErr := netip.ParseAddr(h)
			if parseErr != nil || !addr.Is6() || addr.Zone() != "" {
				return "", "", false, errors.New("kernel: invalid IPv6 host")
			}
			return strings.ToLower(addr.String()), p, true, nil
		}
		if !strings.HasSuffix(raw, "]") {
			return "", "", false, errors.New("kernel: unclosed IPv6 host bracket")
		}
		addr, parseErr := netip.ParseAddr(raw[1 : len(raw)-1])
		if parseErr != nil || !addr.Is6() || addr.Zone() != "" {
			return "", "", false, errors.New("kernel: invalid IPv6 host")
		}
		return strings.ToLower(addr.String()), "", false, nil
	}
	if strings.Contains(raw, ":") {
		h, p, splitErr := net.SplitHostPort(raw)
		if splitErr != nil || h == "" || !validPort(p) || strings.Contains(h, ":") {
			return "", "", false, errors.New("kernel: invalid host:port")
		}
		return strings.ToLower(strings.TrimSuffix(h, ".")), p, true, nil
	}
	return strings.ToLower(strings.TrimSuffix(raw, ".")), "", false, nil
}

func validPort(p string) bool {
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n > 0
}

func formatCanonicalHost(host, port string, hasPort bool) string {
	formatted := host
	if strings.Contains(host, ":") {
		formatted = "[" + host + "]"
	}
	if hasPort {
		return formatted + ":" + port
	}
	return formatted
}

func stripCookieFromHeader(h http.Header, targetName string) {
	lines := h.Values("Cookie")
	if len(lines) == 0 {
		return
	}
	kept := make([]string, 0)
	for _, line := range lines {
		for part := range strings.SplitSeq(line, ";") {
			part = strings.Trim(part, " \t")
			if part == "" {
				continue
			}
			name, _, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			if strings.EqualFold(strings.Trim(name, " \t"), targetName) {
				continue
			}
			kept = append(kept, part)
		}
	}
	h.Del("Cookie")
	if len(kept) > 0 {
		h.Set("Cookie", strings.Join(kept, "; "))
	}
}

const apiGzipMinBytes = 1024

var apiGzipPool = sync.Pool{
	New: func() any {
		gz, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return gz
	},
}

func acceptsGzip(r *http.Request) bool {
	for _, header := range r.Header.Values("Accept-Encoding") {
		for item := range strings.SplitSeq(header, ",") {
			enc, params, hasParams := strings.Cut(item, ";")
			if !strings.EqualFold(strings.TrimSpace(enc), "gzip") {
				continue
			}
			if !hasParams {
				return true
			}
			rejected := false
			for param := range strings.SplitSeq(params, ";") {
				k, v, ok := strings.Cut(param, "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if q, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && q <= 0 {
						rejected = true
					}
				}
			}
			if !rejected {
				return true
			}
		}
	}
	return false
}

func addVaryAcceptEncoding(h http.Header) {
	for _, v := range h.Values("Vary") {
		for part := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "Accept-Encoding") {
				return
			}
		}
	}
	h.Add("Vary", "Accept-Encoding")
}

func isGzippableJSONContentType(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	mediaType = strings.ToLower(mediaType)
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

func shouldGzipAPIResponse(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/") || r.Method == http.MethodHead || isWebSocketRequest(r) {
		return false
	}
	if r.Header.Get("Range") != "" || strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
		return false
	}
	return acceptsGzip(r)
}

type apiGzipState uint8

const (
	apiGzipPending apiGzipState = iota
	apiGzipPassthrough
	apiGzipActive
)

// apiGzipWriter lazily gzips >1 KB JSON API responses while passing non-JSON, SSE,
// NDJSON, small responses, Flush, and Hijack straight through without buffering.
type apiGzipWriter struct {
	http.ResponseWriter
	state       apiGzipState
	status      int
	wroteHeader bool
	hijacked    bool
	buf         []byte
	gz          *gzip.Writer
}

func (w *apiGzipWriter) WriteHeader(status int) {
	if status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
	h := w.Header()
	if status == http.StatusNoContent || status == http.StatusNotModified ||
		h.Get("Content-Encoding") != "" || !isGzippableJSONContentType(h.Get("Content-Type")) {
		w.state = apiGzipPassthrough
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if clStr := h.Get("Content-Length"); clStr != "" {
		if cl, err := strconv.ParseInt(clStr, 10, 64); err == nil {
			if cl <= apiGzipMinBytes {
				w.state = apiGzipPassthrough
				w.ResponseWriter.WriteHeader(status)
				return
			}
			w.startGzip()
			return
		}
	}
}

func (w *apiGzipWriter) startGzip() {
	w.state = apiGzipActive
	h := w.Header()
	addVaryAcceptEncoding(h)
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
	w.ResponseWriter.WriteHeader(w.status)
	gz := apiGzipPool.Get().(*gzip.Writer)
	gz.Reset(w.ResponseWriter)
	w.gz = gz
}

func (w *apiGzipWriter) flushPendingPassthrough() error {
	w.state = apiGzipPassthrough
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(w.status)
	if len(w.buf) > 0 {
		buf := w.buf
		w.buf = nil
		_, err := w.ResponseWriter.Write(buf)
		return err
	}
	return nil
}

func (w *apiGzipWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	switch w.state {
	case apiGzipPassthrough:
		return w.ResponseWriter.Write(p)
	case apiGzipActive:
		return w.gz.Write(p)
	default:
		if len(w.buf)+len(p) <= apiGzipMinBytes {
			w.buf = append(w.buf, p...)
			return len(p), nil
		}
		w.startGzip()
		if len(w.buf) > 0 {
			buf := w.buf
			w.buf = nil
			if _, err := w.gz.Write(buf); err != nil {
				return 0, err
			}
		}
		return w.gz.Write(p)
	}
}

func (w *apiGzipWriter) Flush() {
	switch w.state {
	case apiGzipPending:
		_ = w.flushPendingPassthrough()
	case apiGzipActive:
		_ = w.gz.Flush()
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *apiGzipWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.state = apiGzipPassthrough
		w.hijacked = true
	}
	return conn, rw, err
}

func (w *apiGzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *apiGzipWriter) Close() {
	if w.hijacked {
		return
	}
	switch w.state {
	case apiGzipActive:
		if w.gz != nil {
			_ = w.gz.Close()
			w.gz.Reset(io.Discard)
			apiGzipPool.Put(w.gz)
			w.gz = nil
		}
	case apiGzipPending:
		if w.wroteHeader {
			_ = w.flushPendingPassthrough()
		}
	}
}
