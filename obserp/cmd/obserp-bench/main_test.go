package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// pinnedGross50k is the billed total, in satang, of 50,000 charge lines with the default seed.
const pinnedGross50k = 32_477_920_734

func benchmark(t *testing.T, cfg config, store ledger) *report {
	t.Helper()
	if cfg.Seed == 0 {
		cfg.Seed = 20261221
	}
	if store == nil {
		store = &memoryLedger{shards: make([]batch, cfg.Workers)}
	}
	rep, err := run(context.Background(), cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func requireTiedOut(t *testing.T, rep *report, rows int64) {
	t.Helper()
	if !rep.Pass || rep.TieOut.DriftSatang != 0 || rep.TieOut.UnbalancedEntries != 0 {
		t.Fatalf("pass=%v drift=%d unbalanced=%d checks=%+v", rep.Pass, rep.TieOut.DriftSatang, rep.TieOut.UnbalancedEntries, rep.TieOut.Checks)
	}
	if rep.TieOut.TotalDebit <= 0 || rep.TieOut.TotalDebit != rep.TieOut.TotalCredit {
		t.Fatalf("debits %d, credits %d", rep.TieOut.TotalDebit, rep.TieOut.TotalCredit)
	}
	for _, c := range rep.TieOut.Checks {
		if c.Drift != 0 || c.Left != c.Right || c.Left <= 0 {
			t.Fatalf("check %+v", c)
		}
	}
	for _, branch := range rep.Branches {
		if branch.Debit <= 0 || branch.Debit != branch.Credit {
			t.Fatalf("branch %+v does not balance", branch)
		}
	}
	if rep.Ingest.Rows != rows || rep.Ingest.Invoices <= 0 || rep.Ingest.GLLines < 2*rows || rep.Ingest.StockMoves <= 0 || rep.Ingest.RowsPerSec <= 0 || rep.Ingest.TxPerSec <= 0 || rep.Ingest.ElapsedMS <= 0 {
		t.Fatalf("ingest = %+v", rep.Ingest)
	}
	if len(rep.Latency) != 4 || len(rep.TrialBalance) != numAccounts || len(rep.Branches) != numBranches {
		t.Fatalf("report shape: %d latencies, %d accounts, %d branches", len(rep.Latency), len(rep.TrialBalance), len(rep.Branches))
	}
	for _, op := range rep.Latency {
		if op.Runs < 1 || op.P50 < 0 || op.P50 > op.P95 || op.P95 > op.P99 || op.P99 > op.Max {
			t.Fatalf("latency %+v", op)
		}
	}
	if rep.DoctorFees.Doctors != numBranches*doctorsPerBranch || rep.DoctorFees.Withholding <= 0 || rep.DoctorFees.Net+rep.DoctorFees.Withholding != rep.DoctorFees.Gross {
		t.Fatalf("doctor fees = %+v", rep.DoctorFees)
	}
	// The run must reach the replenishment path, not only the opening lots.
	if rep.Stock.Received <= int64(numBranches*numSKUs*120) || rep.Stock.Received-rep.Stock.Issued != rep.Stock.OnHand {
		t.Fatalf("stock = %+v", rep.Stock)
	}
}

func TestMemoryBenchmarkTiesOutToZeroSatang(t *testing.T) {
	rep := benchmark(t, config{Mode: "memory", Rows: 50_000, Workers: 8, Batch: 100, Iterations: 5}, nil)
	requireTiedOut(t, rep, 50_000)
	// Pinned: the same seed and row count must keep producing this workload.
	for _, c := range rep.TieOut.Checks {
		if c.Name == "Gross posted = gross stored" && c.Left == pinnedGross50k {
			return
		}
	}
	t.Fatalf("billing gross for the default seed is not the pinned %d satang: %+v", int64(pinnedGross50k), rep.TieOut.Checks)
}

func TestTotalsDoNotDependOnWorkersOrBatching(t *testing.T) {
	serial := benchmark(t, config{Mode: "memory", Rows: 50_000, Workers: 1, Batch: 1, Iterations: 1}, nil)
	parallel := benchmark(t, config{Mode: "memory", Rows: 50_000, Workers: 16, Batch: 250, Iterations: 1}, nil)
	requireTiedOut(t, serial, 50_000)
	for name, pair := range map[string][2]any{
		"trial balance": {serial.TrialBalance, parallel.TrialBalance},
		"branches":      {serial.Branches, parallel.Branches},
		"doctor fees":   {serial.DoctorFees, parallel.DoctorFees},
		"stock":         {serial.Stock, parallel.Stock},
		"invoices":      {serial.Ingest.Invoices, parallel.Ingest.Invoices},
		"gl lines":      {serial.Ingest.GLLines, parallel.Ingest.GLLines},
	} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Fatalf("%s differ between 1 and 16 workers:\n%+v\n%+v", name, pair[0], pair[1])
		}
	}
	other := benchmark(t, config{Mode: "memory", Rows: 50_000, Workers: 4, Batch: 100, Iterations: 1, Seed: 7}, nil)
	if other.TieOut.TotalDebit == serial.TieOut.TotalDebit {
		t.Fatal("a different seed produced the same ledger")
	}
	requireTiedOut(t, other, 50_000)
}

