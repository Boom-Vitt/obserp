package erpmodules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrBookChanged refuses a write that lost a race with another daemon writing
// the same book; the store reloads before its next call.
var ErrBookChanged = refusal(ErrConflict, "book_changed", "the book changed in another session; retry the request")

const (
	eventOpen     = "open"
	eventSeedDemo = "seed_demo"
)

// Op is one write a store records: the rule that runs it, the name its event
// replays under, and the record it names (the event's idempotency_key).
type Op[Req, Res any] struct {
	kind  string
	run   func(*Book, Req, time.Time) (Res, error)
	key   func(Res) string
	prior func(*Book, Req) (Res, bool, error)
}

// Run applies the write to a book kept in memory.
func (op Op[Req, Res]) Run(b *Book, req Req, now time.Time) (Res, error) { return op.run(b, req, now) }

// replays maps each event kind to its write, so a load runs every stored
// request through the same rules that accepted it.
var replays = map[string]func(*Book, []byte, time.Time) error{}

func newOp[Req, Res any](kind string, run func(*Book, Req, time.Time) (Res, error), key func(Res) string) Op[Req, Res] {
	replays[kind] = func(b *Book, raw []byte, now time.Time) error {
		var req Req
		if err := json.Unmarshal(raw, &req); err != nil {
			return err
		}
		_, err := run(b, req, now)
		return err
	}
	return Op[Req, Res]{kind: kind, run: run, key: key}
}

// The writes the /api/v2/erp routes accept.
var (
	OpPostJournal      = newOp("post_journal", (*Book).PostJournal, func(e JournalEntry) string { return e.ID })
	OpClosePeriod      = newOp("close_period", (*Book).ClosePeriod, func(l PeriodLock) string { return l.Period })
	OpReconcileBank    = newOp("reconcile_bank", (*Book).ReconcileBank, func(l BankLine) string { return l.ID })
	OpAllocateFEFO     = newOp("allocate_fefo", (*Book).AllocateFEFO, func(Allocation) string { return "" })
	OpMatchVendorBill  = newOp("match_vendor_bill", (*Book).MatchVendorBill, func(v VendorBill) string { return v.BillNo })
	OpCreateWorkOrder  = newOp("create_work_order", (*Book).CreateWorkOrder, func(w WorkOrder) string { return w.No })
	OpCreateTicket     = newOp("create_ticket", (*Book).CreateTicket, func(t Ticket) string { return t.No })
	OpResolveTicket    = newOp("resolve_ticket", (*Book).ResolveTicket, func(t Ticket) string { return t.No })
	OpRecordLeave      = newOp("record_leave", (*Book).RecordLeave, func(l LeaveRecord) string { return l.ID })
	OpCreatePurchase   = newOp("create_purchase", (*Book).CreatePurchaseOrder, func(po PurchaseOrder) string { return po.No })
	OpReceivePurchase  = newOp("receive_purchase", (*Book).ReceivePurchaseOrder, func(g GoodsReceipt) string { return g.No })
	OpRegisterAsset    = newOp("register_asset", (*Book).RegisterFixedAsset, func(a FixedAsset) string { return a.Code })
	OpPostDepreciation = newOp("post_depreciation", (*Book).PostAssetDepreciation, func(p AssetDepreciationPosting) string { return p.EntryRef })
	OpSavePayroll      = newOp("save_payroll", (*Book).SavePayroll, func(run PayrollRun) string { return run.Period })
	OpDecideApproval   = func() Op[ApprovalDecision, ApprovalResult] {
		op := newOp("decide_approval", (*Book).DecideApproval, func(a ApprovalResult) string { return a.ID })
		op.prior = (*Book).approvalResult
		return op
	}()
)

// PGStore keeps one organisation's Book in PostgreSQL. Opening it replays the
// book's write log (public.erp_book_events) through the same rules, so the
// database never restates them; each accepted write is kept only once its
// event and the journal and period rows it produced have committed together.
type PGStore struct {
	pool *pgxpool.Pool
	org  string

	mu   sync.Mutex // one call at a time, so no reader sees a write before it commits
	book *Book      // nil after a failed commit: reloaded before the next call
	seq  int64      // the book's last stored event
}

