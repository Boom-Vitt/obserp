-- Page past skipped KB chunks. Keep the 20261231040000 selector's role,
-- published article join, workspace/model filters, order and per-page cap.
begin;

create function public.kb_chunks_to_embed(p_org_id uuid, p_model text, p_limit integer, p_offset integer)
returns table(id uuid, source_id uuid, ordinal smallint, content text)
language sql stable security definer set search_path = '' as $$
  select c.id, c.source_id, c.ordinal, c.content
  from public.knowledge_chunks c join public.kb_articles a on a.org_id = c.org_id and a.id = c.source_id and a.status = 'published'
  where c.org_id = p_org_id and c.source_kind = 'kb_article' and c.embedding_model is distinct from p_model
  order by c.created_at desc, c.id
  limit least(greatest(coalesce(p_limit, 16), 1), 64)
  offset greatest(p_offset, 0);
$$;
revoke all on function public.kb_chunks_to_embed(uuid, text, integer, integer) from public, anon, authenticated, service_role;
grant execute on function public.kb_chunks_to_embed(uuid, text, integer, integer) to kb_indexer;

-- Existing callers still request the first page.
create or replace function public.kb_chunks_to_embed(p_org_id uuid, p_model text, p_limit integer default 16)
returns table(id uuid, source_id uuid, ordinal smallint, content text)
language sql stable security definer set search_path = '' as $$
  select * from public.kb_chunks_to_embed(p_org_id, p_model, p_limit, 0);
$$;

commit;
