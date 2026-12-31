// Package commercial implements the native Go /api/v2/commercial/ RPC handlers
// covering clients, deals, CRM, telesale, POS, appointments, and clinic (#662-safe).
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

var clinicalSensitiveFields = []string{
	"soap_note",
	"diagnosis",
	"clinical_notes",
	"prescription",
}

// Handler serves commercial domain RPC endpoints under /api/v2/commercial/.
type Handler struct {
	store   erpwire.Store
	resolve rpcutil.ActorResolver
	now     func() time.Time
	mux     *http.ServeMux
}

// NewHandler builds a commercial RPC router backed by an erpwire.Store and ActorResolver.
func NewHandler(store erpwire.Store, resolve rpcutil.ActorResolver, now func() time.Time) *Handler {
	if now == nil {
		now = time.Now
	}
	h := &Handler{
		store:   store,
		resolve: resolve,
		now:     now,
		mux:     http.NewServeMux(),
	}
	h.mux.HandleFunc("/api/v2/commercial/clients", h.handleClients)
	h.mux.HandleFunc("/api/v2/commercial/deals", h.handleDeals)
	h.mux.HandleFunc("/api/v2/commercial/deal-lost-reasons", h.handleLostReasons)
	h.mux.HandleFunc("/api/v2/commercial/crm", h.handleCRM)
	h.mux.HandleFunc("/api/v2/commercial/telesale", h.handleTelesale)
	h.mux.HandleFunc("/api/v2/commercial/pos", h.handlePOS)
	h.mux.HandleFunc("/api/v2/commercial/appointments", h.handleSelect("appointments", []string{"id", "org_id", "client_name", "scheduled_at", "branch_name", "status"}))
	h.mux.HandleFunc("/api/v2/commercial/clinic", h.handleDeskQueue)
	h.mux.HandleFunc("/api/v2/commercial/clinic/queue/{queue_ref}", h.handleDeskQueue)
	h.mux.HandleFunc("/api/v2/commercial/clinic/charts", h.handleClinic)
	return h
}

// ServeHTTP dispatches /api/v2/commercial/* requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

type createClientRequest struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	Period      string `json:"period"`
	OwnerUserID string `json:"owner_user_id"`
	SiteCode    string `json:"site_code"`
}

var clientColumns = []string{"id", "org_id", "name", "email", "phone", "period", "owner_user_id", "site_code"}

// clientListColumns add lifetime value, which readOwned keeps for owners and admins alone; a new client has none.
var clientListColumns = append(slices.Clone(clientColumns), "lifetime_satang")

