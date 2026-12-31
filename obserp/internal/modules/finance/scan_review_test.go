package finance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/localai"
)

// Made-up receipts: 1234567890121 passes the check digit on purpose, 1234567890122 fails it.
const scanHeader = "ร้านทดสอบ\nเลขประจำตัวผู้เสียภาษี "

func TestReviewedExpenseRequiresChatVerifier(t *testing.T) {
	now := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	actor := makeFinanceOrgActor(t, now, "22222222-2222-4222-8222-222222222222", erpwire.Accountant, "expenses:access", "expenses:create")
	store := &stubRWFinanceStore{rows: map[string][]erpwire.Row{}}
	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
	for _, tc := range []struct{ id, result string }{
		{"0b4c7a7e-2d1f-8c55-9a51-5d7b0f3c9e10", `{"raw_text":"Office receipt"}`},
		{"0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e11", `{"raw_text":"Office receipt","chat_ocr_binding":{}}`},
	} {
		store.rows["agent_ocr_results"] = []erpwire.Row{{"id": tc.id, "org_id": actor.OrgID(), "user_id": actor.UserID(), "result": json.RawMessage(tc.result)}}
		body := fmt.Sprintf(`{"claim_no":"RC-01","category":"Office","reviewed_receipt":{"scan_id":%q,"spent_on":"2026-12-01","total_satang":107000}}`, tc.id)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v2/finance/expenses", strings.NewReader(body)))
		if w.Code != http.StatusNotFound || store.writeCalls.Load() != 0 {
			t.Errorf("unverified chat receipt: status=%d writes=%d", w.Code, store.writeCalls.Load())
		}
	}
}

