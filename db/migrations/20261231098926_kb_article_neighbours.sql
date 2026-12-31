-- kb/ask read every published article the caller may read (capped at 2,000) for its term weights,
-- graph hops and related links. This returns the counts it needs over all of them and only the
-- articles near the search hits. It runs as the caller, so kb_articles_read decides what is counted
-- and returned, as it did for the old read.
--   n, df:    published articles and, per term, how many contain it in kbFold(title, category, body)
--             (lower() folds ASCII only here, as knowledge_search does; Go folds all of Unicode).
--   tag_df:   per non-HDG tag of a returned article, how many articles carry it.
--   articles: the hits (p_ids); the newest greatest(12, 3 + hits) articles of each hit tag, which is
--             every sharer of a tag on at most 10 articles (the rare-tag hop); the newest 3 + hits of
--             each hit category; and the articles whose HDG-<code> tag is in p_codes or referenced in
--             the body of a returned article.
create function public.kb_article_neighbours(p_org_id uuid, p_ids uuid[], p_terms text[], p_codes text[])
returns jsonb language sql stable security invoker set search_path = '' as $$
  with arts as materialized (
    select a.id, a.category, a.tags, a.updated_at,
      (select coalesce(array_agg(distinct t), '{}') from unnest(p_terms) t where strpos(f.folded, t) > 0) matched
    from public.kb_articles a
    cross join lateral (select replace(lower(normalize(coalesce(a.title, '') || E'\n' || coalesce(a.category, '') || E'\n' || coalesce(a.body, ''), nfkc)),
      U&'\0E4D\0E32', U&'\0E33') folded offset 0) f
    where a.org_id = p_org_id and a.status = 'published' and (select private.is_org_member(p_org_id))
  ),
  tag_pairs as materialized (
    select distinct a.id, a.category, a.updated_at, t from arts a cross join unnest(a.tags) t where t <> ''
  ),
  hit as (select a.id, a.category, a.tags from arts a where a.id = any (p_ids)),
  near as (
    select id from hit
    union
    select id from (select p.id, row_number() over (partition by p.t order by p.updated_at desc, p.id) r
      from tag_pairs p where p.t in (select unnest(hit.tags) from hit)) x
    where r <= greatest(12, 3 + coalesce(cardinality(p_ids), 0))
    union
    select id from (select a.id, row_number() over (partition by a.category order by a.updated_at desc, a.id) r
      from arts a where a.category in (select hit.category from hit)) x
    where r <= 3 + coalesce(cardinality(p_ids), 0)
  ),
  codes as (
    select lower(c) c from unnest(p_codes) c
    union
    select lower(m[1]) from public.kb_articles a
      cross join regexp_matches(a.body collate "C", '\y(?:hdg-)?([a-z]{2,6}[0-9]{0,2}-(?:c[0-9]{1,4}|[0-9]{1,6}))\y', 'gi') m
    where a.id in (select id from near) and a.org_id = p_org_id and a.status = 'published'
  ),
  picked as (
    select id from near
    union
    select p.id from tag_pairs p where octet_length(p.t) > 4 and lower(left(p.t, 4)) = 'hdg-' and lower(substr(p.t, 5)) in (select c from codes)
  )
  select jsonb_build_object(
    'n', (select count(*) from arts),
    'df', (select coalesce(jsonb_object_agg(t, c), '{}') from (select t, count(*) c from arts cross join unnest(arts.matched) t group by t) x),
    'tag_df', (select coalesce(jsonb_object_agg(t, c), '{}') from (select p.t, count(*) c from tag_pairs p
      where not (octet_length(p.t) > 4 and lower(left(p.t, 4)) = 'hdg-') and p.t in (select q.t from tag_pairs q where q.id in (select id from picked))
      group by p.t) x),
    'articles', (select coalesce(jsonb_agg(jsonb_build_object('id', a.id, 'title', a.title, 'category', a.category, 'tags', a.tags,
        'body', a.body, 'updated_at', a.updated_at) order by a.id), '[]')
      from public.kb_articles a where a.id in (select id from picked) and a.org_id = p_org_id and a.status = 'published'));
$$;
revoke all on function public.kb_article_neighbours(uuid, uuid[], text[], text[]) from public, anon, service_role;
grant execute on function public.kb_article_neighbours(uuid, uuid[], text[], text[]) to authenticated;
