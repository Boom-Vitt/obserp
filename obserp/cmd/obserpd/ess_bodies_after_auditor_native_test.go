package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// 20261231097000: after #1013 the final erp_ess_me and hr_submit_leave keep #982's payslip deductions, #985's per-type
// leave balances and per-type quota, #1008's own-record leave for a base member, and #1013's auditor self-service.
func TestESSBodiesAfterAuditorNative(t *testing.T) {
	t.Parallel()
	ctx, _, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/ess_bodies_after_auditor.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	id := func(n int) string { return fmt.Sprintf("c0970000-0000-4000-8000-%012d", n) }
	asUser := func(n int, fn func(tx pgx.Tx) error) error {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal1"}`, id(n), id(n+50))
		if _, err := tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, id(n)); err != nil {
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
	submit := func(n int, request int, from, to string, typeID *string) error {
		return asUser(n, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "select public.hr_submit_leave($1,$2,$3::date,'Synthetic',$4::date,false,$5)", id(1), id(request), from, to, typeID)
			return err
		})
	}
	personal := id(30)

	// #985 per-type quota, reached by a base member (#1008 own-record leave): two days of a one-day type are refused,
	// one day passes.
	if err := submit(11, 60, "2026-03-02", "2026-03-03", &personal); err == nil || !strings.Contains(err.Error(), "No leave quota remaining") {
		t.Fatalf("two days of a one-day leave type: %v", err)
	}
	if err := submit(11, 61, "2026-03-02", "2026-03-02", &personal); err != nil {
		t.Fatalf("one day of a one-day leave type: %v", err)
	}
	if err := submit(11, 62, "2026-03-04", "2026-03-04", &personal); err == nil || !strings.Contains(err.Error(), "No leave quota remaining") {
		t.Fatalf("a second day once the pending day uses the quota: %v", err)
	}

	// #982 deductions and #985 per-type balances (the pending day counts against its own type, not the annual one).
	var me struct {
		Payslips []struct {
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
	var raw []byte
	if err := asUser(11, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select public.erp_ess_me($1)", id(1)).Scan(&raw)
	}); err != nil || json.Unmarshal(raw, &me) != nil {
		t.Fatalf("member erp_ess_me: %v %s", err, raw)
	}
	if len(me.Payslips) != 1 || fmt.Sprint(me.Payslips[0].Deductions) != "[{social_security 75000} {withholding_tax 20000}]" {
		t.Fatalf("payslip deductions: %+v", me.Payslips)
	}
	balances := []string{}
	for _, b := range me.LeaveBalances {
		if b.Year != 2026 { // the year of this test's leave; the current year is listed too
			continue
		}
		balances = append(balances, fmt.Sprintf("%d:%s:%.1f", b.Year, b.LeaveType, b.Remaining))
	}
	if got := strings.Join(balances, " "); got != "2026:annual:10.0 2026:ลากิจ:0.0" {
		t.Fatalf("leave balances: %s", got)
	}

	// #1013: the auditor files its own leave through self-service and reads its own record.
	if err := asUser(12, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "select public.erp_ess_submit($1,'leave','2026-03-05'::date,1,0,0,null)", id(1))
		return err
	}); err != nil {
		t.Fatalf("auditor files own leave: %v", err)
	}
	if err := asUser(12, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select public.erp_ess_me($1)", id(1)).Scan(&raw)
	}); err != nil || !strings.Contains(string(raw), `"kind": "leave"`) {
		t.Fatalf("auditor erp_ess_me: %v %s", err, raw)
	}
}
