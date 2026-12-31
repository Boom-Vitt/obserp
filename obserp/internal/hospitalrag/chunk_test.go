package hospitalrag

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

const sampleMMU = `---
id: T-MMU-001
title: Pharmacy Cold Chain and Recall
title_th: การควบคุมลูกโซ่ความเย็นและการเรียกคืนยา
version: 1.0
effective: 2027-01-01
keywords: cold chain, fridge, ตู้เย็น, recall
---

# T-MMU-001 — Pharmacy Cold Chain / ลูกโซ่ความเย็น

Preface paragraph before any numbered section.

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Cold chain range / ช่วงอุณหภูมิ

Cold-chain items are stored at 2–8 °C in the pharmacy refrigerator.

ยาที่ต้องควบคุมอุณหภูมิเก็บในตู้เย็นเก็บยาที่ 2–8 องศาเซลเซียส

### 5.2 Lot recall / การเรียกคืนยา

Freeze the recalled lot in the ERP within 1 hour.

` + "```" + `
# not a heading

Dr. Inventory loss / Cr. Inventory
` + "```" + `

การเรียกคืนยาต้องระงับ lot ในระบบภายใน 1 ชั่วโมง

## 6. Records / บันทึก

Temperature logs are kept for 5 years.
`

func sampleTax() string {
	paragraph := strings.Repeat("Common input VAT is apportioned by the revenue ratio. ", 13) // ~700 runes
	return "\xef\xbb\xbf---\r\nid: T-TAX-001\r\ntitle: Mixed VAT\r\nversion: 2.1\r\neffective: 2027-01-01\r\n---\r\n\r\n" +
		"## 5. Procedure\n\n### 5.1 Apportionment\n\n" + strings.Repeat(paragraph+"\n\n", 7) +
		"## 8. Worked Examples\n\n### 8.1 Rule applies\n\nExempt ratio 9,250 bps means every satang of common input VAT is expense.\n"
}

func sampleFS() fstest.MapFS {
	return fstest.MapFS{
		"README.md":        {Data: []byte("# Pack guide, not a document\n")},
		"T-MMU-001.md":     {Data: []byte(sampleMMU)},
		"tax/T-TAX-001.md": {Data: []byte(sampleTax())},
		"notes.txt":        {Data: []byte("ignored")},
	}
}

func mustLoad(t *testing.T, fsys fs.FS) *Index {
	t.Helper()
	ix, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// assertCitations is the mandatory-citation proof: every chunk names its
// document and its text is byte-for-byte the cited lines of the cited file.
func assertCitations(t *testing.T, fsys fs.FS, ix *Index) {
	t.Helper()
	for _, c := range ix.chunks {
		cite := c.cite
		if cite.DocID == "" || cite.Title == "" || cite.Version == "" || cite.Effective == "" || cite.Section == "" || cite.Path == "" {
			t.Errorf("incomplete citation %+v", cite)
		}
		data, err := fs.ReadFile(fsys, cite.Path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), "\r\n", "\n"), "\n")
		if cite.StartLine < 1 || cite.EndLine < cite.StartLine || cite.EndLine > len(lines) {
			t.Fatalf("%s: bad line span %d-%d", cite.Path, cite.StartLine, cite.EndLine)
		}
		if want := strings.Join(lines[cite.StartLine-1:cite.EndLine], "\n"); c.text != want {
			t.Errorf("%s:%d-%d: passage differs from the cited lines", cite.Path, cite.StartLine, cite.EndLine)
		}
		if sum := sha256.Sum256([]byte(c.text)); cite.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("%s:%d: wrong passage hash", cite.Path, cite.StartLine)
		}
		if strings.TrimSpace(c.text) == "" || c.n == 0 {
			t.Errorf("%s:%d: empty chunk", cite.Path, cite.StartLine)
		}
	}
}

