package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func stageNativeTestBundle(t *testing.T, base string) bundle.Layout {
	t.Helper()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	pgBin := os.Getenv("OBSERP_PG_BIN")
	if pgBin == "" && bundleDir != "" {
		candidate := filepath.Join(bundleDir, "postgres", "bin")
		if info, err := os.Stat(filepath.Join(candidate, "postgres")); err == nil && !info.IsDir() {
			pgBin = candidate
		}
	}
	if pgBin == "" {
		const appPGBin = "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin"
		if info, err := os.Stat(filepath.Join(appPGBin, "postgres")); err == nil && !info.IsDir() {
			pgBin = appPGBin
		}
	}
	if bundleDir == "" && pgBin != "" {
		repoRoot, _ := filepath.Abs(filepath.Join("..", "..", ".."))
		prelude := filepath.Join(repoRoot, "packaging", "postgres", "prelude-after-auth.sql")
		migSrc := filepath.Join(repoRoot, "db", "migrations")
		if _, err := os.Stat(prelude); err == nil {
			staged := filepath.Join(base, "bundle")
			migDst := filepath.Join(staged, "postgres", "migrations")
			if err := os.MkdirAll(migDst, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, sub := range []string{"bin", "lib", "share"} {
				src := filepath.Join(filepath.Dir(pgBin), sub)
				if _, err := os.Stat(src); err == nil {
					if err := os.Symlink(src, filepath.Join(staged, "postgres", sub)); err != nil {
						t.Fatal(err)
					}
				}
			}
			preludeBytes, err := os.ReadFile(prelude)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(staged, "postgres", "prelude-after-auth.sql"), preludeBytes, 0o644); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(migSrc)
			if err != nil {
				t.Fatal(err)
			}
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".sql") {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(migSrc, ent.Name()))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(migDst, ent.Name()), raw, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(staged, "obserpd"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			bundleDir = staged
		} else {
			const appBundle = "/Applications/obserp.app/Contents/Resources/bundle"
			if info, err := os.Stat(filepath.Join(appBundle, "postgres", "bin")); err == nil && info.IsDir() {
				bundleDir = appBundle
			}
		}
	}
	if bundleDir == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE or OBSERP_PG_BIN to run PostgreSQL agent tool test")
	}
	if pgBin != "" {
		t.Setenv("OBSERP_PG_BIN", pgBin)
	}
	t.Setenv("OBSERP_DATA", "")
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	return layout
}

