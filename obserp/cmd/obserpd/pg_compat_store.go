package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/google/uuid"
)

const (
	clientContactNotesPrefix    = "__obserp_contact__:"
	invoiceClientNotesPrefix    = "__obserp_client__:"
	inventoryEnrichmentPageSize = 1000
	maxInventoryEnrichmentPages = 200
)

var errInventoryEnrichmentTruncated = errors.New("pg_compat_store: inventory enrichment truncated before total rows read")

var invoiceReservedSeriesPattern = regexp.MustCompile(`^(?i)(INV|TX|ABB)-([0-9]{5}-)?[0-9]{4}-[0-9]+$`)

type compatColRule struct {
	pgCol     string
	zeroValue func() any
}

type compatTableSpec struct {
	pgTable        string
	columns        map[string]compatColRule
	orderedLogical []string
}

func pgColStr(pgCol, fallback string) compatColRule {
	return compatColRule{
		pgCol: pgCol,
		zeroValue: func() any {
			return fallback
		},
	}
}

func pgColInt(pgCol string, fallback int) compatColRule {
	return compatColRule{
		pgCol: pgCol,
		zeroValue: func() any {
			return fallback
		},
	}
}

func pgColSatang(pgCol string) compatColRule {
	return compatColRule{
		pgCol: pgCol,
		zeroValue: func() any {
			return int64(0)
		},
	}
}

func vStr(fallback string) compatColRule { return pgColStr("", fallback) }
func vInt(fallback int) compatColRule    { return pgColInt("", fallback) }
func vSatang() compatColRule             { return pgColSatang("") }

var compatTableRegistry = map[string]compatTableSpec{
	"clients": {
		pgTable:        "clients",
		orderedLogical: []string{"id", "org_id", "name", "email", "phone", "period", "lifetime_satang"},
		columns: map[string]compatColRule{
			"id":              pgColStr("id", ""),
			"org_id":          pgColStr("org_id", ""),
			"owner_user_id":   pgColStr("owner", ""),
			"name":            pgColStr("name", ""),
			"email":           vStr(""),
			"phone":           vStr(""),
			"period":          vStr("all"),
			"lifetime_satang": vSatang(),
		},
	},
	"deals": {
		pgTable:        "deals",
		orderedLogical: []string{"id", "org_id", "title", "stage", "value_satang", "owner_name"},
		columns: map[string]compatColRule{
			"id":            pgColStr("id", ""),
			"org_id":        pgColStr("org_id", ""),
			"title":         pgColStr("title", ""),
			"stage":         pgColStr("stage", ""),
			"value_satang":  pgColSatang("value_satang"),
			"owner_name":    vStr(""),
			"owner_user_id": pgColStr("owner", ""),
		},
	},
	"telesale_calls": {
		pgTable:        "telesale_calls",
		orderedLogical: []string{"id", "org_id", "lead_name", "outcome", "duration_sec"},
		columns: map[string]compatColRule{
			"id":            pgColStr("id", ""),
			"org_id":        pgColStr("org_id", ""),
			"lead_name":     pgColStr("number", ""),
			"outcome":       pgColStr("outcome", ""),
			"duration_sec":  vInt(0),
			"owner_user_id": pgColStr("agent_id", ""),
		},
	},
	"pos_orders": {
		pgTable:        "invoices",
		orderedLogical: []string{"id", "org_id", "receipt_no", "total_satang", "payment_method", "status"},
		columns: map[string]compatColRule{
			"id":             pgColStr("id", ""),
			"org_id":         pgColStr("org_id", ""),
			"receipt_no":     pgColStr("number", ""),
			"total_satang":   pgColSatang("total_satang"),
			"payment_method": vStr(""),
			"status":         pgColStr("status", ""),
		},
	},
	"appointments": {
		pgTable:        "clinic_appointments",
		orderedLogical: []string{"id", "org_id", "client_name", "scheduled_at", "branch_name", "status"},
		columns: map[string]compatColRule{
			"id":           pgColStr("id", ""),
			"org_id":       pgColStr("org_id", ""),
			"client_name":  vStr(""),
			"scheduled_at": pgColStr("starts_at", ""),
			"branch_name":  vStr(""),
			"status":       pgColStr("status", ""),
		},
	},
	"clinic_encounters": {
		pgTable:        "clinic_visit_notes",
		orderedLogical: []string{"id", "org_id", "patient_name", "visit_date", "status", "soap_note", "diagnosis", "clinical_notes", "prescription"},
		columns: map[string]compatColRule{
			"id":             pgColStr("id", ""),
			"org_id":         pgColStr("org_id", ""),
			"patient_name":   pgColStr("encounter_ref", ""),
			"visit_date":     pgColStr("visit_date", ""),
			"status":         pgColStr("template", ""),
			"soap_note":      vStr(""),
			"diagnosis":      vStr(""),
			"clinical_notes": vStr(""),
			"prescription":   vStr(""),
		},
	},
	"invoices": {
		pgTable:        "invoices",
		orderedLogical: []string{"id", "org_id", "doc_no", "client_name", "status", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"},
		columns: map[string]compatColRule{
			"id":                 pgColStr("id", ""),
			"org_id":             pgColStr("org_id", ""),
			"doc_no":             pgColStr("number", ""),
			"client_name":        vStr(""),
			"status":             pgColStr("status", ""),
			"subtotal_satang":    pgColSatang("subtotal_satang"),
			"vat_satang":         pgColSatang("vat_satang"),
			"wht_satang":         pgColSatang("wht_satang"),
			"total_satang":       pgColSatang("total_satang"),
			"net_satang":         pgColSatang("amount_satang"),
			"outstanding_satang": vSatang(),
		},
	},
	"quotes": {
		pgTable:        "quotes",
		orderedLogical: []string{"id", "org_id", "quote_no", "client_name", "status", "branch_code", "subtotal_satang", "vat_satang", "total_satang"},
		columns: map[string]compatColRule{
			"id":              pgColStr("id", ""),
			"org_id":          pgColStr("org_id", ""),
			"quote_no":        pgColStr("number", ""),
			"client_name":     vStr(""),
			"status":          pgColStr("status", ""),
			"branch_code":     pgColStr("branch_code", ""),
			"subtotal_satang": pgColSatang("subtotal_satang"),
			"vat_satang":      pgColSatang("vat_satang"),
			"total_satang":    pgColSatang("total_satang"),
		},
	},
	"purchases": {
		pgTable:        "purchase_orders",
		orderedLogical: []string{"id", "org_id", "po_no", "vendor_name", "status", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"},
		columns: map[string]compatColRule{
			"id":              pgColStr("id", ""),
			"org_id":          pgColStr("org_id", ""),
			"po_no":           pgColStr("number", ""),
			"vendor_name":     vStr(""),
			"status":          pgColStr("status", ""),
			"subtotal_satang": vSatang(),
			"vat_satang":      vSatang(),
			"wht_satang":      vSatang(),
			"total_satang":    vSatang(),
			"net_satang":      vSatang(),
		},
	},
	"vendors": {
		pgTable:        "vendors",
		orderedLogical: []string{"id", "org_id", "name", "tax_id_masked", "payment_terms_days", "total_satang"},
		columns: map[string]compatColRule{
			"id":                 pgColStr("id", ""),
			"org_id":             pgColStr("org_id", ""),
			"name":               pgColStr("name", ""),
			"tax_id_masked":      pgColStr("tax_id", ""),
			"payment_terms_days": pgColInt("payment_terms_days", 0),
			"total_satang":       vSatang(),
		},
	},
	"expenses": {
		pgTable:        "expense_claims",
		orderedLogical: []string{"id", "org_id", "claim_no", "category", "status", "subtotal_satang", "vat_satang", "wht_satang", "net_satang"},
		columns: map[string]compatColRule{
			"id":              pgColStr("id", ""),
			"org_id":          pgColStr("org_id", ""),
			"claim_no":        pgColStr("number", ""),
			"category":        pgColStr("title", ""),
			"status":          pgColStr("status", ""),
			"subtotal_satang": vSatang(),
			"vat_satang":      vSatang(),
			"wht_satang":      vSatang(),
			"net_satang":      vSatang(),
		},
	},
	"finance_ledger": {
		pgTable:        "journal_entries",
		orderedLogical: []string{"id", "org_id", "doc_no", "posted_at", "account_code", "description", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"},
		columns: map[string]compatColRule{
			"id":              pgColStr("id", ""),
			"org_id":          pgColStr("org_id", ""),
			"doc_no":          pgColStr("id", ""),
			"posted_at":       pgColStr("entry_date", ""),
			"account_code":    vStr(""),
			"description":     pgColStr("memo", ""),
			"subtotal_satang": vSatang(),
			"vat_satang":      vSatang(),
			"wht_satang":      vSatang(),
			"total_satang":    vSatang(),
			"net_satang":      vSatang(),
		},
	},
	// One row per product and warehouse (20261231094300) under the field names the page, the 3D figure and the AI tool
	// read; expiring_lots (lot numbers) is only on rows the caller holds stock rights for, and only when asked for.
	"inventory_items": {
		pgTable:        "erp_inventory_item_directory",
		orderedLogical: []string{"id", "org_id", "sku", "name", "qty_on_hand", "warehouse_code", "warehouse_name", "expired", "near_expiry", "under_reorder"},
		columns: map[string]compatColRule{
			"id":             pgColStr("id", ""),
			"org_id":         pgColStr("org_id", ""),
			"sku":            pgColStr("sku", ""),
			"name":           pgColStr("name", ""),
			"qty_on_hand":    pgColInt("qty_on_hand", 0),
			"warehouse_code": pgColStr("warehouse_code", ""),
			"warehouse_name": pgColStr("warehouse_name", ""),
			"expired":        {pgCol: "expired", zeroValue: func() any { return false }},
			"near_expiry":    {pgCol: "near_expiry", zeroValue: func() any { return false }},
			"under_reorder":  {pgCol: "under_reorder", zeroValue: func() any { return false }},
			"reorder_min":    pgColInt("reorder_min", 0),
			"expiring_lots":  {pgCol: "expiring_lots", zeroValue: func() any { return []map[string]any{} }},
			"unit":           pgColStr("unit", ""),
			"value_satang":   pgColSatang("value_satang"),
			"lots_in_stock":  pgColInt("lots_in_stock", 0),
		},
	},
	"products": {
		pgTable:        "products",
		orderedLogical: []string{"id", "org_id", "sku", "name", "unit_price_satang", "unit"},
		columns: map[string]compatColRule{
			"id":                pgColStr("id", ""),
			"org_id":            pgColStr("org_id", ""),
			"sku":               pgColStr("sku", ""),
			"name":              pgColStr("name", ""),
			"unit_price_satang": pgColSatang("list_price_satang"),
			"unit":              pgColStr("unit", ""),
		},
	},
	"warehouses": {
		pgTable:        "warehouses",
		orderedLogical: []string{"id", "org_id", "code", "name", "city", "capacity_pct"},
		columns: map[string]compatColRule{
			"id":           pgColStr("id", ""),
			"org_id":       pgColStr("org_id", ""),
			"code":         pgColStr("code", ""),
			"name":         pgColStr("name", ""),
			"city":         pgColStr("address", ""),
			"capacity_pct": {},
		},
	},
	"requisitions": {
		pgTable:        "purchase_requisitions",
		orderedLogical: []string{"id", "org_id", "req_no", "department", "status", "requested_by"},
		columns: map[string]compatColRule{
			"id":           pgColStr("id", ""),
			"org_id":       pgColStr("org_id", ""),
			"req_no":       pgColStr("number", ""),
			"department":   pgColStr("title", ""),
			"status":       pgColStr("status", ""),
			"requested_by": pgColStr("requested_by", ""),
		},
	},
	"leave_requests": {
		pgTable:        "hr_leave_requests",
		orderedLogical: []string{"id", "org_id", "employee_id", "year", "leave_date", "status"},
		columns: map[string]compatColRule{
			"id":          pgColStr("id", ""),
			"org_id":      pgColStr("org_id", ""),
			"employee_id": pgColStr("employee_id", ""),
			"year":        pgColInt("year", 0),
			"leave_date":  pgColStr("leave_date", ""),
			"status":      pgColStr("status", ""),
		},
	},
	"employees": {
		// The definer directory (20261231098830): HR roles only, in the reader's branch scope; no SSF or identity numbers.
		pgTable:        "erp_hr_employee_directory",
		orderedLogical: []string{"id", "org_id", "employee_code", "full_name", "home_branch", "department", "title", "hire_date", "termination_date", "contract_ended"},
		columns: map[string]compatColRule{
			"id":               pgColStr("id", ""),
			"org_id":           pgColStr("org_id", ""),
			"employee_code":    pgColStr("employee_code", ""),
			"full_name":        pgColStr("full_name", ""),
			"department":       pgColStr("department", ""),
			"title":            pgColStr("position", ""),
			"hire_date":        pgColStr("hire_date", ""),
			"termination_date": pgColStr("termination_date", ""),
			"home_branch":      pgColStr("home_branch", ""),
			"contract_ended":   {pgCol: "contract_ended", zeroValue: func() any { return false }},
		},
	},
	"payroll_runs": {
		// The view sums each run's payslips (20261231080000_payroll_run_totals.sql).
		pgTable:        "payroll_run_totals",
		orderedLogical: []string{"id", "org_id", "period", "headcount", "gross_satang", "wht_satang", "net_satang", "status"},
		columns: map[string]compatColRule{
			"id":           pgColStr("id", ""),
			"org_id":       pgColStr("org_id", ""),
			"period":       pgColStr("period_month", ""),
			"headcount":    pgColInt("headcount", 0),
			"gross_satang": pgColSatang("gross_satang"),
			"wht_satang":   pgColSatang("wht_satang"),
			"net_satang":   pgColSatang("net_satang"),
			"status":       pgColStr("status", ""),
		},
	},
	"org_units": {
		// headcount and manager_name come from org_unit_staff (selectOrgUnitsWithStaff).
		pgTable:        "org_departments",
		orderedLogical: []string{"id", "org_id", "name", "name_th", "parent_id", "manager_name", "headcount"},
		columns: map[string]compatColRule{
			"id":           pgColStr("id", ""),
			"org_id":       pgColStr("org_id", ""),
			"name":         pgColStr("name", ""),
			"name_th":      pgColStr("name_th", ""),
			"parent_id":    pgColStr("parent_id", ""),
			"manager_name": vStr(""),
			"headcount":    vInt(0),
		},
	},
	"chat_messages": {
		pgTable:        "chat_messages",
		orderedLogical: []string{"id", "org_id", "channel", "author_name", "body", "created_at"},
		columns: map[string]compatColRule{
			"id":          pgColStr("id", ""),
			"org_id":      pgColStr("org_id", ""),
			"channel":     pgColStr("channel_id", ""),
			"channel_id":  pgColStr("channel_id", ""),
			"author_id":   pgColStr("author_id", ""),
			"author_name": pgColStr("author_id", ""),
			"body":        pgColStr("body", ""),
			"created_at":  pgColStr("created_at", ""),
		},
	},
	"notes": {
		pgTable:        "knowledge_notes",
		orderedLogical: []string{"id", "org_id", "title", "tags", "updated_at"},
		columns: map[string]compatColRule{
			"id":         pgColStr("id", ""),
			"org_id":     pgColStr("org_id", ""),
			"title":      pgColStr("title", ""),
			"tags":       pgColStr("body", ""),
			"updated_at": pgColStr("updated_at", ""),
		},
	},
	"drive_files": {
		pgTable:        "drive_files",
		orderedLogical: []string{"id", "org_id", "name", "mime_type", "size_bytes", "updated_at"},
		columns: map[string]compatColRule{
			"id":         pgColStr("id", ""),
			"org_id":     pgColStr("org_id", ""),
			"name":       pgColStr("name", ""),
			"mime_type":  vStr(""),
			"size_bytes": vSatang(),
			"updated_at": pgColStr("created_at", ""),
			"trashed_at": {pgCol: "trashed_at"},
			"site_code":  pgColStr("site_code", ""),
		},
	},
	"meetings": {
		pgTable:        "video_meetings",
		orderedLogical: []string{"id", "org_id", "title", "starts_at", "room", "attendees_count"},
		columns: map[string]compatColRule{
			"id":              pgColStr("id", ""),
			"org_id":          pgColStr("org_id", ""),
			"title":           pgColStr("title", ""),
			"starts_at":       pgColStr("scheduled_start", ""),
			"ends_at":         pgColStr("scheduled_end", ""),
			"room_name":       pgColStr("room_name", ""),
			"updated_at":      pgColStr("updated_at", ""),
			"site_code":       pgColStr("site_code", ""),
			"room":            pgColStr("status", ""),
			"attendees_count": vInt(0),
		},
	},
	"learn_modules": {
		pgTable:        "learning_courses",
		orderedLogical: []string{"id", "org_id", "title", "title_th", "title_en", "summary", "track", "completion_pct", "lesson_count", "lessons"},
		columns: map[string]compatColRule{
			"id":             pgColStr("id", ""),
			"org_id":         pgColStr("org_id", ""),
			"title":          pgColStr("title_en", ""),
			"title_th":       pgColStr("title_th", ""),
			"title_en":       pgColStr("title_en", ""),
			"summary":        vStr(""),
			"track":          pgColStr("track", ""),
			"completion_pct": vInt(0),
			"lesson_count":   vInt(0),
			"lessons":        vStr("[]"),
		},
	},
	"network_peers": {
		pgTable:        "network_devices",
		orderedLogical: []string{"id", "org_id", "label", "transport", "latency_ms", "status"},
		columns: map[string]compatColRule{
			"id":         pgColStr("id", ""),
			"org_id":     pgColStr("org_id", ""),
			"label":      pgColStr("name", ""),
			"transport":  vStr(""),
			"latency_ms": vInt(0),
			"status":     vStr(""),
		},
	},
}

// pgCompatStore adapts logical Go module queries and ReadRPC parameters onto
// PostgreSQL schemas validated by erpcore.Store without relaxing schema checks.
type pgCompatStore struct {
	inner erpwire.Store
}

func newPGCompatStore(inner erpwire.Store) erpwire.Store {
	return &pgCompatStore{inner: inner}
}

func (s *pgCompatStore) Read(ctx context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return s.inner.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		return fn(&compatReadTx{inner: tx, actor: actor})
	})
}

func (s *pgCompatStore) Write(ctx context.Context, actor erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return s.inner.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		return fn(&compatWriteTx{inner: tx, actor: actor})
	})
}

