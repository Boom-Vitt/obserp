package datafactory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Class N (D4 r6): names are content. A file or folder name, a document title, a stored community label and a
// graph query are text like a file body: the patient gate screens each before it is stored, embedded or sent.
// Each row is one form; a later finding is one more row.

const cleanPolicyBody = "นโยบายการล้างมือ 5 ขั้นตอน"

// ocrCleanRow is one OCR pair with verified provenance and clean text.
const ocrCleanRow = `{"image":"/scans/r1.png","source_path":"/scans/r1.pdf","text":"ใบเสร็จสบู่ 2 ก้อน","split":"train"}` + "\n"

type nameCase struct {
	name   string
	files  map[string]string // path under the scanned root -> body
	form   string            // the name text under test; a breaks row's form must be gate-positive
	secret string            // breaks: must reach no stored node and no embedder or summarizer input
	want   string            // holds: must be stored and embedded
	legacy string            // a shared community label an older build stored, offered to the summarizer
	note   string            // the body of an older-build node linked to that community, retrieved as its evidence
	ocr    map[string]string // file name in the store's OCR folder -> manifest
}

var nameBreaks = []nameCase{
	{name: "file name holds a national ID", form: "นัดหมาย-" + gatePatientID + ".txt", secret: gatePatientID,
		files: map[string]string{"clinic/นัดหมาย-" + gatePatientID + ".txt": cleanPolicyBody}},
	{name: "file name holds a labelled patient name", form: "ชื่อผู้ป่วย สมชาย ใจดี.txt", secret: "สมชาย ใจดี",
		files: map[string]string{"clinic/ชื่อผู้ป่วย สมชาย ใจดี.txt": cleanPolicyBody}},
	{name: "HDG knowledge file name holds a national ID", form: "HDG-" + gatePatientID + ".md", secret: gatePatientID,
		files: map[string]string{"clinic/HDG-" + gatePatientID + ".md": "# นโยบายการล้างมือ\n\n" + cleanPolicyBody + "\n"}},
	{name: "HDG title line holds a national ID", form: "# นัดหมาย " + gatePatientID, secret: gatePatientID,
		files: map[string]string{"clinic/HDG-ล้างมือ.md": "# นัดหมาย " + gatePatientID + "\n\n" + cleanPolicyBody + "\n"}},
	{name: "folder name holds a national ID", form: gatePatientID, secret: gatePatientID,
		files: map[string]string{"clinic/" + gatePatientID + "/policy.txt": cleanPolicyBody}},
	{name: "chunked clean body under a gate-positive name", form: "นัดหมาย-" + gatePatientID + ".txt", secret: gatePatientID,
		files: map[string]string{"clinic/นัดหมาย-" + gatePatientID + ".txt": strings.Repeat(cleanPolicyBody+" ล้างมือให้สะอาดทุกครั้ง\n", 300)}},
	{name: "dataset file name holds a national ID", form: gatePatientID + ".csv", secret: gatePatientID,
		files: map[string]string{"clinic/" + gatePatientID + ".csv": "item,qty\nสบู่,2\n"}},
	{name: "OCR manifest name holds a national ID (its node ID and edge carry the name)", form: gatePatientID + ".jsonl", secret: gatePatientID,
		ocr: map[string]string{gatePatientID + ".jsonl": ocrCleanRow}, files: map[string]string{"clinic/policy.txt": cleanPolicyBody}},
	{name: "OCR provenance path holds a national ID (only the node's path carries it)", form: "/scans/" + gatePatientID + "/r1.pdf", secret: gatePatientID,
		ocr:   map[string]string{"receipts.jsonl": `{"image":"/scans/r1.png","source_path":"/scans/` + gatePatientID + `/r1.pdf","text":"ใบเสร็จสบู่ 2 ก้อน","split":"train"}` + "\n"},
		files: map[string]string{"clinic/policy.txt": cleanPolicyBody}},
	{name: "summarizer offered a community label an older build stored", form: "คลินิก " + gatePatientID, secret: gatePatientID,
		legacy: "คลินิก " + gatePatientID, files: map[string]string{"clinic/policy.txt": cleanPolicyBody}},
	{name: "summarizer offered a clean label whose stored evidence holds a national ID", form: "นัดหมาย " + gatePatientID, secret: gatePatientID,
		legacy: "คลินิก ทันตกรรม", note: "นัดหมาย " + gatePatientID, files: map[string]string{"clinic/policy.txt": cleanPolicyBody}},
	// A path is also read whole (D3g): an ID split over numbered folders is held, so tests use safeTempDir.
	{name: "numbered folder chain holds a national ID read whole", form: "1101700230/708", secret: "1101700230/708",
		files: map[string]string{"clinic/1101700230/708/policy.txt": cleanPolicyBody}},
}

