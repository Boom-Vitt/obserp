-- Workflow setup (20261231100517_workflow_setup.sql, docs/plans/workflow-engine-spec.md ticket B): draft, test, publish,
-- pause, live view and measures. Synthetic people and numbers only, through the calls the app uses. The engine's own
-- functions are called directly only to write history at known times. Parallel sessions are in
-- db/tests/workflow-take-concurrency.test.mjs.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$
  select ('b5170000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.org() returns uuid language sql immutable as $$ select pg_temp.u(900) $$;
create function pg_temp.call(n integer,q text) returns jsonb language plpgsql as $$
declare r jsonb;
begin
  perform set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(n))::text,true);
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
create function pg_temp.draft(n integer default 1,k text default 'discharge') returns jsonb language sql as $$
  select pg_temp.call(n,format('public.workflow_draft(%L,%L)',pg_temp.org(),k)) $$;
create function pg_temp.save_sql(def jsonb,base uuid,k text default 'discharge') returns text language sql as $$
  select format('public.save_workflow_draft(%L,%L,%L,%L)',pg_temp.org(),k,def,base) $$;
-- Saves over the newest draft.
create function pg_temp.save(n integer,def jsonb,k text default 'discharge') returns jsonb language sql as $$
  select pg_temp.call(n,pg_temp.save_sql(def,(pg_temp.draft(n,k)->>'version_id')::uuid,k)) $$;
create function pg_temp.save_refusal(n integer,def jsonb,k text default 'discharge') returns text language sql as $$
  select pg_temp.refusal(n,pg_temp.save_sql(def,(pg_temp.draft(1,k)->>'version_id')::uuid,k)) $$;
create function pg_temp.act(n integer,fn text,id uuid) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.%s(%L,%L)',fn,pg_temp.org(),id)) $$;
create function pg_temp.act_refusal(n integer,fn text,id uuid) returns text language sql as $$
  select pg_temp.refusal(n,format('public.%s(%L,%L)',fn,pg_temp.org(),id)) $$;
create function pg_temp.draft_id(k text default 'discharge') returns uuid language sql as $$ select (pg_temp.draft(1,k)->>'version_id')::uuid $$;

-- Building blocks for changed definitions.
create function pg_temp.builtin(k text default 'discharge') returns jsonb language sql as $$ select definition from private.workflow_templates() where key=k $$;
create function pg_temp.patch(def jsonb,step text,change jsonb) returns jsonb language sql as $$
  select jsonb_set(def,'{steps}',(select jsonb_agg(case when s->>'key'=step then s||change else s end order by n) from jsonb_array_elements(def->'steps') with ordinality x(s,n))) $$;
create function pg_temp.without(def jsonb,step text) returns jsonb language sql as $$
  select jsonb_set(def,'{steps}',(select coalesce(jsonb_agg(s order by n),'[]') from jsonb_array_elements(def->'steps') with ordinality x(s,n) where s->>'key'<>step)) $$;
create function pg_temp.step(k text,change jsonb default '{}') returns jsonb language sql as $$
  select jsonb_build_object('key',k,'block','task','name_th','งานสมมติ','name_en','Synthetic work','role','ward_nurse','assignee',null,'after','[]'::jsonb,'when',null,
    'minutes',5,'escalate_role','ward_head','place','obserp','outcomes','[{"key":"done","name_th":"เสร็จ","name_en":"Done"}]'::jsonb,'max_rounds',null,'locked',false,'skill',null)||change $$;
create function pg_temp.plus(def jsonb,step jsonb) returns jsonb language sql as $$ select jsonb_set(def,'{steps}',def->'steps'||step) $$;
-- "code:step" of a saved draft; "code" alone when it belongs to no step.
create function pg_temp.codes(draft jsonb) returns text language sql as $$
  select coalesce(string_agg(concat_ws(':',p->>'code',p->>'step'),' ' order by p->>'code',p->>'step'),'') from jsonb_array_elements(draft->'problems') p $$;
create function pg_temp.problems(def jsonb,k text default 'discharge') returns text language sql as $$ select pg_temp.codes(pg_temp.save(1,def,k)) $$;
-- "step@start-deadline state" per row.
create function pg_temp.timeline(run jsonb) returns text language sql as $$
  select string_agg((t->>'step')||'@'||(t->>'at_minute')||coalesce('-'||(t->>'due_minute'),'')||case when t->>'state'='done' then '' else ' '||(t->>'state') end,', ' order by n)
  from jsonb_array_elements(run->'timeline') with ordinality x(t,n) $$;

insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.u(n),'synthetic-wfs-'||n||'@example.invalid',now() from unnest(array[1,2,3,4,5,6,10,11,12,13,15,17,50]) n;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic setup hospital','synthetic-wf-setup'),(pg_temp.u(901),'Synthetic other hospital','synthetic-wf-setup-other');
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(1),'owner'),(pg_temp.org(),pg_temp.u(2),'admin'),(pg_temp.org(),pg_temp.u(3),'admin'),
  (pg_temp.org(),pg_temp.u(4),'member'),(pg_temp.org(),pg_temp.u(5),'member'),(pg_temp.org(),pg_temp.u(6),'member'),(pg_temp.u(901),pg_temp.u(50),'owner');
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),'member' from unnest(array[10,11,12,13,15,17]) n;
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),r from (values (10,'practitioner'),(11,'pharmacist'),(12,'ipd_billing'),
  (13,'ward_nurse'),(15,'cashier'),(17,'ward_head')) x(n,r);
update public.profiles set full_name='Synthetic Nurse Somying' where id=pg_temp.u(13);
-- Two custom roles: one only reads the setup page, one edits but does not approve.
create temp table custom(n integer primary key,role_key text);
insert into custom select 5,pg_temp.call(1,format('public.save_custom_role(%L,null,%L,%L,%L)',pg_temp.org(),'Synthetic viewer','ผู้ดูสมมติ','{workflows:access}'))#>>'{}';
insert into custom select 6,pg_temp.call(1,format('public.save_custom_role(%L,null,%L,%L,%L)',pg_temp.org(),'Synthetic editor','ผู้แก้สมมติ','{workflows:access,workflows:edit}'))#>>'{}';
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),role_key from custom;

-- ── Who may call ────────────────────────────────────────────────────────────
create function pg_temp.calls(org uuid,version uuid) returns table(fn text,q text) language sql as $$
  values ('setup',format('public.workflow_setup(%L)',org)),('draft',format('public.workflow_draft(%L,%L)',org,'discharge')),
    ('save',format('public.save_workflow_draft(%L,%L,%L,%L)',org,'discharge',pg_temp.builtin(),version)),('test',format('public.test_workflow(%L,%L)',org,version)),
    ('publish',format('public.publish_workflow(%L,%L)',org,version)),('pause',format('public.pause_workflow(%L,%L,true)',org,'discharge')),('discard',format('public.discard_workflow_draft(%L,%L)',org,version)),
    ('live',format('public.workflow_live(%L,%L)',org,'discharge')),('metrics',format('public.workflow_metrics(%L,%L,%L,%L)',org,'discharge','2026-05-01','2026-05-31')) $$;
