package commercial

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

// ownerColumn names the row owner. Logical tables expose owner_user_id (clients.owner,
// deals.owner, telesale_calls.agent_id in PostgreSQL); the raw queue keeps agent_id.
func ownerColumn(table string) string {
	if table == "telesale_queue" {
		return "agent_id"
	}
	return "owner_user_id"
}

// IsTeamManager reports whether actor sees every row of a CRM module rather than only their own
// and the unassigned queue. crm_manager holds <module>:approve; sales and telesale do not. The
// built-in owner and admin roles always manage. The database narrows a site-bound manager to
// their sites (private.crm_scope_pairs, migration 20261231001000).
func IsTeamManager(actor erpwire.Actor, module string, now time.Time) bool {
	role := actor.Role()
	return role == erpwire.Owner || role == erpwire.Admin || actor.AuthorizeModule(module, "approve", now) == nil
}

// ownerScope is the OR group "owned by me, or unassigned" for non-managers, nil for managers.
// A telesale has no unassigned queue of clients, deals or quotes: it holds those modules only through
// telesale (matrix line 53, migration 20261231020300, private.crm_queue_org_ids).
func ownerScope(actor erpwire.Actor, module, table string, now time.Time) [][]erpwire.Predicate {
	if IsTeamManager(actor, module, now) {
		return nil
	}
	col := ownerColumn(table)
	group := []erpwire.Predicate{{Column: col, Op: erpwire.Equal, Value: actor.UserID()}}
	if !assignedOnlyModules[module] || actor.HoldsModuleBeyond(module, "telesale") {
		group = append(group, erpwire.Predicate{Column: col, Op: erpwire.Is, Value: nil})
	}
	return [][]erpwire.Predicate{group}
}

var assignedOnlyModules = map[string]bool{"clients": true, "deals": true, "quotes": true}

// assignedClients lists the clients behind the actor's own deals and quotes, which the actor may read
// (public.crm_assigned_client_ids, the same list the clients read policy uses).
func assignedClients(ctx context.Context, tx erpwire.ReadTx, actor erpwire.Actor) ([]string, error) {
	raw, err := tx.ReadRPC(ctx, "crm_assigned_client_ids", erpwire.Row{"p_org_id": actor.OrgID()})
	if err != nil {
		return nil, err
	}
	var ids []string
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &ids); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// assignOwner validates an owner_user_id from a request. Empty means the actor. Sales and telesale
// may only take a row for themselves; a manager may assign any member of the workspace (the
// database foreign key rejects non-members).
func assignOwner(actor erpwire.Actor, module, requested string, now time.Time) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" || requested == actor.UserID() {
		return actor.UserID(), nil
	}
	if uuid.Validate(requested) != nil {
		return "", erpwire.ErrBadArguments
	}
	if !IsTeamManager(actor, module, now) {
		return "", erpwire.ErrForbidden
	}
	return requested, nil
}

// Site filters and ownership are independent AND groups, applied before counts and limits.
func crmSiteScope(actor erpwire.Actor, module, action string, now time.Time) []erpwire.Predicate {
	allowed := []erpwire.Predicate{{Column: "site_code", Op: erpwire.Is, Value: nil}}
	for _, site := range actor.Access().AllowedSites {
		if actor.AuthorizeScope(module, action, site, "", now) == nil {
			allowed = append(allowed, erpwire.Predicate{Column: "site_code", Op: erpwire.Equal, Value: site})
		}
	}
	return allowed
}

func (h *Handler) stampOwnership(actor erpwire.Actor, module string, row erpwire.Row, owner, site string) error {
	id, err := assignOwner(actor, module, owner, h.now())
	if err != nil {
		return err
	}
	site = strings.TrimSpace(site)
	if site != "" && !rpcutil.ValidSiteCode(site) {
		return erpwire.ErrBadArguments
	}
	if selected := actor.SiteSelection().Site; selected != "" {
		if site != "" && site != selected {
			return erpwire.ErrForbidden
		}
		site = selected
	}
	if err := actor.AuthorizeScope(module, "create", site, "", h.now()); err != nil {
		return err
	}
	if site != "" {
		row["site_code"] = site
	}
	row["owner_user_id"] = id
	return nil
}

