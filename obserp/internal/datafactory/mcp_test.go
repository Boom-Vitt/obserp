package datafactory

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const (
	mcpListTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
	mcpSearchHN  = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"factory_search","arguments":{"query":"patient"}}}`
)

func mcpInitAs(client string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"` + client + `","version":"1"}}}`
}

func serveMCPLines(t *testing.T, store *Store, reqs ...string) []string {
	t.Helper()
	var out bytes.Buffer
	if err := store.ServeMCP(strings.NewReader(strings.Join(reqs, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != len(reqs) {
		t.Fatalf("want %d replies, got %d: %s", len(reqs), len(lines), out.String())
	}
	return lines
}

func TestMCPRefusesClientNotOnAllowlist(t *testing.T) {
	store := NewStore(safeTempDir(t))
	// Raw identifiers, as factory.py (secret-only redaction) could have stored them.
	writeJSONL(t, filepath.Join(store.SessionsDir(), "grok", "s1.jsonl"), []any{
		map[string]any{"source": "grok", "session": "s1", "role": "user", "text": "patient HN 6512345 เลขบัตรประชาชน ๑๑๐๑๒๓๔๕๖๗๘๙๑"},
	})
	refused := func(lines []string) {
		t.Helper()
		for _, line := range lines {
			if !strings.Contains(line, `"error"`) || strings.Contains(line, "factory_") || strings.Contains(line, "6512345") {
				t.Fatalf("expected a refusal with no tools or data, got %s", line)
			}
		}
	}

	// No allowlist file: every client is refused, and so is one that skips initialize.
	refused(serveMCPLines(t, store, mcpInitAs("claude-code"), mcpListTools, mcpSearchHN))
	refused(serveMCPLines(t, store, mcpListTools, mcpSearchHN))

	allowlist := filepath.Join(store.Root, "mcp_clients.txt")
	if err := os.WriteFile(allowlist, []byte("obserp-local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused(serveMCPLines(t, store, mcpInitAs("claude-code"), mcpListTools, mcpSearchHN))

	lines := serveMCPLines(t, store, mcpInitAs("obserp-local"), mcpListTools, mcpSearchHN)
	if !strings.Contains(lines[0], `"result"`) || !strings.Contains(lines[1], "factory_search") {
		t.Fatalf("allowlisted client should get the tools: %v", lines)
	}
	// factory_search output passes the Redact gate: the planted HN and Thai ID come back masked.
	if !strings.Contains(lines[2], "[REDACTED_HN]") || !strings.Contains(lines[2], "[REDACTED_ID]") ||
		strings.Contains(lines[2], "6512345") || strings.Contains(lines[2], "๑๑๐๑๒๓๔๕๖๗๘๙๑") {
		t.Fatalf("factory_search leaked a patient identifier: %s", lines[2])
	}

	// An allowlist other users can read or write is not trusted.
	if err := os.Chmod(allowlist, 0o644); err != nil {
		t.Fatal(err)
	}
	refused(serveMCPLines(t, store, mcpInitAs("obserp-local"), mcpListTools))
}

func TestMCPSearchDateSeparatorAndPHIGuard(t *testing.T) {
	// Adjacent 2026-12-15 dates ("2026-12-15 2026-12-1") collide with a Mod-11 Thai national ID
	// checksum; separating session and timestamp with " | " prevents the false positive.
	const formatted = "[grok mcp-2026-12-15 | 2026-12-15T01:49:28Z] user: how to export?"
	if err := phiguard.Check(phiguard.Field{Name: "mcp", Text: formatted}); err != nil {
		t.Fatalf("phiguard.Check falsely flagged separated ISO dates: %v", err)
	}

	store := NewStore(safeTempDir(t))
	allowlist := filepath.Join(store.Root, "mcp_clients.txt")
	if err := os.WriteFile(allowlist, []byte("obserp-local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeJSONL(t, filepath.Join(store.SessionsDir(), "grok", "mcp-2026-12-15.jsonl"), []any{
		map[string]any{"source": "grok", "session": "mcp-2026-12-15", "ts": "2026-12-15T01:49:28Z", "role": "user", "text": "how to export?"},
		map[string]any{"source": "grok", "session": "mcp-2026-12-15", "ts": "2026-12-15T01:49:29Z", "role": "user", "text": "patient HN 6512345 เลขบัตรประชาชน 1101700230708"},
	})

	searchExport := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"factory_search","arguments":{"query":"how to export"}}}`
	lines := serveMCPLines(t, store, mcpInitAs("obserp-local"), searchExport, mcpSearchHN)
	if !strings.Contains(lines[1], `"result"`) || !strings.Contains(lines[1], "[grok mcp-2026-12-15 | 2026-12-15T01:49:28Z]") {
		t.Fatalf("factory_search failed on 2026-12-15 date separator: %s", lines[1])
	}
	if strings.Contains(lines[2], "6512345") || strings.Contains(lines[2], "1101700230708") {
		t.Fatalf("factory_search leaked a patient identifier: %s", lines[2])
	}
	if !strings.Contains(lines[2], "[REDACTED_HN]") && !strings.Contains(lines[2], `"error"`) {
		t.Fatalf("expected patient identifier to be masked or blocked, got: %s", lines[2])
	}
}
