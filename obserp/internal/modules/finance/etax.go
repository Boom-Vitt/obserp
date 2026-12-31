package finance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/etax"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/money"
	"github.com/google/uuid"
)

// These are descriptors missing from the issued ERP document, never editable amounts or identities.
type etaxRequest struct {
	Kind            string           `json:"kind"`
	OrgID           string           `json:"org_id"`
	Expected        string           `json:"expected_number"`
	PaymentID       string           `json:"payment_id"`
	Receipt         string           `json:"receipt_number"`
	ReceiptIssuedAt string           `json:"receipt_issued_at"`
	SellerPostcode  string           `json:"seller_postcode"`
	Building        string           `json:"building_number"`
	Subdistrict     string           `json:"subdistrict_code"`
	BuyerPostcode   string           `json:"buyer_postcode"`
	Lines           []etaxDescriptor `json:"lines"`
}
type etaxDescriptor struct {
	Unit string `json:"unit_code"`
	Tax  string `json:"tax_type"`
}

func invalidTax(field string) error {
	return &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: "etax_" + field}
}

func (h *Handler) handleETax(w http.ResponseWriter, r *http.Request) {
	h.serveETax(w, r, nil)
}

// EnableETaxSigning is called once before serving, only after an operator has
// provisioned the org, certificate, device and private journal. Default is off.
func (h *Handler) EnableETaxSigning(signer *etax.Signer) {
	if signer != nil {
		h.EnableETaxRecovery(signer)
		h.mux.HandleFunc("POST /api/v2/finance/invoices/{id}/etax/sign", func(w http.ResponseWriter, r *http.Request) {
			h.serveETax(w, r, signer)
		})
	}
}

// EnableETaxRecovery exposes only retrieval of historical evidence.
func (h *Handler) EnableETaxRecovery(archive *etax.Signer) {
	if archive != nil {
		h.mux.HandleFunc("POST /api/v2/finance/invoices/{id}/etax/recover", func(w http.ResponseWriter, r *http.Request) {
			h.recoverETax(w, r, archive)
		})
	}
}

