begin;
-- Synthetic people and amounts only. Run against a disposable database with every migration applied.
create function pg_temp.pr_check(ok boolean,label text) returns void language plpgsql as $$ begin if ok is distinct from true then raise exception 'FAILED: %',label; end if; end $$;
create function pg_temp.pr_reject(statement text,pattern text) returns void language plpgsql as $$
begin
  begin execute statement; exception when others then
    if sqlerrm ~ pattern then return; end if;
    raise exception 'Unexpected error: % (expected %)',sqlerrm,pattern;
  end;
  raise exception 'Expected failure: %',statement;
end;
$$;
create function pg_temp.id(n integer) returns uuid language sql immutable as $$ select ('13160000-0000-4000-8000-0000000000'||lpad(n::text,2,'0'))::uuid $$;
create function pg_temp.login(n integer,aal text default 'aal2') returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_strip_nulls(jsonb_build_object('sub',pg_temp.id(n),'session_id',pg_temp.id(n+50),'aal',aal,'role','authenticated'))::text,true);
$$;
-- Employee 4 matches the first gross-to-net fixture in lib/payroll/calc.test.ts; employee 6 has salary only.
create function pg_temp.slips() returns jsonb language sql immutable as $$
  select jsonb_build_array(
    jsonb_build_object('employeeId',pg_temp.id(4),'overtimeMinutes',150,'lines','[
      {"type":"earning","code":"salary","label":"","amountSatang":3000000},{"type":"earning","code":"allowance","label":" Transport ","amountSatang":200000},
      {"type":"earning","code":"overtime","label":"","amountSatang":46875},{"type":"deduction","code":"social_security","label":"","amountSatang":75000},
      {"type":"deduction","code":"withholding_tax","label":"","amountSatang":50000},{"type":"deduction","code":"other","label":"Staff loan","amountSatang":100000},
      {"type":"employer","code":"social_security","label":"","amountSatang":75000}]'::jsonb),
    jsonb_build_object('employeeId',pg_temp.id(6),'overtimeMinutes',0,'lines','[{"type":"earning","code":"salary","label":"","amountSatang":1000000}]'::jsonb));
$$;
create function pg_temp.one_slip(lines text) returns jsonb language sql immutable as $$ select jsonb_build_array(jsonb_build_object('employeeId',pg_temp.id(4),'lines',lines::jsonb)) $$;
create function pg_temp.save(run integer,month date,slips jsonb) returns text language sql immutable as $$
  select format('select public.payroll_save_run(%L,%L,''regular'',%L,''2090-01-31'',null,null,500,1500000,%L)',pg_temp.id(10),pg_temp.id(run),month,slips);
$$;
create function pg_temp.move(run integer,action text) returns text language sql immutable as $$ select format('select public.payroll_transition_run(%L,%L,%L)',pg_temp.id(10),pg_temp.id(run),action) $$;

insert into auth.users(id) select pg_temp.id(n) from generate_series(1,7) n;
insert into auth.sessions(id,user_id,created_at,updated_at) select pg_temp.id(n+50),pg_temp.id(n),now(),now() from generate_series(1,7) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) select pg_temp.id(n+70),pg_temp.id(n),'totp','verified',now(),now() from generate_series(1,7) n;
insert into public.organizations(id,name,slug) values (pg_temp.id(10),'Synthetic payroll A','synthetic-payroll-a'),(pg_temp.id(20),'Synthetic payroll B','synthetic-payroll-b');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.id(10),pg_temp.id(1),'owner'),(pg_temp.id(10),pg_temp.id(2),'admin'),(pg_temp.id(10),pg_temp.id(7),'accountant'),(pg_temp.id(10),pg_temp.id(3),'member'),
 (pg_temp.id(10),pg_temp.id(4),'member'),(pg_temp.id(10),pg_temp.id(6),'member'),(pg_temp.id(20),pg_temp.id(5),'owner');
-- User 2 approves and posts as an admin; user 7 is an accountant, who holds no payroll key (20261231098850).
-- User 3 holds the HR job role: payroll access on a staff base role.
delete from public.user_roles where org_id=pg_temp.id(10) and user_id=pg_temp.id(3);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.id(10),pg_temp.id(3),'hr');
update public.profiles set full_name='  Synthetic Employee Four ' where id=pg_temp.id(4);

