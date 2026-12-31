package bundle

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/dfhome"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// canonicalPath resolves an existing ancestor before joining missing leaves.
// This keeps a fresh profile canonical on macOS (/var -> /private/var), without
// creating it or accepting a broken symlink as a future data directory.
func canonicalPath(value string) (string, error) {
	path, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("native profile contains an unresolved symlink")
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		missing = append(missing, filepath.Base(path))
		path = parent
	}
}

// ResolveDataFactoryHome selects a root without creating or opening a store.
// An explicit override may select an operator-verified legacy root. No caller
// here has the provenance and writer coordination for automatic legacy use.
func ResolveDataFactoryHome(home, explicit string, pgDirs ...string) (string, error) {
	return resolveDataFactoryHome(home, explicit, false, pgDirs...)
}

func resolveDataFactoryHome(home, explicit string, explicitOnly bool, pgDirs ...string) (string, error) {
	return resolveDataFactoryRoot(dfhome.Options{Home: home, Explicit: explicit, ExplicitOnly: explicitOnly}, pgDirs)
}

// ResolveConfiguredDataFactoryDir validates an internal startup override,
// which may be created on first use.
func ResolveConfiguredDataFactoryDir(home, dir string, pgDirs ...string) (string, error) {
	return resolveDataFactoryRoot(dfhome.Options{Home: home, Explicit: dir, CreateExplicit: true}, pgDirs)
}

func resolveDataFactoryRoot(opts dfhome.Options, pgDirs []string) (string, error) {
	opts.CheckRoot = func(path string) error {
		return checkDataFactoryRoot(path, opts.Home, strings.TrimSpace(opts.Explicit) != "", pgDirs)
	}
	return dfhome.Resolve(opts)
}

func checkDataFactoryRoot(path, home string, explicit bool, pgDirs []string) error {
	if !filepath.IsAbs(home) {
		return errors.New("cannot identify the user home for Data Factory protection")
	}
	physicalHome, err := canonicalPath(home)
	if err != nil {
		return errors.New("cannot resolve the user home for Data Factory protection")
	}
	physical, err := canonicalPath(path)
	if err != nil {
		return errors.New("cannot resolve the Data Factory directory")
	}
	location, err := locateStorage(physical)
	if err != nil {
		return errors.New("cannot inspect the Data Factory directory")
	}
	dedicated := filepath.Join(physicalHome, ".local", "share", "obserp", "data-factory")
	if !explicit && physical != dedicated {
		return errors.New("Obserp Data Factory default has a redirected parent")
	}

	legacy := filepath.Join(physicalHome, ".data-factory")
	legacyTarget, err := canonicalPath(legacy)
	if err != nil {
		return errors.New("cannot resolve legacy Data Factory protection")
	}
	directLegacy := explicit && (path == legacy || path == filepath.Join(home, ".data-factory"))
	if !directLegacy {
		overlap, err := location.overlaps(legacyTarget)
		if err != nil {
			return errors.New("cannot inspect legacy Data Factory protection")
		}
		if overlap || pathsOverlap(path, filepath.Join(home, ".data-factory")) {
			return errors.New("Data Factory directory overlaps the legacy store")
		}
	}

	// Check the native default even when an operator uses a different profile.
	share := filepath.Join(home, ".local", "share")
	for _, pg := range pgDirs {
		if pg = strings.TrimSpace(pg); pg != "" && !safeDataDir(pg) {
			return errors.New("invalid PostgreSQL directory for Data Factory protection")
		}
	}
	// Inferred paths are metadata checks. Their HOME need not be safe to
	// interpolate into pg_ctl's shell command.
	for _, pg := range append([]string{
		filepath.Join(share, "boombignose", "pg"),
		filepath.Join(share, "boombignose-dev", "pg"),
		filepath.Join(share, "obserp", "pg"),
	}, pgDirs...) {
		if pg = strings.TrimSpace(pg); pg == "" {
			continue
		}
		cluster, err := canonicalPath(pg)
		if err != nil {
			return errors.New("cannot resolve PostgreSQL directory for Data Factory protection")
		}
		for _, protected := range []string{
			pg, cluster, secretsDir(pg), secretsDir(cluster),
			filepath.Join(filepath.Dir(pg), "backups"), filepath.Join(filepath.Dir(cluster), "backups"),
		} {
			target, err := canonicalPath(protected)
			if err != nil {
				return errors.New("cannot resolve PostgreSQL or backup storage for Data Factory protection")
			}
			overlap, err := location.overlaps(target)
			if err != nil {
				return errors.New("cannot inspect PostgreSQL or backup storage for Data Factory protection")
			}
			if overlap || pathsOverlap(path, protected) {
				return errors.New("Data Factory directory overlaps PostgreSQL or backup storage")
			}
		}
	}
	// A cluster can be outside both the default and operator-configured paths.
	// Check only metadata, including when the proposed Data Factory leaf is new.
	for dir := physical; filepath.Dir(dir) != dir; dir = filepath.Dir(dir) {
		if backupStorageName.MatchString(filepath.Base(dir)) {
			return errors.New("Data Factory directory is inside backup storage")
		}
		if _, err := os.Lstat(filepath.Join(dir, "PG_VERSION")); !os.IsNotExist(err) {
			return errors.New("Data Factory directory is in a PostgreSQL cluster or cannot be checked")
		}
	}
	allowExternalAssets := explicit && normalizedPath(physical) != normalizedPath(dedicated)
	if allowExternalAssets {
		// An alternate spelling of the dedicated directory keeps its checks.
		if info, err := os.Lstat(dedicated); err == nil && os.SameFile(info, location.ancestors[0].info) {
			allowExternalAssets = false
		}
	}
	return checkDataFactoryContents(physical, allowExternalAssets)
}

