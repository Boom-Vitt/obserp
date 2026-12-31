package bundle

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const modelIdleTimeout = 5 * time.Minute

// The group owns one request lease across chat, OCR and model management.
// Switching runtimes first reaps the previous owned child.
type modelRuntimes struct {
	gate    chan struct{}
	current *modelProxy
	proxies []*modelProxy
}

type modelProcess struct {
	kill     func()
	done     chan struct{}
	stopping bool
}

type modelProxy struct {
	group     *modelRuntimes
	server    *http.Server
	target    *url.URL
	transport *http.Transport
	command   func(string) (Command, error)
	run       Runner
	probe     string
	idle      time.Duration
	lastUsed  time.Time
	timer     *time.Timer
	process   *modelProcess
	closed    bool
}

func modelOrigin(raw, fallback string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		raw = fallback
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(raw, "\\\r\n\x00?#") || u.Host == "" {
		return nil, errors.New("inference requires a credential-free bare loopback origin")
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return nil, errors.New("inference requires a loopback origin")
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return nil, errors.New("inference requires a valid loopback port")
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	u.Host = net.JoinHostPort(host, port)
	u.Path = ""
	return u, nil
}

func newModelRuntimes() *modelRuntimes {
	return &modelRuntimes{gate: make(chan struct{}, 1)}
}

func (g *modelRuntimes) add(listener net.Listener, command func(string) (Command, error), probe string, run Runner, idle time.Duration) *modelProxy {
	if run == nil {
		run = defaultRunner
	}
	m := &modelProxy{group: g, command: command, probe: probe, run: run, idle: idle,
		transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, ResponseHeaderTimeout: 5 * time.Minute}}
	m.server = &http.Server{Handler: loopbackHTTPGuard(m), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	g.proxies = append(g.proxies, m)
	go func() { _ = m.server.Serve(listener) }()
	return m
}

func isLoopbackHostHeader(raw string) bool {
	if raw == "" {
		return false
	}
	host := raw
	if h, _, err := net.SplitHostPort(raw); err == nil {
		host = h
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

func isLoopbackPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Same rule as nativeAPIRequestGuard. Sec-Fetch-Mode alone is not a browser:
// Node's fetch (the ERP server) sends "Sec-Fetch-Mode: cors" on every request,
// while browsers always add Sec-Fetch-Site as well.
func isBrowserInferenceRequest(r *http.Request) bool {
	return r.Header.Get("Origin") != "" ||
		r.Header.Get("Sec-Fetch-Site") != "" ||
		r.Header.Get("Sec-Fetch-Dest") != "" ||
		r.Header.Get("Referer") != ""
}

func loopbackHTTPGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackPeer(r.RemoteAddr) || !isLoopbackHostHeader(r.Host) {
			http.Error(w, "unsupported local inference request", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (m *modelProxy) stop() error {
	if m.timer != nil {
		m.timer.Stop()
	}
	if m.process != nil {
		m.process.stopping = true
		m.process.kill()
		select {
		case <-m.process.done:
		case <-time.After(5 * time.Second):
			return errors.New("the previous inference process could not be reaped")
		}
		m.process = nil
	}
	m.transport.CloseIdleConnections()
	return nil
}

func (g *modelRuntimes) Close() {
	for _, m := range g.proxies {
		_ = m.server.Close()
	}
	g.gate <- struct{}{}
	defer func() { <-g.gate }()
	for _, m := range g.proxies {
		m.closed = true
		_ = m.stop()
	}
}

func (m *modelProxy) start(ctx context.Context) error {
	if m.process != nil {
		select {
		case <-m.process.done:
			m.process = nil
		default:
			if m.process.stopping {
				return errors.New("the previous inference process is still stopping")
			}
			return nil
		}
	}
	// Reserve a private child port. Only the lightweight proxy keeps the configured port.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return errors.New("could not allocate a private inference port")
	}
	address := listener.Addr().String()
	_ = listener.Close()
	cmd, err := m.command(address)
	if err != nil {
		return err
	}
	wait, kill, err := m.run(cmd)
	if err != nil {
		return errors.New("could not start the local inference runtime")
	}
	p := &modelProcess{kill: kill, done: make(chan struct{})}
	m.process = p
	m.target, _ = url.Parse("http://" + address)
	go func() { _ = wait(); close(p.done) }()
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	client := &http.Client{Transport: m.transport, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.target.String()+m.probe, nil)
		res, err := client.Do(req)
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			_ = m.stop()
			return errors.New("local inference startup was cancelled or timed out")
		case <-p.done:
			_ = m.stop()
			return errors.New("local inference runtime exited before it was ready")
		case <-tick.C:
		}
	}
}

func (m *modelProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := CheckLocalModels(); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if isBrowserInferenceRequest(r) || !modelProxyRequest(r, m.probe == "/health") {
		http.Error(w, "unsupported local inference request", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Minute)
	defer cancel()
	passive := r.Header.Get("X-Obserp-Runtime-Probe") == "1"
	if passive {
		select {
		case m.group.gate <- struct{}{}:
		default:
			http.Error(w, "runtime is busy", http.StatusServiceUnavailable)
			return
		}
	} else {
		select {
		case m.group.gate <- struct{}{}:
		case <-ctx.Done():
			return
		}
	}
	defer func() { <-m.group.gate }()
	if m.closed {
		http.Error(w, "local inference is stopped", http.StatusServiceUnavailable)
		return
	}
	if passive && (r.Method != "GET" || m.group.current != m || m.process == nil) {
		http.Error(w, "runtime is idle", http.StatusServiceUnavailable)
		return
	}
	if !passive && m.group.current != nil && m.group.current != m {
		if err := m.group.current.stop(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
	}
	if !passive {
		m.group.current = m
		if m.timer != nil {
			m.timer.Stop()
		}
		if err := m.start(ctx); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		defer func() {
			m.lastUsed = time.Now()
			m.timer = time.AfterFunc(m.idle, func() {
				m.group.gate <- struct{}{}
				defer func() { <-m.group.gate }()
				if time.Since(m.lastUsed) >= m.idle {
					_ = m.stop()
				}
			})
		}()
	}
	r = r.WithContext(ctx)
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	proxy := httputil.NewSingleHostReverseProxy(m.target)
	proxy.Transport = m.transport
	proxy.FlushInterval = -1
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "local inference request failed", http.StatusServiceUnavailable)
	}
	original := proxy.Director
	proxy.Director = func(req *http.Request) {
		original(req)
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		req.Header.Del("X-Obserp-Runtime-Probe")
		for name := range req.Header {
			lower := strings.ToLower(name)
			if lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-bbn-") || lower == "x-real-ip" || lower == "x-client-ip" || lower == "cf-connecting-ip" || lower == "true-client-ip" {
				req.Header.Del(name)
			}
		}
	}
	proxy.ServeHTTP(w, r)
}

func modelProxyRequest(r *http.Request, compatible bool) bool {
	if r.URL.RawQuery != "" || r.URL.RawPath != "" {
		return false
	}
	if compatible {
		return (r.Method == "GET" && (r.URL.Path == "/health" || r.URL.Path == "/v1/models")) || (r.Method == "POST" && r.URL.Path == "/v1/chat/completions")
	}
	switch r.Method + " " + r.URL.Path {
	case "HEAD /", "GET /", "GET /api/version", "GET /api/tags", "GET /api/ps", "POST /api/show", "POST /api/chat", "POST /api/generate", "POST /api/pull", "DELETE /api/delete", "GET /v1/models", "POST /v1/chat/completions", "POST /v1/audio/speech":
		return true
	}
	return false
}

func startModelRuntimes(layout Layout) (*modelRuntimes, error) {
	g := newModelRuntimes()
	if DirectMLXOnly() {
		return g, nil
	}
	if err := CheckLocalModels(); err != nil {
		if errors.Is(err, ErrLocalModelsDisabled) {
			return g, nil
		}
		return nil, err
	}
	add := func(origin *url.URL, command func(string) (Command, error), probe string) error {
		if modelListening(origin.Host) {
			return nil // An independent server keeps its existing lifecycle.
		}
		if origin.Scheme != "http" {
			return errors.New("managed inference requires an HTTP loopback origin")
		}
		listener, err := net.Listen("tcp", origin.Host)
		if err != nil {
			return errors.New("the inference proxy port is unavailable")
		}
		g.add(listener, command, probe, nil, modelIdleTimeout)
		return nil
	}
	var err error
	if strings.TrimSpace(os.Getenv("AI_PROVIDER")) == "llamacpp" && os.Getenv("OBSERP_LLAMA_MODEL") != "" {
		var origin *url.URL
		origin, err = modelOrigin(os.Getenv("AI_BASE_URL"), "http://127.0.0.1:8080")
		if err == nil {
			err = add(origin, func(address string) (Command, error) {
				return llamaCommand(layout, os.Getenv("OBSERP_LLAMA_MODEL"), strings.TrimSpace(os.Getenv("AI_MODEL")), address, DetectHardware)
			}, "/health")
		}
	}
	if err != nil {
		g.Close()
		return nil, err
	}
	return g, nil
}

func modelListening(address string) bool {
	conn, err := net.DialTimeout("tcp", address, 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

var inferenceModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,199}$`)

func llamaContextSize(h Hardware) int {
	switch {
	case h.RAMGB >= 24:
		return 32768
	case h.RAMGB >= 12:
		return 16384
	default:
		return 8192
	}
}

func llamaCommand(layout Layout, model, alias, address string, hardware func(context.Context) Hardware) (Command, error) {
	if !filepath.IsAbs(model) || strings.ContainsAny(model, "\x00\r\n") || !strings.EqualFold(filepath.Ext(model), ".gguf") || !inferenceModelID.MatchString(alias) || strings.Contains(alias, "..") {
		return Command{}, errors.New("managed llama.cpp requires an absolute GGUF path and a model alias")
	}
	f, err := os.Open(model)
	if err != nil {
		return Command{}, errors.New("the configured GGUF could not be opened")
	}
	defer f.Close()
	info, err := f.Stat()
	var magic [4]byte
	if err != nil || !info.Mode().IsRegular() {
		return Command{}, errors.New("the configured GGUF must be a regular file")
	}
	if _, err := io.ReadFull(f, magic[:]); err != nil || string(magic[:]) != "GGUF" {
		return Command{}, errors.New("the configured file is not a GGUF")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h := hardware(ctx)
	budget := h.RAMGB * 0.6
	if h.AvailableGB > 0 {
		budget = math.Min(budget, h.AvailableGB*0.8)
	}
	// shortcut: file-size overhead is an estimate; use measured peak memory for a vetted model catalog.
	if budget <= 0 || float64(info.Size())/gib*1.5+2 > budget {
		return Command{}, errors.New("managed llama.cpp startup refused by the estimated memory guard")
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return Command{}, errors.New("managed llama.cpp requires a private loopback port")
	}
	return Command{Name: filepath.Join(layout.Root, "llama", exeName("llama-server")), Args: []string{
		"--model", model, "--alias", alias, "--host", "127.0.0.1", "--port", port,
		"--ctx-size", strconv.Itoa(llamaContextSize(h)),
		"--flash-attn", "on", "-ctk", "q8_0", "-ctv", "q8_0",
		"--fit", "on", "--cache-prompt", "--cache-reuse", "256",
		"--parallel", "1", "--no-context-shift", "--offline", "--no-webui", "--log-disable",
	}, Env: modelProcessEnv(os.Environ())}, nil
}

// modelProcessEnv passes a model server only path, home and locale values, never cloud keys.
func modelProcessEnv(parent []string) []string {
	keep := map[string]bool{
		"PATH": true, "HOME": true, "TMPDIR": true, "LANG": true,
		"TEMP": true, "TMP": true, "SystemRoot": true,
		"USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
	}
	var env []string
	for _, item := range parent {
		if key, value, ok := strings.Cut(item, "="); ok && value != "" && keep[key] {
			env = append(env, item)
		}
	}
	slices.Sort(env)
	return env
}
