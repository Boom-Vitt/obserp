package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// kbConceptVector is a stub embedder with two concepts: annual leave (Thai or English wording) and
// everything else, so a question sharing no word with the leave article still lands next to it.
func kbConceptVector(text string) []float32 {
	v := make([]float32, 32)
	lower := strings.ToLower(text)
	if strings.Contains(lower, "annual leave") || strings.Contains(text, "พักร้อน") || strings.Contains(text, "เที่ยว") {
		v[0] = 1
	} else {
		v[1], v[2] = 1, float32(len(text)%7)/10
	}
	return v
}

func TestD2BKBBackfillOnBundledPostgres(t *testing.T) {
	if os.Getenv("OBSERP_PG_BIN") == "" || os.Getenv("OBSERP_NATIVE_TEST_BUNDLE") == "" {
		t.Skip("requires bundled PostgreSQL")
	}
	tdb := useTestDatabase(t)
	ctx := t.Context()
	admin, err := pgxpool.New(ctx, tdb.adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	app, err := pgxpool.New(ctx, tdb.appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Equal timestamps, ordered by id. More than the selector's 64-row cap
	// precede the clean tail, including a refusal only visible to the UUID reading.
	org := uuid.NewString()
	exec(`insert into public.organizations(id, name, slug) values ($1, 'KB backfill', 'kb-backfill')`, org)
	exec(`insert into public.kb_articles(id, org_id, title, body, status)
		select ('cab00000-0000-4000-8000-' || lpad(i::text,12,'0'))::uuid, $1, 'Policy ' || i,
			case when i <= 64 then 'ลาป่วย AN 651187' when i = 65 then $2 else 'ขั้นตอนการลาป่วย' end, 'published'
		from generate_series(1,82) i`, org, d2bUUIDAdmission)
	// Distinct chunk IDs preserve the ordering and catch writes keyed by article ID.
	exec(`insert into public.knowledge_chunks(id, org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
		select ('d' || substr(a.id::text, 2))::uuid, a.org_id, 'kb_article', a.id,
			encode(sha256(convert_to(s.body,'UTF8')),'hex'), 0, 0, char_length(s.body)
		from public.kb_articles a cross join lateral private.knowledge_source('kb_article', a.id) s where a.org_id = $1`, org)

	env := testEnv()
	calls := kbStubEmbedder(t, env, func(_ context.Context, texts []string) bool {
		for _, text := range texts {
			if !strings.HasSuffix(text, "ขั้นตอนการลาป่วย") || !strings.HasPrefix(text, "[kb_article · ") {
				t.Error("expected only clean contextual KB texts")
			}
		}
		return true
	})
	rt := &daemonRuntime{appPool: app}
	backend := localAIBackend{Protocol: "openai", Origin: env.AIBaseURL}
	for _, label := range []string{"stub", "replacement"} {
		for _, want := range []int{16, 1, 0} {
			if got := rt.kbBackfillEmbeddings(ctx, org, backend, "stub", label, 16); got != want {
				t.Fatalf("%s wrote %d vectors, want %d", label, got, want)
			}
		}
		var clean, refused int
		if err := admin.QueryRow(ctx, `select
			count(*) filter (where content like '%ขั้นตอนการลาป่วย' and embedding_model = $2 and embedding is not null),
			count(*) filter (where content like '%651187%' and embedding_model is null and embedding is null)
			from public.knowledge_chunks where org_id = $1`, org, label).Scan(&clean, &refused); err != nil {
			t.Fatal(err)
		}
		if clean != 17 || refused != 65 {
			t.Fatalf("%s: %d clean vectors, %d refused rows left alone", label, clean, refused)
		}
	}
	if calls.Load() != 4 {
		t.Fatalf("expected only two batches per model, got %d calls", calls.Load())
	}
	var sameAccess bool
	if err := admin.QueryRow(ctx, `select bool_and(
		has_function_privilege(rolname, 'public.kb_chunks_to_embed(uuid,text,integer,integer)', 'EXECUTE') =
		has_function_privilege(rolname, 'public.kb_chunks_to_embed(uuid,text,integer)', 'EXECUTE'))
		from pg_roles`).Scan(&sameAccess); err != nil || !sameAccess {
		t.Fatalf("paged KB selector must keep the original privileges: %v", err)
	}
}

// TestKBAskVectorLegOnBundledPostgres: kb ask on the migrated schema sends a query vector when a local
// embedder answers, backfills KB chunks indexed before it ran (as kb_indexer), cites an article that
// shares no word with the question, and keeps answering from text alone when pgvector or the embedder
// is missing.
func TestKBAskVectorLegOnBundledPostgres(t *testing.T) {
	t.Parallel()
	env := testEnv()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if os.Getenv("OBSERP_PG_BIN") == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to run the KB vector proof")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	var embedOn atomic.Bool
	var embedCalls atomic.Int64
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
			embedCalls.Add(1)
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			vecs := make([][]float32, len(req.Input))
			for i, text := range req.Input {
				vecs[i] = kbConceptVector(text)
			}
			writeOpenAIEmbeddings(w, vecs)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL
	tdb := useTestDatabase(t)
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	admin, err := pgxpool.New(ctx, tdb.adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.100s: %v", sql, err)
		}
	}
	exec(`UPDATE private.authentication_policy SET totp_required = false WHERE singleton`)
	var vectorExt bool
	_ = admin.QueryRow(ctx, `select exists (select 1 from pg_extension where extname = 'vector')`).Scan(&vectorExt)

	org, member := uuid.NewString(), uuid.NewString()
	password := "KB-Vector-Sovereign-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'KB Vector', $2)`, org, "kb-vector-"+org[:8])
	exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
		VALUES ($1::uuid, 'member@kb-vector.test', $2, now(), '{"segment":"business"}'::jsonb)`, member, hash)
	exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, org, member)
	leave, cash := uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO public.kb_articles (id, org_id, title, category, body, status) VALUES
		($1::uuid, $3::uuid, 'Annual leave policy', 'HR', 'Annual leave: every employee receives twelve paid days off per calendar year. Book them with your manager two weeks ahead.', 'published'),
		($2::uuid, $3::uuid, 'Petty cash procedure', 'Finance', 'Petty cash claims need the original receipt and a manager signature before the end of the month.', 'published')`, leave, cash, org)
	chunks := func(where string) (n int) {
		t.Helper()
		if err := admin.QueryRow(ctx, `select count(*) from public.knowledge_chunks where org_id = $1::uuid and source_kind = 'kb_article' and `+where, org).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{Env: env, CookieMasterKey: testDaemonKey(74)}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 60 * time.Second}
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": "member@kb-vector.test", "password": password}, nil)
	body := readAllClose(t, res)
	cookie := findSessionCookie(res, rt.vault.Name())
	if res.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("login: %d %s", res.StatusCode, body)
	}
	// Thai, "I want to travel abroad: how many days off can I take?" No word is shared with the article.
	const synonym = "อยากไปเที่ยวต่างประเทศ หยุดได้กี่วัน"
	const keyword = "petty cash receipt"

	// 1. No embedder: the articles are indexed without vectors and only the keyword question is answered.
	if r := kbAsk(t, ts, client, cookie, keyword, ""); r.Refused || !kbCites(r, cash) {
		t.Fatalf("keyword question without an embedder: %+v", r)
	}
	if total, bare := chunks("true"), chunks("embedding is null"); total < 2 || bare != total {
		t.Fatalf("chunks without an embedder: total=%d without vector=%d", total, bare)
	}
	if r := kbAsk(t, ts, client, cookie, synonym, ""); !r.Refused {
		t.Fatalf("synonym question answered without vectors: %+v", r)
	}

	// 2. The embedder comes up: the ask backfills the vectors (as kb_indexer) and the vector leg cites
	// the article; with no pgvector it still answers the keyword question and refuses the synonym.
	embedOn.Store(true)
	r := kbAsk(t, ts, client, cookie, synonym, "")
	if bare := chunks("embedding is null"); bare != 0 {
		t.Fatalf("backfill left %d KB chunks without a vector", bare)
	}
	if chunks("embedding_model = 'stub-embed:latest'") != chunks("true") || embedCalls.Load() == 0 {
		t.Fatal("KB chunks were not embedded with the current embedder")
	}
	if vectorExt {
		if r.Refused || len(r.Citations) == 0 || r.Citations[0].ArticleID != leave {
			t.Fatalf("vector leg did not cite the leave article: %+v", r)
		}
		// The agent's search_knowledge_rag tool keeps the vector-supported article (fused vector
		// passages carry no lexical coverage). Off-topic refusal is pinned in the prefetch test.
		orig := rt.actorResolver
		var actx context.Context
		var actor erpwire.Actor
		rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
			c, a, err := orig(r)
			if err == nil {
				actx, actor = context.WithoutCancel(c), a
			}
			return c, a, err
		}
		kbAsk(t, ts, client, cookie, "ping", "")
		rt.actorResolver = orig
		tool := rt.mergeKBAskHits(actx, actor, synonym, 4, ragSearchResult{})
		if len(tool.Hits) == 0 || tool.Hits[0].SourceID != leave || tool.Hits[0].MatchKind != "kb_ask" {
			t.Fatalf("KB tool dropped the vector-supported leave article: %+v", tool)
		}
	} else if !r.Refused {
		t.Fatalf("without pgvector the synonym question must stay refused: %+v", r)
	}

	// 3. pgvector removed (an older bundle): the same asks answer from text alone, without an error.
	exec(`drop extension if exists vector`)
	if r := kbAsk(t, ts, client, cookie, synonym, ""); !r.Refused {
		t.Fatalf("synonym answered without pgvector: %+v", r)
	}
	if r := kbAsk(t, ts, client, cookie, keyword, ""); r.Refused || !kbCites(r, cash) {
		t.Fatalf("keyword question without pgvector: %+v", r)
	}
	// 4. The embedder goes away: still no error.
	embedOn.Store(false)
	if r := kbAsk(t, ts, client, cookie, keyword, ""); r.Refused || !kbCites(r, cash) {
		t.Fatalf("keyword question after the embedder left: %+v", r)
	}
}
