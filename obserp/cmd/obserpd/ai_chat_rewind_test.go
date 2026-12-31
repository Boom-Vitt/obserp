package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// rewindTestUser signs in a fresh fixture user, in the fixture org or (org == "") a new one.
func rewindTestUser(t *testing.T, rt *daemonRuntime, ts *httptest.Server, client *http.Client, org string) *http.Cookie {
	t.Helper()
	pw := "Rewind-Test-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(pw)
	if err != nil {
		t.Fatal(err)
	}
	id, role, name := uuid.NewString(), erpwire.Member, fixtureOrgName
	if org == "" {
		org, role, name = uuid.NewString(), erpwire.Owner, "Other"
	}
	email := "rewind-" + id[:8] + "@example.invalid"
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: id, Email: email, EncryptedPass: hash},
		fixtureMembership{UserID: id, OrgID: org, OrgName: name, Role: role, Permissions: []string{"assistant:access", "dashboard:access"}}, nil, nil)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": email, "password": pw}, nil)
	readAllClose(t, res)
	cookie := findSessionCookie(res, rt.vault.Name())
	if cookie == nil {
		t.Fatalf("login %s: %d", email, res.StatusCode)
	}
	return cookie
}

// The ERP chat: a rewind marks the dropped messages superseded inside the stored thread; reads skip them.
func TestAIConversationRewindSurvivesReloadOwnerOnly(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var answers atomic.Int64
	mockAI := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3.5:9b-q4_K_M"}]}`)
		case "/v1/chat/completions":
			readOpenAIChat(r)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"คำตอบที่ %d\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", answers.Add(1))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	colleague, outsider := rewindTestUser(t, rt, ts, client, fixtureOrgID), rewindTestUser(t, rt, ts, client, "")

	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations", map[string]string{"title": "rewind"}, owner)
	var created struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	if body := readAllClose(t, res); res.StatusCode != http.StatusCreated || json.Unmarshal(body, &created) != nil {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	convID := created.Item.ID
	chat := func(msg string) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"conversation_id": convID, "model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": msg,
		}, owner)
		defer res.Body.Close()
		saved := false
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "done" {
				saved = ev["saved"] == true
			}
		}
		if res.StatusCode != http.StatusOK || !saved {
			t.Fatalf("chat %q: status %d, saved %v", msg, res.StatusCode, saved)
		}
	}
	// thread is what a fresh load shows: the contents of the conversation's live messages.
	thread := func() []string {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/conversations", nil, owner)
		var list struct {
			Items []struct {
				ID       string           `json:"id"`
				Messages []map[string]any `json:"messages"`
			} `json:"items"`
		}
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK || json.Unmarshal(body, &list) != nil {
			t.Fatalf("list: %d %s", res.StatusCode, body)
		}
		for _, it := range list.Items {
			if it.ID == convID {
				out := []string{}
				for _, m := range it.Messages {
					out = append(out, fmt.Sprint(m["content"]))
				}
				return out
			}
		}
		t.Fatalf("conversation %s missing from the list", convID)
		return nil
	}
	rewind := func(cookie *http.Cookie, drop int) int {
		res := doSameOriginReq(t, client, http.MethodPatch, ts.URL, "/api/v2/ai/conversations?id="+convID, map[string]any{"drop": drop}, cookie)
		readAllClose(t, res)
		return res.StatusCode
	}
	stored := func() (all, superseded int) {
		rt.memERP.mu.RLock()
		defer rt.memERP.mu.RUnlock()
		for _, row := range rt.memERP.tables["agent_conversations"] {
			if stringValue(row["id"]) != convID {
				continue
			}
			for _, m := range conversationMessages(row["messages"]) {
				all++
				if m.(map[string]any)["superseded_at"] != nil {
					superseded++
				}
			}
		}
		return
	}

	chat("คำถาม 1")
	chat("คำถาม 2")
	chat("คำถาม 3")
	full := strings.Join(thread(), "|")
	if full != "คำถาม 1|คำตอบที่ 1|คำถาม 2|คำตอบที่ 2|คำถาม 3|คำตอบที่ 3" {
		t.Fatalf("thread before rewind: %s", full)
	}

	for _, c := range []struct {
		name   string
		cookie *http.Cookie
		drop   int
		want   int
	}{
		{"a colleague in the same org", colleague, 4, http.StatusNotFound},
		{"a member of another org", outsider, 4, http.StatusNotFound},
		{"signed out", nil, 4, http.StatusUnauthorized},
		{"nothing to drop", owner, 0, http.StatusBadRequest},
		{"more than the cap", owner, 101, http.StatusBadRequest},
	} {
		if got := rewind(c.cookie, c.drop); got != c.want {
			t.Fatalf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if got := strings.Join(thread(), "|"); got != full {
		t.Fatalf("a refused rewind changed the thread: %s", got)
	}
	if all, gone := stored(); all != 6 || gone != 0 {
		t.Fatalf("after refused rewinds: %d stored, %d superseded", all, gone)
	}

	// The owner rewinds to the first turn: a fresh load shows only it, and every row is kept.
	if got := rewind(owner, 4); got != http.StatusOK {
		t.Fatalf("owner rewind: %d", got)
	}
	if got := strings.Join(thread(), "|"); got != "คำถาม 1|คำตอบที่ 1" {
		t.Fatalf("thread after rewind: %s", got)
	}
	if all, gone := stored(); all != 6 || gone != 4 {
		t.Fatalf("after rewind: %d stored, %d superseded; want 6 and 4", all, gone)
	}

	// Regenerate after the rewind appends to the live thread as usual.
	chat("คำถาม 2 แก้แล้ว")
	if got := strings.Join(thread(), "|"); got != "คำถาม 1|คำตอบที่ 1|คำถาม 2 แก้แล้ว|คำตอบที่ 4" {
		t.Fatalf("thread after the new turn: %s", got)
	}
	if all, gone := stored(); all != 8 || gone != 4 {
		t.Fatalf("after the new turn: %d stored, %d superseded; want 8 and 4", all, gone)
	}
	// A second rewind counts only live messages: dropping the last turn leaves the first.
	if got := rewind(owner, 2); got != http.StatusOK {
		t.Fatalf("second rewind: %d", got)
	}
	if got := strings.Join(thread(), "|"); got != "คำถาม 1|คำตอบที่ 1" {
		t.Fatalf("thread after the second rewind: %s", got)
	}
}

// The knowledge-base chat: a rewind stamps superseded_at on the messages after the kept one.
func TestKBConversationRewindSurvivesReloadOwnerOnly(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee, hr := kbLogin(t, ts, client, fixtureKBEmployeeEmail), kbLogin(t, ts, client, fixtureKBHREmail)
	outsider := rewindTestUser(t, rt, ts, client, "")

	first := kbAsk(t, ts, client, employee, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	convID := first.ConversationID
	kbAsk(t, ts, client, employee, "ลืมรหัสผ่านเข้าระบบ ต้องรีเซ็ตรหัสผ่านอย่างไร", convID)
	kbAsk(t, ts, client, employee, "ลาพักร้อนได้กี่วัน", convID)

	path := "/api/v2/ai/kb/conversations/" + convID
	thread := func() []kbMessage {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, employee)
		var out struct {
			Messages []kbMessage `json:"messages"`
		}
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
			t.Fatalf("read thread: %d %s", res.StatusCode, body)
		}
		return out.Messages
	}
	rewind := func(cookie *http.Cookie, after string) int {
		res := doSameOriginReq(t, client, http.MethodPatch, ts.URL, path, map[string]any{"after": after}, cookie)
		readAllClose(t, res)
		return res.StatusCode
	}
	stored := func() (all, superseded int) {
		rt.memERP.mu.RLock()
		defer rt.memERP.mu.RUnlock()
		for _, row := range rt.memERP.tables["kb_messages"] {
			if stringValue(row["conversation_id"]) == convID {
				all++
				if stringValue(row["superseded_at"]) != "" {
					superseded++
				}
			}
		}
		return
	}
	if n := len(thread()); n != 6 {
		t.Fatalf("thread before rewind has %d messages", n)
	}

	for _, c := range []struct {
		name, after string
		cookie      *http.Cookie
		want        int
	}{
		{"another member of the same org", first.MessageID, hr, http.StatusNotFound},
		{"a member of another org", first.MessageID, outsider, http.StatusNotFound},
		{"signed out", first.MessageID, nil, http.StatusUnauthorized},
		{"malformed anchor", "not-a-uuid", employee, http.StatusBadRequest},
		{"anchor from no message of the thread", uuid.NewString(), employee, http.StatusNotFound},
	} {
		if got := rewind(c.cookie, c.after); got != c.want {
			t.Fatalf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if all, gone := stored(); all != 6 || gone != 0 || len(thread()) != 6 {
		t.Fatalf("after refused rewinds: %d stored, %d superseded", all, gone)
	}

	// The owner keeps the first turn: a fresh load shows two messages, all six rows remain.
	if got := rewind(employee, first.MessageID); got != http.StatusNoContent {
		t.Fatalf("owner rewind: %d", got)
	}
	if got := thread(); len(got) != 2 || got[0].Role != "user" || got[1].ID != first.MessageID {
		t.Fatalf("thread after rewind: %+v", got)
	}
	if all, gone := stored(); all != 6 || gone != 4 {
		t.Fatalf("after rewind: %d stored, %d superseded; want 6 and 4", all, gone)
	}
	// A superseded message is no anchor.
	if got := rewind(employee, thread()[0].ID); got != http.StatusNoContent {
		t.Fatalf("rewind to the first question: %d", got)
	}
	if got := thread(); len(got) != 1 || got[0].Role != "user" {
		t.Fatalf("thread after rewinding to the question: %+v", got)
	}

	// Asking again after the rewind appends as usual.
	again := kbAsk(t, ts, client, employee, "ลาพักร้อนได้กี่วัน", convID)
	if got := thread(); len(got) != 3 || got[2].ID != again.MessageID {
		t.Fatalf("thread after asking again: %+v", got)
	}
	// An empty anchor supersedes the whole thread; it stays listed and its rows stay stored.
	if got := rewind(employee, ""); got != http.StatusNoContent || len(thread()) != 0 {
		t.Fatalf("rewind all: %d, %d left", got, len(thread()))
	}
	if all, gone := stored(); all != 8 || gone != 8 {
		t.Fatalf("after rewinding everything: %d stored, %d superseded", all, gone)
	}
}

// rewindConversation creates an owner conversation and resolves the owner's actor for direct store calls.
func rewindConversation(t *testing.T, rt *daemonRuntime, ts *httptest.Server, client *http.Client, owner *http.Cookie) (string, context.Context, erpwire.Actor) {
	t.Helper()
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations", map[string]string{"title": "rewind"}, owner)
	var created struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	if body := readAllClose(t, res); res.StatusCode != http.StatusCreated || json.Unmarshal(body, &created) != nil {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	// Capture the actor the daemon resolves for the owner's next request.
	resolve, actor := rt.actorResolver, erpwire.Actor{}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		ctx, a, err := resolve(r)
		if err == nil {
			actor = a
		}
		return ctx, a, err
	}
	readAllClose(t, doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/conversations", nil, owner))
	rt.actorResolver = resolve
	if actor.OrgID() == "" {
		t.Fatal("no actor resolved for the owner")
	}
	return created.Item.ID, context.Background(), actor
}

// storedConversation reads the stored messages (superseded included), the live contents and the revision.
func storedConversation(rt *daemonRuntime, convID string) (msgs []map[string]any, live []string, rev int64) {
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	for _, row := range rt.memERP.tables["agent_conversations"] {
		if stringValue(row["id"]) != convID {
			continue
		}
		for _, m := range conversationMessages(row["messages"]) {
			obj := m.(map[string]any)
			msgs = append(msgs, obj)
			if obj["superseded_at"] == nil {
				live = append(live, stringValue(obj["content"]))
			}
		}
		return msgs, live, int64Value(row["revision"])
	}
	return nil, nil, -1
}

// A rewind drops the rolling summary that covers the rewound turns: the next request carries none of them,
// and the next roll summarises live turns only.
func TestAIRewindDropsRollingSummary(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var mu sync.Mutex
	var prompts []string // the streamed chat requests, as the model received them
	mockAI := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3.5:9b-q4_K_M"}]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			var c openAIChat
			_ = json.Unmarshal(body, &c)
			if strings.Contains(string(body), "working-memory summaries") { // failing the summary call stores the extractive summary, which quotes turns verbatim
				http.Error(w, "unavailable", http.StatusInternalServerError)
				return
			}
			mu.Lock()
			prompts = append(prompts, string(body))
			n := len(prompts)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"turn%02d-reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", n)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	convID, ctx, actor := rewindConversation(t, rt, ts, client, owner)

	turn := 0
	chat := func() string {
		t.Helper()
		turn++
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"conversation_id": convID, "model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": fmt.Sprintf("turn%02d-ask", turn),
		}, owner)
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"saved":true`) {
			t.Fatalf("turn %d: %d %s", turn, res.StatusCode, body)
		}
		rt.summaryRolls.Wait() // the roll runs after the reply
		mu.Lock()
		defer mu.Unlock()
		return prompts[len(prompts)-1]
	}
	summary := func() (through int64, text string, rows int) {
		rt.memERP.mu.RLock()
		defer rt.memERP.mu.RUnlock()
		for _, row := range rt.memERP.tables["agent_conversation_summaries"] {
			if stringValue(row["conversation_id"]) == convID {
				through, text, rows = int64Value(row["through"]), stringValue(row["summary"]), rows+1
			}
		}
		return
	}
	rewound := func(prompt string) string {
		for n := 4; n <= 15; n++ {
			if marker := fmt.Sprintf("turn%02d", n); strings.Contains(prompt, marker) {
				return marker
			}
		}
		return ""
	}

	var last string
	for turn < 15 {
		last = chat()
	}
	if through, text, _ := summary(); through != 20 || !strings.Contains(text, "turn04-ask") {
		t.Fatalf("summary before the rewind: through %d, %q", through, text)
	}
	if !strings.Contains(last, "turn04-ask") {
		t.Fatal("turn 15's request does not carry the summary, so this test would prove nothing")
	}

	// Rewind to turn 3: the summary covered turns 4 to 10 and goes with them.
	res := doSameOriginReq(t, client, http.MethodPatch, ts.URL, "/api/v2/ai/conversations?id="+convID, map[string]any{"drop": 24}, owner)
	if body := readAllClose(t, res); res.StatusCode != http.StatusOK {
		t.Fatalf("rewind: %d %s", res.StatusCode, body)
	}
	if _, _, rows := summary(); rows != 0 {
		t.Fatalf("%d summaries survived the rewind", rows)
	}
	if m := rewound(chat()); m != "" {
		t.Fatalf("the request after the rewind carries %s", m)
	}
	// Turns 17 to 20 bring the live thread past the trigger again; the roll covers turns 1 to 3 only.
	for turn < 20 {
		chat()
	}
	through, text, _ := summary()
	if through != 30 || !strings.Contains(text, "turn03-ask") || rewound(text) != "" {
		t.Fatalf("summary after the rewind: through %d, %q", through, text)
	}
	if last = chat(); !strings.Contains(last, "turn03-ask") || rewound(last) != "" {
		t.Fatalf("turn 21's request: %s", last)
	}

	// The client sends the live thread as history: the summary's stored index (30) counts the superseded
	// turns, so the request must skip only the 6 live messages it covers and keep turns 16 to 21.
	_, live, _ := storedConversation(rt, convID)
	history := make([]map[string]any, len(live))
	for i, content := range live {
		history[i] = map[string]any{"role": []string{"user", "assistant"}[i%2], "content": content}
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"conversation_id": convID, "model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": "turn22-ask", "history": history,
	}, owner)
	if body := readAllClose(t, res); res.StatusCode != http.StatusOK {
		t.Fatalf("turn 22: %d %s", res.StatusCode, body)
	}
	mu.Lock()
	last = prompts[len(prompts)-1]
	mu.Unlock()
	if !strings.Contains(last, "turn16-ask") || !strings.Contains(last, "turn21-ask") || rewound(last) != "" {
		t.Fatalf("turn 22's request dropped live history: %s", last)
	}

	// A stale client history (its first turn missing) must not shift the skip: the stored thread replaces
	// it, and every live message the summary does not cover still reaches the model.
	rt.summaryRolls.Wait()
	state, _ := rt.loadConversationSummary(ctx, actor, convID)
	_, live, _ = storedConversation(rt, convID)
	history = make([]map[string]any, len(live))
	for i, content := range live {
		history[i] = map[string]any{"role": []string{"user", "assistant"}[i%2], "content": content}
	}
	res = doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"conversation_id": convID, "model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": "turn23-ask", "history": history[2:],
	}, owner)
	if body := readAllClose(t, res); res.StatusCode != http.StatusOK {
		t.Fatalf("turn 23: %d %s", res.StatusCode, body)
	}
	mu.Lock()
	last = prompts[len(prompts)-1]
	mu.Unlock()
	if state.Live < 2 || state.Live >= len(live) {
		t.Fatalf("summary covers %d of %d live messages, so the stale history would prove nothing", state.Live, len(live))
	}
	for _, content := range live[state.Live:] {
		if !strings.Contains(last, content) {
			t.Fatalf("turn 23's request lost uncovered %q: %s", content, last)
		}
	}
}

// A rewind and a save racing on one conversation both land: no stamp and no turn is lost.
func TestAIConversationRewindAndSaveBothLand(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 20 * time.Second}
	convID, ctx, actor := rewindConversation(t, rt, ts, client, loginFixtureDaemon(t, ts, client))
	never := time.Now().Add(time.Hour) // no rewind counts as late here; TestAIConversationLateSaveStaysSuperseded covers that
	for i := 0; i < 4; i++ {
		if _, _, err := rt.appendAIConversationTurn(ctx, actor, convID, "seed", "seed reply", "model", never); err != nil {
			t.Fatal(err)
		}
	}
	for round := 1; round <= 30; round++ {
		_, _, rev0 := storedConversation(rt, convID)
		var appendErr, rewindErr error
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _, appendErr = rt.appendAIConversationTurn(ctx, actor, convID, fmt.Sprint("q", round), "a", "model", never)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, rewindErr = rt.supersedeAIConversationTail(ctx, actor, convID, 1, time.Now())
		}()
		close(start)
		wg.Wait()
		if appendErr != nil || rewindErr != nil {
			t.Fatalf("round %d: append %v, rewind %v", round, appendErr, rewindErr)
		}
		msgs, live, rev := storedConversation(rt, convID)
		if len(msgs) != 8+2*round || len(msgs)-len(live) != round || rev != rev0+2 {
			t.Fatalf("round %d: %d stored, %d superseded, revision %d after %d", round, len(msgs), len(msgs)-len(live), rev, rev0)
		}
	}
}

// A save from a stream that began before a rewind is kept for the audit but stored superseded.
func TestAIConversationLateSaveStaysSuperseded(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 20 * time.Second}
	convID, ctx, actor := rewindConversation(t, rt, ts, client, loginFixtureDaemon(t, ts, client))
	started := time.Now()
	for _, q := range []string{"q1", "q2"} {
		if _, _, err := rt.appendAIConversationTurn(ctx, actor, convID, q, q+" reply", "model", started); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rt.supersedeAIConversationTail(ctx, actor, convID, 2, started.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rt.appendAIConversationTurn(ctx, actor, convID, "late", "late reply", "model", started); !errors.Is(err, errAITurnSuperseded) {
		t.Fatalf("late save: %v", err)
	}
	msgs, live, _ := storedConversation(rt, convID)
	if len(msgs) != 6 || strings.Join(live, "|") != "q1|q1 reply" || msgs[5]["superseded_at"] != msgs[3]["superseded_at"] {
		t.Fatalf("after the late save: %d stored, live %q, stamps %v %v", len(msgs), live, msgs[3]["superseded_at"], msgs[5]["superseded_at"])
	}
	// A turn that starts after the rewind is live.
	if _, _, err := rt.appendAIConversationTurn(ctx, actor, convID, "next", "next reply", "model", started.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, live, _ := storedConversation(rt, convID); strings.Join(live, "|") != "q1|q1 reply|next|next reply" {
		t.Fatalf("live after the next turn: %q", live)
	}
}

// The 100-entry cap evicts superseded entries first, so repeated rewinds never push live turns out.
func TestAIConversationCapKeepsLiveTurns(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 20 * time.Second}
	convID, ctx, actor := rewindConversation(t, rt, ts, client, loginFixtureDaemon(t, ts, client))
	never := time.Now().Add(time.Hour)
	want := []string{}
	for _, q := range []string{"keep 1", "keep 2", "keep 3"} {
		if _, _, err := rt.appendAIConversationTurn(ctx, actor, convID, q, q+" reply", "model", never); err != nil {
			t.Fatal(err)
		}
		want = append(want, q, q+" reply")
	}
	for i := 0; i < 60; i++ {
		if _, _, err := rt.appendAIConversationTurn(ctx, actor, convID, "regenerated", "dropped", "model", never); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.supersedeAIConversationTail(ctx, actor, convID, 2, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if msgs, live, _ := storedConversation(rt, convID); len(msgs) != 100 || strings.Join(live, "|") != strings.Join(want, "|") {
		t.Fatalf("after 60 rewinds: %d stored, live %q", len(msgs), live)
	}
	// Live entries alone past the cap still keep the newest 100.
	all := make([]any, 101)
	for i := range all {
		all[i] = map[string]any{"role": "user", "content": fmt.Sprint(i)}
	}
	if kept := capConversation(all, 100); len(kept) != 100 || kept[0].(map[string]any)["content"] != "1" {
		t.Fatalf("live-only cap kept %d, first %v", len(kept), kept[0])
	}
}

// Two quick turns roll in the background at once: an older roll that finishes after a newer one must not
// overwrite the newer summary, because its write locks the conversation at the revision it read.
func TestAIOlderSummaryRollCannotOverwriteNewer(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	arrived, release := make(chan struct{}), make(chan struct{})
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := "newer-roll summary"
		if calls.Add(1) == 1 { // the older roll's summary call: hold it until the newer roll has written
			close(arrived)
			<-release
			text = "older-roll summary"
		}
		writeOpenAIReply(w, true, text)
	}))
	defer mockAI.Close()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 20 * time.Second}
	convID, ctx, actor := rewindConversation(t, rt, ts, client, loginFixtureDaemon(t, ts, client))
	never := time.Now().Add(time.Hour)
	var older []any
	var olderRev int
	for i := 1; i <= 8; i++ {
		stored, rev, err := rt.appendAIConversationTurn(ctx, actor, convID, fmt.Sprint("q", i), "a", "model", never)
		if err != nil {
			t.Fatal(err)
		}
		older, olderRev = stored, rev
	}
	backend := localAIBackend{Provider: "llamacpp", Protocol: "openai", Origin: mockAI.URL}
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.maybeRollConversationSummary(ctx, actor, convID, backend, "m", older, olderRev, 0)
	}()
	<-arrived
	newer, newerRev, err := rt.appendAIConversationTurn(ctx, actor, convID, "q9", "a", "model", never)
	if err != nil {
		t.Fatal(err)
	}
	rt.maybeRollConversationSummary(ctx, actor, convID, backend, "m", newer, newerRev, 0)
	close(release)
	<-done
	state, found := rt.loadConversationSummary(ctx, actor, convID)
	if !found || state.Through != 8 || state.Summary != "newer-roll summary" {
		t.Fatalf("summary after both rolls: found %v, through %d, %q", found, state.Through, state.Summary)
	}
}

// A roll waits for every chat in flight, a chat cancels the running roll, and per conversation only the
// latest queued roll runs.
func TestSummaryGateYieldsToChats(t *testing.T) {
	t.Parallel()
	rt := &daemonRuntime{}
	ran := make(chan string, 4)
	roll := func(name string) func(context.Context) { return func(context.Context) { ran <- name } }
	next := func() string {
		t.Helper()
		select {
		case name := <-ran:
			return name
		case <-time.After(5 * time.Second):
			t.Fatal("no queued roll ran")
			return ""
		}
	}
	idle := func(during string) {
		t.Helper()
		select {
		case name := <-ran:
			t.Fatalf("roll %s ran %s", name, during)
		case <-time.After(50 * time.Millisecond):
		}
	}

	release := rt.chatStarted()
	rt.queueSummaryRoll(context.Background(), "a", roll("a1"))
	rt.queueSummaryRoll(context.Background(), "a", roll("a2"))
	idle("during a chat")
	release()
	release() // a second release must not let rolls run during the next chat
	if name := next(); name != "a2" {
		t.Fatalf("ran %s, want only the latest roll a2", name)
	}
	rt.summaryRolls.Wait()

	started, stopped := make(chan struct{}), make(chan struct{})
	rt.queueSummaryRoll(context.Background(), "b", func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		close(stopped)
	})
	<-started
	release = rt.chatStarted()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("a chat did not cancel the running roll")
	}
	rt.queueSummaryRoll(context.Background(), "b", roll("b2"))
	idle("during a chat that cancelled a roll")
	release()
	if name := next(); name != "b2" {
		t.Fatalf("ran %s, want the retry b2", name)
	}
	rt.summaryRolls.Wait()
}

// A chat that arrives while a summary roll is calling the model cancels that call; the roll still stores
// the extractive summary, and the roll queued at the chat's end runs the model again on top of it.
func TestAIChatCancelsRunningSummaryRoll(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var rt *daemonRuntime
	var holdReply atomic.Bool
	var mu sync.Mutex
	var summaries []string // the summary requests, in order
	started, cancelled := make(chan struct{}), make(chan struct{})
	var convID string
	summaryRow := func() (through int64, text string) {
		rt.memERP.mu.RLock()
		defer rt.memERP.mu.RUnlock()
		for _, row := range rt.memERP.tables["agent_conversation_summaries"] {
			if stringValue(row["conversation_id"]) == convID {
				through, text = int64Value(row["through"]), stringValue(row["summary"])
			}
		}
		return
	}
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "working-memory summaries") {
				// Turn 9 saves only after the cancelled roll's write, which is locked to turn 8's revision.
				for deadline := time.Now().Add(10 * time.Second); holdReply.Load() && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					if through, _ := summaryRow(); through > 0 {
						break
					}
				}
				writeOpenAIReply(w, true, "reply")
				return
			}
			mu.Lock()
			summaries = append(summaries, string(body))
			first := len(summaries) == 1
			mu.Unlock()
			if !first {
				writeOpenAIReply(w, true, "ai-summary")
				return
			}
			close(started)
			select { // hold the first roll's model call until a chat cancels it
			case <-r.Context().Done():
				close(cancelled)
			case <-time.After(10 * time.Second):
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	convID, _, _ = rewindConversation(t, rt, ts, client, owner)
	chat := func(n int) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"conversation_id": convID, "model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": fmt.Sprintf("turn%02d-ask", n),
		}, owner)
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"saved":true`) {
			t.Fatalf("turn %d: %d %s", n, res.StatusCode, body)
		}
	}

	for n := 1; n <= 8; n++ { // turn 8 takes the live thread past the trigger, and its roll calls the model
		chat(n)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("no summary roll reached the model after turn 8")
	}
	holdReply.Store(true)
	chat(9)
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("turn 9 did not cancel the running roll's model call")
	}
	rt.summaryRolls.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(summaries) != 2 {
		t.Fatalf("%d summary calls, want the cancelled one and its retry", len(summaries))
	}
	if prior, turns, _ := strings.Cut(summaries[1], "New turns:"); !strings.Contains(prior, "turn01-ask") || strings.Contains(turns, "turn01-ask") {
		t.Fatalf("the retry does not build on the cancelled roll's extractive summary: %s", summaries[1])
	}
	if through, text := summaryRow(); through != 8 || text != "ai-summary" {
		t.Fatalf("summary after the retry: through %d, %q", through, text)
	}
}

