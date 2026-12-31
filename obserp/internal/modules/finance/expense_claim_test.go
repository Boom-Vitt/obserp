package finance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

const (
	claimID       = "c5170000-0000-4000-8000-000000000001"
	claimOrg      = "c5170000-0000-4000-8000-000000000002"
	claimOtherOrg = "c5170000-0000-4000-8000-000000000003"
	claimantID    = "c5170000-0000-4000-8000-000000000011"
	managerID     = "c5170000-0000-4000-8000-000000000012"
	ownerID       = "c5170000-0000-4000-8000-000000000013"
	colleagueID   = "c5170000-0000-4000-8000-000000000014"
)

type claimDBError struct{ state, message string }

func (e *claimDBError) Error() string           { return "database operation could not be completed" }
func (e *claimDBError) SQLState() string        { return e.state }
func (e *claimDBError) BusinessMessage() string { return e.message }

// claimDB answers like PostgreSQL for one claim: the read policy of expense_claims, the refusals of
// transition_expense_claim in their order, and a rollback when the transaction fails.
type claimDB struct {
	claim    erpwire.Row
	lines    []erpwire.Row
	manager  any
	failNext error // what the next transition raises instead
	moves    []string
	review   string
}

func newClaimDB(status string) *claimDB {
	db := &claimDB{
		claim: erpwire.Row{"id": claimID, "org_id": claimOrg, "number": "EXP-2026-0007", "employee": claimantID, "title": "เดินทาง", "status": status, "submitted_at": nil, "decision_note": nil},
		lines: []erpwire.Row{
			{"org_id": claimOrg, "claim_id": claimID, "spent_on": "2026-12-01", "category": "travel", "description": "Taxi", "amount_satang": json.Number("12050")},
			{"org_id": claimOrg, "claim_id": claimID, "spent_on": "2026-12-02", "category": "other", "description": "Parking", "amount_satang": json.Number("4001")},
		},
		manager: managerID,
	}
	if status != "draft" {
		db.claim["submitted_at"] = "2026-12-03T02:00:00+00:00"
	}
	if status == "rejected" {
		db.claim["decision_note"] = "Receipt is unreadable"
	}
	return db
}

func (db *claimDB) Read(_ context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&claimReadTx{claimTx{db: db, actor: actor}})
}

func (db *claimDB) Write(_ context.Context, actor erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	before, moves := maps.Clone(db.claim), slices.Clone(db.moves)
	err := fn(&claimWriteTx{claimTx: claimTx{db: db, actor: actor}})
	if err != nil {
		db.claim, db.moves = before, moves
	}
	return err
}

type claimTx struct {
	db    *claimDB
	actor erpwire.Actor
}
type claimReadTx struct{ claimTx }
type claimWriteTx struct {
	claimTx
	erpwire.WriteTx // Insert, Update and Delete must not be called
}

func (tx *claimReadTx) ReadRPC(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	if name == "transition_expense_claim" {
		return nil, erpwire.ErrForbidden
	}
	return tx.call(name, args)
}
func (tx *claimWriteTx) Command(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	return tx.call(name, args)
}
func (tx *claimWriteTx) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	return tx.claimTx.Select(ctx, q)
}

func (tx *claimTx) visible() bool {
	user := tx.actor.UserID()
	return tx.actor.OrgID() == claimOrg && (user == claimantID || user == ownerID || tx.db.claim["status"] != "draft" && user == tx.db.manager)
}

func (tx *claimTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	var out erpwire.Selection
	rows := map[string][]erpwire.Row{"expense_claims": {tx.db.claim}, "expense_lines": tx.db.lines,
		"expense_receipts":      {{"org_id": claimOrg, "claim_id": claimID, "vendor": "Made Up Taxi", "document_no": nil, "picture_type": "image/png"}},
		"expense_claim_history": {{"org_id": claimOrg, "claim_id": claimID, "kind": "sent", "actor_id": claimantID, "at": "2026-12-03T02:00:00+00:00", "note": nil, "changes": nil}}}[q.Table]
	for _, row := range rows {
		if tx.visible() && !slices.ContainsFunc(q.Where, func(p erpwire.Predicate) bool { return fmt.Sprint(row[p.Column]) != fmt.Sprint(p.Value) }) {
			out.Rows = append(out.Rows, maps.Clone(row))
		}
	}
	return out, nil
}

