package datafactory

import "testing"

// Item 271 F23: a session keeps text through Redact, which must remove an AN or HN that Check reads behind an
// invisible character, a no-break space or Thai or full-width digits.
func TestRedactRemovesHiddenAdmissionNumbers(t *testing.T) {
	const want = "ผู้ป่วย [REDACTED_HN] ค่ายา 128.50 บาท"
	for _, id := range []string{
		"AN 6612345", "AN\u00a06612345", "AN ๖๖๑๒๓๔๕", "AN ６６１２３４５", "A\u200bN 6612345", "AN\u200b6612345", "H\u200bN 6612345",
	} {
		if got := Redact("ผู้ป่วย " + id + " ค่ายา 128.50 บาท"); got != want {
			t.Errorf("Redact(%+q) = %+q, want %+q", id, got, want)
		}
	}
}
