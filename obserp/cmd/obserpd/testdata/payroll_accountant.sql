-- Accountant payroll fixture (20261231098850): 10 owner, 11 admin, 12 accountant, 13 acct_manager, 14 grp_cfo,
-- 15 an accountant base who also holds hr, 16 hr (HR officer), 17 payroll_specialist, 18 the employee paid in every run.
-- The books are closed to 2099 so an approved run can post.
create function pg_temp.paid(n int) returns uuid language sql immutable as $$
  select ('c0946000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.paid(1),'Payroll accountant test','payroll-accountant-test');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.paid(n),'payacct'||n||'@synthetic.invalid',now() from generate_series(10,18) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.paid(1),pg_temp.paid(n),
  (case n when 10 then 'owner' when 11 then 'admin' when 12 then 'accountant' when 15 then 'accountant' else 'member' end)::public.role_enum
  from generate_series(10,18) n;
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.paid(1),pg_temp.paid(13),'acct_manager'),(pg_temp.paid(1),pg_temp.paid(14),'grp_cfo'),
  (pg_temp.paid(1),pg_temp.paid(15),'hr'),(pg_temp.paid(1),pg_temp.paid(16),'hr'),
  (pg_temp.paid(1),pg_temp.paid(17),'payroll_specialist')
on conflict do nothing;
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date)
  values (pg_temp.paid(40),pg_temp.paid(1),pg_temp.paid(18),'EMP-PAID','พนักงานรับเงินเดือน','3100000000017','2020-01-01');
insert into public.org_settings(org_id,lock_date) values (pg_temp.paid(1),'2099-12-31')
  on conflict(org_id) do update set lock_date=excluded.lock_date;