func (tx *claimTx) call(name string, args erpwire.Row) (json.RawMessage, error) {
	if args["p_org_id"] != tx.actor.OrgID() {
		return nil, erpwire.ErrForbidden
	}
	db, user := tx.db, tx.actor.UserID()
	switch name {
	case "expense_approval_assignments":
		return json.Marshal([]erpwire.Row{{"claim_id": "other", "manager_id": user}, {"claim_id": claimID, "manager_id": db.manager}})
	case "my_expense_approver":
		return json.Marshal(erpwire.Row{"assigned": db.manager != nil, "name": "Made Up Manager"})
	case "record_activity_assignees":
		return json.RawMessage(`[{"user_id":"` + claimantID + `","full_name":"Made Up Claimant","active":true},{"user_id":"` + managerID + `","full_name":"Made Up Manager","active":true}]`), nil
	case "expense_seen_before":
		return json.RawMessage(`{"seen":false,"same_picture":false,"numbers":[]}`), nil
	case "transition_expense_claim":
	default:
		return nil, errors.New("unexpected function " + name)
	}
	if db.failNext != nil {
		err := db.failNext
		db.failNext = nil
		return nil, err
	}
	refuse := func(message string) (json.RawMessage, error) { return nil, &claimDBError{"P0001", message} }
	from, to := db.claim["status"].(string), args["p_status"].(string)
	switch {
	case !tx.visible():
		return refuse("Expense claim unavailable")
	case (to == "approved" || to == "rejected") && (user == claimantID || user != db.manager):
		return refuse("Only the assigned manager may decide expense claims")
	case (to == "submitted" || to == "draft") && user != claimantID:
		return refuse("Only the claimant may submit, withdraw or reopen an expense claim")
	case from == to:
		return json.RawMessage(`null`), nil
	case !slices.Contains([]string{"draft>submitted", "submitted>draft", "submitted>approved", "submitted>rejected", "approved>rejected", "rejected>draft"}, from+">"+to):
		return refuse("Invalid expense transition")
	case to == "submitted" && db.manager == nil:
		return refuse("Ask an administrator to assign your manager for this year")
	case to == "submitted" && len(db.lines) == 0:
		return refuse("Add expense lines first")
	case to == "submitted" && db.review != "" && args["p_reviewed"] != db.review:
		return nil, &claimDBError{"OBE01", "Review the matching expense claims"}
	}
	db.claim["status"], db.claim["decision_note"], db.claim["submitted_at"] = to, nil, "2026-12-03T02:00:00+00:00"
	if to == "rejected" {
		db.claim["decision_note"] = args["p_note"]
	}
	if to == "draft" {
		db.claim["submitted_at"] = nil
	}
	db.moves = append(db.moves, from+">"+to)
	return json.RawMessage(`null`), nil
}

func callClaim(t *testing.T, db *claimDB, user, org, method, path, body string, permissions ...string) (int, map[string]any) {
	t.Helper()
	now := time.Now()
	if len(permissions) == 0 {
		permissions = []string{"expenses:access"}
		if user == managerID {
			permissions = append(permissions, "expenses:approve")
		}
	}
	role := erpwire.Member
	if user == ownerID {
		role = erpwire.Owner
	}
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{UserID: user, OrgID: org, Role: role, Permissions: permissions}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(db, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, "/api/v2/finance/expenses/"+path, strings.NewReader(body)))
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%s %s may be cached", method, path)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
	}
	return rec.Code, out
}

