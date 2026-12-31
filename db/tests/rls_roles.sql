-- An administrator runs this only in an isolated database with all migrations.
-- Fake accounts only. Each base role, an outsider and an anonymous caller read and
-- write the same workspace rows, so a policy that forgets the role or the
-- workspace fails here (#352).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id) values
  ('f3520000-0000-4000-8000-000000000001'), ('f3520000-0000-4000-8000-000000000002'),
  ('f3520000-0000-4000-8000-000000000003'), ('f3520000-0000-4000-8000-000000000004'),
  ('f3520000-0000-4000-8000-000000000005');
insert into public.organizations(id, name, slug) values
  ('f3520000-0000-4000-8000-000000000010', 'Synthetic RLS A', 'synthetic-rls-a'),
  ('f3520000-0000-4000-8000-000000000020', 'Synthetic RLS B', 'synthetic-rls-b');
insert into public.memberships(org_id, user_id, role) values
  ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000001', 'owner'),
  ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000002', 'admin'),
  ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000003', 'accountant'),
  ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000004', 'member'),
  ('f3520000-0000-4000-8000-000000000020', 'f3520000-0000-4000-8000-000000000005', 'owner');
-- Customer records belong to the sales job role, not the base member role (item 184).
insert into public.user_roles(org_id, user_id, role_key) values
  ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000004', 'sales');

-- One row per access tier in workspace A: every member, finance roles, owner and admin, server only.
insert into public.clients(id, org_id, name) values
  ('f3520000-0000-4000-8000-000000000100', 'f3520000-0000-4000-8000-000000000010', 'Synthetic Client A'),
  ('f3520000-0000-4000-8000-000000000101', 'f3520000-0000-4000-8000-000000000010', 'Synthetic Client To Delete');
insert into public.audit_log(org_id, entity, action, summary) values
  ('f3520000-0000-4000-8000-000000000010', 'guardrail', 'fixture', 'Synthetic audit row');
insert into public.member_cost_rates(org_id, user_id) values
  ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000004');
insert into public.payment_command_results(org_id, key, request) values
  ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000200', '{}');

create function pg_temp.sees() returns text language sql as $$
  select format('clients=%s audit=%s rates=%s commands=%s',
    (select count(*) from public.clients where org_id = 'f3520000-0000-4000-8000-000000000010'),
    (select count(*) from public.audit_log where org_id = 'f3520000-0000-4000-8000-000000000010'),
    (select count(*) from public.member_cost_rates where org_id = 'f3520000-0000-4000-8000-000000000010'),
    (select count(*) from public.payment_command_results));
$$;
create function pg_temp.deletes_client() returns int language sql as $$
  with gone as (delete from public.clients where id = 'f3520000-0000-4000-8000-000000000101' returning 1)
  select count(*)::int from gone;
$$;
create function pg_temp.renames_clients() returns int language sql as $$
  with moved as (update public.clients set name = 'Synthetic Takeover' where org_id = 'f3520000-0000-4000-8000-000000000010' returning 1)
  select count(*)::int from moved;
$$;
create function pg_temp.as_user(p_user text) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object(
    'role', 'authenticated', 'aal', 'aal1', 'sub', 'f3520000-0000-4000-8000-00000000000' || p_user)::text, true);
$$;
grant execute on function pg_temp.sees(), pg_temp.deletes_client(), pg_temp.renames_clients() to authenticated, anon;

select pg_temp.as_user('4');
set local role authenticated;
select is(pg_temp.sees(), 'clients=2 audit=0 rates=0 commands=0', 'staff read shared records, not the audit log, cost rates or server-only rows');
select is(pg_temp.deletes_client(), 0, 'staff cannot delete a client');
select throws_ok(
  $$insert into public.invoices(org_id, client_id, number) values ('f3520000-0000-4000-8000-000000000010', 'f3520000-0000-4000-8000-000000000100', 'SYN-RLS-1')$$,
  '42501', null, 'staff cannot create an invoice');
select lives_ok(
  $$insert into public.clients(org_id, name) values ('f3520000-0000-4000-8000-000000000010', 'Synthetic Client From Staff')$$,
  'staff can create a client in their own workspace');
reset role;

select pg_temp.as_user('3');
set local role authenticated;
select is(pg_temp.sees(), 'clients=3 audit=1 rates=0 commands=0', 'an accountant also reads the audit log, not cost rates or server-only rows');
select is(pg_temp.deletes_client(), 0, 'an accountant cannot delete a client');
reset role;

select pg_temp.as_user('2');
set local role authenticated;
select is(pg_temp.sees(), 'clients=3 audit=1 rates=1 commands=0', 'an admin reads every tier except server-only rows');
reset role;

select pg_temp.as_user('1');
set local role authenticated;
select is(pg_temp.sees(), 'clients=3 audit=1 rates=1 commands=0', 'an owner reads every tier except server-only rows');
select is(pg_temp.deletes_client(), 1, 'an owner can delete a client');
reset role;

select pg_temp.as_user('5');
set local role authenticated;
select is(pg_temp.sees(), 'clients=0 audit=0 rates=0 commands=0', 'an owner of another workspace reads nothing here');
select throws_ok(
  $$insert into public.clients(org_id, name) values ('f3520000-0000-4000-8000-000000000010', 'Synthetic Cross Workspace')$$,
  '42501', null, 'an owner of another workspace cannot write here');
select is(pg_temp.renames_clients(), 0, 'an owner of another workspace cannot change rows here');
reset role;

select set_config('request.jwt.claims', '{"role":"anon"}', true);
set local role anon;
select throws_ok('select pg_temp.sees()', '42501', null, 'an anonymous caller cannot read workspace tables');
reset role;

select is((select count(*)::int from public.payment_command_results), 1, 'the server-only row is still there for the database owner');

select * from finish(true);
rollback;
