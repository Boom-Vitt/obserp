package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// kbFromTicket uses the caller's book as the only source of article text.
// Only the existing independent publish command makes it eligible for indexing.
func (a *erpParityAPI) kbFromTicket(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, http.MethodPost, "tickets:access")
	if !ok {
		return
	}
	if !actor.HasPermission("kb:author") {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var in struct {
		TicketNo     string `json:"ticket_no"`
		DepartmentID string `json:"department_id"`
	}
	if err := rpcutil.DecodeJSON(r, 4096, &in); err != nil || in.TicketNo == "" {
		rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
		return
	}
	book, store, err := a.book(r.Context(), actor.OrgID())
	if err != nil {
		writeERPError(w, err)
		return
	}
	var ticket erpmodules.Ticket
	read := func(b *erpmodules.Book) error {
		var err error
		ticket, err = b.Ticket(in.TicketNo)
		return err
	}
	if store != nil {
		err = store.View(r.Context(), read)
	} else {
		err = read(book)
	}
	if err != nil {
		writeERPError(w, err)
		return
	}
	if ticket.Status != "resolved" || ticket.Resolution == "" {
		rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "resolution_required"})
		return
	}
	payload, valid := (kbArticleInput{
		Title: ticket.Summary, SuggestedQuestion: ticket.Summary, Body: ticket.Resolution,
		Category: ticket.Category, Tags: []string{"helpdesk", ticket.No}, DepartmentID: in.DepartmentID,
	}).draft()
	if !valid {
		rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
		return
	}
	if a.rt.erpStore == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	raw, err := a.rt.kbReadRPC(r, actor, "kb_manage_context", erpwire.Row{"p_org_id": actor.OrgID()})
	if err != nil {
		kbManageError(w, err)
		return
	}
	type department struct{ ID string }
	var access struct{ Departments []department }
	if json.Unmarshal(raw, &access) != nil || !slices.ContainsFunc(access.Departments, func(d department) bool { return d.ID == in.DepartmentID }) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var article json.RawMessage
	err = phiguard.Do([]string{ticket.Summary, ticket.Resolution, ticket.Category, ticket.No}, func() error {
		// Keep both audited transitions in one transaction. The command checks
		// department authorization again under the live database identity.
		return a.rt.erpStore.Write(r.Context(), actor, func(tx erpwire.WriteTx) error {
			encoded, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			saved, err := tx.Command(r.Context(), "kb_article_command", erpwire.Row{
				"p_org_id": actor.OrgID(), "p_command": "save", "p_payload": json.RawMessage(encoded),
			})
			if err != nil {
				return err
			}
			var draft struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(saved, &draft) != nil || draft.ID == "" {
				return errors.New("missing KB draft id")
			}
			article, err = tx.Command(r.Context(), "kb_article_command", erpwire.Row{
				"p_org_id": actor.OrgID(), "p_command": "submit", "p_article_id": draft.ID, "p_payload": json.RawMessage("{}"),
			})
			return err
		})
	})
	if errors.Is(err, phiguard.ErrBlocked) {
		rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "sensitive_data"})
		return
	}
	if err != nil {
		kbManageError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusCreated, article)
}
