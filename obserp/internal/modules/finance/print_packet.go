package finance

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

// Only project explicit print fields. Never send the stored snapshot, free-text
// payment evidence, current client tax profile, or the tax reveal envelope.
func (h *Handler) handlePrintInvoice(w http.ResponseWriter, r *http.Request) {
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
	args, parseErr := url.ParseQuery(r.URL.RawQuery)
	kind := args.Get("kind")
	if parseErr != nil || len(args) != 1 || len(args["kind"]) != 1 || len(id) != 36 || uuid.Validate(id) != nil || (kind != "invoice" && kind != "tax" && kind != "receipt") {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	packet, err := h.invoicePacket(ctx, actor, now, id, kind, nil)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, packet)
}

// Print and e-Tax must agree about the issued document, branch and any verified payment.
// Only the owner-only export needs additional evidence. Never serialize it in a print response.
func (h *Handler) invoicePacket(ctx context.Context, actor erpwire.Actor, now time.Time, id, kind string, evidence *etaxEvidence) (erpwire.Row, error) {
	if h.store == nil {
		return nil, erpwire.ErrAuthUnavailable
	}
	var packet erpwire.Row
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		cols := []string{"doc_no", "status", "client_id", "client_name", "issued_snapshot_id", "branch_code", "operating_site_code", "issue_date", "due_date", "prices_include_vat", "subtotal_satang", "discount_satang", "vat_satang", "wht_satang", "total_satang", "net_satang", "tax_breakdown"}
		header := rpcutil.OrgSelect("invoices", cols, actor, []erpwire.Predicate{printEq("id", id)}, nil, 1, 0, false)
		rpcutil.RestrictBusinessBranches(&header, actor, "", now)
		sel, err := tx.Select(ctx, header)
		if err != nil {
			return err
		}
		if len(sel.Rows) != 1 {
			return erpwire.ErrNotFound
		}
		row := sel.Rows[0]
		scope := actor.SiteSelection()
		if scope.Site != "" && (evidence != nil || row["operating_site_code"] != nil) && row["operating_site_code"] != scope.Site {
			return erpwire.ErrNotFound
		}
		if row["status"] == "draft" && row["issued_snapshot_id"] == nil && kind == "invoice" {
			items, e := tx.Select(ctx, rpcutil.OrgSelect("invoice_items", []string{"description", "quantity", "unit", "unit_price_satang", "amount_satang", "tax_rate_bps"}, actor, []erpwire.Predicate{printEq("invoice_id", id)}, []erpwire.Order{{Column: "position"}, {Column: "id"}}, 500, 0, false))
			if e != nil {
				return e
			}
			if items.HasMore || !completePrintLines(row, items.Rows) {
				return erpwire.ErrNotFound
			}
			packet = erpwire.Row{"number": row["doc_no"], "seller": erpwire.Row{"name": actor.OrgName()}, "buyer": erpwire.Row{"name": row["client_name"]}, "lines": items.Rows, "vat_by_rate": row["tax_breakdown"]}
			for _, k := range []string{"issue_date", "due_date", "prices_include_vat", "subtotal_satang", "discount_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"} {
				packet[k] = row[k]
			}
		} else {
			switch row["status"] {
			case "sent", "overdue", "partially_paid", "paid":
			default:
				return erpwire.ErrNotFound
			}
			sid, _ := row["issued_snapshot_id"].(string)
			if sid == "" {
				return erpwire.ErrNotFound
			}
			fields := []string{"snapshot"}
			if evidence != nil {
				fields = append(fields, "issued_at")
			}
			snap, e := tx.Select(ctx, rpcutil.OrgSelect("invoice_snapshots", fields, actor, []erpwire.Predicate{printEq("id", sid), printEq("invoice_id", id), printEq("number", row["doc_no"])}, nil, 1, 0, false))
			if e != nil {
				return e
			}
			if len(snap.Rows) != 1 {
				return erpwire.ErrNotFound
			}
			// A full TX copy containing frozen taxpayer IDs requires the owner and an
			// organization-wide finance read, in addition to the scoped parent and snapshot RLS.
			orgWide := actor.AuthorizeOrgWide("finance", "access", "", now) == nil
			full := actor.Role() == erpwire.Owner && orgWide
			packet = issuedPacket(row, snap.Rows[0]["snapshot"], kind, full)
			if packet == nil {
				return erpwire.ErrNotFound
			}
			if evidence != nil {
				if !full {
					return erpwire.ErrForbidden
				}
				if e = evidence.read(ctx, tx, actor, id, kind, row, snap.Rows[0]); e != nil {
					return e
				}
			}
			if kind == "receipt" {
				if !orgWide || row["status"] != "paid" {
					return erpwire.ErrNotFound
				}
				if e = addPayment(ctx, tx, actor, row, id, packet); e != nil {
					return e
				}
			}
		}
		packet["id"] = id
		packet["kind"] = kind
		packet["org_id"] = actor.OrgID()
		packet["status"] = row["status"]
		return nil
	})
	return packet, err
}

func printEq(key string, val any) erpwire.Predicate {
	return erpwire.Predicate{Column: key, Op: erpwire.Equal, Value: val}
}

