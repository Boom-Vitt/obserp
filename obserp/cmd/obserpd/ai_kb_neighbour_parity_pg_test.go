package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/jackc/pgx/v5"
)

// pgxReadTx is just enough of erpwire.ReadTx for kbReadNeighbours, inside a transaction that already
// runs as the caller (role authenticated plus their JWT claims).
type pgxReadTx struct{ tx pgx.Tx }

func (p pgxReadTx) Select(context.Context, erpwire.Select) (erpwire.Selection, error) {
	return erpwire.Selection{}, fmt.Errorf("not used")
}

func (p pgxReadTx) ReadRPC(ctx context.Context, fn string, args erpwire.Row) (json.RawMessage, error) {
	var named []string
	var vals []any
	for k, v := range args {
		vals = append(vals, v)
		named = append(named, fmt.Sprintf("%s => $%d", k, len(vals)))
	}
	sql := fmt.Sprintf("select to_jsonb(public.%s(%s))", fn, strings.Join(named, ", "))
	if fn == "knowledge_search" { // set-returning, aggregated as erpcore does
		sql = "select coalesce(jsonb_agg(result), '[]'::jsonb) from (" + sql + " as result) rpc_rows"
	}
	var raw json.RawMessage
	err := p.tx.QueryRow(ctx, sql, vals...).Scan(&raw)
	return raw, err
}

// TestKBNeighbourReadMatchesFullRead runs on an existing scale store (no store is built here): for each
// audience it compares kb_article_neighbours with every published article the caller reads, as Go
// would use them. IDF weights, tag document frequencies and the graph hops must match exactly; the
// related-article links are approximate by design and only counted.
//
//	OBSERP_KB_PARITY_DSN  admin connection (the password stays in the environment)
//	OBSERP_KB_PARITY_ORG  org id
//	OBSERP_KB_PARITY_USERS  name=user_id,... (each needs a live auth.sessions row)
func TestKBNeighbourReadMatchesFullRead(t *testing.T) {
	t.Parallel()
	dsn, org, users := os.Getenv("OBSERP_KB_PARITY_DSN"), os.Getenv("OBSERP_KB_PARITY_ORG"), os.Getenv("OBSERP_KB_PARITY_USERS")
	if dsn == "" || org == "" || users == "" {
		t.Skip("set OBSERP_KB_PARITY_DSN, OBSERP_KB_PARITY_ORG and OBSERP_KB_PARITY_USERS")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal("connect failed") // the error would echo the DSN
	}
	defer conn.Close(ctx)

	// Questions: titles spread over the store, plus articles whose body cites a document code.
	var questions []string
	rows, err := conn.Query(ctx, `(select title from public.kb_articles where org_id = $1::uuid and status = 'published'
			order by md5(id::text) limit 16)
		union all (select title from public.kb_articles where org_id = $1::uuid and status = 'published' and body ~* 'hdg-'
			order by md5(id::text) limit 8)`, org)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			t.Fatal(err)
		}
		questions = append(questions, q)
	}
	if rows.Close(); rows.Err() != nil || len(questions) == 0 {
		t.Fatalf("questions: %v (%d)", rows.Err(), len(questions))
	}

	for _, pair := range strings.Split(users, ",") {
		name, user, _ := strings.Cut(pair, "=")
		t.Run(name, func(t *testing.T) {
			var hops, related, relatedSame int
			for _, q := range questions {
				terms := kbQueryTerms(q)
				tx, err := conn.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback(ctx) // a failed question must not leave the connection as the caller
				var sid string
				if err := tx.QueryRow(ctx, `select id::text from auth.sessions where user_id = $1::uuid and not_after > now()
					order by created_at desc limit 1`, user).Scan(&sid); err != nil {
					t.Fatalf("live session for %s: %v", name, err)
				}
				claims, _ := json.Marshal(map[string]string{"sub": user, "role": "authenticated", "aal": "aal1", "session_id": sid})
				if _, err := tx.Exec(ctx, `select set_config('request.jwt.claim.sub', $1, true), set_config('request.jwt.claims', $2, true),
					set_config('statement_timeout', '600s', true)`, user, string(claims)); err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec(ctx, `set local role authenticated`); err != nil {
					t.Fatal(err)
				}
				rtx := pgxReadTx{tx}
				var hits []kbHit
				raw, err := rtx.ReadRPC(ctx, "knowledge_search", erpwire.Row{"p_org_id": org, "p_terms": terms, "p_limit": 24, "p_source_kinds": []string{kbSourceKind}})
				if err == nil {
					err = json.Unmarshal(raw, &hits)
				}
				if err != nil {
					t.Fatalf("knowledge_search %q: %v", q, err)
				}
				nb, err := kbReadNeighbours(ctx, rtx, org, q, terms, hits)
				if err != nil {
					t.Fatalf("kb_article_neighbours %q: %v", q, err)
				}
				var full []erpwire.Row
				if err := tx.QueryRow(ctx, `select coalesce(jsonb_agg(jsonb_build_object('id', id, 'title', title, 'category', category,
						'tags', tags, 'body', body, 'updated_at', updated_at) order by id), '[]')
					from public.kb_articles where org_id = $1::uuid and status = 'published'`, org).Scan(&full); err != nil {
					t.Fatal(err)
				}
				_ = tx.Rollback(ctx)

				corpus := make([]string, 0, len(full))
				fullTagDF := map[string]int{}
				for _, a := range full {
					corpus = append(corpus, kbFold(stringValue(a["title"])+"\n"+stringValue(a["category"])+"\n"+stringValue(a["body"])))
					seen := map[string]bool{}
					for _, tag := range kbStrings(a["tags"]) {
						if tag != "" && !seen[tag] && !(len(tag) > 4 && strings.EqualFold(tag[:4], "HDG-")) {
							seen[tag] = true
							fullTagDF[tag]++
						}
					}
				}
				if int(nb.N) != len(full) {
					t.Fatalf("%q: n=%v, the caller reads %d", q, nb.N, len(full))
				}
				want := kbTermWeights(terms, corpus)
				got := make(map[string]float64, len(terms))
				for _, term := range terms {
					got[term] = kbIDF(nb.N, nb.DF[term])
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%q: weights %v, want %v", q, got, want)
				}
				for _, a := range nb.Articles {
					for _, tag := range kbStrings(a["tags"]) {
						if _, ok := fullTagDF[tag]; ok && nb.TagDF[tag] != fullTagDF[tag] {
							t.Fatalf("%q: tag %q df=%d, want %d", q, tag, nb.TagDF[tag], fullTagDF[tag])
						}
					}
				}
				out := kbRankWithFloor(terms, want, hits, kbMinCoverage)
				if len(out) > kbContextArticles {
					out = out[:kbContextArticles]
				}
				if len(out) == 0 {
					continue
				}
				wantHops := kbAppendGraphHopsWithHits(out, q, terms, want, hits, full, nil)
				gotHops := kbAppendGraphHopsWithHits(out, q, terms, got, hits, nb.Articles, nb.TagDF)
				if !reflect.DeepEqual(gotHops, wantHops) {
					t.Fatalf("%q: graph hops differ\n got %+v\nwant %+v", q, gotHops[len(out):], wantHops[len(out):])
				}
				hops += len(wantHops) - len(out)
				wr, gr := kbRelatedArticles(out, full), kbRelatedArticles(out, nb.Articles)
				related++
				if reflect.DeepEqual(wr, gr) {
					relatedSame++
				}
			}
			t.Logf("%s: %d questions, weights, tag df and %d graph hops equal; related links equal on %d/%d answered",
				name, len(questions), hops, relatedSame, related)
		})
	}
}
