package datafactory

import (
	"os"
	"path/filepath"
	"testing"
)

// Class R1 here: the MLX venv python passes the launch checks only when this user may execute it.
func TestVenvPythonNeedsExecuteForThisUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root passes every execute check")
	}
	dir := makePrivateTestDir(t) // the gate's TMPDIR sits under world-writable /tmp, which every hop check rejects
	for _, tc := range []struct {
		mode os.FileMode
		want bool
	}{{0o755, true}, {0o700, true}, {0o711, true}, {0o500, true}, {0o100, true},
		{0o641, false}, {0o644, false}, {0o601, false}, {0o611, false}, {0o610, false}, {0o000, false}} {
		p := filepath.Join(dir, "python-"+tc.mode.String())
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, tc.mode); err != nil {
			t.Fatal(err)
		}
		_, err := resolveTrustedPathHops(p, trustedPathExecFile)
		if got := err == nil; got != tc.want {
			t.Errorf("resolveTrustedPathHops(%v, exec) accepted=%v (err %v), want %v", tc.mode, got, err, tc.want)
		}
	}
}
