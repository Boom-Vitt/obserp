-- Today for people who lead, and who decides an expense (20261231100520_workflow_today.sql, docs/plans/workflow-engine-spec.md).
-- Synthetic people, sites and numbers only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$
  select ('b5200000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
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
create function pg_temp.today(n integer,org uuid default pg_temp.org()) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.workflow_today(%L)',org)) $$;
create function pg_temp.flow(n integer) returns jsonb language sql as $$ select pg_temp.today(n)->'workflows'->0 $$;
-- "BKK 2/1 HKT 1/0": the sites a person sees with open and late cases.
create function pg_temp.sites(n integer) returns text language sql as $$
  select coalesce(string_agg((s->>'site_code')||' '||(s->>'cases_open')||'/'||(s->>'cases_late'),' ' order by s->>'site_code'),'')
  from jsonb_array_elements(pg_temp.flow(n)->'sites') s $$;
create function pg_temp.step(n integer,site text,step text) returns jsonb language sql as $$
  select t-'{name_th,name_en,role_th,role_en}'::text[] from jsonb_array_elements(pg_temp.flow(n)->'sites') s,jsonb_array_elements(s->'steps') t
  where s->>'site_code'=site and t->>'key'=step $$;
create function pg_temp.bind(n integer,role text,sites text[],active boolean default true) returns void language plpgsql as $$
begin
  perform pg_temp.sign_in(1);
  insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by) values(pg_temp.org(),pg_temp.u(n),role,sites,pg_temp.u(1));
  if active then
    perform pg_temp.sign_in(2);
    update public.staff_role_bindings set active=true,approved_by=pg_temp.u(2) where org_id=pg_temp.org() and user_id=pg_temp.u(n) and role_key=role;
  end if;
end $$;
create function pg_temp.start(ref text,site text,insured boolean) returns void language plpgsql as $$
begin
  perform pg_temp.call(1,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge',ref,site,json_build_object('insured',insured),ref));
end $$;
create function pg_temp.item(ref text,step text) returns uuid language sql as $$
  select i.id from public.work_items i join public.workflow_cases c on c.id=i.case_id
  where c.org_id=pg_temp.org() and c.reference=ref and i.step_key=step and not i.superseded $$;

create temp table people(n integer primary key,role_key text,sites text[]);
insert into people values (3,'grp_exec','{BKK,HKT,CNX}'),(4,'site_exec','{HKT}'),(5,'grp_exec',null),(6,'grp_cfo','{BKK}'),
  (7,'acct_manager','{BKK}'),(8,'ward_head','{BKK}'),(10,'site_exec',null),(11,'ward_nurse','{BKK}'),(12,'pharmacist','{BKK}'),(13,'practitioner','{BKK}'),
  (14,'technology_ops',null),(15,'hr_manager',null),(16,null,null);
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.u(n),'synthetic-today-'||n||'@example.invalid',now() from (select n from people union all values (1),(2),(9),(50)) x;
update public.profiles set full_name='Synthetic Person '||right(id::text,2) where id in (select pg_temp.u(n) from people);
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic today hospital','synthetic-today'),(pg_temp.u(901),'Synthetic clinic without sites','synthetic-today-other');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'BKK','Synthetic Bangkok'),(pg_temp.org(),'HKT','Synthetic Phuket'),(pg_temp.org(),'CNX','Synthetic Chiang Mai');
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(1),'owner'),(pg_temp.org(),pg_temp.u(2),'admin'),
  (pg_temp.org(),pg_temp.u(9),'admin'),(pg_temp.u(901),pg_temp.u(50),'owner');
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),'member' from people;
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),role_key from people where role_key is not null;
-- A login may hold only its job role.
delete from public.user_roles where org_id=pg_temp.org() and role_key='member' and user_id in (select pg_temp.u(n) from people where role_key is not null);
select pg_temp.bind(n,role_key,sites) from people where sites is not null;
select pg_temp.bind(9,'admin','{HKT}'),pg_temp.bind(10,'site_exec','{BKK}',false);

-- ── Who may look ────────────────────────────────────────────────────────────
select is(has_function_privilege('anon','public.workflow_today(uuid)','EXECUTE') or has_function_privilege('anon','public.my_expense_approver(uuid)','EXECUTE'),false,'nobody anonymous');
select is((select provolatile from pg_proc where oid='public.workflow_today(uuid)'::regprocedure),'s','it only reads');
select is(pg_temp.refusal(n,format('public.workflow_today(%L)',pg_temp.org())),'42501 work_forbidden',
  coalesce((select role_key from people p where p.n=x.n),'another workspace''s owner')||' may not look') from unnest(array[7,8,10,11,12,14,15,50]) x(n);
