-- pr-ci on #1016: a pending staff_role_bindings row does not count. A grp_cfo bound but not yet approved is not payroll
-- finance (20261231098850), and an hr_manager bound but not yet approved sees no employee directory (20261231098830).
-- Unbound, or bound and active, still counts, as in erp_scope_allows.
begin;
select no_plan();

create function pg_temp.pb(n integer) returns uuid language sql immutable as $$
  select ('c0946100-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.pb_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pb(n),'session_id',pg_temp.pb(n+50),
    'aal','aal2','role','authenticated')::text,true)
$$;
grant execute on function pg_temp.pb(integer),pg_temp.pb_as(integer) to authenticated;

-- 1 owner, 2 grp_cfo pending, 3 grp_cfo active, 4 hr_manager pending, 5 hr_manager active, 6 member (requester).
insert into auth.users(id) select pg_temp.pb(n) from generate_series(1,6) n;
insert into auth.sessions(id,user_id,created_at,updated_at) select pg_temp.pb(n+50),pg_temp.pb(n),now(),now() from generate_series(1,6) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.pb(n+70),pg_temp.pb(n),'totp','verified',now(),now() from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values (pg_temp.pb(10),'Synthetic pending bindings','synthetic-pending-bindings');
insert into public.org_branches(org_id,branch_code,name) values (pg_temp.pb(10),'00001','North');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.pb(10),pg_temp.pb(n),(case n when 1 then 'owner' else 'member' end)::public.role_enum from generate_series(1,6) n;
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.pb(10),pg_temp.pb(2),'grp_cfo'),(pg_temp.pb(10),pg_temp.pb(3),'grp_cfo'),
  (pg_temp.pb(10),pg_temp.pb(4),'hr_manager'),(pg_temp.pb(10),pg_temp.pb(5),'hr_manager')
on conflict do nothing;
-- The binding's maker-checker flow is not under test here.
alter table public.staff_role_bindings disable trigger user;
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,active,requested_by,approved_by) values
  (pg_temp.pb(10),pg_temp.pb(2),'grp_cfo','{00001}',false,pg_temp.pb(6),null),
  (pg_temp.pb(10),pg_temp.pb(3),'grp_cfo','{00001}',true,pg_temp.pb(6),pg_temp.pb(1)),
  (pg_temp.pb(10),pg_temp.pb(4),'hr_manager','{00001}',false,pg_temp.pb(6),null),
  (pg_temp.pb(10),pg_temp.pb(5),'hr_manager','{00001}',true,pg_temp.pb(6),pg_temp.pb(1));
alter table public.staff_role_bindings enable trigger user;
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,hire_date,home_branch)
  values (pg_temp.pb(40),pg_temp.pb(10),pg_temp.pb(6),'EMP-PB','Synthetic Employee','2020-01-01','00001');
insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,social_security_bps,social_security_cap_satang,status)
  values (pg_temp.pb(60),pg_temp.pb(10),'regular','2090-01-01','2090-01-25',500,75000,'draft');
insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,lines,gross_satang,deduction_satang,net_satang,employer_satang)
  values (pg_temp.pb(10),pg_temp.pb(60),pg_temp.pb(6),'Synthetic Employee','[]',3000000,0,3000000,0);

-- Payroll finance: the pending group CFO is out, the active one is in.
select pg_temp.pb_as(2);
select ok(not private.payroll_finance(pg_temp.pb(10)),'a pending grp_cfo binding is not payroll finance');
select pg_temp.pb_as(3);
select ok(private.payroll_finance(pg_temp.pb(10)),'an active grp_cfo binding is payroll finance');

set local role authenticated;
select pg_temp.pb_as(2);
select throws_ok(format('select public.payroll_transition_run(%L,%L,%L)',pg_temp.pb(10),pg_temp.pb(60),'approve'),
  null,'a pending grp_cfo cannot approve payroll');
select pg_temp.pb_as(3);
select lives_ok(format('select public.payroll_transition_run(%L,%L,%L)',pg_temp.pb(10),pg_temp.pb(60),'approve'),
  'an active grp_cfo approves payroll');

-- Employee directory: the pending HR manager sees nobody, the active one sees the branch employee.
select pg_temp.pb_as(4);
select is((select count(*) from public.erp_hr_employee_directory where org_id=pg_temp.pb(10)),0::bigint,
  'a pending hr_manager binding sees no employee');
select pg_temp.pb_as(5);
select is((select count(*) from public.erp_hr_employee_directory where org_id=pg_temp.pb(10)),1::bigint,
  'an active hr_manager binding sees its branch employee');
reset role;

select * from finish(true);
rollback;
