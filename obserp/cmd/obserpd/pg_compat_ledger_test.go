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

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

func TestPGCompatFinanceLedgerProjection(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	ctx := t.Context()

	rec := &recordingStore{selectRows: []erpwire.Row{
		{
			"id": "e1", "org_id": actor.OrgID(), "entry_date": "2026-12-02", "memo": "Sales INV-1",
			"journal_lines": []any{
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("3"), "account_code": "4100", "debit_satang": json.Number("0"), "credit_satang": json.Number("10000"), "gl_account": []any{
					map[string]any{"org_id": "other-org", "code": "4100", "name_th": "ชื่อผิดต่างบริษัท", "kind": "income"},
					map[string]any{"org_id": actor.OrgID(), "code": "4100", "name_th": "รายได้จากการขาย", "kind": "income"},
				}},
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("1"), "account_code": "1130", "debit_satang": json.Number("10700"), "credit_satang": json.Number("0"), "gl_account": []any{
					map[string]any{"org_id": actor.OrgID(), "code": "1130", "name_th": "ลูกหนี้การค้า", "kind": "asset"},
				}},
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("2"), "account_code": "2130", "debit_satang": json.Number("0"), "credit_satang": json.Number("700"), "gl_account": []any{
					map[string]any{"org_id": actor.OrgID(), "code": "2130", "name_th": "ภาษีขาย", "kind": "liability"},
				}},
			},
		},
		{
			"id": "e2", "org_id": actor.OrgID(), "entry_date": "2026-12-01", "memo": "Expense claim EXP-1",
			"journal_lines": []any{
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("1"), "account_code": "6100", "debit_satang": json.Number("25000"), "credit_satang": json.Number("0"), "gl_account": []any{
					map[string]any{"org_id": actor.OrgID(), "code": "6100", "name_th": "ค่าใช้จ่ายในการดำเนินงาน", "kind": "expense"},
				}},
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("2"), "account_code": "2180", "debit_satang": json.Number("0"), "credit_satang": json.Number("25000"), "gl_account": []any{
					map[string]any{"org_id": actor.OrgID(), "code": "2180", "name_th": "ค่าใช้จ่ายค้างจ่าย", "kind": "liability"},
				}},
			},
		},
		{
			"id": "e3", "org_id": actor.OrgID(), "entry_date": "2026-11-30", "memo": "Vendor payment WHT",
			"journal_lines": []any{
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("1"), "account_code": "2110", "debit_satang": json.Number("10000"), "credit_satang": json.Number("0"), "gl_account": []any{
					map[string]any{"org_id": actor.OrgID(), "code": "2110", "name_th": "เจ้าหนี้การค้า", "kind": "liability"},
				}},
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("2"), "account_code": "2140", "debit_satang": json.Number("0"), "credit_satang": json.Number("300"), "gl_account": []any{
					map[string]any{"org_id": actor.OrgID(), "code": "2140", "name_th": "ภาษีหัก ณ ที่จ่ายค้างจ่าย", "kind": "liability"},
				}},
				map[string]any{"org_id": actor.OrgID(), "line_no": json.Number("3"), "account_code": "1120", "debit_satang": json.Number("0"), "credit_satang": json.Number("9700"), "gl_account": []any{
					map[string]any{"org_id": actor.OrgID(), "code": "1120", "name_th": "เงินฝากธนาคาร", "kind": "asset"},
				}},
			},
		},
	}}

	var sel erpwire.Selection
	err := newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		sel, qErr = tx.Select(ctx, erpwire.Select{
			Table:   "finance_ledger",
			Columns: compatTableRegistry["finance_ledger"].orderedLogical,
			Where: []erpwire.Predicate{
				{Column: "doc_no", Op: erpwire.ILike, Value: "%INV%"},
				{Column: "doc_no", Op: erpwire.Equal, Value: "e1"},
			},
			Order: []erpwire.Order{{Column: "posted_at", Descending: true}, {Column: "id"}},
		})
		return qErr
	})
	if err != nil {
		t.Fatalf("finance_ledger select failed: %v", err)
	}
	if !slices.Equal(rec.lastSelect.Columns, []string{"id", "org_id", "entry_date", "memo"}) {
		t.Fatalf("pg Columns = %v", rec.lastSelect.Columns)
	}
	wantWhere := []erpwire.Predicate{
		{Column: "memo", Op: erpwire.ILike, Value: "%INV%"},
		{Column: "id", Op: erpwire.Equal, Value: "e1"},
	}
	if len(rec.lastSelect.Where) != len(wantWhere) || rec.lastSelect.Where[0] != wantWhere[0] || rec.lastSelect.Where[1] != wantWhere[1] {
		t.Fatalf("pg Where = %+v, want %+v", rec.lastSelect.Where, wantWhere)
	}
	if len(rec.lastSelect.Relations) != 1 || rec.lastSelect.Relations[0].Table != "journal_lines" ||
		!slices.Contains(rec.lastSelect.Relations[0].Columns, "org_id") ||
		len(rec.lastSelect.Relations[0].Relations) != 1 || rec.lastSelect.Relations[0].Relations[0].Table != "gl_accounts" ||
		!rec.lastSelect.Relations[0].Relations[0].Many || !slices.Contains(rec.lastSelect.Relations[0].Relations[0].Columns, "org_id") {
		t.Fatalf("pg Relations = %+v", rec.lastSelect.Relations)
	}

	wantRows := []struct {
		acct     string
		subtotal int64
		vat      int64
		wht      int64
		total    int64
		net      int64
	}{
		{"1130/2130/4100 รายได้จากการขาย", 10000, 700, 0, 10700, 10700},
		{"6100/2180 ค่าใช้จ่ายในการดำเนินงาน", 25000, 0, 0, 25000, 25000},
		{"2110/2140/1120 เจ้าหนี้การค้า", 10000, 0, 300, 10000, 9700},
	}
	if len(sel.Rows) != len(wantRows) {
		t.Fatalf("got %d rows, want %d", len(sel.Rows), len(wantRows))
	}
	for i, want := range wantRows {
		row := sel.Rows[i]
		if row["account_code"] != want.acct {
			t.Fatalf("row %d account_code = %q, want %q", i, row["account_code"], want.acct)
		}
		if int64Value(row["subtotal_satang"]) != want.subtotal ||
			int64Value(row["vat_satang"]) != want.vat ||
			int64Value(row["wht_satang"]) != want.wht ||
			int64Value(row["total_satang"]) != want.total ||
			int64Value(row["net_satang"]) != want.net {
			t.Fatalf("row %d totals = %+v, want %+v", i, row, want)
		}
	}
}

