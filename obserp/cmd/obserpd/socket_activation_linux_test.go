package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNativeSystemdActivation(t *testing.T) {
	owner, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	file, err := owner.File()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	addr := owner.Addr().String()
	for _, tc := range []struct{ pid, count, want string }{
		{"1", "1", "address already in use"},
		{"self", "2", "requires exactly one listener"},
	} {
		child := nativeSupervisorChild(t, "LISTEN_PID="+tc.pid, "LISTEN_FDS="+tc.count, "OBSERPD_LISTEN="+addr)
		child.ExtraFiles = []*os.File{file}
		if out, err := child.CombinedOutput(); err == nil || !bytes.Contains(out, []byte(tc.want)) {
			t.Fatalf("pid %s count %s: %v\n%s", tc.pid, tc.count, err, out)
		}
	}
	wrong, err := os.CreateTemp(t.TempDir(), "fd")
	if err != nil {
		t.Fatal(err)
	}
	defer wrong.Close()
	invalid := nativeSupervisorChild(t, "LISTEN_PID=self", "LISTEN_FDS=1")
	invalid.ExtraFiles = []*os.File{wrong}
	if out, err := invalid.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("not a listening socket")) {
		t.Fatalf("invalid activation descriptor: %v\n%s", err, out)
	}

	child := nativeSupervisorChild(t, "LISTEN_PID=self", "LISTEN_FDS=1", "OBSERPD_LISTEN="+addr)
	child.ExtraFiles = []*os.File{file}
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() || scanner.Text() != "READY http://"+addr {
		t.Fatalf("inherited socket readiness = %q, %v", scanner.Text(), scanner.Err())
	}
	checkActivatedHTTP(t, addr)
	if err := child.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestNativeSystemdRejectsInheritedPublicSocketWithoutTLS(t *testing.T) {
	// Keep the wildcard descriptor off external interfaces before binding: prefer a
	// locked drop-all filter, and fall back to binding to "lo" (unprivileged since
	// Linux 5.7) when unprivileged socket filters return EPERM.
	listen := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var filterErr error
		err := raw.Control(func(fd uintptr) {
			instruction := unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K}
			filter := unix.SockFprog{Len: 1, Filter: &instruction}
			filterErr = unix.SetsockoptSockFprog(int(fd), unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &filter)
			if filterErr == nil {
				filterErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_LOCK_FILTER, 1)
			}
			if errors.Is(filterErr, unix.EPERM) {
				filterErr = unix.BindToDevice(int(fd), "lo")
			}
		})
		if err != nil {
			return err
		}
		return filterErr
	}}
	owner, err := listen.Listen(context.Background(), "tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	file, err := owner.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	child := nativeSupervisorChild(t, "LISTEN_PID=self", "LISTEN_FDS=1", "OBSERPD_LISTEN=127.0.0.1:0")
	child.ExtraFiles = []*os.File{file}
	if out, err := child.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("refusing non-loopback HTTP listener without TLS")) || bytes.Contains(out, []byte("READY ")) {
		t.Fatalf("public listener startup: %v\n%s", err, out)
	}
}