set local role authenticated;
select pg_temp.login(3);
select pg_temp.pr_check(not has_table_privilege('authenticated','public.payroll_pay_setups','INSERT,UPDATE,DELETE'),'no direct pay setup writes');
select pg_temp.pr_check(not has_table_privilege('authenticated','public.payroll_runs','INSERT,UPDATE,DELETE'),'no direct run writes');
select pg_temp.pr_check(not has_table_privilege('authenticated','public.payroll_payslips','INSERT,UPDATE,DELETE'),'no direct payslip writes');
select pg_temp.pr_check(not has_function_privilege('anon','public.payroll_transition_run(uuid,uuid,text)','EXECUTE'),'anonymous command denied');
select pg_temp.pr_check(not has_function_privilege('service_role','public.payroll_save_run(uuid,uuid,text,date,date,uuid,text,integer,bigint,jsonb)','EXECUTE'),'service-role command denied');
select pg_temp.pr_check(not has_function_privilege('anon','public.payroll_my_payslips(uuid)','EXECUTE'),'anonymous payslip read denied');
select pg_temp.pr_check(has_table_privilege('authenticated','public.payroll_run_totals','SELECT') and not has_table_privilege('authenticated','public.payroll_run_totals','INSERT,UPDATE,DELETE')
  and not has_table_privilege('service_role','public.payroll_run_totals','SELECT') and not has_table_privilege('anon','public.payroll_run_totals','SELECT'),'run totals are read-only and only for signed-in readers');

-- Pay setup.
select public.payroll_set_pay_setup(pg_temp.id(10),pg_temp.id(4),3000000,18750,50000,true,true,'[{"kind":"allowance","label":" Transport ","amountSatang":200000},{"kind":"deduction","label":"Staff loan","amountSatang":100000}]');
select public.payroll_set_pay_setup(pg_temp.id(10),pg_temp.id(4),3000000,18750,50000,true,true,'[{"kind":"allowance","label":" Transport ","amountSatang":200000},{"kind":"deduction","label":"Staff loan","amountSatang":100000}]');
select pg_temp.pr_check((select count(*)=1 and min(components->0->>'label')='Transport' from public.payroll_pay_setups),'pay setup is saved once with trimmed labels');
select pg_temp.pr_reject(format($$select public.payroll_set_pay_setup(%L,%L,1,0,0,true,true,'[{"kind":"bonus","label":"x","amountSatang":1}]')$$,pg_temp.id(10),pg_temp.id(4)),'Invalid pay setup');
select pg_temp.pr_reject(format($$select public.payroll_set_pay_setup(%L,%L,1,0,0,true,true,'[{"kind":"allowance","label":"x","amountSatang":0}]')$$,pg_temp.id(10),pg_temp.id(4)),'Invalid pay setup');
select pg_temp.pr_reject(format($$select public.payroll_set_pay_setup(%L,%L,1,0,0,true,true,'[{"kind":"allowance","label":"x","amountSatang":1.5}]')$$,pg_temp.id(10),pg_temp.id(4)),'Invalid pay setup');
select pg_temp.pr_reject(format($$select public.payroll_set_pay_setup(%L,%L,-1,0,0,true,true,'[]')$$,pg_temp.id(10),pg_temp.id(4)),'check constraint');
select pg_temp.pr_reject(format($$select public.payroll_set_pay_setup(%L,%L,1,0,0,true,true,'[]')$$,pg_temp.id(10),pg_temp.id(5)),'not a workspace member');
select pg_temp.pr_check((select count(*)=6 from public.payroll_employees(pg_temp.id(10))),'payroll staff list every workspace member');
select pg_temp.pr_check((select full_name='Synthetic Employee Four' from public.payroll_employees(pg_temp.id(10)) where employee_id=pg_temp.id(4)),'employee names are trimmed');

-- Draft run: totals come from the lines, and a recalculation replaces every payslip.
select public.payroll_save_run(pg_temp.id(10),pg_temp.id(31),'regular','2090-01-01','2090-01-31',null,null,500,1500000,pg_temp.slips());
select public.payroll_save_run(pg_temp.id(10),pg_temp.id(31),'regular','2090-01-01','2090-01-31',null,null,500,1500000,pg_temp.slips());
select pg_temp.pr_check((select count(*)=2 from public.payroll_payslips where run_id=pg_temp.id(31)),'recalculation replaces payslips');
select pg_temp.pr_check((select gross_satang=3246875 and deduction_satang=225000 and net_satang=3021875 and employer_satang=75000 and overtime_minutes=150 and employee_name='Synthetic Employee Four' and lines->1->>'label'='Transport'
  from public.payroll_payslips where run_id=pg_temp.id(31) and employee_id=pg_temp.id(4)),'gross to net matches the fixture and the name is frozen');
