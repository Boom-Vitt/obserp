//go:build !darwin && !linux && !windows

package osjail

import (
	"context"
	"os/exec"
)

func wrapCommand(context.Context, Policy, string, ...string) (*exec.Cmd, error) {
	return nil, ErrUnsupportedPlatform
}
