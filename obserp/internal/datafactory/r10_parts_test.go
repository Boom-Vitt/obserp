package datafactory

import (
	"bytes"
	"errors"
	"html"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest/integrationgate"
)

func r10Oracle(s string) bool {
	return integrationgate.Check(integrationgate.Field{Name: "text", Text: s}) == nil
}

// r10Files lists every file below the knowledge folder.
func r10Files(t *testing.T, store *Store) []string {
	var out []string
	_ = filepath.WalkDir(store.KnowledgeDir(), func(p string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// r10 class 3: an Office file is screened by every part it carries, wherever its text sits (body, header, drawing
// title or alt text, link target, VML, a part that is not XML), and a DOCX whose body holds no text is unreadable
// however its drawings are named. A later placement is one more row.
func TestR10OfficePartsScreenedWherever(t *testing.T) {
	run := func(r string) string { return strings.Replace(r8DocXML, "</w:r></w:p>", "</w:r>"+r+"</w:p>", 1) }
	docx := func(parts map[string]string) []byte {
		all := map[string]string{"word/document.xml": r8DocXML}
		maps.Copy(all, parts)
		return r8Zip(t, all)
	}
	xlsx := func(parts map[string]string) []byte {
		all := map[string]string{"xl/sharedStrings.xml": r8Shared, "xl/worksheets/sheet1.xml": r8Sheet,
			"xl/workbook.xml": strings.Replace(r8Workbook, "%s", "Sheet1", 1)}
		maps.Copy(all, parts)
		return r8Zip(t, all)
	}
	sheet := func(extra string) string { return strings.Replace(r8Sheet, "</sheetData>", "</sheetData>"+extra, 1) }
	drawing := func(v string) string {
		return `<w:r><w:drawing><wp:inline xmlns:wp="wp"><wp:docPr id="1" name="Picture 1"` + v + `/></wp:inline></w:drawing></w:r>`
	}
	placements := []struct {
		name  string
		build func(v string) []byte // v is XML-escaped
	}{
		{"body.docx", func(v string) []byte {
			return docx(map[string]string{"word/document.xml": run(`<w:r><w:t>` + v + `</w:t></w:r>`)})
		}},
		{"header.docx", func(v string) []byte {
			return docx(map[string]string{"word/header1.xml": `<w:hdr xmlns:w="w"><w:p><w:r><w:t>` + v + `</w:t></w:r></w:p></w:hdr>`})
		}},
		{"footer.docx", func(v string) []byte {
			return docx(map[string]string{"word/footer1.xml": `<w:ftr xmlns:w="w"><w:p><w:r><w:t>` + v + `</w:t></w:r></w:p></w:ftr>`})
		}},
		{"docpr-descr.docx", func(v string) []byte {
			return docx(map[string]string{"word/document.xml": run(drawing(` descr="` + v + `"`))})
		}},
		{"docpr-title.docx", func(v string) []byte {
			return docx(map[string]string{"word/document.xml": run(drawing(` title="` + v + `"`))})
		}},
		{"pic-descr.docx", func(v string) []byte {
			return docx(map[string]string{"word/document.xml": run(`<w:r><w:drawing><pic:cNvPr xmlns:pic="pic" id="0" name="Picture 1" descr="` + v + `"/></w:drawing></w:r>`)})
		}},
		{"vml-alt.docx", func(v string) []byte {
			return docx(map[string]string{"word/document.xml": run(`<w:r><w:pict><v:shape xmlns:v="v" alt="` + v + `"/></w:pict></w:r>`)})
		}},
		{"vml-title.docx", func(v string) []byte {
			return docx(map[string]string{"word/document.xml": run(`<w:r><w:pict><v:shape xmlns:v="v"><v:imagedata xmlns:o="o" o:title="` + v + `"/></v:shape></w:pict></w:r>`)})
		}},
		{"sdt-alias.docx", func(v string) []byte {
			return docx(map[string]string{"word/document.xml": run(`<w:sdt><w:sdtPr><w:alias w:val="` + v + `"/></w:sdtPr></w:sdt>`)})
		}},
		{"rels.docx", func(v string) []byte {
			return docx(map[string]string{"word/_rels/document.xml.rels": `<Relationships xmlns="r"><Relationship Id="rId9" Type="hyperlink" Target="` + v + `" TargetMode="External"/></Relationships>`})
		}},
		{"core.docx", func(v string) []byte {
			return docx(map[string]string{"docProps/core.xml": `<cp:coreProperties xmlns:dc="dc"><dc:title>` + v + `</dc:title></cp:coreProperties>`})
		}},
		{"textpart.docx", func(v string) []byte { return docx(map[string]string{"word/notes.txt": html.UnescapeString(v)}) }},
		{"xml-comment.docx", func(v string) []byte {
			return docx(map[string]string{"customXml/item1.xml": `<root><!-- ` + html.UnescapeString(v) + ` --></root>`})
		}},
		{"xml-pi.docx", func(v string) []byte {
			return docx(map[string]string{"customXml/item1.xml": `<?obserp ` + html.UnescapeString(v) + `?><root/>`})
		}},
		{"media.docx", func(v string) []byte {
			return docx(map[string]string{"word/media/image1.png": string(r8PNGChunk(r8PNG(t), "tEXt", "Comment\x00"+html.UnescapeString(v)))})
		}},
		{"shared.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/sharedStrings.xml": `<sst><si><t>ค่าเช่า</t></si><si><t>` + v + `</t></si></sst>`})
		}},
		{"sheetname.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/workbook.xml": strings.Replace(r8Workbook, "%s", v, 1)})
		}},
		{"oddheader.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/worksheets/sheet1.xml": sheet(`<headerFooter><oddHeader>` + v + `</oddHeader></headerFooter>`)})
		}},
		{"evenfooter.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/worksheets/sheet1.xml": sheet(`<headerFooter><evenFooter>` + v + `</evenFooter></headerFooter>`)})
		}},
		{"drawing-descr.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr xmlns:xdr="x"><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="Picture 1" descr="` + v + `"/></xdr:nvPicPr></xdr:pic></xdr:wsDr>`})
		}},
		{"drawing-title.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr xmlns:xdr="x"><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="Picture 1" title="` + v + `"/></xdr:nvPicPr></xdr:pic></xdr:wsDr>`})
		}},
		// VML as Office writes it is not well-formed XML (an unclosed <br>).
		{"vml.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/drawings/vmlDrawing1.vml": `<xml xmlns:v="v" xmlns:x="x"><v:shape alt="` + v + `"><x:ClientData ObjectType="Note"><br></x:ClientData></v:shape></xml>`})
		}},
		{"vml-text.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/drawings/vmlDrawing1.vml": `<xml xmlns:v="v"><v:shape><v:textbox><div>` + v + `<br></div></v:textbox></v:shape></xml>`})
		}},
		{"rels.xlsx", func(v string) []byte {
			return xlsx(map[string]string{"xl/worksheets/_rels/sheet1.xml.rels": `<Relationships xmlns="r"><Relationship Id="rId1" Type="hyperlink" Target="` + v + `" TargetMode="External"/></Relationships>`})
		}},
	}
	store := NewStore(safeTempDir(t))
	refused := 0
	for _, p := range placements {
		for _, v := range phiguardtest.DiffPartTexts() {
			if r10Oracle(v) {
				continue
			}
			refused++
			if _, _, _, err := store.SaveKnowledgeUploadFor("", "", "f", p.name, "", bytes.NewReader(p.build(html.EscapeString(v)))); err == nil {
				t.Errorf("%s: integration refuses %q, the upload stored it", p.name, v)
			}
		}
	}
	if refused == 0 {
		t.Fatal("the oracle refused no part text; the table is not being read")
	}
	if files := r10Files(t, store); len(files) > 0 {
		t.Errorf("refused uploads left files on disk: %v", files)
	}
	for _, p := range placements {
		for _, v := range phiguardtest.MustPassPartTexts() {
			if _, _, _, err := store.SaveKnowledgeUploadFor("", "", "pass", p.name, "", bytes.NewReader(p.build(html.EscapeString(v)))); err != nil {
				t.Errorf("%s: must pass %q: %v", p.name, v, err)
			}
		}
	}
	// A DOCX with nothing in its body but drawings is unreadable, whatever they are named or titled (r8).
	for _, v := range []string{"", ` descr="โลโก้บริษัท"`, ` descr="HN 651187"`, ` title="Picture 2"`} {
		only := strings.Replace(r8DocXML, `<w:r><w:t>ใบเสนอราคา 500 บาท</w:t></w:r>`, drawing(v), 1)
		s := NewStore(safeTempDir(t))
		if _, _, _, err := s.SaveKnowledgeUploadFor("", "", "f", "drawing.docx", "", bytes.NewReader(docx(map[string]string{"word/document.xml": only}))); !errors.Is(err, ErrKnowledgeUnreadable) {
			t.Errorf("drawing-only DOCX %q: want unreadable, got %v", v, err)
		}
		if files := r10Files(t, s); len(files) > 0 {
			t.Errorf("drawing-only DOCX %q left %v", v, files)
		}
	}
	// A part past the read cap is unreadable, never read only in part: deflate fits it in a small upload (r10).
	s := NewStore(safeTempDir(t))
	big := docx(map[string]string{"word/media/pad.bin": strings.Repeat(" ", 32<<20) + "HN 651187"})
	if _, _, _, err := s.SaveKnowledgeUploadFor("", "", "f", "big.docx", "", bytes.NewReader(big)); !errors.Is(err, ErrKnowledgeUnreadable) {
		t.Errorf("DOCX with a part past the read cap: want unreadable, got %v", err)
	}
	if files := r10Files(t, s); len(files) > 0 {
		t.Errorf("DOCX with a part past the read cap left %v", files)
	}
}

