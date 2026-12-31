package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestAssetFor(t *testing.T) {
	cases := []struct{ goos, arch, image, want string }{
		{"darwin", "arm64", "", MacOSAsset},
		{"darwin", "amd64", "", ""},
		{"windows", "amd64", "", WindowsAsset},
		{"windows", "arm64", "", ""},
		{"linux", "amd64", "", LinuxTarAsset},
		{"linux", "amd64", "/home/u/obserp.AppImage", LinuxAppImageAsset},
		{"linux", "arm64", "/x.AppImage", ""},
		{"freebsd", "amd64", "", ""},
		{"windows", "amd64", "/x.AppImage", WindowsAsset},
	}
	for _, c := range cases {
		if got := AssetFor(c.goos, c.arch, c.image); got != c.want {
			t.Errorf("AssetFor(%s,%s,%q)=%q want %q", c.goos, c.arch, c.image, got, c.want)
		}
	}
	allowed := []struct {
		goos, arch, file string
		want             bool
	}{
		{"darwin", "arm64", MacOSAsset, true},
		{"darwin", "arm64", WindowsAsset, false},
		{"windows", "amd64", WindowsAsset, true},
		{"windows", "amd64", LinuxTarAsset, false},
		{"linux", "amd64", LinuxTarAsset, true},
		{"linux", "amd64", LinuxAppImageAsset, true},
		{"linux", "amd64", MacOSAsset, false},
		{"linux", "arm64", LinuxTarAsset, false},
		{"linux", "amd64", "", false},
	}
	for _, c := range allowed {
		if got := AssetAllowed(c.goos, c.arch, c.file); got != c.want {
			t.Errorf("AssetAllowed(%s,%s,%q)=%v", c.goos, c.arch, c.file, got)
		}
	}
	for _, name := range []string{MacOSAsset, WindowsAsset, LinuxAppImageAsset, LinuxTarAsset} {
		if _, err := ParseSums(strings.Repeat("a", 64)+"  "+name+"\n", name); err != nil {
			t.Errorf("ParseSums rejected %s: %v", name, err)
		}
	}
}

type entry struct {
	name, link string
	typ        byte
	body       string
	mode       int64
}

func makeTarGz(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Typeflag: typ, Linkname: e.link, Mode: e.mode, Size: int64(len(e.body))}
		if typ != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	file := filepath.Join(t.TempDir(), "x.tar.gz")
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestExtractTarGzKeepsModesAndSafeLinks(t *testing.T) {
	file := makeTarGz(t, []entry{
		{name: "obserp", body: "bin", mode: 0o755},
		{name: "bundle/", typ: tar.TypeDir, mode: 0o755},
		{name: "bundle/node", body: "node", mode: 0o755},
		{name: "./bundle/lib/a.so.1", body: "so", mode: 0o644},
		{name: "bundle/lib/a.so", typ: tar.TypeSymlink, link: "a.so.1"},
		{name: "bundle/lib/b.so", typ: tar.TypeSymlink, link: "../node"},
		{name: "bundle/setuid", body: "x", mode: 0o4755},
	})
	dest := t.TempDir()
	if err := extractTarGz(file, dest, 1<<20); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(dest, "obserp")); err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("mode: %v %v", info, err)
		}
		if info, err := os.Stat(filepath.Join(dest, "bundle", "setuid")); err != nil || info.Mode()&os.ModeSetuid != 0 {
			t.Fatalf("setuid kept: %v %v", info, err)
		}
		if got, err := os.Readlink(filepath.Join(dest, "bundle", "lib", "a.so")); err != nil || got != "a.so.1" {
			t.Fatalf("symlink: %q %v", got, err)
		}
	}
	if err := needPayload(dest, "obserp", "bundle/node"); err != nil {
		t.Fatal(err)
	}
}

