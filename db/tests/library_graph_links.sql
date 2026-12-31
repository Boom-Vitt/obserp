-- Item #334 Slice 2: Zero-leakage RLS proof for public.knowledge_graph_links.
-- Proves:
--   1. Public Doc A -> Restricted Doc B edge is invisible to ordinary staff (edge count = 0 AND Doc A degree = 0).
--   2. Authorized admin / audience role sees Public Doc A -> Restricted Doc B edge and accurate degree.
--   3. Cross-org caller sees 0 edges.
--   4. Ordinary staff cannot insert or delete edges; authorized kb:author/admin can connect visible nodes
--      but cannot connect a node they cannot read; medical health records are never visible.
begin;
create extension if not exists pgtap with schema extensions;
select plan(18);

insert into auth.users(id, email, email_confirmed_at) values
  ('c7500000-0000-4000-8000-000000000001', 'synthetic-kgl-admin@example.invalid', now()),
  ('c7500000-0000-4000-8000-000000000002', 'synthetic-kgl-staff@example.invalid', now()),
  ('c7500000-0000-4000-8000-000000000003', 'synthetic-kgl-accountant@example.invalid', now()),
  ('c7500000-0000-4000-8000-000000000004', 'synthetic-kgl-outsider@example.invalid', now()),
  ('c7500000-0000-4000-8000-000000000005', 'synthetic-kgl-author@example.invalid', now());

insert into public.organizations(id, name, slug) values
  ('c7500000-0000-4000-8000-000000000010', 'Synthetic KGL Org A', 'synthetic-kgl-org-a'),
  ('c7500000-0000-4000-8000-000000000011', 'Synthetic KGL Org B', 'synthetic-kgl-org-b');

insert into public.memberships(org_id, user_id, role) values
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000001', 'owner'),
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000002', 'member'),
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000003', 'accountant'),
  ('c7500000-0000-4000-8000-000000000011', 'c7500000-0000-4000-8000-000000000004', 'owner'),
  ('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000005', 'member');

create function pg_temp.act(p_user text) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', p_user)::text, true);
  select set_config('role', 'authenticated', true);
$$;

-- Grant knowledge_author to author user (ordinary member role, so not in accountant audience).
select pg_temp.act('c7500000-0000-4000-8000-000000000001');
select public.set_member_roles('c7500000-0000-4000-8000-000000000010', 'c7500000-0000-4000-8000-000000000005', array['member', 'knowledge_author']);
reset role;

-- Doc A: public published KB article (visible to all Org A members)
-- Doc B: restricted published KB article (accountant-only internal audience)
-- Doc C: public published KB article (visible to all Org A members)
insert into public.kb_articles(id, org_id, title, body, category, status, confidentiality, audience_roles) values
  ('c7500000-0000-4000-8000-000000000101', 'c7500000-0000-4000-8000-000000000010', 'Public Doc A', 'General operating procedure', 'SOP', 'published', 'general', '{}'),
  ('c7500000-0000-4000-8000-000000000102', 'c7500000-0000-4000-8000-000000000010', 'Restricted Doc B', 'Accountant-only closing ledger procedure', 'Finance', 'published', 'internal', '{accountant}'),
  ('c7500000-0000-4000-8000-000000000103', 'c7500000-0000-4000-8000-000000000010', 'Public Doc C', 'General staff onboarding guide', 'HR', 'published', 'general', '{}');

-- Seed Public Doc A -> Restricted Doc B edge as owner (admin).
select pg_temp.act('c7500000-0000-4000-8000-000000000001');
insert into public.knowledge_graph_links(org_id, src_kind, src_id, dst_kind, dst_id, relation)
values ('c7500000-0000-4000-8000-000000000010', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'kb_article', 'c7500000-0000-4000-8000-000000000102', 'references');

select is(
  (select count(*) from public.knowledge_graph_links where org_id = 'c7500000-0000-4000-8000-000000000010'),
  1::bigint,
  'owner sees Public Doc A -> Restricted Doc B edge'
);
reset role;

