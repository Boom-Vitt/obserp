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
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/ops"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPGCompatInventoryStoreSignalsPostgres(t *testing.T) {
	env := testEnv()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if bundleDir == "" {
		const appBundle = "/Applications/obserp.app/Contents/Resources/bundle"
		if info, err := os.Stat(filepath.Join(appBundle, "postgres", "bin")); err == nil && info.IsDir() {
			bundleDir = appBundle
		}
	}
	if bundleDir == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE or install /Applications/obserp.app to run PostgreSQL inventory test")
	}
	if os.Getenv("OBSERP_PG_BIN") == "" {
		if info, err := os.Stat(filepath.Join(bundleDir, "postgres", "bin", "postgres")); err == nil && !info.IsDir() {
			t.Setenv("OBSERP_PG_BIN", filepath.Join(bundleDir, "postgres", "bin"))
		}
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}

	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp("", "obserp-compat-inv-")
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

	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := adminPool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	signed := func(user, q string, args ...any) {
		t.Helper()
		tx, err := adminPool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "select set_config('request.jwt.claim.sub',$1,true)", user); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) {
				t.Fatalf("%s: %s (%s)", q, pgErr.Message, pgErr.Code)
			}
			t.Fatalf("%s: %v", q, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	orgID := uuid.NewString()
	makerID := uuid.NewString()
	checkerID := uuid.NewString()
	memberID := uuid.NewString()
	sessionID := uuid.NewString()
	memberEmail := "inv-member@creamledger.test"

	execSQL(`UPDATE private.authentication_policy SET totp_required = false WHERE singleton`)
	execSQL(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'Inv PG Test', 'inv-pg-' || $1)`, orgID)
	for i, uid := range []string{makerID, checkerID} {
		execSQL(`INSERT INTO auth.users (id, email, email_confirmed_at) VALUES ($1::uuid, $2, now())`, uid, fmt.Sprintf("inv-admin-%d@creamledger.test", i))
		execSQL(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, orgID, uid)
	}
	execSQL(`INSERT INTO auth.users (id, email, email_confirmed_at) VALUES ($1::uuid, $2, now())`, memberID, memberEmail)
	execSQL(`INSERT INTO auth.sessions (id, user_id, aal, not_after) VALUES ($1::uuid, $2::uuid, 'aal1', now() + interval '1 hour')`, sessionID, memberID)
	execSQL(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, orgID, memberID)
	execSQL(`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, orgID, memberID)
	execSQL(`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, 'warehouse')`, orgID, memberID)
	execSQL(`INSERT INTO public.org_sites (org_id, site_code, name) VALUES ($1::uuid, '00001', 'Branch 00001')`, orgID)
	execSQL(`INSERT INTO public.org_branches (org_id, branch_code, name) VALUES ($1::uuid, '00001', 'Branch 00001') ON CONFLICT DO NOTHING`, orgID)
	signed(makerID, `INSERT INTO public.staff_role_bindings (org_id, user_id, role_key, site_codes) VALUES ($1::uuid, $2::uuid, 'warehouse', '{00001}')`, orgID, memberID)
	signed(checkerID, `UPDATE public.staff_role_bindings SET active = true, approved_by = $3::uuid WHERE org_id = $1::uuid AND user_id = $2::uuid AND role_key = 'warehouse'`, orgID, memberID, checkerID)

	whPharm := uuid.NewString()
	whMedsup := uuid.NewString()
	// Both stores sit in branch 00001: a reader bound to 00001 never sees a store without a branch (owner answer of
	// 2026-12-11 on item 266).
	execSQL(`INSERT INTO public.warehouses (id, org_id, code, name, active, home_branch) VALUES
		($1::uuid, $3::uuid, 'PHARM', 'คลังยาเภสัชกรรม', true, '00001'),
		($2::uuid, $3::uuid, 'MEDSUP', 'คลังเวชภัณฑ์', true, '00001')`, whPharm, whMedsup, orgID)

	pMulti := uuid.NewString()
	pExp := uuid.NewString()
	pLow := uuid.NewString()
	pZeroLot := uuid.NewString()
	pPast := uuid.NewString()
	execSQL(`INSERT INTO public.products (id, org_id, sku, name, type, is_stockable, home_branch, reorder_min) VALUES
		($1::uuid, $6::uuid, 'DRG-MULTI', 'Multi-store Drug', 'goods', true, '00001', 10),
		($2::uuid, $6::uuid, 'DRG-EXP', 'Near-Expiry Drug', 'goods', true, NULL, 10),
		($3::uuid, $6::uuid, 'DRG-LOW', 'Low-Stock Drug', 'goods', true, NULL, 10),
		($4::uuid, $6::uuid, 'SUP-ZERO-LOT', 'Depleted-Lot Supply', 'goods', true, NULL, 10),
		($5::uuid, $6::uuid, 'DRG-PAST', 'Expired Drug', 'goods', true, NULL, 10)`,
		pMulti, pExp, pLow, pZeroLot, pPast, orgID)

	execSQL(`INSERT INTO public.stock_balances (org_id, product_id, warehouse_id, quantity) VALUES
		($1::uuid, $2::uuid, $7::uuid, 30),
		($1::uuid, $2::uuid, $8::uuid, 80),
		($1::uuid, $3::uuid, $7::uuid, 60),
		($1::uuid, $4::uuid, $7::uuid, 15),
		($1::uuid, $5::uuid, $8::uuid, 50),
		($1::uuid, $6::uuid, $7::uuid, 45)`,
		orgID, pMulti, pExp, pLow, pZeroLot, pPast, whPharm, whMedsup)

	today := time.Now().In(time.FixedZone("ICT", 7*60*60))
	dayOffset := func(days int) string {
		return today.AddDate(0, 0, days).Format(time.DateOnly)
	}
	execSQL(`INSERT INTO public.stock_lots (org_id, product_id, warehouse_id, lot_number, expiry_date, quantity) VALUES
		($1::uuid, $2::uuid, $8::uuid, 'LOT-MULTI', $9::date, 80),
		($1::uuid, $3::uuid, $7::uuid, 'LOT-EXP', $10::date, 60),
		($1::uuid, $4::uuid, $7::uuid, 'LOT-LOW', $11::date, 15),
		($1::uuid, $5::uuid, $8::uuid, 'LOT-ZERO', $12::date, 0),
		($1::uuid, $5::uuid, $8::uuid, 'LOT-ZERO-PAST', $13::date, 0),
		($1::uuid, $5::uuid, $8::uuid, 'LOT-SAFE', $14::date, 50),
		($1::uuid, $6::uuid, $7::uuid, 'LOT-PAST', $15::date, 45)`,
		orgID, pMulti, pExp, pLow, pZeroLot, pPast, whPharm, whMedsup,
		dayOffset(180), dayOffset(20), dayOffset(200), dayOffset(10), dayOffset(-3), dayOffset(120), dayOffset(-5))

	execSQL(`INSERT INTO public.warehouse_reorder_rules (org_id, product_id, warehouse_id, reorder_min, reorder_max, reorder_qty, active) VALUES
		($1::uuid, $2::uuid, $8::uuid, 50, 200, 50, true),
		($1::uuid, $3::uuid, $7::uuid, 40, 150, 50, true),
		($1::uuid, $4::uuid, $7::uuid, 40, 150, 50, true),
		($1::uuid, $5::uuid, $8::uuid, 20, 100, 30, true),
		($1::uuid, $6::uuid, $7::uuid, 20, 100, 30, true)`,
		orgID, pMulti, pExp, pLow, pZeroLot, pPast, whPharm, whMedsup)

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		DataDir:         pgData,
		CookieMasterKey: testDaemonKey(31),
	}, "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()

	ts := httptest.NewServer(rt.server)
	defer ts.Close()

	svc, err := nativeauth.NewService(nativeauth.ServiceConfig{
		Store:    rt.authStore,
		HS256Key: jwtSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.MintAccessJWT(
		nativeauth.UserRecord{ID: memberID, Email: memberEmail},
		nativeauth.SessionRecord{ID: sessionID, UserID: memberID, AAL: erpwire.AAL1},
	)
	if err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v2/ops/inventory?qty_on_hand=999&warehouse_code=00002&sort=qty_on_hand&order=warehouse_code", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v2/ops/inventory status=%d body=%s", res.StatusCode, body)
	}

	var payload struct {
		Items []struct {
			SKU           string  `json:"sku"`
			QtyOnHand     float64 `json:"qty_on_hand"`
			WarehouseCode string  `json:"warehouse_code"`
			WarehouseName string  `json:"warehouse_name"`
			Expired       bool    `json:"expired"`
			NearExpiry    bool    `json:"near_expiry"`
			UnderReorder  bool    `json:"under_reorder"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode response: %v (body=%s)", err, body)
	}
	// The directory lists one row per product and warehouse (demo line d31a7ddcc, kept by merge 20261231099100).
	bySKU := make(map[string]struct {
		qty          float64
		whCode       string
		whName       string
		expired      bool
		nearExpiry   bool
		underReorder bool
	}, len(payload.Items))
	for _, it := range payload.Items {
		bySKU[it.SKU+"@"+it.WarehouseCode] = struct {
			qty          float64
			whCode       string
			whName       string
			expired      bool
			nearExpiry   bool
			underReorder bool
		}{it.QtyOnHand, it.WarehouseCode, it.WarehouseName, it.Expired, it.NearExpiry, it.UnderReorder}
	}

	cases := []struct {
		sku          string
		qty          float64
		whCode       string
		whName       string
		expired      bool
		nearExpiry   bool
		underReorder bool
	}{
		{"DRG-MULTI", 30, "PHARM", "คลังยาเภสัชกรรม", false, false, false},
		{"DRG-MULTI", 80, "MEDSUP", "คลังเวชภัณฑ์", false, false, false},
		{"DRG-EXP", 60, "PHARM", "คลังยาเภสัชกรรม", false, true, false},
		{"DRG-LOW", 15, "PHARM", "คลังยาเภสัชกรรม", false, false, true},
		{"SUP-ZERO-LOT", 50, "MEDSUP", "คลังเวชภัณฑ์", false, false, false},
		{"DRG-PAST", 45, "PHARM", "คลังยาเภสัชกรรม", true, false, false},
	}
	for _, tc := range cases {
		got, ok := bySKU[tc.sku+"@"+tc.whCode]
		if !ok {
			t.Fatalf("missing %s in items: %+v", tc.sku, payload.Items)
		}
		if got.qty != tc.qty || got.whCode != tc.whCode || got.whName != tc.whName ||
			got.expired != tc.expired || got.nearExpiry != tc.nearExpiry || got.underReorder != tc.underReorder {
			t.Fatalf("%s = %+v, want qty=%.0f wh=%s/%s expired=%t nearExpiry=%t underReorder=%t",
				tc.sku, got, tc.qty, tc.whCode, tc.whName, tc.expired, tc.nearExpiry, tc.underReorder)
		}
	}
}

type scriptedInventoryStore struct {
	fn func(q erpwire.Select) (erpwire.Selection, error)
}

func (s *scriptedInventoryStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&scriptedInventoryTx{fn: s.fn})
}

func (s *scriptedInventoryStore) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return fn(&scriptedInventoryTx{fn: s.fn})
}

type scriptedInventoryTx struct {
	fn func(q erpwire.Select) (erpwire.Selection, error)
}

func (tx *scriptedInventoryTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	return tx.fn(q)
}

func (tx *scriptedInventoryTx) ReadRPC(context.Context, string, erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *scriptedInventoryTx) Command(context.Context, string, erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *scriptedInventoryTx) Insert(context.Context, erpwire.Insert) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *scriptedInventoryTx) Update(context.Context, string, erpwire.Row, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *scriptedInventoryTx) Delete(context.Context, string, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func inventoryTestMemberActor(t *testing.T, now time.Time) erpwire.Actor {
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
			Role:        erpwire.Member,
			Permissions: []string{"inventory:access"},
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return actor
}

// The compat layer maps inventory_items one to one onto the directory view (97e8c082e: no Go-side enrichment), so a
// failed directory read must fail the request instead of serving an empty list.
func TestPGCompatInventoryDirectoryErrorFailsRequest(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	actor := inventoryTestMemberActor(t, now)
	wantErr := errors.New("directory read failed")
	store := newPGCompatStore(&scriptedInventoryStore{
		fn: func(q erpwire.Select) (erpwire.Selection, error) {
			if q.Table == "erp_inventory_item_directory" {
				return erpwire.Selection{}, wantErr
			}
			return erpwire.Selection{}, nil
		},
	})

	h := ops.NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actor, nil
	}, func() time.Time { return now })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/ops/inventory", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when the directory read fails, got %d body=%s", rec.Code, rec.Body.String())
	}

	err := store.Read(context.Background(), actor, func(tx erpwire.ReadTx) error {
		_, selErr := tx.Select(context.Background(), erpwire.Select{
			Table:   "inventory_items",
			Columns: []string{"id", "qty_on_hand", "near_expiry"},
		})
		return selErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("compat error = %v, want %v", err, wantErr)
	}
}

func TestPGCompatInventorySortAndFilterUseDirectoryColumns(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	actor := inventoryTestMemberActor(t, now)
	rec := &recordingStore{}
	compat := newPGCompatStore(rec)

	err := compat.Read(context.Background(), actor, func(tx erpwire.ReadTx) error {
		_, qErr := tx.Select(context.Background(), erpwire.Select{
			Table:   "inventory_items",
			Columns: []string{"id", "sku", "qty_on_hand", "warehouse_code"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "qty_on_hand", Op: erpwire.Greater, Value: 10},
				{Column: "warehouse_code", Op: erpwire.Equal, Value: "PHARM"},
			},
			Any: [][]erpwire.Predicate{{
				{Column: "warehouse_code", Op: erpwire.Equal, Value: "MEDSUP"},
				{Column: "qty_on_hand", Op: erpwire.Equal, Value: 5},
			}},
			Order: []erpwire.Order{
				{Column: "qty_on_hand", Descending: true},
				{Column: "warehouse_code"},
			},
		})
		return qErr
	})
	if err != nil {
		t.Fatalf("select failed: %v", err)
	}
	// The directory view carries qty_on_hand and warehouse_code as real columns (97e8c082e), so filters and sorts on
	// them reach SQL instead of being dropped.
	wantWhere := []erpwire.Predicate{
		{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
		{Column: "qty_on_hand", Op: erpwire.Greater, Value: 10},
		{Column: "warehouse_code", Op: erpwire.Equal, Value: "PHARM"},
	}
	if !reflect.DeepEqual(rec.lastSelect.Where, wantWhere) {
		t.Fatalf("Where=%+v, want %+v", rec.lastSelect.Where, wantWhere)
	}
	wantAny := [][]erpwire.Predicate{{
		{Column: "warehouse_code", Op: erpwire.Equal, Value: "MEDSUP"},
		{Column: "qty_on_hand", Op: erpwire.Equal, Value: 5},
	}}
	if !reflect.DeepEqual(rec.lastSelect.Any, wantAny) {
		t.Fatalf("Any=%+v, want %+v", rec.lastSelect.Any, wantAny)
	}
	wantOrder := []erpwire.Order{{Column: "qty_on_hand", Descending: true}, {Column: "warehouse_code"}}
	if !reflect.DeepEqual(rec.lastSelect.Order, wantOrder) {
		t.Fatalf("Order=%+v, want %+v", rec.lastSelect.Order, wantOrder)
	}
}
