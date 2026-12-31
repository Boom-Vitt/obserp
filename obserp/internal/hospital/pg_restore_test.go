package hospital

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Both databases live in startPG's temporary cluster and share its roles.
// This measures a logical restore of a synthetic book, not site recovery.
func TestPGStoreHISDumpRestore(t *testing.T) {
	t.Setenv("PGSERVICE", "")
	t.Setenv("PGPASSWORD", "")
	t.Setenv("PGPASSFILE", os.DevNull)
	ctx := t.Context()
	admin, openApp := startPG(t)
	app := openApp()
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	batch := Batch{
		HospitalID: "TEST", SendingApp: "HIS", MsgControlID: "MSG-1", BusinessDate: BusinessDate(now),
		Charges: []Charge{{TxnRef: "T-1", EncounterRef: "V-1", CostCenter: "OPD",
			Payers: []PayerAmount{{PayerSelfPay, 2345}, {PayerSSO, 10000}}}},
	}
	source, err := OpenPGStore(ctx, app, "org-test", false, now)
	if err != nil {
		t.Fatal(err)
	}
	posted, balances, err := source.Ingest(ctx, batch, now)
	if err != nil || posted.Status != StatusPosted || posted.PostedSatang != 12345 {
		t.Fatalf("initial charge = %+v, %v", posted, err)
	}

	bin := pgBinDir(t)
	lib := filepath.Join(bin, "..", "lib")
	port := strconv.Itoa(int(admin.Config().ConnConfig.Port))
	archive := filepath.Join(t.TempDir(), "his.dump")
	run := func(tool string, args ...string) {
		t.Helper()
		args = append([]string{"--host=127.0.0.1", "--port=" + port, "--username=postgres", "--no-password"}, args...)
		cmd := exec.CommandContext(ctx, filepath.Join(bin, tool), args...)
		cmd.Env = []string{"DYLD_LIBRARY_PATH=" + lib, "LD_LIBRARY_PATH=" + lib, "PGPASSFILE=" + os.DevNull}
		start := time.Now()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v\n%s", tool, err, out)
		}
		t.Logf("%s elapsed %s (local fixture)", tool, time.Since(start))
	}
	run("pg_dump", "--dbname=postgres", "--format=custom", "--file="+archive)
	if _, err := admin.Exec(ctx, "create database his_restore template template0"); err != nil {
		t.Fatal(err)
	}
	run("pg_restore", "--dbname=his_restore", "--exit-on-error", archive)

	cfg := app.Config()
	cfg.ConnConfig.Database = "his_restore"
	target, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	check := func(duplicates int) *PGStore {
		t.Helper()
		store, err := OpenPGStore(ctx, target, "org-test", false, now)
		if err != nil {
			t.Fatal(err)
		}
		ledger := store.book.Ledger
		report := ledger.TieOut(batch.HospitalID, batch.BusinessDate)
		want := []PayerTieOut{{PayerSelfPay, 2345, 2345, 0}, {PayerSSO, 10000, 10000, 0}}
		if !report.Tied || report.HISNetSatang != 12345 || report.ERPGLSatang != 12345 ||
			report.MessagesPosted != 1 || report.DuplicatesIgnored != duplicates ||
			report.MessagesRejected != 0 || !slices.Equal(report.ByPayer, want) {
			t.Fatalf("restored book, want %d duplicates: %+v", duplicates, report)
		}
		if got := ledger.TrialBalance(batch.HospitalID, ""); !slices.Equal(got, balances) {
			t.Fatalf("restored balances = %+v, want %+v", got, balances)
		}
		return store
	}
	replay, _, err := check(0).Ingest(ctx, batch, now)
	if err != nil || replay.Status != StatusDuplicate || replay.PostedSatang != 0 || replay.EntryRef != posted.EntryRef {
		t.Fatalf("restored replay = %+v, %v", replay, err)
	}
	check(1)
	// A replay against the source by mistake would also return StatusDuplicate.
	var rows int
	if err := admin.QueryRow(ctx, "select count(*) from public.hospital_his_events").Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("source should still contain only open and posted events, got %d rows: %v", rows, err)
	}
}
