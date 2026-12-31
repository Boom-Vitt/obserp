// Package ops implements the native Go /api/v2/ops/ RPC handlers covering
// inventory, products, warehouse, requisitions, hr (#773-safe), payroll,
// org-chart, and settings.
package ops

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// Handler serves operations domain RPC endpoints under /api/v2/ops/.
type Handler struct {
	store   erpwire.ReadStore
	resolve rpcutil.ActorResolver
	now     func() time.Time
	mux     *http.ServeMux
}

// NewHandler builds an ops RPC router bound to an erpwire.ReadStore and ActorResolver.
func NewHandler(store erpwire.ReadStore, resolve rpcutil.ActorResolver, now func() time.Time) *Handler {
	if now == nil {
		now = time.Now
	}
	h := &Handler{
		store:   store,
		resolve: resolve,
		now:     now,
		mux:     http.NewServeMux(),
	}
	h.mux.HandleFunc("/api/v2/ops/inventory", h.forModule("inventory").handleSelect("inventory_items", []string{"id", "org_id", "sku", "name", "qty_on_hand", "warehouse_code", "warehouse_name", "expired", "near_expiry", "under_reorder"}))
	h.mux.HandleFunc("/api/v2/ops/products", h.forModule("products").handleProducts)
	// Archive checks products:delete itself (and the database, owner or admin); ModuleResolver would authorize a POST as create.
	h.mux.HandleFunc("/api/v2/ops/products/archive", func(w http.ResponseWriter, r *http.Request) {
		rpcutil.ArchiveRecord(w, r, h.store, h.resolve, h.now(), "products", "product")
	})
	h.mux.HandleFunc("/api/v2/ops/plans/archive", func(w http.ResponseWriter, r *http.Request) {
		rpcutil.ArchiveRecord(w, r, h.store, h.resolve, h.now(), "planner", "plan")
	})
	h.mux.HandleFunc("/api/v2/ops/warehouse", h.forModule("inventory").handleSelect("warehouses", []string{"id", "org_id", "code", "name", "city", "capacity_pct"}))
	h.mux.HandleFunc("/api/v2/ops/requisitions", h.forModule("requisitions").handleRequisitions)
	h.mux.HandleFunc("/api/v2/ops/hr", h.forModule("hr").handleHR)
	// These two check hr:edit themselves; ModuleResolver would let hr:access read the lists.
	h.mux.HandleFunc("/api/v2/ops/hr/approvers", h.handleApprovers)
	h.mux.HandleFunc("/api/v2/ops/hr/leave-quotas", h.handleLeaveQuotas)
	h.mux.HandleFunc("/api/v2/ops/payroll", h.forModule("payroll").handleSatangSelect("payroll_runs", []string{"id", "org_id", "period", "headcount", "gross_satang", "wht_satang", "net_satang", "status"}, []erpwire.Order{{Column: "period", Descending: true}}, "gross_satang", "wht_satang", "net_satang"))
	h.mux.HandleFunc("/api/v2/ops/org-chart", h.forModule("organization").handleOrgChart)
	// Plans are edited with PUT, which ModuleResolver refuses; handlePlans checks planner:<action> itself.
	h.mux.HandleFunc("/api/v2/ops/plans", h.handlePlans)
	h.mux.HandleFunc("/api/v2/ops/settings", h.handleSettings)
	h.mux.HandleFunc("/api/v2/ops/flows", h.sceneRPC("recent_flows"))
	h.mux.HandleFunc("/api/v2/ops/scene", h.sceneRPC("scene_counts"))
	return h
}

// Bind authorization to the registered handler, including requests routed through an alias.
func (h Handler) forModule(module string) *Handler {
	h.resolve = rpcutil.ModuleResolver(h.resolve, h.now, module)
	return &h
}

// ServeHTTP dispatches /api/v2/ops/* requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) handleSelect(table string, cols []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rpcutil.ReadList(w, r, h.store, h.resolve, h.now(), table, cols, nil, nil, 100, 0, nil)
	}
}

func (h *Handler) handleSatangSelect(table string, cols []string, order []erpwire.Order, satangKeys ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rpcutil.ReadList(
			w, r, h.store, h.resolve, h.now(), table, cols, nil, order, 100, 0,
			func(_ erpwire.Actor, row erpwire.Row) map[string]any {
				return rpcutil.FormatSatangFields(row, satangKeys...)
			},
		)
	}
}

func (h *Handler) handleHR(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	// Owner decision 2026-12-08: the employee directory is for HR staff; hr:access alone (accountant,
	// credentialing) is refused here rather than answered with an empty list. It carries no identity or bank fields.
	resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) {
		ctx, actor, err := h.resolve(r)
		if err == nil && !canListEmployees(actor, now) {
			err = erpwire.ErrForbidden
		}
		return ctx, actor, err
	}
	cols := []string{"id", "org_id", "employee_code", "full_name", "home_branch", "department", "title", "hire_date", "termination_date", "contract_ended"}
	// Only the listed columns leave, whatever row the store hands back.
	rpcutil.ReadList(w, r, h.store, resolve, now, "employees", cols, nil, []erpwire.Order{{Column: "employee_code"}, {Column: "id"}}, 100, 0, func(_ erpwire.Actor, row erpwire.Row) map[string]any {
		out := make(map[string]any, len(cols))
		for _, c := range cols {
			if v, ok := row[c]; ok {
				out[c] = v
			}
		}
		return out
	})
}

