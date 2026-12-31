//go:build !windows

package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestNativeSupervisorChild(t *testing.T) {
	if os.Getenv("NATIVE_SUPERVISOR_CHILD") == "" {
		return
	}
	if os.Getenv("LISTEN_PID") == "self" {
		if err := os.Setenv("LISTEN_PID", strconv.Itoa(os.Getpid())); err != nil {
			t.Fatal(err)
		}
	}
	flag.CommandLine = flag.NewFlagSet("obserpd", flag.ExitOnError)
	os.Args = []string{"obserpd", "-memory-fixture", "-data-dir", os.Getenv("OBSERP_DATA")}
	main()
}

func nativeSupervisorChild(t *testing.T, extraEnv ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	t.Cleanup(cancel)
	data := t.TempDir()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeSupervisorChild$")
	child.Env = append([]string{
		"NATIVE_SUPERVISOR_CHILD=1", "HOME=" + data, "TMPDIR=" + os.TempDir(),
		"OBSERP_DATA=" + data, "OBSERP_TAILSCALE_CLI=" + filepath.Join(data, "no-tailscale"),
	}, extraEnv...)
	return child
}

func TestNativeSupervisorSendsReadyAndStopping(t *testing.T) {
	// The Unix sockaddr pathname limit is shorter than t.TempDir on macOS.
	dir, err := os.MkdirTemp("", "obnotify")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "state")
	manager, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	child := nativeSupervisorChild(t, "NOTIFY_SOCKET="+path)
	child.Stdout, child.Stderr = io.Discard, io.Discard
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})

	readState := func(want string) {
		t.Helper()
		if err := manager.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64)
		n, err := manager.Read(buf)
		if err != nil || string(buf[:n]) != want {
			t.Fatalf("notify = %q, %v, want %q", buf[:n], err, want)
		}
	}
	readState("READY=1")
	if err := child.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	readState("STOPPING=1")
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}

	// This fixture binds successfully but fails daemon initialization.
	blocked := filepath.Join(t.TempDir(), "file-instead-of-directory")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	failed := nativeSupervisorChild(t, "NOTIFY_SOCKET="+path, "OBSERP_SURFACE_MODE=harness",
		"OBSERPD_HARNESS_DB="+filepath.Join(blocked, "db"))
	if out, err := failed.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("obserpd initialization failed")) {
		t.Fatalf("failed initialization: %v\n%s", err, out)
	}
	if err := manager.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Read(make([]byte, 64)); !os.IsTimeout(err) {
		t.Fatalf("failed startup sent a datagram or read failed: %v", err)
	}
}
