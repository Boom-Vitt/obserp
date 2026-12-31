package launch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAddr(t *testing.T) {
	got, err := Addr("http://127.0.0.1:3100")
	if err != nil || got != "127.0.0.1:3100" {
		t.Fatalf("addr: %q %v", got, err)
	}
	if _, err := Addr("http://127.0.0.1"); err == nil {
		t.Fatal("url without a port must be refused")
	}
}

func TestListening(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	up, err := Listening("http://" + ln.Addr().String())
	if err != nil || !up {
		t.Fatalf("expected a listener: %v %v", up, err)
	}
	_ = ln.Close()
	up, err = Listening("http://" + ln.Addr().String())
	if err != nil || up {
		t.Fatalf("closed port: %v %v", up, err)
	}
}

func TestWaitUntil(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	n := 0
	err := WaitUntil(ctx, 10*time.Millisecond, func() bool {
		n++
		return n == 2
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	exited <- errors.New("build failed")
	err = WaitUntil(context.Background(), time.Hour, func() bool { return false }, exited)
	if err == nil || !strings.Contains(err.Error(), "build failed") {
		t.Fatal(err)
	}
}

func TestEnsureReportsNotRunning(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	raw := "http://" + ln.Addr().String()
	_ = ln.Close()
	if err := Ensure(context.Background(), raw); !errors.Is(err, ErrNotRunning) || !strings.Contains(err.Error(), "pnpm start") {
		t.Fatal(err)
	}
}

func TestEnsureSkipsStartWhenListening(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	err = Ensure(context.Background(), "http://"+ln.Addr().String())
	if err == nil || !strings.Contains(err.Error(), "already in use") || !strings.Contains(err.Error(), ln.Addr().String()) {
		t.Fatal(err)
	}
}

func TestEnsureKeepsAHealthyERP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"app":"boombignose-erp"}`))
	}))
	defer srv.Close()
	err := Ensure(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
}

func TestReadyRetriesASlowServer(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits < 3 {
			http.Error(w, "compiling", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"app":"boombignose-erp"}`))
	}))
	defer srv.Close()
	ok, err := Ready(context.Background(), srv.URL)
	if err != nil || !ok || hits != 3 {
		t.Fatalf("ok=%v err=%v hits=%d", ok, err, hits)
	}
}

func TestReadyGivesUpOnAForeignServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not the erp</html>"))
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	ok, err := Ready(ctx, srv.URL)
	if err != nil || ok || time.Since(start) > 2*time.Second {
		t.Fatalf("ok=%v err=%v after %s", ok, err, time.Since(start))
	}
}

func TestEnsureRefusesAnotherServerThatAnswersOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	err := Ensure(context.Background(), srv.URL)
	if err == nil || !strings.Contains(err.Error(), "ถูกโปรแกรมอื่นใช้อยู่") {
		t.Fatal(err)
	}
}
