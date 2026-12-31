package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestKBIndexArchiveRace(t *testing.T) {
	if os.Getenv("OBSERP_PG_BIN") == "" || os.Getenv("OBSERP_NATIVE_TEST_BUNDLE") == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE for the KB PostgreSQL proof")
	}
	db := useTestDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, db.adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, sql, args...); must(err) }
	begin := func() pgx.Tx { t.Helper(); tx, err := pool.Begin(ctx); must(err); return tx }
	requireCode := func(err error, code string) {
		t.Helper()
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != code {
			t.Fatalf("want SQLSTATE %s, got %v", code, err)
		}
	}
	org, other := uuid.NewString(), uuid.NewString()
	for _, id := range []string{org, other} {
		exec("insert into public.organizations(id,name,slug) values ($1,'Synthetic KB race',$2)", id, "kb-"+id)
	}
	article := func(tenant string) string {
		id := uuid.NewString()
		exec("insert into public.kb_articles(id,org_id,title,body,status) values ($1,$2,'Race','Original text','published')", id, tenant)
		return id
	}
	// Hold the winning transaction open and bound the loser's wait. No sleep or
	// reliance on lucky interleaving. Retry the same candidate after the commit.
	const write = `select public.kb_index_article($1,$2,$3,'[{"ordinal":0,"span_start":0,"span_end":4}]')`
	for _, tc := range []struct{ update, code string }{
		{"update public.kb_articles set status='archived' where id=$1", "42501"},
		{"update public.kb_articles set body='Updated text' where id=$1", "40001"},
	} {
		id := article(org)
		var digest string
		must(pool.QueryRow(ctx, "select source_sha256 from public.kb_index_pending($1,50) where source_id=$2", org, id).Scan(&digest))
		edit := begin()
		defer edit.Rollback(ctx)
		_, err = edit.Exec(ctx, "set transaction isolation level repeatable read")
		must(err)
		_, err = edit.Exec(ctx, tc.update, id)
		must(err)
		worker := begin()
		defer worker.Rollback(ctx)
		_, err = worker.Exec(ctx, "set local role kb_indexer; set local lock_timeout='250ms'")
		must(err)
		_, err = worker.Exec(ctx, write, org, id, digest)
		requireCode(err, "55P03")
		must(worker.Rollback(ctx))
		must(edit.Commit(ctx))
		worker = begin()
		defer worker.Rollback(ctx)
		_, err = worker.Exec(ctx, "set local role kb_indexer")
		must(err)
		_, err = worker.Exec(ctx, write, org, id, digest)
		requireCode(err, tc.code)
		must(worker.Rollback(ctx))

		// When the indexer wins, the change must wait, then purge its committed chunks.
		id = article(org)
		worker = begin()
		defer worker.Rollback(ctx)
		_, err = worker.Exec(ctx, "set local role kb_indexer")
		must(err)
		var written int
		must(worker.QueryRow(ctx, write, org, id, digest).Scan(&written))
		if written != 1 {
			t.Fatal("missing published chunk")
		}
		edit = begin()
		defer edit.Rollback(ctx)
		_, err = edit.Exec(ctx, "set local lock_timeout='250ms'")
		must(err)
		_, err = edit.Exec(ctx, tc.update, id)
		requireCode(err, "55P03")
		must(edit.Rollback(ctx))
		// Native writes start their repeatable-read snapshot during identity checks,
		// before attempting to lock the article. An invisible index must abort them.
		edit = begin()
		defer edit.Rollback(ctx)
		_, err = edit.Exec(ctx, "set transaction isolation level repeatable read; select 1")
		must(err)
		must(worker.Commit(ctx))
		_, err = edit.Exec(ctx, tc.update, id)
		requireCode(err, "40001")
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.ConstraintName != "kb_index_snapshot_1" {
			t.Fatalf("unclassified race: %v", err)
		}
		must(edit.Rollback(ctx))
		exec(tc.update, id)
		var count int
		must(pool.QueryRow(ctx, "select count(*) from public.knowledge_chunks where org_id=$1", org).Scan(&count))
		if count != 0 {
			t.Fatalf("retained %d stale chunks", count)
		}
	}

	// An incremental index can update an existing marker. Deletion must
	// also detect an invisible marker and leave none after a fresh retry.
	id := article(org)
	const add = `select public.kb_index_article($1,$2,encode(sha256(convert_to(body,'UTF8')),'hex'),jsonb_build_array(jsonb_build_object('ordinal',$3::int,'span_start',0,'span_end',4))) from private.knowledge_source('kb_article',$2)`
	exec(add, org, id, 0)
	stale := begin()
	defer stale.Rollback(ctx)
	_, err = stale.Exec(ctx, "set transaction isolation level repeatable read; select 1")
	must(err)
	exec(add, org, id, 1)
	_, err = stale.Exec(ctx, "delete from public.kb_articles where id=$1", id)
	requireCode(err, "40001")
	must(stale.Rollback(ctx))
	exec("delete from public.kb_articles where id=$1", id)
	var clean bool
	must(pool.QueryRow(ctx, `select not exists(select from private.kb_index_fences)
        and not has_table_privilege('authenticated','private.kb_index_fences','SELECT, INSERT, UPDATE, DELETE')
        and not has_table_privilege('kb_indexer','private.kb_index_fences','SELECT, INSERT, UPDATE, DELETE')`).Scan(&clean))
	if !clean {
		t.Fatal("fence leaked rows or permissions")
	}

	// Recreate the pre-migration race through a second connection, using ordinary
	// insert triggers with the last committed article before retirement.
	archived, changed, live, elsewhere := article(org), article(org), article(org), article(other)
	author := uuid.NewString()
	exec("insert into auth.users(id,email,email_confirmed_at) values ($1,'race@example.invalid',now())", author)
	exec("insert into public.memberships(org_id,user_id,role) values ($1,$2,'owner')", org, author)
	exec("insert into public.knowledge_notes(id,org_id,slug,title,body,author_id,updated_by) values ($1,$2,'same-id','Note','Original text',$3,$3)", archived, org, author)
	// A worker using the old function body may still be open while a hot
	// migration replaces it. It has not touched the article yet.
	worker := begin()
	defer worker.Rollback(ctx)
	_, err = worker.Exec(ctx, "select 1")
	must(err)
	migration, err := os.ReadFile("../../../db/migrations/20261231100514_kb_index_serialization.sql")
	must(err)
	sweep, err := os.ReadFile("../../../db/migrations/20261231100515_kb_index_drain.sql")
	must(err)
	exec(string(migration))
	_, err = pool.Exec(ctx, string(sweep))
	requireCode(err, "55006")
	edit := begin()
	defer edit.Rollback(ctx)
	_, err = edit.Exec(ctx, "update public.kb_articles set status='archived' where id=$1", archived)
	must(err)
	_, err = edit.Exec(ctx, "update public.kb_articles set body='Updated text' where id=$1", changed)
	must(err)
	insert := `insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end)
 select org_id,$1,$2,encode(sha256(convert_to(body,'UTF8')),'hex'),0,0,4 from private.knowledge_source($1,$2)`
	for _, id := range []string{archived, changed, live, elsewhere} {
		_, err = worker.Exec(ctx, insert, "kb_article", id)
		must(err)
	}
	exec(insert, "note", archived)
	must(edit.Commit(ctx))
	must(worker.Commit(ctx))
	var before int
	must(pool.QueryRow(ctx, "select count(*) from public.knowledge_chunks where org_id in ($1,$2)", org, other).Scan(&before))
	if before != 5 {
		t.Fatalf("cleanup fixture: got %d chunks, want 5", before)
	}
	// A runner batching both files would reopen the race. Reject that
	// configuration, and accept cleanup after the earlier file committed.
	_, err = pool.Exec(ctx, string(migration)+"\n"+string(sweep))
	requireCode(err, "55006")
	exec(string(sweep))
	exec(string(sweep))
	var kept, articles, unexpected int
	must(pool.QueryRow(ctx, `select count(*) filter(where (source_kind='note' and source_id=$1) or (source_kind='kb_article' and source_id in ($2,$3))),
 count(*) filter(where source_kind='kb_article' and source_id in ($1,$4)),
 (select count(*) from public.kb_articles where id in ($1,$2,$3,$4)) from public.knowledge_chunks`, archived, live, elsewhere, changed).Scan(&kept, &unexpected, &articles))
	if kept != 3 || unexpected != 0 || articles != 4 {
		t.Fatalf("retained valid %d stale %d source articles %d", kept, unexpected, articles)
	}
}

