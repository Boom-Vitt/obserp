package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveDBProfilesIsolatesProdDevAndProtectsDemo(t *testing.T) {
	prodDir := filepath.Join(t.TempDir(), "prod", "pg")
	devDir := filepath.Join(t.TempDir(), "dev", "pg")
	t.Setenv("OBSERP_PROD_DATA", prodDir)
	t.Setenv("OBSERP_DEV_DATA", devDir)
	t.Setenv("OBSERP_PROD_PG_PORT", "54329")
	t.Setenv("OBSERP_DEV_PG_PORT", "54429")

	both, err := resolveDBProfiles("all")
	if err != nil {
		t.Fatalf("resolveDBProfiles(all): %v", err)
	}
	if len(both) != 2 || both[0].Name != "prod" || both[1].Name != "dev" {
		t.Fatalf("unexpected profiles: %+v", both)
	}
	if !both[0].RequireTOTP || both[1].RequireTOTP {
		t.Fatalf("expected prod TOTP=true and dev TOTP=false: %+v", both)
	}

	// Colliding ports must fail.
	t.Setenv("OBSERP_DEV_PG_PORT", "54329")
	if _, err := resolveDBProfiles("all"); err == nil {
		t.Fatal("expected duplicate port refusal")
	}
	t.Setenv("OBSERP_DEV_PG_PORT", "54429")

	// Protected demo port or directory must fail.
	t.Setenv("OBSERP_DEV_PG_PORT", "54339")
	if _, err := resolveDBProfiles("dev"); err == nil || !strings.Contains(err.Error(), "demo") {
		t.Fatalf("expected demo port refusal, got %v", err)
	}
	t.Setenv("OBSERP_DEV_PG_PORT", "54429")
	t.Setenv("OBSERP_DEV_DATA", "/Users/owner/.local/share/boombignose-demo/pg")
	if _, err := resolveDBProfiles("dev"); err == nil || !strings.Contains(err.Error(), "demo") {
		t.Fatalf("expected demo directory refusal, got %v", err)
	}
}

func TestRunDBGuardsProdShutdownAndPrintsSafeEnv(t *testing.T) {
	for _, key := range []string{"OPENROUTER_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "RESEND_API_KEY", "NEXT_PUBLIC_SUPABASE_URL", "N8N_OUTBOUND_URL"} {
		t.Setenv(key, "")
	}
	prodDir := filepath.Join(t.TempDir(), "prod", "pg")
	devDir := filepath.Join(t.TempDir(), "dev", "pg")
	t.Setenv("OBSERP_PROD_DATA", prodDir)
	t.Setenv("OBSERP_DEV_DATA", devDir)
	t.Setenv("OBSERP_PROD_PG_PORT", "54329")
	t.Setenv("OBSERP_DEV_PG_PORT", "54429")

	var buf bytes.Buffer
	if err := run([]string{"db", "down", "prod"}); err == nil || !strings.Contains(err.Error(), "--confirm-prod") {
		t.Fatalf("expected --confirm-prod guard, got %v", err)
	}
	if err := runDB([]string{"env", "dev"}, &buf); err != nil {
		t.Fatalf("db env dev: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "OBSERP_PG_PORT='54429'") || !strings.Contains(out, devDir) {
		t.Fatalf("unexpected env output: %s", out)
	}
	if strings.Contains(strings.ToLower(out), "password=") {
		t.Fatalf("env output leaked password: %s", out)
	}
}
