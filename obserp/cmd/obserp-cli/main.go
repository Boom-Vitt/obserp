// Command obserp is the local harness for obserp.
// It prints no secrets. check and `cutover` with no subcommand do not open a socket.
// cutover dry-run, apply, and rollback talk only to loopback Postgres.
// backup export and restore talk only to loopback Postgres.
// serve binds the bundled obserpd kernel or ERP runtime on loopback and does not call a cloud service.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	_ "github.com/Boom-Vitt/obserp/internal/envcompat"
	"io"
	"log"
	"os"
	"os/signal"
	"path"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/cutover"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/networkcollector"
	"github.com/Boom-Vitt/obserp/internal/policy"
)

const usage = "usage: obserp-cli check | obserp-cli validate-slim | obserp-cli db <up|down|status|migrate|env> [prod|dev|all] | obserp-cli configure-surface <full|harness> | obserp-cli configure-hospital <on|off> | obserp-cli configure-local-models <on|off> | obserp-cli configure-public-origin <https-origin|off> | obserp-cli configure-tailnet-origin [off] | obserp-cli configure-operators <user-uuid> [user-uuid...] | obserp-cli configure-operators off | obserp-cli reset-two-step <user-uuid> | obserp-cli secure-db | obserp-cli cutover [plan|dry-run|apply|rollback] | obserp-cli backup [export|restore] | obserp-cli serve | obserp-cli stop | obserp-cli network-collector --config ABS_PATH [--once] | obserp-cli data-factory <bind-workspace|confirm-root|collect|import|ocr|export|exclude|trust-model|trust-runtime|search|status|advise|pipeline|graph|task|roles|finetune|benchmark|mcp|install>"

// legacyCLINames are the pre-rename command names. Installs keep them as a
// deprecated alias for one release; remove this block in the following release.
var legacyCLINames = map[string]bool{"boombignose": true, "boombignose-cli": true}

