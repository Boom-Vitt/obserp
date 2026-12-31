-- Workflow engine (20261231100516_workflow_engine.sql, docs/plans/workflow-engine-spec.md ticket A).
-- Synthetic people, sites and numbers only. Everything goes through the calls the app uses; the tables are read
-- directly only to prove what no call shows (history, notifications, who is told). Parallel sessions are in
-- db/tests/workflow-take-concurrency.test.mjs.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$
  select ('b5160000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.org() returns uuid language sql immutable as $$ select pg_temp.u(900) $$;
create function pg_temp.sign_in(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(n))::text,true) $$;
-- One call as a person, as the server makes it.
create function pg_temp.call(n integer,q text) returns jsonb language plpgsql as $$
declare r jsonb;
begin
  perform pg_temp.sign_in(n);
  set local role authenticated;
  execute 'select to_jsonb(('||q||'))' into r;
  reset role;
  return r;
end $$;
-- The refusal of a call: "SQLSTATE message", or 'ok'.
create function pg_temp.refusal(n integer,q text) returns text language plpgsql as $$
begin
  perform pg_temp.call(n,q);
  return 'ok';
exception when others then
  return sqlstate||' '||sqlerrm;
end $$;
create function pg_temp.work(n integer,team boolean default true) returns setof jsonb language sql as $$
  select jsonb_array_elements(pg_temp.call(n,format('public.my_work(%L,%L)',pg_temp.org(),team))) $$;
-- What a person sees of one case: "step" or "step/round", in alphabetical order.
create function pg_temp.sees(n integer,ref text) returns text language sql as $$
  select coalesce(string_agg(w->>'step_key',' ' order by w->>'step_key'),'') from pg_temp.work(n) w where w->>'reference'=ref and w->'undo_until'='null' $$;
create function pg_temp.item(ref text,step text) returns uuid language sql as $$
  select i.id from public.work_items i join public.workflow_cases c on c.id=i.case_id
  where c.org_id=pg_temp.org() and c.reference=ref and i.step_key=step and not i.superseded
  order by c.opened_at desc,c.status='open' desc limit 1 $$;
create function pg_temp.act(n integer,fn text,id uuid,extra text default null) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.%s(%L,%L%s%s)',fn,pg_temp.org(),id,case when extra is null then '' else format(',%L',extra) end,
    case when fn in ('take_work','release_work','return_work','finish_work','report_work_problem') then format(',p_attempt=>%L',(select i.attempt from public.work_items i where i.id=$3)) else '' end)) $$;
create function pg_temp.act_refusal(n integer,fn text,id uuid,extra text default null) returns text language sql as $$
  select pg_temp.refusal(n,format('public.%s(%L,%L%s%s)',fn,pg_temp.org(),id,case when extra is null then '' else format(',%L',extra) end,
    case when fn in ('take_work','release_work','return_work','finish_work','report_work_problem') then format(',p_attempt=>%L',(select i.attempt from public.work_items i where i.id=$3)) else '' end)) $$;
-- Take, then finish.
create function pg_temp.done(n integer,ref text,step text,outcome text default 'done') returns text language plpgsql as $$
declare id uuid:=pg_temp.item(ref,step);
begin
  perform pg_temp.act(n,'take_work',id);
  return pg_temp.act(n,'finish_work',id,outcome)->>'status';
end $$;
create function pg_temp.start(n integer,ref text,site text,insured boolean,event text) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge',ref,site,json_build_object('insured',insured),event)) $$;
create function pg_temp.case_status(ref text) returns text language sql as $$
  select string_agg(status,' ' order by opened_at,status) from public.workflow_cases where org_id=pg_temp.org() and reference=ref $$;
create function pg_temp.told(n integer,e text) returns bigint language sql as $$
  select count(*) from public.notifications where recipient_id=pg_temp.u(n) and event=e $$;
-- Who still has an unread alert about one case, as "person event", in order.
create function pg_temp.unread(ref text) returns text language sql as $$
  select coalesce(string_agg(x,', ' order by x),'') from (select distinct right(n.recipient_id::text,12)::integer||' '||replace(n.event,'work_','') as x
    from public.notifications n join public.work_items i on i.id=n.work_item_id join public.workflow_cases c on c.id=i.case_id
    where n.org_id=pg_temp.org() and c.reference=ref and n.read_at is null) a $$;
-- The worker's call; its grant is checked below (postgres may not switch to ai_action_worker here).
create function pg_temp.poll() returns integer language plpgsql as $$
begin
  perform set_config('request.jwt.claims','',true);
  return public.fire_late_work();
end $$;
create function pg_temp.refusal_of_poll() returns text language plpgsql as $$
begin
  return pg_temp.poll()||' late';
exception when others then
  return sqlerrm;
end $$;
-- The clock cannot move inside one transaction, so the work gets older instead.
create function pg_temp.hours_pass(h integer) returns void language sql as $$
  update public.work_items set created_at=created_at-make_interval(hours=>h),due_at=due_at-make_interval(hours=>h) $$;
create function pg_temp.bind(n integer,role text,sites text[]) returns void language plpgsql as $$
begin
  perform pg_temp.sign_in(1);
  insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by) values(pg_temp.org(),pg_temp.u(n),role,sites,pg_temp.u(1));
  perform pg_temp.sign_in(2);
  update public.staff_role_bindings set active=true,approved_by=pg_temp.u(2) where org_id=pg_temp.org() and user_id=pg_temp.u(n) and role_key=role;
end $$;

