package bundle

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupBeforeUpgradeCopiesAndVerifies(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "pg")
	if err := os.MkdirAll(filepath.Join(data, "base", "1"), 0o700); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(data, "PG_VERSION"), []byte("16\n"), 0o600))
	must(os.WriteFile(filepath.Join(data, "base", "1", "rel"), []byte("rows"), 0o600))
	must(os.Symlink("PG_VERSION", filepath.Join(data, "link")))
	got, err := BackupBeforeUpgrade(data, time.Date(2026, 11, 8, 9, 0, 0, 0, time.UTC))
	must(err)
	if want := filepath.Join(root, "backups", "before-upgrade-20261108-090000", "pg"); got != want {
		t.Fatalf("backup path %q, want %q", got, want)
	}
	body, err := os.ReadFile(filepath.Join(got, "base", "1", "rel"))
	must(err)
	if string(body) != "rows" {
		t.Fatalf("copied %q", body)
	}
	if _, err := BackupBeforeUpgrade(data, time.Date(2026, 11, 8, 9, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("a second backup into the same folder must be refused")
	}
	if !NeedsUpgrade(data) {
		t.Fatal("a cluster without the secure marker needs the upgrade")
	}
}

func TestBackupBeforeUpgradeRefusesLivePostmaster(t *testing.T) {
	data := filepath.Join(t.TempDir(), "pg")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "postmaster.pid"), []byte(itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupBeforeUpgrade(data, time.Now()); err == nil {
		t.Fatal("a running PostgreSQL must block the backup")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}