select pg_temp.pr_check((select net_satang=1000000 and employee_name like 'Employee %' from public.payroll_payslips where run_id=pg_temp.id(31) and employee_id=pg_temp.id(6)),'a member without a name still gets a payslip');
select pg_temp.pr_reject(pg_temp.save(32,'2090-01-01',pg_temp.slips()),'for this month already exists');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-15',pg_temp.slips()),'Invalid payroll run');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-01',pg_temp.slips()||pg_temp.slips()),'appears twice');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-01',pg_temp.one_slip('[{"type":"earning","code":"other","label":"x","amountSatang":1}]')),'Invalid payslip line');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-01',pg_temp.one_slip('[{"type":"earning","code":"salary","label":"","amountSatang":-1}]')),'Invalid payslip line');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-01',pg_temp.one_slip('[{"type":"earning","code":"allowance","label":" ","amountSatang":1}]')),'Invalid payslip line');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-01',pg_temp.one_slip('[{"type":"earning","code":"salary","label":"","amountSatang":"100"}]')),'Invalid payslip line');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-01',pg_temp.one_slip('[{"type":"earning","code":"salary","label":"","amountSatang":100},{"type":"deduction","code":"other","label":"x","amountSatang":101}]')),'Deductions exceed gross pay');
select pg_temp.pr_reject(pg_temp.save(32,'2090-02-01',jsonb_build_array(jsonb_build_object('employeeId',pg_temp.id(5),'lines','[{"type":"earning","code":"salary","label":"","amountSatang":1}]'::jsonb))),'not a workspace member');
select pg_temp.pr_check((select count(*)=1 from public.payroll_runs),'a refused calculation leaves no run behind');
-- The payroll list reads each run's headcount and totals from its payslips.
select pg_temp.pr_check((select headcount=2 and gross_satang=4246875 and wht_satang=50000 and net_satang=4021875 and status='draft' and period_month='2090-01-01'
  from public.payroll_run_totals where id=pg_temp.id(31)),'run totals sum the payslips');
select pg_temp.pr_reject(pg_temp.move(31,'approve'),'owners, admins, accounting managers and group CFOs');
select pg_temp.pr_reject(pg_temp.move(31,'unlock'),'Invalid payroll action');

-- Staff without the payroll module, and another workspace, see and change nothing.
select pg_temp.login(6);
select pg_temp.pr_check((select count(*)=0 from public.payroll_runs) and (select count(*)=0 from public.payroll_payslips) and (select count(*)=0 from public.payroll_pay_setups),'staff without payroll access see no payroll rows');
select pg_temp.pr_check((select count(*)=0 from public.payroll_employees(pg_temp.id(10))),'staff without payroll access cannot list employees');
select pg_temp.pr_check((select count(*)=0 from public.payroll_run_totals),'staff without payroll access see no run totals');
select pg_temp.pr_check((select count(*)=0 from public.payroll_my_payslips(pg_temp.id(10))),'a draft payslip is hidden from its employee');
select pg_temp.pr_reject(pg_temp.save(31,'2090-01-01',pg_temp.slips()),'Payroll access required');
select pg_temp.pr_reject(pg_temp.move(31,'discard'),'Payroll access required');
select pg_temp.login(5);
select pg_temp.pr_check((select count(*)=0 from public.payroll_runs) and (select count(*)=0 from public.payroll_payslips) and (select count(*)=0 from public.payroll_run_totals),'another workspace sees no payroll rows');
select pg_temp.pr_reject(pg_temp.move(31,'post'),'Payroll access required');
select pg_temp.pr_reject(format('select public.payroll_transition_run(%L,%L,''discard'')',pg_temp.id(20),pg_temp.id(31)),'Payroll run unavailable');
select pg_temp.pr_reject(format($$select public.payroll_save_run(%L,%L,'regular','2090-01-01','2090-01-31',null,null,0,0,'[]')$$,pg_temp.id(20),pg_temp.id(31)),'Payroll run unavailable');

