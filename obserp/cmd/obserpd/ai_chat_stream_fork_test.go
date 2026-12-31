package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type kbSSEEvent struct {
	Saved          bool         `json:"saved"`
	Type           string       `json:"type"`
	Stage          string       `json:"stage,omitempty"`
	Delta          string       `json:"delta,omitempty"`
	ConversationID string       `json:"conversation_id,omitempty"`
	MessageID      string       `json:"message_id,omitempty"`
	Answer         string       `json:"answer,omitempty"`
	Refused        bool         `json:"refused,omitempty"`
	AnswerSource   string       `json:"answer_source,omitempty"`
	Citations      []kbCitation `json:"citations,omitempty"`
	Related        []kbRelated  `json:"related,omitempty"`
	SuggestTicket  bool         `json:"suggest_ticket,omitempty"`
	Code           string       `json:"code,omitempty"`
	Message        string       `json:"message,omitempty"`
}

func readKBSSEEvents(t *testing.T, body io.Reader) []kbSSEEvent {
	t.Helper()
	var events []kbSSEEvent
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" {
			continue
		}
		var ev kbSSEEvent
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			t.Fatalf("invalid SSE JSON %q: %v", raw, err)
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read SSE stream: %v", err)
	}
	return events
}

func TestKBAskSSEStreamsTokensStripsThinkAndPersists(t *testing.T) {
	env := testEnv()
	cache := t.TempDir()
	t.Setenv("HF_HUB_CACHE", cache)
	kbHFCacheModel(t, cache, "acme/thai-listener", "whisper", "WhisperForConditionalGeneration")

	var sawStreamReq atomic.Bool
	var midStreamHold atomic.Bool
	midStreamReleased := make(chan struct{})
	var releaseOnce sync.Once

	mockMLX := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/v1/models":
			data := []map[string]string{{"id": kbMLXChatModel, "object": "model"}}
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
		case "/v1/chat/completions":
			var body struct {
				Stream bool `json:"stream"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Stream {
				sawStreamReq.Store(true)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			fl, _ := w.(http.Flusher)
			writeChunk := func(delta map[string]any) {
				b, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{{"delta": delta}},
				})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
				if fl != nil {
					fl.Flush()
				}
			}
			if midStreamHold.Load() {
				writeChunk(map[string]any{"content": "<think>วิเคราะห์</think>คำตอบบางส่วนที่สร้างแล้ว [1]"})
				select {
				case <-r.Context().Done():
				case <-midStreamReleased:
				case <-time.After(10 * time.Second):
				}
				return
			}
			// Split <think>...</think> across awkward chunk boundaries and include reasoning_content.
			chunks := []map[string]any{
				{"reasoning_content": "ความลับภายในที่ต้องไม่หลุด"},
				{"content": "<th"},
				{"content": "ink>คิดในใจแบบลับ"},
				{"content": "</th"},
				{"content": "ink>\n\nพนักงานมีสิทธิ์"},
				{"content": "ลาพักร้อนปีละ "},
				{"content": "10 วันทำงาน [1]"},
			}
			for _, c := range chunks {
				writeChunk(c)
			}
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			if fl != nil {
				fl.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMLX.Close()
	env.AIProvider = "mlx"
	env.AIBaseURL = mockMLX.URL
	env.MLXHost = mockMLX.URL

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// 1. SSE via Accept: text/event-stream
	payload, _ := json.Marshal(map[string]any{"question": "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"})
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/kb/ask", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Origin", ts.URL)
	req.AddCookie(employee)

	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("SSE kb/ask request: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		b := readAllClose(t, res)
		t.Fatalf("expected 200 SSE, got %d: %s", res.StatusCode, b)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "text/event-stream") {
		_ = res.Body.Close()
		t.Fatalf("expected Content-Type text/event-stream, got %q", ct)
	}
	if res.Header.Get("Connection") == "keep-alive" {
		t.Error("hop by hop connection header")
	}
	events := readKBSSEEvents(t, res.Body)
	_ = res.Body.Close()

	if !sawStreamReq.Load() {
		t.Fatal("expected upstream MLX request to set stream=true")
	}
	if len(events) < 5 {
		t.Fatalf("expected conversation, status(searching), status(answering), tokens, done; got %d events: %+v", len(events), events)
	}
	if events[0].Type != "conversation" || events[0].ConversationID == "" {
		t.Fatalf("event[0] want conversation with id, got %+v", events[0])
	}
	if events[1].Type != "status" || events[1].Stage != "searching" {
		t.Fatalf("event[1] want status(searching), got %+v", events[1])
	}
	if events[2].Type != "status" || events[2].Stage != "answering" {
		t.Fatalf("event[2] want status(answering), got %+v", events[2])
	}

	var tokenText strings.Builder
	tokenCount := 0
	var doneEv *kbSSEEvent
	for i := range events {
		ev := events[i]
		switch ev.Type {
		case "token":
			tokenCount++
			tokenText.WriteString(ev.Delta)
		case "done":
			e := ev
			doneEv = &e
		}
	}
	if tokenCount < 2 {
		t.Fatalf("expected incremental token deltas (>=2), got %d (%q)", tokenCount, tokenText.String())
	}
	streamed := tokenText.String()
	for _, forbidden := range []string{"<think>", "</think>", "คิดในใจแบบลับ", "ความลับภายในที่ต้องไม่หลุด"} {
		if strings.Contains(streamed, forbidden) {
			t.Fatalf("streamed tokens leaked think/reasoning %q in %q", forbidden, streamed)
		}
	}
	if !strings.Contains(streamed, "10 วันทำงาน") {
		t.Fatalf("streamed tokens missing answer text: %q", streamed)
	}
	if doneEv == nil {
		t.Fatalf("missing done event in %+v", events)
	}
	if !doneEv.Saved || doneEv.ConversationID != events[0].ConversationID || doneEv.MessageID == "" {
		t.Fatalf("done event missing ids: %+v", doneEv)
	}
	if doneEv.Refused || doneEv.AnswerSource != "model" || len(doneEv.Citations) == 0 || doneEv.SuggestTicket {
		t.Fatalf("unexpected done payload: %+v", doneEv)
	}

	// Verify both user and assistant turns persisted in DB.
	threadRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+doneEv.ConversationID, nil, employee)
	var thread struct {
		Messages []kbMessage `json:"messages"`
	}
	if body := readAllClose(t, threadRes); threadRes.StatusCode != http.StatusOK || json.Unmarshal(body, &thread) != nil {
		t.Fatalf("GET kb conversation: %d %s", threadRes.StatusCode, body)
	}
	if len(thread.Messages) != 2 || thread.Messages[0].Role != "user" || thread.Messages[1].Role != "assistant" {
		t.Fatalf("expected 2 persisted turns (user+assistant), got %+v", thread.Messages)
	}
	if !strings.Contains(thread.Messages[1].Content, "10 วันทำงาน") {
		t.Fatalf("persisted assistant content unexpected: %q", thread.Messages[1].Content)
	}

	// 2. Also verify ?stream=1 triggers SSE mode even without Accept: text/event-stream.
	reqQ, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/kb/ask?stream=1", bytes.NewReader(payload))
	reqQ.Header.Set("Content-Type", "application/json")
	reqQ.Header.Set("Origin", ts.URL)
	reqQ.AddCookie(employee)
	resQ, err := client.Do(reqQ)
	if err != nil {
		t.Fatalf("?stream=1 kb/ask: %v", err)
	}
	if !strings.Contains(strings.ToLower(resQ.Header.Get("Content-Type")), "text/event-stream") {
		_ = resQ.Body.Close()
		t.Fatalf("?stream=1 expected text/event-stream, got %q", resQ.Header.Get("Content-Type"))
	}
	eventsQ := readKBSSEEvents(t, resQ.Body)
	_ = resQ.Body.Close()
	if len(eventsQ) == 0 || eventsQ[len(eventsQ)-1].Type != "done" {
		t.Fatalf("?stream=1 missing done event: %+v", eventsQ)
	}

	// 3. Mid-stream client cancel after partial tokens still persists the generated partial answer.
	midStreamHold.Store(true)
	defer releaseOnce.Do(func() { close(midStreamReleased) })
	abortCtx, abortCancel := context.WithCancel(context.Background())
	defer abortCancel()
	reqAbort, _ := http.NewRequestWithContext(abortCtx, http.MethodPost, ts.URL+"/api/v2/ai/kb/ask", bytes.NewReader(payload))
	reqAbort.Header.Set("Content-Type", "application/json")
	reqAbort.Header.Set("Accept", "text/event-stream")
	reqAbort.Header.Set("Origin", ts.URL)
	reqAbort.AddCookie(employee)
	resAbort, err := client.Do(reqAbort)
	if err != nil {
		t.Fatalf("abortable SSE kb/ask: %v", err)
	}
	var abortConvID string
	sc := bufio.NewScanner(resAbort.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev kbSSEEvent
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev) != nil {
			continue
		}
		if ev.Type == "conversation" {
			abortConvID = ev.ConversationID
		}
		if ev.Type == "token" && strings.Contains(ev.Delta, "คำตอบบางส่วน") {
			abortCancel()
			break
		}
	}
	_ = resAbort.Body.Close()
	if abortConvID == "" {
		t.Fatal("did not receive conversation event before abort")
	}
	// Poll briefly for background Phase 2 DB write to complete.
	var persistedPartial bool
	for range 40 {
		tr := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+abortConvID, nil, employee)
		var th struct {
			Messages []kbMessage `json:"messages"`
		}
		body := readAllClose(t, tr)
		if tr.StatusCode == http.StatusOK && json.Unmarshal(body, &th) == nil && len(th.Messages) == 2 &&
			strings.Contains(th.Messages[1].Content, "คำตอบบางส่วน") {
			persistedPartial = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !persistedPartial {
		t.Fatal("expected partial generated assistant answer to persist after mid-stream client disconnect")
	}
}

func TestKBAskNonSSELegacyJSONUnchanged(t *testing.T) {
	env := testEnv()
	ans := "พนักงานมีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]"
	fail := false
	var chatModels []string
	kbMLXServer(t, env, &ans, &fail, &chatModels)

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/ask", map[string]any{
		"question": "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี",
	}, employee)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("legacy kb/ask status=%d body=%s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "application/json") {
		t.Fatalf("expected application/json for non-SSE kb/ask, got %q", ct)
	}
	var out kbAskResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode legacy kbAskResponse: %v body=%s", err, body)
	}
	if out.ConversationID == "" || out.MessageID == "" || out.AnswerSource != "model" || out.Refused || len(out.Citations) == 0 {
		t.Fatalf("unexpected legacy kbAskResponse: %+v", out)
	}
}

func TestFastPathRetrievalGuardUnderMemoryPressureAndSlowWorkers(t *testing.T) {
	// 1. pressureIdle tuning: warn=5m, critical=30s.
	if got := pressureIdle(memoryPressureWarn, false); got != 5*time.Minute {
		t.Fatalf("pressureIdle(warn, false) = %s, want 5m", got)
	}
	if got := pressureIdle(memoryPressureCritical, false); got != 30*time.Second {
		t.Fatalf("pressureIdle(critical, false) = %s, want 30s", got)
	}

	env := testEnv()
	ans := "พนักงานมีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]"
	fail := false
	var chatModels []string
	kbMLXServer(t, env, &ans, &fail, &chatModels)
	env.AIProvider = "" // allow local role plan for embedding/rerank

	var embedCalls, rerankCalls atomic.Int32
	var pressure atomic.Int32
	pressure.Store(memoryPressureCritical)

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:            env,
		DataFactoryDir: t.TempDir(),
	})

	client := &http.Client{Timeout: 10 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// Wait for initial startup fixture KB lexical indexing to settle before attaching the slow mock MLX workers.
	rt.kbIndexRequest(fixtureOrgID)
	kbWaitFor(t, 5*time.Second, "fixture KB lexically indexed", func() bool { return kbAllPublishedIndexed(rt) })

	rt.memoryPressureFn = func() int { return int(pressure.Load()) }
	rt.interactiveEmbedTimeout = 150 * time.Millisecond
	rt.rerankTimeout = 150 * time.Millisecond
	rt.mlxEmbedFn = func(ctx context.Context, _ string, _ []string) ([][]float32, error) {
		embedCalls.Add(1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			return nil, context.DeadlineExceeded
		}
	}
	rt.mlxRerankFn = func(ctx context.Context, _ string, _ string, _ []string) ([]float64, error) {
		rerankCalls.Add(1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			return nil, context.DeadlineExceeded
		}
	}
	rt.rolePlans.mu.Lock()
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{
		{Role: "embedding", Backend: "mlx", Model: "mlx-community/Qwen3-Embedding-4B-4bit-DWQ", Path: "/tmp/fake-embed"},
		{Role: "rerank", Backend: "mlx", Model: "mlx-community/Qwen3-Reranker-0.6B-4bit", Path: "/tmp/fake-rerank"},
	}
	rt.rolePlans.at = time.Now()
	rt.rolePlans.mu.Unlock()

	// Simulate resident chat model.
	rt.aiMu.Lock()
	rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: kbMLXChatModel, Origin: env.MLXHost, automatic: true, done: make(chan struct{})}
	rt.aiMu.Unlock()

	// A. Under critical memory pressure (>= critical) with cold embedder & resident chat,
	// embedder and reranker cold-starts are skipped immediately and lexical fallback answers fast.
	start := time.Now()
	resp := kbAsk(t, ts, client, employee, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("under memory pressure, kb/ask stalled for %s", elapsed)
	}
	if embedCalls.Load() != 0 {
		t.Fatalf("expected cold MLX embedder to be skipped under memory pressure, got %d calls", embedCalls.Load())
	}
	if scores, down := rt.rerankScores(context.Background(), "ลาพักร้อน", []string{"doc1", "doc2"}); scores != nil || !down || rerankCalls.Load() != 0 {
		t.Fatalf("expected cold MLX reranker to be skipped under memory pressure: scores=%v down=%v calls=%d", scores, down, rerankCalls.Load())
	}
	if resp.Refused || resp.AnswerSource != "model" || len(resp.Citations) == 0 {
		t.Fatalf("expected lexical fallback model answer under memory pressure, got %+v", resp)
	}

	// B. Under normal pressure, slow embedder & reranker time out cleanly within bounded budget (never 20s stall).
	pressure.Store(0)
	start = time.Now()
	respSlow := kbAsk(t, ts, client, employee, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
	elapsed = time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("slow embedder stalled kb/ask for %s", elapsed)
	}
	if embedCalls.Load() != 1 {
		t.Fatalf("expected slow embedder to be attempted once under normal pressure, got %d calls", embedCalls.Load())
	}
	if respSlow.Refused || respSlow.AnswerSource != "model" || len(respSlow.Citations) == 0 {
		t.Fatalf("expected lexical fallback after slow embedder timeout, got %+v", respSlow)
	}
	startRerank := time.Now()
	if scores, down := rt.rerankScores(context.Background(), "ลาพักร้อน", []string{"doc1", "doc2"}); scores != nil || !down || rerankCalls.Load() != 1 {
		t.Fatalf("expected slow reranker to fail cleanly: scores=%v down=%v calls=%d", scores, down, rerankCalls.Load())
	}
	if time.Since(startRerank) > time.Second {
		t.Fatalf("slow reranker exceeded bounded timeout: %s", time.Since(startRerank))
	}
}

func TestAIConversationForkERPAndKBIsolationAndBounds(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	mockAI := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
		case "/v1/chat/completions":
			readOpenAIChat(r)
			writeOpenAIReply(w, true, "คำตอบ ERP ทดสอบ")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	colleague := rewindTestUser(t, rt, ts, client, fixtureOrgID)
	outsider := rewindTestUser(t, rt, ts, client, "")
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	hr := kbLogin(t, ts, client, fixtureKBHREmail)

	// --- Seed ERP conversation with 2 turns (4 messages) ---
	createRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations", map[string]string{"title": "สรุปงบประจำเดือน"}, owner)
	var created struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	if body := readAllClose(t, createRes); createRes.StatusCode != http.StatusCreated || json.Unmarshal(body, &created) != nil || created.Item.ID == "" {
		t.Fatalf("create ERP conv: %d %s", createRes.StatusCode, body)
	}
	erpID := created.Item.ID
	for _, msg := range []string{"คำถาม ERP รอบ 1", "คำถาม ERP รอบ 2"} {
		r := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"conversation_id": erpID,
			"model":           "qwen3.5:9b-q4_K_M",
			"scope":           "erp",
			"message":         msg,
		}, owner)
		if b := readAllClose(t, r); r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"saved":true`) {
			t.Fatalf("seed ERP chat %q: %d %s", msg, r.StatusCode, b)
		}
	}

	// Fork ERP at through_index=1 (first turn: 2 messages).
	forkERPRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations/fork", map[string]any{
		"source":          "erp",
		"conversation_id": erpID,
		"through_index":   1,
	}, owner)
	var forkERP struct {
		Source    string           `json:"source"`
		ID        string           `json:"id"`
		Title     string           `json:"title"`
		UpdatedAt string           `json:"updated_at"`
		Messages  []map[string]any `json:"messages"`
	}
	if body := readAllClose(t, forkERPRes); forkERPRes.StatusCode != http.StatusOK || json.Unmarshal(body, &forkERP) != nil {
		t.Fatalf("fork ERP failed: %d %s", forkERPRes.StatusCode, body)
	}
	if forkERP.Source != "erp" || forkERP.ID == "" || forkERP.ID == erpID {
		t.Fatalf("unexpected ERP fork metadata: %+v", forkERP)
	}
	if !strings.Contains(forkERP.Title, "(แยกแชท)") {
		t.Fatalf("expected default ERP fork title with (แยกแชท), got %q", forkERP.Title)
	}
	if len(forkERP.Messages) != 2 || stringValue(forkERP.Messages[0]["content"]) != "คำถาม ERP รอบ 1" {
		t.Fatalf("expected 2 forked ERP messages matching prefix 0..1, got %+v", forkERP.Messages)
	}

	// Verify forked ERP conversation exists in DB and original still has 4 messages.
	getForkERP := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/conversations?id="+forkERP.ID, nil, owner)
	var gotForkERP struct {
		Item struct {
			Messages []map[string]any `json:"messages"`
		} `json:"item"`
	}
	if body := readAllClose(t, getForkERP); getForkERP.StatusCode != http.StatusOK || json.Unmarshal(body, &gotForkERP) != nil || len(gotForkERP.Item.Messages) != 2 {
		t.Fatalf("GET forked ERP conv: %d %s", getForkERP.StatusCode, body)
	}
	getOrigERP := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/conversations?id="+erpID, nil, owner)
	var gotOrigERP struct {
		Item struct {
			Messages []map[string]any `json:"messages"`
		} `json:"item"`
	}
	if body := readAllClose(t, getOrigERP); getOrigERP.StatusCode != http.StatusOK || json.Unmarshal(body, &gotOrigERP) != nil || len(gotOrigERP.Item.Messages) != 4 {
		t.Fatalf("original ERP conv should remain untouched (4 msgs): %d %s", getOrigERP.StatusCode, body)
	}

	// Fork ERP with omitted through_index + custom title -> forks all 4 messages.
	forkFullERP := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations/fork", map[string]any{
		"source":          "erp",
		"conversation_id": erpID,
		"title":           "สาขาวิเคราะห์ Q4",
	}, owner)
	var fullERP struct {
		Title    string           `json:"title"`
		Messages []map[string]any `json:"messages"`
	}
	if body := readAllClose(t, forkFullERP); forkFullERP.StatusCode != http.StatusOK || json.Unmarshal(body, &fullERP) != nil || fullERP.Title != "สาขาวิเคราะห์ Q4" || len(fullERP.Messages) != 4 {
		t.Fatalf("fork full ERP: %d %s", forkFullERP.StatusCode, body)
	}

	// --- Seed KB conversation with 2 turns (4 messages) ---
	kbTurn1 := kbAsk(t, ts, client, employee, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
	kbTurn2 := kbAsk(t, ts, client, employee, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", kbTurn1.ConversationID)
	kbID := kbTurn2.ConversationID

	// Fork KB at through_index=1 (first turn: 2 messages).
	forkKBRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations/fork", map[string]any{
		"source":          "kb",
		"conversation_id": kbID,
		"through_index":   1,
	}, employee)
	var forkKB struct {
		Source    string      `json:"source"`
		ID        string      `json:"id"`
		Title     string      `json:"title"`
		UpdatedAt string      `json:"updated_at"`
		Messages  []kbMessage `json:"messages"`
	}
	if body := readAllClose(t, forkKBRes); forkKBRes.StatusCode != http.StatusOK || json.Unmarshal(body, &forkKB) != nil {
		t.Fatalf("fork KB failed: %d %s", forkKBRes.StatusCode, body)
	}
	if forkKB.Source != "kb" || forkKB.ID == "" || forkKB.ID == kbID {
		t.Fatalf("unexpected KB fork metadata: %+v", forkKB)
	}
	if !strings.Contains(forkKB.Title, "(แยกแชท)") {
		t.Fatalf("expected default KB fork title with (แยกแชท), got %q", forkKB.Title)
	}
	if len(forkKB.Messages) != 2 || forkKB.Messages[0].Role != "user" || forkKB.Messages[1].Role != "assistant" {
		t.Fatalf("expected 2 forked KB messages (user+assistant), got %+v", forkKB.Messages)
	}
	if forkKB.Messages[1].ID == kbTurn1.MessageID {
		t.Fatalf("forked KB message reused original UUID %s", kbTurn1.MessageID)
	}
	if len(forkKB.Messages[1].Citations) == 0 {
		t.Fatalf("expected forked KB assistant message to preserve citations, got %+v", forkKB.Messages[1])
	}

	// Verify forked KB conversation persisted in DB in ascending order & original untouched (4 messages).
	getForkKB := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+forkKB.ID, nil, employee)
	var gotForkKB struct {
		Messages []kbMessage `json:"messages"`
	}
	if body := readAllClose(t, getForkKB); getForkKB.StatusCode != http.StatusOK || json.Unmarshal(body, &gotForkKB) != nil {
		t.Fatalf("GET forked KB conv: %d %s", getForkKB.StatusCode, body)
	}
	if len(gotForkKB.Messages) != 2 || gotForkKB.Messages[0].Role != "user" || gotForkKB.Messages[1].Role != "assistant" {
		t.Fatalf("GET forked KB conv wrong order/count: %+v", gotForkKB.Messages)
	}
	getOrigKB := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+kbID, nil, employee)
	var gotOrigKB struct {
		Messages []kbMessage `json:"messages"`
	}
	if body := readAllClose(t, getOrigKB); getOrigKB.StatusCode != http.StatusOK || json.Unmarshal(body, &gotOrigKB) != nil || len(gotOrigKB.Messages) != 4 {
		t.Fatalf("original KB conv should remain untouched (4 msgs): %d %s", getOrigKB.StatusCode, body)
	}

	// --- Cross-user & cross-org isolation MUST return 404 ---
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		source string
		id     string
	}{
		{"erp-same-org-other-user", colleague, "erp", erpID},
		{"erp-other-org", outsider, "erp", erpID},
		{"kb-same-org-other-user", hr, "kb", kbID},
		{"kb-other-org", outsider, "kb", kbID},
	} {
		r := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations/fork", map[string]any{
			"source":          tc.source,
			"conversation_id": tc.id,
			"through_index":   0,
		}, tc.cookie)
		b := readAllClose(t, r)
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d %s", tc.name, r.StatusCode, b)
		}
	}

	// --- Validation errors MUST return 400 ---
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		body   map[string]any
	}{
		{"invalid-source", owner, map[string]any{"source": "slack", "conversation_id": erpID, "through_index": 0}},
		{"missing-id", owner, map[string]any{"source": "erp", "conversation_id": ""}},
		{"erp-negative-index", owner, map[string]any{"source": "erp", "conversation_id": erpID, "through_index": -1}},
		{"erp-oob-index", owner, map[string]any{"source": "erp", "conversation_id": erpID, "through_index": 99}},
		{"kb-negative-index", employee, map[string]any{"source": "kb", "conversation_id": kbID, "through_index": -1}},
		{"kb-oob-index", employee, map[string]any{"source": "kb", "conversation_id": kbID, "through_index": 99}},
		{"kb-invalid-uuid", employee, map[string]any{"source": "kb", "conversation_id": "not-a-uuid", "through_index": 0}},
	} {
		r := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations/fork", tc.body, tc.cookie)
		b := readAllClose(t, r)
		if r.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d %s", tc.name, r.StatusCode, b)
		}
	}
}

