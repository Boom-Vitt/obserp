package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

// Ported from #985 (leave and self-service parts only; its drive and meeting checks are not in this chain).
func TestESSLeaveBalancesNativePostgres(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)

	orgA := "d0a10000-0000-4000-8000-000000000001"
	ownerA := "d0a10000-0000-4000-8000-000000000010"
	memberA := "d0a10000-0000-4000-8000-000000000011"
	reqA := "d0a10000-0000-4000-8000-000000000012"

	password := uuid.NewString()
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, o := range [][2]string{{orgA, "Seeded Gaps Alpha"}} {
		exec(`INSERT INTO public.organizations(id, name, slug) VALUES($1::uuid, $2, $1)`, o[0], o[1])
	}
	users := []struct{ id, email, org, role string }{
		{ownerA, "gaps-ownera@synthetic.invalid", orgA, "owner"},
		{memberA, "gaps-membera@synthetic.invalid", orgA, "member"},
		{reqA, "gaps-reqa@synthetic.invalid", orgA, "member"},
	}
	for _, u := range users {
		exec(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES($1::uuid, $2, $3, now(), '{"segment":"individual"}'::jsonb)`, u.id, u.email, passHash)
		exec(`INSERT INTO public.memberships(org_id, user_id, role) VALUES($1::uuid, $2::uuid, $3::public.role_enum)`, u.org, u.id, u.role)
	}
	// reqA keeps the base member role every login holds (own leave since #1008) and adds dept_requester; memberA drafts the binding and ownerA approves it (maker-checker).
	exec(`INSERT INTO public.org_sites(org_id, site_code, name) VALUES($1::uuid, 'HQ', 'Headquarters')`, orgA)
	exec(`INSERT INTO public.hospital_department_catalog(org_id, department_code, name) VALUES($1::uuid, 'OPS', 'Operations')`, orgA)
	exec(`INSERT INTO public.user_roles(org_id, user_id, role_key) VALUES($1::uuid, $2::uuid, 'dept_requester')`, orgA, reqA)
	draftTx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = draftTx.Rollback(ctx) }()
	if _, err := draftTx.Exec(ctx, `SELECT set_config('request.jwt.claim.sub', $1, true)`, memberA); err != nil {
		t.Fatal(err)
	}
	if _, err := draftTx.Exec(ctx, `INSERT INTO public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes, approval_limit_satang)
		VALUES($1::uuid, $2::uuid, 'dept_requester', '{HQ}', '{OPS}', 0)`, orgA, reqA); err != nil {
		t.Fatal(err)
	}
	if err := draftTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claim.sub', $1, true)`, ownerA); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE public.staff_role_bindings SET active=true, approved_by=$3::uuid
		WHERE org_id=$1::uuid AND user_id=$2::uuid AND role_key='dept_requester'`, orgA, reqA, ownerA); err != nil {
		t.Fatal(err)
	}
	// Commit the approval: an open transaction holds the binding row lock and blocks the pgTAP run below.
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// 3. Seed 5 Thai leave types, allowance (15d), approved/pending/rejected requests, and 1 approved payslip (for #982 parity).
	execAs := func(actorID, q string, args ...any) {
		t.Helper()
		ltx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ltx.Rollback(ctx) }()
		if _, err := ltx.Exec(ctx, `SET LOCAL ROLE authenticated`); err != nil {
			t.Fatal(err)
		}
		if _, err := ltx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true)`,
			fmt.Sprintf(`{"sub":%q,"role":"authenticated","aal":"aal2"}`, actorID)); err != nil {
			t.Fatal(err)
		}
		if _, err := ltx.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if err := ltx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	qPtr := func(n int) *int { return &n }
	typeRows := []struct {
		id, name string
		quota    *int
	}{
		{"d0a10000-0000-4000-8000-000000000301", "ลาพักร้อน", nil},
		{"d0a10000-0000-4000-8000-000000000302", "ลาป่วย", qPtr(30)},
		{"d0a10000-0000-4000-8000-000000000303", "ลากิจ", qPtr(6)},
		{"d0a10000-0000-4000-8000-000000000304", "ลาคลอดบุตร", qPtr(98)},
		{"d0a10000-0000-4000-8000-000000000305", "ลาอุปสมบท", qPtr(15)},
		{"d0a10000-0000-4000-8000-000000000306", "ลาเพื่อฝึกอบรม", nil},
	}
	for _, lt := range typeRows {
		execAs(ownerA, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_type', jsonb_build_object('id', $2::uuid, 'name', $3::text, 'active', true, 'quota_days', $4::integer))`,
			orgA, lt.id, lt.name, lt.quota)
	}
	execAs(ownerA, `SELECT public.hr_set_leave_allowance($1::uuid, $2::uuid, 2026, $3::uuid, 15)`, orgA, reqA, ownerA)

	submitAndDecide := func(reqID, start, end, typeID, status string) {
		execAs(reqA, `SELECT public.hr_submit_leave($1::uuid, $2::uuid, $3::date, 'Test leave', $4::date, false, $5::uuid)`,
			orgA, reqID, start, end, typeID)
		if status != "pending" {
			var note any
			if status == "rejected" {
				note = "Coverage needed"
			}
			execAs(ownerA, `SELECT public.hr_transition_leave($1::uuid, $2::uuid, $3, $4)`, orgA, reqID, status, note)
		}
	}
	submitAndDecide("d0a10000-0000-4000-8000-000000000401", "2026-08-03", "2026-08-04", typeRows[0].id, "approved") // 2d annual
	submitAndDecide("d0a10000-0000-4000-8000-000000000402", "2026-09-07", "2026-09-07", typeRows[1].id, "approved") // 1d sick
	submitAndDecide("d0a10000-0000-4000-8000-000000000403", "2026-10-05", "2026-10-07", typeRows[2].id, "pending")  // 3d personal
	submitAndDecide("d0a10000-0000-4000-8000-000000000404", "2026-11-02", "2026-11-02", typeRows[1].id, "rejected") // rejected sick (must not count)

	// Approved payslip for reqA to verify #982 deductions list stays intact alongside per-type leave_balances.
	runID := "d0a10000-0000-4000-8000-000000000501"
	exec(`INSERT INTO public.payroll_runs(id, org_id, kind, period_month, pay_date, social_security_bps, social_security_cap_satang, created_by)
		VALUES($1::uuid, $2::uuid, 'regular', '2026-11-01', '2026-11-25', 500, 75000, $3::uuid)`, runID, orgA, ownerA)
	exec(`INSERT INTO public.payroll_payslips(org_id, run_id, employee_id, employee_name, lines, gross_satang, deduction_satang, net_satang, employer_satang)
		VALUES($1::uuid, $2::uuid, $3::uuid, 'Requester Staff',
		'[{"type":"earning","code":"salary","label":"","amountSatang":3000000},{"type":"deduction","code":"social_security","label":"","amountSatang":75000},{"type":"deduction","code":"withholding_tax","label":"","amountSatang":20000}]'::jsonb,
		3000000, 95000, 2905000, 75000)`, orgA, runID, reqA)
	exec(`UPDATE public.payroll_runs SET status='approved', approved_by=$2::uuid, approved_at=now() WHERE id=$1::uuid`, runID, ownerA)

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	cookies := map[string]*http.Cookie{}
	for _, u := range users {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": u.email, "password": password}, nil)
		_ = readAllClose(t, res)
		c := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || c == nil {
			t.Fatalf("login %s failed: %d", u.email, res.StatusCode)
		}
		cookies[u.id] = c
	}

	// Verify /api/v2/erp/ess/me returns all 5 leave types with exact remaining_days AND preserves #982 payslip deductions.
	essRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/erp/ess/me", nil, cookies[reqA])
	essBody := readAllClose(t, essRes)
	var ess struct {
		Payslips []struct {
			Gross      int64 `json:"gross_satang"`
			Net        int64 `json:"net_pay_satang"`
			Deductions []struct {
				Code   string `json:"code"`
				Amount int64  `json:"amount_satang"`
			} `json:"deductions"`
		} `json:"payslips"`
		LeaveBalances []struct {
			Year      int     `json:"year"`
			LeaveType string  `json:"leave_type"`
			Remaining float64 `json:"remaining_days"`
		} `json:"leave_balances"`
	}
	if essRes.StatusCode != http.StatusOK || json.Unmarshal(essBody, &ess) != nil {
		t.Fatalf("GET /api/v2/erp/ess/me = (%d, %s)", essRes.StatusCode, essBody)
	}
	if len(ess.Payslips) != 1 || len(ess.Payslips[0].Deductions) != 2 || ess.Payslips[0].Gross-95000 != ess.Payslips[0].Net {
		t.Fatalf("expected #982 payslip deductions preserved, got %+v", ess.Payslips)
	}
	gotTypes := make([]string, 0, len(ess.LeaveBalances))
	for _, b := range ess.LeaveBalances {
		if b.Year != 2026 { // the year of this test's leave; the current year is listed too
			continue
		}
		gotTypes = append(gotTypes, fmt.Sprintf("%d:%s:%.1f", b.Year, b.LeaveType, b.Remaining))
	}
	wantTypes := []string{"2026:ลาพักร้อน:13.0", "2026:ลาป่วย:29.0", "2026:ลากิจ:3.0", "2026:ลาคลอดบุตร:98.0", "2026:ลาอุปสมบท:15.0"}
	if !slices.Equal(gotTypes, wantTypes) {
		t.Fatalf("leave_balances = %v, want %v", gotTypes, wantTypes)
	}

	policySQL, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "tests", "hr_leave_policy.sql"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Conn().PgConn().Exec(ctx, string(policySQL)).ReadAll(); err != nil {
		t.Fatalf("hr_leave_policy.sql: %v", err)
	}
}
