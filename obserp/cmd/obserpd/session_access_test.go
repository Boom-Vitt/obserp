package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

func TestSessionAccessUsesOneVerifiedActor(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	var unavailable atomic.Bool
	rt, ts := startBoundTestDaemon(t, daemonConfig{ConfigureRoutes: func(_ *daemonRuntime, h *authHandlers, _ map[string]http.Handler) {
		resolve := h.resolveActor
		h.resolveActor = func(r *http.Request) (context.Context, erpwire.Actor, error) {
			calls.Add(1)
			if unavailable.Load() {
				return r.Context(), erpwire.Actor{}, erpwire.ErrAuthUnavailable
			}
			ctx, base, err := resolve(r)
			if err != nil {
				return ctx, erpwire.Actor{}, err
			}
			perms := []string{"expenses:access", "expenses:approve"}
			identity := erpwire.VerifiedIdentity{UserID: base.UserID(), ExpiresAt: base.ExpiresAt(), FactorStateKnown: true, Assurance: base.Assurance()}
			membership := erpwire.Membership{
				UserID: base.UserID(), OrgID: base.OrgID(), Role: erpwire.Member, Permissions: perms,
				RoleGrants: []erpwire.RoleGrant{{
					RoleKey: "dept_manager", Permissions: perms, SiteCodes: []string{"B"}, DepartmentCodes: []string{"HR"},
					ApprovalLimitSatang: 9007199254740993,
				}},
			}
			a, err := erpwire.BindActor(identity, membership, false, time.Now())
			return ctx, a, err
		}
	}})
	client := ts.Client()
	login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": fixtureEmail, "password": "test-sovereign-pass-2026!"}, nil)
	cookie := findSessionCookie(login, rt.vault.Name())
	login.Body.Close()
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, cookie)
	body := readAllClose(t, res)
	var got map[string]json.RawMessage
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"roles": `["dept_manager"]`, "permissions": `["expenses:access","expenses:approve"]`,
		"default_home": `"/requisitions"`, "allowed_sites": `["B"]`, "allowed_departments": `["HR"]`,
		"approval_limit_satang": "9007199254740993", "role": `"member"`, "operating_site": `"B"`,
	}
	for k, v := range want {
		if string(got[k]) != v {
			t.Errorf("%s = %s, want %s", k, got[k], v)
		}
	}
	if res.StatusCode != 200 || calls.Load() != 1 {
		t.Fatalf("status %d, calls %d", res.StatusCode, calls.Load())
	}
	unavailable.Store(true)
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/session", nil, cookie)
	body = readAllClose(t, res)
	got = nil
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 503 || !reflect.DeepEqual(got, map[string]json.RawMessage{"error": json.RawMessage(`"auth_unavailable"`)}) {
		t.Fatalf("lookup failure: %d %s", res.StatusCode, body)
	}
}

func TestSessionAccessSeededFixture(t *testing.T) {
	t.Parallel()
	const probe = "/api/v2/test/fixture-finance"
	rt, ts := startBoundTestDaemon(t, daemonConfig{ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
		routes[probe] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, actor, err := rt.actorResolver(r)
			if err == nil {
				err = actor.AuthorizeScope("hospital_finance", "access", r.URL.Query().Get("site"), r.URL.Query().Get("dept"), rt.now())
			}
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			w.WriteHeader(http.StatusOK)
		})
	}})
	client := ts.Client()
	login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": fixtureEmail, "password": "test-sovereign-pass-2026!"}, nil)
	cookie := findSessionCookie(login, rt.vault.Name())
	login.Body.Close()
	check := func(path string, want int) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, cookie)
		body := readAllClose(t, res)
		if res.StatusCode != want {
			t.Errorf("%s: status %d, want %d: %.100s", path, res.StatusCode, want, body)
		}
	}
	check("/api/v2/erp/overview", 200)
	check(probe+"?site=DGH9&dept=ICU", 200)
	check(probe+"?site=UNASSIGNED&dept=ICU", 403)
	check(probe+"?site=DGH9&dept=UNASSIGNED", 403)
	// Recheck the same cookie after reassignment. Other fixture memberships
	// receive only the grants explicitly installed for that person.
	mem, _ := rt.memAuth.membership(fixtureUserID)
	mem.Role = erpwire.Member
	mem.Permissions = []string{"telesale:access"}
	mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: "telesale", Permissions: mem.Permissions, SiteCodes: []string{"DGH9"}, DepartmentCodes: []string{"ICU"}}}
	rt.memAuth.SetMembership(mem)
	check("/api/v2/erp/overview", 403)
	check(probe+"?site=DGH9&dept=ICU", 403)
	mem.Role = erpwire.Owner
	mem.Permissions = nil
	mem.RoleGrants = nil
	rt.memAuth.SetMembership(mem)
	check(probe+"?site=DGH9&dept=ICU", 403)
}
