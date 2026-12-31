package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Use this test binary as a tiny loopback server so a real process exit, port
// release and restart are exercised without requiring any installed models.
func TestManagedChatChild(t *testing.T) {
	if port := os.Getenv("OBSERP_TEST_MLX_PORT"); port != "" {
		err := http.ListenAndServe(net.JoinHostPort("127.0.0.1", port), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health" {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Fatal(err)
	}
}

func TestSupervisedChatLifecycle(t *testing.T) {
	env := testEnv()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	env.MLXHost = ""
	rt := &daemonRuntime{env: *env}
	t.Cleanup(rt.stopManagedAIRuntime)
	m := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}
	starts := 0
	ensure := func() {
		rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, func(ctx context.Context, selected datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
			starts++
			if selected != m {
				t.Fatal("unexpected checkpoint", selected)
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedChatChild$")
			cmd.Env = append(os.Environ(), "OBSERP_TEST_MLX_PORT="+port)
			return cmd, nil
		})
	}
	ensure()
	first := rt.activeManagedRuntime()
	if first == nil || !first.automatic || first.ModelID != m.Model {
		t.Fatal("no managed default")
	}
	ensure()
	if starts != 1 {
		t.Fatal("duplicate start")
	}
	if err := first.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first.done:
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit")
	}
	if rt.activeManagedRuntime() != nil {
		t.Fatal("stale runtime after exit")
	}
	ensure()
	if starts != 2 || rt.activeManagedRuntime() == nil {
		t.Fatal("no recovery after crash")
	}
	rt.aiAutoDisabled = true
	rt.stopManagedAIRuntime()
	ensure()
	if starts != 2 || rt.activeManagedRuntime() != nil {
		t.Fatal("restarted after operator stop")
	}
}

func TestIdleAndPressureUnloadChat(t *testing.T) {
	env := testEnv()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	env.MLXHost = ""
	t.Setenv("OBSERP_AI_CHAT_IDLE", "")
	rt := &daemonRuntime{env: *env}
	t.Cleanup(rt.stopManagedAIRuntime)
	m := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}
	start := func() {
		rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, func(ctx context.Context, _ datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedChatChild$")
			cmd.Env = append(os.Environ(), "OBSERP_TEST_MLX_PORT="+port)
			return cmd, nil
		})
		if rt.activeManagedRuntime() == nil {
			t.Fatal("no server")
		}
	}
	start()
	req, done := context.WithCancel(ctx)
	rt.holdLocalChat(req)
	rt.unloadIdleModels(time.Now().Add(time.Hour), 5*time.Minute, 0, memoryPressureCritical)
	if rt.activeManagedRuntime() == nil {
		t.Fatal("unloaded while a request holds it")
	}
	done()
	for rt.aiInUse.Load() != 0 {
		time.Sleep(time.Millisecond)
	}
	last := time.Unix(0, rt.aiLastUse.Load())
	if rt.unloadIdleModels(last.Add(4*time.Minute), 5*time.Minute, 0, 0); rt.activeManagedRuntime() == nil {
		t.Fatal("unloaded before the idle timeout")
	}
	if rt.unloadIdleModels(last.Add(time.Hour), 0, 0, 0); rt.activeManagedRuntime() == nil {
		t.Fatal("unloaded with the timeout off")
	}
	if rt.unloadIdleModels(last.Add(5*time.Minute), 5*time.Minute, 0, 0); rt.activeManagedRuntime() != nil {
		t.Fatal("idle server still loaded")
	}

	// Under memory pressure a model unloads only after pressureIdle without use. One just (re)loaded
	// stays, so pressure that holds at warning cannot unload and reload the same model in a loop.
	for _, level := range []int{memoryPressureWarn, memoryPressureCritical} {
		rt.aiLastUse.Store(time.Now().Add(-time.Hour).UnixNano())
		start()
		loaded := time.Now()
		if rt.unloadIdleModels(loaded.Add(pressureIdle(level, false)-time.Second), 5*time.Minute, 0, level); rt.activeManagedRuntime() == nil {
			t.Fatalf("level %d: unloaded within the cooldown after loading", level)
		}
		if rt.unloadIdleModels(loaded.Add(pressureIdle(level, false)+time.Second), 5*time.Minute, 0, level); rt.activeManagedRuntime() != nil {
			t.Fatalf("level %d: still loaded past the cooldown", level)
		}
	}
	rt.aiLastUse.Store(time.Now().Add(-time.Hour).UnixNano())
	start()
	var level atomic.Int32
	level.Store(memoryPressureWarn)
	sup, stop := context.WithCancel(ctx)
	defer stop()
	go rt.superviseModelMemory(sup, 5*time.Millisecond, func() int { return int(level.Load()) })
	time.Sleep(50 * time.Millisecond)
	if rt.activeManagedRuntime() == nil {
		t.Fatal("a fresh load unloaded by the supervisor at warning")
	}
}

