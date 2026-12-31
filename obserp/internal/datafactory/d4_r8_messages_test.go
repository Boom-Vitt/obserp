package datafactory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Class R8-1 (D4 r8): an admin-visible message names no resolved path or folder. PublicError/PublicMessage is the
// one place that builds such a message; the refusals that named a folder no longer do. A later finding is a new
// row in one of these tables.

const labelledName = "ชื่อผู้ป่วย สมชาย ใจดี"

var publicMessageCases = []struct {
	name string
	err  error
	not  []string // none of these may reach the message
	want string   // when set, the exact message
}{
	{name: "a path error", err: &fs.PathError{Op: "open", Path: "/base/" + gatePatientID + "/inbox/a.json", Err: fs.ErrNotExist},
		not: []string{gatePatientID, "/base"}, want: "open <path>: file does not exist"},
	{name: "a %s path", err: fmt.Errorf("not a folder: %s", "/base/inbox-alias"), not: []string{"/base", "inbox-alias"}},
	{name: "a %q path with spaces and a Thai labelled name", err: fmt.Errorf("cannot read %q", "/base/My Folder/"+labelledName+"/x"),
		not: []string{"/base", "My Folder", "สมชาย"}},
	{name: "a path before a bracket", err: fmt.Errorf("no pairs under %s (2 missing)", "/base/"+gatePatientID+"/inbox"),
		not: []string{gatePatientID, "/base"}},
	{name: "a home path", err: errors.New("scan ~/Desktop/" + gatePatientID + "/inbox: denied"), not: []string{gatePatientID, "Desktop"}},
	{name: "a relative path with an ID", err: errors.New("open " + gatePatientID + "/inbox: no such file"), not: []string{gatePatientID}},
	{name: "a file name with an ID", err: errors.New("failed to parse " + gatePatientID + ".json as zip or JSON"), not: []string{gatePatientID}},
	{name: "a wrapped path error", err: fmt.Errorf("collect: %w", &fs.PathError{Op: "lstat", Path: "/base/x/" + labelledName, Err: fs.ErrPermission}),
		not: []string{"/base", "สมชาย"}},
	{name: "a key=path", err: errors.New("bad root=/base/" + gatePatientID), not: []string{gatePatientID, "/base"}},
	{name: "a JSON path", err: errors.New(`{"path":"/base/` + gatePatientID + `"}`), not: []string{gatePatientID, "/base"}},
	{name: "a path on its own line", err: errors.New("failed\n/base/" + gatePatientID + "/inbox\nretry"), not: []string{gatePatientID, "/base"}},
	{name: "a sentinel with a folder", err: fmt.Errorf("%w: %s", ErrUnconfirmedScanRoot, "/base/"+gatePatientID), not: []string{gatePatientID, "/base"}},
	{name: "a path right after a colon", err: errors.New("stat failed:/base/inbox-alias"), not: []string{"/base", "inbox-alias"}},

	{name: "holds/nil", err: nil, want: ""},
	{name: "holds/a plain message", err: errors.New("OCR folder is required"), want: "OCR folder is required"},
	{name: "holds/a URL with a query", err: errors.New(`Get "https://export.arxiv.org/api/query?q=x": EOF`), want: `Get "https://export.arxiv.org/api/query?q=x": EOF`},
	{name: "holds/a clock time", err: errors.New("retry at 12:30/14:00"), want: "retry at 12:30/14:00"},
	{name: "holds/a URL", err: errors.New(`Post "http://127.0.0.1:8080/v1/chat/completions": connection refused`),
		want: `Post "http://127.0.0.1:8080/v1/chat/completions": connection refused`},
	{name: "holds/a word with a slash", err: errors.New("role group/world not found"), want: "role group/world not found"},
	{name: "holds/Thai text", err: errors.New("ไม่พบโฟลเดอร์ที่ยืนยันแล้ว"), want: "ไม่พบโฟลเดอร์ที่ยืนยันแล้ว"},
	{name: "holds/a sentinel", err: ErrScanRootUnavailable, want: ErrScanRootUnavailable.Error()},
	{name: "holds/the reason after a path", err: errors.New("open /tmp/x: no such file or directory"), want: "open <path>: no such file or directory"},
}

