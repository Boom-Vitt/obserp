package finance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestReceivablesByBranchCountsOpenAndOverduePerGrantedBranch(t *testing.T) {
	// 2026-12-04 20:00 UTC is already 5 December in Bangkok.
	now := time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC)
	inv := func(branch, status, due string, net int64) erpwire.Row {
		return erpwire.Row{"branch_code": branch, "status": status, "due_date": due, "net_satang": json.Number(itoa(net))}
	}
	store := &stubFinanceStore{rows: map[string][]erpwire.Row{"invoices": {
		inv("00001", "sent", "2026-12-04", 150000),    // overdue
		inv("00001", "overdue", "2026-11-30", 250001), // overdue
		inv("00001", "sent", "2026-12-05", 100000),    // due today: open, not overdue
		inv("00001", "paid", "2026-11-01", 999999),    // closed
		inv("00001", "draft", "2026-11-01", 999999),   // not issued
		inv("00002", "partially_paid", "", 70000),     // open, no due date
		inv("00009", "sent", "2026-11-01", 123),       // not granted
	}, "org_sites": {{"site_code": "00001"}, {"site_code": "00002"}, {"site_code": "00009"}}}}
	grant := erpwire.RoleGrant{RoleKey: "accountant", Permissions: []string{"finance:access"}, SiteCodes: []string{"00001", "00002"}}
	summary := func(selected string) (int, []byte) {
		actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{
			UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true,
		}, erpwire.Membership{
			UserID: "11111111-1111-4111-8111-111111111111", OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Accountant,
			Permissions: grant.Permissions, RoleGrants: []erpwire.RoleGrant{grant}, OperatingSite: selected,
		}, false, now)
		if err != nil {
			t.Fatal(err)
		}
		h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/receivables/branches", nil))
		return rec.Code, rec.Body.Bytes()
	}
	code, body := summary("")
	var out struct {
		AsOf     string `json:"as_of"`
		Branches []struct {
			Code          string `json:"site_code"`
			OpenCount     int    `json:"open_count"`
			OpenSatang    int64  `json:"open_satang"`
			OverdueCount  int    `json:"overdue_count"`
			OverdueSatang int64  `json:"overdue_satang"`
		} `json:"branches"`
	}
	if code != 200 || json.Unmarshal(body, &out) != nil {
		t.Fatalf("status %d %s", code, body)
	}
	if out.AsOf != "2026-12-05" || len(out.Branches) != 2 ||
		out.Branches[0].Code != "00001" || out.Branches[0].OpenCount != 3 || out.Branches[0].OpenSatang != 500001 ||
		out.Branches[0].OverdueCount != 2 || out.Branches[0].OverdueSatang != 400001 ||
		out.Branches[1].Code != "00002" || out.Branches[1].OpenCount != 1 || out.Branches[1].OpenSatang != 70000 || out.Branches[1].OverdueCount != 0 {
		t.Fatalf("summary %+v", out)
	}
	// A selected branch narrows the summary like every other list.
	if code, body = summary("00002"); code != 200 || json.Unmarshal(body, &out) != nil || len(out.Branches) != 1 || out.Branches[0].Code != "00002" {
		t.Fatalf("selected 00002: %d %s", code, body)
	}
	// A bound owner reads the whole organisation's finance: a card per site, its only site not chosen.
	grant = erpwire.RoleGrant{RoleKey: "owner", Permissions: []string{"finance:access"}, SiteCodes: []string{"00001"}}
	if code, body = summary(""); code != 200 || json.Unmarshal(body, &out) != nil || len(out.Branches) != 3 ||
		out.Branches[2].Code != "00009" || out.Branches[2].OpenCount != 1 {
		t.Fatalf("bound owner: %d %s", code, body)
	}

	member := makeFinanceActor(t, now, erpwire.Member)
	denied := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), member, nil }, func() time.Time { return now })
	rec := httptest.NewRecorder()
	denied.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/receivables/branches", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member without finance: %d", rec.Code)
	}
}

