package datafactory

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// Item 271 review 2, class 6: an imported medical image is held before the OCR engine reads it, and a viewer
// overlay OCR reads back is held before the page is kept. A scanned paper page still reaches OCR once.
func TestR2OCRPagesHoldMedicalImages(t *testing.T) {
	encode := func(shade func(x, y int) uint8) []byte {
		img := image.NewGray(image.Rect(0, 0, 256, 256))
		for y := range 256 {
			for x := range 256 {
				img.SetGray(x, y, color.Gray{Y: shade(x, y)})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	ct := encode(func(x, y int) uint8 {
		dx, dy := x-128, y-128
		if r2 := dx*dx + dy*dy; r2 < 100*100 {
			return uint8(60 + r2*140/(100*100) + (x^y)&15)
		}
		return uint8(4 + (x*7+y*13)%6)
	})
	page := encode(func(x, y int) uint8 {
		if y%16 < 3 && x > 16 && x < 240 {
			return 20
		}
		return 250
	})
	run := func(img []byte, text string) (ExtractedDoc, int) {
		calls := 0
		ocr := func(context.Context, string, int, []byte) (PageOCRResult, error) {
			calls++
			return PageOCRResult{Text: text}, nil
		}
		doc, _ := ocrImagePages(context.Background(), "scan.png", [][]byte{img}, "ภาพ", ocr)
		return doc, calls
	}
	if doc, n := run(ct, "ใบเสร็จรับเงิน 250.00 บาท"); n != 0 || !doc.Flagged || doc.ReasonTH == "" {
		t.Errorf("CT page: %d OCR calls, flagged %v %q; want 0 calls and a Thai reason", n, doc.Flagged, doc.ReasonTH)
	}
	if doc, n := run(page, "CT ABDOMEN W:400 L:40\nSe: 3 Im: 42"); n != 1 || !doc.Flagged || strings.Contains(doc.Body, "ABDOMEN") {
		t.Errorf("overlay page: %d OCR calls, flagged %v, body %q; want 1 call and held", n, doc.Flagged, doc.Body)
	}
	if doc, n := run(page, "ใบเสร็จรับเงิน ข้าวสาร 1 ถุง 250.00 บาท"); n != 1 || doc.Flagged {
		t.Errorf("paper page: %d OCR calls, flagged %v %q; want 1 call, kept", n, doc.Flagged, doc.ReasonTH)
	}
}
