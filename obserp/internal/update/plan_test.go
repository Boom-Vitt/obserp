package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestDefaultSumsURLAndVersionOrder(t *testing.T) {
	got, err := Feed{}.FileURL("1.4.0", SumsName)
	if err != nil || got != "https://github.com/Boom-Vitt/obserp/releases/download/boombignose-v1.4.0/SHA256SUMS" {
		t.Fatalf("sums url: %s %v", got, err)
	}
	if _, err := (Feed{}).FileURL("1.4.0/evil", SumsName); err == nil {
		t.Fatal("path version was accepted")
	}
	if !Newer("1.4.1", "1.4.0") || Newer("1.4.0", "1.4.0") || Newer("1.3.9", "1.4.0") {
		t.Fatal("version order")
	}
}

func TestParseSums(t *testing.T) {
	text := "" +
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  obserp-windows-x64-setup.exe\n" +
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb *" + MacOSAsset + "\n"
	got, err := ParseSums(text, MacOSAsset)
	if err != nil || got != strings.Repeat("b", 64) {
		t.Fatalf("parse: %s %v", got, err)
	}
	if _, err := ParseSums(text+"\nnot a hash\n", MacOSAsset); err == nil {
		t.Fatal("malformed sums accepted")
	}
	clash := strings.Repeat("c", 64) + "  " + MacOSAsset + "\n" + strings.Repeat("d", 64) + "  " + MacOSAsset + "\n"
	if _, err := ParseSums(clash, MacOSAsset); err == nil {
		t.Fatal("conflicting hash accepted")
	}
}

func TestParseMountPoint(t *testing.T) {
	plist := []byte(`<key>mount-point</key><string>/Volumes/obserp</string>`)
	got, err := ParseMountPoint(plist)
	if err != nil || got != "/Volumes/obserp" {
		t.Fatalf("mount: %s %v", got, err)
	}
	if _, err := ParseMountPoint([]byte(`<key>mount-point</key><string>/tmp/obserp</string>`)); err == nil {
		t.Fatal("non-volume mount accepted")
	}
}

func TestInstallRootFrom(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix install paths")
	}
	root, err := InstallRootFrom("/Applications/obserp.app/Contents/MacOS/obserp")
	if err != nil || root != "/Applications" {
		t.Fatalf("app root: %s %v", root, err)
	}
	root, err = InstallRootFrom("/example/install/obserp")
	if err != nil || root != "/example/install" {
		t.Fatalf("binary root: %s %v", root, err)
	}
	if _, err := InstallRootFrom("/obserp"); err == nil {
		t.Fatal("filesystem root accepted")
	}
	if _, err := InstallRootFrom("/usr/local/bin/obserp"); err == nil {
		t.Fatal("usr prefix accepted")
	}
}

func TestRelaunchScriptRejectsTheFilesystemRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	file := filepath.Join(t.TempDir(), "relaunch.sh")
	if err := os.WriteFile(file, []byte(RelaunchScript), 0o700); err != nil {
		t.Fatal(err)
	}
	syntax := exec.Command("/bin/sh", "-n", file)
	if err := syntax.Run(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", file, "1", "/tmp/obserp.app", "/")
	err := cmd.Run()
	if err == nil {
		t.Fatal("root was not refused")
	}
}

