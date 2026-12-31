-- Handing over, giving back a whole shift, undoing Done and what owners and admins may see (docs/plans/workflow-engine-spec.md;
-- 20261231100516). Synthetic people, sites and numbers only, through the calls the app uses; tables are read directly only to prove
-- what no call shows. Parallel sessions are in db/tests/workflow-take-concurrency.test.mjs.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$ select ('b5230000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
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
create function pg_temp.state(ref text,step text) returns text language sql as $$
  select status||coalesce(' '||right(assignee::text,12)::integer,'')||case when triage then ' triage' else '' end from public.work_items where id=pg_temp.item(ref,step) $$;
create function pg_temp.attempt(item_id uuid) returns integer language sql as $$
  select attempt from public.work_items where id=item_id $$;
create function pg_temp.act_sql(fn text,id uuid,extra text default null) returns text language sql as $$
  select format('public.%s(%L,%L%s%s)',fn,pg_temp.org(),id,case when extra is null then '' else format(',%L',extra) end,
    case when fn in ('take_work','release_work','return_work','finish_work','report_work_problem') then format(',p_attempt=>%L',pg_temp.attempt(id)) else '' end) $$;
create function pg_temp.act(n integer,fn text,id uuid,extra text default null) returns jsonb language sql as $$ select pg_temp.call(n,pg_temp.act_sql(fn,id,extra)) $$;
create function pg_temp.act_refusal(n integer,fn text,id uuid,extra text default null) returns text language sql as $$ select pg_temp.refusal(n,pg_temp.act_sql(fn,id,extra)) $$;
create function pg_temp.take(n integer,ref text,step text) returns text language sql as $$ select pg_temp.act(n,'take_work',pg_temp.item(ref,step))->>'status' $$;
create function pg_temp.done(n integer,ref text,step text,outcome text default 'done') returns jsonb language plpgsql as $$
declare id uuid:=pg_temp.item(ref,step);
begin
  perform pg_temp.act(n,'take_work',id);
  return pg_temp.act(n,'finish_work',id,outcome);
end $$;
create function pg_temp.start(n integer,ref text,site text default 'BKK',insured boolean default true) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge',ref,site,json_build_object('insured',insured),gen_random_uuid())) $$;
-- To a person (or null: the team), from the holder the screen showed.
create function pg_temp.pass_sql(id uuid,to_n integer,from_n integer) returns text language sql as $$
  select format('public.hand_over_work(%L,%L,%L,%L,%L)',pg_temp.org(),id,pg_temp.u(to_n),pg_temp.u(from_n),pg_temp.attempt(id)) $$;
create function pg_temp.pass(n integer,ref text,step text,to_n integer,from_n integer default null) returns text language sql as $$
  select pg_temp.refusal(n,pg_temp.pass_sql(pg_temp.item(ref,step),to_n,from_n)) $$;
create function pg_temp.options(n integer,ref text,step text) returns text language sql as $$
  select coalesce(string_agg(right(p->>'id',12)::integer::text,' ' order by p->>'id'),'') from jsonb_array_elements(pg_temp.act(n,'hand_over_options',pg_temp.item(ref,step))->'people') p $$;
create function pg_temp.work(n integer) returns setof jsonb language sql as $$ select jsonb_array_elements(pg_temp.call(n,format('public.my_work(%L,true)',pg_temp.org()))) $$;
create function pg_temp.team(n integer) returns setof jsonb language sql as $$ select jsonb_array_elements(pg_temp.call(n,format('public.team_work(%L)',pg_temp.org()))) $$;
-- My open work of one case, as "step" in order.
create function pg_temp.sees(n integer,ref text) returns text language sql as $$
  select coalesce(string_agg(w->>'step_key',' ' order by w->>'step_key'),'') from pg_temp.work(n) w where w->>'reference'=ref and w->'cancelled'='null' and w->'moved'='null' and w->'undo_until'='null' $$;
create function pg_temp.poll() returns integer language plpgsql as $$
begin
  perform set_config('request.jwt.claims','',true);
  return public.fire_late_work();
end $$;
-- Unread alerts about one item, as "person event", in order.
create function pg_temp.unread(item uuid) returns text language sql as $$
  select coalesce(string_agg(right(recipient_id::text,12)::integer||' '||replace(event,'work_',''),', ' order by recipient_id,event),'') from public.notifications where work_item_id=item and read_at is null $$;
create function pg_temp.late(ref text,step text) returns void language sql as $$ update public.work_items set due_at=now()-interval '5 minutes' where id=pg_temp.item(ref,step) $$;
create function pg_temp.join_team(n integer,role text,site text) returns void language plpgsql as $$
begin
  insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(n),role) on conflict do nothing;
  perform pg_temp.sign_in(1);
  insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by) values(pg_temp.org(),pg_temp.u(n),role,array[site],pg_temp.u(1));
  perform pg_temp.sign_in(25);
  update public.staff_role_bindings set active=true,approved_by=pg_temp.u(25) where org_id=pg_temp.org() and user_id=pg_temp.u(n) and role_key=role;
end $$;

