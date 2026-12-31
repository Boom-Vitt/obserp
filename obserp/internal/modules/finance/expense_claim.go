package finance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

// One expense claim: read it, send it for approval, approve or return it. public.transition_expense_claim
// alone decides who may do what; these handlers read through the caller's own row access and name its refusals.

type expenseLine struct {
	SpentOn      any   `json:"spent_on"`
	Category     any   `json:"category"`
	Description  any   `json:"description"`
	AmountSatang int64 `json:"amount_satang"`
}

type expenseClaim struct {
	ID          string        `json:"id"`
	ClaimNo     any           `json:"claim_no"`
	Claimant    string        `json:"claimant"`
	Category    any           `json:"category"` // as the employee put it; a line's category is the cost category
	Vendor      any           `json:"vendor"`
	DocumentNo  any           `json:"document_no"`
	HasPicture  bool          `json:"has_picture"`
	Approver    string        `json:"approver"` // who has it, while it waits
	Status      string        `json:"status"`
	TotalSatang int64         `json:"total_satang"`
	SubmittedAt any           `json:"submitted_at"`
	Lines       []expenseLine `json:"lines"`
	CanDecide   bool          `json:"can_decide"`
	CanSubmit   bool          `json:"can_submit"`
	CanEdit     bool          `json:"can_edit"`
	Note        any           `json:"note"`
	// The same receipt on another claim: the claimant reads the numbers of their own claims only.
	SeenBefore json.RawMessage `json:"seen_before"`
	History    []expenseEvent  `json:"history"`

	mine, managed bool
}

type expenseEvent struct {
	Kind    any    `json:"kind"`
	By      string `json:"by"`
	At      any    `json:"at"`
	Note    any    `json:"note"`
	Changes any    `json:"changes"`
}

var (
	errExpenseNotFound = &rpcutil.Refusal{Status: http.StatusNotFound, Code: "expense_not_found"}
	errExpenseNotYours = &rpcutil.Refusal{Status: http.StatusForbidden, Code: "expense_not_yours"}
	errExpenseDecided  = &rpcutil.Refusal{Status: http.StatusConflict, Code: "expense_already_decided"}
	errExpenseChanged  = &rpcutil.Refusal{Status: http.StatusConflict, Code: "expense_changed"}
	errExpenseClosed   = &rpcutil.Refusal{Status: http.StatusConflict, Code: "expense_not_editable"}
	errExpenseNote     = &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "invalid_note"}
	errPatientData     = &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "patient_data_blocked"}
)

// expenseRefusals names the messages of transition_expense_claim, save_expense_receipt and remove_expense_picture; any other error stays generic.
var expenseRefusals = map[string]error{
	"Expense claim unavailable":                                         errExpenseNotFound,
	"Only the assigned manager may decide expense claims":               errExpenseNotYours,
	"Only the claimant may submit, withdraw or reopen an expense claim": errExpenseNotYours,
	"Invalid expense transition":                                        errExpenseDecided,
	"Expense claim is not open for changes":                             errExpenseClosed,
	"Reverse the previous posting before changing this claim":           &rpcutil.Refusal{Status: http.StatusConflict, Code: "expense_reversal_required"},
	"Expense claim has no single receipt":                               errExpenseClosed,
	"Rejection reason required":                                         errExpenseNote,
	"Ask an administrator to assign your manager for this year":         &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "no_manager"},
	"Add expense lines first":                                           &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "no_lines"},
}

// screenExpense refuses a claim whose typed words are patient data. The number is read as a document number, so a
// receipt numbered "0012345/69" is not taken for a bare hospital number; one with an HN or AN label is.
func screenExpense(documentNo string, texts ...string) error {
	all := strings.Join(append([]string{"#" + documentNo}, texts...), "\n")
	if phiguard.Check(phiguard.Field{Name: "expense", Text: all}) != nil || phiguard.MedicalOverlay(all) {
		return errPatientData
	}
	return nil
}

type expenseSelect func(context.Context, erpwire.Select) (erpwire.Selection, error)
type expenseCall func(context.Context, string, erpwire.Row) (json.RawMessage, error)

