package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

func TestDFStartupFixtureIsolation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection string
		badTemp   bool
		noHome    bool
		refused   bool
	}{
		{name: "temporary ignores process override"},
		{name: "temporary works without HOME", noHome: true},
		{name: "named fixture stays named", selection: "environment"},
		{name: "programmatic configuration wins", selection: "config"},
		{name: "temporary allocation fails", badTemp: true, refused: true},
		{name: "named root is a terminal symlink", selection: "symlink", refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := dfStartupHome(t)
			foreign := filepath.Join(home, ".data-factory")
			seed := filepath.Join(foreign, "sessions", "codex", "foreign.jsonl")
			dfStartupFixtureWrite(t, seed, "{\"role\":\"user\",\"text\":\"foreign synthetic marker\"}\n", 0o600)
			t.Setenv("DATA_FACTORY_HOME", foreign)
			before := dfStartupFixtureRead(t, seed)
			oldInfo, err := os.Stat(seed)
			if err != nil {
				t.Fatal(err)
			}

			tmp := filepath.Join(home, "scratch")
			if tc.badTemp {
				dfStartupFixtureWrite(t, tmp, "not a directory", 0o600)
			} else if err := os.Mkdir(tmp, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TMPDIR", tmp)
			t.Setenv("TEMP", tmp)
			t.Setenv("TMP", tmp)
			cfg := daemonConfig{
				Env: &daemonEnv{}, MemoryFixture: true, MobileMode: true,
				SurfaceMode: "full", DataDir: filepath.Join(home, "daemon-state"),
				CookieMasterKey: testDaemonKey(23), JWTSecret: testDaemonKey(37),
			}
			if err := os.Mkdir(cfg.DataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.noHome {
				t.Setenv("HOME", "")
				t.Setenv("USERPROFILE", "")
			}
			named := filepath.Join(home, "named-store")
			switch tc.selection {
			case "environment":
				if err := os.Mkdir(named, 0o700); err != nil {
					t.Fatal(err)
				}
				cfg.Env.FixtureDataFactoryHome = named
			case "config":
				cfg.Env.FixtureDataFactoryHome = foreign
				cfg.DataFactoryDir = named
			case "symlink":
				if err := os.Symlink(foreign, named); err != nil {
					if runtime.GOOS == "windows" {
						t.Skipf("symlinks unavailable: %v", err)
					}
					t.Fatal(err)
				}
				cfg.Env.FixtureDataFactoryHome = named + string(os.PathSeparator)
			}

			rt, err := buildDaemon(t.Context(), cfg, "")
			if rt != nil {
				t.Cleanup(rt.Close)
			}
			if tc.refused {
				if err == nil || rt != nil || strings.Contains(err.Error(), home) {
					t.Errorf("expected redacted startup refusal without a runtime, err=%v runtime=%t", err, rt != nil)
				}
			} else {
				if err != nil || rt == nil || rt.dataFactory == nil {
					t.Fatalf("valid fixture startup failed: %v", err)
				}
				got := rt.dataFactory.Root
				if tc.selection == "" {
					rel, relErr := filepath.Rel(tmp, got)
					if relErr != nil || !filepath.IsLocal(rel) || rel == "." {
						t.Errorf("temporary store escaped the fixture temp directory: %q, %v", got, relErr)
					}
				} else if got != named {
					t.Errorf("named fixture chose %q, want %q", got, named)
				}
			}
			newInfo, err := os.Stat(seed)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(oldInfo, newInfo) || oldInfo.Mode() != newInfo.Mode() ||
				!oldInfo.ModTime().Equal(newInfo.ModTime()) || !bytes.Equal(before, dfStartupFixtureRead(t, seed)) {
				t.Error("foreign session or metadata changed")
			}
			for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
				if _, err := os.Lstat(filepath.Join(foreign, "graph_vector.db"+suffix)); !os.IsNotExist(err) {
					t.Errorf("recovery touched the foreign graph%s: %v", suffix, err)
				}
			}
		})
	}
}

func TestDFStartupAdvisorProbesSelectedStore(t *testing.T) {
	for _, tc := range []struct {
		name         string
		programmatic bool
		validForeign bool
	}{
		{name: "named fixture with missing process override"},
		{name: "named fixture with valid foreign process override", validForeign: true},
		{name: "programmatic root with missing process override", programmatic: true},
		{name: "programmatic root with valid foreign process override", programmatic: true, validForeign: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := dfStartupHome(t)
			named := filepath.Join(home, ".data-factory")
			if err := os.Mkdir(named, 0o700); err != nil {
				t.Fatal(err)
			}
			foreign := filepath.Join(home, "foreign")
			if tc.validForeign {
				marker := filepath.Join(foreign, "synthetic.txt")
				dfStartupFixtureWrite(t, marker, "foreign store witness\n", 0o600)
				t.Cleanup(dfStartupUnchanged(t, marker))
			}
			t.Setenv("DATA_FACTORY_HOME", foreign)
			t.Setenv("OBSERPD_FIXTURE_DATA_FACTORY_HOME", named)
			cfg := daemonConfig{
				Env:           &daemonEnv{FixtureDataFactoryHome: daemonEnvFromProcess().FixtureDataFactoryHome},
				MemoryFixture: true, MobileMode: true,
				CookieMasterKey: testDaemonKey(23), JWTSecret: testDaemonKey(37),
			}
			selected := named
			if tc.programmatic {
				selected = filepath.Join(home, "programmatic")
				cfg.DataFactoryDir = selected
			}
			rt, err := buildDaemon(t.Context(), cfg, "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(rt.Close)
			want, err := filepath.EvalSymlinks(selected)
			if err != nil {
				t.Fatal(err)
			}
			if got := rt.advisorDiskDirectory(); got != want {
				t.Errorf("Advisor disk probe path = %q, want selected root %q", got, want)
			}
		})
	}
}