create temp table people(n integer primary key,role_key text,site text);
insert into people values (3,null,null),(4,null,null),(5,null,null),(6,null,null),
  (10,'practitioner','BKK'),(11,'pharmacist','BKK'),(12,'ipd_billing','BKK'),(13,'ward_nurse','BKK'),(14,'ar_claims_acct','BKK'),
  (15,'cashier','BKK'),(16,'acct_manager','BKK'),(17,'ward_head','BKK'),(18,'pharmacy_head','BKK'),(19,'ward_nurse','BKK'),
  (20,'ward_nurse','HKT'),(21,'ward_head','HKT'),(22,'ward_nurse',null),(23,'acct_manager','HKT'),(24,'pharmacist','HKT'),(25,'practitioner','HKT');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.u(n),'synthetic-wf-'||n||'@example.invalid',now() from (select n from people union all values (1),(2),(50)) x;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic workflow hospital','synthetic-workflow'),(pg_temp.u(901),'Synthetic other hospital','synthetic-workflow-other');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'BKK','Synthetic Bangkok'),(pg_temp.org(),'HKT','Synthetic Phuket');
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(1),'owner'),(pg_temp.org(),pg_temp.u(2),'admin'),(pg_temp.u(901),pg_temp.u(50),'owner');
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),'member' from people;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.u(901),pg_temp.u(50),'ward_nurse');
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),role_key from people where role_key is not null;
-- A hospital login may hold only its job role.
delete from public.user_roles where org_id=pg_temp.org() and role_key='member' and user_id in (select pg_temp.u(n) from people where role_key is not null);
select pg_temp.bind(n,role_key,array[site]) from people where site is not null;
insert into public.hr_leave_allowances(org_id,employee_id,manager_id,year,quota_days)
  values(pg_temp.org(),pg_temp.u(3),pg_temp.u(4),extract(year from now() at time zone 'Asia/Bangkok'),10);

-- ── The database boundary ───────────────────────────────────────────────────
select is((select count(*) from pg_class where oid in ('public.workflow_definitions'::regclass,'public.workflow_versions'::regclass,
  'public.workflow_cases'::regclass,'public.work_items'::regclass,'public.work_item_events'::regclass) and relrowsecurity and relforcerowsecurity),5::bigint,'every table forces row security');
select is_empty($$select t,r,p from unnest(array['workflow_definitions','workflow_versions','workflow_cases','work_items','work_item_events']) t,
  unnest(array['anon','authenticated','service_role','ai_action_worker']) r,unnest(array['SELECT','INSERT','UPDATE','DELETE','TRUNCATE']) p
  where has_table_privilege(r,'public.'||t,p)$$,'no API role can touch a table directly');
select is_empty($$select p.proname from pg_proc p where p.pronamespace='private'::regnamespace and (p.proname like 'work\_%' or p.proname like 'workflow\_%')
  and (p.prosrc like '%work_items%' or p.prosrc like '%workflow_%') and has_function_privilege('authenticated',p.oid,'EXECUTE')$$,'no engine function can be called directly');
select ok(has_function_privilege('ai_action_worker','public.fire_late_work()','EXECUTE') and not has_function_privilege('authenticated','public.fire_late_work()','EXECUTE')
  and not has_function_privilege('anon','public.my_work(uuid,boolean)','EXECUTE'),'only the worker polls, and nobody anonymous reads work');
select is(pg_temp.refusal(50,format('public.my_work(%L,true)',pg_temp.org())),'42501 work_forbidden','another organisation cannot ask for work');

-- ── A receipt: saved, sent, decided ─────────────────────────────────────────
create temp table claim(label text primary key,id uuid,number text);
create function pg_temp.save_receipt(p_label text) returns void language plpgsql as $$
declare r record;
begin
  perform pg_temp.sign_in(3);
  select * into r from public.capture_expense_claim(pg_temp.org(),gen_random_uuid(),'Synthetic receipt',current_date,'other','Synthetic taxi',12050+(select count(*) from claim));
  insert into claim values(p_label,r.claim_id,r.claim_number);
end $$;
create function pg_temp.claim_to(n integer,p_label text,s text,note text default null) returns void language plpgsql as $$
begin
  perform pg_temp.call(n,format('public.transition_expense_claim(%L,%L,%L,%L)::text',pg_temp.org(),(select id from claim where label=p_label),s,note));
end $$;
create function pg_temp.ref(p_label text) returns text language sql as $$ select number from claim where label=p_label $$;

select pg_temp.save_receipt('a');
select is(pg_temp.case_status(pg_temp.ref('a')),null,'a saved receipt is a draft and starts no work');
select pg_temp.claim_to(3,'a','submitted');
select is(pg_temp.sees(4,pg_temp.ref('a')),'review','the assigned manager sees the submitted receipt');
select is((select array_agg(n) from unnest(array[1,2,3,5,13,16]) n where pg_temp.sees(n,pg_temp.ref('a'))<>''),null,'nobody else sees it, owner and admin included');
select is((select count(*) from pg_temp.work(4,false) w where w->>'reference'=pg_temp.ref('a')),1::bigint,'it is in the manager''s own list');
select results_eq($$select w->>'link',w->'mine',w->'can_finish',w->>'workflow_key',w->'role_key',w->>'status' from pg_temp.work(4) w where w->>'reference'=pg_temp.ref('a')$$,
  $$select '/expenses/'||id,'true'::jsonb,'false'::jsonb,'expense_approval','null'::jsonb,'queued' from claim where label='a'$$,'it links to the claim and cannot be finished from the list');
