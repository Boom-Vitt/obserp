package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// No record class reaches the chat reply, the search results or the model prompt for an asker
// whose own list route does not return that record (e.g. invoices for staff without finance).
// The expectation is read from the route itself, so the test names no grant. A record the route
// returns may still be withheld (logged as returns=true in_context=false).
func TestAIPrefetchFollowsListRoutesPostgres(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	env := tdb.env
	seed, err := os.ReadFile("testdata/ai_prefetch_routes.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var prompt string // every model request body for the current asker
	kbQuery := "zebrawood"
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"qwen3.5:9b-q4_K_M"}]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			prompt += string(body) // every message the model is sent
			mu.Unlock()
			// With tools offered and no tool result yet, call the read tools the test covers.
			if strings.Contains(string(body), `"tools"`) && !strings.Contains(string(body), `"role":"tool"`) {
				mu.Lock()
				q := kbQuery
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[`+
					`{"index":0,"id":"t0","type":"function","function":{"name":"search_knowledge_rag","arguments":"{\"query\":\"`+q+`\"}"}},`+
					`{"index":1,"id":"t1","type":"function","function":{"name":"list_invoices","arguments":"{}"}},`+
					`{"index":2,"id":"t2","type":"function","function":{"name":"list_expenses","arguments":"{}"}},`+
					`{"index":3,"id":"t3","type":"function","function":{"name":"list_inventory_products","arguments":"{}"}},`+
					`{"index":4,"id":"t4","type":"function","function":{"name":"get_erp_suite_overview","arguments":"{}"}},`+
					`{"index":5,"id":"t5","type":"function","function":{"name":"observe_sales_team","arguments":"{}"}},`+
					`{"index":6,"id":"t6","type":"function","function":{"name":"observe_crm_inbox","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
				return
			}
			if strings.Contains(string(body), `"stream":true`) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				return
			}
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer model.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = model.URL
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(99)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'pf%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(rt.server)
	defer server.Close()

	// Each class's seeded record: its id and the text only that record carries.
	records := map[string]struct {
		n    int
		mark string
	}{
		"client": {20, "clientmark"}, "deal": {21, "dealmark"}, "product": {22, "productmark"},
		"invoice": {23, "INV-PF-1"}, "quote": {24, "QT-PF-1"}, "purchase_order": {26, "PO-PF-1"}, "note": {27, "notemark"},
		"memory": {28, "memorymark"}, "ocr": {29, "ocrmark"}, "kb_article": {30, "kbmark"},
	}
	askers := []struct {
		role string
		n    int
	}{{"owner", 10}, {"hr", 11}, {"sales", 12}, {"warehouse", 13}, {"buyer", 14}, {"member", 15}}
	with, without := map[string]int{}, map[string]int{}
	for _, asker := range askers {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("pf%d@synthetic.invalid", asker.n), "password": password}, nil)
		readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != 200 || cookie == nil {
			t.Fatalf("login %s returned %d", asker.role, res.StatusCode)
		}
		get := func(method, path string, body any) (int, string) {
			t.Helper()
			res := doSameOriginReq(t, server.Client(), method, server.URL, path, body, cookie)
			return res.StatusCode, string(readAllClose(t, res))
		}
		if asker.role == "owner" {
			// The knowledge tool grounds only on articles over the ask route's support floor.
			for q, want := range map[string]bool{"zebrawood kbmark policy": true, "quarterly helicopter maintenance budget": false} {
				mu.Lock()
				prompt, kbQuery = "", q
				mu.Unlock()
				get("POST", "/api/v2/ai/chat", map[string]any{"message": q, "use_tools": true})
				mu.Lock()
				grounded := strings.Contains(prompt, "kb_ask")
				if grounded != want || (!want && !strings.Contains(prompt, kbNoSupportNotice)) {
					t.Errorf("knowledge tool %q: grounded=%v want %v", q, grounded, want)
				}
				kbQuery = "zebrawood"
				mu.Unlock()
			}
		}
		mu.Lock()
		prompt = ""
		mu.Unlock()
		status, chat := get("POST", "/api/v2/ai/chat", map[string]any{"message": "zebrawood", "use_tools": false})
		_, toolChat := get("POST", "/api/v2/ai/chat", map[string]any{"message": "zebrawood", "use_tools": true})
		chat += toolChat
		if status != 200 {
			// An asker who may not open the assistant gets no pre-fetch at all.
			t.Logf("%s: chat refused with %d: %.300s", asker.role, status, chat)
			continue
		}
		_, search := get("GET", "/api/v2/ai/rag/search?q=zebrawood", nil)
		mu.Lock()
		seen := chat + search + prompt
		mu.Unlock()
		// Finance tools refuse in Thai with no rows for an asker without finance; lots look 90 days ahead.
		_, finance := get("GET", "/api/v2/finance/invoices", nil)
		if refused := strings.Contains(prompt, financeToolRefusal); refused == strings.Contains(finance, "INV-PF-1") {
			t.Errorf("%s: finance tool refusal=%v but the invoice route returns the invoice=%v", asker.role, refused, !refused)
		}
		// No tool shows the invoice total to an asker the invoice route refuses.
		if !strings.Contains(finance, "INV-PF-1") {
			for _, n := range []string{"987654321", "9876543.21", "9,876,543.21", "9876543"} {
				if strings.Contains(prompt+chat, n) {
					t.Errorf("%s: finance total %s reached the assistant without finance access", asker.role, n)
				}
			}
		}
		// Stock through the assistant follows the asker's stock route.
		if st, _ := get("GET", "/api/v2/ops/inventory", nil); st != 200 && strings.Contains(prompt+chat, "LOT-PF-60D") {
			t.Errorf("%s: near-expiry lot reached the assistant though the inventory route returns %d", asker.role, st)
		}
		if strings.Contains(prompt, "LOT-PF-200D") {
			t.Errorf("%s: a lot 200 days out is listed as near expiry", asker.role)
		}
		if asker.role == "owner" && !strings.Contains(prompt, `kb_ask`) {
			t.Errorf("owner: search_knowledge_rag did not use the KB ask retrieval")
		}
		if asker.role == "owner" && !strings.Contains(prompt, "LOT-PF-60D") {
			t.Errorf("owner: the lot expiring in 60 days is not in near_expiry_lots")
		}
		for class, rec := range records {
			id := fmt.Sprintf("c0990000-0000-4000-8000-%012d", rec.n)
			route := prefetchTestRoutes[class]
			if class == "kb_article" {
				route += id // the article route is per record
			}
			status, list := get("GET", route, nil)
			routeReturns := status == 200 && strings.Contains(list, id)
			if class == "product" && !routeReturns {
				// A stock row names its product, so the inventory route also hands the product's name to a stock reader.
				st, inv := get("GET", "/api/v2/ops/inventory", nil)
				routeReturns = st == 200 && strings.Contains(inv, rec.mark)
			}
			got := strings.Contains(seen, rec.mark) || (class == "invoice" && strings.Contains(seen, "invoicemark"))
			if got && !routeReturns {
				t.Errorf("%s, %s: leaked into the chat, but the list route does not return it (status %d)", asker.role, class, status)
			}
			if routeReturns {
				with[class]++
			} else {
				without[class]++
			}
			t.Logf("%-9s %-14s route=%d returns=%-5v in_context=%v", asker.role, class, status, routeReturns, strings.Contains(seen, rec.mark))
		}
	}
	for class := range records {
		// Ordinary staff keep their notes; every other class must have been proven both ways.
		if with[class] == 0 || (without[class] == 0 && class != "note") {
			t.Errorf("%s: %d askers with access and %d without; the test needs both", class, with[class], without[class])
		}
	}
}

// The list route that decides each record class for the asker.
var prefetchTestRoutes = map[string]string{
	"client": "/api/v2/commercial/clients", "deal": "/api/v2/commercial/deals",
	"invoice": "/api/v2/finance/invoices", "quote": "/api/v2/finance/quotes",
	"purchase_order": "/api/v2/finance/purchases", "product": "/api/v2/ops/products",
	"note": "/api/v2/workspace/notes", "memory": "/api/v2/ai/memories", "ocr": "/api/v2/ai/ocr/history",
	"kb_article": "/api/v2/kb/articles/",
}
