package datafactory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

var errStoreStorage = errors.New("Data Factory storage is linked, replaced, or inaccessible")

// locateStoreRoot resolves existing parent aliases (such as /var on macOS),
// preserving missing components for stores that are initialized on first use.
func locateStoreRoot(path string) (string, os.FileInfo, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		if !info.IsDir() {
			return "", nil, errStoreStorage
		}
		resolved, err := filepath.EvalSymlinks(path)
		return resolved, info, err
	case os.IsNotExist(err):
		for parent := filepath.Dir(path); parent != path; parent = filepath.Dir(parent) {
			resolved, err := filepath.EvalSymlinks(parent)
			if err == nil {
				if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
					return "", nil, errStoreStorage
				}
				rel, err := filepath.Rel(parent, path)
				return filepath.Join(resolved, rel), nil, err
			}
			if _, statErr := os.Lstat(parent); !os.IsNotExist(err) || !os.IsNotExist(statErr) {
				return "", nil, errStoreStorage
			}
			if filepath.Dir(parent) == parent {
				break
			}
		}
	}
	return "", nil, errStoreStorage
}

func (s *Store) checkedStorageRoot() (string, os.FileInfo, error) {
	s.storageRootMu.Lock()
	defer s.storageRootMu.Unlock()

	path, info, err := locateStoreRoot(s.Root)
	if s.storageRootErr != nil || err != nil || s.storageRoot != "" && path != s.storageRoot ||
		s.storageRootInfo != nil && (info == nil || !os.SameFile(s.storageRootInfo, info)) {
		return "", nil, errStoreStorage
	}
	if s.storageRootInfo == nil && info != nil {
		s.storageRoot, s.storageRootInfo = path, info
	}
	return path, info, nil
}

// CheckedRoot returns the canonical root after checking its stored identity.
func (s *Store) CheckedRoot() (string, error) {
	root, _, err := s.checkedStorageRoot()
	return root, err
}

func (s *Store) ensureStorageRoot() (string, error) {
	path, info, err := s.checkedStorageRoot()
	if err != nil || info != nil {
		return path, err
	}
	if err := phiguard.MkdirAll(path, "", 0o700); err != nil {
		return "", errStoreStorage
	}
	checked, info, err := s.checkedStorageRoot()
	if err != nil || checked != path || info == nil {
		return "", errStoreStorage
	}
	return checked, nil
}

func (s *Store) openStorageRoot() (*os.Root, error) {
	path, info, err := s.checkedStorageRoot()
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, errStoreStorage
	}
	current, err := root.Stat(".")
	if err != nil || !os.SameFile(info, current) {
		root.Close()
		return nil, errStoreStorage
	}
	return root, nil
}

func storagePathInfo(root *os.Root, name string, directory bool) (os.FileInfo, error) {
	if !filepath.IsLocal(name) {
		return nil, errStoreStorage
	}
	if parent := filepath.Dir(name); parent != "." {
		if _, err := storagePathInfo(root, parent, true); err != nil {
			return nil, err
		}
	}
	info, err := root.Lstat(name)
	switch {
	case os.IsNotExist(err):
		return nil, os.ErrNotExist
	case err != nil:
		return nil, errStoreStorage
	case directory && !info.IsDir(), !directory && !info.Mode().IsRegular():
		return nil, errStoreStorage
	default:
		return info, nil
	}
}

func openStoragePath(root *os.Root, name string, expected os.FileInfo) (*os.File, error) {
	for range 4 {
		info, err := storagePathInfo(root, name, false)
		if err != nil {
			return nil, err
		}
		if expected != nil && !os.SameFile(expected, info) {
			break
		}
		f, err := root.Open(name)
		if err != nil {
			break
		}
		current, err := f.Stat()
		if err == nil && os.SameFile(info, current) && singleStorageLink("", f, current) {
			return f, nil
		}
		f.Close()
		if err != nil || expected != nil {
			break
		}
		// A concurrent atomic save may have replaced the checked name before
		// the descriptor was validated. A link on an unchanged name is refused.
		named, err := storagePathInfo(root, name, false)
		if err != nil || os.SameFile(info, named) {
			break
		}
	}
	return nil, errStoreStorage
}

