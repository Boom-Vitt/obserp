package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// list_team_activity carries the size of the whole roster the caller can see, so the model never counts the page.
func TestListTeamActivityCarriesTheVisibleRosterTotal(t *testing.T) {
	store := newMemoryERPStoreForPack(newMemoryAuthStore("x"), "", fixturePackHospital)
	rt := &daemonRuntime{erpStore: store}
	var tracker agent.TaintTracker
	call := func(actor erpwire.Actor) (int64, int) {
		t.Helper()
		raw, _, _, ok := rt.executeAgentTool(t.Context(), nil, actor, &tracker, nil, time.Now(), "list_team_activity", `{}`)
		var p struct {
			Counts struct {
				Employees *int64 `json:"employees"`
			} `json:"all_counts"`
			Rows []map[string]any `json:"employees"`
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil || !ok || p.Counts.Employees == nil {
			t.Fatalf("list_team_activity ok=%v err=%v: %.300s", ok, err, raw)
		}
		return *p.Counts.Employees, len(p.Rows)
	}
	if desc := executiveAgentToolSpecs["list_team_activity"].Description; !strings.Contains(desc, "all_counts") {
		t.Fatalf("description does not say the result carries all_counts: %q", desc)
	}

	all := store.tables["employees"]
	perms := "hr:access pos:access appointments:access"
	total, page := call(toolActor(t, erpwire.Owner, "owner", perms))
	if total != int64(len(all)) || page >= len(all) {
		t.Fatalf("owner total=%d page=%d, want total %d over a shorter page", total, page, len(all))
	}

	// A branch-bound reader's total is the rows its scope allows, not the organisation's.
	site := all[0]["home_branch"].(string)
	var inSite int64
	for _, r := range all {
		if r["home_branch"] == site || r["home_branch"] == nil {
			inSite++
		}
	}
	bound := mustFrontierActor(t, "33333333-3333-4333-8333-333333333333", fixtureOrgID, fixtureOrgName, erpwire.Member,
		erpwire.RoleGrant{RoleKey: "hr_manager", Permissions: strings.Fields(perms), SiteCodes: []string{site}})
	if got, _ := call(bound); got != inSite || got >= total {
		t.Fatalf("branch-bound total=%d, want %d (< %d)", got, inSite, total)
	}
}

// A long roster must not push the totals out of a truncated result: they are the first thing the model reads.
func TestListTeamActivityTotalsSurviveTruncation(t *testing.T) {
	store := newMemoryERPStoreForPack(newMemoryAuthStore("x"), "", fixturePackHospital)
	for _, r := range store.tables["employees"] {
		r["full_name"] = strings.Repeat("ก", 120)
	}
	rt := &daemonRuntime{erpStore: store}
	var tracker agent.TaintTracker
	raw, _, _, _ := rt.executeAgentTool(t.Context(), nil, toolActor(t, erpwire.Owner, "owner", "hr:access pos:access appointments:access"),
		&tracker, nil, time.Now(), "list_team_activity", `{}`)
	if !strings.Contains(raw, `truncated`) || !strings.Contains(raw, `all_counts`) || strings.Index(raw, `all_counts`) > 400 {
		t.Fatalf("totals are not at the head of a truncated result: %.500s", raw)
	}
}
