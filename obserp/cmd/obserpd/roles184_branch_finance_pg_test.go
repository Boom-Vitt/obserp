package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// TestRoles184BranchFinancePG proves item 251 (owner rule 2026-12-10): a finance user bound to a branch sees only
// that branch; organisation-wide figures (rows with no branch and no branch document, cash) are only for grp_cfo and
// the owner. Rows without a branch of their own follow their document. Owner 2026-12-11: staff bound to no branch
// (accountant, buyer, warehouse, internal_audit ...) see the whole organisation in finance and purchasing; grp_exec
// and site_exec get no organisation finance; an owner or grp_cfo bound to a branch still reads the whole
// organisation. Finance pages and AI tools agree.
func TestRoles184BranchFinancePG(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/roles184_branch_finance.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	const toolPath = "/api/v2/test/roles184-tool"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(63),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			routes[toolPath] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				aCtx, actor, err := rt.actorResolver(r)
				if err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				var tracker agent.TaintTracker
				out, _, _, ok := rt.executeAgentTool(aCtx, r, actor, &tracker, nil, rt.now(), r.URL.Query().Get("tool"), `{}`)
				if !ok {
					w.WriteHeader(http.StatusInternalServerError)
				}
				_, _ = io.WriteString(w, out)
			})
		}}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	id := func(n int) string { return fmt.Sprintf("c1841000-0000-4000-8000-%012d", n) }
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'r184f%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(rt.server)
	defer server.Close()
	users := []int{10, 11, 12, 13, 15, 16, 17, 18, 120, 121, 122, 123, 124, 125, 126}
	names := map[int]string{10: "owner", 11: "accountant unbound", 12: "accountant@00001", 13: "grp_cfo unbound",
		15: "grp_exec unbound", 16: "grp_exec@00001", 17: "owner@00001", 18: "grp_cfo@00001",
		120: "procurement_mgr unbound", 121: "buyer unbound", 122: "warehouse unbound", 123: "internal_audit unbound",
		124: "buyer@00001", 125: "warehouse@00001", 126: "site_exec unbound"}
	cookies := map[int]*http.Cookie{}
	for _, n := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("r184f%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		cookies[n] = findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != 200 || cookies[n] == nil {
			t.Fatalf("login %d returned %d", n, res.StatusCode)
		}
	}
	get := func(user int, path string) string {
		t.Helper()
		r, err := http.NewRequest("GET", server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookies[user])
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(readAllClose(t, res))
		if res.StatusCode != 200 {
			t.Errorf("%s GET %s = %d: %s", names[user], path, res.StatusCode, raw)
		}
		return raw
	}
	// begin opens a transaction signed in as user; the caller rolls it back or commits it.
	begin := func(user int) pgx.Tx {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, "set local role authenticated"); err != nil {
			t.Fatal(err)
		}
		claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal1"}`, id(user), id(user+100))
		if _, err = tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, id(user)); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	signedRows := func(user int, query string) []string {
		t.Helper()
		tx := begin(user)
		defer tx.Rollback(ctx)
		rows, err := tx.Query(ctx, query, id(1))
		if err != nil {
			t.Fatalf("%s: %s: %v", names[user], query, err)
		}
		defer rows.Close()
		var result []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			result = append(result, v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return result
	}

	// Rows each user must see in finance (fin) and purchasing (pur); every other seeded row must stay hidden. Owner
	// 2026-12-11: staff bound to no branch see the whole organisation, bound staff their branch, and owner, admin and
	// grp_cfo everything even when bound. grp_exec and site_exec are not finance roles: no organisation finance.
	all, b1 := []string{"B0", "B1", "ORG"}, []string{"B1"}
	fin := map[int][]string{10: all, 11: all, 12: b1, 13: all, 16: b1, 17: all, 18: all, 123: all}
	pur := map[int][]string{10: all, 11: all, 12: b1, 13: all, 15: all, 16: b1, 17: all, 18: all,
		120: all, 121: all, 122: all, 123: all, 124: b1, 125: b1, 126: all}
	orgWide := func(u int) bool { return len(fin[u]) == len(all) }
	hasLedger := map[int]bool{10: true, 11: true, 12: true, 17: true} // is_org_finance: owner, admin or accountant base role
	// operating_site_read (catalog_site_allows, unchanged): an unbound user other than owner, admin or grp_cfo reaches
	// no operating site, so INV-R184-SITE1 stays hidden from them, as on main.
	site1 := map[int]bool{10: true, 12: true, 13: true, 16: true, 17: true, 18: true}
	finAccess := map[int]bool{10: true, 11: true, 12: true, 13: true, 15: true, 16: true, 17: true, 18: true, 123: true, 126: true}
	tables := []struct{ name, label string }{
		{"invoices", "number"}, {"costs", "notes"}, {"payments", "notes"}, {"credit_notes", "number"},
		{"subscriptions", "name"}, {"purchase_orders", "number"}, {"payment_claims", "reference"},
	}
	// Seeded labels per tag; branch-numbered documents carry the branch inside the number.
	label := func(table, tag string) string {
		branch := map[string]string{"B0": "00000", "B1": "00001"}[tag]
		switch table {
		case "credit_notes", "purchase_orders":
			prefix := map[string]string{"credit_notes": "CN", "purchase_orders": "PO"}[table]
			if branch == "" {
				return prefix + "-R184-ORG"
			}
			return prefix + "-" + branch + "-2026-000001"
		case "costs":
			return "COST-R184-" + tag
		case "payments":
			return "PAY-R184-" + tag
		case "subscriptions":
			return "SUB-R184-" + tag
		case "payment_claims":
			return "CLAIM-R184-" + tag
		}
		return "INV-R184-" + tag
	}
	for _, u := range users {
		for _, tb := range tables {
			got := signedRows(u, fmt.Sprintf("select %s from public.%s where org_id=$1 and %s like '%%R184%%' or org_id=$1 and %s ~ '-0000[01]-2026-'", tb.label, tb.name, tb.label, tb.label))
			want, scope := []string{}, fin[u]
			if tb.name == "purchase_orders" {
				scope = pur[u]
			}
			for _, tag := range scope {
				want = append(want, label(tb.name, tag))
			}
			if tb.name == "invoices" && site1[u] {
				want = append(want, "INV-R184-SITE1") // no tax branch yet: follows its operating site 00001
			}
			if tb.name == "payments" && slices.Contains(scope, "B1") {
				want = append(want, "PAY-R184-NB1") // no branch of its own: follows its invoice on 00001
			}
			if (tb.name == "payments" || tb.name == "payment_claims") && orgWide(u) {
				want = append(want, label(tb.name, "ADV")) // no branch and no invoice: organisation-wide
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s %s = %v, want %v", names[u], tb.name, got, want)
			}
		}
		// The ledger follows the invoice each entry posts; the manual entry (no branch, no document) is
		// organisation-wide. grp_cfo and grp_exec have no ledger at all, as before this chain.
		ledger := []string{}
		if hasLedger[u] {
			for _, tag := range fin[u] {
				ledger = append(ledger, "JE-R184-"+tag)
			}
		}
		lines := fmt.Sprint(2 * len(ledger)) // two per posted entry; the manual entry has none
		if hasLedger[u] && orgWide(u) {
			ledger = append(ledger, "JE-R184-MANUAL")
		}
		slices.Sort(ledger)
		je := signedRows(u, "select memo from public.journal_entries where org_id=$1 and memo like 'JE-R184-%'")
		slices.Sort(je)
		if !slices.Equal(je, ledger) {
			t.Errorf("%s journal_entries = %v, want %v", names[u], je, ledger)
		}
		jl := signedRows(u, "select count(*)::text from public.journal_lines where org_id=$1 and debit_satang+credit_satang between 777000 and 777002")
		if !slices.Equal(jl, []string{lines}) {
			t.Errorf("%s journal_lines = %v, want %s", names[u], jl, lines)
		}
		// site_scope_keys must answer exactly as catalog_site_allows, for every site, module and action, except that
		// reading ('access') is organisation-wide by design for an unbound user and a bound owner or grp_cfo.
		actions := `('create')`
		if map[int]bool{10: true, 12: true, 13: true, 16: true, 124: true, 125: true}[u] {
			actions = `('access'),('create')`
		}
		parity := signedRows(u, `select count(*)::text from (values($1::uuid),('00000000-0000-4000-8000-000000000999'::uuid)) o(org)
			cross join (values('00000'),('00001'),('00002'),('')) s(site) cross join (values('finance'),('purchases'),('inventory')) m(module)
			cross join (values`+actions+`) a(action)
			where private.catalog_site_allows(o.org,s.site,m.module,a.action) is distinct from
				(array[o.org::text,o.org::text||':'||s.site] && private.site_scope_keys(m.module,a.action))`)
		if !slices.Equal(parity, []string{"0"}) {
			t.Errorf("%s site_scope_keys differs from catalog_site_allows in %v cases", names[u], parity)
		}
		if !finAccess[u] {
			continue // read_financial_settings refuses without finance:access
		}
		cash := signedRows(u, "select cash_balance_satang::text from public.read_financial_settings($1)")
		if orgWide(u) != slices.Equal(cash, []string{"85000000"}) {
			t.Errorf("%s read_financial_settings = %v, want cash %v", names[u], cash, orgWide(u))
		}
	}

	present := func(u int, what, got string, in, out []string) {
		t.Helper()
		for _, v := range in {
			if !strings.Contains(got, v) {
				t.Errorf("%s %s: missing %q in %s", names[u], what, v, got)
			}
		}
		for _, v := range out {
			if strings.Contains(got, v) {
				t.Errorf("%s %s: unexpected %q in %s", names[u], what, v, got)
			}
		}
	}
	split := func(tags []string, f func(tag string) string) (in, out []string) {
		for _, tag := range all {
			if slices.Contains(tags, tag) {
				in = append(in, f(tag))
			} else {
				out = append(out, f(tag))
			}
		}
		return in, out
	}
	// Visible figures: costs B0 1000, B1 2000, ORG 4000 satang; one pending claim per tag plus the advance claim when
	// organisation-wide; open quotes follow the quotes module (crm scope), not these rules.
	quotes := map[int]string{10: "3", 11: "3", 12: "1", 17: "3"}
	for _, u := range users {
		po := func(tag string) string { return label("purchase_orders", tag) }
		in, out := split(pur[u], po)
		present(u, "finance purchases", get(u, "/api/v2/finance/purchases"), in, out)
		if !finAccess[u] {
			continue // no finance:access
		}
		inv := func(tag string) string { return "INV-R184-" + tag }
		in, out = split(fin[u], inv)
		present(u, "finance invoices", get(u, "/api/v2/finance/invoices"), in, out)
		present(u, "AI list_invoices", get(u, toolPath+"?tool=list_invoices"), in, out)
		je := func(tag string) string { return "JE-R184-" + tag }
		if in, out = split(fin[u], je); !hasLedger[u] {
			in, out = nil, append(in, out...)
		}
		if hasLedger[u] && orgWide(u) {
			in = append(in, "JE-R184-MANUAL")
		} else {
			out = append(out, "JE-R184-MANUAL")
		}
		present(u, "finance ledger", get(u, "/api/v2/finance/ledger?limit=120"), in, out)
		costs, claims := 0, len(fin[u])
		for _, tag := range fin[u] {
			costs += 1000 << slices.Index(all, tag)
		}
		if orgWide(u) {
			claims++
		}
		q := cmp.Or(quotes[u], "0")
		httpIn := []string{fmt.Sprintf(`"costs_total_satang":"%d"`, costs), `"open_quotes_count":"` + q + `"`,
			fmt.Sprintf(`"pending_claims_count":"%d"`, claims)}
		aiIn := []string{fmt.Sprintf(`"costs_total_baht":"%d.%02d"`, costs/100, costs%100), `"open_quotes_count":"` + q + `"`,
			fmt.Sprintf(`"pending_claims_count":"%d"`, claims)}
		httpOut, aiOut := []string(nil), []string(nil)
		if orgWide(u) {
			httpIn, aiIn = append(httpIn, `"cash_baht":"850000.00"`), append(aiIn, `"cash_baht":"850,000.00"`)
		} else {
			httpOut, aiOut = []string{"85000000", "850000.00"}, []string{"850,000.00"}
		}
		present(u, "finance overview", get(u, "/api/v2/finance/overview"), httpIn, httpOut)
		present(u, "AI get_finance_overview", get(u, toolPath+"?tool=get_finance_overview"), aiIn, aiOut)
		branches := get(u, "/api/v2/finance/receivables/branches")
		switch {
		case slices.Contains(fin[u], "B0"):
			present(u, "receivables by branch", branches, []string{`"00000"`, `"00001"`}, nil)
		case slices.Contains(fin[u], "B1"):
			present(u, "receivables by branch", branches, []string{`"00001"`}, []string{`"00000"`})
		default:
			present(u, "receivables by branch", branches, nil, []string{`"00000"`, `"00001"`})
		}
	}
	// Stock lots carry no branch: the AI lists them only from warehouses the asker's warehouse list shows. A reader
	// bound to 00001 never sees the no-branch warehouse (owner answer of 2026-12-11 on item 266, reading B).
	lots := toolPath + "?tool=list_inventory_products"
	present(125, "AI list_inventory_products", get(125, lots), []string{"LOT-R184-B1"}, []string{"LOT-R184-B0", "LOT-R184-ORG"})
	present(122, "AI list_inventory_products", get(122, lots), []string{"LOT-R184-B0", "LOT-R184-B1", "LOT-R184-ORG"}, nil)

	// C-5 (owner answer 2026-12-11): a row a bound user creates carries a branch, so that user still reads it. A
	// source document's branch wins; with none, a user bound to one site gets that site, and a user bound to several
	// sites with none chosen is refused (22023) until they choose; converting a sale still works for them.
	if _, err := db.Exec(ctx, fmt.Sprintf(`begin;
set local session_replication_role=replica;
update public.org_settings set lock_date=current_date-1 where org_id='%[1]s';
insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values
  ('%[1]s','1130','R184 receivables','R184 receivables','asset'),('%[1]s','4100','R184 revenue','R184 revenue','income');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
  values ('%[1]s','%[2]s',extract(year from now() at time zone 'Asia/Bangkok'),'%[3]s',0);
update public.purchase_orders set status='received' where id='%[4]s';
insert into public.purchase_order_items(id,org_id,purchase_order_id,description,quantity,unit_cost_satang,received_quantity)
  values ('%[6]s','%[1]s','%[4]s','R184 item',10,100,10);
insert into public.stock_documents(id,org_id,kind,number,document_date,purchase_order_id) values ('%[7]s','%[1]s','receipt','R184-GRN',current_date,'%[4]s');
insert into public.stock_document_lines(org_id,document_id,source_line_id,description,unit,quantity) values ('%[1]s','%[7]s','%[6]s','R184 item','unit',10);
update public.quotes set status='accepted',total_satang=50000 where id='%[5]s';
insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang,amount_satang) values ('%[1]s','%[5]s','R184 quoted',1,50000,50000);
update public.invoices set issued_snapshot_id=gen_random_uuid() where id='%[8]s';
commit;`, id(1), id(12), id(10), id(90), id(60), id(91), id(92), id(30))); err != nil {
		t.Fatal(err)
	}
	run := func(user int, query string, args ...any) (string, error) {
		t.Helper()
		tx := begin(user)
		defer tx.Rollback(ctx)
		var v string
		if err := tx.QueryRow(ctx, query, append([]any{id(1)}, args...)...).Scan(&v); err != nil {
			return "", err
		}
		return v, tx.Commit(ctx)
	}
	mustRun := func(user int, query string, args ...any) string {
		t.Helper()
		v, err := run(user, query, args...)
		if err != nil {
			t.Fatalf("%s: %s: %v", names[user], query, err)
		}
		return v
	}
	const (
		journal = `select public.post_draft_journal($1,current_date-1,$2,'[{"accountCode":"1130","debitSatang":"500","creditSatang":"0"},{"accountCode":"4100","debitSatang":"0","creditSatang":"500"}]')::text`
		claim   = `select public.submit_customer_payment_claim($1,$2,300,'[]',$3,gen_random_uuid())::text`
		expense = `select public.create_expense_claim($1,$2)::text`
	)
	// One site: accountant 12 (00001) posts a journal, a payment claim, an expense claim (approved by owner 10, who is
	// organisation-wide: the cost keeps the claim's branch) and an OCR bill.
	mustRun(12, journal, "R184-STAMP-JE")
	mustRun(12, claim, id(20), "R184-STAMP-CLAIM")
	claimID := mustRun(12, expense, "R184-STAMP-EXP")
	mustRun(12, `insert into public.expense_lines(org_id,claim_id,spent_on,description,amount_satang) values ($1,$2,current_date,'R184 taxi',700) returning id::text`, claimID)
	// The accountant role has no expenses:edit, so it cannot submit; the claim is marked submitted directly.
	if _, err := db.Exec(ctx, "update public.expense_claims set status='submitted',submitted_at=now() where id=$1", claimID); err != nil {
		t.Fatal(err)
	}
	// pending_expense_claims (the demo tile) follows the same branch scope: a submitted 00000 claim stays out of 12's figure.
	b0Claim := mustRun(10, expense, "R184-B0-EXP")
	for _, q := range []string{
		`insert into public.expense_lines(org_id,claim_id,spent_on,description,amount_satang) select org_id,id,current_date,'R184 B0 taxi',300 from public.expense_claims where id=$1`,
		`update public.expense_claims set status='submitted',submitted_at=now(),number='EXP-00000-2026-9184' where id=$1`, // branch_code is generated from number,
	} {
		if _, err := db.Exec(ctx, q, b0Claim); err != nil {
			t.Fatal(err)
		}
	}
	for u, want := range map[int][]string{12: {`"pending_expense_claims_count":"1"`, `"pending_expense_claims_satang":"700"`},
		10: {`"pending_expense_claims_count":"2"`, `"pending_expense_claims_satang":"1000"`}} {
		present(u, "finance overview pending expense claims", get(u, "/api/v2/finance/overview"), want, nil)
	}
	mustRun(10, `select 'ok' from public.transition_expense_claim($1,$2,'approved')`, claimID)
	draft := mustRun(12, `select id::text from public.propose_agent_approval($1,'draft','propose_ocr_draft','OCR Draft Bill: R184',
		jsonb_build_object('version',1,'draftKind','bill','fields',jsonb_build_object('vendor','R184 OCR vendor','issueDate',current_date,
		'currency','THB','subtotalSatang',1000,'vatSatang',70,'totalSatang',1070),'bill',jsonb_build_object('category','other','notes','R184'),
		'journal',jsonb_build_object('memo','R184 OCR vendor','lines','[]'::jsonb)),0)`)
	mustRun(12, `select 'ok' from public.confirm_agent_ocr_draft($1,$2::uuid)`, draft)
	// Source document: owner 17 (bound to 00001, organisation-wide) bills purchase order 90 of branch 00000.
	mustRun(17, `select 'ok' from public.bill_purchase_order($1,$2,jsonb_build_object('vendor_reference','R184-BILL','bill_date',current_date,
		'input_vat_rate',0,'input_vat_satang',0,'vendor_total_satang',1000))`, id(90))
	var stamps string
	if err := db.QueryRow(ctx, `select concat_ws(',',
		(select coalesce(home_branch,'-') from public.journal_entries where org_id=$1 and memo='R184-STAMP-JE'),
		(select coalesce(home_branch,'-') from public.payment_claims where org_id=$1 and reference='R184-STAMP-CLAIM'),
		(select coalesce(branch_code,'-') from public.expense_claims where org_id=$1 and title='R184-STAMP-EXP'),
		(select coalesce(home_branch,'-') from public.costs where org_id=$1 and expense_claim_id is not null),
		(select coalesce(home_branch,'-') from public.costs where org_id=$1 and vendor='R184 OCR vendor'),
		(select coalesce(home_branch,'-') from public.costs where org_id=$1 and purchase_order_id=$2))`, id(1), id(90)).Scan(&stamps); err != nil {
		t.Fatal(err)
	}
	if want := "00001,00001,00001,00001,00001,00000"; stamps != want {
		t.Errorf("stamped branches (journal, claim, expense claim, expense cost, OCR cost, PO bill cost) = %s, want %s", stamps, want)
	}
	// 12 reads its own rows back: costs B1 2000 + expense 700 + OCR 1070; claims B1 + its new one.
	present(12, "finance ledger after create", get(12, "/api/v2/finance/ledger?limit=120"), []string{"R184-STAMP-JE"}, nil)
	present(12, "finance overview after create", get(12, "/api/v2/finance/overview"),
		[]string{`"costs_total_satang":"3770"`, `"pending_claims_count":"2"`}, nil)
	present(12, "AI get_finance_overview after create", get(12, toolPath+"?tool=get_finance_overview"),
		[]string{`"costs_total_baht":"37.70"`, `"pending_claims_count":"2"`}, nil)
	if got := signedRows(12, "select title from public.expense_claims where org_id=$1 and title like 'R184-STAMP%'"); !slices.Equal(got, []string{"R184-STAMP-EXP"}) {
		t.Errorf("accountant@00001 expense claims = %v", got)
	}

	// Several sites, none chosen: 127 is refused where no source document names a branch.
	for _, c := range []struct {
		what, query string
		args        []any
	}{
		{"journal", journal, []any{"R184-MULTI-JE"}},
		{"payment claim", claim, []any{id(20), "R184-MULTI-CLAIM"}},
		{"expense claim", expense, []any{"R184-MULTI-EXP"}},
	} {
		var pgErr *pgconn.PgError
		if _, err := run(127, c.query, c.args...); !errors.As(err, &pgErr) || pgErr.Code != "22023" {
			t.Errorf("accountant@00000+00001 with no site chosen: %s err = %v, want 22023", c.what, err)
		}
	}
	// With a source document 127 is not refused: a claim for the 00000 invoice takes 00000, and 127 reads it back.
	mustRun(127, `select public.submit_customer_payment_claim($1,$2,300,jsonb_build_array(jsonb_build_object('invoice_id',$3::uuid,'amount_satang',300)),
		'R184-MULTI-SRC',gen_random_uuid())::text`, id(20), id(30))
	if got := signedRows(127, "select coalesce(home_branch,'-') from public.payment_claims where org_id=$1 and reference='R184-MULTI-SRC'"); !slices.Equal(got, []string{"00000"}) {
		t.Errorf("accountant@00000+00001 claim for a 00000 invoice: branch = %v, want [00000]", got)
	}
	// Only owners and admins convert quotes; one bound to several sites with no choice still converts.
	if _, err := run(128, `select public.erp_convert_sale($1,'quote',$2,'invoice')::text`, id(60)); err != nil {
		t.Errorf("owner@00000+00001 with no site chosen: convert quote: %v", err)
	}
	// After choosing 00000 the expense claim is stamped with it.
	mustRun(127, `select 'ok' from public.select_operating_site($1,'00000',true)`)
	chosen := mustRun(127, expense, "R184-MULTI-EXP")
	if got := signedRows(10, "select coalesce(branch_code,'-') from public.expense_claims where org_id=$1 and id='"+chosen+"'"); !slices.Equal(got, []string{"00000"}) {
		t.Errorf("expense claim after choosing 00000: branch = %v", got)
	}

	// A year-end closing sums every branch's profit and loss, so it stays organisation-wide even when accountant@00001
	// posts it: 12 must not read branch 00000's revenue through it.
	if _, err := db.Exec(ctx, fmt.Sprintf(`begin;
set local session_replication_role=replica;
insert into public.journal_entries(org_id,id,entry_date,memo,created_by,home_branch)
  values ('%[1]s','%[2]s',(date_trunc('month',current_date)-interval '1 day')::date,'JE-R184-PRECLOSE-B0','%[3]s','00000');
insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
  values ('%[1]s','%[2]s',1,'1130',90000,0),('%[1]s','%[2]s',2,'4100',0,90000);
commit;`, id(1), id(115), id(10))); err != nil {
		t.Fatal(err)
	}
	mustRun(12, `select public.post_year_end_closing($1,(date_trunc('month',current_date)-interval '1 day')::date)::text`)
	if got := signedRows(10, "select coalesce(home_branch,'-') from public.journal_entries where org_id=$1 and closing_year_end is not null"); !slices.Equal(got, []string{"-"}) {
		t.Errorf("year-end closing posted by accountant@00001: branch = %v, want [-]", got)
	}
	if got := signedRows(12, "select memo from public.journal_entries where org_id=$1 and closing_year_end is not null"); len(got) != 0 {
		t.Errorf("accountant@00001 reads the organisation-wide year-end closing: %v", got)
	}
}