-- 1 owner, 2 admin, 22 IT, 25 IT and admin; 13 and 19 nurses, 14 and 24 claims officers at BKK. HKT has no pharmacist, pharmacy head or accounting manager.
create temp table people(n integer primary key,role_key text,site text);
insert into people values (10,'practitioner','BKK'),(11,'pharmacist','BKK'),(12,'ipd_billing','BKK'),(13,'ward_nurse','BKK'),(14,'ar_claims_acct','BKK'),
  (15,'cashier','BKK'),(16,'acct_manager','BKK'),(17,'ward_head','BKK'),(18,'pharmacy_head','BKK'),(19,'ward_nurse','BKK'),(20,'ward_nurse','HKT'),(21,'ward_head','HKT'),
  (22,'technology_ops',null),(24,'ar_claims_acct','BKK'),(26,'practitioner','HKT');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.u(n),'synthetic-wfh-'||n||'@example.invalid',now() from (select n from people union all values (1),(2),(25),(50)) x;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic handover hospital','synthetic-wf-handover'),(pg_temp.u(901),'Synthetic other hospital','synthetic-wf-handover-other');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'BKK','Synthetic Bangkok'),(pg_temp.org(),'HKT','Synthetic Phuket');
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(1),'owner'),(pg_temp.org(),pg_temp.u(2),'admin'),(pg_temp.org(),pg_temp.u(25),'admin'),(pg_temp.u(901),pg_temp.u(50),'owner');
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),'member' from people;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(22),'technology_ops'),(pg_temp.org(),pg_temp.u(25),'technology_ops');
select pg_temp.join_team(n,role_key,site) from people where site is not null;
delete from public.user_roles where org_id=pg_temp.org() and role_key='member' and user_id in (select pg_temp.u(n) from people);
update public.profiles set full_name='Synthetic '||case right(id::text,2) when '17' then 'Head Wipa' when '13' then 'Nurse Mali' when '19' then 'Nurse Dao' end where id in (pg_temp.u(13),pg_temp.u(17),pg_temp.u(19));
do $$ declare draft uuid:=pg_temp.call(1,format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge'))->>'version_id'; begin
  perform pg_temp.call(1,format('public.test_workflow(%L,%L)',pg_temp.org(),draft)),pg_temp.call(1,format('public.publish_workflow(%L,%L)',pg_temp.org(),draft));
end $$;

-- ── A shift change ──────────────────────────────────────────────────────────
select pg_temp.start(13,ref,insured=>false),pg_temp.done(11,ref,'medicine'),pg_temp.take(13,ref,'teach') from unnest(array['AN-1','AN-2','AN-3']) ref;
select is((select string_agg((w->>'reference')||' '||(w->>'step_key')||' '||(w->>'assignee_name'),', ' order by w->>'reference') from pg_temp.team(17) w where w->>'step_key'='teach'),
  'AN-1 teach Synthetic Nurse Mali, AN-2 teach Synthetic Nurse Mali, AN-3 teach Synthetic Nurse Mali','the ward head sees what the nurse holds, long before it is late');
select is((select string_agg(distinct w->>'step_key',' ') from pg_temp.team(17) w),'summary teach','and all other open work of the steps she heads, but not the bill');
select is(pg_temp.options(17,'AN-1','teach'),'19','one colleague can do it');
select is((select p->>'name' from jsonb_array_elements(pg_temp.act(17,'hand_over_options',pg_temp.item('AN-1','teach'))->'people') p),'Synthetic Nurse Dao','by name');
select is(pg_temp.pass(17,'AN-1','teach',19,13),'ok','the head passes it to her');
select is(pg_temp.state('AN-1','teach'),'taken 19','who has it at once');
select is(pg_temp.unread(pg_temp.item('AN-1','teach')),'13 moved, 19 queued','old and new holder are told');
select is((select string_agg(distinct message||' '||link,'') from public.notifications where org_id=pg_temp.org() and event='work_moved'),'Work you had is no longer with you. / งานของคุณไม่ได้อยู่กับคุณแล้ว /my-work','in fixed words');
select is((select (w->'handover'->'given'->>'name')||' '||(w->>'can_finish') from pg_temp.work(19) w where w->>'reference'='AN-1'),'Synthetic Head Wipa true','the new holder sees who gave it, and can finish');
select is((select (w->'moved')-'at'-'event_id'||jsonb_build_object('can',w->'can_take','finish',w->'can_finish','pass',w->'can_pass') from pg_temp.work(13) w where w->>'reference'='AN-1'),
  '{"name":"Synthetic Head Wipa","to":"Synthetic Nurse Dao","waits_for":null,"can":false,"finish":false,"pass":false}'::jsonb,'the old holder sees by whom and to whom, and nothing to press but "got it"');
select is(pg_temp.act_refusal(13,'finish_work',pg_temp.item('AN-1','teach'),'done'),'55000 work_already_taken','and can no longer finish it');
create function pg_temp.notice(n integer,item uuid) returns uuid language sql as $$
  select (w#>>'{moved,event_id}')::uuid from pg_temp.work(n) w where w->>'id'=item::text $$;
create function pg_temp.seen(n integer,item uuid,notice uuid) returns text language sql as $$
  select pg_temp.refusal(n,format('public.confirm_cancelled_work(%L,%L,%L)',pg_temp.org(),item,notice)) $$;
create temp table first_move as select pg_temp.item('AN-1','teach') as item,pg_temp.notice(13,pg_temp.item('AN-1','teach')) as event;
select is(pg_temp.pass(17,'AN-1','teach',13,19)||' '||pg_temp.pass(17,'AN-1','teach',19,13),'ok ok','the first holder gets it back and loses it again');
select ok((select event<>pg_temp.notice(13,item) from first_move),'two handoffs to the same colleague are distinct even in the same second');
select is(pg_temp.seen(13,item,event),'ok','an old acknowledgement has the same public answer') from first_move;
select pg_temp.act(13,'confirm_cancelled_work',item) from first_move;
select is(pg_temp.unread(pg_temp.item('AN-1','teach')),'13 moved, 19 queued','a delayed confirmation or missing notice id cannot clear the new alert');
create temp table second_move as select item,pg_temp.notice(13,item) as event from first_move;
select is(pg_temp.seen(13,item,event),'ok','acknowledging just this move is repeatable') from second_move,generate_series(1,2);
select is((select count(*) from pg_temp.work(13) w where w->>'reference'='AN-1'),0::bigint,'"got it" takes it off her list');
select is(pg_temp.unread(pg_temp.item('AN-1','teach')),'19 queued','and ends her alert, not her colleague''s');
select is((select count(*) from public.work_item_events where work_item_id=pg_temp.item('AN-1','teach') and kind='seen'),1::bigint,'once');
-- Back to the team.
select is(pg_temp.pass(17,'AN-2','teach',null,13)||' '||pg_temp.state('AN-2','teach'),'ok queued','back to the team');
select is(pg_temp.sees(19,'AN-2'),'teach','any nurse of the ward can take it');
select is((select w->'moved'->'to' from pg_temp.work(13) w where w->>'reference'='AN-2' and w->'moved'<>'null'),'null'::jsonb,'the old holder is told it went to the team');
select is(pg_temp.take(13,'AN-2','teach'),'taken','and may take it again');
select is((select count(*) from pg_temp.work(13) w where w->'moved'<>'null' and w->>'reference'='AN-2'),0::bigint,'which ends the message');
-- Work nobody took, and the record.
select is(pg_temp.pass(17,'AN-3','teach',null,13)||' '||pg_temp.pass(17,'AN-3','teach',19)||' '||pg_temp.state('AN-3','teach'),'ok ok taken 19','work nobody took can be passed on too');
select results_eq($$select e.kind,right(e.actor_id::text,2),right(e.from_user::text,2),right(e.to_user::text,2),e.from_status,e.to_status from public.work_item_events e
    where e.work_item_id=pg_temp.item('AN-3','teach') and e.kind='handed_over' order by e.from_status desc$$,
  $$values ('handed_over','17','13',null,'taken','queued'),('handed_over','17',null,'19','queued','taken')$$,'the record holds who, from whom and to whom');
select is_empty($$select 1 from public.audit_log where org_id=pg_temp.org() and action='handed_over' and (meta::text ~ 'b5230000-0000-4000-8000-0000000000(13|19)' or meta::text ~ 'AN-')$$,'the activity log names no person and no number');
select is(pg_temp.pass(17,'AN-3','teach',19,13),'ok','the same press again is harmless');
select is(pg_temp.pass(17,'AN-3','teach',13,13),'55000 work_changed','but a head whose screen is old takes nothing from whoever has it now');

-- ── Who may, and to whom ────────────────────────────────────────────────────
create function pg_temp.answers(ref text,step text,to_n integer,from_n integer) returns text language sql as $$
  select string_agg(a||' '||who,'; ' order by a) from (select a,string_agg(n::text,',' order by n) as who from (
    select n,pg_temp.refusal(n,pg_temp.pass_sql(pg_temp.item(ref,step),to_n,from_n)) as a from (select n from people union all values (1),(2),(25),(50)) x) y group by a) z $$;
-- The holder is checked after the right and before the person, so "work_changed" marks someone who may.
select is(pg_temp.answers('AN-3','teach',13,10),'55000 work_changed 1,2,17,25; P0002 work_not_found 10,11,12,13,14,15,16,18,19,20,21,22,24,26,50',
  'only the head of that ward at that site, owners and admins: not the holder, another head, another site, IT or another organisation');
select is(pg_temp.pass(17,'AN-3','teach',n,19),'22023 invalid_person','never to '||who) from (values (20,'a nurse of another site'),(11,'another role'),(17,'the head, who does not hold the role'),(1,'the owner'),(50,'another organisation'),(99,'nobody')) x(n,who);
select is(pg_temp.act_refusal(n,'hand_over_options',pg_temp.item('AN-3','teach')),'P0002 work_not_found','nobody else learns who is on the team') from unnest(array[13,18,21,22,50]) n;
select is(pg_temp.act(17,'hand_over_options',pg_temp.item('AN-3','teach'))-'people',jsonb_build_object('holder',pg_temp.u(19),'holder_name',(select coalesce(nullif(btrim(p.full_name),''),u.email) from auth.users u left join public.profiles p on p.id=u.id where u.id=pg_temp.u(19))),'the list says who has it now');
select is(pg_temp.options(17,'AN-3','summary'),'10','the only doctor is the only choice');
select pg_temp.take(10,'AN-3','summary');
select is(pg_temp.options(17,'AN-3','summary'),'','and when he has it there is nobody else');
select pg_temp.done(19,'AN-3','teach');
select is(pg_temp.refusal(17,pg_temp.pass_sql(pg_temp.item('AN-3','teach'),13,19)),'55000 work_changed','finished work is not passed on');
-- A problem that came to the head goes to a named nurse, and is a nurse's work again.
select pg_temp.act(19,'report_work_problem',pg_temp.item('AN-1','teach'),'waiting_person');
select is(pg_temp.options(17,'AN-1','teach'),'13 17 19','work that came to the head as a problem can go to anyone of its own team, or stay with a head');
select is(pg_temp.pass(17,'AN-1','teach',13),'ok','to the nurse she chooses');
select results_eq($$select role_key,problem_reason,right(assignee::text,2) from public.work_items where id=pg_temp.item('AN-1','teach')$$,$$values ('ward_nurse',null,'13')$$,'as the ward''s work, without the problem');
select is(pg_temp.act(13,'finish_work',pg_temp.item('AN-1','teach'),'done')->>'status','done','and she finishes it');

-- ── The end of a shift ──────────────────────────────────────────────────────
select pg_temp.start(13,ref,insured=>false),pg_temp.done(11,ref,'medicine'),pg_temp.take(13,ref,'teach') from unnest(array['AN-11','AN-12','AN-13']) ref;
select is(pg_temp.call(13,format('public.release_all_work(%L)',pg_temp.org())),'{"released":4,"alone":0}'::jsonb,'one press gives back everything she holds');
select is((select count(*) from public.work_items where org_id=pg_temp.org() and assignee=pg_temp.u(13) and status='taken'),0::bigint,'nothing is left');
select is(pg_temp.unread(pg_temp.item('AN-12','teach')),'19 queued','her colleague is alerted, not the nurse who goes home');
select is(pg_temp.call(13,format('public.release_all_work(%L)',pg_temp.org())),'{"released":0,"alone":0}'::jsonb,'pressing again changes nothing');
select is(pg_temp.refusal(50,format('public.release_all_work(%L)',pg_temp.org())),'42501 work_forbidden','not for another organisation');
select is(pg_temp.take(10,'AN-11','summary')||pg_temp.call(10,format('public.release_all_work(%L)',pg_temp.org())),'taken{"alone": 2, "released": 2}','a doctor alone at the branch is told that nobody else can do it');
select is(pg_temp.take(10,'AN-11','summary')||(pg_temp.act(10,'release_work',pg_temp.item('AN-11','summary'))->>'alone'),'takentrue','also for one item');
select is(pg_temp.take(13,'AN-11','teach')||(pg_temp.act(13,'release_work',pg_temp.item('AN-11','teach'))->>'alone'),'takenfalse','and not when a colleague can');

-- ── What an owner or admin sees ─────────────────────────────────────────────
select is((select string_agg(distinct coalesce(w->>'reference','-')||coalesce(w->>'case_id','-'),' ') from pg_temp.team(n) w where w->>'site_code'='BKK'),'--','person '||n||' reads no number and no case of a staffed branch') from unnest(array[1,2,25]) n;
select is((select count(*)>0 and bool_and(not w ? 'handover' and w->>'step_key' is not null and w->>'site_name' is not null and w->'can_pass'='true' and w->'can_take'='false') from pg_temp.team(n) w where w->>'site_code'='BKK'),true,'but the step, the branch and that it can be passed on: '||n) from unnest(array[1,2,25]) n;
select is((select count(*) from pg_temp.work(n)),0::bigint,'it is not in their own list: '||n) from unnest(array[1,2,25]) n;
select is(pg_temp.act_refusal(n,fn,pg_temp.item('AN-11','summary'),case fn when 'finish_work' then 'done' when 'report_work_problem' then 'other' end),'P0002 work_not_found','and '||fn||' is refused: '||n)
  from unnest(array[1,2,25]) n,unnest(array['take_work','finish_work','release_work','return_work','report_work_problem','undo_work']) fn;
select is((select (w->>'reference') is null and (w->>'assignee_name')='Synthetic Nurse Dao' from pg_temp.call(1,pg_temp.pass_sql(pg_temp.item('AN-11','teach'),19,null)) w),true,'passing it on answers with the holder, without the number');
select is(pg_temp.refusal(22,format('public.team_work(%L)',pg_temp.org())),'42501 work_forbidden','IT alone has no list at all');
select is((select count(*) from pg_temp.team(13)),0::bigint,'a nurse has no team to look after');
select is((select string_agg(distinct w->>'site_code',' ') from pg_temp.team(21) w),null,'and a ward head sees nothing of another site');
select is(pg_temp.call(n,format('public.start_options(%L)',pg_temp.org()))->>'leads',l,'the page knows who leads: '||n) from (values (1,'true'),(17,'true'),(13,'false')) x(n,l);
-- 1. They hold the role. 2. Triage. 3. Escalated.
select pg_temp.join_team(2,'practitioner','BKK');
select is(pg_temp.sees(2,'AN-11')||'|'||pg_temp.sees(25,'AN-11'),'summary|','an admin who is also a doctor there sees the doctor''s work, another admin does not');
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(2) and role_key='practitioner';
select pg_temp.start(20,'AN-21','HKT',false);
select is(pg_temp.sees(1,'AN-21')||'|'||pg_temp.take(1,'AN-21','medicine'),'medicine|taken','a branch without a pharmacist: the owner sees and does the medicine');
select is(pg_temp.options(21,'AN-21','summary')||'|'||pg_temp.options(1,'AN-21','medicine'),'26|2 25','and may pass it to another admin, who stands in too');
select is(pg_temp.act(1,'finish_work',pg_temp.item('AN-21','medicine'),'done')->>'status','done','and can finish it');
select is(pg_temp.sees(1,'AN-21'),'bill','then the bill, which nobody there can do; the teaching is the ward''s');
insert into auth.users(id,email,email_confirmed_at) values(pg_temp.u(27),'synthetic-wfh-27@example.invalid',now());
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(27),'member');
select pg_temp.join_team(27,'pharmacist','HKT'),pg_temp.start(20,'AN-22','HKT',false);
select is(pg_temp.sees(1,'AN-22')||'|'||pg_temp.act_refusal(1,'take_work',pg_temp.item('AN-22','medicine')),'|P0002 work_not_found','with a pharmacist there, the owner steps back');
select pg_temp.late('AN-22','medicine'),pg_temp.poll();
select is(pg_temp.unread(pg_temp.item('AN-22','medicine')),'1 late, 2 late, 25 late, 27 queued','late, and nobody heads the pharmacy there: the alert comes to owner and admins');
select is(pg_temp.sees(1,'AN-22')||'|'||pg_temp.take(1,'AN-22','medicine'),'medicine|taken','so the owner sees it and may do it');
select pg_temp.late('AN-11','summary'),pg_temp.poll();
select is(pg_temp.sees(1,'AN-11')||'|'||pg_temp.sees(17,'AN-11'),'|summary','late work of a branch with a ward head is hers, not the owner''s');
select is((select w->>'late' from pg_temp.team(1) w where w->>'id'=pg_temp.item('AN-11','summary')::text),'true','who still sees that it is late');

-- The open cases and the cancel list.
create function pg_temp.offers(ref text) returns text language sql as $$
  select coalesce(string_agg(n::text,' ' order by n),'') from (select n from people where role_key<>'technology_ops' union all values (1),(2),(25)) x
  where exists(select 1 from jsonb_array_elements(pg_temp.call(n,format('public.my_cases(%L)',pg_temp.org()))->'cases') c where c->>'reference'=ref) $$;
create function pg_temp.cancel(n integer,ref text) returns text language sql as $$ select pg_temp.refusal(n,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),pg_temp.id(ref),'bored','started')) $$;
select is(pg_temp.offers('AN-11'),'13 17 18','an open case is listed for who started it, the ward head and the head of a step that can be reversed, not for owner or admin');
select is(pg_temp.cancel(1,'AN-11')||' | '||pg_temp.cancel(17,'AN-11'),'P0002 work_not_found | 22023 invalid_reason','nor can they cancel it');
select pg_temp.start(2,'AN-31');
select is(pg_temp.offers('AN-31'),'2 17','an admin who started a case finds it; another admin does not');
select pg_temp.done(11,'AN-31','medicine');
select is(pg_temp.cancel(2,'AN-31'),'55000 case_in_progress','and is held to the rule for whoever starts one');
select is(pg_temp.offers('AN-22'),'1 2 20 21 25','a case with a step that came to owner and admins is theirs to see');
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(17);
select is(pg_temp.offers('AN-11'),'1 2 13 18 25','and where the ward has no head, they stand in for her');
select is(pg_temp.cancel(1,'AN-11'),'22023 invalid_reason','also to cancel');
select pg_temp.join_team(17,'ward_head','BKK');

