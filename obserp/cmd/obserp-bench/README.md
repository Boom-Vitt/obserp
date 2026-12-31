# obserp-bench

A benchmark for high-transaction hospital back-office posting. It generates a
synthetic billing workload, posts it, and then proves that the ledger ties out
to exactly zero satang.

It measures four things:

1. **Ingestion**: charge lines posted per second, by concurrent workers, in
   atomic batches. In `postgres` mode each batch is one transaction of three
   `COPY` statements.
2. **Double-entry tie-out**: every invoice is one balanced journal entry, and
   the billing, journal, stock and doctor fee totals must agree with no drift.
3. **Closing queries**: trial balance, branch consolidation and doctor fee
   aggregation, each timed over many runs.
4. **Latency**: p50, p95, p99 and max for the batch commit and for each query.

Money is integer satang (`int64`) from generation to report. Timings and rates
are the only floating-point values.

## Run it

```sh
cd obserp

# Self-contained, no database needed.
go run ./cmd/obserp-bench --mode memory --rows 500000 --workers 16

# Fast check (this is what the unit tests run).
go run ./cmd/obserp-bench --rows 50000
```

The Markdown report goes to stdout. The exit code is 1 when the tie-out fails.

| Flag | Default | Meaning |
|---|---|---|
| `-mode` | `memory` | `memory` or `postgres` |
| `-rows` | `100000` | Charge lines to post (1 to 100,000,000) |
| `-workers` | `16` | Concurrent posting workers |
| `-batch` | `100` | Invoices per atomic commit |
| `-iterations` | `100` | Timed runs of each closing query |
| `-seed` | `20261221` | Workload seed |
| `-dsn` | | `postgres` mode connection string |
| `-out` | | Directory for `obserp-bench.json` and `obserp-bench.md` |
| `-json` | off | Print JSON to stdout instead of Markdown |

## What is measured

A **row** is one hospital charge line. A **TX** is one invoice: its charge
lines, one balanced journal entry and its stock moves, committed together.
`Rows/sec` counts charge lines only. `Stored rows/sec` also counts the journal
lines and stock moves written for them, which is about 4.4 stored rows per
charge line.

The ingestion time covers generating each invoice, posting it and committing
the batch. The batch latency covers the same work for one batch.

`memory` mode keeps every line in RAM, about 170 bytes per charge line, so
100 million rows need roughly 17 GB.

### The workload

- Seven branches: DGH1, DGH3, DGH8, DGH9, Riverside2, Seaside and Longstay.
- OPD invoices of 2 to 6 lines and IPD invoices of 8 to 24 lines.
- Categories: room, pharmacy, laboratory, imaging, procedures and doctor fee.
- Four payers: Self-Pay, Private Insurer (GOP), SSO and NHSO-UCEP. An insurer
  covers 70% to 100% of each line and the patient owes the exact remainder.
- Pharmacy lines issue stock first-expired-first-out from lots at one of 2,800
  shelves (400 SKUs at 7 branches) and post cost of goods sold at standard cost.
- Doctor fee lines split between the doctor (70% to 85%, credited to doctor fee
  payable) and the hospital. The doctor statements apply 3% withholding,
  rounded half up to a whole satang.

The data is synthetic accounting data. It has no patient identity, no clinical
content and no card numbers. The split rates and the withholding rate are
workload parameters, not tax advice.

The same seed and row count always produce the same satang totals, whatever
the worker count, batch size, machine or Go version. Only the number of stock
moves can differ by a few between runs with several workers, because the lot a
line is issued from depends on which worker reaches the shelf first. Cost does
not depend on it.

### The tie-out

Every figure is read back from what the ledger stored. The checks compare cell
by cell, not only in total, so a line posted to the wrong branch, account,
payer, doctor or shelf cannot hide inside a correct grand total.

| Check | Compared per |
|---|---|
| GL debits = GL credits | branch |
| Patient share billed = AR patient | branch |
| Payer share billed = AR insurer, SSO, NHSO | branch and payer |
| Gross billed = revenue | branch and category |
| Doctor share billed = doctor fee payable | branch |
| Hospital share of doctor fees = revenue | branch |
| Doctor statements = doctor fee payable | branch |
| Doctor fee aggregation = doctor shares posted | doctor |
| FEFO issue cost = COGS, and COGS = inventory relieved | branch |
| Branch ledgers = group trial balance | account |
| Gross, charge lines, GL lines and stock moves posted = stored | total |
| Pharmacy quantity billed = FEFO quantity issued | shelf |
| FEFO quantity issued = the allocator's own count | shelf |

