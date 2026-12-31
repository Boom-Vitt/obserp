package main

import (
	"context"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type recoveryTransport func(*http.Request) (*http.Response, error)

func (f recoveryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMobileServerRecovery(t *testing.T) {
	const origin = "https://mac.example.ts.net"
	const old = "https://previous.example.ts.net"
	m := &MobileInstance{dataDir: t.TempDir(), serverOrigin: old}
	requests := 0
	status := 302
	body := `{"ok":true,"kernel":"obserpd"}`
	link := &mobileAILink{inst: m, client: &http.Client{Transport: recoveryTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.String() != origin+"/healthz" || r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected probe")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Location": []string{"https://other.invalid"}}}, nil
	}), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, s := range []string{"", "http://mac.example.ts.net", origin + "/api", origin + "?token=no", origin + "#", origin + ":3443", origin + ".evil", "https://a..ts.net", "https://u@mac.example.ts.net", "https://-bad.tail.ts.net"} {
		if _, err := link.reconnect(context.Background(), s); err == nil {
			t.Fatal("accepted invalid candidate")
		}
	}
	m.reconnectMu.Lock()
	if _, err := link.reconnect(context.Background(), origin); err == nil {
		t.Fatal("overlapping change accepted")
	}
	m.reconnectMu.Unlock()
	if requests != 0 {
		t.Fatal("contacted invalid candidate")
	}
	file := filepath.Join(m.dataDir, tailscaleServerOriginFilename)
	if err := os.WriteFile(file, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := link.reconnect(context.Background(), origin); err == nil || requests != 1 {
		t.Fatal("redirect accepted")
	}
	status = 200
	body = `{"ok":true}`
	if _, err := link.reconnect(context.Background(), origin); err == nil {
		t.Fatal("unidentified service accepted")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != old || m.getServerOrigin() != old {
		t.Fatal("failed probe changed server")
	}
	body = `{"ok":true,"kernel":"obserpd"}`
	dir := m.dataDir
	m.dataDir = file
	if _, err := link.reconnect(context.Background(), origin); err == nil || m.getServerOrigin() != old {
		t.Fatal("failed persistence changed server")
	}
	m.dataDir = dir
	if got, err := link.reconnect(context.Background(), origin); err != nil || got != origin {
		t.Fatal(got, err)
	}
	if data, err := os.ReadFile(file); err != nil || strings.TrimSpace(string(data)) != origin || m.getServerOrigin() != origin {
		t.Fatal("new server not persisted")
	}
}

func TestPhoneAddressLocalVerifiedOnly(t *testing.T) {
	const base = "http://127.0.0.1:3100"
	rt := &daemonRuntime{listenOrigin: base}
	cli := filepath.Join(t.TempDir(), "tailscale")
	rt.env.TailscaleCLI = bundle.TailscaleCLI(cli)
	if err := os.WriteFile(cli, []byte(`#!/bin/sh
case "$1" in
status) echo '{"BackendState":"Running","Self":{"Online":true,"DNSName":"mac.example.ts.net."}}';;
serve) echo '{"TCP":{"443":{"HTTPS":true}},"Web":{"mac.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:3100"}}}}}';;
*)exit 1;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		base, source, forwarded string
		want                    int
	}{
		{base, base, "", 200},
		{base, "http://localhost:3100", "", 200},
		{base, "http://localhost:3201", "", 404},
		{base, "https://mac.example.ts.net", "", 404},
		{base, base, "100.64.1.1", 404},
		{"http://127.0.0.1:3201", "http://127.0.0.1:3201", "", 503},
	} {
		rt.listenOrigin = tc.base
		req := httptest.NewRequest("POST", tc.source+"/api/mobile/phone-address", nil)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Header.Set("Origin", tc.source)
		req.Header.Set("X-Forwarded-For", tc.forwarded)
		w := httptest.NewRecorder()
		rt.handlePhoneAddress(w, req)
		if w.Code != tc.want || strings.Contains(w.Body.String(), "mac.example.ts.net") != (tc.want == 200) {
			t.Fatalf("wrong backend reported: %d, want %d", w.Code, tc.want)
		}
	}
}
