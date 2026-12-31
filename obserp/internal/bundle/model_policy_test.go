package bundle

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalModelProfilePersistsAndKeepsOtherSettings(t *testing.T) {
	data := filepath.Join(t.TempDir(), "pg")
	t.Setenv("OBSERP_DATA", data)
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_OPERATOR_USER_IDS", "")
	id := "11111111-1111-4111-8111-111111111111"
	if err := ConfigurePublicOrigin(data, "https://erp.example.test"); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureOperators(data, []string{id}); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureLocalModels(data, "off"); err != nil {
		t.Fatal(err)
	}
	if err := LoadRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(CheckLocalModels(), ErrLocalModelsDisabled) {
		t.Fatal("profile off was overridden by inherited on")
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil || cfg.PublicOrigin != "https://erp.example.test" || len(cfg.OperatorUserIDs) != 1 || cfg.OperatorUserIDs[0] != id || cfg.LocalModels == nil || *cfg.LocalModels {
		t.Fatalf("profile settings were not preserved: %v", err)
	}
	if err := ConfigurePublicOrigin(data, "off"); err != nil {
		t.Fatal(err)
	}
	cfg, err = readPersistedRuntime(data)
	if err != nil || cfg.LocalModels == nil || *cfg.LocalModels || cfg.OperatorUserIDs[0] != id {
		t.Fatal("another preference write lost model policy", err)
	}
	if err := ConfigureLocalModels(data, "unknown"); err == nil {
		t.Fatal("accepted invalid policy")
	}
	if err := ConfigureLocalModels(data, "on"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "") // A fresh Finder launch has no shell override.
	if err := LoadRuntimeConfig(); err != nil || CheckLocalModels() != nil {
		t.Fatal("explicitly enabled profile did not load", err)
	}
}

func TestLocalModelsOffPropagatesToNativeERPWithoutParentOverride(t *testing.T) {
	isolatedPorts(t)
	data := filepath.Join(t.TempDir(), "pg")
	if err := ConfigureLocalModels(data, "off"); err != nil {
		t.Fatal(err)
	}
	env, err := ChildEnv([]string{"OBSERP_NATIVE=1", "OBSERP_DATA=" + data, "OBSERP_LOCAL_MODELS=1"}, "55400")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(env, "\n"), "OBSERP_LOCAL_MODELS=0\n") {
		t.Fatal("model off did not reach native ERP")
	}
}

func TestLocalModelsOffNeverLooksUpStartsOrReservesInference(t *testing.T) {
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	t.Setenv("AI_PROVIDER", "llamacpp")
	t.Setenv("AI_BASE_URL", "http://"+address)
	t.Setenv("OBSERP_LLAMA_MODEL", filepath.Join(t.TempDir(), "model.gguf"))
	g, err := startModelRuntimes(Layout{})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if len(g.proxies) != 0 {
		t.Fatal("disabled policy created a proxy")
	}
	listener, err = net.Listen("tcp", address)
	if err != nil {
		t.Fatal("disabled policy reserved inference port", err)
	}
	_ = listener.Close()
	s := &stubModelRunner{handle: func(http.ResponseWriter, *http.Request) { t.Error("inference stub reached") }}
	_, origin := stubModelProxy(t, g, s, false, time.Minute)
	request, _ := http.NewRequest("POST", origin+"/v1/chat/completions", strings.NewReader(`{}`))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != 503 || s.starts.Load() != 0 {
		t.Fatal("disabled proxy reached a model")
	}
}

func TestMalformedModelPolicyStopsBeforeNativeStartup(t *testing.T) {
	data := filepath.Join(t.TempDir(), "pg")
	t.Setenv("OBSERP_LOCAL_MODELS", "")
	if err := privateDirectory(secretsDir(data)); err != nil {
		t.Fatal(err)
	}
	if err := writeDataFile(secretsDir(data), "runtime.json", []byte(`{"localModels":"yes"}`)); err != nil {
		t.Fatal(err)
	}
	err := StartStack(context.Background(), Layout{Root: t.TempDir(), Postgres: "must-not-start"}, data, "http://127.0.0.1:55400", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid native runtime configuration") {
		t.Fatal("invalid profile reached startup", err)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("database directory was touched", err)
	}
}

func TestLocalModelPolicyDefaultsRemainCompatible(t *testing.T) {
	t.Setenv("OBSERP_DATA", filepath.Join(t.TempDir(), "pg"))
	t.Setenv("OBSERP_LOCAL_MODELS", "")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_OPERATOR_USER_IDS", "")
	if err := LoadRuntimeConfig(); err != nil || CheckLocalModels() != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_LOCAL_MODELS", "invalid")
	if err := LoadRuntimeConfig(); err == nil {
		t.Fatal("invalid inherited policy was accepted")
	}
}

func TestLocalModelProfileOffDoesNotEnableFromRuntimeProbe(t *testing.T) {
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	w := httptest.NewRecorder()
	m := &modelProxy{}
	m.ServeHTTP(w, httptest.NewRequest("GET", "/api/version", nil))
	if w.Code != 503 {
		t.Fatal("probe did not stop before proxy IO")
	}
}

