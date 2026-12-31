package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestPersonalAIInboxScope(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	client := ts.Client()
	cookie := loginFixtureDaemon(t, ts, client)
	for _, p := range []erpActionProposal{
		{ID: "apr-own", OrgID: fixtureOrgID, ProposedByUserID: fixtureUserID, ActionType: "create_reminder", Status: "PENDING_APPROVAL", Rationale: "never echo", Payload: map[string]any{"text": "private payload"}},
		{ID: "apr-foreign", OrgID: uuid.NewString(), ProposedByUserID: fixtureUserID, ActionType: "create_reminder", Status: "PENDING_APPROVAL"},
		{ID: "apr-other", OrgID: fixtureOrgID, ProposedByUserID: uuid.NewString(), ActionType: "create_reminder", Status: "PENDING_APPROVAL"},
		{ID: "apr-done", OrgID: fixtureOrgID, ProposedByUserID: fixtureUserID, ActionType: "create_reminder", Status: "APPROVED"},
	} {
		if err := frontierStateFor(rt).stageApproval(p); err != nil {
			t.Fatal(err)
		}
	}
	res := doSameOriginReq(t, client, "GET", ts.URL, "/api/v2/ai/inbox", nil, cookie)
	body := readAllClose(t, res)
	var result struct {
		Items []struct{ ID, Kind, Link string }
	}
	if res.StatusCode != 200 || json.Unmarshal(body, &result) != nil || len(result.Items) != 1 || result.Items[0].ID != "apr-own" || result.Items[0].Kind != "approval" || result.Items[0].Link != "/ai?approval_id=apr-own" || strings.Contains(string(body), "private payload") || strings.Contains(string(body), "never echo") {
		t.Fatalf("actor-only pending cards: %d %.300s", res.StatusCode, body)
	}
	for _, bad := range []map[string]any{{"id": uuid.NewString(), "user_id": fixtureUserID}, {"id": uuid.NewString(), "prompt": "send"}, {"id": "bad"}} {
		res := doSameOriginReq(t, client, "POST", ts.URL, "/api/v2/ai/routines", bad, cookie)
		_ = readAllClose(t, res)
		if res.StatusCode != 400 {
			t.Errorf("invalid command was not refused: %d", res.StatusCode)
		}
	}
}

