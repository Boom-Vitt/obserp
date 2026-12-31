package datafactory

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestGraphViewStatsReadOnlyDomainEntitiesAndEdges(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()

	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	excludedDir := filepath.Join(safeTempDir(t), "secret-docs")
	if err := os.MkdirAll(excludedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	excludedFile := filepath.Join(excludedDir, "secret.md")
	if err := os.WriteFile(store.ExcludeFile(), []byte(excludedDir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at) VALUES
		('folder:docs', 'folder', 'data-factory-docs', '/tmp/data-factory-docs', '', '', ?),
		('community:ocr', 'community', 'OCR', '', '', '', ?),
		('community:cat:fin', 'community', 'การเงินและบัญชี', '', 'หมวดความรู้', 'การเงินและบัญชี', ?),
		('entity:dept:fin', 'entity', 'ฝ่ายการเงิน', '', 'หน่วยงาน', 'ฝ่ายการเงิน', ?),
		('entity:form:pc1', 'entity', 'ใบขอเบิกเงินสดย่อย', '', 'แบบฟอร์ม', 'ใบขอเบิกเงินสดย่อย', ?),
		('entity:secret', 'entity', 'ข้อมูลลับที่ต้องซ่อน', ?, 'หน่วยงานลับ', 'ความลับ', ?),
		('file:pol1', 'file', 'ระเบียบการเบิกเงินสดย่อย', '/tmp/pol1.md', 'ระเบียบ', 'เนื้อหา 1', ?),
		('file:pol2', 'file', 'อำนาจอนุมัติการจ่ายเงิน', '/tmp/pol2.md', 'ระเบียบ', 'เนื้อหา 2', ?),
		('file:dup1', 'file', 'ระเบียบการเบิกเงินสดย่อย', '/tmp/pol1-dup.md', 'ระเบียบ', 'ซ้ำ 1', ?),
		('file:dup2', 'file', 'อำนาจอนุมัติการจ่ายเงิน', '/tmp/pol2-dup.md', 'ระเบียบ', 'ซ้ำ 2', ?),
		('file:secret', 'file', 'เอกสารลับที่ถูกยกเว้น', ?, 'ลับ', 'ลับ', ?)`,
		now, now, now, now, now, excludedFile, now, now, now, now, now, excludedFile, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
		('file:pol1', 'folder:docs', 'CONTAINS', 1.0, ?),
		('file:pol1', 'community:ocr', 'BELONGS_TO', 1.0, ?),
		('file:pol1', 'entity:dept:fin', 'สังกัดหน่วยงาน', 0.95, ?),
		('file:pol1', 'entity:form:pc1', 'ใช้แบบฟอร์ม', 0.92, ?),
		('file:pol1', 'file:pol2', 'อ้างอิงระเบียบ', 1.0, ?),
		('file:dup1', 'file:dup2', 'อ้างอิงระเบียบ', 0.9, ?),
		('file:secret', 'entity:secret', 'สังกัดหน่วยงาน', 1.0, ?)`,
		now, now, now, now, now, now, now); err != nil {
		t.Fatal(err)
	}

	// GraphStats remains minimal for the chat budget path and does not populate view-only slices.
	baseStats, err := store.GraphStats(t.Context())
	if err != nil {
		t.Fatalf("GraphStats: %v", err)
	}
	if len(baseStats.TopEntities) != 0 || len(baseStats.SampleEdges) != 0 {
		t.Fatalf("expected GraphStats to omit view-only fields, got entities=%+v edges=%+v", baseStats.TopEntities, baseStats.SampleEdges)
	}

	// GraphViewStats must execute read-only with zero DB writes.
	if _, err := db.Exec(`PRAGMA query_only = ON`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`PRAGMA query_only = OFF`) })
	var changesBefore int
	if err := db.QueryRow(`SELECT total_changes()`).Scan(&changesBefore); err != nil {
		t.Fatal(err)
	}

	viewStats, err := store.GraphViewStats(t.Context())
	if err != nil {
		t.Fatalf("GraphViewStats: %v", err)
	}
	var changesAfter int
	if err := db.QueryRow(`SELECT total_changes()`).Scan(&changesAfter); err != nil {
		t.Fatal(err)
	}
	if changesAfter != changesBefore {
		t.Fatalf("expected GraphViewStats to perform no writes, total_changes changed %d -> %d", changesBefore, changesAfter)
	}

	if len(viewStats.TopEntities) != 5 {
		t.Fatalf("expected 5 interleaved entities/categories/policies, got %d: %+v", len(viewStats.TopEntities), viewStats.TopEntities)
	}
	for _, ent := range viewStats.TopEntities {
		if strings.Contains(ent.Label, "data-factory-docs") || ent.Label == "OCR" || strings.Contains(ent.Label, "ข้อมูลลับ") || strings.Contains(ent.Label, "เอกสารลับ") {
			t.Fatalf("filtered or excluded chip leaked into TopEntities: %+v", ent)
		}
	}

	if len(viewStats.SampleEdges) != 3 {
		t.Fatalf("expected 3 deduplicated domain SampleEdges, got %d: %+v", len(viewStats.SampleEdges), viewStats.SampleEdges)
	}
	seenEdges := make(map[string]bool)
	for _, ed := range viewStats.SampleEdges {
		if !isDomainRelation(ed.Relation) {
			t.Fatalf("structural relation leaked into SampleEdges: %+v", ed)
		}
		if strings.Contains(ed.SrcLabel, "ลับ") || strings.Contains(ed.DstLabel, "ลับ") {
			t.Fatalf("excluded node leaked into SampleEdges: %+v", ed)
		}
		key := ed.SrcLabel + "|" + ed.Relation + "|" + ed.DstLabel
		if seenEdges[key] {
			t.Fatalf("duplicate sample edge: %+v", ed)
		}
		seenEdges[key] = true
	}

	// GraphViewStats must surface query errors instead of ignoring them.
	_, _ = db.Exec(`PRAGMA query_only = OFF`)
	if _, err := db.Exec(`DROP TABLE gv_edges`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GraphViewStats(t.Context()); err == nil {
		t.Fatal("expected GraphViewStats to return an error when gv_edges is missing")
	}
}

