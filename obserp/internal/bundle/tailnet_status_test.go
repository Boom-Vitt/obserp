package bundle

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
)

func TestInspectTailnetWithNoneAndFakeCLI(t *testing.T) {
	const backend = "http://127.0.0.1:31876"
	t.Run("cli none returns unavailable without error", func(t *testing.T) {
		t.Setenv("OBSERP_TAILSCALE_CLI", "none")
		snap := InspectTailnet(t.Context(), backend)
		if snap.Available || snap.ServeReady {
			t.Fatalf("expected unavailable snapshot, got %+v", snap)
		}
		if snap.CLIHint != "tailscale serve --bg --https=443 "+backend {
			t.Fatalf("unexpected CLIHint: %q", snap.CLIHint)
		}
	})

	t.Run("fake cli reports status and enables serve cleanly", func(t *testing.T) {
		dir := t.TempDir()
		cli := filepath.Join(dir, "tailscale")
		// Use only shell builtins so the fake does not launch secondary processes.
		const script = `#!/bin/sh
printf '%s\n' "$*" >> "$OBSERP_TEST_TAILSCALE_STATE.calls"
[ "$TAILSCALE_BE_CLI" = 1 ] || exit 2
case "$#:$*" in
  '2:status --json')
    printf '%s\n' '{"BackendState":"Running","MagicDNSSuffix":"tailnet-test.ts.net","Self":{"Online":true,"HostName":"mac-studio","DNSName":"mac-studio.tailnet-test.ts.net.","TailscaleIPs":["100.64.0.10"]}}'
    ;;
  '3:serve status --json')
    if [ -f "$OBSERP_TEST_TAILSCALE_STATE" ]; then
      read -r port < "$OBSERP_TEST_TAILSCALE_STATE"
      printf '{"TCP":{"%s":{"HTTPS":true}},"Web":{"mac-studio.tailnet-test.ts.net:%s":{"Handlers":{"/":{"Proxy":"%s"}}}}}\n' "$port" "$port" "$OBSERP_TEST_TAILSCALE_BACKEND"
    else
      printf '{}\n'
    fi
    ;;
  "4:serve --bg --https=443 $OBSERP_TEST_TAILSCALE_BACKEND"|"4:serve --bg --https=8443 $OBSERP_TEST_TAILSCALE_BACKEND")
    printf '%s\n' "${3#--https=}" > "$OBSERP_TEST_TAILSCALE_STATE"
    ;;
  *) printf 'unexpected Tailscale arguments: %s\n' "$*" >&2; exit 2 ;;
esac
`
		if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("OBSERP_TAILSCALE_CLI", cli)
		t.Setenv("OBSERP_TEST_TAILSCALE_BACKEND", backend)
		t.Setenv("TAILSCALE_BE_CLI", "0")

		const portError = "tailscale serve port must be 443 or 8443"
		for _, row := range []struct {
			port       int
			wantOrigin string
		}{
			{port: -1},
			{port: 1},
			{port: 442},
			{port: 444},
			{port: 8080},
			{port: 8442},
			{port: 8444},
			{port: 65535},
			{port: 65536},
			{port: 0, wantOrigin: "https://mac-studio.tailnet-test.ts.net"},
			{port: 443, wantOrigin: "https://mac-studio.tailnet-test.ts.net"},
			{port: 8443, wantOrigin: "https://mac-studio.tailnet-test.ts.net:8443"},
		} {
			t.Run(strconv.Itoa(row.port), func(t *testing.T) {
				state := filepath.Join(t.TempDir(), "served")
				t.Setenv("OBSERP_TEST_TAILSCALE_STATE", state)
				// A busy host can delay the fake CLI without advancing the fake clock.
				synctest.Test(t, func(t *testing.T) {
					if row.wantOrigin == "" {
						_, err := EnsureTailnetServe(t.Context(), backend, row.port)
						if err == nil || err.Error() != portError {
							t.Fatalf("EnsureTailnetServe(%d) error = %v, want %q", row.port, err, portError)
						}
						calls, err := os.ReadFile(state + ".calls")
						if !os.IsNotExist(err) {
							t.Fatalf("EnsureTailnetServe(%d) should reject the port before calling the CLI, calls = %q, read error = %v", row.port, calls, err)
						}
						return
					}

					before := InspectTailnet(t.Context(), backend)
					if !before.Available || !before.Running || before.ServeReady || before.CLIPath != cli {
						t.Fatalf("unexpected before snapshot: %+v", before)
					}
					if before.DNSName != "mac-studio.tailnet-test.ts.net" || before.HostName != "mac-studio" {
						t.Fatalf("unexpected identity fields: %+v", before)
					}

					after, err := EnsureTailnetServe(t.Context(), backend, row.port)
					if err != nil {
						t.Fatalf("EnsureTailnetServe(%d): %v", row.port, err)
					}
					if !after.ServeReady || after.Origin != row.wantOrigin {
						t.Fatalf("expected serving origin %q, got snapshot %+v", row.wantOrigin, after)
					}
				})
			})
		}
	})
}
