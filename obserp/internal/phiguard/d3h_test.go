package phiguard_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

func refused(text string) bool {
	return phiguard.Check(phiguard.Field{Name: "text", Text: text}) != nil
}

// D3h class A: every label the detector reads as a patient or ID label also cancels the tax-ID
// exemption, so "H.N. Tax ID <national ID>" is refused like "HN Tax ID <national ID>".
func TestTaxIDExemptionCancelledByEveryDetectionLabel(t *testing.T) {
	labels := []string{
		"HN", "H.N.", "H.N", "hn", "h.n.", "Hospital Number", "AN", "A.N.", "A.N",
		"เลขที่ผู้ป่วยนอก", "เลขผู้ป่วยใน", "เลขที่เวชระเบียน", "เลขเวชระเบียน", "เลขประจำตัวผู้ป่วย", "รหัสผู้ป่วย",
		"ผู้ป่วย", "คนไข้", "คนป่วย", "บัตรประชาชน", "เลขประจำตัวประชาชน", "National ID", "NATIONAL_ID", "Citizen ID", "Patient",
	}
	for _, label := range labels {
		for _, form := range []string{"%s Tax ID 1101700230708", "%s: Tax ID 1101700230708", "%s\tเลขประจำตัวผู้เสียภาษี 1101700230708"} {
			text := strings.Replace(form, "%s", label, 1)
			if !refused(text) {
				t.Errorf("passed: %q", text)
			}
		}
	}
	// Must pass: a taxpayer's labelled number with no patient label on its line or the line before.
	for _, text := range []string{
		"Tax ID 1101700230708", "เลขประจำตัวผู้เสียภาษี 3109900123453", "บริษัท ตัวอย่าง จำกัด\nTax ID: 3109900123453",
		"Invoice RC-77\n\nเลขประจำตัวผู้เสียภาษีอากร 3109900123453", "Please enter a Tax ID 3109900123453",
	} {
		if refused(text) {
			t.Errorf("refused: %q", text)
		}
	}
}

// D3h class E: the verdict does not depend on how a line break is written. A label on the line before
// a tax-labelled national ID ("NATIONAL_ID", break, "Tax ID 1101700230708") is refused raw, as CRLF,
// after a blank line, as JSON and as JSON inside JSON.
func TestTaxIDExemptionSameVerdictInEveryEncoding(t *testing.T) {
	for _, prev := range []string{"NATIONAL_ID", "HN", "H.N.", "ผู้ป่วย", "Patient"} {
		raw := prev + "\nTax ID 1101700230708"
		once, _ := json.Marshal(raw)
		twice, _ := json.Marshal(string(once))
		obj, _ := json.Marshal(map[string]string{"text": raw})
		for _, text := range []string{raw, strings.ReplaceAll(raw, "\n", "\r\n"), strings.ReplaceAll(raw, "\n", "\n\n"),
			strings.ReplaceAll(raw, "\n", "\n \t\n"), string(once), string(twice), string(obj)} {
			if !refused(text) {
				t.Errorf("passed: %q", text)
			}
		}
	}
}

// D3h: Redact runs on every kept label, such as a folder name. It masks an admission number followed by a
// word ("AN 651187-scan.png") and never panics on any corpus row.
func TestRedactNeverPanicsOnCorpus(t *testing.T) {
	for _, row := range append(phiguardtest.Blocked(), phiguardtest.Allowed()...) {
		for _, text := range []string{row.Text, row.Text + "-scan.png", "folder " + row.Text + "/x"} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s: Redact(%q) panicked: %v", row.Name, text, r)
					}
				}()
				_ = phiguard.Redact(text)
			}()
		}
	}
	if got := phiguard.Redact("AN 651187-scan.png"); strings.Contains(got, "651187") || !strings.HasSuffix(got, "-scan.png") {
		t.Errorf("Redact(AN 651187-scan.png) = %q", got)
	}
}
