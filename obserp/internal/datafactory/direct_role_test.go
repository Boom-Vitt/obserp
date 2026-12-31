package datafactory

import (
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

func TestDirectRoleMigration(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon policy")
	}
	if os.Getenv("OBSERP_TEST_DIRECT_ROLES") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDirectRoleMigration$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_DIRECT_ROLES=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	ctx := t.Context()
	s := NewStore(safeTempDir(t))
	defer s.Close()
	get := func(id string) BotRole {
		r, ok, err := s.GetBotRole(ctx, id)
		if err != nil || !ok {
			t.Fatal(id, err)
		}
		return r
	}
	for _, id := range []string{"code_architect", "erp_accountant"} {
		if got := get(id); got.BaseModel != DefaultMLXChat || got.ActiveModel != "" {
			t.Fatal("fresh seed", got)
		}
	}
	db, err := s.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	set := func(id, base, active string) {
		_, err := db.Exec("UPDATE gv_bot_roles SET base_model=?,active_model=? WHERE id=?", base, active, id)
		if err != nil {
			t.Fatal(err)
		}
	}
	set("erp_accountant", "QWEN3.5:4B", s.DerivedModelTag("erp_accountant"))
	set("code_architect", "qwen3.5:4b-q4_K_M", "lmstudio-community/Qwen3.5-9B-MLX-4bit")
	set("sales_crm", "custom-local", "unrelated")
	for i := 0; i < 2; i++ {
		if r := get("erp_accountant"); r.BaseModel != DefaultMLXChat || r.ActiveModel != "" {
			t.Fatal("upgrade", r)
		}
		if r := get("code_architect"); r.BaseModel != DefaultMLXChat || r.ActiveModel != "lmstudio-community/Qwen3.5-9B-MLX-4bit" {
			t.Fatal("custom preference", r)
		}
		if r := get("sales_crm"); r.BaseModel != "custom-local" || r.ActiveModel != "unrelated" {
			t.Fatal("unrelated role changed", r)
		}
	}
	alt := LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "alternate", Path: "/trusted/alternate"}
	plan := []LocalRoleBackend{{Role: "embedding", Backend: "mlx", Model: "embedding"}, alt}
	for _, tc := range []struct {
		request      string
		fallback, ok bool
	}{{DefaultMLXChat, true, true}, {DefaultMLXChat, false, false}, {"embedding", true, false}, {alt.Path, false, true}, {"unapproved", true, false}} {
		m, ok := DirectChatChoice(plan, tc.request, tc.fallback)
		if ok != tc.ok || ok && m != alt {
			t.Fatal(tc, m, ok)
		}
	}
	if _, _, err := s.RunRoleFineTune(ctx, FineTuneOptions{RoleID: "erp_accountant", Method: "llama_finetune"}); err != bundle.ErrDirectMLXOnly {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	if _, err := s.resolveTrustedMLXRuntime(ctx); err != bundle.ErrLocalModelsDisabled {
		t.Fatalf("disabled profile runtime resolution returned %v", err)
	}

}
