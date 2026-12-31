package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/Boom-Vitt/obserp/internal/modules/ops"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
)

type recordingStore struct {
	lastSelect      erpwire.Select
	lastInsert      erpwire.Insert
	lastRPCName     string
	lastRPCArgs     erpwire.Row
	lastCommandName string
	lastCommandArgs erpwire.Row
	rpcResponse     json.RawMessage
	commandResponse json.RawMessage
	selectRows      []erpwire.Row
	insertRows      []erpwire.Row
}

func (s *recordingStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&recordingTx{s: s})
}

func (s *recordingStore) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return fn(&recordingTx{s: s})
}

type recordingTx struct{ s *recordingStore }

func (tx *recordingTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	tx.s.lastSelect = q
	total := int64(len(tx.s.selectRows))
	return erpwire.Selection{Rows: tx.s.selectRows, Total: &total}, nil
}

func (tx *recordingTx) ReadRPC(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	tx.s.lastRPCName = name
	tx.s.lastRPCArgs = args
	if len(tx.s.rpcResponse) > 0 {
		return tx.s.rpcResponse, nil
	}
	return json.RawMessage(`{}`), nil
}

func (tx *recordingTx) Command(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	tx.s.lastCommandName = name
	tx.s.lastCommandArgs = args
	if len(tx.s.commandResponse) > 0 {
		return tx.s.commandResponse, nil
	}
	return json.RawMessage(`{}`), nil
}

func (tx *recordingTx) Insert(_ context.Context, ins erpwire.Insert) ([]erpwire.Row, error) {
	tx.s.lastInsert = ins
	return tx.s.insertRows, nil
}

func (tx *recordingTx) Update(_ context.Context, _ string, _ erpwire.Row, _ []erpwire.Predicate, _ []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *recordingTx) Delete(_ context.Context, _ string, _ []erpwire.Predicate, _ []string) ([]erpwire.Row, error) {
	return nil, nil
}

func compatTestActor(t *testing.T, now time.Time, permissions ...string) erpwire.Actor {
	t.Helper()
	actor, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID:      "11111111-1111-4111-8111-111111111111",
			OrgID:       "22222222-2222-4222-8222-222222222222",
			Role:        erpwire.Owner,
			Permissions: permissions,
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return actor
}

func TestPGCompatStoreTranslationAllTablesAndReadRPC(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 25, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	ctx := context.Background()

	rec := &recordingStore{}
	compat := newPGCompatStore(rec)

	expectedPGTable := map[string]string{
		"clients":           "clients",
		"deals":             "deals",
		"telesale_calls":    "telesale_calls",
		"pos_orders":        "invoices",
		"appointments":      "clinic_appointments",
		"clinic_encounters": "clinic_visit_notes",
		"invoices":          "invoices",
		"quotes":            "quotes",
		"purchases":         "purchase_orders",
		"vendors":           "vendors",
		"expenses":          "expense_claims",
		"finance_ledger":    "journal_entries",
		"inventory_items":   "erp_inventory_item_directory",
		"products":          "products",
		"warehouses":        "warehouses",
		"requisitions":      "purchase_requisitions",
		"employees":         "erp_hr_employee_directory",
		"payroll_runs":      "payroll_run_totals",
		"org_units":         "org_departments",
		"chat_messages":     "chat_messages",
		"notes":             "knowledge_notes",
		"drive_files":       "drive_files",
		"meetings":          "video_meetings",
		"learn_modules":     "learning_courses",
		"network_peers":     "network_devices",
		"leave_requests":    "hr_leave_requests",
	}
	if len(compatTableRegistry) != len(expectedPGTable) {
		t.Fatalf("compatTableRegistry has %d tables, expected %d", len(compatTableRegistry), len(expectedPGTable))
	}

	rpcBackedTables := map[string]struct {
		rpcName  string
		response string
	}{
		"learn_modules": {
			rpcName:  "learning_catalog",
			response: `{"courses":[{"id":"c1","track":"finance","title_th":"หลักสูตรบัญชี","lessons":[{"progress":{"status":"completed"}},{"progress":{"status":"started"}}]}]}`,
		},
		"clinic_encounters": {
			rpcName:  "list_clinic_charts",
			response: `[{"id":"h1","hn":"HN-001","access":"care_team"}]`,
		},
		"appointments": {
			rpcName:  "clinic_appointment_command",
			response: `{"appointments":[{"id":"a1","clientName":"Siam Clinic Client","startsAt":"2026-11-25T09:00:00Z","serviceName":"Dental Check","status":"scheduled"}]}`,
		},
	}

	// Verify every mapped table translates columns/RPCs and projects logical rows.
	for logicalTable, wantPGTable := range expectedPGTable {
		spec := compatTableRegistry[logicalTable]
		if spec.pgTable != wantPGTable {
			t.Fatalf("%s pgTable=%q want %q", logicalTable, spec.pgTable, wantPGTable)
		}
		if rpcSpec, isRPC := rpcBackedTables[logicalTable]; isRPC {
			rec.rpcResponse = json.RawMessage(rpcSpec.response)
			var sel erpwire.Selection
			err := compat.Read(ctx, actor, func(tx erpwire.ReadTx) error {
				var qErr error
				sel, qErr = tx.Select(ctx, erpwire.Select{
					Table:   logicalTable,
					Columns: spec.orderedLogical,
					Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
					Count:   true,
				})
				return qErr
			})
			rec.rpcResponse = nil
			if err != nil {
				t.Fatalf("%s RPC-backed select failed: %v", logicalTable, err)
			}
			if rec.lastRPCName != rpcSpec.rpcName {
				t.Fatalf("%s dispatched RPC %q, want %q", logicalTable, rec.lastRPCName, rpcSpec.rpcName)
			}
			if len(sel.Rows) != 1 || sel.Total == nil || *sel.Total != 1 {
				t.Fatalf("%s projected %d rows (total=%v)", logicalTable, len(sel.Rows), sel.Total)
			}
			for _, lcol := range spec.orderedLogical {
				if _, exists := sel.Rows[0][lcol]; !exists {
					t.Fatalf("%s missing projected logical column %q", logicalTable, lcol)
				}
			}
			continue
		}

		pgRow := erpwire.Row{}
		for _, rule := range spec.columns {
			if rule.pgCol == "" {
				continue
			}
			if rule.pgCol == "subtotal_satang" || rule.pgCol == "total_satang" || rule.pgCol == "list_price_satang" || rule.pgCol == "amount_satang" || rule.pgCol == "value_satang" {
				pgRow[rule.pgCol] = json.Number("123400")
			} else if strings.HasSuffix(rule.pgCol, "_days") || rule.pgCol == "reorder_min" {
				pgRow[rule.pgCol] = json.Number("30")
			} else {
				pgRow[rule.pgCol] = "val-" + rule.pgCol
			}
		}
		if logicalTable == "clients" {
			pgRow["notes"] = encodeClientContactNotes("ap@siam.co.th", "02-555-0100")
		}
		rec.selectRows = []erpwire.Row{pgRow}

		var sel erpwire.Selection
		err := compat.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			var qErr error
			sel, qErr = tx.Select(ctx, erpwire.Select{
				Table:   logicalTable,
				Columns: spec.orderedLogical,
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
			})
			return qErr
		})
		if err != nil {
			t.Fatalf("%s select failed: %v", logicalTable, err)
		}
		if rec.lastSelect.Table != wantPGTable {
			t.Fatalf("%s forwarded table=%q want %q", logicalTable, rec.lastSelect.Table, wantPGTable)
		}
		// Ensure zero duplicate columns were forwarded to PG.
		seen := make(map[string]struct{}, len(rec.lastSelect.Columns))
		for _, col := range rec.lastSelect.Columns {
			if col == "" {
				t.Fatalf("%s forwarded empty PG column", logicalTable)
			}
			if _, dup := seen[col]; dup {
				t.Fatalf("%s forwarded duplicate PG column %q in %v", logicalTable, col, rec.lastSelect.Columns)
			}
			seen[col] = struct{}{}
		}
		if len(sel.Rows) != 1 {
			t.Fatalf("%s projected %d rows", logicalTable, len(sel.Rows))
		}
		for _, lcol := range spec.orderedLogical {
			if _, exists := sel.Rows[0][lcol]; !exists {
				t.Fatalf("%s missing projected logical column %q", logicalTable, lcol)
			}
		}
		if logicalTable == "clients" {
			if sel.Rows[0]["email"] != "ap@siam.co.th" || sel.Rows[0]["phone"] != "02-555-0100" || sel.Rows[0]["period"] != "all" {
				t.Fatalf("unexpected clients projection: %+v", sel.Rows[0])
			}
		}
		if logicalTable == "invoices" {
			if n, ok := sel.Rows[0]["net_satang"].(json.Number); !ok || n != json.Number("123400") {
				t.Fatalf("invoices net_satang lost exact json.Number type: %#v", sel.Rows[0]["net_satang"])
			}
		}
	}

	// Apply the Bangkok creation month before pagination while preserving scope and search.
	err := compat.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		_, sErr := tx.Select(ctx, erpwire.Select{
			Table:   "clients",
			Columns: []string{"id", "org_id", "name", "email", "phone", "period", "lifetime_satang"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "period", Op: erpwire.Equal, Value: "this_month"},
				{Column: "name", Op: erpwire.ILike, Value: "%Siam%"},
			},
			Order: []erpwire.Order{{Column: "period"}, {Column: "name"}},
		})
		return sErr
	})
	if err != nil {
		t.Fatalf("clients filtered select failed: %v", err)
	}
	current := time.Now().In(bangkokTime)
	start := time.Date(current.Year(), current.Month(), 1, 0, 0, 0, 0, bangkokTime)
	wantWhere := []erpwire.Predicate{
		{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
		{Column: "name", Op: erpwire.ILike, Value: "%Siam%"},
		{Column: "created_at", Op: erpwire.GreaterEqual, Value: start.Format(time.RFC3339)},
		{Column: "created_at", Op: erpwire.Less, Value: start.AddDate(0, 1, 0).Format(time.RFC3339)},
	}
	if !reflect.DeepEqual(rec.lastSelect.Where, wantWhere) {
		t.Fatalf("clients Where=%+v want %+v", rec.lastSelect.Where, wantWhere)
	}
	wantOrder := []erpwire.Order{{Column: "name"}}
	if !reflect.DeepEqual(rec.lastSelect.Order, wantOrder) {
		t.Fatalf("clients Order=%+v want %+v", rec.lastSelect.Order, wantOrder)
	}

	err = compat.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		_, err := tx.Select(ctx, erpwire.Select{Table: "clients", Where: []erpwire.Predicate{
			{Column: "period", Op: erpwire.Equal, Value: "unknown"},
		}})
		return err
	})
	if err != erpwire.ErrBadArguments {
		t.Fatalf("unsupported client period returned %v", err)
	}

	// Verify finance_ledger order rewrite and deduplicated id+doc_no -> id.
	err = compat.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		_, sErr := tx.Select(ctx, erpwire.Select{
			Table:   "finance_ledger",
			Columns: []string{"id", "org_id", "doc_no", "posted_at", "account_code", "description"},
			Order:   []erpwire.Order{{Column: "posted_at", Descending: true}, {Column: "id"}},
		})
		return sErr
	})
	if err != nil {
		t.Fatalf("finance_ledger select failed: %v", err)
	}
	if !slices.Equal(rec.lastSelect.Columns, []string{"id", "org_id", "entry_date", "memo"}) {
		t.Fatalf("finance_ledger cols=%v", rec.lastSelect.Columns)
	}
	if !reflect.DeepEqual(rec.lastSelect.Order, []erpwire.Order{{Column: "entry_date", Descending: true}, {Column: "id"}}) {
		t.Fatalf("finance_ledger order=%+v", rec.lastSelect.Order)
	}

	// Verify clients Insert packs email/phone into notes and projects back.
	rec.insertRows = []erpwire.Row{{
		"id":     "c0000000-0000-4000-8000-000000000099",
		"org_id": actor.OrgID(),
		"name":   "Thai Roasters",
		"notes":  encodeClientContactNotes("orders@roast.th", "081-000-1111"),
	}}
	var inserted []erpwire.Row
	err = compat.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		var iErr error
		inserted, iErr = tx.Insert(ctx, erpwire.Insert{
			Table: "clients",
			Rows: []erpwire.Row{{
				"org_id": actor.OrgID(),
				"name":   "Thai Roasters",
				"email":  "orders@roast.th",
				"phone":  "081-000-1111",
				"period": "this_month",
			}},
			Returning: []string{"id", "org_id", "name", "email", "phone", "period", "lifetime_satang"},
		})
		return iErr
	})
	if err != nil {
		t.Fatalf("clients insert failed: %v", err)
	}
	if _, hasPeriod := rec.lastInsert.Rows[0]["period"]; hasPeriod {
		t.Fatalf("virtual period leaked into PG insert row: %+v", rec.lastInsert.Rows[0])
	}
	if !slices.Equal(rec.lastInsert.Returning, []string{"id", "org_id", "name", "notes"}) {
		t.Fatalf("clients insert returning=%v", rec.lastInsert.Returning)
	}
	if len(inserted) != 1 || inserted[0]["email"] != "orders@roast.th" || inserted[0]["phone"] != "081-000-1111" || inserted[0]["period"] != "this_month" {
		t.Fatalf("clients insert projection=%+v", inserted)
	}

	if got := normalizeDraftInvoiceNumber("INV-2026-0901"); got != "DRAFT-INV-2026-0901" {
		t.Fatalf("normalizeDraftInvoiceNumber(INV-2026-0901)=%q want DRAFT-INV-2026-0901", got)
	}
	if got := normalizeDraftInvoiceNumber("DRAFT-CUSTOM-1"); got != "DRAFT-CUSTOM-1" {
		t.Fatalf("normalizeDraftInvoiceNumber(DRAFT-CUSTOM-1)=%q want DRAFT-CUSTOM-1", got)
	}

	// Verify expenses Insert keeps the receipt of the claim capture_expense_claim just created, and projects real claim_no + input satang amounts.
	rec.commandResponse = json.RawMessage(`[{"claim_id":"e0000000-0000-4000-8000-000000000001","claim_number":"EXP-2026-001","created":true}]`)
	var expenseRows []erpwire.Row
	err = compat.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		var iErr error
		expenseRows, iErr = tx.Insert(ctx, erpwire.Insert{
			Table: "expenses",
			Rows: []erpwire.Row{{
				"claim_no":        "EXP-REQ-1",
				"category":        "Travel",
				"status":          "pending",
				"subtotal_satang": int64(50000),
				"vat_satang":      int64(3500),
				"wht_satang":      int64(0),
				"net_satang":      int64(53500),
			}},
		})
		return iErr
	})
	if err != nil {
		t.Fatalf("expenses insert failed: %v", err)
	}
	if rec.lastCommandName != "save_expense_receipt" {
		t.Fatalf("expenses command=%q want save_expense_receipt", rec.lastCommandName)
	}
	if rec.lastCommandArgs["p_org_id"] != actor.OrgID() || rec.lastCommandArgs["p_claim_id"] != "e0000000-0000-4000-8000-000000000001" || rec.lastCommandArgs["p_category"] != "Travel" || rec.lastCommandArgs["p_document_no"] != "EXP-REQ-1" || rec.lastCommandArgs["p_amount_satang"] != int64(53500) {
		t.Fatalf("expenses command args=%+v", rec.lastCommandArgs)
	}
	if len(expenseRows) != 1 || expenseRows[0]["claim_no"] != "EXP-2026-001" || expenseRows[0]["status"] != "draft" || expenseRows[0]["net_satang"] != int64(53500) {
		t.Fatalf("expenses insert projection=%+v", expenseRows)
	}

	// Verify requisitions Insert dispatches save_purchase_requisition with all 7 arguments + valid JSON array p_lines.
	rec.commandResponse = json.RawMessage(`"f0000000-0000-4000-8000-000000000002"`)
	rec.selectRows = []erpwire.Row{{
		"id":            "f0000000-0000-4000-8000-000000000002",
		"org_id":        actor.OrgID(),
		"number":        "PR-2026-001",
		"title":         "Engineering",
		"status":        "draft",
		"justification": "Somchai",
	}}
	var reqRows []erpwire.Row
	err = compat.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		var iErr error
		reqRows, iErr = tx.Insert(ctx, erpwire.Insert{
			Table: "requisitions",
			Rows: []erpwire.Row{{
				"req_no":       "REQ-01",
				"department":   "Engineering",
				"requested_by": "Somchai",
			}},
		})
		return iErr
	})
	rec.commandResponse = nil
	rec.selectRows = nil
	if err != nil {
		t.Fatalf("requisitions insert failed: %v", err)
	}
	if rec.lastCommandName != "save_purchase_requisition" {
		t.Fatalf("requisitions command=%q want save_purchase_requisition", rec.lastCommandName)
	}
	if len(rec.lastCommandArgs) != 7 || rec.lastCommandArgs["p_org_id"] != actor.OrgID() || rec.lastCommandArgs["p_title"] != "Engineering" {
		t.Fatalf("requisitions command args=%+v", rec.lastCommandArgs)
	}
	linesRaw, ok := rec.lastCommandArgs["p_lines"].(json.RawMessage)
	if !ok || !strings.HasPrefix(string(linesRaw), "[") || !json.Valid(linesRaw) {
		t.Fatalf("requisitions p_lines not valid JSON array json.RawMessage: %#v", rec.lastCommandArgs["p_lines"])
	}
	if len(reqRows) != 1 || reqRows[0]["req_no"] != "PR-2026-001" || reqRows[0]["requested_by"] != "Somchai" {
		t.Fatalf("requisitions insert projection=%+v", reqRows)
	}

	// Verify ReadRPC rewrites customer_segments_overview p_org_id -> p_org without mutating caller map.
	callerArgs := erpwire.Row{"p_org_id": actor.OrgID()}
	err = compat.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		_, rErr := tx.ReadRPC(ctx, "customer_segments_overview", callerArgs)
		return rErr
	})
	if err != nil {
		t.Fatalf("customer_segments_overview ReadRPC failed: %v", err)
	}
	if rec.lastRPCArgs["p_org"] != actor.OrgID() || rec.lastRPCArgs["p_org_id"] != nil {
		t.Fatalf("rewritten RPC args=%+v", rec.lastRPCArgs)
	}
	if callerArgs["p_org_id"] != actor.OrgID() || callerArgs["p_org"] != nil {
		t.Fatalf("caller RPC args mutated: %+v", callerArgs)
	}

	// Verify unmapped tables (e.g., mobile_sync_devices) pass through unmodified.
	err = compat.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		_, uErr := tx.Select(ctx, erpwire.Select{
			Table:   "mobile_sync_devices",
			Columns: []string{"device_id", "org_id"},
			Limit:   1,
		})
		return uErr
	})
	if err != nil || rec.lastSelect.Table != "mobile_sync_devices" || !slices.Equal(rec.lastSelect.Columns, []string{"device_id", "org_id"}) {
		t.Fatalf("unmapped passthrough altered: err=%v sel=%+v", err, rec.lastSelect)
	}
}

