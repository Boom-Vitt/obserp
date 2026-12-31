package datafactory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func extractThaiPDF(t *testing.T, data []byte) ExtractedDoc {
	t.Helper()
	path := filepath.Join(safeTempDir(t), "example.pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := ExtractKnowledgeDocument(t.Context(), path, func(context.Context, string, int, []byte) (PageOCRResult, error) {
		t.Fatal("text layer unexpectedly sent to OCR")
		return PageOCRResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestThaiPDFTextQuality(t *testing.T) {
	// makeTextPDF has literal UTF-16 operators but no renderable font or
	// cross-reference table. It proves decoding, not page completeness.
	for _, s := range []string{
		"สีฟ้า A-7",
		"ปี\nสี\nดี\nมี",
		"ชื่อ | รุ่น | จำนวน\nเก้าอี้ | B-25 | ๒\fแผนก B\nแถวซ้าย    แถวขวา",
	} {
		if got, review := extractPDFText(t.Context(), "", "", makeTextPDF(s)); review || got != s {
			t.Errorf("clean literal text %q changed: %q review=%v", s, got, review)
		}
	}
	for _, s := range []string{
		"ชั้น 2\nที่\nสี่\nวันพุธ เวลา 08:10 ถึง 15:00 น.",
		"A & B\nสีแดง สีเขียว สีฟ้า\nหมายเลข 123-45/67",
	} {
		if doc := extractThaiPDF(t, makeTextPDF(s)); doc.Flagged || doc.Body != s {
			t.Errorf("clean text %q changed: %+v", s, doc)
		}
	}
	for _, s := range []string{
		"วิ\n\nถี\n\nส้\n\nชื่\n\nข้อมูลในเอกสารยังอ่านได้บางส่วน",
		"เอกสารมีบางส่วนที่เสียหาย\n้\nหัวข้อการตรวจทาน",
		"หัวข้อปกติและเนื้อหาเพียงพอ\fโครงก�ารใหม่นี้",
		"ข้อความภาษาไทยที่อ่านไม่ออก ก ิ จ ก ร ร ม",
		"ก ร ะ ด า ษ ท ด ส อ บ รายการสั่งพิมพ์",
		"ข้อความภาษาไทยที่สลับตำแหน่งสระและวรรณยุกต์ ส้ิม",
	} {
		doc := extractThaiPDF(t, makeTextPDF(s))
		if !doc.Flagged || doc.Body != "" || !strings.Contains(doc.ReasonTH, "ตรวจสอบ") {
			t.Errorf("expected review with no body for %q: %+v", s, doc)
		}
	}
	if doc := extractThaiPDF(t, makeTextPDF("ระเบียนภาษาไทย หมายเลข HN 651187")); !doc.Flagged || doc.Body != "" {
		t.Errorf("patient text escaped screening: %+v", doc)
	}
}

// A tiny font maps one glyph to each run. The /ActualText spans surround
// translated text objects, so readers cannot use the span's origin as its baseline.
func thaiSpanPDF(replacement string) []byte {
	rows := [][]string{
		{"Inventory & FAQ #11"},
		{"เอกสาร", "สั", "ญญา ", "น้ำ", "ผึ้", "ง", "สี", "ฟ้า", " / E-77"},
		{"พั", "สดุ", "ที่", "จุด A: 11:30"},
	}
	var content, mapping strings.Builder
	utf16Hex := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			fmt.Fprintf(&b, "%04X", r)
		}
		return b.String()
	}
	n := 0
	for i, row := range rows {
		for j, s := range row {
			glyph := 'A' + n
			n++
			fmt.Fprintf(&mapping, "<%02X> <%s>\n", glyph, utf16Hex(s))
			run := fmt.Sprintf("q 1 0 0 1 50 %d cm BT /F1 12 Tf 1 0 0 1 %.1f 0 Tm <%02X> Tj ET Q", 750-24*i, 7.2*float64(j), glyph)
			switch s {
			case "สั", "น้ำ", "ผึ้", "สี", "พั", "ที่":
				if s == "สี" && replacement != "" {
					s = replacement
				}
				run = "/Span << /ActualText <FEFF" + utf16Hex(s) + "> >> BDC " + run + " EMC"
			}
			fmt.Fprintln(&content, run)
		}
	}
	stream := func(s string) string {
		return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s)
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 2 /Kids [3 0 R 7 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Courier /ToUnicode 6 0 R >>",
		stream(content.String()),
		stream(fmt.Sprintf("1 begincodespacerange\n<00> <FF>\nendcodespacerange\n%d beginbfchar\n%sendbfchar", n, mapping.String())),
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F2 << /Type /Font /Subtype /Type1 /BaseFont /Courier >> >> >> /Contents 8 0 R >>",
		stream("BT /F2 12 Tf 50 750 Td (A-1 | 09:15) Tj 0 -16 Td (B-2 | 10:20) Tj ET"),
	}
	var pdf, offsets strings.Builder
	pdf.WriteString("%PDF-1.4\n")
	for i, o := range objects {
		fmt.Fprintf(&offsets, "%010d 00000 n \n", pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	fmt.Fprintf(&pdf, "xref\n0 9\n0000000000 65535 f \n%strailer\n<< /Size 9 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", offsets.String(), pdf.Len())
	return []byte(pdf.String())
}

func TestThaiPDFActualText(t *testing.T) {
	// With no readable Poppler input the literal parser cannot decode the font.
	doc, err := parsePDFDocument(t.Context(), filepath.Join(safeTempDir(t), "missing.pdf"), thaiSpanPDF(""), nil)
	if err != nil || !doc.Flagged || doc.Body != "" || doc.KindLabelTH != "PDF ข้อความ" {
		t.Fatalf("unsupported replacement text should require review: %+v err=%v", doc, err)
	}
	bin := knowledgeFirstBinary("pdftotext", "/opt/homebrew/bin/pdftotext", "/usr/local/bin/pdftotext")
	if bin == "" || knowledgeFirstBinary(filepath.Join(filepath.Dir(bin), "pdftohtml")) == "" {
		t.Skip("requires local Poppler tools")
	}
	const want = "Inventory & FAQ #11\nเอกสารสัญญา น้ำผึ้งสีฟ้า / E-77\nพัสดุที่จุด A: 11:30\fA-1 | 09:15\nB-2 | 10:20"
	doc = extractThaiPDF(t, thaiSpanPDF(""))
	if doc.Flagged || doc.Title != "Inventory & FAQ #11" || doc.Body != want {
		t.Errorf("want %q, got %+v", want, doc)
	}
	if doc := extractThaiPDF(t, thaiSpanPDF("สี่")); !doc.Flagged || doc.Body != "" {
		t.Errorf("conflicting text and visible glyphs silently accepted: %+v", doc)
	}
}

func TestThaiPDFReconcile(t *testing.T) {
	const fragmented = "สั\n\nผึ้\n\nสี\n\nญญาน้ำงฟ้า"
	const raw = "สั\nญญา\nน้ำ\nผึ้\nง\nสี\nฟ้า"
	const want = "สัญญาน้ำผึ้งสีฟ้า"
	const spaced = "ก ร ะ ด า ษ ท ด ส อ บ รายการสั่งพิมพ์"
	const stacked = "ก\nร\nะ\nด\nา\nษ\nท\nด\nส\nอ\nบ"
	layout := func(text string) []byte {
		return []byte(`<pdf2xml><page><text top="10" left="10" height="12" width="100">` + text + `</text></page></pdf2xml>`)
	}
	for _, tc := range []struct {
		name, original, raw string
		xml                 []byte
		want                string
	}{
		{"nested styles", fragmented, raw, layout("<i><b>สัญญา</b>น้ำผึ้ง</i>สีฟ้า"), want},
		{"intentional spacing", spaced, spaced, layout(spaced), spaced},
		{"stacked glyphs", stacked, stacked, layout(stacked), ""},
		{"different spacing", spaced, strings.Replace(spaced, "ก ร", "กร", 1), layout(spaced), ""},
		{"conflict", fragmented, strings.Replace(raw, "สี", "สี่", 1), layout(want), ""},
		{"reordered", fragmented, strings.Replace(raw, "ผึ้\nง\nสี", "สี\nง\nผึ้", 1), layout(want), ""},
		{"raw truncated", fragmented, strings.TrimSuffix(raw, "ฟ้า"), layout(want), ""},
		{"both truncated", fragmented, strings.TrimSuffix(raw, "ฟ้า"), layout("สัญญาน้ำผึ้งสี"), ""},
		{"XML truncated", fragmented, raw, layout(want)[:80], ""},
		{"missing page", fragmented + "\f", raw + "\f", layout(want), ""},
		{"different marks", fragmented, strings.Replace(raw, "น้ำ", "นํ้า", 1), layout(want), ""},
		{"invalid order", "ส้ิม", "ส้ิม", layout("ส้ิม"), ""},
	} {
		if got := reconcileThaiPDF(tc.original, tc.xml, tc.raw); got != tc.want {
			t.Errorf("%s got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestThaiPDFMissingPopplerAndCancellation(t *testing.T) {
	for _, data := range [][]byte{
		thaiSpanPDF(""), pageCoveragePDF(t, "BT /T 14 Tf 12 152 Td (ABCDEFGHABCDEFGHABCDEFGH) Tj ET"),
	} {
		if got, review := extractPDFText(t.Context(), "", "", data); !review || got != "" {
			t.Errorf("literal fallback accepted encoded glyphs: %q", got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	doc, err := parsePDFDocument(ctx, filepath.Join(safeTempDir(t), "cancelled.pdf"), thaiSpanPDF(""), nil)
	if err != context.Canceled || doc.Flagged || doc.Body != "" {
		t.Fatalf("cancelled run converted to review: %+v err=%v", doc, err)
	}
}

func TestThaiPDFPageGeometry(t *testing.T) {
	first := pdfTextRun{Top: 10, Left: 30, Width: 20, Height: 14, Text: "สีฟ้า"}
	mixed := pdfTextRun{Top: 14, Left: 50, Width: 30, Height: 10, Text: " #A-1"}
	next := pdfTextRun{Top: 28, Left: 30, Width: 40, Height: 14, Text: "แถวถัดไป"}
	if got := thaiPDFLines([]pdfTextRun{first, mixed, next}); got != "สีฟ้า #A-1\nแถวถัดไป" {
		t.Errorf("mixed baselines: %q", got)
	}
	column := mixed
	column.Left = 300
	for _, runs := range [][]pdfTextRun{{first, column}, {next, first}, {first, first}} {
		if got := thaiPDFLines(runs); got != "" {
			t.Errorf("guessed reading order for ambiguous geometry: %q", got)
		}
	}
}

func TestThaiPDFShortCaptionStillChecksScan(t *testing.T) {
	path := filepath.Join(safeTempDir(t), "caption.pdf")
	data := append(makeTextPDF("ตารางเวร"), makeScannedPDFWithJPEGs(makeSyntheticScanJPEG(t, 25))...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := ExtractKnowledgeDocument(t.Context(), path, func(context.Context, string, int, []byte) (PageOCRResult, error) {
		return PageOCRResult{}, &PageRefusedError{ReasonTH: "งดอ่านภาพ"}
	})
	if err != nil || !doc.Flagged || doc.Body != "" || doc.ReasonTH != "งดอ่านภาพ" {
		t.Fatalf("scan refusal lost: %+v err=%v", doc, err)
	}
}

// A real page tree, text font and drawing commands. The caption maps each glyph
// through ToUnicode. Only the scan and logo fixtures have an image resource.
func pageCoveragePDF(t *testing.T, streams ...string) []byte {
	t.Helper()
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>", "",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Courier /ToUnicode 4 0 R >>",
	}
	stream := func(attrs, s string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", attrs, len(s), s)
	}
	var cmap strings.Builder
	for i, r := range []rune("ตารางเวร") {
		fmt.Fprintf(&cmap, "<%02X> <%04X>\n", 'A'+i, r)
	}
	objects = append(objects, stream("", "1 begincodespacerange\n<00> <FF>\nendcodespacerange\n8 beginbfchar\n"+cmap.String()+"endbfchar"))
	image := ""
	if strings.Contains(strings.Join(streams, ""), "/Im") {
		objects = append(objects, stream("/Type /XObject /Subtype /Image /Width 240 /Height 160 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", string(makeSyntheticScanJPEG(t, 25))))
		image = "/XObject << /Im 5 0 R >>"
	}
	var kids, pdf, offsets strings.Builder
	for _, content := range streams {
		fmt.Fprintf(&kids, "%d 0 R ", len(objects)+1)
		page := fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 250 180] /Resources << /Font << /T 3 0 R /F << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> %s >> /Contents %d 0 R >>", image, len(objects)+2)
		objects = append(objects, page, stream("", content))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), len(streams))
	pdf.WriteString("%PDF-1.4\n")
	for i, obj := range objects {
		fmt.Fprintf(&offsets, "%010d 00000 n \n", pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, offsets.String(), len(objects)+1, pdf.Len())
	return []byte(pdf.String())
}

func TestThaiPDFPageCoverage(t *testing.T) {
	for _, tool := range []string{"pdftotext", "pdftoppm"} {
		if knowledgeFirstBinary(tool, "/opt/homebrew/bin/"+tool, "/usr/local/bin/"+tool) == "" {
			t.Skip("requires local Poppler tools")
		}
	}
	const (
		caption = "BT /T 14 Tf 12 152 Td (ABCDEFGH) Tj ET"
		vector  = " 3 w 10 10 220 125 re S 10 65 m 230 65 l S 90 10 m 90 135 l S"
		scan    = "q 240 0 0 160 5 5 cm /Im Do Q"
		body    = "Office operating instructions section A"
		typed   = "BT /F 10 Tf 10 145 Td (" + body + ") Tj ET"
		read    = "ตารางเวรประจำสัปดาห์ ตรวจเอกสารก่อนเปิดสำนักงาน"
	)
	for _, tc := range []struct {
		name    string
		streams []string
		page    int
		want    string
	}{
		{"caption-and-paths", []string{caption + vector}, 1, read},
		{"caption-then-paths", []string{caption, vector}, 2, "ตารางเวร\f" + read},
		{"scan-last", []string{typed, scan}, 2, body + "\f" + read},
		{"scan-first", []string{scan, typed}, 1, read + "\f" + body},
		{"short-notice", []string{caption}, 0, "ตารางเวร"},
		{"scan-middle", []string{typed, scan, typed}, 2, body + "\f" + read + "\f" + body},
		{"text", []string{typed, typed}, 0, body + "\f" + body},
		{"logo", []string{typed + " q 12 0 0 8 5 5 cm /Im Do Q"}, 0, body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(safeTempDir(t), "pages.pdf")
			data := pageCoveragePDF(t, tc.streams...)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"success", "unavailable", "failure", "refusal"} {
				var calls []int
				var ocr PageOCRFunc = func(_ context.Context, _ string, page int, _ []byte) (PageOCRResult, error) {
					calls = append(calls, page)
					if mode == "failure" {
						return PageOCRResult{}, fmt.Errorf("unreadable scan")
					}
					if mode == "refusal" {
						return PageOCRResult{}, &PageRefusedError{ReasonTH: "งดอ่านภาพ"}
					}
					return PageOCRResult{Text: read}, nil
				}
				if mode == "unavailable" {
					ocr = nil
				}
				doc, err := ExtractKnowledgeDocument(t.Context(), path, ocr)
				t.Logf("%s calls=%v failed=%v flagged=%v body=%q", mode, calls, doc.FailedPages, doc.Flagged, doc.Body)
				if err != nil {
					t.Fatal(err)
				}
				switch {
				case tc.page == 0:
					if len(calls) != 0 || doc.Flagged || doc.Body != tc.want {
						t.Errorf("changed healthy text: %+v", doc)
					}
					return
				case mode == "unavailable":
					if !doc.Flagged || doc.Body != "" {
						t.Errorf("missing OCR accepted incomplete text: %+v", doc)
					}
				case len(calls) != 1 || calls[0] != tc.page:
					t.Errorf("want OCR only on page %d", tc.page)
				case mode == "refusal":
					if !doc.Flagged || doc.Body != "" || !strings.Contains(doc.ReasonTH, "งดอ่านภาพ") {
						t.Errorf("refusal must flag the whole file: %+v", doc)
					}
				case mode == "failure":
					partial := strings.Trim(strings.Replace(tc.want, read, "", 1), "\f")
					partial = strings.ReplaceAll(partial, "\f\f", "\f")
					if len(doc.FailedPages) != 1 || doc.FailedPages[0] != tc.page || doc.Flagged != (partial == "") || doc.ReasonTH == "" || doc.Body != partial {
						t.Errorf("lost failed page or retained incomplete OCR: %+v", doc)
					}
				case doc.Flagged || doc.Body != tc.want || len(doc.FailedPages) != 0:
					t.Errorf("want %q, got %+v", tc.want, doc)
				}
			}
		})
	}
}

func TestThaiPDFMixedPageGuards(t *testing.T) {
	const typed = "BT /F 10 Tf 10 145 Td (Office operating instructions section A) Tj ET"
	const scan = "q 240 0 0 160 5 5 cm /Im Do Q"
	pages := []string{scan}
	for len(pages) <= knowledgeMaxPDFPages {
		pages = append(pages, typed)
	}
	for _, data := range [][]byte{
		pageCoveragePDF(t, pages...),
		pageCoveragePDF(t, "BT /F 10 Tf 10 145 Td (HN 651187) Tj ET", scan),
	} {
		if doc := extractThaiPDF(t, data); !doc.Flagged || doc.Body != "" {
			t.Fatalf("incomplete or sensitive document accepted: %+v", doc)
		}
	}
}