// isLegacyCLIName reports whether argv0 was invoked under a deprecated name.
func isLegacyCLIName(argv0 string) bool {
	base := strings.TrimSuffix(path.Base(strings.ReplaceAll(argv0, `\`, "/")), ".exe")
	return legacyCLINames[base]
}

func main() {
	bundle.ApplyHostInferencePolicy()
	if isLegacyCLIName(os.Args[0]) {
		fmt.Fprintln(os.Stderr, "obserp-cli: the boombignose command name is deprecated and will be removed in the next release; use obserp-cli")
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "obserp-cli: %s\n", err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && (args[0] == "--swap-update-contents" || args[0] == "--check-update-contents") {
		return swapUpdateContents(args[0] == "--check-update-contents")
	}
	if len(args) == 1 && args[0] == "--model-hardware" {
		return bundle.WriteHardwareReport(context.Background(), os.Stdout)
	}
	if len(args) == 0 {
		return fmt.Errorf("%s", usage)
	}
	if args[0] == "configure-surface" {
		if len(args) != 2 {
			return errors.New("usage: obserp-cli configure-surface <full|harness>")
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		return bundle.ConfigureSurfaceMode(data, args[1])
	}
	if args[0] == "configure-hospital" {
		if len(args) != 2 {
			return errors.New("usage: obserp-cli configure-hospital <on|off>")
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		return bundle.ConfigureHospital(data, args[1])
	}
	if args[0] == "configure-local-models" {
		if len(args) != 2 {
			return errors.New("usage: obserp-cli configure-local-models <on|off>")
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		return bundle.ConfigureLocalModels(data, args[1])
	}
	if args[0] == "configure-public-origin" {
		if len(args) != 2 {
			return fmt.Errorf("%s", usage)
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		return bundle.ConfigurePublicOrigin(data, args[1])
	}
	if args[0] == "configure-tailnet-origin" {
		if len(args) > 2 {
			return fmt.Errorf("%s", usage)
		}
		if len(args) == 2 && args[1] == "off" {
			data, err := bundle.DataDir()
			if err != nil {
				return err
			}
			return bundle.ConfigurePublicOrigin(data, "off")
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		origin, err := bundle.ConfigureTailnetOrigin(data)
		if err != nil {
			return err
		}
		fmt.Println(origin)
		return nil
	}
	if args[0] == "configure-operators" {
		if len(args) < 2 {
			return fmt.Errorf("%s", usage)
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		ids := args[1:]
		if len(ids) == 1 && ids[0] == "off" {
			ids = nil
		}
		return bundle.ConfigureOperators(data, ids)
	}
	if args[0] == "cutover" {
		return runCutover(args[1:])
	}
	if args[0] == "db" {
		return runDB(args[1:], os.Stdout)
	}
	if args[0] == "reset-two-step" {
		if len(args) != 2 {
			return fmt.Errorf("%s", usage)
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := bundle.ResetTwoStep(ctx, data, args[1]); err != nil {
			return err
		}
		fmt.Println("Two-step verification reset and sessions revoked. Sign in and enroll an authenticator again.")
		return nil
	}
	if args[0] == "backup" {
		return runBackup(args[1:])
	}
	if args[0] == "network-collector" {
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		return networkcollector.Execute(ctx, args[1:], os.Stdout)
	}
	if args[0] == "data-factory" {
		return runDataFactory(args[1:])
	}
	if err := bundle.LoadRuntimeConfig(); err != nil {
		return err
	}
	if len(args) != 1 {
		return fmt.Errorf("%s", usage)
	}
	switch args[0] {
	case "check":
		if err := policy.CheckEnv(os.Getenv); err != nil {
			return err
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		url, err := bundle.PreferredERPOrigin(data)
		if err != nil {
			return fmt.Errorf("OBSERP_ERP_URL: %w", err)
		}
		if _, err := bundle.ValidateConfig(url); err != nil {
			return err
		}
		fmt.Printf("obserp local-ok erp=%s\n", url)
		return nil
	case "validate-slim":
		report, err := bundle.ValidateSlimBundle(bundleRoot(), bundle.MaxSlimBundleBytes)
		if err != nil {
			return err
		}
		fmt.Printf("slim-ok total_bytes=%d saved_bytes=%d kernel=%s\n", report.TotalBytes, report.SavedBytes, report.Layout.KernelBinary)
		return nil
	case "serve":
		return serveBundle(false)
	case "--serve-owned":
		if runtime.GOOS == "darwin" && len(args) == 1 {
			return serveBundle(true)
		}
		return errors.New(usage)
	case "secure-db":
		layout, err := bundle.Discover(bundleRoot())
		if err != nil {
			return err
		}
		data, err := bundle.DataDir()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return bundle.SecureDatabase(ctx, layout, data)
	case "stop":
		return stopBundle()
	default:
		return fmt.Errorf("%s", usage)
	}
}

func runCutover(args []string) error {
	if err := policy.CheckEnv(os.Getenv); err != nil {
		return err
	}
	return cutover.Execute(context.Background(), args, os.Stdout)
}

func runBackup(args []string) error {
	if err := policy.CheckEnv(os.Getenv); err != nil {
		return err
	}
	// An explicit OBSERP_PG_BIN wins; otherwise use the packaged clients so a plain install needs no PATH setup.
	if strings.TrimSpace(os.Getenv("OBSERP_PG_BIN")) == "" {
		if dir := bundle.PostgresBinDir(bundleRoot()); dir != "" {
			if err := os.Setenv("OBSERP_PG_BIN", dir); err != nil {
				return err
			}
		}
	}
	data, err := bundle.DataDir()
	if err != nil {
		return err
	}
	passwordFile, err := bundle.BackupPasswordFile(data)
	if err != nil {
		return err
	}
	return cutover.Backup(context.Background(), args, os.Stdout, passwordFile)
}

func serveBundle(owned bool) error {
	if err := policy.CheckEnv(os.Getenv); err != nil {
		return err
	}
	root := bundleRoot()
	layout, err := bundle.Discover(root)
	if err != nil {
		return err
	}
	data, err := bundle.DataDir()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if runtime.GOOS == "darwin" && !owned {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return superviseServe(ctx, exe)
	}
	if owned {
		st, err := os.Stdin.Stat()
		if err != nil || st.Mode()&os.ModeNamedPipe == 0 {
			return errors.New("serve worker requires its launcher pipe")
		}
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			cancel()
		}()
	}
	defer bundle.StopRunning()
	target, err := bundle.StartInstalled(ctx, layout, data)
	if err != nil {
		return err
	}
	fmt.Printf("ready %s\n", target)
	if owned {
		bundle.WaitForERPExit(ctx)
	} else {
		<-ctx.Done()
	}
	return nil
}

func stopBundle() error {
	root := bundleRoot()
	layout := bundle.Layout{}
	if root != "" {
		found, err := bundle.Discover(root)
		if err == nil {
			layout = found
		} else if !errors.Is(err, bundle.ErrIncomplete) {
			return err
		}
	}
	data, err := bundle.DataDir()
	if err != nil {
		return err
	}
	return bundle.StopAt(layout, data)
}

func bundleRoot() string {
	if root := strings.TrimSpace(os.Getenv("OBSERP_BUNDLE")); root != "" {
		return root
	}
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	return bundle.DefaultRoot(executable)
}

func runDataFactory(args []string) error {
	const dfUsage = "usage: obserp-cli data-factory <bind-workspace|confirm-root|collect|import|ocr|export|exclude|trust-model|trust-runtime|search|status|advise|pipeline|graph|task|roles|finetune|benchmark|mcp|install>"
	if len(args) == 0 {
		return errors.New(dfUsage)
	}
	home, _ := os.UserHomeDir()
	root, err := bundle.ResolveDataFactoryHome(home, os.Getenv("DATA_FACTORY_HOME"),
		os.Getenv("OBSERP_DATA"), os.Getenv("OBSERP_PROD_DATA"), os.Getenv("OBSERP_DEV_DATA"))
	if err != nil {
		return err
	}
	store := datafactory.NewStore(root)
	defer func() { _ = store.Close() }()
	exe, _ := os.Executable()

	switch args[0] {
	case "bind-workspace":
		var workspaceID string
		var confirmRoots []string
		for i := 1; i < len(args); i++ {
			if args[i] == "--confirm-root" {
				if i+1 >= len(args) {
					return errors.New("missing value for --confirm-root")
				}
				confirmRoots = append(confirmRoots, args[i+1])
				i++
				continue
			}
			if strings.HasPrefix(args[i], "-") || workspaceID != "" {
				return errors.New("usage: obserp-cli data-factory bind-workspace <workspace-uuid> [--confirm-root <dir>]...")
			}
			workspaceID = args[i]
		}
		if workspaceID == "" {
			return errors.New("usage: obserp-cli data-factory bind-workspace <workspace-uuid> [--confirm-root <dir>]...")
		}
		if len(confirmRoots) > 0 {
			if _, err := datafactory.WebScanRoots("", confirmRoots); err != nil {
				return err
			}
			for _, dir := range confirmRoots {
				if _, err := datafactory.CanonicalScanRoot(dir); err != nil {
					return err
				}
			}
		}
		ctx := context.Background()
		if err := store.BindWorkspace(ctx, workspaceID); err != nil {
			return err
		}
		if len(confirmRoots) > 0 {
			confirmed, err := store.ConfirmWorkspaceRoots(ctx, confirmRoots)
			if err != nil {
				return err
			}
			for _, dir := range confirmed {
				fmt.Printf("confirmed scan root: %s\n", dir)
			}
		}
		return nil
	case "confirm-root":
		remove := false
		var dirs []string
		for _, arg := range args[1:] {
			if arg == "--remove" {
				remove = true
			} else if strings.HasPrefix(arg, "-") {
				return errors.New("usage: obserp-cli data-factory confirm-root [--remove] <dir> [dir...]")
			} else {
				dirs = append(dirs, arg)
			}
		}
		if len(dirs) == 0 {
			return errors.New("usage: obserp-cli data-factory confirm-root [--remove] <dir> [dir...]")
		}
		if remove {
			remaining, err := store.RemoveConfirmedWorkspaceRoots(context.Background(), dirs)
			if err != nil {
				return err
			}
			for _, dir := range dirs {
				fmt.Printf("removed scan root: %s\n", dir)
			}
			for _, dir := range remaining {
				fmt.Printf("confirmed scan root: %s\n", dir)
			}
			return nil
		}
		// The CLI confirms only what the app would: folders in home that pass its checks.
		if _, err := datafactory.WebScanRoots("", dirs); err != nil {
			return err
		}
		confirmed, err := store.ConfirmWorkspaceRoots(context.Background(), dirs)
		if err != nil {
			return err
		}
		for _, dir := range confirmed {
			fmt.Printf("confirmed scan root: %s\n", dir)
		}
		return nil
	case "trust-model":
		remove := false
		var modelDir string
		for _, arg := range args[1:] {
			if arg == "--remove" {
				remove = true
			} else if modelDir == "" {
				modelDir = arg
			}
		}
		if modelDir == "" {
			return errors.New("usage: obserp-cli data-factory trust-model <abs-dir> [--remove]")
		}
		if remove {
			if err := store.UntrustMLXModelDir(modelDir); err != nil {
				return err
			}
			fmt.Printf("removed trusted MLX model dir: %s\n", modelDir)
			return nil
		}
		resolved, err := store.TrustMLXModelDir(modelDir)
		if err != nil {
			return err
		}
		fmt.Printf("trusted offline MLX model dir: %s\n", resolved)
		return nil
	case "trust-runtime":
		remove := false
		var pyExe string
		for _, arg := range args[1:] {
			if arg == "--remove" {
				remove = true
			} else if pyExe == "" {
				pyExe = arg
			}
		}
		if remove {
			if err := store.UntrustMLXRuntime(); err != nil {
				return err
			}
			fmt.Println("removed trusted MLX runtime interpreter")
			return nil
		}
		if pyExe == "" {
			return errors.New("usage: obserp-cli data-factory trust-runtime <abs-python-exe> [--remove]")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resolved, err := store.TrustMLXRuntime(ctx, pyExe)
		if err != nil {
			return err
		}
		fmt.Printf("trusted offline MLX runtime: %s\n", resolved)
		return nil
	case "collect":
		res, err := store.Collect("")
		if err != nil {
			return err
		}
		for _, src := range res.Sources {
			fmt.Printf("%-12s %6d sessions found, %6d updated, %8d messages written\n", src.Source, src.Found, src.Updated, src.Messages)
		}
		printDataFactoryExport(res.Export)
		return nil
	case "import":
		if len(args) != 2 {
			return errors.New("usage: obserp-cli data-factory import <file>")
		}
		res, err := store.ImportFile(args[1])
		if err != nil {
			return err
		}
		fmt.Printf("imported %d of %d conversations, %d messages\n", res.Imported, res.TotalConversations, res.Messages)
		printDataFactoryExport(res.Export)
		return nil
	case "ocr":
		if len(args) != 2 {
			return errors.New("usage: obserp-cli data-factory ocr <folder>")
		}
		res, err := store.AddOCR(args[1])
		if err != nil {
			return err
		}
		fmt.Printf("%d image + text pairs -> %s\n", res.Total, res.OutputFile)
		fmt.Printf("  train %d   val %d   test %d (never train on test)   missing images skipped: %d   left out for patient data: %d\n", res.Train, res.Val, res.Test, res.Missing, res.PatientData)
		return nil
	case "export":
		res, err := store.Export()
		if err != nil {
			return err
		}
		printDataFactoryExport(res)
		return nil
	case "exclude":
		remove := false
		var folder string
		for _, arg := range args[1:] {
			if arg == "--remove" {
				remove = true
				continue
			}
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("unknown flag %s", arg)
			}
			if folder != "" {
				return errors.New("usage: obserp-cli data-factory exclude [folder] [--remove]")
			}
			folder = arg
		}
		res, err := store.Exclude(folder, remove)
		if err != nil {
			return err
		}
		if folder != "" {
			if remove {
				fmt.Printf("%s will be collected again on the next collect\n", folder)
			} else {
				fmt.Printf("removed %d stored conversations and %d of their images and files from %s; it will not be collected again\n",
					res.SessionsDeleted, res.MediaDeleted, folder)
			}
		}
		if len(res.Excluded) == 0 {
			fmt.Println("no folders are excluded")
		} else {
			fmt.Println("excluded folders:")
			for _, f := range res.Excluded {
				fmt.Printf("  %s\n", f)
			}
		}
		return nil
	case "search":
		limit := 20
		var query string
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "-n", "--limit":
				if i+1 >= len(args) {
					return errors.New("missing limit value")
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n <= 0 {
					return errors.New("limit must be a positive integer")
				}
				limit = n
				i++
			default:
				if strings.HasPrefix(args[i], "-") {
					return fmt.Errorf("unknown flag %s", args[i])
				}
				if query != "" {
					query += " " + args[i]
				} else {
					query = args[i]
				}
			}
		}
		if strings.TrimSpace(query) == "" {
			return errors.New("usage: obserp-cli data-factory search <query> [-n limit]")
		}
		hits, err := store.Search(context.Background(), query, "", limit)
		if err != nil {
			return err
		}
		if len(hits) == 0 {
			fmt.Println("no matches")
			return nil
		}
		for _, h := range hits {
			fmt.Printf("[%s %s %s] %s: %s\n", h.Source, h.Session, h.TS, h.Role, h.Snippet)
		}
		return nil
	case "status":
		asJSON := len(args) == 2 && args[1] == "--json"
		if len(args) > 2 || (len(args) == 2 && !asJSON) {
			return errors.New("usage: obserp-cli data-factory status [--json]")
		}
		ov, err := dataFactoryCLIOverview(store, exe)
		if err != nil {
			return err
		}
		if asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			return enc.Encode(ov)
		}
		fmt.Printf("data-factory store: %s\n", ov.StoreDir)
		fmt.Printf("sessions=%d messages=%d pairs=%d (train=%d briefs=%d) ocr_pairs=%d media=%d\n",
			ov.Sessions, ov.Messages, ov.Pairs, ov.TrainPairs, ov.BriefPairs, ov.Profile.OCRPairs, ov.MediaCount)
		for _, ag := range ov.Agents {
			fmt.Printf("  %-14s %6d sessions %8d messages\n", ag.Label, ag.Sessions, ag.Messages)
		}
		return nil
	case "mcp":
		log.SetOutput(os.Stderr)
		return store.ServeMCP(os.Stdin, os.Stdout)
	case "advise":
		includeInternet := true
		asJSON := false
		var roots []string
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--offline":
				includeInternet = false
			case "--json":
				asJSON = true
			case "--root":
				if i+1 >= len(args) {
					return errors.New("missing value for --root")
				}
				roots = append(roots, args[i+1])
				i++
			default:
				return fmt.Errorf("unknown flag %s", args[i])
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		hw := bundle.DetectHardware(ctx)
		runtimes := hw.Runtimes
		if runtimes == nil {
			runtimes = []string{}
		}
		opts := datafactory.AdvisorOptions{
			Roots:           roots,
			IncludeInternet: includeInternet,
			Hardware: datafactory.HardwareSummary{
				OS:       hw.OS,
				Arch:     hw.Arch,
				Chip:     hw.Chip,
				RAMGB:    hw.RAMGB,
				DiskGB:   hw.DiskGB,
				Runtimes: runtimes,
			},
		}
		ev, err := store.ScanDiskEvidence(ctx, opts)
		if err != nil {
			return err
		}
		research := datafactory.FetchResearchTrends(ctx, ev, opts)
		proposals := datafactory.BuildStrategyProposals(ev, research)
		report := datafactory.AdvisorReport{
			GeneratedAt: time.Now().UTC().Format(time.RFC3339),
			Evidence:    ev,
			Research:    research,
			Proposals:   proposals,
		}
		if asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			return enc.Encode(report)
		}
		fmt.Printf("hardware: %s (%s/%s, %.0f GB RAM, %.0f GB free)\n", ev.Hardware.Chip, ev.Hardware.OS, ev.Hardware.Arch, ev.Hardware.RAMGB, ev.Hardware.DiskGB)
		fmt.Printf("usage: %d sessions, %d messages, est. $%.2f total ($%.2f/mo over %dd)\n",
			ev.TotalSessions, ev.TotalMessages, ev.EstTotalCloudCostUSD, ev.EstMonthlySpendUSD, ev.ActiveDays)
		fmt.Printf("disk: %d files (%.1f MB), datasets=%d, images=%d, pdfs=%d, audio=%d, weights=%d\n",
			ev.Disk.FilesScanned, float64(ev.Disk.TotalBytes)/(1024*1024), ev.Disk.DatasetFiles, ev.Disk.ImageFiles, ev.Disk.PDFFiles, ev.Disk.AudioFiles, ev.Disk.LocalModelFiles)
		for _, ag := range ev.Agents {
			fmt.Printf("  %-14s %5d sessions %7d msgs est $%.2f\n", ag.Label, ag.Sessions, ag.Messages, ag.EstCloudCostUSD)
		}
		fmt.Printf("proposals (%d) | research papers=%d | trending models=%d:\n",
			len(proposals), len(research.Papers), len(research.TrendingModels))
		for _, p := range proposals {
			fmt.Printf("  [%s | %s] %s -> %s (est -$%.2f/mo)\n", p.Strategy, p.Readiness, p.Title, p.BaseModelOrArch, p.EstMonthlySavingsUSD)
		}
		return nil
	case "pipeline":
		asJSON := false
		maxFiles := 250_000
		includeDisk := true
		includeSessions := true
		var roots []string
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--json":
				asJSON = true
			case "--no-disk":
				includeDisk = false
			case "--no-sessions":
				includeSessions = false
			case "--max-files":
				if i+1 >= len(args) {
					return errors.New("missing value for --max-files")
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n <= 0 {
					return errors.New("invalid --max-files value")
				}
				maxFiles = n
				i++
			case "--root":
				if i+1 >= len(args) {
					return errors.New("missing value for --root")
				}
				roots = append(roots, args[i+1])
				i++
			default:
				return fmt.Errorf("unknown flag %s", args[i])
			}
		}
		if len(roots) == 0 {
			return errors.New("pipeline requires at least one --root <dir>; empty roots are refused (confirm folders first with `obserp-cli data-factory confirm-root <dir>`)")
		}
		// Every run re-checks each root like the app does; one confirmed earlier that now fails is skipped.
		checked := roots[:0:0]
		for _, root := range roots {
			if res, err := datafactory.WebScanRoots("", []string{root}); err != nil {
				fmt.Fprintf(os.Stderr, "skipping scan root %s: %v\n", root, err)
			} else {
				checked = append(checked, res[0])
			}
		}
		if len(checked) == 0 {
			return datafactory.ErrScanRootUnavailable
		}
		roots = checked
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		run, err := store.RunWorkflowPipeline(ctx, datafactory.PipelineOptions{
			Roots:              roots,
			MaxFiles:           maxFiles,
			IncludeDisk:        includeDisk,
			IncludeSessions:    includeSessions,
			IncludeOCR:         true,
			BuildSemanticLinks: true,
		})
		if err != nil {
			return err
		}
		stats, _ := store.GraphStats(ctx)
		if asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			return enc.Encode(map[string]any{"run": run, "stats": stats})
		}
		fmt.Printf("pipeline %s: status=%s stage=%s nodes=%d edges=%d vectors=%d skipped_unchanged=%d mode=%s (%dms)\n",
			run.ID, run.Status, run.Stage, stats.TotalNodes, stats.TotalEdges, stats.VectorsIndexed, run.SkippedUnchanged, run.EmbedMode, run.DurationMS)
		return nil
	case "graph":
		if len(args) < 2 {
			return errors.New("usage: obserp-cli data-factory graph <query> [--budget N] [--hops N] [--json]")
		}
		query := ""
		budget := 2048
		hops := 2
		asJSON := false
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--json":
				asJSON = true
			case "--budget":
				if i+1 >= len(args) {
					return errors.New("missing value for --budget")
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n <= 0 {
					return errors.New("invalid --budget value")
				}
				budget = n
				i++
			case "--hops":
				if i+1 >= len(args) {
					return errors.New("missing value for --hops")
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n < 0 {
					return errors.New("invalid --hops value")
				}
				hops = n
				i++
			default:
				if query == "" {
					query = args[i]
				} else {
					query += " " + args[i]
				}
			}
		}
		if strings.TrimSpace(query) == "" {
			return errors.New("query is required")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pack, err := store.BuildContextPack(ctx, query, datafactory.ContextPackOptions{
			BudgetTokens: budget,
			MaxHops:      hops,
		})
		if err != nil {
			return err
		}
		if asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			return enc.Encode(pack)
		}
		fmt.Printf("graph-pack: %d/%d tokens | mode=%s | vector=%d fts=%d graph_expanded=%d | nodes=%d edges=%d\n",
			pack.UsedTokens, pack.BudgetTokens, pack.EmbedMode, pack.VectorHits, pack.FTSHits, pack.GraphExpanded, len(pack.Nodes), len(pack.Edges))
		if pack.FormattedPrompt != "" {
			fmt.Println(pack.FormattedPrompt)
		}
		return nil
	case "task":
		if len(args) < 2 {
			return errors.New("usage: obserp-cli data-factory task <list|create|run|show> [flags]")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		switch args[1] {
		case "list":
			asJSON := slicesContains(args[2:], "--json")
			if _, err := os.Lstat(store.GraphDBFile()); errors.Is(err, os.ErrNotExist) {
				if asJSON {
					return encodeCLIJSON([]datafactory.LongTermTask{})
				}
				return nil
			}
			tasks, err := store.ListLongTermTasks(ctx, 25)
			if err != nil {
				return err
			}
			if asJSON {
				return encodeCLIJSON(tasks)
			}
			for _, tk := range tasks {
				fmt.Printf("%s [%s] %s (%d/%d steps, budget=%d)\n", tk.ID, tk.Status, tk.Title, tk.CurrentStep, tk.TotalSteps, tk.ContextBudgetTokens)
			}
			return nil
		case "create":
			var title, goal string
			budget := 3072
			asJSON := false
			for i := 2; i < len(args); i++ {
				switch args[i] {
				case "--title":
					if i+1 >= len(args) {
						return errors.New("missing value for --title")
					}
					title = args[i+1]
					i++
				case "--goal":
					if i+1 >= len(args) {
						return errors.New("missing value for --goal")
					}
					goal = args[i+1]
					i++
				case "--budget":
					if i+1 >= len(args) {
						return errors.New("missing value for --budget")
					}
					n, err := strconv.Atoi(args[i+1])
					if err != nil || n <= 0 {
						return errors.New("invalid --budget value")
					}
					budget = n
					i++
				case "--json":
					asJSON = true
				default:
					return fmt.Errorf("unknown flag %s", args[i])
				}
			}
			tk, err := store.CreateLongTermTask(ctx, datafactory.CreateTaskInput{
				Title:               title,
				Goal:                goal,
				ContextBudgetTokens: budget,
			}, nil, nil)
			if err != nil {
				return err
			}
			if asJSON {
				return encodeCLIJSON(tk)
			}
			fmt.Printf("created task %s (%d steps)\n", tk.ID, tk.TotalSteps)
			return nil
		case "run":
			if len(args) < 3 {
				return errors.New("usage: obserp-cli data-factory task run <id> [--json]")
			}
			id := args[2]
			asJSON := slicesContains(args[3:], "--json")
			tk, err := store.RunLongTermTask(ctx, id, nil, nil)
			if err != nil {
				return err
			}
			if asJSON {
				return encodeCLIJSON(tk)
			}
			fmt.Printf("task %s -> %s (%d/%d steps)\n%s\n", tk.ID, tk.Status, tk.CurrentStep, tk.TotalSteps, tk.FinalOutput)
			return nil
		case "show":
			if len(args) < 3 {
				return errors.New("usage: obserp-cli data-factory task show <id> [--json]")
			}
			id := args[2]
			asJSON := slicesContains(args[3:], "--json")
			if _, err := os.Lstat(store.GraphDBFile()); errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("task %q not found", id)
			}
			tk, found, err := store.GetLongTermTask(ctx, id)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("task %q not found", id)
			}
			if asJSON {
				return encodeCLIJSON(tk)
			}
			fmt.Printf("task %s [%s] %s (%d/%d)\n%s\n", tk.ID, tk.Status, tk.Title, tk.CurrentStep, tk.TotalSteps, tk.FinalOutput)
			return nil
		default:
			return errors.New("usage: obserp-cli data-factory task <list|create|run|show>")
		}
	case "roles":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		asJSON := slicesContains(args[1:], "--json")
		if len(args) >= 3 && args[1] == "dataset" {
			summary, err := store.BuildRoleDataset(ctx, args[2])
			if err != nil {
				return err
			}
			if asJSON {
				return encodeCLIJSON(summary)
			}
			fmt.Printf("role %s dataset: train=%d valid=%d (%s)\n", summary.RoleID, summary.TrainExamples, summary.ValidExamples, summary.DatasetDir)
			return nil
		}
		roles, err := store.ListBotRoles(ctx)
		if err != nil {
			return err
		}
		if asJSON {
			return encodeCLIJSON(roles)
		}
		for _, r := range roles {
			tag := r.Status
			if r.IsBaseline {
				tag = "baseline-control"
			}
			fmt.Printf("%-20s [%-16s] train=%3d valid=%2d active=%s\n", r.ID, tag, r.TrainExamples, r.ValidExamples, r.ActiveModel)
		}
		return nil
	case "finetune":
		if len(args) < 2 {
			return errors.New("usage: obserp-cli data-factory finetune <role_id> [--base MODEL] [--method mlx_lora|llama_finetune] [--iters N] [--gguf PATH] [--json]")
		}
		roleID := args[1]
		method := "llama_finetune"
		if bundle.DirectMLXOnly() {
			method = "mlx_lora"
		}
		baseModel := ""
		ggufPath := ""
		iters := 0
		asJSON := false
		for i := 2; i < len(args); i++ {
			switch args[i] {
			case "--base":
				if i+1 >= len(args) {
					return errors.New("missing value for --base")
				}
				baseModel = args[i+1]
				i++
			case "--method":
				if i+1 >= len(args) {
					return errors.New("missing value for --method")
				}
				method = args[i+1]
				i++
			case "--iters":
				if i+1 >= len(args) {
					return errors.New("missing value for --iters")
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n <= 0 {
					return errors.New("invalid --iters value")
				}
				iters = n
				i++
			case "--gguf":
				if i+1 >= len(args) {
					return errors.New("missing value for --gguf")
				}
				ggufPath = args[i+1]
				i++
			case "--json":
				asJSON = true
			default:
				return fmt.Errorf("unknown flag %s", args[i])
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		runRes, roleRes, err := store.RunRoleFineTune(ctx, datafactory.FineTuneOptions{
			RoleID:    roleID,
			Method:    method,
			BaseModel: baseModel,
			Iters:     iters,
			GGUFPath:  ggufPath,
		})
		if err != nil {
			return err
		}
		if asJSON {
			return encodeCLIJSON(map[string]any{"run": runRes, "role": roleRes})
		}
		target := runRes.OutputModel
		if target == "" {
			target = runRes.ArtifactPath
		}
		fmt.Printf("finetune %s (%s): %s -> %s (train=%d, valid=%d, %dms)\n%s\n",
			runRes.RoleID, runRes.Method, runRes.BaseModel, target, runRes.TrainExamples, runRes.ValidExamples, runRes.DurationMS, runRes.LogText)
		return nil
	case "benchmark":
		if len(args) < 2 {
			return errors.New("usage: obserp-cli data-factory benchmark <role_id> [--base MODEL] [--finetuned MODEL] [--samples N] [--json]")
		}
		roleID := args[1]
		baseModel := ""
		ftModel := ""
		samples := 3
		asJSON := false
		for i := 2; i < len(args); i++ {
			switch args[i] {
			case "--base":
				if i+1 >= len(args) {
					return errors.New("missing value for --base")
				}
				baseModel = args[i+1]
				i++
			case "--finetuned":
				if i+1 >= len(args) {
					return errors.New("missing value for --finetuned")
				}
				ftModel = args[i+1]
				i++
			case "--samples":
				if i+1 >= len(args) {
					return errors.New("missing value for --samples")
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n <= 0 {
					return errors.New("invalid --samples value")
				}
				samples = n
				i++
			case "--json":
				asJSON = true
			default:
				return fmt.Errorf("unknown flag %s", args[i])
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		defer cancel()
		// Other runtimes are benchmarked through obserpd's Data Factory API, which owns the OpenAI-compatible client.
		mlxRun, isMLX := store.FindCompletedMLXAdapterRun(ctx, roleID, ftModel)
		if !isMLX {
			return errors.New("the CLI benchmarks a completed MLX LoRA run; benchmark other runtimes from Data Factory in obserp")
		}
		ftModel = mlxRun.ArtifactPath
		chatFn := func(cCtx context.Context, model, sysP, usrP string, temp float64) (string, error) {
			adapter := ""
			if model == mlxRun.ArtifactPath {
				adapter = mlxRun.ArtifactPath
			}
			return store.CallMLXChat(cCtx, roleID, mlxRun.BaseModel, adapter, sysP, usrP, temp)
		}
		rep, err := store.RunThreeWayBenchmark(ctx, datafactory.BenchmarkOptions{
			RoleID:         roleID,
			BaseModel:      baseModel,
			FineTunedModel: ftModel,
			MaxSamples:     samples,
		}, chatFn)
		if err != nil {
			return err
		}
		if asJSON {
			return encodeCLIJSON(rep)
		}
		fmt.Printf("3-way benchmark [%s] base=%s vs finetuned=%s (%d samples):\n", rep.RoleID, rep.BaseModel, rep.FineTuned, len(rep.Cases))
		for _, tr := range rep.Tracks {
			if tr.MeasurementKind == "published_reference" {
				fmt.Printf("  %-22s [%s] samples=%d (unmeasured) | API=$%.3f Intro / $%.3f Std per 1k | energy=unmeasured (May 2025 Gemini Apps median proxy: 240 Wh / 30 gCO2e)\n",
					tr.Track, tr.MeasurementKind, tr.SamplesEvaluated, tr.APICostUSDPer1K, tr.APICostStdUSDPer1K)
				continue
			}
			fmt.Printf("  %-22s [%s | %s | src=%s] score=%.1f (delta=%+.1f) | %dms %.1f tok/s | API=$%.3f/1k | Elec=$%.4f/1k | %.1f Wh/1k | %.1f gCO2e/1k | err=%d\n",
				tr.Track, tr.MeasurementKind, tr.AdaptationKind, tr.PromptSource, tr.AvgQualityScore, tr.QualityDeltaVsBase, tr.AvgLatencyMS, tr.TokensPerSec, tr.APICostUSDPer1K, tr.ElectricityUSDPer1K, tr.WhPer1KPrompts, tr.GCO2ePer1KPrompts, tr.ErrorsCount)
		}
		return nil
	case "install":
		res := store.InstallMCP(args[1:], exe)
		for _, item := range res {
			fmt.Printf("%-15s %s\n", item.Name, item.Message)
		}
		return nil
	default:
		return errors.New(dfUsage)
	}
}

func printDataFactoryExport(res datafactory.ExportResult) {
	fmt.Printf("%d requests you typed -> %s\n", res.Asked, res.TrainFile)
	fmt.Printf("%d agent briefs -> %s\n", res.Brief, res.TrainBriefsFile)
	fmt.Printf("left out: %d duplicates, %d short steers, %d agent-to-agent messages, %d context summaries, %d OCR calls, %d with patient data\n",
		res.Duplicate, res.Steer, res.Machine, res.Summary, res.OCR, res.PatientData)
}

func slicesContains(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}

func dataFactoryCLIOverview(store *datafactory.Store, cliBinary string) (datafactory.Overview, error) {
	// Overview may save a computed profile. A missing store has no profile to
	// compute, so report the empty state without initializing it.
	if _, err := os.Lstat(store.Root); !errors.Is(err, os.ErrNotExist) {
		return store.Overview(context.Background(), cliBinary)
	}
	return datafactory.Overview{
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
		Platform:        runtime.GOOS,
		StoreDir:        store.Root,
		Agents:          []datafactory.AgentSummary{},
		Recent:          []datafactory.RecentSession{},
		Recommendations: datafactory.Recommendations(datafactory.ProfileCounts{}, 0),
		Excluded:        []string{},
		MCPClients:      store.DetectMCPClients(cliBinary),
	}, nil
}

func encodeCLIJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
