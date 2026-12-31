package erpwire

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// RoleGrant belongs to one assigned role. The database requires every active
// staff binding to have a site. An assignment without sites is unbound.
type RoleGrant struct {
	RoleKey             string   `json:"role_key"`
	Permissions         []string `json:"permissions"`
	SiteCodes           []string `json:"site_codes"`
	DepartmentCodes     []string `json:"department_codes"`
	ApprovalLimitSatang int64    `json:"approval_limit_satang"`
	Inactive            bool     `json:"inactive"`
	// OrgWideSites lists every workspace site for an unbound owner, admin or grp_cfo
	// grant, which private.erp_scope_allows treats as org-wide (grp_cfo for reads
	// only). It widens the branch choice and site lists only; authorization stays
	// with AuthorizeScope.
	OrgWideSites []string `json:"org_wide_sites"`
}

func (a *Actor) bindAccess(m Membership) {
	grants := m.RoleGrants
	if grants == nil {
		grants = []RoleGrant{{RoleKey: string(m.Role), Permissions: m.Permissions}}
	}
	for _, g := range grants {
		if g.RoleKey == "internal_audit" {
			a.auditor = true
		}
	}
	verified := make(map[string]bool, len(m.Permissions))
	for _, key := range m.Permissions {
		verified[key] = true
	}
	a.selection = selectSite(grants, m.OperatingSite)
	a.permissions = make(map[string]struct{})
	for _, g := range grants {
		if g.Inactive || g.RoleKey == "" {
			continue
		}
		// A selection narrows each site-bound grant to that site and drops the
		// others. Unbound legacy grants keep their module-only reach.
		if site := a.selection.Site; site != "" && len(g.SiteCodes) > 0 {
			if !slices.Contains(g.SiteCodes, site) {
				continue
			}
			g.SiteCodes = []string{site}
		}
		if site := a.selection.Site; site != "" && len(g.OrgWideSites) > 0 {
			g.OrgWideSites = []string{site}
		}
		readable := make(map[string]bool)
		for _, key := range g.Permissions {
			if module, ok := strings.CutSuffix(key, ":access"); ok && verified[key] {
				readable[module] = true
			}
		}
		keys := make([]string, 0, len(g.Permissions))
		for _, key := range g.Permissions {
			module, action, _ := strings.Cut(key, ":")
			if module == "" || !verified[key] || !readable[module] {
				continue
			}
			switch action {
			case "access":
			case "create", "edit", "approve", "delete":
				if a.auditor {
					continue
				}
			default:
				continue
			}
			keys = append(keys, key)
			a.permissions[key] = struct{}{}
		}
		g.Permissions = keys
		g.SiteCodes = slices.Clone(g.SiteCodes)
		g.OrgWideSites = slices.Clone(g.OrgWideSites)
		g.DepartmentCodes = slices.Clone(g.DepartmentCodes)
		a.grants = append(a.grants, g)
	}
}

// Selection states reported with SiteSelection.
const (
	SiteSaved     = "saved"      // the saved choice is covered by a live grant
	SiteOnlyGrant = "only_grant" // no valid saved choice; one live granted site
	SiteRevoked   = "revoked"    // the saved choice is no longer covered
	SiteNone      = "none"       // no selection: every live granted site applies
)

// SiteSelection is the operating site of one request, decided again from live
// grants each time. Eligible lists every site an active grant covers.
type SiteSelection struct {
	Site     string
	State    string
	Eligible []string
}

func selectSite(grants []RoleGrant, saved string) SiteSelection {
	eligible := []string{}
	for _, g := range grants {
		if !g.Inactive && g.RoleKey != "" {
			eligible = append(eligible, g.SiteCodes...)
			eligible = append(eligible, g.OrgWideSites...)
		}
	}
	slices.Sort(eligible)
	eligible = slices.Compact(eligible)
	out := SiteSelection{State: SiteNone, Eligible: eligible}
	switch {
	case saved != "" && slices.Contains(eligible, saved):
		out.Site, out.State = saved, SiteSaved
	case len(eligible) == 1:
		out.Site, out.State = eligible[0], SiteOnlyGrant
	case saved != "":
		out.State = SiteRevoked
	}
	return out
}

// SiteSelection returns a detached copy.
func (a Actor) SiteSelection() SiteSelection {
	s := a.selection
	s.Eligible = slices.Clone(s.Eligible)
	if s.State == "" {
		s.State = SiteNone
	}
	return s
}

// SoleOwnerSite distinguishes the automatic selection of the organization's only
// site from one site assigned to a restricted account. It grants no permissions.
func (a Actor) SoleOwnerSite() bool {
	if a.role != Owner || a.selection.State != SiteOnlyGrant || len(a.selection.Eligible) != 1 {
		return false
	}
	for _, g := range a.grants {
		if g.RoleKey == string(Owner) && len(g.SiteCodes) == 0 && len(g.OrgWideSites) == 1 &&
			g.OrgWideSites[0] == a.selection.Site && slices.Contains(g.Permissions, "assistant:access") {
			return true
		}
	}
	return false
}

