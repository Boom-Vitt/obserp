package datafactory

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func round4Require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func round4Store(t *testing.T, root string) *Store {
	t.Helper()
	s := NewStore(root)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func round4SavePair(t *testing.T, s *Store, id, marker string) {
	t.Helper()
	cwd := s.Root
	n, err := s.Save("codex", id, []ParsedMessage{
		{Role: "user", Text: "Please explain this long synthetic fixture for our local transcript " + marker, CWD: &cwd},
		{Role: "assistant", Text: "ใบเสร็จ ยอดรวม 70 บาท"},
	})
	if err != nil || n != 2 {
		t.Fatalf("save pair: %d records, %v", n, err)
	}
}

func round4Session(s *Store, id string) string {
	return filepath.Join(s.SessionsDir(), "codex", id+".jsonl")
}

func round4LiteralNames() [][2]string {
	return [][2]string{{"user?", "userA"}, {"worker*", "workerOne"}, {"a[1]", "a1"}, {"ร้าน", "ร้านอื่น"}, {"plain", "neighbor"}}
}

func round4CheckNames(t *testing.T, name string) {
	t.Helper()
	if runtime.GOOS == "windows" && strings.ContainsAny(name, "?*") {
		t.Skip("this name is not a valid Windows directory")
	}
}

func TestRound4MediaCleanupInventory(t *testing.T) {
	for _, tc := range []struct {
		root, neighbor, hazard string
	}{
		{"user?", "userA", ""}, {"worker*", "workerOne", ""}, {"a[1]", "a1", ""}, {"ร้าน", "ร้านอื่น", ""},
		{"plain", "neighbor", ""},
		{"local", "neighbor", "session hardlink"}, {"local", "neighbor", "source symlink"},
		{"local", "neighbor", "media file hardlink"}, {"local", "neighbor", "media directory symlink"},
	} {
		t.Run(tc.root+"/"+tc.hazard, func(t *testing.T) {
			round4CheckNames(t, tc.root)
			base := safeTempDir(t)
			s := round4Store(t, filepath.Join(base, tc.root))
			other := round4Store(t, filepath.Join(base, tc.neighbor))
			const live = "ab/attached.png"
			const orphan = "cd/orphan.png"
			const neighbor = "ef/neighbor.png"
			image := []byte("synthetic image bytes")
			localLive := filepath.Join(s.MediaDir(), live)
			localOrphan := filepath.Join(s.MediaDir(), orphan)
			otherLive := filepath.Join(other.MediaDir(), neighbor)
			for _, path := range []string{localLive, localOrphan, otherLive} {
				writeIsolationFixture(t, path, image)
			}
			row := func(ref string) []byte {
				return []byte("{\"role\":\"user\",\"text\":\"synthetic fixture\",\"media\":[\"" + ref + "\"]}\n")
			}
			writeIsolationFixture(t, round4Session(s, "kept"), row(live))
			otherSession := round4Session(other, "kept")
			writeIsolationFixture(t, otherSession, row(neighbor))
			switch tc.hazard {
			case "session hardlink":
				makeIsolationLink(t, otherSession, round4Session(s, "linked"), true)
			case "source symlink":
				makeIsolationLink(t, filepath.Dir(otherSession), filepath.Join(s.SessionsDir(), "linked"), false)
			case "media file hardlink":
				makeIsolationLink(t, otherLive, filepath.Join(s.MediaDir(), "ab", "linked.png"), true)
			case "media directory symlink":
				makeIsolationLink(t, filepath.Dir(otherLive), filepath.Join(s.MediaDir(), "linked"), false)
			}
			witness, err := os.Stat(otherLive)
			round4Require(t, err)
			res, err := s.Exclude(filepath.Join(base, "unrelated"), false)
			if tc.hazard == "" {
				if err != nil || res.SessionsDeleted != 0 || res.MediaDeleted != 1 {
					t.Errorf("exclude a nonmatching path: %+v, %v", res, err)
				}
				if _, err := os.Lstat(localOrphan); !os.IsNotExist(err) {
					t.Errorf("local orphan remains: %v", err)
				}
			} else {
				assertIsolationRefusal(t, err, base)
				if res.SessionsDeleted != 0 || res.MediaDeleted != 0 {
					t.Errorf("partial inventory allowed cleanup: %+v", res)
				}
				if _, err := os.Stat(localOrphan); err != nil {
					t.Errorf("cleanup touched an orphan before the inventory was verified: %v", err)
				}
			}
			if got, err := os.ReadFile(localLive); err != nil || string(got) != string(image) {
				t.Errorf("referenced local image changed: %q, %v", got, err)
			}
			assertIsolationFileUnchanged(t, otherLive, image, witness)
		})
	}
}

func TestRound4PipelineInventory(t *testing.T) {
	for _, tc := range []struct {
		name string
		late bool
	}{
		{"unchanged", false}, {"deleted before listing", false}, {"hardlink", false}, {"file symlink", false},
		{"source symlink", false}, {"hardlink", true}, {"file replaced", true},
		{"source symlink", true}, {"source replaced", true}, {"deleted after listing", true},
	} {
		t.Run(tc.name+map[bool]string{false: "-before", true: "-after"}[tc.late], func(t *testing.T) {
			base := safeTempDir(t)
			s := round4Store(t, filepath.Join(base, "local"))
			other := round4Store(t, filepath.Join(base, "neighbor"))
			round4SavePair(t, s, "first", "original alpha")
			round4SavePair(t, s, "second", "original beta")
			round4SavePair(t, other, "first", "foreign gamma")
			ctx := t.Context()
			opts := PipelineOptions{IncludeSessions: true, HomeDir: base}
			_, err := s.RunWorkflowPipeline(ctx, opts)
			round4Require(t, err)
			db, err := s.openGraphDB()
			round4Require(t, err)
			var before, after string
			const graphRows = `SELECT coalesce(group_concat(id || ':' || content, char(10)), '') FROM
				(SELECT id, content FROM gv_nodes WHERE kind = 'session' OR id LIKE 'chunk:session:%' ORDER BY id)`
			round4Require(t, db.QueryRowContext(ctx, graphRows).Scan(&before))
			if !strings.Contains(before, "original alpha") || !strings.Contains(before, "original beta") ||
				!strings.Contains(before, "chunk:session:codex:first:") {
				t.Fatalf("initial pipeline did not index both sessions and their chunks: %q", before)
			}
			path, foreign := round4Session(s, "first"), round4Session(other, "first")
			mutate := func() {
				switch tc.name {
				case "hardlink":
					makeIsolationLink(t, path, filepath.Join(base, "alias"), true)
				case "file symlink":
					round4Require(t, os.Remove(path))
					makeIsolationLink(t, foreign, path, false)
				case "file replaced":
					old, err := os.ReadFile(path)
					round4Require(t, err)
					replacement := filepath.Join(filepath.Dir(path), "session.tmp")
					writeIsolationFixture(t, replacement, []byte(strings.ReplaceAll(string(old), "original alpha", "replacement alpha")))
					round4Require(t, os.Rename(replacement, path))
				case "source symlink", "source replaced":
					round4Require(t, os.Rename(filepath.Dir(path), filepath.Join(base, "old-source")))
					if tc.name == "source symlink" {
						makeIsolationLink(t, filepath.Dir(foreign), filepath.Dir(path), false)
					} else {
						round4Require(t, os.Rename(filepath.Dir(foreign), filepath.Dir(path)))
					}
				case "deleted before listing", "deleted after listing":
					round4Require(t, os.Remove(path))
				}
			}
			mutated := false
			if tc.late {
				opts.OnProgress = func(run PipelineRun) {
					if run.Stage == "chunk_graph" && !mutated {
						mutated = true
						mutate()
					}
				}
			} else {
				mutate()
			}
			run, err := s.RunWorkflowPipeline(ctx, opts)
			if tc.late && !mutated {
				t.Fatal("the post-enumeration mutation did not run")
			}
			round4Require(t, db.QueryRowContext(ctx, graphRows).Scan(&after))
			switch tc.name {
			case "unchanged":
				if err != nil || after != before {
					t.Errorf("valid rerun changed the indexed snapshot: %v", err)
				}
			case "deleted before listing":
				if err != nil || strings.Contains(after, "codex:first") || !strings.Contains(after, "original beta") {
					t.Errorf("genuine deletion retained the wrong rows: %q, %v", after, err)
				}
			case "file replaced":
				if err != nil || !strings.Contains(after, "replacement alpha") || !strings.Contains(after, "original beta") ||
					strings.Contains(after, "original alpha") {
					t.Errorf("an atomic save changed the wrong rows: %q, %v", after, err)
				}
			default:
				assertIsolationRefusal(t, err, base)
				if run.Status != "failed" || after != before {
					t.Errorf("partial scan changed the indexed snapshot: status %q, rows %q", run.Status, after)
				}
			}
		})
	}
}

func TestRound4RootFirstUseAndRecovery(t *testing.T) {
	for _, first := range []string{"save", "save and search", "profile", "export", "graph"} {
		t.Run(first, func(t *testing.T) {
			base := safeTempDir(t)
			s := round4Store(t, filepath.Join(base, "local"))
			other := round4Store(t, filepath.Join(base, "neighbor"))
			round4SavePair(t, other, "other", "neighbor gamma")
			switch first {
			case "save", "save and search":
				round4SavePair(t, s, "one", "local alpha")
				if first == "save and search" {
					if hits, err := s.Search(t.Context(), "local alpha", "", 10); err != nil || len(hits) != 1 {
						t.Fatalf("first search: %v, %v", hits, err)
					}
				}
			case "profile":
				_, err := s.Profile()
				round4Require(t, err)
			case "export":
				_, err := s.Export()
				round4Require(t, err)
			case "graph":
				_, err := s.GraphStats(t.Context())
				round4Require(t, err)
				round4Require(t, s.Close())
			}
			original := filepath.Join(base, "original")
			round4Require(t, os.Rename(s.Root, original))
			round4Require(t, os.Rename(other.Root, s.Root))
			hits, err := s.Search(t.Context(), "neighbor gamma", "", 10)
			assertIsolationRefusal(t, err, base)
			if len(hits) != 0 {
				t.Errorf("replacement disclosed neighbor rows: %v", hits)
			}
			_, err = s.Save("codex", "foreign", []ParsedMessage{{Role: "user", Text: "must not enter the neighbor"}})
			assertIsolationRefusal(t, err, base)
			if _, err := os.Lstat(round4Session(s, "foreign")); !os.IsNotExist(err) {
				t.Errorf("replacement received a write: %v", err)
			}
			round4Require(t, os.Rename(s.Root, other.Root))
			round4Require(t, os.Rename(original, s.Root))
			round4SavePair(t, s, "recovered", "local recovery")
			if hits, err := s.Search(t.Context(), "local recovery", "", 10); err != nil || len(hits) != 1 {
				t.Errorf("restored store did not recover: %v, %v", hits, err)
			}
		})
	}
}

func TestRound4OCRProfileFallback(t *testing.T) {
	type ocrCase struct{ root, neighbor, cache, manifest string }
	var cases []ocrCase
	for _, names := range round4LiteralNames() {
		cases = append(cases, ocrCase{names[0], names[1], "missing", "valid"})
	}
	cases = append(cases, ocrCase{"plain", "neighbor", "malformed", "valid"},
		ocrCase{"plain", "neighbor", "missing", "absent"}, ocrCase{"plain", "neighbor", "missing", "hardlink"},
		ocrCase{"plain", "neighbor", "malformed", "hardlink"})
	for _, tc := range cases {
		t.Run(tc.root+"/"+tc.cache+"/"+tc.manifest, func(t *testing.T) {
			round4CheckNames(t, tc.root)
			base := safeTempDir(t)
			s := round4Store(t, filepath.Join(base, tc.root))
			other := round4Store(t, filepath.Join(base, tc.neighbor))
			round4SavePair(t, s, "one", "local alpha")
			path := filepath.Join(s.OCRDir(), "pairs.jsonl")
			foreign := filepath.Join(other.OCRDir(), "neighbor.jsonl")
			body := []byte("{\"split\":\"train\"}\n{\"split\":\"train\"}\n")
			writeIsolationFixture(t, foreign, body)
			switch tc.manifest {
			case "valid":
				writeIsolationFixture(t, path, []byte("{\"split\":\"train\"}\n{\"split\":\"test\"}\n"))
			case "hardlink":
				makeIsolationLink(t, foreign, path, true)
			}
			if tc.cache == "malformed" {
				writeIsolationFixture(t, s.ProfileFile(), []byte("{"))
			}
			overview, overviewErr := s.Overview(t.Context(), "")
			counts, profileErr := s.Profile()
			if tc.manifest == "hardlink" {
				assertIsolationRefusal(t, overviewErr, base)
				assertIsolationRefusal(t, profileErr, base)
				return
			}
			want := 0
			if tc.manifest == "valid" {
				want = 1
			}
			for _, c := range []ProfileCounts{overview.Profile, counts} {
				if c.Asked != 1 || c.OCRPairs != want || c.OCRTest != want {
					t.Errorf("unexpected profile counts: %+v, want 1 asked and %d train/test each", c, want)
				}
			}
			round4Require(t, overviewErr)
			round4Require(t, profileErr)
		})
	}
}

func TestRound4OCRPipelineDirectoryChange(t *testing.T) {
	for _, hazard := range []string{"none", "symlink", "replacement"} {
		t.Run(hazard, func(t *testing.T) {
			base := safeTempDir(t)
			s := round4Store(t, filepath.Join(base, "local"))
			other := round4Store(t, filepath.Join(base, "neighbor"))
			writeIsolationFixture(t, filepath.Join(s.OCRDir(), "pairs.jsonl"), []byte("{\"text\":\"local OCR alpha\",\"split\":\"train\"}\n"))
			writeIsolationFixture(t, filepath.Join(other.OCRDir(), "pairs.jsonl"), []byte("{\"text\":\"neighbor OCR beta\",\"split\":\"train\"}\n"))
			opts := PipelineOptions{IncludeOCR: true, HomeDir: base}
			_, err := s.RunWorkflowPipeline(t.Context(), opts)
			round4Require(t, err)
			changed := false
			opts.OnProgress = func(run PipelineRun) {
				if run.Stage == "chunk_graph" && !changed && hazard != "none" {
					changed = true
					round4Require(t, os.Rename(s.OCRDir(), filepath.Join(base, "original-ocr")))
					if hazard == "symlink" {
						makeIsolationLink(t, other.OCRDir(), s.OCRDir(), false)
					} else {
						round4Require(t, os.Rename(other.OCRDir(), s.OCRDir()))
					}
				}
			}
			_, err = s.RunWorkflowPipeline(t.Context(), opts)
			if hazard == "none" {
				round4Require(t, err)
			} else {
				if !changed {
					t.Fatal("the post-enumeration mutation did not run")
				}
				assertIsolationRefusal(t, err, base)
			}
			db, err := s.openGraphDB()
			round4Require(t, err)
			var content string
			round4Require(t, db.QueryRowContext(t.Context(), `SELECT content FROM gv_nodes WHERE kind = 'ocr'`).Scan(&content))
			if !strings.Contains(content, "local OCR alpha") || strings.Contains(content, "neighbor OCR beta") {
				t.Errorf("OCR graph changed to %q", content)
			}
		})
	}
}

func TestRound4GraphCloseStorage(t *testing.T) {
	for _, hazard := range []string{"none", "main hardlink", "wal hardlink", "shm hardlink", "journal symlink", "root replaced"} {
		t.Run(hazard, func(t *testing.T) {
			base := safeTempDir(t)
			s := round4Store(t, filepath.Join(base, "local"))
			ctx := t.Context()
			round4Require(t, s.UpsertMemoryNode(ctx, "task_memory:round-four", "Fixture", "original synthetic content", "summary", nil, nil))
			db, err := s.openGraphDB()
			round4Require(t, err)
			alias := filepath.Join(base, "neighbor", "graph_vector.db")
			main := s.GraphDBFile()
			var undo func()
			switch hazard {
			case "main hardlink", "wal hardlink", "shm hardlink":
				target := main + map[string]string{"wal hardlink": "-wal", "shm hardlink": "-shm"}[hazard]
				makeIsolationLink(t, target, alias, true)
				undo = func() { round4Require(t, os.Remove(alias)) }
			case "journal symlink":
				writeIsolationFixture(t, alias, []byte("foreign synthetic journal"))
				makeIsolationLink(t, alias, main+"-journal", false)
				undo = func() { round4Require(t, os.Remove(main+"-journal")) }
			case "root replaced":
				round4Require(t, os.Rename(s.Root, filepath.Dir(alias)))
				writeIsolationFixture(t, main, []byte("foreign synthetic database"))
				undo = func() {
					round4Require(t, os.Rename(s.Root, filepath.Join(base, "replacement")))
					round4Require(t, os.Rename(filepath.Dir(alias), s.Root))
				}
			}
			var body []byte
			var witness os.FileInfo
			if undo != nil {
				body, err = os.ReadFile(alias)
				round4Require(t, err)
				witness, err = os.Stat(alias)
				round4Require(t, err)
				_, err = s.GraphStats(ctx)
				assertIsolationRefusal(t, err, base)
			}
			mainBody, err := os.ReadFile(main)
			round4Require(t, err)
			mainInfo, err := os.Stat(main)
			round4Require(t, err)
			closeErr := s.Close()
			if undo != nil {
				assertIsolationRefusal(t, closeErr, base)
				assertIsolationFileUnchanged(t, alias, body, witness)
				assertIsolationFileUnchanged(t, main, mainBody, mainInfo)
				undo()
			} else {
				round4Require(t, closeErr)
				if _, err := os.Stat(main + "-wal"); !os.IsNotExist(err) {
					t.Errorf("normal close did not clean the WAL: %v", err)
				}
			}
			if err := db.PingContext(ctx); err == nil || !strings.Contains(err.Error(), "closed") {
				t.Errorf("old database handle is still usable: %v", err)
			}
			round4Require(t, s.Close())
			stats, err := s.GraphStats(ctx)
			if err != nil || stats.NodesByKind["task_memory"] != 1 {
				t.Errorf("recovery lost the committed row: %+v, %v", stats, err)
			}
		})
	}
}
