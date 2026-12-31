package main

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/jackc/pgx/v5"
)

// The server indexes and embeds published KB articles off the request path: one worker per
// workspace, woken at daemon start, by every KB command (publish, republish after an edit,
// archive) and by each ask. It sees every published article of the workspace, whatever its
// audience, as kb_indexer does on Postgres. That is safe only because a reader's search
// re-checks the audience on every chunk it returns (knowledge_chunks_read on Postgres,
// kbArticleSource in the fixture); db/tests/kb_background_index.sql and
// TestKBBackgroundIndexKeepsTheAudience hold that.
const (
	kbIndexBatch = 50
	// An ask waits this long for the worker, then answers from what is indexed.
	kbAskIndexBudget = 3 * time.Second
	// Close cancels the indexer, then waits at most this long: an in-process MLX embed waits on its
	// own lock and does not stop at cancel, and shutdown must not hang on it.
	kbIndexStopWait = 3 * time.Second
	kbPreparingText = "คลังความรู้กำลังเตรียมบทความอยู่ อาจยังไม่พบบางบทความ ลองถามอีกครั้งในอีกสักครู่"
)

// kbServerIndex is the workspace-wide side of KB indexing: pending published articles and
// the write of one article's chunks. Members never reach it.
type kbServerIndex interface {
	kbIndexOrgs(ctx context.Context) ([]string, error)
	kbIndexCandidates(ctx context.Context, org string, limit int) ([]ragIndexCandidate, error)
	kbIndexWrite(ctx context.Context, org string, cand ragIndexCandidate, rows []erpwire.Row) error
}

func (rt *daemonRuntime) kbServerIndex() kbServerIndex {
	switch {
	case rt.appPool != nil:
		return pgKBIndex{rt}
	case rt.memERP != nil:
		return rt.memERP
	}
	return nil
}

type kbIndexState struct {
	mu     sync.Mutex
	ctx    context.Context // the daemon's background lifetime; nil until buildDaemon starts it
	cancel context.CancelFunc
	orgs   map[string]*kbOrgIndex
	wg     sync.WaitGroup // the goroutines below; Close waits so none writes after the daemon closes
}

// kbOrgIndex is one workspace's worker. A request bumps wanted and wakes the worker; a run
// that started after the request sets done to it, so a waiter knows its request was served.
type kbOrgIndex struct {
	mu      sync.Mutex
	wanted  uint64
	done    uint64
	changed chan struct{}
	kick    chan struct{}
}

// kbIndexStart indexes every workspace with pending articles in the background.
func (rt *daemonRuntime) kbIndexStart(ctx context.Context) {
	idx := rt.kbServerIndex()
	if idx == nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	rt.kbIndex.mu.Lock()
	rt.kbIndex.ctx, rt.kbIndex.cancel = ctx, cancel
	rt.kbIndex.wg.Add(1)
	rt.kbIndex.mu.Unlock()
	go func() {
		defer rt.kbIndex.wg.Done()
		orgs, err := idx.kbIndexOrgs(ctx)
		if err != nil {
			return
		}
		for _, org := range orgs {
			rt.kbIndexRequest(org)
		}
	}()
}

// kbIndexStop cancels the indexer goroutines and waits for them at most kbIndexStopWait.
func (rt *daemonRuntime) kbIndexStop() {
	rt.kbIndex.mu.Lock()
	if rt.kbIndex.cancel != nil {
		rt.kbIndex.cancel()
	}
	rt.kbIndex.ctx = nil // later requests start no worker
	rt.kbIndex.mu.Unlock()
	done := make(chan struct{})
	go func() {
		rt.kbIndex.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(kbIndexStopWait):
		log.Printf("obserpd kb: indexer still busy %s after close; not waiting for it", kbIndexStopWait)
	}
}

// kbIndexRequest asks the workspace's worker for a pass and returns it with the request's
// ticket; nil when the daemon runs no background indexer.
func (rt *daemonRuntime) kbIndexRequest(org string) (*kbOrgIndex, uint64) {
	rt.kbIndex.mu.Lock()
	ctx := rt.kbIndex.ctx
	if ctx == nil || org == "" || ctx.Err() != nil {
		rt.kbIndex.mu.Unlock()
		return nil, 0
	}
	if rt.kbIndex.orgs == nil {
		rt.kbIndex.orgs = map[string]*kbOrgIndex{}
	}
	x := rt.kbIndex.orgs[org]
	if x == nil {
		x = &kbOrgIndex{changed: make(chan struct{}), kick: make(chan struct{}, 1)}
		rt.kbIndex.orgs[org] = x
		rt.kbIndex.wg.Add(1)
		go func() {
			defer rt.kbIndex.wg.Done()
			rt.kbIndexWorker(ctx, org, x)
		}()
	}
	rt.kbIndex.mu.Unlock()
	x.mu.Lock()
	x.wanted++
	ticket := x.wanted
	x.mu.Unlock()
	select {
	case x.kick <- struct{}{}:
	default: // a pass is already queued; it will serve this ticket too
	}
	return x, ticket
}

// wait reports whether a pass started after ticket finished within d.
func (x *kbOrgIndex) wait(ctx context.Context, ticket uint64, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		x.mu.Lock()
		served, ch := x.done >= ticket, x.changed
		x.mu.Unlock()
		if served {
			return true
		}
		select {
		case <-ch:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

func (rt *daemonRuntime) kbIndexWorker(ctx context.Context, org string, x *kbOrgIndex) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-x.kick:
		}
		x.mu.Lock()
		target := x.wanted
		x.mu.Unlock()
		seen := target
		rt.kbIndexOrg(ctx, org, func() bool {
			x.mu.Lock()
			defer x.mu.Unlock()
			newer := x.wanted > seen
			seen = x.wanted
			return newer
		})
		x.mu.Lock()
		x.done = target
		close(x.changed)
		x.changed = make(chan struct{})
		x.mu.Unlock()
	}
}

