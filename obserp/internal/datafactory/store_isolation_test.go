package datafactory

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStoreLiteralSessionPaths(t *testing.T) {
	for _, names := range [][2]string{{"user?", "userA"}, {"worker*", "workerOne"}, {"a[1]", "a1"}, {"ร้าน", "ร้านอื่น"}} {
		t.Run(names[0], func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.ContainsAny(names[0], "?*") {
				t.Skip("this name is not a valid Windows directory")
			}
			base := safeTempDir(t)
			local := NewStore(filepath.Join(base, names[0], ".local", "share", "obserp", "data-factory"))
			neighbor := NewStore(filepath.Join(base, names[1], ".local", "share", "obserp", "data-factory"))
			writeSession := func(s *Store, name, word string) {
				t.Helper()
				prompt := "Please explain this long synthetic fixture for our local transcript " + word
				var raw bytes.Buffer
				for _, row := range []Record{
					{Source: "codex", Session: name, Role: "user", Text: prompt},
					{Source: "codex", Session: name, Role: "assistant", Text: word},
				} {
					if err := json.NewEncoder(&raw).Encode(row); err != nil {
						t.Fatal(err)
					}
				}
				writeIsolationFixture(t, filepath.Join(s.SessionsDir(), "codex", name+".jsonl"), raw.Bytes())
			}
			writeSession(neighbor, "neighbor", "neighbor-only")
			if hits, err := local.Search(t.Context(), "fixture", "", 10); err != nil || len(hits) != 0 {
				t.Errorf("empty local search got %v, %v", hits, err)
			}

			writeSession(local, "first", "local-only")
			writeSession(local, "second", "local-only")
			hits, err := local.Search(t.Context(), "fixture", "codex", 10)
			if err != nil || len(hits) != 2 {
				t.Errorf("local search got %v, %v", hits, err)
			}
			for _, hit := range hits {
				if !strings.Contains(hit.Snippet, "local-only") {
					t.Errorf("unexpected search hit: %+v", hit)
				}
			}
			if hits, err := local.Search(t.Context(), "neighbor-only", "", 10); err != nil || len(hits) != 0 {
				t.Errorf("neighbor search got %v, %v", hits, err)
			}
			if rows, err := local.ReadSession(t.Context(), "codex", "first", 0); err != nil || len(rows) != 2 {
				t.Errorf("local read got %v, %v", rows, err)
			}
			if _, err := local.ReadSession(t.Context(), "codex", "neighbor", 0); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("missing session: %v", err)
			}
			exp, err := local.Export()
			if err != nil || exp.Asked != 1 || exp.Duplicate != 1 {
				t.Errorf("export got %+v, %v", exp, err)
			}
			if raw, err := os.ReadFile(local.TrainFile()); err != nil || bytes.Count(raw, []byte{'\n'}) != 1 ||
				!bytes.Contains(raw, []byte("local-only")) || bytes.Contains(raw, []byte("neighbor-only")) {
				t.Errorf("exported rows = %s, %v", raw, err)
			}
			status, err := local.Overview(t.Context(), "")
			if err != nil || status.Sessions != 2 || status.Messages != 4 {
				t.Errorf("overview got %d sessions and %d messages, %v", status.Sessions, status.Messages, err)
			}
		})
	}
}

func TestStoreRefusesSessionLinksAddedAfterConstruction(t *testing.T) {
	for _, rel := range []string{"parent", ".", "sessions", "sessions/codex", "sessions/codex/foreign.jsonl", "hardlink", "dangling"} {
		t.Run(rel, func(t *testing.T) {
			base := safeTempDir(t)
			root := filepath.Join(base, "dedicated")
			if rel == "parent" {
				root = filepath.Join(base, "profile", "dedicated")
			}
			store := NewStore(root)
			protected := filepath.Join(base, "protected-store")
			if rel == "parent" {
				protected = filepath.Join(protected, "dedicated")
			}
			foreign := filepath.Join("sessions", "codex", "foreign.jsonl")
			body := []byte("{\"source\":\"codex\",\"session\":\"foreign\",\"role\":\"user\",\"text\":\"protected synthetic session\"}\n")
			witness := filepath.Join(protected, foreign)
			writeIsolationFixture(t, witness, body)

			link := filepath.Join(root, rel)
			target := filepath.Join(protected, rel)
			if rel == "parent" {
				link, target = filepath.Dir(root), filepath.Dir(protected)
			}
			if rel == "hardlink" || rel == "dangling" {
				link, target = filepath.Join(root, foreign), witness
			}
			if rel == "dangling" {
				target = filepath.Join(protected, "absent")
			}
			makeIsolationLink(t, target, link, rel == "hardlink")
			before, err := os.Stat(witness)
			if err != nil {
				t.Fatal(err)
			}

			hits, err := store.Search(t.Context(), "synthetic session", "", 10)
			assertIsolationRefusal(t, err, base)
			if len(hits) != 0 {
				t.Errorf("search returned linked records: %v", hits)
			}
			rows, err := store.ReadSession(t.Context(), "codex", "foreign", 0)
			assertIsolationRefusal(t, err, base)
			if len(rows) != 0 {
				t.Errorf("read returned linked records: %v", rows)
			}
			_, err = store.Export()
			assertIsolationRefusal(t, err, base)
			_, err = store.Overview(t.Context(), "")
			assertIsolationRefusal(t, err, base)
			assertIsolationFileUnchanged(t, witness, body, before)
			for _, root := range []string{root, protected} {
				for _, name := range []string{"train.jsonl", "train_briefs.jsonl", "profile.json"} {
					if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("refused operation left %s in %s: %v", name, filepath.Base(root), err)
					}
				}
			}
		})
	}
}

