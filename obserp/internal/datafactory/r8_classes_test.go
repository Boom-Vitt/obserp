package datafactory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// r8Allowlisted is a store whose MCP allowlist holds obserp-local.
func r8Allowlisted(t *testing.T) *Store {
	t.Helper()
	store := NewStore(safeTempDir(t))
	if err := os.WriteFile(filepath.Join(store.Root, "mcp_clients.txt"), []byte("obserp-local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return store
}

// Class 7 (r8): a refused reply always gets the Thai error, and the session goes on to the next request.
func TestR8RefusedMCPReplyGetsThaiError(t *testing.T) {
	refused := []struct{ name, req string }{
		{"client name", mcpInitAs("HN 651187")},
		{"client name Thai ID", mcpInitAs("3109900123453")},
		{"string id", `{"jsonrpc":"2.0","id":"HN 651187","method":"initialize","params":{"clientInfo":{"name":"x"}}}`},
		{"numeric id Thai ID", `{"jsonrpc":"2.0","id":3109900123453,"method":"tools/list","params":{}}`},
		{"unknown method", `{"jsonrpc":"2.0","id":9,"method":"HN 651187","params":{}}`},
		{"unknown tool", `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"HN 651187"}}`},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			lines := serveMCPLines(t, r8Allowlisted(t), mcpInitAs("obserp-local"), c.req, c.req, mcpListTools)
			for _, l := range lines[1:3] {
				if !strings.Contains(l, phiguard.NoticeTH) || !strings.Contains(l, "-32001") || strings.Contains(l, "651187") || strings.Contains(l, "3109900123453") {
					t.Fatalf("want the Thai refusal, got %s", l)
				}
			}
			if !strings.Contains(lines[3], `"id":2`) || strings.Contains(lines[3], phiguard.NoticeTH) {
				t.Fatalf("the next request should get its own answer: %s", lines[3])
			}
		})
	}
	// Must still pass: clean replies are not replaced by the notice.
	for _, req := range []string{mcpInitAs("obserp-local"), mcpInitAs("claude-code"), mcpListTools, `{"jsonrpc":"2.0","id":"req-7","method":"nope","params":{}}`} {
		if l := serveMCPLines(t, r8Allowlisted(t), req)[0]; strings.Contains(l, phiguard.NoticeTH) {
			t.Fatalf("clean reply refused: %s", l)
		}
	}
}