func TestPersonalAIInboxPostgres(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	org, member, bot, id := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	seed("insert into public.organizations(id,name,slug) values($1,'Inbox','personal-inbox')", org)
	seed("insert into auth.users(id,email,encrypted_password,email_confirmed_at) values($1,'person@synthetic.invalid',$2,now())", member, hash)
	seed("insert into public.memberships(org_id,user_id,role) values($1,$2,'member')", org, member)
	seed("insert into public.ai_bots(id,org_id,name,visibility) values($1,$2,'Assigned','roles')", bot, org)
	seed("insert into public.ai_bot_acl(org_id,bot_id,subject_type,subject_id) values($1,$2,'user',$3)", org, bot, member)
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(72)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := loginUserForFrontier(t, client, ts.URL, "person@synthetic.invalid", password)
	request := func(path string, data any, want int) []byte {
		t.Helper()
		method := "GET"
		if data != nil {
			method = "POST"
		}
		res := doSameOriginReq(t, client, method, ts.URL, "/api/v2/ai/"+path, data, cookie)
		body := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %.200s", method, path, res.StatusCode, body)
		}
		return body
	}
	spec := map[string]string{"id": id, "bot_id": bot, "title": "Daily", "kind": "briefing", "cadence": "daily", "next_run_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	request("routines/state", map[string]string{"id": id}, 400)
	request("routines/cancel", map[string]string{"id": id, "enabled": "true"}, 400)
	request("inbox/read", map[string]string{"id": uuid.NewString()}, 403)
	spec["title"] = "12345678901234567890"
	request("routines", spec, 400)
	spec["title"] = "Daily"
	spec["cadence"] = "arbitrary"
	request("routines", spec, 400)
	spec["cadence"] = "daily"
	request("routines", spec, 200)
	request("routines", spec, 200)
	spec["title"] = "Different"
	request("routines", spec, 409)
	if body := string(request("routines", nil, 200)); strings.Count(body, id) != 1 {
		t.Fatalf("retry: %s", body)
	}
	var schedules struct {
		Items []struct{ ID, Revision, Title string }
	}
	load := func() string {
		t.Helper()
		if err := json.Unmarshal(request("routines", nil, 200), &schedules); err != nil || len(schedules.Items) != 1 || schedules.Items[0].ID != id {
			t.Fatalf("unexpected schedules: %v %v", schedules, err)
		}
		return schedules.Items[0].Revision
	}
	spec["revision"] = "invalid"
	request("routines", spec, 400)
	spec["revision"] = load()
	request("routines", spec, 200)
	request("routines", spec, 409)
	if load() == spec["revision"] || schedules.Items[0].Title != spec["title"] {
		t.Fatal("edit did not persist with a fresh revision")
	}
	request("routines/state", map[string]any{"id": id, "enabled": false}, 200)
	request("routines/state", map[string]any{"id": id, "enabled": true}, 200)
	rt.cancelBG() // Only the explicit pollers below may claim slots.
	seed("update private.ai_routines set next_run_at=now()-interval '1 week' where id=$1", id)
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- rt.fireDueAIRoutines(ctx) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var result struct {
		Items []struct {
			ID, Kind, Link string
			BotID          string `json:"bot_id"`
		}
	}
	body := request("inbox", nil, 200)
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	var notification string
	for _, item := range result.Items {
		if item.Kind != "routine" {
			continue
		}
		if notification != "" || item.BotID != bot || item.Link != "/ai?bot_id="+bot+"&routine_id="+id {
			t.Fatalf("unexpected delivery: %s", body)
		}
		notification = item.ID
	}
	if notification == "" {
		t.Fatalf("delivery: %s", body)
	}
	request("inbox/read-all", map[string]string{"until": "yesterday"}, 400)
	request("inbox/read-all", map[string]string{"until": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}, 200)
	if strings.Contains(string(request("inbox", nil, 200)), "read_at") {
		t.Fatal("read a notice newer than the screen")
	}
	request("inbox/read-all", map[string]string{"until": time.Now().Add(time.Minute).UTC().Format(time.RFC3339)}, 200)
	if !strings.Contains(string(request("inbox", nil, 200)), "read_at") {
		t.Fatal("mark all read did not persist")
	}
	seed("update public.notifications set read_at=null where id=$1", notification)
	request("inbox/read", map[string]string{"id": notification}, 200)
	if !strings.Contains(string(request("inbox", nil, 200)), "read_at") {
		t.Fatal("read receipt did not persist")
	}
	request("routines/cancel", map[string]string{"id": id}, 200)
	if strings.Contains(string(request("routines", nil, 200)), id) {
		t.Fatal("cancelled schedule remained")
	}

	// A pending proposal with an unavailable ledger makes approval reads fail for both orgs.
	worker := &daemonRuntime{appPool: rt.appPool}
	other, otherBot := uuid.NewString(), uuid.NewString()
	seed("insert into public.organizations(id,name,slug) values($1,'Other','other-inbox')", other)
	seed("insert into public.memberships(org_id,user_id,role) values($1,$2,'member')", other, member)
	seed("insert into public.ai_bots(id,org_id,name,visibility) values($1,$2,'Other','roles')", otherBot, other)
	seed("insert into public.ai_bot_acl(org_id,bot_id,subject_type,subject_id) values($1,$2,'user',$3)", other, otherBot, member)
	for _, tenant := range []string{other, org} {
		if err := frontierStateFor(worker).stageApproval(erpActionProposal{ID: uuid.NewString(), OrgID: tenant, ProposedByUserID: member, Status: "PENDING_APPROVAL"}); err != nil {
			t.Fatal(err)
		}
	}
	const add = `insert into private.ai_routines(id,org_id,user_id,bot_id,content,kind,cadence,first_run_at,next_run_at)
		select gen_random_uuid(),$1,$2,$3,'Check',$4,'once',now(),now()-interval '1 day' from generate_series(1,$5::int)`
	seed(add, other, member, otherBot, "approvals", 32)
	seed(add, org, member, bot, "due", 1)
	if worker.fireDueAIRoutines(ctx) == nil {
		t.Fatal("expected approval failure")
	}
	if err := worker.fireDueAIRoutines(ctx); err != nil {
		t.Fatalf("failed batch blocked due-only delivery: %v", err)
	}
	var waiting, sent int
	if err := db.QueryRow(ctx, `select count(*) filter(where org_id=$1 and enabled and last_run_at is null),
		count(*) filter(where org_id=$2 and last_run_at is not null and kind='due') from private.ai_routines`, other, org).Scan(&waiting, &sent); err != nil || waiting != 32 || sent != 1 {
		t.Fatalf("waiting %d sent %d: %v", waiting, sent, err)
	}
}
