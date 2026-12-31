package datafactory

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// D3i class F (Codex r7: plain "HN 651187" named note.docx was stored after its parse failed): a document the
// parser cannot read is refused, never stored raw, because its text was never screened. Images keep the D3h
// decision: they are stored and screened when OCR learns them. Rows are every unreadable form, then must-pass rows.
func TestKnowledgeUnreadableFailsClosed(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	docx := func(text string) []byte {
		return makeSyntheticDOCX(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>`+text+`</w:t></w:r></w:p></w:body></w:document>`)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		data []byte
		want error // nil: stored
	}{
		{"note.docx", []byte("plain HN 651187"), ErrKnowledgeUnreadable},
		{"sheet.xlsx", []byte("plain HN 651187 sheet"), ErrKnowledgeUnreadable},
		{"scan.pdf", []byte("%PDF-1.4\nHN 651187\n%%EOF"), ErrKnowledgeUnreadable},
		{"blank.docx", docx(""), ErrKnowledgeUnreadable},
		{"ward.docx", docx("ผู้ป่วย HN 651187"), phiguard.ErrBlocked},
		{"ward.txt", []byte("ยอด HN 651187"), phiguard.ErrBlocked},
		{"clean.docx", docx("ยอดขายเดือนนี้"), nil},
		{"clean.txt", []byte("ยอดขายเดือนนี้"), nil},
		{"photo.png", pngBuf.Bytes(), nil},
	} {
		_, _, _, err := store.SaveKnowledgeUploadFor("org1", "u1", "", c.name, "", bytes.NewReader(c.data))
		if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		stored := false
		_ = filepath.WalkDir(store.KnowledgeDir(), func(p string, d fs.DirEntry, err error) error {
			stored = stored || err == nil && !d.IsDir() && d.Name() == c.name
			return nil
		})
		if stored != (c.want == nil) {
			t.Errorf("%s: stored = %v, want %v", c.name, stored, c.want == nil)
		}
	}
}
