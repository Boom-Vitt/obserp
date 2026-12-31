package finance

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// bangkok is the business day used for due dates.
var bangkok = time.FixedZone("ICT", 7*60*60)

const unbranchedReceivablesLabel = "ไม่ระบุสาขา"

type BranchReceivables struct {
	SiteCode      string `json:"site_code"`
	Label         string `json:"label,omitempty"`
	OpenCount     int    `json:"open_count"`
	OpenSatang    int64  `json:"open_satang"`
	OverdueCount  int    `json:"overdue_count"`
	OverdueSatang int64  `json:"overdue_satang"`
}

// handleReceivablesByBranch serves the branch picker cards: issued, unpaid invoices per
// branch the caller may read now, plus an unbranched row when the caller can read unbranched invoices.
func (h *Handler) handleReceivablesByBranch(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, h.now(), "")
	if !ok {
		return
	}
	scope := r.URL.Query()
	rows, asOf, err := ReadReceivablesByBranch(ctx, h.store, actor, h.now(), scope.Get("site_code"), scope.Get("department_code"))
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"as_of": asOf, "branches": rows})
}

// ReadReceivablesByBranch serves the picker and the read-only chat report from the same scoped rows.
func ReadReceivablesByBranch(ctx context.Context, store erpwire.ReadStore, actor erpwire.Actor, now time.Time, siteFilter, deptFilter string) ([]BranchReceivables, string, error) {
	candidates := actor.Access().AllowedSites
	if actor.SiteSelection().State != erpwire.SiteSaved && actor.AuthorizeOrgWide("finance", "access", "", now) == nil {
		// A card per site for a whole-organisation reader (private.site_scope_keys) who chose no site.
		var dir erpwire.Selection
		err := store.Read(ctx, actor, func(tx erpwire.ReadTx) (err error) {
			dir, err = tx.Select(ctx, erpwire.Select{
				Table:   "org_sites",
				Columns: []string{"site_code"},
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
				Order:   []erpwire.Order{{Column: "site_code"}},
				Limit:   10000,
			})
			return err
		})
		if err == nil && dir.HasMore {
			err = erpwire.ErrBadArguments
		}
		if err != nil {
			return nil, "", err
		}
		candidates = candidates[:0:0]
		for _, row := range dir.Rows {
			if code, _ := row["site_code"].(string); code != "" {
				candidates = append(candidates, code)
			}
		}
	}
	sites := []string{}
	for _, site := range candidates {
		if (siteFilter == "" || siteFilter == site) && actor.AuthorizeScope("finance", "access", site, deptFilter, now) == nil {
			sites = append(sites, site)
		}
	}
	orgWide := siteFilter == "" && actor.SiteSelection().Site == "" && actor.AuthorizeOrgWide("finance", "access", deptFilter, now) == nil
	canSeeUnbranched := siteFilter == "" && actor.AuthorizeScope("finance", "access", "", deptFilter, now) == nil
	today := now.In(bangkok).Format(time.DateOnly)
	out := make([]BranchReceivables, len(sites))
	for i, site := range sites {
		out[i].SiteCode = site
	}
	if len(sites) > 0 || canSeeUnbranched || orgWide {
		var anyGroups [][]erpwire.Predicate
		if !orgWide {
			branchAllowed := make([]erpwire.Predicate, 0, len(sites)+1)
			if canSeeUnbranched {
				branchAllowed = append(branchAllowed, erpwire.Predicate{Column: "branch_code", Op: erpwire.Equal, Value: nil})
			}
			for _, site := range sites {
				branchAllowed = append(branchAllowed, erpwire.Predicate{Column: "branch_code", Op: erpwire.Equal, Value: site})
			}
			if len(branchAllowed) > 0 {
				anyGroups = append(anyGroups, branchAllowed)
			}
		}
		opAllowed := make([]erpwire.Predicate, 0, len(sites)+1)
		if canSeeUnbranched {
			opAllowed = append(opAllowed, erpwire.Predicate{Column: "operating_site_code", Op: erpwire.Equal, Value: nil})
		}
		for _, site := range sites {
			opAllowed = append(opAllowed, erpwire.Predicate{Column: "operating_site_code", Op: erpwire.Equal, Value: site})
		}
		if len(opAllowed) > 0 {
			anyGroups = append(anyGroups, opAllowed)
		}
		var rows erpwire.Selection
		err := store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			var err error
			rows, err = tx.Select(ctx, erpwire.Select{
				Table:   "invoices",
				Columns: []string{"branch_code", "operating_site_code", "status", "due_date", "net_satang", "outstanding_satang"},
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
				Any:     anyGroups,
				Limit:   10000,
			})
			return err
		})
		if err == nil && rows.HasMore {
			// shortcut: one page of 10000 invoices; aggregate in SQL if a company outgrows it.
			err = erpwire.ErrBadArguments
		}
		if err != nil {
			return nil, "", err
		}
		unbranched := BranchReceivables{Label: unbranchedReceivablesLabel}
		for _, row := range rows.Rows {
			status, _ := row["status"].(string)
			if status == "draft" || status == "paid" || status == "cancelled" || status == "void" {
				continue
			}
			brCode, _ := row["branch_code"].(string)
			opSite, _ := row["operating_site_code"].(string)
			if opSite != "" && !slices.Contains(sites, opSite) {
				continue
			}
			if brCode != "" && !orgWide && !slices.Contains(sites, brCode) {
				continue
			}
			code := brCode
			if opSite != "" && (code == "" || slices.Contains(sites, opSite)) {
				code = opSite
			}
			if code == "" && !canSeeUnbranched {
				continue
			}
			amount, ok := rpcutil.SatangFromRow(row, "outstanding_satang")
			if !ok {
				amount, ok = rpcutil.SatangFromRow(row, "net_satang")
			}
			if !ok {
				return nil, "", erpwire.ErrBadArguments
			}
			if amount <= 0 {
				continue
			}
			var target *BranchReceivables
			if code == "" {
				target = &unbranched
			} else {
				i := slices.IndexFunc(out, func(b BranchReceivables) bool { return b.SiteCode == code })
				if i < 0 {
					if !orgWide {
						continue
					}
					out = append(out, BranchReceivables{SiteCode: code})
					i = len(out) - 1
				}
				target = &out[i]
			}
			if target.OpenSatang > math.MaxInt64-int64(amount) {
				return nil, "", erpwire.ErrBadArguments
			}
			target.OpenCount++
			target.OpenSatang += int64(amount)
			if due := dateOnly(row["due_date"]); due != "" && due < today {
				target.OverdueCount++
				target.OverdueSatang += int64(amount)
			}
		}
		if orgWide && len(out) > len(sites) {
			slices.SortFunc(out, func(a, b BranchReceivables) int { return strings.Compare(a.SiteCode, b.SiteCode) })
		}
		if unbranched.OpenCount > 0 {
			out = append(out, unbranched)
		}
	}
	return out, today, nil
}

func dateOnly(v any) string {
	switch d := v.(type) {
	case time.Time:
		return d.Format(time.DateOnly)
	case string:
		if len(d) >= 10 {
			return d[:10]
		}
	}
	return ""
}
