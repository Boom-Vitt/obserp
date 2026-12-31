package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Stub embedder: a leave-policy concept and everything else, so a Thai question about annual
// leave and an English article sharing no word land on the same vector.
func stubConceptVector(text string) []float32 {
	v := make([]float32, 32)
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "annual leave") || strings.Contains(text, "พักร้อน"):
		v[0] = 1
	case strings.Contains(lower, "petty cash"):
		v[1] = 1
	default:
		v[2] = 1
	}
	return v
}

// The vector leg on the bundled PostgreSQL: pgvector loads, chunks indexed without vectors are
// backfilled, a question with no shared keyword is answered by the vector leg and cited, and a
// profile migrated before pgvector shipped keeps its real[] embeddings and gains the leg.
func TestPGKnowledgeVectorLegOnBundledPostgres(t *testing.T) {
	env := testEnv()
	pgBin := os.Getenv("OBSERP_PG_BIN")
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if pgBin == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to test the vector leg on migrated PostgreSQL")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(layout.Postgres)), "share", "extension", "vector.control")); err != nil {
		t.Skipf("bundle %q has no pgvector: %v", bundleDir, err)
	}

	var embedOn atomic.Bool
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			models := []string{"qwen3.5:4b-q4_K_M"}
			if embedOn.Load() {
				models = append(models, "stub-embed:latest")
			}
			writeOpenAIModels(w, models...)
		case "/v1/embeddings":
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			vecs := make([][]float32, len(req.Input))
			for i, text := range req.Input {
				vecs[i] = stubConceptVector(text)
			}
			writeOpenAIEmbeddings(w, vecs)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL

	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_PG_PORT", port)
	env.PublicOrigin = "https://desktop-fixture.example.ts.net:3443"
	env.AllowSignup = "1"
	env.MFAOptional = "1"

	base, err := os.MkdirTemp("", "obserp-vector-")
	if err != nil {
		t.Fatal(err)
	}
	pgData := filepath.Join(base, "pg")
	if err := os.MkdirAll(pgData, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = bundle.StopPostgres(layout, pgData)
		_ = os.RemoveAll(base)
		_ = os.RemoveAll(pgData + ".secrets")
	})

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if err := bundle.EnsurePostgres(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsurePostgres: %v", err)
	}
	if err := bundle.EnsureSlimDatabase(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsureSlimDatabase: %v", err)
	}
	adminPw, err := os.ReadFile(filepath.Join(pgData+".secrets", "admin.password"))
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.New(ctx, fmt.Sprintf("postgresql://boombignose:%s@127.0.0.1:%s/boombignose?sslmode=disable", strings.TrimSpace(string(adminPw)), port))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `update private.authentication_policy set totp_required = false where singleton`); err != nil {
		t.Fatal(err)
	}
	var extVersion string
	if err := admin.QueryRow(ctx, `select extversion from pg_extension where extname = 'vector'`).Scan(&extVersion); err != nil || extVersion != "0.8.7" {
		t.Fatalf("pgvector on a fresh profile: version=%q err=%v", extVersion, err)
	}

	rt, err := buildDaemon(ctx, daemonConfig{Env: env, DataDir: pgData, CookieMasterKey: testDaemonKey(37)}, "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 60 * time.Second}

	signup := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email": "vector-owner@bangkok.test", "password": "Vector-Owner-Sovereign-2026!", "org_name": "Vector HQ", "segment": "business",
	}, nil)
	signupBody := readAllClose(t, signup)
	var owner struct {
		OrgID string `json:"org_id"`
	}
	if signup.StatusCode != http.StatusCreated || json.Unmarshal(signupBody, &owner) != nil || owner.OrgID == "" || len(signup.Cookies()) == 0 {
		t.Fatalf("signup: %d %s", signup.StatusCode, signupBody)
	}
	cookie := signup.Cookies()[0]

	var leaveID string
	if err := admin.QueryRow(ctx, `with u as (select id from auth.users where email = 'vector-owner@bangkok.test'),
		ins as (insert into public.knowledge_notes(org_id, slug, title, body, author_id, updated_by)
			select $1, s.slug, s.title, s.body, u.id, u.id from u, (values
				('leave-policy', 'Annual leave policy', 'Annual leave: every employee receives twelve paid days off per calendar year. Book them with your manager two weeks ahead.'),
				('petty-cash', 'Petty cash procedure', 'Petty cash claims need the original receipt and a manager signature before the end of the month.')) s(slug, title, body)
			returning id, slug)
		select id::text from ins where slug = 'leave-policy'`, owner.OrgID).Scan(&leaveID); err != nil {
		t.Fatalf("seed notes: %v", err)
	}

	countChunks := func(where string) int {
		t.Helper()
		var n int
		if err := admin.QueryRow(ctx, `select count(*) from public.knowledge_chunks where org_id = $1 and `+where, owner.OrgID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	search := func(query string) ragSearchResult {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{"query": query, "auto_index": true}, cookie)
		raw := readAllClose(t, res)
		var out ragSearchResult
		if res.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("search %q: %d %s", query, res.StatusCode, raw)
		}
		return out
	}
	// Thai: "How many vacation days can I take?" It shares no term with the English article.
	const question = "ลาพักร้อนได้กี่วัน"
	cited := func(r ragSearchResult) bool {
		return len(r.Hits) > 0 && r.Hits[0].SourceID == leaveID && strings.Contains(r.Hits[0].MatchKind, "vector") &&
			slices.ContainsFunc(r.Citations, func(c ragCitation) bool { return strings.HasPrefix(c.CitationID, "note:"+leaveID) })
	}

	// 1. Indexed while no embedder runs: the chunks have no vector, and the question finds nothing.
	idx := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/rag/index", map[string]any{"limit": 10}, cookie)
	if raw := readAllClose(t, idx); idx.StatusCode != http.StatusOK {
		t.Fatalf("index: %d %s", idx.StatusCode, raw)
	}
	if total, bare := countChunks("true"), countChunks("embedding is null"); total < 2 || bare != total {
		t.Fatalf("chunks without an embedder: total=%d without vector=%d", total, bare)
	}
	if r := search(question); r.VectorActive || slices.ContainsFunc(r.Hits, func(h ragHit) bool { return h.SourceID == leaveID }) {
		t.Fatalf("lexical-only search must not find the article: %+v", r.Hits)
	}

	// 2. The embedder comes up: the search backfills the vectors and the vector leg answers.
	embedOn.Store(true)
	r := search(question)
	if !r.PGVectorExt || !r.VectorActive || !r.QueryEmbedded || !cited(r) {
		t.Fatalf("vector leg: pgvector=%v active=%v embedded=%v hits=%+v citations=%+v", r.PGVectorExt, r.VectorActive, r.QueryEmbedded, r.Hits, r.Citations)
	}
	if bare := countChunks("embedding is null"); bare != 0 {
		t.Fatalf("backfill left %d chunks without a vector", bare)
	}
	embedded := countChunks("embedding_model = 'stub-embed:latest'")

	// Retrieval latency through the daemon (query embedding, both SQL legs, fusion).
	var took []time.Duration
	for range 20 {
		start := time.Now()
		if !cited(search(question)) {
			t.Fatal("repeat search lost the article")
		}
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	t.Logf("vector retrieval over %d chunks: p50=%v p95=%v", embedded, took[len(took)/2], took[len(took)*95/100])

	// 3. A profile migrated before pgvector shipped: no extension, real[] embeddings stored. Search
	// degrades to text without an error, and the upgrade migration restores the leg with every
	// stored embedding intact.
	if _, err := admin.Exec(ctx, `drop extension vector; delete from public.erp_schema_migrations where filename = '20261231000300_knowledge_vector.sql'`); err != nil {
		t.Fatal(err)
	}
	if r := search(question); r.PGVectorExt || r.VectorActive {
		t.Fatalf("without pgvector: pgvector=%v active=%v", r.PGVectorExt, r.VectorActive)
	}
	if err := bundle.EnsureSlimDatabase(ctx, layout, pgData); err != nil {
		t.Fatalf("upgrade migrations: %v", err)
	}
	if r := search(question); !r.PGVectorExt || !cited(r) {
		t.Fatalf("after upgrade: pgvector=%v hits=%+v", r.PGVectorExt, r.Hits)
	}
	if after := countChunks("embedding_model = 'stub-embed:latest'"); after != embedded {
		t.Fatalf("upgrade changed stored embeddings: before=%d after=%d", embedded, after)
	}
}
