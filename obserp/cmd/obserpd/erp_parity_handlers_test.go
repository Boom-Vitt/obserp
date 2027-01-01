package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
)

// erpTestNow is 10:00 in Bangkok on 2026-12-21: the demo has locked October,
// November has ended but is open, December is the running month.
var erpTestNow = time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

// erpRoutes lists every ERP route with its role gate and a body that an
// allowed caller may send.
var erpRoutes = []struct {
	method, path string
	body         any
}{
	{http.MethodGet, "/api/v2/erp/overview", nil},
	{http.MethodPost, "/api/v2/erp/accounting/journal-entries", map[string]any{"date": "2026-12-21", "lines": []map[string]any{
		{"account": "5240", "debit_satang": 100}, {"account": "1120", "credit_satang": 100}}}},
	{http.MethodPost, "/api/v2/erp/accounting/periods/close", map[string]any{"period": "2026-11"}},
	{http.MethodGet, "/api/v2/erp/accounting/close?period=2026-11", nil},
	{http.MethodPost, "/api/v2/erp/accounting/close/submit", map[string]any{"period": "2026-11"}},
	{http.MethodPost, "/api/v2/erp/accounting/bank-reconcile", map[string]any{"bank_line_id": "BSL-0004", "entry_id": "JE-999999"}},
	{http.MethodPost, "/api/v2/erp/supply/fefo-allocate", map[string]any{"sku": "MED-PARA-500", "qty": 1, "warehouse": "WH-MAIN", "department": "OPD"}},
	{http.MethodGet, "/api/v2/erp/supply/recall?lot=INS-2607", nil},
	{http.MethodPost, "/api/v2/erp/supply/three-way-match", map[string]any{"po_no": "PO-NONE", "bill_no": "B-1", "lines": []map[string]any{
		{"sku": "SUP-GAUZE-4", "qty": 1, "unit_price_satang": 1}}}},
	{http.MethodPost, "/api/v2/erp/ops/cmms/work-orders", map[string]any{"equipment_code": "FAC-GEN-01", "type": "corrective", "priority": "high", "summary": "Battery charger fault"}},
	{http.MethodPost, "/api/v2/erp/ops/helpdesk/tickets", map[string]any{"category": "it", "priority": "low", "location": "OPD", "summary": "Label printer offline"}},
	{http.MethodPost, "/api/v2/erp/hr/payroll-2026/calculate", map[string]any{"period": "2026-12", "lines": []map[string]any{
		{"employee_ref": "E-1", "monthly_salary_satang": 1_750_000}}}},
	{http.MethodPost, "/api/v2/erp/hr/leave", map[string]any{"employee_id": "EMP-016", "leave_type": "paternity", "start_date": "2026-12-21", "days": 1, "child_birth_date": "2026-12-20"}},
}

func erpPath(path string) string { return strings.SplitN(path, "?", 2)[0] }

// erpAllIntegers fails on any number in a response that is not a whole number.
func erpAllIntegers(t *testing.T, raw string) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	var walk func(any)
	walk = func(x any) {
		switch v := x.(type) {
		case json.Number:
			if strings.ContainsAny(v.String(), ".eE") {
				t.Errorf("number %s is not whole satang", v)
			}
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			for _, e := range v {
				walk(e)
			}
		}
	}
	walk(root)
}

func TestERPRoutesFailClosedWithoutSession(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{})
	forged := &http.Cookie{Name: kernel.DefaultCookieName, Value: "not-a-sealed-session"}
	for _, route := range erpRoutes {
		for name, cookie := range map[string]*http.Cookie{"no session": nil, "forged session": forged} {
			status, decoded, raw := hospitalCall(t, ts, cookie, route.method, route.path, route.body)
			if status != http.StatusUnauthorized || decoded["error"] != "authentication_required" || len(decoded) != 1 {
				t.Errorf("%s %s with %s = %d %s, want a bare 401", route.method, route.path, name, status, raw)
			}
		}
		other := http.MethodPost
		if route.method == http.MethodPost {
			other = http.MethodGet
		}
		if status, _, raw := hospitalCall(t, ts, nil, other, route.path, nil); status != http.StatusMethodNotAllowed && status != http.StatusUnauthorized {
			t.Errorf("%s %s = %d %s, want it refused", other, route.path, status, raw)
		}
	}

	// With a real session and a valid body, a cross-site request is still refused by the kernel's CSRF gate.
	client := &http.Client{Timeout: 10 * time.Second}
	login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": fixtureEmail, "password": "test-sovereign-pass-2026!",
	}, nil)
	_ = login.Body.Close()
	cookie := findSessionCookie(login, kernel.DefaultCookieName)
	if login.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("login = %d", login.StatusCode)
	}
	for _, route := range erpRoutes {
		var rdr io.Reader
		if route.method == http.MethodPost {
			raw, _ := json.Marshal(route.body)
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(route.method, ts.URL+route.path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.AddCookie(cookie)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("cross-site %s %s = %d, want 403", route.method, route.path, res.StatusCode)
		}
	}
}

