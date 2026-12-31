//go:build !darwin && !linux && !windows

package networkcollector

import (
	"context"
	"time"
)

func collectNative(context.Context) (Report, error) {
	_ = time.Now()
	return Report{}, errSnapshot
}
