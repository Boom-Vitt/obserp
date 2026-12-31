package main

import (
	"bufio"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Task 0.2 (owner decision 2026-12-06): the tailnet AI relay refuses every request without a valid device token.
func TestTailnetAIRelayRequiresDeviceToken(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	var forwardedAuth atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "" {
			forwardedAuth.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"mlx-community/Qwen3.5-9B-MLX-4bit"}]}`)
	}))
	defer upstream.Close()

	data := filepath.Join(t.TempDir(), "pg")
	token, err := addAIRelayDeviceToken(data, "boom iphone")
	if err != nil {
		t.Fatal(err)
	}
	tokens := aiRelayTokensPath(data)
	info, err := os.Stat(tokens)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token file %v: %v", info, err)
	}
	if raw, _ := os.ReadFile(tokens); strings.Contains(string(raw), token) || !strings.Contains(string(raw), " boom-iphone\n") {
		t.Fatalf("token file must hold only a labelled digest: %q", raw)
	}

	relay, err := newTailnetAIRelayHandler(upstream.URL, tokens)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(relay)
	defer srv.Close()
	call := func(method, path, auth string) int {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(`{}`))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}

	for _, auth := range []string{"", "Bearer", "Bearer ", "Bearer not-a-device-token", "Basic " + token, token, "Bearer " + token + "x"} {
		for _, req := range [][2]string{{http.MethodGet, "/v1/models"}, {http.MethodPost, "/v1/chat/completions"}, {http.MethodPost, "/api/pull"}} {
			if code := call(req[0], req[1], auth); code != http.StatusUnauthorized {
				t.Errorf("%s %s with %q = %d, want 401", req[0], req[1], auth, code)
			}
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%d refused requests reached the model server", hits.Load())
	}

	if code := call(http.MethodGet, "/v1/models", "Bearer "+token); code != http.StatusOK {
		t.Fatalf("valid device token = %d, want 200", code)
	}
	if code := call(http.MethodGet, "/v1/models", "bearer "+token); code != http.StatusOK {
		t.Fatalf("auth scheme is case-insensitive, got %d", code)
	}
	if forwardedAuth.Load() {
		t.Fatal("the device token was forwarded to the model server")
	}
	if code := call(http.MethodPost, "/api/pull", "Bearer "+token); code != http.StatusForbidden {
		t.Fatalf("a device token still only reaches inference endpoints, got %d", code)
	}

	// Deleting the line revokes the device on its next request.
	if err := os.WriteFile(tokens, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := call(http.MethodGet, "/v1/models", "Bearer "+token); code != http.StatusUnauthorized {
		t.Fatalf("revoked device token = %d, want 401", code)
	}
}

// The relay is published on its own port, never Ollama's 11434 or 11435; TestZeroOllamaPolicy keeps those ports out of every Go default.
func TestTailnetAIRelayNeverUsesOllamaPorts(t *testing.T) {
	t.Parallel()
	for _, port := range []string{"11434", "11435"} {
		if tailscaleAIRelayPort == port || strings.HasSuffix(defaultMobileTailscaleAIOrigin, ":"+port) {
			t.Fatalf("relay published on Ollama's port %s (%s)", port, defaultMobileTailscaleAIOrigin)
		}
	}
	if !strings.HasSuffix(defaultMobileTailscaleAIOrigin, ":"+tailscaleAIRelayPort) {
		t.Fatalf("default AI origin %s is not on the relay port %s", defaultMobileTailscaleAIOrigin, tailscaleAIRelayPort)
	}
}

func TestTailnetProxyTransportTLSReuseAndIdleTimeout(t *testing.T) {
	t.Parallel()
	for _, allowH2 := range []bool{true, false} {
		tr := cloneTLSTransportForProxy(nil, allowH2)
		if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion != tls.VersionTLS13 {
			t.Fatalf("allowH2=%v: expected TLS 1.3 MinVersion, got %+v", allowH2, tr.TLSClientConfig)
		}
		if tr.TLSClientConfig.ClientSessionCache == nil {
			t.Fatalf("allowH2=%v: expected non-nil ClientSessionCache for TLS 1.3 session reuse", allowH2)
		}
		if tr.IdleConnTimeout <= 0 {
			t.Fatalf("allowH2=%v: expected IdleConnTimeout > 0, got %v", allowH2, tr.IdleConnTimeout)
		}
	}

	origTLS := &tls.Config{MinVersion: tls.VersionTLS12}
	origTr := &http.Transport{TLSClientConfig: origTLS}
	cloned := cloneTLSTransportForProxy(&http.Client{Transport: origTr}, true)
	if cloned.TLSClientConfig.MinVersion != tls.VersionTLS13 {
		t.Fatalf("cloned transport must enforce TLS 1.3, got %v", cloned.TLSClientConfig.MinVersion)
	}
	if cloned.TLSClientConfig.ClientSessionCache == nil {
		t.Fatal("cloned transport must set ClientSessionCache")
	}
	if cloned.IdleConnTimeout <= 0 {
		t.Fatalf("cloned transport must set IdleConnTimeout > 0, got %v", cloned.IdleConnTimeout)
	}
	if origTLS.ClientSessionCache != nil || origTLS.MinVersion != tls.VersionTLS12 {
		t.Fatal("cloneTLSTransportForProxy must not mutate caller's TLSClientConfig")
	}
}

func TestTailnetMobileProxyHoistsReverseProxyAndStreamsImmediately(t *testing.T) {
	t.Parallel()
	releaseSSE := make(chan struct{})
	releaseChat := make(chan struct{})
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/items":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true,"items":[1,2,3]}`)
		case "/api/v2/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "data: first\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-releaseSSE:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, "data: second\n\n")
			w.(http.Flusher).Flush()
		case "/api/v2/ai/chat":
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "{\"delta\":\"chunk1\"}\n")
			w.(http.Flusher).Flush()
			select {
			case <-releaseChat:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, "{\"delta\":\"chunk2\"}\n")
			w.(http.Flusher).Flush()
		default:
			http.NotFound(w, r)
		}
	}))
	upstream.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	upstream.StartTLS()
	defer upstream.Close()

	var currentOrigin atomic.Value
	currentOrigin.Store(upstream.URL)
	proxyHandler := newMobileMainServerProxyHandler(func() string {
		return currentOrigin.Load().(string)
	}, upstream.Client())
	hoisted, ok := proxyHandler.(*mobileMainServerProxy)
	if !ok || hoisted.bufferedProxy == nil || hoisted.streamProxy == nil {
		t.Fatalf("expected hoisted *mobileMainServerProxy with buffered & stream proxies, got %T", proxyHandler)
	}
	if hoisted.bufferedProxy.FlushInterval != 0 {
		t.Fatalf("regular proxy must not force FlushInterval=-1, got %v", hoisted.bufferedProxy.FlushInterval)
	}
	if hoisted.streamProxy.FlushInterval != -1 {
		t.Fatalf("streaming proxy must keep FlushInterval=-1, got %v", hoisted.streamProxy.FlushInterval)
	}
	proxySrv := httptest.NewServer(proxyHandler)
	defer proxySrv.Close()

	// 1. Regular JSON request succeeds through hoisted buffered proxy.
	res, err := proxySrv.Client().Get(proxySrv.URL + "/api/v2/items")
	if err != nil {
		t.Fatalf("GET /api/v2/items: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("unexpected JSON response: %d %s", res.StatusCode, body)
	}

	// 2. SSE stream flushes chunk 1 immediately before upstream emits chunk 2.
	sseReq, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/api/v2/events", nil)
	sseReq.Header.Set("Accept", "text/event-stream")
	sseClient := &http.Client{Timeout: 3 * time.Second}
	sseRes, err := sseClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/v2/events: %v", err)
	}
	defer sseRes.Body.Close()
	sseReader := bufio.NewReader(sseRes.Body)
	line1, err := sseReader.ReadString('\n')
	if err != nil || strings.TrimSpace(line1) != "data: first" {
		t.Fatalf("expected immediate SSE chunk 1, got %q err=%v", line1, err)
	}
	close(releaseSSE)
	restSSE, _ := io.ReadAll(sseReader)
	if !strings.Contains(string(restSSE), "data: second") {
		t.Fatalf("expected SSE chunk 2, got %q", restSSE)
	}

	// 3. NDJSON /api/v2/ai/chat stream flushes chunk 1 immediately before chunk 2.
	chatReq, _ := http.NewRequest(http.MethodPost, proxySrv.URL+"/api/v2/ai/chat", strings.NewReader(`{}`))
	chatRes, err := sseClient.Do(chatReq)
	if err != nil {
		t.Fatalf("POST /api/v2/ai/chat: %v", err)
	}
	defer chatRes.Body.Close()
	chatReader := bufio.NewReader(chatRes.Body)
	chatLine1, err := chatReader.ReadString('\n')
	if err != nil || !strings.Contains(chatLine1, `"chunk1"`) {
		t.Fatalf("expected immediate chat chunk 1, got %q err=%v", chatLine1, err)
	}
	close(releaseChat)
	restChat, _ := io.ReadAll(chatReader)
	if !strings.Contains(string(restChat), `"chunk2"`) {
		t.Fatalf("expected chat chunk 2, got %q", restChat)
	}

	// 4. Switching getOrigin() dynamically updates the cached target without recreating proxies.
	upstream2 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"server":"two"}`)
	}))
	upstream2.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	upstream2.StartTLS()
	defer upstream2.Close()

	// Share trust roots for both test TLS servers via a transport that skips verify in this test.
	prevTr := upstream.Client().Transport.(*http.Transport).Clone()
	prevTr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
	switchProxy := newMobileMainServerProxyHandler(func() string {
		return currentOrigin.Load().(string)
	}, &http.Client{Transport: prevTr})
	switchSrv := httptest.NewServer(switchProxy)
	defer switchSrv.Close()

	currentOrigin.Store(upstream2.URL)
	res2, err := switchSrv.Client().Get(switchSrv.URL + "/api/v2/items")
	if err != nil {
		t.Fatalf("GET after origin switch: %v", err)
	}
	body2, _ := io.ReadAll(res2.Body)
	_ = res2.Body.Close()
	if res2.StatusCode != http.StatusOK || !strings.Contains(string(body2), `"server":"two"`) {
		t.Fatalf("expected switched upstream response, got %d %s", res2.StatusCode, body2)
	}
}

func TestG22RelayHTTP2HealthChecks(t *testing.T) {
	original := &http.Transport{HTTP2: &http.HTTP2Config{PingTimeout: time.Minute}, Protocols: new(http.Protocols)}
	original.Protocols.SetHTTP2(true)
	for _, client := range []*http.Client{nil, {Transport: original}} {
		tr := cloneTLSTransportForProxy(client, true)
		if tr.HTTP2 == nil || tr.HTTP2.SendPingTimeout != 30*time.Second || tr.HTTP2.PingTimeout != 15*time.Second || tr.Protocols == nil || !tr.Protocols.HTTP2() || !tr.Protocols.HTTP1() {
			t.Errorf("relay HTTP/2 config %+v, protocols %v", tr.HTTP2, tr.Protocols)
		}
		ws := cloneTLSTransportForProxy(client, false)
		if ws.Protocols == nil || !ws.Protocols.HTTP1() || ws.Protocols.HTTP2() {
			t.Errorf("websocket protocols %v", ws.Protocols)
		}
	}
	if original.HTTP2.PingTimeout != time.Minute || original.Protocols.HTTP1() {
		t.Fatal("modified the original client")
	}
}