func TestERPParityEndToEndOnFixtureDaemon(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{Now: func() time.Time { return erpTestNow }})
	client := &http.Client{Timeout: 10 * time.Second}
	login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": fixtureEmail, "password": "test-sovereign-pass-2026!",
	}, nil)
	_ = login.Body.Close()
	cookie := findSessionCookie(login, kernel.DefaultCookieName)
	if login.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("login = %d", login.StatusCode)
	}
	call := func(method, path string, body any) (int, map[string]any, string) {
		t.Helper()
		return hospitalCall(t, ts, cookie, method, path, body)
	}
	num := func(v any) int64 { t.Helper(); return hospitalInt(t, v) }
	obj := func(v any) map[string]any { return v.(map[string]any) }
	arr := func(v any) []any { return v.([]any) }
	refused := func(method, path string, body any, status int, code string) {
		t.Helper()
		got, res, raw := call(method, path, body)
		if got != status || res["error"] != code {
			t.Errorf("%s %s = %d %s, want %d %s", method, path, got, raw, status, code)
		}
		if code != "bad_request" && (res["detail"] == nil || len(res) != 2) {
			t.Errorf("%s %s refusal = %s, want an error code and a fixed detail only", method, path, raw)
		}
	}
	const (
		journals = "/api/v2/erp/accounting/journal-entries"
		fefo     = "/api/v2/erp/supply/fefo-allocate"
		match    = "/api/v2/erp/supply/three-way-match"
		payroll  = "/api/v2/erp/hr/payroll-2026/calculate"
		leave    = "/api/v2/erp/hr/leave"
	)

	// 1. The fixture overview carries all four domains, in whole satang.
	status, ov, raw := call(http.MethodGet, "/api/v2/erp/overview", nil)
	if status != http.StatusOK || ov["demo"] != true || ov["persistence"] != "memory" || ov["as_of"] != "2026-12-21" {
		t.Fatalf("overview = %d %.300s", status, raw)
	}
	erpAllIntegers(t, raw)
	acc, sc, ops, hr := obj(ov["accounting"]), obj(ov["supply_chain"]), obj(ov["operations"]), obj(ov["hr"])
	if acc["lock_date"] != "2026-10-31" || obj(acc["trial_balance"])["balanced"] != true || len(arr(acc["chart_of_accounts"])) < 35 ||
		len(arr(sc["lots"])) < 10 || len(arr(ops["equipment"])) != 6 || len(arr(obj(hr["payroll"])["payslips"])) != 20 {
		t.Fatalf("overview sections are thin: %.600s", raw)
	}
	if p := obj(hr["payroll"]); num(p["sso_wage_ceiling_satang"]) != 1_750_000 || num(p["sso_max_contribution_satang"]) != 87_500 {
		t.Fatalf("payroll constants = %v", p)
	}
	journalCount := num(acc["journal_count"])
	var supplierPayment string
	for _, e := range arr(acc["journal_entries"]) {
		if obj(e)["memo"] == "Payment to Siam Medical Supply" {
			supplierPayment = obj(e)["id"].(string)
		}
	}

	// 2. Journal entries post only when balanced, in an open period, in whole satang.
	entry := map[string]any{"date": "2026-12-21", "memo": "Medical gas refill", "lines": []map[string]any{
		{"account": "5240", "debit_satang": 12_345_67}, {"account": "1120", "credit_satang": 12_345_67}}}
	status, je, raw := call(http.MethodPost, journals, entry)
	if status != http.StatusOK || num(je["total_satang"]) != 12_345_67 || len(arr(je["lines"])) != 2 {
		t.Fatalf("balanced entry = %d %s", status, raw)
	}
	refused(http.MethodPost, journals, map[string]any{"date": "2026-12-21", "lines": []map[string]any{
		{"account": "5240", "debit_satang": 100}, {"account": "1120", "credit_satang": 99}}}, http.StatusUnprocessableEntity, "unbalanced_entry")
	refused(http.MethodPost, journals, map[string]any{"date": "2026-10-15", "lines": []map[string]any{
		{"account": "5240", "debit_satang": 100}, {"account": "1120", "credit_satang": 100}}}, http.StatusUnprocessableEntity, "period_closed")
	status, rev, raw := call(http.MethodPost, journals, map[string]any{"date": "2026-12-21", "reverses": je["id"]})
	if status != http.StatusOK || rev["reversal_of"] != je["id"] {
		t.Fatalf("reversal = %d %s", status, raw)
	}
	refused(http.MethodPost, journals, map[string]any{"date": "2026-12-21", "reverses": je["id"]}, http.StatusConflict, "already_reversed")
	for name, amount := range map[string]any{"fraction": 10.5, "exponent": json.RawMessage("1e3"), "string": "100"} {
		got, _, raw := call(http.MethodPost, journals, map[string]any{"date": "2026-12-21", "lines": []map[string]any{
			{"account": "5240", "debit_satang": amount}, {"account": "1120", "credit_satang": amount}}})
		if got != http.StatusBadRequest {
			t.Errorf("%s amount = %d %s, want 400", name, got, raw)
		}
	}
	refused(http.MethodPost, journals, map[string]any{"date": "2026-12-21", "lines": []map[string]any{
		{"account": "5240", "debit_satang": erpmodules.MaxSatang + 1}, {"account": "1120", "credit_satang": erpmodules.MaxSatang + 1}}}, http.StatusBadRequest, "invalid_amount")
	refused(http.MethodPost, journals, map[string]any{"date": "2026-12-21", "posted_by": "x"}, http.StatusBadRequest, "bad_request")

	// 3. Period close locks November; December has not ended.
	refused(http.MethodPost, "/api/v2/erp/accounting/periods/close", map[string]any{"period": "2026-12"}, http.StatusUnprocessableEntity, "period_not_ended")
	status, lock, raw := call(http.MethodPost, "/api/v2/erp/accounting/periods/close", map[string]any{"period": "2026-11"})
	if status != http.StatusOK || lock["lock_date"] != "2026-11-30" || lock["already_closed"] != false {
		t.Fatalf("close = %d %s", status, raw)
	}
	refused(http.MethodPost, journals, map[string]any{"date": "2026-11-20", "lines": []map[string]any{
		{"account": "5240", "debit_satang": 100}, {"account": "1120", "credit_satang": 100}}}, http.StatusUnprocessableEntity, "period_closed")

	// 4. Bank reconciliation matches the supplier payment to its statement line once.
	status, rec, raw := call(http.MethodPost, "/api/v2/erp/accounting/bank-reconcile", map[string]any{"bank_line_id": "BSL-0002", "entry_id": supplierPayment})
	if status != http.StatusOK || supplierPayment == "" || rec["entry_id"] != supplierPayment || rec["reconciled_on"] != "2026-12-21" {
		t.Fatalf("reconcile = %d %s", status, raw)
	}
	refused(http.MethodPost, "/api/v2/erp/accounting/bank-reconcile", map[string]any{"bank_line_id": "BSL-0002", "entry_id": supplierPayment}, http.StatusConflict, "bank_line_reconciled")
	refused(http.MethodPost, "/api/v2/erp/accounting/bank-reconcile", map[string]any{"bank_line_id": "BSL-0004", "entry_id": je["id"]}, http.StatusUnprocessableEntity, "entry_reversed")

	// 5. FEFO skips the expired lot; naming it, or the recalled insulin, is blocked.
	status, alloc, raw := call(http.MethodPost, fefo, map[string]any{"sku": "MED-CEFT-1G", "qty": 350, "warehouse": "WH-PHARM", "department": "ICU", "encounter_ref": "AN-69-0901"})
	if status != http.StatusOK || len(arr(alloc["picks"])) != 2 || obj(arr(alloc["picks"])[0])["lot_no"] != "CEF-26B" ||
		num(obj(arr(alloc["picks"])[0])["qty"]) != 300 || num(alloc["blocked_expired_qty"]) != 20 {
		t.Fatalf("FEFO = %d %s", status, raw)
	}
	refused(http.MethodPost, fefo, map[string]any{"sku": "MED-CEFT-1G", "qty": 1, "warehouse": "WH-PHARM", "department": "ICU", "lot_no": "CEF-25A"}, http.StatusUnprocessableEntity, "lot_expired")
	refused(http.MethodPost, fefo, map[string]any{"sku": "MED-INSU-PEN", "qty": 1, "warehouse": "WH-PHARM", "department": "ER", "lot_no": "INS-2607"}, http.StatusUnprocessableEntity, "lot_recalled")
	refused(http.MethodPost, fefo, map[string]any{"sku": "SUP-SUTURE-30", "qty": 1, "warehouse": "WH-CSSD", "department": "OR"}, http.StatusUnprocessableEntity, "insufficient_stock")
	if got, _, raw := call(http.MethodPost, fefo, map[string]any{"sku": "MED-CEFT-1G", "qty": 1, "warehouse": "WH-PHARM", "department": "ICU", "encounter_ref": "Somchai Jaidee"}); got != http.StatusBadRequest || strings.Contains(raw, "Somchai") {
		t.Errorf("free-text encounter = %d %s, want a 400 that quotes nothing", got, raw)
	}

	// 6. The recall trace runs upstream to the supplier and downstream to encounters, live.
	status, trace, raw := call(http.MethodGet, "/api/v2/erp/supply/recall?lot=INS-2607", nil)
	if status != http.StatusOK || obj(trace["lot"])["supplier"] != "Chao Phraya Pharma Co., Ltd. (demo)" || obj(trace["lot"])["po_no"] != "PO-2026-0114" ||
		num(trace["issued_qty"]) != 64 || num(trace["on_hand_qty"]) != 86 || len(arr(trace["issued"])) != 2 {
		t.Fatalf("recall = %d %s", status, raw)
	}
	if _, trace, raw = call(http.MethodGet, "/api/v2/erp/supply/recall?lot=CEF-26B", nil); !strings.Contains(raw, `"encounter_ref":"AN-69-0901","qty":300`) {
		t.Fatalf("recall misses the live issue: %v", trace["issued"])
	}
	refused(http.MethodGet, "/api/v2/erp/supply/recall?lot=NOPE-1", nil, http.StatusNotFound, "unknown_lot")
	refused(http.MethodGet, "/api/v2/erp/supply/recall", nil, http.StatusBadRequest, "invalid_reference")

	// 7. Three-way match: a clean bill matches, a price 1.02% over the order is held.
	status, bill, raw := call(http.MethodPost, match, map[string]any{"po_no": "PO-2026-0122", "bill_no": "SMS-INV-90001", "lines": []map[string]any{
		{"sku": "SUP-GAUZE-4", "qty": 6000, "unit_price_satang": 1250}}})
	if status != http.StatusOK || bill["status"] != "MATCHED" || num(bill["total_satang"]) != 7_500_000 {
		t.Fatalf("matched bill = %d %s", status, raw)
	}
	status, bill, raw = call(http.MethodPost, match, map[string]any{"po_no": "PO-2026-0140", "bill_no": "CPP-INV-6001", "lines": []map[string]any{
		{"sku": "MED-CEFT-1G", "qty": 800, "unit_price_satang": 4445}}})
	if status != http.StatusOK || bill["status"] != "HELD" || !slices.Contains(arr(obj(arr(bill["lines"])[0])["issues"]), any("price_over_tolerance")) {
		t.Fatalf("held bill = %d %s", status, raw)
	}
	refused(http.MethodPost, match, map[string]any{"po_no": "PO-2026-0140", "bill_no": "CPP-INV-6001", "lines": []map[string]any{
		{"sku": "MED-CEFT-1G", "qty": 800, "unit_price_satang": 4400}}}, http.StatusConflict, "duplicate_bill")
	refused(http.MethodPost, match, map[string]any{"po_no": "PO-NOPE", "bill_no": "X-1", "lines": []map[string]any{
		{"sku": "MED-CEFT-1G", "qty": 1, "unit_price_satang": 1}}}, http.StatusNotFound, "unknown_purchase_order")

	// 8. Work orders and tickets get deadlines from their priority.
	status, wo, raw := call(http.MethodPost, "/api/v2/erp/ops/cmms/work-orders", map[string]any{"equipment_code": "BME-DEFIB-03", "type": "corrective", "priority": "urgent", "summary": "Pads connector cracked"})
	opened, _ := time.Parse(time.RFC3339, fmt.Sprint(wo["opened_at"]))
	due, _ := time.Parse(time.RFC3339, fmt.Sprint(wo["due_by"]))
	if status != http.StatusOK || wo["status"] != "open" || due.Sub(opened) != 4*time.Hour || !opened.Equal(erpTestNow) {
		t.Fatalf("work order = %d %s", status, raw)
	}
	refused(http.MethodPost, "/api/v2/erp/ops/cmms/work-orders", map[string]any{"equipment_code": "BME-NOPE", "type": "corrective", "priority": "urgent", "summary": "x"}, http.StatusNotFound, "unknown_equipment")
	status, ticket, raw := call(http.MethodPost, "/api/v2/erp/ops/helpdesk/tickets", map[string]any{"category": "facility", "priority": "critical", "location": "ICU wing", "summary": "Oxygen pressure alarm"})
	opened, _ = time.Parse(time.RFC3339, fmt.Sprint(ticket["opened_at"]))
	respond, _ := time.Parse(time.RFC3339, fmt.Sprint(ticket["response_due"]))
	if status != http.StatusOK || respond.Sub(opened) != 15*time.Minute {
		t.Fatalf("ticket = %d %s", status, raw)
	}
	refused(http.MethodPost, "/api/v2/erp/ops/helpdesk/tickets", map[string]any{"category": "facility", "priority": "p0", "location": "x", "summary": "x"}, http.StatusBadRequest, "invalid_choice")

	// 9. Payroll: the 2026 SSO ceiling caps both parties at 875 THB.
	status, run, raw := call(http.MethodPost, payroll, map[string]any{"period": "2026-12", "lines": []map[string]any{
		{"employee_ref": "E-15000", "monthly_salary_satang": 1_500_000},
		{"employee_ref": "E-17500", "monthly_salary_satang": 1_750_000},
		{"employee_ref": "E-30000", "monthly_salary_satang": 3_000_000},
	}})
	if status != http.StatusOK {
		t.Fatalf("payroll = %d %s", status, raw)
	}
	erpAllIntegers(t, raw)
	for i, want := range []struct{ sso, wht int64 }{{75_000, 0}, {87_500, 0}, {87_500, 16_458}} {
		p := obj(arr(run["payslips"])[i])
		if num(p["sso_employee_satang"]) != want.sso || num(p["sso_employer_satang"]) != want.sso || num(p["wht_satang"]) != want.wht {
			t.Errorf("payslip %d = %v, want SSO %d each and WHT %d", i, p, want.sso, want.wht)
		}
	}
	if num(run["sso_employee_satang"]) != 250_000 || num(run["sso_max_contribution_satang"]) != 87_500 {
		t.Fatalf("payroll totals = %s", raw)
	}
	refused(http.MethodPost, payroll, map[string]any{"period": "2025-12", "lines": []map[string]any{{"employee_ref": "E-1", "monthly_salary_satang": 1_500_000}}}, http.StatusUnprocessableEntity, "payroll_period_unsupported")

	// 10. Leave: LPA No. 9 caps are enforced per birth.
	status, mat, raw := call(http.MethodPost, leave, map[string]any{"employee_id": "EMP-003", "leave_type": "maternity", "start_date": "2026-12-21", "days": 120, "child_birth_date": "2027-01-05"})
	if status != http.StatusOK || num(mat["employer_paid_days"]) != 60 || num(mat["employer_pay_satang"]) != 6_000_000 || num(mat["remaining_days"]) != 0 {
		t.Fatalf("maternity = %d %s", status, raw)
	}
	refused(http.MethodPost, leave, map[string]any{"employee_id": "EMP-004", "leave_type": "maternity", "start_date": "2026-12-21", "days": 121, "child_birth_date": "2027-01-05"}, http.StatusUnprocessableEntity, "leave_cap_exceeded")
	refused(http.MethodPost, leave, map[string]any{"employee_id": "EMP-016", "leave_type": "paternity", "start_date": "2026-12-21", "days": 16, "child_birth_date": "2026-12-20"}, http.StatusUnprocessableEntity, "leave_cap_exceeded")
	if status, pat, raw := call(http.MethodPost, leave, map[string]any{"employee_id": "EMP-016", "leave_type": "paternity", "start_date": "2026-12-21", "days": 15, "child_birth_date": "2026-12-20"}); status != http.StatusOK || num(pat["employer_pay_satang"]) != 600_000 {
		t.Fatalf("paternity = %d %s", status, raw)
	}
	refused(http.MethodPost, leave, map[string]any{"employee_id": "EMP-999", "leave_type": "paternity", "start_date": "2026-12-21", "days": 1, "child_birth_date": "2026-12-20"}, http.StatusNotFound, "unknown_employee")

	// 11. The overview shows the live changes.
	_, ov, raw = call(http.MethodGet, "/api/v2/erp/overview", nil)
	erpAllIntegers(t, raw)
	acc, sc, ops = obj(ov["accounting"]), obj(ov["supply_chain"]), obj(ov["operations"])
	if num(acc["journal_count"]) != journalCount+2 || acc["lock_date"] != "2026-11-30" || num(sc["held_bills"]) != 2 ||
		obj(arr(ops["tickets"])[0])["summary"] != "Oxygen pressure alarm" || len(arr(obj(ov["hr"])["leave"])) != 6 {
		t.Fatalf("overview after the session = %.800s", raw)
	}
}

