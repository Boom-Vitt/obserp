package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/money"
)

type config struct {
	Mode       string `json:"mode"`
	Rows       int64  `json:"rows"`
	Workers    int    `json:"workers"`
	Batch      int    `json:"batch_invoices"`
	Iterations int    `json:"query_iterations"`
	Seed       uint64 `json:"seed"`
}

// latency is in milliseconds. Timings and rates are the only floating-point
// values in the report; money is always integer satang.
type latency struct {
	Runs int     `json:"runs"`
	P50  float64 `json:"p50_ms"`
	P95  float64 `json:"p95_ms"`
	P99  float64 `json:"p99_ms"`
	Max  float64 `json:"max_ms"`
}

type timedOperation struct {
	Name string `json:"name"`
	latency
}

type check struct {
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	Left  int64  `json:"left"`
	Right int64  `json:"right"`
	Drift int64  `json:"drift"`
}

type accountBalance struct {
	Code string `json:"code"`
	Name string `json:"name"`
	balance
}

type branchBalance struct {
	Branch string `json:"branch"`
	balance
}

type report struct {
	Tool      string `json:"tool"`
	StartedAt string `json:"started_at"`
	Config    config `json:"config"`
	Host      struct {
		Go       string            `json:"go"`
		OS       string            `json:"os"`
		Arch     string            `json:"arch"`
		CPUs     int               `json:"cpus"`
		Postgres map[string]string `json:"postgres,omitempty"`
	} `json:"host"`
	Ingest struct {
		Rows       int64   `json:"rows"`
		Invoices   int64   `json:"invoices"`
		GLLines    int64   `json:"gl_lines"`
		StockMoves int64   `json:"stock_moves"`
		Commits    int     `json:"commits"`
		ElapsedMS  float64 `json:"elapsed_ms"`
		RowsPerSec float64 `json:"rows_per_sec"`
		// StoredRowsPerSec also counts the GL lines and stock moves written.
		StoredRowsPerSec float64 `json:"stored_rows_per_sec"`
		TxPerSec         float64 `json:"tx_per_sec"`
	} `json:"ingest"`
	Latency []timedOperation `json:"latency"`
	TieOut  struct {
		TotalDebit        int64   `json:"total_debit_satang"`
		TotalCredit       int64   `json:"total_credit_satang"`
		DriftSatang       int64   `json:"drift_satang"`
		UnbalancedEntries int64   `json:"unbalanced_entries"`
		Checks            []check `json:"checks"`
	} `json:"tie_out"`
	TrialBalance []accountBalance `json:"trial_balance"`
	Branches     []branchBalance  `json:"branch_consolidation"`
	DoctorFees   struct {
		Doctors     int   `json:"doctors"`
		Gross       int64 `json:"gross_satang"`
		Withholding int64 `json:"withholding_satang"`
		Net         int64 `json:"net_payable_satang"`
	} `json:"doctor_fees"`
	Stock struct {
		Received int64 `json:"received_units"`
		Issued   int64 `json:"issued_units"`
		OnHand   int64 `json:"on_hand_units"`
	} `json:"stock"`
	Pass bool `json:"pass"`
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Nanoseconds()) / 1e6
}

// percentiles uses the nearest-rank method on the sorted samples.
func percentiles(samples []time.Duration) latency {
	if len(samples) == 0 {
		return latency{}
	}
	slices.Sort(samples)
	at := func(percent int) float64 {
		return milliseconds(samples[(len(samples)*percent+99)/100-1])
	}
	return latency{Runs: len(samples), P50: at(50), P95: at(95), P99: at(99), Max: at(100)}
}