// JoinOpenChat adds a caller who is in no chat room yet to the organization's open rooms, as any member with chat
// access may. Row security shows a room's messages to its members only, and /chat has no join step, so a member
// who had never posted saw an empty list. Only that first visit joins, so a room left later stays left (someone
// who leaves every room counts as new again).
func (s *pgCompatStore) JoinOpenChat(ctx context.Context, actor erpwire.Actor) error {
	return s.inner.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		in, err := tx.Select(ctx, erpwire.Select{Table: "chat_channel_members", Columns: []string{"channel_id"}, Limit: 1,
			Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()}}})
		if err != nil || len(in.Rows) > 0 {
			return err
		}
		rooms, err := openChatRooms(ctx, tx, actor.OrgID())
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(rooms))
		for _, room := range rooms {
			ids = append(ids, room.ID)
		}
		return joinChatRooms(ctx, tx, actor.OrgID(), actor.UserID(), ids...)
	})
}

type chatRoom struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// openChatRooms lists the public, unarchived rooms the caller is not in (chat_discover).
func openChatRooms(ctx context.Context, tx erpwire.WriteTx, orgID string) ([]chatRoom, error) {
	raw, err := tx.Command(ctx, "chat_discover", erpwire.Row{"p_org_id": orgID})
	if err != nil {
		return nil, err
	}
	var rooms []chatRoom
	if err := json.Unmarshal(raw, &rooms); err != nil {
		return nil, err
	}
	return rooms, nil
}

// joinChatRooms adds the caller to the rooms under the database's join policy and module guard. It reads nothing
// back, because the member read policy lists only rooms already joined; a room joined before is skipped.
func joinChatRooms(ctx context.Context, tx erpwire.WriteTx, orgID, userID string, roomIDs ...string) error {
	if len(roomIDs) == 0 {
		return nil
	}
	rows := make([]erpwire.Row, 0, len(roomIDs))
	for _, id := range roomIDs {
		rows = append(rows, erpwire.Row{"org_id": orgID, "channel_id": id, "user_id": userID})
	}
	_, err := tx.Insert(ctx, erpwire.Insert{Table: "chat_channel_members", Rows: rows, IgnoreConflicts: true, NoReturning: true})
	return err
}

type compatReadTx struct {
	inner erpwire.ReadTx
	actor erpwire.Actor
}

func (tx *compatReadTx) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	switch q.Table {
	case "chat_messages":
		return selectChatWithAuthorNames(ctx, tx.inner, tx.actor, q)
	case "learn_modules":
		return selectLearnModulesViaRPC(ctx, tx.inner, tx.actor, q)
	case "clinic_encounters":
		return selectClinicChartsViaRPC(ctx, tx.inner, tx.actor, q)
	case "appointments":
		return selectAppointmentsViaRPC(ctx, tx.inner, tx.actor, q)
	case "employees":
		return selectEmployeesWithRoles(ctx, tx.inner, tx.actor, q)
	case "org_units":
		return selectOrgUnitsWithStaff(ctx, tx.inner, tx.actor, q)
	default:
		return compatSelect(ctx, tx.inner, tx.actor, q)
	}
}

