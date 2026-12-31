package datafactory

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/filescan"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/raster"
	_ "golang.org/x/image/webp"
)

const (
	knowledgeMaxDocRunes = 45_000
	knowledgeMaxPDFPages = 12
)

var (
	titlePageLabelRe = regexp.MustCompile(`(?i)\s*(?:[·\-–—]\s*)?(?:\(\s*(?:หน้า(?:ที่)?|page|p\.?)\s*\d+\s*(?:/|จาก|of)\s*\d+\s*\)|\[\s*(?:หน้า(?:ที่)?|page|p\.?)\s*\d+\s*(?:/|จาก|of)\s*\d+\s*\]|(?:หน้า(?:ที่)?|page)\s*\d+\s*(?:/|จาก|of)\s*\d+)\s*$`)
	knowledgeDocExts = map[string]bool{
		".pdf":  true,
		".docx": true,
		".xlsx": true,
		".png":  true,
		".jpg":  true,
		".jpeg": true,
		".webp": true,
	}
)

// PageOCRResult holds a vision model transcription, an optional independent second reader
// transcript, and optional structured OCR fields.
type PageOCRResult struct {
	DescriptionOnly bool // The safety reviewer could describe the photo, but found no writing.
	Text            string
	Independent     string
	Fields          *localai.OCRFields
}

// PageOCRFunc transcribes one rasterized page or photo into Thai/English text.
type PageOCRFunc func(ctx context.Context, filename string, page int, imgBytes []byte) (PageOCRResult, error)

type localPageReviewKey struct{}
type medicalHoldKey struct{}
type pageSourceKey struct{}

// WithLocalPageReview installs a trusted, actor-bound local reader. It must
// positively identify safe content or refuse the page, even without text.
func WithLocalPageReview(ctx context.Context, review PageOCRFunc) context.Context {
	if review == nil {
		review = func(context.Context, string, int, []byte) (PageOCRResult, error) {
			return PageOCRResult{}, ErrKnowledgeReviewUnavailable
		}
	}
	return context.WithValue(ctx, localPageReviewKey{}, review)
}

func localPageReview(ctx context.Context) PageOCRFunc {
	review, _ := ctx.Value(localPageReviewKey{}).(PageOCRFunc)
	return review
}

// PageMedicalHold includes the original image verdict even if conversion
// removed the features that triggered it. It never authorizes storage.
func PageMedicalHold(ctx context.Context) bool {
	held, _ := ctx.Value(medicalHoldKey{}).(bool)
	return held
}

// PageSourceAllows compares the local reader's classification with the
// original source evidence, including details lost during resizing.
func PageSourceAllows(ctx context.Context, kind string) bool {
	source, ok := ctx.Value(pageSourceKey{}).(filescan.PhotoHold)
	return !ok || source.Allows(kind)
}

func withPageEvidence(ctx context.Context, scan *filescan.Result) context.Context {
	if scan.MedicalHold {
		ctx = context.WithValue(ctx, medicalHoldKey{}, true)
	}
	return context.WithValue(ctx, pageSourceKey{}, scan.SourceHold)
}

func unsafeKnowledgeText(text string) bool {
	if holdsPatientData(text) || phiguard.MedicalOverlay(text) {
		return true
	}
	// Document size is bounded separately from the conversational prompt limit.
	for _, issue := range agent.InspectPromptSafety(text).Issues {
		if issue != agent.IssueExcessiveLength {
			return true
		}
	}
	return false
}

// PageRefusedError is returned by a PageOCRFunc for a page that must not be learned (a safety or
// patient-data gate refused its text) or cannot be read on this machine (no OCR engine). The
// whole document is then flagged with ReasonTH and none of it is indexed.
type PageRefusedError struct{ ReasonTH string }

func (e *PageRefusedError) Error() string { return e.ReasonTH }

// ExtractedDoc is the normalized text and guard verdict extracted from an uploaded knowledge file.
type ExtractedDoc struct {
	KindLabelTH   string
	Title         string
	Body          string
	Flagged       bool
	invalidFields bool
	ReasonTH      string
	SuggestedRole string
	FailedPages   []int // scanned pages that could not be read; Body keeps the pages that were
}

func knowledgeFirstBinary(candidates ...string) string {
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if !filepath.IsAbs(c) {
			if p, err := exec.LookPath(c); err == nil {
				return p
			}
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// CheckScanImageQuality verifies minimum resolution, dynamic contrast, and visible ink density
// before spending OCR budget or accepting a scanned page.
func CheckScanImageQuality(imgBytes []byte) (bool, string) {
	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return false, "ไม่สามารถเปิดไฟล์ภาพเพื่ออ่านได้ กรุณาตรวจสอบไฟล์อีกครั้ง"
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 120 || h < 80 {
		return false, "ภาพสแกนมีความละเอียดต่ำเกินไป กรุณาสแกนใหม่ให้คมชัด"
	}
	step := 1
	if totalPx := w * h; totalPx > 120_000 {
		for step*step < totalPx/100_000 {
			step++
		}
	}
	var hist [256]int
	total, dark := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, _ := img.At(x, y).RGBA()
			lum := int((299*(r>>8) + 587*(g>>8) + 114*(bl>>8)) / 1000)
			if lum < 0 {
				lum = 0
			} else if lum > 255 {
				lum = 255
			}
			hist[lum]++
			total++
			if lum < 155 {
				dark++
			}
		}
	}
	if total == 0 {
		return false, "ภาพสแกนว่างเปล่า ไม่พบข้อความ"
	}
	loTarget := max(1, total/1000)
	hiTarget := max(1, total*99/100)
	cum, p01, p99 := 0, 255, 0
	foundLo := false
	for i, c := range hist {
		cum += c
		if !foundLo && cum >= loTarget {
			p01 = i
			foundLo = true
		}
		if cum >= hiTarget {
			p99 = i
			break
		}
	}
	darkShare := float64(dark) / float64(total)
	if p99-p01 < 65 || darkShare < 0.0005 {
		return false, "ภาพสแกนจางหรือเบลอจนอ่านไม่ได้ กรุณาสแกนใหม่ให้ตัวอักษรคมชัด"
	}
	return true, ""
}

var ocrLineItemAmount = regexp.MustCompile(`(?m)^\s*(?:\d+[.)]\s+|-\s+)[^\n]*?\s([0-9][0-9,]*\.[0-9]{2})\s*(?:฿|THB|บาท)?\s*$`)

func legibleScanText(trimmed string) bool {
	lower := strings.ToLower(trimmed)
	unreadableCount := strings.Count(lower, "[unreadable]")
	cleaned := regexp.MustCompile(`(?i)\[unreadable\]`).ReplaceAllString(trimmed, " ")

	thaiLetters, latinLetters, punct, nonSpace := 0, 0, 0, 0
	for _, r := range cleaned {
		if unicode.IsSpace(r) {
			continue
		}
		nonSpace++
		switch {
		case r >= 0x0E01 && r <= 0x0E4E:
			thaiLetters++
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			latinLetters++
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			if !strings.ContainsRune("|-,:/()%฿·.", r) {
				punct++
			}
		}
	}
	wordCount := 0
	for _, tok := range strings.Fields(cleaned) {
		alpha := 0
		for _, r := range tok {
			if unicode.IsLetter(r) {
				alpha++
			}
		}
		if alpha >= 3 {
			wordCount++
		}
	}
	if thaiLetters+latinLetters < 12 || (thaiLetters < 8 && wordCount < 4) ||
		(unreadableCount >= 2 && thaiLetters+latinLetters < 40) ||
		(nonSpace > 20 && float64(punct)/float64(nonSpace) > 0.45) {
		return false
	}
	return true
}