func TestNeedLinuxTarPayloadAcceptsSlimAndLegacyBundles(t *testing.T) {
	for name, files := range map[string][]string{
		"slim":   {"obserp", "bundle/obserpd"},
		"legacy": {"obserp", "bundle/node"},
	} {
		dest := t.TempDir()
		for _, rel := range files {
			put(t, filepath.Join(dest, filepath.FromSlash(rel)), "x", 0o755)
		}
		if err := needLinuxTarPayload(dest); err != nil {
			t.Fatalf("%s payload refused: %v", name, err)
		}
	}
	for name, files := range map[string][]string{
		"no app":    {"bundle/obserpd"},
		"no bundle": {"obserp"},
	} {
		dest := t.TempDir()
		for _, rel := range files {
			put(t, filepath.Join(dest, filepath.FromSlash(rel)), "x", 0o755)
		}
		if err := needLinuxTarPayload(dest); err == nil {
			t.Fatalf("%s payload accepted", name)
		}
	}
}

func TestExtractTarGzRefusesUnsafeEntries(t *testing.T) {
	cases := map[string][]entry{
		"absolute name":         {{name: "/etc/passwd", body: "x", mode: 0o644}},
		"dotdot":                {{name: "../evil", body: "x", mode: 0o644}},
		"nested dotdot":         {{name: "a/../../evil", body: "x", mode: 0o644}},
		"internal dotdot":       {{name: "a/../evil", body: "x", mode: 0o644}},
		"volume name":           {{name: "C:/evil", body: "x", mode: 0o644}},
		"backslash":             {{name: `..\evil`, body: "x", mode: 0o644}},
		"absolute symlink":      {{name: "l", typ: tar.TypeSymlink, link: "/etc"}},
		"volume symlink":        {{name: "l", typ: tar.TypeSymlink, link: "C:/evil"}},
		"backslash symlink":     {{name: "l", typ: tar.TypeSymlink, link: `..\evil`}},
		"escaping symlink":      {{name: "l", typ: tar.TypeSymlink, link: "../.."}},
		"deep escaping symlink": {{name: "a/b/l", typ: tar.TypeSymlink, link: "../../../x"}},
		"symlink to root":       {{name: "a/l", typ: tar.TypeSymlink, link: ".."}},
		"root symlink entry":    {{name: ".", typ: tar.TypeSymlink, link: "../outside"}},
		"write through link":    {{name: "d", typ: tar.TypeDir, mode: 0o755}, {name: "d/l", typ: tar.TypeSymlink, link: "../d"}, {name: "d/l/f", body: "x", mode: 0o644}},
		"dir through link":      {{name: "d", typ: tar.TypeDir, mode: 0o755}, {name: "d/l", typ: tar.TypeSymlink, link: "../d"}, {name: "d/l/sub/", typ: tar.TypeDir, mode: 0o755}},
		"hard link":             {{name: "h", typ: tar.TypeLink, link: "obserp"}},
		"char device":           {{name: "c", typ: tar.TypeChar}},
		"block device":          {{name: "b", typ: tar.TypeBlock}},
		"fifo":                  {{name: "p", typ: tar.TypeFifo}},
		"duplicate file":        {{name: "f", body: "1", mode: 0o644}, {name: "f", body: "2", mode: 0o644}},
		"duplicate symlink":     {{name: "target", body: "x"}, {name: "l", typ: tar.TypeSymlink, link: "target"}, {name: "l", typ: tar.TypeSymlink, link: "target"}},
		"file over symlink":     {{name: "target", body: "x"}, {name: "l", typ: tar.TypeSymlink, link: "target"}, {name: "l", body: "x"}},
		"dangling symlink":      {{name: "l", typ: tar.TypeSymlink, link: "missing"}},
		"cyclic symlinks":       {{name: "a", typ: tar.TypeSymlink, link: "b"}, {name: "b", typ: tar.TypeSymlink, link: "a"}},
		"file over size cap":    {{name: "big", body: strings.Repeat("x", 100), mode: 0o644}},
		"total over size cap":   {{name: "one", body: strings.Repeat("x", 30)}, {name: "two", body: strings.Repeat("x", 30)}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "payload")
			if err := os.Mkdir(dest, 0o700); err != nil {
				t.Fatal(err)
			}
			limit := int64(1 << 20)
			if strings.Contains(name, "over size cap") {
				limit = 50
			}
			if err := extractTarGz(makeTarGz(t, entries), dest, limit); err == nil {
				t.Fatal("unsafe archive accepted")
			}
			// Nothing may land beside the payload folder.
			siblings, _ := os.ReadDir(filepath.Dir(dest))
			for _, s := range siblings {
				if s.Name() != "payload" {
					t.Fatalf("wrote outside payload: %s", s.Name())
				}
			}
		})
	}
}