// selectEmployeesWithRoles fills each listed person's department and position from the HR records.
// hr_staff_roles returns only those two fields, for the staff rows the caller can already list.
func selectEmployeesWithRoles(ctx context.Context, reader erpwire.ReadTx, actor erpwire.Actor, q erpwire.Select) (erpwire.Selection, error) {
	sel, err := compatSelect(ctx, reader, actor, q)
	if err != nil || len(sel.Rows) == 0 {
		return sel, err
	}
	_, dept := sel.Rows[0]["department"]
	_, title := sel.Rows[0]["title"]
	if !dept && !title {
		return sel, nil // id-only reads (counts, AI lookups) skip the roles query
	}
	raw, err := reader.ReadRPC(ctx, "hr_staff_roles", erpwire.Row{"p_org": actor.OrgID()})
	if err != nil {
		return erpwire.Selection{}, err
	}
	var roles []struct {
		EmployeeID string `json:"employee_id"`
		Department string `json:"department"`
		Position   string `json:"position"`
	}
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		if err := json.Unmarshal(raw, &roles); err != nil {
			return erpwire.Selection{}, err
		}
	}
	byID := make(map[string]int, len(roles))
	for i, role := range roles {
		byID[role.EmployeeID] = i
	}
	for _, row := range sel.Rows {
		i, ok := byID[stringValue(row["id"])]
		if !ok {
			continue
		}
		if dept {
			row["department"] = roles[i].Department
		}
		if title {
			row["title"] = roles[i].Position
		}
	}
	return sel, nil
}

// selectOrgUnitsWithStaff fills each department's seated headcount and head from org_unit_staff, which reads the
// seats and names under the caller's own RLS (security invoker).
func selectOrgUnitsWithStaff(ctx context.Context, reader erpwire.ReadTx, actor erpwire.Actor, q erpwire.Select) (erpwire.Selection, error) {
	sel, err := compatSelect(ctx, reader, actor, q)
	if err != nil || len(sel.Rows) == 0 {
		return sel, err
	}
	_, count := sel.Rows[0]["headcount"]
	_, head := sel.Rows[0]["manager_name"]
	if !count && !head {
		return sel, nil
	}
	raw, err := reader.ReadRPC(ctx, "org_unit_staff", erpwire.Row{"p_org": actor.OrgID()})
	if err != nil {
		return erpwire.Selection{}, err
	}
	var staff []struct {
		DepartmentID string  `json:"department_id"`
		Headcount    int     `json:"headcount"`
		ManagerName  *string `json:"manager_name"`
	}
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		if err := json.Unmarshal(raw, &staff); err != nil {
			return erpwire.Selection{}, err
		}
	}
	for _, row := range sel.Rows {
		for _, s := range staff {
			if s.DepartmentID != stringValue(row["id"]) {
				continue
			}
			if count {
				row["headcount"] = s.Headcount
			}
			if head && s.ManagerName != nil {
				row["manager_name"] = *s.ManagerName
			}
		}
	}
	return sel, nil
}

func (tx *compatReadTx) ReadRPC(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	return tx.inner.ReadRPC(ctx, name, rewriteReadRPCArgs(name, args))
}

type compatWriteTx struct {
	inner erpwire.WriteTx
	actor erpwire.Actor
}

func (tx *compatWriteTx) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	return compatSelect(ctx, tx.inner, tx.actor, q)
}

func (tx *compatWriteTx) Command(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	return tx.inner.Command(ctx, name, args)
}

func compatSelect(ctx context.Context, reader interface {
	Select(context.Context, erpwire.Select) (erpwire.Selection, error)
}, actor erpwire.Actor, q erpwire.Select) (erpwire.Selection, error) {
	spec, ok := compatTableRegistry[q.Table]
	if !ok {
		return reader.Select(ctx, q)
	}
	if q.Table == "finance_ledger" {
		return selectFinanceLedger(ctx, reader, spec, q)
	}
	logicalCols := q.Columns
	if len(logicalCols) == 0 || (len(logicalCols) == 1 && logicalCols[0] == "*") {
		logicalCols = spec.orderedLogical
	}
	pgQuery := q
	pgQuery.Table = spec.pgTable
	pgQuery.Columns = mapColumnsForPG(q.Table, spec, logicalCols)
	pgQuery.Where = rewritePredicates(spec, q.Where)
	var monthStart, monthEnd time.Time
	if q.Table == "clients" {
		// Scope the query before counting and pagination. Lifetime invoices retain their own scope.
		now := time.Now().In(bangkokTime)
		monthStart = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, bangkokTime)
		monthEnd = monthStart.AddDate(0, 1, 0)
		if slices.Contains(logicalCols, "period") && !slices.Contains(pgQuery.Columns, "created_at") {
			pgQuery.Columns = append(pgQuery.Columns, "created_at")
		}
		for _, pred := range q.Where {
			if pred.Column != "period" {
				continue
			}
			if pred.Op != erpwire.Equal || pred.Value != "this_month" {
				return erpwire.Selection{}, erpwire.ErrBadArguments
			}
			pgQuery.Where = append(pgQuery.Where,
				erpwire.Predicate{Column: "created_at", Op: erpwire.GreaterEqual, Value: monthStart.Format(time.RFC3339)},
				erpwire.Predicate{Column: "created_at", Op: erpwire.Less, Value: monthEnd.Format(time.RFC3339)})
		}
	}
	if len(q.Any) > 0 {
		anyGroups := make([][]erpwire.Predicate, 0, len(q.Any))
		for _, grp := range q.Any {
			mapped := rewritePredicates(spec, grp)
			if len(mapped) > 0 {
				anyGroups = append(anyGroups, mapped)
			}
		}
		pgQuery.Any = anyGroups
	}
	pgQuery.Order = rewriteOrders(spec, q.Order)
	needInvoiceBalances := q.Table == "invoices" && slices.Contains(logicalCols, "outstanding_satang")
	if needInvoiceBalances {
		for _, reqCol := range []string{"id", "status"} {
			if !slices.Contains(pgQuery.Columns, reqCol) {
				pgQuery.Columns = append(pgQuery.Columns, reqCol)
			}
		}
	}
	switch q.Table {
	case "invoices":
		if slices.Contains(logicalCols, "client_name") {
			pgQuery.Relations = append(pgQuery.Relations, erpwire.Relation{
				Name: "client", Table: "clients", LocalColumn: "client_id", ForeignColumn: "id",
				Columns: []string{"name"}, Many: false,
			})
		}
	case "expenses":
		pgQuery.Relations = append(pgQuery.Relations,
			erpwire.Relation{
				Name: "expense_lines", Table: "expense_lines", LocalColumn: "id", ForeignColumn: "claim_id",
				Columns: []string{"amount_satang"}, Many: true,
			},
			erpwire.Relation{
				Name: "costs", Table: "costs", LocalColumn: "id", ForeignColumn: "expense_claim_id",
				Columns: []string{"amount_satang"}, Many: true,
			},
		)
	case "drive_files":
		pgQuery.Where = append(pgQuery.Where, erpwire.Predicate{Column: "trashed_at", Op: erpwire.Is, Value: nil})
		if slices.Contains(logicalCols, "mime_type") || slices.Contains(logicalCols, "size_bytes") || slices.Contains(logicalCols, "updated_at") {
			pgQuery.Relations = append(pgQuery.Relations, erpwire.Relation{
				Name: "drive_file_versions", Table: "drive_file_versions", LocalColumn: "id", ForeignColumn: "file_id",
				Columns: []string{"version", "content_type", "size_bytes", "created_at"}, Many: true,
			})
		}
	case "meetings":
		pgQuery.Where = append(pgQuery.Where, erpwire.Predicate{Column: "status", Op: erpwire.NotEqual, Value: "cancelled"})
		if slices.Contains(logicalCols, "attendees_count") {
			pgQuery.Relations = append(pgQuery.Relations, erpwire.Relation{
				Name: "video_meeting_participants", Table: "video_meeting_participants", LocalColumn: "id", ForeignColumn: "meeting_id",
				Columns: []string{"user_id"}, Many: true,
			})
		}
	}
	pgQuery.Relations = append(pgQuery.Relations, compatRelations(q.Table, logicalCols, actor)...)

	sel, err := reader.Select(ctx, pgQuery)
	if err != nil {
		return erpwire.Selection{}, err
	}
	var balByID map[string]int64
	if needInvoiceBalances && len(sel.Rows) > 0 {
		ids := make([]string, 0, len(sel.Rows))
		seenIDs := make(map[string]struct{}, len(sel.Rows))
		for _, row := range sel.Rows {
			if id := stringValue(row["id"]); id != "" {
				if _, dup := seenIDs[id]; !dup {
					seenIDs[id] = struct{}{}
					ids = append(ids, id)
				}
			}
		}
		if len(ids) > 0 {
			balSel, err := reader.Select(ctx, erpwire.Select{
				Table:   "invoice_balances",
				Columns: []string{"invoice_id", "outstanding_satang"},
				Where:   []erpwire.Predicate{{Column: "invoice_id", Op: erpwire.In, Value: ids}},
				Limit:   len(ids),
			})
			if err != nil {
				return erpwire.Selection{}, err
			}
			balByID = make(map[string]int64, len(balSel.Rows))
			for _, row := range balSel.Rows {
				if id := stringValue(row["invoice_id"]); id != "" {
					balByID[id] = int64Value(row["outstanding_satang"])
				}
			}
		}
	}
	projected := make([]erpwire.Row, len(sel.Rows))
	for i, row := range sel.Rows {
		projected[i] = projectRowFromPG(q.Table, spec, logicalCols, row, nil)
		if needInvoiceBalances {
			st := strings.ToLower(stringValue(row["status"]))
			if st == "draft" || st == "cancelled" || st == "void" {
				projected[i]["outstanding_satang"] = int64(0)
			} else if out, ok := balByID[stringValue(row["id"])]; ok {
				projected[i]["outstanding_satang"] = out
			}
		}
		switch q.Table {
		case "clients":
			if _, selected := projected[i]["period"]; selected {
				created, err := time.Parse(time.RFC3339, stringValue(row["created_at"]))
				if err == nil && !created.Before(monthStart) && created.Before(monthEnd) {
					projected[i]["period"] = "this_month"
				}
			}
		case "invoices":
			if stringValue(projected[i]["client_name"]) == "" {
				if client, ok := row["client"].(map[string]any); ok {
					if name := strings.TrimSpace(stringValue(client["name"])); name != "" {
						if _, selected := projected[i]["client_name"]; selected {
							projected[i]["client_name"] = name
						}
					}
				}
			}
		case "expenses":
			total := sumRelationSatang(row["expense_lines"])
			if total == 0 {
				total = sumRelationSatang(row["costs"])
			}
			for _, col := range []string{"subtotal_satang", "net_satang"} {
				if _, selected := projected[i][col]; selected {
					projected[i][col] = total
				}
			}
		case "drive_files":
			versions, _ := row["drive_file_versions"].([]any)
			bestVer := int64(-1)
			var best map[string]any
			for _, item := range versions {
				fields := asRowMap(item)
				if fields == nil {
					continue
				}
				if ver := int64Value(fields["version"]); best == nil || ver > bestVer {
					bestVer = ver
					best = fields
				}
			}
			if best != nil {
				if _, selected := projected[i]["mime_type"]; selected {
					projected[i]["mime_type"] = stringValue(best["content_type"])
				}
				if _, selected := projected[i]["size_bytes"]; selected {
					projected[i]["size_bytes"] = int64Value(best["size_bytes"])
				}
				if _, selected := projected[i]["updated_at"]; selected {
					if ts := stringValue(best["created_at"]); ts != "" {
						projected[i]["updated_at"] = ts
					}
				}
			}
		case "meetings":
			if _, selected := projected[i]["attendees_count"]; selected {
				participants, _ := row["video_meeting_participants"].([]any)
				projected[i]["attendees_count"] = len(participants)
			}
		}
		fillFromRelations(q.Table, projected[i], row)
	}
	if q.Table == "warehouses" && slices.Contains(logicalCols, "capacity_pct") && len(sel.Rows) > 0 {
		enrichWarehouseCapacity(ctx, reader, sel.Rows, projected)
	}
	return erpwire.Selection{
		Rows:    projected,
		Total:   sel.Total,
		HasMore: sel.HasMore,
	}, nil
}