func TestPGCompatStoreOnMigratedPostgres(t *testing.T) {
	t.Parallel()
	env := testEnv()
	pgBin := os.Getenv("OBSERP_PG_BIN")
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if pgBin == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to test obserpd against migrated PostgreSQL")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}

	tdb := useTestDatabase(t)
	env.PublicOrigin = ""
	env.AllowSignup = "1"
	env.MFAOptional = "1"

	pgData := tdb.dataDir

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	adminURLNoSSL := strings.TrimSuffix(tdb.adminURL, "?sslmode=disable")
	preferPool, err := openLoopbackPool(ctx, adminURLNoSSL)
	if err != nil {
		t.Fatalf("openLoopbackPool without sslmode=disable failed: %v", err)
	}
	preferPool.Close()

	adminURL := adminURLNoSSL + "?sslmode=disable"
	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	jwtSecret, err := bundle.ReadLocalJWTSecret(pgData)
	if err != nil {
		t.Fatalf("ReadLocalJWTSecret: %v", err)
	}

	userID := uuid.NewString()
	orgID := uuid.NewString()
	sessionID := uuid.NewString()
	email := "compat-owner@creamledger.test"
	password := "Compat-Sovereign-Pass-2026!"
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}

	for _, seed := range []struct {
		query string
		args  []any
	}{
		{
			`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			 VALUES ($1::uuid, $2, $3, now(), '{"segment":"individual"}'::jsonb)`,
			[]any{userID, email, passHash},
		},
		{
			`INSERT INTO auth.sessions (id, user_id, aal, not_after, created_at, updated_at)
			 VALUES ($1::uuid, $2::uuid, 'aal1', now() + interval '1 hour', now(), now())`,
			[]any{sessionID, userID},
		},
		{
			`INSERT INTO public.organizations (id, name, slug)
			 VALUES ($1::uuid, 'Compat Test Co', 'compat-' || $1)`,
			[]any{orgID},
		},
		{
			`INSERT INTO public.memberships (org_id, user_id, role)
			 VALUES ($1::uuid, $2::uuid, 'owner')`,
			[]any{orgID, userID},
		},
		{
			`INSERT INTO public.org_settings (org_id, tax_status, vat_rate_bps)
			 VALUES ($1::uuid, 'registered', 700)
			 ON CONFLICT (org_id) DO UPDATE SET tax_status = 'registered', vat_rate_bps = 700`,
			[]any{orgID},
		},
		{
			`WITH boundary AS (SELECT date_trunc('month', now() AT TIME ZONE 'Asia/Bangkok') AT TIME ZONE 'Asia/Bangkok' AS start_at)
			 INSERT INTO public.clients (org_id, name, notes, created_at)
			 SELECT $1::uuid, 'Acme Bangkok Co.', $2, start_at FROM boundary
			 UNION ALL SELECT $1::uuid, 'Before midnight', NULL, start_at - interval '1 microsecond' FROM boundary`,
			[]any{orgID, encodeClientContactNotes("billing@acmebkk.th", "02-123-4567")},
		},
		{
			`INSERT INTO public.payroll_runs (id, org_id, kind, period_month, pay_date, social_security_bps, social_security_cap_satang)
			 VALUES ('7a1a0000-0000-4000-8000-000000000010'::uuid, $1::uuid, 'regular', '2026-10-01', '2026-10-23', 500, 75000),
			        ('7a1a0000-0000-4000-8000-000000000011'::uuid, $1::uuid, 'regular', '2026-11-01', '2026-11-25', 500, 75000)`,
			[]any{orgID},
		},
		{
			`INSERT INTO public.payroll_payslips (org_id, run_id, employee_id, employee_name, lines, gross_satang, deduction_satang, net_satang, employer_satang)
			 VALUES ($1::uuid, '7a1a0000-0000-4000-8000-000000000011'::uuid, $2::uuid, 'Compat Owner',
			   '[{"type":"earning","code":"salary","label":"","amountSatang":3000000},{"type":"deduction","code":"social_security","label":"","amountSatang":75000},{"type":"deduction","code":"withholding_tax","label":"","amountSatang":20000}]'::jsonb,
			   3000000, 95000, 2905000, 75000)`,
			[]any{orgID, userID},
		},
		{
			// Approved after its payslip is in, so the owner's own payslip shows on /self-service (approved and posted runs only).
			`UPDATE public.payroll_runs SET status = 'approved', approved_at = now()
			 WHERE org_id = $1::uuid AND id = '7a1a0000-0000-4000-8000-000000000011'::uuid`,
			[]any{orgID},
		},
		{
			`INSERT INTO public.vendors (id, org_id, name) VALUES ('7a1a0000-0000-4000-8000-000000000030'::uuid, $1::uuid, 'Compat Paper Co.')`,
			[]any{orgID},
		},
		{
			`INSERT INTO public.purchase_orders (id, org_id, number, vendor_id)
			 VALUES ('7a1a0000-0000-4000-8000-000000000031'::uuid, $1::uuid, 'PO-COMPAT-1', '7a1a0000-0000-4000-8000-000000000030'::uuid)`,
			[]any{orgID},
		},
		{
			`INSERT INTO public.purchase_order_items (org_id, purchase_order_id, description, quantity, unit_cost_satang)
			 VALUES ($1::uuid, '7a1a0000-0000-4000-8000-000000000031'::uuid, 'A4 paper', 2.5, 1999),
			        ($1::uuid, '7a1a0000-0000-4000-8000-000000000031'::uuid, 'Toner', 1, 150000)`,
			[]any{orgID},
		},
		{
			// One person on the staff list with an HR record: /api/v2/ops/hr shows the department and position.
			`INSERT INTO public.hr_ssf_employees (id, org_id, employee_code, full_name, ssf_number, hire_date)
			 VALUES ('7a1a0000-0000-4000-8000-000000000020'::uuid, $1::uuid, 'HDG-001', 'Compat Nurse', '0000000000001', '2026-01-05')`,
			[]any{orgID},
		},
		{
			`INSERT INTO public.hr_employee_records (org_id, employee_id, position, department)
			 VALUES ($1::uuid, '7a1a0000-0000-4000-8000-000000000020'::uuid, 'พยาบาลวิชาชีพ', 'ผู้ป่วยใน')`,
			[]any{orgID},
		},
	} {
		if _, err := adminPool.Exec(ctx, seed.query, seed.args...); err != nil {
			t.Fatalf("seed migrated database: %v", err)
		}
	}
	// Only the issue and payment commands make an invoice paid, so this one is seeded with triggers off.
	invoiceTx, err := adminPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invoiceTx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		t.Fatalf("seed invoices: %v", err)
	}
	if _, err := invoiceTx.Exec(ctx, `INSERT INTO public.invoices (org_id, client_id, number, status, amount_satang)
		SELECT c.org_id, c.id, v.n, v.s::public.invoice_status, v.a
		FROM public.clients c, (VALUES ('INV-COMPAT-PAID', 'paid', 250000), ('INV-COMPAT-DRAFT', 'draft', 999)) v(n, s, a)
		WHERE c.org_id = $1::uuid AND c.name = 'Acme Bangkok Co.'`, orgID); err != nil {
		t.Fatalf("seed invoices: %v", err)
	}
	if err := invoiceTx.Commit(ctx); err != nil {
		t.Fatalf("seed invoices: %v", err)
	}

	// Match stack-level optional-MFA mode (as in OIDC/E2E stacks) before testing pre-MFA read,
	// then verify enrolling a TOTP factor still forces 403 step_up_required at AAL1.
	if _, err := adminPool.Exec(ctx, `UPDATE private.authentication_policy SET totp_required = false WHERE singleton`); err != nil {
		t.Fatalf("configure optional auth policy: %v", err)
	}

	env.Hospital = "1"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		Env:             env,
		CookieMasterKey: testDaemonKey(21),
	}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	svc, err := nativeauth.NewService(nativeauth.ServiceConfig{
		Store:    rt.authStore,
		HS256Key: jwtSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	aal1Token, err := svc.MintAccessJWT(
		nativeauth.UserRecord{ID: userID, Email: email},
		nativeauth.SessionRecord{ID: sessionID, UserID: userID, AAL: erpwire.AAL1},
	)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Without an enrolled MFA factor, AAL1 JWT reads GET /api/v2/commercial/clients cleanly.
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v2/commercial/clients?period=this_month", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+aal1Token)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), "Acme Bangkok Co.") || !strings.Contains(string(bodyBytes), "billing@acmebkk.th") ||
		!strings.Contains(string(bodyBytes), `"period":"this_month"`) || strings.Contains(string(bodyBytes), "Before midnight") || strings.Contains(string(bodyBytes), "created_at") {
		t.Fatalf("GET /api/v2/commercial/clients without MFA failed: code=%d body=%s", res.StatusCode, bodyBytes)
	}

	aclReq, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v2/workspace/acl", nil)
	if err != nil {
		t.Fatal(err)
	}
	aclReq.Header.Set("Authorization", "Bearer "+aal1Token)
	aclRes, err := client.Do(aclReq)
	if err != nil {
		t.Fatal(err)
	}
	aclBody := readAllClose(t, aclRes)
	var acl struct {
		Data struct {
			Members []struct {
				ID       string
				BaseRole string `json:"base_role"`
			}
			Roles []struct{ Key string }
		}
	}
	if err := json.Unmarshal(aclBody, &acl); err != nil || aclRes.StatusCode != http.StatusOK ||
		len(acl.Data.Members) != 1 || acl.Data.Members[0].ID != userID || acl.Data.Members[0].BaseRole != "owner" ||
		len(acl.Data.Roles) < 3 || acl.Data.Roles[2].Key != "technology_ops" {
		t.Fatalf("unexpected workspace ACL: status=%d body=%s", aclRes.StatusCode, aclBody)
	}

	// Verify CRM ReadRPC (customer_segments_overview p_org_id -> p_org) also works against real PostgreSQL.
	crmReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v2/commercial/crm", nil)
	crmReq.Header.Set("Authorization", "Bearer "+aal1Token)
	crmRes, err := client.Do(crmReq)
	if err != nil {
		t.Fatal(err)
	}
	crmBody := readAllClose(t, crmRes)
	if crmRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v2/commercial/crm failed: code=%d body=%s", crmRes.StatusCode, crmBody)
	}

	// 2. Enroll a verified TOTP factor -> the same AAL1 JWT must be gated with 403 step_up_required.
	totpSecret := "JBSWY3DPEHPK3PXP"
	factorID := uuid.NewString()
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO auth.mfa_factors (id, user_id, factor_type, status, secret, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, 'totp', 'verified', $3, now(), now())
	`, factorID, userID, totpSecret); err != nil {
		t.Fatalf("enroll TOTP factor: %v", err)
	}

	reqAAL1, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v2/commercial/clients", nil)
	reqAAL1.Header.Set("Authorization", "Bearer "+aal1Token)
	resAAL1, err := client.Do(reqAAL1)
	if err != nil {
		t.Fatal(err)
	}
	aal1Body := readAllClose(t, resAAL1)
	if resAAL1.StatusCode != http.StatusForbidden || !strings.Contains(string(aal1Body), "step_up_required") {
		t.Fatalf("expected 403 step_up_required at AAL1 with TOTP factor, got code=%d body=%s", resAAL1.StatusCode, aal1Body)
	}

	// 3. Sign in via POST /api/auth/login -> 200 with needs_mfa:true, then step up via POST /api/auth/mfa/totp -> 200 AAL2.
	loginRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email":    email,
		"password": password,
	}, nil)
	loginBody := readAllClose(t, loginRes)
	if loginRes.StatusCode != http.StatusOK || !strings.Contains(string(loginBody), `"needs_mfa":true`) {
		t.Fatalf("POST /api/auth/login failed: code=%d body=%s", loginRes.StatusCode, loginBody)
	}
	aal1Cookie := findSessionCookie(loginRes, rt.vault.Name())
	if aal1Cookie == nil {
		t.Fatal("missing CookieVault cookie after /api/auth/login")
	}

	code, err := nativeauth.GenerateTOTP(totpSecret, time.Now().UTC(), nativeauth.TOTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stepUpRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/mfa/totp", map[string]string{
		"factor_id": factorID,
		"code":      code,
	}, aal1Cookie)
	stepUpBody := readAllClose(t, stepUpRes)
	if stepUpRes.StatusCode != http.StatusOK || !strings.Contains(string(stepUpBody), `"aal":"aal2"`) {
		t.Fatalf("POST /api/auth/mfa/totp failed: code=%d body=%s", stepUpRes.StatusCode, stepUpBody)
	}
	aal2Cookie := findSessionCookie(stepUpRes, rt.vault.Name())
	if aal2Cookie == nil {
		t.Fatal("missing CookieVault cookie after TOTP step-up")
	}

	// 4. Verified AAL2 session reads /api/v2/commercial/clients and all previously-denied + RPC routes cleanly.
	clientsAAL2 := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/clients", nil, aal2Cookie)
	clientsAAL2Body := readAllClose(t, clientsAAL2)
	if clientsAAL2.StatusCode != http.StatusOK || !strings.Contains(string(clientsAAL2Body), "Acme Bangkok Co.") ||
		!strings.Contains(string(clientsAAL2Body), "Before midnight") || !strings.Contains(string(clientsAAL2Body), `"period":"all"`) ||
		!strings.Contains(string(clientsAAL2Body), `"period":"this_month"`) {
		t.Fatalf("AAL2 GET /api/v2/commercial/clients failed: code=%d body=%s", clientsAAL2.StatusCode, clientsAAL2Body)
	}

	for _, path := range []string{
		"/api/v2/workspace/learn",
		"/api/v2/commercial/appointments",
		"/api/v2/commercial/clinic/charts",
		"/api/v2/ops/hr",
		"/api/v2/ops/org-chart",
		"/api/v2/ops/plans",
	} {
		getRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, aal2Cookie)
		getBody := readAllClose(t, getRes)
		if getRes.StatusCode != http.StatusOK {
			t.Fatalf("AAL2 GET %s failed: code=%d body=%s", path, getRes.StatusCode, getBody)
		}
		if path == "/api/v2/workspace/learn" && (!strings.Contains(string(getBody), "title_th") || !strings.Contains(string(getBody), "lesson_count")) {
			t.Fatalf("GET /api/v2/workspace/learn missing rich curriculum fields: %s", getBody)
		}
		if path == "/api/v2/ops/hr" && (!strings.Contains(string(getBody), `"department":"ผู้ป่วยใน"`) || !strings.Contains(string(getBody), `"title":"พยาบาลวิชาชีพ"`)) {
			t.Fatalf("GET /api/v2/ops/hr missing the HR record's department and position: %s", getBody)
		}
	}

	// /payroll lists the newest run first, each with the headcount and totals of its payslips (payroll_run_totals).
	payRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ops/payroll", nil, aal2Cookie)
	payBody := string(readAllClose(t, payRes))
	nov, oct := strings.Index(payBody, `"2026-11-01"`), strings.Index(payBody, `"2026-10-01"`)
	if payRes.StatusCode != http.StatusOK || nov < 0 || oct < nov || !strings.Contains(payBody, `"headcount":1`) ||
		!strings.Contains(payBody, `"gross_baht":"30000.00"`) || !strings.Contains(payBody, `"wht_baht":"200.00"`) || !strings.Contains(payBody, `"net_baht":"29050.00"`) {
		t.Fatalf("GET /api/v2/ops/payroll: code=%d body=%s", payRes.StatusCode, payBody)
	}

	// /self-service lists every deduction on the payslip, so net pay is gross minus what it shows.
	essRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/erp/ess/me", nil, aal2Cookie)
	essBody := readAllClose(t, essRes)
	var ess struct {
		Payslips []struct {
			Gross      int64 `json:"gross_satang"`
			Net        int64 `json:"net_pay_satang"`
			Deductions []struct {
				Code   string `json:"code"`
				Amount int64  `json:"amount_satang"`
			} `json:"deductions"`
		} `json:"payslips"`
	}
	if essRes.StatusCode != http.StatusOK || json.Unmarshal(essBody, &ess) != nil || len(ess.Payslips) != 1 ||
		fmt.Sprint(ess.Payslips[0].Deductions) != "[{social_security 75000} {withholding_tax 20000}]" ||
		ess.Payslips[0].Gross-75000-20000 != ess.Payslips[0].Net {
		t.Fatalf("GET /api/v2/erp/ess/me: code=%d body=%s", essRes.StatusCode, essBody)
	}

	// The purchase list names the vendor and sums the lines as PostgreSQL rounds them (round(2.5 × 1999) = 4998,
	// plus 150000); the client list's lifetime value counts the paid invoice, not the draft.
	for _, check := range [][2]string{
		{"/api/v2/finance/purchases", `"vendor_name":"Compat Paper Co."`},
		{"/api/v2/finance/purchases", `"net_baht":"1549.98"`},
		{"/api/v2/commercial/clients", `"lifetime_baht":"2500.00"`},
	} {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, check[0], nil, aal2Cookie)
		if body := string(readAllClose(t, res)); res.StatusCode != http.StatusOK || !strings.Contains(body, check[1]) {
			t.Fatalf("GET %s: code=%d, want %s in %s", check[0], res.StatusCode, check[1], body)
		}
	}

	ovRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/finance/overview", nil, aal2Cookie)
	ovBody := readAllClose(t, ovRes)
	if ovRes.StatusCode != http.StatusOK || !strings.Contains(string(ovBody), `"cash_baht"`) || !strings.Contains(string(ovBody), `"receivable_baht"`) || !strings.Contains(string(ovBody), `"payable_baht"`) {
		t.Fatalf("AAL2 GET /api/v2/finance/overview missing formatted baht fields: code=%d body=%s", ovRes.StatusCode, ovBody)
	}

	// 5. Verified AAL2 session creates rows on module POST endpoints against real PostgreSQL constraints.
	// A reviewed receipt must name a scan this user stored (checkScanReview), so store one first.
	receiptScanID := uuid.NewString()
	if _, err := adminPool.Exec(ctx, `insert into public.agent_ocr_results(id, org_id, user_id, result)
		values($1::uuid, $2::uuid, $3::uuid, '{"raw_text":"Office supplies 128.50 THB","fields":{}}'::jsonb)`, receiptScanID, orgID, userID); err != nil {
		t.Fatalf("store receipt scan: %v", err)
	}
	for _, tc := range []struct {
		path    string
		payload map[string]any
		wantSub []string
	}{
		{
			path:    "/api/v2/commercial/clients",
			payload: map[string]any{"name": "Siam Roasters", "email": "ap@roasters.th", "period": "this_month"},
			wantSub: []string{"Siam Roasters", "ap@roasters.th"},
		},
		{
			path:    "/api/v2/commercial/deals",
			payload: map[string]any{"title": "ERP Rollout", "stage": "qualified", "owner_name": "Kanya", "value_satang": 500000},
			wantSub: []string{"ERP Rollout", `"stage":"discovery"`, "Kanya"},
		},
		{
			path:    "/api/v2/workspace/notes",
			payload: map[string]any{"title": "Q4 Close Checklist", "tags": "finance,tax"},
			wantSub: []string{"Q4 Close Checklist", "finance,tax"},
		},
		{
			path:    "/api/v2/workspace/chat",
			payload: map[string]any{"channel": "general", "body": "Q4 close ready for review"},
			wantSub: []string{"Q4 close ready for review"},
		},
		{
			path:    "/api/v2/finance/invoices",
			payload: map[string]any{"doc_no": "INV-2026-0901", "client_name": "Siam Roasters", "subtotal_satang": 37650},
			wantSub: []string{"INV-2026-0901", `"status":"draft"`, `"subtotal_baht":"376.50"`,
				`"vat_baht":"26.36"`, `"total_baht":"402.86"`, `"wht_baht":"11.30"`, `"net_baht":"391.56"`},
		},
		{
			path:    "/api/v2/finance/quotes",
			payload: map[string]any{"client_name": "Lanna Roastery", "subtotal_satang": 250000},
			wantSub: []string{"QUO-", "Lanna Roastery", `"status":"draft"`},
		},
		{
			path:    "/api/v2/finance/vendors",
			payload: map[string]any{"name": "Bangkok Paper Co.", "payment_terms_days": 45},
			wantSub: []string{"Bangkok Paper Co."},
		},
		{
			path:    "/api/v2/finance/expenses",
			payload: map[string]any{"claim_no": "EXP-2026-0901", "category": "Travel", "subtotal_satang": 50000},
			wantSub: []string{"EXP-", "Travel", `"status":"draft"`},
		},
		{
			// A reviewed receipt with no document number (the ถาม AI hand-off): the database numbers the claim.
			path: "/api/v2/finance/expenses",
			payload: map[string]any{"claim_no": "", "category": "ค่าวัสดุสำนักงาน", "reviewed_receipt": map[string]any{
				"scan_id": receiptScanID, "spent_on": "2026-12-04", "total_satang": 12850}},
			wantSub: []string{"EXP-", "ค่าวัสดุสำนักงาน", `"status":"draft"`},
		},
		{
			path:    "/api/v2/ops/products",
			payload: map[string]any{"sku": "ROAST-PRO-1", "name": "Single Origin Espresso 1kg", "unit": "bag", "unit_price_satang": 89000},
			wantSub: []string{"ROAST-PRO-1", "Single Origin Espresso 1kg"},
		},
		{
			path:    "/api/v2/ops/org-chart",
			payload: map[string]any{"name": "Revenue Operations"},
			wantSub: []string{"Revenue Operations"},
		},
		{
			path:    "/api/v2/ops/requisitions",
			payload: map[string]any{"req_no": "REQ-2026-0901", "department": "Engineering", "requested_by": "Somchai"},
			wantSub: []string{"PR-", "Engineering", `"status":"draft"`, "Somchai"},
		},
	} {
		postRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, tc.path, tc.payload, aal2Cookie)
		postBody := readAllClose(t, postRes)
		if postRes.StatusCode != http.StatusCreated {
			t.Fatalf("POST %s failed: code=%d body=%s", tc.path, postRes.StatusCode, postBody)
		}
		for _, sub := range tc.wantSub {
			if !strings.Contains(string(postBody), sub) {
				t.Fatalf("POST %s response %s missing %q", tc.path, postBody, sub)
			}
		}
	}

	// That receipt is one numbered claim keyed by its scan, with one 128.50 line.
	var receiptNumber string
	var receiptSatang int64
	if err := adminPool.QueryRow(ctx, `select c.number, l.amount_satang from public.expense_claims c
		join public.expense_lines l on l.org_id = c.org_id and l.claim_id = c.id
		where c.org_id = $1::uuid and c.client_key = $2::uuid`, orgID, receiptScanID).Scan(&receiptNumber, &receiptSatang); err != nil ||
		!strings.HasPrefix(receiptNumber, "EXP-") || receiptSatang != 12850 {
		t.Fatalf("receipt claim %q, %d satang (%v); want an EXP- number and 12850", receiptNumber, receiptSatang, err)
	}

	// An exact retry and a changed payload reusing the invoice number are both refused
	// as a duplicate document; the first invoice stays the only row, unchanged.
	for _, payload := range []map[string]any{
		{"doc_no": "INV-2026-0901", "client_name": "Siam Roasters", "subtotal_satang": 1000000},
		{"doc_no": "INV-2026-0901", "client_name": "Other Buyer", "subtotal_satang": 5},
	} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/finance/invoices", payload, aal2Cookie)
		if body := readAllClose(t, res); res.StatusCode != http.StatusConflict || strings.TrimSpace(string(body)) != `{"error":"duplicate_document"}` {
			t.Fatalf("duplicate invoice %v returned %d %s", payload, res.StatusCode, body)
		}
	}
	var invoiceRows, invoiceNet int64
	var invoiceNotes string
	if err := adminPool.QueryRow(ctx, `select count(*), max(amount_satang), max(notes) from public.invoices
		where org_id = $1::uuid and number like '%INV-2026-0901'`, orgID).Scan(&invoiceRows, &invoiceNet, &invoiceNotes); err != nil ||
		invoiceRows != 1 || invoiceNet != 39156 || !strings.Contains(invoiceNotes, "Siam Roasters") {
		t.Fatalf("after retries: %d invoice rows, net %d, notes %q (%v); want the one original", invoiceRows, invoiceNet, invoiceNotes, err)
	}

	// A typed expense is claimed as typed and carries the Bangkok date; document dates default to the Bangkok day.
	var claimed, datedDefaults int64
	var spentToday bool
	if err := adminPool.QueryRow(ctx, `select
		  (select amount_satang from public.expense_lines where org_id = $1::uuid and description = 'EXP-2026-0901'),
		  (select spent_on = (now() at time zone 'Asia/Bangkok')::date from public.expense_lines where org_id = $1::uuid and description = 'EXP-2026-0901'),
		  (select count(*) from information_schema.columns where table_schema = 'public' and column_default like '%Asia/Bangkok%'
		     and (table_name, column_name) in (('invoices','issue_date'), ('quotes','issue_date'), ('purchase_orders','order_date'), ('costs','incurred_on'), ('time_entries','work_date')))`,
		orgID).Scan(&claimed, &spentToday, &datedDefaults); err != nil || claimed != 50000 || !spentToday || datedDefaults != 5 {
		t.Fatalf("expense claimed %d spent today in Bangkok %v, %d of 5 document dates default to Bangkok (%v)", claimed, spentToday, datedDefaults, err)
	}

	// Verify PATCH /api/v2/commercial/deals moves stage cleanly against PostgreSQL.
	dealsRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/deals", nil, aal2Cookie)
	dealsBody := readAllClose(t, dealsRes)
	var dealsParsed struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if json.Unmarshal(dealsBody, &dealsParsed) != nil || len(dealsParsed.Items) == 0 {
		t.Fatalf("GET /api/v2/commercial/deals missing items: %s", dealsBody)
	}
	patchRes := doSameOriginReq(t, client, http.MethodPatch, ts.URL, "/api/v2/commercial/deals", map[string]string{
		"id":    dealsParsed.Items[0].ID,
		"stage": "proposal",
	}, aal2Cookie)
	patchBody := readAllClose(t, patchRes)
	if patchRes.StatusCode != http.StatusOK || !strings.Contains(string(patchBody), `"stage":"proposal"`) {
		t.Fatalf("PATCH /api/v2/commercial/deals failed: code=%d body=%s", patchRes.StatusCode, patchBody)
	}

	// A deal is lost only with one of the organisation's reasons; without one it is a bad request, not a server error.
	reasonsBody := readAllClose(t, doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/commercial/deal-lost-reasons", nil, aal2Cookie))
	var reasons struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if json.Unmarshal(reasonsBody, &reasons) != nil || len(reasons.Items) == 0 {
		t.Fatalf("GET /api/v2/commercial/deal-lost-reasons: %s", reasonsBody)
	}
	for reason, want := range map[string]int{"": http.StatusBadRequest, reasons.Items[0].ID: http.StatusOK} {
		res := doSameOriginReq(t, client, http.MethodPatch, ts.URL, "/api/v2/commercial/deals", map[string]string{"id": dealsParsed.Items[0].ID, "stage": "lost", "lost_reason_id": reason}, aal2Cookie)
		if body := readAllClose(t, res); res.StatusCode != want {
			t.Fatalf("mark deal lost with reason %q: code=%d body=%s", reason, res.StatusCode, body)
		}
	}

	// Verify /api/v2/ai/conversations CRUD lifecycle on PostgreSQL.
	aiCreateRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/conversations", map[string]string{"title": "PG Persistent Thread"}, aal2Cookie)
	aiCreateBody := readAllClose(t, aiCreateRes)
	if aiCreateRes.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v2/ai/conversations failed: code=%d body=%s", aiCreateRes.StatusCode, aiCreateBody)
	}
	var aiCreated struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	if json.Unmarshal(aiCreateBody, &aiCreated) != nil || aiCreated.Item.ID == "" {
		t.Fatalf("unexpected POST /api/v2/ai/conversations body: %s", aiCreateBody)
	}
	aiListRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/conversations", nil, aal2Cookie)
	aiListBody := readAllClose(t, aiListRes)
	if aiListRes.StatusCode != http.StatusOK || !strings.Contains(string(aiListBody), "PG Persistent Thread") {
		t.Fatalf("GET /api/v2/ai/conversations failed: code=%d body=%s", aiListRes.StatusCode, aiListBody)
	}
	aiDelRes := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/ai/conversations?id="+aiCreated.Item.ID, nil, aal2Cookie)
	_ = aiDelRes.Body.Close()
	if aiDelRes.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/v2/ai/conversations failed: code=%d", aiDelRes.StatusCode)
	}

	for _, check := range []struct {
		path    string
		wantSub []string
	}{
		{
			path:    "/api/v2/workspace/notes",
			wantSub: []string{"Q4 Close Checklist", "finance,tax"},
		},
		{
			path:    "/api/v2/workspace/chat",
			wantSub: []string{"Q4 close ready for review"},
		},
		{
			path:    "/api/v2/finance/invoices",
			wantSub: []string{"INV-2026-0901", `"status":"draft"`},
		},
		{
			path:    "/api/v2/finance/quotes",
			wantSub: []string{"QUO-", "Lanna Roastery"},
		},
		{
			path:    "/api/v2/finance/vendors",
			wantSub: []string{"Bangkok Paper Co."},
		},
		{
			path:    "/api/v2/finance/expenses",
			wantSub: []string{"EXP-", "Travel"},
		},
		{
			path:    "/api/v2/ops/products",
			wantSub: []string{"ROAST-PRO-1"},
		},
		{
			path:    "/api/v2/ops/org-chart",
			wantSub: []string{"Revenue Operations"},
		},
		{
			path:    "/api/v2/ops/requisitions",
			wantSub: []string{"PR-", "Engineering", "Somchai"},
		},
	} {
		getRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, check.path, nil, aal2Cookie)
		getBody := readAllClose(t, getRes)
		if getRes.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: code=%d body=%s", check.path, getRes.StatusCode, getBody)
		}
		for _, sub := range check.wantSub {
			if !strings.Contains(string(getBody), sub) {
				t.Fatalf("GET %s response missing %q: body=%s", check.path, sub, getBody)
			}
		}
	}

	// A chat author reads as the name the caller may see. Sign-up left the owner's name as the email, so the
	// author is blank until a real name is set; the list never carries the id or the email.
	for _, want := range []string{"", "Compat Owner"} {
		if want != "" {
			if _, err := adminPool.Exec(ctx, `UPDATE public.profiles SET full_name = $2 WHERE id = $1::uuid`, userID, want); err != nil {
				t.Fatalf("name the owner: %v", err)
			}
		}
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/chat", nil, aal2Cookie)
		body := string(readAllClose(t, res))
		if res.StatusCode != http.StatusOK || !strings.Contains(body, `"author_name":"`+want+`"`) || strings.Contains(body, userID) || strings.Contains(body, email) {
			t.Fatalf("GET /api/v2/workspace/chat: code=%d, want author %q and no id or email in %s", res.StatusCode, want, body)
		}
	}

	// A room shows its messages to its members only, and /chat has no join step. A member who never posted is in
	// no room: GET /chat joins the open (public) rooms first, once, and never a private room; a first post to
	// general joins it instead of creating a second general.
	asSetup := func(what, sql string, args ...any) { // triggers off: the account changes as an administrator would
		t.Helper()
		tx, err := adminPool.Begin(ctx)
		if err == nil {
			if _, err = tx.Exec(ctx, `set local session_replication_role = replica`); err == nil {
				_, err = tx.Exec(ctx, sql, args...)
			}
			if err == nil {
				err = tx.Commit(ctx)
			} else {
				_ = tx.Rollback(ctx)
			}
		}
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	leaveRooms := func() {
		t.Helper()
		asSetup("leave every chat room", `DELETE FROM public.chat_channel_members WHERE user_id = $1::uuid`, userID)
	}
	setRole := func(role string) {
		t.Helper()
		asSetup("set role "+role, `with m as (update public.memberships set role = $3::public.role_enum where user_id = $1::uuid and org_id = $2::uuid)
			update public.user_roles set role_key = $3 where user_id = $1::uuid and org_id = $2::uuid`, userID, orgID, role)
	}
	rooms := func() (joined string) {
		t.Helper()
		if err := adminPool.QueryRow(ctx, `select coalesce(string_agg(c.name, ',' order by c.name), '') from public.chat_channel_members m
			join public.chat_channels c on c.id = m.channel_id where m.user_id = $1::uuid`, userID).Scan(&joined); err != nil {
			t.Fatalf("read the chat rooms joined: %v", err)
		}
		return joined
	}
	listChat := func(who string) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/chat", nil, aal2Cookie)
		if body := string(readAllClose(t, res)); res.StatusCode != http.StatusOK || !strings.Contains(body, "Q4 close ready for review") {
			t.Fatalf("GET /api/v2/workspace/chat as %s outside every room: code=%d body=%s", who, res.StatusCode, body)
		}
	}
	asSetup("add a private room", `insert into public.chat_channels(org_id, kind, name, created_by) values ($1::uuid, 'private', 'board-room', $2::uuid)`, orgID, userID)
	leaveRooms()
	for visit := 1; visit <= 2; visit++ {
		listChat("owner")
		if got := rooms(); got != "general" {
			t.Fatalf("owner after GET /chat visit %d is in rooms %q, want general only (once, never the private room)", visit, got)
		}
	}
	// Only a first visit joins: added to the private room and out of general, the next visit leaves general alone.
	asSetup("join the private room and leave general", `with left_general as (delete from public.chat_channel_members m using public.chat_channels c
		where c.id = m.channel_id and m.user_id = $2::uuid and c.name = 'general')
		insert into public.chat_channel_members(org_id, channel_id, user_id)
		select $1::uuid, id, $2::uuid from public.chat_channels where org_id = $1::uuid and name = 'board-room'`, orgID, userID)
	leftRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/chat", nil, aal2Cookie)
	if body := readAllClose(t, leftRes); leftRes.StatusCode != http.StatusOK || rooms() != "board-room" {
		t.Fatalf("GET /chat after leaving general: code=%d, rooms %q, want board-room only (the leave sticks): %s", leftRes.StatusCode, rooms(), body)
	}
	setRole("member")
	leaveRooms()
	listChat("member")
	setRole("owner")
	leaveRooms()
	postRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/workspace/chat", map[string]any{"channel": "general", "body": "Joined by posting"}, aal2Cookie)
	if body := readAllClose(t, postRes); postRes.StatusCode != http.StatusCreated {
		t.Fatalf("first post to general from outside it: code=%d body=%s", postRes.StatusCode, body)
	}
	var generals int
	var postedIn string
	if err := adminPool.QueryRow(ctx, `select (select count(*) from public.chat_channels where org_id = $1::uuid and lower(name) = 'general'),
		(select c.name from public.chat_messages m join public.chat_channels c on c.id = m.channel_id where m.org_id = $1::uuid and m.body = 'Joined by posting')`,
		orgID).Scan(&generals, &postedIn); err != nil || generals != 1 || postedIn != "general" || rooms() != "general" {
		t.Fatalf("post from outside general: %d general rooms, posted in %q, joined %q (%v); want the one general", generals, postedIn, rooms(), err)
	}

	// A spoken expense proposal, once the speaker confirms it, files exactly one claim under the
	// speaker with the proposed date, amount and category; a retried confirmation files none.
	speaker := mustFrontierActor(t, userID, orgID, "Compat Test Co", erpwire.Owner, ownerGrant())
	proposal, code, _ := rt.stageERPActionProposal(speaker, &agent.TaintTracker{}, false, false, "create_expense_claim",
		map[string]any{"date": "2026-02-12", "amount_satang": float64(35000), "category": "ค่าเดินทาง"}, "ขอเบิกค่าเดินทาง", time.Now())
	if code != "" {
		t.Fatalf("stage expense proposal: %s", code)
	}
	clientKey := strings.TrimPrefix(proposal.ID, "apr-")
	claims := func() (n int, employee, title, spentOn, category string, amount int64) {
		t.Helper()
		if err := adminPool.QueryRow(ctx, `select count(*) from public.expense_claims where org_id = $1::uuid and client_key = $2::uuid`, orgID, clientKey).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			if err := adminPool.QueryRow(ctx, `select c.employee::text, c.title, l.spent_on::text, l.category::text, l.amount_satang
				from public.expense_claims c join public.expense_lines l on l.org_id = c.org_id and l.claim_id = c.id
				where c.org_id = $1::uuid and c.client_key = $2::uuid`, orgID, clientKey).Scan(&employee, &title, &spentOn, &category, &amount); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	if n, _, _, _, _, _ := claims(); n != 0 {
		t.Fatalf("a claim exists before confirmation: %d", n)
	}
	confirmRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/approvals/decide",
		map[string]any{"id": proposal.ID, "decision": "approve"}, aal2Cookie)
	confirmBody := string(readAllClose(t, confirmRes))
	if confirmRes.StatusCode != http.StatusOK || !strings.Contains(confirmBody, `"status":"APPROVED"`) || !strings.Contains(confirmBody, `"executed_record_ref":"EXP-`) {
		t.Fatalf("confirm expense proposal = %d %s", confirmRes.StatusCode, confirmBody)
	}
	if n, employee, title, spentOn, category, amount := claims(); n != 1 || employee != userID || title != "ค่าเดินทาง" ||
		spentOn != "2026-02-12" || category != "other" || amount != 35000 {
		t.Fatalf("claim after confirmation: n=%d employee=%s title=%q spent_on=%s category=%s amount=%d", n, employee, title, spentOn, category, amount)
	}
	// Replay the confirmation as if the approval file update had failed after the insert committed.
	aprState := frontierStateFor(rt)
	aprState.aprMu.Lock()
	for i := range aprState.approvals {
		if aprState.approvals[i].ID == proposal.ID {
			aprState.approvals[i].Status = "PENDING_APPROVAL"
		}
	}
	aprState.aprMu.Unlock()
	retryRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/approvals/decide",
		map[string]any{"id": proposal.ID, "decision": "approve"}, aal2Cookie)
	if retryBody := readAllClose(t, retryRes); retryRes.StatusCode != http.StatusOK {
		t.Fatalf("retried confirmation = %d %s", retryRes.StatusCode, retryBody)
	}
	if n, _, _, _, _, _ := claims(); n != 1 {
		t.Fatalf("a retried confirmation filed another claim: %d", n)
	}

	// Chat reminders: the AI stages, the maker confirms the card, the poller fires it once as an
	// in-app notification, a cancelled or revoked reminder never fires, and every step is audited.
	makeReminder := func(text string) string {
		t.Helper()
		var clean agent.TaintTracker
		at := time.Now().Add(time.Hour).In(bangkokTime).Format("2006-01-02T15:04")
		_, _, ev, ok := rt.executeAgentTool(ctx, nil, speaker, &clean, &chatMemoryTurn{enabled: true, actionTurn: actionRouted}, time.Now(), "propose_reminder",
			`{"text":"`+text+`","remind_at":"`+at+`"}`)
		p, _ := ev["approval"].(erpActionProposal)
		if !ok || p.ID == "" {
			t.Fatalf("stage reminder: %v", ev)
		}
		id := strings.TrimPrefix(p.ID, "apr-")
		var n int
		if err := adminPool.QueryRow(ctx, `select count(*) from public.report_schedules where id = $1::uuid`, id).Scan(&n); err != nil || n != 0 {
			t.Fatalf("a reminder is stored before the card is confirmed: n=%d err=%v", n, err)
		}
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/approvals/decide", map[string]any{"id": p.ID, "decision": "approve"}, aal2Cookie)
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"APPROVED"`) {
			t.Fatalf("confirm reminder = %d %s", res.StatusCode, body)
		}
		return id
	}
	// dueNow makes a reminder due (minutesAgo late) inside one transaction, optionally with more SQL.
	dueNow := func(id string, minutesAgo int, extra string) {
		t.Helper()
		if _, err := adminPool.Exec(ctx, `update public.report_schedules set next_run_at = now() - make_interval(mins => $2) - interval '1 second' where id = $1::uuid`, id, minutesAgo); err != nil {
			t.Fatal(err)
		}
		if extra != "" {
			if _, err := adminPool.Exec(ctx, extra, orgID, userID); err != nil {
				t.Fatal(err)
			}
		}
	}
	notified := func(id string) (n int, message string) {
		t.Helper()
		if err := adminPool.QueryRow(ctx, `select count(*), coalesce(max(n.message), '') from public.notifications n
			join public.audit_log a on a.org_id = n.org_id and a.entity = 'agent_tool' and a.entity_id = $1::uuid and a.meta->>'notification_id' = n.id::text
			where n.org_id = $2::uuid and n.recipient_id = $3::uuid and n.event = 'agent_completed'`, id, orgID, userID).Scan(&n, &message); err != nil {
			t.Fatal(err)
		}
		return
	}
	fire := func() {
		t.Helper()
		if _, err := rt.fireDueReminders(ctx); err != nil {
			t.Fatalf("fireDueReminders: %v", err)
		}
	}

	// The maker's open app hears it on /ws (the desktop window turns that into a native notification).
	wsConn, wsRes, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws",
		http.Header{"Origin": {ts.URL}, "Sec-Fetch-Site": {"same-origin"}, "Cookie": {aal2Cookie.Name + "=" + aal2Cookie.Value}})
	if err != nil {
		t.Fatalf("dial /ws: %v %v", err, wsRes)
	}
	defer wsConn.Close()
	onTime := makeReminder("ส่งรายงานให้บัญชี")
	dueNow(onTime, 0, "")
	fire()
	fire()
	if n, msg := notified(onTime); n != 1 || msg != "เตือนความจำ: ส่งรายงานให้บัญชี" {
		t.Fatalf("on-time reminder: %d notifications %q", n, msg)
	}
	_ = wsConn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var ev struct {
			Channel string `json:"channel"`
			UserID  string `json:"user_id"`
		}
		if err := wsConn.ReadJSON(&ev); err != nil {
			t.Fatalf("no notifications event on /ws: %v", err)
		}
		if ev.Channel == "db.notifications" && ev.UserID == userID {
			break
		}
	}

	// A crash after the claim: the delivery stays leased; after a restart the expired lease is claimed
	// again and the reminder fires once, marked late because the app was closed at its time.
	crashed := makeReminder("โทรหาลูกค้า")
	tx, err := adminPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `update public.report_schedules set next_run_at = now() - interval '10 minutes' where id = $1::uuid`, crashed); err != nil {
		t.Fatal(err)
	}
	var claimedRaw string
	if _, err := tx.Exec(ctx, `set local role ai_action_worker`); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `select public.claim_report_deliveries(array['reminder'])::text`).Scan(&claimedRaw); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(claimedRaw, `"leaseToken"`) {
		t.Fatalf("claim = %s", claimedRaw)
	}
	if n, _ := notified(crashed); n != 0 {
		t.Fatalf("a claim alone notified %d times", n)
	}
	if _, err := adminPool.Exec(ctx, `update public.report_deliveries set lease_until = now() - interval '1 second' where schedule_id = $1::uuid`, crashed); err != nil {
		t.Fatal(err)
	}
	fire()
	fire()
	if n, msg := notified(crashed); n != 1 || msg != "เตือนที่เลยเวลา: โทรหาลูกค้า" {
		t.Fatalf("reminder after a restart: %d notifications %q", n, msg)
	}

	// The maker loses access (here: the account is banned) before it is due: it does not fire.
	revoked := makeReminder("ต่อสัญญาเช่า")
	dueNow(revoked, 0, `update auth.users set banned_until = now() + interval '1 hour' where id = $2::uuid and $1::uuid is not null`)
	fire()
	if _, err := adminPool.Exec(ctx, `update auth.users set banned_until = null where id = $2::uuid and $1::uuid is not null`, orgID, userID); err != nil {
		t.Fatal(err)
	}
	fire()
	var revokedStatus string
	if err := adminPool.QueryRow(ctx, `select status from public.report_deliveries where schedule_id = $1::uuid`, revoked).Scan(&revokedStatus); err != nil {
		t.Fatal(err)
	}
	if n, _ := notified(revoked); n != 0 || revokedStatus != "skipped" {
		t.Fatalf("revoked maker's reminder: %d notifications, delivery %s", n, revokedStatus)
	}

	// Cancelled from the list page: it never fires, and the list shows every state.
	cancelled := makeReminder("ประชุมทีม")
	cancelRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/reminders/cancel", map[string]any{"id": cancelled}, aal2Cookie)
	if body := readAllClose(t, cancelRes); cancelRes.StatusCode != http.StatusOK {
		t.Fatalf("cancel reminder = %d %s", cancelRes.StatusCode, body)
	}
	dueNow(cancelled, 0, "")
	fire()
	if n, _ := notified(cancelled); n != 0 {
		t.Fatalf("a cancelled reminder notified %d times", n)
	}
	listRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/reminders", nil, aal2Cookie)
	listBody := string(readAllClose(t, listRes))
	for _, want := range []string{`"id":"` + onTime + `"`, `"status":"sent"`, `"status":"missed"`, `"status":"not_sent"`, `"status":"cancelled"`} {
		if listRes.StatusCode != http.StatusOK || !strings.Contains(listBody, want) {
			t.Fatalf("GET /api/v2/ai/reminders = %d, missing %s: %s", listRes.StatusCode, want, listBody)
		}
	}
	var others int
	if err := adminPool.QueryRow(ctx, `select count(*) from public.report_deliveries d join public.report_schedules s on s.id = d.schedule_id
		where s.report_kind <> 'reminder'`).Scan(&others); err != nil || others != 0 {
		t.Fatalf("the reminder worker queued report emails: %d %v", others, err)
	}
	for id, want := range map[string]string{onTime: "staged,confirmed,fired", crashed: "staged,confirmed,missed", revoked: "staged,confirmed,skipped", cancelled: "staged,confirmed,cancelled"} {
		var got string
		if err := adminPool.QueryRow(ctx, `select string_agg(action, ',' order by created_at, action) from public.audit_log
			where org_id = $1::uuid and entity = 'agent_tool' and entity_id = $2::uuid and actor_id = $3::uuid`, orgID, id, userID).Scan(&got); err != nil || got != want {
			t.Fatalf("agent_tool audit for %s = %q (%v), want %q", id, got, err, want)
		}
	}

	// A plain member receives only proposals they made (never another user's proposal), while the owner
	// receives their own proposals plus team Maker-Checker proposals they are allowed to decide.
	memberID := uuid.NewString()
	otherMemberID := uuid.NewString()
	memberEmail := "compat-member@creamledger.test"
	otherMemberEmail := "compat-other@creamledger.test"
	for _, seed := range []struct {
		query string
		args  []any
	}{
		{
			`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			 VALUES ($1::uuid, $2, $3, now(), '{"segment":"individual"}'::jsonb)`,
			[]any{memberID, memberEmail, passHash},
		},
		{
			`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			 VALUES ($1::uuid, $2, $3, now(), '{"segment":"individual"}'::jsonb)`,
			[]any{otherMemberID, otherMemberEmail, passHash},
		},
		{
			`INSERT INTO public.memberships (org_id, user_id, role)
			 VALUES ($1::uuid, $2::uuid, 'member'), ($1::uuid, $3::uuid, 'member')`,
			[]any{orgID, memberID, otherMemberID},
		},
	} {
		if _, err := adminPool.Exec(ctx, seed.query, seed.args...); err != nil {
			t.Fatalf("seed approval scoping members: %v", err)
		}
	}
	if _, err := adminPool.Exec(ctx, `UPDATE public.profiles SET full_name = 'สมศรี พยาบาล' WHERE id = $1::uuid`, memberID); err != nil {
		t.Fatalf("update member profile full_name: %v", err)
	}
	ownerTicket, code, _ := rt.stageERPActionProposal(speaker, &agent.TaintTracker{}, false, false, "create_helpdesk_ticket",
		map[string]any{"category": "it", "priority": "medium", "location": "Ward 2", "summary": "Owner ticket"}, "Owner staged ticket", time.Now())
	if code != "" {
		t.Fatalf("stage owner ticket: %s", code)
	}
	otherMemberActor := mustFrontierActor(t, otherMemberID, orgID, "Compat Test Co", erpwire.Member, erpwire.RoleGrant{RoleKey: "member", Permissions: []string{"expenses:access", "expenses:create"}})
	otherClaim, code, _ := rt.stageERPActionProposal(otherMemberActor, &agent.TaintTracker{}, false, false, "create_expense_claim",
		map[string]any{"date": "2026-02-12", "amount_satang": float64(25000), "category": "ค่าแท็กซี่"}, "ขอเบิกค่าแท็กซี่", time.Now())
	if code != "" {
		t.Fatalf("stage other member claim: %s", code)
	}
	memberActor := mustFrontierActor(t, memberID, orgID, "Compat Test Co", erpwire.Member, erpwire.RoleGrant{RoleKey: "member", Permissions: []string{"tickets:access", "tickets:create"}})
	memberOwnTicket, code, _ := rt.stageERPActionProposal(memberActor, &agent.TaintTracker{}, false, false, "create_helpdesk_ticket",
		map[string]any{"category": "facility", "priority": "medium", "location": "OPD", "summary": "Member printer"}, "เครื่องพิมพ์ OPD ขัดข้อง", time.Now())
	if code != "" {
		t.Fatalf("stage member ticket: %s", code)
	}

	memberLoginRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email":    memberEmail,
		"password": password,
	}, nil)
	memberLoginBody := readAllClose(t, memberLoginRes)
	memberCookie := findSessionCookie(memberLoginRes, rt.vault.Name())
	if memberLoginRes.StatusCode != http.StatusOK || memberCookie == nil {
		t.Fatalf("member login failed: code=%d body=%s", memberLoginRes.StatusCode, memberLoginBody)
	}

	memberAprRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/approvals", nil, memberCookie)
	memberAprBody := string(readAllClose(t, memberAprRes))
	if memberAprRes.StatusCode != http.StatusOK {
		t.Fatalf("member GET /api/v2/ai/approvals = %d %s", memberAprRes.StatusCode, memberAprBody)
	}
	var memberAprParsed struct {
		Total int                 `json:"total"`
		Items []erpActionProposal `json:"items"`
	}
	if err := json.Unmarshal([]byte(memberAprBody), &memberAprParsed); err != nil {
		t.Fatalf("decode member approvals: %v body=%s", err, memberAprBody)
	}
	if memberAprParsed.Total != 1 || len(memberAprParsed.Items) != 1 || memberAprParsed.Items[0].ID != memberOwnTicket.ID {
		t.Fatalf("member received unexpected proposals: %s", memberAprBody)
	}
	if memberAprParsed.Items[0].ProposedByLabel != "สมศรี พยาบาล" || strings.Contains(memberAprBody, "@creamledger.test") {
		t.Fatalf("member approval exposed email or wrong display name: %s", memberAprBody)
	}
	for _, forbiddenID := range []string{proposal.ID, ownerTicket.ID, otherClaim.ID} {
		if strings.Contains(memberAprBody, forbiddenID) {
			t.Fatalf("plain member response leaked foreign proposal %s: %s", forbiddenID, memberAprBody)
		}
	}

	memberRejectForeign := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/approvals/decide", map[string]any{
		"id":       ownerTicket.ID,
		"decision": "reject",
	}, memberCookie)
	if body := string(readAllClose(t, memberRejectForeign)); memberRejectForeign.StatusCode != http.StatusForbidden {
		t.Fatalf("member rejecting owner ticket = %d %s, want 403", memberRejectForeign.StatusCode, body)
	}

	memberStatusRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/harness/status", nil, memberCookie)
	memberStatusBody := string(readAllClose(t, memberStatusRes))
	if memberStatusRes.StatusCode != http.StatusOK || !strings.Contains(memberStatusBody, `"pending_approvals":1`) {
		t.Fatalf("member GET /api/v2/ai/harness/status unexpected: %d %s", memberStatusRes.StatusCode, memberStatusBody)
	}

	ownerAprRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/approvals", nil, aal2Cookie)
	ownerAprBody := string(readAllClose(t, ownerAprRes))
	if ownerAprRes.StatusCode != http.StatusOK {
		t.Fatalf("owner GET /api/v2/ai/approvals = %d %s", ownerAprRes.StatusCode, ownerAprBody)
	}
	for _, wantID := range []string{proposal.ID, ownerTicket.ID, memberOwnTicket.ID} {
		if !strings.Contains(ownerAprBody, wantID) {
			t.Fatalf("owner GET /api/v2/ai/approvals missing %s: %s", wantID, ownerAprBody)
		}
	}
	if strings.Contains(ownerAprBody, otherClaim.ID) {
		t.Fatalf("owner GET /api/v2/ai/approvals leaked maker-only claim %s: %s", otherClaim.ID, ownerAprBody)
	}
	if strings.Contains(ownerAprBody, "@creamledger.test") {
		t.Fatalf("owner GET /api/v2/ai/approvals exposed requester email: %s", ownerAprBody)
	}
	var ownerAprParsed struct {
		Items []erpActionProposal `json:"items"`
	}
	if err := json.Unmarshal([]byte(ownerAprBody), &ownerAprParsed); err != nil {
		t.Fatalf("decode owner approvals: %v body=%s", err, ownerAprBody)
	}
	ownerLabels := make(map[string]string, len(ownerAprParsed.Items))
	for _, item := range ownerAprParsed.Items {
		ownerLabels[item.ID] = item.ProposedByLabel
	}
	if ownerLabels[memberOwnTicket.ID] != "สมศรี พยาบาล" || ownerLabels[ownerTicket.ID] != "Compat Owner" || ownerLabels[proposal.ID] != "Compat Owner" {
		t.Fatalf("unexpected requester labels on PG approvals: %+v", ownerLabels)
	}

	// Verify /api/v2/workspace/blueprint, Long-Term Memory CRUD + guards, Hybrid RAG, and Vision OCR routes on migrated PostgreSQL.
	bpRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/blueprint", nil, aal2Cookie)
	bpBody := readAllClose(t, bpRes)
	if bpRes.StatusCode != http.StatusOK || !strings.Contains(string(bpBody), "invoicesTotal") || !strings.Contains(string(bpBody), orgID) {
		t.Fatalf("GET /api/v2/workspace/blueprint failed: code=%d body=%s", bpRes.StatusCode, bpBody)
	}

	memCreateRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/memories", map[string]any{
		"kind":       "fact",
		"content":    "Apply 7% VAT on domestic invoices",
		"confidence": 0.9,
	}, aal2Cookie)
	memCreateBody := readAllClose(t, memCreateRes)
	if memCreateRes.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v2/ai/memories failed: code=%d body=%s", memCreateRes.StatusCode, memCreateBody)
	}
	var memCreated struct {
		Item struct {
			ID       string `json:"id"`
			Revision int64  `json:"revision"`
		} `json:"item"`
	}
	if json.Unmarshal(memCreateBody, &memCreated) != nil || memCreated.Item.ID == "" {
		t.Fatalf("unexpected POST /api/v2/ai/memories body: %s", memCreateBody)
	}

	memListRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/memories", nil, aal2Cookie)
	memListBody := readAllClose(t, memListRes)
	if memListRes.StatusCode != http.StatusOK || !strings.Contains(string(memListBody), "Apply 7% VAT on domestic invoices") {
		t.Fatalf("GET /api/v2/ai/memories failed: code=%d body=%s", memListRes.StatusCode, memListBody)
	}

	memPatchRes := doSameOriginReq(t, client, http.MethodPatch, ts.URL, "/api/v2/ai/memories", map[string]any{
		"id":         memCreated.Item.ID,
		"revision":   memCreated.Item.Revision,
		"kind":       "decision",
		"content":    "Apply 7% VAT on domestic invoices and WHT 3%",
		"confidence": 0.95,
	}, aal2Cookie)
	memPatchBody := readAllClose(t, memPatchRes)
	if memPatchRes.StatusCode != http.StatusOK || !strings.Contains(string(memPatchBody), "WHT 3%") {
		t.Fatalf("PATCH /api/v2/ai/memories failed: code=%d body=%s", memPatchRes.StatusCode, memPatchBody)
	}

	memDelRes := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/ai/memories?id="+memCreated.Item.ID, nil, aal2Cookie)
	memDelBody := readAllClose(t, memDelRes)
	if memDelRes.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/v2/ai/memories failed: code=%d body=%s", memDelRes.StatusCode, memDelBody)
	}

	ragIdxRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/rag/index", map[string]any{"limit": 30}, aal2Cookie)
	ragIdxBody := readAllClose(t, ragIdxRes)
	if ragIdxRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v2/ai/rag/index failed: code=%d body=%s", ragIdxRes.StatusCode, ragIdxBody)
	}

	ragSearchRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/rag/search?q=Q4+Close", nil, aal2Cookie)
	ragSearchBody := readAllClose(t, ragSearchRes)
	if ragSearchRes.StatusCode != http.StatusOK || !strings.Contains(string(ragSearchBody), "Q4 Close Checklist") {
		t.Fatalf("GET /api/v2/ai/rag/search failed: code=%d body=%s", ragSearchRes.StatusCode, ragSearchBody)
	}

	for _, aiGetPath := range []string{"/api/v2/ai/ocr/engines", "/api/v2/ai/ocr/history"} {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, aiGetPath, nil, aal2Cookie)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: code=%d body=%s", aiGetPath, res.StatusCode, body)
		}
	}

	t.Run("receivables partly paid verified invoice and seed", func(t *testing.T) {
		verifyReceivablesPartlyPaidAndSeed(ctx, t, adminPool, ts.URL, client, orgID, userID, aal2Cookie)
	})
}

func readAllClose(t *testing.T, res *http.Response) []byte {
	t.Helper()
	defer res.Body.Close()
	buf := new(strings.Builder)
	tmp := make([]byte, 4096)
	for {
		n, err := res.Body.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if err != nil {
			break
		}
	}
	return []byte(buf.String())
}

func TestOpenLoopbackPoolRejectsNonLoopbackAndMultiHostFallbacks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, rawURL := range []string{
		"postgresql://u:p@198.51.100.10:5432/postgres",
		"postgresql://u:p@127.0.0.1:5432,198.51.100.10:5432/postgres",
	} {
		pool, err := openLoopbackPool(ctx, rawURL)
		if err == nil {
			pool.Close()
			t.Fatalf("expected non-loopback host rejection for %s", rawURL)
		}
	}
}

func TestPGFirstOwnerSignupAndBrandOnMigratedPostgres(t *testing.T) {
	t.Parallel()
	env := testEnv()
	pgBin := os.Getenv("OBSERP_PG_BIN")
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if pgBin == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to test obserpd against migrated PostgreSQL")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}

	tdb := useTestDatabase(t)
	env.PublicOrigin = "https://desktop-fixture.example.ts.net:3443"
	env.AllowSignup = "1"
	env.MFAOptional = "0"

	pgData := tdb.dataDir

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	adminURL := tdb.adminURL
	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()
	var auth *authHandlers
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		Env:             env,
		CookieMasterKey: testDaemonKey(31),
		ConfigureRoutes: func(_ *daemonRuntime, a *authHandlers, _ map[string]http.Handler) { auth = a },
	}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	rt.photoReviewer = fixturePhotoReview

	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	// 1. Fresh DB opens first-owner signup.
	assertClosed := func(t *testing.T) {
		t.Helper()
		status := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/signup-status", nil, nil)
		if body := readAllClose(t, status); status.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"open":false`)) {
			t.Fatalf("expected closed signup, got %d %s", status.StatusCode, body)
		}
		attempt := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]string{
			"email": "closed@example.invalid", "org_name": "Closed Workspace", "password": "Closed-Example!2026",
		}, nil)
		if body := readAllClose(t, attempt); attempt.StatusCode != http.StatusForbidden || !bytes.Contains(body, []byte("signup_closed")) {
			t.Fatalf("expected signup refusal, got %d %s", attempt.StatusCode, body)
		}
	}
	t.Run("operator disabled signup", func(t *testing.T) {
		auth.signupClosed = true // OBSERP_ALLOW_SIGNUP=0
		defer func() { auth.signupClosed = false }()
		assertClosed(t)
	})
	t.Run("closed bootstrap with no remaining users", func(t *testing.T) {
		if _, err := adminPool.Exec(ctx, `update private.installation_bootstrap set signup_closed=true where singleton`); err != nil {
			t.Fatal(err)
		}
		assertClosed(t)
		if _, err := adminPool.Exec(ctx, `update private.installation_bootstrap set signup_closed=false where singleton`); err != nil {
			t.Fatal(err)
		}
	})
	statusRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/signup-status", nil, nil)
	statusBody := readAllClose(t, statusRes)
	if statusRes.StatusCode != http.StatusOK || !strings.Contains(string(statusBody), `"open":true`) {
		t.Fatalf("expected open signup on fresh migrated DB, got code=%d body=%s", statusRes.StatusCode, statusBody)
	}

	// 2. Under the installation's default policy the first owner enrolls before admission.
	signupRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email":    "first-owner@bangkok.test",
		"password": "First-Owner-Sovereign-2026!",
		"org_name": "Bangkok Coffee HQ",
		"segment":  "business",
	}, nil)
	signupBody := readAllClose(t, signupRes)
	var setup struct {
		Key string `json:"setup_key"`
	}
	ticket := findSessionCookie(signupRes, enrollmentCookie)
	if signupRes.StatusCode != http.StatusForbidden || json.Unmarshal(signupBody, &setup) != nil || setup.Key == "" || ticket == nil || findSessionCookie(signupRes, rt.vault.Name()) != nil {
		t.Fatalf("first-owner signup did not require enrollment: status %d", signupRes.StatusCode)
	}
	t.Run("upgrade recovers only the stranded first owner", func(t *testing.T) {
		tx, err := adminPool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `update auth.users set raw_app_meta_data=raw_app_meta_data-'obserp_pending_workspace';
			insert into auth.users(id,email) values(gen_random_uuid(),'invited@example.invalid')`); err != nil {
			t.Fatal(err)
		}
		migration, err := os.ReadFile("../../../db/migrations/20261230000300_resume_first_owner_signup.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(migration)); err != nil {
			t.Fatal(err)
		}
		var ownerEmail string
		if err := tx.QueryRow(ctx, `select string_agg(email, ',') from auth.users
			where raw_app_meta_data->>'obserp_pending_workspace'='Workspace'`).Scan(&ownerEmail); err != nil || ownerEmail != "first-owner@bangkok.test" {
			t.Fatalf("unexpected recovery candidates: %q, %v", ownerEmail, err)
		}
	})
	code, err := nativeauth.GenerateTOTP(setup.Key, time.Now().UTC(), nativeauth.TOTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	enrollRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, ownerEnrollmentPath, map[string]string{"code": code}, ticket)
	enrollBody := readAllClose(t, enrollRes)
	var signupPayload struct {
		Authenticated bool   `json:"authenticated"`
		OrgID         string `json:"org_id"`
		OrgName       string `json:"org_name"`
		AAL           string `json:"aal"`
	}
	if err := json.Unmarshal(enrollBody, &signupPayload); err != nil || enrollRes.StatusCode != http.StatusOK || !signupPayload.Authenticated || signupPayload.OrgID == "" || signupPayload.AAL != "aal2" {
		t.Fatalf("first-owner enrollment failed: status %d body %s", enrollRes.StatusCode, enrollBody)
	}
	ownerCookie := findSessionCookie(enrollRes, rt.vault.Name())
	if ownerCookie == nil {
		t.Fatal("expected CookieVault session after enrollment")
	}

	t.Run("personal memory lifecycle on PostgreSQL", func(t *testing.T) {
		const path = "/api/v2/ai/memories"
		call := func(method, endpoint string, body any, status int) []byte {
			t.Helper()
			response := doSameOriginReq(t, client, method, ts.URL, endpoint, body, ownerCookie)
			raw := readAllClose(t, response)
			if response.StatusCode != status {
				t.Fatalf("%s %s returned %d: %s", method, endpoint, response.StatusCode, raw)
			}
			return raw
		}
		raw := call("POST", path, map[string]string{"content": "File the synthetic daily tally", "kind": "preference"}, 201)
		var created struct{ Item aiMemoryItem }
		if err := json.Unmarshal(raw, &created); err != nil || created.Item.ID == "" {
			t.Fatalf("missing created memory: %s", raw)
		}
		const updated = "File the synthetic weekly tally"
		call("PATCH", path, map[string]any{"id": created.Item.ID, "revision": created.Item.Revision, "content": updated, "kind": "preference"}, 200)
		if raw := call("GET", path, nil, 200); !bytes.Contains(raw, []byte(updated)) {
			t.Fatalf("missing edited memory: %s", raw)
		}
		call("DELETE", path+"?id="+created.Item.ID, nil, 200)
		if raw := call("GET", path, nil, 200); bytes.Contains(raw, []byte(created.Item.ID)) {
			t.Fatalf("deleted memory still visible: %s", raw)
		}
	})

	// 3. Subsequent signup is now closed at DB + HTTP layer.
	closedStatusRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/auth/signup-status", nil, nil)
	closedStatusBody := readAllClose(t, closedStatusRes)
	if closedStatusRes.StatusCode != http.StatusOK || !strings.Contains(string(closedStatusBody), `"open":false`) {
		t.Fatalf("expected signup closed after first owner, got code=%d body=%s", closedStatusRes.StatusCode, closedStatusBody)
	}
	secondRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/signup", map[string]any{
		"email":    "second-user@bangkok.test",
		"password": "Second-User-Sovereign-2026!",
		"org_name": "Unauthorized Org",
	}, nil)
	secondBody := readAllClose(t, secondRes)
	if secondRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 signup_closed for second signup, got code=%d body=%s", secondRes.StatusCode, secondBody)
	}

	// 3b. An account created before the TOTP policy applied (no factor) enrolls at sign-in, never gets aal1.
	t.Run("existing account without a factor enrolls before access", func(t *testing.T) {
		addUser := func(email, pass, role string) string {
			t.Helper()
			hash, err := nativeauth.HashPasswordArgon2id(pass)
			if err != nil {
				t.Fatal(err)
			}
			var id string
			if err := adminPool.QueryRow(ctx, `insert into auth.users(id,instance_id,aud,role,email,encrypted_password,email_confirmed_at,created_at,updated_at)
				values(gen_random_uuid(),'00000000-0000-0000-0000-000000000000','authenticated','authenticated',$1,$2,now(),now(),now()) returning id::text`, email, hash).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if _, err := adminPool.Exec(ctx, `insert into public.memberships(org_id,user_id,role) values($1::uuid,$2::uuid,$3)`, signupPayload.OrgID, id, role); err != nil {
				t.Fatal(err)
			}
			return id
		}
		call := func(path string, body any, cookie *http.Cookie, want int) (*http.Response, map[string]any) {
			t.Helper()
			method := http.MethodPost
			if body == nil {
				method = http.MethodGet
			}
			res := doSameOriginReq(t, client, method, ts.URL, path, body, cookie)
			data := map[string]any{}
			_ = json.Unmarshal(readAllClose(t, res), &data)
			if res.StatusCode != want {
				t.Fatalf("%s status %d, want %d (%v)", path, res.StatusCode, want, data["error"])
			}
			return res, data
		}
		login := map[string]string{"email": "existing-member@bangkok.test", "password": "Existing-Member-Sovereign-2026!"}
		memberID := addUser(login["email"], login["password"], "member")

		res, setup := call("/api/auth/login", login, nil, http.StatusForbidden)
		key, _ := setup["setup_key"].(string)
		ticket := findSessionCookie(res, enrollmentCookie)
		if setup["error"] != "mfa_required" || key == "" || ticket == nil || findSessionCookie(res, rt.vault.Name()) != nil {
			t.Fatal("existing account without a factor signed in without enrollment")
		}
		code, err := nativeauth.GenerateTOTP(key, time.Now().UTC(), nativeauth.TOTPOptions{})
		if err != nil {
			t.Fatal(err)
		}
		call(ownerEnrollmentPath, map[string]string{"code": "000000"}, ticket, http.StatusForbidden)
		res, enrolled := call(ownerEnrollmentPath, map[string]string{"code": code}, ticket, http.StatusOK)
		codes, _ := enrolled["recovery_codes"].([]any)
		if enrolled["aal"] != "aal2" || enrolled["role"] != "member" || enrolled["org_id"] != signupPayload.OrgID || len(codes) != 10 {
			t.Fatalf("enrollment did not admit the member at aal2: aal=%v role=%v codes=%d", enrolled["aal"], enrolled["role"], len(codes))
		}
		plain := make([]string, len(codes))
		for i, c := range codes {
			plain[i] = strings.ReplaceAll(c.(string), "-", "")
		}
		var stored, leaked int
		if err := adminPool.QueryRow(ctx, `select count(*), count(*) filter (where c.code_hash = any($2) or c.code_hash = any($3))
			from auth.mfa_recovery_codes c join auth.mfa_recovery_code_sets s on s.id=c.mfa_recovery_code_set_id
			join auth.mfa_factors f on f.id=s.mfa_factor_id and f.factor_type='totp' where s.user_id=$1::uuid`,
			memberID, plain, codes).Scan(&stored, &leaked); err != nil || stored != 10 || leaked != 0 {
			t.Fatalf("recovery codes stored=%d leaked=%d (%v)", stored, leaked, err)
		}
		call("/api/auth/logout", map[string]string{}, findSessionCookie(res, rt.vault.Name()), http.StatusOK)

		res, again := call("/api/auth/login", login, nil, http.StatusOK)
		stepUp := findSessionCookie(res, rt.vault.Name())
		if again["needs_mfa"] != true || again["setup_key"] != nil {
			t.Fatal("enrolled member did not get the code step")
		}
		call("/api/auth/mfa/totp", map[string]string{"code": code}, stepUp, http.StatusConflict)
		res, recovered := call("/api/auth/mfa/recovery", map[string]string{"code": codes[0].(string)}, stepUp, http.StatusOK)
		if recovered["aal"] != "aal2" || recovered["recovery_codes_left"] != float64(9) {
			t.Fatalf("recovery code step-up: aal=%v left=%v", recovered["aal"], recovered["recovery_codes_left"])
		}
		_, sess := call("/api/auth/session", nil, findSessionCookie(res, rt.vault.Name()), http.StatusOK)
		if sess["org_id"] != signupPayload.OrgID || sess["needs_mfa"] != false {
			t.Fatalf("recovered session lacks the workspace: %v", sess["org_id"])
		}
		res, _ = call("/api/auth/login", login, nil, http.StatusOK)
		call("/api/auth/mfa/recovery", map[string]string{"code": codes[0].(string)}, findSessionCookie(res, rt.vault.Name()), http.StatusUnauthorized)

		// An installation that turned the policy off keeps password-only sign-in for accounts without a factor.
		if _, err := adminPool.Exec(ctx, `update private.authentication_policy set totp_required=false where singleton`); err != nil {
			t.Fatal(err)
		}
		defer adminPool.Exec(ctx, `update private.authentication_policy set totp_required=true where singleton`)
		optional := map[string]string{"email": "optional-member@bangkok.test", "password": "Optional-Member-Sovereign-2026!"}
		addUser(optional["email"], optional["password"], "member")
		if _, data := call("/api/auth/login", optional, nil, http.StatusOK); data["needs_mfa"] != false || data["aal"] != "aal1" {
			t.Fatal("optional policy changed password-only sign-in")
		}
	})

	// 4. Upload company logo + update company name via /api/v2/workspace/brand and verify disk persistence.
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 244, G: 118, B: 33, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	brandRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/workspace/brand", map[string]any{
		"name":        "Bangkok Coffee Co., Ltd.",
		"logo_base64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes()),
	}, ownerCookie)
	brandBody := readAllClose(t, brandRes)
	if brandRes.StatusCode != http.StatusOK || !strings.Contains(string(brandBody), "Bangkok Coffee Co., Ltd.") || !strings.Contains(string(brandBody), `"has_logo":true`) {
		t.Fatalf("brand update failed on PG: code=%d body=%s", brandRes.StatusCode, brandBody)
	}

	logoRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/brand/logo", nil, ownerCookie)
	logoBytes := readAllClose(t, logoRes)
	if logoRes.StatusCode != http.StatusOK || logoRes.Header.Get("Content-Type") != "image/png" || !bytes.Equal(logoBytes, pngBuf.Bytes()) {
		t.Fatalf("brand logo fetch mismatch on PG: code=%d ct=%q len=%d", logoRes.StatusCode, logoRes.Header.Get("Content-Type"), len(logoBytes))
	}
	logoDiskPath := filepath.Join(pgData, "branding", signupPayload.OrgID+".png")
	if _, err := os.Stat(logoDiskPath); err != nil {
		t.Fatalf("expected persisted logo file at %s: %v", logoDiskPath, err)
	}
	testMetaInboxFlow(t, rt, ts, client, ownerCookie, true)
}

