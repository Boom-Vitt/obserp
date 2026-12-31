// Package finance implements the native Go /api/v2/finance/ RPC handlers
// covering overview, invoices, quotes, purchases, vendors, expenses, reports,
// and paginated virtualized ledger feeds. All monetary values use integer satang
// computed by PostgreSQL and formatted solely via internal/money.FormatBaht.
package finance

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/money"
	"github.com/google/uuid"
)

const (
	defaultVATRateBps = 700
	defaultWHTRateBps = 300
)

var financeSatangKeys = []string{
	"subtotal_satang",
	"vat_satang",
	"wht_satang",
	"total_satang",
	"net_satang",
	"outstanding_satang",
	"amount_satang",
}

// Handler serves finance domain RPC endpoints under /api/v2/finance/.
type Handler struct {
	store          erpwire.ReadStore
	resolve        rpcutil.ActorResolver
	now            func() time.Time
	mux            *http.ServeMux
	visibleChatOCR func(context.Context, erpwire.Actor, string, map[string]any) map[string]any
}

// NewHandler builds a finance RPC router backed by an erpwire.ReadStore and ActorResolver.
func NewHandler(store erpwire.ReadStore, resolve rpcutil.ActorResolver, now func() time.Time) *Handler {
	return NewHandlerWithChatOCR(store, resolve, now, nil)
}

// NewHandlerWithChatOCR binds the chat verifier before the per-module handlers are copied.
func NewHandlerWithChatOCR(store erpwire.ReadStore, resolve rpcutil.ActorResolver, now func() time.Time, visible func(context.Context, erpwire.Actor, string, map[string]any) map[string]any) *Handler {
	if now == nil {
		now = time.Now
	}
	h := &Handler{
		store:          store,
		resolve:        resolve,
		now:            now,
		mux:            http.NewServeMux(),
		visibleChatOCR: visible,
	}
	h.mux.HandleFunc("/api/v2/finance/overview", h.forModule("finance").handleOverview)
	h.mux.HandleFunc("/api/v2/finance/invoices", h.forModule("finance").handleInvoices)
	h.mux.HandleFunc("/api/v2/finance/quotes", h.forModule("quotes").handleQuotes)
	h.mux.HandleFunc("GET /api/v2/finance/quotes/{id}/print", h.forModule("quotes").handlePrintQuote)
	h.mux.HandleFunc("GET /api/v2/finance/invoices/{id}/print", h.forModule("finance").handlePrintInvoice)
	// This POST prepares a read-only document from form input. It needs owner finance access, not create.
	h.mux.HandleFunc("POST /api/v2/finance/invoices/{id}/etax", h.handleETax)
	h.mux.HandleFunc("/api/v2/finance/purchases", h.forModule("purchases").handleFinanceTable("purchases", []string{"id", "org_id", "po_no", "vendor_name", "status", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"}))
	h.mux.HandleFunc("/api/v2/finance/vendors", h.forModule("vendors").handleVendors)
	h.mux.HandleFunc("/api/v2/finance/expenses", h.forModule("expenses").handleExpenses)
	// Archive checks module:delete itself; ModuleResolver would authorize a POST as create.
	h.mux.HandleFunc("/api/v2/finance/vendors/archive", h.archive("vendors", "vendor"))
	h.mux.HandleFunc("/api/v2/finance/expenses/archive", h.archive("expenses", "expense_claim"))
	h.mux.HandleFunc("/api/v2/finance/expenses/approver", h.handleExpenseApprover)
	h.mux.HandleFunc("/api/v2/finance/expenses/claim", h.handleExpenseClaim)
	h.mux.HandleFunc("/api/v2/finance/expenses/decide", h.handleExpenseDecide)
	h.mux.HandleFunc("/api/v2/finance/expenses/submit", h.handleExpenseSubmit)
	h.mux.HandleFunc("/api/v2/finance/expenses/edit", h.handleExpenseEdit)
	h.mux.HandleFunc("/api/v2/finance/expenses/picture", h.handleExpensePicture)
	h.mux.HandleFunc("/api/v2/finance/expenses/picture/remove", h.handleExpensePictureRemove)
	h.mux.HandleFunc("/api/v2/finance/expenses/seen", h.handleExpenseSeen)
	h.mux.HandleFunc("/api/v2/finance/expenses/waiting", h.handleExpensesWaiting)
	h.mux.HandleFunc("/api/v2/finance/reports", h.forModule("reports").handleReports)
	h.mux.HandleFunc("/api/v2/finance/ledger", h.forModule("finance").handleLedger)
	h.mux.HandleFunc("/api/v2/finance/receivables/branches", h.forModule("finance").handleReceivablesByBranch)
	return h
}

// Bind authorization to the registered handler, including requests routed through an alias.
func (h Handler) forModule(module string) *Handler {
	h.resolve = rpcutil.ModuleResolver(h.resolve, h.now, module)
	return &h
}

// ServeHTTP dispatches /api/v2/finance/* requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, h.now(), "")
	if !ok {
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var snapshotRaw, settingsRaw json.RawMessage
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		snapshotRaw, txErr = tx.ReadRPC(ctx, "assistant_finance_snapshot", erpwire.Row{"p_org_id": actor.OrgID()})
		if txErr != nil {
			return txErr
		}
		settingsRaw, txErr = tx.ReadRPC(ctx, "read_financial_settings", erpwire.Row{"p_org_id": actor.OrgID()})
		return txErr
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	snapshot := decodeRawNumberJSON(snapshotRaw)
	annotateSnapshotBaht(snapshot)
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"org_id":   actor.OrgID(),
		"snapshot": snapshot,
		"settings": decodeRawNumberJSON(settingsRaw),
	})
}

func annotateSnapshotBaht(v any) {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return
	}
	for _, pair := range []struct {
		satangKey   string
		bahtKey     string
		defaultZero bool
	}{
		{"cash_balance_satang", "cash_baht", true},
		{"unpaid_satang", "receivable_baht", true},
		{"pending_claims_satang", "payable_baht", true},
		{"pending_expense_claims_satang", "pending_expense_claims_baht", true},
		{"invoiced_total_satang", "invoiced_baht", false},
		{"pipeline_satang", "pipeline_baht", false},
	} {
		if existing, has := m[pair.bahtKey].(string); has && existing != "" {
			continue
		}
		if satang, ok := snapshotSatang(m, pair.satangKey); ok {
			m[pair.bahtKey] = money.FormatBaht(satang)
		} else if pair.defaultZero {
			m[pair.bahtKey] = "0.00"
		}
	}
}

