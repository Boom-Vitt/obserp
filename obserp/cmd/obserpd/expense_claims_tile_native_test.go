package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// Finance overview's pending_expense_claims_satang and pending_expense_claims_baht (displayed as "ค่าใช้จ่ายรออนุมัติ") must equal the
// sum of unarchived submitted expense claims visible to the caller's role in /api/v2/finance/expenses.
func TestExpenseClaimsTileNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	id := func(n int) string { return fmt.Sprintf("c0700000-0000-4000-8000-%012d", n) }

	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into public.organizations(id, name, slug) values ($1, 'Expense tile test', 'expense-tile-test')`, []any{id(1)}},
		{`insert into auth.users(id, email, email_confirmed_at) values ($1, 'e13-10@synthetic.invalid', now()), ($2, 'e13-11@synthetic.invalid', now()), ($3, 'e13-12@synthetic.invalid', now()), ($4, 'e13-13@synthetic.invalid', now())`, []any{id(10), id(11), id(12), id(13)}},
		{`insert into public.memberships(org_id, user_id, role) values ($1, $2, 'admin'), ($1, $3, 'member'), ($1, $4, 'member'), ($1, $5, 'member')`, []any{id(1), id(10), id(11), id(12), id(13)}},
		{`delete from public.user_roles where org_id = $1`, []any{id(1)}},
		{`insert into public.user_roles(org_id, user_id, role_key) values ($1, $2, 'admin'), ($1, $3, 'grp_cfo'), ($1, $4, 'ap_accountant'), ($1, $5, 'sales')`, []any{id(1), id(10), id(11), id(12), id(13)}},
		{`insert into public.hr_leave_allowances(org_id, employee_id, year, manager_id, quota_days) values ($1, $2, extract(year from (now() at time zone 'Asia/Bangkok'))::integer, $3, 0)`, []any{id(1), id(12), id(11)}},
		{`insert into public.expense_claims(id, org_id, number, employee, title, status, submitted_at, decided_by, decided_at, decision_note, paid_at, archived_at) values
  ('c0700000-0000-4000-8000-000000000101', $1, 'EXP-E13-01', $4, 'Submitted managed 1', 'submitted', now(), null, null, null, null, null),
  ('c0700000-0000-4000-8000-000000000102', $1, 'EXP-E13-02', $4, 'Submitted managed 2', 'submitted', now(), null, null, null, null, null),
  ('c0700000-0000-4000-8000-000000000103', $1, 'EXP-E13-03', $3, 'Submitted manager own', 'submitted', now(), null, null, null, null, null),
  ('c0700000-0000-4000-8000-000000000104', $1, 'EXP-E13-04', $5, 'Submitted sales 1', 'submitted', now(), null, null, null, null, null),
  ('c0700000-0000-4000-8000-000000000105', $1, 'EXP-E13-05', $5, 'Submitted sales 2', 'submitted', now(), null, null, null, null, null),
  ('c0700000-0000-4000-8000-000000000106', $1, 'EXP-E13-06', $4, 'Draft excluded', 'draft', null, null, null, null, null, null),
  ('c0700000-0000-4000-8000-000000000107', $1, 'EXP-E13-07', $4, 'Approved excluded', 'approved', now(), $2, now(), null, null, null),
  ('c0700000-0000-4000-8000-000000000108', $1, 'EXP-E13-08', $5, 'Rejected excluded', 'rejected', now(), $2, now(), 'Rejected test note', null, null),
  ('c0700000-0000-4000-8000-000000000109', $1, 'EXP-E13-09', $5, 'Paid excluded', 'paid', now(), $2, now(), null, now(), null),
  ('c0700000-0000-4000-8000-000000000110', $1, 'EXP-E13-10', $4, 'Archived submitted excluded', 'submitted', now(), null, null, null, null, now())`, []any{id(1), id(10), id(11), id(12), id(13)}},
		{`insert into public.expense_lines(id, org_id, claim_id, spent_on, description, amount_satang, position) values
  ('c0700000-0000-4000-8000-000000000201', $1, 'c0700000-0000-4000-8000-000000000101', '2090-02-01', 'Hotel', 215000, 0),
  ('c0700000-0000-4000-8000-000000000202', $1, 'c0700000-0000-4000-8000-000000000102', '2090-02-01', 'Taxi 1', 15000, 0),
  ('c0700000-0000-4000-8000-000000000203', $1, 'c0700000-0000-4000-8000-000000000102', '2090-02-01', 'Taxi 2', 16000, 1),
  ('c0700000-0000-4000-8000-000000000204', $1, 'c0700000-0000-4000-8000-000000000103', '2090-02-01', 'Flight', 105000, 0),
  ('c0700000-0000-4000-8000-000000000205', $1, 'c0700000-0000-4000-8000-000000000104', '2090-02-01', 'Client meal', 120000, 0),
  ('c0700000-0000-4000-8000-000000000206', $1, 'c0700000-0000-4000-8000-000000000105', '2090-02-01', 'Booth supply', 212000, 0),
  ('c0700000-0000-4000-8000-000000000207', $1, 'c0700000-0000-4000-8000-000000000106', '2090-02-01', 'Draft', 99000, 0),
  ('c0700000-0000-4000-8000-000000000208', $1, 'c0700000-0000-4000-8000-000000000107', '2090-02-01', 'Approved', 88000, 0),
  ('c0700000-0000-4000-8000-000000000209', $1, 'c0700000-0000-4000-8000-000000000108', '2090-02-01', 'Rejected', 77000, 0),
  ('c0700000-0000-4000-8000-000000000210', $1, 'c0700000-0000-4000-8000-000000000109', '2090-02-01', 'Paid', 66000, 0),
  ('c0700000-0000-4000-8000-000000000211', $1, 'c0700000-0000-4000-8000-000000000110', '2090-02-01', 'Archived', 55000, 0)`, []any{id(1)}},
	} {
		if _, err := db.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'e13-%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(61)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	parseInt64 := func(v any) int64 {
		t.Helper()
		s := strings.TrimSpace(fmt.Sprint(v))
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatalf("parseInt64(%v): %v", v, err)
		}
		return n
	}

	for _, tc := range []struct {
		name       string
		userNum    int
		wantCount  int64
		wantSatang int64
		wantBaht   string
	}{
		{name: "admin sees all 5 submitted claims", userNum: 10, wantCount: 5, wantSatang: 683000, wantBaht: "6830.00"},
		{name: "grp_cfo manager sees own plus managed claims", userNum: 11, wantCount: 3, wantSatang: 351000, wantBaht: "3510.00"},
		{name: "ap_accountant claimant sees only own claims", userNum: 12, wantCount: 2, wantSatang: 246000, wantBaht: "2460.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{
				"email":    fmt.Sprintf("e13-%d@synthetic.invalid", tc.userNum),
				"password": password,
			}, nil)
			readAllClose(t, login)
			cookie := findSessionCookie(login, rt.vault.Name())
			if login.StatusCode != 200 || cookie == nil {
				t.Fatalf("login e13-%d returned %d", tc.userNum, login.StatusCode)
			}

			getJSON := func(path string, dst any) {
				t.Helper()
				req, err := http.NewRequest("GET", server.URL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(cookie)
				req.AddCookie(&http.Cookie{Name: "active_org", Value: id(1)})
				req.Header.Set("Origin", server.URL)
				req.Header.Set("Sec-Fetch-Site", "same-origin")
				res, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				raw := readAllClose(t, res)
				if res.StatusCode != 200 {
					t.Fatalf("GET %s returned %d: %s", path, res.StatusCode, raw)
				}
				dec := json.NewDecoder(strings.NewReader(string(raw)))
				dec.UseNumber()
				if err := dec.Decode(dst); err != nil {
					t.Fatalf("decode %s: %v (%s)", path, err, raw)
				}
			}

			var ov struct {
				Snapshot map[string]any `json:"snapshot"`
			}
			getJSON("/api/v2/finance/overview", &ov)

			var exp struct {
				Items []map[string]any `json:"items"`
			}
			getJSON("/api/v2/finance/expenses", &exp)

			var listCount, listSatang int64
			for _, item := range exp.Items {
				if strings.EqualFold(fmt.Sprint(item["status"]), "submitted") {
					listCount++
					listSatang += parseInt64(item["net_satang"])
				}
			}

			gotCount := parseInt64(ov.Snapshot["pending_expense_claims_count"])
			gotSatang := parseInt64(ov.Snapshot["pending_expense_claims_satang"])
			gotBaht := fmt.Sprint(ov.Snapshot["pending_expense_claims_baht"])

			if gotCount != tc.wantCount || listCount != tc.wantCount {
				t.Fatalf("pending_expense_claims_count=%d submitted_list_count=%d want=%d", gotCount, listCount, tc.wantCount)
			}
			if gotSatang != tc.wantSatang || listSatang != tc.wantSatang {
				t.Fatalf("pending_expense_claims_satang=%d submitted_list_satang=%d want=%d", gotSatang, listSatang, tc.wantSatang)
			}
			if gotBaht != tc.wantBaht {
				t.Fatalf("pending_expense_claims_baht=%q want=%q", gotBaht, tc.wantBaht)
			}
		})
	}
}
