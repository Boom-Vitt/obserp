package main

import (
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

const customRolesPath = "/api/v2/workspace/custom-roles"

func TestCustomRolesGovernance(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	call := accountCaller(t, ts)
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	addBotTestMember(t, rt, "it@roles.local", "Staff-Role-2026!", "technology_ops", []string{"assistant:access"})
	it := loginUserForFrontier(t, ts.Client(), ts.URL, "it@roles.local", "Staff-Role-2026!")
	catalog := call(owner, "GET", customRolesPath, nil, 200)
	presets := catalog["presets"].([]any)
	if len(presets) != 4 || catalog["can_manage_all"] != true {
		t.Fatal(catalog)
	}
	tools := catalog["available_tools"].([]any)
	if len(tools) != len(executiveAgentToolSpecs)-len(hospitalAgentTools) {
		t.Fatal("catalog and registry differ")
	}
	for _, entry := range tools {
		tool := entry.(map[string]any)
		if _, ok := executiveAgentToolSpecs[tool["key"].(string)]; !ok || tool["label_th"] == "" || tool["label_en"] == "" || tool["group"] == "" {
			t.Fatal(tool)
		}
	}
	for _, entry := range presets {
		p := entry.(map[string]any)
		created := call(owner, "POST", customRolesPath, p, 201)["role"].(map[string]any)
		path := customRolesPath + "/" + created["id"].(string)
		call(owner, "PATCH", path, map[string]any{"name_en": "Custom name"}, 200)
		call(owner, "PATCH", path, map[string]any{"name_th": "HN 1234567890123"}, 400)
		call(owner, "PATCH", path, map[string]any{"allowed_tools": []string{"missing_tool"}}, 400)
		call(owner, "PATCH", path, map[string]any{"allowed_tabs": []string{"unknown"}}, 400)
		if p["category"] != "bot_only" {
			call(it, "PATCH", path, map[string]any{"category": "bot_only", "base_preset": "member", "allowed_tabs": []string{}}, 403)
			call(it, "DELETE", path, nil, 403)
			call(it, "POST", customRolesPath, p, 403)
		}
		call(owner, "DELETE", path, nil, 200)
	}
	audit := call(owner, "GET", "/api/v2/workspace/it-audit", nil, 200)["items"].([]any)
	if len(audit) != 12 {
		t.Fatalf("want 12 successful role mutations audited, got %d", len(audit))
	}
	rt.memERP.mu.Lock()
	delete(rt.memERP.tables, "workspace_it_policies")
	rt.memERP.mu.Unlock()
	call(it, "POST", customRolesPath, presets[0], 403)
}

func TestCustomRolesBotOnly(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), Env: env})
	call := accountCaller(t, ts)
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	perms := []string{"assistant:access", "finance:access"}
	uid := addBotTestMember(t, rt, "user@roles.local", "Staff-Role-2026!", "member", perms)
	user := loginUserForFrontier(t, ts.Client(), ts.URL, "user@roles.local", "Staff-Role-2026!")
	itID := addBotTestMember(t, rt, "it@roles.local", "Staff-Role-2026!", "technology_ops", []string{"assistant:access"})
	it := loginUserForFrontier(t, ts.Client(), ts.URL, "it@roles.local", "Staff-Role-2026!")
	const bots = "/api/v2/ai/bots"
	const accounts = "/api/v2/workspace/accounts"
	const session = "/api/auth/session"
	if _, ok := call(user, "GET", session, nil, 200)["custom_roles"]; ok {
		t.Fatal("unassigned member changed")
	}
	const ask = "/api/v2/ai/kb/ask"
	const threads = "/api/v2/ai/kb/conversations/"
	legacy := kbAsk(t, ts, ts.Client(), user, "leave policy", "").ConversationID
	defaults := map[string]string{}
	for _, v := range call(owner, "GET", bots, nil, 200)["items"].([]any) {
		b := v.(map[string]any)
		defaults[b["slug"].(string)] = b["id"].(string)
	}
	chosen, other := defaults["obserp-general"], defaults["knowledge-sop"]
	p := call(it, "GET", customRolesPath, nil, 200)["presets"].([]any)[0].(map[string]any)
	p["assigned_bot_ids"] = []string{chosen}
	p["allowed_tools"] = []string{"search_knowledge_rag", "list_expenses"}
	call(user, "POST", customRolesPath, p, 403)
	p["allowed_tabs"] = []string{"finance"}
	call(it, "POST", customRolesPath, p, 403)
	p["allowed_tabs"] = []string{}
	call(it, "POST", customRolesPath, p, 403)
	call(owner, "PATCH", "/api/v2/workspace/it-policy", map[string]bool{"it_can_create_staff_accounts": true}, 200)
	call(it, "POST", customRolesPath, p, 403)
	id := call(owner, "POST", customRolesPath, p, 201)["role"].(map[string]any)["id"].(string)
	assignment := map[string]any{"custom_role_ids": []string{id}}
	path := accounts + "/" + uid + "/custom-roles"
	for _, target := range []string{itID, fixtureUserID} {
		call(it, "PUT", accounts+"/"+target+"/custom-roles", assignment, 403)
	}
	call(it, "PUT", path, assignment, 403)
	call(owner, "PUT", path, assignment, 200)
	info := call(user, "GET", session, nil, 200)
	if roles := info["custom_roles"].([]any); len(roles) != 1 || roles[0].(map[string]any)["id"] != id {
		t.Fatal(roles)
	}
	if info["bot_only_mode"] != true || len(info["effective_tabs"].([]any)) != 0 || info["custom_role_label"] != p["name_th"] || !slices.Equal(info["effective_tools"].([]any), []any{"search_knowledge_rag"}) {
		t.Fatal(info)
	}
	list := call(user, "GET", bots, nil, 200)["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != chosen {
		t.Fatal(list)
	}
	call(user, "GET", bots+"/"+other, nil, 404)
	t.Run("admin grant is not admin membership", func(t *testing.T) {
		call := accountCaller(t, ts)
		memberID := addBotTestMember(t, rt, "grant@roles.local", "Staff-Role-2026!", "admin", perms)
		member := loginUserForFrontier(t, ts.Client(), ts.URL, "grant@roles.local", "Staff-Role-2026!")
		call(owner, "PUT", accounts+"/"+memberID+"/custom-roles", assignment, 200)
		if call(member, "GET", session, nil, 200)["bot_only_mode"] != true {
			t.Error("role grant bypassed bot-only mode")
		}
		call(member, "GET", bots+"/"+other, nil, 404)
	})
	t.Run("owner retains all tabs", func(t *testing.T) {
		call := accountCaller(t, ts)
		self := accounts + "/" + fixtureUserID + "/custom-roles"
		call(owner, "PUT", self, assignment, 200)
		info := call(owner, "GET", session, nil, 200)
		if _, limited := info["effective_tabs"]; limited || info["bot_only_mode"] != false || len(info["custom_roles"].([]any)) != 1 {
			t.Error("owner session restricted or lost assignment")
		}
		call(owner, "PUT", self, map[string]any{"custom_role_ids": []string{}}, 200)
	})
	t.Run("standalone KB", func(t *testing.T) {
		call := accountCaller(t, ts)
		call(user, "POST", ask, map[string]any{"question": "leave policy"}, 403)
		call(user, "POST", ask, map[string]any{"question": "follow up", "conversation_id": legacy}, 403)
		call(user, "GET", threads+legacy, nil, 403)
	})
	t.Run("assigned general bot excludes unbound history", func(t *testing.T) {
		call := accountCaller(t, ts)
		call(user, "POST", ask, map[string]any{"question": "leave policy", "bot_id": other}, 404)
		thread := call(user, "POST", ask, map[string]any{"question": "leave policy", "bot_id": chosen}, 200)["conversation_id"].(string)
		query := "?bot_id=" + chosen
		if got := kbListConversations(t, ts, ts.Client(), user, query); len(got) != 1 || got[0].ConversationID != thread {
			t.Errorf("expected only the assigned bot thread, got %v", got)
		}
		call(user, "GET", threads+thread+query, nil, 200)
		call(user, "GET", threads+legacy+query, nil, 404)
		call(user, "POST", ask, map[string]any{"question": "follow up", "conversation_id": legacy, "bot_id": chosen}, 404)
	})
	extra := call(owner, "POST", bots, map[string]any{"name": "Role grant", "tools": []string{"search_knowledge_rag", "list_invoices", "list_expenses"}}, 201)["item"].(map[string]any)["id"].(string)
	aclPath := bots + "/" + extra + "/acl"
	call(owner, "PUT", aclPath, map[string]any{"entries": []map[string]any{{"subject_type": "role", "subject_id": "member", "access_level": "use"}}}, 200)
	if got := call(user, "GET", bots, nil, 200)["items"].([]any); len(got) != 2 {
		t.Fatal(got)
	}
	actor := mustFrontierActor(t, uid, fixtureOrgID, fixtureOrgName, erpwire.Member, erpwire.RoleGrant{RoleKey: "member", Permissions: perms})
	schemas, names := rt.openAIAgentTools(t.Context(), nil, actor, false)
	if len(schemas) != 1 || !slices.Equal(names, []string{"search_knowledge_rag"}) {
		t.Fatal(names)
	}
	live, _, err := rt.loadReadableAIBot(t.Context(), actor, extra)
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.effectiveBotTools(t.Context(), nil, actor, live.Tools, false, false); !slices.Equal(got, []string{"search_knowledge_rag"}) {
		t.Fatal(got)
	}
	if _, why, _, ok := rt.executeAgentToolWithBot(t.Context(), nil, actor, &agent.TaintTracker{}, nil, &live, time.Now(), "search_knowledge_rag", `{"query":"knowledge"}`); !ok {
		t.Fatal(why)
	}
	for _, tc := range []struct {
		name  string
		tools []string
	}{
		{"list_invoices", []string{"list_invoices"}}, // denied by custom role
		{"list_expenses", []string{"list_expenses"}}, // denied by ERP
		{"search_knowledge_rag", []string{}},         // denied by bot
	} {
		bot := &aiBotItem{ID: extra, Tools: tc.tools}
		_, why, _, ok := rt.executeAgentToolWithBot(t.Context(), nil, actor, &agent.TaintTracker{}, nil, bot, time.Now(), tc.name, "{}")
		if ok || why != "role_unauthorized" {
			t.Fatalf("%s allowed=%v reason=%s", tc.name, ok, why)
		}
	}
	aclThread := call(user, "POST", ask, map[string]any{"question": "leave policy", "bot_id": extra}, 200)["conversation_id"]
	call(owner, "PUT", aclPath, map[string]any{"entries": []any{}}, 200)
	call(user, "POST", ask, map[string]any{"question": "follow up", "conversation_id": aclThread}, 404)
	if _, why, _, ok := rt.executeAgentToolWithBot(t.Context(), nil, actor, &agent.TaintTracker{}, nil, &live, time.Now(), "search_knowledge_rag", `{"query":"knowledge"}`); ok || why != "role_unauthorized" {
		t.Fatal("stale ACL", why)
	}
	exec := call(owner, "GET", customRolesPath, nil, 200)["presets"].([]any)[2]
	execID := call(owner, "POST", customRolesPath, exec, 201)["role"].(map[string]any)["id"].(string)
	mine := call(user, "GET", customRolesPath, nil, 200)
	if len(mine["items"].([]any)) != 1 || mine["can_manage_bot_only"] != false || mine["can_manage_all"] != false {
		t.Fatal(mine)
	}
	both := map[string]any{"custom_role_ids": []string{id, execID}}
	call(it, "PUT", path, both, 403)
	call(owner, "PUT", path, both, 200)
	call(it, "PUT", path, assignment, 403)
	info = call(user, "GET", session, nil, 200)
	if info["bot_only_mode"] != false || len(info["custom_roles"].([]any)) != 2 || !slices.Contains(info["effective_tools"].([]any), any("list_invoices")) {
		t.Fatal(info)
	}
	call(owner, "PUT", path, map[string]any{"custom_role_ids": []string{}}, 200)
	if _, exists := call(user, "GET", session, nil, 200)["effective_tools"]; exists {
		t.Fatal("stale role")
	}
	call(owner, "PATCH", "/api/v2/workspace/it-policy", map[string]bool{"it_can_create_bots": true, "it_can_create_staff_accounts": false}, 200)
	call(it, "PUT", path, assignment, 403)
	call(it, "DELETE", customRolesPath+"/"+id, nil, 403)
	call(owner, "PATCH", "/api/v2/workspace/it-policy", map[string]bool{"it_can_create_staff_accounts": true, "it_can_create_bots": false}, 200)
	call(it, "PUT", path, assignment, 403)
	call(owner, "PATCH", customRolesPath+"/"+id, map[string]any{"assigned_bot_ids": []string{uuid.NewString()}}, 400)
}