func businessTestMembership(user, org string, role erpwire.Role) erpwire.Membership {
	modules := "finance hospital_finance mixed_vat"
	if role == erpwire.Owner {
		modules += " purchases inventory cmms tickets projects manufacturing fleet hr payroll rosters credentialing subscriptions dms doctor_fees pharmacy_stock longstay"
	}
	if role == erpwire.Member {
		modules = ""
	}
	var keys []string
	for _, module := range strings.Fields(modules) {
		for _, action := range []string{"access", "create", "edit", "approve"} {
			keys = append(keys, module+":"+action)
		}
	}
	grant := erpwire.RoleGrant{RoleKey: string(role), Permissions: keys, SiteCodes: strings.Fields("DGH9 DGH1 DGH3 DGH8 DGH-RIVERSIDE2 DGH-SEASIDE PARKSIDE LONGSTAY DGH-NEW 00000"), DepartmentCodes: strings.Fields("ICU OPD OPD-MED ER LAB XRAY PHARMACY-OPD WARD-5A OR COSMETIC-CLINIC RETAIL-OTC CAFETERIA-1F PARKING-B1 WARD5 PHARMACY-IPD LONGSTAY SUPPORT FLEET QUALITY BIOMED IPD-MED PHARMACY"), ApprovalLimitSatang: erpmodules.MaxSatang}
	return erpwire.Membership{UserID: user, OrgID: org, Role: role, Permissions: keys, RoleGrants: []erpwire.RoleGrant{grant}}
}

// erpTestAPI mounts the ERP routes on a runtime whose actor comes from the
// X-Test-Actor header, so roles and tenants can be exercised directly.
func erpTestAPI(t *testing.T, seedDemo bool, configure ...func(*daemonRuntime)) (func(actor, method, path string, body any) (int, map[string]any), map[string]erpwire.Actor) {
	t.Helper()
	actors := map[string]erpwire.Actor{}
	for name, spec := range map[string]struct {
		user, org string
		role      erpwire.Role
	}{
		"owner-a":      {"11111111-1111-4111-8111-111111111111", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Owner},
		"accountant-a": {"22222222-2222-4222-8222-222222222222", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Accountant},
		"member-a":     {"33333333-3333-4333-8333-333333333333", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Member},
		"checker":      {"55555555-5555-4555-8555-555555555555", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Owner},
		"owner-b":      {"44444444-4444-4444-8444-444444444444", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", erpwire.Owner},
	} {
		actor, err := erpwire.BindActor(
			erpwire.VerifiedIdentity{UserID: spec.user, Assurance: erpwire.AAL1, ExpiresAt: erpTestNow.Add(time.Hour), FactorStateKnown: true},
			businessTestMembership(spec.user, spec.org, spec.role), false, erpTestNow)
		if err != nil {
			t.Fatal(err)
		}
		actors[name] = actor
	}
	rt := &daemonRuntime{now: func() time.Time { return erpTestNow }}
	for _, setup := range configure {
		setup(rt)
	}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		actor, ok := actors[r.Header.Get("X-Test-Actor")]
		if !ok {
			return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
		}
		return r.Context(), actor, nil
	}
	routes := map[string]http.Handler{}
	registerERPParityRoutes(routes, rt, seedDemo)
	return func(actor, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("X-Test-Actor", actor)
		rec := httptest.NewRecorder()
		routes[erpPath(path)].ServeHTTP(rec, req)
		var decoded map[string]any
		dec := json.NewDecoder(rec.Body)
		dec.UseNumber()
		_ = dec.Decode(&decoded)
		return rec.Code, decoded
	}, actors
}

func businessTestActor(t *testing.T, role, user, org, keys string) erpwire.Actor {
	t.Helper()
	permissions := strings.Fields(keys)
	grant := erpwire.RoleGrant{RoleKey: role, Permissions: permissions, SiteCodes: []string{"DGH9"}, DepartmentCodes: []string{"ICU"}}
	identity := erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL1, FactorStateKnown: true, ExpiresAt: erpTestNow.Add(time.Hour)}
	actor, err := erpwire.BindActor(identity, erpwire.Membership{UserID: user, OrgID: org, Role: erpwire.Member, Permissions: permissions, RoleGrants: []erpwire.RoleGrant{grant}}, false, erpTestNow)
	if err != nil {
		t.Fatal(err)
	}
	return actor
}

// Commander ruling 2026-12-08 (#996): a stock-only reader (inventory access without finance or purchasing) sees items
// without their cost; finance or purchasing keeps it.
func TestERPOverviewStockOnlyReaderSeesNoItemCost(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, true)
	for name, keys := range map[string]string{
		"dept_manager":    "inventory:access",
		"site_exec":       "finance:access finance:approve inventory:access purchases:access purchases:approve",
		"procurement_mgr": "inventory:access purchases:access",
	} {
		actors[name] = businessTestActor(t, name, actors["member-a"].UserID(), actors["owner-a"].OrgID(), keys)
	}
	for who, wantCost := range map[string]bool{"dept_manager": false, "site_exec": true, "procurement_mgr": true} {
		code, ov := call(who, "GET", "/api/v2/erp/overview", nil)
		sc, _ := ov["supply_chain"].(map[string]any)
		items, _ := sc["items"].([]any)
		if code != 200 || len(items) == 0 {
			t.Fatalf("%s overview = %d, items %v", who, code, sc["items"])
		}
		for _, it := range items {
			item := it.(map[string]any)
			if _, has := item["unit_cost_satang"]; has != wantCost || item["sku"] == nil || item["name"] == nil {
				t.Fatalf("%s item %v, want cost %t", who, item, wantCost)
			}
		}
	}
}

func TestERPRolesGateEveryRoute(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, true)
	grant := func(name, user, keys string) {
		actors[name] = businessTestActor(t, name, user, actors["owner-a"].OrgID(), keys)
	}

	grant("warehouse", actors["member-a"].UserID(), "inventory:access inventory:create inventory:edit purchases:access requisitions:access")
	grant("ap_accountant", actors["accountant-a"].UserID(), "finance:access finance:create finance:edit purchases:access")
	for _, tc := range []struct{ role, path string }{
		{"warehouse", "accounting/journal-entries"}, {"ap_accountant", "hr/payroll-2026/save"}, {"ap_accountant", "supply/purchase-orders"},
	} {
		if status, _ := call(tc.role, "POST", "/api/v2/erp/"+tc.path, nil); status != 403 {
			t.Errorf("%s on %s = %d", tc.role, tc.path, status)
		}
	}
	if code, ov := call("warehouse", "GET", "/api/v2/erp/overview", nil); code != 200 || ov["supply_chain"] == nil || ov["accounting"] != nil || ov["hr"] != nil || ov["operations"] != nil {
		t.Fatalf("warehouse overview = %d, keys %v", code, reflect.ValueOf(ov).MapKeys())
	}
	grant("grp_cfo", actors["accountant-a"].UserID(), "finance:access finance:approve hospital_finance:access purchases:access payroll:access payroll:approve reports:access")
	code, cfo := call("grp_cfo", "GET", "/api/v2/erp/overview", nil)
	if code != 200 || cfo["accounting"] == nil || cfo["supply_chain"] == nil || cfo["operations"] == nil || cfo["hr"] == nil {
		t.Fatalf("CFO overview = %d, keys %v", code, reflect.ValueOf(cfo).MapKeys())
	}
	grant("payroll_specialist", actors["member-a"].UserID(), "payroll:access payroll:create payroll:approve")
	limited := erpmodules.PayrollRequest{Period: "2026-12", Lines: []erpmodules.PayrollLineRequest{{EmployeeRef: "EMP-001", MonthlySalarySatang: 2_000_000}}}
	if code, _ := call("payroll_specialist", "POST", "/api/v2/erp/hr/payroll-2026/prepare", limited); code != 403 {
		t.Fatalf("prepare outside department = %d", code)
	}
	code, ov := call("payroll_specialist", "GET", "/api/v2/erp/overview", nil)
	if code != 200 {
		t.Fatal(code)
	}
	slips := ov["hr"].(map[string]any)["payroll"].(map[string]any)["payslips"].([]any)
	if len(slips) != 9 {
		t.Fatalf("ICU payroll returned %d slips", len(slips))
	}
	for _, slip := range slips {
		if slip.(map[string]any)["employee_ref"] == "EMP-001" {
			t.Fatal("other department salary disclosed")
		}
	}
	grant("telesale", actors["member-a"].UserID(), "telesale:access telesale:create clients:access deals:access quotes:access crm_inbox:access")
	routes := map[string]http.Handler{}
	runtime := &daemonRuntime{now: func() time.Time { return erpTestNow }, actorResolver: func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actors["telesale"], nil
	}}
	registerERPParityRoutes(routes, runtime, true)
	registerHospitalRoutes(routes, runtime, true)
	for path, h := range routes {
		denied := false
		for _, method := range []string{"GET", "POST"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			if rec.Code == 403 {
				denied = true
			} else if rec.Code != 405 {
				t.Errorf("telesale %s %s = %d", method, path, rec.Code)
			}
		}
		if !denied {
			t.Errorf("no protected method for %s", path)
		}
	}

	// With no way to resolve an actor, or no clock, the routes refuse; they do not open up.
	for _, rt := range []*daemonRuntime{{now: time.Now}, {}} {
		routes := map[string]http.Handler{}
		registerERPParityRoutes(routes, rt, true)
		for _, route := range erpRoutes {
			rec := httptest.NewRecorder()
			routes[erpPath(route.path)].ServeHTTP(rec, httptest.NewRequest(route.method, route.path, strings.NewReader("{}")))
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s without an authenticator or clock = %d, want 503", route.path, rec.Code)
			}
		}
	}
}

