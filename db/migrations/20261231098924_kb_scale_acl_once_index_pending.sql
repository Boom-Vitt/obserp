-- RAG at hospital scale (item 246, step 2).
-- 1. The document ACL ran private.knowledge_document_allows (membership, session and site checks)
--    twice for every chunk. private.knowledge_acl_keys() evaluates the same rule once per statement:
--    the caller's member orgs, orgs with an operating site, and every ACL row the caller may not read.
--    The chunk policy and knowledge_search test chunks against those keys; the rule is unchanged.
-- 2. kb_index_pending built every pending article's text before sorting; it now sorts ids first.
-- 3. knowledge_search keyword leg: the planner guessed one visible row and rescanned the visible set
--    per hit (50 s at 10k); total is materialized and the top hits are cut before the join back.

create function private.knowledge_acl_keys()
returns text[] language sql stable security definer set search_path='' as $$
  select coalesce(array_agg(k), '{}') from (
    select 'member:' || m.org_id as k from public.memberships m
      where m.user_id = (select auth.uid()) and private.is_org_member(m.org_id)
    union
    select 'site:' || m.org_id from public.memberships m
      where m.user_id = (select auth.uid()) and private.is_org_member(m.org_id)
        and private.effective_operating_site(m.org_id) is not null
    union
    select x.k from (select distinct a.org_id, a.source_kind, a.source_id from public.knowledge_document_acls a
        join public.memberships m on m.org_id = a.org_id and m.user_id = (select auth.uid())) a
      cross join lateral (values
        ('acl:' || a.org_id || ':' || a.source_kind || ':' || a.source_id),
        (case when not private.knowledge_document_allows(a.org_id, a.source_kind, a.source_id, true)
          then 'deny:' || a.org_id || ':' || a.source_kind || ':' || a.source_id end)) x(k)
      where x.k is not null
  ) keys
$$;
-- shortcut: "= any" scans the key array per chunk; fine for hundreds of ACL rows, use a hashed set if an org has tens of thousands.
revoke all on function private.knowledge_acl_keys() from public, anon, service_role;
grant execute on function private.knowledge_acl_keys() to authenticated;

alter policy knowledge_document_acl on public.knowledge_chunks
  using (('member:' || org_id) = any ((select private.knowledge_acl_keys())::text[])
    and not ('deny:' || org_id || ':' || source_kind || ':' || source_id) = any ((select private.knowledge_acl_keys())::text[])
    and (source_kind not in ('memory', 'ocr') or not ('site:' || org_id) = any ((select private.knowledge_acl_keys())::text[])
      or ('acl:' || org_id || ':' || source_kind || ':' || source_id) = any ((select private.knowledge_acl_keys())::text[])));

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
  keys text[];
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
    -- Same rule as private.knowledge_acl_allows, with the caller's keys computed once per search.
    keys := private.knowledge_acl_keys();
    acl := $a$and ('member:' || c.org_id) = any ($7::text[])
      and not ('deny:' || c.org_id || ':' || c.source_kind || ':' || c.source_id) = any ($7::text[])
      and (c.source_kind not in ('memory', 'ocr') or not ('site:' || c.org_id) = any ($7::text[])
        or ('acl:' || c.org_id || ':' || c.source_kind || ':' || c.source_id) = any ($7::text[]))$a$;
  end if;
  return query execute format($q$
    with visible as materialized (
      select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
        lower(normalize(c.content, nfkc)) as folded, %s as distance
      from public.knowledge_chunks c
      where c.org_id = $1 and ($6::text[] is null or c.source_kind = any ($6::text[])) %s
    ), total as materialized (select count(*)::double precision as n from visible),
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
      from (select * from scored order by s desc, id limit $5) s join visible v on v.id = s.id order by s.s desc, v.id
    ), nearest as (
      select 'vector'::text, (row_number() over (order by v.distance, v.id))::integer, 1 - v.distance, v.id, v.source_kind,
        v.source_id, v.module, v.ordinal, v.title, v.href, v.content, v.created_at
      from visible v where v.distance = v.distance order by v.distance, v.id limit $5
    )
    select * from lexical union all select * from nearest $q$, distance, acl)
  using p_org_id, terms, p_embedding_model, p_embedding, lim, p_source_kinds, keys;
end $$;

create or replace function public.kb_index_pending(p_org_id uuid, p_limit integer default 50)
returns table(source_kind text, source_id uuid, source_sha256 text, body text)
language sql stable security definer set search_path = '' as $$
  select 'kb_article'::text, p.id, encode(sha256(convert_to(k.body, 'UTF8')), 'hex'), k.body
  from (select a.id, a.updated_at from public.kb_articles a
    where a.org_id = p_org_id and a.status = 'published'
      and not exists (select 1 from public.knowledge_chunks c
        where c.org_id = a.org_id and c.source_kind = 'kb_article' and c.source_id = a.id)
    order by a.updated_at desc nulls last, a.id) p
  cross join lateral private.knowledge_source('kb_article', p.id) k
  where k.org_id = p_org_id and length(btrim(coalesce(k.body, ''))) > 0
  order by p.updated_at desc nulls last, p.id
  limit least(greatest(coalesce(p_limit, 50), 1), 50)
$$;