func (h *Handler) serveETax(w http.ResponseWriter, r *http.Request, signer *etax.Signer) {
	w.Header().Set("Cache-Control", "private, no-store")
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "")
	if !ok {
		return
	}
	if actor.Role() != erpwire.Owner || actor.AuthorizeOrgWide("finance", "access", "", now) != nil || actor.SiteSelection().State == erpwire.SiteRevoked {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	id := r.PathValue("id")
	var authorization struct {
		etaxRequest
		Authorize       bool   `json:"authorize"`
		PrivacyReviewed bool   `json:"privacy_review"`
		Mode            string `json:"signing_mode"`
		ExpectedSHA256  string `json:"expected_sha256"`
		Resume          string `json:"resume"`
	}
	req := &authorization.etaxRequest
	var body any = req
	if signer != nil {
		if !maySignETax(actor, now) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		body = &authorization
	}
	if len(id) != 36 || uuid.Validate(id) != nil || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		rpcutil.DecodeJSON(r, 64<<10, body) != nil ||
		req.Kind != "tax" && req.Kind != "receipt" ||
		req.Expected == "" || req.OrgID == "" || req.Kind == "tax" && (req.PaymentID != "" || req.Receipt != "" || req.ReceiptIssuedAt != "") {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if signer != nil && (r.Header.Get(rpcutil.OperatingSiteHeader) == "" || !authorization.Authorize || !authorization.PrivacyReviewed ||
		len(authorization.ExpectedSHA256) != 64 || authorization.Mode == "" ||
		authorization.Resume != "" && uuid.Validate(authorization.Resume) != nil) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if req.OrgID != actor.OrgID() {
		rpcutil.WriteError(w, erpwire.ErrIdentityChanged)
		return
	}
	var evidence etaxEvidence
	packet, err := h.invoicePacket(ctx, actor, now, id, req.Kind, &evidence)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	d, err := req.document(packet, evidence, now)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if signer != nil {
		if actor.AuthorizeApproval("finance", evidence.site, "", d.TotalSatang, h.now()) != nil {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		var liveErr error
		refresh := func() error {
			liveErr = h.recheckETax(r, actor, id, *req, evidence.site, authorization.ExpectedSHA256)
			return liveErr
		}
		result, err := signer.Sign(ctx, etax.Approval{
			Site: evidence.site, Recheck: refresh,
			OrgID: actor.OrgID(), ActorID: actor.UserID(), InvoiceID: uuid.MustParse(id).String(), PaymentID: req.PaymentID,
			ExpectedSHA256: authorization.ExpectedSHA256, PrivacyReviewed: authorization.PrivacyReviewed,
			Authorize: authorization.Authorize, Mode: authorization.Mode, Resume: authorization.Resume,
		}, d)
		// Do not disclose a completed signature after access or evidence changed
		// while the device was working. The encrypted result is already durable.
		if err == nil {
			liveErr = refresh()
		}
		if liveErr != nil {
			rpcutil.WriteError(w, liveErr)
			return
		}
		switch {
		case errors.Is(err, etax.ErrConflict):
			rpcutil.WriteError(w, &rpcutil.Refusal{Status: http.StatusConflict, Code: "etax_changed"})
		case errors.Is(err, etax.ErrCertificate):
			rpcutil.WriteError(w, invalidTax("certificate"))
		case errors.Is(err, etax.ErrReview):
			rpcutil.WriteError(w, &rpcutil.Refusal{Status: http.StatusConflict, Code: "etax_review_required"})
		case err != nil:
			rpcutil.WriteError(w, invalidTaxXML(err))
		case result.Resume != "":
			rpcutil.WriteJSON(w, http.StatusAccepted, result)
		default:
			rpcutil.WriteJSON(w, http.StatusOK, result)
		}
		return
	}
	b, err := etax.UnsignedXML(d)
	if err != nil {
		rpcutil.WriteError(w, invalidTaxXML(err))
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, erpwire.Row{
		"id": id, "org_id": actor.OrgID(), "kind": req.Kind, "number": d.Number, "issue_date": d.IssueDate,
		"total_satang": d.TotalSatang, "vat_satang": d.VATSatang, "status": "awaiting_signature",
		"sha256": fmt.Sprintf("%x", sha256.Sum256(b)), "xml": string(b),
	})
}

func invalidTaxXML(err error) error {
	if errors.Is(err, etax.ErrAddress) {
		return invalidTax("address")
	}
	if errors.Is(err, etax.ErrParty) {
		return invalidTax("party")
	}
	return invalidTax("invalid")
}

// The receipt view intentionally omits both taxpayer IDs. Keep them outside the print packet.
type etaxEvidence struct {
	issuedAt                time.Time
	sellerID, buyerID, site string
}

func (e *etaxEvidence) read(ctx context.Context, tx erpwire.ReadTx, actor erpwire.Actor, id, kind string, row, snapshot erpwire.Row) error {
	raw, _ := snapshot["snapshot"].(map[string]any)
	doc, _ := raw["document"].(map[string]any)
	seller, _ := raw["seller"].(map[string]any)
	buyer, _ := raw["buyer"].(map[string]any)
	if doc["issueDate"] != row["issue_date"] || doc["pricesIncludeVat"] != row["prices_include_vat"] {
		return erpwire.ErrNotFound
	}
	wht, valid := rpcutil.SatangFromRow(doc, "whtRateBps")
	if !valid || wht != 0 || kind == "tax" && seller["vatRegistered"] != true {
		return invalidTax("unsupported")
	}
	// Foreign-currency invoices also have THB ledger amounts. Do not export those as the sale price.
	fx, err := tx.Select(ctx, rpcutil.OrgSelect("fx_documents", []string{"id"}, actor, []erpwire.Predicate{printEq("invoice_id", id)}, nil, 1, 0, false))
	if err != nil {
		return err
	}
	if len(fx.Rows) > 0 || fx.HasMore {
		return invalidTax("unsupported")
	}
	stamp, _ := snapshot["issued_at"].(string)
	issued, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || issued.In(time.FixedZone("ICT", 7*3600)).Format(time.DateOnly) != doc["issueDate"] {
		return invalidTax("invalid")
	}
	e.issuedAt = issued
	e.site, _ = row["operating_site_code"].(string)
	e.sellerID, _ = seller["taxId"].(string)
	e.buyerID, _ = buyer["taxId"].(string)
	return nil
}

func taxParty(p erpwire.Row, id, postcode string) etax.Party {
	name, _ := p["name"].(string)
	address, _ := p["address"].(string)
	branch, _ := p["branch_code"].(string)
	return etax.Party{Name: name, Address: address, BranchCode: branch, TaxID: id, Postcode: postcode}
}

func (r etaxRequest) document(p erpwire.Row, e etaxEvidence, now time.Time) (etax.Document, error) {
	var d etax.Document
	if r.Expected != p["number"] || r.Kind == "receipt" && r.PaymentID != p["payment_id"] {
		return d, erpwire.ErrIdentityChanged
	}
	if len(r.Subdistrict) != 6 {
		return d, invalidTax("address")
	}
	d.Kind, d.Number, d.CreatedAt = etax.TaxInvoice, r.Expected, e.issuedAt
	d.IssueDate, _ = p["issue_date"].(string)
	if r.Kind == "receipt" {
		if r.PaymentID == "" || r.Receipt == "" || strings.TrimSpace(r.Receipt) != r.Receipt || strings.EqualFold(r.Receipt, r.Expected) || utf8.RuneCountInString(r.Receipt) > 16 {
			return d, invalidTax("receipt")
		}
		// The verified bank date is a lower bound, not evidence of when a receipt was issued.
		paidOn, _ := p["paid_on"].(string)
		issued, err := time.Parse(time.RFC3339, r.ReceiptIssuedAt)
		if err != nil || issued.Format("2006-01-02T15:04:00-07:00") != r.ReceiptIssuedAt || !strings.HasSuffix(r.ReceiptIssuedAt, "+07:00") ||
			issued.After(now) || d.IssueDate == "" || paidOn == "" || issued.Format(time.DateOnly) < d.IssueDate || issued.Format(time.DateOnly) < paidOn {
			return d, invalidTax("receipt")
		}
		d.Kind, d.Number, d.CreatedAt = etax.Receipt, r.Receipt, issued
		d.IssueDate = issued.Format(time.DateOnly)
	}
	d.Seller = taxParty(p["seller"].(erpwire.Row), e.sellerID, r.SellerPostcode)
	d.Buyer = taxParty(p["buyer"].(erpwire.Row), e.buyerID, r.BuyerPostcode)
	d.Seller.BuildingNumber = r.Building
	d.Seller.ProvinceCode, d.Seller.DistrictCode, d.Seller.SubdistrictCode = r.Subdistrict[:2], r.Subdistrict[:4], r.Subdistrict
	// issuedPacket already matched all six integer amounts against the header.
	inclusive, ok := p["prices_include_vat"].(bool)
	if !ok || p["discount_satang"] != money.Satang(0) || p["wht_satang"] != money.Satang(0) || p["net_satang"] != p["total_satang"] {
		return d, invalidTax("unsupported")
	}
	d.TotalSatang = int64(p["total_satang"].(money.Satang))
	d.VATSatang = int64(p["vat_satang"].(money.Satang))
	d.NetSatang = d.TotalSatang - d.VATSatang
	rows := p["lines"].([]erpwire.Row)
	if len(rows) != len(r.Lines) {
		return d, invalidTax("lines")
	}
	for i, row := range rows {
		line, ok := r.Lines[i].line(row, inclusive)
		if !ok {
			return d, invalidTax("lines")
		}
		d.Lines = append(d.Lines, line)
	}
	if !matchesTaxGroups(d, p["vat_by_rate"]) {
		return d, invalidTax("totals")
	}
	return d, nil
}

func wholeUnits(row erpwire.Row) int64 {
	if n, ok := rpcutil.SatangFromRow(row, "quantity"); ok {
		return int64(n)
	}
	var s string
	switch v := row["quantity"].(type) {
	case json.Number:
		s = v.String()
	case string:
		s = v
	}
	units, frac, _ := strings.Cut(s, ".")
	if strings.Trim(frac, "0") != "" || strings.Trim(units, "0123456789") != "" {
		return 0
	}
	n, err := strconv.ParseInt(units, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (x etaxDescriptor) line(row erpwire.Row, inclusive bool) (etax.Line, bool) {
	l := etax.Line{TaxType: x.Tax, UnitCode: x.Unit, Quantity: wholeUnits(row)}
	l.Description, _ = row["description"].(string)
	unit, _ := row["unit"].(string)
	price, a := rpcutil.SatangFromRow(row, "unit_price_satang")
	amount, b := rpcutil.SatangFromRow(row, "amount_satang")
	rate, c := rpcutil.SatangFromRow(row, "tax_rate_bps")
	if !a || !b || !c || !etax.SaleUnit(x.Unit) || etax.SaleUnit(unit) && unit != x.Unit ||
		rate != 0 && rate != 700 || x.Tax != etax.VAT && !(x.Tax == etax.Exempt && rate == 0) ||
		l.Quantity <= 0 || price <= 0 || amount <= 0 || amount > money.MaxSafeSatang ||
		int64(amount)%l.Quantity != 0 || int64(amount)/l.Quantity != int64(price) {
		return l, false
	}
	l.VATBasisPoints = int64(rate)
	// At most 700 times the largest validated posted line fits in int64.
	divisor := int64(10000)
	if inclusive {
		divisor += l.VATBasisPoints
	}
	l.VATSatang = (int64(amount)*l.VATBasisPoints + divisor/2) / divisor
	l.NetSatang = int64(amount)
	if inclusive {
		l.NetSatang -= l.VATSatang
	}
	if l.NetSatang%l.Quantity != 0 || (l.NetSatang*l.VATBasisPoints+5000)/10000 != l.VATSatang {
		return l, false
	}
	l.UnitPriceSatang = l.NetSatang / l.Quantity
	return l, true
}

// The ERP groups by rate. The XML also separates exempt and taxable zero-rated lines.
func matchesTaxGroups(d etax.Document, raw any) bool {
	type total struct{ base, vat int64 }
	groups := map[int64]total{}
	var net, vat int64
	for _, l := range d.Lines {
		g := groups[l.VATBasisPoints]
		groups[l.VATBasisPoints] = total{g.base + l.NetSatang, g.vat + l.VATSatang}
		net += l.NetSatang
		vat += l.VATSatang
	}
	rows, _ := raw.([]any)
	if net != d.NetSatang || vat != d.VATSatang || len(rows) != len(groups) {
		return false
	}
	for _, v := range rows {
		row, _ := v.(map[string]any)
		rate, a := rpcutil.SatangFromRow(row, "rateBps")
		base, b := rpcutil.SatangFromRow(row, "baseSatang")
		amount, c := rpcutil.SatangFromRow(row, "vatSatang")
		g, ok := groups[int64(rate)]
		if !a || !b || !c || !ok || g.base != int64(base) || g.vat != int64(amount) {
			return false
		}
		delete(groups, int64(rate))
	}
	return true
}
