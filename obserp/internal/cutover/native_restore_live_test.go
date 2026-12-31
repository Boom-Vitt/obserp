package cutover

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

// A whole native ERP (every migration, real Auth and the fake seed) must
// survive the shipped encrypted CLI backup and restore, both into a fresh
// install of the same release and over the populated original install.
func TestNativeWholeERPBackupRestore(t *testing.T) {
	root := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if root == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE to a portable PostgreSQL/Auth/PostgREST bundle")
	}
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	obserpdPath := filepath.Join(root, "obserpd"+exe)
	authPath := filepath.Join(root, "auth", "auth"+exe)
	_, obserpdErr := os.Stat(obserpdPath)
	_, authErr := os.Stat(authPath)
	slim := authErr != nil && obserpdErr == nil
	layout := bundle.Layout{
		Postgres:  filepath.Join(root, "postgres", "bin", "postgres"+exe),
		Auth:      authPath,
		PostgREST: filepath.Join(root, "postgrest", "postgrest"+exe),
	}
	if slim {
		layout.Obserpd = obserpdPath
		layout.Auth = ""
		layout.PostgREST = ""
	}
	bin := filepath.Dir(layout.Postgres)
	for _, key := range []string{"OBSERP_PG_PORT", "OBSERP_AUTH_PORT", "OBSERP_LOCAL_AUTH_PORT", "OBSERP_REST_PORT", "OBSERP_API_PORT"} {
		t.Setenv(key, nativeFreePort(t))
	}
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_PG_BIN", "")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	install := func(t *testing.T, data string) string {
		t.Helper()
		if err := bundle.EnsurePostgres(ctx, layout, data); err != nil {
			t.Fatal(err)
		}
		if slim {
			if err := bundle.EnsureSlimDatabase(ctx, layout, data); err != nil {
				t.Fatal(err)
			}
		} else if err := bundle.EnsureAuth(ctx, layout, data); err != nil {
			t.Fatal(err)
		}
		passfile, err := bundle.BackupPasswordFile(data)
		if err != nil || passfile == "" {
			t.Fatalf("native passfile: %v", err)
		}
		if got := nativePsql(t, bin, passfile, "SHOW max_locks_per_transaction"); got != "512" {
			t.Fatalf("native PostgreSQL started with max_locks_per_transaction=%s", got)
		}
		return passfile
	}
	base := t.TempDir()
	source := filepath.Join(base, "source")
	target := filepath.Join(base, "target")
	for _, data := range []string{source, target} {
		// EnsurePostgres creates each data folder with private permissions.
		t.Cleanup(func() { _ = bundle.StopAt(layout, data) })
	}
	rawURL := "postgresql://boombignose@127.0.0.1:" + os.Getenv("OBSERP_PG_PORT") + "/boombignose"
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	passphrase := hex.EncodeToString(nonce)
	input := func(bool, bool) (string, error) { return passphrase, nil }

	passfile := install(t, source)
	seed, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	nativePsql(t, bin, passfile, string(seed))
	nativePsql(t, bin, passfile, `INSERT INTO private.hospital_doctor_fee_ledger
	  (org_id, period_month, physician_ref, income_category, wht_form, entry_kind,
	   fee_state, source_ref, cost_center, fee_satang, net_satang)
	SELECT org.id, month, 'synthetic-doctor', '40(6)', 'PND3', 'accrual',
	   'ACCRUED', 'restore-probe', 'synthetic', 27500, 27500
	FROM (SELECT id FROM public.organizations ORDER BY id LIMIT 1) org
	CROSS JOIN (VALUES (DATE '2028-12-01'), (DATE '2029-01-01')) periods(month);`)
	before := nativeFingerprint(t, bin, passfile)
	t.Logf("source: %s", before[:strings.LastIndexByte(before, ' ')])
	dir := filepath.Join(base, "backups")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := backup(ctx, []string{"export", "--url", rawURL, "--dir", dir}, &bytes.Buffer{}, bin, recoveryRunner(passfile), time.Now, input); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "boombignose-*.dump.age"))
	if len(matches) != 1 {
		t.Fatalf("dumps %v", matches)
	}
	restore := func(t *testing.T, passfile string) {
		t.Helper()
		run := func(ctx context.Context, cmd Command) ([]byte, error) {
			out, err := runTool(ctx, cmd, passfile)
			if err != nil {
				t.Logf("%s: %s", filepath.Base(cmd.Name), out)
			}
			return out, err
		}
		if err := backup(ctx, []string{"restore", "--url", rawURL, "--file", matches[0]}, &bytes.Buffer{}, bin, run, time.Now, input); err != nil {
			t.Fatalf("restore: %v", err)
		}
		if after := nativeFingerprint(t, bin, passfile); after != before {
			t.Fatalf("restored data differs from the backup source")
		}
		assertNoRecoveryRoles(t, bin, nativePort(), passfile)
	}

	t.Run("over the populated original install", func(t *testing.T) {
		nativePsql(t, bin, passfile, "UPDATE public.clients SET name = name || ' (changed after backup)'")
		restore(t, passfile)
	})
	t.Run("refused before changing an empty database", func(t *testing.T) {
		nativePsql(t, bin, passfile, "CREATE DATABASE empty_target")
		body, err := os.ReadFile(passfile)
		if err != nil {
			t.Fatal(err)
		}
		anyDB := filepath.Join(base, "any-db.pgpass")
		if err := os.WriteFile(anyDB, []byte(strings.Replace(string(body), ":boombignose:boombignose:", ":*:boombignose:", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		emptyURL := strings.TrimSuffix(rawURL, "boombignose") + "empty_target"
		err = backup(ctx, []string{"restore", "--url", emptyURL, "--file", matches[0]}, &bytes.Buffer{}, bin, recoveryRunner(anyDB), time.Now, input)
		if err == nil || !strings.Contains(err.Error(), "not an initialized obserp database") {
			t.Fatalf("empty database: %v", err)
		}
		assertNoRecoveryRoles(t, bin, nativePort(), passfile)
	})
	if err := bundle.StopAt(layout, source); err != nil {
		t.Fatal(err)
	}
	t.Run("into a fresh install of the same release", func(t *testing.T) {
		restore(t, install(t, target))
	})
}

func nativeFreePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	return port
}

func nativePort() int {
	port, _ := strconv.Atoi(os.Getenv("OBSERP_PG_PORT"))
	return port
}

func nativePsql(t *testing.T, bin, passfile, sql string) string {
	t.Helper()
	cmd := exec.Command(filepath.Join(bin, "psql"), "--no-password", "--no-psqlrc", "-h", "127.0.0.1", "-p", os.Getenv("OBSERP_PG_PORT"), "-U", "boombignose", "-d", "boombignose", "-v", "ON_ERROR_STOP=1", "-qAt", "-f", "-")
	cmd.Env = append(testToolEnv(bin, passfile, false), "DYLD_LIBRARY_PATH="+filepath.Join(filepath.Dir(bin), "lib"), "LD_LIBRARY_PATH="+filepath.Join(filepath.Dir(bin), "lib"))
	cmd.Stdin = strings.NewReader(sql)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("psql: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// nativeFingerprint is the table count, row count and SHA-256 over every
// table's sorted complete row JSON plus every relation's owner and ACL, in
// every non-system schema, and the hospital ledger key definitions and links.
// pg_dump omits an ACL equal to the owner default,
// which restores as the equivalent NULL, so compare effective ACLs.
func nativeFingerprint(t *testing.T, bin, passfile string) string {
	t.Helper()
	return nativePsql(t, bin, passfile, `CREATE TEMP TABLE fp(name text, n bigint, sum text);
DO $fp$ DECLARE r record; BEGIN
FOR r IN SELECT c.oid::regclass AS rel FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_temp%' AND n.nspname NOT LIKE 'pg_toast%' LOOP
  EXECUTE format('INSERT INTO fp SELECT %L, count(*), encode(sha256(convert_to(coalesce(string_agg(j, E''\n'' ORDER BY j), ''''), ''UTF8'')), ''hex'') FROM (SELECT to_jsonb(t)::text AS j FROM %s t) s', r.rel::text, r.rel);
END LOOP; END $fp$;
INSERT INTO fp SELECT 'acl ' || c.oid::regclass, 0, pg_get_userbyid(c.relowner) || coalesce(c.relacl, acldefault(CASE c.relkind WHEN 'S' THEN 's' ELSE 'r' END::"char", c.relowner))::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_t%';
INSERT INTO fp
SELECT 'key ' || c.conrelid::regclass || '.' || c.conname, 0,
  pg_get_constraintdef(c.oid) || coalesce(' inherits ' || parent.conrelid::regclass || '.' || parent.conname, '')
FROM pg_constraint c LEFT JOIN pg_constraint parent ON parent.oid = c.conparentid
WHERE c.contype IN ('p', 'u') AND c.conrelid IN
  (SELECT relid FROM pg_partition_tree('private.hospital_doctor_fee_ledger'));
SELECT count(*) FILTER (WHERE name NOT LIKE 'acl %' AND name NOT LIKE 'key %') || ' tables/' || sum(n) || ' rows ' || encode(sha256(convert_to(string_agg(name || ':' || n || ':' || sum, E'\n' ORDER BY name), 'UTF8')), 'hex') FROM fp;`)
}