func TestERPBooksAreIsolatedPerOrganisation(t *testing.T) {
	t.Parallel()
	call, _ := erpTestAPI(t, false)
	entry := map[string]any{"date": "2026-11-15", "lines": []map[string]any{{"account": "1110", "debit_satang": 123_456}, {"account": "3110", "credit_satang": 123_456}}}
	// A database-backed daemon starts every organisation empty, chart of accounts included.
	if status, ov := call("owner-a", http.MethodGet, "/api/v2/erp/overview", nil); status != http.StatusOK || ov["demo"] != false ||
		hospitalInt(t, ov["accounting"].(map[string]any)["journal_count"]) != 0 || len(ov["accounting"].(map[string]any)["chart_of_accounts"].([]any)) == 0 {
		t.Fatalf("empty overview = %d %v", status, ov)
	}
	if status, res := call("owner-a", http.MethodPost, "/api/v2/erp/accounting/journal-entries", entry); status != http.StatusOK || res["id"] != "JE-000001" {
		t.Fatalf("org A entry = %d %v", status, res)
	}
	if status, res := call("owner-a", http.MethodPost, "/api/v2/erp/ops/helpdesk/tickets", map[string]any{"category": "it", "priority": "low", "location": "A", "summary": "A only"}); status != http.StatusOK {
		t.Fatalf("org A ticket = %d %v", status, res)
	}
	if status, res := call("owner-a", http.MethodPost, "/api/v2/erp/accounting/periods/close", map[string]any{"period": "2026-11"}); status != http.StatusOK {
		t.Fatalf("org A close = %d %v", status, res)
	}
	// A colleague in the same organisation shares the book.
	if _, ov := call("accountant-a", http.MethodGet, "/api/v2/erp/overview", nil); hospitalInt(t, ov["accounting"].(map[string]any)["journal_count"]) != 1 {
		t.Fatalf("org A colleague overview = %v", ov["accounting"])
	}
	// Another organisation sees none of it: its own numbering, an open November, no tickets.
	_, ov := call("owner-b", http.MethodGet, "/api/v2/erp/overview", nil)
	if hospitalInt(t, ov["accounting"].(map[string]any)["journal_count"]) != 0 || ov["accounting"].(map[string]any)["lock_date"] != "" ||
		len(ov["operations"].(map[string]any)["tickets"].([]any)) != 0 {
		t.Fatalf("org B sees org A's book: %v", ov)
	}
	if status, res := call("owner-b", http.MethodPost, "/api/v2/erp/accounting/journal-entries", entry); status != http.StatusOK || res["id"] != "JE-000001" {
		t.Fatalf("org B entry = %d %v", status, res)
	}
	// An empty book has no stock or staff to act on.
	if status, res := call("owner-b", http.MethodPost, "/api/v2/erp/supply/fefo-allocate", map[string]any{"sku": "MED-PARA-500", "qty": 1, "warehouse": "WH-MAIN", "department": "OPD"}); status != http.StatusNotFound || res["error"] != "unknown_item" {
		t.Fatalf("org B FEFO = %d %v", status, res)
	}

	// Seeded, each organisation gets its own copy of the demonstration.
	seeded, _ := erpTestAPI(t, true)
	if status, res := seeded("owner-a", http.MethodPost, "/api/v2/erp/supply/fefo-allocate", map[string]any{"sku": "MED-PARA-500", "qty": 10_000, "warehouse": "WH-MAIN", "department": "OPD"}); status != http.StatusOK {
		t.Fatalf("seeded org A FEFO = %d %v", status, res)
	}
	if status, res := seeded("owner-b", http.MethodPost, "/api/v2/erp/supply/fefo-allocate", map[string]any{"sku": "MED-PARA-500", "qty": 10_000, "warehouse": "WH-MAIN", "department": "OPD"}); status != http.StatusOK {
		t.Fatalf("org A's issue drained org B's stock: %d %v", status, res)
	}
}

func TestERPStepUpExpiryAndCapacity(t *testing.T) {
	t.Parallel()
	baseNow := erpTestNow
	curNow := baseNow
	userID, orgID := "11111111-1111-4111-8111-111111111111", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	owner, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: userID, Assurance: erpwire.AAL1, ExpiresAt: baseNow.Add(time.Hour), FactorStateKnown: true},
		businessTestMembership(userID, orgID, erpwire.Owner), false, baseNow)
	if err != nil {
		t.Fatal(err)
	}
	rt := &daemonRuntime{now: func() time.Time { return curNow }}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		if r.Header.Get("X-Test-Actor") == "mfa-aal1" {
			_, err := erpwire.BindActor(
				erpwire.VerifiedIdentity{UserID: userID, Assurance: erpwire.AAL1, ExpiresAt: baseNow.Add(time.Hour), FactorStateKnown: true, HasVerifiedFactor: true},
				businessTestMembership(userID, orgID, erpwire.Owner), false, baseNow)
			return r.Context(), erpwire.Actor{}, err
		}
		return r.Context(), owner, nil
	}
	routes := map[string]http.Handler{}
	registerERPParityRoutes(routes, rt, false)
	callAs := func(actor string, route int) (int, map[string]any) {
		var body io.Reader
		if erpRoutes[route].method == http.MethodPost {
			body = strings.NewReader("{}")
		}
		req := httptest.NewRequest(erpRoutes[route].method, erpRoutes[route].path, body)
		req.Header.Set("X-Test-Actor", actor)
		rec := httptest.NewRecorder()
		routes[erpPath(erpRoutes[route].path)].ServeHTTP(rec, req)
		var decoded map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &decoded)
		return rec.Code, decoded
	}
	for i, route := range erpRoutes {
		if code, res := callAs("mfa-aal1", i); code != http.StatusForbidden || res["error"] != "step_up_required" {
			t.Errorf("step-up %s = %d %v, want 403 step_up_required", route.path, code, res)
		}
	}
	curNow = baseNow.Add(2 * time.Hour)
	for i, route := range erpRoutes {
		if code, res := callAs("owner", i); code != http.StatusUnauthorized || res["error"] != "authentication_required" {
			t.Errorf("expired session on %s = %d %v, want 401", route.path, code, res)
		}
	}
	curNow = baseNow

	// The organisation-book cap fails closed with 507.
	api := &erpParityAPI{rt: rt, books: make(map[string]*erpmodules.Book, maxERPOrgs)}
	for i := range maxERPOrgs {
		api.books[fmt.Sprintf("org-%d", i)] = erpmodules.NewBook()
	}
	capped := erpGet(api, "finance:access", func(b *erpmodules.Book, _ *http.Request, now time.Time) (erpmodules.Overview, error) {
		return b.Overview(now)
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v2/erp/overview", nil)
	req.Header.Set("X-Test-Actor", "owner")
	capped.ServeHTTP(rec, req)
	if rec.Code != http.StatusInsufficientStorage || !strings.Contains(rec.Body.String(), `"error":"book_full"`) {
		t.Errorf("capped overview = %d %s, want 507 book_full", rec.Code, rec.Body.String())
	}

	// A demonstration seed that cannot run (dates past 2099) is the server's fault, never a 4xx.
	far := time.Date(2100, 1, 1, 3, 0, 0, 0, time.UTC)
	farOwner, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: userID, Assurance: erpwire.AAL1, ExpiresAt: far.Add(time.Hour), FactorStateKnown: true},
		businessTestMembership(userID, orgID, erpwire.Owner), false, far)
	if err != nil {
		t.Fatal(err)
	}
	farRT := &daemonRuntime{now: func() time.Time { return far }}
	farRT.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), farOwner, nil }
	farRoutes := map[string]http.Handler{}
	registerERPParityRoutes(farRoutes, farRT, true)
	rec = httptest.NewRecorder()
	farRoutes["/api/v2/erp/overview"].ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/erp/overview", nil))
	if rec.Code != http.StatusInternalServerError || strings.TrimSpace(rec.Body.String()) != `{"error":"internal_error"}` {
		t.Errorf("failed seed = %d %s, want a bare 500", rec.Code, rec.Body.String())
	}
}

func TestERPHandlersConcurrentRace(t *testing.T) {
	t.Parallel()
	call, _ := erpTestAPI(t, true)
	const workers = 16
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			actor := []string{"owner-a", "owner-b"}[w%2]
			for _, c := range []struct {
				method, path string
				body         any
			}{
				{http.MethodGet, "/api/v2/erp/overview", nil},
				{http.MethodPost, "/api/v2/erp/accounting/journal-entries", map[string]any{"date": "2026-12-21", "lines": []map[string]any{
					{"account": "5240", "debit_satang": 1_000 + w}, {"account": "1120", "credit_satang": 1_000 + w}}}},
				{http.MethodPost, "/api/v2/erp/supply/fefo-allocate", map[string]any{"sku": "MED-PARA-500", "qty": 5, "warehouse": "WH-MAIN", "department": "OPD"}},
				{http.MethodPost, "/api/v2/erp/supply/three-way-match", map[string]any{"po_no": "PO-2026-0122", "bill_no": fmt.Sprintf("RACE-%d", w), "lines": []map[string]any{
					{"sku": "SUP-DRAPE", "qty": 1, "unit_price_satang": 8_500}}}},
				{http.MethodPost, "/api/v2/erp/ops/helpdesk/tickets", map[string]any{"category": "it", "priority": "low", "location": "OPD", "summary": fmt.Sprintf("Race %d", w)}},
				{http.MethodPost, "/api/v2/erp/hr/payroll-2026/calculate", map[string]any{"period": "2026-12", "lines": []map[string]any{{"employee_ref": "E-1", "monthly_salary_satang": 3_000_000}}}},
				{http.MethodPost, "/api/v2/erp/hr/leave", map[string]any{"employee_id": "EMP-016", "leave_type": "paternity", "start_date": "2026-12-21", "days": 1,
					"child_birth_date": fmt.Sprintf("2026-11-%02d", w+1)}},
				{http.MethodGet, "/api/v2/erp/supply/recall?lot=PAR-2602", nil},
			} {
				if status, res := call(actor, c.method, c.path, c.body); status != http.StatusOK {
					t.Errorf("worker %d %s = %d %v", w, c.path, status, res)
				}
			}
		}(w)
	}
	wg.Wait()
	for _, actor := range []string{"owner-a", "owner-b"} {
		_, ov := call(actor, http.MethodGet, "/api/v2/erp/overview", nil)
		sc := ov["supply_chain"].(map[string]any)
		if hospitalInt(t, sc["held_bills"]) != 1 || len(sc["vendor_bills"].([]any)) != 2+workers/2 {
			t.Errorf("%s bills after the race = %v held of %d", actor, sc["held_bills"], len(sc["vendor_bills"].([]any)))
		}
	}
}

