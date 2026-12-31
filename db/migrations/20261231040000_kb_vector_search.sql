-- Item 72: the knowledge assistant ranks by meaning as well as by words, and searches 1,000 chunks in
-- well under a second. Who may read which chunk does not change.

-- knowledge_search runs as the caller and casts to extensions.vector. Supabase grants this schema
-- already; the desktop creates it with pgvector (20261203010000_knowledge_rag.sql) and must grant it,
-- or every search with a query vector fails with "permission denied for schema extensions".
do $$ begin
  if exists (select 1 from pg_catalog.pg_namespace where nspname = 'extensions') then
    grant usage on schema extensions to authenticated;
  end if;
end $$;

-- The caller's audience in every workspace, once per statement: 'member:<org>' where private.is_org_member
-- is true, 'staff:<org>' where private.is_org_staff is, and the 'role:', 'department:' and 'branch:' keys
-- private.kb_in_audience matches against an article's three audience lists. The same tables and conditions
-- as those per-row helpers, which stay for kb_reads and the definer functions.
create function private.kb_audience_keys()
returns text[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(k.key), '{}'::text[]) from (
    select 'member:' || o.org_id::text as key from unnest(private.member_org_ids()) o(org_id)
    union all
    select 'staff:' || m.org_id::text from public.memberships m
      where m.user_id = (select auth.uid()) and m.deactivated_at is null and m.role in ('owner', 'admin')
        and m.org_id = any (private.member_org_ids())
    union all
    select 'role:' || m.org_id::text || ':' || m.role::text from public.memberships m
      where m.user_id = (select auth.uid()) and m.deactivated_at is null
    union all
    select 'department:' || p.org_id::text || ':' || p.department_id::text from public.org_positions p
      where p.user_id = (select auth.uid()) and p.department_id is not null
    union all
    select 'branch:' || e.org_id::text || ':' || e.home_branch from public.hr_ssf_employees e
      where e.member_id = (select auth.uid()) and (e.termination_date is null or e.termination_date > current_date)
        and e.home_branch is not null) k;
$$;
revoke all on function private.kb_audience_keys() from public, anon, service_role;
grant execute on function private.kb_audience_keys() to authenticated;

-- kb_articles_read of 20261231030000_kb_assistant_rbac.sql with the per-row audience helpers replaced by
-- that key set: kb_in_audience(org, lists) is "member:<org>" and an audience key of the row in the set;
-- kb_audience_allows(org, lists) is "member:<org>" and ("staff:<org>", an audience for everyone, or such
-- a key). About 0.24 ms a row before (1,000 articles: 241 ms per statement). supabase/tests/kb_rls_parity.sql
-- compares the old and new rules for every fixture caller and article.
drop policy kb_articles_read on public.kb_articles;
create policy kb_articles_read on public.kb_articles for select to authenticated
  using ((status = 'published' and org_id = any ((select private.permission_org_ids(array['kb:read']))::uuid[])
      and ('member:' || org_id::text) = any ((select private.kb_audience_keys())::text[])
      and ((confidentiality <> 'confidential' and (audience_everyone or ('staff:' || org_id::text) = any ((select private.kb_audience_keys())::text[])))
        or (array(select 'role:' || org_id::text || ':' || r from unnest(audience_roles) r)
          || array(select 'department:' || org_id::text || ':' || d::text from unnest(audience_department_ids) d)
          || array(select 'branch:' || org_id::text || ':' || b from unnest(audience_branch_codes) b)) && (select private.kb_audience_keys())::text[]))
    or (org_id = any ((select private.permission_org_ids(array['kb:publish', 'kb:admin']))::uuid[])
      and (confidentiality <> 'confidential' or reviewer_id = (select auth.uid())
        or (('member:' || org_id::text) = any ((select private.kb_audience_keys())::text[])
          and (array(select 'role:' || org_id::text || ':' || r from unnest(audience_roles) r)
            || array(select 'department:' || org_id::text || ':' || d::text from unnest(audience_department_ids) d)
            || array(select 'branch:' || org_id::text || ':' || b from unnest(audience_branch_codes) b)) && (select private.kb_audience_keys())::text[])))
    or (status <> 'published' and department_id = any ((select private.kb_author_department_ids())::uuid[])));

-- The published KB articles the caller reads, once per statement. It runs as the caller, so
-- kb_articles_read decides: the same rows private.knowledge_source_visible('kb_article', id) checked
-- one chunk at a time (about 1.8 ms a chunk: the article policy and its helpers ran per call).
create function private.kb_readable_article_ids()
returns uuid[] language sql stable security invoker set search_path = '' as $$
  select coalesce(array_agg(a.id), '{}'::uuid[]) from public.kb_articles a where a.status = 'published';
$$;
revoke all on function private.kb_readable_article_ids() from public, anon, service_role;
grant execute on function private.kb_readable_article_ids() to authenticated;

