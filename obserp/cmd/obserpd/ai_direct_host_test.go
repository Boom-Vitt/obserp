package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

// A separate process activates exactly the policy used by the three entrypoints
// while allowing the portable provider tests to exercise other platforms.
func TestAppleSiliconRejectsLegacyRuntime(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon policy")
	}
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAppleSiliconRejectsLegacyRuntime$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ONLY=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	var hits atomic.Int64
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "legacy runtime contacted", 410)
	}))
	defer denied.Close()
	env := testEnv()
	env.AIBaseURL, env.MLXHost = denied.URL, denied.URL
	env.AIProvider = "llamacpp" // vllm is the one opt-in: TestAppleSiliconVLLMOptIn
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	defaultLlamaOrigin, defaultMLXOrigin, defaultVLLMOrigin = denied.URL, denied.URL, denied.URL
	// Legacy native runtimes that leave a marker if anything executes them.
	bin, marker := t.TempDir(), filepath.Join(t.TempDir(), "legacy-exec")
	stub := "#!/bin/sh\necho \"$0\" >> " + marker + "\nexit 1\n"
	ggml := filepath.Join(t.TempDir(), "ggml-large-v3.bin")
	if err := os.WriteFile(ggml, append([]byte("lmgg"), 0x9a, 0xca, 0, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bin, "audio"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"whisper-cli", "llama-server"} {
		if err := os.WriteFile(filepath.Join(bin, "audio", name), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("OBSERP_BUNDLE", bin)
	t.Setenv("OBSERP_WHISPER_MODEL", ggml)
	t.Setenv("OBSERP_LLAMA_SERVER", filepath.Join(bin, "audio", "llama-server"))
	rt, server := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: env})
	actor := loginFixtureDaemon(t, server, server.Client())
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "chat", Backend: "mlx", Model: datafactory.DefaultMLXChat, Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	png, err := os.ReadFile("testdata/direct_ocr/a.png")
	if err != nil {
		t.Fatal(err)
	}
	img := base64.StdEncoding.EncodeToString(png)
	clip, err := os.ReadFile("testdata/voice/question.m4a")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", server.URL+"/api/v2/ai/voice/transcribe", bytes.NewReader(clip))
	req.Header.Set("Origin", server.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "audio/mp4")
	req.AddCookie(actor)
	if res, err := server.Client().Do(req); err != nil || res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("voice without a trusted MLX speech checkpoint: %v %v", res, err)
	} else {
		res.Body.Close()
	}
	for _, tc := range []struct {
		path   string
		body   any
		status int // 0: any status; the call must still make zero legacy requests
	}{
		{"/api/v2/ai/ocr/scan", map[string]any{"image_base64": img, "filename": "r.png", "mode": "accounting"}, 422},
		{"/api/v2/ai/chat", map[string]any{"message": "อ่านใบเสร็จนี้", "image_base64": img}, 422},
		{"/api/v2/ai/rag/index", map[string]any{}, 0}, {"/api/v2/ai/rag/search", map[string]any{"query": "VAT"}, 0},
		{"/api/v2/ai/memories", map[string]any{"content": "ลูกค้าชอบใบกำกับภาษีอิเล็กทรอนิกส์"}, 0},
		{"/api/v2/ai/plan", map[string]any{"message": "สรุปยอดขาย"}, 0},
		{"/api/v2/ai/kb/ask", map[string]any{"question": "ลาพักร้อนได้กี่วัน"}, 0},
		{"/api/v2/ai/harness/status", nil, 0}, {"/api/v2/ai/tailscale", nil, 0},
		{"/api/v2/ai/data-factory/benchmark", map[string]any{"role_id": "erp_accountant"}, 0},
		{"/api/v2/ai/data-factory/advisor/analyze", map[string]any{}, 0},
		{"/api/v2/ai/status", nil, 200}, {"/api/v2/ai/models", nil, 200}, {"/api/v2/ai/ocr/engines", nil, 200},
		{"/api/v2/ai/chat", map[string]any{"message": "hello", "model": "qwen3.5:4b"}, 422},
		{"/api/v2/ai/chat", map[string]any{"message": "hello", "model": "obserp-df-000000000000-foreign"}, 403},
		{"/api/v2/ai/chat", map[string]any{"message": "hello", "bot_role_id": "erp_accountant"}, 403},
		{"/api/v2/ai/chat", map[string]any{"message": "hello"}, 422},
		{"/api/v2/ai/chat/warm", map[string]any{}, 200}, {"/api/v2/ai/chat/warm", nil, 405},
		{"/api/v2/ai/models/pull", map[string]any{"id": "x"}, 422},
		{"/api/v2/ai/runtime/start", map[string]any{"provider": "llamacpp", "model_id": "x"}, 422},
	} {
		method := "GET"
		if tc.body != nil {
			method = "POST"
		}
		before := hits.Load()
		res := doSameOriginReq(t, server.Client(), method, server.URL, tc.path, tc.body, actor)
		body := readAllClose(t, res)
		if tc.status != 0 && res.StatusCode != tc.status {
			t.Errorf("%s = %d, expected %d: %.200s", tc.path, res.StatusCode, tc.status, body)
		}
		if hits.Load() != before {
			t.Errorf("%s reached a legacy llama.cpp/vLLM origin", tc.path)
		}
	}
	rt.rolePlans.mu.Lock()
	rt.rolePlans.plan = append(rt.rolePlans.plan, datafactory.LocalRoleBackend{Role: "vision", Backend: "mlx", Model: "local-picture", Path: t.TempDir()})
	rt.rolePlans.at = time.Now()
	rt.rolePlans.mu.Unlock()
	directStatus := accountCaller(t, server)(actor, "GET", "/api/v2/ai/status", nil, 200)
	if names := parseJSONStringSlice(directStatus["vision_models"]); !slices.Contains(names, "local-picture") {
		t.Error(names, directStatus["role_routing"])
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	// A cached plan can outlive a disabled profile in integration tests. The
	// profile gate must win before an inventory failure suggests any provider.
	for _, model := range []string{"", datafactory.DefaultMLXChat, "qwen3.5:4b"} {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/v2/ai/chat", map[string]string{"message": "hello", "model": model}, actor)
		body := readAllClose(t, res)
		if res.StatusCode != 422 || !strings.Contains(string(body), "local_models_disabled") || strings.Contains(string(body), "llama.cpp") {
			t.Errorf("disabled chat %q %d %s", model, res.StatusCode, body)
		}
	}
	status := doSameOriginReq(t, server.Client(), "GET", server.URL, "/api/v2/ai/status", nil, actor)
	body := readAllClose(t, status)
	if status.StatusCode != 200 || !strings.Contains(string(body), `"default_model":""`) || !strings.Contains(string(body), `"reason":"local_models_disabled"`) {
		t.Errorf("disabled status %d %.1200s", status.StatusCode, body)
	}
	if rt.activeManagedRuntime() != nil {
		t.Fatal("navigation or denied request started a runtime")
	}
	if err := runTailnetAIRelay(context.Background(), "127.0.0.1:0", t.TempDir()); err != bundle.ErrDirectMLXOnly {
		t.Errorf("relay: %v", err)
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached deny fixture", hits.Load())
	}
	if ran, err := os.ReadFile(marker); err == nil {
		t.Errorf("legacy runtime executed: %s", ran)
	}
}

