package main

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"testing"
)

// Generated per run so no secret-shaped literal lands in git history.
var testMobileFixturePassword = func() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}()

func enableMobileFixturePassword(t *testing.T, v string) {
	t.Helper()
	prev := mobileFixturePasswordEnabled
	mobileFixturePasswordEnabled = v
	t.Cleanup(func() { mobileFixturePasswordEnabled = prev })
}

func mobileFixtureLoginStatus(t *testing.T, seed string) int {
	t.Helper()
	t.Setenv("OBSERP_MOBILE_LOCAL_ONLY", "1")
	t.Setenv("OBSERP_MOBILE_SEED_FIXTURE", seed)
	t.Setenv("OBSERP_MOBILE_FIXTURE_PASSWORD", testMobileFixturePassword)
	inst, err := StartMobileInstance(t.TempDir())
	if err != nil {
		t.Fatalf("StartMobileInstance: %v", err)
	}
	defer func() { _ = inst.Stop() }()
	res := doSameOriginReq(t, &http.Client{}, http.MethodPost, inst.BaseURL(), "/api/auth/login",
		map[string]string{"email": fixtureEmail, "password": testMobileFixturePassword}, nil)
	_ = res.Body.Close()
	return res.StatusCode
}

func TestMobileFixturePasswordOnlyInSeededLocalFixture(t *testing.T) {
	enableMobileFixturePassword(t, "1")
	if got := mobileFixtureLoginStatus(t, "1"); got != http.StatusOK {
		t.Fatalf("seeded local fixture: login with the supplied password = %d, want 200", got)
	}
	if got := mobileFixtureLoginStatus(t, ""); got == http.StatusOK {
		t.Fatal("blank local store must ignore OBSERP_MOBILE_FIXTURE_PASSWORD")
	}
}

func TestMobileFixturePasswordIgnoredInReleaseKernel(t *testing.T) {
	enableMobileFixturePassword(t, "")
	if got := mobileFixtureLoginStatus(t, "1"); got == http.StatusOK {
		t.Fatal("a kernel linked without the debug flag must ignore OBSERP_MOBILE_FIXTURE_PASSWORD")
	}
}

func TestMobileFixturePasswordRejectsShortValues(t *testing.T) {
	enableMobileFixturePassword(t, "1")
	if _, ok := mobileFixturePasswordOverride(true, true, "short"); ok {
		t.Fatal("a short override must be ignored")
	}
	if got, ok := mobileFixturePasswordOverride(false, true, testMobileFixturePassword); ok || got != "" {
		t.Fatal("a server-linked instance must ignore the override")
	}
	if got, ok := mobileFixturePasswordOverride(true, true, testMobileFixturePassword); !ok || got != testMobileFixturePassword {
		t.Fatalf("override = %q, %v", got, ok)
	}
}
