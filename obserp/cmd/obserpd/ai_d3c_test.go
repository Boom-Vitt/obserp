package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// D3c: the gate reads "XHN 651187" as an invoice code, but the extractor can hand back
// "HN 651187" as the vendor. Extracted fields pass the gate before they are returned or saved.
func TestOCRExtractedFieldsPassThePatientGate(t *testing.T) {
	env := testEnv()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "SuraponOCR/typhoon-ocr2-0.8b:latest", "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			if req.ResponseFormat != nil {
				writeOpenAIReply(w, req.Stream, `{"vendor":"HN 651187","date":null,"documentNumber":null,"description":null,"subtotal":null,"vat":null,"total":"120.00"}`)
				return
			}
			writeOpenAIReply(w, req.Stream, "XHN 651187 ใบเสร็จ\nTotal: 120.00 THB")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32), "filename": "doc.png",
		"mode": "payment_slip", "model": "SuraponOCR/typhoon-ocr2-0.8b:latest", "save_history": true,
	}, cookie)
	body := string(readAllClose(t, res))
	if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "patient_data_blocked") || strings.Contains(body, "651187") {
		t.Fatalf("scan with a patient vendor = %d %s", res.StatusCode, body)
	}
	hist := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/ocr/history", nil, cookie)
	if h := string(readAllClose(t, hist)); strings.Contains(h, "651187") {
		t.Fatalf("history kept the patient vendor: %s", h)
	}
}
