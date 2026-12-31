package datafactory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// r11: an OCR image named for two labels, the first with a short number ("AN 12-AN 651187.png"), was stored
// because the dropped short number ate the next label. Every paired row the integration gate refuses is an
// image name here; none may be stored, and the clean record beside them must be.
func TestR11OCRPairedLabelImagesNeverStored(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	dir := safeTempDir(t)
	rows := []any{map[string]any{"image": "receipt.png", "text": "ใบเสร็จค่ายา 128.50 บาท ร้านมะลิ"}}
	write := func(img string) {
		p := filepath.Join(dir, img)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("png"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("receipt.png")
	refused := 0
	for _, r := range phiguardtest.PairedRows() {
		img := r + ".png"
		if r10Oracle(img) || strings.Contains(img, "..") || strings.HasPrefix(img, "/") {
			continue
		}
		write(img)
		rows = append(rows, map[string]any{"image": img, "text": "ใบเสร็จค่ายา 90.00 บาท"})
		refused++
	}
	if refused == 0 {
		t.Fatal("no paired row is refused by the integration gate; the table lost its point")
	}
	writeJSONL(t, filepath.Join(dir, "manifest.jsonl"), rows)
	res, err := store.AddOCR(dir)
	if err != nil {
		t.Fatalf("AddOCR: %v", err)
	}
	out, _ := os.ReadFile(res.OutputFile)
	if res.Total != 1 || !strings.Contains(string(out), "receipt.png") {
		t.Fatalf("AddOCR stored %d records of %d paired images refused by integration (want only receipt.png):\n%.2000s", res.Total-1, refused, out)
	}
}