func TestSurfaceModeProfilePersistsPreservesOtherSettingsAndForwardsToChild(t *testing.T) {
	if LockedSurfaceMode != "" {
		t.Skip("obserp Lite refuses configure-surface; the lock is covered by TestHarnessSurfaceLiteBuildLock")
	}
	isolatedPorts(t)
	data := filepath.Join(t.TempDir(), "pg")
	t.Setenv("OBSERP_DATA", data)
	t.Setenv("OBSERP_SURFACE_MODE", "")
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_OPERATOR_USER_IDS", "")
	id := "11111111-1111-4111-8111-111111111111"
	if err := ConfigurePublicOrigin(data, "https://erp.example.test"); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureOperators(data, []string{id}); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureLocalModels(data, "off"); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureSurfaceMode(data, "harness"); err != nil {
		t.Fatal(err)
	}
	if err := LoadRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	mode, err := CheckSurfaceMode()
	if err != nil || mode != "harness" {
		t.Fatalf("expected harness surface mode, got %q (%v)", mode, err)
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil || cfg.SurfaceMode != "harness" || cfg.PublicOrigin != "https://erp.example.test" || len(cfg.OperatorUserIDs) != 1 || cfg.OperatorUserIDs[0] != id || cfg.LocalModels == nil || *cfg.LocalModels {
		t.Fatalf("surface mode write lost sibling settings: %+v (%v)", cfg, err)
	}
	// Another setting write must preserve surfaceMode too.
	if err := ConfigureLocalModels(data, "on"); err != nil {
		t.Fatal(err)
	}
	cfg, err = readPersistedRuntime(data)
	if err != nil || cfg.SurfaceMode != "harness" || cfg.LocalModels == nil || !*cfg.LocalModels {
		t.Fatalf("sibling setting write lost surfaceMode: %+v (%v)", cfg, err)
	}
	env, err := ChildEnv([]string{"OBSERP_NATIVE=1", "OBSERP_DATA=" + data}, "55400")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(env, "\n"), "OBSERP_SURFACE_MODE=harness") {
		t.Fatalf("surfaceMode=harness did not reach ChildEnv: %v", env)
	}
	if err := ConfigureSurfaceMode(data, "invalid"); err == nil {
		t.Fatal("accepted invalid surface mode")
	}
	if _, err := ChildEnv([]string{"OBSERP_SURFACE_MODE=invalid"}, "55400"); err == nil {
		t.Fatal("accepted invalid child surface mode")
	}
}

func TestMalformedSurfaceModeStopsBeforeNativeStartup(t *testing.T) {
	data := filepath.Join(t.TempDir(), "pg")
	t.Setenv("OBSERP_SURFACE_MODE", "")
	if err := privateDirectory(secretsDir(data)); err != nil {
		t.Fatal(err)
	}
	if err := writeDataFile(secretsDir(data), "runtime.json", []byte(`{"surfaceMode":"erp-only"}`)); err != nil {
		t.Fatal(err)
	}
	err := StartStack(context.Background(), Layout{Root: t.TempDir(), Postgres: "must-not-start"}, data, "http://127.0.0.1:55400", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid native runtime configuration") {
		t.Fatal("invalid surfaceMode reached startup", err)
	}
}

func TestHospitalConfigDefaultsOffAndFlowsToChildEnv(t *testing.T) {
	data := filepath.Join(t.TempDir(), "pg")
	t.Setenv("OBSERP_DATA", data)
	t.Setenv("OBSERP_HOSPITAL", "")
	t.Setenv("OBSERP_SURFACE_MODE", "")
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_OPERATOR_USER_IDS", "")

	if err := LoadRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("OBSERP_HOSPITAL"); got != "0" {
		t.Fatalf("default OBSERP_HOSPITAL = %q, want 0", got)
	}
	if err := ConfigureHospital(data, "on"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_HOSPITAL", "")
	if err := LoadRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("OBSERP_HOSPITAL"); got != "1" {
		t.Fatalf("persisted OBSERP_HOSPITAL = %q, want 1", got)
	}
	env, err := ChildEnv([]string{"OBSERP_NATIVE=1", "OBSERP_DATA=" + data}, "55400")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(env, "\n"), "OBSERP_HOSPITAL=1") {
		t.Fatalf("persisted hospital=true did not reach ChildEnv: %v", env)
	}
	// Explicit OBSERP_HOSPITAL=0 overrides persisted on.
	t.Setenv("OBSERP_HOSPITAL", "0")
	if err := LoadRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("OBSERP_HOSPITAL"); got != "0" {
		t.Fatalf("explicit 0 overridden to %q", got)
	}
	if err := ConfigureHospital(data, "off"); err != nil {
		t.Fatal(err)
	}
	env, err = ChildEnv([]string{"OBSERP_NATIVE=1", "OBSERP_DATA=" + data}, "55400")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(env, "\n"), "OBSERP_HOSPITAL=1") {
		t.Fatalf("hospital=off still emitted OBSERP_HOSPITAL=1: %v", env)
	}
	if err := ConfigureHospital(data, "invalid"); err == nil {
		t.Fatal("accepted invalid configure-hospital value")
	}
	if _, err := ChildEnv([]string{"OBSERP_HOSPITAL=yes"}, "55400"); err == nil {
		t.Fatal("accepted invalid child OBSERP_HOSPITAL")
	}
}
