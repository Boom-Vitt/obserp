package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/hospital"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const (
	hospitalMaxBody = 2 << 20
	maxHospitalOrgs = 1024
)

// hospitalAPI serves /api/v2/hospital/*. Every organisation has its own book,
// so one tenant's postings never reach another's. With a database
// (rt.appPool) each book is a hospital.PGStore that keeps every HIS message in
// PostgreSQL; fixture and mobile daemons keep their books in memory.
type hospitalAPI struct {
	rt       *daemonRuntime
	seedDemo bool

	mu     sync.Mutex
	books  map[string]*hospital.Book
	stores map[string]*hospital.PGStore
}

// registerHospitalRoutes mounts the hospital back-office API.
func registerHospitalRoutes(routes map[string]http.Handler, rt *daemonRuntime, seedDemo bool) {
	api := &hospitalAPI{rt: rt, seedDemo: seedDemo || rt.env.HospitalDemo == "1",
		books: map[string]*hospital.Book{}, stores: map[string]*hospital.PGStore{}}
	routes["/api/v2/erp/tax/withholding"] = http.HandlerFunc(api.taxPeriod)
	routes["/api/v2/hospital/overview"] = http.HandlerFunc(api.handleOverview)
	routes["/api/v2/hospital/his-ingest"] = http.HandlerFunc(api.handleHISIngest)
	routes["/api/v2/hospital/df/calculate"] = http.HandlerFunc(api.handleDFCalculate)
	routes["/api/v2/hospital/vat/apportion"] = http.HandlerFunc(api.handleVATApportion)
	routes["/api/v2/hospital/df/statements"] = api.handleWorkflow(hospital.WorkflowDoctorFee, "doctor_fees:create")
	routes["/api/v2/hospital/vat/periods"] = api.handleWorkflow(hospital.WorkflowMixedVAT, "mixed_vat:create")
	routes["/api/v2/hospital/pharmacy/dispenses"] = api.handleWorkflow(hospital.WorkflowDispense, "pharmacy_stock:edit")
	routes["/api/v2/hospital/longstay/contracts"] = api.handleWorkflow(hospital.WorkflowLongstay, "longstay:create")
	routes["/api/v2/hospital/longstay/amortise"] = api.handleWorkflow(hospital.WorkflowAmortise, "longstay:edit")
	routes["/api/v2/hospital/longstay/void-amortisation"] = api.handleWorkflow(hospital.WorkflowVoidAmortise, "longstay:approve")
}

