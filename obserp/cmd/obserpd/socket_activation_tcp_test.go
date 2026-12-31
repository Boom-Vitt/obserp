//go:build linux || (darwin && !ios)

package main

import (
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/kernel"
)

func TestNativeAdoptTCPDescriptor(t *testing.T) {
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
	fd, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := takeActivatedTCPListener(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.Addr().String() != owner.Addr().String() {
		t.Fatalf("adopted %s instead of %s", ln.Addr(), owner.Addr())
	}
	handler, err := kernel.NewServer(kernel.Config{AllowedHosts: []string{"127.0.0.1"}})
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	defer server.Close()
	go func() { _ = server.Serve(ln) }()
	checkActivatedHTTP(t, owner.Addr().String())
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}

	// Closing the daemon's duplicate leaves the manager's socket accepting.
	if err := owner.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	peer, err := net.DialTimeout("tcp", owner.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	accepted, err := owner.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = accepted.Close()

	// An open descriptor is insufficient. The descriptor must accept TCP.
	wrong, err := os.CreateTemp(t.TempDir(), "fd")
	if err != nil {
		t.Fatal(err)
	}
	defer wrong.Close()
	wrongFD, err := syscall.Dup(int(wrong.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if ln, err := takeActivatedTCPListener(wrongFD); err == nil {
		_ = ln.Close()
		t.Fatal("accepted a regular file")
	}
}

func checkActivatedHTTP(t *testing.T, addr string) {
	t.Helper()
	transport := &http.Transport{DisableKeepAlives: true}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != `{"ok":true,"kernel":"obserpd"}` || err != nil {
		t.Fatalf("inherited HTTP response = %d %q, %v", resp.StatusCode, body, err)
	}
}