func TestExpenseFromFlaggedScanNeedsReview(t *testing.T) {
	now := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	org := "22222222-2222-4222-8222-222222222222"
	actor := makeFinanceOrgActor(t, now, org, erpwire.Accountant, "expenses:access", "expenses:create")
	store := &stubRWFinanceStore{rows: map[string][]erpwire.Row{}}
	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actor, nil
	}, func() time.Time { return now })

	scans := map[string]string{
		"wrong VAT":       scanHeader + "1234567890121\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 80.00\nรวมทั้งสิ้น 1,080.00 บาท",
		"wrong ID":        scanHeader + "1234567890122\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,070.00 บาท",
		"wrong total":     scanHeader + "1234567890121\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,170.00 บาท",
		"impossible date": scanHeader + "1234567890121\nวันที่ 31/02/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,070.00 บาท",
		"clean":           scanHeader + "1234567890121\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,070.00 บาท",
	}
	ids := map[string]string{}
	for i, name := range []string{"wrong VAT", "wrong ID", "wrong total", "impossible date", "clean"} {
		// Stored the way POST /api/v2/ai/ocr/scan saves it.
		f, warnings := localai.ParseFallbackFields(scans[name], nil)
		result := map[string]any{"fields": f, "raw_text": scans[name]}
		if flags := localai.FieldFlags(f, f, scans[name], warnings, now); len(flags) > 0 {
			result["field_flags"] = flags
		}
		raw, _ := json.Marshal(result)
		ids[name] = "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e1" + string(rune('0'+i))
		store.rows["agent_ocr_results"] = append(store.rows["agent_ocr_results"], erpwire.Row{
			"id": ids[name], "org_id": org, "user_id": actor.UserID(), "result": json.RawMessage(raw),
		})
	}

	claims := 0
	post := func(name string, receipt map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		claims++
		receipt["scan_id"] = ids[name]
		body, _ := json.Marshal(map[string]any{"claim_no": fmt.Sprintf("RC-%02d", claims), "category": "ค่าวัสดุ", "reviewed_receipt": receipt})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v2/finance/expenses", bytes.NewReader(body)))
		return rec
	}
	expenses := func() int { return len(store.rows["expenses"]) }

	cases := []struct {
		name, flag           string
		unhandled, corrected map[string]any
		wrongFix             map[string]any
		wrongFixFlag         string
		// The value the reviewer confirmed (unhandled's, or the printed one when unhandled omits it),
		// then a save that edits that field afterwards: the confirmation no longer covers it.
		value  string
		edited map[string]any
	}{
		{"wrong VAT", "vatSatang",
			map[string]any{"spent_on": "2026-12-01", "total_satang": 108000},
			map[string]any{"spent_on": "2026-12-01", "total_satang": 107000, "vat_satang": 7000},
			map[string]any{"spent_on": "2026-12-01", "total_satang": 108000, "vat_satang": 7000}, "totalSatang",
			"8000", map[string]any{"spent_on": "2026-12-01", "total_satang": 108500, "vat_satang": 8500}},
		{"wrong ID", "taxId",
			map[string]any{"spent_on": "2026-12-01", "total_satang": 107000},
			map[string]any{"spent_on": "2026-12-01", "total_satang": 107000, "tax_id": "1-2345-67890-12-1"},
			map[string]any{"spent_on": "2026-12-01", "total_satang": 107000, "tax_id": "1234567890123"}, "taxId",
			"1-2345-67890-12-2", map[string]any{"spent_on": "2026-12-01", "total_satang": 107000, "tax_id": "1234567890123"}},
		{"wrong total", "totalSatang",
			map[string]any{"spent_on": "2026-12-01", "total_satang": 117000},
			map[string]any{"spent_on": "2026-12-01", "total_satang": 107000},
			map[string]any{"spent_on": "2026-12-01", "total_satang": 117500}, "totalSatang",
			"117000", map[string]any{"spent_on": "2026-12-01", "total_satang": 117500}},
		// No date on this scan can be read, so the claim's date is the reviewer's correction and is
		// checked again: a date in the future is not a fix.
		{"impossible date", "date",
			map[string]any{"spent_on": "2026-12-31", "total_satang": 107000},
			map[string]any{"spent_on": "2026-12-01", "total_satang": 107000},
			map[string]any{"spent_on": "2027-02-28", "total_satang": 107000}, "date",
			"2026-12-31", map[string]any{"spent_on": "2027-02-28", "total_satang": 107000}},
	}
	for _, c := range cases {
		editedAfter := map[string]any{"confirmed_flags": map[string]string{c.flag: c.value}}
		for k, v := range c.edited {
			editedAfter[k] = v
		}
		for _, refused := range []struct {
			receipt map[string]any
			flag    string
		}{{c.unhandled, c.flag}, {c.wrongFix, c.wrongFixFlag}, {editedAfter, c.flag}} {
			before := expenses()
			rec := post(c.name, refused.receipt)
			var resp struct {
				Error   string            `json:"error"`
				Message string            `json:"message"`
				Fields  map[string]string `json:"fields"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if rec.Code != http.StatusUnprocessableEntity || resp.Error != "review_required" || resp.Fields[refused.flag] == "" || resp.Message == "" || expenses() != before {
				t.Fatalf("%s: submit %v got %d %s (want 422 on %s, no insert)", c.name, refused.receipt, rec.Code, rec.Body.String(), refused.flag)
			}
			if strings.Contains(rec.Body.String(), "1234567890") {
				t.Fatalf("%s: refusal repeats the ID: %s", c.name, rec.Body.String())
			}
		}
		confirmed := map[string]any{"confirmed_flags": map[string]string{c.flag: c.value}}
		for k, v := range c.unhandled {
			confirmed[k] = v
		}
		for label, ok := range map[string]map[string]any{"confirmed": confirmed, "corrected": c.corrected} {
			if rec := post(c.name, ok); rec.Code != http.StatusCreated {
				t.Fatalf("%s %s: got %d %s", c.name, label, rec.Code, rec.Body.String())
			}
		}
	}

	// A scan without flags needs nothing more.
	if rec := post("clean", map[string]any{"spent_on": "2026-12-01", "total_satang": 107000}); rec.Code != http.StatusCreated {
		t.Fatalf("clean scan: got %d %s", rec.Code, rec.Body.String())
	}

	// A reviewed receipt must name a scan this user stored: an unknown id (or one never saved because
	// history was off) and another user's flagged scan are both refused, never waved through.
	ids["not stored"] = "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e19"
	ids["other user"] = "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e18"
	other := store.rows["agent_ocr_results"][0] // the "wrong VAT" scan, flagged
	store.rows["agent_ocr_results"] = append(store.rows["agent_ocr_results"], erpwire.Row{
		"id": ids["other user"], "org_id": org, "user_id": "33333333-3333-4333-8333-333333333333", "result": other["result"],
	})
	for _, name := range []string{"not stored", "other user"} {
		before := expenses()
		if rec := post(name, map[string]any{"spent_on": "2026-12-01", "total_satang": 108000}); rec.Code != http.StatusNotFound || expenses() != before {
			t.Fatalf("%s: got %d %s (want 404, no insert)", name, rec.Code, rec.Body.String())
		}
	}

	// A claim typed by hand carries no reviewed receipt and stays the plain manual-entry path.
	body, _ := json.Marshal(map[string]any{"claim_no": "RC-manual", "category": "ค่าวัสดุ", "subtotal_satang": 108000})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v2/finance/expenses", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("manual entry: got %d %s", rec.Code, rec.Body.String())
	}
}
