begin;
create function pg_temp.hr_check(ok boolean,label text) returns void language plpgsql as $$ begin if ok is distinct from true then raise exception 'FAILED: %',label; end if; end $$;
create function pg_temp.hr_reject(statement text,pattern text) returns void language plpgsql as $$
begin
  begin execute statement; exception when others then
    if sqlerrm ~ pattern then return; end if;
    raise exception 'Unexpected error: % (expected %)',sqlerrm,pattern;
  end;
  raise exception 'Expected failure: %',statement;
end;
$$;
insert into auth.users(id) values
 ('13690000-0000-4000-8000-000000000001'),('13690000-0000-4000-8000-000000000002'),
 ('13690000-0000-4000-8000-000000000003'),('13690000-0000-4000-8000-000000000004'),('13690000-0000-4000-8000-000000000005');
insert into public.organizations(id,name,slug) values
 ('13690000-0000-4000-8000-000000000010','Synthetic leave A','synthetic-leave-a'),
 ('13690000-0000-4000-8000-000000000020','Synthetic leave B','synthetic-leave-b');
insert into public.memberships(org_id,user_id,role) values
 ('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000001','owner'),
 ('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000002','member'),
 ('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000003','member'),
 ('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000004','member'),
 ('13690000-0000-4000-8000-000000000020','13690000-0000-4000-8000-000000000005','owner');
-- 20261231098820: plain members no longer hold HR; the staff here work in the HR module through the hr role.
insert into public.user_roles(org_id,user_id,role_key) select org_id,user_id,'hr' from public.memberships where org_id='13690000-0000-4000-8000-000000000010' and role='member';
set local role authenticated;
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select public.hr_set_leave_allowance('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000002',2090,'13690000-0000-4000-8000-000000000003',2);
select pg_temp.hr_reject($$select public.hr_set_leave_allowance('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000002',2090,'13690000-0000-4000-8000-000000000005',2)$$,'Choose someone who can approve expenses');
select pg_temp.hr_reject($$select public.hr_set_leave_allowance('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000002',2090,'13690000-0000-4000-8000-000000000002',2)$$,'check constraint');
select pg_temp.hr_check(not has_table_privilege('authenticated','public.hr_leave_requests','INSERT,UPDATE,DELETE'),'no direct request writes');
select pg_temp.hr_check(not has_table_privilege('authenticated','public.hr_leave_allowances','INSERT,UPDATE,DELETE'),'no direct allowance writes');
select pg_temp.hr_check(not has_function_privilege('anon','public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid)','EXECUTE'),'anonymous command denied');
select pg_temp.hr_check(not has_function_privilege('service_role','public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid)','EXECUTE'),'service-role command denied');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','2090-01-01','Synthetic day one');
select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','2090-01-01','Synthetic day one');
select pg_temp.hr_check((select count(*)=1 from public.hr_leave_requests),'same request retry reserves once');
select pg_temp.hr_reject($$select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','2090-01-02','Changed')$$,'retry conflict');
select pg_temp.hr_reject($$select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000032','2090-01-01','Duplicate date')$$,'overlap');
select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000032','2090-01-02','Synthetic day two');
select pg_temp.hr_reject($$select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000033','2090-01-03','Overflow')$$,'No leave quota');
select pg_temp.hr_reject($$select public.hr_set_leave_allowance('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000002',2090,'13690000-0000-4000-8000-000000000003',3)$$,'administrator');
select pg_temp.hr_reject($$select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','approved')$$,'assigned manager');
select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000032','cancelled');
select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000033','2090-01-03','Cancellation freed quota');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000004","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select count(*)=0 from public.hr_leave_allowances),'unrelated member cannot see allowances');
select pg_temp.hr_check((select count(*)=0 from public.hr_leave_requests),'unrelated member cannot see reasons');
select pg_temp.hr_reject($$select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','approved')$$,'assigned manager');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000005","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select count(*)=0 from public.hr_leave_requests),'foreign tenant cannot see requests');
select pg_temp.hr_reject($$select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000034','2090-01-04','Foreign')$$,'HR access');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000003","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select count(*)=3 from public.hr_leave_requests),'assigned manager sees history');
select pg_temp.hr_reject($$select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','rejected',' ')$$,'Rejection note');
select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','approved');
select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','approved');
select pg_temp.hr_check((select status='approved' and decided_by='13690000-0000-4000-8000-000000000003' from public.hr_leave_requests where id='13690000-0000-4000-8000-000000000031'),'manager approval and replay preserve decision');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_reject($$select public.hr_set_leave_allowance('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000002',2090,'13690000-0000-4000-8000-000000000003',1)$$,'below reserved');
select pg_temp.hr_reject($$select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000033','approved')$$,'assigned manager');
select public.hr_set_leave_allowance('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000002',2090,'13690000-0000-4000-8000-000000000004',2);
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000003","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select count(*)=0 from public.hr_leave_requests),'old manager loses visibility immediately');
select pg_temp.hr_reject($$select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000033','approved')$$,'assigned manager');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000004","aal":"aal2","role":"authenticated"}',true);
select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000033','rejected','Synthetic coverage unavailable');
select pg_temp.hr_check((select status='rejected' and decision_note='Synthetic coverage unavailable' from public.hr_leave_requests where id='13690000-0000-4000-8000-000000000033'),'new manager rejection retains note');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_reject($$select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000031','cancelled')$$,'Only pending');
select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000034','2090-01-04','Rejection freed quota');
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000002","role":"authenticated"}',true);
select pg_temp.hr_check((select count(*)=0 from public.hr_leave_requests),'missing session assurance hides requests');
select pg_temp.hr_reject($$select public.hr_transition_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000034','cancelled')$$,'HR access');
reset role;
delete from public.user_roles where org_id='13690000-0000-4000-8000-000000000010' and user_id='13690000-0000-4000-8000-000000000002';
set local role authenticated;
select set_config('request.jwt.claims','{"sub":"13690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select count(*)=0 from public.hr_leave_requests),'missing HR module hides own leave');
select pg_temp.hr_reject($$select public.hr_submit_leave('13690000-0000-4000-8000-000000000010','13690000-0000-4000-8000-000000000034','2090-01-04','No module')$$,'HR access');
reset role;
select pg_temp.hr_reject($$delete from public.memberships where org_id='13690000-0000-4000-8000-000000000010' and user_id='13690000-0000-4000-8000-000000000002'$$,'foreign key');
select pg_temp.hr_check(not exists(select 1 from public.audit_log where entity='hr_leave_request' and summary like '%Synthetic%'),'audit summaries omit leave reasons');
delete from public.organizations where id='13690000-0000-4000-8000-000000000010';
select pg_temp.hr_check((select count(*)=0 from public.hr_leave_requests),'whole workspace deletion cleans leave history');
rollback;