// AI_PROVIDER=vllm moves Apple Silicon text chat to the loopback vLLM server and nothing else.
func TestAppleSiliconVLLMOptIn(t *testing.T) {
	env := testEnv()
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon policy")
	}
	if os.Getenv("OBSERP_TEST_VLLM_OPTIN") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAppleSiliconVLLMOptIn$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_VLLM_OPTIN=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	var chats atomic.Int64
	vllm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
		case "/v1/models":
			writeOpenAIModels(w, datafactory.DefaultMLXChat)
		case "/v1/chat/completions":
			chats.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"from-vllm\"}}]}\n\ndata: [DONE]\n\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer vllm.Close()
	env.AIProvider = "vllm"
	env.AIBaseURL = vllm.URL
	env.MLXHost = ""
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	rt, server := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	actor := loginFixtureDaemon(t, server, server.Client())
	ask := func(method, path string, body any) (int, string) {
		res := doSameOriginReq(t, server.Client(), method, server.URL, path, body, actor)
		return res.StatusCode, string(readAllClose(t, res))
	}
	if code, body := ask("POST", "/api/v2/ai/chat", map[string]string{"message": "hello"}); code != 200 || !strings.Contains(body, "from-vllm") {
		t.Fatalf("chat = %d %.300s", code, body)
	}
	if code, body := ask("GET", "/api/v2/ai/status", nil); code != 200 || !strings.Contains(body, `"provider":"vllm"`) || strings.Contains(body, "direct_mlx_only") {
		t.Errorf("status = %d %.600s", code, body)
	}
	if rt.activeManagedRuntime() != nil {
		t.Error("an MLX chat server was started beside vLLM")
	}
	png, err := os.ReadFile("testdata/direct_ocr/a.png")
	if err != nil {
		t.Fatal(err)
	}
	// Even with an MLX vision checkpoint planned: reading it needs the MLX chat server.
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "ocr", Backend: "mlx", Model: datafactory.DefaultMLXChat, Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	before := chats.Load()
	img := base64.StdEncoding.EncodeToString(png)
	if code, body := ask("POST", "/api/v2/ai/chat", map[string]string{"message": "read it", "image_base64": img}); code != 422 || !strings.Contains(body, "mlx_vision_unavailable") {
		t.Errorf("image chat = %d %.300s", code, body)
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	if code, body := ask("POST", "/api/v2/ai/chat", map[string]string{"message": "hello"}); code != 422 || !strings.Contains(body, "local_models_disabled") {
		t.Errorf("disabled profile chat = %d %.300s", code, body)
	}
	if chats.Load() != before {
		t.Error("an image or a disabled profile reached vLLM")
	}
}
