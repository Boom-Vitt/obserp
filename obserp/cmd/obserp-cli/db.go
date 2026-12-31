package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/policy"
)

const dbUsage = "usage: obserp-cli db <up|down|status|migrate|env> [prod|dev|all] [--confirm-prod]"

var protectedDemoPorts = map[string]bool{
	"3210":  true,
	"54331": true,
	"54333": true,
	"54334": true,
	"54339": true,
}

type dbEnvProfile struct {
	Name        string
	DataDir     string
	PGPort      string
	ERPPort     string
	RequireTOTP bool
}

func resolveDBProfiles(selector string) ([]dbEnvProfile, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil, errors.New("unable to resolve home directory for database profile")
	}
	prod := dbEnvProfile{
		Name:        "prod",
		DataDir:     envDefault("OBSERP_PROD_DATA", filepath.Join(home, ".local", "share", "boombignose", "pg")),
		PGPort:      envDefault("OBSERP_PROD_PG_PORT", "54329"),
		ERPPort:     envDefault("OBSERP_PROD_ERP_PORT", "3100"),
		RequireTOTP: true,
	}
	dev := dbEnvProfile{
		Name:        "dev",
		DataDir:     envDefault("OBSERP_DEV_DATA", filepath.Join(home, ".local", "share", "boombignose-dev", "pg")),
		PGPort:      envDefault("OBSERP_DEV_PG_PORT", "54429"),
		ERPPort:     envDefault("OBSERP_DEV_ERP_PORT", "3200"),
		RequireTOTP: false,
	}
	if err := validateDBPair(prod, dev); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(selector)) {
	case "", "all":
		return []dbEnvProfile{prod, dev}, nil
	case "prod", "production":
		return []dbEnvProfile{prod}, nil
	case "dev", "development":
		return []dbEnvProfile{dev}, nil
	default:
		return nil, fmt.Errorf("%s", dbUsage)
	}
}

func envDefault(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}

func validateDBProfile(p dbEnvProfile) error {
	clean := filepath.Clean(p.DataDir)
	if !filepath.IsAbs(clean) || strings.Contains(p.DataDir, "..") {
		return fmt.Errorf("%s data directory must be an absolute clean path", p.Name)
	}
	lower := strings.ToLower(clean)
	if strings.Contains(lower, "boombignose-demo") {
		return errors.New("refusing to touch protected reviewer demo database directory")
	}
	portNum, err := strconv.Atoi(p.PGPort)
	if err != nil || portNum < 1024 || portNum > 65535 {
		return fmt.Errorf("invalid PostgreSQL port %q for %s", p.PGPort, p.Name)
	}
	if protectedDemoPorts[p.PGPort] || protectedDemoPorts[p.ERPPort] {
		return errors.New("refusing to use protected reviewer demo service port")
	}
	return nil
}

func validateDBPair(prod, dev dbEnvProfile) error {
	if err := validateDBProfile(prod); err != nil {
		return err
	}
	if err := validateDBProfile(dev); err != nil {
		return err
	}
	if filepath.Clean(prod.DataDir) == filepath.Clean(dev.DataDir) {
		return errors.New("prod and dev database directories must be distinct")
	}
	if prod.PGPort == dev.PGPort {
		return errors.New("prod and dev PostgreSQL ports must be distinct")
	}
	return nil
}

