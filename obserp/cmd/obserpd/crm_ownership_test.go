package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/commercial"
	"github.com/google/uuid"
)

var crmOwnershipNow = time.Date(2026, 12, 3, 3, 0, 0, 0, time.UTC) // 10:00 Asia/Bangkok

// Permission sets from the role matrix in 20261231000100_erp_crm_29roles_rbac_sod_rag_acl.sql.
var crmTestUsers = map[string]struct {
	id    string
	perms string
}{
	"sales_a":     {"a1111111-1111-4111-8111-111111111111", "clients:RCE deals:RCE quotes:RCE crm_inbox:RC products:R"},
	"sales_b":     {"b2222222-2222-4222-8222-222222222222", "clients:RCE deals:RCE quotes:RCE crm_inbox:RC products:R"},
	"telesale_a":  {"c3333333-3333-4333-8333-333333333333", "telesale:RCE clients:RCE deals:RCE quotes:RC crm_inbox:R"},
	"telesale_b":  {"d4444444-4444-4444-8444-444444444444", "telesale:RCE clients:RCE deals:RCE quotes:RC crm_inbox:R"},
	"crm_manager": {"e5555555-5555-4555-8555-555555555555", "crm_inbox:RCEA clients:RCEA deals:RCEA telesale:RCEA quotes:RCEA"},
	"owner":       {"f6666666-6666-4666-8666-666666666666", "crm_inbox:RCEA"},
}

func crmTestActor(t *testing.T, name string) erpwire.Actor {
	t.Helper()
	u, ok := crmTestUsers[name]
	if !ok {
		t.Fatalf("unknown test user %q", name)
	}
	actions := map[byte]string{'R': "access", 'C': "create", 'E': "edit", 'A': "approve"}
	var perms []string
	for _, spec := range strings.Fields(u.perms) {
		module, codes, _ := strings.Cut(spec, ":")
		for i := range len(codes) {
			perms = append(perms, module+":"+actions[codes[i]])
		}
	}
	role := erpwire.Member
	if name == "owner" {
		role = erpwire.Owner
	}
	actor, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: u.id, Assurance: erpwire.AAL1, ExpiresAt: crmOwnershipNow.Add(24 * time.Hour), FactorStateKnown: true},
		erpwire.Membership{UserID: u.id, OrgID: fixtureOrgID, Role: role, Permissions: perms, RoleGrants: []erpwire.RoleGrant{{RoleKey: name, Permissions: perms, SiteCodes: []string{"BKK-1"}}}}, false, crmOwnershipNow)
	if err != nil {
		t.Fatal(err)
	}
	return actor
}

type crmCall func(user, method, path string, body any) (int, map[string]any)

func newCRMOwnershipHarness(t *testing.T) crmCall {
	t.Helper()
	store := newMemoryERPStore(newMemoryAuthStore(""), "")
	h := commercial.NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), crmTestActor(t, r.Header.Get("X-Test-Actor")), nil
	}, func() time.Time { return crmOwnershipNow })
	return func(user, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("X-Test-Actor", user)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
}

func crmItemFields(t *testing.T, out map[string]any, field string) []string {
	t.Helper()
	items, _ := out["items"].([]any)
	var got []string
	for _, it := range items {
		row, _ := it.(map[string]any)
		got = append(got, stringValue(row[field]))
	}
	return got
}

func crmCreatedID(t *testing.T) func(int, map[string]any) string {
	return func(code int, out map[string]any) string {
		t.Helper()
		item, _ := out["item"].(map[string]any)
		if code != http.StatusCreated || stringValue(item["id"]) == "" {
			t.Fatalf("create failed: %d %v", code, out)
		}
		return stringValue(item["id"])
	}
}

