-- Fake identities only. Run on CI's disposable database after every migration.
begin;
create function pg_temp.check_hr(ok boolean,label text) returns void language plpgsql as $$ begin if ok is distinct from true then raise exception 'FAILED: %',label; end if; end $$;
create function pg_temp.reject_hr(statement text,pattern text) returns void language plpgsql as $$ begin
  begin execute statement; exception when others then if sqlerrm ~ pattern then return; end if; raise; end;
  raise exception 'Expected failure: %',statement;
end; $$;
insert into auth.users(id) values('33690000-0000-4000-8000-000000000001'),('33690000-0000-4000-8000-000000000002'),('33690000-0000-4000-8000-000000000003'),('33690000-0000-4000-8000-000000000004');
insert into public.organizations(id,name,slug) values('33690000-0000-4000-8000-000000000010','Synthetic Leave Policy','synthetic-leave-policy');
insert into public.memberships(org_id,user_id,role) values
('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000001','owner'),
('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000002','member'),
('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000003','member'),
('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000004','member');
-- 20261231098820: plain members no longer hold HR; the staff here work in the HR module through the hr role.
insert into public.user_roles(org_id,user_id,role_key) select org_id,user_id,'hr' from public.memberships where org_id='33690000-0000-4000-8000-000000000010' and role='member';
set local role authenticated;
select set_config('request.jwt.claims','{"sub":"33690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select public.hr_set_leave_allowance('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000002',2020,'33690000-0000-4000-8000-000000000003',20);
select public.hr_set_leave_allowance('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000002',2021,'33690000-0000-4000-8000-000000000003',0);
select public.hr_set_leave_allowance('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000002',2090,'33690000-0000-4000-8000-000000000003',10);
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_policy','{"year":2020,"exclude_weekends":false,"monthly_half_days":2,"carry_limit_half_days":0}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_policy','{"year":2021,"exclude_weekends":false,"monthly_half_days":0,"carry_limit_half_days":10}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_policy','{"year":2090,"exclude_weekends":true,"monthly_half_days":2,"carry_limit_half_days":10}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_type','{"id":"33690000-0000-4000-8000-000000000021","name":"Synthetic annual leave"}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_holiday','{"day":"2090-03-06","name":"Synthetic holiday"}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','accrue_leave','{"year":2020,"employee_id":"33690000-0000-4000-8000-000000000002"}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','accrue_leave','{"year":2020,"employee_id":"33690000-0000-4000-8000-000000000002"}');
select pg_temp.check_hr((select accrued_half_days=24 and accrued_month=12 from public.hr_leave_allowances where year=2020),'completed months credit once');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','accrue_leave','{"year":2090,"employee_id":"33690000-0000-4000-8000-000000000002"}');
select pg_temp.check_hr((select accrued_half_days=0 and accrued_month=0 from public.hr_leave_allowances where year=2090),'future months do not accrue');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','carry_leave','{"year":2021,"employee_id":"33690000-0000-4000-8000-000000000002"}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','carry_leave','{"year":2021,"employee_id":"33690000-0000-4000-8000-000000000002"}');
select pg_temp.check_hr((select carried_half_days=10 and carry_applied from public.hr_leave_allowances where year=2021),'carry cap applies once');
select pg_temp.check_hr((select carried_out_half_days=10 from public.hr_leave_allowances where year=2020),'carry deducts source balance once');
select pg_temp.reject_hr($$select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_policy','{"year":2020,"exclude_weekends":false,"monthly_half_days":4,"carry_limit_half_days":0}')$$,'locked');
select pg_temp.check_hr(not has_table_privilege('authenticated','public.hr_leave_policies','INSERT,UPDATE,DELETE'),'policy has no direct writes');
select pg_temp.check_hr(not has_function_privilege('anon','public.hr_leave_policy_command(uuid,text,jsonb)','EXECUTE'),'anonymous cannot configure leave');
select set_config('request.jwt.claims','{"sub":"33690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.reject_hr($$select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','accrue_leave','{"year":2020,"employee_id":"33690000-0000-4000-8000-000000000002"}')$$,'administrator');
select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000031','2090-03-03','Synthetic leave','2090-03-08',false,'33690000-0000-4000-8000-000000000021');
select pg_temp.check_hr((select charged_half_days=6 and extra_days=5 from public.hr_leave_requests where id='33690000-0000-4000-8000-000000000031'),'range excludes weekend and holiday and stores charged days');
select pg_temp.reject_hr($$select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000032','2090-03-04','Synthetic weekend')$$,'overlap|working date');
select pg_temp.check_hr((select count(*)=0 from public.notifications),'employee does not see manager notification');
select set_config('request.jwt.claims','{"sub":"33690000-0000-4000-8000-000000000003","aal":"aal2","role":"authenticated"}',true);
select pg_temp.check_hr((select count(*)=1 from public.notifications where event='hr_approval_requested'),'manager gets one generic in-app request');
select pg_temp.check_hr(not exists(select 1 from public.notifications where message like '%Synthetic leave%'),'notification omits reason');
select public.hr_transition_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000031','approved');
select public.hr_transition_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000031','approved');
select set_config('request.jwt.claims','{"sub":"33690000-0000-4000-8000-000000000002","aal":"aal2","role":"authenticated"}',true);
select pg_temp.check_hr((select count(*)=1 from public.notifications where event='hr_request_changed'),'idempotent decision notifies employee once');
select set_config('request.jwt.claims','{"sub":"33690000-0000-4000-8000-000000000001","aal":"aal2","role":"authenticated"}',true);
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','delete_holiday','{"day":"2090-03-06"}');
select pg_temp.check_hr((select charged_half_days=6 from public.hr_leave_requests where id='33690000-0000-4000-8000-000000000031'),'calendar edits cannot alter historical reservations');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_type','{"id":"33690000-0000-4000-8000-000000000022","name":"ลาป่วย"}');
select pg_temp.check_hr((select quota_days is null from public.hr_leave_types where id='33690000-0000-4000-8000-000000000022'),'leave type defaults to null quota_days');
select public.hr_set_leave_allowance('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000001',2090,'33690000-0000-4000-8000-000000000003',15);
select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000039','2090-04-07','Synthetic sick leave','2090-04-07',false,'33690000-0000-4000-8000-000000000022');
select pg_temp.check_hr((
  select jsonb_agg(jsonb_build_object('type',b->>'leave_type','days',(b->>'remaining_days')::numeric) order by b->>'leave_type')
    = '[{"days":14.0,"type":"annual"}]'::jsonb
  from jsonb_array_elements(public.erp_ess_me('33690000-0000-4000-8000-000000000010')->'leave_balances') b where b->>'year'='2090'
),'unconfigured quota-less type shows no invented balance');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_type','{"id":"33690000-0000-4000-8000-000000000022","name":"ลาป่วย","quota_days":30}');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_type','{"id":"33690000-0000-4000-8000-000000000023","name":"ลากิจ"}');
select pg_temp.check_hr((
  select jsonb_agg(jsonb_build_object('type',b->>'leave_type','days',(b->>'remaining_days')::numeric) order by b->>'leave_type')
    = '[{"days":15.0,"type":"annual"},{"days":29.0,"type":"ลาป่วย"}]'::jsonb
  from jsonb_array_elements(public.erp_ess_me('33690000-0000-4000-8000-000000000010')->'leave_balances') b where b->>'year'='2090'
),'erp_ess_me returns configured per-leave-type balances and omits quota-less types');
select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000040','2090-05-01','Full annual after sick day','2090-05-21',false,'33690000-0000-4000-8000-000000000021');
select pg_temp.check_hr((
  select jsonb_agg(jsonb_build_object('type',b->>'leave_type','days',(b->>'remaining_days')::numeric) order by b->>'leave_type')
    = '[{"days":0.0,"type":"annual"},{"days":29.0,"type":"ลาป่วย"}]'::jsonb
  from jsonb_array_elements(public.erp_ess_me('33690000-0000-4000-8000-000000000010')->'leave_balances') b where b->>'year'='2090'
),'full annual allowance can still be submitted after quota-typed leave');
select pg_temp.reject_hr($$select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000041','2090-06-05','Annual pool exhausted',null,false,'33690000-0000-4000-8000-000000000023')$$,'No leave quota remaining');
select pg_temp.reject_hr($$select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000042','2090-07-03','Over sick quota','2090-08-12',false,'33690000-0000-4000-8000-000000000022')$$,'No leave quota remaining');
select public.hr_set_leave_allowance('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000001',2022,'33690000-0000-4000-8000-000000000003',5);
select public.hr_set_leave_allowance('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000001',2023,'33690000-0000-4000-8000-000000000003',0);
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','save_leave_policy','{"year":2023,"exclude_weekends":false,"monthly_half_days":0,"carry_limit_half_days":10}');
select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000043','2022-06-01','Quota-typed sick leave excluded from carry','2022-06-03',false,'33690000-0000-4000-8000-000000000022');
select public.hr_submit_leave('33690000-0000-4000-8000-000000000010','33690000-0000-4000-8000-000000000044','2022-06-10','Annual leave included in carry',null,false,'33690000-0000-4000-8000-000000000021');
select public.hr_leave_policy_command('33690000-0000-4000-8000-000000000010','carry_leave','{"year":2023,"employee_id":"33690000-0000-4000-8000-000000000001"}');
select pg_temp.check_hr((
  select carried_half_days=8 from public.hr_leave_allowances
  where org_id='33690000-0000-4000-8000-000000000010' and employee_id='33690000-0000-4000-8000-000000000001' and year=2023
),'carry_leave excludes quota-typed requests');
select pg_temp.check_hr((
  select carried_out_half_days=8 from public.hr_leave_allowances
  where org_id='33690000-0000-4000-8000-000000000010' and employee_id='33690000-0000-4000-8000-000000000001' and year=2022
),'carry_leave deducts only non-quota reservations from source year');
select set_config('request.jwt.claims','{"sub":"33690000-0000-4000-8000-000000000004","aal":"aal2","role":"authenticated"}',true);
select pg_temp.check_hr((select count(*)=0 from public.hr_leave_requests),'unrelated member cannot see requests');
select pg_temp.check_hr((select count(*)=0 from public.notifications),'unrelated member cannot see notifications');
select set_config('request.jwt.claims','{"sub":"33690000-0000-4000-8000-000000000002","role":"authenticated"}',true);
select pg_temp.check_hr((select count(*)=0 from public.hr_leave_types),'missing session assurance denies policy reads');
rollback;
