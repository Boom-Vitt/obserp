package bundle

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// NeedsUpgrade reports an owned PostgreSQL cluster from an older release: it exists but has not been secured yet.
func NeedsUpgrade(data string) bool {
	if _, err := os.Stat(filepath.Join(data, "PG_VERSION")); err != nil {
		return false
	}
	return !isSecureCluster(data)
}

// BackupBeforeUpgrade copies the stopped data directory to <data parent>/backups/before-upgrade-<time>/pg and
// verifies the file count and byte total. It never modifies the source and refuses a live postmaster.
func BackupBeforeUpgrade(data string, now time.Time) (string, error) {
	if !safeDataDir(data) {
		return "", errors.New("backup requires an absolute owned data directory")
	}
	if body, err := readBundleFile(data, "postmaster.pid"); err == nil {
		first, _, _ := strings.Cut(string(body), "\n")
		if pid, _ := strconv.Atoi(strings.TrimSpace(first)); processAlive(pid) {
			return "", errors.New("the PostgreSQL service is still running; close the other obserp window first")
		}
	}
	dest := filepath.Join(filepath.Dir(data), "backups", "before-upgrade-"+now.UTC().Format("20060102-150405"), "pg")
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return "", err
	}
	if _, err := os.Stat(dest); err == nil {
		return "", errors.New("backup folder already exists")
	}
	files, bytes, err := copyTree(data, dest)
	if err != nil {
		_ = os.RemoveAll(filepath.Dir(dest))
		return "", err
	}
	gotFiles, gotBytes, err := measureTree(dest)
	if err != nil || gotFiles != files || gotBytes != bytes {
		_ = os.RemoveAll(filepath.Dir(dest))
		return "", errors.New("backup verification failed; nothing was changed")
	}
	return dest, nil
}

func copyTree(src, dst string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(src, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			files++
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			if filepath.Base(path) == "postmaster.pid" || strings.HasSuffix(path, ".s.PGSQL.54329") {
				return nil
			}
			in, err := os.Open(path)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
			if err != nil {
				return err
			}
			n, err := io.Copy(out, in)
			if err == nil {
				err = out.Sync()
			}
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			files++
			bytes += n
			return err
		default:
			return nil // sockets and other runtime files are not data
		}
	})
	return files, bytes, err
}

func measureTree(root string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			files++
		} else if info.Mode().IsRegular() {
			files++
			bytes += info.Size()
		}
		return nil
	})
	return
}
