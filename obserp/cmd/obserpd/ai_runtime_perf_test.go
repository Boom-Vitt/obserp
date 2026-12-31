package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func TestQueuedResidentReusesSuccessfulProbe(t *testing.T) {
	var probes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
	}))
	defer srv.Close()
	m := &managedAIRuntime{Provider: "mlx", automatic: true, ModelID: "m", Origin: srv.URL, done: make(chan struct{})}
	rt := &daemonRuntime{aiManaged: m}
	rt.aiSeats.resident.Store(m)
	ensure := func() error {
		return rt.ensurePlannedChat(t.Context(), []datafactory.LocalRoleBackend{{Role: "chat", Backend: "mlx", Model: "m"}},
			func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error) {
				return nil, errors.New("unexpected start")
			})
	}
	rt.aiStartMu.Lock()
	done := make(chan error, 1)
	go func() { done <- ensure() }()
	waitForGoroutineIn(t, "ensurePlannedChat", "SemacquireMutex")
	// The lock holder has just completed readiness for this same process.
	m.healthyAt.Store(time.Now().UnixNano())
	rt.aiStartMu.Unlock()
	if err := <-done; err != nil || probes.Load() != 0 {
		t.Errorf("queued turn after readiness: err=%v extra probes=%d", err, probes.Load())
	}
	m.healthyAt.Store(time.Now().Add(-2 * aiHealthyFor).UnixNano())
	if err := ensure(); err != nil || probes.Load() != 1 {
		t.Errorf("expired readiness: err=%v probes=%d, want one total", err, probes.Load())
	}
}

func TestLocalInferenceReusesOnlyConnections(t *testing.T) {
	var requests atomic.Int32
	peers := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		peers <- r.RemoteAddr
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("an earlier request's state reached the model")
		}
		w.Header().Set("Set-Cookie", "session=previous")
		if r.URL.Path == "/health" {
			io.WriteString(w, "ok")
			return
		}
		var body struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 1 {
			t.Error("expected only this turn's message")
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, body.Messages[0].Content)
	}))
	defer srv.Close()
	rt := &daemonRuntime{}
	b := localAIBackend{Provider: "mlx", Protocol: "openai", Origin: srv.URL}
	call := func(ctx context.Context, prompt string) (string, error) {
		text, _, err := rt.runLocalSingleChat(ctx, b, "m", []map[string]any{{"role": "user", "content": prompt}}, nil, time.Second, nil)
		return text, err
	}
	if !probeLoopbackEndpointOK(t.Context(), srv.URL+"/health") {
		t.Fatal("health probe failed")
	}
	ctx := phiguard.Gate(t.Context())
	const otherUser = "33333333-3333-4333-8333-333333333333"
	const otherOrg = "44444444-4444-4444-8444-444444444444"
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, "a", erpwire.Owner)
	for _, actor := range []erpwire.Actor{
		owner,
		mustFrontierActor(t, otherUser, fixtureOrgID, "a", erpwire.Member),
		mustFrontierActor(t, fixtureUserID, otherOrg, "b", erpwire.Owner),
		owner,
	} {
		prompt := "org-" + actor.OrgID()[:1] + "/user-" + actor.UserID()[:1]
		if got, err := call(dataFactoryViewer(ctx, actor), prompt); err != nil || got != prompt {
			t.Fatalf("prompt %q got %q, %v", prompt, got, err)
		}
	}
	if _, err := call(ctx, "HN 651187"); !errors.Is(err, phiguard.ErrBlocked) {
		t.Errorf("gated request: %v", err)
	}
	rt.mobileMode = true
	if _, err := call(ctx, "mobile"); !errors.Is(err, errMobileNoDirectAI) {
		t.Errorf("mobile request: %v", err)
	}
	if requests.Load() != 5 {
		t.Fatalf("got %d requests, want one health and four independent chats", requests.Load())
	}
	unique := map[string]bool{}
	for range 5 {
		unique[<-peers] = true
	}
	if len(unique) != 1 {
		t.Fatalf("five sequential requests opened %d connections, want one", len(unique))
	}
}

func TestLocalInferenceStreamDeadlineAndCancel(t *testing.T) {
	for _, cancelEarly := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`)
			w.(http.Flusher).Flush()
			if cancelEarly {
				cancel()
			}
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
				t.Error("stream not disconnected")
			}
		}))
		b := localAIBackend{Provider: "mlx", Protocol: "openai", Origin: srv.URL}
		timeout, want := 100*time.Millisecond, context.DeadlineExceeded
		if cancelEarly {
			timeout, want = time.Second, context.Canceled
		}
		text, think, err := (&daemonRuntime{}).runLocalSingleChat(ctx, b, "m", nil, nil, timeout, map[string]any{"stream": true})
		cancel()
		srv.Close()
		if !errors.Is(err, want) || text != "" || think != "" {
			t.Errorf("got %q %q %v, want no partial answer and %v", text, think, err, want)
		}
	}
}

func TestStreamedInferenceFragments(t *testing.T) {
	for _, tools := range []bool{false, true} {
		checkStreamedInference(t, tools, 3, 1)
	}
}

func BenchmarkStreamedInference(b *testing.B) {
	for _, tools := range []bool{false, true} {
		b.Run(fmt.Sprintf("tools=%v", tools), func(b *testing.B) {
			checkStreamedInference(b, tools, 2048, b.N)
		})
	}
}

func checkStreamedInference(t testing.TB, tools bool, chunks, runs int) {
	t.Helper()
	line := `data: {"choices":[{"delta":{"content":"ไทย","reasoning_content":"ab","reasoning":"old"}}]}`
	if tools {
		line = `data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"ไทย"}},{"index":0,"function":{"arguments":"ab"}}]}}]}`
	}
	response := strings.Repeat(line+"\n", chunks)
	if tools {
		response += `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"x","function":{"name":"one"}},{"index":1,"id":"y","function":{"name":"two"}}]}}]}` + "\n"
	}
	response += "data: [DONE]\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, response)
	}))
	defer srv.Close()
	rt := &daemonRuntime{}
	b := localAIBackend{Provider: "mlx", Protocol: "openai", Origin: srv.URL}
	thai, ascii := strings.Repeat("ไทย", chunks), strings.Repeat("ab", chunks)
	for range runs {
		if tools {
			_, calls, failed := rt.streamOpenAIChatRound(t.Context(), b, "m", nil, "", 0, agent.RouteDecision{}, nil, func(map[string]any) {})
			if failed || len(calls) != 2 || calls[0] != (agentToolCall{ID: "x", Name: "one", Arguments: ascii}) || calls[1] != (agentToolCall{ID: "y", Name: "two", Arguments: thai}) {
				t.Fatal("interleaved tool calls changed")
			}
		} else {
			text, think, err := rt.runLocalSingleChat(t.Context(), b, "m", nil, nil, time.Second*5, map[string]any{"stream": true})
			if err != nil || text != thai || think != ascii {
				t.Fatalf("text or reasoning changed: %v", err)
			}
		}
	}
}