func TestBusinessScopedCatalogLists(t *testing.T) {
	t.Parallel()
	now := func() time.Time { return erpTestNow }
	for _, tc := range []struct{ role, table, module, path string }{
		{"accountant", "vendors", "vendors", "/api/v2/finance/vendors"},
		{"warehouse", "products", "products", "/api/v2/ops/products"},
		{"warehouse", "erp_inventory_item_directory", "inventory", "/api/v2/ops/inventory"},
	} {
		t.Run(tc.role+tc.path, func(t *testing.T) {
			grants := []string{tc.module + ":access"}
			a, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: fixtureUserID, ExpiresAt: now().Add(time.Hour), Assurance: erpwire.AAL1, FactorStateKnown: true},
				erpwire.Membership{UserID: fixtureUserID, OrgID: fixtureOrgID, Role: erpwire.Member, Permissions: grants, RoleGrants: []erpwire.RoleGrant{
					{RoleKey: tc.role, Permissions: grants, SiteCodes: []string{"00001"}, DepartmentCodes: []string{"FIN"}},
				}}, false, now())
			if err != nil {
				t.Fatal(err)
			}
			// The inventory directory carries its warehouse's branch as branch_code; the catalogs use home_branch.
			branch := "home_branch"
			if tc.module == "inventory" {
				branch = "branch_code"
			}
			store := newPGCompatStore(&memoryERPStore{tables: map[string][]erpwire.Row{tc.table: {
				{"id": "shared", "org_id": fixtureOrgID}, {"id": "own", "org_id": fixtureOrgID, branch: "00001"},
				{"id": "other-site", "org_id": fixtureOrgID, branch: "00002"}, {"id": "other-org", "org_id": "33333333-3333-4333-8333-333333333333"},
			}}})
			resolve := func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), a, nil }
			var handler http.Handler = ops.NewHandler(store, resolve, now)
			if tc.module == "vendors" {
				handler = finance.NewHandler(store, resolve, now)
			}
			for _, query := range []string{"", "?site_code=00001&department_code=FIN", "?site_code=00002", "?department_code=ER"} {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path+query, nil))
				var body struct {
					Items []struct{ ID string }
					Total int
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if query == "?site_code=00002" || query == "?department_code=ER" {
					if rec.Code != 403 || len(body.Items) != 0 {
						t.Fatalf("denied %s: %d %s", query, rec.Code, rec.Body.String())
					}
				} else if want := []string{"shared", "own"}; tc.module == "inventory" {
					// A stock reader bound to a branch never sees stock without a branch (owner answer of 2026-12-11 on item 266).
					if rec.Code != 200 || body.Total != 1 || len(body.Items) != 1 || body.Items[0].ID != "own" {
						t.Fatalf("scoped %s: %d %s", query, rec.Code, rec.Body.String())
					}
				} else if rec.Code != 200 || body.Total != 2 || len(body.Items) != 2 || body.Items[0].ID != want[0] || body.Items[1].ID != want[1] {
					t.Fatalf("scoped %s: %d %s", query, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

// /payroll lists each run with the headcount and totals of its payslips (payroll_run_totals), never zeros.
func TestPGCompatPayrollRunsReadTotalsFromPayslips(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	ctx := context.Background()
	rec := &recordingStore{selectRows: []erpwire.Row{{
		"id": "r1", "org_id": actor.OrgID(), "period_month": "2026-11-01", "status": "approved",
		"headcount": json.Number("43"), "gross_satang": json.Number("312500000"), "wht_satang": json.Number("1250000"), "net_satang": json.Number("298000000"),
	}}}
	var sel erpwire.Selection
	err := newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		sel, qErr = tx.Select(ctx, erpwire.Select{
			Table:   "payroll_runs",
			Columns: compatTableRegistry["payroll_runs"].orderedLogical,
			Order:   []erpwire.Order{{Column: "period", Descending: true}},
		})
		return qErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.lastSelect.Table != "payroll_run_totals" || len(rec.lastSelect.Order) != 1 || rec.lastSelect.Order[0] != (erpwire.Order{Column: "period_month", Descending: true}) {
		t.Fatalf("forwarded %s ordered by %+v", rec.lastSelect.Table, rec.lastSelect.Order)
	}
	for _, col := range []string{"headcount", "gross_satang", "wht_satang", "net_satang"} {
		if !slices.Contains(rec.lastSelect.Columns, col) {
			t.Fatalf("%s is not read from the view: %v", col, rec.lastSelect.Columns)
		}
	}
	want := erpwire.Row{"id": "r1", "org_id": actor.OrgID(), "period": "2026-11-01", "status": "approved",
		"headcount": json.Number("43"), "gross_satang": json.Number("312500000"), "wht_satang": json.Number("1250000"), "net_satang": json.Number("298000000")}
	if len(sel.Rows) != 1 || !reflect.DeepEqual(sel.Rows[0], want) {
		t.Fatalf("payroll run = %v, want %v", sel.Rows, want)
	}
}

type compatInvoiceBalancesStore struct {
	invoices []erpwire.Row
	balances []erpwire.Row
	unpaid   string
}

func (s *compatInvoiceBalancesStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&compatInvoiceBalancesTx{s: s})
}

func (s *compatInvoiceBalancesStore) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return fn(&compatInvoiceBalancesTx{s: s})
}

type compatInvoiceBalancesTx struct{ s *compatInvoiceBalancesStore }

func (tx *compatInvoiceBalancesTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	switch q.Table {
	case "invoices":
		total := int64(len(tx.s.invoices))
		return erpwire.Selection{Rows: tx.s.invoices, Total: &total}, nil
	case "invoice_balances":
		total := int64(len(tx.s.balances))
		return erpwire.Selection{Rows: tx.s.balances, Total: &total}, nil
	case "org_sites": // the owner reads organisation-wide, so the branch cards come from the site directory
		return erpwire.Selection{Rows: []erpwire.Row{{"site_code": "00000"}}}, nil
	default:
		return erpwire.Selection{}, nil
	}
}

func (tx *compatInvoiceBalancesTx) ReadRPC(_ context.Context, name string, _ erpwire.Row) (json.RawMessage, error) {
	if name == "assistant_finance_snapshot" {
		return json.RawMessage(`{"unpaid_satang":"` + tx.s.unpaid + `","invoiced_total_satang":"17000000"}`), nil
	}
	return json.RawMessage(`{"vat_rate_bps":0}`), nil
}

func (tx *compatInvoiceBalancesTx) Command(context.Context, string, erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *compatInvoiceBalancesTx) Insert(context.Context, erpwire.Insert) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *compatInvoiceBalancesTx) Update(context.Context, string, erpwire.Row, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *compatInvoiceBalancesTx) Delete(context.Context, string, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func TestCompatInvoicesReadOutstandingFromInvoiceBalancesAndAgreeWithReceivables(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	grant := erpwire.RoleGrant{RoleKey: "owner", Permissions: []string{"finance:access"}, SiteCodes: []string{"00000"}}
	actor, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{UserID: "11111111-1111-4111-8111-111111111111", OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Owner, Permissions: grant.Permissions, RoleGrants: []erpwire.RoleGrant{grant}},
		false, now,
	)
	if err != nil {
		t.Fatal(err)
	}
	store := &compatInvoiceBalancesStore{
		invoices: []erpwire.Row{
			{"id": "inv-paid", "org_id": actor.OrgID(), "number": "INV-00000-2026-000001", "status": "paid", "branch_code": "00000", "subtotal_satang": json.Number("9000000"), "vat_satang": json.Number("0"), "wht_satang": json.Number("0"), "total_satang": json.Number("9000000"), "amount_satang": json.Number("9000000")},
			{"id": "inv-part", "org_id": actor.OrgID(), "number": "INV-00000-2026-000002", "status": "partially_paid", "branch_code": "00000", "subtotal_satang": json.Number("8000000"), "vat_satang": json.Number("0"), "wht_satang": json.Number("0"), "total_satang": json.Number("8000000"), "amount_satang": json.Number("8000000")},
			{"id": "inv-draft", "org_id": actor.OrgID(), "number": "DRAFT-001", "status": "draft", "branch_code": "00000", "subtotal_satang": json.Number("4000000"), "vat_satang": json.Number("0"), "wht_satang": json.Number("0"), "total_satang": json.Number("4000000"), "amount_satang": json.Number("4000000")},
		},
		balances: []erpwire.Row{
			{"invoice_id": "inv-paid", "outstanding_satang": json.Number("0")},
			{"invoice_id": "inv-part", "outstanding_satang": json.Number("4000000")},
			{"invoice_id": "inv-draft", "outstanding_satang": json.Number("4000000")},
		},
		unpaid: "4000000",
	}
	h := finance.NewHandler(newPGCompatStore(store), func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })

	invRec := httptest.NewRecorder()
	h.ServeHTTP(invRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/invoices", nil))
	var invOut struct {
		Items []struct {
			ID                string `json:"id"`
			Status            string `json:"status"`
			NetSatang         int64  `json:"net_satang"`
			NetBaht           string `json:"net_baht"`
			OutstandingSatang int64  `json:"outstanding_satang"`
			OutstandingBaht   string `json:"outstanding_baht"`
		} `json:"items"`
	}
	if invRec.Code != http.StatusOK || json.Unmarshal(invRec.Body.Bytes(), &invOut) != nil || len(invOut.Items) != 3 {
		t.Fatalf("invoices = %d %s", invRec.Code, invRec.Body.String())
	}
	if invOut.Items[0].OutstandingSatang != 0 || invOut.Items[0].NetSatang != 9000000 ||
		invOut.Items[1].OutstandingSatang != 4000000 || invOut.Items[1].OutstandingBaht != "40000.00" || invOut.Items[1].NetSatang != 8000000 || invOut.Items[1].NetBaht != "80000.00" ||
		invOut.Items[2].OutstandingSatang != 0 {
		t.Fatalf("unexpected invoice projections = %+v", invOut.Items)
	}

	brRec := httptest.NewRecorder()
	h.ServeHTTP(brRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/receivables/branches", nil))
	var brOut struct {
		Branches []struct {
			Code       string `json:"site_code"`
			OpenCount  int    `json:"open_count"`
			OpenSatang int64  `json:"open_satang"`
		} `json:"branches"`
	}
	if brRec.Code != http.StatusOK || json.Unmarshal(brRec.Body.Bytes(), &brOut) != nil {
		t.Fatalf("branches = %d %s", brRec.Code, brRec.Body.String())
	}
	if len(brOut.Branches) != 1 || brOut.Branches[0].OpenCount != 1 || brOut.Branches[0].OpenSatang != 4000000 {
		t.Fatalf("branches = %+v", brOut.Branches)
	}

	ovRec := httptest.NewRecorder()
	h.ServeHTTP(ovRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/overview", nil))
	var ovOut struct {
		Snapshot struct {
			ReceivableBaht string `json:"receivable_baht"`
		} `json:"snapshot"`
	}
	if ovRec.Code != http.StatusOK || json.Unmarshal(ovRec.Body.Bytes(), &ovOut) != nil || ovOut.Snapshot.ReceivableBaht != "40000.00" {
		t.Fatalf("overview = %d %s", ovRec.Code, ovRec.Body.String())
	}
}

func verifyReceivablesPartlyPaidAndSeed(ctx context.Context, t *testing.T, adminPool *pgxpool.Pool, baseURL string, client *http.Client, orgID, userID string, aal2Cookie *http.Cookie) {
	t.Helper()
	var clientID string
	if err := adminPool.QueryRow(ctx, `select id::text from public.clients where org_id = $1::uuid order by created_at, id limit 1`, orgID).Scan(&clientID); err != nil {
		t.Fatalf("lookup client: %v", err)
	}
	if _, err := adminPool.Exec(ctx, `insert into public.org_sites(org_id, site_code, name) values ($1::uuid, '00000', 'Head Office') on conflict do nothing`, orgID); err != nil {
		t.Fatalf("ensure head office site: %v", err)
	}
	// The list fixture INV-COMPAT-PAID is marked paid with no payment row, so it still shows 2,500.00 outstanding;
	// retire it so the totals below count only the invoices seeded here.
	if _, err := adminPool.Exec(ctx, `update public.invoices set status = 'cancelled' where org_id = $1::uuid and number = 'INV-COMPAT-PAID'`, orgID); err != nil {
		t.Fatalf("retire list fixture invoice: %v", err)
	}
	invFullID := uuid.NewString()
	invPartID := uuid.NewString()
	invUnbranchedID := uuid.NewString()
	invZeroOpenID := uuid.NewString()
	conn, err := adminPool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.Exec(ctx, "reset all")
		conn.Release()
	}()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`select set_config('request.jwt.claims', jsonb_build_object('role','authenticated','sub',$1::text,'aal','aal2')::text, false)`, []any{userID}},
		{`select public.update_business_profile($1::uuid, 'Compat Test Seller', '100 Sukhumvit Rd, Bangkok', null, 'not_registered')`, []any{orgID}},
		{`insert into public.invoices(id, org_id, client_id, number, status, issue_date, due_date, subtotal_satang, vat_satang, wht_satang, total_satang, amount_satang, prices_include_vat, wht_rate_bps, notes)
		  values
		    ($1::uuid, $5::uuid, $6::uuid, 'DRAFT-' || $1, 'draft', (now() at time zone 'Asia/Bangkok')::date - 5, (now() at time zone 'Asia/Bangkok')::date + 10, 9000000, 0, 0, 9000000, 9000000, false, 0, '__obserp_client__:Paid Client'),
		    ($2::uuid, $5::uuid, $6::uuid, 'DRAFT-' || $2, 'draft', (now() at time zone 'Asia/Bangkok')::date - 5, (now() at time zone 'Asia/Bangkok')::date + 10, 8000000, 0, 0, 8000000, 8000000, false, 0, '__obserp_client__:Partly Paid Client'),
		    ($3::uuid, $5::uuid, $6::uuid, 'DRAFT-' || $3, 'draft', (now() at time zone 'Asia/Bangkok')::date - 35, (now() at time zone 'Asia/Bangkok')::date - 3, 2550000, 0, 0, 2550000, 2550000, false, 0, '__obserp_client__:Unbranched Client'),
		    ($4::uuid, $5::uuid, $6::uuid, 'DRAFT-' || $4, 'draft', (now() at time zone 'Asia/Bangkok')::date - 5, (now() at time zone 'Asia/Bangkok')::date + 10, 1000000, 0, 0, 1000000, 1000000, false, 0, '__obserp_client__:Zero Open Client')`,
			[]any{invFullID, invPartID, invUnbranchedID, invZeroOpenID, orgID, clientID}},
		{`insert into public.invoice_items(org_id, invoice_id, description, quantity, unit_price_satang, amount_satang, position, tax_rate_bps)
		  values
		    ($1::uuid, $2::uuid, 'Full paid service', 1, 9000000, 9000000, 0, 0),
		    ($1::uuid, $3::uuid, 'Partly paid service', 1, 8000000, 8000000, 0, 0),
		    ($1::uuid, $4::uuid, 'Unbranched service', 1, 2550000, 2550000, 0, 0),
		    ($1::uuid, $5::uuid, 'Zero open service', 1, 1000000, 1000000, 0, 0)`,
			[]any{orgID, invFullID, invPartID, invUnbranchedID, invZeroOpenID}},
		{`select public.issue_invoice($1::uuid, $2::uuid, (select version from public.invoices where org_id = $1::uuid and id = $2::uuid), $2::uuid, '00000', null)`, []any{orgID, invFullID}},
		{`select public.issue_invoice($1::uuid, $2::uuid, (select version from public.invoices where org_id = $1::uuid and id = $2::uuid), $2::uuid, '00000', null)`, []any{orgID, invPartID}},
		{`select public.issue_invoice($1::uuid, $2::uuid, (select version from public.invoices where org_id = $1::uuid and id = $2::uuid), $2::uuid)`, []any{orgID, invUnbranchedID}},
		{`select public.issue_invoice($1::uuid, $2::uuid, (select version from public.invoices where org_id = $1::uuid and id = $2::uuid), $2::uuid, '00000', null)`, []any{orgID, invZeroOpenID}},
		{`begin`, nil},
		{`set local session_replication_role = replica`, nil},
		{`update public.invoices set branch_code = null, operating_site_code = null where org_id = $1::uuid and id = $2::uuid`, []any{orgID, invUnbranchedID}},
		{`commit`, nil},
		{`select public.review_payment_claim_with_evidence($1::uuid, public.submit_internal_payment_claim($1::uuid, $2::uuid, 9000000, 'Full transfer receipt', $3::uuid), 9000000, 'Full transfer receipt', $4::uuid, 'verified', (now() at time zone 'Asia/Bangkok')::date, 'transfer')`,
			[]any{orgID, invFullID, uuid.NewString(), uuid.NewString()}},
		{`select public.review_payment_claim_with_evidence($1::uuid, public.submit_internal_payment_claim($1::uuid, $2::uuid, 4000000, 'Half promptpay receipt', $3::uuid), 4000000, 'Half promptpay receipt', $4::uuid, 'verified', (now() at time zone 'Asia/Bangkok')::date, 'promptpay')`,
			[]any{orgID, invPartID, uuid.NewString(), uuid.NewString()}},
		{`select public.review_payment_claim_with_evidence($1::uuid, public.submit_internal_payment_claim($1::uuid, $2::uuid, 1000000, 'Settled transfer receipt', $3::uuid), 1000000, 'Settled transfer receipt', $4::uuid, 'verified', (now() at time zone 'Asia/Bangkok')::date, 'transfer')`,
			[]any{orgID, invZeroOpenID, uuid.NewString(), uuid.NewString()}},
		{`begin`, nil},
		{`set local session_replication_role = replica`, nil},
		{`update public.invoices set status = 'sent' where org_id = $1::uuid and id = $2::uuid`, []any{orgID, invZeroOpenID}},
		{`commit`, nil},
		{`select set_config('request.jwt.claims', '{}', false)`, nil},
	} {
		if _, err := conn.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed receivables test fixture (%s): %v", stmt.sql, err)
		}
	}

	// Read copies from the same issued snapshots and reviewed payments as the balances.
	for _, tc := range []struct {
		id, kind string
		want     int
	}{
		{invFullID, "invoice", 200}, {invFullID, "receipt", 200}, {invFullID, "tax", 404},
		{invPartID, "receipt", 404}, {invZeroOpenID, "receipt", 404}, {uuid.NewString(), "invoice", 404},
		{invFullID, "invoice&kind=tax", 400},
	} {
		resp := doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/finance/invoices/"+tc.id+"/print?kind="+tc.kind, nil, aal2Cookie)
		body := readAllClose(t, resp)
		if resp.StatusCode != tc.want || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatalf("print %s got %d want %d", tc.kind, resp.StatusCode, tc.want)
		}
		if tc.want == 200 {
			var packet struct {
				Kind  string `json:"kind"`
				Net   int64  `json:"net_satang"`
				Paid  int64  `json:"paid_satang"`
				Lines []struct {
					Description string `json:"description"`
				} `json:"lines"`
			}
			if json.Unmarshal(body, &packet) != nil || packet.Kind != tc.kind || packet.Net != 9000000 || len(packet.Lines) != 1 || packet.Lines[0].Description != "Full paid service" || tc.kind == "receipt" && packet.Paid != 9000000 || strings.Contains(string(body), "Full transfer receipt") || strings.Contains(string(body), "tax_id") {
				t.Fatalf("incorrect or private %s detail", tc.kind)
			}
		}
	}

	invRes := doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/finance/invoices", nil, aal2Cookie)
	invBody := readAllClose(t, invRes)
	var invParsed struct {
		Items []struct {
			ID                string `json:"id"`
			Status            string `json:"status"`
			NetSatang         int64  `json:"net_satang"`
			NetBaht           string `json:"net_baht"`
			OutstandingSatang int64  `json:"outstanding_satang"`
			OutstandingBaht   string `json:"outstanding_baht"`
		} `json:"items"`
	}
	if invRes.StatusCode != http.StatusOK || json.Unmarshal(invBody, &invParsed) != nil {
		t.Fatalf("GET /api/v2/finance/invoices: %d %s", invRes.StatusCode, invBody)
	}
	seenFull, seenPart, seenUnbranched := false, false, false
	for _, it := range invParsed.Items {
		switch it.ID {
		case invFullID:
			seenFull = true
			if it.Status != "paid" || it.NetSatang != 9000000 || it.OutstandingSatang != 0 || it.OutstandingBaht != "0.00" {
				t.Fatalf("full-paid invoice = %+v", it)
			}
		case invPartID:
			seenPart = true
			if it.Status != "partially_paid" || it.NetSatang != 8000000 || it.NetBaht != "80000.00" || it.OutstandingSatang != 4000000 || it.OutstandingBaht != "40000.00" {
				t.Fatalf("partly-paid invoice = %+v", it)
			}
		case invUnbranchedID:
			seenUnbranched = true
			if it.NetSatang != 2550000 || it.OutstandingSatang != 2550000 {
				t.Fatalf("unbranched invoice = %+v", it)
			}
		}
	}
	if !seenFull || !seenPart || !seenUnbranched {
		t.Fatalf("missing seeded invoices in /api/v2/finance/invoices: %s", invBody)
	}

	brRes := doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/finance/receivables/branches", nil, aal2Cookie)
	brBody := readAllClose(t, brRes)
	var brParsed struct {
		Branches []struct {
			SiteCode      string `json:"site_code"`
			Label         string `json:"label"`
			OpenCount     int    `json:"open_count"`
			OpenSatang    int64  `json:"open_satang"`
			OverdueCount  int    `json:"overdue_count"`
			OverdueSatang int64  `json:"overdue_satang"`
		} `json:"branches"`
	}
	if brRes.StatusCode != http.StatusOK || json.Unmarshal(brBody, &brParsed) != nil {
		t.Fatalf("GET /api/v2/finance/receivables/branches: %d %s", brRes.StatusCode, brBody)
	}
	if len(brParsed.Branches) != 2 ||
		brParsed.Branches[0].SiteCode != "00000" || brParsed.Branches[0].OpenCount != 1 || brParsed.Branches[0].OpenSatang != 4000000 ||
		brParsed.Branches[1].SiteCode != "" || brParsed.Branches[1].Label != "ไม่ระบุสาขา" ||
		brParsed.Branches[1].OpenCount != 1 || brParsed.Branches[1].OpenSatang != 2550000 ||
		brParsed.Branches[1].OverdueCount != 1 || brParsed.Branches[1].OverdueSatang != 2550000 {
		t.Fatalf("receivables/branches = %+v, want [00000=4000000, unbranched=2550000]", brParsed.Branches)
	}

	ovRes := doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/finance/overview", nil, aal2Cookie)
	ovBody := readAllClose(t, ovRes)
	var ovParsed struct {
		Snapshot struct {
			UnpaidSatang       string `json:"unpaid_satang"`
			UnpaidInvoiceCount string `json:"unpaid_invoice_count"`
			ReceivableBaht     string `json:"receivable_baht"`
		} `json:"snapshot"`
	}
	if ovRes.StatusCode != http.StatusOK || json.Unmarshal(ovBody, &ovParsed) != nil ||
		ovParsed.Snapshot.UnpaidSatang != "6550000" || ovParsed.Snapshot.UnpaidInvoiceCount != "2" || ovParsed.Snapshot.ReceivableBaht != "65500.00" {
		t.Fatalf("GET /api/v2/finance/overview = %d %s, want unpaid_satang=6550000, unpaid_invoice_count=2, receivable_baht=65500.00", ovRes.StatusCode, ovBody)
	}
	var brTotal int64
	var brCount int
	for _, b := range brParsed.Branches {
		brTotal += b.OpenSatang
		brCount += b.OpenCount
	}
	if fmt.Sprintf("%d", brTotal) != ovParsed.Snapshot.UnpaidSatang || fmt.Sprintf("%d", brCount) != ovParsed.Snapshot.UnpaidInvoiceCount {
		t.Fatalf("receivables/branches (satang=%d count=%d) != overview (satang=%s count=%s)", brTotal, brCount, ovParsed.Snapshot.UnpaidSatang, ovParsed.Snapshot.UnpaidInvoiceCount)
	}

	siteRes := doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/finance/receivables/branches?site_code=00000", nil, aal2Cookie)
	siteBody := readAllClose(t, siteRes)
	if siteRes.StatusCode != http.StatusOK || json.Unmarshal(siteBody, &brParsed) != nil || len(brParsed.Branches) != 1 || brParsed.Branches[0].SiteCode != "00000" {
		t.Fatalf("GET /api/v2/finance/receivables/branches?site_code=00000: %d %s", siteRes.StatusCode, siteBody)
	}

	// Issue in the disposable database through the ordinary TX procedure, then
	// change the live buyer to prove that the copy uses only the frozen parties.
	taxID, buyerID := uuid.NewString(), uuid.NewString()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`select set_config('request.jwt.claims', jsonb_build_object('role','authenticated','sub',$1::text,'aal','aal2')::text, false)`, []any{userID}},
		{`select public.update_tax_business_profile($1::uuid,'Test seller','Test seller address','1111111111119',true,700,true,'HQ')`, []any{orgID}},
		{`select public.save_org_branch($1::uuid,'00000','Head office',null,null,true)`, []any{orgID}},
		{`insert into public.clients(org_id,id,name,billing_address,branch_code) values($1::uuid,$2::uuid,'Frozen buyer','Test address','00000')`, []any{orgID, buyerID}},
		{`insert into public.invoices(id,org_id,client_id,number,prices_include_vat) values($1::uuid,$2::uuid,$3::uuid,'DRAFT-PRINT',true)`, []any{taxID, orgID, buyerID}},
		{`insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps) values($1::uuid,$2::uuid,'Tax item',10700,700)`, []any{orgID, taxID}},
		{`select public.issue_tax_invoice($1::uuid,$2::uuid,(select version from public.invoices where id=$2::uuid),$2::uuid,'TX','00000')`, []any{orgID, taxID}},
		{`update public.clients set name='Changed buyer' where org_id=$1::uuid and id=$2::uuid`, []any{orgID, buyerID}},
		{`select set_config('request.jwt.claims','{}',false)`, nil},
	} {
		if _, err := conn.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("TX test setup: %v", err)
		}
	}
	for _, kind := range []string{"tax", "invoice"} {
		resp := doSameOriginReq(t, client, http.MethodGet, baseURL, "/api/v2/finance/invoices/"+taxID+"/print?kind="+kind, nil, aal2Cookie)
		body := readAllClose(t, resp)
		var doc struct {
			Buyer struct {
				Name string `json:"name"`
			} `json:"buyer"`
			VAT   int64 `json:"vat_satang"`
			Total int64 `json:"total_satang"`
		}
		if resp.StatusCode != 200 || json.Unmarshal(body, &doc) != nil || doc.Buyer.Name != "Frozen buyer" || doc.VAT != 700 || doc.Total != 10700 || strings.Contains(string(body), "1111111111119") != (kind == "tax") || strings.Contains(string(body), "Changed buyer") {
			t.Fatalf("invalid %s snapshot projection HTTP %d", kind, resp.StatusCode)
		}
	}
	seedBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "seed.sql"))
	if err != nil {
		t.Fatalf("read seed.sql: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := conn.Exec(ctx, string(seedBytes)); err != nil {
			t.Fatalf("execute db/seed.sql run %d: %v", run, err)
		}
	}
	for _, want := range []struct {
		id          string
		status      string
		outstanding int64
		allocated   int64
	}{
		{"f0000000-0000-0000-0000-000000000001", "paid", 0, 9000000},
		{"f0000000-0000-0000-0000-000000000004", "partially_paid", 4000000, 4000000},
	} {
		var status string
		var outstanding, allocated int64
		if err := conn.QueryRow(ctx, `
			select i.status::text, b.outstanding_satang,
			  coalesce((select sum(a.amount_satang)::bigint from public.payment_allocations a
			    join public.payments p on p.org_id = a.org_id and p.id = a.payment_id
			    where a.org_id = i.org_id and a.invoice_id = i.id and p.verification_state = 'verified'), 0)
			from public.invoices i
			join public.invoice_balances b on b.org_id = i.org_id and b.invoice_id = i.id
			where i.id = $1::uuid`, want.id).Scan(&status, &outstanding, &allocated); err != nil {
			t.Fatalf("query seeded invoice %s: %v", want.id, err)
		}
		if status != want.status || outstanding != want.outstanding || allocated != want.allocated {
			t.Fatalf("seeded invoice %s: status=%q outstanding=%d allocated=%d, want %+v", want.id, status, outstanding, allocated, want)
		}
	}
}