func TestExtractTarGzRefusesChainedSymlinkEscape(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "payload")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside")
	if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := makeTarGz(t, []entry{
		{name: "d", typ: tar.TypeDir},
		{name: "a/b", typ: tar.TypeDir},
		{name: "a/b/up", typ: tar.TypeSymlink, link: "../../d"},
		{name: "leak", typ: tar.TypeSymlink, link: "a/b/up/../../outside"},
	})
	if err := extractTarGz(file, dest, 1<<20); err == nil {
		t.Fatal("physically escaping symlink accepted")
	}
	if _, err := os.Lstat(filepath.Join(dest, "leak")); !os.IsNotExist(err) {
		t.Fatalf("escaping symlink was created: %v", err)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "untouched" {
		t.Fatalf("outside file changed: %q %v", got, err)
	}
}

func TestExtractTarGzForwardSymlinkChains(t *testing.T) {
	for _, count := range []int{2, 40, 41} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			entries := []entry{}
			for i := 0; i < count; i++ {
				entries = append(entries, entry{name: fmt.Sprintf("link%d", i), typ: tar.TypeSymlink, link: fmt.Sprintf("link%d", i+1)})
			}
			entries = append(entries, entry{name: fmt.Sprintf("link%d", count), body: "payload", mode: 0o644})
			dest := t.TempDir()
			err := extractTarGz(makeTarGz(t, entries), dest, 1<<20)
			if count > 40 {
				if err == nil {
					t.Fatal("forward symlink chain exceeding the resolution pass limit accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			resolved := filepath.Join(dest, "link0")
			if count == 40 {
				resolved, err = filepath.EvalSymlinks(resolved)
				if err != nil {
					t.Fatal(err)
				}
			}
			if got, err := os.ReadFile(resolved); err != nil || string(got) != "payload" {
				t.Fatalf("forward symlink did not retain payload: %q %v", got, err)
			}
		})
	}
}

func TestCheckExecutable(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, head []byte, size int) string {
		body := make([]byte, size)
		copy(body, head)
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pe := make([]byte, 0x84)
	copy(pe, "MZ")
	binary.LittleEndian.PutUint32(pe[0x3c:], 0x80)
	copy(pe[0x80:], "PE\x00\x00")
	if err := checkExecutable(write("ok.exe", pe, minInstallerSize), "pe"); err != nil {
		t.Fatal(err)
	}
	if checkExecutable(write("small.exe", pe, 4096), "pe") == nil {
		t.Fatal("tiny file accepted")
	}
	if checkExecutable(write("html.exe", []byte("<html>"), minInstallerSize), "pe") == nil {
		t.Fatal("non-PE accepted")
	}
	noPE := append([]byte{}, pe...)
	copy(noPE[0x80:], "XXXX")
	if checkExecutable(write("nope.exe", noPE, minInstallerSize), "pe") == nil {
		t.Fatal("MZ without PE signature accepted")
	}
	elf := append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 57)...)
	elf[18] = 0x3e
	if err := checkExecutable(write("ok.elf", elf, minInstallerSize), "elf"); err != nil {
		t.Fatal(err)
	}
	arm := append([]byte{}, elf...)
	arm[18] = 0xb7
	if checkExecutable(write("arm.elf", arm, minInstallerSize), "elf") == nil {
		t.Fatal("aarch64 ELF accepted")
	}
	if checkExecutable(write("pe.elf", pe, minInstallerSize), "elf") == nil {
		t.Fatal("PE accepted as ELF")
	}
}