-- ── Undoing Done ────────────────────────────────────────────────────────────
-- The clock cannot move inside one transaction, so what happened so far gets older instead.
create function pg_temp.minutes_pass(ref text,m integer) returns void language sql as $$
  update public.work_items set created_at=created_at-make_interval(mins=>m),done_at=done_at-make_interval(mins=>m) where case_id=pg_temp.id(ref) $$;
create function pg_temp.undo(n integer,ref text,step text,not_done boolean default null) returns text language sql as $$
  select pg_temp.refusal(n,format('public.undo_work(%L,%L,%L,%L)',pg_temp.org(),i,coalesce(not_done,false),pg_temp.attempt(i)))
    from (select coalesce(pg_temp.item(ref,step),(select id from public.work_items where case_id=pg_temp.id(ref) and step_key=step and status='done' order by round desc limit 1)) as i) x $$;
create function pg_temp.steps(ref text) returns text language sql as $$
  select string_agg(step_key||' '||status||case when round>1 then ' '||round else '' end,', ' order by step_key) from public.work_items where case_id=pg_temp.id(ref) and not superseded and status<>'skipped' $$;
select pg_temp.start(13,'AN-41',insured=>false);
create temp table answer as select pg_temp.done(11,'AN-41','medicine') as a;
select is((select (a->>'undo_until')::timestamptz-now() from answer),interval '5 minutes','the answer to Done says until when it can be undone');
create temp table followed as select id,step_key from public.work_items where case_id=pg_temp.id('AN-41') and step_key in ('bill','teach');
select is((select w->'undo_until'<>'null' from pg_temp.work(11) w where w->>'reference'='AN-41'),true,'and My work still says so after a reload');
select is(pg_temp.undo(12,'AN-41','medicine'),'P0002 work_not_found','another role cannot undo it');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(12),'pharmacist');
select pg_temp.join_team(12,'pharmacist','BKK');
select is(pg_temp.undo(12,'AN-41','medicine'),'55000 work_changed','nor can a colleague');
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(12) and role_key='pharmacist';
select is(pg_temp.undo(11,'AN-41','medicine')||' '||pg_temp.act_refusal(11,'undo_work',pg_temp.item('AN-41','medicine')),'ok ok','the pharmacist undoes it; pressing twice is harmless');
select is(pg_temp.steps('AN-41')||' | '||pg_temp.state('AN-41','medicine'),'medicine taken, summary queued | taken 11','it is in the same hands again, and the work that followed is gone');
select is((select string_agg(pg_temp.unread(id),'') from followed),'','with its alerts');
select is((select string_agg(distinct pg_temp.act_refusal(case step_key when 'bill' then 12 else 13 end,'take_work',id),'') from followed),'55000 work_changed','and whoever presses Take a moment later is told it changed');
update public.work_items set due_at=now()-interval '1 hour' where id in (select id from followed);
select is(pg_temp.poll(),0,'work that was withdrawn is never late');
select results_eq($$select kind,right(actor_id::text,2),detail->>'outcome' from public.work_item_events where work_item_id=pg_temp.item('AN-41','medicine') and kind in ('done','undone') order by seq$$,
  $$values ('done','11','done'),('undone','11','done')$$,'the record keeps both');