func (h *Handler) handleSettings(w http.ResponseWriter, r *http.Request) {
	rpcutil.ReadRPC(w, r, h.store, h.resolve, h.now(), "ops_health_snapshot", "")
}

// sceneRPC answers the hospital scene with the body a scene function builds (recent_flows: allowlisted kinds of the
// modules the caller may open; scene_counts: the counts the caller has the right to), filtered in SQL. Unlike ReadRPC
// it adds no envelope, so the body carries no id at all.
func (h *Handler) sceneRPC(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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
		var raw json.RawMessage
		err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			var e error
			raw, e = tx.ReadRPC(ctx, name, erpwire.Row{"p_org_id": actor.OrgID()})
			return e
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, raw)
	}
}

// canListEmployees: owner, admin, or an HR role (hr, hr_manager hold hr:edit or hr:approve), as the directory's SQL gate.
func canListEmployees(actor erpwire.Actor, now time.Time) bool {
	if actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin {
		return true
	}
	return actor.AuthorizeModule("hr", "approve", now) == nil ||
		actor.AuthorizeModule("hr", "edit", now) == nil
}

type createRequisitionRequest struct {
	ReqNo       string `json:"req_no"`
	Department  string `json:"department"`
	RequestedBy string `json:"requested_by"`
}

var requisitionColumns = []string{"id", "org_id", "req_no", "department", "status", "requested_by"}

type createProductRequest struct {
	rpcutil.CreateSite
	SKU             string          `json:"sku"`
	Name            string          `json:"name"`
	Unit            string          `json:"unit"`
	UnitPriceSatang json.RawMessage `json:"unit_price_satang"`
}

type createOrgUnitRequest struct {
	Name string `json:"name"`
}

var (
	productColumns = []string{"id", "org_id", "operating_site_code", "sku", "name", "unit_price_satang", "unit"}
	orgUnitColumns = []string{"id", "org_id", "name", "name_th", "parent_id", "manager_name", "headcount"}
)

func (h *Handler) handleProducts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rpcutil.ReadList(w, r, h.store, h.resolve, h.now(), "products", productColumns, rpcutil.ArchivedFilter(r, "active"), nil, 100, 0,
			func(_ erpwire.Actor, row erpwire.Row) map[string]any {
				return rpcutil.FormatSatangFields(row, "unit_price_satang")
			})
	case http.MethodPost:
		var req createProductRequest
		now := h.now()
		rpcutil.WriteInsert(
			w, r, h.store, h.resolve, now,
			"products", productColumns, []string{"unit_price_satang"}, &req,
			func(actor erpwire.Actor) (erpwire.Row, error) {
				sku, ok := rpcutil.CleanText(req.SKU, 80, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				name, ok := rpcutil.CleanText(req.Name, 200, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				unit, ok := rpcutil.CleanText(req.Unit, 40, false)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				if unit == "" {
					unit = "piece"
				}
				price, err := rpcutil.ParseNonNegativeSatang(req.UnitPriceSatang)
				if err != nil {
					return nil, err
				}
				row := erpwire.Row{
					"name":              name,
					"unit":              unit,
					"unit_price_satang": int64(price),
				}
				if sku != "" {
					row["sku"] = sku
				}
				return req.CreateSite.Bind(r, actor, "products", now, row)
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) handleOrgChart(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleSelect("org_units", orgUnitColumns)(w, r)
	case http.MethodPost:
		var req createOrgUnitRequest
		rpcutil.WriteInsert(
			w, r, h.store, h.resolve, h.now(),
			"org_units", orgUnitColumns, nil, &req,
			func(_ erpwire.Actor) (erpwire.Row, error) {
				name, ok := rpcutil.CleanText(req.Name, 120, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				return erpwire.Row{"name": name}, nil
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) handleRequisitions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleSelect("requisitions", requisitionColumns)(w, r)
	case http.MethodPost:
		var req createRequisitionRequest
		rpcutil.WriteInsert(
			w, r, h.store, h.resolve, h.now(),
			"requisitions", requisitionColumns, nil, &req,
			func(_ erpwire.Actor) (erpwire.Row, error) {
				reqNo, ok := rpcutil.CleanText(req.ReqNo, 64, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				department, ok := rpcutil.CleanText(req.Department, 120, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				requestedBy, ok := rpcutil.CleanText(req.RequestedBy, 120, true)
				if !ok {
					return nil, erpwire.ErrBadArguments
				}
				return erpwire.Row{
					"req_no":       reqNo,
					"department":   department,
					"status":       "pending",
					"requested_by": requestedBy,
				}, nil
			},
		)
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}