func TestFinanceLedgerJoinsJournalLinesAndGLAccountsPostgres(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)

	id := func(n int) string { return fmt.Sprintf("d0700000-0000-4000-8000-%012d", n) }
	orgA, orgB := id(1), id(2)
	ownerA, accountantA, hrA := id(10), id(11), id(12)
	entry1, entry2, entry3, entry4 := id(101), id(102), id(103), id(104)

	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{
			sql:  `insert into public.organizations(id, name, slug) values ($1::uuid, 'Ledger Org A', 'ledger-org-a'), ($2::uuid, 'Ledger Org B', 'ledger-org-b')`,
			args: []any{orgA, orgB},
		},
		{
			sql:  `insert into auth.users(id, email, email_confirmed_at, encrypted_password) values ($1::uuid, 'ledger-owner@synthetic.invalid', now(), $4), ($2::uuid, 'ledger-acct@synthetic.invalid', now(), $4), ($3::uuid, 'ledger-hr@synthetic.invalid', now(), $4)`,
			args: []any{ownerA, accountantA, hrA, hash},
		},
		{
			sql:  `insert into public.memberships(org_id, user_id, role) values ($1::uuid, $3::uuid, 'owner'), ($1::uuid, $4::uuid, 'accountant'), ($1::uuid, $5::uuid, 'member'), ($2::uuid, $3::uuid, 'owner')`,
			args: []any{orgA, orgB, ownerA, accountantA, hrA},
		},
		{
			sql:  `delete from public.user_roles where org_id = $1::uuid and user_id <> $2::uuid`,
			args: []any{orgA, ownerA},
		},
		{
			sql:  `insert into public.user_roles(org_id, user_id, role_key) values ($1::uuid, $2::uuid, 'accountant'), ($1::uuid, $3::uuid, 'hr')`,
			args: []any{orgA, accountantA, hrA},
		},
		{
			sql:  `select set_config('request.jwt.claims', json_build_object('sub', $1::text, 'aal', 'aal2', 'role', 'authenticated')::text, true)`,
			args: []any{ownerA},
		},
		{
			sql:  `select public.install_thai_sme_chart($1::uuid)`,
			args: []any{orgA},
		},
		{
			sql:  `select public.install_thai_sme_chart($1::uuid)`,
			args: []any{orgB},
		},
		{
			sql:  `insert into public.gl_accounts(org_id, code, name_th, name_en, kind) values ($1::uuid, '4110', 'รายได้ผู้ป่วยนอก กิจการเอ', 'OPD Revenue Org A', 'income'), ($2::uuid, '4110', 'รายได้คลินิก กิจการบี', 'Clinic Revenue Org B', 'income')`,
			args: []any{orgA, orgB},
		},
		{
			sql:  `insert into public.journal_entries(id, org_id, entry_date, memo, created_by) values ($1::uuid, $2::uuid, '2026-12-03', 'OPD visit 4110', $3::uuid), ($4::uuid, $2::uuid, '2026-12-02', 'Issued sales invoice INV-2026-001', $3::uuid), ($5::uuid, $2::uuid, '2026-12-01', 'Approved expense claim EXP-2026-009', $3::uuid), ($6::uuid, $7::uuid, '2026-12-03', 'Clinic visit B', $3::uuid)`,
			args: []any{entry4, orgA, ownerA, entry1, entry2, entry3, orgB},
		},
		{
			sql:  `insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang) values ($1::uuid, $2::uuid, 1, '1110', 40000, 0), ($1::uuid, $2::uuid, 2, '4110', 0, 40000), ($1::uuid, $3::uuid, 1, '1130', 107000, 0), ($1::uuid, $3::uuid, 2, '2130', 0, 7000), ($1::uuid, $3::uuid, 3, '4100', 0, 100000), ($1::uuid, $4::uuid, 1, '6100', 50000, 0), ($1::uuid, $4::uuid, 2, '2180', 0, 50000), ($5::uuid, $6::uuid, 1, '1110', 999900, 0), ($5::uuid, $6::uuid, 2, '4110', 0, 999900)`,
			args: []any{orgA, entry4, entry1, entry2, orgB, entry3},
		},
	} {
		if _, err := tx.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("%s: %v", stmt.sql, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(61)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	login := func(email string) *http.Cookie {
		res := doSameOriginReq(t, server.Client(), http.MethodPost, server.URL, "/api/auth/login", map[string]string{
			"email": email, "password": password,
		}, nil)
		readAllClose(t, res)
		c := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || c == nil {
			t.Fatalf("login %s failed: %d", email, res.StatusCode)
		}
		return c
	}
	ownerCookie := login("ledger-owner@synthetic.invalid")
	acctCookie := login("ledger-acct@synthetic.invalid")
	hrCookie := login("ledger-hr@synthetic.invalid")

	getLedger := func(cookie *http.Cookie, activeOrg, path string, wantStatus int) []byte {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		req.AddCookie(&http.Cookie{Name: "active_org", Value: activeOrg})
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw := readAllClose(t, res)
		if res.StatusCode != wantStatus {
			t.Fatalf("GET %s (org=%s) = %d, want %d: %s", path, activeOrg, res.StatusCode, wantStatus, raw)
		}
		return raw
	}

	var listResp struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(getLedger(acctCookie, orgA, "/api/v2/finance/ledger?limit=120", http.StatusOK), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 3 || len(listResp.Items) != 3 {
		t.Fatalf("got total=%d len=%d, want 3: %+v", listResp.Total, len(listResp.Items), listResp.Items)
	}

	row4, row0, row1 := listResp.Items[0], listResp.Items[1], listResp.Items[2]
	if row4["id"] != entry4 || row4["account_code"] != "1110/4110 รายได้ผู้ป่วยนอก กิจการเอ" {
		t.Fatalf("row4 = %+v", row4)
	}
	if row0["id"] != entry1 || row0["account_code"] != "1130/2130/4100 รายได้จากการขาย" {
		t.Fatalf("row0 = %+v", row0)
	}
	if int64ValueFromAny(row0["subtotal_satang"]) != 100000 ||
		int64ValueFromAny(row0["vat_satang"]) != 7000 ||
		int64ValueFromAny(row0["wht_satang"]) != 0 ||
		int64ValueFromAny(row0["total_satang"]) != 107000 ||
		int64ValueFromAny(row0["net_satang"]) != 107000 ||
		row0["subtotal_baht"] != "1000.00" ||
		row0["vat_baht"] != "70.00" ||
		row0["net_baht"] != "1070.00" {
		t.Fatalf("row0 totals = %+v", row0)
	}
	if row1["id"] != entry2 || row1["account_code"] != "6100/2180 ค่าใช้จ่ายในการดำเนินงาน" {
		t.Fatalf("row1 = %+v", row1)
	}
	if int64ValueFromAny(row1["subtotal_satang"]) != 50000 ||
		int64ValueFromAny(row1["vat_satang"]) != 0 ||
		int64ValueFromAny(row1["net_satang"]) != 50000 ||
		row1["subtotal_baht"] != "500.00" ||
		row1["net_baht"] != "500.00" {
		t.Fatalf("row1 totals = %+v", row1)
	}

	// Same user belonging to both orgs sees each org's own 4110 account name, never the other org's.
	var ownerOrgA, ownerOrgB struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(getLedger(ownerCookie, orgA, "/api/v2/finance/ledger?limit=120", http.StatusOK), &ownerOrgA); err != nil {
		t.Fatal(err)
	}
	if ownerOrgA.Total != 3 || ownerOrgA.Items[0]["account_code"] != "1110/4110 รายได้ผู้ป่วยนอก กิจการเอ" {
		t.Fatalf("ownerOrgA = %+v", ownerOrgA.Items)
	}
	for _, item := range ownerOrgA.Items {
		if strings.Contains(stringValue(item["account_code"]), "กิจการบี") {
			t.Fatalf("ownerOrgA leaked orgB account name: %+v", item)
		}
	}
	if err := json.Unmarshal(getLedger(ownerCookie, orgB, "/api/v2/finance/ledger?limit=120", http.StatusOK), &ownerOrgB); err != nil {
		t.Fatal(err)
	}
	if ownerOrgB.Total != 1 || len(ownerOrgB.Items) != 1 ||
		ownerOrgB.Items[0]["id"] != entry3 ||
		ownerOrgB.Items[0]["account_code"] != "1110/4110 รายได้คลินิก กิจการบี" ||
		strings.Contains(stringValue(ownerOrgB.Items[0]["account_code"]), "กิจการเอ") {
		t.Fatalf("ownerOrgB = %+v", ownerOrgB.Items)
	}

	var searchResp struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(getLedger(acctCookie, orgA, "/api/v2/finance/ledger?q=EXP-2026", http.StatusOK), &searchResp); err != nil {
		t.Fatal(err)
	}
	if searchResp.Total != 1 || len(searchResp.Items) != 1 || searchResp.Items[0]["id"] != entry2 ||
		!strings.Contains(stringValue(searchResp.Items[0]["description"]), "EXP-2026-009") {
		t.Fatalf("searchResp = %+v", searchResp)
	}

	// Non-finance staff sees 403 over HTTP and zero journal rows/lines under store & SQL RLS.
	getLedger(hrCookie, orgA, "/api/v2/finance/ledger?limit=120", http.StatusForbidden)
	hrReq, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v2/finance/ledger", nil)
	if err != nil {
		t.Fatal(err)
	}
	canonicalHost, ok := rt.server.CanonicalHost(hrReq.URL.Host)
	if !ok {
		t.Fatalf("canonical host for %q refused", hrReq.URL.Host)
	}
	hrTokens, err := rt.vault.Open(hrCookie.Value, canonicalHost, time.Now())
	if err != nil {
		t.Fatalf("open hr vault cookie: %v", err)
	}
	hrReq.Header.Set("Authorization", "Bearer "+hrTokens.AccessToken)
	hrReq.AddCookie(&http.Cookie{Name: "active_org", Value: orgA})
	hrCtx, hrActor, err := rt.actorResolver(hrReq)
	if err != nil {
		t.Fatalf("resolve hr actor: %v", err)
	}
	if err := rt.erpStore.Read(hrCtx, hrActor, func(tx erpwire.ReadTx) error {
		for _, selReq := range []erpwire.Select{
			{Table: "finance_ledger", Columns: compatTableRegistry["finance_ledger"].orderedLogical, Limit: 50},
			{Table: "journal_lines", Columns: []string{"entry_id", "line_no", "account_code", "debit_satang", "credit_satang"}, Limit: 50},
		} {
			got, sErr := tx.Select(hrCtx, selReq)
			if sErr != nil {
				return sErr
			}
			if len(got.Rows) != 0 {
				t.Fatalf("non-finance %s returned %d rows: %+v", selReq.Table, len(got.Rows), got.Rows)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("non-finance store read: %v", err)
	}
	rlsTx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rlsTx.Rollback(ctx) }()
	if _, err := rlsTx.Exec(ctx, `set local role authenticated`); err != nil {
		t.Fatal(err)
	}
	if _, err := rlsTx.Exec(ctx, `select set_config('request.jwt.claims', json_build_object('sub', $1::text, 'aal', 'aal2', 'role', 'authenticated')::text, true)`, hrA); err != nil {
		t.Fatal(err)
	}
	var entryCount, lineCount int
	if err := rlsTx.QueryRow(ctx, `select (select count(*) from public.journal_entries), (select count(*) from public.journal_lines)`).Scan(&entryCount, &lineCount); err != nil {
		t.Fatal(err)
	}
	if entryCount != 0 || lineCount != 0 {
		t.Fatalf("non-finance SQL RLS saw entries=%d lines=%d, want 0, 0", entryCount, lineCount)
	}
}

func int64ValueFromAny(v any) int64 {
	if n, ok := v.(float64); ok {
		return int64(n)
	}
	return int64Value(v)
}
