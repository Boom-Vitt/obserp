package datafactory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPatientIdentifiersRedactedBeforeGraphEmbeddingAndLegacyRecall(t *testing.T) {
	store := NewStore(safeTempDir(t))
	t.Cleanup(func() { _ = store.Close() })
	raw := "H.N. no. ๖๖-๑๒๓๔/๕ AN:2026/876 patient@example.test เลขบัตรประชาชน 1-0000-00000-00-1 BEARER " + strings.Repeat("X", 28)
	want := "[REDACTED_HN] [REDACTED_HN] [REDACTED_EMAIL] เลขบัตรประชาชน [REDACTED_ID] BEARER [REDACTED]"
	if got := Redact(raw); got != want || Redact(got) != want {
		t.Fatalf("unexpected redaction %q", got)
	}
	const benign = "an 800-bed hospital; supplier Tax ID 0105559012342; total 1,234.56"
	if Redact(benign) != benign {
		t.Fatal("masked non-patient accounting data")
	}
	// Text Check lets through must still be redacted before embedding and storage.
	passRaw := "billing@example.test BEARER " + strings.Repeat("Y", 28)
	passWant := "[REDACTED_EMAIL] BEARER [REDACTED]"
	embed := func(_ context.Context, texts []string) ([][]float32, string, bool) {
		if len(texts) != 1 || strings.Count(texts[0], passWant) != 3 {
			t.Fatal("embedder received unredacted label, summary or content")
		}
		return nil, "", false
	}
	if err := store.UpsertMemoryNode(t.Context(), "sample", "Invoice "+raw, raw, raw, nil, embed); err == nil {
		t.Fatal("patient identifiers reached the graph store")
	}
	if err := store.UpsertMemoryNode(t.Context(), "sample", "Invoice "+passRaw, passRaw, passRaw, nil, embed); err != nil {
		t.Fatal(err)
	}
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"gv_nodes", "gv_fts_owner"} { // memory nodes are owner-only, so their search text is in gv_fts_owner
		var label, content, summary string
		if err := db.QueryRow("SELECT label, content, summary FROM "+table).Scan(&label, &content, &summary); err != nil {
			t.Fatal(err)
		}
		wantSummary := passWant
		if table == "gv_fts_owner" {
			wantSummary = ftsSummaryText("Invoice "+passWant, passWant, passWant)
		}
		if label != "Invoice "+passWant || content != passWant || summary != wantSummary {
			t.Fatalf("%s stored unredacted text", table)
		}
	}
	if _, err := db.Exec("UPDATE gv_nodes SET content = ? WHERE id = 'sample'", "Legacy invoice "+raw); err != nil {
		t.Fatal(err)
	}
	pack, err := store.BuildContextPack(t.Context(), "Invoice", ContextPackOptions{})
	if err != nil || !strings.Contains(pack.FormattedPrompt, "Legacy invoice "+want) {
		t.Fatalf("legacy graph content not safely recalled: %v", err)
	}
}