// /clinic-charts shows each chart's latest visit date from list_clinic_charts; a chart without visits shows none.
func TestPGCompatClinicChartsCarryLastVisit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	ctx := context.Background()
	rec := &recordingStore{rpcResponse: json.RawMessage(`[{"id":"h1","hn":"HN-000101","access":"care_team","lastVisit":"2026-11-20"},{"id":"h2","hn":"HN-000102","access":"break_glass","lastVisit":null}]`)}
	var sel erpwire.Selection
	err := newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		sel, qErr = tx.Select(ctx, erpwire.Select{Table: "clinic_encounters", Columns: []string{"id", "patient_name", "visit_date", "status"}})
		return qErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Rows) != 2 || sel.Rows[0]["visit_date"] != "2026-11-20" || sel.Rows[1]["visit_date"] != "" || sel.Rows[0]["patient_name"] != "HN-000101" {
		t.Fatalf("clinic charts = %v", sel.Rows)
	}
}

// On PostgreSQL, /purchases, /clients and /chat fill their virtual columns from the real rows: the vendor's
// name and the lines' sum (rounded as PostgreSQL rounds), paid invoices only, and the author's visible name.
func TestPGCompatFillsListColumnsFromRelatedRows(t *testing.T) {
	t.Parallel()
	now := time.Now() // the store checks grants against the clock
	actor := compatTestActor(t, now, "clients:access", "finance:access")
	ctx := context.Background()
	readAs := func(who erpwire.Actor, rec *recordingStore, q erpwire.Select) erpwire.Selection {
		t.Helper()
		var sel erpwire.Selection
		if err := newPGCompatStore(rec).Read(ctx, who, func(tx erpwire.ReadTx) error {
			var qErr error
			sel, qErr = tx.Select(ctx, q)
			return qErr
		}); err != nil {
			t.Fatal(err)
		}
		return sel
	}
	read := func(rec *recordingStore, q erpwire.Select) erpwire.Selection { return readAs(actor, rec, q) }
	relations := func(rec *recordingStore) (names []string) {
		for _, r := range rec.lastSelect.Relations {
			names = append(names, r.Name)
		}
		return names
	}

	po := &recordingStore{selectRows: []erpwire.Row{{"id": "po1", "number": "PO-1", "status": "draft",
		"vendor": map[string]any{"name": "Paper Co."},
		"lines": []any{
			map[string]any{"quantity": json.Number("2.500"), "unit_cost_satang": json.Number("1999")},
			map[string]any{"quantity": json.Number("1"), "unit_cost_satang": json.Number("150000")},
		}}}}
	sel := read(po, erpwire.Select{Table: "purchases", Columns: []string{"id", "po_no", "vendor_name", "net_satang"}})
	if got := relations(po); !reflect.DeepEqual(got, []string{"vendor", "lines"}) {
		t.Fatalf("purchases embed %v", got)
	}
	if row := sel.Rows[0]; row["vendor_name"] != "Paper Co." || row["net_satang"] != int64(154998) {
		t.Fatalf("purchase row = %v, want Paper Co. and 4998+150000 satang", row)
	}
	read(po, erpwire.Select{Table: "purchases", Columns: []string{"id", "status"}})
	if got := relations(po); len(got) != 0 {
		t.Fatalf("an id and status read still embeds %v", got)
	}

	clients := &recordingStore{selectRows: []erpwire.Row{{"id": "c1", "name": "Acme", "invoices": []any{
		map[string]any{"status": "paid", "amount_satang": json.Number("250000")},
		map[string]any{"status": "draft", "amount_satang": json.Number("999")},
	}}}}
	lifetimeQ := erpwire.Select{Table: "clients", Columns: []string{"id", "name", "lifetime_satang"}}
	if row := read(clients, lifetimeQ).Rows[0]; row["lifetime_satang"] != int64(250000) {
		t.Fatalf("client lifetime = %v, want the paid invoice only", row["lifetime_satang"])
	}
	// An owner whose grants come from role assignments, as the live membership snapshot gives them, sees it too.
	owner, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: actor.UserID(), Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{UserID: actor.UserID(), OrgID: actor.OrgID(), Role: erpwire.Owner, Permissions: []string{"clients:access", "finance:access"},
			RoleGrants: []erpwire.RoleGrant{{RoleKey: "owner", Permissions: []string{"clients:access", "finance:access"}}}},
		false, now)
	if err != nil {
		t.Fatal(err)
	}
	if row := readAs(owner, clients, lifetimeQ).Rows[0]; row["lifetime_satang"] != int64(250000) {
		t.Fatalf("owner's client lifetime = %v, want the paid invoice", row["lifetime_satang"])
	}
	// A role that lists clients but may not read invoices gets no value (a dash), never ฿0.
	seller := compatTestActor(t, now, "clients:access")
	noInvoices := &recordingStore{selectRows: []erpwire.Row{{"id": "c1", "name": "Acme"}}}
	if row := readAs(seller, noInvoices, lifetimeQ).Rows[0]; row["lifetime_satang"] != nil || len(relations(noInvoices)) != 0 {
		t.Fatalf("client lifetime without an invoice grant = %v (embeds %v), want nil and no invoices read", row["lifetime_satang"], relations(noInvoices))
	}
	// Lifetime value is for the owner and administrators only: an accountant gets none, even with finance access.
	accountant, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: actor.UserID(), Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{UserID: actor.UserID(), OrgID: actor.OrgID(), Role: erpwire.Accountant, Permissions: []string{"clients:access", "finance:access"}},
		false, now)
	if err != nil {
		t.Fatal(err)
	}
	if row := readAs(accountant, noInvoices, lifetimeQ).Rows[0]; row["lifetime_satang"] != nil || len(relations(noInvoices)) != 0 {
		t.Fatalf("accountant's client lifetime = %v (embeds %v), want nil and no invoices read", row["lifetime_satang"], relations(noInvoices))
	}

	const u1, u2, u3 = "a1111111-0000-4000-8000-000000000001", "a1111111-0000-4000-8000-000000000002", "a1111111-0000-4000-8000-000000000003"
	chat := &recordingStore{
		selectRows: []erpwire.Row{{"id": "m1", "author_id": u1}, {"id": "m2", "author_id": u2}, {"id": "m3", "author_id": u3},
			{"id": "m4", "author_id": "system"}},
		rpcResponse: json.RawMessage(`[{"id":"` + u1 + `","full_name":" Pim "},{"id":"` + u2 + `","full_name":"pim@example.com"}]`),
	}
	sel = read(chat, erpwire.Select{Table: "chat_messages", Columns: []string{"id", "author_name"}})
	if chat.lastRPCName != "chat_author_names" || chat.lastRPCArgs["p_org_id"] != actor.OrgID() {
		t.Fatalf("author names read %s %v", chat.lastRPCName, chat.lastRPCArgs)
	}
	var authors []any
	for _, row := range sel.Rows {
		authors = append(authors, row["author_name"])
	}
	if !reflect.DeepEqual(authors, []any{"Pim", "", "", "system"}) {
		t.Fatalf("authors = %q, want the name, blank for an email and for an id out of sight, and a non-id kept", authors)
	}
	// A message shows its room's name; a direct message's room has none and keeps its id.
	rooms := &recordingStore{selectRows: []erpwire.Row{{"id": "m1", "channel_id": "r1", "room": map[string]any{"name": "ทั่วไป"}},
		{"id": "m2", "channel_id": "r2", "room": map[string]any{"name": nil}}}}
	sel = read(rooms, erpwire.Select{Table: "chat_messages", Columns: []string{"id", "channel"}})
	if got := relations(rooms); !reflect.DeepEqual(got, []string{"room"}) || sel.Rows[0]["channel"] != "ทั่วไป" || sel.Rows[1]["channel"] != "r2" {
		t.Fatalf("chat rooms embed %v, rows %v", got, sel.Rows)
	}
}