// tampered stores something other than what was posted, as a faulty ledger would.
type tampered struct {
	ledger
	batch    func(*batch)              // applied to the first batch committed
	branches func(*[numBranches]trial) // applied to the branch consolidation result
	done     bool
}

func (l *tampered) commit(ctx context.Context, worker int, b *batch) error {
	if !l.done && l.batch != nil {
		l.done = true
		l.batch(b)
	}
	return l.ledger.commit(ctx, worker, b)
}

func (l *tampered) branchBalances(ctx context.Context) ([numBranches]trial, error) {
	byBranch, err := l.ledger.branchBalances(ctx)
	if l.branches != nil {
		l.branches(&byBranch)
	}
	return byBranch, err
}

func glLineOn(b *batch, account uint8) *glLine {
	for i := range b.gl {
		if b.gl[i].Account == account {
			return &b.gl[i]
		}
	}
	panic("the first batch has no journal line on that account")
}

func doctorFeeLine(b *batch) *chargeLine {
	for i := range b.charges {
		if b.charges[i].Category == catDoctorFee {
			return &b.charges[i]
		}
	}
	panic("the first batch has no doctor fee line")
}

// Each corruption is one a grand total would hide or a real fault would cause.
// Together they must make every check row fail at least once.
func TestTieOutCatchesEveryKindOfMisposting(t *testing.T) {
	clean := benchmark(t, config{Mode: "memory", Rows: 5_000, Workers: 1, Batch: 50, Iterations: 1}, nil)
	fired := map[string]bool{}
	for name, tc := range map[string]struct {
		batch    func(*batch)
		branches func(*[numBranches]trial)
		check    string
		drift    int64 // exact satang drift, when it is known
	}{
		"one satang on a journal line":         {batch: func(b *batch) { b.gl[0].Debit++ }, check: "GL debits = GL credits, per branch", drift: 1},
		"a journal line on the wrong branch":   {batch: func(b *batch) { b.gl[0].Branch = (b.gl[0].Branch + 1) % numBranches }, check: "GL debits = GL credits, per branch"},
		"patient receivable on the insurer":    {batch: func(b *batch) { glLineOn(b, acctARPatient).Account = acctARInsurer }, check: "Patient share billed = AR patient, per branch"},
		"insurer receivable on SSO":            {batch: func(b *batch) { glLineOn(b, acctARInsurer).Account = acctARSSO }, check: "Payer share billed = AR insurer, SSO, NHSO, per branch and payer"},
		"laboratory revenue on imaging":        {batch: func(b *batch) { glLineOn(b, acctRevLab).Account = acctRevImaging }, check: "Gross billed = revenue, per branch and category"},
		"doctor fee payable booked as revenue": {batch: func(b *batch) { glLineOn(b, acctDFPayable).Account = acctRevDFShare }, check: "Doctor statements = doctor fee payable, per branch"},
		"one satang off a doctor share":        {batch: func(b *batch) { doctorFeeLine(b).DoctorShare-- }, check: "Doctor share billed = doctor fee payable, per branch", drift: 1},
		"a doctor share on a colleague": {batch: func(b *batch) {
			c := doctorFeeLine(b)
			c.Doctor = int32(c.Branch)*doctorsPerBranch + c.Doctor%doctorsPerBranch + 1
		}, check: "Doctor fee aggregation = doctor shares posted, per doctor"},
		"hospital share booked short":      {batch: func(b *batch) { glLineOn(b, acctRevDFShare).Credit-- }, check: "Hospital share of doctor fees = revenue, per branch", drift: 1},
		"one satang on a stock move":       {batch: func(b *batch) { b.moves[0].Cost++ }, check: "FEFO issue cost = COGS, per branch", drift: 1},
		"inventory relieved short":         {batch: func(b *batch) { glLineOn(b, acctInventory).Credit-- }, check: "COGS = inventory relieved, per branch", drift: 1},
		"a branch ledger that disagrees":   {branches: func(byBranch *[numBranches]trial) { byBranch[3][acctRevLab].Credit++ }, check: "Branch ledgers = group trial balance, per account", drift: 1},
		"one satang on a charge line":      {batch: func(b *batch) { b.charges[0].Gross++ }, check: "Gross posted = gross stored", drift: 1},
		"a lost charge line":               {batch: func(b *batch) { b.charges = b.charges[:len(b.charges)-1] }, check: "Charge lines posted = stored"},
		"a lost journal line":              {batch: func(b *batch) { b.gl = b.gl[:len(b.gl)-1] }, check: "GL lines posted = stored"},
		"a lost stock move":                {batch: func(b *batch) { b.moves = b.moves[:len(b.moves)-1] }, check: "Stock moves posted = stored"},
		"a stock move on the wrong SKU":    {batch: func(b *batch) { b.moves[0].SKU = (b.moves[0].SKU + 1) % numSKUs }, check: "Pharmacy qty billed = FEFO qty issued, per shelf"},
		"a stock move on the wrong branch": {batch: func(b *batch) { b.moves[0].Branch = (b.moves[0].Branch + 1) % numBranches }, check: "FEFO qty issued = allocator count, per shelf"},
	} {
		store := &tampered{ledger: &memoryLedger{shards: make([]batch, 1)}, batch: tc.batch, branches: tc.branches}
		rep := benchmark(t, clean.Config, store)
		if rep.Pass || !strings.Contains(rep.markdown(), "**FAIL: drift ") {
			t.Fatalf("%s: the tie-out passed", name)
		}
		named := false
		for _, c := range rep.TieOut.Checks {
			if c.Drift != 0 {
				fired[c.Name] = true
				named = named || c.Name == tc.check && (tc.drift == 0 || c.Drift == tc.drift)
			}
		}
		if !named {
			t.Fatalf("%s: check %q did not report the drift: %+v", name, tc.check, rep.TieOut.Checks)
		}
	}
	for _, c := range clean.TieOut.Checks {
		if !fired[c.Name] {
			t.Errorf("no corruption made %q fail: it adds no evidence", c.Name)
		}
	}
	// An unbalanced entry is counted even when the totals still agree.
	store := &tampered{ledger: &memoryLedger{shards: make([]batch, 1)}, batch: func(b *batch) {
		b.gl[0].Debit++
		for i := range b.gl {
			if b.gl[i].Entry != b.gl[0].Entry && b.gl[i].Account == b.gl[0].Account && b.gl[i].Branch == b.gl[0].Branch {
				b.gl[i].Debit--
				return
			}
		}
		panic("no second entry on the same account and branch")
	}}
	if rep := benchmark(t, clean.Config, store); rep.Pass || rep.TieOut.UnbalancedEntries != 2 {
		t.Fatalf("offsetting entries: pass=%v unbalanced=%d", rep.Pass, rep.TieOut.UnbalancedEntries)
	}
}