func TestERPIndependentMakersAndCheckers(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, true)
	// A subsequent inventory assignment cannot let the PO maker receive it.
	check := func(want int, user, path string, body any) {
		t.Helper()
		got, res := call(user, "POST", "/api/v2/erp/"+path, body)
		if got != want {
			t.Fatalf("%s %s = %d %v, want %d", user, path, got, res, want)
		}
	}
	maker := actors["owner-a"]
	actors["buyer"] = businessTestActor(t, "buyer", maker.UserID(), maker.OrgID(), "purchases:access purchases:create")
	po := erpmodules.PurchaseOrder{No: "PO-NEW", Date: "2026-12-21", Supplier: "Supplier", Lines: []erpmodules.POLine{{SKU: "SUP-GAUZE-4", Qty: 2, UnitPriceSatang: 500}}}
	check(200, "buyer", "supply/purchase-orders", po)
	grn := erpmodules.GoodsReceipt{No: "GRN-NEW", PONo: po.No, Date: po.Date, Lines: []erpmodules.ReceiptLine{{SKU: "SUP-GAUZE-4", LotNo: "LOT-NEW", Warehouse: "WH-MAIN", Qty: 2, Expiry: "2028-01-01"}}}
	check(403, "buyer", "supply/goods-receipts", grn)
	actors["warehouse"] = businessTestActor(t, "warehouse", maker.UserID(), maker.OrgID(), "inventory:access inventory:create")
	check(403, "warehouse", "supply/goods-receipts", grn)
	check(200, "checker", "supply/goods-receipts", grn)
	bill := erpmodules.ThreeWayMatchRequest{PONo: po.No, BillNo: "BILL-NEW", Lines: []erpmodules.BillLine{{SKU: "SUP-GAUZE-4", Qty: 2, UnitPriceSatang: 500}}}
	check(200, "owner-a", "supply/three-way-match", bill)
	pay := map[string]string{"po_no": po.No, "bill_no": bill.BillNo}
	check(403, "owner-a", "accounting/payments/release", pay)
	check(200, "checker", "accounting/payments/release", pay)
	check(409, "checker", "accounting/payments/release", pay)
	payroll := erpmodules.PayrollRequest{Period: "2026-12", Lines: []erpmodules.PayrollLineRequest{{EmployeeRef: "EMP-001", MonthlySalarySatang: 3_000_000}}}
	check(403, "checker", "hr/payroll-2026/save", payroll)
	check(200, "owner-a", "hr/payroll-2026/prepare", payroll)
	check(403, "owner-a", "hr/payroll-2026/save", payroll)
	payroll.Lines[0].MonthlySalarySatang++
	check(403, "checker", "hr/payroll-2026/save", payroll)
	payroll.Lines[0].MonthlySalarySatang--
	check(200, "checker", "hr/payroll-2026/save", payroll)
}

func TestERPPayrollSpecialistIndependentManagerReview(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, true)
	keys := "payroll:access payroll:create payroll:approve"
	maker := actors["member-a"]
	checker := actors["checker"]
	actors["preparer"] = businessTestActor(t, "payroll_specialist", maker.UserID(), maker.OrgID(), keys)
	actors["reviewer"] = businessTestActor(t, "payroll_specialist", checker.UserID(), maker.OrgID(), keys)
	req := erpmodules.PayrollRequest{Period: "2026-12", Lines: []erpmodules.PayrollLineRequest{{EmployeeRef: "EMP-002", MonthlySalarySatang: 3_000_000}}}
	if code, res := call("preparer", "POST", "/api/v2/erp/hr/payroll-2026/prepare", req); code != 200 {
		t.Fatal(code, res)
	}
	if code, _ := call("reviewer", "POST", "/api/v2/erp/hr/payroll-2026/save", req); code != 403 {
		t.Fatalf("second specialist = %d", code)
	}
	actors["reviewer"] = businessTestActor(t, "hr_manager", checker.UserID(), maker.OrgID(), keys)
	if code, res := call("reviewer", "POST", "/api/v2/erp/hr/payroll-2026/save", req); code != 200 {
		t.Fatal(code, res)
	}
}