func runDB(args []string, out io.Writer) error {
	if err := policy.CheckEnv(os.Getenv); err != nil {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("%s", dbUsage)
	}
	action := strings.ToLower(strings.TrimSpace(args[0]))
	selector := ""
	confirmProd := false
	for _, arg := range args[1:] {
		if arg == "--confirm-prod" {
			confirmProd = true
			continue
		}
		if selector != "" {
			return fmt.Errorf("%s", dbUsage)
		}
		selector = arg
	}
	if action == "env" && (selector == "" || strings.EqualFold(selector, "all")) {
		return errors.New("usage: obserp-cli db env <prod|dev>")
	}
	if action == "down" && selector == "" {
		return errors.New("usage: obserp-cli db down <dev|prod --confirm-prod>")
	}
	profiles, err := resolveDBProfiles(selector)
	if err != nil {
		return err
	}
	switch action {
	case "status":
		for _, p := range profiles {
			line := inspectDBStatus(p)
			fmt.Fprintln(out, line)
		}
		return nil
	case "env":
		return writeDBEnv(profiles[0], out)
	case "up", "migrate":
		rtLayout, err := discoverRuntimeLayout()
		if err != nil {
			return err
		}
		stageLayout, cleanup, err := stagePostgresLayout()
		if err != nil {
			return err
		}
		defer cleanup()
		for _, p := range profiles {
			if err := ensureDBProfile(p, rtLayout, stageLayout); err != nil {
				return fmt.Errorf("%s: %w", p.Name, err)
			}
			fmt.Fprintln(out, inspectDBStatus(p))
		}
		return nil
	case "down":
		for _, p := range profiles {
			if p.Name == "prod" && !confirmProd {
				return errors.New("refusing to stop prod database without --confirm-prod")
			}
		}
		rtLayout, err := discoverRuntimeLayout()
		if err != nil {
			return err
		}
		for _, p := range profiles {
			if err := withPGPort(p.PGPort, func() error {
				return bundle.StopPostgres(rtLayout, p.DataDir)
			}); err != nil {
				return fmt.Errorf("%s: %w", p.Name, err)
			}
			fmt.Fprintln(out, inspectDBStatus(p))
		}
		return nil
	default:
		return fmt.Errorf("%s", dbUsage)
	}
}

func withPGPort(port string, fn func() error) error {
	prev, had := os.LookupEnv("OBSERP_PG_PORT")
	if err := os.Setenv("OBSERP_PG_PORT", port); err != nil {
		return err
	}
	defer func() {
		if had {
			_ = os.Setenv("OBSERP_PG_PORT", prev)
		} else {
			_ = os.Unsetenv("OBSERP_PG_PORT")
		}
	}()
	return fn()
}

func ensureDBProfile(p dbEnvProfile, rtLayout, stageLayout bundle.Layout) error {
	_, statErr := os.Stat(filepath.Join(p.DataDir, "PG_VERSION"))
	freshCluster := os.IsNotExist(statErr)
	if err := os.MkdirAll(filepath.Dir(p.DataDir), 0o700); err != nil {
		return err
	}
	return withPGPort(p.PGPort, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if err := bundle.EnsurePostgres(ctx, rtLayout, p.DataDir); err != nil {
			return err
		}
		if err := bundle.EnsureSlimDatabase(ctx, stageLayout, p.DataDir); err != nil {
			return err
		}
		if _, err := bundle.BackupPasswordFile(p.DataDir); err != nil {
			return err
		}
		// Dev disables mandatory TOTP for local iteration; fresh prod enforces TOTP while preserving live prod settings.
		if !p.RequireTOTP {
			return applyTOTPPolicy(ctx, p, false)
		}
		if freshCluster {
			return applyTOTPPolicy(ctx, p, true)
		}
		return nil
	})
}

func applyTOTPPolicy(ctx context.Context, p dbEnvProfile, required bool) error {
	conn, err := connectAdminLoopback(ctx, p)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var reg *string
	if err := conn.QueryRow(ctx, "select to_regclass('private.authentication_policy')::text").Scan(&reg); err != nil || reg == nil || *reg == "" {
		return err
	}
	_, err = conn.Exec(ctx, "update private.authentication_policy set totp_required = $1", required)
	return err
}