func TestExpenseClaimShowsWhoMayDoWhat(t *testing.T) {
	code, got := callClaim(t, newClaimDB("submitted"), managerID, claimOrg, "GET", "claim?id="+claimID, "")
	raw, _ := json.Marshal(got)
	want := `{"approver":"Made Up Manager","can_decide":true,"can_edit":false,"can_submit":false,"category":"เดินทาง","claim_no":"EXP-2026-0007","claimant":"Made Up Claimant","document_no":null,"has_picture":true,` +
		`"history":[{"at":"2026-12-03T02:00:00+00:00","by":"Made Up Claimant","changes":null,"kind":"sent","note":null}],"id":"` + claimID + `",` +
		`"lines":[{"amount_satang":12050,"category":"travel","description":"Taxi","spent_on":"2026-12-01"},{"amount_satang":4001,"category":"other","description":"Parking","spent_on":"2026-12-02"}],` +
		`"note":null,"seen_before":{"numbers":[],"same_picture":false,"seen":false},"status":"submitted","submitted_at":"2026-12-03T02:00:00+00:00","total_satang":16051,"vendor":"Made Up Taxi"}`
	if code != 200 || string(raw) != want {
		t.Fatalf("claim = %d\n%s\nwant\n%s", code, raw, want)
	}
	for _, tc := range []struct {
		user, status      string
		code              int
		decide, canSubmit bool
	}{
		{claimantID, "draft", 200, false, true},
		{claimantID, "submitted", 200, false, false},
		{claimantID, "rejected", 200, false, true},
		{claimantID, "approved", 200, false, false},
		{managerID, "draft", 404, false, false},
		{managerID, "approved", 200, false, false},
		{managerID, "rejected", 200, false, false},
		{ownerID, "submitted", 200, false, false},
		{ownerID, "draft", 200, false, false},
		{colleagueID, "submitted", 404, false, false},
	} {
		code, got := callClaim(t, newClaimDB(tc.status), tc.user, claimOrg, "GET", "claim?id="+claimID, "")
		if code != tc.code || code == 200 && (got["can_decide"] != tc.decide || got["can_submit"] != tc.canSubmit) || code == 404 && got["error"] != "expense_not_found" {
			t.Errorf("%+v = %d %v", tc, code, got)
		}
	}
	if _, got := callClaim(t, newClaimDB("rejected"), claimantID, claimOrg, "GET", "claim?id="+claimID, ""); got["note"] != "Receipt is unreadable" {
		t.Errorf("returned note = %v", got["note"])
	}
	if code, got := callClaim(t, newClaimDB("submitted"), managerID, claimOtherOrg, "GET", "claim?id="+claimID, ""); code != 404 || got["error"] != "expense_not_found" {
		t.Errorf("other organization = %d %v", code, got)
	}
	if code, _ := callClaim(t, newClaimDB("submitted"), managerID, claimOrg, "GET", "claim?id="+claimID, "", "work:access"); code != 403 {
		t.Errorf("without expenses:access = %d", code)
	}
}

func TestExpenseApproverIsShownBeforeSending(t *testing.T) {
	if code, got := callClaim(t, newClaimDB("draft"), claimantID, claimOrg, "GET", "approver", ""); code != 200 || got["assigned"] != true || got["name"] != "Made Up Manager" {
		t.Errorf("approver = %d %v", code, got)
	}
	if code, _ := callClaim(t, newClaimDB("draft"), claimantID, claimOrg, "GET", "approver", "", "work:access"); code != 403 {
		t.Errorf("without expenses:access = %d", code)
	}
	if code, _ := callClaim(t, newClaimDB("draft"), claimantID, claimOrg, "POST", "approver", "{}"); code != 405 {
		t.Errorf("POST = %d", code)
	}
}

