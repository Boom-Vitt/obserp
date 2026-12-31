-- Recheck by a second person, handover and the IT and AI team (docs/plans/workflow-engine-spec.md). Synthetic people and numbers
-- only, through the calls the app uses; the tables are read or written directly only to prove what the database itself refuses.
-- Two sessions racing are in db/tests/workflow-take-concurrency.test.mjs.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$
  select ('b5210000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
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
create function pg_temp.item(ref text,step text) returns uuid language sql as $$
  select i.id from public.work_items i join public.workflow_cases c on c.id=i.case_id
  where c.org_id=pg_temp.org() and c.reference=ref and i.step_key=step and not i.superseded $$;
create function pg_temp.q(fn text,id uuid,variadic extra text[] default '{}') returns text language sql as $$
  select format('public.%s(%L,%L%s%s)',fn,pg_temp.org(),id,(select coalesce(string_agg(format(',%L',e),'' order by n),'') from unnest(extra) with ordinality x(e,n)),
    case when fn in ('take_work','release_work','return_work','finish_work','report_work_problem') then format(',p_attempt=>%L',(select i.attempt from public.work_items i where i.id=$2)) else '' end) $$;
create function pg_temp.act(n integer,fn text,ref text,step text,variadic extra text[] default '{}') returns jsonb language sql as $$
  select pg_temp.call(n,pg_temp.q(fn,pg_temp.item(ref,step),variadic extra)) $$;
create function pg_temp.act_refusal(n integer,fn text,ref text,step text,variadic extra text[] default '{}') returns text language sql as $$
  select pg_temp.refusal(n,pg_temp.q(fn,pg_temp.item(ref,step),variadic extra)) $$;
-- Take, then finish.
create function pg_temp.done(n integer,ref text,step text,variadic extra text[] default '{done}') returns text language plpgsql as $$
begin
  perform pg_temp.act(n,'take_work',ref,step);
  return pg_temp.act(n,'finish_work',ref,step,variadic extra)->>'status';
end $$;
-- What a person may take now, and what they only follow, in alphabetical order.
create function pg_temp.mine(n integer,ref text) returns setof jsonb language sql as $$
  select w from jsonb_array_elements(pg_temp.call(n,format('public.my_work(%L,true)',pg_temp.org()))) w where w->>'reference'=ref and w->'undo_until'='null' $$;
create function pg_temp.offered(n integer,ref text) returns text language sql as $$
  select coalesce(string_agg(w->>'step_key',' ' order by w->>'step_key'),'') from pg_temp.mine(n,ref) w where w->'can_take'='true' $$;
create function pg_temp.follows(n integer,ref text) returns text language sql as $$
  select coalesce(string_agg(w->>'step_key',' ' order by w->>'step_key'),'') from pg_temp.mine(n,ref) w where w->'can_take'='false' $$;
create function pg_temp.state(ref text,step text) returns text language sql as $$
  select concat_ws(' ',i.status,i.role_key,'round '||i.round,case when i.triage then 'triage' end) from public.work_items i where i.id=pg_temp.item(ref,step) $$;
-- Who has an unread alert about a step.
create function pg_temp.told(ref text,step text) returns text language sql as $$
  select coalesce(string_agg(n::text,' ' order by n),'') from (select distinct right(recipient_id::text,12)::integer as n from public.notifications
    where work_item_id=pg_temp.item(ref,step) and read_at is null) x $$;
create function pg_temp.bind(n integer,role text,sites text[]) returns void language plpgsql as $$
begin
  perform pg_temp.sign_in(1);
  insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by) values(pg_temp.org(),pg_temp.u(n),role,sites,pg_temp.u(1));
  perform pg_temp.sign_in(2);
  update public.staff_role_bindings set active=true,approved_by=pg_temp.u(2) where org_id=pg_temp.org() and user_id=pg_temp.u(n) and role_key=role;
end $$;
create function pg_temp.join_team(n integer,role text,site text) returns void language plpgsql as $$
begin
  insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(n),role) on conflict do nothing;
  perform pg_temp.bind(n,role,array[site]);
end $$;

