package bundle

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ApplicationSettings is server configuration, not a browser/model response.
// AnonKey is the public auth key; signing/admin/service-role secrets are absent.
type ApplicationSettings struct {
	AuthOrigin      string
	AnonKey         string
	ERPOrigin       string
	PublicOrigin    string
	OperatorUserIDs []string
}

func ReadApplicationSettings(dataDir string) (ApplicationSettings, error) {
	if err := privateDirectory(dataDir); err != nil {
		return ApplicationSettings{}, err
	}
	cfg, err := ValidateConfig(localERPOrigin())
	if err != nil {
		return ApplicationSettings{}, err
	}
	anon, err := privateRead(filepath.Join(dataDir, "anon.key"))
	if err != nil || len(strings.TrimSpace(string(anon))) == 0 {
		return ApplicationSettings{}, errors.New("native public authentication key is unavailable")
	}
	runtime, err := readPersistedRuntime(dataDir)
	if err != nil {
		return ApplicationSettings{}, err
	}
	return ApplicationSettings{
		AuthOrigin: "http://127.0.0.1:" + cfg.AuthPort,
		AnonKey:    strings.TrimSpace(string(anon)), ERPOrigin: cfg.ERPOrigin,
		PublicOrigin: cfg.PublicOrigin, OperatorUserIDs: runtime.OperatorUserIDs,
	}, nil
}

// ReadLocalJWTSecret returns the private HS256 signing secret from jwt.secret for
// server-only Go verification paths. It is never included in ApplicationSettings.
func ReadLocalJWTSecret(dataDir string) ([]byte, error) {
	if err := privateDirectory(dataDir); err != nil {
		return nil, err
	}
	body, err := privateRead(filepath.Join(dataDir, "jwt.secret"))
	if err != nil {
		return nil, errors.New("native signing secret is unavailable")
	}
	secret := strings.TrimSpace(string(body))
	if !jwtSecretShape(secret) {
		return nil, errors.New("native signing secret has invalid format")
	}
	return []byte(secret), nil
}

func applicationPGHost(dataDir string) string {
	if runtime.GOOS == "windows" {
		return pgAddr()
	}
	sockDir := pgSocketDir(dataDir)
	if sockDir == "" || privateDirectory(sockDir) != nil {
		return pgAddr()
	}
	if _, err := os.Stat(filepath.Join(sockDir, ".s.PGSQL."+pgPort())); err == nil {
		return sockDir
	}
	return pgAddr()
}

// applyPool sizes the application pool: four lazy connections on desktop, a
// warm pool for concurrent posting under the server profile.
func (p dbProfile) applyPool(config *pgxpool.Config) {
	config.MaxConns, config.MinConns = int32(p.poolMax), int32(p.poolMin)
	config.MaxConnIdleTime, config.MaxConnLifetime = 2*time.Minute, 30*time.Minute
	if p.simpleProtocol {
		// PgBouncer transaction pooling cannot keep server-side prepared statements.
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
		config.ConnConfig.StatementCacheCapacity, config.ConnConfig.DescriptionCacheCapacity = 0, 0
	}
}

// ValidatePostgresPoolConfig checks the health ticker before pgxpool starts it.
func ValidatePostgresPoolConfig(config *pgxpool.Config) error {
	if config.HealthCheckPeriod <= 0 {
		return errors.New("pool_health_check_period must be positive")
	}
	return nil
}

// OpenApplicationDatabase reuses the existing private REST login instead of
// giving the Go application's business queries the bootstrap superuser. Every
// application transaction must additionally SET LOCAL ROLE authenticated and
// bind live verified claims/current workspace. This pool itself grants no actor.
func OpenApplicationDatabase(ctx context.Context, dataDir string) (*pgxpool.Pool, error) {
	if err := privateDirectory(dataDir); err != nil {
		return nil, err
	}
	profile, err := applicationDBProfile(dataDir)
	if err != nil {
		return nil, err
	}
	credentials, err := loadDBCredentials(dataDir, false)
	if err != nil || credentials.rest == "" {
		return nil, errors.New("private application database credential is unavailable")
	}
	address := &url.URL{
		Scheme: "postgres", User: url.User("boombignose_rest"), Host: pgAddr(),
		Path: "/boombignose", RawQuery: "sslmode=disable",
	}
	config, err := pgxpool.ParseConfig(address.String())
	if err != nil {
		return nil, errors.New("invalid local application database configuration")
	}
	if err := ValidatePostgresPoolConfig(config); err != nil {
		return nil, err
	}
	if host := applicationPGHost(dataDir); strings.HasPrefix(host, "/") {
		portNum, err := portNumber(pgPort())
		if err != nil {
			return nil, err
		}
		config.ConnConfig.Host = host
		config.ConnConfig.Port = portNum
	}
	config.ConnConfig.Password = credentials.rest
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	config.ConnConfig.Fallbacks = nil
	config.ConnConfig.TLSConfig = nil
	config.ConnConfig.StatementCacheCapacity = 64
	config.ConnConfig.DescriptionCacheCapacity = 64
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	config.ConnConfig.RuntimeParams = map[string]string{
		"application_name": "nose-erp-go", "search_path": "public",
		"timezone": "UTC", "statement_timeout": "15000",
		"idle_in_transaction_session_timeout": "15000",
	}
	profile.applyPool(config)
	config.AfterConnect = func(ctx context.Context, connection *pgx.Conn) error {
		var role, database string
		var superuser, bypass, inherit bool
		err := connection.QueryRow(ctx, `select current_user, current_database(), rolsuper, rolbypassrls, rolinherit from pg_roles where rolname = current_user`).Scan(&role, &database, &superuser, &bypass, &inherit)
		if err != nil || role != "boombignose_rest" || database != "boombignose" || superuser || bypass || inherit {
			return errors.New("application database requires the private non-superuser NOINHERIT login")
		}
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("local application database pool could not be created")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("private local application database connection failed")
	}
	if profile.server {
		// A profile change needs a PostgreSQL restart. A server-sized pool on a
		// cluster still sized for the desktop would starve the other services.
		var live int
		if err := pool.QueryRow(ctx, `select current_setting('max_connections')::int`).Scan(&live); err != nil || live < profile.maxConnections {
			pool.Close()
			return nil, errors.New(serverProfileNotRunning)
		}
	}
	return pool, nil
}
