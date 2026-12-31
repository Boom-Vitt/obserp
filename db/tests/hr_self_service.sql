-- Synthetic data only. Run against a disposable database with every migration applied.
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
 ('23690000-0000-4000-8000-000000000001'),('23690000-0000-4000-8000-000000000002'),('23690000-0000-4000-8000-000000000003'),('23690000-0000-4000-8000-000000000004'),('23690000-0000-4000-8000-000000000005');
insert into public.organizations(id,name,slug) values
 ('23690000-0000-4000-8000-000000000010','Synthetic HR A','synthetic-hr-a'),('23690000-0000-4000-8000-000000000020','Synthetic HR B','synthetic-hr-b');
insert into public.memberships(org_id,user_id,role) values
 ('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000001','owner'),('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000002','member'),('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000003','member'),('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000004','member'),('23690000-0000-4000-8000-000000000020','23690000-0000-4000-8000-000000000005','owner');
-- 20261231098820: plain members no longer hold HR; the staff here work in the HR module through the hr role.
insert into public.user_roles(org_id,user_id,role_key) select org_id,user_id,'hr' from public.memberships where org_id='23690000-0000-4000-8000-000000000010' and role='member';
-- The employee record limits requests to 2090-01-05 through 2090-11-30.
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,termination_date,termination_reason)
 values('23690000-0000-4000-8000-000000000051','23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000002','E-001','Synthetic Employee','0000000000013','2090-01-05','2090-11-30','resigned');
set local role authenticated;
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select public.hr_set_leave_allowance('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000002',2090,'23690000-0000-4000-8000-000000000003',5);
select public.hr_save_setup('23690000-0000-4000-8000-000000000010','overtime_window','23690000-0000-4000-8000-000000000041','{"name":"Synthetic release week","starts_on":"2090-03-01","ends_on":"2090-03-07","max_minutes":180}');
select public.hr_save_setup('23690000-0000-4000-8000-000000000010','benefit_type','23690000-0000-4000-8000-000000000042','{"name":"Synthetic wellness","annual_limit_satang":500000}');
select public.hr_save_setup('23690000-0000-4000-8000-000000000010','policy','23690000-0000-4000-8000-000000000043','{"title":"Synthetic leave rule","body":"Ask one week ahead.","effective_on":"2090-01-01"}');
select pg_temp.hr_reject($$select public.hr_save_setup('23690000-0000-4000-8000-000000000010','payroll','23690000-0000-4000-8000-000000000041','{}')$$,'Invalid HR setup');
select pg_temp.hr_reject($$select public.hr_save_setup('23690000-0000-4000-8000-000000000010','overtime_window','23690000-0000-4000-8000-000000000044','{"name":"Reversed","starts_on":"2090-03-07","ends_on":"2090-03-01","max_minutes":60}')$$,'check constraint');
select pg_temp.hr_check((not has_table_privilege('authenticated','public.hr_overtime_windows','INSERT,UPDATE,DELETE')),'no direct writes to hr_overtime_windows');
select pg_temp.hr_check((not has_table_privilege('authenticated','public.hr_overtime_requests','INSERT,UPDATE,DELETE')),'no direct writes to hr_overtime_requests');
select pg_temp.hr_check((not has_table_privilege('authenticated','public.hr_benefit_types','INSERT,UPDATE,DELETE')),'no direct writes to hr_benefit_types');
select pg_temp.hr_check((not has_table_privilege('authenticated','public.hr_benefit_claims','INSERT,UPDATE,DELETE')),'no direct writes to hr_benefit_claims');
select pg_temp.hr_check((not has_table_privilege('authenticated','public.hr_benefit_receipts','INSERT,UPDATE,DELETE')),'no direct writes to hr_benefit_receipts');
select pg_temp.hr_check((not has_table_privilege('authenticated','public.hr_policies','INSERT,UPDATE,DELETE')),'no direct writes to hr_policies');
select pg_temp.hr_check((not has_table_privilege('authenticated','public.hr_benefit_receipts','SELECT')),'receipts are not readable directly');
select pg_temp.hr_check((not has_function_privilege('anon','public.hr_submit_overtime(uuid,uuid,uuid,date,integer,text)','EXECUTE')),'anon cannot run hr_submit_overtime');
select pg_temp.hr_check((not has_function_privilege('anon','public.hr_benefit_receipt(uuid,uuid)','EXECUTE')),'anon cannot run hr_benefit_receipt');
select pg_temp.hr_check((not has_function_privilege('anon','public.hr_transition_request(uuid,text,uuid,text,text)','EXECUTE')),'anon cannot run hr_transition_request');
select pg_temp.hr_check((not has_function_privilege('anon','public.hr_approved_overtime(uuid,date)','EXECUTE')),'anon cannot run hr_approved_overtime');
select pg_temp.hr_check((not has_function_privilege('anon','public.hr_save_setup(uuid,text,uuid,jsonb)','EXECUTE')),'anon cannot run hr_save_setup');
select pg_temp.hr_check((not has_function_privilege('anon','public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid)','EXECUTE')),'anon cannot run hr_submit_leave');
select pg_temp.hr_check((not has_function_privilege('service_role','public.hr_submit_overtime(uuid,uuid,uuid,date,integer,text)','EXECUTE')),'service_role cannot run hr_submit_overtime');
select pg_temp.hr_check((not has_function_privilege('service_role','public.hr_benefit_receipt(uuid,uuid)','EXECUTE')),'service_role cannot run hr_benefit_receipt');
select pg_temp.hr_check((not has_function_privilege('service_role','public.hr_transition_request(uuid,text,uuid,text,text)','EXECUTE')),'service_role cannot run hr_transition_request');
select pg_temp.hr_check((not has_function_privilege('service_role','public.hr_approved_overtime(uuid,date)','EXECUTE')),'service_role cannot run hr_approved_overtime');
select pg_temp.hr_check((not has_function_privilege('service_role','public.hr_save_setup(uuid,text,uuid,jsonb)','EXECUTE')),'service_role cannot run hr_save_setup');
select pg_temp.hr_check((not has_function_privilege('service_role','public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid)','EXECUTE')),'service_role cannot run hr_submit_leave');

