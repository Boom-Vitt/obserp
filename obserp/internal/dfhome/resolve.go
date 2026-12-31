// Package dfhome selects a Data Factory store without creating or opening it.
package dfhome

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

type Options struct {
	Explicit string // DATA_FACTORY_HOME or the caller's equivalent override
	Home     string // the current user's home, required for default selection

	// ExplicitOnly validates a launcher override without selecting a default.
	ExplicitOnly bool

	// CreateExplicit allows a programmatic root to be initialized by its
	// caller after validation. Operator overrides must already exist.
	CreateExplicit bool

	// CheckRoot is required. The caller checks each candidate against protected
	// storage using canonical paths, including when the candidate is missing.
	CheckRoot func(path string) error

	// VerifyLegacy is optional. It returns true only with positive read-only
	// evidence linking the root to the caller's expected workspace. Evidence
	// must be obtained without opening a foreign database or changing trust.
	VerifyLegacy func(path string) (bool, error)
}

// Resolve prefers an explicit directory, then the established Obserp default,
// then a verified legacy directory. A fresh default is returned uncreated.
func Resolve(opts Options) (string, error) {
	if opts.CheckRoot == nil {
		return "", errors.New("Data Factory requires a protected storage check")
	}
	explicit := strings.TrimFunc(opts.Explicit, func(r rune) bool {
		return r == '\t' || unicode.IsSpace(r) && !unicode.IsControl(r)
	})
	if strings.ContainsFunc(explicit, unicode.IsControl) {
		return "", errors.New("DATA_FACTORY_HOME contains a control character")
	}
	if explicit == "" && opts.ExplicitOnly {
		return "", nil
	}
	var home string
	if opts.Home != "" || explicit == "" {
		var err error
		home, err = absoluteDirectoryPath(opts.Home)
		if err != nil {
			return "", fmt.Errorf("Data Factory user home: %w", err)
		}
		if err := searchableDirectory(home); err != nil {
			return "", fmt.Errorf("Data Factory user home: %w", err)
		}
	}
	if explicit != "" {
		path, err := existingExplicitRoot(explicit)
		if opts.CreateExplicit && errors.Is(err, fs.ErrNotExist) {
			path, err = absoluteDirectoryPath(explicit)
			if err == nil {
				_, err = checkRoot(path, opts.CheckRoot)
			}
		} else if err == nil {
			err = opts.CheckRoot(path)
		}
		if err != nil {
			return "", fmt.Errorf("DATA_FACTORY_HOME: %w", withoutPath(err))
		}
		return path, nil
	}

	dedicated := filepath.Join(home, ".local", "share", "obserp", "data-factory")
	exists, err := checkRoot(dedicated, opts.CheckRoot)
	if err != nil {
		return "", fmt.Errorf("Obserp Data Factory directory: %w", err)
	}
	if exists || opts.VerifyLegacy == nil {
		return dedicated, nil
	}

	legacy := filepath.Join(home, ".data-factory")
	exists, err = checkRoot(legacy, opts.CheckRoot)
	if err != nil {
		return "", fmt.Errorf("legacy Data Factory directory: %w", err)
	}
	if exists {
		verified, err := opts.VerifyLegacy(legacy)
		if err != nil {
			return "", fmt.Errorf("verify legacy Data Factory directory: %w", err)
		}
		if verified {
			return legacy, nil
		}
	}
	return dedicated, nil
}

func existingExplicitRoot(raw string) (string, error) {
	clean := filepath.Clean(raw)
	if !filepath.IsAbs(raw) || clean != strings.TrimSpace(clean) || filepath.Dir(clean) == clean {
		return "", errors.New("expected an absolute directory path")
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("expected a directory without a terminal symlink")
	}
	if clean != raw {
		// Keep the launcher's normalization contract. Check the original path,
		// stripping trailing dots and separators so Lstat still sees a final link.
		end := len(raw)
		for rootLen := len(filepath.VolumeName(raw)) + 1; end > rootLen; end-- {
			last := raw[end-1]
			if !os.IsPathSeparator(last) && !(last == '.' && os.IsPathSeparator(raw[end-2])) {
				break
			}
		}
		original, err := os.Lstat(raw[:end])
		if err != nil || !os.SameFile(info, original) {
			return "", errors.New("directory changed during path normalization")
		}
	}
	accessible, err := statSearchableDirectory(clean)
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, accessible) {
		return "", errors.New("directory changed during validation")
	}
	return clean, nil
}

func absoluteDirectoryPath(path string) (string, error) {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(path) || path != strings.TrimSpace(path) || clean != strings.TrimSpace(clean) ||
		filepath.Dir(clean) == clean || strings.ContainsFunc(path, unicode.IsControl) {
		return "", errors.New("expected an absolute directory path")
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == ".." {
			return "", errors.New("directory path contains traversal")
		}
	}
	return clean, nil
}

func checkRoot(path string, check func(string) error) (bool, error) {
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) && filepath.Dir(current) != current {
			continue
		}
		if err != nil {
			return false, withoutPath(err)
		}
		if current == path && !info.IsDir() {
			return false, errors.New("expected a directory without a terminal symlink")
		}
		// Check the nearest existing ancestor too. An ENOENT below a dangling
		// symlink must not be mistaken for a fresh directory.
		if err := searchableDirectory(current); err != nil {
			return false, err
		}
		return current == path, withoutPath(check(path))
	}
}

func searchableDirectory(path string) error {
	_, err := statSearchableDirectory(path)
	return withoutPath(err)
}

func statSearchableDirectory(path string) (fs.FileInfo, error) {
	// Keep the dot component when asking the OS to check search access.
	sep := string(filepath.Separator)
	return os.Stat(strings.TrimSuffix(path, sep) + sep + ".")
}

func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
