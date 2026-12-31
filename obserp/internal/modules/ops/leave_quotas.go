package ops

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

// handleLeaveQuotas lists and sets each person's annual leave days for this year or the next, and the other kinds of
// leave everyone shares. hr_leave_quotas, hr_set_leave_quota and hr_set_leave_type decide what the caller may see and set.
//
// GET  /api/v2/ops/hr/leave-quotas[?year=2027] → {"year","years":[{year,missing}],"people":[…],"types":[{name,quota_days}],"can_set_types"}
// POST /api/v2/ops/hr/leave-quotas {"year":2027,"quotas":[{"employee_id":"…","days":10}]} → the same, all or nothing
// PUT  /api/v2/ops/hr/leave-quotas {"name":"ลาป่วย","days":30} → the same; without days that kind is closed
func (h *Handler) handleLeaveQuotas(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodPut) {
		return
	}
	now := h.now()
	capability := erpwire.Capability("")
	if r.Method != http.MethodGet {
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
	type quota struct {
		EmployeeID string `json:"employee_id"`
		Days       *int   `json:"days"`
	}
	var req struct {
		Year   int     `json:"year"`
		Quotas []quota `json:"quotas"`
		Name   string  `json:"name"`
		Days   *int    `json:"days"`
	}
	req.Year = now.In(bangkok).Year()
	if year := r.URL.Query().Get("year"); r.Method == http.MethodGet && year != "" {
		req.Year, _ = strconv.Atoi(year)
	}
	if r.Method != http.MethodGet {
		if err := rpcutil.DecodeJSON(r, 256*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	}
	if r.Method == http.MethodPost && (len(req.Quotas) == 0 || slices.ContainsFunc(req.Quotas, func(q quota) bool {
		return len(q.EmployeeID) != 36 || uuid.Validate(q.EmployeeID) != nil || q.Days == nil
	})) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	var out json.RawMessage
	var err error
	list := erpwire.Row{"p_org_id": actor.OrgID(), "p_year": req.Year}
	if r.Method == http.MethodGet {
		if h.store == nil {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		err = h.store.Read(ctx, actor, func(tx erpwire.ReadTx) (err error) {
			out, err = tx.ReadRPC(ctx, "hr_leave_quotas", list)
			return err
		})
	} else {
		store, ok := h.store.(erpwire.Store)
		if !ok {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		err = rpcutil.WriteRetry(ctx, store, actor, func(tx erpwire.WriteTx) (err error) {
			if r.Method == http.MethodPut {
				_, err = tx.Command(ctx, "hr_set_leave_type", erpwire.Row{"p_org_id": actor.OrgID(), "p_name": req.Name, "p_quota_days": req.Days})
			}
			for _, q := range req.Quotas {
				if err != nil {
					break
				}
				_, err = tx.Command(ctx, "hr_set_leave_quota", erpwire.Row{"p_org_id": actor.OrgID(), "p_employee_id": q.EmployeeID, "p_year": req.Year, "p_quota_days": *q.Days})
			}
			if err == nil {
				out, err = tx.Command(ctx, "hr_leave_quotas", list)
			}
			return err
		})
	}
	var db interface{ BusinessMessage() string }
	if errors.As(err, &db) {
		refuse := func(code string) error { return &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: code} }
		switch db.BusinessMessage() {
		case "HR administrator access required":
			err = erpwire.ErrForbidden
		case "Ask another administrator to set your own leave days":
			err = refuse("own_quota")
		case "Quota cannot be below reserved days":
			err = refuse("quota_below_used")
		case "Set an approver first", "Choose an active leave manager":
			err = refuse("approver_missing")
		case "Invalid leave quota", "Invalid leave type", "Leave type unavailable":
			err = erpwire.ErrBadArguments
		}
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, out)
}