// SessionAccess summarizes grants for navigation. A route must use the Actor
// checks, which preserve the relationship between each role and its scope.
type SessionAccess struct {
	Roles, Permissions, AllowedSites, AllowedDepartments []string
	DefaultHome                                          string
	ApprovalLimitSatang                                  int64
	OperatingSite                                        string
}

// SameAccess lets a transaction reject decisions made against a stale
// request snapshot, including reassignment that leaves the aggregate scope intact.
func (a Actor) SameAccess(other Actor) bool {
	return a.auditor == other.auditor && a.selection.Site == other.selection.Site && slices.EqualFunc(a.grants, other.grants, func(x, y RoleGrant) bool {
		return x.RoleKey == y.RoleKey && x.ApprovalLimitSatang == y.ApprovalLimitSatang &&
			slices.Equal(x.Permissions, y.Permissions) && slices.Equal(x.SiteCodes, y.SiteCodes) &&
			slices.Equal(x.DepartmentCodes, y.DepartmentCodes)
	})
}

// Access returns detached arrays in stable order. The first recognized role
// in catalog position order supplies the default home.
func (a Actor) Access() SessionAccess {
	out := SessionAccess{Roles: []string{}, Permissions: []string{}, AllowedSites: []string{}, AllowedDepartments: []string{}, OperatingSite: a.selection.Site}
	out.Permissions = append(out.Permissions, slices.Sorted(maps.Keys(a.permissions))...)
	for _, g := range a.grants {
		out.Roles = append(out.Roles, g.RoleKey)
		if out.DefaultHome == "" {
			out.DefaultHome = roleHomes[g.RoleKey]
		}
		out.AllowedSites = append(out.AllowedSites, g.SiteCodes...)
		out.AllowedSites = append(out.AllowedSites, g.OrgWideSites...)
		out.AllowedDepartments = append(out.AllowedDepartments, g.DepartmentCodes...)
		if len(g.SiteCodes) > 0 && slices.ContainsFunc(g.Permissions, func(p string) bool { return strings.HasSuffix(p, ":approve") }) {
			out.ApprovalLimitSatang = max(out.ApprovalLimitSatang, g.ApprovalLimitSatang)
		}
	}
	if out.DefaultHome == "" && len(out.Roles) > 0 {
		out.DefaultHome = "/dashboard"
	}
	slices.Sort(out.AllowedSites)
	slices.Sort(out.AllowedDepartments)
	out.AllowedSites = slices.Compact(out.AllowedSites)
	out.AllowedDepartments = slices.Compact(out.AllowedDepartments)
	return out
}

var roleHomes = map[string]string{
	"crm_manager": "/crm", "contact_center": "/crm", "telesale": "/telesale", "sales": "/deals",
	"longstay_crm": "/hospital", "marketing": "/clients", "pos_clinic_desk": "/pos",
	"grp_cfo": "/finance", "acct_manager": "/erp-suite", "accountant": "/erp-suite", "ar_claims_acct": "/finance",
	"ap_accountant": "/purchases", "df_specialist": "/hospital", "tax_accountant": "/hospital", "treasury_asset": "/erp-suite",
	"procurement_mgr": "/purchases", "buyer": "/purchases", "warehouse": "/warehouse", "drug_store": "/hospital",
	"production_planner": "/erp-suite", "dept_manager": "/requisitions", "dept_requester": "/requisitions",
	"cmms_engineer": "/erp-suite", "project_manager": "/erp-suite", "fleet_helpdesk": "/erp-suite",
	"hr_manager": "/hr", "payroll_specialist": "/payroll", "credentialing": "/erp-suite",
	"quality_dms": "/erp-suite", "internal_audit": "/erp-suite", "dpo": "/erp-suite",
	"grp_exec": "/dashboard", "site_exec": "/dashboard", "owner": "/dashboard", "admin": "/acl", "technology_ops": "/acl",
	"ward_nurse": "/my-work", "ward_head": "/my-work", "pharmacist": "/my-work", "pharmacy_head": "/my-work",
	"ipd_billing": "/my-work", "cashier": "/my-work",
}

// HoldsModuleBeyond reports whether a live grant other than role opens module, as
// private.crm_queue_org_ids does for the unassigned CRM queue.
func (a Actor) HoldsModuleBeyond(module, role string) bool {
	for _, g := range a.grants {
		if g.RoleKey != role && slices.Contains(g.Permissions, module+":access") {
			return true
		}
	}
	return false
}