func TestGraphVectorPipelineIncrementalAndBudgetedContext(t *testing.T) {
	tmp := safeTempDir(t)
	store := NewStore(filepath.Join(tmp, "df"))
	defer func() { _ = store.Close() }()

	home := filepath.Join(tmp, "home")
	projA := filepath.Join(home, "obserp-app")
	projSecret := filepath.Join(home, "client-secret")
	ocrDir := filepath.Join(home, "thai-ocr-train")
	_ = os.MkdirAll(projA, 0o755)
	_ = os.MkdirAll(projSecret, 0o755)
	_ = os.MkdirAll(ocrDir, 0o755)

	// Workspace files: Go service, Thai VAT doc with a synthetic secret, binary guard, CSV dataset, excluded secret.
	goSrc := "package finance\n\n// ComputeSatangVAT calculates exact integer satang VAT 7% for Cream Ledger.\nfunc ComputeSatangVAT(subtotal int64) int64 {\n\treturn (subtotal * 7) / 100\n}\n"
	syntheticKey := "sk-" + "1234567890" + "abcdefghijklmnop"
	thaiDoc := "# คู่มือคำนวณภาษีมูลค่าเพิ่ม และใบกำกับภาษี\nระบบ obserp จัดเก็บราคาเป็นสตางค์และเชื่อมฐานข้อมูล local postgres\nAPI Key example: " + syntheticKey + "\n"
	csvData := "month,revenue_satang,tax_satang\n2026-10,100000,7000\n2026-11,150000,10500\n"
	_ = os.WriteFile(filepath.Join(projA, "vat_calc.go"), []byte(goSrc), 0o600)
	_ = os.WriteFile(filepath.Join(projA, "thai_tax_guide.md"), []byte(thaiDoc), 0o600)
	_ = os.WriteFile(filepath.Join(projA, "monthly_tax.csv"), []byte(csvData), 0o600)
	_ = os.WriteFile(filepath.Join(projA, "blob.json"), []byte{0x00, 0x01, 0x02, 'b', 'i', 'n'}, 0o600)
	_ = os.WriteFile(filepath.Join(projSecret, "confidential.txt"), []byte("DO_NOT_INDEX_SECRET_TOKEN"), 0o600)

	if _, err := store.Exclude(projSecret, false); err != nil {
		t.Fatal(err)
	}

	// Synthetic chat session + OCR manifest.
	ts := "2026-11-26T10:00:00Z"
	model := "claude-sonnet-4-5"
	if _, err := store.Save("claude-code", "vat-session-1", []ParsedMessage{
		{Role: "user", Text: "Please audit ComputeSatangVAT integer satang rounding in obserp-app", TS: &ts, Model: &model, CWD: &projA},
		{Role: "assistant", Text: "Verified ComputeSatangVAT in vat_calc.go uses integer division for exact satang.", TS: &ts, Model: &model, CWD: &projA},
	}); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ocrDir, "r1.jpg"), []byte("jpg"), 0o600)
	_ = os.WriteFile(filepath.Join(ocrDir, "train.jsonl"), []byte(`{"image":"r1.jpg","text":"ใบกำกับภาษี 7%"}`+"\n"), 0o600)
	if _, err := store.AddOCR(ocrDir); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	if _, err := store.ConfirmWorkspaceRoots(ctx, []string{projA, ocrDir}); err != nil {
		t.Fatalf("ConfirmWorkspaceRoots: %v", err)
	}

	// 1. Initial 5-stage pipeline pass (hash256 fallback without external embedding model).
	run1, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{projA, ocrDir},
		IncludeDisk:        true,
		IncludeSessions:    true,
		IncludeOCR:         true,
		BuildSemanticLinks: true,
	})
	if err != nil {
		t.Fatalf("RunWorkflowPipeline #1: %v", err)
	}
	if run1.Status != "completed" || run1.NodesWritten < 5 || run1.EdgesWritten < 4 {
		t.Fatalf("unexpected run1 metrics: %+v", run1)
	}
	if run1.EmbedMode != "hash256" {
		t.Fatalf("expected hash256 default embed mode, got %q", run1.EmbedMode)
	}

	stats, err := store.GraphStats(ctx)
	if err != nil {
		t.Fatalf("GraphStats: %v", err)
	}
	if stats.TotalNodes < 5 || stats.TotalEdges < 4 || stats.VectorsIndexed == 0 {
		t.Fatalf("unexpected GraphStats: %+v", stats)
	}

	// Verify secret exclusion and redaction in stored SQLite graph nodes.
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var secretHits int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%DO_NOT_INDEX_SECRET_TOKEN%' OR path LIKE '%client-secret%'`).Scan(&secretHits)
	if secretHits != 0 {
		t.Fatalf("excluded folder leaked into gv_nodes: %d rows", secretHits)
	}
	var rawKeyHits int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%sk-1234567890%'`).Scan(&rawKeyHits)
	if rawKeyHits != 0 {
		t.Fatalf("API key was not redacted in gv_nodes")
	}

	// Verify expected edge types exist.
	for _, rel := range []string{"CONTAINS", "BELONGS_TO", "USES_AGENT"} {
		var cnt int
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE relation = ?`, rel).Scan(&cnt)
		if cnt == 0 {
			t.Fatalf("missing expected edge relation %q", rel)
		}
	}

	// 2. Second pass without file changes skips unchanged files & sessions cleanly.
	run2, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{projA, ocrDir},
		IncludeDisk:        true,
		IncludeSessions:    true,
		IncludeOCR:         true,
		BuildSemanticLinks: true,
	})
	if err != nil {
		t.Fatalf("RunWorkflowPipeline #2: %v", err)
	}
	if run2.SkippedUnchanged == 0 {
		t.Fatalf("expected incremental skip on second run, got %+v", run2)
	}

	// 3. Hybrid ContextPack (Vector + FTS5 + 2-hop Graph) strictly respects short-context BudgetTokens (600) for both EN and TH.
	packEN, err := store.BuildContextPack(ctx, "ComputeSatangVAT Cream Ledger", ContextPackOptions{
		BudgetTokens: 600,
		MaxHops:      2,
	})
	if err != nil {
		t.Fatalf("BuildContextPack EN: %v", err)
	}
	if packEN.UsedTokens > 600 || packEN.VectorHits == 0 || packEN.FTSHits == 0 || packEN.GraphExpanded == 0 || len(packEN.Edges) == 0 {
		t.Fatalf("unexpected EN ContextPack: used=%d vec=%d fts=%d graph=%d edges=%d prompt=%s",
			packEN.UsedTokens, packEN.VectorHits, packEN.FTSHits, packEN.GraphExpanded, len(packEN.Edges), packEN.FormattedPrompt)
	}
	if !strings.Contains(packEN.FormattedPrompt, "ComputeSatangVAT") {
		t.Fatalf("expected ComputeSatangVAT in packed prompt, got %s", packEN.FormattedPrompt)
	}

	packTH, err := store.BuildContextPack(ctx, "ใบกำกับภาษี ภาษีมูลค่าเพิ่ม สตางค์", ContextPackOptions{
		BudgetTokens: 600,
		MaxHops:      2,
	})
	if err != nil {
		t.Fatalf("BuildContextPack TH: %v", err)
	}
	if packTH.UsedTokens > 600 || len(packTH.Nodes) == 0 {
		t.Fatalf("unexpected TH ContextPack: used=%d nodes=%d", packTH.UsedTokens, len(packTH.Nodes))
	}

	// 4. Neural embedder upgrades index to neural:mock-embed and mixes cleanly with query packing.
	mockEmbedder := func(_ context.Context, texts []string) ([][]float32, string, bool) {
		vecs := make([][]float32, len(texts))
		for i, txt := range texts {
			v := make([]float32, 32)
			for j := range v {
				v[j] = 0.05
			}
			if strings.Contains(strings.ToLower(txt), "satang") || strings.Contains(txt, "ใบกำกับภาษี") {
				v[0] = 0.9
				v[1] = 0.4
			} else {
				v[2] = 0.8
			}
			vecs[i] = v
		}
		return vecs, "mock-embed", true
	}

	run3, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{projA, ocrDir},
		IncludeDisk:        true,
		IncludeSessions:    true,
		IncludeOCR:         true,
		BuildSemanticLinks: true,
		Embedder:           mockEmbedder,
	})
	if err != nil {
		t.Fatalf("RunWorkflowPipeline #3 neural: %v", err)
	}
	if run3.EmbedMode != "neural:mock-embed" {
		t.Fatalf("expected neural:mock-embed mode, got %q", run3.EmbedMode)
	}

	packNeural, err := store.BuildContextPack(ctx, "satang tax invoice", ContextPackOptions{
		BudgetTokens: 600,
		MaxHops:      2,
		Embedder:     mockEmbedder,
	})
	if err != nil {
		t.Fatalf("BuildContextPack neural: %v", err)
	}
	if packNeural.EmbedMode != "neural:mock-embed" || packNeural.VectorHits == 0 || packNeural.UsedTokens > 600 {
		t.Fatalf("unexpected neural ContextPack: %+v", packNeural)
	}
}

func TestWorkspaceScanExcludesFilesAndSymlinkRoots(t *testing.T) {
	root := safeTempDir(t)
	store := NewStore(filepath.Join(safeTempDir(t), "store"))
	t.Cleanup(func() { _ = store.Close() })
	nested := filepath.Join(root, "docs")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(root, "private.md"), filepath.Join(nested, "private.md"), filepath.Join(nested, "keep.md")} {
		if err := os.WriteFile(p, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(p) == "private.md" {
			if _, err := store.Exclude(p, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	roots := []string{root}
	if runtime.GOOS != "windows" {
		alias := filepath.Join(safeTempDir(t), "alias")
		if err := os.Symlink(root, alias); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, alias)
	}
	ev, err := store.ScanDiskEvidence(t.Context(), AdvisorOptions{Roots: roots})
	if err != nil || ev.Disk.FilesScanned != 1 || len(ev.Disk.ScannedRoots) != 1 {
		t.Fatalf("advisor files=%d roots=%v err=%v", ev.Disk.FilesScanned, ev.Disk.ScannedRoots, err)
	}
	if err := store.BindWorkspace(t.Context(), "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConfirmWorkspaceRoots(t.Context(), []string{root}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RunWorkflowPipeline(t.Context(), PipelineOptions{Roots: roots, IncludeDisk: true}); err != nil {
		t.Fatal(err)
	}
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var files int
	var name string
	if err := db.QueryRow("SELECT count(*), min(label) FROM gv_nodes WHERE kind='file'").Scan(&files, &name); err != nil || files != 1 || name != "keep.md" {
		t.Fatalf("indexed files=%d name=%q err=%v", files, name, err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{store.Root: 0o700, store.GraphDBFile(): 0o600} {
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != want {
				t.Errorf("mode %s = %o, want %o", path, fi.Mode().Perm(), want)
			}
		}
	}
}

func TestGraphVectorEmbedModeIsolation(t *testing.T) {
	ctx := context.Background()
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()

	// Use 256-dim vectors (same width as hash256) so isolation cannot rely on length mismatch alone.
	sameVec := func(model string) EmbedderFunc {
		return func(_ context.Context, texts []string) ([][]float32, string, bool) {
			vecs := make([][]float32, len(texts))
			for i := range texts {
				v := make([]float32, 256)
				v[0] = 1
				vecs[i] = v
			}
			return vecs, model, true
		}
	}

	if err := store.UpsertMemoryNode(ctx, "task_memory:alpha", "Alpha", "alpha unique body", "alpha", nil, sameVec("model-a")); err != nil {
		t.Fatalf("upsert model-a: %v", err)
	}
	if err := store.UpsertMemoryNode(ctx, "task_memory:beta", "Beta", "beta unique body", "beta", nil, sameVec("model-b")); err != nil {
		t.Fatalf("upsert model-b: %v", err)
	}
	if err := store.UpsertMemoryNode(ctx, "task_memory:gamma", "Gamma", "hash256 fallback ledger term", "gamma", nil, nil); err != nil {
		t.Fatalf("upsert hash256: %v", err)
	}

	// Stage 4 k-NN must not create SIMILAR_TO links across distinct embed_modes.
	home := safeTempDir(t)
	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	if _, err := store.ConfirmWorkspaceRoots(ctx, []string{home}); err != nil {
		t.Fatalf("ConfirmWorkspaceRoots: %v", err)
	}
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{home},
		BuildSemanticLinks: true,
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline: %v", err)
	}
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatalf("openGraphDB: %v", err)
	}
	var simEdges int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE relation = 'SIMILAR_TO'`).Scan(&simEdges); err != nil {
		t.Fatalf("count SIMILAR_TO: %v", err)
	}
	if simEdges != 0 {
		t.Fatalf("expected 0 cross-model SIMILAR_TO edges, got %d", simEdges)
	}

	// Query with model-a (no FTS term matches) must only score model-a nodes, never model-b.
	packA, err := store.BuildContextPack(ctx, "zzzyyyxxxnonexistent", ContextPackOptions{
		IncludeKinds: []string{"task_memory"},
		Embedder:     sameVec("model-a"),
	})
	if err != nil {
		t.Fatalf("BuildContextPack model-a: %v", err)
	}
	if len(packA.Nodes) != 1 || packA.Nodes[0].ID != "task_memory:alpha" {
		t.Fatalf("expected only model-a node, got %+v", packA.Nodes)
	}

	// Query without neural embedder must only score hash256 nodes via vector leg, never 256-dim neural nodes.
	packHash, err := store.BuildContextPack(ctx, "ledger", ContextPackOptions{
		IncludeKinds: []string{"task_memory"},
	})
	if err != nil {
		t.Fatalf("BuildContextPack hash256: %v", err)
	}
	if len(packHash.Nodes) != 1 || packHash.Nodes[0].ID != "task_memory:gamma" {
		t.Fatalf("expected only hash256 node without vector contamination, got %+v", packHash.Nodes)
	}
}

