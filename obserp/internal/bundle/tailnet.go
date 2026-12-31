package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/policy"
)

// Tailscale CLI locations, most specific first. The macOS app bundle keeps the
// binary out of PATH, so the absolute path is tried as well.
var tailscaleCLIs = []string{"tailscale", "/Applications/Tailscale.app/Contents/MacOS/Tailscale"}

// TailscaleCLI is the OBSERP_TAILSCALE_CLI setting: empty tries tailscaleCLIs, any
// other value names the one CLI path to run, and "none" means Tailscale is not installed.
// CI sets it so a job on a shared machine never runs that machine's Tailscale. The package
// functions read it from the environment; a daemon holding its settings calls the methods.
type TailscaleCLI string

func envTailscaleCLI() TailscaleCLI { return TailscaleCLI(os.Getenv("OBSERP_TAILSCALE_CLI")) }

func (c TailscaleCLI) candidates() []string {
	switch override := strings.TrimSpace(string(c)); override {
	case "":
		return tailscaleCLIs
	case "none":
		return nil
	default:
		return []string{override}
	}
}

// loopbackOrigin accepts only a bare http loopback origin with an explicit port,
// matching the ERP backend trust boundary used by ChildEnv and ValidateConfig.
func loopbackOrigin(raw string) bool {
	if strings.TrimSpace(raw) != raw || raw == "" {
		return false
	}
	if err := policy.AllowEndpoint(raw); err != nil {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Port() == "" {
		return false
	}
	return u.Path == "" && u.RawQuery == "" && u.Fragment == ""
}

// normalizeLoopbackURL reduces a proxy target to scheme://host:port for comparison.
func normalizeLoopbackURL(raw string) (string, error) {
	if err := policy.AllowEndpoint(raw); err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil {
		return "", errors.New("not a loopback origin")
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("not a bare origin")
	}
	return u.Scheme + "://" + u.Host, nil
}

var tsHostRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.ts\.net$`)

type tsStatus struct {
	BackendState string `json:"BackendState"`
	Self         struct {
		Online  bool   `json:"Online"`
		DNSName string `json:"DNSName"`
	} `json:"Self"`
}

type tsServe struct {
	TCP map[string]struct {
		HTTPS bool `json:"HTTPS"`
	} `json:"TCP"`
	Web map[string]struct {
		Handlers map[string]struct {
			Proxy string `json:"Proxy"`
		} `json:"Handlers"`
	} `json:"Web"`
	AllowFunnel map[string]bool `json:"AllowFunnel"`
}

func tailscaleCommand(ctx context.Context, cli string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, cli, args...)
	// The macOS app binary needs explicit CLI mode when launched from a GUI.
	cmd.Env = append(os.Environ(), "TAILSCALE_BE_CLI=1")
	return cmd
}

func tailscaleJSON(cli string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := tailscaleCommand(ctx, cli, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TailnetOrigin discovers the private HTTPS origin that Serve currently maps to
// this exact loopback ERP backend. It is read-only: it never runs serve, enables
// Funnel or changes tailnet state. Ready means a verified root mapping.
func TailnetOrigin(backend string) (string, error) { return envTailscaleCLI().TailnetOrigin(backend) }

// TailnetOrigin is the package TailnetOrigin with this CLI setting.
func (c TailscaleCLI) TailnetOrigin(backend string) (string, error) {
	if !loopbackOrigin(backend) {
		return "", errors.New("the ERP backend must be an explicit loopback origin")
	}
	var lastErr error = errors.New("the Tailscale CLI was not found")
	for _, cli := range c.candidates() {
		statusRaw, err := tailscaleJSON(cli, "status", "--json")
		if err != nil {
			lastErr = errors.New("Tailscale is not running and online on this computer")
			continue
		}
		serveRaw, err := tailscaleJSON(cli, "serve", "status", "--json")
		if err != nil {
			lastErr = errors.New("the Tailscale Serve state could not be read")
			continue
		}
		var status tsStatus
		var serve tsServe
		if json.Unmarshal(statusRaw, &status) != nil || json.Unmarshal(serveRaw, &serve) != nil {
			lastErr = errors.New("the Tailscale CLI returned unexpected JSON")
			continue
		}
		origin, reason := verifiedTailnetOrigin(status, serve, backend)
		if origin != "" {
			return origin, nil
		}
		lastErr = errors.New(reason)
	}
	return "", lastErr
}

// verifiedTailnetOrigin is the Go mirror of lib/mobile/tailscale.ts so the desktop
// and the ERP agree on exactly what "ready" means.
func verifiedTailnetOrigin(status tsStatus, serve tsServe, backend string) (string, string) {
	if status.BackendState != "Running" || !status.Self.Online {
		return "", "Tailscale is not running and online on this computer"
	}
	host := strings.TrimSuffix(status.Self.DNSName, ".")
	if !tsHostRe.MatchString(host) {
		return "", "this computer has no verified private .ts.net name"
	}
	found := ""
	for port, listener := range serve.TCP {
		if !listener.HTTPS {
			continue
		}
		expected, err := normalizeLoopbackURL(backend)
		if err != nil {
			return "", "the ERP backend is not a valid loopback origin"
		}
		endpoint := host + ":" + port
		entry, ok := serve.Web[endpoint]
		if !ok {
			continue
		}
		handler, ok := entry.Handlers["/"]
		if !ok {
			continue
		}
		actual, err := normalizeLoopbackURL(handler.Proxy)
		if err != nil || actual != expected || len(entry.Handlers) != 1 {
			continue
		}
		// A public mapping is never advertised as a private connection, and two
		// private front doors are ambiguous rather than ready.
		if serve.AllowFunnel[endpoint] || found != "" {
			return "", "the Serve mapping is public or ambiguous, not a single private front door"
		}
		if port == "443" {
			found = "https://" + host
		} else {
			found = "https://" + host + ":" + port
		}
	}
	if found == "" {
		return "", "no private Tailscale Serve mapping points at this ERP yet"
	}
	if _, err := PublicOrigin(found); err != nil {
		return "", "the discovered origin is not a bare trusted HTTPS origin"
	}
	return found, ""
}
