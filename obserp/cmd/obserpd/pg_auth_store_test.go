package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNormalizeAssuranceValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in      erpwire.Assurance
		want    string
		wantErr bool
	}{
		{in: "", want: "aal1"},
		{in: erpwire.AAL1, want: "aal1"},
		{in: erpwire.AAL2, want: "aal2"},
		{in: "aal3", want: "aal3"},
		{in: "aal99", wantErr: true},
		{in: "aal1'; drop table auth.sessions;--", wantErr: true},
	} {
		got, err := normalizeAssurance(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("normalizeAssurance(%q) succeeded, expected error", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("normalizeAssurance(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestPGAuthStoreEnumAndTextSessionParityOnPostgres(t *testing.T) {
	t.Parallel()
	pgBin := os.Getenv("OBSERP_PG_BIN")
	if pgBin == "" {
		t.Skip("set OBSERP_PG_BIN to test PGAuthStore against live PostgreSQL")
	}
	initdb := filepath.Join(pgBin, "initdb")
	pgCtl := filepath.Join(pgBin, "pg_ctl")
	if _, err := os.Stat(initdb); err != nil {
		t.Skipf("initdb unavailable under %s: %v", pgBin, err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	base := t.TempDir()
	dataDir := filepath.Join(base, "pg")
	pgRoot := filepath.Dir(pgBin)
	pgLib := filepath.Join(pgRoot, "lib")
	pgEnv := append(os.Environ(),
		"DYLD_LIBRARY_PATH="+pgLib,
		"DYLD_FALLBACK_LIBRARY_PATH="+pgLib,
		"LD_LIBRARY_PATH="+pgLib,
	)

	initCmd := exec.Command(initdb, "-D", dataDir, "-U", "boombignose", "--auth=trust", "--encoding=UTF8", "--no-locale")
	initCmd.Env = pgEnv
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("initdb failed: %v\n%s", err, out)
	}
	opts := fmt.Sprintf("-c listen_addresses=127.0.0.1 -c port=%d -c unix_socket_directories=", port)
	logFile := filepath.Join(base, "server.log")
	startCmd := exec.Command(pgCtl, "-D", dataDir, "-l", logFile, "-w", "-o", opts, "start")
	startCmd.Env = pgEnv
	if out, err := startCmd.CombinedOutput(); err != nil {
		logBytes, _ := os.ReadFile(logFile)
		t.Fatalf("pg_ctl start failed: %v\n%s\n%s", err, out, logBytes)
	}
	t.Cleanup(func() {
		stopCmd := exec.Command(pgCtl, "-D", dataDir, "-m", "fast", "stop")
		stopCmd.Env = pgEnv
		_ = stopCmd.Run()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connStr := fmt.Sprintf("postgres://boombignose@127.0.0.1:%d/postgres?sslmode=disable", port)
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	store, err := NewPGAuthStore(pool)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an existing GoTrue auth schema using enum types auth.aal_level / factor_type / factor_status,
	// then also verify a TEXT aal schema.
	if _, err := pool.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS auth;
		CREATE TYPE auth.aal_level AS ENUM ('aal1', 'aal2', 'aal3');
		CREATE TYPE auth.factor_type AS ENUM ('totp', 'webauthn', 'phone');
		CREATE TYPE auth.factor_status AS ENUM ('unverified', 'verified');
		CREATE TABLE auth.users (
			id uuid primary key,
			email varchar(255),
			encrypted_password varchar(255),
			raw_app_meta_data jsonb default '{}'::jsonb,
			banned_until timestamptz,
			deleted_at timestamptz
		);
		CREATE TABLE auth.sessions (
			id uuid primary key,
			user_id uuid not null references auth.users(id),
			aal auth.aal_level default 'aal1',
			not_after timestamptz,
			created_at timestamptz default now(),
			updated_at timestamptz default now()
		);
		CREATE TABLE auth.mfa_factors (
			id uuid primary key,
			user_id uuid not null references auth.users(id),
			factor_type auth.factor_type not null,
			status auth.factor_status not null,
			secret text,
			created_at timestamptz default now(),
			web_authn_credential jsonb
		);
		CREATE TABLE auth.refresh_tokens (
			instance_id uuid,
			id bigserial primary key,
			token varchar(255) unique,
			user_id varchar(255),
			revoked bool,
			created_at timestamptz,
			updated_at timestamptz,
			parent varchar(255),
			session_id uuid references auth.sessions(id) on delete cascade
		);
		CREATE TABLE auth.identities (
			id uuid primary key,
			user_id uuid not null references auth.users(id),
			provider text not null,
			identity_data jsonb not null default '{}'::jsonb
		);
	`); err != nil {
		t.Fatalf("create enum auth schema: %v", err)
	}

	uid := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id("test-pass-parity-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO auth.users (id, email, encrypted_password) VALUES ($1::uuid, $2, $3)`, uid, "owner@example.test", hash); err != nil {
		t.Fatal(err)
	}

	exp := time.Now().UTC().Add(1 * time.Hour).Truncate(time.Second)
	for _, label := range []string{"enum", "text"} {
		if label == "text" {
			if _, err := pool.Exec(ctx, `ALTER TABLE auth.sessions ALTER COLUMN aal DROP DEFAULT, ALTER COLUMN aal TYPE text USING aal::text`); err != nil {
				t.Fatal(err)
			}
		}
		sid := uuid.NewString()
		if err := store.CreateSession(ctx, nativeauth.SessionRecord{
			ID:       sid,
			UserID:   uid,
			AAL:      erpwire.AAL1,
			NotAfter: &exp,
		}); err != nil {
			t.Fatalf("%s CreateSession failed: %v", label, err)
		}
		got, err := store.GetSession(ctx, sid)
		if err != nil || got.AAL != erpwire.AAL1 {
			t.Fatalf("%s GetSession = (%+v, %v)", label, got, err)
		}
		if err := store.UpdateSessionAAL(ctx, sid, erpwire.AAL2); err != nil {
			t.Fatalf("%s UpdateSessionAAL failed: %v", label, err)
		}
		got, err = store.GetSession(ctx, sid)
		if err != nil || got.AAL != erpwire.AAL2 {
			t.Fatalf("%s GetSession after step-up = (%+v, %v)", label, got, err)
		}
		// Refresh-token chain: issue, rotate, reuse detection, unknown token, re-issue revokes the chain.
		if err := store.ReplaceRefreshToken(ctx, sid, uid, "h0"); err != nil {
			t.Fatalf("%s ReplaceRefreshToken failed: %v", label, err)
		}
		if err := store.RotateRefreshToken(ctx, sid, uid, "h0", "h1"); err != nil {
			t.Fatalf("%s RotateRefreshToken failed: %v", label, err)
		}
		if err := store.RotateRefreshToken(ctx, sid, uid, "h0", "h2"); !errors.Is(err, nativeauth.ErrRefreshTokenReused) {
			t.Fatalf("%s reused token err = %v, want ErrRefreshTokenReused", label, err)
		}
		if err := store.RotateRefreshToken(ctx, sid, uid, "nope", "h3"); !errors.Is(err, nativeauth.ErrRefreshTokenInvalid) {
			t.Fatalf("%s unknown token err = %v, want ErrRefreshTokenInvalid", label, err)
		}
		if err := store.ReplaceRefreshToken(ctx, sid, uid, "h4"); err != nil {
			t.Fatalf("%s re-issue failed: %v", label, err)
		}
		if err := store.RotateRefreshToken(ctx, sid, uid, "h1", "h5"); !errors.Is(err, nativeauth.ErrRefreshTokenReused) {
			t.Fatalf("%s pre-reissue token err = %v, want ErrRefreshTokenReused", label, err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM auth.refresh_tokens`); err != nil {
			t.Fatal(err)
		}
		if err := store.RevokeSession(ctx, sid, time.Now().UTC()); err != nil {
			t.Fatalf("%s RevokeSession failed: %v", label, err)
		}
	}

	t.Run("sessions without an expiry get the 24 hour bound", func(t *testing.T) {
		// GoTrue created these before the native cutover; nothing set their expiry.
		old, recent := uuid.NewString(), uuid.NewString()
		if _, err := pool.Exec(ctx, `INSERT INTO auth.sessions (id, user_id, created_at, updated_at) VALUES
			($1::uuid, $3::uuid, now() - interval '30 days', now() - interval '30 days'),
			($2::uuid, $3::uuid, now() - interval '1 hour', now() - interval '1 hour')`, old, recent, uid); err != nil {
			t.Fatal(err)
		}
		if got, err := store.GetSession(ctx, old); err != nil || got.NotAfter != nil {
			t.Fatalf("legacy session before the migration = (%+v, %v), want no expiry", got, err)
		}
		migration, err := os.ReadFile("../../../db/migrations/20261231090000_bound_sessions.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		for id, live := range map[string]bool{old: false, recent: true} {
			if got, err := store.GetSession(ctx, id); err != nil || got.NotAfter == nil || got.NotAfter.After(now) != live {
				t.Fatalf("session after the migration = (%+v, %v), want an expiry with live=%v", got, err, live)
			}
		}
	})

	t.Run("ended sessions lose their refresh tokens", func(t *testing.T) {
		live, expired := uuid.NewString(), uuid.NewString()
		past := time.Now().UTC().Add(-time.Minute)
		for id, end := range map[string]*time.Time{live: &exp, expired: &past} {
			if err := store.CreateSession(ctx, nativeauth.SessionRecord{ID: id, UserID: uid, NotAfter: end}); err != nil {
				t.Fatal(err)
			}
		}
		// The expired session's last token was issued before it ended; nothing has revoked it yet.
		if _, err := pool.Exec(ctx, `INSERT INTO auth.refresh_tokens (token, user_id, session_id, revoked, created_at, updated_at)
			VALUES ('expired-head', $1, $2::uuid, false, now(), now())`, uid, expired); err != nil {
			t.Fatal(err)
		}
		revoked := func(token string) bool {
			t.Helper()
			var r bool
			if err := pool.QueryRow(ctx, `SELECT revoked FROM auth.refresh_tokens WHERE token = $1`, token).Scan(&r); err != nil {
				t.Fatalf("token %s: %v", token, err)
			}
			return r
		}
		if err := store.ReplaceRefreshToken(ctx, live, uid, "live-head"); err != nil {
			t.Fatal(err)
		}
		if !revoked("expired-head") || revoked("live-head") {
			t.Fatalf("after a sign-in: expired session's token revoked=%v, live session's token revoked=%v; want true, false",
				revoked("expired-head"), revoked("live-head"))
		}
		if err := store.RevokeSession(ctx, live, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		if !revoked("live-head") {
			t.Fatal("sign-out left the session's refresh token unrevoked")
		}
	})
}
