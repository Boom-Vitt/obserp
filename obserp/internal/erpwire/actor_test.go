package erpwire

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

var actorTestNow = time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)

func actorTestIdentity() VerifiedIdentity {
	return VerifiedIdentity{
		UserID:    "11111111-1111-4111-8111-111111111111",
		Assurance: AAL1, ExpiresAt: actorTestNow.Add(time.Hour), FactorStateKnown: true,
	}
}

func actorTestMembership() Membership {
	return Membership{
		UserID: "11111111-1111-4111-8111-111111111111",
		OrgID:  "22222222-2222-4222-8222-222222222222", Role: Member,
	}
}

func TestActorCannotAcquireAuthorityFromRequestJSON(t *testing.T) {
	var actor Actor
	//lint:ignore SA9005 the point of this test: request JSON must not be able to populate an Actor
	if err := json.Unmarshal([]byte(`{"userID":"11111111-1111-4111-8111-111111111111","orgID":"22222222-2222-4222-8222-222222222222","role":"owner","operator":true}`), &actor); err != nil {
		t.Fatal(err)
	}
	if err := actor.Authorize("settings:manage", actorTestNow); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("forged actor acquired authority: %v", err)
	}
	if actor.Operator() {
		t.Fatal("request JSON granted machine operator authority")
	}
}

func TestBindActorRejectsWrongWorkspaceIdentityAndUnknownRole(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*Membership)
	}{
		{"different user", func(m *Membership) { m.UserID = "33333333-3333-4333-8333-333333333333" }},
		{"invalid workspace", func(m *Membership) { m.OrgID = "not-an-org" }},
		{"unknown role", func(m *Membership) { m.Role = "service_role" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			membership := actorTestMembership()
			test.edit(&membership)
			_, err := BindActor(actorTestIdentity(), membership, false, actorTestNow)
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("untrusted membership accepted: %v", err)
			}
		})
	}
}

func TestBindActorFailsClosedWhenAssuranceCannotBeEstablished(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*VerifiedIdentity)
		want error
	}{
		{"unknown factors", func(i *VerifiedIdentity) { i.FactorStateKnown = false }, ErrAuthUnavailable},
		{"unknown assurance", func(i *VerifiedIdentity) { i.Assurance = "aal3" }, ErrAuthUnavailable},
		{"verified factor needs step-up", func(i *VerifiedIdentity) { i.HasVerifiedFactor = true }, ErrStepUpRequired},
		{"expired exactly now", func(i *VerifiedIdentity) { i.ExpiresAt = actorTestNow }, ErrUnauthenticated},
		{"no expiry", func(i *VerifiedIdentity) { i.ExpiresAt = time.Time{} }, ErrUnauthenticated},
	} {
		t.Run(test.name, func(t *testing.T) {
			identity := actorTestIdentity()
			test.edit(&identity)
			_, err := BindActor(identity, actorTestMembership(), false, actorTestNow)
			if !errors.Is(err, test.want) {
				t.Fatalf("assurance bypass: got %v, want %v", err, test.want)
			}
		})
	}
}

func TestActorPreservesMemberScopeAndExpiresDuringLongRequests(t *testing.T) {
	actor, err := BindActor(actorTestIdentity(), actorTestMembership(), false, actorTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := actor.Authorize("record:write", actorTestNow); err != nil {
		t.Fatalf("member collaboration denied: %v", err)
	}
	for _, capability := range []Capability{"settings:manage", "payment:verify", "profit:view", "not-a-capability"} {
		if err := actor.Authorize(capability, actorTestNow); !errors.Is(err, ErrForbidden) {
			t.Fatalf("member acquired %q: %v", capability, err)
		}
	}
	if err := actor.Authorize("record:write", actorTestNow.Add(time.Hour)); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expired long-running request retained authority: %v", err)
	}
}

