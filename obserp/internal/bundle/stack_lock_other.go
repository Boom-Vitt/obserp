//go:build !darwin && !linux && !windows

package bundle

import (
	"errors"
	"os"
)

func lockStackFile(*os.File) error {
	return errors.New("native stack locking is unsupported on this platform")
}
