package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestG22StreamHeartbeatAndHistory(t *testing.T) {
	captured := make(chan openAIChat, 8)
	finished := make(chan struct{}, 8)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"qwen3.5:9b-q4_K_M"}]}`)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		payload := readOpenAIChat(r)
		if strings.Contains(payload.text(0), kbRouteSystem) {
			time.Sleep(50 * time.Millisecond)
			finished <- struct{}{}
			writeOpenAIReply(w, false, "ASK")
			return
		}
		captured <- payload
		time.Sleep(50 * time.Millisecond)
		finished <- struct{}{}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"first answer"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer model.Close()
	env := testEnv()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = model.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	rt.chatPingInterval = 5 * time.Millisecond
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	req, _ := http.NewRequest("POST", ts.URL+"/api/v2/ai/chat", strings.NewReader(`{"message":"first question","scope":"erp","use_rag":false}`))
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.AddCookie(cookie)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	select {
	case <-finished:
		t.Error("headers arrived after generation")
	default:
	}
	scanner := bufio.NewScanner(resp.Body)
	ping := false
	id := ""
	for scanner.Scan() {
		line := scanner.Text()
		if line == ": ping" {
			ping = true
		}
		var ev map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil && ev["type"] == "meta" {
			id = stringValue(ev["conversation_id"])
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !ping {
		t.Error("no heartbeat")
	}
	if id == "" {
		t.Fatal("no conversation id")
	}
	first := <-captured
	if strings.Contains(first.text(0), "no permission for inventory") {
		t.Error("inventory access misrepresented")
	}
	res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/ai/chat", map[string]any{"message": "second question", "scope": "general", "conversation_id": id, "use_rag": false}, cookie)
	raw := readAllClose(t, res)
	if res.StatusCode != 200 {
		t.Fatal(res.Status, string(raw))
	}
	if !strings.Contains(string(raw), `"memory_locked":false`) || !strings.Contains(string(raw), `"message_id":"`+id+`-3"`) {
		t.Errorf("second turn metadata missing: %.600s", raw)
	}
	select {
	case second := <-captured:
		if !slices.ContainsFunc(second.Messages, func(m map[string]any) bool { return m["content"] == "first answer" }) {
			t.Error("missing stored history")
		}
	default:
		t.Error("missing model call")
	}
	a := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	for range 2 {
		if _, _, err := rt.appendAIConversationUserMessage(t.Context(), a, id, "retry", nil, false, rt.now()); err != nil {
			t.Fatal(err)
		}
	}
	ocr := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/ai/chat", map[string]any{"message": "read the receipt", "scope": "general", "ocr_context_id": "b7a35737-b662-462f-b674-19a9a9cc36c3"}, cookie)
	if data := readAllClose(t, ocr); !strings.Contains(string(data), `"memory_locked":true`) {
		t.Errorf("OCR turn unlocked: %.300s", data)
	}
	state, _ := rt.loadConversationSummary(t.Context(), a, id)
	if len(state.Thread) != 5 {
		t.Errorf("retry produced %d messages", len(state.Thread))
	}
	if msgs, _, err := rt.appendAIConversationUserMessage(t.Context(), a, id, "retry", nil, true, rt.now()); err != nil || len(msgs) != 6 {
		t.Fatalf("a spoken repeat must not inherit the earlier typed origin: %d messages, %v", len(msgs), err)
	}
}

func TestG22MemorySiteScope(t *testing.T) {
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	g := ownerGrant()
	g.SiteCodes = []string{"A"}
	g.OrgWideSites = nil
	a := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, g)
	if a.SiteSelection().Site != "A" {
		t.Fatal(a.SiteSelection())
	}
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_memories"] = nil
	for _, site := range []string{"A", "B", ""} {
		codes := []string{}
		if site != "" {
			codes = append(codes, site)
		}
		rt.memERP.tables["agent_memories"] = append(rt.memERP.tables["agent_memories"], erpwire.Row{"org_id": fixtureOrgID, "user_id": fixtureUserID, "id": "memo" + site, "site_codes": codes, "content": "Meeting notes " + site})
	}
	rt.memERP.mu.Unlock()
	items, err := rt.listActorMemories(t.Context(), a)
	if err != nil || len(items) != 2 || slices.ContainsFunc(items, func(m aiMemoryItem) bool { return m.ID == "memoB" }) {
		t.Errorf("scope = %v %v", items, err)
	}
	thread, err := rt.createChatThread(t.Context(), a, "Scoped", "")
	if err != nil {
		t.Fatal(err)
	}
	id := stringValue(thread["id"])
	if _, _, err := rt.appendAIConversationTurn(t.Context(), a, id, "Local question", "Local answer", "model", rt.now()); err != nil {
		t.Fatal(err)
	}
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_conversation_summaries"] = []erpwire.Row{{"org_id": a.OrgID(), "user_id": a.UserID(), "conversation_id": id, "through": 2, "summary": "Local summary"}}
	rt.memERP.mu.Unlock()
	if state, ok := rt.loadConversationSummary(t.Context(), a, id); !ok || state.Summary != "Local summary" || len(state.Thread) != 2 || state.Thread[1].Content != "Local answer" {
		t.Errorf("same site lost context: %+v", state)
	}
	g.SiteCodes = []string{"B"}
	other := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, g)
	if state, ok := rt.loadConversationSummary(t.Context(), other, id); ok || !state.OtherSite || len(state.Thread) != 0 || state.Summary != "" {
		t.Errorf("cross-site context: %+v", state)
	}
	if _, _, err := rt.appendAIConversationUserMessage(t.Context(), other, id, "must not append", nil, false, rt.now()); err == nil {
		t.Error("allowed cross-site append")
	}
	tools := siteKnowledgeToolNames([]string{"save_memory", "forget_memory", "recall_memory"}, false)
	if len(tools) != 3 {
		t.Error(tools)
	}
}

func TestG22StreamStall(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(done)
		case <-time.After(time.Second):
		}
	}))
	defer srv.Close()
	rt := &daemonRuntime{streamStallTimeout: 30 * time.Millisecond}
	_, err := rt.streamLocalAITextWithTemp(t.Context(), localAIBackend{Origin: srv.URL, Provider: "llamacpp", Protocol: "openai"}, "local", "system", "hello", 32, 0, func(string) {})
	select {
	case <-done:
		if err == nil {
			t.Error("silent upstream should fail")
		}
	case <-time.After(time.Second):
		t.Error("upstream not cancelled")
	}
	if inferenceTransport.ResponseHeaderTimeout <= 0 {
		t.Error("missing header timeout")
	}
}

func TestG22LineAbsent(t *testing.T) {
	_, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginFixtureDaemon(t, ts, ts.Client())
	accountCaller(t, ts)(owner, "GET", "/api/v2/commercial/inbox/line/config", nil, 200)
}

func TestG22AttachmentDocumentName(t *testing.T) {
	for mime, want := range map[string]string{"image/png": "document.png", "image/jpeg": "document.jpg", "image/webp": "document.webp", "application/pdf": "document.pdf"} {
		if got := attachmentDocumentName(erpwire.Row{"mime_type": mime, "filename": "input.pdf"}); got != want {
			t.Errorf("%s got %s", mime, got)
		}
	}
}
