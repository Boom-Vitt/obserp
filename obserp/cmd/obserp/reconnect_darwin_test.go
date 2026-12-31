//go:build desktop && darwin

package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHiddenWindowOverrideExcludedFromProductionBuild(t *testing.T) {
	out, err := exec.Command("go", "list", "-tags", "desktop production",
		"-f", "{{.GoFiles}} {{.CgoFiles}} {{.MFiles}}", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "hidden_window_test_darwin") {
		t.Fatalf("test-only hidden window override leaked into production file list: %s", out)
	}
}

func TestReconnectDelegateSelftest(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "reconnect-selftest")
	out, err := exec.Command("clang", "-Wall", "-Werror", "-DOBSERP_RECONNECT_SELFTEST",
		"-framework", "AppKit", "-framework", "Foundation", "-framework", "WebKit",
		"-framework", "UniformTypeIdentifiers",
		"reconnect_darwin.m", "-o", bin).CombinedOutput()
	if err != nil {
		t.Fatalf("clang selftest build failed: %v\n%s", err, out)
	}
	out, err = exec.Command(bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("selftest failed: %v out=%q", err, out)
	}
}

func TestDesktopShellRecoversFromMidLoadRestartAndConnectionErrors(t *testing.T) {
	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "ObserpHiddenTest.app")
	contents := filepath.Join(appDir, "Contents")
	bin := filepath.Join(contents, "MacOS", "obserp-hidden-test")
	if err := os.MkdirAll(filepath.Dir(bin), 0700); err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.Command("go", "build", "-tags", "desktop production obserp_test_hidden", "-o", bin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build hidden test bundle: %v\n%s", err, out)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>test.obserp.reconnect.%d</string>
  <key>CFBundleExecutable</key><string>obserp-hidden-test</string>
  <key>CFBundleName</key><string>obserp-hidden-test</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSUIElement</key><true/>
</dict></plist>`, time.Now().UnixNano())
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("codesign", "--force", "--sign", "-", appDir).CombinedOutput(); err != nil {
		t.Fatalf("codesign test bundle: %v\n%s", err, out)
	}

	var abortNext atomic.Bool
	var bootstrapped atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"app":"boombignose-erp"}`))
	})
	mux.HandleFunc("/auth/bootstrap", func(w http.ResponseWriter, r *http.Request) {
		if !bootstrapped.CompareAndSwap(false, true) {
			http.Error(w, "bootstrap already consumed", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     "obserp_sess",
			Value:    "owner-1",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if abortNext.CompareAndSwap(true, false) {
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijacker", http.StatusInternalServerError)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			_, _ = rw.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: 40000\r\nCache-Control: no-store\r\n\r\n<!doctype html><html><body>")
			_ = rw.Flush()
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetLinger(0)
			}
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if c, err := r.Cookie("obserp_sess"); err == nil && c.Value == "owner-1" {
			_, _ = w.Write([]byte(`<!doctype html><html><body style="background:#f4efe4"><h1>SESSION_OK</h1></body></html>`))
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><html><body><h1>SIGN_IN_PAGE</h1></body></html>`))
	})

	var mu sync.Mutex
	var srv *http.Server
	var ln net.Listener
	startAt := func(listenAddr string) string {
		l, err := net.Listen("tcp", listenAddr)
		if err != nil {
			t.Fatalf("listen %s: %v", listenAddr, err)
		}
		s := &http.Server{Handler: mux}
		mu.Lock()
		ln = l
		srv = s
		mu.Unlock()
		go func() { _ = s.Serve(l) }()
		return l.Addr().String()
	}
	stopServer := func() {
		mu.Lock()
		s, l := srv, ln
		srv, ln = nil, nil
		mu.Unlock()
		if s != nil {
			_ = s.Close()
		}
		if l != nil {
			_ = l.Close()
		}
	}
	t.Cleanup(stopServer)

	addr := startAt("127.0.0.1:0")
	appOrigin := "http://" + addr

	diagLog := filepath.Join(tmp, "diag.log")
	cmdDir := filepath.Join(tmp, "cmd")
	if err := os.MkdirAll(cmdDir, 0700); err != nil {
		t.Fatal(err)
	}
	shellCmd := exec.Command(bin)
	shellCmd.Env = append(os.Environ(),
		"OBSERP_TEST_HIDDEN=1",
		"OBSERP_DIAG_LOG="+diagLog,
		"OBSERP_DIAG_CMD_DIR="+cmdDir,
		"OBSERP_ERP_URL="+appOrigin+"/auth/bootstrap",
		"OBSERP_DATA="+filepath.Join(tmp, "data"),
		"OBSERP_TAILSCALE_CLI=none",
		"HOME="+filepath.Join(tmp, "home"),
	)
	if err := os.MkdirAll(filepath.Join(tmp, "home"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := shellCmd.Start(); err != nil {
		t.Fatalf("start hidden shell: %v", err)
	}
	t.Cleanup(func() {
		if shellCmd.Process != nil {
			_ = shellCmd.Process.Kill()
		}
		_ = shellCmd.Wait()
	})

	readLog := func() string {
		b, _ := os.ReadFile(diagLog)
		txt := string(b)
		if strings.Contains(txt, "vis=1") {
			t.Fatalf("test shell window became visible:\n%s", txt)
		}
		return txt
	}
	waitLog := func(timeout time.Duration, desc string, match func(tail string) bool, from int) int {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			txt := readLog()
			if len(txt) > from && match(txt[from:]) {
				return len(txt)
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; log:\n%s", desc, readLog())
		return 0
	}

	// 1. Wait for authenticated initial page load with hidden window.
	pos := waitLog(15*time.Second, "initial SESSION_OK", func(tail string) bool {
		return strings.Contains(tail, "SESSION_OK")
	}, 0)

	// 1b. A -1004 connection failure to another loopback port must not retry.
	otherLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve closed loopback port: %v", err)
	}
	otherAddr := otherLn.Addr().String()
	_ = otherLn.Close()
	otherURL := "http://" + otherAddr + "/"
	if err := os.WriteFile(filepath.Join(cmdDir, "js.cmd"),
		[]byte(fmt.Sprintf(`window.location.assign(%q);`, otherURL)), 0600); err != nil {
		t.Fatal(err)
	}
	pos = waitLog(5*time.Second, "single -1004 on other loopback port", func(tail string) bool {
		return strings.Contains(tail, "didFailProvisionalNavigation domain=NSURLErrorDomain code=-1004 failingURL="+otherURL)
	}, pos)
	time.Sleep(1500 * time.Millisecond)
	txt := readLog()
	if got := strings.Count(txt, "didStartProvisionalNavigation url="+otherURL); got != 1 {
		t.Fatalf("expected 1 attempt for non-app loopback port %s, got %d:\n%s", otherURL, got, txt)
	}
	if got := strings.Count(txt, "failingURL="+otherURL); got != 1 {
		t.Fatalf("expected 1 -1004 for non-app loopback port %s, got %d:\n%s", otherURL, got, txt)
	}

	// 2. Abort a reload mid-response (-1005), then take the server down (-1004 retries).
	abortNext.Store(true)
	if err := os.WriteFile(filepath.Join(cmdDir, "reload.cmd"), []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	pos = waitLog(8*time.Second, "-1005 didFailNavigation", func(tail string) bool {
		return strings.Contains(tail, "didFailNavigation domain=NSURLErrorDomain code=-1005")
	}, pos)

	stopServer()
	pos = waitLog(5*time.Second, "-1004 provisional retry failure while down", func(tail string) bool {
		return strings.Contains(tail, "didFailProvisionalNavigation domain=NSURLErrorDomain code=-1004")
	}, pos)

	// 3. Restart the listener on the same address and verify automatic recovery within 10s.
	_ = startAt(addr)
	waitLog(10*time.Second, "automatic recovery to SESSION_OK after server restart", func(tail string) bool {
		if strings.Contains(tail, "SIGN_IN_PAGE") {
			t.Fatalf("lost authenticated session and fell back to sign-in:\n%s", tail)
		}
		return strings.Contains(tail, "NAV didFinishNavigation url="+appOrigin+"/") &&
			strings.Contains(tail, "SESSION_OK")
	}, pos)
}
