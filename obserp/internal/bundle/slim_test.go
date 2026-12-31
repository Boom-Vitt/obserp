package bundle

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/backupcrypto"
)

func createSlimFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	writeSizedFile := func(rel string, size int) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("a"), size), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeSizedFile(exeName("obserpd"), 1024)
	for _, tool := range []string{"postgres", "initdb", "pg_ctl", "psql", "pg_dump", "pg_restore"} {
		writeSizedFile(filepath.Join("postgres", "bin", exeName(tool)), 512)
	}
	writeSizedFile(filepath.Join("audio", exeName("whisper-cli")), 256)
	return root
}

func TestSlimBundleValidationAndLegacyRuntimeRefusal(t *testing.T) {
	root := createSlimFixture(t)
	report, err := ValidateSlimBundle(root, MaxSlimBundleBytes)
	if err != nil {
		t.Fatalf("ValidateSlimBundle failed: %v", err)
	}
	if report.Layout.KernelBinary == "" || report.Layout.Postgres == "" || report.Layout.Audio == "" {
		t.Fatalf("incomplete SlimLayout discovered: %+v", report.Layout)
	}
	if report.SavedBytes <= 1000*1024*1024 {
		t.Fatalf("expected >1000 MiB saved vs 1.40 GB legacy baseline, got %d bytes", report.SavedBytes)
	}

	// Enforce budget cap fail-closed.
	if _, err := ValidateSlimBundle(root, 100); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}

	// Inject each legacy runtime and confirm fail-closed ErrLegacyRuntimePresent.
	for _, legacy := range []string{exeName("node"), filepath.Join("erp", "server.js"), filepath.Join("postgrest", exeName("postgrest")), filepath.Join("auth", exeName("auth"))} {
		badRoot := createSlimFixture(t)
		target := filepath.Join(badRoot, legacy)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("legacy"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := DiscoverSlim(badRoot); !errors.Is(err, ErrLegacyRuntimePresent) {
			t.Fatalf("legacy artifact %s not refused: %v", legacy, err)
		}
	}
}

func TestSlimBundleColdBackupRestoreCompatibility(t *testing.T) {
	// Proves backupcrypto encrypt/restore payload works in pure Go without Node/PostgREST/GoTrue.
	sqlDump := strings.Repeat("CREATE TABLE public.ledger (id uuid, net_satang bigint);\n", 16)
	passphrase := "alpha-bravo-charlie-delta-backup-pass"
	var encrypted bytes.Buffer
	if err := backupcrypto.Encrypt(&encrypted, strings.NewReader(sqlDump), passphrase); err != nil {
		t.Fatalf("backupcrypto.Encrypt failed: %v", err)
	}
	var restored bytes.Buffer
	if err := backupcrypto.Decrypt(&restored, &encrypted, passphrase); err != nil {
		t.Fatalf("backupcrypto.Decrypt failed: %v", err)
	}
	if restored.String() != sqlDump {
		t.Fatal("cold backup/restore round-trip content mismatch")
	}
}

func TestDiscoverAndERPCommandSupportSlimObserpd(t *testing.T) {
	root := createSlimFixture(t)
	layout, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover failed on slim bundle: %v", err)
	}
	wantObserpd := filepath.Join(root, exeName("obserpd"))
	if layout.Obserpd != wantObserpd || layout.Node != "" || layout.Server != "" {
		t.Fatalf("unexpected slim Layout: %+v", layout)
	}
	if !Valid(root) {
		t.Fatal("Valid(slimRoot) returned false")
	}
	if got, want := PostgresBinDir(root), filepath.Join(root, "postgres", "bin"); got != want {
		t.Fatalf("PostgresBinDir(slimRoot) = %q, want %q", got, want)
	}

	cmd, err := ERPCommand(layout, "http://127.0.0.1:3100", []string{"OPENROUTER_API_KEY=drop-me", "PATH=/usr/bin"})
	if err != nil {
		t.Fatalf("ERPCommand(slim) failed: %v", err)
	}
	if cmd.Name != wantObserpd || len(cmd.Args) != 2 || cmd.Args[0] != "-listen" || cmd.Args[1] != "127.0.0.1:3100" {
		t.Fatalf("unexpected slim ERPCommand: %+v", cmd)
	}
	if err := allowedBundleCommand(cmd); err != nil {
		t.Fatalf("allowedBundleCommand rejected valid slim obserpd command: %v", err)
	}
	if strings.Contains(strings.Join(cmd.Env, "\n"), "OPENROUTER") {
		t.Fatal("cloud key leaked into slim obserpd env")
	}

	// Refuse non-loopback or arbitrary flags on obserpd.
	for _, badArgs := range [][]string{
		{"-listen", "0.0.0.0:3100"},
		{"-listen", "evil.example:3100"},
		{"-eval", "something"},
		{"-listen", "127.0.0.1:3100", "-extra"},
	} {
		if err := allowedBundleCommand(Command{Name: wantObserpd, Args: badArgs}); err == nil {
			t.Fatalf("allowedBundleCommand accepted unsafe obserpd args: %v", badArgs)
		}
	}
}

func TestEnsureERPUseBundledSlimObserpd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture runtime is a shell script")
	}
	root := t.TempDir()
	obserpdPath := filepath.Join(root, exeName("obserpd"))
	script := `#!/bin/sh
exec python3 -c '
import http.server, os
class Health(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/api/health":
            open("health-checked", "w").close()
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"{\"ok\":true,\"app\":\"boombignose-erp\"}")
http.server.HTTPServer(("127.0.0.1", int(os.environ["PORT"])), Health).serve_forever()
'
`
	if err := os.WriteFile(obserpdPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	layout, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	raw := "http://127.0.0.1:" + strconv.Itoa(port)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var kill func()
	err = EnsureERP(ctx, layout, raw, []string{"PATH=" + os.Getenv("PATH")}, func(cmd Command) (func() error, func(), error) {
		if cmd.Name != obserpdPath || strings.Join(cmd.Args, " ") != "-listen 127.0.0.1:"+strconv.Itoa(port) {
			t.Errorf("unexpected command: %+v", cmd)
		}
		wait, stop, startErr := defaultRunner(cmd)
		kill = stop
		return wait, stop, startErr
	})
	if kill != nil {
		kill()
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "health-checked")); err != nil {
		t.Fatal("launcher returned before checking the kernel health endpoint")
	}
}
