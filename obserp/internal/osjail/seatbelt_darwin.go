//go:build darwin

package osjail

import (
	"context"
	"os/exec"
)

const macSandboxExec = "/usr/bin/sandbox-exec"

func wrapCommand(ctx context.Context, p Policy, name string, args ...string) (*exec.Cmd, error) {
	sbpl, err := RenderSeatbeltSBPL(p)
	if err != nil {
		return nil, err
	}
	argv := make([]string, 0, 3+len(args))
	argv = append(argv, "-p", sbpl, "--", name)
	argv = append(argv, args...)
	return exec.CommandContext(ctx, macSandboxExec, argv...), nil
}
