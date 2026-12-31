package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The benchmark owns one schema and rebuilds it on every run. Tables are
// logged and carry their keys, checks and indexes during the load, so the
// measured ingestion pays for the write-ahead log and index maintenance.
const benchSchema = `
drop schema if exists obserp_bench cascade;
create schema obserp_bench;
create table obserp_bench.charge_lines (
	id bigint primary key,
	invoice_id bigint not null,
	branch smallint not null,
	visit smallint not null,
	category smallint not null,
	payer smallint not null,
	doctor_id integer not null,
	sku integer not null,
	qty integer not null,
	gross_satang bigint not null check (gross_satang > 0),
	patient_satang bigint not null check (patient_satang >= 0),
	payer_satang bigint not null check (payer_satang >= 0),
	doctor_share_satang bigint not null check (doctor_share_satang >= 0),
	check (patient_satang + payer_satang = gross_satang)
);
create index on obserp_bench.charge_lines (invoice_id);
create table obserp_bench.gl_lines (
	entry_id bigint not null,
	line_no integer not null,
	branch smallint not null,
	account smallint not null,
	debit_satang bigint not null check (debit_satang >= 0),
	credit_satang bigint not null check (credit_satang >= 0),
	primary key (entry_id, line_no),
	check ((debit_satang = 0) <> (credit_satang = 0))
);
create index on obserp_bench.gl_lines (branch, account);
create table obserp_bench.stock_moves (
	invoice_id bigint not null,
	branch smallint not null,
	sku integer not null,
	lot_no integer not null,
	qty integer not null check (qty > 0),
	cost_satang bigint not null check (cost_satang > 0)
);
create index on obserp_bench.stock_moves (branch, sku);
`

type pgLedger struct{ pool *pgxpool.Pool }

// guardTarget keeps the benchmark away from real ERP data before it connects.
// It only writes to a database whose name starts with obserp_bench, and never
// dials the ports reserved for the production, development and demo clusters.
// openPostgres then also refuses any cluster that hosts the ERP database.
func guardTarget(config *pgx.ConnConfig) error {
	ports := []uint16{config.Port}
	for _, fallback := range config.Fallbacks {
		ports = append(ports, fallback.Port)
	}
	for _, port := range ports {
		if port == 54329 || port == 54429 || port == 54339 {
			return fmt.Errorf("refusing port %d: it is reserved for a real obserp database", port)
		}
	}
	if !strings.HasPrefix(config.Database, "obserp_bench") {
		return errors.New("refusing this database: postgres mode only runs in a database whose name starts with obserp_bench")
	}
	return nil
}

func openPostgres(ctx context.Context, dsn string, workers int) (*pgLedger, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		// The connection string may hold a password, so it is never echoed.
		return nil, errors.New("-dsn is not a valid PostgreSQL connection string")
	}
	if err := guardTarget(config.ConnConfig); err != nil {
		return nil, err
	}
	config.MaxConns = int32(workers)
	config.ConnConfig.RuntimeParams["application_name"] = "obserp-bench"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	// A real cluster can listen on any port, so the port list is not enough.
	var hostsERP bool
	if err := pool.QueryRow(ctx, `select exists (select from pg_database where datname = 'boombignose')`).Scan(&hostsERP); err != nil || hostsERP {
		pool.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("refusing this cluster: it hosts the boombignose ERP database; use a throwaway cluster")
	}
	if _, err := pool.Exec(ctx, benchSchema); err != nil {
		pool.Close()
		return nil, fmt.Errorf("create benchmark schema: %w", err)
	}
	return &pgLedger{pool}, nil
}

// settings reports the server sizing the numbers were measured under.
func (p *pgLedger) settings(ctx context.Context) (map[string]string, error) {
	names := []string{"server_version", "shared_buffers", "max_connections", "work_mem", "effective_cache_size", "max_parallel_workers", "synchronous_commit", "fsync", "wal_sync_method"}
	rows, err := p.pool.Query(ctx, `select name, current_setting(name) from unnest($1::text[]) as name`, names)
	if err != nil {
		return nil, err
	}
	settings := map[string]string{}
	var name, value string
	_, err = pgx.ForEachRow(rows, []any{&name, &value}, func() error {
		settings[name] = value
		return nil
	})
	return settings, err
}

