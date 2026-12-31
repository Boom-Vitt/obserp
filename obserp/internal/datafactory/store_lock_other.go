//go:build !darwin && !linux && !windows

package datafactory

import "os"

func lockFileExclusive(*os.File) error { return nil }

func unlockFileExclusive(*os.File) error { return nil }