// OpenPGStore loads an organisation's book. A book with no events yet starts
// here, empty or as the demonstration seeded at now, and the open event records
// which, so every later load rebuilds the same base.
func OpenPGStore(ctx context.Context, pool *pgxpool.Pool, orgID string, demo bool, now time.Time) (*PGStore, error) {
	s := &PGStore{pool: pool, org: orgID}
	if err := s.load(ctx); err != nil {
		return nil, err
	}
	if s.seq > 0 {
		// Safe idempotent demo upgrade: an org with only seq=1 open {"demo":false} (zero user writes)
		// upgrades once when Hospital Demo mode is turned on, without ever touching prod or edited orgs.
		if demo && s.seq == 1 && s.book != nil && !s.book.demo {
			now = now.Truncate(time.Microsecond)
			b, err := NewDemoBook(now)
			if err != nil {
				return nil, fmt.Errorf("erpmodules: demonstration seed: %v", err)
			}
			b.proc.external = true
			s.book = b
			payload, err := json.Marshal(struct {
				Demo bool `json:"demo"`
			}{true})
			if err == nil {
				err = s.commit(ctx, eventSeedDemo, eventSeedDemo, payload, now, 0, "")
			}
			if isUniqueViolation(err) {
				err = s.load(ctx)
			}
			if err != nil {
				return nil, err
			}
		}
		return s, nil
	}
	// The log keeps microseconds; seeding at that instant makes the replay exact.
	now = now.Truncate(time.Microsecond)
	b := NewBook()
	if demo {
		var err error
		if b, err = NewDemoBook(now); err != nil {
			// A failed seed is a bug, not the caller's refusal: drop the refusal type.
			return nil, fmt.Errorf("erpmodules: demonstration seed: %v", err)
		}
	}
	b.proc.external = true
	s.book = b
	payload, err := json.Marshal(struct {
		Demo bool `json:"demo"`
	}{demo})
	if err == nil {
		err = s.commit(ctx, eventOpen, "", payload, now, 0, "")
	}
	if isUniqueViolation(err) {
		err = s.load(ctx) // another daemon opened the book first
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Apply runs one write against the store's book and keeps it only once
// PostgreSQL has it. The rules validate and change the book first, exactly as
// in memory; then the event and the rows it produced commit in one
// transaction. A refused write stores nothing, and a failed commit drops the
// in-memory change: the next call reloads the book from PostgreSQL.
func Apply[Req, Res any](ctx context.Context, s *PGStore, op Op[Req, Res], req Req, now time.Time) (Res, error) {
	var zero Res
	payload, err := json.Marshal(req)
	if err != nil {
		return zero, err
	}
	now = now.Truncate(time.Microsecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx); err != nil {
		return zero, err
	}
	if op.prior != nil {
		if prior, exists, err := op.prior(s.book, req); exists {
			return prior, err
		}
	}
	s.book.proc.pending = nil
	from, lock := len(s.book.acc.entries), s.book.acc.lockDate
	res, err := op.run(s.book, req, now)
	if err != nil {
		return res, err // the rules refuse before they change anything
	}
	if err := s.commit(ctx, op.kind, op.key(res), payload, now, from, lock); err != nil {
		s.book = nil
		if isUniqueViolation(err) {
			return zero, ErrBookChanged
		}
		return zero, err
	}
	return res, nil
}

// View runs fn on the book while no write is in flight.
func (s *PGStore) View(ctx context.Context, fn func(*Book) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx); err != nil {
		return err
	}
	return fn(s.book)
}

// Overview is the book's overview, which says where the book is kept.
func (s *PGStore) Overview(ctx context.Context, now time.Time) (Overview, error) {
	var ov Overview
	err := s.View(ctx, func(b *Book) error {
		var err error
		ov, err = b.Overview(now)
		return err
	})
	ov.Persistence = "postgres"
	return ov, err
}

func (s *PGStore) ready(ctx context.Context) error {
	if s.book != nil {
		return nil
	}
	if err := s.load(ctx); err != nil {
		return err
	}
	if s.book == nil {
		return errors.New("erpmodules: the stored book lost its open event")
	}
	return nil
}

type storedEvent struct {
	seq     int64
	kind    string
	payload []byte
	at      time.Time
}

// load rebuilds the book from its log; an empty log leaves no book. A stored
// write the rules now refuse fails the load rather than serving part of a book.
func (s *PGStore) load(ctx context.Context) error {
	var events []storedEvent
	err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `select seq, kind, payload, created_at from public.erp_book_events
			where organization_id = $1 order by seq`, s.org)
		var err error
		events, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (storedEvent, error) {
			var e storedEvent
			return e, row.Scan(&e.seq, &e.kind, &e.payload, &e.at)
		})
		return err
	})
	if err != nil {
		return err
	}
	var b *Book
	for i, e := range events {
		_, known := replays[e.kind]
		demoUpgrade := e.seq == 2 && e.kind == eventSeedDemo && b != nil && !b.demo
		// The log has no gap, starts with its open event and holds only known writes after it.
		if e.seq != int64(i+1) || (b == nil) != (e.kind == eventOpen) || (b != nil && !known && !demoUpgrade) {
			return fmt.Errorf("erpmodules: stored event %d is out of place", e.seq)
		}
		if demoUpgrade {
			if b, err = NewDemoBook(e.at); err != nil {
				return fmt.Errorf("erpmodules: stored event %d does not replay: %v", e.seq, err)
			}
		} else if b, err = replay(b, e); err != nil {
			// A stored write the rules now refuse is a fault, not the caller's refusal.
			return fmt.Errorf("erpmodules: stored event %d does not replay: %v", e.seq, err)
		}
		b.proc.external = true
		b.proc.pending = nil
	}
	s.book, s.seq = b, int64(len(events))
	return nil
}