func TestGraphVectorConcurrentWALAccess(t *testing.T) {
	ctx := context.Background()
	dir := safeTempDir(t)
	storeA := NewStore(dir)
	storeB := NewStore(dir)
	defer func() {
		_ = storeA.Close()
		_ = storeB.Close()
	}()

	const workers = 4
	const iters = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)
	for w := 0; w < workers; w++ {
		st := storeA
		if w%2 == 1 {
			st = storeB
		}
		wg.Add(1)
		go func(worker int, s *Store) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				id := fmt.Sprintf("task_memory:w%d:%d", worker, i)
				if err := s.UpsertMemoryNode(ctx, id, "Concurrent Node", "wal stress content", "summary", nil, nil); err != nil {
					errCh <- fmt.Errorf("w=%d i=%d upsert: %w", worker, i, err)
					return
				}
				if _, err := s.BuildContextPack(ctx, "Concurrent", ContextPackOptions{BudgetTokens: 512, MaxHops: 1}); err != nil {
					errCh <- fmt.Errorf("w=%d i=%d pack: %w", worker, i, err)
					return
				}
			}
		}(w, st)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent WAL access error: %v", err)
	}
	stats, err := storeA.GraphStats(ctx)
	if err != nil {
		t.Fatalf("GraphStats: %v", err)
	}
	if stats.TotalNodes != workers*iters {
		t.Fatalf("expected %d nodes, got %d", workers*iters, stats.TotalNodes)
	}
}

