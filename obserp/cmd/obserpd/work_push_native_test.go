package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

// Real session, cookie, HTTP gate, database roles and leases. No APNs
// configuration, listener or external delivery is used by this test.
func TestWorkPushNative(t *testing.T) {
	t.Setenv("MOBILE_PUSH_ENABLED", "")
	ctx, tdb, db := startCRMTestPostgres(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("workflow push setup: %v", err)
		}
	}
	org := uuid.NewString()
	user := nativeauth.UserRecord{ID: uuid.NewString(), Email: "push-staff@synthetic.invalid"}
	exec("insert into auth.users(id,email,email_confirmed_at) values($1,$2,now())", user.ID, user.Email)
	exec("insert into public.organizations(id,name,slug) values($1,'Synthetic alerts','native-work-push')", org)
	exec("insert into public.memberships(org_id,user_id,role) values($1,$2,'member')", org, user.ID)
	exec("insert into public.user_roles(org_id,user_id,role_key) values($1,$2,'pharmacist')", org, user.ID)
	exec("delete from public.user_roles where org_id=$1 and role_key='member'", org)
	exec("select private.workflow_ensure($1)", org)
	enqueue := func() {
		t.Helper()
		exec(`select private.workflow_open(v.org_id,v.id,null,$2,'{"insured":false}',gen_random_uuid()::text,null,now())
			from public.workflow_versions v where v.org_id=$1 and v.key='discharge'`, org, uuid.NewString())
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		CookieMasterKey: testDaemonKey(38),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			if routes[workPushPath] == nil {
				t.Fatal("workflow push endpoint missing from daemon")
			}
			configured := rt.handleWorkPush(time.Now, "sandbox")
			off := routes[workPushPath]
			routes[workPushPath] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Test-Disabled") == "1" {
					off.ServeHTTP(w, r)
					return
				}
				configured.ServeHTTP(w, r)
			})
		},
	}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	var scoped bool
	err = rt.appPool.QueryRow(ctx, `select current_user='boombignose_rest' and not rolsuper
		and not rolbypassrls and not rolinherit and not pg_has_role(current_user,'service_role','MEMBER')
		and pg_has_role(current_user,'ai_action_worker','MEMBER')
		and not has_function_privilege(current_user,'public.claim_mobile_push()','EXECUTE')
		from pg_roles where rolname=current_user`).Scan(&scoped)
	if err != nil || !scoped {
		t.Fatalf("daemon should only use the scoped worker role for push: %v", err)
	}
	const host = "127.0.0.1"
	session := nativeauth.SessionRecord{ID: uuid.NewString(), UserID: user.ID, AAL: erpwire.AAL2}
	expiry := time.Now().Add(time.Hour)
	session.NotAfter = &expiry
	if err := rt.authStore.CreateSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	jwt, err := rt.authSvc.MintAccessJWT(user, session)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := rt.vault.Seal(kernel.SessionTokens{AccessToken: jwt, UserID: user.ID, OrgID: org,
		SessionID: session.ID, AAL: "aal2", IssuedAt: time.Now(), ExpiresAt: expiry}, host)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("ab", 32)
	post := func(sid string) string {
		return `{"session_id":"` + sid + `","device_token":"` + token + `","language":"th","topic":"org.boombignose.bbnMobile.app","environment":"sandbox"}`
	}
	call := func(method, path, body string, disabled bool, want int, registered bool) {
		t.Helper()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		req.Header.Set("Origin", "http://"+host)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		if disabled {
			req.Header.Set("X-Test-Disabled", "1")
		}
		req.AddCookie(&http.Cookie{Name: rt.vault.Name(), Value: cookie})
		req.AddCookie(&http.Cookie{Name: "active_org", Value: org})
		rec := httptest.NewRecorder()
		rt.server.ServeHTTP(rec, req)
		if rec.Code != want || strings.Contains(rec.Body.String(), token) || strings.Contains(rec.Body.String(), session.ID) {
			t.Fatalf("%s %s returned status %d, expected safe status %d", method, path, rec.Code, want)
		}
		if want == 200 && path == workPushPath {
			var out map[string]any
			if json.Unmarshal(rec.Body.Bytes(), &out) != nil || out["registered"] != registered || out["configured"] != !disabled {
				t.Fatal("unexpected device state")
			}
		}
	}
	call("GET", workPushPath, "", true, 200, false)
	call("POST", workPushPath, post(session.ID), true, 503, false)
	call("POST", workPushPath, post(uuid.NewString()), false, 409, false)
	call("POST", workPushPath, post(session.ID), false, 200, true)
	call("GET", workPushPath, "", false, 200, true)
	calls := 0
	outcome := "retry"
	worker := &workPushWorker{environment: "sandbox", send: func(_ context.Context, dev, lang, event string) (string, error) {
		calls++
		if dev != token || lang != "th" || event != "work_queued" {
			t.Fatal("unexpected destination or alert")
		}
		return outcome, nil
	}}
	check := func(sent, remaining int) {
		t.Helper()
		if err := rt.deliverWorkPush(ctx, worker); err != nil {
			t.Fatalf("workflow worker: %v", err)
		}
		var queued int
		if err := db.QueryRow(ctx, "select count(*) from private.workflow_push_deliveries").Scan(&queued); err != nil || calls != sent || queued != remaining {
			t.Fatalf("unexpected queue: sends %d/%d, waiting %d/%d, %v", calls, sent, queued, remaining, err)
		}
	}
	enqueue()
	check(1, 1)
	check(1, 1)
	exec("update private.workflow_push_deliveries set available_at=now()-interval '1 second'")
	outcome = "delivered"
	check(2, 0)
	enqueue()
	exec("update private.workflow_push_deliveries set expires_at=now()-interval '1 second'")
	check(2, 0) // empty claim must commit its cleanup
	enqueue()
	outcome = "invalid_device"
	check(3, 0)
	call("GET", workPushPath, "", false, 200, false)
	call("POST", workPushPath, post(session.ID), false, 200, true)
	enqueue()
	call("DELETE", workPushPath, "", true, 200, false)
	check(3, 0)
	call("POST", workPushPath, post(session.ID), false, 200, true)
	enqueue()
	call("POST", "/api/auth/logout", "", false, 200, false)
	check(3, 0)
	call("GET", workPushPath, "", false, 401, false)
}
