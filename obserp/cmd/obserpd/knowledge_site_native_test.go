package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/harnessdb"
	"github.com/google/uuid"
)

// This deterministic loopback model answers only from the numbered citation
// input it actually received. PostgreSQL, FTS, bearer auth, and the HTTP
// handlers are real. No running model or external service is contacted.
func configureKnowledgeFixtureModel(t *testing.T, env *daemonEnv) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			payload := readOpenAIChat(r)
			var titles []string
			for i := range payload.Messages {
				content := payload.text(i)
				if strings.Contains(content, "OLD_SITE_HISTORY") || strings.Contains(content, "<untrusted_erp_data>") {
					t.Error("scoped knowledge turn sent unclassified context")
				}
				_, tail, ok := strings.Cut(content, "<rag_citations>\n")
				if !ok {
					continue
				}
				raw, _, _ := strings.Cut(tail, "\n</rag_citations>")
				var hits []ragHit
				if err := json.Unmarshal([]byte(raw), &hits); err != nil {
					t.Error(err)
					return
				}
				for i, h := range hits {
					titles = append(titles, fmt.Sprintf("[%d] %s", i+1, h.Title))
				}
			}
			writeOpenAIReply(w, payload.Stream, strings.Join(titles, "; "))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	env.AIProvider = "llamacpp"
	env.AIBaseURL = s.URL
}