func TestIsStreamingProxyRequestForKBAsk(t *testing.T) {
	t.Parallel()
	sseReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1/api/v2/ai/kb/ask", nil)
	sseReq.Header.Set("Accept", "text/event-stream")
	if !isStreamingProxyRequest(sseReq) {
		t.Fatal("expected isStreamingProxyRequest=true for /api/v2/ai/kb/ask with Accept: text/event-stream")
	}

	queryReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1/api/v2/ai/kb/ask?stream=1", nil)
	queryReq.Header.Set("Accept", "application/json")
	if !isStreamingProxyRequest(queryReq) {
		t.Fatal("expected isStreamingProxyRequest=true for /api/v2/ai/kb/ask?stream=1")
	}

	jsonReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1/api/v2/ai/kb/ask", nil)
	jsonReq.Header.Set("Accept", "application/json")
	if isStreamingProxyRequest(jsonReq) {
		t.Fatal("expected isStreamingProxyRequest=false for legacy JSON /api/v2/ai/kb/ask")
	}
}

func TestKBAskSSEUpstreamEOFWithoutDoneFallsBack(t *testing.T) {
	env := testEnv()
	cache := t.TempDir()
	t.Setenv("HF_HUB_CACHE", cache)
	kbHFCacheModel(t, cache, "acme/thai-listener", "whisper", "WhisperForConditionalGeneration")

	mockMLX := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object": "list",
				"data":   []map[string]string{{"id": kbMLXChatModel, "object": "model"}},
			})
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			b, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": "คำตอบครึ่งประโยคที่ยังไม่จบ"}}},
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			if fl != nil {
				fl.Flush()
			}
			// Return without [DONE] or finish_reason to simulate upstream MLX EOF mid-sentence.
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMLX.Close()
	env.AIProvider = "mlx"
	env.AIBaseURL = mockMLX.URL
	env.MLXHost = mockMLX.URL

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	payload, _ := json.Marshal(map[string]any{"question": "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/kb/ask", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Origin", ts.URL)
	req.AddCookie(employee)

	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("SSE request: %v", err)
	}
	events := readKBSSEEvents(t, res.Body)
	_ = res.Body.Close()

	var doneEv *kbSSEEvent
	for i := range events {
		if events[i].Type == "done" {
			e := events[i]
			doneEv = &e
		}
	}
	if doneEv == nil {
		t.Fatalf("missing done event: %+v", events)
	}
	if doneEv.AnswerSource != "fallback" {
		t.Fatalf("upstream EOF without [DONE] must fall back, got answer_source=%q answer=%q", doneEv.AnswerSource, doneEv.Answer)
	}
	if strings.Contains(doneEv.Answer, "คำตอบครึ่งประโยคที่ยังไม่จบ") {
		t.Fatalf("truncated upstream text leaked into final answer: %q", doneEv.Answer)
	}
}