A check's drift is the sum of the absolute differences of its cells.
`drift_satang` is the largest drift of any satang check. The run passes only
when every drift is zero and no single journal entry is unbalanced.

The tests corrupt the stored data in 18 ways (one satang, a wrong branch, a
wrong account, a lost row, a wrong doctor, a wrong shelf) and require every
check in the table to fail at least once.

One limit: the journal has no doctor dimension, so a doctor share is checked
against what was posted, not against a second independent record.

## Postgres mode

`postgres` mode rebuilds a schema called `obserp_bench` and writes into it with
`pgx.CopyFrom`. The tables are logged and keep their primary keys, check
constraints and indexes during the load, so the numbers include durability and
index maintenance. `ANALYZE` runs after the load and is not timed.

The FEFO lot allocation runs in the posting process, and the stock moves it
produces are appended in the same transaction as the charge and journal lines.

The tool refuses to run unless all of these hold:

- the database name starts with `obserp_bench`;
- no host in the connection string uses port 54329, 54429 or 54339, which are
  reserved for the production, development and demo clusters (checked before
  anything connects);
- the cluster has no database called `boombignose`, so a real ERP cluster is
  refused on any port.

Never point it at a real ERP database. Use a throwaway cluster:

```sh
PG=/path/to/portable/postgres         # for example dist/bundle/postgres
export DYLD_LIBRARY_PATH=$PG/lib      # LD_LIBRARY_PATH on Linux
D=$(mktemp -d)/pg

# Trust authentication is acceptable only because this cluster is new,
# loopback-only and deleted afterwards.
$PG/bin/initdb -D "$D" -U bench --auth=trust --encoding=UTF8 --no-locale
$PG/bin/pg_ctl -D "$D" -l "$D/server.log" -w -o "-c listen_addresses=127.0.0.1 -c port=55432 -c unix_socket_directories= -c shared_buffers=512MB -c max_connections=200 -c work_mem=16MB -c maintenance_work_mem=256MB -c effective_cache_size=2048MB -c wal_buffers=16MB -c max_worker_processes=8 -c max_parallel_workers=4 -c jit=off" start
$PG/bin/createdb -h 127.0.0.1 -p 55432 -U bench obserp_bench

go run ./cmd/obserp-bench --mode postgres --rows 500000 --workers 16 \
  --dsn "postgres://bench@127.0.0.1:55432/obserp_bench?sslmode=disable"

$PG/bin/pg_ctl -D "$D" -m fast stop && rm -rf "$D"
```

Those `-c` settings are the server database profile below. For a database that
needs a password, set `PGPASSWORD` instead of putting it in `-dsn`.

`OBSERP_BENCH_TEST_DSN` runs the same path as a test:

```sh
OBSERP_BENCH_TEST_DSN="postgres://bench@127.0.0.1:55432/obserp_bench?sslmode=disable" \
  go test -race ./cmd/obserp-bench/
```

## Server database profile

`internal/bundle` sizes the bundled PostgreSQL and the application pool from
`OBSERP_DB_PROFILE`:

| | `desktop` (default) | `server` |
|---|---|---|
| `max_connections` | 25 | 200 |
| `shared_buffers` | 32MB | 512MB |
| `work_mem` | 2MB | 16MB |
| `effective_cache_size` | 128MB | 2GB |
| `maintenance_work_mem` | 16MB | 256MB |
| `wal_buffers` | 1MB | 16MB |
| `max_worker_processes` / `max_parallel_workers` | 2 / 0 | 8 / 4 |
| Application pool `MaxConns` / `MinConns` | 4 / 0 | 50 / 10 |

The server profile accepts these overrides. Each is a plain decimal integer
inside its bounds. Anything else stops PostgreSQL and the pool from starting,
with an error that names the variable. They are refused under `desktop`.

| Variable | Default | Bounds |
|---|---|---|
| `OBSERP_DB_PG_MAX_CONNECTIONS` | 200 | 50 to 1000 |
| `OBSERP_DB_PG_SHARED_BUFFERS_MB` | 512 | 128 to 65536 |
| `OBSERP_DB_PG_WORK_MEM_MB` | 16 | 4 to 1024 |
| `OBSERP_DB_PG_EFFECTIVE_CACHE_SIZE_MB` | 2048 | 256 to 1048576 |
| `OBSERP_DB_MAX_CONNS` | 50 | 4 to 250, and at most `max_connections` minus 25 |
| `OBSERP_DB_MIN_CONNS` | 10 | 0 to `OBSERP_DB_MAX_CONNS` |
| `OBSERP_DB_SIMPLE_PROTOCOL` | 0 | 0 or 1 |

