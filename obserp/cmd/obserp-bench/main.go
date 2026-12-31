// obserp-bench measures high-transaction hospital back-office posting:
// billing ingestion, the double-entry journal, FEFO pharmacy stock and doctor
// fee aggregation, then proves the ledger ties out to zero satang.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	_ "github.com/Boom-Vitt/obserp/internal/envcompat"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := cli(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "obserp-bench:", err)
		os.Exit(1)
	}
}

func cli(ctx context.Context, args []string, stdout io.Writer) error {
	var cfg config
	flags := flag.NewFlagSet("obserp-bench", flag.ContinueOnError)
	flags.StringVar(&cfg.Mode, "mode", "memory", "memory (self-contained) or postgres (COPY into a test database)")
	flags.Int64Var(&cfg.Rows, "rows", 100_000, "hospital charge lines to post")
	flags.IntVar(&cfg.Workers, "workers", 16, "concurrent posting workers")
	flags.IntVar(&cfg.Batch, "batch", 100, "invoices per atomic commit")
	flags.IntVar(&cfg.Iterations, "iterations", 100, "timed runs of each closing query")
	flags.Uint64Var(&cfg.Seed, "seed", 20261221, "workload seed; the same seed gives the same satang totals")
	dsn := flags.String("dsn", "", "postgres mode: connection string of a database named obserp_bench*; keep the password in PGPASSWORD")
	out := flags.String("out", "", "directory for obserp-bench.json and obserp-bench.md")
	asJSON := flags.Bool("json", false, "print JSON instead of Markdown")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		// Not echoed: a connection string typed without -dsn may hold a password.
		return errors.New("unexpected argument; every option is a flag")
	}
	if cfg.Rows < 1 || cfg.Rows > 100_000_000 || cfg.Workers < 1 || cfg.Workers > 256 || cfg.Batch < 1 || cfg.Batch > 100_000 || cfg.Iterations < 1 || cfg.Iterations > 10_000 {
		return errors.New("need 1..100000000 rows, 1..256 workers, 1..100000 invoices per batch and 1..10000 iterations")
	}

	var store ledger
	var postgres map[string]string
	switch cfg.Mode {
	case "memory":
		store = &memoryLedger{shards: make([]batch, cfg.Workers)}
	case "postgres":
		pg, err := openPostgres(ctx, *dsn, cfg.Workers)
		if err != nil {
			return err
		}
		defer pg.pool.Close()
		if postgres, err = pg.settings(ctx); err != nil {
			return err
		}
		store = pg
	default:
		return errors.New("-mode must be memory or postgres")
	}

	rep, err := run(ctx, cfg, store)
	if err != nil {
		return err
	}
	rep.Host.Postgres = postgres
	body, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(*out, "obserp-bench.json"), body, 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(*out, "obserp-bench.md"), []byte(rep.markdown()), 0o644); err != nil {
			return err
		}
	}
	if *asJSON {
		_, err = stdout.Write(body)
	} else {
		_, err = io.WriteString(stdout, rep.markdown())
	}
	if err != nil {
		return err
	}
	if !rep.Pass {
		return fmt.Errorf("tie-out failed: drift %d satang, %d unbalanced journal entries", rep.TieOut.DriftSatang, rep.TieOut.UnbalancedEntries)
	}
	return nil
}

// tally is what the workers posted, counted before the ledger stores it.
type tally struct {
	invoices, glLines, stockMoves int64
	gross                         int64   // satang
	fees                          []int64 // doctor share in satang, by doctor id
}

func newTally() tally { return tally{fees: make([]int64, numBranches*doctorsPerBranch+1)} }

func (t *tally) count(b *batch, invoices int64) {
	t.invoices += invoices
	t.glLines += int64(len(b.gl))
	t.stockMoves += int64(len(b.moves))
	for i := range b.charges {
		c := &b.charges[i]
		t.gross += c.Gross
		t.fees[c.Doctor] += c.DoctorShare
	}
}

