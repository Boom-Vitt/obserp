package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/Boom-Vitt/obserp/internal/modules/ops"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

func TestCatalogCreateOperatingSite(t *testing.T) {
	t.Parallel()
	now := func() time.Time { return erpTestNow }
	const otherOrg = "33333333-3333-4333-8333-333333333333"
	for _, route := range []struct{ table, path, fields string }{
		{"products", "/api/v2/ops/products", `"sku":"TEST","unit_price_satang":100`},
		{"vendors", "/api/v2/finance/vendors", `"payment_terms_days":30`},
	} {
		t.Run(route.table, func(t *testing.T) {
			store := &memoryERPStore{tables: map[string][]erpwire.Row{}}
			var actor erpwire.Actor
			perms := []string{route.table + ":access", route.table + ":create"}
			grant := erpwire.RoleGrant{RoleKey: "procurement_mgr", Permissions: perms, SiteCodes: []string{"North", "South"}}
			bind := func(org, site string, grants ...erpwire.RoleGrant) {
				t.Helper()
				var err error
				actor, err = erpwire.BindActor(erpwire.VerifiedIdentity{UserID: fixtureUserID, Assurance: erpwire.AAL2,
					FactorStateKnown: true, ExpiresAt: now().Add(time.Hour)}, erpwire.Membership{UserID: fixtureUserID,
					OrgID: org, OperatingSite: site, Role: erpwire.Member, Permissions: perms, RoleGrants: grants}, false, now())
				if err != nil {
					t.Fatal(err)
				}
			}
			resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }
			compat := newPGCompatStore(store)
			var handler http.Handler = ops.NewHandler(compat, resolve, now)
			if route.table == "vendors" {
				handler = finance.NewHandler(compat, resolve, now)
			}
			post := func(name, query, extra, header, cookie string, want int, site string) {
				t.Helper()
				before := len(store.tables[route.table])
				body := `{"name":"` + name + `",` + route.fields + extra + `}`
				r := httptest.NewRequest(http.MethodPost, route.path+query, strings.NewReader(body))
				if header != "" {
					r.Header.Set(rpcutil.OperatingSiteHeader, header)
				}
				if cookie != "" {
					r.AddCookie(&http.Cookie{Name: "active_org", Value: cookie})
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("%s: got %d %s, want %d", name, w.Code, w.Body.String(), want)
				}
				rows := store.tables[route.table]
				if want != http.StatusCreated {
					if len(rows) != before {
						t.Fatalf("%s: rejected create stored a row", name)
					}
					return
				}
				if len(rows) != before+1 {
					t.Fatalf("%s: stored %d new rows", name, len(rows)-before)
				}
				index := slices.IndexFunc(rows, func(row erpwire.Row) bool { return row["name"] == name })
				if index < 0 {
					t.Fatalf("%s: missing stored row", name)
				}
				row := rows[index]
				if row["org_id"] != actor.OrgID() || stringValue(row["operating_site_code"]) != site || row["home_branch"] != nil {
					t.Fatalf("%s: unexpected stored scope: %v", name, row)
				}
			}
			list := func(names string) {
				t.Helper()
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route.path, nil))
				var result struct {
					Items []struct{ Name string }
					Total int
				}
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 {
					t.Fatalf("read: %d %s", w.Code, w.Body.String())
				}
				var got []string
				for _, row := range result.Items {
					got = append(got, row.Name)
				}
				slices.Sort(got)
				if strings.Join(got, ",") != names || result.Total != len(got) {
					t.Fatalf("read: rows %v, total %d, want %q", got, result.Total, names)
				}
			}
			unbound := erpwire.RoleGrant{RoleKey: "legacy", Permissions: perms}
			bind(fixtureOrgID, "", unbound)
			post("shared", "", "", "", "", 201, "")
			bind(fixtureOrgID, "", grant)
			post("ambiguous", "", "", "*", "", 403, "")
			post("explicit", "?site_code=North", `,"site_code":"North"`, "*", "", 201, "North")
			bind(fixtureOrgID, "North", grant)
			post("north", "", "", "", "", 201, "North")
			post("sibling", "", `,"operating_site_code":"South"`, "North", "", 403, "")
			post("stale", "", "", "South", "", 409, "")
			post("foreign", "", `,"org_id":"`+otherOrg+`"`, "", "", 400, "")
			post("foreign query", "?org_id="+otherOrg, "", "", "", 403, "")
			post("foreign cookie", "", "", "", otherOrg, 403, "")
			bind(otherOrg, "North", grant)
			post("foreign north", "", "", "", "", 201, "North")
			list("foreign north")
			bind(fixtureOrgID, "South", grant)
			post("south", "", "", "South", "", 201, "South")
			list("shared,south")
			bind(fixtureOrgID, "North", grant)
			list("explicit,north,shared")
			readOnly := grant
			readOnly.Permissions = perms[:1]
			bind(fixtureOrgID, "North", readOnly, unbound)
			post("unbound grant cannot write selected site", "", "", "", "", 403, "")
			bind(fixtureOrgID, "revoked", unbound)
			post("revoked selection", "", "", "", "", 403, "")
		})
	}
}

