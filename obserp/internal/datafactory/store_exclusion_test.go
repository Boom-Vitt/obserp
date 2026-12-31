package datafactory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func requireExclusionFixture(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeExclusionFixture(t *testing.T, path, data string) {
	t.Helper()
	requireExclusionFixture(t, os.MkdirAll(filepath.Dir(path), 0o700))
	requireExclusionFixture(t, os.WriteFile(path, []byte(data), 0o600))
}

func expectExclusionFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if want == "" {
		if !os.IsNotExist(err) {
			t.Errorf("%s should be absent: %v", filepath.Base(path), err)
		}
	} else if err != nil || string(got) != want {
		t.Errorf("%s changed: %q, %v", filepath.Base(path), got, err)
	}
}

func TestExclusionSearchAndExportVisibility(t *testing.T) {
	for _, root := range []string{"plain", "work[box]"} {
		for _, cleanup := range []string{"intact", "linked-media"} {
			t.Run(root+"/"+cleanup, func(t *testing.T) {
				base := safeTempDir(t)
				storeRoot := filepath.Join(base, root)
				s := NewStore(storeRoot)
				defer s.Close()
				excluded := filepath.Join(base, "project[box]")
				kept := excluded + "-neighbor"
				child := filepath.Join(excluded, "child")
				save := func(id, marker, answerDir string) {
					t.Helper()
					n, err := s.Save("codex", id, []ParsedMessage{
						{Role: "user", Text: "Please explain this long synthetic fixture for our local transcript " + marker, CWD: &kept},
						{Role: "assistant", Text: "Synthetic explanation", CWD: &answerDir},
					})
					if err != nil || n != 2 {
						t.Fatalf("save %s: %d records, %v", id, n, err)
					}
				}
				save("excluded", "violet session", child)
				save("kept", "amber session", kept)
				save("agent-excluded", "violet brief", child)
				save("agent-kept", "amber brief", kept)

				checkExport := func(hidden bool) {
					t.Helper()
					for _, out := range []struct{ file, marker string }{
						{s.TrainFile(), "session"},
						{s.TrainBriefsFile(), "brief"},
					} {
						raw, err := os.ReadFile(out.file)
						requireExclusionFixture(t, err)
						if !strings.Contains(string(raw), "amber "+out.marker) ||
							strings.Contains(string(raw), "violet "+out.marker) == hidden {
							t.Errorf("export %s with exclusion=%t: %s", out.marker, hidden, raw)
						}
					}
				}
				checkSearch := func(want int) {
					t.Helper()
					hits, err := s.Search(t.Context(), "violet session", "", 10)
					if err != nil || len(hits) != want {
						t.Errorf("matching search hits: got %d want %d, %v", len(hits), want, err)
					}
					hits, err = s.Search(t.Context(), "amber session", "", 10)
					if err != nil || len(hits) != 1 || hits[0].Session != "kept" {
						t.Errorf("unrelated search hit: %v, %v", hits, err)
					}
				}
				_, err := s.Export()
				requireExclusionFixture(t, err)
				checkExport(false)
				checkSearch(1)

				const image = "synthetic image fixture"
				orphan := filepath.Join(s.MediaDir(), "ab", "orphan.png")
				writeExclusionFixture(t, orphan, image)
				if cleanup == "linked-media" {
					foreign := filepath.Join(base, "foreign.png")
					alias := filepath.Join(s.MediaDir(), "ab", "linked.png")
					writeExclusionFixture(t, foreign, image)
					requireExclusionFixture(t, os.Link(foreign, alias))
					defer expectExclusionFile(t, foreign, image)
				}

				res, excludeErr := s.Exclude(excluded, false)
				if !IsExcluded(child, s.Excluded()) {
					t.Fatal("exclusion was not persisted")
				}
				checkExport(true)
				checkSearch(0)
				requireExclusionFixture(t, s.Close())
				s = NewStore(storeRoot)
				defer s.Close()
				checkSearch(0)
				_, err = s.Export()
				requireExclusionFixture(t, err)
				checkExport(true)

				shared := ViewAs(t.Context(), false)
				if hits, err := s.Search(shared, "amber session", "", 10); err != nil || len(hits) != 0 {
					t.Errorf("shared viewer got owner search results: %v, %v", hits, err)
				}
				if _, err := s.ReadSession(shared, "codex", "kept", 10); !os.IsNotExist(err) {
					t.Errorf("shared viewer can detect owner session: %v", err)
				}
				rows, err := s.ReadSession(t.Context(), "codex", "excluded", 10)
				if cleanup == "linked-media" {
					if excludeErr == nil || res.SessionsDeleted != 0 || res.MediaDeleted != 0 {
						t.Errorf("unsafe cleanup should be refused: %+v, %v", res, excludeErr)
					}
					if err != nil || len(rows) != 2 {
						t.Errorf("failed cleanup changed the owner's source: %v, %v", rows, err)
					}
					expectExclusionFile(t, orphan, image)
				} else {
					if excludeErr != nil || res.SessionsDeleted != 2 || res.MediaDeleted != 1 {
						t.Errorf("normal cleanup: %+v, %v", res, excludeErr)
					}
					if !os.IsNotExist(err) {
						t.Errorf("completed cleanup left a matching session: %v", err)
					}
					expectExclusionFile(t, orphan, "")
				}
			})
		}
	}
}

