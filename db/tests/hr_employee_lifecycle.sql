begin;
create function pg_temp.employee_check(ok boolean, label text) returns void language plpgsql as $$
begin if not coalesce(ok,false) then raise exception 'FAILED: %',label; end if; end; $$;
create function pg_temp.employee_fail(statement text, needle text, label text) returns void language plpgsql as $$
begin execute statement; raise exception 'EXPECTED FAILURE: %',label;
exception when others then
  if sqlerrm='EXPECTED FAILURE: '||label or position(needle in sqlerrm)=0 then raise exception 'WRONG ERROR for %: %',label,sqlerrm; end if;
end; $$;
create function pg_temp.employee_as(actor text, assurance text default 'aal2') returns void language plpgsql as $$
begin
  execute 'reset role';
  if actor is null then
    perform set_config('request.jwt.claims','{"role":"anon"}',true);
    execute 'set local role anon';
  else
    perform set_config('request.jwt.claims',json_build_object('sub',actor,'aal',assurance,'role','authenticated')::text,true);
    execute 'set local role authenticated';
  end if;
end; $$;
grant execute on function pg_temp.employee_check(boolean,text),pg_temp.employee_fail(text,text,text) to authenticated,anon,service_role;

insert into auth.users(id) values
  ('31900000-0000-4000-8000-000000000001'),
  ('31900000-0000-4000-8000-000000000002'),
  ('31900000-0000-4000-8000-000000000003'),
  ('31900000-0000-4000-8000-000000000004'),
  ('31900000-0000-4000-8000-000000000005');
insert into public.organizations(id,name,slug) values
  ('31900000-0000-4000-8000-000000000010','Synthetic HR Alpha','synthetic-hr-alpha'),
  ('31900000-0000-4000-8000-000000000020','Synthetic HR Beta','synthetic-hr-beta');
insert into public.memberships(org_id,user_id,role) values
  ('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000001','owner'),
  ('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000002','admin'),
  ('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000003','accountant'),
  ('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000004','member'),
  ('31900000-0000-4000-8000-000000000020','31900000-0000-4000-8000-000000000005','owner');



insert into auth.users(id) values('31900000-0000-4000-8000-000000000006');
insert into public.memberships(org_id,user_id,role) values('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000006','admin');