func completePrintLines(row erpwire.Row, lines []erpwire.Row) bool {
	left, ok := rpcutil.SatangFromRow(row, "subtotal_satang")
	if !ok || left <= 0 || erpwire.ValidateSatang(left) != nil || len(lines) == 0 {
		return false
	}
	for _, line := range lines {
		amt, ok := rpcutil.SatangFromRow(line, "amount_satang")
		if !ok || amt < 0 || amt > left {
			return false
		}
		left -= amt
	}
	return left == 0
}

func issuedPacket(row erpwire.Row, raw any, kind string, full bool) erpwire.Row {
	snap, _ := raw.(map[string]any)
	doc, _ := snap["document"].(map[string]any)
	buyer, _ := snap["buyer"].(map[string]any)
	seller, _ := snap["seller"].(map[string]any)
	tax, _ := snap["taxInvoice"].(map[string]any)
	if snap["kind"] != "operational_invoice" || buyer["id"] != row["client_id"] || doc["number"] != row["doc_no"] || seller["legalName"] == nil || buyer["name"] == nil {
		return nil
	}
	if tax != nil && tax["branchCode"] != row["branch_code"] {
		return nil
	}
	if seller["branchCode"] != nil && seller["branchCode"] != row["branch_code"] {
		return nil
	}
	from := erpwire.Row{"name": seller["legalName"], "address": seller["address"], "branch_code": seller["branchCode"]}
	to := erpwire.Row{"name": buyer["name"], "address": buyer["address"], "branch_code": buyer["branchCode"]}
	if kind == "tax" {
		number, _ := doc["number"].(string)
		if tax["docType"] != "TX" || tax["branchCode"] == nil || !strings.HasPrefix(number, "TX-") {
			return nil
		}
		from["branch_code"] = tax["branchCode"]
		if full {
			from["tax_id"] = seller["taxId"]
			to["tax_id"] = buyer["taxId"]
		}
	}
	result := erpwire.Row{"number": doc["number"], "issue_date": doc["issueDate"], "due_date": doc["dueDate"], "seller": from, "buyer": to, "prices_include_vat": doc["pricesIncludeVat"], "vat_by_rate": doc["vatByRate"]}
	for key, name := range map[string]string{"subtotal_satang": "subtotalSatang", "discount_satang": "discountSatang", "total_satang": "totalSatang", "vat_satang": "vatSatang", "wht_satang": "whtSatang", "net_satang": "amountDueSatang"} {
		amt, ok := rpcutil.SatangFromRow(row, key)
		orig, valid := rpcutil.SatangFromRow(doc, name)
		if !ok || !valid || amt != orig || amt < 0 || erpwire.ValidateSatang(amt) != nil {
			return nil
		}
		result[key] = amt
	}
	entries, _ := snap["lines"].([]any)
	lines := make([]erpwire.Row, 0, len(entries))
	for _, entry := range entries {
		line, _ := entry.(map[string]any)
		lines = append(lines, erpwire.Row{"description": line["description"], "unit": line["unit"], "quantity": line["quantity"], "unit_price_satang": line["unitPriceSatang"], "amount_satang": line["amountSatang"], "tax_rate_bps": line["taxRateBps"]})
	}
	if !completePrintLines(row, lines) {
		return nil
	}
	result["lines"] = lines
	return result
}

// Only one wholly allocated, verified payment qualifies. A receipt reference
// identifies that payment; this read does not allocate a new document number.
func addPayment(ctx context.Context, tx erpwire.ReadTx, actor erpwire.Actor, row erpwire.Row, id string, out erpwire.Row) error {
	records, err := tx.Select(ctx, rpcutil.OrgSelect("invoice_receipts", []string{"id", "client_id", "paid_at", "method", "verification_state", "reversal_of", "amount_satang", "receipt_amount_satang"}, actor, []erpwire.Predicate{printEq("invoice_id", id)}, nil, 2, 0, false))
	if err != nil {
		return err
	}
	if len(records.Rows) != 1 || records.HasMore {
		return erpwire.ErrNotFound
	}
	p := records.Rows[0]
	if p["client_id"] != row["client_id"] || p["verification_state"] != "verified" || p["reversal_of"] != nil {
		return erpwire.ErrNotFound
	}
	net, ok := rpcutil.SatangFromRow(row, "net_satang")
	amount, a := rpcutil.SatangFromRow(p, "amount_satang")
	total, b := rpcutil.SatangFromRow(p, "receipt_amount_satang")
	if !ok || !a || !b || amount != net || net <= 0 || total != net {
		return erpwire.ErrNotFound
	}
	q := rpcutil.OrgSelect("payments", []string{"id"}, actor, nil, nil, 1, 0, false)
	q.Any = [][]erpwire.Predicate{{printEq("reversal_of", p["id"]), printEq("refund_of", p["id"])}}
	changes, err := tx.Select(ctx, q)
	if err != nil {
		return err
	}
	if len(changes.Rows) != 0 {
		return erpwire.ErrNotFound
	}
	stamp, _ := p["paid_at"].(string)
	paid, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return erpwire.ErrNotFound
	}
	out["paid_on"] = paid.In(time.FixedZone("ICT", 7*3600)).Format(time.DateOnly)
	out["payment_method"] = p["method"]
	out["payment_id"] = p["id"]
	out["paid_satang"] = net
	return nil
}
