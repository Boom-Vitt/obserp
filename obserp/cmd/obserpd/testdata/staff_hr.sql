-- Staff HR fixture: 10 owner, 11 a plain member who files leave, 12 a plain member colleague, 13 dept_manager (the
-- assigned manager of 11 and 12), 14 an accountant member (the finance
-- membership role HR readers need), 15-19 sales, telesale, warehouse, clinic_staff and practitioner, 30 the role walker.
-- Every non-owner keeps the member role the membership trigger adds. The colleague has an employee record, a pending
-- leave request and a payslip; the filer has a payslip of their own.
create function pg_temp.shid(n int) returns uuid language sql immutable as $$
  select ('c0940000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.shid(1),'Staff HR test','staff-hr-test');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.shid(n),'staffhr'||n||'@synthetic.invalid',now() from generate_series(10,19) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.shid(1),pg_temp.shid(n),
  (case n when 10 then 'owner' when 14 then 'accountant' else 'member' end)::public.role_enum from generate_series(10,19) n;
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.shid(1),pg_temp.shid(13),'dept_manager'),(pg_temp.shid(1),pg_temp.shid(14),'accountant'),
  (pg_temp.shid(1),pg_temp.shid(15),'sales'),(pg_temp.shid(1),pg_temp.shid(16),'telesale'),
  (pg_temp.shid(1),pg_temp.shid(17),'warehouse'),(pg_temp.shid(1),pg_temp.shid(18),'clinic_staff'),
  (pg_temp.shid(1),pg_temp.shid(19),'practitioner')
on conflict do nothing;
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
  select pg_temp.shid(1),pg_temp.shid(e),y,pg_temp.shid(13),10
  from unnest(array[11,12]) e, generate_series(extract(year from now() at time zone 'Asia/Bangkok')::int,
    extract(year from now() at time zone 'Asia/Bangkok')::int+1) y;
-- 30 walks every built-in role through self-service with an allowance of its own; 16 (telesale) has an HR record but
-- no allowance this year, and 15 (sales) has neither.
insert into auth.users(id,email,email_confirmed_at) values (pg_temp.shid(30),'staffhr30@synthetic.invalid',now());
insert into public.memberships(org_id,user_id,role) values (pg_temp.shid(1),pg_temp.shid(30),'member');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
  select pg_temp.shid(1),pg_temp.shid(30),y,pg_temp.shid(13),10
  from generate_series(extract(year from now() at time zone 'Asia/Bangkok')::int,
    extract(year from now() at time zone 'Asia/Bangkok')::int+1) y;
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,hire_date)
  values (pg_temp.shid(42),pg_temp.shid(1),pg_temp.shid(16),'EMP-TELESALE','พนักงานขายทางโทรศัพท์ทดสอบ','2021-01-01');
insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,reason,charged_half_days)
  values (pg_temp.shid(40),pg_temp.shid(1),pg_temp.shid(12),extract(year from now() at time zone 'Asia/Bangkok')::int,
    (now() at time zone 'Asia/Bangkok')::date,'COLLEAGUE-LEAVE-REASON',2);
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date)
  values (pg_temp.shid(41),pg_temp.shid(1),pg_temp.shid(12),'EMP-COLLEAGUE','เพื่อนร่วมงานทดสอบ','3100000000017','2020-01-01');
insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,social_security_bps,social_security_cap_satang,status)
  values (pg_temp.shid(50),pg_temp.shid(1),'regular',date_trunc('month',now())::date,now()::date,500,75000,'draft');
insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,lines,gross_satang,deduction_satang,net_satang,employer_satang)
  values (pg_temp.shid(1),pg_temp.shid(50),pg_temp.shid(11),'ผู้ยื่นลา','[]',3000000,0,3000000,0),
         (pg_temp.shid(1),pg_temp.shid(50),pg_temp.shid(12),'เพื่อนร่วมงานทดสอบ','[]',4567800,0,4567800,0);
update public.payroll_runs set status='approved',approved_at=now() where id=pg_temp.shid(50);
