package main

import (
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

// Item 144 miss "tools not offered": a site-bound asker with use_rag on (the client default) was offered only the
// knowledge search and finance snapshot, so cfo got no list_expenses, finmanager no list_invoices and nurseb1 no
// list_inventory_products. Their own-site list tools must be offered whatever use_rag says.
func TestSiteBoundAskerIsOfferedOwnSiteListTools(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu      sync.Mutex
		offered []string
	)
	// A KB passage asks the route first (item 271 r1); the tools checked are the chat turn's, not the classifier's.
	stub := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-test"}]}`)
			return
		}
		var body struct {
			Tools []struct {
				Function struct{ Name string } `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		if offered == nil {
			offered = []string{}
			for _, tl := range body.Tools {
				offered = append(offered, tl.Function.Name)
			}
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer stub.Close()
	env.AIProvider = "mlx"
	env.AIBaseURL = stub.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	mem, _ := rt.memAuth.membership(fixtureUserID)
	mem.OperatingSite = "00001"
	mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(mem.Role), Permissions: mem.Permissions, SiteCodes: []string{"00001"}}}
	rt.memAuth.SetMembership(mem)

	for _, useRAG := range []bool{true, false} {
		mu.Lock()
		offered = nil
		mu.Unlock()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3-test", "scope": "erp", "message": "ค่าใช้จ่ายที่ยังไม่อนุมัติมีอะไรบ้าง", "use_rag": useRAG,
		}, cookie)
		_, _, _ = readChatStream(t, res)
		mu.Lock()
		got := offered
		mu.Unlock()
		for _, want := range []string{"list_expenses", "list_invoices", "list_inventory_products", "search_knowledge_rag"} {
			if !slices.Contains(got, want) {
				t.Errorf("use_rag=%v: %s not offered; offered %v", useRAG, want, got)
			}
		}
	}
}

// Item 144 miss "images" (img-06): the typed question plus a photo's reading found nothing up front, so meta.rag_hits
// was empty, and the article the model then found with search_knowledge_rag reached the reply without any hit the
// client could show as its source. The done event must list the knowledge hits the turn's tools read.
func TestChatDoneListsKnowledgeHitsFoundByTools(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu    sync.Mutex
		round int
	)
	stub := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-test"}]}`)
			return
		}
		mu.Lock()
		round++
		n := round
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"search_knowledge_rag","arguments":"{\"query\":\"ลาป่วย ใบรับรองแพทย์\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer stub.Close()
	env.AIProvider = "mlx"
	env.AIBaseURL = stub.URL

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model": "qwen3-test", "scope": "erp", "message": "รูปนี้ต้องทำอย่างไร", "use_rag": false,
	}, cookie)
	defer res.Body.Close()
	var done map[string]any
	dec := json.NewDecoder(res.Body)
	for {
		var ev map[string]any
		if dec.Decode(&ev) != nil {
			break
		}
		if ev["type"] == "done" {
			done = ev
		}
	}
	if done == nil {
		t.Fatal("no done event")
	}
	raw, _ := json.Marshal(done["rag_hits"])
	var hits []ragHit
	_ = json.Unmarshal(raw, &hits)
	for _, h := range hits {
		if h.SourceKind == kbSourceKind && h.SourceID == kbArticleID(2) {
			return
		}
	}
	t.Fatalf("done.rag_hits lacks the sick-leave article the tool found: %s", raw)
}

// Item 144 miss "pipeline-only documents": a document the Data Factory pipeline indexed reached the graph but the
// owner's search_data_factory tool only scanned session transcripts, returned "0 factory hits" and the turn ended
// empty. The tool must also return the indexed documents that match the query.
func TestDataFactoryToolFindsPipelineIndexedDocs(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu     sync.Mutex
		round  int
		second string
	)
	stub := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-test"}]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		round++
		n := round
		if n == 2 {
			second = string(body)
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"search_data_factory","arguments":"{\"query\":\"PipelineOnlyMarker\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer stub.Close()
	env.AIProvider = "mlx"
	env.AIBaseURL = stub.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if err := rt.dataFactory.UpsertMemoryNode(t.Context(), "doc:ops-901", "PipelineOnlyMarker", "PipelineOnlyMarker evacuation lift key is in cabinet K7", "PipelineOnlyMarker", nil, nil); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model": "qwen3-test", "scope": "erp", "message": "where is the lift key?", "use_rag": false,
	}, cookie)
	var summary string
	dec := json.NewDecoder(res.Body)
	for {
		var ev map[string]any
		if dec.Decode(&ev) != nil {
			break
		}
		if ev["type"] == "tool_result" && ev["name"] == "search_data_factory" {
			summary, _ = ev["summary"].(string)
		}
	}
	res.Body.Close()
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(second, "cabinet K7") {
		t.Fatalf("tool result %q did not give the model the indexed document; round 2 body: %.600s", summary, second)
	}
}