// AU4 run 1: a turn's own 35B page-in raised the level to critical, and the supervisor then stopped
// the embed, rerank and OCR workers that the turn's next tool call needed. Pressure shortens idle
// timeouts only between turns.
func TestPressureIdleWaitsForTurn(t *testing.T) {
	for _, level := range []int{memoryPressureWarn, memoryPressureCritical} {
		if d := pressureIdle(level, true); d != 0 {
			t.Fatalf("level %d: a turn in flight shortened idle timeouts to %s", level, d)
		}
		if pressureIdle(level, false) == 0 {
			t.Fatalf("level %d: no shortening between turns", level)
		}
	}
}

// AU4 run 1: the resident 35B had been swapped out, and a short warm left most of its experts on
// disk, so the first answers took 55-90 s. The warm call now sends a long, varied prompt that the
// server's prompt cache cannot answer from an earlier warm.
func TestWarmPrefillPagesInChatModel(t *testing.T) {
	var prompts []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&body) != nil || body.MaxTokens != 1 {
			t.Errorf("unexpected warm request %s max_tokens=%d", r.URL.Path, body.MaxTokens)
		}
		var b strings.Builder
		for _, m := range body.Messages {
			b.WriteString(m.Content)
		}
		mu.Lock()
		prompts = append(prompts, b.String())
		mu.Unlock()
		w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer srv.Close()
	rt := &daemonRuntime{env: *testEnv()}
	now := time.Now()
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: "00000000-0000-4000-8000-000000000001", SessionID: "s", Assurance: erpwire.AAL1, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{UserID: "00000000-0000-4000-8000-000000000001", OrgID: "00000000-0000-4000-8000-000000000002", OrgName: "o", Role: "owner"}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }
	warm := func() { // through the route the chat page calls, so the handler's warm is what is tested
		w := httptest.NewRecorder()
		rt.handleAIChatWarm(time.Now)(w, httptest.NewRequest(http.MethodPost, "/api/v2/ai/chat/warm", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("warm: %d %s", w.Code, w.Body)
		}
	}
	warm()
	rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: "iapp/OpenThai2.2-Qwen4-35b-a3b-MLX-4bit", Origin: srv.URL, done: make(chan struct{}), automatic: true}
	warm()
	warm()
	if len(prompts) != 2 {
		t.Fatalf("%d warm requests, want one per call with a server running", len(prompts))
	}
	// 256 experts, 8 per token: at ~600 tokens a uniform router misses an expert with p < 1e-8.
	if n := utf8.RuneCountInString(prompts[0]); n < 1500 {
		t.Fatalf("warm prompt of %d characters routes to too few experts", n)
	}
	if prompts[0][:40] == prompts[1][:40] { // the timestamp and the line after it
		t.Fatal("two warms start alike, so the prompt cache answers the second without reading weights")
	}
	rt.aiManaged.ModelID = datafactory.DefaultMLXChat
	warm()
	if len(prompts) != 3 || utf8.RuneCountInString(prompts[2]) > 100 {
		t.Fatal("a dense model only needs a short prefill")
	}
}

