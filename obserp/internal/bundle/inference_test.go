package bundle

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubModelRunner struct {
	starts atomic.Int32
	kills  atomic.Int32
	handle http.HandlerFunc
}

func (s *stubModelRunner) run(cmd Command) (func() error, func(), error) {
	listener, err := net.Listen("tcp", cmd.Name)
	if err != nil {
		return nil, nil, err
	}
	s.starts.Add(1)
	server := &http.Server{Handler: s.handle, ReadHeaderTimeout: time.Second}
	done := make(chan struct{})
	go func() { _ = server.Serve(listener); close(done) }()
	var once sync.Once
	return func() error { <-done; return nil }, func() {
		once.Do(func() { s.kills.Add(1); _ = server.Close() })
	}, nil
}

func stubModelProxy(t *testing.T, g *modelRuntimes, s *stubModelRunner, compatible bool, idle time.Duration) (*modelProxy, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	probe := "/api/version"
	if compatible {
		probe = "/health"
	}
	m := g.add(listener, func(address string) (Command, error) { return Command{Name: address}, nil }, probe, s.run, idle)
	return m, "http://" + listener.Addr().String()
}

func modelGET(t *testing.T, origin, path string) string {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Get(origin + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("model response: status %d, body %q, error %v", res.StatusCode, body, err)
	}
	return string(body)
}

