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

func TestModelMoneyViewKeepsOneGroupedBahtFigure(t *testing.T) {
	t.Parallel()
	got, _ := json.Marshal(modelMoneyView(map[string]any{
		"finance": map[string]any{"total_satang": "85000000", "total_baht": "850000.00", "cash_baht": "850000.00", "mrr_satang": json.Number("1250000"), "note": "x"},
		"rows":    []any{map[string]any{"total_satang": int64(-123456), "status": "paid"}, map[string]any{"net_satang": nil}},
	}))
	want := `{"finance":{"cash_baht":"850,000.00","mrr_baht":"12,500.00","note":"x","total_baht":"850,000.00"},"rows":[{"status":"paid","total_baht":"-1,234.56"},{"net_satang":null}]}`
	if string(got) != want {
		t.Fatalf("model view\n got %s\nwant %s", got, want)
	}
}

// The demo answered 85,000 and 850,000 for the same 85,000,000-satang cash balance: the model only ever saw
// the raw text satang. A stub model that copies the tool's figure must now see exactly one grouped Baht value,
// both on the all-branches view and with a branch selected (where the chat is otherwise knowledge-only).
func TestFinanceOverviewGivesTheModelExactBahtFigures(t *testing.T) {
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
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_fin","type":"function","function":{"name":"get_finance_overview","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		var tool struct {
			Finance map[string]any `json:"finance"`
		}
		_ = json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(toolMsg, "<untrusted_erp_data>\n"), "\n</untrusted_erp_data>")), &tool)
		// The glosses and markers a real model wrote in the 2026-12-06 real-window pass, split across deltas.
		for _, part := range []string{"เงินสดคงเหลือ " + toString(tool.Finance["cash_baht"]) + " บาท รายได้ประจำต่อเดือน (MR", "R) ค่าใช้จ่ายต่อเดือน (Burn) ดีลใน pipe", "line [1][", "2]"} {
			delta, _ := json.Marshal(part)
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":`+string(delta)+`}}]}`+"\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer stub.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = stub.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	var offeredOrgWide []string
	for _, branch := range []string{"", "00001"} {
		if branch != "" {
			mem, _ := rt.memAuth.membership(fixtureUserID)
			mem.OperatingSite = branch
			mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(mem.Role), Permissions: mem.Permissions, OrgWideSites: []string{"00001", "00002"}}}
			rt.memAuth.SetMembership(mem)
		}
		mu.Lock()
		toolMsg, systemMsg, offered = "", "", nil
		mu.Unlock()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3-9b-gguf", "scope": "erp", "message": "สรุปการเงินประจำเดือนนี้ให้หน่อย: เงินสด รายได้ ลูกหนี้ และเจ้าหนี้",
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
		if !strings.Contains(toolMsg, `"cash_baht":"850,000.00"`) || !strings.Contains(toolMsg, `"monthly_burn_baht":"12,500.00"`) || strings.Contains(toolMsg, "_satang") {
			t.Fatalf("branch %q: tool result for the model: %s (offered %v)", branch, toolMsg, offered)
		}
		// "รายได้ประจำต่อเดือน" read as this month's revenue; the label says it is subscription income per month.
		if !strings.Contains(toolMsg, `"mrr_baht":"รายได้ประจำจากสัญญาสมาชิก (เทียบต่อเดือน)"`) {
			t.Fatalf("branch %q: the MRR label must say it comes from subscriptions: %s", branch, toolMsg)
		}
		if branch == "" && !strings.Contains(toolMsg, `"unpaid_invoices_count":6`) {
			t.Fatalf("unpaid invoices must leave out the two drafts, as receivables do: %s", toolMsg)
		}
		if !strings.Contains(toolMsg, `"receivable_baht":"ลูกหนี้ค้างรับ"`) || !strings.Contains(systemMsg, "no English words or field names") || !strings.Contains(systemMsg, "Put the Thai term first") || !strings.Contains(systemMsg, "never leads a sentence") || !strings.Contains(systemMsg, "never write [1]-style markers") || !strings.Contains(systemMsg, "never answer in English, not even to guess") {
			t.Fatalf("branch %q: the model gets no Thai labels or Thai-only rule: %s", branch, toolMsg)
		}
		if !strings.Contains(systemMsg, "exactly as given") {
			t.Fatalf("branch %q: system prompt lacks the copy-figures-exactly rule", branch)
		}
		// Mixed asks (agentic set 12-11): the model answered the figures and skipped the rule or the stock tool.
		rules, erp, hasERP := strings.Cut(systemMsg, "<untrusted_erp_data>")
		for _, tool := range []string{"search_knowledge_rag", "list_inventory_products"} {
			if slices.Contains(offered, tool) && !strings.Contains(rules, "call "+tool) {
				t.Fatalf("branch %q: %s is offered but the system prompt never says when to call it", branch, tool)
			}
		}
		if hasERP && strings.Contains(erp, "_satang") {
			t.Fatalf("branch %q: ERP context still shows satang: %s", branch, erp)
		}
		// A selected site keeps only the granted tools whose reads its pages would show (siteKnowledgeTools).
		slices.Sort(offered)
		if branch == "" {
			offeredOrgWide = slices.Clone(offered)
		} else if want := siteKnowledgeToolNames(offeredOrgWide, true); !slices.Equal(offered, want) || !slices.Contains(offered, "list_invoices") {
			t.Fatalf("site %s offered %v; want the site-limited tools %v", branch, offered, want)
		}
		// AU1 T10-T16: under a site the model said "no tool" for sales or CRM; it must name the all-branches switch.
		if branch != "" && (!strings.Contains(rules, "ทุกสาขา") || strings.Contains(rules, "You have read-only ERP observation tools")) {
			t.Fatalf("site %s: system prompt must point org-wide asks to ทุกสาขา and list only offered tools", branch)
		}
		mu.Unlock()
		got := answer.String()
		if !strings.HasPrefix(got, "เงินสดคงเหลือ 850,000.00 บาท รายได้ประจำต่อเดือน") {
			t.Fatalf("branch %q: answer %q", branch, got)
		}
		// No English glosses, field-name jargon or bare citation markers reach a Thai reader.
		for _, banned := range []string{"MRR", "Burn", "pipeline", "Pipeline", "[1]", "[2]"} {
			if strings.Contains(got, banned) {
				t.Fatalf("branch %q: %q in the answer %q", branch, banned, got)
			}
		}
	}
}

func toString(v any) string { s, _ := v.(string); return s }
