package commercial

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

type deskQueueEntry struct {
	QueueRef    string    `json:"queue_ref"`
	ScheduledAt time.Time `json:"scheduled_at"`
	Destination string    `json:"destination"`
	Status      string    `json:"status"`
}

func (h *Handler) handleDeskQueue(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.moduleReader("clinic", now), now, "")
	if !ok {
		return
	}
	ref := r.PathValue("queue_ref")
	args := erpwire.Row{"p_org": actor.OrgID(), "p_queue_ref": nil}
	if ref != "" {
		id, err := uuid.Parse(ref)
		if err != nil {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		args["p_queue_ref"] = id.String()
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var items []deskQueueEntry
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		payload, err := tx.ReadRPC(ctx, "hospital_desk_queue", args)
		if err != nil {
			return err
		}
		return json.Unmarshal(payload, &items)
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if items == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	if ref != "" {
		if len(items) == 0 {
			rpcutil.WriteError(w, erpwire.ErrNotFound)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"item": items[0]})
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}
