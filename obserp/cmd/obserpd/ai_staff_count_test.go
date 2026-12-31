package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Demo recheck D5 (item 268): the owner, with head office selected, asked "มีพนักงานทั้งหมดกี่คน" and the chat said it
// had no HR tool. Site mode offered only the knowledge tools. An HR reader with a site selected is now offered
// list_team_activity (staff only, narrowed to the site); a role without hr:access is still not offered it.
func TestStaffCountQuestionCallsTeamToolWithSiteSelected(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu      sync.Mutex
		round   int
		toolMsg string
		offered []string
	)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		defer mu.Unlock()
		round++
		var names []string
		for _, tool := range req.Tools {
			names = append(names, tool.Function.Name)
		}
		if round%2 == 1 {
			offered = names
		}
		for _, m := range req.Messages {
			if m["role"] == "tool" {
				toolMsg, _ = m["content"].(string)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if round%2 == 1 && slices.Contains(names, "list_team_activity") {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_team","type":"function","function":{"name":"list_team_activity","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		answer := "ไม่มีเครื่องมือข้อมูลบุคคล"
		var tool struct {
			AllCounts map[string]*int64 `json:"all_counts"`
		}
		if json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(toolMsg, "<untrusted_erp_data>\n"), "\n</untrusted_erp_data>")), &tool) == nil && tool.AllCounts["employees"] != nil {
			answer = "มีพนักงานทั้งหมด " + strconv.FormatInt(*tool.AllCounts["employees"], 10) + " คน"
		}
		delta, _ := json.Marshal(answer)
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":`+string(delta)+`}}]}`+"\n\ndata: [DONE]\n\n")
		if round%2 == 1 {
			round++ // no tool call: the next request starts a new question
		}
	}))
	defer stub.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = stub.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	ask := func(cookie *http.Cookie) string {
		mu.Lock()
		toolMsg, offered = "", nil
		mu.Unlock()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3-9b-gguf", "scope": "erp", "message": "มีพนักงานทั้งหมดกี่คน",
		}, cookie)
		defer res.Body.Close()
		var answer strings.Builder
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "token" {
				answer.WriteString(toString(ev["delta"]))
			}
		}
		return answer.String()
	}

	// The owner, unbound, with branch 00001 selected (the demo had head office selected).
	ownerCookie := loginFixtureDaemon(t, ts, client)
	mem, _ := rt.memAuth.membership(fixtureUserID)
	mem.OperatingSite = "00001"
	mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(mem.Role), Permissions: mem.Permissions, OrgWideSites: []string{"00001", "00002"}}}
	rt.memAuth.SetMembership(mem)
	want := 0
	rt.memERP.mu.Lock()
	for _, row := range rt.memERP.tables["employees"] {
		if b := row["home_branch"]; b == nil || b == "00001" {
			want++
		}
	}
	rt.memERP.mu.Unlock()
	if want == 0 {
		t.Fatal("fixture has no staff at 00001")
	}
	got := ask(ownerCookie)
	mu.Lock()
	if !slices.Contains(offered, "list_team_activity") {
		t.Fatalf("owner with a site selected is not offered list_team_activity: %v", offered)
	}
	if strings.Contains(toolMsg, `"pos_orders"`) || strings.Contains(toolMsg, `"appointments"`) {
		t.Fatalf("site mode must list staff only (POS and appointment reads are org-wide): %s", toolMsg)
	}
	mu.Unlock()
	if wantAns := "มีพนักงานทั้งหมด " + strconv.Itoa(want) + " คน"; got != wantAns {
		t.Fatalf("answer %q, want %q", got, wantAns)
	}

	// A nurse bound to 00001 holds POS and appointments but not HR: never offered the staff list.
	_, nurseID := addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "k2-nurse@creamledger.local", "Nurse-Pass-2026!", erpwire.Member)
	nurse, _ := rt.memAuth.membership(nurseID)
	nurse.Permissions = []string{"assistant:access", "pos:access", "appointments:access"}
	nurse.RoleGrants = []erpwire.RoleGrant{{RoleKey: "nurse", Permissions: nurse.Permissions, SiteCodes: []string{"00001"}}}
	nurse.OperatingSite = "00001"
	rt.memAuth.SetMembership(nurse)
	if got := ask(loginUserForFrontier(t, client, ts.URL, "k2-nurse@creamledger.local", "Nurse-Pass-2026!")); strings.Contains(got, "มีพนักงานทั้งหมด") {
		t.Fatalf("nurse got a staff count: %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(offered, "list_team_activity") {
		t.Fatalf("a role without hr:access is offered list_team_activity: %v", offered)
	}
}