-- Leave ranges and half days, counted in half days against a quota of five days.
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_reject($$select public.hr_save_setup('23690000-0000-4000-8000-000000000010','policy','23690000-0000-4000-8000-000000000045','{"title":"Member","body":"Member","effective_on":"2090-01-01"}')$$,'administrator');
select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000011','2090-02-02','Synthetic trip','2090-02-04');
select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000011','2090-02-02','Synthetic trip','2090-02-04');
select pg_temp.hr_check((select count(*)=1 and min(extra_days)=2 from public.hr_leave_requests),'a three-day range is one request and a retry reserves once');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000011','2090-02-02','Synthetic trip','2090-02-05')$$,'retry conflict');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000012','2090-02-04','Overlap')$$,'overlap');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000012','2090-02-01','Overlap','2090-02-02')$$,'overlap');
select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000012','2090-02-10','Synthetic half day',null,true);
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000013','2090-02-12','Half range','2090-02-13',true)$$,'Invalid leave');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000013','2090-11-29','Cross year','2091-01-01')$$,'Invalid leave');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000013','2090-02-13','Reversed','2090-02-12')$$,'Invalid leave');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000013','2090-02-20','Too long','2090-02-21')$$,'No leave quota');
select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000013','2090-02-20','Synthetic day');
select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000014','2090-02-23','Synthetic last half',null,true);
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000015','2090-02-24','Over quota',null,true)$$,'No leave quota');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000015','2090-01-02','Before hire')$$,'employment period');
select pg_temp.hr_reject($$select public.hr_submit_leave('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000015','2090-11-29','Past termination','2090-12-01')$$,'employment period');
select pg_temp.hr_check((select private_reserved=10 from (select coalesce(sum(case when half_day then 1 else 2*(extra_days+1) end),0) private_reserved from public.hr_leave_requests where status='pending') s),'five days are reserved as ten half days');
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_reject($$select public.hr_set_leave_allowance('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000002',2090,'23690000-0000-4000-8000-000000000003',4)$$,'below reserved');

-- Overtime inside an open window.
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000021','23690000-0000-4000-8000-000000000041','2090-03-02',120,'Synthetic release work');
select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000021','23690000-0000-4000-8000-000000000041','2090-03-02',120,'Synthetic release work');
select pg_temp.hr_check((select count(*)=1 from public.hr_overtime_requests),'an overtime retry creates one request');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000021','23690000-0000-4000-8000-000000000041','2090-03-02',121,'Synthetic release work')$$,'retry conflict');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000022','23690000-0000-4000-8000-000000000041','2090-03-08',60,'Synthetic release work')$$,'outside the overtime window');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000022','23690000-0000-4000-8000-000000000041','2090-03-03',181,'Synthetic release work')$$,'window limit');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000022','23690000-0000-4000-8000-000000000041','2090-03-03',0,'Synthetic release work')$$,'window limit');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000022','23690000-0000-4000-8000-000000000041','2090-03-02',60,'Synthetic release work')$$,'unique constraint');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000022','23690000-0000-4000-8000-000000000049','2090-03-03',60,'Synthetic release work')$$,'outside the overtime window');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000022','23690000-0000-4000-8000-000000000041','2091-03-03',60,'Synthetic release work')$$,'assign your manager');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000021','approved')$$,'assigned manager');

