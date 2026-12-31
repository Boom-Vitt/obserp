package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// slimApp writes an obserp.app whose bundle holds only the native Go runtime:
// no Node, no erp/server.js. It returns the bundle directory.
func slimApp(t *testing.T, app string) string {
	t.Helper()
	bundle := filepath.Join(app, "Contents", "Resources", "bundle")
	put(t, filepath.Join(app, "Contents", "MacOS", "obserp"), "shell", 0o755)
	put(t, filepath.Join(bundle, "obserpd"), "kernel", 0o755)
	put(t, filepath.Join(bundle, "postgres", "bin", "postgres"), "postgres", 0o755)
	return bundle
}

// validApp runs the layout check the way verifyApp does on macOS.
func validApp(t *testing.T, app string) error {
	t.Helper()
	script := filepath.Join(t.TempDir(), "check-layout.sh")
	put(t, script, macAppLayout+"valid_app \"$1\"\n", 0o700)
	return exec.Command("/bin/sh", script, app).Run()
}

func TestMacAppLayoutAcceptsSlimBundleWithoutNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	app := filepath.Join(t.TempDir(), "obserp.app")
	slimApp(t, app)
	if err := validApp(t, app); err != nil {
		t.Fatalf("slim bundle refused: %v", err)
	}
}

func TestMacAppLayoutRefusesIncompleteSlimBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]func(app, bundle string){
		"hidden root file":      func(a, _ string) { put(t, filepath.Join(a, ".sidecar"), "extra", 0o644) },
		"dangling root symlink": func(a, _ string) { must(os.Symlink("missing", filepath.Join(a, "link"))) },
		"linked Contents": func(a, _ string) {
			outside := filepath.Join(t.TempDir(), "Contents")
			must(os.Rename(filepath.Join(a, "Contents"), outside))
			must(os.Symlink(outside, filepath.Join(a, "Contents")))
		},
		"no kernel":             func(_, b string) { must(os.Remove(filepath.Join(b, "obserpd"))) },
		"empty kernel":          func(_, b string) { must(os.Truncate(filepath.Join(b, "obserpd"), 0)) },
		"kernel not executable": func(_, b string) { must(os.Chmod(filepath.Join(b, "obserpd"), 0o644)) },
		"kernel is a directory": func(_, b string) {
			must(os.Remove(filepath.Join(b, "obserpd")))
			must(os.Mkdir(filepath.Join(b, "obserpd"), 0o755))
		},
		"no postgres":             func(_, b string) { must(os.RemoveAll(filepath.Join(b, "postgres"))) },
		"postgres not executable": func(_, b string) { must(os.Chmod(filepath.Join(b, "postgres", "bin", "postgres"), 0o644)) },
		"no shell":                func(a, _ string) { must(os.Remove(filepath.Join(a, "Contents", "MacOS", "obserp"))) },
		// A damaged kernel must not pass because retired Node files sit beside it.
		"empty kernel beside a Node runtime": func(_, b string) {
			must(os.Truncate(filepath.Join(b, "obserpd"), 0))
			put(t, filepath.Join(b, "node"), "node", 0o755)
			put(t, filepath.Join(b, "erp", "server.js"), "server", 0o644)
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			app := filepath.Join(t.TempDir(), "obserp.app")
			damage(app, slimApp(t, app))
			if err := validApp(t, app); err == nil {
				t.Fatal("incomplete bundle accepted")
			}
		})
	}
}

func TestTarScriptInstallsSlimBundleOverNodeInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	dir := shellTemp(t)
	script := filepath.Join(dir, "s.sh")
	put(t, script, TarScript, 0o700)
	launcher := func(root, marker string) {
		put(t, filepath.Join(root, "obserp"), "#!/bin/sh\necho "+marker+" > "+dir+"/ran\n", 0o755)
	}
	root := filepath.Join(dir, "my install")
	launcher(root, "old")
	put(t, filepath.Join(root, "bundle", "node"), "old", 0o755)
	run := func(payload string) error {
		return exec.Command("/bin/sh", script, exitedPID(t), payload, root).Run()
	}

	// A kernel without its database is refused before anything moves, even
	// with a Node runtime beside it.
	broken := filepath.Join(dir, "broken")
	launcher(broken, "broken")
	put(t, filepath.Join(broken, "bundle", "obserpd"), "kernel", 0o755)
	put(t, filepath.Join(broken, "bundle", "node"), "node", 0o755)
	if err := run(broken); err == nil {
		t.Fatal("slim payload without PostgreSQL accepted")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "bundle", "node")); string(got) != "old" {
		t.Fatalf("refused payload changed the install: %q", got)
	}

	payload := filepath.Join(dir, "payload")
	launcher(payload, "new")
	put(t, filepath.Join(payload, "bundle", "obserpd"), "kernel", 0o755)
	put(t, filepath.Join(payload, "bundle", "postgres", "bin", "postgres"), "postgres", 0o755)
	if err := run(payload); err != nil {
		t.Fatalf("slim payload refused: %v", err)
	}
	waitFor(t, filepath.Join(dir, "ran"), "new")
	if got, _ := os.ReadFile(filepath.Join(root, "bundle", "obserpd")); string(got) != "kernel" {
		t.Fatalf("kernel not installed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "bundle", "node")); !os.IsNotExist(err) {
		t.Fatalf("retired Node runtime survived the update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".boombignose-previous")); !os.IsNotExist(err) {
		t.Fatal("backup folder left behind")
	}
}
