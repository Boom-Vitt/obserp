package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/localai"
)

type knowledgeResponse struct {
	Status    knowledgeStatus `json:"status"`
	Added     int             `json:"added"`
	Skipped   int             `json:"skipped"`
	Duplicate int             `json:"duplicate"`
}

type knowledgeSearchResponse struct {
	Hits   []knowledgeHit `json:"hits"`
	Notice string         `json:"notice"`
}

func knowledgeUploadBytes(t *testing.T, client *http.Client, ts *httptest.Server, cookie *http.Cookie, role string, files map[string][]byte) (int, knowledgeResponse) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if role != "" {
		if err := mw.WriteField("role", role); err != nil {
			t.Fatal(err)
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fw, err := mw.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/knowledge", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(cookie)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out knowledgeResponse
	body := readAllClose(t, res)
	if res.StatusCode == http.StatusOK && json.Unmarshal(body, &out) != nil {
		t.Fatalf("upload response: %s", body)
	}
	return res.StatusCode, out
}

func knowledgeUpload(t *testing.T, client *http.Client, ts *httptest.Server, cookie *http.Cookie, files map[string]string) (int, knowledgeResponse) {
	t.Helper()
	raw := make(map[string][]byte, len(files))
	for k, v := range files {
		raw[k] = []byte(v)
	}
	return knowledgeUploadBytes(t, client, ts, cookie, "", raw)
}

func knowledgeGet(t *testing.T, client *http.Client, ts *httptest.Server, cookie *http.Cookie, method, path string, out any) int {
	t.Helper()
	res := doSameOriginReq(t, client, method, ts.URL, path, nil, cookie)
	body := readAllClose(t, res)
	if res.StatusCode == http.StatusOK && out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			t.Fatalf("%s %s: %s", method, path, body)
		}
	}
	return res.StatusCode
}