select is(pg_temp.told(4,'hr_approval_requested'),1::bigint,'the manager is told once, by the claim');
select is(pg_temp.told(4,'work_queued'),0::bigint,'and not a second time by the workflow');
select is(pg_temp.act_refusal(2,'take_work',pg_temp.item(pg_temp.ref('a'),'review')),'P0002 work_not_found','an admin cannot take the manager''s work');
select is(pg_temp.act_refusal(4,'finish_work',pg_temp.item(pg_temp.ref('a'),'review'),'approved'),'22023 work_decided_elsewhere','finishing never approves money');
select is(pg_temp.act_refusal(4,'report_work_problem',pg_temp.item(pg_temp.ref('a'),'review'),'other'),'22023 work_decided_elsewhere','nor does a problem move the decision to someone else');
select is(pg_temp.act(4,'take_work',pg_temp.item(pg_temp.ref('a'),'review'))->>'status','taken','the manager may take it');
-- Sent back, reopened and sent again in one go, then approved.
select pg_temp.claim_to(4,'a','rejected','Synthetic: add the receipt');
select is(pg_temp.case_status(pg_temp.ref('a')),'done','returning the claim closes the case');
select is(pg_temp.sees(4,pg_temp.ref('a')),'','and empties the manager''s list');
select pg_temp.claim_to(3,'a','draft'),pg_temp.claim_to(3,'a','submitted');
select is(pg_temp.case_status(pg_temp.ref('a')),'done open','the second submission opens a second case');
select is(pg_temp.sees(4,pg_temp.ref('a')),'review','for the assigned manager');
select pg_temp.claim_to(3,'a','submitted');
update public.expense_claims set status='submitted' where id=(select id from claim where label='a');
select is(pg_temp.case_status(pg_temp.ref('a')),'done open','a repeated submission opens nothing');
select pg_temp.claim_to(4,'a','approved');
select is(pg_temp.case_status(pg_temp.ref('a')),'done done','approval closes the second case');
select results_eq($$select i.outcome from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.reference=pg_temp.ref('a') order by c.event_key$$,
  $$values ('rejected'),('approved')$$,'each case keeps its own decision');
select pg_temp.save_receipt('b'),pg_temp.claim_to(3,'b','submitted'),pg_temp.claim_to(3,'b','draft');
select is(pg_temp.case_status(pg_temp.ref('b')),'cancelled','withdrawing a claim cancels its case');
select pg_temp.claim_to(3,'b','submitted'),pg_temp.claim_to(3,'b','draft'),pg_temp.claim_to(3,'b','submitted');
select is((select count(*) from public.workflow_cases where reference=pg_temp.ref('b') and status='open'),1::bigint,'sending it twice in one transaction leaves one open case');
-- A claim written as submitted (an import) also starts work.
insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at)
  values(pg_temp.u(700),pg_temp.org(),'EXP-IMPORT-1',pg_temp.u(3),'Synthetic imported claim','submitted',now());
select is(pg_temp.sees(4,'EXP-IMPORT-1'),'review','a claim inserted as submitted starts work too');

-- The manager changes while the claim waits.
update public.hr_leave_allowances set manager_id=pg_temp.u(5) where org_id=pg_temp.org() and employee_id=pg_temp.u(3);
select pg_temp.poll();
select is(pg_temp.sees(4,'EXP-IMPORT-1')||'|'||pg_temp.sees(5,'EXP-IMPORT-1'),'|review','the work follows a changed manager');
-- The manager leaves: triage, where owners and admins see it but cannot take it.
update public.memberships set deactivated_at=now() where org_id=pg_temp.org() and user_id=pg_temp.u(5);
select results_eq($$select w->'triage',w->'can_take' from pg_temp.work(1) w where w->>'reference'='EXP-IMPORT-1'$$,$$values ('true'::jsonb,'false'::jsonb)$$,
  'a claim whose manager left is shown to the owner, read only');
select is(pg_temp.act_refusal(1,'take_work',pg_temp.item('EXP-IMPORT-1','review')),'P0002 work_not_found','one person''s work is never taken by the owner, triage or not');
update public.memberships set deactivated_at=null where org_id=pg_temp.org() and user_id=pg_temp.u(5);
update public.hr_leave_allowances set manager_id=pg_temp.u(4) where org_id=pg_temp.org() and employee_id=pg_temp.u(3);
select pg_temp.poll();

-- Paused, broken or absent, the workflow never blocks a claim.
update public.workflow_definitions set paused=true where org_id=pg_temp.org() and key='expense_approval';
select pg_temp.save_receipt('paused'),pg_temp.claim_to(3,'paused','submitted');
select is(pg_temp.case_status(pg_temp.ref('paused')),null,'a paused workflow starts nothing');
select pg_temp.claim_to(4,'paused','approved');
select is((select status::text from public.expense_claims where id=(select id from claim where label='paused')),'approved','and the claim is decided as before');
update public.workflow_definitions set paused=false where org_id=pg_temp.org() and key='expense_approval';
create function pg_temp.break_engine() returns trigger language plpgsql as $$ begin raise exception 'synthetic engine failure'; end $$;
create trigger synthetic_break before insert or update on public.work_items for each row execute function pg_temp.break_engine();
set local client_min_messages=error;
select pg_temp.save_receipt('broken'),pg_temp.claim_to(3,'broken','submitted'),pg_temp.claim_to(4,'b','approved');
set local client_min_messages=notice;
drop trigger synthetic_break on public.work_items;
select results_eq($$select label,status::text from public.expense_claims join claim using(id) where label in ('b','broken') order by 1$$,
  $$values ('b','approved'),('broken','submitted')$$,'a failing engine blocks neither submitting nor deciding');
select is(pg_temp.sees(4,pg_temp.ref('b')),'review','the failed case is still open');
select pg_temp.poll();
select is(pg_temp.sees(4,pg_temp.ref('b')),'','until the poller repairs it');

-- ── Starting a discharge ────────────────────────────────────────────────────
create function pg_temp.start_refusal(n integer,key text,ref text,site text,facts text,event text default 'x') returns text language sql as $$
  select pg_temp.refusal(n,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),key,ref,site,facts,event)) $$;
-- Nobody edited the built-in draft, so one person may test and publish it (workflow_setup.sql covers the rest).
create function pg_temp.go_live(n integer,org uuid) returns text language plpgsql as $$
declare draft uuid:=pg_temp.call(n,format('public.workflow_draft(%L,%L)',org,'discharge'))->>'version_id';
begin
  perform pg_temp.call(n,format('public.test_workflow(%L,%L)',org,draft));
  return pg_temp.call(n,format('public.publish_workflow(%L,%L)',org,draft))->>'status';
