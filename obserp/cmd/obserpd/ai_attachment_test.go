package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/google/uuid"
)

type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A text PDF's own text (read in the browser) is scanned with no model, saved, and reaches the chat as
// untrusted OCR data. Refused attachments answer with a Thai sentence; the code goes to the server log.
func TestAttachmentTextPDFAndThaiRefusals(t *testing.T) {
	env := testEnv()
	var mu sync.Mutex
	var prompts []string
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			mu.Lock()
			for i := range req.Messages {
				prompts = append(prompts, req.text(i))
			}
			mu.Unlock()
			writeOpenAIReply(w, req.Stream, "สรุปแล้ว")
		default:
			http.NotFound(w, r)
		}
	}))
	defer model.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = model.URL
	logs := &lockedLog{}
	prev := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	rt, server := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 10 * time.Second}
	owner := loginFixtureDaemon(t, server, client)
	post := func(path string, body map[string]any, want int) map[string]any {
		t.Helper()
		res := doSameOriginReq(t, client, "POST", server.URL, path, body, owner)
		raw := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s: HTTP %d, want %d: %.300s", path, res.StatusCode, want, raw)
		}
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return out
	}

	const pdfText = "ร้านมะลิ\nเลขประจำตัวผู้เสียภาษี 0105551234567\nวันที่ 2026-12-04\nเลขที่ RC-2001\nรวมทั้งสิ้น 1,250.00 บาท"
	scan := post("/api/v2/ai/ocr/scan", map[string]any{"text": pdfText, "filename": "tax-invoice.pdf", "mode": "accounting"}, 200)
	fields, _ := scan["fields"].(map[string]any)
	if scan["engine"] != "pdf_text" || scan["raw_text"] != pdfText || scan["raster_sha256"] != "" || fields["vendor"] != "ร้านมะลิ" ||
		fields["totalSatang"] != float64(125000) || fields["taxId"] != "0105551234567" || fields["date"] != "2026-12-04" || fields["documentNumber"] != "RC-2001" {
		t.Fatalf("text PDF scan: %+v", scan)
	}
	id, _ := scan["id"].(string)
	res := doSameOriginReq(t, client, "GET", server.URL, "/api/v2/ai/ocr/history", nil, owner)
	if history := string(readAllClose(t, res)); !strings.Contains(history, id) {
		t.Fatalf("text PDF scan not saved: %s", history)
	}

	post("/api/v2/ai/chat", map[string]any{"message": "สรุปเอกสารนี้", "ocr_context_id": id, "use_tools": false}, 200)
	mu.Lock()
	all := strings.Join(prompts, "\n")
	mu.Unlock()
	if _, ocr, ok := strings.Cut(all, "<untrusted_ocr_data>"); !ok || !strings.Contains(ocr, "เลขประจำตัวผู้เสียภาษี 0105551234567") {
		t.Fatalf("the chat did not get the PDF text as untrusted OCR data: %.600s", all)
	}
	// A new scan without an operating site cannot be attached by ID in a branch.
	res = doSameOriginReq(t, client, "PUT", server.URL, "/api/v2/workspace/branches/current", map[string]any{"site_code": "00001"}, owner)
	if raw := readAllClose(t, res); res.StatusCode != 200 {
		t.Fatalf("select site: HTTP %d: %s", res.StatusCode, raw)
	}
	attach := func(scanID string) string {
		t.Helper()
		mu.Lock()
		prompts = nil
		mu.Unlock()
		post("/api/v2/ai/chat", map[string]any{"scope": "erp", "use_rag": true, "message": "สรุปเอกสารนี้", "ocr_context_id": scanID, "use_tools": false}, 200)
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(prompts, "\n")
	}
	if strings.Contains(attach(id), "RC-2001") {
		t.Fatal("the unselected scan reached a selected branch")
	}
	// An existing unclassified scan remains available by explicit ID to its owner.
	legacy := uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"], erpwire.Row{
		"id": legacy, "org_id": fixtureOrgID, "user_id": fixtureUserID, "result": map[string]any{"raw_text": "LegacyOfficeReceipt"},
	})
	rt.memERP.mu.Unlock()
	if !strings.Contains(attach(legacy), "LegacyOfficeReceipt") {
		t.Fatal("explicit attachment of a legacy scan was lost")
	}
	siteScan := post("/api/v2/ai/ocr/scan", map[string]any{"text": strings.ReplaceAll(pdfText, "RC-2001", "RC-2002"), "filename": "site.pdf"}, 200)
	siteID := stringValue(siteScan["id"])
	all = attach(siteID)
	if _, ocr, ok := strings.Cut(all, "<untrusted_ocr_data>"); !ok || !strings.Contains(ocr, "RC-2002") || !strings.Contains(ocr, "ร้านมะลิ") || !strings.Contains(ocr, "2026-12-04") || !strings.Contains(ocr, "1,250.00") {
		t.Fatalf("with a site selected the chat did not get the PDF text: %.600s", all)
	}
	res = doSameOriginReq(t, client, "PUT", server.URL, "/api/v2/workspace/branches/current", map[string]any{"site_code": nil}, owner)
	if raw := readAllClose(t, res); res.StatusCode != 200 {
		t.Fatalf("clear site: HTTP %d: %s", res.StatusCode, raw)
	}
	if strings.Contains(attach(siteID), "RC-2002") {
		t.Fatal("a site scan reached a chat without a selected branch")
	}

	// A three-page PDF: the marker lines stay in the saved text, the fields say their page, the VAT
	// check still flags, and the chat is told how to name a page.
	multi := post("/api/v2/ai/ocr/scan", map[string]any{"text": threePageText, "filename": "three-pages.pdf", "mode": "accounting"}, 200)
	fields, _ = multi["fields"].(map[string]any)
	pages, _ := multi["field_pages"].(map[string]any)
	flags, _ := multi["field_flags"].(map[string]any)
	if multi["raw_text"] != threePageText || fields["vendor"] != "ร้านมะลิ" || pages["totalSatang"] != float64(3) ||
		pages["documentNumber"] != float64(2) || pages["taxId"] != float64(1) || flags["vatSatang"] != localai.ReasonVATRate {
		t.Fatalf("three-page PDF scan: %+v", multi)
	}
	mu.Lock()
	prompts = nil
	mu.Unlock()
	post("/api/v2/ai/chat", map[string]any{"message": "ยอดรวมอยู่หน้าไหน", "ocr_context_id": multi["id"], "use_tools": false}, 200)
	mu.Lock()
	all = strings.Join(prompts, "\n")
	mu.Unlock()
	if !strings.Contains(all, `name its page as "หน้า n"`) || !strings.Contains(all, "--- หน้า 3 ---") {
		t.Fatalf("the chat was not told about page markers: %.600s", all)
	}

	pdfBytes := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7\n1 0 obj << >> endobj\n%%EOF"))
	for _, tc := range []struct {
		path string
		body map[string]any
		code string
		cap  string
	}{
		{"/api/v2/ai/chat", map[string]any{"message": "อ่านไฟล์นี้", "image_base64": "data:application/pdf;base64," + pdfBytes}, "invalid_raster_attachment", "2,400"},
		{"/api/v2/ai/ocr/scan", map[string]any{"image_base64": pdfBytes, "mode": "accounting"}, "invalid_raster", "2,400"},
		{"/api/v2/ai/ocr/scan", map[string]any{"text": strings.Repeat("ก", pdfTextMaxRunes+1), "mode": "general"}, "pdf_text_too_long", "30,000"},
		{"/api/v2/ai/ocr/scan", map[string]any{"mode": "accounting"}, "image_required", "2,400"},
		{"/api/v2/ai/ocr/scan", map[string]any{"image_base64": "not*base64", "mode": "accounting"}, "invalid_base64_image", "2,400"},
		{"/api/v2/ai/ocr/scan", map[string]any{"image_base64": strings.Repeat("A", 6<<20), "mode": "accounting"}, "invalid_ocr_payload", "3 MB"}, // AU3: over the 5 MB body cap
	} {
		got := post(tc.path, tc.body, 400)
		msg, _ := got["message"].(string)
		if got["error"] != tc.code || !strings.Contains(msg, tc.cap) || !strings.Contains(msg, "แนบ") || strings.ContainsAny(msg, "_abcdefghijklmnopqrstuvwxyz") {
			t.Fatalf("%s %s: want a Thai sentence with %s, got %+v", tc.path, tc.code, tc.cap, got)
		}
		if !strings.Contains(logs.String(), "attachment refused: "+tc.code) {
			t.Fatalf("%s not in the server log: %s", tc.code, logs.String())
		}
	}
	post("/api/v2/ai/ocr/scan", map[string]any{"text": pdfText, "image_base64": pdfBytes}, 400)
}
