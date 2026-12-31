package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type inboxCall func(user, method, path string, body any, headers map[string]string) (int, map[string]any)

// newInboxTestRuntime is an in-memory inbox with header-selected crmTestUsers and a movable clock.
func newInboxTestRuntime(t *testing.T) (*daemonRuntime, inboxCall, *time.Time) {
	t.Helper()
	clock := crmOwnershipNow
	rt := &daemonRuntime{now: func() time.Time { return clock }, memInbox: newMemoryInboxStore(), inboxKey: testDaemonKey(41)}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		if r.Header.Get("X-Test-Actor") == "" {
			return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
		}
		return r.Context(), crmTestActor(t, r.Header.Get("X-Test-Actor")), nil
	}
	routes := map[string]http.Handler{
		"/api/v2/commercial/inbox/overview": http.HandlerFunc(rt.handleInboxOverview),
		"/api/v2/commercial/inbox/thread":   http.HandlerFunc(rt.handleInboxThread),
		"/api/v2/commercial/inbox/send":     http.HandlerFunc(rt.handleInboxSend),
		"/api/v2/commercial/inbox/command":  http.HandlerFunc(rt.handleInboxCommand),
		"/api/v2/commercial/inbox/sync":     http.HandlerFunc(rt.handleInboxSync),
	}
	registerLineOARoutes(routes, rt)
	call := func(user, method, path string, body any, headers map[string]string) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		switch b := body.(type) {
		case nil:
		case []byte:
			rdr = bytes.NewReader(b)
		default:
			raw, _ := json.Marshal(b)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("X-Test-Actor", user)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		u, _ := url.Parse(path)
		routes[u.Path].ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	return rt, call, &clock
}

type fakeLine struct {
	mu     sync.Mutex
	pushes []map[string]any
	keys   []string
}

