package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/jackc/pgx/v5/pgxpool"
)

// sharedPG is one portable PostgreSQL for the whole test binary, started and migrated
// into a template database on first use; each test gets its own clone (newTestDatabase).
var sharedPG struct {
	started bool
	err     error // a start failure fails PG tests instead of skipping them
	layout  bundle.Layout
	base    string // removed at exit; holds the cluster (base/pg) and its secrets
	dataDir string
	port    string
	adminPW string
	admin   *pgxpool.Pool // on database postgres, for CREATE DATABASE
	seq     atomic.Int64
}

const sharedPGTemplate = "obserp_test_template"

var reservedTestPorts = []string{"3100", "3200", "3210", "54329", "54339", "54429"}

// freeTestPort returns a free loopback port that is never one of the reserved stack ports.
func freeTestPort() (string, error) {
	for range 5 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		_, port, err := net.SplitHostPort(ln.Addr().String())
		_ = ln.Close()
		if err != nil {
			return "", err
		}
		if !slices.Contains(reservedTestPorts, port) {
			return port, nil
		}
	}
	return "", errors.New("no free test port")
}

// withEnv sets env for the setup calls into bundle (which read it at call time), then restores it.
func withEnv(env map[string]string, fn func() error) error {
	for key, value := range env {
		old, had := os.LookupEnv(key)
		_ = os.Setenv(key, value)
		if had {
			defer os.Setenv(key, old)
		} else {
			defer os.Unsetenv(key)
		}
	}
	return fn()
}

// sharedPGEnv is the environment the per-test clusters used to be created with.
func sharedPGEnv(port string) map[string]string {
	return map[string]string{
		"OBSERP_PG_PORT": port, "OBSERP_PUBLIC_ORIGIN": "", "OBSERP_ALLOW_SIGNUP": "1",
		"OBSERP_MFA_OPTIONAL": "1", "OBSERP_TAILSCALE_CLI": "none", "OBSERP_INBOX_KEY": "",
		// Room for many test daemons at once; the server profile is the only way to raise it.
		"OBSERP_DB_PROFILE": "server", "OBSERP_DB_PG_MAX_CONNECTIONS": "400", "OBSERP_DB_PG_SHARED_BUFFERS_MB": "256",
	}
}

var (
	sharedPGOnce sync.Once
	sharedPGStop func() error
	// Captured at process start so per-test t.Setenv overrides with ephemeral
	// temp directories cannot hijack the shared cluster's bundle layout.
	sharedPGStartupPGBin     = strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))
	sharedPGStartupBundleDir = strings.TrimSpace(os.Getenv("OBSERP_NATIVE_TEST_BUNDLE"))
)

// ensureSharedPostgres starts the cluster lazily, so child processes that re-run this
// binary for one helper test (-test.run=^TestManagedChatChild$ and the like) never start one.
func ensureSharedPostgres() { sharedPGOnce.Do(func() { sharedPGStop = startSharedPostgres() }) }

// stopSharedPostgres runs after m.Run on every exit path TestMain reaches.
func stopSharedPostgres() error {
	sharedPGOnce.Do(func() {}) // no start after this point
	if sharedPGStop == nil {
		return nil
	}
	return sharedPGStop()
}

// startSharedPostgres runs once, on the first newTestDatabase. It does nothing when the native PG env is
// absent: PG tests then skip exactly as before.
func startSharedPostgres() (stop func() error) {
	pgBin := sharedPGStartupPGBin
	if pgBin == "" {
		pgBin = strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))
	}
	if pgBin == "" {
		return nil
	}
	base, err := os.MkdirTemp("", "obserp-shared-pg-")
	if err != nil {
		sharedPG.err = err
		return nil
	}
	sharedPG.base, sharedPG.dataDir = base, filepath.Join(base, "pg")
	bundleDir := sharedPGStartupBundleDir
	if bundleDir == "" {
		// Tests that stage their own bundle only need OBSERP_PG_BIN; stage a cluster-lived one.
		bundleDir = filepath.Join(base, "bundle")
		if _, err := stageNativeBundle(bundleDir, pgBin); err != nil {
			sharedPG.err = err
			_ = os.RemoveAll(base)
			return nil
		}
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		_ = os.RemoveAll(base)
		return nil // the tests skip with the same Discover check
	}
	sharedPG.layout = layout
	if sharedPG.port, err = freeTestPort(); err != nil {
		sharedPG.err = err
		_ = os.RemoveAll(base)
		return nil
	}
	watchdog := startPGWatchdog(sharedPG.dataDir, base)
	stop = func() error {
		if sharedPG.admin != nil {
			sharedPG.admin.Close()
		}
		if err := withEnv(map[string]string{"OBSERP_PG_PORT": sharedPG.port}, func() error {
			return bundle.StopPostgres(layout, sharedPG.dataDir)
		}); err != nil {
			// Leave the watchdog running to clean up after the test process exits.
			return err
		}
		if watchdog != nil && watchdog.Process != nil {
			_ = watchdog.Process.Kill()
			_ = watchdog.Wait()
		}
		return os.RemoveAll(base)
	}
	if err := setupSharedPostgres(); err != nil {
		sharedPG.err = fmt.Errorf("shared test PostgreSQL: %w", err)
		return stop
	}
	sharedPG.started = true
	return stop
}

