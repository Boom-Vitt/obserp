package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

const (
	// The AI approval handlers still use these legacy capabilities.
	erpPostCap  erpwire.Capability = "payment:verify"
	erpWorkCap  erpwire.Capability = "record:write"
	erpStockCap erpwire.Capability = "inventory:manage"

	erpMaxBody = 1 << 20
	maxERPOrgs = 1024
)

var (
	errERPOrgsFull = &erpmodules.Error{Kind: erpmodules.ErrFull, Code: "book_full", Msg: "this daemon holds as many organisation books as it can"}
	// A failed demonstration seed is a bug, so it must surface as a 500, not as the seed's refusal.
	errERPSeedFailed = errors.New("obserpd: ERP demonstration seed failed")
)

// erpParityAPI serves /api/v2/erp/*. Every organisation has its own book, so
// one tenant's records never reach another's. With a database (rt.appPool)
// each book is an erpmodules.PGStore that keeps every accepted write in
// PostgreSQL; fixture and mobile daemons keep their books in memory.
type erpParityAPI struct {
	rt       *daemonRuntime
	seedDemo bool

	mu     sync.Mutex
	books  map[string]*erpmodules.Book
	stores map[string]*erpmodules.PGStore
}

// registerERPParityRoutes mounts the Odoo-parity ERP API. seedDemo fills each
// organisation's book with the demonstration data; it is on in fixture mode,
// which both the desktop and the embedded mobile daemon run.
func registerERPParityRoutes(routes map[string]http.Handler, rt *daemonRuntime, seedDemo bool) {
	registerDMSRoutes(routes, rt)
	a := &erpParityAPI{rt: rt, seedDemo: seedDemo || (rt != nil && rt.env.HospitalDemo == "1"), books: map[string]*erpmodules.Book{}, stores: map[string]*erpmodules.PGStore{}}
	if rt != nil {
		rt.erpParity = a
		nowFn := rt.now
		if nowFn == nil {
			nowFn = time.Now
		}
		routes["/api/v2/erp/hub-summary"] = phiguard.Respond(rt.handleERPHubSummary(nowFn))
	}
	routes["/api/v2/erp/overview"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := a.authorize(w, r, http.MethodGet, "")
		if !ok {
			return
		}
		if r.URL.Query().Has("site_code") || r.URL.Query().Has("entity_id") || r.URL.Query().Has("department_code") {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		ov, err := a.visibleOverview(r.Context(), actor, "", false, a.rt.now())
		writeERPResult(w, ov, err)
	})
	routes["/api/v2/erp/conversions/approve-discount"] = http.HandlerFunc(a.approveQuoteDiscount)
	routes["/api/v2/erp/conversions/accepted-quotes"] = http.HandlerFunc(a.acceptedARQuotes)
	routes["/api/v2/erp/conversions"] = http.HandlerFunc(a.convertSale)
	routes["/api/v2/erp/ess/me"] = http.HandlerFunc(a.employeeStatement)
	routes["/api/v2/erp/ess/requests"] = http.HandlerFunc(a.employeeRequest)
	routes["/api/v2/erp/ess/decisions"] = http.HandlerFunc(a.employeeDecision)
	approvePR := "requisitions:approve"
	createPR := erpSignedPost(a, "requisitions:create", erpmodules.OpRequisition)
	listPR := erpActorGet(a, "requisitions:access", func(b *erpmodules.Book, actor erpwire.Actor, r *http.Request, now time.Time) (map[string]any, error) {
		return map[string]any{"requisitions": a.bridgeSQLRequisitions(r, actor, now, b.Requisitions(actor, now))}, nil
	})
	routes["/api/v2/erp/procurement/requisitions"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			createPR(w, r)
			return
		}
		listPR(w, r)
	})
	routes["/api/v2/erp/procurement/requisitions/approve"] = erpSignedPost(a, approvePR, erpmodules.OpApproveRequisition)
	routes["/api/v2/erp/procurement/rfq-award"] = erpSignedPost(a, "purchases:create", erpmodules.OpAward)
	routes["/api/v2/erp/accounting/journal-entries"] = erpPost(a, "finance:create", erpmodules.OpPostJournal)
	routes["/api/v2/erp/accounting/periods/close"] = erpPost(a, "finance:approve", erpmodules.OpClosePeriod)
	// Month-end close review: the preparer submits, an independent approver sends back or approves.
	routes["/api/v2/erp/accounting/close"] = erpActorGet(a, "finance:create|finance:approve", func(b *erpmodules.Book, actor erpwire.Actor, r *http.Request, now time.Time) (closeView, error) {
		st, err := b.CloseStatus(r.URL.Query().Get("period"), now)
		return closeView{st, businessScope(actor, "finance:create", "", "", now) == nil, businessScope(actor, "finance:approve", "", "", now) == nil}, err
	})
	routes["/api/v2/erp/accounting/close/submit"] = erpSignedPost(a, "finance:create", erpmodules.OpSubmitClose)
	routes["/api/v2/erp/accounting/close/return"] = erpSignedPost(a, "finance:approve", erpmodules.OpReturnClose)
	routes["/api/v2/erp/accounting/close/approve"] = erpSignedPost(a, "finance:approve", erpmodules.OpApproveClose)
	routes["/api/v2/erp/accounting/bank-reconcile"] = erpPost(a, "finance:edit", erpmodules.OpReconcileBank)
	routes["/api/v2/erp/accounting/fixed-assets"] = erpPost(a, "finance:create", erpmodules.OpRegisterAsset)
	routes["/api/v2/erp/accounting/depreciation"] = erpPost(a, "finance:create", erpmodules.OpPostDepreciation)
	routes["/api/v2/erp/supply/purchase-orders"] = erpSignedPost(a, "purchases:create", erpmodules.OpOrderBy)
	routes["/api/v2/erp/supply/goods-receipts"] = erpSignedPost(a, "inventory:create", erpmodules.OpReceiveBy)
	routes["/api/v2/erp/supply/fefo-allocate"] = erpSignedPost(a, "inventory:edit", erpmodules.OpAllocateBy)
	routes["/api/v2/erp/supply/recall"] = a.stockRecall(erpGet(a, "inventory:access", func(b *erpmodules.Book, r *http.Request, now time.Time) (erpmodules.RecallTrace, error) {
		return b.TraceLot(r.URL.Query().Get("lot"), now)
	}))
	routes["/api/v2/erp/supply/three-way-match"] = erpSignedPost(a, "finance:edit", erpmodules.OpBillBy)
	routes["/api/v2/erp/ops/cmms/work-orders"] = erpPost(a, "cmms:create", erpmodules.OpCreateWorkOrder)
	routes["/api/v2/erp/ops/helpdesk/tickets"] = erpPost(a, "tickets:create", erpmodules.OpCreateTicket)
	routes["/api/v2/erp/ops/helpdesk/tickets/resolve"] = erpPost(a, "tickets:edit", erpmodules.OpResolveTicket)
	routes["/api/v2/erp/ops/helpdesk/tickets/detail"] = erpGet(a, "tickets:access", func(b *erpmodules.Book, r *http.Request, _ time.Time) (erpmodules.Ticket, error) {
		return b.Ticket(r.URL.Query().Get("no"))
	})
	// The harness keeps the KB prefix but must not read ERP data.
	if rt != nil && rt.surfaceMode != "harness" {
		routes[kbManagePrefix+"from-ticket"] = http.HandlerFunc(a.kbFromTicket)
	}
	routes["/api/v2/erp/hr/payroll-2026/calculate"] = erpCalc(a, "payroll:access", erpmodules.CalculatePayroll)
	routes["/api/v2/erp/hr/payroll-2026/save"] = erpSignedPost(a, "payroll:approve", erpmodules.OpApprovePayroll)
	routes["/api/v2/erp/hr/leave"] = erpPost(a, "hr:create", erpmodules.OpRecordLeave)

	routes["/api/v2/erp/hr/payroll-2026/prepare"] = erpSignedPost(a, "payroll:create", erpmodules.OpPreparePayroll)
	routes["/api/v2/erp/accounting/payments/release"] = erpSignedPost(a, "finance:approve", erpmodules.OpReleasePayment)

	// Wire a compact per-domain summary into the AI Harness get_erp_suite_overview tool
	// so domain:"all" stays well under boundedToolJSON's size cap.
	if rt != nil {
		RegisterERPSuiteOverviewProvider(rt, func(ctx context.Context, actor erpwire.Actor, domain string) (map[string]any, bool, error) {
			now := time.Now()
			if rt.now != nil {
				now = rt.now()
			}
			ov, err := a.visibleOverview(ctx, actor, domain, true, now)
			// The tool falls back to its unscoped legacy summary when a provider
			// declines. A refusal here is an authoritative result.
			if err != nil {
				code := "overview_unavailable"
				if errors.Is(err, erpwire.ErrForbidden) {
					code = "forbidden"
				}
				return map[string]any{"error": code}, true, nil
			}
			return ov, true, nil
		})
	}
}

