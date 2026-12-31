package commercial

import (
	"net/http"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

var (
	telesaleCallColumns  = []string{"id", "org_id", "lead_name", "outcome", "duration_sec", "owner_user_id", "follow_up_at", "queue_id", "contact_id"}
	telesaleQueueColumns = []string{"id", "org_id", "contact_id", "agent_id", "campaign_id", "priority", "next_call_at", "done"}
	bangkok              = time.FixedZone("Asia/Bangkok", 7*60*60)
)

// Request dispositions mapped onto the telesale_calls.outcome check constraint.
var telesaleOutcomes = map[string]string{
	"answered_interested": "interested",
	"callback":            "callback",
	"no_answer":           "no_answer",
	"closed_won":          "sale",
	"declined":            "not_interested",
	"do_not_contact":      "dnc", // PDPA opt-out: also sets contacts.do_not_call
}

// GET ?view=queue[&date=YYYY-MM-DD] is the caller's daily call list (a manager's is the team's);
// GET without view lists calls; POST logs a disposition; POST ?view=queue assigns a lead.
func (h *Handler) handleTelesale(w http.ResponseWriter, r *http.Request) {
	queue := r.URL.Query().Get("view") == "queue"
	switch {
	case r.Method == http.MethodGet && queue:
		day, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("date"), bangkok)
		if r.URL.Query().Get("date") == "" {
			now := h.now().In(bangkok)
			day, err = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, bangkok), nil
		}
		if err != nil {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		end := day.AddDate(0, 0, 1).UTC().Format(time.RFC3339)
		h.readOwned(w, r, "telesale", "telesale_queue", telesaleQueueColumns,
			[]erpwire.Predicate{{Column: "done", Op: erpwire.Equal, Value: false}},
			[][]erpwire.Predicate{{
				{Column: "next_call_at", Op: erpwire.Less, Value: end},
				{Column: "next_call_at", Op: erpwire.Is, Value: nil},
			}},
			[]erpwire.Order{{Column: "priority", Descending: true}, {Column: "next_call_at"}, {Column: "id"}}, 500)
	case r.Method == http.MethodGet:
		h.readOwned(w, r, "telesale", "telesale_calls", telesaleCallColumns, nil, nil, nil, 100)
	case r.Method == http.MethodPost && queue:
		h.assignTelesaleLead(w, r)
	case r.Method == http.MethodPost:
		h.logTelesaleCall(w, r)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

type telesaleAssignRequest struct {
	ContactID  string `json:"contact_id"`
	AgentID    string `json:"agent_id"`
	Priority   int    `json:"priority"`
	NextCallAt string `json:"next_call_at"`
}

func (h *Handler) assignTelesaleLead(w http.ResponseWriter, r *http.Request) {
	var req telesaleAssignRequest
	now := h.now()
	// Assigning leads to the telesale queue requires telesale:edit (held by telesale and crm_manager),
	// while sales holds telesale:access and telesale:create for viewing the queue and logging calls.
	rpcutil.WriteInsert(w, r, h.store, h.moduleAction("telesale", "edit", now), now, "telesale_queue", telesaleQueueColumns, nil, &req,
		func(actor erpwire.Actor) (erpwire.Row, error) {
			if uuid.Validate(req.ContactID) != nil || req.Priority < 0 || req.Priority > 100 {
				return nil, erpwire.ErrBadArguments
			}
			agent, err := assignOwner(actor, "telesale", req.AgentID, h.now())
			if err != nil {
				return nil, err
			}
			row := erpwire.Row{"contact_id": req.ContactID, "agent_id": agent, "priority": req.Priority, "done": false}
			if req.NextCallAt != "" {
				at, err := time.Parse(time.RFC3339, req.NextCallAt)
				if err != nil {
					return nil, erpwire.ErrBadArguments
				}
				row["next_call_at"] = at.UTC().Format(time.RFC3339)
			}
			return row, nil
		})
}

type telesaleCallRequest struct {
	QueueID     string `json:"queue_id"`
	ContactID   string `json:"contact_id"`
	Number      string `json:"number"`
	Disposition string `json:"disposition"`
	Notes       string `json:"notes"`
	CallbackAt  string `json:"callback_at"`
}

func (h *Handler) logTelesaleCall(w http.ResponseWriter, r *http.Request) {
	now := h.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "record:write")
	if !ok {
		return
	}
	if err := actor.AuthorizeModule("telesale", "create", now); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var req telesaleCallRequest
	if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	outcome, known := telesaleOutcomes[req.Disposition]
	number, okNumber := rpcutil.CleanText(req.Number, 64, true)
	notes, okNotes := rpcutil.CleanText(req.Notes, 8000, false)
	if !known || !okNumber || !okNotes ||
		(req.QueueID != "" && uuid.Validate(req.QueueID) != nil) || (req.ContactID != "" && uuid.Validate(req.ContactID) != nil) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	var callback time.Time
	if outcome == "callback" {
		at, err := time.Parse(time.RFC3339, req.CallbackAt)
		if err != nil || !at.After(now) || at.After(now.AddDate(0, 0, 90)) {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		callback = at.UTC()
	} else if req.CallbackAt != "" {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}

	var inserted []erpwire.Row
	err := h.store.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		contactID := req.ContactID
		if req.QueueID != "" {
			item, err := visibleRow(r, tx, actor, "telesale", "telesale_queue", req.QueueID, []string{"id", "contact_id", "done"}, now)
			if err != nil {
				return err
			}
			if done, _ := item["done"].(bool); done {
				return erpwire.ErrNotFound
			}
			if contactID == "" {
				contactID, _ = item["contact_id"].(string)
			}
		}
		if outcome == "dnc" && contactID == "" {
			return erpwire.ErrBadArguments
		}
		if req.ContactID != "" {
			sel, err := tx.Select(ctx, erpwire.Select{
				Table:   "contacts",
				Columns: []string{"id"},
				Where: []erpwire.Predicate{
					{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
					{Column: "id", Op: erpwire.Equal, Value: req.ContactID},
				},
				Limit: 1,
			})
			if err != nil {
				return err
			}
			if len(sel.Rows) == 0 {
				return erpwire.ErrNotFound
			}
		}
		call := erpwire.Row{
			"lead_name": number, "outcome": outcome, "notes": notes, "owner_user_id": actor.UserID(),
			"started_at": now.Format(time.RFC3339), "ended_at": now.Format(time.RFC3339),
		}
		if req.QueueID != "" {
			call["queue_id"] = req.QueueID
		}
		if contactID != "" {
			call["contact_id"] = contactID
		}
		if !callback.IsZero() {
			call["follow_up_at"] = callback.Format(time.RFC3339)
		}
		var err error
		if inserted, err = tx.Insert(ctx, erpwire.Insert{Table: "telesale_calls", Rows: []erpwire.Row{call}, Returning: telesaleCallColumns}); err != nil {
			return err
		}
		next := erpwire.Row{"done": true}
		if !callback.IsZero() {
			next = erpwire.Row{"done": false, "next_call_at": callback.Format(time.RFC3339)}
		}
		switch {
		case req.QueueID != "":
			where := []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "id", Op: erpwire.Equal, Value: req.QueueID},
			}
			if !IsTeamManager(actor, "telesale", now) || actor.AuthorizeModule("telesale", "edit", now) != nil {
				where = append(where, erpwire.Predicate{Column: "agent_id", Op: erpwire.Equal, Value: actor.UserID()})
			}
			_, err = tx.Update(ctx, "telesale_queue", next, where, nil)
		case !callback.IsZero() && contactID != "":
			_, err = tx.Insert(ctx, erpwire.Insert{Table: "telesale_queue", Rows: []erpwire.Row{{
				"org_id": actor.OrgID(), "contact_id": contactID, "agent_id": actor.UserID(), "priority": 50, "done": false,
				"next_call_at": callback.Format(time.RFC3339),
			}}})
		}
		if err != nil {
			return err
		}
		if outcome == "dnc" && contactID != "" {
			_, err = tx.Update(ctx, "contacts", erpwire.Row{"do_not_call": true}, []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "id", Op: erpwire.Equal, Value: contactID},
				{Column: "do_not_call", Op: erpwire.Equal, Value: false},
			}, nil)
		}
		return err
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	var item map[string]any
	if len(inserted) > 0 {
		item = rpcutil.FormatSatangFields(inserted[0])
	}
	rpcutil.WriteJSON(w, http.StatusCreated, map[string]any{"item": item, "disposition": strings.ToLower(req.Disposition)})
}
