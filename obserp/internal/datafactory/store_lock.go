package datafactory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

var (
	storeRootLockMu sync.Mutex
	storeRootLocks  = make(map[string]*sync.Mutex)
)

func canonicalStoreLockKey(root string) string {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		abs = filepath.Clean(trimmed)
	}
	if resolved, rErr := filepath.EvalSymlinks(abs); rErr == nil {
		return filepath.Clean(resolved)
	}
	parent := filepath.Dir(abs)
	if resolvedParent, rErr := filepath.EvalSymlinks(parent); rErr == nil {
		return filepath.Clean(filepath.Join(resolvedParent, filepath.Base(abs)))
	}
	return filepath.Clean(abs)
}

func storeRootMutex(root string) *sync.Mutex {
	key := canonicalStoreLockKey(root)
	storeRootLockMu.Lock()
	defer storeRootLockMu.Unlock()
	m, ok := storeRootLocks[key]
	if !ok {
		m = &sync.Mutex{}
		storeRootLocks[key] = m
	}
	return m
}

// lockStore serializes policy mutations, pruning, and graph commits across all Store handles
// in this process (via canonical root mutex) and across OS processes (via .store.lock).
// Lock order is strictly lockStore -> s.mu -> s.graphMu -> SQLite tx.
func (s *Store) lockStore() (func(), error) {
	if s == nil || strings.TrimSpace(s.Root) == "" {
		return nil, errors.New("store root is required")
	}
	rm := storeRootMutex(s.Root)
	rm.Lock()

	privateRoot, err := s.ensurePrivateDir()
	if err != nil {
		rm.Unlock()
		return nil, err
	}
	lockPath := filepath.Join(privateRoot, ".store.lock")
	if err := ensureNotSymlinkFile(lockPath); err != nil {
		rm.Unlock()
		return nil, err
	}
	f, err := phiguard.OpenFile(privateRoot, ".store.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		rm.Unlock()
		return nil, err
	}
	if err := lockFileExclusive(f); err != nil {
		_ = f.Close()
		rm.Unlock()
		return nil, err
	}
	return func() {
		_ = unlockFileExclusive(f)
		_ = f.Close()
		rm.Unlock()
	}, nil
}
