package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

const upgradeSecret = "Wombatlegacy"

type legacyStore struct {
	dfDir, docs, home string
	db                *sql.DB
}

// buildLegacyStore builds a store at 67e2ed370: a confirmed shared folder and roles, then (withOwner)
// the owner's session, a legacy citation, raw HDG rows, role counts and a benchmark run.
// legacyDocs is the shared folder both stores index; one folder keeps path-derived node ids equal.
// It sits in the stores' home: a run only scans a confirmed folder that passes the home check.
func legacyDocs(t *testing.T) string {
	t.Helper()
	docs := filepath.Join(dfTempDir(t), "ledger-docs")
	if err := os.MkdirAll(docs, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"shared-ledger-guide.md": "# shared ledger guide\nVAT 7% satang ภาษี ใบกำกับภาษี\n",
		"readme.txt":             "ordinary folder notes\n",
	} {
		if err := os.WriteFile(filepath.Join(docs, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return docs
}

func buildLegacyStore(t *testing.T, withOwner bool, docs string) legacyStore {
	t.Helper()
	ctx := context.Background()
	s := legacyStore{dfDir: dfTempDir(t), docs: docs, home: filepath.Dir(docs)}
	pre := datafactory.NewStore(s.dfDir)
	if err := pre.BindWorkspace(ctx, fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pre.ConfirmWorkspaceRoots(ctx, []string{s.docs}); err != nil {
		t.Fatal(err)
	}
	if withOwner {
		if _, err := pre.Save("claude-ai", upgradeSecret+"-s1", []datafactory.ParsedMessage{
			{Role: "user", Text: "owner payroll " + upgradeSecret + " VAT 7% satang"}, {Role: "assistant", Text: "owner answer " + upgradeSecret},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if run, err := pre.RunWorkflowPipeline(ctx, datafactory.PipelineOptions{Roots: []string{s.docs}, IncludeDisk: true, IncludeSessions: true, HomeDir: dfTempDir(t)}); err != nil || run.Status != "completed" {
		t.Fatalf("pre-upgrade pipeline: %v %+v", err, run)
	}
	if _, err := pre.ListBotRoles(ctx); err != nil { // seeds the roles
		t.Fatal(err)
	}
	_ = pre.Close()
	db, err := sqlitedriver.Open("file:"+filepath.ToSlash(pre.GraphDBFile())+"?_pragma=busy_timeout(5000)", fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s.db = db
	const at = "2001-01-01T00:00:00Z" // fixture times are data; normalize keeps year 2001
	raw := "# HDG-OWN-01 " + upgradeSecret + "\n\n- หมวด: การเงินและบัญชี\n- แท็ก: HDG-OWN-01\n\nให้ใช้แบบฟอร์ม HR-SEC-01 และดูประกอบ HDG-OWN-02"
	type q struct {
		sql  string
		args []any
	}
	var owner []q
	if withOwner {
		owner = []q{
			{`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) SELECT min(id), max(id), 'CITES', 1, ? FROM gv_nodes WHERE kind = 'file'`, []any{at}},
			{`INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, updated_at) VALUES
				('folder:owner-raw', 'folder', 'owner-raw-docs', '/nonexistent/owner-raw-docs', '', '', '', ?),
				('file:owner-raw', 'file', 'HDG-OWN-01.md', '/nonexistent/owner-raw-docs/HDG-OWN-01.md', '', ?, '', ?),
				('chunk:file:owner-raw:0', 'chunk', 'chunk 0', '/nonexistent/owner-raw-docs/HDG-OWN-01.md', '', ?, '', ?)`, []any{at, raw, at, raw, at}},
			{`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
				('folder:owner-raw', 'file:owner-raw', 'CONTAINS', 1, ?), ('file:owner-raw', 'chunk:file:owner-raw:0', 'CONTAINS', 1, ?)`, []any{at, at}},
			{`UPDATE gv_bot_roles SET train_examples = 4, valid_examples = 2, feedback_count = 3, updated_at = ? WHERE id = 'erp_accountant'`, []any{"2001-02-02T00:00:00Z"}},
			{`INSERT INTO gv_benchmark_runs(id, role_id, base_model, finetuned_model, sample_count, report_json, created_at)
				VALUES ('bench-legacy', 'erp_accountant', ?, 'ft', 1, ?, ?)`, []any{upgradeSecret + "-base", `{"id":"bench-legacy","role_id":"erp_accountant","base_model":"` + upgradeSecret + `-base"}`, at}},
		}
	}
	// 67e2ed370 had one FTS table and none of the split columns.
	for _, step := range append(owner, []q{
		{`INSERT INTO gv_fts(node_id, label, content, summary) SELECT node_id, label, content, summary FROM gv_fts_owner`, nil},
		{`DROP TABLE gv_fts_owner`, nil},
		{`ALTER TABLE gv_nodes DROP COLUMN owner_legacy`, nil},
		{`ALTER TABLE gv_edges DROP COLUMN owner_legacy`, nil},
		{`ALTER TABLE gv_pipeline_runs DROP COLUMN owner_counts_json`, nil},
		{`ALTER TABLE gv_bot_roles DROP COLUMN shared_train_examples`, nil},
		{`ALTER TABLE gv_bot_roles DROP COLUMN shared_valid_examples`, nil},
		{`ALTER TABLE gv_bot_roles DROP COLUMN shared_base_model`, nil},
		{`ALTER TABLE gv_bot_roles DROP COLUMN shared_status`, nil},
		{`ALTER TABLE gv_bot_roles DROP COLUMN shared_last_finetuned_at`, nil},
		{`ALTER TABLE gv_bot_roles DROP COLUMN shared_updated_at`, nil},
		{`ALTER TABLE gv_finetune_runs DROP COLUMN shared_view`, nil},
	}...) {
		if _, err := db.Exec(step.sql, step.args...); err != nil {
			t.Fatalf("simulate 67e2ed370: %s: %v", step.sql, err)
		}
	}
	return s
}

// rows lists every node, edge and FTS row (both FTS tables), and the pipeline run count.
func (s legacyStore) rows(t *testing.T) []string {
	t.Helper()
	fts := `SELECT 'f ' || node_id FROM gv_fts`
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'gv_fts_owner'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n > 0 {
		fts += ` UNION ALL SELECT 'f ' || node_id FROM gv_fts_owner`
	}
	rows, err := s.db.Query(`SELECT 'n ' || id FROM gv_nodes UNION ALL SELECT 'e ' || src_id || '>' || dst_id || ':' || relation FROM gv_edges
		UNION ALL ` + fts + ` UNION ALL SELECT 'runs ' || count(*) FROM gv_pipeline_runs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

type oracleDaemon struct {
	s      legacyStore
	rt     *daemonRuntime
	ts     *httptest.Server
	client *http.Client
}

func startOracleDaemon(t *testing.T, s legacyStore) *oracleDaemon {
	t.Helper()
	env := testEnv()
	kbNoModel(t, env) // no MLX
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: s.dfDir, DataFactorySourceHome: s.home})
	return &oracleDaemon{s: s, rt: rt, ts: ts, client: &http.Client{Timeout: 60 * time.Second}}
}

func (d *oracleDaemon) login(t *testing.T, role erpwire.Role) *http.Cookie {
	t.Helper()
	hash, err := nativeauth.HashPasswordArgon2id("Fixture-Workspace-2026!")
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	d.rt.memAuth.AddUser(nativeauth.UserRecord{ID: id, Email: id + "@example.invalid", EncryptedPass: hash}, fixtureMembership{UserID: id, OrgID: fixtureOrgID, OrgName: "Fixture", Role: role}, nil, nil)
	login := doSameOriginReq(t, d.client, http.MethodPost, d.ts.URL, "/api/auth/login", map[string]string{"email": id + "@example.invalid", "password": "Fixture-Workspace-2026!"}, nil)
	_ = readAllClose(t, login)
	cookie := findSessionCookie(login, d.rt.vault.Name())
	if cookie == nil {
		t.Fatal("missing fixture session")
	}
	return cookie
}

func (d *oracleDaemon) do(t *testing.T, cookie *http.Cookie, method, path string, body any) string {
	t.Helper()
	res := doSameOriginReq(t, d.client, method, d.ts.URL, "/api/v2/ai/data-factory/"+path, body, cookie)
	return res.Status + " " + string(readAllClose(t, res))
}

var (
	oracleTimeRe  = regexp.MustCompile(`(19|20)[1-9]\d-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})?`)
	oracleUUIDRe  = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|pipe-[0-9a-z]+-r?[0-9a-f]+`)
	oracleNoiseRe = regexp.MustCompile(`"(duration_ms|elapsed_ms|took_ms|disk_gb)":[0-9.]+|127\.0\.0\.1:\d+`)
)

// normalize removes what differs between two stores by construction: paths, run times (fixture
// times from 2001 stay, so an owner write that moves an admin-visible time still differs), ids, sizes.
func (d *oracleDaemon) normalize(body string) string {
	for _, p := range []struct{ path, as string }{{d.s.docs, "<DOCS>"}, {d.s.dfDir, "<DF>"}, {d.s.home, "<HOME>"}} {
		for _, spelling := range []string{"/private" + p.path, p.path} {
			body = strings.ReplaceAll(body, spelling, p.as)
		}
		if real, err := filepath.EvalSymlinks(p.path); err == nil {
			body = strings.ReplaceAll(body, real, p.as)
		}
	}
	body = oracleTimeRe.ReplaceAllString(body, "<T>")
	body = oracleUUIDRe.ReplaceAllString(body, "<ID>")
	return oracleNoiseRe.ReplaceAllString(body, "<N>")
}

// D4 round 4: the upgrade oracle is differential. Two stores built at 67e2ed370 differ only by the
// owner's records. Through real startup and an explicit admin pipeline run, every admin GET answers
// the same for both, startup deletes and indexes nothing, and the owner keeps every legacy row.
// A later finding is one more path or row in the tables below.
func TestDataFactoryUpgradeStartupOracle(t *testing.T) {
	docs := legacyDocs(t)
	withOwner, without := buildLegacyStore(t, true, docs), buildLegacyStore(t, false, docs)
	before := [][]string{withOwner.rows(t), without.rows(t)}

	a, b := startOracleDaemon(t, withOwner), startOracleDaemon(t, without)
	for i, d := range []*oracleDaemon{a, b} {
		d.rt.dfJobWG.Wait() // any startup job
		if got := d.s.rows(t); strings.Join(got, "\n") != strings.Join(before[i], "\n") {
			t.Fatalf("startup changed the store (nothing may be deleted or indexed):\nbefore %q\nafter  %q", before[i], got)
		}
		var shared int
		if err := d.s.db.QueryRow(`SELECT (SELECT count(*) FROM gv_nodes WHERE owner_legacy = 0) + (SELECT count(*) FROM gv_edges WHERE owner_legacy = 0)`).Scan(&shared); err != nil || shared != 0 {
			t.Fatalf("startup produced %d shared rows (%v)", shared, err)
		}
	}
	adminA, adminB, ownerA := a.login(t, erpwire.Admin), b.login(t, erpwire.Admin), a.login(t, erpwire.Owner)

	// Every admin read path of the data factory; a new read path is one more entry.
	adminGETs := []string{
		"overview", "search?q=" + url.QueryEscape("VAT satang"), "advisor", "graph/stats", "graph/view",
		"graph/query?q=" + url.QueryEscape("VAT 7% satang ภาษี"), "pipeline/roots", "pipeline/status", "tasks", "roles", "benchmark",
	}
	differential := func(t *testing.T, stage string) {
		for _, path := range adminGETs {
			ga, gb := a.normalize(a.do(t, adminA, http.MethodGet, path, nil)), b.normalize(b.do(t, adminB, http.MethodGet, path, nil))
			if ga != gb {
				i := 0
				for i < len(ga) && i < len(gb) && ga[i] == gb[i] {
					i++
				}
				from := max(0, i-300)
				t.Errorf("%s: admin GET %s differs with the owner's records at byte %d:\nwith    %.700s\nwithout %.700s", stage, path, i, ga[from:], gb[from:])
			}
			if !strings.HasPrefix(ga, "200 ") {
				t.Errorf("%s: admin GET %s: %.300s", stage, path, ga)
			}
			if strings.Contains(ga, upgradeSecret) || strings.Contains(ga, "HDG-OWN") {
				t.Errorf("%s: admin GET %s leaks owner text: %.600s", stage, path, ga)
			}
		}
	}
	type row struct {
		name, path string
		want, deny []string
	}
	check := func(t *testing.T, cookie *http.Cookie, d *oracleDaemon, rows []row) {
		for _, r := range rows {
			body := d.do(t, cookie, http.MethodGet, r.path, nil)
			for _, w := range r.want {
				if !strings.Contains(body, w) {
					t.Errorf("%s: missing %q in %.600s", r.name, w, body)
				}
			}
			for _, x := range r.deny {
				if strings.Contains(body, x) {
					t.Errorf("%s: has %q in %.600s", r.name, x, body)
				}
			}
		}
	}
	ownerKeeps := []row{
		{"owner keeps the legacy citation and raw HDG rows", "graph/view", []string{"200 ", "CITES", "HDG-OWN-01.md"}, nil},
		{"owner keeps the pre-upgrade role counts", "roles", []string{"200 ", `"train_examples":4`, `"feedback_count":3`}, nil},
		{"owner keeps the pre-upgrade benchmark run", "benchmark", []string{"200 ", upgradeSecret}, nil},
	}

	t.Run("after startup", func(t *testing.T) {
		differential(t, "startup")
		check(t, adminA, a, []row{{"admin graph stays empty of legacy files until an explicit run", "graph/view", []string{"200 "}, []string{"shared-ledger-guide.md"}}})
		check(t, ownerA, a, ownerKeeps)
	})

	// The explicit run admins start from the page: the confirmed root as pipeline/roots lists it, on both stores.
	// A folder outside home that the CLI confirmed is refused, never indexed.
	outside, _ := filepath.EvalSymlinks(dfTempDir(t))
	for i, d := range []*oracleDaemon{a, b} {
		root, err := filepath.EvalSymlinks(d.s.docs)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.rt.dataFactory.ConfirmWorkspaceRoots(context.Background(), []string{outside}); err != nil {
			t.Fatal(err)
		}
		if got := d.do(t, []*http.Cookie{adminA, adminB}[i], http.MethodPost, "pipeline/run", map[string]any{"roots": []string{outside}, "sync": true}); !strings.HasPrefix(got, "409 ") || !strings.Contains(got, "root_unavailable") {
			t.Fatalf("admin run on an outside-home root: %.600s", got)
		}
		if _, err := d.rt.dataFactory.RemoveConfirmedWorkspaceRoots(context.Background(), []string{outside}); err != nil {
			t.Fatal(err)
		}
		if got := d.do(t, []*http.Cookie{adminA, adminB}[i], http.MethodPost, "pipeline/run", map[string]any{"roots": []string{root}, "sync": true}); !strings.HasPrefix(got, "200 ") {
			t.Fatalf("admin pipeline run: %.600s", got)
		}
		d.rt.dfJobWG.Wait()
	}
	t.Run("after an explicit admin run", func(t *testing.T) {
		differential(t, "explicit run")
		check(t, adminA, a, []row{{"admin graph holds the shared files", "graph/view", []string{"200 ", "shared-ledger-guide.md"}, nil}})
		check(t, ownerA, a, ownerKeeps)
		for _, id := range []string{"folder:owner-raw", "file:owner-raw", "chunk:file:owner-raw:0"} {
			var n int
			if err := a.s.db.QueryRow(`SELECT count(*) FROM gv_nodes WHERE id = ?`, id).Scan(&n); err != nil || n != 1 {
				t.Errorf("explicit run deleted the owner's legacy %s (%d, %v)", id, n, err)
			}
		}
	})
}

// D4 round 4, class S: a knowledge upload never sticks behind another job. Each row holds the job
// slot a different way; the upload must finish and the queue must drain. A new holder is one more row.
func TestKnowledgeUploadNeverSticksBehindAJob(t *testing.T) {
	d := startOracleDaemon(t, buildLegacyStore(t, true, legacyDocs(t)))
	owner := loginFixtureDaemon(t, d.ts, d.client)
	upload := func(t *testing.T, name string) {
		t.Helper()
		if code, up := knowledgeUpload(t, d.client, d.ts, owner, map[string]string{name: "# " + name + "\nคู่มือการเบิกจ่ายเงินสดย่อย ใช้แบบฟอร์ม PC-01"}); code != http.StatusOK || up.Added != 1 {
			t.Fatalf("upload %s: %d %+v", name, code, up)
		}
	}
	settled := func(t *testing.T, docs int) {
		t.Helper()
		d.rt.dfJobWG.Wait()
		d.rt.dfJobMu.Lock()
		queued := len(d.rt.dfLearnQueue)
		d.rt.dfJobMu.Unlock()
		if queued != 0 {
			t.Fatalf("%d knowledge uploads still queued", queued)
		}
		if got := waitKnowledgeSettled(t, d.client, d.ts, owner); got.Status.Documents != docs || got.Status.Problem != "" {
			t.Fatalf("want %d ready documents: %+v", docs, got.Status)
		}
	}
	t.Run("an upload sent during startup completes", func(t *testing.T) {
		upload(t, "startup-upload.md")
		settled(t, 1)
	})
	t.Run("an upload queued behind an explicit pipeline run completes when the run ends", func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		if err := os.WriteFile(filepath.Join(d.s.docs, "new-guide.md"), []byte("# new guide\nใบสำคัญจ่าย\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		d.rt.dfJobMu.Lock()
		d.rt.startDataFactoryPipelineLocked(context.Background(), datafactory.PipelineOptions{
			Roots: []string{d.s.docs}, IncludeDisk: true,
			Embedder: func(context.Context, []string) ([][]float32, string, bool) {
				once.Do(func() { close(entered); <-release })
				return nil, "", false
			},
		})
		d.rt.dfJobMu.Unlock()
		select {
		case <-entered:
		case <-time.After(20 * time.Second):
			close(release)
			t.Fatal("the pipeline never reached the embedder")
		}
		upload(t, "queued-upload.md")
		d.rt.dfJobMu.Lock()
		queued := len(d.rt.dfLearnQueue)
		d.rt.dfJobMu.Unlock()
		close(release)
		if queued != 1 {
			t.Fatalf("the upload should wait behind the run, queued=%d", queued)
		}
		settled(t, 2)
	})
}