func TestCLIWritesMarkdownAndJSON(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "report")
	var stdout bytes.Buffer
	if err := cli(context.Background(), []string{"--rows", "50000", "--workers", "8", "--mode", "memory", "-iterations", "3", "-json", "-out", dir}, &stdout); err != nil {
		t.Fatal(err)
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, "obserp-bench.json"))
	if err != nil || !bytes.Equal(onDisk, stdout.Bytes()) {
		t.Fatalf("JSON on disk differs from stdout: %v", err)
	}
	var rep report
	decoder := json.NewDecoder(&stdout)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&rep); err != nil {
		t.Fatal(err)
	}
	requireTiedOut(t, &rep, 50_000)
	if rep.Tool != "obserp-bench" || rep.Config.Mode != "memory" || rep.Config.Workers != 8 || rep.Host.Postgres != nil {
		t.Fatalf("report header = %+v %+v", rep.Config, rep.Host)
	}
	if _, err := time.Parse(time.RFC3339, rep.StartedAt); err != nil {
		t.Fatal(err)
	}
	// Money is integer satang in the JSON, never a decimal number.
	if regexp.MustCompile(`satang": -?[0-9]+[.eE]`).Match(onDisk) {
		t.Fatal("a satang amount was written as a decimal number")
	}
	if !bytes.Contains(onDisk, []byte(`"drift_satang": 0,`)) || !bytes.Contains(onDisk, []byte(`"pass": true`)) {
		t.Fatal("the JSON report does not state zero drift and pass")
	}
	markdown, err := os.ReadFile(filepath.Join(dir, "obserp-bench.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"**PASS: drift 0 satang, 0 unbalanced journal entries", "| Rows/sec |", "| TX/sec |", "| Trial balance | 3 |", "| Doctor fee aggregation | 3 |", "| p50 | p95 | p99 |", "| GL debits = GL credits, per branch | satang |", "| Longstay |", "| **Total** |"} {
		if !bytes.Contains(markdown, []byte(want)) {
			t.Fatalf("Markdown report lacks %q:\n%s", want, markdown)
		}
	}
	for _, bad := range [][]string{{"-rows", "0"}, {"-workers", "0"}, {"-workers", "257"}, {"-batch", "0"}, {"-iterations", "0"}, {"-mode", "odoo"}} {
		if err := cli(context.Background(), append([]string{"-rows", "10"}, bad...), &stdout); err == nil {
			t.Fatalf("%v was accepted", bad)
		}
	}
	// A reserved port is refused by the guard itself, before anything dials it.
	err = cli(context.Background(), []string{"-mode", "postgres", "-dsn", "postgres://bench@127.0.0.1:54329/obserp_bench"}, &stdout)
	if err == nil || !strings.Contains(err.Error(), "refusing port 54329") {
		t.Fatalf("the production port was not refused by the guard: %v", err)
	}
	// A connection string typed without -dsn is not echoed back.
	err = cli(context.Background(), []string{"postgres://bench:hunter2secret@127.0.0.1:55432/obserp_bench"}, &stdout)
	if err == nil || strings.Contains(err.Error(), "hunter2secret") {
		t.Fatalf("a positional connection string must be refused without echoing it: %v", err)
	}
}