// Codex reviews of AU4: a critical tick read no holds, then waited, first on aiStartMu (held by a
// chat start), later for the embed worker to exit. A turn took its hold meanwhile, and the tick
// released the turn's rerank and OCR workers, idle 45 s, at the 30 s pressure timeout instead of
// their 2 min. Each release reads the holds after every wait before it.
func TestPressureTickRereadsHoldsBeforeEachRelease(t *testing.T) {
	rt := &daemonRuntime{env: *testEnv(), dataFactory: datafactory.NewStore(t.TempDir())}
	stderr := &gatedWriter{started: make(chan struct{}), gate: make(chan struct{})}
	openGate := sync.OnceFunc(func() { close(stderr.gate) })
	embed := exec.Command("/bin/sh", "-c", "echo up >&2; exec /bin/cat")
	embed.Stderr = stderr // its exit waits on this writer, so the test holds the tick there
	rerank, ocr := exec.Command("/bin/cat"), exec.Command("/bin/cat")
	if err := rt.dataFactory.StartTestWorkers(time.Now().Add(-45*time.Second), embed, rerank, ocr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { openGate(); rt.dataFactory.ReleaseIdleEmbedder(time.Now(), nil, true) })
	<-stderr.started
	tick := func() { rt.unloadIdleModels(time.Now(), 5*time.Minute, 2*time.Minute, memoryPressureCritical) }
	tickWhile := func(waitIn []string, during func()) {
		ticked := make(chan struct{})
		go func() { defer close(ticked); tick() }()
		waitForGoroutineIn(t, waitIn...)
		during()
		<-ticked
	}
	stopped := func(cmds ...*exec.Cmd) (s []bool) {
		for _, c := range cmds {
			s = append(s, c.ProcessState != nil)
		}
		return s
	}
	hold := func() context.CancelFunc {
		turn, end := context.WithCancel(context.Background())
		t.Cleanup(end)
		rt.holdLocalChat(turn)
		return func() {
			end()
			for rt.aiInUse.Load() != 0 {
				runtime.Gosched()
			}
		}
	}

	var end func()
	rt.aiStartMu.Lock() // a chat start in progress
	tickWhile([]string{"unloadIdleModels", "SemacquireMutex"}, func() { end = hold(); rt.aiStartMu.Unlock() })
	if got := stopped(embed, rerank, ocr); got[0] || got[1] || got[2] {
		t.Fatalf("a turn began while the tick waited on aiStartMu; workers stopped %v, want none before 2 min", got)
	}
	end()

	tickWhile([]string{"stopWorker", "(*Cmd).Wait"}, func() { end = hold(); openGate() })
	if got := stopped(embed, rerank, ocr); !got[0] || got[1] || got[2] {
		t.Fatalf("a turn began while the tick waited for embed to exit; workers stopped %v, want embed only", got)
	}
	end() // between turns pressure shortens the timeout as before

	if tick(); !slices.Equal(stopped(rerank, ocr), []bool{true, true}) {
		t.Fatal("no turn: rerank and OCR idle 45 s outlived the 30 s pressure timeout")
	}
}

// gatedWriter holds each write until gate closes; started closes at the first write.
type gatedWriter struct {
	started, gate chan struct{}
	once          sync.Once
}

func (g *gatedWriter) Write(p []byte) (int, error) {
	g.once.Do(func() { close(g.started) })
	<-g.gate
	return len(p), nil
}

// waitForGoroutineIn returns once some goroutine's stack holds every frame named.
func waitForGoroutineIn(t *testing.T, frames ...string) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); runtime.Gosched() {
	next:
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			for _, f := range frames {
				if !strings.Contains(g, f) {
					continue next
				}
			}
			return
		}
	}
	t.Fatalf("no goroutine in %v", frames)
}

