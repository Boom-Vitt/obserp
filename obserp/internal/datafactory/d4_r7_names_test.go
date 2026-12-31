package datafactory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Class 4 (D4 r7): a folder's name is content. Scan roots, folder and project names and OCR image paths pass the
// patient gate before they reach a pipeline run (stored, streamed or listed), the advisor's evidence (its API
// answer, model prompt and saved report all come from it) or the OCR store. Each row is one form of name.

var folderNameCases = []struct {
	name   string
	folder string // a folder under each scanned place; its first segment is what must not leak
	held   bool
}{
	{name: "a folder named by a national ID", folder: gatePatientID, held: true},
	{name: "a folder named by a labelled patient name", folder: "ชื่อผู้ป่วย สมชาย ใจดี", held: true},
	{name: "a national ID in a parent folder", folder: gatePatientID + "/proj", held: true},
	{name: "holds/a clean Thai folder", folder: "รายงานประจำเดือน"},
	{name: "holds/a folder with a year number", folder: "invoices-2026"},
}

func TestFolderNamesPassThePatientGate(t *testing.T) {
	for _, c := range folderNameCases {
		t.Run(c.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(safeTempDir(t))
			if err != nil {
				t.Fatal(err)
			}
			s := NewStore(filepath.Join(base, "df"))
			t.Cleanup(func() { _ = s.Close() })
			home := filepath.Join(base, "home")
			named, work := filepath.Join(home, c.folder), filepath.Join(home, "work")
			mustWrite(t, filepath.Join(named, "notes.md"), "plain build notes for the team")
			mustWrite(t, filepath.Join(work, c.folder, "data.csv"), "a,b\n1,2\n")
			writeCountSession(t, s, "s1", "/work/"+filepath.ToSlash(c.folder), "please build the weekly report")
			scan := filepath.Join(base, "scan")
			mustWrite(t, filepath.Join(scan, c.folder, "img.png"), "png")
			mustWrite(t, filepath.Join(scan, c.folder, "manifest.jsonl"), `{"image":"img.png","text":"ใบเสร็จ ยอดรวม 70 บาท"}`+"\n")

			ctx := context.Background()
			secret := strings.Split(c.folder, "/")[0]
			if _, err := s.AddOCR(scan); err != nil && !c.held { // with its one record held, nothing is left to add
				t.Fatalf("AddOCR: %v", err)
			}
			if c.held { // the held folder as the OCR root itself: the refusal names no folder (r8)
				_, err := s.AddOCR(filepath.Join(scan, c.folder))
				if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(PublicError(err), secret) {
					t.Errorf("AddOCR refusal = %v, want one that names no %q", err, secret)
				}
			}
			if err := s.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
				t.Fatalf("BindWorkspace: %v", err)
			}
			roots := []string{named, work}
			// D3 holds a held folder at confirm, before any run (stricter than D4's drop-on-run); the refusal names
			// no folder and the run still scans the held name inside the clean root, its session and the OCR store.
			confirm := roots
			if c.held {
				_, err := s.ConfirmWorkspaceRoots(ctx, roots)
				if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(PublicError(err), secret) {
					t.Errorf("ConfirmWorkspaceRoots refusal = %v, want one that names no %q", err, secret)
				}
				confirm = []string{work}
			}
			if _, err := s.ConfirmWorkspaceRoots(ctx, confirm); err != nil {
				t.Fatalf("ConfirmWorkspaceRoots: %v", err)
			}
			var progress []PipelineRun
			if _, err := s.RunWorkflowPipeline(ViewAs(ctx, false), PipelineOptions{HomeDir: home, Roots: confirm, IncludeDisk: true,
				OnProgress: func(r PipelineRun) { progress = append(progress, r) }}); err != nil {
				t.Fatalf("RunWorkflowPipeline: %v", err)
			}
			adminRuns, err := s.ListPipelineRuns(ViewAs(ctx, false), 5)
			if err != nil {
				t.Fatal(err)
			}
			ownerRuns, err := s.ListPipelineRuns(ctx, 5)
			if err != nil {
				t.Fatal(err)
			}
			ev, err := s.ScanDiskEvidence(ctx, AdvisorOptions{HomeDir: home, Roots: roots})
			if err != nil {
				t.Fatal(err)
			}
			if len(adminRuns) != 1 || len(ownerRuns) != 1 {
				t.Fatalf("runs listed: admin %d, owner %d, want 1 each", len(adminRuns), len(ownerRuns))
			}
			// D3 names the OCR file by its root (scan-<hash>.jsonl); read every one the store holds.
			ocrFiles, err := filepath.Glob(filepath.Join(s.OCRDir(), "scan*.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			var ocrStored []byte
			for _, f := range ocrFiles {
				b, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				ocrStored = append(ocrStored, b...)
			}
			for place, v := range map[string]any{"progress": progress, "admin runs": adminRuns, "owner runs": ownerRuns,
				"advisor evidence": ev, "ocr store": string(ocrStored)} {
				raw, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				var text string
				if err := json.Unmarshal(raw, &text); err != nil { // anything but the OCR file: search the JSON as sent
					text = string(raw)
				}
				if got := strings.Contains(text, secret); got == c.held {
					t.Errorf("%s: carries %q = %v, want %v", place, secret, got, !c.held)
				}
			}
		})
	}
}

// A run stored before r7 kept its roots as given, so ListPipelineRuns drops held roots on read too.
func TestStoredRunRootsPassThePatientGateOnRead(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "df"))
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	db, err := s.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for _, c := range folderNameCases {
		roots = append(roots, "/home/u/"+c.folder)
	}
	// D3's write gate refuses these roots, so the pre-r7 row is written the way pre-r7 code wrote it.
	upsertPipelineRun(ctx, db, PipelineRun{ID: "pipe-old", Status: "done"}, nil)
	rootsRaw, _ := json.Marshal(roots)
	if _, err := db.Exec(`UPDATE gv_pipeline_runs SET roots_json = ? WHERE id = 'pipe-old'`, string(rootsRaw)); err != nil {
		t.Fatal(err)
	}
	for view, vctx := range map[string]context.Context{"admin": ViewAs(ctx, false), "owner": ctx} {
		runs, err := s.ListPipelineRuns(vctx, 5)
		if err != nil || len(runs) != 1 {
			t.Fatalf("%s: ListPipelineRuns = %d runs, %v", view, len(runs), err)
		}
		for _, c := range folderNameCases {
			secret := strings.Split(c.folder, "/")[0]
			if got := strings.Contains(strings.Join(runs[0].Roots, "\n"), secret); got == c.held {
				t.Errorf("%s view, %s: roots carry %q = %v, want %v", view, c.name, secret, got, !c.held)
			}
		}
	}
}
