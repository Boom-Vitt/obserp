-- Cancelling a case ("Cancelling a case" in docs/plans/workflow-engine-spec.md; 20261231100516 and …517). Synthetic people, sites and
-- numbers only, through the calls the app uses; tables are read directly only to prove what no call shows. Parallel sessions are in
-- db/tests/workflow-take-concurrency.test.mjs.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$ select ('b5180000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.org() returns uuid language sql immutable as $$ select pg_temp.u(900) $$;
create function pg_temp.sign_in(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(n))::text,true) $$;
create function pg_temp.call(n integer,q text) returns jsonb language plpgsql as $$
declare r jsonb;
begin
  perform pg_temp.sign_in(n);
  set local role authenticated;
  execute 'select to_jsonb(('||q||'))' into r;
  reset role;
  return r;
end $$;
create function pg_temp.refusal(n integer,q text) returns text language plpgsql as $$
begin
  perform pg_temp.call(n,q);
  return 'ok';
exception when others then
  return sqlstate||' '||sqlerrm;
end $$;
create function pg_temp.id(ref text) returns uuid language sql as $$
  select id from public.workflow_cases where org_id=pg_temp.org() and reference=ref and not is_test order by status='open' desc,revision desc limit 1 $$;
create function pg_temp.item(ref text,step text) returns uuid language sql as $$
  select id from public.work_items where case_id=pg_temp.id(ref) and step_key=step and not superseded $$;
create function pg_temp.act(n integer,fn text,id uuid,extra text default null) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.%s(%L,%L%s%s)',fn,pg_temp.org(),id,case when extra is null then '' else format(',%L',extra) end,
    case when fn in ('take_work','release_work','return_work','finish_work','report_work_problem') then format(',p_attempt=>%L',(select i.attempt from public.work_items i where i.id=$3)) else '' end)) $$;
create function pg_temp.take(n integer,ref text,step text) returns text language sql as $$ select pg_temp.act(n,'take_work',pg_temp.item(ref,step))->>'status' $$;
create function pg_temp.done(n integer,ref text,step text,outcome text default 'done') returns text language plpgsql as $$
declare id uuid:=pg_temp.item(ref,step);
begin
  perform pg_temp.act(n,'take_work',id);
  return pg_temp.act(n,'finish_work',id,outcome)->>'status';
end $$;
create function pg_temp.start(n integer,ref text,site text default 'BKK',insured boolean default true,event text default null) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge',ref,site,json_build_object('insured',insured),coalesce(event,gen_random_uuid()::text))) $$;
create function pg_temp.cancel_sql(ref text,progress text,reason text default 'wrong_number') returns text language sql as $$
  select format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),pg_temp.id(ref),reason,progress) $$;
create function pg_temp.cancel(n integer,ref text,progress text default 'none',reason text default 'wrong_number') returns text language sql as $$
  select pg_temp.refusal(n,pg_temp.cancel_sql(ref,progress,reason)) $$;
-- The case as a person finds it in "Open cases": "progress held refusal", or null.
create function pg_temp.offer(n integer,ref text) returns text language sql as $$
  select (c->>'progress')||' '||(c->>'held')||coalesce(' '||(c->>'refusal'),'') from jsonb_array_elements(pg_temp.call(n,format('public.my_cases(%L)',pg_temp.org()))->'cases') c
  where c->>'reference'=ref $$;
-- Work still open for a person, and work they are told was cancelled, as "step" in order.
create function pg_temp.sees(n integer,ref text,gone boolean default false) returns text language sql as $$
  select coalesce(string_agg(w->>'step_key',' ' order by w->>'step_key'),'') from jsonb_array_elements(pg_temp.call(n,format('public.my_work(%L,true)',pg_temp.org()))) w
  where w->>'reference'=ref and (w->'cancelled'<>'null')=gone $$;
create function pg_temp.poll() returns integer language plpgsql as $$
begin
  perform set_config('request.jwt.claims','',true);
  return public.fire_late_work();
