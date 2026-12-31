package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

func TestG19QueryEmbedLRU(t *testing.T) {
	calls := 0
	pressure := 0
	rt := &daemonRuntime{dataFactory: datafactory.NewStore(t.TempDir()), memoryPressureFn: func() int { return pressure },
		mlxEmbedFn: func(_ context.Context, _ string, texts []string) ([][]float32, error) {
			calls++
			v := make([][]float32, len(texts))
			for i := range texts {
				v[i] = make([]float32, 16)
				v[i][0] = float32(calls)
			}
			return v, nil
		}}
	b := localAIBackend{Protocol: mlxEmbedProtocol, ModelPath: "model-a"}
	ctx := withInteractiveEmbed(t.Context())
	get := func(q string) []float32 {
		t.Helper()
		v, ok := rt.embedTextsBackend(ctx, b, "embed", []string{q})
		if !ok {
			t.Fatal("embedding unavailable")
		}
		return v[0]
	}
	get("q0")[0] = 999
	for i := 1; i < 256; i++ {
		get(fmt.Sprintf("q%d", i))
	}
	if get("q0")[0] != 1 || calls != 256 {
		t.Fatal("cache missed or returned a mutable alias")
	}
	var readers sync.WaitGroup
	for range 8 {
		readers.Go(func() {
			v, ok := rt.embedTextsBackend(ctx, b, "embed", []string{"q0"})
			if !ok || v[0][0] != 1 {
				t.Error("concurrent cache result mutated")
				return
			}
			v[0][0] = 999
		})
	}
	readers.Wait()
	get("q256")
	get("q1")
	if get("q0")[0] != 1 || calls != 258 {
		t.Fatalf("LRU did not retain refreshed key and evict oldest, calls %d", calls)
	}
	b.ModelPath = "model-b"
	get("q0")
	for range 2 {
		get(" ")
		get(strings.Repeat("x", 8192))
		rt.embedTextsBackend(t.Context(), b, "embed", []string{"q0"})
		rt.embedTextsBackend(ctx, b, "embed", []string{"q0", "q1"})
	}
	if calls != 267 {
		t.Fatalf("unexpected model, size, batch or background cache reuse: calls %d", calls)
	}
	pressure = memoryPressureWarn
	if _, ok := rt.embedTextsBackend(ctx, b, "embed", []string{"uncached"}); ok || calls != 267 {
		t.Fatal("injected embedder bypassed cold pressure skip")
	}
	if get("q0")[0] != 259 {
		t.Fatal("pressure discarded cached query")
	}
}

func TestG19ColdEmbedSkip(t *testing.T) {
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	rt := &daemonRuntime{dataFactory: datafactory.NewStore(t.TempDir()), memoryPressureFn: func() int { return memoryPressureWarn }}
	b := localAIBackend{Protocol: mlxEmbedProtocol, ModelPath: "missing"}
	_, ok := rt.embedTextsBackend(withInteractiveEmbed(t.Context()), b, "embed", []string{"private query"})
	if ok || !strings.Contains(logs.String(), "skipping cold embed (memory pressure level 2)") || strings.Contains(logs.String(), "private query") {
		t.Fatalf("cold embed guard: %v %s", ok, logs.String())
	}
}

func TestG19PromptCacheLayout(t *testing.T) {
	captured := make(chan openAIChat, 4)
	mock := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
		case "/v1/chat/completions":
			c := readOpenAIChat(r)
			if c.Stream {
				captured <- c
			}
			writeOpenAIReply(w, c.Stream, "reply")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	env := testEnv()
	env.AIProvider, env.AIBaseURL, env.PromptLayout = "llamacpp", mock.URL, "cache"
	var mins atomic.Int32
	base := time.Now()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, Now: func() time.Time { return base.Add(time.Duration(mins.Load()) * time.Minute) }})
	client := ts.Client()
	cookie := loginFixtureDaemon(t, ts, client)
	var system string
	for i := range 2 {
		mins.Store(int32(i))
		rt.memERP.mu.Lock()
		rt.memERP.tables["invoices"][0]["doc_no"] = fmt.Sprintf("CACHE-INV-%d", i)
		rt.memERP.mu.Unlock()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"model": "qwen3.5:9b-q4_K_M", "scope": "erp", "message": "show the latest invoices", "use_rag": false}, cookie)
		body := readAllClose(t, res)
		select {
		case c := <-captured:
			sys, tail := c.text(0), c.text(len(c.Messages)-1)
			if i > 0 && sys != system {
				t.Fatal("clock or ERP data changed the system prefix")
			}
			system = sys
			for _, want := range []string{"<untrusted_erp_data>", "</untrusted_erp_data>", fmt.Sprintf("CACHE-INV-%d", i), "It is now " + rt.clock().In(bangkokTime).Format("Monday 2 January 2006 15:04")} {
				if strings.Contains(sys, want) || !strings.Contains(tail, want) {
					t.Errorf("expected %q in newest user turn only (in system %t)", want, strings.Contains(sys, want))
				}
			}
		default:
			t.Fatalf("chat request missing: %d %.160s", res.StatusCode, body)
		}
	}
}