// book returns the caller's book: in memory, or with a database, the store
// that keeps it (nil book).
func (a *hospitalAPI) book(ctx context.Context, orgID string) (*hospital.Book, *hospital.PGStore, error) {
	if orgID == "" {
		return nil, nil, erpwire.ErrUnauthenticated
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if b, ok := a.books[orgID]; ok {
		return b, nil, nil
	}
	if s, ok := a.stores[orgID]; ok {
		return nil, s, nil
	}
	if len(a.books)+len(a.stores) >= maxHospitalOrgs {
		return nil, nil, hospital.ErrLedgerFull
	}
	if a.rt.appPool != nil {
		// shortcut: a book's first load holds the daemon-wide lock; load outside it once many organisations share a daemon.
		s, err := hospital.OpenPGStore(ctx, a.rt.appPool, orgID, a.seedDemo, a.rt.now())
		if err != nil {
			return nil, nil, err
		}
		a.stores[orgID] = s
		return nil, s, nil
	}
	b := hospital.NewBook()
	if a.seedDemo {
		var err error
		if b, err = hospital.NewDemoBook(a.rt.now()); err != nil {
			return nil, nil, err
		}
	}
	a.books[orgID] = b
	return b, nil, nil
}

// writeHospitalError reports a refused request. The detail is one of the
// hospital package's fixed messages; those never quote request content.
func writeHospitalError(w http.ResponseWriter, err error) {
	status, code := http.StatusBadRequest, "invalid_request"
	switch {
	case errors.Is(err, hospital.ErrOutsideScope):
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	case errors.Is(err, rpcutil.ErrInvalidPayload):
		rpcutil.WriteError(w, err)
		return
	case errors.Is(err, hospital.ErrIdempotencyConflict):
		status, code = http.StatusConflict, "idempotency_conflict"
	case errors.Is(err, hospital.ErrWorkflowConflict):
		status, code = http.StatusConflict, "record_exists"
	case errors.Is(err, hospital.ErrWorkflowNotFound):
		status, code = http.StatusNotFound, "record_not_found"
	case errors.Is(err, hospital.ErrLedgerFull):
		status, code = http.StatusInsufficientStorage, "ledger_full"
	case errors.Is(err, hospital.ErrBookChanged):
		status, code = http.StatusConflict, "book_changed"
	case errors.Is(err, hospital.ErrUnbalanced), errors.Is(err, hospital.ErrStoreUnavailable):
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	rpcutil.WriteJSON(w, status, map[string]string{"error": code, "detail": err.Error()})
}

func workflowModule(kind string) string {
	switch kind {
	case hospital.WorkflowDoctorFee:
		return "doctor_fees"
	case hospital.WorkflowMixedVAT:
		return "mixed_vat"
	case hospital.WorkflowDispense:
		return "pharmacy_stock"
	case hospital.WorkflowLongstay, hospital.WorkflowAmortise, hospital.WorkflowVoidAmortise:
		return "longstay"
	}
	return ""
}

func (a *hospitalAPI) handleWorkflow(kind string, permission string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := authorizeBusiness(w, r, a.rt, http.MethodPost, permission)
		if !ok {
			return
		}
		var input map[string]any
		if err := rpcutil.DecodeJSON(r, hospitalMaxBody, &input); err != nil || input == nil {
			writeHospitalError(w, rpcutil.ErrInvalidPayload)
			return
		}
		payload, err := json.Marshal(input)
		if err != nil {
			writeHospitalError(w, rpcutil.ErrInvalidPayload)
			return
		}
		if len(phiguard.Scan(phiguard.Field{Name: "back_office_record", Text: string(payload)})) > 0 {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "zero_phi_pan_blocked"})
			return
		}
		var scope struct{ Branch string }
		if err := json.Unmarshal(payload, &scope); err != nil {
			writeHospitalError(w, rpcutil.ErrInvalidPayload)
			return
		}
		site := hospital.WorkflowSite(kind, scope.Branch)
		if err := businessScope(actor, permission, site, "", a.rt.now()); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		book, store, ok := a.bookFor(r.Context(), w, actor.OrgID())
		if !ok {
			return
		}
		var record hospital.WorkflowRecord
		now := a.rt.now()
		if store != nil {
			record, err = store.RecordWorkflow(r.Context(), kind, payload, now)
		} else {
			record, err = book.RecordWorkflow(kind, payload, now)
		}
		if err != nil {
			writeHospitalError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusCreated, record)
	}
}

func (a *hospitalAPI) bookFor(ctx context.Context, w http.ResponseWriter, orgID string) (*hospital.Book, *hospital.PGStore, bool) {
	book, store, err := a.book(ctx, orgID)
	if err == nil {
		return book, store, true
	}
	switch {
	case errors.Is(err, erpwire.ErrUnauthenticated):
		rpcutil.WriteError(w, err)
	case errors.Is(err, hospital.ErrLedgerFull):
		writeHospitalError(w, err)
	default:
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
	}
	return nil, nil, false
}

