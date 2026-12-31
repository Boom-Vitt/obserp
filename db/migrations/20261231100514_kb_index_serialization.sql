-- Authenticated edits use REPEATABLE READ. A worker can finish after
-- the editor's snapshot and before its article lock. A row lock alone
-- cannot make those new chunks visible to the invalidation trigger.
create table if not exists private.kb_index_fences (
  article_id uuid primary key references public.kb_articles(id) on delete cascade
);
alter table private.kb_index_fences enable row level security;
alter table private.kb_index_fences force row level security;
revoke all on private.kb_index_fences from public, anon, authenticated, service_role, kb_indexer;

create or replace function private.kb_check_index_snapshot()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  -- Upsert even if the snapshot sees no marker. PostgreSQL rejects an
  -- invisible concurrent version with serialization_failure. Only this
  -- specific rollback permits one retry of the same article revision.
  begin
    insert into private.kb_index_fences(article_id) values (old.id)
      on conflict (article_id) do update set article_id = excluded.article_id;
  exception when serialization_failure then
    raise exception 'Knowledge index changed during edit'
      using errcode = '40001', constraint = 'kb_index_snapshot_' || old.version::text;
  end;
  delete from private.kb_index_fences where article_id = old.id;
  if tg_op = 'DELETE' then return old; end if;
  return new;
end;
$$;
revoke all on function private.kb_check_index_snapshot() from public, anon, authenticated, service_role, kb_indexer;
create or replace trigger kb_guard_index_update before update on public.kb_articles for each row
  when (old.status = 'published' and (old.title is distinct from new.title or old.body is distinct from new.body
    or old.category is distinct from new.category or old.status is distinct from new.status))
  execute function private.kb_check_index_snapshot();
create or replace trigger kb_guard_index_delete before delete on public.kb_articles for each row
  when (old.status = 'published') execute function private.kb_check_index_snapshot();

-- Serialize publication changes with background indexing. The existing
-- knowledge_chunk_from_source trigger still validates the candidate digest.
create or replace function public.kb_index_article(p_org_id uuid, p_article_id uuid, p_source_sha256 text, p_chunks jsonb)
returns integer language plpgsql security definer set search_path = '' as $$
declare written integer;
begin
  if p_org_id is null or p_article_id is null or jsonb_typeof(p_chunks) is distinct from 'array' or jsonb_array_length(p_chunks) > 64 then
    raise exception 'Invalid knowledge chunks' using errcode = '22023';
  end if;
  -- The source must stay published and unchanged through the chunk insert.
  -- Lock article before chunks, in the same order as the invalidation trigger.
  perform 1 from public.kb_articles a
    where a.org_id = p_org_id and a.id = p_article_id and a.status = 'published'
    for no key update;
  if not found then
    raise exception 'Knowledge source is not readable' using errcode = '42501';
  end if;
  if jsonb_array_length(p_chunks) = 0 then return 0; end if;
  insert into private.kb_index_fences(article_id) values (p_article_id)
    on conflict (article_id) do update set article_id = excluded.article_id;
  insert into public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end, embedding, embedding_model)
  select p_org_id, 'kb_article', p_article_id, p_source_sha256, (c ->> 'ordinal')::smallint, (c ->> 'span_start')::integer, (c ->> 'span_end')::integer,
    case when jsonb_typeof(c -> 'embedding') = 'array'
      then array(select e.v::real from jsonb_array_elements_text(c -> 'embedding') with ordinality e(v, n) order by e.n) end,
    nullif(c ->> 'embedding_model', '')
  from jsonb_array_elements(p_chunks) c
  on conflict (org_id, source_kind, source_id, ordinal) do nothing;
  get diagnostics written = row_count;
  return written;
end;
$$;
revoke all on function public.kb_index_article(uuid, uuid, text, jsonb) from public, anon, authenticated, service_role;
grant execute on function public.kb_index_article(uuid, uuid, text, jsonb) to kb_indexer;
