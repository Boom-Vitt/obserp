package hospital

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPGStoreKeepsBackOfficeWorkflows(t *testing.T) {
	ctx := t.Context()
	admin, openApp := startPG(t)
	app := openApp()
	now := time.Date(2026, 12, 21, 3, 4, 5, 0, time.UTC)
	store, err := OpenPGStore(ctx, app, "org-workflow", true, now)
	if err != nil {
		t.Fatal(err)
	}
	submit := func(kind, body string) WorkflowRecord {
		t.Helper()
		record, err := store.RecordWorkflow(ctx, kind, []byte(body), now)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		return record
	}
	fee := submit(WorkflowDoctorFee, `{"ref":"QA-DF","input":{"period":"2026-12","doctors":[{"doctor_ref":"QA-DR","contracts":[{"income_type":"40(6)","fixed_satang":10000}]}]}}`)
	vat := submit(WorkflowMixedVAT, `{"branch":"00000","period":"2026-12","input":{"revenue":[{"class":"MEDICAL","amount_satang":90000},{"class":"COSMETIC","amount_satang":10000}],"common_input_vat_satang":10700}}`)
	if fee.TaxSatang != 300 || vat.Status != VATRuleExempt90 || vat.TaxSatang != 0 {
		t.Fatalf("fee=%+v VAT=%+v", fee, vat)
	}
	initial, err := store.Overview(ctx, now)
	if err != nil || len(initial.Pharmacy.StockLevels) == 0 {
		t.Fatalf("pharmacy inventory: %v", err)
	}
	dispense := fmt.Sprintf(`{"ref":"QA-ISSUE","drug_code":%q,"qty_base":1}`, initial.Pharmacy.StockLevels[0].DrugCode)
	submit(WorkflowDispense, dispense)
	if _, err := store.RecordWorkflow(ctx, WorkflowDispense, []byte(dispense), now); !errors.Is(err, ErrWorkflowConflict) {
		t.Fatalf("duplicate dispense: %v", err)
	}
	submit(WorkflowLongstay, `{"received":"2026-11-01","prepaid_satang":314000,"contract":{"contract_ref":"QA-LS","unit_ref":"QA-UNIT","package_code":"QA-PKG","start":"2026-11-01","monthly_vatable_satang":100000,"monthly_exempt_satang":50000}}`)
	const period = `{"contract_ref":"QA-LS","period":"2026-11"}`
	run := submit(WorkflowAmortise, period)
	voided := submit(WorkflowVoidAmortise, period)
	if run.TotalSatang != 157000 || run.TaxSatang != 7000 || voided.Journal.EntryRef == run.Journal.EntryRef {
		t.Fatalf("longstay posting=%+v reversal=%+v", run, voided)
	}
	for i, line := range run.Journal.Lines {
		reverse := voided.Journal.Lines[i]
		if line.Account != reverse.Account || line.DebitSatang != reverse.CreditSatang || line.CreditSatang != reverse.DebitSatang {
			t.Fatalf("reversal line %d = %+v, original %+v", i, reverse, line)
		}
	}

	app.Close()
	app = openApp()
	store, err = OpenPGStore(ctx, app, "org-workflow", false, now)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Overview(ctx, now)
	if err != nil || reopened.Persistence != "postgres" || len(reopened.WorkflowRecords) != 6 ||
		reopened.Pharmacy.StockLevels[0].QtyBase != initial.Pharmacy.StockLevels[0].QtyBase-1 {
		t.Fatalf("reloaded workflows=%d pharmacy=%+v, %v", len(reopened.WorkflowRecords), reopened.Pharmacy.StockLevels, err)
	}
	balances := store.book.Ledger.TrialBalance("LONGSTAY", "")
	if !slices.ContainsFunc(balances, func(line AccountBalance) bool {
		return line.Account == AcctUnearnedLongstay && line.BalanceSatang == -314000
	}) {
		t.Fatalf("prepaid liability after reversal: %v", balances)
	}
	var rows int
	if err := admin.QueryRow(ctx, `select count(*) from private.hospital_workflow_events`).Scan(&rows); err != nil || rows != 6 {
		t.Fatalf("durable rows=%d, %v", rows, err)
	}
	other, err := OpenPGStore(ctx, app, "org-other", false, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*) from private.hospital_workflow_events`).Scan(&rows)
	}); err != nil || rows != 0 {
		t.Fatalf("another tenant can see %d workflow rows: %v", rows, err)
	}
}

func TestPGStoreKeepsHISLedgerAcrossRestart(t *testing.T) {
	ctx := context.Background()
	admin, openApp := startPG(t)
	app := openApp()
	// Nanoseconds on purpose: the store seeds and replays at the microsecond it stores.
	now := time.Date(2026, 12, 21, 3, 4, 5, 123456789, time.UTC)
	today := BusinessDate(now)
	message := func(hospital, control string, satang int64) Batch {
		return Batch{HospitalID: hospital, SendingApp: "HIS", MsgControlID: control, BusinessDate: today, Charges: []Charge{
			{TxnRef: control + "-T1", EncounterRef: "VN-" + control, CostCenter: "OPD", Payers: []PayerAmount{{PayerSSO, satang}}}}}
	}

	a, err := OpenPGStore(ctx, app, "org-a", true, now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := OpenPGStore(ctx, app, "org-b", false, now)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := a.Overview(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	dft, err := ParseDFTP03(ov.SampleHL7)
	if err != nil {
		t.Fatal(err)
	}
	base := a.book.Ledger.TieOut("DGH-NEW", today) // the demonstration already posted this day
	posted, totals, err := a.Ingest(ctx, dft, now)
	if err != nil || posted.Status != StatusPosted || posted.PostedSatang <= 0 || len(totals) == 0 {
		t.Fatalf("DFT^P03 = %+v, %v", posted, err)
	}
	replayed, _, err := a.Ingest(ctx, dft, now)
	if err != nil || replayed.Status != StatusDuplicate || replayed.PostedSatang != 0 || replayed.EntryRef != posted.EntryRef {
		t.Fatalf("replayed DFT^P03 = %+v, %v", replayed, err)
	}
	altered := dft
	altered.Charges = slices.Clone(dft.Charges)
	altered.Charges[0].Payers = []PayerAmount{{PayerSelfPay, 1}}
	if _, _, err := a.Ingest(ctx, altered, now); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("same key, other lines = %v, want %v", err, ErrIdempotencyConflict)
	}
	if _, _, err := a.Ingest(ctx, Batch{HospitalID: "no spaces allowed"}, now); !errors.Is(err, ErrBatchHeader) {
		t.Fatalf("bad header = %v, want %v", err, ErrBatchHeader)
	}
	dgh9, _, err := a.Ingest(ctx, message("DGH9", "API-0001", 2_345_67), now)
	if err != nil || dgh9.Status != StatusPosted {
		t.Fatalf("DGH9 message = %+v, %v", dgh9, err)
	}
	// Another organisation may post the same message key: idempotency is per tenant.
	if res, _, err := b.Ingest(ctx, message("DGH9", "API-0001", 9_99), now); err != nil || res.Status != StatusPosted {
		t.Fatalf("org-b message = %+v, %v", res, err)
	}

	before := snapshot(t, a, now)
	// A message whose commit fails is dropped from memory too.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := a.Ingest(cancelled, message("DGH9", "API-0002", 1_00), now); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("ingest with a failed commit = %v, want %v", err, ErrStoreUnavailable)
	}
	if got := snapshot(t, a, now); got != before {
		t.Fatal("the ledger kept a message that never committed")
	}

	// Restart: a new pool and new stores. The stored open event wins over the
	// arguments, so the demonstration is rebuilt at its original instant.
	app.Close()
	app = openApp()
	if a, err = OpenPGStore(ctx, app, "org-a", false, now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, a, now); got != before {
		t.Fatalf("reloaded book differs:\n got %s\nwant %s", got, before)
	}
	if ov, err = a.Overview(ctx, now); err != nil || ov.Persistence != "postgres" || !ov.Demo {
		t.Fatalf("reloaded overview: persistence %q demo %v, %v", ov.Persistence, ov.Demo, err)
	}
	tie := a.book.Ledger.TieOut("DGH-NEW", today)
	if tie.MessagesPosted != base.MessagesPosted+1 || tie.DuplicatesIgnored != base.DuplicatesIgnored+1 ||
		tie.MessagesRejected != base.MessagesRejected+1 || !tie.Tied || tie.HISNetSatang != base.HISNetSatang+posted.PostedSatang {
		t.Fatalf("reloaded DGH-NEW tie-out = %+v, before the API messages %+v", tie, base)
	}

	// Zero satang drift: the stored postings sum to what the ledger holds.
	kinds := map[string][2]int64{}
	var newNet int64
	asOrg(t, app, "org-a", func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `select kind, count(*), coalesce(sum(net_satang), 0)::bigint from public.hospital_his_events group by kind`)
		var kind string
		var n, net int64
		if _, err := pgx.ForEachRow(rows, []any{&kind, &n, &net}, func() error {
			kinds[kind] = [2]int64{n, net}
			return nil
		}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `select coalesce(sum(net_satang), 0)::bigint from public.hospital_his_events
			where kind = 'posted' and hospital_id = 'DGH-NEW' and business_date = $1::date`, today).Scan(&newNet)
	})
	want := map[string][2]int64{"open": {1, 0}, "posted": {2, posted.PostedSatang + dgh9.PostedSatang}, "duplicate": {1, 0}, "rejected": {1, 0}}
	if fmt.Sprint(kinds) != fmt.Sprint(want) || newNet != tie.HISNetSatang-base.HISNetSatang || newNet != tie.ERPGLSatang-base.ERPGLSatang {
		t.Fatalf("stored events %v (DGH-NEW net %d), want %v and tie-out %+v", kinds, newNet, want, tie)
	}

	// The database refuses a second posting of one message key outright.
	err = asOrgErr(app, "org-a", `insert into public.hospital_his_events (organization_id, seq, kind, hospital_id, sending_app,
		message_control_id, business_date, entry_ref, net_satang, payload, created_at)
		values ('org-a', 99, 'posted', $1, $2, $3, $4::date, 'X', 1, '{}', now())`, dft.HospitalID, dft.SendingApp, dft.MsgControlID, today)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "hospital_his_events_posted_key" {
		t.Fatalf("second posting of one key = %v, want 23505 on hospital_his_events_posted_key", err)
	}

	// Tenant isolation, in the store and in the database.
	if b, err = OpenPGStore(ctx, app, "org-b", true, now); err != nil {
		t.Fatal(err)
	}
	ovB, err := b.Overview(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if ovB.Demo || len(ovB.Entities) != 1 || ovB.Entities[0].ID != "DGH9" || ovB.Consolidated.TieOut.HISNetSatang != 9_99 {
		t.Fatalf("org-b overview: demo %v entities %+v", ovB.Demo, ovB.Entities)
	}
	var leaked, bEvents, unscoped int
	asOrg(t, app, "org-b", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select (select count(*) from public.hospital_his_events where organization_id = 'org-a'),
			(select count(*) from public.hospital_his_events)`).Scan(&leaked, &bEvents)
	})
	asOrg(t, app, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*) from public.hospital_his_events`).Scan(&unscoped)
	})
	if leaked != 0 || bEvents != 2 || unscoped != 0 {
		t.Fatalf("org-b reads %d org-a rows and %d of its own; unscoped reads %d", leaked, bEvents, unscoped)
	}
	for name, stmt := range map[string]string{
		"cross-tenant insert": `insert into public.hospital_his_events (organization_id, seq, kind, payload, created_at) values ('org-a', 98, 'open', '{}', now())`,
		"update":              `update public.hospital_his_events set net_satang = net_satang + 1`,
		"delete":              `delete from public.hospital_his_events`,
	} {
		if err := asOrgErr(app, "org-b", stmt); sqlState(err) != "42501" {
			t.Errorf("%s as org-b = %v, want 42501", name, err)
		}
	}
	var orgs int
	if err := admin.QueryRow(ctx, `select count(distinct organization_id) from public.hospital_his_events`).Scan(&orgs); err != nil || orgs != 2 {
		t.Fatalf("organisations stored = %d, %v", orgs, err)
	}

	// Two daemons on one book: the stale one is refused, reloads, and then sees
	// the message as already posted.
	stale, err := OpenPGStore(ctx, app, "org-a", false, now)
	if err != nil {
		t.Fatal(err)
	}
	if res, _, err := a.Ingest(ctx, message("DGH9", "API-0003", 5_00), now); err != nil || res.Status != StatusPosted {
		t.Fatalf("first daemon = %+v, %v", res, err)
	}
	if _, _, err := stale.Ingest(ctx, message("DGH9", "API-0003", 5_00), now); !errors.Is(err, ErrBookChanged) {
		t.Fatalf("stale daemon = %v, want %v", err, ErrBookChanged)
	}
	if res, _, err := stale.Ingest(ctx, message("DGH9", "API-0003", 5_00), now); err != nil || res.Status != StatusDuplicate {
		t.Fatalf("stale daemon after reload = %+v, %v", res, err)
	}

	// Concurrent messages to one store serialise; every one posts once.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() {
			_, _, err := stale.Ingest(ctx, message("DGH9", fmt.Sprintf("API-1%03d", i), 1_00), now)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var postedRows int
	asOrg(t, app, "org-a", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*) from public.hospital_his_events where kind = 'posted'`).Scan(&postedRows)
	})
	if postedRows != 2+1+8 {
		t.Fatalf("stored postings = %d, want 11", postedRows)
	}
}