func (t *tally) add(o tally) {
	t.invoices += o.invoices
	t.glLines += o.glLines
	t.stockMoves += o.stockMoves
	t.gross += o.gross
	for doctor, share := range o.fees {
		t.fees[doctor] += share
	}
}

// run posts the workload, times the closing queries and reconciles the result.
func run(ctx context.Context, cfg config, store ledger) (*report, error) {
	rep := &report{Tool: "obserp-bench", StartedAt: time.Now().UTC().Format(time.RFC3339), Config: cfg}
	rep.Host.Go, rep.Host.OS, rep.Host.Arch, rep.Host.CPUs = runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU()

	work := newWorkload(cfg.Seed, cfg.Rows)
	invoices, size := work.invoices(), int64(cfg.Batch)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var next atomic.Int64
	var workers sync.WaitGroup
	failures := make([]error, cfg.Workers)
	latencies := make([][]time.Duration, cfg.Workers)
	produced := make([]tally, cfg.Workers)
	for worker := range produced {
		produced[worker] = newTally()
	}
	start := time.Now()
	for worker := range cfg.Workers {
		workers.Go(func() {
			var b batch
			for ctx.Err() == nil {
				first := next.Add(size) - size
				if first >= invoices {
					return
				}
				last := min(first+size, invoices)
				began := time.Now()
				b.reset()
				for n := first; n < last; n++ {
					work.post(n, &b)
				}
				produced[worker].count(&b, last-first)
				if err := store.commit(ctx, worker, &b); err != nil {
					failures[worker] = err
					cancel()
					return
				}
				latencies[worker] = append(latencies[worker], time.Since(began))
			}
		})
	}
	workers.Wait()
	elapsed := max(time.Since(start), time.Nanosecond) // a coarse clock must not divide by zero
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	total := newTally()
	var commits []time.Duration
	for worker := range cfg.Workers {
		total.add(produced[worker])
		commits = append(commits, latencies[worker]...)
	}
	rep.Ingest.Rows, rep.Ingest.Invoices, rep.Ingest.GLLines, rep.Ingest.StockMoves, rep.Ingest.Commits = cfg.Rows, total.invoices, total.glLines, total.stockMoves, len(commits)
	rep.Ingest.ElapsedMS = milliseconds(elapsed)
	rep.Ingest.RowsPerSec = float64(cfg.Rows) / elapsed.Seconds()
	rep.Ingest.StoredRowsPerSec = float64(cfg.Rows+total.glLines+total.stockMoves) / elapsed.Seconds()
	rep.Ingest.TxPerSec = float64(total.invoices) / elapsed.Seconds()
	rep.Latency = append(rep.Latency, timedOperation{fmt.Sprintf("Post + commit one batch (%d invoices)", cfg.Batch), percentiles(commits)})

	if err := store.analyze(ctx); err != nil {
		return nil, err
	}
	var tb trial
	var byBranch [numBranches]trial
	var fees []int64
	for _, query := range []struct {
		name string
		run  func() error
	}{
		{"Trial balance", func() (err error) { tb, err = store.trialBalance(ctx); return }},
		{"Branch consolidation (7 branches)", func() (err error) { byBranch, err = store.branchBalances(ctx); return }},
		{"Doctor fee aggregation", func() (err error) { fees, err = store.doctorFees(ctx); return }},
	} {
		samples := make([]time.Duration, cfg.Iterations)
		for i := range samples {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			began := time.Now()
			if err := query.run(); err != nil {
				return nil, fmt.Errorf("%s: %w", query.name, err)
			}
			samples[i] = time.Since(began)
		}
		rep.Latency = append(rep.Latency, timedOperation{query.name, percentiles(samples)})
	}

	stored, err := store.totals(ctx)
	if err != nil {
		return nil, err
	}
	rep.tieOut(total, work, stored, tb, byBranch, fees)
	return rep, nil
}