select pg_temp.act(11,'finish_work',pg_temp.item('AN-41','medicine'),'done');
select is(pg_temp.steps('AN-41'),'bill queued, medicine done, summary queued, teach queued','done again, the next work is the first round, not the second');
-- Not while somebody has what followed.
select pg_temp.take(12,'AN-41','bill');
select is(pg_temp.undo(11,'AN-41','medicine'),'55000 undo_too_late','once the next person has started, it stays done');
select is((select count(*) from pg_temp.work(11) w where w->>'reference'='AN-41'),0::bigint,'and My work no longer offers it');
select pg_temp.act(12,'release_work',pg_temp.item('AN-41','bill'));
select is((select w->'supervisor'->>'role_en' from pg_temp.work(11) w where w->>'reference'='AN-41' and w->'undo_until'<>'null'),(select name_en from public.roles where key='pharmacy_head'),'given back untouched, it is offered again, with the role that can reverse it later');
select is(pg_temp.undo(11,'AN-41','medicine')||' '||pg_temp.steps('AN-41'),'ok medicine taken, summary queued','and it can be undone');
select pg_temp.act(11,'finish_work',pg_temp.item('AN-41','medicine'),'done'),pg_temp.done(12,'AN-41','bill'),pg_temp.undo(12,'AN-41','bill'),pg_temp.act(12,'release_work',pg_temp.item('AN-41','bill'));
select is(pg_temp.undo(11,'AN-41','medicine'),'55000 undo_too_late','but work that was finished and undone before it was given back was not left untouched');
select pg_temp.start(13,'AN-42',insured=>false),pg_temp.done(11,'AN-42','medicine'),pg_temp.act(13,'report_work_problem',pg_temp.item('AN-42','teach'),'other');
select is(pg_temp.undo(11,'AN-42','medicine'),'55000 undo_too_late','nor after a reported problem');
select pg_temp.start(13,'AN-43',insured=>false),pg_temp.done(11,'AN-43','medicine'),pg_temp.pass(17,'AN-43','teach',19);
select is(pg_temp.undo(11,'AN-43','medicine'),'55000 undo_too_late','nor after a head passed it on');
select pg_temp.start(13,'AN-44',insured=>false),pg_temp.done(11,'AN-44','medicine'),pg_temp.minutes_pass('AN-44',5);
select is(pg_temp.undo(11,'AN-44','medicine'),'55000 undo_too_late','nor after five minutes');
select pg_temp.start(13,'AN-45',insured=>false),pg_temp.done(11,'AN-45','medicine'),pg_temp.call(17,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),pg_temp.id('AN-45'),'wrong_number','started'));
select is(pg_temp.undo(11,'AN-45','medicine'),'55000 undo_too_late','nor in a cancelled case');
-- A step joined with a parallel one: what waits for both goes back too.
select is(pg_temp.done(10,'AN-41','summary')->>'status','done','the doctor signs');
select is(pg_temp.undo(10,'AN-41','summary'),'ok','and undoes it: nothing waited for the signature of a patient who pays alone');
select pg_temp.start(13,'AN-46'),pg_temp.done(11,'AN-46','medicine'),pg_temp.done(12,'AN-46','bill'),pg_temp.take(10,'AN-46','summary');
select private.work_complete(pg_temp.item('AN-46','summary'),'done',pg_temp.u(10),now()-interval '10 seconds');
select is(pg_temp.undo(12,'AN-46','bill')||' '||pg_temp.steps('AN-46'),'ok bill taken, medicine done, summary done, teach queued','the claim pack waited for the bill and the summary, and goes back with the bill, also when the server clock was set back between the two');

-- The claim, the money and the patient: only if it did not happen.
select pg_temp.start(13,'AN-51'),pg_temp.done(11,'AN-51','medicine'),pg_temp.done(12,'AN-51','bill'),pg_temp.done(10,'AN-51','summary'),pg_temp.done(14,'AN-51','check_pack'),pg_temp.done(14,'AN-51','send');
select is(pg_temp.undo(14,'AN-51','check_pack'),'55000 undo_too_late','the officer who went on to the next step cannot go back two');
select is(pg_temp.undo(14,'AN-51','send')||' | '||pg_temp.undo(14,'AN-51','send',false),'22023 undo_unconfirmed | 22023 undo_unconfirmed','a claim that was sent cannot be un-sent');
select is(pg_temp.undo(14,'AN-51','send',true)||' '||pg_temp.steps('AN-51'),'ok bill done, check_pack done, medicine done, send taken, summary done, teach queued','only a Done pressed before sending it');
select is((select detail->'not_done' from public.work_item_events where work_item_id=pg_temp.item('AN-51','send') and kind='undone'),'true'::jsonb,'which the record says');
select pg_temp.act(14,'finish_work',pg_temp.item('AN-51','send'),'done'),pg_temp.done(14,'AN-51','record_reply','accept'),pg_temp.done(15,'AN-51','collect'),pg_temp.done(13,'AN-51','teach');
select is(pg_temp.undo(15,'AN-51','collect')||' | '||pg_temp.undo(15,'AN-51','collect',true),'22023 undo_unconfirmed | ok','the same for money');
select is((select c->>'progress' from jsonb_array_elements(pg_temp.call(17,format('public.my_cases(%L)',pg_temp.org()))->'cases') c where c->>'reference'='AN-51'),'money','the cashier has it again, so the ward cannot end the case over it');
select pg_temp.act(15,'finish_work',pg_temp.item('AN-51','collect'),'done'),pg_temp.done(19,'AN-51','release');
select is((select status from public.workflow_cases where id=pg_temp.id('AN-51')),'done','the patient is released and the case ends');
select is(pg_temp.undo(19,'AN-51','release')||' | '||pg_temp.undo(19,'AN-51','release',true),'22023 undo_unconfirmed | ok','the wrong patient on the screen: undone');
select is((select status||' '||(closed_at is null) from public.workflow_cases where id=pg_temp.id('AN-51'))||' '||pg_temp.state('AN-51','release'),'open true taken 19','and the case is open again');
select pg_temp.act(19,'finish_work',pg_temp.item('AN-51','release'),'done'),pg_temp.start(13,'AN-51');
select is((select count(*) from pg_temp.work(19) w where w->>'reference'='AN-51' and w->'undo_until'<>'null'),0::bigint,'not when the number was started again meanwhile');

-- ── Reversing someone's Done ────────────────────────────────────────────────
create function pg_temp.reverse(n integer,ref text,step text,reason text default null) returns text language sql as $$
  select pg_temp.refusal(n,format('public.reverse_work(%L,%L,%L,%L)',pg_temp.org(),i,reason,pg_temp.attempt(i))) from (select pg_temp.item(ref,step) as i) x $$;
-- An invented reason is checked last, so it marks who may, without changing anything.
create function pg_temp.reversers(ref text,step text) returns text language sql as $$
  select string_agg(a||' '||who,'; ' order by a) from (select a,string_agg(n::text,',' order by n) as who from (
    select n,pg_temp.reverse(n,ref,step,'bored') as a from (select n from people union all values (1),(2),(25),(50)) x) y where a<>'P0002 work_not_found' group by a) z $$;
-- The finished steps a person is offered in Open cases, after the number they see.
create function pg_temp.offered(n integer,ref text) returns text language sql as $$
  select string_agg(coalesce(c->>'reference','no number')||coalesce(' '||(select string_agg(r->>'step_key',' ' order by r->>'step_key') from jsonb_array_elements(c->'reversible') r),''),'; ')
  from jsonb_array_elements(pg_temp.call(n,format('public.my_cases(%L)',pg_temp.org()))->'cases') c where c->>'id'=pg_temp.id(ref)::text $$;
create function pg_temp.to_payment(ref text) returns void language sql as $$
  select pg_temp.start(13,ref,insured=>false),pg_temp.done(11,ref,'medicine'),pg_temp.done(12,ref,'bill'),pg_temp.done(10,ref,'summary'),pg_temp.done(13,ref,'teach') $$;
select pg_temp.to_payment('AN-81'),pg_temp.done(15,'AN-81','collect'),pg_temp.take(13,'AN-81','release');
select is(pg_temp.undo(15,'AN-81','collect',true),'55000 undo_too_late','the payment was marked by mistake, and the nurse already has the patient''s release');
select is(pg_temp.reversers('AN-81','collect'),'22023 invalid_reason 16','the accounting manager of that branch may reverse it: not the cashier, the ward, another branch, an owner who is not needed, IT or another organisation');
select is(pg_temp.offered(16,'AN-81')||' | '||coalesce(pg_temp.offered(17,'AN-81'),'')||' | '||coalesce(pg_temp.offered(15,'AN-81'),'-'),'AN-81 collect | AN-81 summary teach | -','and finds it in Open cases; the ward head finds her own steps there');
select is(pg_temp.reverse(16,'AN-81','collect')||' | '||pg_temp.reverse(17,'AN-81','teach','not_done'),'22023 undo_unconfirmed | 22023 invalid_reason','for money she says what really happened; for another step there is nothing to say');
create temp table held as select pg_temp.item('AN-81','release') as id;
insert into public.notification_preferences(org_id,user_id,event,in_app,email,push)
values(pg_temp.org(),pg_temp.u(13),'work_moved',false,false,false),(pg_temp.org(),pg_temp.u(15),'work_queued',false,false,false);
select is(pg_temp.reverse(16,'AN-81','collect','not_done')||' '||pg_temp.act_refusal(16,'reverse_work',pg_temp.item('AN-81','collect'),'not_done'),'ok ok','reversed; pressing twice is harmless');
select is(pg_temp.steps('AN-81')||' | '||pg_temp.state('AN-81','collect'),'bill done, collect taken, medicine done, summary done, teach done | taken 15','the cashier has it again, and the release is gone');
select is((select c->>'progress' from jsonb_array_elements(pg_temp.call(17,format('public.my_cases(%L)',pg_temp.org()))->'cases') c where c->>'reference'='AN-81'),'money','so the ward cannot end the case over it');
select is(pg_temp.unread(pg_temp.item('AN-81','collect'))||' | '||(select pg_temp.unread(id) from held),' | ','the cashier and the nurse opted out of alerts, not My work');
delete from public.notification_preferences where org_id=pg_temp.org() and user_id in (pg_temp.u(13),pg_temp.u(15));
select is((select w->'handover'->'reversed'->>'reason' from pg_temp.work(15) w where w->>'reference'='AN-81'),'not_done','the cashier sees why');
select is((select (w->'moved')-'at'-'event_id'||jsonb_build_object('can',w->'can_take','finish',w->'can_finish') from pg_temp.work(13) w where w->>'id'=(select id::text from held)),
  jsonb_build_object('name',(select nullif(btrim(full_name),'') from public.profiles where id=pg_temp.u(16)),'to',null,'waits_for',jsonb_build_object('step_th','เก็บเงินส่วนผู้ป่วย','step_en','Collect the patient share'),'can',false,'finish',false),'the nurse sees by whom, and what it waits for');