func TestGraphStoreRefusesLinksAddedAfterConstruction(t *testing.T) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		for _, hard := range []bool{false, true} {
			kind := "symlink"
			if hard {
				kind = "hardlink"
			}
			t.Run("graph_vector.db"+suffix+"/"+kind, func(t *testing.T) {
				base := safeTempDir(t)
				store := NewStore(filepath.Join(base, "dedicated"))
				t.Cleanup(func() { _ = store.Close() })
				witness := filepath.Join(base, "protected-store", "graph_vector.db"+suffix)
				body := []byte{}
				writeIsolationFixture(t, witness, body)
				if err := os.Chmod(witness, 0o640); err != nil {
					t.Fatal(err)
				}
				makeIsolationLink(t, witness, store.GraphDBFile()+suffix, hard)
				before, err := os.Stat(witness)
				if err != nil {
					t.Fatal(err)
				}

				_, err = store.GraphStats(t.Context())
				assertIsolationRefusal(t, err, base)
				assertIsolationFileUnchanged(t, witness, body, before)
				if suffix != "" {
					if _, err := os.Lstat(store.GraphDBFile()); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("refusal created a local DB: %v", err)
					}
				}
			})
		}
	}
}

func TestGraphStoreRechecksCachedConnection(t *testing.T) {
	base := safeTempDir(t)
	store := NewStore(filepath.Join(base, "dedicated"))
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.GraphStats(t.Context()); err != nil {
		t.Fatal(err)
	}

	witness := filepath.Join(base, "protected-store", "graph_vector.db-journal")
	body := []byte("synthetic journal fixture")
	writeIsolationFixture(t, witness, body)
	makeIsolationLink(t, witness, store.GraphDBFile()+"-journal", true)
	before, err := os.Stat(witness)
	if err != nil {
		t.Fatal(err)
	}
	err = store.UpsertMemoryNode(t.Context(), "task_memory:refused", "Fixture", "synthetic content", "summary", nil, nil)
	assertIsolationRefusal(t, err, base)
	assertIsolationFileUnchanged(t, witness, body, before)
}

func TestGraphStoreLiteralPathReopen(t *testing.T) {
	leaf := "กราฟ[1]#%"
	if runtime.GOOS != "windows" {
		leaf += "?*"
	}
	store := NewStore(filepath.Join(safeTempDir(t), leaf))
	if err := store.UpsertMemoryNode(t.Context(), "task_memory:isolation", "Fixture", "synthetic content", "summary", nil, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	stats, err := store.GraphStats(t.Context())
	if err != nil || stats.TotalNodes != 1 {
		t.Errorf("reopened graph: %d nodes, %v", stats.TotalNodes, err)
	}
}

func writeIsolationFixture(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeIsolationLink(t *testing.T, target, path string, hard bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	link := os.Symlink
	if hard {
		link = os.Link
	}
	if err := link(target, path); err != nil {
		if runtime.GOOS == "windows" && !hard {
			t.Skipf("creating symlinks is unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func assertIsolationRefusal(t *testing.T, err error, base string) {
	t.Helper()
	if err == nil || errors.Is(err, fs.ErrNotExist) || strings.Contains(err.Error(), base) ||
		strings.Contains(err.Error(), "protected") {
		t.Errorf("expected a redacted storage refusal, got %v", err)
	}
}

func assertIsolationFileUnchanged(t *testing.T, path string, body []byte, before fs.FileInfo) {
	t.Helper()
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) {
		t.Errorf("protected fixture metadata changed: before %v, after %v", before, after)
	}
	if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, body) {
		t.Errorf("protected fixture content changed: %d bytes, %v", len(raw), err)
	}
}
