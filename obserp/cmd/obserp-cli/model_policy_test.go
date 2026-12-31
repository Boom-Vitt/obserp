package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

func TestConfigureLocalModelsPersistsAndApplies(t *testing.T) {
	data := filepath.Join(t.TempDir(), "pg")
	t.Setenv("OBSERP_DATA", data)
	t.Setenv("OBSERP_LOCAL_MODELS", "")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_OPERATOR_USER_IDS", "")
	for _, key := range []string{"OPENAI_API_KEY", "OPENROUTER_API_KEY", "ANTHROPIC_API_KEY", "RESEND_API_KEY"} {
		t.Setenv(key, "")
	}
	if err := run([]string{"configure-local-models", "off"}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(data + ".secrets/runtime.json")
	if err != nil || !strings.Contains(string(body), `"localModels":false`) {
		t.Fatal("CLI did not persist profile policy", err)
	}
	if err := bundle.LoadRuntimeConfig(); err != nil || !errors.Is(bundle.CheckLocalModels(), bundle.ErrLocalModelsDisabled) {
		t.Fatal("persisted profile did not disable local models", err)
	}
	for _, args := range [][]string{{"configure-local-models"}, {"configure-local-models", "maybe"}, {"configure-local-models", "off", "extra"}} {
		if run(args) == nil {
			t.Fatal("invalid CLI policy accepted")
		}
	}
}
