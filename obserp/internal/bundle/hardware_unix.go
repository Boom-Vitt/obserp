//go:build darwin || linux

package bundle

import "golang.org/x/sys/unix"

func freeDiskGB(path string) float64 {
	var stat unix.Statfs_t
	if unix.Statfs(path, &stat) != nil {
		return 0
	}
	return float64(stat.Bavail) * float64(stat.Bsize) / gib
}
