package rpcutil

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/money"
)

func TestWriteErrorDuplicateDocumentNumber(t *testing.T) {
	for _, tc := range []struct {
		state, constraint string
		code              int
		body              string
	}{
		{"23505", "invoices_org_id_number_key", http.StatusConflict, `{"error":"duplicate_document"}`},
		{"23505", "invoices_one_source_quote", http.StatusInternalServerError, `{"error":"internal_error"}`},
		{"23514", "invoices_org_id_number_key", http.StatusInternalServerError, `{"error":"internal_error"}`},
	} {
		rec := httptest.NewRecorder()
		WriteError(rec, fmt.Errorf("write: %w", &erpcore.DatabaseError{State: tc.state, Constraint: tc.constraint}))
		if rec.Code != tc.code || strings.TrimSpace(rec.Body.String()) != tc.body {
			t.Errorf("%s on %s: got %d %s, want %d %s", tc.state, tc.constraint, rec.Code, rec.Body, tc.code, tc.body)
		}
	}
}

func TestParseNonNegativeSatangAndCleanText(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want money.Satang
	}{
		{`0`, 0},
		{`100`, 100},
		{`9007199254740991`, money.MaxSafeSatang},
	} {
		got, err := ParseNonNegativeSatang(json.RawMessage(tc.raw))
		if err != nil || got != tc.want {
			t.Fatalf("ParseNonNegativeSatang(%s) = (%d, %v), want (%d, nil)", tc.raw, got, err, tc.want)
		}
	}

	for _, bad := range []string{
		``,
		`null`,
		`-1`,
		`-100`,
		`+10`,
		`12.34`,
		`10.0`,
		`1e5`,
		`"100"`,
		`true`,
		`{}`,
		`9007199254740992`,
		`9223372036854775808`,
		`999999999999999999999999`,
	} {
		if got, err := ParseNonNegativeSatang(json.RawMessage(bad)); err == nil {
			t.Fatalf("ParseNonNegativeSatang(%s) = %d, expected error", bad, got)
		}
	}

	if s, ok := CleanText("  สวัสดี ERP  ", 20, true); !ok || s != "สวัสดี ERP" {
		t.Fatalf("CleanText Thai failed: (%q, %v)", s, ok)
	}
	if _, ok := CleanText("   ", 20, true); ok {
		t.Fatal("CleanText accepted empty required string")
	}
	if _, ok := CleanText("abc\ndef", 20, true); ok {
		t.Fatal("CleanText accepted control character")
	}
	if _, ok := CleanText(strings.Repeat("ก", 21), 20, true); ok {
		t.Fatal("CleanText accepted oversized rune count")
	}
}

type readOnlyTestStore struct{}

func (readOnlyTestStore) Read(context.Context, erpwire.Actor, func(erpwire.ReadTx) error) error {
	return nil
}

func TestWriteInsertRequiresStoreAndRecordWrite(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	actor, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID: "11111111-1111-4111-8111-111111111111",
			OrgID:  "22222222-2222-4222-8222-222222222222",
			Role:   erpwire.Member,
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/test", bytes.NewBufferString(`{"x":"y"}`))
	WriteInsert(rec, req, readOnlyTestStore{}, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actor, nil
	}, now, "notes", nil, nil, &struct{}{}, func(erpwire.Actor) (erpwire.Row, error) {
		return erpwire.Row{}, nil
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when store lacks Write, got %d", rec.Code)
	}
}

func TestModuleResolverKeepsGrantAndScopeTogether(t *testing.T) {
	now := time.Now()
	user := "11111111-1111-4111-8111-111111111111"
	grants := []string{"vendors:access", "vendors:create", "products:access"}
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL2, FactorStateKnown: true, ExpiresAt: now.Add(time.Hour)}, erpwire.Membership{
		UserID: user, OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Member,
		Permissions: grants, RoleGrants: []erpwire.RoleGrant{
			{RoleKey: "buyer", Permissions: grants[:2], SiteCodes: []string{"DGH9"}, DepartmentCodes: []string{"FIN"}},
			{RoleKey: "warehouse", Permissions: grants[2:], SiteCodes: []string{"PARKSIDE"}, DepartmentCodes: []string{"ER"}},
		},
	}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }
	for _, tc := range []struct {
		module, method, site, department string
		want                             error
	}{
		{"vendors", "GET", "DGH9", "FIN", nil},
		{"vendors", "POST", "DGH9", "FIN", nil},
		{"vendors", "GET", "PARKSIDE", "FIN", erpwire.ErrForbidden},
		{"vendors", "GET", "DGH9", "ER", erpwire.ErrForbidden},
		{"products", "GET", "PARKSIDE", "ER", nil},
		{"products", "POST", "PARKSIDE", "ER", erpwire.ErrForbidden},
	} {
		r := httptest.NewRequest(tc.method, "/?site_code="+tc.site+"&department_code="+tc.department, nil)
		_, _, err := ModuleResolver(resolve, func() time.Time { return now }, tc.module)(r)
		if err != tc.want {
			t.Errorf("%s %s %s/%s: got %v, want %v", tc.method, tc.module, tc.site, tc.department, err, tc.want)
		}
	}
}