func exerciseKnowledgeSites(t *testing.T, rt **daemonRuntime, exec func(string, ...any), call func(string, string, string, string, string) (int, string), org, other, owner, user string) func() {
	t.Helper()
	ids := map[string]string{}
	note := func(label, orgID, site, visibility string) {
		id := uuid.NewString()
		ids[label] = id
		title := "LedgerGuide " + label
		exec("insert into public.knowledge_notes(id,org_id,slug,title,body,visibility,author_id,updated_by) values($1,$2,$3,$4,$5,$6,$7,$7)", id, orgID, id, title, "Procedure for "+label, visibility, owner)
		if site != "" {
			exec("insert into public.knowledge_document_acls(org_id,source_kind,source_id,visibility,allowed_modules,site_codes) values($1,'note',$2,'module_scoped','{notes}',array[$3::text])", orgID, id, site)
		}
		exec(`insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end)
 select org_id,'note',$1,encode(sha256(convert_to(body,'UTF8')),'hex'),0,0,length(body) from private.knowledge_source('note',$1)`, id)
	}
	// Two general memories from the same account. Only the explicitly
	// classified one can be reused across selected-site Knowledge turns.
	var classified string
	for _, label := range []string{"UserMemo unclassified", "UserMemo North"} {
		id := uuid.NewString()
		exec("insert into public.agent_memories(id,org_id,user_id,content) values($1,$2,$3,$4)", id, org, user, label)
		if label == "UserMemo North" {
			classified = id
			exec("insert into public.knowledge_document_acls(org_id,source_kind,source_id,visibility,site_codes,owner_user_id) values($1,'memory',$2,'owner_private','{00001}',$3)", org, id, user)
		}
		exec(`insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end)
select org_id,'memory',$1,encode(sha256(convert_to(body,'UTF8')),'hex'),0,0,length(body) from private.knowledge_source('memory',$1)`, id)
	}
	officeID := uuid.NewString()
	exec("insert into public.knowledge_notes(id,org_id,slug,title,body,author_id,updated_by) values($1,$2,'shared-handbook','Staff handbook','Pay grade procedure',$3,$3)", officeID, org, owner)
	exec("insert into public.knowledge_document_acls(org_id,source_kind,source_id,visibility,allowed_modules) values($1,'note',$2,'module_scoped','{payroll}')", org, officeID)
	note("North", org, "00001", "workspace")
	note("South", org, "00002", "workspace")
	note("Shared", org, "", "workspace")
	note("Confidential", org, "", "private")
	note("Foreign", other, "", "workspace")
	exec("insert into public.knowledge_note_links(org_id,source_note_id,target_kind,target_id,target_ref,display_label) values($1,$2,'note',$3,'north','North')", org, ids["South"], ids["North"])
	if (*rt).harnessDB == nil {
		t.Fatal("expected encrypted FTS")
	}
	// Invisible and obsolete index entries fill the first page of matches.
	for i := 0; i < 33; i++ {
		err := (*rt).harnessDB.SaveMemory(t.Context(), harnessdb.MemoryRecord{ID: "note:" + uuid.NewString() + ":0", OrgID: "rag:" + org, Title: "LedgerGuide", Body: "Unclassified archive"})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, label := range []string{"North", "South", "Shared"} {
		id := ids[label]
		_, body := prependContextualHeader("note · "+id, "chunk 1", "LedgerGuide "+label+"\n\nProcedure for "+label)
		if err := (*rt).harnessDB.SaveMemory(t.Context(), harnessdb.MemoryRecord{ID: "note:" + id + ":0", OrgID: "rag:" + org, Title: "LedgerGuide", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, path, body, acting string, want int) string {
		t.Helper()
		status, raw := call("knowledge", method, path, body, acting)
		if status != want {
			t.Fatalf("%s %s: %d %s", method, path, status, raw)
		}
		return raw
	}
	choose := func(code, acting string) {
		t.Helper()
		request("PUT", "/api/v2/workspace/branches/current", fmt.Sprintf(`{"site_code":%q}`, code), acting, 200)
	}
	list := "/api/v2/workspace/notes?q=LedgerGuide"
	search := "/api/v2/ai/rag/search?q=LedgerGuide"
	detail := "/api/v2/workspace/notes/"
	for _, label := range []string{"North", "South", "Shared"} {
		if !strings.Contains(request("GET", list, "", "*", 200), ids[label]) {
			t.Fatalf("no selection missing %s", label)
		}
	}
	if m := request("POST", "/api/v2/ai/rag/search", `{"query":"UserMemo","auto_index":false}`, "*", 200); !strings.Contains(m, "UserMemo unclassified") || !strings.Contains(m, classified) {
		t.Fatalf("legacy memory search: %s", m)
	}
	choose("00001", "*")
	check := func(site, label, excluded string) {
		t.Helper()
		officeStatus := 404
		if label == "North" {
			officeStatus = 200
		}
		request("GET", detail+officeID, "", site, officeStatus)
		memory := request("POST", "/api/v2/ai/rag/search", `{"query":"UserMemo","auto_index":false}`, site, 200)
		if strings.Contains(memory, "UserMemo unclassified") || strings.Contains(memory, classified) != (label == "North") {
			t.Fatalf("scoped memory retrieval %s", memory)
		}
		notes := request("GET", list, "", site, 200)
		var nl struct {
			Total int
			Items []map[string]any
		}
		if err := json.Unmarshal([]byte(notes), &nl); err != nil || nl.Total != 2 || len(nl.Items) != 2 {
			t.Fatalf("note list %s", notes)
		}
		raw := request("GET", search, "", site, 200)
		var result ragSearchResult
		if err := json.Unmarshal([]byte(raw), &result); err != nil || len(result.Hits) != 2 || len(result.Citations) != 2 {
			t.Fatalf("RAG %s", raw)
		}
		for _, name := range []string{label, "Shared"} {
			if !strings.Contains(notes, ids[name]) || !slices.ContainsFunc(result.Hits, func(h ragHit) bool { return h.SourceID == ids[name] && strings.Contains(h.MatchKind, "fts5") }) {
				t.Fatalf("missing permitted %s in list or ranked FTS %s", name, raw)
			}
			var d struct{ Item map[string]string }
			dr := request("GET", detail+ids[name], "", site, 200)
			if json.Unmarshal([]byte(dr), &d) != nil || len(d.Item) != 3 || d.Item["id"] != ids[name] || d.Item["title"] != "LedgerGuide "+name || d.Item["body"] != "Procedure for "+name {
				t.Fatalf("invalid note detail %s", dr)
			}
		}
		missing := request("GET", detail+uuid.NewString(), "", site, 404)
		for _, name := range []string{excluded, "Foreign", "Confidential"} {
			if strings.Contains(notes+raw, ids[name]) || request("GET", detail+ids[name], "", site, 404) != missing {
				t.Fatalf("wrong detail/list for %s", name)
			}
		}
		chat := request("POST", "/api/v2/ai/chat", `{"scope":"erp","message":"LedgerGuide","use_rag":true,"history":[{"role":"assistant","content":"OLD_SITE_HISTORY"}]}`, site, 200)
		if strings.Contains(chat, ids[excluded]) || strings.Contains(chat, "LedgerGuide "+excluded) || strings.Contains(chat, "LedgerGuide Foreign") {
			t.Fatalf("unexpected chat source %s", chat)
		}
		var answer strings.Builder
		for _, line := range strings.Split(strings.TrimSpace(chat), "\n") {
			var ev struct {
				Type  string
				Delta string
			}
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Type == "token" {
				answer.WriteString(ev.Delta)
			}
		}
		if !strings.Contains(answer.String(), "LedgerGuide "+label) || !strings.Contains(answer.String(), "LedgerGuide Shared") {
			t.Fatalf("answer lost citations: %s", chat)
		}
		sop := request("POST", "/api/v2/ai/rag/search", `{"query":"pharmacy FEFO cold chain quarantine","auto_index":false}`, site, 200)
		if !strings.Contains(sop, "BO-MMU-001") || !strings.Contains(sop, "hospital_sop_bm25") {
			t.Fatalf("missing shared SOP in %s", site)
		}
		t.Logf("shared SOP BO-MMU-001 visible; site=%s list=2 detail=canonical-body ranked=2 FTS-after-page=2 answer/citations=%s+Shared foreign/private/sibling=absent", site, label)
	}
	check("00001", "North", "South")
	choose("00002", "00001")
	for _, path := range []string{list, search, detail + ids["North"]} {
		request("GET", path, "", "00001", 409)
	}
	request("POST", "/api/v2/ai/chat", `{"message":"LedgerGuide"}`, "00001", 409)
	request("GET", detail+"invalid", "", "00002", 400)
	check("00002", "South", "North")
	return func() { check("00002", "South", "North") }
}