func TestPipelineEmptyAndUnconfirmedRootsNeverTouchHomeMarker(t *testing.T) {
	ctx := context.Background()
	fakeHome := safeTempDir(t)
	t.Setenv("HOME", fakeHome)
	docsInHome := filepath.Join(fakeHome, "Documents")
	if err := os.MkdirAll(docsInHome, 0o700); err != nil {
		t.Fatal(err)
	}
	markerFile := filepath.Join(docsInHome, "HOME_MARKER.md")
	if err := os.WriteFile(markerFile, []byte("# Secret Marker\nHOME_MARKER_DO_NOT_READ\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	allowedDir := filepath.Join(safeTempDir(t), "allowed-docs")
	if err := os.MkdirAll(allowedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allowedDir, "ok.md"), []byte("# Allowed\nCONFIRMED_ROOT_DOC\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(filepath.Join(safeTempDir(t), "df-store"))
	defer func() { _ = store.Close() }()
	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}

	var mu sync.Mutex
	var fsEvents []string
	hook := func(op, path string) {
		mu.Lock()
		fsEvents = append(fsEvents, op+":"+path)
		mu.Unlock()
	}
	testScanFSHook.Store(&hook)
	t.Cleanup(func() { testScanFSHook.Store(nil) })

	for _, badOpts := range []PipelineOptions{
		{IncludeDisk: true},
		{},
		{HomeDir: fakeHome, IncludeDisk: true},
	} {
		if _, err := store.RunWorkflowPipeline(ctx, badOpts); !errors.Is(err, ErrScanRootsRequired) {
			t.Fatalf("RunWorkflowPipeline(%+v) = %v, want ErrScanRootsRequired", badOpts, err)
		}
	}
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{Roots: []string{docsInHome}, IncludeDisk: true}); !errors.Is(err, ErrUnconfirmedScanRoot) {
		t.Fatalf("RunWorkflowPipeline(unconfirmed docsInHome) = %v, want ErrUnconfirmedScanRoot", err)
	}

	mu.Lock()
	snapshot := append([]string(nil), fsEvents...)
	mu.Unlock()
	if len(snapshot) != 0 {
		t.Fatalf("refused pipeline calls listed or read filesystem paths: %v", snapshot)
	}

	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var runRows, nodeRows int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_pipeline_runs`).Scan(&runRows); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes`).Scan(&nodeRows); err != nil {
		t.Fatal(err)
	}
	if runRows != 0 || nodeRows != 0 {
		t.Fatalf("expected 0 pipeline run records and 0 nodes after refused runs, got runs=%d nodes=%d", runRows, nodeRows)
	}

	confirmed, err := store.ConfirmWorkspaceRoots(ctx, []string{allowedDir})
	if err != nil || len(confirmed) != 1 {
		t.Fatalf("ConfirmWorkspaceRoots: %v %v", confirmed, err)
	}
	run, err := store.RunWorkflowPipeline(ctx, PipelineOptions{Roots: []string{allowedDir}, IncludeDisk: true})
	if err != nil || run.Status != "completed" {
		t.Fatalf("RunWorkflowPipeline(confirmed) = (%+v, %v)", run, err)
	}
	mu.Lock()
	afterEvents := append([]string(nil), fsEvents...)
	mu.Unlock()
	for _, ev := range afterEvents {
		if strings.Contains(ev, fakeHome) || strings.Contains(ev, "HOME_MARKER") {
			t.Fatalf("confirmed run touched temp HOME marker path: %s", ev)
		}
	}
}

