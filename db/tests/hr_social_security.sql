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

create function pg_temp.ssf_check(ok boolean, label text) returns void language plpgsql as $$
begin if not coalesce(ok,false) then raise exception 'FAILED: %',label; end if; end; $$;
create function pg_temp.ssf_fail(statement text, needle text, label text) returns void language plpgsql as $$
begin execute statement; raise exception 'EXPECTED FAILURE: %',label;
exception when others then
  if sqlerrm='EXPECTED FAILURE: '||label or position(needle in sqlerrm)=0 then raise exception 'WRONG ERROR for %: %',label,sqlerrm; end if;
end; $$;
create function pg_temp.ssf_as(actor text, assurance text default 'aal2') returns void language plpgsql as $$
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
grant execute on function pg_temp.ssf_check(boolean,text),pg_temp.ssf_fail(text,text,text) to authenticated,anon;

insert into auth.users(id) values
  ('13170000-0000-4000-8000-000000000001'),
  ('13170000-0000-4000-8000-000000000002'),
  ('13170000-0000-4000-8000-000000000003'),
  ('13170000-0000-4000-8000-000000000004'),
  ('13170000-0000-4000-8000-000000000005');
insert into public.organizations(id,name,slug) values
  ('13170000-0000-4000-8000-000000000010','Synthetic SSF Alpha','synthetic-ssf-alpha'),
  ('13170000-0000-4000-8000-000000000020','Synthetic SSF Beta','synthetic-ssf-beta');
insert into public.memberships(org_id,user_id,role) values
  ('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000001','owner'),
  ('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000002','admin'),
  ('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000003','accountant'),
  ('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000004','member'),
  ('13170000-0000-4000-8000-000000000020','13170000-0000-4000-8000-000000000005','owner');

-- Direct writes are revoked; privacy classifications cover every column.
select pg_temp.ssf_check(not has_table_privilege('authenticated','public.hr_ssf_policies','INSERT,UPDATE,DELETE'),'no direct policy writes');
select pg_temp.ssf_check(not has_table_privilege('authenticated','public.hr_ssf_employees','INSERT,UPDATE,DELETE'),'no direct employee writes');
select pg_temp.ssf_check(not has_table_privilege('authenticated','public.hr_ssf_monthly_wages','INSERT,UPDATE,DELETE'),'no direct wage writes');
select pg_temp.ssf_check(not has_table_privilege('anon','public.hr_ssf_employees','SELECT'),'anon cannot select employees');
select pg_temp.ssf_check((select classification='sensitive' and protection='unverified' from public.privacy_classification where table_name='hr_ssf_employees' and column_name='ssf_number'),'ssf_number classified sensitive unverified');

-- Staff and accountants cannot mutate policies, employees or wages.
select pg_temp.ssf_as('13170000-0000-4000-8000-000000000004');
select pg_temp.ssf_fail($$select public.hr_upsert_ssf_policy('13170000-0000-4000-8000-000000000010','2090-01',165000,1750000,500,500,'whole_baht','10-0000001-0','000000')$$,'administrator','member cannot configure policy');
select pg_temp.ssf_as('13170000-0000-4000-8000-000000000003');
select pg_temp.ssf_fail($$select public.hr_upsert_ssf_policy('13170000-0000-4000-8000-000000000010','2090-01',165000,1750000,500,500,'whole_baht','10-0000001-0','000000')$$,'administrator','accountant cannot configure policy');

-- Owner and admin configure policies, enroll employees, and record monthly wages.
select pg_temp.ssf_as('13170000-0000-4000-8000-000000000001');
select pg_temp.ssf_fail($$select public.hr_upsert_ssf_policy('13170000-0000-4000-8000-000000000010','2090-01',2000000,1500000,500,500)$$,'wage bounds','cap cannot be below min wage');
select public.hr_upsert_ssf_policy('13170000-0000-4000-8000-000000000010','2090-01',165000,1750000,500,500,'whole_baht','10-0000001-0','000000');

select pg_temp.ssf_as('13170000-0000-4000-8000-000000000002');
select pg_temp.ssf_fail($$select pg_temp.ssf_fixture_employee('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000101','EMP-001','Synthetic Insured One','0000000000001','2090-02-10','13170000-0000-4000-8000-000000000005')$$,'hr_ssf_employees_org_id_member_id_fkey','foreign member rejected');
select pg_temp.ssf_fail($$select pg_temp.ssf_fixture_employee('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000101','EMP-001','Synthetic Insured One','0000000000001','2090-02-10',null,null,'2090-02-01','resigned')$$,'precede hire date','termination before hire rejected');
select pg_temp.ssf_fail($$select pg_temp.ssf_fixture_employee('13170000-0000-4000-8000-000000000101','13170000-0000-4000-8000-000000000101','EMP-001','Synthetic Insured One','0000000000001','2090-02-10')$$,'administrator','non-member org rejected');

