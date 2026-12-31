//go:build !darwin && !windows && !linux

package update

import "context"

func canApply() bool { return false }

func defaultApply(context.Context, string, string, string) error {
	return ErrDeferred
}
