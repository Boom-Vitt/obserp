package phiguard_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// What Redact removes must match what Check reads (item 271 F23). The frozen integration copy is the floor for
// Check only (r271_differential_test.go); its Redact never read these spellings.
var redactGates = []struct {
	name   string
	check  func(string) error
	redact func(string) string
}{
	{"phiguard", func(s string) error { return phiguard.Check(phiguard.Field{Name: "text", Text: s}) }, phiguard.Redact},
}

// TestRedactRemovesWhatCheckReads: Check folds invisible characters, no-break spaces and Thai or full-width digits
// before it reads an HN or AN, so Redact must remove what Check reads there, and nothing around it.
func TestRedactRemovesWhatCheckReads(t *testing.T) {
	const head, tail = "ผู้ป่วย ", " ค่ายา 128.50 บาท"
	invisible := []string{"\u200b", "\u200c", "\u200d", "\u2060", "\ufeff", "\u00ad", // and every other default-ignorable mark:
		"\u200e", "\u2066", "\u034f", "\ufe0f", "\U000E0100", "\u180b", "\U000E0001"}
	spaces := []string{"\u00a0", "\u202f", "\u2007", "\u3000"}
	for _, g := range redactGates {
		fails := 0
		fail := func(format string, args ...any) {
			if fails++; fails <= 20 {
				t.Errorf(g.name+": "+format, args...)
			}
		}
		for _, prefix := range []string{"HN", "AN"} {
			for _, sep := range append(append([]string{}, invisible...), spaces...) {
				hidden := !strings.Contains(strings.Join(spaces, ""), sep)
				for _, pos := range []string{"before", "inside", "between"} {
					for _, lead := range []string{"", "x", "5", "ก"} {
						for _, digits := range []string{"6612345", "６６１２３４５", "๖๖๑๒๓๔๕"} {
							id := prefix + " " + digits
							switch pos {
							case "before":
								id = sep + id
							case "inside":
								id = prefix[:1] + sep + prefix[1:] + " " + digits
							case "between":
								id = prefix + sep + digits
							}
							s := head + lead + id + tail
							blocked := g.check(s) != nil
							if (lead == "" || lead == "ก" || pos == "before") && (hidden || pos != "inside") && !blocked {
								fail("Check passes %+q", s)
							}
							got := g.redact(s)
							if !strings.HasPrefix(got, head+lead) || !strings.HasSuffix(got, tail) {
								fail("Redact changed the text around the ID: %+q -> %+q", s, got)
								continue
							}
							if g.check(got) != nil {
								fail("Check refuses Redact(%+q) = %+q", s, got)
							}
							if mid := got[len(head+lead) : len(got)-len(tail)]; blocked && strings.IndexFunc(mid, unicode.IsDigit) >= 0 {
								fail("Redact left the ID: %+q -> %+q", s, got)
							}
						}
					}
				}
			}
		}
		if fails > 20 {
			t.Errorf("%s: %d more", g.name, fails-20)
		}
	}
}

// The three demo-pack documents the gate holds are held by these rules, on purpose (commander, item 271): the
// 000 series is the migrant-person series, and an HN printed on an incident report is patient data.
func TestDemoPackHoldsAreCorrect(t *testing.T) {
	for _, c := range []struct {
		doc, rule string
		field     phiguard.Field
	}{
		{"TI-00020.pdf.png buyer", phiguard.RuleThaiNationalID, phiguard.Field{Name: "ocr_text", Text: "เลขประจำตัวผู้เสียภาษีผู้ซื้อ: 0009900009991"}},
		{"receipt.png vision taxId", phiguard.RuleThaiNationalID, phiguard.Field{Name: "vision_fields", Text: `{"vendor":"บริษัท ตัวอย่างไอที จำกัด","taxId":"0009900000072","totalSatang":12057991}`}},
		{"IR-2569-0030.pdf.png", phiguard.RuleHospitalNumber, phiguard.Field{Name: "ocr_text", Text: "ผู้ป่วยที่เกี่ยวข้อง: HN DEMO-HN-000197"}},
	} {
		if err := phiguard.Check(c.field); err == nil || !strings.Contains(err.Error(), c.rule) {
			t.Errorf("%s: Check = %v, want a %s hold", c.doc, err, c.rule)
		}
	}
}

// A2, review 1: a JSON reply is read decoded and as written, and held if either holds, so a receipt's "Tax ID"
// written as an escaped break holds its number as a raw document part does (commander: the receipt.png hold
// is correct).
func TestJSONReplyReadsEscapedBreakBeforeTaxLabel(t *testing.T) {
	reply := func(text string) int {
		h := phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"text": text})
		})
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "/api/v2/ai/ocr/scan", nil))
		return rec.Code
	}
	receipt := "ใบเสร็จรับเงิน ร้านป้าแดง\nTax ID: 3109900123453\nข้าวสาร 1 ถุง 250.00 บาท"
	if code := reply(receipt); code != http.StatusUnprocessableEntity {
		t.Errorf("receipt reply = %d, want 422", code)
	}
	if code := reply("เลขบัตรประชาชน 3109900123453"); code != http.StatusUnprocessableEntity {
		t.Errorf("citizen ID reply = %d, want 422", code)
	}
	raw, _ := json.Marshal(map[string]string{"text": receipt})
	if phiguard.Check(phiguard.Field{Name: "part", Text: string(raw)}) == nil {
		t.Error("a document part written as JSON must stay strict (r10 A1)")
	}
}

// TestRedactRemovesHiddenCitizenIDs: a labelled citizen ID hidden by a unicode dash, a no-break space beside a
// space, a bidi mark or an isolate is refused by Check and must be removed by Redact (item 271 F23).
func TestRedactRemovesHiddenCitizenIDs(t *testing.T) {
	for _, g := range redactGates {
		for _, in := range []string{
			"เลขบัตรประชาชน 1\u20131017\u201300230\u201370\u20138",
			"เลขบัตรประชาชน 1\u00a0 1017 00230 70 8",
			"เลขบัตรประชาชน 1\u200e101700230708",
			"เลขบัตรประชาชน 1\u2066101700230708",
			"ผู้ป่วย H\u200eN 6612345",
		} {
			if g.check(in) == nil {
				t.Errorf("%s: Check(%q) passed", g.name, in)
			}
			out := g.redact(in)
			if g.check(out) != nil || strings.Contains(strings.Map(func(r rune) rune {
				if r < '0' || r > '9' {
					return -1
				}
				return r
			}, out), "6612345") || strings.Contains(out, "70") {
				t.Errorf("%s: Redact(%q) = %q", g.name, in, out)
			}
		}
	}
}
