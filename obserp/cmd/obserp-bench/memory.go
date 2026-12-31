package main

import "context"

type balance struct {
	Debit  int64 `json:"debit_satang"`
	Credit int64 `json:"credit_satang"`
}

type trial [numAccounts]balance

type billed struct{ Gross, Patient, Payer, DoctorShare int64 } // satang

// storedTotals is read back from what the ledger holds, never from the generator.
type storedTotals struct {
	Rows, GLLines, StockMoves, UnbalancedEntries int64
	Billing                                      [numBranches][numCategories][numPayers]billed // charge lines
	StockCost                                    [numBranches]int64                            // satang on stock moves
	Dispensed, Issued                            []int64                                       // units by shelf: pharmacy charge lines, stock moves
}

func newStoredTotals() storedTotals {
	return storedTotals{Dispensed: make([]int64, numBranches*numSKUs), Issued: make([]int64, numBranches*numSKUs)}
}

// ledger stores posted batches and answers the closing queries.
type ledger interface {
	commit(ctx context.Context, worker int, b *batch) error // one atomic batch
	analyze(ctx context.Context) error                      // refresh planner statistics after the load
	trialBalance(ctx context.Context) (trial, error)
	branchBalances(ctx context.Context) ([numBranches]trial, error)
	doctorFees(ctx context.Context) ([]int64, error) // doctor share in satang, indexed by doctor id
	totals(ctx context.Context) (storedTotals, error)
}

// memoryLedger keeps one append-only shard per worker, so writers never share
// a lock. Every query is a full scan of the stored lines.
type memoryLedger struct{ shards []batch }

func (m *memoryLedger) commit(_ context.Context, worker int, b *batch) error {
	shard := &m.shards[worker]
	shard.charges = append(shard.charges, b.charges...)
	shard.gl = append(shard.gl, b.gl...)
	shard.moves = append(shard.moves, b.moves...)
	return nil
}

func (m *memoryLedger) analyze(context.Context) error { return nil }

func (m *memoryLedger) trialBalance(context.Context) (trial, error) {
	var tb trial
	for i := range m.shards {
		for _, line := range m.shards[i].gl {
			tb[line.Account].Debit += line.Debit
			tb[line.Account].Credit += line.Credit
		}
	}
	return tb, nil
}

func (m *memoryLedger) branchBalances(context.Context) ([numBranches]trial, error) {
	var byBranch [numBranches]trial
	for i := range m.shards {
		for _, line := range m.shards[i].gl {
			byBranch[line.Branch][line.Account].Debit += line.Debit
			byBranch[line.Branch][line.Account].Credit += line.Credit
		}
	}
	return byBranch, nil
}

func (m *memoryLedger) doctorFees(context.Context) ([]int64, error) {
	fees := make([]int64, numBranches*doctorsPerBranch+1)
	for i := range m.shards {
		for j := range m.shards[i].charges {
			if c := &m.shards[i].charges[j]; c.Category == catDoctorFee {
				fees[c.Doctor] += c.DoctorShare
			}
		}
	}
	return fees, nil
}

func (m *memoryLedger) totals(context.Context) (storedTotals, error) {
	t := newStoredTotals()
	for i := range m.shards {
		shard := &m.shards[i]
		t.Rows += int64(len(shard.charges))
		t.GLLines += int64(len(shard.gl))
		t.StockMoves += int64(len(shard.moves))
		for j := range shard.charges {
			c := &shard.charges[j]
			cell := &t.Billing[c.Branch][c.Category][c.PayerKind]
			cell.Gross += c.Gross
			cell.Patient += c.Patient
			cell.Payer += c.Payer
			cell.DoctorShare += c.DoctorShare
			if c.Category == catPharmacy {
				t.Dispensed[shelfIndex(c.Branch, c.SKU)] += int64(c.Qty)
			}
		}
		for _, move := range shard.moves {
			t.StockCost[move.Branch] += move.Cost
			t.Issued[shelfIndex(move.Branch, move.SKU)] += int64(move.Qty)
		}
		// A commit never splits an invoice, so one entry's lines are adjacent.
		var open int64
		for j, line := range shard.gl {
			open += line.Debit - line.Credit
			if j+1 == len(shard.gl) || shard.gl[j+1].Entry != line.Entry {
				if open != 0 {
					t.UnbalancedEntries++
				}
				open = 0
			}
		}
	}
	return t, nil
}
