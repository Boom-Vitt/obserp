package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// branchDB stands in for the database: grants and the saved choice are reread
// for every request, as erpcore does.
type branchDB struct {
	grants   []erpwire.RoleGrant
	saved    string
	remember bool
	sites    []erpwire.Row
	branches []erpwire.Row
	commands []erpwire.Row
	fail     error
}

func (db *branchDB) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(branchTx{db})
}

func (db *branchDB) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return fn(branchTx{db})
}

type branchTx struct{ db *branchDB }

func (tx branchTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	switch q.Table {
	case "org_sites":
		return erpwire.Selection{Rows: tx.db.sites}, nil
	case "org_branches":
		return erpwire.Selection{Rows: tx.db.branches}, nil
	}
	return erpwire.Selection{}, erpwire.ErrForbidden
}

func (tx branchTx) ReadRPC(_ context.Context, name string, _ erpwire.Row) (json.RawMessage, error) {
	if name != "operating_site_remembered" {
		return nil, erpwire.ErrForbidden
	}
	return json.Marshal(tx.db.remember)
}

func (tx branchTx) Command(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	if tx.db.fail != nil {
		return nil, tx.db.fail
	}
	tx.db.commands = append(tx.db.commands, erpwire.Row{"name": name, "p_org_id": args["p_org_id"], "p_site_code": args["p_site_code"], "p_remember": args["p_remember"]})
	tx.db.saved, _ = args["p_site_code"].(string)
	if remember, ok := args["p_remember"].(bool); ok {
		tx.db.remember = remember
	}
	return json.RawMessage(`null`), nil
}

