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

// Owner decision 2026-12-08 (20261231098830): HR roles (hr_manager, hr) and owner and admin list employees with
// branch, department and position, within their branch scope; the accountant, a plain member, a team lead and
// credentialing are refused (403), another workspace and a caller with no session get nothing, and no SSF, national
// ID, tax ID or bank key is returned.
// Commander ruling the same day: an internal auditor named as someone's manager never decides their expense (the
// module guard already refuses it), while an ordinary assigned manager still does.
func TestHRDirectoryNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/hr_directory.sql")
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
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'hrdir%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(95)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	id := func(n int) string { return fmt.Sprintf("c0942000-0000-4000-8000-%012d", n) }
	users := map[string]int{"owner": 10, "admin": 11, "hr_manager": 12, "hr_officer": 13, "accountant": 14, "member": 15,
		"credentialing": 16, "other_org": 17, "auditor": 18, "manager": 19, "filer": 20, "filer2": 21}
	cookies := map[string]*http.Cookie{}
	for who, n := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("hrdir%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		if cookies[who] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[who] == nil {
			t.Fatalf("login %s returned %d", who, res.StatusCode)
		}
	}
	call := func(who, method, path, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, server.URL+path, strings.NewReader(body))
		r.RequestURI = ""
		if c := cookies[who]; c != nil {
			r.AddCookie(c)
		}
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

	// 1. Per-role parity on the HR list.
	type employee struct {
		EmployeeCode  string `json:"employee_code"`
		HomeBranch    string `json:"home_branch"`
		Department    string `json:"department"`
		Title         string `json:"title"`
		HireDate      string `json:"hire_date"`
		ContractEnded bool   `json:"contract_ended"`
	}
	list := func(who string) (int, []employee, string) {
		t.Helper()
		code, raw := call(who, "GET", "/api/v2/ops/hr", "")
		var page struct{ Items []employee }
		if code == 200 {
			if err := json.Unmarshal([]byte(raw), &page); err != nil {
				t.Fatalf("%s list: %v %s", who, err, raw)
			}
		}
		return code, page.Items, raw
	}
	codes := func(rows []employee) []string {
		out := []string{}
		for _, r := range rows {
			out = append(out, r.EmployeeCode)
		}
		slices.Sort(out)
		return out
	}
	all := []string{"EMP-NOBRANCH", "EMP-NORTH", "EMP-SOUTH"}
	// HR roles see their bound branches; an employee with no branch is listed to owner and admin only.
	want := map[string][]string{"owner": all, "admin": all, "hr_officer": {"EMP-NORTH", "EMP-SOUTH"}, "hr_manager": {"EMP-NORTH"}}
	for who, codesWant := range want {
		code, rows, raw := list(who)
		if code != 200 || !slices.Equal(codes(rows), codesWant) {
			t.Fatalf("%s HR list = %d %v, want %v: %s", who, code, codes(rows), codesWant, raw)
		}
		for _, secret := range []string{"3100000000017", "EMP-OTHERORG"} {
			if strings.Contains(raw, secret) {
				t.Fatalf("%s HR list carries %s: %s", who, secret, raw)
			}
		}
		// No identity or bank key at all, not even an empty one.
		var keyed struct{ Items []map[string]any }
		if err := json.Unmarshal([]byte(raw), &keyed); err != nil {
			t.Fatal(err)
		}
		for _, item := range keyed.Items {
			for _, key := range []string{"national_id", "tax_id", "bank_account", "ssf_number"} {
				if _, ok := item[key]; ok {
					t.Fatalf("%s HR list row carries %q: %s", who, key, raw)
				}
			}
		}
		// EMP-NORTH's record (testdata/hr_directory.sql) gives its department and position.
		if !slices.ContainsFunc(rows, func(r employee) bool {
			return r.EmployeeCode == "EMP-NORTH" && r.HomeBranch == "00001" && r.Department == "Nursing" && r.Title == "Staff nurse" &&
				strings.HasPrefix(r.HireDate, "2020-01-01") && r.ContractEnded
		}) {
			t.Fatalf("%s does not see EMP-NORTH with its department and position: %s", who, raw)
		}
	}
	// hr:access alone (accountant, credentialing), a plain member, a team lead (dept_manager) and the auditor are
	// refused at the route, not answered with an empty list.
	for _, who := range []string{"accountant", "member", "credentialing", "auditor", "manager"} {
		if code, rows, raw := list(who); code != 403 {
			t.Fatalf("%s HR list = %d %v: %s", who, code, codes(rows), raw)
		}
	}
	// Another workspace's owner, even asking for this workspace, reads only their own.
	if code, rows, raw := list("other_org"); code != 200 || !slices.Equal(codes(rows), []string{"EMP-OTHERORG"}) {
		t.Fatalf("other workspace HR list = %d %v: %s", code, codes(rows), raw)
	}
	if code, raw := call("nobody", "GET", "/api/v2/ops/hr", ""); code != 401 {
		t.Fatalf("no session HR list = %d %s", code, raw)
	}

	// 1b. Who approves for whom: the same people, people without an approver first, set for several at once.
	type approvers struct {
		People []struct {
			ID         string  `json:"id"`
			ApproverID *string `json:"approver_id"`
		}
		Approvers []struct{ ID string }
	}
	approverCall := func(who, method, body string, code int) approvers {
		t.Helper()
		got, raw := call(who, method, "/api/v2/ops/hr/approvers", body)
		var out approvers
		if got != code || json.Unmarshal([]byte(raw), &out) != nil {
			t.Fatalf("%s %s approvers %s = %d %s, want %d", who, method, body, got, raw, code)
		}
		return out
	}
	set := func(approver int, people ...int) string {
		ids := []string{}
		for _, n := range people {
			ids = append(ids, id(n))
		}
		raw, _ := json.Marshal(map[string]any{"employee_ids": ids, "approver_id": id(approver)})
		return string(raw)
	}
	of := func(list approvers, n int) string {
		for _, p := range list.People {
			if p.ID == id(n) {
				if p.ApproverID == nil {
					return "none"
				}
				return *p.ApproverID
			}
		}
		return "not listed"
	}
	for _, who := range []string{"accountant", "member", "credentialing", "auditor", "manager"} {
		approverCall(who, "GET", "", 403)
		approverCall(who, "POST", set(19, 20), 403)
	}
	// The auditor (18) cannot approve, so 20 counts as a person without an approver.
	seen := approverCall("owner", "GET", "", 200)
	if len(seen.People) != 11 || of(seen, 20) != "none" || of(seen, 21) != id(19) || seen.People[len(seen.People)-1].ID != id(21) {
		t.Fatalf("owner approver list = %+v", seen)
	}
	if slices.ContainsFunc(seen.Approvers, func(p struct{ ID string }) bool { return p.ID == id(18) || p.ID == id(14) }) {
		t.Fatalf("the auditor or the accountant is offered as an approver: %+v", seen.Approvers)
	}
	if north := approverCall("hr_manager", "GET", "", 200); len(north.People) != 1 || of(north, 20) != "none" {
		t.Fatalf("branch HR approver list = %+v", north)
	}
	approverCall("hr_manager", "POST", set(19, 20, 21), 403) // 21 works at another branch, so 20 is not set either
	if of(approverCall("owner", "GET", "", 200), 20) != "none" {
		t.Fatal("a refused change was half saved")
	}
	approverCall("hr_officer", "POST", set(20, 20), 422)
	// Nobody chooses their own approver while another owner or admin can.
	if code, raw := call("admin", "POST", "/api/v2/ops/hr/approvers", set(19, 11)); code != 422 || !strings.Contains(raw, "own_approver") {
		t.Fatalf("admin sets their own approver = %d %s", code, raw)
	}
	approverCall("hr_officer", "POST", set(18, 20), 422)
	approverCall("hr_officer", "POST", set(17, 20), 422)
	approverCall("hr_officer", "POST", `{"employee_ids":[],"approver_id":"`+id(19)+`"}`, 400)
	approverCall("owner", "POST", set(10, 17), 403) // a person of another workspace
	if both := approverCall("hr_officer", "POST", set(15, 20, 21), 200); of(both, 20) != id(15) || of(both, 21) != id(15) {
		t.Fatalf("two people at once = %+v", both)
	}
	var quotas int
	if err := db.QueryRow(ctx, `select count(*) from public.hr_leave_allowances where org_id=$1 and quota_days=10 and not approver_only`, id(1)).Scan(&quotas); err != nil || quotas != 2 {
		t.Fatalf("leave quotas kept = %d, %v", quotas, err)
	}
	approverCall("owner", "POST", set(19, 21), 200)

	// 1c. Leave from start to finish: HR sets the days, the employee asks, the approver decides, and each sees the result.
	year := time.Now().In(time.FixedZone("ICT", 7*3600)).Year()
	next := fmt.Sprintf("%d", year+1)
	leaveDays := func(who, method, query, body string, code int) string {
		t.Helper()
		got, raw := call(who, method, "/api/v2/ops/hr/leave-quotas"+query, body)
		if got != code {
			t.Fatalf("%s %s leave-quotas%s %s = %d %s, want %d", who, method, query, body, got, raw, code)
		}
		return raw
	}
	grant := func(days int, people ...int) string {
		rows := []map[string]any{}
		for _, n := range people {
			rows = append(rows, map[string]any{"employee_id": id(n), "days": days})
		}
		raw, _ := json.Marshal(map[string]any{"year": year + 1, "quotas": rows})
		return string(raw)
	}
	has := func(raw, want string) {
		t.Helper()
		if !strings.Contains(strings.ReplaceAll(strings.ReplaceAll(raw, " ", ""), "\n", ""), want) {
			t.Fatalf("%s is not in %s", want, raw)
		}
	}
	for _, who := range []string{"accountant", "member", "credentialing", "auditor", "manager"} {
		leaveDays(who, "GET", "", "", 403)
		leaveDays(who, "POST", "", grant(8, 20), 403)
	}
	has(leaveDays("owner", "GET", "", "", 200), fmt.Sprintf(`"year":%d`, year))
	has(leaveDays("hr_manager", "GET", "?year="+next, "", 200), `"quota_days":null`)
	leaveDays("owner", "GET", "?year=x", "", 400)
	leaveDays("owner", "GET", "?year=2020", "", 400)
	leaveDays("hr_manager", "POST", "", grant(8, 20, 21), 403) // 21 works at another branch, so 20 is not set either
	if strings.Contains(leaveDays("owner", "GET", "?year="+next, "", 200), `"quota_days":8`) || strings.Contains(leaveDays("owner", "GET", "?year="+next, "", 200), `"quota_days": 8`) {
		t.Fatal("a refused quota was half saved")
	}
	leaveDays("hr_officer", "POST", "", grant(367, 20), 400)
	leaveDays("hr_officer", "POST", "", `{"year":`+next+`,"quotas":[]}`, 400)
	leaveDays("hr_officer", "POST", "", `{"year":`+next+`,"quotas":[{"employee_id":"`+id(20)+`"}]}`, 400) // no number is not zero
	has(leaveDays("owner", "POST", "", grant(8, 19), 422), `"approver_missing"`)
	has(leaveDays("owner", "POST", "", grant(8, 10), 422), `"own_quota"`)
	leaveDays("hr_officer", "POST", "", grant(8, 20, 21), 200)
	leaveDays("hr_officer", "PUT", "", `{"name":"ลาป่วย","days":30}`, 403)
	has(leaveDays("owner", "PUT", "", `{"name":"ลาป่วย","days":30}`, 200), `{"name":"ลาป่วย","quota_days":30}`)
	ess := func(who string) (me struct {
		LeaveBalances []struct {
			Year      int
			LeaveType string  `json:"leave_type"`
			Remaining float64 `json:"remaining_days"`
		} `json:"leave_balances"`
		LeaveTypes []struct{ ID, Name string } `json:"leave_types"`
		Requests   []struct{ ID, Status, Note string }
		Decisions  []struct {
			ID, Kind, Name string
			Days           float64
			LeaveType      string `json:"leave_type"`
		}
	}) {
		t.Helper()
		code, raw := call(who, "GET", "/api/v2/erp/ess/me", "")
		if err := json.Unmarshal([]byte(raw), &me); code != 200 || err != nil {
			t.Fatalf("%s statement = %d %v %s", who, code, err, raw)
		}
		return me
	}
	ask := func(body string, code int) string {
		t.Helper()
		got, raw := call("filer2", "POST", "/api/v2/erp/ess/requests", `{"kind":"leave",`+body+`}`)
		var sent struct{ ID string }
		if json.Unmarshal([]byte(raw), &sent); got != code {
			t.Fatalf("leave %s = %d %s, want %d", body, got, raw, code)
		}
		return sent.ID
	}
	answer := func(who, request, status, note string, code int) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"kind": "leave", "id": request, "status": status, "note": note})
		if got, raw := call(who, "POST", "/api/v2/erp/ess/decisions", string(body)); got != code {
			t.Fatalf("%s %s = %d %s, want %d", who, status, got, raw, code)
		}
	}
	two := ask(`"date":"`+next+`-03-02","days":2`, 200)
	half := ask(`"date":"`+next+`-03-09","days":1,"half_day":true`, 200)
	sick := ask(`"date":"`+next+`-03-16","days":1,"leave_type_id":"`+ess("filer2").LeaveTypes[0].ID+`"`, 200)
	ask(`"date":"`+next+`-03-23","days":1,"leave_type_id":"sick"`, 400)
	ask(`"date":"`+next+`-03-23","days":1,"leave_type_id":"`+id(99)+`"`, 422)
	if code, raw := call("filer2", "POST", "/api/v2/erp/ess/requests", `{"kind":"leave","date":"`+next+`-05-01","days":40,"leave_type_id":"`+ess("filer2").LeaveTypes[0].ID+`"}`); code != 422 || !strings.Contains(raw, "ลาป่วย คงเหลือ 29 วัน") {
		t.Fatalf("too many sick days = %d %s", code, raw)
	}
	if waits := ess("manager").Decisions; len(waits) != 3 || waits[0].ID != two || waits[1].Days != 0.5 || waits[2].LeaveType != "ลาป่วย" {
		t.Fatalf("what waits for the approver = %+v", waits)
	}
	has(leaveDays("owner", "POST", "", grant(2, 21), 422), `"quota_below_used"`)
	answer("filer2", two, "approved", "", 409)
	answer("member", two, "approved", "", 409)
	answer("manager", two, "paid", "", 400)
	answer("manager", two, "rejected", " ", 400)
	answer("manager", two, "approved", "", 200)
	answer("manager", two, "approved", "", 200) // a second tap changes nothing
	answer("manager", sick, "rejected", "ขอใบรับรองแพทย์", 200)
	answer("filer2", half, "cancelled", "", 200)
	answer("manager", half, "approved", "", 409)
	me := ess("filer2")
	if len(me.LeaveBalances) < 2 || me.LeaveBalances[0].Year != year+1 || me.LeaveBalances[0].Remaining != 6 || me.LeaveBalances[1].Remaining != 30 {
		t.Fatalf("days left = %+v", me.LeaveBalances)
	}
	if !slices.ContainsFunc(me.Requests, func(r struct{ ID, Status, Note string }) bool {
		return r.ID == sick && r.Status == "REJECTED" && r.Note == "ขอใบรับรองแพทย์"
	}) {
		t.Fatalf("the refusal has no reason: %+v", me.Requests)
	}

	// 2. Expense decisions: the auditor named manager of 20 is refused; the ordinary manager of 21 decides.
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
	today := time.Now().In(time.FixedZone("ICT", 7*3600)).Format("2006-01-02")
	file := func(who string) string {
		t.Helper()
		code, raw := call(who, "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"expense","date":%q,"amount_satang":5000}`, today))
		var claim struct{ ID string }
		if err := json.Unmarshal([]byte(raw), &claim); code != 200 || err != nil || claim.ID == "" {
			t.Fatalf("%s files expense = %d %s", who, code, raw)
		}
		return claim.ID
	}
	decide := func(who, claim, status string) error {
		return asUser(who, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "select public.transition_expense_claim($1,$2,$3::public.expense_status,'reason')", id(1), claim, status)
			return err
		})
	}
	// A stale assignment must block new filings as well as decisions on claims already waiting.
	audited := file("filer")
	if _, err := db.Exec(ctx, `update public.hr_leave_allowances set manager_id=$1 where employee_id=$2`, id(18), id(20)); err != nil {
		t.Fatal(err)
	}
	if code, raw := call("filer", "POST", "/api/v2/erp/ess/requests", fmt.Sprintf(`{"kind":"expense","date":%q,"amount_satang":5100}`, today)); code != 422 || !strings.Contains(raw, `"error":"approver_not_assigned"`) {
		t.Fatalf("new expense assigned to auditor = %d %s", code, raw)
	}
	for _, status := range []string{"approved", "rejected", "paid"} {
		if err := decide("auditor", audited, status); err == nil {
			t.Fatalf("auditor manager set an expense to %s", status)
		}
	}
	var status string
	if err := db.QueryRow(ctx, "select status::text from public.expense_claims where id=$1", audited).Scan(&status); err != nil || status != "submitted" {
		t.Fatalf("auditor-managed claim status = %q, %v", status, err)
	}
	if err := decide("manager", file("filer2"), "approved"); err != nil {
		t.Fatalf("assigned manager approves: %v", err)
	}

	// 3. The posted-payroll social-security report follows the social-security viewer (hr access and finance
	// membership) alone, not payroll access: the accountant and the owner get it; an HR officer, who is not finance,
	// does not, as before this change.
	month := time.Now().In(time.FixedZone("ICT", 7*3600)).Format("2006-01")
	report := func(who string) (string, error) {
		var out string
		err := asUser(who, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select coalesce(string_agg(employee_name||':'||employee_satang||':'||employer_satang,','),'') from public.hr_ssf_posted_payroll($1,$2)", id(1), month).Scan(&out)
		})
		return out, err
	}
	for _, who := range []string{"accountant", "owner"} {
		if got, err := report(who); err != nil || got != "พนักงานสาขาเหนือ:75000:75000" {
			t.Fatalf("%s social-security report = %q, %v", who, got, err)
		}
	}
	for _, who := range []string{"hr_officer", "member"} {
		if got, err := report(who); err == nil {
			t.Fatalf("%s read the social-security report: %q", who, got)
		}
	}
	// Without any payroll key (this throwaway database only; the product grant is unchanged), the accountant still files.
	if _, err := db.Exec(ctx, `alter table public.role_permissions disable trigger guard_role_permissions;
		delete from public.role_permissions where role_key='accountant' and permission_key like 'payroll:%';
		alter table public.role_permissions enable trigger guard_role_permissions`); err != nil {
		t.Fatal(err)
	}
	if got, err := report("accountant"); err != nil || got != "พนักงานสาขาเหนือ:75000:75000" {
		t.Fatalf("accountant without payroll keys social-security report = %q, %v", got, err)
	}
}
