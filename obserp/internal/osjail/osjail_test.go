package osjail

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPolicyValidationAndSBPLRendering(t *testing.T) {
	for _, bad := range []Policy{
		{},
		{DenyPaths: []string{"relative/path"}},
		{DenyPaths: []string{`/abs/bad")path`}},
		{DenyPaths: []string{"/abs/good"}, ReadOnlyPaths: []string{"/bad\nline"}},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("policy %+v unexpectedly passed Validate: %v", bad, err)
		}
	}

	sbpl, err := RenderSeatbeltSBPL(Policy{
		DenyPaths:     []string{"/var/db/boombignose-data"},
		ReadOnlyPaths: []string{"/opt/models"},
	})
	if err != nil {
		t.Fatalf("RenderSeatbeltSBPL failed: %v", err)
	}
	for _, want := range []string{
		`(deny file-read* (subpath "/var/db/boombignose-data"))`,
		`(deny file-write* (subpath "/var/db/boombignose-data"))`,
		`(deny file-write* (subpath "/opt/models"))`,
		`(deny network-outbound (remote ip "*:*"))`,
		`(allow network-outbound (remote ip "localhost:*"))`,
	} {
		if !strings.Contains(sbpl, want) {
			t.Fatalf("SBPL missing %q:\n%s", want, sbpl)
		}
	}
}

func TestDarwinSeatbeltBlocksDataAndWAN(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS Seatbelt live test")
	}
	root := t.TempDir()
	secretDir := filepath.Join(root, "secret")
	modelDir := filepath.Join(root, "models")
	if err := os.MkdirAll(secretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(secretDir, "ledger.txt")
	modelFile := filepath.Join(modelDir, "weights.gguf")
	if err := os.WriteFile(secretFile, []byte("SECRET_ERP_ROW_999"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelFile, []byte("GGUF_MODEL_OK"), 0o644); err != nil {
		t.Fatal(err)
	}

	pol := Policy{
		DenyPaths:          []string{secretDir},
		ReadOnlyPaths:      []string{modelDir},
		AllowLoopbackPorts: []uint16{18080},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Reading allowlisted read-only model file succeeds.
	readModelCmd, err := Command(ctx, pol, "/bin/cat", modelFile)
	if err != nil {
		t.Fatal(err)
	}
	out, err := readModelCmd.CombinedOutput()
	if err != nil || string(out) != "GGUF_MODEL_OK" {
		t.Fatalf("expected model read to succeed, err=%v out=%q", err, out)
	}

	// 2. Compromised child reading OBSERP_DATA secret directory is denied by kernel.
	readSecretCmd, err := Command(ctx, pol, "/bin/cat", secretFile)
	if err != nil {
		t.Fatal(err)
	}
	out, err = readSecretCmd.CombinedOutput()
	if err == nil || bytes.Contains(out, []byte("SECRET_ERP_ROW_999")) {
		t.Fatalf("Seatbelt failed to block secret read: err=%v out=%q", err, out)
	}

	// 3. Writing to read-only model directory is denied by kernel.
	writeModelCmd, err := Command(ctx, pol, "/bin/sh", "-c", `echo pwned > "$1"`, "sh", filepath.Join(modelDir, "pwn.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeModelCmd.Run(); err == nil {
		t.Fatal("Seatbelt failed to block write into ReadOnlyPaths")
	}

	// 4. Outbound network connect to 1.1.1.1:443 fails with EPERM while loopback succeeds.
	netCmd, err := Command(ctx, pol, "/usr/bin/python3", "-c", `
import socket, sys
s = socket.socket()
s.settimeout(2)
try:
    s.connect(("1.1.1.1", 443))
    print("WAN_ALLOWED")
    sys.exit(2)
except PermissionError:
    print("WAN_EPERM")
srv = socket.socket()
srv.bind(("127.0.0.1", 0))
srv.listen(1)
p = srv.getsockname()[1]
cli = socket.create_connection(("127.0.0.1", p), 2)
acc, _ = srv.accept()
acc.close()
cli.close()
srv.close()
print("LOOPBACK_OK")
`)
	if err != nil {
		t.Fatal(err)
	}
	out, err = netCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "WAN_EPERM") || !strings.Contains(string(out), "LOOPBACK_OK") {
		t.Fatalf("Seatbelt network confinement unexpected result: err=%v out=%q", err, out)
	}
}
