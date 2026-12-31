package datafactory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// D4 r4 class R: an explicit run trusts a confirmed root only while it is still the directory the
// user confirmed (same resolved path, same owner). A missing or changed root is skipped, the healthy
// roots are indexed, and nothing under a skipped root is pruned. A redirected root never indexes
// what it now points at.
type rootTrustEnv struct {
	store            *Store
	a, b, c, secret  string // canonical paths; c is confirmed but never indexed
	parent, outside  string // parent of b, and a dir holding a look-alike b for parent swaps
	unconfirmed, ali string
}

type rootTrustCase struct {
	name      string
	skip      string // GOOS on which the form cannot happen
	mutate    func(t *testing.T, e *rootTrustEnv)
	request   func(e *rootTrustEnv) []string // default: a and b
	wantErr   error                          // nil: the run must complete; errAny: any error
	aNew      bool                           // a-new.md indexed
	bNew      bool                           // b-new.md indexed
	aOldGone  bool                           // a-old.md removed from disk leaves the index
	keepB     bool                           // b-old.md still indexed
	wantRoots func(e *rootTrustEnv) []string // confirmed roots after the run, when set
}

var errAny = errors.New("any error")

func TestPipelineRootTrust(t *testing.T) {
	swapToSecret := func(t *testing.T, e *rootTrustEnv) {
		if err := os.RemoveAll(e.b); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(e.secret, e.b); err != nil {
			t.Fatal(err)
		}
	}
	breaks := []rootTrustCase{
		{name: "missing root", mutate: func(t *testing.T, e *rootTrustEnv) {
			if err := os.RemoveAll(e.b); err != nil {
				t.Fatal(err)
			}
		}, aNew: true, keepB: true},
		{name: "root replaced by a symlink to private transcripts", mutate: swapToSecret, aNew: true, keepB: true},
		{name: "parent component replaced by a symlink", mutate: func(t *testing.T, e *rootTrustEnv) {
			moved := e.parent + "-moved"
			if err := os.Rename(e.parent, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(e.outside, e.parent); err != nil {
				t.Fatal(err)
			}
		}, aNew: true, keepB: true},
		{name: "root replaced by a file", mutate: func(t *testing.T, e *rootTrustEnv) {
			if err := os.RemoveAll(e.b); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(e.b, []byte("not a dir"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, aNew: true, keepB: true},
		{name: "root now owned by someone else", skip: "windows", mutate: func(t *testing.T, e *rootTrustEnv) {
			db, err := e.store.openGraphDB()
			if err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := db.QueryRow(`SELECT confirmed_root_owners_json FROM df_workspace WHERE singleton = 1`).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			owners := map[string]int{}
			_ = json.Unmarshal([]byte(raw), &owners)
			owners[e.b] = 424242
			buf, _ := json.Marshal(owners)
			if _, err := db.Exec(`UPDATE df_workspace SET confirmed_root_owners_json = ? WHERE singleton = 1`, string(buf)); err != nil {
				t.Fatal(err)
			}
		}, aNew: true, keepB: true},
		{name: "redirect target requested directly", mutate: swapToSecret,
			request: func(e *rootTrustEnv) []string { return []string{e.a, e.secret} }, wantErr: ErrUnconfirmedScanRoot, keepB: true},
		{name: "confirming another root keeps a redirected root as confirmed", mutate: func(t *testing.T, e *rootTrustEnv) {
			swapToSecret(t, e)
			if _, err := e.store.ConfirmWorkspaceRoots(context.Background(), []string{e.c}); err != nil {
				t.Fatal(err)
			}
		}, aNew: true, keepB: true, wantRoots: func(e *rootTrustEnv) []string { return []string{e.a, e.b, e.c} }},
		{name: "confirming another root keeps a missing root as confirmed", mutate: func(t *testing.T, e *rootTrustEnv) {
			if err := os.RemoveAll(e.b); err != nil {
				t.Fatal(err)
			}
			if _, err := e.store.ConfirmWorkspaceRoots(context.Background(), []string{e.c}); err != nil {
				t.Fatal(err)
			}
		}, aNew: true, keepB: true, wantRoots: func(e *rootTrustEnv) []string { return []string{e.a, e.b, e.c} }},
	}
	holds := []rootTrustCase{
		{name: "healthy roots index both", aNew: true, bNew: true, keepB: true},
		{name: "a file removed from a healthy root leaves the index", mutate: func(t *testing.T, e *rootTrustEnv) {
			if err := os.Remove(filepath.Join(e.a, "a-old.md")); err != nil {
				t.Fatal(err)
			}
		}, aNew: true, bNew: true, aOldGone: true, keepB: true},
		{name: "an alias symlink to a confirmed root", request: func(e *rootTrustEnv) []string { return []string{e.ali} }, aNew: true, keepB: true},
		{name: "an unconfirmed root is refused", request: func(e *rootTrustEnv) []string { return []string{e.a, e.unconfirmed} }, wantErr: ErrUnconfirmedScanRoot, keepB: true},
		{name: "every root missing fails and prunes nothing", mutate: func(t *testing.T, e *rootTrustEnv) {
			for _, d := range []string{e.a, e.b} {
				if err := os.RemoveAll(d); err != nil {
					t.Fatal(err)
				}
			}
		}, wantErr: errAny, keepB: true},
	}
	for _, group := range []struct {
		name  string
		cases []rootTrustCase
	}{{"breaks", breaks}, {"holds", holds}} {
		for _, tc := range group.cases {
			t.Run(group.name+"/"+tc.name, func(t *testing.T) {
				if tc.skip == runtime.GOOS {
					t.Skip("form cannot happen on " + runtime.GOOS)
				}
				runRootTrustCase(t, tc)
			})
		}
	}
}

func runRootTrustCase(t *testing.T, tc rootTrustCase) {
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(safeTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	mk := func(parts ...string) string {
		p := filepath.Join(append([]string{base}, parts...)...)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write := func(dir, name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e := &rootTrustEnv{
		a: mk("rootA"), b: mk("parentB", "rootB"), c: mk("rootC"), secret: mk("transcripts"),
		parent: filepath.Join(base, "parentB"), outside: mk("outside"), unconfirmed: mk("rootD"),
		ali: filepath.Join(base, "aliasA"),
	}
	if err := os.Symlink(e.a, e.ali); err != nil {
		t.Fatal(err)
	}
	mk("outside", "rootB")
	write(filepath.Join(e.outside, "rootB"), "lookalike.md", "Wombatsecret look-alike notes\n")
	write(e.secret, "transcript.md", "Wombatsecret private transcript of the owner\n")
	write(e.a, "a-old.md", "first shared note in root A\n")
	write(e.b, "b-old.md", "first shared note in root B\n")

	e.store = NewStore(safeTempDir(t))
	t.Cleanup(func() { _ = e.store.Close() })
	confirmTestPipelineRoots(t, ctx, e.store, e.a, e.b, e.c)
	run := func(roots []string) (PipelineRun, error) {
		return e.store.RunWorkflowPipeline(ctx, PipelineOptions{HomeDir: base, Roots: roots, IncludeDisk: true})
	}
	if r, err := run([]string{e.a, e.b}); err != nil || r.Status != "completed" {
		t.Fatalf("initial run: status=%s err=%v %s", r.Status, err, r.Error)
	}
	write(e.a, "a-new.md", "second shared note in root A\n")
	write(e.b, "b-new.md", "second shared note in root B\n")
	if tc.mutate != nil {
		tc.mutate(t, e)
	}
	req := []string{e.a, e.b}
	if tc.request != nil {
		req = tc.request(e)
	}
	r, err := run(req)
	switch {
	case tc.wantErr == nil && (err != nil || r.Status != "completed"):
		t.Fatalf("run %v: status=%s err=%v %s", req, r.Status, err, r.Error)
	case tc.wantErr == errAny && err == nil:
		t.Fatalf("run %v: want an error, got status=%s", req, r.Status)
	case tc.wantErr != nil && tc.wantErr != errAny && !errors.Is(err, tc.wantErr):
		t.Fatalf("run %v: want %v, got %v", req, tc.wantErr, err)
	}

	db, err := e.store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	indexed := func(label string) bool {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE kind = 'file' AND label = ?`, label).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	for _, chk := range []struct {
		label string
		want  bool
	}{{"a-new.md", tc.aNew}, {"b-new.md", tc.bNew}, {"a-old.md", !tc.aOldGone}, {"b-old.md", tc.keepB}} {
		if got := indexed(chk.label); got != chk.want {
			t.Errorf("%s indexed = %v, want %v", chk.label, got, chk.want)
		}
	}
	var leaked int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%Wombatsecret%' OR label IN ('transcript.md', 'lookalike.md')`).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Errorf("a redirected root indexed %d rows from its new target", leaked)
	}
	if tc.wantRoots != nil {
		got, err := e.store.ConfirmedWorkspaceRoots(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := tc.wantRoots(e)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("confirmed roots = %v, want %v", got, want)
		}
	}
}