func TestInterruptStopsTheClosingQueries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := &tampered{ledger: &memoryLedger{shards: make([]batch, 1)}, branches: func(*[numBranches]trial) { cancel() }}
	rep, err := run(ctx, config{Mode: "memory", Rows: 2_000, Workers: 1, Batch: 50, Iterations: 1_000, Seed: 1}, store)
	if rep != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled run returned %v, %v", rep, err)
	}
}

func TestSplitsNeverLoseASatang(t *testing.T) {
	for _, amount := range []int64{1, 2, 3, 7, 99, 100, 101, 9_999, 10_000, 10_001, 123_457, 12_000_000, 899_999_999_999} {
		for bps := int64(0); bps <= 10_000; bps += 125 {
			part, rest := split(amount, bps)
			if part < 0 || rest < 0 || part+rest != amount {
				t.Fatalf("split(%d, %d) = %d + %d", amount, bps, part, rest)
			}
		}
	}
	if part, rest := split(101, 7_000); part != 70 || rest != 31 {
		t.Fatalf("split(101, 7000) = %d + %d", part, rest)
	}
	// 3% withholding, half a satang rounds up.
	for amount, want := range map[int64]int64{0: 0, 16: 0, 17: 1, 49: 1, 50: 2, 100: 3, 10_000: 300, 123_456: 3_704} {
		if got := withholding(amount); got != want {
			t.Fatalf("withholding(%d) = %d, want %d", amount, got, want)
		}
	}
}