// D6 (item 268): an image request named the vision model while the chat model was resident.
// The server swapped by name, loading the 27B while its generate loop still referenced the 35B
// (both resident, outside the memory check), and the request timed out at 180 s. The daemon
// swaps instead, stopping the resident server before the new one's guarded start.
func TestEnsurePlannedChatSwapsResidentModel(t *testing.T) {
	env := testEnv()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	env.MLXHost = ""
	rt := &daemonRuntime{env: *env, aiLifetime: ctx} // servers outlive the request, as in the daemon
	t.Cleanup(rt.stopManagedAIRuntime)
	chat := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "chat-35b", Path: t.TempDir()}
	vision := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "vision-27b", Path: t.TempDir()}
	reqCtx := ctx // the request asking, which holds the server as demandLocalChat does
	ensure := func(m datafactory.LocalRoleBackend) {
		t.Helper()
		prev := rt.activeManagedRuntime()
		err := rt.ensurePlannedChat(reqCtx, []datafactory.LocalRoleBackend{m}, func(ctx context.Context, _ datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
			if prev != nil && prev.isAlive() { // the command checks memory first
				t.Error("memory checked while the old model was still loaded")
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedChatChild$")
			cmd.Env = append(os.Environ(), "OBSERP_TEST_MLX_PORT="+port)
			return cmd, nil
		})
		if got := rt.activeManagedRuntime(); err != nil || got == nil {
			t.Fatal("no server", err)
		}
	}
	serving := func(want string) {
		t.Helper()
		if got := rt.activeManagedRuntime().ModelID; got != want {
			t.Fatalf("serving %s, want %s", got, want)
		}
	}
	// A refreshed plan can name the same path with a different case. MLX requires the exact alias.
	renamed := chat
	renamed.Model = "Chat-35B"
	for _, m := range []datafactory.LocalRoleBackend{chat, renamed, vision, chat} {
		ensure(m)
		serving(m.Model)
	}
	// An image turn holds the server twice in one request (the vision read, then the chat answer);
	// it counts once, so the answer still swaps back.
	turn, endTurn := context.WithCancel(ctx)
	defer endTurn()
	rt.holdLocalChat(turn)
	rt.holdLocalChat(context.WithValue(turn, chatTurnDocsKey{}, nil))
	if n := rt.aiInUse.Load(); n != 1 {
		t.Fatalf("one request holds %d times", n)
	}
	reqCtx = turn
	ensure(vision)
	serving(vision.Model)
	// Another request seated on the resident model keeps it: stopping it would cut that reply off.
	other, endOther := context.WithCancel(ctx)
	defer endOther()
	rt.holdLocalChat(other)
	if _, err := rt.aiSeats.acquire(other, "", aiSeatImage, vision.Model, nil); err != nil {
		t.Fatal(err)
	}
	ensure(chat)
	serving(vision.Model)
	endOther()
	// A hold without a seat (kb holds the server while it retrieves) does not: that request asks for
	// its seat before it answers, so the swap no longer names the 27B to the 35B's server (D6, d5 part 5).
	kb, endKB := context.WithCancel(ctx)
	defer endKB()
	rt.holdLocalChat(kb)
	ensure(chat)
	serving(chat.Model)
	endTurn()
	endKB()
	for rt.aiInUse.Load() != 0 {
		time.Sleep(time.Millisecond)
	}
	reqCtx = ctx
	ensure(chat)
	serving(chat.Model)
}

// F24: a server busy with another request's stream answers /health late. Missed probes stop it only
// once no other request holds it, so a slow probe cannot cut off a reply in flight.
func TestMissedHealthProbesSpareABusyChatServer(t *testing.T) {
	env := testEnv()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	env.MLXHost = ""
	release := make(chan struct{})
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select { // longer than the 350 ms probe
		case <-release:
		case <-time.After(2 * time.Second):
		}
	}))
	t.Cleanup(busy.Close)
	t.Cleanup(func() { close(release) })
	rt := &daemonRuntime{env: *env}
	m := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}
	rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: m.Model, Origin: busy.URL, done: make(chan struct{}), automatic: true}
	starts := 0
	refuse := func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error) {
		starts++
		return nil, errors.New("no start in this test")
	}
	streaming, endStream := context.WithCancel(ctx)
	rt.holdLocalChat(streaming)
	for i := range 4 {
		req, done := context.WithCancel(ctx)
		rt.holdLocalChat(req) // demandLocalChat holds before it asks
		_ = rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, refuse)
		done()
		if rt.activeManagedRuntime() == nil || starts != 0 {
			t.Fatalf("probe miss %d stopped the server while another request streams from it", i+1)
		}
	}
	endStream()
	for rt.aiInUse.Load() != 0 {
		time.Sleep(time.Millisecond)
	}
	rt.holdLocalChat(ctx)
	_ = rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, refuse)
	if rt.activeManagedRuntime() != nil || starts != 1 {
		t.Fatalf("an unresponsive server nobody else holds was not replaced: active=%v starts=%d", rt.activeManagedRuntime() != nil, starts)
	}
}