func newFakeLineServer(t *testing.T, token string) *fakeLine {
	t.Helper()
	f := &fakeLine{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"message":"Authentication failed"}`, http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/bot/info":
			_, _ = io.WriteString(w, `{"userId":"Ubot","basicId":"@obserp"}`)
		case "/v2/bot/message/push":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.pushes = append(f.pushes, body)
			f.keys = append(f.keys, r.Header.Get("X-Line-Retry-Key"))
			n := len(f.pushes)
			f.mu.Unlock()
			fmt.Fprintf(w, `{"sentMessages":[{"id":"L-%d","quoteToken":"q"}]}`, n)
		default:
			http.NotFound(w, r)
		}
	}))
	prev := lineAPIBaseURL
	lineAPIBaseURL = srv.URL
	t.Cleanup(func() { lineAPIBaseURL = prev; srv.Close() })
	return f
}

// lineTestCredentials makes a channel secret, an access token and a second, wrong secret at run time,
// so no secret-shaped literal enters the repository.
func lineTestCredentials(t *testing.T) (secret, token, wrong string) {
	t.Helper()
	b := make([]byte, 16+24+16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:16]), "test-" + hex.EncodeToString(b[16:40]), hex.EncodeToString(b[40:])
}

func lineEvents(ms int64, events ...string) []byte {
	return []byte(`{"destination":"Ubot","events":[` + strings.Join(events, ",") + `]}`)
}

func lineMessage(ms int64, user, message string) string {
	return fmt.Sprintf(`{"type":"message","mode":"active","timestamp":%d,"webhookEventId":"01H","replyToken":"r","source":{"type":"user","userId":%q},"message":%s}`, ms, user, message)
}

func TestLineOAWebhookSignatureThreadsSLAAndReply(t *testing.T) {
	secret, token, wrongSecret := lineTestCredentials(t)
	rt, call, clock := newInboxTestRuntime(t)
	fake := newFakeLineServer(t, token)

	if code, _ := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/line/config", map[string]string{"channel_secret": secret, "access_token": token}, nil); code != http.StatusForbidden {
		t.Fatalf("sales configured LINE: %d", code)
	}
	if code, _ := call("owner", http.MethodPost, "/api/v2/commercial/inbox/line/config", map[string]string{"channel_secret": "short", "access_token": token}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad channel secret accepted: %d", code)
	}
	if code, _ := call("owner", http.MethodPost, "/api/v2/commercial/inbox/line/config", map[string]string{"channel_secret": secret, "access_token": token + "x"}, nil); code != http.StatusBadRequest {
		t.Fatalf("token LINE rejects was stored: %d", code)
	}
	code, cfg := call("owner", http.MethodPost, "/api/v2/commercial/inbox/line/config", map[string]string{"channel_secret": secret, "access_token": token}, nil)
	webhook, _ := cfg["webhook_path"].(string)
	if code != http.StatusOK || cfg["enabled"] != true || !strings.HasPrefix(webhook, "/api/v2/commercial/inbox/line/webhook?key=") {
		t.Fatalf("configure LINE: %d %v", code, cfg)
	}
	if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), secret) || strings.Contains(string(raw), token) {
		t.Fatalf("config response leaked credentials: %s", raw)
	}

	ms := clock.UnixMilli()
	body := lineEvents(ms, lineMessage(ms, "Ucustomer1", `{"id":"m-1","type":"text","text":"สวัสดีครับ"}`))
	stored := func() (threads, digests int) {
		rt.memInbox.mu.RLock()
		defer rt.memInbox.mu.RUnlock()
		return len(rt.memInbox.threads[fixtureOrgID]), len(rt.memInbox.rawDigests)
	}
	for _, sig := range []string{"", lineSignature(wrongSecret, body), lineSignature(secret, append([]byte(" "), body...))} {
		if code, _ := call("", http.MethodPost, webhook, body, map[string]string{"X-Line-Signature": sig}); code != http.StatusUnauthorized {
			t.Fatalf("signature %q accepted: %d", sig, code)
		}
	}
	if th, dg := stored(); th != 0 || dg != 0 {
		t.Fatalf("rejected webhook stored %d threads, %d raw events", th, dg)
	}
	for range 2 { // LINE redelivers; the second copy must not duplicate
		if code, out := call("", http.MethodPost, webhook, body, map[string]string{"X-Line-Signature": lineSignature(secret, body)}); code != http.StatusOK {
			t.Fatalf("signed webhook: %d %v", code, out)
		}
	}
	if th, _ := stored(); th != 1 {
		t.Fatalf("signed webhook made %d threads, want 1", th)
	}
	media := lineEvents(ms, lineMessage(ms+1, "Ucustomer1", `{"id":"m-2","type":"image","contentProvider":{"type":"line"}}`),
		lineMessage(ms+2, "Ucustomer1", `{"id":"m-3","type":"sticker","packageId":"446","stickerId":"1988"}`))
	if code, _ := call("", http.MethodPost, webhook, media, map[string]string{"X-Line-Signature": lineSignature(secret, media)}); code != http.StatusOK {
		t.Fatalf("media webhook: %d", code)
	}

	overview := func(user string) map[string]any {
		code, out := call(user, http.MethodGet, "/api/v2/commercial/inbox/overview", nil, nil)
		threads, _ := out["threads"].([]any)
		if code != http.StatusOK || len(threads) != 1 {
			t.Fatalf("%s overview: %d %v", user, code, out)
		}
		return threads[0].(map[string]any)
	}
	th := overview("sales_a") // unassigned LINE threads reach every seller's queue
	due := clock.Add(time.Duration(inboxDefaultFirstResponseMinutes) * time.Minute).UTC().Format(time.RFC3339)
	if th["platform"] != "line" || th["first_response_due_at"] != due || th["sla_breached"] != false || th["last_message"] != "[Sticker 446/1988]" {
		t.Fatalf("LINE thread summary = %v", th)
	}
	_, detail := call("sales_a", http.MethodGet, "/api/v2/commercial/inbox/thread?thread_id="+th["id"].(string), nil, nil)
	var kinds []string
	for _, m := range detail["messages"].([]any) {
		kinds = append(kinds, m.(map[string]any)["kind"].(string))
	}
	if strings.Join(kinds, ",") != "text,image,unsupported" {
		t.Fatalf("LINE message kinds = %v", kinds)
	}

	*clock = clock.Add(2 * time.Hour)
	if th := overview("sales_a"); th["sla_breached"] != true {
		t.Fatalf("unanswered thread past its first-response time is not breached: %v", th)
	}
	code, out := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/send", map[string]any{
		"thread_id": th["id"], "identity_id": th["identity_id"], "body": "ยินดีให้บริการครับ", "request_id": "6f1b6c1e-1c9e-4a52-9a7e-1d1e3f1c2b3a",
	}, nil)
	if code != http.StatusOK || out["platform_id"] != "L-1" {
		t.Fatalf("LINE reply: %d %v", code, out)
	}
	fake.mu.Lock()
	push, key := fake.pushes[0], fake.keys[0]
	fake.mu.Unlock()
	if push["to"] != "Ucustomer1" || !strings.Contains(fmt.Sprint(push["messages"]), "ยินดีให้บริการครับ") || key != "6f1b6c1e-1c9e-4a52-9a7e-1d1e3f1c2b3a" {
		t.Fatalf("push = %v key %q", push, key)
	}
	if th := overview("sales_a"); th["first_response_due_at"] != nil || th["sla_breached"] != false {
		t.Fatalf("answered thread still has a first-response timer: %v", th)
	}
}

// The inbox read permission (crm_inbox:access) opens threads but must not reply, note or change them.
// Telesale holds crm_inbox:R only; sales holds crm_inbox:RC. A refused write leaves no trace locally
// and sends nothing to LINE.
func TestCRMInboxWritesNeedCreatePermission(t *testing.T) {
	secret, token, _ := lineTestCredentials(t)
	rt, call, clock := newInboxTestRuntime(t)
	fake := newFakeLineServer(t, token)
	_, cfg := call("owner", http.MethodPost, "/api/v2/commercial/inbox/line/config", map[string]string{"channel_secret": secret, "access_token": token}, nil)
	webhook, _ := cfg["webhook_path"].(string)
	ms := clock.UnixMilli()
	body := lineEvents(ms, lineMessage(ms, "Ureadonly", `{"id":"ro-1","type":"text","text":"hello"}`))
	if code, _ := call("", http.MethodPost, webhook, body, map[string]string{"X-Line-Signature": lineSignature(secret, body)}); code != http.StatusOK {
		t.Fatalf("signed webhook: %d", code)
	}
	code, out := call("telesale_a", http.MethodGet, "/api/v2/commercial/inbox/overview", nil, nil)
	threads, _ := out["threads"].([]any)
	if code != http.StatusOK || len(threads) != 1 {
		t.Fatalf("read-only telesale cannot read the unassigned thread: %d %v", code, out)
	}
	th := threads[0].(map[string]any)
	threadID, identityID := th["id"].(string), th["identity_id"].(string)

	state := func() (msgs, notes int, assigned, status string) {
		rt.memInbox.mu.RLock()
		defer rt.memInbox.mu.RUnlock()
		for _, list := range rt.memInbox.messages {
			msgs += len(list)
		}
		notes = len(rt.memInbox.notes[fixtureOrgID][threadID])
		t := rt.memInbox.threads[fixtureOrgID][threadID]
		return msgs, notes, t.AssignedTo, t.Status
	}
	pushes := func() int { fake.mu.Lock(); defer fake.mu.Unlock(); return len(fake.pushes) }
	beforeMsgs, beforeNotes, beforeAssigned, beforeStatus := state()

	send := map[string]any{"thread_id": threadID, "identity_id": identityID, "body": "reply"}
	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/api/v2/commercial/inbox/send", send},
		{"/api/v2/commercial/inbox/command", map[string]any{"command": "note", "thread_id": threadID, "body": "note"}},
		{"/api/v2/commercial/inbox/command", map[string]any{"command": "update", "thread_id": threadID, "status": "closed", "assigned_to": crmTestUsers["telesale_a"].id}},
		{"/api/v2/commercial/inbox/command", map[string]any{"command": "quick_reply", "title": "t", "body": "b"}},
	} {
		if code, out := call("telesale_a", http.MethodPost, tc.path, tc.body, nil); code != http.StatusForbidden {
			t.Fatalf("read-only telesale %s %v = %d %v, want 403", tc.path, tc.body["command"], code, out)
		}
	}
	if msgs, notes, assigned, status := state(); msgs != beforeMsgs || notes != beforeNotes || assigned != beforeAssigned || status != beforeStatus || pushes() != 0 || len(rt.memInbox.quickReplies[fixtureOrgID]) != 0 {
		t.Fatalf("refused writes left side effects: msgs %d->%d notes %d->%d assigned %q status %q pushes %d", beforeMsgs, msgs, beforeNotes, notes, assigned, status, pushes())
	}
	// Sync Chats pulls the connected Meta page into the inbox; it is a write too. Nothing Meta is configured
	// here, so an allowed caller stops at "not connected" without any outbound call.
	if code, _ := call("telesale_a", http.MethodPost, "/api/v2/commercial/inbox/sync", map[string]any{}, nil); code != http.StatusForbidden {
		t.Fatalf("read-only telesale sync = %d, want 403", code)
	}
	if code, out := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/sync", map[string]any{}, nil); code != http.StatusBadRequest || out["error"] != "meta_not_connected" {
		t.Fatalf("sales sync = %d %v, want 400 meta_not_connected", code, out)
	}
	if code, _ := call("telesale_a", http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "read", "thread_id": threadID}, nil); code != http.StatusOK {
		t.Fatalf("read-only telesale cannot mark a thread read: %d", code)
	}

	// sales_a holds crm_inbox:create and the thread is in the unassigned queue: the same writes succeed.
	if code, out := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/send", send, nil); code != http.StatusOK || pushes() != 1 {
		t.Fatalf("sales reply: %d %v pushes %d", code, out, pushes())
	}
	if code, out := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "note", "thread_id": threadID, "body": "note"}, nil); code != http.StatusOK {
		t.Fatalf("sales note: %d %v", code, out)
	}
	if code, out := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "update", "thread_id": threadID, "status": "pending", "assigned_to": crmTestUsers["sales_a"].id}, nil); code != http.StatusOK {
		t.Fatalf("sales claim: %d %v", code, out)
	}
	if msgs, notes, assigned, status := state(); msgs != beforeMsgs+1 || notes != beforeNotes+1 || assigned != crmTestUsers["sales_a"].id || status != "pending" {
		t.Fatalf("allowed writes did not land: msgs %d notes %d assigned %q status %q", msgs, notes, assigned, status)
	}
}
