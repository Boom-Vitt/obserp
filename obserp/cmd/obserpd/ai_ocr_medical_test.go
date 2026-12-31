package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// grayPNG renders a size x size grayscale PNG from shade(x, y) as a data URL.
func grayPNG(size int, shade func(x, y int) uint8) string {
	img := image.NewGray(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetGray(x, y, color.Gray{Y: shade(x, y)})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// ctWithBand is the CT render with a coloured vertical band over columns lo..hi-1, as a viewer frame, a crop
// edge or a measurement line leaves it.
func ctWithBand(lo, hi int) string {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			g := ctSlice(x, y)
			img.Set(x, y, color.RGBA{g, g, g, 255})
			if x >= lo && x < hi {
				img.Set(x, y, color.RGBA{200, 40, 40, 255})
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// ctSlice is a fresh CT-style render: black field, a body section graded through the grays, a bright bone and an
// overlay strip in the corner, as a DICOM viewer exports it.
func ctSlice(x, y int) uint8 {
	dx, dy := x-128, y-128
	switch r2 := dx*dx + dy*dy; {
	case y < 12 && x < 120 && (x/3+y)%4 == 0:
		return 255
	case r2 < 30*30 && dx > 0:
		return 235
	case r2 < 100*100:
		return uint8(60 + r2*140/(100*100) + (x^y)&15)
	}
	return uint8(4 + (x*7+y*13)%6)
}

// dxFilm is a plain radiograph: a soft gradient over the whole film.
func dxFilm(x, y int) uint8 { return uint8(40 + x*150/256 + (x*y)%12) }

// scannedPage is a grayscale scan of a printed page: white paper, black text lines.
func scannedPage(x, y int) uint8 {
	if y%16 < 3 && x > 16 && x < 240 {
		return 20
	}
	return 250
}

// Item 271 F23 (I05 of F06): a medical image is held before any model reads it, with the Thai notice, whatever
// text the model reads from it; a DICOM overlay in the text is held too. Paper documents still read.
func TestOCRHoldsMedicalImages(t *testing.T) {
	env := testEnv()
	if runtime.GOOS == "windows" {
		t.Skip("stub tesseract is a shell script")
	}
	var modelCalls atomic.Int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet { // GET /v1/models lists models; it reads no image
			modelCalls.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer mock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL
	binDir := t.TempDir()
	page, reads := filepath.Join(binDir, "page.txt"), filepath.Join(binDir, "reads")
	writeTesseractStub(t, filepath.Join(binDir, "tesseract"),
		"#!/bin/sh\nif [ \"$1\" = \"--list-langs\" ]; then printf 'List of available languages (2):\\ntha\\neng\\n'; exit 0; fi\necho x >>'"+reads+"'\ncat >/dev/null\ncat '"+page+"'\n")
	// calls counts the model calls so far: Tesseract runs and requests to the model server.
	calls := func() int {
		b, _ := os.ReadFile(reads)
		return bytes.Count(b, []byte("\n")) + int(modelCalls.Load())
	}
	t.Setenv("PATH", binDir+":/usr/bin:/bin")
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	scan := func(img, text string) (int, string) {
		if err := os.WriteFile(page, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
			"image_base64": img, "model": "tesseract", "mode": "general", "save_history": false,
		}, cookie)
		return res.StatusCode, string(readAllClose(t, res))
	}
	// What a model read from the demo pack's dicom-CT.png (au3 phase E): no ID, so only the pixels can hold it.
	const misread = "นายกระจำปี วัฒนธรรม สิ่งแวดล้อม"
	held := func(name string, code int, body string) {
		t.Helper()
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, "patient_data_blocked") || !strings.Contains(body, patientDataHeldTH) {
			t.Errorf("%s = %d %.300s, want the Thai 422", name, code, body)
		}
	}
	// The pixel rule holds before any model reads the image: no Tesseract run, no model request.
	for name, img := range map[string]string{"CT render": grayPNG(256, ctSlice), "DX render": grayPNG(256, dxFilm), "CT with a coloured edge": ctWithBand(0, 3),
		"CT with an 8px centre stripe": ctWithBand(124, 132), "DX at half contrast": grayPNG(256, func(x, y int) uint8 { return 64 + dxFilm(x, y)/2 })} {
		before := calls()
		code, body := scan(img, misread)
		held(name, code, body)
		if n := calls() - before; n != 0 {
			t.Errorf("%s made %d model calls, want 0", name, n)
		}
	}
	// The text rule holds after Tesseract reads the page and before any model does.
	for _, overlay := range []string{
		"CT ABDOMEN W:400 L:40\nSe: 3 Im: 42\nนาง สมศรี ใจดี ID 66123457",
		"Patient ID: 6612345\nStudy Date: 20261212\nModality: CT",
		"Patient ID: 6612345\nStudy Date 20261212",
		"INSURED\nSomchai Test\nDIAGNOSIS\nAcute pneumonia", // a claim form as Tesseract reads it
	} {
		before := calls()
		code, body := scan(makeValidPNGDataURL(32, 32), overlay)
		held(overlay, code, body)
		if n := calls() - before; n != 1 {
			t.Errorf("%q made %d model calls, want 1 (Tesseract)", overlay, n)
		}
		if mlxShouldExtract("accounting", overlay) {
			t.Errorf("the DICOM overlay transcription %q was sent to the extractor", overlay)
		}
	}
	// A claim form has no patient number, so the Thai refusal must not name only a number. The local model reads a page
	// before its text can be checked, so the refusal must not say that no AI was given it.
	if !strings.Contains(patientDataHeldTH, "ชื่อหรือเลขที่") || strings.Contains(patientDataHeldTH, "ไม่ได้ส่งให้ AI") {
		t.Errorf("refusal = %q, want it to cover a name and to be true", patientDataHeldTH)
	}
	for name, img := range map[string]string{"scanned page": grayPNG(256, scannedPage), "paper photo": makeValidPNGDataURL(32, 32)} {
		if code, body := scan(img, "ใบเสร็จรับเงิน ข้าวสาร 1 ถุง 250.00 บาท"); code != http.StatusOK {
			t.Errorf("%s = %d %.300s, want 200", name, code, body)
		}
	}
}

// Item 271 F23 b: a business letter or invoice header naming a person is not a viewer overlay.
func TestMedicalOverlayPassesBusinessText(t *testing.T) {
	for _, text := range []string{
		"Sold to: Mr. Lee (Head Office) Customer ID: C001",
		"ATTN: MR SOMCHAI, HEAD OF SALES LINE ID SOMCHAI01",
		"Dear Mr. Lee, we confirm an order of steel plate W=1220 L=2440",
		"Ship to Mr. Somchai, an office chair W: 60 L: 55 cm",
		"นางสาว สมหญิง Line ID: somying\nโต๊ะ W=120 L=60",
		"สกรู ST4.2mm 100 ตัว\nนาย สมชาย ใจดี ID card",
		"Invoice CT scanner HEAD coil 1 unit\nModality worklist license",
		"แผ่นอะลูมิเนียม W=1220 L=2440 Thk 2 mm",
		"Dear Mr Lee, Customer ID: 1234, steel plate W=1220 L=2440",
	} {
		if phiguard.MedicalOverlay(text) {
			t.Errorf("phiguard.MedicalOverlay(%q) = true, want business text to pass", text)
		}
	}
	if !phiguard.MedicalOverlay("MRI BRAIN\nSe: 4 Im: 12") {
		t.Error("an MRI overlay passed")
	}
}

// Item 271 F23: typed text with an HN or AN behind an invisible character or Thai or full-width digits is blanked,
// and the rest of it kept.
func TestBlankPatientIDsReadsHiddenIDs(t *testing.T) {
	const head, tail = "ผู้ป่วย ", " ค่ายา 128.50 บาท"
	for _, id := range []string{"H\u200bN 6612345", "A\u200bN 6612345", "AN ๖๖๑๒๓๔๕", "AN ６６１２３４５", "AN\u200b6612345"} {
		out, blanked, ok := blankPatientIDs(head + id + tail)
		if !blanked || !ok || !strings.HasPrefix(out, head) || !strings.HasSuffix(out, tail) ||
			strings.IndexFunc(out[len(head):len(out)-len(tail)], unicode.IsDigit) >= 0 {
			t.Errorf("blankPatientIDs(%+q) = %+q blanked=%v ok=%v", id, out, blanked, ok)
		}
	}
}

// I05: phi1's company tax ID rule reaches the image reply: a company's tax ID stays, a person's goes.
func TestImageReplyKeepsCompanyTaxID(t *testing.T) {
	got := redactImageReply("ผู้ขาย บริษัท ตัวอย่าง จำกัด เลขประจำตัวผู้เสียภาษี 0105559012342\nลูกค้า เลขบัตรประชาชน 1101700230705")
	if !strings.Contains(got, "0105559012342") || strings.Contains(got, "1101700230705") {
		t.Fatalf("redactImageReply = %q", got)
	}
}
