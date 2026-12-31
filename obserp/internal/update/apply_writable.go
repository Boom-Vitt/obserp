//go:build linux || windows

package update

import (
	"errors"
	"os"
)

// writable proves dir accepts new files, so a read-only install fails before the app quits.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".obserp-write-test-*")
	if err != nil {
		return errors.New("install folder is not writable")
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}