select is_empty($$select p.proname,r from pg_proc p cross join unnest(array['anon','service_role','ai_action_worker']) r where p.pronamespace='public'::regnamespace
  and p.proname in ('workflow_setup','workflow_draft','save_workflow_draft','test_workflow','publish_workflow','pause_workflow','discard_workflow_draft','workflow_live','workflow_metrics')
  and has_function_privilege(r,p.oid,'EXECUTE')$$,'only a signed-in person may call the setup functions');
select is((select count(*) from pg_proc p where p.pronamespace='public'::regnamespace and has_function_privilege('authenticated',p.oid,'EXECUTE')
  and p.proname in ('workflow_setup','workflow_draft','save_workflow_draft','test_workflow','publish_workflow','pause_workflow','discard_workflow_draft','workflow_live','workflow_metrics')),9::bigint,'and may call all nine');
select is_empty($$select p.proname from pg_proc p where p.pronamespace='private'::regnamespace and (p.proname like 'work\_%' or p.proname like 'workflow\_%')
  and p.proname<>'work_request_transition' and (p.prosrc like '%work_items%' or p.prosrc like '%workflow_%') and has_function_privilege('authenticated',p.oid,'EXECUTE')$$,'none of the helpers');
select is((select array_agg(distinct pg_temp.refusal(n,q)) from unnest(array[4,13,50]) n,pg_temp.calls(pg_temp.org(),pg_temp.draft_id())),array['42501 work_forbidden'],
  'a member, a nurse and another organisation''s owner are refused everywhere');
select is((select string_agg(fn||' '||pg_temp.refusal(5,q),', ' order by fn) from pg_temp.calls(pg_temp.org(),pg_temp.draft_id())),
  'discard 42501 work_forbidden, draft ok, live ok, metrics ok, pause 42501 work_forbidden, publish 42501 work_forbidden, save 42501 work_forbidden, setup ok, test 42501 work_forbidden','reading the page changes nothing');
select is((select string_agg(fn||' '||pg_temp.refusal(6,q),', ' order by fn) from pg_temp.calls(pg_temp.org(),pg_temp.draft_id()) where fn in ('pause','publish')),
  'pause ok, publish 42501 work_forbidden','an editor may pause but not publish');
select is((select array_agg(distinct pg_temp.refusal(50,format('public.%s(%L,%L)',fn,pg_temp.u(901),pg_temp.draft_id()))) from unnest(array['test_workflow','publish_workflow']) fn),
  array['55000 draft_changed'],'another organisation''s version id answers like one that does not exist');
select is(pg_temp.refusal(50,format('public.save_workflow_draft(%L,%L,%L,%L)',pg_temp.u(901),'discharge',pg_temp.builtin(),pg_temp.draft_id())),'55000 draft_changed','also as the base of a save');
select is((select array_agg(distinct pg_temp.refusal(1,q)) from unnest(array[format('public.workflow_draft(%L,%L)',pg_temp.org(),'nope'),format('public.pause_workflow(%L,%L,true)',pg_temp.org(),'nope'),
  format('public.workflow_live(%L,%L)',pg_temp.org(),'nope'),format('public.workflow_metrics(%L,%L,%L,%L)',pg_temp.org(),'nope','2026-05-01','2026-05-31'),
  pg_temp.save_sql(pg_temp.builtin(),pg_temp.draft_id(),'nope')]) q),array['P0002 work_not_found'],'an unknown workflow is not found');

-- ── First use ───────────────────────────────────────────────────────────────
delete from public.workflow_definitions where org_id=pg_temp.org();
select is(pg_temp.call(1,format('public.workflow_setup(%L)',pg_temp.org())),
  '{"workflows":[{"key":"discharge","name_th":"เตรียมผู้ป่วยกลับบ้าน","name_en":"Discharge","live_version":null,"draft_version":1,"paused":false,"paused_reason":null,"cases_open":0},
    {"key":"expense_approval","name_th":"อนุมัติค่าใช้จ่าย","name_en":"Expense approval","live_version":1,"draft_version":null,"paused":false,"paused_reason":null,"cases_open":0}]}'::jsonb,
  'expenses work at once, discharge waits to be published');
select is(pg_temp.draft(1)-array['version_id','updated_at'],jsonb_build_object('version',1,'status','draft','definition',pg_temp.builtin(),'problems','[]'::jsonb,'tested_at',null,'editors','[]'::jsonb,'live',null,'publishers',3,'updated_by',null),
  'the first discharge draft is the built-in one, without problems or editors');
select is(pg_temp.draft(1,'expense_approval')-array['version_id','definition','live','publishers','updated_at','updated_by']||jsonb_build_object('same',pg_temp.draft(1,'expense_approval')->'live'=pg_temp.builtin('expense_approval')),
  '{"version":1,"status":"published","problems":[],"tested_at":null,"editors":[],"same":true}'::jsonb,'with no draft the live version is shown');
select is(pg_temp.call(1,format('public.workflow_live(%L,%L)',pg_temp.org(),'discharge'))->'cases_open','0'::jsonb,'a workflow never published has a live view');

-- ── The closed format ───────────────────────────────────────────────────────
create temp table kept as select pg_temp.draft(1) as d;
select is(pg_temp.save_refusal(1,def),'22023 invalid_definition','refused: '||label) from (values
  ('not an object','[]'::jsonb),('null','null'),('an unknown key',pg_temp.builtin()||'{"script":"x"}'),('no facts',pg_temp.builtin()-'facts'),
  ('another trigger',pg_temp.builtin()||'{"trigger":"expense_submitted"}'),('an unknown trigger',pg_temp.builtin()||'{"trigger":"webhook"}'),
  ('steps that are no list',pg_temp.builtin()||'{"steps":{}}'),('a step that is no object',pg_temp.plus(pg_temp.builtin(),'["x"]')),
  ('four facts',pg_temp.builtin()||jsonb_build_object('facts',(select jsonb_agg(jsonb_build_object('key','f'||i,'name_th','ก','name_en','F')) from generate_series(1,4) i))),
  ('the same fact twice',pg_temp.builtin()||jsonb_build_object('facts',(pg_temp.builtin()->'facts')||(pg_temp.builtin()->'facts'))),
  ('a fact with a goto',jsonb_set(pg_temp.builtin(),'{facts,0,goto}','"bill"')),
  ('the same step twice',pg_temp.plus(pg_temp.builtin(),pg_temp.step('bill'))),
  ('41 steps',pg_temp.builtin()||jsonb_build_object('steps',(select jsonb_agg(pg_temp.step('s'||i)) from generate_series(1,41) i))),
  ('more than 64 KiB',pg_temp.builtin()||jsonb_build_object('steps',(select jsonb_agg(pg_temp.step('s'||i,jsonb_build_object('outcomes',(select jsonb_agg(
    jsonb_build_object('key','o'||j,'name_th',repeat('ก',40),'name_en',repeat('a',40))) from generate_series(1,20) j)))) from generate_series(1,20) i)))) x(label,def);