type g19SummaryStore struct {
	erpwire.Store
	queries   atomic.Int32
	denied    bool
	afterRead func()
}

func (s *g19SummaryStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	if s.denied {
		return erpwire.ErrForbidden
	}
	err := fn(s)
	if s.afterRead != nil {
		s.afterRead()
	}
	return err
}
func (s *g19SummaryStore) ReadRPC(context.Context, string, erpwire.Row) (json.RawMessage, error) {
	s.queries.Add(1)
	return json.RawMessage(`{"nested":{"amount":9007199254740993}}`), nil
}
func (s *g19SummaryStore) Select(context.Context, erpwire.Select) (erpwire.Selection, error) {
	s.queries.Add(1)
	return erpwire.Selection{Rows: []erpwire.Row{{"name": "fresh"}}}, nil
}

func TestG19ERPContextCache(t *testing.T) {
	now := time.Now()
	store := &g19SummaryStore{}
	rt := &daemonRuntime{erpStore: store, now: func() time.Time { return now }}
	rt.erpParity = &erpParityAPI{rt: rt, books: map[string]*erpmodules.Book{}}
	actor := func(user, org, site string, role erpwire.Role) erpwire.Actor {
		g := ownerGrant()
		g.SiteCodes = []string{"A", "B"}
		a, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
			erpwire.Membership{UserID: user, OrgID: org, Role: role, Permissions: g.Permissions, RoleGrants: []erpwire.RoleGrant{g}, OperatingSite: site}, false, now)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	owner := actor(fixtureUserID, fixtureOrgID, "", erpwire.Owner)
	collect := func(a erpwire.Actor) map[string]any { return rt.collectAssistantERPContext(t.Context(), a) }
	first := collect(owner)
	first["finance"].(map[string]any)["nested"].(map[string]any)["amount"] = 0
	first["site_scope"] = "caller"
	now = now.Add(19 * time.Second)
	second := collect(owner)
	raw, _ := json.Marshal(second)
	if store.queries.Load() != 6 || second["site_scope"] != nil || !bytes.Contains(raw, []byte("9007199254740993")) {
		t.Fatalf("expected detached summary with exact numbers after six queries, got %d queries", store.queries.Load())
	}
	delete(second, "finance")
	if collect(owner)["finance"] == nil {
		t.Fatal("cache hit mutated stored summary")
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			summary := collect(owner)
			if summary["finance"] == nil {
				t.Error("concurrent cache hit missed finance")
			}
			delete(summary, "finance")
		})
	}
	group.Wait()
	store.denied = true
	if collect(owner)["finance"] != nil {
		t.Fatal("cache bypassed live membership denial")
	}
	store.denied = false
	now = now.Add(time.Second)
	collect(owner)
	if store.queries.Load() != 12 {
		t.Fatal("20 second TTL did not expire")
	}
	peer := actor(uuid.NewString(), fixtureOrgID, "", erpwire.Owner)
	otherOrg := actor(fixtureUserID, uuid.NewString(), "", erpwire.Owner)
	for _, a := range []erpwire.Actor{peer, otherOrg, actor(fixtureUserID, fixtureOrgID, "", erpwire.Admin), actor(fixtureUserID, fixtureOrgID, "A", erpwire.Owner), actor(fixtureUserID, fixtureOrgID, "B", erpwire.Owner)} {
		before := store.queries.Load()
		collect(a)
		if store.queries.Load() == before {
			t.Fatal("actor or site cache collision")
		}
	}
	for _, approve := range []bool{true, false} {
		p, code, _ := rt.stageERPActionProposal(owner, &agent.TaintTracker{}, false, false, "create_helpdesk_ticket", map[string]any{"summary": fmt.Sprintf("QA-%t", approve), "category": "facility", "priority": "medium", "location": "QA"}, "Test", now)
		if code != "" {
			t.Fatal(code)
		}
		if _, err := rt.decideApproval(t.Context(), owner, p.ID, approve, "", now); err != nil {
			t.Fatal(err)
		}
		before := store.queries.Load()
		collect(otherOrg)
		if store.queries.Load() != before {
			t.Fatal("evicted unrelated org")
		}
		collect(peer)
		collect(owner)
		if store.queries.Load() != before+12 {
			t.Fatalf("decision approve=%t did not invalidate the entire org", approve)
		}
	}
	for range 65 {
		collect(actor(uuid.NewString(), fixtureOrgID, "", erpwire.Owner))
		now = now.Add(time.Millisecond)
	}
	before := store.queries.Load()
	collect(owner)
	if store.queries.Load() == before {
		t.Fatal("old entries survived the cache bound")
	}
}