var nameHolds = []nameCase{
	{name: "clean Thai file name", want: "นโยบายล้างมือ",
		files: map[string]string{"clinic/นโยบายล้างมือ.txt": cleanPolicyBody}},
	{name: "clean Thai folder name", want: "คลินิกทันตกรรม",
		files: map[string]string{"คลินิกทันตกรรม/policy.txt": cleanPolicyBody}},
	{name: "clean HDG knowledge file", want: "นโยบายการล้างมือ",
		files: map[string]string{"clinic/HDG-ล้างมือ.md": "# นโยบายการล้างมือ\n\n" + cleanPolicyBody + "\n"}},
	{name: "clean OCR manifest name", want: "receipts-2026.jsonl",
		ocr: map[string]string{"receipts-2026.jsonl": ocrCleanRow}, files: map[string]string{"clinic/policy.txt": cleanPolicyBody}},
	{name: "number in a name that is no national ID", want: "invoice-2026-1200",
		files: map[string]string{"clinic/invoice-2026-1200.txt": cleanPolicyBody}},
}

// recorder captures every text the code under test sends to an embedder or summarizer.
type recorder struct {
	mu   sync.Mutex
	sent []string
}

func (r *recorder) embed(_ context.Context, texts []string) ([][]float32, string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, texts...)
	vecs := make([][]float32, len(texts))
	for i, t := range texts {
		vecs[i] = ComputeHashVector("", t)
	}
	return vecs, "test-embed", true
}

func (r *recorder) summarize(_ context.Context, _, user string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, user)
	return "สรุปโฟลเดอร์นโยบาย", nil
}

