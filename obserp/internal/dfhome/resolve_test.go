package dfhome

import (
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

func TestResolveDefaultsAndLegacy(t *testing.T) {
	tests := []struct {
		name                   string
		dedicated, legacy      bool
		verify, verified       bool
		probeLegacy, useLegacy bool
	}{
		{name: "fresh"},
		{name: "unverified", legacy: true},
		{name: "foreign", legacy: true, verify: true, probeLegacy: true},
		{name: "verified legacy", legacy: true, verify: true, verified: true, probeLegacy: true, useLegacy: true},
		{name: "missing legacy", verify: true, verified: true},
		{name: "both", dedicated: true, legacy: true, verify: true, verified: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			dedicated := filepath.Join(home, ".local", "share", "obserp", "data-factory")
			legacy := filepath.Join(home, ".data-factory")
			if tt.dedicated {
				markDir(t, dedicated)
			}
			if tt.legacy {
				markDir(t, legacy)
				if err := os.WriteFile(filepath.Join(legacy, "graph_vector.db"), []byte("opaque fixture"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			opts := Options{Home: home, CheckRoot: allowRoot}
			var probes []string
			if tt.verify {
				opts.VerifyLegacy = func(path string) (bool, error) {
					probes = append(probes, path)
					return tt.verified, nil
				}
			}

			want := dedicated
			if tt.useLegacy {
				want = legacy
			}
			requireUnchanged(t, home)
			for range 2 {
				got, err := Resolve(opts)
				if err != nil || got != want {
					t.Fatalf("Resolve = %q, %v; want %q", got, err, want)
				}
			}
			var wantProbes []string
			if tt.probeLegacy {
				wantProbes = []string{legacy, legacy}
			}
			if !reflect.DeepEqual(probes, wantProbes) {
				t.Fatalf("legacy verifier paths = %v; want %v", probes, wantProbes)
			}
		})
	}
}

func TestResolveExplicit(t *testing.T) {
	home := t.TempDir()
	explicit := filepath.Join(home, "explicit store")
	markDir(t, explicit)
	markDir(t, filepath.Join(home, ".data-factory"))
	markDir(t, filepath.Join(home, ".local", "share", "obserp", "data-factory"))
	requireUnchanged(t, home)

	for _, userHome := range []string{home, ""} {
		got, err := Resolve(Options{
			Explicit: " " + explicit + string(filepath.Separator) + ". ",
			Home:     userHome,
			CheckRoot: func(path string) error {
				if path != explicit {
					t.Fatalf("checked %q; want %q", path, explicit)
				}
				return nil
			},
			VerifyLegacy: unexpectedVerifier(t),
		})
		if err != nil || got != explicit {
			t.Fatalf("Resolve = %q, %v; want %q", got, err, explicit)
		}
	}
}

func TestResolveRejectsInvalidPaths(t *testing.T) {
	home := t.TempDir()
	markDir(t, filepath.Join(home, ".data-factory"))
	existing := filepath.Join(home, "existing")
	markDir(t, existing)
	file := filepath.Join(existing, "sentinel")
	terminalLink := filepath.Join(home, "link")
	symlink(t, existing, terminalLink)

	for name, opts := range map[string]Options{
		"relative explicit":  {Explicit: "relative", Home: home},
		"tilde":              {Explicit: "~/.data-factory", Home: home},
		"control character":  {Explicit: existing + "\n", Home: home},
		"NUL":                {Explicit: existing + "\x00", Home: home},
		"relative traversal": {Explicit: "existing" + string(filepath.Separator) + "..", Home: home},
		"missing explicit":   {Explicit: filepath.Join(home, "missing"), Home: home},
		"explicit file":      {Explicit: file, Home: home},
		"terminal symlink":   {Explicit: terminalLink + string(filepath.Separator) + ".", Home: home},
		"missing HOME":       {},
		"relative HOME":      {Home: "relative"},
		"nonexistent HOME":   {Home: filepath.Join(home, "missing")},
		"file as HOME":       {Home: file},
	} {
		t.Run(name, func(t *testing.T) {
			opts.CheckRoot = allowRoot
			opts.VerifyLegacy = unexpectedVerifier(t)
			requireUnchanged(t, home)
			if got, err := Resolve(opts); err == nil || got != "" {
				t.Fatalf("Resolve = %q, %v; want a refusal", got, err)
			}
		})
	}
}

func TestResolveRequiresProtectedStorageCheck(t *testing.T) {
	home := t.TempDir()
	requireUnchanged(t, home)
	if got, err := Resolve(Options{Home: home}); got != "" || err == nil {
		t.Fatalf("Resolve = %q, %v; want a refusal without a protected storage check", got, err)
	}
}

func TestResolveDefaultErrorsDoNotSwitchStores(t *testing.T) {
	t.Run("blocked parent", func(t *testing.T) {
		home := t.TempDir()
		local := filepath.Join(home, ".local")
		markDir(t, local)
		markDir(t, filepath.Join(home, ".data-factory"))
		requireUnchanged(t, home)
		if err := os.Chmod(local, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(local, 0o700); err != nil {
				t.Error(err)
			}
		})
		if _, err := os.Stat(filepath.Join(local, "sentinel")); !errors.Is(err, fs.ErrPermission) {
			t.Skip("filesystem or process permits access to mode 000 directories")
		}
		got, err := Resolve(Options{Home: home, CheckRoot: allowRoot, VerifyLegacy: unexpectedVerifier(t)})
		if got != "" || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("Resolve = %q, %v; want permission error", got, err)
		}
	})

	t.Run("dangling parent", func(t *testing.T) {
		home := t.TempDir()
		symlink(t, filepath.Join(home, "uncreated"), filepath.Join(home, ".local"))
		markDir(t, filepath.Join(home, ".data-factory"))
		requireUnchanged(t, home)
		got, err := Resolve(Options{Home: home, CheckRoot: allowRoot, VerifyLegacy: unexpectedVerifier(t)})
		if got != "" || err == nil {
			t.Fatalf("Resolve = %q, %v; want a refusal", got, err)
		}
	})

	t.Run("legacy evidence error", func(t *testing.T) {
		home := t.TempDir()
		markDir(t, filepath.Join(home, ".data-factory"))
		requireUnchanged(t, home)
		for _, probeErr := range []error{fs.ErrPermission, syscall.EIO} {
			got, err := Resolve(Options{
				Home: home, CheckRoot: allowRoot,
				VerifyLegacy: func(string) (bool, error) { return true, probeErr },
			})
			if got != "" || !errors.Is(err, probeErr) {
				t.Fatalf("Resolve = %q, %v; want %v", got, err, probeErr)
			}
		}
	})
}

func TestResolveDelegatesAliasCheck(t *testing.T) {
	home := t.TempDir()
	protected := filepath.Join(home, "Protected")
	markDir(t, protected)
	protectedInfo, err := os.Stat(protected)
	if err != nil {
		t.Fatal(err)
	}
	parentLink := filepath.Join(home, "parent-link")
	symlink(t, home, parentLink)
	requireUnchanged(t, home)

	aliases := map[string]string{
		"symlinked ancestor": filepath.Join(parentLink, "Protected"),
		"case alias":         filepath.Join(home, "pROTECTED"),
	}
	for name, alias := range aliases {
		t.Run(name, func(t *testing.T) {
			_, err := os.Stat(alias)
			if name == "case alias" && errors.Is(err, fs.ErrNotExist) {
				t.Skip("case-sensitive filesystem")
			}
			if err != nil {
				t.Fatal(err)
			}
			denied := errors.New("overlaps protected storage")
			got, err := Resolve(Options{
				Explicit: alias, Home: home,
				CheckRoot: func(path string) error {
					current, statErr := os.Stat(path)
					if statErr != nil {
						return statErr
					}
					if path != alias || !os.SameFile(protectedInfo, current) {
						t.Fatalf("checker received %q; want alias %q", path, alias)
					}
					return denied
				},
				VerifyLegacy: unexpectedVerifier(t),
			})
			if got != "" || !errors.Is(err, denied) {
				t.Fatalf("Resolve = %q, %v; want %v", got, err, denied)
			}
		})
	}
}

func TestResolveChecksLegacyBeforeVerification(t *testing.T) {
	home := t.TempDir()
	legacy := filepath.Join(home, ".data-factory")
	markDir(t, legacy)
	requireUnchanged(t, home)
	denied := errors.New("overlaps protected storage")
	got, err := Resolve(Options{
		Home: home,
		CheckRoot: func(path string) error {
			if path == legacy {
				return denied
			}
			return nil
		},
		VerifyLegacy: unexpectedVerifier(t),
	})
	if got != "" || !errors.Is(err, denied) {
		t.Fatalf("Resolve = %q, %v; want %v", got, err, denied)
	}
}

func TestResolveDeniesMissingDedicatedThroughProtectedParent(t *testing.T) {
	home := t.TempDir()
	legacy := filepath.Join(home, ".data-factory")
	markDir(t, legacy)
	protected := filepath.Join(home, "pg")
	markDir(t, protected)
	protectedInfo, err := os.Stat(protected)
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(home, ".local")
	if err := os.Mkdir(local, 0o700); err != nil {
		t.Fatal(err)
	}
	symlink(t, protected, filepath.Join(local, "share"))
	dedicated := filepath.Join(local, "share", "obserp", "data-factory")
	if _, err := os.Lstat(dedicated); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dedicated candidate must be missing, got %v", err)
	}
	requireUnchanged(t, home)

	var verified int
	opts := Options{
		Home: home, CheckRoot: allowRoot,
		VerifyLegacy: func(path string) (bool, error) {
			verified++
			return path == legacy, nil
		},
	}
	if got, err := Resolve(opts); got != legacy || err != nil || verified != 1 {
		t.Fatalf("eligible legacy control = %q, %v, %d checks; want %q and one check", got, err, verified, legacy)
	}
	denied := errors.New("overlaps protected storage")
	opts.CheckRoot = func(path string) error {
		if path != dedicated {
			return nil
		}
		// The test layout has two missing components. The caller owns canonical
		// overlap detection and must see the full candidate even on ENOENT.
		ancestor, err := os.Stat(filepath.Dir(filepath.Dir(path)))
		if err != nil {
			return err
		}
		if os.SameFile(ancestor, protectedInfo) {
			return denied
		}
		return nil
	}
	if got, err := Resolve(opts); got != "" || !errors.Is(err, denied) || verified != 1 {
		t.Fatalf("denied dedicated = %q, %v, %d legacy checks; want denial and no extra legacy check", got, err, verified)
	}
}

