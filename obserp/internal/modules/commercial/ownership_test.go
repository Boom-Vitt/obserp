package commercial

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func grantActor(t *testing.T, now time.Time, grants ...erpwire.RoleGrant) erpwire.Actor {
	t.Helper()
	m := erpwire.Membership{UserID: "11111111-1111-4111-8111-111111111111", OrgID: "22222222-2222-4222-8222-222222222222",
		Role: erpwire.Member, RoleGrants: grants}
	for _, g := range grants {
		m.Permissions = append(m.Permissions, g.Permissions...)
	}
	a, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: m.UserID, Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true}, m, false, now)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

type assignedTx struct {
	erpwire.ReadTx
	raw string
}

func (tx assignedTx) ReadRPC(_ context.Context, name string, _ erpwire.Row) (json.RawMessage, error) {
	if name != "crm_assigned_client_ids" {
		return nil, erpwire.ErrForbidden
	}
	return json.RawMessage(tx.raw), nil
}

// Mirrors db/tests/telesale_assigned_only.sql: a telesale has no unassigned queue of clients, deals or
// quotes; sales keeps it, a member holding both keeps it through sales, and crm_manager sees the team.
func TestOwnerScopeTelesaleAssignedOnly(t *testing.T) {
	now := time.Now()
	crm := []string{"clients:access", "clients:create", "clients:edit", "deals:access", "deals:create", "deals:edit", "quotes:access", "quotes:create"}
	telesale := erpwire.RoleGrant{RoleKey: "telesale", Permissions: append([]string{"telesale:access"}, crm...)}
	sales := erpwire.RoleGrant{RoleKey: "sales", Permissions: crm}
	manager := erpwire.RoleGrant{RoleKey: "crm_manager", Permissions: append([]string{"clients:approve", "deals:approve", "quotes:approve"}, crm...)}
	for _, tc := range []struct {
		name   string
		actor  erpwire.Actor
		module string
		table  string
		want   string
	}{
		{"telesale clients", grantActor(t, now, telesale), "clients", "clients", "[[owner_user_id eq me]]"},
		{"telesale deals", grantActor(t, now, telesale), "deals", "deals", "[[owner_user_id eq me]]"},
		{"telesale quotes", grantActor(t, now, telesale), "quotes", "quotes", "[[owner_user_id eq me]]"},
		{"telesale keeps its own call queue", grantActor(t, now, telesale), "telesale", "telesale_queue", "[[agent_id eq me agent_id is <nil>]]"},
		{"sales keeps the queue", grantActor(t, now, sales), "deals", "deals", "[[owner_user_id eq me owner_user_id is <nil>]]"},
		{"telesale and sales keeps the queue", grantActor(t, now, telesale, sales), "clients", "clients", "[[owner_user_id eq me owner_user_id is <nil>]]"},
		{"crm_manager sees the team", grantActor(t, now, manager), "deals", "deals", "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := "["
			for _, group := range ownerScope(tc.actor, tc.module, tc.table, now) {
				got += "["
				for i, p := range group {
					if i > 0 {
						got += " "
					}
					value := fmt.Sprint(p.Value)
					if p.Value == tc.actor.UserID() {
						value = "me"
					}
					got += fmt.Sprintf("%s %s %s", p.Column, p.Op, value)
				}
				got += "]"
			}
			if got += "]"; got != tc.want {
				t.Fatalf("ownerScope = %s, want %s", got, tc.want)
			}
		})
	}
	ids, err := assignedClients(context.Background(), assignedTx{raw: `["c-behind-my-deal"]`}, grantActor(t, now, telesale))
	if err != nil || len(ids) != 1 || ids[0] != "c-behind-my-deal" {
		t.Fatalf("assigned clients = %v, %v", ids, err)
	}
	if ids, err := assignedClients(context.Background(), assignedTx{raw: `null`}, grantActor(t, now, telesale)); err != nil || len(ids) != 0 {
		t.Fatalf("no assignments = %v, %v", ids, err)
	}
}
