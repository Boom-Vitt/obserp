package hospital

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store failures. ErrBookChanged is a conflict the caller may retry: another
// daemon wrote the same book first. ErrStoreUnavailable stands for a database
// failure, whose text stays on the server.
var (
	ErrBookChanged      = errors.New("hospital: the book changed in another session; retry the request")
	ErrStoreUnavailable = errors.New("hospital: the book store is unavailable")
)

// Kinds of public.hospital_his_events rows.
const (
	eventOpen      = "open"
	eventPosted    = "posted"
	eventDuplicate = "duplicate"
	eventRejected  = "rejected"
)

// PGStore keeps one organisation's hospital Book in PostgreSQL. Its write log
// is public.hospital_his_events: an open event, then every HIS message that
// reached the ledger, posted (with its batch), ignored as a replay or rejected,
// since the tie-out counts all three. Opening the store replays the log through
// Ledger.Ingest, and a message is answered only once its row has committed.
type PGStore struct {
	pool *pgxpool.Pool
	org  string

	mu          sync.Mutex // one call at a time, so no reader sees a message before it commits
	book        *Book      // nil after a failed commit: reloaded before the next call
	seq         int64      // the book's last stored event
	workflowSeq int64
}

type hisEvent struct {
	seq                          int64
	kind                         string
	hospital, app, control, date string
	entryRef                     string
	net                          *int64
	payload                      []byte
	at                           time.Time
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
		return s, nil
	}
	// The log keeps microseconds; seeding at that instant makes the replay exact.
	now = now.Truncate(time.Microsecond)
	b := NewBook()
	if demo {
		var err error
		if b, err = NewDemoBook(now); err != nil {
			return nil, err
		}
	}
	s.book = b
	payload, err := json.Marshal(struct {
		Demo bool `json:"demo"`
	}{demo})
	if err == nil {
		err = s.commit(ctx, hisEvent{kind: eventOpen, payload: payload, at: now})
	}
	if errors.Is(err, ErrBookChanged) {
		err = s.load(ctx) // another daemon opened the book first
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Ingest posts one HIS message through the ledger, exactly as Ledger.Ingest
// does in memory, and records the outcome before answering: the message is
// posted, ignored as a replay or rejected only once its row has committed. It
// returns the hospital's GL totals after the message.
func (s *PGStore) Ingest(ctx context.Context, batch Batch, now time.Time) (IngestResult, []AccountBalance, error) {
	return s.IngestScoped(ctx, batch, now, nil)
}

func (s *PGStore) IngestScoped(ctx context.Context, batch Batch, now time.Time, allowed SiteAccess) (IngestResult, []AccountBalance, error) {
	// A refused header leaves the ledger untouched, so there is nothing to record.
	// PostgreSQL has no year 0, which the ISO date parser accepts.
	if err := batch.validateHeader(); err != nil || strings.HasPrefix(batch.BusinessDate, "0000") {
		return IngestResult{}, nil, ErrBatchHeader
	}
	payload, err := json.Marshal(batch)
	if err != nil {
		return IngestResult{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx); err != nil {
		return IngestResult{}, nil, err
	}
	res, refused := s.book.Ledger.IngestScoped(batch, allowed)
	if errors.Is(refused, ErrOutsideScope) {
		return IngestResult{}, nil, refused
	}
	e := hisEvent{kind: eventRejected, hospital: batch.HospitalID, app: batch.SendingApp, control: batch.MsgControlID, date: batch.BusinessDate, at: now}
	switch {
	case refused != nil:
	case res.Status == StatusDuplicate:
		e.kind, e.date = eventDuplicate, res.BusinessDate // counted on the day of the original
	default:
		e.kind, e.entryRef, e.net, e.payload = eventPosted, res.EntryRef, &res.PostedSatang, payload
	}
	if err := s.commit(ctx, e); err != nil {
		s.book = nil
		return IngestResult{}, nil, err
	}
	if refused != nil {
		return IngestResult{}, nil, refused
	}
	totals := s.book.Ledger.TrialBalance(res.HospitalID, "")
	if !s.book.Ledger.SiteReadable(res.HospitalID, allowed) {
		res.TieOut = TieOutReport{}
		totals = nil
	}
	return res, totals, nil
}

// Overview is the book's executive summary, which says where the book is kept.
func (s *PGStore) Overview(ctx context.Context, now time.Time) (Overview, error) {
	return s.ScopedOverview(ctx, now, nil, nil)
}

func (s *PGStore) ScopedOverview(ctx context.Context, now time.Time, allowed, vatAllowed SiteAccess) (Overview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx); err != nil {
		return Overview{}, err
	}
	ov, err := s.book.ScopedOverview(now, allowed, vatAllowed)
	ov.Persistence = "postgres"
	return ov, err
}

// RecordWorkflow validates and applies the typed write, then appends its
// request and result in one tenant-scoped transaction before responding.
func (s *PGStore) RecordWorkflow(ctx context.Context, kind string, payload []byte, now time.Time) (WorkflowRecord, error) {
	now = now.Truncate(time.Microsecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx); err != nil {
		return WorkflowRecord{}, err
	}
	record, err := s.book.RecordWorkflow(kind, payload, now)
	if err != nil {
		return WorkflowRecord{}, err
	}
	next := s.workflowSeq + 1
	err = s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into private.hospital_workflow_events
			(organization_id, seq, kind, record_ref, payload, record, created_at) values ($1,$2,$3,$4,$5,$6,$7)`,
			s.org, next, kind, record.Ref, payload, record, now)
		return err
	})
	if err != nil {
		s.book = nil
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return WorkflowRecord{}, ErrBookChanged
		}
		return WorkflowRecord{}, fmt.Errorf("%w: %v", ErrStoreUnavailable, err)
	}
	s.workflowSeq = next
	return record, nil
}

func (s *PGStore) ready(ctx context.Context) error {
	if s.book != nil {
		return nil
	}
	if err := s.load(ctx); err != nil {
		return err
	}
	if s.book == nil {
		return fmt.Errorf("%w: the stored book lost its open event", ErrStoreUnavailable)
	}
	return nil
}

// load rebuilds the book from its log; an empty log leaves no book. A stored
// message that no longer replays as recorded fails the load rather than
// serving part of a book.
func (s *PGStore) load(ctx context.Context) error {
	var events []hisEvent
	type savedWorkflow struct {
		seq        int64
		kind, ref  string
		payload    []byte
		total, tax int64
		at         time.Time
	}
	var workflows []savedWorkflow
	err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `select seq, kind, coalesce(hospital_id, ''), coalesce(to_char(business_date, 'YYYY-MM-DD'), ''),
				coalesce(entry_ref, ''), payload, created_at
			from public.hospital_his_events where organization_id = $1 order by seq`, s.org)
		var err error
		events, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (hisEvent, error) {
			var e hisEvent
			return e, row.Scan(&e.seq, &e.kind, &e.hospital, &e.date, &e.entryRef, &e.payload, &e.at)
		})
		if err != nil {
			return err
		}
		rows, _ = tx.Query(ctx, `select seq, kind, record_ref, payload,
			(record->>'total_satang')::bigint, (record->>'tax_satang')::bigint, created_at
			from private.hospital_workflow_events where organization_id = $1 order by seq`, s.org)
		workflows, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (savedWorkflow, error) {
			var saved savedWorkflow
			return saved, row.Scan(&saved.seq, &saved.kind, &saved.ref, &saved.payload, &saved.total, &saved.tax, &saved.at)
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrStoreUnavailable, err)
	}
	var b *Book
	for i, e := range events {
		// The log has no gap and starts with its open event, and only there.
		if e.seq != int64(i+1) || (b == nil) != (e.kind == eventOpen) {
			return fmt.Errorf("%w: stored message %d is out of place", ErrStoreUnavailable, e.seq)
		}
		if b, err = e.replay(b); err != nil {
			return fmt.Errorf("%w: stored message %d does not replay: %v", ErrStoreUnavailable, e.seq, err)
		}
	}
	for i, event := range workflows {
		if b == nil || event.seq != int64(i+1) {
			return fmt.Errorf("%w: workflow event %d is out of place", ErrStoreUnavailable, event.seq)
		}
		record, err := b.RecordWorkflow(event.kind, event.payload, event.at)
		if err != nil || record.Ref != event.ref || record.TotalSatang != event.total || record.TaxSatang != event.tax {
			return fmt.Errorf("%w: workflow event %d does not replay: %v", ErrStoreUnavailable, event.seq, err)
		}
	}
	s.book, s.seq = b, int64(len(events))
	s.workflowSeq = int64(len(workflows))
	return nil
}

func (e hisEvent) replay(b *Book) (*Book, error) {
	switch e.kind {
	case eventOpen:
		var open struct {
			Demo bool `json:"demo"`
		}
		if err := json.Unmarshal(e.payload, &open); err != nil || !open.Demo {
			return NewBook(), err
		}
		return NewDemoBook(e.at)
	case eventPosted:
		var batch Batch
		if err := json.Unmarshal(e.payload, &batch); err != nil {
			return b, err
		}
		res, err := b.Ledger.Ingest(batch)
		if err == nil && (res.Status != StatusPosted || res.EntryRef != e.entryRef) {
			err = errors.New("the message no longer posts as it did")
		}
		return b, err
	case eventDuplicate, eventRejected:
		b.Ledger.recount(e.hospital, e.date, e.kind == eventDuplicate)
		return b, nil
	}
	return b, errors.New("unknown event kind")
}

// recount repeats what a replayed or rejected message did to its day's tie-out counters.
func (l *Ledger) recount(hospitalID, date string, duplicate bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st := l.day(dayKey{hospitalID, date}); st != nil {
		if duplicate {
			st.duplicates++
		} else {
			st.rejected++
		}
	}
}

// commit stores the next event. The database refuses a second posting of one
// message key, so a stale daemon cannot post a message twice either.
func (s *PGStore) commit(ctx context.Context, e hisEvent) error {
	seq := s.seq + 1
	var payload any // a NULL, not JSON null, when the event carries none
	if e.payload != nil {
		payload = e.payload
	}
	err := s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into public.hospital_his_events (organization_id, seq, kind, hospital_id, sending_app,
				message_control_id, business_date, entry_ref, net_satang, payload, created_at)
			values ($1, $2, $3, nullif($4, ''), nullif($5, ''), nullif($6, ''), nullif($7, '')::date, nullif($8, ''), $9, $10, $11)`,
			s.org, seq, e.kind, e.hospital, e.app, e.control, e.date, e.entryRef, e.net, payload, e.at)
		return err
	})
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		s.seq = seq
		return nil
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		return ErrBookChanged
	}
	return fmt.Errorf("%w: %v", ErrStoreUnavailable, err)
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

func (s *PGStore) TaxPeriod(ctx context.Context, period string, fees bool, vat SiteAccess) (TaxReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx); err != nil {
		return TaxReport{}, err
	}
	return s.book.TaxPeriod(period, fees, vat)
}
