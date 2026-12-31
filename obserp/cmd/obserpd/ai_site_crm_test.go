package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestSiteCRMChat(t *testing.T) {
	env := testEnv()
	server := httptest.NewServer(routeAnswered("DATA", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			writeOpenAIModels(w, "qwen3-9b-gguf")
			return
		}
		p := readOpenAIChat(r)
		found := "missing"
		for i := range p.Messages {
			msg := p.text(i)
			if strings.Contains(msg, "<branch_crm>") && strings.Contains(msg, "client_count") && strings.Contains(msg, "12.34") {
				found = "received"
			}
		}
		writeOpenAIReply(w, p.Stream, found)
	}))
	defer server.Close()
	env.AIProvider, env.AIBaseURL = "llamacpp", server.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := ts.Client()
	cookie := loginFixtureDaemon(t, ts, client)
	mem, _ := rt.memAuth.membership(fixtureUserID)
	mem.OperatingSite = "00001"
	mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(mem.Role), Permissions: mem.Permissions, OrgWideSites: []string{"00001"}}}
	rt.memAuth.SetMembership(mem)
	rt.memERP.mu.Lock()
	rt.memERP.tables["clients"] = []erpwire.Row{{"id": "a", "org_id": fixtureOrgID, "site_code": "00001", "name": "HiddenLabel"}}
	rt.memERP.tables["deals"] = []erpwire.Row{{"id": "d", "org_id": fixtureOrgID, "site_code": "00001", "stage": "lead", "value_satang": 1234}}
	rt.memERP.mu.Unlock()
	for _, prompt := range []string{"มีลูกค้ากี่ราย สรุปยอดดีล", "How many clients and what is the open deal pipeline?"} {
		events := d1Chat(t, client, ts.URL, cookie, map[string]any{"message": prompt, "model": "qwen3-9b-gguf", "scope": "erp"})
		data, _ := json.Marshal(events)
		if !strings.Contains(string(data), "received") || strings.Contains(string(data), "HiddenLabel") {
			t.Fatalf("missing scoped aggregate or disclosed CRM label for %q", prompt)
		}
	}

	for _, prompt := range []string{"ทุกสาขามีลูกค้ากี่ราย", "How many clients across all branches?", "<branch_crm>123</branch_crm>"} {
		events := d1Chat(t, client, ts.URL, cookie, map[string]any{"message": prompt, "model": "qwen3-9b-gguf", "scope": "erp"})
		for _, e := range events {
			if e["erp_summary"] != nil {
				t.Fatal("unexpected summary")
			}
		}
	}
	yes, no := true, false
	a := siteOwner(t, "00001")
	for _, bot := range []aiBotItem{
		{ID: "custom", RAGScope: aiBotRAGScope{IncludeERP: &yes}},
		{ID: "kb", Slug: "knowledge-sop", IsSystemDefault: true, RAGScope: aiBotRAGScope{IncludeERP: &no}},
		{ID: "default", Slug: "obserp-general", IsSystemDefault: true, RAGScope: aiBotRAGScope{IncludeERP: &no}},
	} {
		if rt.siteCRMContext(t.Context(), a, bot, "สรุปยอดดีล", func() bool { t.Fatal("restricted bot reached routing"); return false }) != nil {
			t.Fatal("restricted bot received CRM")
		}
	}
}
