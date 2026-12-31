-- #653: local RAG and Graph RAG index for the AI agents.
--
-- knowledge_chunks holds searchable excerpts of notes, general personal memories, OCR output and
-- ERP documents (invoices, quotations, purchase orders). Nothing a client sends becomes chunk text:
-- a writer supplies only the source reference, the source text hash, a span and an optional
-- embedding. The insert trigger runs as the caller, reads the source through the caller's own row
-- security, and copies the span from the canonical source text. Reads re-check the source record
-- under the caller's row security and the source module, so a chunk is visible only while its
-- record is. Changing or deleting the source text deletes its chunks; the next search re-indexes.
--
-- Embeddings are stored as real[] so the table works on every PostgreSQL build. When the pgvector
-- extension is installed, knowledge_search adds a cosine-similarity leg; without it, retrieval
-- uses full text and graph expansion only.

do $$ begin
  if not exists (select 1 from pg_catalog.pg_extension where extname = 'vector')
      and exists (select 1 from pg_catalog.pg_available_extensions where name = 'vector') then
    create schema if not exists extensions;
    create extension vector with schema extensions;
  end if;
exception when others then
  raise notice 'pgvector is unavailable (%); knowledge retrieval uses full text and graph expansion', sqlerrm;
end $$;

create table public.knowledge_chunks (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  source_kind text not null check (source_kind in ('note', 'memory', 'ocr', 'invoice', 'quote', 'purchase_order')),
  source_id uuid not null,
  source_sha256 text not null check (source_sha256 ~ '^[0-9a-f]{64}$'),
  ordinal smallint not null check (ordinal between 0 and 63),
  span_start integer not null check (span_start >= 0),
  span_end integer not null check (span_end > span_start and span_end - span_start <= 2000),
  module text not null default '',
  title text not null default '',
  href text not null default '',
  content text not null default '',
  embedding real[],
  embedding_model text check (embedding_model ~ '^[A-Za-z0-9][A-Za-z0-9:._/-]{0,119}$'),
  created_at timestamptz not null default now(),
  unique (org_id, source_kind, source_id, ordinal),
  check ((embedding is null) = (embedding_model is null)),
  check (embedding is null or (array_ndims(embedding) = 1 and cardinality(embedding) between 16 and 4096))
);
create index knowledge_chunks_source_idx on public.knowledge_chunks(source_kind, source_id);

-- Canonical source text, read as the caller: an unreadable source returns no row. Only general
-- personal memories are indexed; studio agent memories stay with their agent.
create function private.knowledge_source(p_kind text, p_id uuid)
returns table(org_id uuid, module text, title text, href text, body text)
language sql stable security invoker set search_path = '' as $$
  select n.org_id, 'notes', n.title, '/notes/' || n.id, concat_ws(E'\n\n', n.title, nullif(btrim(n.body), ''))
    from public.knowledge_notes n where p_kind = 'note' and n.id = p_id
  union all
  select m.org_id, 'assistant', m.kind, '/assistant/knowledge?memory=' || m.id, m.content
    from public.agent_memories m where p_kind = 'memory' and m.id = p_id and m.agent_id is null
  union all
  select o.org_id, private.module_for_table('ocr_documents', to_jsonb(o)),
    'OCR ' || o.record_type::text || ' p.' || o.page,
    case o.record_type::text when 'expense_claim' then '/expenses/' when 'purchase_order' then '/purchases/' else '/documents/' end || o.record_id,
    concat_ws(E'\n', 'OCR / ผลสแกนเอกสาร',
      (select string_agg(f.key || ': ' || f.value, E'\n' order by f.key) from jsonb_each_text(d.fields) f
        where f.key <> 'lineItems' and f.key !~* '(tax|national|citizen|passport|bank|account|card)' and length(btrim(f.value)) > 0),
      (select string_agg('- ' || (li.value ->> 'description'), E'\n' order by li.n)
         from jsonb_array_elements(case when jsonb_typeof(d.fields -> 'lineItems') = 'array' then d.fields -> 'lineItems' else '[]'::jsonb end) with ordinality li(value, n)
        where length(btrim(coalesce(li.value ->> 'description', ''))) > 0))
    from public.ocr_documents o
    cross join lateral (select case when jsonb_typeof(o.confirmed_fields) = 'object' and o.confirmed_fields <> '{}'::jsonb then o.confirmed_fields else o.original_fields end as fields) d
    where p_kind = 'ocr' and o.id = p_id and jsonb_typeof(d.fields) = 'object'
  union all
  select i.org_id, 'finance', i.number, '/finance/invoices/' || i.id,
    concat_ws(E'\n', 'Invoice / ใบแจ้งหนี้ ' || i.number, nullif(btrim(i.notes), ''), nullif(btrim(i.debit_note_reason), ''),
      (select string_agg('- ' || it.description, E'\n' order by it.position, it.id) from public.invoice_items it
        where it.invoice_id = i.id and length(btrim(it.description)) > 0))
    from public.invoices i where p_kind = 'invoice' and i.id = p_id
  union all
  select q.org_id, 'quotes', q.number, '/quotes/' || q.id,
    concat_ws(E'\n', 'Quotation / ใบเสนอราคา ' || q.number, nullif(btrim(q.notes), ''),
      (select string_agg('- ' || it.description, E'\n' order by it.position, it.id) from public.quote_items it
        where it.quote_id = q.id and length(btrim(it.description)) > 0))
    from public.quotes q where p_kind = 'quote' and q.id = p_id
  union all
  select p.org_id, 'purchases', p.number, '/purchases/' || p.id,
    concat_ws(E'\n', 'Purchase order / ใบสั่งซื้อ ' || p.number, nullif(btrim(p.notes), ''),
      (select string_agg('- ' || it.description, E'\n' order by it.position, it.id) from public.purchase_order_items it
        where it.purchase_order_id = p.id and length(btrim(coalesce(it.description, ''))) > 0))
    from public.purchase_orders p where p_kind = 'purchase_order' and p.id = p_id;