func TestGraphNodeTypeMapping(t *testing.T) {
	for _, tc := range []struct{ kind, id, summary, want string }{
		{"file", "file:a", "", "document"},
		{"ocr", "ocr:a", "", "document"},
		{"chunk", "chunk:a#1", "", "document"},
		{"entity", "entity:dept:fin", "", "department"},
		{"entity", "entity:person:somchai", "", "person"},
		{"entity", "entity:form:pc1", "", "document"},
		{"entity", "entity:product:p1", "", "product"},
		{"entity", "entity:customer:c1", "", "customer"},
		{"entity", "entity:vendor:v1", "", "vendor"},
		{"entity", "entity:account:1100", "", "account"},
		{"entity", "entity:x1", "หน่วยงาน", "department"},
		{"entity", "entity:x2", "ผู้ขาย", "vendor"},
		{"entity", "entity:x3", "ลูกค้า", "customer"},
		{"entity", "entity:x4", "อย่างอื่น", "other"},
		{"community", "community:cat:fin", "หน่วยงาน", "other"},
		{"session", "session:s1", "", "other"},
	} {
		if got := GraphNodeType(tc.kind, tc.id, tc.summary); got != tc.want {
			t.Errorf("GraphNodeType(%q, %q, %q) = %q, want %q", tc.kind, tc.id, tc.summary, got, tc.want)
		}
	}
}