-- Ordinary staff: Doc A -> Doc B edge MUST be invisible AND Doc A degree MUST be 0.
select pg_temp.act('c7500000-0000-4000-8000-000000000002');
select is(
  (select count(*) from public.knowledge_graph_links where org_id = 'c7500000-0000-4000-8000-000000000010'),
  0::bigint,
  'ordinary staff cannot see Public Doc A -> Restricted Doc B edge'
);
select is(
  (select count(*) from public.knowledge_graph_links
   where (src_id = 'c7500000-0000-4000-8000-000000000101' or dst_id = 'c7500000-0000-4000-8000-000000000101')),
  0::bigint,
  'ordinary staff sees degree 0 on Public Doc A (no hidden-edge leakage)'
);
select throws_ok(
  $$ insert into public.knowledge_graph_links(org_id, src_kind, src_id, dst_kind, dst_id, relation)
     values ('c7500000-0000-4000-8000-000000000010', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'kb_article', 'c7500000-0000-4000-8000-000000000103', 'related') $$,
  '42501', null,
  'ordinary staff cannot insert graph links'
);
reset role;

-- Accountant (in Restricted Doc B audience): sees Doc A -> Doc B edge and degree 1.
select pg_temp.act('c7500000-0000-4000-8000-000000000003');
select is(
  (select count(*) from public.knowledge_graph_links where org_id = 'c7500000-0000-4000-8000-000000000010'),
  1::bigint,
  'authorized accountant role sees Public Doc A -> Restricted Doc B edge'
);
select is(
  (select count(*) from public.knowledge_graph_links
   where (src_id = 'c7500000-0000-4000-8000-000000000101' or dst_id = 'c7500000-0000-4000-8000-000000000101')),
  1::bigint,
  'authorized accountant sees degree 1 on Public Doc A'
);
reset role;

-- Cross-org owner: sees 0 edges in Org A.
select pg_temp.act('c7500000-0000-4000-8000-000000000004');
select is(
  (select count(*) from public.knowledge_graph_links),
  0::bigint,
  'cross-org caller sees 0 edges'
);
reset role;

-- Authorized kb:author can link visible Public Doc A -> Public Doc C,
-- but CANNOT link Public Doc A -> Restricted Doc B (which they cannot read).
select pg_temp.act('c7500000-0000-4000-8000-000000000005');
select lives_ok(
  $$ insert into public.knowledge_graph_links(org_id, src_kind, src_id, dst_kind, dst_id, relation)
     values ('c7500000-0000-4000-8000-000000000010', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'kb_article', 'c7500000-0000-4000-8000-000000000103', 'related') $$,
  'kb:author can connect two visible public articles'
);
select throws_ok(
  $$ insert into public.knowledge_graph_links(org_id, src_kind, src_id, dst_kind, dst_id, relation)
     values ('c7500000-0000-4000-8000-000000000010', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'kb_article', 'c7500000-0000-4000-8000-000000000102', 'applies_to') $$,
  '42501', null,
  'kb:author cannot create a link to a restricted article they cannot read'
);
reset role;

-- Ordinary staff now sees degree = 1 on Doc A (only A->C, never A->B).
select pg_temp.act('c7500000-0000-4000-8000-000000000002');
select is(
  (select count(*) from public.knowledge_graph_links
   where (src_id = 'c7500000-0000-4000-8000-000000000101' or dst_id = 'c7500000-0000-4000-8000-000000000101')),
  1::bigint,
  'ordinary staff sees degree 1 on Doc A when only Doc C edge is visible'
);
reset role;

-- Self-link constraint check and medical/health record exclusion.
select pg_temp.act('c7500000-0000-4000-8000-000000000001');
select throws_ok(
  $$ insert into public.knowledge_graph_links(org_id, src_kind, src_id, dst_kind, dst_id, relation)
     values ('c7500000-0000-4000-8000-000000000010', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'related') $$,
  '23514', null,
  'self-links are rejected by check constraint'
);
select is(
  private.knowledge_source_visible('health_record', 'c7500000-0000-4000-8000-000000000101'),
  false,
  'medical health_record kind is never visible'
);
select lives_ok(
  $$ delete from public.knowledge_graph_links
     where org_id = 'c7500000-0000-4000-8000-000000000010'
       and src_id = 'c7500000-0000-4000-8000-000000000101'
       and dst_id = 'c7500000-0000-4000-8000-000000000103' $$,
  'owner can delete visible graph links'
);
reset role;

