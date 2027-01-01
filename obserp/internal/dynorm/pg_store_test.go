package dynorm

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPGStoreForcedRLSTenantIsolationAndCrud(t *testing.T) {
	admin, connectDaemon := startDynamicORMPG(t)
	pool := connectDaemon()
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	storeA, err := OpenPGStore(ctx, pool, "org-alpha", false, now)
	if err != nil {
		t.Fatalf("OpenPGStore alpha: %v", err)
	}
	storeB, err := OpenPGStore(ctx, pool, "org-beta", false, now)
	if err != nil {
		t.Fatalf("OpenPGStore beta: %v", err)
	}

	if _, err := storeA.UpsertModel(ctx, ModelUpsert{ModelKey: "x_vendor_group", LabelEN: "Vendor Group", Module: "supply"}, "user-a", now); err != nil {
		t.Fatalf("UpsertModel alpha: %v", err)
	}
	if _, err := storeA.InstallTemplate(ctx, "hospital_payer_claim_tracker", "user-a", now); err != nil {
		t.Fatalf("InstallTemplate alpha: %v", err)
	}
	rec, err := storeA.UpsertRecord(ctx, RecordUpsert{
		ModelKey:  "x_payer_claim_tracker",
		ID:        "CLM-A-1",
		TargetRef: "AN-001",
		Data: map[string]any{
			"encounter_ref":   "AN-001",
			"payer_type":      "NHSO_UCEP",
			"claim_ref":       "UCEP-99",
			"billed_satang":   int64(500000),
			"approved_satang": int64(420000),
			"due_date":        "2026-12-30",
		},
	}, "user-a", now)
	if err != nil || rec.Computed["variance_satang"] != int64(80000) {
		t.Fatalf("UpsertRecord alpha: %+v err=%v", rec, err)
	}
	// The newest change is on the claim tracker. Skipping that model gives the next one instead of an empty page.
	for want, skip := range map[string][]string{"x_payer_claim_tracker": nil, "x_vendor_group": {"x_payer_claim_tracker"}} {
		if got, err := storeA.ListAudit(ctx, "", 1, skip...); err != nil || len(got) != 1 || got[0].ModelKey != want {
			t.Fatalf("newest change skipping %v = %+v err=%v, want one on %s", skip, got, err, want)
		}
	}

	// Org B cannot see Org A's models, records, or audit events under Forced RLS.
	modelsB, err := storeB.ListModels(ctx)
	if err != nil || len(modelsB) != 0 {
		t.Fatalf("expected 0 models visible to org-beta, got %d err=%v", len(modelsB), err)
	}
	auditB, err := storeB.ListAudit(ctx, "", 20)
	if err != nil || len(auditB) != 0 {
		t.Fatalf("expected 0 audit events visible to org-beta, got %d err=%v", len(auditB), err)
	}

	// Locked boombignose_app cannot delete records or tamper with private.orm_audit_events.
	errDel := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select set_config('role', 'boombignose_app', true), set_config('app.organization_id', 'org-alpha', true)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `delete from public.orm_records`)
		return err
	})
	if sqlState(errDel) != "42501" {
		t.Fatalf("expected 42501 privilege denial on DELETE orm_records, got %v", errDel)
	}

	errAuditUpd := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select set_config('role', 'boombignose_app', true), set_config('app.organization_id', 'org-alpha', true)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update private.orm_audit_events set action = 'record_archive'`)
		return err
	})
	if sqlState(errAuditUpd) != "42501" {
		t.Fatalf("expected 42501 privilege denial on UPDATE private.orm_audit_events, got %v", errAuditUpd)
	}

	// boombignose_app with no app.organization_id fails closed and sees 0 rows;
	// pg_class confirms FORCE ROW LEVEL SECURITY on every dynamic ORM table.
	var emptyScopeRows int
	if err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `set local role boombignose_app`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `select count(*) from public.orm_records`).Scan(&emptyScopeRows)
	}); err != nil || emptyScopeRows != 0 {
		t.Fatalf("expected 0 rows without app.organization_id, got %d err=%v", emptyScopeRows, err)
	}
	var forcedCount int
	if err := admin.QueryRow(ctx, `select count(*) from pg_class c join pg_namespace n on n.oid=c.relnamespace
		where ((n.nspname='public' and c.relname in ('orm_models','orm_fields','orm_records'))
		or (n.nspname='private' and c.relname='orm_audit_events'))
		and c.relrowsecurity and c.relforcerowsecurity`).Scan(&forcedCount); err != nil || forcedCount != 4 {
		t.Fatalf("expected all 4 tables with FORCE ROW LEVEL SECURITY, got %d err=%v", forcedCount, err)
	}

	// Re-open demo store idempotently for org-gamma.
	storeC1, err := OpenPGStore(ctx, pool, "org-gamma", true, now)
	if err != nil {
		t.Fatalf("OpenPGStore gamma 1: %v", err)
	}
	storeC2, err := OpenPGStore(ctx, pool, "org-gamma", true, now)
	if err != nil {
		t.Fatalf("OpenPGStore gamma 2: %v", err)
	}
	mods1, _ := storeC1.ListModels(ctx)
	mods2, _ := storeC2.ListModels(ctx)
	wantDemo := len(Templates())
	if len(mods1) != wantDemo || len(mods2) != wantDemo {
		t.Fatalf("expected %d demo template models on reopen, got %d / %d", wantDemo, len(mods1), len(mods2))
	}
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func startDynamicORMPG(t *testing.T) (*pgxpool.Pool, func() *pgxpool.Pool) {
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
	server := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-p", port,
		"-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=", "-c", "fsync=off")
	server.Env, server.Stdout, server.Stderr = env, logFile, logFile
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Signal(os.Interrupt)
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
	migration, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "migrations", "20261231000000_dynamic_orm.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"create role boombignose_rest login noinherit; create role anon; create role authenticated; create role service_role", string(migration)} {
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
