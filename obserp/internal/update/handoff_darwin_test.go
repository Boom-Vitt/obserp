package update

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

// The signed fixture is this test executable with a unique LSBackgroundOnly
// bundle identifier. A stub open on PATH relaunches it; Launch Services is never asked.
func TestMain(m *testing.M) {
	if dir := os.Getenv("OBSERP_HANDOFF_FIXTURE"); dir != "" {
		if err := runSignedFixture(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// If the relaunch lost the fixture environment, fail without starting
	// a nested test suite from the installed copy.
	if exe, _ := os.Executable(); strings.HasSuffix(exe, "/Contents/MacOS/obserp") {
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func awaitFile(path string) error {
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for %s", path)
}

func runSignedFixture(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	revision, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "../Resources/revision"))
	if err != nil {
		return err
	}
	data, err := bundle.DataDir()
	if err != nil {
		return err
	}
	if data != filepath.Join(dir, "profile", "pg") {
		return fmt.Errorf("fixture lost its isolated profile")
	}
	id, err := bundleValue(context.Background(), filepath.Dir(filepath.Dir(filepath.Dir(exe))), "CFBundleIdentifier")
	if err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "launches"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(log, "%d\t%s\t%s\t%s\t%s\n", os.Getpid(), revision, exe, data, id)
	log.Close()
	if err != nil {
		return err
	}
	quitMarker := filepath.Join(dir, "graceful-quit")
	if _, err := os.Stat(quitMarker); err == nil {
		// A replacement or restored process stays alive for the parent's census.
		if err := os.WriteFile(filepath.Join(dir, "reopened"), revision, 0o600); err != nil {
			return err
		}
		return awaitFile(filepath.Join(dir, "stop"))
	}
	updates, err := Dir()
	if err != nil {
		return err
	}
	h, err := Start(updates)
	if err != nil {
		return err
	}
	defer h.server.Close()
	cert, err := os.ReadFile(filepath.Join(dir, "local-ca.pem"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(cert) {
		return fmt.Errorf("could not load fixture CA")
	}
	h.transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}
	quit := make(chan struct{})
	h.SetQuit(func() { close(quit) })
	release, err := h.CheckMacUpdate(context.Background(), func(Release) bool { return true })
	if err != nil || release.State != "restarting" {
		return fmt.Errorf("fixture apply: %v %+v", err, release)
	}
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		return fmt.Errorf("missing coordinated quit")
	}
	if err := os.WriteFile(quitMarker, revision, 0o600); err != nil {
		return err
	}
	return awaitFile(filepath.Join(dir, "finish-shutdown"))
}

func TestMacSignedUpdateHandoff(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon disk image")
	}
	cli := filepath.Join(t.TempDir(), "obserp-cli")
	if out, err := exec.Command("go", "build", "-o", cli, "../../cmd/obserp-cli").CombinedOutput(); err != nil {
		t.Fatalf("build signed fixture CLI: %v %s", err, out)
	}
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{false: "upgrade", true: "rollback"}[rollback], func(t *testing.T) {
			home, err := os.UserHomeDir()
			if err != nil {
				t.Fatal(err)
			}
			// System temp on macOS resolves to /private, a refused install root.
			dir, err := os.MkdirTemp(home, ".obserp-handoff-test-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			target := filepath.Join(dir, "Applications", "Renamed ERP.app")
			imageRoot := filepath.Join(dir, "image")
			src := filepath.Join(imageRoot, "obserp.app")
			version := futureUpdateVersion(t)
			id := "test.obserp.handoff." + filepath.Base(dir)[1:]
			run := func(name string, args ...string) {
				t.Helper()
				if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
					t.Fatalf("%s: %v %s", name, err, out)
				}
			}
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			for app, rev := range map[string]string{target: AppVersion, src: version} {
				slimApp(t, app)
				put(t, filepath.Join(app, "Contents/Resources/revision"), rev, 0o644)
				put(t, filepath.Join(app, "Contents/Info.plist"), fmt.Sprintf(`<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleExecutable</key><string>obserp</string><key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>%[2]s</string><key>CFBundleVersion</key><string>%[2]s</string><key>LSBackgroundOnly</key><true/></dict></plist>`, id, rev), 0o644)
				run("cp", self, filepath.Join(app, "Contents/MacOS/obserp"))
				run("cp", cli, filepath.Join(app, "Contents/MacOS/obserp-cli"))
				run("codesign", "--force", "--sign", "-", filepath.Join(app, "Contents/MacOS/obserp-cli"))
				run("codesign", "--force", "--sign", "-", app)
				run("codesign", "--verify", "--deep", "--strict", app)
			}
			if rollback {
				plist := filepath.Join(src, "Contents/Info.plist")
				run("plutil", "-replace", "CFBundleIdentifier", "-string", "ai.boombignose.harness", plist)
				run("codesign", "--force", "--sign", "-", src)
				run("codesign", "--verify", "--deep", "--strict", src)
				if matchingMacRelease(context.Background(), target, src, version) == nil {
					t.Fatal("accepted a correctly signed production identity for a QA application")
				}
				run("plutil", "-replace", "CFBundleIdentifier", "-string", id, plist)
				run("codesign", "--force", "--sign", "-", src)
			}
			if matchingMacRelease(context.Background(), target, src, AppVersion) == nil {
				t.Fatal("accepted an image whose signed version differs from the confirmed release")
			}
			dmg := filepath.Join(dir, MacOSAsset)
			run("hdiutil", "create", "-quiet", "-srcfolder", imageRoot, "-volname", filepath.Base(dir)[1:], dmg)
			hash, err := hashFile(dmg)
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/latest.json", func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"tag_name":"v%s"}`, version)
			})
			prefix := "/boombignose-v" + version + "/"
			mux.HandleFunc(prefix+MacOSAsset, func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, dmg) })
			mux.HandleFunc(prefix+SumsName, func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, "%s  %s\n", hash, MacOSAsset)
			})
			feed := httptest.NewTLSServer(mux)
			defer feed.Close()
			cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: feed.Certificate().Raw})
			put(t, filepath.Join(dir, "local-ca.pem"), string(cert), 0o600)
			data := filepath.Join(dir, "profile", "pg")
			record := filepath.Join(data, "business-record")
			put(t, record, "existing record", 0o600)
			exe := filepath.Join(target, "Contents/MacOS/obserp")
			run("/usr/bin/xattr", "-w", "test.obserp.root", "original", target)
			bookmark := filepath.Join(dir, "bookmark")
			run("/usr/bin/swift", "testdata/macos/bookmark.swift", "save", target, bookmark)
			before, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			old := exec.Command(exe)
			// RelaunchScript calls open through PATH; the stub records the call and starts
			// the fixture directly, so the test never asks Launch Services to open anything.
			tools := filepath.Join(dir, "tools")
			put(t, filepath.Join(tools, "open"), `#!/bin/sh
printf '%s\n' "$*" >> "$OBSERP_HANDOFF_FIXTURE/open-calls"
test "$#" = 1 || exit 2
"$1/Contents/MacOS/obserp" </dev/null >/dev/null 2>&1 &
`, 0o755)
			old.Env = append(os.Environ(), "PATH="+tools+":"+os.Getenv("PATH"), "OBSERP_HANDOFF_FIXTURE="+dir, "OBSERP_DATA="+data, FeedEnv+"="+feed.URL)
			old.Stderr = os.Stderr
			if err := old.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				os.WriteFile(filepath.Join(dir, "finish-shutdown"), nil, 0o600)
				os.WriteFile(filepath.Join(dir, "stop"), nil, 0o600)
			})
			if err := awaitFile(filepath.Join(dir, "graceful-quit")); err != nil {
				t.Fatal(err)
			}
			revPath := "Contents/Resources/revision"
			if rev, _ := os.ReadFile(filepath.Join(target, revPath)); string(rev) != AppVersion {
				t.Fatal("installation changed while old process still owned it")
			}
			want := version
			if rollback {
				staged, err := filepath.Glob(filepath.Join(filepath.Dir(target), ".obserp-update-*", "obserp.app", revPath))
				if err != nil || len(staged) != 1 {
					t.Fatalf("expected exactly one staged app: %v %v", staged, err)
				}
				put(t, staged[0], "broken seal", 0o644)
				want = AppVersion
			}
			put(t, filepath.Join(dir, "finish-shutdown"), "", 0o600)
			if err := old.Wait(); err != nil {
				t.Fatal(err)
			}
			ready := filepath.Join(dir, "reopened")
			if err := awaitFile(ready); err != nil {
				t.Fatal(err)
			}
			if rev, _ := os.ReadFile(ready); string(rev) != want {
				t.Fatalf("running revision %q, want %q", rev, want)
			}
			run("codesign", "--verify", "--deep", "--strict", target)
			after, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("installed .app inode before %d, after %d", before.Sys().(*syscall.Stat_t).Ino, after.Sys().(*syscall.Stat_t).Ino)
			if !os.SameFile(before, after) {
				t.Error("installed bundle directory identity changed")
			}
			if tag, err := exec.Command("/usr/bin/xattr", "-p", "test.obserp.root", target).Output(); err != nil || strings.TrimSpace(string(tag)) != "original" {
				t.Fatal("installed app directory metadata changed")
			}
			if calls, err := os.ReadFile(filepath.Join(dir, "open-calls")); err != nil || string(calls) != target+"\n" {
				t.Fatalf("relaunch must open the installed app exactly once: %q %v", calls, err)
			}
			run("/usr/bin/swift", "testdata/macos/bookmark.swift", "resolve", target, bookmark)
			launches, err := os.ReadFile(filepath.Join(dir, "launches"))
			lines := strings.Split(strings.TrimSpace(string(launches)), "\n")
			if err != nil || len(lines) != 2 {
				t.Fatalf("expected exactly two launches: %q %v", launches, err)
			}
			fields := strings.Split(lines[1], "\t")
			if lines[0] != fmt.Sprintf("%d\t%s\t%s\t%s\t%s", old.Process.Pid, AppVersion, exe, data, id) ||
				len(fields) != 5 || fields[1] != want || fields[2] != exe || fields[3] != data || fields[4] != id {
				t.Fatalf("wrong replacement identity: %s", lines[1])
			}
			pid, err := strconv.Atoi(fields[0])
			if err != nil || syscall.Kill(pid, 0) != nil || syscall.Kill(old.Process.Pid, 0) != syscall.ESRCH {
				t.Fatal("expected exactly one surviving fixture process")
			}
			if body, _ := os.ReadFile(record); string(body) != "existing record" {
				t.Fatal("business data changed")
			}
			t.Logf("old PID %d (%s), reopened PID %d (%s), bundle %s, install %s, profile %s", old.Process.Pid, AppVersion, pid, want, id, target, data)
			put(t, filepath.Join(dir, "stop"), "", 0o600)
			for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) != syscall.ESRCH; {
				if time.Now().After(deadline) {
					t.Fatal("fixture did not exit after verification")
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}

func TestMacAppRootMetadata(t *testing.T) {
	current, incoming := t.TempDir(), t.TempDir()
	attr := "test.obserp.packaging"
	set := func(path, value string) {
		t.Helper()
		if err := exec.Command("/usr/bin/xattr", "-w", attr, value, path).Run(); err != nil {
			t.Fatal(err)
		}
	}
	set(incoming, "candidate")
	if compatibleRootMetadata(current, incoming) == nil {
		t.Fatal("would discard incoming directory metadata")
	}
	set(current, "installed")
	if compatibleRootMetadata(current, incoming) == nil {
		t.Fatal("accepted conflicting directory metadata")
	}
	set(current, "candidate")
	if err := compatibleRootMetadata(current, incoming); err != nil {
		t.Fatal(err)
	}
}
