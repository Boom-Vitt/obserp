package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

func TestDataFactoryCLIIsolation(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "obserp-cli")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	const workspace = "31daf87d-324c-4947-ae92-a315bff6e9cc"
	const otherWorkspace = "bd40c7a1-8c4b-4e85-b6a3-ae805a377144"
	bind := []string{"bind-workspace", workspace}
	const sentinel = "synthetic fixture ทดสอบ"
	writeSession := func(t *testing.T, root string) string {
		t.Helper()
		path := filepath.Join(root, "sessions", "codex", "fixture.jsonl")
		raw := []byte(`{"source":"codex","session":"fixture","role":"user","text":"` + sentinel + `"}` + "\n")
		makeCLIStoreFixture(t, path, raw)
		return path
	}

	t.Run("literal session homes", func(t *testing.T) {
		for _, names := range [][2]string{{"user?", "userA"}, {"worker*", "workerOne"}, {"a[1]", "a1"}, {"ร้าน", "ร้านอื่น"}} {
			t.Run(names[0], func(t *testing.T) {
				if runtime.GOOS == "windows" && strings.ContainsAny(names[0], "?*") {
					t.Skip("this name is not a valid Windows directory")
				}
				base := t.TempDir()
				home, neighbor := filepath.Join(base, names[0]), filepath.Join(base, names[1])
				dedicated := filepath.Join(".local", "share", "obserp", "data-factory")
				for _, fixture := range []struct{ root, session string }{
					{filepath.Join(home, dedicated), "local-only"},
					{filepath.Join(neighbor, dedicated), "neighbor-only"},
					{filepath.Join(home, ".data-factory"), "legacy-only"},
					{filepath.Join(neighbor, ".data-factory"), "neighbor-only"},
				} {
					raw := []byte(`{"source":"codex","session":"` + fixture.session + `","role":"user","text":"` + sentinel + " " + fixture.session + "\"}\n")
					makeCLIStoreFixture(t, filepath.Join(fixture.root, "sessions", "codex", fixture.session+".jsonl"), raw)
				}
				for _, mode := range []struct{ explicit, want string }{
					{"", "local-only"}, {filepath.Join(home, ".data-factory"), "legacy-only"},
				} {
					out, err := runDataFactoryFixture(t, binary, home, mode.explicit, "search", sentinel)
					if err != nil || strings.Count(out, sentinel) != 1 || !strings.Contains(out, mode.want) {
						t.Errorf("search wanted only %s: %q, %v", mode.want, out, err)
					}
					out, err = runDataFactoryFixture(t, binary, home, mode.explicit, "search", "neighbor-only")
					if err != nil || strings.TrimSpace(out) != "no matches" {
						t.Errorf("neighbor search: %q, %v", out, err)
					}
					out, err = runDataFactoryFixture(t, binary, home, mode.explicit, "status", "--json")
					var overview datafactory.Overview
					if err != nil || json.Unmarshal([]byte(out), &overview) != nil || overview.Sessions != 1 ||
						len(overview.Recent) != 1 || overview.Recent[0].Session != mode.want {
						t.Errorf("status wanted only %s: %q, %v", mode.want, out, err)
					}
				}
			})
		}
	})

	t.Run("explicit legacy in punctuated home", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "home!")
		legacy := filepath.Join(home, ".data-factory")
		writeSession(t, legacy)
		out, err := runDataFactoryFixture(t, binary, home, legacy, "search", sentinel)
		if err != nil || !strings.Contains(out, sentinel) {
			t.Fatalf("explicit legacy search = %q, %v", out, err)
		}
		if out, err := runDataFactoryFixture(t, binary, home, legacy, bind...); err != nil {
			t.Fatalf("bind explicit legacy: %v %s", err, out)
		}
		assertCLIStoreAbsent(t, filepath.Join(home, ".local"))
	})
	t.Run("Unicode-equivalent explicit legacy alias", func(t *testing.T) {
		parent := t.TempDir()
		home := filepath.Join(parent, "caf\u00e9")
		legacy := filepath.Join(home, ".data-factory")
		writeSession(t, legacy)
		alias := filepath.Join(parent, "cafe\u0301", ".data-factory")
		info, err := os.Stat(alias)
		if errors.Is(err, fs.ErrNotExist) {
			t.Skip("filesystem distinguishes the Unicode spellings")
		}
		original, originalErr := os.Stat(legacy)
		if err != nil || originalErr != nil || !os.SameFile(info, original) {
			t.Fatalf("invalid alias fixture: %v, %v", err, originalErr)
		}
		out, err := runDataFactoryFixture(t, binary, home, alias, "search", sentinel)
		if err == nil || !strings.Contains(out, "overlaps the legacy store") || strings.Contains(out, sentinel) {
			t.Fatalf("explicit alias should be refused: %q, %v", out, err)
		}
		out, err = runDataFactoryFixture(t, binary, home, legacy, "search", sentinel)
		if err != nil || !strings.Contains(out, sentinel) {
			t.Fatalf("direct legacy should remain readable: %q, %v", out, err)
		}
	})

	rootCases := []struct {
		name, rel          string
		explicit, external bool
	}{
		{"default", ".local/share/obserp/data-factory", false, false},
		{"explicit dedicated", ".local/share/obserp/data-factory", true, false},
		{"legacy", ".data-factory", true, true},
		{"custom", "custom-store", true, true},
	}
	for _, rootCase := range rootCases {
		t.Run(rootCase.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, leaf, alias string
				symlink           bool
				command           []string
			}{
				{"sessions symlink", "sessions", "", true, []string{"search", sentinel}},
				{"source symlink", "sessions/codex", "", true, []string{"search", sentinel}},
				{"source via APFS alias", "sessions/codex", "seßions", true, []string{"search", sentinel}},
				{"session symlink", "sessions/codex/fixture.jsonl", "", true, []string{"search", sentinel}},
				{"session hardlink", "sessions/codex/fixture.jsonl", "", false, []string{"search", sentinel}},
				{"SQLite symlink", "graph_vector.db", "", true, bind},
				{"SQLite hardlink", "graph_vector.db", "", false, bind},
				{"WAL symlink", "graph_vector.db-wal", "", true, []string{"task", "list"}},
				{"WAL hardlink", "graph_vector.db-wal", "", false, bind},
				{"SHM hardlink", "graph_vector.db-shm", "", false, []string{"search", sentinel}},
				{"rollback journal hardlink", "graph_vector.db-journal", "", false, bind},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if tc.symlink && runtime.GOOS == "windows" {
						t.Skip("symlink creation may require privileges")
					}
					home := t.TempDir()
					source := filepath.Join(home, "backups")
					target := filepath.Join(source, tc.leaf)
					witness := target
					if strings.HasPrefix(tc.leaf, "sessions") {
						witness = writeSession(t, source)
					} else {
						makeCLIStoreFixture(t, target, nil)
					}
					before, err := os.ReadFile(witness)
					if err != nil {
						t.Fatal(err)
					}
					root := filepath.Join(home, rootCase.rel)
					link := filepath.Join(root, tc.leaf)
					if tc.alias != "" {
						link = filepath.Join(root, tc.alias, "codex")
					}
					if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
						t.Fatal(err)
					}
					if tc.alias != "" {
						requireCLISameFile(t, filepath.Join(root, tc.alias), filepath.Join(root, "sessions"))
					}
					if tc.symlink {
						err = os.Symlink(target, link)
					} else {
						err = os.Link(target, link)
					}
					if err != nil {
						t.Fatal(err)
					}
					explicit := ""
					if rootCase.explicit {
						explicit = root
					}
					out, commandErr := runDataFactoryFixture(t, binary, home, explicit, tc.command...)
					if after, err := os.ReadFile(witness); err != nil || !bytes.Equal(before, after) {
						t.Errorf("CLI changed protected sentinel from %d to %d bytes: %v", len(before), len(after), err)
					}
					if commandErr == nil || !strings.Contains(out, "linked storage") ||
						strings.Contains(out, sentinel) || strings.Contains(out, home) {
						t.Fatalf("expected redacted linked-storage refusal: %q, %v", out, commandErr)
					}
				})
			}
		})
	}
	for _, tc := range []struct {
		name, actual, alias, leaf, want string
	}{
		{"backup ancestor", "backups", "backupſ", "store", "inside backup storage"},
		{"named backup ancestor", "daily-backups", "daily-backupſ", "store", "inside backup storage"},
		{"legacy parent", "store", "ſtore", ".data-factory", "overlaps the legacy store"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			actual := filepath.Join(parent, tc.actual, tc.leaf)
			alias := filepath.Join(parent, tc.alias, tc.leaf)
			if err := os.MkdirAll(actual, 0o700); err != nil {
				t.Fatal(err)
			}
			requireCLISameFile(t, actual, alias)
			home := parent
			if tc.leaf == ".data-factory" {
				home = filepath.Dir(actual)
			}
			out, err := runDataFactoryFixture(t, binary, home, alias, bind...)
			assertCLIStoreAbsent(t, filepath.Join(actual, "graph_vector.db"))
			if err == nil || !strings.Contains(out, tc.want) || strings.Contains(out, home) {
				t.Fatalf("expected redacted storage refusal: %q, %v", out, err)
			}
		})
	}
	for _, rootCase := range rootCases {
		t.Run(rootCase.name+" with local data and model assets", func(t *testing.T) {
			home := t.TempDir()
			root := filepath.Join(home, rootCase.rel)
			explicit := ""
			if rootCase.explicit {
				explicit = root
			}
			writeSession(t, root)
			cache := filepath.Join(home, "model-cache", "fixture")
			makeCLIStoreFixture(t, cache, []byte("synthetic model asset"))
			model := filepath.Join(root, "mlx-models", "org--fixture")
			if err := os.MkdirAll(model, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(cache, filepath.Join(model, "weights.safetensors")); err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" {
				venvBin := filepath.Join(root, "mlx-venv-fixture", "bin")
				if err := os.MkdirAll(venvBin, 0o700); err != nil {
					t.Fatal(err)
				}
				for _, link := range []string{filepath.Join(venvBin, "python"), filepath.Join(root, "mlx-venv")} {
					if err := os.Symlink(cache, link); err != nil {
						t.Fatal(err)
					}
				}
			}
			out, err := runDataFactoryFixture(t, binary, home, explicit, "search", sentinel)
			if err != nil || !strings.Contains(out, sentinel) {
				t.Fatalf("local session should be readable: %q, %v", out, err)
			}
			out, err = runDataFactoryFixture(t, binary, home, explicit, "status", "--json")
			var overview datafactory.Overview
			if jsonErr := json.Unmarshal([]byte(out), &overview); err != nil || jsonErr != nil ||
				overview.Sessions != 1 || len(overview.Recent) != 1 || overview.Recent[0].Snippet != sentinel {
				t.Fatalf("status lost the local session: %q, %v", out, err)
			}
			out, err = runDataFactoryFixture(t, binary, home, explicit, "task", "create", "--goal", sentinel, "--json")
			var task datafactory.LongTermTask
			if jsonErr := json.Unmarshal([]byte(out), &task); err != nil || jsonErr != nil || task.ID == "" {
				t.Fatalf("create synthetic task: %q, %v", out, err)
			}
			for _, args := range [][]string{{"task", "list", "--json"}, {"task", "show", task.ID, "--json"}} {
				out, err := runDataFactoryFixture(t, binary, home, explicit, args...)
				if err != nil || !strings.Contains(out, task.ID) || !strings.Contains(out, sentinel) {
					t.Fatalf("task read lost the local task: %q, %v", out, err)
				}
			}
		})
	}

	for _, tc := range []struct {
		name, leaf, target, also string
		symlink                  bool
		allow, allowExternal     bool
	}{
		{"MLX model weights", "mlx-models/fixture/weights.safetensors", "file", "", false, true, false},
		{"MLX venv link", "mlx-venv", "venv", "", true, true, false},
		{"versioned MLX venv executable", "mlx-venv-fixture/bin/python", "file", "", true, true, false},
		{"GGUF hardlink", "model.gguf", "file", "", false, false, true},
		{"GGUF shard hardlink", "fixture-00001-of-00002.GGUF", "file", "", false, false, true},
		{"GGUF symlink", "model.gguf", "file", "", true, false, false},
		{"other root hardlink", "model.gguf.txt", "file", "", false, false, false},
		{"GGUF in sessions", "sessions/codex/model.gguf", "file", "", false, false, false},
		{"GGUF in knowledge", "knowledge/model.gguf", "file", "", false, false, false},
		{"GGUF hardlink sharing the SQLite WAL", "model.gguf", "file", "graph_vector.db-wal", false, false, false},
		{"GGUF hardlink sharing trusted-model policy", "model.gguf", "file", "trusted_mlx_models.txt", false, false, false},
		{"venv directory symlink", ".venv", "venv", "", true, false, true},
		{"uppercase venv directory symlink", ".VENV", "venv", "", true, false, true},
		{"venv file symlink", ".venv", "file", "", true, false, false},
		{"venv dangling symlink", ".venv", "missing", "", true, false, false},
		{"venv file hardlink", ".venv", "file", "", false, false, false},
		{"other root directory symlink", "venv-copy", "venv", "", true, false, false},
		{"venv symlink inside roles", "roles/.venv", "venv", "", true, false, false},
		{"root venv with linked OCR", ".venv", "venv", "ocr", true, false, false},
	} {
		for _, rootCase := range rootCases {
			t.Run("asset-link/"+tc.name+"/"+rootCase.name, func(t *testing.T) {
				if tc.symlink && runtime.GOOS == "windows" {
					t.Skip("symlink creation may require privileges")
				}
				home := t.TempDir()
				root := filepath.Join(home, rootCase.rel)
				writeSession(t, root)
				target := filepath.Join(home, "asset-cache", tc.target)
				switch tc.target {
				case "file":
					makeCLIStoreFixture(t, target, []byte("synthetic asset"))
				case "venv":
					makeCLIStoreFixture(t, filepath.Join(target, "pyvenv.cfg"), nil)
				}
				linkAsset := func(leaf string) {
					link := filepath.Join(root, leaf)
					if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
						t.Fatal(err)
					}
					linkFile := os.Link
					if tc.symlink {
						linkFile = os.Symlink
					}
					if err := linkFile(target, link); err != nil {
						t.Fatal(err)
					}
				}
				linkAsset(tc.leaf)
				if tc.also != "" {
					linkAsset(tc.also)
				}
				explicit := ""
				if rootCase.explicit {
					explicit = root
				}
				wantAllowed := tc.allow || tc.allowExternal && rootCase.external
				check := func(t *testing.T, explicit string) {
					t.Helper()
					out, err := runDataFactoryFixture(t, binary, home, explicit, "search", sentinel)
					if wantAllowed {
						if err != nil || !strings.Contains(out, sentinel) {
							t.Errorf("CLI lost the local fixture: %q, %v", out, err)
						}
					} else if err == nil || !strings.Contains(out, "linked storage") ||
						strings.Contains(out, sentinel) || strings.Contains(out, home) {
						t.Errorf("CLI expected a redacted refusal: %q, %v", out, err)
					}
					if explicit == "" {
						return
					}
					parent := []string{"HOME=" + home, "USERPROFILE=" + home, "DATA_FACTORY_HOME=" + explicit}
					for _, layout := range []bundle.Layout{{Obserpd: "obserpd"}, {Node: "node", Server: "server.js"}} {
						cmd, err := bundle.ERPCommand(layout, "http://127.0.0.1:46100", parent)
						if wantAllowed {
							if err != nil || !slices.Contains(cmd.Env, "DATA_FACTORY_HOME="+explicit) {
								t.Errorf("launcher %+v did not forward allowed root: %v", layout, err)
							}
						} else if cmd.Env != nil || err == nil || !strings.Contains(err.Error(), "linked storage") ||
							strings.Contains(err.Error(), home) {
							t.Errorf("launcher %+v expected a redacted refusal: %v", layout, err)
						}
					}
				}
				check(t, explicit)
				if tc.allowExternal && rootCase.explicit && !rootCase.external {
					t.Run("APFS alias", func(t *testing.T) {
						alias := filepath.Join(home, ".local", "share", "obſerp", "data-factory")
						requireCLISameFile(t, root, alias)
						check(t, alias)
					})
				}
			})
		}
	}

	for _, key := range []string{"OBSERP_DATA", "OBSERP_PROD_DATA", "OBSERP_DEV_DATA"} {
		for _, tc := range []struct {
			name, path string
			refuse     bool
		}{
			{"cluster", "store/pg", true},
			{"cluster leaf alias", "store/pG", true},
			{"cluster ancestor alias", "ſtore", true},
			{"cluster descendant alias", "ſtore/pg/child", true},
			{"secrets alias", "ſtore/pg.secrets", true},
			{"backups alias", "ſtore/backupſ/child", true},
			{"cluster sibling", "store/storehouse", false},
			{"unrelated", "elsewhere", false},
		} {
			t.Run(key+"/"+tc.name, func(t *testing.T) {
				home := t.TempDir()
				pg := filepath.Join(home, "store", "pg")
				for _, dir := range []string{filepath.Join(pg, "child"), pg + ".secrets",
					filepath.Join(home, "store", "backups", "child"), filepath.Join(home, "store", "storehouse"), filepath.Join(home, "elsewhere")} {
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				root := filepath.Join(home, tc.path)
				actual := filepath.Join(home, strings.NewReplacer("ſ", "s", "pG", "pg").Replace(tc.path))
				if root != actual {
					requireCLISameFile(t, actual, root)
				}
				parent := []string{"HOME=" + home, "USERPROFILE=" + home, key + "=" + pg, "DATA_FACTORY_HOME=" + root}
				const overlap = "overlaps PostgreSQL or backup storage"
				for _, layout := range []bundle.Layout{{Obserpd: "obserpd"}, {Node: "node", Server: "server.js"}} {
					cmd, err := bundle.ERPCommand(layout, "http://127.0.0.1:46100", parent)
					if tc.refuse {
						if err == nil || !strings.Contains(err.Error(), overlap) || strings.Contains(err.Error(), home) || cmd.Env != nil {
							t.Errorf("launcher %+v expected a redacted refusal, got %v", layout, err)
						}
					} else if err != nil || !slices.Contains(cmd.Env, "DATA_FACTORY_HOME="+root) {
						t.Errorf("launcher %+v did not forward allowed root: %v", layout, err)
					}
					if key != "OBSERP_DATA" && slices.Contains(cmd.Env, key+"="+pg) {
						t.Errorf("launcher %+v forwarded a protection-only profile setting", layout)
					}
				}
				out, err := runDataFactoryFixtureWithEnv(t, binary, parent, bind...)
				if tc.refuse {
					assertCLIStoreAbsent(t, filepath.Join(actual, "graph_vector.db"))
					if err == nil || !strings.Contains(out, overlap) || strings.Contains(out, home) {
						t.Errorf("CLI expected redacted refusal: %q, %v", out, err)
					}
				} else if err != nil {
					t.Errorf("CLI did not permit unrelated binding: %q, %v", out, err)
				}
			})
		}
	}

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"search", []string{"search", sentinel}, "no matches"},
		{"status", []string{"status", "--json"}, ""},
		{"task list", []string{"task", "list", "--json"}, "[]"},
		{"task show", []string{"task", "show", "missing"}, `task "missing" not found`},
	} {
		t.Run("fresh "+tc.name, func(t *testing.T) {
			home := t.TempDir()
			root := filepath.Join(home, ".local", "share", "obserp", "data-factory")
			out, err := runDataFactoryFixture(t, binary, home, "", tc.args...)
			if (err != nil) != (tc.name == "task show") || !strings.Contains(out, tc.want) {
				t.Fatalf("unexpected output: %q, %v", out, err)
			}
			if tc.name == "status" {
				var overview datafactory.Overview
				if err := json.Unmarshal([]byte(out), &overview); err != nil || overview.StoreDir != root ||
					overview.Sessions != 0 || overview.Excluded == nil || len(overview.Excluded) != 0 ||
					len(overview.Recommendations) == 0 {
					t.Fatalf("unexpected fresh overview: %+v, %v", overview, err)
				}
			}
			assertCLIStoreAbsent(t, filepath.Join(home, ".local"))
		})
	}

	for _, bad := range []string{"/", "~/โครงการ"} {
		t.Run("bind rejects "+bad+" before saving", func(t *testing.T) {
			home := dfTempDir(t)
			project := filepath.Join(home, "โครงการ")
			if err := os.Mkdir(project, 0o700); err != nil {
				t.Fatal(err)
			}
			out, err := runDataFactoryFixture(t, binary, home, "", "bind-workspace", workspace,
				"--confirm-root", project, "--confirm-root", bad)
			if err == nil || !strings.Contains(out, "invalid workspace root") {
				t.Fatalf("invalid root should be refused: %q, %v", out, err)
			}
			if _, err := os.Lstat(filepath.Join(home, ".local")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("invalid confirmation created the store: %v", err)
			}
			out, err = runDataFactoryFixture(t, binary, home, "", "bind-workspace", otherWorkspace, "--confirm-root", project)
			if err != nil || !strings.Contains(out, "confirmed scan root:") || !strings.Contains(out, "โครงการ") {
				t.Fatalf("valid binding after refusal: %q, %v", out, err)
			}
			if out, err := runDataFactoryFixture(t, binary, home, "", bind...); err == nil || !strings.Contains(out, "already bound") {
				t.Fatalf("valid binding did not persist: %q, %v", out, err)
			}
		})
	}
}