func TestSteppedUpOwnerDoesNotInheritMachineOperator(t *testing.T) {
	identity := actorTestIdentity()
	identity.Assurance, identity.HasVerifiedFactor = AAL2, true
	membership := actorTestMembership()
	membership.Role = Owner
	actor, err := BindActor(identity, membership, false, actorTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := actor.Authorize("settings:manage", actorTestNow); err != nil {
		t.Fatalf("stepped-up workspace owner denied: %v", err)
	}
	if actor.Operator() {
		t.Fatal("workspace ownership granted machine-operator authority")
	}
}

func TestActorModuleActionsNeedViewAndExplicitGrant(t *testing.T) {
	for _, module := range []string{"dashboard", "clients", "crm_inbox", "deals", "telesale", "quotes", "inventory", "purchases", "vendors", "products", "projects", "timesheets", "finance", "expenses", "reports", "calendar", "templates", "assistant", "documents", "intake", "automation", "audit", "company_world", "company_games", "organization", "blueprint", "network", "import", "meetings", "chat", "drive", "clinic", "okrs", "tickets", "work", "notifications", "hr", "notes", "payroll", "records", "appointments", "requisitions",
		"hospital_finance", "doctor_fees", "mixed_vat", "claims", "longstay", "subscriptions", "pharmacy_stock", "manufacturing",
		"cmms", "fleet", "rosters", "credentialing", "dms", "leave", "pos", "learn", "privacy", "workflows"} {
		t.Run(module, func(t *testing.T) {
			membership := actorTestMembership()
			membership.Permissions = []string{module + ":access", module + ":edit"}
			actor, err := BindActor(actorTestIdentity(), membership, false, actorTestNow)
			if err != nil {
				t.Fatal(err)
			}
			membership.Permissions[1] = module + ":delete"
			for _, action := range []string{"access", "edit"} {
				if err := actor.AuthorizeModule(module, action, actorTestNow); err != nil {
					t.Fatalf("grant refused: %v", err)
				}
			}
			for _, action := range []string{"create", "approve", "delete", "unknown"} {
				if err := actor.AuthorizeModule(module, action, actorTestNow); !errors.Is(err, ErrForbidden) {
					t.Fatalf("ungranted action %s: %v", action, err)
				}
			}
			if err := actor.AuthorizeModule(module, "edit", actorTestNow.Add(time.Hour)); !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("expired grant accepted: %v", err)
			}
			if err := actor.Authorize("expense:approve", actorTestNow); !errors.Is(err, ErrForbidden) {
				t.Fatalf("module grant escalated base role: %v", err)
			}
		})
	}
	membership := actorTestMembership()
	membership.Permissions = []string{"clients:edit"}
	actor, err := BindActor(actorTestIdentity(), membership, false, actorTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := actor.AuthorizeModule("clients", "edit", actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Fatalf("action without view accepted: %v", err)
	}
	membership.Role = Owner
	membership.Permissions = nil
	actor, err = BindActor(actorTestIdentity(), membership, false, actorTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := actor.AuthorizeModule("clients", "edit", actorTestNow); !errors.Is(err, ErrForbidden) {
		t.Fatalf("missing database permissions did not fail closed: %v", err)
	}
}

// KB capabilities are membership-wide catalog keys; module actions stay behind AuthorizeModule,
// so a site-bound access model (item 63) can never silently drop kb:ask.
func TestHasPermissionReadsCatalogCapabilitiesOnly(t *testing.T) {
	membership := actorTestMembership()
	membership.Permissions = []string{"kb:ask", "kb:publish", "crm:access", "crm:create"}
	actor, err := BindActor(actorTestIdentity(), membership, false, actorTestNow)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{"kb:ask": true, "kb:publish": true, "kb:audit": false, "crm:access": false, "crm:create": false} {
		if got := actor.HasPermission(key); got != want {
			t.Errorf("HasPermission(%q) = %v, want %v", key, got, want)
		}
	}
}