func sumRelationSatang(v any) int64 {
	lines, _ := v.([]any)
	var total int64
	for _, line := range lines {
		fields, _ := line.(map[string]any)
		total += int64Value(fields["amount_satang"])
	}
	return total
}

func collectRowUUIDs(rows []erpwire.Row) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		id := stringValue(row["id"])
		if uuid.Validate(id) == nil && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func enrichWarehouseCapacity(ctx context.Context, reader interface {
	Select(context.Context, erpwire.Select) (erpwire.Selection, error)
}, rawRows, projected []erpwire.Row) {
	warehouseIDs := collectRowUUIDs(rawRows)
	if len(warehouseIDs) == 0 {
		return
	}
	// shortcut: omits capacity_pct when rules or stock_balances reach 2000 rows; page if an org exceeds 2000 rows.
	rulesSel, err := reader.Select(ctx, erpwire.Select{
		Table:   "warehouse_reorder_rules",
		Columns: []string{"warehouse_id", "reorder_max", "active"},
		Where:   []erpwire.Predicate{{Column: "warehouse_id", Op: erpwire.In, Value: warehouseIDs}},
		Limit:   2000,
	})
	if err != nil || rulesSel.HasMore || len(rulesSel.Rows) >= 2000 {
		return
	}
	ruleCapByWH := make(map[string]float64, len(warehouseIDs))
	for _, r := range rulesSel.Rows {
		if active, _ := r["active"].(bool); active {
			if wid := stringValue(r["warehouse_id"]); wid != "" {
				ruleCapByWH[wid] += numericFloat(r["reorder_max"])
			}
		}
	}
	if len(ruleCapByWH) == 0 {
		return
	}
	balSel, err := reader.Select(ctx, erpwire.Select{
		Table:   "stock_balances",
		Columns: []string{"warehouse_id", "quantity"},
		Where:   []erpwire.Predicate{{Column: "warehouse_id", Op: erpwire.In, Value: warehouseIDs}},
		Limit:   2000,
	})
	if err != nil || balSel.HasMore || len(balSel.Rows) >= 2000 {
		return
	}
	qtyByWH := make(map[string]float64, len(warehouseIDs))
	for _, b := range balSel.Rows {
		if wid := stringValue(b["warehouse_id"]); wid != "" {
			qtyByWH[wid] += max(0, numericFloat(b["quantity"]))
		}
	}
	for i, row := range rawRows {
		wid := stringValue(row["id"])
		capVal := ruleCapByWH[wid]
		if uuid.Validate(wid) != nil || capVal <= 0 {
			continue
		}
		if qtyByWH[wid] <= 0 {
			projected[i]["capacity_pct"] = 0
			continue
		}
		projected[i]["capacity_pct"] = int(math.Round(qtyByWH[wid] * 100 / capVal))
	}
}

func milliUnits(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n * 1000
	case int:
		return int64(n) * 1000
	case int32:
		return int64(n) * 1000
	case float64:
		return int64(math.Round(n * 1000))
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i * 1000
		}
		if f, err := n.Float64(); err == nil {
			return int64(math.Round(f * 1000))
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return int64(math.Round(f * 1000))
		}
	}
	return 0
}

// compatRelations embeds the rows behind a list's virtual columns in the same query, so they are read
// under the caller's row security: a purchase order's vendor and lines, a client's invoices, a message's room.
// shortcut: no row cap, every line of each listed order and every invoice of each listed client is read;
// move the sums into SQL (one aggregate per order and per client) once clients carry thousands of invoices.
func compatRelations(table string, cols []string, actor erpwire.Actor) []erpwire.Relation {
	asks := func(names ...string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(cols, name) })
	}
	var out []erpwire.Relation
	switch table {
	case "purchases":
		if asks("vendor_name") {
			out = append(out, erpwire.Relation{Name: "vendor", Table: "vendors", LocalColumn: "vendor_id", ForeignColumn: "id", Columns: []string{"name"}})
		}
		if asks("subtotal_satang", "total_satang", "net_satang") {
			out = append(out, erpwire.Relation{Name: "lines", Table: "purchase_order_items", LocalColumn: "id", ForeignColumn: "purchase_order_id",
				Columns: []string{"quantity", "unit_cost_satang"}, Many: true})
		}
	case "clients":
		// Lifetime value is for the owner and administrators only (the owner's rule), and invoices are finance data:
		// anyone else, or one without that read grant, gets no value, not ฿0.
		if asks("lifetime_satang") && (actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin) &&
			actor.AuthorizeModule("finance", "access", time.Now()) == nil {
			out = append(out, erpwire.Relation{Name: "invoices", Table: "invoices", LocalColumn: "id", ForeignColumn: "client_id",
				Columns: []string{"status", "amount_satang"}, Many: true})
		}
	case "chat_messages":
		if asks("channel") {
			out = append(out, erpwire.Relation{Name: "room", Table: "chat_channels", LocalColumn: "channel_id", ForeignColumn: "id", Columns: []string{"name"}})
		}
	}
	return out
}

// fillFromRelations sets those columns from the embedded rows. A purchase order stores no VAT or
// withholding, so its subtotal, total and net are the sum of its lines. A client's lifetime value is its
// paid invoices, as the CRM segments count it (customer_segments_overview).
func fillFromRelations(table string, out, pgRow erpwire.Row) {
	set := func(col string, value any) {
		if _, selected := out[col]; selected {
			out[col] = value
		}
	}
	switch table {
	case "purchases":
		if vendor, ok := pgRow["vendor"].(map[string]any); ok {
			set("vendor_name", stringValue(vendor["name"]))
		}
		if lines, ok := pgRow["lines"].([]any); ok {
			var total int64
			for _, line := range lines {
				fields, _ := line.(map[string]any)
				total += lineSatang(fields["quantity"], fields["unit_cost_satang"])
			}
			for _, col := range []string{"subtotal_satang", "total_satang", "net_satang"} {
				set(col, total)
			}
		}
	case "clients":
		invoices, ok := pgRow["invoices"].([]any)
		if !ok { // not embedded: the caller may not read invoices
			set("lifetime_satang", nil)
			break
		}
		var paid int64
		for _, invoice := range invoices {
			fields, _ := invoice.(map[string]any)
			if stringValue(fields["status"]) == "paid" {
				paid += int64Value(fields["amount_satang"])
			}
		}
		set("lifetime_satang", paid)
	case "chat_messages":
		// A direct or unnamed group room has no name: it keeps its id, which the page shows as just a chat room.
		if room, ok := pgRow["room"].(map[string]any); ok && stringValue(room["name"]) != "" {
			set("channel", stringValue(room["name"]))
		}
	}
}

// lineSatang is round(quantity*unit_cost_satang) exactly as PostgreSQL computes it; both are non-negative.
func lineSatang(quantity, unitCost any) int64 {
	q, okQ := new(big.Rat).SetString(fmt.Sprint(quantity))
	c, okC := new(big.Rat).SetString(fmt.Sprint(unitCost))
	if !okQ || !okC {
		return 0
	}
	p := q.Mul(q, c)
	twice := new(big.Int).Add(new(big.Int).Lsh(p.Num(), 1), p.Denom())
	return twice.Quo(twice, new(big.Int).Lsh(p.Denom(), 1)).Int64() // floor(n/d + 1/2)
}

// selectChatWithAuthorNames swaps the author id PostgreSQL stores for the display name of that author in
// the caller's rooms (chat_author_names: staff read no people directory, but may know who wrote where they
// read). An author id out of sight, or whose name is still the sign-up email, is left blank: never an id or
// an email. Any other value stays.
func selectChatWithAuthorNames(ctx context.Context, reader erpwire.ReadTx, actor erpwire.Actor, q erpwire.Select) (erpwire.Selection, error) {
	sel, err := compatSelect(ctx, reader, actor, q)
	if err != nil || len(sel.Rows) == 0 {
		return sel, err
	}
	if _, ok := sel.Rows[0]["author_name"]; !ok {
		return sel, nil
	}
	raw, err := reader.ReadRPC(ctx, "chat_author_names", erpwire.Row{"p_org_id": actor.OrgID()})
	if err != nil {
		return erpwire.Selection{}, err
	}
	var profiles []struct {
		ID       string `json:"id"`
		FullName string `json:"full_name"`
	}
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		if err := json.Unmarshal(raw, &profiles); err != nil {
			return erpwire.Selection{}, err
		}
	}
	names := make(map[string]string, len(profiles))
	for _, p := range profiles {
		if name := strings.TrimSpace(p.FullName); !strings.Contains(name, "@") {
			names[p.ID] = name
		}
	}
	for _, row := range sel.Rows {
		if author := stringValue(row["author_name"]); uuid.Validate(author) == nil {
			row["author_name"] = names[author]
		}
	}
	return sel, nil
}

