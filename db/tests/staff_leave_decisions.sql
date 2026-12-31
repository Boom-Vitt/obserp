-- 20261231098820 (owner option a): the base member role holds leave:approve, pinned to the HR manager assignment.
-- The key reaches only the leave and overtime decision commands; only the assigned manager of the requester passes;
-- a member with no reports and the requester themself are refused. Users: 1 owner; 2 a plain member who manages 3;
-- 3 a plain member; 4 a plain member with no reports.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- leave maps to no table, and the only code that reads leave approval is the decision guard of the two request tables.
select is_empty($$select 1 from private.guardrail_table_rules where 'leave'=any(read_modules||write_modules)$$,
  'no table is opened by the leave module');
select set_eq($q$select p.oid::regprocedure::text from pg_proc p join pg_namespace n on n.oid=p.pronamespace
    where n.nspname in ('public','private') and p.prosrc ~ $re$'(leave|\{leave\})'\s*,\s*'approve'$re$$q$,
  $$values ('private.hr_request_decision_allowed(uuid,uuid,integer,text)'),('private.hr_waiting_for(uuid)')$$,
  'only the decision helper and the list of what waits for a decision check leave approval');
select set_eq($$select tgrelid::regclass::text from pg_trigger
    where not tgisinternal and pg_get_triggerdef(oid) ~ 'hr_request_decision_allowed'$$,
  $$values ('hr_leave_requests'), ('hr_overtime_requests')$$,
  'and only the leave and overtime update guards call it');

insert into auth.users(id) values
 ('94100000-0000-4000-8000-000000000001'),('94100000-0000-4000-8000-000000000002'),
 ('94100000-0000-4000-8000-000000000003'),('94100000-0000-4000-8000-000000000004');
insert into public.organizations(id,name,slug) values ('94100000-0000-4000-8000-000000000010','Synthetic leave decisions','synthetic-leave-decisions');
insert into public.memberships(org_id,user_id,role) values
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000001','owner'),
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000002','member'),
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000003','member'),
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000004','member');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000003',2090,'94100000-0000-4000-8000-000000000002',10),
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000002',2090,'94100000-0000-4000-8000-000000000001',10),
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000004',2090,'94100000-0000-4000-8000-000000000001',10);
insert into public.hr_overtime_windows(org_id,id,name,starts_on,ends_on,max_minutes) values
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000020','Synthetic window','2090-01-01','2090-12-31',240);

create function pg_temp.act(n int) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub','94100000-0000-4000-8000-00000000000'||n,'aal','aal2','role','authenticated')::text,true)
$$;
set local role authenticated;

-- Every plain member holds the same leave keys and no HR key.
select pg_temp.act(4);
select is(array(select p from unnest(public.my_permissions('94100000-0000-4000-8000-000000000010')) p
  where p like 'leave:%' or p like 'hr:%' order by p), array['leave:access','leave:approve','leave:create'],
  'a plain member holds leave access, create and approve and no HR key');

select pg_temp.act(3);
select public.hr_submit_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000031','2090-03-02','Synthetic leave');
select public.hr_submit_overtime('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000032',
  '94100000-0000-4000-8000-000000000020','2090-03-03',60,'Synthetic overtime');
select throws_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000031','approved')$$,
  'P0001','Only the assigned manager may decide leave','a member cannot decide their own leave');
select throws_ok($$select public.hr_transition_request('94100000-0000-4000-8000-000000000010','overtime','94100000-0000-4000-8000-000000000032','approved')$$,
  'P0001','Only the assigned manager may decide the request','a member cannot decide their own overtime');

select pg_temp.act(4);
select public.hr_submit_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000033','2090-03-04','Synthetic leave of another team');
select throws_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000031','approved')$$,
  'P0001','Only the assigned manager may decide leave','a member with no reports cannot decide leave');
select throws_ok($$select public.hr_transition_request('94100000-0000-4000-8000-000000000010','overtime','94100000-0000-4000-8000-000000000032','rejected','no')$$,
  'P0001','Only the assigned manager may decide the request','a member with no reports cannot decide overtime');
select throws_ok($$update public.hr_leave_requests set status='approved' where id='94100000-0000-4000-8000-000000000031'$$,
  '42501',null,'leave approval grants no direct write to requests');

select pg_temp.act(2);
select throws_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000033','approved')$$,
  'P0001','Only the assigned manager may decide leave','a member with reports cannot decide for someone who is not their report');
select lives_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000031','approved')$$,
  'the plain member who is the assigned manager approves their report''s leave');
select lives_ok($$select public.hr_transition_request('94100000-0000-4000-8000-000000000010','overtime','94100000-0000-4000-8000-000000000032','rejected','Synthetic note')$$,
  'and rejects their report''s overtime');

reset role;
select results_eq($$select status from public.hr_leave_requests where id='94100000-0000-4000-8000-000000000031'
  union all select status from public.hr_overtime_requests where id='94100000-0000-4000-8000-000000000032'$$,
  $$values ('approved'), ('rejected')$$, 'both decisions were recorded');
select is_empty($$select 1 from public.notifications where recipient_id='94100000-0000-4000-8000-000000000004' and event='hr_approval_requested'$$,
  'a member with no reports gets no approval request');

