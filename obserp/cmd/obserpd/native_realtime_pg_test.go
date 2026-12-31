//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
)

func TestNativeRealtimePostgres(t *testing.T) {
	bin := os.Getenv("NATIVE_ONPREM_PG_BIN")
	if bin == "" {
		t.Skip("set NATIVE_ONPREM_PG_BIN to run against a fresh private PostgreSQL cluster")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	fixture, admin := startRealtimeTestPostgres(t, ctx, bin)
	if _, err := admin.Exec(ctx, `CREATE ROLE fixture_query LOGIN NOINHERIT;
		CREATE ROLE fixture_auth LOGIN NOINHERIT;
		CREATE TABLE public.fixture_schema (id int PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	const name = "fixture-listener"
	env := &daemonEnv{
		DatabaseURL:       fixture("fixture_query", "fixture-query") + "&pool_max_conns=3&pool_health_check_period=5s",
		AuthDatabaseURL:   fixture("fixture_auth", "fixture-auth") + "&pool_health_check_period=7s",
		ListenDatabaseURL: fixture("fixture_query", name) + "&pool_max_conns=2&pool_health_check_period=0",
	}
	// A healthy query pool must not mask an invalid explicit authentication pool.
	badAuth := daemonConfig{Env: env, AuthDatabaseURL: fixture("fixture_auth", "fixture-auth") + "&password=fixture-secret&pool_health_check_period=-1s"}
	appPool, authPool, _, err := openPostgresPools(ctx, badAuth)
	if authPool != nil && authPool != appPool {
		authPool.Close()
	}
	if appPool != nil {
		appPool.Close()
	}
	if err == nil || err.Error() != "obserpd: pool_health_check_period must be positive" {
		t.Fatal("expected sanitized authentication pool configuration error")
	}

	const org = "11111111-1111-4111-8111-111111111111"
	const user = "22222222-2222-4222-8222-222222222222"
	now := time.Now()
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{
		UserID: user, ExpiresAt: now.Add(time.Hour), Assurance: erpwire.AAL1, FactorStateKnown: true,
	}, erpwire.Membership{UserID: user, OrgID: org, Role: erpwire.Owner}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	cfg := daemonConfig{
		Env: env, MobileMode: true, DataDir: t.TempDir(), DataFactoryDir: t.TempDir(),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
			rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
				if r.Header.Get("Authorization") != "Bearer fixture" {
					return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
				}
				return r.Context(), actor, nil
			}
		},
	}
	// The query and auth pools are usable. A failed explicit LISTEN target must
	// still fail startup and must not fall back to the query pool's database.
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	addr := server.Listener.Addr().String()
	bad := cfg
	bad.ListenDatabaseURL = strings.Replace(env.ListenDatabaseURL, "/postgres?", "/missing_fixture_db?", 1)
	if rt, err := buildDaemon(ctx, bad, addr); err == nil {
		rt.Close()
		t.Fatal("explicit listener failure fell back to another target")
	} else if !strings.Contains(err.Error(), "OBSERP_LISTEN_DATABASE_URL: kernel: PostgreSQL LISTEN initialization failed") {
		t.Fatalf("expected scrubbed listener initialization error, got %v", err)
	}

	rt, err := buildDaemon(ctx, cfg, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	var role string
	if err := rt.authPool.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil || role != "fixture_auth" || rt.appPool.Config().MaxConns != 3 {
		t.Fatalf("auth pool role %q, sizing or query failure %v", role, err)
	}
	if rt.appPool.Config().HealthCheckPeriod != 5*time.Second || rt.authPool.Config().HealthCheckPeriod != 7*time.Second {
		t.Fatal("query or authentication pool lost its positive health-check interval")
	}

	server.Config.Handler = rt.server
	server.Start()
	headers := http.Header{"Origin": {server.URL}, "Authorization": {"Bearer fixture"}, "Sec-Fetch-Site": {"same-origin"}}
	ws, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws", headers)
	if err != nil {
		if resp != nil {
			_ = resp.Body.Close()
		}
		t.Fatal(err)
	}
	defer ws.Close()
	if err := ws.SetReadDeadline(time.Now().Add(6 * time.Second)); err != nil {
		t.Fatal(err)
	}
	type readResult struct {
		event kernel.Event
		err   error
	}
	frames := make(chan readResult, 1)
	send := func(record string) pgx.Tx {
		t.Helper()
		tx, err := rt.appPool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		payload := fmt.Sprintf(`{"org_id":%q,"user_id":%q,"table":"notifications","op":"INSERT","id":%q}`, org, user, record)
		if _, err := tx.Exec(ctx, "SELECT pg_notify('obserp_ws_events', $1)", payload); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		return tx
	}
	readFrame := func() {
		var result readResult
		result.err = ws.ReadJSON(&result.event)
		frames <- result
	}
	expectFrame := func(record string) {
		t.Helper()
		select {
		case result := <-frames:
			if result.err != nil || result.event.Channel != "db.notifications" || result.event.RecordID != record || result.event.OrgID != org {
				t.Fatalf("WebSocket event %+v, %v", result.event, result.err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	listenerPID := func(previous int, stopping bool) int {
		t.Helper()
		for range 150 {
			var pid int
			err := admin.QueryRow(ctx, `SELECT pid FROM pg_stat_activity
				WHERE application_name = $1 AND query = 'LISTEN obserp_ws_events' AND state = 'idle'`, name).Scan(&pid)
			if stopping && errors.Is(err, pgx.ErrNoRows) || !stopping && err == nil && pid != previous {
				return pid
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("PostgreSQL listener did not reach the expected state")
		return 0
	}

	first := listenerPID(0, false)
	const uncommitted = "33333333-3333-4333-8333-333333333333"
	if err := send(uncommitted).Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	const committed = "44444444-4444-4444-8444-444444444444"
	tx := send(committed)
	defer tx.Rollback(context.Background())
	go readFrame()
	select {
	case frame := <-frames:
		t.Fatalf("unexpected WebSocket event before commit: %+v", frame)
	case <-time.After(60 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	expectFrame(committed)

	var terminated bool
	if err := admin.QueryRow(ctx, "SELECT pg_terminate_backend($1)", first).Scan(&terminated); err != nil || !terminated {
		t.Fatalf("terminate listener backend: %v", err)
	}
	listenerPID(first, false)
	const reconnected = "55555555-5555-4555-8555-555555555555"
	if err := send(reconnected).Commit(ctx); err != nil {
		t.Fatal(err)
	}
	go readFrame()
	expectFrame(reconnected)
	rt.cancelBG()
	listenerPID(0, true)
}

func startRealtimeTestPostgres(t *testing.T, ctx context.Context, bin string) (func(string, string) string, *pgx.Conn) {
	t.Helper()
	base := t.TempDir()
	data := filepath.Join(base, "postgres")
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "initdb"), "-D", data,
		"--auth-local=trust", "--auth-host=reject", "--username=fixture_admin", "--no-locale", "--encoding=UTF8", "--no-sync")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("initialize private PostgreSQL: %v\n%s", err, out)
	}
	// A private 0700 Unix socket directory avoids shared ports and credentials.
	socket, err := os.MkdirTemp("/tmp", "obpg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socket) })
	const port = "55509"
	logFile, err := os.Create(filepath.Join(base, "postgres.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	server := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-p", port,
		"-c", "listen_addresses=", "-c", "unix_socket_directories="+socket)
	server.Stdout, server.Stderr = logFile, logFile
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Signal(os.Interrupt)
		_ = server.Wait()
	})
	dsn := func(user, name string) string {
		return "postgres://" + user + "@/postgres?sslmode=disable&host=" + url.QueryEscape(socket) + "&port=" + port + "&application_name=" + name
	}
	for range 150 {
		admin, err := pgx.Connect(ctx, dsn("fixture_admin", "test-admin"))
		if err == nil {
			t.Cleanup(func() { _ = admin.Close(context.Background()) })
			return dsn, admin
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("private PostgreSQL did not start")
	return nil, nil
}
