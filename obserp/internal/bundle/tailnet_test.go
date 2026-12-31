package bundle

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestERPCommandTrustsVerifiedServeWithoutNewEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	isolate := t.TempDir()
	cli := filepath.Join(isolate, "tailscale")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\ncase \"$1\" in\n status) cat \"$BBN_TEST_TS_STATUS\";;\n serve) cat \"$BBN_TEST_TS_SERVE\";;\n *) exit 1;;\nesac\n"), 0700); err != nil {
		t.Fatal(err)
	}
	// Prime macOS vnode policy evaluation on the freshly written script before
	// subtests exercise TailnetOrigin's 3-second CLI deadline under CI load.
	_ = tailscaleCommand(context.Background(), cli, "warmup").Run()
	t.Setenv("OBSERP_TAILSCALE_CLI", cli)
	t.Setenv("BBN_TEST_TS_STATUS", filepath.Join(isolate, "status.json"))
	t.Setenv("BBN_TEST_TS_SERVE", filepath.Join(isolate, "serve.json"))
	mapping := serveWith("443", "http://127.0.0.1:3100")
	other := serveWith("8443", "http://127.0.0.1:8765")
	mapping.TCP["8443"] = other.TCP["8443"]
	mapping.Web["erp.tailnet.ts.net:8443"] = other.Web["erp.tailnet.ts.net:8443"]
	for _, tc := range []struct {
		name, backend, origin string
		offline, funnel, want bool
	}{
		{"ERP 443 with unrelated 8443 mapping", "http://127.0.0.1:3100", "https://erp.tailnet.ts.net", false, false, true},
		{"dedicated ERP 8443", "http://127.0.0.1:8765", "https://erp.tailnet.ts.net:8443", false, false, true},
		{"other backend", "http://127.0.0.1:3110", "https://erp.tailnet.ts.net", false, false, false},
		{"different configured origin", "http://127.0.0.1:3100", "https://other.tailnet.ts.net", false, false, false},
		{"offline", "http://127.0.0.1:3100", "https://erp.tailnet.ts.net", true, false, false},
		{"public Funnel", "http://127.0.0.1:3100", "https://erp.tailnet.ts.net", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedPorts(t)
			t.Setenv("OBSERP_PUBLIC_ORIGIN", tc.origin)
			status := tsStatusFor("Running", !tc.offline, "erp.tailnet.ts.net.")
			mapping.AllowFunnel = map[string]bool{"erp.tailnet.ts.net:443": tc.funnel}
			for path, value := range map[string]any{os.Getenv("BBN_TEST_TS_STATUS"): status, os.Getenv("BBN_TEST_TS_SERVE"): mapping} {
				body, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, body, 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, backend := range []string{tc.backend, strings.Replace(tc.backend, "127.0.0.1", "localhost", 1)} {
				cmd, err := ERPCommand(Layout{Node: "/bundle/node", Server: "/bundle/erp/server.js"}, backend, []string{"OBSERP_NATIVE=1"})
				if err != nil {
					t.Fatal(err)
				}
				got := slices.Contains(cmd.Env, "OBSERP_AUTH_TRUST_PROXY=loopback")
				if got != tc.want {
					t.Fatalf("verified Serve trust = %v, want %v (no new owner env)", got, tc.want)
				}
				if !strings.Contains(strings.Join(cmd.Env, "\n"), "OBSERP_AUTH_PROXY_TOKEN=") {
					t.Fatal("authenticated gateway hop missing")
				}
			}
		})
	}
}

