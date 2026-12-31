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

create function pg_temp.sf_id(n integer) returns uuid language sql immutable as $$ select ('73170000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.sf_check(ok boolean,label text) returns void language plpgsql as $$ begin if ok is distinct from true then raise exception 'FAILED: %',label; end if; end $$;
create function pg_temp.sf_fail(statement text) returns void language plpgsql as $$ begin
  begin execute statement; exception when others then return; end;
  raise exception 'Expected denial: %',statement;
end $$;
create function pg_temp.sf_as(n integer) returns void language plpgsql as $$ begin
  execute 'reset role';
  perform set_config('request.jwt.claims',json_build_object('sub',pg_temp.sf_id(n),'session_id',pg_temp.sf_id(n+50),'aal','aal2','role','authenticated')::text,true);
  execute 'set local role authenticated';
end $$;
grant execute on function pg_temp.sf_id(integer),pg_temp.sf_check(boolean,text),pg_temp.sf_fail(text),pg_temp.sf_as(integer) to authenticated;
insert into auth.users(id) select pg_temp.sf_id(n) from generate_series(1,5) n;
insert into auth.sessions(id,user_id,created_at,updated_at) select pg_temp.sf_id(n+50),pg_temp.sf_id(n),now(),now() from generate_series(1,5) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) select pg_temp.sf_id(n+70),pg_temp.sf_id(n),'totp','verified',now(),now() from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.sf_id(10),'Synthetic filing A','synthetic-filing-a'),(pg_temp.sf_id(20),'Synthetic filing B','synthetic-filing-b');
insert into public.memberships(org_id,user_id,role) values(pg_temp.sf_id(10),pg_temp.sf_id(1),'owner'),(pg_temp.sf_id(10),pg_temp.sf_id(2),'admin'),(pg_temp.sf_id(10),pg_temp.sf_id(3),'accountant'),(pg_temp.sf_id(10),pg_temp.sf_id(4),'member'),(pg_temp.sf_id(20),pg_temp.sf_id(5),'owner');
insert into public.org_settings(org_id,lock_date) values(pg_temp.sf_id(10),'2090-12-31') on conflict(org_id) do update set lock_date=excluded.lock_date;
select pg_temp.sf_as(1);
select pg_temp.ssf_fixture_employee(pg_temp.sf_id(10),pg_temp.sf_id(101),'FAKE-001','Synthetic Employee','0000000000001','2090-01-01',pg_temp.sf_id(4));
select public.hr_set_ssf_filing_identity(pg_temp.sf_id(10),pg_temp.sf_id(101),'{"title_code":"003","first_name":"Synthetic","last_name":"Employee"}');
select pg_temp.sf_check((select filing_identity->>'first_name'='Synthetic' from public.hr_ssf_employees where id=pg_temp.sf_id(101)),'filing identity persisted');
select pg_temp.sf_fail(format($$select public.hr_set_ssf_filing_identity(%L,%L,'{"title_code":"003","first_name":null,"last_name":"Employee"}')$$,pg_temp.sf_id(10),pg_temp.sf_id(101)));
select pg_temp.sf_fail(format($$select public.hr_set_ssf_filing_identity(%L,%L,'{"title_code":"003","first_name":"Synthetic","last_name":"Employee","org_id":"injected"}')$$,pg_temp.sf_id(10),pg_temp.sf_id(101)));
select pg_temp.sf_fail(format($$select public.hr_set_ssf_filing_identity(%L,%L,'{"title_code":"03","first_name":"Synthetic","last_name":"Employee"}')$$,pg_temp.sf_id(10),pg_temp.sf_id(101)));
select public.hr_employee_command(pg_temp.sf_id(10),'save',jsonb_build_object('employee_id',pg_temp.sf_id(101),'position','Synthetic position','department','Synthetic department'));
select pg_temp.ssf_fixture_employee(pg_temp.sf_id(10),pg_temp.sf_id(101),'FAKE-001','Synthetic Updated','0000000000001','2090-01-01',pg_temp.sf_id(4));
select pg_temp.sf_check(public.hr_employee_command(pg_temp.sf_id(10),'list')->'employees'->0->>'full_name'='Synthetic Updated','employee register uses updated shared identity');
select pg_temp.sf_check((select filing_identity->>'first_name'='Synthetic' from public.hr_ssf_employees where id=pg_temp.sf_id(101)),'normal employee updates preserve filing identity');
select public.hr_record_ssf_export(pg_temp.sf_id(10),'2090-02','sso110',repeat('a',64),274);

select public.payroll_save_run(pg_temp.sf_id(10),pg_temp.sf_id(201),'regular','2090-02-01','2090-03-15',null,null,500,1500000,
  jsonb_build_array(jsonb_build_object('employeeId',pg_temp.sf_id(4),'lines','[{"type":"earning","code":"salary","amountSatang":2000000},{"type":"deduction","code":"social_security","amountSatang":75000},{"type":"employer","code":"social_security","amountSatang":75000}]'::jsonb),jsonb_build_object('employeeId',pg_temp.sf_id(2),'lines','[{"type":"earning","code":"salary","amountSatang":1000000}]'::jsonb)));