// stockRecall answers on PostgreSQL from the organisation's real stock lots only: erp_lot_trace returns a lot only
// on a product and warehouse the inventory directory shows the caller, and any other lot number, a demo book's
// sample lots included, is unknown (404). The in-memory dev server keeps the book's trace.
func (a *erpParityAPI) stockRecall(book http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		lot := strings.TrimSpace(r.URL.Query().Get("lot"))
		if lot == "" || r.Method != http.MethodGet || a.rt == nil || a.rt.appPool == nil || a.rt.erpStore == nil {
			book(w, r)
			return
		}
		actor, ok := a.authorize(w, r, http.MethodGet, "inventory:access")
		if !ok {
			return
		}
		var raw json.RawMessage
		err := a.rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) (err error) {
			raw, err = tx.ReadRPC(r.Context(), "erp_lot_trace", erpwire.Row{"p_org_id": actor.OrgID(), "p_lot_number": lot})
			return err
		})
		var lots []json.RawMessage
		switch {
		case errors.Is(err, erpwire.ErrForbidden):
		case err != nil:
			writeERPError(w, err)
			return
		case json.Unmarshal(raw, &lots) != nil:
			writeERPError(w, errors.New("erp_lot_trace: unreadable result"))
			return
		case len(lots) > 0:
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"source": "stock", "lot_number": lot, "lots": lots})
			return
		}
		writeERPError(w, erpmodules.ErrUnknownLot)
	}
}

// closeView tells the screen which close actions the caller's grants allow.
type closeView struct {
	erpmodules.CloseStatus
	CanSubmit  bool `json:"can_submit"`
	CanApprove bool `json:"can_approve"`
}

func groupCFO(actor erpwire.Actor) bool {
	return slices.Contains(actor.Access().Roles, "grp_cfo")
}