func TestExpenseDecision(t *testing.T) {
	body := func(decision, note string) string {
		raw, _ := json.Marshal(map[string]string{"id": claimID, "decision": decision, "note": note, "submitted_at": "2026-12-03T02:00:00+00:00"})
		return string(raw)
	}
	earlier := func(decision, note string) string { return strings.Replace(body(decision, note), "12-03", "12-02", 1) }
	readOnly := newClaimDB("submitted")
	if code, got := callClaim(t, readOnly, managerID, claimOrg, "GET", "claim?id="+claimID, "", "expenses:access"); code != 200 || got["can_decide"] != false {
		t.Errorf("view after approval rights removed = %d %v", code, got)
	}
	for _, request := range []string{body("approve", ""), body("return", "Fix total")} {
		if code, got := callClaim(t, readOnly, managerID, claimOrg, "POST", "decide", request, "expenses:access"); code != 403 || got["error"] != "expense_not_yours" || len(readOnly.moves) != 0 {
			t.Errorf("access alone = %d %v, moves %v", code, got, readOnly.moves)
		}
	}
	for _, tc := range []struct {
		name, user, org, status, body string
		code                          int
		refusal, after                string
	}{
		{"manager approves", managerID, claimOrg, "submitted", body("approve", ""), 200, "", "approved"},
		{"manager returns", managerID, claimOrg, "submitted", body("return", " Receipt is unreadable\nSend it again "), 200, "", "rejected"},
		{"claimant", claimantID, claimOrg, "submitted", body("approve", ""), 403, "expense_not_yours", "submitted"},
		{"owner who is not the manager", ownerID, claimOrg, "submitted", body("approve", ""), 403, "expense_not_yours", "submitted"},
		{"other staff", colleagueID, claimOrg, "submitted", body("approve", ""), 404, "expense_not_found", "submitted"},
		{"other organization", managerID, claimOtherOrg, "submitted", body("approve", ""), 404, "expense_not_found", "submitted"},
		{"approval of an earlier sending", managerID, claimOrg, "submitted", earlier("approve", ""), 409, "expense_changed", "submitted"},
		{"return of an earlier sending", managerID, claimOrg, "submitted", earlier("return", "Receipt is unreadable"), 409, "expense_changed", "submitted"},
		{"approval that names no sending", managerID, claimOrg, "submitted", `{"id":"` + claimID + `","decision":"approve"}`, 409, "expense_changed", "submitted"},
		{"claimant on an earlier sending", claimantID, claimOrg, "submitted", earlier("approve", ""), 403, "expense_not_yours", "submitted"},
		{"already approved", managerID, claimOrg, "approved", body("approve", ""), 409, "expense_already_decided", "approved"},
		// transition_expense_claim can turn an approval back; this screen decides a waiting claim only.
		{"return after approval", managerID, claimOrg, "approved", body("return", "Changed my mind"), 409, "expense_already_decided", "approved"},
		{"already returned", managerID, claimOrg, "rejected", body("approve", ""), 409, "expense_already_decided", "rejected"},
		{"owner on a decided claim", ownerID, claimOrg, "approved", body("return", "No"), 403, "expense_not_yours", "approved"},
		{"return without a note", managerID, claimOrg, "submitted", body("return", " \n "), 422, "invalid_note", "submitted"},
		{"return with a long note", managerID, claimOrg, "submitted", body("return", strings.Repeat("ก", 2001)), 422, "invalid_note", "submitted"},
		{"longest note", managerID, claimOrg, "submitted", body("return", strings.Repeat("ก", 2000)), 200, "", "rejected"},
		{"approve with a note the claim cannot keep", managerID, claimOrg, "submitted", body("approve", "Fine"), 422, "invalid_note", "submitted"},
		{"unknown decision", managerID, claimOrg, "submitted", body("paid", ""), 400, "bad_request", "submitted"},
		{"unknown field", managerID, claimOrg, "submitted", `{"id":"` + claimID + `","decision":"approve","manager_id":"x"}`, 400, "bad_request", "submitted"},
		{"bad id", managerID, claimOrg, "submitted", `{"id":"ex1","decision":"approve"}`, 404, "expense_not_found", "submitted"},
	} {
		db := newClaimDB(tc.status)
		code, got := callClaim(t, db, tc.user, tc.org, "POST", "decide", tc.body)
		if code != tc.code || db.claim["status"] != tc.after || tc.refusal != "" && got["error"] != tc.refusal || tc.refusal == "" && (got["status"] != tc.after || got["can_decide"] != false) {
			t.Errorf("%s = %d %v, claim is %v", tc.name, code, got, db.claim["status"])
		}
	}
	db := newClaimDB("submitted")
	if _, got := callClaim(t, db, managerID, claimOrg, "POST", "decide", body("return", " Receipt is unreadable ")); got["note"] != "Receipt is unreadable" {
		t.Errorf("stored note = %v", got["note"])
	}
	// Someone else won the race: run again, then report what they left.
	db = newClaimDB("submitted")
	db.failNext = &claimDBError{state: "40001"}
	if code, _ := callClaim(t, db, managerID, claimOrg, "POST", "decide", body("approve", "")); code != 200 || len(db.moves) != 1 {
		t.Errorf("after a lost race = %d, moves %v", code, db.moves)
	}
	for _, unknown := range []*claimDBError{{"P0001", ""}, {"P0001", "Product unavailable"}, {"22023", "Invalid expense transition"}} {
		db = newClaimDB("submitted")
		db.failNext = unknown
		if code, got := callClaim(t, db, managerID, claimOrg, "POST", "decide", body("approve", "")); code != 500 || got["error"] != "internal_error" {
			t.Errorf("unknown refusal %+v = %d %v", unknown, code, got)
		}
	}
	if code, _ := callClaim(t, newClaimDB("submitted"), managerID, claimOrg, "GET", "decide", ""); code != 405 {
		t.Errorf("GET decide = %d", code)
	}
}

