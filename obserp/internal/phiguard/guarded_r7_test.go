package phiguard_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// D3i class R (Codex r7: a benchmark report with HN 651187 went back in HTTP 200): a response is a send, so the
// final bytes a handler writes are screened whole, headers included. Every blocked row in every shape is refused
// with the Thai notice; every allowed row, binary bodies and base64 payloads pass unchanged.
func TestRespondScreensTheFinalBody(t *testing.T) {
	type row struct {
		name   string
		h      http.HandlerFunc
		code   int
		passed string // the body that must come through unchanged; "" when the response is refused or empty
	}
	write := func(ct string, code int, parts ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !phiguard.Gated(r.Context()) {
				t.Error("handler context is not gated")
			}
			if ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			if code != 0 {
				w.WriteHeader(code)
			}
			for _, p := range parts {
				_, _ = w.Write([]byte(p))
			}
		}
	}
	const taxID = "3109900123453" // person series: a citizen ID unless printed under a tax label
	labelled := func(ids []string, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for _, id := range ids {
				phiguard.LabelTaxID(r.Context(), id)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}
	}
	root := func(dir, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { phiguard.ServerRoot(dir); _, _ = w.Write([]byte(body)) }
	}
	jsonOf := func(s string) string { raw, _ := json.Marshal(map[string]string{"report": s}); return string(raw) }
	rows := []row{
		{"split writes", write("application/json", 0, `{"a":"HN 65`, `1187"}`), 422, ""},
		{"no content type", write("", 0, "ward HN 651187"), 422, ""},
		{"file name", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Content-Disposition", `attachment; filename="HN-651187.jsonl"`)
			_, _ = w.Write([]byte("{}\n"))
		}, 422, ""},
		{"clean 201", write("application/json", 201, `{"ok":true}`), 201, `{"ok":true}`},
		{"image bytes", write("image/png", 0, "\x89PNG 1101700230708"), 200, "\x89PNG 1101700230708"},
		{"data url", write("application/json", 0, `{"img":"data:image/png;base64,`+strings.Repeat("QUJD", 100)+`"}`), 200, `{"img":"data:image/png;base64,` + strings.Repeat("QUJD", 100) + `"}`},
		{"nothing written", write("", 0), 200, ""},
		// Server-made hex digests, doc IDs and UUIDs are not text: a digit run inside one is not an ID (D3i).
		{"sha256 digest", write("application/json", 0, `{"sha256":"ab1101700230708`+strings.Repeat("c0", 24)+`f"}`), 200, `{"sha256":"ab1101700230708` + strings.Repeat("c0", 24) + `f"}`},
		{"doc id", write("application/json", 0, `{"id":"doc:1101700230708abcdef01234"}`), 200, `{"id":"doc:1101700230708abcdef01234"}`},
		{"uuid", write("application/json", 0, `{"org":"abcdefa1-1017-0023-0708-abcdef012345"}`), 200, `{"org":"abcdefa1-1017-0023-0708-abcdef012345"}`},
		{"all-digit uuid", write("application/json", 0, `{"org_id":"22222222-2222-4222-8222-222222222222"}`), 200, `{"org_id":"22222222-2222-4222-8222-222222222222"}`},
		{"server's own store root", root("/srv/x/1101700230708", `{"store_dir":"/srv/x/1101700230708"}`), 200, `{"store_dir":"/srv/x/1101700230708"}`},
		{"same digits outside the root", root("/srv/x/1101700230708", `{"store_dir":"/home/1101700230708"}`), 422, ""},
		{"short hex token is read", write("application/json", 0, `{"id":"a1101700230708b"}`), 422, ""},
		{"all-digit long token is read", write("application/json", 0, `{"id":"HN 651187000000000000000000000"}`), 422, ""},
		// A tax ID the handler proved is printed under its label reads as labelled in exactly one "taxId" (D3i).
		{"proven taxId", labelled([]string{taxID}, `{"fields":{"taxId":"`+taxID+`"},"raw_text":"x"}`), 200, `{"fields":{"taxId":"` + taxID + `"},"raw_text":"x"}`},
		{"taxId not proven", labelled(nil, `{"fields":{"taxId":"`+taxID+`"}}`), 422, ""},
		{"proven id in another field", labelled([]string{taxID}, `{"fields":{"vendor":"`+taxID+`"}}`), 422, ""},
		{"proven id twice", labelled([]string{taxID}, `{"a":{"taxId":"`+taxID+`"},"b":{"taxId":"`+taxID+`"}}`), 422, ""},
		{"proven id beside a bare copy", labelled([]string{taxID}, `{"fields":{"taxId":"`+taxID+`"},"note":"`+taxID+`"}`), 422, ""},
		{"other id proven", labelled([]string{"0105536000315"}, `{"fields":{"taxId":"`+taxID+`"}}`), 422, ""},
	}
	for _, b := range phiguardtest.Blocked() {
		rows = append(rows,
			row{"json " + b.Name, write("application/json", 0, jsonOf(b.Text)), 422, ""},
			row{"text " + b.Name, write("text/plain; charset=utf-8", 0, b.Text), 422, ""},
			row{"ndjson 500 " + b.Name, write("application/x-ndjson", 500, jsonOf(b.Text)+"\n"), 422, ""})
	}
	for _, a := range phiguardtest.AllowedInJSON() {
		rows = append(rows, row{"allowed " + a.Name, write("application/json", 0, jsonOf(a.Text)), 200, jsonOf(a.Text)})
	}
	for _, c := range rows {
		rec := httptest.NewRecorder()
		phiguard.Respond(c.h)(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		body := rec.Body.String()
		if rec.Code != c.code {
			t.Errorf("%s: code %d want %d (%.120s)", c.name, rec.Code, c.code, body)
		}
		if c.code == 422 && (!strings.Contains(body, phiguard.NoticeTH) || rec.Header().Get("Content-Disposition") != "") {
			t.Errorf("%s: refusal %q, disposition %q", c.name, body, rec.Header().Get("Content-Disposition"))
		}
		if c.code != 422 && body != c.passed {
			t.Errorf("%s: body %.120q want %.120q", c.name, body, c.passed)
		}
	}
}