select pg_temp.employee_check(not has_function_privilege('authenticated','public.hr_process_employee_records()','EXECUTE'),'scheduler is service only');
select pg_temp.employee_check(not has_table_privilege('service_role','public.hr_employee_documents','SELECT'),'worker cannot read raw table');
select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','profile','{"employee_id":"31900000-0000-4000-8000-000000000101","employee_code":"FAKE-001","full_name":"Synthetic Unenrolled","hire_date":"2020-01-01"}');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','save',jsonb_build_object('employee_id','31900000-0000-4000-8000-000000000101','position','Synthetic position','department','Synthetic department','probation_end',timezone('Asia/Bangkok',now())::date+3,'contract_end',timezone('Asia/Bangkok',now())::date+30));
select pg_temp.employee_check((public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')->'total')='1','onboarding without insured number succeeds');
select pg_temp.employee_fail($$select public.hr_record_ssf_monthly_wage('31900000-0000-4000-8000-000000000010','2090-01','31900000-0000-4000-8000-000000000101',10000)$$,'enrollment required','wages require enrollment');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','profile',jsonb_build_object('employee_id',gen_random_uuid(),'employee_code','FAKE-'||i,'full_name','Synthetic Employee '||i,'hire_date','2020-01-01')) from generate_series(2,27) i;
select pg_temp.employee_check(jsonb_array_length(public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')->'employees')=25,'employee page bounded');
select pg_temp.employee_check(jsonb_array_length(public.hr_employee_command('31900000-0000-4000-8000-000000000010','list','{"page":1}')->'employees')=2,'next employee page complete');
select pg_temp.employee_check(jsonb_array_length(public.hr_employee_command('31900000-0000-4000-8000-000000000010','list','{"page":1}')->'reminders')=2,'reminders independent of employee page');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list','{"page":-1}')$$,'Invalid page','negative SQL pages rejected');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','attach',jsonb_build_object('employee_id','31900000-0000-4000-8000-000000000101','id',('31900000-0000-4000-8000-'||lpad(i::text,12,'0'))::uuid,'erase_after','2092-01-01','metadata','p1.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ','ciphertext','p2.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ')) from generate_series(201,212) i;
select pg_temp.employee_check(jsonb_array_length(public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')->'documents')=10,'document page bounded independently');
select pg_temp.employee_check(jsonb_array_length(public.hr_employee_command('31900000-0000-4000-8000-000000000010','list','{"doc_page":1}')->'documents')=2,'next document page complete');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','attach',jsonb_build_object('employee_id','31900000-0000-4000-8000-000000000101','id','31900000-0000-4000-8000-000000000213','previous_id','31900000-0000-4000-8000-000000000201','erase_after','2092-01-01','metadata','p1.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ','ciphertext','p2.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ'));
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','attach',jsonb_build_object('employee_id','31900000-0000-4000-8000-000000000101','id',gen_random_uuid(),'previous_id','31900000-0000-4000-8000-000000000201','erase_after','2092-01-01','metadata','p1.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ','ciphertext','p2.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ'))$$,'unique constraint','concurrent version forks prevented');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','document_policy','{"id":"31900000-0000-4000-8000-000000000201","erase_after":"2020-01-01","legal_hold":true,"review_ref":"SYNTHETIC-HOLD"}');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','delete_document','{"id":"31900000-0000-4000-8000-000000000201","confirmed":true,"review_ref":"SYNTHETIC-DELETE"}')$$,'held','held files cannot be erased');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','document_policy','{"id":"31900000-0000-4000-8000-000000000202","erase_after":"2020-01-01","legal_hold":false,"review_ref":"SYNTHETIC-EXPIRY"}');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','document','{"id":"31900000-0000-4000-8000-000000000202"}')$$,'unavailable','expired payload blocked before scheduled purge');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','delete_document','{"id":"31900000-0000-4000-8000-000000000203","confirmed":true,"review_ref":"SYNTHETIC-DELETE"}');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','document','{"id":"31900000-0000-4000-8000-000000000203"}')$$,'unavailable','erased payload unavailable');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','settings','{"enabled":true,"lead_days":3}');
select public.set_member_active('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000006',false);
select pg_temp.employee_as('31900000-0000-4000-8000-000000000002');
insert into public.notification_preferences(org_id,user_id,event,in_app) values('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000002','hr_employee_due',false);
reset role;
set local role service_role;
select set_config('test.scan',public.hr_process_employee_records()::text,true);
select pg_temp.employee_check(current_setting('test.scan')::jsonb='{"sent":1,"erased":1}'::jsonb,'scheduled scan respects lead time and preferences and purges expiry');
select pg_temp.employee_check(public.hr_process_employee_records()='{"sent":0,"erased":0}'::jsonb,'job retries are idempotent');
reset role;
select pg_temp.employee_check((select ciphertext is null and metadata is null and erased_at is not null from public.hr_employee_documents where id='31900000-0000-4000-8000-000000000202'),'scheduled erasure removes bytes and filename');
select pg_temp.employee_check((select ciphertext is not null from public.hr_employee_documents where id='31900000-0000-4000-8000-000000000201'),'scheduled erasure preserves hold');
select pg_temp.employee_check(not exists(select 1 from private.hr_employee_reminder_deliveries where recipient_id='31900000-0000-4000-8000-000000000006'),'deactivated admins are not marked delivered');
select pg_temp.employee_check(not exists(select 1 from public.notifications where recipient_id='31900000-0000-4000-8000-000000000006' and event='hr_employee_due'),'deactivated admins receive no reminders');
select pg_temp.employee_check((select count(*)=1 from public.notifications where event='hr_employee_due'),'only authorized opted-in recipient notified');
select pg_temp.employee_check(not exists(select 1 from public.notifications where event='hr_employee_due' and (message like '%Synthetic%' or message like '%31900000%' or message like '%2020%')),'generic feed does not disclose personnel details');

select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select set_config('test.request',public.dsr_command('31900000-0000-4000-8000-000000000010','create','{"type":"access","receivedOn":"2026-01-01","channel":"Synthetic request","subject":{"name":"Synthetic Unenrolled","employeeId":"31900000-0000-4000-8000-000000000101"}}')->>'id',true);
select pg_temp.employee_fail($$select public.dsr_command('31900000-0000-4000-8000-000000000010','export',jsonb_build_object('id',current_setting('test.request')))$$,'Verified identity','unverified HR export denied');
select public.dsr_command('31900000-0000-4000-8000-000000000010','verify',jsonb_build_object('id',current_setting('test.request'),'method','Synthetic verification','status','verified'));
select pg_temp.employee_check((public.dsr_command('31900000-0000-4000-8000-000000000010','export',jsonb_build_object('id',current_setting('test.request')))->'modules'->'hr_employees'->0->>'id')='31900000-0000-4000-8000-000000000101','accountless employee exported by exact identity');
select pg_temp.employee_check(jsonb_array_length(public.dsr_command('31900000-0000-4000-8000-000000000010','export',jsonb_build_object('id',current_setting('test.request')))->'modules'->'contacts')=0,'HR-only identifier cannot export name matches in other modules');
select pg_temp.employee_fail($$select public.dsr_command('31900000-0000-4000-8000-000000000010','erase',jsonb_build_object('id',current_setting('test.request'),'confirmed',true))$$,'erasure request','access request cannot erase');
select public.set_data_access_log_scope('31900000-0000-4000-8000-000000000010','all');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list');
reset role;
select pg_temp.employee_check(exists(select 1 from public.security_events where org_id='31900000-0000-4000-8000-000000000010' and source='data_access' and target_type='employee' and target_id='31900000-0000-4000-8000-000000000101' and event='record_viewed'),'personnel views reach shared access log');
select pg_temp.employee_check(exists(select 1 from public.security_events where org_id='31900000-0000-4000-8000-000000000010' and source='data_access' and target_type='employee' and event='records_exported'),'employee exports reach shared access log');
create function pg_temp.deny_employee_access_log() returns trigger language plpgsql as $$ begin if new.source='data_access' then raise exception 'Synthetic access log unavailable'; end if; return new; end; $$;
create trigger deny_employee_access_log before insert on public.security_events for each row execute function pg_temp.deny_employee_access_log();
select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')$$,'access log unavailable','personnel page fails closed on access log failure');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','document','{"id":"31900000-0000-4000-8000-000000000201"}')$$,'access log unavailable','document fails closed on access log failure');
select pg_temp.employee_fail($$select public.dsr_command('31900000-0000-4000-8000-000000000010','export',jsonb_build_object('id',current_setting('test.request')))$$,'access log unavailable','DSR export fails closed on access log failure');
reset role;
drop trigger deny_employee_access_log on public.security_events;
select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select set_config('test.erase',public.dsr_command('31900000-0000-4000-8000-000000000010','create','{"type":"erasure","receivedOn":"2026-01-01","channel":"Synthetic request","subject":{"name":"Synthetic Unenrolled","employeeId":"31900000-0000-4000-8000-000000000101"}}')->>'id',true);
select public.dsr_command('31900000-0000-4000-8000-000000000010','verify',jsonb_build_object('id',current_setting('test.erase'),'method','Synthetic verification','status','verified'));
select set_config('test.result',public.dsr_command('31900000-0000-4000-8000-000000000010','erase',jsonb_build_object('id',current_setting('test.erase'),'confirmed',true))::text,true);
select pg_temp.employee_check(public.dsr_command('31900000-0000-4000-8000-000000000010','erase',jsonb_build_object('id',current_setting('test.erase'),'confirmed',true))=current_setting('test.result')::jsonb,'DSR erasure retry preserves exact report');
reset role;
select pg_temp.employee_check((select count(*)=1 from public.hr_employee_documents where employee_id='31900000-0000-4000-8000-000000000101' and erased_at is null),'DSR erases all unheld versions and retains held version');
select pg_temp.employee_check(exists(select 1 from public.hr_ssf_employees where id='31900000-0000-4000-8000-000000000101'),'DSR preserves shared employment identity');
delete from public.user_roles where org_id='31900000-0000-4000-8000-000000000010' and user_id='31900000-0000-4000-8000-000000000001';
select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select pg_temp.employee_fail($$select public.dsr_command('31900000-0000-4000-8000-000000000010','export',jsonb_build_object('id',current_setting('test.request')))$$,'administrator','HR module revocation prevents DSR bypass');
select pg_temp.employee_check(not exists(select 1 from public.notifications where event='hr_employee_due'),'revoked HR cannot read old reminder feed');
select pg_temp.employee_as('31900000-0000-4000-8000-000000000003');
select pg_temp.employee_check(not exists(select 1 from public.hr_ssf_employees where id='31900000-0000-4000-8000-000000000101'),'accountant cannot read unenrolled personnel through SSF');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','profile','{}')$$,'administrator','accountant cannot onboard');
select pg_temp.employee_as('31900000-0000-4000-8000-000000000005');
select pg_temp.employee_fail($$select public.dsr_command('31900000-0000-4000-8000-000000000020','create','{"type":"access","receivedOn":"2026-01-01","channel":"Synthetic request","subject":{"name":"Synthetic Unenrolled","employeeId":"31900000-0000-4000-8000-000000000101"}}')$$,'unavailable','cross-workspace employee cannot be bound to request');
rollback;