// readOwned is rpcutil.ReadList plus the ownership scope of module.
func (h *Handler) readOwned(w http.ResponseWriter, r *http.Request, module, table string, cols []string,
	where []erpwire.Predicate, anyOf [][]erpwire.Predicate, order []erpwire.Order, limit int, satangKeys ...string) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.moduleReader(module, now), now, "")
	if !ok {
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	q := rpcutil.OrgSelect(table, cols, actor, where, order, limit, 0, true)
	q.Any = append(anyOf, ownerScope(actor, module, table, now)...)
	if table == "clients" || table == "deals" {
		q.Any = append(q.Any, crmSiteScope(actor, module, "access", now))
	}
	var sel erpwire.Selection
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		// Read only: visibleRow, which guards edits, keeps the plain owner scope.
		if table == "clients" && len(q.Any) > len(anyOf) {
			ids, err := assignedClients(ctx, tx, actor)
			if err != nil {
				return err
			}
			if len(ids) > 0 {
				owned := slices.Clone(q.Any[len(anyOf)])
				q.Any[len(anyOf)] = append(owned, erpwire.Predicate{Column: "id", Op: erpwire.In, Value: ids})
			}
		}
		var txErr error
		sel, txErr = tx.Select(ctx, q)
		return txErr
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	// Owner decision 2026-12-06: a customer's lifetime value is for the owner and admins alone.
	hideValue := table == "clients" && actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin
	items := make([]map[string]any, 0, len(sel.Rows))
	for _, row := range sel.Rows {
		item := rpcutil.FormatSatangFields(row, satangKeys...)
		if hideValue {
			delete(item, "lifetime_satang")
			delete(item, "lifetime_baht")
		}
		items = append(items, item)
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "total": sel.Total, "has_more": sel.HasMore, "org_id": actor.OrgID()})
}

// visibleRow loads one row by id inside tx when actor may see it; erpwire.ErrNotFound otherwise,
// so another seller's record is indistinguishable from a missing one.
func visibleRow(r *http.Request, tx erpwire.WriteTx, actor erpwire.Actor, module, table, id string, cols []string, now time.Time) (erpwire.Row, error) {
	q := rpcutil.OrgSelect(table, cols, actor, []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: id}}, nil, 1, 0, false)
	q.Any = ownerScope(actor, module, table, now)
	if table == "deals" {
		if err := actor.AuthorizeModule(module, "edit", now); err != nil {
			return nil, err
		}
		q.Any = append(q.Any, crmSiteScope(actor, module, "edit", now))
	}
	sel, err := tx.Select(r.Context(), q)
	if err != nil {
		return nil, err
	}
	if len(sel.Rows) == 0 {
		return nil, erpwire.ErrNotFound
	}
	return sel.Rows[0], nil
}

// updateOwned applies a by-id update after checking, in the same transaction, that actor owns
// the row, it is unassigned, or actor manages the module.
func (h *Handler) updateOwned(w http.ResponseWriter, r *http.Request, module, table string, cols []string, reqDst any,
	build func(actor erpwire.Actor) (string, erpwire.Row, error), satangKeys ...string) {
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.moduleAction(module, "edit", now), now, "record:write")
	if !ok {
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	if err := rpcutil.DecodeJSON(r, 16*1024, reqDst); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	id, values, err := build(actor)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	var updated []erpwire.Row
	err = h.store.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		if _, err := visibleRow(r, tx, actor, module, table, id, []string{"id"}, now); err != nil {
			return err
		}
		var txErr error
		updated, txErr = tx.Update(ctx, table, values, []erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
			{Column: "id", Op: erpwire.Equal, Value: id},
		}, cols)
		return txErr
	})
	if err == nil && len(updated) == 0 {
		err = erpwire.ErrNotFound
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"item": rpcutil.FormatSatangFields(updated[0], satangKeys...)})
}
