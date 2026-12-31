package datafactory

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKnowledgeSaveLearnListForget(t *testing.T) {
	tmp := safeTempDir(t)
	store := NewStore(filepath.Join(tmp, "df"))
	defer func() { _ = store.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := store.SaveKnowledgeFile("", "installer.exe", strings.NewReader("exe")); !errors.Is(err, ErrKnowledgeUnsupported) {
		t.Fatalf("exe upload: %v, want ErrKnowledgeUnsupported", err)
	}
	if _, err := store.SaveKnowledgeFile("", "big.txt", bytes.NewReader(make([]byte, KnowledgeMaxFileBytes+1))); !errors.Is(err, ErrKnowledgeTooLarge) {
		t.Fatalf("oversized upload: %v, want ErrKnowledgeTooLarge", err)
	}
	// A crafted name cannot leave KnowledgeDir.
	escaped, err := store.SaveKnowledgeFile("../..", "../../.evil.md", strings.NewReader("# Evil\nตารางเวรห้องฉุกเฉิน"))
	if err != nil {
		t.Fatal(err)
	}
	if escaped != filepath.Join(store.KnowledgeDir(), "evil.md") {
		t.Fatalf("crafted name stored at %s", escaped)
	}
	leave, err := store.SaveKnowledgeFile("Policies/HR", "leave.md", strings.NewReader("# Leave\nลาพักร้อนได้ปีละ 10 วัน"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveKnowledgeFile(`Policies\HR`, "leave.md", strings.NewReader("# Leave\nลาพักร้อนได้ปีละ 12 วัน")); err != nil {
		t.Fatalf("replacing a same-named document: %v", err)
	}
	// A folder the pipeline would skip is renamed so its documents are still learned.
	if built, err := store.SaveKnowledgeFile("Policies/build", "notes.txt", strings.NewReader("x")); err != nil ||
		built != filepath.Join(store.KnowledgeDir(), "Policies", "build_", "notes.txt") {
		t.Fatalf("skipped folder name: %s %v", built, err)
	}
	// A document from the person's own folder, learned by an admin run.
	ownDir := filepath.Join(tmp, "home", "notes")
	if err := os.MkdirAll(ownDir, 0o700); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(ownDir, "own.md")
	if err := os.WriteFile(own, []byte("# Own\nบันทึกส่วนตัว"), 0o600); err != nil {
		t.Fatal(err)
	}

	// #1028 runs the pipeline only on confirmed folders; both are temp folders this test made.
	confirmTestPipelineRoots(t, ctx, store, store.KnowledgeDir(), ownDir)
	for _, root := range []string{store.KnowledgeDir(), ownDir} {
		if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
			HomeDir: filepath.Join(tmp, "home"), Roots: []string{root}, IncludeDisk: true, MaxContentBytes: KnowledgeMaxContentBytes,
		}); err != nil {
			t.Fatal(err)
		}
	}
	files, total, err := store.LearnedFiles(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	byName := byNameOf(files)
	if total != 4 || len(files) != 4 || byName["leave.md"].Source != "Policies" || byName["notes.txt"].Source != "Policies" || byName["evil.md"].Source != "knowledge" {
		t.Fatalf("learned files = %d %+v", total, files)
	}

	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE gv_nodes SET summary = '[AI] quotes the documents' WHERE kind = 'community'`); err != nil {
		t.Fatal(err)
	}
	countPath := func(p string) (n int) {
		resolved, _ := filepath.EvalSymlinks(filepath.Dir(p))
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE path = ?`, filepath.Join(resolved, filepath.Base(p))).Scan(&n)
		return n
	}
	if countPath(leave) < 2 {
		t.Fatalf("leave.md should have a file node and a chunk, got %d nodes", countPath(leave))
	}

	if ok, err := store.ForgetFile(ctx, byName["leave.md"].ID); err != nil || !ok {
		t.Fatalf("forget leave.md = %v, %v", ok, err)
	}
	if n := countPath(leave); n != 0 {
		t.Fatalf("leave.md still has %d nodes", n)
	}
	if _, err := os.Stat(filepath.Dir(leave)); !os.IsNotExist(err) {
		t.Fatalf("the uploaded copy and its empty folder should be gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.KnowledgeDir(), "Policies", "build_")); err != nil {
		t.Fatalf("a folder that still holds documents must stay: %v", err)
	}
	var aiSummaries int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE kind = 'community' AND summary LIKE '[AI] %'`).Scan(&aiSummaries)
	if aiSummaries != 2 {
		t.Fatalf("only the Policies community summary should be reset, %d [AI] summaries left", aiSummaries)
	}

	// Forgetting a document from the person's own folder never deletes their file.
	if ok, err := store.ForgetFile(ctx, byName["own.md"].ID); err != nil || !ok {
		t.Fatalf("forget own.md = %v, %v", ok, err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("own.md was deleted: %v", err)
	}
	for _, id := range []string{"file:0000", "community:" + shortSHA256(store.KnowledgeDir())} {
		if ok, err := store.ForgetFile(ctx, id); err != nil || ok {
			t.Fatalf("forget %s = %v, %v; want false, nil", id, ok, err)
		}
	}

	// Learning the folder again does not bring the forgotten upload back.
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		HomeDir: filepath.Join(tmp, "home"), Roots: []string{store.KnowledgeDir()}, IncludeDisk: true,
	}); err != nil {
		t.Fatal(err)
	}
	if files, total, err = store.LearnedFiles(ctx, 10); err != nil || total != 2 || byNameOf(files)["evil.md"].ID == "" || byNameOf(files)["notes.txt"].ID == "" {
		t.Fatalf("after forgetting: %d %+v %v", total, files, err)
	}
}

func byNameOf(files []LearnedFile) map[string]LearnedFile {
	out := map[string]LearnedFile{}
	for _, f := range files {
		out[f.Name] = f
	}
	return out
}

func makeSyntheticScanJPEG(t *testing.T, contrastDark uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 240, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 240; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 245, G: 245, B: 245, A: 255})
		}
	}
	// Draw crisp text-like strokes covering >1% of pixels when contrastDark is dark,
	// or faint strokes when contrastDark is high (washed out).
	for y := 30; y < 120; y += 16 {
		for x := 20; x < 210; x++ {
			if (x/3)%2 == 0 {
				img.SetRGBA(x, y, color.RGBA{R: contrastDark, G: contrastDark, B: contrastDark, A: 255})
				img.SetRGBA(x, y+1, color.RGBA{R: contrastDark, G: contrastDark, B: contrastDark, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeSyntheticDOCX(t *testing.T, docXML string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(docXML)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDOCXEmptyTableCells(t *testing.T) {
	const empty = `<w:tc><w:p/></w:tc>`
	cell := func(s string) string { return `<w:tc><w:p><w:r><w:t>` + s + `</w:t></w:r></w:p></w:tc>` }
	row := func(s string) string { return `<w:tr>` + s + `</w:tr>` }
	for _, tc := range []struct{ name, table, want string }{
		{"misaligned", row(cell("ผู้ขาย")+empty+cell("ยอดรวม")) + row(empty+cell("ร้าน ข")+cell("245.00")),
			"ผู้ขาย |  | ยอดรวม\n | ร้าน ข | 245.00"},
		{"trailing", row(cell("ร้าน ก") + cell("  ")), "ร้าน ก |"},
		{"both edges", row(empty + cell("ร้าน ข") + cell("245.00") + empty), "| | ร้าน ข | 245.00 | |"},
		{"omitted edge cells", row(`<w:trPr><w:gridAfter w:val="1"/></w:trPr>`+cell("ผู้ขาย")+cell("ยอดรวม")) +
			row(`<w:trPr><w:gridBefore w:val="1"/></w:trPr>`+cell("ร้าน ข")+cell("245.00")), "ผู้ขาย | ยอดรวม | \n | ร้าน ข | 245.00"},
		{"merged heading", row(`<w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>ผู้ขาย</w:t></w:r></w:p></w:tc>` + cell("ยอดรวม")), "ผู้ขาย |  | ยอดรวม"},
		{"only blanks", row(empty+empty) + row(cell("  ")+empty), ""},
		{"vertical", row(cell("ผู้ขาย")+cell("ร้าน ข")) + row(cell("ยอดรวม")+cell("245.00")),
			"ผู้ขาย | ร้าน ข\nยอดรวม | 245.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := makeSyntheticDOCX(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl>`+tc.table+`</w:tbl></w:body></w:document>`)
			got, err := parseDOCXText(doc)
			if err != nil || strings.TrimSpace(got) != tc.want {
				t.Fatalf("Word table = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestDOCXTableExpansionLimit(t *testing.T) {
	doc := makeSyntheticDOCX(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl><w:tr><w:trPr><w:gridBefore w:val="50000"/></w:trPr><w:tc><w:p/></w:tc></w:tr></w:tbl></w:body></w:document>`)
	if _, err := parseDOCXText(doc); err == nil {
		t.Fatal("invalid grid should be rejected before allocating omitted columns")
	}
}

func makeSyntheticXLSX(t *testing.T, sharedXML, sheetXML string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"xl/sharedStrings.xml":       sharedXML,
		"xl/worksheets/sheet1.xml":   sheetXML,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeScannedPDFWithJPEGs(jpegs ...[]byte) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	for _, jpg := range jpegs {
		b.WriteString("1 0 obj\n<< /Type /XObject /Subtype /Image /Filter /DCTDecode >>\nstream\n")
		b.Write(jpg)
		b.WriteString("\nendstream\nendobj\n")
	}
	b.WriteString("%%EOF\n")
	return b.Bytes()
}

func makeTextPDF(text string) []byte {
	// Pure-Go uncompressed stream with UTF-16BE BOM hex string so both pdftotext and fallback work.
	var hexBuf strings.Builder
	hexBuf.WriteString("FEFF")
	for _, r := range text {
		hexBuf.WriteString(strings.ToUpper(string([]byte{
			"0123456789ABCDEF"[byte(r>>12)&0xf],
			"0123456789ABCDEF"[byte(r>>8)&0xf],
			"0123456789ABCDEF"[byte(r>>4)&0xf],
			"0123456789ABCDEF"[byte(r)&0xf],
		})))
	}
	stream := "BT\n/F1 12 Tf\n72 720 Td\n<" + hexBuf.String() + "> Tj\nET\n"
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	b.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	b.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	b.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n")
	b.WriteString("4 0 obj\n<< >>\nstream\n" + stream + "endstream\nendobj\n%%EOF\n")
	return b.Bytes()
}

func TestKnowledgeDocumentParsersAndOCRGuards(t *testing.T) {
	tmp := safeTempDir(t)
	ctx := t.Context()

	// 1. CSV with UTF-8 BOM
	csvPath := filepath.Join(tmp, "packages.csv")
	if err := os.WriteFile(csvPath, []byte("\xEF\xBB\xBFรหัสแพ็กเกจ,ราคา (บาท)\nCHK-GLD,\"8,900\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	csvDoc, err := ExtractKnowledgeDocument(ctx, csvPath, nil)
	if err != nil || csvDoc.Flagged || !strings.Contains(csvDoc.Body, "รหัสแพ็กเกจ: CHK-GLD") || !strings.Contains(csvDoc.Body, "ราคา (บาท): 8,900") {
		t.Fatalf("csv extract: %+v err=%v", csvDoc, err)
	}

	// 2. DOCX with table + finance role detection
	docxPath := filepath.Join(tmp, "doctor-rates-FINANCE-ONLY.docx")
	docxBytes := makeSyntheticDOCX(t, `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:r><w:t>อัตราค่าตอบแทนแพทย์เวรเฉพาะฝ่ายบัญชี</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>เวรดึก ER</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>4,800 บาท</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
</w:body></w:document>`)
	if err := os.WriteFile(docxPath, docxBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	docxDoc, err := ExtractKnowledgeDocument(ctx, docxPath, nil)
	if err != nil || docxDoc.Flagged || docxDoc.SuggestedRole != "accountant" || !strings.Contains(docxDoc.Body, "เวรดึก ER | 4,800 บาท") {
		t.Fatalf("docx extract: %+v err=%v", docxDoc, err)
	}

	// 3. XLSX table
	xlsxPath := filepath.Join(tmp, "ward-rates.xlsx")
	xlsxBytes := makeSyntheticXLSX(t,
		`<sst><si><t>ห้อง</t></si><si><t>ราคาต่อคืน</t></si><si><t>ICU เดี่ยว</t></si></sst>`,
		`<worksheet><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row><row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><v>9500</v></c></row></sheetData></worksheet>`)
	if err := os.WriteFile(xlsxPath, xlsxBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	xlsxDoc, err := ExtractKnowledgeDocument(ctx, xlsxPath, nil)
	if err != nil || xlsxDoc.Flagged || !strings.Contains(xlsxDoc.Body, "ห้อง: ICU เดี่ยว · ราคาต่อคืน: 9500") {
		t.Fatalf("xlsx extract: %+v err=%v", xlsxDoc, err)
	}

	// 4. Text PDF (pure-Go UTF-16BE stream)
	pdfPath := filepath.Join(tmp, "policy.pdf")
	if err := os.WriteFile(pdfPath, makeTextPDF("ประกาศปรับเวลาเปิดคลินิกกายภาพบำบัด 07:30 น. ถึง 19:00 น."), 0o600); err != nil {
		t.Fatal(err)
	}
	pdfDoc, err := ExtractKnowledgeDocument(ctx, pdfPath, nil)
	if err != nil || pdfDoc.Flagged || !strings.Contains(pdfDoc.Body, "คลินิกกายภาพบำบัด") {
		t.Fatalf("text pdf extract: %+v err=%v", pdfDoc, err)
	}

	// 5. Crisp 2-page scanned PDF: strips page 1 label from title and avoids repeating filename in body
	crisp := makeSyntheticScanJPEG(t, 25)
	scanPDF := filepath.Join(tmp, "04-pharmacy-coldchain-scan-2p.pdf")
	if err := os.WriteFile(scanPDF, makeScannedPDFWithJPEGs(crisp, crisp), 0o600); err != nil {
		t.Fatal(err)
	}
	scanDoc, err := ExtractKnowledgeDocument(ctx, scanPDF, func(_ context.Context, _ string, page int, _ []byte) (PageOCRResult, error) {
		if page == 1 {
			return PageOCRResult{Text: "บันทึกควบคุมอุณหภูมิตู้เย็นวัคซีนและยาความเสี่ยงสูง (หน้า 1/2)\nจุดติดตั้ง: ห้องจ่ายยาผู้ป่วยนอก"}, nil
		}
		return PageOCRResult{Text: "สรุปผลตรวจสอบประจำสัปดาห์: ตู้เย็น VAX-CHILLER-02 อุณหภูมิปกติ 4.0 องศาเซลเซียส"}, nil
	})
	if err != nil || scanDoc.Flagged || !strings.Contains(scanDoc.Body, "ห้องจ่ายยาผู้ป่วยนอก") || !strings.Contains(scanDoc.Body, "VAX-CHILLER-02") {
		t.Fatalf("scanned 2-page pdf: %+v err=%v", scanDoc, err)
	}
	wantScanTitle := "บันทึกควบคุมอุณหภูมิตู้เย็นวัคซีนและยาความเสี่ยงสูง"
	if scanDoc.Title != wantScanTitle || strings.Contains(scanDoc.Title, "1/2") || strings.Contains(scanDoc.Title, "04-pharmacy") {
		t.Fatalf("2-page scan title = %q, want %q with no page label or filename", scanDoc.Title, wantScanTitle)
	}
	if strings.Contains(scanDoc.Body, "04-pharmacy-coldchain-scan-2p") {
		t.Fatalf("2-page scan body repeated filename: %q", scanDoc.Body)
	}

	// 6. Washed-out unreadable scan fails CheckScanImageQuality before indexing
	faint := makeSyntheticScanJPEG(t, 225)
	faintPDF := filepath.Join(tmp, "faint.pdf")
	if err := os.WriteFile(faintPDF, makeScannedPDFWithJPEGs(faint), 0o600); err != nil {
		t.Fatal(err)
	}
	faintDoc, err := ExtractKnowledgeDocument(ctx, faintPDF, func(_ context.Context, _ string, _ int, _ []byte) (PageOCRResult, error) {
		t.Fatal("ocrPage should not run on washed-out image")
		return PageOCRResult{}, nil
	})
	if err != nil || !faintDoc.Flagged || faintDoc.ReasonTH == "" {
		t.Fatalf("faint scan should be flagged: %+v err=%v", faintDoc, err)
	}

	// 7. #945 OCR guards on scanned PNG pages (Thai digits, bad citizen ID, line-item mismatch, [unreadable])
	var crispPNGBuf bytes.Buffer
	_ = png.Encode(&crispPNGBuf, image.NewNRGBA(image.Rect(0, 0, 200, 100)))
	crispImgPath := filepath.Join(tmp, "form.jpg")
	if err := os.WriteFile(crispImgPath, crisp, 0o600); err != nil {
		t.Fatal(err)
	}
	guardCases := []struct {
		name string
		res  PageOCRResult
		want string
	}{
		{"thai_digits_primary", PageOCRResult{Text: "คำขอรับบริการ วันที่ ๒๕ พฤศจิกายน ๒๕๖๙"}, "ตัวเลขไทย"},
		{"thai_digits_independent", PageOCRResult{Text: "ใบเสร็จโรงพยาบาล สาขา 1 เลขที่ 2569", Independent: "เลขที่ ๒๕๖๙"}, "ตัวเลขไทย"},
		{"bad_citizen_id", PageOCRResult{Text: "แบบฟอร์มลงทะเบียนผู้ป่วย เลขบัตรประชาชน 1-2345-67890-12-3 สาขา 1"}, "13 หลัก"},
		{"line_items_mismatch", PageOCRResult{Text: "ใบแจ้งหนี้\n1. ค่าตรวจ 100.00\n2. ค่ายา 50.00\nSubtotal 200.00\nTotal 200.00"}, "บวกรวมไม่ตรง"},
		{"unreadable_markers", PageOCRResult{Text: "[unreadable] [unreadable] ..."}, "ไม่พบข้อความที่อ่านได้ชัดเจน"},
	}
	for _, tc := range guardCases {
		t.Run(tc.name, func(t *testing.T) {
			if ok, reason := ValidateScannedPageText(tc.res.Text, tc.res.Independent); ok || !strings.Contains(reason, tc.want) {
				t.Fatalf("ValidateScannedPageText(%s) = (%v, %q), want flagged containing %q", tc.name, ok, reason, tc.want)
			}
			got, err := ExtractKnowledgeDocument(ctx, crispImgPath, func(_ context.Context, _ string, _ int, _ []byte) (PageOCRResult, error) {
				return tc.res, nil
			})
			if err != nil || !got.Flagged || !strings.Contains(got.ReasonTH, tc.want) {
				t.Fatalf("ExtractKnowledgeDocument(%s) = %+v err=%v", tc.name, got, err)
			}
		})
	}

	// 8. SaveKnowledgeUpload SHA-256 deduplication
	store := NewStore(filepath.Join(tmp, "df-dedup"))
	defer func() { _ = store.Close() }()
	e1, dup1, _, err := store.SaveKnowledgeUpload("", "notice.txt", "", strings.NewReader("ประกาศโรงพยาบาล"))
	if err != nil || dup1 || e1.ID == "" {
		t.Fatalf("first upload: %+v dup=%v err=%v", e1, dup1, err)
	}
	e2, dup2, _, err := store.SaveKnowledgeUpload("", "notice-copy.txt", "", strings.NewReader("ประกาศโรงพยาบาล"))
	if err != nil || !dup2 || e2.ID != e1.ID {
		t.Fatalf("duplicate upload: %+v dup=%v err=%v", e2, dup2, err)
	}
	entries, err := store.LoadKnowledgeManifest()
	if err != nil || len(entries) != 1 {
		t.Fatalf("manifest after dedup = %d (%+v) err=%v", len(entries), entries, err)
	}
}
