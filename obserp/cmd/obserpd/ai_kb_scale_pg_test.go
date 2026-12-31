//go:build !windows

// syscall.Statfs (free-disk guard below) does not exist on Windows.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kbgen"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestKBRetrievalAtHospitalScale grows one store through OBSERP_KB_SCALE_SIZES synthetic articles
// (internal/kbgen, one passage each) beside the hospital demo pack, and times the product's own
// ingest and retrieval at each size. Report only: it fixes nothing and loads no model (no embedder,
// so the vector leg is off). Output goes to OBSERP_KB_SCALE_DIR/results.txt and explain-*.log.
//
//	OBSERP_KB_SCALE_SIZES=10000,100000,1000000 OBSERP_KB_SCALE_DIR=<scratch> OBSERP_DB_PROFILE=server \
//	OBSERP_PG_BIN=... OBSERP_NATIVE_TEST_BUNDLE=... go test -run KBRetrievalAtHospitalScale -timeout 600m
func TestKBRetrievalAtHospitalScale(t *testing.T) {
	env := testEnv()
	bundleDir, dir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE"), os.Getenv("OBSERP_KB_SCALE_DIR")
	if os.Getenv("OBSERP_PG_BIN") == "" || bundleDir == "" || dir == "" || os.Getenv("OBSERP_KB_SCALE_SIZES") == "" {
		t.Skip("set OBSERP_PG_BIN, OBSERP_NATIVE_TEST_BUNDLE, OBSERP_KB_SCALE_DIR and OBSERP_KB_SCALE_SIZES")
	}
	var sizes []int
	for _, s := range strings.Split(os.Getenv("OBSERP_KB_SCALE_SIZES"), ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n <= 0 {
			t.Fatalf("bad size %q", s)
		}
		sizes = append(sizes, n)
	}
	maxQ, _ := strconv.Atoi(os.Getenv("OBSERP_KB_SCALE_QUESTIONS"))
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	resFile, err := os.OpenFile(filepath.Join(dir, "results.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer resFile.Close()
	report := func(format string, a ...any) {
		line := fmt.Sprintf(format, a...)
		fmt.Fprintln(resFile, line)
		t.Log(line)
	}

	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_PG_PORT", port)
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	pgData, logDir := filepath.Join(dir, "pg"), filepath.Join(dir, "pglog")
	for _, d := range []string{pgData, logDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = bundle.StopPostgres(layout, pgData) }) // data stays for the report; the caller deletes dir
	ctx := context.Background()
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
	dsn := fmt.Sprintf("postgresql://boombignose:%s@127.0.0.1:%s/boombignose?sslmode=disable", strings.TrimSpace(string(adminPw)), port)
	openAdmin := func() *pgxpool.Pool {
		p, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	admin := openAdmin()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.160s: %v", sql, err)
		}
	}
	// auto_explain is loaded but silent (-1) until a plan pass sets log_min_duration to 0.
	exec(`ALTER SYSTEM SET shared_preload_libraries = 'auto_explain'`)
	exec(`ALTER SYSTEM SET logging_collector = on`)
	exec(`ALTER SYSTEM SET log_directory = '` + logDir + `'`)
	admin.Close()
	if err := bundle.StopPostgres(layout, pgData); err != nil {
		t.Fatal(err)
	}
	if err := bundle.EnsurePostgres(ctx, layout, pgData); err != nil {
		t.Fatalf("restart: %v", err)
	}
	admin = openAdmin()
	defer func() { admin.Close() }()
	exec(`ALTER SYSTEM SET auto_explain.log_analyze = on`)
	exec(`ALTER SYSTEM SET auto_explain.log_buffers = on`)
	exec(`ALTER SYSTEM SET auto_explain.log_nested_statements = on`)
	exec(`ALTER SYSTEM SET auto_explain.log_min_duration = -1`)
	exec(`SELECT pg_reload_conf()`)
	var settings string
	_ = admin.QueryRow(ctx, `select string_agg(name || '=' || setting, ' ') from pg_settings where name in
		('shared_buffers','work_mem','max_connections','effective_cache_size','max_parallel_workers','jit','server_version')`).Scan(&settings)
	report("postgres %s profile=%q", settings, os.Getenv("OBSERP_DB_PROFILE"))
	exec(`UPDATE private.authentication_policy SET totp_required = false WHERE singleton`)

	org := fixtureOrgID
	password := "KB-Scale-Sovereign-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'KB Scale', 'kb-scale')`, org)
	users := map[string]string{"owner": "22222222-2222-4222-8222-2222222222a1", "member": "22222222-2222-4222-8222-2222222222a2"}
	for role, id := range users {
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`, id, role+"@kb-scale.test", hash)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, org, id, role)
	}
	// The filtered caller: branch staff at 00003, who see the general pack and a tenth of the synthetic store.
	exec(`INSERT INTO public.org_branches (org_id, branch_code, name) VALUES ($1::uuid, '00003', 'Branch 3')`, org)
	exec(`INSERT INTO public.hr_ssf_employees (id, org_id, member_id, employee_code, full_name, ssf_number, hire_date, home_branch)
		VALUES (gen_random_uuid(), $1::uuid, $2::uuid, 'SCALE-1', 'Branch Staff', '0000000000000', '2025-01-01', '00003')`, org, users["member"])

	// The hospital demo pack, published to everyone, as load.mjs writes it (body + footer, code tag).
	packDir := filepath.Join("..", "..", "..", "scripts", "seed", "hospital-demo")
	files, _ := filepath.Glob(filepath.Join(packDir, "articles", "*.json"))
	sort.Strings(files)
	type question struct {
		q     string
		codes []string
	}
	var questions []question
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var pack struct {
			Defaults map[string]any `json:"defaults"`
			Articles []struct {
				Code, Title, Body, Q, Status, Category string
				Tags                                   []string
			} `json:"articles"`
		}
		if err := json.Unmarshal(raw, &pack); err != nil {
			t.Fatal(err)
		}
		for _, a := range pack.Articles {
			if a.Status != "" && a.Status != "published" {
				continue
			}
			cat, _ := pack.Defaults["category"].(string)
			if a.Category != "" {
				cat = a.Category
			}
			exec(`INSERT INTO public.kb_articles (org_id, title, category, body, tags, suggested_question, status)
				VALUES ($1::uuid, $2, $3, $4, $5, nullif($6, ''), 'published')`, org, a.Title, cat,
				a.Body+"\n\nเลขที่เอกสาร HDG-"+a.Code+" · ข้อมูลสาธิตสมมติของโรงพยาบาลสาธิต กรุ๊ป ไม่ใช่นโยบายหรือข้อมูลของโรงพยาบาลจริง",
				append(slices.Clone(a.Tags), "HDG-"+a.Code), a.Q)
			if a.Q != "" {
				questions = append(questions, question{a.Q, []string{a.Code}})
			}
		}
	}
	var eval struct {
		Cases []struct {
			Question string
			Expect   struct{ Cite []string }
		}
	}
	if raw, err := os.ReadFile(filepath.Join(packDir, "eval.json")); err != nil || json.Unmarshal(raw, &eval) != nil {
		t.Fatalf("eval.json: %v", err)
	}
	for _, c := range eval.Cases {
		if len(c.Expect.Cite) > 0 {
			questions = append(questions, question{c.Question, c.Expect.Cite})
		}
	}
	if maxQ > 0 && maxQ < len(questions) {
		questions = questions[:maxQ]
	}
	codeOf := map[string]string{}
	rows, err := admin.Query(ctx, `SELECT id::text, t FROM public.kb_articles, unnest(tags) t WHERE org_id = $1::uuid AND t LIKE 'HDG-%'`, org)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, tag string
		_ = rows.Scan(&id, &tag)
		codeOf[id] = strings.TrimPrefix(tag, "HDG-")
	}
	rows.Close()
	report("pack: %d published articles, %d questions", len(codeOf), len(questions))

	rt, err := buildDaemon(ctx, daemonConfig{Env: env, DataDir: pgData, CookieMasterKey: testDaemonKey(74)}, "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Minute}
	idx := rt.kbServerIndex()
	backend, call, label := rt.kbEmbedRoute(ctx)
	if call != "" {
		t.Fatalf("an embedder route %q is configured; this run must load no model", label)
	}
	rt.kbIndexOrg(ctx, org, func() bool { return false }) // the pack, before any timing
	type caller struct {
		name   string
		cookie *http.Cookie
		ctx    context.Context
		actor  erpwire.Actor
	}
	login := func(role string) caller {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": role + "@kb-scale.test", "password": password}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s: %d %s", role, res.StatusCode, body)
		}
		orig := rt.actorResolver
		c := caller{name: role, cookie: cookie}
		rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
			rc, a, err := orig(r)
			if err == nil {
				c.ctx, c.actor = context.WithoutCancel(rc), a
			}
			return rc, a, err
		}
		// the actor is captured before retrieval; at scale the ask itself may time out, so its status is ignored
		readAllClose(t, doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/ask", map[string]any{"question": "ping"}, cookie))
		rt.actorResolver = orig
		if c.actor.UserID() == "" {
			t.Fatalf("resolve %s", role)
		}
		return c
	}
	owner, staff := login("owner"), login("member")

	type hit struct {
		Leg      string `json:"leg"`
		SourceID string `json:"source_id"`
	}
	failed := map[string]int{} // statement timeouts (15 s) and other errors, per leg; the call still counts in the timings
	search := func(c caller, terms []string, limit int) (hits []hit) {
		t.Helper()
		var raw json.RawMessage
		if err := rt.erpStore.Read(c.ctx, c.actor, func(tx erpwire.ReadTx) error {
			var txErr error
			raw, txErr = tx.ReadRPC(c.ctx, "knowledge_search", erpwire.Row{"p_org_id": org, "p_terms": terms, "p_limit": limit, "p_source_kinds": []string{kbSourceKind}})
			return txErr
		}); err != nil {
			failed["keyword"]++
			t.Logf("knowledge_search %q: %v", strings.Join(terms, " "), fmt.Sprintf("%T %+v %v", err, err, errors.Unwrap(err)))
		}
		_ = json.Unmarshal(raw, &hits)
		return hits
	}
	retrieve := func(c caller, q string, graph bool) []kbPassage {
		t.Helper()
		if graph {
			rt.env.KBGraph = ""
		} else {
			rt.env.KBGraph = "0"
		}
		defer func() { rt.env.KBGraph = "" }()
		out, _, _, err := rt.kbRetrieve(c.ctx, c.actor, q)
		if err != nil {
			failed[fmt.Sprint("retrieve graph=", graph)]++
			t.Logf("kbRetrieve %q: %v", q, fmt.Sprintf("%T %+v %v", err, err, errors.Unwrap(err)))
		}
		return out
	}
	// articleRead times kbRetrieve's published-article read (term weights and graph hops) on its own.
	articleRead := func(c caller) (ds []time.Duration) {
		for range 10 {
			t0 := time.Now()
			if err := rt.erpStore.Read(c.ctx, c.actor, func(tx erpwire.ReadTx) error {
				_, err := tx.Select(c.ctx, erpwire.Select{Table: "kb_articles", Columns: []string{"id", "title", "category", "tags", "body", "updated_at"},
					Where: []erpwire.Predicate{{Column: "status", Op: erpwire.Equal, Value: "published"}}, Limit: 2000})
				return err
			}); err != nil {
				failed["article read"]++
			}
			ds = append(ds, time.Since(t0))
		}
		return ds
	}
	// neighbourRead times kb_article_neighbours (the OBSERP_KB_NEIGHBOUR_READ path) after each question's search.
	neighbourRead := func(c caller) (ds []time.Duration) {
		for i := range 10 {
			q := questions[i%len(questions)].q
			terms := kbQueryTerms(q)
			if err := rt.erpStore.Read(c.ctx, c.actor, func(tx erpwire.ReadTx) error {
				raw, err := tx.ReadRPC(c.ctx, "knowledge_search", erpwire.Row{"p_org_id": org, "p_terms": terms, "p_limit": 24, "p_source_kinds": []string{kbSourceKind}})
				if err != nil {
					return err
				}
				var hits []kbHit
				_ = json.Unmarshal(raw, &hits)
				t0 := time.Now()
				_, err = kbReadNeighbours(c.ctx, tx, org, q, terms, hits)
				if err == nil {
					ds = append(ds, time.Since(t0))
				}
				return err
			}); err != nil {
				failed["neighbour read"]++
			}
		}
		return ds
	}
	pct := func(d []time.Duration) string {
		if len(d) == 0 {
			return "n=0 (every call failed)"
		}
		p50, p95 := kbPercentiles(d)
		return fmt.Sprintf("p50=%v p95=%v n=%d", p50.Round(time.Millisecond), p95.Round(time.Millisecond), len(d))
	}
	seqScan := regexp.MustCompile(`(?:Parallel )?Seq Scan on (\S+)`)
	// explainPass logs every statement's ANALYZE+BUFFERS plan while f runs and names the sequential scans.
	explainPass := func(name string, f func()) {
		logs, _ := filepath.Glob(filepath.Join(logDir, "*"))
		sizes := map[string]int64{}
		for _, l := range logs {
			if st, err := os.Stat(l); err == nil {
				sizes[l] = st.Size()
			}
		}
		exec(`ALTER SYSTEM SET auto_explain.log_min_duration = 0`)
		exec(`SELECT pg_reload_conf()`)
		time.Sleep(300 * time.Millisecond)
		f()
		exec(`ALTER SYSTEM SET auto_explain.log_min_duration = -1`)
		exec(`SELECT pg_reload_conf()`)
		time.Sleep(300 * time.Millisecond)
		logs, _ = filepath.Glob(filepath.Join(logDir, "*"))
		var plan []byte
		for _, l := range logs {
			b, _ := os.ReadFile(l)
			plan = append(plan, b[min(sizes[l], int64(len(b))):]...)
		}
		_ = os.WriteFile(filepath.Join(dir, "explain-"+name+".log"), plan, 0o600)
		scans := map[string]int{}
		for _, m := range seqScan.FindAllStringSubmatch(string(plan), -1) {
			scans[m[1]]++
		}
		report("  explain %s: %d bytes of plans; seq scans %v", name, len(plan), scans)
	}
	diskFree := func() int64 {
		var st syscall.Statfs_t
		_ = syscall.Statfs(dir, &st)
		return int64(st.Bavail) * int64(st.Bsize)
	}
	const gb = 1 << 30
	bytesPerPassage := int64(12 << 10) // first guess; replaced by the measured figure after each size

	have := 0
	for _, n := range sizes {
		if need := int64(n-have) * bytesPerPassage; diskFree()-need < 20*gb {
			report("STOP before %d: %.1f GB free, ~%.1f GB needed, would leave under 20 GB", n, float64(diskFree())/gb, float64(need)/gb)
			break
		}
		ac, _ := osexec.Command("pmset", "-g", "ac").Output()
		wall0, mono0 := time.Now().Round(0), time.Now()
		report("== size %d synthetic articles (+%d pack); free %.1f GB; ac: %s", n, len(codeOf), float64(diskFree())/gb, strings.Join(strings.Fields(string(ac)), " "))

		// Articles, the way an editor's publish leaves them: published rows the indexer has not seen.
		start := time.Now()
		const page = 20000
		for lo := have; lo < n; lo += page {
			var batch [][]any
			for i := lo; i < min(lo+page, n); i++ {
				d := kbgen.Doc(1, i)
				batch = append(batch, []any{org, d.Title, d.Category, d.Body, d.Tags, "published", []string{fmt.Sprintf("000%02d", d.Branch)}})
			}
			if _, err := admin.CopyFrom(ctx, pgx.Identifier{"public", "kb_articles"},
				[]string{"org_id", "title", "category", "body", "tags", "status", "audience_branch_codes"}, pgx.CopyFromRows(batch)); err != nil {
				t.Fatalf("copy articles: %v", err)
			}
		}
		report("  articles copied: %d in %v", n-have, time.Since(start).Round(time.Millisecond))
		exec(`ANALYZE public.kb_articles`)

		if have == 0 {
			// The real ingest path, kbIndexOrg's loop without the embedder, timed per phase.
			var tList, tChunk, tWrite time.Duration
			docs, chunks := 0, 0
			start = time.Now()
			for {
				t0 := time.Now()
				cands, err := idx.kbIndexCandidates(ctx, org, kbIndexBatch)
				tList += time.Since(t0)
				if err != nil {
					t.Fatal(err)
				}
				if len(cands) == 0 {
					break
				}
				for _, cand := range cands {
					t0 = time.Now()
					_, rows, _ := rt.knowledgeChunkRows(ctx, org, cand, backend, call, label)
					tChunk += time.Since(t0)
					t0 = time.Now()
					if err := idx.kbIndexWrite(ctx, org, cand, rows); err != nil {
						t.Fatalf("kbIndexWrite: %v", err)
					}
					tWrite += time.Since(t0)
					docs, chunks = docs+1, chunks+len(rows)
				}
			}
			el := time.Since(start)
			report("  ingest (real path): %d docs, %d chunks in %v = %.0f docs/min; list %v, chunk %v, write %v",
				docs, chunks, el.Round(time.Millisecond), float64(docs)/el.Minutes(), tList.Round(time.Millisecond), tChunk.Round(time.Millisecond), tWrite.Round(time.Millisecond))
			var odd int
			_ = admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks c WHERE c.org_id = $1::uuid AND (c.ordinal <> 0 OR c.span_start <> 0 OR c.span_end <> char_length(c.content)
				OR c.source_sha256 <> (SELECT encode(sha256(convert_to(s.body, 'UTF8')), 'hex') FROM private.knowledge_source('kb_article', c.source_id) s))`, org).Scan(&odd)
			report("  chunks that are not one whole-body passage with the body's sha256: %d (bulk load below writes exactly that shape)", odd)
		} else {
			// A member's ask while the new articles wait for the indexer; the ask itself wakes the worker.
			var waiting int
			_ = admin.QueryRow(ctx, `SELECT count(*) FROM public.kb_articles a WHERE a.org_id = $1::uuid AND a.status = 'published'
				AND NOT EXISTS (SELECT 1 FROM public.knowledge_chunks c WHERE c.source_kind = 'kb_article' AND c.source_id = a.id)`, org).Scan(&waiting)
			t0 := time.Now()
			kbAsk(t, ts, client, staff.cookie, questions[0].q, "")
			report("  ask while %d articles wait for the indexer: %v", waiting, time.Since(t0).Round(time.Millisecond))
			// shortcut: bulk load in the shape the 10k real ingest proved (one whole-body chunk, body sha256).
			t0 = time.Now()
			exec(`INSERT INTO public.knowledge_chunks (org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
				SELECT a.org_id, 'kb_article', a.id, encode(sha256(convert_to(s.body, 'UTF8')), 'hex'), 0, 0, char_length(s.body)
				FROM public.kb_articles a CROSS JOIN LATERAL private.knowledge_source('kb_article', a.id) s
				WHERE a.org_id = $1::uuid AND a.status = 'published'
				  AND NOT EXISTS (SELECT 1 FROM public.knowledge_chunks c WHERE c.source_kind = 'kb_article' AND c.source_id = a.id)
				ON CONFLICT DO NOTHING`, org)
			report("  bulk chunk load: %v", time.Since(t0).Round(time.Millisecond))
		}
		have = n
		exec(`ANALYZE public.knowledge_chunks`)
		exec(`ANALYZE public.kb_articles`)
		exec(`CHECKPOINT`)

		var passages, visible int64
		var chunkTable, chunkIdx, artTable, artIdx int64
		_ = admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE org_id = $1::uuid`, org).Scan(&passages)
		_ = admin.QueryRow(ctx, `SELECT pg_table_size('public.knowledge_chunks'), pg_indexes_size('public.knowledge_chunks'),
			pg_table_size('public.kb_articles'), pg_indexes_size('public.kb_articles')`).Scan(&chunkTable, &chunkIdx, &artTable, &artIdx)
		bytesPerPassage = (chunkTable + chunkIdx + artTable + artIdx) / max(passages, 1)
		report("  passages %d; bytes/passage: chunks table %d + index %d, articles table %d + index %d (total %d)",
			passages, chunkTable/passages, chunkIdx/passages, artTable/passages, artIdx/passages, bytesPerPassage)

		// Re-index one changed article through the real worker entry point.
		var changed string
		_ = admin.QueryRow(ctx, `SELECT id::text FROM public.kb_articles WHERE org_id = $1::uuid AND title = $2 LIMIT 1`, org, kbgen.Doc(1, 7).Title).Scan(&changed)
		exec(`UPDATE public.kb_articles SET body = body || E'\nแก้ไขรอบขนาด ' || $2::text WHERE id = $1::uuid`, changed, strconv.Itoa(n))
		t0 := time.Now()
		got := rt.kbIndexOrg(ctx, org, func() bool { return false })
		report("  re-index one changed article: %d indexed in %v", got, time.Since(t0).Round(time.Millisecond))

		// An unpublished article leaves the results (staff at 00003 search its exact title).
		var gone, goneTitle string
		_ = admin.QueryRow(ctx, `SELECT id::text, title FROM public.kb_articles WHERE org_id = $1::uuid AND status = 'published'
			AND audience_branch_codes = '{00003}' AND title LIKE 'ระเบียบ%' ORDER BY updated_at DESC LIMIT 1`, org).Scan(&gone, &goneTitle)
		terms := kbQueryTerms(goneTitle)
		before := slices.ContainsFunc(search(staff, terms, 50), func(h hit) bool { return h.SourceID == gone })
		exec(`UPDATE public.kb_articles SET status = 'draft' WHERE id = $1::uuid`, gone)
		after := slices.ContainsFunc(search(staff, terms, 50), func(h hit) bool { return h.SourceID == gone })
		inRetrieve := slices.ContainsFunc(retrieve(staff, goneTitle, true), func(p kbPassage) bool { return p.ArticleID == gone })
		var chunksLeft int
		_ = admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE source_id = $1::uuid`, gone).Scan(&chunksLeft)
		report("  unpublish: found before=%v; after: knowledge_search=%v kbRetrieve=%v; its chunks still stored=%d", before, after, inRetrieve, chunksLeft)

		for _, role := range []string{"owner", "member"} {
			c := login(role) // the 15 min session must not lapse mid-pass
			qs := questions
			if n, _ := strconv.Atoi(os.Getenv("OBSERP_KB_SCALE_OWNER_QUESTIONS")); role == "owner" && n > 0 && n < len(qs) {
				qs = qs[:n] // owner calls hit the 15 s timeout; cap them to keep a size under hours
			}
			if c.name == "member" {
				_ = admin.QueryRow(ctx, `SELECT count(*) FROM public.kb_articles WHERE org_id = $1::uuid AND status = 'published'
					AND (audience_branch_codes = '{}' OR '00003' = ANY(audience_branch_codes))`, org).Scan(&visible)
			} else {
				visible = passages
			}
			var kw, fu, nog []time.Duration
			top5, top20 := 0, 0
			slow := map[string]struct {
				d time.Duration
				q string
			}{}
			note := func(leg string, d time.Duration, q string) {
				if d > slow[leg].d {
					slow[leg] = struct {
						d time.Duration
						q string
					}{d, q}
				}
			}
			loggedIn := time.Now()
			for _, q := range qs {
				if time.Since(loggedIn) > 10*time.Minute { // a pass outlasts the 15 min session
					c, loggedIn = login(role), time.Now()
				}
				want := func(id string) bool { return slices.Contains(q.codes, codeOf[id]) }
				t0 := time.Now()
				hits := search(c, kbQueryTerms(q.q), 50)
				d := time.Since(t0)
				kw = append(kw, d)
				note("keyword", d, q.q)
				var seen []string
				for _, h := range hits {
					if !slices.Contains(seen, h.SourceID) {
						seen = append(seen, h.SourceID)
					}
				}
				if slices.ContainsFunc(seen[:min(20, len(seen))], want) {
					top20++
				}
				t0 = time.Now()
				out := retrieve(c, q.q, true)
				d = time.Since(t0)
				fu = append(fu, d)
				note("fusion", d, q.q)
				var ids []string
				for _, p := range out {
					ids = append(ids, p.ArticleID)
				}
				if slices.ContainsFunc(ids[:min(5, len(ids))], want) {
					top5++
				}
				t0 = time.Now()
				retrieve(c, q.q, false)
				d = time.Since(t0)
				nog = append(nog, d)
				note("nograph", d, q.q)
			}
			graph := make([]time.Duration, len(fu))
			for i := range fu {
				graph[i] = max(fu[i]-nog[i], 0)
			}
			report("  %s (sees %d articles): keyword %s | fusion %s | fusion without graph %s | graph share %s",
				c.name, visible, pct(kw), pct(fu), pct(nog), pct(graph))
			report("  %s: published-article read (Limit 2000) %s", c.name, pct(articleRead(c)))
			report("  %s: neighbour read (kb_article_neighbours) %s", c.name, pct(neighbourRead(c)))
			report("  %s: failed calls %v", c.name, failed)
			clear(failed)
			report("  %s: expected article in fusion top 5 %d/%d; in keyword top 20 %d/%d", c.name, top5, len(qs), top20, len(qs))
			explainPass(fmt.Sprintf("%d-%s-keyword", n, c.name), func() { search(c, kbQueryTerms(slow["keyword"].q), 50) })
			explainPass(fmt.Sprintf("%d-%s-fusion", n, c.name), func() { retrieve(c, slow["fusion"].q, true) })
		}

		// 20 concurrent retrievals by branch staff.
		owner, staff = login("owner"), login("member")
		var mu sync.Mutex
		var conc []time.Duration
		var wg sync.WaitGroup
		for w := 0; w < 20; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for i := w; i < len(questions) && i < w+20*10; i += 20 {
					t0 := time.Now()
					if _, _, _, err := rt.kbRetrieve(staff.ctx, staff.actor, questions[i].q); err != nil {
						t.Error(err)
						return
					}
					mu.Lock()
					conc = append(conc, time.Since(t0))
					mu.Unlock()
				}
			}(w)
		}
		wg.Wait()
		report("  20 concurrent kbRetrieve (staff): %s", pct(conc))

		// The list calls a member or editor makes.
		for _, call := range []struct {
			who  caller
			path string
		}{{owner, "/api/v2/kb/manage/articles"}, {owner, "/api/v2/kb/manage/articles?status=published"}, {staff, "/api/v2/ai/kb/suggestions"}} {
			t0 := time.Now()
			res := doSameOriginReq(t, client, http.MethodGet, ts.URL, call.path, nil, call.who.cookie)
			body := readAllClose(t, res)
			report("  GET %s as %s: %d, %d bytes, %v", call.path, call.who.name, res.StatusCode, len(body), time.Since(t0).Round(time.Millisecond))
		}

		if gap := time.Now().Round(0).Sub(wall0) - time.Since(mono0); gap > time.Minute || gap < -time.Minute {
			report("  VOID: wall clock ran %v past the monotonic clock (the Mac slept)", gap)
		}
		report("  size %d done in %v", n, time.Since(mono0).Round(time.Second))
	}
}