func TestKBAskSSEMidStreamDisconnectSkipsRefusalAndEmptyStripped(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream string
	}{
		{"refusal-text", kbRefusalText},
		{"invalid-citation-only", "[99]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testEnv()
			cache := t.TempDir()
			t.Setenv("HF_HUB_CACHE", cache)
			kbHFCacheModel(t, cache, "acme/thai-listener", "whisper", "WhisperForConditionalGeneration")

			mockMLX := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/health":
					w.WriteHeader(http.StatusOK)
				case "/v1/models":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"object": "list",
						"data":   []map[string]string{{"id": kbMLXChatModel, "object": "model"}},
					})
				case "/v1/chat/completions":
					w.Header().Set("Content-Type", "text/event-stream")
					fl, _ := w.(http.Flusher)
					b, _ := json.Marshal(map[string]any{
						"choices": []map[string]any{{"delta": map[string]any{"content": tc.stream}}},
					})
					_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
					if fl != nil {
						fl.Flush()
					}
					select {
					case <-r.Context().Done():
					case <-time.After(10 * time.Second):
					}
				default:
					http.NotFound(w, r)
				}
			}))
			defer mockMLX.Close()
			env.AIProvider = "mlx"
			env.AIBaseURL = mockMLX.URL
			env.MLXHost = mockMLX.URL

			_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
			client := &http.Client{Timeout: 20 * time.Second}
			employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

			payload, _ := json.Marshal(map[string]any{"question": "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"})
			reqCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, _ := http.NewRequestWithContext(reqCtx, http.MethodPost, ts.URL+"/api/v2/ai/kb/ask", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "text/event-stream")
			req.Header.Set("Origin", ts.URL)
			req.AddCookie(employee)

			res, err := client.Do(req)
			if err != nil {
				t.Fatalf("SSE request: %v", err)
			}
			var convID string
			sc := bufio.NewScanner(res.Body)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if !strings.HasPrefix(line, "data:") {
					continue
				}
				var ev kbSSEEvent
				if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev) != nil {
					continue
				}
				if ev.Type == "conversation" {
					convID = ev.ConversationID
				}
				if ev.Type == "token" {
					cancel()
					break
				}
			}
			_ = res.Body.Close()
			if convID == "" {
				t.Fatal("missing conversation event before disconnect")
			}
			// Wait briefly for server handler teardown, then confirm NO bogus assistant row exists.
			time.Sleep(150 * time.Millisecond)
			tr := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+convID, nil, employee)
			var th struct {
				Messages []kbMessage `json:"messages"`
			}
			body := readAllClose(t, tr)
			if tr.StatusCode != http.StatusOK || json.Unmarshal(body, &th) != nil {
				t.Fatalf("GET kb conversation: %d %s", tr.StatusCode, body)
			}
			if len(th.Messages) != 1 || th.Messages[0].Role != "user" {
				t.Fatalf("%s: expected only user message after abort, got %+v", tc.name, th.Messages)
			}
		})
	}
}