func (a *erpParityAPI) visibleOverview(ctx context.Context, actor erpwire.Actor, domain string, compact bool, now time.Time) (map[string]any, error) {
	if err := actor.Validate(now); err != nil {
		return nil, err
	}
	has := func(module string) bool { return actor.AuthorizeModule(module, "access", now) == nil }
	if !slices.ContainsFunc([]string{"finance", "inventory", "purchases", "cmms", "tickets", "projects", "manufacturing", "fleet", "hr", "payroll", "rosters", "credentialing", "subscriptions", "dms"}, has) {
		return nil, erpwire.ErrForbidden
	}
	ov, err := a.overview(ctx, actor.OrgID(), now, func(module, site, dept string) bool {
		return businessScope(actor, module+":access", site, dept, now) == nil
	})
	if err != nil {
		return nil, err
	}
	if a.rt.hospitalOn() {
		ov.Accounting.UseHospitalNames()
	}

	out := map[string]any{"demo": ov.Demo, "persistence": ov.Persistence, "as_of": ov.AsOf}
	domains := 0
	if compact && domain == "" {
		domain = "all"
	}
	if compact {
		out["domain"] = domain
	}
	// Each field group is emitted only for its own module, including aggregates.
	put := func(section string, values map[string]any) {
		if compact && section == "hr" {
			section = "hr_subscriptions"
		}
		if len(values) > 0 && (domain == "" || domain == "all" || domain == section) {
			out[section] = values
			domains++
		}
	}
	var reconciledBank int
	for _, b := range ov.Accounting.BankLines {
		if b.ReconciledOn != "" {
			reconciledBank++
		}
	}
	var expiringLots, expiredLots int
	for _, l := range ov.SupplyChain.Lots {
		switch l.ExpiryStatus {
		case "expiring":
			expiringLots++
		case "expired":
			expiredLots++
		}
	}
	{
		block := map[string]any{}
		if has("finance") {
			if compact {
				block["chart_of_accounts_count"] = len(ov.Accounting.ChartOfAccounts)
				block["lock_date"] = ov.Accounting.LockDate
				block["journal_count"] = ov.Accounting.JournalCount
				block["trial_balance_debit_satang"] = ov.Accounting.TrialBalance.TotalDebitSatang
				block["trial_balance_credit_satang"] = ov.Accounting.TrialBalance.TotalCreditSatang
				block["trial_balance_balanced"] = ov.Accounting.TrialBalance.Balanced
				block["bank_lines_count"] = len(ov.Accounting.BankLines)
				block["bank_lines_reconciled"] = reconciledBank
				block["fixed_assets_count"] = len(ov.Accounting.FixedAssets)
				block["invoices_count"] = len(ov.Accounting.Invoices)
				block["credit_notes_count"] = len(ov.Accounting.CreditNotes)
				block["vat_rate_bps"] = ov.Accounting.VATRateBps
			} else {
				block["chart_of_accounts"] = ov.Accounting.ChartOfAccounts
				block["lock_date"] = ov.Accounting.LockDate
				block["journal_entries"] = ov.Accounting.JournalEntries
				block["journal_count"] = ov.Accounting.JournalCount
				block["trial_balance"] = ov.Accounting.TrialBalance
				block["bank_lines"] = ov.Accounting.BankLines
				block["bank_account"] = ov.Accounting.BankAccount
				block["fixed_assets"] = ov.Accounting.FixedAssets
				block["invoices"] = ov.Accounting.Invoices
				block["credit_notes"] = ov.Accounting.CreditNotes
				block["vat_rate_bps"] = ov.Accounting.VATRateBps
			}
		}
		put("accounting", block)
	}
	{
		block := map[string]any{}
		if has("inventory") {
			if compact {
				block["warehouses_count"] = len(ov.SupplyChain.Warehouses)
				block["items_count"] = len(ov.SupplyChain.Items)
				block["lots_count"] = len(ov.SupplyChain.Lots)
				block["fefo_expiring_lots"] = expiringLots
				block["fefo_expired_lots"] = expiredLots
				block["movement_count"] = ov.SupplyChain.MovementCount
				block["receipts_count"] = len(ov.SupplyChain.Receipts)
			} else {
				warehouses, err := a.warehouseChoices(ctx, actor, ov.SupplyChain.Warehouses)
				if err != nil {
					return nil, err
				}
				block["warehouses"] = warehouses
				block["items"] = ov.SupplyChain.Items
				// Commander ruling 2026-12-08 (#996): a stock-only reader sees no cost; cost needs finance or purchasing.
				if !has("finance") && !has("purchases") {
					items := make([]map[string]any, 0, len(ov.SupplyChain.Items))
					for _, it := range ov.SupplyChain.Items {
						items = append(items, map[string]any{"sku": it.SKU, "name": it.Name, "uom": it.UoM, "serial": it.Serial})
					}
					block["items"] = items
				}
				block["lots"] = ov.SupplyChain.Lots
				block["stock"] = ov.SupplyChain.Stock
				block["reservations"] = ov.SupplyChain.Reservations
				block["movements"] = ov.SupplyChain.Movements
				block["movement_count"] = ov.SupplyChain.MovementCount
				block["receipts"] = ov.SupplyChain.Receipts
			}
			// The organisation's own stock, from the inventory directory under the same stock rights.
			rows, real, err := a.rt.stockOnHand(ctx, actor)
			if err != nil {
				return nil, err
			}
			if real && compact {
				block["on_hand"] = stockSummary(rows)
			} else if real {
				block["on_hand"] = rows
			}
		}
		if has("purchases") {
			if compact {
				block["purchase_orders_count"] = len(ov.SupplyChain.PurchaseOrders)
				block["rfqs_count"] = len(ov.SupplyChain.RFQs)
				block["blanket_agreements_count"] = len(ov.SupplyChain.Blankets)
			} else {
				block["purchase_orders"] = ov.SupplyChain.PurchaseOrders
				block["rfqs"] = ov.SupplyChain.RFQs
				block["blanket_agreements"] = ov.SupplyChain.Blankets
			}
		}
		if has("finance") {
			if compact {
				block["vendor_bills_count"] = len(ov.SupplyChain.VendorBills)
				block["held_bills"] = ov.SupplyChain.HeldBills
				block["price_tolerance_bps"] = ov.SupplyChain.PriceToleranceBps
			} else {
				block["vendor_bills"] = ov.SupplyChain.VendorBills
				block["held_bills"] = ov.SupplyChain.HeldBills
				block["price_tolerance_bps"] = ov.SupplyChain.PriceToleranceBps
			}
		}
		put("supply_chain", block)
	}
	{
		block := map[string]any{}
		if has("cmms") {
			if compact {
				block["equipment_count"] = len(ov.Operations.Equipment)
				block["work_orders_count"] = len(ov.Operations.WorkOrders)
			} else {
				block["equipment"] = ov.Operations.Equipment
				block["work_orders"] = ov.Operations.WorkOrders
			}
		}
		if has("tickets") {
			if compact {
				block["sla_policies_count"] = len(ov.Operations.SLAPolicies)
				block["tickets_count"] = len(ov.Operations.Tickets)
				block["escalated_tickets"] = ov.Operations.EscalatedTickets
			} else {
				block["sla_policies"] = ov.Operations.SLAPolicies
				block["tickets"] = ov.Operations.Tickets
				block["escalated_tickets"] = ov.Operations.EscalatedTickets
			}
		}
		if has("projects") {
			if compact {
				block["projects_count"] = len(ov.Operations.Projects)
			} else {
				block["projects"] = ov.Operations.Projects
			}
		}
		if has("manufacturing") {
			if compact {
				block["boms_count"] = len(ov.Operations.BOMs)
				block["manufacturing_orders_count"] = len(ov.Operations.ManufacturingOrders)
			} else {
				block["boms"] = ov.Operations.BOMs
				block["manufacturing_orders"] = ov.Operations.ManufacturingOrders
			}
		}
		if has("fleet") {
			if compact {
				block["vehicles_count"] = len(ov.Operations.Vehicles)
				block["trips_count"] = len(ov.Operations.Trips)
			} else {
				block["vehicles"] = ov.Operations.Vehicles
				block["trips"] = ov.Operations.Trips
			}
		}
		// The group CFO's reporting grant covers operational counts.
		if groupCFO(actor) && has("reports") {
			block["work_orders_count"] = len(ov.Operations.WorkOrders)
			block["tickets_count"] = len(ov.Operations.Tickets)
		}
		put("operations", block)
	}
	{
		block := map[string]any{}
		if has("hr") {
			if compact {
				block["employees_count"] = len(ov.HR.Employees)
				block["leave_records_count"] = len(ov.HR.Leave)
				block["lpa_no_9_maternity_days"] = 120
				block["lpa_no_9_paternity_days"] = 15
				block["lpa_no_9_newborn_care_days"] = 15
			} else {
				block["employees"] = ov.HR.Employees
				block["leave_rules"] = ov.HR.LeaveRules
				block["leave"] = ov.HR.Leave
			}
		}
		if has("payroll") {
			if compact {
				block["payroll_period"] = ov.HR.Payroll.Period
				block["payroll_gross_satang"] = ov.HR.Payroll.GrossSatang
				block["payroll_net_satang"] = ov.HR.Payroll.NetPaySatang
				block["sso_2026_wage_ceiling_satang"] = int64(erpmodules.SSOWageCeilingSatang)
				block["sso_2026_max_contribution_satang"] = int64(erpmodules.SSOMaxContributionSatang)
			} else {
				block["payroll"] = ov.HR.Payroll
				block["saved_payroll"] = ov.HR.SavedPayroll
				block["ot_rates"] = ov.HR.OTRates
			}
		}
		if has("rosters") {
			if compact {
				block["roster_violations"] = len(ov.HR.Roster.Violations)
			} else {
				block["roster"] = ov.HR.Roster
			}
		}
		if has("credentialing") {
			if compact {
				block["credentials_count"] = len(ov.HR.Credentials)
			} else {
				block["credentials"] = ov.HR.Credentials
			}
		}
		if has("subscriptions") {
			if compact {
				block["subscriptions_active"] = ov.HR.Subscriptions.Active
				block["subscriptions_mrr_satang"] = ov.HR.Subscriptions.MRRSatang
				block["subscriptions_arr_satang"] = ov.HR.Subscriptions.ARRSatang
			} else {
				block["subscriptions"] = ov.HR.Subscriptions
			}
		}
		if has("dms") {
			if compact {
				block["controlled_documents_count"] = len(ov.HR.Documents)
			} else {
				block["documents"] = ov.HR.Documents
			}
		}
		put("hr", block)
	}
	if domains == 0 {
		return nil, erpwire.ErrForbidden
	}
	return out, nil
}

// authorize is the one gate every ERP route passes: method, a valid session,
// then the role. Anything else is refused before a body is read.
func (a *erpParityAPI) authorize(w http.ResponseWriter, r *http.Request, method string, permission string) (erpwire.Actor, bool) {
	return authorizeBusiness(w, r, a.rt, method, permission)
}

func authorizeBusiness(w http.ResponseWriter, r *http.Request, rt *daemonRuntime, method, permission string) (erpwire.Actor, bool) {
	if !rpcutil.RequireMethod(w, r, method) {
		return erpwire.Actor{}, false
	}
	if rt == nil || rt.now == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return erpwire.Actor{}, false
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now(), "")
	if ok {
		*r = *r.WithContext(ctx)
	}
	if ok && permission != "" {
		site, dept := r.URL.Query().Get("site_code"), r.URL.Query().Get("department_code")
		if err := businessScope(actor, permission, site, dept, rt.now()); err != nil {
			rpcutil.WriteError(w, err)
			return erpwire.Actor{}, false
		}
	}
	return actor, ok
}