func TestModelProxyDemandIdleAndRestart(t *testing.T) {
	s := &stubModelRunner{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"models":[]}`) }}
	g := newModelRuntimes()
	defer g.Close()
	_, origin := stubModelProxy(t, g, s, false, 30*time.Millisecond)
	if s.starts.Load() != 0 {
		t.Fatal("a model process was started without demand")
	}
	modelGET(t, origin, "/api/tags")
	modelGET(t, origin, "/api/tags")
	if s.starts.Load() != 1 {
		t.Fatal("requests did not reuse the owned process")
	}
	deadline := time.Now().Add(time.Second)
	for s.kills.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.kills.Load() != 1 {
		t.Fatal("idle process was not stopped")
	}
	modelGET(t, origin, "/api/tags")
	if s.starts.Load() != 2 {
		t.Fatal("idle process did not restart on demand")
	}
}

func TestModelProxyHoldsLeaseThroughBodyAndCancelsQueuedRequest(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s := &stubModelRunner{handle: func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/chat" {
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = io.WriteString(w, "ready")
	}}
	g := newModelRuntimes()
	defer g.Close()
	_, origin := stubModelProxy(t, g, s, false, 25*time.Millisecond)
	finished := make(chan error, 1)
	go func() {
		res, err := http.Post(origin+"/api/chat", "application/json", strings.NewReader(`{}`))
		if err == nil {
			_, err = io.ReadAll(res.Body)
			_ = res.Body.Close()
		}
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach stub")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", origin+"/api/tags", nil)
	res, err := http.DefaultClient.Do(req)
	if res != nil {
		_ = res.Body.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) || s.starts.Load() != 1 || s.kills.Load() != 0 {
		t.Fatalf("queued cancellation/active lease: error %v, starts %d, kills %d", err, s.starts.Load(), s.kills.Load())
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestModelProxySwitchReapsPreviousRuntime(t *testing.T) {
	g := newModelRuntimes()
	defer g.Close()
	a := &stubModelRunner{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "llama") }}
	b := &stubModelRunner{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "compatible") }}
	_, first := stubModelProxy(t, g, a, false, time.Minute)
	_, second := stubModelProxy(t, g, b, true, time.Minute)
	modelGET(t, first, "/api/tags")
	modelGET(t, second, "/v1/models")
	if a.kills.Load() != 1 || b.starts.Load() != 1 {
		t.Fatal("switch did not stop the previous runtime")
	}
	modelGET(t, first, "/api/tags")
	if b.kills.Load() != 1 || a.starts.Load() != 2 {
		t.Fatal("switch back did not restart the first runtime")
	}
}

func TestModelProxyCrashRestarts(t *testing.T) {
	s := &stubModelRunner{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ready") }}
	g := newModelRuntimes()
	defer g.Close()
	m, origin := stubModelProxy(t, g, s, false, time.Minute)
	modelGET(t, origin, "/api/tags")
	// A client can read EOF before the handler releases its lease.
	g.gate <- struct{}{}
	p := m.process
	p.kill()
	<-p.done
	<-g.gate
	modelGET(t, origin, "/api/tags")
	if s.starts.Load() != 2 {
		t.Fatal("crashed process did not restart")
	}
}

func TestModelProxyCancelledStartupReapsChild(t *testing.T) {
	entered := make(chan struct{}, 1)
	s := &stubModelRunner{handle: func(w http.ResponseWriter, _ *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}}
	g := newModelRuntimes()
	defer g.Close()
	_, origin := stubModelProxy(t, g, s, false, time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", origin+"/api/tags", nil)
	result := make(chan error, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if res != nil {
			_ = res.Body.Close()
		}
		result <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("stub did not enter startup")
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("startup did not respect cancellation: %v", err)
	}
	g.gate <- struct{}{}
	defer func() { <-g.gate }()
	if s.starts.Load() != 1 || s.kills.Load() != 1 {
		t.Fatal("cancelled startup did not reap its owned child")
	}
}

func TestModelProxyPassiveProbeNeverStartsOrSwitches(t *testing.T) {
	g := newModelRuntimes()
	defer g.Close()
	a := &stubModelRunner{handle: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ready") }}
	b := &stubModelRunner{handle: a.handle}
	first, origin := stubModelProxy(t, g, a, false, time.Minute)
	second, _ := stubModelProxy(t, g, b, true, time.Minute)
	probe := func(m *modelProxy, path string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("X-Obserp-Runtime-Probe", "1")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w.Code
	}
	if probe(first, "/api/version") != 503 || a.starts.Load() != 0 {
		t.Fatal("passive discovery started a model runtime")
	}
	modelGET(t, origin, "/api/tags")
	g.gate <- struct{}{}
	<-g.gate
	if probe(second, "/v1/models") != 503 || b.starts.Load() != 0 || a.kills.Load() != 0 {
		t.Fatal("passive discovery switched runtimes")
	}
	if probe(first, "/api/version") != 200 {
		t.Fatal("passive discovery could not inspect the active runtime")
	}
}

func TestModelProxyForwardsRetainedSpeechWithoutCredentials(t *testing.T) {
	observed := make(chan *http.Request, 1)
	s := &stubModelRunner{handle: func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/audio/speech" {
			observed <- r.Clone(context.Background())
			w.Header().Set("Content-Type", "audio/wav")
		}
		_, _ = io.WriteString(w, "synthetic")
	}}
	g := newModelRuntimes()
	defer g.Close()
	_, origin := stubModelProxy(t, g, s, false, time.Minute)
	req, _ := http.NewRequest("POST", origin+"/v1/audio/speech", strings.NewReader(`{"input":"synthetic"}`))
	req.Header.Set("Authorization", "synthetic")
	req.Header.Set("Cookie", "synthetic")
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "X-BBN-Client-IP", "X-BBN-Proxy-Token"} {
		req.Header.Set(name, "synthetic")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 || string(body) != "synthetic" || res.Header.Get("Content-Type") != "audio/wav" {
		t.Fatalf("speech response was not forwarded: %v", err)
	}
	r := <-observed
	for _, name := range []string{"Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "X-BBN-Client-IP", "X-BBN-Proxy-Token"} {
		if r.Header.Get(name) != "" {
			t.Fatalf("%s reached the upstream runtime", name)
		}
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		t.Fatal("caller credentials reached the model runtime")
	}
}

func TestModelProxyRefusesBrowserAndUnknownRoutesBeforeStartup(t *testing.T) {
	g := newModelRuntimes()
	defer g.Close()
	s := &stubModelRunner{}
	m, origin := stubModelProxy(t, g, s, true, time.Minute)
	for _, path := range []string{"/v1/models?target=remote", "/api/pull", "/v1/chat/completions"} {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatalf("allowed %s", path)
		}
	}
	for _, header := range [][2]string{
		{"Origin", "https://untrusted.example"},
		{"Sec-Fetch-Site", "cross-site"},
		{"Sec-Fetch-Dest", "empty"},
		{"Referer", "https://untrusted.example/page"},
	} {
		req := httptest.NewRequest("GET", "/v1/models", nil)
		req.Header.Set(header[0], header[1])
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != 403 || s.starts.Load() != 0 {
			t.Fatalf("browser header %s reached model startup", header[0])
		}
	}
	// The ERP server's Node fetch sends Sec-Fetch-Mode: cors and nothing else browser-like.
	nodeReq := httptest.NewRequest("GET", "/v1/models", nil)
	nodeReq.Header.Set("Sec-Fetch-Mode", "cors")
	if isBrowserInferenceRequest(nodeReq) {
		t.Fatal("server-side fetch was treated as a browser request")
	}
	rebindReq, err := http.NewRequest("GET", origin+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	rebindReq.Host = "untrusted.example:8080"
	rebindRes, err := http.DefaultClient.Do(rebindReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rebindRes.Body.Close()
	if rebindRes.StatusCode != 403 || s.starts.Load() != 0 {
		t.Fatalf("non-loopback Host header reached model startup: %d", rebindRes.StatusCode)
	}
}

func TestModelRuntimeLeavesIndependentServerAlone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "independent") }))
	defer server.Close()
	t.Setenv("AI_PROVIDER", "llamacpp")
	t.Setenv("AI_BASE_URL", server.URL)
	t.Setenv("OBSERP_LLAMA_MODEL", filepath.Join(t.TempDir(), "model.gguf"))
	g, err := startModelRuntimes(Layout{})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.proxies) != 0 {
		t.Fatal("independent runtime was adopted")
	}
	g.Close()
	if modelGET(t, server.URL, "/") != "independent" {
		t.Fatal("independent server was changed")
	}
}

func TestLlamaCommandGuardsMemoryFilesAndArguments(t *testing.T) {
	root := t.TempDir()
	model := filepath.Join(root, "synthetic.gguf")
	if err := os.WriteFile(model, []byte("GGUFstub-only"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "llama"), 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "llama", exeName("llama-server"))
	if err := os.WriteFile(binary, []byte("stub-not-executable"), 0600); err != nil {
		t.Fatal(err)
	}
	hardware := func(context.Context) Hardware { return Hardware{RAMGB: 16, AvailableGB: 8} }
	cmd, err := llamaCommand(Layout{Root: root}, model, "chat", "127.0.0.1:18765", hardware)
	if err != nil || allowedBundleCommand(cmd) != nil {
		t.Fatalf("valid fixed command rejected: %v, %v", err, allowedBundleCommand(cmd))
	}
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"--ctx-size 16384", "--flash-attn on", "-ctk q8_0", "-ctv q8_0", "--fit on", "--cache-prompt", "--cache-reuse 256"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("llamaCommand missing %q in %q", want, joined)
		}
	}
	for _, tier := range []struct {
		ram  float64
		want string
	}{
		{8, "--ctx-size 8192"},
		{16, "--ctx-size 16384"},
		{32, "--ctx-size 32768"},
	} {
		tiered, err := llamaCommand(Layout{Root: root}, model, "chat", "127.0.0.1:18765", func(context.Context) Hardware {
			return Hardware{RAMGB: tier.ram, AvailableGB: tier.ram * 0.8}
		})
		if err != nil || !strings.Contains(strings.Join(tiered.Args, " "), tier.want) || allowedBundleCommand(tiered) != nil {
			t.Fatalf("RAM %.0f GB expected %q: err=%v args=%v", tier.ram, tier.want, err, tiered.Args)
		}
	}
	cmd.Args = append(cmd.Args, "--hf-repo", "not-allowed")
	if allowedBundleCommand(cmd) == nil {
		t.Fatal("extra runtime/download arguments accepted")
	}
	for _, h := range []Hardware{{}, {RAMGB: 1}, {RAMGB: 32, AvailableGB: 1}} {
		if _, err := llamaCommand(Layout{Root: root}, model, "chat", "127.0.0.1:18765", func(context.Context) Hardware { return h }); err == nil {
			t.Fatal("memory guard accepted unknown or insufficient memory")
		}
	}
	if _, err := llamaCommand(Layout{Root: root}, "relative.gguf", "chat", "127.0.0.1:18765", hardware); err == nil {
		t.Fatal("relative model accepted")
	}
	if err := os.WriteFile(model, []byte("not-a-model"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := llamaCommand(Layout{Root: root}, model, "chat", "127.0.0.1:18765", hardware); err == nil {
		t.Fatal("invalid GGUF accepted")
	}
}

func TestInferenceChildEnvAndOriginValidation(t *testing.T) {
	env, err := ChildEnv([]string{"AI_PROVIDER=vllm", "AI_BASE_URL=http://localhost:8080", "AI_MODEL=Local/Chat", "OPENAI_API_KEY=synthetic"}, "3100")
	if err != nil || !strings.Contains(strings.Join(env, "\n"), "AI_BASE_URL=http://127.0.0.1:8080") || !strings.Contains(strings.Join(env, "\n"), "AI_MODEL=Local/Chat") {
		t.Fatalf("provider configuration not forwarded: %v", err)
	}
	if strings.Contains(strings.Join(env, "\n"), "OPENAI_API_KEY") {
		t.Fatal("credential forwarded")
	}
	for _, origin := range []string{"http://remote.example:8080", "http://secret@127.0.0.1:8080", "http://127.0.0.1:8080/v1", "http://127.0.0.1:8080?", "http://127.0.0.1:8080#", "http://127.0.0.1:0"} {
		if _, err := ChildEnv([]string{"AI_BASE_URL=" + origin}, "3100"); err == nil {
			t.Fatalf("unsafe origin accepted: %s", origin)
		}
	}
}
