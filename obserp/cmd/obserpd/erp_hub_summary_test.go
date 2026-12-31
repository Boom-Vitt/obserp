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
)

func TestERPParityDemoUnlockAndORMDemo(t *testing.T) {
	t.Parallel()

	t.Run("hospital_demo_unlocks_erp_parity", func(t *testing.T) {
		call, _ := erpTestAPI(t, false, func(rt *daemonRuntime) {
			rt.env.HospitalDemo = "1"
		})
		code, body := call("owner-a", http.MethodGet, "/api/v2/erp/overview", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /api/v2/erp/overview = %d %v, want 200", code, body)
		}
		if body["demo"] != true {
			t.Fatalf("expected demo=true when HospitalDemo=1, got %v", body["demo"])
		}
		acc, _ := body["accounting"].(map[string]any)
		coa, _ := acc["chart_of_accounts"].([]any)
		if len(coa) < 10 {
			t.Fatalf("expected seeded chart_of_accounts, got %d", len(coa))
		}
	})

	t.Run("prod_without_hospital_demo_stays_empty", func(t *testing.T) {
		call, _ := erpTestAPI(t, false)
		code, body := call("owner-a", http.MethodGet, "/api/v2/erp/overview", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /api/v2/erp/overview = %d %v, want 200", code, body)
		}
		if body["demo"] != false {
			t.Fatalf("expected demo=false without HospitalDemo, got %v", body["demo"])
		}
	})

	t.Run("hospital_demo_unlocks_dynorm_studio", func(t *testing.T) {
		owner, err := erpwire.BindActor(
			erpwire.VerifiedIdentity{UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL1, ExpiresAt: erpTestNow.Add(time.Hour), FactorStateKnown: true},
			businessTestMembership("11111111-1111-4111-8111-111111111111", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Owner),
			false, erpTestNow,
		)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name      string
			demoEnv   string
			wantModel bool
		}{
			{"demo_enabled", "1", true},
			{"prod_empty", "", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := &daemonRuntime{
					now: func() time.Time { return erpTestNow },
					actorResolver: func(r *http.Request) (context.Context, erpwire.Actor, error) {
						return r.Context(), owner, nil
					},
				}
				rt.env.HospitalDemo = tc.demoEnv
				routes := map[string]http.Handler{}
				registerDynamicORMRoutes(routes, rt, false)
				req := httptest.NewRequest(http.MethodGet, "/api/v2/orm/models", nil)
				rec := httptest.NewRecorder()
				routes["/api/v2/orm/models"].ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/v2/orm/models = %d %s", rec.Code, rec.Body.String())
				}
				var decoded struct {
					Models []map[string]any `json:"models"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
					t.Fatalf("decode orm models: %v", err)
				}
				if tc.wantModel && len(decoded.Models) == 0 {
					t.Fatalf("expected starter templates seeded when HospitalDemo=1, got 0 models")
				}
				if !tc.wantModel && len(decoded.Models) != 0 {
					t.Fatalf("expected 0 models in prod mode, got %d", len(decoded.Models))
				}
			})
		}
	})
}

func TestERPHubSummaryRBACZeroLeakage(t *testing.T) {
	t.Parallel()
	const orgA = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	call, actors := erpTestAPI(t, true, func(rt *daemonRuntime) {
		rt.env.HospitalDemo = "1"
		rt.erpStore = newMemoryERPStore(nil, "")
		routes := map[string]http.Handler{}
		registerDynamicORMRoutes(routes, rt, true)
	})
	// Real owner holds all workspace & ERP permissions.
	fullOwnerPerms := strings.Fields(
		"finance:access finance:create finance:edit finance:approve " +
			"expenses:access quotes:access purchases:access vendors:access requisitions:access " +
			"inventory:access products:access clients:access deals:access crm_inbox:access telesale:access " +
			"clinic:access appointments:access hr:access hr:edit hr:approve payroll:access " +
			"cmms:access tickets:access projects:access manufacturing:access fleet:access " +
			"rosters:access credentialing:access subscriptions:access dms:access " +
			"drive:access meetings:access calendar:access assistant:access chat:access notes:access documents:access ocr:access",
	)
	fullOwner, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: "10101010-1010-4010-8010-101010101010", Assurance: erpwire.AAL1, ExpiresAt: erpTestNow.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{
			UserID:      "10101010-1010-4010-8010-101010101010",
			OrgID:       orgA,
			Role:        erpwire.Owner,
			Permissions: fullOwnerPerms,
			RoleGrants:  []erpwire.RoleGrant{{RoleKey: "owner", Permissions: fullOwnerPerms}},
		}, false, erpTestNow)
	if err != nil {
		t.Fatal(err)
	}
	actors["full-owner"] = fullOwner
	actors["qa-employee"] = businessTestActor(t, "member", "66666666-6666-4666-8666-666666666666", orgA,
		"assistant:access chat:access drive:access meetings:access requisitions:access leave:access")
	actors["dept-requester"] = businessTestActor(t, "dept_requester", "77777777-7777-4777-8777-777777777777", orgA,
		"requisitions:access requisitions:create")
	actors["hr-read-only"] = businessTestActor(t, "accountant", "88888888-8888-4888-8888-888888888888", orgA,
		"hr:access finance:access")
	actors["hr-editor"] = businessTestActor(t, "hr_manager", "99999999-9999-4999-8999-999999999999", orgA,
		"hr:access hr:edit")
	actors["stock-only"] = businessTestActor(t, "warehouse_clerk", "abababab-abab-4aba-8aba-abababababab", orgA,
		"inventory:access")
	actors["records-no-team"] = businessTestActor(t, "doctor", "cdcdcdcd-cdcd-4cdc-8cdc-cdcdcdcdcdcd", orgA,
		"records:access")

	// 1. Unauthenticated -> 401
	code, _ := call("nobody", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated hub-summary = %d, want 401", code)
	}
	// 2. Method not allowed -> 405
	code, _ = call("full-owner", http.MethodPost, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("POST hub-summary = %d, want 405", code)
	}

	// 3. Full owner gets full summary, compact (< 2 KB)
	code, ownerBody := call("full-owner", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusOK {
		t.Fatalf("owner GET /api/v2/erp/hub-summary = %d %v", code, ownerBody)
	}
	rawOwner, _ := json.Marshal(ownerBody)
	if len(rawOwner) >= 2048 {
		t.Fatalf("hub-summary payload too large: %d bytes (>= 2048)", len(rawOwner))
	}
	ownerMods, ok := ownerBody["modules"].(map[string]any)
	if !ok {
		t.Fatalf("owner hub-summary missing modules map: %v", ownerBody)
	}
	for _, want := range []string{"finance", "inventory", "erp_suite", "hr", "studio", "requisitions", "drive", "meetings", "reminders"} {
		if _, exists := ownerMods[want]; !exists {
			t.Errorf("owner hub-summary missing expected module %q (got keys %v)", want, ownerMods)
		}
	}

	// 4. qa-employee: strictly omits restricted keys (absent, never 0)
	code, qaBody := call("qa-employee", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusOK {
		t.Fatalf("qa-employee hub-summary = %d %v", code, qaBody)
	}
	qaMods, _ := qaBody["modules"].(map[string]any)
	for _, forbidden := range []string{"finance", "expenses", "quotes", "purchases", "vendors", "inventory", "products", "deals", "clients", "crm", "telesale", "clinic", "clinic_charts", "hr", "payroll", "erp_suite", "studio", "ocr"} {
		if _, leaked := qaMods[forbidden]; leaked {
			t.Errorf("RBAC LEAK: qa-employee saw unauthorized module %q = %v", forbidden, qaMods[forbidden])
		}
	}
	for _, allowed := range []string{"requisitions", "drive", "meetings", "reminders", "chat"} {
		if _, present := qaMods[allowed]; !present {
			t.Errorf("qa-employee missing authorized module %q", allowed)
		}
	}

	// 5. dept-requester: ONLY requisitions
	code, reqBody := call("dept-requester", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusOK {
		t.Fatalf("dept-requester hub-summary = %d %v", code, reqBody)
	}
	reqMods, _ := reqBody["modules"].(map[string]any)
	if len(reqMods) != 1 {
		t.Errorf("dept-requester expected only requisitions key, got %v", reqMods)
	}
	if _, ok := reqMods["requisitions"]; !ok {
		t.Errorf("dept-requester missing requisitions key: %v", reqMods)
	}

	// 6. hr:access alone MUST NOT expose hr (requires hr:edit or hr:approve)
	code, hrReadBody := call("hr-read-only", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusOK {
		t.Fatalf("hr-read-only hub-summary = %d %v", code, hrReadBody)
	}
	hrReadMods, _ := hrReadBody["modules"].(map[string]any)
	if _, leaked := hrReadMods["hr"]; leaked {
		t.Errorf("RBAC LEAK: hr:access-only caller saw hr module: %v", hrReadMods["hr"])
	}
	if suite, ok := hrReadMods["erp_suite"].(map[string]any); ok {
		if _, leaked := suite["leave_records"]; leaked {
			t.Errorf("RBAC LEAK: hr:access-only caller saw erp_suite.leave_records")
		}
	}

	// 7. hr:edit DOES expose hr
	code, hrEditBody := call("hr-editor", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusOK {
		t.Fatalf("hr-editor hub-summary = %d %v", code, hrEditBody)
	}
	hrEditMods, _ := hrEditBody["modules"].(map[string]any)
	if _, ok := hrEditMods["hr"]; !ok {
		t.Errorf("hr-editor missing hr module: %v", hrEditMods)
	}

	// 8. stock-only reader: sees inventory counts, ZERO cost/value fields
	code, stockBody := call("stock-only", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusOK {
		t.Fatalf("stock-only hub-summary = %d %v", code, stockBody)
	}
	rawStock, _ := json.Marshal(stockBody)
	for _, banned := range []string{"unit_cost", "value_satang", "cost_satang"} {
		if strings.Contains(string(rawStock), banned) {
			t.Errorf("RBAC LEAK: stock-only caller saw %q in %s", banned, string(rawStock))
		}
	}
	stockMods, _ := stockBody["modules"].(map[string]any)
	if _, ok := stockMods["inventory"]; !ok {
		t.Errorf("stock-only caller missing inventory module: %v", stockMods)
	}
	if _, leaked := stockMods["finance"]; leaked {
		t.Errorf("RBAC LEAK: stock-only caller saw finance")
	}

	// 9. records:access without care-team membership MUST NOT expose clinic_charts (fails closed with 403 or omits key)
	code, recBody := call("records-no-team", http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if code != http.StatusForbidden && code != http.StatusOK {
		t.Fatalf("records-no-team hub-summary = %d %v, want 403 or 200", code, recBody)
	}
	if recMods, ok := recBody["modules"].(map[string]any); ok {
		if _, leaked := recMods["clinic_charts"]; leaked {
			t.Errorf("RBAC LEAK: non-care-team caller saw clinic_charts: %v", recMods["clinic_charts"])
		}
	}
}