// Site and department must be covered by the same grant as the action.
func businessScope(actor erpwire.Actor, key, site, dept string, now time.Time) error {
	for single := range strings.SplitSeq(key, "|") {
		module, action, _ := strings.Cut(single, ":")
		if site == "" && dept == "" {
			if actor.AuthorizeModule(module, action, now) == nil {
				return nil
			}
		} else if actor.AuthorizeScope(module, action, site, dept, now) == nil {
			return nil
		}
	}
	return erpwire.ErrForbidden
}

// book returns the caller's book: in memory, or with a database, the store
// that keeps it (nil book).
func (a *erpParityAPI) book(ctx context.Context, orgID string) (*erpmodules.Book, *erpmodules.PGStore, error) {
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
	if len(a.books)+len(a.stores) >= maxERPOrgs {
		return nil, nil, errERPOrgsFull
	}
	if a.rt.appPool != nil {
		// shortcut: a book's first load holds the daemon-wide lock; load outside it once many organisations share a daemon.
		s, err := erpmodules.OpenPGStore(ctx, a.rt.appPool, orgID, a.seedDemo, a.rt.now())
		if err != nil {
			return nil, nil, err
		}
		a.stores[orgID] = s
		return nil, s, nil
	}
	b := erpmodules.NewBook()
	if a.seedDemo {
		var err error
		if b, err = erpmodules.NewDemoBook(a.rt.now()); err != nil {
			return nil, nil, errERPSeedFailed
		}
	}
	a.books[orgID] = b
	return b, nil, nil
}

// overview reads the caller's book overview, which says where the book is kept.
func (a *erpParityAPI) overview(ctx context.Context, orgID string, now time.Time, allowed func(string, string, string) bool) (erpmodules.Overview, error) {
	b, s, err := a.book(ctx, orgID)
	switch {
	case err != nil:
		return erpmodules.Overview{}, err
	case s != nil:
		var ov erpmodules.Overview
		err = s.View(ctx, func(b *erpmodules.Book) error {
			var err error
			ov, err = b.ScopedSiteOverview(now, allowed)
			return err
		})
		ov.Persistence = "postgres"
		return ov, err
	}
	return b.ScopedSiteOverview(now, allowed)
}

// writeERPError reports a refusal with its stable code. The detail is one of
// erpmodules' fixed messages, which never quote request content; any other
// error is a bare 500.
func writeERPError(w http.ResponseWriter, err error) {
	if errors.Is(err, erpmodules.ErrSeparation) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	if errors.Is(err, erpwire.ErrForbidden) || errors.Is(err, erpwire.ErrUnauthenticated) {
		rpcutil.WriteError(w, err)
		return
	}
	var refusal *erpmodules.Error
	if !errors.As(err, &refusal) {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, erpmodules.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, erpmodules.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, erpmodules.ErrRejected):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, erpmodules.ErrFull):
		status = http.StatusInsufficientStorage
	}
	rpcutil.WriteJSON(w, status, map[string]string{"error": refusal.Code, "detail": refusal.Msg})
}

func writeERPResult(w http.ResponseWriter, res any, err error) {
	if err != nil {
		writeERPError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, res)
}

// erpGet serves a read of the caller's book behind the gate; a stored book is
// read with no write in flight.
func erpGet[Res any](a *erpParityAPI, permission string, fn func(*erpmodules.Book, *http.Request, time.Time) (Res, error)) http.HandlerFunc {
	return erpActorGet(a, permission, func(b *erpmodules.Book, _ erpwire.Actor, r *http.Request, now time.Time) (Res, error) {
		return fn(b, r, now)
	})
}
func erpActorGet[Res any](a *erpParityAPI, permission string, fn func(*erpmodules.Book, erpwire.Actor, *http.Request, time.Time) (Res, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := a.authorize(w, r, http.MethodGet, permission)
		if !ok {
			return
		}
		b, s, err := a.book(r.Context(), actor.OrgID())
		if err != nil {
			writeERPError(w, err)
			return
		}
		var res Res
		read := func(b *erpmodules.Book) (err error) {
			res, err = fn(b, actor, r, a.rt.now())
			if trace, ok := any(res).(erpmodules.RecallTrace); ok && err == nil {
				if err = b.AuthorizeOrder(trace.Lot.PONo, "inventory", "access", actor, a.rt.now()); err != nil {
					return err
				}
				for _, move := range trace.Movements {
					if err = businessScope(actor, permission, "", move.Department, a.rt.now()); err != nil {
						return err
					}
				}
			}
			return err
		}
		if s != nil {
			err = s.View(r.Context(), read)
		} else {
			err = read(b)
		}
		writeERPResult(w, res, err)
	}
}

// erpPost decodes one strict JSON body behind the gate (unknown fields,
// fractions and exponents in integer fields are refused) and runs op against
// the caller's book; a stored book keeps the write only once PostgreSQL has it.
func erpPost[Req, Res any](a *erpParityAPI, permission string, op erpmodules.Op[Req, Res]) http.HandlerFunc {
	return erpPostInput(a, permission, op, func(_ erpwire.Actor, req Req) Req { return req })
}

func erpSignedPost[Req, Res any](a *erpParityAPI, permission string, op erpmodules.Op[erpmodules.Signed[Req], Res]) http.HandlerFunc {
	return erpPostInput(a, permission, op, func(actor erpwire.Actor, req Req) erpmodules.Signed[Req] {
		event := erpmodules.Signed[Req]{UserID: actor.UserID(), Actor: actor, Input: req}
		if permission == "payroll:create" {
			event.SpecialistReviewRequired = slices.Contains(actor.Access().Roles, "payroll_specialist")
		}
		return event
	})
}

