package main

import (
	"bytes"
	"encoding/json"
	"image"
	pngenc "image/png"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

// d3iPost sends files as multipart parts named field (plus plain fields) and returns the status and the raw body.
func d3iPost(t *testing.T, client *http.Client, url string, cookie *http.Cookie, field string, files map[string][]byte) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, body := range files {
		fw, err := mw.CreateFormFile(field, name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(body)
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, url, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", strings.SplitN(url, "/api/", 2)[0])
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(cookie)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(readAllClose(t, res))
}

// D3i classes U and F (Codex r7): an upload is read in memory and screened there, so no byte reaches a temp
// file (the rows run with no writable temp folder); an over-cap file is refused with a Thai notice; a blocked or
// unreadable document is refused with the Thai notice and the normal refusal status, never 500 save_failed.
func TestUploadsScreenInMemoryAndRefuseInThai(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	owner := loginFixtureDaemon(t, ts, client)
	noTemp := filepath.Join(tmp, "no-temp")
	if err := os.Mkdir(noTemp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", noTemp)
	// A real image padded to n bytes: the decoder stops at IEND, and only the decoded frame is stored (r8).
	png := func(n int, seed byte) []byte {
		img := image.NewGray(image.Rect(0, 0, 8, 8))
		img.Pix[0] = seed
		var b bytes.Buffer
		if err := pngenc.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return append(b.Bytes(), bytes.Repeat([]byte{seed}, n-b.Len())...)
	}
	conv := []byte(`[{"conversation_id":"c1","mapping":{"n1":{"message":{"author":{"role":"user"},"create_time":1,"content":{"content_type":"text","parts":["ยอดขายเดือนนี้"]}}}}}]`)
	knowledge, imp := ts.URL+"/api/v2/ai/knowledge", ts.URL+"/api/v2/ai/data-factory/import"
	for _, c := range []struct {
		name, url, field string
		files            map[string][]byte
		code             int
		added, skipped   int // knowledge only
		notice           bool
	}{
		{"knowledge three 12 MiB files", knowledge, "file", map[string][]byte{"a.png": png(12<<20, 'a'), "b.png": png(12<<20, 'b'), "c.png": png(12<<20, 'c')}, 200, 3, 0, false},
		{"knowledge one file over the cap", knowledge, "file", map[string][]byte{"d.png": png(datafactory.KnowledgeMaxFileBytes+1, 'd'), "e.png": png(1<<10, 'e')}, 200, 1, 1, true},
		{"knowledge blocked txt", knowledge, "file", map[string][]byte{"ward.txt": []byte("ผู้ป่วย HN 651187")}, 422, 0, 0, true},
		{"knowledge unreadable docx", knowledge, "file", map[string][]byte{"note.docx": []byte("plain HN 651187")}, 422, 0, 0, true},
		{"knowledge clean and blocked", knowledge, "file", map[string][]byte{"ok.txt": []byte("ยอดขายเดือนนี้ r7"), "ward2.txt": []byte("HN 651187 r7")}, 200, 1, 0, true},
		{"import 33 MiB export", imp, "file", map[string][]byte{"conversations.json": append(conv, bytes.Repeat([]byte(" "), 33<<20)...)}, 200, 0, 0, false},
	} {
		code, body := d3iPost(t, client, c.url, owner, c.field, c.files)
		var out struct {
			Added, Skipped int
			Message        string
		}
		_ = json.Unmarshal([]byte(body), &out)
		if code != c.code || strings.Contains(body, "651187") {
			t.Errorf("%s: code %d want %d, body %.300s", c.name, code, c.code, body)
			continue
		}
		if c.url == knowledge && code == 200 && (out.Added != c.added || out.Skipped != c.skipped) {
			t.Errorf("%s: added %d skipped %d, want %d %d", c.name, out.Added, out.Skipped, c.added, c.skipped)
		}
		if thai := strings.ContainsRune(out.Message, 'จ'); thai != c.notice {
			t.Errorf("%s: Thai notice %q, want one: %v", c.name, out.Message, c.notice)
		}
	}
}
