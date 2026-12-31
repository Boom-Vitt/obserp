package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

type g20Call func(*http.Cookie, string, string, any, int) map[string]any

func g20Daemon(t *testing.T) (*daemonRuntime, g20Call, *http.Cookie, *http.Cookie, string) {
	t.Helper()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	addBotTestMember(t, rt, "trainer@test.local", "Trainer-Pass-2026!", "technology_ops", []string{"assistant:access", "assistant:create", "assistant:edit"})
	it := loginUserForFrontier(t, ts.Client(), ts.URL, "trainer@test.local", "Trainer-Pass-2026!")
	call := accountCaller(t, ts)
	id := call(owner, "POST", "/api/v2/ai/bots", map[string]any{"name": "Reports", "visibility": "org"}, 201)["item"].(map[string]any)["id"].(string)
	return rt, call, owner, it, id
}

func TestG20Ingest(t *testing.T) {
	rt, call, owner, it, id := g20Daemon(t)
	const path = "/api/v2/ai/data-factory/ingest"
	a := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	rt.recordChatToDataFactory(a, id, "Report  hours", "Nine", true)
	rt.dfJobWG.Wait()
	items := call(owner, "GET", path, nil, 200)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["is_owner_private"] != true {
		t.Fatal("owner privacy")
	}
	if len(call(it, "GET", path, nil, 200)["items"].([]any)) != 0 {
		t.Fatal("IT read private chat")
	}
	item := path + "/" + items[0].(map[string]any)["id"].(string)
	call(it, "PATCH", item, map[string]any{"share_with_org": true}, 403)
	call(owner, "PATCH", item, map[string]any{"status": "approved", "share_with_org": true}, 200)
	export := func() map[string]any { return call(it, "POST", path+"/export", map[string]any{"bot_id": id}, 200) }
	if export()["exported_count"] != float64(0) || len(call(it, "GET", path, nil, 200)["items"].([]any)) != 1 {
		t.Error("sharing should allow review without widening owner training scope")
	}
	for _, role := range []string{"member", "accountant"} {
		member := mustFrontierActor(t, uuid.NewString(), fixtureOrgID, fixtureOrgName, erpwire.Member, erpwire.RoleGrant{RoleKey: role})
		prompt := "Report  hours"
		if role == "accountant" {
			prompt = "Ledger details"
		}
		rt.recordChatToDataFactory(member, id, prompt, "Nine", true)
		rt.dfJobWG.Wait()
		staged := call(owner, "GET", path+"?status=staging", nil, 200)["items"].([]any)
		if len(staged) != 1 {
			t.Fatalf("missing %s chat", role)
		}
		call(owner, "PATCH", path+"/"+staged[0].(map[string]any)["id"].(string), erpwire.Row{"status": "approved"}, 200)
	}
	if export()["exported_count"] != float64(1) {
		t.Fatal("org export must include only the member example, excluding accountant and owner")
	}
	call(owner, "POST", "/api/v2/ai/bots/"+id+"/eval-cases", map[string]any{"prompt": " report HOURS ", "expected_facts": []string{"Nine"}}, 201)
	if got := export(); got["exported_count"] != float64(0) || got["eval_leak_blocked_count"] != float64(1) {
		t.Fatal("eval leak")
	}
}

func TestG20RoleScope(t *testing.T) {
	bot := aiBotItem{Visibility: "roles"}
	acl := []aiBotACLEntry{{SubjectType: "role", SubjectID: "accountant"}}
	for role, want := range map[string]bool{"member": true, "general": true, "org": true, "accountant": true, "hr": false, "executive": false, "owner": false} {
		row := erpwire.Row{"source_kind": "chat", "source_role_scope": []string{role}}
		if factoryFitsScope(row, bot, acl) != want {
			t.Errorf("accountant bot, %s chat, want %v", role, want)
		}
		if factoryFitsScope(row, aiBotItem{Visibility: "org"}, nil) != (want && role != "accountant") {
			t.Errorf("org bot, %s chat", role)
		}
	}
	row := erpwire.Row{"source_kind": "chat", "source_role_scope": []string{"member", "accountant", "hr"}}
	if factoryFitsScope(row, bot, acl) || factoryFitsScope(row, aiBotItem{Visibility: "org"}, nil) {
		t.Error("mixed sensitive roles escaped")
	}
}

func TestG20SavedChatOnly(t *testing.T) {
	model := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
			return
		}
		readOpenAIChat(r)
		writeOpenAIReply(w, true, "Open weekdays")
	}))
	defer model.Close()
	env := testEnv()
	env.AIProvider, env.AIBaseURL = "llamacpp", model.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	owner := loginFixtureDaemon(t, ts, ts.Client())
	call := accountCaller(t, ts)
	id := call(owner, "POST", "/api/v2/ai/conversations", erpwire.Row{"title": "Test"}, 201)["item"].(map[string]any)["id"]
	for i, conversation := range []any{"", id} {
		res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/ai/chat", erpwire.Row{"conversation_id": conversation, "message": "When are you open?", "use_tools": false, "use_rag": false}, owner)
		body := readAllClose(t, res)
		if res.StatusCode != 200 || !strings.Contains(string(body), `"saved":true`) {
			t.Fatalf("chat %d did not complete: %d %s", i, res.StatusCode, body)
		}
		rt.dfJobWG.Wait()
		got := call(owner, "GET", "/api/v2/ai/data-factory/ingest", nil, 200)["items"].([]any)
		if len(got) != i {
			t.Errorf("after chat %d, staged %d, want %d", i, len(got), i)
		}
	}
}

