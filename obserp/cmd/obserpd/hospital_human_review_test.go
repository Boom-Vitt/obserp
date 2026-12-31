package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestHospitalAIExpenseCorrectionRequiresHumanReview(t *testing.T) {
	t.Parallel()
	store := newBlankMemoryERPStore(newMemoryAuthStore(""), "")
	rt := &daemonRuntime{erpStore: store, memERP: store, now: time.Now}
	rt.erpParity = &erpParityAPI{rt: rt, books: map[string]*erpmodules.Book{}}
	maker := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Member,
		erpwire.RoleGrant{RoleKey: "member", Permissions: []string{"assistant:access", "expenses:access", "expenses:create"}})
	ctx, now := t.Context(), time.Now()
	propose := func(satang int) string {
		t.Helper()
		args := fmt.Sprintf(`{"action_type":"create_expense_claim","rationale":"เบิกค่าเดินทาง","payload":{"date":%q,"amount_satang":%d,"category":"ค่าเดินทาง"}}`, erpmodules.BusinessDate(now), satang)
		res, _, event, ok := rt.executeAgentTool(ctx, nil, maker, &agent.TaintTracker{}, &chatMemoryTurn{actionTurn: actionRouted}, now, "propose_erp_action", args)
		p, _ := event["approval"].(erpActionProposal)
		if !ok || p.Status != "PENDING_APPROVAL" || p.Payload["amount_satang"] != float64(satang) || p.LedgerMutated {
			t.Fatalf("expected review of %d satang, got %s %+v", satang, res, p)
		}
		if len(store.tables["expenses"]) != 0 {
			t.Fatal("expense filed before explicit confirmation")
		}
		return p.ID
	}

	// A plausible typo can pass validation when no receipt is attached.
	wrong := propose(18550)
	rejected, err := rt.decideApproval(ctx, maker, wrong, false, "ยอดที่ถูกต้อง 135.50 บาท", now)
	if err != nil || rejected.Status != "REJECTED" || len(store.tables["expenses"]) != 0 {
		t.Fatalf("reject incorrect amount: %+v, %v", rejected, err)
	}
	corrected := propose(13550)
	if _, err := rt.decideApproval(ctx, maker, wrong, true, "", now); !errors.Is(err, erpmodules.ErrApprovalDecided) || len(store.tables["expenses"]) != 0 {
		t.Fatalf("stale confirmation of rejected amount: %v", err)
	}

	// The maker accepts the suggestion. Finance must still decide the claim.
	accepted, err := rt.decideApproval(ctx, maker, corrected, true, "", now)
	if err != nil || accepted.Status != "APPROVED" || accepted.LedgerMutated {
		t.Fatalf("confirm corrected proposal: %+v, %v", accepted, err)
	}
	rows := store.tables["expenses"]
	if len(rows) != 1 || rows[0]["claim_no"] != accepted.ExecutedRecordRef || rows[0]["net_satang"] != int64(13550) || rows[0]["status"] != "pending" {
		t.Fatalf("want one unapproved claim for 135.50 baht, got %v", rows)
	}
}