// F24 (review 271): a request cancelled during the third missed probe ends its own hold mid-check.
// Counting holds at that moment saw only the other stream's hold, took it for the caller's, and
// stopped the server under that stream. The barrier cancels the request while the probe is in flight.
func TestCancelDuringThirdProbeSparesAnotherStream(t *testing.T) {
	env := testEnv()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	env.MLXHost = ""
	probing := make(chan struct{}, 1)
	release := make(chan struct{})
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probing <- struct{}{}
		<-release
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(busy.Close)
	t.Cleanup(func() { close(release) })
	rt := &daemonRuntime{env: *env, aiLifetime: ctx}
	m := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}
	rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: m.Model, Origin: busy.URL, done: make(chan struct{}), automatic: true, missedHealthChecks: 2}
	starts := 0
	refuse := func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error) {
		starts++
		return nil, errors.New("no start in this test")
	}
	streaming, endStream := context.WithCancel(ctx)
	defer endStream()
	rt.holdLocalChat(streaming)
	req, cancelReq := context.WithCancel(ctx)
	rt.holdLocalChat(req)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = rt.ensurePlannedChat(req, []datafactory.LocalRoleBackend{m}, refuse)
	}()
	<-probing // the third probe is in flight
	cancelReq()
	for rt.aiInUse.Load() != 1 { // the request's own hold has ended; the stream's remains
		time.Sleep(time.Millisecond)
	}
	<-finished
	if rt.activeManagedRuntime() == nil || starts != 0 {
		t.Fatalf("a request cancelled mid-probe stopped the server another request streams from (starts=%d)", starts)
	}
}

// F24: a chat request cancelled while another start held the lock starts nothing once it gets the
// lock, while a started server still outlives the request that asked for it.
func TestCancelledChatRequestStartsNothingAfterTheStartLock(t *testing.T) {
	// The host policy is process-wide: set it only in a child test process.
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCancelledChatRequestStartsNothingAfterTheStartLock$")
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
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	rt := &daemonRuntime{env: *env, dataFactory: datafactory.NewStore(t.TempDir()), aiLifetime: t.Context()}
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	t.Cleanup(rt.stopManagedAIRuntime)
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)

	rt.aiStartMu.Lock() // another request is loading a model
	req, cancel := context.WithCancel(t.Context())
	errc := make(chan error, 1)
	go func() { errc <- rt.demandLocalChat(req, owner, "") }()
	for rt.aiInUse.Load() == 0 { // the request holds, then waits for the lock
		time.Sleep(time.Millisecond)
	}
	cancel()
	rt.aiStartMu.Unlock()
	if err := <-errc; err != nil || rt.activeManagedRuntime() != nil {
		t.Fatalf("a cancelled request went on to start the chat server: %v", err)
	}
}

// D5 part 3: a turn on the healthy resident model neither waits for the start lock (held up to
// 120 s by a cold start) nor probes /health again, so five users do not line up behind probes.
func TestHealthyResidentChatSkipsTheStartLock(t *testing.T) {
	env := testEnv()
	var probes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { probes.Add(1) }))
	t.Cleanup(srv.Close)
	rt := &daemonRuntime{env: *env}
	m := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}
	rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: m.Model, Origin: srv.URL, done: make(chan struct{}), automatic: true}
	refuse := func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error) {
		return nil, errors.New("no start in this test")
	}
	plan := []datafactory.LocalRoleBackend{m}
	if err := rt.ensurePlannedChat(context.Background(), plan, refuse); err != nil || probes.Load() != 1 {
		t.Fatalf("first turn: err=%v probes=%d", err, probes.Load())
	}
	rt.aiStartMu.Lock()
	defer rt.aiStartMu.Unlock()
	rt.aiMu.Lock() // review 1: a start or stop holds it too, so the fast path reads without it
	done := make(chan error, 1)
	go func() { done <- rt.ensurePlannedChat(context.Background(), plan, refuse) }()
	select {
	case err := <-done:
		rt.aiMu.Unlock()
		if err != nil || probes.Load() != 1 || rt.activeManagedRuntime() == nil {
			t.Fatalf("fast path: err=%v probes=%d", err, probes.Load())
		}
	case <-time.After(2 * time.Second):
		rt.aiMu.Unlock()
		t.Fatal("a turn on the healthy resident model waited for the start or model lock")
	}
	rt.stopManagedAIRuntime()
	if rt.aiSeats.resident.Load() != nil {
		t.Fatal("a stopped server still passes the fast path")
	}
}