-- Benefit claims with an encrypted receipt and a yearly limit of 5,000.00.
select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031','23690000-0000-4000-8000-000000000042','2090-03-03',300000,'Synthetic glasses','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031','23690000-0000-4000-8000-000000000042','2090-03-03',300000,'Synthetic glasses','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
select pg_temp.hr_reject($$select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031','23690000-0000-4000-8000-000000000042','2090-03-03',300001,'Synthetic glasses','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')$$,'retry conflict');
select pg_temp.hr_reject($$select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031','23690000-0000-4000-8000-000000000042','2090-03-03',300000,'Synthetic glasses','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb')$$,'retry conflict');
select pg_temp.hr_reject($$select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000032','23690000-0000-4000-8000-000000000042','2090-03-04',1,'Synthetic glasses','plaintext receipt name','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')$$,'check constraint');
select pg_temp.hr_check((select count(*)=1 from public.hr_benefit_claims),'a claim without a valid encrypted receipt is not stored');
select pg_temp.hr_reject($$select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000032','23690000-0000-4000-8000-000000000042','2090-03-04',200001,'Synthetic glasses','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')$$,'limit exceeded');
select pg_temp.hr_reject($$select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000032','23690000-0000-4000-8000-000000000042','2090-01-02',1,'Synthetic glasses','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')$$,'employment period');
select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000032','23690000-0000-4000-8000-000000000042','2090-03-04',200000,'Synthetic checkup','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000032','cancelled');
select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000033','23690000-0000-4000-8000-000000000042','2090-03-05',200000,'Synthetic checkup again','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
select pg_temp.hr_check((select public.hr_benefit_receipt('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031')->>'ciphertext'='p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj'),'the employee reads their own receipt');
select pg_temp.hr_reject($$select count(*) from public.hr_benefit_receipts$$,'permission denied');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000031','paid')$$,'administrator');

-- Another member sees the shared setup but no requests, claims or receipts.
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000004","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_windows)=1 and (select count(*) from public.hr_benefit_types)=1 and (select count(*) from public.hr_policies)=1),'members read windows, benefit types and policies');
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_requests)=0 and (select count(*) from public.hr_benefit_claims)=0),'an unrelated member sees no requests or claims');
select pg_temp.hr_reject($$select public.hr_benefit_receipt('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031')$$,'Receipt unavailable');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000021','approved')$$,'assigned manager');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000031','rejected','Not mine')$$,'assigned manager');
select pg_temp.hr_check((select count(*)=0 from public.hr_approved_overtime('23690000-0000-4000-8000-000000000010','2090-03-01')),'approved overtime needs payroll access');
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000005","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_windows)=0 and (select count(*) from public.hr_policies)=0 and (select count(*) from public.hr_benefit_claims)=0),'another workspace sees nothing');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000023','23690000-0000-4000-8000-000000000041','2090-03-04',60,'Synthetic release work')$$,'HR access');
select pg_temp.hr_reject($$select public.hr_benefit_receipt('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031')$$,'HR access');
select pg_temp.hr_reject($$select public.hr_save_setup('23690000-0000-4000-8000-000000000010','policy','23690000-0000-4000-8000-000000000043','{"title":"Foreign","body":"Foreign","effective_on":"2090-01-01"}')$$,'administrator');

-- The assigned manager decides. An administrator who is not the manager cannot.
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000003","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_requests)=1 and (select count(*) from public.hr_benefit_claims)=3),'the assigned manager sees the team history');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000021','rejected',' ')$$,'Rejection note');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000021','approved');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000021','approved');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000031','approved');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000033','rejected','Synthetic receipt unreadable');
select pg_temp.hr_check((select public.hr_benefit_receipt('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031')->>'metadata'='p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj'),'the assigned manager reads the receipt');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000031','paid')$$,'administrator');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000021','paid')$$,'Invalid HR transition');
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000021','cancelled')$$,'no longer open');
select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000034','23690000-0000-4000-8000-000000000042','2090-03-06',200000,'Rejection freed the limit','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000034','approved')$$,'assigned manager');
select pg_temp.hr_check((select (select minutes from public.hr_approved_overtime('23690000-0000-4000-8000-000000000010','2090-03-15') where employee_id='23690000-0000-4000-8000-000000000002')=120 and not exists(select 1 from public.hr_approved_overtime('23690000-0000-4000-8000-000000000010','2090-04-01'))),'payroll reads approved overtime of the month only');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000034','paid')$$,'no longer open');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000031','paid');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000031','paid');
select pg_temp.hr_check((select status='paid' and paid_at is not null and decided_by='23690000-0000-4000-8000-000000000003' from public.hr_benefit_claims where id='23690000-0000-4000-8000-000000000031'),'payment keeps the approving manager');
select public.hr_save_setup('23690000-0000-4000-8000-000000000010','benefit_type','23690000-0000-4000-8000-000000000042','{"name":"Synthetic wellness","annual_limit_satang":500000,"active":false}');
select public.hr_save_setup('23690000-0000-4000-8000-000000000010','delete_policy','23690000-0000-4000-8000-000000000043','{}');
select pg_temp.hr_reject($$select public.hr_save_setup('23690000-0000-4000-8000-000000000010','delete_policy','23690000-0000-4000-8000-000000000043','{}')$$,'policy unavailable');
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_reject($$select public.hr_submit_benefit_claim('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000035','23690000-0000-4000-8000-000000000042','2090-03-07',1,'Synthetic glasses','p1.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','p2.1.AAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAA.c3ludGhldGlj','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')$$,'Benefit type unavailable');
select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000024','23690000-0000-4000-8000-000000000041','2090-03-03',60,'Synthetic follow-up');

