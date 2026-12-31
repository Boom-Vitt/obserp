package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/policy"
)

func TestRunCheckRequiresLocalEnv(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("NEXT_PUBLIC_SUPABASE_URL", "")
	t.Setenv("N8N_OUTBOUND_URL", "")
	t.Setenv("OBSERP_ERP_URL", "")
	if err := run([]string{"check"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENROUTER_API_KEY", "secret-value")
	err := run([]string{"check"})
	if err == nil {
		t.Fatal("expected refusal")
	}
	if policy.ErrNotLocal == nil {
		t.Fatal("sentinel missing")
	}
}

func TestRunCutoverDoesNotApply(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("NEXT_PUBLIC_SUPABASE_URL", "http://127.0.0.1:54421")
	t.Setenv("N8N_OUTBOUND_URL", "")
	t.Setenv("OBSERP_ERP_URL", "")
	if err := run([]string{"cutover"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"apply"}); err == nil {
		t.Fatal("unknown command must fail")
	}
	err := run([]string{"cutover", "dry-run", "--source", "postgresql://boombignose:secret-value@db.example.com:5432/boombignose", "--target", "postgresql://boombignose@127.0.0.1:54329/boombignose"})
	if err == nil {
		t.Fatal("remote cutover must fail")
	}
	if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "example.com") {
		t.Fatalf("error includes the URL: %s", err)
	}
}

func TestRunServeRequiresBundle(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("NEXT_PUBLIC_SUPABASE_URL", "")
	t.Setenv("N8N_OUTBOUND_URL", "")
	t.Setenv("OBSERP_ERP_URL", "")
	t.Setenv("OBSERP_DATA", t.TempDir())
	t.Setenv("OBSERP_BUNDLE", t.TempDir())
	err := run([]string{"serve"})
	if err == nil {
		t.Fatal("empty bundle must fail")
	}
	if strings.Contains(err.Error(), "http://") || strings.Contains(err.Error(), "sk-") {
		t.Fatalf("error leaked a remote value: %v", err)
	}
}

func TestRunStopOnEmptyData(t *testing.T) {
	t.Setenv("OBSERP_BUNDLE", "")
	t.Setenv("OBSERP_DATA", t.TempDir())
	if err := run([]string{"stop"}); err != nil {
		t.Fatal(err)
	}
}

func TestConfigureSurfaceCLIUsesSyntheticDataDir(t *testing.T) {
	t.Setenv("OBSERP_DATA", t.TempDir())
	t.Setenv("OBSERP_SURFACE_MODE", "")
	if err := run([]string{"configure-surface", "harness"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"configure-surface", "full"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"configure-surface", "unknown"}); err == nil {
		t.Fatal("expected invalid surface mode refusal")
	}
	if err := run([]string{"configure-surface"}); err == nil {
		t.Fatal("expected missing argument refusal")
	}
}

func TestRunResetTwoStepRequiresOneAccountUUID(t *testing.T) {
	t.Setenv("OBSERP_DATA", t.TempDir())
	for _, args := range [][]string{{"reset-two-step"}, {"reset-two-step", "one", "two"}, {"reset-two-step", "not-a-user"}} {
		if err := run(args); err == nil {
			t.Fatal("invalid reset invocation accepted")
		}
	}
}

func TestIsLegacyCLIName(t *testing.T) {
	cases := map[string]bool{
		"/usr/local/bin/obserp-cli":        false,
		"obserp-cli.exe":                   false,
		"/usr/local/bin/boombignose":       true,
		"/usr/bin/boombignose-cli":         true,
		`C:\Program Files\boombignose.exe`: true,
		"obserp-image":                     false,
		"boombignose-helper":               false,
	}
	for argv0, want := range cases {
		if got := isLegacyCLIName(argv0); got != want {
			t.Errorf("isLegacyCLIName(%q) = %v, want %v", argv0, got, want)
		}
	}
}

func TestRunDataFactoryCLI(t *testing.T) {
	home := dfTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("DATA_FACTORY_HOME", t.TempDir())
	t.Setenv("DATA_FACTORY_NO_OPEN", "1")
	workspace := "31daf87d-324c-4947-ae92-a315bff6e9cc"
	for _, id := range []string{workspace, workspace} {
		if err := run([]string{"data-factory", "bind-workspace", id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"invalid", "bd40c7a1-8c4b-4e85-b6a3-ae805a377144"} {
		if err := run([]string{"data-factory", "bind-workspace", id}); err == nil {
			t.Fatal("unexpected workspace binding")
		}
	}
	scanDir := filepath.Join(home, "ledger")
	extraDir := filepath.Join(home, "extra")
	for _, dir := range []string{scanDir, extraDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(scanDir, "ledger.go"), []byte("package ledger\n// VATCalculator computes 7% VAT.\n"), 0o600)
	if err := run([]string{"data-factory", "pipeline"}); err == nil {
		t.Fatal("expected CLI pipeline without --root to be refused")
	}
	if err := run([]string{"data-factory", "pipeline", "--root", scanDir, "--no-sessions"}); err == nil {
		t.Fatal("expected CLI pipeline with unconfirmed --root to be refused")
	}
	if err := run([]string{"data-factory", "bind-workspace", workspace, "--confirm-root", extraDir}); err != nil {
		t.Fatalf("bind-workspace --confirm-root failed: %v", err)
	}
	if err := run([]string{"data-factory", "confirm-root", "--remove", extraDir}); err != nil {
		t.Fatalf("confirm-root --remove failed: %v", err)
	}
	if err := run([]string{"data-factory", "pipeline", "--root", extraDir, "--no-sessions"}); err == nil {
		t.Fatal("expected CLI pipeline with removed --root to be refused")
	}
	for _, args := range [][]string{
		{"data-factory", "status"},
		{"data-factory", "status", "--json"},
		{"data-factory", "export"},
		{"data-factory", "exclude"},
		{"data-factory", "search", "vat"},
		{"data-factory", "advise", "--offline", "--json", "--root", scanDir},
		{"data-factory", "confirm-root", scanDir},
		{"data-factory", "pipeline", "--root", scanDir, "--no-sessions", "--json"},
		{"data-factory", "graph", "VATCalculator", "--budget", "600", "--json"},
		{"data-factory", "task", "create", "--title", "VAT check", "--goal", "Audit VATCalculator", "--budget", "1280", "--json"},
		{"data-factory", "task", "list", "--json"},
		{"data-factory", "roles", "--json"},
		{"data-factory", "roles", "dataset", "erp_accountant", "--json"},
	} {
		if err := run(args); err != nil {
			t.Fatalf("run(%v) failed: %v", args, err)
		}
	}
	store := datafactory.NewStore("")
	defer func() { _ = store.Close() }()
	tasks, err := store.ListLongTermTasks(t.Context(), 5)
	if err != nil || len(tasks) == 0 {
		t.Fatalf("expected created CLI task, got tasks=%d err=%v", len(tasks), err)
	}
	if err := run([]string{"data-factory", "task", "run", tasks[0].ID, "--json"}); err != nil {
		t.Fatalf("task run failed: %v", err)
	}
	if err := run([]string{"data-factory", "task", "show", tasks[0].ID, "--json"}); err != nil {
		t.Fatalf("task show failed: %v", err)
	}
	if err := run([]string{"data-factory"}); err == nil {
		t.Fatal("expected usage error for bare data-factory subcommand")
	}
}

func TestDataFactoryCLIEnforcesInventoryAndOwnership(t *testing.T) {
	dfHome := t.TempDir()
	t.Setenv("DATA_FACTORY_HOME", dfHome)
	t.Setenv("DATA_FACTORY_NO_OPEN", "1")
	store := datafactory.NewStore(dfHome)
	ownTag := store.DerivedModelTag("erp_accountant")
	_ = store.Close()

	for _, args := range [][]string{
		{"data-factory", "finetune", "erp_accountant", "--base", "proxy:70b"},
		{"data-factory", "finetune", "erp_accountant", "--base", "unlisted-remote:70b"},
		{"data-factory", "benchmark", "erp_accountant", "--base", "unlisted-remote:70b", "--finetuned", ownTag},
		{"data-factory", "benchmark", "erp_accountant", "--base", "qwen3.5:4b-q4_K_M", "--finetuned", "proxy:70b"},
		{"data-factory", "benchmark", "erp_accountant", "--base", "qwen3.5:4b-q4_K_M", "--finetuned", "obserp-df-000000000000-erp_accountant:latest"},
	} {
		if err := run(args); err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
}

// Class T (root trust), CLI path: confirm and pipeline apply the app's home check on every run.
func TestD4R5CLIRootsPassTheHomeCheck(t *testing.T) {
	home, _ := filepath.EvalSymlinks(dfTempDir(t))
	t.Setenv("HOME", home)
	dfHome := filepath.Join(home, ".data-factory")
	t.Setenv("DATA_FACTORY_HOME", dfHome)
	t.Setenv("DATA_FACTORY_NO_OPEN", "1")
	mk := func(dir string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "r5-note.md"), []byte("# R5\nR5_ROOT_MARKER\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	outsideBase, _ := filepath.EvalSymlinks(dfTempDir(t))
	bad := map[string]string{
		"session store":          mk(filepath.Join(dfHome, "sessions")),
		"agent transcript store": mk(filepath.Join(home, ".claude", "projects")),
		"home Library":           mk(filepath.Join(home, "Library", "notes")),
		"outside home":           mk(filepath.Join(outsideBase, "outside-home")),
	}
	good := mk(filepath.Join(home, "ledger-docs"))
	if err := run([]string{"data-factory", "bind-workspace", "31daf87d-324c-4947-ae92-a315bff6e9cc"}); err != nil {
		t.Fatal(err)
	}
	store := datafactory.NewStore(dfHome)
	defer func() { _ = store.Close() }()
	nodes := func(root string) int {
		t.Helper()
		db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(store.GraphDBFile())+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE path LIKE ?`, root+"%").Scan(&n)
		return n
	}
	for name, root := range bad {
		t.Run("breaks/"+name, func(t *testing.T) {
			if err := run([]string{"data-factory", "confirm-root", root}); err == nil {
				t.Fatal("confirm-root accepted it")
			}
			if err := run([]string{"data-factory", "bind-workspace", "31daf87d-324c-4947-ae92-a315bff6e9cc", "--confirm-root", root}); err == nil {
				t.Fatal("bind-workspace --confirm-root accepted it")
			}
			// Stored by an older build: the run skips it.
			if _, err := store.ConfirmWorkspaceRoots(t.Context(), []string{root}); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"data-factory", "pipeline", "--root", root, "--no-sessions"}); err == nil || nodes(root) != 0 {
				t.Fatalf("pipeline ran it: err=%v nodes=%d", err, nodes(root))
			}
		})
	}
	t.Run("holds/home folder", func(t *testing.T) {
		if err := run([]string{"data-factory", "confirm-root", good}); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"data-factory", "pipeline", "--root", good, "--no-sessions"}); err != nil || nodes(good) == 0 {
			t.Fatalf("good root: err=%v nodes=%d", err, nodes(good))
		}
	})
}

// dfTempDir is a t.TempDir whose path the patient-data gate passes: confirmed roots are written through the gate
// (D3), and about one in ten of Go's <Test><random>/<seq> names joins into an ID-shaped number.
func dfTempDir(t *testing.T) string {
	t.Helper()
	for range 50 {
		if dir := t.TempDir(); phiguard.Check(phiguard.Field{Name: "path", Text: dir}) == nil {
			return dir
		}
	}
	t.Fatal("every temp folder holds an ID-shaped number; is TMPDIR named with one?")
	return ""
}
