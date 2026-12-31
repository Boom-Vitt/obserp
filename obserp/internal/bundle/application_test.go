package bundle

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestValidatePostgresPoolConfigChecksServiceDefaults(t *testing.T) {
	file := filepath.Join(t.TempDir(), "service.conf")
	if err := os.WriteFile(file, []byte("[fixture]\npool_health_check_period=-1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICE", "fixture")
	t.Setenv("PGSERVICEFILE", file)
	const local = "postgres://fixture:synthetic@127.0.0.1/postgres?sslmode=disable"
	config, err := pgxpool.ParseConfig(local)
	if err != nil {
		t.Fatal("fixture service defaults did not parse")
	}
	if err := ValidatePostgresPoolConfig(config); err == nil || err.Error() != "pool_health_check_period must be positive" {
		t.Fatal("invalid service duration passed pool validation")
	}
	config, err = pgxpool.ParseConfig(local + "&pool_health_check_period=1s")
	if err != nil {
		t.Fatal("fixture service override did not parse")
	}
	if err := ValidatePostgresPoolConfig(config); err != nil {
		t.Fatal(err)
	}
}

func applicationPoolConfig(t *testing.T) *pgxpool.Config {
	t.Helper()
	config, err := pgxpool.ParseConfig("postgres://boombignose_rest@127.0.0.1:1/boombignose?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	// The values OpenApplicationDatabase sets before it sizes the pool.
	config.ConnConfig.StatementCacheCapacity, config.ConnConfig.DescriptionCacheCapacity = 64, 64
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	profile, err := resolveDBProfile()
	if err != nil {
		t.Fatal(err)
	}
	profile.applyPool(config)
	return config
}

func TestApplicationPoolFollowsTheProfile(t *testing.T) {
	dbProfileEnv(t)
	desktop := applicationPoolConfig(t)
	if desktop.MaxConns != 4 || desktop.MinConns != 0 || desktop.MaxConnIdleTime != 2*time.Minute || desktop.MaxConnLifetime != 30*time.Minute {
		t.Fatalf("desktop pool = %d/%d idle %s lifetime %s", desktop.MaxConns, desktop.MinConns, desktop.MaxConnIdleTime, desktop.MaxConnLifetime)
	}
	if desktop.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement || desktop.ConnConfig.StatementCacheCapacity != 64 {
		t.Fatal("desktop pool must keep the prepared statement cache")
	}

	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server")
	server := applicationPoolConfig(t)
	if server.MaxConns != 50 || server.MinConns != 10 || server.MaxConnIdleTime != 2*time.Minute || server.MaxConnLifetime != 30*time.Minute {
		t.Fatalf("server pool = %d/%d idle %s lifetime %s", server.MaxConns, server.MinConns, server.MaxConnIdleTime, server.MaxConnLifetime)
	}
	if server.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement || server.ConnConfig.StatementCacheCapacity != 64 {
		t.Fatal("server pool must keep the prepared statement cache unless the simple protocol is requested")
	}

	dbProfileEnv(t, "OBSERP_DB_PROFILE", "server", "OBSERP_DB_MAX_CONNS", "120", "OBSERP_DB_MIN_CONNS", "20", "OBSERP_DB_SIMPLE_PROTOCOL", "1")
	pooled := applicationPoolConfig(t)
	if pooled.MaxConns != 120 || pooled.MinConns != 20 {
		t.Fatalf("overridden pool = %d/%d", pooled.MaxConns, pooled.MinConns)
	}
	if pooled.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol || pooled.ConnConfig.StatementCacheCapacity != 0 || pooled.ConnConfig.DescriptionCacheCapacity != 0 {
		t.Fatal("the simple protocol must not prepare or cache statements")
	}
}
