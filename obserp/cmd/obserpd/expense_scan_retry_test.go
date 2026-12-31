package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

// Replaying an OCR save returns a reference, never an assertion that the new input was saved.
func checkExpenseScanRetry(t *testing.T, key string, ts *httptest.Server, cookie *http.Cookie) string {
	t.Helper()
	legacy := ts.Client()
	aware := &http.Client{Transport: recoveryTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("X-Obserp-Receipt-Replay", "1")
		return legacy.Transport.RoundTrip(r)
	})}
	var id, number string
	for i, attempt := range []struct {
		client       *http.Client
		vendor, date string
		total        int
	}{
		{legacy, "Paper", "2026-12-01", 12000},
		{legacy, "Paper", "2026-12-01", 15000},
		{legacy, "Paper", "2026-12-01", 12000},
		{aware, "Paper", "2026-12-01", 12000},
		{aware, "Paper", "2026-12-01", 15000},
		{aware, "Other", "2026-12-02", 12000},
	} {
		res := doSameOriginReq(t, attempt.client, "POST", ts.URL, "/api/v2/finance/expenses", map[string]any{
			"category": "Stationery", "claim_no": "RC-77", "vendor": attempt.vendor,
			"reviewed_receipt": map[string]any{"scan_id": key, "spent_on": attempt.date, "total_satang": attempt.total},
		}, cookie)
		raw := readAllClose(t, res)
		// Build 232 submits any successful response, even after losing the first one and changing the amount.
		if i > 0 && attempt.client == legacy {
			if res.StatusCode != 409 || !bytes.Contains(raw, []byte("expense_review_required")) || bytes.Contains(raw, []byte(id)) {
				t.Errorf("legacy retry %d = %d %s", i, res.StatusCode, raw)
			}
			continue
		}
		if res.StatusCode != 201 {
			t.Fatalf("save %d: %s", res.StatusCode, raw)
		}
		var response struct{ Item map[string]any }
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		item := response.Item
		if i == 0 {
			id, _ = item["id"].(string)
			number, _ = item["claim_no"].(string)
			if id == "" || number == "" || item["net_satang"] != float64(12000) || item["receipt_replayed"] != false {
				t.Errorf("first save = %s", raw)
			}
			continue
		}
		if item["receipt_replayed"] != true || item["id"] != id || item["claim_no"] != number || item["status"] != nil || item["net_satang"] != nil {
			t.Errorf("retry %d = %s", i, raw)
		}
	}
	return id
}

func TestOCRExpenseRetry(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	key := uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"],
		erpwire.Row{"id": key, "org_id": fixtureOrgID, "user_id": fixtureUserID, "result": json.RawMessage(`{"raw_text":"receipt"}`)})
	// An unrelated claimant and an unrelated organization must never supply a replay reference.
	rt.memERP.tables["expenses"] = append(rt.memERP.tables["expenses"],
		erpwire.Row{"id": uuid.NewString(), "org_id": fixtureOrgID, "employee": uuid.NewString(), "receipt_client_key": key},
		erpwire.Row{"id": uuid.NewString(), "org_id": uuid.NewString(), "employee": fixtureUserID, "receipt_client_key": key})
	before := len(rt.memERP.tables["expenses"])
	rt.memERP.mu.Unlock()
	id := checkExpenseScanRetry(t, key, ts, cookie)
	res := doSameOriginReq(t, ts.Client(), "GET", ts.URL, "/api/v2/finance/expenses", nil, cookie)
	raw := readAllClose(t, res)
	if res.StatusCode != 200 || !bytes.Contains(raw, []byte(id)) || bytes.Contains(raw, []byte(`"employee"`)) {
		t.Fatalf("fixture exposed the internal claimant field or lost the claim: %d %s", res.StatusCode, raw)
	}
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	rows := rt.memERP.tables["expenses"]
	if len(rows) != before+1 {
		t.Fatalf("created %d claims for one scan", len(rows)-before)
	}
	row := rows[0]
	if row["id"] != id || row["net_satang"] != int64(12000) || row["receipt_vendor"] != "Paper" || row["receipt_spent_on"] != "2026-12-01" || row["receipt_replayed"] != nil {
		t.Fatalf("original claim changed: %v", row)
	}
}

func TestOCRExpenseRetryLegacyFixture(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	key, old := uuid.NewString(), uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"],
		erpwire.Row{"id": key, "org_id": fixtureOrgID, "user_id": fixtureUserID, "result": json.RawMessage(`{"raw_text":"receipt"}`)})
	rt.memERP.tables["expenses"] = append(rt.memERP.tables["expenses"],
		erpwire.Row{"id": old, "org_id": fixtureOrgID, "receipt_client_key": key})
	before := len(rt.memERP.tables["expenses"])
	rt.memERP.mu.Unlock()
	const path = "/api/v2/finance/expenses"
	res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, path, map[string]any{
		"category": "Stationery", "reviewed_receipt": map[string]any{"scan_id": key, "spent_on": "2026-12-01", "total_satang": 12000},
	}, cookie)
	raw := readAllClose(t, res)
	if res.StatusCode != 409 || !bytes.Contains(raw, []byte("expense_retry_unknown")) || bytes.Contains(raw, []byte(old)) {
		t.Fatalf("old fixture with no claimant: %d %s", res.StatusCode, raw)
	}
	// Typed claims carry no scan key. Identical amounts must not collapse into a replay.
	for range 2 {
		res = doSameOriginReq(t, ts.Client(), "POST", ts.URL, path, map[string]any{"category": "Stationery", "subtotal_satang": 12000}, cookie)
		raw = readAllClose(t, res)
		if res.StatusCode != 201 || bytes.Contains(raw, []byte("receipt_replayed")) {
			t.Fatalf("typed claim: %d %s", res.StatusCode, raw)
		}
	}
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	if count := len(rt.memERP.tables["expenses"]) - before; count != 2 {
		t.Fatalf("created %d claims, want only the two typed ones", count)
	}
}

func TestOCRExpenseRetryNative(t *testing.T) {
	t.Parallel()
	rig := expenseServer(t)
	key := uuid.NewString()
	if _, err := rig.db.Exec(rig.ctx, `insert into public.agent_ocr_results(id,org_id,user_id,result) values ($1,$2,$3,'{"raw_text":"receipt"}')`, key, expenseID(1), expenseID(11)); err != nil {
		t.Fatal(err)
	}
	id := checkExpenseScanRetry(t, key, rig.server, rig.cookie["member"])
	var count int
	if err := rig.db.QueryRow(rig.ctx, "select count(*) from public.expense_claims where client_key=$1", key).Scan(&count); err != nil || count != 1 {
		t.Fatalf("claims for scan: %d, %v", count, err)
	}
	rig.call("member", "GET", "/claim?id="+id, nil, 200, `"total_satang":12000`, `"vendor":"Paper"`, `"spent_on":"2026-12-01"`, `"status":"draft"`)
	for _, who := range []string{"colleague", "other"} {
		raw := rig.call(who, "POST", "", map[string]any{
			"category": "Stationery", "reviewed_receipt": map[string]any{"scan_id": key, "spent_on": "2026-12-01", "total_satang": 12000},
		}, 404)
		if bytes.Contains([]byte(raw), []byte(id)) {
			t.Fatalf("claim ID disclosed to %s", who)
		}
	}
}