select is(pg_temp.save_refusal(1,pg_temp.plus(pg_temp.builtin(),pg_temp.step('extra',change::jsonb))),'22023 invalid_definition','refused in a step: '||change) from unnest(array[
  '{"sql":"select 1"}','{"key":"Extra"}','{"key":"a b"}','{"key":7}','{"key":null}','{"key":"a2345678901234567890123456789012345678901"}',
  '{"block":"http"}','{"block":null}','{"place":"web"}','{"place":null}','{"locked":"no"}','{"locked":null}','{"assignee":"b5170000-0000-4000-8000-000000000001"}','{"skill":"write_code"}',
  '{"role":7}','{"role":"Ward nurse"}','{"role":["ward_nurse"]}','{"escalate_role":{}}',
  '{"minutes":0}','{"minutes":-5}','{"minutes":1.5}','{"minutes":"5"}','{"minutes":1000000}','{"minutes":true}','{"max_rounds":0}','{"max_rounds":[]}',
  '{"after":"bill"}','{"after":null}','{"after":[1]}','{"after":["bill","bill"]}','{"when":true}','{"when":{"fact":"insured"}}','{"when":{"fact":"insured","is":"yes"}}',
  '{"when":{"fact":"insured","is":true,"or":1}}','{"outcomes":null}','{"outcomes":[{"key":"done"}]}','{"outcomes":[{"key":"done","name_th":"ก","name_en":"D","run":"x"}]}',
  '{"outcomes":[{"key":"done","name_th":"ก","name_en":"D"},{"key":"done","name_th":"ข","name_en":"E"}]}','{"outcomes":[{"key":"done","name_th":"ก","name_en":"D","goto":null}]}',
  '{"outcomes":[{"key":"done","name_th":"ก","name_en":"<b>D</b>"}]}','{"name_en":null}','{"name_en":5}','{"name_en":"<img src=x onerror=alert(1)>"}','{"name_en":"a > b"}','{"name_th":"ดู https://example.com"}',
  '{"name_en":"see www.example"}','{"name_en":"see example.com now"}','{"name_en":"JavaScript:alert(1)"}','{"name_en":"mailto:a@b"}','{"name_en":"[x](y)"}','{"name_en":"&#60;b"}',
  '{"name_en":"two\nlines"}','{"name_en":"\u202edesrever"}']) change;
select is(pg_temp.save_refusal(1,pg_temp.plus(pg_temp.builtin(),pg_temp.step('extra')-'skill')),'22023 invalid_definition','refused: a step with a missing key');
select is(pg_temp.save_refusal(1,pg_temp.plus(pg_temp.builtin(),pg_temp.step('extra',jsonb_build_object('name_en',repeat('a',121))))),'22023 invalid_definition','refused: a name of 121 characters');
select is(pg_temp.save_refusal(1,jsonb_set(pg_temp.builtin('expense_approval'),'{facts}',pg_temp.builtin()->'facts'),'expense_approval'),'22023 invalid_definition',
  'refused: a question in a workflow that starts by itself, because nobody could answer it');
select is(pg_temp.draft(1),(select d from kept),'and no refused save touched the draft');
select is(pg_temp.save_refusal(1,pg_temp.plus(pg_temp.builtin(),pg_temp.step('extra',change::jsonb))),'ok','accepted in a step: '||change) from unnest(array[
  '{"name_en":"","name_th":"","role":null,"minutes":null,"escalate_role":null}','{"name_th":"ตรวจ (รอบ 1.5 ชม.) & ส่ง/คืน","name_en":"Dr. Som''s check #2, e.g. IPD/OPD"}',
  '{"block":"notify","minutes":null,"escalate_role":null}','{"skill":"bill_check","max_rounds":3,"minutes":999999}']) change;