// Native integration uses a fresh cluster on a random loopback port, with synthetic accounts.
func TestERPNativeFlowRestart(t *testing.T) {
	env := testEnv()
	root := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if root == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE to run the migrated native proof")
	}
	layout, err := bundle.Discover(root)
	if err != nil || layout.Postgres == "" {
		t.Fatalf("native bundle: %v", err)
	}
	ctx := t.Context()
	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_PG_PORT", port)
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.HospitalDemo = "1"
	dir := filepath.Join(t.TempDir(), "pg")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bundle.StopPostgres(layout, dir) })
	if err := bundle.EnsurePostgres(ctx, layout, dir); err != nil {
		t.Fatal(err)
	}
	if err := bundle.EnsureSlimDatabase(ctx, layout, dir); err != nil {
		t.Fatal(err)
	}
	pw, err := os.ReadFile(dir + ".secrets/admin.password")
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, fmt.Sprintf("postgres://boombignose:%s@127.0.0.1:%s/boombignose?sslmode=disable", strings.TrimSpace(string(pw)), port))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	period := erpmodules.BusinessDate(time.Now())[:7]
	dates := func(input string) string {
		return strings.NewReplacer("2026-12", period, "2027-12-31", fmt.Sprintf("%04d-12-31", time.Now().Year()+1)).Replace(input)
	}
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, dates(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	files, err := filepath.Glob("../../../db/migrations/20261231002*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("no business migrations")
	}
	for _, f := range files {
		var installed bool
		if err := db.QueryRow(ctx, "select exists(select from public.erp_schema_migrations where filename=$1)", filepath.Base(f)).Scan(&installed); err != nil {
			t.Fatal(err)
		}
		if installed {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", f, err)
		}
	}
	org, employee, checker, session, clientID, deal := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	execSQL("update private.authentication_policy set totp_required=false where singleton")
	execSQL("insert into public.organizations(id,name,slug) values($1,'Flow Proof','flow-proof')", org)
	for i, u := range []string{employee, checker} {
		execSQL("insert into auth.users(id,email,email_confirmed_at) values($1,$2,now())", u, fmt.Sprintf("flow%d@synthetic.test", i))
		execSQL("insert into public.memberships(org_id,user_id,role) values($1,$2,'owner')", org, u)
	}
	execSQL("insert into auth.sessions(id,user_id,aal,not_after) values($1,$2,'aal1',now()+interval '1 hour')", session, employee)
	execSQL("insert into public.clients(id,org_id,name) values($1,$2,'Synthetic Buyer')", clientID, org)
	execSQL("insert into public.deals(id,org_id,client_id,title,stage,value_satang) values($1,$2,$3,'Synthetic service','won',53125)", deal, org, clientID)
	execSQL("update public.clients set credit_limit_satang=50000,credit_policy='block' where id=$1", clientID)
	year := time.Now().In(time.FixedZone("ICT", 7*3600)).Year()
	execSQL("insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values($1,$2,$4,$3,12),($1,$3,$4,$2,23)", org, employee, checker, year)
	signedSeed := func(user, query string, args ...any) {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, "select set_config('request.jwt.claim.sub',$1,true)", user); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, query, args...); err != nil {
			t.Fatalf("seed %s: %v", query, err)
		}
		if err = tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	execSQL("insert into public.org_sites values($1,'DGH9','Test site'),($1,'LONGSTAY','Longstay'),($1,'00000','Head office')", org)
	execSQL("insert into public.hospital_department_catalog values($1,'ICU','Test ward')", org)
	for _, pair := range [][2]string{{employee, checker}, {checker, employee}} {
		signedSeed(pair[0], "insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,approval_limit_satang) values($1,$2,'owner','{DGH9,LONGSTAY,00000}','{ICU}',60000)", org, pair[0])
		signedSeed(pair[1], "update public.staff_role_bindings set active=true,approved_by=$3 where org_id=$1 and user_id=$2", org, pair[0], pair[1])
	}
	execSQL("insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang) values($1,'DGH9','ICU',$2,60010)", org, year)
	execSQL("insert into public.products(org_id,sku,name,type,is_stockable) values($1,'FLOW-GAUZE','Synthetic gauze','goods',true)", org)
	// The warehouse sits in head-office branch 00000, one the staff are bound to: a stock reader bound to a branch never
	// sees a warehouse without one (owner answer of 2026-12-11 on item 266).
	execSQL("insert into public.org_branches(org_id,branch_code,name) values($1,'00000','Head office') on conflict do nothing", org)
	execSQL("insert into public.warehouses(org_id,code,name,home_branch) values($1,'FLOW-WH','Synthetic warehouse','00000')", org)
	checkerSession := uuid.NewString()
	execSQL("insert into auth.sessions(id,user_id,aal,not_after) values($1,$2,'aal1',now()+interval '1 hour')", checkerSession, checker)
	type scopedUser struct{ role, user, session, token string }
	var staff []scopedUser
	for _, role := range []string{"dept_requester", "longstay_crm", "sales", "crm_manager", "ar_claims_acct", "ar_claims_acct", "ap_accountant"} {
		staff = append(staff, scopedUser{role: role, user: uuid.NewString(), session: uuid.NewString()})
	}
	const seller, managerCRM, ar, otherSiteAR, ap = 2, 3, 4, 5, 6
	for i, v := range staff {
		execSQL("insert into auth.users(id,email,email_confirmed_at) values($1,$2,now())", v.user, v.user+"@synthetic.test")
		execSQL("insert into public.memberships(org_id,user_id,role) values($1,$2,'member')", org, v.user)
		execSQL("delete from public.user_roles where org_id=$1 and user_id=$2", org, v.user)
		execSQL("insert into public.user_roles(org_id,user_id,role_key) values($1,$2,$3)", org, v.user, v.role)
		sites := []string{"DGH9", "LONGSTAY", "00000"}
		if i == otherSiteAR {
			sites = []string{"LONGSTAY"}
		}
		limit := 0
		if i == managerCRM {
			limit = 4000000
		}
		signedSeed(employee, "insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,approval_limit_satang) values($1,$2,$3,$4,'{ICU}',$5)", org, v.user, v.role, sites, limit)
		signedSeed(checker, "update public.staff_role_bindings set active=true,approved_by=$3 where org_id=$1 and user_id=$2", org, v.user, checker)
		execSQL("insert into auth.sessions(id,user_id,aal,not_after) values($1,$2,'aal1',now()+interval '1 hour')", v.session, v.user)
	}
	execSQL("insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values($1,$2,$4,$3,3)", org, staff[0].user, checker, year)
	quote := uuid.NewString()
	execSQL("insert into public.quotes(id,org_id,client_id,number) values($1,$2,$3,'SYN-Q1')", quote, org, clientID)
	execSQL("insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang) values($1,$2,'Synthetic item',2,1245)", org, quote)
	signedSeed(employee, "update public.quotes set status='sent' where id=$1", quote)
	signedSeed(employee, "update public.quotes set status='accepted' where id=$1", quote)
	payroll := uuid.NewString()
	execSQL("insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,social_security_bps,social_security_cap_satang,created_by) values($1,$2,'regular','2026-12-01','2026-12-28',0,0,$3)", payroll, org, employee)
	for i, u := range []string{employee, checker} {
		salary := int64(10000 * (i + 1))
		execSQL(`insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,lines,gross_satang,deduction_satang,net_satang,employer_satang) values($1,$2,$3,'Synthetic staff','[{"code":"withholding_tax","amountSatang":321}]',$4,321,$5,0)`, org, payroll, u, salary, salary-321)
	}
	signedSeed(checker, "update public.payroll_runs set status='approved',approved_by=$1,approved_at=now() where id=$2", checker, payroll)
	claim, doc, original, raster := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	execSQL("insert into public.expense_claims(id,org_id,employee,number,title) values($1,$2,$3,'FLOW-OCR','Synthetic OCR claim')", claim, org, employee)
	execSQL("insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang) values($1,$2,'2026-12-13','other','Synthetic receipt',1234)", org, claim)
	for _, id := range []string{original, raster} {
		execSQL("insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by) values($1,$2,'expense_claim',$3,$4,'synthetic.png',100,'image/png',$5)", id, org, claim, org+"/expense_claim/"+claim+"/"+id, employee)
	}
	execSQL(`insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
 values($1,$2,'expense_claim',$3,$4,$5,1,1,repeat('a',64),repeat('b',64),'{}','{"amountSatang":1234}','{}','synthetic','[]',$6,gen_random_uuid())`, doc, org, claim, original, raster, employee)
	var rt *daemonRuntime
	var token, checkerToken string
	start := func() {
		t.Helper()
		env.Hospital = "1"
		rt, err = buildDaemon(ctx, daemonConfig{Env: env, DataDir: dir, CookieMasterKey: testDaemonKey(21)}, "")
		if err != nil {
			t.Fatal(err)
		}
		secret, err := bundle.ReadLocalJWTSecret(dir)
		if err != nil {
			t.Fatal(err)
		}
		svc, err := nativeauth.NewService(nativeauth.ServiceConfig{Store: rt.authStore, HS256Key: secret})
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range staff {
			staff[i].token, err = svc.MintAccessJWT(nativeauth.UserRecord{ID: v.user, Email: v.user + "@synthetic.test"}, nativeauth.SessionRecord{ID: v.session, UserID: v.user, AAL: erpwire.AAL1})
			if err != nil {
				t.Fatal(err)
			}
		}
		checkerToken, err = svc.MintAccessJWT(nativeauth.UserRecord{ID: checker, Email: "flow1@synthetic.test"}, nativeauth.SessionRecord{ID: checkerSession, UserID: checker, AAL: erpwire.AAL1})
		if err != nil {
			t.Fatal(err)
		}
		token, err = svc.MintAccessJWT(nativeauth.UserRecord{ID: employee, Email: "flow0@synthetic.test"}, nativeauth.SessionRecord{ID: session, UserID: employee, AAL: erpwire.AAL1})
		if err != nil {
			t.Fatal(err)
		}
	}
	start()
	defer func() { rt.Close() }()
	httpCall := func(t *testing.T, method, path, body string, status int) map[string]any {
		t.Helper()
		uri := "/api/v2/erp/" + dates(path)
		if strings.HasPrefix(path, "/api/") {
			uri = path
		}
		r := httptest.NewRequest(method, "http://127.0.0.1"+uri, strings.NewReader(dates(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt.server.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body.String(), status)
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	call := func(method, path, body string, status int) map[string]any {
		t.Helper()
		return httpCall(t, method, path, body, status)
	}
	conversion := fmt.Sprintf(`{"source_type":"deal","source_id":"%s","target":"invoice"}`, deal)
	call("POST", "conversions", conversion, 422)
	execSQL("update public.clients set credit_limit_satang=60000 where id=$1", clientID)
	var first, second map[string]any
	t.Run("simultaneous clicks", func(t *testing.T) {
		for name, result := range map[string]*map[string]any{"first": &first, "second": &second} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				*result = httpCall(t, "POST", "conversions", conversion, 200)
			})
		}
	})
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("different targets on simultaneous clicks: %v, %v", first, second)
	}
	invoice := first
	if invoice["total_satang"] != float64(53125) {
		t.Fatal(invoice)
	}
	if repeat := call("POST", "conversions", conversion, 200); !reflect.DeepEqual(invoice, repeat) {
		t.Fatal(repeat)
	}
	quoteJSON := fmt.Sprintf(`{"source_type":"quote","source_id":"%s","target":"invoice"}`, quote)
	quoteInvoice := call("POST", "conversions", quoteJSON, 200)
	if quoteInvoice["total_satang"] != float64(2490) {
		t.Fatal(quoteInvoice)
	}
	// The accepted handoff uses ordinary members for the seller, discount signer and AR posting.
	arClient, arQuote := uuid.NewString(), uuid.NewString()
	execSQL("insert into public.clients(id,org_id,name) values($1,$2,'Synthetic AR client')", arClient, org)
	execSQL("insert into public.quotes(id,org_id,client_id,owner,number) values($1,$2,$3,$4,'SYN-00000-2026-1')", arQuote, org, arClient, staff[seller].user)
	execSQL("insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang,tax_rate_bps) values($1,$2,'Synthetic AR package',1,40000000,0)", org, arQuote)
	execSQL("update public.quotes set discount_satang=4000000 where id=$1", arQuote)
	arBody := fmt.Sprintf(`{"source_type":"quote","source_id":"%s","target":"invoice"}`, arQuote)
	arApprove := fmt.Sprintf(`{"source_id":"%s"}`, arQuote)
	savedToken := token
	token = staff[seller].token
	call("POST", "conversions/approve-discount", arApprove, 403)
	token = staff[managerCRM].token
	call("POST", "conversions/approve-discount", arApprove, 200)
	call("POST", "conversions", arBody, 403)
	token = staff[ar].token
	call("POST", "conversions", arBody, 403)
	signedSeed(staff[seller].user, "update public.quotes set status='sent' where id=$1", arQuote)
	signedSeed(staff[seller].user, "update public.quotes set status='accepted' where id=$1", arQuote)
	token = staff[ap].token
	call("GET", "conversions/accepted-quotes", "", 403)
	call("POST", "conversions", arBody, 403)
	token = staff[otherSiteAR].token
	if got := call("GET", "conversions/accepted-quotes", "", 200); len(got["items"].([]any)) != 0 {
		t.Fatal(got)
	}
	call("POST", "conversions", arBody, 403)
	token = staff[ar].token
	if got := call("GET", "conversions/accepted-quotes", "", 200); len(got["items"].([]any)) != 1 || got["items"].([]any)[0].(map[string]any)["id"] != arQuote {
		t.Fatal(got)
	}
	execSQL("update public.clients set credit_policy='block',credit_limit_satang=35000000 where id=$1", arClient)
	if got := call("POST", "conversions", arBody, 422); got["error"] != "credit_hold" {
		t.Fatal(got)
	}
	execSQL("update public.clients set credit_limit_satang=36000000 where id=$1", arClient)
	arInvoice := call("POST", "conversions", arBody, 200)
	if arInvoice["total_satang"] != float64(36000000) {
		t.Fatal(arInvoice)
	}
	token = savedToken
	contractJSON := strings.Replace(conversion, "invoice", "longstay", 1)
	originalToken := token
	token = staff[1].token
	contract := call("POST", "conversions", contractJSON, 200)
	token = originalToken
	pr := `{"id":"PR-101","site_code":"DGH9","department_code":"ICU","sku":"FLOW-GAUZE","qty":2,"unit_price_satang":30000}`
	call("POST", "procurement/requisitions", strings.Replace(pr, "30000", "30006", 1), 422)
	token = staff[0].token
	call("POST", "procurement/requisitions", pr, 200)
	call("POST", "procurement/requisitions/approve", `{"id":"PR-101"}`, 403)
	call("POST", "ess/requests", `{"kind":"leave","date":"2026-12-12","days":1}`, 200)
	if own := call("GET", "ess/me", "", 200); len(own["requests"].([]any)) != 1 || len(own["payslips"].([]any)) != 0 {
		t.Fatal(own)
	}
	token = originalToken
	ref := `{"id":"PR-101"}`

	token, checkerToken = checkerToken, token
	call("POST", "procurement/requisitions/approve", ref, 200)
	token, checkerToken = checkerToken, token
	call("POST", "procurement/rfq-award", `{"id":"PR-101","quotes":[{"vendor":"V1","unit_price_satang":29000,"lead_time_days":2},{"vendor":"V2","unit_price_satang":30000,"lead_time_days":4}]}`, 200)
	receipt := `{"no":"GRN-101","po_no":"PO-PR-101","date":"2026-12-03","lines":[{"sku":"FLOW-GAUZE","qty":2,"lot_no":"GA101","expiry":"2027-12-31","warehouse":"FLOW-WH"}]}`
	// The receipt form offers the organisation's warehouses before the book has seen any receipt.
	if listed, _ := json.Marshal(call("GET", "overview", "", 200)["supply_chain"].(map[string]any)["warehouses"]); !strings.Contains(string(listed), `"code":"FLOW-WH"`) {
		t.Fatalf("overview warehouses before the first receipt: %s", listed)
	}
	call("POST", "supply/goods-receipts", receipt, 403)
	token, checkerToken = checkerToken, token
	call("POST", "supply/goods-receipts", receipt, 200)
	token, checkerToken = checkerToken, token
	bill := `{"po_no":"PO-PR-101","bill_no":"B101","lines":[{"sku":"FLOW-GAUZE","qty":2,"unit_price_satang":29000}]}`
	held := strings.NewReplacer("B101", "B-HOLD", "29000", "30000").Replace(bill)
	if got := call("POST", "supply/three-way-match", held, 200); got["status"] != "HELD" {
		t.Fatal(got)
	}
	if got := call("POST", "supply/three-way-match", bill, 200); got["status"] != "MATCHED" {
		t.Fatal(got)
	}
	pay := `{"po_no":"PO-PR-101","bill_no":"B101","withholding":{"base_satang":58000,"rate_bps":300,"form":"PND.53","income_type":"service_40_8"}}`
	call("POST", "accounting/payments/release", pay, 403)
	token, checkerToken = checkerToken, token
	call("POST", "accounting/payments/release", pay, 200)
	token, checkerToken = checkerToken, token
	call("GET", "ess/me?employee_id="+checker, "", 403)
	call("POST", "ess/requests", `{"kind":"leave","date":"2026-12-15","days":1}`, 200)
	execSQL("insert into public.hr_overtime_windows(org_id,id,name,starts_on,ends_on,max_minutes) values($1,$2,'Synthetic OT','2026-12-01','2026-12-28',120)", org, uuid.NewString())
	call("POST", "ess/requests", `{"kind":"ot","date":"2026-12-14","minutes":30}`, 200)
	token = staff[0].token
	call("POST", "ess/requests", `{"kind":"ot","date":"2026-12-14","minutes":20}`, 200)
	token = originalToken
	expense := fmt.Sprintf(`{"kind":"expense","date":"2026-12-13","amount_satang":1234,"receipt_ref":"%s"}`, doc)
	token, checkerToken = checkerToken, token
	call("POST", "ess/requests", expense, 403)
	token, checkerToken = checkerToken, token
	if got := call("POST", "ess/requests", expense, 200); got["id"] != claim {
		t.Fatal(got)
	}
	var manager string
	if err := db.QueryRow(ctx, "select owner from public.activities where org_id=$1 and record_type='expense_claim' and record_id=$2", org, claim).Scan(&manager); err != nil || manager != checker {
		t.Fatal(manager, err)
	}
	call("POST", "/api/v2/hospital/df/statements", `{"ref":"SYN-DF","input":{"period":"2026-12","doctors":[{"doctor_ref":"SYN-DR","contracts":[{"income_type":"40(6)","fixed_satang":10000}]}]}}`, 201)
	call("POST", "/api/v2/hospital/vat/periods", `{"branch":"00000","period":"2026-12","input":{"revenue":[{"class":"MEDICAL","amount_satang":90000},{"class":"COSMETIC","amount_satang":10000}],"common_input_vat_satang":10700}}`, 201)
	tax := call("GET", "tax/withholding?period=2026-12", "", 200)
	if len(tax["pp30"].([]any)) != 1 {
		t.Fatal(tax)
	}
	var doctor, supplier bool
	for _, x := range tax["certificates"].([]any) {
		v := x.(map[string]any)
		doctor = doctor || v["payee_ref"] == "SYN-DR" && v["wht_satang"] == float64(300)
		supplier = supplier || v["payee_ref"] == "V1" && v["wht_satang"] == float64(1740)
	}
	if !doctor || !supplier {
		t.Fatal(tax)
	}
	before := call("GET", "ess/me", "", 200)
	slips := before["payslips"].([]any)
	if len(slips) != 1 || slips[0].(map[string]any)["gross_satang"] != float64(10000) || slips[0].(map[string]any)["wht_satang"] != float64(321) {
		t.Fatal(slips)
	}
	if len(before["requests"].([]any)) != 3 || len(before["leave_balances"].([]any)) != 1 {
		t.Fatal(before)
	}
	rt.Close()
	if err := bundle.StopPostgres(layout, dir); err != nil {
		t.Fatal(err)
	}
	if err := bundle.EnsurePostgres(ctx, layout, dir); err != nil {
		t.Fatal(err)
	}
	db.Reset()
	start()
	savedToken = token
	token = staff[ar].token
	if got := call("POST", "conversions", arBody, 200); !reflect.DeepEqual(got, arInvoice) {
		t.Fatal(got)
	}
	var arCount int
	if err := db.QueryRow(ctx, "select count(*) from public.invoices i join private.erp_ar_quote_receipts r on (r.org_id,r.invoice_id)=(i.org_id,i.id) join public.quotes q on (q.org_id,q.id)=(i.org_id,i.source_quote_id) where q.id=$1 and q.discount_decided_by=$2 and r.actor_id=$3 and i.amount_satang=36000000 and i.quote_invoice_sealed", arQuote, staff[managerCRM].user, staff[ar].user).Scan(&arCount); err != nil || arCount != 1 {
		t.Fatalf("signed AR posting count %d: %v", arCount, err)
	}
	token = savedToken
	if out := call("POST", "conversions", conversion, 200); !reflect.DeepEqual(out, invoice) {
		t.Fatal(out)
	}
	if got := call("GET", "ess/me", "", 200); !reflect.DeepEqual(got, before) {
		t.Fatal(got)
	}
	if got := call("POST", "conversions", quoteJSON, 200); !reflect.DeepEqual(got, quoteInvoice) {
		t.Fatal(got)
	}
	if got := call("POST", "conversions", contractJSON, 200); !reflect.DeepEqual(got, contract) {
		t.Fatal(got)
	}
	listing := call("GET", "procurement/requisitions", "", 200)
	if rows := listing["requisitions"].([]any); len(rows) != 1 || rows[0].(map[string]any)["status"] != "ORDERED" {
		t.Fatal(listing)
	}
	if got := call("GET", "tax/withholding?period=2026-12", "", 200); !reflect.DeepEqual(got, tax) {
		t.Fatal(got)
	}
	var committed, spent int64
	if err := db.QueryRow(ctx, "select committed_satang,spent_satang from public.department_budgets where org_id=$1", org).Scan(&committed, &spent); err != nil || committed != 0 || spent != 58000 {
		t.Fatalf("budget %d/%d: %v", committed, spent, err)
	}
	var count int
	var balance int64
	if err := db.QueryRow(ctx, "select count(*),sum(amount_satang) from public.invoices where org_id=$1 and converted_deal_id=$2", org, deal).Scan(&count, &balance); err != nil || count != 1 || balance != 53125 {
		t.Fatalf("saved invoices=%d amount=%d err=%v", count, balance, err)
	}
}

