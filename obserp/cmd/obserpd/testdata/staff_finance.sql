-- Staff finance fixture: 10 owner, 11 accountant, 12 a staff login holding the default member role plus
-- dept_requester (as the demo's QA employee does), 13 a plain member. One accepted quote to convert.
create function pg_temp.sfid(n int) returns uuid language sql immutable as $$
  select ('c0610000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.sfid(1),'Staff finance test','staff-finance-test');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.sfid(n),'stafffin'||n||'@synthetic.invalid',now() from generate_series(10,13) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.sfid(1),pg_temp.sfid(n),
  (case n when 10 then 'owner' when 11 then 'accountant' else 'member' end)::public.role_enum from generate_series(10,13) n;
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.sfid(1),pg_temp.sfid(12),'dept_requester');
-- The staff login's leave allowance for this year, the owner as manager, so self-service leave can be filed.
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
  values (pg_temp.sfid(1),pg_temp.sfid(12),extract(year from now() at time zone 'Asia/Bangkok')::int,pg_temp.sfid(10),10);
insert into public.clients(id,org_id,name) values (pg_temp.sfid(20),pg_temp.sfid(1),'ลูกค้าทดสอบ');