-- ── Problems that block publishing ──────────────────────────────────────────
select is(pg_temp.problems(pg_temp.builtin()),'','the built-in discharge has none');
select is(pg_temp.codes(pg_temp.save(1,def)),want,'problem: '||label) from (values
  ('a missing name',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"name_en":" "}')),'missing_name:x'),
  ('a missing result name',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"outcomes":[{"key":"done","name_th":"","name_en":"Done"}]}')),'missing_name:x'),
  ('a missing question',pg_temp.builtin()||jsonb_build_object('facts',(pg_temp.builtin()->'facts')||'{"key":"vip","name_th":"","name_en":"VIP"}'::jsonb),'missing_name'),
  ('no role',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"role":null}')),'missing_role:x'),
  ('a notice to nobody',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"block":"notify","role":null,"minutes":null,"escalate_role":null}')),'missing_role:x'),
  ('an expense manager where there is no expense',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"assignee":"expense_manager"}')),'missing_role:x'),
  ('an unknown role',pg_temp.patch(pg_temp.builtin(),'teach','{"role":"no_such_role"}'),'unknown_role:teach'),
  ('an unknown role to alert',pg_temp.patch(pg_temp.builtin(),'teach','{"escalate_role":"no_such_role"}'),'unknown_role:teach'),
  ('no time limit',pg_temp.patch(pg_temp.builtin(),'teach','{"minutes":null}'),'missing_minutes:teach'),
  ('nobody to alert',pg_temp.patch(pg_temp.builtin(),'teach','{"escalate_role":null}'),'missing_escalation:teach'),
  ('a removed step',pg_temp.patch(pg_temp.builtin(),'teach','{"after":["medicine","gone"]}'),'unknown_step:teach'),
  ('a circle',pg_temp.plus(pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"after":["y"]}')),pg_temp.step('y','{"after":["x"]}')),'cycle:x cycle:y'),
  ('a step after itself',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"after":["x"]}')),'cycle:x'),
  ('an unknown question',pg_temp.patch(pg_temp.builtin(),'teach','{"when":{"fact":"vip","is":true}}'),'unknown_fact:teach'),
  ('work nobody can finish',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"outcomes":[]}')),'fact_dead_end:x'),
  ('work that can only go back',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"after":["bill"],"outcomes":[{"key":"again","name_th":"ก","name_en":"Again","goto":"bill"}]}')),'bad_goto:x fact_dead_end:x')) x(label,def,want);
create function pg_temp.send_back(previous text,target text) returns jsonb language sql as $$
  select pg_temp.plus(pg_temp.builtin(),pg_temp.step('x',jsonb_build_object('after',jsonb_build_array(previous),'outcomes',
    (pg_temp.step('x')->'outcomes')||jsonb_build_object('key','more_info','name_th','ข','name_en','Back','goto',target)))) $$;
select is(pg_temp.problems(pg_temp.patch(pg_temp.patch(pg_temp.send_back('bill',target),'check_pack','{"after":["summary","bill","x"]}'),
  'collect','{"after":["bill","record_reply","x"]}')),want,'sending work back before any external action to '||target)
  from (values ('medicine',''),('bill',''),('x','bad_goto:x'),('teach','bad_goto:x'),('release','bad_goto:x'),('gone','bad_goto:x')) x(target,want);
select is(pg_temp.problems(pg_temp.send_back(previous,target)),want,'back after '||previous||' to '||target) from (values
  ('bill','bill','bad_goto:x'),('bill','medicine','bad_goto:x'),
  ('send','send','bad_goto:x'),('send','check_pack','bad_goto:x'),
  ('collect','collect','bad_goto:x'),('collect','record_reply','bad_goto:x'),
  ('release','release','after_release:x bad_goto:x'),('release','teach','after_release:x bad_goto:x')) x(previous,target,want);
select is(pg_temp.problems(pg_temp.patch(pg_temp.builtin(),'record_reply','{"after":["check_pack"]}')),'bad_goto:record_reply','an insurer reply must wait for the submission it can repeat');
select is(pg_temp.problems(pg_temp.plus(pg_temp.send_back('y','y'),pg_temp.step('y','{"after":["collect"]}'))),'','unrelated parallel work may still return after collection');
select is(pg_temp.problems(pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"after":["release"]}'))),'after_release:x','a later Done would prevent reversal of release');
select is(pg_temp.problems(pg_temp.plus(pg_temp.builtin(),pg_temp.step('n','{"block":"notify","after":["release"]}'))),'','a notice may follow release');
select is(pg_temp.problems(pg_temp.plus(pg_temp.plus(pg_temp.builtin(),pg_temp.step('n','{"block":"notify","after":["release"]}')),
  pg_temp.step('x','{"after":["n"]}'))),'after_release:x','a notice cannot hide later work');
select ok(pg_temp.problems(pg_temp.builtin()||'{"steps":[]}') like 'locked_changed:check_pack %no_steps','no steps at all');
-- An answer that leaves nothing to do (the expense workflow has no locked step with a condition, so check the rule itself).
select is(private.workflow_problems(pg_temp.org(),'none',jsonb_build_object('trigger','manual','facts',pg_temp.builtin()->'facts','steps',jsonb_build_array(pg_temp.step('x','{"when":{"fact":"insured","is":true}}')))),
  '[{"code":"fact_dead_end","step":null}]'::jsonb,'problem: a case that would end without any work');
select is(pg_temp.codes(pg_temp.save(1,pg_temp.patch(pg_temp.builtin(),'teach',jsonb_build_object('role',role_key)))),'','a custom role of this organisation is known') from custom where n=5;
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values('custom_synthetic_other','Other','อื่น','member',(select max(position)+1 from public.roles),pg_temp.u(901));
select is(pg_temp.problems(pg_temp.patch(pg_temp.builtin(),'teach','{"role":"custom_synthetic_other"}')),'unknown_role:teach','another organisation''s role is not');

-- ── Locked steps ────────────────────────────────────────────────────────────
select is(pg_temp.problems(def),want,'locked: '||label) from (values
  ('removing the step',pg_temp.patch(pg_temp.without(pg_temp.builtin(),'collect'),'release','{"after":["record_reply","teach"]}'),'locked_changed:collect locked_changed:release'),
  ('unlocking it',pg_temp.patch(pg_temp.builtin(),'collect','{"locked":false}'),'locked_changed:collect'),
  ('only telling instead of asking',pg_temp.patch(pg_temp.builtin(),'collect','{"block":"notify"}'),'locked_changed:collect'),
  ('handing it to one person',pg_temp.patch(pg_temp.builtin(),'collect','{"assignee":"expense_manager"}'),'locked_changed:collect missing_role:collect'),
  ('a condition',pg_temp.patch(pg_temp.builtin(),'collect','{"when":{"fact":"insured","is":false}}'),'bad_goto:record_reply locked_changed:collect locked_changed:release'),
  ('no condition',pg_temp.patch(pg_temp.builtin(),'check_pack','{"when":null}'),'locked_changed:check_pack'),
  ('another result',pg_temp.patch(pg_temp.builtin(),'collect','{"outcomes":[{"key":"done","name_th":"เสร็จแล้ว","name_en":"Done"},{"key":"later","name_th":"ทีหลัง","name_en":"Later"}]}'),'locked_changed:collect'),
  ('another meaning of a result',pg_temp.patch(pg_temp.builtin(),'release','{"outcomes":[{"key":"done","name_th":"กลับบ้านแล้ว","name_en":"Not yet"}]}'),'locked_changed:release'),
  ('not waiting for the cashier',pg_temp.patch(pg_temp.builtin(),'release','{"after":["teach"]}'),'locked_changed:release'),
  ('not waiting for the insurer',pg_temp.patch(pg_temp.builtin(),'collect','{"after":["bill"]}'),'locked_changed:collect locked_changed:release'),
  ('taking out the unlocked step between two locked ones',pg_temp.patch(pg_temp.without(pg_temp.builtin(),'send'),'record_reply','{"after":[]}'),
    'bad_goto:record_reply locked_changed:collect locked_changed:record_reply locked_changed:release'),
  ('loosening the unlocked step between them',pg_temp.patch(pg_temp.builtin(),'send','{"after":[]}'),'bad_goto:record_reply locked_changed:collect locked_changed:record_reply locked_changed:release'),
  -- Skipped for an insured patient, so it would hold nothing back and the reply could be recorded before the pack is checked.
  ('a condition that skips the step between them',pg_temp.patch(pg_temp.builtin(),'send','{"when":{"fact":"insured","is":false}}'),'locked_changed:collect locked_changed:record_reply locked_changed:release'),
  ('a conditional step in front of the release',pg_temp.patch(pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"after":["collect"],"when":{"fact":"insured","is":false}}')),'release','{"after":["x","teach"]}'),'bad_goto:record_reply locked_changed:release'),
  ('another question behind the condition',jsonb_set(pg_temp.builtin(),'{facts,0,name_en}','"Self-pay"'),'locked_changed:check_pack locked_changed:record_reply'),
  ('a lock of one''s own',pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"locked":true}')),'locked_changed:x'),
  -- What a hospital may change.
  ('who, how long, whom to alert and the name may change',pg_temp.patch(pg_temp.builtin(),'collect','{"role":"ipd_billing","minutes":25,"escalate_role":"admin","name_en":"Collect payment","place":"obserp"}'),''),
  ('so may unlocked steps before it',pg_temp.patch(pg_temp.without(pg_temp.builtin(),'teach'),'release','{"after":["collect"]}'),''),
  ('an unlocked step may be taken out when the order stays',pg_temp.patch(pg_temp.without(pg_temp.builtin(),'send'),'record_reply','{"after":["check_pack"]}'),''),
  ('a step that always runs may stand between',pg_temp.patch(pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"after":["collect"]}')),'release','{"after":["x","teach"]}'),''),
  ('a second question may be added',pg_temp.patch(pg_temp.builtin()||jsonb_build_object('facts',(pg_temp.builtin()->'facts')||'{"key":"icu","name_th":"ไอซียู","name_en":"ICU"}'::jsonb),'teach','{"when":{"fact":"icu","is":false}}'),'')) x(label,def,want);
select alike(pg_temp.problems(pg_temp.patch(pg_temp.builtin('expense_approval'),'review',change),'expense_approval'),'%locked_changed:review','an expense decision stays with the manager: '||change::text)
  from unnest(array['{"assignee":null,"role":"admin"}','{"block":"notify"}','{"locked":false}','{"outcomes":[{"key":"approved","name_th":"อนุมัติ","name_en":"Approved"}]}']::jsonb[]) change;

-- ── Save: new id, editors, stale copies ─────────────────────────────────────
delete from public.workflow_definitions where org_id=pg_temp.org();
create temp table ids(label text primary key,id uuid);
insert into ids values('first',pg_temp.draft_id());
select is(pg_temp.act(1,'test_workflow',id)->'ok','true'::jsonb,'the built-in discharge passes its test') from ids where label='first';
select isnt(pg_temp.draft(1)->'tested_at','null'::jsonb,'which is marked on the draft');
insert into ids select 'second',(pg_temp.save(2,pg_temp.patch(pg_temp.builtin(),'teach','{"minutes":25}'))->>'version_id')::uuid;
select isnt((select id from ids where label='second'),(select id from ids where label='first'),'a save gives the draft a new id');
select is(pg_temp.draft(1)->'tested_at'||(pg_temp.draft(1)->'version'),'[null,1]'::jsonb,'clears the test and keeps the version number');
select is(pg_temp.refusal(3,pg_temp.save_sql(pg_temp.builtin(),(select id from ids where label='first'))),'55000 draft_changed','an editor with the old copy cannot overwrite it');
select is(pg_temp.refusal(3,format('public.save_workflow_draft(%L,%L,%L,null)',pg_temp.org(),'discharge',pg_temp.builtin())),'55000 draft_changed','nor one who names no copy');
select is(pg_temp.act_refusal(3,fn,id),'55000 draft_changed','nor can the old copy be used by '||fn) from ids,unnest(array['test_workflow','publish_workflow']) fn where label='first';
select is(pg_temp.draft(1)#>'{definition,steps,3,minutes}','25'::jsonb,'the newer draft is untouched');
select is(pg_temp.act_refusal(3,'publish_workflow',pg_temp.draft_id()),'22023 workflow_untested','a draft edited since its test cannot go live');
select is(pg_temp.save(6,pg_temp.draft(1)->'definition')->'editors',to_jsonb(array[pg_temp.u(2),pg_temp.u(6)]),'everyone who ever saved the draft stays an editor');
select is(jsonb_array_length(pg_temp.save(2,pg_temp.draft(1)->'definition')->'editors'),2,'once');

-- ── Test run ────────────────────────────────────────────────────────────────
create function pg_temp.counts() returns text language sql as $$
  select concat_ws(' ',(select count(*) from public.workflow_definitions),(select count(*) from public.workflow_versions),(select count(*) from public.workflow_cases),(select count(*) from public.work_items),
    (select count(*) from public.work_item_events),(select count(*) from public.notifications),(select count(*) from public.audit_log),(select count(*) from private.mobile_push_deliveries)) $$;
create temp table quiet as select pg_temp.counts() as c;
create temp table trial as select pg_temp.act(6,'test_workflow',pg_temp.draft_id()) as r;
select is(pg_temp.counts(),(select c from quiet),'a test leaves no case, work, history, notification or activity');
select is((select r->'ok' from trial)||(select jsonb_agg(x->'facts'||jsonb_build_object('finished',x->'finished') order by n) from trial,jsonb_array_elements(r->'runs') with ordinality y(x,n)),
  '[true,{"insured":true,"finished":true},{"insured":false,"finished":true}]'::jsonb,'both answers reach the end');
select is((select pg_temp.timeline(r#>'{runs,1}') from trial),
  'summary@0-60, medicine@0-30, check_pack@0 skipped, send@0 skipped, record_reply@0 skipped, bill@30-50, teach@30-55, collect@50-60, release@60-70','the clock of a self-pay patient');
select is((select pg_temp.timeline(r#>'{runs,0}') from trial),
  'summary@0-60, medicine@0-30, bill@30-50, teach@30-55, check_pack@60-75, send@75-85, record_reply@85-205, check_pack@205-220, send@220-230, record_reply@230-350, collect@350-360, release@360-370',
  'and of an insured one, whose pack comes back once');
select is((select r#>'{runs,0,timeline,0}' from trial),'{"step":"summary","role":"practitioner","at_minute":0,"due_minute":60,"state":"done"}'::jsonb,'one row of the timeline');
select is((select tested_by from public.workflow_versions where id=pg_temp.draft_id()),pg_temp.u(6),'the draft knows who tested it');
-- A second round past the limit goes to the person alerted.
select pg_temp.save(2,pg_temp.patch(pg_temp.builtin(),'check_pack','{"max_rounds":1}'));
select is((select string_agg(t->>'role',' ') from jsonb_array_elements(pg_temp.act(1,'test_workflow',pg_temp.draft_id())#>'{runs,0,timeline}') t where t->>'step'='check_pack'),
  'ar_claims_acct acct_manager','the test shows who gets work that came back too often');
-- Three questions, eight runs.
select pg_temp.save(2,pg_temp.patch(pg_temp.patch(pg_temp.builtin()||jsonb_build_object('facts',(pg_temp.builtin()->'facts')||'[{"key":"icu","name_th":"ก","name_en":"ICU"},{"key":"vip","name_th":"ข","name_en":"VIP"}]'::jsonb),
  'teach','{"when":{"fact":"icu","is":false}}'),'summary','{"when":{"fact":"vip","is":true}}'));
select is((select count(distinct x->'facts')||' '||bool_and(x->'finished'='true') from jsonb_array_elements(pg_temp.act(1,'test_workflow',pg_temp.draft_id())->'runs') x),'8 true','every combination of three questions is run');
-- Work nobody can finish.
select pg_temp.save(2,pg_temp.patch(pg_temp.builtin(),'teach','{"outcomes":[]}'));
create temp table stuck as select pg_temp.act(1,'test_workflow',pg_temp.draft_id()) as r;
select is((select r->'ok' from stuck),'false'::jsonb,'a workflow that cannot end fails its test');
select is((select pg_temp.timeline(r#>'{runs,1}') from stuck),
  'summary@0-60, medicine@0-30, check_pack@0 skipped, send@0 skipped, record_reply@0 skipped, bill@30-50, teach@30-50 late, collect@50-60','and shows where it stopped');
select is(pg_temp.draft(1)->'tested_at','null'::jsonb,'it does not count as tested');
select pg_temp.save(2,pg_temp.plus(pg_temp.plus(pg_temp.builtin(),pg_temp.step('x','{"after":["y"]}')),pg_temp.step('y','{"after":["x"]}')));
select is(pg_temp.act(1,'test_workflow',pg_temp.draft_id())->'ok','false'::jsonb,'nor does a circle');
select is(pg_temp.counts(),(select c from (select regexp_replace(c,'^(\S+ \S+ \S+ \S+ \S+ \S+) \S+','\1 '||(select count(*) from public.audit_log)) as c from quiet) q),'failed tests leave nothing either (only the saves are in the activity log)');

-- ── Publish ─────────────────────────────────────────────────────────────────
select is(pg_temp.act_refusal(3,'publish_workflow',pg_temp.draft_id()),'22023 workflow_incomplete','a draft with open problems cannot go live');
select pg_temp.save(2,pg_temp.patch(pg_temp.builtin(),'send','{"when":{"fact":"insured","is":false}}')),pg_temp.act(1,'test_workflow',pg_temp.draft_id());
select is(pg_temp.act_refusal(3,'publish_workflow',pg_temp.draft_id()),'22023 workflow_incomplete','nor one that loosens a locked step, tested or not');
select pg_temp.save(1,pg_temp.builtin()),pg_temp.save(2,pg_temp.builtin());
select is(pg_temp.act_refusal(3,'publish_workflow',pg_temp.draft_id()),'22023 workflow_untested','nor an untested one');
select pg_temp.act(1,'test_workflow',pg_temp.draft_id());
select is(pg_temp.act_refusal(n,'publish_workflow',pg_temp.draft_id()),'22023 own_change','editor '||n||' cannot publish it, owner or not, first or last') from unnest(array[1,2]) n;
insert into ids select 'v1',pg_temp.draft_id();
select is(pg_temp.act(3,'publish_workflow',(select id from ids where label='v1'))-array['definition','live','editors','tested_at','publishers','updated_at','updated_by'],
  jsonb_build_object('version_id',(select id from ids where label='v1'),'version',1,'status','published','problems','[]'::jsonb),'someone who never edited it publishes it');
select is(pg_temp.draft(1)->'live',pg_temp.builtin(),'it is live');
select is(pg_temp.act_refusal(3,'publish_workflow',(select id from ids where label='v1')),'55000 draft_changed','and cannot be published twice');
select is((select string_agg(action,' ' order by action) from public.audit_log where org_id=pg_temp.org() and entity='workflow' and entity_id=(select id from ids where label='v1')),'draft_saved published','saving and publishing are in the activity log');

-- ── Open cases finish on their old version ──────────────────────────────────
create function pg_temp.start(ref text,insured boolean default false) returns jsonb language sql as $$
  select pg_temp.call(13,format('public.start_case(%L,%L,%L,null,%L,%L)',pg_temp.org(),'discharge',ref,json_build_object('insured',insured),'e-'||ref)) $$;
create function pg_temp.item(ref text,step text) returns uuid language sql as $$
  select i.id from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.org_id=pg_temp.org() and c.reference=ref and i.step_key=step and not i.superseded $$;
create function pg_temp.done(n integer,ref text,step text) returns void language sql as $$
  select pg_temp.act(n,'take_work',pg_temp.item(ref,step)),pg_temp.call(n,format('public.finish_work(%L,%L,%L)',pg_temp.org(),pg_temp.item(ref,step),'done')) $$;
create function pg_temp.steps(ref text) returns text language sql as $$
  select string_agg(i.step_key,' ' order by i.step_key)||' '||min(c.status) from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.org_id=pg_temp.org() and c.reference=ref and i.status<>'skipped' $$;
select pg_temp.start('AN-OLD'),pg_temp.done(11,'AN-OLD','medicine');
-- Version 2: no teaching step, and a call to the ward after the cashier.
select is(pg_temp.save(2,pg_temp.patch(pg_temp.plus(pg_temp.without(pg_temp.builtin(),'teach'),pg_temp.step('ward_call','{"after":["collect"]}')),'release','{"after":["ward_call"]}'))-array['definition','live','version_id','publishers','updated_at','updated_by'],
  jsonb_build_object('version',2,'status','draft','problems','[]'::jsonb,'tested_at',null,'editors',jsonb_build_array(pg_temp.u(2))),'a save after publishing opens version 2, with its own editors');
select is(pg_temp.refusal(3,pg_temp.save_sql(pg_temp.builtin(),(select id from ids where label='v1'))),'55000 draft_changed','the live version is no longer the base once a draft exists');
select pg_temp.act(1,'test_workflow',pg_temp.draft_id()),pg_temp.act(1,'publish_workflow',pg_temp.draft_id());
select is((select string_agg(version||' '||status,', ' order by version) from public.workflow_versions where org_id=pg_temp.org() and key='discharge'),'1 retired, 2 published','version 2 replaces version 1');
select is(pg_temp.act_refusal(3,fn,(select id from ids where label='v1')),'55000 draft_changed','an older version cannot come back through '||fn) from unnest(array['publish_workflow','test_workflow']) fn;
select pg_temp.start('AN-NEW'),pg_temp.done(11,'AN-NEW','medicine'),pg_temp.done(12,'AN-NEW','bill'),pg_temp.done(15,'AN-NEW','collect');
select is(pg_temp.steps('AN-NEW'),'bill collect medicine summary ward_call open','a new case follows version 2');
select pg_temp.done(12,'AN-OLD','bill'),pg_temp.done(15,'AN-OLD','collect'),pg_temp.done(13,'AN-OLD','teach'),pg_temp.done(13,'AN-OLD','release'),pg_temp.done(10,'AN-OLD','summary');
select is(pg_temp.steps('AN-OLD'),'bill collect medicine release summary teach done','the open case finishes on version 1');

-- ── Pause and resume ────────────────────────────────────────────────────────
create function pg_temp.poll() returns integer language plpgsql as $$
begin
  perform set_config('request.jwt.claims','',true);
  return public.fire_late_work();
end $$;
create function pg_temp.late_alerts() returns bigint language sql as $$ select count(*) from public.notifications where org_id=pg_temp.org() and event='work_late' and recipient_id=pg_temp.u(17) $$;
select is(pg_temp.call(2,format('public.pause_workflow(%L,%L,true,%L)',pg_temp.org(),'discharge','system_down')),
  '{"key":"discharge","name_th":"เตรียมผู้ป่วยกลับบ้าน","name_en":"Discharge","live_version":2,"draft_version":null,"paused":true,"paused_reason":"system_down","cases_open":1}'::jsonb,'pausing answers with the setup row');
select is(pg_temp.call(13,format('public.start_options(%L)',pg_temp.org()))->'paused'->0->>'reason','system_down','staff read that it is paused, and why');
select is(pg_temp.refusal(2,format('public.pause_workflow(%L,%L,true,%L)',pg_temp.org(),'discharge','because')),'22023 invalid_reason','from a short list');
select is((select paused_by from public.workflow_definitions where org_id=pg_temp.org() and key='discharge'),pg_temp.u(2),'and records who did it');
select pg_temp.call(3,format('public.pause_workflow(%L,%L,true)',pg_temp.org(),'discharge'));
select is((select count(*)||' '||min(actor_id::text) from public.audit_log where org_id=pg_temp.org() and entity='workflow' and action='paused' and entity_id is not null),'1 '||pg_temp.u(2),'pausing twice is one pause, by the first person');
select is(pg_temp.refusal(13,format('public.start_case(%L,%L,%L,null,%L,%L)',pg_temp.org(),'discharge','AN-PAUSED','{"insured":false}','e-p')),'55000 workflow_paused','no case starts');
update public.work_items set created_at=created_at-interval '9 hours',due_at=due_at-interval '9 hours' where id=pg_temp.item('AN-NEW','summary');
select is(pg_temp.poll()||' '||pg_temp.late_alerts(),'0 0','late work alerts nobody');
select pg_temp.done(13,'AN-NEW','ward_call');
select is(pg_temp.steps('AN-NEW'),'bill collect medicine release summary ward_call open','but handover continues');
select is(pg_temp.call(3,format('public.pause_workflow(%L,%L,false)',pg_temp.org(),'discharge'))->'paused','false'::jsonb,'another admin resumes it');
select is((select paused_by is null and paused_at is null and paused_reason is null from public.workflow_definitions where org_id=pg_temp.org() and key='discharge'),true,'which clears the pause');
select is(pg_temp.poll()||' '||pg_temp.late_alerts()||' '||pg_temp.poll()||' '||pg_temp.late_alerts(),'1 1 0 1','the late item alerts once');

-- ── Live view ───────────────────────────────────────────────────────────────
create function pg_temp.live() returns jsonb language sql as $$ select pg_temp.call(5,format('public.workflow_live(%L,%L)',pg_temp.org(),'discharge')) $$;
create function pg_temp.live_steps() returns text language sql as $$
  select string_agg(concat_ws(' ',s->>'key',s->>'queued',s->>'taken',s->>'late',s->>'triage',s->>'problem'),', ' order by n) from jsonb_array_elements(pg_temp.live()->'steps') with ordinality x(s,n)
  where (s->>'queued')::int+(s->>'taken')::int>0 $$;
-- A case of version 1 again, with the step version 2 no longer has.
select private.workflow_open(pg_temp.org(),(select id from ids where label='v1'),null,'AN-V1','{"insured":false}','v1-again',null,now());
select pg_temp.done(11,'AN-V1','medicine'),pg_temp.act(13,'take_work',pg_temp.item('AN-V1','teach')),pg_temp.act(13,'take_work',pg_temp.item('AN-NEW','release'));
select pg_temp.call(12,format('public.report_work_problem(%L,%L,%L)',pg_temp.org(),pg_temp.item('AN-V1','bill'),'system_down'));
select private.workflow_open(pg_temp.org(),(select id from ids where label='v1'),null,'AN-TEST','{"insured":false}','test-live',null,now()-interval '1 day',p_test=>true);
select is(pg_temp.live()->'cases_open','2'::jsonb,'open cases of every version, without test cases');
select is(pg_temp.live_steps(),'summary 2 0 1 0 0, bill 1 0 0 1 1, release 0 1 0 0 0, teach 0 1 0 0 0','work by step: queued, taken, late, triage, problem; a step of the old version comes last');
select is((select array_agg(s->>'key' order by n) from jsonb_array_elements(pg_temp.live()->'steps') with ordinality x(s,n)),
  array['summary','medicine','bill','check_pack','send','record_reply','collect','release','ward_call','teach'],'every step of the live version is listed');
select is((select s->'oldest_at' from jsonb_array_elements(pg_temp.live()->'steps') s where s->>'key'='summary'),to_jsonb(now()-interval '9 hours'),'with its longest wait');
select is((select string_agg(w->>'step_key'||' '||(w->>'late')||' '||(w->>'triage')||' '||coalesce(w->>'problem_reason','-'),', ' order by n) from jsonb_array_elements(pg_temp.live()->'stuck') with ordinality x(w,n)),
  'bill false true system_down, summary true false -','work that needs help is listed first');
select is((select array_agg(k order by k collate "C") from jsonb_object_keys(pg_temp.live()#>'{stuck,0}') k),
  array['assignee_name','can_finish','can_take','created_at','due_at','id','late','link','mine','outcomes','place','problem_reason','recheck','role_en','role_key','role_th','round','site_code','site_name','status',
    'step_en','step_key','step_th','taken_at','triage','workflow_en','workflow_key','workflow_th'],'a stuck item has every work item field except the reference and the case');
update public.work_items set due_at=now()-interval '1 minute' where id=pg_temp.item('AN-V1','teach');
select is((select w->>'status'||' '||coalesce(w->>'assignee_name','nobody named') from jsonb_array_elements(pg_temp.live()->'stuck') w where w->>'step_key'='teach'),'taken nobody named','late work in someone''s hands names nobody');

-- ── Measures, from history at known times ───────────────────────────────────
create function pg_temp.at(t text) returns timestamptz language sql as $$ select (t||'+07')::timestamptz $$;
create function pg_temp.open_at(ref text,t text,insured boolean default false,test boolean default false) returns uuid language sql as $$
  select private.workflow_open(pg_temp.org(),(select id from ids where label='v1'),null,ref,jsonb_build_object('insured',insured),'m-'||ref,null,pg_temp.at(t),p_test=>test) $$;
create function pg_temp.taken_at(ref text,step text,t text) returns void language plpgsql as $$
declare w public.work_items;
begin
  update public.work_items set status='taken',taken_at=pg_temp.at(t) where id=pg_temp.item(ref,step) returning * into w;
  perform private.work_event(w,null,'taken','queued',pg_temp.at(t));
end $$;
create function pg_temp.queued_at(ref text,step text,t text,kind text) returns void language sql as $$
  select private.work_requeue(i,null,kind,pg_temp.at(t)) from public.work_items i where i.id=pg_temp.item(ref,step) $$;
create function pg_temp.done_at(ref text,step text,t text,outcome text default 'done') returns void language sql as $$
  select private.work_complete(pg_temp.item(ref,step),outcome,null,pg_temp.at(t)) $$;
create function pg_temp.metrics(a text,b text,k text default 'discharge') returns jsonb language sql as $$ select pg_temp.call(5,format('public.workflow_metrics(%L,%L,%L,%L)',pg_temp.org(),k,a,b)) $$;
-- "step samples wait touch returned late" for the steps with anything to show.
create function pg_temp.measured(m jsonb) returns text language sql as $$
  select string_agg(concat_ws(' ',s->>'key',s->>'samples',coalesce(s->>'wait_minutes_median','-'),coalesce(s->>'touch_minutes_median','-'),s->>'returned',s->>'late'),', ' order by n)
  from jsonb_array_elements(m->'steps') with ordinality x(s,n) where (s->>'samples')::int+(s->>'returned')::int+(s->>'late')::int>0 $$;
select is(pg_temp.metrics('2026-05-01','2026-05-31')-'steps','{"cases_done":0,"cases_cancelled":0,"case_minutes_median":null}'::jsonb,'nothing happened in May');
select is((select jsonb_agg(distinct s-'key') from jsonb_array_elements(pg_temp.metrics('2026-05-01','2026-05-31')->'steps') s),
  '[{"samples":0,"wait_minutes_median":null,"touch_minutes_median":null,"returned":0,"late":0}]'::jsonb,'and no step has a median without a sample');
select pg_temp.open_at('M-1','2026-05-10 08:00'),pg_temp.open_at('M-2','2026-05-10 09:00'),pg_temp.open_at('M-3','2026-05-10 23:00'),
  pg_temp.open_at('M-4','2026-05-12 08:00',true),pg_temp.open_at('M-TEST','2026-05-10 08:00',test=>true);
-- Medicine: waits 10, 20+15 and 30; hands-on 20, 5+10 and 30.
select pg_temp.taken_at('M-1','medicine','2026-05-10 08:10'),pg_temp.done_at('M-1','medicine','2026-05-10 08:30');
select pg_temp.taken_at('M-2','medicine','2026-05-10 09:20'),pg_temp.queued_at('M-2','medicine','2026-05-10 09:25','released'),
  pg_temp.taken_at('M-2','medicine','2026-05-10 09:40'),pg_temp.done_at('M-2','medicine','2026-05-10 09:50');
select pg_temp.taken_at('M-3','medicine','2026-05-10 23:30'),pg_temp.done_at('M-3','medicine','2026-05-11 00:00');
select pg_temp.taken_at('M-TEST','medicine','2026-05-10 08:01'),pg_temp.done_at('M-TEST','medicine','2026-05-10 08:02');
select is(pg_temp.measured(pg_temp.metrics('2026-05-10','2026-05-11')),'medicine 3 30.0 20.0 0 0','medians of three samples, each the whole time in the queue and in someone''s hands');
select is(pg_temp.measured(pg_temp.metrics('2026-05-10','2026-05-10')),'medicine 2 22.5 17.5 0 0','midnight in Bangkok ends the day, and test cases never count');
select is(pg_temp.measured(pg_temp.metrics('2026-05-11','2026-05-11')),'medicine 1 30.0 30.0 0 0','and starts the next one');
-- M-1 takes 2 hours and M-2 takes 3; nobody pressed take, so there is no hands-on time.
select pg_temp.done_at(r,s,d) from (values (1,'M-1','bill','2026-05-10 09:00'),(2,'M-1','teach','2026-05-10 09:00'),(3,'M-1','collect','2026-05-10 09:10'),(4,'M-1','release','2026-05-10 09:20'),(5,'M-1','summary','2026-05-10 10:00'),
  (6,'M-2','bill','2026-05-10 10:00'),(7,'M-2','teach','2026-05-10 10:00'),(8,'M-2','collect','2026-05-10 10:10'),(9,'M-2','release','2026-05-10 10:20'),(10,'M-2','summary','2026-05-10 12:00')) x(n,r,s,d) order by n;
select is(pg_temp.metrics('2026-05-10','2026-05-10')-'steps','{"cases_done":2,"cases_cancelled":0,"case_minutes_median":150.0}'::jsonb,'two cases ended, after 120 and 180 minutes');
select is(pg_temp.metrics('2026-05-11','2026-05-11')->'cases_done','0'::jsonb,'on that day only');
select is((select s from jsonb_array_elements(pg_temp.metrics('2026-05-10','2026-05-10')->'steps') s where s->>'key'='bill'),
  '{"key":"bill","samples":2,"wait_minutes_median":20.0,"touch_minutes_median":null,"returned":0,"late":0}'::jsonb,'work finished without being taken only waited');
-- M-4: the pack comes back once, the bill is returned to billing once, and the summary is late once.
select private.work_alert_late(pg_temp.at('2026-05-12 09:00'),(select id from public.workflow_cases where reference='M-4')),pg_temp.done_at('M-4','medicine','2026-05-12 09:00'),pg_temp.queued_at('M-4','bill','2026-05-12 09:05','returned'),
  pg_temp.done_at('M-4','bill','2026-05-12 09:10'),pg_temp.done_at('M-4','summary','2026-05-12 09:10'),pg_temp.done_at('M-4','check_pack','2026-05-12 09:20'),
  pg_temp.done_at('M-4','send','2026-05-12 09:30'),pg_temp.done_at('M-4','record_reply','2026-05-12 10:00','more_info'),pg_temp.done_at('M-4','check_pack','2026-05-12 10:20');
select is(pg_temp.measured(pg_temp.metrics('2026-05-12','2026-05-12')),
  'summary 1 70.0 - 0 1, medicine 1 60.0 - 0 1, bill 1 10.0 - 1 0, check_pack 2 15.0 - 1 0, send 1 10.0 - 0 0, record_reply 1 30.0 - 0 0','work sent back and late work are counted at their step');
select ok(pg_temp.metrics('2026-05-01','2026-05-31')::text !~ 'M-[0-9T]|Somying','measures hold no reference or name');
select ok(pg_temp.live()::text !~ 'AN-|M-[0-9T]|Somying','nor does the live view');
select is(pg_temp.metrics('2026-05-01','2026-05-31','expense_approval')->'cases_done','0'::jsonb,'another workflow''s measures stay apart');

-- ── The way out when everyone who may publish has edited the draft ──────────
select pg_temp.save(n,pg_temp.builtin()) from unnest(array[1,2]) n;
select is((select (d->>'publishers')||' '||coalesce(d->>'updated_by','nobody named') from pg_temp.draft(3) d),'1 synthetic-wfs-2@example.invalid','one person is left who may publish');
update public.profiles set full_name='Synthetic Admin Cherd' where id=pg_temp.u(3);
select pg_temp.save(3,pg_temp.patch(pg_temp.builtin(),'bill','{"minutes":25}')),pg_temp.act(1,'test_workflow',pg_temp.draft_id());
select is((select (d->>'publishers')||' '||(d->>'updated_by') from pg_temp.draft(1) d),'0 Synthetic Admin Cherd','now nobody is, and the page can say who changed it last');
select is((select array_agg(distinct pg_temp.act_refusal(n,'publish_workflow',pg_temp.draft_id())) from unnest(array[1,2,3]) n),array['22023 own_change'],'the last editor and the first alike');
insert into ids select 'stuck',pg_temp.draft_id();
select is(pg_temp.act_refusal(5,'discard_workflow_draft',pg_temp.draft_id()),'42501 work_forbidden','someone who only reads cannot discard it');
select is(pg_temp.act(2,'discard_workflow_draft',pg_temp.draft_id())-array['definition','tested_at','updated_at','updated_by','version_id','publishers'],
  jsonb_build_object('version',2,'status','published','problems','[]'::jsonb,'editors',pg_temp.draft(1)->'editors','live',pg_temp.draft(1)->'live'),'discarding leaves the live version');
select is(pg_temp.act_refusal(2,'discard_workflow_draft',id),'55000 draft_changed','which is not a draft, and nor is the old one any more: '||label) from (select label,id from ids where label='stuck' union all select 'live',pg_temp.draft_id()) x;
select is((select status||' '||cardinality(editors)||' '||(select count(*) from public.audit_log where entity_id=v.id and action='draft_discarded') from public.workflow_versions v where id=(select id from ids where label='stuck')),'retired 3 1','the record keeps it');
select pg_temp.save(2,pg_temp.patch(pg_temp.builtin(),'bill','{"minutes":25}')),pg_temp.act(2,'test_workflow',pg_temp.draft_id());
select is(pg_temp.act_refusal(2,'publish_workflow',pg_temp.draft_id())||' | '||pg_temp.act_refusal(3,'publish_workflow',pg_temp.draft_id()),'22023 own_change | ok','then one person makes the change and another publishes it');
-- Nothing live yet: back to the built-in steps, which nobody edited.
select pg_temp.call(50,format('public.save_workflow_draft(%L,%L,%L,%L)',pg_temp.u(901),'discharge',pg_temp.patch(pg_temp.builtin(),'bill','{"minutes":99}'),pg_temp.call(50,format('public.workflow_draft(%L,%L)',pg_temp.u(901),'discharge'))->>'version_id'));
select is((select (d->>'status')||' '||(d->>'version')||' '||(d->>'editors')||' '||(d->>'publishers')||' '||(d->'definition'=pg_temp.builtin()) from (select pg_temp.call(50,format('public.discard_workflow_draft(%L,%L)',pg_temp.u(901),
  pg_temp.call(50,format('public.workflow_draft(%L,%L)',pg_temp.u(901),'discharge'))->>'version_id')) as d) x),'draft 2 [] 1 true','a single owner who tried it out gets the built-in workflow back and may publish that');

select * from finish();
rollback;
