package ops

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

var bangkok = time.FixedZone("ICT", 7*60*60)

// handleApprovers lists who approves each person's expenses and leave, and sets one approver for one or more people.
// hr_approvers and hr_set_leave_allowance decide whose approver the caller may see and set.
//
// GET  /api/v2/ops/hr/approvers → {"people":[{id,name,branch,approver_id,approver_name,own,ask}],"approvers":[{id,name}]}
// own is the caller, whose approver somebody else sets; ask names who can.
// POST /api/v2/ops/hr/approvers {"employee_ids":[…],"approver_id":"…"} → the same, all or nothing
func (h *Handler) handleApprovers(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	now := h.now()
	capability := erpwire.Capability("")
	if r.Method == http.MethodPost {
		capability = "record:write"
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, capability)
	if !ok {
		return
	}
	if err := actor.AuthorizeModule("hr", "edit", now); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	var out json.RawMessage
	var err error
	list := erpwire.Row{"p_org_id": actor.OrgID()}
	if r.Method == http.MethodGet {
		if h.store == nil {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		err = h.store.Read(ctx, actor, func(tx erpwire.ReadTx) (err error) {
			out, err = tx.ReadRPC(ctx, "hr_approvers", list)
			return err
		})
	} else {
		store, ok := h.store.(erpwire.Store)
		if !ok {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		var req struct {
			EmployeeIDs []string `json:"employee_ids"`
			ApproverID  string   `json:"approver_id"`
		}
		if err := rpcutil.DecodeJSON(r, 64*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		notID := func(id string) bool { return len(id) != 36 || uuid.Validate(id) != nil }
		if len(req.EmployeeIDs) == 0 || notID(req.ApproverID) || slices.ContainsFunc(req.EmployeeIDs, notID) {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		if slices.Contains(req.EmployeeIDs, req.ApproverID) {
			rpcutil.WriteError(w, &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "approver_is_self"})
			return
		}
		err = rpcutil.WriteRetry(ctx, store, actor, func(tx erpwire.WriteTx) (err error) {
			for _, id := range req.EmployeeIDs {
				// No quota: the person's leave allowance stays as it is.
				if _, err = tx.Command(ctx, "hr_set_leave_allowance", erpwire.Row{"p_org_id": actor.OrgID(), "p_employee_id": id,
					"p_year": now.In(bangkok).Year(), "p_manager_id": req.ApproverID, "p_quota_days": nil}); err != nil {
					return err
				}
			}
			out, err = tx.Command(ctx, "hr_approvers", list)
			return err
		})
	}
	var db interface {
		SQLState() string
		BusinessMessage() string
	}
	if errors.As(err, &db) && db.SQLState() == "P0001" {
		switch db.BusinessMessage() {
		case "HR administrator access required":
			err = erpwire.ErrForbidden
		case "Ask another administrator to set your own approver":
			err = &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "own_approver"}
		case "Choose an active leave manager", "Choose someone who can approve expenses":
			err = &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "approver_unavailable"}
		}
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, out)
}
