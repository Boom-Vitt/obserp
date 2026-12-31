package workspace

import (
	"errors"
	"net/http"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

func (h *Handler) handleNoteDetail(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "")
	if !ok {
		return
	}
	id := r.PathValue("id")
	if len(id) != 36 || uuid.Validate(id) != nil {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if err := actor.AuthorizeScope("notes", "access", "", "", now); err != nil {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var item erpwire.Row
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		// Read the physical note body. The list's legacy "tags" alias has a separate DTO.
		rows, err := tx.Select(ctx, rpcutil.OrgSelect("knowledge_notes", []string{"id", "title", "body"}, actor, []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: id}}, nil, 1, 0, false))
		if err != nil {
			return err
		}
		if len(rows.Rows) == 0 {
			return erpwire.ErrNotFound
		}
		item = rows.Rows[0]
		return nil
	})
	if errors.Is(err, erpwire.ErrForbidden) {
		err = erpwire.ErrNotFound
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"item": item})
}