func TestDFStartupAdvisorSkipsRefusedStore(t *testing.T) {
	home := dfStartupHome(t)
	foreign := filepath.Join(home, "foreign")
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATA_FACTORY_HOME", foreign)
	selected := filepath.Join(home, "selected")
	if err := os.Mkdir(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	rt := &daemonRuntime{dataFactory: datafactory.NewStore(selected)}
	if err := os.Rename(selected, filepath.Join(home, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := rt.advisorDiskDirectory(); got != "" {
		t.Errorf("refused selected root passed disk probe path %q", got)
	}
}

func TestDFStartupProductionSelection(t *testing.T) {
	home := dfStartupHome(t)
	legacy := filepath.Join(home, ".data-factory")
	trust := filepath.Join(legacy, "trusted_mlx_models.txt")
	dfStartupFixtureWrite(t, trust, "synthetic trust witness\n", 0o600)
	witness := dfStartupUnchanged(t, trust)
	cfg := daemonConfig{}
	dedicated := filepath.Join(home, ".local", "share", "obserp", "data-factory")
	selectRoot := func(want string) *datafactory.Store {
		t.Helper()
		root, temporary, err := daemonDataFactoryDir(cfg, "")
		if err != nil || root != want || temporary {
			t.Fatalf("selection = (%q, %t, %v), want %q", root, temporary, err, want)
		}
		return datafactory.NewStore(root)
	}
	store := selectRoot(dedicated)
	if _, err := os.Lstat(dedicated); !os.IsNotExist(err) {
		t.Fatalf("selection created the new store: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(legacy, "graph_vector.db")); !os.IsNotExist(err) {
		t.Fatalf("selection opened the partial legacy store: %v", err)
	}
	// A working graph and a workspace binding still give no implicit proof
	// that this installation owns the legacy root.
	legacyDB := dfStartupSeedRunningJob(t, legacy)
	unchangedDB := dfStartupUnchanged(t, legacyDB)
	_ = selectRoot(dedicated)
	const session = "startup-synthetic"
	const content = "ใบกำกับภาษี ตัวอย่างการเริ่มต้น"
	if _, err := store.Save("claude-ai", session, []datafactory.ParsedMessage{{Role: "user", Text: content}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = selectRoot(dedicated)
	defer store.Close()
	rows, err := store.ReadSession(datafactory.ViewAs(t.Context(), true), "claude-ai", session, 1)
	if err != nil || len(rows) != 1 || rows[0].Text != content {
		t.Fatalf("restart session = (%+v, %v)", rows, err)
	}

	unchangedDB()
	witness()
	t.Setenv("DATA_FACTORY_HOME", legacy)
	explicit := selectRoot(legacy)
	defer explicit.Close()
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{fixtureOrgID, true},
		{"dced0b02-47fc-436d-aca0-64d69e781a55", false},
	} {
		bound, err := explicit.BoundToWorkspace(t.Context(), tc.id)
		if err != nil || bound != tc.want {
			t.Fatalf("explicit workspace check = (%t, %v), want %t", bound, err, tc.want)
		}
	}
	witness()
}

func TestDFStartupSelectionRefusals(t *testing.T) {
	for _, name := range []string{"missing HOME", "relative override", "missing override", "terminal symlink", "redirected default", "unsearchable root", "active profile", "backup"} {
		t.Run(name, func(t *testing.T) {
			home := dfStartupHome(t)
			legacy := filepath.Join(home, ".data-factory")
			marker := filepath.Join(legacy, "sessions", "claude-ai", "foreign.jsonl")
			dfStartupFixtureWrite(t, marker, "foreign fixture\n", 0o600)
			unchanged := dfStartupUnchanged(t, marker)
			dataDir := ""
			var override string
			switch name {
			case "missing HOME":
				t.Setenv("HOME", "")
				t.Setenv("USERPROFILE", "")
			case "relative override":
				override = "relative-store"
			case "missing override":
				override = filepath.Join(home, "missing")
			case "terminal symlink":
				path := filepath.Join(home, "alias")
				if err := os.Symlink(legacy, path); err != nil {
					t.Fatal(err)
				}
				sep := string(os.PathSeparator)
				override = path + sep + "." + sep
			case "redirected default":
				path := filepath.Join(home, ".local", "share", "obserp")
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(legacy, path); err != nil {
					t.Fatal(err)
				}
			case "unsearchable root":
				override = filepath.Join(home, "unsearchable")
				if err := os.Mkdir(override, 0o600); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(override, 0o700) })
				if _, err := os.Stat(override + string(os.PathSeparator) + "."); !os.IsPermission(err) {
					t.Skipf("fixture does not deny directory search: %v", err)
				}
			case "active profile", "backup":
				dataDir = filepath.Join(home, "profile", "pg")
				override = filepath.Join(dataDir, "selected")
				if name == "backup" {
					override = filepath.Join(filepath.Dir(dataDir), "backups", "selected")
				}
				if err := os.MkdirAll(override, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("DATA_FACTORY_HOME", override)
			root, _, err := daemonDataFactoryDir(daemonConfig{}, dataDir)
			if root != "" || err == nil || strings.Contains(err.Error(), home) {
				t.Errorf("expected redacted refusal, got (%q, %v)", root, err)
			}
			unchanged()
			if _, err := os.Lstat(filepath.Join(legacy, "graph_vector.db")); !os.IsNotExist(err) {
				t.Errorf("refusal touched the foreign graph: %v", err)
			}
		})
	}
}

func TestDFStartupRecovery(t *testing.T) {
	home := dfStartupHome(t)
	legacy := filepath.Join(home, ".data-factory")
	graph := dfStartupSeedRunningJob(t, legacy)
	unchanged := dfStartupUnchanged(t, graph)
	t.Setenv("DATA_FACTORY_HOME", legacy)
	cfg := daemonConfig{Env: &daemonEnv{}, MemoryFixture: true, MobileMode: true,
		CookieMasterKey: testDaemonKey(23), JWTSecret: testDaemonKey(37)}
	selected := filepath.Join(home, "selected")
	dfStartupSeedRunningJob(t, selected)
	cfg.Env.FixtureDataFactoryHome = selected

	for _, name := range []string{"sessions", "graph_vector.db-wal"} {
		t.Run("guarded "+name, func(t *testing.T) {
			target := graph
			unchangedTarget := unchanged
			if name == "sessions" {
				target = filepath.Join(legacy, name)
				marker := filepath.Join(target, "claude-ai", "owner.jsonl")
				dfStartupFixtureWrite(t, marker, "foreign session\n", 0o600)
				unchangedTarget = dfStartupUnchanged(t, marker)
			}
			link := filepath.Join(selected, name)
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(link)
			unchangedSelected := dfStartupUnchanged(t, filepath.Join(selected, "graph_vector.db"))
			rt, err := buildDaemon(t.Context(), cfg, "")
			if rt != nil {
				rt.Close()
			}
			if err == nil || rt != nil || strings.Contains(err.Error(), home) {
				t.Errorf("expected redacted refusal before recovery, got runtime=%t error=%v", rt != nil, err)
			}
			unchangedSelected()
			unchangedTarget()
		})
	}
	rt, err := buildDaemon(t.Context(), cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	tasks, err := rt.dataFactory.ListLongTermTasks(datafactory.ViewAs(t.Context(), true), 5)
	if err != nil || len(tasks) != 1 || tasks[0].Status != "paused" {
		t.Fatalf("selected task was not recovered: %+v %v", tasks, err)
	}
	unchanged()
}

func dfStartupHome(t *testing.T) string {
	t.Helper()
	// The daemon answers physical paths; on macOS the temp folder is a link (/var to /private/var).
	home, err := filepath.EvalSymlinks(dfTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"DATA_FACTORY_HOME", "OBSERP_DATA", "OBSERP_PROD_DATA", "OBSERP_DEV_DATA"} {
		t.Setenv(key, "")
	}
	return home
}

func dfStartupSeedRunningJob(t *testing.T, root string) string {
	t.Helper()
	store := datafactory.NewStore(root)
	if err := store.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	path := store.GraphDBFile()
	db, err := sqlitedriver.Open("file:"+filepath.ToSlash(path), fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO gv_tasks (id, title, goal, status, created_at, updated_at)
		VALUES ('startup-task', 'Test task', 'Recover startup task', 'running', '2001-01-01T00:00:00Z', '2001-01-01T00:00:00Z')`)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("seed running task: %v, close: %v", err, closeErr)
	}
	return path
}

func dfStartupUnchanged(t *testing.T, path string) func() {
	t.Helper()
	before := dfStartupFixtureRead(t, path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(info, after) || info.Mode() != after.Mode() ||
			!info.ModTime().Equal(after.ModTime()) || !bytes.Equal(before, dfStartupFixtureRead(t, path)) {
			t.Errorf("fixture file changed: %s (%v)", filepath.Base(path), err)
		}
	}
}

func dfStartupFixtureWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func dfStartupFixtureRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
