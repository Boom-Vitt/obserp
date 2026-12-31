package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestGLCloseNative(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	org := uuid.NewString()
	exec("insert into public.organizations(id,name,slug) values($1,'Synthetic close','test-gl-close')", org)
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	foreign := uuid.NewString()
	exec("insert into public.organizations(id,name,slug) values($1,'Another synthetic org','other-close')", foreign)
	for _, role := range []string{"owner", "admin", "member", "foreign"} {
		id := uuid.NewString()
		ids[role] = id
		exec("insert into auth.users(id,email,encrypted_password,email_confirmed_at) values($1,$2,$3,now())", id, role+"@synthetic.invalid", hash)
		if role == "foreign" {
			exec("insert into public.memberships(org_id,user_id,role) values($1,$2,'owner')", foreign, id)
		} else {
			exec("insert into public.memberships(org_id,user_id,role) values($1,$2,$3)", org, id, role)
		}
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(51)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(rt.server)
	defer srv.Close()
	cookies := map[string]*http.Cookie{}
	for role := range ids {
		resp := doSameOriginReq(t, srv.Client(), http.MethodPost, srv.URL, "/api/auth/login", map[string]string{"email": role + "@synthetic.invalid", "password": password}, nil)
		readAllClose(t, resp)
		cookies[role] = findSessionCookie(resp, rt.vault.Name())
		if resp.StatusCode != 200 || cookies[role] == nil {
			t.Fatalf("login %s: %d", role, resp.StatusCode)
		}
	}
	type result struct {
		Status, Version string
		Transfer        string `json:"transfer_state"`
		End             string `json:"period_end"`
		Org             string `json:"org_id"`
		Actions         []string
		Locked          string `json:"locked_through"`
		Pending         int    `json:"pending_documents"`
		Items           []struct {
			ID, Kind string
			Amount   string `json:"amount_satang"`
		} `json:"pending_items"`
		Profit   string `json:"profit_satang"`
		Blockers []string
		Tasks    []struct{ Key string }
		Rows     []struct {
			Code    string
			Carry   string `json:"carry_satang"`
			Opening string `json:"opening_satang"`
		}
	}
	period := "2020-03"
	call := func(role, action, version string, extra map[string]any, want int) result {
		t.Helper()
		path := "/api/v2/finance/close"
		method := "GET"
		var body any
		if action == "" {
			path += "?period=" + period
		} else {
			method = "POST"
			if extra == nil {
				extra = map[string]any{}
			}
			extra["action"] = action
			extra["version"] = version
			extra["period"] = period
			body = extra
		}
		res := doSameOriginReq(t, srv.Client(), method, srv.URL, path, body, cookies[role])
		raw := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s %s %s: HTTP %d want %d %.250s", role, action, period, res.StatusCode, want, raw)
		}
		var out result
		if want == 200 && (json.Unmarshal(raw, &out) != nil || len(out.Version) != 64) {
			t.Fatalf("bad close response %.200s", raw)
		}
		return out
	}
	call("member", "", "", nil, 403)
	period = "2020-02"
	if result := call("owner", "", "", nil, 200); result.End != "2020-02-29" || result.Org != org {
		t.Fatal("invalid leap month or organization")
	}
	period = "2020-03"
	view := call("owner", "", "", nil, 200)
	version := view.Version
	view = call("owner", "configure", version, map[string]any{"year_end_month": 3}, 200)
	call("owner", "configure", version, map[string]any{"year_end_month": 4}, 409)
	for _, a := range []struct{ code, kind string }{{"1100", "asset"}, {"3200", "equity"}, {"4100", "income"}, {"5100", "expense"}} {
		exec("insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values($1,$2,$2,$2,$3) on conflict do nothing", org, a.code, a.kind)
	}
	post := func(date, dr, cr string, amt int) {
		t.Helper()
		exec(`with e as (insert into public.journal_entries(org_id,entry_date,memo,created_by) values($1,$2::text::date,'Synthetic test',$3) returning org_id,id)
 insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
 select org_id,id,1,$4,$6::bigint,0 from e union all select org_id,id,2,$5,0,$6::bigint from e`, org, date, ids["owner"], dr, cr, amt)
	}
	post("2020-03-01", "1100", "3200", 300)
	post("2020-03-02", "1100", "4100", 1000)
	post("2020-03-03", "5100", "1100", 200)
	view = call("owner", "", "", nil, 200)
	alien := call("foreign", "", "", nil, 200)
	if alien.Org != foreign || alien.Profit != "0" || alien.Pending != 0 || len(alien.Rows) > 0 {
		t.Fatal("cross-workspace financial data")
	}
	call("foreign", "configure", view.Version, map[string]any{"year_end_month": 1}, 409)
	if view.Profit != "800" {
		t.Fatalf("YTD got %s", view.Profit)
	}
	view = call("owner", "start", view.Version, nil, 200)
	if len(view.Tasks) == 0 {
		t.Fatal("empty checklist")
	}
	for _, task := range view.Tasks {
		view = call("owner", "task", view.Version, map[string]any{"task_key": task.Key, "completed": true}, 200)
	}
	if len(view.Blockers) > 0 {
		t.Fatalf("unexpected %v", view.Blockers)
	}
	call("admin", "task", view.Version, map[string]any{"task_key": view.Tasks[0].Key, "completed": false}, 403)
	call("owner", "task", view.Version, map[string]any{"task_key": view.Tasks[0].Key}, 422)
	view = call("owner", "submit", view.Version, nil, 200)
	exec("update public.accounting_periods set submitted_by=null where org_id=$1 and period_start='2020-03-01'", org)
	missing := call("admin", "", "", nil, 200)
	if !slices.Contains(missing.Blockers, "changed") {
		t.Fatal("missing preparer accepted")
	}
	call("admin", "approve", missing.Version, nil, 422)
	exec("update public.accounting_periods set submitted_by=$2 where org_id=$1 and period_start='2020-03-01'", org, ids["owner"])
	call("owner", "approve", view.Version, nil, 403)
	post("2020-03-04", "1100", "4100", 5)
	stale := call("admin", "", "", nil, 200)
	if !strings.Contains(fmt.Sprint(stale.Blockers), "changed") {
		t.Fatalf("changed journal must block: %v", stale.Blockers)
	}
	call("admin", "approve", stale.Version, nil, 422)
	view = call("admin", "return", stale.Version, map[string]any{"note": "Refresh the trial balance"}, 200)
	view = call("owner", "submit", view.Version, nil, 200)
	view = call("admin", "review", view.Version, nil, 200)
	// Two tabs submitting the same revision must serialize to one transfer.
	payload, _ := json.Marshal(map[string]string{"period": period, "version": view.Version, "action": "approve"})
	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/v2/finance/close", strings.NewReader(string(payload)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", srv.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(cookies["admin"])
		go func() {
			res, e := srv.Client().Do(req)
			if e != nil {
				done <- 0
				return
			}
			res.Body.Close()
			done <- res.StatusCode
		}()
	}
	first, second := <-done, <-done
	if !((first == 200 && second == 409) || (first == 409 && second == 200)) {
		t.Fatalf("double approval status %d and %d", first, second)
	}
	approved := call("admin", "", "", nil, 200)
	if approved.Transfer != "posted" || approved.Status != "closed" || approved.Profit != "805" {
		t.Fatalf("incorrect status or profit: %s %s", approved.Status, approved.Profit)
	}
	call("admin", "approve", view.Version, nil, 409)
	exec("update public.accounting_close_policies set require_review=true where org_id=$1", org)
	drift := call("admin", "", "", nil, 200)
	if !slices.Contains(drift.Blockers, "changed") || slices.Contains(drift.Actions, "lock") {
		t.Fatal("stale final lock offered")
	}
	call("admin", "lock", drift.Version, nil, 422)
	exec("update public.accounting_close_policies set require_review=false where org_id=$1", org)
	view = call("admin", "lock", approved.Version, nil, 200)
	if view.Status != "final_locked" {
		t.Fatalf("lock %s", view.Status)
	}
	// The existing append-only triggers reject header and line changes.
	for _, query := range []string{
		"update public.journal_entries set entry_date=entry_date where org_id=$1",
		"update public.journal_entries set closing_year_end=closing_year_end where org_id=$1",
		"update public.journal_lines set debit_satang=debit_satang where org_id=$1"} {
		if _, err = db.Exec(ctx, query, org); err == nil {
			t.Fatal("journal update allowed")
		}
	}
	for _, table := range []string{"journal_entries", "journal_lines"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			var writable bool
			if err = db.QueryRow(ctx, "select has_table_privilege('authenticated',$1,$2)", "public."+table, op).Scan(&writable); err != nil || writable {
				t.Fatalf("unsafe direct %s on %s", op, table)
			}
		}
	}
	period = "2020-04"
	view = call("owner", "", "", nil, 200)
	if view.Profit != "0" {
		t.Fatal("year results leaked forward")
	}
	found := false
	for _, a := range view.Rows {
		if a.Code == "3200" && a.Opening == "-1105" {
			found = true
		}
	}
	if !found {
		t.Fatal("retained earnings lost or doubled")
	}

	// Closing a month is not a license to alter earlier reports.
	call("owner", "configure", view.Version, map[string]any{"year_end_month": 12}, 422)
	if _, err = db.Exec(ctx, "insert into public.journal_entries(org_id,entry_date,memo,created_by) values($1,'2020-03-15','Late',$2)", org, ids["owner"]); err == nil {
		t.Fatal("late posting accepted")
	}
	if _, err = db.Exec(ctx, "update public.year_end_preferences set fiscal_end_month=12 where org_id=$1", org); err == nil {
		t.Fatal("fiscal calendar changed")
	}
	period = "2020-05"
	gap := call("owner", "", "", nil, 200)
	if !strings.Contains(fmt.Sprint(gap.Blockers), "earlier") {
		t.Fatal("missing April ignored")
	}
	period = "2020-04"
	post("2020-04-01", "5100", "1100", 105)
	// Twelve actual monthly reviews: zero movement months do not create opening
	// entries. The next March transfers only this year's loss.
	for i := 0; i < 12; i++ {
		period = time.Date(2020, time.April+time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		view = call("owner", "", "", nil, 200)
		view = call("owner", "start", view.Version, nil, 200)
		for _, task := range view.Tasks {
			view = call("owner", "task", view.Version, map[string]any{"task_key": task.Key, "completed": true}, 200)
		}
		view = call("owner", "submit", view.Version, nil, 200)
		view = call("admin", "approve", view.Version, nil, 200)
		if view.Status != "closed" || view.Profit != "-105" {
			t.Fatalf("wrong carried P&L for %s", period)
		}
	}
	period = "2021-04"
	view = call("owner", "", "", nil, 200)
	var count int
	if err := db.QueryRow(ctx, "select count(*) from public.journal_entries where org_id=$1 and closing_year_end is not null", org).Scan(&count); err != nil || count != 2 {
		t.Fatal("wrong closing count", count, err)
	}
	found = false
	for _, row := range view.Rows {
		if row.Code == "3200" && row.Opening == "-1000" && view.Profit == "0" {
			found = true
		}
	}
	if !found {
		t.Fatal("second year carry counted incorrectly")
	}

	// The established purchase flow defaults to closed_only. Its operational
	// cutoff permits posting but must never imply a reviewed ledger close.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "select set_config('request.jwt.claims', jsonb_build_object('role','authenticated','sub',$1::text,'aal','aal2')::text,true)", ids["owner"]); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "select public.install_thai_sme_chart($1::uuid)", org); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "select public.update_tax_business_profile($1::uuid,'Test seller','Test location','1111111111119',true,700,true,'HQ')", org); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	vendor, bill := uuid.NewString(), uuid.NewString()
	exec("insert into public.vendors(id,org_id,name) values($1,$2,'Test vendor')", vendor, org)
	exec(`insert into public.costs(id,org_id,category,amount_satang,input_vat_satang,input_vat_rate,incurred_on,vendor,vendor_id,bill_number,bill_date,due_date,purchase_cost_kind)
 values($1,$2,'other',107000,7000,7,'2021-04-05','Test vendor',$3,'GL-TEST-APR','2021-04-05','2021-04-20','bill')`, bill, org, vendor)
	view = call("owner", "", "", nil, 200)
	if view.Pending != 1 {
		t.Fatal("missing pending bill")
	}
	call("owner", "cutoff", view.Version, nil, 422)
	view = call("owner", "start", view.Version, nil, 200)
	for _, task := range view.Tasks {
		view = call("owner", "task", view.Version, map[string]any{"task_key": task.Key, "completed": true}, 200)
	}
	version = view.Version
	view = call("owner", "cutoff", version, nil, 200)
	if view.Status != "open" || view.Locked != "2021-04-30" || view.Pending != 1 || len(view.Items) != 1 || view.Items[0].ID != bill {
		t.Fatalf("cutoff did not preserve pending item %d %v", view.Pending, view.Actions)
	}
	call("owner", "cutoff", version, nil, 409)
	call("owner", "post", view.Version, map[string]any{"document_kind": "vendor_bill", "document_id": "malformed"}, 422)
	call("owner", "submit", view.Version, nil, 422)
	call("owner", "post", view.Version, map[string]any{"document_kind": "vendor_bill", "document_id": uuid.NewString()}, 422)
	version = view.Version
	view = call("owner", "post", version, map[string]any{"document_kind": "vendor_bill", "document_id": bill}, 200)
	if view.Pending != 0 || view.Status != "open" {
		t.Fatal("unexpected posting result")
	}
	call("owner", "post", version, map[string]any{"document_kind": "vendor_bill", "document_id": bill}, 409)
	view = call("owner", "submit", view.Version, nil, 200)
	call("owner", "approve", view.Version, nil, 403)
	view = call("admin", "review", view.Version, nil, 200)
	view = call("admin", "approve", view.Version, nil, 200)
	view = call("admin", "lock", view.Version, nil, 200)
	if view.Status != "final_locked" || view.Profit != "-100000" {
		t.Fatalf("wrong bill close %v %s", view.Status, view.Profit)
	}

	// Pending status must survive both a cutoff and the transition to a new year.
	// The earlier dossier must be resolved in its own period.
	period = "2021-05"
	sales, client, snap := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec("insert into public.clients(id,org_id,name) values($1,$2,'Synthetic buyer')", client, org)
	exec(`insert into public.invoices(id,org_id,client_id,number,status,issue_date,due_date,prices_include_vat,wht_rate_bps)
 values($1,$2,$3,'GL-TEST-MAY','draft','2021-05-05','2021-05-12',false,0)`, sales, org, client)
	exec(`insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps)
 values($1,$2,'Synthetic item',10000,700)`, org, sales)
	// Historical snapshot fixture patterned on db/tests/non_crm_retention.sql.
	exec(`insert into public.invoice_snapshots(id,org_id,invoice_id,source_version,number,snapshot,issued_by)
 select $1,org_id,id,version,number,jsonb_build_object('kind','operational_invoice','document',jsonb_build_object(
 'number',number,'issueDate',issue_date,'vatByRate',tax_breakdown,'pricesIncludeVat',prices_include_vat,
 'subtotalSatang',subtotal_satang,'discountSatang',discount_satang,'vatSatang',vat_satang,'totalSatang',total_satang,
 'whtSatang',wht_satang,'whtRateBps',wht_rate_bps,'amountDueSatang',amount_satang)),$2 from public.invoices where id=$3`, snap, ids["owner"], sales)
	exec("update public.invoices set status='sent',issued_snapshot_id=$1 where id=$2", snap, sales)
	prepare := func() result {
		v := call("owner", "", "", nil, 200)
		v = call("owner", "start", v.Version, nil, 200)
		for _, task := range v.Tasks {
			v = call("owner", "task", v.Version, map[string]any{"task_key": task.Key, "completed": true}, 200)
		}
		return v
	}
	view = prepare()
	view = call("owner", "cutoff", view.Version, nil, 200)
	period = "2022-04"
	next := call("owner", "", "", nil, 200)
	if next.Pending != 1 || len(next.Items) != 0 || !slices.Contains(next.Blockers, "pending") {
		t.Fatal("prior fiscal year's unposted invoice hidden or actionable in another period")
	}
	period = "2021-05"
	view = call("owner", "post", view.Version, map[string]any{"document_kind": "sales_invoice", "document_id": sales}, 200)
	if view.Pending != 0 || !slices.Contains(view.Actions, "submit") {
		t.Fatal("invoice posting did not clear pending")
	}
	if err := db.QueryRow(ctx, "select count(*) from public.journal_entries where org_id=$1 and source_invoice_id=$2", org, sales).Scan(&count); err != nil || count != 1 {
		t.Fatal("unexpected invoice journal count", count)
	}
	view = call("owner", "submit", view.Version, nil, 200)
	view = call("admin", "approve", view.Version, nil, 200)
	period = "2021-06"
	exec("insert into public.posting_settings(org_id,period_rule) values($1,'open_only') on conflict (org_id) do update set period_rule='open_only'", org)
	bill = uuid.NewString()
	exec(`insert into public.costs(id,org_id,category,amount_satang,input_vat_satang,input_vat_rate,incurred_on,vendor,vendor_id,bill_number,bill_date,due_date,purchase_cost_kind)
 values($1,$2,'other',107000,7000,7,'2021-06-05','Test vendor',$3,'GL-TEST-JUN','2021-06-05','2021-06-20','bill')`, bill, org, vendor)
	view = prepare()
	if slices.Contains(view.Actions, "cutoff") {
		t.Fatal("open-only bill would be stranded")
	}
	period = "2021-07"
	if v := call("owner", "", "", nil, 200); v.Pending != 1 || len(v.Items) != 0 {
		t.Fatal("prior month bill lost")
	}
	period = "2021-06"
	view = call("owner", "post", view.Version, map[string]any{"document_kind": "vendor_bill", "document_id": bill}, 200)
	if view.Pending != 0 || view.Locked != "2021-05-31" {
		t.Fatal("open-only bill moved cutoff")
	}
	// A historical claim posts in its decision month. A return reverses that exact posting.
	claim := uuid.NewString()
	exec(`insert into public.expense_claims(id,org_id,employee,number,title,status,submitted_at,decided_at,decided_by)
 values($1,$2,$3,'GL-EXP-JUN','Supplies','approved','2021-05-31','2021-06-05',$4)`, claim, org, ids["member"], ids["admin"])
	exec(`insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang)
 values($1,$2,'2021-05-25','inventory','Supplies',5200)`, org, claim)
	view = call("owner", "", "", nil, 200)
	postClaim := func(kind string, status int) result {
		return call("owner", "post", view.Version, map[string]any{"document_kind": kind, "document_id": claim}, status)
	}
	if view.Pending != 1 || len(view.Items) != 1 || view.Items[0].Kind != "expense_claim" || view.Items[0].ID != claim {
		t.Fatalf("missing claim to post: pending=%d, items=%v", view.Pending, view.Items)
	}
	postClaim("expense_claim_reversal", 422)
	view = postClaim("expense_claim", 200)
	if view.Pending != 0 || view.Locked != "2021-05-31" {
		t.Fatal("claim did not clear or moved cutoff")
	}
	exec(`update public.expense_claims set status='rejected',decision_note='Wrong amount',decided_at='2021-06-12' where id=$1`, claim)
	// Simulate a legacy edit before the return had been reversed. The journal still says 5,200.
	exec("update public.expense_lines set amount_satang=6100 where org_id=$1 and claim_id=$2", org, claim)
	view = call("owner", "", "", nil, 200)
	if view.Pending != 1 || len(view.Items) != 1 || view.Items[0].Kind != "expense_claim_reversal" || view.Items[0].Amount != "5200" {
		t.Fatalf("missing reversal: pending=%d, items=%v", view.Pending, view.Items)
	}
	postClaim("expense_claim", 422)
	version = view.Version
	view = postClaim("expense_claim_reversal", 200)
	call("owner", "post", version, map[string]any{"document_kind": "expense_claim_reversal", "document_id": claim}, 409)
	if view.Pending != 0 || view.Locked != "2021-05-31" {
		t.Fatal("reversal did not clear or moved cutoff")
	}
	// The legacy SQL monthly close predates the GL transfer. An operational
	// closed status alone is not proof that a March result moved to 3200.
	period = "2022-03"
	tx, err = db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, role := range []string{"owner", "admin"} {
		if _, err = tx.Exec(ctx, "select set_config('request.jwt.claims', jsonb_build_object('role','authenticated','sub',$1::text,'aal','aal2')::text,true)", ids[role]); err != nil {
			t.Fatal(err)
		}
		if role == "owner" {
			for _, sql := range []string{
				"select public.start_month_end_checklist($1::uuid,'2022-03')",
				"select public.update_month_end_task($1::uuid,'2022-03',task_key,auth.uid(),true) from public.month_end_tasks where org_id=$1 and period='2022-03-01'",
				"select public.submit_accounting_period($1::uuid,'2022-03')"} {
				if _, err = tx.Exec(ctx, sql, org); err != nil {
					t.Fatal(err)
				}
			}
		} else if _, err = tx.Exec(ctx, "select public.approve_accounting_period($1::uuid,'2022-03')", org); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	view = call("owner", "", "", nil, 200)
	if view.Status != "closed" {
		t.Fatal("legacy setup must be closed")
	}
	if view.Transfer != "unverified" || !slices.Contains(view.Blockers, "legacy_lock") || slices.Contains(view.Actions, "lock") {
		t.Fatal("unverified transfer not identified", view.Blockers)
	}
	for _, row := range view.Rows {
		if row.Code == "3200" && row.Carry == "-1000" {
			return
		}
	}
	t.Fatal("unposted retained earnings were projected as real")
}