$$;
revoke all on function private.knowledge_source(text, uuid) from public, anon, service_role;
grant execute on function private.knowledge_source(text, uuid) to authenticated;

-- The read check: the caller can still read the source record (its own row security and module).
create function private.knowledge_source_visible(p_kind text, p_id uuid)
returns boolean language sql stable security invoker set search_path = '' as $$
  select case p_kind
    when 'note' then exists (select 1 from public.knowledge_notes n where n.id = p_id)
    when 'memory' then exists (select 1 from public.agent_memories m where m.id = p_id and m.agent_id is null)
    when 'ocr' then exists (select 1 from public.ocr_documents o where o.id = p_id)
    when 'invoice' then exists (select 1 from public.invoices i where i.id = p_id)
    when 'quote' then exists (select 1 from public.quotes q where q.id = p_id)
    when 'purchase_order' then exists (select 1 from public.purchase_orders p where p.id = p_id)
    else false end;
$$;
revoke all on function private.knowledge_source_visible(text, uuid) from public, anon, service_role;
grant execute on function private.knowledge_source_visible(text, uuid) to authenticated;

alter table public.knowledge_chunks enable row level security;
alter table public.knowledge_chunks force row level security;
revoke all on public.knowledge_chunks from public, anon, authenticated, service_role;
grant select on public.knowledge_chunks to authenticated;
grant insert (org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end, embedding, embedding_model)
  on public.knowledge_chunks to authenticated;
create policy knowledge_chunks_read on public.knowledge_chunks for select to authenticated
  using (private.is_org_member(org_id) and private.has_module_action(org_id, module, 'access') and private.knowledge_source_visible(source_kind, source_id));
create policy knowledge_chunks_insert on public.knowledge_chunks for insert to authenticated
  with check (private.is_org_member(org_id) and private.has_module_action(org_id, module, 'access') and private.knowledge_source_visible(source_kind, source_id));
create policy guardrail_session on public.knowledge_chunks as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.knowledge_chunks as restrictive for select to authenticated using (private.has_any_module(org_id, '{assistant}'::text[]));
create policy guardrail_module_insert on public.knowledge_chunks as restrictive for insert to authenticated with check (private.has_any_module(org_id, '{assistant}'::text[]));
create policy guardrail_module_update on public.knowledge_chunks as restrictive for update to authenticated
  using (private.has_any_module(org_id, '{assistant}'::text[])) with check (private.has_any_module(org_id, '{assistant}'::text[]));
create policy guardrail_module_delete on public.knowledge_chunks as restrictive for delete to authenticated using (private.has_any_module(org_id, '{assistant}'::text[]));
create policy module_view on public.knowledge_chunks as restrictive for select to authenticated
  using (private.has_module_action(org_id, 'assistant', 'access'));
create policy workspace_sso_session on public.knowledge_chunks as restrictive for all to authenticated
  using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id));
create trigger guard_module_action before insert or update or delete on public.knowledge_chunks
  for each row execute function private.guard_module_action();
insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'knowledge_chunks', 'module', '{assistant}', '{assistant}', 'Search index excerpts; each read also re-checks the source record and its module');

-- Chunk text, title, module and link come from the source as the caller reads it, never from the client.
create function private.knowledge_chunk_from_source()
returns trigger language plpgsql security invoker set search_path = '' as $$
declare src record;
begin
  select s.org_id, s.module, s.title, s.href, s.body into src from private.knowledge_source(new.source_kind, new.source_id) s;
  if src.org_id is null or src.org_id is distinct from new.org_id then
    raise exception 'Knowledge source is not readable' using errcode = '42501';
  end if;
  if encode(sha256(convert_to(src.body, 'UTF8')), 'hex') <> new.source_sha256 then
    raise exception 'Knowledge source changed; re-read it before indexing' using errcode = '40001';
  end if;
  if new.span_end > char_length(src.body) then
    raise exception 'Chunk span is outside the source text' using errcode = '22023';
  end if;
  new.module := src.module;
  new.title := left(coalesce(src.title, ''), 200);
  new.href := src.href;
  new.content := substr(src.body, new.span_start + 1, new.span_end - new.span_start);
  new.created_at := now();
  if btrim(new.content) = '' then
    raise exception 'Chunk span has no text' using errcode = '22023';
  end if;
  return new;
end $$;
revoke all on function private.knowledge_chunk_from_source() from public, anon, authenticated, service_role;
create trigger knowledge_chunk_source before insert on public.knowledge_chunks
  for each row execute function private.knowledge_chunk_from_source();

