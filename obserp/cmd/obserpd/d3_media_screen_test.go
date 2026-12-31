package main

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

// D3 row 33: the daemon gives the Data Factory its local OCR, so a pasted image is read
// and screened before its bytes are kept.
func TestDataFactoryMediaIsReadByLocalOCR(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stub tesseract is a shell script")
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer mock.Close()
	env := testEnv()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL
	binDir := t.TempDir()
	outFile := filepath.Join(binDir, "out.txt")
	writeTesseractStub(t, filepath.Join(binDir, "tesseract"),
		"#!/bin/sh\nif [ \"$1\" = \"--list-langs\" ]; then printf 'List of available languages (2):\\ntha\\neng\\n'; exit 0; fi\ncat >/dev/null\ncat '"+outFile+"'\n")
	t.Setenv("PATH", binDir+":/usr/bin:/bin")
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	if rt.dataFactory.ReadMedia == nil {
		t.Fatal("the daemon left the Data Factory without a media reader")
	}
	pic := base64.StdEncoding.EncodeToString(mustDecodeDataURL(t, makeValidPNGDataURL(16, 16)))
	turn := []datafactory.ParsedMessage{{Role: "user", Text: "ดูสลิปนี้ให้หน่อย", Media: []datafactory.PastedMedia{{MediaType: "image/png", Data: pic}}}}

	if err := os.WriteFile(outFile, []byte("ค่ายา HN 651187 ยอด 300 บาท\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.dataFactory.Save("claude-code", "patient-slip", turn); !datafactory.IsHeldPatientData(err) {
		t.Fatalf("an image holding a patient number must be held, got %v", err)
	}
	if err := os.WriteFile(outFile, []byte("โอนเงิน 120.00 บาท\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := rt.dataFactory.Save("claude-code", "clean-slip", turn); err != nil || n != 1 {
		t.Fatalf("clean image: n=%d err=%v", n, err)
	}
	if files, _ := filepath.Glob(filepath.Join(rt.dataFactory.MediaDir(), "*", "*")); len(files) != 1 {
		t.Fatalf("only the clean image is kept, got %v", files)
	}
	// A type the local OCR cannot read is never screened, so it is not kept.
	if text, ok := rt.screenDataFactoryMedia(context.Background(), "application/pdf", []byte("%PDF-1.4")); ok || text != "" {
		t.Fatalf("a PDF was reported as screened: %q", text)
	}
}

func mustDecodeDataURL(t *testing.T, dataURL string) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(dataURL[strings.IndexByte(dataURL, ',')+1:])
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
