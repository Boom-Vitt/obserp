package finance

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/raster"
	"github.com/google/uuid"
)

// The receipt behind an expense claim: its picture, correcting it, whether it was claimed before, and the claims that
// wait. The database functions of 20261231100521_expense_returns.sql and 20261231100523_review_gaps.sql decide who may do what.

// maxExpenseBody holds a claim with the largest picture the scan accepts, as base64.
const maxExpenseBody = raster.MaxBytes*4/3 + 32*1024

var errExpensePicture = &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "picture_not_scanned"}

// SelfServiceExpense can acknowledge matching bills. Only new manual claims supply receipt details.
type SelfServiceExpense struct {
	Vendor   string `json:"vendor,omitempty"`
	Number   string `json:"document_no,omitempty"`
	Category string `json:"category,omitempty"`
	Reviewed string `json:"reviewed,omitempty"`
}

func validExpenseReview(token string) bool {
	if token == "" {
		return true
	}
	digest, err := hex.DecodeString(token)
	return err == nil && len(digest) == sha256.Size
}

func (m SelfServiceExpense) Payload(auditor, linked bool) (json.RawMessage, error) {
	if !validExpenseReview(m.Reviewed) || linked && (m.Vendor != "" || m.Number != "" || m.Category != "" || m.Reviewed == "") {
		return nil, erpwire.ErrBadArguments
	}
	vendor, v := rpcutil.CleanText(m.Vendor, 200, false)
	number, n := rpcutil.CleanText(m.Number, 64, false)
	category, c := rpcutil.CleanText(m.Category, 120, false)
	if !v || !n || !c {
		return nil, erpwire.ErrBadArguments
	}
	if auditor && (vendor != "" || number != "" || category != "") {
		return nil, erpwire.ErrForbidden
	}
	if err := screenExpense(number, category, vendor); err != nil {
		return nil, err
	}
	m.Vendor, m.Number, m.Category = vendor, number, category
	return json.Marshal(m)
}

// addPicture puts the data URL into row for save_expense_receipt, when it is the picture with this digest.
func addPicture(row erpwire.Row, dataURL, scannedSHA string) error {
	if dataURL == "" {
		return nil
	}
	_, encoded, _ := strings.Cut(dataURL, ";base64,")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	sum := sha256.Sum256(raw)
	if err != nil || len(raw) == 0 || hex.EncodeToString(sum[:]) != scannedSHA {
		return errExpensePicture
	}
	row["receipt_picture"], row["receipt_picture_sha256"], row["receipt_picture_type"] = encoded, scannedSHA, http.DetectContentType(raw)
	return nil
}

// SaveReceipt keeps the receipt of a claim row from expenseRow with the claim.
func SaveReceipt(ctx context.Context, call func(context.Context, string, erpwire.Row) (json.RawMessage, error), orgID, claimID, spentOn string, row erpwire.Row) error {
	_, err := call(ctx, "save_expense_receipt", erpwire.Row{"p_org_id": orgID, "p_claim_id": claimID,
		"p_vendor": row["receipt_vendor"], "p_document_no": row["claim_no"], "p_category": row["category"], "p_spent_on": spentOn, "p_amount_satang": row["net_satang"],
		"p_picture_sha256": row["receipt_picture_sha256"], "p_picture_type": row["receipt_picture_type"], "p_picture": row["receipt_picture"]})
	return err
}

