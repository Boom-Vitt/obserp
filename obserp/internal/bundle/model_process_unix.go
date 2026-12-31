//go:build darwin || linux

package bundle

import (
	"os/exec"
	"sync"
	"syscall"
)

func prepareModelProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func modelProcessLifecycle(cmd *exec.Cmd) (func() error, func()) {
	var mu sync.Mutex
	reaped := false
	kill := func() {
		mu.Lock()
		defer mu.Unlock()
		if !reaped {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	wait := func() error {
		// Keep the leader unreaped so its group ID cannot be reused before cleanup.
		_ = waitModelExit(cmd.Process.Pid)
		mu.Lock()
		defer mu.Unlock()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		err := cmd.Wait()
		reaped = true
		return err
	}
	return wait, kill
}