func TestGraphViewHidesExcludedAndRoleHiddenNodes(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	excludedDir := filepath.Join(safeTempDir(t), "secret-docs")
	if err := os.MkdirAll(excludedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	excludedFile := filepath.Join(excludedDir, "secret.md")
	if err := os.WriteFile(store.ExcludeFile(), []byte(excludedDir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at) VALUES
		('entity:dept:fin', 'entity', 'ฝ่ายการเงิน', '', 'หน่วยงาน', 'CONTENT_NEVER_SENT', ?),
		('file:pol1', 'file', 'ระเบียบการเบิกเงินสดย่อย', '/tmp/pol1.md', 'ระเบียบ', '', ?),
		('file:pol2', 'file', 'อำนาจอนุมัติการจ่ายเงิน', '/tmp/pol2.md', 'ระเบียบ', '', ?),
		('file:far', 'file', 'เอกสารไกล', '/tmp/far.md', '', '', ?),
		('file:secret', 'file', 'เอกสารลับที่ถูกยกเว้น', ?, 'ลับ', '', ?),
		('session:s1', 'session', 'บทสนทนาส่วนตัวของเจ้าของ', '', '', '', ?)`,
		now, now, now, now, excludedFile, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
		('file:pol1', 'entity:dept:fin', 'สังกัดหน่วยงาน', 0.9, ?),
		('file:pol1', 'file:pol2', 'อ้างอิงระเบียบ', 1.0, ?),
		('file:pol2', 'file:far', 'อ้างอิงระเบียบ', 0.5, ?),
		('file:secret', 'entity:dept:fin', 'สังกัดหน่วยงาน', 1.0, ?),
		('session:s1', 'file:pol1', 'REFERENCES', 1.0, ?)`, now, now, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA query_only = ON`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`PRAGMA query_only = OFF`) })

	ids := func(r GraphViewResult) string {
		var out []string
		for _, n := range r.Nodes {
			out = append(out, n.ID)
		}
		for _, e := range r.Edges {
			out = append(out, e.Src+">"+e.Dst)
		}
		return strings.Join(out, " ")
	}

	owner, err := store.GraphView(t.Context(), GraphViewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := ids(owner)
	if strings.Contains(got, "file:secret") || !strings.Contains(got, "session:s1") || owner.Total != 5 || len(owner.Edges) != 4 {
		t.Fatalf("owner view = %s (total %d)", got, owner.Total)
	}
	if owner.Nodes[0].ID != "file:pol1" || owner.Nodes[0].Degree != 3 || owner.Nodes[0].Type != "document" {
		t.Fatalf("most linked node first with its degree and type, got %+v", owner.Nodes[0])
	}

	restricted, err := store.GraphView(ViewAs(t.Context(), false), GraphViewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(restricted); strings.Contains(got, "session:s1") || strings.Contains(got, "file:secret") || restricted.Total != 4 || len(restricted.Edges) != 3 {
		t.Fatalf("restricted view received a hidden node or link: %s (total %d)", got, restricted.Total)
	}

	// Expand one hop from pol2: its neighbours arrive, hidden ones do not even when asked for by id.
	hop, err := store.GraphView(ViewAs(t.Context(), false), GraphViewOptions{IDs: []string{"file:pol2", "session:s1", "file:secret"}})
	if err != nil {
		t.Fatal(err)
	}
	got = ids(hop)
	for _, wantID := range []string{"file:pol2", "file:pol1", "file:far", "file:pol1>entity:dept:fin"} {
		if !strings.Contains(got, wantID) {
			t.Fatalf("expand is missing %s: %s", wantID, got)
		}
	}
	if strings.Contains(got, "session:s1") || strings.Contains(got, "file:secret") {
		t.Fatalf("expand received a hidden node: %s", got)
	}

	if top, err := store.GraphView(t.Context(), GraphViewOptions{Limit: 2}); err != nil || len(top.Nodes) != 2 || top.Total != 5 {
		t.Fatalf("limit 2 = %d nodes, total %d, err %v", len(top.Nodes), top.Total, err)
	}
}

type demoPackOrg struct {
	Departments []struct {
		Code   string `json:"code"`
		NameTH string `json:"name_th"`
	} `json:"departments"`
}

type demoPackArticle struct {
	Code     string   `json:"code"`
	Title    string   `json:"title"`
	Category string   `json:"category"`
	Dept     string   `json:"dept"`
	Status   string   `json:"status"`
	Conf     string   `json:"conf"`
	Tags     []string `json:"tags"`
	Q        string   `json:"q"`
	Body     string   `json:"body"`
}

type demoPackFile struct {
	Defaults struct {
		Category string `json:"category"`
		Dept     string `json:"dept"`
	} `json:"defaults"`
	Articles []demoPackArticle `json:"articles"`
}

func loadHospitalGeneralDemoDocs(t *testing.T) (demoPackOrg, []demoPackArticle) {
	t.Helper()
	packDir := filepath.Join("..", "..", "..", "scripts", "seed", "hospital-demo")
	rawOrg, err := os.ReadFile(filepath.Join(packDir, "org.json"))
	if err != nil {
		t.Fatalf("read org.json: %v", err)
	}
	var org demoPackOrg
	if err := json.Unmarshal(rawOrg, &org); err != nil {
		t.Fatalf("unmarshal org.json: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(packDir, "articles", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("glob demo articles: %v (%d)", err, len(files))
	}
	var docs []demoPackArticle
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		var pf demoPackFile
		if err := json.Unmarshal(raw, &pf); err != nil {
			t.Fatalf("unmarshal %s: %v", f, err)
		}
		for _, a := range pf.Articles {
			if a.Status == "" {
				a.Status = "published"
			}
			if a.Conf == "" {
				a.Conf = "general"
			}
			if a.Category == "" {
				a.Category = pf.Defaults.Category
			}
			if a.Dept == "" {
				a.Dept = pf.Defaults.Dept
			}
			if a.Status == "published" && a.Conf == "general" {
				docs = append(docs, a)
			}
		}
	}
	return org, docs
}

var rawNodeLabelPattern = regexp.MustCompile(`^(?:HDG-|file:|session:)|\.md$|^#[0-9]+$|Claude\.ai\s*/\s*general|^general$`)

func assertGraphLabelsCleanThai(t *testing.T, db *sql.DB, stats GraphStats) {
	t.Helper()
	rows, err := db.Query(`SELECT id, kind, label FROM gv_nodes`)
	if err != nil {
		t.Fatalf("query gv_nodes: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind, lbl string
		if err := rows.Scan(&id, &kind, &lbl); err != nil {
			t.Fatal(err)
		}
		if rawNodeLabelPattern.MatchString(lbl) || strings.Contains(lbl, "HDG-") || strings.Contains(lbl, ".md#") {
			t.Errorf("raw identifier in graph node label: id=%s kind=%s label=%q", id, kind, lbl)
		}
		if (kind == "entity" || kind == "community") && !thaiRunePattern.MatchString(lbl) {
			t.Errorf("non-Thai entity/community label: id=%s kind=%s label=%q", id, kind, lbl)
		}
	}
	if len(stats.TopCommunities) == 0 || len(stats.TopEntities) == 0 || len(stats.SampleEdges) == 0 {
		t.Fatalf("expected non-empty Thai graph stats, got communities=%d entities=%d edges=%d",
			len(stats.TopCommunities), len(stats.TopEntities), len(stats.SampleEdges))
	}
	for _, ed := range stats.SampleEdges {
		if !isDomainRelation(ed.Relation) {
			t.Errorf("GraphStats.SampleEdges surfaced structural relation %+v", ed)
		}
		if !thaiRunePattern.MatchString(ed.SrcLabel) || !thaiRunePattern.MatchString(ed.DstLabel) || !thaiRunePattern.MatchString(ed.Relation) {
			t.Errorf("non-Thai label or relation in SampleEdges: %+v", ed)
		}
	}
}

func checkSampled20Relations(t *testing.T, db *sql.DB, docs []demoPackArticle, deptByCode map[string]string) {
	t.Helper()
	type relTriple struct {
		src, rel, dst string
	}
	docByCleanTitle := make(map[string]demoPackArticle, len(docs))
	codeSet := make(map[string]bool, len(docs))
	for _, d := range docs {
		ct := cleanThaiDocTitle(d.Title)
		docByCleanTitle[ct] = d
		codeSet[strings.ToUpper(d.Code)] = true
	}

	rows, err := db.Query(`
		SELECT s.kind, s.label, e.relation, d.kind, d.label
		FROM gv_edges e
		JOIN gv_nodes s ON s.id = e.src_id
		JOIN gv_nodes d ON d.id = e.dst_id
		WHERE e.relation NOT IN ('CONTAINS','BELONGS_TO','USES_AGENT','SIMILAR_TO','CHECKPOINT_OF')
		  AND s.kind IN ('file','entity')
		ORDER BY s.label, e.relation, d.label`)
	if err != nil {
		t.Fatalf("query domain edges: %v", err)
	}
	defer rows.Close()
	var extracted []relTriple
	for rows.Next() {
		var sk, sl, rel, dk, dl string
		if err := rows.Scan(&sk, &sl, &rel, &dk, &dl); err != nil {
			t.Fatal(err)
		}
		extracted = append(extracted, relTriple{src: sl, rel: rel, dst: dl})
	}
	if len(extracted) < 120 {
		t.Fatalf("expected >= 120 extracted domain triples, got %d", len(extracted))
	}

	rng := rand.New(rand.NewPCG(20261207, 1))
	rng.Shuffle(len(extracted), func(i, j int) { extracted[i], extracted[j] = extracted[j], extracted[i] })
	sample := extracted[:20]

	verifyTriple := func(tr relTriple) bool {
		doc, ok := docByCleanTitle[tr.src]
		if !ok {
			return false
		}
		titleAndBody := doc.Title + "\n" + doc.Body
		switch tr.rel {
		case "อยู่ในหมวด":
			return tr.dst == doc.Category
		case "สังกัดหน่วยงาน":
			return tr.dst == deptByCode[doc.Dept]
		case "อ้างอิงระเบียบ":
			target, ok := docByCleanTitle[tr.dst]
			return ok && codeSet[strings.ToUpper(target.Code)] && strings.Contains(doc.Body, target.Code)
		case "ใช้แบบฟอร์ม":
			short := strings.TrimPrefix(tr.dst, "แบบฟอร์ม")
			return strings.Contains(doc.Body, "แบบฟอร์ม") && strings.Contains(doc.Body, short)
		case "ใช้เอกสาร":
			return strings.Contains(doc.Body, tr.dst)
		case "อนุมัติโดย":
			return strings.Contains(strings.Join(strings.Fields(titleAndBody), " "), tr.dst)
		case "ประสานหรือแจ้งต่อ":
			return strings.Contains(strings.Join(strings.Fields(titleAndBody), " "), tr.dst)
		case "เกี่ยวข้องกับสาขา":
			br := strings.TrimPrefix(tr.dst, "โรงพยาบาลสาธิต ")
			branchScopeText := thaiReferralBranchRe.ReplaceAllString(titleAndBody, "")
			return strings.Contains(branchScopeText, br)
		default:
			return false
		}
	}

	passed := 0
	for i, tr := range sample {
		ok := verifyTriple(tr)
		if ok {
			passed++
		}
		t.Logf("[%2d/20] ok=%v  %s  --[%s]-->  %s", i+1, ok, tr.src, tr.rel, tr.dst)
	}
	t.Logf("random 20-relation ground-truth accuracy: %d/20 (total domain edges=%d)", passed, len(extracted))
	if passed < 18 {
		t.Fatalf("relation extraction accuracy %d/20 below required 18/20", passed)
	}

	// Referral destination mentions must never produce applies-to-branch edges (rel968 misses #15 & #18).
	hasEdge := func(srcTitle, rel, dstLabel string) bool {
		for _, tr := range extracted {
			if tr.src == srcTitle && tr.rel == rel && tr.dst == dstLabel {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct {
		srcTitle  string
		wantDst   string
		rejectDst string
	}{
		{"ทีม Code Blue และการส่งต่อผู้ป่วยวิกฤต สาขา 3", "สาขา 3", "สาขา 1"},
		{"บริการคลินิกเบาหวานและรถพยาบาลฉุกเฉิน สาขา 2", "สาขา 2", "สาขา 1"},
	} {
		if !hasEdge(tc.srcTitle, "เกี่ยวข้องกับสาขา", tc.wantDst) {
			t.Errorf("%q missing expected branch edge %q", tc.srcTitle, tc.wantDst)
		}
		if hasEdge(tc.srcTitle, "เกี่ยวข้องกับสาขา", tc.rejectDst) {
			t.Errorf("%q drew applies-to-branch edge to referral destination %q", tc.srcTitle, tc.rejectDst)
		}
	}
}

func TestHospitalDemoGraphEntitiesAndRelations(t *testing.T) {
	org, docs := loadHospitalGeneralDemoDocs(t)
	if len(docs) < 100 {
		t.Fatalf("expected >= 100 general demo docs, got %d", len(docs))
	}
	deptByCode := make(map[string]string, len(org.Departments))
	for _, d := range org.Departments {
		deptByCode[d.Code] = d.NameTH
	}

	t.Run("ExportedDocsStage2A", func(t *testing.T) {
		root := safeTempDir(t)
		docsDir := filepath.Join(root, "docs")
		if err := os.MkdirAll(docsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, a := range docs {
			md := fmt.Sprintf("# %s\n\n- หมวด: %s\n- หน่วยงาน: %s\n- แท็ก: %s\n\n%s\n\nเลขที่เอกสาร HDG-%s · ข้อมูลสาธิตสมมติของโรงพยาบาลสาธิต กรุ๊ป ไม่ใช่นโยบายหรือข้อมูลของโรงพยาบาลจริง\n",
				a.Title, a.Category, deptByCode[a.Dept], strings.Join(a.Tags, ", "), a.Body, a.Code)
			if err := os.WriteFile(filepath.Join(docsDir, "HDG-"+a.Code+".md"), []byte(md), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		store := NewStore(safeTempDir(t))
		defer func() { _ = store.Close() }()
		// #1028 runs the pipeline only on confirmed folders; docsDir is a temp folder this test made.
		confirmTestPipelineRoots(t, t.Context(), store, docsDir)
		run, err := store.RunWorkflowPipeline(t.Context(), PipelineOptions{
			Roots:              []string{docsDir},
			IncludeDisk:        true,
			BuildSemanticLinks: true,
		})
		if err != nil {
			t.Fatalf("RunWorkflowPipeline docs: %v", err)
		}
		if run.Status != "completed" {
			t.Fatalf("pipeline status=%s err=%s", run.Status, run.Error)
		}
		db, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		stats, err := store.GraphViewStats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		assertGraphLabelsCleanThai(t, db, stats)
		checkSampled20Relations(t, db, docs, deptByCode)
	})

	t.Run("ImportedConversationsStage2B", func(t *testing.T) {
		store := NewStore(safeTempDir(t))
		defer func() { _ = store.Close() }()
		var sessCount int
		for i := 0; i+1 < len(docs); i += 2 {
			a1, a2 := docs[i], docs[i+1]
			msgs := []ParsedMessage{
				{Role: "user", Text: "สวัสดีค่ะ อยากสอบถามเรื่อง " + a1.Q + " ขอรายละเอียดหน่อยนะคะ"},
				{Role: "assistant", Text: fmt.Sprintf("%s\n\nอ้างอิง: %s %s", a1.Body, a1.Code, a1.Title)},
				{Role: "user", Text: "ขอถามต่ออีกเรื่องค่ะ " + a2.Q + " ขอบคุณล่วงหน้าค่ะ"},
				{Role: "assistant", Text: fmt.Sprintf("%s\n\nอ้างอิง: %s %s", a2.Body, a2.Code, a2.Title)},
			}
			if _, err := store.Save("claude-ai", fmt.Sprintf("conv-%s", a1.Code), msgs); err != nil {
				t.Fatal(err)
			}
			sessCount++
		}
		if sessCount < 50 {
			t.Fatalf("expected >= 50 sessions, got %d", sessCount)
		}
		run, err := store.RunWorkflowPipeline(t.Context(), PipelineOptions{
			HomeDir:            safeTempDir(t),
			IncludeSessions:    true,
			BuildSemanticLinks: true,
		})
		if err != nil {
			t.Fatalf("RunWorkflowPipeline sessions: %v", err)
		}
		if run.Status != "completed" {
			t.Fatalf("pipeline status=%s err=%s", run.Status, run.Error)
		}
		db, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		stats, err := store.GraphViewStats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		assertGraphLabelsCleanThai(t, db, stats)
		checkSampled20Relations(t, db, docs, deptByCode)
	})
}

func TestGraphStatsExcludesFolderChipsAndGenericDuplicateEdges(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := "2026-12-07T00:00:00Z"
	for _, n := range []GraphNode{
		{ID: "folder:docs", Kind: "folder", Label: "data-factory-docs", Path: "/tmp/data-factory-docs"},
		{ID: "community:docs", Kind: "community", Label: "data-factory-docs", Path: "/tmp/data-factory-docs"},
		{ID: "community:cat:fin", Kind: "community", Label: "การเงินและบัญชี"},
		{ID: "file:pol1", Kind: "file", Label: "ระเบียบการเบิกจ่ายเงินสดย่อย"},
		{ID: "file:pol2", Kind: "file", Label: "อำนาจอนุมัติวงเงินจัดซื้อ"},
		{ID: "entity:dept:fin", Kind: "entity", Label: "ฝ่ายการเงินและบัญชี"},
		{ID: "entity:role:dir", Kind: "entity", Label: "ผู้อำนวยการฝ่าย"},
		{ID: "entity:form:pc", Kind: "entity", Label: "แบบฟอร์มขอเบิกเงินสดย่อย"},
	} {
		if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at) VALUES(?,?,?,?,?,?,?)`,
			n.ID, n.Kind, n.Label, n.Path, n.Summary, n.Content, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct {
		s, d, r string
		w       float64
	}{
		{"folder:docs", "community:docs", "BELONGS_TO", 1.0},
		{"file:pol1", "community:docs", "BELONGS_TO", 1.0},
		{"file:pol1", "folder:docs", "CONTAINS", 1.0},
		{"file:pol1", "file:pol2", "อ้างอิงระเบียบ", 1.0},
		{"file:pol1", "entity:dept:fin", "สังกัดหน่วยงาน", 0.95},
		{"file:pol1", "entity:form:pc", "ใช้แบบฟอร์ม", 0.94},
		{"file:pol2", "entity:role:dir", "อนุมัติโดย", 0.93},
		// Second edge with distinct dst ID but same visible label pair tests deduplication.
		{"file:pol1", "entity:dept:fin", "สังกัดหน่วยงาน", 0.95},
	} {
		if _, err := db.Exec(`INSERT OR IGNORE INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES(?,?,?,?,?)`,
			e.s, e.d, e.r, e.w, now); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := store.GraphViewStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range stats.TopEntities {
		if strings.Contains(c.Label, "data-factory-docs") || !thaiRunePattern.MatchString(c.Label) {
			t.Fatalf("folder or internal key leaked into TopEntities: %+v", c)
		}
	}
	if len(stats.SampleEdges) != 4 {
		t.Fatalf("expected 4 distinct domain sample edges, got %d: %+v", len(stats.SampleEdges), stats.SampleEdges)
	}
	seen := make(map[string]bool)
	for _, ed := range stats.SampleEdges {
		if !isDomainRelation(ed.Relation) {
			t.Fatalf("generic relation leaked into SampleEdges: %+v", ed)
		}
		k := ed.SrcLabel + "|" + ed.Relation + "|" + ed.DstLabel
		if seen[k] {
			t.Fatalf("duplicate sample edge: %+v", ed)
		}
		seen[k] = true
	}

	// D4 r3 class E / r4 class O: startup never deletes legacy rows nor makes legacy content shared,
	// yet the owner keeps the Thai titles, entities and policy links raw HDG content gave before the
	// export was removed. Each form is one row; rows are legacy, as markLegacyGraph leaves them.
	t.Run("LegacyRawHDGRowsGiveOwnerThaiView", func(t *testing.T) {
		const fin01 = "# HDG-FIN-01 ระเบียบการเบิกจ่ายเงินสดย่อย\n\n- หมวด: การเงินและบัญชี\n- หน่วยงาน: ฝ่ายการเงินและบัญชี\n- แท็ก: HDG-FIN-01\n\nให้ใช้แบบฟอร์ม PC-01 (แบบฟอร์มขอเบิกเงินสดย่อย) และดูประกอบ FIN-02 อนุมัติโดยผู้อำนวยการฝ่าย"
		const fin02 = "# HDG-FIN-02 อำนาจอนุมัติวงเงินจัดซื้อ\n\n- หมวด: การเงินและบัญชี\n- หน่วยงาน: ฝ่ายการเงินและบัญชี\n- แท็ก: HDG-FIN-02\n\nรายการเกินวงเงินให้ผู้อำนวยการโรงพยาบาลพิจารณาอนุมัติ"
		const title = "ระเบียบการเบิกจ่ายเงินสดย่อย"
		catID := "community:cat:" + shortSHA256("การเงินและบัญชี")
		forms := []struct {
			name      string
			nodes     [][5]string // id, kind, label, path, content
			edges     [][3]string
			shared    [][2]string // id, summary of a shared community already present (owner_legacy=0)
			relations []string    // domain relations the owner must see
		}{
			{"raw HDG files whose folder was removed", [][5]string{
				{"folder:df", "folder", "data-factory-docs", "/nonexistent/tmp/data-factory-docs", ""},
				{"community:df", "community", "data-factory-docs", "/nonexistent/tmp/data-factory-docs", ""},
				{"file:fin01", "file", "HDG-FIN-01.md", "/nonexistent/tmp/data-factory-docs/HDG-FIN-01.md", fin01},
				{"file:fin02", "file", "HDG-FIN-02.md", "/nonexistent/tmp/data-factory-docs/HDG-FIN-02.md", fin02},
			}, [][3]string{{"file:fin01", "community:df", "BELONGS_TO"}, {"file:fin01", "folder:df", "CONTAINS"}}, nil,
				[]string{"อ้างอิงระเบียบ", "สังกัดหน่วยงาน"}},
			{"raw HDG file with chunks beside an underscore sibling", [][5]string{
				{"file:hdg_01", "file", "HDG-FIN-01.md", "/nonexistent/HDG-FIN-01.md", fin01},
				{"chunk:file:hdg_01:0", "chunk", "chunk 0", "/nonexistent/HDG-FIN-01.md", "chunk 0"},
				{"chunk:file:hdg_01:1", "chunk", "chunk 1", "/nonexistent/HDG-FIN-01.md", "chunk 1"},
				{"file:hdgX01", "file", "notes-hdgX01.md", "/nonexistent/notes-hdgX01.md", "บันทึกทั่วไปไม่ใช่เอกสารโครงสร้าง"},
				{"chunk:file:hdgX01:0", "chunk", "sibling chunk 0", "/nonexistent/notes-hdgX01.md", "sibling 0"},
			}, [][3]string{{"file:hdg_01", "chunk:file:hdg_01:0", "CONTAINS"}, {"file:hdgX01", "chunk:file:hdgX01:0", "CONTAINS"}}, nil,
				[]string{"สังกัดหน่วยงาน", "ใช้แบบฟอร์ม"}},
			{"raw HDG files beside a shared category hub", [][5]string{
				{"file:fin01", "file", "HDG-FIN-01.md", "/nonexistent/HDG-FIN-01.md", fin01},
				{"file:fin02", "file", "HDG-FIN-02.md", "/nonexistent/HDG-FIN-02.md", fin02},
			}, nil, [][2]string{{catID, "[AI] shared category summary"}}, []string{"อ้างอิงระเบียบ"}},
		}
		lines := func(t *testing.T, db *sql.DB) map[string]bool {
			out := map[string]bool{}
			for _, q := range []string{
				`SELECT id || '|' || label || '|' || summary || '|' || owner_legacy FROM gv_nodes`,
				`SELECT src_id || '>' || dst_id || ':' || relation || '|' || owner_legacy FROM gv_edges`,
			} {
				rs, err := db.Query(q)
				if err != nil {
					t.Fatal(err)
				}
				for rs.Next() {
					var v string
					_ = rs.Scan(&v)
					out[v] = true
				}
				_ = rs.Close()
			}
			return out
		}
		triggers := []struct {
			name string
			fire func(t *testing.T, s *Store)
		}{
			{"explicit run", func(t *testing.T, s *Store) {
				root := safeTempDir(t)
				confirmTestPipelineRoots(t, t.Context(), s, root)
				if r, err := s.RunWorkflowPipeline(ViewAs(t.Context(), false), PipelineOptions{HomeDir: safeTempDir(t), Roots: []string{root}, IncludeDisk: true}); err != nil || r.Status != "completed" {
					t.Fatalf("run: status=%s err=%v %s", r.Status, err, r.Error)
				}
			}},
		}
		for _, tr := range triggers {
			for _, f := range forms {
				t.Run(tr.name+"/"+f.name, func(t *testing.T) {
					leg := NewStore(safeTempDir(t))
					defer func() { _ = leg.Close() }()
					ldb, err := leg.openGraphDB()
					if err != nil {
						t.Fatal(err)
					}
					for _, n := range f.nodes {
						if _, err := ldb.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at, owner_legacy) VALUES (?, ?, ?, ?, '', ?, ?, 1)`, n[0], n[1], n[2], n[3], n[4], now); err != nil {
							t.Fatal(err)
						}
					}
					for _, e := range f.edges {
						if _, err := ldb.Exec(`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at, owner_legacy) VALUES (?, ?, ?, 1.0, ?, 1)`, e[0], e[1], e[2], now); err != nil {
							t.Fatal(err)
						}
					}
					for _, s := range f.shared {
						if _, err := ldb.Exec(`INSERT INTO gv_nodes(id, kind, label, summary, content, updated_at, owner_legacy) VALUES (?, 'community', 'การเงินและบัญชี', ?, '', ?, 0)`, s[0], s[1], now); err != nil {
							t.Fatal(err)
						}
					}
					admin := func() string {
						st, err := leg.GraphViewStats(ViewAs(t.Context(), false))
						if err != nil {
							t.Fatal(err)
						}
						return fmt.Sprintf("%+v|%+v", st.TopEntities, st.SampleEdges)
					}
					before, adminBefore := lines(t, ldb), admin()
					tr.fire(t, leg)
					after := lines(t, ldb)
					for l := range before { // no prior row is deleted or changed, shared rows included
						if !strings.Contains(l, "|HDG-") && !after[l] { // only raw HDG file rows gain their Thai title
							t.Errorf("prior row changed or deleted: %s", l)
						}
					}
					for _, n := range f.nodes {
						var legacy int
						if err := ldb.QueryRow(`SELECT owner_legacy FROM gv_nodes WHERE id = ?`, n[0]).Scan(&legacy); err != nil || legacy != 1 {
							t.Errorf("legacy row %s: owner_legacy=%d err=%v", n[0], legacy, err)
						}
					}
					var sharedNodes, sharedEdges int
					_ = ldb.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE owner_legacy = 0`).Scan(&sharedNodes)
					_ = ldb.QueryRow(`SELECT COUNT(*) FROM gv_edges WHERE owner_legacy = 0`).Scan(&sharedEdges)
					if sharedNodes != len(f.shared) || sharedEdges != 0 {
						t.Errorf("legacy content became shared: %d nodes, %d edges", sharedNodes-len(f.shared), sharedEdges)
					}
					if got := admin(); got != adminBefore {
						t.Errorf("admin stats changed:\nbefore %s\nafter  %s", adminBefore, got)
					}
					owner, err := leg.GraphViewStats(ViewAs(t.Context(), true))
					if err != nil {
						t.Fatal(err)
					}
					seen := map[string]bool{}
					for _, c := range owner.TopEntities {
						seen[c.Label] = true
						if strings.Contains(c.Label, "HDG-") || strings.Contains(c.Label, "data-factory-docs") || !thaiRunePattern.MatchString(c.Label) {
							t.Errorf("owner TopEntities shows a raw label: %+v", c)
						}
					}
					rels := map[string]bool{}
					for _, ed := range owner.SampleEdges {
						seen[ed.SrcLabel], seen[ed.DstLabel], rels[ed.Relation] = true, true, true
						if !isDomainRelation(ed.Relation) {
							t.Errorf("owner SampleEdges shows a generic relation: %+v", ed)
						}
					}
					if len(owner.TopEntities) == 0 || !seen[title] {
						t.Errorf("owner lost the Thai title %q: %+v %+v", title, owner.TopEntities, owner.SampleEdges)
					}
					for _, r := range f.relations {
						if !rels[r] {
							t.Errorf("owner lost the %q links: %+v", r, owner.SampleEdges)
						}
					}
					tr.fire(t, leg) // a second start changes nothing more
					if again := lines(t, ldb); fmt.Sprint(again) != fmt.Sprint(after) {
						t.Errorf("a second %s changed rows again", tr.name)
					}
				})
			}
		}
	})

	t.Run("GraphStatsPerformsNoWrite", func(t *testing.T) {
		leg := NewStore(safeTempDir(t))
		defer func() { _ = leg.Close() }()
		ldb, err := leg.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ldb.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at) VALUES
			('folder:df', 'folder', 'data-factory-docs', '/nonexistent/tmp/data-factory-docs', '', '', ?),
			('community:df', 'community', 'data-factory-docs', '/nonexistent/tmp/data-factory-docs', '', '', ?),
			('file:fin01', 'file', 'HDG-FIN-01.md', '/nonexistent/tmp/data-factory-docs/HDG-FIN-01.md', '', ?, ?),
			('chunk:file:fin01:0', 'chunk', 'chunk 0', '/nonexistent/tmp/data-factory-docs/HDG-FIN-01.md', '', 'chunk 0', ?)`,
			now, now,
			"# HDG-FIN-01 ระเบียบการเบิกจ่ายเงินสดย่อย\n\n- หมวด: การเงินและบัญชี\n- หน่วยงาน: ฝ่ายการเงินและบัญชี\n- แท็ก: HDG-FIN-01\n\nรายละเอียดระเบียบ",
			now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := ldb.Exec(`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
			('file:fin01', 'community:df', 'BELONGS_TO', 1.0, ?),
			('file:fin01', 'folder:df', 'CONTAINS', 1.0, ?)`, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := ldb.Exec(`PRAGMA query_only = ON`); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = ldb.Exec(`PRAGMA query_only = OFF`) })
		var changesBefore int
		if err := ldb.QueryRow(`SELECT total_changes()`).Scan(&changesBefore); err != nil {
			t.Fatal(err)
		}
		if _, err := leg.GraphStats(t.Context()); err != nil {
			t.Fatalf("GraphStats under PRAGMA query_only=ON failed: %v", err)
		}
		var changesAfter int
		if err := ldb.QueryRow(`SELECT total_changes()`).Scan(&changesAfter); err != nil {
			t.Fatal(err)
		}
		if changesAfter != changesBefore {
			t.Fatalf("expected GraphStats to perform no writes, total_changes changed %d -> %d", changesBefore, changesAfter)
		}
		var rawLabel string
		if err := ldb.QueryRow(`SELECT label FROM gv_nodes WHERE id = 'file:fin01'`).Scan(&rawLabel); err != nil || rawLabel != "HDG-FIN-01.md" {
			t.Fatalf("expected legacy node label unchanged after read-only GraphStats, got %q err=%v", rawLabel, err)
		}
		var rawChunkCount int
		if err := ldb.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE id = 'chunk:file:fin01:0'`).Scan(&rawChunkCount); err != nil || rawChunkCount != 1 {
			t.Fatalf("expected legacy chunk node untouched after read-only GraphStats, got %d err=%v", rawChunkCount, err)
		}
	})
}

// F25: a role-hidden kind is dropped before search and traversal, so neither the node, its links,
// nor a node reached only through it reaches a viewer who may not see it.
func TestBuildContextPackHidesRoleHiddenKindsBeforeTraversal(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at) VALUES
		('session:s1', 'session', 'zebramarker owner chat', '', '', 'zebramarker OWNER_PRIVATE_TEXT', ?),
		('entity:v1', 'entity', 'Vendor Kappa', '', '', 'VENDOR_ONLY_VIA_SESSION', ?),
		('file:pol1', 'file', 'zebramarker petty cash policy', '/tmp/pol1.md', '', 'zebramarker policy body', ?)`, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_fts(node_id, label, content, summary) VALUES
		('session:s1', 'zebramarker owner chat', 'zebramarker OWNER_PRIVATE_TEXT', ''),
		('file:pol1', 'zebramarker petty cash policy', 'zebramarker policy body', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
		('session:s1', 'entity:v1', 'MENTIONS', 1.0, ?)`, now); err != nil {
		t.Fatal(err)
	}
	dump := func(p ContextPack) string { b, _ := json.Marshal(p); return string(b) }

	owner, err := store.BuildContextPack(t.Context(), "zebramarker", ContextPackOptions{MaxHops: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := dump(owner); !strings.Contains(got, "OWNER_PRIVATE_TEXT") || !strings.Contains(got, "entity:v1") {
		t.Fatalf("control: an unfiltered pack should reach the session and its vendor: %s", got)
	}
	for _, include := range [][]string{nil, {"session", "entity", "file"}} {
		admin, err := store.BuildContextPack(ViewAs(t.Context(), false), "zebramarker", ContextPackOptions{MaxHops: 2, IncludeKinds: include})
		if err != nil {
			t.Fatal(err)
		}
		got := dump(admin)
		if strings.Contains(got, "session:s1") || strings.Contains(got, "OWNER_PRIVATE_TEXT") || strings.Contains(got, "entity:v1") || strings.Contains(got, "VENDOR_ONLY_VIA_SESSION") {
			t.Fatalf("include %v: hidden kind or a node reached only through it leaked: %s", include, got)
		}
		if !strings.Contains(got, "file:pol1") {
			t.Fatalf("include %v: visible match lost: %s", include, got)
		}
	}
}

func TestGraphExplicitThaiPolicyCode(t *testing.T) {
	ctx := ViewAs(t.Context(), false)
	root := safeTempDir(t)
	store := NewStore(safeTempDir(t))
	defer store.Close()
	confirmTestPipelineRoots(t, ctx, store, root)
	for code, text := range map[string]string{
		"OPS-01": "# ระเบียบส่งสินค้า\n\nดู HDG-OPS-02 และ HDG-OPS-02 ไม่ใช่ HR-OPS-03 หรือ HDG-OPS-01",
		"OPS-02": "# ระเบียบคลังสินค้า\n\nติดป้ายก่อนส่ง",
		"OPS-03": "# ระเบียบพนักงาน\n\nขั้นตอนลงเวลา",
	} {
		if err := os.WriteFile(filepath.Join(root, "HDG-"+code+".md"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		run, err := store.RunWorkflowPipeline(ctx, PipelineOptions{Roots: []string{root}, IncludeDisk: true})
		if err != nil || run.Status != "completed" {
			t.Fatalf("pipeline: %v %s", err, run.Status)
		}
		graph, err := store.GraphView(ctx, GraphViewOptions{})
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]string{}
		for _, n := range graph.Nodes {
			names[n.ID] = n.Label
		}
		var refs []string
		for _, edge := range graph.Edges {
			if edge.Relation == "อ้างอิงระเบียบ" {
				refs = append(refs, names[edge.Src]+"→"+names[edge.Dst])
			}
		}
		if len(refs) != 1 || refs[0] != "ระเบียบส่งสินค้า→ระเบียบคลังสินค้า" {
			t.Fatalf("unexpected policy links: %v", refs)
		}
	}
}

func TestThaiPolicyReferencePrefersExactAndRejectsAmbiguity(t *testing.T) {
	refs := map[string]thaiPolicyRef{}
	registerThaiPolicy(refs, thaiPolicyRef{Code: "OPS-02", NodeID: "plain"})
	registerThaiPolicy(refs, thaiPolicyRef{Code: "HDG-OPS-02", NodeID: "exact"})
	registerThaiPolicy(refs, thaiPolicyRef{Code: "OPS-03", NodeID: "other"})
	registerThaiPolicy(refs, thaiPolicyRef{Code: "OPS-03", NodeID: "duplicate"})
	var linked []string
	emitThaiProseRelations("source", "OPS-01", "ดู HDG-OPS-02 และ HDG-OPS-03", refs, func(GraphNode) {}, func(_, dst, _ string, _ float64) { linked = append(linked, dst) })
	if len(linked) != 1 || linked[0] != "exact" {
		t.Fatalf("unexpected links %v", linked)
	}
}