func readExpenseReceipt(ctx context.Context, actor erpwire.Actor, sel expenseSelect, call expenseCall, names map[string]string, claim *expenseClaim) error {
	where := []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "claim_id", Op: erpwire.Equal, Value: claim.ID}}
	receipts, err := sel(ctx, erpwire.Select{Table: "expense_receipts", Columns: []string{"vendor", "document_no", "picture_type"}, Where: where, Limit: 1})
	if err != nil {
		return err
	}
	for _, r := range receipts.Rows {
		claim.Vendor, claim.DocumentNo, claim.HasPicture = r["vendor"], r["document_no"], r["picture_type"] != nil
	}
	// shortcut: the latest 100 events; a receipt returned more often than that needs a page of its own.
	events, err := sel(ctx, erpwire.Select{Table: "expense_claim_history", Columns: []string{"kind", "actor_id", "at", "note", "changes"},
		Where: where, Order: []erpwire.Order{{Column: "id", Descending: true}}, Limit: 100})
	if err != nil {
		return err
	}
	for _, e := range events.Rows {
		by, _ := e["actor_id"].(string)
		claim.History = append(claim.History, expenseEvent{e["kind"], names[by], e["at"], e["note"], e["changes"]})
	}
	claim.SeenBefore, err = call(ctx, "expense_seen_before", erpwire.Row{"p_org_id": actor.OrgID(), "p_claim_id": claim.ID})
	if err == nil && claim.CanSubmit {
		var state struct {
			ReversalRequired bool `json:"reversal_required"`
		}
		err = json.Unmarshal(claim.SeenBefore, &state)
		if state.ReversalRequired {
			claim.CanSubmit, claim.CanEdit = false, false
		}
	}
	return err
}

// POST /api/v2/finance/expenses/edit {"id","claim_no","category","vendor","reviewed_receipt"} corrects a draft or
// returned claim of the caller. A new picture comes with the scan that read it; without a scan_id the old one stays.
func (h *Handler) handleExpenseEdit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
		createExpenseRequest
	}
	var save func(expenseCall) error
	h.changeExpense(w, r, maxExpenseBody, &req, func(ctx context.Context, actor erpwire.Actor) (string, error) {
		receipt := req.ReviewedReceipt
		if receipt == nil || !expenseID(req.ID) {
			return "", erpwire.ErrBadArguments
		}
		scanned := receipt.ScanID != ""
		if !scanned {
			if receipt.Picture != "" {
				return "", errExpensePicture
			}
			receipt.ScanID = req.ID // expenseRow asks for a key; a correction needs none
		}
		row, err := expenseRow(req.createExpenseRequest)
		if err == nil && scanned {
			err = h.checkScanReview(ctx, actor, receipt, row)
		}
		save = func(call expenseCall) error {
			return SaveReceipt(ctx, call, actor.OrgID(), req.ID, receipt.SpentOn, row)
		}
		return req.ID, err
	}, func(call expenseCall, _ expenseClaim, _ func(string, any) error) error {
		return save(call)
	})
}

// GET /api/v2/finance/expenses/picture?id= for whoever may open the claim.
func (h *Handler) handleExpensePicture(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	var picture *struct{ Type, Data string }
	raw, ok := h.readExpense(w, r, http.MethodGet, func(ctx context.Context, actor erpwire.Actor, tx erpwire.ReadTx) (json.RawMessage, error) {
		if !expenseID(id) {
			return nil, errExpenseNotFound
		}
		return tx.ReadRPC(ctx, "expense_picture", erpwire.Row{"p_org_id": actor.OrgID(), "p_claim_id": id})
	})
	if !ok {
		return
	}
	var data []byte
	err := json.Unmarshal(raw, &picture)
	if err == nil && picture == nil {
		err = errExpenseNotFound
	}
	if err == nil {
		// PostgreSQL breaks its base64 into lines; the decoder skips them.
		data, err = base64.StdEncoding.DecodeString(picture.Data)
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	w.Header().Set("Content-Type", picture.Type)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// POST /api/v2/finance/expenses/picture/remove {"id"} deletes the picture of the caller's own draft that nobody has decided.
func (h *Handler) handleExpensePictureRemove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	var remove func(expenseCall) error
	h.changeExpense(w, r, 1024, &req, func(ctx context.Context, actor erpwire.Actor) (string, error) {
		remove = func(call expenseCall) error {
			_, err := call(ctx, "remove_expense_picture", erpwire.Row{"p_org_id": actor.OrgID(), "p_claim_id": req.ID})
			return err
		}
		return req.ID, nil
	}, func(call expenseCall, claim expenseClaim, _ func(string, any) error) error {
		if !claim.mine {
			return errExpenseNotYours
		}
		return remove(call)
	})
}

// POST /api/v2/finance/expenses/seen {"vendor","claim_no","spent_on","total_satang","picture_sha256"}
// → {"seen","same_picture","numbers"}: was this receipt claimed before? Asked before a claim is saved.
func (h *Handler) handleExpenseSeen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Vendor        string          `json:"vendor"`
		ClaimNo       string          `json:"claim_no"`
		SpentOn       string          `json:"spent_on"`
		TotalSatang   json.RawMessage `json:"total_satang"`
		PictureSHA256 string          `json:"picture_sha256"`
	}
	raw, ok := h.readExpense(w, r, http.MethodPost, func(ctx context.Context, actor erpwire.Actor, tx erpwire.ReadTx) (json.RawMessage, error) {
		if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
			return nil, err
		}
		row, err := expenseRow(createExpenseRequest{ClaimNo: req.ClaimNo, Category: "-", Vendor: req.Vendor,
			ReviewedReceipt: &reviewedReceipt{ScanID: uuid.Nil.String(), SpentOn: req.SpentOn, TotalSatang: req.TotalSatang}})
		if err != nil {
			return nil, err
		}
		return tx.ReadRPC(ctx, "expense_seen_before", erpwire.Row{"p_org_id": actor.OrgID(), "p_claim_id": nil, "p_vendor": row["receipt_vendor"],
			"p_document_no": row["claim_no"], "p_spent_on": req.SpentOn, "p_total_satang": row["net_satang"], "p_picture_sha256": req.PictureSHA256})
	})
	if ok {
		rpcutil.WriteJSON(w, http.StatusOK, raw)
	}
}

