package datafactory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Class 3 (D4 r7): a file the store lists from its own OCR folder is read only when its real place is that folder.
// The store never makes links, so a link there (to a session, an excluded folder or anywhere else) leads to data
// the shared scan would refuse. Every reader of OCR manifests (graph, profile, advisor) must agree.

type ocrLinkCase struct {
	name       string
	plant      func(t *testing.T, s *Store, base, manifest string) // manifest: a real file holding the row's token
	linkedRoot bool                                                // open the store through a linked parent folder
	indexed    bool
}

func mustLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

var ocrLinkCases = []ocrLinkCase{
	// breaks: a manifest whose real place is not the store's OCR folder is never read
	{name: "a manifest linked to an owner session file", plant: func(t *testing.T, s *Store, base, body string) {
		sess := filepath.Join(s.SessionsDir(), "claude", "s1.jsonl")
		mustWrite(t, sess, body)
		mustLink(t, sess, filepath.Join(s.OCRDir(), "m.jsonl"))
	}},
	{name: "a manifest linked by a relative path to an owner session file", plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(s.SessionsDir(), "claude", "s1.jsonl"), body)
		mustLink(t, filepath.Join("..", "sessions", "claude", "s1.jsonl"), filepath.Join(s.OCRDir(), "m.jsonl"))
	}},
	{name: "a manifest linked through a chain of links", plant: func(t *testing.T, s *Store, base, body string) {
		sess := filepath.Join(s.SessionsDir(), "claude", "s1.jsonl")
		mustWrite(t, sess, body)
		mustLink(t, sess, filepath.Join(base, "hop.jsonl"))
		mustLink(t, filepath.Join(base, "hop.jsonl"), filepath.Join(s.OCRDir(), "m.jsonl"))
	}},
	{name: "a manifest linked to a file in an excluded folder", plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(base, "secret", "m.jsonl"), body)
		mustLink(t, filepath.Join(base, "secret", "m.jsonl"), filepath.Join(s.OCRDir(), "m.jsonl"))
	}},
	{name: "the OCR folder is a link into the sessions folder", plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(s.SessionsDir(), "claude", "s1.jsonl"), body)
		mustLink(t, filepath.Join(s.SessionsDir(), "claude"), s.OCRDir())
	}},
	{name: "the OCR folder is a link to an excluded folder", plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(base, "secret", "m.jsonl"), body)
		mustLink(t, filepath.Join(base, "secret"), s.OCRDir())
	}},
	{name: "a manifest linked to a clean file outside the store", plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(base, "outside", "m.jsonl"), body)
		mustLink(t, filepath.Join(base, "outside", "m.jsonl"), filepath.Join(s.OCRDir(), "m.jsonl"))
	}},
	{name: "a folder named like a manifest", plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(s.OCRDir(), "m.jsonl", "inner.jsonl"), body)
	}},
	{name: "a regular manifest in an OCR folder the owner excluded", plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(s.OCRDir(), "m.jsonl"), body)
		if _, err := s.Exclude(s.OCRDir(), false); err != nil {
			t.Fatal(err)
		}
	}},
	// holds: the store's own OCR files still index
	{name: "a regular manifest in the store's OCR folder", indexed: true, plant: func(t *testing.T, s *Store, base, body string) {
		mustWrite(t, filepath.Join(s.OCRDir(), "m.jsonl"), body)
	}},
	{name: "a regular manifest in a store opened through a linked parent folder", linkedRoot: true, indexed: true,
		plant: func(t *testing.T, s *Store, base, body string) {
			mustWrite(t, filepath.Join(s.OCRDir(), "m.jsonl"), body)
		}},
}

