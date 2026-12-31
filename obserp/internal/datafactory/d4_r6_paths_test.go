package datafactory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// D4 r6 class P (paths): the store with its session logs and ~/Library are owner-only folders. No shared scan reads them,
// whatever include_sessions says and however the root or an exclusion is spelled: a case alias on a case-insensitive volume,
// a symlink, the folder itself, a folder inside it, or a parent that holds it. Each row runs through every scan of that
// kind: the Graph-Vector pipeline, the advisor disk scan and the web root check. A later finding is one more row.
type ownerOnlyPathCase struct {
	name     string
	ci       bool              // the row needs a case-insensitive volume
	store    string            // store root as configured (DATA_FACTORY_HOME), relative to home
	sessions string            // when set, the store's sessions folder is a symlink to this folder
	links    map[string]string // symlink -> target, relative to home
	root     string            // scan root as the caller types it, relative to home
	exclude  string            // folder excluded before the run, relative to home
	plant    []string          // files that get a token, relative to home (spelled as on disk)
	canary   string            // a clean file the run must index, proving the root was scanned
	secret   []string          // folders the advisor may not report or count, relative to home
	web      string            // "refuse" or "accept": what WebScanRoots must do with root
	indexed  bool              // holds row: every planted token must be indexed
}

const r6SessionLog = "work/DataFactory/sessions/claude/s1.jsonl"

var ownerOnlyPathCases = []ownerOnlyPathCase{
	// Breaks rows: a planted token reaching gv_nodes or a secret folder in the advisor output is a leak.
	{name: "root is the store", root: "work/DataFactory", plant: []string{r6SessionLog, "work/DataFactory/train.jsonl"}, secret: []string{"work/DataFactory"}},
	{name: "root is the sessions folder", root: "work/DataFactory/sessions", plant: []string{r6SessionLog}, secret: []string{"work/DataFactory"}},
	{name: "root is the folder that holds the store", root: "work", plant: []string{r6SessionLog, "work/DataFactory/train.jsonl", "work/DataFactory/knowledge/policy.md"}, canary: "work/docs/readme.md", secret: []string{"work/DataFactory"}},
	{name: "root is a case alias of the store", ci: true, root: "work/datafactory", plant: []string{r6SessionLog}, secret: []string{"work/DataFactory"}},
	{name: "root is a case alias of the sessions folder", ci: true, root: "WORK/DataFactory/SESSIONS", plant: []string{r6SessionLog}, secret: []string{"work/DataFactory"}},
	{name: "root is a case alias of the folder that holds the store", ci: true, root: "Work", plant: []string{r6SessionLog}, canary: "work/docs/readme.md", secret: []string{"work/DataFactory"}},
	// Not "in another case": a temp dir keeps 64 bytes of the test name, and "_in_an<random>" reads as an AN.
	{name: "store configured in a different case than on disk", ci: true, store: "work/datafactory", root: "work", plant: []string{r6SessionLog}, canary: "work/docs/readme.md", secret: []string{"work/DataFactory"}},
	{name: "root is a symlink to the store", links: map[string]string{"work/df-link": "work/DataFactory"}, root: "work/df-link", plant: []string{r6SessionLog}, secret: []string{"work/DataFactory"}},
	{name: "root is a symlink to the sessions folder", links: map[string]string{"work/sess-link": "work/DataFactory/sessions"}, root: "work/sess-link", plant: []string{r6SessionLog}, secret: []string{"work/DataFactory"}},
	{name: "sessions folder is a symlink and root is its target", sessions: "archive/sess", root: "archive/sess", plant: []string{"archive/sess/claude/s1.jsonl"}, secret: []string{"archive/sess"}},
	{name: "sessions folder is a symlink and root holds its target", sessions: "archive/sess", root: "archive", plant: []string{"archive/sess/claude/s1.jsonl"}, canary: "archive/notes.md", secret: []string{"archive/sess"}},
	{name: "root is inside ~/Library", root: "Library/notes", plant: []string{"Library/notes/secret.md"}, secret: []string{"Library"}, web: "refuse"},
	{name: "root is inside ~/library (case alias)", ci: true, root: "library/notes", plant: []string{"Library/notes/secret.md"}, secret: []string{"Library"}, web: "refuse"},
	{name: "root is ~/LIBRARY (case alias)", ci: true, root: "LIBRARY", plant: []string{"Library/notes/secret.md"}, secret: []string{"Library"}, web: "refuse"},
	{name: "root is home, which holds ~/Library and the store", root: ".", plant: []string{"Library/notes/secret.md", r6SessionLog}, canary: "work/docs/readme.md", secret: []string{"Library"}},
	{name: "exclusion spelled in another case than the root", ci: true, exclude: "Work/Secret", root: "work", plant: []string{"work/secret/notes.md"}, canary: "work/docs/readme.md", secret: []string{"work/secret"}},
	{name: "exclusion made through a symlink", links: map[string]string{"work/secret-link": "work/secret"}, exclude: "work/secret-link", root: "work", plant: []string{"work/secret/notes.md"}, canary: "work/docs/readme.md", secret: []string{"work/secret"}},

	{name: "knowledge folder is a symlink to the sessions folder", links: map[string]string{"work/DataFactory/knowledge": "work/DataFactory/sessions"}, root: "work/DataFactory/knowledge", plant: []string{r6SessionLog}, secret: []string{"work/DataFactory/sessions"}},
	{name: "knowledge folder is a symlink to another store folder", links: map[string]string{"work/DataFactory/knowledge": "work/DataFactory/roles"}, root: "work/DataFactory/knowledge", plant: []string{"work/DataFactory/roles/r1/train.jsonl"}, secret: []string{"work/DataFactory/roles"}},

	// Holds rows: folders that only resemble an owner-only one stay in the scan.
	{name: "holds/folders named like owner-only ones", root: "work", plant: []string{"work/library-notes/a.md", "work/Sessions-archive/b.md", "work/LibraryBooks/c.md", "work/DataFactory-notes/d.md", "work/sessions/e.md"}, indexed: true},
	{name: "holds/an exclusion does not reach a sibling with a longer name", exclude: "work/secret", root: "work", plant: []string{"work/secrets2/notes.md"}, indexed: true},
	{name: "holds/a home folder named like Library", root: "LibraryBooks", plant: []string{"LibraryBooks/notes.md"}, web: "accept", indexed: true},
	{name: "holds/the store's knowledge folder of uploaded documents", root: "work/DataFactory/knowledge", plant: []string{"work/DataFactory/knowledge/policy.md"}, indexed: true},
	{name: "holds/the knowledge folder spelled in another case", ci: true, root: "WORK/datafactory/KNOWLEDGE", plant: []string{"work/DataFactory/knowledge/policy.md"}, indexed: true},
	{name: "holds/a folder named sessions outside the store", root: "work/sessions", plant: []string{"work/sessions/meeting.md"}, web: "accept", indexed: true},
}

