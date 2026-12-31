package dfhome

import (
	"bytes"
	"database/sql"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/util/ioutil"
	"github.com/ncruces/go-sqlite3/vfs/readervfs"
)

const (
	profileWorkspace = "11111111-1111-4111-8111-111111111111"
	foreignWorkspace = "22222222-2222-4222-8222-222222222222"
)

// The expected workspace is supplied independently of the candidate, as it
// would be by an already verified profile or authenticated actor.
func TestLegacyBindingFromQuiescentSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name, binding string
		adopt         bool
	}{
		{name: "matching", binding: profileWorkspace, adopt: true},
		{name: "foreign", binding: foreignWorkspace},
		{name: "unbound"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			legacy := filepath.Join(home, ".data-factory")
			markDir(t, legacy)
			path := filepath.Join(legacy, "graph_vector.db")
			writer := bindingFixture(t, path, tc.binding)
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			for _, suffix := range []string{"-wal", "-shm", "-journal"} {
				if _, err := os.Lstat(path + suffix); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("quiescent fixture has unexpected %s, stat error %v", suffix, err)
				}
			}
			requireUnchanged(t, home)

			got, err := Resolve(Options{
				Home: home, CheckRoot: allowRoot,
				VerifyLegacy: func(candidate string) (bool, error) {
					if candidate != legacy {
						t.Fatalf("legacy verifier received %q; want %q", candidate, legacy)
					}
					return bindingInMainImage(t, path) == profileWorkspace, nil
				},
			})
			want := filepath.Join(home, ".local", "share", "obserp", "data-factory")
			if tc.adopt {
				want = legacy
			}
			if got != want || err != nil {
				t.Fatalf("Resolve = %q, %v; want %q", got, err, want)
			}
		})
	}
}

// A main-file snapshot may return the expected workspace while newer committed
// state in the WAL belongs to another workspace. It cannot verify a live store.
func TestLegacyMainImageMissesCommittedWAL(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".data-factory")
	markDir(t, dir)
	path := filepath.Join(dir, "graph_vector.db")
	writer := bindingFixture(t, path, profileWorkspace)
	var mode string
	if err := writer.QueryRowContext(t.Context(), "PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("setting WAL mode = %q, %v", mode, err)
	}
	bindingExec(t, writer, "PRAGMA wal_autocheckpoint=0")
	bindingExec(t, writer, "PRAGMA wal_checkpoint(TRUNCATE)")
	bindingExec(t, writer, "UPDATE df_workspace SET org_id = ? WHERE singleton = 1", foreignWorkspace)
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("fixture must contain committed WAL data, stat = %v, %v", info, err)
	}
	if got := queryBinding(t, writer); got != foreignWorkspace {
		t.Fatalf("current binding = %q; want foreign workspace", got)
	}
	requireUnchanged(t, home)
	if got := bindingInMainImage(t, path); got != profileWorkspace {
		t.Fatalf("main-only snapshot = %q; want stale matching workspace", got)
	}
	want := filepath.Join(home, ".local", "share", "obserp", "data-factory")
	if got, err := Resolve(Options{Home: home, CheckRoot: allowRoot}); err != nil || got != want {
		t.Fatalf("without a trusted legacy verifier, Resolve = %q, %v; want %q", got, err, want)
	}
}

func bindingFixture(t *testing.T, path, workspace string) *sql.DB {
	t.Helper()
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	db, err := driver.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	bindingExec(t, db, "CREATE TABLE df_workspace (singleton INTEGER PRIMARY KEY CHECK (singleton = 1), org_id TEXT NOT NULL)")
	if workspace != "" {
		bindingExec(t, db, "INSERT INTO df_workspace (singleton, org_id) VALUES (1, ?)", workspace)
	}
	return db
}

func bindingExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func bindingInMainImage(t *testing.T, path string) string {
	t.Helper()
	// Test-only snapshot. The positive cases know all writers have closed.
	dbImage, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const imageName = "synthetic-df.db"
	readervfs.Create(imageName, ioutil.NewSizeReaderAt(bytes.NewReader(dbImage)))
	defer readervfs.Delete(imageName)
	db, err := driver.Open("file:" + imageName + "?vfs=reader&mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bindingExec(t, db, "PRAGMA trusted_schema=OFF")
	bindingExec(t, db, "PRAGMA temp_store=MEMORY")
	return queryBinding(t, db)
}

func queryBinding(t *testing.T, db *sql.DB) string {
	t.Helper()
	var workspace string
	err := db.QueryRowContext(t.Context(), "SELECT org_id FROM main.df_workspace WHERE singleton = 1").Scan(&workspace)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return workspace
}
