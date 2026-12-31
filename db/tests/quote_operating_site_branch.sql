-- Synthetic fixtures on an isolated database only.
-- Quotes-only operating-site fallback in private.number_quote_on_insert(): when x-bbn-branch is unset,
-- a branch-bound quote creator numbers new drafts at private.effective_operating_site(org_id); when
-- x-bbn-branch is set, viewed_branch wins. private.document_branch for other types is unchanged.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
update private.authentication_policy set totp_required=false where singleton;

create function pg_temp.qo(n integer) returns uuid language sql immutable as $$
  select ('b9040000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.qo_actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.qo(n),
    'aal','aal2','session_id',pg_temp.qo(n+100))::text,true);
$$;
create function pg_temp.qo_branch(h text) returns void language sql as $$
  select set_config('request.headers',case when h is null then '{}' else json_build_object('x-bbn-branch',h)::text end,true);
$$;
grant execute on function pg_temp.qo(integer),pg_temp.qo_actor(integer),pg_temp.qo_branch(text) to authenticated;

insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.qo(1),'qo-owner'||chr(64)||'example.invalid',now()),
  (pg_temp.qo(2),'qo-admin'||chr(64)||'example.invalid',now()),
  (pg_temp.qo(3),'qo-sales'||chr(64)||'example.invalid',now()),
  (pg_temp.qo(4),'qo-staff'||chr(64)||'example.invalid',now());
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.qo(n+100),pg_temp.qo(n),now(),now() from generate_series(1,4) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.qo(n+200),pg_temp.qo(n),'totp','verified',now(),now() from generate_series(1,4) n;

insert into public.organizations(id,name,slug) values(pg_temp.qo(10),'Quote Site Org','quote-site-org');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.qo(10),pg_temp.qo(1),'owner'),
  (pg_temp.qo(10),pg_temp.qo(2),'admin'),
  (pg_temp.qo(10),pg_temp.qo(3),'member'),
  (pg_temp.qo(10),pg_temp.qo(4),'member');

insert into public.org_branches(org_id,branch_code,name,active) values
  (pg_temp.qo(10),'00000','HQ',true),
  (pg_temp.qo(10),'00001','Branch 1',true),
  (pg_temp.qo(10),'00002','Branch 2',true)
on conflict(org_id,branch_code) do update set active=true;
insert into public.org_sites(org_id,site_code,name) values
  (pg_temp.qo(10),'00000','HQ'),
  (pg_temp.qo(10),'00001','Branch 1'),
  (pg_temp.qo(10),'00002','Branch 2')
on conflict(org_id,site_code) do nothing;

insert into public.clients(id,org_id,name,owner,site_code) values
  (pg_temp.qo(20),pg_temp.qo(10),'Quote Client B1',pg_temp.qo(3),'00001'),
  (pg_temp.qo(21),pg_temp.qo(10),'Quote Client B2',pg_temp.qo(1),'00002');

set local role authenticated;
select pg_temp.qo_actor(1);
select public.set_member_roles(pg_temp.qo(10),pg_temp.qo(3),'{sales}');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.qo(10),pg_temp.qo(3),'sales','{00001}');
select pg_temp.qo_actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid()
  where org_id=pg_temp.qo(10) and user_id=pg_temp.qo(3) and role_key='sales';

select ok(not has_function_privilege('authenticated','private.document_branch(uuid,text,boolean)','execute'),
  'private.document_branch stays revoked from authenticated');

select pg_temp.qo_actor(3);
select pg_temp.qo_branch(null);
reset role;
select is(private.document_branch(pg_temp.qo(10)),'00000',
  'private.document_branch without viewed branch stays 00000 for other series');
set local role authenticated;
insert into public.quotes(id,org_id,client_id,number,owner,status)
  values(pg_temp.qo(30),pg_temp.qo(10),pg_temp.qo(20),'',pg_temp.qo(3),'draft');
select is((select branch_code from public.quotes where id=pg_temp.qo(30)),'00001',
  'without viewed branch, branch-bound sales quote gets effective_operating_site 00001');

select pg_temp.qo_actor(1);
select pg_temp.qo_branch(pg_temp.qo(10)::text||':00002');
reset role;
select is(private.document_branch(pg_temp.qo(10)),'00002',
  'private.document_branch with viewed branch uses 00002');
set local role authenticated;
insert into public.quotes(id,org_id,client_id,number,owner,status)
  values(pg_temp.qo(31),pg_temp.qo(10),pg_temp.qo(21),'',pg_temp.qo(1),'draft');
select is((select branch_code from public.quotes where id=pg_temp.qo(31)),'00002',
  'with viewed branch 00002, viewed_branch takes precedence');

select pg_temp.qo_actor(4);
select pg_temp.qo_branch(null);
select is(private.effective_operating_site(pg_temp.qo(10)),null,
  'unbound member has null effective_operating_site');

reset role;
select * from finish();
rollback;