func erpPostInput[Req, Event, Res any](a *erpParityAPI, permission string, op erpmodules.Op[Event, Res], bind func(erpwire.Actor, Req) Event) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := a.authorize(w, r, http.MethodPost, permission)
		if !ok {
			return
		}
		var req Req
		if err := rpcutil.DecodeJSON(r, erpMaxBody, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if allocation, ok := any(req).(erpmodules.AllocationRequest); ok {
			if err := businessScope(actor, permission, "", allocation.Department, a.rt.now()); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}
		event := bind(actor, req)
		if a.rt.appPool != nil {
			switch signed := any(&event).(type) {
			case *erpmodules.Signed[erpmodules.RequisitionInput]:
				input := signed.Input
				var resolved *struct {
					erpmodules.Item
					Site       string `json:"site_code"`
					Department string `json:"department_code"`
				}
				err := a.rt.erpStore.Write(r.Context(), actor, func(tx erpwire.WriteTx) error {
					raw, e := tx.Command(r.Context(), "erp_requisition_item", erpwire.Row{"p_org_id": actor.OrgID(), "p_site": input.Site, "p_department": input.Department, "p_sku": input.SKU})
					if e != nil {
						return e
					}
					if len(raw) == 0 {
						return nil
					}
					return json.Unmarshal(raw, &resolved)
				})
				if err != nil {
					var dbErr *erpcore.DatabaseError
					if errors.As(err, &dbErr) && dbErr.BusinessMessage() != "" {
						msg := dbErr.BusinessMessage()
						rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "missing_placement", "message": msg, "detail": msg})
						return
					}
					rpcutil.WriteError(w, err)
					return
				}
				if resolved == nil {
					writeERPError(w, erpmodules.ErrUnknownItem)
					return
				}
				signed.Input.Site = resolved.Site
				signed.Input.Department = resolved.Department
				resolved.Item.UnitCostSatang = 0
				signed.CatalogItem = &resolved.Item
			case *erpmodules.Signed[erpmodules.GoodsReceipt]:
				if len(signed.Input.Lines) > 100 {
					writeERPError(w, erpmodules.ErrOrderLines)
					return
				}
				seen := map[string]bool{}
				for _, line := range signed.Input.Lines {
					if seen[line.Warehouse] {
						continue
					}
					seen[line.Warehouse] = true
					row, err := a.catalogRow(r.Context(), actor, "warehouses", "code", line.Warehouse, []string{"code", "name", "home_branch"})
					if err != nil {
						rpcutil.WriteError(w, err)
						return
					}
					if err := actor.AuthorizeScope("inventory", "create", stringValue(row["home_branch"]), "", a.rt.now()); err != nil {
						rpcutil.WriteError(w, err)
						return
					}
					signed.Locations = append(signed.Locations, erpmodules.Warehouse{Code: line.Warehouse, Name: stringValue(row["name"])})
				}
			}
		} else if signed, ok := any(&event).(*erpmodules.Signed[erpmodules.RequisitionInput]); ok {
			if actor.AuthorizeScope("requisitions", "create", signed.Input.Site, signed.Input.Department, a.rt.now()) != nil &&
				actor.AuthorizeOrgWide("requisitions", "create", "", a.rt.now()) == nil {
				const msg = "บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงานและแผนกสังกัด จึงยังส่งใบขอซื้อไม่ได้"
				rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "missing_placement", "message": msg, "detail": msg})
				return
			}
		}
		b, s, err := a.book(r.Context(), actor.OrgID())
		if err != nil {
			writeERPError(w, err)
			return
		}
		if journal, ok := any(req).(erpmodules.JournalRequest); ok {
			check := func(book *erpmodules.Book) error { return book.CheckManualJournal(journal) }
			if s != nil {
				err = s.View(r.Context(), check)
			} else {
				err = check(b)
			}
			if err != nil {
				writeERPError(w, err)
				return
			}
		}
		var staff []string
		switch input := any(req).(type) {
		case erpmodules.PayrollRequest:
			for _, line := range input.Lines {
				staff = append(staff, line.EmployeeRef)
			}
		case erpmodules.LeaveRequest:
			staff = []string{input.EmployeeID}
		}
		if len(staff) > 0 {
			check := func(book *erpmodules.Book) error {
				for _, id := range staff {
					dept, err := book.EmployeeDepartment(id)
					if err != nil {
						return err
					}
					if err := businessScope(actor, permission, "", dept, a.rt.now()); err != nil {
						return err
					}
				}
				return nil
			}
			if s != nil {
				err = s.View(r.Context(), check)
			} else {
				err = check(b)
			}
			if err != nil {
				writeERPError(w, err)
				return
			}
		}
		var res Res
		if s != nil {
			res, err = erpmodules.Apply(r.Context(), s, op, event, a.rt.now())
		} else {
			res, err = op.Run(b, event, a.rt.now())
		}
		// Book operations commit outside erpwire.Store.Write.
		if err == nil {
			a.rt.erpSummaries.invalidate(actor.OrgID())
		}
		writeERPResult(w, res, err)
	}
}

// erpCalc serves a calculator behind the gate; it reads no book.
func erpCalc[Req, Res any](a *erpParityAPI, permission string, fn func(Req) (Res, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.authorize(w, r, http.MethodPost, permission); !ok {
			return
		}
		var req Req
		if err := rpcutil.DecodeJSON(r, erpMaxBody, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		res, err := fn(req)
		writeERPResult(w, res, err)
	}
}

// The native store revalidates membership and runs each named command as the caller.
func businessCommand(w http.ResponseWriter, r *http.Request, rt *daemonRuntime, actor erpwire.Actor, name string, args erpwire.Row) {
	if rt.memERP != nil {
		rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "native_database_required"})
		return
	}
	if rt.erpStore == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	args["p_org_id"] = actor.OrgID()
	var result json.RawMessage
	execute := func() error {
		return rt.erpStore.Write(r.Context(), actor, func(tx erpwire.WriteTx) error {
			var err error
			result, err = tx.Command(r.Context(), name, args)
			return err
		})
	}
	err := execute()
	// Another transaction may commit the same conversion after our snapshot.
	if (name == "erp_convert_sale" || name == "erp_ar_invoice_from_quote") && errors.Is(err, erpcore.ErrConflict) {
		err = execute()
	}
	if err != nil && name == "erp_ess_submit" && args["p_kind"] == "leave" {
		if writeESSLeaveRefusal(w, r, rt, actor, args, err) {
			return
		}
	}
	var dbErr *erpcore.DatabaseError
	switch {
	case err == nil:
		if name == "decide_quote_discount" {
			result = json.RawMessage(`{"status":"approved"}`)
		}
		rpcutil.WriteJSON(w, http.StatusOK, result)
	case errors.As(err, &dbErr) && dbErr.ConstraintName() == "erp_credit_hold":
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "credit_hold"})
	case errors.As(err, &dbErr) && dbErr.SQLState() == "OBE01",
		name == "erp_ess_submit" && args["p_kind"] == "expense" && rpcutil.SerializationFailure(err):
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "expense_review_required"})
	case errors.As(err, &dbErr) && dbErr.SQLState() == "OBE02":
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "expense_receipt_exists"})
	case errors.As(err, &dbErr) && dbErr.SQLState() == "OBL01": // erp_ess_submit: no leave allowance for the year
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "employee_record_not_linked",
			"message": "ยังยื่นลาไม่ได้ เพราะบัญชีของคุณยังไม่ได้ผูกกับข้อมูลพนักงาน กรุณาติดต่อฝ่ายบุคคลให้ผูกข้อมูลพนักงาน วันลา และผู้อนุมัติให้ก่อน"})
	case errors.As(err, &dbErr) && dbErr.SQLState() == "OBL03":
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "leave_allowance_not_set",
			"message": "ยังยื่นลาไม่ได้ เพราะยังไม่ได้ตั้งวันลาและผู้อนุมัติของคุณสำหรับปีนี้ กรุณาติดต่อฝ่ายบุคคล"})
	case errors.As(err, &dbErr) && dbErr.SQLState() == "OBL02":
		action := "ส่งเบิกค่าใช้จ่าย"
		switch args["p_kind"] {
		case "leave":
			action = "ยื่นลา"
		case "ot":
			action = "ส่งคำขอโอที"
		}
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "approver_not_assigned",
			"message": "ยัง" + action + "ไม่ได้ เพราะยังไม่มีผู้อนุมัติของคุณสำหรับปีนี้ กรุณาติดต่อฝ่ายบุคคลให้กำหนดผู้อนุมัติให้ก่อน"})
	case errors.Is(err, erpcore.ErrInvalidInput), errors.As(err, &dbErr) && dbErr.SQLState() == "P0001":
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "request_rejected"})
	case errors.Is(err, erpcore.ErrConflict):
		rpcutil.WriteJSON(w, 409, map[string]string{"error": "record_conflict"})
	case errors.As(err, &dbErr) && refusedByDatabase(dbErr):
		rpcutil.WriteJSON(w, 500, map[string]string{"error": "not_saved", "message": "ส่งไม่สำเร็จ ยังไม่มีการบันทึก ลองอีกครั้งหรือแจ้งผู้ดูแลระบบ"})
	default:
		rpcutil.WriteError(w, err)
	}
}

