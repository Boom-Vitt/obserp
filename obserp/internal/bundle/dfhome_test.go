package bundle

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestChildEnvProtectsInactiveProfilesFromDataFactoryDefault(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".local", "share", "obserp", "data-factory")
	parent := []string{"HOME=" + home, "USERPROFILE=" + home}
	env, err := ChildEnv(append(parent, "OBSERP_DEV_DATA="+filepath.Join(root, "pg")), "46100")
	if env != nil || err == nil || strings.Contains(err.Error(), home) {
		t.Fatalf("launcher default overlaps a protected profile: env=%t err=%v", env != nil, err)
	}
	env, err = ChildEnv(append(parent, "OBSERP_DEV_DATA="+filepath.Join(home, "standby", "pg")), "46100")
	if err != nil || strings.Contains(strings.Join(env, "\n"), "DATA_FACTORY_HOME=") {
		t.Fatalf("launcher should leave a valid implicit default for the child: %v", err)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("launcher created the configured default: %v", err)
	}
}

func TestDataFactoryHomeProtectsNativeStorage(t *testing.T) {
	home := t.TempDir()
	profile := filepath.Join(home, "private-profile")
	pg := filepath.Join(profile, "Pg")
	archive := filepath.Join(profile, "backups", "before-upgrade-fixture", "pg")
	legacy := filepath.Join(home, ".data-factory")
	staging := filepath.Join(home, "obserp-backup-fixture")
	otherCluster := filepath.Join(home, "other-cluster")
	for _, dir := range []string{pg, archive, legacy, staging, otherCluster, secretsDir(pg)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(otherCluster, "PG_VERSION"), []byte("16\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := []string{"HOME=" + home, "USERPROFILE=" + home, "OBSERP_DATA=" + pg}
	refuse := func(t *testing.T, dir string, overrides ...string) {
		t.Helper()
		got, err := ResolveDataFactoryHome(home, dir, pg)
		if got != "" || err == nil || strings.Contains(err.Error(), home) || strings.Contains(err.Error(), "private-profile") {
			t.Fatalf("resolver should decline without exposing the path: %q, %v", got, err)
		}
		env, childErr := ChildEnv(append(append(parent, overrides...), "DATA_FACTORY_HOME="+dir), "46100")
		if env != nil || childErr == nil || childErr.Error() != err.Error() {
			t.Fatalf("launcher should use the same refusal, got %v", childErr)
		}
	}
	for name, dir := range map[string]string{
		"postgres": pg, "postgres parent": profile, "postgres secrets": secretsDir(pg),
		"cold backup": archive, "temporary backup": staging, "other cluster": otherCluster,
	} {
		t.Run(name, func(t *testing.T) { refuse(t, dir) })
	}
	t.Run("blank duplicate PostgreSQL setting", func(t *testing.T) {
		for _, blank := range []string{"", " 	"} {
			refuse(t, pg, "OBSERP_DATA="+blank)
		}
	})
	t.Run("case alias", func(t *testing.T) {
		alias := filepath.Join(profile, "pG")
		if _, err := os.Stat(alias); os.IsNotExist(err) {
			t.Skip("case-sensitive filesystem")
		} else if err != nil {
			t.Fatal(err)
		}
		refuse(t, alias)
	})
	t.Run("symlinked parent", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation may require privileges")
		}
		alias := filepath.Join(home, "alias")
		if err := os.Symlink(profile, alias); err != nil {
			t.Fatal(err)
		}
		refuse(t, filepath.Join(alias, "Pg"))
		refuse(t, filepath.Join(alias, "backups", "before-upgrade-fixture", "pg"))
		homeAlias := filepath.Join(home, "home-alias")
		if err := os.Symlink(home, homeAlias); err != nil {
			t.Fatal(err)
		}
		refuse(t, filepath.Join(homeAlias, ".data-factory"))
	})
}

func TestDataFactoryHomeChecksMissingPathsUnderTheSamePhysicalAncestor(t *testing.T) {
	for _, tc := range []struct {
		name, pg      string
		createShare   bool
		createProfile bool
		refuse        bool
	}{
		{"literal", "obserp/data-factory/pg", true, true, true},
		{"alias ancestor", "obſerp/data-factory/pg", true, true, true},
		{"different leaf", "obſerp/data-factory-other/pg", true, true, false},
		{"alias in missing suffix", "obſerp/data-factory/pg", true, false, true},
		{"different missing leaf", "obſerp/data-factory-other/pg", true, false, false},
		{"alias in entirely missing profile", "obſerp/data-factory/pg", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			share := filepath.Join(home, ".local", "share")
			profile := filepath.Join(share, "obserp")
			if tc.createShare {
				if err := os.MkdirAll(share, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.createProfile {
				if err := os.Mkdir(profile, 0o700); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(tc.pg, "ſ") {
					info, err := os.Stat(profile)
					if err != nil {
						t.Fatal(err)
					}
					other, err := os.Stat(filepath.Join(share, "obſerp"))
					if os.IsNotExist(err) {
						t.Skip("filesystem distinguishes the two spellings")
					}
					if err != nil || !os.SameFile(info, other) {
						t.Fatalf("invalid alias fixture: %v", err)
					}
				}
			}
			store := filepath.Join(profile, "data-factory")
			got, err := ResolveDataFactoryHome(home, "", filepath.Join(share, tc.pg))
			if tc.refuse {
				if err == nil || got != "" || !strings.Contains(err.Error(), "overlaps PostgreSQL or backup storage") {
					t.Fatalf("expected overlap refusal, got %q, %v", got, err)
				}
			} else if err != nil || got != store {
				t.Fatalf("expected a fresh dedicated store, got %q, %v", got, err)
			}
			if _, err := os.Lstat(store); !os.IsNotExist(err) {
				t.Fatalf("resolver wrote store data: %v", err)
			}
		})
	}
}
