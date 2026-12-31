package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// TestKBEmbedRouteAcceptsInProcessMLX: the KB embedder follows the role plan to the in-process MLX
// embedder (no origin, no socket), and refuses a plan entry that names no local checkpoint.
func TestKBEmbedRouteAcceptsInProcessMLX(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	env.MLXHost = os.Getenv("AI_BASE_URL")
	env.AIProvider = ""
	env.AIBaseURL = ""
	rt := &daemonRuntime{env: *env, dataFactory: datafactory.NewStore(t.TempDir())}
	const model = "mlx-community/Qwen3-Embedding-4B-4bit-DWQ"
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "embedding", Backend: "mlx", Model: model, Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	backend, call, label := rt.kbEmbedRoute(context.Background())
	if backend.Protocol != mlxEmbedProtocol || backend.Origin != "" || call != model || label != model {
		t.Fatalf("in-process MLX embedder refused: %+v %q %q", backend, call, label)
	}

	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "embedding", Backend: "mlx", Model: model}}
	rt.rolePlans.at = time.Now()
	if backend, call, _ := rt.kbEmbedRoute(context.Background()); call != "" {
		t.Fatalf("an MLX embedder without a local checkpoint was accepted: %+v %q", backend, call)
	}
}

// TestKBColdAskStartsLocalMLXChat: on Apple silicon a KB ask starts the on-demand MLX chat server
// (#919) when none runs, so the first ask is answered by the model rather than quoted. Live: set
// OBSERP_KB_LIVE_MLX=1 on a Mac whose Data Factory store (~/.data-factory, or
// OBSERPD_FIXTURE_DATA_FACTORY_HOME) holds a trusted MLX chat checkpoint.
func TestKBColdAskStartsLocalMLXChat(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || os.Getenv("OBSERP_KB_LIVE_MLX") != "1" {
		t.Skip("set OBSERP_KB_LIVE_MLX=1 on Apple silicon with a trusted MLX chat checkpoint")
	}
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		// The host inference policy is process-wide; apply it in a child so other tests keep theirs.
		cmd := exec.Command(os.Args[0], "-test.run=^TestKBColdAskStartsLocalMLXChat$", "-test.v")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ONLY=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		} else {
			t.Logf("%s", out)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	// This live check plans from the real trusted store, unlike the stub TestMain installs.
	rolePlanFor = func(ctx context.Context, store *datafactory.Store) []datafactory.LocalRoleBackend {
		return store.InstalledRolePlan(ctx, toAdvisorHardware(bundle.DetectHardware(ctx)))
	}
	env := testEnv()
	env.AIProvider, env.AIBaseURL, env.MLXHost = "", "", ""
	if env.FixtureDataFactoryHome == "" {
		home, _ := os.UserHomeDir()
		env.FixtureDataFactoryHome = filepath.Join(home, ".data-factory")
	}
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	t.Cleanup(rt.stopManagedAIRuntime)
	if rt.activeManagedRuntime() != nil {
		t.Fatal("an MLX chat server was already running before the ask")
	}
	// The KB is indexed in the background from daemon start; this test is about the chat server.
	kbWaitFor(t, 5*time.Minute, "the start-up KB indexing", func() bool { return kbAllPublishedIndexed(rt) })
	client := ts.Client()
	client.Timeout = 3 * time.Minute
	cookie := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	start := time.Now()
	r := kbAsk(t, ts, client, cookie, "ลาพักร้อนได้ปีละกี่วัน", "")
	if r.AnswerSource != "model" || len(r.Citations) == 0 {
		t.Fatalf("cold ask: answer_source=%q citations=%d, want a model answer with a citation", r.AnswerSource, len(r.Citations))
	}
	t.Logf("cold ask answered by the model in %s", time.Since(start).Round(time.Millisecond))
}

func TestKBRouteReplyParsing(t *testing.T) {
	t.Parallel()
	for out, want := range map[string]string{
		"ACTION": "ACTION", "action.": "ACTION", " Action\n": "ACTION", "<think>the user wants a reminder</think>\nACTION": "ACTION",
		"ASK": "ASK", "data!": "DATA", "": "", "I think ACTION": "", "ASK - not ACTION": "",
		// D2 F08: the contract is one word, so a longer word or a second verdict is not ACTION.
		"ACTIONABLE": "", "ACTION ASK": "", "ACTION\nASK": "", "ACTION: ASK": "", "DATA ASK": "",
	} {
		if got := kbRouteClass(out); got != want {
			t.Errorf("kbRouteClass(%q) = %q, want %q", out, got, want)
		}
	}
}

// TestKBRouteLiveMLX: the chat model sends requests to act (reminders, notices, tickets) in Thai or
// English to the harness, and questions that merely mention reminders or warnings to the KB.
func TestKBRouteLiveMLX(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || os.Getenv("OBSERP_KB_LIVE_MLX") != "1" {
		t.Skip("set OBSERP_KB_LIVE_MLX=1 on Apple silicon with a trusted MLX chat checkpoint")
	}
	if os.Getenv("OBSERP_TEST_DIRECT_ONLY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestKBRouteLiveMLX$", "-test.v")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ONLY=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		} else {
			t.Logf("%s", out)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	rolePlanFor = func(ctx context.Context, store *datafactory.Store) []datafactory.LocalRoleBackend {
		return store.InstalledRolePlan(ctx, toAdvisorHardware(bundle.DetectHardware(ctx)))
	}
	env := testEnv()
	env.AIProvider, env.AIBaseURL, env.MLXHost = "", "", ""
	if env.FixtureDataFactoryHome == "" {
		home, _ := os.UserHomeDir()
		env.FixtureDataFactoryHome = filepath.Join(home, ".data-factory")
	}
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	t.Cleanup(rt.stopManagedAIRuntime)
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	for text, want := range map[string]bool{
		"ช่วยเตือนให้โทรหาคุณสมชายตอนบ่ายสามด้วย":         true,
		"อีกครึ่งชั่วโมงบอกให้ไปห้องประชุมด้วยนะ":         true,
		"พรุ่งนี้แปดโมงเช้าแจ้งเตือนให้ส่งยอดขายเมื่อวาน": true,
		"เตือนฉันอีก 5 นาทีเรื่องส่งรายงานเวร":            true, // the demo ask that failed with a bound graph
		"เบิกค่าแท็กซี่ไปพบลูกค้าเมื่อวาน 350 บาท":        true,
		"Remind me to send the purchase order at 4pm":               true,
		"Can you ping me tomorrow morning about the staff meeting?": true,
		"Notify me in ten minutes to check the oven":                true,
		"ระบบแจ้งเตือนของบริษัทใช้ทำอะไร":                           false,
		"นโยบายการตักเตือนพนักงานที่มาสายเป็นอย่างไร":               false,
		"How do reminders work in this app?":                        false,
		"What is the rule for written warnings to late staff?":      false,
		"ลาพักร้อนได้ปีละกี่วัน":                                    false,
	} {
		if got := rt.kbAsksForAction(ctx, owner, text); got != want {
			t.Errorf("route(%q) action=%v, want %v", text, got, want)
		}
	}
}
