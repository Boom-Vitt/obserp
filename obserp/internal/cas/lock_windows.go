//go:build windows

package cas

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
)

var repoLocks sync.Map // canonical lock path -> *sync.Mutex

func lockRepo(repoDir string) (func(), error) {
	lockPath, err := filepath.Abs(filepath.Join(repoDir, ".cas.lock"))
	if err != nil {
		return nil, err
	}
	val, _ := repoLocks.LoadOrStore(lockPath, &sync.Mutex{})
	mu := val.(*sync.Mutex)
	mu.Lock()

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		mu.Unlock()
		return nil, fmt.Errorf("cas: open lock file: %w", err)
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		mu.Unlock()
		return nil, fmt.Errorf("cas: acquire file lock: %w", err)
	}
	return func() {
		var uol windows.Overlapped
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &uol)
		_ = f.Close()
		mu.Unlock()
	}, nil
}

func syncDir(string) error {
	// Windows does not support fsync on directory handles.
	return nil
}
