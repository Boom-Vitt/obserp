package datafactory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// D3f: every Data Factory store point runs the shared spelling corpus. A blocked spelling is refused at
// each point; an allowed one is stored. A new spelling is a row in phiguardtest/variants.json.
func TestVariantCorpusAtEveryStorePoint(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	turn := func(text string) []ParsedMessage { return []ParsedMessage{{Role: "user", Text: text}} }
	pic := d3ePNG(t)
	readsAs := func(text string) func(context.Context, string, []byte) (string, bool) {
		return func(context.Context, string, []byte) (string, bool) { return text, true }
	}
	refused := func(err error) bool { return errors.Is(err, phiguard.ErrBlocked) }
	role := func(id, name, kw string) CreateRoleInput {
		return CreateRoleInput{ID: id, Name: name, SystemPrompt: "ตอบเรื่องบัญชี", FilterKeywords: []string{kw}}
	}

	for _, row := range phiguardtest.Blocked() {
		held := map[string]error{}
		_, _, held["turn text"] = store.saveLocked(ctx, "claude-code", "s", turn(row.Text))
		_, _, held["session"] = store.saveLocked(ctx, "claude-code", row.Text, turn("สรุปยอดขาย"))
		_, _, held["source"] = store.saveLocked(ctx, row.Text, "s", turn("สรุปยอดขาย"))
		store.ReadMedia = readsAs(row.Text)
		_, _, held["pasted image"] = store.saveLocked(ctx, "claude-code", "s", d3eTurn(pic))
		store.ReadMedia = nil
		for point, err := range held {
			if !IsHeldPatientData(err) {
				t.Errorf("%s stored: %s (err %v)", point, row.Name, err)
			}
		}
		_, logPrompt := store.Log("mcp", row.Text, "1,200 บาท", "m")
		_, logSource := store.Log(row.Text, "สรุปยอดขาย", "1,200 บาท", "m")
		_, roleKW := store.UpsertBotRole(ctx, role("sales_helper", "ผู้ช่วยขาย", row.Text))
		_, roleID := store.UpsertBotRole(ctx, role(row.Text, "ผู้ช่วยขาย", "ยอดขาย"))
		_, roleName := store.UpsertBotRole(ctx, role("sales_helper", row.Text, "ยอดขาย"))
		for point, err := range map[string]error{"log prompt": logPrompt, "log source": logSource,
			"role keyword": roleKW, "role id": roleID, "role name": roleName} {
			// An id that cleans to nothing is refused before the gate; it is not stored either.
			if !refused(err) && (point != "role id" || err == nil) {
				t.Errorf("%s stored: %s (err %v)", point, row.Name, err)
			}
		}
	}
	if files, _ := filepath.Glob(filepath.Join(store.SessionsDir(), "*", "*")); len(files) != 0 || len(mediaFiles(t, store)) != 0 {
		t.Fatalf("held rows left files: %v %v", files, mediaFiles(t, store))
	}

	// Turns, log prompts and role keywords are stored as JSON, where a real break is written as an escape (A1).
	for i, row := range phiguardtest.AllowedInJSON() {
		session := fmt.Sprintf("allowed-%d", i)
		if n, _, err := store.saveLocked(ctx, "claude-code", session, turn(row.Text)); err != nil || n != 1 {
			t.Errorf("turn text refused: %s (n=%d err=%v)", row.Name, n, err)
		}
		if _, err := store.Log("mcp", row.Text, "รับทราบ", "m"); err != nil {
			t.Errorf("log prompt refused: %s: %v", row.Name, err)
		}
		if _, err := store.UpsertBotRole(ctx, role("sales_helper", "ผู้ช่วยขาย", row.Text)); err != nil {
			t.Errorf("role keyword refused: %s: %v", row.Name, err)
		}
	}
	for i, row := range phiguardtest.Allowed() {
		session := fmt.Sprintf("allowed-%d", i)
		store.ReadMedia = readsAs(row.Text)
		if n, notSaved, err := store.saveLocked(ctx, "claude-code", session+"-image", d3eTurn(pic)); err != nil || n != 1 || notSaved != 0 {
			t.Errorf("pasted image refused: %s (n=%d notSaved=%d err=%v)", row.Name, n, notSaved, err)
		}
		store.ReadMedia = nil
	}
}