// A summary roll must not change the cached prefix: mlx_lm reuses its prompt cache only for an exact
// token prefix, so a summary in the system message makes every roll turn re-read the whole prompt.
func TestAICacheLayoutKeepsSystemAcrossSummaryRolls(t *testing.T) {
	var mu sync.Mutex
	var systems, newest []string
	mockAI := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3.5:9b-q4_K_M"}]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "working-memory summaries") { // the extractive summary quotes turns verbatim
				http.Error(w, "unavailable", http.StatusInternalServerError)
				return
			}
			var c openAIChat
			_ = json.Unmarshal(body, &c)
			mu.Lock()
			systems = append(systems, fmt.Sprint(c.Messages[0]["content"]))
			newest = append(newest, fmt.Sprint(c.Messages[len(c.Messages)-1]["content"]))
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env := testEnv()
	env.AIProvider, env.AIBaseURL, env.PromptLayout = "llamacpp", mockAI.URL, "cache"
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	convID, _, _ := rewindConversation(t, rt, ts, client, owner)
	for turn := 1; turn <= 12; turn++ {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"conversation_id": convID, "model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": fmt.Sprintf("turn%02d-ask", turn),
		}, owner)
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK {
			t.Fatalf("turn %d: %d %s", turn, res.StatusCode, body)
		}
		rt.summaryRolls.Wait()
	}
	mu.Lock()
	defer mu.Unlock()
	if last := systems[len(systems)-1] + newest[len(newest)-1]; !strings.Contains(last, "<rolling_conversation_summary") || !strings.Contains(last, "turn01-ask") {
		t.Fatalf("the last turn does not carry the summary, so this test would prove nothing: %s", last)
	}
	for i, s := range systems {
		if s != systems[0] {
			t.Fatalf("turn %d changed the system message:\n%s\n---\n%s", i+1, systems[0], s)
		}
	}
}

