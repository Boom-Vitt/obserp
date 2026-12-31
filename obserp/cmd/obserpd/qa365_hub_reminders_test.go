package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestQA365HubReminderFixture(t *testing.T) {
	actor := businessTestActor(t, "member", fixtureUserID, fixtureOrgID, "assistant:access")
	memory := newMemoryERPStore(nil, "")
	memory.tables["chat_reminders"] = []erpwire.Row{
		{"id": "one", "org_id": actor.OrgID(), "user_id": actor.UserID()},
		{"id": "two", "org_id": actor.OrgID(), "user_id": actor.UserID()},
	}
	summary := func(store erpwire.Store, harness bool, permission string) map[string]any {
		rt := &daemonRuntime{erpStore: store}
		modules := map[string]any{}
		rt.populateHubSummaryFixture(t.Context(), actor, erpTestNow, harness, func(p string) bool {
			return p == permission || p == "notes:access"
		}, false, modules)
		return modules
	}
	if got := summary(memory, false, "assistant:access")["reminders"]; !reflect.DeepEqual(got, map[string]any{"pending": 0}) {
		t.Errorf("two team chat rows, empty personal list: got %v, want pending 0", got)
	}
	store := &recordingStore{rpcResponse: json.RawMessage(`[{"text":"private","status":"pending"},{"status":"sent"},{"status":"missed"},{"status":"not_sent"},{"status":"cancelled"}]`)}
	if got := summary(store, false, "chat:access")["reminders"]; !reflect.DeepEqual(got, map[string]any{"pending": 1}) {
		t.Errorf("mixed personal list: got %v, want only pending 1", got)
	}
	if store.lastRPCName != "my_reminders" || !reflect.DeepEqual(store.lastRPCArgs, erpwire.Row{"p_org_id": actor.OrgID()}) {
		t.Errorf("wrong list RPC %q %v", store.lastRPCName, store.lastRPCArgs)
	}
	for _, raw := range []string{`null`, `{}`, `[`} {
		store.rpcResponse = json.RawMessage(raw)
		mods := summary(store, false, "assistant:access")
		if _, ok := mods["reminders"]; ok || mods["notes"] == nil {
			t.Errorf("unavailable list %q must omit only reminders: %v", raw, mods)
		}
	}
	store.lastRPCName = ""
	if summary(store, true, "assistant:access")["reminders"] != nil || summary(store, false, "")["reminders"] != nil || store.lastRPCName != "" {
		t.Error("harness or missing grant should skip reminder RPC and module")
	}
}

func TestQA365HubReminderPostgres(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	cfg, err := pgxpool.ParseConfig(tdb.appURL)
	if err != nil {
		t.Fatal("invalid test database configuration")
	}
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "250ms"
	app, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot open test application pool")
	}
	defer app.Close()

	seed := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	org, otherOrg, me, other, session := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	seed(`INSERT INTO public.organizations(id,name,slug) VALUES ($1,'One','qa365-one'),($2,'Two','qa365-two')`, org, otherOrg)
	seed(`INSERT INTO auth.users(id,email,email_confirmed_at) VALUES ($1,'one@synthetic.invalid',now()),($2,'two@synthetic.invalid',now())`, me, other)
	seed(`INSERT INTO public.memberships(org_id,user_id,role) VALUES ($1,$2,'member'),($1,$3,'member'),($4,$2,'member')`, org, me, other, otherOrg)
	seed(`INSERT INTO auth.sessions(id,user_id,aal,not_after) VALUES ($1,$2,'aal1',now()+interval '1 hour')`, session, me)

	actor := businessTestActor(t, "member", me, org, "assistant:access chat:access")
	rt := &daemonRuntime{appPool: app, now: func() time.Time { return erpTestNow },
		actorResolver: func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }}
	ctx = kernel.WithSession(ctx, kernel.SessionTokens{SessionID: session, AccessToken: "fixture"})
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v2/erp/hub-summary", nil)
	// A private, single-member channel keeps this fixture isolated from other users.
	var channel string
	if err := rt.withInboxAuthTx(ctx, req, actor, false, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT public.chat_create_channel($1,'private','Synthetic','{}')`, org).Scan(&channel)
	}); err != nil {
		t.Fatal(err)
	}
	message := uuid.NewString()
	seed(`INSERT INTO public.chat_messages(id,org_id,channel_id,author_id,body) VALUES ($1,$2,$3,$4,'Synthetic')`, message, org, channel, me)
	seed(`INSERT INTO public.chat_reminders(org_id,channel_id,message_id,user_id,remind_at)
        SELECT $1,$2,$3,$4,now()+n*interval '1 day' FROM generate_series(1,2) n`, org, channel, message, me)
	check := func(want string) {
		t.Helper()
		rec := httptest.NewRecorder()
		rt.handleERPHubSummary(rt.now)(rec, req)
		var body struct {
			Modules map[string]json.RawMessage `json:"modules"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Modules["chat"] == nil {
			t.Fatalf("expected subsequent chat module intact: %d %s", rec.Code, rec.Body)
		}
		if got := string(body.Modules["reminders"]); got != want {
			t.Errorf("reminders = %q, want %q", got, want)
		}
	}
	check(`{"pending":0}`)

	// One reminder per status, plus unrelated rows for a colleague and another workspace.
	seed(`WITH schedules AS (
        INSERT INTO public.report_schedules(org_id,created_by,name,report_kind,report_filters,cadence,
            starts_on,next_run_on,next_run_at,recipient_ids,lang,archived_at,enabled)
        SELECT o,u,label,'reminder','{"text":"private"}','once',current_date,current_date,
            now()+interval '1 hour',array[u],'en',case when label='cancelled' then now() end,false
        FROM (VALUES ($1::uuid,$2::uuid,'pending'),($1,$2,'sent'),($1,$2,'missed'),($1,$2,'failed'),
            ($1,$2,'cancelled'),($1,$3::uuid,'other'),($4::uuid,$2,'foreign')) v(o,u,label)
        RETURNING *)
        INSERT INTO public.report_deliveries(schedule_id,org_id,recipient_id,occurrence,status,sent_at)
        SELECT id,org_id,created_by,next_run_on,case when name='failed' then 'failed' else 'sent' end,
            case name when 'sent' then next_run_at when 'missed' then next_run_at+interval '3 minutes' end
        FROM schedules WHERE name IN ('sent','missed','failed')`, org, me, other, otherOrg)
	if err := rt.withInboxAuthTx(ctx, req, actor, true, func(tx pgx.Tx) error {
		var statuses []string
		if err := tx.QueryRow(ctx, `SELECT array_agg(r->>'status' ORDER BY r->>'status')
            FROM jsonb_array_elements(public.my_reminders($1)) r`, org).Scan(&statuses); err != nil {
			return err
		}
		if !reflect.DeepEqual(statuses, []string{"cancelled", "missed", "not_sent", "pending", "sent"}) {
			t.Errorf("unexpected personal list: %v", statuses)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check(`{"pending":1}`)
	// The older pending row is now outside the list, even though it is still pending.
	seed(`INSERT INTO public.report_schedules(org_id,created_by,name,report_kind,report_filters,cadence,
        starts_on,next_run_on,next_run_at,recipient_ids,lang,enabled)
        SELECT $1,$2,'Later','reminder','{"text":"private"}','once',current_date+1,current_date+1,
            now()+interval '1 day',array[$2::uuid],'en',false FROM generate_series(1,200)`, org, me)
	check(`{"pending":200}`)

	// Force a real SQL error in this disposable database without changing any grants.
	lock, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err := lock.Exec(ctx, `LOCK TABLE public.report_schedules IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	check("")
}
