package main

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestNativePoolRejectsInvalidHealthCheckPeriod(t *testing.T) {
	// This private directory contains no PostgreSQL socket, even on the old code path.
	dsn := "postgres://fixture:fixture-secret@/postgres?sslmode=disable&host=" + url.QueryEscape(t.TempDir())
	for _, tc := range []struct{ period, want string }{
		{"0", "obserpd: pool_health_check_period must be positive"},
		{"-1ns", "obserpd: pool_health_check_period must be positive"},
		{"fixture-secret", "obserpd: invalid local PostgreSQL connection URL"},
	} {
		pool, err := openLoopbackPool(t.Context(), dsn+"&pool_health_check_period="+tc.period)
		if pool != nil {
			pool.Close()
			t.Fatal("invalid duration opened a pool")
		}
		if err == nil || err.Error() != tc.want {
			t.Error("expected a redacted pool configuration error")
		}
	}
}

func TestNativeDatabaseTargets(t *testing.T) {
	const dsn = "postgres://fixture:fixture-secret@127.0.0.1:55501/postgres?sslmode=disable"
	for _, test := range []struct{ name, dsn, want string }{
		{"malformed", "postgres://fixture:fixture-secret@[%broken", "invalid local PostgreSQL"},
		{"remote", "postgres://fixture:fixture-secret@198.51.100.10/postgres", "non-loopback PostgreSQL host"},
		{"fallback", "postgres://fixture:fixture-secret@127.0.0.1:55501,198.51.100.10:55502/postgres", "non-loopback PostgreSQL host"},
		{"query overrides authority", dsn + "&host=198.51.100.10", "non-loopback PostgreSQL host"},
		{"unknown pool option", dsn + "&pool_fixture_unsupported=fixture-secret", "unsupported PostgreSQL pool option"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, parse := range []func() error{
				func() error { _, err := parseLoopbackPoolConfig(test.dsn); return err },
				func() error {
					_, err := parseListenDatabase(daemonConfig{Env: &daemonEnv{ListenDatabaseURL: dsn}, ListenDatabaseURL: test.dsn})
					return err
				},
			} {
				err := parse()
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatal("expected sanitized rejection", test.want)
				}
				if strings.Contains(err.Error(), "fixture-secret") {
					t.Fatal("database error disclosed credentials")
				}
			}
		})
	}

	app, err := parseLoopbackPoolConfig(dsn + "&pool_max_conns=2")
	if err != nil || app.MaxConns != 2 {
		t.Fatalf("application pool did not consume sizing option: %v", err)
	}
	listen, err := parseListenDatabase(daemonConfig{Env: &daemonEnv{ListenDatabaseURL: dsn + "&pool_max_conns=3"}})
	if err != nil || listen.Password != "fixture-secret" {
		t.Fatal("listener lost the private connection settings")
	}
	if _, leaked := listen.RuntimeParams["pool_max_conns"]; leaked {
		t.Fatal("pool setting reached PostgreSQL startup parameters")
	}
	if got, err := parseListenDatabase(daemonConfig{Env: &daemonEnv{DatabaseURL: dsn}}); got != nil || err != nil {
		t.Fatal("the application URL was treated as an explicit listener override")
	}
}

func TestNativeDatabaseRejectsRemoteResolution(t *testing.T) {
	config, err := parseLoopbackPoolConfig("postgres://fixture@localhost:55501/postgres?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.LookupFunc = func(context.Context, string) ([]string, error) {
		return []string{"127.0.0.1", "198.51.100.10"}, nil
	}
	if err := confinePostgresConnection(config.ConnConfig); err != nil {
		t.Fatal(err)
	}
	if addrs, err := config.ConnConfig.LookupFunc(context.Background(), "localhost"); len(addrs) != 0 || err == nil {
		t.Fatal("remote resolver result reached the PostgreSQL dialer")
	}
}