// kbIndexOrg indexes the workspace's pending published articles in batches, newest first,
// one article per embedding call so an ask's question embedding never waits long behind it.
// When newer reports a request that came in mid-batch (a publish, an ask) it lists again, so a
// just-published article is not queued behind the rest of a long backlog. On Postgres it then
// embeds chunks that lack the current embedder's vector.
func (rt *daemonRuntime) kbIndexOrg(ctx context.Context, org string, newer func() bool) (indexed int) {
	idx := rt.kbServerIndex()
	if idx == nil {
		return 0
	}
	backend, call, label := rt.kbEmbedRoute(ctx)
	for ctx.Err() == nil {
		cands, err := idx.kbIndexCandidates(ctx, org, kbIndexBatch)
		if err != nil || len(cands) == 0 {
			break
		}
		wrote, relist := 0, false
		for _, cand := range cands {
			if ctx.Err() != nil {
				return indexed
			}
			_, rows, hasVectors := rt.knowledgeChunkRows(ctx, org, cand, backend, call, label)
			if len(rows) == 0 {
				continue
			}
			err := idx.kbIndexWrite(ctx, org, cand, rows)
			if err != nil && hasVectors {
				// Without pgvector or with a rejected vector the article is still found by its words.
				for _, row := range rows {
					delete(row, "embedding")
					delete(row, "embedding_model")
				}
				err = idx.kbIndexWrite(ctx, org, cand, rows)
			}
			if err == nil {
				wrote++
			}
			if relist = newer(); relist {
				break
			}
		}
		indexed += wrote
		if !relist && (wrote == 0 || len(cands) < kbIndexBatch) {
			break // nothing more, or a batch that cannot be written: the next request retries
		}
	}
	if call != "" {
		for ctx.Err() == nil && rt.kbBackfillEmbeddings(ctx, org, backend, call, label, 16) > 0 {
		}
	}
	return indexed
}

// kbIndexBeforeAsk gives the worker at most kbAskIndexBudget to index what is pending and
// reports whether articles may still be missing from the search.
func (rt *daemonRuntime) kbIndexBeforeAsk(ctx context.Context, actor erpwire.Actor) (pending bool) {
	if x, ticket := rt.kbIndexRequest(actor.OrgID()); x != nil {
		return !x.wait(ctx, ticket, kbAskIndexBudget)
	}
	// No background indexer (another store): index as the reader, within the same budget.
	deadline := time.Now().Add(kbAskIndexBudget)
	for time.Now().Before(deadline) {
		if n, _, _, err := rt.indexKnowledgeSources(ctx, actor, kbIndexBatch, []string{kbSourceKind}); err != nil || n < kbIndexBatch {
			return false
		}
	}
	return true
}

// pgKBIndex runs as kb_indexer: kb_index_pending_orgs, kb_index_pending and kb_index_article.
type pgKBIndex struct{ rt *daemonRuntime }

func (p pgKBIndex) kbIndexOrgs(ctx context.Context) ([]string, error) {
	var orgs []string
	err := p.rt.asKBIndexer(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select org_id::text from public.kb_index_pending_orgs() org_id")
		if err != nil {
			return err
		}
		orgs, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return orgs, err
}

func (p pgKBIndex) kbIndexCandidates(ctx context.Context, org string, limit int) ([]ragIndexCandidate, error) {
	var out []ragIndexCandidate
	err := p.rt.asKBIndexer(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select source_kind, source_id::text, source_sha256, body from public.kb_index_pending($1::uuid, $2)", org, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ragIndexCandidate, error) {
			var c ragIndexCandidate
			return c, row.Scan(&c.SourceKind, &c.SourceID, &c.SourceSHA256, &c.Body)
		})
		return err
	})
	return out, err
}

func (p pgKBIndex) kbIndexWrite(ctx context.Context, org string, cand ragIndexCandidate, rows []erpwire.Row) error {
	chunks, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	// A vector's or a digest's digits can read as an ID, so they go opaque and every other value is screened.
	// The database checks the digest against the stored article (kb_index_article), so it is a server value.
	bare := make([]erpwire.Row, len(rows))
	for i, r := range rows {
		bare[i] = maps.Clone(r)
		delete(bare[i], "embedding")
		delete(bare[i], "source_sha256")
	}
	text, err := json.Marshal(bare)
	if err != nil {
		return err
	}
	if err := phiguard.ScreenRow(string(text)); err != nil {
		return err
	}
	return p.rt.asKBIndexer(ctx, func(tx pgx.Tx) error {
		_, err := phiguard.ExecPG(ctx, tx, "select public.kb_index_article($1::uuid, $2::uuid, $3, $4::jsonb)", org, cand.SourceID, phiguard.OpaqueText(cand.SourceSHA256), phiguard.OpaqueText(chunks))
		return err
	})
}

// asKBIndexer runs f in a transaction as kb_indexer, the only role that writes KB chunks.
func (rt *daemonRuntime) asKBIndexer(ctx context.Context, f func(pgx.Tx) error) error {
	return rt.asDBRole(ctx, "kb_indexer", f)
}

// asDBRole runs f in a transaction as one of the server-only worker roles (a constant, never input).
func (rt *daemonRuntime) asDBRole(ctx context.Context, role string, f func(pgx.Tx) error) error {
	tx, err := rt.appPool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = phiguard.ExecPG(ctx, tx, "set local role "+pgx.Identifier{role}.Sanitize()); err != nil {
		return err
	}
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
