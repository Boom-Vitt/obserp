-- Item 72: obserpd indexes published KB articles in the background, as kb_indexer, instead of on a
-- reader's ask. The indexer sees every published article of the workspace, whatever its audience:
-- chunks are written only through kb_index_article, and a reader still gets only chunks of articles
-- kb_articles_read lets them read (knowledge_chunks_read, 20261231040000_kb_vector_search.sql).
-- supabase/tests/kb_background_index.sql holds both.

-- Workspaces with a published article that has no chunks yet.
create function public.kb_index_pending_orgs()
returns setof uuid language sql stable security definer set search_path = '' as $$
  select distinct a.org_id from public.kb_articles a
  where a.status = 'published'
    and not exists (select 1 from public.knowledge_chunks c
      where c.org_id = a.org_id and c.source_kind = 'kb_article' and c.source_id = a.id);
$$;
revoke all on function public.kb_index_pending_orgs() from public, anon, authenticated, service_role;
grant execute on function public.kb_index_pending_orgs() to kb_indexer;

-- Up to 50 such articles of one workspace, newest first, with the text kb_index_article checks
-- (private.knowledge_source, the same as knowledge_index_candidates).
create function public.kb_index_pending(p_org_id uuid, p_limit integer default 50)
returns table(source_kind text, source_id uuid, source_sha256 text, body text)
language sql stable security definer set search_path = '' as $$
  select 'kb_article'::text, a.id, encode(sha256(convert_to(k.body, 'UTF8')), 'hex'), k.body
  from public.kb_articles a
  cross join lateral private.knowledge_source('kb_article', a.id) k
  where a.org_id = p_org_id and a.status = 'published' and k.org_id = p_org_id
    and length(btrim(coalesce(k.body, ''))) > 0
    and not exists (select 1 from public.knowledge_chunks c
      where c.org_id = a.org_id and c.source_kind = 'kb_article' and c.source_id = a.id)
  order by a.updated_at desc nulls last, a.id
  limit least(greatest(coalesce(p_limit, 50), 1), 50);
$$;
revoke all on function public.kb_index_pending(uuid, integer) from public, anon, authenticated, service_role;
grant execute on function public.kb_index_pending(uuid, integer) to kb_indexer;
