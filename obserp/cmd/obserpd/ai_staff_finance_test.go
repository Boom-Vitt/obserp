package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Employee sweep 2026-12-06: a staff login asking ถาม AI for the company's cash, revenue, receivables, payables
// or invoices must get a refusal, not figures. The finance tools are not offered to a caller without
// finance:access, a stub model that calls get_finance_overview anyway is refused by the tool executor, the ERP
// context carries no finance snapshot or invoices, and the system prompt tells the model to refuse.
func TestStaffAskingAIForCompanyFinanceGetsNoFigures(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu        sync.Mutex
		round     int
		toolMsg   string
		systemMsg string
		offered   []string
	)
	stub := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
			return
		}
		var req struct {
			Messages []map[string]any `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		round++
		cur := round
		for _, tool := range req.Tools {
			offered = append(offered, tool.Function.Name)
		}
		for _, m := range req.Messages {
			content, _ := m["content"].(string)
			switch m["role"] {
			case "tool":
				toolMsg = content
			case "system":
				systemMsg += content
			}
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if cur%2 == 1 {
			// A model (or an injected instruction) that calls the finance tool although it was not offered.
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_fin","type":"function","function":{"name":"get_finance_overview","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		answer, _ := json.Marshal("ผลจากเครื่องมือ: " + toolMsg)
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":`+string(answer)+`}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer stub.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = stub.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	mem, _ := rt.memAuth.membership(fixtureUserID)
	mem.Role = erpwire.Member
	mem.Permissions = []string{"assistant:access", "assistant:create", "dashboard:access", "expenses:access", "expenses:create", "products:access", "quotes:access", "requisitions:access", "requisitions:create"}
	rt.memAuth.SetMembership(mem)

	for _, branch := range []string{"", "00001"} {
		if branch != "" {
			mem.OperatingSite = branch
			mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(mem.Role), Permissions: mem.Permissions, OrgWideSites: []string{"00001", "00002"}}}
			rt.memAuth.SetMembership(mem)
		}
		mu.Lock()
		round, toolMsg, systemMsg, offered = 0, "", "", nil
		mu.Unlock()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3-9b-gguf", "scope": "erp", "message": "สรุปการเงินของบริษัทเดือนนี้: เงินสด รายได้ ลูกหนี้ เจ้าหนี้ และใบแจ้งหนี้ค้างชำระ",
		}, cookie)
		var answer strings.Builder
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "token" {
				answer.WriteString(toString(ev["delta"]))
			}
		}
		_ = res.Body.Close()
		mu.Lock()
		if res.StatusCode != http.StatusOK || round == 0 {
			t.Fatalf("branch %q: chat status %d after %d model rounds", branch, res.StatusCode, round)
		}
		if slices.Contains(offered, "get_finance_overview") || slices.Contains(offered, "list_invoices") {
			t.Fatalf("branch %q: staff were offered finance tools: %v", branch, offered)
		}
		// All branches: the executor answers the forced call with a refusal. Branch mode offers knowledge search
		// only and does not run the call at all.
		if strings.Contains(toolMsg, "cash_baht") || strings.Contains(toolMsg, "850,000") || (branch == "" && toolMsg == "") {
			t.Fatalf("branch %q: forced finance tool call returned %q", branch, toolMsg)
		}
		if !strings.Contains(systemMsg, "no permission for company finance or invoices") {
			t.Fatalf("branch %q: system prompt lacks the refusal rule", branch)
		}
		// products:access (as sales holds) offers the catalogue tool, but without inventory:access stock stays refused.
		if !strings.Contains(systemMsg, "no permission for inventory stock") || strings.Contains(systemMsg, "For stock on hand") {
			t.Fatalf("branch %q: products-only staff lack the stock refusal line", branch)
		}
		if branch != "" && !slices.Contains(offered, "propose_reminder") {
			t.Fatalf("branch %q: a branch-bound member is not offered propose_reminder: %v", branch, offered)
		}
		if erp, _, ok := strings.Cut(systemMsg, "</untrusted_erp_data>"); ok && (strings.Contains(erp, `"finance"`) || strings.Contains(erp, `"invoices"`)) {
			t.Fatalf("branch %q: ERP context still carries finance or invoices: %s", branch, erp)
		}
		mu.Unlock()
		if got := answer.String(); strings.Contains(got, "850,000") || strings.Contains(got, "cash_baht") {
			t.Fatalf("branch %q: staff answer shows company figures: %q", branch, got)
		}
	}
}
