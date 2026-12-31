package finance

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/etax"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

func maySignETax(actor erpwire.Actor, now time.Time) bool {
	return actor.Role() == erpwire.Owner && !actor.Auditor() && actor.SiteSelection().State != erpwire.SiteRevoked &&
		actor.AuthorizeOrgWide("finance", "access", "", now) == nil && actor.AuthorizeOrgWide("finance", "approve", "", now) == nil
}

// Resolve a new live identity and read a new transaction after waiting for
// the signing device. Revalidating the initial actor cannot detect revocation.
func (h *Handler) recheckETax(r *http.Request, initial erpwire.Actor, id string, req etaxRequest, site, expected string) error {
	ctx, actor, err := h.resolve(r)
	now := h.now()
	if err != nil {
		return err
	}
	if actor.UserID() != initial.UserID() || actor.OrgID() != initial.OrgID() || !initial.SameAccess(actor) ||
		rpcutil.CheckOperatingSite(r, actor) != nil || !maySignETax(actor, now) {
		return erpwire.ErrForbidden
	}
	var evidence etaxEvidence
	packet, err := h.invoicePacket(ctx, actor, now, id, req.Kind, &evidence)
	if err != nil {
		return err
	}
	d, err := req.document(packet, evidence, now)
	if err != nil {
		return err
	}
	if evidence.site != site || actor.AuthorizeApproval("finance", site, "", d.TotalSatang, h.now()) != nil {
		return erpwire.ErrForbidden
	}
	b, err := etax.UnsignedXML(d)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != expected {
		return erpwire.ErrIdentityChanged
	}
	return r.Context().Err()
}

// recoverETax reads a historical artifact. A subsequent payment reversal
// prevents issuance but does not erase the original signed evidence.
func (h *Handler) recoverETax(w http.ResponseWriter, r *http.Request, s *etax.Signer) {
	w.Header().Set("Cache-Control", "private, no-store")
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "")
	if !ok {
		return
	}
	if h.store == nil || !maySignETax(actor, now) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	id := r.PathValue("id")
	var body struct {
		OrgID string `json:"org_id"`
		Kind  string `json:"kind"`
		Hash  string `json:"expected_sha256"`
	}
	if len(id) != 36 || uuid.Validate(id) != nil || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		r.Header.Get(rpcutil.OperatingSiteHeader) == "" || rpcutil.DecodeJSON(r, 1024, &body) != nil ||
		len(body.Hash) != 64 || body.Kind != "tax" && body.Kind != "receipt" {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if body.OrgID != actor.OrgID() {
		rpcutil.WriteError(w, erpwire.ErrIdentityChanged)
		return
	}
	q := etax.Recovery{OrgID: actor.OrgID(), InvoiceID: uuid.MustParse(id).String(), Kind: etax.TaxInvoice, ExpectedSHA256: body.Hash}
	if body.Kind == "receipt" {
		q.Kind = etax.Receipt
	}
	var signed etax.SignedResult
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		lookup := rpcutil.OrgSelect("invoices", []string{"branch_code", "operating_site_code", "total_satang"}, actor, []erpwire.Predicate{printEq("id", id)}, nil, 1, 0, false)
		rpcutil.RestrictBusinessBranches(&lookup, actor, "", now)
		records, err := tx.Select(ctx, lookup)
		if err != nil {
			return err
		}
		if len(records.Rows) != 1 {
			return erpwire.ErrNotFound
		}
		row := records.Rows[0]
		q.Site, _ = row["operating_site_code"].(string)
		q.Branch, _ = row["branch_code"].(string)
		total, ok := rpcutil.SatangFromRow(row, "total_satang")
		if selected := actor.SiteSelection().Site; selected != "" && selected != q.Site {
			return erpwire.ErrNotFound
		}
		if !ok || actor.AuthorizeApproval("finance", q.Site, "", int64(total), h.now()) != nil {
			return erpwire.ErrForbidden
		}
		signed, err = s.Recover(ctx, q)
		if err != nil {
			return erpwire.ErrNotFound
		}
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, signed)
}