type failReadERPStore struct {
	erpwire.Store
	readErr error
}

func (f *failReadERPStore) Read(ctx context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	if f.readErr != nil {
		return f.readErr
	}
	return f.Store.Read(ctx, actor, fn)
}

func TestKBAskSSEErrorEventSanitizesRawStoreErrors(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	rawSecretErr := errors.New(`ERROR: relation "public.secret_pg_tbl" violates constraint "pk_secret" (SQLSTATE 23505)`)
	origStore := rt.erpStore
	rt.erpStore = &failReadERPStore{Store: origStore, readErr: rawSecretErr}
	t.Cleanup(func() { rt.erpStore = origStore })

	payload, _ := json.Marshal(map[string]any{"question": "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/kb/ask", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Origin", ts.URL)
	req.AddCookie(employee)

	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("SSE request: %v", err)
	}
	events := readKBSSEEvents(t, res.Body)
	_ = res.Body.Close()

	var errEv *kbSSEEvent
	for i := range events {
		if events[i].Type == "error" {
			e := events[i]
			errEv = &e
		}
	}
	if errEv == nil {
		t.Fatalf("expected SSE error event, got %+v", events)
	}
	if errEv.Code != "kb_retrieve_failed" || strings.TrimSpace(errEv.Message) == "" {
		t.Fatalf("unexpected SSE error payload: %+v", errEv)
	}
	for _, leaked := range []string{"SQLSTATE", "secret_pg_tbl", "pk_secret", "relation"} {
		if strings.Contains(errEv.Message, leaked) {
			t.Fatalf("SSE error leaked raw store detail %q in %q", leaked, errEv.Message)
		}
	}
}

func TestKBForkFixedSecondClockOrderingFollowUpAndRefork(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	fixedSec := time.Now().UTC().Truncate(time.Second)

	_, ts := startBoundTestDaemon(t, daemonConfig{
		Env:            env,
		DataFactoryDir: t.TempDir(),
		Now:            func() time.Time { return fixedSec },
	})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// Seed a 4-message KB thread (2 turns).
	q1 := "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"
	q2 := "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์"
	q3 := "นโยบายการเบิกค่าเดินทางเป็นอย่างไร"
	t1 := kbAsk(t, ts, client, employee, q1, "")
	_ = kbAsk(t, ts, client, employee, q2, t1.ConversationID)

	// Fork all 4 messages at the exact second-aligned clock.
	forkRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations/fork", map[string]any{
		"source":          "kb",
		"conversation_id": t1.ConversationID,
		"through_index":   3,
	}, employee)
	var forked struct {
		ID       string      `json:"id"`
		Messages []kbMessage `json:"messages"`
	}
	if body := readAllClose(t, forkRes); forkRes.StatusCode != http.StatusOK || json.Unmarshal(body, &forked) != nil {
		t.Fatalf("fork KB failed: %d %s", forkRes.StatusCode, body)
	}
	if len(forked.Messages) != 4 {
		t.Fatalf("expected 4 forked messages, got %d", len(forked.Messages))
	}
	const wantLayout = "2006-01-02T15:04:05.000000Z"
	fixedSecStr := fixedSec.Format(wantLayout)
	for i, m := range forked.Messages {
		if len(m.CreatedAt) != len(wantLayout) || !strings.HasSuffix(m.CreatedAt, "Z") {
			t.Fatalf("msg[%d] created_at %q is not fixed-width UTC %q", i, m.CreatedAt, wantLayout)
		}
		if !(m.CreatedAt < fixedSecStr) {
			t.Fatalf("msg[%d] created_at %q must be strictly before now %q", i, m.CreatedAt, fixedSecStr)
		}
		if i > 0 && !(forked.Messages[i-1].CreatedAt < m.CreatedAt) {
			t.Fatalf("msg[%d] created_at %q not strictly after msg[%d] %q", i, m.CreatedAt, i-1, forked.Messages[i-1].CreatedAt)
		}
	}

	// Verify GET returns exact order [Q1, A1, Q2, A2].
	checkOrder := func(convID string, wantQs []string) {
		t.Helper()
		r := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+convID, nil, employee)
		var th struct {
			Messages []kbMessage `json:"messages"`
		}
		if b := readAllClose(t, r); r.StatusCode != http.StatusOK || json.Unmarshal(b, &th) != nil {
			t.Fatalf("GET %s: %d %s", convID, r.StatusCode, b)
		}
		if len(th.Messages) != len(wantQs)*2 {
			t.Fatalf("conv %s: expected %d messages, got %d (%+v)", convID, len(wantQs)*2, len(th.Messages), th.Messages)
		}
		for i, q := range wantQs {
			u, a := th.Messages[i*2], th.Messages[i*2+1]
			if u.Role != "user" || u.Content != q || a.Role != "assistant" {
				t.Fatalf("conv %s turn %d mismatch: got user=(%s %q) asst=(%s) want %q", convID, i, u.Role, u.Content, a.Role, q)
			}
		}
	}
	checkOrder(forked.ID, []string{q1, q2})

	// Immediately send a follow-up kb/ask on the forked conversation -> follow-up must sort LAST.
	_ = kbAsk(t, ts, client, employee, q3, forked.ID)
	checkOrder(forked.ID, []string{q1, q2, q3})

	// Immediately re-fork at the same fixed second-aligned clock -> all 6 messages keep exact order.
	reforkRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations/fork", map[string]any{
		"source":          "kb",
		"conversation_id": forked.ID,
	}, employee)
	var reforked struct {
		ID string `json:"id"`
	}
	if body := readAllClose(t, reforkRes); reforkRes.StatusCode != http.StatusOK || json.Unmarshal(body, &reforked) != nil || reforked.ID == "" {
		t.Fatalf("re-fork KB failed: %d %s", reforkRes.StatusCode, body)
	}
	checkOrder(reforked.ID, []string{q1, q2, q3})
}

