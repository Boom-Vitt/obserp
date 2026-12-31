package bundle

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// MaxSlimBundleBytes is the strict 365 MiB ceiling for the unbundled obserpd slim runtime tree
	// (obserpd + PostgreSQL 16 + audio helpers, minus Node/Next/PostgREST/GoTrue).
	MaxSlimBundleBytes int64 = 365 * 1024 * 1024
	// LegacyBaselineBytes reflects the 1.40 GB un-slimmed legacy installer footprint baseline.
	LegacyBaselineBytes int64 = 1400 * 1024 * 1024
)

var (
	// ErrLegacyRuntimePresent fails closed if Node.js, Next.js erp/, PostgREST, or Supabase Auth remain in a slim bundle.
	ErrLegacyRuntimePresent = errors.New("slim bundle must not contain legacy node, erp, postgrest, or auth runtimes")
	// ErrBudgetExceeded fails when total slim bundle size exceeds MaxSlimBundleBytes.
	ErrBudgetExceeded = errors.New("slim bundle exceeded byte budget")
	// ErrSlimIncomplete indicates missing obserpd kernel binary or PostgreSQL runtime binaries.
	ErrSlimIncomplete = errors.New("slim bundle is missing required kernel or postgres components")
)

// SlimLayout describes a runtime-diet native obserpd portable directory.
type SlimLayout struct {
	Root         string
	KernelBinary string
	Postgres     string
	Audio        string
}

// SlimReport records verified component byte totals and savings relative to the legacy baseline.
type SlimReport struct {
	Layout         SlimLayout
	TotalBytes     int64
	BudgetBytes    int64
	SavedBytes     int64
	ComponentBytes map[string]int64
}

var legacyForbiddenEntries = []string{
	"node",
	"node.exe",
	"erp",
	"postgrest",
	"auth",
}

// DiscoverSlim validates a slim runtime directory without Node.js, Next.js erp/, PostgREST, or GoTrue.
func DiscoverSlim(root string) (SlimLayout, error) {
	if strings.TrimSpace(root) == "" {
		return SlimLayout{}, ErrSlimIncomplete
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return SlimLayout{}, ErrSlimIncomplete
	}

	for _, forbidden := range legacyForbiddenEntries {
		if _, statErr := os.Stat(filepath.Join(absRoot, forbidden)); statErr == nil {
			return SlimLayout{}, ErrLegacyRuntimePresent
		}
	}

	var kernelBin string
	for _, candidate := range []string{exeName("obserpd"), exeName("obserp")} {
		p := filepath.Join(absRoot, candidate)
		info, statErr := os.Stat(p)
		if statErr == nil && !info.IsDir() && info.Size() > 0 {
			kernelBin = p
			break
		}
	}
	if kernelBin == "" {
		return SlimLayout{}, ErrSlimIncomplete
	}

	pgBinDir := filepath.Join(absRoot, "postgres", "bin")
	requiredPG := []string{"postgres", "initdb", "pg_ctl", "psql", "pg_dump", "pg_restore"}
	for _, tool := range requiredPG {
		p := filepath.Join(pgBinDir, exeName(tool))
		info, statErr := os.Stat(p)
		if statErr != nil || info.IsDir() || info.Size() == 0 {
			return SlimLayout{}, ErrSlimIncomplete
		}
	}

	layout := SlimLayout{
		Root:         absRoot,
		KernelBinary: kernelBin,
		Postgres:     filepath.Join(pgBinDir, exeName("postgres")),
	}
	for _, audioBin := range []string{"whisper-cli", "sherpa-onnx"} {
		p := filepath.Join(absRoot, "audio", exeName(audioBin))
		if info, statErr := os.Stat(p); statErr == nil && !info.IsDir() && info.Size() > 0 {
			layout.Audio = filepath.Join(absRoot, "audio")
			break
		}
	}
	return layout, nil
}

// ValidateSlimBundle verifies DiscoverSlim and enforces the maxBytes total disk budget.
func ValidateSlimBundle(root string, maxBytes int64) (SlimReport, error) {
	if maxBytes <= 0 {
		maxBytes = MaxSlimBundleBytes
	}
	layout, err := DiscoverSlim(root)
	if err != nil {
		return SlimReport{}, err
	}

	components := make(map[string]int64)
	var total int64
	walkErr := filepath.WalkDir(layout.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		size := info.Size()
		total += size
		rel, _ := filepath.Rel(layout.Root, path)
		top := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
		components[top] += size
		return nil
	})
	if walkErr != nil {
		return SlimReport{}, walkErr
	}
	if total > maxBytes {
		return SlimReport{
			Layout:         layout,
			TotalBytes:     total,
			BudgetBytes:    maxBytes,
			ComponentBytes: components,
		}, ErrBudgetExceeded
	}
	return SlimReport{
		Layout:         layout,
		TotalBytes:     total,
		BudgetBytes:    maxBytes,
		SavedBytes:     LegacyBaselineBytes - total,
		ComponentBytes: components,
	}, nil
}

// EnsureSlimDatabase ensures local secrets, bootstrap roles, slim auth tables,
// and all ERP SQL migrations are applied to dataDir for a slim obserpd bundle.
func EnsureSlimDatabase(ctx context.Context, layout Layout, dataDir string) error {
	return ensureSlimDatabase(ctx, layout, dataDir)
}

func ensureSlimDatabase(ctx context.Context, layout Layout, dataDir string) error {
	if _, err := ensureLocalKeys(dataDir); err != nil {
		return err
	}
	for _, stmt := range authBootstrapSQL() {
		if _, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", stmt); err != nil {
			return fmt.Errorf("auth bootstrap: %w", err)
		}
	}
	if err := provisionServiceRoles(ctx); err != nil {
		return err
	}
	if err := ensureSlimAuthSchema(ctx); err != nil {
		return err
	}
	if err := applyMigrations(ctx, layout, pgAddr(), nil); err != nil {
		return err
	}
	_, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose",
		"grant anon, authenticated to boombignose_rest; alter role boombignose_rest noinherit nobypassrls; revoke service_role from boombignose_rest")
	return err
}

// slimAuthSQL is also run by .github/scripts/pg-stack.sh, so tests see the installed auth schema.
//
//go:embed slim_auth.sql
var slimAuthSQL string

func ensureSlimAuthSchema(ctx context.Context) error {
	rows, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", "select to_regclass('auth.users')")
	if err != nil {
		return err
	}
	if len(rows) == 1 && len(rows[0]) == 1 && rows[0][0] != "" {
		return nil
	}
	if _, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", slimAuthSQL); err != nil {
		return fmt.Errorf("slim auth schema: %w", err)
	}
	return nil
}