-- The accountant neither reads nor approves payroll.
select pg_temp.login(7);
select pg_temp.pr_check((select count(*)=0 from public.payroll_runs),'the accountant sees no payroll run');
select pg_temp.pr_reject(pg_temp.move(31,'approve'),'Payroll access required');
-- Approval freezes the run and shows each employee only their own payslip.
select pg_temp.login(2);
select public.payroll_transition_run(pg_temp.id(10),pg_temp.id(31),'approve');
select pg_temp.pr_reject(pg_temp.move(31,'approve'),'Only a draft payroll run');
select pg_temp.pr_reject(pg_temp.save(31,'2090-01-01',pg_temp.slips()),'Only a draft payroll run can change');
select pg_temp.pr_reject(pg_temp.move(31,'discard'),'Only a draft payroll run can change');
select pg_temp.pr_reject(pg_temp.move(31,'post'),'closed period');
select pg_temp.login(4);
select pg_temp.pr_check((select count(*)=1 and min(net_satang)=3021875 and min(status)='approved' from public.payroll_my_payslips(pg_temp.id(10))),'an employee reads their own approved payslip');
select pg_temp.pr_check((select count(*)=0 from public.payroll_payslips),'an employee cannot read the payslip table');
select pg_temp.pr_check((select count(*)=0 from public.payroll_my_payslips(pg_temp.id(20))),'no payslips through another workspace');
select pg_temp.login(4,null);
select pg_temp.pr_check((select count(*)=0 from public.payroll_my_payslips(pg_temp.id(10))),'missing session assurance hides payslips');
select pg_temp.login(2);
select public.payroll_transition_run(pg_temp.id(10),pg_temp.id(31),'reopen');
select pg_temp.login(4);
select pg_temp.pr_check((select count(*)=0 from public.payroll_my_payslips(pg_temp.id(10))),'a reopened run hides its payslips again');
select pg_temp.login(2);
select public.payroll_transition_run(pg_temp.id(10),pg_temp.id(31),'approve');

-- Posting needs a closed period, writes one balanced journal and locks the run.
reset role;
insert into public.org_settings(org_id,lock_date) values(pg_temp.id(10),'2090-01-31') on conflict(org_id) do update set lock_date=excluded.lock_date;
set local role authenticated;
select pg_temp.login(2);
select public.payroll_transition_run(pg_temp.id(10),pg_temp.id(31),'post');
select pg_temp.pr_check((select status='posted' and posted_at is not null from public.payroll_runs where id=pg_temp.id(31)),'the run is posted');
select pg_temp.pr_check((select count(*)=1 and min(entry_date)='2090-01-31' and min(memo)='Payroll 2090-01' from public.journal_entries where source_payroll_run_id=pg_temp.id(31)),'one journal entry on the pay date');
select pg_temp.pr_check((select string_agg(l.account_code||':'||l.debit_satang||':'||l.credit_satang,' ' order by l.account_code)
  from public.journal_lines l join public.journal_entries e on e.id=l.entry_id where e.source_payroll_run_id=pg_temp.id(31))
  ='2140:0:50000 2150:0:4021875 2160:0:150000 2170:0:100000 6110:4246875:0 6120:75000:0','journal lines match gross, contributions, deductions and net');
