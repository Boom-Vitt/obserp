-- pgvector now ships in the darwin-arm64 desktop PostgreSQL. Profiles that applied
-- 20261203010000_knowledge_rag.sql before it shipped never created the extension, so create it
-- here when the server has it. Embeddings stay in knowledge_chunks.embedding (real[]): nothing
-- is copied or converted, and knowledge_search casts each stored array to vector when it ranks.
do $$ begin
  if not exists (select 1 from pg_catalog.pg_extension where extname = 'vector')
      and exists (select 1 from pg_catalog.pg_available_extensions where name = 'vector') then
    create schema if not exists extensions;
    create extension vector with schema extensions;
  end if;
exception when others then
  raise notice 'pgvector is unavailable (%); knowledge retrieval uses full text and graph expansion', sqlerrm;
end $$;

-- knowledge_search runs as the caller and names extensions.vector. Supabase grants this already;
-- the desktop creates the schema above and must grant it too.
do $$ begin
  if exists (select 1 from pg_catalog.pg_namespace where nspname = 'extensions') then
    grant usage on schema extensions to authenticated;
  end if;
end $$;

-- Backfill: chunks indexed before an embedder was available (embedding is null) or with another
-- embedding model get a vector from the indexer. Only the two embedding columns are writable,
-- under the same checks as reading the chunk; text, span and source stay as indexed.
grant update (embedding, embedding_model) on public.knowledge_chunks to authenticated;
drop policy if exists knowledge_chunks_embed on public.knowledge_chunks;
create policy knowledge_chunks_embed on public.knowledge_chunks for update to authenticated
  using (private.is_org_member(org_id) and private.has_module_action(org_id, module, 'access') and private.knowledge_source_visible(source_kind, source_id))
  with check (private.is_org_member(org_id) and private.has_module_action(org_id, module, 'access') and private.knowledge_source_visible(source_kind, source_id));

-- Both legs rank one pass over the chunks the caller may read. Row security on each chunk costs
-- far more than scoring it (about 1.8 ms a chunk against 0.02 ms for a 2,560-dimension cosine),
-- and a second scan for the vector leg doubled every search.
create or replace function public.knowledge_search(p_org_id uuid, p_terms text[], p_embedding real[] default null, p_embedding_model text default null, p_limit integer default 24)
returns table(leg text, rank integer, score double precision, chunk_id uuid, source_kind text, source_id uuid, module text,
  ordinal smallint, title text, href text, content text, created_at timestamptz)
language plpgsql stable security invoker set search_path = '' as $$
#variable_conflict use_column
declare
  lim integer := least(greatest(coalesce(p_limit, 24), 1), 50);
  terms text[];
  vector_schema text;
  distance text := 'null::double precision';
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then return; end if;
  -- Terms are folded like the content (NFKC, lower case), so callers need not pre-normalise.
  select coalesce(array_agg(distinct lower(normalize(t.term, nfkc))), '{}') into terms
    from unnest(coalesce(p_terms, '{}'::text[])) with ordinality t(term, n) where t.n <= 24 and char_length(t.term) between 1 and 64;
  if p_embedding is not null and p_embedding_model is not null and cardinality(p_embedding) between 16 and 4096 then
    select n.nspname into vector_schema from pg_catalog.pg_extension e join pg_catalog.pg_namespace n on n.oid = e.extnamespace where e.extname = 'vector';
  end if;
  if vector_schema is not null then
    distance := format('case when c.embedding_model = $3 and cardinality(c.embedding) = cardinality($4)
      then (c.embedding::%1$I.vector operator(%1$I.<=>) $4::%1$I.vector)::double precision end', vector_schema);
  elsif cardinality(terms) = 0 then
    return;
  end if;
  return query execute format($q$
    with visible as materialized (
      select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
        lower(normalize(c.content, nfkc)) as folded, %s as distance
      from public.knowledge_chunks c where c.org_id = $1
        and private.knowledge_acl_allows(c.org_id,c.source_kind,c.source_id)
    ), total as (select count(*)::double precision as n from visible),
    hits as (
      select v.id, t.term,
        ((char_length(v.folded) - char_length(replace(v.folded, t.term, ''))) / char_length(t.term))::double precision as tf
      from visible v cross join unnest($2::text[]) t(term) where strpos(v.folded, t.term) > 0
    ), df as (select h.term, count(*)::double precision as n from hits h group by h.term),
    scored as (
      select h.id, sum(ln(1 + (total.n - df.n + 0.5) / (df.n + 0.5)) * least(h.tf, 10) * 2.2 / (least(h.tf, 10) + 1.2)) as s
      from hits h join df on df.term = h.term cross join total group by h.id
    ), lexical as (
      select 'lexical'::text as leg, (row_number() over (order by s.s desc, v.id))::integer as rank, s.s as score, v.id, v.source_kind,
        v.source_id, v.module, v.ordinal, v.title, v.href, v.content, v.created_at
      from scored s join visible v on v.id = s.id order by s.s desc, v.id limit $5
    ), nearest as (
      select 'vector'::text, (row_number() over (order by v.distance, v.id))::integer, 1 - v.distance, v.id, v.source_kind,
        v.source_id, v.module, v.ordinal, v.title, v.href, v.content, v.created_at
      from visible v where v.distance = v.distance order by v.distance, v.id limit $5
    )
    select * from lexical union all select * from nearest $q$, distance)
  using p_org_id, terms, p_embedding_model, p_embedding, lim;
end $$;