end $$;
-- Unread alerts of one person, as "queued late cancelled" counts.
create function pg_temp.unread(n integer) returns text language sql as $$
  select concat_ws(' ',count(*) filter(where event='work_queued'),count(*) filter(where event='work_late'),count(*) filter(where event='work_cancelled'))
  from public.notifications where recipient_id=pg_temp.u(n) and read_at is null $$;

create temp table people(n integer primary key,role_key text,site text);
insert into people values (3,null,null),(10,'practitioner','BKK'),(11,'pharmacist','BKK'),(12,'ipd_billing','BKK'),(13,'ward_nurse','BKK'),(14,'ar_claims_acct','BKK'),
  (15,'cashier','BKK'),(16,'acct_manager','BKK'),(17,'ward_head','BKK'),(18,'pharmacy_head','BKK'),(19,'ward_nurse','BKK'),(20,'ward_nurse','HKT'),(21,'ward_head','HKT'),
  (22,'technology_ops',null),(23,'acct_manager','HKT');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.u(n),'synthetic-wfc-'||n||'@example.invalid',now() from (select n from people union all values (1),(2),(50)) x;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic cancel hospital','synthetic-wf-cancel'),(pg_temp.u(901),'Synthetic other hospital','synthetic-wf-cancel-other');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'BKK','Synthetic Bangkok'),(pg_temp.org(),'HKT','Synthetic Phuket');
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(1),'owner'),(pg_temp.org(),pg_temp.u(2),'admin'),(pg_temp.u(901),pg_temp.u(50),'owner');
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),'member' from people;
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),role_key from people where role_key is not null;
-- A hospital login may hold only its job role.
delete from public.user_roles where org_id=pg_temp.org() and role_key='member' and user_id in (select pg_temp.u(n) from people where role_key is not null);
select pg_temp.sign_in(1);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by) select pg_temp.org(),pg_temp.u(n),role_key,array[site],pg_temp.u(1) from people where site is not null;
select pg_temp.sign_in(2);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(2) where org_id=pg_temp.org();
update public.profiles set full_name='Synthetic Head Wipa' where id=pg_temp.u(17);
update public.profiles set full_name='Synthetic Nurse Mali' where id=pg_temp.u(13);
do $$ declare draft uuid:=pg_temp.call(1,format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge'))->>'version_id'; begin
  perform pg_temp.call(1,format('public.test_workflow(%L,%L)',pg_temp.org(),draft)),pg_temp.call(1,format('public.publish_workflow(%L,%L)',pg_temp.org(),draft));
end $$;

-- ── The nurse who typed the wrong number ────────────────────────────────────
select pg_temp.start(13,'AN-1',event=>'form-1'),pg_temp.take(11,'AN-1','medicine');
select is(pg_temp.offer(13,'AN-1'),'none 1','the nurse finds the case she started, though none of its work is hers');
select results_eq($$select c->>'opened_by_name',c->>'workflow_en',c->>'site_code',c->>'site_name',c->>'id' from jsonb_array_elements(pg_temp.call(13,format('public.my_cases(%L)',pg_temp.org()))->'cases') c$$,
  $$select 'Synthetic Nurse Mali','Discharge','BKK','Synthetic Bangkok',pg_temp.id('AN-1')::text$$,'with who started it and where');
select is(pg_temp.cancel(13,'AN-1',reason=>'bored'),'22023 invalid_reason','a reason comes from the list');
select is(pg_temp.refusal(13,format('public.cancel_case(%L,%L,null,%L)',pg_temp.org(),pg_temp.id('AN-1'),'none')),'22023 invalid_reason','and is required');
select is(pg_temp.cancel(13,'AN-1'),'ok','she cancels it');
select results_eq($$select status,closed_by,cancel_reason,closed_at is not null from public.workflow_cases where reference='AN-1'$$,
  $$values ('cancelled',pg_temp.u(13),'wrong_number',true)$$,'the record keeps who, when and why');
select is((select string_agg(step_key||' '||status,', ' order by step_key) from public.work_items where case_id=pg_temp.id('AN-1')),'medicine cancelled, summary cancelled','its open work ends');
select is((select count(*) from public.work_item_events e join public.work_items i on i.id=e.work_item_id where i.case_id=pg_temp.id('AN-1') and e.kind='cancelled' and e.actor_id=pg_temp.u(13)),
  2::bigint,'each with its history');
select is((select string_agg(action||' '||actor_id||' '||(meta::text ~ 'wrong|AN-'),',') from public.audit_log where entity='workflow_case' and entity_id=pg_temp.id('AN-1') and action<>'created'),
  'cancelled '||pg_temp.u(13)||' false','the activity log says who, not why or which patient');
select is(pg_temp.cancel(13,'AN-1'),'ok','the same press again, after a lost answer, is harmless');
select is(pg_temp.cancel(13,'AN-1',reason=>'died'),'55000 work_changed','another reason does not rewrite the record');
select is(pg_temp.cancel(17,'AN-1'),'55000 work_changed','nor does a second person');
select is(pg_temp.offer(13,'AN-1'),null,'a cancelled case leaves the list');
select is(pg_temp.refusal(11,format('public.%s(%L,%L%s)',fn,pg_temp.org(),pg_temp.item('AN-1','medicine'),case fn when 'finish_work' then ',''done''' when 'report_work_problem' then ',''other''' else '' end)),
  '55000 work_changed',fn||' finds the work gone') from unnest(array['take_work','finish_work','release_work','report_work_problem']) fn;

-- ── Alerts and late timers end with it; people are told ─────────────────────
select is(pg_temp.unread(10)||' | '||pg_temp.unread(11),'0 0 0 | 0 0 1','the doctor has nothing unread, and the pharmacist who had taken the medicine is told once');
select results_eq($$select distinct message,link from public.notifications where org_id=pg_temp.org() and event='work_cancelled'$$,
  $$values ('Work you had was cancelled. / งานของคุณถูกยกเลิก','/my-work')$$,'in fixed words without a number, name or reason');
update public.work_items set created_at=created_at-interval '9 hours',due_at=due_at-interval '9 hours' where case_id=pg_temp.id('AN-1');
select is(pg_temp.poll(),0,'cancelled work is never late');
select is(pg_temp.sees(10,'AN-1')||'|'||pg_temp.sees(11,'AN-1')||'|'||pg_temp.sees(10,'AN-1',true)||'|'||pg_temp.sees(11,'AN-1',true),'|||medicine','only the pharmacist still sees it, as cancelled');
select is((select (w->'cancelled')-'at'||jsonb_build_object('can',w->'can_take','finish',w->'can_finish') from jsonb_array_elements(pg_temp.call(11,format('public.my_work(%L,false)',pg_temp.org()))) w),
  '{"name":"Synthetic Nurse Mali","reason":"wrong_number","can":false,"finish":false}'::jsonb,'with who and why, and nothing to press but "got it"');
select pg_temp.call(19,format('public.confirm_cancelled_work(%L,%L)',pg_temp.org(),pg_temp.item('AN-1','medicine')));
select is(pg_temp.sees(11,'AN-1',true),'medicine','nobody confirms it for someone else');
select pg_temp.act(11,'confirm_cancelled_work',pg_temp.item('AN-1','medicine')) from generate_series(1,2);
select is(pg_temp.sees(11,'AN-1',true)||'|'||pg_temp.unread(11),'|0 0 0','until the pharmacist confirms it; pressing twice is harmless');

-- ── The same number again ───────────────────────────────────────────────────
select is(pg_temp.refusal(13,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge','AN-1','BKK','{"insured":true}','form-1')),'55000 work_changed',
  'the old form never says "already started" about a cancelled case');
select is(pg_temp.start(13,'AN-1')->'created','true'::jsonb,'a new form starts the same number again');
select is((select count(*) from public.workflow_cases where reference='AN-1'),2::bigint,'as a case of its own');
select is(pg_temp.refusal(13,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge','AN-1','BKK','{"insured":true}','form-1')),
  '55000 work_changed','retrying the cancelled form must not attach it to the replacement admission');

-- ── Who may, and until when ─────────────────────────────────────────────────
create function pg_temp.offers(ref text) returns text language sql as $$
  select coalesce(string_agg(n||': '||o,', ' order by n),'') from (select n,pg_temp.offer(n,ref) as o from (select n from people where role_key<>'technology_ops' union all values (1),(2)) x) y where o is not null $$;
select is(pg_temp.refusal(n,format('public.my_cases(%L)',pg_temp.org())),'42501 work_forbidden','no list without work access') from unnest(array[22,50]) n;
create function pg_temp.answers(ref text,progress text) returns text language sql as $$
  select string_agg(a||' '||who,'; ' order by a) from (select a,string_agg(n::text,',' order by n) as who from (
    select n,pg_temp.cancel(n,ref,progress,'bored') as a from (select n from people union all values (1),(2),(50)) x) y group by a) z $$;
-- The reason is checked last, so "invalid_reason" marks a person who may cancel.
select is(pg_temp.offers('AN-1'),'13: none 0, 17: none 0, 19: none 0','before anything is finished: the starter''s team and the ward head; owner and admin see no number where there is a ward head');
select is(pg_temp.answers('AN-1','none'),'22023 invalid_reason 13,17,19; P0002 work_not_found 1,2,3,10,11,12,14,15,16,18,20,21,22,23,50',
  'nobody else, and not another site, the IT team or another organisation');
select is(pg_temp.cancel(13,'AN-1','started'),'55000 work_changed','the case must be as the screen showed it');
select pg_temp.done(11,'AN-1','medicine');
select is(pg_temp.offers('AN-1'),'13: started 0 case_in_progress, 17: started 0, 18: started 0 work_not_found',
  'once medicine is finished only the ward head may cancel; the pharmacy head sees it for reversal only');
select is(pg_temp.call(18,format('public.my_cases(%L)',pg_temp.org()))#>>'{cases,0,reversible,0,step_key}','medicine','the pharmacy head can reverse the finished medicine step');
select is(pg_temp.answers('AN-1','started'),'22023 invalid_reason 17; 55000 case_in_progress 13,19; P0002 work_not_found 1,2,3,10,11,12,14,15,16,18,20,21,22,23,50','and so is the team');
select is(pg_temp.cancel(17,'AN-1'),'55000 work_changed','a ward head whose screen still says nothing is finished looks again first');
select pg_temp.done(12,'AN-1','bill'),pg_temp.done(10,'AN-1','summary'),pg_temp.done(14,'AN-1','check_pack'),pg_temp.done(14,'AN-1','send'),pg_temp.done(14,'AN-1','record_reply','more_info');
select is(pg_temp.offer(17,'AN-1'),'claim 0','a claim that was sent stays sent when the insurer asks for more');
select pg_temp.done(14,'AN-1','check_pack'),pg_temp.done(14,'AN-1','send'),pg_temp.done(14,'AN-1','record_reply','accept');
select is(pg_temp.take(15,'AN-1','collect'),'taken','the cashier starts to collect');
select is(pg_temp.offers('AN-1'),'13: money 1 case_money_taken, 16: money 1, 17: money 1 case_money_taken',
  'from then on it is for the accounting manager of that site');
select is(pg_temp.answers('AN-1','money'),'22023 invalid_reason 16; 55000 case_money_taken 13,17,19; P0002 work_not_found 1,2,3,10,11,12,14,15,18,20,21,22,23,50','the ward may not end it');
select pg_temp.call(15,format('public.release_work(%L,%L,p_not_done=>true)',pg_temp.org(),pg_temp.item('AN-1','collect')));
select is(pg_temp.offer(17,'AN-1'),'claim 0','given back before any money was taken, the ward head may again');
select pg_temp.done(15,'AN-1','collect');
select is(pg_temp.cancel(17,'AN-1','claim'),'55000 case_money_taken','money taken while the ward head was reading is noticed');
select is(pg_temp.cancel(16,'AN-1','money','patient_stays'),'ok','the accounting manager cancels once the money is settled');
select is(pg_temp.sees(15,'AN-1',true)||'|'||pg_temp.unread(15),'collect|0 0 1','the cashier who took the money is told, and keeps it in sight');
select is((select count(*) from public.notifications where recipient_id=pg_temp.u(14) and event='work_cancelled'),1::bigint,'the claims officer once, for all rounds and steps');
select is((select count(*) from public.notifications where org_id=pg_temp.org() and event='work_cancelled' and work_item_id in (select id from public.work_items where case_id=pg_temp.id('AN-1'))),
  2::bigint,'and nobody else');
select is((select count(*) from public.work_items where case_id=pg_temp.id('AN-1') and status='done'),10::bigint,'finished work keeps its history');
-- Access ends what they see, as everywhere.
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(15);
select is(pg_temp.sees(15,'AN-1',true)||'|'||pg_temp.unread(15),'|0 0 0','a cashier who leaves the site no longer sees it');

-- The starter lost the role: her team no longer stands in for her, the ward head does. The person who cancels is not told about it.
select pg_temp.start(13,'AN-2'),pg_temp.done(11,'AN-2','medicine'),pg_temp.take(13,'AN-2','teach'),pg_temp.start(13,'AN-3');
select is(pg_temp.refusal(13,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge','AN-3','BKK','{"insured":true}','form-1')),
  '22023 invalid_reference','an occupied reference cannot mask an event key for a different admission');
select is(pg_temp.offer(17,'AN-2')||' | '||pg_temp.offer(19,'AN-3'),'started 1 | none 0','two more cases');
select is(pg_temp.cancel(17,'AN-2','started','died'),'ok','the ward head cancels an older case whose steps are not hers');
select is(pg_temp.sees(13,'AN-2',true),'teach','the nurse who was teaching is told');
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(13);
select is(pg_temp.offers('AN-3'),'17: none 0','when the starter has left the ward, the ward head remains');
select is(pg_temp.cancel(2,'AN-3','none','transferred'),'P0002 work_not_found','an admin does not see it');
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(17);
select is(pg_temp.cancel(2,'AN-3','none','transferred'),'ok','until the ward has no head: then an admin stands in');

-- ── Not for other cases ─────────────────────────────────────────────────────
insert into public.hr_leave_allowances(org_id,employee_id,manager_id,year,quota_days) values(pg_temp.org(),pg_temp.u(3),pg_temp.u(2),extract(year from now() at time zone 'Asia/Bangkok'),10);
insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at) values(pg_temp.u(700),pg_temp.org(),'EXP-C-1',pg_temp.u(3),'Synthetic claim','submitted',now());
select is(pg_temp.cancel(1,'EXP-C-1')||' | '||coalesce(pg_temp.offer(1,'EXP-C-1'),'-'),'P0002 work_not_found | -','an expense follows its claim and is never cancelled here');
create temp table trial as select private.workflow_open(pg_temp.org(),(select live_version_id from public.workflow_definitions where org_id=pg_temp.org() and key='discharge'),
  'BKK','TEST-C','{"insured":false}','test-c',pg_temp.u(1),now(),p_test=>true) as id;
select is(pg_temp.refusal(1,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),(select id from trial),'other','none')),'P0002 work_not_found','nor is a test run');
select is((select count(*) from pg_proc p where p.pronamespace='public'::regnamespace and p.proname in ('my_cases','cancel_case','confirm_cancelled_work')
  and has_function_privilege('authenticated',p.oid,'EXECUTE') and not has_function_privilege('anon',p.oid,'EXECUTE') and not has_function_privilege('service_role',p.oid,'EXECUTE')),3::bigint,'only signed-in people may call');

-- ── Measurement ─────────────────────────────────────────────────────────────
create function pg_temp.measures() returns jsonb language sql as $$
  select pg_temp.call(1,format('public.workflow_metrics(%L,%L,%L,%L)',pg_temp.org(),'discharge',(now() at time zone 'Asia/Bangkok')::date,(now() at time zone 'Asia/Bangkok')::date)) $$;
select is(pg_temp.measures()-'steps','{"cases_done":0,"cases_cancelled":4,"case_minutes_median":null}'::jsonb,'cancelled cases are a count of their own');
select is((select string_agg(distinct (s->>'samples')||(s->>'returned')||(s->>'late'),' ') from jsonb_array_elements(pg_temp.measures()->'steps') s),'000','and in no other figure');
select pg_temp.start(1,'AN-4',insured=>false),pg_temp.done(11,'AN-4','medicine');
select is((select s->'samples' from jsonb_array_elements(pg_temp.measures()->'steps') s where s->>'key'='medicine'),'1'::jsonb,'work of an open case is measured as before');

-- HKT has a ward but neither a doctor nor a pharmacist. BKK has both.
create function pg_temp.needs_staff(n integer,ref text) returns jsonb language sql as $$
  select c->'needs_staff' from jsonb_array_elements(pg_temp.call(n,format('public.my_cases(%L)',pg_temp.org()))->'cases') c
  where c->>'id'=pg_temp.id(ref)::text $$;
select is(pg_temp.start(19,'AN-5','BKK',false)->'needs_staff','[]'::jsonb,'waiting for someone to take work is not a staffing problem');
select is(pg_temp.needs_staff(19,'AN-5'),'[]'::jsonb,'nor is it in Open cases');
select is(pg_temp.start(20,'AN-6','HKT',false,'form-6')->'needs_staff',
  '[{"name_th":"เตรียมยากลับบ้าน","name_en":"Prepare take-home medicine"},{"name_th":"ลงนามสรุปการรักษา","name_en":"Sign the summary"}]'::jsonb,
  'the receipt names only the active steps with no eligible team member, earliest due first');
select is(jsonb_array_length(pg_temp.start(20,'AN-6','HKT',false,'form-6')->'needs_staff'),2,'the opener still sees both steps on retry');
select is(jsonb_array_length(pg_temp.needs_staff(20,'AN-6')),2,'and in Open cases');
select is(jsonb_array_length(pg_temp.needs_staff(21,'AN-6')),2,'the ward head sees them too');
select is(pg_temp.needs_staff(19,'AN-6'),null,'no details at another branch');
select is(pg_temp.start(1,'AN-6','HKT',false,'form-6')->'needs_staff',null,'typing a number or replaying another person’s event reveals no steps');
select is(pg_temp.take(1,'AN-6','medicine'),'taken','an owner can still cover triage');
select is(pg_temp.needs_staff(20,'AN-6'),'[{"name_th":"ลงนามสรุปการรักษา","name_en":"Sign the summary"}]'::jsonb,'a step in someone’s hands no longer needs cover');
select pg_temp.sign_in(1);
update public.staff_role_bindings set active=false,approved_by=null,site_codes=array['BKK','HKT'] where org_id=pg_temp.org() and user_id=pg_temp.u(10) and role_key='practitioner';
select pg_temp.sign_in(2);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(2) where org_id=pg_temp.org() and user_id=pg_temp.u(10) and role_key='practitioner';
select is(pg_temp.needs_staff(20,'AN-6'),'[]'::jsonb,'adding the missing role clears the warning even before the work is taken');

select * from finish();
rollback;
