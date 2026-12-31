package phiguardtest

import (
	"fmt"
	"strings"
)

// The r10 differential tables. A row the integration gate (package integrationgate) refuses must be
// refused at every store and send point; a later finding is one more entry in these lists, not new code.

var (
	// diffLabels are the detection labels a name or part can carry, in the spellings people write.
	diffLabels = []string{"HN", "AN", "H.N.", "A.N.", "hn", "Hn", "ID", "National ID", "Patient",
		"บัตรประชาชน", "เลขประจำตัวประชาชน", "ผู้ป่วย", "คนไข้"}
	// diffGlues are written right after the label, or right before it, with no space.
	diffGlues = []string{"", "เดิม", "ใหม่", "old", "x", "2"}
	// diffSeps join the label to the number: every path and word separator, a folder path, and a
	// literal backslash escape as a Windows or JSON writer leaves it.
	diffSeps = []string{" ", "/", `\`, ":", "_", "-", ".", `\notes\reports\`, "/notes/reports/",
		`\records\tmp\`, `\n`, `\r`, `\t`, `\\n`}
	diffTails = []string{"Tax ID 1101700230708", "เลขประจำตัวผู้เสียภาษี 1101700230708", "651187",
		"1101700230708", "TaxID1101700230708"}

	// pairLabels are written twice in a row, a short first value then the real one (r11 review: in
	// "AN 12-AN 651187.png" the scanner ate the next "A" while it dropped "AN 12", so the real AN was missed).
	pairLabels = []string{"HN", "AN", "H.N.", "A.N.", "hn", "an", "เลขบัตรประชาชน", "บัตรประชาชน",
		"เลขประจำตัวประชาชน", "เลขที่ผู้ป่วยนอก", "Tax ID", "T.I.N", "TIN", "เลขประจำตัวผู้เสียภาษี"}
	// pairShorts are first values too short to be an identifier.
	pairShorts = []string{"1", "12", "123", "12345", "๑๒"}
	// pairSeps join a label to its value; pairJoins join the first labelled value to the second.
	pairSeps  = []string{"", " ", ":", ": ", "#", "-", "_", "."}
	pairJoins = []string{"", " ", "-", "_", ".", "/", ":", "#", "=", ",", ", ", " - ", "(", ")", "\n", `\n`, "\t", `\`}
)

// pairValue is the real value written after a label: an HN or AN, else a 13-digit person ID.
func pairValue(label string) string {
	if strings.Contains(label, "ผู้ป่วย") || len(strings.Trim(strings.ToUpper(label), "HAN.")) == 0 {
		return "651187"
	}
	return "1101700230708"
}

// PairedRows is every label twice in a row, a short first value and every separator and join, then
// every label after every other with a space or a dash. File names and OCR text read them.
func PairedRows() []string {
	var out []string
	for _, label := range pairLabels {
		for _, short := range pairShorts {
			for _, sep := range pairSeps {
				for _, join := range pairJoins {
					out = append(out, label+sep+short+join+label+sep+pairValue(label))
				}
			}
			for _, next := range pairLabels {
				for _, join := range []string{" ", "-"} {
					out = append(out, label+" "+short+join+next+" "+pairValue(next))
				}
			}
		}
	}
	return out
}

// ReviewNames are the reviewer's three file names, word for word.
func ReviewNames() []string {
	return []string{"HNเดิม Tax ID 1101700230708.txt", "ANเดิม Tax ID 1101700230708.txt",
		`บัตรประชาชน\notes\reports\Tax ID 1101700230708.txt`}
}

// DiffNames is every label, glued either side, joined by every separator to every number, as a .txt
// file name, plus ReviewNames.
func DiffNames() []string {
	out := ReviewNames()
	for _, label := range diffLabels {
		for _, sep := range diffSeps {
			for _, tail := range diffTails {
				for _, glue := range diffGlues {
					out = append(out, label+glue+sep+tail+".txt")
					if glue != "" {
						out = append(out, glue+label+sep+tail+".txt")
					}
				}
			}
		}
	}
	for _, row := range PairedRows() {
		out = append(out, row+".txt")
	}
	return out
}

// MustPassNames are business file names both gates let through.
func MustPassNames() []string {
	return append([]string{"Tax ID 0105559012342.txt", "Tax ID 3109900123453.txt",
		`notes\reports\Tax ID 3109900123453.txt`, "invoices/2026/Tax ID 3109900123453.txt",
		"ร้านป้าแดง เลขประจำตัวผู้เสียภาษี 3109900123453.txt", "ANNUAL report 2026.txt",
		"Hnin notes 2026.txt", "ใบเสนอราคา 500 บาท.txt", `C:\reports\summary 2026-12.txt`,
		"บริษัท ตัวอย่าง จำกัด Tax ID 0105559012342.txt"}, pairedShortRows(".txt")...)
}

// pairedShortRows are paired labels whose values are both too short to be an identifier: the r11 resume
// must not turn them into one.
func pairedShortRows(ext string) []string {
	var out []string
	for _, label := range []string{"AN", "A.N."} { // HN and "an:" read short numbers as patient numbers in both gates
		for _, join := range []string{"-", " ", "/", ":", "_", ", "} {
			out = append(out, label+" 12"+join+label+" 34"+ext, label+":1"+join+label+":2345"+ext)
		}
	}
	return out
}

// DiffPartTexts are texts a document part (body, header, footer, drawing title or alt text, link)
// can carry: the reviewer's, and the name table's labelled numbers.
func DiffPartTexts() []string {
	out := []string{"HN 651187", "AN 651187", "HN: 651187", "HNเดิม 651187", "บัตรประชาชน 1101700230708",
		"HNเดิม Tax ID 1101700230708", "ANเดิม Tax ID 1101700230708", "ID 1101700230708",
		"Patient: Somchai Jaidee", "ผู้ป่วย นายสมชาย ใจดี", "4111 1111 1111 1111"}
	for _, label := range []string{"HN", "AN", "บัตรประชาชน"} {
		for _, glue := range []string{"เดิม", "old"} {
			out = append(out, fmt.Sprintf("%s%s Tax ID 1101700230708", label, glue))
		}
	}
	return out
}

// MustPassPartTexts are part texts both gates let through.
func MustPassPartTexts() []string {
	return append([]string{"Picture 1", "โลโก้บริษัท", "Tax ID 0105559012342", "ใบเสนอราคา 500 บาท",
		"บริษัท ตัวอย่าง จำกัด เลขประจำตัวผู้เสียภาษี 3109900123453"}, pairedShortRows("")...)
}
