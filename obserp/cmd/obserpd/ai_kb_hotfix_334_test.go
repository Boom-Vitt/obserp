package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestKBThaiSaraAmTokenizeAndDegradedBM25CL005(t *testing.T) {
	const query = "ห้องฉุกเฉินต้องมีพยาบาลขั้นต่ำกี่คน"
	const cl005Title = "มาตรฐานอัตรากำลังพยาบาลห้องฉุกเฉิน (CL-005)"
	const cl005Body = "CL-005 แนวทางจัดอัตรากำลัง: ห้องฉุกเฉินต้องมีพยาบาลวิชาชีพขั้นต่ำ 4 คนต่อเวรตลอด 24 ชั่วโมง และมีแพทย์เวรประจำห้องฉุกเฉินอย่างน้อย 1 คน"

	terms := tokenizeRAGTerms(query)
	for _, term := range terms {
		if strings.Contains(term, "\u0e4d\u0e32") {
			t.Fatalf("tokenizeRAGTerms leaked decomposed Thai sara am (U+0E4D U+0E32) in %q (all=%q)", term, terms)
		}
	}
	qTerms := kbQueryTerms(query)
	foldedCorpus := []string{
		kbFold(cl005Title + "\nclinical\n" + cl005Body),
		kbFold("ตารางเวรพยาบาลหอผู้ป่วยใน\nclinical\nพยาบาลหอผู้ป่วยในจัดเวร 3 กะต่อวัน"),
	}
	weights := kbTermWeights(qTerms, foldedCorpus)
	if cov := kbCoverage(qTerms, weights, cl005Title+"\n"+cl005Body); cov < 0.999 {
		t.Fatalf("CL-005 coverage = %.4f, want 1.000 (terms=%q weights=%v)", cov, qTerms, weights)
	}

	// End-to-end degraded-embedder retrieval: CL-005 must rank #1 via composed Thai terms + BM25 fusion.
	env := testEnv()
	modelAns := "ตามมาตรฐาน CL-005 ห้องฉุกเฉินต้องมีพยาบาลวิชาชีพขั้นต่ำ 4 คนต่อเวร [1]"
	modelFail := false
	var chatModels []string
	kbMLXServer(t, env, &modelAns, &modelFail, &chatModels)
	env.AIProvider = ""

	embedPath := t.TempDir()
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
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// Publish CL-005 and a distractor article sharing "พยาบาล" and "ห้อง".
	cl005Row := fixtureKBArticle(505, cl005Title, "clinical", query, cl005Body, "ฉุกเฉิน", "พยาบาล")
	distractorRow := fixtureKBArticle(506, "แนวทางส่งเวรพยาบาลห้องตรวจผู้ป่วยนอก", "clinical", "ส่งเวรพยาบาลอย่างไร",
		"พยาบาลห้องตรวจผู้ป่วยนอกต้องส่งเวรให้หัวหน้าเวรก่อนเลิกงานทุกวัน", "พยาบาล")
	if _, err := kbOwnerTx(rt).Insert(t.Context(), erpwire.Insert{
		Table: "kb_articles",
		Rows:  []erpwire.Row{cl005Row, distractorRow},
	}); err != nil {
		t.Fatalf("insert CL-005 articles: %v", err)
	}
	cl005ID := stringValue(cl005Row["id"])

	rt.kbIndexRequest(fixtureOrgID)
	kbWaitFor(t, 5*time.Second, "CL-005 indexed", func() bool { return kbAllPublishedIndexed(rt) })
	rt.unloadIdleModels(time.Now(), 10*time.Minute, 10*time.Minute, memoryPressureCritical)

	resp := kbAsk(t, ts, client, employee, query, "")
	if resp.Refused || len(resp.Citations) == 0 || resp.Citations[0].ArticleID != cl005ID {
		t.Fatalf("expected CL-005 (%s) ranked #1 under embedDegraded, got %+v", cl005ID, resp)
	}
	if resp.DegradedNotice != kbUnloadedEmbedderLineTH {
		t.Fatalf("expected structured degraded_notice=%q, got %q", kbUnloadedEmbedderLineTH, resp.DegradedNotice)
	}
	if strings.Contains(resp.Answer, kbUnloadedEmbedderLineTH) {
		t.Fatalf("degraded notice must not be concatenated into answer prose: %q", resp.Answer)
	}
}

