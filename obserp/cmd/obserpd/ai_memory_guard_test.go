package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestModelLoadRefusedShowsThaiLineAndLogsSizes(t *testing.T) {
	buf := &lockedLog{} // other goroutines log through the shared logger while the test reads it
	prev := log.Writer()
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	code, msg, ok := modelLoadRefused(&datafactory.LowMemoryError{NeedGB: 20, AvailableGB: 12})
	if !ok || code != "insufficient_memory" || msg != lowMemoryMessageTH || !strings.Contains(buf.String(), "12 GB is free") {
		t.Fatalf("code=%q msg=%q log=%q", code, msg, buf.String())
	}
	if _, _, ok := modelLoadRefused(nil); ok {
		t.Fatal("a nil error was refused")
	}
}

func TestKBAskSurvivesUnloadedEmbedderAndLogs503Reason(t *testing.T) {
	env := testEnv()
	modelAns := "พนักงานมีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]"
	modelFail := false
	var chatModels []string
	kbMLXServer(t, env, &modelAns, &modelFail, &chatModels)
	// Clear AI_PROVIDER so routeRole("embedding", true) serves the in-process MLX embedder plan
	// while kbLocalBackend resolves the mock MLX chat server via MLX_HOST.
	env.AIProvider = ""

	embedPath := t.TempDir() // missing/untrusted model dir triggers embedder load refusal after unload
	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:            env,
		DataFactoryDir: t.TempDir(),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
			rt.rolePlans.mu.Lock()
			rt.rolePlans.plan = []datafactory.LocalRoleBackend{{
				Role:    "embedding",
				Backend: "mlx",
				Model:   "mlx-community/Qwen3-Embedding-4B-4bit-DWQ",
				Path:    embedPath,
			}}
			rt.rolePlans.at = time.Now()
			rt.rolePlans.mu.Unlock()
		},
	})
	rt.unloadIdleModels(time.Now(), 5*time.Minute, 2*time.Minute, memoryPressureCritical)

	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// Partial lexical coverage (~0.4) plus graph links survives an unloaded MLX embedder with HTTP 200.
	resp := kbAsk(t, ts, client, employee, "สิทธิลาพักร้อนประจำปีมีเงื่อนไขพิเศษอะไรบ้าง", "")
	if resp.Refused || resp.AnswerSource != "model" || len(resp.Citations) == 0 || len(resp.Related) == 0 {
		t.Fatalf("expected cited model answer with graph links when embedder unloaded, got %+v", resp)
	}
	if resp.DegradedNotice != kbUnloadedEmbedderLineTH {
		t.Fatalf("degraded_notice missing plain Thai degraded note %q: %+v", kbUnloadedEmbedderLineTH, resp)
	}
	if strings.Contains(resp.Answer, kbUnloadedEmbedderLineTH) {
		t.Fatalf("answer must not mix degraded note into prose: %q", resp.Answer)
	}
	if strings.ContainsAny(kbUnloadedEmbedderLineTH, "0123456789") || strings.Contains(kbUnloadedEmbedderLineTH, "GB") {
		t.Fatalf("technical detail in degraded Thai note: %q", kbUnloadedEmbedderLineTH)
	}

	// Any 503 on kb/ask must log its reason.
	buf := &lockedLog{} // other goroutines log through the shared logger while the test reads it
	prevLog := log.Writer()
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(prevLog) })

	origResolver := rt.actorResolver
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), erpwire.Actor{}, erpwire.ErrAuthUnavailable
	}
	t.Cleanup(func() { rt.actorResolver = origResolver })

	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/ask", map[string]any{"question": "ลาพักร้อน"}, employee)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when actorResolver returns ErrAuthUnavailable, got %d", res.StatusCode)
	}
	if !strings.Contains(buf.String(), "503") || !strings.Contains(buf.String(), erpwire.ErrAuthUnavailable.Error()) {
		t.Fatalf("503 path did not log reason: %q", buf.String())
	}
}

// D5 (item 268): kb/ask 46 s after a chat answer. Retrieval loaded the embedder and reranker, memory
// pressure rose to warning, the unloader dropped the idle chat and its reload was refused (34 of
// 35.35 GiB). The ask holds the chat it needs from its start, so it stays loaded.
func TestKBAskRightAfterChatKeepsTheChatLoaded(t *testing.T) {
	env := testEnv()
	answer := "พนักงานมีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]"
	fail := false
	var chatModels []string
	kbMLXServer(t, env, &answer, &fail, &chatModels)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	reloads := 0
	old := kbDemandChat
	t.Cleanup(func() { kbDemandChat = old })
	kbDemandChat = func(rt *daemonRuntime, ctx context.Context, _ erpwire.Actor, _ string) error {
		// Retrieval is done: one supervisor pass at warning, then the chat this ask needs.
		rt.unloadIdleModels(time.Now(), 5*time.Minute, 2*time.Minute, memoryPressureWarn)
		if rt.activeManagedRuntime() == nil {
			reloads++
			return &datafactory.LowMemoryError{NeedGB: 35.35, AvailableGB: 34}
		}
		return nil
	}
	for _, idle := range []time.Duration{46 * time.Second, 3 * time.Minute} {
		for rt.aiInUse.Load() != 0 { // the last ask's hold ends just after its reply
			time.Sleep(time.Millisecond)
		}
		rt.aiMu.Lock()
		rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: kbMLXChatModel, Origin: env.MLXHost, automatic: true, done: make(chan struct{})}
		rt.aiMu.Unlock()
		rt.aiLastUse.Store(time.Now().Add(-idle).UnixNano())
		resp := kbAsk(t, ts, client, employee, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
		if resp.AnswerSource != "model" || reloads != 0 || rt.activeManagedRuntime() == nil {
			t.Fatalf("chat idle %s: source=%q reloads=%d loaded=%t", idle, resp.AnswerSource, reloads, rt.activeManagedRuntime() != nil)
		}
	}
}