select is(pg_temp.refusal(16,format('public.workflow_today(%L)',pg_temp.org())),'42501 work_forbidden','nor plain staff');
select is(pg_temp.refusal(n,format('public.workflow_today(%L)',pg_temp.org())),'ok','person '||n||' may') from unnest(array[1,2,3,4,5,6,9]) n;

-- ── Not in use is not zero ──────────────────────────────────────────────────
select is(pg_temp.today(1),'{"approvals_waiting":0,"workflows":[{"key":"discharge","name_th":"เตรียมผู้ป่วยกลับบ้าน","name_en":"Discharge","status":"not_in_use",
  "cases_open":null,"cases_late":null,"late_minutes":null,"sites":[]}]}'::jsonb,'before anyone opened it, the discharge is not in use');
select pg_temp.call(1,format('public.workflow_setup(%L)',pg_temp.org()));
select is(pg_temp.flow(1)->>'status','not_in_use','nor while it is a draft');
do $$ declare draft uuid; begin
  draft:=pg_temp.call(1,format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge'))->>'version_id';
  perform pg_temp.call(1,format('public.test_workflow(%L,%L)',pg_temp.org(),draft)),pg_temp.call(1,format('public.publish_workflow(%L,%L)',pg_temp.org(),draft));
end $$;
select is(pg_temp.flow(1)->>'status','live','published, it is live');
select is((select bool_or((s->>'in_use')::boolean) from jsonb_array_elements(pg_temp.flow(1)->'sites') s),false,'but no branch has used it yet');

-- ── Cases by branch ─────────────────────────────────────────────────────────
select pg_temp.start('AN-1','BKK',true),pg_temp.start('AN-2','BKK',false),pg_temp.start('AN-3','HKT',false);
select is(pg_temp.sites(1),'BKK 2/0 CNX 0/0 HKT 1/0','the owner sees every branch');
-- Explicit choices must constrain totals and lists before grouping and pagination.
select pg_temp.call(1,$q$public.select_operating_site(pg_temp.org(),'HKT')$q$);
select is(pg_temp.sites(1),'HKT 1/0','owner selected HKT, no other sites in Today');
select is(pg_temp.flow(1)->>'cases_open','1','selected total, not company total');
select is(pg_temp.call(1,$q$public.workflow_live(pg_temp.org(),'discharge')$q$)->>'cases_open','1','live counts only the selected branch');
select is(jsonb_array_length(pg_temp.call(1,$q$public.start_options(pg_temp.org())$q$)->'sites'),1,'start defaults to the current site');
select is(jsonb_array_length(pg_temp.call(1,$q$public.team_work(pg_temp.org())$q$)),2,'team sees only the two open HKT items');
select is(pg_temp.sites(2),'BKK 2/0 CNX 0/0 HKT 1/0','another user has a separate view');
select pg_temp.call(1,$q$public.select_operating_site(pg_temp.org(),'CNX')$q$);
select is(pg_temp.sites(1),'CNX 0/0','no fallback to company totals in an empty branch');
select is(pg_temp.call(1,$q$public.team_work(pg_temp.org())$q$),'[]'::jsonb,'no tasks at the empty site');
select is(pg_temp.call(1,$q$public.my_work(pg_temp.org(),true)$q$),'[]'::jsonb,'personal team view resets too');
select pg_temp.call(1,$q$public.select_operating_site(pg_temp.org(),null)$q$);
select is(pg_temp.sites(1),'BKK 2/0 CNX 0/0 HKT 1/0','clearing the view restores granted sites');
select is(pg_temp.sites(2),'BKK 2/0 CNX 0/0 HKT 1/0','so does an admin without a branch');
select is(pg_temp.sites(9),'HKT 1/0','an admin of one branch sees that one');
select is(pg_temp.sites(3),'BKK 2/0 CNX 0/0 HKT 1/0','the president sees the branches given to them');
select is(pg_temp.sites(4),'HKT 1/0','a branch director sees only their own');
select is(pg_temp.sites(6),'BKK 2/0','the finance director too');
select is(pg_temp.sites(5),'','an executive with no branch sees none');
select is(pg_temp.flow(4)->>'cases_open','1','the total counts only the branches shown');
select is((select string_agg(s->>'site_code',',' order by s->>'site_code') from jsonb_array_elements(pg_temp.flow(1)->'sites') s where (s->>'in_use')::boolean),'BKK,HKT',
  'a branch that never started a case is not in use');
select is(pg_temp.step(1,'BKK','medicine'),'{"key":"medicine","role_key":"pharmacist","open":2,"queued":2,"late":0,"late_minutes":null,"no_one":0,"problem":0}'::jsonb,'two cases wait for medicine at BKK');
select is(pg_temp.step(1,'HKT','medicine')->>'no_one','1','at HKT nobody can take it');
select is((select t->>'role_en' from jsonb_array_elements(pg_temp.flow(4)->'sites'->0->'steps') t where t->>'key'='medicine'),'Pharmacist','and it says who it waits for');

-- Late: AN-1 medicine by 95 minutes, AN-1 summary by 10, AN-3 medicine by 20.
update public.work_items set due_at=now()-interval '95 minutes' where id=pg_temp.item('AN-1','medicine');
update public.work_items set due_at=now()-interval '10 minutes' where id=pg_temp.item('AN-1','summary');
update public.work_items set due_at=now()-interval '20 minutes' where id=pg_temp.item('AN-3','medicine');
select is(pg_temp.sites(1),'BKK 2/1 CNX 0/0 HKT 1/1','a case late at two steps is one late case');
select results_eq($$select f->>'cases_open',f->>'cases_late',f->>'late_minutes' from pg_temp.flow(1) f$$,$$values ('3','2','95')$$,'with the longest wait');
select is(pg_temp.flow(4)->>'late_minutes','20','of the branches shown');
select is((select string_agg(t->>'key',',' order by n) from jsonb_array_elements(pg_temp.flow(6)->'sites'->0->'steps') with ordinality x(t,n)),'medicine,summary','the most overdue step comes first');
select is((select string_agg(s->>'site_code',',' order by n) from jsonb_array_elements(pg_temp.flow(1)->'sites') with ordinality x(s,n)),'BKK,HKT,CNX','and so does the most overdue branch');
select pg_temp.call(12,format('public.report_work_problem(%L,%L,%L)',pg_temp.org(),pg_temp.item('AN-2','medicine'),'system_down'));
select results_eq($$select t->>'role_key',t->>'open',t->>'queued',t->>'problem',t->>'no_one' from jsonb_array_elements(pg_temp.flow(6)->'sites'->0->'steps') t
    where t->>'key'='medicine' order by t->>'role_key'$$,
  $$values ('pharmacist','1','1','0','0'),('pharmacy_head','1','1','1','1')$$,'a reported problem waits with the head, apart from the regular queue');
select is((select t->>'role_en' from jsonb_array_elements(pg_temp.flow(6)->'sites'->0->'steps') t where t->>'role_key'='pharmacy_head'),
  (select name_en from public.roles where key='pharmacy_head'),'the head is named from the current role');
select pg_temp.call(12,format('public.take_work(%L,%L)',pg_temp.org(),pg_temp.item('AN-1','medicine')));
select results_eq($$select t->>'open',t->>'queued',t->>'late' from jsonb_array_elements(pg_temp.flow(6)->'sites'->0->'steps') t where t->>'role_key'='pharmacist'$$,
  $$values ('1','0','1')$$,'taking work leaves it open and late but clears it from the queue');
select is(pg_temp.sites(6),'BKK 2/1','parallel work and role changes do not inflate the case count');
select pg_temp.call(12,format('public.finish_work(%L,%L,%L)',pg_temp.org(),pg_temp.item('AN-1','medicine'),'done'));
select is(pg_temp.flow(1)->>'late_minutes','20','finished work is no longer late');
select private.workflow_open(pg_temp.org(),(select live_version_id from public.workflow_definitions where org_id=pg_temp.org() and key='discharge'),'BKK','TEST-1','{"insured":false}','t',pg_temp.u(1),now(),p_test=>true);
select is(pg_temp.flow(1)->>'cases_open','3','a test run is not counted');
select private.workflow_cancel((select id from public.workflow_cases where org_id=pg_temp.org() and reference='AN-2'),pg_temp.u(1),now());
select is(pg_temp.flow(1)->>'cases_open','2','nor a cancelled case');
select pg_temp.call(1,format('public.pause_workflow(%L,%L,true)',pg_temp.org(),'discharge'));
select results_eq($$select f->>'status',f->>'cases_open' from pg_temp.flow(1) f$$,$$values ('paused','2')$$,'a paused workflow says so and keeps its figures');

-- ── Nothing that points at a patient, a case or a person ────────────────────
select is(pg_temp.today(n)::text ~* '(AN-[0-9]|TEST-|reference|insured|synthetic person|example\.invalid|[0-9a-f]{8}-[0-9a-f]{4}-)',false,
  'person '||n||' gets no case number, id, fact or staff name') from unnest(array[1,2,3,4,6,9]) n;

-- ── Their own approvals, and who decides a claim ────────────────────────────
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(3),'member');
create function pg_temp.approver(n integer) returns jsonb language sql as $$ select pg_temp.call(n,format('public.my_expense_approver(%L)',pg_temp.org())) $$;
select is(pg_temp.approver(16)-'ask','{"assigned":false,"name":null}'::jsonb,'without an approver the claimant is told before sending');
select ok(jsonb_array_length(pg_temp.approver(16)->'ask') between 1 and 3,'and who can set one');
insert into public.hr_leave_allowances(org_id,employee_id,manager_id,year,quota_days)
  values(pg_temp.org(),pg_temp.u(16),pg_temp.u(3),extract(year from now() at time zone 'Asia/Bangkok')-1,10);