func snapshotSatang(m map[string]any, key string) (money.Satang, bool) {
	if s, ok := rpcutil.SatangFromRow(erpwire.Row(m), key); ok {
		return s, true
	}
	if rawStr, ok := m[key].(string); ok {
		trimmed := strings.TrimSpace(rawStr)
		if trimmed != "" && !strings.ContainsAny(trimmed, ".eE") {
			if parsed, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				return money.Satang(parsed), true
			}
		}
	}
	return 0, false
}

func (h *Handler) handleReports(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "")
	if !ok {
		return
	}
	// Reuse the authenticated request for the usual RPC/list response and transactional row checks.
	bound := func(*http.Request) (context.Context, erpwire.Actor, error) { return ctx, actor, nil }
	scope := r.URL.Query()
	if actor.Authorize("profit:view", now) == nil && actor.AuthorizeScope("finance", "access", scope.Get("site_code"), scope.Get("department_code"), now) == nil {
		rpcutil.ReadRPC(w, r, h.store, bound, now, "assistant_finance_snapshot", "")
		return
	}
	rpcutil.ReadList(w, r, h.store, bound, now, "erp_own_report_schedules", []string{"id", "name", "report_kind", "cadence"}, []erpwire.Predicate{{Column: "created_by", Op: erpwire.Equal, Value: actor.UserID()}}, []erpwire.Order{{Column: "id"}}, 100, 0, nil)
}