func TestLoadChunksBySectionWithExactCitations(t *testing.T) {
	fsys := sampleFS()
	ix := mustLoad(t, fsys)
	assertCitations(t, fsys, ix)

	var got []string
	for _, c := range ix.chunks {
		got = append(got, c.cite.DocID+" | "+c.cite.Section)
	}
	want := []string{
		"T-MMU-001 | T-MMU-001 — Pharmacy Cold Chain / ลูกโซ่ความเย็น",
		"T-MMU-001 | 5. Procedure / ขั้นตอนปฏิบัติ › 5.1 Cold chain range / ช่วงอุณหภูมิ",
		"T-MMU-001 | 5. Procedure / ขั้นตอนปฏิบัติ › 5.2 Lot recall / การเรียกคืนยา",
		"T-MMU-001 | 6. Records / บันทึก",
		"T-TAX-001 | 5. Procedure › 5.1 Apportionment",
		"T-TAX-001 | 5. Procedure › 5.1 Apportionment",
		"T-TAX-001 | 8. Worked Examples › 8.1 Rule applies",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sections:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	recall := ix.chunks[2]
	if !strings.HasPrefix(recall.text, "### 5.2 Lot recall") || !strings.Contains(recall.text, "# not a heading\n\nDr. Inventory loss") ||
		!strings.HasSuffix(recall.text, "ภายใน 1 ชั่วโมง") {
		t.Errorf("fenced block must stay inside its section:\n%s", recall.text)
	}
	if c := ix.chunks[0].cite; c.Title != "Pharmacy Cold Chain and Recall" || c.TitleTH == "" || c.Version != "1.0" || c.Path != "T-MMU-001.md" {
		t.Errorf("citation metadata %+v", c)
	}

	first, second := ix.chunks[4].cite, ix.chunks[5].cite
	if first.Path != "tax/T-TAX-001.md" || first.Version != "2.1" || second.StartLine != first.EndLine+2 {
		t.Errorf("long section must split at a blank line into adjacent spans: %d-%d then %d-%d", first.StartLine, first.EndLine, second.StartLine, second.EndLine)
	}
	if n := len([]rune(ix.chunks[4].text)); n < softChunkRunes || n > softChunkRunes+800 {
		t.Errorf("first split chunk has %d runes", n)
	}
}

func TestLoadFailsClosedOnUncitableDocuments(t *testing.T) {
	valid := "---\nid: X-1\ntitle: T\nversion: 1\neffective: 2027-01-01\n---\n\n## 1. A\n\nbody\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"empty corpus":       {map[string]string{"README.md": "# guide"}, "no documents"},
		"no front matter":    {map[string]string{"a.md": "## 1. A\n\nbody\n"}, "missing front matter"},
		"unclosed":           {map[string]string{"a.md": "---\nid: X-1\ntitle: T"}, "not closed"},
		"malformed line":     {map[string]string{"a.md": "---\nid X-1\n---\n"}, "key: value"},
		"missing id":         {map[string]string{"a.md": strings.Replace(valid, "id: X-1\n", "", 1)}, "needs id"},
		"missing title":      {map[string]string{"a.md": strings.Replace(valid, "title: T\n", "", 1)}, "needs title"},
		"missing version":    {map[string]string{"a.md": strings.Replace(valid, "version: 1\n", "", 1)}, "needs version"},
		"missing effective":  {map[string]string{"a.md": strings.Replace(valid, "effective: 2027-01-01\n", "", 1)}, "needs effective"},
		"headings only":      {map[string]string{"a.md": "---\nid: X-1\ntitle: T\nversion: 1\neffective: 2027-01-01\n---\n\n## 1. A\n\n### 1.1 B\n"}, "no content"},
		"duplicate id":       {map[string]string{"a.md": valid, "b.md": valid}, "duplicate document id X-1"},
		"one bad among good": {map[string]string{"a.md": valid, "b.md": "no front matter"}, "b.md: missing front matter"},
	} {
		fsys := fstest.MapFS{}
		for p, data := range tc.files {
			fsys[p] = &fstest.MapFile{Data: []byte(data)}
		}
		ix, err := Load(fsys)
		if err == nil || ix != nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Load = %v, %v; want error containing %q", name, ix, err, tc.want)
		}
	}
}