func allowRoot(string) error { return nil }

func unexpectedVerifier(t *testing.T) func(string) (bool, error) {
	t.Helper()
	return func(path string) (bool, error) {
		t.Fatalf("unexpected legacy verification for %s", path)
		return false, nil
	}
}

func markDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sentinel"), []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			t.Skipf("cannot create test symlink: %v", err)
		}
		t.Fatal(err)
	}
}

// Compare entries, modes and payloads, including the contents of symlinks.
func requireUnchanged(t *testing.T, root string) {
	t.Helper()
	type entry struct {
		mode fs.FileMode
		sum  [sha256.Size]byte
		link string
	}
	snapshot := func() map[string]entry {
		t.Helper()
		tree := make(map[string]entry)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			item := entry{mode: info.Mode()}
			switch {
			case item.mode.IsRegular():
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				item.sum = sha256.Sum256(data)
			case item.mode&fs.ModeSymlink != 0:
				item.link, err = os.Readlink(path)
				if err != nil {
					return err
				}
			}
			tree[path] = item
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return tree
	}
	before := snapshot()
	t.Cleanup(func() {
		if after := snapshot(); !reflect.DeepEqual(before, after) {
			t.Errorf("resolver changed fixture\nbefore: %v\nafter: %v", before, after)
		}
	})
}
