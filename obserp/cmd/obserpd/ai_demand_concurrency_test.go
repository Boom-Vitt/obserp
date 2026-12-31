package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/agent"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

func TestConcurrentFirstChatSharesReadyChild(t *testing.T) {
	env := testEnv()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	defer func() { defaultMLXOrigin = old }()
	env.MLXHost = ""
	rt := &daemonRuntime{env: *env}
	defer rt.stopManagedAIRuntime()
	plan := []datafactory.LocalRoleBackend{{Role: "chat", Backend: "mlx", Model: "test", Path: t.TempDir()}}
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	start := func(ctx context.Context, _ datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedChatChild$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_MLX_PORT="+port)
		return cmd, nil
	}
	results := make(chan bool, 2)
	ensure := func() { rt.ensurePlannedChat(ctx, plan, start); results <- rt.activeManagedRuntime() != nil }
	go ensure()
	<-entered
	go ensure()
	select {
	case ready := <-results:
		close(release)
		<-results
		t.Fatalf("request completed before readiness (%v)", ready)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if !<-results || !<-results || calls.Load() != 1 {
		t.Fatal("concurrent requests did not share the ready runtime")
	}
}

func TestMLXAnswerBudgetProducesVisibleTextOrError(t *testing.T) {
	t.Parallel()
	for _, onlyReasoning := range []bool{true, false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var payload struct {
				Template map[string]bool `json:"chat_template_kwargs"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if toggle, present := payload.Template["enable_thinking"]; !present || toggle {
				t.Error("interactive budget allows hidden thinking to exhaust the answer")
			}
			if onlyReasoning {
				fmt.Fprintln(w, `data: {"choices":[{"delta":{"reasoning_content":"calculating"}}]}`)
			} else {
				fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"40286"}}]}`)
			}
			fmt.Fprintln(w, "data: [DONE]")
		}))
		var code any
		rt := &daemonRuntime{}
		text, _, failed := rt.streamOpenAIChatRound(t.Context(), localAIBackend{Provider: "mlx", Origin: server.URL}, "Qwen3", nil, "", 0, agent.RouteDecision{Tier: agent.TierHigh}, nil, func(ev map[string]any) {
			if ev["type"] == "error" {
				code = ev["code"]
			}
		})
		server.Close()
		if onlyReasoning && (!failed || code != "empty_model_response") || !onlyReasoning && (failed || text != "40286") {
			t.Errorf("text %q, failed %v, code %v", text, failed, code)
		}
	}
}
