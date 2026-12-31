package datafactory

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Differential oracle for the owner-only rule (D4 round 2, class D): the same shared fixture is built
// twice without the owner's AI records and once with them. Every output a shared viewer (a bound
// admin) can read must be byte-identical between "without" and "with" once paths, clocks and run IDs
// are normalised; the two "without" builds are the control that the check itself is deterministic.
func TestOwnerOnlyDifferentialOracle(t *testing.T) {
	_, docs := loadHospitalGeneralDemoDocs(t)
	if len(docs) < 8 {
		t.Fatalf("need >= 8 demo docs, got %d", len(docs))
	}
	docs = docs[:8]
	docsDir := filepath.Join(safeTempDir(t), "docs")
	if err := os.MkdirAll(docsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, a := range docs {
		md := fmt.Sprintf("# %s\n\n- หมวด: %s\n- แท็ก: %s\n\n%s\n\nเลขที่เอกสาร HDG-%s\n", a.Title, a.Category, strings.Join(a.Tags, ", "), a.Body, a.Code)
		if err := os.WriteFile(filepath.Join(docsDir, "HDG-"+a.Code+".md"), []byte(md), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// An ordinary (non-structured) file gives the folder a hub node for the class H rows.
	if err := os.WriteFile(filepath.Join(docsDir, "readme.txt"), []byte("ordinary folder notes for the shared hub\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	controlA := buildOracleStore(t, docsDir, docs, false)
	controlB := buildOracleStore(t, docsDir, docs, false)
	with := buildOracleStore(t, docsDir, docs, true)

	// Expand requests name every node the owner can see, hidden ones included, so neighbours of
	// owner-only IDs cannot leak through GraphView{IDs}.
	ownerGraph, err := with.store.GraphView(context.Background(), GraphViewOptions{Limit: 2000})
	if err != nil {
		t.Fatal(err)
	}
	var expandIDs []string
	for _, n := range ownerGraph.Nodes {
		expandIDs = append(expandIDs, n.ID)
	}
	sort.Strings(expandIDs)
	assertOracleNotVacuous(t, with, len(docs))
	queries := []string{docs[0].Title, oracleUnmatchedTitle, "VAT 7% satang ledger", "secret-ledger-proj", docs[1].Category}

	checks := []struct {
		row  string
		read func(o *oracleStore) any
	}{
		{"01 GraphView", func(o *oracleStore) any { return must(o.store.GraphView(o.shared, GraphViewOptions{Limit: 2000})) }},
		{"08 GraphView expand hidden+shared IDs", func(o *oracleStore) any {
			return must(o.store.GraphView(o.shared, GraphViewOptions{Limit: 2000, IDs: expandIDs}))
		}},
		{"10 GraphViewStats", func(o *oracleStore) any { return must(o.store.GraphViewStats(o.shared)) }},
		{"04 GraphStats", func(o *oracleStore) any { return must(o.store.GraphStats(o.shared)) }},
		{"11 BuildContextPack", func(o *oracleStore) any {
			var packs []any
			for _, q := range queries {
				packs = append(packs, must(o.store.BuildContextPack(o.shared, q, ContextPackOptions{BudgetTokens: 2400, MaxHops: 2})))
			}
			return packs
		}},
		{"01 Search", func(o *oracleStore) any {
			var hits []any
			for _, q := range queries {
				hits = append(hits, must(o.store.Search(o.shared, q, "", 20)))
			}
			return hits
		}},
		{"07 ListPipelineRuns", func(o *oracleStore) any { return must(o.store.ListPipelineRuns(o.shared, 10)) }},
		{"07 progress callbacks (admin-run pipeline)", func(o *oracleStore) any { return o.progress }},
		{"13 ListBotRoles before an admin rebuild", func(o *oracleStore) any { return must(o.store.ListBotRoles(o.shared)) }},
		{"13 GetBotRole", func(o *oracleStore) any {
			r, ok, err := o.store.GetBotRole(o.shared, "erp_accountant")
			return []any{r, ok, errString(err)}
		}},
		{"13 ListFineTuneRuns", func(o *oracleStore) any { return must(o.store.ListFineTuneRuns(o.shared, "", 20)) }},
		{"15 LearnedFiles", oracleLearned},
		{"05 BuildRoleDataset", func(o *oracleStore) any {
			ds, err := o.store.BuildRoleDataset(o.shared, "erp_accountant")
			train, _ := os.ReadFile(ds.TrainFile)
			valid, _ := os.ReadFile(ds.ValidFile)
			return []any{ds, errString(err), string(train), string(valid)}
		}},
		{"13 ListBotRoles after an admin rebuild", func(o *oracleStore) any { return must(o.store.ListBotRoles(o.shared)) }},
		{"14 owner dataset build between an admin build and its read", func(o *oracleStore) any {
			ds, err := o.store.BuildRoleDataset(o.shared, "erp_accountant")
			if _, oErr := o.store.BuildRoleDataset(context.Background(), "erp_accountant"); oErr != nil {
				return oErr.Error()
			}
			train, _ := os.ReadFile(ds.TrainFile)
			valid, _ := os.ReadFile(ds.ValidFile)
			return []any{errString(err), string(train), string(valid)}
		}},
		{"06 ListBenchmarkRuns", func(o *oracleStore) any {
			runs, err := o.store.ListBenchmarkRuns(o.shared, "erp_accountant", 10)
			return []any{benchProj(runs), errString(err)}
		}},
		{"06 ListBenchmarkRuns file fallback", func(o *oracleStore) any {
			// An empty DB beside the last report file reaches the file path without deleting history.
			fresh := NewStore(o.spare)
			defer fresh.Close()
			for _, name := range []string{"benchmark_report.json", "benchmark_report.shared.json"} {
				if raw, err := os.ReadFile(filepath.Join(o.store.Root, name)); err == nil {
					if err := os.WriteFile(filepath.Join(fresh.Root, name), raw, 0o600); err != nil {
						return err.Error()
					}
				}
			}
			runs, err := fresh.ListBenchmarkRuns(o.shared, "erp_accountant", 10)
			return []any{benchProj(runs), errString(err)}
		}},
		{"12 upgrade from 67e2ed370, before any rebuild", func(o *oracleStore) any { return o.upgraded }},
		// Last: the handlers' collect, import and export rewrite train files under the root.
		{"09 collect/import/export counts", func(o *oracleStore) any {
			col, cErr := o.store.Collect(o.home)
			imp, iErr := o.store.ImportBytes("empty.json", []byte("[]"))
			exp, eErr := o.store.Export()
			return []any{col.ForView(o.shared), imp.ForView(o.shared), exp.ForView(o.shared), errString(cErr), errString(iErr), errString(eErr)}
		}},
	}
	for _, c := range checks {
		t.Run(c.row, func(t *testing.T) {
			a, b, w := oracleJSON(controlA, c.read(controlA)), oracleJSON(controlB, c.read(controlB)), oracleJSON(with, c.read(with))
			if a != b {
				t.Fatalf("control builds differ, oracle cannot judge this row: %q vs %q", around(a, firstDiff(a, b)), around(b, firstDiff(a, b)))
			}
			if a != w {
				t.Errorf("shared view changes when owner-only records exist:\nwithout: %s\nwith:    %s\nfirst diff at byte %d: %q vs %q",
					clip(a), clip(w), firstDiff(a, w), around(a, firstDiff(a, w)), around(w, firstDiff(a, w)))
			}
		})
	}

	// Class F with real concurrency: owner dataset builds race the admin's benchmark reads.
	t.Run("14 owner builds running while the admin benchmarks", func(t *testing.T) {
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = with.store.BuildRoleDataset(context.Background(), "erp_accountant")
				}
			}
		}()
		defer func() { close(stop); <-done }()
		chat := func(_ context.Context, _, _, _ string, _ float64) (string, error) { return "ok", nil }
		for i := range 8 {
			rep, err := with.store.RunThreeWayBenchmark(with.shared, BenchmarkOptions{RoleID: "erp_accountant", MaxSamples: 3, FineTunedModel: "shared-compare"}, chat)
			if err != nil {
				t.Fatal(err)
			}
			if raw, _ := json.Marshal(rep.Cases); strings.Contains(string(raw), "Owner ") {
				t.Fatalf("admin benchmark %d carries owner samples: %s", i, clip(string(raw)))
			}
		}
	})

	// Must still pass (class H): a shared change with summarization off keeps the hub's AI summary.
	t.Run("16 shared change with summarization off keeps the AI hub summary", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(docsDir, "readme.txt"), []byte("ordinary folder notes, edited\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := controlA.store.RunWorkflowPipeline(controlA.shared, PipelineOptions{HomeDir: controlA.home, Roots: []string{docsDir}, IncludeDisk: true}); err != nil {
			t.Fatal(err)
		}
		if s := oracleHubSummary(t, controlA); !strings.HasPrefix(s, "[AI] ") {
			t.Fatalf("hub summary after a shared change with summarization off: %q", s)
		}
	})
}

// benchProj keeps what a benchmark run shows apart from timing: role, model, scope and case text.
func benchProj(runs []BenchmarkReport) []string {
	out := []string{}
	for _, r := range runs {
		raw, _ := json.Marshal(r.Cases)
		out = append(out, fmt.Sprintf("%s|%s|%t|%s", r.RoleID, r.BaseModel, r.SharedView, oracleNumRE.ReplaceAllString(string(raw), "")))
	}
	return out
}

func oracleLearned(o *oracleStore) any {
	f, n, err := o.store.LearnedFiles(o.shared, 50)
	return []any{f, n, errString(err)}
}

// oracleHubSummary reads the docs folder's community hub summary.
func oracleHubSummary(t *testing.T, o *oracleStore) string {
	t.Helper()
	db, err := o.store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if err := db.QueryRow(`SELECT summary FROM gv_nodes WHERE kind = 'community' AND label = 'docs'`).Scan(&s); err != nil {
		t.Fatalf("docs hub: %v", err)
	}
	return s
}

const oracleUnmatchedTitle = "ระเบียบลับการขึ้นเงินเดือนผู้บริหาร"

type oracleStore struct {
	store    *Store
	root     string
	home     string
	shared   context.Context
	progress []PipelineRun
	spare    string // empty root for the file fallback row
	upgraded any    // admin outputs right after the pre-split DB was reopened
}

func buildOracleStore(t *testing.T, docsDir string, docs []demoPackArticle, withOwner bool) *oracleStore {
	t.Helper()
	owner := context.Background()
	o := &oracleStore{root: safeTempDir(t), home: safeTempDir(t), spare: safeTempDir(t), shared: ViewAs(owner, false)}
	o.store = NewStore(o.root)
	t.Cleanup(func() { _ = o.store.Close() })
	confirmTestPipelineRoots(t, owner, o.store, docsDir)
	if _, err := o.store.ListBotRoles(owner); err != nil { // seeds the default roles
		t.Fatal(err)
	}
	seedFineTunedRole(t, o.store, "erp_accountant", "qwen3.5:4b-q4_K_M")

	if withOwner {
		a0, a1 := docs[0], docs[1]
		if _, err := o.store.Save("claude-ai", "owner-qa-1", []ParsedMessage{
			{Role: "user", Text: "สวัสดีค่ะ อยากสอบถามเรื่อง " + a0.Q + " ขอรายละเอียดหน่อยนะคะ"},
			{Role: "assistant", Text: fmt.Sprintf("%s เพิ่มเติมเฉพาะเจ้าของ งานลับฝ่ายบุคคล\n\nอ้างอิง: %s %s", a0.Body, a0.Code, a0.Title)},
			{Role: "user", Text: "ขอถามต่ออีกเรื่องค่ะ เรื่องการขึ้นเงินเดือนผู้บริหารเป็นอย่างไร"},
			{Role: "assistant", Text: "ฝ่ายบุคคลและฝ่ายการเงินพิจารณาร่วมกันทุกไตรมาส ตามระเบียบลับ\n\nอ้างอิง: QX-77 " + oracleUnmatchedTitle},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := o.store.Save("claude-ai", "owner-qa-2", []ParsedMessage{
			{Role: "user", Text: "ขอสอบถามเรื่อง " + a1.Q + " ด้วยค่ะ"},
			{Role: "assistant", Text: fmt.Sprintf("%s\n\nอ้างอิง: %s %s", a1.Body, a1.Code, a1.Title)},
		}); err != nil {
			t.Fatal(err)
		}
		cwd := "/Users/owner/secret-ledger-proj"
		var msgs []ParsedMessage
		for i := range 6 {
			msgs = append(msgs,
				ParsedMessage{Role: "user", Text: fmt.Sprintf("Owner question %d: compute VAT 7%% in integer satang for ledger invoice %d", i, 1000+i), CWD: &cwd},
				ParsedMessage{Role: "assistant", Text: fmt.Sprintf("Owner answer %d: base %d00 satang, VAT 7%% = %d satang, post to ledger WHT payable", i, 1000+i, 7*(1000+i)), CWD: &cwd})
		}
		if _, err := o.store.Save("claude-code", "owner-erp", msgs); err != nil {
			t.Fatal(err)
		}
	}

	opts := PipelineOptions{
		HomeDir:            o.home,
		Roots:              []string{docsDir},
		IncludeDisk:        true,
		IncludeSessions:    true,
		BuildSemanticLinks: true,
		SummarizeTopN:      6,
		SummarizeFunc: func(_ context.Context, _, user string) (string, error) {
			return "สรุปชุมชน " + shortSHA256(user), nil
		},
	}
	runPipeline := func(ctx context.Context) {
		t.Helper()
		run, err := o.store.RunWorkflowPipeline(ctx, opts)
		if err != nil || run.Status != "completed" {
			t.Fatalf("RunWorkflowPipeline: status=%s err=%v %s", run.Status, err, run.Error)
		}
	}
	runPipeline(owner)

	db, err := o.store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	if withOwner {
		var docID string
		if err := db.QueryRow(`SELECT id FROM gv_nodes WHERE kind='file' ORDER BY id LIMIT 1`).Scan(&docID); err != nil {
			t.Fatal(err)
		}
		if err := o.store.UpsertMemoryNode(owner, "task_memory:owner-task:1", "บันทึกงานลับของเจ้าของ",
			"เจ้าของจดว่าเอกสารนี้ต้องแก้เรื่องเงินเดือนผู้บริหาร", "บันทึกลับ", []string{docID}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := o.store.RunThreeWayBenchmark(owner, BenchmarkOptions{RoleID: "erp_accountant", MaxSamples: 3},
			func(_ context.Context, _, _, _ string, _ float64) (string, error) {
				return "ยอดฐาน satang VAT 7% ledger WHT payable", nil
			}); err != nil {
			t.Fatalf("owner benchmark: %v", err)
		}
	}

	// Simulate a DB built at 67e2ed370: community summaries written by the old summariser (from
	// packs that could carry owner-derived text), in the owner's DB a session-derived project node
	// under a shared-looking ID, one FTS table and none of the split's columns. Reopening must
	// narrow every such row to the owner without deleting any of them.
	tag := "shared"
	if withOwner {
		tag = "owner secret-ledger-proj"
		if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, updated_at)
			VALUES ('project:legacy', 'community', 'secret-ledger-proj', '', 'claude-code', 'legacy', 'legacy', '2026-01-01T00:00:00Z')`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`UPDATE gv_nodes SET summary = '[AI] legacy ' || ? WHERE kind = 'community'`, tag); err != nil {
		t.Fatal(err)
	}
	if withOwner {
		// Class E forms: an owner-derived citation between two shared files, and raw HDG rows from
		// before the Thai entity upgrade whose source file is gone.
		var a, b string
		if err := db.QueryRow(`SELECT min(id), max(id) FROM gv_nodes WHERE kind = 'file'`).Scan(&a, &b); err != nil {
			t.Fatal(err)
		}
		const at = "2026-01-01T00:00:00Z"
		raw := "# HDG-OWN-01 " + oracleUnmatchedTitle + "\n\n- หมวด: การเงินและบัญชี\n- หน่วยงาน: ฝ่ายบุคคล\n- แท็ก: HDG-OWN-01\n\nให้ใช้แบบฟอร์ม HR-SEC-01 และดูประกอบ HDG-OWN-02 อนุมัติโดยผู้อำนวยการฝ่าย"
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES (?, ?, 'CITES', 1, ?)`, []any{a, b, at}},
			{`INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, updated_at) VALUES
				('folder:owner-raw', 'folder', 'owner-raw-docs', '/nonexistent/owner-raw-docs', '', '', '', ?),
				('file:owner-raw', 'file', 'HDG-OWN-01.md', '/nonexistent/owner-raw-docs/HDG-OWN-01.md', '', ?, '', ?),
				('chunk:file:owner-raw:0', 'chunk', 'chunk 0', '/nonexistent/owner-raw-docs/HDG-OWN-01.md', '', ?, '', ?)`, []any{at, raw, at, raw, at}},
			{`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
				('folder:owner-raw', 'file:owner-raw', 'CONTAINS', 1, ?), ('file:owner-raw', 'chunk:file:owner-raw:0', 'CONTAINS', 1, ?)`, []any{at, at}},
		} {
			if _, err := db.Exec(q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, q := range []string{
		`INSERT INTO gv_fts(node_id, label, content, summary) SELECT node_id, label, content, summary FROM gv_fts_owner`,
		`DROP TABLE gv_fts_owner`,
		`ALTER TABLE gv_nodes DROP COLUMN owner_legacy`,
		`ALTER TABLE gv_edges DROP COLUMN owner_legacy`,
		`ALTER TABLE gv_pipeline_runs DROP COLUMN owner_counts_json`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("simulate pre-split DB: %s: %v", q, err)
		}
	}
	for _, q := range []string{ // the round 3 columns, absent at 67e2ed370
		`ALTER TABLE gv_bot_roles DROP COLUMN shared_train_examples`,
		`ALTER TABLE gv_bot_roles DROP COLUMN shared_valid_examples`,
		`ALTER TABLE gv_finetune_runs DROP COLUMN shared_view`,
	} {
		_, _ = db.Exec(q)
	}
	before := oracleRowCounts(t, db)
	_ = o.store.Close()
	o.store = NewStore(o.root)
	if db, err = o.store.openGraphDB(); err != nil {
		t.Fatal(err)
	}
	if err := o.store.RecoverInterruptedJobs(owner); err != nil { // the daemon's startup step
		t.Fatal(err)
	}
	if after := oracleRowCounts(t, db); after != before {
		t.Errorf("upgrade changed row counts: before %v after %v", before, after)
	}
	var packs, hits []any
	for _, q := range []string{docs[0].Title, oracleUnmatchedTitle, "secret-ledger-proj"} {
		packs = append(packs, must(o.store.BuildContextPack(o.shared, q, ContextPackOptions{BudgetTokens: 2400, MaxHops: 2})))
		hits = append(hits, must(o.store.Search(o.shared, q, "", 20)))
	}
	o.upgraded = []any{
		must(o.store.GraphView(o.shared, GraphViewOptions{Limit: 2000})),
		must(o.store.GraphViewStats(o.shared)),
		must(o.store.GraphStats(o.shared)),
		must(o.store.ListPipelineRuns(o.shared, 10)),
		must(o.store.ListBenchmarkRuns(o.shared, "", 10)),
		must(o.store.ListBotRoles(o.shared)),
		must(o.store.ListFineTuneRuns(o.shared, "", 20)),
		oracleLearned(o),
		packs, hits,
	}

	opts.OnProgress = func(r PipelineRun) { o.progress = append(o.progress, r) }
	runPipeline(o.shared) // an admin-started run: the daemon marks its context shared
	opts.OnProgress = nil
	runPipeline(owner)

	chat := func(_ context.Context, _, _, _ string, _ float64) (string, error) {
		return "ยอดฐาน satang VAT 7% ledger WHT payable", nil
	}
	// Derived checkpoints are owner-only (owner, 12-12): an admin naming one is refused, so it compares a plain model.
	if _, err := o.store.RunThreeWayBenchmark(o.shared, BenchmarkOptions{RoleID: "erp_accountant", MaxSamples: 3, FineTunedModel: o.store.DerivedModelTag("erp_accountant")}, chat); err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("admin benchmark naming the owner checkpoint: want refusal, got %v", err)
	}
	if _, err := o.store.RunThreeWayBenchmark(o.shared, BenchmarkOptions{RoleID: "erp_accountant", MaxSamples: 3, FineTunedModel: "shared-compare"}, chat); err != nil {
		t.Fatalf("admin benchmark: %v", err)
	}
	saveFineTuneRun(o.shared, db, FineTuneRun{ID: "ft-oracle-shared", RoleID: "erp_accountant", Method: "lora", BaseModel: "base", Status: "completed", StartedAt: "2026-12-12T00:00:00Z"})
	if withOwner {
		// Owner activity after the split: class C (feedback, fine-tune history, an owner dataset build),
		// class F (the owner's benchmark report written after the admin's) and class H (a new session).
		if _, err := o.store.RecordRoleFeedback(owner, "erp_accountant", "Owner question: VAT 7% for the secret ledger", "Owner answer: post to ledger WHT payable in satang", "qwen"); err != nil {
			t.Fatal(err)
		}
		saveFineTuneRun(owner, db, FineTuneRun{ID: "ft-oracle-owner", RoleID: "erp_accountant", Method: "lora", BaseModel: "base", Status: "completed", TrainExamples: 4, ValidExamples: 2, StartedAt: "2026-12-12T01:00:00Z"})
		if _, err := o.store.RunThreeWayBenchmark(owner, BenchmarkOptions{RoleID: "erp_accountant", MaxSamples: 3}, chat); err != nil {
			t.Fatalf("owner benchmark: %v", err)
		}
		if _, err := o.store.Save("claude-ai", "owner-qa-3", []ParsedMessage{
			{Role: "user", Text: "อีกคำถามลับของเจ้าของเรื่อง " + docs[2].Q},
			{Role: "assistant", Text: docs[2].Body + "\n\nอ้างอิง: " + docs[2].Code},
		}); err != nil {
			t.Fatal(err)
		}
	}
	opts.SummarizeFunc, opts.SummarizeTopN = nil, 0 // class H: summarization off
	runPipeline(owner)
	return o
}

// assertOracleNotVacuous fails when equal outputs would only mean an empty admin view: after the
// rebuild the admin must see every shared document again, no pre-split summary, and the legacy
// row nobody rebuilt must still exist, hidden but not deleted.
func assertOracleNotVacuous(t *testing.T, o *oracleStore, docCount int) {
	t.Helper()
	v, err := o.store.GraphView(o.shared, GraphViewOptions{Limit: 2000})
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, n := range v.Nodes {
		if n.Kind == "file" {
			files++
		}
		if strings.Contains(n.Summary, "[AI] legacy") || n.ID == "project:legacy" {
			t.Errorf("pre-split row still visible to admin after rebuild: %s %q", n.ID, n.Summary)
		}
	}
	if files < docCount {
		t.Errorf("admin sees %d file nodes after rebuild, want >= %d", files, docCount)
	}
	if lf, _, err := o.store.LearnedFiles(o.shared, 50); err != nil || len(lf) < docCount {
		t.Errorf("admin lists %d learned files, want >= %d: %v", len(lf), docCount, err)
	}
	if s := oracleHubSummary(t, o); !strings.HasPrefix(s, "[AI] ") {
		t.Errorf("docs hub lost its AI summary on a run with summarization off: %q", s)
	}
	if runs, err := o.store.ListFineTuneRuns(o.shared, "", 20); err != nil || !strings.Contains(fmt.Sprint(runs), "ft-oracle-shared") {
		t.Errorf("admin lost its own fine-tune run: %v %v", runs, err)
	}
	db, err := o.store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var legacy int
	if err := db.QueryRow(`SELECT owner_legacy FROM gv_nodes WHERE id = 'project:legacy'`).Scan(&legacy); err != nil || legacy != 1 {
		t.Errorf("project:legacy should survive as owner-only: legacy=%d err=%v", legacy, err)
	}
}

// oracleRowCounts counts the tables the demo install checks across an upgrade.
func oracleRowCounts(t *testing.T, db *sql.DB) [4]int {
	t.Helper()
	var n [4]int
	for i, tbl := range []string{"gv_nodes", "gv_edges", "gv_fts", "gv_benchmark_runs"} {
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n[i]); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

func must[T any](v T, err error) any {
	if err != nil {
		return "error: " + err.Error()
	}
	return v
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

var (
	oracleTimeRE = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
	oracleHashRE = regexp.MustCompile(`obserp-df-[0-9a-f]+|ft-\d+-[0-9a-f]+`) // per-root model names and run ids
	oracleNumRE  = regexp.MustCompile(`"[a-z_]+":-?[0-9][0-9.eE+-]*,?`)
	oracleDurRE  = regexp.MustCompile(`"(duration_ms|id)":("[^"]*"|\d+)`)
)

func oracleJSON(o *oracleStore, v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "marshal: " + err.Error()
	}
	s := strings.ReplaceAll(string(raw), o.root, "<ROOT>")
	s = strings.ReplaceAll(s, o.home, "<HOME>")
	s = oracleTimeRE.ReplaceAllString(s, "<T>")
	s = oracleHashRE.ReplaceAllString(s, "<H>")
	return oracleDurRE.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, `"id":"pipe-`) || strings.HasPrefix(m, `"id":"bench`) || strings.HasPrefix(m, `"duration_ms"`) {
			return strings.SplitN(m, ":", 2)[0] + ":<X>"
		}
		return m
	})
}

func firstDiff(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func around(s string, i int) string {
	lo, hi := max(0, i-120), min(len(s), i+160)
	return s[lo:hi]
}

func clip(s string) string {
	if len(s) > 600 {
		return s[:600] + "…"
	}
	return s
}