select pg_temp.pr_check((select sum(l.debit_satang)=sum(l.credit_satang) from public.journal_lines l join public.journal_entries e on e.id=l.entry_id where e.source_payroll_run_id=pg_temp.id(31)),'the journal balances');
select pg_temp.pr_reject(pg_temp.move(31,'post'),'Only an approved payroll run can be posted');
select pg_temp.pr_reject(pg_temp.move(31,'reopen'),'Only an approved payroll run can return to draft');
select pg_temp.pr_reject(pg_temp.move(31,'discard'),'Only a draft payroll run can change');
select pg_temp.pr_reject(pg_temp.save(31,'2090-01-01',pg_temp.slips()),'Only a draft payroll run can change');
select pg_temp.login(4);
select pg_temp.pr_check((select min(status)='posted' from public.payroll_my_payslips(pg_temp.id(10))),'the employee still reads the posted payslip');
reset role;
select pg_temp.pr_check((select count(*)=1 from public.audit_log where org_id=pg_temp.id(10) and action='journal_draft_posted' and meta->>'source'='payroll_run' and meta->>'period'='2090-01' and (meta->>'debitSatang')::bigint=4321875),'the journal posting is in the close activity');
-- Even the database owner cannot edit or remove a posted run.
select pg_temp.pr_reject(format('update public.payroll_runs set pay_date=''2090-01-30'' where id=%L',pg_temp.id(31)),'posted payroll run is locked');
select pg_temp.pr_reject(format('delete from public.payroll_runs where id=%L',pg_temp.id(31)),'posted payroll run is locked');
select pg_temp.pr_reject(format('update public.payroll_payslips set net_satang=0,gross_satang=0,deduction_satang=0 where run_id=%L',pg_temp.id(31)),'Only a draft payroll run can change');
select pg_temp.pr_reject(format('delete from public.payroll_payslips where run_id=%L',pg_temp.id(31)),'Only a draft payroll run can change');
select pg_temp.pr_reject(format('insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,lines,gross_satang,deduction_satang,net_satang,employer_satang) values(%L,%L,%L,''Synthetic'',''[]'',0,0,0,0)',pg_temp.id(10),pg_temp.id(31),pg_temp.id(1)),'Only a draft payroll run can change');

-- Corrections go through an adjustment run with signed lines and its own journal.
set local role authenticated;
select pg_temp.login(3);
select pg_temp.pr_reject(format($$select public.payroll_save_run(%L,%L,'adjustment',null,'2090-02-10',%L,' ',0,0,'[]')$$,pg_temp.id(10),pg_temp.id(33),pg_temp.id(31)),'needs a reason');
select public.payroll_save_run(pg_temp.id(10),pg_temp.id(34),'regular','2090-02-01','2090-02-28',null,null,500,1500000,pg_temp.slips());
select pg_temp.pr_reject(format($$select public.payroll_save_run(%L,%L,'adjustment',null,'2090-02-10',%L,'Synthetic',0,0,'[]')$$,pg_temp.id(10),pg_temp.id(33),pg_temp.id(34)),'Only a posted payroll run can be adjusted');
select public.payroll_transition_run(pg_temp.id(10),pg_temp.id(34),'discard');
select pg_temp.pr_check((select count(*)=0 from public.payroll_runs where id=pg_temp.id(34)) and (select count(*)=0 from public.payroll_payslips where run_id=pg_temp.id(34)),'a discarded draft is removed with its payslips');
select public.payroll_save_run(pg_temp.id(10),pg_temp.id(33),'adjustment',null,'2090-02-10',pg_temp.id(31),' Synthetic overtime correction ',0,0,
  pg_temp.one_slip('[{"type":"earning","code":"overtime","label":"Reversal","amountSatang":-46875},{"type":"deduction","code":"other","label":"Staff loan refund","amountSatang":-100000}]'));
select pg_temp.pr_check((select kind='adjustment' and period_month='2090-01-01' and note='Synthetic overtime correction' and social_security_bps=500 from public.payroll_runs where id=pg_temp.id(33)),'the adjustment inherits the period and rates of the run it corrects');
select pg_temp.pr_check((select gross_satang=-46875 and deduction_satang=-100000 and net_satang=53125 from public.payroll_payslips where run_id=pg_temp.id(33)),'adjustment totals keep their sign');
select pg_temp.login(2);
select public.payroll_transition_run(pg_temp.id(10),pg_temp.id(33),'approve');
select pg_temp.pr_reject(pg_temp.move(33,'post'),'closed period');
reset role;
update public.org_settings set lock_date='2090-02-28' where org_id=pg_temp.id(10);
set local role authenticated;
select pg_temp.login(2);
select public.payroll_transition_run(pg_temp.id(10),pg_temp.id(33),'post');
select pg_temp.pr_check((select string_agg(l.account_code||':'||l.debit_satang||':'||l.credit_satang,' ' order by l.account_code)
  from public.journal_lines l join public.journal_entries e on e.id=l.entry_id where e.source_payroll_run_id=pg_temp.id(33) and e.memo='Payroll adjustment 2090-01')
  ='2150:0:53125 2170:100000:0 6110:0:46875','negative adjustment amounts swap journal sides and still balance');