func (h *Handler) handleLedger(w http.ResponseWriter, r *http.Request) {
	limit := parseIntQuery(r, "limit", 250, 1, 500)
	offset := parseIntQuery(r, "offset", 0, 0, 1_000_000)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	var extra []erpwire.Predicate
	if q != "" {
		extra = append(extra, erpwire.Predicate{Column: "doc_no", Op: erpwire.ILike, Value: "%" + q + "%"})
	}
	rpcutil.ReadList(
		w, r, h.store, h.resolve, h.now(),
		"finance_ledger",
		[]string{"id", "org_id", "doc_no", "posted_at", "account_code", "description", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"},
		extra,
		[]erpwire.Order{{Column: "posted_at", Descending: true}, {Column: "id"}},
		limit,
		offset,
		func(_ erpwire.Actor, row erpwire.Row) map[string]any {
			return rpcutil.FormatSatangFields(row, financeSatangKeys...)
		},
	)
}

func (h *Handler) handleFinanceTable(table string, cols []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { h.readFinanceTable(w, r, table, cols, nil) }
}

func (h *Handler) readFinanceTable(w http.ResponseWriter, r *http.Request, table string, cols []string, where []erpwire.Predicate) {
	rpcutil.ReadList(
		w, r, h.store, h.resolve, h.now(), table, cols, where, nil, 100, 0,
		func(_ erpwire.Actor, row erpwire.Row) map[string]any {
			return rpcutil.FormatSatangFields(row, financeSatangKeys...)
		},
	)
}

func (h *Handler) archive(module, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rpcutil.ArchiveRecord(w, r, h.store, h.resolve, h.now(), module, kind)
	}
}

type createInvoiceRequest struct {
	DocNo          string          `json:"doc_no"`
	ClientName     string          `json:"client_name"`
	SubtotalSatang json.RawMessage `json:"subtotal_satang"`
}

type createExpenseRequest struct {
	ClaimNo         string           `json:"claim_no"`
	Category        string           `json:"category"`
	Vendor          string           `json:"vendor,omitempty"`
	SubtotalSatang  json.RawMessage  `json:"subtotal_satang"`
	ReviewedReceipt *reviewedReceipt `json:"reviewed_receipt,omitempty"`
}

type reviewedReceipt struct {
	ScanID      string          `json:"scan_id"`
	SpentOn     string          `json:"spent_on"`
	TotalSatang json.RawMessage `json:"total_satang"`
	// Flags on the stored scan the reviewer confirmed, each with the value confirmed, and corrected
	// values the claim does not keep; both only answer the scan's field checks (checkScanReview).
	ConfirmedFlags map[string]string `json:"confirmed_flags,omitempty"`
	TaxID          *string           `json:"tax_id,omitempty"`
	SubtotalSatang json.RawMessage   `json:"subtotal_satang,omitempty"`
	VATSatang      json.RawMessage   `json:"vat_satang,omitempty"`
	// The scanned picture as a data URL, kept with the claim; it must be the very picture the scan read.
	Picture string `json:"picture,omitempty"`
}

