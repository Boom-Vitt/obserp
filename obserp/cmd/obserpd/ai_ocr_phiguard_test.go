package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

// OCR text with patient data is refused before it is returned, parsed or saved.
// A tax invoice with a GS1 Thailand barcode and a juristic tax ID still reads.
func TestOCRRefusesPatientDataButReadsInvoices(t *testing.T) {
	env := testEnv()
	if runtime.GOOS == "windows" {
		t.Skip("stub tesseract is a shell script")
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer mock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL

	binDir := t.TempDir()
	page := filepath.Join(binDir, "page.txt")
	writeTesseractStub(t, filepath.Join(binDir, "tesseract"),
		"#!/bin/sh\nif [ \"$1\" = \"--list-langs\" ]; then printf 'List of available languages (2):\\ntha\\neng\\n'; exit 0; fi\ncat >/dev/null\ncat '"+page+"'\n")
	t.Setenv("PATH", binDir+":/usr/bin:/bin")

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	scan := func(text string) (int, string) {
		if err := os.WriteFile(page, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
			"image_base64": makeValidPNGDataURL(32, 32),
			"model":        "tesseract",
			"mode":         "general",
			"save_history": false,
		}, cookie)
		return res.StatusCode, string(readAllClose(t, res))
	}

	invoice := "ใบกำกับภาษี เลขประจำตัวผู้เสียภาษี 0105559012342 สำนักงานใหญ่\nบาร์โค้ด 8850990000069 ยาพาราเซตามอล 500 มก. 2 กล่อง 120.00 บาท\n"
	if code, body := scan(invoice); code != http.StatusOK || !strings.Contains(body, "8850990000069") || !strings.Contains(body, "0105559012342") {
		t.Fatalf("invoice scan = %d %s", code, body)
	}
	// D3 (F23): the file name is stored with the result and in memory, so it passes the gate before any model.
	if err := os.WriteFile(page, []byte(invoice), 0o644); err != nil {
		t.Fatal(err)
	}
	named := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32), "model": "tesseract", "mode": "general",
		"save_history": true, "filename": "HN 651187 ใบเสร็จ.png",
	}, cookie)
	if body := string(readAllClose(t, named)); named.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "patient_data_blocked") || strings.Contains(body, "651187") {
		t.Fatalf("scan with a patient file name = %d %s", named.StatusCode, body)
	}
	for _, receipt := range []struct{ text, keep string }{
		{"ใบเสร็จรับเงิน ร้านป้าแดง (บุคคลธรรมดา)\nเลขประจำตัวผู้เสียภาษี 3109900123453\nข้าวสาร 1 ถุง 250.00 บาท\n", "3109900123453"},
		{"Receipt  ACME Co., Ltd.\nTax ID: 0105559012342\nPrinter paper 2 reams 360.00 THB\n", "0105559012342"},
		{"ใบสั่งซื้อ AN-2024001\nPO No. A.N. 5531\nAN 2024 report binding 90.00 บาท\n", "AN-2024001"},
	} {
		if code, body := scan(receipt.text); code != http.StatusOK || !strings.Contains(body, receipt.keep) {
			t.Fatalf("receipt scan = %d, want 200 with its number kept", code)
		}
	}
	if code, body := scan("ใบรับรองแพทย์\nผู้ป่วย นายสมชาย ใจดี HN 65-12345\n"); code != http.StatusUnprocessableEntity ||
		!strings.Contains(body, `"patient_data_blocked"`) || strings.Contains(body, "สมชาย") || strings.Contains(body, "65-12345") {
		t.Fatalf("patient scan = %d %s", code, body)
	}
}

