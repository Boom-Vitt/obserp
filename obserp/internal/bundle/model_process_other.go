//go:build !darwin && !linux

package bundle

import "os/exec"

func prepareModelProcess(*exec.Cmd) {}

func modelProcessLifecycle(cmd *exec.Cmd) (func() error, func()) {
	return cmd.Wait, func() { _ = cmd.Process.Kill() }
}