func TestERPProcurementApprovalLimitsAndScope(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, true)
	maker, checker := actors["member-a"], actors["owner-a"]
	grant := func(name, key, dep string, limit int64, user erpwire.Actor) {
		t.Helper()
		keys := strings.Fields(key)
		m := erpwire.Membership{UserID: user.UserID(), OrgID: user.OrgID(), Role: erpwire.Member, Permissions: keys, RoleGrants: []erpwire.RoleGrant{{RoleKey: name, Permissions: keys, SiteCodes: []string{"DGH9"}, DepartmentCodes: []string{dep}, ApprovalLimitSatang: limit}}}
		a, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user.UserID(), Assurance: erpwire.AAL1, ExpiresAt: erpTestNow.Add(time.Hour), FactorStateKnown: true}, m, false, erpTestNow)
		if err != nil {
			t.Fatal(err)
		}
		actors[name] = a
	}
	grant("dept_requester", "requisitions:access requisitions:create", "ICU", 0, maker)
	grant("dept_manager", "requisitions:access requisitions:approve", "ICU", 99, checker)
	grant("procurement_mgr", "requisitions:access requisitions:approve purchases:access purchases:approve", "ER", 1000, checker)
	grant("grp_cfo", "finance:access finance:approve requisitions:access requisitions:approve", "ICU", 100, checker)
	path := "/api/v2/erp/procurement/requisitions"
	input := erpmodules.RequisitionInput{ID: "PR-DOA", Site: "DGH9", Department: "ICU", SKU: "SUP-GAUZE-4", Qty: 1, UnitPrice: 100}
	if code, row := call("dept_requester", "POST", path, input); code != 200 {
		t.Fatal(code, row)
	}
	for _, role := range []string{"dept_manager", "procurement_mgr"} {
		if code, body := call(role, "POST", path+"/approve", erpmodules.RequisitionRef{ID: input.ID}); code != 403 {
			t.Fatal(code, body)
		}
	}
	if code, rows := call("procurement_mgr", "GET", path, nil); code != 200 || len(rows["requisitions"].([]any)) != 0 {
		t.Fatal(code, rows)
	}
	if code, row := call("grp_cfo", "POST", path+"/approve", erpmodules.RequisitionRef{ID: input.ID}); code != 200 || row["status"] != "APPROVED" {
		t.Fatal(code, row)
	}
}

// Records the store operation reached by each HTTP route. The migrated fixture
// independently exercises those operations with real role bindings and rows.
type arHandoffStore struct {
	erpwire.ReadTx
	erpwire.WriteTx
	t *testing.T
}

func (s arHandoffStore) Read(ctx context.Context, a erpwire.Actor, f func(erpwire.ReadTx) error) error {
	return f(s)
}
func (s arHandoffStore) Write(ctx context.Context, a erpwire.Actor, f func(erpwire.WriteTx) error) error {
	return f(s)
}
func (s arHandoffStore) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	if q.Table != "erp_ar_accepted_quote_queue" || q.Limit != 50 || !reflect.DeepEqual(q.Columns, []string{"id", "number", "site_code", "total_satang"}) {
		s.t.Fatalf("unexpected handoff read: %+v", q)
	}
	return erpwire.Selection{}, nil
}
func (s arHandoffStore) Command(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	if name != "erp_ar_invoice_from_quote" || len(args) != 2 || args["p_quote_id"] != "bbbbbbbb-1111-4111-8111-bbbbbbbbbbbb" || args["p_org_id"] != "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" {
		s.t.Fatalf("unexpected handoff command: %s %+v", name, args)
	}
	return json.RawMessage(`{"target":"invoice","total_satang":36000000}`), nil
}

