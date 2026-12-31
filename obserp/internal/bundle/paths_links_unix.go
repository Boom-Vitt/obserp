//go:build !windows

package bundle

import (
	"os"
	"syscall"
)

func isSingleLink(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