// adminErrorLines store an error for an admin answer or report and must build it with PublicError. These runs
// need the local MLX runtime, so the rule is checked on the source; a later site is one more row.
var adminErrorLines = []struct{ file, marker string }{
	{"roles_finetune.go", "run.Error = "},
	{"benchmark.go", "baseErrStr = "},
	{"benchmark.go", "ftErrStr = "},
}

func TestAdminErrorLinesUsePublicError(t *testing.T) {
	for _, row := range adminErrorLines {
		body, err := os.ReadFile(row.file)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for i, line := range strings.Split(string(body), "\n") {
			if !strings.Contains(line, row.marker) || strings.HasSuffix(strings.TrimSpace(line), `""`) {
				continue
			}
			found = true
			if strings.Contains(line, ".Error()") || !strings.Contains(line, "PublicError(") {
				t.Errorf("%s:%d stores an error's own text: %s", row.file, i+1, strings.TrimSpace(line))
			}
		}
		if !found {
			t.Errorf("%s: no line holds %q", row.file, row.marker)
		}
	}
}

func TestPublicMessageNamesNoFolder(t *testing.T) {
	for _, c := range publicMessageCases {
		t.Run(c.name, func(t *testing.T) {
			got := PublicError(c.err)
			for _, s := range c.not {
				if strings.Contains(got, s) {
					t.Errorf("PublicError = %q carries %q", got, s)
				}
			}
			if c.err != nil && got == "" {
				t.Error("PublicError dropped the whole message")
			}
			if c.want != "" || c.err == nil {
				if got != c.want {
					t.Errorf("PublicError = %q, want %q", got, c.want)
				}
			}
		})
	}
}

// heldForms are folders an admin can name whose real place, or whose name, holds patient data.
var heldForms = []struct {
	name   string
	secret string
	typed  func(t *testing.T, base string) string // the folder as the admin types it; base is the resolved temp root
}{
	{name: "an alias to a patient-ID folder", secret: gatePatientID, typed: func(t *testing.T, base string) string {
		real := filepath.Join(base, gatePatientID, "inbox")
		writeOCRPair(t, real)
		mustLink(t, real, filepath.Join(base, "alias"))
		return filepath.Join(base, "alias")
	}},
	{name: "a link in a parent folder", secret: gatePatientID, typed: func(t *testing.T, base string) string {
		writeOCRPair(t, filepath.Join(base, gatePatientID, "case", "inbox"))
		mustLink(t, filepath.Join(base, gatePatientID), filepath.Join(base, "lnk"))
		return filepath.Join(base, "lnk", "case", "inbox")
	}},
	{name: "a case alias of a link", secret: gatePatientID, typed: func(t *testing.T, base string) string {
		real := filepath.Join(base, gatePatientID, "inbox")
		writeOCRPair(t, real)
		mustLink(t, real, filepath.Join(base, "Alias"))
		return filepath.Join(base, "ALIAS")
	}},
	{name: "a patient-ID folder", secret: gatePatientID, typed: func(t *testing.T, base string) string {
		writeOCRPair(t, filepath.Join(base, gatePatientID, "inbox"))
		return filepath.Join(base, gatePatientID, "inbox")
	}},
	{name: "a labelled patient name folder", secret: "สมชาย", typed: func(t *testing.T, base string) string {
		writeOCRPair(t, filepath.Join(base, labelledName))
		return filepath.Join(base, labelledName)
	}},
	{name: "a missing folder under a patient ID", secret: gatePatientID, typed: func(t *testing.T, base string) string {
		return filepath.Join(base, gatePatientID, "gone")
	}},
}

// writeOCRPair writes one clean image + text pair.
func writeOCRPair(t *testing.T, dir string) {
	t.Helper()
	mustWrite(t, filepath.Join(dir, "img.png"), "png")
	mustWrite(t, filepath.Join(dir, "manifest.jsonl"), `{"image":"img.png","text":"ใบเสร็จ ยอดรวม 70 บาท"}`+"\n")
}

