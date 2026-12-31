package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

// Every chat tool shows a Thai chip label in the SPA; an unlabelled tool shows its raw name.
func TestAgentToolsHaveThaiChipLabels(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../ui/src/components/ai/streamClient.ts")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	// An AGENT_TOOL_LABELS key (two-space indent); its type makes th and en required.
	for _, name := range slices.Sorted(maps.Keys(executiveAgentToolSpecs)) {
		if !strings.Contains(src, "\n  "+name+": {") {
			t.Errorf("chat tool %s has no Thai label in AGENT_TOOL_LABELS", name)
		}
	}
}

// Every registered chat tool declares the grants that open it; a new tool without one fails here.
func TestAgentToolAccessCoversEveryTool(t *testing.T) {
	t.Parallel()
	for _, name := range slices.Sorted(maps.Keys(executiveAgentToolSpecs)) {
		grants := agentToolAccess[name]
		if len(grants) == 0 {
			t.Errorf("chat tool %s declares no access in agentToolAccess", name)
		}
		for _, g := range grants {
			module, action, _ := strings.Cut(g, ":")
			if g != dataFactoryAccess && (module == "" || !slices.Contains([]string{"access", "create", "edit", "approve", "delete"}, action)) {
				t.Errorf("chat tool %s: grant %q is not module:action", name, g)
			}
		}
	}
	for name := range agentToolAccess {
		if _, ok := executiveAgentToolSpecs[name]; !ok {
			t.Errorf("agentToolAccess names %s, which is not a registered tool", name)
		}
	}
	var spec struct {
		Properties struct {
			ActionType struct {
				Enum []string `json:"enum"`
			} `json:"action_type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(executiveAgentToolSpecs["propose_erp_action"].Parameters, &spec); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(proposalActionAccess)); !slices.Equal(got, slices.Sorted(slices.Values(spec.Properties.ActionType.Enum))) {
		t.Fatalf("proposalActionAccess covers %v, the tool offers %v", got, spec.Properties.ActionType.Enum)
	}
}

func toolActor(t *testing.T, role erpwire.Role, roleKey, perms string) erpwire.Actor {
	t.Helper()
	return mustFrontierActor(t, uuid.NewString(), fixtureOrgID, fixtureOrgName, role,
		erpwire.RoleGrant{RoleKey: roleKey, Permissions: strings.Fields(perms)})
}

// The offer and the call use one check: a tool is offered exactly when the grants allow it, a role key adds or
// removes nothing beyond those grants, and a tool left out of the offer is refused when called by name.
func TestAgentToolsFollowModuleAccessOnly(t *testing.T) {
	t.Parallel()
	rt := &daemonRuntime{env: daemonEnv{Hospital: "1"}}
	assistant := []string{"check_gworkspace_dlp", "forget_memory", "get_dynamic_orm_overview", "propose_reminder", "recall_memory", "save_memory",
		"search_hospital_sop", "search_knowledge_rag", "think"}
	with := func(extra ...string) []string {
		return slices.Sorted(slices.Values(append(slices.Clone(assistant), extra...)))
	}
	for _, tc := range []struct {
		name  string
		actor erpwire.Actor
		want  []string
	}{
		{"no grants", toolActor(t, erpwire.Member, "member", ""), nil},
		{"plain staff", toolActor(t, erpwire.Member, "member", "assistant:access dashboard:access leave:access"), with()},
		{"owner role, staff grants", toolActor(t, erpwire.Owner, "owner", "assistant:access"), with()},
		{"dpo catalog role", toolActor(t, erpwire.Member, "dpo", "assistant:access privacy:access audit:access"), with()},
		{"hr catalog role", toolActor(t, erpwire.Member, "hr", "assistant:access hr:access hr:create"),
			with("get_erp_suite_overview", "list_team_activity")}, // leave needs hr:edit or hr:approve
		{"sales", toolActor(t, erpwire.Member, "sales", "assistant:access clients:access crm_inbox:access deals:access"),
			with("observe_crm_inbox", "observe_sales_team")},
		{"finance", toolActor(t, erpwire.Member, "accountant", "assistant:access finance:access expenses:access"),
			with("get_erp_suite_overview", "get_finance_overview", "list_expenses", "list_invoices")},
		{"inventory clerk who files tickets", toolActor(t, erpwire.Member, "warehouse", "assistant:access inventory:access tickets:access tickets:create"),
			with("get_erp_suite_overview", "list_inventory_products", "propose_erp_action")},
		{"hospital finance", toolActor(t, erpwire.Member, "grp_cfo", "assistant:access hospital_finance:access"), with("get_hospital_overview")},
		{"owner", mustFrontierActor(t, uuid.NewString(), fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant()),
			with("get_erp_suite_overview", "get_finance_overview", "get_hospital_overview", "list_expenses", "list_inventory_products",
				"list_invoices", "list_leave_requests", "list_purchase_orders", "list_purchase_requisitions", "list_team_activity",
				"list_vendors", "observe_crm_inbox", "observe_sales_team", "propose_erp_action")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := rt.availableAgentToolNames(t.Context(), nil, tc.actor)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("offered %v\nwant    %v", got, tc.want)
			}
			for name := range executiveAgentToolSpecs {
				if slices.Contains(got, name) {
					continue
				}
				var tracker agent.TaintTracker
				res, reason, _, ok := rt.executeAgentTool(t.Context(), nil, tc.actor, &tracker, nil, time.Now(), name, `{}`)
				want := `{"error":"role_unauthorized"}`
				if financeAgentTools[name] { // main's Thai refusal, still no rows and no count
					want = boundedToolJSON(map[string]any{"error": "role_unauthorized", "message": financeToolRefusal})
				}
				if ok || reason != "role_unauthorized" || res != want {
					t.Fatalf("%s called by name: ok=%v reason=%q %s", name, ok, reason, res)
				}
			}
		})
	}
}

// A staged write needs the target module's action, not only the tool: a ticket filer cannot draft a journal entry.
func TestProposeERPActionChecksTheTargetModule(t *testing.T) {
	t.Parallel()
	rt := &daemonRuntime{}
	clerk := toolActor(t, erpwire.Member, "warehouse", "assistant:access tickets:access tickets:create")
	var tracker agent.TaintTracker
	_, code, _ := rt.stageERPActionProposal(clerk, &tracker, false, false, "draft_journal_entry",
		map[string]any{"date": "2026-02-12", "memo": "x", "lines": []any{}}, "ลงบัญชีค่าใช้จ่าย", time.Now())
	if code != "action_not_permitted" {
		t.Fatalf("journal entry by a ticket filer: %q", code)
	}
}

// Even if the offer were bypassed, a plain staff member calling the team-wide tools by name gets a refusal and no
// data, while the owner on the same daemon reads rows from each.
func TestPlainStaffTeamToolsByNameReturnNoData(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	staff := toolActor(t, erpwire.Member, "member", "assistant:access dashboard:access leave:access")
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	for _, name := range []string{"observe_crm_inbox", "observe_sales_team", "list_team_activity"} {
		var tracker agent.TaintTracker
		res, _, _, ok := rt.executeAgentTool(t.Context(), nil, staff, &tracker, nil, time.Now(), name, `{}`)
		if ok || res != `{"error":"role_unauthorized"}` {
			t.Fatalf("plain staff %s: ok=%v %s", name, ok, res)
		}
		ownerRes, _, _, ownerOK := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, time.Now(), name, `{}`)
		if !ownerOK || len(ownerRes) < 40 {
			t.Fatalf("owner %s: ok=%v %s", name, ownerOK, ownerRes)
		}
	}
}

// A reminder is the maker's own, so the assistant grant stages it; it never asks for a module write grant.
func TestReminderStagesOnTheAssistantGrant(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	now := time.Date(2026, 12, 7, 14, 14, 0, 0, bangkokTime)
	payload := map[string]any{"text": "ส่งรายงานเวร", "remind_at": "2026-12-08T09:00:00+07:00"}
	for _, c := range []struct {
		perms, want string
	}{{"assistant:access dashboard:access", ""}, {"dashboard:access leave:access", "action_not_permitted"}} {
		var tracker agent.TaintTracker
		_, code, _ := rt.stageERPActionProposal(toolActor(t, erpwire.Member, "member", c.perms), &tracker, false, false, "create_reminder", payload, "เตือน: ส่งรายงานเวร", now)
		if code != c.want {
			t.Fatalf("%s: code %q, want %q", c.perms, code, c.want)
		}
	}
}

// With a site selected, a tool the branch rule does not narrow says its figures are organization-wide; a narrowed
// tool, and any tool without a site, carries no such line.
func TestSiteModeMarksToolsThatStayOrgWide(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	bind := func(site string) erpwire.Actor { return siteOwner(t, site) }
	for _, tc := range []struct {
		site, tool string
		marked     bool
	}{
		{"00001", "observe_sales_team", true},
		{"00001", "list_team_activity", false},
		{"00001", "get_finance_overview", false}, // narrowed by row security; labelled not-all-branch (AU1c)
		{"00001", "list_invoices", false},
		{"00001", "list_inventory_products", false},
		{"00001", "list_purchase_orders", false},
		{"00001", "list_vendors", false},
		{"00001", "list_purchase_requisitions", true},
		{"00001", "list_leave_requests", false}, // narrowed through the employee's branch
		{"", "observe_sales_team", false},
	} {
		var tracker agent.TaintTracker
		res, _, _, ok := rt.executeAgentTool(t.Context(), nil, bind(tc.site), &tracker, nil, time.Now(), tc.tool, `{}`)
		var out map[string]any
		if !ok || json.Unmarshal([]byte(res), &out) != nil {
			t.Fatalf("site %q %s: ok=%v %s", tc.site, tc.tool, ok, res)
		}
		if marked := out["site_scope"] == siteScopeNote; marked != tc.marked || len(out) < 2 {
			t.Fatalf("site %q %s: site_scope marked=%v, want %v: %s", tc.site, tc.tool, marked, tc.marked, res)
		}
	}
}

// siteOwner is the fixture owner, with every module, signed in with site selected ("" for none).
func siteOwner(t *testing.T, site string) erpwire.Actor {
	t.Helper()
	now := time.Now().UTC()
	grant := ownerGrant()
	actor, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{SessionID: uuid.NewString(), UserID: fixtureUserID, Email: "site@example.invalid",
			Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true, HasVerifiedFactor: true},
		erpwire.Membership{UserID: fixtureUserID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Owner,
			OperatingSite: site, Permissions: grant.Permissions, RoleGrants: []erpwire.RoleGrant{grant}},
		false, now)
	if err != nil {
		t.Fatal(err)
	}
	if actor.SiteSelection().Site != site {
		t.Fatalf("site selection %q, want %q", actor.SiteSelection().Site, site)
	}
	return actor
}

// In site mode list_expenses keeps the caller's own head-office (00000) claims, matched on the session's user, and
// adds no one else's 00000 claim nor the caller's claim at another site. Without a site nothing changes.
func TestSiteModeListExpensesKeepsOwnHeadOfficeClaims(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	other := uuid.NewString()
	rt.memERP.mu.Lock() // the background KB indexer reads the tables under this lock
	for _, c := range []struct{ no, branch, employee string }{
		{"EXP-OWN-HQ", "00000", fixtureUserID}, {"EXP-OTHER-HQ", "00000", other},
		{"EXP-OWN-00002", "00002", fixtureUserID}, {"EXP-OTHER-00001", "00001", other},
	} {
		rt.memERP.tables["expenses"] = append(rt.memERP.tables["expenses"], erpwire.Row{"id": c.no, "org_id": fixtureOrgID,
			"claim_no": c.no, "category": "Synthetic", "status": "submitted", "branch_code": c.branch, "employee": c.employee,
			"subtotal_satang": int64(1000), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(1000)})
	}
	rt.memERP.mu.Unlock()
	claims := func(site string) []string {
		var tracker agent.TaintTracker
		res, _, _, ok := rt.executeAgentTool(t.Context(), nil, siteOwner(t, site), &tracker, nil, time.Now(), "list_expenses", `{"status":"all","limit":25}`)
		var out struct {
			Items []map[string]any `json:"items"`
		}
		if !ok || json.Unmarshal([]byte(res), &out) != nil {
			t.Fatalf("site %q list_expenses: ok=%v %s", site, ok, res)
		}
		var got []string
		for _, it := range out.Items {
			if _, has := it["branch_code"]; !has && it["claim_no"] != "EXP-2026-019" {
				t.Fatalf("site %q: row without branch_code: %v", site, it)
			}
			got = append(got, fmt.Sprint(it["claim_no"]))
		}
		slices.Sort(got)
		return got
	}
	if got, want := claims("00001"), []string{"EXP-2026-019", "EXP-OTHER-00001", "EXP-OWN-HQ"}; !slices.Equal(got, want) {
		t.Fatalf("site 00001 claims %v, want %v", got, want)
	}
	if got, want := claims(""), []string{"EXP-2026-019", "EXP-OTHER-00001", "EXP-OTHER-HQ", "EXP-OWN-00002", "EXP-OWN-HQ"}; !slices.Equal(got, want) {
		t.Fatalf("no site claims %v, want %v", got, want)
	}
}
