package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// The fixture's flows follow recent_flows' desk rule: other people's rows need an unbound edit or approve grant from a
// role other than base staff, and on the assistant an owner or admin role. The fixture's rows have no actor.
func TestFixtureFlowsNeedADeskRight(t *testing.T) {
	t.Parallel()
	now := time.Now()
	modules := func(role erpwire.Role, roleKey, perms string) []string {
		t.Helper()
		keys := strings.Fields(perms)
		actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: fixtureKBEmployeeID, SessionID: "s", Assurance: erpwire.AAL1,
			ExpiresAt: now.Add(time.Hour), FactorStateKnown: true}, erpwire.Membership{UserID: fixtureKBEmployeeID, OrgID: fixtureOrgID,
			Role: role, Permissions: keys, RoleGrants: []erpwire.RoleGrant{{RoleKey: roleKey, Permissions: keys}}}, false, now)
		if err != nil {
			t.Fatalf("%s: bind actor: %v", roleKey, err)
		}
		raw, err := (&memoryERPTx{store: &memoryERPStore{}, actor: actor}).fixtureFlows()
		var out struct{ Flows []struct{ Module string } }
		if err != nil || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("%s: %v %s", roleKey, err, raw)
		}
		got := []string{}
		for _, f := range out.Flows {
			if !slices.Contains(got, f.Module) {
				got = append(got, f.Module)
			}
		}
		return got
	}
	for _, c := range []struct {
		role           erpwire.Role
		roleKey, perms string
		want           []string
	}{
		{erpwire.Member, "member", "expenses:access expenses:edit expenses:approve assistant:access assistant:approve", nil},
		{erpwire.Member, "dept_requester", "expenses:access expenses:create", nil},
		{erpwire.Member, "ap_accountant", "expenses:access expenses:create expenses:edit", []string{"expenses"}},
		{erpwire.Member, "sales", "assistant:access assistant:approve", nil},
		{erpwire.Admin, "admin", "assistant:access assistant:approve", []string{"assistant"}},
	} {
		if got := modules(c.role, c.roleKey, c.perms); !slices.Equal(got, c.want) {
			t.Errorf("%s holding %s got flows for %v, want %v", c.roleKey, c.perms, got, c.want)
		}
	}
}

// The hospital scene's flows route on the memory fixture: the body holds only the window, the cap and each flow's
// module, kind, action and time, plus whether the caller holds an HR role. The fixture owner is bound to its sites, so
// audit rows, which carry no site, give it none. The employee is base staff, who sees only its own rows: the fixture's
// rows have no actor, so it gets none, and no HR role.
func TestOpsFlowsReturnOnlyTheCallersModules(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 20 * time.Second}
	modules := func(email string, hrRole bool) []string {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ops/flows", nil, kbLogin(t, ts, client, email))
		body := readAllClose(t, res)
		var out map[string]json.RawMessage
		var flows []map[string]string
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || json.Unmarshal(out["flows"], &flows) != nil {
			t.Fatalf("%s: status=%d body=%s", email, res.StatusCode, body)
		}
		if keys := slices.Sorted(maps.Keys(out)); !slices.Equal(keys, []string{"cap", "flows", "hr_role", "window_days"}) ||
			regexp.MustCompile(`@|[0-9a-f]{8}-[0-9a-f]{4}`).Match(body) {
			t.Fatalf("%s: the body carries more than the window, cap, HR role answer and flows: %s", email, body)
		}
		if got := string(out["hr_role"]); got != strconv.FormatBool(hrRole) {
			t.Fatalf("%s: hr_role = %s, want %t", email, got, hrRole)
		}
		got := []string{}
		for _, f := range flows {
			if keys := slices.Sorted(maps.Keys(f)); !slices.Equal(keys, []string{"action", "at", "kind", "module"}) {
				t.Fatalf("%s: flow %v holds more than module, kind, action and time", email, f)
			}
			if !slices.Contains(got, f["module"]) {
				got = append(got, f["module"])
			}
		}
		return got
	}
	if got := modules(fixtureEmail, true); len(got) != 0 {
		t.Fatalf("the branch-bound fixture owner got flows for %v", got)
	}
	if got := modules(fixtureKBEmployeeEmail, false); len(got) != 0 {
		t.Fatalf("the base staff employee got other people's flows for %v", got)
	}
}