// refusedByDatabase: PostgreSQL answered with an error this command has no name for, so it rolled back and nothing was
// saved. A lost connection (08, 57) is not an answer, and the named refusals are written by rpcutil.WriteError.
func refusedByDatabase(err *erpcore.DatabaseError) bool {
	state := err.SQLState()
	return len(state) == 5 && state[:2] != "08" && state[:2] != "57" && err.Unwrap() == nil && err.BusinessMessage() == ""
}

var essLeaveBusinessMessages = map[string]string{
	"Ask an administrator to set your annual leave allowance": "ยังยื่นลาไม่ได้ เพราะยังไม่ได้ตั้งวันลาและผู้อนุมัติของคุณสำหรับปีนี้ กรุณาติดต่อฝ่ายบุคคล",
	"Leave dates overlap another request":                     "ยังยื่นลาไม่ได้ วันที่ที่เลือกซ้ำซ้อนกับคำขอลาที่มีอยู่แล้ว",
	"Choose at least one working date":                        "ยังยื่นลาไม่ได้ ช่วงวันที่เลือกไม่มีวันทำงาน กรุณาเลือกวันทำงานอย่างน้อย 1 วัน",
	"Leave dates are outside the employment period":           "ยังยื่นลาไม่ได้ วันที่ขอลาอยู่นอกช่วงเวลาการทำงานของคุณ",
	"Leave type unavailable":                                  "ยังยื่นลาไม่ได้ ประเภทการลานี้ยังไม่เปิดใช้งาน กรุณาติดต่อฝ่ายบุคคล",
	"Invalid leave request":                                   "ยังยื่นลาไม่ได้ ข้อมูลคำขอลาไม่ถูกต้อง กรุณาตรวจสอบวันที่และจำนวนวันลา (ห้ามยื่นลาข้ามปีปฏิทิน)",
	"Leave request retry conflict":                            "ยังยื่นลาไม่ได้ คำขอลานี้ซ้ำกับคำขอเดิมที่ส่งไปแล้ว กรุณารีเฟรชแล้วลองใหม่",
}

func writeESSLeaveRefusal(w http.ResponseWriter, r *http.Request, rt *daemonRuntime, actor erpwire.Actor, args erpwire.Row, err error) bool {
	var dbErr interface {
		SQLState() string
		BusinessMessage() string
	}
	hasDBErr := errors.As(err, &dbErr)
	if hasDBErr {
		switch dbErr.SQLState() {
		case "OBL01":
			rpcutil.WriteJSON(w, 422, map[string]string{
				"error":   "employee_record_not_linked",
				"message": "ยังยื่นลาไม่ได้ เพราะบัญชีของคุณยังไม่ได้ผูกกับข้อมูลพนักงาน กรุณาติดต่อฝ่ายบุคคลให้ผูกข้อมูลพนักงาน วันลา และผู้อนุมัติให้ก่อน",
			})
			return true
		case "OBL03":
			rpcutil.WriteJSON(w, 422, map[string]string{
				"error":   "leave_allowance_not_set",
				"message": essLeaveBusinessMessages["Ask an administrator to set your annual leave allowance"],
			})
			return true
		}
	}
	if errors.Is(err, erpcore.ErrConflict) {
		rpcutil.WriteJSON(w, 409, map[string]string{
			"error":   "record_conflict",
			"message": "ยังยื่นลาไม่ได้ ข้อมูลคำขอลาขัดแย้งกับรายการล่าสุด กรุณารีเฟรชแล้วลองใหม่",
		})
		return true
	}

	dateStr, _ := args["p_date"].(string)
	if hasDBErr && dbErr.SQLState() == "P0001" {
		if dbErr.BusinessMessage() == "No leave quota remaining" {
			var leaveYear int
			if parsed, parseErr := time.Parse("2006-01-02", strings.TrimSpace(dateStr)); parseErr == nil {
				leaveYear = parsed.Year()
			}
			leaveType, remaining, found := readESSLeaveBalance(r.Context(), rt.erpStore, actor, leaveYear, args["p_leave_type"])
			rpcutil.WriteJSON(w, 422, map[string]string{
				"error":   "request_rejected",
				"message": formatESSLeaveQuotaExceeded(leaveType, remaining, found),
			})
			return true
		}
		if thaiMsg, ok := essLeaveBusinessMessages[dbErr.BusinessMessage()]; ok {
			rpcutil.WriteJSON(w, 422, map[string]string{"error": "request_rejected", "message": thaiMsg})
			return true
		}
	}

	if !errors.Is(err, erpcore.ErrInvalidInput) && (!hasDBErr || dbErr.SQLState() != "P0001") {
		return false
	}

	trimmedDate := strings.TrimSpace(dateStr)
	msg := "ยังยื่นลาไม่ได้ ระบบปฏิเสธคำขอลานี้ กรุณาตรวจสอบข้อมูลหรือติดต่อฝ่ายบุคคล"
	if errors.Is(err, erpcore.ErrInvalidInput) {
		days, _ := args["p_days"].(int)
		minutes, _ := args["p_minutes"].(int)
		amount, _ := args["p_amount"].(int64)
		_, dateErr := time.Parse("2006-01-02", trimmedDate)
		switch {
		case trimmedDate == "":
			msg = "ยังยื่นลาไม่ได้ กรุณาระบุวันที่เริ่มลา"
		case (hasDBErr && (dbErr.SQLState() == "22007" || dbErr.SQLState() == "22008")) || dateErr != nil:
			msg = "ยังยื่นลาไม่ได้ วันที่เริ่มลาไม่ถูกต้อง กรุณาระบุวันที่ในรูปแบบ ปี-เดือน-วัน (เช่น 2026-08-10)"
		case days < 1 || days > 366:
			msg = "ยังยื่นลาไม่ได้ จำนวนวันลาต้องอยู่ระหว่าง 1 ถึง 366 วัน"
		case minutes != 0 || amount != 0 || args["p_receipt"] != nil:
			msg = "ยังยื่นลาไม่ได้ คำขอลางานต้องไม่ระบุนาทีโอที จำนวนเงิน หรือไฟล์ใบเสร็จ"
		default:
			msg = "ยังยื่นลาไม่ได้ ข้อมูลคำขอลาไม่ถูกต้อง กรุณาตรวจสอบวันที่และจำนวนวันลา"
		}
	}
	rpcutil.WriteJSON(w, 422, map[string]string{"error": "request_rejected", "message": msg})
	return true
}

// readESSLeaveBalance reads the days left that a refused request was counted against: those of its own kind of leave
// (kind is its id, or nil), or else the year's first balance, which is annual leave.
func readESSLeaveBalance(ctx context.Context, store erpwire.Store, actor erpwire.Actor, year int, kind any) (string, float64, bool) {
	if store == nil {
		return "", 0, false
	}
	var stmtAny any
	err := store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		sel, e := tx.Select(ctx, erpwire.Select{
			Table:   "erp_employee_statement",
			Columns: []string{"statement"},
			Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
			Limit:   1,
		})
		if e != nil || len(sel.Rows) != 1 {
			return e
		}
		stmtAny = sel.Rows[0]["statement"]
		return nil
	})
	if err != nil || stmtAny == nil {
		return "", 0, false
	}
	var raw []byte
	switch v := stmtAny.(type) {
	case json.RawMessage:
		raw = v
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		b, mErr := json.Marshal(v)
		if mErr != nil {
			return "", 0, false
		}
		raw = b
	}
	var parsed struct {
		LeaveBalances []struct {
			Year          int     `json:"year"`
			LeaveType     string  `json:"leave_type"`
			RemainingDays float64 `json:"remaining_days"`
		} `json:"leave_balances"`
		LeaveTypes []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			OwnDays bool   `json:"own_days"`
		} `json:"leave_types"`
	}
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.LeaveBalances) == 0 {
		return "", 0, false
	}
	own := ""
	for _, t := range parsed.LeaveTypes {
		if t.OwnDays && kind == t.ID {
			own = t.Name
		}
	}
	for _, b := range parsed.LeaveBalances {
		if (year == 0 || b.Year == year) && (own == "" || b.LeaveType == own) {
			return b.LeaveType, b.RemainingDays, true
		}
	}
	return "", 0, false
}

