package phiguard_test

import "testing"

// R8 class 3: the scanner reads a SELECT of a writing function as a write, so a raw call there is a
// sink. A function writes unless db/migrations creates it STABLE or IMMUTABLE.
func TestR8ScannerSelectOfWritingFunctionIsAWrite(t *testing.T) {
	loadSQLFuncs(t)
	for q, readOnly := range map[string]bool{
		// writes
		"SELECT public.data_factory($1::uuid, $2, $3::jsonb)::text":         false,
		"select public.data_factory($1)":                                    false,
		"SELECT data_factory($1)":                                           false, // bare name, volatile in the migrations
		`SELECT "public"."data_factory"($1)`:                                false,
		"select public . data_factory ($1)":                                 false,
		"select public.kb_index_article($1::uuid, $2::uuid, $3, $4::jsonb)": false,
		"select public.kb_embed_chunks($1::uuid, $2, $3::jsonb)":            false,
		"SELECT * FROM public.record_upload($1)":                            false, // unknown, schema named
		"WITH x AS (SELECT app.save_note($1)) SELECT 1":                     false,
		"SELECT obs.f ($1)":                                                 false,
		`SELECT "public".x($1)`:                                             false,
		"SELECT lower($1), public.kb_index_article($1, $2, $3, $4)":         false,
		"INSERT INTO t VALUES ($1)":                                         false,
		"SELECT 1; UPDATE t SET a = $1":                                     false,
		// reads
		"select id::text, content from public.kb_chunks_to_embed($1::uuid, $2, $3)": true, // stable
		"select source_kind, body from public.kb_index_pending($1::uuid, $2)":       true,
		"select org_id from public.kb_index_pending_orgs() where org_id = $1":       true,
		"SELECT id FROM notes WHERE org_id = $1":                                    true,
		"SELECT count(*) FROM public.notes WHERE id = $1":                           true,
		"SELECT t.name FROM t WHERE t.id = $1":                                      true,
		"SELECT lower(name) FROM t WHERE id = any($1) AND n IN (1, 2)":              true,
		"SELECT $1::numeric(10,2)":                                                  true,
		"WITH r AS (SELECT * FROM t WHERE id = $1) SELECT * FROM r":                 true,
	} {
		if got := sqlReadOnly(q); got != readOnly {
			t.Errorf("%q: read-only = %v, want %v", q, got, readOnly)
		}
	}
}