// ValidateScannedPageText enforces legibility and the PR #945 OCR guards (Thai digits, citizen/tax ID
// Mod-11 checksums, line-item/VAT arithmetic) so flawed scans are flagged instead of indexed silently.
func ValidateScannedPageText(rawText, independent string, parsed ...localai.OCRFields) (bool, string) {
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" || !legibleScanText(trimmed) {
		return false, "ไม่พบข้อความที่อ่านได้ชัดเจนในภาพสแกน กรุณาใช้ไฟล์ที่คมชัดขึ้น"
	}
	return validateScanFields(trimmed, independent, parsed...)
}

func validateScanFields(trimmed, independent string, parsed ...localai.OCRFields) (bool, string) {
	var fields localai.OCRFields
	if len(parsed) > 0 {
		fields = parsed[0]
	} else {
		fields, _ = localai.ParseFallbackFields(trimmed, nil)
	}
	if fields.SubtotalSatang != nil && len(fields.LineItems) == 0 {
		matches := ocrLineItemAmount.FindAllStringSubmatch(trimmed, -1)
		if len(matches) >= 2 {
			for _, m := range matches {
				if satang, ok := parseDecimalSatang(m[1]); ok {
					v := satang
					fields.LineItems = append(fields.LineItems, localai.OCRLineItem{TotalSatang: &v})
				}
			}
		}
	}
	_, warnings := localai.FieldMetadata(fields, "vision", trimmed, independent)
	for _, w := range warnings {
		switch {
		case strings.Contains(w, "Thai digits are printed on this page"):
			return false, "พบตัวเลขไทย (๐-๙) ในหน้าสแกน ซึ่งระบบมักอ่านคลาดเคลื่อน กรุณาตรวจสอบกับต้นฉบับก่อนนำเข้า"
		case strings.Contains(w, "citizen ID on this page fails its checksum"):
			return false, "เลขประจำตัวประชาชน 13 หลักในหน้าสแกนไม่ผ่านการตรวจสอบหลักสุดท้าย กรุณาตรวจสอบกับต้นฉบับ"
		case strings.Contains(w, "Tax ID checksum failed"):
			return false, "เลขประจำตัวผู้เสียภาษี 13 หลักในหน้าสแกนไม่ผ่านการตรวจสอบหลักสุดท้าย กรุณาตรวจสอบกับต้นฉบับ"
		case strings.Contains(w, "Line items do not add up"):
			return false, "รายการย่อยในหน้าสแกนบวกรวมไม่ตรงกับยอดรวมย่อย กรุณาตรวจสอบกับต้นฉบับ"
		case strings.Contains(w, "Subtotal plus VAT differs") || strings.Contains(w, "VAT differs from 7%"):
			return false, "ยอดภาษีหรือยอดรวมในหน้าสแกนไม่สอดคล้องกัน กรุณาตรวจสอบกับต้นฉบับ"
		}
	}
	return true, ""
}

var (
	imageThaiField = regexp.MustCompile(`^([ก-ฮะ-ฺเ-๎A-Za-z]{3,64}):[เ-ไ]?[ก-ฮ][ก-ฮะ-ฺเ-๎]{2,79}$`)
	imageReference = regexp.MustCompile(`[0-9]{3,}`)
)

// Compare only the two reads of this image. A single changed Thai field on
// otherwise matching rows is evidence for review, never for choosing a value.
func compareImageOCR(primary, independent string) (agree, conflict bool) {
	if independent == "" || max(len(primary), len(independent)) > knowledgeMaxDocRunes*utf8.UTFMax || !legibleScanText(strings.TrimSpace(independent)) {
		return false, false
	}
	numeric := func(r rune) bool { return unicode.IsDigit(r) || r == '.' || r == ',' }
	rows := func(text string) []string {
		var normalized strings.Builder
		var prev rune
		var gap bool
		for _, r := range strings.ReplaceAll(text, "\r\n", "\n") {
			switch {
			case r == '：':
				r = ':'
			case r == '\r' || r == '\n' || r == '\u2028' || r == '\u2029':
				r = '\n'
			case r == '\u200b' || unicode.IsSpace(r):
				gap = true
				continue
			}
			// A gap inside a number must never manufacture digits or a reference.
			if gap && numeric(prev) && numeric(r) {
				normalized.WriteByte(' ')
			}
			normalized.WriteRune(r)
			prev, gap = r, false
		}
		text = normalized.String()
		if invalidThaiClusters(text) || strings.Contains(strings.ToLower(text), "[unreadable]") {
			return nil
		}
		return strings.FieldsFunc(text, func(r rune) bool { return r == '\n' })
	}
	a, b := rows(primary), rows(independent)
	if len(a) == 0 || len(b) == 0 {
		return false, false
	}
	// Check numeric rows in reading order before tolerating wraps or row moves.
	numericRows := func(lines []string) string {
		var ordered strings.Builder
		for _, line := range lines {
			if strings.ContainsFunc(line, unicode.IsDigit) {
				ordered.WriteString(line)
				ordered.WriteByte('\n')
			}
		}
		return ordered.String()
	}
	if numericRows(a) != numericRows(b) {
		return false, false
	}
	if strings.Join(a, "") == strings.Join(b, "") {
		return true, false
	}
	if len(a) != len(b) {
		return false, false
	}
	// Bare values and repeated numeric labels can depend on surrounding headings.
	canReorder := true
	seen := make(map[string]bool)
	for _, line := range a {
		if i := strings.IndexFunc(line, unicode.IsDigit); i >= 0 {
			prefix := line[:i]
			if seen[prefix] || !strings.ContainsFunc(prefix, unicode.IsLetter) {
				canReorder = false
				break
			}
			seen[prefix] = true
		}
	}
	if canReorder {
		sort.Strings(a)
		sort.Strings(b)
	}
	var label string
	var anchor bool
	for i, line := range a {
		if line == b[i] {
			anchor = anchor || imageReference.MatchString(line)
			continue
		}
		x, y := imageThaiField.FindStringSubmatch(line), imageThaiField.FindStringSubmatch(b[i])
		if label != "" || x == nil || y == nil || x[1] != y[1] {
			return false, false
		}
		label = x[1] + ":"
	}
	if label == "" {
		return true, false
	}
	// Repeated labels cannot be paired reliably after reordering.
	count := 0
	for _, line := range a {
		if strings.HasPrefix(line, label) {
			count++
		}
	}
	return false, anchor && count == 1
}

// ReviewChatPhoto reviews the original and the bounded rendering with the same
// reader as knowledge uploads, without widening the library's persistence limit.
func ReviewChatPhoto(ctx context.Context, name string, data []byte, read PageOCRFunc) (string, error) {
	if !knowledgePhoto(name) {
		return "", ErrKnowledgeUnsupported
	}
	scan, err := scanKnowledgeFile(ctx, name, data, filescan.DefaultMaxBytes)
	if err != nil {
		return "", err
	}
	if !scan.Sanitized || !knowledgePhoto(scan.SafeName) {
		return "", ErrKnowledgeUnreadable
	}
	ctx = withPageEvidence(WithLocalPageReview(ctx, read), scan)
	doc, err := extractKnowledgeBytes(ctx, scan.SafeName, scan.CleanBytes, nil)
	if err != nil {
		return "", err
	}
	if doc.Flagged || len(doc.FailedPages) != 0 || unsafeKnowledgeText(doc.Body) {
		return "", phiguard.ErrBlocked
	}
	return doc.Body, nil
}