var (
	invoiceColumns = []string{"id", "org_id", "doc_no", "client_name", "status", "branch_code", "operating_site_code", "issue_date", "due_date", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang", "outstanding_satang"}
	expenseColumns = []string{"id", "org_id", "claim_no", "category", "status", "subtotal_satang", "vat_satang", "wht_satang", "net_satang"}
)

type createQuoteRequest struct {
	QuoteNo        string          `json:"quote_no"`
	ClientName     string          `json:"client_name"`
	SubtotalSatang json.RawMessage `json:"subtotal_satang"`
}

type createVendorRequest struct {
	rpcutil.CreateSite
	Name             string `json:"name"`
	TaxID            string `json:"tax_id"`
	PaymentTermsDays int    `json:"payment_terms_days"`
}

var (
	quoteColumns  = []string{"id", "org_id", "quote_no", "client_name", "status", "branch_code", "subtotal_satang", "vat_satang", "total_satang"}
	vendorColumns = []string{"id", "org_id", "operating_site_code", "name", "tax_id_masked", "payment_terms_days", "total_satang"}
)

func (h *Handler) handleQuotes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var where []erpwire.Predicate
		if id := strings.TrimSpace(r.URL.Query().Get("id")); id != "" {
			where = []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: id}}
		}
		h.readFinanceTable(w, r, "quotes", quoteColumns, where)
	case http.MethodPost:
		var req createQuoteRequest
		rpcutil.WriteInsert(
			w, r, h.store, h.resolve, h.now(),
			"quotes", quoteColumns, financeSatangKeys, &req,
			func(_ erpwire.Actor) (erpwire.Row, error) {
				quoteNo, ok := rpcutil.CleanText(req.QuoteNo, 64, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				clientName, ok := rpcutil.CleanText(req.ClientName, 200, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				subtotal, err := rpcutil.ParseNonNegativeSatang(req.SubtotalSatang)
				if err != nil {
					return nil, err
				}
				vat, total, err := VATExclusiveTotal(subtotal, defaultVATRateBps)
				if err != nil {
					return nil, err
				}
				return erpwire.Row{
					"quote_no":        quoteNo,
					"client_name":     clientName,
					"status":          "draft",
					"subtotal_satang": int64(subtotal),
					"vat_satang":      int64(vat),
					"total_satang":    int64(total),
				}, nil
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) handleVendors(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.readFinanceTable(w, r, "vendors", vendorColumns, rpcutil.ArchivedFilter(r, "active"))
	case http.MethodPost:
		var req createVendorRequest
		now := h.now()
		rpcutil.WriteInsert(
			w, r, h.store, h.resolve, now,
			"vendors", vendorColumns, financeSatangKeys, &req,
			func(actor erpwire.Actor) (erpwire.Row, error) {
				name, ok := rpcutil.CleanText(req.Name, 200, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				taxID, ok := rpcutil.CleanText(req.TaxID, 80, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				days := req.PaymentTermsDays
				if days <= 0 {
					days = 30
				}
				if days > 3650 {
					return nil, erpwire.ErrBadArguments
				}
				row := erpwire.Row{
					"name":               name,
					"payment_terms_days": days,
				}
				if taxID != "" {
					row["tax_id_masked"] = taxID
				}
				return req.CreateSite.Bind(r, actor, "vendors", now, row)
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) handleInvoices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleFinanceTable("invoices", invoiceColumns)(w, r)
	case http.MethodPost:
		var req createInvoiceRequest
		rpcutil.WriteInsert(
			w, r, h.store, h.resolve, h.now(),
			"invoices", invoiceColumns, financeSatangKeys, &req,
			func(actor erpwire.Actor) (erpwire.Row, error) {
				docNo, ok := rpcutil.CleanText(req.DocNo, 64, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				clientName, ok := rpcutil.CleanText(req.ClientName, 200, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				subtotal, err := rpcutil.ParseNonNegativeSatang(req.SubtotalSatang)
				if err != nil {
					return nil, err
				}
				vat, total, err := VATExclusiveTotal(subtotal, defaultVATRateBps)
				if err != nil {
					return nil, err
				}
				wht, err := computeBpsSatang(subtotal, defaultWHTRateBps)
				if err != nil {
					return nil, err
				}
				net := total - wht
				if net < 0 || net > money.MaxSafeSatang || erpwire.ValidateSatang(net) != nil {
					return nil, erpwire.ErrBadArguments
				}
				row := erpwire.Row{
					"doc_no":             docNo,
					"client_name":        clientName,
					"status":             "posted",
					"subtotal_satang":    int64(subtotal),
					"vat_satang":         int64(vat),
					"wht_satang":         int64(wht),
					"total_satang":       int64(total),
					"net_satang":         int64(net),
					"outstanding_satang": int64(net),
				}
				// Same default as the database trigger: a new invoice belongs to the selected site.
				if site := actor.SiteSelection().Site; site != "" {
					row["operating_site_code"] = site
				}
				return row, nil
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) handleExpenses(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.readFinanceTable(w, r, "expenses", expenseColumns, rpcutil.ArchivedFilter(r, "archived_at"))
	case http.MethodPost:
		var req createExpenseRequest
		// The scan check reads with the resolved context: the PostgreSQL store needs its verified identity.
		actorCtx := r.Context()
		resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) {
			ctx, actor, err := h.resolve(r)
			actorCtx = ctx
			return ctx, actor, err
		}
		rpcutil.WriteInsertUpTo(
			maxExpenseBody, w, r, h.store, resolve, h.now(),
			"expenses", expenseColumns, financeSatangKeys, &req,
			func(actor erpwire.Actor) (erpwire.Row, error) {
				row, err := expenseRow(req)
				if err != nil {
					return nil, err
				}
				return row, h.checkScanReview(actorCtx, actor, req.ReviewedReceipt, row)
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

// ExpenseClaimRow builds the pending claim row that POST /finance/expenses
// inserts for a reviewed receipt; clientKey (a UUID) makes the write idempotent.
func ExpenseClaimRow(claimNo, category, spentOn, clientKey string, totalSatang int64) (erpwire.Row, error) {
	return expenseRow(createExpenseRequest{ClaimNo: claimNo, Category: category, ReviewedReceipt: &reviewedReceipt{
		ScanID: clientKey, SpentOn: spentOn, TotalSatang: json.RawMessage(strconv.FormatInt(totalSatang, 10)),
	}})
}

func expenseRow(req createExpenseRequest) (erpwire.Row, error) {
	// Optional: the database numbers every claim (EXP-<year>-<n>), and a receipt may have no document number.
	claimNo, ok := rpcutil.CleanText(req.ClaimNo, 64, false)
	if !ok {
		return nil, erpwire.ErrBadArguments
	}
	category, ok := rpcutil.CleanText(req.Category, 120, true)
	if !ok {
		return nil, erpwire.ErrBadArguments
	}
	vendor, ok := rpcutil.CleanText(req.Vendor, 200, false)
	if !ok {
		return nil, erpwire.ErrBadArguments
	}
	if err := screenExpense(claimNo, category, vendor); err != nil {
		return nil, err
	}
	if receipt := req.ReviewedReceipt; receipt != nil {
		total, err := rpcutil.ParseNonNegativeSatang(receipt.TotalSatang)
		day, dateErr := time.Parse(time.DateOnly, receipt.SpentOn)
		if err != nil || total <= 0 || dateErr != nil || day.Year() < 2000 ||
			uuid.Validate(receipt.ScanID) != nil || len(req.SubtotalSatang) != 0 {
			return nil, erpwire.ErrBadArguments
		}
		return erpwire.Row{
			"claim_no": claimNo, "category": category, "receipt_vendor": vendor, "status": "pending",
			"subtotal_satang": int64(total), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(total),
			"receipt_client_key": receipt.ScanID, "receipt_spent_on": receipt.SpentOn,
		}, nil
	}
	// A claim repays what was paid, so the typed amount is the claim, as for a reviewed receipt and self-service.
	amount, err := rpcutil.ParseNonNegativeSatang(req.SubtotalSatang)
	if err != nil {
		return nil, err
	}
	return erpwire.Row{
		"claim_no": claimNo, "category": category, "receipt_vendor": vendor, "status": "pending",
		"subtotal_satang": int64(amount), "vat_satang": int64(0), "wht_satang": int64(0), "net_satang": int64(amount),
	}, nil
}

// checkScanReview refuses a claim from a scan while a field the rules flagged at scan time is neither
// confirmed nor corrected by the signed-in user; a corrected value must pass its check again.
// A reviewed receipt must name a scan this user stored in this workspace: an unknown, unsaved or
// another user's scan id is refused (404), so the field checks cannot be skipped by naming no real scan.
// A picture goes into row only when that scan read it, and with it passed the patient-data gate.
func (h *Handler) checkScanReview(ctx context.Context, actor erpwire.Actor, receipt *reviewedReceipt, row erpwire.Row) error {
	if receipt == nil {
		return nil
	}
	var scan struct {
		Fields      localai.OCRFields `json:"fields"`
		FieldFlags  map[string]string `json:"field_flags"`
		RawText     string            `json:"raw_text"`
		RasterSHA   string            `json:"raster_sha256"`
		ChatBinding json.RawMessage   `json:"chat_ocr_binding"`
	}
	var chatScan map[string]any
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		sel, err := tx.Select(ctx, erpwire.Select{
			Table:   "agent_ocr_results",
			Columns: []string{"result"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
				{Column: "id", Op: erpwire.Equal, Value: receipt.ScanID},
			},
			Limit: 1,
		})
		if err != nil {
			return err
		}
		if len(sel.Rows) != 1 {
			return erpwire.ErrNotFound
		}
		var raw []byte
		switch v := sel.Rows[0]["result"].(type) {
		case string:
			raw = []byte(v)
		case []byte:
			raw = v
		default:
			if raw, err = json.Marshal(v); err != nil {
				return err
			}
		}
		id, err := uuid.Parse(receipt.ScanID)
		if err != nil || json.Unmarshal(raw, &scan) != nil || strings.TrimSpace(scan.RawText) == "" {
			return erpwire.ErrNotFound
		}
		// A missing binding cannot downgrade a chat scan to a standalone scan.
		if id.Version() == 8 || scan.ChatBinding != nil {
			if json.Unmarshal(raw, &chatScan) != nil || chatScan == nil {
				return erpwire.ErrNotFound
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// The verifier reads the room and file. Release the first connection before it runs.
	if chatScan != nil && (h.visibleChatOCR == nil || h.visibleChatOCR(ctx, actor, receipt.ScanID, chatScan) == nil) {
		return erpwire.ErrNotFound
	}
	if err := addPicture(row, receipt.Picture, scan.RasterSHA); err != nil {
		return err
	}
	if len(scan.FieldFlags) == 0 {
		return nil
	}
	total, _ := rpcutil.ParseNonNegativeSatang(receipt.TotalSatang) // expenseRow validated it
	reviewed := localai.OCRFields{Date: &receipt.SpentOn, TaxID: receipt.TaxID, TotalSatang: (*int64)(&total)}
	for _, a := range []struct {
		raw json.RawMessage
		dst **int64
	}{{receipt.SubtotalSatang, &reviewed.SubtotalSatang}, {receipt.VATSatang, &reviewed.VATSatang}} {
		if len(a.raw) == 0 {
			continue
		}
		v, err := rpcutil.ParseNonNegativeSatang(a.raw)
		if err != nil {
			return err
		}
		*a.dst = (*int64)(&v)
	}
	pending := localai.PendingFlags(scan.Fields, reviewed, scan.FieldFlags, scan.RawText, receipt.ConfirmedFlags, h.now())
	if len(pending) > 0 {
		return &rpcutil.FieldReviewError{Message: localai.ReviewMessage, Fields: pending}
	}
	return nil
}

// VATExclusiveTotal returns invoice VAT and the gross total before withholding.
func VATExclusiveTotal(subtotal money.Satang, rateBps int64) (vat, total money.Satang, err error) {
	vat, err = computeBpsSatang(subtotal, rateBps)
	if err != nil {
		return 0, 0, err
	}
	total = subtotal + vat
	if erpwire.ValidateSatang(total) != nil {
		return 0, 0, erpwire.ErrBadArguments
	}
	return vat, total, nil
}

// computeBpsSatang computes half-up integer satang for basis points without floats or int64 overflow.
func computeBpsSatang(amount money.Satang, bps int64) (money.Satang, error) {
	if amount < 0 || amount > money.MaxSafeSatang || bps < 0 || bps > 10000 {
		return 0, erpwire.ErrBadArguments
	}
	num := big.NewInt(int64(amount))
	num.Mul(num, big.NewInt(bps))
	num.Mul(num, big.NewInt(2))
	num.Add(num, big.NewInt(10000))
	num.Div(num, big.NewInt(20000))
	if !num.IsInt64() {
		return 0, erpwire.ErrBadArguments
	}
	res := money.Satang(num.Int64())
	if erpwire.ValidateSatang(res) != nil {
		return 0, erpwire.ErrBadArguments
	}
	return res, nil
}

func parseIntQuery(r *http.Request, key string, fallback, minVal, maxVal int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	if parsed < minVal {
		return minVal
	}
	if parsed > maxVal {
		return maxVal
	}
	return parsed
}

func decodeRawNumberJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil
	}
	return out
}

// Keep context referenced cleanly.
var _ context.Context
