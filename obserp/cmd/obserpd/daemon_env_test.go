package main

import (
	"reflect"
	"testing"
)

// testProcessEnv is the daemon settings in the environment before any test ran (TestMain).
var testProcessEnv daemonEnv

// testEnv returns a copy of the start-of-run settings for one test to change and pass as daemonConfig.Env.
func testEnv() *daemonEnv {
	e := testProcessEnv
	return &e
}

// The shipped daemon reads each setting from the same variable as before.
func TestDaemonEnvFromProcessReadsEachVariable(t *testing.T) {
	want := map[string]func(daemonEnv) string{
		"OBSERP_SURFACE_MODE":               func(e daemonEnv) string { return e.SurfaceMode },
		"OBSERP_HOSPITAL":                   func(e daemonEnv) string { return e.Hospital },
		"OBSERP_DATABASE_URL":               func(e daemonEnv) string { return e.DatabaseURL },
		"OBSERP_AUTH_DATABASE_URL":          func(e daemonEnv) string { return e.AuthDatabaseURL },
		"OBSERP_LISTEN_DATABASE_URL":        func(e daemonEnv) string { return e.ListenDatabaseURL },
		"OBSERP_PUBLIC_ORIGIN":              func(e daemonEnv) string { return e.PublicOrigin },
		"OBSERP_ALLOW_SIGNUP":               func(e daemonEnv) string { return e.AllowSignup },
		"OBSERP_MFA_OPTIONAL":               func(e daemonEnv) string { return e.MFAOptional },
		"OBSERP_INBOX_KEY":                  func(e daemonEnv) string { return e.InboxKey },
		"OBSERP_TAILSCALE_CLI":              func(e daemonEnv) string { return string(e.TailscaleCLI) },
		"OBSERPD_FIXTURE_DATA_FACTORY_HOME": func(e daemonEnv) string { return e.FixtureDataFactoryHome },
		"AI_PROVIDER":                       func(e daemonEnv) string { return e.AIProvider },
		"AI_BASE_URL":                       func(e daemonEnv) string { return e.AIBaseURL },
		"AI_MODEL":                          func(e daemonEnv) string { return e.AIModel },
		"MLX_HOST":                          func(e daemonEnv) string { return e.MLXHost },
		"MLX_CTX_SIZE":                      func(e daemonEnv) string { return e.MLXCtxSize },
		"OBSERP_AI_PROMPT_BUDGET":           func(e daemonEnv) string { return e.PromptBudget },
		"OBSERP_AI_PROMPT_LAYOUT":           func(e daemonEnv) string { return e.PromptLayout },
		"OBSERP_KB_GRAPH":                   func(e daemonEnv) string { return e.KBGraph },
		"OBSERP_KB_EVAL":                    func(e daemonEnv) string { return e.KBEval },
		"OBSERP_KB_NEIGHBOUR_READ":          func(e daemonEnv) string { return e.KBNeighbourRead },
		"OBSERP_AI_PREFIX_REUSE":            func(e daemonEnv) string { return e.PrefixReuse },
		"OBSERP_AI_THINKING":                func(e daemonEnv) string { return e.AIThinking },
	}
	for name := range want {
		t.Setenv(name, "v-"+name)
	}
	t.Setenv("OBSERP_HOSPITAL_DEMO", "1")
	got := daemonEnvFromProcess()
	if got.HospitalDemo != "" {
		t.Fatal("retired environment flag enabled synthetic data")
	}
	for name, field := range want {
		if v := field(got); v != "v-"+name {
			t.Errorf("%s: got %q", name, v)
		}
	}
	if n := reflect.TypeOf(daemonEnv{}).NumField(); len(want)+1 != n {
		t.Errorf("checked %d variables, daemonEnv has %d fields", len(want), n)
	}
}
