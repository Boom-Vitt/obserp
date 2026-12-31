package main

import (
	"context"
	"os"
	"os/exec"
	"syscall"
)

// The worker holds the existing stack lease and ownership handles. Its sole pipe
// writer is the foreground CLI, so SIGKILL and ordinary shutdown both deliver EOF.
func superviseServe(ctx context.Context, exe string) error {
	cmd := exec.Command(exe, "--serve-owned")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer pipe.Close()
	stop := context.AfterFunc(ctx, func() { _ = pipe.Close() })
	defer stop()
	return cmd.Run()
}