func TestG20UnknownWebhookSkipsBody(t *testing.T) {
	rt := &daemonRuntime{}
	body := strings.NewReader("unread")
	req := httptest.NewRequest("POST", "/api/v2/ai/data-factory/connectors/"+uuid.NewString()+"/webhook", body)
	out := httptest.NewRecorder()
	rt.handleFactory(time.Now)(out, req)
	if out.Code != 404 || body.Len() != len("unread") {
		t.Fatalf("unknown connector returned %d, unread bytes %d", out.Code, body.Len())
	}
}

func TestG20Connectors(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	call := accountCaller(t, ts)
	const path = "/api/v2/ai/data-factory/connectors"
	id := checkG20Webhook(t, ts, owner)
	addBotTestMember(t, rt, "ops@test.local", "Ops-Test-2026!", "technology_ops", []string{"assistant:access"})
	it := loginUserForFrontier(t, ts.Client(), ts.URL, "ops@test.local", "Ops-Test-2026!")
	call(it, "POST", path, map[string]any{"name": "A", "kind": "rest_pull", "endpoint_url": "https://example.org", "allowed_cidr_override": "10.0.0.0/8"}, 403)
	call(owner, "PATCH", "/api/v2/workspace/it-policy", map[string]any{"it_can_manage_external_apis": false}, 200)
	call(it, "GET", path, nil, 403)
	call(owner, "DELETE", path+"/"+id, nil, 200)
}

func checkG20Webhook(t *testing.T, ts *httptest.Server, owner *http.Cookie) string {
	t.Helper()
	const path = "/api/v2/ai/data-factory/connectors"
	call := accountCaller(t, ts)
	created := call(owner, "POST", path, map[string]any{"name": "Help", "kind": "webhook_push"}, 201)
	secret := created["webhook_secret"].(string)
	id := created["item"].(map[string]any)["id"].(string)
	raw, _ := json.Marshal(call(owner, "GET", path, nil, 200))
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "encrypted_secret") || !strings.Contains(string(raw), `"has_secret":true`) {
		t.Fatal("unsafe projection")
	}
	body := `{"items":[{"prompt":"hello","reply":"hi"},{"prompt":"hi","reply":"user@example.org"}]}`
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	valid := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	now := time.Now().Unix()
	for _, tc := range []struct {
		sig, stamp string
		status     int
	}{
		{"bad", "", 401}, {valid, "", 200}, {valid, strconv.FormatInt(now, 10), 200},
		{valid, strconv.FormatInt(now-301, 10), 401}, {valid, strconv.FormatInt(now+360, 10), 401}, {valid, "invalid", 401},
	} {
		req, _ := http.NewRequest("POST", ts.URL+path+"/"+id+"/webhook", strings.NewReader(body))
		req.Header.Set("X-Obserp-Signature", tc.sig)
		if tc.stamp != "" {
			req.Header.Set("X-Obserp-Timestamp", tc.stamp)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b := readAllClose(t, resp)
		if resp.StatusCode != tc.status || tc.status == 200 && !strings.Contains(string(b), `"blocked_count":1`) ||
			tc.status == 401 && tc.stamp != "" && !strings.Contains(string(b), "replay_window_exceeded") {
			t.Errorf("webhook timestamp %q, want %d, got %d %s", tc.stamp, tc.status, resp.StatusCode, b)
		}
	}
	return id
}

func TestG20ScopeAndRedaction(t *testing.T) {
	rt, call, owner, _, _ := g20Daemon(t)
	const path = "/api/v2/ai/data-factory/ingest"
	a := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	rt.recordChatToDataFactory(a, "", "email alice@example.org", "Use the handbook", false)
	rt.recordChatToDataFactory(a, "", "password=not-for-training", "private", false)
	rt.dfJobWG.Wait()
	items := call(owner, "GET", path, nil, 200)["items"].([]any)
	encoded, _ := json.Marshal(items)
	if len(items) != 1 || strings.Contains(string(encoded), "alice@example.org") || strings.Contains(string(encoded), "not-for-training") {
		t.Fatal("unsafe ingest")
	}
	item := items[0].(map[string]any)
	call(owner, "PATCH", path+"/"+item["id"].(string), erpwire.Row{"status": "approved", "share_with_org": true}, 200)
	bot := call(owner, "POST", "/api/v2/ai/bots", erpwire.Row{"name": "Restricted", "visibility": "roles"}, 201)["item"].(map[string]any)
	if got := call(owner, "POST", path+"/export", erpwire.Row{"bot_id": bot["id"]}, 200); intValue(got["exported_count"]) != 0 {
		t.Fatal("missing role scope allowed")
	}
}