func TestRequireActorRejectsStaleOperatingSite(t *testing.T) {
	now := time.Now()
	user := "11111111-1111-4111-8111-111111111111"
	const org = "aaaa2222-2222-4222-8222-222222222222"
	bind := func(saved string) erpwire.Actor {
		t.Helper()
		perms := []string{"vendors:access", "vendors:create"}
		actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL2, FactorStateKnown: true, ExpiresAt: now.Add(time.Hour)}, erpwire.Membership{
			UserID: user, OrgID: org, Role: erpwire.Member, Permissions: perms, OperatingSite: saved,
			RoleGrants: []erpwire.RoleGrant{{RoleKey: "buyer", Permissions: perms, SiteCodes: []string{"EAST", "WEST"}}},
		}, false, now)
		if err != nil {
			t.Fatal(err)
		}
		return actor
	}
	for _, tc := range []struct {
		name, live, query string
		headers, orgs     []string
		want              int
	}{
		{name: "legacy caller", live: "WEST", want: http.StatusOK},
		{name: "current site", live: "WEST", headers: []string{"WEST"}, want: http.StatusOK},
		{name: "current, no selection", headers: []string{"*"}, want: http.StatusOK},
		{name: "switched elsewhere", live: "WEST", headers: []string{"EAST"}, want: http.StatusConflict},
		{name: "switched, explicit old site", live: "WEST", headers: []string{"EAST"}, query: "?site_code=EAST", want: http.StatusConflict},
		{name: "chosen elsewhere", live: "EAST", headers: []string{"*"}, want: http.StatusConflict},
		{name: "cleared or revoked", headers: []string{"EAST"}, want: http.StatusConflict},
		{name: "legacy, other site", live: "WEST", query: "?site_code=EAST", want: http.StatusForbidden},
		{name: "malformed", live: "WEST", headers: []string{"WEST EAST"}, want: http.StatusBadRequest},
		{name: "repeated", live: "WEST", headers: []string{"WEST", "WEST"}, want: http.StatusBadRequest},
		{name: "matching org and site", live: "WEST", orgs: []string{strings.ToUpper(org)}, headers: []string{"WEST"}, want: http.StatusOK},
		{name: "matching site in another org", live: "WEST", orgs: []string{"bbbb2222-2222-4222-8222-222222222222"}, headers: []string{"WEST"}, want: http.StatusConflict},
		{name: "stale org alone", orgs: []string{"bbbb2222-2222-4222-8222-222222222222"}, want: http.StatusConflict},
		{name: "org mismatch outranks scope refusal", live: "WEST", orgs: []string{"bbbb2222-2222-4222-8222-222222222222"}, query: "?site_code=EAST", want: http.StatusConflict},
		{name: "empty org", orgs: []string{""}, want: http.StatusBadRequest},
		{name: "malformed org", orgs: []string{"invalid"}, want: http.StatusBadRequest},
		{name: "comma joined orgs", orgs: []string{org + "," + org}, want: http.StatusBadRequest},
		{name: "repeated org", orgs: []string{org, org}, want: http.StatusBadRequest},
	} {
		actor := bind(tc.live)
		resolve := ModuleResolver(func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now }, "vendors")
		r := httptest.NewRequest(http.MethodPost, "/"+tc.query, nil)
		for _, h := range tc.headers {
			r.Header.Add(OperatingSiteHeader, h)
		}
		for _, org := range tc.orgs {
			r.Header.Add(OperatingOrgHeader, org)
		}
		rec := httptest.NewRecorder()
		if _, _, ok := RequireActor(rec, r, resolve, now, ""); ok != (tc.want == http.StatusOK) || (!ok && rec.Code != tc.want) {
			t.Errorf("%s: ok=%v code=%d body=%s, want %d", tc.name, ok, rec.Code, rec.Body.String(), tc.want)
		}
		if tc.want == http.StatusConflict && !strings.Contains(rec.Body.String(), "operating_site_changed") {
			t.Errorf("%s: body %s", tc.name, rec.Body.String())
		}
	}
	// An authentication failure is never reported as a site change.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set(OperatingSiteHeader, "EAST")
	r.Header.Set(OperatingOrgHeader, "bbbb2222-2222-4222-8222-222222222222")
	rec := httptest.NewRecorder()
	unauth := func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), bind("WEST"), erpwire.ErrUnauthenticated
	}
	if _, _, ok := RequireActor(rec, r, unauth, now, ""); ok || rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
}

