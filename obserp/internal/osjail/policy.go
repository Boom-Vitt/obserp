// Package osjail wraps untrusted native AI subprocesses (llama-server, whisper-cli,
// sherpa-onnx) inside OS kernel confinement: Seatbelt on macOS, Landlock + PR_SET_NO_NEW_PRIVS
// on Linux, and Job Object limits on Windows.
package osjail

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

var (
	// ErrInvalidPolicy rejects underspecified or injection-bearing jail paths.
	ErrInvalidPolicy = errors.New("osjail: invalid confinement policy")
	// ErrUnsupportedPlatform is returned on platforms without kernel jail support.
	ErrUnsupportedPlatform = errors.New("osjail: platform kernel jail unavailable")
)

// Policy defines least-privilege filesystem and loopback network confinement
// applied to spawned native C++/ONNX inference children.
type Policy struct {
	DenyPaths          []string
	ReadOnlyPaths      []string
	ReadWritePaths     []string
	AllowLoopbackPorts []uint16
	MemoryLimitBytes   uint64
	MaxProcesses       uint32
}

// Validate enforces fail-closed path invariants (non-empty DenyPaths, absolute paths,
// and zero SBPL/control delimiters).
func (p Policy) Validate() error {
	if len(p.DenyPaths) == 0 {
		return ErrInvalidPolicy
	}
	for _, list := range [][]string{p.DenyPaths, p.ReadOnlyPaths, p.ReadWritePaths} {
		for _, raw := range list {
			if !validJailPath(raw) {
				return ErrInvalidPolicy
			}
		}
	}
	return nil
}

func validJailPath(p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	return !strings.ContainsAny(p, "\x00\r\n\"\\)()")
}

// canonicalPaths returns deduplicated absolute paths including EvalSymlinks targets
// (so macOS /tmp -> /private/tmp and /var -> /private/var are always matched).
func canonicalPaths(paths []string) []string {
	seen := make(map[string]struct{}, len(paths)*2)
	out := make([]string, 0, len(paths)*2)
	add := func(s string) {
		if !validJailPath(s) {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, raw := range paths {
		cleaned := filepath.Clean(raw)
		add(cleaned)
		if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
			add(filepath.Clean(resolved))
		}
	}
	slices.Sort(out)
	return out
}

// RenderSeatbeltSBPL compiles Policy into an Apple Seatbelt SBPL v1 profile
// denying OBSERP_DATA reads/writes and blocking non-loopback network I/O.
func RenderSeatbeltSBPL(p Policy) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	for _, path := range canonicalPaths(p.DenyPaths) {
		b.WriteString(`(deny file-read* (subpath "` + path + `"))` + "\n")
		b.WriteString(`(deny file-write* (subpath "` + path + `"))` + "\n")
	}
	for _, path := range canonicalPaths(p.ReadOnlyPaths) {
		b.WriteString(`(deny file-write* (subpath "` + path + `"))` + "\n")
	}
	// macOS Seatbelt accepts `localhost:*` (not numeric IP literals) for loopback rules.
	b.WriteString("(deny network-outbound (remote ip \"*:*\"))\n")
	b.WriteString("(allow network-outbound (remote ip \"localhost:*\"))\n")
	b.WriteString("(deny network-inbound (local ip \"*:*\"))\n")
	b.WriteString("(allow network-inbound (local ip \"localhost:*\"))\n")
	return b.String(), nil
}

// Command builds an exec.Cmd configured to run name with args under p's kernel jail.
func Command(ctx context.Context, p Policy, name string, args ...string) (*exec.Cmd, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if name == "" || !filepath.IsAbs(name) || strings.ContainsAny(name, "\x00\r\n") {
		return nil, ErrInvalidPolicy
	}
	return wrapCommand(ctx, p, name, args...)
}
