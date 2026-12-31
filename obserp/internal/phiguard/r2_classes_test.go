package phiguard_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Item 271 review 2: each finding is a class, each class a table of forms run through every place that screens
// text (Check, a text and a JSON reply, an SQL argument, a row), with a table of business text that must pass.

func replyCode(contentType, body string) int {
	h := phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write([]byte(body))
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v2/x", nil))
	return rec.Code
}

// gates reports, per place, whether it holds s.
func gates(s string) map[string]bool {
	j, _ := json.Marshal(map[string]string{"text": s})
	_, execErr := phiguard.Exec(context.Background(), okExecer{}, "insert into t values ($1)", s)
	return map[string]bool{
		"Check":        held(s),
		"Respond text": replyCode("text/plain", s) == http.StatusUnprocessableEntity,
		"Respond JSON": replyCode("application/json", string(j)) == http.StatusUnprocessableEntity,
		"Exec":         execErr != nil,
		"ScreenRow":    phiguard.ScreenRow(s) != nil,
	}
}

// mustHold: every place holds s, and Redact leaves nothing Check holds (Redact is never narrower than Check).
func mustHold(t *testing.T, class, s string) {
	t.Helper()
	for gate, h := range gates(s) {
		if !h {
			t.Errorf("%s: %s passed %+q", class, gate, s)
		}
	}
	if got := phiguard.Redact(s); held(got) {
		t.Errorf("%s: Redact(%+q) = %+q, still held", class, s, got)
	}
}

// mustPass: no place holds s and Redact keeps it byte for byte.
func mustPass(t *testing.T, class, s string) {
	t.Helper()
	for gate, h := range gates(s) {
		if h {
			t.Errorf("%s: %s held %+q", class, gate, s)
		}
	}
	if got := phiguard.Redact(s); got != s {
		t.Errorf("%s: Redact(%+q) = %+q, want it unchanged", class, s, got)
	}
}

// Class 1: a mask never changes text outside the identifier. For every identifier, separator and following
// amount, date or code, the text before and after the masked span is the input byte for byte.
func TestR2MaskKeepsTextOutsideTheIdentifier(t *testing.T) {
	const head = "ใบแจ้งหนี้ "
	ids := []string{"AN 651187", "AN: 651187", "HN 6612345", "H.N. 6612345", "HN: 651187", "เลขที่ผู้ป่วย 6612345",
		"เลขประจำตัวประชาชน 1101700230708", "6612345/67", "1101700230708"}
	seps := []string{" ", " ", " ", " ", " ", "　", "  "}
	tails := []string{"128.50 บาท", "1,280.50 บาท", "128 บาท", "12/12/2569", "12.12.69", "12 ธ.ค. 69", "INV-2026-001", "๑๒๘ บาท"}
	for _, id := range ids {
		for _, sep := range seps {
			for _, tail := range tails {
				s := head + id + sep + tail
				if !held(s) {
					t.Errorf("Check(%+q) passed", s)
					continue
				}
				got := phiguard.Redact(s)
				mid, ok := strings.CutPrefix(got, head)
				if ok {
					mid, ok = strings.CutSuffix(mid, sep+tail)
				}
				if !ok || !strings.Contains(mid, "[REDACTED_") || strings.ContainsAny(mid, "0123456789๐๑๒๓๔๕๖๗๘๙") {
					t.Errorf("Redact(%+q) = %+q", s, got)
				}
			}
		}
	}
	// An admission number before a number that is not one: the first is held and masked, the second kept. The
	// masked text may stay held ("[REDACTED_HN] 12345" reads as a label and a number): refused, never altered.
	for gate, h := range gates("AN 651187 12345 บาท") {
		if !h {
			t.Errorf("class 1: %s passed", gate)
		}
	}
	if got := phiguard.Redact("AN 651187 12345 บาท"); got != "[REDACTED_HN] 12345 บาท" {
		t.Errorf("Redact = %+q, want the amount kept", got)
	}
	mustPass(t, "class 1", "ใบแจ้งหนี้ INV-2026-001 128.50 บาท 12/12/2569")
}

// Class 2: a format character or a Thai digit can break a word and join a label at once.
func TestR2MarksAndThaiDigitsBreakAndJoin(t *testing.T) {
	for _, s := range []string{
		"x​H​N 6612345",
		"a​b​H​N 6612345",
		"x⁠H‍N 6612345",
		"x­H­N 6612345",
		"x​A​N 651187",
		"๑AN ๖๖๑๒๓๔๕",
		"๑AN 6612345",
		"ผู้ป่วย x​H​N 6612345 ค่ายา 128.50 บาท",
	} {
		mustHold(t, "class 2", s)
	}
	if got := phiguard.Redact("๑AN ๖๖๑๒๓๔๕ ค่ายา"); got != "๑[REDACTED_HN] ค่ายา" {
		t.Errorf("Redact = %+q", got)
	}
	// More joints in one word than the gate reads both ways: held, fail closed.
	if s := "a​b​c​d​e​f​g​h​i​H​N 6612345"; !held(s) {
		t.Errorf("Check(%+q) passed", s)
	}
	for _, s := range []string{
		"JOHN 6612345",
		"PLAN๖๖๑๒๓๔๕ ชิ้น",
		"ราคา​สินค้า​รวม 6612345",
		"con­tin­uous 6612345 units",
	} {
		mustPass(t, "class 2", s)
	}
}