// adminEntryPoints return the error an admin request gets for a folder. rawClean: the refusal itself names no
// folder (it is built from the resolved one); otherwise only the public message must be clean.
var adminEntryPoints = []struct {
	name     string
	rawClean bool
	run      func(t *testing.T, s *Store, typed string) error
}{
	{name: "AddOCR", rawClean: true, run: func(t *testing.T, s *Store, typed string) error {
		_, err := s.AddOCR(typed)
		return err
	}},
	{name: "RequireConfirmedRoots", rawClean: true, run: func(t *testing.T, s *Store, typed string) error {
		_, err := s.RequireConfirmedRoots(context.Background(), []string{typed})
		return err
	}},
	{name: "ImportFile", run: func(t *testing.T, s *Store, typed string) error {
		_, err := s.ImportFile(filepath.Join(typed, "export.json"))
		return err
	}},
	// A run's error is listed and streamed as stored (rows from before r8 included), so the listing is the message.
	{name: "a stored pipeline run", rawClean: true, run: func(t *testing.T, s *Store, typed string) error {
		db, err := s.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		resolved, rErr := filepath.EvalSymlinks(typed)
		if rErr != nil {
			resolved = typed
		}
		var streamed []string
		stored := "discover: lstat " + resolved + ": permission denied"
		upsertPipelineRun(context.Background(), db, PipelineRun{ID: "pipe-err", Status: "failed"}, nil)
		upsertPipelineRun(context.Background(), db, PipelineRun{ID: "pipe-err", Status: "failed",
			Error: stored}, func(r PipelineRun) { streamed = append(streamed, r.Error) })
		// D3's write gate refuses a held error, so the pre-r8 row is written the way pre-r8 code wrote it.
		if _, err := db.Exec(`UPDATE gv_pipeline_runs SET error = ? WHERE id = 'pipe-err'`, stored); err != nil {
			t.Fatal(err)
		}
		for _, vctx := range []context.Context{ViewAs(context.Background(), false), context.Background()} {
			runs, err := s.ListPipelineRuns(vctx, 5)
			if err != nil || len(runs) != 1 {
				t.Fatalf("ListPipelineRuns = %d runs, %v", len(runs), err)
			}
			streamed = append(streamed, runs[0].Error)
		}
		return errors.New(strings.Join(streamed, "\n"))
	}},
}

func TestAdminErrorsNameNoFolder(t *testing.T) {
	for _, f := range heldForms {
		for _, e := range adminEntryPoints {
			t.Run(f.name+"/"+e.name, func(t *testing.T) {
				base, err := filepath.EvalSymlinks(safeTempDir(t))
				if err != nil {
					t.Fatal(err)
				}
				s := NewStore(filepath.Join(base, "df"))
				t.Cleanup(func() { _ = s.Close() })
				if err := s.BindWorkspace(context.Background(), "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
					t.Fatal(err)
				}
				typed := f.typed(t, base)
				got := e.run(t, s, typed)
				if got == nil {
					t.Fatalf("%s(%s) = nil error, want a refusal", e.name, f.name)
				}
				msgs := map[string]string{"public": PublicError(got)}
				if e.rawClean {
					msgs["raw"] = got.Error()
				}
				for kind, msg := range msgs {
					if msg == "" {
						t.Errorf("%s message is empty", kind)
					}
					for _, s := range []string{f.secret, base} {
						if strings.Contains(msg, s) {
							t.Errorf("%s message %q carries %q", kind, msg, s)
						}
					}
				}
			})
		}
	}
}

// The refusals keep their meaning: a sentinel still matches, and the counts stay in the OCR refusal.
func TestCleanRefusalsKeepTheirMeaning(t *testing.T) {
	base, err := filepath.EvalSymlinks(safeTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(filepath.Join(base, "df"))
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	if err := s.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatal(err)
	}
	clean := filepath.Join(base, "clean")
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RequireConfirmedRoots(ctx, []string{clean}); !errors.Is(err, ErrUnconfirmedScanRoot) {
		t.Errorf("RequireConfirmedRoots(unconfirmed) = %v, want ErrUnconfirmedScanRoot", err)
	}
	mustWrite(t, filepath.Join(clean, "manifest.jsonl"), `{"image":"gone.png","text":"ใบเสร็จ"}`+"\n")
	if _, err := s.AddOCR(clean); err == nil || !strings.Contains(err.Error(), "1 records pointed at missing images") {
		t.Errorf("AddOCR(no pairs) = %v, want the missing count", err)
	}
}