A pool size that is not set follows the sizes that are: `MaxConns` is at most
`max_connections` minus 25, and `MinConns` is at most `MaxConns`.

How the profile reaches the application:

- The launcher reads `OBSERP_DB_*`, starts PostgreSQL with it, and saves the
  settings in the private file `<data>.secrets/db.profile`.
- `obserpd` is started with an allowlisted environment that does not carry
  `OBSERP_DB_*`. It uses its own `OBSERP_DB_*` settings when it has any, and
  the saved record otherwise. The record passes the same validation.
- A running PostgreSQL keeps the sizing it was started with. Under the server
  profile, both the launcher and `obserpd` refuse a cluster whose
  `max_connections` is still smaller, with an error that says to stop the
  stack and start it again.

Not covered yet, because the code is outside this change:

- The auth pool in `cmd/obserpd` stays at 4 connections.
- `obserpd` started with `OBSERP_DATABASE_URL` opens its own pool and
  ignores the profile.
- `OBSERP_DB_SIMPLE_PROTOCOL=1` stops the pool from preparing statements,
  which a transaction-pooling PgBouncer needs. The bundled stack has no
  setting to route the pool through a pooler, and the application's queries
  have not been tested in this mode, so treat it as preparation only.

## Reference run

Measured on 2026-12-02 on one MacBook (Apple M5 Max, 18 cores, 48 GB, macOS,
Go 1.27.4), 500,000 charge lines, 16 workers, default seed. PostgreSQL was a
throwaway 16.15 cluster started with the server profile settings above
(`fsync=on`, `synchronous_commit=on`, `wal_sync_method=open_datasync`).

Every run in every mode ended with **0 satang drift, 0 unbalanced journal
entries, and debits = credits = THB 3,321,824,632.54** over 78,964 invoices,
1,523,972 GL lines and about 178,880 FEFO stock moves.

Each column is the median run of its mode (five runs, one for the last column):

| | `memory` | `postgres`, 100 invoices per commit | `postgres`, 1 invoice per commit |
|---|---:|---:|---:|
| Elapsed | 13.4 ms | 1,608.4 ms | 6,237.4 ms |
| Rows/sec (charge lines) | 37,217,611 | 310,860 | 80,162 |
| Stored rows/sec | 163,971,342 | 1,369,562 | 353,171 |
| TX/sec (invoices) | 5,877,702 | 49,093 | 12,659 |
| Database commits | 790 | 790 | 78,964 |
| Batch post + commit p50 / p95 / p99 ms | 0.077 / 0.966 / 1.256 | 32.439 / 44.953 / 47.613 | 1.151 / 2.104 / 2.725 |
| Trial balance p50 / p95 / p99 ms | 1.456 / 1.513 / 1.613 | 36.179 / 37.834 / 38.809 | 38.281 / 40.700 / 41.971 |
| Branch consolidation p50 / p95 / p99 ms | 1.516 / 1.553 / 1.662 | 41.016 / 42.767 / 43.999 | 43.121 / 45.395 / 46.751 |
| Doctor fee aggregation p50 / p95 / p99 ms | 0.882 / 0.902 / 0.910 | 9.119 / 9.569 / 9.921 | 9.704 / 10.498 / 10.941 |

Read these numbers with their limits:

- The five runs were close on a quiet machine: `memory` took 13.2 to 18.4 ms
  and `postgres` with 100 invoices per commit took 1,580 to 1,632 ms (306,397
  to 316,466 rows/sec). Earlier the same day, with other builds loading the
  machine (load average 45 to 69 on 18 cores), the same runs took up to 54 ms,
  3.8 s and 12.2 s. The satang totals never moved.
- It is one laptop with the client and the database on the same machine.
  With this `wal_sync_method`, macOS does not force a full drive-cache flush on
  commit, so a Linux server with flushing storage will show different commit
  latency.
- With `-batch 100`, one hundred invoices share one database commit. `-batch 1`
  is one durable commit per invoice.
- The workload is synthetic and uses its own schema. It does not run the ERP
  posting functions or their row-level security.