-- Same rule as 20261231030000_kb_assistant_rbac.sql: a member of the workspace (private.member_org_ids is
-- is_org_member once per statement), and either a KB article chunk of an article the caller reads, or
-- any other source the caller reads with the source module and the assistant module.
drop policy knowledge_chunks_read on public.knowledge_chunks;
create policy knowledge_chunks_read on public.knowledge_chunks for select to authenticated
  using (org_id = any ((select private.member_org_ids())::uuid[])
    and case when source_kind = 'kb_article'
      then source_id = any ((select private.kb_readable_article_ids())::uuid[])
      else private.knowledge_source_visible(source_kind, source_id) and private.has_module_action(org_id, module, 'access')
        and org_id = any ((select private.module_org_ids('{assistant}'::text[]))::uuid[])
        and org_id = any ((select private.module_action_org_ids('assistant', 'access'))::uuid[]) end);

-- KB article chunks, embeddings included, are written only by obserpd's indexer. A member-level update
-- policy on other sources (the desktop embedding backfill) never reaches them.
create policy knowledge_chunks_kb_indexer_only on public.knowledge_chunks as restrictive for update to authenticated
  using (source_kind <> 'kb_article') with check (source_kind <> 'kb_article');

-- Embedding backfill for KB chunks indexed before an embedder ran, or with another model. Both run as
-- kb_indexer, like kb_index_article; only the two embedding columns change.
create function public.kb_chunks_to_embed(p_org_id uuid, p_model text, p_limit integer default 16)
returns table(id uuid, source_id uuid, ordinal smallint, content text)
language sql stable security definer set search_path = '' as $$
  select c.id, c.source_id, c.ordinal, c.content
  from public.knowledge_chunks c join public.kb_articles a on a.org_id = c.org_id and a.id = c.source_id and a.status = 'published'
  where c.org_id = p_org_id and c.source_kind = 'kb_article' and c.embedding_model is distinct from p_model
  order by c.created_at desc, c.id
  limit least(greatest(coalesce(p_limit, 16), 1), 64);
$$;
revoke all on function public.kb_chunks_to_embed(uuid, text, integer) from public, anon, authenticated, service_role;
grant execute on function public.kb_chunks_to_embed(uuid, text, integer) to kb_indexer;

create function public.kb_embed_chunks(p_org_id uuid, p_model text, p_chunks jsonb)
returns integer language plpgsql security definer set search_path = '' as $$
declare written integer;
begin
  if p_org_id is null or p_model is null or jsonb_typeof(p_chunks) is distinct from 'array' or jsonb_array_length(p_chunks) > 64 then
    raise exception 'Invalid knowledge embeddings' using errcode = '22023';
  end if;
  update public.knowledge_chunks c set embedding = e.v, embedding_model = p_model
  from (select (x ->> 'id')::uuid as id,
          array(select y.v::real from jsonb_array_elements_text(x -> 'embedding') with ordinality y(v, n) order by y.n) as v
        from jsonb_array_elements(p_chunks) x where jsonb_typeof(x -> 'embedding') = 'array') e
  where c.id = e.id and c.org_id = p_org_id and c.source_kind = 'kb_article';
  get diagnostics written = row_count;
  return written;
end $$;
revoke all on function public.kb_embed_chunks(uuid, text, jsonb) from public, anon, authenticated, service_role;
grant execute on function public.kb_embed_chunks(uuid, text, jsonb) to kb_indexer;

-- Both legs rank one pass over the chunks the caller may read: row security on a chunk costs far more
-- than scoring it, and a second scan for the vector leg doubled every search. When pgvector is
-- missing the vector leg is skipped and the text leg answers alone. Where private.knowledge_acl_allows
-- exists (the document ACL of the ERP role matrix) both legs apply it too, as before.
create or replace function public.knowledge_search(p_org_id uuid, p_terms text[], p_embedding real[] default null, p_embedding_model text default null, p_limit integer default 24, p_source_kinds text[] default null)
returns table(leg text, rank integer, score double precision, chunk_id uuid, source_kind text, source_id uuid, module text,
  ordinal smallint, title text, href text, content text, created_at timestamptz)
language plpgsql stable security invoker set search_path = '' as $$
#variable_conflict use_column
declare
  lim integer := least(greatest(coalesce(p_limit, 24), 1), 50);
  terms text[];
  vector_schema text;
  distance text := 'null::double precision';
  acl text := '';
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
  if to_regprocedure('private.knowledge_acl_allows(uuid,text,uuid)') is not null then
    acl := 'and private.knowledge_acl_allows(c.org_id, c.source_kind, c.source_id)';
  end if;
  return query execute format($q$
    with visible as materialized (
      select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
        lower(normalize(c.content, nfkc)) as folded, %s as distance
      from public.knowledge_chunks c
      where c.org_id = $1 and ($6::text[] is null or c.source_kind = any ($6::text[])) %s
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
    select * from lexical union all select * from nearest $q$, distance, acl)
  using p_org_id, terms, p_embedding_model, p_embedding, lim, p_source_kinds;
end $$;