func (tx *compatWriteTx) Insert(ctx context.Context, ins erpwire.Insert) ([]erpwire.Row, error) {
	spec, ok := compatTableRegistry[ins.Table]
	if !ok {
		return tx.inner.Insert(ctx, ins)
	}
	logicalReturning := ins.Returning
	if len(logicalReturning) == 0 || (len(logicalReturning) == 1 && logicalReturning[0] == "*") {
		logicalReturning = spec.orderedLogical
	}
	switch ins.Table {
	case "invoices":
		if len(ins.Rows) == 1 && len(ins.ConflictColumns) == 0 && !ins.IgnoreConflicts {
			if subtotal, ok := ins.Rows[0]["subtotal_satang"]; ok {
				return tx.insertFinanceInvoice(ctx, spec, logicalReturning, ins.Rows[0], subtotal)
			}
		}
	case "expenses":
		return tx.insertExpensesViaCommand(ctx, spec, logicalReturning, ins.Rows)
	case "requisitions":
		return tx.insertRequisitionsViaCommand(ctx, spec, logicalReturning, ins.Rows)
	case "quotes":
		return tx.insertQuotes(ctx, spec, logicalReturning, ins.Rows)
	case "chat_messages":
		return tx.insertChatMessages(ctx, spec, logicalReturning, ins.Rows)
	}
	pgRows := make([]erpwire.Row, len(ins.Rows))
	for i, src := range ins.Rows {
		pgRow, err := prepareWriteRowForPG(ctx, tx.inner, tx.actor, ins.Table, spec, src)
		if err != nil {
			return nil, err
		}
		pgRows[i] = pgRow
	}
	pgReturning := mapColumnsForPG(ins.Table, spec, logicalReturning)
	pgConflict := mapColumnsForPG(ins.Table, spec, ins.ConflictColumns)

	returned, err := tx.inner.Insert(ctx, erpwire.Insert{
		Table:           spec.pgTable,
		Rows:            pgRows,
		Returning:       pgReturning,
		ConflictColumns: pgConflict,
		IgnoreConflicts: ins.IgnoreConflicts,
	})
	if err != nil {
		return nil, err
	}
	projected := make([]erpwire.Row, len(returned))
	for i, pgRow := range returned {
		var inputRow erpwire.Row
		if i < len(ins.Rows) {
			inputRow = ins.Rows[i]
		}
		projected[i] = projectRowFromPG(ins.Table, spec, logicalReturning, pgRow, inputRow)
	}
	return projected, nil
}

// insertFinanceInvoice stores the ordinary form's VAT-exclusive subtotal as one
// priced line. Start with an empty draft so the line trigger applies document
// withholding on insertion, using only the actor's create permission.
func (tx *compatWriteTx) insertFinanceInvoice(ctx context.Context, spec compatTableSpec, returning []string, src erpwire.Row, subtotal any) ([]erpwire.Row, error) {
	header, err := prepareWriteRowForPG(ctx, tx.inner, tx.actor, "invoices", spec, src)
	if err != nil {
		return nil, err
	}
	header["amount_satang"] = 0
	header["prices_include_vat"] = false
	header["wht_rate_bps"] = 300
	rows, err := tx.inner.Insert(ctx, erpwire.Insert{
		Table: "invoices", Rows: []erpwire.Row{header}, Returning: []string{"id"},
	})
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, errors.New("invoice insert did not return a draft")
	}
	id := rows[0]["id"]
	orgID := tx.actor.OrgID()
	settings, err := tx.inner.Select(ctx, erpwire.Select{
		Table: "org_settings", Columns: []string{"vat_registered", "vat_rate_bps"},
		Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}}, Limit: 1,
	})
	if err != nil {
		return nil, err
	}
	var rate int64
	if len(settings.Rows) > 0 && settings.Rows[0]["vat_registered"] == true {
		rate = int64Value(settings.Rows[0]["vat_rate_bps"])
	}
	if _, err := tx.inner.Insert(ctx, erpwire.Insert{
		Table: "invoice_items", Rows: []erpwire.Row{{
			"org_id": orgID, "invoice_id": id, "description": "Invoice subtotal",
			"quantity": 1, "unit_price_satang": subtotal, "amount_satang": subtotal, "tax_rate_bps": rate,
		}}, Returning: []string{"id"},
	}); err != nil {
		return nil, err
	}
	draft, err := tx.inner.Select(ctx, erpwire.Select{
		Table: "invoices", Columns: mapColumnsForPG("invoices", spec, returning),
		Where: []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: id}}, Limit: 1,
	})
	if err != nil {
		return nil, err
	}
	if len(draft.Rows) != 1 {
		return nil, erpwire.ErrForbidden
	}
	return []erpwire.Row{projectRowFromPG("invoices", spec, returning, draft.Rows[0], src)}, nil
}

// A replay acknowledges the original claim only. The incoming amount and
// details were not saved, and the claim may since have been edited or sent.
func expenseReplayReference(orgID, id, number string, returning []string) erpwire.Row {
	row := projectLocalColumns(erpwire.Row{"org_id": orgID, "id": id, "claim_no": number}, returning)
	row["receipt_replayed"] = true
	return row
}

func (tx *compatWriteTx) insertExpensesViaCommand(
	ctx context.Context,
	spec compatTableSpec,
	logicalReturning []string,
	rows []erpwire.Row,
) ([]erpwire.Row, error) {
	projected := make([]erpwire.Row, 0, len(rows))
	for _, src := range rows {
		orgID := tx.actor.OrgID()
		if orgID == "" {
			orgID = stringValue(src["org_id"])
		}
		title := strings.TrimSpace(stringValue(src["category"]))
		if title == "" {
			title = "Expense"
		}
		desc := strings.TrimSpace(stringValue(src["claim_no"]))
		if desc == "" {
			desc = title
		}
		amount := int64Value(src["net_satang"])
		if amount <= 0 {
			amount = int64Value(src["subtotal_satang"])
		}
		var (
			claimID     string
			claimNumber string
		)
		if amount > 0 {
			clientKey := stringValue(src["receipt_client_key"])
			spentOn := stringValue(src["receipt_spent_on"])
			if clientKey == "" {
				clientKey = uuid.NewString()
				spentOn = time.Now().In(time.FixedZone("ICT", 7*60*60)).Format(time.DateOnly)
			}
			raw, err := tx.inner.Command(ctx, "capture_expense_claim", erpwire.Row{
				"p_org_id":        orgID,
				"p_client_key":    clientKey,
				"p_title":         title,
				"p_spent_on":      spentOn,
				"p_category":      "other", // A free-form receipt title cannot select an accounting category.
				"p_description":   desc,
				"p_amount_satang": amount,
			})
			if err != nil {
				return nil, err
			}
			type captured struct {
				ClaimID     string `json:"claim_id"`
				ClaimNumber string `json:"claim_number"`
				Created     bool   `json:"created"`
			}
			var arr []captured
			created := false
			if err := json.Unmarshal(raw, &arr); err == nil && len(arr) > 0 && arr[0].ClaimID != "" {
				claimID, claimNumber, created = arr[0].ClaimID, arr[0].ClaimNumber, arr[0].Created
			} else {
				var single captured
				if err := json.Unmarshal(raw, &single); err != nil || single.ClaimID == "" {
					return nil, errors.New("pg_compat_store: unexpected capture_expense_claim response")
				}
				claimID, claimNumber, created = single.ClaimID, single.ClaimNumber, single.Created
			}
			// A retried save must not undo a later correction of the same claim.
			if !created && stringValue(src["receipt_client_key"]) != "" {
				projected = append(projected, expenseReplayReference(orgID, claimID, claimNumber, logicalReturning))
				continue
			}
			if created {
				if err := finance.SaveReceipt(ctx, tx.inner.Command, orgID, claimID, spentOn, erpwire.Row{"claim_no": src["claim_no"], "category": title, "net_satang": amount,
					"receipt_vendor": src["receipt_vendor"], "receipt_picture": src["receipt_picture"], "receipt_picture_sha256": src["receipt_picture_sha256"], "receipt_picture_type": src["receipt_picture_type"]}); err != nil {
					return nil, err
				}
			}
		} else {
			raw, err := tx.inner.Command(ctx, "create_expense_claim", erpwire.Row{
				"p_org_id": orgID,
				"p_title":  title,
			})
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(raw, &claimID); err != nil || claimID == "" {
				return nil, errors.New("pg_compat_store: unexpected create_expense_claim response")
			}
			if sel, selErr := tx.inner.Select(ctx, erpwire.Select{
				Table:   "expense_claims",
				Columns: []string{"id", "org_id", "number", "title", "status"},
				Where:   []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: claimID}},
				Limit:   1,
			}); selErr == nil && len(sel.Rows) > 0 {
				claimNumber = stringValue(sel.Rows[0]["number"])
			}
			if claimNumber == "" {
				claimNumber = stringValue(src["claim_no"])
			}
		}
		pgRow := erpwire.Row{
			"id":     claimID,
			"org_id": orgID,
			"number": claimNumber,
			"title":  title,
			"status": "draft",
		}
		row := projectRowFromPG("expenses", spec, logicalReturning, pgRow, src)
		if stringValue(src["receipt_client_key"]) != "" {
			row["receipt_replayed"] = false
		}
		if amount > 0 {
			for _, col := range []string{"subtotal_satang", "net_satang"} {
				if _, selected := row[col]; selected {
					row[col] = amount
				}
			}
		}
		projected = append(projected, row)
	}
	return projected, nil
}

func (tx *compatWriteTx) insertRequisitionsViaCommand(
	ctx context.Context,
	spec compatTableSpec,
	logicalReturning []string,
	rows []erpwire.Row,
) ([]erpwire.Row, error) {
	projected := make([]erpwire.Row, 0, len(rows))
	for _, src := range rows {
		orgID := tx.actor.OrgID()
		if orgID == "" {
			orgID = stringValue(src["org_id"])
		}
		title := strings.TrimSpace(stringValue(src["department"]))
		if title == "" {
			title = "Purchase Requisition"
		}
		budgetLine := strings.TrimSpace(stringValue(src["req_no"]))
		requestedBy := strings.TrimSpace(stringValue(src["requested_by"]))
		justification := requestedBy
		if justification == "" || uuid.Validate(justification) == nil {
			justification = "Submitted via obserp"
		}
		lineDesc := title
		if budgetLine != "" {
			lineDesc = title + " (" + budgetLine + ")"
		}
		linesJSON, err := json.Marshal([]map[string]any{{
			"description":                lineDesc,
			"quantity":                   1,
			"unit":                       "piece",
			"estimated_unit_cost_satang": 0,
		}})
		if err != nil {
			return nil, err
		}
		raw, err := tx.inner.Command(ctx, "save_purchase_requisition", erpwire.Row{
			"p_org_id":         orgID,
			"p_requisition_id": nil,
			"p_title":          title,
			"p_justification":  justification,
			"p_budget_line":    budgetLine,
			"p_needed_by":      nil,
			"p_lines":          json.RawMessage(linesJSON),
		})
		if err != nil {
			return nil, err
		}
		var reqID string
		if err := json.Unmarshal(raw, &reqID); err != nil || reqID == "" {
			return nil, errors.New("pg_compat_store: unexpected save_purchase_requisition response")
		}
		pgRow := erpwire.Row{
			"id":            reqID,
			"org_id":        orgID,
			"number":        budgetLine,
			"title":         title,
			"status":        "draft",
			"justification": justification,
		}
		if sel, selErr := tx.inner.Select(ctx, erpwire.Select{
			Table:   "purchase_requisitions",
			Columns: []string{"id", "org_id", "number", "title", "status", "requested_by", "justification"},
			Where:   []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: reqID}},
			Limit:   1,
		}); selErr == nil && len(sel.Rows) > 0 {
			pgRow = sel.Rows[0]
		}
		projected = append(projected, projectRowFromPG("requisitions", spec, logicalReturning, pgRow, src))
	}
	return projected, nil
}