select is(pg_temp.approver(16)->>'assigned','true','last year''s approver counts while they can approve');
update public.hr_leave_allowances set manager_id=pg_temp.u(8) where org_id=pg_temp.org() and employee_id=pg_temp.u(16);
select is(pg_temp.approver(16)->>'assigned','false','last year''s approver who can no longer approve does not');
insert into public.hr_leave_allowances(org_id,employee_id,manager_id,year,quota_days)
  values(pg_temp.org(),pg_temp.u(16),pg_temp.u(3),extract(year from now() at time zone 'Asia/Bangkok'),10);
select is(pg_temp.approver(16),'{"assigned":true,"name":"Synthetic Person 03","ask":[]}'::jsonb,'with one, the claimant sees who will decide');
select is(pg_temp.approver(3)->>'assigned','false','and only ever their own');
select is(pg_temp.refusal(8,format('public.my_expense_approver(%L)',pg_temp.org())),'42501 insufficient_privilege','it needs expense access');
select pg_temp.sign_in(16);
create temp table claim as select claim_id as id from public.capture_expense_claim(pg_temp.org(),gen_random_uuid(),'Synthetic receipt',current_date,'other','Synthetic taxi',12050);
select is(pg_temp.today(3)->>'approvals_waiting','0','a draft claim waits for nobody');
select pg_temp.call(16,format('public.transition_expense_claim(%L,%L,%L,null)::text',pg_temp.org(),(select id from claim),'submitted'));
select is(pg_temp.today(3)->>'approvals_waiting','1','a sent claim waits for its approver');
select is(pg_temp.today(1)->>'approvals_waiting','0','and for nobody else, the owner included');
select is(pg_temp.today(3)->'workflows' @> '[{"key":"expense_approval"}]',false,'it is not listed as a patient case');
select pg_temp.call(3,format('public.transition_expense_claim(%L,%L,%L,null)::text',pg_temp.org(),(select id from claim),'approved'));
select is(pg_temp.today(3)->>'approvals_waiting','0','until it is decided');
update public.memberships set deactivated_at=now() where org_id=pg_temp.org() and user_id=pg_temp.u(3);
select is(pg_temp.refusal(3,format('public.workflow_today(%L)',pg_temp.org())),'42501 work_forbidden','someone who left may not look');
select is(pg_temp.approver(16)-'ask','{"assigned":false,"name":null}'::jsonb,'or be named as the one who decides');

-- ── A workspace without branches ────────────────────────────────────────────
do $$ declare draft uuid; begin
  draft:=pg_temp.call(50,format('public.workflow_draft(%L,%L)',pg_temp.u(901),'discharge'))->>'version_id';
  perform pg_temp.call(50,format('public.test_workflow(%L,%L)',pg_temp.u(901),draft)),pg_temp.call(50,format('public.publish_workflow(%L,%L)',pg_temp.u(901),draft)),
    pg_temp.call(50,format('public.start_case(%L,%L,%L,null,%L,%L)',pg_temp.u(901),'discharge','AN-9','{"insured":true}','e9'));
end $$;
select results_eq($$select s->'site_code',s->>'cases_open' from jsonb_array_elements(pg_temp.today(50,pg_temp.u(901))->'workflows'->0->'sites') s$$,
  $$values ('null'::jsonb,'1')$$,'has one unnamed place');

select * from finish();
rollback;