-- 20261231098870: an accountant login HR assigned as manager decides too, as hr:approve let it before 20261231098820.
-- User 7 is an accountant who manages user 8, a plain member.
insert into auth.users(id) values ('94100000-0000-4000-8000-000000000007'),('94100000-0000-4000-8000-000000000008');
insert into public.memberships(org_id,user_id,role) values
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000007','accountant'),
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000008','member');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000008',2090,'94100000-0000-4000-8000-000000000007',10);
set local role authenticated;
select pg_temp.act(8);
select public.hr_submit_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000051','2090-03-05','Synthetic leave');
select public.hr_submit_overtime('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000052',
  '94100000-0000-4000-8000-000000000020','2090-03-06',60,'Synthetic overtime');
select pg_temp.act(7);
select lives_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000051','approved')$$,
  'the accountant who is the assigned manager approves their report''s leave');
select lives_ok($$select public.hr_transition_request('94100000-0000-4000-8000-000000000010','overtime','94100000-0000-4000-8000-000000000052','rejected','Synthetic note')$$,
  'and rejects their report''s overtime');
reset role;
select results_eq($$select status from public.hr_leave_requests where id='94100000-0000-4000-8000-000000000051'
  union all select status from public.hr_overtime_requests where id='94100000-0000-4000-8000-000000000052'$$,
  $$values ('approved'), ('rejected')$$, 'both accountant decisions were recorded');

-- No assigned manager. An allowance always names one and every request references its allowance row, so this state
-- only exists with the request foreign keys switched off. User 5 is an HR approver; user 6 is an employee with no allowance.
select col_not_null('public','hr_leave_allowances','manager_id','an allowance always names a manager');
insert into auth.users(id) values ('94100000-0000-4000-8000-000000000005'),('94100000-0000-4000-8000-000000000006');
insert into public.memberships(org_id,user_id,role) values
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000005','member'),
 ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000006','member');
insert into public.user_roles(org_id,user_id,role_key) values ('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000005','hr');
-- Drop only the request-side foreign keys (the CI role cannot disable system RI triggers); the update guard stays on.
-- Rolled back at the end.
alter table public.hr_leave_requests drop constraint hr_leave_requests_org_id_employee_id_year_fkey;
alter table public.hr_overtime_requests drop constraint hr_overtime_requests_org_id_employee_id_year_fkey;
insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,extra_days,half_day,charged_half_days,reason) values
 ('94100000-0000-4000-8000-000000000041','94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000006',2090,'2090-04-01',0,false,2,'Synthetic unassigned leave'),
 ('94100000-0000-4000-8000-000000000043','94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000005',2090,'2090-04-03',0,false,2,'Synthetic own leave of HR');
insert into public.hr_overtime_requests(id,org_id,employee_id,year,window_id,work_date,minutes,reason) values
 ('94100000-0000-4000-8000-000000000042','94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000006',2090,
  '94100000-0000-4000-8000-000000000020','2090-04-02',60,'Synthetic unassigned overtime');
-- Plays a command whose own check let the caller through: only the update guard is left.
create function pg_temp.raw_decide(p_table text, p_id uuid) returns void language plpgsql security definer as $$
begin
  execute format('update public.%I set status=''approved'',decided_by=auth.uid(),decided_at=now() where id=$1',p_table) using p_id;
end $$;

set local role authenticated;
select pg_temp.act(2);
select throws_ok($$select pg_temp.raw_decide('hr_leave_requests','94100000-0000-4000-8000-000000000041')$$,
  '42501',null,'the update guard refuses a team lead deciding leave of an employee with no manager');
select throws_ok($$select pg_temp.raw_decide('hr_overtime_requests','94100000-0000-4000-8000-000000000042')$$,
  '42501',null,'and overtime');
select throws_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000041','approved')$$,
  'P0001','Only the assigned manager may decide leave','the leave command refuses a team lead for an employee with no manager');
select throws_ok($$select public.hr_transition_request('94100000-0000-4000-8000-000000000010','overtime','94100000-0000-4000-8000-000000000042','approved')$$,
  'P0001','Only the assigned manager may decide the request','and the overtime command');
select pg_temp.act(4);
select throws_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000041','approved')$$,
  'P0001','Only the assigned manager may decide leave','the leave command refuses a plain member for an employee with no manager');
select throws_ok($$select public.hr_transition_request('94100000-0000-4000-8000-000000000010','overtime','94100000-0000-4000-8000-000000000042','approved')$$,
  'P0001','Only the assigned manager may decide the request','and the overtime command');
select pg_temp.act(5);
select throws_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000043','approved')$$,
  'P0001','Only the assigned manager may decide leave','HR cannot decide their own leave when it has no manager');
select lives_ok($$select public.hr_transition_leave('94100000-0000-4000-8000-000000000010','94100000-0000-4000-8000-000000000041','approved')$$,
  'HR approves leave of an employee with no manager');
select lives_ok($$select public.hr_transition_request('94100000-0000-4000-8000-000000000010','overtime','94100000-0000-4000-8000-000000000042','rejected','Synthetic note')$$,
  'and rejects their overtime');
reset role;
select results_eq($$select r.status from (select id,status from public.hr_leave_requests where id in ('94100000-0000-4000-8000-000000000041','94100000-0000-4000-8000-000000000043')
  union all select id,status from public.hr_overtime_requests where id='94100000-0000-4000-8000-000000000042') r order by r.id$$,
  $$values ('approved'), ('rejected'), ('pending')$$, 'only the HR decisions were recorded');

select * from finish();
rollback;