// A chat reply to a photo can read the photo's text back. An ID or HN in it is blanked
// and the rest of the answer arrives and is saved; the reply is never refused whole.
func TestChatImageReplyBlanksIDsAndAnswers(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var mu sync.Mutex
	reply := ""
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			mu.Lock()
			text := reply
			mu.Unlock()
			if !req.Stream {
				text = "ใบเสร็จร้านมะลิ" // the photo check missed the number the answer then reads
			}
			writeOpenAIReply(w, req.Stream, text)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	var conv struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	created := readAllClose(t, doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations", map[string]string{"title": "photo"}, cookie))
	if err := json.Unmarshal(created, &conv); err != nil || conv.Item.ID == "" {
		t.Fatalf("create conversation: %s (%v)", created, err)
	}
	ask := func(modelReply string) (stream, saved string) {
		mu.Lock()
		reply = modelReply
		mu.Unlock()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"conversation_id": conv.Item.ID, "model": "qwen3.5:9b-q4_K_M", "scope": "general",
			"message": "อ่านป้ายนี้ให้หน่อย", "image_base64": makeValidPNGDataURL(32, 32),
		}, cookie)
		stream = string(readAllClose(t, res))
		return stream, string(readAllClose(t, doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/conversations", nil, cookie)))
	}

	stream, saved := ask("ใบเสร็จร้านมะลิ ลูกค้า 1101700230708 HN 12345 ยอด 128.50 บาท")
	for _, leak := range []string{"1101700230708", "12345 ", "patient_data_blocked"} {
		if strings.Contains(stream, leak) || strings.Contains(saved, leak) {
			t.Fatalf("photo reply leaked or was refused:\n%s\nconversations: %s", stream, saved)
		}
	}
	if !strings.Contains(stream, "ร้านมะลิ") || !strings.Contains(stream, "128.50") || !strings.Contains(saved, "ร้านมะลิ") {
		t.Fatalf("photo reply lost:\n%s\nconversations: %s", stream, saved)
	}
}

func TestStoredOCRRowsWithPatientDataAreHeldOnRead(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	held := erpwire.Row{"id": uuid.NewString(), "org_id": fixtureOrgID, "user_id": fixtureUserID,
		"result": json.RawMessage(`{"filename":"old.jpg","raw_text":"ผู้ป่วย HN 6612345/67 ตรวจเลือด"}`)}
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"], held,
		erpwire.Row{"id": uuid.NewString(), "org_id": fixtureOrgID, "user_id": fixtureUserID,
			"result": json.RawMessage(`{"filename":"shop.jpg","raw_text":"ใบเสร็จร้านมะลิ ยอด 128.50 บาท"}`)})
	rt.memERP.mu.Unlock()

	body := string(readAllClose(t, doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/ocr/history", nil, cookie)))
	if strings.Contains(body, "6612345") || !strings.Contains(body, "ร้านมะลิ") || !strings.Contains(body, `"held":1`) {
		t.Fatal("history must drop the held scan, keep the receipt and report the count")
	}
	if title, text := ocrRowSearchSummary(held); title != "" || text != "" {
		t.Fatal("held scan must give no RAG, FTS or chat-context text")
	}
}

// Review-1068 H1: a chat PDF that carries a patient identifier, a text PDF or a one-page scan,
// is held at the scan: its text never reaches the chat model, a reply, the history or a log line,
// and the member reads why in Thai. A reply to any turn with an attached document (an image or
// an ocr_context_id) still blanks an identifier the scan gate missed, on screen and in history.
func TestPatientPDFIsHeldAndDocTurnRepliesAreBlanked(t *testing.T) {
	env := testEnv()
	if runtime.GOOS == "windows" {
		t.Skip("stub tesseract is a shell script")
	}
	var mu sync.Mutex
	var prompts []string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			mu.Lock()
			for i := range req.Messages {
				prompts = append(prompts, req.text(i))
			}
			mu.Unlock()
			writeOpenAIReply(w, req.Stream, "ใบเสร็จร้านมะลิ ลูกค้า 1101700230708 HN 12345 ยอด 128.50 บาท")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL
	const patient = "ใบรับรองแพทย์\nผู้ป่วย นายสมชาย ใจดี HN 65-12345\n"
	binDir := t.TempDir()
	page := filepath.Join(binDir, "page.txt")
	if err := os.WriteFile(page, []byte(patient), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTesseractStub(t, filepath.Join(binDir, "tesseract"),
		"#!/bin/sh\nif [ \"$1\" = \"--list-langs\" ]; then printf 'List of available languages (2):\\ntha\\neng\\n'; exit 0; fi\ncat >/dev/null\ncat '"+page+"'\n")
	t.Setenv("PATH", binDir+":/usr/bin:/bin")
	logs := &lockedLog{}
	prev := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	post := func(path string, body any) (int, string) {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, path, body, cookie)
		return res.StatusCode, string(readAllClose(t, res))
	}
	get := func(path string) string {
		return string(readAllClose(t, doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, cookie)))
	}
	var conv struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	if _, created := post("/api/v2/ai/conversations", map[string]string{"title": "pdf"}); json.Unmarshal([]byte(created), &conv) != nil || conv.Item.ID == "" {
		t.Fatalf("create conversation: %s", created)
	}
	chat := func(ocrID string) string {
		code, stream := post("/api/v2/ai/chat", map[string]any{"conversation_id": conv.Item.ID, "model": "qwen3.5:9b-q4_K_M",
			"message": "สรุปเอกสารนี้", "ocr_context_id": ocrID, "use_tools": false})
		if code != http.StatusOK {
			t.Fatalf("chat = %d %s", code, stream)
		}
		return stream
	}

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"a text PDF", map[string]any{"text": patient, "filename": "cert.pdf", "mode": "accounting"}},
		{"a one-page scanned PDF", map[string]any{"image_base64": makeValidPNGDataURL(32, 32), "model": "tesseract", "filename": "cert.pdf", "mode": "accounting"}},
	} {
		code, body := post("/api/v2/ai/ocr/scan", tc.body)
		var got map[string]string
		_ = json.Unmarshal([]byte(body), &got)
		if code != http.StatusUnprocessableEntity || got["error"] != "patient_data_blocked" || got["message"] != patientDataHeldTH ||
			strings.Contains(body, "สมชาย") || strings.Contains(body, "65-12345") {
			t.Fatalf("%s with a patient ID = %d %s", tc.name, code, body)
		}
	}
	// A patient row saved before the gate, sent as the chat's document, gives the model nothing.
	old := uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"], erpwire.Row{"id": old, "org_id": fixtureOrgID,
		"user_id": fixtureUserID, "result": json.RawMessage(`{"filename":"cert.pdf","raw_text":"ผู้ป่วย นายสมชาย ใจดี HN 65-12345"}`)})
	rt.memERP.mu.Unlock()
	chat(old)

	// The scan gate misses nothing here, so the model is made to read an ID back from a clean receipt.
	code, body := post("/api/v2/ai/ocr/scan", map[string]any{"text": "ใบเสร็จร้านมะลิ\nวันที่ 2026-12-04\nรวมทั้งสิ้น 128.50 บาท", "filename": "shop.pdf", "mode": "accounting"})
	var scan struct {
		ID string `json:"id"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &scan) != nil || scan.ID == "" {
		t.Fatalf("receipt scan = %d %s", code, body)
	}
	stream := chat(scan.ID)
	saved := get("/api/v2/ai/conversations")
	for _, leak := range []string{"1101700230708", "12345 ", "patient_data_blocked"} {
		if strings.Contains(stream, leak) || strings.Contains(saved, leak) {
			t.Fatalf("a reply to an attached PDF leaked %q:\n%s\nconversations: %s", leak, stream, saved)
		}
	}
	if !strings.Contains(stream, "128.50") || !strings.Contains(saved, "ร้านมะลิ") {
		t.Fatalf("the reply to an attached PDF was lost:\n%s\nconversations: %s", stream, saved)
	}

	mu.Lock()
	all := strings.Join(prompts, "\n")
	mu.Unlock()
	if !strings.Contains(all, "[ปกปิด]") || !strings.Contains(all, "128.50") {
		t.Fatalf("the model was not told to blank identifiers in an attached document: %.600s", all)
	}
	for _, where := range []string{all, saved, get("/api/v2/ai/ocr/history"), logs.String()} {
		if strings.Contains(where, "สมชาย") || strings.Contains(where, "65-12345") {
			t.Fatalf("held patient text escaped: %.600s", where)
		}
	}
}

// D3 (F23): on MLX the transcription went to the extractor model before the patient-data gate saw it.
func TestMLXExtractionWaitsForThePatientGate(t *testing.T) {
	if !mlxShouldExtract("accounting", "ใบกำกับภาษี เลขที่ INV-001 ยอด 1,070.00 บาท") {
		t.Fatal("an invoice transcription must still be extracted")
	}
	for _, text := range []string{"ใบรับรองแพทย์\nผู้ป่วย นายสมชาย ใจดี HN 65-12345", "ค่ายา HN 651187 ยอด 300 บาท"} {
		if mlxShouldExtract("accounting", text) {
			t.Fatalf("patient transcription sent to the extractor: %q", text)
		}
	}
	if mlxShouldExtract("general", "ใบกำกับภาษี") {
		t.Fatal("general mode never extracts")
	}
}
