-- 20261231040000_kb_vector_search.sql rewrote kb_articles_read and knowledge_chunks_read so their helpers
-- run once per statement. This compares, for every caller below and every article of a status x
-- confidentiality x audience x department x reviewer matrix, the rows each new policy returns with the
-- rows the 20261231030000_kb_assistant_rbac.sql rule (its per-row helpers, evaluated without row security)
-- allows. Any difference in either direction fails.
begin;
create extension if not exists pgtap with schema extensions;
select plan(26);

insert into auth.users(id, email, email_confirmed_at) values
  ('c7400000-0000-4000-8000-000000000001', 'synthetic-kbp-owner@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000002', 'synthetic-kbp-admin@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000003', 'synthetic-kbp-employee@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000004', 'synthetic-kbp-accountant@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000005', 'synthetic-kbp-author@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000007', 'synthetic-kbp-approver@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000008', 'synthetic-kbp-auditor@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000009', 'synthetic-kbp-outsider@example.invalid', now()),
  ('c7400000-0000-4000-8000-00000000000a', 'synthetic-kbp-it@example.invalid', now()),
  ('c7400000-0000-4000-8000-00000000000b', 'synthetic-kbp-hr-branch@example.invalid', now()),
  ('c7400000-0000-4000-8000-00000000000c', 'synthetic-kbp-left-branch@example.invalid', now()),
  ('c7400000-0000-4000-8000-00000000000d', 'synthetic-kbp-deactivated@example.invalid', now()),
  ('c7400000-0000-4000-8000-00000000000e', 'synthetic-kbp-two-orgs@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('c7400000-0000-4000-8000-000000000010', 'Synthetic KB parity', 'synthetic-kb-parity'),
  ('c7400000-0000-4000-8000-000000000011', 'Synthetic KB parity other', 'synthetic-kb-parity-other');
insert into public.memberships(org_id, user_id, role) values
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000001', 'owner'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000002', 'admin'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000003', 'member'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000004', 'accountant'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000005', 'member'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000007', 'member'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000008', 'member'),
  ('c7400000-0000-4000-8000-000000000011', 'c7400000-0000-4000-8000-000000000009', 'owner'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-00000000000a', 'member'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-00000000000b', 'member'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-00000000000c', 'member'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-00000000000d', 'accountant'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-00000000000e', 'member'),
  ('c7400000-0000-4000-8000-000000000011', 'c7400000-0000-4000-8000-00000000000e', 'accountant');
update public.memberships set deactivated_at = now()
  where user_id = 'c7400000-0000-4000-8000-00000000000d';
insert into public.org_departments(id, org_id, name) values
  ('c7400000-0000-4000-8000-000000000020', 'c7400000-0000-4000-8000-000000000010', 'HR'),
  ('c7400000-0000-4000-8000-000000000021', 'c7400000-0000-4000-8000-000000000010', 'IT'),
  ('c7400000-0000-4000-8000-000000000022', 'c7400000-0000-4000-8000-000000000011', 'HR other');
insert into public.org_positions(org_id, department_id, title, user_id) values
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000021', 'Support', 'c7400000-0000-4000-8000-00000000000a'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000020', 'HR officer', 'c7400000-0000-4000-8000-00000000000b'),
  ('c7400000-0000-4000-8000-000000000011', 'c7400000-0000-4000-8000-000000000022', 'HR other', 'c7400000-0000-4000-8000-00000000000e');
insert into public.org_branches(org_id, branch_code, name) values
  ('c7400000-0000-4000-8000-000000000010', '00001', 'Head office'),
  ('c7400000-0000-4000-8000-000000000010', '00002', 'Branch two');
insert into public.hr_ssf_employees(id, org_id, member_id, employee_code, full_name, ssf_number, hire_date, home_branch, termination_date, termination_reason) values
  ('c7400000-0000-4000-8000-000000000030', 'c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-00000000000b', 'KBP-1', 'Synthetic HR officer', '1000000000021', '2024-01-01', '00001', null, null),
  ('c7400000-0000-4000-8000-000000000031', 'c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-00000000000c', 'KBP-2', 'Synthetic leaver', '1000000000022', '2024-01-01', '00002', current_date - 1, 'resigned');

create function pg_temp.act(p_user text) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', p_user)::text, true);
  select set_config('role', 'authenticated', true);
$$;
select pg_temp.act('c7400000-0000-4000-8000-000000000001');
select public.set_member_roles('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000005', array['member', 'knowledge_author']);
select public.set_member_roles('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000007', array['member', 'knowledge_approver']);
select public.set_member_roles('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000008', array['member', 'kb_auditor']);
select public.kb_set_author_departments('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000005', array['c7400000-0000-4000-8000-000000000020']);
reset role;

-- Every combination the constraints allow, in both workspaces.
insert into public.kb_articles(org_id, title, body, status, confidentiality, audience_roles, audience_department_ids, audience_branch_codes, department_id, reviewer_id)
select o.org_id, 'Parity ' || st.s || ' ' || c.c || ' ' || au.name || ' ' || coalesce(d.name, '-') || ' ' || coalesce(rv.name, '-'),
  'Parity body ' || st.s || ' ' || c.c || ' ' || au.name, st.s, c.c, au.roles, au.depts, au.branches,
  case when o.org_id = 'c7400000-0000-4000-8000-000000000010' then d.id end, rv.id
from (values ('c7400000-0000-4000-8000-000000000010'::uuid), ('c7400000-0000-4000-8000-000000000011'::uuid)) o(org_id)
cross join (values ('draft'), ('in_review'), ('published'), ('archived')) st(s)
cross join (values ('general'), ('internal'), ('confidential')) c(c)
cross join (values
  ('everyone', '{}'::text[], '{}'::uuid[], '{}'::text[]),
  ('accountant', '{accountant}', '{}', '{}'),
  ('member', '{member}', '{}', '{}'),
  ('hr-dept', '{}', '{c7400000-0000-4000-8000-000000000020}', '{}'),
  ('it-dept', '{}', '{c7400000-0000-4000-8000-000000000021}', '{}'),
  ('other-dept', '{}', '{c7400000-0000-4000-8000-000000000022}', '{}'),
  ('branch-1', '{}', '{}', '{00001}'),
  ('branch-2', '{}', '{}', '{00002}'),
  ('mixed', '{owner}', '{c7400000-0000-4000-8000-000000000021}', '{00002}')) au(name, roles, depts, branches)
cross join (values ('hr', 'c7400000-0000-4000-8000-000000000020'::uuid), ('it', 'c7400000-0000-4000-8000-000000000021'), (null, null)) d(name, id)
cross join (values ('approver', 'c7400000-0000-4000-8000-000000000007'::uuid), (null, null)) rv(name, id)
where c.c = 'general' or au.name <> 'everyone';
select ok((select count(*) from public.kb_articles where title like 'Parity %') > 1000, 'the article matrix is seeded');

-- One chunk per published article, as the indexer writes it.
insert into public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
select a.org_id, 'kb_article', a.id, encode(sha256(convert_to(s.body, 'UTF8')), 'hex'), 0, 0, char_length(s.body)
from public.kb_articles a cross join lateral private.knowledge_source('kb_article', a.id) s
where a.title like 'Parity %' and a.status = 'published';

-- The 20261231030000_kb_assistant_rbac.sql rule with its per-row helpers.
create function pg_temp.old_reads(a public.kb_articles) returns boolean language sql stable as $$
  select (a.status = 'published' and a.org_id = any (private.permission_org_ids(array['kb:read']))
      and case when a.confidentiality = 'confidential'
        then private.kb_in_audience(a.org_id, a.audience_roles, a.audience_department_ids, a.audience_branch_codes)
        else private.kb_audience_allows(a.org_id, a.audience_roles, a.audience_department_ids, a.audience_branch_codes) end)
    or (a.org_id = any (private.permission_org_ids(array['kb:publish', 'kb:admin']))
      and (a.confidentiality <> 'confidential' or a.reviewer_id = auth.uid()
        or private.kb_in_audience(a.org_id, a.audience_roles, a.audience_department_ids, a.audience_branch_codes)))
    or (a.status <> 'published' and a.department_id = any (private.kb_author_department_ids()));
$$;
-- Articles and article chunks the caller gets under row security, as 'articles|chunks' id lists.
create function pg_temp.new_rows(p_user text) returns text language plpgsql as $$
declare v text;
begin
  perform pg_temp.act(p_user);
  select (select coalesce(string_agg(id::text, ',' order by id), '') from public.kb_articles where title like 'Parity %') || '|' ||
    (select coalesce(string_agg(source_id::text, ',' order by source_id), '') from public.knowledge_chunks where source_kind = 'kb_article'
      and title like 'Parity %') into v;
  reset role;
  return v;
end $$;
-- The same lists from the old rules, evaluated for the caller without row security. The old chunk rule
-- was private.is_org_member(org) and private.knowledge_source_visible: a published article the caller reads.
create function pg_temp.old_rows(p_user text) returns text language plpgsql as $$
declare v text;
begin
  perform set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', p_user)::text, true);
  select (select coalesce(string_agg(a.id::text, ',' order by a.id), '') from public.kb_articles a where a.title like 'Parity %' and pg_temp.old_reads(a)) || '|' ||
    (select coalesce(string_agg(c.source_id::text, ',' order by c.source_id), '') from public.knowledge_chunks c
      join public.kb_articles a on a.id = c.source_id
      where c.source_kind = 'kb_article' and a.title like 'Parity %' and private.is_org_member(c.org_id)
        and a.status = 'published' and pg_temp.old_reads(a)) into v;
  return v;
end $$;

select is(pg_temp.new_rows(u.id), pg_temp.old_rows(u.id), 'same articles and chunks: ' || u.name)
from (values
  ('c7400000-0000-4000-8000-000000000001', 'owner'),
  ('c7400000-0000-4000-8000-000000000002', 'admin'),
  ('c7400000-0000-4000-8000-000000000003', 'employee'),
  ('c7400000-0000-4000-8000-000000000004', 'accountant'),
  ('c7400000-0000-4000-8000-000000000005', 'knowledge author in HR'),
  ('c7400000-0000-4000-8000-000000000007', 'knowledge approver and reviewer'),
  ('c7400000-0000-4000-8000-000000000008', 'knowledge auditor'),
  ('c7400000-0000-4000-8000-000000000009', 'owner of another workspace'),
  ('c7400000-0000-4000-8000-00000000000a', 'member in IT'),
  ('c7400000-0000-4000-8000-00000000000b', 'member in HR at branch 00001'),
  ('c7400000-0000-4000-8000-00000000000c', 'leaver of branch 00002'),
  ('c7400000-0000-4000-8000-00000000000d', 'deactivated accountant'),
  ('c7400000-0000-4000-8000-00000000000e', 'member here, accountant elsewhere')) u(id, name);

-- The lists are not trivially equal: each caller class sees a different, non-empty set where it should.
select isnt(split_part(pg_temp.new_rows('c7400000-0000-4000-8000-000000000003'), '|', 1), '', 'the employee reads some articles');
select isnt(pg_temp.new_rows('c7400000-0000-4000-8000-000000000003'), pg_temp.new_rows('c7400000-0000-4000-8000-000000000004'), 'employee and accountant differ');
select isnt(pg_temp.new_rows('c7400000-0000-4000-8000-00000000000a'), pg_temp.new_rows('c7400000-0000-4000-8000-000000000003'), 'department membership changes the set');
select isnt(pg_temp.new_rows('c7400000-0000-4000-8000-00000000000b'), pg_temp.new_rows('c7400000-0000-4000-8000-00000000000c'), 'a leaver loses the branch audience');
select is(pg_temp.new_rows('c7400000-0000-4000-8000-00000000000d'), '|', 'a deactivated member reads nothing');
select isnt(split_part(pg_temp.new_rows('c7400000-0000-4000-8000-000000000005'), '|', 1), split_part(pg_temp.new_rows('c7400000-0000-4000-8000-000000000003'), '|', 1), 'an author also sees drafts of their department');

-- The search function returns only what the caller reads, through both legs.
select pg_temp.act('c7400000-0000-4000-8000-000000000003');
select is((select count(*)::int from public.knowledge_search('c7400000-0000-4000-8000-000000000010', array['parity'], null, null, 50, array['kb_article']) s
  where not exists (select 1 from public.kb_articles a where a.id = s.source_id)), 0, 'knowledge_search returns no article the employee cannot read');
reset role;

-- Members never write KB chunk embeddings, even where an update policy exists for other sources.
select ok(exists (select 1 from pg_catalog.pg_policy where polrelid = 'public.knowledge_chunks'::regclass
  and polname = 'knowledge_chunks_kb_indexer_only' and not polpermissive and polcmd = 'w'), 'KB chunk updates are restricted to the indexer');
select ok(not has_function_privilege('authenticated', 'public.kb_embed_chunks(uuid, text, jsonb)', 'EXECUTE')
  and has_function_privilege('kb_indexer', 'public.kb_embed_chunks(uuid, text, jsonb)', 'EXECUTE')
  and not has_function_privilege('authenticated', 'public.kb_chunks_to_embed(uuid, text, integer)', 'EXECUTE'), 'only kb_indexer backfills KB embeddings');

-- The indexer backfills one chunk's vector and nothing else. pgTAP is called outside the role switch:
-- kb_indexer has no usage on the extensions schema.
create function pg_temp.embed_one() returns integer language plpgsql as $$
declare n integer;
begin
  set local role kb_indexer;
  n := public.kb_embed_chunks('c7400000-0000-4000-8000-000000000010', 'parity-embed',
    (select jsonb_agg(jsonb_build_object('id', c.id, 'embedding', to_jsonb(array_fill(0.125::real, array[16])))) from
      (select c.id from public.kb_chunks_to_embed('c7400000-0000-4000-8000-000000000010', 'parity-embed', 1) c) c));
  reset role;
  return n;
end $$;
select is(pg_temp.embed_one(), 1, 'the indexer writes one embedding');
select is((select count(*)::int from public.knowledge_chunks where embedding_model = 'parity-embed'), 1, 'exactly one chunk has the backfilled vector');
select is((select count(*)::int from public.knowledge_chunks where embedding_model = 'parity-embed' and cardinality(embedding) = 16), 1, 'and it is the 16-dimension vector sent');

select * from finish();
rollback;