// ExtractKnowledgeDocument extracts searchable UTF-8 text from hospital document formats
// (text/scanned PDF, JPEG/PNG/WebP photos, CSV/TSV/XLSX tables, DOCX, and text/Markdown),
// running scan quality and #945 OCR guards on every rasterized page.
func ExtractKnowledgeDocument(ctx context.Context, path string, ocrPage PageOCRFunc) (ExtractedDoc, error) {
	if localPageReview(ctx) != nil {
		f, err := os.Open(path)
		if err != nil {
			return ExtractedDoc{}, err
		}
		defer f.Close()
		data, _, err := readKnowledgeUpload(f)
		if err != nil {
			return ExtractedDoc{}, err
		}
		_, doc, err := reviewKnowledgeInput(ctx, filepath.Base(path), data)
		return doc, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ExtractedDoc{}, err
	}
	return extractKnowledgeBytes(ctx, path, data, ocrPage)
}

func extractKnowledgeBytes(ctx context.Context, path string, data []byte, ocrPage PageOCRFunc) (ExtractedDoc, error) {
	name := filepath.Base(path)
	ext := strings.ToLower(filepath.Ext(name))
	stem := strings.TrimSuffix(name, filepath.Ext(name))

	var doc ExtractedDoc
	var err error
	switch ext {
	case ".csv", ".tsv":
		doc.KindLabelTH = "ตารางข้อมูล"
		doc.Body, err = parseDelimitedTable(data, ext == ".tsv")
	case ".xlsx":
		doc.KindLabelTH = "ตารางข้อมูล"
		doc.Body, err = parseXLSXText(data)
	case ".docx":
		doc.KindLabelTH = "เอกสาร Word"
		doc.Body, err = parseDOCXText(data)
	case ".pdf":
		doc, err = parsePDFDocument(ctx, path, data, ocrPage)
	case ".png", ".jpg", ".jpeg", ".webp":
		doc.KindLabelTH = "ภาพถ่ายแบบฟอร์ม"
		doc, err = ocrImagePages(ctx, name, [][]byte{data}, doc.KindLabelTH, ocrPage)
	default:
		doc.KindLabelTH = "นโยบายและข้อความ"
		if bytes.IndexByte(data[:min(512, len(data))], 0) >= 0 {
			return ExtractedDoc{}, ErrKnowledgeUnsupported
		}
		doc.Body = strings.TrimPrefix(string(data), "\ufeff")
	}
	if err != nil {
		return ExtractedDoc{}, err
	}
	if doc.Flagged {
		doc.Title = stem
		return doc, nil
	}

	// Masking does not decide what may be kept (D3h): a page that holds patient data before Redact is never
	// learned, so a stronger mask cannot turn it into a clean note.
	// The file is read whole here: a claim form can name the person on one page and the diagnosis on the next.
	if localPageReview(ctx) != nil {
		if unsafeKnowledgeText(doc.Body) {
			return ExtractedDoc{KindLabelTH: doc.KindLabelTH, Title: stem, Flagged: true, ReasonTH: "ไม่สามารถยืนยันความปลอดภัยของเอกสารนี้ได้"}, nil
		}
	} else if holdsPatientData(doc.Body) || phiguard.MedicalOverlay(doc.Body) {
		return ExtractedDoc{KindLabelTH: doc.KindLabelTH, Title: stem, Flagged: true, ReasonTH: "เอกสารนี้มีข้อมูลระบุตัวผู้ป่วย จึงไม่ได้นำเข้าคลังความรู้"}, nil
	}
	doc.Body = Redact(strings.TrimSpace(strings.ReplaceAll(doc.Body, "\r\n", "\n")))
	if utf8.RuneCountInString(doc.Body) == 0 {
		return ExtractedDoc{
			KindLabelTH: doc.KindLabelTH,
			Title:       stem,
			Flagged:     true,
			ReasonTH:    "ไม่พบข้อความที่อ่านได้ในเอกสารนี้",
		}, nil
	}
	doc.Title = firstMeaningfulTitle(doc.Body, stem)
	if localPageReview(ctx) != nil && ext == ".pdf" && utf8.RuneCountInString(doc.Body) > knowledgeMaxDocRunes {
		return ExtractedDoc{}, ErrKnowledgeTooLarge
	}
	doc.Body = clipRunes(doc.Body, knowledgeMaxDocRunes)
	doc.SuggestedRole = detectSuggestedRole(name, clipRunes(doc.Body, 600))
	return doc, nil
}

func stripTitlePageLabel(s string) string {
	return strings.TrimSpace(titlePageLabelRe.ReplaceAllString(strings.TrimSpace(s), ""))
}

func firstMeaningfulTitle(body, fallback string) string {
	for _, line := range strings.Split(body, "\n") {
		line = stripTitlePageLabel(strings.TrimSpace(strings.TrimLeft(line, "#*- ")))
		if utf8.RuneCountInString(line) >= 3 {
			return clipRunes(line, 180)
		}
	}
	return fallback
}

func clipRunes(s string, max int) string {
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}

func detectSuggestedRole(filename, head string) string {
	up := strings.ToUpper(filename + "\n" + head)
	for _, marker := range []string{"FINANCE-ONLY", "ACCOUNTANT-ONLY", "ลับเฉพาะฝ่ายการเงิน", "ลับเฉพาะฝ่ายบัญชี", "เฉพาะฝ่ายการเงิน", "เฉพาะฝ่ายบัญชี"} {
		if strings.Contains(up, marker) {
			return "accountant"
		}
	}
	return ""
}

func parseDelimitedTable(data []byte, tsv bool) (string, error) {
	clean := bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	r := csv.NewReader(bytes.NewReader(clean))
	if tsv {
		r.Comma = '\t'
	}
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return "", err
	}
	return formatTableRows(rows), nil
}

func formatTableRows(rows [][]string) string {
	var cleanRows [][]string
	for _, row := range rows {
		nonEmpty := false
		trimmed := make([]string, len(row))
		for i, c := range row {
			trimmed[i] = strings.TrimSpace(c)
			if trimmed[i] != "" {
				nonEmpty = true
			}
		}
		if nonEmpty {
			cleanRows = append(cleanRows, trimmed)
		}
	}
	if len(cleanRows) == 0 {
		return ""
	}
	headers := cleanRows[0]
	var b strings.Builder
	b.WriteString(strings.Join(headers, " | "))
	for _, row := range cleanRows[1:] {
		var parts []string
		for i, val := range row {
			if val == "" {
				continue
			}
			if i < len(headers) && headers[i] != "" {
				parts = append(parts, headers[i]+": "+val)
			} else {
				parts = append(parts, val)
			}
		}
		if len(parts) > 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Join(parts, " · "))
		}
	}
	return b.String()
}