-- 1 owner, 2 and 3 admins, 7 and 8 IT, 9 IT and admin; 14, 15, 16 claims officers and 17 their lead at BKK.
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.u(n),'synthetic-wfr-'||n||'@example.invalid',now() from unnest(array[1,2,3,7,8,9,10,11,12,13,14,15,16,17,18,20,30]) n;
update public.profiles set full_name='Synthetic Person '||right(id::text,2) where id in (select pg_temp.u(n) from generate_series(1,30) n);
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic recheck hospital','synthetic-wf-recheck');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'BKK','Synthetic Bangkok'),(pg_temp.org(),'HKT','Synthetic Phuket');
insert into public.memberships(org_id,user_id,role) select pg_temp.org(),pg_temp.u(n),(case when n=1 then 'owner' when n in (2,3,9) then 'admin' else 'member' end)::public.role_enum
  from unnest(array[1,2,3,7,8,9,10,11,12,13,14,15,16,17,18,20]) n;
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),'technology_ops' from unnest(array[7,8,9]) n;
-- 8 holds only the IT role; 7 also has the member role every new login gets.
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(8) and role_key='member';
select pg_temp.join_team(n,role,'BKK') from (values (10,'practitioner'),(11,'pharmacist'),(12,'ipd_billing'),(13,'ward_nurse'),(14,'ar_claims_acct'),(15,'ar_claims_acct'),(17,'acct_manager'),(18,'cashier')) x(n,role);

-- ── A discharge whose claim pack is rechecked before it is sent ─────────────
create function pg_temp.patch(def jsonb,step text,change jsonb) returns jsonb language sql as $$
  select jsonb_set(def,'{steps}',(select jsonb_agg(case when s->>'key'=step then s||change else s end order by n) from jsonb_array_elements(def->'steps') with ordinality x(s,n))) $$;
create function pg_temp.recheck(k text,checked text,change jsonb default '{}') returns jsonb language sql as $$
  select jsonb_build_object('key',k,'recheck_of',checked,'block','task','name_th','ตรวจซ้ำ','name_en','Recheck','role','ar_claims_acct','assignee',null,'after',jsonb_build_array(checked),
    'when',null,'minutes',10,'escalate_role','acct_manager','place','obserp','outcomes',jsonb_build_array('{"key":"correct","name_th":"ถูกต้อง","name_en":"Correct"}'::jsonb,
      jsonb_build_object('key','send_back','name_th','ส่งกลับแก้ไข','name_en','Send back','goto',checked)),'max_rounds',null,'locked',false,'skill',null)||change $$;
create function pg_temp.plus(def jsonb,step jsonb) returns jsonb language sql as $$ select jsonb_set(def,'{steps}',def->'steps'||step) $$;
create function pg_temp.builtin(k text default 'discharge') returns jsonb language sql as $$ select definition from private.workflow_templates() where key=k $$;
create function pg_temp.rechecked() returns jsonb language sql as $$
  select pg_temp.patch(pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('again','check_pack')),'send','{"after":["again"]}') $$;
