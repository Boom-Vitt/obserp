package workspace

import (
	"net/http"
	"regexp"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// maxMenuPins bounds one member's "เมนูของฉัน" grid; the sidebar has fewer entries than this.
const maxMenuPins = 24

// menuPinKey matches the route_key check in db/migrations/20261231050100_menu_pins.sql.
var menuPinKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// handleMenuPins reads (GET) or replaces (PUT {"keys":[...]}) the signed-in member's own
// pinned menu entries. A pin grants nothing; every route keeps its own checks.
func (h *Handler) handleMenuPins(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPut) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, h.now(), "")
	if !ok {
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	mine := []erpwire.Predicate{
		{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
		{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
	}
	if r.Method == http.MethodGet {
		var sel erpwire.Selection
		err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			var txErr error
			sel, txErr = tx.Select(ctx, erpwire.Select{Table: "menu_pins", Columns: []string{"route_key"}, Where: mine, Limit: maxMenuPins})
			return txErr
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		keys := make([]string, 0, len(sel.Rows))
		for _, row := range sel.Rows {
			if key, ok := row["route_key"].(string); ok {
				keys = append(keys, key)
			}
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string][]string{"keys": keys})
		return
	}

	ws, ok := h.store.(erpwire.Store)
	if !ok {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var req struct {
		Keys []string `json:"keys"`
	}
	if err := rpcutil.DecodeJSON(r, 4*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	keys := make([]string, 0, len(req.Keys))
	rows := make([]erpwire.Row, 0, len(req.Keys))
	seen := make(map[string]bool, len(req.Keys))
	for _, key := range req.Keys {
		if !menuPinKey.MatchString(key) {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
		rows = append(rows, erpwire.Row{"org_id": actor.OrgID(), "user_id": actor.UserID(), "route_key": key})
	}
	if len(keys) > maxMenuPins {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	err := ws.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		if _, err := tx.Delete(ctx, "menu_pins", mine, nil); err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		_, err := tx.Insert(ctx, erpwire.Insert{Table: "menu_pins", Rows: rows})
		return err
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string][]string{"keys": keys})
}