func TestShelfIssuesTheEarliestExpiryFirst(t *testing.T) {
	var s shelf
	s.receive(180, 10) // lot 1
	s.receive(60, 10)  // lot 2 expires first
	s.receive(120, 10) // lot 3
	s.receive(60, 5)   // lot 4: same expiry as lot 2, received later
	if got := s.issue(4, nil); !reflect.DeepEqual(got, []pick{{2, 4}}) {
		t.Fatalf("first issue = %v", got)
	}
	if got := s.issue(13, nil); !reflect.DeepEqual(got, []pick{{2, 6}, {4, 5}, {3, 2}}) {
		t.Fatalf("issue across lots = %v", got)
	}
	// 18 left on hand; 25 empties the shelf and takes 7 from a new lot that expires last.
	got := s.issue(25, nil)
	if !reflect.DeepEqual(got, []pick{{3, 8}, {1, 10}, {5, 7}}) {
		t.Fatalf("issue past the shelf = %v", got)
	}
	if s.lots[0] != (lot{5, 270, 113}) || s.received != 155 || s.issued != 42 {
		t.Fatalf("shelf = %+v received %d issued %d", s.lots, s.received, s.issued)
	}
}

func TestPercentilesUseNearestRank(t *testing.T) {
	samples := make([]time.Duration, 100)
	for i := range samples {
		samples[i] = time.Duration(100-i) * time.Millisecond // unsorted on purpose
	}
	if got := percentiles(samples); got != (latency{Runs: 100, P50: 50, P95: 95, P99: 99, Max: 100}) {
		t.Fatalf("percentiles = %+v", got)
	}
	if got := percentiles([]time.Duration{1500 * time.Microsecond}); got != (latency{Runs: 1, P50: 1.5, P95: 1.5, P99: 1.5, Max: 1.5}) {
		t.Fatalf("single sample = %+v", got)
	}
	if got := percentiles(nil); got != (latency{}) {
		t.Fatalf("no samples = %+v", got)
	}
	for number, want := range map[string]string{"0": "0", "999": "999", "1000": "1,000", "-1234": "-1,234", "1234567.89": "1,234,567.89", "-100000.05": "-100,000.05"} {
		if got := group(number); got != want {
			t.Fatalf("group(%s) = %s", number, got)
		}
	}
}

