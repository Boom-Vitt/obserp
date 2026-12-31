begin;

create function pg_temp.ssf_fixture_employee(
  p_org_id uuid,p_id uuid,p_employee_code text,p_full_name text,p_ssf_number text,p_hire_date date,
  p_member_id uuid default null,p_title_prefix text default null,p_termination_date date default null,
  p_termination_reason text default null,p_hospital_note text default null
) returns uuid language plpgsql security definer set search_path='' as $$
begin
  if to_regprocedure('public.hr_save_ssf_employee(uuid,uuid,jsonb)') is null then
    return public.hr_upsert_ssf_employee(p_org_id,p_id,p_employee_code,p_full_name,p_ssf_number,p_hire_date,p_member_id,p_title_prefix,p_termination_date,p_termination_reason,p_hospital_note);
  end if;
  return public.hr_save_ssf_employee(p_org_id,auth.uid(),jsonb_build_object(
    'id',p_id,'employee_code',p_employee_code,'full_name',p_full_name,'hire_date',p_hire_date,'member_id',p_member_id,
    'title_prefix',p_title_prefix,'termination_date',p_termination_date,'termination_reason',p_termination_reason,'hospital_note',p_hospital_note,
    'ssf_number','xxxxxxxxxx'||right(p_ssf_number,3),
    'ssf_ciphertext','p1.1.'||repeat('A',16)||'.'||repeat('B',22)||'.'||repeat('C',20),
    'ssf_lookup',repeat('a',64)||'.'||lpad(p_ssf_number,64,'0')));
end $$;
grant execute on function pg_temp.ssf_fixture_employee(uuid,uuid,text,text,text,date,uuid,text,date,text,text) to authenticated;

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
grant execute on function pg_temp.employee_check(boolean,text),pg_temp.employee_fail(text,text,text) to authenticated,anon;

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


select pg_temp.employee_check(not has_table_privilege('authenticated','public.hr_employee_records','SELECT,INSERT,UPDATE,DELETE'),'records are RPC only');
select pg_temp.employee_check(not has_table_privilege('authenticated','public.hr_employee_documents','SELECT,INSERT,UPDATE,DELETE'),'documents are RPC only');
select pg_temp.employee_check(not has_function_privilege('anon','public.hr_employee_command(uuid,text,jsonb)','EXECUTE'),'anon cannot execute');
select pg_temp.employee_check(not has_function_privilege('service_role','public.hr_employee_command(uuid,text,jsonb)','EXECUTE'),'service role cannot execute');
select pg_temp.employee_check((select count(*)=2 from public.privacy_classification where table_name='hr_employee_documents' and column_name in ('metadata','ciphertext') and protection='application_encrypted'),'encrypted fields catalogued');

select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select pg_temp.ssf_fixture_employee('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000101','FAKE-001','Synthetic Employee','0000000000001','2090-01-01');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','save','{"employee_id":"31900000-0000-4000-8000-000000000101","position":"Synthetic position","department":"Synthetic department","probation_end":"2090-04-01","contract_end":"2091-01-01"}');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','save','{"employee_id":"31900000-0000-4000-8000-000000000101","position":"Synthetic","department":"Synthetic","probation_end":"2089-12-31"}')$$,'precede hire','reject date before hire');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','save','{"employee_id":"31900000-0000-4000-8000-000000000101","position":"Synthetic","department":"Synthetic","probation_end":"2091-06-01","contract_end":"2091-01-01"}')$$,'check constraint','reject reversed dates');
select pg_temp.employee_fail($$select pg_temp.ssf_fixture_employee('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000101','FAKE-001','Synthetic Employee','0000000000001','2090-06-01')$$,'cannot follow contract','hire update preserves contract bounds');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','save','{"employee_id":"31900000-0000-4000-8000-000000000101","position":"Synthetic","department":"Synthetic","contract_end":"infinity"}')$$,'check constraint','reject infinity');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','attach','{"employee_id":"31900000-0000-4000-8000-000000000101","id":"31900000-0000-4000-8000-000000000201","erase_after":"2092-01-01","metadata":"plaintext","ciphertext":"plaintext"}')$$,'check constraint','reject plaintext documents');
select public.hr_employee_command('31900000-0000-4000-8000-000000000010','attach',jsonb_build_object('employee_id','31900000-0000-4000-8000-000000000101','id','31900000-0000-4000-8000-000000000201','erase_after','2092-01-01','metadata','p1.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ','ciphertext','p2.1.'||repeat('a',16)||'.'||repeat('b',22)||'.YQ'));

