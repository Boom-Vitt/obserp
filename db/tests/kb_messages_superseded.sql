-- An edit or rewind in the AI chat stamps kb_messages.superseded_at; the rows stay for the audit.
-- Only the message's owner stamps it, and nobody clears it or changes anything else.
begin;
create extension if not exists pgtap with schema extensions;
select plan(12);

insert into auth.users(id, email, email_confirmed_at) values
  ('c7400000-0000-4000-8000-000000000001', 'synthetic-kbs-owner@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000002', 'synthetic-kbs-colleague@example.invalid', now()),
  ('c7400000-0000-4000-8000-000000000003', 'synthetic-kbs-outsider@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('c7400000-0000-4000-8000-000000000010', 'Synthetic KB supersede', 'synthetic-kb-supersede'),
  ('c7400000-0000-4000-8000-000000000011', 'Synthetic KB supersede other', 'synthetic-kb-supersede-other');
insert into public.memberships(org_id, user_id, role) values
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000001', 'member'),
  ('c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000002', 'owner'),
  ('c7400000-0000-4000-8000-000000000011', 'c7400000-0000-4000-8000-000000000003', 'owner');
insert into public.kb_conversations(id, org_id, user_id, title) values
  ('c7400000-0000-4000-8000-000000000020', 'c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000001', 'ลาพักร้อน');
insert into public.kb_messages(id, org_id, conversation_id, user_id, role, content) values
  ('c7400000-0000-4000-8000-000000000031', 'c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000020', 'c7400000-0000-4000-8000-000000000001', 'user', 'ลาได้กี่วัน'),
  ('c7400000-0000-4000-8000-000000000032', 'c7400000-0000-4000-8000-000000000010', 'c7400000-0000-4000-8000-000000000020', 'c7400000-0000-4000-8000-000000000001', 'assistant', 'สิบวัน [1]');

create function pg_temp.act(p_user text) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', p_user)::text, true);
  select set_config('role', 'authenticated', true);
$$;
-- Runs one statement as a user and returns how many rows it touched.
create function pg_temp.touched(p_user text, p_sql text) returns integer language plpgsql as $$
declare n integer;
begin
  perform pg_temp.act(p_user);
  execute p_sql;
  get diagnostics n = row_count;
  reset role;
  return n;
end $$;

select has_column('public', 'kb_messages', 'superseded_at', 'kb_messages has superseded_at');

-- Another member of the same org, even its owner, and a member of another org touch nothing.
select is(pg_temp.touched('c7400000-0000-4000-8000-000000000002',
  $$update public.kb_messages set superseded_at = now() where conversation_id = 'c7400000-0000-4000-8000-000000000020'$$),
  0, 'a colleague in the same org cannot supersede the thread');
select is(pg_temp.touched('c7400000-0000-4000-8000-000000000003',
  $$update public.kb_messages set superseded_at = now() where conversation_id = 'c7400000-0000-4000-8000-000000000020'$$),
  0, 'a member of another org cannot supersede the thread');
select is((select count(*)::integer from public.kb_messages where conversation_id = 'c7400000-0000-4000-8000-000000000020' and superseded_at is not null),
  0, 'refused attempts leave every message live');

-- The owner supersedes the answer; the row stays.
select is(pg_temp.touched('c7400000-0000-4000-8000-000000000001',
  $$update public.kb_messages set superseded_at = now() where id = 'c7400000-0000-4000-8000-000000000032'$$),
  1, 'the owner supersedes their own answer');
select is((select count(*)::integer from public.kb_messages where conversation_id = 'c7400000-0000-4000-8000-000000000020'),
  2, 'superseded messages are kept');
select is((select content from public.kb_messages where id = 'c7400000-0000-4000-8000-000000000032'),
  'สิบวัน [1]', 'the superseded answer keeps what the assistant said');

-- Nothing else is writable: not the content, not un-superseding, not deleting.
select pg_temp.act('c7400000-0000-4000-8000-000000000001');
select throws_ok($$update public.kb_messages set content = 'x' where id = 'c7400000-0000-4000-8000-000000000031'$$,
  '42501', null, 'the owner cannot rewrite a message');
select throws_ok($$delete from public.kb_messages where id = 'c7400000-0000-4000-8000-000000000032'$$,
  '42501', null, 'the owner cannot delete a message');
reset role;

-- A stamped message is out of the policy's reach: no clearing it, no moving its stamp.
select is(pg_temp.touched('c7400000-0000-4000-8000-000000000001',
  $$update public.kb_messages set superseded_at = null where id = 'c7400000-0000-4000-8000-000000000032'$$),
  0, 'the owner cannot bring a superseded message back');
select is(pg_temp.touched('c7400000-0000-4000-8000-000000000001',
  $$update public.kb_messages set superseded_at = now() + interval '1 day' where id = 'c7400000-0000-4000-8000-000000000032'$$),
  0, 'the owner cannot re-stamp a superseded message');
select ok((select superseded_at = now() from public.kb_messages where id = 'c7400000-0000-4000-8000-000000000032'),
  'the first stamp stands');

select * from finish();
rollback;
