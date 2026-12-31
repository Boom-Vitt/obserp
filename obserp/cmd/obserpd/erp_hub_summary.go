package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// hubRequisitionRow extends erpmodules.Requisition with optional title/source for SQL-bridged PRs.
type hubRequisitionRow struct {
	erpmodules.Requisition
	Title  string `json:"title,omitempty"`
	Source string `json:"source,omitempty"`
}

// bridgeSQLRequisitions unifies public.purchase_requisitions into GET /api/v2/erp/procurement/requisitions
// so seeded/SQL PRs appear alongside erpmodules PRs with zero cross-user leakage:
// org-wide requisitions:access readers see all org PRs; scoped or plain staff see only their own rows.
func (a *erpParityAPI) bridgeSQLRequisitions(r *http.Request, actor erpwire.Actor, now time.Time, bookRows []erpmodules.Requisition) []hubRequisitionRow {
	out := make([]hubRequisitionRow, 0, len(bookRows))
	seen := make(map[string]struct{}, len(bookRows))
	for _, row := range bookRows {
		seen[row.ID] = struct{}{}
		out = append(out, hubRequisitionRow{Requisition: row})
	}
	if a == nil || a.rt == nil || a.rt.appPool == nil {
		return out
	}
	if _, err := uuid.Parse(actor.OrgID()); err != nil {
		return out
	}
	if _, err := uuid.Parse(actor.UserID()); err != nil {
		return out
	}
	orgWide := actor.AuthorizeOrgWide("requisitions", "access", "", now) == nil
	_ = a.rt.withInboxAuthTx(r.Context(), r, actor, true, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT r.number,
			       r.title,
			       coalesce(r.budget_line, ''),
			       r.status,
			       coalesce(r.requested_by::text, ''),
			       coalesce(r.approved_by::text, ''),
			       extract(year from r.created_at)::int,
			       coalesce(sum(round(i.quantity * i.estimated_unit_cost_satang))::bigint, 0)
			  FROM public.purchase_requisitions r
			  LEFT JOIN public.purchase_requisition_items i
			         ON i.org_id = r.org_id AND i.requisition_id = r.id
			 WHERE r.org_id = $1::uuid
			   AND ($2::boolean OR r.requested_by = $3::uuid)
			 GROUP BY r.id
			 ORDER BY r.created_at DESC
			 LIMIT 200`, actor.OrgID(), orgWide, actor.UserID())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var number, title, budgetLine, status, maker, checker string
			var year int
			var total int64
			if err := rows.Scan(&number, &title, &budgetLine, &status, &maker, &checker, &year, &total); err != nil {
				return err
			}
			if _, dup := seen[number]; dup {
				continue
			}
			seen[number] = struct{}{}
			site := "00000"
			if budgetLine != "" {
				site = budgetLine
			}
			out = append(out, hubRequisitionRow{
				Requisition: erpmodules.Requisition{
					RequisitionInput: erpmodules.RequisitionInput{
						ID:         number,
						Site:       site,
						Department: title,
					},
					Year:       year,
					Total:      total,
					Status:     mapSQLRequisitionStatus(status),
					Maker:      maker,
					Checker:    checker,
					CanApprove: false,
				},
				Title:  title,
				Source: "sql",
			})
		}
		return rows.Err()
	})
	return out
}

func mapSQLRequisitionStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "draft":
		return "DRAFT"
	case "submitted":
		return "PENDING"
	case "approved":
		return "APPROVED"
	case "rejected":
		return "REJECTED"
	case "converted":
		return "ORDERED"
	default:
		return strings.ToUpper(strings.TrimSpace(status))
	}
}

// handleERPHubSummary serves GET /api/v2/erp/hub-summary: a compact (<2 KB) RBAC-scoped
// summary of every module count the caller is authorized to see.
// Hard RBAC zero-leakage invariant: unauthorized module keys are omitted completely (absent, never 0).
func (rt *daemonRuntime) handleERPHubSummary(nowFn func() time.Time) http.HandlerFunc {
	if nowFn == nil {
		nowFn = time.Now
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := authorizeBusiness(w, r, rt, http.MethodGet, "")
		if !ok {
			return
		}
		now := nowFn()
		harness := rt != nil && rt.surfaceMode == "harness"
		has := func(perm string) bool {
			return businessScope(actor, perm, "", "", now) == nil
		}
		isAdmin := actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin
		isPlatform := isAdmin || slices.Contains(actor.Access().Roles, "technology_ops")
		canHR := !harness && has("hr:edit|hr:approve")

		modules := map[string]any{}

		// 1. Single caller-RLS read transaction on PostgreSQL (or fixture ERP store fallback).
		if rt != nil && rt.appPool != nil {
			rt.populateHubSummaryPG(r, actor, now, harness, has, canHR, modules)
		} else if rt != nil && rt.erpStore != nil {
			rt.populateHubSummaryFixture(r.Context(), actor, now, harness, has, canHR, modules)
		}

		// 2. Single erpmodules snapshot (never leaks unauthorized sections or stock unit cost).
		if !harness && rt != nil && rt.erpParity != nil {
			rt.populateHubSummaryERPBook(r.Context(), actor, now, has, canHR, modules)
		}

		// 3. Dynamic ORM Studio model count (platform/admin only).
		if !harness && isPlatform && rt != nil && rt.dynamicORM != nil {
			if store, err := rt.dynamicORM.store(r.Context(), actor.OrgID()); err == nil {
				if models, err := store.ListModels(r.Context()); err == nil {
					modules["studio"] = map[string]any{"models": len(rt.shownModels(models))}
				}
			}
		}

		// Fail closed when the caller holds no summary-visible module (matches visibleOverview).
		if len(modules) == 0 {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}

		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"as_of":   now.UTC().Format(time.RFC3339),
			"modules": modules,
		})
	}
}

// hubQueryRow runs one read query inside a savepoint so a single missing table or RLS refusal
// never aborts the surrounding ReadOnly transaction.
func hubQueryRow(ctx context.Context, tx pgx.Tx, sp string, sql string, args []any, dest ...any) bool {
	if _, err := tx.Exec(ctx, "SAVEPOINT "+sp); err != nil {
		return false
	}
	err := tx.QueryRow(ctx, sql, args...).Scan(dest...)
	if err != nil {
		_, _ = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+sp)
		return false
	}
	_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT "+sp)
	return true
}

func (rt *daemonRuntime) populateHubSummaryPG(
	r *http.Request,
	actor erpwire.Actor,
	now time.Time,
	harness bool,
	has func(string) bool,
	canHR bool,
	modules map[string]any,
) {
	if _, err := uuid.Parse(actor.OrgID()); err != nil {
		return
	}
	if _, err := uuid.Parse(actor.UserID()); err != nil {
		return
	}
	ctx := r.Context()
	orgID := actor.OrgID()
	userID := actor.UserID()
	_ = rt.withInboxAuthTx(ctx, r, actor, true, func(tx pgx.Tx) error {
		if !harness && has("finance:access") {
			var total, unpaid, overdue int
			if hubQueryRow(ctx, tx, "sp_fin", `
				SELECT count(*)::int,
				       count(*) FILTER (WHERE status IN ('draft','sent','partial','partially_paid','overdue','unpaid'))::int,
				       count(*) FILTER (WHERE status = 'overdue' OR (status IN ('sent','partial','partially_paid','unpaid') AND due_date < CURRENT_DATE))::int
				  FROM public.invoices WHERE org_id = $1::uuid`, []any{orgID}, &total, &unpaid, &overdue) {
				modules["finance"] = map[string]any{"invoices": total, "unpaid": unpaid, "overdue": overdue}
			}
		}
		if !harness && has("expenses:access") {
			var total, pending int
			if hubQueryRow(ctx, tx, "sp_exp", `
				SELECT count(*)::int,
				       count(*) FILTER (WHERE status IN ('pending','submitted','draft'))::int
				  FROM public.expenses WHERE org_id = $1::uuid`, []any{orgID}, &total, &pending) {
				modules["expenses"] = map[string]any{"total": total, "pending": pending}
			}
		}
		if !harness && has("quotes:access") {
			var total, open int
			if hubQueryRow(ctx, tx, "sp_quo", `
				SELECT count(*)::int,
				       count(*) FILTER (WHERE status IN ('draft','sent'))::int
				  FROM public.quotes WHERE org_id = $1::uuid`, []any{orgID}, &total, &open) {
				modules["quotes"] = map[string]any{"total": total, "open": open}
			}
		}
		if !harness && has("purchases:access") {
			var total, open int
			if hubQueryRow(ctx, tx, "sp_po", `
				SELECT count(*)::int,
				       count(*) FILTER (WHERE status IN ('draft','sent','confirmed','ordered','partial'))::int
				  FROM public.purchase_orders WHERE org_id = $1::uuid`, []any{orgID}, &total, &open) {
				modules["purchases"] = map[string]any{"total": total, "open": open}
			}
		}
		if !harness && has("vendors:access") {
			var total int
			if hubQueryRow(ctx, tx, "sp_ven", `SELECT count(*)::int FROM public.vendors WHERE org_id = $1::uuid`, []any{orgID}, &total) {
				modules["vendors"] = map[string]any{"total": total}
			}
		}
		if !harness && has("requisitions:access") {
			orgWide := actor.AuthorizeOrgWide("requisitions", "access", "", now) == nil
			var total, pending int
			if hubQueryRow(ctx, tx, "sp_req", `
				SELECT count(*)::int,
				       count(*) FILTER (WHERE status = 'submitted')::int
				  FROM public.purchase_requisitions
				 WHERE org_id = $1::uuid AND ($2::boolean OR requested_by = $3::uuid)`,
				[]any{orgID, orgWide, userID}, &total, &pending) {
				modules["requisitions"] = map[string]any{"total": total, "pending": pending}
			}
		}
		if !harness && has("inventory:access") {
			// Counts only; never include unit_cost or valuation unless finance/purchases.
			inv := map[string]any{}
			var prods, whs, expLots, low int
			if hubQueryRow(ctx, tx, "sp_inv_p", `SELECT count(*)::int FROM public.products WHERE org_id = $1::uuid AND active`, []any{orgID}, &prods) {
				inv["products"] = prods
			}
			if hubQueryRow(ctx, tx, "sp_inv_w", `SELECT count(*)::int FROM public.warehouses WHERE org_id = $1::uuid`, []any{orgID}, &whs) {
				inv["warehouses"] = whs
			}
			if hubQueryRow(ctx, tx, "sp_inv_l", `
				SELECT count(*)::int FROM public.stock_lots
				 WHERE org_id = $1::uuid AND quantity > 0 AND expiry_date IS NOT NULL
				   AND expiry_date <= CURRENT_DATE + interval '60 days'`, []any{orgID}, &expLots) {
				inv["expiring_lots"] = expLots
			}
			if hubQueryRow(ctx, tx, "sp_inv_r", `
				SELECT count(*)::int FROM public.warehouse_reorder_rules r
				  LEFT JOIN public.stock_balances b
				         ON b.org_id = r.org_id AND b.product_id = r.product_id AND b.warehouse_id = r.warehouse_id
				 WHERE r.org_id = $1::uuid AND r.active AND r.reorder_min > 0 AND coalesce(b.quantity, 0) < r.reorder_min`, []any{orgID}, &low) {
				inv["low_stock"] = low
			}
			if len(inv) > 0 {
				modules["inventory"] = inv
			}
		}
		if !harness && has("products:access") {
			var total int
			if hubQueryRow(ctx, tx, "sp_prod", `SELECT count(*)::int FROM public.products WHERE org_id = $1::uuid AND active`, []any{orgID}, &total) {
				modules["products"] = map[string]any{"total": total}
			}
		}
		if !harness && has("clients:access") {
			var total int
			if hubQueryRow(ctx, tx, "sp_cli", `SELECT count(*)::int FROM public.clients WHERE org_id = $1::uuid`, []any{orgID}, &total) {
				modules["clients"] = map[string]any{"total": total}
			}
		}
		if !harness && has("deals:access") {
			var total, open int
			if hubQueryRow(ctx, tx, "sp_deal", `
				SELECT count(*)::int,
				       count(*) FILTER (WHERE stage NOT IN ('won','lost','closed_won','closed_lost'))::int
				  FROM public.deals WHERE org_id = $1::uuid`, []any{orgID}, &total, &open) {
				modules["deals"] = map[string]any{"total": total, "open": open}
			}
		}
		if !harness && has("crm_inbox:access") {
			var open int
			if hubQueryRow(ctx, tx, "sp_crm", `SELECT count(*)::int FROM public.inbox_threads WHERE org_id = $1::uuid AND status <> 'closed'`, []any{orgID}, &open) {
				modules["crm"] = map[string]any{"open": open}
			}
		}
		if !harness && has("telesale:access") {
			var calls int
			if hubQueryRow(ctx, tx, "sp_tele", `SELECT count(*)::int FROM public.telesale_calls WHERE org_id = $1::uuid`, []any{orgID}, &calls) {
				modules["telesale"] = map[string]any{"calls": calls}
			}
		}
		if !harness && ((rt.hospitalOn() && has("clinic:access")) || has("appointments:access")) {
			clinic := map[string]any{}
			if rt.hospitalOn() && has("clinic:access") {
				var rooms int
				if hubQueryRow(ctx, tx, "sp_cl_r", `SELECT count(*)::int FROM public.clinic_rooms WHERE org_id = $1::uuid AND active`, []any{orgID}, &rooms) {
					clinic["rooms"] = rooms
				}
			}
			var apptsToday int
			if hubQueryRow(ctx, tx, "sp_cl_a", `
				SELECT count(*)::int FROM public.clinic_appointments
				 WHERE org_id = $1::uuid AND status <> 'cancelled'
				   AND starts_at >= date_trunc('day', now() at time zone 'Asia/Bangkok') at time zone 'Asia/Bangkok'
				   AND starts_at < (date_trunc('day', now() at time zone 'Asia/Bangkok') + interval '1 day') at time zone 'Asia/Bangkok'`,
				[]any{orgID}, &apptsToday) {
				clinic["appointments_today"] = apptsToday
			}
			if len(clinic) > 0 {
				modules["clinic"] = clinic
			}
		}
		if !harness && rt.hospitalOn() && has("records:access") {
			// Clinical chart count strictly requires records:access AND care-team membership.
			var charts int
			if hubQueryRow(ctx, tx, "sp_chart", `
				SELECT count(*)::int FROM public.health_care_team
				 WHERE org_id = $1::uuid AND user_id = $2::uuid`, []any{orgID, userID}, &charts) && charts > 0 {
				modules["clinic_charts"] = map[string]any{"charts": charts}
			}
		}
		if canHR {
			hr := map[string]any{}
			var emps, leavePending int
			if hubQueryRow(ctx, tx, "sp_hr_e", `SELECT count(*)::int FROM public.erp_hr_employee_directory WHERE org_id = $1::uuid`, []any{orgID}, &emps) {
				hr["employees"] = emps
			}
			if hubQueryRow(ctx, tx, "sp_hr_l", `SELECT count(*)::int FROM public.hr_leave_requests WHERE org_id = $1::uuid AND status = 'pending'`, []any{orgID}, &leavePending) {
				hr["leave_pending"] = leavePending
			}
			if len(hr) > 0 {
				modules["hr"] = hr
			}
		}
		if !harness && has("payroll:access") {
			var runs int
			if hubQueryRow(ctx, tx, "sp_pay", `SELECT count(*)::int FROM public.payroll_runs WHERE org_id = $1::uuid`, []any{orgID}, &runs) {
				modules["payroll"] = map[string]any{"runs": runs}
			}
		}
		if has("drive:access") || (!harness && has("dms:access")) {
			drive := map[string]any{}
			if has("drive:access") {
				var files int
				if hubQueryRow(ctx, tx, "sp_drv", `SELECT count(*)::int FROM public.drive_files WHERE org_id = $1::uuid AND trashed_at IS NULL`, []any{orgID}, &files) {
					drive["files"] = files
				}
			}
			if !harness && has("dms:access") {
				var sops int
				if hubQueryRow(ctx, tx, "sp_dms", `SELECT count(distinct document_code)::int FROM public.dms_document_versions WHERE org_id = $1::uuid AND approved_by IS NOT NULL`, []any{orgID}, &sops) {
					drive["sops"] = sops
				}
			}
			if len(drive) > 0 {
				modules["drive"] = drive
			}
		}
		if !harness && (has("meetings:access") || has("calendar:access")) {
			var today, upcoming int
			if hubQueryRow(ctx, tx, "sp_mtg", `
				SELECT count(*) FILTER (WHERE scheduled_date = (now() at time zone 'Asia/Bangkok')::date AND status <> 'cancelled')::int,
				       count(*) FILTER (WHERE scheduled_date >= (now() at time zone 'Asia/Bangkok')::date AND status <> 'cancelled')::int
				  FROM public.video_meetings WHERE org_id = $1::uuid`, []any{orgID}, &today, &upcoming) {
				modules["meetings"] = map[string]any{"today": today, "upcoming": upcoming}
			}
		}
		if !harness && (has("assistant:access") || has("chat:access")) {
			// The personal list owns the status rules and the 200-row window.
			var pending int
			if hubQueryRow(ctx, tx, "sp_rem", `
				SELECT (SELECT count(*)::int FROM jsonb_array_elements(items) r WHERE r->>'status' = 'pending')
				  FROM public.my_reminders($1::uuid) AS m(items)
				 WHERE jsonb_typeof(items) = 'array'`, []any{orgID}, &pending) {
				modules["reminders"] = map[string]any{"pending": pending}
			}
		}
		if !harness && has("chat:access") {
			var channels int
			if hubQueryRow(ctx, tx, "sp_chat", `SELECT count(*)::int FROM public.chat_channel_members WHERE org_id = $1::uuid AND user_id = $2::uuid`, []any{orgID, userID}, &channels) {
				modules["chat"] = map[string]any{"channels": channels}
			}
		}
		if has("notes:access") {
			var total int
			if hubQueryRow(ctx, tx, "sp_note", `SELECT count(*)::int FROM public.knowledge_notes WHERE org_id = $1::uuid`, []any{orgID}, &total) {
				modules["notes"] = map[string]any{"total": total}
			}
		}
		if has("documents:access") || has("ocr:access") {
			var pending int
			if hubQueryRow(ctx, tx, "sp_ocr", `
				SELECT count(*)::int FROM public.agent_ocr_results r
				 WHERE r.org_id = $1::uuid AND r.user_id = $2::uuid
				   AND NOT EXISTS (
				     SELECT 1 FROM public.expenses e
				      WHERE e.org_id = r.org_id AND e.receipt_client_key = r.id::text
				   )`, []any{orgID, userID}, &pending) {
				modules["ocr"] = map[string]any{"pending": pending}
			}
		}
		return nil
	})
}

func (rt *daemonRuntime) populateHubSummaryFixture(
	ctx context.Context,
	actor erpwire.Actor,
	now time.Time,
	harness bool,
	has func(string) bool,
	canHR bool,
	modules map[string]any,
) {
	_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		countTable := func(table string) (int, bool) {
			sel, err := tx.Select(ctx, rpcutil.OrgSelect(table, []string{"id"}, actor, nil, nil, 200, 0, false))
			if err != nil {
				return 0, false
			}
			return len(sel.Rows), true
		}
		if !harness && has("finance:access") {
			if sel, err := tx.Select(ctx, rpcutil.OrgSelect("invoices", []string{"id", "status", "due_date"}, actor, nil, nil, 200, 0, false)); err == nil {
				unpaid, overdue := 0, 0
				today := now.Format("2006-01-02")
				for _, row := range sel.Rows {
					st := strings.ToLower(stringValue(row["status"]))
					if st == "draft" || st == "sent" || st == "partial" || st == "partially_paid" || st == "overdue" || st == "unpaid" {
						unpaid++
					}
					due := stringValue(row["due_date"])
					if st == "overdue" || ((st == "sent" || st == "partial" || st == "partially_paid" || st == "unpaid") && due != "" && due < today) {
						overdue++
					}
				}
				modules["finance"] = map[string]any{"invoices": len(sel.Rows), "unpaid": unpaid, "overdue": overdue}
			}
		}
		if !harness && has("expenses:access") {
			if sel, err := tx.Select(ctx, rpcutil.OrgSelect("expenses", []string{"id", "status"}, actor, nil, nil, 200, 0, false)); err == nil {
				pending := 0
				for _, row := range sel.Rows {
					st := strings.ToLower(stringValue(row["status"]))
					if st == "pending" || st == "submitted" || st == "draft" {
						pending++
					}
				}
				modules["expenses"] = map[string]any{"total": len(sel.Rows), "pending": pending}
			}
		}
		if !harness && has("quotes:access") {
			if n, ok := countTable("quotes"); ok {
				modules["quotes"] = map[string]any{"total": n, "open": n}
			}
		}
		if !harness && has("purchases:access") {
			if n, ok := countTable("purchase_orders"); ok {
				modules["purchases"] = map[string]any{"total": n, "open": n}
			}
		}
		if !harness && has("vendors:access") {
			if n, ok := countTable("vendors"); ok {
				modules["vendors"] = map[string]any{"total": n}
			}
		}
		if !harness && has("inventory:access") {
			inv := map[string]any{}
			if n, ok := countTable("products"); ok {
				inv["products"] = n
			}
			if n, ok := countTable("warehouses"); ok {
				inv["warehouses"] = n
			}
			if len(inv) > 0 {
				modules["inventory"] = inv
			}
		}
		if !harness && has("products:access") {
			if n, ok := countTable("products"); ok {
				modules["products"] = map[string]any{"total": n}
			}
		}
		if !harness && has("clients:access") {
			if n, ok := countTable("clients"); ok {
				modules["clients"] = map[string]any{"total": n}
			}
		}
		if !harness && has("deals:access") {
			if n, ok := countTable("deals"); ok {
				modules["deals"] = map[string]any{"total": n, "open": n}
			}
		}
		if !harness && has("telesale:access") {
			if n, ok := countTable("telesale_calls"); ok {
				modules["telesale"] = map[string]any{"calls": n}
			}
		}
		if !harness && ((rt.hospitalOn() && has("clinic:access")) || has("appointments:access")) {
			clinic := map[string]any{}
			if rt.hospitalOn() && has("clinic:access") {
				if n, ok := countTable("clinic_rooms"); ok {
					clinic["rooms"] = n
				}
			}
			if n, ok := countTable("clinic_appointments"); ok {
				clinic["appointments_today"] = n
			}
			if len(clinic) > 0 {
				modules["clinic"] = clinic
			}
		}
		if canHR {
			if n, ok := countTable("employees"); ok {
				modules["hr"] = map[string]any{"employees": n}
			}
		}
		if !harness && has("payroll:access") {
			if n, ok := countTable("payroll_runs"); ok {
				modules["payroll"] = map[string]any{"runs": n}
			}
		}
		if has("drive:access") {
			if n, ok := countTable("drive_files"); ok {
				modules["drive"] = map[string]any{"files": n}
			}
		}
		if !harness && (has("meetings:access") || has("calendar:access")) {
			if n, ok := countTable("video_meetings"); ok {
				modules["meetings"] = map[string]any{"today": n, "upcoming": n}
			}
		}
		if !harness && (has("assistant:access") || has("chat:access")) {
			raw, err := tx.ReadRPC(ctx, "my_reminders", erpwire.Row{"p_org_id": actor.OrgID()})
			var items []struct{ Status string }
			if err == nil && json.Unmarshal(raw, &items) == nil && items != nil {
				pending := 0
				for _, item := range items {
					if item.Status == "pending" {
						pending++
					}
				}
				modules["reminders"] = map[string]any{"pending": pending}
			}
		}
		if !harness && has("chat:access") {
			if n, ok := countTable("chat_channels"); ok {
				modules["chat"] = map[string]any{"channels": n}
			} else {
				modules["chat"] = map[string]any{"channels": 0}
			}
		}
		if has("notes:access") {
			if n, ok := countTable("knowledge_notes"); ok {
				modules["notes"] = map[string]any{"total": n}
			}
		}
		if has("documents:access") || has("ocr:access") {
			if n, ok := pendingOCR(ctx, tx, actor); ok {
				modules["ocr"] = map[string]any{"pending": n}
			}
		}
		return nil
	})
}

func (rt *daemonRuntime) populateHubSummaryERPBook(
	ctx context.Context,
	actor erpwire.Actor,
	now time.Time,
	has func(string) bool,
	canHR bool,
	modules map[string]any,
) {
	a := rt.erpParity
	b, s, err := a.book(ctx, actor.OrgID())
	if err != nil {
		return
	}
	allowOverview := func(module, site, dept string) bool {
		return businessScope(actor, module+":access", site, dept, now) == nil
	}
	wantSuite := has("finance:access") || has("inventory:access") || has("purchases:access") ||
		has("cmms:access") || has("tickets:access") || has("projects:access") ||
		has("manufacturing:access") || has("fleet:access") || canHR ||
		has("payroll:access") || has("rosters:access") || has("credentialing:access") ||
		has("subscriptions:access") || has("dms:access")
	wantReq := has("requisitions:access")
	if !wantSuite && !wantReq {
		return
	}

	var ov erpmodules.Overview
	var closeStatus string
	var bookReqs []erpmodules.Requisition
	readBook := func(bk *erpmodules.Book) error {
		if wantSuite {
			var ovErr error
			ov, ovErr = bk.ScopedSiteOverview(now, allowOverview)
			if ovErr != nil {
				return ovErr
			}
			if has("finance:access") {
				if st, err := bk.CloseStatus("", now); err == nil {
					closeStatus = st.Status
				}
			}
		}
		if wantReq {
			bookReqs = bk.Requisitions(actor, now)
		}
		return nil
	}
	if s != nil {
		if err := s.View(ctx, readBook); err != nil {
			return
		}
	} else if b != nil {
		if err := readBook(b); err != nil {
			return
		}
	} else {
		return
	}

	if wantReq {
		bookPending := 0
		for _, r := range bookReqs {
			if r.Status == "PENDING" {
				bookPending++
			}
		}
		if prev, ok := modules["requisitions"].(map[string]any); ok {
			prevTotal, _ := prev["total"].(int)
			prevPending, _ := prev["pending"].(int)
			prev["total"] = prevTotal + len(bookReqs)
			prev["pending"] = prevPending + bookPending
		} else {
			modules["requisitions"] = map[string]any{"total": len(bookReqs), "pending": bookPending}
		}
	}

	if !wantSuite {
		return
	}

	suite := map[string]any{}
	if has("finance:access") {
		if closeStatus != "" {
			suite["close_status"] = closeStatus
		}
		suite["held_bills"] = ov.SupplyChain.HeldBills
	}
	if has("inventory:access") {
		expiring := 0
		for _, l := range ov.SupplyChain.Lots {
			if l.ExpiryStatus == "expiring" || l.ExpiryStatus == "expired" {
				expiring++
			}
		}
		suite["expiring_lots"] = expiring
		if prev, ok := modules["inventory"].(map[string]any); ok {
			if cur, _ := prev["expiring_lots"].(int); expiring > cur {
				prev["expiring_lots"] = expiring
			}
		} else {
			modules["inventory"] = map[string]any{
				"products":      len(ov.SupplyChain.Items),
				"warehouses":    len(ov.SupplyChain.Warehouses),
				"expiring_lots": expiring,
			}
		}
	}
	if has("cmms:access") {
		openWO := 0
		for _, wo := range ov.Operations.WorkOrders {
			if !strings.EqualFold(wo.Status, "closed") && !strings.EqualFold(wo.Status, "completed") {
				openWO++
			}
		}
		suite["work_orders_open"] = openWO
		suite["equipment"] = len(ov.Operations.Equipment)
	}
	if has("tickets:access") {
		openTickets := 0
		for _, tk := range ov.Operations.Tickets {
			if !strings.EqualFold(tk.Status, "resolved") && !strings.EqualFold(tk.Status, "closed") {
				openTickets++
			}
		}
		suite["tickets_open"] = openTickets
	}
	if has("projects:access") {
		suite["projects"] = len(ov.Operations.Projects)
	}
	if has("fleet:access") {
		suite["vehicles"] = len(ov.Operations.Vehicles)
	}
	if canHR {
		suite["leave_records"] = len(ov.HR.Leave)
		if _, exists := modules["hr"]; !exists {
			modules["hr"] = map[string]any{
				"employees":     len(ov.HR.Employees),
				"leave_pending": len(ov.HR.Leave),
			}
		}
	}
	if len(suite) > 0 {
		modules["erp_suite"] = suite
	}
}