// Item 63: an unbound grant reaches every statutory branch, as in bindAccess and the
// database's branch view; a site-bound grant still sees only shared rows and its sites.
func TestBusinessBranchFilterKeepsOrgWideReach(t *testing.T) {
	now := time.Now()
	user := "11111111-1111-4111-8111-111111111111"
	bind := func(grants ...erpwire.RoleGrant) erpwire.Actor {
		t.Helper()
		perms := []string{}
		for _, g := range grants {
			perms = append(perms, g.Permissions...)
		}
		actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL2, FactorStateKnown: true, ExpiresAt: now.Add(time.Hour)}, erpwire.Membership{
			UserID: user, OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Member, Permissions: perms, RoleGrants: grants,
		}, false, now)
		if err != nil {
			t.Fatal(err)
		}
		return actor
	}
	owner := erpwire.RoleGrant{RoleKey: "owner", Permissions: []string{"quotes:access", "products:access"}}
	telesale := erpwire.RoleGrant{RoleKey: "telesale", Permissions: []string{"quotes:access"}, SiteCodes: []string{"00001"}}
	clerk := erpwire.RoleGrant{RoleKey: "member", Permissions: []string{"finance:access"}}
	seller := erpwire.RoleGrant{RoleKey: "sales", Permissions: []string{"quotes:access"}}
	stock := erpwire.RoleGrant{RoleKey: "warehouse", Permissions: []string{"inventory:access"}}
	boundStock := erpwire.RoleGrant{RoleKey: "warehouse", Permissions: []string{"inventory:access"}, SiteCodes: []string{"00001"}}
	for _, tc := range []struct {
		name, table, department, site string
		actor                         erpwire.Actor
		want                          string
	}{
		// Owner answer 2026-12-11, item 266: a branch-bound stock reader never sees a warehouse without a branch.
		{"unbound stock reader sees every warehouse", "warehouses", "", "", bind(stock), "[]"},
		{"unbound stock reader keeps no-branch warehouses under a department filter", "warehouses", "FIN", "", bind(stock), "[[home_branch=<nil>]]"},
		{"bound stock reader sees only its branch's warehouses", "warehouses", "", "", bind(boundStock), "[[home_branch=00001]]"},
		{"bound stock reader sees only its branch's stock rows", "inventory_items", "", "", bind(boundStock), "[[branch_code=00001]]"},
		{"bound stock reader at another site sees no warehouse", "warehouses", "", "00002", bind(boundStock), "[[id=<nil>]]"},
		{"owner sees every branch", "quotes", "", "", bind(owner), "[]"},
		{"owner keeps operating-site rule", "products", "", "", bind(owner), "[[operating_site_code=<nil>]]"},
		{"unbound owner is org-wide for a department filter", "quotes", "FIN", "", bind(owner), "[]"},
		{"unbound non-owner grant cannot answer a department filter", "quotes", "FIN", "", bind(seller), "[[branch_code=<nil>]]"},
		{"bound telesale sees shared and its site", "quotes", "", "", bind(telesale), "[[branch_code=<nil> branch_code=00001]]"},
		{"unbound grant on another module does not widen", "quotes", "", "", bind(clerk, telesale), "[[branch_code=<nil> branch_code=00001]]"},
	} {
		q := erpwire.Select{Table: tc.table}
		restrictBusinessBranches(&q, tc.actor, tc.site, tc.department, now)
		got := "["
		for i, group := range q.Any {
			if i > 0 {
				got += " "
			}
			got += "["
			for j, p := range group {
				if j > 0 {
					got += " "
				}
				got += p.Column + "=" + fmt.Sprint(p.Value)
			}
			got += "]"
		}
		if got += "]"; got != tc.want {
			t.Errorf("%s: Any=%s, want %s", tc.name, got, tc.want)
		}
	}
	// Outside ReadList the operating site narrows, except a site nobody chose for a whole-organisation reader.
	boundOwner := erpwire.RoleGrant{RoleKey: "owner", Permissions: []string{"finance:access", "quotes:access"}, SiteCodes: []string{"00001"}}
	boundClerk := erpwire.RoleGrant{RoleKey: "accountant", Permissions: []string{"finance:access"}, SiteCodes: []string{"00001"}}
	for _, tc := range []struct {
		name, table, wantSite string
		actor                 erpwire.Actor
		wantAny               int
	}{
		{"bound owner reads finance org-wide", "finance_ledger", "", bind(boundOwner), 0},
		{"bound owner's quotes stay at its site", "quotes", "00001", bind(boundOwner), 1},
		{"bound accountant stays at its site", "finance_ledger", "00001", bind(boundClerk), 1},
	} {
		q := erpwire.Select{Table: tc.table}
		if site := RestrictBusinessBranches(&q, tc.actor, "", now); site != tc.wantSite || len(q.Any) != tc.wantAny {
			t.Errorf("%s: site %q Any %v", tc.name, site, q.Any)
		}
	}
}