func (h *Handler) readExpenseClaim(ctx context.Context, actor erpwire.Actor, sel expenseSelect, call expenseCall, id string) (expenseClaim, error) {
	claims, err := sel(ctx, erpwire.Select{
		Table: "expense_claims", Columns: []string{"id", "number", "employee", "title", "status", "submitted_at", "decision_note"},
		Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "id", Op: erpwire.Equal, Value: id}}, Limit: 1,
	})
	if err != nil {
		return expenseClaim{}, err
	}
	if len(claims.Rows) == 0 {
		return expenseClaim{}, errExpenseNotFound
	}
	row := claims.Rows[0]
	employee, _ := row["employee"].(string)
	status, _ := row["status"].(string)
	claim := expenseClaim{ID: id, ClaimNo: row["number"], Category: row["title"], Status: status, SubmittedAt: row["submitted_at"], Note: row["decision_note"],
		Lines: []expenseLine{}, History: []expenseEvent{}, mine: employee == actor.UserID()}

	lines, err := sel(ctx, erpwire.Select{
		Table: "expense_lines", Columns: []string{"spent_on", "category", "description", "amount_satang"},
		Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "claim_id", Op: erpwire.Equal, Value: id}},
		Order: []erpwire.Order{{Column: "position"}, {Column: "id"}}, Limit: 1000,
	})
	if err != nil {
		return expenseClaim{}, err
	}
	if lines.HasMore {
		return expenseClaim{}, errors.New("expense claim has too many lines to total")
	}
	for _, line := range lines.Rows {
		amount, ok := rpcutil.SatangFromRow(line, "amount_satang")
		if !ok {
			return expenseClaim{}, errors.New("expense line has no exact amount")
		}
		claim.TotalSatang += int64(amount)
		claim.Lines = append(claim.Lines, expenseLine{line["spent_on"], line["category"], line["description"], int64(amount)})
	}

	managers, names, err := expensePeople(ctx, actor, call)
	if err != nil {
		return expenseClaim{}, err
	}
	claim.managed = managers[id] == actor.UserID() && !claim.mine && actor.AuthorizeModule("expenses", "approve", h.now()) == nil
	claim.Claimant = names[employee]
	if status == "submitted" {
		claim.Approver = names[managers[id]]
	}
	claim.CanDecide = claim.managed && status == "submitted"
	claim.CanSubmit = claim.mine && (status == "draft" || status == "rejected")
	claim.CanEdit = claim.CanSubmit && len(claim.Lines) == 1 && !actor.Auditor()
	return claim, readExpenseReceipt(ctx, actor, sel, call, names, &claim)
}

// expensePeople returns who decides each claim the caller may see, and the names in the workspace, by id.
func expensePeople(ctx context.Context, actor erpwire.Actor, call expenseCall) (managers, names map[string]string, err error) {
	var assigned []struct {
		ClaimID   string `json:"claim_id"`
		ManagerID string `json:"manager_id"`
	}
	var people []struct {
		UserID   string `json:"user_id"`
		FullName string `json:"full_name"`
	}
	for name, out := range map[string]any{"expense_approval_assignments": &assigned, "record_activity_assignees": &people} {
		raw, err := call(ctx, name, erpwire.Row{"p_org_id": actor.OrgID()})
		if err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, nil, err
		}
	}
	managers, names = map[string]string{}, map[string]string{}
	for _, a := range assigned {
		managers[a.ClaimID] = a.ManagerID
	}
	for _, p := range people {
		names[p.UserID] = p.FullName
	}
	return managers, names, nil
}

// GET /api/v2/finance/expenses/claim?id=
func (h *Handler) handleExpenseClaim(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := h.expenseActor(w, r, "")
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	if !expenseID(id) {
		rpcutil.WriteError(w, errExpenseNotFound)
		return
	}
	var claim expenseClaim
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) (err error) {
		claim, err = h.readExpenseClaim(ctx, actor, tx.Select, tx.ReadRPC, id)
		return err
	})
	writeExpenseClaim(w, claim, err)
}

// GET /api/v2/finance/expenses/approver → {"assigned":bool,"name":string|null}: who decides a claim the caller sends now.
func (h *Handler) handleExpenseApprover(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := h.expenseActor(w, r, "")
	if !ok {
		return
	}
	var approver json.RawMessage
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) (err error) {
		approver, err = tx.ReadRPC(ctx, "my_expense_approver", erpwire.Row{"p_org_id": actor.OrgID()})
		return err
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, approver)
}