create function pg_temp.draft(n integer default 1) returns jsonb language sql as $$ select pg_temp.call(n,format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge')) $$;
create function pg_temp.draft_id() returns uuid language sql as $$ select (pg_temp.draft()->>'version_id')::uuid $$;
create function pg_temp.save_sql(def jsonb) returns text language sql as $$
  select format('public.save_workflow_draft(%L,%L,%L,%L)',pg_temp.org(),'discharge',def,pg_temp.draft_id()) $$;
create function pg_temp.codes(def jsonb) returns text language sql as $$
  select coalesce(string_agg(concat_ws(':',p->>'code',p->>'step'),' ' order by p->>'code',p->>'step'),'') from jsonb_array_elements(pg_temp.call(1,pg_temp.save_sql(def))->'problems') p $$;

select is(pg_temp.refusal(7,pg_temp.save_sql(pg_temp.rechecked())),'ok','someone in IT adds a recheck to the discharge draft');
select is(pg_temp.draft()->'problems','[]'::jsonb,'and it has no problems');
create temp table trial as select pg_temp.call(8,pg_temp.q('test_workflow',pg_temp.draft_id())) as r;
select is((select string_agg((t->>'step')||' '||(t->>'state'),', ' order by n) from trial,jsonb_array_elements(r#>'{runs,0,timeline}') with ordinality x(t,n) where t->>'step' in ('check_pack','again','send')),
  'check_pack done, again done, check_pack done, again done, send done, check_pack done, again done, send done','a test sends the pack back once from each step that can, and passes the recheck');
select is((select string_agg((t->>'step')||' '||(t->>'state'),', ' order by n) from trial,jsonb_array_elements(r#>'{runs,1,timeline}') with ordinality x(t,n) where t->>'step' in ('check_pack','again')),
  'check_pack skipped, again skipped','a self-pay patient has no pack, so there is nothing to recheck');
select is((select r->'ok' from trial),'true'::jsonb,'both answers reach the end');
select is(pg_temp.call(2,pg_temp.q('publish_workflow',pg_temp.draft_id()))->>'status','published','an admin who did not edit it publishes it');

create function pg_temp.start(ref text,insured boolean default true) returns jsonb language sql as $$
  select pg_temp.call(13,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge',ref,'BKK',json_build_object('insured',insured),'e-'||ref)) $$;
-- Up to the claim pack, which then waits for a claims officer.
create function pg_temp.to_pack(ref text) returns void language plpgsql as $$
begin
  perform pg_temp.start(ref);
  perform pg_temp.done(11,ref,'medicine'); perform pg_temp.done(12,ref,'bill'); perform pg_temp.done(10,ref,'summary');
end $$;

-- ── The person who finished the step ────────────────────────────────────────
select pg_temp.to_pack('AN-1');
-- 15 takes it first and gives it back; 14 finishes it.
select pg_temp.act(15,'take_work','AN-1','check_pack'),pg_temp.act(15,'release_work','AN-1','check_pack');
select pg_temp.done(14,'AN-1','check_pack');
select is(pg_temp.offered(14,'AN-1')||pg_temp.follows(14,'AN-1')||'|'||pg_temp.offered(15,'AN-1'),'|again','the recheck is offered to the colleague, not to the person who finished the pack');
select is(pg_temp.told('AN-1','again'),'15','and only the colleague is told');
select is(array(select pg_temp.act_refusal(14,fn,'AN-1','again')) ,array['22023 own_recheck'],'asking for it anyway is refused: '||fn) from unnest(array['take_work','release_work','return_work']) fn;
select is(pg_temp.act_refusal(14,'finish_work','AN-1','again','correct'),'22023 own_recheck','finishing it too');
select is(pg_temp.act_refusal(14,'report_work_problem','AN-1','again','other'),'22023 own_recheck','and passing it on as a problem');
select is(pg_temp.act_refusal(13,'take_work','AN-1','again'),'P0002 work_not_found','a nurse learns nothing about it');
select is(pg_temp.act(15,'take_work','AN-1','again')->>'status','taken','who only took the pack first may recheck it');
select throws_ok(format('update public.work_items set assignee=%L where id=%L',pg_temp.u(14),pg_temp.item('AN-1','again')),'23514',null,'the table refuses to give it to that person, whoever asks');
select throws_ok(format('update public.work_items set status=''done'',assignee=null,done_by=%L,done_at=now() where id=%L',pg_temp.u(14),pg_temp.item('AN-1','again')),'23514',null,'or to record them as the one who finished it');

-- ── Sending back, with a reason ─────────────────────────────────────────────
select is(pg_temp.act_refusal(15,'finish_work','AN-1','again','send_back'),'22023 invalid_reason','sending back needs a reason');
select is(pg_temp.act_refusal(15,'finish_work','AN-1','again','send_back','bored'),'22023 invalid_reason','from the list');
select is(pg_temp.act_refusal(15,'finish_work','AN-1','again','correct','other'),'22023 invalid_reason','and a correct pack has none');
select is(pg_temp.act(15,'finish_work','AN-1','again','send_back','missing_document')->>'status','done','the colleague sends it back');
select is(pg_temp.refusal(15,pg_temp.q('finish_work',(select i.id from public.work_items i where i.case_id=(select case_id from public.work_items where id=pg_temp.item('AN-1','check_pack')) and i.step_key='again' and i.round=1),'send_back',r)),
  want,'the same press again: '||r) from (values ('missing_document','ok'),('other','55000 work_changed')) x(r,want);
select is(pg_temp.state('AN-1','check_pack')||', '||coalesce(pg_temp.state('AN-1','again'),'no recheck'),'queued ar_claims_acct round 2, no recheck','the pack starts a second round');
select is((select detail from public.work_item_events where org_id=pg_temp.org() and kind='done' and detail ? 'reason'),
  '{"step":"again","round":1,"outcome":"send_back","goto":"check_pack","reason":"missing_document"}'::jsonb,'the reason is in the history');
-- This time 15, who did the first recheck, finishes the pack, and 14 may recheck it.
select pg_temp.done(15,'AN-1','check_pack');
select is(pg_temp.offered(15,'AN-1')||'|'||pg_temp.offered(14,'AN-1'),'|again','in the new round the rule follows whoever finished it this time');
select is(pg_temp.act_refusal(15,'take_work','AN-1','again'),'22023 own_recheck','the other way round');
select is(pg_temp.done(14,'AN-1','again','correct'),'done','the second recheck passes');
select is(pg_temp.offered(14,'AN-1'),'send','and the pack can be sent');


-- ── Reversing a Done opens no way round the second person ───────────────────
select pg_temp.to_pack('AN-R1'),pg_temp.done(14,'AN-R1','check_pack'),pg_temp.act(15,'take_work','AN-R1','again');
select is(pg_temp.act_refusal(17,'reverse_work','AN-R1','check_pack')||' '||pg_temp.state('AN-R1','check_pack')||' '||coalesce(pg_temp.state('AN-R1','again'),'gone'),'ok taken ar_claims_acct round 1 gone','the lead reverses the pack while a colleague is rechecking it');
select is(pg_temp.act_refusal(14,'release_work','AN-R1','check_pack')||' '||pg_temp.done(15,'AN-R1','check_pack')||' '||pg_temp.act_refusal(15,'take_work','AN-R1','again')||' '||pg_temp.act_refusal(14,'take_work','AN-R1','again'),
  'ok done 22023 own_recheck ok','the next recheck excludes whoever finished the pack this time');
select pg_temp.to_pack('AN-R2'),pg_temp.act(14,'report_work_problem','AN-R2','check_pack','other'),pg_temp.done(17,'AN-R2','check_pack'),pg_temp.done(14,'AN-R2','again','correct');
select is(pg_temp.act_refusal(17,'reverse_work','AN-R2','again'),'22023 own_recheck','a lead who did the pack cannot reverse the recheck of it');
select is((select string_agg(r->>'step_key',' ') from jsonb_array_elements(pg_temp.call(17,format('public.my_cases(%L)',pg_temp.org()))->'cases') c cross join jsonb_array_elements(c->'reversible') r where c->>'reference'='AN-R2'),null,'nor is offered it');

-- ── Only one person can do both: triage, never the same person ──────────────
create function pg_temp.leave_team(n integer,role text) returns void language sql as $$
  delete from public.staff_role_bindings where org_id=pg_temp.org() and user_id=pg_temp.u(n) and role_key=role $$;
select pg_temp.leave_team(15,'ar_claims_acct');
select pg_temp.to_pack('AN-2'),pg_temp.done(14,'AN-2','check_pack');
select is(pg_temp.state('AN-2','again'),'queued ar_claims_acct round 1 triage','with one claims officer the recheck goes to triage');
select is(pg_temp.offered(14,'AN-2')||pg_temp.follows(14,'AN-2')||'|'||pg_temp.act_refusal(14,'take_work','AN-2','again'),'|22023 own_recheck','and not back to that officer');
select is(pg_temp.told('AN-2','again')||'|'||pg_temp.offered(1,'AN-2')||'|'||pg_temp.offered(2,'AN-2'),'1 2 3 9|again|again','owner and admins are told, and may do it');
select pg_temp.join_team(15,'ar_claims_acct','BKK');
select is(pg_temp.state('AN-2','again')||'|'||pg_temp.told('AN-2','again'),'queued ar_claims_acct round 1|15','a second officer ends the triage and is told');
select pg_temp.act(15,'take_work','AN-2','again'),pg_temp.leave_team(15,'ar_claims_acct');
select is(pg_temp.state('AN-2','again')||'|'||pg_temp.told('AN-2','again'),'queued ar_claims_acct round 1 triage|1 2 3 9','when that officer leaves, the work goes to triage and not to the first one');
-- Nobody in the team: an admin does the pack in triage, and then may not recheck it, whatever roles the admin takes on.
select pg_temp.leave_team(14,'ar_claims_acct'),pg_temp.to_pack('AN-3'),pg_temp.done(2,'AN-3','check_pack');
select is(pg_temp.offered(2,'AN-3')||'|'||pg_temp.follows(2,'AN-3')||'|'||pg_temp.act_refusal(2,'take_work','AN-3','again'),'|again|22023 own_recheck','an admin who finished the pack only sees the recheck');
select is(pg_temp.told('AN-3','again')||'|'||pg_temp.offered(3,'AN-3'),'1 3 9|again','the others are told and may do it');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(3),'ar_claims_acct'),(pg_temp.org(),pg_temp.u(2),'ar_claims_acct');
select pg_temp.join_team(14,'ar_claims_acct','BKK');
select is(pg_temp.act_refusal(2,'take_work','AN-3','again')||'|'||pg_temp.offered(14,'AN-3'),'22023 own_recheck|again','taking on the role does not help');
delete from public.user_roles where org_id=pg_temp.org() and user_id in (pg_temp.u(2),pg_temp.u(3)) and role_key='ar_claims_acct';
select pg_temp.join_team(15,'ar_claims_acct','BKK');

-- ── A head: problem, return, late, too many rounds ──────────────────────────
select pg_temp.to_pack('AN-4'),pg_temp.act(14,'report_work_problem','AN-4','check_pack','missing_information'),pg_temp.done(17,'AN-4','check_pack');
select is(pg_temp.offered(14,'AN-4')||'|'||pg_temp.offered(15,'AN-4'),'again|again','who passed the pack on as a problem did not finish it, and may recheck');
select pg_temp.act(15,'report_work_problem','AN-4','again','other');
select is(pg_temp.state('AN-4','again')||'|'||pg_temp.told('AN-4','again')||'|'||pg_temp.offered(17,'AN-4'),'queued acct_manager round 1 triage|1 2 3 9|',
  'a problem would go to the head, but the head finished the pack: triage');
select is(pg_temp.act_refusal(17,'take_work','AN-4','again'),'22023 own_recheck','the head is refused');
select pg_temp.act(2,'return_work','AN-4','again');
select is(pg_temp.state('AN-4','again')||'|'||pg_temp.told('AN-4','again'),'queued ar_claims_acct round 1|14 15','returned to the team, the rule stays');
update public.work_items set due_at=now()-interval '1 minute' where id=pg_temp.item('AN-4','again');
select set_config('request.jwt.claims','',true),public.fire_late_work();
select is(pg_temp.follows(17,'AN-4')||'|'||pg_temp.told('AN-4','again'),'again|14 15 17','late, the head hears of it and sees it read only');
select pg_temp.to_pack('AN-5');
select pg_temp.done(14,'AN-5','check_pack'),pg_temp.done(15,'AN-5','again','send_back','wrong_amount') from generate_series(1,3);
select is(pg_temp.state('AN-5','check_pack'),'queued acct_manager round 4','the fourth round goes to the head, as for any work sent back');
select pg_temp.done(17,'AN-5','check_pack');
select is(pg_temp.offered(17,'AN-5')||'|'||pg_temp.offered(14,'AN-5'),'|again','who cannot recheck it');

-- ── Finished by nobody on record ────────────────────────────────────────────
select pg_temp.to_pack('AN-6'),private.work_complete(pg_temp.item('AN-6','check_pack'),'done',null,now());
select is(pg_temp.offered(14,'AN-6')||'|'||pg_temp.offered(15,'AN-6'),'again|again','after a step the system finished, anyone in the team may recheck');
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(30),'member');
select pg_temp.join_team(30,'ar_claims_acct','BKK'),pg_temp.to_pack('AN-7'),pg_temp.done(30,'AN-7','check_pack');
delete from auth.users where id=pg_temp.u(30);
select is(pg_temp.state('AN-7','again')||'|'||pg_temp.offered(14,'AN-7'),'queued ar_claims_acct round 1|again','erasing the account of whoever finished it leaves the recheck to the team');

-- ── What may be published ───────────────────────────────────────────────────
select is(pg_temp.refusal(1,pg_temp.save_sql(pg_temp.patch(pg_temp.rechecked(),'again',change::jsonb))),'22023 invalid_definition','refused: '||change)
  from unnest(array['{"recheck_of":null}','{"recheck_of":7}','{"recheck_of":"Check Pack"}']) change;
select is(pg_temp.codes(pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x',effect))),
  case when effect='release' then 'after_release:x bad_goto:x' else 'bad_goto:x' end,'a recheck cannot repeat '||effect)
  from unnest(array['send','collect','release']) effect;
select is(pg_temp.refusal(2,pg_temp.q('publish_workflow',pg_temp.draft_id())),'22023 workflow_incomplete','a second publisher cannot approve a recheck that repeats release');
select is(pg_temp.codes(def),want,'recheck: '||label) from (values
  ('after the insurer was sent the pack',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','check_pack','{"after":["record_reply"]}')),'bad_goto:x'),
  ('in parallel with sending',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','check_pack')),'bad_goto:x'),
  ('in parallel with billing',pg_temp.patch(pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','medicine','{"after":["teach"]}')),'release','{"after":["collect","teach","x"]}'),'bad_goto:x'),
  ('of a step that always comes before it, through another one',pg_temp.patch(pg_temp.patch(pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','medicine','{"after":["teach"]}')),'release','{"after":["collect","teach","x"]}'),'bill','{"after":["medicine","x"]}'),''),
  ('skipped insurance steps let self-pay collection bypass the check',pg_temp.patch(pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','summary')),'check_pack','{"after":["bill","x"]}'),'bad_goto:x'),
  ('insured cases only, before sending',pg_temp.patch(pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','summary','{"when":{"fact":"insured","is":true}}')),'check_pack','{"after":["bill","x"]}'),''),
  ('names and role may change',pg_temp.patch(pg_temp.rechecked(),'again','{"role":"acct_manager","name_en":"Second look","outcomes":[{"key":"send_back","name_th":"แก้","name_en":"Fix it","goto":"check_pack"},{"key":"correct","name_th":"ผ่าน","name_en":"Pass"}]}'),''),
  ('of a step that does not exist',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','gone')),'bad_goto:x bad_recheck:x unknown_step:x'),
  ('of itself',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','x','{"after":[]}')),'bad_goto:x bad_recheck:x'),
  ('of a step it does not wait for',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','bill','{"after":["summary"]}')),'bad_goto:x bad_recheck:x'),
  -- The pack is skipped for a self-pay patient, and then the recheck would not wait for the bill.
  ('that some answers let run too early',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','bill','{"after":["check_pack"]}')),'bad_goto:x bad_recheck:x'),
  ('of a recheck',pg_temp.plus(pg_temp.rechecked(),pg_temp.recheck('x','again')),'bad_goto:x bad_recheck:x'),
  ('of a notice',pg_temp.plus(pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('n','bill','{"block":"notify","minutes":null,"escalate_role":null,"outcomes":[]}')-'recheck_of'),pg_temp.recheck('x','n')),'bad_recheck:x'),
  ('that is a notice',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','bill','{"block":"notify"}')),'bad_goto:x bad_recheck:x'),
  ('that cannot send back',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','bill','{"outcomes":[{"key":"correct","name_th":"ก","name_en":"Correct"}]}')),'bad_recheck:x'),
  ('that sends back elsewhere',pg_temp.plus(pg_temp.builtin(),pg_temp.recheck('x','bill','{"outcomes":[{"key":"correct","name_th":"ก","name_en":"Correct"},{"key":"send_back","name_th":"ข","name_en":"Back","goto":"medicine"}]}')),'bad_goto:x bad_recheck:x'),
  ('with a third result',pg_temp.plus(pg_temp.builtin(),jsonb_set(pg_temp.recheck('x','bill'),'{outcomes,2}','{"key":"skip","name_th":"ข้าม","name_en":"Skip"}')),'bad_goto:x bad_recheck:x'),
  ('on a locked step',pg_temp.patch(pg_temp.builtin(),'collect','{"recheck_of":"bill"}'),'bad_recheck:collect locked_changed:collect'),
  ('skipped where a locked step needs it',pg_temp.patch(pg_temp.rechecked(),'again','{"when":{"fact":"insured","is":false}}'),'locked_changed:collect locked_changed:record_reply locked_changed:release'),
  ('work for the IT team',pg_temp.patch(pg_temp.rechecked(),'again','{"role":"technology_ops"}'),'open_role:again'),
  ('late work for the IT team',pg_temp.patch(pg_temp.rechecked(),'teach','{"escalate_role":"technology_ops"}'),'open_role:teach'),
  ('work for everyone',pg_temp.patch(pg_temp.rechecked(),'teach','{"role":"member"}'),'open_role:teach')) x(label,def,want);
select is((select string_agg(key,' ') from private.workflow_templates() where definition::text like '%recheck_of%'),null,'no built-in workflow has a recheck');
-- A built-in recheck would be protected like the rest of a locked step.
alter function private.workflow_templates() rename to workflow_templates_before;
create function private.workflow_templates() returns table(key text,name_th text,name_en text,definition jsonb) language sql stable set search_path='' as $$
  select t.key,t.name_th,t.name_en,case when t.key='discharge' then pg_temp.patch(
    pg_temp.plus(t.definition,pg_temp.recheck('second','record_reply','{"locked":true}')),'collect','{"after":["bill","record_reply","second"]}') else t.definition end
  from private.workflow_templates_before() t $$;
select is(pg_temp.codes(pg_temp.builtin()),'','a locked recheck is fine as it is');
select is(pg_temp.codes(jsonb_set(pg_temp.builtin(),'{steps,9}',(pg_temp.builtin()#>'{steps,9}')-'recheck_of')),'locked_changed:second','but cannot stop being one');
drop function private.workflow_templates();
alter function private.workflow_templates_before() rename to workflow_templates;

-- ── Handover: who finished the step before, when, and why it came back ──────
select pg_temp.call(3,pg_temp.save_sql(pg_temp.rechecked())) is not null,pg_temp.start('AN-8');
create function pg_temp.handover(n integer,ref text,step text) returns jsonb language sql as $$
  select w->'handover' from pg_temp.mine(n,ref) w where w->>'step_key'=step $$;
create function pg_temp.before(n integer,ref text,step text) returns text language sql as $$
  select string_agg(concat_ws('/',f->>'step_en',coalesce(f->>'name','nobody')),', ' order by n) from jsonb_array_elements(pg_temp.handover(n,ref,step)->'from') with ordinality x(f,n) $$;
select is(pg_temp.handover(11,'AN-8','medicine'),'{"from":[],"back":null,"given":null,"reversed":null,"answers":[]}'::jsonb,'the first step has nobody before it');
select pg_temp.done(11,'AN-8','medicine');
select is(pg_temp.handover(13,'AN-8','teach'),jsonb_build_object('back',null,'given',null,'reversed',null,'answers','[]'::jsonb,'from',jsonb_build_array(jsonb_build_object('step_th','เตรียมยากลับบ้าน','step_en','Prepare take-home medicine','name','Synthetic Person 11','at',now()))),
  'the nurse sees who prepared the medicine, and when');
select pg_temp.done(12,'AN-8','bill'),pg_temp.done(10,'AN-8','summary');
select is(pg_temp.before(14,'AN-8','check_pack'),'Sign the summary/Synthetic Person 10, Close the bill/Synthetic Person 12','everyone who finished a step right before it, in the workflow''s order');
select is((pg_temp.act(14,'take_work','AN-8','check_pack')->'handover')=pg_temp.handover(14,'AN-8','check_pack'),true,'taking the work keeps it');
select pg_temp.act(14,'finish_work','AN-8','check_pack','done'),pg_temp.done(15,'AN-8','again','send_back','wrong_amount');
select is(pg_temp.handover(14,'AN-8','check_pack')->'back',jsonb_build_object('step_th','ตรวจซ้ำ','step_en','Recheck','name','Synthetic Person 15','at',now(),
  'outcome_th','ส่งกลับแก้ไข','outcome_en','Send back','reason','wrong_amount'),'work that came back says from where, by whom, when and why');
select is((select w->'recheck' from pg_temp.mine(14,'AN-8') w),'false'::jsonb,'the pack itself is no recheck');
select pg_temp.done(14,'AN-8','check_pack');
select is((select w->'recheck'||(w#>'{handover,back}') from pg_temp.mine(15,'AN-8') w)||jsonb_build_array(pg_temp.before(15,'AN-8','again')),'[true,null,"Check the claim pack/Synthetic Person 14"]'::jsonb,'the second recheck sees who finished the pack');
select pg_temp.done(15,'AN-8','again','correct'),pg_temp.done(14,'AN-8','send'),pg_temp.done(14,'AN-8','record_reply','more_info');
select is((select b->>'step_en'||', '||(b->>'outcome_en')||', '||coalesce(b->>'reason','no reason') from (select pg_temp.handover(15,'AN-8','check_pack')->'back' as b) x),'Record the insurer reply, More information needed, no reason','so does any other result that sends work back');
-- Through what was skipped or only told; and a step finished by the system names nobody.
select pg_temp.start('AN-9',false),pg_temp.done(11,'AN-9','medicine'),private.work_complete(pg_temp.item('AN-9','bill'),'done',null,now());
select is(pg_temp.before(18,'AN-9','collect'),'Close the bill/nobody','the skipped insurance steps are looked through');
-- Names only to people who can open that case, and nowhere else.
select is((select count(*) from unnest(array[1,2,3,7,9,10,11,12,13,17,18,20]) n cross join lateral pg_temp.mine(n,'AN-8') w where w::text like '%Synthetic Person 14%'),0::bigint,'nobody outside the team sees a name');
select is(pg_temp.act(14,'take_work','AN-8','check_pack') ? 'handover',true,'the holder does');
select is(pg_temp.act(14,'report_work_problem','AN-8','check_pack','other') ? 'handover',false,'but not once the work has left them');
select is_empty($$select 1 from public.notifications where org_id=pg_temp.org() and event in ('work_queued','work_late') and (message||link) ~ 'Person|AN-|wrong|[0-9]'$$,'no alert holds a name, number or reason');
select is_empty($$select 1 from public.audit_log where org_id=pg_temp.org() and entity in ('work_item','workflow_case','workflow') and (summary||meta::text) ~ 'Person|AN-'$$,'nor does the activity log');
update public.work_items set due_at=now()-interval '1 minute' where org_id=pg_temp.org() and status in ('queued','taken');
select is(pg_temp.call(1,format('public.workflow_live(%L,%L)',pg_temp.org(),'discharge'))::text ~ 'Person|AN-|handover|case_id',false,'nor the live view');
select is(jsonb_array_length(pg_temp.call(1,format('public.workflow_live(%L,%L)',pg_temp.org(),'discharge'))->'stuck')>0,true,'which does list late work');
select is((pg_temp.call(1,format('public.workflow_today(%L)',pg_temp.org()))::text||pg_temp.call(1,format('public.workflow_metrics(%L,%L,%L,%L)',pg_temp.org(),'discharge',current_date-1,current_date+1))::text) ~ 'Person|AN-|handover',false,'nor Today or the measures');

-- ── The IT and AI team ──────────────────────────────────────────────────────
select is((select string_agg(permission_key,' ' order by permission_key) from public.role_permissions where role_key='technology_ops'),'workflows:access workflows:create workflows:edit','the role holds these grants and no others');
create function pg_temp.calls(v uuid) returns table(fn text,q text) language sql as $$
  values ('setup',format('public.workflow_setup(%L)',pg_temp.org())),('draft',format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge')),('test',pg_temp.q('test_workflow',v)),
    ('publish',pg_temp.q('publish_workflow',v)),('pause',format('public.pause_workflow(%L,%L,true)',pg_temp.org(),'discharge')),('resume',format('public.pause_workflow(%L,%L,false)',pg_temp.org(),'discharge')),
    ('live',format('public.workflow_live(%L,%L)',pg_temp.org(),'discharge')),('metrics',format('public.workflow_metrics(%L,%L,%L,%L)',pg_temp.org(),'discharge',current_date-1,current_date+1)),
    ('my_work',format('public.my_work(%L,true)',pg_temp.org())),('start_options',format('public.start_options(%L)',pg_temp.org())),('today',format('public.workflow_today(%L)',pg_temp.org())),
    ('start_case',format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge','AN-8','BKK','{"insured":true}','it')) $$;
select is((select string_agg(fn||' '||pg_temp.refusal(8,q),', ' order by fn) from pg_temp.calls(pg_temp.draft_id())),
  'draft ok, live ok, metrics ok, my_work 42501 work_forbidden, pause ok, publish 42501 work_forbidden, resume ok, setup ok, start_case 42501 work_forbidden, start_options 42501 work_forbidden, test ok, today 42501 work_forbidden',
  'IT sets up, tests, pauses and resumes; it neither publishes nor opens case work');
select is(pg_temp.call(7,format('public.my_work(%L,true)',pg_temp.org()))||(pg_temp.call(7,format('public.start_options(%L)',pg_temp.org()))->'workflows'),'[]'::jsonb,'with the ordinary staff role too there is no case to see or start');
select is(pg_temp.act_refusal(7,fn,'AN-8','teach',variadic extra),'P0002 work_not_found','nor one to act on: '||fn) from (values ('take_work','{}'::text[]),('finish_work','{done}'),('report_work_problem','{other}'),('return_work','{}')) x(fn,extra);
select is((select string_agg(fn,' ') from pg_temp.calls(pg_temp.draft_id()) where fn in ('setup','draft','test','live','metrics','pause','resume') and (pg_temp.call(8,q)-'updated_by')::text ~ 'AN-|EXP-|Person|reference|case_id|handover'),null,'nothing IT can open holds a case number or a name, but for the colleague who saved the draft last');

-- Publishing: workflows:approve, and never anyone who edited.
create function pg_temp.edit(n integer,m integer) returns text language sql as $$ select pg_temp.refusal(n,pg_temp.save_sql(pg_temp.patch(pg_temp.rechecked(),'teach',jsonb_build_object('minutes',m)))) $$;
create function pg_temp.try(n integer,fn text,v uuid default pg_temp.draft_id()) returns text language sql as $$ select pg_temp.refusal(n,pg_temp.q(fn,v)) $$;
select is(pg_temp.edit(9,31)||', '||pg_temp.try(2,'test_workflow'),'ok, ok','someone in IT and admin edits, another admin tests');
select is(pg_temp.try(9,'publish_workflow'),'22023 own_change','a person in IT who is also an admin cannot publish their own edit, whoever tested it');
select is(pg_temp.edit(7,32)||', '||pg_temp.try(2,'test_workflow'),'ok, ok','IT edits again, and it is tested again');
create temp table tested as select pg_temp.draft_id() as id;
select is(pg_temp.edit(9,33),'ok','editing again after someone else''s test');
select is(pg_temp.try(2,'publish_workflow',(select id from tested)),'55000 draft_changed','what was tested is gone');
select is(pg_temp.try(2,'publish_workflow'),'22023 workflow_untested','and the new draft is untested');
select is(pg_temp.try(9,'test_workflow')||', '||pg_temp.try(9,'publish_workflow'),'ok, 22023 own_change','testing it oneself does not make it publishable');
select is(pg_temp.edit(8,34)||', '||pg_temp.try(2,'test_workflow')||', '||pg_temp.try(9,'publish_workflow'),'ok, ok, 22023 own_change','nor does a later edit by someone else');
-- Changing roles afterwards changes nothing: the draft remembers the person.
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(9) and role_key='technology_ops';
select is(pg_temp.try(9,'publish_workflow'),'22023 own_change','nor does leaving the IT team');
select is(pg_temp.refusal(7,format('public.save_custom_role(%L,null,%L,%L,%L)',pg_temp.org(),'Approver','ผู้อนุมัติ','{workflows:access,workflows:approve}')),'P0001 Only an owner or admin can manage custom roles','IT cannot make itself an approving role');
select is(pg_temp.try(3,'publish_workflow'),'22023 own_change','the admin who saved an earlier copy of this draft is an editor too');
select is(pg_temp.try(2,'publish_workflow'),'ok','someone who never edited it publishes it');

select * from finish();
rollback;