select is((select string_agg(pg_temp.act_refusal(13,fn,id,x),' ') from held,(values ('take_work',null),('finish_work','done')) f(fn,x)),'55000 work_changed 55000 work_changed','and cannot let the patient go meanwhile');
select is(pg_temp.seen(13,id,pg_temp.notice(13,id)),'ok','the nurse acknowledges this withdrawal') from held;
select is((select count(*) from pg_temp.work(13) w,held where w->>'id'=held.id::text)||(select pg_temp.unread(id) from held),'0','"got it" ends it');
select results_eq($$select kind,right(actor_id::text,2),right(to_user::text,2),detail->>'outcome',detail->>'reason' from public.work_item_events where work_item_id=pg_temp.item('AN-81','collect') and kind in ('done','reversed') order by seq$$,
  $$values ('done','15',null,'done',null),('reversed','16','15','done','not_done')$$,'the record keeps the Done, who reversed it and why');
select is_empty($$select 1 from public.audit_log where org_id=pg_temp.org() and action='reversed' and (meta::text ~ 'b5230000-0000-4000-8000-0000000000(13|15)' or meta::text ~ 'AN-')$$,'the activity log names no number and nobody else');
select is_empty($$select 1 from public.audit_log where org_id=pg_temp.org() and action in ('reversed','undone') and meta ?| array['reason','not_done','outcome']$$,
  'the correction details stay in the work history, outside the general activity log');
update public.work_items set due_at=now()-interval '1 hour' where id in (select id from held);
select pg_temp.poll();
select is((select pg_temp.unread(id) from held),'','withdrawn work is never late');
select pg_temp.act(15,'finish_work',pg_temp.item('AN-81','collect'),'done');
select is(pg_temp.steps('AN-81')||' | '||pg_temp.unread(pg_temp.item('AN-81','release')),'bill done, collect done, medicine done, release queued, summary done, teach done | 13 queued, 19 queued','paid for real, the release is the ward''s again, as a first round');
-- Once the patient has gone home.
select pg_temp.done(19,'AN-81','release');
select is(pg_temp.reverse(16,'AN-81','collect','not_done')||' | '||pg_temp.undo(15,'AN-81','collect',true),'55000 patient_released | 55000 patient_released','nobody can call the patient back from here');
select is(coalesce(pg_temp.offered(16,'AN-81'),'-')||' | '||pg_temp.offered(17,'AN-81'),'- | AN-81 release','only the ward head still finds the case, to reverse the release itself');
select is(pg_temp.reversers('AN-81','release')||' | '||pg_temp.reverse(17,'AN-81','release','to_correct'),'22023 invalid_reason 17 | 22023 invalid_reason','a release is either not true, or the patient came back');
select is(pg_temp.reverse(17,'AN-81','release','taken_back')||' '||pg_temp.state('AN-81','release'),'ok taken 19','she says so');
select is((select status||' '||(closed_at is null) from public.workflow_cases where id=pg_temp.id('AN-81')),'open true','and the case is open again');
select pg_temp.act(19,'finish_work',pg_temp.item('AN-81','release'),'done');
update public.workflow_cases set closed_at=now()-interval '1 day' where id=pg_temp.id('AN-81');
select is(pg_temp.reverse(17,'AN-81','release','not_done')||coalesce(pg_temp.offered(17,'AN-81'),''),'55000 work_changed','not a day later');
-- This number was started again (AN-51 above). Cancelling the new admission must not revive the old one.
select pg_temp.call(13,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),pg_temp.id('AN-51'),'wrong_number','none'));
select is((select count(*) from pg_temp.work(19) w where w->>'reference'='AN-51' and w->'undo_until'<>'null'),0::bigint,'still no Undo after the new case was cancelled');
select is(pg_temp.reverse(17,'AN-51','release','not_done'),'55000 work_changed','the old release is not reversible again either');
-- For a patient who pays alone the signature need not precede release.
select pg_temp.start(13,'AN-86',insured=>false),pg_temp.done(11,'AN-86','medicine'),pg_temp.done(12,'AN-86','bill'),pg_temp.done(13,'AN-86','teach'),
  pg_temp.done(15,'AN-86','collect'),pg_temp.done(19,'AN-86','release');
select pg_temp.minutes_pass('AN-86',1440),pg_temp.done(10,'AN-86','summary');
select is(pg_temp.undo(10,'AN-86','summary'),'55000 patient_released','a parallel step cannot reopen the case after the patient left');
select is(pg_temp.reverse(17,'AN-86','release','not_done'),'55000 work_changed','one day from release, even if the case closed later');
-- Only the last finished step; then the one before it.
select pg_temp.start(13,'AN-82',insured=>false),pg_temp.done(11,'AN-82','medicine'),pg_temp.done(12,'AN-82','bill'),pg_temp.take(13,'AN-82','teach');
select is(pg_temp.reverse(18,'AN-82','medicine'),'55000 next_finished','the bill is closed, so the medicine cannot be reversed under it');
select is(coalesce(pg_temp.offered(18,'AN-82'),'-')||' '||pg_temp.reverse(16,'AN-82','bill')||' '||pg_temp.offered(18,'AN-82')||' '||pg_temp.reverse(18,'AN-82','medicine'),'- ok AN-82 medicine ok','first the bill, then the medicine');
select is(pg_temp.steps('AN-82'),'medicine taken, summary queued','and what followed both is gone');
select is((select string_agg(right(from_user::text,2),' ' order by right(from_user::text,2)) from public.work_item_events e join public.work_items i on i.id=e.work_item_id where i.case_id=pg_temp.id('AN-82') and e.kind='withdrawn'),'12 13','both who had it are on record');
select pg_temp.act(11,'finish_work',pg_temp.item('AN-82','medicine'),'done'),pg_temp.call(17,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),pg_temp.id('AN-82'),'wrong_number','started'));
select is(pg_temp.reverse(18,'AN-82','medicine'),'55000 work_changed','nothing is reversed in a cancelled case');
-- The person who finished it has left the team meanwhile: it waits for the others.
select pg_temp.start(13,'AN-83',insured=>false),pg_temp.done(11,'AN-83','medicine'),pg_temp.done(19,'AN-83','teach');
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(19) and role_key='ward_nurse';
select pg_temp.join_team(19,'ward_nurse','HKT');
select is_empty($$select 1 from pg_temp.work(19) w where w->>'reference'='AN-83'$$,'a nurse moved to another branch no longer sees the old Done during the undo window');
select is(pg_temp.undo(19,'AN-83','teach'),'P0002 work_not_found','nor may the nurse undo it');
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(19) and role_key='ward_nurse';
select is(pg_temp.reverse(17,'AN-83','teach')||' '||pg_temp.state('AN-83','teach')||' '||pg_temp.unread(pg_temp.item('AN-83','teach')),'ok queued 13 queued','back with the team');
select pg_temp.join_team(19,'ward_nurse','BKK');
-- One's own Done: only where nobody else could.
insert into auth.users(id,email,email_confirmed_at) values(pg_temp.u(28),'synthetic-wfh-28@example.invalid',now());
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(28),'member');
select pg_temp.join_team(16,'cashier','BKK'),pg_temp.to_payment('AN-84'),pg_temp.done(16,'AN-84','collect');
select pg_temp.join_team(28,'acct_manager','BKK');
select is(pg_temp.reverse(16,'AN-84','collect','not_done')||' '||coalesce(pg_temp.offered(16,'AN-84'),'-')||' '||pg_temp.offered(28,'AN-84'),'22023 own_reversal AN-84 AN-84 collect','a manager who took the money herself asks the other one');
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(28) and role_key='acct_manager';
select is(pg_temp.offered(16,'AN-84')||' '||pg_temp.reverse(16,'AN-84','collect','not_done'),'AN-84 collect ok','alone, she does it, and the record says so');
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(16) and role_key='cashier';
-- Owners and admins: where nobody heads the step, without the number; with it when the step came to them.
select pg_temp.join_team(26,'ipd_billing','HKT'),pg_temp.start(20,'AN-85','HKT',false),pg_temp.done(27,'AN-85','medicine'),pg_temp.take(26,'AN-85','bill');
select is(pg_temp.offered(1,'AN-85')||' | '||pg_temp.offered(21,'AN-85')||' | '||coalesce(pg_temp.offered(16,'AN-85'),'-'),'no number medicine | AN-85 | -','a branch without a pharmacy head: the owner finds the step, not the number');
select is(pg_temp.reversers('AN-85','medicine'),'22023 invalid_reason 1,2,25','and owner or admin may reverse it');
select pg_temp.start(20,'AN-850','HKT',false),pg_temp.done(27,'AN-850','medicine');
select is(pg_temp.reverse(2,'AN-85','medicine'),'22023 invalid_reference','an unnumbered card cannot be reversed blind');
select is(pg_temp.refusal(2,format('public.reverse_work(%L,%L,p_case_code=>%L)',pg_temp.org(),pg_temp.item('AN-85','medicine'),left(pg_temp.id('AN-850')::text,8))),
  '22023 invalid_reference','a different case with the same step, actor and time does not match');