func TestCommercialOwnershipDealsAndClients(t *testing.T) {
	t.Parallel()
	call := newCRMOwnershipHarness(t)
	idA := crmCreatedID(t)(call("sales_a", http.MethodPost, "/api/v2/commercial/deals", map[string]any{"title": "Deal A", "value_satang": 100, "owner_name": "A"}))
	idB := crmCreatedID(t)(call("sales_b", http.MethodPost, "/api/v2/commercial/deals", map[string]any{"title": "Deal B", "value_satang": 200, "owner_name": "B"}))

	// The fixture deal d1 has no owner: it is the shared unassigned queue.
	_, out := call("sales_a", http.MethodGet, "/api/v2/commercial/deals", nil)
	if got := strings.Join(crmItemFields(t, out, "title"), "|"); !strings.Contains(got, "Deal A") || strings.Contains(got, "Deal B") || !strings.Contains(got, "Multi-branch POS Rollout") {
		t.Fatalf("sales_a deals = %q, want own + unassigned only", got)
	}
	if code, _ := call("sales_a", http.MethodPatch, "/api/v2/commercial/deals", map[string]any{"id": idB, "stage": "won"}); code != http.StatusNotFound {
		t.Fatalf("sales_a edited sales_b deal: %d", code)
	}
	if code, _ := call("sales_a", http.MethodPatch, "/api/v2/commercial/deals", map[string]any{"id": idA, "owner_user_id": crmTestUsers["sales_b"].id}); code != http.StatusForbidden {
		t.Fatalf("sales_a handed a deal to sales_b: %d", code)
	}
	_, out = call("crm_manager", http.MethodGet, "/api/v2/commercial/deals", nil)
	if got := strings.Join(crmItemFields(t, out, "title"), "|"); !strings.Contains(got, "Deal A") || !strings.Contains(got, "Deal B") {
		t.Fatalf("crm_manager deals = %q, want both sellers", got)
	}
	_, out = call("crm_manager", http.MethodGet, "/api/v2/commercial/deals", nil)
	for _, it := range out["items"].([]any) {
		if row := it.(map[string]any); row["id"] == idB && row["stage"] != "lead" {
			t.Fatalf("rejected edit changed sales_b deal: %v", row)
		}
	}

	// A seller claims an unassigned lead; it then leaves the other seller's view.
	if code, out := call("sales_a", http.MethodPatch, "/api/v2/commercial/deals", map[string]any{"id": "d1", "owner_user_id": ""}); code != http.StatusOK {
		t.Fatalf("sales_a claim unassigned: %d %v", code, out)
	}
	_, out = call("sales_b", http.MethodGet, "/api/v2/commercial/deals", nil)
	if got := strings.Join(crmItemFields(t, out, "title"), "|"); got != "Deal B" {
		t.Fatalf("sales_b deals after claim = %q", got)
	}
	// The manager reassigns across the team.
	if code, out := call("crm_manager", http.MethodPatch, "/api/v2/commercial/deals", map[string]any{"id": idB, "owner_user_id": crmTestUsers["sales_a"].id, "stage": "proposal"}); code != http.StatusOK {
		t.Fatalf("crm_manager reassign: %d %v", code, out)
	}
	_, out = call("sales_a", http.MethodGet, "/api/v2/commercial/deals", nil)
	if got := strings.Join(crmItemFields(t, out, "title"), "|"); !strings.Contains(got, "Deal B") {
		t.Fatalf("sales_a did not receive reassigned deal: %q", got)
	}

	crmCreatedID(t)(call("sales_a", http.MethodPost, "/api/v2/commercial/clients", map[string]any{"name": "Client of A", "phone": "0812345678", "site_code": "BKK-1"}))
	if code, _ := call("sales_a", http.MethodPost, "/api/v2/commercial/clients", map[string]any{"name": "Bad site", "phone": "0812345678", "site_code": "../x"}); code != http.StatusBadRequest {
		t.Fatalf("invalid site_code accepted: %d", code)
	}
	_, out = call("sales_b", http.MethodGet, "/api/v2/commercial/clients", nil)
	if got := strings.Join(crmItemFields(t, out, "name"), "|"); strings.Contains(got, "Client of A") || !strings.Contains(got, "Siam Artisan Coffee") {
		t.Fatalf("sales_b clients = %q", got)
	}
	_, out = call("crm_manager", http.MethodGet, "/api/v2/commercial/clients", nil)
	if got := strings.Join(crmItemFields(t, out, "name"), "|"); !strings.Contains(got, "Client of A") {
		t.Fatalf("crm_manager clients = %q", got)
	}
}