select pg_temp.ssf_fixture_employee('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000101','EMP-001','Synthetic Insured One','0000000000001','2090-02-05','13170000-0000-4000-8000-000000000004','Ms.',null,null,'Synthetic General Hospital');
select pg_temp.ssf_fixture_employee('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000102','EMP-002','Synthetic Insured Two','0000000000002','2089-06-01',null,'Mr.','2090-02-20','resigned',null);

-- Employment window enforced when recording monthly wages and when updating employment dates.
select pg_temp.ssf_fail($$select public.hr_record_ssf_monthly_wage('13170000-0000-4000-8000-000000000010','2090-01','13170000-0000-4000-8000-000000000101',2000000)$$,'not active','cannot record wage before hire month');
select pg_temp.ssf_fail($$select public.hr_record_ssf_monthly_wage('13170000-0000-4000-8000-000000000010','2090-03','13170000-0000-4000-8000-000000000102',1500000)$$,'not active','cannot record wage after termination month');
select public.hr_record_ssf_monthly_wage('13170000-0000-4000-8000-000000000010','2090-02','13170000-0000-4000-8000-000000000101',2200000);
select public.hr_record_ssf_monthly_wage('13170000-0000-4000-8000-000000000010','2090-02','13170000-0000-4000-8000-000000000102',1200000);
select pg_temp.ssf_fail($$select pg_temp.ssf_fixture_employee('13170000-0000-4000-8000-000000000010','13170000-0000-4000-8000-000000000102','EMP-002','Synthetic Insured Two','0000000000002','2089-06-01',null,'Mr.','2090-01-31','resigned',null)$$,'outside the employment dates','cannot move termination before recorded wage month');

-- Cross-tenant UUID collision rejected.
select pg_temp.ssf_as('13170000-0000-4000-8000-000000000005');
select pg_temp.ssf_fail($$select pg_temp.ssf_fixture_employee('13170000-0000-4000-8000-000000000020','13170000-0000-4000-8000-000000000101','EMP-900','Synthetic Foreign','9999999999999','2090-02-01')$$,'identifier conflict','cross-tenant employee id rejected');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_policies),'foreign owner sees no policies');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_employees),'foreign owner sees no employees');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_monthly_wages),'foreign owner sees no wages');

-- General member sees nothing; accountant reads and records export checksums without write authority.
select pg_temp.ssf_as('13170000-0000-4000-8000-000000000004');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_policies),'member sees no policies');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_employees),'member sees no employees');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_monthly_wages),'member sees no wages');
select pg_temp.ssf_fail($$select public.hr_record_ssf_export('13170000-0000-4000-8000-000000000010','2090-02','all',repeat('a',64),512)$$,'report access required','member cannot record export');

select pg_temp.ssf_as('13170000-0000-4000-8000-000000000003');
select pg_temp.ssf_check((select count(*)=1 from public.hr_ssf_policies),'accountant reads policy');
select pg_temp.ssf_check((select count(*)=2 from public.hr_ssf_employees),'accountant reads employees');
select pg_temp.ssf_check((select count(*)=2 from public.hr_ssf_monthly_wages),'accountant reads wages');
select public.hr_record_ssf_export('13170000-0000-4000-8000-000000000010','2090-02','all',repeat('b',64),1024);
select pg_temp.ssf_fail($$select public.hr_record_ssf_monthly_wage('13170000-0000-4000-8000-000000000010','2090-02','13170000-0000-4000-8000-000000000101',2500000)$$,'administrator','accountant cannot mutate wages');

-- Missing session assurance and missing HR module both hide SSF data.
select pg_temp.ssf_as('13170000-0000-4000-8000-000000000001','unknown');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_employees),'missing session assurance hides employees');
select pg_temp.ssf_fail($$select public.hr_upsert_ssf_policy('13170000-0000-4000-8000-000000000010','2090-03',165000,1750000,500,500)$$ ,'administrator','missing session assurance blocks policy mutation');

reset role;
delete from public.user_roles where org_id='13170000-0000-4000-8000-000000000010' and user_id='13170000-0000-4000-8000-000000000001';
select pg_temp.ssf_as('13170000-0000-4000-8000-000000000001');
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_employees),'missing HR module hides employees');
select pg_temp.ssf_fail($$select public.hr_upsert_ssf_policy('13170000-0000-4000-8000-000000000010','2090-03',165000,1750000,500,500)$$ ,'administrator','missing HR module blocks policy mutation');

-- Audit summaries do not leak personal names, SSF numbers or wage figures.
reset role;
select pg_temp.ssf_check(not exists(
  select 1 from public.audit_log
  where org_id='13170000-0000-4000-8000-000000000010'
    and (summary like '%0000000000001%' or summary like '%Synthetic Insured%' or summary like '%2200000%')
),'audit summaries omit SSF numbers, names and wages');

delete from public.organizations where id='13170000-0000-4000-8000-000000000010';
select pg_temp.ssf_check((select count(*)=0 from public.hr_ssf_employees),'workspace deletion cascades SSF records');
rollback;