func parseDOCXText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return "", errors.New("docx missing word/document.xml")
	}
	rc, err := docFile.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()

	dec := xml.NewDecoder(io.LimitReader(rc, 32<<20))
	var out, cellBuf strings.Builder
	var rowCells []string
	var rowHasText bool
	var afterCell, afterRow int
	remaining := knowledgeMaxDocRunes // Bound expansion of omitted grid cells across the document.
	inCell, inText := false, false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tc":
				inCell = true
				afterCell = 0
				cellBuf.Reset()
			case "tr":
				rowCells = rowCells[:0]
				rowHasText = false
				afterRow = 0
			case "gridBefore", "gridAfter", "gridSpan":
				// Word can omit edge cells or use one cell for several columns.
				for _, attr := range t.Attr {
					if attr.Name.Local != "val" {
						continue
					}
					n, err := strconv.Atoi(attr.Value)
					if err != nil || n < 0 || (t.Name.Local == "gridSpan" && n == 0) {
						return "", ErrKnowledgeUnreadable
					}
					if t.Name.Local == "gridSpan" {
						n-- // The cell itself occupies its first column.
					}
					if n > remaining {
						return "", ErrKnowledgeUnreadable
					}
					remaining -= n
					switch t.Name.Local {
					case "gridBefore":
						rowCells = append(rowCells, make([]string, n)...)
					case "gridAfter":
						afterRow = n
					case "gridSpan":
						afterCell = n
					}
				}
			case "t":
				inText = true
			case "tab":
				if inCell {
					cellBuf.WriteByte(' ')
				} else {
					out.WriteByte('\t')
				}
			case "br":
				if inCell {
					cellBuf.WriteByte(' ')
				} else {
					out.WriteByte('\n')
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "tc":
				// Keep empty cells so values cannot move under another heading.
				s := strings.TrimSpace(cellBuf.String())
				rowCells = append(rowCells, s)
				rowCells = append(rowCells, make([]string, afterCell)...)
				rowHasText = rowHasText || s != ""
				inCell = false
			case "tr":
				if rowHasText {
					rowCells = append(rowCells, make([]string, afterRow)...)
					line := strings.Join(rowCells, " | ")
					// Without the outer pair OCR treats two empty edge cells as Markdown borders.
					if rowCells[0] == "" && rowCells[len(rowCells)-1] == "" {
						line = "|" + line + "|"
					}
					out.WriteString(line)
					out.WriteByte('\n')
				}
			case "p":
				if !inCell {
					out.WriteByte('\n')
				} else if cellBuf.Len() > 0 {
					cellBuf.WriteByte(' ')
				}
			}
		case xml.CharData:
			if inText {
				if inCell {
					cellBuf.Write(t)
				} else {
					out.Write(t)
				}
			}
		}
	}
	return out.String(), nil
}

func parseXLSXText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	files := map[string]*zip.File{}
	var sheets []string
	for _, f := range zr.File {
		files[f.Name] = f
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			sheets = append(sheets, f.Name)
		}
	}
	if len(sheets) == 0 {
		return "", errors.New("xlsx missing worksheets")
	}
	sort.Strings(sheets)

	var shared []string
	if sf, ok := files["xl/sharedStrings.xml"]; ok {
		shared, _ = readXLSXSharedStrings(sf)
	}
	var sections []string
	for _, name := range sheets {
		rows, err := readXLSXSheet(files[name], shared)
		if err != nil {
			continue
		}
		if text := formatTableRows(rows); text != "" {
			sections = append(sections, text)
		}
	}
	return strings.Join(sections, "\n\n"), nil
}

func readXLSXSharedStrings(f *zip.File) ([]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	dec := xml.NewDecoder(io.LimitReader(rc, 32<<20))
	var out []string
	var buf strings.Builder
	inSI, inT := false, false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "si" {
				inSI = true
				buf.Reset()
			} else if t.Name.Local == "t" && inSI {
				inT = true
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inT = false
			} else if t.Name.Local == "si" {
				out = append(out, buf.String())
				inSI = false
			}
		case xml.CharData:
			if inT {
				buf.Write(t)
			}
		}
	}
	return out, nil
}

func xlsxColIndex(ref string) int {
	col := 0
	for _, r := range ref {
		if r >= 'A' && r <= 'Z' {
			col = col*26 + int(r-'A'+1)
		} else if r >= 'a' && r <= 'z' {
			col = col*26 + int(r-'a'+1)
		} else {
			break
		}
	}
	if col == 0 {
		return -1
	}
	return col - 1
}

func readXLSXSheet(f *zip.File, shared []string) ([][]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	dec := xml.NewDecoder(io.LimitReader(rc, 32<<20))
	var rows [][]string
	var curRow []string
	var cellRef, cellType string
	var valBuf strings.Builder
	inCell, inVal := false, false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return rows, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				curRow = nil
			case "c":
				inCell = true
				cellRef, cellType = "", ""
				valBuf.Reset()
				for _, a := range t.Attr {
					if a.Name.Local == "r" {
						cellRef = a.Value
					} else if a.Name.Local == "t" {
						cellType = a.Value
					}
				}
			case "v", "t":
				if inCell {
					inVal = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				inVal = false
			case "c":
				val := strings.TrimSpace(valBuf.String())
				if cellType == "s" {
					if idx, err := strconv.Atoi(val); err == nil && idx >= 0 && idx < len(shared) {
						val = shared[idx]
					}
				}
				col := xlsxColIndex(cellRef)
				if col < 0 {
					col = len(curRow)
				}
				for len(curRow) <= col {
					curRow = append(curRow, "")
				}
				curRow[col] = val
				inCell = false
			case "row":
				if len(curRow) > 0 {
					rows = append(rows, curRow)
				}
			}
		case xml.CharData:
			if inVal {
				valBuf.Write(t)
			}
		}
	}
	return rows, nil
}