func TestWindowsRelaunchCmdKeepsPathsOutOfTheCommand(t *testing.T) {
	evil := `C:\Users\a b\$(calc)\"';& echo`
	cmd := windowsRelaunchCmd(`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, 4242, evil+`\setup.exe`, evil, evil+`\update.log`)
	args := strings.Join(cmd.Args, " ")
	if strings.Contains(args, "calc") || strings.Contains(args, "4242") {
		t.Fatalf("paths or pid leaked into the command line: %s", args)
	}
	encoded := cmd.Args[len(cmd.Args)-1]
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw)%2 != 0 {
		t.Fatalf("bad encoded command: %v", err)
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	if string(utf16.Decode(units)) != WindowsScript {
		t.Fatal("encoded command is not WindowsScript")
	}
	env := strings.Join(cmd.Env, "\n")
	for _, want := range []string{"BBN_UPD_PID=4242", "BBN_UPD_INSTALLER=" + evil + `\setup.exe`, "BBN_UPD_DIR=" + evil, "BBN_UPD_LOG=" + evil + `\update.log`} {
		if !strings.Contains(env, want) {
			t.Fatalf("missing %q in env", want)
		}
	}
	for _, need := range []string{"/S /D=", "BBN_UPD_DIR", "ShellExecute", "obserp.exe"} {
		if !strings.Contains(WindowsScript, need) {
			t.Fatalf("script lacks %q", need)
		}
	}
	// /D= has to be last and unquoted; the script must not use -Command style interpolation of paths.
	if strings.Contains(WindowsScript, `"/D=`) || strings.Contains(WindowsScript, "Invoke-Expression") {
		t.Fatal("unsafe installer arguments")
	}
}

func TestRelaunchEnvDropsAppImageVariables(t *testing.T) {
	got := relaunchEnv([]string{"PATH=/bin", "APPIMAGE=/x", "APPDIR=/mnt", "ARGV0=y", "OWD=/z", "APPIMAGE_X=1", "HOME=/h"})
	want := "PATH=/bin APPIMAGE_X=1 HOME=/h"
	if strings.Join(got, " ") != want {
		t.Fatalf("got %v", got)
	}
}