// r10 class 3: an upload's name is screened as sent, before its folder part is dropped, so a label in the
// dropped part ("บัตรประชาชน\notes\reports\Tax ID ...") still counts. The folder field and the name read together.
func TestR10UploadNameScreenedAsSent(t *testing.T) {
	body := []byte("ค่าน้ำ 450 บาท\n")
	store := NewStore(safeTempDir(t))
	fails := 0
	try := func(folder, name string) {
		_, _, _, err := store.SaveKnowledgeUploadFor("", "", folder, name, "", bytes.NewReader(body))
		if err == nil {
			if fails++; fails <= 20 {
				t.Errorf("integration refuses folder %q name %q, the upload stored it", folder, name)
			}
		} else if !errors.Is(err, phiguard.ErrBlocked) && !errors.Is(err, ErrKnowledgeUnsupported) {
			t.Errorf("folder %q name %q: want a gate refusal, got %v", folder, name, err)
		}
	}
	for _, name := range phiguardtest.DiffNames() {
		if !r10Oracle(name) {
			try("", name)
		}
	}
	for _, c := range []struct{ folder, name string }{
		{"บัตรประชาชน", `notes\reports\Tax ID 1101700230708.txt`},
		{`บัตรประชาชน\notes\reports`, "Tax ID 1101700230708.txt"},
		{"a/b/c/d/e/f/HN", "651187.txt"}, // the seventh folder is dropped from the stored path
		{"HN", "651187.txt"},
	} {
		if r10Oracle(c.folder + "/" + c.name) {
			t.Fatalf("oracle passes %q/%q; pick a row it refuses", c.folder, c.name)
		}
		try(c.folder, c.name)
	}
	if fails > 20 {
		t.Errorf("%d more", fails-20)
	}
	if files := r10Files(t, store); len(files) > 0 {
		t.Errorf("refused uploads left files on disk: %v", files[:min(len(files), 5)])
	}
	for _, name := range phiguardtest.MustPassNames() {
		if _, _, _, err := store.SaveKnowledgeUploadFor("", "", "pass", name, "", bytes.NewReader(body)); err != nil {
			t.Errorf("must pass %q: %v", name, err)
		}
	}
}
