package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const tailscaleCmdTimeout = 8 * time.Second

// TailnetSnapshot describes the local machine's Tailscale daemon readiness and HTTPS Serve status.
// All inspection is read-only unless EnsureTailnetServe is explicitly invoked by a privileged action.
type TailnetSnapshot struct {
	Available      bool     `json:"available"`
	CLIPath        string   `json:"cli_path,omitempty"`
	BackendState   string   `json:"backend_state,omitempty"`
	Running        bool     `json:"running"`
	HostName       string   `json:"host_name,omitempty"`
	DNSName        string   `json:"dns_name,omitempty"`
	MagicDNSSuffix string   `json:"magic_dns_suffix,omitempty"`
	TailscaleIPs   []string `json:"tailscale_ips,omitempty"`
	ServeReady     bool     `json:"serve_ready"`
	Origin         string   `json:"origin,omitempty"`
	ListenOrigin   string   `json:"listen_origin,omitempty"`
	CLIHint        string   `json:"cli_hint,omitempty"`
	Reason         string   `json:"reason,omitempty"`
}

type tsRawStatus struct {
	BackendState   string `json:"BackendState"`
	MagicDNSSuffix string `json:"MagicDNSSuffix"`
	Self           struct {
		HostName     string   `json:"HostName"`
		DNSName      string   `json:"DNSName"`
		TailscaleIPs []string `json:"TailscaleIPs"`
	} `json:"Self"`
}

func (c TailscaleCLI) findBinary() string {
	for _, candidate := range c.candidates() {
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}
	return ""
}

func runTailscaleJSON(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, tailscaleCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = append(os.Environ(), "TAILSCALE_BE_CLI=1")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			msg := strings.TrimSpace(string(exitErr.Stderr))
			if msg != "" {
				return nil, fmt.Errorf("%s", msg)
			}
		}
		return nil, err
	}
	return out, nil
}

func validateLoopbackBackend(backendOrigin string) (string, error) {
	trimmed := strings.TrimSpace(backendOrigin)
	if trimmed == "" {
		return "", errors.New("backend origin is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.Port() == "" {
		return "", errors.New("backend origin must be an http://127.0.0.1:<port> URL")
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return "", errors.New("backend origin must target loopback")
		}
	}
	return fmt.Sprintf("http://127.0.0.1:%s", u.Port()), nil
}

// InspectTailnet performs a read-only check of Tailscale status and Serve configuration
// for the given local loopback backend origin (e.g. "http://127.0.0.1:3100").
func InspectTailnet(ctx context.Context, backendOrigin string) TailnetSnapshot {
	return envTailscaleCLI().InspectTailnet(ctx, backendOrigin)
}

// InspectTailnet is the package InspectTailnet with this CLI setting.
func (c TailscaleCLI) InspectTailnet(ctx context.Context, backendOrigin string) TailnetSnapshot {
	normalizedBackend, err := validateLoopbackBackend(backendOrigin)
	if err != nil {
		normalizedBackend = strings.TrimSpace(backendOrigin)
	}
	snap := TailnetSnapshot{
		ListenOrigin: normalizedBackend,
	}
	if normalizedBackend != "" {
		snap.CLIHint = fmt.Sprintf("tailscale serve --bg --https=443 %s", normalizedBackend)
	}

	bin := c.findBinary()
	if bin == "" {
		snap.Reason = "the Tailscale CLI was not found"
		return snap
	}
	snap.Available = true
	snap.CLIPath = bin

	rawStatus, err := runTailscaleJSON(ctx, bin, "status", "--json")
	if err != nil {
		snap.Reason = fmt.Sprintf("tailscale status failed: %v", err)
		return snap
	}
	var st tsRawStatus
	if err := json.Unmarshal(rawStatus, &st); err != nil {
		snap.Reason = fmt.Sprintf("tailscale status parse failed: %v", err)
		return snap
	}
	snap.BackendState = strings.TrimSpace(st.BackendState)
	snap.Running = strings.EqualFold(snap.BackendState, "Running")
	snap.HostName = strings.TrimSpace(st.Self.HostName)
	snap.DNSName = strings.TrimSuffix(strings.TrimSpace(st.Self.DNSName), ".")
	snap.MagicDNSSuffix = strings.TrimSuffix(strings.TrimSpace(st.MagicDNSSuffix), ".")
	if len(st.Self.TailscaleIPs) > 0 {
		snap.TailscaleIPs = append([]string(nil), st.Self.TailscaleIPs...)
	}

	if !snap.Running {
		if snap.BackendState != "" {
			snap.Reason = fmt.Sprintf("Tailscale state is %s (expected Running)", snap.BackendState)
		} else {
			snap.Reason = "Tailscale is not connected"
		}
		return snap
	}
	if snap.DNSName == "" {
		snap.Reason = "Tailscale MagicDNS name is unavailable"
		return snap
	}
	if normalizedBackend == "" {
		snap.Reason = "local daemon listen origin is unavailable"
		return snap
	}

	origin, err := c.TailnetOrigin(normalizedBackend)
	if err != nil {
		snap.Reason = err.Error()
		return snap
	}
	snap.ServeReady = true
	snap.Origin = origin
	return snap
}

// EnsureTailnetServe configures private HTTPS Tailscale Serve (443 or 8443, never Funnel)
// targeting the local loopback backend origin and returns the updated snapshot.
func EnsureTailnetServe(ctx context.Context, backendOrigin string, httpsPort int) (TailnetSnapshot, error) {
	return envTailscaleCLI().EnsureTailnetServe(ctx, backendOrigin, httpsPort)
}

// EnsureTailnetServe is the package EnsureTailnetServe with this CLI setting.
func (c TailscaleCLI) EnsureTailnetServe(ctx context.Context, backendOrigin string, httpsPort int) (TailnetSnapshot, error) {
	if httpsPort == 0 {
		httpsPort = 443
	}
	if httpsPort != 443 && httpsPort != 8443 {
		return TailnetSnapshot{}, errors.New("tailscale serve port must be 443 or 8443")
	}
	normalizedBackend, err := validateLoopbackBackend(backendOrigin)
	if err != nil {
		return TailnetSnapshot{}, err
	}
	before := c.InspectTailnet(ctx, normalizedBackend)
	if !before.Available {
		return before, errors.New("the Tailscale CLI was not found")
	}
	if !before.Running {
		return before, fmt.Errorf("Tailscale is not running (%s)", before.BackendState)
	}
	if before.DNSName == "" {
		return before, errors.New("Tailscale MagicDNS name is unavailable; enable MagicDNS and HTTPS Certificates in Tailscale Admin")
	}

	portFlag := "--https=" + strconv.Itoa(httpsPort)
	cctx, cancel := context.WithTimeout(ctx, tailscaleCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, before.CLIPath, "serve", "--bg", portFlag, normalizedBackend)
	cmd.Env = append(os.Environ(), "TAILSCALE_BE_CLI=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return before, fmt.Errorf("tailscale serve failed: %s", msg)
	}

	after := c.InspectTailnet(ctx, normalizedBackend)
	if !after.ServeReady {
		if after.Reason != "" {
			return after, errors.New(after.Reason)
		}
		return after, errors.New("tailscale serve did not verify the target origin")
	}
	return after, nil
}
