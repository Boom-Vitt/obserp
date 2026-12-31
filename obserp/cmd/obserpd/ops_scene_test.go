package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// The fixture's scene counts follow scene_counts' rights: a count the caller may not see is absent, never zero.
func TestFixtureSceneCountsFollowTheCallersRights(t *testing.T) {
	t.Parallel()
	now := time.Now()
	counts := func(role erpwire.Role, roleKey, perms, sites, departments string) map[string]json.RawMessage {
		t.Helper()
		grants := strings.Fields(perms)
		actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: fixtureKBEmployeeID, SessionID: "s", Assurance: erpwire.AAL1,
			ExpiresAt: now.Add(time.Hour), FactorStateKnown: true}, erpwire.Membership{UserID: fixtureKBEmployeeID, OrgID: fixtureOrgID,
			Role: role, Permissions: grants, RoleGrants: []erpwire.RoleGrant{{RoleKey: roleKey, Permissions: grants,
				SiteCodes: strings.Fields(sites), DepartmentCodes: strings.Fields(departments)}}}, false, now)
		if err != nil {
			t.Fatalf("%s: bind actor: %v", roleKey, err)
		}
		raw, err := (&memoryERPTx{store: &memoryERPStore{}, actor: actor}).fixtureSceneCounts()
		var out map[string]json.RawMessage
		if err != nil || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("%s: %v %s", roleKey, err, raw)
		}
		return out
	}
	for _, c := range []struct {
		role                  erpwire.Role
		roleKey, perms, sites string
		want                  []string
	}{
		{erpwire.Member, "member", "dashboard:access assistant:access documents:access", "", []string{"ai_conversations_today", "holiday_today"}},
		// In no live meeting: no people count.
		{erpwire.Member, "talk", "meetings:access chat:access", "", []string{"chat_unread", "holiday_today", "meetings_live", "meetings_today", "reminders_today"}},
		{erpwire.Member, "pos_clinic_desk", "clinic:access clinic:create clinic:edit", "", []string{"exam_rooms", "exam_rooms_booked", "holiday_today"}},
		{erpwire.Member, "accountant", "finance:access finance:create finance:edit", "", []string{"budget_use", "holiday_today"}},
		// No organisation-wide AI conversation count, not even for an admin.
		{erpwire.Admin, "admin", "dashboard:access", "", []string{"budget_use", "holiday_today", "security_events_24h"}},
		// An admin hosts every meeting.
		{erpwire.Admin, "admin", "meetings:access", "", []string{"budget_use", "holiday_today", "meeting_people", "meetings_live", "meetings_today", "security_events_24h"}},
	} {
		if got := slices.Sorted(maps.Keys(counts(c.role, c.roleKey, c.perms, c.sites, ""))); !slices.Equal(got, c.want) {
			t.Errorf("%s holding %s got %v, want %v", c.roleKey, c.perms, got, c.want)
		}
	}
	// The break-glass event counts only with records access.
	if with, without := counts(erpwire.Admin, "admin", "records:access", "", "")["security_events_24h"], counts(erpwire.Admin, "admin", "dashboard:access", "", "")["security_events_24h"]; string(with) != "6" || string(without) != "5" {
		t.Errorf("security events with records access %s, without %s; want 6 and 5", with, without)
	}
	// Budget use follows budget_read: an admin reads every department, a desk bound to a site and a department that
	// department only, an unbound desk none.
	for _, c := range []struct {
		role                               erpwire.Role
		roleKey, perms, sites, departments string
		want                               string
	}{
		{erpwire.Admin, "admin", "dashboard:access", "", "", "[38,64,91]"},
		{erpwire.Member, "site_exec", "finance:access finance:approve", "00000", "LAB", "[64]"},
		{erpwire.Member, "accountant", "finance:access finance:create finance:edit", "", "", "[]"},
	} {
		if got := string(counts(c.role, c.roleKey, c.perms, c.sites, c.departments)["budget_use"]); got != c.want {
			t.Errorf("%s bound to %q %q: budget use %s, want %s", c.roleKey, c.sites, c.departments, got, c.want)
		}
	}
}

// The hospital scene's counts route on the memory fixture: only counts, a holiday answer and budget percentages, never
// an id or an email. The fixture owner is the workspace's owner, bound to its sites: it gets the owner's counts but no
// organisation-wide module count and no count of other people's AI conversations. The employee is base staff and gets
// neither.
func TestOpsSceneReturnsOnlyCountsTheCallerMaySee(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 20 * time.Second}
	owner := []string{"security_events_24h", "budget_use"}
	for _, c := range []struct {
		email     string
		has, none []string
	}{
		{fixtureEmail, owner, []string{"meetings_today", "meeting_people", "exam_rooms", "ai_conversations_today_org"}},
		{fixtureKBEmployeeEmail, nil, append([]string{"meetings_today", "meeting_people", "exam_rooms"}, owner...)},
	} {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ops/scene", nil, kbLogin(t, ts, client, c.email))
		body := readAllClose(t, res)
		var out map[string]json.RawMessage
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
			t.Fatalf("%s: status=%d body=%s", c.email, res.StatusCode, body)
		}
		if string(out["holiday_today"]) != "false" || regexp.MustCompile(`@|[0-9a-f]{8}-[0-9a-f]{4}`).Match(body) {
			t.Fatalf("%s: the body carries more than counts: %s", c.email, body)
		}
		for key, value := range out {
			if strings.Contains(string(value), `"`) {
				t.Fatalf("%s: %s holds text, not a count: %s", c.email, key, body)
			}
		}
		for _, key := range c.has {
			if _, ok := out[key]; !ok {
				t.Fatalf("%s: no %s: %s", c.email, key, body)
			}
		}
		for _, key := range c.none {
			if _, ok := out[key]; ok {
				t.Fatalf("%s: got %s without the right: %s", c.email, key, body)
			}
		}
	}
}
