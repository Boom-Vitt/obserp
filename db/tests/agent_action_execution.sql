-- Synthetic-only transaction and permission tests for supported agent actions.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.agent_id(n integer) returns uuid language sql immutable as $$
  select ('f3650001-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.agent_actor(n integer) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims', jsonb_build_object('role','authenticated','sub',pg_temp.agent_id(n),'aal','aal1')::text, true);
  perform set_config('request.jwt.claim.sub', pg_temp.agent_id(n)::text, true);
end;
$$;
grant execute on function pg_temp.agent_id(integer), pg_temp.agent_actor(integer) to authenticated;
insert into auth.users(id) values (pg_temp.agent_id(1)), (pg_temp.agent_id(2));
insert into public.organizations(id,name,slug) values
  (pg_temp.agent_id(10),'Synthetic Agent Workspace','synthetic-agent-execution'),
  (pg_temp.agent_id(20),'Synthetic Other Workspace','synthetic-agent-execution-other');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.agent_id(10),pg_temp.agent_id(1),'owner'),
  (pg_temp.agent_id(10),pg_temp.agent_id(2),'member');
insert into public.projects(id,org_id,name) values
  (pg_temp.agent_id(11),pg_temp.agent_id(10),'Synthetic Project'),
  (pg_temp.agent_id(21),pg_temp.agent_id(20),'Synthetic Other Project');