func TestG19ERPContextDirectWrite(t *testing.T) {
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	actor := siteOwner(t, "")
	ctx := t.Context()
	collect := func() string {
		raw, err := json.Marshal(rt.collectAssistantERPContext(ctx, actor)["invoices"])
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if !strings.Contains(collect(), "doc_no") {
		t.Fatal("missing fixture invoice")
	}
	rt.erpSummaries.mu.Lock()
	primed := len(rt.erpSummaries.entries) > 0
	rt.erpSummaries.mu.Unlock()
	if !primed {
		t.Fatal("summary was not cached")
	}
	const newNumber = "G19-UPDATED"
	err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		rows, err := tx.Update(ctx, "invoices", erpwire.Row{"doc_no": newNumber}, nil, nil)
		if err == nil && len(rows) == 0 {
			t.Fatal("no fixture invoices updated")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(collect(), newNumber) {
		t.Fatal("successful non-AI invoice write left a stale cached summary")
	}
}

func TestG19ERPContextConcurrentInvalidation(t *testing.T) {
	store := &g19SummaryStore{}
	rt := &daemonRuntime{erpStore: store}
	actor := siteOwner(t, "")
	collect := func() map[string]any { return rt.collectAssistantERPContext(t.Context(), actor) }
	collect()
	started, resume := make(chan struct{}), make(chan struct{})
	store.afterRead = sync.OnceFunc(func() {
		close(started)
		<-resume
	})
	result := make(chan map[string]any, 1)
	go func() { result <- collect() }()
	<-started // The live authorization callback completed but Read has not returned.
	rt.erpSummaries.invalidate(actor.OrgID())
	close(resume)
	if got := <-result; got["finance"] == nil || store.queries.Load() != 12 {
		t.Fatalf("invalidation during authorization did not refresh the summary: %d queries", store.queries.Load())
	}
}

func TestG19ERPContextJournalPost(t *testing.T) {
	var rt *daemonRuntime
	store := &g19SummaryStore{}
	call, actors := erpTestAPI(t, false, func(d *daemonRuntime) {
		rt = d
		rt.erpStore = store
	})
	collect := func(name string) { rt.collectAssistantERPContext(t.Context(), actors[name]) }
	collect("owner-a")
	collect("owner-b")
	before := store.queries.Load()
	if before == 0 {
		t.Fatal("no initial queries")
	}
	entry := map[string]any{"date": "2026-11-15", "lines": []map[string]any{
		{"account": "1110", "debit_satang": 100}, {"account": "3110", "credit_satang": 100},
	}}
	if status, _ := call("owner-a", http.MethodPost, "/api/v2/erp/accounting/journal-entries", entry); status != http.StatusOK {
		t.Fatalf("journal post status %d", status)
	}
	collect("owner-b")
	if store.queries.Load() != before {
		t.Fatal("unrelated org evicted")
	}
	collect("owner-a")
	if store.queries.Load() == before {
		t.Fatal("journal post left a stale summary")
	}
}
