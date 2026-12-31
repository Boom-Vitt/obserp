-- Item 63 (20261231006398): an owner or admin without a site binding reaches Longstay contracts org-wide (matrix
-- line 80, exec_platform group/system scope); every other role still needs the signed LONGSTAY binding (line 55).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('15a90000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.k(n),
    'session_id',pg_temp.k(n+100),'aal','aal2','role','authenticated')::text,true)::text;
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,3) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,3) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,3) n;
insert into public.organizations(id,name,slug) values (pg_temp.k(10),'Synthetic Longstay scope','synthetic-longstay-scope');
insert into public.memberships(org_id,user_id,role)
select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum
from generate_series(1,3) n;
insert into public.hospital_longstay_contracts(org_id,contract_no,resident_ref,unit_ref,package_code,start_date,vatable_monthly_satang,source_site_code)
values (pg_temp.k(10),'LS-1','R-1','U-1','P-1',date '2027-01-01',100,null),
       (pg_temp.k(10),'LS-2','R-2','U-2','P-2',date '2027-01-01',100,'N');

set local role authenticated;
select pg_temp.act(1);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),'{longstay_crm}');
select is((select count(*)::int from public.hospital_longstay_contracts where org_id=pg_temp.k(10)),2,
  'an owner without a site binding reads every Longstay contract');

select pg_temp.act(2);
with t as (update public.hospital_longstay_contracts set status='active' where org_id=pg_temp.k(10) returning 1)
select is((select count(*)::int from t),2,'an admin without a site binding edits Longstay contracts at every site');

select pg_temp.act(3);
select is((select count(*)::int from public.hospital_longstay_contracts where org_id=pg_temp.k(10)),0,
  'longstay_crm without the signed LONGSTAY binding reads no contract');
with t as (update public.hospital_longstay_contracts set status='cancelled' where org_id=pg_temp.k(10) returning 1)
select is((select count(*)::int from t),0,'longstay_crm without the signed LONGSTAY binding edits no contract');
select throws_ok($$insert into public.hospital_longstay_contracts(org_id,contract_no,resident_ref,unit_ref,package_code,start_date,vatable_monthly_satang)
  values (pg_temp.k(10),'LS-3','R-3','U-3','P-3',date '2027-01-01',100)$$,'42501',null,
  'longstay_crm without the signed LONGSTAY binding cannot add a contract');

select * from finish();
rollback;