func shellTemp(t *testing.T) string {
	t.Helper()
	// Not t.TempDir: on macOS that is under /var, which the scripts refuse.
	dir, err := os.MkdirTemp("/tmp", "bbn-upd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func put(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func exitedPID(t *testing.T) string {
	t.Helper()
	done := exec.Command("/bin/sh", "-c", "exit 0")
	if err := done.Run(); err != nil {
		t.Fatal(err)
	}
	return strconv.Itoa(done.Process.Pid)
}

func TestAppImageScriptSwapsAndFallsBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	dir := shellTemp(t)
	script := filepath.Join(dir, "s.sh")
	put(t, script, AppImageScript, 0o700)
	if out, err := exec.Command("/bin/sh", "-n", script).CombinedOutput(); err != nil {
		t.Fatalf("syntax: %v %s", err, out)
	}
	// The "AppImage" prints its own marker into a file, so exec is observable.
	mk := func(marker string) string {
		return "#!/bin/sh\necho " + marker + " > " + dir + "/ran\n"
	}
	target := filepath.Join(dir, "obserp.AppImage")
	put(t, target, mk("old"), 0o755)
	put(t, target+".new", mk("new"), 0o755)
	if out, err := exec.Command("/bin/sh", script, exitedPID(t), target+".new", target).CombinedOutput(); err != nil {
		t.Fatalf("swap: %v %s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "ran")); strings.TrimSpace(string(got)) != "new" {
		t.Fatalf("new AppImage did not run: %q", got)
	}
	if _, err := os.Stat(target + ".new"); !os.IsNotExist(err) {
		t.Fatal(".new left behind")
	}
	// A staged file that is not executable must leave the old one in place and run it.
	put(t, target, mk("old"), 0o755)
	put(t, target+".new", mk("new"), 0o644)
	_ = exec.Command("/bin/sh", script, exitedPID(t), target+".new", target).Run()
	if got, _ := os.ReadFile(filepath.Join(dir, "ran")); strings.TrimSpace(string(got)) != "old" {
		t.Fatalf("old AppImage did not run after failure: %q", got)
	}
	// Arguments that do not form target.new are refused.
	if err := exec.Command("/bin/sh", script, exitedPID(t), "/etc/passwd", target).Run(); err == nil {
		t.Fatal("foreign staged path accepted")
	}
}

func TestTarScriptReplacesAndRestores(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	dir := shellTemp(t)
	script := filepath.Join(dir, "s.sh")
	put(t, script, TarScript, 0o700)
	if out, err := exec.Command("/bin/sh", "-n", script).CombinedOutput(); err != nil {
		t.Fatalf("syntax: %v %s", err, out)
	}
	app := func(root, marker string) {
		put(t, filepath.Join(root, "obserp"), "#!/bin/sh\necho "+marker+" > "+dir+"/ran\n", 0o755)
		put(t, filepath.Join(root, "bundle", "node"), marker, 0o755)
	}
	root := filepath.Join(dir, "my install")
	app(root, "old")
	// (No boombignose CLI entry here: it collides with obserp on a case-insensitive macOS volume.)
	put(t, filepath.Join(root, "notes.txt"), "mine", 0o644)
	payload := filepath.Join(dir, "payload")
	app(payload, "new")
	if out, err := exec.Command("/bin/sh", script, exitedPID(t), payload, root).CombinedOutput(); err != nil {
		t.Fatalf("replace: %v %s", err, out)
	}
	waitFor(t, filepath.Join(dir, "ran"), "new")
	if got, _ := os.ReadFile(filepath.Join(root, "bundle", "node")); string(got) != "new" {
		t.Fatalf("bundle not replaced: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "notes.txt")); string(got) != "mine" {
		t.Fatal("unrelated file touched")
	}
	if _, err := os.Stat(filepath.Join(root, ".boombignose-previous")); !os.IsNotExist(err) {
		t.Fatal("backup folder left behind")
	}

	// A move that fails halfway restores the old entries: make bundle in the
	// payload a path the second mv cannot create (a file where root/bundle's parent is fine
	// but the payload entry vanished after the check is simulated by a dangling dir perm).
	app(root, "old")
	payload2 := filepath.Join(dir, "payload2")
	app(payload2, "new2")
	if err := os.Chmod(payload2, 0o500); err != nil { // mv cannot unlink entries from a read-only dir
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(payload2, 0o700) })
	if os.Geteuid() != 0 {
		_ = os.Remove(filepath.Join(dir, "ran"))
		_ = exec.Command("/bin/sh", script, exitedPID(t), payload2, root).Run()
		waitFor(t, filepath.Join(dir, "ran"), "old")
		if got, _ := os.ReadFile(filepath.Join(root, "bundle", "node")); string(got) != "old" {
			t.Fatalf("old bundle not restored: %q", got)
		}
	}

	// Refuses a system root and an incomplete payload.
	if err := exec.Command("/bin/sh", script, exitedPID(t), payload, "/usr").Run(); err == nil {
		t.Fatal("system root accepted")
	}
	empty := filepath.Join(dir, "empty")
	put(t, filepath.Join(empty, "obserp"), "x", 0o755)
	if err := exec.Command("/bin/sh", script, exitedPID(t), empty, root).Run(); err == nil {
		t.Fatal("payload without bundle/node accepted")
	}
}

func waitFor(t *testing.T, file, want string) {
	t.Helper()
	// The script starts the app in the background; under a loaded test run the
	// first start of a new script can take several seconds.
	var got []byte
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		got, _ = os.ReadFile(file)
		if strings.TrimSpace(string(got)) == want {
			return
		}
	}
	t.Fatalf("%s: got %q want %q after 30 s", file, got, want)
}