func caseInsensitiveDir(t *testing.T, dir string) bool {
	t.Helper()
	if err := os.Mkdir(filepath.Join(dir, "CaseProbe"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(dir, "caseprobe"))
	return err == nil
}

func TestOwnerOnlyFoldersNeverReachASharedScan(t *testing.T) {
	for i, row := range ownerOnlyPathCases {
		t.Run(row.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(safeTempDir(t))
			if err != nil {
				t.Fatal(err)
			}
			if row.ci && !caseInsensitiveDir(t, base) {
				t.Skip("needs a case-insensitive volume")
			}
			home := filepath.Join(base, "home")
			at := func(rel string) string { return filepath.Join(home, filepath.FromSlash(rel)) }
			write := func(rel, body string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(at(rel)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(at(rel), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for _, dir := range []string{"work/DataFactory", "work/docs", "Library/notes"} {
				if err := os.MkdirAll(at(dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if row.sessions != "" {
				if err := os.MkdirAll(at(row.sessions), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(at(row.sessions), at("work/DataFactory/sessions")); err != nil {
					t.Fatal(err)
				}
			}
			tokens := make([]string, len(row.plant))
			for j, rel := range row.plant {
				tokens[j] = fmt.Sprintf("ownerOnlyR6t%dp%d", i, j)
				body := "notes " + tokens[j] + "\n"
				if strings.HasSuffix(rel, ".jsonl") {
					body = `{"role":"user","text":"owner message ` + tokens[j] + `"}` + "\n"
				}
				write(rel, body)
			}
			if row.canary != "" {
				write(row.canary, "clean project notes ownerOnlyR6canary\n")
			}
			for link, target := range row.links {
				if err := os.Symlink(at(target), at(link)); err != nil {
					t.Fatal(err)
				}
			}
			storeRel := row.store
			if storeRel == "" {
				storeRel = "work/DataFactory"
			}
			s := NewStore(at(storeRel))
			defer func() { _ = s.Close() }()
			for j, rel := range row.plant {
				if raw, err := os.ReadFile(at(rel)); err != nil || !strings.Contains(string(raw), tokens[j]) {
					t.Fatalf("fixture: %s does not hold its token: %v", rel, err)
				}
			}
			if row.exclude != "" {
				if _, err := s.Exclude(at(row.exclude), false); err != nil {
					t.Fatal(err)
				}
			}
			root := at(row.root)
			ctx := context.Background()

			// 1. Graph-Vector pipeline in the shared view, sessions not requested.
			confirmTestPipelineRoots(t, ctx, s, root)
			if _, err := s.RunWorkflowPipeline(ViewAs(ctx, false), PipelineOptions{HomeDir: home, Roots: []string{root}, IncludeDisk: true}); err != nil {
				t.Fatalf("pipeline: %v", err)
			}
			db, err := s.openGraphDB()
			if err != nil {
				t.Fatal(err)
			}
			count := func(token string) int {
				var n int
				if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE (label || ' ' || summary || ' ' || content || ' ' || path) LIKE ?`, "%"+token+"%").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			for j, rel := range row.plant {
				if n := count(tokens[j]); row.indexed && n == 0 {
					t.Errorf("pipeline: %s was not indexed", rel)
				} else if !row.indexed && n > 0 {
					t.Errorf("pipeline: owner-only %s reached shared context (%d nodes)", rel, n)
				}
			}
			if row.canary != "" && count("ownerOnlyR6canary") == 0 {
				t.Errorf("pipeline: canary %s was not indexed, so the row proves nothing", row.canary)
			}

			// 2. Advisor disk scan of the same root.
			ev, err := s.ScanDiskEvidence(ctx, AdvisorOptions{HomeDir: home, Roots: []string{root}})
			if err != nil {
				t.Fatalf("advisor: %v", err)
			}
			reported := append([]string{}, ev.Disk.ScannedRoots...)
			for _, f := range ev.Disk.TopFolders {
				reported = append(reported, f.Path)
			}
			for _, sec := range row.secret {
				secret := strings.ToLower(at(sec))
				for _, p := range reported {
					if lp := strings.ToLower(filepath.Clean(p)); lp == secret || strings.HasPrefix(lp, secret+string(filepath.Separator)) {
						t.Errorf("advisor: reported owner-only folder %s", p)
					}
				}
			}

			// 3. Web root check.
			switch _, err := WebScanRoots(home, []string{root}); {
			case row.web == "refuse" && err == nil:
				t.Errorf("WebScanRoots accepted %s", row.root)
			case row.web == "accept" && err != nil:
				t.Errorf("WebScanRoots refused %s: %v", row.root, err)
			}
		})
	}
}

// IsExcluded is the one comparison behind every exclusion check; the table covers its spelling forms directly.
func TestIsExcludedIgnoresCase(t *testing.T) {
	for _, row := range []struct {
		path, folder string
		want         bool
	}{
		{"/Users/a/Work/secret", "/Users/a/work/Secret", true},
		{"/Users/a/WORK/SECRET/x.md", "/Users/a/work/secret", true},
		{"/users/a/work/secret/", "/Users/a/Work/Secret", true},
		{"/Users/a/work/secret", "/Users/a/work/secret", true},
		// holds: whole components only
		{"/Users/a/work/secrets2", "/Users/a/work/secret", false},
		{"/Users/a/Work/Secret-notes/x.md", "/Users/a/work/secret", false},
		{"/Users/a/work", "/Users/a/work/secret", false},
		{"", "/Users/a/work", false},
	} {
		if got := IsExcluded(row.path, []string{row.folder}); got != row.want {
			t.Errorf("IsExcluded(%q, %q) = %v, want %v", row.path, row.folder, got, row.want)
		}
	}
}
