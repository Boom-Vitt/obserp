package kbsec

import (
	"strings"
	"testing"
	"unicode"
)

// Item 271 F23: an HN, AN or ID behind an invisible character, a no-break space or full-width digits is removed.
func TestRedactReadsHiddenIdentifiers(t *testing.T) {
	const head, tail = "ผู้ป่วย ", " ค่ายา 128.50 บาท"
	for _, id := range []string{
		"HN 6612345", "H\u200bN 6612345", "HN\u00a06612345", "HN ６６１２３４５", "\ufeffHN-6612345", "x\u200bHN 6612345",
		"AN-6612345", "A\u200bN-6612345", "AN\u00a0-\u00a06612345", "บัตร １１０１７００２３０７０５", "โทร 081\u00a0234\u00a05678",
	} {
		got := Redact(head + id + tail)
		if !strings.HasPrefix(got, head) || !strings.HasSuffix(got, tail) || !strings.Contains(got, Redacted) ||
			strings.IndexFunc(got[len(head):len(got)-len(tail)], unicode.IsDigit) >= 0 {
			t.Errorf("Redact(%+q) = %+q", id, got)
		}
	}
}

// I05 (phi1): a company's tax ID is not personal data; a person's, a migrant's (000) and a DBD person-series one are.
func TestRedactKeepsCompanyTaxID(t *testing.T) {
	for _, id := range []string{"0105559012342", "0-1055-59012-34-2", "0102000100014", "๐๑๐๕๕๕๙๐๑๒๓๔๒"} {
		if got := Redact("บริษัท ตัวอย่าง จำกัด เลขประจำตัวผู้เสียภาษี " + id); !strings.Contains(got, id) {
			t.Errorf("company tax ID %s redacted: %q", id, got)
		}
	}
	for _, id := range []string{"1101700230705", "0009900000072", "0102000000036", "0105559012343"} {
		if got := Redact("เลขประจำตัวผู้เสียภาษี " + id); strings.Contains(got, id) {
			t.Errorf("tax ID %s kept: %q", id, got)
		}
	}
}

// Item 271 F23: the text as written is read too; folding "๑HN" to "1HN" loses the word boundary before HN.
func TestRedactReadsTextAsWritten(t *testing.T) {
	for _, s := range []string{"ข้อ๑HN 6612345", "ข้อ１HN 6612345"} {
		if got := Redact(s); strings.Contains(got, "6612345") {
			t.Errorf("Redact(%q) = %q, HN kept", s, got)
		}
	}
}

// I05: a phone number run into the next number can carry a juristic check digit; only a run laid out as one
// tax ID is kept.
func TestRedactPhoneIsNotCompanyTaxID(t *testing.T) {
	for _, s := range []string{"โทร 081-234-5678 154 ครั้ง", "ติดต่อ 0812345678 154"} {
		if got := Redact(s); strings.Contains(got, "5678") {
			t.Errorf("Redact(%q) = %q, phone kept", s, got)
		}
	}
}