select pg_temp.agent_actor(1);
set local role authenticated;
-- Project task writes belong to the project manager job role, not the base member role (item 184).
select public.set_member_roles(pg_temp.agent_id(10),pg_temp.agent_id(2),array['member','project_manager']);
select public.upsert_agent_profile(pg_temp.agent_id(10),pg_temp.agent_id(2),'write_with_approval',array['propose_agent_output'],'',100);
select pg_temp.agent_actor(2);
select set_config('test.agent_approval', (public.propose_agent_approval(pg_temp.agent_id(10),'action','propose_agent_output','Synthetic follow-up task',jsonb_build_object('action','create_project_task','projectId',pg_temp.agent_id(11)),30)).id::text, true);
select is((select count(*)::int from public.project_tasks),0,'queueing an action does not create a task');
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_approval')::uuid,'approved')$$,'42501',null,'member cannot approve a staff-gated action');
select pg_temp.agent_actor(1);
select is((public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_approval')::uuid,'approved')).status,'approved','human approval executes the supported action');
select is((select count(*)::int from public.project_tasks),1,'exactly one task was created');
select is((select title from public.project_tasks),'Synthetic follow-up task','task title matches the reviewed title');
select is((select project_id from public.project_tasks),pg_temp.agent_id(11),'task is attached to the reviewed workspace project');
select is((select (payload->'confirmedRecord'->>'id')::uuid from public.agent_approvals where id=current_setting('test.agent_approval')::uuid),(select id from public.project_tasks),'approval receipt identifies the created task');
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_approval')::uuid,'approved')$$,'22023',null,'retry cannot execute an action twice');
select is((select count(*)::int from public.project_tasks),1,'replayed approval creates no second task');
select is((select count(*)::int from public.audit_log where action='agent_task_created'),1,'execution is audited once');

select pg_temp.agent_actor(2);
select set_config('test.agent_reject', (public.propose_agent_approval(pg_temp.agent_id(10),'action','propose_agent_output','Synthetic rejected task',jsonb_build_object('action','create_project_task','projectId',pg_temp.agent_id(11)),0)).id::text, true);
select is((public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_reject')::uuid,'rejected')).status,'rejected','proposer can reject without execution');
select is((select count(*)::int from public.project_tasks),1,'rejection creates no task');
select set_config('test.agent_unknown', (public.propose_agent_approval(pg_temp.agent_id(10),'action','propose_agent_output','Synthetic unsupported action','{"summary":"Do not execute arbitrary instructions"}',0)).id::text, true);
select pg_temp.agent_actor(1);
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_unknown')::uuid,'approved')$$,'22023','This action has no supported execution handler','legacy or unknown action cannot be falsely approved');
select is((public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_unknown')::uuid,'rejected')).status,'rejected','unsupported legacy action remains rejectable');

select pg_temp.agent_actor(2);
select throws_ok($$select public.propose_agent_approval(pg_temp.agent_id(10),'action','propose_agent_output','Synthetic forged receipt','{"action":"create_project_task","confirmedRecord":{"id":"forged"}}',0)$$,'22023','Agent proposals cannot supply an execution receipt','caller cannot forge an execution receipt');
select set_config('test.agent_foreign', (public.propose_agent_approval(pg_temp.agent_id(10),'action','propose_agent_output','Synthetic cross-workspace task',jsonb_build_object('action','create_project_task','projectId',pg_temp.agent_id(21)),0)).id::text, true);
select set_config('test.agent_pending', (public.propose_agent_approval(pg_temp.agent_id(10),'action','propose_agent_output','Synthetic guarded task',jsonb_build_object('action','create_project_task','projectId',pg_temp.agent_id(11)),50)).id::text, true);
select pg_temp.agent_actor(1);
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_foreign')::uuid,'approved')$$,'22023','Project not found in this workspace','foreign project references cannot escape the workspace');
select public.upsert_agent_profile(pg_temp.agent_id(10),pg_temp.agent_id(2),'write_with_approval',array['propose_agent_output'],'',40);
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_pending')::uuid,'approved')$$,'22023',null,'budget lowered since proposal blocks execution');
select public.upsert_agent_profile(pg_temp.agent_id(10),pg_temp.agent_id(2),'read_only_auto',array['propose_agent_output'],'',100);
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_pending')::uuid,'approved')$$,'42501','Current agent profile does not permit this action','current autonomy revocation blocks old actions');
select public.upsert_agent_profile(pg_temp.agent_id(10),pg_temp.agent_id(2),'write_with_approval',array[]::text[],'',100);
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_pending')::uuid,'approved')$$,'42501','Current agent profile does not permit this action','current tool revocation blocks old actions');
select public.set_member_roles(pg_temp.agent_id(10),pg_temp.agent_id(2),array['member','project_manager']);
select public.upsert_agent_profile(pg_temp.agent_id(10),pg_temp.agent_id(2),'write_with_approval',array['propose_agent_output'],'',100);
select public.set_member_roles(pg_temp.agent_id(10),pg_temp.agent_id(2),array['sales']);
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_pending')::uuid,'approved')$$,'42501','Proposing member no longer has action permissions','proposer module revocation blocks old actions');
select public.set_member_roles(pg_temp.agent_id(10),pg_temp.agent_id(2),array['member','project_manager']);
select public.upsert_agent_profile(pg_temp.agent_id(10),pg_temp.agent_id(2),'full_auto_within_budget',array['propose_agent_output'],'',100);
select pg_temp.agent_actor(2);
select set_config('test.agent_review', (public.propose_agent_approval(pg_temp.agent_id(10),'action','propose_agent_output','Synthetic self-review task',jsonb_build_object('action','create_project_task','projectId',pg_temp.agent_id(11)),0)).id::text, true);
select pg_temp.agent_actor(1);
select public.set_member_roles(pg_temp.agent_id(10),pg_temp.agent_id(2),array['sales']);
select pg_temp.agent_actor(2);
select throws_ok($$select public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_review')::uuid,'approved')$$,'42501','Assistant and projects access required to execute agent actions','reviewer must currently have projects access');
select pg_temp.agent_actor(1);
select public.set_member_roles(pg_temp.agent_id(10),pg_temp.agent_id(2),array['member','project_manager']);
select is((select count(*)::int from public.project_tasks),1,'all failed decisions rolled back business writes');
select is((select status from public.agent_approvals where id=current_setting('test.agent_pending')::uuid),'pending','failed execution leaves approval pending');
select is((public.decide_agent_approval(pg_temp.agent_id(10),current_setting('test.agent_pending')::uuid,'approved')).status,'approved','restored governance allows the pending action to execute');
select is((select count(*)::int from public.project_tasks),2,'restored approval creates only its single task');
select * from finish();
rollback;