// replay applies one stored event: the open event builds the base book.
func replay(b *Book, e storedEvent) (*Book, error) {
	if b != nil {
		return b, replays[e.kind](b, e.payload, e.at)
	}
	var open struct {
		Demo bool `json:"demo"`
	}
	if err := json.Unmarshal(e.payload, &open); err != nil || !open.Demo {
		return NewBook(), err
	}
	return NewDemoBook(e.at)
}

// commit stores the next event with the journal entries from index `from` on
// and, when the lock date moved, the closed period, all in one transaction.
func (s *PGStore) commit(ctx context.Context, kind, key string, payload []byte, at time.Time, from int, lockBefore string) error {
	seq := s.seq + 1
	err := s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `insert into public.erp_book_events (organization_id, seq, kind, idempotency_key, payload, created_at)
			values ($1, $2, $3, nullif($4, ''), $5, $6)`, s.org, seq, kind, key, payload, at); err != nil {
			return err
		}
		if c := s.book.proc.pending; c != nil {
			tag, err := tx.Exec(ctx, `update public.department_budgets set committed_satang=committed_satang+$5::bigint, spent_satang=spent_satang+$6::bigint where org_id=$1 and site_code=$2 and department_code=$3 and fiscal_year=$4 and committed_satang >= -$5::bigint and budget_satang-spent_satang-committed_satang >= greatest($7::bigint,$5::bigint+$6::bigint)`, s.org, c.key.Site, c.key.Department, c.key.Year, c.commit, c.spend, c.needed)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrBudget
			}
		}
		a := &s.book.acc
		if len(a.entries) > from {
			if err := insertEntries(ctx, tx, s.org, seq, a.entries[from:]); err != nil {
				return err
			}
		}
		if a.lockDate == lockBefore {
			return nil
		}
		_, err := tx.Exec(ctx, `insert into public.erp_closed_periods (organization_id, period_ym, lock_date, closed_at, event_seq)
			values ($1, $2, $3::date, $4, $5)`, s.org, a.lockDate[:7], a.lockDate, at, seq)
		return err
	})
	if err == nil {
		s.seq = seq
	}
	return err
}

// insertEntries writes entries and their lines with one statement each (COPY
// is not allowed on a table with row level security).
func insertEntries(ctx context.Context, tx pgx.Tx, org string, seq int64, entries []JournalEntry) error {
	var ids, dates, memos, reversals, lineIDs, accounts []string
	var totals, debits, credits []int64
	var posted []time.Time
	var lineNos []int32
	for _, e := range entries {
		ids, dates, memos, reversals = append(ids, e.ID), append(dates, e.Date), append(memos, e.Memo), append(reversals, e.ReversalOf)
		totals, posted = append(totals, e.TotalSatang), append(posted, e.PostedAt)
		for i, l := range e.Lines {
			lineIDs, lineNos, accounts = append(lineIDs, e.ID), append(lineNos, int32(i+1)), append(accounts, l.Account)
			debits, credits = append(debits, l.DebitSatang), append(credits, l.CreditSatang)
		}
	}
	if _, err := tx.Exec(ctx, `insert into public.erp_journal_entries
		(organization_id, entry_id, entry_date, memo, total_satang, posted_at, reversal_of, event_seq)
		select $1, id, day::date, nullif(memo, ''), total, at, nullif(rev, ''), $2
		from unnest($3::text[], $4::text[], $5::text[], $6::bigint[], $7::timestamptz[], $8::text[]) as t(id, day, memo, total, at, rev)`,
		org, seq, ids, dates, memos, totals, posted, reversals); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `insert into public.erp_journal_lines (organization_id, entry_id, line_no, account, debit_satang, credit_satang)
		select $1, id, n, account, debit, credit
		from unnest($2::text[], $3::int[], $4::text[], $5::bigint[], $6::bigint[]) as t(id, n, account, debit, credit)`,
		org, lineIDs, lineNos, accounts, debits, credits)
	return err
}

// tx runs fn in one transaction as the locked boombignose_app role, which row
// level security confines to this store's organisation.
func (s *PGStore) tx(ctx context.Context, mode pgx.TxAccessMode, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: mode}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select set_config('role', 'boombignose_app', true), set_config('app.organization_id', $1, true)`, s.org); err != nil {
			return err
		}
		return fn(tx)
	})
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
