package datafactory

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func writeJSONL(t *testing.T, path string, rows []any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, r := range rows {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(raw)
		sb.WriteByte('\n')
	}
	sb.WriteString("not json\n")
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCollectParsersMediaRedactExcludeOCRSearchExportAndMCP(t *testing.T) {
	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "store")
	home := filepath.Join(tmp, "home")
	store := NewStore(storeDir)
	// Pasted media is stored only after the local OCR has screened it (D3 row 33).
	store.ReadMedia = func(context.Context, string, []byte) (string, bool) { return "screenshot text", true }

	apiKey := "sk-" + strings.Repeat("a", 30)
	bearer := "Bearer " + strings.Repeat("B", 28)
	pngB64 := base64.StdEncoding.EncodeToString(d3eImage(t, false, 10))
	jpgB64 := base64.StdEncoding.EncodeToString(d3eImage(t, true, 200))
	shotB64 := base64.StdEncoding.EncodeToString([]byte("tool screenshot"))
	largeLineText := strings.Repeat("ไทย", 25_000) // >150 KB single line

	writeJSONL(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"), []any{
		map[string]any{"type": "user", "timestamp": "t1", "cwd": "/w", "message": map[string]any{"role": "user", "content": "hi " + apiKey + " " + bearer}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "content": "x"}}}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "<task-notification>done</task-notification>"}},
		map[string]any{"type": "user", "isMeta": true, "message": map[string]any{"role": "user", "content": "injected"}},
		map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "model": "m", "content": []any{
			map[string]any{"type": "thinking", "thinking": "hm"},
			map[string]any{"type": "text", "text": "hello " + largeLineText},
		}}},
		map[string]any{"type": "api-request-blob", "message": map[string]any{"role": "user", "content": "noise"}},
	})

	writeJSONL(t, filepath.Join(home, ".codex/sessions/2026/01/01/r1.jsonl"), []any{
		map[string]any{"type": "session_meta", "payload": map[string]any{"cwd": "/c"}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": "sys"}}}},
		map[string]any{"type": "response_item", "timestamp": "t", "payload": map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "q"}}}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "a"}}}},
	})

	writeJSONL(t, filepath.Join(home, ".gemini/tmp/x/chats/g1.jsonl"), []any{
		map[string]any{"sessionId": "g"},
		map[string]any{"type": "user", "content": []any{map[string]any{"text": "gq"}}},
		map[string]any{"type": "gemini", "content": "ga"},
	})

	writeJSONL(t, filepath.Join(home, ".gemini/antigravity/brain/B1/.system_generated/logs/transcript_full.jsonl"), []any{
		map[string]any{"source": "SYSTEM", "content": "sys"},
		map[string]any{"source": "USER_EXPLICIT", "content": "aq"},
		map[string]any{"source": "MODEL", "content": "aa"},
	})

	imgBlock := map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": pngB64}}
	writeJSONL(t, filepath.Join(home, ".claude/projects/p/s2.jsonl"), []any{
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "look at this"}, imgBlock}}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{imgBlock}}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "content": []any{
				map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": shotB64}},
			}},
		}}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": "not base64 !!"}},
		}}},
	})
	writeJSONL(t, filepath.Join(home, ".codex/sessions/2026/01/01/r2.jsonl"), []any{
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []any{
			map[string]any{"type": "input_text", "text": "see"},
			map[string]any{"type": "input_image", "image_url": "data:image/jpeg;base64," + jpgB64},
		}}},
	})

	col, err := store.Collect(home)
	if err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if len(col.Sources) != 4 {
		t.Fatalf("expected 4 sources, got %d", len(col.Sources))
	}

	c1, err := store.ReadSession(t.Context(), "claude-code", "s1", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(c1) != 2 || c1[0].Text != "hi [REDACTED] Bearer [REDACTED]" || !strings.HasPrefix(c1[1].Text, "hello ") {
		t.Fatalf("unexpected claude s1 records: %+v", c1)
	}
	if c1[0].CWD == nil || *c1[0].CWD != "/w" || c1[1].Model == nil || *c1[1].Model != "m" {
		t.Fatalf("missing cwd/model metadata: %+v", c1)
	}

	// Path traversal in ReadSession must fail.
	if _, err := store.ReadSession(t.Context(), "..", "s1", 10); err == nil {
		t.Fatal("expected traversal rejection")
	}

	s2, err := store.ReadSession(t.Context(), "claude-code", "s2", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(s2) != 2 || len(s2[0].Media) != 1 || s2[0].Media[0] != s2[1].Media[0] {
		t.Fatalf("unexpected deduplicated media on s2: %+v", s2)
	}
	mediaFiles, _ := filepath.Glob(filepath.Join(store.MediaDir(), "*", "*"))
	if len(mediaFiles) != 2 {
		t.Fatalf("expected 2 media files (png + jpg), got %d", len(mediaFiles))
	}

	// Incremental collect skips unchanged files.
	col2, err := store.Collect(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range col2.Sources {
		if src.Updated != 0 {
			t.Fatalf("expected 0 updated on second collect, got %+v", src)
		}
	}

	// Version mismatch triggers re-read.
	_ = os.WriteFile(store.VersionFile(), []byte("1"), 0o600)
	col3, err := store.Collect(home)
	if err != nil {
		t.Fatal(err)
	}
	if !col3.ReReadAll {
		t.Fatal("expected ReReadAll when version changed")
	}

	// Thai rune threshold in Kind: 30 Thai chars (<60) should be steer, even though UTF-8 bytes > 60.
	thaiShort := strings.Repeat("ก", 30)
	if got := Kind("s.jsonl", thaiShort); got != "steer" {
		t.Fatalf("Kind(30 Thai runes) = %q, want steer", got)
	}
	thaiLong := strings.Repeat("ก", 65)
	if got := Kind("s.jsonl", thaiLong); got != "asked" {
		t.Fatalf("Kind(65 Thai runes) = %q, want asked", got)
	}
	if got := Kind("agent-sub1.jsonl", thaiLong); got != "brief" {
		t.Fatalf("Kind(agent-sub1.jsonl) = %q, want brief", got)
	}
	for _, chatter := range []string{"<USER_REQUEST>\nhi\n</USER_REQUEST>", "<CONTEXT_SUMMARY>x</CONTEXT_SUMMARY>", "<SYSTEM_MESSAGE>x</SYSTEM_MESSAGE>"} {
		if !IsHarnessChatter(chatter) {
			t.Fatalf("IsHarnessChatter(%q) = false, want true", chatter)
		}
	}
	if IsHarnessChatter("<div>hello</div>") {
		t.Fatal("IsHarnessChatter should not match plain HTML <div>")
	}
	for _, msg := range []string{
		"──── From: ORCA_SESSION_ID:123 (status) ──── body",
		"You are working inside Orca, a multi-agent IDE. You are a dispatched worker.",
		"Another Claude session sent a message: ping",
	} {
		if got := Kind("s.jsonl", msg); got != "machine" {
			t.Fatalf("Kind(%q) = %q, want machine", msg, got)
		}
	}
	if got := Kind("s.jsonl", "This session is being continued from a previous conversation."); got != "summary" {
		t.Fatalf("Kind(summary) = %q, want summary", got)
	}

	// Import ChatGPT zip + reject invalid format.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, _ := zw.Create("nested/conversations.json")
	cgptPayload, _ := json.Marshal([]any{
		map[string]any{
			"conversation_id": "cg-1",
			"mapping": map[string]any{
				"n1": map[string]any{"message": map[string]any{
					"author":      map[string]any{"role": "user"},
					"content":     map[string]any{"parts": []any{strings.Repeat("Explain Thai VAT 7% invoice calculations in detail ", 2)}},
					"create_time": 1700000000,
					"metadata":    map[string]any{"model_slug": "gpt-4o"},
				}},
				"n2": map[string]any{"message": map[string]any{
					"author":      map[string]any{"role": "assistant"},
					"content":     map[string]any{"parts": []any{"VAT 7% is computed in integer satang."}},
					"create_time": 1700000005,
					"metadata":    map[string]any{"model_slug": "gpt-4o"},
				}},
			},
		},
	})
	_, _ = fw.Write(cgptPayload)
	_ = zw.Close()

	imp, err := store.ImportBytes("export.zip", zipBuf.Bytes())
	if err != nil || imp.Imported != 1 || imp.Messages != 2 {
		t.Fatalf("ImportBytes = (%+v, %v)", imp, err)
	}
	if _, err := store.ImportBytes("bad.json", []byte(`[{"unknown":1}]`)); err == nil {
		t.Fatal("expected error for unknown conversation schema")
	}

	// Exclusion: whole path match + GC orphaned media while preserving shared media.
	appDir := filepath.Join(tmp, "work", "app")
	siblingDir := filepath.Join(tmp, "work", "app2")
	_ = os.MkdirAll(appDir, 0o755)
	_ = os.MkdirAll(siblingDir, 0o755)
	secretPic := base64.StdEncoding.EncodeToString(d3eImage(t, false, 90))
	_, _ = store.Save("codex", "inside", []ParsedMessage{{
		Role: "user", Text: "secret question", CWD: &appDir,
		Media: []PastedMedia{{MediaType: "image/png", Data: secretPic}},
	}})
	_, _ = store.Save("codex", "sibling", []ParsedMessage{{Role: "user", Text: "sibling question", CWD: &siblingDir}})

	exRes, err := store.Exclude(appDir, false)
	if err != nil || exRes.SessionsDeleted != 1 || exRes.MediaDeleted != 1 {
		t.Fatalf("Exclude add = (%+v, %v)", exRes, err)
	}
	if _, err := os.Stat(filepath.Join(store.SessionsDir(), "codex/sibling.jsonl")); err != nil {
		t.Fatalf("sibling session should remain: %v", err)
	}
	if n, _ := store.Save("codex", "inside", []ParsedMessage{{Role: "user", Text: "blocked", CWD: strPtr(filepath.Join(appDir, "sub"))}}); n != 0 {
		t.Fatalf("expected save under excluded subdir to return 0, got %d", n)
	}
	exRem, err := store.Exclude(appDir, true)
	if err != nil || len(exRem.Excluded) != 0 {
		t.Fatalf("Exclude remove = (%+v, %v)", exRem, err)
	}

	// OCR indexing: test > val > train, ignores raw/ and missing files.
	ds := filepath.Join(tmp, "ocrset")
	for _, rel := range []string{"a.jpg", "b.jpg", "sub/c.jpg", "raw/z.jpg"} {
		p := filepath.Join(ds, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("img"), 0o600)
	}
	writeJSONL(t, filepath.Join(ds, "train_manifest.jsonl"), []any{
		map[string]any{"image": "a.jpg", "text": "ก"},
		map[string]any{"image": filepath.Join(ds, "b.jpg"), "text": "ข"},
		map[string]any{"image": "gone.jpg", "text": "x"},
	})
	writeJSONL(t, filepath.Join(ds, "eval/test_set/manifest.jsonl"), []any{
		map[string]any{"image": "../../b.jpg", "text": "ข"},
	})
	writeJSONL(t, filepath.Join(ds, "sub/val.jsonl"), []any{
		map[string]any{"image": "c.jpg", "text": "ค"},
	})
	writeJSONL(t, filepath.Join(ds, "raw/dump.jsonl"), []any{
		map[string]any{"image": "z.jpg", "text": "z"},
	})
	ocrRes, err := store.AddOCR(ds)
	if err != nil || ocrRes.Train != 1 || ocrRes.Val != 1 || ocrRes.Test != 1 || ocrRes.Missing != 1 {
		t.Fatalf("AddOCR = (%+v, %v)", ocrRes, err)
	}

	// Search returns rune-safe Thai + English snippets.
	hits, err := store.Search(t.Context(), "Thai VAT", "", 10)
	if err != nil || len(hits) == 0 {
		t.Fatalf("Search('Thai VAT') = (%+v, %v)", hits, err)
	}

	// MCP stdio JSON-RPC server, as an allowlisted client.
	if err := os.WriteFile(filepath.Join(storeDir, "mcp_clients.txt"), []byte("test-client\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reqStream := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"test-client"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"factory_log","arguments":{"source":"grok","prompt":"how to export?","response":"run export"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"factory_search","arguments":{"query":"how to export"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"factory_show","arguments":{}}}`,
	}, "\n") + "\n"
	var mcpOut bytes.Buffer
	if err := store.ServeMCP(strings.NewReader(reqStream), &mcpOut); err != nil {
		t.Fatalf("ServeMCP failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(mcpOut.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 MCP responses, got %d: %s", len(lines), mcpOut.String())
	}
	if !strings.Contains(lines[1], "factory_log") || !strings.Contains(lines[3], "[grok ") || !strings.Contains(lines[4], "data-factory store:") {
		t.Fatalf("unexpected MCP responses: %v", lines)
	}

	// Overview reads cleanly.
	ov, err := store.Overview(t.Context(), "obserp-cli")
	if err != nil || ov.Sessions == 0 || ov.Messages == 0 || len(ov.Recommendations) != 9 {
		t.Fatalf("Overview = (%+v, %v)", ov, err)
	}
}

func TestInstallMCPWithSyntheticClients(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script shim test is unix-only")
	}
	tmp := safeTempDir(t)
	fakeHome := filepath.Join(tmp, "home")
	binDir := filepath.Join(tmp, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	_ = os.MkdirAll(filepath.Join(fakeHome, "Library/Application Support/Claude"), 0o755)
	_ = os.MkdirAll(filepath.Join(fakeHome, ".config/Claude"), 0o755)

	// gemini is stubbed too, so a real gemini CLI on PATH never runs. Each stub runs
	// once here: macOS can take seconds on the first run of a new script under load,
	// and InstallMCP gives each CLI 20 s.
	for _, exe := range []string{"claude", "codex", "gemini"} {
		script := filepath.Join(binDir, exe)
		body := "#!/bin/sh\necho \"$(basename \"$0\") $@\" >> \"" + filepath.Join(fakeHome, "calls.log") + "\"\n"
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(script, "warm-up").CombinedOutput(); err != nil {
			t.Fatalf("%s stub: %v %s", exe, err, out)
		}
	}
	if err := os.Remove(filepath.Join(fakeHome, "calls.log")); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	t.Setenv("DATA_FACTORY_HOME", filepath.Join(tmp, "store"))

	deskCfg := claudeDesktopConfigPath()
	_ = os.MkdirAll(filepath.Dir(deskCfg), 0o755)
	_ = os.WriteFile(deskCfg, []byte(`{"mcpServers":{"other":{"command":"x"}},"preferences":{"a":1}}`), 0o600)

	store := NewStore(filepath.Join(tmp, "store"))
	res := store.InstallMCP(nil, "/tmp/obserp-cli")
	byKey := make(map[string]MCPInstallResult, len(res))
	for _, item := range res {
		byKey[item.Key] = item
	}
	if !byKey["claude-code"].Connected || !byKey["codex"].Connected || !byKey["claude-desktop"].Connected {
		t.Fatalf("expected claude-code, codex, and claude-desktop connected: %+v", res)
	}
	callsBytes, err := os.ReadFile(filepath.Join(fakeHome, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	calls := string(callsBytes)
	if !strings.Contains(calls, "claude mcp add --scope user data-factory -- /tmp/obserp-cli data-factory mcp") ||
		!strings.Contains(calls, "codex mcp add data-factory -- /tmp/obserp-cli data-factory mcp") {
		t.Fatalf("unexpected CLI calls: %s", calls)
	}

	mergedRaw, err := os.ReadFile(deskCfg)
	if err != nil {
		t.Fatal(err)
	}
	var merged map[string]any
	if err := json.Unmarshal(mergedRaw, &merged); err != nil {
		t.Fatal(err)
	}
	servers := merged["mcpServers"].(map[string]any)
	keys := make([]string, 0, len(servers))
	for k := range servers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "data-factory,other" {
		t.Fatalf("unexpected desktop mcpServers: %v", keys)
	}
	if _, err := os.Stat(deskCfg + ".bak"); err != nil {
		t.Fatalf("expected backup config file: %v", err)
	}

	// Broken desktop config must be left untouched.
	_ = os.WriteFile(deskCfg, []byte("{ broken"), 0o600)
	resBroken := store.InstallMCP([]string{"desktop"}, "/tmp/obserp-cli")
	if len(resBroken) != 1 || resBroken[0].Connected || !strings.Contains(resBroken[0].Message, "config left untouched") {
		t.Fatalf("expected broken config untouched, got %+v", resBroken)
	}
	afterBroken, _ := os.ReadFile(deskCfg)
	if string(afterBroken) != "{ broken" {
		t.Fatalf("broken config was overwritten: %q", string(afterBroken))
	}
}
