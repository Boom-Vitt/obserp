package erpwire

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func accessActor(t *testing.T, grants ...RoleGrant) Actor {
	t.Helper()
	m := actorTestMembership()
	m.RoleGrants = grants
	for _, g := range grants {
		m.Permissions = append(m.Permissions, g.Permissions...)
	}
	a, err := BindActor(actorTestIdentity(), m, false, actorTestNow)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestActorAccessByRole(t *testing.T) {
	for _, tc := range []struct{ role, module, action, deniedModule, deniedAction, home string }{
		{"telesale", "telesale", "edit", "finance", "access", "/telesale"},
		{"sales", "deals", "edit", "quotes", "approve", "/deals"},
		{"crm_manager", "quotes", "approve", "payroll", "access", "/crm"},
		{"ap_accountant", "finance", "create", "finance", "approve", "/purchases"},
		{"buyer", "purchases", "create", "inventory", "create", "/purchases"},
		{"warehouse", "inventory", "create", "finance", "create", "/warehouse"},
		{"dept_manager", "requisitions", "approve", "payroll", "approve", "/requisitions"},
		{"internal_audit", "finance", "access", "finance", "edit", "/erp-suite"},
		{"grp_cfo", "finance", "approve", "finance", "delete", "/finance"},
	} {
		t.Run(tc.role, func(t *testing.T) {
			g := RoleGrant{RoleKey: tc.role, Permissions: []string{tc.module + ":access", tc.module + ":" + tc.action}, SiteCodes: []string{"S"}, DepartmentCodes: []string{"D"}, ApprovalLimitSatang: 900}
			if tc.role == "internal_audit" {
				g.Permissions = append(g.Permissions, "finance:edit")
			}
			a := accessActor(t, g)
			for _, c := range []struct {
				module, action, site, dept string
				want                       error
			}{
				{tc.module, tc.action, "S", "D", nil}, {tc.deniedModule, tc.deniedAction, "S", "D", ErrForbidden},
				{tc.module, tc.action, "wrong", "D", ErrForbidden}, {tc.module, tc.action, "S", "wrong", ErrForbidden},
			} {
				if err := a.AuthorizeScope(c.module, c.action, c.site, c.dept, actorTestNow); !errors.Is(err, c.want) {
					t.Errorf("%+v: %v", c, err)
				}
			}
			if got := a.Access().DefaultHome; got != tc.home {
				t.Errorf("home %q", got)
			}
			if tc.role == "internal_audit" {
				if err := a.Authorize("record:write", actorTestNow); !errors.Is(err, ErrForbidden) {
					t.Errorf("auditor write: %v", err)
				}
				if slices.Contains(a.Access().Permissions, "finance:edit") {
					t.Error("session advertised auditor write")
				}
			}
		})
	}
}

func TestHospitalWorkRolesOpenMyWork(t *testing.T) {
	for _, role := range []string{"ward_nurse", "ward_head", "pharmacist", "pharmacy_head", "ipd_billing", "cashier"} {
		a := accessActor(t, RoleGrant{RoleKey: role, Permissions: []string{"work:access", "notifications:access"}, SiteCodes: []string{"S"}})
		if got := a.Access().DefaultHome; got != "/my-work" {
			t.Errorf("%s home = %q", role, got)
		}
	}
}

func TestActorAccessApprovalNeedsOneLiveBinding(t *testing.T) {
	g := RoleGrant{RoleKey: "dept_manager", Permissions: []string{"expenses:access", "expenses:approve"}, SiteCodes: []string{"A"}, DepartmentCodes: []string{"X"}, ApprovalLimitSatang: 40}
	h := RoleGrant{RoleKey: "grp_cfo", Permissions: g.Permissions, SiteCodes: []string{"B"}, DepartmentCodes: []string{"Y"}, ApprovalLimitSatang: 1 << 60}
	pending := RoleGrant{RoleKey: "buyer", Inactive: true, Permissions: []string{"purchases:access"}, SiteCodes: []string{"Z"}}
	a := accessActor(t, g, h, pending)
	g.SiteCodes[0] = "changed"
	for _, tc := range []struct {
		site, dep string
		amount    int64
		want      error
	}{
		{"A", "X", 40, nil}, {"A", "X", 41, ErrForbidden}, {"A", "Y", 1, ErrForbidden}, {"A", "X", -1, ErrForbidden}, {"B", "Y", 1 << 60, nil},
	} {
		if err := a.AuthorizeApproval("expenses", tc.site, tc.dep, tc.amount, actorTestNow); !errors.Is(err, tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	if err := a.WithinApprovalLimit("expenses", 1<<60, actorTestNow); err != nil {
		t.Fatal(err)
	}
	if err := a.WithinApprovalLimit("expenses", 1<<60, actorTestNow.Add(time.Hour)); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal(err)
	}
	if err := a.AuthorizeModule("purchases", "access", actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Fatal("pending grant", err)
	}
	if slices.Contains(a.Access().AllowedSites, "Z") {
		t.Fatal("pending site")
	}
	unbound := accessActor(t, RoleGrant{RoleKey: "legacy", Permissions: g.Permissions})
	if err := unbound.AuthorizeModule("expenses", "approve", actorTestNow); err != nil {
		t.Fatal(err)
	}
	if err := unbound.WithinApprovalLimit("expenses", 0, actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Fatal("unbound spend", err)
	}
	if err := unbound.AuthorizeScope("expenses", "access", "A", "", actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Fatal("unbound site", err)
	}
}

func TestActorAccessSoD(t *testing.T) {
	a := accessActor(t, RoleGrant{RoleKey: "warehouse"})
	audit := accessActor(t, RoleGrant{RoleKey: "internal_audit"})
	other := SoDRecord{CreatedBy: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}
	for _, action := range []string{ReceiveGRN, ReleasePayment, ApproveRequest, ApproveDMSVersion, ApprovePayroll, ApprovePeriodClose} {
		if err := a.CheckSoD(action, other, actorTestNow); err != nil {
			t.Fatal(action, err)
		}
		for _, record := range []SoDRecord{{CreatedBy: a.UserID()}, {}, {CreatedBy: "invalid"}} {
			if err := a.CheckSoD(action, record, actorTestNow); !errors.Is(err, ErrForbidden) {
				t.Fatal(action, record, err)
			}
		}
		if err := audit.CheckSoD(action, other, actorTestNow); !errors.Is(err, ErrForbidden) {
			t.Fatal(action, err)
		}
	}
	if err := a.CheckSoD("typo", other, actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	other.SpecialistReviewRequired = true
	for _, tc := range []struct {
		role string
		want error
	}{
		{"payroll_specialist", ErrForbidden}, {"hr_manager", nil}, {"acct_manager", nil}, {"grp_cfo", nil},
	} {
		reviewer := accessActor(t, RoleGrant{RoleKey: tc.role})
		if err := reviewer.CheckSoD(ApprovePayroll, other, actorTestNow); !errors.Is(err, tc.want) {
			t.Fatalf("specialist review by %s: %v", tc.role, err)
		}
	}
}

func TestOperatingSiteSelection(t *testing.T) {
	fin := []string{"finance:access", "finance:create"}
	bind := func(saved string, grants ...RoleGrant) Actor {
		t.Helper()
		m := actorTestMembership()
		m.RoleGrants, m.OperatingSite = grants, saved
		for _, g := range grants {
			m.Permissions = append(m.Permissions, g.Permissions...)
		}
		a, err := BindActor(actorTestIdentity(), m, false, actorTestNow)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	can := func(a Actor, site string) bool {
		return a.AuthorizeScope("finance", "create", site, "", actorTestNow) == nil
	}
	parent := RoleGrant{RoleKey: "accountant", Permissions: fin, SiteCodes: []string{"HQ"}}
	children := RoleGrant{RoleKey: "acct_manager", Permissions: fin, SiteCodes: []string{"HQ-1", "HQ-2"}}

	for _, tc := range []struct {
		name, saved, site, state string
		grants                   []RoleGrant
		allowed, denied          []string
	}{
		{name: "zero", grants: []RoleGrant{}, state: SiteNone, denied: []string{"HQ"}},
		{name: "one", grants: []RoleGrant{parent}, site: "HQ", state: SiteOnlyGrant, allowed: []string{"HQ"}, denied: []string{"HQ-1"}},
		{name: "one, saved site revoked", saved: "HQ-1", grants: []RoleGrant{parent}, site: "HQ", state: SiteOnlyGrant, allowed: []string{"HQ"}},
		{name: "many, no choice", grants: []RoleGrant{parent, children}, state: SiteNone, allowed: []string{"HQ", "HQ-1", "HQ-2"}},
		{name: "many, saved child", saved: "HQ-2", grants: []RoleGrant{parent, children}, site: "HQ-2", state: SiteSaved, allowed: []string{"HQ-2"}, denied: []string{"HQ", "HQ-1"}},
		{name: "many, saved parent", saved: "HQ", grants: []RoleGrant{parent, children}, site: "HQ", state: SiteSaved, allowed: []string{"HQ"}, denied: []string{"HQ-1", "HQ-2"}},
		{name: "many, saved site revoked", saved: "XX", grants: []RoleGrant{parent, children}, state: SiteRevoked, allowed: []string{"HQ", "HQ-1"}},
		{name: "inactive binding is not eligible", saved: "HQ", grants: []RoleGrant{{RoleKey: "accountant", Permissions: fin, SiteCodes: []string{"HQ"}, Inactive: true}, children}, state: SiteRevoked, allowed: []string{"HQ-1", "HQ-2"}, denied: []string{"HQ"}},
	} {
		a := bind(tc.saved, tc.grants...)
		got := a.SiteSelection()
		if got.Site != tc.site || got.State != tc.state || a.Access().OperatingSite != tc.site {
			t.Fatalf("%s: selection %+v, want site %q state %q", tc.name, got, tc.site, tc.state)
		}
		for _, site := range tc.allowed {
			if !can(a, site) {
				t.Fatalf("%s: %s denied", tc.name, site)
			}
		}
		for _, site := range tc.denied {
			if can(a, site) {
				t.Fatalf("%s: %s allowed", tc.name, site)
			}
		}
	}

	// A choice narrows what navigation reports and keeps the eligible list.
	a := bind("HQ-1", parent, children)
	if got := a.Access().AllowedSites; !slices.Equal(got, []string{"HQ-1"}) {
		t.Fatalf("allowed sites %v", got)
	}
	if got := a.SiteSelection().Eligible; !slices.Equal(got, []string{"HQ", "HQ-1", "HQ-2"}) {
		t.Fatalf("eligible %v", got)
	}
	// Unbound legacy grants keep their module-only reach under a choice.
	crm := RoleGrant{RoleKey: "crm_manager", Permissions: []string{"crm:access"}}
	if err := bind("HQ", parent, children, crm).AuthorizeModule("crm", "access", actorTestNow); err != nil {
		t.Fatalf("unbound grant lost: %v", err)
	}
	// Legacy memberships without grant rows never apply a choice.
	if got := bind("HQ").SiteSelection(); got.Site != "" || got.State != SiteRevoked || bind("").SiteSelection().State != SiteNone {
		t.Fatalf("legacy selection %+v", got)
	}
	// Transactions see a switch as a changed identity; the same effective scope is not one.
	if bind("HQ", parent, children).SameAccess(bind("HQ-1", parent, children)) {
		t.Fatal("switch not detected")
	}
	if !bind("", parent, children).SameAccess(bind("XX", parent, children)) {
		t.Fatal("revoked choice with the same scope reported as a change")
	}
	// An unbound owner chooses among every workspace site and stays org-wide under a choice.
	owner := RoleGrant{RoleKey: "owner", Permissions: fin, OrgWideSites: []string{"HQ", "HQ-1", "HQ-2"}}
	if got := bind("", owner).SiteSelection(); got.State != SiteNone || !slices.Equal(got.Eligible, []string{"HQ", "HQ-1", "HQ-2"}) {
		t.Fatalf("owner selection %+v", got)
	}
	chosen := bind("HQ-2", owner)
	if got := chosen.SiteSelection(); got.Site != "HQ-2" || got.State != SiteSaved || !slices.Equal(chosen.Access().AllowedSites, []string{"HQ-2"}) {
		t.Fatalf("owner choice %+v, allowed %v", got, chosen.Access().AllowedSites)
	}
	if !can(chosen, "HQ-1") {
		t.Fatal("a choice narrowed the owner's authority")
	}
}

// Mirrors db/tests/erp_scope_owner_org_wide.sql: an unbound owner or admin
// is org-wide for site and department, only an unbound owner approves any amount,
// and every other grant needs a binding that lists the site and sets the limit.
func TestActorAccessUnboundOwnerAdminMatchesDatabase(t *testing.T) {
	perms := []string{"requisitions:access", "requisitions:create", "requisitions:approve"}
	bound := func(role string) RoleGrant {
		return RoleGrant{RoleKey: role, Permissions: perms, SiteCodes: []string{"N"}, DepartmentCodes: []string{"A"}, ApprovalLimitSatang: 100000}
	}
	for _, tc := range []struct {
		name          string
		grant         RoleGrant
		site, dept    string
		amount        int64
		scope, approv error
	}{
		{"unbound owner posts at South", RoleGrant{RoleKey: "owner", Permissions: perms}, "S", "B", 250000, nil, nil},
		{"unbound owner above every limit", RoleGrant{RoleKey: "owner", Permissions: perms}, "N", "A", 50000000, nil, nil},
		{"unbound owner negative amount", RoleGrant{RoleKey: "owner", Permissions: perms}, "N", "A", -1, nil, ErrForbidden},
		{"unbound admin is org-wide but has no limit", RoleGrant{RoleKey: "admin", Permissions: perms}, "N", "A", 50000000, nil, ErrForbidden},
		{"unbound admin small amount", RoleGrant{RoleKey: "admin", Permissions: perms}, "S", "B", 1, nil, ErrForbidden},
		{"unbound other role", RoleGrant{RoleKey: "dept_manager", Permissions: perms}, "S", "B", 1, ErrForbidden, ErrForbidden},
		{"bound dept_manager outside its sites", bound("dept_manager"), "S", "B", 1000, ErrForbidden, ErrForbidden},
		{"bound dept_manager inside its binding", bound("dept_manager"), "N", "A", 1000, nil, nil},
		{"bound admin outside its sites", bound("admin"), "S", "B", 1000, ErrForbidden, ErrForbidden},
		{"bound admin within its limit", bound("admin"), "N", "A", 90000, nil, nil},
		{"bound admin above its limit", bound("admin"), "N", "A", 50000000, nil, ErrForbidden},
		{"bound owner keeps its signed limit", bound("owner"), "N", "A", 50000000, nil, ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := accessActor(t, tc.grant)
			if err := a.AuthorizeScope("requisitions", "create", tc.site, tc.dept, actorTestNow); !errors.Is(err, tc.scope) {
				t.Errorf("scope: %v", err)
			}
			if err := a.AuthorizeApproval("requisitions", tc.site, tc.dept, tc.amount, actorTestNow); !errors.Is(err, tc.approv) {
				t.Errorf("approval: %v", err)
			}
		})
	}
}

// Mirrors the grp_cfo rows of db/tests/erp_scope_owner_org_wide.sql: an
// unbound grp_cfo reads every site (group-level finance, owner 2026-12-10) but
// creates and approves only inside a binding, like any other role. Bound, it still
// reads all finance and purchasing (private.site_scope_keys), and nothing else beyond its site.
// Unbound, any role reads finance and purchasing at every site, but grp_exec no finance (2026-12-11).
func TestActorAccessUnboundGroupCFOReadsOrgWide(t *testing.T) {
	perms := []string{"finance:access", "finance:create", "finance:approve", "purchases:access", "quotes:access"}
	unbound := accessActor(t, RoleGrant{RoleKey: "grp_cfo", Permissions: perms})
	bound := accessActor(t, RoleGrant{RoleKey: "grp_cfo", Permissions: perms, SiteCodes: []string{"N"}, ApprovalLimitSatang: 100000})
	boundOwner := accessActor(t, RoleGrant{RoleKey: "owner", Permissions: perms, SiteCodes: []string{"N"}})
	boundAccountant := accessActor(t, RoleGrant{RoleKey: "accountant", Permissions: perms, SiteCodes: []string{"N"}})
	unboundAccountant := accessActor(t, RoleGrant{RoleKey: "accountant", Permissions: perms})
	unboundExec := accessActor(t, RoleGrant{RoleKey: "grp_exec", Permissions: perms})
	boundLab := accessActor(t, RoleGrant{RoleKey: "grp_cfo", Permissions: perms, SiteCodes: []string{"N"}, DepartmentCodes: []string{"LAB"}})
	for _, tc := range []struct {
		name           string
		a              Actor
		module, action string
		site           string
		want           error
	}{
		{"unbound reads any site", unbound, "finance", "access", "S", nil},
		{"unbound creates nowhere", unbound, "finance", "create", "S", ErrForbidden},
		{"bound reads its site", bound, "finance", "access", "N", nil},
		{"bound reads finance at another site", bound, "finance", "access", "S", nil},
		{"bound reads purchasing at another site", bound, "purchases", "access", "S", nil},
		{"bound reads no other module beyond its site", bound, "quotes", "access", "S", ErrForbidden},
		{"bound creates only at its site", bound, "finance", "create", "S", ErrForbidden},
		{"bound owner reads finance at another site", boundOwner, "finance", "access", "S", nil},
		{"bound accountant reads only its site", boundAccountant, "finance", "access", "S", ErrForbidden},
		{"unbound accountant reads finance at any site", unboundAccountant, "finance", "access", "S", nil},
		{"unbound accountant reads quotes at no site", unboundAccountant, "quotes", "access", "S", ErrForbidden},
		{"unbound grp_exec reads finance at no site", unboundExec, "finance", "access", "S", ErrForbidden},
		{"unbound grp_exec reads purchasing at any site", unboundExec, "purchases", "access", "S", nil},
	} {
		if err := tc.a.AuthorizeScope(tc.module, tc.action, tc.site, "", actorTestNow); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	for _, tc := range []struct {
		name           string
		a              Actor
		module, action string
		want           error
	}{
		{"bound grp_cfo reads finance org-wide", bound, "finance", "access", nil},
		{"bound owner reads purchasing org-wide", boundOwner, "purchases", "access", nil},
		{"bound grp_cfo creates nothing org-wide", bound, "finance", "create", ErrForbidden},
		{"bound grp_cfo reads quotes only at its site", bound, "quotes", "access", ErrForbidden},
		{"bound accountant reads finance only at its site", boundAccountant, "finance", "access", ErrForbidden},
	} {
		if err := tc.a.AuthorizeOrgWide(tc.module, tc.action, "", actorTestNow); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// site_scope_keys has no department leg: a department-scoped read (budgets, profit by department) still follows
	// private.erp_scope_allows, where only an unbound owner, admin or grp_cfo reaches every department, and site and
	// department are checked on the same binding.
	for _, tc := range []struct {
		name string
		a    Actor
		site string
		want error
	}{
		{"unbound accountant reads no department", unboundAccountant, "S", ErrForbidden},
		{"unbound accountant reads no department at no site", unboundAccountant, "", ErrForbidden},
		{"bound owner reads no department outside its binding", boundOwner, "S", ErrForbidden},
		{"bound grp_cfo reads no department outside its binding", bound, "N", ErrForbidden},
		{"bound grp_cfo reads its department at its site", boundLab, "N", nil},
		{"bound grp_cfo reads its department at no other site", boundLab, "S", ErrForbidden},
		{"unbound grp_cfo reads every department", unbound, "S", nil},
	} {
		if err := tc.a.AuthorizeScope("finance", "access", tc.site, "LAB", actorTestNow); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	if err := unboundAccountant.AuthorizeOrgWide("finance", "access", "LAB", actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Errorf("unbound accountant org-wide by department: %v", err)
	}
	if err := unbound.AuthorizeApproval("finance", "S", "", 1, actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Errorf("unbound approval: %v", err)
	}
}
