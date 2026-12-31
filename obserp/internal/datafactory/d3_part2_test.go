package datafactory

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func mediaFiles(t *testing.T, store *Store) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(store.MediaDir(), "*", "*"))
	return files
}

// Row 33: a pasted image was stored without being read, so a patient number inside it went to the Data Factory.
func TestMediaIsScreenedBeforeItIsStored(t *testing.T) {
	d3RequireGated(t, d3HN)
	pic := base64.StdEncoding.EncodeToString(d3ePNG(t))
	turn := []ParsedMessage{{Role: "user", Text: "ดูสลิปนี้ให้หน่อย", Media: []PastedMedia{{MediaType: "image/png", Data: pic}}}}

	// No OCR reader: the bytes are dropped, the screened text is kept, and the drop is counted.
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	n, notSaved, err := store.saveLocked(context.Background(), "claude-code", "no-reader", turn)
	if err != nil || n != 1 || notSaved != 1 || len(mediaFiles(t, store)) != 0 {
		t.Fatalf("unscreened media: n=%d notSaved=%d err=%v files=%v", n, notSaved, err, mediaFiles(t, store))
	}

	// The image holds a patient number: the whole turn is held and nothing is written.
	store.ReadMedia = func(context.Context, string, []byte) (string, bool) { return "ใบเสร็จ " + d3HN, true }
	if _, _, err := store.saveLocked(context.Background(), "claude-code", "patient", turn); !IsHeldPatientData(err) {
		t.Fatalf("patient image: err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.SessionsDir(), "claude-code", "patient.jsonl")); !os.IsNotExist(err) || len(mediaFiles(t, store)) != 0 {
		t.Fatalf("patient image left files behind: %v %v", err, mediaFiles(t, store))
	}

	// A clean image is kept.
	store.ReadMedia = func(context.Context, string, []byte) (string, bool) {
		return "โอนเงิน 120.00 บาท", true
	}
	if n, notSaved, err := store.saveLocked(context.Background(), "claude-code", "clean", turn); err != nil || n != 1 || notSaved != 0 || len(mediaFiles(t, store)) != 1 {
		t.Fatalf("clean image: n=%d notSaved=%d err=%v", n, notSaved, err)
	}
}

func ocrFolder(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeJSONL(t, filepath.Join(dir, "manifest.jsonl"), []any{map[string]any{"image": "a.png", "text": "ใบเสร็จ 50 บาท"}})
}

// F18: the index file was named after the folder's base name, so two "slips" folders overwrote each other
// and a Thai folder name became unknown.jsonl.
func TestOCRIndexFileIsKeyedByFolderPath(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	base := safeTempDir(t)
	outs := map[string]bool{}
	for _, dir := range []string{filepath.Join(base, "a", "slips"), filepath.Join(base, "b", "slips"), filepath.Join(base, "ใบเสร็จ")} {
		ocrFolder(t, dir)
		res, err := store.AddOCR(dir)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(res.OutputFile) == "unknown.jsonl" || outs[res.OutputFile] {
			t.Fatalf("index file %s collides", res.OutputFile)
		}
		outs[res.OutputFile] = true
		again, err := store.AddOCR(dir)
		if err != nil || again.OutputFile != res.OutputFile {
			t.Fatalf("reindexing %s wrote %s, want %s (%v)", dir, again.OutputFile, res.OutputFile, err)
		}
	}
}

// F18: a cancelled scan or an unreadable manifest replaced the old index with a partial one.
func TestOCRIndexKeepsOldFileOnCancelOrReadError(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	dir := safeTempDir(t)
	ocrFolder(t, dir)
	res, err := store.AddOCR(dir)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(res.OutputFile)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.AddOCRContext(ctx, dir); err == nil {
		t.Fatal("a cancelled scan still wrote an index")
	}
	ocrFolder(t, filepath.Join(dir, "more"))
	bad := filepath.Join(dir, "more", "manifest.jsonl")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(bad, 0o600) }()
	if _, err := store.AddOCR(dir); err == nil {
		t.Fatal("an unreadable manifest was skipped silently")
	}
	if after, _ := os.ReadFile(res.OutputFile); string(after) != string(before) {
		t.Fatalf("old index replaced:\n%s\nwant\n%s", after, before)
	}
}

// F18: a transcript the sweep could not read vanished from the counts.
func TestCollectCountsUnreadableTranscripts(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	home := safeTempDir(t)
	sess := filepath.Join(home, ".codex", "sessions", "2026")
	if err := os.MkdirAll(sess, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(sess, "locked.jsonl")
	if err := os.WriteFile(bad, []byte("{}\n"), 0); err != nil {
		t.Fatal(err)
	}
	res, err := store.Collect(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range res.Sources {
		if src.Source == "codex" && src.Found == 1 && src.Failed == 1 {
			return
		}
	}
	t.Fatalf("unreadable transcript not reported: %+v", res.Sources)
}

// cancelAfter reports a cancellation from its (after+1)th Err call while the database still answers,
// as when a request ends partway through the scan.
type cancelAfter struct {
	context.Context
	calls *int
	after int
}

func (c cancelAfter) Err() error {
	*c.calls++
	if c.after >= 0 && *c.calls > c.after {
		return context.Canceled
	}
	return nil
}

// F20: a cancelled build broke out of the scan and still replaced the dataset with the partial rows.
func TestBuildRoleDatasetCancelledKeepsOldFiles(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	if err := store.EnsureDefaultBotRoles(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i, pair := range [][2]string{
		{"คำนวณ VAT 7% สำหรับยอด 10000 บาทเป็นสตางค์", "ยอดฐาน 1000000 สตางค์ VAT 7% = 70000 สตางค์ รวม 1070000 สตางค์"},
		{"หัก ณ ที่จ่าย ภ.ง.ด.53 3% คำนวณอย่างไรใน ledger", "หัก ณ ที่จ่าย 3% จากฐานก่อน VAT = 30000 สตางค์ บันทึกลง ledger WHT payable"},
		{"Explain Credit Note VAT adjustment in Thai accounting", "Issue a Credit Note referencing original tax invoice and reduce VAT 7% satang ledger."},
		{"How does satang rounding work on multi-line invoice totals?", "Accumulate line totals in integer BIGINT satang and compute VAT 7% once cleanly."},
	} {
		if _, err := store.Save("claude-code", "erp-"+string(rune('a'+i)), []ParsedMessage{{Role: "user", Text: pair[0]}, {Role: "assistant", Text: pair[1]}}); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	full, err := store.BuildRoleDataset(cancelAfter{context.Background(), &calls, -1}, "erp_accountant")
	if err != nil || full.TrainExamples+full.ValidExamples < 4 {
		t.Fatalf("full build: %+v %v", full, err)
	}
	dir := store.RoleDir("erp_accountant")
	old := "{\"messages\":[]}\n"
	for k := 0; k < calls; k++ {
		for _, f := range []string{"train.jsonl", "valid.jsonl"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte(old), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		n := 0
		ds, err := store.BuildRoleDataset(cancelAfter{context.Background(), &n, k}, "erp_accountant")
		if err == nil {
			if ds.TrainExamples+ds.ValidExamples != full.TrainExamples+full.ValidExamples {
				t.Fatalf("cancel at call %d published a partial dataset: %+v, full %+v", k+1, ds, full)
			}
			continue
		}
		for _, f := range []string{"train.jsonl", "valid.jsonl"} {
			if got, _ := os.ReadFile(filepath.Join(dir, f)); string(got) != old {
				t.Fatalf("cancel at call %d replaced %s: %q", k+1, f, got)
			}
		}
	}
}
