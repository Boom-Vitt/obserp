package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// Owner decisions 2026-12-08 (20261231098850): the accountant has no payroll desk and keeps social-security reporting;
// the accounting manager, group CFO, owner and admin approve and post payroll; an accountant base combined with
// an HR role no longer posts; HR and the payroll specialist still prepare runs.
func TestAccountantNoPayrollNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/payroll_accountant.sql")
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
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'payacct%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(96)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	id := func(n int) string { return fmt.Sprintf("c0946000-0000-4000-8000-%012d", n) }
	users := map[string]int{"owner": 10, "admin": 11, "accountant": 12, "acct_manager": 13, "grp_cfo": 14,
		"accountant_hr": 15, "hr": 16, "payroll_specialist": 17}
	cookies := map[string]*http.Cookie{}
	for who, n := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("payacct%d@synthetic.invalid", n), "password": password}, nil)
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
	exec := func(who, sql string, args ...any) error {
		return asUser(who, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err })
	}

	// 1. The accountant's session holds no payroll key, and every payroll desk route refuses it.
	_, raw := call("accountant", "GET", "/api/auth/session", "")
	var session struct{ Permissions []string }
	if err := json.Unmarshal([]byte(raw), &session); err != nil {
		t.Fatal(err)
	}
	for _, p := range session.Permissions {
		if strings.HasPrefix(p, "payroll:") {
			t.Fatalf("accountant session holds %s", p)
		}
	}
	for _, route := range [][2]string{{"GET", "/api/v2/ops/payroll"}, {"POST", "/api/v2/erp/hr/payroll-2026/calculate"},
		{"POST", "/api/v2/erp/hr/payroll-2026/prepare"}, {"POST", "/api/v2/erp/hr/payroll-2026/save"}} {
		if code, raw := call("accountant", route[0], route[1], `{}`); code != 403 {
			t.Fatalf("accountant %s %s = %d %s", route[0], route[1], code, raw)
		}
	}
	// HR and the payroll specialist still pass the prepare route's authorization.
	for _, who := range []string{"hr", "payroll_specialist"} {
		if code, raw := call(who, "POST", "/api/v2/erp/hr/payroll-2026/prepare", `{}`); code == 401 || code == 403 {
			t.Fatalf("%s prepare = %d %s", who, code, raw)
		}
	}

	// 2. HR and the payroll specialist prepare runs (one per month, paid to employee 18). Specialist runs need an
	// hr_manager, acct_manager or grp_cfo approver (unchanged rule), so owner and admin get the HR runs.
	slips := fmt.Sprintf(`[{"employeeId":%q,"overtimeMinutes":0,"lines":[
		{"type":"earning","code":"salary","label":"เงินเดือน","amountSatang":3000000},
		{"type":"deduction","code":"social_security","label":"ประกันสังคม","amountSatang":75000},
		{"type":"employer","code":"social_security","label":"ประกันสังคมนายจ้าง","amountSatang":75000}]}]`, id(18))
	run := func(n int) string { return id(60 + n) }
	prepare := func(who string, n int) {
		t.Helper()
		if err := exec(who, "select public.payroll_save_run($1,$2,'regular',$3::date,$4::date,null,null,500,75000,$5::jsonb)",
			id(1), run(n), fmt.Sprintf("2026-%02d-01", n), fmt.Sprintf("2026-%02d-25", n), slips); err != nil {
			t.Fatalf("%s prepares run %d: %v", who, n, err)
		}
	}
	for n, who := range map[int]string{1: "payroll_specialist", 2: "payroll_specialist", 3: "hr", 4: "hr"} {
		prepare(who, n)
	}
	transition := func(who string, n int, action string) error {
		return exec(who, "select public.payroll_transition_run($1,$2,$3)", id(1), run(n), action)
	}
	status := func(n int) (s string, journals int) {
		t.Helper()
		if err := db.QueryRow(ctx, "select status from public.payroll_runs where id=$1", run(n)).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx, "select count(*) from public.journal_entries where org_id=$1 and source_payroll_run_id=$2", id(1), run(n)).Scan(&journals); err != nil {
			t.Fatal(err)
		}
		return s, journals
	}

	// 3. The accountant neither approves, reopens nor posts; the group CFO and accounting manager approve and post.
	// Known limit (no grant change here): they cannot reopen, because a run back to draft needs payroll:edit, which
	// neither role holds; owner and admin still reopen. The CFO posts first, so its posting also creates the payroll
	// accounts under the post mark (it holds no finance:create).
	if err := transition("accountant", 1, "approve"); err == nil {
		t.Fatal("accountant approved a payroll run")
	}
	accounts := func() (all, payroll int) {
		t.Helper()
		if err := db.QueryRow(ctx, `select count(*), count(*) filter(where (code,name_th,name_en,kind) in
			(select code,name_th,name_en,kind from private.payroll_standard_accounts())) from public.gl_accounts where org_id=$1`, id(1)).Scan(&all, &payroll); err != nil {
			t.Fatal(err)
		}
		return all, payroll
	}
	accountsBefore, payrollBefore := accounts()
	if payrollBefore != 0 {
		t.Fatalf("the workspace already has %d payroll accounts", payrollBefore)
	}
	for n, who := range []string{1: "grp_cfo", 2: "acct_manager"} {
		if n == 0 {
			continue
		}
		if err := transition(who, n, "approve"); err != nil {
			t.Fatalf("%s approves run %d: %v", who, n, err)
		}
		if err := transition(who, n, "reopen"); err == nil || !strings.Contains(err.Error(), "Module action permission required") {
			t.Fatalf("%s reopens run %d: %v", who, n, err)
		}
		if err := transition("owner", n, "reopen"); err != nil {
			t.Fatalf("owner reopens run %d: %v", n, err)
		}
		if err := transition(who, n, "approve"); err != nil {
			t.Fatalf("%s approves run %d: %v", who, n, err)
		}
		if who == "acct_manager" {
			// An existing payroll code with another type stops the post and is not overwritten.
			var line *string
			if err := db.QueryRow(ctx, "select statement_line from public.gl_accounts where org_id=$1 and code='2140'", id(1)).Scan(&line); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, "update public.gl_accounts set kind='asset',statement_line=null where org_id=$1 and code='2140'", id(1)); err != nil {
				t.Fatal(err)
			}
			if err := transition(who, n, "post"); err == nil || !strings.Contains(err.Error(), "Payroll cannot post: account 2140 is a asset account") {
				t.Fatalf("post over a mismatched account: %v", err)
			}
			var kind string
			if err := db.QueryRow(ctx, "select kind from public.gl_accounts where org_id=$1 and code='2140'", id(1)).Scan(&kind); err != nil || kind != "asset" {
				t.Fatalf("mismatched account after the refused post: %q, %v", kind, err)
			}
			if s, journals := status(n); s != "approved" || journals != 0 {
				t.Fatalf("refused post left run %d %s with %d journals", n, s, journals)
			}
			if _, err := db.Exec(ctx, "update public.gl_accounts set kind='liability',statement_line=$2 where org_id=$1 and code='2140'", id(1), line); err != nil {
				t.Fatal(err)
			}
		}
		// The CFO posts; in the same transaction, after payroll_transition_run returns, the guard's checks no longer
		// accept a payroll line or account, so the post mark is gone.
		var open bool
		if err := asUser(who, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "select public.payroll_transition_run($1,$2,'post')", id(1), run(n)); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `select private.payroll_post_account($1,'6110','เงินเดือนและค่าจ้าง','Salaries and wages','expense') or private.payroll_post_line($1,
				(select id from public.journal_entries where source_payroll_run_id=$2))`, id(1), run(n)).Scan(&open)
		}); err != nil || open {
			t.Fatalf("%s posts run %d: post mark still open %v, %v", who, n, open, err)
		}
		var balanced bool
		if err := db.QueryRow(ctx, `select count(*)>=2 and sum(debit_satang)=sum(credit_satang) and sum(debit_satang)=3075000
			from public.journal_lines l join public.journal_entries e on e.id=l.entry_id where e.source_payroll_run_id=$1`, run(n)).Scan(&balanced); err != nil || !balanced {
			t.Fatalf("%s posted run %d: balanced %v, %v", who, n, balanced, err)
		}
		if s, journals := status(n); s != "posted" || journals != 1 {
			t.Fatalf("%s posted run %d: status %s, %d journal entries", who, n, s, journals)
		}
	}
	// The CFO's first post created exactly the six standard accounts; the second post created none.
	if all, payroll := accounts(); payroll != 6 || all != accountsBefore+6 {
		t.Fatalf("payroll accounts after posting: %d of %d (was %d)", payroll, all, accountsBefore)
	}
	// Even under a post mark the CFO cannot create another account, a payroll code with other names, or change an
	// existing account. The write runs from a definer function as the real posting does, so the module guard decides.
	underMark := func(write string) error {
		return asUser("grp_cfo", func(tx pgx.Tx) error {
			for _, q := range []string{"reset role",
				fmt.Sprintf("insert into private.payroll_post_marks(txid,org_id,user_id,run_id) values(txid_current(),'%s','%s','%s')", id(1), id(14), run(1)),
				"create function pg_temp.as_definer(q text) returns void language plpgsql security definer set search_path='' as $f$ begin execute q; end $f$",
				"grant execute on function pg_temp.as_definer(text) to authenticated", "set local role authenticated"} {
				if _, err := tx.Exec(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			_, err := tx.Exec(ctx, "select pg_temp.as_definer($1)", write)
			return err
		})
	}
	for name, write := range map[string]string{
		"other account":         fmt.Sprintf("insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values('%s','6999','x','x','expense')", id(1)),
		"payroll code, renamed": fmt.Sprintf("insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values('%s','6110','x','x','expense') on conflict(org_id,code) do nothing", id(1)),
		"change an account":     fmt.Sprintf("update public.gl_accounts set name_en='x' where org_id='%s' and code='6110'", id(1)),
	} {
		if err := underMark(write); err == nil || !strings.Contains(err.Error(), "Module action permission required") {
			t.Fatalf("grp_cfo under the post mark, %s: %v", name, err)
		}
	}
	// Outside a posting the CFO creates nothing in finance: no ordinary journal, no line on the payroll entry, no
	// account (not even a payroll code), and it cannot write the post mark itself.
	for name, sql := range map[string]string{
		"post_draft_journal": `select public.post_draft_journal($1,'2026-01-31','manual','[{"accountCode":"6110","debitSatang":100,"creditSatang":0},{"accountCode":"2150","debitSatang":0,"creditSatang":100}]'::jsonb)`,
		"journal entry":      `insert into public.journal_entries(org_id,entry_date,memo) values($1,'2026-01-31','manual')`,
		"journal line": `insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
			select org_id,id,99,'6110',1,0 from public.journal_entries where org_id=$1 and source_payroll_run_id is not null limit 1`,
		"payroll account": `insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values($1,'6110','x','x','expense') on conflict(org_id,code) do nothing`,
		"other account":   `insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values($1,'6999','x','x','expense')`,
		"change account":  `update public.gl_accounts set name_en='x' where org_id=$1 and code='6110'`,
		"post mark":       `insert into private.payroll_post_marks(txid,org_id,user_id,run_id) values(txid_current(),$1,auth.uid(),$1)`,
	} {
		err := exec("grp_cfo", sql, id(1))
		if err == nil {
			t.Fatalf("grp_cfo %s succeeded", name)
		}
		t.Logf("grp_cfo %s refused: %v", name, err)
	}
	if err := transition("owner", 3, "approve"); err != nil {
		t.Fatalf("owner approves: %v", err)
	}
	for _, who := range []string{"accountant", "accountant_hr", "hr", "payroll_specialist"} {
		for _, action := range []string{"reopen", "post"} {
			if err := transition(who, 3, action); err == nil {
				t.Fatalf("%s could %s an approved run", who, action)
			}
		}
	}
	if err := transition("owner", 3, "post"); err != nil {
		t.Fatalf("owner posts: %v", err)
	}
	for _, action := range []string{"approve", "post"} {
		if err := transition("admin", 4, action); err != nil {
			t.Fatalf("admin %s: %v", action, err)
		}
	}
	for n := 3; n <= 4; n++ {
		if s, journals := status(n); s != "posted" || journals != 1 {
			t.Fatalf("run %d: status %s, %d journal entries", n, s, journals)
		}
	}

	// 4. The accountant keeps both social-security reports.
	var listed, reported int
	if err := asUser("accountant", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "select count(*) from public.hr_list_ssf_employees($1)", id(1)).Scan(&listed); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "select count(*) from public.hr_ssf_posted_payroll($1,'2026-01') where employee_satang=75000 and employer_satang=75000", id(1)).Scan(&reported)
	}); err != nil || listed != 1 || reported != 1 {
		t.Fatalf("accountant social-security reports: listed %d, posted %d, %v", listed, reported, err)
	}
}
