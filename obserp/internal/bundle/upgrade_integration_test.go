package bundle

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt-in end-to-end check of the "Back up and upgrade the database" path on a real stopped pre-1.5.0 data directory with
// the real bundled PostgreSQL:
//
//	BBN_LEGACY_PG=<stopped legacy pg dir> BBN_BUNDLE=<.../obserp.app/Contents/Resources/bundle> go test ./internal/bundle -run LegacyUpgrade -v
//
// The data directory is copied first; nothing under BBN_LEGACY_PG is modified.
func TestLegacyUpgradeEndToEnd(t *testing.T) {
	legacy, root := os.Getenv("BBN_LEGACY_PG"), os.Getenv("BBN_BUNDLE")
	if legacy == "" || root == "" {
		t.Skip("set BBN_LEGACY_PG (a stopped pre-1.5.0 data directory) and BBN_BUNDLE to run this")
	}
	layout, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	nativeTestPorts(t)
	data := filepath.Join(t.TempDir(), "pg")
	if _, _, err := copyTree(legacy, data); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if !NeedsUpgrade(data) {
		t.Fatal("the legacy profile must need the upgrade")
	}
	backup, err := BackupBeforeUpgrade(data, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(backup, "PG_VERSION")); err != nil {
		t.Fatalf("backup is incomplete: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := SecureDatabase(ctx, layout, data); err != nil {
		t.Fatal(err)
	}
	if NeedsUpgrade(data) {
		t.Fatal("the cluster is still legacy after secure-db")
	}
	hba, err := os.ReadFile(filepath.Join(data, "pg_hba.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(hba), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && (fields[0] == "local" || fields[0] == "host") && fields[len(fields)-1] == "trust" {
			t.Fatalf("pg_hba still trusts a connection: %q", line)
		}
	}
	if err := SecureDatabase(ctx, layout, data); err != nil {
		t.Fatalf("secure-db must be idempotent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(data), "pg.secrets", "admin.password")); err != nil {
		t.Fatalf("credentials were not created: %v", err)
	}
	t.Cleanup(func() { stopLocalAPI(); stopExtraPIDs(data); _ = StopPostgres(layout, data) })
	if err := EnsurePostgres(ctx, layout, data); err != nil {
		t.Fatal(err)
	}
	if err := EnsureAuth(ctx, layout, data); err != nil {
		t.Fatal(err)
	}
	assertMigrationJournal(t, ctx, sourceMigrations(t))
	assertAgentSchema(t, ctx)
}
