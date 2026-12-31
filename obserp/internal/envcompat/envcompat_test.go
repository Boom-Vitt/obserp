package envcompat

import (
	"os"
	"os/exec"
	"testing"
)

// The daemon reads its settings once at start (cmd/obserpd/daemon_env.go): a child test process
// started with only the old name must already see the new one, before any test code runs.
func TestInitCopiesAtStart(t *testing.T) {
	if os.Getenv("ZZ_ENVCOMPAT_CHILD") == "1" {
		if got := os.Getenv("OBSERP_ZZ_START"); got != "old" {
			t.Fatalf("old name not copied at start: %q", got)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInitCopiesAtStart$")
	cmd.Env = append(os.Environ(), "ZZ_ENVCOMPAT_CHILD=1", "BOOMBIGNOSE_ZZ_START=old")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
}

func TestApplyPrefersNewName(t *testing.T) {
	t.Setenv("BOOMBIGNOSE_ZZ_ONLY_OLD", "old")
	t.Setenv("BOOMBIGNOSE_ZZ_BOTH", "old")
	t.Setenv("OBSERP_ZZ_BOTH", "new")
	t.Setenv("OBSERP_ZZ_ONLY_OLD", "")
	os.Unsetenv("OBSERP_ZZ_ONLY_OLD")
	apply()
	if got := os.Getenv("OBSERP_ZZ_ONLY_OLD"); got != "old" {
		t.Fatalf("old name not read: %q", got)
	}
	if got := os.Getenv("OBSERP_ZZ_BOTH"); got != "new" {
		t.Fatalf("new name overwritten: %q", got)
	}
}