// The staff list fills department and position from hr_staff_roles; a person without an HR record keeps blanks.
func TestPGCompatStaffListCarriesDepartmentAndPosition(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	ctx := context.Background()
	rec := &recordingStore{
		selectRows: []erpwire.Row{
			{"id": "e1", "org_id": actor.OrgID(), "employee_code": "HDG-001", "full_name": "Synthetic One"},
			{"id": "e2", "org_id": actor.OrgID(), "employee_code": "HDG-002", "full_name": "Synthetic Two"},
		},
		rpcResponse: json.RawMessage(`[{"employee_id":"e1","department":"เภสัชกรรม","position":"เภสัชกร"}]`),
	}
	var sel erpwire.Selection
	err := newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		sel, qErr = tx.Select(ctx, erpwire.Select{Table: "employees", Columns: compatTableRegistry["employees"].orderedLogical})
		return qErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.lastRPCName != "hr_staff_roles" || rec.lastRPCArgs["p_org"] != actor.OrgID() {
		t.Fatalf("roles read %q with %v", rec.lastRPCName, rec.lastRPCArgs)
	}
	if len(sel.Rows) != 2 || sel.Rows[0]["department"] != "เภสัชกรรม" || sel.Rows[0]["title"] != "เภสัชกร" ||
		sel.Rows[1]["department"] != "" || sel.Rows[1]["title"] != "" {
		t.Fatalf("staff rows = %v", sel.Rows)
	}

	// An id-only read (counts, AI lookups) does not query the roles.
	rec.lastRPCName = ""
	if err := newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		_, qErr := tx.Select(ctx, erpwire.Select{Table: "employees", Columns: []string{"id"}})
		return qErr
	}); err != nil || rec.lastRPCName != "" {
		t.Fatalf("id-only read: err=%v rpc=%q", err, rec.lastRPCName)
	}
}