func (tx *compatWriteTx) insertQuotes(
	ctx context.Context,
	spec compatTableSpec,
	logicalReturning []string,
	rows []erpwire.Row,
) ([]erpwire.Row, error) {
	projected := make([]erpwire.Row, 0, len(rows))
	pgReturning := mapColumnsForPG("quotes", spec, logicalReturning)
	for _, src := range rows {
		orgID := tx.actor.OrgID()
		if orgID == "" {
			orgID = stringValue(src["org_id"])
		}
		clientName := strings.TrimSpace(stringValue(src["client_name"]))
		quoteNo := strings.TrimSpace(stringValue(src["quote_no"]))
		if quoteNo == "" {
			quoteNo = fmt.Sprintf("DRAFT-QUO-%s-%s", time.Now().UTC().Format("2006"), strings.ToUpper(uuid.NewString()[:8]))
		}
		clientID, err := ensureOrgClientID(ctx, tx.inner, orgID, clientName, tx.actor.SiteSelection().Site)
		if err != nil {
			return nil, err
		}
		quoteRow := erpwire.Row{
			"org_id":    orgID,
			"client_id": clientID,
			"number":    quoteNo,
			"status":    "draft",
		}
		if userID := tx.actor.UserID(); userID != "" {
			quoteRow["owner"] = userID
		}
		if note := encodeClientNameNote(clientName); note != "" {
			quoteRow["notes"] = note
		}
		returned, err := tx.inner.Insert(ctx, erpwire.Insert{
			Table:     spec.pgTable,
			Rows:      []erpwire.Row{quoteRow},
			Returning: pgReturning,
		})
		if err != nil {
			return nil, err
		}
		var pgRow erpwire.Row
		if len(returned) > 0 {
			pgRow = returned[0]
		} else {
			pgRow = erpwire.Row{"id": uuid.NewString(), "org_id": orgID, "number": quoteNo, "status": "draft"}
		}
		subtotal := int64Value(src["subtotal_satang"])
		quoteID := stringValue(pgRow["id"])
		if subtotal > 0 && quoteID != "" {
			taxRateBps := 0
			if sel, sErr := tx.inner.Select(ctx, erpwire.Select{
				Table:   "org_settings",
				Columns: []string{"vat_registered"},
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
				Limit:   1,
			}); sErr == nil && len(sel.Rows) > 0 {
				if reg, _ := sel.Rows[0]["vat_registered"].(bool); reg {
					taxRateBps = 700
				}
			}
			desc := clientName
			if desc == "" {
				desc = "Quotation line item"
			}
			if _, itemErr := tx.inner.Insert(ctx, erpwire.Insert{
				Table: "quote_items",
				Rows: []erpwire.Row{{
					"org_id":            orgID,
					"quote_id":          quoteID,
					"description":       desc,
					"quantity":          1,
					"unit_price_satang": subtotal,
					"amount_satang":     subtotal,
					"tax_rate_bps":      taxRateBps,
					"position":          0,
				}},
				Returning: []string{"id"},
			}); itemErr != nil {
				return nil, itemErr
			}
			if sel, sErr := tx.inner.Select(ctx, erpwire.Select{
				Table:   spec.pgTable,
				Columns: pgReturning,
				Where:   []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: quoteID}},
				Limit:   1,
			}); sErr == nil && len(sel.Rows) > 0 {
				pgRow = sel.Rows[0]
			}
		}
		projected = append(projected, projectRowFromPG("quotes", spec, logicalReturning, pgRow, src))
	}
	return projected, nil
}

// Old clients send public channel labels. A label may also name a private
// room or a group, so only resolve it when it identifies one public room.
func (tx *compatWriteTx) legacyPublicChat(ctx context.Context, orgID, name string) (string, error) {
	if name == "" {
		name = "general"
	}
	if uuid.Validate(name) == nil {
		return "", erpwire.ErrBadArguments
	}
	pattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(name)
	sel, err := tx.inner.Select(ctx, erpwire.Select{
		Table: "chat_channels", Columns: []string{"id", "name", "kind", "archived"},
		Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}, {Column: "name", Op: erpwire.ILike, Value: pattern}},
		Limit: 2,
	})
	if err != nil {
		return "", err
	}
	if len(sel.Rows) > 0 {
		room := sel.Rows[0]
		if len(sel.Rows) != 1 || room["kind"] != "public" || room["archived"] != false || !strings.EqualFold(name, stringValue(room["name"])) {
			return "", erpwire.ErrNotFound
		}
		return stringValue(room["id"]), nil
	}
	rooms, err := openChatRooms(ctx, tx.inner, orgID)
	if err != nil {
		return "", err
	}
	for _, room := range rooms {
		if strings.EqualFold(room.Name, name) {
			return room.ID, joinChatRooms(ctx, tx.inner, orgID, tx.actor.UserID(), room.ID)
		}
	}
	raw, err := tx.inner.Command(ctx, "chat_create_channel", erpwire.Row{"p_org_id": orgID, "p_kind": "public", "p_name": name, "p_member_ids": []string{}})
	if err != nil {
		return "", err
	}
	var id string
	if err := json.Unmarshal(raw, &id); err != nil || uuid.Validate(id) != nil {
		return "", errors.New("pg_compat_store: unexpected chat_create_channel response")
	}
	return id, nil
}

func (tx *compatWriteTx) insertChatMessages(
	ctx context.Context,
	spec compatTableSpec,
	logicalReturning []string,
	rows []erpwire.Row,
) ([]erpwire.Row, error) {
	projected := make([]erpwire.Row, 0, len(rows))
	pgReturning := mapColumnsForPG("chat_messages", spec, logicalReturning)
	for _, src := range rows {
		orgID := tx.actor.OrgID()
		if orgID == "" {
			orgID = stringValue(src["org_id"])
		}
		userID := tx.actor.UserID()
		channelID, explicit := src["channel_id"]
		if explicit {
			id, ok := channelID.(string)
			if !ok || len(id) != 36 || uuid.Validate(id) != nil || stringValue(src["channel"]) != "" {
				return nil, erpwire.ErrBadArguments
			}
		} else {
			var err error
			channelID, err = tx.legacyPublicChat(ctx, orgID, strings.TrimSpace(stringValue(src["channel"])))
			if err != nil {
				return nil, err
			}
		}
		body := strings.TrimSpace(stringValue(src["body"]))
		msgRow := erpwire.Row{
			"org_id":     orgID,
			"channel_id": channelID,
			"author_id":  userID,
			"body":       body,
		}
		returned, err := tx.inner.Insert(ctx, erpwire.Insert{
			Table:     spec.pgTable,
			Rows:      []erpwire.Row{msgRow},
			Returning: pgReturning,
		})
		if err != nil {
			return nil, err
		}
		if len(returned) != 1 {
			return nil, erpwire.ErrNotFound
		}
		pgRow := returned[0]
		projected = append(projected, projectRowFromPG("chat_messages", spec, logicalReturning, pgRow, src))
	}
	return projected, nil
}

func (tx *compatWriteTx) Update(ctx context.Context, name string, values erpwire.Row, where []erpwire.Predicate, returning []string) ([]erpwire.Row, error) {
	spec, ok := compatTableRegistry[name]
	if !ok {
		return tx.inner.Update(ctx, name, values, where, returning)
	}
	logicalReturning := returning
	if len(logicalReturning) == 0 || (len(logicalReturning) == 1 && logicalReturning[0] == "*") {
		logicalReturning = spec.orderedLogical
	}
	pgValues := mapWriteRowToPG(name, spec, values)
	pgWhere := rewritePredicates(spec, where)
	pgReturning := mapColumnsForPG(name, spec, logicalReturning)
	returned, err := tx.inner.Update(ctx, spec.pgTable, pgValues, pgWhere, pgReturning)
	if err != nil {
		return nil, err
	}
	projected := make([]erpwire.Row, len(returned))
	for i, pgRow := range returned {
		projected[i] = projectRowFromPG(name, spec, logicalReturning, pgRow, values)
	}
	return projected, nil
}

func (tx *compatWriteTx) Delete(ctx context.Context, name string, where []erpwire.Predicate, returning []string) ([]erpwire.Row, error) {
	spec, ok := compatTableRegistry[name]
	if !ok {
		return tx.inner.Delete(ctx, name, where, returning)
	}
	logicalReturning := returning
	if len(logicalReturning) == 0 || (len(logicalReturning) == 1 && logicalReturning[0] == "*") {
		logicalReturning = spec.orderedLogical
	}
	pgWhere := rewritePredicates(spec, where)
	pgReturning := mapColumnsForPG(name, spec, logicalReturning)
	returned, err := tx.inner.Delete(ctx, spec.pgTable, pgWhere, pgReturning)
	if err != nil {
		return nil, err
	}
	projected := make([]erpwire.Row, len(returned))
	for i, pgRow := range returned {
		projected[i] = projectRowFromPG(name, spec, logicalReturning, pgRow, nil)
	}
	return projected, nil
}