func TestCustomRolesNativeAccounts(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/owner_grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	pass := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(pass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email='g2o10@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	call := accountCaller(t, ts)
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, "g2o10@synthetic.invalid", pass)
	const accounts = "/api/v2/workspace/accounts"
	const bots = "/api/v2/ai/bots"
	p := call(owner, "GET", customRolesPath, nil, 200)["presets"].([]any)[0].(map[string]any)
	bot := call(owner, "POST", bots, map[string]any{"name": "Selected", "visibility": "roles", "tools": []string{"search_knowledge_rag"}}, 201)["item"].(map[string]any)["id"]
	call(owner, "GET", bots, nil, 200)
	p["assigned_bot_ids"] = []any{bot}
	rid := call(owner, "POST", customRolesPath, p, 201)["role"].(map[string]any)["id"].(string)
	call(owner, "PATCH", customRolesPath+"/"+rid, map[string]any{"name_en": "Chosen"}, 200)
	req := map[string]any{"name": "Member", "email": "role-staff@synthetic.invalid", "base_role": "member", "roles": []string{"member"}, "credential_mode": "invite_link", "mfa_mode": "enroll_first_login", "custom_role_ids": []string{rid}}
	created := call(owner, "POST", accounts, req, 201)
	id := created["member"].(map[string]any)["id"].(string)
	found := false
	for _, entry := range call(owner, "GET", accounts, nil, 200)["members"].([]any) {
		m := entry.(map[string]any)
		if m["id"] == id {
			found = slices.Equal(m["custom_role_ids"].([]any), []any{rid})
		}
	}
	if !found {
		t.Fatal("account directory omitted assigned role")
	}
	call(nil, "POST", "/api/auth/invite/redeem", map[string]any{"token": created["invite_token"], "new_password": "Role-User-2026!"}, 200)
	user := loginUserForFrontier(t, ts.Client(), ts.URL, "role-staff@synthetic.invalid", "Role-User-2026!")
	if call(user, "GET", "/api/auth/session", nil, 200)["bot_only_mode"] != true {
		t.Fatal("session lost assignment")
	}
	call(user, "POST", "/api/v2/ai/kb/ask", map[string]any{"question": "leave policy"}, 403)
	const routines = "/api/v2/ai/routines"
	routine := map[string]any{"id": uuid.NewString(), "bot_id": bot, "title": "Staff", "kind": "due", "cadence": "daily", "next_run_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	call(user, "GET", "/api/v2/ai/inbox", nil, 200)
	call(user, "POST", routines, routine, 200)
	routine["revision"] = call(user, "GET", routines, nil, 200)["items"].([]any)[0].(map[string]any)["revision"]
	routine["title"] = "Updated"
	call(user, "POST", routines, routine, 200)
	visible := call(user, "GET", bots, nil, 200)["items"].([]any)
	if len(visible) != 1 || visible[0].(map[string]any)["id"] != bot {
		t.Fatal(visible)
	}
	team := customRolesPath + "/ai-team"
	call(owner, "POST", team, map[string]any{"action": "profile", "target": rid, "enabled": true}, 200)
	if call(owner, "GET", team, nil, 200)["owner"] != true {
		t.Fatal("missing owner authority")
	}
	call(user, "POST", team, map[string]any{"action": "team", "target": id, "enabled": true}, 403)
	delete(req, "custom_role_ids")
	req["email"] = "delegate@synthetic.invalid"
	delegate := call(owner, "POST", accounts, req, 201)
	delegateID := delegate["member"].(map[string]any)["id"].(string)
	call(nil, "POST", "/api/auth/invite/redeem", map[string]any{"token": delegate["invite_token"], "new_password": "Delegate-Role-2026!"}, 200)
	ai := loginUserForFrontier(t, ts.Client(), ts.URL, "delegate@synthetic.invalid", "Delegate-Role-2026!")
	grant := map[string]any{"action": "team", "target": delegateID, "enabled": true}
	call(owner, "POST", team, grant, 200)
	p["slug"] = "extra-bots"
	second := call(owner, "POST", bots, map[string]any{"name": "Supplement", "visibility": "roles", "tools": []string{"search_knowledge_rag"}}, 201)["item"].(map[string]any)["id"]
	p["assigned_bot_ids"] = []any{second}
	extra := call(owner, "POST", customRolesPath, p, 201)["role"].(map[string]any)["id"]
	call(owner, "POST", team, map[string]any{"action": "profile", "target": extra, "enabled": true}, 200)
	change := map[string]any{"action": "assign", "target": id, "profile": extra, "enabled": true}
	call(ai, "POST", team, change, 200)
	call(user, "GET", bots+"/"+second.(string), nil, 200)
	change["enabled"] = false
	call(ai, "POST", team, change, 200)
	call(user, "GET", bots+"/"+second.(string), nil, 404)
	grant["enabled"] = false
	call(owner, "POST", team, grant, 200)
	change["enabled"] = true
	call(ai, "POST", team, change, 403)
	path := accounts + "/" + id + "/custom-roles"
	call(owner, "PUT", path, map[string]any{"custom_role_ids": []string{}}, 200)
	call(owner, "PUT", path, map[string]any{"custom_role_ids": []string{rid}}, 200)
	call(owner, "DELETE", customRolesPath+"/"+rid, nil, 200)
	if _, ok := call(user, "GET", "/api/auth/session", nil, 200)["custom_roles"]; ok {
		t.Fatal("stale assignment after role deletion")
	}
}