func (p *pgLedger) commit(ctx context.Context, _ int, b *batch) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"obserp_bench", "charge_lines"},
		[]string{"id", "invoice_id", "branch", "visit", "category", "payer", "doctor_id", "sku", "qty", "gross_satang", "patient_satang", "payer_satang", "doctor_share_satang"},
		pgx.CopyFromSlice(len(b.charges), func(i int) ([]any, error) {
			c := &b.charges[i]
			return []any{c.ID, c.Invoice, int16(c.Branch), int16(c.Visit), int16(c.Category), int16(c.PayerKind), c.Doctor, c.SKU, c.Qty, c.Gross, c.Patient, c.Payer, c.DoctorShare}, nil
		})); err != nil {
		return fmt.Errorf("copy charge lines: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"obserp_bench", "gl_lines"},
		[]string{"entry_id", "line_no", "branch", "account", "debit_satang", "credit_satang"},
		pgx.CopyFromSlice(len(b.gl), func(i int) ([]any, error) {
			line := &b.gl[i]
			return []any{line.Entry, line.Line, int16(line.Branch), int16(line.Account), line.Debit, line.Credit}, nil
		})); err != nil {
		return fmt.Errorf("copy journal lines: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"obserp_bench", "stock_moves"},
		[]string{"invoice_id", "branch", "sku", "lot_no", "qty", "cost_satang"},
		pgx.CopyFromSlice(len(b.moves), func(i int) ([]any, error) {
			move := &b.moves[i]
			return []any{move.Invoice, int16(move.Branch), move.SKU, move.Lot, move.Qty, move.Cost}, nil
		})); err != nil {
		return fmt.Errorf("copy stock moves: %w", err)
	}
	return tx.Commit(ctx)
}

func (p *pgLedger) analyze(ctx context.Context) error {
	_, err := p.pool.Exec(ctx, `analyze obserp_bench.charge_lines; analyze obserp_bench.gl_lines; analyze obserp_bench.stock_moves`)
	return err
}

// The casts are exact: sum(bigint) is numeric and ::bigint fails on overflow
// instead of rounding.
func (p *pgLedger) trialBalance(ctx context.Context) (trial, error) {
	var tb trial
	rows, err := p.pool.Query(ctx, `select account, sum(debit_satang)::bigint, sum(credit_satang)::bigint from obserp_bench.gl_lines group by account`)
	if err != nil {
		return tb, err
	}
	var account int16
	var line balance
	_, err = pgx.ForEachRow(rows, []any{&account, &line.Debit, &line.Credit}, func() error {
		if account < 0 || account >= numAccounts {
			return fmt.Errorf("unknown account %d in the stored journal", account)
		}
		tb[account] = line
		return nil
	})
	return tb, err
}

func (p *pgLedger) branchBalances(ctx context.Context) ([numBranches]trial, error) {
	var byBranch [numBranches]trial
	rows, err := p.pool.Query(ctx, `select branch, account, sum(debit_satang)::bigint, sum(credit_satang)::bigint from obserp_bench.gl_lines group by branch, account`)
	if err != nil {
		return byBranch, err
	}
	var branch, account int16
	var line balance
	_, err = pgx.ForEachRow(rows, []any{&branch, &account, &line.Debit, &line.Credit}, func() error {
		if branch < 0 || branch >= numBranches || account < 0 || account >= numAccounts {
			return fmt.Errorf("unknown branch %d or account %d in the stored journal", branch, account)
		}
		byBranch[branch][account] = line
		return nil
	})
	return byBranch, err
}

func (p *pgLedger) doctorFees(ctx context.Context) ([]int64, error) {
	fees := make([]int64, numBranches*doctorsPerBranch+1)
	rows, err := p.pool.Query(ctx, `select doctor_id, sum(doctor_share_satang)::bigint from obserp_bench.charge_lines where category = $1 group by doctor_id`, catDoctorFee)
	if err != nil {
		return nil, err
	}
	var doctor int32
	var share int64
	_, err = pgx.ForEachRow(rows, []any{&doctor, &share}, func() error {
		if doctor < 1 || int(doctor) >= len(fees) {
			return fmt.Errorf("unknown doctor %d in the stored charge lines", doctor)
		}
		fees[doctor] = share
		return nil
	})
	return fees, err
}

func (p *pgLedger) totals(ctx context.Context) (storedTotals, error) {
	t := newStoredTotals()
	rows, err := p.pool.Query(ctx, `select branch, category, payer, count(*), sum(gross_satang)::bigint, sum(patient_satang)::bigint,
			sum(payer_satang)::bigint, sum(doctor_share_satang)::bigint
		from obserp_bench.charge_lines group by branch, category, payer`)
	if err != nil {
		return t, err
	}
	var branch, category, payer int16
	var sku int32
	var lines, qty, cost int64
	var cell billed
	_, err = pgx.ForEachRow(rows, []any{&branch, &category, &payer, &lines, &cell.Gross, &cell.Patient, &cell.Payer, &cell.DoctorShare}, func() error {
		if branch < 0 || branch >= numBranches || category < 0 || category >= numCategories || payer < 0 || payer >= numPayers {
			return fmt.Errorf("unknown branch %d, category %d or payer %d in the stored charge lines", branch, category, payer)
		}
		t.Rows += lines
		t.Billing[branch][category][payer] = cell
		return nil
	})
	if err != nil {
		return t, err
	}
	shelf := func() (int, error) {
		if branch < 0 || branch >= numBranches || sku < 0 || sku >= numSKUs {
			return 0, fmt.Errorf("unknown branch %d or SKU %d in the stored pharmacy lines", branch, sku)
		}
		return shelfIndex(uint8(branch), sku), nil
	}
	if rows, err = p.pool.Query(ctx, `select branch, sku, sum(qty)::bigint from obserp_bench.charge_lines where category = $1 group by branch, sku`, catPharmacy); err != nil {
		return t, err
	}
	_, err = pgx.ForEachRow(rows, []any{&branch, &sku, &qty}, func() error {
		i, err := shelf()
		if err != nil {
			return err
		}
		t.Dispensed[i] = qty
		return nil
	})
	if err != nil {
		return t, err
	}
	if rows, err = p.pool.Query(ctx, `select branch, sku, count(*), sum(qty)::bigint, sum(cost_satang)::bigint from obserp_bench.stock_moves group by branch, sku`); err != nil {
		return t, err
	}
	_, err = pgx.ForEachRow(rows, []any{&branch, &sku, &lines, &qty, &cost}, func() error {
		i, err := shelf()
		if err != nil {
			return err
		}
		t.StockMoves += lines
		t.Issued[i] = qty
		t.StockCost[branch] += cost
		return nil
	})
	if err != nil {
		return t, err
	}
	err = p.pool.QueryRow(ctx, `select (select count(*) from obserp_bench.gl_lines),
		(select count(*) from (select from obserp_bench.gl_lines group by entry_id having sum(debit_satang) <> sum(credit_satang)) as unbalanced)`).Scan(&t.GLLines, &t.UnbalancedEntries)
	return t, err
}
