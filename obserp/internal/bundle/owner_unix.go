//go:build !windows

package bundle

import (
	"os"
	"syscall"
)

func currentOwner(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid())
}

func hardenCreated(_ string) error      { return nil }
func privateMode(info os.FileInfo) bool { return info.Mode().Perm()&0o077 == 0 }

// O_NONBLOCK also prevents a replaced FIFO from stalling a credential read.
func openPrivateFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