// Review 1 B4 (AU4 fix (b)): a turn's tool calls can be minutes apart. While the turn holds the chat
// server, a critical tick keeps its embed, rerank and OCR workers even past their 2 min idle;
// after the turn the tick releases them as before.
func TestPressureTickKeepsWorkersThroughATurn(t *testing.T) {
	rt := &daemonRuntime{env: *testEnv(), dataFactory: datafactory.NewStore(t.TempDir())}
	workers := []*exec.Cmd{exec.Command("/bin/cat"), exec.Command("/bin/cat"), exec.Command("/bin/cat")}
	if err := rt.dataFactory.StartTestWorkers(time.Now().Add(-3*time.Minute), workers...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.dataFactory.ReleaseIdleEmbedder(time.Now(), nil, true) })
	stopped := func() (s []bool) {
		for _, c := range workers {
			s = append(s, c.ProcessState != nil)
		}
		return s
	}
	tick := func() { rt.unloadIdleModels(time.Now(), 5*time.Minute, 2*time.Minute, memoryPressureCritical) }
	turn, end := context.WithCancel(context.Background())
	defer end()
	rt.holdLocalChat(turn)
	if tick(); !slices.Equal(stopped(), []bool{false, false, false}) {
		t.Fatalf("a turn idle 3 min between tool calls lost workers %v", stopped())
	}
	end()
	for rt.aiInUse.Load() != 0 {
		runtime.Gosched()
	}
	if tick(); !slices.Equal(stopped(), []bool{true, true, true}) {
		t.Fatalf("after the turn the tick stopped %v, want all", stopped())
	}
}

func imageSeatRuntime(t *testing.T) (*daemonRuntime, erpwire.Actor) {
	t.Helper()
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ONLY=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return nil, erpwire.Actor{}
	}
	env := testEnv()
	env.AIProvider, env.MLXHost = "mlx", ""
	bundle.ApplyHostInferencePolicy()
	if !bundle.DirectMLXChatFor(env.AIProvider) {
		t.Skip("direct MLX chat runs on Apple Silicon only")
	}
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	rt := &daemonRuntime{env: *env, dataFactory: datafactory.NewStore(t.TempDir()), aiLifetime: t.Context()}
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	t.Cleanup(rt.stopManagedAIRuntime)
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	return rt, owner
}

// Review 1 FOLLOW-UP: an image read on the default model (a vision chat model) was seated as text,
// beside four other turns. demandLocalImage seats it alone: it waits for another user's text turn.
func TestImageReadOnTheDefaultModelWaitsForTheServerAlone(t *testing.T) {
	rt, owner := imageSeatRuntime(t)
	if rt == nil {
		return
	}

	other, endOther := context.WithCancel(t.Context())
	defer endOther()
	if _, err := rt.aiSeats.acquire(other, "other", aiSeatText, "mlx-community/test", nil); err != nil {
		t.Fatal(err)
	}
	rt.aiStartMu.Lock() // a seated request would hold, then wait here: nothing starts
	req, cancel := context.WithCancel(t.Context())
	errc := make(chan error, 1)
	go func() { errc <- rt.demandLocalImage(req, owner, "") }()
	for deadline := time.Now().Add(2 * time.Second); rt.aiSeats.status(owner.UserID()).Place != 1; time.Sleep(time.Millisecond) {
		if rt.aiInUse.Load() != 0 || time.Now().After(deadline) {
			cancel()
			rt.aiStartMu.Unlock()
			t.Fatal("the image read was seated beside a text turn")
		}
	}
	cancel()
	rt.aiStartMu.Unlock()
	if err := <-errc; err != nil || rt.aiInUse.Load() != 0 {
		t.Fatalf("a cancelled image read: err=%v holds=%d", err, rt.aiInUse.Load())
	}
}

