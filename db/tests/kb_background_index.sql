-- 20261231060000_kb_background_index.sql: obserpd's background indexer lists every published article of a
-- workspace as kb_indexer, whatever its audience, and writes their chunks through kb_index_article. A reader
-- must still get chunks only of articles kb_articles_read lets them read; drafts and archived articles are
-- never listed; archiving or editing an article takes its chunks out of search until it is indexed again.
begin;
create extension if not exists pgtap with schema extensions;
select plan(17);

insert into auth.users(id, email, email_confirmed_at) values
  ('c7500000-0000-4000-8000-000000000001', 'synthetic-kbbg-owner@example.invalid', now()),
  ('c7500000-0000-4000-8000-000000000002', 'synthetic-kbbg-employee@example.invalid', now()),
  ('c7500000-0000-4000-8000-000000000003', 'synthetic-kbbg-accountant@example.invalid', now()),
  ('c7500000-0000-4000-8000-000000000004', 'synthetic-kbbg-it@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('c7500000-0000-4000-8000-000000000010', 'Synthetic KB background', 'synthetic-kb-background');
insert into public.memberships(org_id, user_id, role) values
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000001', 'owner'),
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000002', 'member'),
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000003', 'accountant'),
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000004', 'member');
insert into public.org_departments(id, org_id, name) values
  ('c7500000-0000-4000-8000-000000000020', 'c7500000-0000-4000-8000-000000000010', 'IT');
insert into public.org_positions(org_id, department_id, title, user_id) values
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000020', 'Support', 'c7500000-0000-4000-8000-000000000004');
insert into public.kb_articles(org_id, title, body, status, confidentiality, audience_roles, audience_department_ids) values
  ('c7500000-0000-4000-8000-000000000010', 'Bg everyone', 'Bg body for every member', 'published', 'general', '{}', '{}'),
  ('c7500000-0000-4000-8000-000000000010', 'Bg accountant internal', 'Bg body for accountants', 'published', 'internal', '{accountant}', '{}'),
  ('c7500000-0000-4000-8000-000000000010', 'Bg accountant confidential', 'Bg body for accountants only', 'published', 'confidential', '{accountant}', '{}'),
  ('c7500000-0000-4000-8000-000000000010', 'Bg IT internal', 'Bg body for IT', 'published', 'internal', '{}', '{c7500000-0000-4000-8000-000000000020}'),
  ('c7500000-0000-4000-8000-000000000010', 'Bg draft', 'Bg body of a draft', 'draft', 'general', '{}', '{}'),
  ('c7500000-0000-4000-8000-000000000010', 'Bg archived', 'Bg body of an archived article', 'archived', 'general', '{}', '{}');

create function pg_temp.act(p_user text) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', p_user)::text, true);
  select set_config('role', 'authenticated', true);
$$;
-- KB chunk titles the caller reads (titles are copied from the article when it is indexed, so this list
-- does not depend on reading kb_articles).
create function pg_temp.chunk_titles(p_user text) returns text language plpgsql as $$
declare v text;
begin
  perform pg_temp.act(p_user);
  select coalesce(string_agg(distinct title collate "C", ', ' order by title collate "C"), '') into v
    from public.knowledge_chunks where source_kind = 'kb_article' and title like 'Bg %';
  reset role;
  return v;
end $$;
create function pg_temp.pending_titles() returns text language plpgsql as $$
declare v text;
begin
  set local role kb_indexer;
  select coalesce(string_agg(split_part(p.body, E'\n', 1), ', ' order by split_part(p.body, E'\n', 1) collate "C"), '') into v
    from public.kb_index_pending('c7500000-0000-4000-8000-000000000010', 50) p;
  reset role;
  return v;
end $$;
create function pg_temp.org_pending() returns boolean language plpgsql as $$
declare v boolean;
begin
  set local role kb_indexer;
  v := 'c7500000-0000-4000-8000-000000000010'::uuid in (select public.kb_index_pending_orgs());
  reset role;
  return v;
end $$;
-- What obserpd's worker does for one pass: every pending article, one chunk each, as kb_indexer.
create function pg_temp.index_pending() returns integer language plpgsql as $$
declare p record; n integer := 0;
begin
  set local role kb_indexer;
  for p in select * from public.kb_index_pending('c7500000-0000-4000-8000-000000000010', 50) loop
    n := n + public.kb_index_article('c7500000-0000-4000-8000-000000000010', p.source_id, p.source_sha256,
      jsonb_build_array(jsonb_build_object('ordinal', 0, 'span_start', 0, 'span_end', char_length(p.body))));
  end loop;
  reset role;
  return n;
end $$;

-- Only the server's indexer role lists pending articles.
select ok(not has_function_privilege('authenticated', 'public.kb_index_pending(uuid, integer)', 'EXECUTE')
  and not has_function_privilege('authenticated', 'public.kb_index_pending_orgs()', 'EXECUTE')
  and not has_function_privilege('anon', 'public.kb_index_pending(uuid, integer)', 'EXECUTE'), 'members cannot list pending KB articles');
select ok(has_function_privilege('kb_indexer', 'public.kb_index_pending(uuid, integer)', 'EXECUTE')
  and has_function_privilege('kb_indexer', 'public.kb_index_pending_orgs()', 'EXECUTE'), 'kb_indexer lists pending KB articles');

-- The indexer sees every published article, whatever its audience; never a draft or an archived one.
select ok(pg_temp.org_pending(), 'the workspace has pending articles');
select is(pg_temp.pending_titles(), 'Bg IT internal, Bg accountant confidential, Bg accountant internal, Bg everyone',
  'every published article is pending, whatever its audience, and no draft or archived one');
select is(pg_temp.index_pending(), 4, 'the indexer writes one chunk per published article');
select is(pg_temp.pending_titles(), '', 'nothing is pending after a pass');
select ok(not pg_temp.org_pending(), 'the workspace is no longer pending');

-- Readers still get only the chunks of the articles they read.
select is(pg_temp.chunk_titles('c7500000-0000-4000-8000-000000000002'), 'Bg everyone', 'an employee gets only the article for everyone');
select is(pg_temp.chunk_titles('c7500000-0000-4000-8000-000000000003'), 'Bg accountant confidential, Bg accountant internal, Bg everyone',
  'an accountant also gets the accountant articles');
select is(pg_temp.chunk_titles('c7500000-0000-4000-8000-000000000004'), 'Bg IT internal, Bg everyone', 'an IT member also gets the IT article');
select is(pg_temp.chunk_titles('c7500000-0000-4000-8000-000000000001'), 'Bg IT internal, Bg accountant internal, Bg everyone',
  'the owner gets internal articles but not a confidential one outside its audience');
select pg_temp.act('c7500000-0000-4000-8000-000000000002');
select is((select string_agg(distinct s.title, ', ') from public.knowledge_search('c7500000-0000-4000-8000-000000000010',
  array['bg', 'body', 'accountants'], null, null, 50, array['kb_article']) s), 'Bg everyone', 'the employee''s search returns only the article for everyone');
select is((select count(*)::int from public.knowledge_index_candidates('c7500000-0000-4000-8000-000000000010', 50, array['kb_article'])), 0,
  'the employee has nothing left to index either');
reset role;

-- Archiving takes the article out of search and out of the queue; an edit puts it back in the queue.
update public.kb_articles set status = 'archived' where title = 'Bg accountant internal';
select is(pg_temp.chunk_titles('c7500000-0000-4000-8000-000000000003'), 'Bg accountant confidential, Bg everyone', 'an archived article''s chunks leave search');
select is((select count(*)::int from public.knowledge_chunks where source_kind = 'kb_article' and title = 'Bg accountant internal'), 0, 'its chunks are removed');
update public.kb_articles set body = 'Bg body for every member, revised' where title = 'Bg everyone';
select is(pg_temp.pending_titles(), 'Bg everyone', 'an edited published article is pending again, an archived one is not');
select is(pg_temp.index_pending(), 1, 'the next pass indexes the revision');

select * from finish();
rollback;