func TestTelesaleQueueOwnershipAndDispositions(t *testing.T) {
	t.Parallel()
	call := newCRMOwnershipHarness(t)
	const contactA, contactB, contactC = "f0000000-0000-4000-8000-00000000000a", "f0000000-0000-4000-8000-00000000000b", "f0000000-0000-4000-8000-00000000000c"
	assign := func(user, contact, agent string) (int, map[string]any) {
		return call(user, http.MethodPost, "/api/v2/commercial/telesale?view=queue", map[string]any{"contact_id": contact, "agent_id": agent, "priority": 10})
	}
	itemA := crmCreatedID(t)(assign("crm_manager", contactA, crmTestUsers["telesale_a"].id))
	itemB := crmCreatedID(t)(assign("crm_manager", contactB, crmTestUsers["telesale_b"].id))
	itemC := crmCreatedID(t)(assign("telesale_a", contactC, ""))
	if code, _ := assign("telesale_a", contactB, crmTestUsers["telesale_b"].id); code != http.StatusForbidden {
		t.Fatalf("telesale_a assigned work to telesale_b: %d", code)
	}

	queue := func(user, date string) []string {
		path := "/api/v2/commercial/telesale?view=queue"
		if date != "" {
			path += "&date=" + date
		}
		code, out := call(user, http.MethodGet, path, nil)
		if code != http.StatusOK {
			t.Fatalf("%s queue: %d %v", user, code, out)
		}
		return crmItemFields(t, out, "id")
	}
	if got := queue("telesale_a", ""); strings.Join(got, ",") != itemA+","+itemC && strings.Join(got, ",") != itemC+","+itemA {
		t.Fatalf("telesale_a queue = %v", got)
	}
	if got := queue("telesale_b", ""); len(got) != 1 || got[0] != itemB {
		t.Fatalf("telesale_b queue = %v, must not include telesale_a's", got)
	}
	if got := queue("crm_manager", ""); len(got) != 3 {
		t.Fatalf("crm_manager queue = %v, want the whole team", got)
	}

	logCall := func(user string, body map[string]any) (int, map[string]any) {
		return call(user, http.MethodPost, "/api/v2/commercial/telesale", body)
	}
	if code, _ := logCall("telesale_a", map[string]any{"queue_id": itemB, "number": "0811111111", "disposition": "no_answer"}); code != http.StatusNotFound {
		t.Fatalf("telesale_a logged a call on telesale_b's lead: %d", code)
	}
	for _, bad := range []map[string]any{
		{"queue_id": itemA, "number": "0811111111", "disposition": "maybe"},
		{"queue_id": itemA, "number": "0811111111", "disposition": "callback"},
		{"queue_id": itemA, "number": "0811111111", "disposition": "callback", "callback_at": "2026-12-02T03:00:00Z"},
		{"queue_id": itemA, "number": "0811111111", "disposition": "declined", "callback_at": "2026-12-04T03:00:00Z"},
		{"queue_id": itemA, "number": "", "disposition": "no_answer"},
	} {
		if code, _ := logCall("telesale_a", bad); code != http.StatusBadRequest {
			t.Fatalf("bad disposition %v accepted: %d", bad, code)
		}
	}

	// Callback moves the lead to tomorrow's list.
	code, out := logCall("telesale_a", map[string]any{"queue_id": itemA, "number": "0811111111", "disposition": "callback", "callback_at": "2026-12-04T03:00:00Z"})
	if item, _ := out["item"].(map[string]any); code != http.StatusCreated || item["outcome"] != "callback" || item["follow_up_at"] != "2026-12-04T03:00:00Z" {
		t.Fatalf("callback: %d %v", code, out)
	}
	if got := queue("telesale_a", ""); len(got) != 1 || got[0] != itemC {
		t.Fatalf("today after callback = %v", got)
	}
	if got := queue("telesale_a", "2026-12-04"); len(got) != 2 {
		t.Fatalf("tomorrow's list = %v, want the callback back", got)
	}
	// PDPA opt-out closes the lead.
	code, out = logCall("telesale_a", map[string]any{"queue_id": itemC, "number": "0822222222", "disposition": "do_not_contact"})
	if item, _ := out["item"].(map[string]any); code != http.StatusCreated || item["outcome"] != "dnc" {
		t.Fatalf("do_not_contact: %d %v", code, out)
	}
	if code, _ := logCall("telesale_a", map[string]any{"queue_id": itemC, "number": "0822222222", "disposition": "no_answer"}); code != http.StatusNotFound {
		t.Fatalf("closed lead accepted another call: %d", code)
	}
	if got := queue("telesale_a", "2026-12-04"); len(got) != 1 || got[0] != itemA {
		t.Fatalf("after opt-out = %v", got)
	}

	callLeads := func(user string) string {
		_, out := call(user, http.MethodGet, "/api/v2/commercial/telesale", nil)
		return strings.Join(crmItemFields(t, out, "lead_name"), "|")
	}
	if got := callLeads("telesale_b"); strings.Contains(got, "0811111111") {
		t.Fatalf("telesale_b sees telesale_a's calls: %q", got)
	}
	if got := callLeads("crm_manager"); !strings.Contains(got, "0811111111") || !strings.Contains(got, "0822222222") {
		t.Fatalf("crm_manager calls = %q", got)
	}
}

