package main

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

// Nobody lowers patient receivables alone beyond the money received, whatever their role. Insurer and SSO
// remittances are posted as manual entries, so those stay open to the claims desk.
func TestManualJournalCannotWriteOffPatientReceivables(t *testing.T) {
	t.Parallel()
	call, actors := erpTestAPI(t, true)
	actors["claims"] = businessTestActor(t, "ar_claims_acct", actors["member-a"].UserID(), actors["owner-a"].OrgID(),
		"finance:access finance:create finance:edit claims:access claims:create")
	const journals = "/api/v2/erp/accounting/journal-entries"
	entry := func(debit string, satang int64) map[string]any {
		return map[string]any{"date": "2026-12-21", "lines": []map[string]any{
			{"account": debit, "debit_satang": satang}, {"account": "1131", "credit_satang": satang}}}
	}
	acc := func() map[string]any {
		_, ov := call("owner-a", http.MethodGet, "/api/v2/erp/overview", nil)
		return ov["accounting"].(map[string]any)
	}
	var revenue string
	for _, e := range acc()["journal_entries"].([]any) {
		if e := e.(map[string]any); e["memo"] == "Outpatient and inpatient revenue recognised" {
			revenue = e["id"].(string)
		}
	}
	if revenue == "" {
		t.Fatal("the seeded revenue entry is missing")
	}
	before := acc()["journal_count"]
	for _, who := range []string{"claims", "owner-a"} {
		for name, body := range map[string]map[string]any{
			"returns":           entry("4190", 5_000_000_00),
			"expense":           entry("5240", 1_00),
			"trade receivables": entry("1130", 1_00),
			"reversal":          {"date": "2026-12-21", "reverses": revenue},
		} {
			if status, res := call(who, http.MethodPost, journals, body); status != http.StatusUnprocessableEntity || res["error"] != "receivable_write_off" {
				t.Errorf("%s by %s = %d %v", name, who, status, res)
			}
		}
	}
	if after := acc()["journal_count"]; after != before {
		t.Fatalf("a refused write-off posted: %v entries, had %v", after, before)
	}
	status, paid := call("claims", http.MethodPost, journals, entry("1120", 1_250_000_00))
	if status != http.StatusOK {
		t.Fatalf("insurer remittance = %d %v", status, paid)
	}
	if status, res := call("claims", http.MethodPost, journals, map[string]any{"date": "2026-12-21", "reverses": paid["id"]}); status != http.StatusOK {
		t.Fatalf("correcting a wrong remittance = %d %v", status, res)
	}
}

// The second person on a drafted journal: never the drafter, and a write-off also needs the approval limit.
func TestAuthorizeJournalApproval(t *testing.T) {
	t.Parallel()
	_, actors := erpTestAPI(t, false)
	maker, checker := actors["owner-a"], actors["checker"]
	draft := func(by, debit string) erpActionProposal {
		return erpActionProposal{OrgID: maker.OrgID(), ActionType: "draft_journal_entry", ProposedByUserID: by,
			Payload: map[string]any{"lines": []any{
				map[string]any{"account": debit, "debit_satang": float64(100_00)},
				map[string]any{"account": "1131", "credit_satang": float64(100_00)}}}}
	}
	adminID := uuid.NewString()
	membership := businessTestMembership(adminID, maker.OrgID(), erpwire.Admin)
	membership.RoleGrants[0].ApprovalLimitSatang = 0
	admin, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: adminID, Assurance: erpwire.AAL1, ExpiresAt: erpTestNow.Add(time.Hour), FactorStateKnown: true},
		membership, false, erpTestNow)
	if err != nil {
		t.Fatal(err)
	}
	// The ledger's decoder reads "line\u017f" as "lines" too, and the last one wins.
	hidden := draft(maker.UserID(), "1120")
	hidden.Payload["line\u017f"] = draft(maker.UserID(), "4190").Payload["lines"]
	for _, tc := range []struct {
		name  string
		actor erpwire.Actor
		p     erpActionProposal
		want  error
	}{
		{"own draft", maker, draft(maker.UserID(), "1120"), erpwire.ErrForbidden},
		{"own write-off", maker, draft(maker.UserID(), "4190"), erpwire.ErrForbidden},
		{"draft without a maker", checker, draft("", "1120"), erpwire.ErrForbidden},
		{"second owner", checker, draft(maker.UserID(), "1120"), nil},
		{"second owner, write-off", checker, draft(maker.UserID(), "4190"), nil},
		{"admin, remittance", admin, draft(maker.UserID(), "1120"), nil},
		{"admin without a limit, write-off", admin, draft(maker.UserID(), "4190"), erpwire.ErrForbidden},
		{"admin without a limit, write-off behind a remittance", admin, hidden, erpwire.ErrForbidden},
	} {
		if err := authorizeJournalApproval(tc.actor, tc.p, erpTestNow); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
}

// The approver must see that a draft is a write-off, also when its lines use another spelling of the key.
func TestDraftWriteOffIsShownToTheApprover(t *testing.T) {
	t.Parallel()
	lines := []any{map[string]any{"account": "4190", "debit_satang": float64(50_00)}, map[string]any{"account": "1131", "credit_satang": float64(50_00)}}
	for _, key := range []string{"lines", "Lines"} {
		got, err := draftWriteOffSatang(erpActionProposal{ActionType: "draft_journal_entry", Payload: map[string]any{key: lines}})
		if err != nil || got != 50_00 {
			t.Errorf("%s: %d, %v", key, got, err)
		}
	}
	if got, err := draftWriteOffSatang(erpActionProposal{ActionType: "create_expense_claim", Payload: map[string]any{"lines": "text"}}); err != nil || got != 0 {
		t.Errorf("another action = %d, %v", got, err)
	}
}