func TestConfirmAndRemoveWorkspaceRootRefusesSubsequentRunWithoutRunRecord(t *testing.T) {
	ctx := context.Background()
	tempDir := filepath.Join(safeTempDir(t), "temp-confirmed")
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "notes.md"), []byte("# Notes\nWITHDRAWN_ROOT_MARKER\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(filepath.Join(safeTempDir(t), "df-store"))
	defer func() { _ = store.Close() }()
	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	confirmed, err := store.ConfirmWorkspaceRoots(ctx, []string{tempDir})
	if err != nil || len(confirmed) != 1 {
		t.Fatalf("ConfirmWorkspaceRoots = (%v, %v)", confirmed, err)
	}
	afterRemove, err := store.RemoveConfirmedWorkspaceRoots(ctx, []string{tempDir})
	if err != nil || len(afterRemove) != 0 {
		t.Fatalf("RemoveConfirmedWorkspaceRoots = (%v, %v), want empty", afterRemove, err)
	}

	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{Roots: []string{tempDir}, IncludeDisk: true}); !errors.Is(err, ErrUnconfirmedScanRoot) {
		t.Fatalf("RunWorkflowPipeline after removing root = %v, want ErrUnconfirmedScanRoot", err)
	}
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var runs int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_pipeline_runs`).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 0 {
		t.Fatalf("expected 0 gv_pipeline_runs rows after removed-root refusal, got %d", runs)
	}
}

func TestPipelineDropsDeletedFiles(t *testing.T) {
	root, err := filepath.EvalSymlinks(safeTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(filepath.Join(safeTempDir(t), "store"))
	t.Cleanup(func() { _ = store.Close() })
	if err := store.BindWorkspace(t.Context(), "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConfirmWorkspaceRoots(t.Context(), []string{root}); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(root, "gone.md")
	for _, p := range []string{gone, filepath.Join(root, "keep.md")} {
		if err := os.WriteFile(p, []byte("ระเบียบการยืม "+filepath.Base(p)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files := func() (n int) {
		if _, err := store.RunWorkflowPipeline(t.Context(), PipelineOptions{Roots: []string{root}, IncludeDisk: true}); err != nil {
			t.Fatal(err)
		}
		db, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("SELECT count(*) FROM gv_nodes WHERE path LIKE ?", "%gone.md%").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := files(); n == 0 {
		t.Fatal("gone.md was never indexed")
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if n := files(); n != 0 {
		t.Fatalf("%d graph nodes still point at the deleted file", n)
	}
}
