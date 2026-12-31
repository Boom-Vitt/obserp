package datafactory

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// D3g (owner 12-12): the gate reads the exact name and bytes each store point writes. The cases are data:
// the rows of phiguardtest/variants.json, plus these, which pass the gate as typed but are stored, after
// CleanName turns every other character into "-", as an identifier.
var cleanedNameRows = []string{"HNก651187", "HNกข651187", "1ก1017ก00230ก70ก8", "1©1017©00230©70©8"}

// safeTempDir is a temp folder whose path the gate passes. t.TempDir names it <Test><random>/<seq>: about one
// in ten of those joins into a 13-digit number shaped like an ID, and a subtest named for a labelled patient
// name reads as one; the exact-path check holds either, as it would hold a user's folder of that shape.
func safeTempDir(t *testing.T) string {
	t.Helper()
	for range 50 {
		dir, err := os.MkdirTemp("", "df")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		// The random digits end the folder name, so a name made from it ("df1680781441" + "-431e…") can join
		// them into an ID; a lettered leaf keeps them apart.
		if !pathHoldsPatientData(dir) {
			dir = filepath.Join(dir, "work")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			return dir
		}
	}
	t.Fatal("every temp folder holds an ID-shaped number; is TMPDIR named with one?")
	return ""
}

// storedFilesHeld lists every file below the store whose name or bytes the gate refuses. Media files are
// named by their hash and hold image bytes; they are screened before they are written.
func storedFilesHeld(t *testing.T, store *Store) (held []string, files int) {
	t.Helper()
	err := filepath.WalkDir(store.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(path, store.MediaDir()) {
			return err
		}
		rel, _ := filepath.Rel(store.Root, path)
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		if pathHoldsPatientData(rel) || holdsPatientData(string(raw)) {
			held = append(held, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return held, files
}

// D3g class C (Codex: session HN+651187 was stored as HN-651187.jsonl): every row through every point of the
// store, then each stored file is read back; no name or byte the gate refuses may be on disk, and every
// allowed row is still stored.
func TestStoredNamesAndBytesPassTheGate(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	turn := func(text string) []ParsedMessage { return []ParsedMessage{{Role: "user", Text: text}} }

	var blocked []string
	for _, row := range phiguardtest.Blocked() {
		blocked = append(blocked, row.Text)
	}
	for _, text := range append(blocked, cleanedNameRows...) {
		held := map[string]error{}
		_, _, held["session"] = store.saveLocked(ctx, "claude-code", text, turn("สรุปยอดขาย"))
		_, _, held["source"] = store.saveLocked(ctx, text, "s", turn("สรุปยอดขาย"))
		_, held["log source"] = store.Log(text, "สรุปยอดขาย", "1,200 บาท", "m")
		if !slices.Contains(cleanedNameRows, text) { // a folder is stored as written, not cleaned
			_, _, held["cwd"] = store.saveLocked(ctx, "claude-code", "s", []ParsedMessage{{Role: "user", Text: "สรุปยอดขาย", CWD: &text}})
		}
		for point, err := range held {
			if err == nil {
				t.Errorf("%s stored: %q", point, text)
			}
		}
	}
	for i, row := range phiguardtest.AllowedInJSON() {
		if n, _, err := store.saveLocked(ctx, "claude-code", fmt.Sprintf("allowed-%d", i), turn(row.Text)); err != nil || n != 1 {
			t.Errorf("turn text refused: %s (n=%d err=%v)", row.Name, n, err)
		}
		if _, err := store.Log("mcp", row.Text, "รับทราบ", "m"); err != nil {
			t.Errorf("log prompt refused: %s: %v", row.Name, err)
		}
	}
	held, files := storedFilesHeld(t, store)
	if len(held) != 0 {
		t.Fatalf("the gate refuses %d of %d stored files as written: %v", len(held), files, held)
	}
	t.Logf("%d blocked and %d allowed rows; %d stored files read back", len(blocked)+len(cleanedNameRows), len(phiguardtest.AllowedInJSON()), files)
}

// D3g class C (Codex: "An/651187" and "1/1017/00230/70/8" passed as working paths): a path is read exactly as
// written, as well as one folder per line.
func TestPathScreenReadsTheWholePath(t *testing.T) {
	for _, row := range phiguardtest.Blocked() {
		if !pathHoldsPatientData(row.Text) {
			t.Errorf("path passed: %s", row.Name)
		}
	}
	for _, row := range phiguardtest.Allowed() {
		if pathHoldsPatientData(row.Text) {
			t.Errorf("path held: %s", row.Name)
		}
	}
}

// D3g class D (Codex: the Claude parser dropped an empty base64 before the counter): every attachment a
// parser sees reaches saveLocked, which counts the ones it cannot store; the count is media_not_saved,
// which shows the Thai notice.
func TestEveryParsedAttachmentIsCounted(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	store.ReadMedia = func(context.Context, string, []byte) (string, bool) {
		return "โอนเงิน 120.00 บาท", true
	}
	dir := safeTempDir(t)
	claude := filepath.Join(dir, "claude.jsonl")
	writeJSONL(t, claude, []any{map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "ดูไฟล์นี้"},
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": ""}},
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png"}},
		map[string]any{"type": "image", "source": map[string]any{"type": "url", "url": "https://example.com/slip.png"}},
		map[string]any{"type": "image"},
		map[string]any{"type": "document", "source": map[string]any{"type": "base64", "media_type": "application/pdf", "data": ""}},
		map[string]any{"type": "document", "source": map[string]any{"type": "file", "file_id": "f1"}},
	}}}})
	codex := filepath.Join(dir, "codex.jsonl")
	writeJSONL(t, codex, []any{map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []any{
		map[string]any{"type": "input_text", "text": "ดูไฟล์นี้"},
		map[string]any{"type": "input_image", "image_url": "data:image/png;base64,"},
		map[string]any{"type": "input_image", "image_url": "data:image/png;base64"},
		map[string]any{"type": "input_image", "image_url": "https://example.com/slip.png"},
		map[string]any{"type": "input_image"},
	}}}})
	for _, c := range []struct {
		name  string
		parse func(string) ([]ParsedMessage, error)
		path  string
		want  int
	}{{"claude", parseClaudeFile, claude, 6}, {"codex", parseCodexFile, codex, 4}} {
		msgs, err := c.parse(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if n, notSaved, err := store.saveLocked(context.Background(), c.name, "s", msgs); err != nil || n != 1 || notSaved != c.want {
			t.Errorf("%s: n=%d notSaved=%d want %d err=%v", c.name, n, notSaved, c.want, err)
		}
	}
}

