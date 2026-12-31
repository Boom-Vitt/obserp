package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// Owner decision 2026-12-07 (20261231098820): ordinary staff see and file only their own leave and see only their own
// payslips. A plain member and the sales, telesale, warehouse, clinic_staff and practitioner roles get nothing of a
// colleague (no employee list, national ID, tax ID or bank details); the assigned manager still decides leave for
// their own people; the accountant keeps social-security reporting but no employee list, and cannot change HR.
func TestStaffHROwnRecordsNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/staff_hr.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'staffhr%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(94)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	id := func(n int) string { return fmt.Sprintf("c0940000-0000-4000-8000-%012d", n) }
	users := map[string]int{"owner": 10, "member": 11, "colleague": 12, "manager": 13, "accountant": 14,
		"sales": 15, "telesale": 16, "warehouse": 17, "clinic_staff": 18, "practitioner": 19, "walker": 30}
	cookies := map[string]*http.Cookie{}
	for who, n := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("staffhr%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		if cookies[who] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[who] == nil {
			t.Fatalf("login %s returned %d", who, res.StatusCode)
		}
	}
	call := func(who, method, path, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, server.URL+path, strings.NewReader(body))
		r.RequestURI = ""
		r.AddCookie(cookies[who])
		r.AddCookie(&http.Cookie{Name: "active_org", Value: id(1)})
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(readAllClose(t, res))
	}
	// asUser runs fn in a transaction as the signed-in user, the way the kernel's own reads run.
	asUser := func(who string, fn func(tx pgx.Tx) error) error {
		t.Helper()
		var sessionID string
		if err := db.QueryRow(ctx, "select id::text from auth.sessions where user_id=$1 order by created_at desc limit 1", id(users[who])).Scan(&sessionID); err != nil {
			t.Fatal(err)
		}
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal1"}`, id(users[who]), sessionID)
		if _, err := tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, id(users[who])); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "set local role authenticated"); err != nil {
			t.Fatal(err)
		}
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	// rows counts what the user reads from a query; a refused read counts as nothing.
	rows := func(who, query string) int {
		t.Helper()
		n := 0
		_ = asUser(who, func(tx pgx.Tx) error { return tx.QueryRow(ctx, query).Scan(&n) })
		return n
	}
	hrPermissions := func(who string) (hr, leave string) {
		t.Helper()
		_, raw := call(who, "GET", "/api/auth/session", "")
		var session struct{ Permissions []string }
		if err := json.Unmarshal([]byte(raw), &session); err != nil {
			t.Fatal(err)
		}
		var h, l []string
		for _, p := range session.Permissions {
			if strings.HasPrefix(p, "hr:") {
				h = append(h, p)
			} else if strings.HasPrefix(p, "leave:") {
				l = append(l, p)
			}
		}
		slices.Sort(h)
		slices.Sort(l)
		return strings.Join(h, " "), strings.Join(l, " ")
	}

	// 1. A plain member files a leave request and sees only their own leave and payslips.
	day := time.Now().In(time.FixedZone("ICT", 7*3600)).AddDate(0, 0, 7).Format("2006-01-02")
	code, raw := call("member", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"leave","date":%q,"days":1}`, day))
	var filed struct{ ID, Status string }
	if err := json.Unmarshal([]byte(raw), &filed); code != 200 || err != nil || filed.ID == "" || filed.Status != "PENDING" {
		t.Fatalf("member files leave = %d %s", code, raw)
	}
	statement := func() string {
		t.Helper()
		code, raw := call("member", "GET", "/api/v2/erp/ess/me", "")
		if code != 200 {
			t.Fatalf("member GET /api/v2/erp/ess/me = %d %s", code, raw)
		}
		return raw
	}
	if me := statement(); !strings.Contains(me, filed.ID) || !strings.Contains(me, `"gross_satang":3000000`) ||
		strings.Contains(me, id(40)) || strings.Contains(me, "4567800") || strings.Contains(me, "COLLEAGUE") {
		t.Fatalf("member statement = %s", me)
	}

	// A member HR has not linked (no leave allowance, so no employee record or manager) is told to ask HR.
	code, raw = call("sales", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"leave","date":%q,"days":1}`, day))
	if code != 422 || !strings.Contains(raw, `"error":"employee_record_not_linked"`) || !strings.Contains(raw, "ติดต่อฝ่ายบุคคล") {
		t.Fatalf("unlinked member files leave = %d %s", code, raw)
	}

	// With an HR record but no allowance this year, they are told the leave days and approver are not set up yet.
	code, raw = call("telesale", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"leave","date":%q,"days":1}`, day))
	if code != 422 || !strings.Contains(raw, `"error":"leave_allowance_not_set"`) || !strings.Contains(raw, "สำหรับปีนี้") || strings.Contains(raw, "ผูก") {
		t.Fatalf("member with an HR record but no allowance files leave = %d %s", code, raw)
	}

	// Own-record self-service does not depend on the business role: holding one built-in role on top of the base role
	// the membership trigger keeps (owner, admin, accountant or member), the walker files leave and reads it back, and
	// their statement shows nothing of a colleague.
	roles, err := db.Query(ctx, "select key from public.roles where org_id is null order by key")
	if err != nil {
		t.Fatal(err)
	}
	builtIn, err := pgx.CollectRows(roles, pgx.RowTo[string])
	if err != nil || len(builtIn) < 10 {
		t.Fatalf("built-in roles = %v, %v", builtIn, err)
	}
	// Second pass: each role held alone, with no base member role (set_member_roles keeps exactly the roles it is
	// given). Job roles still file their own leave (20261231098860); the roles an auditor may still be combined with
	// hold no leave grant (auditor separation of duties) and technology_ops holds only workflow setup, so alone they are
	// refused and need the member role for leave.
	noLeaveAlone := []string{"contact_center", "crm_manager", "dpo", "fleet_helpdesk", "kb_auditor", "knowledge_approver", "knowledge_author", "quality_dms", "technology_ops",
		// The workflow roles hold work and notifications only.
		"ward_nurse", "ward_head", "pharmacist", "pharmacy_head", "ipd_billing", "cashier"}
	var refused []string
	for _, alone := range []bool{false, true} {
		for _, role := range builtIn {
			if _, err := db.Exec(ctx, "delete from public.user_roles where org_id=$1 and user_id=$2", id(1), id(30)); err != nil {
				t.Fatal(err)
			}
			// The auditor holds no mutating grant, so not the member base either (role guard); owner 2026-12-08: they still
			// file and read their own leave and expense through self-service (20261231098840), checked further below.
			auditor := role == "internal_audit"
			roleSet := "array[$3::text, private.base_role_for(array[$3::text])::text]"
			if auditor || alone {
				roleSet = "array[$3::text]"
			}
			if _, err := db.Exec(ctx, "insert into public.user_roles(org_id,user_id,role_key) select $1,$2,r from unnest("+roleSet+") r on conflict do nothing", id(1), id(30), role); err != nil {
				refused = append(refused, role+" (assign: "+err.Error()+")")
				continue
			}
			if _, err := db.Exec(ctx, "update public.memberships set role=private.base_role_for(array[$3::text])::public.role_enum where org_id=$1 and user_id=$2", id(1), id(30), role); err != nil {
				t.Fatal(err)
			}
			code, raw := call("walker", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"leave","date":%q,"days":1}`, day))
			if alone && slices.Contains(noLeaveAlone, role) {
				if code != 403 {
					refused = append(refused, fmt.Sprintf("%s alone (want 403, got %d %s)", role, code, raw))
				}
				continue
			}
			var own struct{ ID string }
			if err := json.Unmarshal([]byte(raw), &own); code != 200 || err != nil || own.ID == "" {
				refused = append(refused, fmt.Sprintf("%s (file: %d %s)", role, code, raw))
				continue
			}
			code, raw = call("walker", "GET", "/api/v2/erp/ess/me", "")
			if code != 200 || !strings.Contains(raw, own.ID) || strings.Contains(raw, id(40)) || strings.Contains(raw, "COLLEAGUE") {
				refused = append(refused, fmt.Sprintf("%s (statement: %d %s)", role, code, raw))
			}
			if auditor && !alone {
				auditorOwnOnly(t, call, asUser, id, own.ID)
			}
			// Withdraw it so the next role can file the same day.
			if _, err := db.Exec(ctx, "update public.hr_leave_requests set status='cancelled' where id=$1", own.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(refused) > 0 {
		t.Fatalf("own leave refused for %d of %d built-in roles:\n%s", len(refused), len(builtIn), strings.Join(refused, "\n"))
	}

	// An expense from a member with a manager is accepted and reads back; without a manager, they are told to ask HR.
	today := time.Now().In(time.FixedZone("ICT", 7*3600)).Format("2006-01-02")
	code, raw = call("member", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"expense","date":%q,"amount_satang":35000}`, today))
	var claim struct{ ID, Status string }
	if err := json.Unmarshal([]byte(raw), &claim); code != 200 || err != nil || claim.ID == "" || claim.Status != "PENDING" {
		t.Fatalf("member files expense = %d %s", code, raw)
	}
	if me := statement(); !strings.Contains(me, claim.ID) || !strings.Contains(me, `"amount_satang":35000`) {
		t.Fatalf("member statement lacks the expense: %s", me)
	}
	code, raw = call("sales", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"expense","date":%q,"amount_satang":35000}`, today))
	if code != 422 || !strings.Contains(raw, `"error":"approver_not_assigned"`) || !strings.Contains(raw, "ติดต่อฝ่ายบุคคล") {
		t.Fatalf("member without a manager files expense = %d %s", code, raw)
	}

	// 2. The member and the five job roles get nothing of a colleague.
	for _, who := range []string{"member", "sales", "telesale", "warehouse", "clinic_staff", "practitioner"} {
		if hr, leave := hrPermissions(who); hr != "" || leave != "leave:access leave:approve leave:create" {
			t.Fatalf("%s session holds hr %q, leave %q", who, hr, leave)
		}
		for _, path := range []string{"/api/v2/ops/hr", "/api/v2/ops/payroll"} {
			if code, raw := call(who, "GET", path, ""); code != 403 {
				t.Fatalf("%s GET %s = %d %s", who, path, code, raw)
			}
		}
		for _, query := range []string{
			"select count(*) from public.hr_ssf_employees",
			fmt.Sprintf("select count(*) from public.hr_leave_requests where employee_id='%s'", id(12)),
			fmt.Sprintf("select count(*) from public.payroll_payslips where employee_id='%s'", id(12)),
			"select count(*) from public.payroll_tax_profiles",
		} {
			if n := rows(who, query); n != 0 {
				t.Fatalf("%s reads %d rows from %q", who, n, query)
			}
		}
	}

	// 3. The assigned manager decides leave for their own people; nobody else does.
	decide := func(who string) error {
		return asUser(who, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "select public.hr_transition_leave($1,$2,'approved')", id(1), filed.ID)
			return err
		})
	}
	if hr, leave := hrPermissions("manager"); hr != "" || leave != "leave:access leave:approve leave:create" {
		t.Fatalf("manager session holds hr %q, leave %q", hr, leave)
	}
	for _, who := range []string{"member", "colleague"} {
		if err := decide(who); err == nil || !strings.Contains(err.Error(), "assigned manager") {
			t.Fatalf("%s approved the member's leave: %v", who, err)
		}
	}
	if err := decide("manager"); err != nil {
		t.Fatalf("assigned manager approves: %v", err)
	}
	if err := asUser("manager", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "select public.hr_transition_leave($1,$2,'rejected','ไม่อนุมัติ')", id(1), id(40))
		return err
	}); err != nil {
		t.Fatalf("assigned manager rejects the colleague's leave: %v", err)
	}
	if me := statement(); !strings.Contains(me, `"status":"APPROVED"`) {
		t.Fatalf("member statement after approval = %s", me)
	}
	// The decision path changes the status only.
	if err := asUser("manager", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update public.hr_leave_requests set reason='edited' where id=$1", filed.ID)
		return err
	}); err == nil {
		t.Fatal("manager without HR edit changed a leave request directly")
	}

	// 4. The accountant keeps hr:access for social-security reporting but is refused the employee list (owner 2026-12-08,
	// PR #319 rule; 20261231098830) and cannot change HR.
	if hr, _ := hrPermissions("accountant"); hr != "hr:access" {
		t.Fatalf("accountant session holds hr %q, want hr:access", hr)
	}
	if code, raw := call("accountant", "GET", "/api/v2/ops/hr", ""); code != 403 || strings.Contains(raw, "EMP-COLLEAGUE") {
		t.Fatalf("accountant GET /api/v2/ops/hr = %d %s", code, raw)
	}
	if code, raw := call("accountant", "POST", "/api/v2/erp/hr/leave", `{}`); code != 403 {
		t.Fatalf("accountant POST /api/v2/erp/hr/leave = %d %s", code, raw)
	}
	for _, q := range []string{
		fmt.Sprintf("update public.hr_ssf_employees set full_name='แก้ไข' where id='%s'", id(41)),
		fmt.Sprintf("delete from public.hr_ssf_employees where id='%s'", id(41)),
	} {
		var changed int64
		err := asUser("accountant", func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, q)
			changed = tag.RowsAffected()
			return err
		})
		if err == nil && changed != 0 {
			t.Fatalf("accountant ran %q on %d rows", q, changed)
		}
	}
	if err := asUser("accountant", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "select public.hr_transition_leave($1,$2,'cancelled')", id(1), filed.ID)
		return err
	}); err == nil {
		t.Fatal("accountant cancelled the member's leave")
	}
	if code, raw := call("owner", "GET", "/api/v2/ops/hr", ""); code != 200 || !strings.Contains(raw, "EMP-COLLEAGUE") {
		t.Fatalf("owner GET /api/v2/ops/hr = %d %s", code, raw)
	}
}