func selectLearnModulesViaRPC(ctx context.Context, reader erpwire.ReadTx, actor erpwire.Actor, q erpwire.Select) (erpwire.Selection, error) {
	raw, err := reader.ReadRPC(ctx, "learning_catalog", erpwire.Row{"p_org_id": actor.OrgID()})
	if err != nil {
		return erpwire.Selection{}, err
	}
	var res struct {
		Courses []struct {
			ID        string `json:"id"`
			Track     string `json:"track"`
			TitleTH   string `json:"title_th"`
			TitleEN   string `json:"title_en"`
			SummaryTH string `json:"summary_th"`
			SummaryEN string `json:"summary_en"`
			Lessons   []struct {
				ID            string `json:"id"`
				Sort          int    `json:"sort"`
				Kind          string `json:"kind"`
				TitleTH       string `json:"title_th"`
				TitleEN       string `json:"title_en"`
				BodyTH        string `json:"body_th"`
				BodyEN        string `json:"body_en"`
				DurationS     int    `json:"duration_s"`
				QuestionCount int    `json:"question_count"`
				Progress      *struct {
					Status string `json:"status"`
				} `json:"progress"`
			} `json:"lessons"`
		} `json:"courses"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &res); err != nil {
			return erpwire.Selection{}, err
		}
	}
	rows := make([]erpwire.Row, 0, len(res.Courses))
	for _, c := range res.Courses {
		titleTH := strings.TrimSpace(c.TitleTH)
		titleEN := strings.TrimSpace(c.TitleEN)
		title := titleTH
		if title == "" {
			title = titleEN
		}
		summary := strings.TrimSpace(c.SummaryTH)
		if summary == "" {
			summary = strings.TrimSpace(c.SummaryEN)
		}
		completionPct := 0
		lessonItems := make([]map[string]any, 0, len(c.Lessons))
		if len(c.Lessons) > 0 {
			done := 0
			for _, lesson := range c.Lessons {
				status := "not_started"
				if lesson.Progress != nil && lesson.Progress.Status != "" {
					status = lesson.Progress.Status
				}
				if status == "completed" {
					done++
				}
				lessonItems = append(lessonItems, map[string]any{
					"id":             lesson.ID,
					"sort":           lesson.Sort,
					"kind":           lesson.Kind,
					"title_th":       strings.TrimSpace(lesson.TitleTH),
					"title_en":       strings.TrimSpace(lesson.TitleEN),
					"body_th":        strings.TrimSpace(lesson.BodyTH),
					"body_en":        strings.TrimSpace(lesson.BodyEN),
					"duration_s":     lesson.DurationS,
					"question_count": lesson.QuestionCount,
					"status":         status,
				})
			}
			completionPct = (done * 100) / len(c.Lessons)
		}
		rows = append(rows, erpwire.Row{
			"id":             c.ID,
			"org_id":         actor.OrgID(),
			"title":          title,
			"title_th":       titleTH,
			"title_en":       titleEN,
			"summary":        summary,
			"track":          c.Track,
			"completion_pct": completionPct,
			"lesson_count":   len(lessonItems),
			"lessons":        lessonItems,
		})
	}
	return applyLocalFilterSlice(rows, q), nil
}

func selectClinicChartsViaRPC(ctx context.Context, reader erpwire.ReadTx, actor erpwire.Actor, q erpwire.Select) (erpwire.Selection, error) {
	raw, err := reader.ReadRPC(ctx, "list_clinic_charts", erpwire.Row{"p_org": actor.OrgID()})
	if err != nil {
		return erpwire.Selection{}, err
	}
	trimmed := strings.TrimSpace(string(raw))
	var charts []struct {
		ID        string `json:"id"`
		HN        string `json:"hn"`
		Access    string `json:"access"`
		LastVisit string `json:"lastVisit"`
	}
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &charts); err != nil {
			return erpwire.Selection{}, err
		}
	}
	rows := make([]erpwire.Row, 0, len(charts))
	for _, ch := range charts {
		rows = append(rows, erpwire.Row{
			"id":             ch.ID,
			"org_id":         actor.OrgID(),
			"patient_name":   ch.HN,
			"visit_date":     ch.LastVisit,
			"status":         ch.Access,
			"soap_note":      "",
			"diagnosis":      "",
			"clinical_notes": "",
			"prescription":   "",
		})
	}
	return applyLocalFilterSlice(rows, q), nil
}

func selectAppointmentsViaRPC(ctx context.Context, reader erpwire.ReadTx, actor erpwire.Actor, q erpwire.Select) (erpwire.Selection, error) {
	now := time.Now().UTC()
	raw, err := reader.ReadRPC(ctx, "clinic_appointment_command", erpwire.Row{
		"p_org":     actor.OrgID(),
		"p_command": "workspace",
		"p_data": map[string]any{
			"from": now.AddDate(0, 0, -7).Format(time.RFC3339),
			"to":   now.AddDate(0, 0, 21).Format(time.RFC3339),
		},
	})
	if err != nil {
		return erpwire.Selection{}, err
	}
	var res struct {
		Appointments []struct {
			ID          string `json:"id"`
			ClientName  string `json:"clientName"`
			StartsAt    string `json:"startsAt"`
			ServiceName string `json:"serviceName"`
			Status      string `json:"status"`
		} `json:"appointments"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &res); err != nil {
			return erpwire.Selection{}, err
		}
	}
	rows := make([]erpwire.Row, 0, len(res.Appointments))
	for _, a := range res.Appointments {
		rows = append(rows, erpwire.Row{
			"id":           a.ID,
			"org_id":       actor.OrgID(),
			"client_name":  a.ClientName,
			"scheduled_at": a.StartsAt,
			"branch_name":  a.ServiceName,
			"status":       a.Status,
		})
	}
	return applyLocalFilterSlice(rows, q), nil
}

func applyLocalFilterSlice(rows []erpwire.Row, q erpwire.Select) erpwire.Selection {
	filtered := make([]erpwire.Row, 0, len(rows))
	for _, row := range rows {
		if matchesPredicates(row, q.Where) {
			filtered = append(filtered, projectLocalColumns(row, q.Columns))
		}
	}
	total := int64(len(filtered))
	offset := max(0, q.Offset)
	if offset > len(filtered) {
		offset = len(filtered)
	}
	end := len(filtered)
	if q.Limit > 0 && offset+q.Limit < end {
		end = offset + q.Limit
	}
	hasMore := end < len(filtered)
	var totalPtr *int64
	if q.Count {
		totalPtr = &total
	}
	return erpwire.Selection{
		Rows:    filtered[offset:end],
		Total:   totalPtr,
		HasMore: hasMore,
	}
}

func matchesPredicates(row erpwire.Row, preds []erpwire.Predicate) bool {
	for _, p := range preds {
		val := strings.ToLower(fmt.Sprint(row[p.Column]))
		want := strings.ToLower(fmt.Sprint(p.Value))
		switch p.Op {
		case erpwire.Equal:
			if row[p.Column] == nil && p.Value == nil {
				continue
			}
			if val != want {
				return false
			}
		case erpwire.ILike, erpwire.Like:
			needle := strings.Trim(want, "%")
			if needle != "" && !strings.Contains(val, needle) {
				return false
			}
		}
	}
	return true
}

func projectLocalColumns(row erpwire.Row, cols []string) erpwire.Row {
	if len(cols) == 0 || (len(cols) == 1 && cols[0] == "*") {
		cloned := make(erpwire.Row, len(row))
		maps.Copy(cloned, row)
		return cloned
	}
	out := make(erpwire.Row, len(cols))
	for _, col := range cols {
		if v, exists := row[col]; exists {
			out[col] = v
		}
	}
	return out
}

func mapColumnsForPG(logicalTable string, spec compatTableSpec, logicalCols []string) []string {
	pgCols := make([]string, 0, len(logicalCols))
	needNotes := false
	needJustification := false
	needID := false
	needReorderMin := false
	for _, col := range logicalCols {
		if (logicalTable == "clients" && (col == "email" || col == "phone")) ||
			(logicalTable == "deals" && col == "owner_name") ||
			((logicalTable == "invoices" || logicalTable == "quotes") && col == "client_name") {
			needNotes = true
		}
		if logicalTable == "requisitions" && col == "requested_by" {
			needJustification = true
		}
		if logicalTable == "inventory_items" {
			switch col {
			case "qty_on_hand", "warehouse_code", "warehouse_name", "expired", "near_expiry", "expiring_lots":
				needID = true
			case "under_reorder", "reorder_min":
				needID = true
				needReorderMin = true
			}
		}
		if logicalTable == "warehouses" && col == "capacity_pct" {
			needID = true
		}
		rule, ok := spec.columns[col]
		if !ok {
			if !slices.Contains(pgCols, col) {
				pgCols = append(pgCols, col)
			}
			continue
		}
		if rule.pgCol != "" && !slices.Contains(pgCols, rule.pgCol) {
			pgCols = append(pgCols, rule.pgCol)
		}
	}
	if needNotes && !slices.Contains(pgCols, "notes") {
		pgCols = append(pgCols, "notes")
	}
	if needJustification && !slices.Contains(pgCols, "justification") {
		pgCols = append(pgCols, "justification")
	}
	if needID && !slices.Contains(pgCols, "id") {
		pgCols = append(pgCols, "id")
	}
	if needReorderMin && !slices.Contains(pgCols, "reorder_min") {
		pgCols = append(pgCols, "reorder_min")
	}
	return pgCols
}

func rewritePredicates(spec compatTableSpec, predicates []erpwire.Predicate) []erpwire.Predicate {
	if len(predicates) == 0 {
		return nil
	}
	out := make([]erpwire.Predicate, 0, len(predicates))
	for _, pred := range predicates {
		rule, ok := spec.columns[pred.Column]
		if !ok {
			out = append(out, pred)
			continue
		}
		if rule.pgCol == "" {
			continue
		}
		mapped := pred
		mapped.Column = rule.pgCol
		out = append(out, mapped)
	}
	return out
}

func rewriteOrders(spec compatTableSpec, orders []erpwire.Order) []erpwire.Order {
	if len(orders) == 0 {
		return nil
	}
	out := make([]erpwire.Order, 0, len(orders))
	for _, ord := range orders {
		rule, ok := spec.columns[ord.Column]
		if !ok {
			out = append(out, ord)
			continue
		}
		if rule.pgCol == "" {
			continue
		}
		mapped := ord
		mapped.Column = rule.pgCol
		out = append(out, mapped)
	}
	return out
}