func TestRelaunchScriptPreservesResourceBundleAndRollsBackInvalidReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	// Not t.TempDir: on macOS that is under /var, which the script refuses.
	dir, err := os.MkdirTemp("/tmp", "relaunch")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	// Stand-ins for platform commands; assertions exercise real replacement/rollback files.
	tools := filepath.Join(dir, "tools")
	write(filepath.Join(tools, "ditto"), "#!/bin/sh\nmkdir -p \"$2\" && cp -R \"$1\"/. \"$2\"/\n", 0o755)
	write(filepath.Join(tools, "open"), "#!/bin/sh\n:\n", 0o755)
	write(filepath.Join(tools, "codesign"), "#!/bin/sh\nexit 0\n", 0o755)
	root := filepath.Join(dir, "Applications")
	target := filepath.Join(root, "My ERP.app")
	app := filepath.Join(target, "Contents", "MacOS")
	write(filepath.Join(app, "obserp"), "old", 0o755)
	write(filepath.Join(app, "bundle", "node"), "old", 0o755)
	write(filepath.Join(root, "bundle", "keep"), "legacy sibling", 0o644)
	newApp := filepath.Join(dir, "payload", "obserp.app")
	// The platform-independent script test uses a stand-in for Darwin's
	// atomic exchange. The signed macOS test runs the actual packaged CLI.
	swap := `#!/bin/sh
set -e
test "$1" = "--swap-update-contents"
mv "$TEST_INSTALLED/Contents" "$TEST_STAGED/saved"
mv "$TEST_STAGED/Contents" "$TEST_INSTALLED/Contents"
mv "$TEST_STAGED/saved" "$TEST_STAGED/Contents"
`
	write(filepath.Join(app, "obserp-cli"), swap, 0o755)
	write(filepath.Join(newApp, "Contents/MacOS/obserp-cli"), swap, 0o755)
	write(filepath.Join(newApp, "Contents", "MacOS", "obserp"), "new", 0o755)
	write(filepath.Join(newApp, "Contents", "Resources", "bundle", "node"), "new", 0o755)
	write(filepath.Join(newApp, "Contents", "Resources", "bundle", "erp", "server.js"), "new server", 0o644)
	script := filepath.Join(dir, "relaunch.sh")
	write(script, RelaunchScript, 0o700)
	done := exec.Command("/bin/sh", "-c", "exit 0")
	if err := done.Run(); err != nil {
		t.Fatal(err)
	}
	runUpdate := func() error {
		stage, err := os.MkdirTemp(root, ".obserp-update-")
		if err != nil {
			t.Fatal(err)
		}
		staged := filepath.Join(stage, "obserp.app")
		if out, err := exec.Command(filepath.Join(tools, "ditto"), newApp, staged).CombinedOutput(); err != nil {
			t.Fatalf("stage: %v %s", err, out)
		}
		cmd := exec.Command("/bin/sh", script, strconv.Itoa(done.Process.Pid), staged, target)
		cmd.Env = append(os.Environ(), "PATH="+tools+":"+os.Getenv("PATH"), "TEST_INSTALLED="+target, "TEST_STAGED="+staged)
		return cmd.Run()
	}
	if err := runUpdate(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(target, "Contents", "Resources", "bundle", "node"))
	if err != nil || string(got) != "new" {
		t.Fatalf("resource bundle is unavailable after replacement: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(app, "bundle")); !os.IsNotExist(err) {
		t.Fatalf("obsolete executable-adjacent bundle survived: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(app, "obserp")); err != nil || string(got) != "new" {
		t.Fatalf("app not replaced: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "bundle", "node")); err == nil {
		t.Fatal("script wrote $root/bundle")
	}
	if _, err := os.Stat(filepath.Join(root, "bundle", "keep")); err != nil {
		t.Fatal("script touched a sibling bundle it did not create")
	}
	// Upgrade the legacy installation to an obserpd-only slim payload.
	bundle := filepath.Join(newApp, "Contents", "Resources", "bundle")
	if err := os.RemoveAll(bundle); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(bundle, "obserpd"), "new kernel", 0o755)
	if err := runUpdate(); err == nil {
		t.Fatal("accepted slim payload without PostgreSQL")
	}
	write(filepath.Join(bundle, "postgres", "bin", "postgres"), "postgres", 0o755)
	if err := runUpdate(); err != nil {
		t.Fatalf("slim update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "Contents", "Resources", "bundle", "obserpd")); err != nil {
		t.Fatal(err)
	}
	// A replacement that fails its post-copy seal check must restore the
	// previously working app instead of leaving an unlaunchable installation.
	write(filepath.Join(newApp, "Contents", "MacOS", "obserp"), "invalid replacement", 0o755)
	write(filepath.Join(tools, "codesign"), "#!/bin/sh\ncase \"$4\" in */Applications/*) exit 1 ;; esac\nexit 0\n", 0o755)
	if err := runUpdate(); err == nil {
		t.Fatal("invalid replacement was accepted")
	}
	if got, err := os.ReadFile(filepath.Join(app, "obserp")); err != nil || string(got) != "new" {
		t.Fatalf("working application was not restored: %q %v", got, err)
	}
	write(filepath.Join(tools, "codesign"), "#!/bin/sh\nexit 0\n", 0o755)
	write(filepath.Join(tools, "open"), `#!/bin/sh
revision=$(cat "$1/Contents/MacOS/obserp")
echo "$revision" >> "$1/../launch-attempts"
test "$revision" = new
`, 0o755)
	if err := runUpdate(); err == nil {
		t.Fatal("launch failure reported success")
	}
	if got, err := os.ReadFile(filepath.Join(root, "launch-attempts")); err != nil || string(got) != "invalid replacement\nnew\n" {
		t.Fatalf("expected failed launch followed by one restored launch: %q %v", got, err)
	}
}
