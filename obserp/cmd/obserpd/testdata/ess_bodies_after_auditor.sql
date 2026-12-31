-- ESS bodies after #1013 (20261231097000): 10 owner, 11 member (base role only), 12 internal auditor. A personal-leave
-- type with its own 1-day quota, annual allowances for 11 and 12, and an approved payroll run paying 11 with social
-- security and withholding deductions.
create function pg_temp.eb(n int) returns uuid language sql immutable as $$
  select ('c0970000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.eb(1),'ESS bodies test','ess-bodies-test');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.eb(n),'essbody'||n||'@synthetic.invalid',now() from generate_series(10,12) n;
insert into auth.sessions(id,user_id,created_at,updated_at) select pg_temp.eb(n+50),pg_temp.eb(n),now(),now() from generate_series(10,12) n;
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.eb(1),pg_temp.eb(10),'owner'),(pg_temp.eb(1),pg_temp.eb(11),'member'),(pg_temp.eb(1),pg_temp.eb(12),'member');
-- The auditor holds internal_audit alone (the separation guard keeps the member base off it).
delete from public.user_roles where org_id=pg_temp.eb(1) and user_id=pg_temp.eb(12);
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.eb(1),pg_temp.eb(12),'internal_audit');
insert into public.hr_leave_types(id,org_id,name,active,quota_days) values (pg_temp.eb(30),pg_temp.eb(1),'ลากิจ',true,1);
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
  values (pg_temp.eb(1),pg_temp.eb(11),2026,pg_temp.eb(10),10),(pg_temp.eb(1),pg_temp.eb(12),2026,pg_temp.eb(10),10);
insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,social_security_bps,social_security_cap_satang,status)
  values (pg_temp.eb(40),pg_temp.eb(1),'regular','2026-01-01','2026-01-25',500,75000,'draft');
insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,lines,gross_satang,deduction_satang,net_satang,employer_satang)
  values (pg_temp.eb(1),pg_temp.eb(40),pg_temp.eb(11),'พนักงานทดสอบ',
    '[{"code":"salary","type":"earning","amountSatang":3000000},{"code":"social_security","type":"deduction","amountSatang":75000},
      {"code":"withholding_tax","type":"deduction","amountSatang":20000},{"code":"social_security","type":"employer","amountSatang":75000}]',
    3000000,95000,2905000,75000);
update public.payroll_runs set status='approved',approved_at=now(),approved_by=pg_temp.eb(10) where id=pg_temp.eb(40);