end $$;
select is(pg_temp.call(1,format('public.start_options(%L)',pg_temp.org()))->'workflows','[]'::jsonb,'the built-in discharge is a draft at first');
select is(pg_temp.start_refusal(1,'discharge','AN-1','BKK','{"insured":true}'),'P0002 work_not_found','so no case starts');
select is((select jsonb_agg(jsonb_build_object(key,live_version_id is not null) order by key) from public.workflow_definitions where org_id=pg_temp.org()),
  '[{"discharge":false},{"expense_approval":true}]'::jsonb,'while expenses went live on first use');
select is(pg_temp.go_live(1,pg_temp.org()),'published','until it is tested and published');
select is(pg_temp.call(13,format('public.start_options(%L)',pg_temp.org())),
  '{"workflows":[{"key":"discharge","name_th":"เตรียมผู้ป่วยกลับบ้าน","name_en":"Discharge","facts":[{"key":"insured","name_th":"มีประกัน","name_en":"Insured"}]}],
    "sites":[{"site_code":"BKK","name":"Synthetic Bangkok"}],"paused":[],"leads":false,"many_cases":false}'::jsonb,'a ward nurse may start a discharge at her own site');
select is(jsonb_array_length(pg_temp.call(1,format('public.start_options(%L)',pg_temp.org()))->'sites'),2,'the owner may start one at every site');
select is(pg_temp.call(3,format('public.start_options(%L)',pg_temp.org())),'{"workflows":[],"sites":[],"paused":[],"leads":false,"many_cases":false}'::jsonb,'staff without a role in it may not');
select is(pg_temp.start_refusal(13,'discharge','AN-1','HKT','{"insured":true}'),'42501 work_forbidden','not at another site');
select is((select string_agg(n||' '||jsonb_array_length(o->'workflows')||' '||(o->'sites'->0->>'site_code')||' '||(o->>'leads'),', ' order by n) from (select n,pg_temp.call(n,format('public.start_options(%L)',pg_temp.org())) as o from unnest(array[16,17,18,21]) n) x where o->'workflows'<>'[]'),
  '17 1 BKK true, 21 1 HKT true','a ward head may start one at her site; other supervisors may not');
select is(pg_temp.start_refusal(22,'discharge','AN-1','BKK','{"insured":true}'),'42501 work_forbidden','not without a site binding');
select is(pg_temp.start_refusal(3,'discharge','AN-1','BKK','{"insured":true}'),'42501 work_forbidden','not without a role');
select is(pg_temp.start_refusal(13,'discharge','AN-1',null,'{"insured":true}'),'42501 work_forbidden','a site is required when there are sites');
select is(pg_temp.start_refusal(13,'discharge','AN-1','NOPE','{"insured":true}'),'P0002 work_not_found','an unknown site');
select is(pg_temp.start_refusal(13,'expense_approval','AN-1','BKK','{}'),'P0002 work_not_found','an expense case is never started by hand');
select is(pg_temp.start_refusal(13,'discharge','Somchai Jaidee','BKK','{"insured":true}'),'22023 invalid_reference','a name is not a reference');
select is(pg_temp.start_refusal(13,'discharge','AN-1','BKK',f),'22023 invalid_facts','facts must be exactly the workflow''s: '||f)
  from unnest(array['{}','{"insured":"yes"}','{"insured":true,"vip":true}','[]','{"insured":null}']) f;

-- ── Insured, from start to end ──────────────────────────────────────────────
select is(pg_temp.start(13,'AN-100','BKK',true,'e-100')->'created','true'::jsonb,'a nurse starts a discharge');
select is(pg_temp.start(13,'AN-100','BKK',true,'e-100')->'created','false'::jsonb,'the same event starts nothing new');
select is(pg_temp.case_status('AN-100'),'open','so there is one case');
-- One open case per admission, whatever the event.
select is(pg_temp.start(19,'AN-100','BKK',true,'e-101'),jsonb_build_object('created',false,'case_id',(select id from public.workflow_cases where reference='AN-100')),
  'a colleague who starts the same admission gets the open case');
select is(pg_temp.start(13,'an-100','BKK',true,'e-104')->'created','false'::jsonb,'small letters are the same admission');
select is(pg_temp.start_refusal(13,'discharge','AN-100','BKK','{"insured":false}','e-102'),'55000 case_facts_differ','a different insurance answer is noticed');
select is(pg_temp.start_refusal(13,'discharge','AN-100','BKK','{"insured":false}','e-100'),'55000 case_facts_differ','also under the first event key');
select is(pg_temp.start_refusal(13,'discharge','AN-101','BKK','{"insured":true}','e-100'),'22023 invalid_reference','an event key never answers with another admission''s case');
select is(pg_temp.case_status('AN-100'),'open','there is still one case');
select is(pg_temp.sees(10,'AN-100')||'|'||pg_temp.sees(11,'AN-100')||'|'||pg_temp.sees(13,'AN-100')||'|'||pg_temp.sees(14,'AN-100'),'summary|medicine||','the first roles see their own step only');
select is(pg_temp.told(10,'work_queued')||' '||pg_temp.told(11,'work_queued')||' '||pg_temp.told(13,'work_queued'),'1 1 0','and are told');
select results_eq($$select distinct message,link from public.notifications where org_id=pg_temp.org() and event='work_queued'$$,
  $$values ('You have new work. / คุณมีงานใหม่','/my-work')$$,'the text holds no reference, name or amount');
select is_empty($$select 1 from public.audit_log where org_id=pg_temp.org() and entity in ('work_item','workflow_case') and (summary||meta::text) like '%AN-100%'$$,'nor does the activity log');
select is(pg_temp.act(11,'take_work',pg_temp.item('AN-100','medicine'))->>'status','taken','the pharmacist takes the medicine');
select is(pg_temp.act(11,'take_work',pg_temp.item('AN-100','medicine'))->>'status','taken','pressing take twice is harmless');
select is(pg_temp.act_refusal(11,'finish_work',pg_temp.item('AN-100','medicine'),'nope'),'22023 invalid_outcome','an unknown outcome is refused');
select is(pg_temp.act(11,'finish_work',pg_temp.item('AN-100','medicine'),'done')->>'status','done','and finishes it');
select is(pg_temp.act(11,'finish_work',pg_temp.item('AN-100','medicine'),'done')->>'status','done','pressing done twice is harmless');
select is((select count(*) from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.reference='AN-100' and i.step_key in ('bill','teach')),2::bigint,
  'and creates the next work once');
