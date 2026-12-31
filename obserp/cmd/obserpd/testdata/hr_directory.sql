-- HR directory fixture (20261231098830): org 1 with branches 00001 and 00002. 10 owner, 11 admin, 12 hr_manager bound
-- to 00001, 13 hr (HR officer) bound to both branches, 14 accountant, 15 plain member, 16 credentialing, 17 owner of org 2,
-- 18 internal_audit named manager of 20, 19 dept_manager named manager of 21; 20 and 21 file expenses.
-- Employees: E1 in 00001 (record: Nursing, Staff nurse, contract ended), E2 in 00002, E3 with no branch; E4 in org 2.
create function pg_temp.hdid(n int) returns uuid language sql immutable as $$
  select ('c0942000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values
  (pg_temp.hdid(1),'HR directory test','hr-directory-test'),(pg_temp.hdid(2),'HR directory other','hr-directory-other');
insert into public.org_branches(org_id,branch_code,name) values (pg_temp.hdid(1),'00001','North'),(pg_temp.hdid(1),'00002','South');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.hdid(n),'hrdir'||n||'@synthetic.invalid',now() from generate_series(10,21) n;
insert into public.memberships(org_id,user_id,role) select case n when 17 then pg_temp.hdid(2) else pg_temp.hdid(1) end,pg_temp.hdid(n),
  (case n when 10 then 'owner' when 17 then 'owner' when 11 then 'admin' when 14 then 'accountant' else 'member' end)::public.role_enum
  from generate_series(10,21) n;
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.hdid(1),pg_temp.hdid(12),'hr_manager'),(pg_temp.hdid(1),pg_temp.hdid(13),'hr'),
  (pg_temp.hdid(1),pg_temp.hdid(14),'accountant'),(pg_temp.hdid(1),pg_temp.hdid(16),'credentialing'),
  (pg_temp.hdid(1),pg_temp.hdid(19),'dept_manager')
on conflict do nothing;
-- The auditor holds internal_audit alone (the separation guard keeps the member base off it).
delete from public.user_roles where org_id=pg_temp.hdid(1) and user_id=pg_temp.hdid(18);
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.hdid(1),pg_temp.hdid(18),'internal_audit');
-- The binding's maker-checker approval is not under test here.
alter table public.staff_role_bindings disable trigger user;
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,active,requested_by,approved_by)
  values (pg_temp.hdid(1),pg_temp.hdid(12),'hr_manager','{00001}',true,pg_temp.hdid(15),pg_temp.hdid(10)),
         (pg_temp.hdid(1),pg_temp.hdid(13),'hr','{00001,00002}',true,pg_temp.hdid(15),pg_temp.hdid(10));
alter table public.staff_role_bindings enable trigger user;
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,home_branch) values
  (pg_temp.hdid(41),pg_temp.hdid(1),pg_temp.hdid(20),'EMP-NORTH','พนักงานสาขาเหนือ','3100000000017','2020-01-01','00001'),
  (pg_temp.hdid(42),pg_temp.hdid(1),pg_temp.hdid(21),'EMP-SOUTH','พนักงานสาขาใต้',null,'2021-02-01','00002'),
  (pg_temp.hdid(43),pg_temp.hdid(1),null,'EMP-NOBRANCH','พนักงานไม่ระบุสาขา',null,'2022-03-01',null),
  (pg_temp.hdid(44),pg_temp.hdid(2),null,'EMP-OTHERORG','พนักงานองค์กรอื่น',null,'2022-03-01',null);
insert into public.hr_employee_records(org_id,employee_id,department,position,contract_end)
  values (pg_temp.hdid(1),pg_temp.hdid(41),'Nursing','Staff nurse','2025-12-31');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
  select pg_temp.hdid(1),pg_temp.hdid(e),extract(year from now() at time zone 'Asia/Bangkok')::int,pg_temp.hdid(m),10
  from (values (20,18),(21,19)) v(e,m);
-- A posted payroll run this month with social-security lines, for the posted-payroll social-security report.
insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,social_security_bps,social_security_cap_satang,status,approved_at,posted_at)
  values (pg_temp.hdid(50),pg_temp.hdid(1),'regular',date_trunc('month',now() at time zone 'Asia/Bangkok')::date,
    (now() at time zone 'Asia/Bangkok')::date,500,75000,'draft',null,null);
insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,lines,gross_satang,deduction_satang,net_satang,employer_satang)
  values (pg_temp.hdid(1),pg_temp.hdid(50),pg_temp.hdid(20),'พนักงานสาขาเหนือ',
    '[{"code":"social_security","type":"deduction","amountSatang":75000},{"code":"social_security","type":"employer","amountSatang":75000}]',
    3000000,75000,2925000,75000);
update public.payroll_runs set status='posted',approved_at=now(),posted_at=now() where id=pg_temp.hdid(50);