select pg_temp.login(4);
select pg_temp.pr_check((select count(*)=2 from public.payroll_my_payslips(pg_temp.id(10))),'the employee reads the run and its adjustment');

-- Losing the payroll module removes access at once; history and audit stay clean.
reset role;
delete from public.user_roles where org_id=pg_temp.id(10) and user_id=pg_temp.id(3);
set local role authenticated;
select pg_temp.login(3);
select pg_temp.pr_check((select count(*)=0 from public.payroll_runs) and (select count(*)=0 from public.payroll_pay_setups),'losing the payroll module hides payroll');
select pg_temp.pr_reject(pg_temp.save(35,'2090-03-01',pg_temp.slips()),'Payroll access required');
reset role;
select pg_temp.pr_reject(format('delete from public.memberships where org_id=%L and user_id=%L',pg_temp.id(10),pg_temp.id(4)),'foreign key');
select pg_temp.pr_check(not exists(select 1 from public.audit_log where entity like 'payroll%' and (summary ~ 'Synthetic|[0-9]{3}' or meta<>'{}')),'payroll audit summaries carry no names or amounts');
select pg_temp.pr_check((select count(*)=0 from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  left join public.privacy_classification r on r.table_name=c.relname and r.column_name=a.attname
  where n.nspname='public' and c.relname in ('payroll_pay_setups','payroll_runs','payroll_payslips','journal_entries') and r.table_name is null),'every payroll column is registered for privacy review');
set local role authenticated;
select pg_temp.login(2);
select public.payroll_set_tax_profile(pg_temp.id(10),pg_temp.id(4),2090,true,'0000000000001',6000000);
select public.payroll_set_tax_profile(pg_temp.id(10),pg_temp.id(4),2090,false,'0000000000001',3000000);
select public.payroll_set_tax_profile(pg_temp.id(10),pg_temp.id(4),2091,true,'',0);
select pg_temp.pr_check((select count(*)=2 from public.payroll_tax_profiles),'annual tax declarations are idempotent and year scoped');
select pg_temp.pr_check((select not progressive and additional_allowances_satang=3000000 from public.payroll_tax_profiles where tax_year=2090),'tax declarations can return to fixed withholding');
select pg_temp.pr_check(not has_table_privilege('authenticated','public.payroll_tax_profiles','INSERT,UPDATE,DELETE'),'tax profiles have no direct writes');
select pg_temp.pr_check(not has_function_privilege('anon','public.payroll_set_tax_profile(uuid,uuid,integer,boolean,text,bigint)','EXECUTE'),'anonymous tax commands denied');
select pg_temp.pr_check(not has_function_privilege('service_role','public.payroll_set_tax_profile(uuid,uuid,integer,boolean,text,bigint)','EXECUTE'),'service role tax commands denied');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_profile(%L,%L,2090,true,'123',0)$$,pg_temp.id(10),pg_temp.id(4)),'13 digits');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_profile(%L,%L,1999,true,'',0)$$,pg_temp.id(10),pg_temp.id(4)),'check constraint');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_profile(%L,%L,2090,true,'',-1)$$,pg_temp.id(10),pg_temp.id(4)),'check constraint');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_profile(%L,%L,2090,true,'',100000000000)$$,pg_temp.id(10),pg_temp.id(4)),'check constraint');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_profile(%L,%L,2090,true,'',0)$$,pg_temp.id(10),pg_temp.id(5)),'foreign key');

-- Filing identity, previous-employer amounts and issued annual certificates.
create function pg_temp.issue(employee integer,year integer) returns text language sql immutable as $$
  select format('select public.payroll_issue_tax_certificate(%L,%L,%s,'' Synthetic Signer '',''Director'')',pg_temp.id(10),pg_temp.id(employee),year);
