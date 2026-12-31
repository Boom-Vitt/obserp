//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// detachSession gives cmd its own session: a kill of the test's process group spares it.
func detachSession(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