select is(pg_temp.sees(12,'AN-100')||'|'||pg_temp.sees(13,'AN-100'),'bill|teach','billing and the ward get theirs at once');
select pg_temp.done(12,'AN-100','bill');
select is(pg_temp.sees(14,'AN-100')||'|'||pg_temp.sees(15,'AN-100'),'|','an insured patient''s pack waits for the summary, and the cashier for the insurer');
select pg_temp.done(10,'AN-100','summary');
select is(pg_temp.sees(14,'AN-100'),'check_pack','now the claims officer checks the pack');
select pg_temp.done(14,'AN-100','check_pack'),pg_temp.done(14,'AN-100','send');
select pg_temp.done(14,'AN-100','record_reply','more_info');
select is(pg_temp.sees(14,'AN-100')||'|'||pg_temp.sees(15,'AN-100'),'check_pack|','more information sends the pack back');
select results_eq($$select i.step_key,count(*) from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.reference='AN-100' group by 1 order by 1$$,
  $$values ('bill',1::bigint),('check_pack',2),('medicine',1),('record_reply',1),('send',1),('summary',1),('teach',1)$$,'and repeats nothing else');
select pg_temp.done(14,'AN-100','check_pack'),pg_temp.done(14,'AN-100','send'),pg_temp.done(14,'AN-100','record_reply','more_info') from generate_series(2,3);
select is(pg_temp.sees(14,'AN-100')||'|'||pg_temp.sees(16,'AN-100'),'|check_pack','the fourth round goes to the claims lead');
select is((select w->>'round' from pg_temp.work(16) w where w->>'reference'='AN-100'),'4','as round four');
select pg_temp.done(16,'AN-100','check_pack'),pg_temp.done(16,'AN-100','send'),pg_temp.done(16,'AN-100','record_reply','accept');
select is(pg_temp.sees(15,'AN-100'),'collect','the insurer''s answer frees the cashier');
select pg_temp.done(15,'AN-100','collect');
select is(pg_temp.sees(13,'AN-100'),'teach','the patient is not released before the teaching');
select pg_temp.done(13,'AN-100','teach');
select is(pg_temp.sees(19,'AN-100'),'release','then any nurse of the ward may release');
select pg_temp.done(19,'AN-100','release');
select is(pg_temp.case_status('AN-100'),'done','and the case ends');
select is(pg_temp.start(13,'AN-100','BKK',true,'e-100')->'created','false'::jsonb,'the old event still starts nothing');
select is((select w->>'step_key' from pg_temp.work(19) w where w->>'reference'='AN-100' and w->'undo_until'<>'null'),'release','a replay leaves Undo on the original release');
select is(pg_temp.start(13,'AN-100','BKK',false,'e-103')->'created','true'::jsonb,'a new one may start a new case once the old one is done');
select is(pg_temp.start(13,'AN-100','BKK',false,'e-100')->>'case_id',(select id::text from public.workflow_cases where reference='AN-100' and status='open'),
  'and the open case wins over a finished one');
select private.workflow_cancel(id,null,now()) from public.workflow_cases where reference='AN-100' and status='open';

-- ── Self-pay never waits for the insurance steps ────────────────────────────
select pg_temp.start(1,'AN-200','BKK',false,'e-200');
select results_eq($$select i.step_key from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.reference='AN-200' and i.status='skipped' order by 1$$,
  $$values ('check_pack'),('record_reply'),('send')$$,'the insurance steps are skipped at once');
select pg_temp.done(11,'AN-200','medicine'),pg_temp.done(12,'AN-200','bill'),pg_temp.done(15,'AN-200','collect'),pg_temp.done(13,'AN-200','teach'),pg_temp.done(13,'AN-200','release');
select is(pg_temp.case_status('AN-200')||' '||pg_temp.sees(10,'AN-200'),'open summary','the patient leaves while the summary stays on the doctor''s list');
select pg_temp.done(10,'AN-200','summary');
select is(pg_temp.case_status('AN-200'),'done','and the case ends with it');

-- ── Wrong organisation, site or role ────────────────────────────────────────
select pg_temp.start(13,'AN-300','BKK',true,'e-300'),pg_temp.done(11,'AN-300','medicine');
select is((select array_agg(n) from unnest(array[1,2,3,10,11,12,14,20,21,22]) n where pg_temp.sees(n,'AN-300') like '%teach%'),null,
  'another role or site, an unbound nurse and an owner without the role do not see the ward''s work');
select pg_temp.sign_in(1);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by) values(pg_temp.org(),pg_temp.u(22),'ward_nurse',array['BKK'],pg_temp.u(1));
select is(pg_temp.sees(22,'AN-300'),'','a site binding that nobody has signed opens nothing');
select is((select array_agg(distinct pg_temp.act_refusal(n,fn,pg_temp.item('AN-300','teach'),case fn when 'finish_work' then 'done' when 'report_work_problem' then 'other' end))
  from unnest(array[1,3,11,20,22,50]) n,unnest(array['take_work','release_work','return_work','finish_work','report_work_problem']) fn),
  array['P0002 work_not_found'],'and every action answers the same "not found"');
select is(pg_temp.act_refusal(13,'take_work',gen_random_uuid()),'P0002 work_not_found','as it does for work that does not exist');
select is(pg_temp.start(20,'AN-300','HKT',true,'e-300')->'created','true'::jsonb,'the same event key at another site is another case, and reveals nothing');

-- ── Take, release, problem, return ──────────────────────────────────────────
select is(pg_temp.act_refusal(13,'finish_work',pg_temp.item('AN-300','teach'),'done'),'55000 work_changed','work must be taken before it is finished');
select pg_temp.act(13,'take_work',pg_temp.item('AN-300','teach'));
select is(pg_temp.act_refusal(19,fn,pg_temp.item('AN-300','teach'),case fn when 'finish_work' then 'done' when 'report_work_problem' then 'other' end),
  '55000 work_already_taken','a colleague cannot '||fn||' it') from unnest(array['take_work','release_work','finish_work','report_work_problem']) fn;