func TestPostgresModeRefusesRealDatabases(t *testing.T) {
	// pgx also reads these, so a developer's own settings must not leak in.
	for _, key := range []string{"PGHOST", "PGPORT", "PGDATABASE", "PGUSER", "PGPASSWORD", "PGPASSFILE", "PGSERVICE", "PGSERVICEFILE", "PGSSLMODE", "PGAPPNAME", "PGTARGETSESSIONATTRS"} {
		t.Setenv(key, "")
	}
	for dsn, allowed := range map[string]bool{
		"postgres://bench@127.0.0.1:55432/obserp_bench?sslmode=disable":       true,
		"postgres://bench@127.0.0.1:55432/obserp_bench_dec21?sslmode=disable": true,
		"host=/tmp port=55432 user=bench dbname=obserp_bench":                 true,
		"postgres://bench@127.0.0.1:54329/obserp_bench?sslmode=disable":       false, // production
		"postgres://bench@127.0.0.1:54429/obserp_bench?sslmode=disable":       false, // development
		"postgres://bench@127.0.0.1:54339/obserp_bench?sslmode=disable":       false, // demo
		"host=/tmp port=54329 user=bench dbname=obserp_bench":                 false,
		"postgres://bench@127.0.0.1:55432,127.0.0.1:54329/obserp_bench":       false, // a fallback host
		"postgres://bench@127.0.0.1:55432/boombignose?sslmode=disable":        false,
		"postgres://bench@127.0.0.1:55432/postgres?sslmode=disable":           false,
		"postgres://bench@127.0.0.1:55432/my_obserp_bench?sslmode=disable":    false,
	} {
		config, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := guardTarget(config); (err == nil) != allowed {
			t.Fatalf("%s: allowed = %v, err = %v", dsn, allowed, err)
		}
	}
	if _, err := openPostgres(context.Background(), "postgres://bench:hunter2secret@127.0.0.1:99999/obserp_bench", 1); err == nil || strings.Contains(err.Error(), "hunter2secret") {
		t.Fatalf("an invalid connection string must be refused without echoing it: %v", err)
	}
}

// TestPostgresBenchmarkTiesOut needs a throwaway cluster, for example the one
// in README.md: OBSERP_BENCH_TEST_DSN=postgres://bench@127.0.0.1:55432/obserp_bench
func TestPostgresBenchmarkTiesOut(t *testing.T) {
	dsn := os.Getenv("OBSERP_BENCH_TEST_DSN")
	if dsn == "" {
		t.Skip("set OBSERP_BENCH_TEST_DSN to a throwaway database named obserp_bench*")
	}
	ctx := context.Background()
	store, err := openPostgres(ctx, dsn, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer store.pool.Close()
	cfg := config{Mode: "postgres", Rows: 50_000, Workers: 8, Batch: 100, Iterations: 3}
	rep := benchmark(t, cfg, store)
	requireTiedOut(t, rep, 50_000)
	// The database holds exactly the ledger the in-memory engine computes.
	memory := benchmark(t, cfg, nil)
	if !reflect.DeepEqual(rep.TrialBalance, memory.TrialBalance) || !reflect.DeepEqual(rep.Branches, memory.Branches) || rep.DoctorFees != memory.DoctorFees || rep.Stock != memory.Stock {
		t.Fatalf("postgres and memory ledgers differ:\n%+v\n%+v", rep.TrialBalance, memory.TrialBalance)
	}
	if settings, err := store.settings(ctx); err != nil || settings["server_version"] == "" || settings["fsync"] == "" {
		t.Fatalf("settings = %v, %v", settings, err)
	}
	// A cluster that hosts the ERP database is refused, whatever its port.
	if _, err := store.pool.Exec(ctx, `create database boombignose`); err != nil {
		t.Fatal(err)
	}
	defer store.pool.Exec(ctx, `drop database boombignose`)
	if refused, err := openPostgres(ctx, dsn, 1); err == nil || !strings.Contains(err.Error(), "hosts the boombignose ERP database") {
		if refused != nil {
			refused.pool.Close()
		}
		t.Fatalf("a cluster with the ERP database was accepted: %v", err)
	}
	// The database itself refuses an unbalanced or two-sided journal line.
	for _, bad := range []string{
		`insert into obserp_bench.gl_lines values (-1, 1, 0, 0, 5, 5)`,
		`insert into obserp_bench.gl_lines values (-1, 1, 0, 0, 0, 0)`,
		`insert into obserp_bench.charge_lines values (-1, -1, 0, 0, 0, 0, 0, 0, 0, 100, 60, 39, 0)`,
	} {
		if _, err := store.pool.Exec(ctx, bad); err == nil {
			t.Fatalf("the schema accepted: %s", bad)
		}
	}
}