func (branchTx) Insert(context.Context, erpwire.Insert) ([]erpwire.Row, error) { return nil, nil }
func (branchTx) Update(context.Context, string, erpwire.Row, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}
func (branchTx) Delete(context.Context, string, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

type sqlStateError string

func (e sqlStateError) Error() string    { return "sqlstate " + string(e) }
func (e sqlStateError) SQLState() string { return string(e) }

func TestBranchRoutes(t *testing.T) {
	now := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	const org = "22222222-2222-4222-8222-222222222222"
	site := func(code, parent string) erpwire.Row {
		row := erpwire.Row{"site_code": code, "name": "Site " + code, "parent_site_code": nil}
		if parent != "" {
			row["parent_site_code"] = parent
		}
		return row
	}
	fin := []string{"finance:access"}
	db := &branchDB{sites: []erpwire.Row{site("HQ", ""), site("HQ-1", "HQ"), site("HQ-2", "HQ"), site("OTHER", "")}}
	resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) {
		perms := []string{}
		for _, g := range db.grants {
			perms = append(perms, g.Permissions...)
		}
		a, err := erpwire.BindActor(erpwire.VerifiedIdentity{
			UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true,
		}, erpwire.Membership{
			UserID: "11111111-1111-4111-8111-111111111111", OrgID: org, Role: erpwire.Member,
			Permissions: perms, RoleGrants: db.grants, OperatingSite: db.saved,
		}, false, now)
		return r.Context(), a, err
	}
	h := NewHandler(db, resolve, func() time.Time { return now })
	call := func(method, body string, header ...string) (int, map[string]any) {
		t.Helper()
		path := "/api/v2/workspace/branches"
		if method == http.MethodPut {
			path += "/current"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if len(header) > 0 {
			r.Header.Set(rpcutil.OperatingSiteHeader, header[0])
			for _, org := range header[1:] {
				r.Header.Add(rpcutil.OperatingOrgHeader, org)
			}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	view := func(out map[string]any) string {
		parts := []string{}
		for _, b := range out["branches"].([]any) {
			node := b.(map[string]any)
			entry := node["site_code"].(string)
			if p, _ := node["parent_site_code"].(string); p != "" {
				entry += "<" + p
			}
			if node["selectable"] == true {
				entry += "*"
			}
			parts = append(parts, entry)
		}
		return strings.Join(parts, " ")
	}

	// Zero grants: nothing to choose and no directory disclosed.
	db.grants = []erpwire.RoleGrant{}
	if code, out := call(http.MethodGet, ""); code != http.StatusOK || view(out) != "" || out["selection"] != "none" || out["selected_site_code"] != nil || out["org_id"] != org {
		t.Fatalf("zero: %d %v", code, out)
	}
	if code, _ := call(http.MethodPut, `{"site_code":"HQ"}`); code != http.StatusForbidden || len(db.commands) != 0 {
		t.Fatalf("zero grants switched: %d", code)
	}

	// A child-only grant shows its parent for context, not as a choice.
	db.grants = []erpwire.RoleGrant{{RoleKey: "accountant", Permissions: fin, SiteCodes: []string{"HQ-1"}}}
	if code, out := call(http.MethodGet, ""); code != http.StatusOK || view(out) != "HQ HQ-1<HQ*" || out["selection"] != "only_grant" || out["selected_site_code"] != "HQ-1" {
		t.Fatalf("child only: %d %v", code, out)
	}
	if code, _ := call(http.MethodPut, `{"site_code":"HQ"}`); code != http.StatusForbidden || len(db.commands) != 0 {
		t.Fatalf("parent link granted access: %d", code)
	}

	// Parent and sibling grants: every granted site is selectable; no choice yet.
	db.grants = []erpwire.RoleGrant{{RoleKey: "accountant", Permissions: fin, SiteCodes: []string{"HQ", "HQ-2"}}}
	if code, out := call(http.MethodGet, ""); code != http.StatusOK || view(out) != "HQ* HQ-2<HQ*" || out["selection"] != "none" {
		t.Fatalf("multiple: %d %v", code, out)
	}
	const previousOrg = "bbbb2222-2222-4222-8222-222222222222"
	for _, tc := range []struct {
		headers []string
		want    int
	}{
		{[]string{"*", previousOrg}, 409},
		{[]string{"*", "invalid"}, 400},
		{[]string{"*", org, org}, 400},
	} {
		code, out := call(http.MethodPut, `{"site_code":"HQ-2"}`, tc.headers...)
		if code != tc.want || (code == 409 && out["error"] != "operating_site_changed") ||
			len(db.commands) != 0 || db.saved != "" {
			t.Fatalf("switch with org precondition: %d %v %v", code, out, db.commands)
		}
	}
	// Discovery recovers the current org even for a stale tab. Switching still
	// ignores the previous site when the expected organization matches.
	if code, out := call(http.MethodGet, "", "OLD", previousOrg); code != 200 || out["org_id"] != org {
		t.Fatalf("discover current org: %d %v", code, out)
	}
	code, out := call(http.MethodPut, `{"site_code":"HQ-2"}`, "HQ", org)
	if code != http.StatusOK || out["selected_site_code"] != "HQ-2" || out["selection"] != "saved" || db.saved != "HQ-2" || db.commands[0]["p_org_id"] != org || db.commands[0]["name"] != "select_operating_site" {
		t.Fatalf("switch: %d %v %v", code, out, db.commands)
	}
	if code, out := call(http.MethodGet, "", "*"); code != http.StatusOK || out["selected_site_code"] != "HQ-2" {
		t.Fatalf("reload: %d %v", code, out)
	}

	// Revoking the chosen site falls back to every remaining live grant.
	db.grants[0].SiteCodes = []string{"HQ"}
	db.grants = append(db.grants, erpwire.RoleGrant{RoleKey: "acct_manager", Permissions: fin, SiteCodes: []string{"HQ-1"}})
	if code, out := call(http.MethodGet, ""); code != http.StatusOK || out["selection"] != "revoked" || out["selected_site_code"] != nil || view(out) != "HQ* HQ-1<HQ*" {
		t.Fatalf("revoked: %d %v", code, out)
	}

	// Clearing the choice; bad bodies; another organization's site; method.
	if code, out := call(http.MethodPut, `{"site_code":null}`); code != http.StatusOK || out["selection"] != "none" || db.commands[1]["p_site_code"] != nil {
		t.Fatalf("clear: %d %v", code, out)
	}
	for _, body := range []string{``, `{}`, `{"site_code":5}`, `{"site_code":"HQ","extra":1}`, `{"site_code":"bad code"}`} {
		if code, _ := call(http.MethodPut, body); code != http.StatusBadRequest {
			t.Fatalf("body %q: %d", body, code)
		}
	}
	if code, _ := call(http.MethodPut, `{"site_code":"OTHER"}`); code != http.StatusForbidden {
		t.Fatalf("ungranted site: %d", code)
	}
	if code, _ := call(http.MethodPost, ``); code != http.StatusMethodNotAllowed {
		t.Fatalf("POST branches: %d", code)
	}
	db.fail = sqlStateError("40001")
	if code, out := call(http.MethodPut, `{"site_code":"HQ"}`); code != http.StatusConflict || out["error"] != "operating_site_changed" {
		t.Fatalf("concurrent switch: %d %v", code, out)
	}
	if len(db.commands) != 2 {
		t.Fatalf("commands %v", db.commands)
	}
}

// The sign-in picker: "remember" is saved with the choice, kept by later
// switches that omit it, and an all-branches choice can be remembered too.
func TestBranchRememberAndAddresses(t *testing.T) {
	now := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	const org = "22222222-2222-4222-8222-222222222222"
	grants := []erpwire.RoleGrant{{RoleKey: "owner", Permissions: []string{"finance:access"}, SiteCodes: []string{"00000", "00001"}}}
	db := &branchDB{
		grants: grants,
		sites: []erpwire.Row{
			{"site_code": "00000", "name": "สำนักงานใหญ่", "parent_site_code": nil},
			{"site_code": "00001", "name": "สาขาเชียงใหม่", "parent_site_code": "00000"},
		},
		branches: []erpwire.Row{{"branch_code": "00001", "address": "12 ถนนนิมมานเหมินท์ อ.เมือง เชียงใหม่"}},
	}
	resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) {
		a, err := erpwire.BindActor(erpwire.VerifiedIdentity{
			UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true,
		}, erpwire.Membership{
			UserID: "11111111-1111-4111-8111-111111111111", OrgID: org, Role: erpwire.Owner,
			Permissions: grants[0].Permissions, RoleGrants: grants, OperatingSite: db.saved,
		}, false, now)
		return r.Context(), a, err
	}
	h := NewHandler(db, resolve, func() time.Time { return now })
	call := func(method, body string) (int, map[string]any) {
		t.Helper()
		path := "/api/v2/workspace/branches"
		if method == http.MethodPut {
			path += "/current"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := call(http.MethodGet, "")
	branches, _ := out["branches"].([]any)
	if code != 200 || out["remembered"] != false || len(branches) != 2 {
		t.Fatalf("directory: %d %v", code, out)
	}
	if hq, cm := branches[0].(map[string]any), branches[1].(map[string]any); hq["address"] != nil || cm["address"] != "12 ถนนนิมมานเหมินท์ อ.เมือง เชียงใหม่" {
		t.Fatalf("addresses: %v %v", hq, cm)
	}
	if code, out = call(http.MethodPut, `{"site_code":"00001","remember":true}`); code != 200 || out["remembered"] != true || out["selected_site_code"] != "00001" || db.commands[0]["p_remember"] != true {
		t.Fatalf("remember: %d %v %v", code, out, db.commands)
	}
	// The top-bar chip switches without the field and keeps the saved flag.
	if code, out = call(http.MethodPut, `{"site_code":null}`); code != 200 || out["remembered"] != true || out["selection"] != "none" || db.commands[1]["p_remember"] != nil {
		t.Fatalf("switch keeps remember: %d %v %v", code, out, db.commands)
	}
	for _, body := range []string{`{"site_code":"00001","remember":"yes"}`, `{"site_code":"00001","remember":null}`} {
		if code, _ := call(http.MethodPut, body); code != http.StatusBadRequest {
			t.Fatalf("body %q: %d", body, code)
		}
	}
}