// snapshot is everything a client can read of the book: the overview, the
// group trial balance and the tie-out of the day the DFT^P03 posted on.
func snapshot(t *testing.T, s *PGStore, now time.Time) string {
	t.Helper()
	ov, err := s.Overview(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal([]any{ov, s.book.Ledger.TrialBalance("", ""), s.book.Ledger.TieOut("DGH-NEW", BusinessDate(now))})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// asOrg runs fn as the store does: the daemon role, scoped to one organisation.
func asOrg(t *testing.T, pool *pgxpool.Pool, org string, fn func(pgx.Tx) error) {
	t.Helper()
	if err := scoped(pool, org, fn); err != nil {
		t.Fatal(err)
	}
}

func asOrgErr(pool *pgxpool.Pool, org, stmt string, args ...any) error {
	return scoped(pool, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), stmt, args...)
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
// the explicit test override, CI fixture, or local installation. It listens
// on a free 127.0.0.1 port that is never one of
// the live databases or daemons. It returns a superuser pool and a function
// opening pools that log in like the native daemon (boombignose_rest, NOINHERIT).
// It matches startPG in internal/erpmodules/pg_store_test.go.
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
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "migrations", "20261230000200_hospital_workflow_events.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"create role boombignose_rest login noinherit; create role anon; create role authenticated; create role service_role; create schema private", string(migration), string(workflow)} {
		if _, err := admin.Exec(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return admin, func() *pgxpool.Pool { return connect("boombignose_rest") }
}

func TestHospitalPostgresFixtureSelection(t *testing.T) {
	t.Setenv("OBSERP_TEST_PG_BIN", "")
	for _, key := range []string{"OBSERP_PG_BIN", "OBSERP_TEST_PG_BIN"} {
		bin := t.TempDir()
		for _, name := range []string{"initdb", "postgres"} {
			if err := os.WriteFile(filepath.Join(bin, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv(key, bin)
		if got := pgBinDir(t); got != bin {
			t.Fatalf("expected %s to select the private PostgreSQL fixture", key)
		}
	}
}

func pgBinDir(t *testing.T) string {
	t.Helper()
	has := func(dir string) bool {
		_, errInit := os.Stat(filepath.Join(dir, "initdb"))
		_, errServer := os.Stat(filepath.Join(dir, "postgres"))
		return dir != "" && errInit == nil && errServer == nil
	}
	for _, key := range []string{"OBSERP_TEST_PG_BIN", "OBSERP_PG_BIN"} {
		if dir := os.Getenv(key); dir != "" {
			if !has(dir) {
				t.Fatalf("%s=%s holds no initdb and postgres", key, dir)
			}
			return dir
		}
	}
	dirs, _ := filepath.Glob("/usr/lib/postgresql/*/bin")
	if path, err := exec.LookPath("initdb"); err == nil {
		dirs = append([]string{filepath.Dir(path)}, dirs...)
	}
	dirs = append(dirs, "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin")
	for _, dir := range dirs {
		if has(dir) {
			return dir
		}
	}
	if runtime.GOOS == "linux" && os.Getenv("CI") == "true" {
		t.Fatal("Linux CI requires the PostgreSQL test fixture")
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
