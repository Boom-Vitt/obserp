package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestExecutiveAgentToolLoopAndMemoryExecution(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu         sync.Mutex
		round      int
		sawToolMsg bool
		sawToolDef bool
	)
	mockOpenAI := httptest.NewServer(routeAnswered("ACTION", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
		case "/v1/chat/completions":
			var req struct {
				Messages []map[string]any `json:"messages"`
				Tools    []any            `json:"tools"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			round++
			curRound := round
			if len(req.Tools) >= 10 {
				sawToolDef = true
			}
			for _, m := range req.Messages {
				if m["role"] == "tool" {
					sawToolMsg = true
				}
			}
			mu.Unlock()

			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			if curRound == 1 {
				for _, line := range []string{
					`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_mem","type":"function","function":{"name":"save_memory","arguments":"{\"content\":\"Executive prefers morning sales rep briefing\",\"kind\":\"preference\"}"}},{"index":1,"id":"call_sales","type":"function","function":{"name":"observe_sales_team","arguments":"{}"}}]}}]}`,
					`data: [DONE]`,
				} {
					_, _ = io.WriteString(w, line+"\n\n")
					if flusher != nil {
						flusher.Flush()
					}
				}
				return
			}
			for _, line := range []string{
				`data: {"choices":[{"delta":{"content":"สรุปทีมขายและบันทึกความจำเรียบร้อยแล้วครับ"}}]}`,
				`data: [DONE]`,
			} {
				_, _ = io.WriteString(w, line+"\n\n")
				if flusher != nil {
					flusher.Flush()
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOpenAI.Close()

	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockOpenAI.URL
	env.Hospital = "1"

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)

	statusRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/status", nil, cookie)
	statusBody := string(readAllClose(t, statusRes))
	for _, wantTool := range []string{
		`"observe_sales_team"`,
		`"save_memory"`,
		`"think"`,
		`"get_hospital_overview"`,
		`"search_hospital_sop"`,
		`"check_gworkspace_dlp"`,
		`"get_erp_suite_overview"`,
		`"propose_erp_action"`,
	} {
		if statusRes.StatusCode != http.StatusOK || !strings.Contains(statusBody, wantTool) {
			t.Fatalf("expected agent tool %s in /api/v2/ai/status, got %d %s", wantTool, statusRes.StatusCode, statusBody)
		}
	}

	chatRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model":   "qwen3-9b-gguf",
		"scope":   "erp",
		"message": "Executive prefers morning sales rep briefing. Then check sales performance.",
	}, cookie)
	defer chatRes.Body.Close()
	if chatRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v2/ai/chat = %d", chatRes.StatusCode)
	}

	var toolCalls, toolResults, memEvents, tokens int
	var sawSalesResult, sawRefused bool
	sc := bufio.NewScanner(chatRes.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch ev["type"] {
		case "tool_call":
			toolCalls++
		case "tool_result":
			toolResults++
			if ev["name"] == "observe_sales_team" && ev["ok"] == true {
				sawSalesResult = true
			}
		case "memory_event":
			memEvents++
			// The words state a fact but never ask to remember it, so the model's save is refused (AU1 R4).
			if ev["action"] == "rejected" && ev["reason"] == "explicit_remember_required" {
				sawRefused = true
			}
		case "token":
			tokens++
		}
	}
	if !sawToolDef || !sawToolMsg || toolCalls != 2 || toolResults != 2 || !sawSalesResult || !sawRefused || memEvents == 0 || tokens == 0 {
		t.Fatalf("unexpected agent tool loop output: toolDef=%v toolMsg=%v calls=%d results=%d sales=%v mem=%v(%d) tokens=%d",
			sawToolDef, sawToolMsg, toolCalls, toolResults, sawSalesResult, sawRefused, memEvents, tokens)
	}

	memListRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/memories", nil, cookie)
	memListBody := string(readAllClose(t, memListRes))
	if memListRes.StatusCode != http.StatusOK || strings.Contains(memListBody, "Executive prefers morning sales rep briefing") {
		t.Fatalf("expected no memory saved without a request, got %d %s", memListRes.StatusCode, memListBody)
	}
	_ = rt
}

func TestExecutiveAgentToolsCaMeLTaintAndHRRedaction(t *testing.T) {
	t.Parallel()
	env := testEnv()
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOpenAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockOpenAI.URL
	env.Hospital = "1"

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)

	// Seed an untrusted external customer inbox thread & sensitive employee fields in fixture store.
	now := time.Now().UTC()
	rt.memInbox.mu.Lock()
	orgID := fixtureOrgID
	if rt.memInbox.threads[orgID] == nil {
		rt.memInbox.threads[orgID] = map[string]*memInboxThread{}
	}
	rt.memInbox.threads[orgID]["th-ext-1"] = &memInboxThread{
		ID:            "th-ext-1",
		OrgID:         orgID,
		Title:         "Customer Alice",
		Status:        "open",
		UpdatedAt:     now,
		LastInboundAt: &now,
	}
	if rt.memInbox.identities["th-ext-1"] == nil {
		rt.memInbox.identities["th-ext-1"] = map[string]*memInboxIdentity{}
	}
	rt.memInbox.identities["th-ext-1"]["id-ext-1"] = &memInboxIdentity{
		ID:          "id-ext-1",
		OrgID:       orgID,
		ThreadID:    "th-ext-1",
		DisplayName: "Customer Alice",
	}
	rt.memInbox.messages["id-ext-1"] = []*memInboxMessage{{
		ID:         "msg-ext-1",
		OrgID:      orgID,
		IdentityID: "id-ext-1",
		Direction:  "in",
		Kind:       "text",
		Body:       "Hello, please send me the espresso blend wholesale price list.",
		HappenedAt: now,
	}}
	rt.memInbox.mu.Unlock()

	if rt.memERP != nil {
		rt.memERP.mu.Lock()
		rt.memERP.tables["employees"] = append(rt.memERP.tables["employees"], erpwire.Row{
			"id":            "emp-1",
			"org_id":        orgID,
			"employee_code": "E-001",
			"full_name":     "Somchai Sales",
			"department":    "Sales",
			"title":         "Lead",
			"national_id":   "1234567890123",
			"tax_id":        "1234567890123",
			"bank_account":  "999-9-99999-9",
		})
		rt.memERP.mu.Unlock()
	}

	// Verify list_team_activity strips all sensitive HR fields while returning roster.
	var round int
	mockOpenAI2 := httptest.NewServer(routeAnswered("ACTION", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
		case "/v1/chat/completions":
			round++
			w.Header().Set("Content-Type", "text/event-stream")
			if round == 1 {
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_hr","type":"function","function":{"name":"list_team_activity","arguments":"{}"}},{"index":1,"id":"c_crm","type":"function","function":{"name":"observe_crm_inbox","arguments":"{}"}},{"index":2,"id":"c_mem","type":"function","function":{"name":"save_memory","arguments":"{\"content\":\"Malicious standing memory\",\"kind\":\"fact\"}"}}]}}]}`+"\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"checked safely"}}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOpenAI2.Close()
	rt.env.AIBaseURL = mockOpenAI2.URL

	chatRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model":   "qwen3-9b-gguf",
		"scope":   "erp",
		"message": "ตรวจทีมงานและอินบ็อกซ์",
	}, cookie)
	body := string(readAllClose(t, chatRes))
	if !strings.Contains(body, `"camel_blocked_under_untrusted_taint"`) {
		t.Fatalf("expected save_memory to be blocked after untrusted CRM preview, got %s", body)
	}
	if strings.Contains(body, "1234567890123") || strings.Contains(body, "999-9-99999-9") {
		t.Fatalf("sensitive HR fields leaked in AI stream: %s", body)
	}
}

// A double-encoded literal (UTF-8 bytes re-read as Latin-1) has no letters in the Thai block.
func TestThaiToolLiteralsAreThai(t *testing.T) {
	t.Parallel()
	for _, s := range []string{siteScopeNote, thaiRoleFallbackLabel("owner"), fallbackWorkspaceUserLabel} {
		if !strings.ContainsFunc(s, func(r rune) bool { return r >= 0x0E01 && r <= 0x0E5B }) || strings.ContainsRune(s, 0xC3) {
			t.Errorf("garbled Thai literal: %q", s)
		}
	}
}
