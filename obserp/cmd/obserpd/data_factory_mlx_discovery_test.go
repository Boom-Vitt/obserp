package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

func TestDFStartupMLXDiscovery(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("MLX binary discovery applies on Apple silicon")
	}
	for _, name := range []string{"override", "dedicated", "explicit legacy", "explicit demo layout", "invalid explicit", "foreign default", "named fixture", "internal override", "replaced root"} {
		t.Run(name, func(t *testing.T) {
			home := dfStartupHome(t)
			t.Setenv("OBSERP_BUNDLE", filepath.Join(home, "bundle"))
			t.Setenv("OBSERP_MLX_SERVER", "")
			const binary = "mlx_lm.server"
			const stub = "#!/bin/sh\nexit 98\n"
			storeBin := func(root string) string { return filepath.Join(root, "mlx-venv", "bin", binary) }
			legacy := filepath.Join(home, ".data-factory")
			foreign := storeBin(legacy)
			dfStartupFixtureWrite(t, foreign, stub, 0o700)
			pathDir := filepath.Join(home, "path")
			host := filepath.Join(pathDir, binary)
			dfStartupFixtureWrite(t, host, stub, 0o700)
			t.Setenv("PATH", pathDir)

			cfg := daemonConfig{Env: &daemonEnv{}}
			dedicated := filepath.Join(home, ".local", "share", "obserp", "data-factory")
			want := host
			switch name {
			case "override":
				dfStartupFixtureWrite(t, storeBin(dedicated), stub, 0o700)
				want = filepath.Join(home, "driver", binary)
				dfStartupFixtureWrite(t, want, stub, 0o700)
				t.Setenv("OBSERP_MLX_SERVER", want)
			case "dedicated", "replaced root":
				want = storeBin(dedicated)
				dfStartupFixtureWrite(t, want, stub, 0o700)
			case "explicit legacy":
				t.Setenv("DATA_FACTORY_HOME", legacy)
				want = foreign
			case "explicit demo layout":
				demo := filepath.Join(home, "demo", "data-factory")
				want = storeBin(demo)
				driver := filepath.Join(home, "interpreter", binary)
				dfStartupFixtureWrite(t, driver, stub, 0o700)
				if err := os.MkdirAll(filepath.Dir(want), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(driver, want); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Dir(driver), filepath.Join(demo, ".venv")); err != nil {
					t.Fatal(err)
				}
				t.Setenv("DATA_FACTORY_HOME", demo)
			case "invalid explicit":
				t.Setenv("DATA_FACTORY_HOME", filepath.Join(home, "missing"))
			case "named fixture", "internal override":
				named := filepath.Join(home, "named-fixture")
				want = storeBin(named)
				dfStartupFixtureWrite(t, want, stub, 0o700)
				t.Setenv("DATA_FACTORY_HOME", legacy)
				cfg.MemoryFixture = true
				cfg.Env.FixtureDataFactoryHome = named
				if name == "internal override" {
					cfg.Env.FixtureDataFactoryHome = legacy
					cfg.DataFactoryDir = named
				}
			}

			if name == "invalid explicit" {
				if root, _, err := daemonDataFactoryDir(cfg, ""); root != "" || err == nil {
					t.Fatalf("invalid configuration returned a root: %q, %v", root, err)
				}
				return
			}
			var rt *daemonRuntime
			if cfg.MemoryFixture {
				cfg.MobileMode = true
				cfg.CookieMasterKey = testDaemonKey(23)
				cfg.JWTSecret = testDaemonKey(37)
				var err error
				rt, err = buildDaemon(t.Context(), cfg, "")
				if err != nil {
					t.Fatal(err)
				}
				defer rt.Close()
			} else {
				root, _, err := daemonDataFactoryDir(cfg, "")
				if err != nil {
					t.Fatal(err)
				}
				rt = &daemonRuntime{dataFactory: datafactory.NewStore(root)}
			}
			if name == "replaced root" {
				if err := os.Rename(dedicated, dedicated+"-original"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(legacy, dedicated); err != nil {
					t.Fatal(err)
				}
				want = ""
			}
			if got := rt.findMLXServerBinary(); got != want {
				t.Errorf("discovered %q, want %q", got, want)
			}
		})
	}
}
