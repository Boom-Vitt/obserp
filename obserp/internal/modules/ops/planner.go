package ops

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

func (h *Handler) handlePlans(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodPut) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, h.now(), "")
	if !ok {
		return
	}
	var id any
	if raw := r.URL.Query().Get("id"); raw != "" {
		if uuid.Validate(raw) != nil {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		id = raw
	}
	action, status := "access", http.StatusOK
	switch r.Method {
	case http.MethodPost:
		action, status = "create", http.StatusCreated
	case http.MethodPut:
		action = "edit"
	}
	if err := actor.AuthorizeModule("planner", action, h.now()); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	args := erpwire.Row{"p_org": actor.OrgID(), "p_id": id}
	var raw json.RawMessage
	var err error
	if r.Method == http.MethodGet {
		err = h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			var e error
			raw, e = tx.ReadRPC(ctx, "planner_read", args)
			return e
		})
	} else {
		store, ok := h.store.(erpwire.Store)
		if !ok {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		var request struct {
			Revision int             `json:"revision"`
			Title    string          `json:"title"`
			Site     string          `json:"site"`
			Team     string          `json:"team"`
			Shared   bool            `json:"shared"`
			Steps    json.RawMessage `json:"steps"`
			Edges    json.RawMessage `json:"edges"`
		}
		if (r.Method == http.MethodPost) != (id == nil) || rpcutil.DecodeJSON(r, 128*1024, &request) != nil || request.Steps == nil || request.Edges == nil {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		args["p_revision"], args["p_title"], args["p_site"], args["p_team"] = request.Revision, request.Title, request.Site, request.Team
		args["p_shared"], args["p_steps"], args["p_edges"] = request.Shared, request.Steps, request.Edges
		err = store.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			var e error
			raw, e = tx.Command(ctx, "planner_save", args)
			return e
		})
	}
	if err != nil {
		var db interface{ SQLState() string }
		if errors.As(err, &db) {
			switch db.SQLState() {
			case "40001":
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "stale_revision"})
				return
			case "23514", "23502", "22023":
				err = erpwire.ErrBadArguments
			}
		}
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, status, raw)
}
