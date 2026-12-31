//go:build darwin || linux

package bundle

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockStackFile(file *os.File) error { return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
