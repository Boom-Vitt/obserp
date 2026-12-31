//go:build !windows

package cas

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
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
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		mu.Unlock()
		return nil, fmt.Errorf("cas: acquire flock: %w", err)
	}
	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
		mu.Unlock()
	}, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