func TestRunMLXVisionSeat(t *testing.T) {
	rt, owner := imageSeatRuntime(t)
	if rt == nil {
		return
	}
	rt.aiAutoDisabled = true // use only the stub, never start a model
	for _, tc := range []struct {
		name    string
		image   string
		history any
		text    bool
		cancel  bool
		fail    bool
	}{
		{name: "transcribe", image: "YQ=="},
		{name: "cancel", image: "YQ==", cancel: true},
		{name: "server error", history: []string{"YQ=="}, fail: true},
		{name: "decoded history", history: []any{"YQ=="}},
		{name: "text extraction", history: []string{}, text: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started, finish := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				select {
				case <-finish:
					if tc.fail {
						http.Error(w, "failed", http.StatusInternalServerError)
						return
					}
					writeOpenAIReply(w, false, "ok")
				case <-r.Context().Done():
				case <-t.Context().Done():
				}
			}))
			t.Cleanup(srv.Close)
			rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: rt.rolePlans.plan[0].Model, Origin: srv.URL, automatic: true}

			first := queueTurn(t, &rt.aiSeats, aiSeatText).waitSeated(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				msgs := []map[string]any{{"role": "user", "content": "previous", "images": tc.history}}
				_, err := rt.runMLXVision(ctx, owner, "", msgs, "read", tc.image, nil, nil)
				done <- err
			}()
			if !tc.text {
				kbWaitFor(t, 2*time.Second, "image waiting behind text", func() bool {
					s := rt.aiSeats.status(owner.UserID())
					if s.Seated {
						t.Fatal("image seated alongside in-flight text")
					}
					return s.Place == 1
				})
				first()
			}
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("vision call never reached server")
			}
			if rt.aiInUse.Load() != 1 {
				t.Fatal("server not held during call")
			}
			next := queueTurn(t, &rt.aiSeats, aiSeatText)
			if !tc.text {
				next.position(t, 1)
			}
			if tc.cancel {
				cancel()
			} else {
				close(finish)
			}
			select {
			case err := <-done:
				if (err != nil) != (tc.fail || tc.cancel) || tc.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("unexpected result: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("vision call did not return")
			}
			// OCR may keep the parent request alive for a second, text-only turn.
			next.waitSeated(t)()
			kbWaitFor(t, 2*time.Second, "seat and hold released", func() bool {
				return rt.aiInUse.Load() == 0 && !rt.aiSeats.status(owner.UserID()).Seated
			})
		})
	}
}

func TestChatMemoryFallback(t *testing.T) {
	old := defaultMLXOrigin
	defaultMLXOrigin = closedLoopbackOrigin(t)
	t.Cleanup(func() { defaultMLXOrigin = old })
	model := func(name string, gib int64) datafactory.LocalRoleBackend {
		dir := t.TempDir()
		f, err := os.Create(dir + "/model.safetensors")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := f.Truncate(gib << 30); err != nil {
			t.Fatal(err)
		}
		return datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: name, Path: dir}
	}
	primary, small, second := model("large", 29), model("small", 5), model("medium", 15)
	plan := []datafactory.LocalRoleBackend{primary, small, second}
	for _, tc := range []struct {
		name string
		free float64
		want []string
	}{
		{"fits", 27, []string{primary.Model, second.Model}},
		{"none", 4, []string{primary.Model, second.Model, small.Model}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &daemonRuntime{env: *testEnv()}
			rt.env.MLXHost = ""
			t.Cleanup(rt.stopManagedAIRuntime)
			var tried []string
			command := func(ctx context.Context, m datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
				tried = append(tried, m.Model)
				need := map[string]float64{primary.Model: 35, second.Model: 20.5, small.Model: 7.5}[m.Model]
				if need > tc.free {
					return nil, &datafactory.LowMemoryError{NeedGB: need, AvailableGB: tc.free}
				}
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedChatChild$")
				cmd.Env = append(os.Environ(), "OBSERP_TEST_MLX_PORT="+port)
				return cmd, nil
			}
			err := rt.ensurePlannedChat(t.Context(), plan, command)
			if !slices.Equal(tried, tc.want) {
				t.Fatalf("attempts %v, want %v: %v", tried, tc.want, err)
			}
			first := rt.activeManagedRuntime()
			if tc.free == 4 {
				var low *datafactory.LowMemoryError
				if !errors.As(err, &low) || first != nil || rt.aiChatLock != nil {
					t.Fatalf("unsafe load or leaked lock: %v", err)
				}
				return
			}
			if err != nil || first == nil || first.ModelID != second.Model || rt.aiChatLock == nil {
				t.Fatalf("fallback missing: %v", err)
			}
			if err := rt.ensurePlannedChat(t.Context(), plan, command); err != nil || first != rt.activeManagedRuntime() || !slices.Equal(tried, tc.want) {
				t.Fatalf("reloaded warm fallback: %v %v", tried, err)
			}
			renamed := second
			renamed.Model = "Medium"
			if rt.isChatFallback(first, []datafactory.LocalRoleBackend{primary, small, renamed}) {
				t.Fatal("reused a fallback whose MLX alias changed case")
			}
		})
	}
}