func TestPGCompatAgentToolFieldsPostgres(t *testing.T) {
	env := testEnv()
	base, err := os.MkdirTemp("", "obserp-compat-agent-")
	if err != nil {
		t.Fatal(err)
	}
	layout := stageNativeTestBundle(t, base)

	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	pgData := filepath.Join(base, "pg")
	dfDir := filepath.Join(base, "df")
	for _, dir := range []string{pgData, dfDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Before the stop cleanup: cleanups run last-in first-out, and StopPostgres reads this port.
	t.Setenv("OBSERP_PG_PORT", port)
	t.Cleanup(func() {
		_ = bundle.StopPostgres(layout, pgData)
		_ = os.RemoveAll(base)
		_ = os.RemoveAll(pgData + ".secrets")
	})

	env.PublicOrigin = ""
	env.AllowSignup = "1"
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	t.Setenv("DATA_FACTORY_HOME", dfDir)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if err := bundle.EnsurePostgres(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsurePostgres: %v", err)
	}
	if err := bundle.EnsureSlimDatabase(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsureSlimDatabase: %v", err)
	}

	adminPwBytes, err := os.ReadFile(filepath.Join(pgData+".secrets", "admin.password"))
	if err != nil {
		t.Fatalf("read admin.password: %v", err)
	}
	adminURL := fmt.Sprintf("postgresql://boombignose:%s@127.0.0.1:%s/boombignose?sslmode=disable", strings.TrimSpace(string(adminPwBytes)), port)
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
	memberID := uuid.NewString()
	orgID := uuid.NewString()
	sessionID := uuid.NewString()
	memberSessionID := uuid.NewString()
	clientID := uuid.NewString()
	invoiceID := uuid.NewString()
	claimID := uuid.NewString()
	memberClaimID := uuid.NewString()
	costOnlyClaimID := uuid.NewString()
	whID := uuid.NewString()
	wh2ID := uuid.NewString()
	prod1ID := uuid.NewString()
	prod2ID := uuid.NewString()
	email := "agent-pg-owner@demo-hospital.test"
	memberEmail := "agent-pg-member@demo-hospital.test"
	passHash, err := nativeauth.HashPasswordArgon2id("Compat-Agent-PG-2026!")
	if err != nil {
		t.Fatal(err)
	}

	for _, seed := range []struct {
		query string
		args  []any
	}{
		{
			`DO $$ BEGIN IF to_regclass($q$private.authentication_policy$q$) IS NOT NULL THEN UPDATE private.authentication_policy SET totp_required = false WHERE singleton; END IF; END $$`,
			nil,
		},
		{
			`DO $$ BEGIN
			   IF to_regclass($q$public.role_permissions$q$) IS NOT NULL THEN
			     ALTER TABLE public.role_permissions DISABLE TRIGGER guard_role_permissions;
			     DELETE FROM public.role_permissions WHERE role_key = 'member' AND split_part(permission_key, ':', 1) IN ('finance', 'reports', 'hr');
			     ALTER TABLE public.role_permissions ENABLE TRIGGER guard_role_permissions;
			   END IF;
			 END $$`,
			nil,
		},
		{
			`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			 VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb),
			        ($4::uuid, $5, $3, now(), '{"segment":"business"}'::jsonb)`,
			[]any{userID, email, passHash, memberID, memberEmail},
		},
		{
			`INSERT INTO auth.sessions (id, user_id, aal, not_after, created_at, updated_at)
			 VALUES ($1::uuid, $2::uuid, 'aal1', now() + interval '1 hour', now(), now()),
			        ($3::uuid, $4::uuid, 'aal1', now() + interval '1 hour', now(), now())`,
			[]any{sessionID, userID, memberSessionID, memberID},
		},
		{
			`INSERT INTO public.organizations (id, name, slug)
			 VALUES ($1::uuid, 'Compat Agent Hospital', 'compat-agent-' || $1)`,
			[]any{orgID},
		},
		{
			`INSERT INTO public.memberships (org_id, user_id, role)
			 VALUES ($1::uuid, $2::uuid, 'owner'),
			        ($1::uuid, $3::uuid, 'member')`,
			[]any{orgID, userID, memberID},
		},
		{
			`INSERT INTO public.clients (id, org_id, name)
			 VALUES ($1::uuid, $2::uuid, 'บริษัท สาธิตประกันภัย จำกัด')`,
			[]any{clientID, orgID},
		},
		{
			`INSERT INTO public.invoices (id, org_id, client_id, number, status, notes)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, 'DRAFT-HDG-0101', 'draft', NULL)`,
			[]any{invoiceID, orgID, clientID},
		},
		{
			`INSERT INTO public.invoice_items (org_id, invoice_id, description, quantity, unit_price_satang, amount_satang, tax_rate_bps)
			 VALUES ($1::uuid, $2::uuid, 'ค่ารักษาพยาบาลเหมาจ่าย', 1, 85000000, 85000000, 0)`,
			[]any{orgID, invoiceID},
		},
		{
			`INSERT INTO public.expense_claims (id, org_id, number, employee, title, status, submitted_at, decided_by, decided_at)
			 VALUES ($1::uuid, $2::uuid, 'EXP-HDG-0201', $3::uuid, 'ค่าที่พัก', 'submitted', now(), NULL, NULL),
			        ($4::uuid, $2::uuid, 'EXP-HDG-0202', $5::uuid, 'ค่าเดินทางพนักงาน', 'submitted', now(), NULL, NULL),
			        ($6::uuid, $2::uuid, 'EXP-HDG-0203', $3::uuid, 'ค่าวัสดุสำนักงาน', 'approved', now(), $3::uuid, now())`,
			[]any{claimID, orgID, userID, memberClaimID, memberID, costOnlyClaimID},
		},
		{
			`INSERT INTO public.expense_lines (org_id, claim_id, spent_on, category, description, amount_satang, position)
			 VALUES ($1::uuid, $2::uuid, '2026-12-01', 'other', 'ค่าห้องพัก 1 คืน', 120000, 0),
			        ($1::uuid, $2::uuid, '2026-12-01', 'other', 'ค่าอาหารเช้า', 60000, 1),
			        ($1::uuid, $3::uuid, '2026-12-01', 'other', 'ค่ารถ', 95000, 0),
			        ($1::uuid, $3::uuid, '2026-12-01', 'other', 'ค่าทางด่วน', 25000, 1)`,
			[]any{orgID, claimID, memberClaimID},
		},
		{
			// EXP-HDG-0201 also has a matching cost row (must not double-count); EXP-HDG-0203 uses costs fallback only.
			`INSERT INTO public.costs (org_id, category, amount_satang, incurred_on, vendor, notes, expense_claim_id)
			 VALUES ($1::uuid, 'other', 180000, '2026-12-01', 'Employee expense', 'Expense claim EXP-HDG-0201', $2::uuid),
			        ($1::uuid, 'other', 75000, '2026-12-01', 'Employee expense', 'Expense claim EXP-HDG-0203', $3::uuid)`,
			[]any{orgID, claimID, costOnlyClaimID},
		},
		{
			`INSERT INTO public.warehouses (id, org_id, code, name, address, is_default, active)
			 VALUES ($1::uuid, $3::uuid, 'WH-B1', 'คลังพัสดุ สาขา 1', 'Bangkok', false, true),
			        ($2::uuid, $3::uuid, 'WH-B2', 'คลังพัสดุ สาขา 2', 'Chiang Mai', false, true)`,
			[]any{whID, wh2ID, orgID},
		},
		{
			`INSERT INTO public.products (id, org_id, sku, name, type, unit, list_price_satang, is_stockable, reorder_min)
			 VALUES ($1::uuid, $3::uuid, 'MED-0001', 'ถุงมือตรวจโรค (กล่อง 100 ชิ้น)', 'goods', 'กล่อง', 25000, true, 20),
			        ($2::uuid, $3::uuid, 'MED-0002', 'หน้ากาก N95', 'goods', 'ชิ้น', 4500, true, 50)`,
			[]any{prod1ID, prod2ID, orgID},
		},
		{
			`INSERT INTO public.stock_moves (org_id, product_id, warehouse_id, kind, quantity, unit_cost_satang, source_type, source_id, note, balance_after, average_cost_after)
			 VALUES ($1::uuid, $2::uuid, $4::uuid, 'receipt', 40, 15000, 'adjustment', $5::uuid, 'opening MED-0001', 0, 0),
			        ($1::uuid, $3::uuid, $4::uuid, 'receipt', 200, 2500, 'adjustment', $6::uuid, 'opening MED-0002', 0, 0),
			        ($1::uuid, $3::uuid, $4::uuid, 'delivery', 200, 0, 'adjustment', $7::uuid, 'issue MED-0002', 0, 0)`,
			[]any{orgID, prod1ID, prod2ID, whID, uuid.NewString(), uuid.NewString(), uuid.NewString()},
		},
	} {
		if _, err := adminPool.Exec(ctx, seed.query, seed.args...); err != nil {
			t.Fatalf("seed PG: %v\nquery: %s", err, seed.query)
		}
	}

	tx, err := adminPool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin invoice issue tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, stmt := range []struct {
		query string
		args  []any
	}{
		{`SET LOCAL ROLE authenticated`, nil},
		{
			`SELECT set_config('request.jwt.claims', json_build_object('sub', $1::text, 'session_id', $2::text, 'role', 'authenticated', 'aal', 'aal1')::text, true),
			        set_config('request.jwt.claim.sub', $1::text, true),
			        set_config('request.jwt.claim.role', 'authenticated', true)`,
			[]any{userID, sessionID},
		},
		{`SELECT public.update_tax_business_profile($1::uuid, 'Compat Agent Hospital', 'Bangkok', '1234567890123', false, 0, false, 'Head office')`, []any{orgID}},
		{`SELECT public.issue_invoice($1::uuid, $2::uuid, (SELECT version FROM public.invoices WHERE id = $2::uuid), $3::uuid)`, []any{orgID, invoiceID, uuid.NewString()}},
		{`RESET ROLE`, nil},
		{`UPDATE public.invoices SET status = 'overdue' WHERE id = $1::uuid`, []any{invoiceID}},
	} {
		if _, err := tx.Exec(ctx, stmt.query, stmt.args...); err != nil {
			t.Fatalf("issue seed invoice: %v\nquery: %s", err, stmt.query)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit invoice issue tx: %v", err)
	}

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		DataDir:         pgData,
		DataFactoryDir:  dfDir,
		CookieMasterKey: testDaemonKey(29),
	}, "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()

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

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v2/finance/invoices", nil)
	req.Header.Set("Authorization", "Bearer "+aal1Token)
	actorCtx, actor, err := rt.actorResolver(req)
	if err != nil {
		t.Fatalf("actorResolver: %v", err)
	}

	// 1. invoices.client_name comes from clients.name via relation when invoices.notes is NULL.
	var invSel erpwire.Selection
	if err := rt.erpStore.Read(actorCtx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		invSel, qErr = tx.Select(actorCtx, erpwire.Select{
			Table:   "invoices",
			Columns: []string{"id", "org_id", "doc_no", "client_name", "status", "net_satang"},
			Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
			Limit:   10,
		})
		return qErr
	}); err != nil {
		t.Fatalf("select invoices: %v", err)
	}
	if len(invSel.Rows) != 1 || stringValue(invSel.Rows[0]["client_name"]) != "บริษัท สาธิตประกันภัย จำกัด" {
		t.Fatalf("invoices client_name mismatch: %+v", invSel.Rows)
	}

	// 2. expenses subtotal_satang and net_satang sum expense_lines without double-counting costs, fall back to costs when lines are empty,
	//    and allow a plain member (no finance grants after #942) to read their own claims without the costs relation failing.
	var expSel erpwire.Selection
	if err := rt.erpStore.Read(actorCtx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		expSel, qErr = tx.Select(actorCtx, erpwire.Select{
			Table:   "expenses",
			Columns: []string{"id", "org_id", "claim_no", "category", "status", "subtotal_satang", "net_satang"},
			Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
			Limit:   10,
		})
		return qErr
	}); err != nil {
		t.Fatalf("select expenses: %v", err)
	}
	expByNo := map[string]int64{}
	for _, row := range expSel.Rows {
		expByNo[stringValue(row["claim_no"])] = int64Value(row["net_satang"])
		if int64Value(row["subtotal_satang"]) != int64Value(row["net_satang"]) {
			t.Fatalf("expenses subtotal != net: %+v", row)
		}
	}
	if expByNo["EXP-HDG-0201"] != 180000 || expByNo["EXP-HDG-0202"] != 120000 || expByNo["EXP-HDG-0203"] != 75000 {
		t.Fatalf("expenses amount mismatch: %+v (%+v)", expByNo, expSel.Rows)
	}

	memberToken, err := svc.MintAccessJWT(
		nativeauth.UserRecord{ID: memberID, Email: memberEmail},
		nativeauth.SessionRecord{ID: memberSessionID, UserID: memberID, AAL: erpwire.AAL1},
	)
	if err != nil {
		t.Fatal(err)
	}
	memberReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v2/finance/expenses", nil)
	memberReq.Header.Set("Authorization", "Bearer "+memberToken)
	memberCtx, memberActor, err := rt.actorResolver(memberReq)
	if err != nil {
		t.Fatalf("member actorResolver: %v", err)
	}
	if memberActor.HasPermission("finance:view") {
		t.Fatalf("plain member unexpectedly holds finance:view")
	}
	var memberExpSel erpwire.Selection
	if err := rt.erpStore.Read(memberCtx, memberActor, func(tx erpwire.ReadTx) error {
		var qErr error
		memberExpSel, qErr = tx.Select(memberCtx, erpwire.Select{
			Table:   "expenses",
			Columns: []string{"id", "org_id", "claim_no", "category", "status", "subtotal_satang", "net_satang"},
			Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: memberActor.OrgID()}},
			Limit:   10,
		})
		return qErr
	}); err != nil {
		t.Fatalf("plain member select expenses failed (costs relation must not error): %v", err)
	}
	if len(memberExpSel.Rows) != 1 || stringValue(memberExpSel.Rows[0]["claim_no"]) != "EXP-HDG-0202" ||
		int64Value(memberExpSel.Rows[0]["subtotal_satang"]) != 120000 || int64Value(memberExpSel.Rows[0]["net_satang"]) != 120000 {
		t.Fatalf("plain member expenses mismatch: %+v", memberExpSel.Rows)
	}

	// 3. inventory_items.qty_on_hand reads stock_balances (40 and 0), never products.reorder_min (20 and 50).
	var invItemsSel erpwire.Selection
	if err := rt.erpStore.Read(actorCtx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		invItemsSel, qErr = tx.Select(actorCtx, erpwire.Select{
			Table:   "inventory_items",
			Columns: []string{"id", "sku", "qty_on_hand"},
			Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
			Limit:   10,
		})
		return qErr
	}); err != nil {
		t.Fatalf("select inventory_items: %v", err)
	}
	qtyBySKU := map[string]int64{}
	for _, row := range invItemsSel.Rows {
		if row["qty_on_hand"] == nil {
			t.Fatalf("inventory_items %s qty_on_hand = nil, want integer", stringValue(row["sku"]))
		}
		qtyBySKU[stringValue(row["sku"])] = int64Value(row["qty_on_hand"])
	}
	if qtyBySKU["MED-0001"] != 40 || qtyBySKU["MED-0002"] != 0 {
		t.Fatalf("inventory qty_on_hand mismatch (want MED-0001=40, MED-0002=0): %+v", qtyBySKU)
	}

	// 4. warehouses.capacity_pct is omitted (nil) when no active warehouse_reorder_rules exist,
	//    returns 0 when an active rule exists with 0 stock, and is unclamped (> 100) on overfill.
	selectWarehouses := func() []erpwire.Row {
		t.Helper()
		var sel erpwire.Selection
		if err := rt.erpStore.Read(actorCtx, actor, func(tx erpwire.ReadTx) error {
			var qErr error
			sel, qErr = tx.Select(actorCtx, erpwire.Select{
				Table:   "warehouses",
				Columns: []string{"id", "code", "capacity_pct"},
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}},
				Limit:   10,
			})
			return qErr
		}); err != nil {
			t.Fatalf("select warehouses: %v", err)
		}
		return sel.Rows
	}
	for _, row := range selectWarehouses() {
		if row["capacity_pct"] != nil {
			t.Fatalf("warehouse %q capacity_pct without reorder rule = %#v, want nil", stringValue(row["code"]), row["capacity_pct"])
		}
	}

	if _, err := adminPool.Exec(ctx, `
		INSERT INTO public.warehouse_reorder_rules (org_id, product_id, warehouse_id, reorder_min, reorder_max, reorder_qty, active)
		VALUES ($1::uuid, $4::uuid, $3::uuid, 10, 500, 10, false),
		       ($1::uuid, $2::uuid, $3::uuid, 20, 30, 10, true),
		       ($1::uuid, $4::uuid, (SELECT id FROM public.warehouses WHERE org_id = $1::uuid AND is_default = true), 10, 50, 20, true)
	`, orgID, prod1ID, whID, prod2ID); err != nil {
		t.Fatalf("insert warehouse_reorder_rules: %v", err)
	}
	capAfter := map[string]any{}
	for _, row := range selectWarehouses() {
		capAfter[stringValue(row["code"])] = row["capacity_pct"]
	}
	if v, ok := capAfter["WH-B1"].(int); !ok || v != 133 {
		t.Fatalf("WH-B1 unclamped capacity_pct = %#v, want 133", capAfter["WH-B1"])
	}
	if capAfter["WH-B2"] != nil {
		t.Fatalf("WH-B2 capacity_pct without rule = %#v, want nil", capAfter["WH-B2"])
	}

	// Also verify through the actual agent tools (list_invoices, list_expenses, list_inventory_products).
	var tracker agent.TaintTracker
	now := time.Now()
	invToolJSON, _, _, ok := rt.executeAgentTool(actorCtx, req, actor, &tracker, nil, now, "list_invoices", `{"status":"overdue"}`)
	if !ok || !strings.Contains(invToolJSON, "บริษัท สาธิตประกันภัย จำกัด") || !strings.Contains(invToolJSON, "850,000.00") {
		t.Fatalf("list_invoices ok=%v json=%s", ok, invToolJSON)
	}
	expToolJSON, _, _, ok := rt.executeAgentTool(actorCtx, req, actor, &tracker, nil, now, "list_expenses", `{"status":"pending"}`)
	if !ok || !strings.Contains(expToolJSON, "1,800.00") {
		t.Fatalf("list_expenses ok=%v json=%s", ok, expToolJSON)
	}
	stockToolJSON, _, _, ok := rt.executeAgentTool(actorCtx, req, actor, &tracker, nil, now, "list_inventory_products", `{}`)
	if !ok {
		t.Fatalf("list_inventory_products failed: %s", stockToolJSON)
	}
	var stockPayload struct {
		InventoryItems []struct {
			SKU       string `json:"sku"`
			QtyOnHand *int   `json:"qty_on_hand"`
		} `json:"inventory_items"`
		Warehouses []struct {
			Code        string `json:"code"`
			CapacityPct *int   `json:"capacity_pct"`
		} `json:"warehouses"`
	}
	if err := json.Unmarshal([]byte(stockToolJSON), &stockPayload); err != nil {
		t.Fatalf("unmarshal list_inventory_products: %v (%s)", err, stockToolJSON)
	}
	toolQty := map[string]*int{}
	for _, it := range stockPayload.InventoryItems {
		toolQty[it.SKU] = it.QtyOnHand
	}
	if toolQty["MED-0001"] == nil || *toolQty["MED-0001"] != 40 || toolQty["MED-0002"] == nil || *toolQty["MED-0002"] != 0 {
		t.Fatalf("tool inventory qty mismatch: %+v (%s)", toolQty, stockToolJSON)
	}
	toolCap := map[string]*int{}
	for _, wh := range stockPayload.Warehouses {
		toolCap[wh.Code] = wh.CapacityPct
	}
	if toolCap["WH-B1"] == nil || *toolCap["WH-B1"] != 133 {
		t.Fatalf("tool WH-B1 capacity_pct mismatch (want 133): %+v (%s)", toolCap, stockToolJSON)
	}
	if toolCap["WH-B2"] != nil {
		t.Fatalf("tool WH-B2 capacity_pct without rule = %v, want nil (%s)", *toolCap["WH-B2"], stockToolJSON)
	}
	foundEmptyDefaultWithRule := false
	for code, capVal := range toolCap {
		if code != "WH-B1" && code != "WH-B2" {
			foundEmptyDefaultWithRule = true
			if capVal == nil || *capVal != 0 {
				t.Fatalf("default warehouse %q with active rule and 0 stock = %v, want 0 (%s)", code, capVal, stockToolJSON)
			}
		}
	}
	if !foundEmptyDefaultWithRule {
		t.Fatalf("missing default warehouse in tool payload: %s", stockToolJSON)
	}
}

