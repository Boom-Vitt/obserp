//go:build !windows

package datafactory

import (
	"os"
	"syscall"
)

func singleStorageLink(_ string, _ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