// The direct host lists both checkpoints. After a fallback neither the classifier
// nor streaming a greeting may send the original model name back to Python.
func TestFallbackGreetingStream(t *testing.T) {
	child, _ := imageSeatRuntime(t)
	if child == nil {
		return
	}
	env := child.env
	env.FixtureDataFactoryHome = t.TempDir()
	plan := []datafactory.LocalRoleBackend{
		{Role: "chat", Backend: "mlx", Model: datafactory.DefaultMLXChat, Path: t.TempDir()},
		{Role: "chat", Backend: "mlx", Model: "lmstudio-community/Qwen3.5-9B-MLX-4bit", Path: t.TempDir()},
	}
	rolePlanFor = func(context.Context, *datafactory.Store) []datafactory.LocalRoleBackend { return plan }
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			return
		}
		c := readOpenAIChat(r)
		calls.Add(1)
		if c.Model != plan[1].Model || len(c.Tools) != 0 || strings.Contains(c.text(0), "<untrusted_erp_data>") {
			t.Errorf("unexpected checkpoint or context: model=%q tools=%d", c.Model, len(c.Tools))
		}
		if c.Stream {
			writeOpenAIReply(w, true, "Welcome")
		} else {
			writeOpenAIReply(w, false, "ASK")
		}
	}))
	defer mock.Close()
	rt, server := startBoundTestDaemon(t, daemonConfig{Env: &env})
	cookie := loginFixtureDaemon(t, server, server.Client())
	m := &managedAIRuntime{Provider: "mlx", automatic: true, ModelID: plan[1].Model, Origin: mock.URL, done: make(chan struct{})}
	m.healthyAt.Store(time.Now().UnixNano())
	rt.aiMu.Lock()
	rt.aiManaged = m
	rt.aiMu.Unlock()
	rt.aiSeats.resident.Store(m)
	rt.rolePlans.fallback.Store(m)
	rt.aiLastUse.Store(time.Now().UnixNano())
	post := func(path string, body map[string]string) string {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/v2/ai/"+path, body, cookie)
		raw := readAllClose(t, res)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, raw)
		}
		return string(raw)
	}
	post("chat/warm", map[string]string{})
	for _, msg := range []string{"Hi", "[Context: /finance] สวัสดีครับผมชื่อวรูม"} {
		body := post("chat", map[string]string{"message": msg, "model": plan[0].Model})
		for _, want := range []string{`"model":"` + plan[1].Model + `"`, `"route_fallback":"mlx_memory_fallback"`, `"type":"token"`, `"query_embedded":false`} {
			if !strings.Contains(body, want) {
				t.Fatalf("missing %s in %s", want, body)
			}
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("%d calls, want one stream per greeting", calls.Load())
	}
	post("route", map[string]string{"question": "What is our leave policy?"})
	if calls.Load() != 3 {
		t.Fatal("expected one classification for a substantive question")
	}
}