func waitKnowledgeSettled(t *testing.T, client *http.Client, ts *httptest.Server, cookie *http.Cookie) knowledgeResponse {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var got knowledgeResponse
		knowledgeGet(t, client, ts, cookie, http.MethodGet, "/api/v2/ai/knowledge", &got)
		if got.Status.State != "learning" {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("learning never finished: %+v", got.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func makeCrispScanImage(t *testing.T, jpegOut bool, seed uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 260, 140))
	for y := range 140 {
		for x := range 260 {
			c := color.NRGBA{R: 250, G: 250, B: 248, A: 255}
			if y == 24 || y == 54 || y == 84 || (x > 20 && x < 230 && y > 30 && y < 44 && (x+int(seed))%5 != 0) {
				c = color.NRGBA{R: 18, G: 24, B: 30, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if jpegOut {
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeFaintScanImage(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 240, 140))
	for y := range 140 {
		for x := range 240 {
			v := uint8(232 + ((x + y) % 12))
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTextPDFBytes(t *testing.T, pages []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, 4+len(pages)*2)
	writeObj := func(id int, body string) {
		for len(offsets) < id {
			offsets = append(offsets, 0)
		}
		offsets[id-1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, body)
	}
	kidRefs := make([]string, 0, len(pages))
	for i := range pages {
		kidRefs = append(kidRefs, fmt.Sprintf("%d 0 R", 4+i*2))
	}
	fontObjID := 4 + len(pages)*2
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kidRefs, " "), len(pages)))
	writeObj(3, "<< /ProcSet [/PDF /Text] >>")
	for i, pageText := range pages {
		pageID := 4 + i*2
		streamID := pageID + 1
		esc := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(pageText)
		stream := fmt.Sprintf("BT /F1 12 Tf 40 720 Td (%s) Tj ET", esc)
		writeObj(pageID, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 %d 0 R >> >> /MediaBox [0 0 612 792] /Contents %d 0 R >>", fontObjID, streamID))
		writeObj(streamID, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	writeObj(fontObjID, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefPos)
	return buf.Bytes()
}

func makeScannedPDFBytes(t *testing.T, jpegs [][]byte) []byte {
	t.Helper()
	var pdf, kids, xref bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	count := 3 + len(jpegs)*3
	write := func(id int, body string) {
		fmt.Fprintf(&xref, "%010d 00000 n \n", pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", id, body)
	}
	write(1, "<< /Type /Catalog /Pages 2 0 R >>")
	for i := range jpegs {
		fmt.Fprintf(&kids, "%d 0 R ", 3+i*3)
	}
	write(2, fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(jpegs), kids.String()))
	for i, jpg := range jpegs {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
		if err != nil {
			t.Fatal(err)
		}
		id := 3 + i*3
		write(id, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im %d 0 R >> >> /Contents %d 0 R >>", cfg.Width, cfg.Height, id+1, id+2))
		write(id+1, fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream", cfg.Width, cfg.Height, len(jpg), jpg))
		cmd := fmt.Sprintf("q %d 0 0 %d 0 0 cm /Im Do Q", cfg.Width, cfg.Height)
		write(id+2, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(cmd), cmd))
	}
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", count, xref.String(), count, pdf.Len())
	return pdf.Bytes()
}

func makeDOCXBytes(t *testing.T, paragraphs []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	ct, err := zw.Create("[Content_Types].xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(ct, `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`); err != nil {
		t.Fatal(err)
	}
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	var doc strings.Builder
	doc.WriteString(`<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paragraphs {
		esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(p)
		doc.WriteString(`<w:p><w:r><w:t>`)
		doc.WriteString(esc)
		doc.WriteString(`</w:t></w:r></w:p>`)
	}
	doc.WriteString(`</w:body></w:document>`)
	if _, err := w.Write([]byte(doc.String())); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestAIKnowledgePage drives the plain knowledge page: a dropped file is learned with no further
// click, an HIS question finds the HIS article and org-wide learned doc in the shared RAG index,
// staff can search org-wide documents without admin access, and only owners and admins may add or
// remove documents.
func TestAIKnowledgePage(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env) // no MLX: hash vectors only
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	his := fixtureKBArticle(301, "ระบบ HIS: การเข้าใช้งานและการขอสิทธิ์", "ไอที", "เข้าใช้ระบบ HIS อย่างไร",
		"ระบบ HIS (Hospital Information System) ใช้บันทึกข้อมูลผู้ป่วย เข้าใช้งานผ่านเบราว์เซอร์ด้วยบัญชีบริษัท "+
			"ขอสิทธิ์ใช้งาน HIS ผ่านฝ่ายไอทีโดยให้หัวหน้าแผนกอนุมัติ")
	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], his)
	// The record that used to come first: an invoice to an HIS vendor.
	rt.memERP.tables["invoices"] = append(rt.memERP.tables["invoices"], map[string]any{
		"id": "inv-his", "org_id": fixtureOrgID, "doc_no": "INV-2026-0999", "client_name": "HIS Solutions Co., Ltd.", "status": "posted",
	})
	rt.memERP.mu.Unlock()

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	var got knowledgeResponse
	if code := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge", &got); code != 200 || got.Status.State != "ready" || got.Status.Documents != 0 || got.Status.Articles != 16 {
		t.Fatalf("empty page: %d %+v", code, got)
	}

	code, up := knowledgeUpload(t, client, ts, owner, map[string]string{
		"his-ward-guide.md": "# คู่มือ HIS หอผู้ป่วย\nพยาบาลเข้าใช้งานระบบ HIS ด้วยบัญชีบริษัท แล้วเลือกหอผู้ป่วยก่อนบันทึกสัญญาณชีพ",
		"installer.exe":     "MZ-binary",
	})
	if code != 200 || up.Added != 1 || up.Skipped != 1 || up.Status.State != "learning" {
		t.Fatalf("drop: %d %+v", code, up)
	}
	got = waitKnowledgeSettled(t, client, ts, owner)
	if got.Status.Documents != 1 || len(got.Status.Files) != 1 {
		t.Fatalf("settled list: %+v", got.Status)
	}
	doc := got.Status.Files[0]
	if doc.Name != "his-ward-guide.md" || doc.Source != "" || got.Status.Problem != "" || doc.State != "ready" || doc.StatusTH != "พร้อมใช้" {
		t.Fatalf("learned list: %+v", got.Status)
	}

	q := "/api/v2/ai/knowledge/search?q=" + url.QueryEscape("ระบบ HIS เข้าใช้งานอย่างไร")
	var ownerHits, staffHits knowledgeSearchResponse
	if code := knowledgeGet(t, client, ts, owner, http.MethodGet, q, &ownerHits); code != 200 || len(ownerHits.Hits) == 0 {
		t.Fatalf("owner search: %d %+v", code, ownerHits)
	}
	if first := ownerHits.Hits[0]; first.Kind != "article" || first.ArticleID != his["id"] {
		t.Fatalf("an HIS question should find the HIS article first, got %+v", ownerHits.Hits)
	}
	var sawDoc bool
	for _, h := range ownerHits.Hits {
		if h.Kind == "document" && h.ArticleID == doc.NoteID {
			if strings.Contains(h.Title, "his-ward-guide.md") {
				t.Fatalf("note title must not repeat filename: %+v", h)
			}
			sawDoc = true
		}
		if h.Kind == "record" && h.Title == "INV-2026-0999" {
			t.Fatalf("an invoice that only shares the word HIS is not an answer: %+v", ownerHits.Hits)
		}
	}
	if !sawDoc {
		t.Fatalf("the learned document is missing from the owner's search: %+v", ownerHits.Hits)
	}
	// Shared RAG index: org-wide documents are searchable by workspace staff as well.
	if code := knowledgeGet(t, client, ts, employee, http.MethodGet, q, &staffHits); code != 200 || len(staffHits.Hits) == 0 || staffHits.Hits[0].ArticleID != his["id"] {
		t.Fatalf("staff search: %d %+v", code, staffHits)
	}
	var staffSawDoc bool
	for _, h := range staffHits.Hits {
		if h.Kind == "document" && h.ArticleID == doc.NoteID {
			staffSawDoc = true
		}
	}
	if !staffSawDoc {
		t.Fatalf("staff should find org-wide uploaded doc in shared RAG search: %+v", staffHits.Hits)
	}

	if code, _ := knowledgeUpload(t, client, ts, employee, map[string]string{"x.md": "x"}); code != http.StatusForbidden {
		t.Fatalf("staff upload: %d", code)
	}
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		if code := knowledgeGet(t, client, ts, employee, m, "/api/v2/ai/knowledge?id="+doc.ID, nil); code != http.StatusForbidden {
			t.Fatalf("staff %s: %d", m, code)
		}
	}

	if code := knowledgeGet(t, client, ts, owner, http.MethodDelete, "/api/v2/ai/knowledge?id="+doc.ID, &got); code != 200 || got.Status.Documents != 0 {
		t.Fatalf("remove: %d %+v", code, got.Status)
	}
	if entries, _ := os.ReadDir(rt.dataFactory.KnowledgeDir()); len(entries) != 0 {
		t.Fatalf("the uploaded copy should be deleted, found %v", entries)
	}
	if code := knowledgeGet(t, client, ts, owner, http.MethodDelete, "/api/v2/ai/knowledge?id="+doc.ID, nil); code != http.StatusNotFound {
		t.Fatalf("second remove: %d", code)
	}
}

// TestAIKnowledgeHospitalQualityBars verifies all Data Factory Bar D requirements:
// 10 hospital documents across text PDF, scanned Thai PDF, form photo, CSV table, DOCX, and
// 8-page policy PDF (top-3 hit >= 9/10 + /kb/ask answerable); duplicate prevention; deletion from
// search & /kb/ask; role ACL restriction; and #945 OCR guards flagging bad/unreadable scans.
func TestAIKnowledgeHospitalQualityBars(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = nil
	rt.memERP.mu.Unlock()
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}

	// Deterministic OCR stub reproducing real scan outputs including crisp Thai forms, multi-page
	// scanned PDFs, and #945 guard failure scenarios keyed on embedded filename.
	ocrTextByFile := map[string]datafactory.PageOCRResult{
		"defibrillator-scan.pdf#1": {
			Text: "ใบตรวจเช็กเครื่องกระตุกหัวใจไฟฟ้า Defibrillator ZOLL AED รุ่น R-Series ผ่านการทดสอบพลังงาน 200 จูล พร้อมใช้งาน ห้องฉุกเฉิน ER อาคาร B",
		},
		"vaccine-coldchain-2p.pdf#1": {
			Text: "บันทึกอุณหภูมิตู้เย็นวัคซีน เภสัชกรรม หน้า 1 ตู้เย็นเบอร์ VAX-02 ช่วงควบคุม 2.0 ถึง 8.0 องศาเซลเซียส",
		},
		"vaccine-coldchain-2p.pdf#2": {
			Text: "บันทึกอุณหภูมิตู้เย็นวัคซีน หน้า 2 แจ้งเตือนสัญญาณ Alarm ทันทีเมื่ออุณหภูมิสูงกว่า 8.0 องศาเซลเซียส เกิน 15 นาที",
		},
		"ipd-supply-form.jpg#1": {
			Text:   "ใบขอเบิกเวชภัณฑ์ด่วน หอผู้ป่วยใน 5A รหัสฟอร์ม IPD-SUP-99 รายการ Gauze Sterile 4x4 จำนวน 20 กล่อง แพ็ก 200.00 ยอดรวม 200.00 เลขผู้เสียภาษี 0105560000123",
			Fields: &localai.OCRFields{},
		},
		"incident-form.png#1": {
			Text: "แบบฟอร์มรายงานอุบัติการณ์ความเสี่ยงทางคลินิก RCA ระดับความรุนแรง Level E ต้องรายงานหัวหน้าเวรและทีมคุณภาพภายใน 24 ชั่วโมง",
		},
		"bad-tax-ocr.png#1": {
			Text: "ใบเสร็จค่ายาผู้ป่วยนอก\nเลขประจำตัวผู้เสียภาษี 1100700000009\n1. ค่ายา 100.00\n2. ค่าตรวจ 50.00\nSubtotal 250.00\nTotal 250.00",
		},
		"thai-digit-scan.jpg#1": {
			Text: "ใบแจ้งค่าบริการ สาขา ๑ เลขที่ ๒๕๖๙๐๐๑ ยอดรวม ๑,๕๐๐ บาท",
		},
	}
	rt.knowledgeOCR = func(_ context.Context, filename string, page int, imgBytes []byte) (datafactory.PageOCRResult, error) {
		if ok, reason := datafactory.CheckScanImageQuality(imgBytes); !ok {
			return datafactory.PageOCRResult{}, &datafactory.PageRefusedError{ReasonTH: reason}
		}
		key := fmt.Sprintf("%s#%d", filepath.Base(filename), page)
		if res, ok := ocrTextByFile[key]; ok {
			return res, nil
		}
		return datafactory.PageOCRResult{Text: "ข้อความทดสอบ"}, nil
	}

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	accountant := kbLogin(t, ts, client, "accountant@creamledger.local")
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// Build 10 realistic synthetic hospital documents covering every required format.
	longPolicyPages := make([]string, 8)
	for i := range 6 {
		longPolicyPages[i] = fmt.Sprintf("Hospital PDPA Section %d Standard patient record confidentiality and access audit rules page %d", i+1, i+1)
	}
	longPolicyPages[6] = "Hospital PDPA CCTV Retention Policy Page 7 CCTV camera footage retention period is strictly 90 days before encrypted purge"
	longPolicyPages[7] = "Hospital PDPA Breach Escalation Page 8 Report suspected patient data breach to DPO committee within 72 hours"

	csvTable := "\xef\xbb\xbfรหัสห้อง,ประเภทห้องผู้ป่วยใน,ค่าห้องต่อคืน_บาท,ค่าอาหาร_บาท\nROOM-VIP-9,ห้องพิเศษ VIP Grand Suite,5800,650\nROOM-ICU-2,หออภิบาลผู้ป่วยวิกฤต ICU,9200,0\n"

	generalDocs := map[string][]byte{
		"er-triage-sop.pdf":        makeTextPDFBytes(t, []string{"Emergency Triage ESI Level 1 Critical Resuscitation must see physician within 0 minutes immediately at Bay Red-1"}),
		"sso-claim-guide.pdf":      makeTextPDFBytes(t, []string{"Social Security SSO Dialysis Claim reimbursement ceiling 1500 THB per hemodialysis session max 3 times weekly"}),
		"defibrillator-scan.pdf":   makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 1)}),
		"vaccine-coldchain-2p.pdf": makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 2), makeCrispScanImage(t, true, 3)}),
		"ipd-supply-form.jpg":      makeCrispScanImage(t, true, 4),
		"incident-form.png":        makeCrispScanImage(t, false, 5),
		"ipd-room-tariff.csv":      []byte(csvTable),
		"hr-staff-handbook.docx":   makeDOCXBytes(t, []string{"คู่มือบุคลากรโรงพยาบาลสาธิต", "สิทธิการลาพักร้อนประจำปี พนักงานอายุงานครบ 1 ปี ลาพักร้อนได้ 12 วันทำการ และยื่นล่วงหน้า 7 วันผ่านระบบ HR"}),
		"pdpa-policy-8p.pdf":       makeTextPDFBytes(t, longPolicyPages),
	}
	code, up := knowledgeUploadBytes(t, client, ts, owner, "", generalDocs)
	if code != 200 || up.Added != 9 {
		t.Fatalf("upload 9 general docs: code=%d %+v", code, up)
	}
	// 10th doc: Word file restricted to accountant only.
	finDoc := map[string][]byte{
		"doctor-fee-wht.docx": makeDOCXBytes(t, []string{"FINANCE-ONLY ระเบียบค่าธรรมเนียมแพทย์ DF", "การจ่ายค่าธรรมเนียมแพทย์ DF รอบวันที่ 25 หักภาษี ณ ที่จ่าย ภ.ง.ด.53 อัตรา 3% และต้องกระทบยอดบัญชีทุกสิ้นเดือน"}),
	}
	code, upFin := knowledgeUploadBytes(t, client, ts, owner, "accountant", finDoc)
	if code != 200 || upFin.Added != 1 {
		t.Fatalf("upload accountant docx: code=%d %+v", code, upFin)
	}

	settled := waitKnowledgeSettled(t, client, ts, owner)
	if settled.Status.Documents != 10 {
		t.Fatalf("expected 10 docs, got %d (%+v)", settled.Status.Documents, settled.Status.Files)
	}
	byName := map[string]datafactory.LearnedFile{}
	for _, f := range settled.Status.Files {
		byName[f.Name] = f
		if f.State != "ready" || f.StatusTH != "พร้อมใช้" || f.KindLabel == "" || f.NoteID == "" {
			t.Fatalf("doc %s not cleanly ready: %+v", f.Name, f)
		}
	}
	if byName["doctor-fee-wht.docx"].Role != "accountant" || byName["doctor-fee-wht.docx"].RoleTH != "เฉพาะฝ่ายบัญชีและการเงิน" {
		t.Fatalf("expected accountant role metadata, got %+v", byName["doctor-fee-wht.docx"])
	}

	// Bar D retrieval: 10 questions (1 per doc) -> top 3 match for at least 9/10 (target 10/10) + /kb/ask answer.
	queries := []struct {
		wantName string
		question string
	}{
		{"er-triage-sop.pdf", "Emergency Triage Level 1 physician wait minutes Bay Red-1"},
		{"sso-claim-guide.pdf", "Social Security SSO Dialysis Claim reimbursement ceiling THB"},
		{"defibrillator-scan.pdf", "เครื่องกระตุกหัวใจไฟฟ้า Defibrillator ZOLL ทดสอบกี่จูล"},
		{"vaccine-coldchain-2p.pdf", "ตู้เย็นวัคซีน VAX-02 แจ้งเตือน Alarm อุณหภูมิเกินกี่นาที"},
		{"ipd-supply-form.jpg", "ใบขอเบิกเวชภัณฑ์ด่วน หอผู้ป่วยใน 5A Gauze Sterile กี่กล่อง"},
		{"incident-form.png", "รายงานอุบัติการณ์ความเสี่ยงทางคลินิก Level E ต้องรายงานภายในกี่ชั่วโมง"},
		{"ipd-room-tariff.csv", "ห้องพิเศษ VIP Grand Suite ค่าห้องต่อคืนกี่บาท"},
		{"hr-staff-handbook.docx", "พนักงานโรงพยาบาลลาพักร้อนได้กี่วันทำการ"},
		{"doctor-fee-wht.docx", "ค่าธรรมเนียมแพทย์ DF หักภาษี ภ.ง.ด.53 กี่เปอร์เซ็นต์"},
		{"pdpa-policy-8p.pdf", "CCTV camera footage retention period days PDPA"},
	}
	top3Hits := 0
	for _, q := range queries {
		var sr knowledgeSearchResponse
		if c := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(q.question), &sr); c != 200 {
			t.Fatalf("search %q: %d", q.question, c)
		}
		foundTop3 := false
		wantID := byName[q.wantName].NoteID
		for i := range min(3, len(sr.Hits)) {
			if sr.Hits[i].Kind == "document" && sr.Hits[i].ArticleID == wantID {
				if strings.Contains(sr.Hits[i].Title, q.wantName) {
					t.Errorf("document title repeated filename %q: %+v", q.wantName, sr.Hits[i])
				}
				foundTop3 = true
				break
			}
		}
		if foundTop3 {
			top3Hits++
		} else {
			t.Errorf("query %q did not hit %s in top 3; hits=%+v", q.question, q.wantName, sr.Hits)
		}
		ask := kbAsk(t, ts, client, owner, q.question, "")
		if ask.Refused || !slices.ContainsFunc(ask.Citations, func(ct kbCitation) bool {
			return ct.ArticleID == wantID
		}) {
			t.Errorf("kb/ask for %q (%s) failed: refused=%v cites=%+v", q.wantName, q.question, ask.Refused, ask.Citations)
		}
	}
	if top3Hits < 9 {
		t.Fatalf("Bar D requires >= 9/10 in top 3, got %d/10", top3Hits)
	}

	// Bar D: Duplicate upload does not duplicate the document.
	code, dupUp := knowledgeUploadBytes(t, client, ts, owner, "", map[string][]byte{"ipd-room-tariff-copy.csv": []byte(csvTable)})
	if code != 200 || dupUp.Added != 0 || dupUp.Duplicate != 1 {
		t.Fatalf("duplicate upload: code=%d %+v", code, dupUp)
	}
	settled = waitKnowledgeSettled(t, client, ts, owner)
	if settled.Status.Documents != 10 {
		t.Fatalf("duplicate created extra entry: count=%d", settled.Status.Documents)
	}

	// Bar D: Role restriction — accountant sees doctor-fee-wht.docx; regular member does not.
	finQuery := "ค่าธรรมเนียมแพทย์ DF หักภาษี ภ.ง.ด.53"
	finID := byName["doctor-fee-wht.docx"].NoteID
	var acctSearch, empSearch knowledgeSearchResponse
	knowledgeGet(t, client, ts, accountant, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(finQuery), &acctSearch)
	if !slices.ContainsFunc(acctSearch.Hits, func(h knowledgeHit) bool { return h.ArticleID == finID }) {
		t.Fatalf("accountant should find finance-scoped docx, got %+v", acctSearch.Hits)
	}
	if acctAsk := kbAsk(t, ts, client, accountant, finQuery, ""); acctAsk.Refused {
		t.Fatalf("accountant kb/ask should succeed: %+v", acctAsk)
	}
	knowledgeGet(t, client, ts, employee, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(finQuery), &empSearch)
	if slices.ContainsFunc(empSearch.Hits, func(h knowledgeHit) bool { return h.ArticleID == finID }) {
		t.Fatalf("employee must not find accountant-only docx in search: %+v", empSearch.Hits)
	}
	if empAsk := kbAsk(t, ts, client, employee, finQuery, ""); !empAsk.Refused {
		t.Fatalf("employee kb/ask must refuse accountant-only doc, got %+v", empAsk)
	}
	if c := knowledgeGet(t, client, ts, employee, http.MethodGet, "/api/v2/kb/articles/"+byName["doctor-fee-wht.docx"].NoteID, nil); c != http.StatusNotFound {
		t.Fatalf("employee must not fetch accountant-only article directly, got %d", c)
	}

	// Bar D: Deleting a document removes it from status, search, and /kb/ask.
	delDoc := byName["hr-staff-handbook.docx"]
	if c := knowledgeGet(t, client, ts, owner, http.MethodDelete, "/api/v2/ai/knowledge?id="+url.QueryEscape(delDoc.ID), nil); c != 200 {
		t.Fatalf("delete doc: %d", c)
	}
	var afterDelSearch knowledgeSearchResponse
	knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape("พนักงานโรงพยาบาลลาพักร้อนได้กี่วันทำการ"), &afterDelSearch)
	if slices.ContainsFunc(afterDelSearch.Hits, func(h knowledgeHit) bool { return h.ArticleID == delDoc.ID || h.ArticleID == delDoc.NoteID }) {
		t.Fatalf("deleted doc still in search hits: %+v", afterDelSearch.Hits)
	}
	if afterDelAsk := kbAsk(t, ts, client, owner, "พนักงานโรงพยาบาลลาพักร้อนได้กี่วันทำการ", ""); !afterDelAsk.Refused {
		t.Fatalf("deleted doc still answered kb/ask: %+v", afterDelAsk)
	}

	// Bar D: #945 OCR guards & unreadable scan are flagged with Thai reason and NOT indexed silently.
	badScans := map[string][]byte{
		"unreadable-washout.jpg": makeFaintScanImage(t),
		"bad-tax-ocr.png":        makeCrispScanImage(t, false, 6),
		"thai-digit-scan.jpg":    makeCrispScanImage(t, true, 7),
	}
	code, badUp := knowledgeUploadBytes(t, client, ts, owner, "", badScans)
	if code != 200 || badUp.Added != 3 {
		t.Fatalf("upload bad scans: code=%d %+v", code, badUp)
	}
	badSettled := waitKnowledgeSettled(t, client, ts, owner)
	badMap := map[string]datafactory.LearnedFile{}
	for _, f := range badSettled.Status.Files {
		badMap[f.Name] = f
	}
	for name, wantSub := range map[string]string{
		"unreadable-washout.jpg": "จางหรือเบลอ",
		"bad-tax-ocr.png":        "13 หลัก",
		"thai-digit-scan.jpg":    "ตัวเลขไทย",
	} {
		f, ok := badMap[name]
		if !ok || f.State != "flagged" || f.StatusTH != "ต้องตรวจสอบ" || !strings.Contains(f.ReasonTH, wantSub) {
			t.Fatalf("bad scan %s should be flagged with %q, got %+v", name, wantSub, f)
		}
	}
	// None of the flagged scans may enter search or /kb/ask.
	var badSearch knowledgeSearchResponse
	badQuery := "1100700000009 Subtotal 250.00 ค่ายา 100.00"
	knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(badQuery), &badSearch)
	if slices.ContainsFunc(badSearch.Hits, func(h knowledgeHit) bool {
		return strings.Contains(h.Excerpt, "1100700000009") || strings.Contains(h.Text, "1100700000009") ||
			strings.Contains(h.Title, "ใบเสร็จค่ายาผู้ป่วยนอก") || strings.Contains(h.Title, "bad-tax-ocr")
	}) {
		t.Fatalf("flagged OCR doc leaked into search: %+v", badSearch.Hits)
	}
	if badAsk := kbAsk(t, ts, client, owner, badQuery, ""); !badAsk.Refused {
		t.Fatalf("flagged OCR doc leaked into kb/ask: %+v", badAsk)
	}
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestAIKnowledgeFailureReasonHeaderAndSingleUpload verifies that database failure details stay
// in the server log while rows show a clean Thai message, that the ready header counts only
// indexed documents and surfaces failures, and that uploading one file does not re-read failed rows.
func TestAIKnowledgeFailureReasonHeaderAndSingleUpload(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	var logBuf syncLogBuffer
	prevLog := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevLog) })

	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = nil
	rt.memERP.mu.Unlock()
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)

	rt.dfJobMu.Lock()
	rt.knowledgeUpsertErr = errors.New("ERROR: permission denied for table knowledge_chunks (SQLSTATE 42501)")
	rt.dfJobMu.Unlock()

	code, up := knowledgeUpload(t, client, ts, owner, map[string]string{
		"db-fail.md": "# เอกสารทดสอบ\nเนื้อหาสำหรับทดสอบการบันทึกเข้าคลังความรู้",
	})
	if code != http.StatusOK || up.Added != 1 {
		t.Fatalf("upload db-fail.md: code=%d %+v", code, up)
	}
	failedSt := waitKnowledgeSettled(t, client, ts, owner)
	if failedSt.Status.State != "problem" || failedSt.Status.Problem != "failed" ||
		failedSt.Status.Documents != 0 || failedSt.Status.Failed != 1 || len(failedSt.Status.Files) != 1 {
		t.Fatalf("unexpected failed status header: %+v", failedSt.Status)
	}
	failRow := failedSt.Status.Files[0]
	if failRow.State != "failed" || failRow.StatusTH != "อ่านไม่สำเร็จ" || failRow.ReasonTH == "" {
		t.Fatalf("expected failed Thai row reason, got %+v", failRow)
	}
	for _, rawTok := range []string{"knowledge_chunks", "SQLSTATE", "42501", "ERROR:"} {
		if strings.Contains(failRow.ReasonTH, rawTok) {
			t.Fatalf("raw DB error %q leaked into UI row reason: %q", rawTok, failRow.ReasonTH)
		}
	}
	if !strings.Contains(logBuf.String(), "SQLSTATE 42501") {
		t.Fatalf("expected raw DB error in server log, got %q", logBuf.String())
	}

	// Clearing the DB fault and uploading one new file must index only the new file, leaving db-fail.md failed until Retry.
	rt.dfJobMu.Lock()
	rt.knowledgeUpsertErr = nil
	rt.dfJobMu.Unlock()

	code, up2 := knowledgeUpload(t, client, ts, owner, map[string]string{
		"second-ok.md": "# เอกสารใหม่\nเอกสารใหม่พร้อมใช้งานได้ทันที",
	})
	if code != http.StatusOK || up2.Added != 1 {
		t.Fatalf("upload second-ok.md: code=%d %+v", code, up2)
	}
	afterSecond := waitKnowledgeSettled(t, client, ts, owner)
	if afterSecond.Status.State != "ready" || afterSecond.Status.Documents != 1 || afterSecond.Status.Failed != 1 || len(afterSecond.Status.Files) != 2 {
		t.Fatalf("single upload re-read failed file or miscounted header: %+v", afterSecond.Status)
	}
	byName := map[string]datafactory.LearnedFile{}
	for _, f := range afterSecond.Status.Files {
		byName[f.Name] = f
	}
	if byName["second-ok.md"].State != "ready" || byName["db-fail.md"].State != "failed" {
		t.Fatalf("expected second-ok=ready and db-fail=failed, got %+v", byName)
	}

	// Explicit empty POST (Retry button) retries and recovers the failed file.
	if code := knowledgeGet(t, client, ts, owner, http.MethodPost, "/api/v2/ai/knowledge", nil); code != http.StatusOK {
		t.Fatalf("explicit retry: %d", code)
	}
	afterRetry := waitKnowledgeSettled(t, client, ts, owner)
	if afterRetry.Status.State != "ready" || afterRetry.Status.Documents != 2 || afterRetry.Status.Failed != 0 || len(afterRetry.Status.Files) != 2 {
		t.Fatalf("explicit retry did not recover failed doc: %+v", afterRetry.Status)
	}

	// Existing memory-refusal path: *datafactory.LowMemoryError during OCR queues with Thai waiting status and retries automatically.
	var allowOCR atomic.Bool
	rt.dfJobMu.Lock()
	rt.knowledgeRetryDelay = 80 * time.Millisecond
	rt.knowledgeOCR = func(_ context.Context, _ string, _ int, _ []byte) (datafactory.PageOCRResult, error) {
		if !allowOCR.Load() {
			return datafactory.PageOCRResult{}, &datafactory.LowMemoryError{NeedGB: 14, AvailableGB: 10}
		}
		return datafactory.PageOCRResult{Text: "ใบรายงานตรวจเครื่องกระตุกหัวใจ Bay Red-9 ผ่านมาตรฐาน 200 จูล"}, nil
	}
	rt.dfJobMu.Unlock()

	code, lowUp := knowledgeUploadBytes(t, client, ts, owner, "", map[string][]byte{
		"lowmem-scan.png": makeCrispScanImage(t, false, 9),
	})
	if code != http.StatusOK || lowUp.Added != 1 {
		t.Fatalf("upload lowmem-scan.png: code=%d %+v", code, lowUp)
	}
	waitDeadline := time.Now().Add(5 * time.Second)
	sawWaiting := false
	for !sawWaiting && time.Now().Before(waitDeadline) {
		var cur knowledgeResponse
		knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge", &cur)
		for _, f := range cur.Status.Files {
			if f.Name == "lowmem-scan.png" && f.State == "learning" && f.StatusTH == knowledgeWaitingMemoryStatusTH {
				sawWaiting = true
				break
			}
		}
		if !sawWaiting {
			time.Sleep(25 * time.Millisecond)
		}
	}
	if !sawWaiting {
		t.Fatalf("expected lowmem-scan.png to show Thai waiting-for-memory status %q", knowledgeWaitingMemoryStatusTH)
	}
	allowOCR.Store(true)
	afterMemRetry := waitKnowledgeSettled(t, client, ts, owner)
	if afterMemRetry.Status.State != "ready" || afterMemRetry.Status.Documents != 3 || afterMemRetry.Status.Failed != 0 {
		t.Fatalf("low-memory scan did not recover on scheduled retry: %+v", afterMemRetry.Status)
	}
}

// TestAIKnowledgeActorCredCleanup proves raw access tokens cached in dfActorCreds are deleted
// both when an organisation's learn queue drains and when resolveLiveKnowledgeAdmin fails.
func TestAIKnowledgeActorCredCleanup(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}

	entered1 := make(chan struct{})
	release1 := make(chan struct{})
	entered2 := make(chan struct{})
	release2 := make(chan struct{})
	var enterOnce1, enterOnce2, relOnce1, relOnce2 sync.Once
	release1Fn := func() { relOnce1.Do(func() { close(release1) }) }
	release2Fn := func() { relOnce2.Do(func() { close(release2) }) }
	t.Cleanup(func() {
		release1Fn()
		release2Fn()
	})

	rt.dfJobMu.Lock()
	rt.knowledgeOCR = func(_ context.Context, filename string, _ int, _ []byte) (datafactory.PageOCRResult, error) {
		switch filepath.Base(filename) {
		case "drain-scan.png":
			enterOnce1.Do(func() { close(entered1) })
			<-release1
			return datafactory.PageOCRResult{Text: "ใบตรวจเช็กเครื่องกระตุกหัวใจ ZOLL AED 200 จูล"}, nil
		case "revoke-scan.png":
			enterOnce2.Do(func() { close(entered2) })
			<-release2
			return datafactory.PageOCRResult{Text: "เอกสารหลังเพิกถอนสิทธิ์ไม่ควรถูกจัดทำดัชนี"}, nil
		default:
			return datafactory.PageOCRResult{Text: "ข้อความทดสอบ"}, nil
		}
	}
	rt.dfJobMu.Unlock()

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	ownerKey := knowledgeActorKey(fixtureOrgID, fixtureUserID)

	credCount := func() (int, bool) {
		rt.dfJobMu.Lock()
		defer rt.dfJobMu.Unlock()
		_, exists := rt.dfActorCreds[ownerKey]
		return len(rt.dfActorCreds), exists
	}

	// 1. Queue drain cleanup: cached credential exists while active, then is removed when queue drains.
	code, up1 := knowledgeUploadBytes(t, client, ts, owner, "", map[string][]byte{
		"drain-scan.png": makeCrispScanImage(t, false, 11),
	})
	if code != http.StatusOK || up1.Added != 1 {
		t.Fatalf("upload drain-scan.png: code=%d %+v", code, up1)
	}
	<-entered1
	if n, exists := credCount(); !exists || n != 1 {
		t.Fatalf("expected active dfActorCreds entry during run, got len=%d exists=%v", n, exists)
	}
	release1Fn()
	settled1 := waitKnowledgeSettled(t, client, ts, owner)
	if settled1.Status.Documents != 1 {
		t.Fatalf("expected drain-scan.png ready, got %+v", settled1.Status)
	}
	if n, exists := credCount(); exists || n != 0 {
		t.Fatalf("expected dfActorCreds cleared on queue drain, got len=%d exists=%v", n, exists)
	}
	// Polling GET after drain must not re-populate dfActorCreds.
	var afterGet knowledgeResponse
	if code := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge", &afterGet); code != http.StatusOK {
		t.Fatalf("get after drain: %d", code)
	}
	if n, exists := credCount(); exists || n != 0 {
		t.Fatalf("GET after drain unexpectedly repopulated dfActorCreds: len=%d exists=%v", n, exists)
	}

	// 2. Auth failure cleanup: resolveLiveKnowledgeAdmin deletes the entry immediately before queue drain.
	code, up2 := knowledgeUploadBytes(t, client, ts, owner, "", map[string][]byte{
		"revoke-scan.png": makeCrispScanImage(t, false, 12),
	})
	if code != http.StatusOK || up2.Added != 1 {
		t.Fatalf("upload revoke-scan.png: code=%d %+v", code, up2)
	}
	<-entered2
	if n, exists := credCount(); !exists || n != 1 {
		t.Fatalf("expected active dfActorCreds entry for revoke-scan.png, got len=%d exists=%v", n, exists)
	}
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/logout", nil, owner)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		t.Fatalf("logout failed: %d", res.StatusCode)
	}
	if _, _, _, ok := rt.resolveLiveKnowledgeAdmin(t.Context(), fixtureOrgID, fixtureUserID); ok {
		t.Fatal("expected resolveLiveKnowledgeAdmin to fail after logout")
	}
	if n, exists := credCount(); exists || n != 0 {
		t.Fatalf("expected dfActorCreds deleted immediately on resolveLiveKnowledgeAdmin failure, got len=%d exists=%v", n, exists)
	}
	release2Fn()
	rt.dfJobWG.Wait()
	if n, exists := credCount(); exists || n != 0 {
		t.Fatalf("expected dfActorCreds to remain empty after aborted job finishes, got len=%d exists=%v", n, exists)
	}
}

// A failed page must not expose the rest of a partially checked document.
func TestAIKnowledgeCancelledReviewHoldsAllPages(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	var logBuf syncLogBuffer
	prevLog := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevLog) })

	var page1Calls atomic.Int32
	rt.dfJobMu.Lock()
	rt.knowledgeOCR = func(ctx context.Context, _ string, page int, _ []byte) (datafactory.PageOCRResult, error) {
		if page == 1 {
			page1Calls.Add(1)
			callCtx, cancel := context.WithCancelCause(ctx)
			cancel(fmt.Errorf("Post %q: %w", "http://127.0.0.1:51234/v1/chat/completions", context.Canceled))
			return datafactory.PageOCRResult{}, context.Cause(callCtx)
		}
		return datafactory.PageOCRResult{Text: "บันทึกการตรวจล้างมือของบุคลากร หน้า 2 หอผู้ป่วยใน 7B ต้องตรวจทุก 4 ชั่วโมง ใช้แอลกอฮอล์เจล 70% รหัสแบบฟอร์ม HAND-77"}, nil
	}
	rt.dfJobMu.Unlock()

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	// The admin opens the library before uploading. Finish startup recovery first.
	var initial knowledgeResponse
	if code := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge", &initial); code != 200 {
		t.Fatalf("open library: %d", code)
	}
	pdf := makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 21), makeCrispScanImage(t, true, 22)})
	if code, up := knowledgeUploadBytes(t, client, ts, owner, "", map[string][]byte{"handwash-2p.pdf": pdf}); code != http.StatusOK || up.Added != 1 {
		t.Fatalf("upload handwash-2p.pdf: code=%d %+v", code, up)
	}
	settled := waitKnowledgeSettled(t, client, ts, owner)
	if len(settled.Status.Files) != 1 || settled.Status.Documents != 0 {
		t.Fatalf("a partial document became visible: %+v", settled.Status)
	}
	f := settled.Status.Files[0]
	if f.State != "failed" || f.NoteID != "" || strings.Contains(f.ReasonTH, "127.0.0.1") || strings.Contains(f.ReasonTH, "context canceled") {
		t.Fatalf("uncleared or disclosing row: %+v", f)
	}
	if n := page1Calls.Load(); n != 2 {
		t.Fatalf("cancelled page 1 should be tried twice, got %d", n)
	}
	var sr knowledgeSearchResponse
	if c := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape("ล้างมือ หอผู้ป่วยใน 7B HAND-77"), &sr); c != http.StatusOK {
		t.Fatalf("search: %d", c)
	}
	if slices.ContainsFunc(sr.Hits, func(h knowledgeHit) bool { return h.Kind == "document" }) {
		t.Fatalf("unverified page became searchable: %+v", sr.Hits)
	}
	logs := logBuf.String()
	for _, want := range []string{
		"OCR handwash-2p.pdf page 1 was cancelled, retrying once",
		`OCR handwash-2p.pdf page 1 failed: Post "http://127.0.0.1:51234/v1/chat/completions": context canceled (run context cause: <nil>)`,
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log is missing %q:\n%s", want, logs)
		}
	}
}

// A page a gate refuses flags the whole document: page 1 read fine, yet none of it is indexed.
func TestAIKnowledgeRefusedPageFlagsWholeDocument(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	rt.dfJobMu.Lock()
	rt.knowledgeOCR = func(_ context.Context, _ string, page int, _ []byte) (datafactory.PageOCRResult, error) {
		if page == 2 {
			return datafactory.PageOCRResult{}, &datafactory.PageRefusedError{ReasonTH: "พบข้อความเสี่ยงด้านความปลอดภัยในเอกสารสแกน"}
		}
		return datafactory.PageOCRResult{Text: "ตารางเวรพยาบาลหอผู้ป่วยใน 9C เปลี่ยนเวรทุก 8 ชั่วโมง หัวหน้าเวรตรวจรายชื่อก่อนรับเวร รหัสตาราง WARD-9C"}, nil
	}
	rt.dfJobMu.Unlock()

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	pdf := makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 23), makeCrispScanImage(t, true, 24)})
	if code, up := knowledgeUploadBytes(t, client, ts, owner, "", map[string][]byte{"ward-roster-2p.pdf": pdf}); code != http.StatusOK || up.Added != 1 {
		t.Fatalf("upload ward-roster-2p.pdf: code=%d %+v", code, up)
	}
	settled := waitKnowledgeSettled(t, client, ts, owner)
	if len(settled.Status.Files) != 1 || settled.Status.Documents != 0 {
		t.Fatalf("expected one row and no learned document, got %+v", settled.Status)
	}
	f := settled.Status.Files[0]
	if f.State != "flagged" || f.StatusTH != "ต้องตรวจสอบ" || f.NoteID != "" || f.ReasonTH != "หน้า 2: พบข้อความเสี่ยงด้านความปลอดภัยในเอกสารสแกน" {
		t.Fatalf("a refused page must flag the whole document, got %+v", f)
	}
	var sr knowledgeSearchResponse
	if c := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape("ตารางเวรพยาบาล หอผู้ป่วยใน 9C WARD-9C"), &sr); c != http.StatusOK {
		t.Fatalf("search: %d", c)
	}
	if slices.ContainsFunc(sr.Hits, func(h knowledgeHit) bool {
		return strings.Contains(h.Excerpt, "WARD-9C") || strings.Contains(h.Text, "WARD-9C") ||
			strings.Contains(h.Title, "ตารางเวรพยาบาล") || strings.Contains(h.Title, "ward-roster-2p")
	}) {
		t.Fatalf("page 1 of a refused document entered the index: %+v", sr.Hits)
	}
}

// A page that fails because the run itself stopped is not retried, and the log names who stopped it.
func TestLearnPageOCRLogsRunCause(t *testing.T) {
	var logBuf syncLogBuffer
	prevLog := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevLog) })
	runCtx, stop := context.WithCancelCause(t.Context())
	stop(errors.New("knowledge learn cancelled by cancelDataFactoryJobs"))
	calls := 0
	_, err := learnPageOCR(func(ctx context.Context, _ string, _ int, _ []byte) (datafactory.PageOCRResult, error) {
		calls++
		return datafactory.PageOCRResult{}, ctx.Err()
	})(runCtx, "/store/scan.pdf", 3, nil)
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("stopped run: err=%v calls=%d, want context.Canceled and no retry", err, calls)
	}
	if want := "OCR scan.pdf page 3 failed: context canceled (run context cause: knowledge learn cancelled by cancelDataFactoryJobs)"; !strings.Contains(logBuf.String(), want) {
		t.Fatalf("log does not name the canceller, want %q:\n%s", want, logBuf.String())
	}
}

func TestTwoPageScanNoteTitleAndBody(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	rt.dfJobMu.Lock()
	rt.knowledgeOCR = func(_ context.Context, _ string, page int, _ []byte) (datafactory.PageOCRResult, error) {
		if page == 1 {
			return datafactory.PageOCRResult{Text: "บันทึกควบคุมอุณหภูมิตู้เย็นวัคซีนและยาความเสี่ยงสูง (หน้า 1/2)\nจุดติดตั้ง: ห้องจ่ายยาผู้ป่วยนอก"}, nil
		}
		return datafactory.PageOCRResult{Text: "แนวทางปฏิบัติเมื่อไฟฟ้าดับ (หน้า 2/2)\nแจ้งทีมวิศวกรรมอาคารภายใน 15 นาที รหัส COLD-2P"}, nil
	}
	rt.dfJobMu.Unlock()

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	pdf := makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 31), makeCrispScanImage(t, true, 32)})
	if code, up := knowledgeUploadBytes(t, client, ts, owner, "", map[string][]byte{"04-pharmacy-coldchain-scan-2p.pdf": pdf}); code != http.StatusOK || up.Added != 1 {
		t.Fatalf("upload 2p scan: code=%d %+v", code, up)
	}
	settled := waitKnowledgeSettled(t, client, ts, owner)
	if len(settled.Status.Files) != 1 || settled.Status.Documents != 1 || settled.Status.Files[0].NoteID == "" {
		t.Fatalf("expected settled note for 2p scan, got %+v", settled.Status)
	}
	noteID := settled.Status.Files[0].NoteID
	var art struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if c := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/kb/articles/"+noteID, &art); c != http.StatusOK {
		t.Fatalf("get note article %s: %d", noteID, c)
	}
	wantTitle := "บันทึกควบคุมอุณหภูมิตู้เย็นวัคซีนและยาความเสี่ยงสูง"
	if art.Title != wantTitle {
		t.Fatalf("2-page scan note title = %q, want %q", art.Title, wantTitle)
	}
	if strings.Contains(art.Body, "04-pharmacy-coldchain-scan-2p") {
		t.Fatalf("2-page scan note body repeated filename: %q", art.Body)
	}
	if !strings.Contains(art.Body, "จุดติดตั้ง: ห้องจ่ายยาผู้ป่วยนอก") || !strings.Contains(art.Body, "แจ้งทีมวิศวกรรมอาคารภายใน 15 นาที") {
		t.Fatalf("2-page scan note body missing page text: %q", art.Body)
	}
}