select is(pg_temp.state('AN-85','medicine'),'done 27','failed confirmations leave the finished work in place');
select is(pg_temp.refusal(2,format('public.reverse_work(%L,%L,p_case_code=>%L)',pg_temp.org(),pg_temp.item('AN-85','medicine'),upper(left(pg_temp.id('AN-85')::text,8)))),
  'ok','the owner can match the code supplied by the ward without a patient number');
select is((select w->'supervisor' from pg_temp.act(27,'finish_work',pg_temp.item('AN-85','medicine'),'done') w),'null'::jsonb,'and the pharmacist is told to ask an owner or admin');
select is((select w->'many_cases' from pg_temp.call(15,format('public.start_options(%L)',pg_temp.org())) w),'true'::jsonb,'the cashier''s page knows that there are many cases, not which');

-- A result that sent work back is undone whole. "call" waits beside the claim, for the ward.
do $$ declare d jsonb:=pg_temp.call(1,format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge')); n jsonb; begin
  n:=pg_temp.call(1,format('public.save_workflow_draft(%L,%L,%L,%L)',pg_temp.org(),'discharge',jsonb_set(d->'definition','{steps}',(d->'definition'->'steps')
    ||jsonb_build_array((d->'definition'->'steps'->3)||'{"key":"call","after":["check_pack"],"when":{"fact":"insured","is":true}}')),d->>'version_id'));
  perform pg_temp.call(1,format('public.test_workflow(%L,%L)',pg_temp.org(),n->>'version_id')),pg_temp.call(2,format('public.publish_workflow(%L,%L)',pg_temp.org(),n->>'version_id'));
end $$;
create function pg_temp.sent_back(ref text) returns void language sql as $$
  select pg_temp.start(13,ref),pg_temp.done(11,ref,'medicine'),pg_temp.done(12,ref,'bill'),pg_temp.done(10,ref,'summary'),pg_temp.done(14,ref,'check_pack'),pg_temp.done(14,ref,'send'),pg_temp.minutes_pass(ref,1);
$$;
select pg_temp.sent_back('AN-61'),pg_temp.sent_back('AN-62'),pg_temp.take(13,'AN-62','call');
select pg_temp.done(14,ref,'record_reply','more_info') from unnest(array['AN-61','AN-62']) ref;
select is(pg_temp.steps('AN-61'),'bill done, check_pack queued 2, medicine done, summary done, teach queued','the insurer asks for more, and the claim starts over');
select is(pg_temp.undo(14,'AN-61','record_reply')||' '||pg_temp.steps('AN-61'),'ok bill done, call queued, check_pack done, medicine done, record_reply taken, send done, summary done, teach queued','pressed by mistake: everything is as it was');
select is(pg_temp.unread(pg_temp.item('AN-61','call')),'13 queued, 19 queued','the call that had vanished from the ward''s list is announced again');
select is(pg_temp.undo(14,'AN-62','record_reply')||' '||pg_temp.state('AN-62','call'),'ok taken 13','and work that was in someone''s hands is in their hands again');
select is(pg_temp.act(14,'finish_work',pg_temp.item('AN-61','record_reply'),'more_info')->>'status','done','pressed on purpose the next time');
select is(pg_temp.steps('AN-61'),'bill done, check_pack queued 2, medicine done, summary done, teach queued','it is still only the second round');
select pg_temp.done(24,'AN-61','check_pack');
select is(pg_temp.undo(14,'AN-61','record_reply'),'55000 undo_too_late','once a colleague has checked the pack again, the reply stays');
-- The supervisor can, also when somebody has the pack again.
select pg_temp.sent_back('AN-63'),pg_temp.take(13,'AN-63','call'),pg_temp.done(14,'AN-63','record_reply','more_info'),pg_temp.take(24,'AN-63','check_pack');
select is((select pg_temp.refusal(16,format('public.reverse_work(%L,%L)',pg_temp.org(),id)) from public.work_items where case_id=pg_temp.id('AN-63') and step_key='record_reply' and outcome='more_info')||' '||pg_temp.steps('AN-63')||' '||pg_temp.state('AN-63','call'),
  'ok bill done, call taken, check_pack done, medicine done, record_reply taken, send done, summary done, teach queued taken 13','everything is as it was before the reply');
select pg_temp.act(14,'finish_work',pg_temp.item('AN-63','record_reply'),'accept');
-- Sent back once too often, the work goes to the supervisor, and the officer is told.
update public.work_items set round=3 where case_id=pg_temp.id('AN-62') and step_key='check_pack' and not superseded;
insert into public.work_items(org_id,case_id,step_key,round,role_key,origin_role_key,site_code,status,superseded,created_at,done_at)
  select org_id,case_id,step_key,n,role_key,origin_role_key,site_code,'done',true,now()-interval '1 hour',now()-interval '1 hour' from public.work_items cross join generate_series(1,2) n where id=pg_temp.item('AN-62','check_pack');
select is(pg_temp.act(14,'finish_work',pg_temp.item('AN-62','record_reply'),'more_info')->'passed_to'->>'role_en',(select name_en from public.roles where key='acct_manager'),'the fourth round goes to the accounting manager, and the answer says so');

-- Measurement counts the Done that stands, and nothing that was withdrawn.
create function pg_temp.measure(step text) returns jsonb language sql as $$
  select s-array['key','wait_minutes_median','touch_minutes_median'] from jsonb_array_elements(pg_temp.call(1,format('public.workflow_metrics(%L,%L,%L,%L)',pg_temp.org(),'discharge',(now() at time zone 'Asia/Bangkok')::date,(now() at time zone 'Asia/Bangkok')::date))->'steps') s where s->>'key'=step $$;
select is(pg_temp.measure('record_reply'),'{"samples":4,"returned":0,"late":0}'::jsonb,'a Done that was undone is no sample');
select is(pg_temp.measure('check_pack')->'returned','2'::jsonb,'nor did it return any work');
select is(pg_temp.measure('medicine')->'samples',(select to_jsonb(count(*)) from public.work_items i join public.workflow_cases c on c.id=i.case_id and c.status<>'cancelled' where i.org_id=pg_temp.org() and i.step_key='medicine' and i.status='done'),
  'an item done twice counts once');
-- Old screens cannot finish, undo or reverse a correction even if both presses have the same timestamp.
select pg_temp.to_payment('AN-87'),pg_temp.done(15,'AN-87','collect'),pg_temp.reverse(16,'AN-87','collect','not_done');
select is(pg_temp.refusal(15,format('public.finish_work(%L,%L,''done'')',pg_temp.org(),pg_temp.item('AN-87','collect'))),
  '55000 work_changed','a delayed Done cannot collect again after a reversal');
select pg_temp.act(15,'finish_work',pg_temp.item('AN-87','collect'),'done');
select is(pg_temp.refusal(15,format('public.undo_work(%L,%L,true)',pg_temp.org(),pg_temp.item('AN-87','collect'))),
  '55000 work_changed','an old Undo cannot take back a corrected payment');
select is(pg_temp.refusal(16,format('public.reverse_work(%L,%L,''not_done'')',pg_temp.org(),pg_temp.item('AN-87','collect'))),
  '55000 work_changed','another window still showing the first payment cannot reverse its replacement');
select is(pg_temp.state('AN-87','release'),'queued','the corrected payment still allows release');
select is((select s->>'attempt' from jsonb_array_elements(pg_temp.call(16,format('public.my_cases(%L)',pg_temp.org()))->'cases') c,
  jsonb_array_elements(c->'reversible') s where c->>'reference'='AN-87' and s->>'step_key'='collect'),'1','a fresh confirmation names the corrected payment');
select is(pg_temp.reverse(16,'AN-87','collect','not_done')||' '||pg_temp.act_refusal(16,'reverse_work',pg_temp.item('AN-87','collect'),'not_done'),
  'ok 55000 work_changed','after a second reversal only its own retry is harmless');
select is(pg_temp.refusal(16,format('public.reverse_work(%L,%L,''not_done'',1)',pg_temp.org(),pg_temp.item('AN-87','collect'))),'ok','the second reversal can be retried');
select is(pg_temp.refusal(15,format('public.take_work(%L,%L)',pg_temp.org(),pg_temp.item('AN-87','collect'))),
  '55000 work_changed','an old Take cannot stand in for taking the correction');
select is(pg_temp.refusal(15,format('public.release_work(%L,%L)',pg_temp.org(),pg_temp.item('AN-87','collect'))),
  '55000 work_changed','a delayed release cannot give back the new assignment');
select is(pg_temp.state('AN-87','collect'),'taken 15','the cashier still holds it');
select is(pg_temp.refusal(16,format('public.hand_over_work(%L,%L,null,%L,0)',pg_temp.org(),pg_temp.item('AN-87','collect'),pg_temp.u(15))),
  '55000 work_changed','a delayed handover does not release a corrected payment, even with the same holder');
select is(pg_temp.refusal(15,format('public.report_work_problem(%L,%L,''other'')',pg_temp.org(),pg_temp.item('AN-87','collect'))),
  '55000 work_changed','an old problem report cannot move the corrected payment to a supervisor');
select is(pg_temp.state('AN-87','collect'),'taken 15','the earlier screens left the assignment unchanged');
-- A wrong amount is still real money when the shift ends or the cashier loses their role.
select pg_temp.to_payment('AN-88'),pg_temp.done(15,'AN-88','collect'),pg_temp.take(13,'AN-88','release');
create temp table next_release as select pg_temp.item('AN-88','release') as id;
select is(pg_temp.reverse(16,'AN-88','collect','to_correct'),'ok','the cashier will correct the amount');
select is(pg_temp.unread(pg_temp.item('AN-88','collect'))||' | '||(select pg_temp.unread(id) from next_release),'15 queued | 13 moved','both people receive the enabled alerts');
select pg_temp.call(15,format('public.release_all_work(%L)',pg_temp.org()));
select is(pg_temp.state('AN-88','collect'),'queued','the cashier gives back the shift');
select is(pg_temp.refusal(17,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),pg_temp.id('AN-88'),'patient_stays','started')),
  '55000 case_money_taken','the ward still cannot cancel over an amount that needs correction');
