package datafactory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// A file whose digest ID holds a 13-digit run that passes the national-ID checksum is still indexed: the
// digest is server-made (item 271; about one file in 5,000, so TestPipelineRootTrust failed 1 run in 25).
func TestDigestNodeIDIsIndexed(t *testing.T) {
	root, err := filepath.EvalSymlinks(safeTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	name := ""
	for i := range 200000 {
		n := fmt.Sprintf("note-%d.md", i)
		if phiguard.ScreenRow("file:"+shortSHA256(filepath.Join(root, n))) != nil {
			name = n
			break
		}
	}
	if name == "" {
		t.Fatal("no file name gives an ID-shaped digest")
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte("a shared note\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(safeTempDir(t))
	t.Cleanup(func() { _ = s.Close() })
	confirmTestPipelineRoots(t, t.Context(), s, root)
	if r, err := s.RunWorkflowPipeline(t.Context(), PipelineOptions{HomeDir: safeTempDir(t), Roots: []string{root}, IncludeDisk: true}); err != nil || r.Status != "completed" {
		t.Fatalf("run: status=%s err=%v %s", r.Status, err, r.Error)
	}
	db, err := s.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE kind = 'file' AND label = ?`, name).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%s indexed %d times, err %v; want once", name, n, err)
	}

	// An ID that carries a name is still read by the gate.
	for _, id := range []string{"session:claude:3310171994291", "ocr:3310171994291cd8", "file:3310171994291cd8-x"} {
		if _, ok := gateNodeID(id).(string); !ok {
			t.Errorf("gateNodeID(%q) is opaque; only a digest ID may be", id)
		}
	}
	if _, ok := gateNodeID("owner:chunk:file:3310171994291cd8:2").(phiguard.OpaqueText); !ok {
		t.Error("a digest chunk ID is screened as text")
	}
}

// idShapedDigest returns prefix+shortSHA256(seed-i) for the first i whose ID the gate reads as a national ID.
func idShapedDigest(t *testing.T, prefix, seed string) (id, src string) {
	t.Helper()
	for i := range 400000 {
		src = fmt.Sprintf("%s-%d", seed, i)
		if id = prefix + shortSHA256(src); phiguard.ScreenRow(id) != nil {
			return id, src
		}
	}
	t.Fatalf("no %s digest is ID-shaped", prefix)
	return "", ""
}

// Digest IDs the server made pass every graph path that reads or writes them, not only the indexer's
// writes (item 271 landing fix 2: hydrate blocked a context pack). Name-carrying IDs and note text stay screened.
func TestDigestNodeIDsPassEveryGraphPath(t *testing.T) {
	ctx := t.Context()
	const natID = "3310171994291" // checksum-valid
	if phiguard.ScreenRow(natID) == nil {
		t.Fatal("fixture national ID is not read as one")
	}
	fileID, _ := idShapedDigest(t, "file:", "note")
	folderID, _ := idShapedDigest(t, "folder:", "dir")
	commID, _ := idShapedDigest(t, "community:", "hub")
	legacyID, _ := idShapedDigest(t, "file:", "legacy")
	var sum string // a full sha256 holding an ID-shaped run
	for i := 0; sum == ""; i++ {
		h := sha256.Sum256(fmt.Appendf(nil, "body-%d", i))
		if hx := hex.EncodeToString(h[:]); phiguard.ScreenRow(hx) != nil {
			sum = hx
		}
	}

	s := NewStore(safeTempDir(t))
	t.Cleanup(func() { _ = s.Close() })
	db, err := s.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	// Write: nodes, FTS and an edge. No vectors, so the pack must hydrate both nodes.
	if err := flushNodesBatch(ctx, db, []GraphNode{
		{ID: fileID, Kind: "file", Label: "zebra.md", Path: "/nonexistent/zebra.md", Content: "zebra marker note", SHA256: sum, UpdatedAt: now},
		{ID: folderID, Kind: "folder", Label: "plains", Path: "/nonexistent", Content: "a folder", UpdatedAt: now},
		{ID: commID, Kind: "community", Label: "herd", Content: "herd hub", UpdatedAt: now},
	}); err != nil {
		t.Fatalf("write digest nodes: %v", err)
	}
	if err := flushEdgesBatch(ctx, db, []GraphEdge{{SrcID: fileID, DstID: folderID, Relation: "CONTAINED_IN", Weight: 1, UpdatedAt: now}}); err != nil {
		t.Fatalf("write digest edge: %v", err)
	}

	// Read: search, graph expansion and hydrate.
	pack, err := s.BuildContextPack(ctx, "zebra marker", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1})
	if err != nil {
		t.Fatalf("context pack: %v", err)
	}
	got := map[string]bool{}
	for _, n := range pack.Nodes {
		got[n.ID] = true
	}
	if !got[fileID] || !got[folderID] || pack.GraphExpanded < 1 {
		t.Fatalf("pack lost digest nodes: file=%v folder=%v expanded=%d", got[fileID], got[folderID], pack.GraphExpanded)
	}

	// Write: a community summary reset.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resetCommunitySummaryTx(ctx, tx, commID, "herd", now); err != nil {
		_ = tx.Rollback()
		t.Fatalf("reset community summary: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Write: a task step stores the IDs it retrieved.
	task, err := s.CreateLongTermTask(ctx, CreateTaskInput{Title: "zebra", Goal: "zebra marker",
		Steps: []TaskStepInput{{Title: "find zebra", Query: "zebra marker"}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task, err = s.RunLongTermTask(ctx, task.ID, nil, nil); err != nil || task.Status != "completed" {
		t.Fatalf("task: status=%s err=%v", task.Status, err)
	}

	// Write: the legacy Thai KB upgrade adds a category hub and links it.
	cat := ""
	for i := 0; cat == ""; i++ {
		if c := fmt.Sprintf("หมวดทดสอบ %d", i); phiguard.ScreenRow("community:cat:"+shortSHA256(c)) != nil {
			cat = c
		}
	}
	catID := "community:cat:" + shortSHA256(cat)
	doc := "# HDG-TST-01 ระเบียบทดสอบ\n\n- หมวด: " + cat + "\n- หน่วยงาน: ฝ่ายทดสอบ\n- แท็ก: HDG-TST-01\n\nให้ใช้แบบฟอร์มทดสอบ"
	if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, content, updated_at, owner_legacy) VALUES(?, 'file', 'HDG-TST-01.md', '/nonexistent/HDG-TST-01.md', ?, ?, 1)`, legacyID, doc, now); err != nil {
		t.Fatal(err)
	}
	upgradeLegacyThaiKnowledgeNodes(ctx, db)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gv_edges WHERE src_id = ? AND dst_id = ?`, legacyID, catID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("legacy category link %s -> %s: %d rows, err %v", legacyID, catID, n, err)
	}

	// Negative: a national ID in note text, or in an ID that carries a name, is still refused.
	if err := flushNodesBatch(ctx, db, []GraphNode{{ID: "file:" + shortSHA256("x"), Kind: "file", Label: "x.md", Content: "patient " + natID, UpdatedAt: now}}); err == nil {
		t.Error("a national ID in note text was written")
	}
	if phiguard.ScreenRow(gateNodeIDs([]string{fileID, folderID})...) != nil || phiguard.ScreenRow(gateNodeIDs([]string{fileID, "ocr:" + natID})...) == nil {
		t.Error("gateNodeIDs must pass digest IDs and screen name-carrying ones")
	}
	if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, content, updated_at) VALUES(?, 'ocr', 'scan', 'zebra marker scan', ?)`, "ocr:"+natID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_fts(node_id, label, content, summary) VALUES(?, 'scan', 'zebra marker scan', '')`, "ocr:"+natID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BuildContextPack(ctx, "zebra marker", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1}); err == nil || !strings.Contains(err.Error(), "hydrate graph nodes") {
		t.Errorf("a name-carrying ID holding a national ID was read past the gate: %v", err)
	}
}