func requireCLISameFile(t *testing.T, actual, alias string) {
	t.Helper()
	info, err := os.Stat(actual)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.Stat(alias)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("filesystem distinguishes the two spellings")
	}
	if err != nil || !os.SameFile(info, other) {
		t.Fatalf("expected the same file for both spellings: %v", err)
	}
}

func runDataFactoryFixture(t *testing.T, binary, home, explicit string, args ...string) (string, error) {
	t.Helper()
	env := []string{"HOME=" + home, "USERPROFILE=" + home, "DATA_FACTORY_HOME=" + explicit}
	return runDataFactoryFixtureWithEnv(t, binary, env, args...)
}

func runDataFactoryFixtureWithEnv(t *testing.T, binary string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binary, append([]string{"data-factory"}, args...)...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func makeCLIStoreFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertCLIStoreAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("CLI created store data at %s: %v", path, err)
	}
}

func TestDataFactoryCLIStoreSelection(t *testing.T) {
	const workspace = "31daf87d-324c-4947-ae92-a315bff6e9cc"
	const foreign = "bd40c7a1-8c4b-4e85-b6a3-ae805a377144"

	for _, explicit := range []bool{false, true} {
		name := "default with foreign legacy store"
		if explicit {
			name = "explicit legacy with dedicated store"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			legacy := filepath.Join(home, ".data-factory")
			dedicated := filepath.Join(home, ".local", "share", "obserp", "data-factory")
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("DATA_FACTORY_HOME", "")
			t.Setenv("DATA_FACTORY_NO_OPEN", "1")
			other, selected := legacy, dedicated
			if explicit {
				other, selected = dedicated, legacy
			}
			otherStore := datafactory.NewStore(other)
			if err := otherStore.BindWorkspace(t.Context(), foreign); err != nil {
				t.Fatal(err)
			}
			if err := otherStore.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(otherStore.GraphDBFile())
			if err != nil {
				t.Fatal(err)
			}
			var trustFile string
			const trust = "/synthetic/legacy-checkpoint\n"
			if explicit {
				legacyStore := datafactory.NewStore(legacy)
				if err := legacyStore.BindWorkspace(t.Context(), workspace); err != nil {
					t.Fatal(err)
				}
				if err := legacyStore.Close(); err != nil {
					t.Fatal(err)
				}
				trustFile = legacyStore.TrustedMLXModelsFile()
				if err := os.WriteFile(trustFile, []byte(trust), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("DATA_FACTORY_HOME", legacy)
			}
			if err := run([]string{"data-factory", "search", "synthetic"}); err != nil {
				t.Fatal(err)
			}
			if !explicit {
				if _, err := os.Lstat(selected); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("search created the default store: %v", err)
				}
			}
			if err := run([]string{"data-factory", "bind-workspace", workspace}); err != nil {
				t.Fatalf("binding the selected store: %v", err)
			}
			if err := run([]string{"data-factory", "bind-workspace", foreign}); err == nil {
				t.Fatal("selected store accepted a different workspace")
			}
			if explicit {
				if got, err := os.ReadFile(trustFile); err != nil || string(got) != trust {
					t.Fatal("recorded model trust changed")
				}
			}
			selectedStore := datafactory.NewStore(selected)
			defer selectedStore.Close()
			if _, err := os.Stat(selectedStore.GraphDBFile()); err != nil {
				t.Fatalf("CLI did not persist the selected store: %v", err)
			}
			if bound, err := selectedStore.BoundToWorkspace(t.Context(), workspace); err != nil || !bound {
				t.Fatalf("reloaded workspace binding = %t, %v", bound, err)
			}
			if after, err := os.ReadFile(otherStore.GraphDBFile()); err != nil || !bytes.Equal(after, before) {
				t.Fatal("unselected store changed")
			}
			entries, err := os.ReadDir(other)
			if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(otherStore.GraphDBFile()) {
				t.Fatalf("unselected store entries changed: %v, %v", entries, err)
			}
		})
	}
}