// POST /api/v2/finance/expenses/decide {"id","decision":"approve"|"return","note","submitted_at"}
func (h *Handler) handleExpenseDecide(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string `json:"id"`
		Decision    string `json:"decision"`
		Note        string `json:"note"`
		SubmittedAt string `json:"submitted_at"` // of the sending the approver read
	}
	h.changeExpense(w, r, 32*1024, &req, func(context.Context, erpwire.Actor) (string, error) {
		status := map[string]string{"approve": "approved", "return": "rejected"}[req.Decision]
		req.Note = strings.TrimSpace(req.Note)
		switch {
		case status == "":
			return "", erpwire.ErrBadArguments
		// The claim keeps a note only when it is returned, so an approval cannot take one.
		case (status == "rejected") != (req.Note != ""), !validExpenseNote(req.Note):
			return "", errExpenseNote
		}
		if err := screenExpense("", req.Note); err != nil {
			return "", err
		}
		req.Decision = status
		return req.ID, nil
	}, func(_ expenseCall, claim expenseClaim, move func(status string, note any) error) error {
		switch {
		case !claim.managed:
			return errExpenseNotYours
		case !claim.CanDecide:
			return errExpenseDecided
		// Returned or withdrawn, corrected and sent again since: nobody approves an amount they did not see.
		case claim.SubmittedAt != any(req.SubmittedAt):
			return errExpenseChanged
		}
		if req.Note != "" {
			return move(req.Decision, req.Note)
		}
		return move(req.Decision, nil)
	})
}

// POST /api/v2/finance/expenses/submit {"id","reviewed"?} sends a draft or returned claim to the claimant's manager.
func (h *Handler) handleExpenseSubmit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Reviewed string `json:"reviewed"`
	}
	h.changeExpense(w, r, 32*1024, &req, func(context.Context, erpwire.Actor) (string, error) {
		if !validExpenseReview(req.Reviewed) {
			return "", erpwire.ErrBadArguments
		}
		return req.ID, nil
	}, func(_ expenseCall, claim expenseClaim, move func(status string, detail any) error) error {
		if claim.mine && claim.Status == "rejected" {
			if err := move("draft", nil); err != nil {
				return err
			}
		}
		return move("submitted", req.Reviewed) // a claim that already waits stays as it is
	})
}

// changeExpense decodes req, then reads the claim, changes it and reads it again in one transaction.
func (h *Handler) changeExpense(w http.ResponseWriter, r *http.Request, maxBody int64, req any, check func(context.Context, erpwire.Actor) (string, error),
	change func(expenseCall, expenseClaim, func(string, any) error) error) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	ctx, actor, ok := h.expenseActor(w, r, "record:write")
	if !ok {
		return
	}
	store, ok := h.store.(erpwire.Store)
	if !ok {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	if err := rpcutil.DecodeJSON(r, maxBody, req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	id, err := check(ctx, actor)
	if err == nil && !expenseID(id) {
		err = errExpenseNotFound
	}
	var claim expenseClaim
	if err == nil {
		err = rpcutil.WriteRetry(ctx, store, actor, func(tx erpwire.WriteTx) (err error) {
			if claim, err = h.readExpenseClaim(ctx, actor, tx.Select, tx.Command, id); err != nil {
				return err
			}
			if err = change(tx.Command, claim, func(status string, detail any) error {
				args := erpwire.Row{"p_org_id": actor.OrgID(), "p_claim_id": id, "p_status": status}
				if status == "submitted" && detail != "" {
					args["p_reviewed"] = detail
				} else if status == "rejected" {
					args["p_note"] = detail
				}
				_, err := tx.Command(ctx, "transition_expense_claim", args)
				return err
			}); err != nil {
				return err
			}
			claim, err = h.readExpenseClaim(ctx, actor, tx.Select, tx.Command, id)
			return err
		})
	}
	writeExpenseClaim(w, claim, err)
}

// A manager needs access and approval, without the create grant ModuleResolver would ask of a POST.
// readExpenseClaim checks approval again for each decision.
func (h *Handler) expenseActor(w http.ResponseWriter, r *http.Request, capability erpwire.Capability) (context.Context, erpwire.Actor, bool) {
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, capability)
	if !ok {
		return ctx, actor, false
	}
	err := actor.AuthorizeModule("expenses", "access", now)
	if err == nil && h.store == nil {
		err = erpwire.ErrAuthUnavailable
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return ctx, actor, false
	}
	return ctx, actor, true
}

func expenseID(id string) bool { return len(id) == 36 && uuid.Validate(id) == nil }

// validExpenseNote allows line breaks and tabs; the length is the limit of expense_claims.decision_note.
func validExpenseNote(note string) bool {
	return utf8.RuneCountInString(note) <= 2000 && strings.IndexFunc(note, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) < 0
}

func writeExpenseClaim(w http.ResponseWriter, claim expenseClaim, err error) {
	var db interface {
		SQLState() string
		BusinessMessage() string
	}
	if errors.As(err, &db) {
		switch db.SQLState() {
		case "OBE01":
			err = &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "expense_review_required"}
		case "OBE02":
			err = &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "expense_receipt_exists"}
		case "P0001":
			if refusal := expenseRefusals[db.BusinessMessage()]; refusal != nil {
				err = refusal
			}
		}
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, claim)
}