// /chat joins the reader to the open rooms chat_discover lists, reading nothing back (the member read policy lists
// only rooms already joined), and skips the insert when there is none.
func TestPGCompatJoinsOpenChatRooms(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	actor := compatTestActor(t, time.Now())
	const room = "c1111111-0000-4000-8000-000000000001"
	join := func(rec *recordingStore) {
		t.Helper()
		joiner := newPGCompatStore(rec).(interface {
			JoinOpenChat(context.Context, erpwire.Actor) error
		})
		if err := joiner.JoinOpenChat(ctx, actor); err != nil {
			t.Fatal(err)
		}
	}
	rec := &recordingStore{commandResponse: json.RawMessage(`[{"id":"` + room + `","name":"general"}]`)}
	join(rec)
	want := erpwire.Insert{Table: "chat_channel_members", IgnoreConflicts: true, NoReturning: true,
		Rows: []erpwire.Row{{"org_id": actor.OrgID(), "channel_id": room, "user_id": actor.UserID()}}}
	if rec.lastCommandName != "chat_discover" || rec.lastCommandArgs["p_org_id"] != actor.OrgID() || !reflect.DeepEqual(rec.lastInsert, want) {
		t.Fatalf("join read %s %v and inserted %+v", rec.lastCommandName, rec.lastCommandArgs, rec.lastInsert)
	}
	none := &recordingStore{commandResponse: json.RawMessage(`[]`)}
	join(none)
	if none.lastInsert.Table != "" {
		t.Fatalf("no open room, yet inserted %+v", none.lastInsert)
	}
	// A caller already in any room is not joined again, so a room they left stays left.
	member := &recordingStore{selectRows: []erpwire.Row{{"channel_id": room}}, commandResponse: json.RawMessage(`[{"id":"` + room + `","name":"general"}]`)}
	join(member)
	if member.lastSelect.Table != "chat_channel_members" || member.lastCommandName != "" || member.lastInsert.Table != "" {
		t.Fatalf("a caller in a room: checked %q, then read %q and inserted %+v", member.lastSelect.Table, member.lastCommandName, member.lastInsert)
	}
}