func TestFastPathWarmWorkerEvictionAndBackgroundIndexingNotSkipped(t *testing.T) {
	t.Parallel()
	var embedCalls, rerankCalls atomic.Int32
	var pressure atomic.Int32
	pressure.Store(memoryPressureWarn)
	vec := make([]float32, 32)
	vec[0] = 1.0

	rt := &daemonRuntime{
		dataFactory:      datafactory.NewStore(t.TempDir()),
		memoryPressureFn: func() int { return int(pressure.Load()) },
		mlxEmbedFn: func(_ context.Context, _ string, texts []string) ([][]float32, error) {
			embedCalls.Add(1)
			out := make([][]float32, len(texts))
			for i := range out {
				out[i] = vec
			}
			return out, nil
		},
		mlxRerankFn: func(_ context.Context, _ string, _ string, docs []string) ([]float64, error) {
			rerankCalls.Add(1)
			out := make([]float64, len(docs))
			out[0] = 0.95
			return out, nil
		},
	}
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{
		{Role: "embedding", Backend: "mlx", Model: "mlx-community/Qwen3-Embedding-4B-4bit-DWQ", Path: "/tmp/fake-embed"},
		{Role: "rerank", Backend: "mlx", Model: "mlx-community/Qwen3-Reranker-0.6B-4bit", Path: "/tmp/fake-rerank"},
	}
	rt.rolePlans.at = time.Now()
	rt.aiManaged = &managedAIRuntime{Provider: "mlx", ModelID: kbMLXChatModel, Origin: "http://127.0.0.1:1", automatic: true, done: make(chan struct{})}

	embedBackend := localAIBackend{Protocol: mlxEmbedProtocol, ModelPath: "/tmp/fake-embed"}
	t.Cleanup(func() { rt.dataFactory.ReleaseIdleEmbedder(time.Now(), nil, true) })

	// 1. Live embed + rerank workers are warm: under memoryPressureWarn they still run (not skipped).
	if err := rt.dataFactory.StartTestWorkers(time.Now(), exec.Command("sleep", "30"), exec.Command("sleep", "30")); err != nil {
		t.Fatal(err)
	}
	if !rt.dataFactory.WorkerWarm("embed") || !rt.dataFactory.WorkerWarm("rerank") {
		t.Fatalf("expected live workers warm: embed=%v rerank=%v", rt.dataFactory.WorkerWarm("embed"), rt.dataFactory.WorkerWarm("rerank"))
	}
	if _, ok := rt.embedTextsBackend(withInteractiveEmbed(context.Background()), embedBackend, "embed", []string{"ลาพักร้อน"}); !ok || embedCalls.Load() != 1 {
		t.Fatalf("warm embedder should run under warn pressure: ok=%v calls=%d", ok, embedCalls.Load())
	}
	if scores, down := rt.rerankScores(context.Background(), "ลาพักร้อน", []string{"doc1", "doc2"}); scores == nil || down || rerankCalls.Load() != 1 {
		t.Fatalf("warm reranker should run under warn pressure: scores=%v down=%v calls=%d", scores, down, rerankCalls.Load())
	}

	// 2. Evict idle workers (simulating checkMemoryReleasingIdle during chat load):
	// After eviction the cached query still works. Uncached queries cannot cold-start either model.
	if !rt.dataFactory.ReleaseIdleEmbedder(time.Now(), nil, true) {
		t.Fatal("expected ReleaseIdleEmbedder(force=true) to evict test workers")
	}
	if rt.dataFactory.WorkerWarm("embed") || rt.dataFactory.WorkerWarm("rerank") {
		t.Fatalf("expected evicted workers cold: embed=%v rerank=%v", rt.dataFactory.WorkerWarm("embed"), rt.dataFactory.WorkerWarm("rerank"))
	}
	if _, ok := rt.embedTextsBackend(withInteractiveEmbed(context.Background()), embedBackend, "embed", []string{"ลาพักร้อน"}); !ok || embedCalls.Load() != 1 {
		t.Fatalf("cached query should survive worker eviction under warn pressure: ok=%v calls=%d", ok, embedCalls.Load())
	}
	pressure.Store(memoryPressureCritical)
	if _, ok := rt.embedTextsBackend(withInteractiveEmbed(context.Background()), embedBackend, "embed", []string{"uncached"}); ok || embedCalls.Load() != 1 {
		t.Fatalf("evicted embedder must be skipped under critical pressure (level 4): ok=%v calls=%d", ok, embedCalls.Load())
	}
	pressure.Store(memoryPressureWarn)
	if scores, down := rt.rerankScores(context.Background(), "ลาพักร้อน", []string{"doc1", "doc2"}); scores != nil || !down || rerankCalls.Load() != 1 {
		t.Fatalf("evicted reranker must be skipped under warn pressure: scores=%v down=%v calls=%d", scores, down, rerankCalls.Load())
	}

	// 3. Background 1-chunk indexing (without withInteractiveEmbed) must NOT inherit the interactive skip even at critical pressure.
	pressure.Store(memoryPressureCritical)
	if _, ok := rt.embedTextsBackend(context.Background(), embedBackend, "embed", []string{"บทความ 1 ชังก์"}); !ok || embedCalls.Load() != 2 {
		t.Fatalf("1-chunk background indexing must not inherit interactive skip: ok=%v calls=%d", ok, embedCalls.Load())
	}
}
