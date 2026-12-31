package main

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Class R8-1 (D4 r8): an admin-visible Data Factory message names no resolved path or folder.

// dataFactoryMessageLines are lines outside the ai_data_factory_* handlers that hand a Data Factory error to an
// admin answer or a model prompt; a later site is one more row.
var dataFactoryMessageLines = []struct{ file, marker string }{
	{"ai_tools.go", `"data factory search failed"`},
}

// Every Data Factory handler, and every row above, builds its message with datafactory.PublicError, so no admin
// answer or prompt copies an error's own text.
func TestDataFactoryHandlersBuildMessagesInOnePlace(t *testing.T) {
	raw := regexp.MustCompile(`\.Error\(\)|%v|%s", \w*[eE]rr\b`)
	lines := func(f string) []string {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(string(body), "\n")
	}
	files, err := filepath.Glob("ai_data_factory_*.go")
	if err != nil || len(files) < 3 {
		t.Fatalf("glob = %v, %v", files, err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		for i, line := range lines(f) {
			if raw.MatchString(line) && !strings.Contains(line, "log.Printf") {
				t.Errorf("%s:%d copies an error's text: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	for _, row := range dataFactoryMessageLines {
		found := false
		for i, line := range lines(row.file) {
			if !strings.Contains(line, row.marker) {
				continue
			}
			found = true
			if raw.MatchString(line) || !strings.Contains(line, "datafactory.PublicError(") {
				t.Errorf("%s:%d copies an error's text: %s", row.file, i+1, strings.TrimSpace(line))
			}
		}
		if !found {
			t.Errorf("%s: no line holds %s", row.file, row.marker)
		}
	}
}

// The refusals the review reproduced: an alias to /<patient-ID>/inbox with one clean pair, sent to the OCR index
// and to the pipeline, plus the pipeline's unconfirmed-root refusal, which named the resolved folder before r8.
func TestDataFactoryRefusalsNameNoFolderOverHTTP(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const patientID = "1101700230708"
	home := filepath.Join(tmp, "home")
	real := filepath.Join(home, patientID, "inbox")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "img.png"), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeDFTestJSONL(t, filepath.Join(real, "manifest.jsonl"), []any{map[string]any{"image": "img.png", "text": "ใบเสร็จ ยอดรวม 70 บาท"}})
	clean := filepath.Join(home, "projects")
	if err := os.MkdirAll(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: home})
	client := &http.Client{Timeout: 10 * time.Second}
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	owner := loginFixtureDaemon(t, ts, client)

	for _, c := range []struct {
		name, path, code string
		body             map[string]any
	}{
		// D3 refuses an alias at the home boundary (WebScanRoots) before the OCR index reads it: stricter than D4's ocr_index_failed.
		{"ocr alias", "/api/v2/ai/data-factory/ocr", `"invalid_root"`, map[string]any{"folder": alias}},
		{"ocr case alias", "/api/v2/ai/data-factory/ocr", `"invalid_root"`, map[string]any{"folder": filepath.Join(home, "ALIAS")}},
		{"ocr patient-ID folder", "/api/v2/ai/data-factory/ocr", `"ocr_index_failed"`, map[string]any{"folder": real}},
		{"pipeline alias root", "/api/v2/ai/data-factory/pipeline/run", `"invalid_root"`, map[string]any{"roots": []string{alias}, "sync": true}},
		{"pipeline unconfirmed clean root", "/api/v2/ai/data-factory/pipeline/run", `"unconfirmed_root"`, map[string]any{"roots": []string{clean}, "sync": true}},
	} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, c.path, c.body, owner)
		body := string(readAllClose(t, res))
		if res.StatusCode < 400 || !strings.Contains(body, c.code) {
			t.Errorf("%s: status %d, want the %s refusal: %s", c.name, res.StatusCode, c.code, body)
		}
		for _, s := range []string{patientID, tmp} {
			if strings.Contains(body, s) {
				t.Errorf("%s: answer carries %q: %s", c.name, s, body)
			}
		}
	}
}