$$;
select pg_temp.pr_reject(pg_temp.issue(4,2090),'Payer tax identity is incomplete');
reset role;
update public.org_settings set legal_name='Synthetic Payroll Co',tax_id='0000000000013',business_address='1 Synthetic Road' where org_id=pg_temp.id(10);
set local role authenticated;
select pg_temp.login(2);
select pg_temp.pr_reject(pg_temp.issue(4,2090),'Employee tax identity is incomplete');
select public.payroll_set_tax_identity(pg_temp.id(10),pg_temp.id(4),2090,' Mr. ','Synthetic','Employee A','99/1','','','Synthetic District','Synthetic Province','10000',30000000,500000,450000);
select pg_temp.pr_check((select title='Mr.' and not progressive and additional_allowances_satang=3000000 and tax_id='xxxxxxxxxx001' and prior_income_satang=30000000 and prior_tax_satang=500000 and prior_social_security_satang=450000
  from public.payroll_tax_profiles where employee_id=pg_temp.id(4) and tax_year=2090),'the filing identity trims text and keeps the declaration');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_identity(%L,%L,2090,'','A','B','','','','','','1234',0,0,0)$$,pg_temp.id(10),pg_temp.id(4)),'check constraint');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_identity(%L,%L,2090,'','A','B','','','','','','',0,-1,0)$$,pg_temp.id(10),pg_temp.id(4)),'check constraint');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_identity(%L,%L,2090,'','A','B','','','','','','',0,0,0)$$,pg_temp.id(10),pg_temp.id(5)),'foreign key');
select pg_temp.pr_check((select count(*)=2 from public.payroll_tax_profiles),'rejected identities leave no rows');
-- Totals come from the posted January run and its posted February adjustment.
select public.payroll_issue_tax_certificate(pg_temp.id(10),pg_temp.id(4),2090,' Synthetic Signer ','Director');
select pg_temp.pr_check((select count(*)=1 and min(seq)=1 and min(form_seq)=1 and min(income_satang)=3200000 and min(tax_satang)=50000 and min(social_security_satang)=75000
  and min(payer_name)='Synthetic Payroll Co' and min(payer_tax_id)='0000000000013' and min(payer_address)='1 Synthetic Road'
  and min(employee_name)='Mr. Synthetic Employee A' and min(employee_tax_id)='0000000000001' and min(employee_address)='99/1 Synthetic District Synthetic Province 10000'
  and min(signer_name)='Synthetic Signer' and min(signer_position)='Director' and min(issued_by::text)=pg_temp.id(2)::text
  from public.payroll_tax_certificates),'a certificate copies the payer, the employee and posted totals including adjustments');
select public.payroll_issue_tax_certificate(pg_temp.id(10),pg_temp.id(4),2090,'Synthetic Signer','Director');
select pg_temp.pr_check((select count(*)=1 from public.payroll_tax_certificates),'issuing the same certificate twice keeps one number');
select public.payroll_set_tax_identity(pg_temp.id(10),pg_temp.id(4),2090,'Ms.','Synthetic','Employee A','99/1','','','Synthetic District','Synthetic Province','10000',30000000,500000,450000);
select public.payroll_issue_tax_certificate(pg_temp.id(10),pg_temp.id(4),2090,'Synthetic Signer','Director');
select pg_temp.pr_check((select count(*)=2 and max(seq)=2 from public.payroll_tax_certificates)
  and (select employee_name='Mr. Synthetic Employee A' from public.payroll_tax_certificates where seq=1)
  and (select employee_name='Ms. Synthetic Employee A' from public.payroll_tax_certificates where seq=2),'a correction issues the next number and leaves the earlier certificate unchanged');
select pg_temp.pr_reject(pg_temp.issue(6,2090),'Employee tax identity is incomplete');
select public.payroll_set_tax_profile(pg_temp.id(10),pg_temp.id(4),2091,true,'0000000000001',0);
select public.payroll_set_tax_identity(pg_temp.id(10),pg_temp.id(4),2091,'','Synthetic','Employee A','','','','Synthetic District','Synthetic Province','10000',0,0,0);
select pg_temp.pr_reject(pg_temp.issue(4,2091),'No posted payments to certify');
select pg_temp.pr_reject(format($$select public.payroll_issue_tax_certificate(%L,%L,2090,' ','')$$,pg_temp.id(10),pg_temp.id(4)),'Invalid certificate');
select pg_temp.pr_check(not has_table_privilege('authenticated','public.payroll_tax_certificates','INSERT,UPDATE,DELETE'),'issued certificates have no direct writes');
select pg_temp.pr_check(not has_function_privilege('anon','public.payroll_issue_tax_certificate(uuid,uuid,integer,text,text)','EXECUTE')
  and not has_function_privilege('service_role','public.payroll_issue_tax_certificate(uuid,uuid,integer,text,text)','EXECUTE')
  and not has_function_privilege('anon','public.payroll_my_tax_certificates(uuid)','EXECUTE')
  and not has_function_privilege('anon','public.payroll_set_tax_identity(uuid,uuid,integer,text,text,text,text,text,text,text,text,text,bigint,bigint,bigint)','EXECUTE'),'anonymous and service role certificate commands denied');