func TestExclusionRetainsMediaWithLegacyJSON(t *testing.T) {
	for _, root := range []string{"plain", "work[box]"} {
		for _, tc := range []struct {
			name, extra, tail string
		}{
			{name: "ordinary", extra: `{"category":"fixture","weight":25}`},
			{name: "large-number", extra: `{"weight":1e400}`},
			{name: "malformed", extra: `null`, tail: "{\"media\":[\"cd/orphan.png\"\n"},
		} {
			t.Run(root+"/"+tc.name, func(t *testing.T) {
				base := safeTempDir(t)
				storeRoot := filepath.Join(base, root)
				s := NewStore(storeRoot)
				defer s.Close()
				const live = "ab/attached.png"
				const image = "synthetic image fixture"
				attached := filepath.Join(s.MediaDir(), live)
				orphan := filepath.Join(s.MediaDir(), "cd", "orphan.png")
				writeExclusionFixture(t, attached, image)
				writeExclusionFixture(t, orphan, image)
				writeExclusionFixture(t, filepath.Join(s.SessionsDir(), "codex", "legacy.jsonl"),
					`{"role":"user","text":"Valid legacy conversation","media":["`+live+`"],"extra":`+tc.extra+"}\n"+tc.tail)
				checkSession := func() {
					t.Helper()
					rows, err := s.ReadSession(t.Context(), "codex", "legacy", 10)
					if err != nil || len(rows) != 1 || len(rows[0].Media) != 1 || rows[0].Media[0] != live {
						t.Errorf("attachment reference: %v, %v", rows, err)
					}
					expectExclusionFile(t, attached, image)
				}
				checkSession()
				excluded := filepath.Join(base, "unrelated")
				res, err := s.Exclude(excluded, false)
				requireExclusionFixture(t, s.Close())
				s = NewStore(storeRoot)
				defer s.Close()
				if !IsExcluded(excluded, s.Excluded()) {
					t.Fatal("exclusion was not persisted")
				}
				checkSession()
				if tc.tail != "" {
					if err == nil || res.SessionsDeleted != 0 || res.MediaDeleted != 0 {
						t.Errorf("incomplete inventory should be refused: %+v, %v", res, err)
					}
					expectExclusionFile(t, orphan, image)
				} else {
					if err != nil || res.SessionsDeleted != 0 || res.MediaDeleted != 1 {
						t.Errorf("only intentional orphan should be removed: %+v, %v", res, err)
					}
					expectExclusionFile(t, orphan, "")
				}
			})
		}
	}
}