func TestCRMInboxThreadOwnership(t *testing.T) {
	t.Parallel()
	rt, call, _ := newInboxTestRuntime(t)
	s := rt.memInbox
	s.threads[fixtureOrgID] = map[string]*memInboxThread{}
	threads := map[string]string{}
	for _, spec := range []struct{ name, owner string }{{"mine", "sales_a"}, {"theirs", "sales_b"}, {"queue", ""}} {
		id := uuid.NewString()
		owner := ""
		if spec.owner != "" {
			owner = crmTestUsers[spec.owner].id
		}
		s.threads[fixtureOrgID][id] = &memInboxThread{ID: id, OrgID: fixtureOrgID, Title: spec.name, Status: "open", UpdatedAt: crmOwnershipNow, AssignedTo: owner}
		identity := &memInboxIdentity{ID: uuid.NewString(), OrgID: fixtureOrgID, ConnectionID: uuid.NewString(), ThreadID: id, UserID: "U-" + spec.name, ConversationID: "U-" + spec.name}
		s.identities[id] = map[string]*memInboxIdentity{identity.ID: identity}
		threads[spec.name] = id
		threads[spec.name+"_identity"] = identity.ID
	}
	titles := func(user string) string {
		code, out := call(user, http.MethodGet, "/api/v2/commercial/inbox/overview", nil, nil)
		if code != http.StatusOK {
			t.Fatalf("%s overview: %d %v", user, code, out)
		}
		var got []string
		for _, it := range out["threads"].([]any) {
			got = append(got, it.(map[string]any)["title"].(string))
		}
		slices.Sort(got)
		return strings.Join(got, ",")
	}
	if got := titles("sales_a"); got != "mine,queue" {
		t.Fatalf("sales_a threads = %q", got)
	}
	if got := titles("crm_manager"); got != "mine,queue,theirs" {
		t.Fatalf("crm_manager threads = %q", got)
	}
	if code, _ := call("sales_a", http.MethodGet, "/api/v2/commercial/inbox/thread?thread_id="+threads["theirs"], nil, nil); code != http.StatusNotFound {
		t.Fatalf("sales_a opened sales_b thread: %d", code)
	}
	if code, _ := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "note", "thread_id": threads["theirs"], "body": "x"}, nil); code != http.StatusBadRequest {
		t.Fatalf("sales_a noted on sales_b thread: %d", code)
	}
	if code, _ := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/send", map[string]any{"thread_id": threads["theirs"], "identity_id": threads["theirs_identity"], "body": "hi"}, nil); code != http.StatusNotFound {
		t.Fatalf("sales_a replied on sales_b thread: %d", code)
	}
	if code, _ := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "update", "thread_id": threads["mine"], "status": "open", "assigned_to": crmTestUsers["sales_b"].id}, nil); code != http.StatusForbidden {
		t.Fatalf("sales_a handed a thread to sales_b: %d", code)
	}
	if code, out := call("sales_a", http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "update", "thread_id": threads["queue"], "status": "open", "assigned_to": crmTestUsers["sales_a"].id}, nil); code != http.StatusOK {
		t.Fatalf("sales_a claim from queue: %d %v", code, out)
	}
	if got := titles("sales_b"); got != "theirs" {
		t.Fatalf("sales_b threads after claim = %q", got)
	}
	if code, out := call("crm_manager", http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "update", "thread_id": threads["mine"], "status": "pending", "assigned_to": crmTestUsers["sales_b"].id}, nil); code != http.StatusOK {
		t.Fatalf("crm_manager reassign: %d %v", code, out)
	}
	if got := titles("sales_b"); got != "mine,theirs" {
		t.Fatalf("sales_b threads after reassign = %q", got)
	}
}