// The org chart fills each department's headcount and head from org_unit_staff and carries its Thai name; a department
// with no seated staff or no head keeps 0 and a blank.
func TestPGCompatOrgChartCarriesHeadcountHeadAndThaiName(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 12, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	ctx := context.Background()
	rec := &recordingStore{
		selectRows: []erpwire.Row{
			{"id": "d1", "org_id": actor.OrgID(), "name": "Emergency Room", "name_th": "แผนกฉุกเฉิน"},
			{"id": "d2", "org_id": actor.OrgID(), "name": "Kitchen", "name_th": "ครัว"},
		},
		rpcResponse: json.RawMessage(`[{"department_id":"d1","headcount":2,"manager_name":"คุณชาตรี ฉุกเฉิน"},{"department_id":"d2","headcount":0,"manager_name":null}]`),
	}
	var sel erpwire.Selection
	err := newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		sel, qErr = tx.Select(ctx, erpwire.Select{Table: "org_units", Columns: compatTableRegistry["org_units"].orderedLogical})
		return qErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.lastRPCName != "org_unit_staff" || rec.lastRPCArgs["p_org"] != actor.OrgID() {
		t.Fatalf("staff read %q with %v", rec.lastRPCName, rec.lastRPCArgs)
	}
	if len(sel.Rows) != 2 || sel.Rows[0]["name_th"] != "แผนกฉุกเฉิน" || sel.Rows[0]["headcount"] != 2 || sel.Rows[0]["manager_name"] != "คุณชาตรี ฉุกเฉิน" ||
		sel.Rows[1]["headcount"] != 0 || sel.Rows[1]["manager_name"] != "" {
		t.Fatalf("org units = %v", sel.Rows)
	}
}