-- kb:author MUST NOT be able to delete a live link pointing to a restricted article they cannot read.
select pg_temp.act('c7500000-0000-4000-8000-000000000005');
delete from public.knowledge_graph_links
  where org_id = 'c7500000-0000-4000-8000-000000000010'
    and src_id = 'c7500000-0000-4000-8000-000000000101'
    and dst_id = 'c7500000-0000-4000-8000-000000000102';
reset role;
select is(
  (select count(*) from public.knowledge_graph_links
   where org_id = 'c7500000-0000-4000-8000-000000000010'
     and src_id = 'c7500000-0000-4000-8000-000000000101'
     and dst_id = 'c7500000-0000-4000-8000-000000000102'),
  1::bigint,
  'kb:author cannot delete a live link touching a restricted article they cannot read'
);

-- Orphaned links: create A -> C (dst will be deleted) and C -> A (src will be deleted), then delete Doc C.
select pg_temp.act('c7500000-0000-4000-8000-000000000001');
insert into public.knowledge_graph_links(org_id, src_kind, src_id, dst_kind, dst_id, relation) values
  ('c7500000-0000-4000-8000-000000000010', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'kb_article', 'c7500000-0000-4000-8000-000000000103', 'related'),
  ('c7500000-0000-4000-8000-000000000010', 'kb_article', 'c7500000-0000-4000-8000-000000000103', 'kb_article', 'c7500000-0000-4000-8000-000000000101', 'derived_from');
reset role;
delete from public.kb_articles where id = 'c7500000-0000-4000-8000-000000000103';

-- Ordinary staff cannot see or delete orphaned links.
select pg_temp.act('c7500000-0000-4000-8000-000000000002');
select is(
  (select count(*) from public.knowledge_graph_links where org_id = 'c7500000-0000-4000-8000-000000000010'),
  0::bigint,
  'ordinary staff cannot see orphaned links'
);
delete from public.knowledge_graph_links
  where org_id = 'c7500000-0000-4000-8000-000000000010'
    and (src_id = 'c7500000-0000-4000-8000-000000000103' or dst_id = 'c7500000-0000-4000-8000-000000000103');
reset role;
select is(
  (select count(*) from public.knowledge_graph_links
   where org_id = 'c7500000-0000-4000-8000-000000000010'
     and (src_id = 'c7500000-0000-4000-8000-000000000103' or dst_id = 'c7500000-0000-4000-8000-000000000103')),
  2::bigint,
  'ordinary staff cannot delete orphaned links'
);

-- Authorized kb:author can delete orphaned link whose dst row was deleted.
select pg_temp.act('c7500000-0000-4000-8000-000000000005');
delete from public.knowledge_graph_links
  where org_id = 'c7500000-0000-4000-8000-000000000010'
    and src_id = 'c7500000-0000-4000-8000-000000000101'
    and dst_id = 'c7500000-0000-4000-8000-000000000103';
reset role;
select is(
  (select count(*) from public.knowledge_graph_links
   where org_id = 'c7500000-0000-4000-8000-000000000010'
     and src_id = 'c7500000-0000-4000-8000-000000000101'
     and dst_id = 'c7500000-0000-4000-8000-000000000103'),
  0::bigint,
  'kb:author can delete orphaned link whose dst row was deleted'
);

-- Authorized owner/admin can delete orphaned link whose src row was deleted.
select pg_temp.act('c7500000-0000-4000-8000-000000000001');
delete from public.knowledge_graph_links
  where org_id = 'c7500000-0000-4000-8000-000000000010'
    and src_id = 'c7500000-0000-4000-8000-000000000103'
    and dst_id = 'c7500000-0000-4000-8000-000000000101';
reset role;
select is(
  (select count(*) from public.knowledge_graph_links
   where org_id = 'c7500000-0000-4000-8000-000000000010'
     and src_id = 'c7500000-0000-4000-8000-000000000103'
     and dst_id = 'c7500000-0000-4000-8000-000000000101'),
  0::bigint,
  'owner can delete orphaned link whose src row was deleted'
);

select * from finish();
rollback;