// D3f: the OCR index stores each manifest row's text and image name, so it runs the corpus too.
func TestVariantCorpusAtTheOCRIndex(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	index := func(rows []phiguardtest.Row) OCRResult {
		dir := filepath.Join(safeTempDir(t), "slips")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		var manifest []any
		for i, row := range rows {
			img := fmt.Sprintf("p%d.png", i)
			if err := os.WriteFile(filepath.Join(dir, img), []byte("png"), 0o600); err != nil {
				t.Fatal(err)
			}
			manifest = append(manifest, map[string]any{"image": img, "text": row.Text})
		}
		writeJSONL(t, filepath.Join(dir, "manifest.jsonl"), manifest)
		res, _ := store.AddOCR(dir)
		return res
	}
	// The index is one JSONL file screened as written, so a real break reads as an escape (A1).
	blocked, allowed := phiguardtest.Blocked(), phiguardtest.AllowedInJSON()
	if res := index(blocked); res.PatientData != len(blocked) || res.Total != 0 {
		t.Errorf("OCR text: %d of %d blocked rows held, %d indexed", res.PatientData, len(blocked), res.Total)
	}
	if res := index(allowed); res.PatientData != 0 || res.Total != len(allowed) {
		t.Errorf("OCR text: %d of %d allowed rows indexed, %d held", res.Total, len(allowed), res.PatientData)
	}
	t.Logf("OCR index ran %d blocked and %d allowed rows", len(blocked), len(allowed))
}

// D3f (Codex): a pasted file whose base64 did not decode was dropped with no notice; it now counts as not saved.
func TestUnreadablePastedFileIsCounted(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	store.ReadMedia = func(context.Context, string, []byte) (string, bool) {
		return "โอนเงิน 120.00 บาท", true
	}
	turn := []ParsedMessage{{Role: "user", Text: "ดูสลิปนี้", Media: []PastedMedia{
		{MediaType: "image/png", Data: "not base64 at all ***"},
		{MediaType: "image/png", Data: ""},
	}}}
	if n, notSaved, err := store.saveLocked(context.Background(), "claude-code", "bad-file", turn); err != nil || n != 1 || notSaved != 2 {
		t.Fatalf("n=%d notSaved=%d err=%v", n, notSaved, err)
	}
}

// D3f (Codex): once the sweep's OCR deadline had passed, each pasted image was still decoded and re-encoded
// under the store lock (four 2048² images: 51 ms). Past the deadline they are now counted, not converted.
func TestNoImageIsConvertedPastTheDeadline(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	reads := 0
	store.ReadMedia = func(context.Context, string, []byte) (string, bool) {
		reads++
		return "โอนเงิน 120.00 บาท", true
	}
	var big bytes.Buffer
	if err := png.Encode(&big, image.NewGray(image.Rect(0, 0, 2048, 2048))); err != nil {
		t.Fatal(err)
	}
	// Under -race, regexp buffers for screening and saving the captions alone can exceed 4 MiB.
	var turns, images []ParsedMessage
	for i := 0; i < 4; i++ {
		turn := d3eTurn(big.Bytes())[0]
		turns = append(turns, turn)
		turn.Text = ""
		images = append(images, turn)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, notSaved, err := store.saveLocked(ctx, "claude-code", "late", images)
	runtime.ReadMemStats(&after)
	// One 2048² decode alone allocates 4 MiB; four would pass 16 MiB.
	if alloc := after.TotalAlloc - before.TotalAlloc; err != nil || notSaved != 4 || reads != 0 || alloc > 4<<20 {
		t.Fatalf("err=%v notSaved=%d reads=%d alloc=%d", err, notSaved, reads, alloc)
	}

	// The same deadline must still let the captions through without reading the images.
	if n, notSaved, err := store.saveLocked(ctx, "claude-code", "late", turns); err != nil || n != 4 || notSaved != 4 || reads != 0 {
		t.Fatalf("with captions: err=%v saved=%d notSaved=%d reads=%d", err, n, notSaved, reads)
	}
}