func (a *hospitalAPI) handleOverview(w http.ResponseWriter, r *http.Request) {
	actor, ok := authorizeBusiness(w, r, a.rt, http.MethodGet, "")
	if !ok {
		return
	}
	now := a.rt.now()
	requested := r.URL.Query().Get("site_code")
	if entity := r.URL.Query().Get("entity_id"); entity != "" {
		if requested != "" && entity != requested {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		requested = entity
	}
	allows := func(module, site, dept string) bool {
		return (requested == "" || requested == site) && businessScope(actor, module+":access", site, dept, now) == nil
	}
	modules := []string{"hospital_finance", "doctor_fees", "mixed_vat", "pharmacy_stock", "longstay"}
	permitted := false
	for _, module := range modules {
		if allows(module, requested, r.URL.Query().Get("department_code")) {
			permitted = true
			break
		}
	}
	if !permitted {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	// A department query cannot select site totals.
	if r.URL.Query().Get("department_code") != "" {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	vat := func(site, dept string) bool { return allows("mixed_vat", site, dept) }
	finance := func(site, dept string) bool { return allows("hospital_finance", site, dept) }
	book, store, ok := a.bookFor(r.Context(), w, actor.OrgID())
	if !ok {
		return
	}
	var overview hospital.Overview
	var err error
	if store != nil {
		overview, err = store.ScopedOverview(r.Context(), now, finance, vat)
	} else {
		overview, err = book.ScopedOverview(now, finance, vat)
	}
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	out := map[string]any{"as_of": overview.AsOf, "demo": overview.Demo, "persistence": overview.Persistence, "scope": overview.Scope}
	if allows("hospital_finance", requested, "") {
		out["entities"] = overview.Entities
		out["consolidated"] = overview.Consolidated
		if overview.SampleHL7 != "" {
			batch, err := hospital.ParseDFTP03(overview.SampleHL7)
			if err == nil {
				visible := finance(batch.HospitalID, "")
				for _, c := range batch.Charges {
					visible = visible && finance(batch.HospitalID, c.CostCenter)
				}
				if visible {
					out["sample_hl7"] = overview.SampleHL7
				}
			}
		}
	}
	if allows("doctor_fees", "", "") && overview.DoctorFees != nil {
		out["doctor_fees"] = overview.DoctorFees
	}
	if allows("pharmacy_stock", "", "") {
		pharmacy := overview.Pharmacy
		// The organisation's own stock replaces the book's sample register, under the inventory directory's rights.
		rows, real, err := a.rt.stockOnHand(r.Context(), actor)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return
		}
		if real {
			pharmacy = pharmacyFromStock(rows, now)
		} else if !canSeeStockValue(actor, now) {
			levels := make([]hospital.StockLevel, len(pharmacy.StockLevels))
			for i, l := range pharmacy.StockLevels {
				l.ValueSatang = nil
				levels[i] = l
			}
			pharmacy.StockLevels = levels
		}
		out["pharmacy"] = pharmacy
	}
	if allows("longstay", "LONGSTAY", "") && overview.Longstay != nil {
		out["longstay"] = overview.Longstay
	}
	records := []hospital.WorkflowRecord{}
	for _, record := range overview.WorkflowRecords {
		module := workflowModule(record.Kind)
		if module != "" && allows(module, hospital.WorkflowSite(record.Kind, record.Site), "") {
			records = append(records, record)
		}
	}
	out["workflow_records"] = records
	rpcutil.WriteJSON(w, http.StatusOK, out)
}

// hisIngestRequest carries exactly one of an HL7 v2 DFT^P03 message or a JSON batch.
type hisIngestRequest struct {
	HL7   string          `json:"hl7,omitempty"`
	Batch *hospital.Batch `json:"batch,omitempty"`
}

type hisIngestResponse struct {
	hospital.IngestResult
	GLTotals    []hospital.AccountBalance `json:"gl_totals"`
	Persistence string                    `json:"persistence"`
}

func (a *hospitalAPI) handleHISIngest(w http.ResponseWriter, r *http.Request) {
	actor, ok := authorizeBusiness(w, r, a.rt, http.MethodPost, "hospital_finance:create")
	if !ok {
		return
	}
	var req hisIngestRequest
	if err := rpcutil.DecodeJSON(r, hospitalMaxBody, &req); err != nil {
		writeHospitalError(w, err)
		return
	}
	if (req.HL7 == "") == (req.Batch == nil) {
		writeHospitalError(w, rpcutil.ErrInvalidPayload)
		return
	}
	var batch hospital.Batch
	if req.Batch != nil {
		batch = *req.Batch
	} else {
		var err error
		if batch, err = hospital.ParseDFTP03(req.HL7); err != nil {
			writeHospitalError(w, err)
			return
		}
	}
	book, store, ok := a.bookFor(r.Context(), w, actor.OrgID())
	if !ok {
		return
	}
	allowed := func(site, dept string) bool {
		return businessScope(actor, "hospital_finance:create", site, dept, a.rt.now()) == nil
	}
	res := hisIngestResponse{Persistence: "memory"}
	var err error
	if store != nil {
		res.Persistence = "postgres"
		res.IngestResult, res.GLTotals, err = store.IngestScoped(r.Context(), batch, a.rt.now(), allowed)
	} else if res.IngestResult, err = book.Ledger.IngestScoped(batch, allowed); err == nil {
		res.GLTotals = book.Ledger.TrialBalance(res.HospitalID, "")
		if !book.Ledger.SiteReadable(res.HospitalID, allowed) {
			res.GLTotals = nil
			res.TieOut = hospital.TieOutReport{}
		}
	}
	if err != nil {
		writeHospitalError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, res)
}

func (a *hospitalAPI) handleDFCalculate(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeBusiness(w, r, a.rt, http.MethodPost, "doctor_fees:access"); !ok {
		return
	}
	var req hospital.DFRequest
	if err := rpcutil.DecodeJSON(r, hospitalMaxBody, &req); err != nil {
		writeHospitalError(w, err)
		return
	}
	result, err := hospital.CalculateDF(req)
	if err != nil {
		writeHospitalError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, result)
}

func (a *hospitalAPI) handleVATApportion(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeBusiness(w, r, a.rt, http.MethodPost, "mixed_vat:access"); !ok {
		return
	}
	var req hospital.VATRequest
	if err := rpcutil.DecodeJSON(r, hospitalMaxBody, &req); err != nil {
		writeHospitalError(w, err)
		return
	}
	result, err := hospital.ApportionVAT(req)
	if err != nil {
		writeHospitalError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, result)
}

func (a *hospitalAPI) taxPeriod(w http.ResponseWriter, r *http.Request) {
	perm := "finance:access"
	if a.rt.hospitalOn() {
		perm = "finance:access|doctor_fees:access|mixed_vat:access"
	}
	actor, ok := authorizeBusiness(w, r, a.rt, http.MethodGet, perm)
	if !ok {
		return
	}
	period := r.URL.Query().Get("period")
	if period == "" {
		period = a.rt.now().In(bangkokTime).Format("2006-01")
	}
	out := hospital.TaxReport{Certificates: []hospital.Certificate{}, PP30: []hospital.BranchVAT{}}
	var err error
	if a.rt.hospitalOn() {
		var b *hospital.Book
		var s *hospital.PGStore
		b, s, err = a.book(r.Context(), actor.OrgID())
		if err != nil {
			writeHospitalError(w, err)
			return
		}
		fees := actor.AuthorizeModule("doctor_fees", "access", a.rt.now()) == nil
		vat := func(site, dept string) bool {
			return actor.AuthorizeScope("mixed_vat", "access", site, dept, a.rt.now()) == nil
		}
		if s != nil {
			out, err = s.TaxPeriod(r.Context(), period, fees, vat)
		} else {
			out, err = b.TaxPeriod(period, fees, vat)
		}
		if err != nil {
			writeHospitalError(w, err)
			return
		}
	} else if len(period) != 7 {
		writeHospitalError(w, hospital.ErrWorkflowInput)
		return
	} else if parsed, err := time.Parse("2006-01", period); err != nil || parsed.Year() < 2000 || parsed.Year() > 2099 {
		writeHospitalError(w, hospital.ErrWorkflowInput)
		return
	}
	if a.rt.appPool != nil && actor.AuthorizeModule("finance", "access", a.rt.now()) == nil {
		err = a.rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) error {
			for offset := 0; ; {
				sel, err := tx.Select(r.Context(), erpwire.Select{Table: "erp_supplier_certificates", Columns: []string{"reference", "period", "payee_ref", "income_type", "gross_satang", "wht_satang", "form"}, Where: []erpwire.Predicate{{Column: "period", Op: erpwire.Equal, Value: period}}, Order: []erpwire.Order{{Column: "id"}}, Offset: offset, Limit: 100})
				if err != nil {
					return err
				}
				for _, v := range sel.Rows {
					out.Certificates = append(out.Certificates, hospital.Certificate{Reference: stringValue(v["reference"]), Period: period, Payee: stringValue(v["payee_ref"]), Income: stringValue(v["income_type"]), Gross: int64Value(v["gross_satang"]), WHT: int64Value(v["wht_satang"]), Form: stringValue(v["form"])})
				}
				if !sel.HasMore || len(sel.Rows) == 0 {
					return nil
				}
				offset += len(sel.Rows)
			}
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	}
	if a.rt.erpParity != nil && actor.AuthorizeModule("finance", "access", a.rt.now()) == nil {
		book, store, e := a.rt.erpParity.book(r.Context(), actor.OrgID())
		if e != nil {
			writeERPError(w, e)
			return
		}
		read := func(b *erpmodules.Book) error {
			for _, v := range b.PaidWithholding(period, actor, a.rt.now()) {
				out.Certificates = append(out.Certificates, hospital.Certificate{Reference: "50T-" + v.PaymentEntry, Period: period, Payee: v.Supplier, Income: v.Withholding.Income, Gross: v.Withholding.Base, WHT: v.Withheld, Form: v.Withholding.Form})
			}
			return nil
		}
		if store != nil {
			e = store.View(r.Context(), read)
		} else {
			e = read(book)
		}
		if e != nil {
			writeERPError(w, e)
			return
		}
	}
	if err := out.TotalReturns(); err != nil {
		writeHospitalError(w, err)
		return
	}
	rpcutil.WriteJSON(w, 200, struct {
		hospital.TaxReport
		Period string `json:"period"`
	}{out, period})
}