-- Earlier steps cannot discard a payment or claim while the handover is still needed.
select is(pg_temp.reverse(16,'AN-88','bill'),'55000 settle_later_work','a queued wrong amount cannot be replaced by a new collection');
select is((select w#>>'{handover,reversed,reason}' from pg_temp.work(15) w where w->>'reference'='AN-88'),'to_correct','the cashier still knows money changed hands');
select pg_temp.to_payment('AN-89'),pg_temp.take(15,'AN-89','collect');
select is(pg_temp.offered(16,'AN-89'),'AN-89','do not offer a reversal under a cashier holding the payment');
select is(pg_temp.reverse(16,'AN-89','bill'),'55000 settle_later_work','cannot retract the bill under the cashier');
select is(pg_temp.state('AN-89','collect'),'taken 15','the original payment is still in hand');
select is(pg_temp.refusal(17,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),pg_temp.id('AN-89'),'patient_stays','started')),
  '55000 case_money_taken','the ward cannot bypass the warning by reversing billing');
create function pg_temp.checked_return(n integer,i uuid) returns text language sql as $$
  select pg_temp.refusal(n,format('public.release_work(%L,%L,%L,true)',pg_temp.org(),i,pg_temp.attempt(i))) $$;
select pg_temp.to_payment('AN-90'),pg_temp.take(15,'AN-90','collect');
select is(pg_temp.checked_return(15,pg_temp.item('AN-90','collect')),'ok','the cashier checks the original payment before giving it back');
select is(pg_temp.reverse(16,'AN-90','bill'),'ok','the cashier can explicitly return an untouched payment before a billing correction');
select pg_temp.sent_back('AN-91'),pg_temp.reverse(16,'AN-91','send','to_correct');
select is(pg_temp.reverse(16,'AN-91','check_pack'),'55000 settle_later_work','a mistaken submission must not be replaced by a fresh send');
select is((select w#>>'{handover,reversed,reason}' from pg_temp.work(14) w where w->>'reference'='AN-91' and w->>'step_key'='send' and w->>'status'='taken'),
  'to_correct','the claims officer keeps the warning');
-- Simulate a previously saved unsafe version. Runtime still protects physical release, even without today's publishing check.
insert into public.workflow_versions(org_id,key,version,status,definition)
  select pg_temp.org(),'discharge',99,'retired',jsonb_set(definition,'{steps}',definition->'steps'||jsonb_build_array(
    '{"key":"review","recheck_of":"release","block":"task","name_th":"ตรวจซ้ำ","name_en":"Review","role":"ward_nurse","assignee":null,
      "after":["release"],"when":null,"minutes":5,"escalate_role":"ward_head","place":"obserp","outcomes":[{"key":"correct"},{"key":"send_back","goto":"release"}]}'::jsonb))
  from private.workflow_templates() where key='discharge';
select private.workflow_open(pg_temp.org(),(select id from public.workflow_versions where org_id=pg_temp.org() and version=99),'BKK','AN-92',
  '{"insured":false}','legacy-check',pg_temp.u(13),now());
select pg_temp.done(11,'AN-92','medicine'),pg_temp.done(12,'AN-92','bill'),pg_temp.done(10,'AN-92','summary'),pg_temp.done(13,'AN-92','teach'),
  pg_temp.done(15,'AN-92','collect'),pg_temp.done(19,'AN-92','release'),pg_temp.take(13,'AN-92','review');
select is(pg_temp.refusal(13,format('public.finish_work(%L,%L,%L,%L)',pg_temp.org(),pg_temp.item('AN-92','review'),'send_back','other')),
  '55000 patient_released','a check cannot create a second physical release');
select is(pg_temp.state('AN-92','release')||' '||pg_temp.state('AN-92','review'),'done 19 taken 13','no partial write on refusal');
select is(pg_temp.reverse(16,'AN-92','collect','not_done'),'55000 patient_released','the completed release continues to protect the payment');
-- A self-pay bill does not depend on a signature via the skipped insurer branch.
select pg_temp.start(13,ref,insured=>false),pg_temp.done(10,ref,'summary'),pg_temp.done(11,ref,'medicine'),pg_temp.done(12,ref,'bill')
  from unnest(array['AN-93','AN-94','AN-95']) ref;
select pg_temp.take(15,'AN-94','collect'),pg_temp.done(15,'AN-95','collect');
create temp table pay_ids as select ref,pg_temp.item(ref,'collect') as id from unnest(array['AN-93','AN-94','AN-95']) ref;
select is(pg_temp.undo(10,'AN-93','summary'),'ok','undo does not follow an irrelevant insurance dependency');
select is(pg_temp.reverse(17,'AN-94','summary'),'ok','the ward head can correct the signature during an unrelated collection');
select is(pg_temp.undo(10,'AN-95','summary'),'ok','even a finished self-pay collection does not depend on the signature');
select is((select count(*) from pay_ids where pg_temp.item(ref,'collect')=id),3::bigint,'the original queued, held and completed items are all intact');
-- A timing alert does not invalidate an otherwise identical retry.
update public.work_items set due_at=now()-interval '1 minute' where id in (select pg_temp.item(ref,'summary') from unnest(array['AN-93','AN-94']) ref);
select private.work_alert_late(now(),pg_temp.id(ref)) from unnest(array['AN-93','AN-94']) ref;
select is(pg_temp.act_refusal(10,'undo_work',pg_temp.item('AN-93','summary')),'ok','Undo survives an intervening late alert');
select is(pg_temp.act_refusal(17,'reverse_work',pg_temp.item('AN-94','summary')),'ok','Reverse survives an intervening late alert');
-- Restore a parallel task only to someone who can still do it at this site.
select pg_temp.sent_back('AN-64'),pg_temp.take(19,'AN-64','call'),pg_temp.done(14,'AN-64','record_reply','more_info');
delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(19) and role_key='ward_nurse';
select is(pg_temp.undo(14,'AN-64','record_reply')||' '||pg_temp.state('AN-64','call'),'ok queued','a task whose holder left while it was superseded returns to its team');
select is(pg_temp.unread(pg_temp.item('AN-64','call')),'13 queued','only the remaining nurse receives it');
-- A new holding requires a new confirmation.
select pg_temp.to_payment('AN-97'),pg_temp.take(15,'AN-97','collect');
select pg_temp.join_team(24,'cashier','BKK');
select is(pg_temp.pass(16,'AN-97','collect',24,15),'ok','the head can change cashier');
select is(pg_temp.refusal(16,format('public.hand_over_work(%L,%L,%L,%L,0)',pg_temp.org(),pg_temp.item('AN-97','collect'),pg_temp.u(24),pg_temp.u(15))),
  'ok','a lost-response handoff can be retried');
select is(pg_temp.pass(16,'AN-97','collect',15,24),'ok','and later hand it back');
select is(pg_temp.refusal(15,format('public.release_work(%L,%L,0)',pg_temp.org(),pg_temp.item('AN-97','collect'))),'55000 work_changed',
  'a give-back from the first holding cannot give up the new one');
select pg_temp.to_payment('AN-98'),pg_temp.take(15,'AN-98','collect'),pg_temp.pass(16,'AN-98','collect',null,15);
select is(private.case_progress(pg_temp.org(),pg_temp.id('AN-98')),'money','a supervisor taking work away cannot vouch for the cash');
select pg_temp.take(15,'AN-98','collect');
select is(pg_temp.refusal(15,format('public.finish_work(%L,%L,''done'',null,0)',pg_temp.org(),pg_temp.item('AN-98','collect'))),
  '55000 work_changed','an old Done cannot finish a later holding by the same cashier');
select is(pg_temp.state('AN-98','collect'),'taken 15','the cashier can still check the work');
select pg_temp.to_payment('AN-99'),pg_temp.take(24,'AN-99','collect');
delete from public.user_roles where org_id=pg_temp.org() and role_key='cashier' and user_id=pg_temp.u(24);
select is(private.case_progress(pg_temp.org(),pg_temp.id('AN-99')),'money','access removal is not confirmation of untouched money');
select is(pg_temp.reverse(16,'AN-99','bill'),'55000 settle_later_work','leave the cashier queue intact after a forced return');
select is(pg_temp.undo(12,'AN-99','bill'),'55000 undo_too_late','the original billing clerk cannot silently drop the same settlement check');
select is(pg_temp.act_refusal(15,'take_work',pg_temp.item('AN-99','collect')),'ok','the remaining cashier can investigate the returned payment');
select is(pg_temp.act_refusal(15,'release_work',pg_temp.item('AN-99','collect')),'ok','the new holder can return it for investigation');
select is(private.case_progress(pg_temp.org(),pg_temp.id('AN-99')),'money','another holder giving back work does not confirm that it never happened');
select is(pg_temp.reverse(16,'AN-99','bill'),'55000 settle_later_work','a simple give-back cannot drop the payment check');
select pg_temp.take(15,'AN-98','collect'),pg_temp.call(15,format('public.release_all_work(%L)',pg_temp.org()));
select is(private.case_progress(pg_temp.org(),pg_temp.id('AN-98')),'money','ending the shift after a forced return is not an individual check');
select is(pg_temp.state('AN-98','collect'),'queued','end of shift still puts it in the queue');
select pg_temp.take(15,'AN-98','collect');
select is(pg_temp.refusal(15,format('public.release_work(%L,%L,1,true)',pg_temp.org(),pg_temp.item('AN-98','collect'))),
  '55000 work_changed','a stale confirmation cannot clear the new holding');
select is(pg_temp.checked_return(15,pg_temp.item('AN-98','collect')),'ok','the cashier can confirm that the payment never happened');
select is(private.case_progress(pg_temp.org(),pg_temp.id('AN-98')),'started','an individual check allows a billing correction');
select ok(exists(select 1 from public.work_item_events e where e.work_item_id=pg_temp.item('AN-98','collect')
  and e.kind='released' and e.actor_id=pg_temp.u(15) and e.detail @> '{"not_done":true}'),'the restricted history records who checked');
select is_empty($$select 1 from public.audit_log where entity_id=pg_temp.item('AN-98','collect') and meta ? 'not_done'$$,'that confirmation stays out of the shared history');
select pg_temp.take(15,'AN-88','collect');
select is(pg_temp.checked_return(15,pg_temp.item('AN-88','collect')),'ok','a correction can be given back');
select is(private.case_progress(pg_temp.org(),pg_temp.id('AN-88')),'money','no give-back overrides the existing wrong-amount reason');
select pg_temp.start(13,'AN-101'),pg_temp.done(11,'AN-101','medicine'),pg_temp.done(12,'AN-101','bill'),pg_temp.done(10,'AN-101','summary'),
  pg_temp.done(14,'AN-101','check_pack'),pg_temp.take(14,'AN-101','send'),pg_temp.act(14,'release_work',pg_temp.item('AN-101','send'));
select is(pg_temp.reverse(16,'AN-101','check_pack'),'55000 settle_later_work','a submission returned without checking still blocks resending');
select is(pg_temp.act_refusal(14,'take_work',pg_temp.item('AN-101','send')),'ok','the unsent document is still available to check');
select is(pg_temp.checked_return(14,pg_temp.item('AN-101','send')),'ok','the claims officer checks with the insurer');
select is(pg_temp.reverse(16,'AN-101','check_pack'),'ok','after confirming no send, the packet can be updated');
-- Withdrawal before the deadline must never turn into late access afterwards.
select pg_temp.join_team(2,'ward_nurse','BKK'),pg_temp.to_payment('AN-96'),pg_temp.done(15,'AN-96','collect'),pg_temp.take(2,'AN-96','release');
select is(pg_temp.reverse(16,'AN-96','collect','not_done'),'ok','the temporary nurse gets a withdrawal notice');
delete from public.user_roles where org_id=pg_temp.org() and role_key in ('ward_nurse','ward_head') and user_id in (pg_temp.u(2),pg_temp.u(17));
select is_empty($$select 1 from jsonb_array_elements(pg_temp.call(2,format('public.my_cases(%L)',pg_temp.org()))->'cases') c
  where c->>'reference'='AN-89'$$,'an admin covering the vacant ward role gets no number once the existing financial supervisor is responsible');
select is_empty($$select 1 from pg_temp.work(2) w where w->>'reference'='AN-96'$$,'an admin who left nursing no longer sees the withdrawal');
update public.work_items set due_at=now()-interval '1 hour' where case_id=pg_temp.id('AN-96') and step_key='release';
select is_empty($$select 1 from pg_temp.work(2) w where w->>'reference'='AN-96'$$,'a withdrawn release cannot become late and reopen the reference');
select pg_temp.join_team(17,'ward_head','BKK'),pg_temp.join_team(19,'ward_nurse','BKK');
-- The owner covered a vacant role in AN-21. A pharmacist has joined the site since then.
select is(pg_temp.reverse(2,'AN-21','medicine'),'ok','the initial triage does not prevent an authorized correction');
select is(pg_temp.state('AN-21','medicine'),'queued','reopening uses the current roster, not the old vacancy');
select is(pg_temp.sees(1,'AN-21')||'|'||pg_temp.sees(27,'AN-21'),'|medicine','only the pharmacist now has this work');
-- An administrator who took late work should retain it when the same conditions still hold.
select pg_temp.start(20,'AN-102','HKT',false);
update public.work_items set due_at=now()-interval '5 minutes' where id=pg_temp.item('AN-102','medicine');
select pg_temp.done(2,'AN-102','medicine');
select is(pg_temp.undo(2,'AN-102','medicine'),'ok','the admin doing overdue work without a pharmacy head can undo');
select is(pg_temp.state('AN-102','medicine'),'taken 2','current late access is evaluated as live work on undo');
select pg_temp.done(2,'AN-102','medicine');
select is(pg_temp.reverse(1,'AN-102','medicine'),'ok','another supervisor can reopen overdue work');
select is(pg_temp.state('AN-102','medicine'),'taken 2','the eligible admin retains the same item on reversal too');
-- Match a masked administrative card after the case has closed.
-- No ward head. The authorized nurse must still find the code after Undo expires.
select pg_temp.to_payment('AN-103'),pg_temp.done(15,'AN-103','collect'),pg_temp.done(19,'AN-103','release');
update public.work_items set done_at=now()-interval '15 minutes' where id=pg_temp.item('AN-103','release');
delete from public.user_roles where org_id=pg_temp.org() and role_key='ward_head' and user_id=pg_temp.u(17);
select is(pg_temp.offered(13,'AN-103')||'|'||pg_temp.offered(19,'AN-103'),'AN-103|AN-103','the releasing and starting nurses may match the case code, without a reversal button');
select is(coalesce(pg_temp.offered(20,'AN-103'),'-')||'|'||pg_temp.offered(2,'AN-103'),'-|no number release','the other site cannot find the case and the covering admin gets no number');
select is(pg_temp.reverse(2,'AN-103','release','not_done'),'22023 invalid_reference','a closed release cannot be reversed without the ward code');
select is(pg_temp.refusal(2,format('public.reverse_work(%L,%L,%L,0,%L)',pg_temp.org(),pg_temp.item('AN-103','release'),'not_done',(
  select left(c->>'id',8) from jsonb_array_elements(pg_temp.call(19,format('public.my_cases(%L)',pg_temp.org()))->'cases') c where c->>'reference'='AN-103'))),
  'ok','the covering admin can use the actual code from the releasing nurse');
select pg_temp.join_team(17,'ward_head','BKK');
-- The history of an erased account.
insert into auth.users(id,email,email_confirmed_at) values(pg_temp.u(30),'synthetic-wfh-30@example.invalid',now());
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(30),'member');
select pg_temp.join_team(30,'ward_nurse','BKK'),pg_temp.start(13,'AN-71',insured=>false),pg_temp.done(11,'AN-71','medicine'),pg_temp.pass(17,'AN-71','teach',30),pg_temp.pass(17,'AN-71','teach',13,30);
delete from auth.users where id=pg_temp.u(30);
select is((select count(*) from public.work_item_events where work_item_id=pg_temp.item('AN-71','teach') and kind='handed_over' and (from_user is null or from_user<>pg_temp.u(30)) and to_user is distinct from pg_temp.u(30)),2::bigint,'an erased account leaves the history without the person');
select throws_ok($$update public.work_item_events set to_user=null where work_item_id=pg_temp.item('AN-71','teach') and to_user is not null$$,'42501','Work history is append-only','which nobody else can do');
select is((select string_agg(p.proname,' ' order by p.proname) from pg_proc p where p.pronamespace='public'::regnamespace and p.proname in ('team_work','release_all_work','hand_over_options','hand_over_work','undo_work','reverse_work')
  and has_function_privilege('authenticated',p.oid,'EXECUTE') and not has_function_privilege('anon',p.oid,'EXECUTE') and not has_function_privilege('service_role',p.oid,'EXECUTE')),
  'hand_over_options hand_over_work release_all_work reverse_work team_work undo_work','only signed-in people may call');

select * from finish();
rollback;