func connectAdminLoopback(ctx context.Context, p dbEnvProfile) (*pgx.Conn, error) {
	pwBytes, err := os.ReadFile(filepath.Join(p.DataDir+".secrets", "admin.password"))
	if err != nil {
		return nil, errors.New("admin database credential unavailable")
	}
	pw := strings.TrimSpace(string(pwBytes))
	if pw == "" {
		return nil, errors.New("admin database credential is empty")
	}
	dsn := (&url.URL{
		Scheme:   "postgres",
		User:     url.User("boombignose"),
		Host:     net.JoinHostPort("127.0.0.1", p.PGPort),
		Path:     "/boombignose",
		RawQuery: "sslmode=disable",
	}).String()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid local PostgreSQL configuration")
	}
	cfg.Password = pw
	cfg.ConnectTimeout = 3 * time.Second
	return pgx.ConnectConfig(ctx, cfg)
}

func inspectDBStatus(p dbEnvProfile) string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	conn, err := connectAdminLoopback(ctx, p)
	if err != nil {
		state := "uninitialized"
		if _, stErr := os.Stat(filepath.Join(p.DataDir, "PG_VERSION")); stErr == nil {
			state = "stopped"
		}
		return fmt.Sprintf("db env=%s state=%s addr=127.0.0.1:%s data=%s", p.Name, state, p.PGPort, p.DataDir)
	}
	defer conn.Close(ctx)

	var migCount int
	var latestMig string
	_ = conn.QueryRow(ctx, "select count(*), coalesce(max(filename), 'none') from public.erp_schema_migrations").Scan(&migCount, &latestMig)

	totp := "unknown"
	_ = conn.QueryRow(ctx, "select coalesce((select totp_required::text from private.authentication_policy limit 1), 'unknown')").Scan(&totp)

	var orgs, users int
	_ = conn.QueryRow(ctx, "select count(*) from public.organizations").Scan(&orgs)
	_ = conn.QueryRow(ctx, "select count(*) from auth.users").Scan(&users)

	return fmt.Sprintf(
		"db env=%s state=running addr=127.0.0.1:%s migrations=%d latest=%s totp_required=%s orgs=%d users=%d data=%s",
		p.Name, p.PGPort, migCount, latestMig, totp, orgs, users, p.DataDir,
	)
}

func writeDBEnv(p dbEnvProfile, out io.Writer) error {
	var pgpass string
	_ = withPGPort(p.PGPort, func() error {
		var err error
		pgpass, err = bundle.BackupPasswordFile(p.DataDir)
		return err
	})
	pgBin := discoverPostgresBinDir()
	fmt.Fprintf(out, "export OBSERP_DB_ENV=%s\n", shellQuote(p.Name))
	fmt.Fprintf(out, "export OBSERP_DATA=%s\n", shellQuote(p.DataDir))
	fmt.Fprintf(out, "export OBSERP_PG_PORT=%s\n", shellQuote(p.PGPort))
	fmt.Fprintf(out, "export OBSERP_ERP_URL=%s\n", shellQuote("http://127.0.0.1:"+p.ERPPort))
	if pgpass != "" {
		fmt.Fprintf(out, "export PGPASSFILE=%s\n", shellQuote(pgpass))
	}
	if pgBin != "" {
		fmt.Fprintf(out, "export OBSERP_PG_BIN=%s\n", shellQuote(pgBin))
	}
	return nil
}

func shellQuote(val string) string {
	return "'" + strings.ReplaceAll(val, "'", `'\''`) + "'"
}

func discoverPostgresRoot() (string, error) {
	exeName := "postgres"
	if runtime.GOOS == "windows" {
		exeName = "postgres.exe"
	}
	var candidates []string
	if envRoot := strings.TrimSpace(os.Getenv("OBSERP_BUNDLE")); envRoot != "" {
		candidates = append(candidates, filepath.Join(envRoot, "postgres"))
	}
	if repo := findCheckoutRoot(); repo != "" {
		candidates = append(candidates,
			filepath.Join(repo, "dist", "bundle", "postgres"),
			filepath.Join(repo, "dist", "slim-bundle", "postgres"),
		)
	}
	if root := bundleRoot(); root != "" {
		candidates = append(candidates, filepath.Join(root, "postgres"))
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/Applications/obserp.app/Contents/Resources/bundle/postgres")
	}
	for _, pgRoot := range candidates {
		if st, err := os.Stat(filepath.Join(pgRoot, "bin", exeName)); err == nil && !st.IsDir() {
			return pgRoot, nil
		}
	}
	return "", errors.New("portable PostgreSQL runtime not found; set OBSERP_BUNDLE or install /Applications/obserp.app")
}