type kbFenceStore struct {
	recordingStore
	writes int
	first  error
	repeat bool
}

func (s *kbFenceStore) Write(ctx context.Context, a erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	s.writes++
	if s.writes == 1 || s.repeat {
		return s.first
	}
	return s.recordingStore.Write(ctx, a, fn)
}

func TestKBCommandSnapshotRetry(t *testing.T) {
	for _, tc := range []struct {
		name, state, constraint string
		version, attempts       int
		repeat, success         bool
	}{
		{"one retry", "40001", "kb_index_snapshot_7", 7, 2, false, true},
		{"changed version", "40001", "kb_index_snapshot_7", 8, 2, false, false},
		{"genuine concurrent edit", "40001", "", 7, 1, false, false},
		{"other conflict", "23505", "kb_index_snapshot_7", 7, 1, false, false},
		{"bounded", "40001", "kb_index_snapshot_7", 7, 2, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &kbFenceStore{first: &erpcore.DatabaseError{State: tc.state, Constraint: tc.constraint}, repeat: tc.repeat}
			s.selectRows = []erpwire.Row{{"version": tc.version}}
			rt := &daemonRuntime{erpStore: s}
			_, err := rt.kbCommand(httptest.NewRequest("POST", "/", nil), erpwire.Actor{}, "archive", uuid.NewString(), erpwire.Row{}, "")
			if s.writes != tc.attempts || (err == nil) != tc.success || (s.lastCommandName == "kb_article_command") != tc.success {
				t.Fatalf("writes=%d command=%q err=%v", s.writes, s.lastCommandName, err)
			}
		})
	}
}