select pg_temp.employee_as('31900000-0000-4000-8000-000000000002');
select pg_temp.employee_check((public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')->'employees'->0->>'position')='Synthetic position','admin reads existing employee extension');
select pg_temp.employee_check(not (public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')->'employees'->0 ? 'ssf_number'),'HR list excludes insured number');
select pg_temp.employee_check(not (public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')->'documents'->0 ? 'metadata'),'list masks filename and ciphertext');
select pg_temp.employee_check((public.hr_employee_command('31900000-0000-4000-8000-000000000010','document','{"id":"31900000-0000-4000-8000-000000000201"}')->>'ciphertext') like 'p2.%','admin retrieves encrypted document');
select pg_temp.employee_fail($$select * from public.hr_employee_documents$$,'permission denied','no unaudited direct document reads');

select pg_temp.employee_as('31900000-0000-4000-8000-000000000003');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')$$,'administrator','accountant cannot read');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','document','{"id":"31900000-0000-4000-8000-000000000201"}')$$,'administrator','accountant cannot download');
select pg_temp.employee_as('31900000-0000-4000-8000-000000000004');
select pg_temp.employee_fail($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values('31900000-0000-4000-8000-000000000010','31900000-0000-4000-8000-000000000004','hr_employee_document','read','Synthetic forged read')$$,'row-level security','member cannot forge HR read events');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')$$,'administrator','member cannot read');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','save','{}')$$,'administrator','member cannot save');
select pg_temp.employee_as('31900000-0000-4000-8000-000000000005');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')$$,'administrator','foreign owner cannot read workspace');
select pg_temp.employee_check(jsonb_array_length(public.hr_employee_command('31900000-0000-4000-8000-000000000020','list')->'employees')=0,'foreign owner sees own empty list');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000020','document','{"id":"31900000-0000-4000-8000-000000000201"}')$$,'unavailable','foreign document hidden');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000020','check_employee','{"employee_id":"31900000-0000-4000-8000-000000000101"}')$$,'unavailable','foreign parent hidden');

-- The staff list's narrow read (owner decision 2026-12-07): department and position only, for staff the caller may list,
-- and no audit or PDPA access row.
reset role;
select pg_temp.employee_check(pg_get_function_result('public.hr_staff_roles(uuid)'::regprocedure)='TABLE(employee_id uuid, department text, "position" text)','staff roles return department and position only');
select pg_temp.employee_check(not has_function_privilege('anon','public.hr_staff_roles(uuid)','EXECUTE') and not has_function_privilege('service_role','public.hr_staff_roles(uuid)','EXECUTE'),'staff roles are for signed-in members only');
create temp table staff_roles_logs as select (select count(*) from public.audit_log) as audits,(select count(*) from public.security_events) as events;
select pg_temp.employee_as('31900000-0000-4000-8000-000000000003');
select pg_temp.employee_check((select count(*)=1 and min(department)='Synthetic department' and min("position")='Synthetic position' from public.hr_staff_roles('31900000-0000-4000-8000-000000000010')),'accountant on the staff list sees a colleague''s department and position');
select pg_temp.employee_as('31900000-0000-4000-8000-000000000004');
select pg_temp.employee_check(not exists(select 1 from public.hr_staff_roles('31900000-0000-4000-8000-000000000010')),'member who cannot list staff sees no roles');
select pg_temp.employee_as('31900000-0000-4000-8000-000000000005');
select pg_temp.employee_check(not exists(select 1 from public.hr_staff_roles('31900000-0000-4000-8000-000000000010')),'another organisation sees no staff roles');
reset role;
select pg_temp.employee_check((select audits=(select count(*) from public.audit_log) and events=(select count(*) from public.security_events) from staff_roles_logs),'staff roles write no audit or access row');

select pg_temp.employee_as('31900000-0000-4000-8000-000000000001','unknown');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')$$,'administrator','MFA required at SQL boundary');
reset role;
select pg_temp.employee_check((select count(*)=1 from public.audit_log where org_id='31900000-0000-4000-8000-000000000010' and entity='hr_employee_document' and action='read'),'document read audited once');
select pg_temp.employee_check(not exists(select 1 from public.audit_log where org_id='31900000-0000-4000-8000-000000000010' and (summary like '%Synthetic Employee%' or summary like '%Synthetic position%')),'audit contains references not personal values');
create function pg_temp.deny_employee_audit() returns trigger language plpgsql as $$ begin raise exception 'Synthetic audit unavailable'; end; $$;
create trigger deny_employee_audit before insert on public.audit_log for each row execute function pg_temp.deny_employee_audit();
select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','document','{"id":"31900000-0000-4000-8000-000000000201"}')$$,'audit unavailable','download fails closed if audit fails');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')$$,'audit unavailable','list fails closed if audit fails');
reset role;
drop trigger deny_employee_audit on public.audit_log;
delete from public.user_roles where org_id='31900000-0000-4000-8000-000000000010' and user_id='31900000-0000-4000-8000-000000000001';
select pg_temp.employee_as('31900000-0000-4000-8000-000000000001');
select pg_temp.employee_fail($$select public.hr_employee_command('31900000-0000-4000-8000-000000000010','list')$$,'administrator','HR module revocation takes effect');
rollback;
