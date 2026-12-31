package bundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestObserpKeepsTheLegacyDefaultDataPath(t *testing.T) {
	t.Setenv("OBSERP_DATA", "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	want, err := canonicalPath(filepath.Join(home, ".local", "share", "boombignose", "pg"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := DataDir()
	if err != nil || got != want {
		t.Fatalf("existing default profile = %q, want %q: %v", got, want, err)
	}
}

func TestObserpReusesExistingProfileWithoutMovingOrResettingData(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "legacy profile", "pg")
	t.Setenv("OBSERP_DATA", data)
	if err := privateDirectory(data); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"pg/PG_VERSION":              "16\n",
		"pg/base/1/fixture":          "synthetic existing business rows",
		"pg/attachments/fixture.txt": "synthetic attachment",
		"pg/jwt.secret":              "synthetic signing key\n",
		"pg/anon.key":                "synthetic anon key\n",
		"pg/service.key":             "synthetic service key\n",
		"pg/inbox-worker.key":        "synthetic worker key\n",
		"pg.secrets/admin.password":  strings.Repeat("a", 64) + "\n",
		"pg.secrets/auth.password":   strings.Repeat("b", 64) + "\n",
		"pg.secrets/rest.password":   strings.Repeat("c", 64) + "\n",
		"pg.secrets/cluster.path":    data + "\n",
		"pg.secrets/runtime.json":    `{"publicOrigin":"https://erp.example.com","operatorUserIds":["11111111-1111-4111-8111-111111111111"]}` + "\n",
	}
	for name, body := range files {
		path := filepath.Join(filepath.Dir(data), filepath.FromSlash(name))
		if err := privateDirectory(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := writeDataFile(filepath.Dir(path), filepath.Base(path), []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := DataDir()
	if err != nil || got != data {
		t.Fatalf("existing custom profile = %q, want %q: %v", got, data, err)
	}
	keys, err := ensureLocalKeys(got)
	if err != nil || keys.secret != "synthetic signing key" || keys.anon != "synthetic anon key" || keys.service != "synthetic service key" {
		t.Fatal("existing authentication keys were not reused", err)
	}
	credentials, err := loadDBCredentials(got, false)
	if err != nil || credentials.admin != strings.Repeat("a", 64) || credentials.auth != strings.Repeat("b", 64) || credentials.rest != strings.Repeat("c", 64) {
		t.Fatal("existing database credentials were not reused", err)
	}
	cfg, err := readPersistedRuntime(got)
	if err != nil || cfg.PublicOrigin != "https://erp.example.com" || len(cfg.OperatorUserIDs) != 1 || cfg.OperatorUserIDs[0] != "11111111-1111-4111-8111-111111111111" {
		t.Fatal("existing runtime settings were not reused", err)
	}
	if NeedsUpgrade(got) {
		t.Fatal("existing secured profile must not require a new authentication migration")
	}
	for name, want := range files {
		body, err := os.ReadFile(filepath.Join(filepath.Dir(got), filepath.FromSlash(name)))
		if err != nil || string(body) != want {
			t.Fatalf("existing profile file changed: %s: %v", name, err)
		}
	}
}
