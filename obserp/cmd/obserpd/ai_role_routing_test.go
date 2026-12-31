package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Package tests must never probe the developer's real weights or model servers.
func TestMain(m *testing.M) {
	rolePlanFor = func(context.Context, *datafactory.Store) []datafactory.LocalRoleBackend {
		var plan []datafactory.LocalRoleBackend
		for _, role := range localAIRoles {
			plan = append(plan, datafactory.LocalRoleBackend{Role: role, Backend: "unavailable", Reason: "test_host_not_probed"})
		}
		return plan
	}
	// Test daemons must not contend for, or be refused by, this Mac's real model lock.
	acquireMachineChat = func() (io.Closer, error) { return io.NopCloser(nil), nil }
	// Daemons read this snapshot, not the live environment, so helpers that set variables
	// for a moment (shared_pg_test.go withEnv) never reach a parallel test's daemon.
	testProcessEnv = daemonEnvFromProcess()
	readProcessEnv = func() daemonEnv { return testProcessEnv }
	code := m.Run()
	if err := stopSharedPostgres(); err != nil {
		fmt.Fprintln(os.Stderr, "stop shared test PostgreSQL:", err)
		code = 1
	}
	os.Exit(code)
}

// TestRoleRoutingFollowsPlanAndServedModels covers each role decision: an MLX chat checkpoint
// is used only while a server has exactly that checkpoint loaded, a GGUF OCR model is not served
// until a llama.cpp server runs it, MLX embedding is served in-process, and ASR is reported but
// never dispatched.
func TestRoleRoutingFollowsPlanAndServedModels(t *testing.T) {
	env := *testEnv()
	env.AIBaseURL, env.MLXHost, env.AIProvider = "", "", ""
	chatDir, embedDir := t.TempDir(), t.TempDir()

	mlx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"`+chatDir+`"}]}`)
	}))
	defer mlx.Close()

	oldLlama, oldMLX := defaultLlamaOrigin, defaultMLXOrigin
	t.Cleanup(func() { defaultLlamaOrigin, defaultMLXOrigin = oldLlama, oldMLX })
	defaultLlamaOrigin, defaultMLXOrigin = closedLoopbackOrigin(t), mlx.URL

	rt := &daemonRuntime{dataFactory: datafactory.NewStore(t.TempDir()), env: env}
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{
		{Role: "chat", Backend: "mlx", Model: "mlx-community/Qwen3.8-27B-4bit", Path: chatDir, Reason: "mlx_model_loaded"},
		{Role: "embedding", Backend: "mlx", Model: "mlx-community/Qwen3-Embedding-4B-4bit-DWQ", Path: embedDir, Reason: "mlx_model_loaded"},
		{Role: "ocr", Backend: "llamacpp", Model: "qwen3.5:4b-q4_K_M", Source: "lmstudio", Reason: "mlx_weights_missing"},
		{Role: "vision", Backend: "mlx", Model: "mlx-community/Qwen3.8-27B-4bit", Path: chatDir},
		{Role: "asr", Backend: "unavailable", Reason: "mlx_audio_not_installed"},
	}
	rt.rolePlans.at = time.Now()
	ctx := context.Background()

	// Image chat reads with the vision checkpoint on the chat server, whatever the OCR role holds.
	if v := rt.routeRole(ctx, "vision", true); !v.Served || v.backend.Protocol != mlxVisionProtocol || v.Model != "mlx-community/Qwen3.8-27B-4bit" {
		t.Fatalf("vision should route to the MLX vision checkpoint: %+v", v)
	}

	chat := rt.routeRole(ctx, "chat", false)
	if !chat.Served || chat.backend.Provider != "mlx" || chat.backend.Origin != mlx.URL || chat.modelID != chatDir {
		t.Fatalf("chat should route to the MLX server holding the checkpoint: %+v", chat)
	}
	b, inv, model, why := rt.routedChatDefault(ctx, erpwire.Actor{})
	if model != chatDir || b.Provider != "mlx" || len(inv) != 1 || why != "" {
		t.Fatalf("routed chat default = %q %+v (%s)", model, b, why)
	}

	emb := rt.routeRole(ctx, "embedding", true)
	if !emb.Served || emb.backend.Protocol != mlxEmbedProtocol || emb.backend.ModelPath != embedDir {
		t.Fatalf("embedding should be served in-process from the MLX checkpoint: %+v", emb)
	}
	eb, call, label := rt.embeddingRoute(ctx)
	if eb != emb.backend || call != emb.Model || label != "mlx-community/Qwen3-Embedding-4B-4bit-DWQ" {
		t.Fatalf("ingest/query embedding decision = %+v %q %q", eb, call, label)
	}

	if ocr := rt.routeRole(ctx, "ocr", false); ocr.Served || ocr.Reason != "gguf_server_not_running" {
		t.Fatalf("a GGUF OCR model is served only by a running llama.cpp server: %+v", ocr)
	}

	status := rt.roleRoutingStatus(ctx)
	if len(status) != 6 || status[4].Role != "asr" || status[4].Served || status[4].Reason != "mlx_audio_not_installed" {
		t.Fatalf("ASR must be reported unavailable: %+v", status)
	}
	// ocr_ready follows the OCR role, not the vision one: the GGUF OCR model is not running yet.
	if ocrReady(status, false) || !ocrReady(status, true) {
		t.Fatalf("ocr_ready without a served OCR role: %+v", status)
	}
	if !ocrReady([]roleRoute{{Role: "ocr", Served: true}}, false) {
		t.Fatal("ocr_ready must be true when the OCR role resolves to an installed, trusted model")
	}

	// The MLX server loads another checkpoint: chat falls back.
	defaultMLXOrigin = closedLoopbackOrigin(t)
	if r := rt.routeRole(ctx, "chat", false); r.Served || r.Reason != "mlx_server_not_serving_checkpoint" {
		t.Fatalf("chat without a serving MLX server: %+v", r)
	}
	if _, _, m, why := rt.routedChatDefault(ctx, erpwire.Actor{}); m != "" || why != "mlx_server_not_serving_checkpoint" {
		t.Fatalf("fallback reason = %q, model %q", why, m)
	}

	// An operator-pinned provider wins over every role decision.
	rt.env.AIProvider = "llamacpp"
	if r := rt.routeRole(ctx, "ocr", false); r.Served || r.Reason != "ai_provider_pinned" {
		t.Fatalf("pinned provider must disable routing: %+v", r)
	}
}

func TestRoleRoutingDisabledOnMobileAndPendingPlan(t *testing.T) {
	t.Parallel()
	if r := (&daemonRuntime{mobileMode: true}).routeRole(context.Background(), "chat", true); r.Served || r.Reason != "role_plan_disabled" {
		t.Fatalf("mobile must use the shared server: %+v", r)
	}
	rt := &daemonRuntime{dataFactory: datafactory.NewStore(t.TempDir())}
	done := make(chan struct{})
	rt.rolePlans.running = done // a refresh is in flight
	if r := rt.routeRole(context.Background(), "chat", false); r.Served || r.Reason != "role_plan_pending" {
		t.Fatalf("non-blocking route during the first probe: %+v", r)
	}
	close(done)
}

func TestG22VisionRoute(t *testing.T) {
	env := testEnv()
	env.AIProvider = ""
	env.AIBaseURL = ""
	env.MLXHost = ""
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	owner := loginFixtureDaemon(t, ts, ts.Client())
	rt.rolePlans.mu.Lock()
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "vision", Backend: "mlx", Model: "local-picture", Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	rt.rolePlans.mu.Unlock()
	status := accountCaller(t, ts)(owner, "GET", "/api/v2/ai/status", nil, 200)
	if !slices.Contains(parseJSONStringSlice(status["vision_models"]), "local-picture") {
		t.Fatal(status["vision_models"], status["role_routing"])
	}
}