// OBSERP_AI_PREFIX_REUSE rolls the summary in chunks, so the thread the model sees after the system
// message starts at the same turn for several asks and the server's cached history stays usable.
// Without it, every ask past the trigger rolls one more turn away and the thread start moves each time.
func TestAIPrefixReuseHoldsThreadStartBetweenRolls(t *testing.T) {
	for _, tc := range []struct {
		reuse    string
		minMoves int
		maxMoves int
	}{{"", 7, 15}, {"1", 1, 3}} {
		t.Run("reuse="+tc.reuse, func(t *testing.T) {
			var mu sync.Mutex
			var starts []string
			mockAI := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/models":
					_, _ = io.WriteString(w, `{"data":[{"id":"qwen3.5:9b-q4_K_M"}]}`)
				case "/v1/chat/completions":
					body, _ := io.ReadAll(r.Body)
					if strings.Contains(string(body), "working-memory summaries") {
						http.Error(w, "unavailable", http.StatusInternalServerError)
						return
					}
					var c openAIChat
					_ = json.Unmarshal(body, &c)
					mu.Lock()
					starts = append(starts, fmt.Sprint(c.Messages[1]["content"]))
					mu.Unlock()
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				default:
					http.NotFound(w, r)
				}
			}))
			defer mockAI.Close()
			env := testEnv()
			env.AIProvider, env.AIBaseURL, env.PromptLayout, env.PrefixReuse = "llamacpp", mockAI.URL, "cache", tc.reuse
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
			client := &http.Client{Timeout: 20 * time.Second}
			owner := loginFixtureDaemon(t, ts, client)
			convID, _, _ := rewindConversation(t, rt, ts, client, owner)
			var history []map[string]any // what the UI sends: the live thread before this ask
			for turn := 1; turn <= 16; turn++ {
				ask := fmt.Sprintf("turn%02d-ask", turn)
				res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
					"conversation_id": convID, "model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": ask, "history": history,
				}, owner)
				if body := readAllClose(t, res); res.StatusCode != http.StatusOK {
					t.Fatalf("turn %d: %d %s", turn, res.StatusCode, body)
				}
				rt.summaryRolls.Wait()
				history = append(history, map[string]any{"role": "user", "content": ask}, map[string]any{"role": "assistant", "content": "reply"})
			}
			mu.Lock()
			defer mu.Unlock()
			moves := 0
			for i := 2; i < len(starts); i++ { // the first ask has no thread yet
				if starts[i] != starts[i-1] {
					moves++
				}
			}
			if moves < tc.minMoves || moves > tc.maxMoves {
				t.Fatalf("thread start moved %d times over %d asks, want %d..%d: %q", moves, len(starts), tc.minMoves, tc.maxMoves, starts)
			}
		})
	}
}
