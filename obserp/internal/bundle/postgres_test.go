package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func ownCluster(t *testing.T, data string) {
	t.Helper()
	body := strconv.Itoa(os.Getpid()) + "\n" + data + "\n0\n" + pgPort() + "\n" + data + "\n127.0.0.1\n"
	if err := os.WriteFile(filepath.Join(data, "postmaster.pid"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEnsurePostgresRetriesConnectionRefused(t *testing.T) {
	layout, data := postgresFixture(t)
	if err := os.WriteFile(filepath.Join(data, "PG_VERSION"), []byte("16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ownCluster(t, data)
	n := 0
	err := ensurePostgres(context.Background(), layout, data, func() bool { return true }, func(Command) error {
		t.Fatal("cluster was already up")
		return nil
	}, func(_ context.Context, _, _, _, sql string) ([][]string, error) {
		n++
		if n < 3 {
			return nil, errors.New("dial tcp 127.0.0.1:54329: connect: connection refused")
		}
		if strings.HasPrefix(strings.TrimSpace(sql), "select filename") {
			return [][]string{{"001.sql"}}, nil
		}
		if strings.Contains(sql, "to_regclass") {
			return [][]string{{"organizations"}}, nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 3 {
		t.Fatalf("attempts = %d", n)
	}
}

func TestApplyMigrationsPreservesRenamedCreditHistory(t *testing.T) {
	layout, _ := postgresFixture(t)
	dir := filepath.Join(filepath.Dir(filepath.Dir(layout.Postgres)), "migrations")
	const name = "20261118050001_customer_credit_lifecycle.sql"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("select 'must not replay credit migration'"), 0o600); err != nil {
		t.Fatal(err)
	}
	renamed := false
	err := applyMigrations(context.Background(), layout, "fake-address", func(_ context.Context, _, _, _, sql string) ([][]string, error) {
		switch {
		case strings.Contains(sql, "to_regclass"):
			return [][]string{{"present"}}, nil
		case strings.HasPrefix(sql, "select filename"):
			return [][]string{{"001.sql"}, {"20261118050000_customer_credit_lifecycle.sql"}}, nil
		case strings.HasPrefix(sql, "update public.erp_schema_migrations set filename"):
			renamed = true
			return nil, nil
		default:
			t.Fatalf("unexpected migration replay: %s", sql)
			return nil, nil
		}
	})
	if err != nil || !renamed {
		t.Fatalf("err=%v renamed=%v", err, renamed)
	}
}

func TestApplyMigrationsNormalizesCRLF(t *testing.T) {
	layout, _ := postgresFixture(t)
	root := filepath.Dir(filepath.Dir(layout.Postgres))
	dir := filepath.Join(root, "migrations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	preludeCRLF := "create table if not exists public.erp_schema_migrations (\r\n  filename text primary key\r\n);\r\n"
	if err := os.WriteFile(filepath.Join(root, "prelude-after-auth.sql"), []byte(preludeCRLF), 0o600); err != nil {
		t.Fatal(err)
	}
	const name = "20261201140000_custom_role_actions.sql"
	migrationCRLF := "create or replace function public.sample() returns void language plpgsql as $$\r\nbegin\r\n  perform 1;\r\nend;\r\n$$;\r\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(migrationCRLF), 0o600); err != nil {
		t.Fatal(err)
	}
	var executed []string
	err := applyMigrations(context.Background(), layout, "fake-address", func(_ context.Context, _, _, _, sql string) ([][]string, error) {
		switch {
		case strings.Contains(sql, "to_regclass('public.erp_schema_migrations')"):
			return [][]string{{""}}, nil
		case strings.Contains(sql, "to_regclass('public.organizations')"):
			return [][]string{{"organizations"}}, nil
		case strings.HasPrefix(sql, "insert into public.erp_schema_migrations"):
			return nil, nil
		default:
			executed = append(executed, sql)
			return nil, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(executed) != 2 {
		t.Fatalf("executed %d SQL scripts, want 2", len(executed))
	}
	for i, sql := range executed {
		if strings.Contains(sql, "\r") {
			t.Fatalf("script %d still contains CR bytes: %q", i, sql)
		}
	}
	if !strings.Contains(executed[1], "\nbegin\n") {
		t.Fatalf("migration SQL lost LF begin boundary: %q", executed[1])
	}
}

func TestEnsurePostgresAcceptsSpacedDataDir(t *testing.T) {
	data := filepath.Join(t.TempDir(), "Alice Smith", "pg")
	commands := 0
	err := ensurePostgres(context.Background(), Layout{Postgres: filepath.Join(t.TempDir(), "postgres")}, data, func() bool { return false }, func(cmd Command) error {
		commands++
		if cmd.Args[1] != data {
			t.Fatalf("data argument = %q", cmd.Args[1])
		}
		if cmd.Args[len(cmd.Args)-1] == "start" && !strings.Contains(cmd.Args[6], `hba_file="`+filepath.Join(data, "pg_hba.conf")+`"`) {
			t.Fatalf("HBA path is not quoted: %s", cmd.Args[6])
		}
		return nil
	}, func(context.Context, string, string, string, string) ([][]string, error) {
		return [][]string{{"1"}}, nil
	})
	if err != nil || commands != 2 {
		t.Fatalf("err = %v, commands = %d", err, commands)
	}
}

func TestDataDirAcceptsSpacedProfiles(t *testing.T) {
	home, err := canonicalPath(filepath.Join(t.TempDir(), "Alice Smith สมมติ"))
	if err != nil {
		t.Fatal(err)
	}
	for _, explicit := range []bool{false, true} {
		t.Run(strconv.FormatBool(explicit), func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			want := filepath.Join(home, ".local", "share", "boombignose", "pg")
			t.Setenv("OBSERP_DATA", "")
			if explicit {
				want = filepath.Join(home, "custom profile", "pg")
				t.Setenv("OBSERP_DATA", want)
			}
			got, err := DataDir()
			if err != nil || got != want {
				t.Fatalf("data = %q, want %q: %v", got, want, err)
			}
			if !safeDataDir(got) {
				t.Fatal("resolved profile cannot be passed to PostgreSQL")
			}
		})
	}
}

func TestDataDirRejectsShellExpansion(t *testing.T) {
	for _, text := range []string{"bad\x00path", "bad\rpath", "bad\npath", "bad\tpath", "bad\x7fpath", `bad"path`, "bad$path", "bad`path", "bad%path", "bad!path"} {
		t.Run(strconv.Quote(text), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), text, "pg")
			if safeDataDir(path) {
				t.Fatal("shell-sensitive path was accepted")
			}
			if err := ensurePostgres(context.Background(), Layout{Postgres: "postgres"}, path, func() bool {
				t.Fatal("listener probed for unsafe path")
				return false
			}, nil, nil); err == nil {
				t.Fatal("unsafe profile reached PostgreSQL startup")
			}
			if strings.ContainsRune(text, 0) {
				return
			}
			t.Setenv("OBSERP_DATA", path)
			if _, err := DataDir(); err == nil {
				t.Fatal("explicit shell-sensitive profile was accepted")
			}
			t.Setenv("OBSERP_DATA", "")
			t.Setenv("HOME", path)
			t.Setenv("USERPROFILE", path)
			if _, err := DataDir(); err == nil {
				t.Fatal("default shell-sensitive profile was accepted")
			}
		})
	}
}

func TestEnsurePostgresRefusesAForeignListener(t *testing.T) {
	layout, data := postgresFixture(t)
	if err := os.WriteFile(filepath.Join(data, "PG_VERSION"), []byte("16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	queried := false
	err := ensurePostgres(context.Background(), layout, data, func() bool { return true }, func(Command) error {
		t.Fatal("must not start postgres when the port is taken")
		return nil
	}, func(context.Context, string, string, string, string) ([][]string, error) {
		queried = true
		return nil, nil
	})
	if err == nil || queried {
		t.Fatalf("err=%v queried=%v", err, queried)
	}
	if !strings.Contains(err.Error(), "127.0.0.1:"+pgPort()) || !strings.Contains(err.Error(), "already in use") || !strings.Contains(err.Error(), "server.log") {
		t.Fatal(err)
	}
}

func TestAllowedPostgresCommandRejectsAPublicListen(t *testing.T) {
	dbProfileEnv(t)
	bin := t.TempDir()
	initdb := filepath.Join(bin, "initdb")
	if err := os.WriteFile(initdb, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "Alice Smith", "pg")
	good := initdbArgs("linux", data)
	if err := allowedPostgresCommand(initdb, good); err != nil {
		t.Fatal(err)
	}
	windows := append([]string{}, good...)
	windows[8] = "--no-locale"
	if err := allowedPostgresCommand(initdb, windows); err != nil {
		t.Fatal(err)
	}
	pgCtl := filepath.Join(bin, "pg_ctl")
	if err := os.WriteFile(pgCtl, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	options := pgStartOptions(data)
	private := []string{"-D", data, "-l", filepath.Join(data, "server.log"), "-w", "-o", options, "start"}
	if err := allowedPostgresCommand(pgCtl, private); err != nil {
		t.Fatal(err)
	}
	public := append([]string{}, private...)
	public[6] = strings.Replace(options, "listen_addresses=127.0.0.1", "listen_addresses=0.0.0.0", 1)
	if err := allowedPostgresCommand(pgCtl, public); err == nil {
		t.Fatal("a public listen address must be refused")
	}
	cases := []string{
		strings.Replace(options, filepath.Join(data, "pg_hba.conf"), filepath.Join(data, "other.conf"), 1),
		strings.ReplaceAll(options, `"`, ""),
		strings.Replace(options, "scram-sha-256", "md5", 1),
		strings.Replace(options, restorePGOptions, "", 1),
		strings.Replace(options, desktopTuningPGOptions, "", 1),
		strings.Replace(options, expectedSocketClause(data), ` -c unix_socket_directories="/tmp" -c unix_socket_permissions=0700`, 1),
		strings.Replace(options, expectedSocketClause(data), ` -c unix_socket_directories="`+filepath.Join(data, "run")+`" -c unix_socket_permissions=0777`, 1),
	}
	if strings.Contains(options, "unix_socket_permissions=0700") {
		cases = append(cases, strings.Replace(options, "unix_socket_permissions=0700", "unix_socket_permissions=0777", 1))
	}
	for _, changed := range cases {
		args := append([]string{}, private...)
		args[6] = changed
		if err := allowedPostgresCommand(pgCtl, args); err == nil {
			t.Fatalf("changed HBA, socket, tuning or security options were accepted: %s", changed)
		}
	}
}

func TestPgSocketDirRespectsSunPathLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		if got := pgSocketDir(`C:\obserp\pg`); got != "" {
			t.Fatalf("windows must omit unix sockets, got %q", got)
		}
		return
	}
	short := filepath.Join(t.TempDir(), "s", "pg")
	shortDir := pgSocketDir(short)
	spaced := filepath.Join(t.TempDir(), "Alice Smith", "pg")
	spacedDir := pgSocketDir(spaced)
	long := filepath.Join(t.TempDir(), strings.Repeat("nested-dir-", 11), "pg")
	longDir := pgSocketDir(long)
	for _, entry := range []struct {
		name string
		dir  string
	}{{"short", shortDir}, {"spaced", spacedDir}, {"long", longDir}} {
		if entry.dir != "" {
			lockLen := len(filepath.Join(entry.dir, ".s.PGSQL."+pgPort()+".lock"))
			if lockLen >= 104 {
				t.Fatalf("%s socket lock path exceeds SUN_LEN (%d): %s", entry.name, lockLen, entry.dir)
			}
			if !strings.HasPrefix(entry.dir, "/") {
				t.Fatalf("%s socket dir must be absolute: %q", entry.name, entry.dir)
			}
		}
	}
	if longDir == filepath.Join(long, "run") {
		t.Fatalf("overlong dataDir should not use nested run/ dir: %q", longDir)
	}
}

func TestStopPostgresMissingCluster(t *testing.T) {
	err := StopPostgres(Layout{Postgres: filepath.Join(t.TempDir(), "postgres")}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
}

func TestDefaultRunnerRecordsERPPid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "node")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	server := filepath.Join(dir, "server.js")
	if err := os.WriteFile(server, []byte("// fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	erpPIDDir = dir
	recordERP = true
	t.Cleanup(func() {
		recordERP = false
		erpPIDDir = ""
	})
	wait, kill, err := defaultRunner(Command{Name: script, Args: []string{server}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		kill()
		_ = wait()
	}()
	body, err := os.ReadFile(filepath.Join(dir, "erp.pid"))
	if err != nil {
		t.Fatal(err)
	}
	var record processRecord
	if err := json.Unmarshal(body, &record); err != nil || record.PID <= 1 || record.Identity == "" {
		t.Fatal("missing owned process identity")
	}
}

func TestStopPIDStopsTheRecordedProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sleep fixture")
	}
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
	})
	dir := t.TempDir()
	if err := writePID(dir, cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	stopPID(dir)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("process was still running")
	}
}

func TestStartStackLeavesAnOpenERPAlone(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	raw := "http://" + ln.Addr().String()
	err = StartStack(ctx, Layout{Node: "node", Server: "server.js"}, t.TempDir(), raw, nil, func(Command) (func() error, func(), error) {
		t.Fatal("erp was already listening")
		return nil, nil, nil
	})
	if err == nil || !strings.Contains(err.Error(), "OBSERP_ERP_URL") || !strings.Contains(err.Error(), "พอร์ต") {
		t.Fatalf("err = %v", err)
	}
}

func postgresFixture(t *testing.T) (Layout, string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "postgres", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, exeName("postgres")), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := hardenCreated(data); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDBCredentials(data, true); err != nil {
		t.Fatal(err)
	}
	if err := markSecureCluster(data); err != nil {
		t.Fatal(err)
	}
	return Layout{Postgres: filepath.Join(bin, exeName("postgres"))}, data
}

func TestPrivateDirectoryLeavesAnExistingLooseDirectoryUnchanged(t *testing.T) {
	parent := t.TempDir()
	loose := filepath.Join(parent, "loose")
	if err := os.Mkdir(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := privateDirectory(loose); err == nil || !strings.Contains(err.Error(), "refusing to change unrelated permissions") {
		t.Fatalf("err = %v", err)
	}
	fresh := filepath.Join(parent, "fresh")
	if err := privateDirectory(fresh); err != nil {
		t.Fatal(err)
	}
	if err := privateDirectory(fresh); err != nil {
		t.Fatal(err)
	}
	if err := privateDirectory(loose); err == nil || !strings.Contains(err.Error(), "refusing to change unrelated permissions") {
		t.Fatalf("loose directory was rewritten: %v", err)
	}
}

// A developer's own OBSERP_DB_* settings must not change any test in this package.
func init() {
	for _, key := range dbProfileKeys {
		os.Unsetenv(key)
	}
}

// unusedPGPort points this test at a free loopback port, so nothing in it can
// reach the default port of an installed cluster.
func unusedPGPort(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	listener.Close()
	t.Setenv("OBSERP_PG_PORT", port)
}

// dbProfileEnv clears every profile key, then applies the given ones.
func dbProfileEnv(t *testing.T, pairs ...string) {
	t.Helper()
	for _, key := range dbProfileKeys {
		t.Setenv(key, "")
	}
	for i := 0; i < len(pairs); i += 2 {
		t.Setenv(pairs[i], pairs[i+1])
	}
}

func TestDesktopProfileIsTheUnchangedDefault(t *testing.T) {
	// A literal copy: the laptop sizing must not drift when the profile code changes.
	const laptop = " -c shared_buffers=32MB -c max_connections=25 -c work_mem=2MB -c maintenance_work_mem=16MB -c effective_cache_size=128MB -c wal_buffers=1MB -c max_worker_processes=2 -c max_parallel_workers=0 -c jit=off"
	for _, name := range []string{"", "desktop"} {
		dbProfileEnv(t, "OBSERP_DB_PROFILE", name)
		profile, err := resolveDBProfile()
		if err != nil || profile != (dbProfile{poolMax: 4}) {
			t.Fatalf("profile %q = %+v, %v", name, profile, err)
		}
		if got := profile.tuningPGOptions(); got != laptop {
			t.Fatalf("profile %q tuning = %q", name, got)
		}
		if options := pgStartOptions("/srv/obserp/pg"); !strings.HasSuffix(options, laptop+restorePGOptions+securePGOptions) {
			t.Fatalf("profile %q start options = %q", name, options)
		}
	}
}

func TestServerProfileSizesPostgresAndPool(t *testing.T) {
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server")
	profile, err := resolveDBProfile()
	want := dbProfile{server: true, maxConnections: 200, sharedBuffersMB: 512, workMemMB: 16, effectiveCacheMB: 2048, poolMax: 50, poolMin: 10}
	if err != nil || profile != want {
		t.Fatalf("profile = %+v, %v", profile, err)
	}
	const tuning = " -c shared_buffers=512MB -c max_connections=200 -c work_mem=16MB -c maintenance_work_mem=256MB -c effective_cache_size=2048MB -c wal_buffers=16MB -c max_worker_processes=8 -c max_parallel_workers=4 -c jit=off"
	if got := profile.tuningPGOptions(); got != tuning {
		t.Fatalf("tuning = %q", got)
	}

	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server",
		"OBSERP_DB_PG_MAX_CONNECTIONS", "400", "OBSERP_DB_PG_SHARED_BUFFERS_MB", "4096", "OBSERP_DB_PG_WORK_MEM_MB", "32",
		"OBSERP_DB_PG_EFFECTIVE_CACHE_SIZE_MB", "12288", "OBSERP_DB_MAX_CONNS", "250", "OBSERP_DB_MIN_CONNS", "0", "OBSERP_DB_SIMPLE_PROTOCOL", "1")
	profile, err = resolveDBProfile()
	want = dbProfile{server: true, maxConnections: 400, sharedBuffersMB: 4096, workMemMB: 32, effectiveCacheMB: 12288, poolMax: 250, simpleProtocol: true}
	if err != nil || profile != want {
		t.Fatalf("overridden profile = %+v, %v", profile, err)
	}
	if got := profile.tuningPGOptions(); !strings.HasPrefix(got, " -c shared_buffers=4096MB -c max_connections=400 -c work_mem=32MB ") || !strings.Contains(got, " -c effective_cache_size=12288MB ") {
		t.Fatalf("overridden tuning = %q", got)
	}
}

func TestDBProfileRejectsWhatItDoesNotAllow(t *testing.T) {
	unusedPGPort(t)
	for _, env := range [][]string{
		{"OBSERP_DB_PROFILE", "Server"},
		{"OBSERP_DB_PROFILE", "server "},
		{"OBSERP_DB_PROFILE", "cloud"},
		// Overrides belong to the server profile only.
		{"OBSERP_DB_MAX_CONNS", "8"},
		{"OBSERP_DB_PROFILE", "desktop", "OBSERP_DB_PG_SHARED_BUFFERS_MB", "512"},
		{"OBSERP_DB_PROFILE", "desktop", "OBSERP_DB_SIMPLE_PROTOCOL", "1"},
		// Bounds are enforced, not clamped.
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_MAX_CONNS", "3"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_MAX_CONNS", "251"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_MIN_CONNS", "-1"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_MIN_CONNS", "51"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_MAX_CONNECTIONS", "49"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_MAX_CONNECTIONS", "1001"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_SHARED_BUFFERS_MB", "127"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_SHARED_BUFFERS_MB", "65537"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_WORK_MEM_MB", "1025"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_EFFECTIVE_CACHE_SIZE_MB", "255"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_SIMPLE_PROTOCOL", "2"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_SIMPLE_PROTOCOL", "true"},
		// Only canonical decimal integers: no units, signs, spaces or option text.
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_SHARED_BUFFERS_MB", "1GB"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_SHARED_BUFFERS_MB", "0512"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_WORK_MEM_MB", "+16"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_WORK_MEM_MB", " 16"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_MAX_CONNECTIONS", "200 -c listen_addresses=0.0.0.0"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_WORK_MEM_MB", "16MB -c fsync=off"},
		// An explicit pool size must leave the reserved backends free.
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_MAX_CONNS", "176"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_MAX_CONNECTIONS", "60", "OBSERP_DB_MAX_CONNS", "50"},
		{"OBSERP_DB_PROFILE", "server", "OBSERP_DB_MAX_CONNS", "8", "OBSERP_DB_MIN_CONNS", "9"},
	} {
		dbProfileEnv(t, env...)
		if profile, err := resolveDBProfile(); err == nil {
			t.Fatalf("%v was accepted as %+v", env, profile)
		}
		// Nothing starts and no pool opens on an invalid profile.
		if loopbackStartOptions(pgStartOptions("/srv/obserp/pg"), "/srv/obserp/pg") {
			t.Fatalf("%v produced accepted start options", env)
		}
		layout, data := postgresFixture(t)
		err := ensurePostgres(context.Background(), layout, data, func() bool { return false }, func(Command) error {
			t.Fatalf("%v must not run a postgres command", env)
			return nil
		}, nil)
		if err == nil || !strings.Contains(err.Error(), "OBSERP_DB_") {
			t.Fatalf("%v ensurePostgres err = %v", env, err)
		}
		if _, err := OpenApplicationDatabase(context.Background(), data); err == nil || !strings.Contains(err.Error(), "OBSERP_DB_") {
			t.Fatalf("%v OpenApplicationDatabase err = %v", env, err)
		}
	}
	// The pool may use everything above the reserved backends, and no more.
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server", "OBSERP_DB_MAX_CONNS", "175")
	if _, err := resolveDBProfile(); err != nil {
		t.Fatal(err)
	}
	// A pool size that was not set follows the sizes that were, so every
	// documented bound works on its own.
	for _, tc := range []struct {
		key, value       string
		poolMax, poolMin int
	}{
		{"OBSERP_DB_PG_MAX_CONNECTIONS", "50", 25, 10},
		{"OBSERP_DB_PG_MAX_CONNECTIONS", "30", 0, 0}, // below the bound: still refused
		{"OBSERP_DB_MAX_CONNS", "4", 4, 4},
		{"OBSERP_DB_MAX_CONNS", "8", 8, 8},
		{"OBSERP_DB_MIN_CONNS", "50", 50, 50},
	} {
		dbProfileEnv(t, "OBSERP_DB_PROFILE", "server", tc.key, tc.value)
		profile, err := resolveDBProfile()
		if tc.poolMax == 0 {
			if err == nil {
				t.Fatalf("%s=%s was accepted", tc.key, tc.value)
			}
			continue
		}
		if err != nil || profile.poolMax != tc.poolMax || profile.poolMin != tc.poolMin {
			t.Fatalf("%s=%s gives pool %d/%d, %v", tc.key, tc.value, profile.poolMax, profile.poolMin, err)
		}
	}
}

// The launcher starts PostgreSQL; the application child is started with an
// allowlisted environment that carries no OBSERP_DB_* setting.
func TestLauncherRecordsTheProfileForTheApplication(t *testing.T) {
	t.Setenv("DATA_FACTORY_HOME", "")
	unusedPGPort(t)
	layout, data := postgresFixture(t)
	if err := os.WriteFile(filepath.Join(data, "PG_VERSION"), []byte("16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ownCluster(t, data)
	live := "200"
	launch := func() error {
		return ensurePostgres(context.Background(), layout, data, func() bool { return true }, func(Command) error {
			t.Fatal("cluster was already up")
			return nil
		}, func(_ context.Context, _, _, _, sql string) ([][]string, error) {
			if sql == "show max_connections" {
				return [][]string{{live}}, nil
			}
			return nil, nil
		})
	}
	child := func() (dbProfile, error) {
		t.Helper()
		dbProfileEnv(t)
		if env, err := ChildEnv(os.Environ(), "3100"); err != nil || strings.Contains(strings.Join(env, "\n"), "OBSERP_DB_") {
			t.Fatalf("the child environment changed; revisit the profile record: %v", err)
		}
		return applicationDBProfile(data)
	}

	if profile, err := child(); err != nil || profile != (dbProfile{poolMax: 4}) {
		t.Fatalf("no record: %+v, %v", profile, err)
	}
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server", "OBSERP_DB_MAX_CONNS", "120", "OBSERP_DB_MIN_CONNS", "20")
	if err := launch(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(secretsDir(data), dbProfileRecord)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("profile record: %v", err)
	}
	want := dbProfile{server: true, maxConnections: 200, sharedBuffersMB: 512, workMemMB: 16, effectiveCacheMB: 2048, poolMax: 120, poolMin: 20}
	if profile, err := child(); err != nil || profile != want {
		t.Fatalf("recorded profile = %+v, %v", profile, err)
	}
	// The application's own settings win over the record.
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "desktop")
	if profile, err := applicationDBProfile(data); err != nil || profile.server {
		t.Fatalf("own environment = %+v, %v", profile, err)
	}
	// The record is validated like the environment, and unknown keys are never read.
	for body, ok := range map[string]bool{
		`{"OBSERP_DB_PROFILE":"server","EXTRA":"-c fsync=off"}`:                       true,
		`{"OBSERP_DB_PROFILE":"server","OBSERP_DB_MAX_CONNS":"9999"}`:                 false,
		`{"OBSERP_DB_PROFILE":"server","OBSERP_DB_PG_WORK_MEM_MB":"16 -c fsync=off"}`: false,
		`{"OBSERP_DB_PROFILE":"cloud"}`:                                               false,
		`{"OBSERP_DB_MAX_CONNS":"8"}`:                                                 false,
		`not json`:                                                                    false,
	} {
		if err := writeDataFile(secretsDir(data), dbProfileRecord, []byte(body)); err != nil {
			t.Fatal(err)
		}
		if profile, err := child(); (err == nil) != ok {
			t.Fatalf("record %s: %+v, %v", body, profile, err)
		}
		if ok {
			continue // a valid record would go on to dial PostgreSQL
		}
		if _, err := OpenApplicationDatabase(context.Background(), data); err == nil || !strings.Contains(err.Error(), "OBSERP_DB_") {
			t.Fatalf("record %s opened a pool: %v", body, err)
		}
	}
	// A cluster that kept the desktop sizing is refused until it is restarted.
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server")
	live = "25"
	if err := launch(); err == nil || err.Error() != serverProfileNotRunning {
		t.Fatalf("a desktop-sized cluster was accepted under the server profile: %v", err)
	}
	// Starting as desktop again rewrites the record.
	dbProfileEnv(t)
	if err := launch(); err != nil {
		t.Fatal(err)
	}
	if profile, err := child(); err != nil || profile != (dbProfile{poolMax: 4}) {
		t.Fatalf("desktop record: %+v, %v", profile, err)
	}
}

func TestStartCommandGuardFollowsTheProfile(t *testing.T) {
	bin := t.TempDir()
	pgCtl := filepath.Join(bin, "pg_ctl")
	if err := os.WriteFile(pgCtl, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "pg")
	start := func(options string) error {
		return allowedPostgresCommand(pgCtl, []string{"-D", data, "-l", filepath.Join(data, "server.log"), "-w", "-o", options, "start"})
	}
	dbProfileEnv(t)
	desktop := pgStartOptions(data)
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server")
	server := pgStartOptions(data)
	if desktop == server || !strings.Contains(server, "-c listen_addresses=127.0.0.1 ") || !strings.HasSuffix(server, restorePGOptions+securePGOptions) {
		t.Fatalf("server start options = %q", server)
	}
	if err := start(server); err != nil {
		t.Fatal(err)
	}
	for _, changed := range []string{
		desktop,
		strings.Replace(server, "max_connections=200", "max_connections=201", 1),
		strings.Replace(server, "shared_buffers=512MB", "shared_buffers=512GB", 1),
		strings.Replace(server, " -c jit=off", " -c jit=off -c fsync=off", 1),
		strings.Replace(server, "listen_addresses=127.0.0.1", "listen_addresses=0.0.0.0", 1),
	} {
		if err := start(changed); err == nil {
			t.Fatalf("server profile accepted other start options: %s", changed)
		}
	}
	dbProfileEnv(t)
	if err := start(desktop); err != nil {
		t.Fatal(err)
	}
	if err := start(server); err == nil {
		t.Fatal("desktop profile accepted server start options")
	}
}

// TestServerProfileStartsPortablePostgres proves the real server accepts every
// server-profile setting. It needs a portable PostgreSQL tree and uses its own
// temporary cluster on a free loopback port.
func TestServerProfileStartsPortablePostgres(t *testing.T) {
	tree := os.Getenv("OBSERP_PG_TREE")
	if tree == "" {
		t.Skip("set OBSERP_PG_TREE to a portable postgres tree")
	}
	data, err := os.MkdirTemp("", "obserp-pg-profile-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(data) })
	unusedPGPort(t)
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_WORK_MEM_MB", "24")
	layout := Layout{Postgres: filepath.Join(tree, "bin", exeName("postgres"))}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	run := func(name string, args ...string) {
		t.Helper()
		command := exec.CommandContext(ctx, filepath.Join(tree, "bin", exeName(name)), args...)
		command.Env = postgresEnv(layout)
		if isPgCtlStart(command.Path, args) {
			if err := runPgCtlStart(command, data); err != nil {
				log, _ := os.ReadFile(filepath.Join(data, "pg_ctl.log"))
				t.Fatalf("isolated fixture %s failed: %v\n%s", name, err, log)
			}
			return
		}
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("isolated fixture %s failed: %v\n%s", name, err, out)
		}
	}
	// Trust exists only in this new throwaway fixture, never an application cluster.
	run("initdb", "-D", data, "-U", "boombignose", "--auth-local=trust", "--auth-host=trust", "--encoding=UTF8", "--no-locale")
	if sockDir := pgSocketDir(data); sockDir != "" {
		if err := privateDirectory(sockDir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	}
	run("pg_ctl", "-D", data, "-l", filepath.Join(data, "server.log"), "-w", "-o", pgStartOptions(data), "start")
	t.Cleanup(func() {
		command := exec.Command(filepath.Join(tree, "bin", exeName("pg_ctl")), "-D", data, "-m", "fast", "stop")
		command.Env = postgresEnv(layout)
		_ = command.Run()
	})
	rows, err := queryAuthenticated(ctx, pgAddr(), "boombignose", "postgres", "", `select string_agg(current_setting(name), ',' order by ordinality) from unnest(array['max_connections','shared_buffers','work_mem','maintenance_work_mem','effective_cache_size','wal_buffers','max_worker_processes','max_parallel_workers','jit','max_locks_per_transaction','listen_addresses']) with ordinality as setting(name, ordinality)`)
	if err != nil || len(rows) != 1 || len(rows[0]) != 1 {
		t.Fatalf("rows = %v, err = %v", rows, err)
	}
	if got, want := rows[0][0], "200,512MB,24MB,256MB,2GB,16MB,8,4,off,512,127.0.0.1"; got != want {
		t.Fatalf("live settings = %s, want %s", got, want)
	}

	// The real application pool opens at the server size on this cluster. Like
	// the application child, it has only the launcher's record to go by.
	if _, err := loadDBCredentials(data, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(secretsDir(data)) })
	if err := recordDBProfile(data); err != nil {
		t.Fatal(err)
	}
	if err := confirmServerProfile(ctx, dbProfile{server: true, maxConnections: 200}, pgAddr(), func(ctx context.Context, addr, user, database, sql string) ([][]string, error) {
		return queryAuthenticated(ctx, addr, user, database, "", sql)
	}); err != nil {
		t.Fatal(err)
	}
	dbProfileEnv(t)
	for _, statement := range []string{"create role boombignose_rest login noinherit", "create database boombignose"} {
		if _, err := queryAuthenticated(ctx, pgAddr(), "boombignose", "postgres", "", statement); err != nil {
			t.Fatal(err)
		}
	}
	pool, err := OpenApplicationDatabase(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if config := pool.Config(); config.MaxConns != 50 || config.MinConns != 10 {
		t.Fatalf("live pool = %d/%d", config.MaxConns, config.MinConns)
	}
	pool.Close()
	// A larger profile than the one PostgreSQL was started with needs a restart first.
	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server", "OBSERP_DB_PG_MAX_CONNECTIONS", "400")
	if err := recordDBProfile(data); err != nil {
		t.Fatal(err)
	}
	dbProfileEnv(t)
	if pool, err := OpenApplicationDatabase(ctx, data); err == nil || err.Error() != serverProfileNotRunning {
		if pool != nil {
			pool.Close()
		}
		t.Fatalf("a pool opened against a cluster that is not running the profile: %v", err)
	}
}

func TestHelperBundleGrandchildHoldsOutput(t *testing.T) {
	role := os.Getenv("OBSERP_BUNDLE_TEST_ROLE")
	if role == "" {
		return
	}
	switch role {
	case "grandchild":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "pg_ctl":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		grand := exec.Command(exe, "-test.run=^TestHelperBundleGrandchildHoldsOutput$")
		grand.Env = append(os.Environ(), "OBSERP_BUNDLE_TEST_ROLE=grandchild")
		grand.Stdout = os.Stdout
		grand.Stderr = os.Stderr
		if err := grand.Start(); err != nil {
			os.Exit(3)
		}
		if pidFile := os.Getenv("OBSERP_BUNDLE_TEST_PIDFILE"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(grand.Process.Pid)), 0o600)
		}
		os.Exit(0)
	case "launcher":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(4)
		}
		dataDir := os.Getenv("OBSERP_BUNDLE_TEST_DATADIR")
		proc := exec.Command(exe, "-test.run=^TestHelperBundleGrandchildHoldsOutput$")
		proc.Env = append(os.Environ(), "OBSERP_BUNDLE_TEST_ROLE=pg_ctl")
		if err := runPgCtlStart(proc, dataDir); err != nil {
			os.Exit(5)
		}
		os.Exit(0)
	}
}

func TestRunPgCtlStartDoesNotLeakCallerPipeToGrandchild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	pidFile := filepath.Join(dataDir, "grandchild.pid")
	killGrandchild := func() {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
					_, _ = p.Wait()
				}
			}
		}
	}
	t.Cleanup(killGrandchild)
	launcher := exec.Command(exe, "-test.run=^TestHelperBundleGrandchildHoldsOutput$")
	launcher.Env = append(os.Environ(),
		"OBSERP_BUNDLE_TEST_ROLE=launcher",
		"OBSERP_BUNDLE_TEST_DATADIR="+dataDir,
		"OBSERP_BUNDLE_TEST_PIDFILE="+pidFile,
	)
	done := make(chan error, 1)
	go func() {
		_, err := launcher.CombinedOutput()
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("launcher failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		killGrandchild()
		t.Fatal("runPgCtlStart leaked caller stdout/stderr pipe to detached grandchild")
	}
}