-- Payroll staff without a finance role prepare identities but cannot issue.
reset role;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.id(10),pg_temp.id(3),'hr');
set local role authenticated;
select pg_temp.login(3);
select pg_temp.pr_check((select count(*)=2 from public.payroll_tax_certificates),'payroll staff read issued certificates');
select pg_temp.pr_reject(pg_temp.issue(4,2090),'issue withholding certificates');
reset role;
delete from public.user_roles where org_id=pg_temp.id(10) and user_id=pg_temp.id(3);
set local role authenticated;
-- An employee reads only their own certificates, and only through the function.
select pg_temp.login(4);
select pg_temp.pr_check((select count(*)=2 and max(seq)=2 and min(employee_id::text)=pg_temp.id(4)::text from public.payroll_my_tax_certificates(pg_temp.id(10))),'an employee reads their own certificates');
select pg_temp.pr_check((select count(*)=0 from public.payroll_tax_certificates),'an employee cannot read the certificate table');
select pg_temp.pr_check((select count(*)=0 from public.payroll_my_tax_certificates(pg_temp.id(20))),'no certificates through another workspace');
select pg_temp.pr_reject(pg_temp.issue(4,2090),'Payroll access required');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_identity(%L,%L,2090,'','A','B','','','','','','',0,0,0)$$,pg_temp.id(10),pg_temp.id(4)),'Payroll access required');
select pg_temp.login(4,null);
select pg_temp.pr_check((select count(*)=0 from public.payroll_my_tax_certificates(pg_temp.id(10))),'missing session assurance hides certificates');
select pg_temp.login(6);
select pg_temp.pr_check((select count(*)=0 from public.payroll_my_tax_certificates(pg_temp.id(10))),'another employee sees none of them');
select pg_temp.login(5);
select pg_temp.pr_check((select count(*)=0 from public.payroll_tax_certificates),'another tenant cannot read certificates');
select pg_temp.pr_reject(pg_temp.issue(4,2090),'Payroll access required');
select pg_temp.login(2);
select pg_temp.login(6);
select pg_temp.pr_check((select count(*)=0 from public.payroll_tax_profiles),'employees without payroll access see no tax declarations');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_profile(%L,%L,2090,true,'',0)$$,pg_temp.id(10),pg_temp.id(6)),'Payroll access required');
select pg_temp.login(5);
select pg_temp.pr_check((select count(*)=0 from public.payroll_tax_profiles),'another tenant cannot read tax declarations');
select pg_temp.pr_reject(format($$select public.payroll_set_tax_profile(%L,%L,2090,true,'',0)$$,pg_temp.id(10),pg_temp.id(4)),'Payroll access required');
select pg_temp.login(2,null);
select pg_temp.pr_check((select count(*)=0 from public.payroll_tax_profiles),'tax reads require session assurance');
reset role;
select pg_temp.pr_check((select count(*)=4 from public.audit_log where entity='payroll_tax_profile' and summary='Updated an annual employee tax declaration' and meta='{}'),'tax audit has no names, tax IDs or amounts');
select pg_temp.pr_reject(format('update public.payroll_tax_certificates set tax_satang=0 where org_id=%L',pg_temp.id(10)),'withholding certificate is locked');
select pg_temp.pr_reject(format('delete from public.payroll_tax_certificates where org_id=%L',pg_temp.id(10)),'withholding certificate is locked');
select pg_temp.pr_check((select count(*)=3 from public.audit_log where entity='payroll_tax_profile' and summary='Updated an employee tax filing identity' and meta='{}')
  and (select count(*)=2 from public.audit_log where entity='payroll_tax_certificate' and action='issued' and summary='Issued an annual withholding certificate' and meta='{}'),'identity and certificate audit rows carry no names, tax IDs or amounts');
select pg_temp.pr_check((select count(*)=18 from public.privacy_classification where table_name='payroll_tax_profiles')
  and (select count(*)=19 from public.privacy_classification where table_name='payroll_tax_certificates'),'tax profile and certificate columns are registered for privacy review');
rollback;