func TestDataFactoryCLIRefusesUnavailableRootWithoutFallback(t *testing.T) {
	for _, name := range []string{"missing HOME", "missing override", "encrypted export", "redirected missing default", "legacy child"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("DATA_FACTORY_HOME", "")
			legacy := filepath.Join(home, ".data-factory")
			child := filepath.Join(legacy, "private-fixture")
			if err := os.MkdirAll(child, 0o700); err != nil {
				t.Fatal(err)
			}
			dedicated := filepath.Join(home, ".local", "share", "obserp", "data-factory")
			switch name {
			case "missing HOME":
				t.Setenv("HOME", "")
				t.Setenv("USERPROFILE", "")
			case "missing override":
				t.Setenv("DATA_FACTORY_HOME", filepath.Join(home, "private-fixture"))
			case "encrypted export":
				backup := filepath.Join(home, "private-fixture.dump.age")
				if err := os.WriteFile(backup, []byte("synthetic encrypted archive"), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("DATA_FACTORY_HOME", backup)
			case "redirected missing default":
				if runtime.GOOS == "windows" {
					t.Skip("symlink creation may require privileges")
				}
				if err := os.Mkdir(filepath.Join(home, ".local"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(legacy, filepath.Join(home, ".local", "share")); err != nil {
					t.Fatal(err)
				}
			case "legacy child":
				t.Setenv("DATA_FACTORY_HOME", child)
			}
			err := run([]string{"data-factory", "bind-workspace", "31daf87d-324c-4947-ae92-a315bff6e9cc"})
			if err == nil || strings.Contains(err.Error(), "private-fixture") || strings.Contains(err.Error(), home) {
				t.Fatalf("expected a redacted refusal, got %v", err)
			}
			if _, err := os.Lstat(dedicated); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("refusal created the dedicated store: %v", err)
			}
			if entries, err := os.ReadDir(legacy); err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(child) {
				t.Fatalf("refusal changed the legacy fixture: %v, %v", entries, err)
			}
			if entries, err := os.ReadDir(child); err != nil || len(entries) != 0 {
				t.Fatalf("refusal changed the legacy fixture child: %v, %v", entries, err)
			}
		})
	}
}