func TestOCRManifestsAreReadOnlyFromTheStoresOwnFolder(t *testing.T) {
	for _, c := range ocrLinkCases {
		t.Run(c.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(safeTempDir(t))
			if err != nil {
				t.Fatal(err)
			}
			storeDir := filepath.Join(base, "df")
			if err := os.MkdirAll(storeDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if c.linkedRoot {
				mustLink(t, base, filepath.Join(base, "..", filepath.Base(base)+"-link"))
				storeDir = filepath.Join(base+"-link", "df")
			}
			s := NewStore(storeDir)
			t.Cleanup(func() { _ = s.Close() })
			home := filepath.Join(base, "home")
			mustWrite(t, filepath.Join(home, "notes.md"), "plain build notes for the team")
			if err := os.MkdirAll(filepath.Join(base, "secret"), 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Exclude(filepath.Join(base, "secret"), false); err != nil {
				t.Fatal(err)
			}
			const tok = "ocrLinkR7token"
			body := `{"image":"` + filepath.ToSlash(filepath.Join(home, "scan.png")) + `","source_path":"` +
				filepath.ToSlash(filepath.Join(home, "scan.pdf")) + `","text":"` + tok + ` ใบเสร็จ ยอดรวม 70 บาท","split":"train"}` + "\n"
			c.plant(t, s, base, body)

			ctx := context.Background()
			if err := s.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
				t.Fatalf("BindWorkspace: %v", err)
			}
			if _, err := s.ConfirmWorkspaceRoots(ctx, []string{home}); err != nil {
				t.Fatalf("ConfirmWorkspaceRoots: %v", err)
			}
			if _, err := s.RunWorkflowPipeline(ViewAs(ctx, false), PipelineOptions{HomeDir: home, Roots: []string{home},
				IncludeDisk: true, IncludeOCR: true}); err != nil {
				t.Fatalf("RunWorkflowPipeline: %v", err)
			}
			db, err := s.openGraphDB()
			if err != nil {
				t.Fatal(err)
			}
			var nodes int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE kind = 'ocr'
				AND (content LIKE '%'||?||'%' OR summary LIKE '%'||?||'%' OR label LIKE '%'||?||'%')`, tok, tok, tok).Scan(&nodes); err != nil {
				t.Fatal(err)
			}
			if got := nodes > 0; got != c.indexed {
				t.Errorf("graph: OCR node holds the manifest text = %v, want %v", got, c.indexed)
			}
			prof, err := s.Profile()
			if err != nil {
				t.Fatal(err)
			}
			if got := prof.OCRPairs > 0; got != c.indexed {
				t.Errorf("profile: counts the manifest = %v (%d pairs), want %v", got, prof.OCRPairs, c.indexed)
			}
			ev, err := s.ScanDiskEvidence(ctx, AdvisorOptions{HomeDir: home, Roots: []string{home}})
			if err != nil {
				t.Fatal(err)
			}
			if got := ev.Profile.OCRPairs > 0; got != c.indexed {
				t.Errorf("advisor: counts the manifest = %v (%d pairs), want %v", got, ev.Profile.OCRPairs, c.indexed)
			}
		})
	}
}

// The strict reader (sessions, OCR, graph parts) refuses a named link itself, so a caller that lists without
// ocrManifests still never reads through one. Each row is one form; the regular file must still be read.
func TestStrictJSONLReaderRefusesLinks(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real.jsonl")
	mustWrite(t, real, `{"text":"ok"}`+"\n")
	mustLink(t, real, filepath.Join(base, "link.jsonl"))
	mustLink(t, filepath.Join(base, "link.jsonl"), filepath.Join(base, "chain.jsonl"))
	mustLink(t, "real.jsonl", filepath.Join(base, "relative.jsonl"))
	if err := os.MkdirAll(filepath.Join(base, "dir.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		read bool
	}{{"link.jsonl", false}, {"chain.jsonl", false}, {"relative.jsonl", false}, {"dir.jsonl", false}, {"real.jsonl", true}} {
		rows := 0
		_, err := streamStrictJSONL(filepath.Join(base, c.name), func([]byte, map[string]any) bool { rows++; return true })
		if got := err == nil && rows == 1; got != c.read {
			t.Errorf("%s: read = %v (err %v, %d rows), want %v", c.name, got, err, rows, c.read)
		}
	}
}
