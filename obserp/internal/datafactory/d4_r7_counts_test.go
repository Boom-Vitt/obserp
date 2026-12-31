package datafactory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Class 1 (D4 r7): a run's counters reach admins only after the owner-only filter. Every item the patient
// gate holds is counted in the owner's share when the node it would have become is owner-only, so an admin's
// skipped_patient_data never counts the owner's sessions. Each row is one form; a later finding is one row.

type countCase struct {
	name      string
	sessions  map[string][2]string // session name -> {cwd, text}
	files     map[string]string    // path under the scanned root -> body
	ocr       map[string]string    // file name in the store's OCR folder -> manifest
	wantAdmin int                  // the admin view's skipped_patient_data
	ownerMore bool                 // the owner view must count more than the admin view
}

var countCases = []countCase{
	// breaks: held owner-only nodes must stay out of the admin count
	{name: "session cwd holds a national ID", ownerMore: true,
		sessions: map[string][2]string{"s1": {"/work/" + gatePatientID + "/proj", "please build the weekly report"}}},
	{name: "session cwd is a labelled patient name", ownerMore: true,
		sessions: map[string][2]string{"s1": {"/work/ชื่อผู้ป่วย สมชาย ใจดี", "please build the weekly report"}}},
	{name: "session cwd holds a national ID beside a clean shared file", ownerMore: true,
		sessions: map[string][2]string{"s1": {"/work/" + gatePatientID, "please build the weekly report"}},
		files:    map[string]string{"clinic/policy.txt": cleanPolicyBody}},
	{name: "owner session held beside a held shared file counts only the file for admins", wantAdmin: 1, ownerMore: true,
		sessions: map[string][2]string{"s1": {"/work/" + gatePatientID, "please build the weekly report"}},
		files:    map[string]string{"clinic/นัดหมาย-" + gatePatientID + ".txt": cleanPolicyBody}},
	{name: "session text holds a national ID (counted per session, owner share)", ownerMore: true,
		sessions: map[string][2]string{"s1": {"/work/proj", "นัดหมาย " + gatePatientID}}},
	// holds: shared items the gate holds still count for admins
	{name: "shared file name holds a national ID", wantAdmin: 1,
		files: map[string]string{"clinic/นัดหมาย-" + gatePatientID + ".txt": cleanPolicyBody}},
	{name: "shared file body holds a national ID", wantAdmin: 1,
		files: map[string]string{"clinic/note.txt": "นัดหมาย " + gatePatientID}},
	{name: "OCR provenance path holds a national ID", wantAdmin: 1,
		files: map[string]string{"clinic/policy.txt": cleanPolicyBody},
		ocr:   map[string]string{"receipts.jsonl": `{"image":"/scans/r1.png","source_path":"/scans/` + gatePatientID + `/r1.pdf","text":"ใบเสร็จสบู่ 2 ก้อน","split":"train"}` + "\n"}},
	{name: "clean owner session and clean Thai file", wantAdmin: 0,
		sessions: map[string][2]string{"s1": {"/work/คลินิกทันตกรรม", "สรุปรายงานประจำสัปดาห์"}},
		files:    map[string]string{"คลินิกทันตกรรม/policy.txt": cleanPolicyBody}},
}

func writeCountSession(t *testing.T, store *Store, name, cwd, text string) {
	t.Helper()
	dir := filepath.Join(store.SessionsDir(), "claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"source":"claude","session":"` + name + `","role":"user","text":"` + text + `","cwd":"` + cwd + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAdminRunCountsLeaveOutHeldOwnerNodes(t *testing.T) {
	for _, c := range countCases {
		t.Run(c.name, func(t *testing.T) {
			tmp := safeTempDir(t)
			store := NewStore(filepath.Join(tmp, "df"))
			t.Cleanup(func() { _ = store.Close() })
			root := filepath.Join(tmp, "home")
			files := map[string]string{"notes.md": "plain build notes for the team"}
			for rel, body := range c.files {
				files[rel] = body
			}
			for rel, body := range files {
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
			for name, s := range c.sessions {
				writeCountSession(t, store, name, s[0], s[1])
			}
			ctx := context.Background()
			if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
				t.Fatalf("BindWorkspace: %v", err)
			}
			if _, err := store.ConfirmWorkspaceRoots(ctx, []string{root}); err != nil {
				t.Fatalf("ConfirmWorkspaceRoots: %v", err)
			}
			if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{Roots: []string{root}, IncludeDisk: true,
				IncludeSessions: len(c.sessions) > 0, IncludeOCR: len(c.ocr) > 0}); err != nil {
				t.Fatalf("RunWorkflowPipeline: %v", err)
			}
			skipped := func(ctx context.Context) int {
				runs, err := store.ListPipelineRuns(ctx, 1)
				if err != nil || len(runs) == 0 {
					t.Fatalf("ListPipelineRuns: %v (%d runs)", err, len(runs))
				}
				return runs[0].SkippedPatientData
			}
			admin, owner := skipped(ViewAs(ctx, false)), skipped(ctx)
			if admin != c.wantAdmin {
				t.Errorf("admin skipped_patient_data = %d, want %d (owner view %d)", admin, c.wantAdmin, owner)
			}
			if c.ownerMore != (owner > admin) {
				t.Errorf("owner view %d, admin view %d: owner counts more = %v, want %v", owner, admin, owner > admin, c.ownerMore)
			}
		})
	}
}

// Rows stored before r7 counted a held owner-only node in the admin share and cannot tell it apart, so an
// admin reads all of their held items as the owner's (D4 r8 follow-up F3). Each row is one stored form.
var storedCountCases = []struct {
	name      string
	stored    string // owner_counts_json as an older or current run wrote it
	wantAdmin int    // the admin view's skipped_patient_data; the owner always sees all 3
}{
	{name: "an r6 row, whose owner share left out held owner nodes", stored: `{"total":1,"processed":1,"unchanged":0,"patient":0,"nodes":1,"edges":0}`},
	{name: "an r6 row with part of its held items in the owner share", stored: `{"patient":1}`},
	{name: "a row from before the owner split", stored: ``},
	{name: "holds/a current row keeps its admin share", stored: `{"patient":1,"held_owner_nodes":true}`, wantAdmin: 2},
}

func TestStoredRunsCountHeldItemsForTheirView(t *testing.T) {
	for _, c := range storedCountCases {
		t.Run(c.name, func(t *testing.T) {
			s := NewStore(filepath.Join(t.TempDir(), "df"))
			t.Cleanup(func() { _ = s.Close() })
			db, err := s.openGraphDB()
			if err != nil {
				t.Fatal(err)
			}
			upsertPipelineRun(context.Background(), db, PipelineRun{ID: "pipe-old", Status: "done", TotalItems: 5, ProcessedItems: 5,
				NodesWritten: 5, VectorsIndexed: 5, SkippedPatientData: 3}, nil)
			if _, err := db.Exec(`UPDATE gv_pipeline_runs SET owner_counts_json = ? WHERE id = 'pipe-old'`, c.stored); err != nil {
				t.Fatal(err)
			}
			for _, v := range []struct {
				owner bool
				want  int
			}{{false, c.wantAdmin}, {true, 3}} {
				runs, err := s.ListPipelineRuns(ViewAs(context.Background(), v.owner), 5)
				if err != nil || len(runs) != 1 {
					t.Fatalf("ListPipelineRuns = %d runs, %v", len(runs), err)
				}
				if got := runs[0].SkippedPatientData; got != v.want {
					t.Errorf("owner view %v: skipped_patient_data = %d, want %d", v.owner, got, v.want)
				}
			}
		})
	}
}
