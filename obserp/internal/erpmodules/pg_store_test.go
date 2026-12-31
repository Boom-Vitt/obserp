package erpmodules

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPGApprovalExecutesExactlyOnce(t *testing.T) {
	ctx := t.Context()
	admin, openApp := startPG(t)
	app := openApp()
	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	store, err := OpenPGStore(ctx, app, "org-approval", false, now)
	if err != nil {
		t.Fatal(err)
	}
	req := ApprovalDecision{ID: "apr-qa-approve", Approve: true, Checker: "owner", Action: "draft_journal_entry",
		Payload: []byte(`{"date":"2026-12-02","lines":[{"account":"5240","debit_satang":10701},{"account":"2110","credit_satang":10701}]}`)}
	first, err := Apply(ctx, store, OpDecideApproval, req, now)
	if err != nil || first.RecordRef == "" || !first.LedgerMutated {
		t.Fatalf("approve = %+v, %v", first, err)
	}
	app.Close()
	app = openApp()
	store, err = OpenPGStore(ctx, app, "org-approval", false, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := Apply(ctx, store, OpDecideApproval, req, now.Add(time.Hour))
	if err != nil || repeat != first {
		t.Fatalf("retry after reopen = %+v, %v, want %+v", repeat, err, first)
	}
	req.Approve = false
	if _, err := Apply(ctx, store, OpDecideApproval, req, now); !errors.Is(err, ErrApprovalDecided) {
		t.Fatalf("opposite decision = %v", err)
	}
	req.ID = "apr-qa-reject"
	rejected, err := Apply(ctx, store, OpDecideApproval, req, now)
	if err != nil || rejected.RecordRef != "" || rejected.LedgerMutated {
		t.Fatalf("reject = %+v, %v", rejected, err)
	}
	var count, rows int
	var total int64
	err = admin.QueryRow(ctx, `select count(*), sum(total_satang),
		(select count(*) from public.erp_book_events where organization_id = 'org-approval' and kind = 'decide_approval')
		from public.erp_journal_entries where organization_id = 'org-approval'`).Scan(&count, &total, &rows)
	if err != nil || count != 1 || total != 10701 || rows != 2 {
		t.Fatalf("SQL count=%d amount=%d decisions=%d, %v", count, total, rows, err)
	}
}

func TestPGStoreKeepsBooksAcrossRestart(t *testing.T) {
	ctx := context.Background()
	admin, openApp := startPG(t)
	app := openApp()
	// Nanoseconds on purpose: the store runs each write at the microsecond it stores.
	now := time.Date(2026, 12, 21, 3, 4, 5, 123456789, time.UTC)
	today := BusinessDate(now)

	a, err := OpenPGStore(ctx, app, "org-a", true, now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := OpenPGStore(ctx, app, "org-b", false, now)
	if err != nil {
		t.Fatal(err)
	}
	accept := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	refuse := func(name string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("%s = %v, want %v", name, err, want)
		}
	}
	je, err := Apply(ctx, a, OpPostJournal, JournalRequest{Date: today, Memo: "Insurer GOP remittance", Lines: []JournalLine{
		{Account: acctBank, DebitSatang: 1_250_000_00}, {Account: acctPatientAR, CreditSatang: 1_250_000_00}}}, now)
	accept("balanced entry", err)
	_, err = Apply(ctx, a, OpPostJournal, JournalRequest{Date: today, Lines: []JournalLine{
		{Account: "5240", DebitSatang: 100_00}, {Account: acctBank, CreditSatang: 99_99}}}, now)
	refuse("unbalanced entry", err, ErrUnbalanced)
	_, err = Apply(ctx, a, OpClosePeriod, PeriodCloseRequest{Period: "2026-11"}, now)
	accept("close 2026-11", err)
	_, err = Apply(ctx, a, OpPostJournal, JournalRequest{Date: "2026-11-15", Lines: []JournalLine{
		{Account: "5240", DebitSatang: 100_00}, {Account: acctBank, CreditSatang: 100_00}}}, now)
	refuse("backdated entry", err, ErrPeriodClosed)
	_, err = Apply(ctx, a, OpReconcileBank, BankReconcileRequest{BankLineID: "BSL-0004", EntryID: je.ID}, now)
	accept("bank reconciliation", err)
	utilities, err := Apply(ctx, a, OpPostJournal, JournalRequest{Date: today, Memo: "Electricity", Lines: []JournalLine{
		{Account: "5240", DebitSatang: 84_321_07}, {Account: acctBank, CreditSatang: 84_321_07}}}, now)
	accept("utilities entry", err)
	_, err = Apply(ctx, a, OpPostJournal, JournalRequest{Date: today, Reverses: utilities.ID}, now)
	accept("reversal", err)
	_, err = Apply(ctx, a, OpAllocateFEFO, AllocationRequest{SKU: "MED-PARA-500", Qty: 120, Warehouse: "WH-PHARM", Department: "OPD", EncounterRef: "VN-69-0001"}, now)
	accept("FEFO issue", err)
	_, err = Apply(ctx, a, OpMatchVendorBill, ThreeWayMatchRequest{PONo: "PO-2026-0122", BillNo: "SMS-INV-90210",
		Lines: []BillLine{{SKU: "SUP-GAUZE-4", Qty: 6_000, UnitPriceSatang: 12_50}}}, now)
	accept("three-way match", err)
	_, err = Apply(ctx, a, OpCreateWorkOrder, WorkOrderRequest{EquipmentCode: "BME-VENT-01", Type: "corrective", Priority: "high", Summary: "Pressure alarm fault"}, now)
	accept("work order", err)
	_, err = Apply(ctx, a, OpCreateTicket, TicketRequest{Category: "it", Priority: "medium", Location: "Ward 5A", Summary: "Label printer offline"}, now)
	accept("ticket", err)
	_, err = Apply(ctx, a, OpRecordLeave, LeaveRequest{EmployeeID: "EMP-019", LeaveType: LeavePaternity, StartDate: today, Days: 5, ChildBirthDate: today}, now)
	accept("paternity leave", err)
	_, err = Apply(ctx, b, OpPostJournal, JournalRequest{Date: today, Memo: "Owner capital", Lines: []JournalLine{
		{Account: "1110", DebitSatang: 500_00}, {Account: "3110", CreditSatang: 500_00}}}, now)
	accept("org-b entry", err)
	const accepted = 10 // org-a writes above, after its open event

	before := overviewJSON(t, a, now)
	// A write whose commit fails is dropped from memory too.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Apply(cancelled, a, OpCreateTicket, TicketRequest{Category: "it", Priority: "low", Location: "Lobby", Summary: "Lost write"}, now); err == nil {
		t.Fatal("a write whose commit failed was accepted")
	}
	if got := overviewJSON(t, a, now); got != before {
		t.Fatal("the book kept a write that never committed")
	}

	// Restart: a new pool and new stores. The stored open event wins over the
	// arguments, so the demonstration is rebuilt at its original instant.
	app.Close()
	app = openApp()
	a, err = OpenPGStore(ctx, app, "org-a", false, now.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got := overviewJSON(t, a, now); got != before {
		t.Fatalf("reloaded book differs:\n got %s\nwant %s", got, before)
	}
	ov, err := a.Overview(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Persistence != "postgres" || !ov.Demo || ov.Accounting.LockDate != "2026-11-30" || len(ov.HR.Leave) == 0 ||
		ov.HR.Leave[0].EmployeeID != "EMP-019" || ov.Operations.Tickets[0].Summary != "Label printer offline" {
		t.Fatalf("reloaded overview: persistence %q demo %v lock %s", ov.Persistence, ov.Demo, ov.Accounting.LockDate)
	}

	// Zero satang drift: the journal rows in PostgreSQL sum to the book's trial balance.
	tb := map[string][2]int64{}
	for _, row := range ov.Accounting.TrialBalance.Rows {
		tb[row.Account] = [2]int64{row.DebitSatang, row.CreditSatang}
	}
	stored := map[string][2]int64{}
	var entries, events int
	var lock string
	asOrg(t, app, "org-a", func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `select account, sum(debit_satang)::bigint, sum(credit_satang)::bigint from public.erp_journal_lines group by account`)
		var account string
		var debit, credit int64
		if _, err := pgx.ForEachRow(rows, []any{&account, &debit, &credit}, func() error {
			stored[account] = [2]int64{debit, credit}
			return nil
		}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `select (select count(*) from public.erp_journal_entries), (select count(*) from public.erp_book_events),
			(select max(lock_date)::text from public.erp_closed_periods)`).Scan(&entries, &events, &lock)
	})
	if !ov.Accounting.TrialBalance.Balanced || len(tb) == 0 || !mapsEqual(stored, tb) {
		t.Fatalf("satang drift: stored %v, book %v", stored, tb)
	}
	if entries != ov.Accounting.JournalCount || events != 1+accepted || lock != ov.Accounting.LockDate {
		t.Fatalf("stored %d entries %d events lock %s; book %d entries lock %s", entries, events, lock, ov.Accounting.JournalCount, ov.Accounting.LockDate)
	}

	// Tenant isolation, in the store and in the database.
	b, err = OpenPGStore(ctx, app, "org-b", true, now)
	if err != nil {
		t.Fatal(err)
	}
	ovB, err := b.Overview(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if ovB.Demo || ovB.Accounting.JournalCount != 1 || ovB.Accounting.JournalEntries[0].Memo != "Owner capital" || len(ovB.Operations.Tickets) != 0 {
		t.Fatalf("org-b sees %d entries, demo %v", ovB.Accounting.JournalCount, ovB.Demo)
	}
	var leaked, bEvents int
	asOrg(t, app, "org-b", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select (select count(*) from public.erp_journal_lines where organization_id = 'org-a'), (select count(*) from public.erp_book_events)`).Scan(&leaked, &bEvents)
	})
	if leaked != 0 || bEvents != 2 {
		t.Fatalf("org-b reads %d org-a lines and %d events", leaked, bEvents)
	}
	var unscoped int
	asOrg(t, app, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*) from public.erp_book_events`).Scan(&unscoped)
	})
	if unscoped != 0 {
		t.Fatalf("a transaction that names no organisation reads %d events", unscoped)
	}
	for name, stmt := range map[string]string{
		"cross-tenant insert": `insert into public.erp_book_events (organization_id, seq, kind, payload, created_at) values ('org-a', 99, 'open', '{}', now())`,
		"update":              `update public.erp_journal_lines set debit_satang = debit_satang + 1`,
		"delete":              `delete from public.erp_book_events`,
	} {
		if err := asOrgErr(app, "org-b", stmt); sqlState(err) != "42501" {
			t.Errorf("%s as org-b = %v, want 42501", name, err)
		}
	}
	var total int
	if err := admin.QueryRow(ctx, `select count(distinct organization_id) from public.erp_book_events`).Scan(&total); err != nil || total != 2 {
		t.Fatalf("organisations stored = %d, %v", total, err)
	}

	// Two daemons on one book: the database refuses the stale writer, which reloads and retries.
	stale, err := OpenPGStore(ctx, app, "org-a", false, now)
	if err != nil {
		t.Fatal(err)
	}
	ticket := TicketRequest{Category: "facility", Priority: "high", Location: "Ward 5A", Summary: "Door closer broken"}
	_, err = Apply(ctx, a, OpCreateTicket, ticket, now)
	accept("ticket from the first daemon", err)
	_, err = Apply(ctx, stale, OpCreateTicket, ticket, now)
	refuse("ticket from a stale daemon", err, ErrBookChanged)
	retried, err := Apply(ctx, stale, OpCreateTicket, ticket, now)
	accept("retried ticket", err)
	if retried.No != "HD-00007" {
		t.Fatalf("retried ticket %s, want HD-00007 after the other daemon's HD-00006", retried.No)
	}

	// Concurrent writes to one store serialise; every one commits once.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			_, err := Apply(ctx, stale, OpCreateTicket, ticket, now)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		accept("concurrent ticket", err)
	}
	var tickets int
	asOrg(t, app, "org-a", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*) from public.erp_book_events where kind = 'create_ticket'`).Scan(&tickets)
	})
	if tickets != 1+2+8 {
		t.Fatalf("stored ticket events = %d, want 11", tickets)
	}
}

func overviewJSON(t *testing.T, s *PGStore, now time.Time) string {
	t.Helper()
	ov, err := s.Overview(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(ov)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mapsEqual(x, y map[string][2]int64) bool {
	if len(x) != len(y) {
		return false
	}
	for k, v := range x {
		if y[k] != v {
			return false
		}
	}
	return true
}

// asOrg runs fn as the store does: the daemon role, scoped to one organisation.
func asOrg(t *testing.T, pool *pgxpool.Pool, org string, fn func(pgx.Tx) error) {
	t.Helper()
	if err := scoped(pool, org, fn); err != nil {
		t.Fatal(err)
	}
}

func asOrgErr(pool *pgxpool.Pool, org, stmt string) error {
	return scoped(pool, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), stmt)
		return err
	})
}

func scoped(pool *pgxpool.Pool, org string, fn func(pgx.Tx) error) error {
	ctx := context.Background()
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select set_config('role', 'boombignose_app', true), set_config('app.organization_id', $1, true)`, org); err != nil {
			return err
		}
		return fn(tx)
	})
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// startPG boots a throwaway PostgreSQL cluster in t.TempDir() and applies the
// store migration. No Docker: it runs the native initdb and postgres from
// OBSERP_TEST_PG_BIN, the installed obserp.app bundle, or PATH, and skips when
// none is installed. It listens on a free 127.0.0.1 port that is never one of
// the live databases or daemons. It returns a superuser pool and a function
// opening pools that log in like the native daemon (boombignose_rest, NOINHERIT).
func startPG(t *testing.T) (*pgxpool.Pool, func() *pgxpool.Pool) {
	t.Helper()
	bin := pgBinDir(t)
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	lib := filepath.Join(bin, "..", "lib")
	env := append(os.Environ(), "DYLD_LIBRARY_PATH="+lib, "LD_LIBRARY_PATH="+lib)
	initdb := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-U", "postgres", "--auth=trust", "-E", "UTF8", "--no-locale")
	initdb.Env = env
	if out, err := initdb.CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v\n%s", err, out)
	}
	port := freePort(t)
	logPath := filepath.Join(dir, "postgres.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	// No unix socket: a temp path can pass the 104-byte socket limit.
	server := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-p", port,
		"-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=", "-c", "fsync=off")
	server.Env, server.Stdout, server.Stderr = env, logFile, logFile
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Signal(os.Interrupt) // fast shutdown
		done := make(chan struct{})
		go func() { _ = server.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			_ = server.Process.Kill()
			<-done
		}
		_ = logFile.Close()
	})
	connect := func(user string) *pgxpool.Pool {
		t.Helper()
		cfg, err := pgxpool.ParseConfig("postgres://" + user + "@127.0.0.1:" + port + "/postgres?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		cfg.MaxConns = 4
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err == nil {
				if err = pool.Ping(context.Background()); err == nil {
					t.Cleanup(pool.Close)
					return pool
				}
				pool.Close()
			}
			if time.Now().After(deadline) {
				logs, _ := os.ReadFile(logPath)
				t.Fatalf("postgres did not accept %s: %v\n%s", user, err, logs)
			}
		}
	}
	admin := connect("postgres")
	migration, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "migrations", "20261230000000_erp_hospital_pg_store.sql"))
	if err != nil {
		t.Fatal(err)
	}
	// The daemon's login exists before the migration, as in an installed bundle.
	for _, stmt := range []string{"create role boombignose_rest login noinherit", string(migration)} {
		if _, err := admin.Exec(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return admin, func() *pgxpool.Pool { return connect("boombignose_rest") }
}

func pgBinDir(t *testing.T) string {
	t.Helper()
	has := func(dir string) bool {
		_, errInit := os.Stat(filepath.Join(dir, "initdb"))
		_, errServer := os.Stat(filepath.Join(dir, "postgres"))
		return dir != "" && errInit == nil && errServer == nil
	}
	if dir := os.Getenv("OBSERP_TEST_PG_BIN"); dir != "" {
		if !has(dir) {
			t.Fatalf("OBSERP_TEST_PG_BIN=%s holds no initdb and postgres", dir)
		}
		return dir
	}
	dirs := []string{"/Applications/obserp.app/Contents/Resources/bundle/postgres/bin"}
	if path, err := exec.LookPath("initdb"); err == nil {
		dirs = append(dirs, filepath.Dir(path))
	}
	for _, dir := range dirs {
		if has(dir) {
			return dir
		}
	}
	t.Skip("no native PostgreSQL: set OBSERP_TEST_PG_BIN to a directory holding initdb and postgres")
	return ""
}

// freePort is a free loopback port, never one a live database or daemon uses.
func freePort(t *testing.T) string {
	t.Helper()
	for {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		_ = l.Close()
		if !slices.Contains([]int{54329, 54429, 54339, 54331, 3100, 3200, 3443}, port) {
			return strconv.Itoa(port)
		}
	}
}

func TestERPSignedWritesKeepMakersAcrossReopen(t *testing.T) {
	ctx := t.Context()
	_, app := startPG(t)
	pool := app()
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	open := func() *PGStore {
		t.Helper()
		store, err := OpenPGStore(ctx, pool, "org-sod", true, now)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	const maker = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	const checker = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	po := PurchaseOrder{No: "PO-SOD", Supplier: "Vendor", Date: "2026-12-21", Lines: []POLine{{SKU: "SUP-GAUZE-4", Qty: 1, UnitPriceSatang: 500}}}
	if _, err := Apply(ctx, store, OpOrderBy, Signed[PurchaseOrder]{UserID: maker, Input: po}, now); err != nil {
		t.Fatal(err)
	}
	payroll := PayrollRequest{Period: "2026-12", Lines: []PayrollLineRequest{{EmployeeRef: "EMP-001", MonthlySalarySatang: 2_000_000}}}
	if _, err := Apply(ctx, store, OpPreparePayroll, Signed[PayrollRequest]{UserID: maker, Input: payroll}, now); err != nil {
		t.Fatal(err)
	}
	pool.Close()
	pool = app()
	store = open()
	grn := GoodsReceipt{No: "GRN-SOD", PONo: po.No, Date: po.Date, Lines: []ReceiptLine{{SKU: "SUP-GAUZE-4", LotNo: "LOT-SOD", Warehouse: "WH-MAIN", Qty: 1}}}
	if _, err := Apply(ctx, store, OpReceiveBy, Signed[GoodsReceipt]{UserID: strings.ToUpper(maker), Input: grn}, now); !errors.Is(err, ErrSeparation) {
		t.Fatalf("same maker: %v", err)
	}
	if _, err := Apply(ctx, store, OpReceiveBy, Signed[GoodsReceipt]{UserID: checker, Input: grn}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, store, OpApprovePayroll, Signed[PayrollRequest]{UserID: checker, Input: payroll}, now); err != nil {
		t.Fatal(err)
	}
}

func TestPGStoreDemoUpgradeSafeAndIdempotent(t *testing.T) {
	ctx := t.Context()
	_, openApp := startPG(t)
	pool := openApp()
	now := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)

	// 1. Open org-demo-empty with demo=false (produces seq=1 kind='open' {"demo":false}).
	s1, err := OpenPGStore(ctx, pool, "org-demo-empty", false, now)
	if err != nil {
		t.Fatal(err)
	}
	ov1, err := s1.Overview(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if ov1.Demo || ov1.Accounting.JournalCount != 0 {
		t.Fatalf("expected empty non-demo book initially, got demo=%v journals=%d", ov1.Demo, ov1.Accounting.JournalCount)
	}

	// 2. Reopen with demo=false (prod): MUST stay empty.
	sProd, err := OpenPGStore(ctx, pool, "org-demo-empty", false, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	ovProd, err := sProd.Overview(ctx, now)
	if err != nil || ovProd.Demo || ovProd.Accounting.JournalCount != 0 {
		t.Fatalf("prod reopen must stay empty: demo=%v journals=%d err=%v", ovProd.Demo, ovProd.Accounting.JournalCount, err)
	}

	// 3. Reopen with demo=true (OBSERP_HOSPITAL_DEMO=1): upgrades safely via seq=2 seed_demo.
	sUp, err := OpenPGStore(ctx, pool, "org-demo-empty", true, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	ovUp, err := sUp.Overview(ctx, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !ovUp.Demo || ovUp.Accounting.JournalCount == 0 || len(ovUp.Operations.Equipment) == 0 {
		t.Fatalf("expected upgraded demo book, got demo=%v journals=%d equip=%d", ovUp.Demo, ovUp.Accounting.JournalCount, len(ovUp.Operations.Equipment))
	}

	// 4. Reopen again after restart with demo=true: idempotent (same seq=2, no duplicate events).
	pool.Close()
	pool = openApp()
	sAgain, err := OpenPGStore(ctx, pool, "org-demo-empty", true, now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	ovAgain, err := sAgain.Overview(ctx, now.Add(3*time.Minute))
	if err != nil || !ovAgain.Demo || ovAgain.Accounting.JournalCount != ovUp.Accounting.JournalCount {
		t.Fatalf("idempotent reload mismatch: demo=%v journals=%d want=%d err=%v", ovAgain.Demo, ovAgain.Accounting.JournalCount, ovUp.Accounting.JournalCount, err)
	}
	var eventCount int
	asOrg(t, pool, "org-demo-empty", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*) from public.erp_book_events`).Scan(&eventCount)
	})
	if eventCount != 2 {
		t.Fatalf("expected exactly 2 events (open + seed_demo), got %d", eventCount)
	}
}