select is(pg_temp.sees(19,'AN-300'),'','and does not see it in the list');
select is(pg_temp.act(13,'release_work',pg_temp.item('AN-300','teach'))->>'status','queued','the nurse puts it back');
select is(pg_temp.sees(19,'AN-300'),'teach','and a colleague sees it again');
select is(pg_temp.act_refusal(19,'report_work_problem',pg_temp.item('AN-300','teach'),'bored'),'22023 invalid_reason','a problem needs a listed reason');
select results_eq($$select r->>'role_key',r->>'problem_reason',r->'mine',r->'can_take' from pg_temp.act(19,'report_work_problem',pg_temp.item('AN-300','teach'),'missing_information') r$$,
  $$values ('ward_head','missing_information','false'::jsonb,'false'::jsonb)$$,'a problem moves the work to the ward head');
select is(pg_temp.sees(19,'AN-300')||'|'||pg_temp.sees(17,'AN-300')||'|'||pg_temp.sees(21,'AN-300'),'|teach|','at that site only');
select is(pg_temp.told(17,'work_queued'),1::bigint,'who is told');
select results_eq($$select r->>'role_key',r->'problem_reason' from pg_temp.act(17,'return_work',pg_temp.item('AN-300','teach')) r$$,
  $$values ('ward_nurse','null'::jsonb)$$,'and may send it back to the ward');
select is(pg_temp.act_refusal(13,'return_work',pg_temp.item('AN-300','teach')),'55000 work_changed','work at its own role has nowhere to return to');

-- ── Deadlines ───────────────────────────────────────────────────────────────
-- Open now: AN-300 at BKK (summary, bill, teach), AN-300 at HKT (summary, medicine), and the claims of employee 3.
select pg_temp.poll();
select is((select count(*) from public.notifications where org_id=pg_temp.org() and event='work_late'),0::bigint,'nothing is late yet');
select is(pg_temp.sees(17,'AN-300'),'','and the ward head does not see the ward''s work');
select pg_temp.hours_pass(9);
update public.workflow_definitions set paused=true where org_id=pg_temp.org() and key='discharge';
select pg_temp.poll();
select is(pg_temp.told(17,'work_late'),0::bigint,'a paused workflow alerts nobody');
select is(pg_temp.call(13,format('public.start_options(%L)',pg_temp.org()))-array['sites','leads'],'{"workflows":[],"paused":[{"key":"discharge","name_th":"เตรียมผู้ป่วยกลับบ้าน","name_en":"Discharge","reason":null}],"many_cases":false}'::jsonb,'start options say that it is paused');
select is(pg_temp.call(3,format('public.start_options(%L)',pg_temp.org()))->'paused','[]'::jsonb,'but not to someone who could not start it anyway');
select is(pg_temp.start_refusal(13,'discharge','AN-301','BKK','{"insured":true}'),'55000 workflow_paused','and no case starts');
select is(pg_temp.done(12,'AN-300','bill'),'done','but handover continues');
update public.workflow_definitions set paused=false where org_id=pg_temp.org() and key='discharge';
select is(pg_temp.poll(),4,'on resume every late item alerts');
select is(pg_temp.poll(),0,'and a second poll alerts nothing');
select is((select count(*) from public.work_item_events e join public.work_items i on i.id=e.work_item_id where e.org_id=pg_temp.org() and e.kind='late'),
  (select count(*) from public.work_items where org_id=pg_temp.org() and alerted_at is not null),'one late mark per item');
select is(pg_temp.told(17,'work_late')||' '||pg_temp.told(21,'work_late')||' '||pg_temp.told(18,'work_late')||' '||pg_temp.told(13,'work_late'),'2 1 0 0',
  'each ward head is told once per late item of that site: summary and teaching at BKK, the summary at HKT');
select is(pg_temp.told(1,'work_late')||' '||pg_temp.told(2,'work_late'),'1 2','with no pharmacy head at HKT, owner and admin are told; the late claim alerts the admin');
select results_eq($$select distinct message,link from public.notifications where org_id=pg_temp.org() and event='work_late'$$,
  $$values ('Work is late. / มีงานเกินเวลา','/my-work')$$,'the alert holds no reference');
select results_eq($$select w->>'step_key',w->'late',w->'can_take',w->'can_finish' from pg_temp.work(17) w where w->>'reference'='AN-300' order by 1$$,
  $$values ('summary','true'::jsonb,'false'::jsonb,'false'::jsonb),('teach','true'::jsonb,'false'::jsonb,'false'::jsonb)$$,'the ward head sees the late work, read only');
select is(pg_temp.sees(21,'AN-300'),'summary','a ward head at the other site sees only that site''s');
select is(pg_temp.act_refusal(17,fn,pg_temp.item('AN-300','teach'),case fn when 'finish_work' then 'done' end),'P0002 work_not_found','and cannot '||fn)
  from unnest(array['take_work','finish_work']) fn;
select is(pg_temp.sees(2,'AN-300'),'medicine','an admin stands in only where nobody supervises');
select is(pg_temp.unread('AN-300') ~ '17 late',true,'their late alert is unread');
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(17);
select is(pg_temp.sees(17,'AN-300'),'','the view ends with the site binding');
select is(pg_temp.unread('AN-300') ~ '17 ',false,'and so does the alert');
select pg_temp.bind(17,'ward_head',array['BKK']);
select is(pg_temp.sees(17,'AN-300'),'summary teach','comes back with it');
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(17) and role_key='ward_head';
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(17),'member');
select is(pg_temp.sees(17,'AN-300'),'','ends with the role');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(17),'ward_head');
select pg_temp.bind(17,'ward_head',array['BKK']);
select pg_temp.done(13,'AN-300','teach');
select is(pg_temp.sees(17,'AN-300'),'summary','and ends with the work');