// Named backup directories outside a configured profile also get the native
// backup-name check. Unicode case folding includes spellings such as long s.
var backupStorageName = regexp.MustCompile(`(?i)(^backups$|-backups$|-backup-)`)

// Check mutable store data without reading file contents or walking linked
// directories. Runtime and model assets have their own use-time validation.
func checkDataFactoryContents(root string, allowExternalAssets bool) error {
	errLinked := errors.New("Obserp Data Factory store contains linked storage")
	errInspect := errors.New("cannot inspect Obserp Data Factory storage")
	dirs := []string{"sessions", "media", "ocr", "knowledge", "roles"}
	names := dirs
	if allowExternalAssets {
		// Check the actual paths used by datafactory's store, lock, report
		// and SQLite writers before allowing any root-level asset links.
		names = append(names,
			"exclude.txt", "trusted_mlx_models.txt", "trusted_mlx_runtime.txt", "mcp_clients.txt",
			"profile.json", "version", "train.jsonl", "train_briefs.jsonl", ".store.lock",
			"advisor_report.json", "benchmark_report.json", "benchmark_report.shared.json",
			"graph_vector.db", "graph_vector.db-wal", "graph_vector.db-shm", "graph_vector.db-journal",
		)
	}
	var subtrees []fs.FileInfo
	for _, name := range names {
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return errInspect
		}
		if info.IsDir() {
			if slices.Contains(dirs, name) {
				subtrees = append(subtrees, info)
			}
		} else if allowExternalAssets && (!info.Mode().IsRegular() || !isSingleLink(path, info)) {
			return errLinked
		}
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return errInspect
		}
		if path == root {
			if !entry.IsDir() {
				return errLinked
			}
			return nil
		}
		var modelAsset, venvAsset bool
		if filepath.Dir(path) == root {
			name := strings.ToLower(entry.Name())
			if entry.IsDir() {
				if slices.Contains(dirs, name) {
					return nil
				}
				// The filesystem may resolve a literal mutable path to an entry
				// with a different spelling. Match the entry before pruning.
				info, err := entry.Info()
				if errors.Is(err, fs.ErrNotExist) {
					return filepath.SkipDir
				}
				if err != nil {
					return errInspect
				}
				for _, subtree := range subtrees {
					if os.SameFile(info, subtree) {
						return nil
					}
				}
				return filepath.SkipDir
			}
			if name == "mlx-venv" || strings.HasPrefix(name, "mlx-venv-") {
				return nil
			}
			if allowExternalAssets {
				modelAsset = filepath.Ext(name) == ".gguf" && entry.Type().IsRegular()
				venvAsset = name == ".venv" && entry.Type()&fs.ModeSymlink != 0
			}
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() && !venvAsset {
			return errLinked
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return errInspect
		}
		if modelAsset && info.Mode().IsRegular() {
			return nil
		}
		if venvAsset && info.Mode()&fs.ModeSymlink != 0 {
			if target, err := os.Stat(path); err == nil && target.IsDir() {
				return nil
			}
		}
		if !info.Mode().IsRegular() || !isSingleLink(path, info) {
			return errLinked
		}
		return nil
	})
}

type storageAncestor struct {
	path string
	info fs.FileInfo
}

type storageLocation struct {
	path      string
	ancestors []storageAncestor
}

// locateStorage receives a canonical path, which may have missing leaves.
// Nearest existing ancestors come first.
func locateStorage(path string) (storageLocation, error) {
	location := storageLocation{path: path}
	for dir := path; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		switch {
		case err == nil:
			location.ancestors = append(location.ancestors, storageAncestor{path: dir, info: info})
		case !errors.Is(err, fs.ErrNotExist):
			return storageLocation{}, err
		}
		if filepath.Dir(dir) == dir {
			if len(location.ancestors) == 0 {
				return storageLocation{}, fs.ErrNotExist
			}
			return location, nil
		}
	}
}

func (a storageLocation) overlaps(path string) (bool, error) {
	if pathsOverlap(a.path, path) {
		return true, nil
	}
	b, err := locateStorage(path)
	if err != nil {
		return false, err
	}
	return a.contains(b) || b.contains(a), nil
}

func (a storageLocation) contains(b storageLocation) bool {
	anchor := a.ancestors[0]
	suffix := strings.TrimPrefix(a.path[len(anchor.path):], string(filepath.Separator))
	for _, ancestor := range b.ancestors {
		if os.SameFile(anchor.info, ancestor.info) {
			// Compare from the spelling of the same physical directory in b.
			rebased := filepath.Join(ancestor.path, suffix)
			if suffix != "" && b.path != b.ancestors[0].path {
				// Future leaves have no identity yet. Fold their spellings
				// conservatively before either location can be created.
				fold := cases.Fold()
				return pathContains(fold.String(rebased), fold.String(b.path))
			}
			return pathContains(rebased, b.path)
		}
	}
	return false
}

func pathsOverlap(a, b string) bool {
	return pathContains(a, b) || pathContains(b, a)
}

func pathContains(parent, path string) bool {
	parent, path = normalizedPath(parent), normalizedPath(path)
	sep := string(filepath.Separator)
	return parent == path || strings.HasPrefix(path, strings.TrimSuffix(parent, sep)+sep)
}

func normalizedPath(path string) string {
	// EvalSymlinks can preserve a caller's Unicode spelling even when macOS
	// resolves both spellings to the same directory.
	return norm.NFC.String(strings.ToLower(filepath.Clean(path)))
}