// auditorOwnOnly runs while the walker holds only internal_audit: besides the own leave the loop filed, the auditor
// files and reads back their own expense, and is refused overtime, every sampled business write and every decision,
// their own requests included.
func auditorOwnOnly(t *testing.T, call func(who, method, path, body string) (int, string),
	asUser func(who string, fn func(tx pgx.Tx) error) error, id func(int) string, leaveID string) {
	t.Helper()
	_, raw := call("walker", "GET", "/api/auth/session", "")
	var session struct{ Permissions []string }
	if err := json.Unmarshal([]byte(raw), &session); err != nil {
		t.Fatal(err)
	}
	for _, p := range session.Permissions {
		if _, action, _ := strings.Cut(p, ":"); action == "create" || action == "edit" || action == "approve" || action == "delete" {
			t.Fatalf("auditor session holds %s", p)
		}
	}
	today := time.Now().In(time.FixedZone("ICT", 7*3600)).Format("2006-01-02")
	code, raw := call("walker", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"expense","date":%q,"amount_satang":12300}`, today))
	var claim struct{ ID, Status string }
	if err := json.Unmarshal([]byte(raw), &claim); code != 200 || err != nil || claim.ID == "" || claim.Status != "PENDING" {
		t.Fatalf("auditor files own expense = %d %s", code, raw)
	}
	if code, raw := call("walker", "GET", "/api/v2/erp/ess/me", ""); code != 200 || !strings.Contains(raw, claim.ID) ||
		!strings.Contains(raw, `"amount_satang":12300`) || !strings.Contains(raw, leaveID) {
		t.Fatalf("auditor statement = %d %s", code, raw)
	}
	if code, raw := call("walker", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"ot","date":%q,"minutes":60}`, today)); code != 403 {
		t.Fatalf("auditor files overtime = %d %s", code, raw)
	}
	for _, path := range []string{"/api/v2/erp/hr/leave", "/api/v2/erp/ops/helpdesk/tickets", "/api/v2/erp/accounting/fixed-assets",
		"/api/v2/erp/supply/goods-receipts", "/api/v2/erp/hr/payroll-2026/prepare", "/api/v2/erp/accounting/payments/release"} {
		if code, raw := call("walker", "POST", path, `{}`); code != 403 {
			t.Fatalf("auditor POST %s = %d %s", path, code, raw)
		}
	}
	// Database writes as the auditor: a colleague's leave, their own leave and expense decided, a direct insert, an edit.
	for _, q := range []string{
		fmt.Sprintf("select public.hr_transition_leave('%s','%s','approved')", id(1), id(40)),
		fmt.Sprintf("select public.hr_transition_leave('%s','%s','approved')", id(1), leaveID),
		fmt.Sprintf("select public.transition_expense_claim('%s','%s','approved')", id(1), claim.ID),
		fmt.Sprintf("select public.transition_expense_claim('%s','%s','rejected','no')", id(1), claim.ID),
		fmt.Sprintf("select public.erp_ess_submit('%s','ot','%s',0,60,0,null)", id(1), today),
		fmt.Sprintf("insert into public.hr_leave_requests(org_id,employee_id,year,leave_date,reason,charged_half_days) values ('%s','%s',2026,'%s','direct',2)", id(1), id(30), today),
		fmt.Sprintf("update public.expense_claims set title='edited' where id='%s'", claim.ID),
		fmt.Sprintf("update public.hr_leave_requests set reason='edited' where id='%s'", leaveID),
		fmt.Sprintf("insert into private.auditor_own_writes values (txid_current(),'%s','%s')", id(1), id(30)),
	} {
		var changed int64
		err := asUser("walker", func(tx pgx.Tx) error {
			tag, err := tx.Exec(context.Background(), q)
			changed = tag.RowsAffected()
			return err
		})
		if err == nil && (changed != 0 || strings.HasPrefix(q, "select")) {
			t.Fatalf("auditor ran %q (%d rows)", q, changed)
		}
	}
}