type waitingExpense struct {
	ID          string `json:"id"`
	ClaimNo     any    `json:"claim_no"`
	Category    any    `json:"category"`
	Claimant    string `json:"claimant"`
	Approver    string `json:"approver"`
	SubmittedAt any    `json:"submitted_at"`
}

// GET /api/v2/finance/expenses/waiting → {"items":[...],"more":bool}: the claims the caller may see that wait for a
// decision, with whom and since when, oldest first.
func (h *Handler) handleExpensesWaiting(w http.ResponseWriter, r *http.Request) {
	items, more := []waitingExpense{}, false
	if _, ok := h.readExpense(w, r, http.MethodGet, func(ctx context.Context, actor erpwire.Actor, tx erpwire.ReadTx) (json.RawMessage, error) {
		claims, err := tx.Select(ctx, erpwire.Select{
			Table: "expense_claims", Columns: []string{"id", "number", "title", "employee", "submitted_at"},
			Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "status", Op: erpwire.Equal, Value: "submitted"},
				{Column: "archived_at", Op: erpwire.Is, Value: nil}},
			Order: []erpwire.Order{{Column: "submitted_at"}, {Column: "id"}}, Limit: 100,
		})
		if err != nil || len(claims.Rows) == 0 {
			return nil, err
		}
		managers, names, err := expensePeople(ctx, actor, tx.ReadRPC)
		for _, row := range claims.Rows {
			id, _ := row["id"].(string)
			employee, _ := row["employee"].(string)
			items = append(items, waitingExpense{id, row["number"], row["title"], names[employee], names[managers[id]], row["submitted_at"]})
		}
		more = claims.HasMore
		return nil, err
	}); ok {
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "more": more})
	}
}

// readExpense runs one read for a caller with expenses:access and writes its refusal.
func (h *Handler) readExpense(w http.ResponseWriter, r *http.Request, method string, read func(context.Context, erpwire.Actor, erpwire.ReadTx) (json.RawMessage, error)) (json.RawMessage, bool) {
	if !rpcutil.RequireMethod(w, r, method) {
		return nil, false
	}
	ctx, actor, ok := h.expenseActor(w, r, "")
	if !ok {
		return nil, false
	}
	var raw json.RawMessage
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) (err error) {
		raw, err = read(ctx, actor, tx)
		return err
	})
	if err != nil {
		rpcutil.WriteError(w, err)
	}
	return raw, err == nil
}
