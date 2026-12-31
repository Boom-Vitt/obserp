package bundle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Boom-Vitt/obserp/internal/launch"
	"github.com/jackc/pgx/v5"
)

const defaultPGPort = "54329"

// DataDir is where initdb writes the cluster. It is outside the installer
// so an AppImage mount can stay read-only.
func DataDir() (string, error) {
	dir := strings.TrimSpace(os.Getenv("OBSERP_DATA"))
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "share", "boombignose", "pg")
	}
	path, err := canonicalPath(dir)
	if err != nil {
		return "", err
	}
	if !safeDataDir(dir) || !safeDataDir(path) {
		return "", errors.New("native data requires an absolute path without traversal, control or shell expansion characters")
	}
	return path, nil
}

func pgAddr() string {
	return net.JoinHostPort("127.0.0.1", pgPort())
}

// ourCluster reports whether postmaster.pid in dataDir is a live process
// for this directory and port. This is only a preliminary ownership check;
// stopping also requires authenticated confirmation of the data directory.
func ourCluster(dataDir, port string) bool {
	body, err := os.ReadFile(filepath.Join(dataDir, "postmaster.pid"))
	if err != nil {
		return false
	}
	lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	if len(lines) < 4 {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || !processAlive(pid) {
		return false
	}
	if filepath.Clean(strings.TrimSpace(lines[1])) != filepath.Clean(dataDir) {
		return false
	}
	return strings.TrimSpace(lines[3]) == port
}

func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	if runtime.GOOS == "windows" {
		_, err := processIdentity(pid)
		return err == nil
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

func pgPort() string {
	return servicePort("OBSERP_PG_PORT", defaultPGPort)
}

type sqlQuery func(ctx context.Context, addr, user, database, sql string) ([][]string, error)
type cmdRun func(Command) error

func safeDataDir(dir string) bool {
	// pg_ctl embeds paths in a shell command, even though its own argv is separate.
	return filepath.IsAbs(dir) && !strings.Contains(dir, "..") && !strings.ContainsAny(dir, "\"$`%!") &&
		(runtime.GOOS == "windows" || !strings.ContainsRune(dir, '\\')) &&
		strings.IndexFunc(dir, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

func allowedPgCtl(args []string) bool {
	if len(args) == 5 && args[0] == "-D" && safeDataDir(args[1]) && args[2] == "-m" && args[3] == "fast" && args[4] == "stop" {
		return true
	}
	if len(args) != 8 || args[0] != "-D" || !safeDataDir(args[1]) || args[2] != "-l" || args[4] != "-w" || args[5] != "-o" || args[7] != "start" {
		return false
	}
	if args[3] != filepath.Join(args[1], "server.log") {
		return false
	}
	return loopbackStartOptions(args[6], args[1])
}

func initdbAllowed(args []string) bool {
	if len(args) != 9 || args[0] != "-D" || !safeDataDir(args[1]) || args[2] != "-U" || args[3] != "boombignose" {
		return false
	}
	if args[4] != "--auth-local=scram-sha-256" || args[5] != "--auth-host=scram-sha-256" || args[6] != "--encoding=UTF8" || args[7] != "--pwfile="+passwordPath(args[1]) {
		return false
	}
	return args[8] == "--locale=C" || args[8] == "--no-locale"
}

const securePGOptions = " -c password_encryption=scram-sha-256 -c log_statement=none -c log_min_duration_statement=-1 -c log_min_error_statement=panic"

// Desktop memory tuning keeps idle RSS lean on desktop machines (~20-28 MB)
// without sacrificing local single-user/team latency.
const desktopTuningPGOptions = " -c shared_buffers=32MB -c max_connections=25 -c work_mem=2MB -c maintenance_work_mem=16MB -c effective_cache_size=128MB -c wal_buffers=1MB -c max_worker_processes=2 -c max_parallel_workers=0 -c jit=off"

// Backup restore replaces the whole ERP in one transaction, which locks every
// object. The default 64 runs out of shared memory; the ERP needed about 90
// (#204). 512 keeps ~5x headroom for about 4 MB shared memory under max_connections=25
// (about 30 MB under the server profile's 200). It takes effect when PostgreSQL next starts.
const restorePGOptions = " -c max_locks_per_transaction=512"

// reservedBackends is the whole desktop max_connections budget. It already
// covers the auth pool, REST, auth service, migrations and superuser slots, so
// the server profile keeps that much headroom above the application pool.
const reservedBackends = 25

// dbProfile is the database sizing chosen by OBSERP_DB_PROFILE.
type dbProfile struct {
	server                                                       bool
	maxConnections, sharedBuffersMB, workMemMB, effectiveCacheMB int // PostgreSQL
	poolMax, poolMin                                             int // application pgxpool
	simpleProtocol                                               bool
}

// dbProfileKeys is every setting the profile reads. Nothing else is consulted.
var dbProfileKeys = []string{
	"OBSERP_DB_PROFILE", "OBSERP_DB_PG_MAX_CONNECTIONS", "OBSERP_DB_PG_SHARED_BUFFERS_MB", "OBSERP_DB_PG_WORK_MEM_MB",
	"OBSERP_DB_PG_EFFECTIVE_CACHE_SIZE_MB", "OBSERP_DB_MAX_CONNS", "OBSERP_DB_MIN_CONNS", "OBSERP_DB_SIMPLE_PROTOCOL",
}

// resolveDBProfile reads the database profile from this process's environment.
func resolveDBProfile() (dbProfile, error) { return dbProfileFrom(os.Getenv) }

// dbProfileFrom builds the profile. desktop (the default) is the laptop
// sizing and takes no overrides. server sizes PostgreSQL and the application
// pool for a multi-user high-transaction host. The keys below are the complete
// override allowlist: each is a plain decimal integer inside its bounds, so no
// setting text ever reaches the PostgreSQL command line. An invalid value is
// an error, never a silent fallback or clamp.
func dbProfileFrom(setting func(string) string) (dbProfile, error) {
	profile := dbProfile{poolMax: 4}
	switch setting("OBSERP_DB_PROFILE") {
	case "", "desktop":
	case "server":
		profile = dbProfile{server: true, maxConnections: 200, sharedBuffersMB: 512, workMemMB: 16, effectiveCacheMB: 2048, poolMax: 50, poolMin: 10}
	default:
		return dbProfile{}, errors.New("OBSERP_DB_PROFILE must be desktop or server")
	}
	simple := 0
	for _, override := range []struct {
		key      string
		min, max int
		value    *int
	}{
		{"OBSERP_DB_PG_MAX_CONNECTIONS", 50, 1000, &profile.maxConnections},
		{"OBSERP_DB_PG_SHARED_BUFFERS_MB", 128, 65536, &profile.sharedBuffersMB},
		{"OBSERP_DB_PG_WORK_MEM_MB", 4, 1024, &profile.workMemMB},
		{"OBSERP_DB_PG_EFFECTIVE_CACHE_SIZE_MB", 256, 1048576, &profile.effectiveCacheMB},
		{"OBSERP_DB_MAX_CONNS", 4, 250, &profile.poolMax},
		{"OBSERP_DB_MIN_CONNS", 0, 250, &profile.poolMin},
		{"OBSERP_DB_SIMPLE_PROTOCOL", 0, 1, &simple},
	} {
		raw := setting(override.key)
		if raw == "" {
			continue
		}
		if !profile.server {
			return dbProfile{}, fmt.Errorf("%s requires OBSERP_DB_PROFILE=server", override.key)
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < override.min || n > override.max || strconv.Itoa(n) != raw {
			return dbProfile{}, fmt.Errorf("%s must be a decimal integer from %d to %d", override.key, override.min, override.max)
		}
		*override.value = n
	}
	profile.simpleProtocol = simple == 1
	if profile.server {
		// A pool size that was not set follows the sizes that were.
		if setting("OBSERP_DB_MAX_CONNS") == "" {
			profile.poolMax = min(profile.poolMax, profile.maxConnections-reservedBackends)
		}
		if setting("OBSERP_DB_MIN_CONNS") == "" {
			profile.poolMin = min(profile.poolMin, profile.poolMax)
		}
	}
	if profile.poolMin > profile.poolMax {
		return dbProfile{}, errors.New("OBSERP_DB_MIN_CONNS must not exceed OBSERP_DB_MAX_CONNS")
	}
	if profile.server && profile.poolMax > profile.maxConnections-reservedBackends {
		return dbProfile{}, fmt.Errorf("OBSERP_DB_MAX_CONNS must leave %d connections below OBSERP_DB_PG_MAX_CONNECTIONS", reservedBackends)
	}
	return profile, nil
}

const dbProfileRecord = "db.profile"

// recordDBProfile saves the settings PostgreSQL is being started with. The
// application process gets an allowlisted environment without OBSERP_DB_*
// (see ChildEnv), so this private record is how it learns the pool size.
func recordDBProfile(dataDir string) error {
	settings := map[string]string{}
	for _, key := range dbProfileKeys {
		if value := os.Getenv(key); value != "" {
			settings[key] = value
		}
	}
	body, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return writeDataFile(secretsDir(dataDir), dbProfileRecord, body)
}

// applicationDBProfile is the profile for the application pool: this
// process's own OBSERP_DB_* settings when it has any, otherwise the record
// written when PostgreSQL was started. The record passes the same validation.
func applicationDBProfile(dataDir string) (dbProfile, error) {
	for _, key := range dbProfileKeys {
		if os.Getenv(key) != "" {
			return resolveDBProfile()
		}
	}
	body, err := privateRead(filepath.Join(secretsDir(dataDir), dbProfileRecord))
	if os.IsNotExist(err) {
		return resolveDBProfile()
	}
	settings := map[string]string{}
	if err != nil || json.Unmarshal(body, &settings) != nil {
		return dbProfile{}, errors.New("the OBSERP_DB_PROFILE record is unreadable; start the stack again to rewrite it")
	}
	return dbProfileFrom(func(key string) string { return settings[key] })
}

const serverProfileNotRunning = "PostgreSQL is not running the server profile yet; stop the stack and start it again to apply OBSERP_DB_PROFILE=server"

// confirmServerProfile refuses a cluster that kept an older, smaller sizing:
// a running PostgreSQL only takes new start options when it is restarted.
func confirmServerProfile(ctx context.Context, profile dbProfile, addr string, query sqlQuery) error {
	if !profile.server {
		return nil
	}
	if query == nil {
		query = queryPostgres
	}
	rows, err := query(ctx, addr, "boombignose", "postgres", "show max_connections")
	if err != nil {
		return err
	}
	if len(rows) != 1 || len(rows[0]) != 1 {
		return errors.New(serverProfileNotRunning)
	}
	if live, err := strconv.Atoi(rows[0][0]); err != nil || live < profile.maxConnections {
		return errors.New(serverProfileNotRunning)
	}
	return nil
}

// tuningPGOptions is the memory and concurrency part of the PostgreSQL start
// options. Desktop is byte-for-byte the constant above.
func (p dbProfile) tuningPGOptions() string {
	if !p.server {
		return desktopTuningPGOptions
	}
	return fmt.Sprintf(" -c shared_buffers=%dMB -c max_connections=%d -c work_mem=%dMB -c maintenance_work_mem=256MB -c effective_cache_size=%dMB -c wal_buffers=16MB -c max_worker_processes=8 -c max_parallel_workers=4 -c jit=off",
		p.sharedBuffersMB, p.maxConnections, p.workMemMB, p.effectiveCacheMB)
}

func pgSocketDir(dataDir string) string {
	if runtime.GOOS == "windows" || !safeDataDir(dataDir) {
		return ""
	}
	port := pgPort()
	maxLockPath := 104
	cand := filepath.Join(dataDir, "run")
	if safeDataDir(cand) && len(filepath.Join(cand, ".s.PGSQL."+port+".lock")) < maxLockPath {
		return cand
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dataDir)))
	tmpBase, err := canonicalPath(os.TempDir())
	if err == nil {
		cand = filepath.Join(tmpBase, "obserp-pg-"+hex.EncodeToString(sum[:6]))
		if safeDataDir(cand) && len(filepath.Join(cand, ".s.PGSQL."+port+".lock")) < maxLockPath {
			return cand
		}
	}
	return ""
}

func expectedSocketClause(dataDir string) string {
	if sockDir := pgSocketDir(dataDir); sockDir != "" {
		return ` -c unix_socket_directories="` + sockDir + `" -c unix_socket_permissions=0700`
	}
	return " -c unix_socket_directories="
}

func loopbackStartOptions(opts, dataDir string) bool {
	profile, err := resolveDBProfile()
	if err != nil {
		return false
	}
	base, ok := strings.CutSuffix(opts, profile.tuningPGOptions()+restorePGOptions+securePGOptions)
	if !ok {
		return false
	}
	base, ok = strings.CutSuffix(base, ` -c hba_file="`+filepath.Join(dataDir, "pg_hba.conf")+`"`)
	if !ok {
		return false
	}
	base, ok = strings.CutSuffix(base, expectedSocketClause(dataDir))
	if !ok {
		return false
	}
	const prefix = "-c listen_addresses=127.0.0.1 -c port="
	port, ok := strings.CutPrefix(base, prefix)
	if !ok {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == port
}

// allowedPostgresCommand accepts initdb for a new cluster and pg_ctl start/stop.
// The listen address inside pg_ctl -o must be 127.0.0.1.
func allowedPostgresCommand(name string, args []string) error {
	if !filepath.IsAbs(name) || strings.ContainsAny(name, "\x00\r\n") {
		return errors.New("refusing postgres command")
	}
	base := strings.ToLower(filepath.Base(name))
	switch base {
	case "initdb", "initdb.exe":
		if !initdbAllowed(args) {
			return errors.New("refusing postgres command")
		}
	case "pg_ctl", "pg_ctl.exe":
		if !allowedPgCtl(args) {
			return errors.New("refusing postgres command")
		}
	default:
		return errors.New("refusing postgres command")
	}
	info, err := os.Stat(name)
	if err != nil || info.IsDir() {
		return errors.New("refusing postgres command")
	}
	return nil
}

func isPgCtlStart(name string, args []string) bool {
	base := strings.ToLower(filepath.Base(name))
	return (base == "pg_ctl" || base == "pg_ctl.exe") && len(args) > 0 && args[len(args)-1] == "start"
}

func runPgCtlStart(proc *exec.Cmd, dataDir string) error {
	// Direct pg_ctl start to a regular file inside dataDir instead of os.Stdout/os.Stderr.
	// When this process's stdout/stderr are pipes, detached postgres.exe inherits them on
	// Windows and blocks callers waiting for pipe EOF after pg_ctl or this process exits.
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	f, err := root.OpenFile("pg_ctl.log", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		_ = root.Close()
		return err
	}
	if err := hardenCreated(filepath.Join(dataDir, "pg_ctl.log")); err != nil {
		_ = f.Close()
		_ = root.Close()
		return err
	}
	proc.Stdout = f
	proc.Stderr = f
	runErr := proc.Run()
	_ = f.Close()
	if runErr != nil {
		if rf, openErr := root.Open("pg_ctl.log"); openErr == nil {
			out, _ := io.ReadAll(rf)
			_ = rf.Close()
			if len(out) > 0 {
				_, _ = os.Stderr.Write(out)
			}
		}
	}
	_ = root.Close()
	return runErr
}

func defaultCmd(cmd Command) error {
	if err := allowedPostgresCommand(cmd.Name, cmd.Args); err != nil {
		return err
	}
	// #nosec G204 -- allowedPostgresCommand accepts only initdb or pg_ctl with the fixed local arguments
	proc := exec.Command(cmd.Name, cmd.Args...)
	proc.Dir = cmd.Dir
	proc.Env = cmd.Env
	if isPgCtlStart(cmd.Name, cmd.Args) {
		return runPgCtlStart(proc, cmd.Args[1])
	}
	proc.Stdout = os.Stdout
	proc.Stderr = os.Stderr
	return proc.Run()
}

// EnsurePostgres initializes and starts the private loopback cluster.
// ERP migrations run only after the real Auth schema has been initialized.
func EnsurePostgres(ctx context.Context, layout Layout, dataDir string) error {
	before, _ := postgresProcess(dataDir)
	run := func(cmd Command) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Let pg_ctl's bounded -w startup settle before PID capture. Killing the
		// setup helper on cancellation can orphan its detached postmaster.
		err := defaultCmd(cmd)
		if life := stackFromContext(ctx); err == nil && life != nil && isPgCtlStart(cmd.Name, cmd.Args) {
			// A successful start claims this new postmaster lifetime. Never claim
			// an ambiguous failed-start PID: explicit StopAt remains available.
			if record, captureErr := postgresProcess(dataDir); captureErr == nil && record != before {
				if ownErr := life.add(func() {
					current, _ := postgresProcess(dataDir)
					if current == record && sameProcess(record) {
						_ = StopPostgres(layout, dataDir)
					}
				}); ownErr != nil {
					return ownErr
				}
			}
		}
		return err
	}
	return ensurePostgres(ctx, layout, dataDir, func() bool {
		ok, _ := launch.Listening("http://" + pgAddr())
		return ok
	}, run, queryPostgres)
}

func ensurePostgres(ctx context.Context, layout Layout, dataDir string, up func() bool, run cmdRun, query sqlQuery) error {
	if layout.Postgres == "" {
		return errors.New("native PostgreSQL runtime missing; install the complete runtime bundle")
	}
	if dataDir == "" {
		return errors.New("postgres data dir is empty")
	}
	if !safeDataDir(dataDir) {
		return errors.New("postgres data dir must be an absolute path without traversal, control or shell expansion characters")
	}
	profile, err := resolveDBProfile()
	if err != nil {
		return err
	}
	listening := up()
	if listening && !ourCluster(dataDir, pgPort()) {
		return fmt.Errorf("%s is already in use by another program. Stop that program, or set OBSERP_PG_PORT. The data directory stays at %s and the Postgres log is %s", pgAddr(), dataDir, filepath.Join(dataDir, "server.log"))
	}
	if err := privateDirectory(dataDir); err != nil {
		return err
	}
	_, versionErr := os.Stat(filepath.Join(dataDir, "PG_VERSION"))
	newCluster := os.IsNotExist(versionErr)
	if versionErr != nil && !newCluster {
		return versionErr
	}
	if !newCluster && !isSecureCluster(dataDir) {
		return errors.New("legacy or unrecognized PostgreSQL cluster: stop its owned stack, take an offline backup, then explicitly run obserp-cli secure-db; data and configuration were not changed")
	}
	credentials, err := loadDBCredentials(dataDir, newCluster)
	if err != nil {
		return err
	}
	rememberCredentials(pgAddr(), credentials)
	if err := recordDBProfile(dataDir); err != nil {
		return err
	}
	binDir := filepath.Dir(layout.Postgres)
	env := postgresEnv(layout)
	if !listening {
		if _, err := os.Stat(filepath.Join(dataDir, "PG_VERSION")); err != nil {
			initdb := filepath.Join(binDir, exeName("initdb"))
			if err := run(Command{
				Name: initdb,
				Args: initdbArgs(runtime.GOOS, dataDir),
				Env:  env,
			}); err != nil {
				return fmt.Errorf("initdb: %w", err)
			}
			if err := markSecureCluster(dataDir); err != nil {
				return err
			}
		}
		if sockDir := pgSocketDir(dataDir); sockDir != "" {
			if err := privateDirectory(sockDir); err != nil {
				return err
			}
		}
		pgCtl := filepath.Join(binDir, exeName("pg_ctl"))
		if err := run(Command{
			Name: pgCtl,
			Args: []string{
				"-D", dataDir,
				"-l", filepath.Join(dataDir, "server.log"),
				"-w",
				"-o", pgStartOptions(dataDir),
				"start",
			},
			Env: env,
		}); err != nil {
			return fmt.Errorf("pg_ctl start: %w", err)
		}
	}
	var last error
	for i := 0; i < 25; i++ {
		last = ensureDatabase(ctx, pgAddr(), query)
		if last == nil {
			return confirmServerProfile(ctx, profile, pgAddr(), query)
		}
		if !strings.Contains(strings.ToLower(last.Error()), "connection refused") {
			return last
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return last
}

func initdbArgs(goos, dataDir string) []string {
	args := []string{"-D", dataDir, "-U", "boombignose", "--auth-local=scram-sha-256", "--auth-host=scram-sha-256", "--encoding=UTF8", "--pwfile=" + passwordPath(dataDir)}
	if goos == "windows" {
		return append(args, "--no-locale")
	}
	return append(args, "--locale=C")
}

func pgStartOptions(dataDir string) string {
	// ensurePostgres refuses an invalid profile before it starts anything, and
	// the command guard recomputes the same profile, so the error is not lost here.
	profile, _ := resolveDBProfile()
	opts := fmt.Sprintf("-c listen_addresses=127.0.0.1 -c port=%s", pgPort()) + expectedSocketClause(dataDir)
	return opts + ` -c hba_file="` + filepath.Join(dataDir, "pg_hba.conf") + `"` + profile.tuningPGOptions() + restorePGOptions + securePGOptions
}

func postgresEnv(layout Layout) []string {
	return postgresEnvFor(runtime.GOOS, layout)
}

func postgresEnvFor(goos string, layout Layout) []string {
	root := filepath.Dir(filepath.Dir(layout.Postgres))
	bin := filepath.Dir(layout.Postgres)
	lib := filepath.Join(root, "lib")
	path := bin
	if goos == "windows" {
		if systemRoot := os.Getenv("SystemRoot"); systemRoot != "" {
			path = bin + ";" + filepath.Join(systemRoot, "System32")
		}
	}
	env := []string{"PATH=" + path}
	switch goos {
	case "darwin":
		env = append(env, "DYLD_LIBRARY_PATH="+lib, "DYLD_FALLBACK_LIBRARY_PATH="+lib)
	case "windows":
	default:
		env = append(env, "LD_LIBRARY_PATH="+lib)
	}
	for _, key := range []string{"HOME", "LANG", "TMPDIR", "SystemRoot", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func ensureDatabase(ctx context.Context, addr string, query sqlQuery) error {
	if query == nil {
		query = queryPostgres
	}
	_, err := query(ctx, addr, "boombignose", "postgres", "create database boombignose")
	if err == nil || strings.Contains(strings.ToLower(err.Error()), "already exists") {
		return nil
	}
	return err
}

func applyMigrations(ctx context.Context, layout Layout, addr string, query sqlQuery) error {
	// Auth owns its own migration journal; ERP filenames use a separate table.
	const table = "public.erp_schema_migrations"
	if query == nil {
		var conn *pgx.Conn
		closeConn := func() {
			if conn != nil {
				_ = conn.Close(context.Background())
				conn = nil
			}
		}
		defer closeConn()
		query = func(ctx context.Context, addr, user, database, sql string) ([][]string, error) {
			if conn == nil {
				var err error
				conn, err = connectPostgres(ctx, addr, user, database, passwordFor(addr, user))
				if err != nil {
					return nil, err
				}
			}
			rows, err := queryConnection(ctx, conn, sql)
			if err != nil {
				return nil, err
			}
			// Preserve the fresh session each command used to get. Closing a
			// non-idle connection also rolls back an unfinished transaction.
			if conn.PgConn().TxStatus() != 'I' {
				closeConn()
			} else if _, err := conn.Exec(ctx, "discard all"); err != nil {
				closeConn()
			}
			return rows, nil
		}
	}
	present, err := query(ctx, addr, "boombignose", "boombignose", "select to_regclass('"+table+"')")
	if err != nil {
		return err
	}
	if len(present) != 1 || len(present[0]) != 1 {
		return errors.New("unable to inspect ERP migration journal")
	}
	applied := map[string]bool{}
	if present[0][0] == "" {
		root := filepath.Dir(filepath.Dir(layout.Postgres))
		body, err := readBundleFile(root, "prelude-after-auth.sql")
		if err != nil {
			return err
		}
		if _, err := query(ctx, addr, "boombignose", "boombignose", strings.ReplaceAll(string(body), "\r\n", "\n")); err != nil {
			return fmt.Errorf("prelude: %w", err)
		}
	} else {
		rows, err := query(ctx, addr, "boombignose", "boombignose", "select filename from "+table)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if len(row) > 0 && row[0] != "" {
				applied[row[0]] = true
			}
		}
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(layout.Postgres)), "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	// Preserve installed journal entries when resolving the duplicate migration version.
	const oldCredit = "20261118050000_customer_credit_lifecycle.sql"
	const newCredit = "20261118050001_customer_credit_lifecycle.sql"
	if applied[oldCredit] && !applied[newCredit] {
		if _, err := query(ctx, addr, "boombignose", "boombignose", "update "+table+" set filename = '"+newCredit+"' where filename = '"+oldCredit+"'"); err != nil {
			return err
		}
		applied[newCredit] = true
	}
	for _, name := range names {
		if applied[name] {
			continue
		}
		if strings.Contains(name, "/") || strings.Contains(name, "\\") || name == ".." {
			return errors.New("refusing migration name")
		}
		body, err := readBundleFile(dir, name)
		if err != nil {
			return err
		}
		if _, err := query(ctx, addr, "boombignose", "boombignose", strings.ReplaceAll(string(body), "\r\n", "\n")); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		quoted, err := quoteLiteral(name)
		if err != nil {
			return err
		}
		insert := "insert into " + table + " (filename) values (" + quoted + ")"
		if _, err := query(ctx, addr, "boombignose", "boombignose", insert); err != nil {
			return err
		}
	}
	check, err := query(ctx, addr, "boombignose", "boombignose", "select to_regclass('public.organizations')")
	if err != nil {
		return err
	}
	if len(check) == 0 || check[0][0] == "" {
		return errors.New("public.organizations was not created")
	}
	return nil
}

// StopPostgres asks the cluster in dataDir to shut down.
func StopPostgres(layout Layout, dataDir string) error {
	return stopPostgres(layout, dataDir, queryPostgres)
}

func stopPostgres(layout Layout, dataDir string, query sqlQuery) error {
	if layout.Postgres == "" || dataDir == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dataDir, "PG_VERSION")); err != nil {
		return nil
	}
	unlock, err := lockPostgresStop(dataDir)
	if err != nil {
		return err
	}
	defer unlock()
	if !ourCluster(dataDir, pgPort()) {
		return nil // A stale PID file is not permission to stop another service.
	}
	credentials, err := loadDBCredentials(dataDir, false)
	if err != nil {
		return errors.New("refusing to stop PostgreSQL without private ownership credentials")
	}
	rememberCredentials(pgAddr(), credentials)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := query(ctx, pgAddr(), "boombignose", "postgres", "show data_directory")
	if err != nil || len(rows) != 1 || len(rows[0]) != 1 || filepath.Clean(rows[0][0]) != filepath.Clean(dataDir) {
		return errors.New("refusing to stop PostgreSQL: authenticated cluster ownership could not be established")
	}
	pgCtl := filepath.Join(filepath.Dir(layout.Postgres), exeName("pg_ctl"))
	stopArgs := []string{"-D", dataDir, "-m", "fast", "stop"}
	if err := allowedPostgresCommand(pgCtl, stopArgs); err != nil {
		return err
	}
	// #nosec G204 -- allowedPostgresCommand accepts only this pg_ctl stop shape
	cmd := exec.Command(pgCtl, stopArgs...)
	cmd.Env = postgresEnv(layout)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// pid helpers keep the ERP process stoppable without scanning the machine.
func writePID(dataDir string, pid int) error {
	return writeProcessRecord(dataDir, "erp.pid", pid)
}

func writeDataFile(dir, name string, body []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := hardenCreated(filepath.Join(dir, name)); err != nil {
		return err
	}
	_, err = file.Write(body)
	return err
}

func readBundleFile(root, name string) ([]byte, error) {
	fsRoot, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer fsRoot.Close()
	f, err := fsRoot.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 8<<20))
}

func stopPID(dataDir string) {
	stopOnePID(dataDir, "erp.pid")
}

var running struct {
	sync.Mutex
	layout    Layout
	data      string
	models    *modelRuntimes
	lifecycle *stackLifecycle
	stopped   bool
}

var modelRuntimeMu sync.Mutex

// erpPIDDir is the data directory whose erp.pid the bundled Node should write.
// recordERP limits that write to the ERP process, not a model server.
var (
	erpPIDDir string
	recordERP bool
)

// StartStack starts portable Postgres when the binary is present, applies
// migrations, then starts the bundled ERP server and its loopback scheduler
// for the /api/cron routes (OBSERP_CRON_SCHEDULER=0 leaves it off).
func StartStack(ctx context.Context, layout Layout, dataDir, rawURL string, parent []string, run Runner) (err error) {
	return startBundledStack(ctx, layout, dataDir, rawURL, parent, run, false)
}

// StartInstalled starts the selected profile and returns its ready browser origin.
func StartInstalled(ctx context.Context, layout Layout, dataDir string) (string, error) {
	if err := startBundledStack(ctx, layout, dataDir, "", os.Environ(), nil, layout.Node == "" && layout.Obserpd != ""); err != nil {
		return "", err
	}
	return localERPOrigin(), nil
}

func startBundledStack(ctx context.Context, layout Layout, dataDir, rawURL string, parent []string, run Runner, slim bool) (err error) {
	var pathErr error
	dataDir, pathErr = canonicalPath(dataDir)
	if pathErr != nil {
		return pathErr
	}
	layout.Root, pathErr = canonicalPath(layout.Root)
	if pathErr != nil {
		return pathErr
	}
	profile, err := readPersistedRuntime(dataDir)
	if err != nil {
		return err
	}
	if err := applyLocalModelPolicy(profile); err != nil {
		return err
	}
	ctx, life, err := beginStack(ctx, dataDir)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			life.close()
		}
		life.finishStartup()
		if err != nil {
			running.Lock()
			if running.lifecycle == life {
				running.lifecycle = nil
			}
			running.Unlock()
		}
	}()
	installed := rawURL == ""
	if installed {
		rawURL, err = installedOrigin(dataDir, profile, "3100")
		if err != nil {
			return err
		}
	}
	cfg, err := ValidateConfig(rawURL)
	if err != nil {
		return err
	}
	if err := preflightPorts(cfg, dataDir, slim); err != nil {
		return err
	}
	running.Lock()
	life.origin = cfg.ERPOrigin
	running.layout = layout
	running.data = dataDir
	erpPIDDir = dataDir
	recordERP = true
	running.Unlock()
	defer func() {
		running.Lock()
		recordERP = false
		running.Unlock()
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := EnsurePostgres(ctx, layout, dataDir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if slim {
		err = ensureSlimDatabase(ctx, layout, dataDir)
	} else {
		err = EnsureAuth(ctx, layout, dataDir)
	}
	if err != nil {
		return err
	}
	syncOperatorAllowlist(dataDir)
	filesRoot := filepath.Join(dataDir, "attachments")
	if err := privateDirectory(filesRoot); err != nil {
		return err
	}
	nativeEnv := append([]string{}, parent...)
	nativeEnv = append(nativeEnv, "OBSERP_NATIVE=1", "OBSERP_FILES_ROOT="+filesRoot,
		"OBSERP_DATA="+dataDir, "OBSERP_BUNDLE="+layout.Root)
	modelRuntimeMu.Lock()
	running.Lock()
	needsModels := running.models == nil && CheckLocalModels() == nil
	running.Unlock()
	if needsModels {
		var models *modelRuntimes
		models, err = startModelRuntimes(layout)
		running.Lock()
		running.models = models
		running.Unlock()
		if models != nil {
			err = life.add(func() {
				models.Close()
				running.Lock()
				if running.models == models {
					running.models = nil
				}
				running.Unlock()
			})
		}
	}
	modelRuntimeMu.Unlock()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	erpEnv := withLocalKeys(nativeEnv, dataDir)
	var cronSecret string
	if !slim {
		cronSecret, err = ensureCronSecret(dataDir)
		if err != nil {
			return err
		}
		erpEnv = withCronSecret(erpEnv, cronSecret)
	}
	if err := EnsureERP(ctx, layout, rawURL, erpEnv, run); err != nil {
		return err
	}
	if installed && runtime.GOOS == "darwin" && !OwnsERPListener(ctx, dataDir, rawURL) {
		return errors.New("ยืนยันเจ้าของพอร์ต ERP ของโปรไฟล์นี้ไม่ได้ ให้ตรวจสอบพอร์ตแล้วเปิดแอปอีกครั้ง")
	}
	if !slim && cronSchedulerEnabled(parent) {
		return startCronScheduler(life, rawURL, cronSecret)
	}
	return nil
}

func stopModelRuntimes() {
	modelRuntimeMu.Lock()
	defer modelRuntimeMu.Unlock()
	running.Lock()
	models := running.models
	running.models = nil
	running.Unlock()
	if models != nil {
		models.Close()
	}
}

// StopAt stops the recorded ERP pid and the portable cluster in dataDir.
func StopAt(layout Layout, dataDir string) error {
	stopModelRuntimes()
	if dataDir != "" {
		stopPID(dataDir)
		stopExtraPIDs(dataDir)
	}
	stopLocalAPI()
	return StopPostgres(layout, dataDir)
}

// StopRunning stops the stack started in this process.
func StopRunning() {
	running.Lock()
	running.stopped = true
	life := running.lifecycle
	running.Unlock()
	if life != nil {
		life.close()
		<-life.done
	}
}