func thaiLeaveTypeLabel(raw string) string {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "", "annual", "annual leave":
		return "ลาพักร้อน"
	case "sick", "sick leave":
		return "ลาป่วย"
	case "personal", "personal leave":
		return "ลากิจ"
	case "maternity", "maternity leave":
		return "ลาคลอดบุตร"
	case "ordination", "ordination leave":
		return "ลาอุปสมบท"
	default:
		return trimmed
	}
}

func formatESSLeaveQuotaExceeded(leaveType string, remaining float64, found bool) string {
	if !found {
		return "ยังยื่นลาไม่ได้ วันลาคงเหลือไม่เพียงพอ"
	}
	if remaining < 0 {
		remaining = 0
	}
	return "ยังยื่นลาไม่ได้ " + thaiLeaveTypeLabel(leaveType) + " คงเหลือ " + strconv.FormatFloat(remaining, 'f', -1, 64) + " วัน ไม่พอสำหรับจำนวนวันที่ขอ"
}

// A missing or invisible row is never proof that a sale can be issued.
func (a *erpParityAPI) saleDocument(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, http.MethodGet, "")
	if !ok {
		return
	}
	params := r.URL.Query()
	kind, ids := params.Get("kind"), params["id"]
	// There is no permission to enumerate the conversion ledger.
	if kind == "" && len(ids) == 0 {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	if !a.rt.hospitalOn() && kind == "longstay" {
		hospitalOff(w, r)
		return
	}
	module := map[string]string{"quote": "quotes", "deal": "deals", "invoice": "finance", "longstay": "longstay", "handoff": "finance"}[kind]
	if module == "" || len(ids) == 0 || len(ids) > 50 || (len(ids) > 1 && (kind == "invoice" || kind == "longstay")) {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		if len(id) != 36 || uuid.Validate(id) != nil || requested[strings.ToLower(id)] {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		requested[strings.ToLower(id)] = true
	}
	if actor.AuthorizeModule(module, "access", a.rt.now()) != nil ||
		(kind == "handoff" && (!isARRecipient(actor) || actor.AuthorizeModule("finance", "create", a.rt.now()) != nil)) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	if a.rt.erpStore == nil || a.rt.memERP != nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	match := erpwire.Predicate{Column: "id", Op: erpwire.Equal, Value: ids[0]}
	if len(ids) > 1 {
		match.Op, match.Value = erpwire.In, ids
	}
	var docs []erpwire.Row
	err := a.rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) error {
		page, err := tx.Select(r.Context(), erpwire.Select{
			Table: "erp_sale_documents", Columns: []string{"kind", "id", "number", "status", "invoice", "longstay", "source", "related_invoices"},
			Where: []erpwire.Predicate{{Column: "kind", Op: erpwire.Equal, Value: kind}, match}, Limit: len(ids),
		})
		if err != nil {
			return err
		}
		if page.HasMore || (len(ids) == 1 && len(page.Rows) != 1) {
			return erpwire.ErrNotFound
		}
		for _, doc := range page.Rows {
			id, _ := doc["id"].(string)
			if doc["kind"] != kind || !requested[strings.ToLower(id)] {
				return erpwire.ErrNotFound
			}
			delete(requested, strings.ToLower(id))
		}
		docs = page.Rows
		if docs == nil {
			docs = []erpwire.Row{}
		}
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if len(ids) == 1 {
		rpcutil.WriteJSON(w, http.StatusOK, docs[0])
		return
	}
	// Invisible rows are omitted, never synthesized as unissued.
	rpcutil.WriteJSON(w, http.StatusOK, erpwire.Row{"items": docs})
}

func (a *erpParityAPI) convertSale(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		a.saleDocument(w, r)
		return
	}
	perm := "finance:create"
	if a.rt.hospitalOn() {
		perm = "finance:create|longstay:create"
	}
	actor, ok := a.authorize(w, r, http.MethodPost, perm)
	if !ok {
		return
	}
	var in struct {
		SourceType string `json:"source_type"`
		SourceID   string `json:"source_id"`
		Target     string `json:"target"`
	}
	if err := rpcutil.DecodeJSON(r, 4096, &in); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	module := "finance"
	if in.Target == "longstay" {
		if !a.rt.hospitalOn() {
			hospitalOff(w, r)
			return
		}
		module = "longstay"
	} else if in.Target != "invoice" {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if in.SourceType != "quote" && in.SourceType != "deal" || in.SourceID == "" {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if err := actor.AuthorizeModule(module, "create", a.rt.now()); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if in.SourceType == "quote" && in.Target == "invoice" && isARRecipient(actor) && actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
		businessCommand(w, r, a.rt, actor, "erp_ar_invoice_from_quote", erpwire.Row{"p_quote_id": in.SourceID})
		return
	}
	if err := actor.AuthorizeModule(in.SourceType+"s", "access", a.rt.now()); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	businessCommand(w, r, a.rt, actor, "erp_convert_sale", erpwire.Row{"p_source_type": in.SourceType, "p_source_id": in.SourceID, "p_target": in.Target})
}

func (a *erpParityAPI) approveQuoteDiscount(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, http.MethodPost, "quotes:approve")
	if !ok {
		return
	}
	var input struct {
		SourceID string `json:"source_id"`
		Note     string `json:"note"`
	}
	if err := rpcutil.DecodeJSON(r, 4096, &input); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if input.SourceID == "" {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	businessCommand(w, r, a.rt, actor, "decide_quote_discount", erpwire.Row{"p_quote_id": input.SourceID, "p_decision": "approve", "p_note": input.Note})
}

func isARRecipient(actor erpwire.Actor) bool {
	return slices.Contains(actor.Access().Roles, "ar_claims_acct")
}

func (a *erpParityAPI) acceptedARQuotes(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, http.MethodGet, "finance:create")
	if !ok {
		return
	}
	if !isARRecipient(actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || n < 0 {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		offset = int(n)
	}
	if a.rt.erpStore == nil || a.rt.memERP != nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	var page erpwire.Selection
	err := a.rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) error {
		var err error
		page, err = tx.Select(r.Context(), erpwire.Select{Table: "erp_ar_accepted_quote_queue", Columns: []string{"id", "number", "site_code", "total_satang"}, Order: []erpwire.Order{{Column: "number"}, {Column: "id"}}, Limit: 50, Offset: offset})
		return err
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if page.Rows == nil {
		page.Rows = []erpwire.Row{}
	}
	rpcutil.WriteJSON(w, 200, map[string]any{"items": page.Rows, "has_more": page.HasMore})
}

// selfService authorizes an own-record ESS route. Owner 2026-12-08: an internal auditor holds no leave or expense key
// but files and reads their own leave and expense here; erp_ess_submit and erp_ess_me check the same in SQL.
func (a *erpParityAPI) selfService(w http.ResponseWriter, r *http.Request, method, permission string) (erpwire.Actor, bool) {
	actor, ok := a.authorize(w, r, method, "")
	if !ok || actor.Auditor() {
		return actor, ok
	}
	if err := businessScope(actor, permission, r.URL.Query().Get("site_code"), r.URL.Query().Get("department_code"), a.rt.now()); err != nil {
		rpcutil.WriteError(w, err)
		return erpwire.Actor{}, false
	}
	return actor, true
}

func (a *erpParityAPI) employeeStatement(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.selfService(w, r, http.MethodGet, "leave:access")
	if !ok {
		return
	}
	// The authenticated session is the only employee selector for this route.
	if len(r.URL.Query()) > 0 {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	if a.rt.erpStore == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	if a.rt.memERP != nil {
		rpcutil.WriteJSON(w, 200, map[string]any{"payslips": []any{}, "leave_balances": []any{}, "requests": []any{}})
		return
	}
	var statement any
	err := a.rt.erpStore.Read(r.Context(), actor, func(tx erpwire.ReadTx) error {
		sel, e := tx.Select(r.Context(), erpwire.Select{Table: "erp_employee_statement", Columns: []string{"statement"}, Limit: 1})
		if e != nil {
			return e
		}
		if len(sel.Rows) != 1 {
			return erpwire.ErrForbidden
		}
		statement = sel.Rows[0]["statement"]
		return nil
	})
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, 200, statement)
}

func (a *erpParityAPI) employeeRequest(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.selfService(w, r, http.MethodPost, "expenses:create|leave:create")
	if !ok {
		return
	}
	var in struct {
		Kind    string                      `json:"kind"`
		Date    string                      `json:"date"`
		Days    int                         `json:"days"`
		Minutes int                         `json:"minutes"`
		Amount  int64                       `json:"amount_satang"`
		Receipt *string                     `json:"receipt_ref"`
		Expense *finance.SelfServiceExpense `json:"expense"`
		Type    *string                     `json:"leave_type_id"`
		HalfDay bool                        `json:"half_day"`
	}
	if err := rpcutil.DecodeJSON(r, 4096, &in); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	module := "leave"
	switch in.Kind {
	case "expense":
		module = "expenses"
	case "leave", "ot":
	default:
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if (in.Type != nil || in.HalfDay) && in.Kind != "leave" || in.Type != nil && uuid.Validate(*in.Type) != nil {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	// An auditor files only their own leave and expense, never overtime.
	err := erpwire.ErrForbidden
	if !actor.Auditor() {
		err = actor.AuthorizeModule(module, "create", a.rt.now())
	} else if in.Kind != "ot" {
		err = nil
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if actor.Auditor() {
		r = r.WithContext(erpwire.WithOwnRecordWrite(r.Context()))
	}
	var receipt any
	if in.Receipt != nil {
		receipt = *in.Receipt
	}
	args := erpwire.Row{"p_kind": in.Kind, "p_date": in.Date, "p_days": in.Days, "p_minutes": in.Minutes, "p_amount": in.Amount, "p_receipt": receipt}
	if in.Expense != nil {
		if in.Kind != "expense" {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		details, err := in.Expense.Payload(actor.Auditor(), in.Receipt != nil)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		args["p_expense"] = details
	}
	if in.Type != nil {
		args["p_leave_type"] = *in.Type
	}
	if in.HalfDay {
		args["p_half_day"] = true
	}
	businessCommand(w, r, a.rt, actor, "erp_ess_submit", args)
}

// employeeDecision approves, refuses (with a reason) or cancels one waiting leave or overtime request. hr_transition_leave
// and hr_transition_request let only the assigned approver decide and only the employee cancel.
//
// POST /api/v2/erp/ess/decisions {"kind":"leave"|"ot","id":"…","status":"approved"|"rejected"|"cancelled","note":"…"}
func (a *erpParityAPI) employeeDecision(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.selfService(w, r, http.MethodPost, "leave:access")
	if !ok {
		return
	}
	var in struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := rpcutil.DecodeJSON(r, 16*1024, &in); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	note := strings.TrimSpace(in.Note)
	if in.Kind != "leave" && in.Kind != "ot" || uuid.Validate(in.ID) != nil || !slices.Contains([]string{"approved", "rejected", "cancelled"}, in.Status) ||
		in.Status == "rejected" && note == "" || utf8.RuneCountInString(note) > 1000 {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if in.Status != "cancelled" {
		if err := actor.AuthorizeModule("leave", "approve", a.rt.now()); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	}
	if a.rt.memERP != nil {
		rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "native_database_required"})
		return
	}
	if a.rt.erpStore == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	name, args := "hr_transition_leave", erpwire.Row{"p_org_id": actor.OrgID(), "p_id": in.ID, "p_status": in.Status, "p_note": note}
	if in.Kind == "ot" {
		name, args["p_kind"] = "hr_transition_request", "overtime"
	}
	err := rpcutil.WriteRetry(r.Context(), a.rt.erpStore, actor, func(tx erpwire.WriteTx) error {
		_, err := tx.Command(r.Context(), name, args)
		return err
	})
	var db interface{ BusinessMessage() string }
	if errors.As(err, &db) && db.BusinessMessage() != "" {
		// Decided, cancelled or handed to someone else meanwhile: the page reads the list again.
		err = &rpcutil.Refusal{Status: http.StatusConflict, Code: "request_changed"}
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]string{"id": in.ID, "status": in.Status})
}

// warehouseChoices adds the organisation's active warehouses to the book's list. The book learns a warehouse only from
// a receipt, so without these the first goods receipt had nothing to choose.
func (a *erpParityAPI) warehouseChoices(ctx context.Context, actor erpwire.Actor, listed []erpmodules.Warehouse) ([]erpmodules.Warehouse, error) {
	if a.rt.appPool == nil {
		return listed, nil
	}
	store := a.rt.erpStore
	if compat, ok := store.(*pgCompatStore); ok {
		store = compat.inner
	}
	out := slices.Clone(listed)
	err := store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		// shortcut: the first 200 warehouses; page once an organisation has more.
		active := []erpwire.Predicate{{Column: "active", Op: erpwire.Equal, Value: true}}
		v, err := tx.Select(ctx, rpcutil.OrgSelect("warehouses", []string{"code", "name"}, actor, active, nil, 200, 0, false))
		for _, row := range v.Rows {
			code := stringValue(row["code"])
			if !slices.ContainsFunc(out, func(w erpmodules.Warehouse) bool { return w.Code == code }) {
				out = append(out, erpmodules.Warehouse{Code: code, Name: stringValue(row["name"])})
			}
		}
		return err
	})
	return out, err
}

func (a *erpParityAPI) catalogRow(ctx context.Context, actor erpwire.Actor, table, key, ref string, cols []string) (erpwire.Row, error) {
	var row erpwire.Row
	store := a.rt.erpStore
	if compat, ok := store.(*pgCompatStore); ok {
		store = compat.inner
	}
	err := store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		v, err := tx.Select(ctx, erpwire.Select{Table: table, Columns: cols, Where: []erpwire.Predicate{{Column: key, Op: erpwire.Equal, Value: ref}, {Column: "active", Op: erpwire.Equal, Value: true}}, Limit: 1})
		if err != nil {
			return err
		}
		if len(v.Rows) != 1 {
			return erpwire.ErrNotFound
		}
		row = v.Rows[0]
		return nil
	})
	return row, err
}
