package datafactory

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func r8PNG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	img.Set(1, 1, color.Black)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// r8PNGChunk puts a text chunk before IEND, where a decoder skips it.
func r8PNGChunk(p []byte, typ, body string) []byte {
	var c bytes.Buffer
	_ = binary.Write(&c, binary.BigEndian, uint32(len(body)))
	c.WriteString(typ + body)
	_ = binary.Write(&c, binary.BigEndian, crc32.ChecksumIEEE([]byte(typ+body)))
	return append(append(append([]byte{}, p[:len(p)-12]...), c.Bytes()...), p[len(p)-12:]...)
}

func r8Zip(t *testing.T, parts map[string]string) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, body := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const (
	r8DocXML   = `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>ใบเสนอราคา 500 บาท</w:t></w:r></w:p></w:body></w:document>`
	r8Shared   = `<sst><si><t>ค่าเช่า</t></si></sst>`
	r8Sheet    = `<worksheet><sheetData><row><c t="s"><v>0</v></c></row></sheetData></worksheet>`
	r8Workbook = `<workbook><sheets><sheet name="%s" sheetId="1"/></sheets></workbook>`
)

// Class 1 (r8): an upload is screened by what its bytes decode to, never by its name or a decode failure.
func TestR8UploadScreenedByWhatItDecodesTo(t *testing.T) {
	pngOK, jpgOK := r8PNG(t), makeSyntheticScanJPEG(t, 20)
	jpgCOM := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, 11}, append([]byte("HN 651187"), jpgOK[2:]...)...)
	scan := func(extra string) []byte {
		return []byte(strings.Replace(string(makeScannedPDFWithJPEGs(jpgOK)), "%%EOF\n", extra+"%%EOF\n", 1))
	}
	docx := func(extra map[string]string) []byte {
		parts := map[string]string{"word/document.xml": r8DocXML, "docProps/core.xml": `<cp:coreProperties xmlns:dc="dc"><dc:title>ใบเสนอราคา</dc:title></cp:coreProperties>`}
		for k, v := range extra {
			parts[k] = v
		}
		return r8Zip(t, parts)
	}
	xlsxSheet := func(sheetName, sheet string) []byte {
		return r8Zip(t, map[string]string{"xl/sharedStrings.xml": r8Shared, "xl/worksheets/sheet1.xml": sheet, "xl/workbook.xml": strings.Replace(r8Workbook, "%s", sheetName, 1)})
	}
	xlsx := func(sheetName string) []byte { return xlsxSheet(sheetName, r8Sheet) }
	// r9 class D: text in a part the parser reads only in part (cells, body runs).
	withSheet := func(extra string) []byte {
		return xlsxSheet("Sheet1", strings.Replace(r8Sheet, "</sheetData>", "</sheetData>"+extra, 1))
	}
	withBody := func(run string) []byte {
		return docx(map[string]string{"word/document.xml": strings.Replace(r8DocXML, "</w:r></w:p>", "</w:r><w:r>"+run+"</w:r></w:p>", 1)})
	}
	refused := []struct {
		name string
		data []byte
	}{
		{"hn.png", []byte("HN 651187")},
		{"hn.jpg", []byte("HN 651187\n")},
		{"hn.webp", []byte("RIFF HN 651187")},
		{"bad.png", []byte("\x89PNG\r\n\x1a\nHN 651187\xff")},
		{"malformed.pdf", []byte("%PDF-1.4\nHN 651187\n\xff")},
		{"notpdf.pdf", []byte("HN 651187 \xff")},
		{"bin.txt", []byte("HN 651187 \xff")},
		{"nul.txt", []byte("H\x00N 651187")},
		{"title.pdf", scan("2 0 obj\n<< /Title (HN 651187) >>\nendobj\n")},
		{"utf16.pdf", scan("2 0 obj\n<< /Author (\xfe\xff\x00H\x00N\x00 \x006\x005\x001\x001\x008\x007) >>\nendobj\n")},
		{"xmp.pdf", scan("3 0 obj\n<< /Type /Metadata >>\nstream\n<x:xmpmeta><dc:title>HN 651187</dc:title></x:xmpmeta>\nendstream\nendobj\n")},
		{"tail.pdf", append(makeScannedPDFWithJPEGs(jpgOK), "\nHN 651187\n"...)},
		{"thaiid.pdf", scan("% เลขบัตรประชาชน 3109900123453\n")},
		{"core.docx", docx(map[string]string{"docProps/core.xml": `<cp:coreProperties xmlns:dc="dc"><dc:title>HN 651187</dc:title></cp:coreProperties>`})},
		{"header.docx", docx(map[string]string{"word/header1.xml": `<w:hdr xmlns:w="w"><w:p><w:r><w:t>HN 651187</w:t></w:r></w:p></w:hdr>`})},
		{"comment.docx", docx(map[string]string{"word/comments.xml": `<w:comments xmlns:w="w"><w:comment w:author="HN 651187"/></w:comments>`})},
		{"brokenpart.docx", docx(map[string]string{"word/footer1.xml": `<w:ftr><w:t>HN 651187`})},
		{"sheetname.xlsx", xlsx("HN 651187")},
		{"printheader.xlsx", withSheet(`<headerFooter><oddHeader>&amp;C HN 651187</oddHeader></headerFooter>`)},
		{"printfooter.xlsx", withSheet(`<headerFooter><evenFooter>HN 651187</evenFooter></headerFooter>`)},
		{"formula.xlsx", xlsxSheet("Sheet1", `<worksheet><sheetData><row><c t="str"><f>"HN 651187"</f></c></row></sheetData></worksheet>`)},
		{"deleted.docx", withBody(`<w:delText>HN 651187</w:delText>`)},
		{"fieldcode.docx", withBody(`<w:instrText>HN 651187</w:instrText>`)},
	}
	for _, c := range refused {
		t.Run("refused/"+c.name, func(t *testing.T) {
			store := NewStore(safeTempDir(t))
			if _, _, _, err := store.SaveKnowledgeUploadFor("", "", "f", c.name, "", bytes.NewReader(c.data)); err == nil {
				t.Fatalf("%s was stored", c.name)
			}
			_ = filepath.WalkDir(store.KnowledgeDir(), func(p string, d os.DirEntry, _ error) error {
				if d != nil && !d.IsDir() && strings.Contains(p, c.name) {
					t.Fatalf("%s is on disk at %s", c.name, p)
				}
				return nil
			})
		})
	}
	// Must still pass, and what is stored holds no text the screen did not read.
	pass := []struct {
		name string
		data []byte
	}{
		{"ok.png", pngOK},
		{"ok.jpg", jpgOK},
		{"text-chunk.png", r8PNGChunk(pngOK, "tEXt", "Comment\x00HN 651187")},
		{"trailing.png", append(append([]byte{}, pngOK...), "\nHN 651187\n"...)},
		{"com.jpg", jpgCOM},
		{"scan.pdf", makeScannedPDFWithJPEGs(jpgOK)},
		{"titled.pdf", scan("2 0 obj\n<< /Title (ใบกำกับภาษี มีนาคม) /Producer (Scanner 2.0) >>\nendobj\n")},
		{"text.pdf", makeTextPDF("ใบแจ้งหนี้ 1,250.50 บาท")},
		{"ok.docx", docx(nil)},
		{"ok.xlsx", xlsx("Sheet1")},
		{"header.xlsx", withSheet(`<headerFooter><oddHeader>&amp;Cรายงานค่าเช่า หน้า &amp;P</oddHeader></headerFooter>`)},
		{"field.docx", withBody(`<w:instrText>PAGE</w:instrText>`)},
		{"ok.txt", []byte("ค่าน้ำ 450 บาท\n")},
	}
	for _, c := range pass {
		t.Run("pass/"+c.name, func(t *testing.T) {
			store := NewStore(safeTempDir(t))
			e, _, _, err := store.SaveKnowledgeUploadFor("", "", "f", c.name, "", bytes.NewReader(c.data))
			if err != nil {
				t.Fatalf("%s refused: %v", c.name, err)
			}
			got, err := os.ReadFile(e.Path)
			if err != nil || bytes.Contains(got, []byte("651187")) {
				t.Fatalf("%s stored with unread text (err %v)", c.name, err)
			}
		})
	}
}
