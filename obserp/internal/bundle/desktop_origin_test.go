package bundle

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopPortRecoveryAndColdRelaunch(t *testing.T) {
	data := filepath.Join(t.TempDir(), "pg")
	for _, key := range []string{"OBSERP_ERP_URL", "OBSERP_ERP_PORT", "OBSERP_PUBLIC_ORIGIN"} {
		t.Setenv(key, "")
	}
	if err := ConfigurePublicOrigin(data, "https://paired.example.test"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(secretsDir(data), "runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_DATA", data)
	if err := LoadRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	profile, err := readPersistedRuntime(data)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	_, preferred, _ := net.SplitHostPort(foreign.Addr().String())
	open := func() string {
		t.Helper()
		origin, err := installedOrigin(data, profile, preferred)
		if err != nil {
			t.Fatal(err)
		}
		return origin
	}
	first := open()
	if first == "http://localhost:"+preferred || first != open() {
		t.Fatal("fallback must be stable across launches")
	}
	discovered, err := PreferredERPOrigin(data)
	if err != nil || discovered != first {
		t.Fatal("CLI discovery disagrees with startup", err)
	}
	secondCollision, err := net.Listen("tcp4", "127.0.0.1:"+mustERPPort(first))
	if err != nil {
		t.Fatal(err)
	}
	defer secondCollision.Close()
	second := open()
	if first == second || second != open() {
		t.Fatal("saved port did not heal after another collision")
	}
	cfg, err := ValidateConfig(second)
	if err != nil || cfg.AppOrigin() != profile.PublicOrigin {
		t.Fatal("public origin changed", err)
	}
	after, err := os.ReadFile(filepath.Join(secretsDir(data), "runtime.json"))
	if err != nil || string(before) != string(after) {
		t.Fatal("profile changed during port recovery", err)
	}
	t.Setenv("OBSERP_ERP_PORT", preferred)
	if got := open(); got != "http://localhost:"+preferred {
		t.Fatal("explicit port moved")
	}
	t.Setenv("OBSERP_ERP_URL", "http://127.0.0.1:"+preferred)
	if got := open(); got != os.Getenv("OBSERP_ERP_URL") {
		t.Fatal("explicit URL moved")
	}
	if err := preflightPorts(RuntimeConfig{ERPOrigin: open()}, data, true); err == nil {
		t.Fatal("foreign explicit port accepted")
	}
	t.Setenv("OBSERP_ERP_PORT", mustERPPort(first))
	if _, err := PreferredERPOrigin(data); err == nil {
		t.Fatal("conflicting overrides accepted")
	}
}