// Class 3: a tax label exempts a company's number, never one the migrant rule names a person's.
func TestR2TaxLabelNeverExemptsAPerson(t *testing.T) {
	for _, s := range []string{
		"Tax ID 0009900000072",
		"Tax ID: ๐๐๐๙๙๐๐๐๐๐๐๗๒",
		"เลขประจำตัวผู้เสียภาษี 0009900000072",
		"ใบกำกับภาษี\nTax ID 0009900000072 ยอด 1,280.50 บาท",
	} {
		mustHold(t, "class 3", s)
	}
	for _, s := range []string{
		"Tax ID 0105559012342",
		"เลขประจำตัวผู้เสียภาษี 0105559012342 ยอด 1,280.50 บาท",
	} {
		mustPass(t, "class 3", s)
	}
}

// Class 4: Redact masks every identifier Check holds, whatever separates its digits.
func TestR2RedactCoversCheck(t *testing.T) {
	for _, s := range []string{
		"6612345/67",
		"ผู้ป่วย 6612345/67 ค่ายา",
		"เลขบัตรประชาชน 1.1017.00230.70.8",
		"เลขบัตรประชาชน 1 1017 00230 70 8",
		"1-1017-00230-70-8 ค่ายา 128.50 บาท",
		"1101700230708",
	} {
		mustHold(t, "class 4", s)
	}
	got := phiguard.Redact("ผู้ป่วย 6612345/67 ค่ายา 128.50 บาท")
	if got != "ผู้ป่วย [REDACTED_HN] ค่ายา 128.50 บาท" {
		t.Errorf("Redact = %+q", got)
	}
}

// A long run of numbers holding an ID (a flattened table, a log line) is masked whole and quickly: the fewest-groups
// search reads Check once per window and took minutes on a 10 KB line (item 271 review 2, self-review).
func TestR2RedactLongRunIsQuick(t *testing.T) {
	s := "ค่า " + strings.Repeat("12 ", 1600) + "1 1017 00230 70 8" + strings.Repeat(" 12", 1600) + " บาท"
	done := make(chan string, 1)
	go func() { done <- phiguard.Redact(s) }()
	select {
	case got := <-done:
		if got != "ค่า [REDACTED_ID] บาท" {
			t.Errorf("Redact = %.60q…, want the whole run masked", got)
		}
	case <-time.After(time.Second):
		t.Fatal("Redact took over a second on a 10 KB run of numbers")
	}
}

// Class 5: JSON is read with its escapes decoded and each value beside its key, on every path that reads JSON.
func TestR2JSONKeysAndEscapes(t *testing.T) {
	ctx := context.Background()
	for _, body := range []string{
		"{\"text\":\"\x5cu0036612345/67\"}",
		`{"AN":"651187"}`,
		`{"AN":651187}`,
		`{"x":{"AN":["651187"]}}`,
		`{"patient":{"hn":"6612345"}}`,
	} {
		if code := replyCode("application/json", body); code != http.StatusUnprocessableEntity {
			t.Errorf("Respond %s = %d, want 422", body, code)
		}
		if _, err := phiguard.Exec(ctx, okExecer{}, "insert into t values ($1)", json.RawMessage(body)); err == nil {
			t.Errorf("Exec %s passed", body)
		}
		if phiguard.ScreenRow(json.RawMessage(body)) == nil {
			t.Errorf("ScreenRow %s passed", body)
		}
	}
	for _, body := range []string{
		`{"invoice":"INV-2026-001","amount":"1280.50","date":"2026-12-12"}`,
		`{"qty":651187,"unit":"ชิ้น"}`,
		`{"PLAN":"651187"}`,
		`{"lines":[{"sku":"A-12","qty":3},{"sku":"B-7","qty":651187}]}`,
	} {
		if code := replyCode("application/json", body); code != http.StatusOK {
			t.Errorf("Respond %s = %d, want 200", body, code)
		}
		if _, err := phiguard.Exec(ctx, okExecer{}, "insert into t values ($1)", json.RawMessage(body)); err != nil {
			t.Errorf("Exec %s: %v", body, err)
		}
	}
}

// Class 6 (text): a DICOM header field is a sign with or without its colon.
func TestR2MedicalOverlayFields(t *testing.T) {
	for _, s := range []string{
		"Patient ID: 6612345\nStudy Date 20261212",
		"Patient ID 6612345\nStudy Date: 20261212",
		"Accession 12345\nStudy Time 101500",
	} {
		if !phiguard.MedicalOverlay(s) {
			t.Errorf("MedicalOverlay(%q) = false", s)
		}
	}
	for _, s := range []string{
		"Study Date for the audit: see attached\nPatient ID card holder",
		"ใบเสร็จรับเงิน Study Date ไม่ระบุ",
	} {
		if phiguard.MedicalOverlay(s) {
			t.Errorf("MedicalOverlay(%q) = true", s)
		}
	}
}