type stubCompatSelectReader struct {
	fn func(ctx context.Context, q erpwire.Select) (erpwire.Selection, error)
}

func (r stubCompatSelectReader) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	return r.fn(ctx, q)
}

func TestPGCompatInventoryAndWarehouseOmitOnErrorOr2000Cap(t *testing.T) {
	t.Parallel()
	whID := uuid.NewString()

	cases := []struct {
		name   string
		table  string
		cols   []string
		outKey string
		reader stubCompatSelectReader
	}{
		// inventory_items cases left out: #969 returns the stock_balances error and pages past 2000 rows (pg_compat_inventory_test.go).
		{
			name:   "warehouse_rules_error",
			table:  "warehouses",
			cols:   []string{"id", "org_id", "code", "capacity_pct"},
			outKey: "capacity_pct",
			reader: stubCompatSelectReader{fn: func(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
				if q.Table == "warehouse_reorder_rules" {
					return erpwire.Selection{}, errors.New("rules unavailable")
				}
				return erpwire.Selection{Rows: []erpwire.Row{{"id": whID, "org_id": "o1", "code": "WH-1"}}}, nil
			}},
		},
		{
			name:   "warehouse_stock_balances_error",
			table:  "warehouses",
			cols:   []string{"id", "org_id", "code", "capacity_pct"},
			outKey: "capacity_pct",
			reader: stubCompatSelectReader{fn: func(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
				switch q.Table {
				case "warehouse_reorder_rules":
					return erpwire.Selection{Rows: []erpwire.Row{{"warehouse_id": whID, "reorder_max": json.Number("50"), "active": true}}}, nil
				case "stock_balances":
					return erpwire.Selection{}, errors.New("balances unavailable")
				default:
					return erpwire.Selection{Rows: []erpwire.Row{{"id": whID, "org_id": "o1", "code": "WH-1"}}}, nil
				}
			}},
		},
		{
			name:   "warehouse_rules_2000_cap",
			table:  "warehouses",
			cols:   []string{"id", "org_id", "code", "capacity_pct"},
			outKey: "capacity_pct",
			reader: stubCompatSelectReader{fn: func(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
				if q.Table == "warehouse_reorder_rules" {
					rows := make([]erpwire.Row, 2000)
					for i := range rows {
						rows[i] = erpwire.Row{"warehouse_id": whID, "reorder_max": json.Number("50"), "active": true}
					}
					return erpwire.Selection{Rows: rows}, nil
				}
				return erpwire.Selection{Rows: []erpwire.Row{{"id": whID, "org_id": "o1", "code": "WH-1"}}}, nil
			}},
		},
		{
			name:   "warehouse_stock_balances_2000_cap",
			table:  "warehouses",
			cols:   []string{"id", "org_id", "code", "capacity_pct"},
			outKey: "capacity_pct",
			reader: stubCompatSelectReader{fn: func(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
				switch q.Table {
				case "warehouse_reorder_rules":
					return erpwire.Selection{Rows: []erpwire.Row{{"warehouse_id": whID, "reorder_max": json.Number("50"), "active": true}}}, nil
				case "stock_balances":
					rows := make([]erpwire.Row, 2000)
					for i := range rows {
						rows[i] = erpwire.Row{"warehouse_id": whID, "quantity": json.Number("1")}
					}
					return erpwire.Selection{Rows: rows}, nil
				default:
					return erpwire.Selection{Rows: []erpwire.Row{{"id": whID, "org_id": "o1", "code": "WH-1"}}}, nil
				}
			}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel, err := compatSelect(context.Background(), tc.reader, erpwire.Actor{}, erpwire.Select{
				Table:   tc.table,
				Columns: tc.cols,
			})
			if err != nil {
				t.Fatalf("compatSelect: %v", err)
			}
			if len(sel.Rows) != 1 {
				t.Fatalf("rows=%d, want 1", len(sel.Rows))
			}
			if sel.Rows[0][tc.outKey] != nil {
				t.Fatalf("%s = %#v, want nil (omitted)", tc.outKey, sel.Rows[0][tc.outKey])
			}
		})
	}
}
