-- Administrator-only, disposable fully migrated database. Never run against live data. Fake accounts only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.w(n integer) returns uuid language sql immutable as $$
  select ('30670000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.act_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.w(n))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.w(1),'work-owner@example.invalid',now()),
  (pg_temp.w(2),'work-member@example.invalid',now()),
  (pg_temp.w(3),'work-second-member@example.invalid',now()),
  (pg_temp.w(4),'work-outsider@example.invalid',now()),
  (pg_temp.w(5),'work-accountant@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.w(10),'obserp work fixture','work-inbox-fixture'),
  (pg_temp.w(20),'obserp other work fixture','work-inbox-other-fixture');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.w(10),pg_temp.w(1),'owner'),
  (pg_temp.w(10),pg_temp.w(2),'member'),
  (pg_temp.w(10),pg_temp.w(3),'member'),
  (pg_temp.w(10),pg_temp.w(5),'accountant'),
  (pg_temp.w(20),pg_temp.w(4),'owner');

select ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.work_proposals'::regclass),'the table enables and forces RLS');
select is((select count(*) from public.privacy_classification where table_name='work_proposals'),11::bigint,'every column is registered in privacy_classification');
select ok(not has_table_privilege('anon','public.work_proposals','SELECT'),'anonymous cannot read proposals');
select ok(not has_table_privilege('authenticated','public.work_proposals','UPDATE'),'no member can update a proposal directly');
select ok(not has_table_privilege('authenticated','public.work_proposals','DELETE'),'no member can delete a proposal');
select ok(not has_function_privilege('anon','public.decide_work_proposal(uuid,uuid,boolean,text)','EXECUTE'),'anonymous cannot decide');
select is((select count(*) from public.role_permissions where permission_key='work:access'),18::bigint,'the ten original built-in roles and the eight roles that receive workflow items hold the work module');

-- A member files proposals only as themselves and only as pending.
select pg_temp.act_as(2);
set local role authenticated;
select lives_ok($$insert into public.work_proposals(id,org_id,proposed_by,source,title,body) values (pg_temp.w(100),pg_temp.w(10),pg_temp.w(2),'agent','Merge duplicate clients','Merge the two Acme Demo rows.')$$,'a member files agent output for review');
select throws_ok($$insert into public.work_proposals(org_id,proposed_by,source,title,body,status,decision_reason,decided_by,decided_at) values (pg_temp.w(10),pg_temp.w(2),'agent','Self approved','x','approved','ok',pg_temp.w(2),now())$$,'42501',null,'a member cannot file an already approved proposal');
select throws_ok($$insert into public.work_proposals(org_id,proposed_by,source,title,body) values (pg_temp.w(10),pg_temp.w(3),'member','Not mine','x')$$,'42501',null,'a member cannot file in another member''s name');
select throws_ok($$insert into public.work_proposals(org_id,proposed_by,source,title,body) values (pg_temp.w(20),pg_temp.w(2),'member','Elsewhere','x')$$,'42501',null,'a member cannot file into another workspace');
select throws_ok($$insert into public.work_proposals(org_id,proposed_by,source,title,body) values (pg_temp.w(10),pg_temp.w(2),'robot','Bad source','x')$$,'23514',null,'the source is agent or member');
select throws_ok($$update public.work_proposals set status='approved',decision_reason='ok',decided_by=pg_temp.w(2),decided_at=now() where id=pg_temp.w(100)$$,'42501',null,'a member cannot approve by updating the row');
select throws_ok($$delete from public.work_proposals where id=pg_temp.w(100)$$,'42501',null,'a member cannot withdraw a proposal by deleting it');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(100),true,'I approve my own')$$,'42501',null,'a member cannot decide');

select pg_temp.act_as(3);
select lives_ok($$insert into public.work_proposals(id,org_id,proposed_by,source,title,body) values (pg_temp.w(101),pg_temp.w(10),pg_temp.w(3),'member','Change the leave form','Add a half-day option.')$$,'a second member files their own proposal');
select is((select count(*) from public.work_proposals),1::bigint,'a member reads only their own proposals');

select pg_temp.act_as(5);
select is((select count(*) from public.work_proposals),0::bigint,'an accountant is not a reviewer and reads no one else''s proposals');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(100),false,'No')$$,'42501',null,'an accountant cannot decide');

select pg_temp.act_as(4);
select lives_ok($$insert into public.work_proposals(id,org_id,proposed_by,source,title,body) values (pg_temp.w(200),pg_temp.w(20),pg_temp.w(4),'agent','Other workspace','x')$$,'another workspace has its own queue');
select is((select count(*) from public.work_proposals),1::bigint,'another workspace reads none of this workspace''s proposals');

-- The owner reviews the whole queue and every decision needs a reason.
select pg_temp.act_as(1);
select is((select count(*) from public.work_proposals),2::bigint,'an owner reads every proposal in the workspace and none outside it');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(100),true,null)$$,'22023',null,'approving needs a reason');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(100),false,'   ')$$,'22023',null,'a blank reason is not a reason');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(100),null,'Unclear')$$,'22023',null,'a decision is approve or reject');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(999),true,'Missing')$$,'P0002',null,'an unknown proposal is not found');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(200),true,'Wrong workspace')$$,'P0002',null,'a proposal is decided only inside its own workspace');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(20),pg_temp.w(200),true,'Not my workspace')$$,'42501',null,'an owner cannot review another workspace');
select lives_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(100),true,'  Checked both rows  ')$$,'the owner approves with a reason');
select is((select row(status,decision_reason,decided_by,decided_at is not null)::text from public.work_proposals where id=pg_temp.w(100)),
  row('approved','Checked both rows',pg_temp.w(1),true)::text,'the decision records the outcome, the trimmed reason, the reviewer and the time');
select throws_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(100),false,'Changed my mind')$$,'22023',null,'a proposal is decided once');
select lives_ok($$select public.decide_work_proposal(pg_temp.w(10),pg_temp.w(101),false,'Not this quarter')$$,'the owner rejects with a reason');
select is((select array_agg(action order by action) from public.audit_log where org_id=pg_temp.w(10) and entity='work_proposal'),
  array['proposal_approved','proposal_rejected'],'every decision is in the audit log');
select is((select count(*) from public.audit_log where org_id=pg_temp.w(10) and entity='work_proposal' and actor_id=pg_temp.w(1) and entity_id in (pg_temp.w(100),pg_temp.w(101))),
  2::bigint,'the audit rows name the reviewer and the proposal');

-- The proposer sees the outcome and the reason in their inbox.
select pg_temp.act_as(3);
select is((select status||': '||decision_reason from public.work_proposals where id=pg_temp.w(101)),'rejected: Not this quarter','the proposer reads the decision and its reason');

select * from finish();
rollback;