func prepareWriteRowForPG(
	ctx context.Context,
	tx erpwire.WriteTx,
	actor erpwire.Actor,
	logicalTable string,
	spec compatTableSpec,
	src erpwire.Row,
) (erpwire.Row, error) {
	out := mapWriteRowToPG(logicalTable, spec, src)
	orgID := actor.OrgID()
	if orgID == "" {
		orgID = stringValue(src["org_id"])
	}
	userID := actor.UserID()

	switch logicalTable {
	case "notes":
		delete(out, "updated_at")
		slug, err := generateNoteSlug()
		if err != nil {
			return nil, err
		}
		out["slug"] = slug
		out["kind"] = "note"
		out["visibility"] = "workspace"
		if userID != "" {
			out["author_id"] = userID
			out["updated_by"] = userID
		}
	case "deals":
		stage, prob := normalizeDealStageAndProbability(stringValue(out["stage"]))
		out["stage"] = stage
		if _, hasProb := out["probability"]; !hasProb {
			out["probability"] = prob
		}
		if _, assigned := out["owner"]; !assigned && userID != "" {
			out["owner"] = userID
		}
		if ownerName := strings.TrimSpace(stringValue(src["owner_name"])); ownerName != "" {
			out["notes"] = ownerName
		}
		if stringValue(out["client_id"]) == "" && orgID != "" {
			clientID, err := ensureOrgClientID(ctx, tx, orgID, "", actor.SiteSelection().Site)
			if err != nil {
				return nil, err
			}
			if clientID != "" {
				out["client_id"] = clientID
			}
		}
	case "invoices":
		out["status"] = normalizeInvoiceStatus(stringValue(out["status"]))
		if num := normalizeDraftInvoiceNumber(stringValue(out["number"])); num != "" {
			out["number"] = num
		}
		if _, hasAmount := out["amount_satang"]; !hasAmount {
			if total, ok := src["total_satang"]; ok {
				out["amount_satang"] = total
			}
		}
		clientName := strings.TrimSpace(stringValue(src["client_name"]))
		if clientName != "" {
			out["notes"] = encodeClientNameNote(clientName)
		}
		if stringValue(out["client_id"]) == "" && orgID != "" {
			clientID, err := ensureOrgClientID(ctx, tx, orgID, clientName, actor.SiteSelection().Site)
			if err != nil {
				return nil, err
			}
			if clientID != "" {
				out["client_id"] = clientID
			}
		}
	case "products":
		if _, has := out["type"]; !has {
			out["type"] = "goods"
		}
		if _, has := out["is_stockable"]; !has {
			out["is_stockable"] = true
		}
		if unit := strings.TrimSpace(stringValue(out["unit"])); unit == "" {
			out["unit"] = "piece"
		}
	case "vendors":
		taxID := strings.TrimSpace(stringValue(out["tax_id"]))
		if taxID == "" || strings.HasPrefix(taxID, "x") || strings.HasPrefix(taxID, "X") || strings.HasPrefix(taxID, "*") {
			delete(out, "tax_id")
		}
	case "org_units":
		if strings.TrimSpace(stringValue(out["name_th"])) == "" {
			if name := strings.TrimSpace(stringValue(out["name"])); name != "" {
				out["name_th"] = name
			}
		}
		if strings.TrimSpace(stringValue(out["parent_id"])) == "" {
			delete(out, "parent_id")
		}
	}
	return out, nil
}

func mapWriteRowToPG(logicalTable string, spec compatTableSpec, src erpwire.Row) erpwire.Row {
	out := make(erpwire.Row, len(src))
	if logicalTable == "clients" {
		email, _ := src["email"].(string)
		phone, _ := src["phone"].(string)
		if encoded := encodeClientContactNotes(email, phone); encoded != "" {
			out["notes"] = encoded
		}
	}
	for key, val := range src {
		rule, ok := spec.columns[key]
		if !ok {
			out[key] = val
			continue
		}
		if rule.pgCol == "" {
			continue
		}
		out[rule.pgCol] = val
	}
	return out
}

// ensureOrgClientID finds the named client or creates it at site, the actor's selected branch.
// Like every native create it stamps that site itself: the CRM guard cannot derive it for an
// unbound owner and refuses a shared row while a branch choice is saved.
func ensureOrgClientID(ctx context.Context, tx erpwire.WriteTx, orgID, preferredName, site string) (string, error) {
	if tx == nil || orgID == "" {
		return "", nil
	}
	sel, err := tx.Select(ctx, erpwire.Select{
		Table:   "clients",
		Columns: []string{"id", "name"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Limit:   100,
	})
	if err != nil {
		return "", err
	}
	preferred := strings.TrimSpace(preferredName)
	for _, row := range sel.Rows {
		id := stringValue(row["id"])
		if id == "" {
			continue
		}
		if preferred != "" && strings.EqualFold(strings.TrimSpace(stringValue(row["name"])), preferred) {
			return id, nil
		}
	}
	if preferred == "" {
		for _, row := range sel.Rows {
			if id := stringValue(row["id"]); id != "" {
				return id, nil
			}
		}
	}
	name := preferred
	if name == "" {
		name = "General"
	}
	row := erpwire.Row{"org_id": orgID, "name": name}
	if site != "" {
		row["site_code"] = site
	}
	inserted, err := tx.Insert(ctx, erpwire.Insert{
		Table:     "clients",
		Rows:      []erpwire.Row{row},
		Returning: []string{"id"},
	})
	if err != nil {
		return "", err
	}
	if len(inserted) == 0 {
		return "", nil
	}
	id := stringValue(inserted[0]["id"])
	if id == "" {
		return "", errors.New("pg_compat_store: created client missing id")
	}
	return id, nil
}

func generateNoteSlug() (string, error) {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "note-" + hex.EncodeToString(raw[:]), nil
}

func normalizeDealStageAndProbability(raw string) (string, int) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "lead":
		return "lead", 20
	case "contacted":
		return "contacted", 30
	case "discovery", "qualified":
		return "discovery", 40
	case "proposal":
		return "proposal", 60
	case "negotiation":
		return "negotiation", 80
	case "won":
		return "won", 100
	case "lost":
		return "lost", 0
	default:
		return "lead", 20
	}
}

func normalizeInvoiceStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "draft", "sent", "partially_paid", "paid", "overdue", "cancelled":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		// PG trigger private.guard_invoice_issue() requires new invoices to start as draft.
		return "draft"
	}
}

func normalizeDraftInvoiceNumber(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// PG trigger private.guard_invoice_issue() reserves INV-/TX-/ABB- series for the issue command.
	if invoiceReservedSeriesPattern.MatchString(trimmed) {
		return "DRAFT-" + trimmed
	}
	return trimmed
}

func asRowMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case erpwire.Row:
		return map[string]any(m)
	}
	return nil
}

func int64Value(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case float64:
		return int64(math.Round(n))
	case json.Number:
		if parsed, err := n.Int64(); err == nil {
			return parsed
		}
		if parsed, err := n.Float64(); err == nil {
			return int64(math.Round(parsed))
		}
	}
	return 0
}

func numericFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case int32:
		return float64(n)
	case json.Number:
		if f, err := n.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return f
		}
	}
	return 0
}

func stringValue(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func projectRowFromPG(logicalTable string, spec compatTableSpec, logicalCols []string, pgRow erpwire.Row, fallbackInput erpwire.Row) erpwire.Row {
	out := make(erpwire.Row, len(logicalCols))
	var packedEmail, packedPhone string
	if logicalTable == "clients" {
		if rawNotes, ok := pgRow["notes"].(string); ok {
			packedEmail, packedPhone = decodeClientContactNotes(rawNotes)
		}
	}
	for _, col := range logicalCols {
		switch logicalTable {
		case "clients":
			if col == "email" {
				out[col] = packedEmail
				continue
			}
			if col == "phone" {
				out[col] = packedPhone
				continue
			}
			if col == "period" && fallbackInput != nil {
				if p, ok := fallbackInput["period"].(string); ok && p != "" {
					out[col] = p
					continue
				}
			}
		case "deals":
			if col == "owner_name" {
				if n, ok := pgRow["notes"].(string); ok && n != "" {
					out[col] = n
					continue
				}
				if fallbackInput != nil {
					if ownerName, ok := fallbackInput["owner_name"].(string); ok && ownerName != "" {
						out[col] = ownerName
						continue
					}
				}
			}
		case "invoices", "quotes":
			if col == "client_name" {
				if n, ok := pgRow["notes"].(string); ok {
					if name := decodeClientNameNote(n); name != "" {
						out[col] = name
						continue
					}
				}
				if fallbackInput != nil {
					if clientName, ok := fallbackInput["client_name"].(string); ok && clientName != "" {
						out[col] = clientName
						continue
					}
				}
			}
		case "requisitions":
			if col == "requested_by" {
				if fallbackInput != nil {
					if reqBy, ok := fallbackInput["requested_by"].(string); ok && reqBy != "" {
						out[col] = reqBy
						continue
					}
				}
				if j, ok := pgRow["justification"].(string); ok && j != "" && j != "Submitted via obserp" {
					out[col] = j
					continue
				}
			}
		}
		rule, ok := spec.columns[col]
		if !ok {
			if v, exists := pgRow[col]; exists {
				out[col] = v
			}
			continue
		}
		if rule.pgCol != "" {
			if val, exists := pgRow[rule.pgCol]; exists && val != nil {
				out[col] = val
				continue
			}
		} else if fallbackInput != nil {
			if v, exists := fallbackInput[col]; exists && v != nil {
				out[col] = v
				continue
			}
		}
		if rule.zeroValue != nil {
			out[col] = rule.zeroValue()
		} else {
			out[col] = nil
		}
	}
	return out
}

func encodeClientNameNote(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	return invoiceClientNotesPrefix + trimmed
}

func decodeClientNameNote(notes string) string {
	raw, ok := strings.CutPrefix(notes, invoiceClientNotesPrefix)
	if !ok {
		return ""
	}
	return strings.TrimSpace(raw)
}

func encodeClientContactNotes(email, phone string) string {
	email = strings.TrimSpace(email)
	phone = strings.TrimSpace(phone)
	if email == "" && phone == "" {
		return ""
	}
	payload, err := json.Marshal(struct {
		Email string `json:"email,omitempty"`
		Phone string `json:"phone,omitempty"`
	}{
		Email: email,
		Phone: phone,
	})
	if err != nil {
		return ""
	}
	return clientContactNotesPrefix + string(payload)
}

func decodeClientContactNotes(notes string) (string, string) {
	raw, ok := strings.CutPrefix(notes, clientContactNotesPrefix)
	if !ok {
		return "", ""
	}
	var payload struct {
		Email string `json:"email"`
		Phone string `json:"phone"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return "", ""
	}
	return payload.Email, payload.Phone
}

func rewriteReadRPCArgs(name string, args erpwire.Row) erpwire.Row {
	if args == nil {
		return nil
	}
	cloned := make(erpwire.Row, len(args))
	maps.Copy(cloned, args)
	if name == "customer_segments_overview" {
		if _, hasShort := cloned["p_org"]; !hasShort {
			if orgID, hasLong := cloned["p_org_id"]; hasLong {
				cloned["p_org"] = orgID
				delete(cloned, "p_org_id")
			}
		}
	}
	return cloned
}

var (
	_ erpwire.Store   = (*pgCompatStore)(nil)
	_ erpwire.ReadTx  = (*compatReadTx)(nil)
	_ erpwire.WriteTx = (*compatWriteTx)(nil)
)