// Invoices follow the selected operating site like the catalogs: a site-bound
// reader sees its site's invoices plus shared ones, and a new invoice is
// stamped with the selected site (the database trigger does the same).
func TestInvoiceOperatingSite(t *testing.T) {
	t.Parallel()
	now := func() time.Time { return erpTestNow }
	store := &memoryERPStore{tables: map[string][]erpwire.Row{"invoices": {
		{"id": "n", "org_id": fixtureOrgID, "number": "INV-N", "operating_site_code": "North", "status": "sent"},
		{"id": "s", "org_id": fixtureOrgID, "number": "INV-S", "operating_site_code": "South", "status": "sent"},
		{"id": "x", "org_id": fixtureOrgID, "number": "INV-X", "status": "sent"},
	}}}
	perms := []string{"finance:access", "finance:create"}
	grant := erpwire.RoleGrant{RoleKey: "accountant", Permissions: perms, SiteCodes: []string{"North", "South"}}
	var actor erpwire.Actor
	bind := func(site string) {
		t.Helper()
		var err error
		actor, err = erpwire.BindActor(erpwire.VerifiedIdentity{UserID: fixtureUserID, Assurance: erpwire.AAL2,
			FactorStateKnown: true, ExpiresAt: now().Add(time.Hour)}, erpwire.Membership{UserID: fixtureUserID,
			OrgID: fixtureOrgID, OperatingSite: site, Role: erpwire.Member, Permissions: perms, RoleGrants: []erpwire.RoleGrant{grant}}, false, now())
		if err != nil {
			t.Fatal(err)
		}
	}
	resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }
	handler := finance.NewHandler(newPGCompatStore(store), resolve, now)
	list := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v2/finance/invoices", nil))
		var result struct {
			Items []struct {
				DocNo string `json:"doc_no"`
				Site  string `json:"operating_site_code"`
			}
			Total int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 {
			t.Fatalf("read: %d %s", w.Code, w.Body.String())
		}
		var got []string
		for _, row := range result.Items {
			got = append(got, row.DocNo+"@"+row.Site)
		}
		slices.Sort(got)
		if strings.Join(got, ",") != want || result.Total != len(got) {
			t.Fatalf("read: rows %v, total %d, want %q", got, result.Total, want)
		}
	}
	bind("")
	list("INV-N@North,INV-S@South,INV-X@")
	bind("North")
	list("INV-N@North,INV-X@")
	bind("South")
	list("INV-S@South,INV-X@")

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v2/finance/invoices",
		strings.NewReader(`{"doc_no":"INV-NEW","client_name":"Lanna","subtotal_satang":10000}`)))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	list("INV-NEW@South,INV-S@South,INV-X@")
}