func TestERPQuoteHandoffRoleRouting(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, false, func(rt *daemonRuntime) { rt.erpStore = arHandoffStore{t: t} })
	now := erpTestNow
	type fixture struct {
		role        string
		permissions []string
		want        int
	}
	for _, f := range []fixture{
		{"ar_claims_acct", []string{"finance:access", "finance:create", "clients:access"}, 200},
		{"ap_accountant", []string{"finance:access", "finance:create"}, 403},
		{"crm_manager", []string{"quotes:access", "quotes:approve"}, 403},
	} {
		t.Run(f.role, func(t *testing.T) {
			original := actors["member-a"]
			actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: original.UserID(), FactorStateKnown: true, Assurance: erpwire.AAL1, ExpiresAt: now.Add(time.Hour)}, erpwire.Membership{OrgID: original.OrgID(), UserID: original.UserID(), Role: erpwire.Member, Permissions: f.permissions, RoleGrants: []erpwire.RoleGrant{{RoleKey: f.role, SiteCodes: []string{"DGH9"}, Permissions: f.permissions}}}, false, now)
			if err != nil {
				t.Fatal(err)
			}
			actors[f.role] = actor
			for _, r := range []struct {
				method, path string
				body         any
			}{
				{"GET", "/api/v2/erp/conversions/accepted-quotes", nil},
				{"POST", "/api/v2/erp/conversions", map[string]string{"source_type": "quote", "source_id": "bbbbbbbb-1111-4111-8111-bbbbbbbbbbbb", "target": "invoice"}},
			} {
				status, body := call(f.role, r.method, r.path, r.body)
				if status != f.want {
					t.Fatalf("%s %s = %d %v, want %d", r.method, r.path, status, body, f.want)
				}
			}
		})
	}
}

func TestERPCloseReviewRoutes(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, true)
	org := actors["owner-a"].OrgID()
	actors["accountant"] = businessTestActor(t, "accountant", actors["accountant-a"].UserID(), org, "finance:access finance:create finance:edit")
	actors["clerk"] = businessTestActor(t, "dept_requester", actors["member-a"].UserID(), org, "requisitions:access requisitions:create")
	check := func(want int, user, method, path string, body any) map[string]any {
		t.Helper()
		got, res := call(user, method, "/api/v2/erp/accounting/close"+path, body)
		if got != want {
			t.Fatalf("%s %s %s = %d %v, want %d", user, method, path, got, res, want)
		}
		return res
	}
	nov := map[string]string{"period": "2026-11"}
	back := map[string]string{"period": "2026-11", "note": "ค่าเสื่อมราคายังไม่ลง"}

	// A clerk is signed in but holds no finance grant: 403, never 401.
	check(403, "clerk", "GET", "", nil)
	check(403, "clerk", "POST", "/approve", nov)
	check(403, "clerk", "POST", "/return", back)

	res := check(200, "accountant", "GET", "", nil)
	if res["period"] != "2026-11" || res["status"] != "open" || res["can_submit"] != true || res["can_approve"] != false {
		t.Fatalf("accountant view: %v", res)
	}
	check(200, "accountant", "POST", "/submit", nov)
	check(403, "accountant", "POST", "/approve", nov)

	// The owner sends it back with a reason; the reason is required.
	check(400, "owner-a", "POST", "/return", nov)
	check(200, "owner-a", "POST", "/return", back)
	res = check(200, "owner-a", "GET", "?period=2026-11", nil)
	if res["status"] != "open" || res["can_approve"] != true {
		t.Fatalf("after send-back: %v", res)
	}
	if review := res["review"].(map[string]any); review["note"] != back["note"] || review["cycle"] != json.Number("2") {
		t.Fatalf("send-back review: %v", review)
	}

	check(200, "accountant", "POST", "/submit", nov)
	check(422, "owner-a", "POST", "/approve", nov) // depreciation for November is still owed
	for _, code := range []string{"FA-MRI-01", "FA-CT-01", "FA-VENT-06", "FA-AMB-01"} {
		if got, res := call("accountant", "POST", "/api/v2/erp/accounting/depreciation", map[string]string{"asset_code": code, "period": "2026-11"}); got != 200 {
			t.Fatalf("depreciation %s = %d %v", code, got, res)
		}
	}
	check(200, "owner-a", "POST", "/approve", nov)
	res = check(200, "owner-a", "GET", "?period=2026-11", nil)
	if res["status"] != "closed" || res["lock_date"] != "2026-11-30" {
		t.Fatalf("approved: %v", res)
	}
	check(409, "owner-a", "POST", "/return", back)
}

type saleDocumentStore struct {
	arHandoffStore
	calls     int
	rows      []erpwire.Row
	query     erpwire.Select
	org       string
	missing   bool
	ambiguous bool
}

func (s *saleDocumentStore) Read(_ context.Context, a erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	s.org = a.OrgID()
	return fn(s)
}
func (s *saleDocumentStore) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	s.calls++
	s.query = q
	if s.rows != nil {
		return erpwire.Selection{Rows: s.rows, HasMore: s.ambiguous}, nil
	}
	if s.missing {
		return erpwire.Selection{}, nil
	}
	return erpwire.Selection{HasMore: s.ambiguous, Rows: []erpwire.Row{{"kind": q.Where[0].Value, "id": q.Where[1].Value, "invoice": "absent"}}}, nil
}

func TestSaleDocumentBatch(t *testing.T) {
	const path = "/api/v2/erp/conversions?kind="
	const id = "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"
	const other = "bbbbbbbb-1111-4111-8111-bbbbbbbbbbbb"
	const pair = "&id=" + id + "&id=" + other
	store := &saleDocumentStore{}
	call, actors := erpTestAPI(t, false, func(rt *daemonRuntime) { rt.erpStore = store })
	member := actors["member-a"]
	actors["ar"] = businessTestActor(t, "ar_claims_acct", member.UserID(), member.OrgID(), "finance:access finance:create")
	actors["reader"] = businessTestActor(t, "reader", member.UserID(), member.OrgID(), "deals:access quotes:access finance:access")
	for _, kind := range []string{"quote", "deal", "handoff"} {
		actor := "reader"
		if kind == "handoff" {
			actor = "ar"
		}
		store.calls = 0
		store.rows = []erpwire.Row{{"kind": kind, "id": other}}
		code, body := call(actor, "GET", path+kind+pair+"&org_id=other", nil)
		items, _ := body["items"].([]any)
		if code != 200 || len(items) != 1 || items[0].(map[string]any)["id"] != other ||
			store.org != member.OrgID() || store.calls != 1 || store.query.Table != "erp_sale_documents" || store.query.Limit != 2 ||
			!reflect.DeepEqual(store.query.Where, []erpwire.Predicate{{Column: "kind", Op: erpwire.Equal, Value: kind}, {Column: "id", Op: erpwire.In, Value: []string{id, other}}}) {
			t.Fatalf("expected one scoped read omitting hidden ids: %d %v %v", code, body, store.query)
		}
	}
	store.calls = 0
	oversize := ""
	for n := range 51 {
		oversize += fmt.Sprintf("&id=aaaaaaaa-1111-4111-8111-%012d", n)
	}
	for _, tc := range []struct {
		actor, suffix string
		want          int
	}{
		{"reader", "quote" + pair + "&id=bad", 400}, {"reader", "deal" + pair + "&id=" + id, 400},
		{"reader", "quote" + oversize, 400}, {"reader", "invoice" + pair, 400},
		{"reader", "handoff" + pair, 403}, {"ar", "quote" + pair, 403}, {"missing", "deal" + pair, 401},
	} {
		if got, _ := call(tc.actor, "GET", path+tc.suffix, nil); got != tc.want || store.calls != 0 {
			t.Fatalf("invalid batch reached store or wrong status: %d, want %d", got, tc.want)
		}
	}
	store.rows, store.missing = nil, true
	if code, body := call("reader", "GET", path+"quote"+pair, nil); code != 200 || !reflect.DeepEqual(body["items"], []any{}) {
		t.Fatalf("hidden batch should return an empty list: %d %v", code, body)
	}
	row := erpwire.Row{"kind": "quote", "id": id}
	for _, tc := range []struct {
		rows []erpwire.Row
		more bool
	}{
		{[]erpwire.Row{row, row}, false},
		{[]erpwire.Row{{"kind": "deal", "id": id}}, false},
		{[]erpwire.Row{{"kind": "quote", "id": member.UserID()}}, false},
		{[]erpwire.Row{row}, true},
	} {
		store.rows, store.ambiguous = tc.rows, tc.more
		if code, body := call("reader", "GET", path+"quote"+pair, nil); code != 404 || body["items"] != nil {
			t.Fatalf("ambiguous or unrelated batch returned: %d %v", code, body)
		}
	}
}

func TestSaleDocumentRead(t *testing.T) {
	store := &saleDocumentStore{}
	call, actors := erpTestAPI(t, false, func(rt *daemonRuntime) {
		rt.erpStore = store
		rt.env.Hospital = "1" // the long-stay kind belongs to the hospital module
	})
	actors["reader"] = businessTestActor(t, "reader", actors["member-a"].UserID(), actors["member-a"].OrgID(), "deals:access quotes:access finance:access longstay:access")
	const path = "/api/v2/erp/conversions?kind="
	const id = "bbbbbbbb-1111-4111-8111-bbbbbbbbbbbb"
	for _, kind := range []string{"deal", "quote", "invoice", "longstay"} {
		code, body := call("reader", "GET", path+kind+"&id="+id+"&org_id=other", nil)
		if code != 200 || body["id"] != id || body["kind"] != kind || store.org != actors["owner-a"].OrgID() ||
			store.query.Table != "erp_sale_documents" || store.query.Limit != 1 ||
			!reflect.DeepEqual(store.query.Where, []erpwire.Predicate{{Column: "kind", Op: erpwire.Equal, Value: kind}, {Column: "id", Op: erpwire.Equal, Value: id}}) {
			t.Fatalf("%s read: %d %v, query %v", kind, code, body, store.query)
		}
	}
	actors["ar"] = businessTestActor(t, "ar_claims_acct", actors["member-a"].UserID(), actors["member-a"].OrgID(), "finance:access finance:create")
	if code, _ := call("ar", "GET", path+"handoff&id="+id, nil); code != 200 {
		t.Errorf("handoff read = %d", code)
	}
	for _, missing := range []bool{true, false} {
		store.missing, store.ambiguous = missing, !missing
		if code, body := call("reader", "GET", path+"deal&id="+id, nil); code != 404 || body["invoice"] != nil {
			t.Errorf("uncertain read = %d %v", code, body)
		}
	}
	actors["seller"] = businessTestActor(t, "sales", actors["member-a"].UserID(), actors["member-a"].OrgID(), "deals:access")
	for _, tc := range []struct {
		actor, suffix string
		want          int
	}{
		{"seller", "invoice&id=" + id, 403}, {"seller", "longstay&id=" + id, 403}, {"seller", "handoff&id=" + id, 403},
		{"ar", "quote&id=" + id, 403}, {"reader", "handoff&id=" + id, 403},
		{"owner-a", "quote&id=bad", 400}, {"owner-a", "unknown&id=" + id, 400}, {"missing", "deal&id=" + id, 401},
	} {
		store.org = ""
		if got, _ := call(tc.actor, "GET", path+tc.suffix, nil); got != tc.want || store.org != "" {
			t.Fatalf("%s %s = %d, want %d without read", tc.actor, tc.suffix, got, tc.want)
		}
	}
}