-- ── Alerts end with the work ────────────────────────────────────────────────
select pg_temp.start(13,'AN-310','BKK',false,'e-310');
select is(pg_temp.unread('AN-310'),'10 queued, 11 queued','a new case alerts the doctor and the pharmacist');
select is((select count(*) from public.notifications n where n.org_id=pg_temp.org() and n.event in ('work_queued','work_late') and (n.work_item_id is null
  or n.link<>'/my-work' or n.message ~ '[0-9]')),0::bigint,'each alert knows its work, and neither its text nor its link says which');
select pg_temp.act(11,'take_work',pg_temp.item('AN-310','medicine'));
select is(pg_temp.unread('AN-310'),'10 queued','taking the medicine ends its alert and no other');
select pg_temp.act(11,'finish_work',pg_temp.item('AN-310','medicine'),'done');
select is(pg_temp.unread('AN-310'),'10 queued, 12 queued, 13 queued, 19 queued','the next teams are alerted');
select pg_temp.act(19,'take_work',pg_temp.item('AN-310','teach'));
select is(pg_temp.unread('AN-310'),'10 queued, 12 queued','one nurse takes the teaching: both nurses'' alerts are read');
select pg_temp.act(19,'release_work',pg_temp.item('AN-310','teach'));
select is(pg_temp.unread('AN-310'),'10 queued, 12 queued, 13 queued','given back, it can be taken again and her colleague is told');
select pg_temp.act(13,'report_work_problem',pg_temp.item('AN-310','teach'),'other');
select is(pg_temp.unread('AN-310'),'10 queued, 12 queued, 17 queued','a problem moves the alert from the nurses to the ward head');
select pg_temp.act(17,'return_work',pg_temp.item('AN-310','teach'));
select is(pg_temp.unread('AN-310'),'10 queued, 12 queued, 13 queued, 19 queued','and sending it back moves it again');
-- My work is one list: what I hold first, though other work is due sooner.
select pg_temp.start(13,'AN-311','BKK',false,'e-311'),pg_temp.done(11,'AN-311','medicine'),pg_temp.act(13,'take_work',pg_temp.item('AN-311','teach'));
update public.work_items set due_at=now()+interval '5 hours' where id=pg_temp.item('AN-311','teach');
select is((select w->>'reference' from pg_temp.work(13) w limit 1),'AN-311','the list starts with the work I hold');
select private.workflow_cancel((select case_id from public.work_items where id=pg_temp.item('AN-311','teach')),pg_temp.u(1),now());
update public.work_items set due_at=now()-interval '1 minute' where id=pg_temp.item('AN-310','teach');
select pg_temp.poll();
select is(pg_temp.unread('AN-310'),'10 queued, 12 queued, 13 queued, 17 late, 19 queued','late work alerts the ward head');
select pg_temp.act(13,'take_work',pg_temp.item('AN-310','teach'));
select is(pg_temp.unread('AN-310'),'10 queued, 12 queued','until someone takes it');
select private.workflow_cancel((select case_id from public.work_items where id=pg_temp.item('AN-310','teach')),pg_temp.u(1),now());
select is(pg_temp.unread('AN-310'),'','a cancelled case leaves nothing unread');
select is((select count(*) from public.notifications n join public.work_items i on i.id=n.work_item_id where n.read_at is null and i.status not in ('queued','taken')),
  0::bigint,'no finished work anywhere has an unread alert');

-- ── Leaving releases taken work ─────────────────────────────────────────────
select pg_temp.start(13,'AN-400','BKK',false,'e-400'),pg_temp.done(11,'AN-400','medicine'),pg_temp.done(12,'AN-400','bill'),pg_temp.done(15,'AN-400','collect');
create function pg_temp.teach() returns text language sql as $$
  select status||' '||coalesce(assignee::text,'nobody')||case when triage then ' triage' else '' end from public.work_items where id=pg_temp.item('AN-400','teach') $$;
select pg_temp.act(13,'take_work',pg_temp.item('AN-400','teach'));
update public.memberships set deactivated_at=now() where org_id=pg_temp.org() and user_id=pg_temp.u(13);
select is(pg_temp.teach(),'queued nobody','deactivating a member releases their work');
select is(pg_temp.sees(19,'AN-400'),'teach','for a colleague to take');
update public.memberships set deactivated_at=null where org_id=pg_temp.org() and user_id=pg_temp.u(13);
select pg_temp.act(13,'take_work',pg_temp.item('AN-400','teach'));
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(13) and role_key='ward_nurse';
select is(pg_temp.teach(),'queued nobody','removing the role releases it');
select pg_temp.act(19,'take_work',pg_temp.item('AN-400','teach'));
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(19);
select is(pg_temp.teach(),'queued nobody triage','removing the site binding releases it, and with no nurse left it goes to triage');
select results_eq($$select w->'triage',w->'can_take' from pg_temp.work(1) w where w->>'reference'='AN-400' and w->>'step_key'='teach'$$,
  $$values ('true'::jsonb,'true'::jsonb)$$,'triage is shown to the owner, who may take it');