func TestExpenseSubmitReview(t *testing.T) {
	t.Run("identified duplicate", func(t *testing.T) {
		db := newClaimDB("draft")
		db.failNext = &claimDBError{"OBE02", "This receipt has already been submitted"}
		code, got := callClaim(t, db, claimantID, claimOrg, "POST", "submit", `{"id":"`+claimID+`"}`)
		if code != 422 || got["error"] != "expense_receipt_exists" || db.claim["status"] != "draft" {
			t.Errorf("duplicate: %d %v", code, got)
		}
	})
	db := newClaimDB("rejected")
	db.review = strings.Repeat("b", 64)
	post := func(token string) (int, map[string]any) {
		return callClaim(t, db, claimantID, claimOrg, "POST", "submit", `{"id":"`+claimID+`","reviewed":"`+token+`"}`)
	}
	for _, token := range []string{"", strings.Repeat("a", 64)} {
		code, got := post(token)
		if code != 422 || got["error"] != "expense_review_required" || db.claim["status"] != "rejected" || db.claim["decision_note"] != "Receipt is unreadable" || len(db.moves) != 0 {
			t.Errorf("unreviewed correction = %d %v, %v, moves %v", code, got, db.claim, db.moves)
		}
	}
	if code, got := post("bad"); code != 400 || got["error"] != "bad_request" {
		t.Errorf("malformed review = %d %v", code, got)
	}
	for range 2 {
		if code, got := post(db.review); code != 200 || got["status"] != "submitted" || len(db.moves) != 2 {
			t.Errorf("confirmed correction = %d %v, moves %v", code, got, db.moves)
		}
	}
}

func TestExpenseSubmit(t *testing.T) {
	for _, tc := range []struct {
		name, user, org, status string
		change                  func(*claimDB)
		code                    int
		refusal, after          string
		moves                   int
	}{
		{"claimant", claimantID, claimOrg, "draft", nil, 200, "", "submitted", 1},
		{"again", claimantID, claimOrg, "submitted", nil, 200, "", "submitted", 0},
		{"returned, then resubmitted", claimantID, claimOrg, "rejected", nil, 200, "", "submitted", 2},
		{"approved", claimantID, claimOrg, "approved", nil, 409, "expense_already_decided", "approved", 0},
		{"owner", ownerID, claimOrg, "draft", nil, 403, "expense_not_yours", "draft", 0},
		{"manager of a returned claim", managerID, claimOrg, "rejected", nil, 403, "expense_not_yours", "rejected", 0},
		{"manager of a waiting claim", managerID, claimOrg, "submitted", nil, 403, "expense_not_yours", "submitted", 0},
		{"colleague", colleagueID, claimOrg, "draft", nil, 404, "expense_not_found", "draft", 0},
		{"other organization", claimantID, claimOtherOrg, "draft", nil, 404, "expense_not_found", "draft", 0},
		{"no manager", claimantID, claimOrg, "draft", func(db *claimDB) { db.manager = nil }, 422, "no_manager", "draft", 0},
		{"no lines", claimantID, claimOrg, "draft", func(db *claimDB) { db.lines = nil }, 422, "no_lines", "draft", 0},
		{"returned, no manager now: stays returned with its note", claimantID, claimOrg, "rejected", func(db *claimDB) { db.manager = nil }, 422, "no_manager", "rejected", 0},
	} {
		db := newClaimDB(tc.status)
		note := db.claim["decision_note"]
		if tc.change != nil {
			tc.change(db)
		}
		code, got := callClaim(t, db, tc.user, tc.org, "POST", "submit", `{"id":"`+claimID+`"}`)
		if code != tc.code || db.claim["status"] != tc.after || len(db.moves) != tc.moves || tc.refusal != "" && (got["error"] != tc.refusal || db.claim["decision_note"] != note) ||
			tc.refusal == "" && (got["status"] != "submitted" || got["can_submit"] != false) {
			t.Errorf("%s = %d %v, claim is %v after %v", tc.name, code, got, db.claim["status"], db.moves)
		}
	}
	// Someone of several branches who chose none: told so, and nothing was saved.
	db := newClaimDB("draft")
	db.failNext = &claimDBError{"22023", "Choose an operating site before creating this record"}
	if code, got := callClaim(t, db, claimantID, claimOrg, "POST", "submit", `{"id":"`+claimID+`"}`); code != 422 || got["error"] != "choose_operating_site" {
		t.Errorf("no branch chosen = %d %v", code, got)
	}
	if code, _ := callClaim(t, newClaimDB("draft"), claimantID, claimOrg, "POST", "submit", `{"id":"`+claimID+`","status":"approved"}`); code != 400 {
		t.Errorf("unknown field = %d", code)
	}
}