func TestReceivablesByBranchUsesOutstandingSatangForPartlyPaidInvoice(t *testing.T) {
	now := time.Date(2026, 12, 5, 4, 0, 0, 0, time.UTC)
	store := &stubFinanceStore{rows: map[string][]erpwire.Row{"invoices": {
		{"branch_code": "00000", "status": "paid", "due_date": "2026-12-01", "net_satang": json.Number("9000000"), "outstanding_satang": json.Number("0")},
		{"branch_code": "00000", "status": "partially_paid", "due_date": "2026-12-20", "net_satang": json.Number("8000000"), "outstanding_satang": json.Number("4000000")},
		{"branch_code": "00000", "status": "draft", "due_date": "2026-12-20", "net_satang": json.Number("4000000"), "outstanding_satang": json.Number("4000000")},
	}}}
	grant := erpwire.RoleGrant{RoleKey: "accountant", Permissions: []string{"finance:access"}, SiteCodes: []string{"00000"}}
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{
		UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true,
	}, erpwire.Membership{
		UserID: "11111111-1111-4111-8111-111111111111", OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Accountant,
		Permissions: grant.Permissions, RoleGrants: []erpwire.RoleGrant{grant},
	}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/receivables/branches", nil))
	var out struct {
		Branches []struct {
			Code       string `json:"site_code"`
			OpenCount  int    `json:"open_count"`
			OpenSatang int64  `json:"open_satang"`
		} `json:"branches"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	if len(out.Branches) != 1 || out.Branches[0].OpenCount != 1 || out.Branches[0].OpenSatang != 4000000 {
		t.Fatalf("branches = %+v, want 1 open invoice with 4000000 outstanding satang", out.Branches)
	}
}

type scopedReceivablesStore struct {
	stubFinanceStore
	unpaidSatang int64
	unpaidCount  int
}

func (s *scopedReceivablesStore) ReadRPC(_ context.Context, name string, _ erpwire.Row) (json.RawMessage, error) {
	if name == "assistant_finance_snapshot" {
		return json.RawMessage(`{"unpaid_satang":"` + strconv.FormatInt(s.unpaidSatang, 10) + `","unpaid_invoice_count":"` + strconv.Itoa(s.unpaidCount) + `"}`), nil
	}
	return json.RawMessage(`{"vat_rate_bps":700,"wht_default_bps":300}`), nil
}

func (s *scopedReceivablesStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&scopedReceivablesTx{store: s})
}

type scopedReceivablesTx struct{ store *scopedReceivablesStore }

func (tx *scopedReceivablesTx) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	return (&stubFinanceTx{store: &tx.store.stubFinanceStore}).Select(ctx, q)
}

func (tx *scopedReceivablesTx) ReadRPC(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	return tx.store.ReadRPC(ctx, name, args)
}

func TestReceivablesByBranchUnbranchedRowMatchesOverviewAndRespectsScope(t *testing.T) {
	// 2026-12-07 04:00 UTC is 2026-12-07 11:00 ICT.
	now := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	store := &scopedReceivablesStore{
		stubFinanceStore: stubFinanceStore{rows: map[string][]erpwire.Row{"invoices": {
			{"branch_code": "00000", "status": "partially_paid", "due_date": "2026-12-20", "net_satang": json.Number("8000000"), "outstanding_satang": json.Number("4000000")},
			{"branch_code": "00000", "status": "sent", "due_date": "2026-12-01", "net_satang": json.Number("1200000"), "outstanding_satang": json.Number("0")},
			{"branch_code": "00001", "status": "sent", "due_date": "2026-12-25", "net_satang": json.Number("2000000"), "outstanding_satang": json.Number("2000000")},
			{"branch_code": nil, "status": "sent", "due_date": "2026-12-01", "net_satang": json.Number("1550000"), "outstanding_satang": json.Number("1550000")},
			{"branch_code": "", "status": "partially_paid", "due_date": "2026-12-20", "net_satang": json.Number("3000000"), "outstanding_satang": json.Number("1000000")},
			{"branch_code": nil, "status": "paid", "due_date": "2026-12-01", "net_satang": json.Number("9000000"), "outstanding_satang": json.Number("0")},
			{"branch_code": nil, "status": "draft", "due_date": "2026-12-01", "net_satang": json.Number("5000000"), "outstanding_satang": json.Number("5000000")},
			{"branch_code": nil, "operating_site_code": "00009", "status": "sent", "due_date": "2026-12-01", "net_satang": json.Number("777000"), "outstanding_satang": json.Number("777000")},
			{"branch_code": "00009", "status": "sent", "due_date": "2026-12-01", "net_satang": json.Number("888000"), "outstanding_satang": json.Number("888000")},
		}}},
		unpaidSatang: 4000000 + 2000000 + 2550000,
		unpaidCount:  4,
	}

	grant := erpwire.RoleGrant{RoleKey: "accountant", Permissions: []string{"finance:access"}, SiteCodes: []string{"00000", "00001"}}
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{
		UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true,
	}, erpwire.Membership{
		UserID: "11111111-1111-4111-8111-111111111111", OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Accountant,
		Permissions: grant.Permissions, RoleGrants: []erpwire.RoleGrant{grant},
	}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })

	brRec := httptest.NewRecorder()
	h.ServeHTTP(brRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/receivables/branches", nil))
	var brOut struct {
		Branches []struct {
			Code          string `json:"site_code"`
			Label         string `json:"label"`
			OpenCount     int    `json:"open_count"`
			OpenSatang    int64  `json:"open_satang"`
			OverdueCount  int    `json:"overdue_count"`
			OverdueSatang int64  `json:"overdue_satang"`
		} `json:"branches"`
	}
	if brRec.Code != http.StatusOK || json.Unmarshal(brRec.Body.Bytes(), &brOut) != nil {
		t.Fatalf("branches = %d %s", brRec.Code, brRec.Body.String())
	}
	if len(brOut.Branches) != 3 {
		t.Fatalf("expected 3 rows (00000, 00001, unbranched), got %+v", brOut.Branches)
	}
	if brOut.Branches[0].OpenCount != 1 || brOut.Branches[0].OpenSatang != 4000000 {
		t.Fatalf("00000 row must skip open invoice with 0 outstanding: %+v", brOut.Branches[0])
	}
	unbr := brOut.Branches[2]
	if unbr.Code != "" || unbr.Label != "ไม่ระบุสาขา" || unbr.OpenCount != 2 || unbr.OpenSatang != 2550000 || unbr.OverdueCount != 1 || unbr.OverdueSatang != 1550000 {
		t.Fatalf("unbranched row = %+v", unbr)
	}

	ovRec := httptest.NewRecorder()
	h.ServeHTTP(ovRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/overview", nil))
	var ovOut struct {
		Snapshot struct {
			UnpaidSatang       string `json:"unpaid_satang"`
			UnpaidInvoiceCount string `json:"unpaid_invoice_count"`
		} `json:"snapshot"`
	}
	if ovRec.Code != http.StatusOK || json.Unmarshal(ovRec.Body.Bytes(), &ovOut) != nil {
		t.Fatalf("overview = %d %s", ovRec.Code, ovRec.Body.String())
	}
	wantTotal, err := strconv.ParseInt(ovOut.Snapshot.UnpaidSatang, 10, 64)
	if err != nil {
		t.Fatalf("parse unpaid_satang %q: %v", ovOut.Snapshot.UnpaidSatang, err)
	}
	wantCount, err := strconv.Atoi(ovOut.Snapshot.UnpaidInvoiceCount)
	if err != nil {
		t.Fatalf("parse unpaid_invoice_count %q: %v", ovOut.Snapshot.UnpaidInvoiceCount, err)
	}
	var sumBranches int64
	var sumCount int
	for _, b := range brOut.Branches {
		sumBranches += b.OpenSatang
		sumCount += b.OpenCount
	}
	if sumBranches != wantTotal || sumCount != wantCount {
		t.Fatalf("branches (satang=%d count=%d) != overview (satang=%d count=%d)", sumBranches, sumCount, wantTotal, wantCount)
	}

	// Filtering to a single site omits the unbranched row.
	siteRec := httptest.NewRecorder()
	h.ServeHTTP(siteRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/receivables/branches?site_code=00001", nil))
	if siteRec.Code != http.StatusOK || json.Unmarshal(siteRec.Body.Bytes(), &brOut) != nil || len(brOut.Branches) != 1 || brOut.Branches[0].Code != "00001" {
		t.Fatalf("site-filtered branches = %d %+v", siteRec.Code, brOut.Branches)
	}
}

func itoa(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