select ok(pg_temp.told(1,'work_queued')>0 and pg_temp.told(2,'work_queued')>0,'owner and admin are told');
select is(pg_temp.unread('AN-400') ~ '(^|, )(1|2) queued' and pg_temp.unread('AN-400') !~ '19 queued',true,'the nurse who lost the site is not');
select is(pg_temp.sees(17,'AN-400'),'','and nobody else sees it');
select is(pg_temp.done(1,'AN-400','teach'),'done','the owner can finish it, so no patient is stuck');
select is((select bool_and(triage) from public.work_items where id=pg_temp.item('AN-400','release')),true,'the next ward step has nobody either');
select pg_temp.bind(19,'ward_nurse',array['BKK']);
select is(pg_temp.sees(1,'AN-400')||'|'||pg_temp.sees(19,'AN-400'),'|release','until a nurse is bound to the site again');
select is(pg_temp.unread('AN-400') ~ '19 queued' and pg_temp.unread('AN-400') !~ '(^|, )(1|2) queued',true,'and the alert goes to the nurse');
-- Erasing an account (nothing else refers to this one).
insert into auth.users(id,email,email_confirmed_at) values(pg_temp.u(30),'synthetic-wf-30@example.invalid',now());
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(30),'admin');
select pg_temp.start(30,'AN-500','BKK',false,'e-500');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(30),'ward_nurse');
select pg_temp.done(11,'AN-500','medicine'),pg_temp.act(30,'take_work',pg_temp.item('AN-500','teach'));
delete from auth.users where id=pg_temp.u(30);
select is((select status||' '||coalesce(assignee::text,'nobody') from public.work_items where id=pg_temp.item('AN-500','teach')),'queued nobody','erasing an account releases its work');
select is((select count(*) from public.work_item_events where work_item_id=pg_temp.item('AN-500','teach') and kind='taken' and actor_id is null),1::bigint,'and keeps the history without the person');
-- A change no trigger sees (the role itself loses work access) is caught by the poller.
select pg_temp.act(19,'take_work',pg_temp.item('AN-400','release')),pg_temp.start(17,'AN-410','BKK',false,'e-410'),pg_temp.done(11,'AN-410','medicine');
select is(pg_temp.unread('AN-410'),'10 queued, 12 queued, 19 queued','a doctor, the billing office and the only nurse have new work');
alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key='ward_nurse' and permission_key='work:access';
select is(pg_temp.act_refusal(19,'finish_work',pg_temp.item('AN-400','release'),'done'),'P0002 work_not_found','losing work access stops a taken item at once');
select pg_temp.poll();
select is((select status||' '||triage from public.work_items where id=pg_temp.item('AN-400','release')),'queued true','and the poller releases it');
select is((select status||' '||triage from public.work_items where id=pg_temp.item('AN-410','teach'))||' | '||pg_temp.unread('AN-410'),'queued true | 1 queued, 10 queued, 12 queued, 2 queued',
  'and gives owner and admin what was waiting for the nurse, which nobody could see or pass on');
insert into public.role_permissions(role_key,permission_key) values('ward_nurse','work:access');
alter table public.role_permissions enable trigger guard_role_permissions;
select pg_temp.poll();
select is((select status||' '||triage from public.work_items where id=pg_temp.item('AN-410','teach'))||' | '||pg_temp.unread('AN-410'),'queued false | 10 queued, 12 queued, 19 queued','until she has access again');
-- A claim the engine cannot follow holds up nobody else's alerts.
select pg_temp.save_receipt('stuck'),pg_temp.claim_to(3,'stuck','submitted');
create trigger synthetic_break before update on public.work_items for each row when(old.step_key='review') execute function pg_temp.break_engine();
set local client_min_messages=error;
select pg_temp.claim_to(4,'stuck','approved');
update public.work_items set due_at=now()-interval '1 minute' where id=pg_temp.item('AN-410','bill');
select is(pg_temp.refusal_of_poll(),'1 late','a claim the engine cannot follow does not stop the alerts about late discharges');
set local client_min_messages=notice;
drop trigger synthetic_break on public.work_items;
select pg_temp.poll();
select is(pg_temp.sees(4,pg_temp.ref('stuck')),'','and the poller follows it once it can');

-- ── A simulated clock, for test runs ────────────────────────────────────────
create temp table quiet as select (select count(*) from public.notifications) as notes,(select count(*) from public.audit_log) as audits;
create temp table trial as select private.workflow_open(pg_temp.org(),(select live_version_id from public.workflow_definitions where org_id=pg_temp.org() and key='discharge'),
  'BKK','TEST-1','{"insured":false}','test-1',pg_temp.u(1),'2030-01-01 08:00+07',p_test=>true) as id;
select is(private.work_alert_late('2030-01-01 08:29+07',(select id from trial)),0,'one minute before the deadline nothing is late');
select is(private.work_alert_late('2030-01-01 08:30+07',(select id from trial)),1,'at the deadline one step is');
select private.work_complete(i.id,'done',null,'2030-01-01 08:40+07') from public.work_items i where i.case_id=(select id from trial) and i.step_key='medicine';
select is((select due_at from public.work_items where case_id=(select id from trial) and step_key='bill'),'2030-01-01 09:00+07'::timestamptz,'the next deadline runs from the simulated clock');
select is((select count(*) from public.notifications)-(select notes from quiet),0::bigint,'a test run sends nothing');
select is((select count(*) from public.audit_log)-(select audits from quiet),0::bigint,'and writes no activity');
select is(pg_temp.sees(12,'TEST-1'),'','and nobody sees it');
select is(pg_temp.act_refusal(12,'take_work',(select id from public.work_items where case_id=(select id from trial) and step_key='bill')),'P0002 work_not_found','or can act on it');

-- ── History ─────────────────────────────────────────────────────────────────
select throws_ok('update public.work_item_events set kind=''done''','42501','Work history is append-only','history cannot be changed');
select throws_ok('delete from public.work_item_events','42501','Work history is append-only','or deleted');
select throws_ok('truncate public.work_item_events','42501','Work history is append-only','or emptied');
select throws_ok('delete from public.work_items','23503',null,'nor lost with its item');
select is_empty($$select i.id from public.work_items i where not exists(select 1 from public.work_item_events e where e.work_item_id=i.id)$$,'every item has history');
-- Another organisation's whole workspace can still be removed, its work history with it.
select pg_temp.go_live(50,pg_temp.u(901));
select pg_temp.call(50,format('public.start_case(%L,%L,%L,null,%L,%L)',pg_temp.u(901),'discharge','AN-900','{"insured":true}','e-900'));
select lives_ok($$delete from public.organizations where id=pg_temp.u(901)$$,'removing a workspace is not blocked by its work');
select is((select count(*) from public.work_item_events where org_id=pg_temp.u(901)),0::bigint,'and takes the history with it');

select * from finish();
rollback;