-- A manager change moves pending reviews at once.
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select public.hr_set_leave_allowance('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000002',2090,'23690000-0000-4000-8000-000000000004',5);
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000003","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_requests)=0 and (select count(*) from public.hr_benefit_claims)=0),'the former manager loses visibility');
select pg_temp.hr_reject($$select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000024','approved')$$,'assigned manager');
select pg_temp.hr_reject($$select public.hr_benefit_receipt('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031')$$,'Receipt unavailable');
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000004","aal":"aal2","role":"authenticated"}',true);
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','overtime','23690000-0000-4000-8000-000000000024','rejected','Synthetic not planned');
select public.hr_transition_request('23690000-0000-4000-8000-000000000010','benefit','23690000-0000-4000-8000-000000000034','approved');

-- Session assurance and the HR module are required for every read and command.
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000002","role":"authenticated"}',true);
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_requests)=0 and (select count(*) from public.hr_benefit_claims)=0 and (select count(*) from public.hr_policies)=0),'a session without assurance sees nothing');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000025','23690000-0000-4000-8000-000000000041','2090-03-04',60,'Synthetic release work')$$,'HR access');
reset role;
delete from public.user_roles where org_id='23690000-0000-4000-8000-000000000010' and user_id='23690000-0000-4000-8000-000000000002';
set local role authenticated;
select set_config('request.jwt.claims','{"sub":"23690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_requests)=0 and (select count(*) from public.hr_benefit_claims)=0 and (select count(*) from public.hr_overtime_windows)=0),'without the HR module own requests are hidden');
select pg_temp.hr_reject($$select public.hr_submit_overtime('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000025','23690000-0000-4000-8000-000000000041','2090-03-04',60,'Synthetic release work')$$,'HR access');
select pg_temp.hr_reject($$select public.hr_benefit_receipt('23690000-0000-4000-8000-000000000010','23690000-0000-4000-8000-000000000031')$$,'HR access');
reset role;
select pg_temp.hr_check((not exists(select 1 from public.audit_log where entity in ('hr_overtime_request','hr_benefit_claim','hr_leave_request','hr_policy') and summary ~ 'Synthetic|glasses|checkup')),'audit summaries omit reasons and descriptions');
select pg_temp.hr_check((select count(*)=2 from public.audit_log where org_id='23690000-0000-4000-8000-000000000010' and entity='hr_benefit_claim' and action='read'),'each released receipt is audited once');
select pg_temp.hr_check((select count(*)=6 from private.guardrail_table_rules where table_name in ('hr_overtime_windows','hr_overtime_requests','hr_benefit_types','hr_benefit_claims','hr_benefit_receipts','hr_policies')),'every new table has a reviewed guardrail rule');
select pg_temp.hr_check((select count(*)=0 from pg_catalog.pg_attribute a join pg_catalog.pg_class c on c.oid=a.attrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace where n.nspname='public' and c.relname in ('hr_leave_requests','hr_overtime_windows','hr_overtime_requests','hr_benefit_types','hr_benefit_claims','hr_benefit_receipts','hr_policies') and a.attnum>0 and not a.attisdropped and not exists(select 1 from public.privacy_classification p where p.table_name=c.relname and p.column_name=a.attname)),'every column is in the privacy classification registry');
delete from public.organizations where id='23690000-0000-4000-8000-000000000010';
select pg_temp.hr_check((select (select count(*) from public.hr_overtime_requests)=0 and (select count(*) from public.hr_benefit_claims)=0 and (select count(*) from public.hr_benefit_receipts)=0 and (select count(*) from public.hr_overtime_windows)=0 and (select count(*) from public.hr_benefit_types)=0),'whole workspace deletion removes HR self-service data');
rollback;