// A measured number printed in full can end in 13 digits that pass the ID checksum (disk_gb 156.3252830505371
// in an advisor run); a report holding one must still be saved.
func TestMeasuredNumbersDoNotReadAsIDs(t *testing.T) {
	store := NewStore(safeTempDir(t))
	hw := HardwareSummary{OS: "darwin", Arch: "arm64", RAMGB: 36.1101700230708, DiskGB: 156.3252830505371}
	ev, err := store.ScanDiskEvidence(context.Background(), AdvisorOptions{HomeDir: safeTempDir(t), Hardware: hw})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAdvisorReport(AdvisorReport{GeneratedAt: ev.ScannedAt, Evidence: ev}); err != nil {
		t.Fatalf("advisor report with measured hardware numbers: %v", err)
	}
}

// A stored image is named by its digest and the turn's record names it, so the name is read by the gate with the
// record; spelt in hex, about 3 in 1000 digests hold a 13-digit run that reads as a national ID (D3g).
func TestMediaNamesPassTheGate(t *testing.T) {
	store := NewStore(safeTempDir(t))
	held := 0
	for i := range 2000 {
		rel := store.storeMediaLocked("image/png", []byte(fmt.Sprint("pic", i)))
		if rel == "" || holdsPatientData(`{"media":["`+rel+`"]}`) {
			held++
		}
	}
	if held > 0 {
		t.Fatalf("%d of 2000 stored media names held by the gate", held)
	}
}