-- Changing or removing source text drops its chunks, so an excerpt never outlives its text.
-- tg_argv: source kind, then the column holding the source id (the row id, or an item's parent).
create function private.knowledge_drop_source_chunks()
returns trigger language plpgsql security definer set search_path = '' as $$
declare ids uuid[];
begin
  ids := array_remove(array[
    case when tg_op <> 'INSERT' then (to_jsonb(old) ->> tg_argv[1])::uuid end,
    case when tg_op <> 'DELETE' then (to_jsonb(new) ->> tg_argv[1])::uuid end], null);
  delete from public.knowledge_chunks c where c.source_kind = tg_argv[0] and c.source_id = any(ids);
  return null;
end $$;
revoke all on function private.knowledge_drop_source_chunks() from public, anon, authenticated, service_role;

create trigger knowledge_chunks_stale after update on public.knowledge_notes for each row
  when (old.title is distinct from new.title or old.body is distinct from new.body)
  execute function private.knowledge_drop_source_chunks('note', 'id');
create trigger knowledge_chunks_removed after delete on public.knowledge_notes for each row
  execute function private.knowledge_drop_source_chunks('note', 'id');
create trigger knowledge_chunks_stale after update on public.agent_memories for each row
  when (old.content is distinct from new.content or old.kind is distinct from new.kind or old.agent_id is distinct from new.agent_id)
  execute function private.knowledge_drop_source_chunks('memory', 'id');
create trigger knowledge_chunks_removed after delete on public.agent_memories for each row
  execute function private.knowledge_drop_source_chunks('memory', 'id');
create trigger knowledge_chunks_stale after update on public.ocr_documents for each row
  when (old.original_fields is distinct from new.original_fields or old.confirmed_fields is distinct from new.confirmed_fields
    or old.record_id is distinct from new.record_id or old.record_type is distinct from new.record_type)
  execute function private.knowledge_drop_source_chunks('ocr', 'id');
create trigger knowledge_chunks_removed after delete on public.ocr_documents for each row
  execute function private.knowledge_drop_source_chunks('ocr', 'id');
create trigger knowledge_chunks_stale after update on public.invoices for each row
  when (old.number is distinct from new.number or old.notes is distinct from new.notes or old.debit_note_reason is distinct from new.debit_note_reason)
  execute function private.knowledge_drop_source_chunks('invoice', 'id');
create trigger knowledge_chunks_removed after delete on public.invoices for each row
  execute function private.knowledge_drop_source_chunks('invoice', 'id');
create trigger knowledge_chunks_stale after update on public.quotes for each row
  when (old.number is distinct from new.number or old.notes is distinct from new.notes)
  execute function private.knowledge_drop_source_chunks('quote', 'id');
create trigger knowledge_chunks_removed after delete on public.quotes for each row
  execute function private.knowledge_drop_source_chunks('quote', 'id');
create trigger knowledge_chunks_stale after update on public.purchase_orders for each row
  when (old.number is distinct from new.number or old.notes is distinct from new.notes)
  execute function private.knowledge_drop_source_chunks('purchase_order', 'id');
create trigger knowledge_chunks_removed after delete on public.purchase_orders for each row
  execute function private.knowledge_drop_source_chunks('purchase_order', 'id');
create trigger knowledge_chunks_stale after update on public.invoice_items for each row
  when (old.description is distinct from new.description or old.position is distinct from new.position or old.invoice_id is distinct from new.invoice_id)
  execute function private.knowledge_drop_source_chunks('invoice', 'invoice_id');
create trigger knowledge_chunks_changed after insert or delete on public.invoice_items for each row
  execute function private.knowledge_drop_source_chunks('invoice', 'invoice_id');
create trigger knowledge_chunks_stale after update on public.quote_items for each row
  when (old.description is distinct from new.description or old.position is distinct from new.position or old.quote_id is distinct from new.quote_id)
  execute function private.knowledge_drop_source_chunks('quote', 'quote_id');
create trigger knowledge_chunks_changed after insert or delete on public.quote_items for each row
  execute function private.knowledge_drop_source_chunks('quote', 'quote_id');
create trigger knowledge_chunks_stale after update on public.purchase_order_items for each row
  when (old.description is distinct from new.description or old.position is distinct from new.position or old.purchase_order_id is distinct from new.purchase_order_id)
  execute function private.knowledge_drop_source_chunks('purchase_order', 'purchase_order_id');
create trigger knowledge_chunks_changed after insert or delete on public.purchase_order_items for each row
  execute function private.knowledge_drop_source_chunks('purchase_order', 'purchase_order_id');

-- Sources the caller can read that have no chunks yet, newest first, with their canonical text.
create function public.knowledge_index_candidates(p_org_id uuid, p_limit integer default 20)
returns table(source_kind text, source_id uuid, source_sha256 text, body text)
language sql stable security invoker set search_path = '' as $$
  with sources as (
    select 'note'::text as kind, n.id, n.updated_at as changed_at from public.knowledge_notes n where n.org_id = p_org_id
    union all select 'memory', m.id, m.updated_at from public.agent_memories m
      where m.org_id = p_org_id and m.agent_id is null and m.user_id = (select auth.uid())
    union all select 'ocr', o.id, o.created_at from public.ocr_documents o where o.org_id = p_org_id
    union all select 'invoice', i.id, i.updated_at from public.invoices i where i.org_id = p_org_id
    union all select 'quote', q.id, q.updated_at from public.quotes q where q.org_id = p_org_id
    union all select 'purchase_order', p.id, p.updated_at from public.purchase_orders p where p.org_id = p_org_id
  ), pending as (
    select s.kind, s.id, s.changed_at from sources s
    where private.is_org_member(p_org_id)
      and not exists (select 1 from public.knowledge_chunks c where c.org_id = p_org_id and c.source_kind = s.kind and c.source_id = s.id)
    order by s.changed_at desc nulls last, s.id
    limit least(greatest(coalesce(p_limit, 20), 1), 50)
  )
  select p.kind, p.id, encode(sha256(convert_to(k.body, 'UTF8')), 'hex'), k.body
  from pending p cross join lateral private.knowledge_source(p.kind, p.id) k
  where k.org_id = p_org_id and length(btrim(coalesce(k.body, ''))) > 0
  order by p.changed_at desc nulls last, p.id;
$$;
revoke all on function public.knowledge_index_candidates(uuid, integer) from public, anon, service_role;
grant execute on function public.knowledge_index_candidates(uuid, integer) to authenticated;

-- Hybrid retrieval candidates under the caller's row security. The lexical leg scores substring
-- matches of the caller's query terms (Thai words come from the application's ICU word segmenter,
-- so Thai text needs no spaces) with BM25-style term weights over the visible chunks. The vector
-- leg runs only when pgvector is installed. The application fuses the legs and expands the graph.
create function public.knowledge_search(p_org_id uuid, p_terms text[], p_embedding real[] default null, p_embedding_model text default null, p_limit integer default 24)
returns table(leg text, rank integer, score double precision, chunk_id uuid, source_kind text, source_id uuid, module text,
  ordinal smallint, title text, href text, content text, created_at timestamptz)