func setupSharedPostgres() error {
	if err := os.MkdirAll(sharedPG.dataDir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	err := withEnv(sharedPGEnv(sharedPG.port), func() error {
		if err := bundle.EnsurePostgres(ctx, sharedPG.layout, sharedPG.dataDir); err != nil {
			return fmt.Errorf("EnsurePostgres: %w", err)
		}
		if err := bundle.EnsureSlimDatabase(ctx, sharedPG.layout, sharedPG.dataDir); err != nil {
			return fmt.Errorf("EnsureSlimDatabase: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	pw, err := os.ReadFile(filepath.Join(sharedPG.dataDir+".secrets", "admin.password"))
	if err != nil {
		return err
	}
	sharedPG.adminPW = strings.TrimSpace(string(pw))
	sharedPG.admin, err = pgxpool.New(ctx, sharedPGURL("boombignose", sharedPG.adminPW, "postgres", nil))
	if err != nil {
		return err
	}
	// The template takes no connections, so every CREATE DATABASE ... TEMPLATE can copy it.
	for _, stmt := range []string{
		"CREATE DATABASE " + sharedPGTemplate + " TEMPLATE boombignose",
		"ALTER DATABASE " + sharedPGTemplate + " ALLOW_CONNECTIONS false",
	} {
		if _, err := sharedPG.admin.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("%s: %w", stmt, err)
		}
	}
	return nil
}

// startPGWatchdog stops the cluster and removes base if the test binary dies without
// running TestMain's stop (a go test -timeout panic skips deferred calls).
func startPGWatchdog(dataDir, base string) *exec.Cmd {
	// The script stays a literal (source rule shell-c-nonliteral); values arrive as $1..$3.
	cmd := exec.Command("/bin/sh", "-c", `trap '' INT TERM HUP
while kill -0 "$1" 2>/dev/null; do sleep 1; done
pid=$(head -n 1 "$2/postmaster.pid" 2>/dev/null)
if [ -n "$pid" ]; then
	kill -INT "$pid" 2>/dev/null
	i=0; while kill -0 "$pid" 2>/dev/null && [ $i -lt 100 ]; do sleep 0.1; i=$((i+1)); done
fi
rm -rf "$3"`, "obserp-pg-watchdog", strconv.Itoa(os.Getpid()), dataDir, base)
	detachSession(cmd)
	if err := cmd.Start(); err != nil {
		return nil
	}
	return cmd
}

func sharedPGURL(user, password, database string, query url.Values) string {
	if query == nil {
		query = url.Values{}
	}
	query.Set("sslmode", "disable")
	return (&url.URL{
		Scheme: "postgresql", User: url.UserPassword(user, password),
		Host: net.JoinHostPort("127.0.0.1", sharedPG.port), Path: "/" + database, RawQuery: query.Encode(),
	}).String()
}

// testDatabase is one test's clone of the migrated template on the shared cluster.
type testDatabase struct {
	name     string
	port     string
	dataDir  string     // private copy of the cluster's key files, for the daemon's DataDir
	adminURL string     // superuser boombignose
	appURL   string     // boombignose_rest, as bundle.OpenApplicationDatabase connects
	authURL  string     // boombignose_auth, as the daemon's local auth pool connects
	env      *daemonEnv // daemon settings for config; nil keeps the start-of-run snapshot
}

// config points cfg's DataDir and database URLs at db, so tests need no process environment.
func (db testDatabase) config(cfg daemonConfig) daemonConfig {
	cfg.DataDir, cfg.DatabaseURL, cfg.AuthDatabaseURL = db.dataDir, db.appURL, db.authURL
	if cfg.Env == nil {
		cfg.Env = db.env
	}
	return cfg
}

// useTestDatabase gives t its own database; pass db.config(...) to buildDaemon to use it.
func useTestDatabase(t *testing.T) testDatabase {
	t.Helper()
	return newTestDatabase(t)
}

// newTestDatabase clones the template for t. Callers keep their own skip checks.
// TestMain removes the disposable cluster after the tests have closed their pools.
// Dropping each clone would force a checkpoint and wait for every backend in the
// cluster, even when the clone has no connections.
func newTestDatabase(t *testing.T) testDatabase {
	t.Helper()
	ensureSharedPostgres()
	if sharedPG.err != nil {
		t.Fatal(sharedPG.err)
	}
	if !sharedPG.started {
		t.Fatal("shared test PostgreSQL did not start (needs OBSERP_PG_BIN and a bundle with portable Postgres)")
	}

	db := testDatabase{name: fmt.Sprintf("obserp_t%d", sharedPG.seq.Add(1)), port: sharedPG.port}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := sharedPG.admin.Exec(ctx, "CREATE DATABASE "+db.name+" TEMPLATE "+sharedPGTemplate); err != nil {
		t.Fatalf("clone test database: %v", err)
	}
	// Registered before the test's pools and daemons, so their cleanups run first.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// A closed client does not wait for PostgreSQL to remove its backend from
		// pg_stat_activity. Give the server a brief window to process disconnects.
		deadline := time.Now().Add(2 * time.Second)
		for {
			var clients int
			err := sharedPG.admin.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = $1 AND backend_type = 'client backend'`, db.name).Scan(&clients)
			if err != nil {
				t.Errorf("check connections to test database %s: %v", db.name, err)
				return
			}
			if clients == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("%d clients still connected to test database %s", clients, db.name)
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	})
	base, err := os.MkdirTemp("", "obserp-test-db-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	db.dataDir = filepath.Join(base, "pg")
	for dir, names := range map[string][]string{
		sharedPG.dataDir:              {"jwt.secret", "anon.key", "service.key", "inbox-worker.key"},
		sharedPG.dataDir + ".secrets": {"admin.password", "auth.password", "rest.password"},
	} {
		dst := filepath.Join(base, "pg"+strings.TrimPrefix(dir, sharedPG.dataDir))
		if err := os.MkdirAll(dst, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			body, err := os.ReadFile(filepath.Join(dir, name))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, name), body, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	password := func(name string) string {
		body, err := os.ReadFile(filepath.Join(db.dataDir+".secrets", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(body))
	}
	db.adminURL = sharedPGURL("boombignose", sharedPG.adminPW, db.name, nil)
	db.appURL = sharedPGURL("boombignose_rest", password("rest.password"), db.name, url.Values{
		"application_name": {"nose-erp-go"}, "search_path": {"public"}, "timezone": {"UTC"},
		"statement_timeout": {"15000"}, "idle_in_transaction_session_timeout": {"15000"}, "pool_max_conns": {"4"},
	})
	db.authURL = sharedPGURL("boombignose_auth", password("auth.password"), db.name, url.Values{"pool_max_conns": {"4"}})
	return db
}

func TestSharedPostgresChecksCloneConnections(t *testing.T) {
	const child = "OBSERP_TEST_SHARED_PG_LEAK_CHILD"
	if os.Getenv(child) != "1" {
		if os.Getenv("OBSERP_PG_BIN") == "" || os.Getenv("OBSERP_NATIVE_TEST_BUNDLE") == "" {
			t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to test clone cleanup")
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSharedPostgresChecksCloneConnections$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || !sharedPostgresLeakChildFailedAsExpected(t.Name(), exitErr.ExitCode(), string(out)) {
			t.Fatalf("expected only the clone with an open pool to fail and PostgreSQL teardown to succeed, got %v\n%s", err, out)
		}
		t.Log("child failed only for the clone with an open pool")
		return
	}

	openPool := func(row, owner *testing.T) {
		row.Helper()
		db := newTestDatabase(row)
		pool, err := pgxpool.New(row.Context(), db.appURL)
		if err != nil {
			row.Fatal(err)
		}
		owner.Cleanup(pool.Close)
		if err := pool.Ping(row.Context()); err != nil {
			row.Fatal(err)
		}
	}
	// Keep the leaked pool open during the closed row to verify clone isolation.
	t.Run("leaked", func(row *testing.T) { openPool(row, t) })
	t.Run("closed", func(row *testing.T) { openPool(row, row) })
}

var sharedPGChildDiagnostic = regexp.MustCompile(`^[[:space:]]+[^[:space:]]+\.go:[0-9]+: `)

func sharedPostgresLeakChildFailedAsExpected(name string, exitCode int, output string) bool {
	// TestMain reports shutdown and removal errors after the test summary.
	// Both a leak and a teardown error can leave the process with exit code 1.
	if exitCode != 1 || strings.Contains(output, "stop shared test PostgreSQL:") {
		return false
	}

	var results []string
	sawLeak := false
	for line := range strings.Lines(output) {
		// The child emits one testing diagnostic. PostgreSQL writes its own, unprefixed logs.
		if prefix := sharedPGChildDiagnostic.FindStringIndex(line); prefix != nil {
			if sawLeak || !strings.HasPrefix(line[prefix[1]:], "1 clients still connected to test database obserp_t") {
				return false
			}
			sawLeak = true
		}
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "--- ") || line == "PASS" || line == "FAIL" {
			result, _, _ := strings.Cut(line, " (")
			results = append(results, result)
		}
	}
	return sawLeak &&
		slices.Equal(results, []string{
			"--- FAIL: " + name,
			"--- FAIL: " + name + "/leaked",
			"--- PASS: " + name + "/closed",
			"FAIL",
		})
}

func TestSharedPostgresLeakChildResult(t *testing.T) {
	const name = "TestSharedPostgresChecksCloneConnections"
	const leak = "        shared_pg_test.go:296: 1 clients still connected to test database obserp_t1\n"
	const otherError = "        shared_pg_test.go:377: additional error in leaked clone\n"
	const results = "--- FAIL: " + name + " (3.00s)\n" +
		"    --- FAIL: " + name + "/leaked (2.00s)\n" +
		"    --- PASS: " + name + "/closed (0.10s)\nFAIL\n"
	const expected = leak + results
	for _, row := range []struct {
		name     string
		exitCode int
		output   string
		want     bool
	}{
		{"expected leak", 1, expected, true},
		{"expected leak with PG logs", 1, "WARNING: no usable system locales were found\n" + expected + "server stopped\n", true},
		{"cluster stop fails", 1, expected + "stop shared test PostgreSQL: pg_ctl: server does not shut down\n", false},
		{"cluster removal fails", 1, expected + "stop shared test PostgreSQL: remove pg: directory not empty\n", false},
		{"exit success", 0, expected, false},
		{"other exit code", 2, expected, false},
		{"terminated by signal", -1, expected, false},
		{"other error in leaked clone", 1, otherError + results, false},
		{"leak and another error in leaked clone", 1, otherError + expected, false},
		{"more than one leak diagnostic", 1, leak + expected, false},
		{"closed clone fails", 1, strings.Replace(expected, "--- PASS:", "--- FAIL:", 1), false},
		{"closed clone is skipped", 1, strings.Replace(expected, "--- PASS:", "--- SKIP:", 1), false},
		{"another test fails", 1, expected + "--- FAIL: AnotherTest (0.10s)\n", false},
		{"missing final result", 1, strings.TrimSuffix(expected, "FAIL\n"), false},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := sharedPostgresLeakChildFailedAsExpected(name, row.exitCode, row.output); got != row.want {
				t.Fatalf("accepted child result = %t, want %t\nexit %d\n%s", got, row.want, row.exitCode, row.output)
			}
		})
	}
}

func TestSharedPostgresIgnoresPerTestBundleEnv(t *testing.T) {
	const child = "OBSERP_TEST_SHARED_PG_BUNDLE_LIFETIME_CHILD"
	if os.Getenv(child) != "1" {
		pgBin := strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))
		if pgBin == "" {
			t.Skip("set OBSERP_PG_BIN to test shared PostgreSQL bundle lifetime")
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSharedPostgresIgnoresPerTestBundleEnv$", "-test.v")
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "OBSERP_NATIVE_TEST_BUNDLE=") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, child+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(out), "stop shared test PostgreSQL:") {
			t.Fatalf("expected shared PostgreSQL teardown to survive ephemeral per-test OBSERP_NATIVE_TEST_BUNDLE, got %v\n%s", err, out)
		}
		return
	}

	ephemeral := t.TempDir()
	if _, err := stageNativeBundle(ephemeral, strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_NATIVE_TEST_BUNDLE", ephemeral)
	_ = newTestDatabase(t)
}
