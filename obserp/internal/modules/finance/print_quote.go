package finance

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// This is a current quotation, not an issued snapshot. Recheck the parent
// under the list's branch rules before reading any line in the same snapshot.
func (h *Handler) handlePrintQuote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "")
	if !ok {
		return
	}
	id := r.PathValue("id")
	if len(id) != 36 || uuid.Validate(id) != nil || r.URL.RawQuery != "" {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var packet erpwire.Row
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		header := rpcutil.OrgSelect("quotes", []string{"quote_no", "client_name", "status", "issue_date", "valid_until", "prices_include_vat", "subtotal_satang", "discount_satang", "vat_satang", "total_satang", "tax_breakdown"}, actor, []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: id}}, nil, 1, 0, false)
		rpcutil.RestrictBusinessBranches(&header, actor, "", now)
		doc, err := tx.Select(ctx, header)
		if err != nil {
			return err
		}
		if len(doc.Rows) != 1 {
			return erpwire.ErrNotFound
		}
		row := doc.Rows[0]
		items, err := tx.Select(ctx, rpcutil.OrgSelect("quote_items", []string{"description", "quantity", "unit", "unit_price_satang", "amount_satang", "tax_rate_bps"}, actor, []erpwire.Predicate{{Column: "quote_id", Op: erpwire.Equal, Value: id}}, []erpwire.Order{{Column: "position"}, {Column: "id"}}, 500, 0, false))
		if err != nil {
			return err
		}
		if len(items.Rows) == 0 || items.HasMore {
			return erpwire.ErrNotFound
		}
		// Never show a partial list when a line is inaccessible or amounts are stale.
		remaining, ok := rpcutil.SatangFromRow(row, "subtotal_satang")
		if !ok || remaining <= 0 || erpwire.ValidateSatang(remaining) != nil {
			return erpwire.ErrBadArguments
		}
		for _, line := range items.Rows {
			n, ok := rpcutil.SatangFromRow(line, "amount_satang")
			if !ok || n < 0 || n > remaining {
				return erpwire.ErrBadArguments
			}
			remaining -= n
		}
		if remaining != 0 {
			return erpwire.ErrBadArguments
		}
		packet = erpwire.Row{
			"kind": "quote", "org_id": actor.OrgID(), "id": id, "number": row["quote_no"], "status": row["status"], "issue_date": row["issue_date"], "valid_until": row["valid_until"],
			"seller": erpwire.Row{"name": actor.OrgName()}, "buyer": erpwire.Row{"name": row["client_name"]}, "lines": items.Rows,
			"prices_include_vat": row["prices_include_vat"], "subtotal_satang": row["subtotal_satang"], "discount_satang": row["discount_satang"],
			"vat_satang": row["vat_satang"], "total_satang": row["total_satang"], "net_satang": row["total_satang"], "vat_by_rate": row["tax_breakdown"],
		}
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, packet)
}