// AuthorizeScope checks each supplied record dimension on the granting role.
// Pass an empty dimension only for records to which that dimension does not apply.
func (a Actor) AuthorizeScope(module, action, site, department string, now time.Time) error {
	return a.authorizeBinding(module, action, site, department, nil, false, now)
}

// AuthorizeSharedCreate requires the create grant itself to be organization-wide.
func (a Actor) AuthorizeSharedCreate(module, department string, now time.Time) error {
	return a.authorizeBinding(module, "create", "", department, nil, true, now)
}

// AuthorizeOrgWide requires an unbound grant, which applies at every site, or a
// bound owner, admin or grp_cfo reading finance or purchasing.
func (a Actor) AuthorizeOrgWide(module, action, department string, now time.Time) error {
	return a.authorizeBinding(module, action, "", department, nil, true, now)
}

// WithinApprovalLimit checks an approval with no record scope. For a scoped
// approval, AuthorizeApproval checks all dimensions on the same binding.
func (a Actor) WithinApprovalLimit(module string, amountSatang int64, now time.Time) error {
	return a.AuthorizeApproval(module, "", "", amountSatang, now)
}

func (a Actor) AuthorizeApproval(module, site, department string, amountSatang int64, now time.Time) error {
	return a.authorizeBinding(module, "approve", site, department, &amountSatang, false, now)
}

func (a Actor) authorizeBinding(module, action, site, department string, amount *int64, unboundOnly bool, now time.Time) error {
	if err := a.AuthorizeModule(module, action, now); err != nil {
		return err
	}
	for _, g := range a.grants {
		// As private.erp_scope_allows: an unbound owner or admin reaches every site
		// and department, an unbound grp_cfo only to read (group-level finance,
		// owner 2026-12-10), and only an unbound owner approves any amount.
		// As private.site_scope_keys (owner 2026-12-11): those three read all finance and purchasing
		// bound or not, and any unbound grant does too, except grp_exec's and site_exec's finance.
		// That helper has no department leg, so a department-scoped read keeps erp_scope_allows' rule, which checks
		// the site and the department on the same binding.
		groupRead := action == "access" && (module == "finance" || module == "purchases") &&
			(g.RoleKey == string(Owner) || g.RoleKey == string(Admin) || g.RoleKey == "grp_cfo" ||
				len(g.SiteCodes) == 0 && !(module == "finance" && (g.RoleKey == "grp_exec" || g.RoleKey == "site_exec")))
		orgWide := len(g.SiteCodes) == 0 && (g.RoleKey == string(Owner) || g.RoleKey == string(Admin) ||
			(g.RoleKey == "grp_cfo" && action == "access"))
		if !slices.Contains(g.Permissions, module+":"+action) || (unboundOnly && len(g.SiteCodes) != 0 && !groupRead) ||
			(site != "" && !orgWide && !(groupRead && department == "") && !slices.Contains(g.SiteCodes, site)) ||
			(department != "" && !orgWide && !slices.Contains(g.DepartmentCodes, department)) {
			continue
		}
		if amount != nil && (*amount < 0 || !(orgWide && g.RoleKey == string(Owner)) &&
			(len(g.SiteCodes) == 0 || *amount > g.ApprovalLimitSatang)) {
			continue
		}
		return nil
	}
	return ErrForbidden
}

const (
	ReceiveGRN        = "receive_grn"
	ReleasePayment    = "release_payment"
	ApproveRequest    = "approve_request"
	ApproveDMSVersion = "approve_dms_version"
	ApprovePayroll    = "approve_payroll"
	// ApprovePeriodClose approves or sends back a month's close.
	ApprovePeriodClose = "approve_period_close"
	// ApproveJournal posts a drafted journal entry.
	ApproveJournal = "approve_journal"
)

// SoDRecord identifies the maker of the original PO, bill, request, document
// version or payroll run. Load both fields from the persisted source record.
type SoDRecord struct {
	CreatedBy                string
	SpecialistReviewRequired bool // payroll_runs.specialist_review_required
}

// CheckSoD checks maker/checker independence in addition to module and scope.
func (a Actor) CheckSoD(action string, record SoDRecord, now time.Time) error {
	if err := a.Validate(now); err != nil {
		return err
	}
	switch action {
	case ReceiveGRN, ReleasePayment, ApproveRequest, ApproveDMSVersion, ApprovePayroll, ApprovePeriodClose, ApproveJournal:
	default:
		return ErrForbidden
	}
	maker, err := uuid.Parse(record.CreatedBy)
	if err != nil || maker == uuid.Nil || maker == uuid.MustParse(a.userID) || a.auditor {
		return ErrForbidden
	}
	if action == ApprovePayroll && record.SpecialistReviewRequired {
		for _, g := range a.grants {
			switch g.RoleKey {
			case "hr_manager", "acct_manager", "grp_cfo":
				return nil
			}
		}
		return ErrForbidden
	}
	return nil
}
