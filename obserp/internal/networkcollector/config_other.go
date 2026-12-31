//go:build !darwin && !linux && !windows

package networkcollector

import "os"

func openPrivateConfig(string) (*os.File, error) {
	return nil, errConfig
}
