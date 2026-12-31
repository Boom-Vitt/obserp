package phiguard_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

type okExecer struct{}

func (okExecer) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return driver.RowsAffected(1), nil
}

func held(s string) bool { return phiguard.Check(phiguard.Field{Name: "text", Text: s}) != nil }

// Item 271 review 1: one set of readings serves Check, Redact and the guarded paths. A mark the build gate kept
// as a boundary beside one it dropped, a supplementary variation selector, a digit written in Thai and an AN
// glued to its number or behind a short one are read by all of them.
func TestReview1ReadingsAreShared(t *testing.T) {
	for _, s := range []string{
		"x\u200eH\u200bN 6612345",
		"H\U000E0100N 6612345",
		"x\u200eH\u200bN Tax ID 1101700230708", // the same marks hide the HN label before a tax ID
	} {
		if !held(s) {
			t.Errorf("Check(%+q) passed", s)
		}
	}
	for _, s := range []string{
		"ผู้ป่วย ๑HN 6612345 ค่ายา",
		"ผู้ป่วย AN6612345 ค่ายา",
		"ผู้ป่วย AN 12-AN 651187 ค่ายา",
		"ผู้ป่วย x\u200eH\u200bN 6612345 ค่ายา",
		"ผู้ป่วย H\U000E0100N 6612345 ค่ายา",
		"ผู้ป่วย H%E2%80%8BN 6612345 ค่ายา",
	} {
		if !held(s) {
			t.Errorf("Check(%+q) passed", s)
		}
		got := phiguard.Redact(s)
		if held(got) || strings.Contains(got, "6612345") || strings.Contains(got, "651187") ||
			!strings.HasPrefix(got, "ผู้ป่วย ") || !strings.HasSuffix(got, " ค่ายา") {
			t.Errorf("Redact(%+q) = %+q", s, got)
		}
	}
}

// Review 1: JSON is read as written and decoded, held if either holds, on every path that reads it decoded: a
// json.RawMessage column and an application/json or problem+json reply. Invalid UTF-8 holds.
func TestReview1JSONIsReadRawAndDecoded(t *testing.T) {
	ctx := context.Background()
	reply := func(contentType, body string) int {
		h := phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write([]byte(body))
		})
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "/api/v2/x", nil))
		return rec.Code
	}
	receipt, _ := json.Marshal(map[string]string{"text": "receipt\nTax ID: 0009900000072"})
	for name, body := range map[string]string{"receipt": string(receipt), "invalid UTF-8": `{"text":"a` + "\xff" + `b"}`} {
		if _, err := phiguard.Exec(ctx, okExecer{}, "insert into t values ($1)", json.RawMessage(body)); err == nil {
			t.Errorf("json.RawMessage %s: Exec passed", name)
		}
		for _, ct := range []string{"application/json", "application/problem+json"} {
			if code := reply(ct, body); code != http.StatusUnprocessableEntity {
				t.Errorf("%s %s: reply = %d, want 422", ct, name, code)
			}
		}
	}
	clean, _ := json.Marshal(map[string]string{"text": "receipt\nทั้งหมด 250.00 บาท"})
	if code := reply("application/json", string(clean)); code != http.StatusOK {
		t.Errorf("clean JSON reply = %d, want 200", code)
	}
	const hn = "x\u200eH\u200bN 6612345"
	if _, err := phiguard.Exec(ctx, okExecer{}, "insert into t values ($1)", hn); err == nil {
		t.Errorf("Exec(%+q) passed", hn)
	}
	if code := reply("text/plain", hn); code != http.StatusUnprocessableEntity {
		t.Errorf("reply %+q = %d, want 422", hn, code)
	}
}
