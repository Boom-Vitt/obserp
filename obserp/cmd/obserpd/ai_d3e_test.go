package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// D3e: a sole proprietor's tax ID is their citizen number. Printed under its tax label it reads in
// every mode, as it does in general, and the saved scan stays in history; a bare one is still refused.
func TestOCRLabelledSoleProprietorTaxIDReadsInEveryMode(t *testing.T) {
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
	scan := func(text, mode, name string) (int, map[string]any) {
		if err := os.WriteFile(page, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
			"image_base64": makeValidPNGDataURL(32, 32), "model": "tesseract", "mode": mode,
			"save_history": true, "filename": name,
		}, cookie)
		var out map[string]any
		_ = json.Unmarshal(readAllClose(t, res), &out)
		return res.StatusCode, out
	}
	receipt := "ใบเสร็จรับเงิน ร้านป้าแดง (บุคคลธรรมดา)\nเลขประจำตัวผู้เสียภาษี 3109900123453\nเลขที่ RC-77\nรวมทั้งสิ้น 250.00 บาท\n"
	for _, mode := range []string{"payment_slip", "accounting"} {
		name := "papadaeng-" + mode + ".png"
		code, out := scan(receipt, mode, name)
		fields, _ := out["fields"].(map[string]any)
		if code != http.StatusOK || fields["taxId"] != "3109900123453" || out["id"] == "" || out["save_error"] != nil {
			t.Fatalf("%s: sole proprietor receipt = %d %v", mode, code, out)
		}
		hist := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/ocr/history", nil, cookie)
		if body := string(readAllClose(t, hist)); !strings.Contains(body, name) {
			t.Fatalf("%s: the saved receipt is missing from history: %s", mode, body)
		}
	}
	// Only "taxId" proven under the label reads as a tax ID (D3i); the same number elsewhere is a citizen ID.
	for name, text := range map[string]string{
		"no tax label":               "ใบเสร็จรับเงิน ร้านป้าแดง\n3109900123453\nรวมทั้งสิ้น 250.00 บาท\n",
		"proven ID in another field": "ใบเสร็จรับเงิน ร้านป้าแดง (บุคคลธรรมดา)\nเลขประจำตัวผู้เสียภาษี 3109900123453\nเลขที่ 3109900123453\nรวมทั้งสิ้น 250.00 บาท\n",
	} {
		if code, out := scan(text, "payment_slip", "held.png"); code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d %v", name, code, out)
		}
	}
}
