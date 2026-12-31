package bundle

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// `obserp-cli serve` must keep the kernel's mandatory second factor: the test/demo
// opt-outs (OBSERP_MFA_OPTIONAL, OBSERP_HOSPITAL_DEMO) are only honoured when
// obserpd is launched directly, never inherited through the allowlisted child env.
func TestERPCommandNeverForwardsAuthOptOutsToObserpd(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	obserpd := filepath.Join(root, exeName("obserpd"))
	if err := os.WriteFile(obserpd, []byte("obserpd"), 0o755); err != nil {
		t.Fatal(err)
	}
	optOuts := []string{
		"OBSERP_MFA_OPTIONAL=1",
		"OBSERP_HOSPITAL_DEMO=1",
		"ERP_UI_SWEEP=1",
		"OBSERP_MOBILE_SEED_FIXTURE=1",
		"OBSERP_MOBILE_LOCAL_ONLY=1",
		"LOCAL_TOTP_ENROLL=true",
	}
	for _, layout := range []Layout{{Obserpd: obserpd}, writeBundle(t, t.TempDir(), false)} {
		cmd, err := ERPCommand(layout, "http://127.0.0.1:3100", append([]string{"PATH=/usr/bin"}, optOuts...))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(cmd.Env, "\n")
		for _, item := range optOuts {
			key, _, _ := strings.Cut(item, "=")
			if strings.Contains(text, key+"=") {
				t.Fatalf("%s reached %s: %s", key, cmd.Name, text)
			}
		}
		if layout.Obserpd != "" && !slices.Equal(cmd.Args, []string{"-listen", "127.0.0.1:3100"}) {
			t.Fatalf("obserpd args must not enable a fixture mode: %v", cmd.Args)
		}
	}
}