func TestKBFollowUpSelfContainedSecondTurnNotPolluted(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var mu sync.Mutex
	var seenPrompts []string
	kbMLXServerWithCapture(t, env, &mu, &seenPrompts, "คำตอบอ้างอิงจากบทความ [1]")

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	cl005Row := fixtureKBArticle(505, "มาตรฐานอัตรากำลังพยาบาลห้องฉุกเฉิน (CL-005)", "clinical", "ห้องฉุกเฉินต้องมีพยาบาลขั้นต่ำกี่คน",
		"CL-005 ห้องฉุกเฉินต้องมีพยาบาลวิชาชีพขั้นต่ำ 4 คนต่อเวรตลอด 24 ชั่วโมง", "ฉุกเฉิน", "พยาบาล")
	if _, err := kbOwnerTx(rt).Insert(t.Context(), erpwire.Insert{
		Table: "kb_articles",
		Rows:  []erpwire.Row{cl005Row},
	}); err != nil {
		t.Fatalf("insert CL-005: %v", err)
	}
	cl005ID := stringValue(cl005Row["id"])
	rt.kbIndexRequest(fixtureOrgID)
	kbWaitFor(t, 5*time.Second, "CL-005 indexed", func() bool { return kbAllPublishedIndexed(rt) })

	// Turn 1: HR annual leave.
	first := kbAsk(t, ts, client, employee, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
	if first.Refused || len(first.Citations) == 0 {
		t.Fatalf("turn 1 failed: %+v", first)
	}

	// Turn 2 in SAME thread: fresh self-contained question about ER staffing.
	mu.Lock()
	seenPrompts = nil
	mu.Unlock()
	second := kbAsk(t, ts, client, employee, "ห้องฉุกเฉินต้องมีพยาบาลขั้นต่ำกี่คน", first.ConversationID)
	if second.Refused || len(second.Citations) == 0 || second.Citations[0].ArticleID != cl005ID {
		t.Fatalf("turn 2 self-contained question did not cite CL-005 #1: %+v", second)
	}
	mu.Lock()
	turn2Prompts := append([]string(nil), seenPrompts...)
	seenPrompts = nil
	mu.Unlock()
	for _, p := range turn2Prompts {
		if strings.Contains(p, "ถามต่อจากคำถามก่อนหน้า") || strings.Contains(p, "ลาพักร้อน") {
			t.Fatalf("turn 2 self-contained prompt was polluted by turn 1: %q", p)
		}
	}

	// Turn 3 in SAME thread: genuine anaphoric follow-up MUST carry turn 2 context.
	third := kbAsk(t, ts, client, employee, "แล้วต้องทำอย่างไรต่อ", first.ConversationID)
	if third.Refused || len(third.Citations) == 0 || third.Citations[0].ArticleID != cl005ID {
		t.Fatalf("turn 3 anaphoric follow-up lost CL-005 topic: %+v", third)
	}
	mu.Lock()
	turn3Prompts := append([]string(nil), seenPrompts...)
	mu.Unlock()
	foundCarry := false
	for _, p := range turn3Prompts {
		if strings.Contains(p, "ถามต่อจากคำถามก่อนหน้า") {
			foundCarry = true
		}
	}
	if !foundCarry {
		t.Fatalf("turn 3 anaphoric follow-up did not carry previous turn context: %q", turn3Prompts)
	}
}

func kbMLXServerWithCapture(t *testing.T, env *daemonEnv, mu *sync.Mutex, captured *[]string, reply string) {
	t.Helper()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
		case "/v1/models":
			data := []map[string]string{}
			for _, id := range kbMLXModels {
				data = append(data, map[string]string{"id": id, "object": "model"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
		case "/v1/chat/completions":
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			for _, m := range req.Messages {
				if m.Role == "user" {
					*captured = append(*captured, m.Content)
				}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": reply}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mock.Close)
	env.AIProvider = ""
	env.MLXHost = mock.URL
	env.AIBaseURL = ""
	env.AIModel = ""
}

func TestKBDegradedNoticeOmittedOnRefusalAndStructuredOnAnswer(t *testing.T) {
	env := testEnv()
	modelAns := "พนักงานมีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]"
	modelFail := false
	var chatModels []string
	kbMLXServer(t, env, &modelAns, &modelFail, &chatModels)
	env.AIProvider = ""

	embedPath := t.TempDir()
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
	rt.unloadIdleModels(time.Now(), 10*time.Minute, 10*time.Minute, memoryPressureCritical)

	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// 1. Refused question under degraded embedder: NO degraded_notice and NEVER appended to answer.
	refused := kbAsk(t, ts, client, employee, "ราคาหุ้นดาวอังคารพรุ่งนี้เท่าไร", "")
	if !refused.Refused {
		t.Fatalf("expected refusal for off-topic query, got %+v", refused)
	}
	if refused.DegradedNotice != "" {
		t.Fatalf("refused response must omit degraded_notice, got %q", refused.DegradedNotice)
	}
	if strings.Contains(refused.Answer, kbUnloadedEmbedderLineTH) {
		t.Fatalf("refused answer must not contain unloaded embedder line: %q", refused.Answer)
	}

	// 2. Answered question over SSE (?stream=1): structured degraded_notice on done event, clean answer prose.
	bodyBytes, _ := json.Marshal(map[string]any{"question": "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"})
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/kb/ask?stream=1", bytes.NewReader(bodyBytes))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(employee)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("SSE kb/ask status = %d", res.StatusCode)
	}
	var doneEvt *kbAskDoneEvent
	scanner := bufio.NewScanner(res.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var evt kbAskDoneEvent
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt) == nil && evt.Type == "done" {
			doneEvt = &evt
		}
	}
	if doneEvt == nil {
		t.Fatal("missing SSE done event")
	}
	if doneEvt.Refused {
		t.Fatalf("expected answered SSE response, got refused: %+v", doneEvt)
	}
	if doneEvt.DegradedNotice != kbUnloadedEmbedderLineTH {
		t.Fatalf("SSE done degraded_notice = %q, want %q", doneEvt.DegradedNotice, kbUnloadedEmbedderLineTH)
	}
	if strings.Contains(doneEvt.Answer, kbUnloadedEmbedderLineTH) {
		t.Fatalf("SSE done answer mixed degraded_notice into prose: %q", doneEvt.Answer)
	}
}

func TestColdEmbedderSkipsWarnAndCriticalPressure(t *testing.T) {
	t.Parallel()
	if interactiveMLXEmbedTimeout != 8*time.Second {
		t.Fatalf("interactiveMLXEmbedTimeout = %s, want 8s", interactiveMLXEmbedTimeout)
	}

	var calls atomic.Int32
	var pressure atomic.Int32
	vec := make([]float32, 32)
	vec[0] = 1.0

	rt := &daemonRuntime{
		dataFactory:      datafactory.NewStore(t.TempDir()),
		memoryPressureFn: func() int { return int(pressure.Load()) },
		mlxEmbedFn: func(_ context.Context, _ string, texts []string) ([][]float32, error) {
			calls.Add(1)
			out := make([][]float32, len(texts))
			for i := range out {
				out[i] = vec
			}
			return out, nil
		},
	}
	rt.aiManaged = &managedAIRuntime{
		Provider:  "mlx",
		ModelID:   kbMLXChatModel,
		Origin:    "http://127.0.0.1:1",
		automatic: true,
		done:      make(chan struct{}),
	}
	embedBackend := localAIBackend{Protocol: mlxEmbedProtocol, ModelPath: "/tmp/fake-embed"}

	// With normal pressure a cold model can run and populate the interactive cache.
	pressure.Store(0)
	if _, ok := rt.embedTextsBackend(withInteractiveEmbed(context.Background()), embedBackend, "embed", []string{"ห้องฉุกเฉิน"}); !ok || calls.Load() != 1 {
		t.Fatalf("normal pressure must not skip cold embedder: ok=%v calls=%d", ok, calls.Load())
	}

	for _, level := range []int32{memoryPressureWarn, memoryPressureCritical} {
		pressure.Store(level)
		if _, ok := rt.embedTextsBackend(withInteractiveEmbed(t.Context()), embedBackend, "embed", []string{"uncached"}); ok || calls.Load() != 1 {
			t.Fatalf("pressure %d must skip cold embedder: ok=%v calls=%d", level, ok, calls.Load())
		}
	}
}