// D3i class M (Codex r7: a model named HN-651187 escaped the prompt checks): the final encoded request is screened,
// the whole JSON or the stdin bytes, never only selected fields. An ungated context (ERP chat) keeps today's gate.
func TestFinalModelInputIsScreened(t *testing.T) {
	for _, c := range []struct {
		name           string
		body           string
		gated, blocked bool
	}{
		{"model named HN-651187", `{"model":"HN-651187","messages":[]}`, true, true},
		{"prompt with HN", `{"model":"m","messages":[{"role":"user","content":"HN 651187"}]}`, true, true},
		{"embedding input", `{"model":"m","input":["ok","HN 651187"]}`, true, true},
		{"ungated ERP chat", `{"model":"HN-651187"}`, false, false},
		{"clean", `{"model":"qwen3","input":["ยอดขาย"]}`, true, false},
		{"image data url", `{"model":"m","messages":[{"content":"data:image/png;base64,` + strings.Repeat("QUJD", 100) + `"}]}`, true, false},
	} {
		ctx := context.Background()
		if c.gated {
			ctx = phiguard.Gate(ctx)
		}
		_, err := phiguard.ModelRequest(ctx, http.MethodPost, "http://127.0.0.1:1/v1/chat/completions", []byte(c.body))
		if errors.Is(err, phiguard.ErrBlocked) != c.blocked {
			t.Errorf("request %s: err %v, blocked want %v", c.name, err, c.blocked)
		}
		// A worker's stdin is a data factory send: always screened.
		var stdin bytes.Buffer
		err = phiguard.Send(&stdin, []byte(c.body))
		if blocked := errors.Is(err, phiguard.ErrBlocked); blocked != (c.blocked || !c.gated) || blocked != (stdin.Len() == 0) {
			t.Errorf("stdin %s: err %v, wrote %d bytes", c.name, err, stdin.Len())
		}
	}
}

// D3i class U (Codex r7: uploads over 32 MiB spilled to temp files before the screen): an upload is read in
// memory with a cap per file and in total, and nothing is written to the temp folder.
func TestReadUploadStaysInMemory(t *testing.T) {
	noTemp := filepath.Join(t.TempDir(), "no-temp")
	if err := os.Mkdir(noTemp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", noTemp)
	body := func(sizes ...int) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("folder", "ใบแจ้งหนี้")
		for i, n := range sizes {
			fw, _ := mw.CreateFormFile("file", fmt.Sprintf("f%d.txt", i))
			_, _ = fw.Write(bytes.Repeat([]byte{'a' + byte(i)}, n))
		}
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}
	const maxFile, maxTotal = 1000, 4000
	for _, c := range []struct {
		name  string
		sizes []int
		over  []bool
		err   error
	}{
		{"three files under the caps", []int{900, 900, 900}, []bool{false, false, false}, nil},
		{"one file over its cap", []int{1001, 10}, []bool{true, false}, nil},
		{"over the total cap", []int{990, 990, 990, 990, 990}, nil, phiguard.ErrUploadTooLarge},
	} {
		b, ct := body(c.sizes...)
		req := httptest.NewRequest(http.MethodPost, "/", b)
		req.Header.Set("Content-Type", ct)
		parts, values, err := phiguard.ReadUpload(httptest.NewRecorder(), req, maxFile, maxTotal)
		if !errors.Is(err, c.err) || (err == nil && (len(parts) != len(c.sizes) || values["folder"] != "ใบแจ้งหนี้")) {
			t.Fatalf("%s: %d parts, values %v, err %v", c.name, len(parts), values, err)
		}
		for i, p := range parts {
			if p.Over != c.over[i] || (!p.Over && len(p.Data) != c.sizes[i]) || (p.Over && p.Data != nil) || p.Field != "file" {
				t.Errorf("%s part %d: over %v, %d bytes", c.name, i, p.Over, len(p.Data))
			}
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if _, _, err := phiguard.ReadUpload(httptest.NewRecorder(), req, maxFile, maxTotal); err == nil {
		t.Error("a body that is not multipart was read")
	}
}