// tieOut fills the reconciliation and decides Pass. Every figure is read back
// from what the ledger stored and compared cell by cell (per branch, account,
// category, payer, doctor or shelf), so a line posted to the wrong place
// cannot hide inside a correct grand total.
func (r *report) tieOut(posted tally, work *workload, stored storedTotals, tb trial, byBranch [numBranches]trial, fees []int64) {
	// add compares two series; drift is the sum of the absolute differences.
	add := func(name, unit string, left, right []int64) {
		c := check{Name: name, Unit: unit}
		for i := range left {
			c.Left += left[i]
			c.Right += right[i]
			c.Drift += abs(left[i] - right[i])
		}
		r.TieOut.Checks = append(r.TieOut.Checks, c)
	}
	series := func(cells int) []int64 { return make([]int64, cells) }

	// The journal, by branch.
	glDebit, glCredit := series(numBranches), series(numBranches)
	arPatient, arPayer := series(numBranches), series(numBranches*numPayers)
	revenue, dfPayable, dfRevenue := series(numBranches*numCategories), series(numBranches), series(numBranches)
	cogs, inventory := series(numBranches), series(numBranches)
	branchSum, group := series(2*numAccounts), series(2*numAccounts)
	for branch := range numBranches {
		ledger := byBranch[branch]
		for account, line := range ledger {
			glDebit[branch] += line.Debit
			glCredit[branch] += line.Credit
			branchSum[2*account] += line.Debit
			branchSum[2*account+1] += line.Credit
		}
		arPatient[branch] = ledger[acctARPatient].Debit
		for payer := payerInsurer; payer < numPayers; payer++ {
			arPayer[branch*numPayers+payer] = ledger[payerAccount[payer]].Debit
		}
		for category := range numCategories {
			if category != catDoctorFee {
				revenue[branch*numCategories+category] = ledger[revenueAccount[category]].Credit
			}
		}
		dfPayable[branch], dfRevenue[branch] = ledger[acctDFPayable].Credit, ledger[acctRevDFShare].Credit
		cogs[branch], inventory[branch] = ledger[acctCOGS].Debit, ledger[acctInventory].Credit
		r.Branches = append(r.Branches, branchBalance{branchNames[branch], balance{glDebit[branch], glCredit[branch]}})
	}
	for account, line := range tb {
		group[2*account], group[2*account+1] = line.Debit, line.Credit
		r.TieOut.TotalDebit += line.Debit
		r.TieOut.TotalCredit += line.Credit
		r.TrialBalance = append(r.TrialBalance, accountBalance{chart[account].Code, chart[account].Name, line})
	}

	// The billing subledger, by branch.
	var gross int64
	patient, payerShare := series(numBranches), series(numBranches*numPayers)
	billedRevenue, doctorShare, hospitalShare := series(numBranches*numCategories), series(numBranches), series(numBranches)
	for branch := range numBranches {
		for category := range numCategories {
			for payer, cell := range stored.Billing[branch][category] {
				gross += cell.Gross
				patient[branch] += cell.Patient
				payerShare[branch*numPayers+payer] += cell.Payer
				doctorShare[branch] += cell.DoctorShare
				if category == catDoctorFee {
					hospitalShare[branch] += cell.Gross - cell.DoctorShare
				} else {
					billedRevenue[branch*numCategories+category] += cell.Gross
				}
			}
		}
	}

	// Doctor statements from the aggregation query.
	statements := series(numBranches)
	for doctor, share := range fees {
		if share > 0 {
			wht := withholding(share)
			r.DoctorFees.Doctors++
			r.DoctorFees.Gross += share
			r.DoctorFees.Withholding += wht
			r.DoctorFees.Net += share - wht
			statements[(doctor-1)/doctorsPerBranch] += share
		}
	}

	// The FEFO allocator's own count, by shelf.
	allocated := series(len(work.shelves))
	for i := range work.shelves {
		shelf := &work.shelves[i]
		allocated[i] = shelf.issued
		r.Stock.Received += shelf.received
		r.Stock.Issued += shelf.issued
		for _, lot := range shelf.lots {
			r.Stock.OnHand += int64(lot.qty)
		}
	}

	add("GL debits = GL credits, per branch", "satang", glDebit, glCredit)
	add("Patient share billed = AR patient, per branch", "satang", patient, arPatient)
	add("Payer share billed = AR insurer, SSO, NHSO, per branch and payer", "satang", payerShare, arPayer)
	add("Gross billed = revenue, per branch and category", "satang", billedRevenue, revenue)
	add("Doctor share billed = doctor fee payable, per branch", "satang", doctorShare, dfPayable)
	add("Hospital share of doctor fees = revenue, per branch", "satang", hospitalShare, dfRevenue)
	add("Doctor statements = doctor fee payable, per branch", "satang", statements, dfPayable)
	add("Doctor fee aggregation = doctor shares posted, per doctor", "satang", fees, posted.fees)
	add("FEFO issue cost = COGS, per branch", "satang", stored.StockCost[:], cogs)
	add("COGS = inventory relieved, per branch", "satang", cogs, inventory)
	add("Branch ledgers = group trial balance, per account", "satang", branchSum, group)
	add("Gross posted = gross stored", "satang", []int64{posted.gross}, []int64{gross})
	add("Charge lines posted = stored", "rows", []int64{r.Config.Rows}, []int64{stored.Rows})
	add("GL lines posted = stored", "rows", []int64{posted.glLines}, []int64{stored.GLLines})
	add("Stock moves posted = stored", "rows", []int64{posted.stockMoves}, []int64{stored.StockMoves})
	add("Pharmacy qty billed = FEFO qty issued, per shelf", "units", stored.Dispensed, stored.Issued)
	add("FEFO qty issued = allocator count, per shelf", "units", stored.Issued, allocated)

	r.TieOut.UnbalancedEntries = stored.UnbalancedEntries
	r.Pass = stored.UnbalancedEntries == 0
	for _, c := range r.TieOut.Checks {
		if c.Unit == "satang" {
			r.TieOut.DriftSatang = max(r.TieOut.DriftSatang, c.Drift)
		}
		r.Pass = r.Pass && c.Drift == 0
	}
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// group adds thousands separators to a decimal number such as -1234567.89.
func group(number string) string {
	whole, fraction, _ := strings.Cut(number, ".")
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	var out strings.Builder
	for i, digit := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	if fraction != "" {
		return sign + out.String() + "." + fraction
	}
	return sign + out.String()
}

func count(n int64) string { return group(strconv.FormatInt(n, 10)) }
func baht(satang int64) string {
	return group(money.FormatBaht(money.Satang(satang)))
}

func (r *report) markdown() string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("# obserp-bench: hospital high-transaction benchmark")
	line("")
	line("Mode `%s` · %s charge lines · %d workers · %d invoices per commit · seed %d", r.Config.Mode, count(r.Config.Rows), r.Config.Workers, r.Config.Batch, r.Config.Seed)
	line("")
	line("%s · %s %s/%s · %d CPUs", r.StartedAt, r.Host.Go, r.Host.OS, r.Host.Arch, r.Host.CPUs)
	if len(r.Host.Postgres) > 0 {
		names := make([]string, 0, len(r.Host.Postgres))
		for name := range r.Host.Postgres {
			names = append(names, name)
		}
		slices.Sort(names)
		for i, name := range names {
			names[i] = name + "=" + r.Host.Postgres[name]
		}
		line("")
		line("PostgreSQL: %s", strings.Join(names, ", "))
	}
	line("")
	if r.Pass {
		line("**PASS: drift %d satang, %d unbalanced journal entries, debits = credits = THB %s**", r.TieOut.DriftSatang, r.TieOut.UnbalancedEntries, baht(r.TieOut.TotalDebit))
	} else {
		line("**FAIL: drift %d satang, %d unbalanced journal entries**", r.TieOut.DriftSatang, r.TieOut.UnbalancedEntries)
	}
	line("")
	line("## Ingestion")
	line("")
	line("| Metric | Value |")
	line("|---|---:|")
	line("| Charge lines (rows) | %s |", count(r.Ingest.Rows))
	line("| Invoices (TX: one balanced journal entry each) | %s |", count(r.Ingest.Invoices))
	line("| GL lines | %s |", count(r.Ingest.GLLines))
	line("| FEFO stock moves | %s |", count(r.Ingest.StockMoves))
	line("| Commits | %s |", count(int64(r.Ingest.Commits)))
	line("| Elapsed ms | %s |", group(strconv.FormatFloat(r.Ingest.ElapsedMS, 'f', 1, 64)))
	line("| Rows/sec | %s |", group(strconv.FormatFloat(r.Ingest.RowsPerSec, 'f', 0, 64)))
	line("| Stored rows/sec (charge + GL + stock) | %s |", group(strconv.FormatFloat(r.Ingest.StoredRowsPerSec, 'f', 0, 64)))
	line("| TX/sec | %s |", group(strconv.FormatFloat(r.Ingest.TxPerSec, 'f', 0, 64)))
	line("")
	line("## Latency (ms)")
	line("")
	line("| Operation | Runs | p50 | p95 | p99 | max |")
	line("|---|---:|---:|---:|---:|---:|")
	for _, op := range r.Latency {
		line("| %s | %s | %.3f | %.3f | %.3f | %.3f |", op.Name, count(int64(op.Runs)), op.P50, op.P95, op.P99, op.Max)
	}
	line("")
	line("## Tie-out")
	line("")
	line("| Check | Unit | Left | Right | Drift |")
	line("|---|---|---:|---:|---:|")
	for _, c := range r.TieOut.Checks {
		line("| %s | %s | %s | %s | %s |", c.Name, c.Unit, count(c.Left), count(c.Right), count(c.Drift))
	}
	line("")
	line("## Trial balance (THB)")
	line("")
	line("| Account | Debit | Credit |")
	line("|---|---:|---:|")
	for _, account := range r.TrialBalance {
		line("| %s %s | %s | %s |", account.Code, account.Name, baht(account.Debit), baht(account.Credit))
	}
	line("| **Total** | **%s** | **%s** |", baht(r.TieOut.TotalDebit), baht(r.TieOut.TotalCredit))
	line("")
	line("## Branch consolidation (THB)")
	line("")
	line("| Branch | Debit | Credit |")
	line("|---|---:|---:|")
	for _, branch := range r.Branches {
		line("| %s | %s | %s |", branch.Branch, baht(branch.Debit), baht(branch.Credit))
	}
	line("")
	line("## Doctor fees and stock")
	line("")
	line("| Metric | Value |")
	line("|---|---:|")
	line("| Doctors with a statement | %s |", count(int64(r.DoctorFees.Doctors)))
	line("| Doctor share (THB) | %s |", baht(r.DoctorFees.Gross))
	line("| Withholding %d.%02d%% (THB) | %s |", whtBps/100, whtBps%100, baht(r.DoctorFees.Withholding))
	line("| Net payable (THB) | %s |", baht(r.DoctorFees.Net))
	line("| Stock received (units) | %s |", count(r.Stock.Received))
	line("| Stock issued FEFO (units) | %s |", count(r.Stock.Issued))
	line("| Stock on hand (units) | %s |", count(r.Stock.OnHand))
	return b.String()
}
