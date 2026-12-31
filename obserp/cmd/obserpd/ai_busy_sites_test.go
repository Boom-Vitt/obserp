package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// TestAIBusyStopsEveryModelCall: ai_busy from the seat queue is a precondition of every model call
// that demands a seat. The server is up for other users, so a site that drops the refusal reaches
// it past the user's three places and the line's cap (fix-r2). A new demand site is one more row.
func TestAIBusyStopsEveryModelCall(t *testing.T) {
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		// The host inference policy is process-wide; apply it in a child so other tests keep theirs.
		cmd := exec.Command(os.Args[0], "-test.run=^TestAIBusyStopsEveryModelCall$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ONLY=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	env := testEnv()
	env.AIProvider, env.MLXHost = "mlx", ""
	bundle.ApplyHostInferencePolicy()
	if !bundle.DirectMLXChatFor(env.AIProvider) {
		t.Skip("direct MLX chat runs on Apple Silicon only")
	}
	const model = "mlx-community/test"
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
		case "/v1/models":
			writeOpenAIModels(w, model)
		case "/v1/chat/completions":
			calls.Add(1)
			req := readOpenAIChat(r)
			writeOpenAIReply(w, req.Stream, "ลาพักร้อนได้ปีละ 10 วัน [1]")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	rt := &daemonRuntime{env: *env, dataFactory: datafactory.NewStore(dfTempDir(t)), dataFactoryHome: dfTempDir(t), aiLifetime: t.Context()}
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "chat", Backend: "mlx", Model: model, Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: model, Origin: srv.URL, done: make(chan struct{}), automatic: true}
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), owner, nil }
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	passages := []kbPassage{{ArticleID: "a1", Title: "การลา", Content: "พนักงานลาพักร้อนได้ปีละ 10 วันทำงาน"}}

	// Each site reports whether it answered as busy: the Thai full line, or the KB's quote.
	sites := []struct {
		name string
		run  func(ctx context.Context) (busy bool, detail string)
	}{
		{"data factory task model call", func(ctx context.Context) (bool, string) {
			llm, _, status, code := rt.resolveLocalAIModelFn(ctx, owner, "", true)
			if llm == nil {
				return false, fmt.Sprintf("no model function: %d %s", status, code)
			}
			out, err := llm(ctx, "system", "user", 0, 50)
			return err != nil && strings.Contains(err.Error(), aiBusyMessageTH), fmt.Sprintf("out=%q err=%v", out, err)
		}},
		{"advisor analyze", func(ctx context.Context) (bool, string) {
			req := httptest.NewRequest(http.MethodPost, "/api/v2/ai/data-factory/advisor/analyze",
				strings.NewReader(`{"include_internet":false,"use_local_ai":true,"locale":"th"}`)).WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			rt.handleDataFactoryAdvisorAnalyze(time.Now)(w, req)
			return w.Code == http.StatusOK && strings.Contains(w.Body.String(), aiBusyMessageTH), fmt.Sprintf("%d %.300s", w.Code, w.Body)
		}},
		// A full queue leaves the KB the article quote it gives whenever the model cannot answer.
		{"kb answer", func(ctx context.Context) (bool, string) {
			answer, _, _, source := rt.kbAnswerWithFallback(ctx, owner, "ลาพักร้อนได้กี่วัน", passages, &passages[0])
			return source == "fallback", fmt.Sprintf("source=%s answer=%q", source, answer)
		}},
	}
	// The places the owner already holds, and other users in line; aiActorPlaces is 3.
	loads := []struct {
		name        string
		own, others int
		busy        bool
	}{
		{"owner holds none", 0, 0, false},
		{"owner holds two", 2, 0, false},
		{"owner holds three, so this is the fourth", aiActorPlaces, 0, true},
		{"the line is full of others", 0, aiQueueCap, true},
	}
	inLine := func() int {
		rt.aiSeats.mu.Lock()
		defer rt.aiSeats.mu.Unlock()
		return len(rt.aiSeats.seated) + len(rt.aiSeats.waiting)
	}
	waitInLine := func(t *testing.T, n int) {
		for deadline := time.Now().Add(2 * time.Second); inLine() != n; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%d in line, want %d", inLine(), n)
			}
		}
	}
	for _, l := range loads {
		for _, s := range sites {
			t.Run(l.name+"/"+s.name, func(t *testing.T) {
				waitInLine(t, 0)
				held, release := context.WithCancel(t.Context())
				defer release()
				// A user's second place waits behind their first, so every place is taken off the test goroutine.
				holders := make([]string, l.own, l.own+l.others)
				for i := range holders {
					holders[i] = owner.UserID()
				}
				for i := range l.others {
					holders = append(holders, fmt.Sprintf("other-%d", i))
				}
				for _, who := range holders {
					place, leave := context.WithCancel(held)
					defer leave()
					go rt.aiSeats.acquire(place, who, aiSeatText, model, nil)
				}
				waitInLine(t, len(holders))
				before := calls.Load()
				type result struct {
					busy   bool
					detail string
				}
				done := make(chan result, 1)
				go func() {
					busy, detail := s.run(t.Context())
					done <- result{busy, detail}
				}()
				if !l.busy && len(holders) > 0 {
					// Within the cap the request waits its turn; it gets a seat once the earlier places leave.
					waitInLine(t, len(holders)+1)
					release()
				}
				var busy bool
				var detail string
				select {
				case r := <-done:
					busy, detail = r.busy, r.detail
				case <-time.After(30 * time.Second):
					t.Fatalf("no answer in 30 s with %d in line", inLine())
				}
				made := calls.Load() - before
				if busy != l.busy || (made == 0) != l.busy {
					t.Fatalf("busy=%t with %d model calls, want busy=%t: %s", busy, made, l.busy, detail)
				}
			})
		}
	}
}
