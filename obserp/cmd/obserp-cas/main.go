package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/cas"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func defaultRepoDir() string {
	if env := strings.TrimSpace(os.Getenv("OBSERP_CAS_REPO")); env != "" {
		return env
	}
	return ".obserp-cas"
}

func run(args []string, stdout, stderr io.Writer) int {
	repoDefault := defaultRepoDir()

	// Allow optional global --repo before the subcommand.
	if len(args) > 0 && (args[0] == "--repo" || strings.HasPrefix(args[0], "--repo=") || args[0] == "-repo" || strings.HasPrefix(args[0], "-repo=")) {
		globalFS := flag.NewFlagSet("obserp-cas", flag.ContinueOnError)
		globalFS.SetOutput(stderr)
		globalFS.StringVar(&repoDefault, "repo", repoDefault, "CAS repository directory")
		if err := globalFS.Parse(args); err != nil {
			return 2
		}
		args = globalFS.Args()
	}

	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	cmd := args[0]
	rest := args[1:]
	ctx := context.Background()

	switch cmd {
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	case "init":
		return runInit(rest, repoDefault, stdout, stderr)
	case "put":
		return runPut(ctx, rest, repoDefault, stdout, stderr)
	case "get":
		return runGet(ctx, rest, repoDefault, stdout, stderr)
	case "stats":
		return runStats(ctx, rest, repoDefault, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "obserp-cas: unknown command %q\n", cmd)
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  obserp-cas init  [--repo <dir>]
  obserp-cas put   [--repo <dir>] [--compress none|zstd] [--min <bytes>] [--target <bytes>] [--max <bytes>] <file_path> <name>
  obserp-cas get   [--repo <dir>] [--version <N>] <name> <output_path>
  obserp-cas stats [--repo <dir>] [--json]

Environment:
  OBSERP_CAS_REPO  Default repository directory (fallback: .obserp-cas)`)
}

func runInit(args []string, repoDefault string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repoDir := fs.String("repo", repoDefault, "CAS repository directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "init: unexpected positional arguments")
		return 2
	}
	if err := cas.Init(*repoDir); err != nil {
		fmt.Fprintf(stderr, "init failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "initialized CAS repository at %s (driver: %s)\n", *repoDir, cas.DriverName())
	return 0
}

func runPut(ctx context.Context, args []string, repoDefault string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("put", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repoDir := fs.String("repo", repoDefault, "CAS repository directory")
	compress := fs.String("compress", "none", "pack compression: none or zstd")
	minSize := fs.Int("min", cas.DefaultMinChunkSize, "minimum chunk size in bytes")
	targetSize := fs.Int("target", cas.DefaultTargetChunkSize, "target chunk size in bytes")
	maxSize := fs.Int("max", cas.DefaultMaxChunkSize, "maximum chunk size in bytes")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, "put: expected <file_path> <name>")
		return 2
	}

	var opts cas.PutOptions
	switch strings.ToLower(strings.TrimSpace(*compress)) {
	case "", "none":
		opts.CompressZstd = false
	case "zstd":
		opts.CompressZstd = true
	default:
		fmt.Fprintf(stderr, "put: unsupported --compress value %q (want none or zstd)\n", *compress)
		return 2
	}

	repo, err := cas.Open(*repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "put failed: %v\n", err)
		return 1
	}
	defer repo.Close()

	cfg := cas.ChunkConfig{
		MinSize:    *minSize,
		TargetSize: *targetSize,
		MaxSize:    *maxSize,
	}
	res, err := repo.PutWithOptions(ctx, fs.Arg(0), fs.Arg(1), cfg, opts)
	if err != nil {
		fmt.Fprintf(stderr, "put failed: %v\n", err)
		return 1
	}

	var savingsPct float64
	if res.TotalBytes > 0 {
		savingsPct = (float64(res.DedupedBytes) / float64(res.TotalBytes)) * 100
	}
	fmt.Fprintf(stdout,
		"stored %s (version %d)\n  blake3:         %s\n  chunks:         %d total (%d new, %d deduped)\n  bytes:          %d total (%d new written, %.2f%% dedup savings)\n  packs created:  %d\n",
		res.Name, res.Version, hex.EncodeToString(res.FileBlake3[:]),
		res.TotalChunks, res.NewChunks, res.DedupedChunks,
		res.TotalBytes, res.NewBytes, savingsPct,
		res.PacksCreated,
	)
	return 0
}

func runGet(ctx context.Context, args []string, repoDefault string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repoDir := fs.String("repo", repoDefault, "CAS repository directory")
	version := fs.Int64("version", 0, "manifest version (0 = latest)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, "get: expected <name> <output_path>")
		return 2
	}

	repo, err := cas.Open(*repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "get failed: %v\n", err)
		return 1
	}
	defer repo.Close()

	name := fs.Arg(0)
	outPath := fs.Arg(1)
	if err := repo.Get(ctx, name, *version, outPath); err != nil {
		fmt.Fprintf(stderr, "get failed: %v\n", err)
		return 1
	}
	if *version > 0 {
		fmt.Fprintf(stdout, "restored %s (version %d) -> %s\n", name, *version, outPath)
	} else {
		fmt.Fprintf(stdout, "restored %s (latest) -> %s\n", name, outPath)
	}
	return 0
}

func runStats(ctx context.Context, args []string, repoDefault string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repoDir := fs.String("repo", repoDefault, "CAS repository directory")
	asJSON := fs.Bool("json", false, "output stats as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "stats: unexpected positional arguments")
		return 2
	}

	repo, err := cas.Open(*repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "stats failed: %v\n", err)
		return 1
	}
	defer repo.Close()

	st, err := repo.Stats(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "stats failed: %v\n", err)
		return 1
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(st); err != nil {
			fmt.Fprintf(stderr, "stats encode failed: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout,
		"repository:     %s (driver: %s)\n  files:          %d versions (%d unique names)\n  unique chunks:  %d\n  packs:          %d\n  logical bytes:  %d\n  stored bytes:   %d\n  dedup ratio:    %.2fx\n",
		*repoDir, cas.DriverName(),
		st.Files, st.UniqueNames,
		st.UniqueChunks,
		st.PackCount,
		st.LogicalBytes,
		st.StoredBytes,
		st.DedupRatio,
	)
	return 0
}