language plpgsql stable security invoker set search_path = '' as $$
#variable_conflict use_column
declare
  lim integer := least(greatest(coalesce(p_limit, 24), 1), 50);
  terms text[];
  vector_schema text;
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then return; end if;
  -- Terms are folded like the content (NFKC, lower case), so callers need not pre-normalise.
  select coalesce(array_agg(distinct lower(normalize(t.term, nfkc))), '{}') into terms
    from unnest(coalesce(p_terms, '{}'::text[])) with ordinality t(term, n) where t.n <= 24 and char_length(t.term) between 1 and 64;
  if cardinality(terms) > 0 then
    return query
    with visible as (
      select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
        lower(normalize(c.content, nfkc)) as folded
      from public.knowledge_chunks c where c.org_id = p_org_id
    ), total as (select count(*)::double precision as n from visible),
    hits as (
      select v.id, t.term,
        ((char_length(v.folded) - char_length(replace(v.folded, t.term, ''))) / char_length(t.term))::double precision as tf
      from visible v cross join unnest(terms) t(term) where strpos(v.folded, t.term) > 0
    ), df as (select h.term, count(*)::double precision as n from hits h group by h.term),
    scored as (
      select h.id, sum(ln(1 + (total.n - df.n + 0.5) / (df.n + 0.5)) * least(h.tf, 10) * 2.2 / (least(h.tf, 10) + 1.2)) as s
      from hits h join df on df.term = h.term cross join total group by h.id
    )
    select 'lexical'::text, (row_number() over (order by s.s desc, v.id))::integer, s.s, v.id, v.source_kind, v.source_id, v.module,
      v.ordinal, v.title, v.href, v.content, v.created_at
    from scored s join visible v on v.id = s.id
    order by s.s desc, v.id limit lim;
  end if;
  if p_embedding is not null and p_embedding_model is not null and cardinality(p_embedding) between 16 and 4096 then
    select n.nspname into vector_schema from pg_catalog.pg_extension e join pg_catalog.pg_namespace n on n.oid = e.extnamespace where e.extname = 'vector';
    if vector_schema is not null then
      return query execute format($q$
        select 'vector'::text, (row_number() over (order by d.distance, d.id))::integer, 1 - d.distance, d.id, d.source_kind, d.source_id, d.module,
          d.ordinal, d.title, d.href, d.content, d.created_at
        from (
          select c.id, c.source_kind, c.source_id, c.module, c.ordinal, c.title, c.href, c.content, c.created_at,
            (c.embedding::%1$I.vector operator(%1$I.<=>) $1::%1$I.vector)::double precision as distance
          from public.knowledge_chunks c
          where c.org_id = $2 and c.embedding_model = $3 and cardinality(c.embedding) = cardinality($1)
        ) d
        where d.distance = d.distance
        order by d.distance, d.id limit $4 $q$, vector_schema)
      using p_embedding, p_org_id, p_embedding_model, lim;
    end if;
  end if;
end $$;
revoke all on function public.knowledge_search(uuid, text[], real[], text, integer) from public, anon, service_role;
grant execute on function public.knowledge_search(uuid, text[], real[], text, integer) to authenticated;

-- Whether this database can run the vector leg; retrieval reports it, nothing depends on it.
create function public.knowledge_vector_available()
returns boolean language sql stable security invoker set search_path = '' as $$
  select exists (select 1 from pg_catalog.pg_extension where extname = 'vector');
$$;
revoke all on function public.knowledge_vector_available() from public, anon, service_role;
grant execute on function public.knowledge_vector_available() to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('knowledge_chunks', 'id', 'internal', 'metadata', false),
  ('knowledge_chunks', 'org_id', 'internal', 'metadata', false),
  ('knowledge_chunks', 'source_kind', 'internal', 'metadata', false),
  ('knowledge_chunks', 'source_id', 'internal', 'metadata', false),
  ('knowledge_chunks', 'source_sha256', 'internal', 'metadata', false),
  ('knowledge_chunks', 'ordinal', 'internal', 'metadata', false),
  ('knowledge_chunks', 'span_start', 'internal', 'metadata', false),
  ('knowledge_chunks', 'span_end', 'internal', 'metadata', false),
  ('knowledge_chunks', 'module', 'internal', 'metadata', false),
  ('knowledge_chunks', 'title', 'personal', 'unverified', true),
  ('knowledge_chunks', 'href', 'internal', 'metadata', false),
  ('knowledge_chunks', 'content', 'personal', 'unverified', true),
  ('knowledge_chunks', 'embedding', 'personal', 'unverified', true),
  ('knowledge_chunks', 'embedding_model', 'internal', 'metadata', false),
  ('knowledge_chunks', 'created_at', 'internal', 'metadata', false)
on conflict do nothing;