func TestTailscaleCommandEnvironment(t *testing.T) {
	for _, parentFlag := range []string{"", "0"} {
		t.Run("parent flag "+parentFlag, func(t *testing.T) {
			t.Setenv("TAILSCALE_BE_CLI", parentFlag)
			if parentFlag == "" {
				if err := os.Unsetenv("TAILSCALE_BE_CLI"); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("BBN_TAILSCALE_TEST", "inherited")
			cli := "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
			cmd := tailscaleCommand(context.Background(), cli, "status", "--json")
			if !slices.Contains(cmd.Env, "TAILSCALE_BE_CLI=1") || cmd.Env[len(cmd.Env)-1] != "TAILSCALE_BE_CLI=1" {
				t.Fatal("the command must force CLI mode after the inherited environment")
			}
			if !slices.Contains(cmd.Env, "BBN_TAILSCALE_TEST=inherited") {
				t.Fatal("the command must preserve unrelated inherited environment variables")
			}
			if cmd.Path != cli || !reflect.DeepEqual(cmd.Args, []string{cli, "status", "--json"}) {
				t.Fatal("the command must preserve the CLI path and arguments")
			}
		})
	}
}

func tsStatusFor(state string, online bool, dns string) tsStatus {
	var s tsStatus
	s.BackendState = state
	s.Self.Online = online
	s.Self.DNSName = dns
	return s
}

func serveWith(port, proxy string) tsServe {
	var s tsServe
	s.TCP = map[string]struct {
		HTTPS bool `json:"HTTPS"`
	}{port: {HTTPS: true}}
	s.Web = map[string]struct {
		Handlers map[string]struct {
			Proxy string `json:"Proxy"`
		} `json:"Handlers"`
	}{"erp.tailnet.ts.net:" + port: {Handlers: map[string]struct {
		Proxy string `json:"Proxy"`
	}{"/": {Proxy: proxy}}}}
	return s
}

func TestVerifiedTailnetOriginMirrorsERPReadiness(t *testing.T) {
	backend := "http://127.0.0.1:3128"
	running := tsStatusFor("Running", true, "erp.tailnet.ts.net.")

	if origin, reason := verifiedTailnetOrigin(running, serveWith("443", backend), backend); origin != "https://erp.tailnet.ts.net" || reason != "" {
		t.Fatalf("a verified private mapping must be ready, got %q %q", origin, reason)
	}
	// A dedicated port keeps another service and its Funnel untouched.
	if origin, _ := verifiedTailnetOrigin(running, serveWith("8443", backend), backend); origin != "https://erp.tailnet.ts.net:8443" {
		t.Fatalf("dedicated port mapping must be ready, got %q", origin)
	}
	for name, tc := range map[string]struct {
		status tsStatus
		serve  tsServe
		want   string
	}{
		"not running":    {tsStatusFor("NeedsLogin", true, "erp.tailnet.ts.net."), serveWith("443", backend), ""},
		"offline":        {tsStatusFor("Running", false, "erp.tailnet.ts.net."), serveWith("443", backend), ""},
		"foreign dns":    {tsStatusFor("Running", true, "erp.public.example."), serveWith("443", backend), ""},
		"other backend":  {running, serveWith("443", "http://127.0.0.1:9000"), ""},
		"no serve":       {running, tsServe{}, ""},
		"public backend": {running, serveWith("443", "https://erp.example.test"), ""},
	} {
		if origin, _ := verifiedTailnetOrigin(tc.status, tc.serve, backend); origin != tc.want {
			t.Errorf("%s: DNS or an unrelated service must not read as ready, got %q", name, origin)
		}
	}
	// Funnel and two private front doors are never advertised as one connection.
	funnel := serveWith("443", backend)
	funnel.AllowFunnel = map[string]bool{"erp.tailnet.ts.net:443": true}
	if origin, _ := verifiedTailnetOrigin(running, funnel, backend); origin != "" {
		t.Errorf("a public Funnel mapping must not be ready, got %q", origin)
	}
	two := serveWith("443", backend)
	entry := two.Web["erp.tailnet.ts.net:8443"]
	entry.Handlers = map[string]struct {
		Proxy string `json:"Proxy"`
	}{"/": {Proxy: backend}}
	two.TCP["8443"] = struct {
		HTTPS bool `json:"HTTPS"`
	}{HTTPS: true}
	two.Web["erp.tailnet.ts.net:8443"] = entry
	if origin, _ := verifiedTailnetOrigin(running, two, backend); origin != "" {
		t.Errorf("ambiguous front doors must not be ready, got %q", origin)
	}
}

func TestLoopbackOriginGuard(t *testing.T) {
	if !loopbackOrigin("http://127.0.0.1:3100") {
		t.Fatal("a loopback ERP origin must be accepted")
	}
	for _, bad := range []string{"", "http://192.168.1.5:3100", "https://erp.example.test", "http://127.0.0.1", "http://127.0.0.1:3100/app", " http://127.0.0.1:3100"} {
		if loopbackOrigin(bad) {
			t.Errorf("%q must not be treated as a loopback ERP backend", bad)
		}
	}
}

func TestTailscaleCLIOverride(t *testing.T) {
	t.Setenv("OBSERP_TAILSCALE_CLI", "")
	if got := envTailscaleCLI().candidates(); !reflect.DeepEqual(got, tailscaleCLIs) {
		t.Fatalf("default candidates = %v, want %v", got, tailscaleCLIs)
	}
	t.Setenv("OBSERP_TAILSCALE_CLI", " /opt/ci/fake-tailscale ")
	if got := envTailscaleCLI().candidates(); !reflect.DeepEqual(got, []string{"/opt/ci/fake-tailscale"}) {
		t.Fatalf("override candidates = %v", got)
	}
	// "none" means not installed: no program is looked up or run, even a real one on PATH.
	t.Setenv("OBSERP_TAILSCALE_CLI", "none")
	if got := envTailscaleCLI().candidates(); len(got) != 0 {
		t.Fatalf("none must leave no candidate, got %v", got)
	}
	if _, err := TailnetOrigin("http://127.0.0.1:3100"); err == nil || err.Error() != "the Tailscale CLI was not found" {
		t.Fatalf("TailnetOrigin with none = %v, want the CLI was not found", err)
	}
}
