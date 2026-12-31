package main

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// kbBenchVector is a deterministic unit vector per text: no meaning, only the cost of the vector leg.
func kbBenchVector(text string, dims int) []float32 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(text))
	seed := h.Sum64()
	v := make([]float32, dims)
	var norm float64
	for i := range v {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		x := float64(int64(seed%2001)-1000) / 1000
		v[i] = float32(x)
		norm += x * x
	}
	for i := range v {
		v[i] = float32(float64(v[i]) / math.Sqrt(norm))
	}
	return v
}

// kbBenchEmbedder serves /api/tags and /api/embed with kbBenchVector unless a real embedder is configured.
func kbBenchEmbedder(t *testing.T, env *daemonEnv, dims int) string {
	t.Helper()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "bench-embed:latest")
		case "/v1/embeddings":
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			vecs := make([][]float32, len(req.Input))
			for i, text := range req.Input {
				vecs[i] = kbBenchVector(text, dims)
			}
			writeOpenAIEmbeddings(w, vecs)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mock.Close)
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL
	return "bench-embed:latest"
}

func kbPercentiles(d []time.Duration) (time.Duration, time.Duration) {
	s := slices.Clone(d)
	slices.Sort(s)
	return s[len(s)/2], s[(len(s)*95)/100]
}

// TestKBSearchAtScaleOnBundledPostgres times knowledge retrieval for a general member over 1,000
// published KB articles (one chunk each, with a 2,560-dimension vector), a fifth of them for one role
// and a tenth confidential, and checks the member retrieves exactly the articles kb_articles_read lets
// them read. OBSERP_KB_BENCH=1 runs it; OBSERP_KB_BENCH_MAX_MS fails it when search p50 is slower.
func TestKBSearchAtScaleOnBundledPostgres(t *testing.T) {
	env := testEnv()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if os.Getenv("OBSERP_PG_BIN") == "" || bundleDir == "" || os.Getenv("OBSERP_KB_BENCH") != "1" {
		t.Skip("set OBSERP_PG_BIN, OBSERP_NATIVE_TEST_BUNDLE and OBSERP_KB_BENCH=1 to time KB search at scale")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	const articles, dims = 1000, 2560
	model := kbBenchEmbedder(t, env, dims)
	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_PG_PORT", port)
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"

	base, err := os.MkdirTemp("", "obserp-kb-bench-")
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
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.120s: %v", sql, err)
		}
	}
	exec(`UPDATE private.authentication_policy SET totp_required = false WHERE singleton`)
	var vectorExt bool
	_ = admin.QueryRow(ctx, `select exists (select 1 from pg_extension where extname = 'vector')`).Scan(&vectorExt)

	org := fixtureOrgID
	password := "KB-Bench-Sovereign-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'KB Bench', 'kb-bench')`, org)
	users := map[string]string{"member": "11111111-1111-4111-8111-1111111111a1", "accountant": "11111111-1111-4111-8111-1111111111a2"}
	for role, id := range users {
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`, id, role+"@kb-bench.test", hash)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, org, id, role)
	}
	// The demo KB (its restricted article for accountants, a draft, an archived one) plus filler articles
	// of HR-style Thai text, so common words appear in many articles as they do in a real KB.
	for _, a := range fixtureKBArticles() {
		exec(`INSERT INTO public.kb_articles (id, org_id, title, category, body, status, audience_roles, confidentiality)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, case when cardinality($7::text[]) > 0 then 'internal' else 'general' end)`,
			a["id"], org, a["title"], a["category"], a["body"], a["status"], a["audience_roles"])
	}
	exec(`INSERT INTO public.kb_articles (org_id, title, category, body, status, audience_roles, confidentiality)
		SELECT $1::uuid, 'ระเบียบปฏิบัติงาน ' || n, (array['ฝ่ายบุคคล','ไอที','การเงิน','ธุรการ'])[1 + n % 4],
			'พนักงานทุกคนต้องปฏิบัติตามขั้นตอน ' || n || ' ของบริษัท ' ||
			(array['ยื่นแบบฟอร์มในระบบภายในวันทำงาน','แจ้งหัวหน้างานล่วงหน้าอย่างน้อยหนึ่งวัน','เก็บใบเสร็จตัวจริงไว้ทุกครั้ง',
				'ตรวจสอบเอกสารก่อนส่งให้ฝ่ายบัญชี','บันทึกเวลาเข้าออกผ่านแอปทุกวัน','สำรองข้อมูลในไดรฟ์ของบริษัท'])[1 + n % 6] || ' ' ||
			(array['หากมีข้อสงสัยให้ติดต่อฝ่ายบุคคล','ผู้จัดการแผนกเป็นผู้อนุมัติ','ระบบจะแจ้งเตือนทางอีเมลบริษัท',
				'ข้อมูลนี้ใช้ภายในบริษัทเท่านั้น','ทบทวนระเบียบนี้ทุกปี'])[1 + n % 5],
			'published',
			case when n % 10 = 0 or n % 5 = 1 then array['accountant'] else '{}'::text[] end,
			case when n % 10 = 0 then 'confidential' when n % 5 = 1 then 'internal' else 'general' end
		FROM generate_series(1, $2::integer) n`, org, articles-len(fixtureKBArticles())+2)
	exec(`INSERT INTO public.knowledge_chunks (org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
		SELECT a.org_id, 'kb_article', a.id, encode(sha256(convert_to(s.body, 'UTF8')), 'hex'), 0, 0, least(char_length(s.body), 2000)
		FROM public.kb_articles a CROSS JOIN LATERAL private.knowledge_source('kb_article', a.id) s
		WHERE a.org_id = $1::uuid AND a.status = 'published'`, org)
	rows, err := admin.Query(ctx, `SELECT id::text, source_id::text, content FROM public.knowledge_chunks WHERE org_id = $1::uuid`, org)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	var vecs [][]float32
	for rows.Next() {
		var id, src, content string
		if err := rows.Scan(&id, &src, &content); err != nil {
			t.Fatal(err)
		}
		_, contextual := prependContextualHeader(kbSourceKind+" · "+src, "chunk 1", content)
		ids, vecs = append(ids, id), append(vecs, kbBenchVector(contextual, dims))
	}
	rows.Close()
	batch := &pgx.Batch{}
	for i, id := range ids {
		batch.Queue(`UPDATE public.knowledge_chunks SET embedding = $2, embedding_model = $3 WHERE id = $1::uuid`, id, vecs[i], model)
	}
	if err := admin.SendBatch(ctx, batch).Close(); err != nil {
		t.Fatal(err)
	}
	var chunks, readable int
	_ = admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE org_id = $1::uuid AND embedding IS NOT NULL`, org).Scan(&chunks)
	_ = admin.QueryRow(ctx, `SELECT count(*) FROM public.kb_articles WHERE org_id = $1::uuid AND status = 'published' AND audience_everyone`, org).Scan(&readable)
	if chunks != articles {
		t.Fatalf("seeded %d chunks with vectors, want %d", chunks, articles)
	}
	exec(`ANALYZE public.knowledge_chunks; ANALYZE public.kb_articles`)

	rt, err := buildDaemon(ctx, daemonConfig{Env: env, DataDir: pgData, CookieMasterKey: testDaemonKey(73)}, "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 60 * time.Second}
	login := func(role string) (*http.Cookie, context.Context, erpwire.Actor) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": role + "@kb-bench.test", "password": password}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s: %d %s", role, res.StatusCode, body)
		}
		// The request context carries the session; keep its values past the request.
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
		if actor.UserID() == "" {
			t.Fatalf("resolve %s", role)
		}
		return cookie, actx, actor
	}
	search := func(actx context.Context, actor erpwire.Actor, terms []string, vec []float32) (hits []struct {
		Leg      string `json:"leg"`
		SourceID string `json:"source_id"`
	}) {
		t.Helper()
		args := erpwire.Row{"p_org_id": org, "p_terms": terms, "p_limit": 24, "p_source_kinds": []string{kbSourceKind}}
		if vec != nil {
			args["p_embedding"], args["p_embedding_model"] = vec, model
		}
		var raw json.RawMessage
		if err := rt.erpStore.Read(actx, actor, func(tx erpwire.ReadTx) error {
			var txErr error
			raw, txErr = tx.ReadRPC(actx, "knowledge_search", args)
			return txErr
		}); err != nil {
			t.Fatalf("knowledge_search: %v", err)
		}
		_ = json.Unmarshal(raw, &hits)
		return hits
	}

	memberCookie, mctx, member := login("member")
	_, actx, accountant := login("accountant")

	// The row rules first: a member's chunks are exactly the articles meant for everyone.
	countChunks := func(actx context.Context, actor erpwire.Actor) int {
		var sel erpwire.Selection
		if err := rt.erpStore.Read(actx, actor, func(tx erpwire.ReadTx) error {
			var txErr error
			sel, txErr = tx.Select(actx, erpwire.Select{Table: "knowledge_chunks", Columns: []string{"id"}, Limit: 5000})
			return txErr
		}); err != nil {
			t.Fatal(err)
		}
		return len(sel.Rows)
	}
	if got := countChunks(mctx, member); got != readable {
		t.Fatalf("member reads %d chunks, want the %d articles meant for everyone", got, readable)
	}
	if got := countChunks(actx, accountant); got != articles {
		t.Fatalf("accountant reads %d chunks, want all %d", got, articles)
	}
	restricted := kbArticleID(15)
	for _, h := range search(mctx, member, []string{"เงินเดือน", "ผู้บริหาร"}, kbBenchVector("x", dims)) {
		if h.SourceID == restricted {
			t.Fatal("member retrieved the accountant-only article")
		}
	}

	question := "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"
	terms := kbQueryTerms(question)
	qvec := kbBenchVector(question, dims)
	timeIt := func(n int, f func()) []time.Duration {
		f() // warm the plan and the connection
		out := make([]time.Duration, n)
		for i := range out {
			start := time.Now()
			f()
			out[i] = time.Since(start)
		}
		return out
	}
	var lexHits, vecHits int
	for _, h := range search(mctx, member, terms, qvec) {
		if h.Leg == "vector" {
			vecHits++
		} else {
			lexHits++
		}
	}
	searchP50, searchP95 := kbPercentiles(timeIt(20, func() { search(mctx, member, terms, qvec) }))
	lexP50, _ := kbPercentiles(timeIt(20, func() { search(mctx, member, terms, nil) }))
	retrieveP50, _ := kbPercentiles(timeIt(10, func() {
		if _, _, _, err := rt.kbRetrieve(mctx, member, question); err != nil {
			t.Fatal(err)
		}
	}))
	askP50, _ := kbPercentiles(timeIt(10, func() { kbAsk(t, ts, client, memberCookie, question, "") }))
	t.Logf("pgvector=%v member reads %d of %d chunks; search hits lexical=%d vector=%d", vectorExt, readable, articles, lexHits, vecHits)
	t.Logf("knowledge_search (text+vector) p50=%v p95=%v; text only p50=%v; kbRetrieve p50=%v; /kb/ask p50=%v",
		searchP50, searchP95, lexP50, retrieveP50, askP50)
	if vectorExt && vecHits == 0 {
		t.Error("pgvector is installed but the vector leg returned nothing")
	}
	if max, _ := strconv.Atoi(os.Getenv("OBSERP_KB_BENCH_MAX_MS")); max > 0 && searchP50 > time.Duration(max)*time.Millisecond {
		t.Errorf("search p50 %v is over %d ms", searchP50, max)
	}
}