func (r *recorder) holds(s string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.sent {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

func runNamePipeline(t *testing.T, c nameCase) (stored []string, rec *recorder, skipped int) {
	t.Helper()
	tmp := safeTempDir(t)
	store := NewStore(filepath.Join(tmp, "df"))
	t.Cleanup(func() { _ = store.Close() })
	root := filepath.Join(tmp, "home")
	for rel, body := range c.files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range c.ocr {
		if err := os.MkdirAll(store.OCRDir(), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(store.OCRDir(), name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	if _, err := store.ConfirmWorkspaceRoots(ctx, []string{root}); err != nil {
		t.Fatalf("ConfirmWorkspaceRoots: %v", err)
	}
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	rec = &recorder{}
	opts := PipelineOptions{Roots: []string{root}, IncludeDisk: true, IncludeOCR: len(c.ocr) > 0, Embedder: rec.embed}
	if c.legacy != "" {
		// The embedding makes the old row reachable from its own label, as an indexed row is.
		if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, embed_mode, embedding, updated_at) VALUES
			('community:legacy-name', 'community', ?, ?, ?, '', 'hash256', ?, '2099-01-01T00:00:00Z')`,
			c.legacy, filepath.Join(root, "clinic"), c.legacy+": 1 files", encodeFloat32Vec(ComputeHashVector("", c.legacy))); err != nil {
			t.Fatal(err)
		}
		opts.SummarizeFunc, opts.SummarizeTopN = rec.summarize, 50
	}
	if c.note != "" {
		if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at) VALUES
			('file:legacy-note', 'file', 'บันทึกเก่า', '', '', ?, '2099-01-01T00:00:00Z')`, c.note); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
			('community:legacy-name', 'file:legacy-note', 'contains', 1.0, '2099-01-01T00:00:00Z')`); err != nil {
			t.Fatal(err)
		}
	}
	run, err := store.RunWorkflowPipeline(ctx, opts)
	if err != nil {
		t.Fatalf("RunWorkflowPipeline: %v", err)
	}
	rows, err := db.Query(`SELECT id || ' ' || label || ' ' || path || ' ' || source || ' ' || summary || ' ' || content FROM gv_nodes WHERE id NOT IN ('community:legacy-name', 'file:legacy-note')
		UNION ALL SELECT src_id || ' ' || dst_id || ' ' || relation FROM gv_edges WHERE src_id <> 'community:legacy-name'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		stored = append(stored, s)
	}
	return stored, rec, run.SkippedPatientData
}

func TestNamesAreContentForThePatientGate(t *testing.T) {
	for _, c := range nameBreaks {
		t.Run("breaks/"+c.name, func(t *testing.T) {
			if !holdsPatientData(c.form) {
				t.Fatalf("row form %q is not gate-positive, so the row proves nothing", c.form)
			}
			stored, rec, skipped := runNamePipeline(t, c)
			for _, s := range stored {
				if strings.Contains(s, c.secret) {
					t.Errorf("stored node holds %q: %q", c.secret, s)
				}
			}
			if rec.holds(c.secret) {
				t.Errorf("embedder or summarizer was sent %q", c.secret)
			}
			if skipped == 0 {
				t.Errorf("SkippedPatientData = 0, want the held name counted")
			}
		})
	}
	for _, c := range nameHolds {
		t.Run("holds/"+c.name, func(t *testing.T) {
			stored, rec, skipped := runNamePipeline(t, c)
			if !strings.Contains(strings.Join(stored, "\n"), c.want) {
				t.Errorf("clean name %q was not stored", c.want)
			}
			if !rec.holds(c.want) {
				t.Errorf("clean name %q was not embedded", c.want)
			}
			if skipped != 0 {
				t.Errorf("SkippedPatientData = %d, want 0", skipped)
			}
		})
	}
}

func TestGraphQueryTextPassesThePatientGate(t *testing.T) {
	cases := []struct {
		name, query, secret string
		held                bool
	}{
		{name: "labelled national ID", query: "ผู้ป่วยเลขบัตร " + gatePatientID + " นัดตรวจ", secret: gatePatientID, held: true},
		{name: "bare national ID", query: gatePatientID, secret: gatePatientID, held: true},
		{name: "labelled patient name", query: "ชื่อผู้ป่วย สมชาย ใจดี", secret: "สมชาย ใจดี", held: true},
		{name: "clean Thai policy question", query: "นโยบายการล้างมือ", secret: "นโยบายการล้างมือ"},
		{name: "invoice number that is no national ID", query: "ใบแจ้งหนี้ 2026-1200", secret: "2026-1200"},
	}
	store := NewStore(filepath.Join(safeTempDir(t), "df"))
	defer func() { _ = store.Close() }()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if holdsPatientData(c.query) != c.held {
				t.Fatalf("holdsPatientData(%q) = %v, want %v: the row proves nothing", c.query, !c.held, c.held)
			}
			rec := &recorder{}
			if _, err := store.BuildContextPack(ViewAs(context.Background(), false), c.query, ContextPackOptions{Embedder: rec.embed}); err != nil {
				t.Fatalf("BuildContextPack: %v", err)
			}
			if got := rec.holds(c.secret); got == c.held {
				t.Errorf("embedder sent %q = %v, want %v", c.secret, got, !c.held)
			}
		})
	}
}