func (s *Store) openStoredFile(path string) (*os.File, error) {
	name, err := filepath.Rel(s.Root, path)
	if err != nil {
		return nil, errStoreStorage
	}
	root, err := s.openStorageRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openStoragePath(root, name, nil)
}

func openStorageDir(root *os.Root, name string, expected os.FileInfo) (*os.Root, error) {
	info, err := storagePathInfo(root, name, true)
	if err != nil {
		return nil, err
	}
	if expected != nil && !os.SameFile(expected, info) {
		return nil, errStoreStorage
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, errStoreStorage
	}
	current, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, current) {
		dir.Close()
		return nil, errStoreStorage
	}
	return dir, nil
}

func readStorageDir(dir *os.Root) ([]os.DirEntry, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, errStoreStorage
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, errStoreStorage
	}
	return entries, nil
}

// listStorageDir records each file and its parent so a later open or removal can verify both.
func listStorageDir(dir *os.Root, path, suffix string, excluded []string, skipSymlinks bool) ([]fileWithMTime, error) {
	entries, err := readStorageDir(dir)
	if err != nil {
		return nil, err
	}
	parent, err := dir.Stat(".")
	if err != nil {
		return nil, errStoreStorage
	}
	var files []fileWithMTime
	var scanErr error
	for _, entry := range entries {
		name := entry.Name()
		actual := filepath.Join(dir.Name(), name)
		if entry.IsDir() || !strings.HasSuffix(name, suffix) || IsExcluded(actual, excluded) ||
			skipSymlinks && entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := storagePathInfo(dir, name, false)
		if err != nil || !singleStorageLink(actual, nil, info) {
			scanErr = errStoreStorage
			continue
		}
		files = append(files, fileWithMTime{
			path: filepath.Join(path, name), mtime: info.ModTime().UnixNano(), info: info, parent: parent,
		})
	}
	return files, scanErr
}

func (s *Store) openStoredParent(path string, expected os.FileInfo) (*os.Root, error) {
	name, err := filepath.Rel(s.Root, path)
	if err != nil || !filepath.IsLocal(name) {
		return nil, errStoreStorage
	}
	root, err := s.openStorageRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openStorageDir(root, filepath.Dir(name), expected)
}

func (s *Store) openListedStorageFile(file fileWithMTime) (*os.File, error) {
	dir, err := s.openStoredParent(file.path, file.parent)
	if err != nil {
		return nil, errStoreStorage
	}
	defer dir.Close()
	f, err := openStoragePath(dir, filepath.Base(file.path), file.info)
	if err != nil {
		return nil, errStoreStorage
	}
	return f, nil
}

// removeStoredFile removes a checked name within its parent directory. A name
// observed in a listing must still identify the same file at removal time.
func (s *Store) removeStoredFile(file fileWithMTime) error {
	dir, err := s.openStoredParent(file.path, file.parent)
	if os.IsNotExist(err) && file.info == nil {
		return nil
	}
	if err != nil {
		return errStoreStorage
	}
	defer dir.Close()
	name := filepath.Base(file.path)
	info, err := storagePathInfo(dir, name, false)
	if os.IsNotExist(err) && file.info == nil {
		return nil
	}
	if err != nil || file.info != nil && !os.SameFile(file.info, info) ||
		!singleStorageLink(filepath.Join(dir.Name(), name), nil, info) {
		return errStoreStorage
	}
	if err := dir.Remove(name); err != nil {
		return errStoreStorage
	}
	return nil
}

// checkGraphFiles inspects the database and SQLite's fixed sidecar paths without
// opening them on Unix, where closing a second descriptor can release locks.
func checkGraphFiles(dbPath string) (os.FileInfo, error) {
	var database os.FileInfo
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		path := dbPath + suffix
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !singleStorageLink(path, nil, info) {
			return nil, errStoreStorage
		}
		if suffix == "" {
			database = info
		}
	}
	return database, nil
}

func (s *Store) checkOpenGraphStorage(expected os.FileInfo) error {
	root, _, err := s.checkedStorageRoot()
	if err != nil {
		return errStoreStorage
	}
	info, err := checkGraphFiles(filepath.Join(root, filepath.Base(s.GraphDBFile())))
	if err != nil || info == nil || !os.SameFile(expected, info) {
		return errStoreStorage
	}
	return nil
}
