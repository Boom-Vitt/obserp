package phiguard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// r8ImageB64 is a real PNG, base64, whose letters spell a valid national ID: read as text it is refused,
// so a pass row proves the whole image was set aside and not read.
func r8ImageB64(t *testing.T) string {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	head, iend := b[:len(b)-12], b[len(b)-12:]
	raw, _ := base64.StdEncoding.DecodeString(strings.Repeat("Q", 300) + "Q+3109900123453+" + strings.Repeat("Q", 300))
	data := append(make([]byte, (3-(len(head)+8)%3)%3), raw...) // the chunk data starts on a base64 boundary
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	chunk = append(append(chunk, "obSv"...), data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	s := base64.StdEncoding.EncodeToString(append(append(append([]byte{}, head...), chunk...), iend...))
	if Check(Field{Name: "x", Text: s}) == nil {
		t.Fatal("fixture image letters no longer read as an ID; the pass rows prove nothing")
	}
	return s
}

// r8: length rules and server-ID stripping never skip caller text. A base64 run is set aside only when it
// decodes, whole, to one image; a hex run is stripped only when the caller did not send it.
func TestR8PayloadAndServerIDNeverHideCallerText(t *testing.T) {
	img := r8ImageB64(t)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	raw, _ := base64.StdEncoding.DecodeString(img)
	reEnded := b64(string(raw) + "\nHN 651187\n" + string(raw[len(raw)-12:])) // r9: text, then IEND again
	type row struct {
		name, body, query, reqBody string
		refuse, respondOnly        bool
	}
	rows := []row{
		{name: "model name of 256 As plus an ID", body: `{"model":"` + strings.Repeat("A", 256) + `3109900123453"}`, refuse: true},
		{name: "300 letters plus HN", body: `{"model":"` + strings.Repeat("A", 300) + `+HN+651187"}`, refuse: true},
		{name: "data URL claiming png, holding letters", body: `{"url":"data:image/png;base64,` + strings.Repeat("A", 256) + `3109900123453"}`, refuse: true},
		{name: "data URL of text", body: `{"url":"data:text/plain;base64,` + b64("HN 651187") + `"}`, refuse: true},
		{name: "bare base64 of Thai text", body: `{"doc":"` + b64(strings.Repeat("บันทึกการรักษา ", 20)+"HN 651187") + `"}`, refuse: true},
		{name: "image with an ID glued after it", body: `{"images":["` + img + `3109900123453AAA"]}`, refuse: true},
		{name: "r9 image, text, then its end marker again", body: `{"images":["` + reEnded + `"]}`, refuse: true},
		{name: "r9 data URL image, text, then its end marker again", body: `{"url":"data:image/png;base64,` + reEnded + `"}`, refuse: true},
		{name: "data URL image with text glued after it", body: `{"url":"data:image/png;base64,` + img + `+HN+651187+"}`, refuse: true},
		{name: "caller hex query echoed", body: `{"query":"3109900123453abcdef01234"}`, query: "q=3109900123453abcdef01234", refuse: true, respondOnly: true},
		{name: "caller upper-case hex echoed lower", body: `{"query":"3109900123453abcdef01234"}`, query: "q=3109900123453ABCDEF01234", refuse: true, respondOnly: true},
		{name: "caller hex inside a longer run", body: `{"query":"3109900123453abcdef01234"}`, query: "q=ff3109900123453abcdef01234ff", refuse: true, respondOnly: true},
		{name: "caller hex in the body echoed", body: `{"query":"3109900123453abcdef01234"}`, reqBody: `{"q":"3109900123453abcdef01234"}`, refuse: true, respondOnly: true},
		// Item 271: a graph node ID is the server's 16-hex digest of a path; the temp path decides whether it looks like an ID.
		{name: "graph node digest the caller sent", body: `{"nodes":[{"id":"file:1101700230708abc"}]}`, query: "id=file:1101700230708abc", refuse: true, respondOnly: true},
		{name: "16 hex under another kind is read", body: `{"id":"note:1101700230708abc"}`, refuse: true, respondOnly: true},
		{name: "patient ID in graph text beside a digest", body: `{"id":"file:1101700230708abc","label":"ผู้ป่วย 3109900123453"}`, refuse: true, respondOnly: true},
		{name: "all-digit graph node digest is read", body: `{"id":"folder:4111111111111111"}`, refuse: true, respondOnly: true},

		{name: "bare image", body: `{"images":["` + img + `"],"model":"qwen2.5vl"}`},
		{name: "image in a data URL", body: `{"messages":[{"image_url":"data:image/png;base64,` + img + `"}]}`},
		{name: "two images", body: `{"images":["` + img + `","` + img + `"]}`},
		{name: "plain Thai text", body: `{"prompt":"สรุปยอดขาย 1,250.50 บาท"}`},
		{name: "server digest, other hex asked", body: `{"id":"doc:1101700230708abcdef01234"}`, query: "q=deadbeefdeadbeefdeadbeef00", respondOnly: true},
		{name: "server digest, caller sent a part", body: `{"id":"doc:1101700230708abcdef01234"}`, query: "q=1101700230708", respondOnly: true},
		{name: "graph node digests", body: `{"nodes":[{"id":"chunk:file:1101700230708abc:0"},{"id":"owner:folder:1101700230708abc"},{"id":"community:cat:1101700230708abc"},{"id":"entity:person:1101700230708abc"}],"edges":[{"src":"file:1101700230708abc","dst":"dataset:1101700230708abc"}]}`, respondOnly: true},
	}
	ctx := context.Background()
	places := map[string]func(r row) error{
		"NewRequest": func(r row) error {
			_, err := NewRequest(ctx, "POST", "http://127.0.0.1:9/v1", []byte(r.body))
			return err
		},
		"ModelRequest": func(r row) error {
			_, err := ModelRequest(Gate(ctx), "POST", "http://127.0.0.1:9/v1", []byte(r.body))
			return err
		},
		"Send":   func(r row) error { return Send(io.Discard, []byte(r.body)) },
		"Writer": func(r row) error { _, err := Writer(io.Discard).Write([]byte(r.body)); return err },
		"Respond": func(r row) error {
			h := Respond(func(w http.ResponseWriter, req *http.Request) {
				_, _ = io.ReadAll(req.Body)
				_, _ = w.Write([]byte(r.body))
			})
			rec := httptest.NewRecorder()
			h(rec, httptest.NewRequest("POST", "/api/v2/search?"+r.query, strings.NewReader(r.reqBody)))
			if rec.Code == http.StatusUnprocessableEntity {
				return ErrBlocked
			}
			return nil
		},
	}
	for name, place := range places {
		for _, r := range rows {
			if r.respondOnly && name != "Respond" {
				continue
			}
			err := place(r)
			if got := errors.Is(err, ErrBlocked); got != r.refuse {
				t.Errorf("%s %q: refused=%v want %v (%v)", name, r.name, got, r.refuse, err)
			}
		}
	}
}
