package main

import (
	"errors"

	"golang.org/x/sys/unix"
)

// Only the two app directories already opened by the signed GUI are inherited
// as descriptors 3 and 4. The same atomic exchange restores the previous build.
func swapUpdateContents(checkOnly bool) error {
	for _, fd := range []int{3, 4} {
		var contents unix.Stat_t
		if err := unix.Fstatat(fd, "Contents", &contents, unix.AT_SYMLINK_NOFOLLOW); err != nil || contents.Mode&unix.S_IFMT != unix.S_IFDIR {
			return errors.New("expected a real Contents directory")
		}
		if err := unix.Faccessat(fd, ".", unix.W_OK|unix.X_OK, 0); err != nil {
			return err
		}
	}
	if checkOnly {
		return nil
	}
	return unix.RenameatxNp(3, "Contents", 4, "Contents", unix.RENAME_SWAP)
}