func (h *Handler) handleClients(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var extra []erpwire.Predicate
		period := strings.TrimSpace(r.URL.Query().Get("period"))
		if period != "" && period != "all" {
			extra = append(extra, erpwire.Predicate{Column: "period", Op: erpwire.Equal, Value: period})
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q != "" {
			extra = append(extra, erpwire.Predicate{Column: "name", Op: erpwire.ILike, Value: "%" + q + "%"})
		}
		h.readOwned(w, r, "clients", "clients", clientListColumns, extra, nil, []erpwire.Order{{Column: "name"}}, 200, "lifetime_satang")
	case http.MethodPost:
		var req createClientRequest
		rpcutil.WriteInsert(
			w, r, h.store, h.moduleAction("clients", "create", h.now()), h.now(),
			"clients",
			clientColumns,
			nil,
			&req,
			func(actor erpwire.Actor) (erpwire.Row, error) {
				name, ok := rpcutil.CleanText(req.Name, 200, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				email, ok := rpcutil.CleanText(req.Email, 200, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				phone, ok := rpcutil.CleanText(req.Phone, 64, false)
				if !ok || (email == "" && phone == "") {
					return nil, erpwire.ErrBadArguments
				}
				period, ok := rpcutil.CleanText(req.Period, 64, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				if period == "" {
					period = "this_month"
				}
				row := erpwire.Row{
					"name":   name,
					"email":  email,
					"phone":  phone,
					"period": period,
				}
				return row, h.stampOwnership(actor, "clients", row, req.OwnerUserID, req.SiteCode)
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

type createDealRequest struct {
	Title       string          `json:"title"`
	Stage       string          `json:"stage"`
	ValueSatang json.RawMessage `json:"value_satang"`
	OwnerName   string          `json:"owner_name"`
	OwnerUserID string          `json:"owner_user_id"`
	SiteCode    string          `json:"site_code"`
	LostReason  string          `json:"lost_reason_id"`
}

type updateDealRequest struct {
	ID          string  `json:"id"`
	Stage       string  `json:"stage"`
	OwnerUserID *string `json:"owner_user_id"`
	LostReason  string  `json:"lost_reason_id"`
}

// lostReason adds why a deal was lost: the database refuses that stage without one of the organisation's reasons.
func lostReason(stage, reasonID string, row erpwire.Row) error {
	if stage != "lost" {
		return nil
	}
	if uuid.Validate(reasonID) != nil {
		return erpwire.ErrBadArguments
	}
	row["lost_reason_id"] = reasonID
	return nil
}

var dealColumns = []string{"id", "org_id", "title", "stage", "value_satang", "owner_name", "owner_user_id", "site_code"}

func validDealStage(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "lead", "contacted", "discovery", "proposal", "negotiation", "won", "lost":
		return strings.ToLower(strings.TrimSpace(raw)), true
	case "qualified":
		return "discovery", true
	default:
		return "", false
	}
}

func (h *Handler) handleDeals(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.readOwned(w, r, "deals", "deals", dealColumns, nil, nil, nil, 100, "value_satang")
	case http.MethodPost:
		var req createDealRequest
		rpcutil.WriteInsert(
			w, r, h.store, h.moduleAction("deals", "create", h.now()), h.now(),
			"deals", dealColumns, []string{"value_satang"}, &req,
			func(actor erpwire.Actor) (erpwire.Row, error) {
				title, ok := rpcutil.CleanText(req.Title, 200, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				stage, ok := rpcutil.CleanText(req.Stage, 64, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				if stage == "" {
					stage = "lead"
				}
				ownerName, ok := rpcutil.CleanText(req.OwnerName, 120, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				valueSatang, err := rpcutil.ParseNonNegativeSatang(req.ValueSatang)
				if err != nil {
					return nil, err
				}
				row := erpwire.Row{
					"title":        title,
					"stage":        stage,
					"value_satang": int64(valueSatang),
					"owner_name":   ownerName,
				}
				if err := lostReason(stage, req.LostReason, row); err != nil {
					return nil, err
				}
				return row, h.stampOwnership(actor, "deals", row, req.OwnerUserID, req.SiteCode)
			},
		)
	case http.MethodPatch:
		var req updateDealRequest
		h.updateOwned(w, r, "deals", "deals", dealColumns, &req, func(actor erpwire.Actor) (string, erpwire.Row, error) {
			id, ok := rpcutil.CleanText(req.ID, 64, true)
			if !ok {
				return "", nil, erpwire.ErrBadArguments
			}
			values := erpwire.Row{}
			if req.Stage != "" {
				stage, ok := validDealStage(req.Stage)
				if !ok {
					return "", nil, erpwire.ErrBadArguments
				}
				values["stage"] = stage
				if err := lostReason(stage, req.LostReason, values); err != nil {
					return "", nil, err
				}
			}
			if req.OwnerUserID != nil {
				owner, err := assignOwner(actor, "deals", *req.OwnerUserID, h.now())
				if err != nil {
					return "", nil, err
				}
				values["owner_user_id"] = owner
			}
			if len(values) == 0 {
				return "", nil, erpwire.ErrBadArguments
			}
			return id, values, nil
		}, "value_satang")
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodPatch)
	}
}

func (h *Handler) handleLostReasons(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	rpcutil.ReadList(w, r, h.store, h.moduleReader("deals", now), now, "deal_lost_reasons", []string{"id", "org_id", "name"},
		[]erpwire.Predicate{{Column: "active", Op: erpwire.Equal, Value: true}}, []erpwire.Order{{Column: "name"}}, 50, 0, nil)
}

func (h *Handler) handleCRM(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	rpcutil.ReadRPC(w, r, h.store, h.moduleReader("clients", now), now, "customer_segments_overview", "")
}

func (h *Handler) handleSelect(table string, cols []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rpcutil.ReadList(w, r, h.store, h.resolve, h.now(), table, cols, nil, nil, 100, 0, nil)
	}
}

func (h *Handler) moduleReader(module string, now time.Time) rpcutil.ActorResolver {
	return h.moduleAction(module, "access", now)
}

func (h *Handler) moduleAction(module, action string, now time.Time) rpcutil.ActorResolver {
	if h.resolve == nil {
		return nil
	}
	return func(r *http.Request) (context.Context, erpwire.Actor, error) {
		ctx, actor, err := h.resolve(r)
		if err == nil {
			err = actor.AuthorizeModule(module, action, now)
		}
		return ctx, actor, err
	}
}

func (h *Handler) handlePOS(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	rpcutil.ReadList(w, r, h.store, h.moduleReader("pos", now), now, "pos_orders",
		[]string{"id", "org_id", "receipt_no", "total_satang", "payment_method", "status"}, nil, nil, 100, 0,
		func(_ erpwire.Actor, row erpwire.Row) map[string]any {
			return rpcutil.FormatSatangFields(row, "total_satang")
		})
}

func (h *Handler) handleClinic(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	cols := []string{"id", "org_id", "patient_name", "visit_date", "status", "soap_note", "diagnosis", "clinical_notes", "prescription"}
	rpcutil.ReadList(
		w, r, h.store, h.moduleReader("records", now), now,
		"clinic_encounters", cols, nil, nil, 100, 0,
		func(actor erpwire.Actor, row erpwire.Row) map[string]any {
			out := rpcutil.FormatSatangFields(row)
			if !canReadClinicalSOAP(actor, now) {
				for _, field := range clinicalSensitiveFields {
					delete(out, field)
				}
				out["clinical_redacted"] = true
			}
			return out
		},
	)
}

// canReadClinicalSOAP enforces #662 clinical SOAP confidentiality for non-privileged roles.
func canReadClinicalSOAP(actor erpwire.Actor, now time.Time) bool {
	role := strings.ToLower(string(actor.Role()))
	if role == "owner" || role == "admin" || role == "manager" {
		return true
	}
	return actor.AuthorizeModule("clinic", "edit", now) == nil ||
		actor.AuthorizeModule("clinic", "approve", now) == nil
}