func parsePDFDocument(ctx context.Context, path string, data []byte, ocrPage PageOCRFunc) (ExtractedDoc, error) {
	bin := knowledgeFirstBinary("pdftotext", "/opt/homebrew/bin/pdftotext", "/usr/local/bin/pdftotext")
	text, review := extractPDFText(ctx, path, bin, data)
	if err := ctx.Err(); err != nil {
		return ExtractedDoc{}, err
	}
	if review {
		return ExtractedDoc{KindLabelTH: "PDF ข้อความ", Flagged: true,
			ReasonTH: "อ่านข้อความใน PDF ได้ไม่ครบหรือเรียงลำดับไม่ชัดเจน กรุณาตรวจสอบเอกสารต้นฉบับ"}, nil
	}
	// Empty pages anywhere in the document need their own guarded read. A short
	// Thai caption may sit on top of paths, inline images or a scanned form.
	typed := strings.Split(text, "\f")
	private := localPageReview(ctx) != nil
	if private && unsafeKnowledgeText(text) {
		return ExtractedDoc{KindLabelTH: "PDF ข้อความ", Flagged: true, ReasonTH: "ไม่สามารถยืนยันความปลอดภัยของเอกสารนี้ได้"}, nil
	}
	// A full text layer does not exclude a scan underneath it. For private
	// review, skip rendering only if every page consists solely of glyphs.
	needsOCR := private && rePDFImage.Match(data)
	for i, page := range typed {
		if private && needsOCR {
			break
		}
		n := 0
		for _, r := range page {
			if !unicode.IsSpace(r) {
				n++
			}
		}
		maxGlyphs := utf8.RuneCountInString(page)
		if private && n >= 24 {
			// Cairo includes trailing spaces and glyphs outside the visible
			// page that pdftotext trims. Still require only glyph references.
			maxGlyphs = knowledgeMaxDocRunes
		}
		if n == 0 || (private || n < 24) && !pdfOnlyGlyphs(ctx, path, bin, i+1, n, maxGlyphs) {
			needsOCR = true
			if !private {
				typed[i] = ""
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return ExtractedDoc{}, err
	}
	if !needsOCR {
		kind := "PDF ข้อความ"
		if utf8.RuneCountInString(text) > 4000 {
			kind = "นโยบายและระเบียบ"
		}
		return ExtractedDoc{KindLabelTH: kind, Body: text}, nil
	}
	if !private && (holdsPatientData(text) || phiguard.MedicalOverlay(text)) {
		return ExtractedDoc{KindLabelTH: "PDF ข้อความ", Flagged: true, ReasonTH: "เอกสารนี้มีข้อมูลระบุตัวผู้ป่วย จึงไม่ได้นำเข้าคลังความรู้"}, nil
	}
	// Standalone JPEGs and first-page-only converters cannot be aligned with
	// a known multi-page text layer.
	if text == "" && !private {
		typed = nil
	}
	pages, err := rasterizePDFPages(ctx, path, data, len(typed))
	if ctx.Err() != nil {
		return ExtractedDoc{}, ctx.Err()
	}
	if private && (errors.Is(err, ErrKnowledgeReviewUnavailable) || errors.Is(err, ErrKnowledgeTooLarge)) {
		return ExtractedDoc{}, err
	}
	if err != nil || len(pages) == 0 || typed != nil && len(pages) != len(typed) {
		return ExtractedDoc{
			KindLabelTH: "PDF สแกน",
			Flagged:     true,
			ReasonTH:    "ไม่สามารถแปลงหน้าเอกสาร PDF สแกนเพื่ออ่านได้ กรุณาตรวจสอบไฟล์",
		}, nil
	}
	return readDocumentPages(ctx, filepath.Base(path), pages, "PDF สแกน", ocrPage, typed)
}

const medicalImageTH = "ภาพนี้ดูเป็นภาพทางการแพทย์ จึงไม่อ่านและไม่นำเข้าคลังความรู้ เพื่อปกป้องข้อมูลผู้ป่วย"

// ocrImagePages reads every page: a page that fails goes to FailedPages while the document keeps
// the text of the pages that read. It is flagged when no page read or when any page is refused.
func ocrImagePages(ctx context.Context, filename string, pages [][]byte, kindTH string, ocrPage PageOCRFunc) (ExtractedDoc, error) {
	return readDocumentPages(ctx, filename, pages, kindTH, ocrPage, nil)
}

func readDocumentPages(ctx context.Context, filename string, pages [][]byte, kindTH string, ocrPage PageOCRFunc, typed []string) (ExtractedDoc, error) {
	review := localPageReview(ctx)
	if review != nil {
		ocrPage = review
		if len(pages) == 0 || typed != nil && len(typed) != len(pages) {
			return ExtractedDoc{}, ErrKnowledgeUnreadable
		}
	}
	var parts, reasons []string
	var failed []int
	for i, img := range pages {
		if typed != nil && typed[i] != "" && review == nil {
			parts = append(parts, typed[i])
			continue
		}
		ok, reason := true, ""
		pageCtx := ctx
		if review == nil {
			ok, reason = CheckScanImageQuality(img)
		} else {
			if err := ctx.Err(); err != nil {
				return ExtractedDoc{}, err
			}
			// Single images were prepared by reviewKnowledgeInput. Newly rendered
			// PDF pages also need a bounded, sanitized raster before local review.
			if typed != nil {
				scan, err := scanKnowledgeFile(ctx, "page.png", img, KnowledgeMaxFileBytes)
				if err != nil {
					return ExtractedDoc{}, err
				}
				img = scan.CleanBytes
				pageCtx = withPageEvidence(ctx, scan)
			} else {
				img = bytes.Clone(img)
			}
			if !raster.Validate(img).OK {
				return ExtractedDoc{}, ErrKnowledgeUnreadable
			}
		}
		if ok && ocrPage == nil {
			return ExtractedDoc{
				KindLabelTH: kindTH,
				Flagged:     true,
				ReasonTH:    "ยังไม่ได้เปิดใช้งานโมเดลอ่านภาพภาษาไทย (OCR) ในเครื่องนี้",
			}, nil
		}
		refuse := func(reason string) (ExtractedDoc, error) {
			if len(pages) > 1 {
				reason = fmt.Sprintf("หน้า %d: %s", i+1, reason)
			}
			return ExtractedDoc{KindLabelTH: kindTH, Flagged: true, ReasonTH: reason}, nil
		}
		// A suspicious image can only go to the private reviewer.
		if ok && phiguard.LooksMedicalScan(img) {
			if review == nil {
				return refuse(medicalImageTH)
			}
			pageCtx = context.WithValue(pageCtx, medicalHoldKey{}, true)
		}
		if ok {
			// The page image is not text: what the engine reads back is screened where it is kept.
			res, err := phiguard.Call([]string{filename}, func() (PageOCRResult, error) { return ocrPage(pageCtx, filename, i+1, img) })
			var lowMem *LowMemoryError
			var refused *PageRefusedError
			validate := ValidateScannedPageText
			if review != nil {
				if ctx.Err() != nil {
					return ExtractedDoc{}, ctx.Err()
				}
				// A verified description can be shorter than a legible form.
				// Arithmetic and identifier validation still apply.
				validate = validateScanFields
			}
			switch {
			case err != nil && (errors.As(err, &lowMem) || ctx.Err() != nil):
				// Short on memory, or the run itself stopped: the whole document waits for a later run.
				return ExtractedDoc{KindLabelTH: kindTH}, err
			case errors.As(err, &refused):
				// A refused page flags the whole document: none of it may enter the search index.
				return refuse(refused.ReasonTH)
			case err != nil && review != nil:
				if errors.Is(err, phiguard.ErrBlocked) || errors.Is(err, ErrKnowledgeUnreadable) {
					return ExtractedDoc{}, err
				}
				return ExtractedDoc{}, ErrKnowledgeReviewUnavailable
			case err != nil:
				ok, reason = false, "" // the engine's error goes to the caller's log, never to the user
			case review != nil && (strings.TrimSpace(res.Text) == "" || strings.Contains(res.Text, "\f") ||
				unsafeKnowledgeText(res.Text) || unsafeKnowledgeText(res.Independent)):
				return refuse("ไม่สามารถยืนยันความปลอดภัยของหน้านี้ได้")
			case phiguard.MedicalOverlay(res.Text):
				return refuse("ภาพหรือหน้านี้มีข้อมูลผู้ป่วย จึงไม่ได้นำเข้าคลังความรู้")
			case res.Fields != nil:
				ok, reason = validate(strings.TrimSpace(res.Text), res.Independent, *res.Fields)
			default:
				ok, reason = validate(strings.TrimSpace(res.Text), res.Independent)
			}
			if ok && !strings.EqualFold(filepath.Ext(filename), ".pdf") {
				agree, conflict := compareImageOCR(res.Text, res.Independent)
				if conflict {
					return refuse("ระงับการนำเข้าภาพนี้ไว้เพราะผลอ่านสองครั้งไม่ตรงกัน กรุณาตรวจสอบต้นฉบับหรือใช้ภาพที่ชัดขึ้น")
				}
				if !agree {
					kindTH += " · OCR ยังไม่ยืนยัน"
				}
			}
			if ok {
				part := strings.TrimSpace(res.Text)
				if typed != nil && typed[i] != "" && typed[i] != part {
					part = typed[i] + "\n" + part
				}
				parts = append(parts, part)
				continue
			}
			if review != nil {
				doc, err := refuse(reason)
				doc.invalidFields = true
				return doc, err
			}
		}
		failed = append(failed, i+1)
		reasons = append(reasons, reason)
	}
	separator := "\n\n"
	if typed != nil {
		separator = "\f"
	}
	doc := ExtractedDoc{KindLabelTH: kindTH, Body: strings.Join(parts, separator), FailedPages: failed}
	if len(failed) == 0 {
		return doc, nil
	}
	doc.Flagged = len(parts) == 0
	doc.ReasonTH = reasons[0]
	if len(pages) > 1 {
		for j, p := range failed {
			label := fmt.Sprintf("หน้า %d", p)
			if reasons[j] != "" {
				label += ": " + reasons[j]
			}
			reasons[j] = label
		}
		doc.ReasonTH = fmt.Sprintf("อ่านไม่สำเร็จ %d จาก %d หน้า · %s", len(failed), len(pages), strings.Join(reasons, " · "))
	}
	if doc.ReasonTH == "" {
		doc.ReasonTH = "อ่านข้อความจากภาพสแกนไม่สำเร็จ กรุณาลองใหม่อีกครั้ง"
	}
	return doc, nil
}

var (
	rePDFPage         = regexp.MustCompile(`/Type\s*/Page\b`)
	thaiOrphanMark    = regexp.MustCompile(`(?:^|[^ก-ฮัิ-ฺ็-๎])[ัิ-ฺ็-๎]`)
	thaiReversedMarks = regexp.MustCompile(`[่-๋][ัิ-ฺ็]`)
	thaiClusterBlock  = regexp.MustCompile(`(?m)^[ \t]*[ก-ฮ][ัำิ-ฺ็-๎]{1,3}[ \t\r]*\n[ \t\r]*\n`)
	thaiGlyphRun      = regexp.MustCompile(`(?:^|\s)(?:[ก-ฮะาำเ-ไ][ัำิ-ฺ็-๎]{0,3}\s+){6}[ก-ฮะาำเ-ไ][ัำิ-ฺ็-๎]{0,3}(?:\s|$)`)
)

// Poppler can move marked Thai clusters out of their lines into a stack of tiny text blocks.
func brokenThaiPage(page string) bool {
	if !strings.ContainsFunc(page, func(r rune) bool { return unicode.Is(unicode.Thai, r) }) {
		return false
	}
	return invalidThaiClusters(page) || thaiGlyphRun.MatchString(page)
}

func invalidThaiClusters(page string) bool {
	return strings.ContainsRune(page, utf8.RuneError) || thaiOrphanMark.MatchString(page) ||
		thaiReversedMarks.MatchString(page) || len(thaiClusterBlock.FindAllStringIndex(page, 3)) == 3
}

// Poppler terminates each page with a form feed, even a page with no text.
// Strip just the terminator, never a leading or trailing empty page.
func pdfPageText(out []byte) string {
	pages := strings.Split(strings.TrimSuffix(string(out), "\f"), "\f")
	for i := range pages {
		pages[i] = strings.TrimSpace(pages[i])
	}
	return strings.Join(pages, "\f")
}

func extractPDFText(ctx context.Context, path, bin string, data []byte) (text string, review bool) {
	if bin != "" {
		out, err := boundedPDFOutput(ctx, path, bin, "-enc", "UTF-8", path, "-")
		if err == nil {
			if !bytes.HasSuffix(out, []byte("\f")) {
				return "", true
			}
			text = pdfPageText(out)
			if text == "" {
				// A rendered page with no readable text must not become ready
				// from arbitrary PDF string literals.
				return "", false
			}
		} else if len(out) > 0 || errors.Is(err, ErrKnowledgeTooLarge) || errors.Is(err, phiguard.ErrBlocked) || ctx.Err() != nil {
			return "", true
		}
	}
	if text == "" {
		// Literal operators alone cannot resolve replacement text or the font's glyph mapping.
		fallback, actualText := pdfOperatorText(data)
		if actualText || fallback != "" && (bytes.Contains(data, []byte("/ToUnicode")) ||
			bytes.Contains(data, []byte("/Encoding")) || bytes.Contains(data, []byte("/ObjStm")) ||
			len(rePDFPage.FindAllIndex(data, 2)) != 1) {
			return "", true
		}
		if rePDFImage.Match(data) {
			return "", holdsPatientData(fallback)
		}
		text, bin = fallback, ""
	}
	if len(text) > KnowledgeMaxContentBytes || strings.ContainsRune(text, utf8.RuneError) {
		return "", true
	}
	for page := range strings.SplitSeq(text, "\f") {
		if brokenThaiPage(page) {
			if bin == "" {
				return "", true
			}
			fixed := recoverThaiPDF(ctx, path, bin, text)
			return fixed, fixed == ""
		}
	}
	return text, false
}

// Keep all Poppler stdout bounded, including the first read.
func boundedPDFOutput(ctx context.Context, path, bin string, args ...string) ([]byte, error) {
	cmd, err := phiguard.Command(ctx, filepath.Dir(path), bin, args...)
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(out, KnowledgeMaxContentBytes+1))
	_ = out.Close()
	waitErr := cmd.Wait()
	if len(b) > KnowledgeMaxContentBytes {
		return nil, ErrKnowledgeTooLarge
	}
	return b, errors.Join(err, waitErr)
}

// For short pages only, require the rendered page to consist exclusively of
// glyph references. A path, image, unknown element or missing tool needs OCR.
func pdfOnlyGlyphs(ctx context.Context, path, bin string, page, minGlyphs, maxGlyphs int) bool {
	if bin == "" || page > knowledgeMaxPDFPages {
		return false
	}
	p := strconv.Itoa(page)
	svg, err := boundedPDFOutput(ctx, path, filepath.Join(filepath.Dir(bin), "pdftocairo"), "-svg", "-f", p, "-l", p, path, "-")
	if err != nil {
		return false
	}
	d := xml.NewDecoder(bytes.NewReader(svg))
	glyphs := 0
	for {
		token, err := d.Token()
		if err != nil {
			return err == io.EOF && glyphs >= minGlyphs && glyphs <= maxGlyphs
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "svg", "g":
		case "defs":
			if d.Skip() != nil {
				return false
			}
		case "use":
			var ref string
			for _, attr := range start.Attr {
				if attr.Name.Local == "href" {
					ref = attr.Value
				}
			}
			if !strings.HasPrefix(ref, "#glyph") {
				return false
			}
			glyphs++
		default:
			return false
		}
	}
}

func recoverThaiPDF(ctx context.Context, path, bin, original string) string {
	if holdsPatientData(original) {
		return ""
	}
	// The sibling Poppler tool uses the visible text's coordinates, not the /ActualText origin.
	xmlBin := filepath.Join(filepath.Dir(bin), "pdftohtml")
	layout, err := boundedPDFOutput(ctx, path, xmlBin, "-i", "-xml", "-nomerge", "-noroundcoord", "-stdout", "-enc", "UTF-8", path)
	if err != nil {
		return ""
	}
	raw, err := boundedPDFOutput(ctx, path, bin, "-raw", "-enc", "UTF-8", path, "-")
	if err != nil || !bytes.HasSuffix(raw, []byte("\f")) {
		return ""
	}
	return reconcileThaiPDF(original, layout, pdfPageText(raw))
}

func reconcileThaiPDF(original string, layout []byte, raw string) string {
	var doc struct {
		Pages []struct {
			Runs []pdfTextRun `xml:"text"`
		} `xml:"page"`
	}
	pages := strings.Split(original, "\f")
	// Poppler wraps styled text in literal tags. Escaped text stays escaped.
	plain := strings.NewReplacer("<b>", "", "</b>", "", "<i>", "", "</i>", "").Replace(string(layout))
	if xml.Unmarshal([]byte(plain), &doc) != nil || len(doc.Pages) != len(pages) {
		return ""
	}
	ordered := strings.Split(raw, "\f")
	if len(ordered) != len(pages) || holdsPatientData(raw) {
		return ""
	}
	for i, page := range pages {
		if !brokenThaiPage(page) {
			continue
		}
		fixed := thaiPDFLines(doc.Pages[i].Runs)
		if fixed == "" || invalidThaiClusters(fixed) || !samePDFGlyphs(page, fixed) {
			return ""
		}
		// Preserve a deliberately spaced heading only on exact three-way agreement.
		for _, run := range thaiGlyphRun.FindAllString(fixed, -1) {
			if fixed != page || fixed != ordered[i] || strings.Contains(strings.TrimSpace(run), "\n") {
				return ""
			}
		}
		// Raw gives content order. Every fragment must match verbatim with only its
		// line boundary allowed to change, never letters, punctuation or codes.
		rest := fixed
		for line := range strings.SplitSeq(ordered[i], "\n") {
			var ok bool
			rest, ok = strings.CutPrefix(strings.TrimSpace(rest), strings.TrimSpace(line))
			if !ok {
				return ""
			}
		}
		if strings.TrimSpace(rest) != "" {
			return ""
		}
		pages[i] = fixed
	}
	result := strings.Join(pages, "\f")
	if len(result) > KnowledgeMaxContentBytes {
		return ""
	}
	return result
}

// Reordering can move fragments, but cannot account for missing or extra text.
func samePDFGlyphs(original, fixed string) bool {
	counts := make(map[rune]int)
	for _, r := range original {
		if !unicode.IsSpace(r) {
			counts[r]++
		}
	}
	for _, r := range fixed {
		if !unicode.IsSpace(r) {
			counts[r]--
		}
	}
	for _, n := range counts {
		if n != 0 {
			return false
		}
	}
	return true
}

type pdfTextRun struct {
	Top    float64 `xml:"top,attr"`
	Left   float64 `xml:"left,attr"`
	Width  float64 `xml:"width,attr"`
	Height float64 `xml:"height,attr"`
	Text   string  `xml:",chardata"`
}

// Join touching runs on a common baseline (mixed fonts can have different tops).
// Reject overlaps, column jumps and ambiguous gaps instead of guessing separators.
func thaiPDFLines(runs []pdfTextRun) string {
	var result strings.Builder
	var bottom, right float64
	for i, r := range runs {
		if r.Height <= 0 || r.Width <= 0 || r.Text == "" {
			return ""
		}
		y := r.Top + r.Height
		if i > 0 {
			dy, gap := y-bottom, r.Left-right
			switch {
			case dy >= r.Height*0.5:
				result.WriteByte('\n')
			case dy < -r.Height*0.2 || dy > r.Height*0.2 || gap < -r.Height*0.1 || gap > r.Height*0.1:
				return ""
			}
		}
		result.WriteString(r.Text)
		bottom, right = y, r.Left+r.Width
	}
	return strings.TrimSpace(result.String())
}

// extractPDFTextPureGo reads simple uncompressed or zlib-compressed PDF text operators (Tj / TJ)
// when pdftotext is absent (e.g. minimal unit-test fixtures).
func extractPDFTextPureGo(data []byte) string {
	text, _ := pdfOperatorText(data)
	return text
}

func pdfOperatorText(data []byte) (string, bool) {
	var out strings.Builder
	var actualText bool
	emitStream := func(raw []byte) {
		if len(raw) == 0 {
			return
		}
		if strings.Contains(string(raw), "Tj") || strings.Contains(string(raw), "TJ") {
			actualText = actualText || bytes.Contains(raw, []byte("/ActualText"))
			out.WriteString(extractPDFOperatorsText(raw))
			out.WriteByte('\n')
		}
	}
	pos := 0
	for {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx < 0 {
			break
		}
		start := pos + idx + len("stream")
		if start < len(data) && data[start] == '\r' {
			start++
		}
		if start < len(data) && data[start] == '\n' {
			start++
		}
		endIdx := bytes.Index(data[start:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		stream := bytes.TrimRight(data[start:start+endIdx], "\r\n")
		pos = start + endIdx + len("endstream")
		if zr, err := zlib.NewReader(bytes.NewReader(stream)); err == nil {
			if dec, err := io.ReadAll(io.LimitReader(zr, 8<<20)); err == nil {
				emitStream(dec)
			}
			_ = zr.Close()
		} else {
			emitStream(stream)
		}
	}
	return strings.TrimSpace(out.String()), actualText
}

func extractPDFOperatorsText(stream []byte) string {
	var b strings.Builder
	for i := 0; i < len(stream); i++ {
		switch stream[i] {
		case '(':
			var lit []byte
			depth := 1
			i++
			for i < len(stream) && depth > 0 {
				ch := stream[i]
				if ch == '\\' && i+1 < len(stream) {
					i++
					switch stream[i] {
					case 'n':
						lit = append(lit, '\n')
					case 'r':
						lit = append(lit, '\r')
					case 't':
						lit = append(lit, '\t')
					default:
						lit = append(lit, stream[i])
					}
				} else if ch == '(' {
					depth++
					lit = append(lit, ch)
				} else if ch == ')' {
					depth--
					if depth > 0 {
						lit = append(lit, ch)
					}
				} else {
					lit = append(lit, ch)
				}
				i++
			}
			i--
			b.WriteString(decodePDFStringBytes(lit))
			b.WriteByte(' ')
		case '<':
			if i+1 < len(stream) && stream[i+1] == '<' {
				i++
				continue
			}
			end := bytes.IndexByte(stream[i+1:], '>')
			if end >= 0 {
				hexStr := strings.Map(func(r rune) rune {
					if unicode.IsSpace(r) {
						return -1
					}
					return r
				}, string(stream[i+1:i+1+end]))
				if len(hexStr)%2 == 1 {
					hexStr += "0"
				}
				if raw, err := hex.DecodeString(hexStr); err == nil {
					b.WriteString(decodePDFStringBytes(raw))
					b.WriteByte(' ')
				}
				i += 1 + end
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func decodePDFStringBytes(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, (len(raw)-2)/2)
		for i := range u16 {
			u16[i] = uint16(raw[2+2*i])<<8 | uint16(raw[2+2*i+1])
		}
		return string(utf16.Decode(u16))
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	return ""
}

func rasterizePDFPages(ctx context.Context, path string, data []byte, expected int) ([][]byte, error) {
	if expected > knowledgeMaxPDFPages {
		return nil, ErrKnowledgeTooLarge
	}
	bin := knowledgeFirstBinary("pdftoppm", "/opt/homebrew/bin/pdftoppm", "/usr/local/bin/pdftoppm")
	if bin != "" {
		tmpDir, err := phiguard.MkdirTemp(os.TempDir(), "obserp-pdf-pages-*")
		if err == nil {
			defer func() { _ = os.RemoveAll(tmpDir) }()
			// Output names are relative to tmpDir so its random digits never reach the screen.
			scale, value, last := "-r", "180", knowledgeMaxPDFPages
			if localPageReview(ctx) != nil {
				// Render one extra page to detect overflow instead of accepting
				// the first eight pages of a longer or inconsistent document.
				scale, value, last = "-scale-to", "1800", knowledgeMaxPDFPages+1
			}
			cmd, cmdErr := phiguard.Command(ctx, filepath.Dir(path), bin, "-png", scale, value, "-f", "1", "-l", strconv.Itoa(last), path, "page")
			if cmdErr != nil {
				return nil, cmdErr
			}
			cmd.Dir = tmpDir
			if cmd.Run() == nil {
				matches, _ := filepath.Glob(filepath.Join(tmpDir, "page-*.png"))
				if localPageReview(ctx) != nil && len(matches) != expected {
					return nil, ErrKnowledgeUnreadable
				}
				sort.Strings(matches)
				var pages [][]byte
				for _, m := range matches {
					if b, rErr := os.ReadFile(m); rErr == nil && len(b) > 0 {
						pages = append(pages, b)
					}
				}
				if len(pages) > 0 {
					return pages, nil
				}
			}
		}
	}
	if localPageReview(ctx) != nil && bin == "" {
		return nil, ErrKnowledgeReviewUnavailable
	}
	if expected > 0 || localPageReview(ctx) != nil {
		return nil, ErrKnowledgeUnreadable
	}
	if imgs := extractEmbeddedPDFJPEGs(data); len(imgs) > 0 {
		return imgs, nil
	}
	if sips := knowledgeFirstBinary("/usr/bin/sips"); sips != "" {
		tmpDir, err := phiguard.MkdirTemp(os.TempDir(), "obserp-pdf-sips-*")
		if err == nil {
			defer func() { _ = os.RemoveAll(tmpDir) }()
			cmd, cmdErr := phiguard.Command(ctx, filepath.Dir(path), sips, "-s", "format", "png", path, "--out", "page.png")
			if cmdErr != nil {
				return nil, cmdErr
			}
			cmd.Dir = tmpDir
			if cmd.Run() == nil {
				if b, rErr := os.ReadFile(filepath.Join(tmpDir, "page.png")); rErr == nil && len(b) > 0 {
					return [][]byte{b}, nil
				}
			}
		}
	}
	return nil, errors.New("pdf rasterizer unavailable")
}

// extractEmbeddedPDFJPEGs extracts embedded /DCTDecode JPEG streams so scanned PDFs work
// even on hosts without poppler/pdftoppm (and in unit tests).
func extractEmbeddedPDFJPEGs(data []byte) [][]byte {
	var out [][]byte
	pos := 0
	for len(out) < knowledgeMaxPDFPages {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx < 0 {
			break
		}
		start := pos + idx + len("stream")
		if start < len(data) && data[start] == '\r' {
			start++
		}
		if start < len(data) && data[start] == '\n' {
			start++
		}
		endIdx := bytes.Index(data[start:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		stream := bytes.TrimRight(data[start:start+endIdx], "\r\n")
		pos = start + endIdx + len("endstream")
		if len(stream) >= 4 && stream[0] == 0xFF && stream[1] == 0xD8 && stream[2] == 0xFF {
			cp := make([]byte, len(stream))
			copy(cp, stream)
			out = append(out, cp)
		}
	}
	return out
}

func parseDecimalSatang(raw string) (int64, bool) {
	clean := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	whole, frac, ok := strings.Cut(clean, ".")
	if !ok || len(frac) != 2 {
		return 0, false
	}
	w, err1 := strconv.ParseInt(whole, 10, 64)
	f, err2 := strconv.ParseInt(frac, 10, 64)
	if err1 != nil || err2 != nil || w < 0 || f < 0 || f >= 100 {
		return 0, false
	}
	return w*100 + f, true
}

var _ = fmt.Sprintf

// rePDFStream is one stream body; rePDFImage an image XObject, which a PDF with no text layer must hold (r8).
var (
	rePDFStream = regexp.MustCompile(`(?s)stream\r?\n.*?endstream`)
	rePDFImage  = regexp.MustCompile(`/Subtype\s*/Image\b`)
)

// pdfSyntaxText is what a PDF reads as besides its text layer: dictionaries, metadata, comments, text streams such
// as XMP, and anything appended. NUL bytes are dropped so a UTF-16 string reads as text; a binary stream (an image
// or a compressed text layer, both screened elsewhere) and an invalid byte become a line break (r8).
// shortcut: compressed object streams and hex strings are not decoded; inflate them if metadata is ever kept there.
func pdfSyntaxText(data []byte) string {
	s := rePDFStream.ReplaceAllStringFunc(string(data), func(m string) string {
		if utf8.ValidString(m) && !strings.Contains(m, "\x00") {
			return m
		}
		return "\n"
	})
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\n")
}

// zipPartsText is the text of every part of an Office file: an XML part (.xml, .rels, and VML, which Office writes
// as loose XML) as its character data, comments, processing instructions and every attribute value, one per line,
// so drawing titles and alt text, link targets and control names are read (r10) as well as properties, headers,
// comments and sheet names (r8) and what the parser reads only in part (r9); any other part (an image, an embedded
// object, stray text) as its readable characters, with NUL bytes dropped so UTF-16 reads, and as NUL-separated runs.
// A part that does not open, parse or fit the read cap makes the whole file unreadable, so none of it goes unscreened.
// shortcut: embedded images are not OCR'd and compressed embedded objects are not inflated; screen them if Office
// uploads start to carry scans.
func zipPartsText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, f := range zr.File {
		// Read whole or not at all: deflate fits a large part in a small upload, and zip enforces the declared size.
		if f.UncompressedSize64 > 32<<20 {
			return "", fmt.Errorf("office part %s is past the read cap", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		err = zipPartText(&out, f.Name, rc)
		_ = rc.Close()
		if err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

func zipPartText(out *strings.Builder, name string, r io.Reader) error {
	ext := strings.ToLower(path.Ext(name))
	if ext != ".xml" && ext != ".rels" && ext != ".vml" {
		b, err := io.ReadAll(r)
		s := strings.ToValidUTF8(string(b), "\n")
		out.WriteString(strings.ReplaceAll(s, "\x00", "") + "\n" + strings.ReplaceAll(s, "\x00", "\n") + "\n")
		return err
	}
	dec := xml.NewDecoder(r)
	if ext == ".vml" {
		dec.Strict, dec.AutoClose = false, xml.HTMLAutoClose
	}
	line := func(b []byte) { out.Write(b); out.WriteByte('\n') }
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.CharData:
			line(t)
		case xml.Comment:
			line(t)
		case xml.Directive:
			line(t)
		case xml.ProcInst:
			line(t.Inst)
		case xml.StartElement:
			for _, a := range t.Attr {
				out.WriteString(a.Value + "\n")
			}
		}
	}
}
