package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// branchNode is one org_sites row. Ancestors of a granted site are disclosed
// with selectable=false so that the client can draw the path; a parent link
// confers no access.
type branchNode struct {
	SiteCode   string  `json:"site_code"`
	Name       string  `json:"name"`
	Parent     *string `json:"parent_site_code"`
	Selectable bool    `json:"selectable"`
	// Address comes from the org_branches row with the same 5-digit code, if any.
	Address *string `json:"address,omitempty"`
}

// maxSiteDepth matches the database trigger private.check_site_parent.
const maxSiteDepth = 64

// Discovery can recover from a stale workspace. Switching requires the
// expected organization to match, regardless of the previously selected site.
func (h *Handler) branchActor(w http.ResponseWriter, r *http.Request) (context.Context, erpwire.Actor, bool) {
	if h.resolve == nil || h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return r.Context(), erpwire.Actor{}, false
	}
	ctx, actor, err := h.resolve(r)
	if err == nil {
		err = actor.Authorize("", h.now())
	}
	if err == nil && r.Method == http.MethodPut {
		err = rpcutil.CheckOperatingOrg(r, actor)
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return ctx, erpwire.Actor{}, false
	}
	return ctx, actor, true
}

func (h *Handler) handleBranches(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	if ctx, actor, ok := h.branchActor(w, r); ok {
		h.writeBranches(ctx, w, actor)
	}
}

func (h *Handler) handleCurrentBranch(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPut) {
		return
	}
	ctx, actor, ok := h.branchActor(w, r)
	if !ok {
		return
	}
	var req struct {
		SiteCode json.RawMessage `json:"site_code"`
		// Remember skips the sign-in picker next time. Omitted keeps the saved flag.
		Remember json.RawMessage `json:"remember"`
	}
	var site *string
	var remember bool
	if err := rpcutil.DecodeJSON(r, 1024, &req); err != nil || len(req.SiteCode) == 0 || json.Unmarshal(req.SiteCode, &site) != nil ||
		(req.Remember != nil && (string(req.Remember) == "null" || json.Unmarshal(req.Remember, &remember) != nil)) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	args := erpwire.Row{"p_org_id": actor.OrgID(), "p_site_code": nil}
	if req.Remember != nil {
		args["p_remember"] = remember
	}
	if site != nil {
		if !rpcutil.ValidSiteCode(*site) {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		// The database checks the signed binding again inside the same transaction.
		if !slices.Contains(actor.SiteSelection().Eligible, *site) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		args["p_site_code"] = *site
	}
	store, ok := h.store.(erpwire.Store)
	if !ok {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	err := store.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		_, err := tx.Command(ctx, "select_operating_site", args)
		return err
	})
	var state interface{ SQLState() string }
	if errors.As(err, &state) && (state.SQLState() == "40001" || state.SQLState() == "40P01") {
		// Another tab or session saved a choice concurrently.
		err = rpcutil.ErrOperatingSiteChanged
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	// Report the view the next request will see, from live grants.
	if ctx, actor, ok = h.branchActor(w, r); ok {
		h.writeBranches(ctx, w, actor)
	}
}

func (h *Handler) writeBranches(ctx context.Context, w http.ResponseWriter, actor erpwire.Actor) {
	selection := actor.SiteSelection()
	var directory, offices erpwire.Selection
	var remembered json.RawMessage
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var err error
		directory, err = tx.Select(ctx, erpwire.Select{
			Table:   "org_sites",
			Columns: []string{"site_code", "name", "parent_site_code"},
			Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
			Order:   []erpwire.Order{{Column: "site_code"}},
			Limit:   10000,
		})
		if err == nil {
			offices, err = tx.Select(ctx, erpwire.Select{
				Table:   "org_branches",
				Columns: []string{"branch_code", "address"},
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
				Limit:   10000,
			})
		}
		if err == nil {
			remembered, err = tx.ReadRPC(ctx, "operating_site_remembered", erpwire.Row{"p_org_id": actor.OrgID()})
		}
		return err
	})
	if err == nil && (directory.HasMore || offices.HasMore) {
		// shortcut: one page of 10000 sites; page the directory if an organization outgrows it.
		err = errors.New("site directory exceeds one page")
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	parents := make(map[string]string, len(directory.Rows))
	for _, row := range directory.Rows {
		code, _ := row["site_code"].(string)
		parents[code], _ = row["parent_site_code"].(string)
	}
	addresses := map[string]string{}
	for _, row := range offices.Rows {
		code, _ := row["branch_code"].(string)
		addresses[code], _ = row["address"].(string)
	}
	disclosed := map[string]bool{}
	for _, code := range selection.Eligible {
		for depth := 0; depth <= maxSiteDepth && code != "" && !disclosed[code]; depth++ {
			parent, listed := parents[code]
			if !listed {
				break
			}
			disclosed[code] = true
			code = parent
		}
	}
	branches := []branchNode{}
	for _, row := range directory.Rows {
		code, _ := row["site_code"].(string)
		if !disclosed[code] {
			continue
		}
		node := branchNode{SiteCode: code, Selectable: slices.Contains(selection.Eligible, code)}
		node.Name, _ = row["name"].(string)
		if parent := parents[code]; parent != "" {
			node.Parent = &parent
		}
		if address := addresses[code]; address != "" {
			node.Address = &address
		}
		branches = append(branches, node)
	}
	var selected any
	if selection.Site != "" {
		selected = selection.Site
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"org_id":             actor.OrgID(),
		"selected_site_code": selected,
		"selection":          selection.State,
		"remembered":         string(remembered) == "true",
		"branches":           branches,
	})
}
