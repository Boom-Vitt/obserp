package cutover

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupExportRefusesARemoteDatabase(t *testing.T) {
	called := false
	run := func(ctx context.Context, cmd Command) ([]byte, error) {
		called = true
		return nil, nil
	}
	err := backup(context.Background(), []string{"export", "--unencrypted", "--url", "postgresql://boombignose:secret-value@db.example.com:5432/boombignose", "--dir", t.TempDir()}, &bytes.Buffer{}, "", run, time.Now, nil)
	if err == nil {
		t.Fatal("remote backup must fail")
	}
	if called {
		t.Fatal("remote backup started pg_dump")
	}
	if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "example.com") {
		t.Fatalf("error includes the URL: %s", err)
	}
}

func TestBackupRestoreStopsWhenTheChecksumDoesNotMatch(t *testing.T) {
	dir := t.TempDir()
	dumpPath := filepath.Join(dir, "boombignose-20261028T020000Z.dump")
	if err := os.WriteFile(dumpPath, []byte("PGDMP-test"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeChecksum(dumpPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dumpPath+".sha256", []byte(strings.Repeat("ab", 32)+"  "+filepath.Base(dumpPath)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	run := func(ctx context.Context, cmd Command) ([]byte, error) {
		called = true
		return nil, nil
	}
	err := backup(context.Background(), []string{"restore", "--url", "postgresql://boombignose@127.0.0.1:54329/boombignose", "--file", dumpPath}, &bytes.Buffer{}, t.TempDir(), run, time.Now, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum does not match") {
		t.Fatalf("checksum: %v", err)
	}
	if called {
		t.Fatal("restore started before the checksum matched")
	}
}

func TestEncryptedBackupAuthenticatesBeforeRestoreTools(t *testing.T) {
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	passphrase := hex.EncodeToString(nonce)
	input := func(bool, bool) (string, error) { return passphrase, nil }
	bin, dir := t.TempDir(), t.TempDir()
	stagingRoot := filepath.Join(t.TempDir(), "Temporary User's $Files & More")
	if err := os.Mkdir(stagingRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, stagingRoot)
	}
	for _, tool := range []string{"pg_dump", "pg_restore", "psql"} {
		if err := os.WriteFile(filepath.Join(bin, tool), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	plaintext := append([]byte("PGDMP public.synthetic_invoice_table "), bytes.Repeat([]byte("fake-data"), 10000)...)
	calls := 0
	run := func(_ context.Context, cmd Command) ([]byte, error) {
		calls++
		if err := allowExec(cmd); err != nil {
			t.Fatalf("unsafe command: %v", err)
		}
		if strings.Contains(strings.Join(cmd.Args, " "), passphrase) {
			t.Fatal("passphrase in argv")
		}
		if strings.TrimSuffix(filepath.Base(cmd.Name), ".exe") == "pg_dump" {
			file := strings.TrimPrefix(cmd.Args[len(cmd.Args)-1], "--file=")
			if filepath.Dir(file) == dir {
				t.Fatal("plaintext written to export destination")
			}
			return nil, os.WriteFile(file, plaintext, 0o600)
		}
		if len(cmd.Args) == 3 && cmd.Args[0] == "--list" && cmd.Args[1] == "--verbose" {
			body, err := os.ReadFile(cmd.Args[2])
			if err != nil || !bytes.Equal(body, plaintext) {
				t.Fatal("restore did not receive the original archive")
			}
			return []byte("1; 0 0 ACL public TABLE synthetic_invoice_table owner"), nil
		}
		return nil, nil
	}
	url := "postgresql://boombignose@127.0.0.1:55297/boombignose"
	var out bytes.Buffer
	if err := backup(context.Background(), []string{"export", "--url", url, "--dir", dir}, &out, bin, run, time.Now, input); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.dump.age"))
	if err != nil || len(files) != 1 {
		t.Fatalf("encrypted exports: %v %v", files, err)
	}
	file := files[0]
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(original, []byte("synthetic_invoice_table")) || strings.Contains(out.String(), passphrase) {
		t.Fatal("export exposed private input")
	}
	if err := backup(context.Background(), []string{"restore", "--url", url, "--file", file}, &out, bin, run, time.Now, input); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"wrong-passphrase", "late-tamper", "truncated", "appended"} {
		t.Run(kind, func(t *testing.T) {
			body := bytes.Clone(original)
			supplied := passphrase
			switch kind {
			case "wrong-passphrase":
				supplied += "x"
			case "late-tamper":
				body[len(body)-1] ^= 1
			case "truncated":
				body = body[:len(body)-1]
			case "appended":
				body = append(body, 1)
			}
			if err := os.WriteFile(file, body, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(file + ".sha256"); err != nil {
				t.Fatal(err)
			}
			if err := writeChecksum(file); err != nil {
				t.Fatal(err)
			}
			calls = 0
			read := func(bool, bool) (string, error) { return supplied, nil }
			err := backup(context.Background(), []string{"restore", "--url", url, "--file", file}, &bytes.Buffer{}, bin, run, time.Now, read)
			if err == nil || calls != 0 {
				t.Fatalf("invalid encrypted backup reached tools: err=%v calls=%d", err, calls)
			}
		})
	}
}

func TestWholeERPRestoreNeedsAnInitializedTargetAndEnoughLocks(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	for _, tool := range []string{"pg_restore", "psql"} {
		if err := os.WriteFile(filepath.Join(bin, tool), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "boombignose-20261117T000000Z.dump")
	if err := os.WriteFile(file, []byte("PGDMP synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeChecksum(file); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, tables, want string }{
		{"empty target", "public.unrelated\n", "not an initialized obserp database"},
		{"too few locks", "public.erp_schema_migrations\n", "max_locks_per_transaction=512"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			run := func(_ context.Context, cmd Command) ([]byte, error) {
				if err := allowExec(cmd); err != nil {
					t.Fatalf("unsafe command: %v", err)
				}
				last := cmd.Args[len(cmd.Args)-1]
				switch {
				case cmd.Args[0] == "--list":
					return []byte("1; 0 0 ACL public TABLE clients owner\n2; 1259 1 TABLE public erp_schema_migrations boombignose\n"), nil
				case last == "--command="+listTablesSQL:
					return []byte(tc.tables), nil
				case strings.TrimSuffix(filepath.Base(cmd.Name), ".exe") == "pg_restore":
					calls = append(calls, "restore")
					return []byte("ERROR:  out of shared memory\nHINT:  You might need to increase max_locks_per_transaction.\n"), errors.New("pg_restore failed")
				case strings.Contains(last, "DROP ROLE"):
					calls = append(calls, "cleanup")
				default:
					calls = append(calls, "role")
				}
				return nil, nil
			}
			err := backup(context.Background(), []string{"restore", "--url", "postgresql://boombignose@127.0.0.1:54329/boombignose", "--file", file}, &bytes.Buffer{}, bin, run, time.Now, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if tc.name == "empty target" && len(calls) != 0 {
				t.Fatalf("empty target was changed: %v", calls)
			}
			if tc.name == "too few locks" && strings.Join(calls, ",") != "role,restore,cleanup" {
				t.Fatalf("calls %v", calls)
			}
		})
	}
}