select pg_temp.sf_check((select count(*)=0 from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-02')),'draft excluded');
select public.payroll_transition_run(pg_temp.sf_id(10),pg_temp.sf_id(201),'approve');
select pg_temp.sf_check((select count(*)=0 from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-02')),'approved excluded');
select public.payroll_transition_run(pg_temp.sf_id(10),pg_temp.sf_id(201),'post');
select public.payroll_save_run(pg_temp.sf_id(10),pg_temp.sf_id(202),'adjustment',null,'2090-04-15',pg_temp.sf_id(201),'Synthetic correction',0,0,jsonb_build_array(jsonb_build_object('employeeId',pg_temp.sf_id(4),'lines','[{"type":"deduction","code":"social_security","amountSatang":-500},{"type":"employer","code":"social_security","amountSatang":-1000}]'::jsonb)));
select public.payroll_transition_run(pg_temp.sf_id(10),pg_temp.sf_id(202),'approve');
select public.payroll_transition_run(pg_temp.sf_id(10),pg_temp.sf_id(202),'post');
select public.payroll_save_run(pg_temp.sf_id(10),pg_temp.sf_id(203),'adjustment',null,'2090-04-15',pg_temp.sf_id(201),'Synthetic pending',0,0,jsonb_build_array(jsonb_build_object('employeeId',pg_temp.sf_id(4),'lines','[{"type":"deduction","code":"social_security","amountSatang":9999}]'::jsonb)));
select pg_temp.sf_check((select employee_satang=74500 and employer_satang=74000 from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-02') where employee_id=pg_temp.sf_id(101)),'posted adjustments aggregated by contribution month');
select pg_temp.sf_check((select count(*)=2 from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-02')),'unlinked payroll member remains visible');
select pg_temp.sf_check((select employee_satang=0 and employer_satang=0 and employee_id is null from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-02') where member_id=pg_temp.sf_id(2)),'exempt unlinked employee is distinct from missing payroll');
select pg_temp.sf_check((select count(*)=0 from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-03')),'payment month does not move contribution period');
select pg_temp.sf_fail(format('select * from public.hr_ssf_posted_payroll(%L,''invalid'')',pg_temp.sf_id(10)));
select pg_temp.sf_as(3);
select pg_temp.sf_check((select count(*)=2 from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-02')),'accountant may reconcile');
select pg_temp.sf_fail(format($$select public.hr_set_ssf_filing_identity(%L,%L,'{"title_code":"003","first_name":"Synthetic","last_name":"Employee"}')$$,pg_temp.sf_id(10),pg_temp.sf_id(101)));
select pg_temp.sf_as(4);
select pg_temp.sf_fail(format('select * from public.hr_ssf_posted_payroll(%L,''2090-02'')',pg_temp.sf_id(10)));
select pg_temp.sf_as(5);
select pg_temp.sf_fail(format('select * from public.hr_ssf_posted_payroll(%L,''2090-02'')',pg_temp.sf_id(10)));
select pg_temp.sf_fail(format($$select public.hr_set_ssf_filing_identity(%L,%L,'{"title_code":"003","first_name":"Foreign","last_name":"Employee"}')$$,pg_temp.sf_id(20),pg_temp.sf_id(101)));
reset role;
select pg_temp.sf_check((select count(*)=2 from public.journal_entries where org_id=pg_temp.sf_id(10)),'comparison creates no extra journal');
select pg_temp.sf_check((select sum(credit_satang-debit_satang)=148500 from public.journal_lines where org_id=pg_temp.sf_id(10) and account_code='2160'),'existing posting records both contribution sides');
select pg_temp.sf_check((select sum(debit_satang-credit_satang)=74000 from public.journal_lines where org_id=pg_temp.sf_id(10) and account_code='6120'),'existing posting records employer expense');
select pg_temp.sf_check((select count(*)=0 from public.hr_ssf_monthly_wages where org_id=pg_temp.sf_id(10)),'comparison does not overwrite manual wages');
select pg_temp.sf_check(not has_function_privilege('anon','public.hr_set_ssf_filing_identity(uuid,uuid,jsonb)','EXECUTE'),'anonymous filing mutation denied');
select pg_temp.sf_check(not has_function_privilege('service_role','public.hr_ssf_posted_payroll(uuid,text)','EXECUTE'),'service role reconciliation denied');
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  select 'custom_731700000001','Synthetic filing role','Synthetic filing role','member',coalesce(max(position),0)+1,pg_temp.sf_id(10) from public.roles;
delete from public.user_roles where org_id=pg_temp.sf_id(10) and user_id=pg_temp.sf_id(1);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.sf_id(10),pg_temp.sf_id(1),'custom_731700000001');
insert into public.role_permissions(role_key,permission_key) values('custom_731700000001','hr:access');
select pg_temp.sf_as(1);
select pg_temp.sf_check(private.hr_ssf_viewer(pg_temp.sf_id(10)) and not private.payroll_access(pg_temp.sf_id(10)),'social-security viewer without payroll access');
-- 20261231098830: the posted-payroll report needs the social-security viewer only, not payroll access.
select pg_temp.sf_check((select count(*)=2 from public.hr_ssf_posted_payroll(pg_temp.sf_id(10),'2090-02')),'social-security viewer reconciles without payroll access');
reset role;
delete from public.role_permissions where role_key='custom_731700000001' and permission_key='hr:access';
insert into public.role_permissions(role_key,permission_key) values('custom_731700000001','payroll:access');
select pg_temp.sf_as(1);
select pg_temp.sf_check(private.payroll_access(pg_temp.sf_id(10)) and not private.hr_ssf_viewer(pg_temp.sf_id(10)),'payroll access alone cannot reconcile');
select pg_temp.sf_fail(format('select * from public.hr_ssf_posted_payroll(%L,''2090-02'')',pg_temp.sf_id(10)));
rollback;
