-- Synthetic fixtures on an isolated fully migrated database only.
-- 20261225000000_branch_scoped_data.sql: master data carries a nullable home_branch (NULL = shared by every
-- branch). Only while the reader views one branch of a workspace with more than one active branch
-- (x-bbn-branch header) are other branches' rows left out and new rows stamped with that branch.
-- Without the header, or for a single-branch workspace, everything reads exactly as before.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
update private.authentication_policy set totp_required=false where singleton;
create function pg_temp.b(n integer) returns uuid language sql immutable as $$
  select ('b2250000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.view_branch(h text) returns void language sql as $$
  select set_config('request.headers', case when h is null then '{}' else json_build_object('x-bbn-branch',h)::text end, true);
$$;
create function pg_temp.clients_seen(p_org integer) returns text language sql as $$
  select coalesce(string_agg(coalesce(home_branch,'shared'),',' order by coalesce(home_branch,'shared')),'') from public.clients where org_id=pg_temp.b(p_org);
$$;
grant execute on function pg_temp.b(integer),pg_temp.view_branch(text),pg_temp.clients_seen(integer) to authenticated;

-- Every new column is nullable with no default: existing rows stay shared and nothing about them changes.
select is((select count(*) from information_schema.columns where table_schema='public' and column_name='home_branch'
  and is_nullable='YES' and column_default is null and table_name in ('clients','contacts','deals','vendors','projects','products',
  'warehouses','hr_ssf_employees','payroll_pay_setups','payroll_runs','payments','payment_slips','bank_accounts','bank_statements',
  'bank_lines','costs','journal_entries','subscriptions')),18::bigint,'home_branch is a nullable column without default on all 18 tables');

-- Workspace 10: three active branches. Workspace 20: one active branch (00001 closed) = single-branch workspace.
insert into auth.users(id,email,email_confirmed_at) values(pg_temp.b(1),'branch-scope-owner'||chr(64)||'example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.b(10),'Synthetic multi-branch','branch-scope-multi'),(pg_temp.b(20),'Synthetic single-branch','branch-scope-single');
insert into public.memberships(org_id,user_id,role) values(pg_temp.b(10),pg_temp.b(1),'owner'),(pg_temp.b(20),pg_temp.b(1),'owner');
insert into public.org_branches(org_id,branch_code,name,active) values
  (pg_temp.b(10),'00000','HQ',true),(pg_temp.b(10),'00001','North',true),(pg_temp.b(10),'00002','South',true),
  (pg_temp.b(20),'00000','HQ',true),(pg_temp.b(20),'00001','Closed',false);
insert into public.clients(org_id,name,home_branch) values
  (pg_temp.b(10),'Shared client',null),(pg_temp.b(10),'HQ client','00000'),(pg_temp.b(10),'North client','00001'),(pg_temp.b(10),'South client','00002'),
  (pg_temp.b(20),'Single shared',null),(pg_temp.b(20),'Single closed-branch client','00001');
select throws_ok($$insert into public.clients(org_id,name,home_branch) values(pg_temp.b(10),'Bad','00009')$$,'23503',null,
  'home_branch must be a registered branch of the same workspace');
set local session_replication_role=replica;
insert into public.invoices(org_id,client_id,number,status,issue_date,due_date,amount_satang,subtotal_satang,total_satang,branch_code)
select pg_temp.b(10),(select id from public.clients where org_id=pg_temp.b(10) and home_branch is null),'INV-'||b||'-2026-000001','draft',
  current_date,current_date+30,100,100,100,b from unnest(array['00000','00001','00002']) b;
set local session_replication_role=origin;

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.b(1),'role','authenticated','aal','aal1')::text,true);
set local role authenticated;

select pg_temp.view_branch(null);
select is(pg_temp.clients_seen(10),'00000,00001,00002,shared','no branch header: every client of the workspace, as before');
select is((select count(*) from public.invoices where org_id=pg_temp.b(10)),3::bigint,'no branch header: every invoice');

select pg_temp.view_branch(pg_temp.b(10)::text||':00001');
select is(private.viewed_branch(pg_temp.b(10)),'00001','the header names the viewed branch of its own workspace');
select is(pg_temp.clients_seen(10),'00001,shared','viewing 00001: its own clients and shared ones only');
select is((select string_agg(branch_code,',') from public.invoices where org_id=pg_temp.b(10)),'00001','viewing 00001: only 00001 invoices');
select is(pg_temp.clients_seen(20),'00001,shared','another workspace is not filtered by this header');
select lives_ok($$insert into public.clients(org_id,name) values(pg_temp.b(10),'Made in North')$$,'a client is created while viewing 00001');
select is((select home_branch from public.clients where org_id=pg_temp.b(10) and name='Made in North'),'00001','the new client takes the viewed branch');
select lives_ok($$insert into public.clients(org_id,name,home_branch) values(pg_temp.b(10),'Explicit South','00002')$$,'an explicit branch is kept');

select pg_temp.view_branch(pg_temp.b(10)::text||':00002');
select is(pg_temp.clients_seen(10),'00002,00002,shared','viewing 00002: the 00001 client made above is hidden');

-- Single-branch workspace: a leftover header (old cookie, closed branch) filters nothing and stamps nothing.
select pg_temp.view_branch(pg_temp.b(20)::text||':00000');
select is(private.viewed_branch(pg_temp.b(20)),null,'a workspace with one active branch has no viewed branch');
select is(pg_temp.clients_seen(20),'00001,shared','single-branch workspace: every client, as before');
select lives_ok($$insert into public.clients(org_id,name) values(pg_temp.b(20),'Single new')$$,'a client is created in the single-branch workspace');
select is((select home_branch from public.clients where org_id=pg_temp.b(20) and name='Single new'),null,'it stays shared (no branch stamped)');

select pg_temp.view_branch(pg_temp.b(10)::text||':00009');
select is(private.viewed_branch(pg_temp.b(10)),null,'an unknown branch code is ignored');
select is(pg_temp.clients_seen(10),'00000,00001,00001,00002,00002,shared','an unknown branch code filters nothing');
select pg_temp.view_branch('not-a-workspace:00001');
select is(private.viewed_branch_key(),null,'a malformed header is ignored');

reset role;
select * from finish();
rollback;