func discoverPostgresBinDir() string {
	pgRoot, err := discoverPostgresRoot()
	if err != nil {
		return ""
	}
	return filepath.Join(pgRoot, "bin")
}

func discoverRuntimeLayout() (bundle.Layout, error) {
	pgRoot, err := discoverPostgresRoot()
	if err != nil {
		return bundle.Layout{}, err
	}
	exeName := "postgres"
	if runtime.GOOS == "windows" {
		exeName = "postgres.exe"
	}
	return bundle.Layout{
		Root:     filepath.Dir(pgRoot),
		Postgres: filepath.Join(pgRoot, "bin", exeName),
	}, nil
}

func findCheckoutRoot() string {
	if explicit := strings.TrimSpace(os.Getenv("OBSERP_REPO_ROOT")); explicit != "" {
		if st, err := os.Stat(filepath.Join(explicit, "db", "migrations")); err == nil && st.IsDir() {
			return explicit
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	dir := cwd
	for i := 0; i < 6; i++ {
		if st, err := os.Stat(filepath.Join(dir, "db", "migrations")); err == nil && st.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// stagePostgresLayout builds a private bundle layout combining portable Postgres
// binaries with the checkout's latest db/migrations/*.sql files (copied as
// regular files so os.OpenRoot confinement succeeds).
func stagePostgresLayout() (bundle.Layout, func(), error) {
	pgRoot, err := discoverPostgresRoot()
	if err != nil {
		return bundle.Layout{}, nil, err
	}
	stage, err := bundle.BackupStagingDir()
	if err != nil {
		return bundle.Layout{}, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(stage) }

	stagePG := filepath.Join(stage, "postgres")
	stageMig := filepath.Join(stagePG, "migrations")
	if err := os.MkdirAll(stageMig, 0o700); err != nil {
		cleanup()
		return bundle.Layout{}, nil, err
	}
	for _, sub := range []string{"bin", "lib", "share"} {
		src := filepath.Join(pgRoot, sub)
		if _, err := os.Stat(src); err == nil {
			if err := os.Symlink(src, filepath.Join(stagePG, sub)); err != nil {
				cleanup()
				return bundle.Layout{}, nil, err
			}
		}
	}
	preludeSrc := filepath.Join(pgRoot, "prelude-after-auth.sql")
	if repo := findCheckoutRoot(); repo != "" {
		cand := filepath.Join(repo, "packaging", "postgres", "prelude-after-auth.sql")
		if _, err := os.Stat(cand); err == nil {
			preludeSrc = cand
		}
	}
	if err := copyRegularFile(preludeSrc, filepath.Join(stagePG, "prelude-after-auth.sql")); err != nil {
		cleanup()
		return bundle.Layout{}, nil, fmt.Errorf("staging prelude-after-auth.sql: %w", err)
	}

	migSrc := filepath.Join(pgRoot, "migrations")
	if repo := findCheckoutRoot(); repo != "" {
		migSrc = filepath.Join(repo, "db", "migrations")
	}
	entries, err := os.ReadDir(migSrc)
	if err != nil {
		cleanup()
		return bundle.Layout{}, nil, fmt.Errorf("reading migrations %s: %w", migSrc, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		if err := copyRegularFile(filepath.Join(migSrc, entry.Name()), filepath.Join(stageMig, entry.Name())); err != nil {
			cleanup()
			return bundle.Layout{}, nil, err
		}
	}
	exeName := "postgres"
	if runtime.GOOS == "windows" {
		exeName = "postgres.exe"
	}
	return bundle.Layout{
		Root:     stage,
		Postgres: filepath.Join(stagePG, "bin", exeName),
	}, cleanup, nil
}

func copyRegularFile(src, dst string) error {
	body, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, body, 0o600)
}
