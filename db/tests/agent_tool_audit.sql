begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
-- Fake data only.
create function pg_temp.tool_id(n integer) returns uuid language sql immutable as $$
  select ('a3380000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.sign_in(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.tool_id(n))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.tool_id(1),'tool-owner@example.invalid',now()),
  (pg_temp.tool_id(2),'tool-admin@example.invalid',now()),
  (pg_temp.tool_id(3),'tool-accountant@example.invalid',now()),
  (pg_temp.tool_id(4),'tool-member@example.invalid',now()),
  (pg_temp.tool_id(5),'tool-outsider@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.tool_id(10),'Tool audit workspace','tool-audit-a'),
  (pg_temp.tool_id(20),'Other tool audit workspace','tool-audit-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.tool_id(10),pg_temp.tool_id(1),'owner'),
  (pg_temp.tool_id(10),pg_temp.tool_id(2),'admin'),
  (pg_temp.tool_id(10),pg_temp.tool_id(3),'accountant'),
  (pg_temp.tool_id(10),pg_temp.tool_id(4),'member'),
  (pg_temp.tool_id(20),pg_temp.tool_id(5),'owner');

-- Only the app server (service role) writes a tool-call row.
set local role service_role;
select lives_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary,meta) values(pg_temp.tool_id(10),pg_temp.tool_id(4),'agent_tool','tool_completed','AI Agent tool call: list_clients completed','{"tool":"list_clients"}')$$,'the app server appends a tool-call row for a member''s call');
reset role;

select pg_temp.sign_in(4);
set local role authenticated;
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary,meta) values(pg_temp.tool_id(10),pg_temp.tool_id(4),'agent_tool','tool_completed','Made-up call','{"tool":"list_clients"}')$$,'42501',null,'a member cannot append a tool-call row, even for themselves');
select lives_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.tool_id(10),pg_temp.tool_id(4),'deal','updated','Updated a fake deal')$$,'a member appends an ordinary audit row');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.tool_id(10),pg_temp.tool_id(1),'agent_tool','tool_completed','Forged actor')$$,'42501',null,'the acting user of a tool-call row cannot be forged');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.tool_id(20),pg_temp.tool_id(4),'agent_tool','tool_completed','Foreign workspace')$$,'42501',null,'a tool-call row cannot be written into another workspace');
select is((select count(*) from public.audit_log where entity='agent_tool'),0::bigint,'a member cannot read tool-call rows');

reset role;
select pg_temp.sign_in(3);
set local role authenticated;
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='agent_tool'),0::bigint,'an accountant cannot read tool-call rows');
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='deal'),1::bigint,'an accountant still reads the rest of the audit log');

reset role;
select pg_temp.sign_in(5);
set local role authenticated;
select is((select count(*) from public.audit_log where entity='agent_tool'),0::bigint,'an owner of another workspace cannot read tool-call rows');

reset role;
select pg_temp.sign_in(2);
set local role authenticated;
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='agent_tool'),1::bigint,'an admin reads tool-call rows');

reset role;
select pg_temp.sign_in(1);
set local role authenticated;
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='agent_tool'),1::bigint,'an owner reads tool-call rows');
-- Append-only: an owner can see the row and still cannot change or remove it.
do $$ begin
  begin update public.audit_log set summary='Rewritten' where entity='agent_tool'; exception when insufficient_privilege then null; end;
  begin delete from public.audit_log where entity='agent_tool'; exception when insufficient_privilege then null; end;
end $$;
select is((select summary from public.audit_log where org_id=pg_temp.tool_id(10) and entity='agent_tool'),'AI Agent tool call: list_clients completed','an owner cannot rewrite a tool-call row');
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='agent_tool'),1::bigint,'an owner cannot delete a tool-call row');


-- Retention: off by default, at least 90 days, counted by a dry run, removed by a run.
select is(public.run_personal_data_retention(pg_temp.tool_id(10),false)->'agent_tool_calls','0'::jsonb,'tool-call rows are kept when no period is set');
select throws_ok($$select public.set_personal_data_retention(pg_temp.tool_id(10),'agent_tool_calls',89)$$,'22023',null,'a tool-call period under 90 days is rejected');
select lives_ok($$select public.set_personal_data_retention(pg_temp.tool_id(10),'agent_tool_calls',90)$$,'an owner sets the tool-call period');
reset role;
insert into public.audit_log(org_id,actor_id,entity,action,summary,created_at) values
  (pg_temp.tool_id(10),pg_temp.tool_id(4),'agent_tool','tool_completed','AI Agent tool call: list_deals completed',now()-interval '91 days'),
  (pg_temp.tool_id(20),pg_temp.tool_id(5),'agent_tool','tool_completed','AI Agent tool call: list_deals completed',now()-interval '91 days'),
  (pg_temp.tool_id(10),pg_temp.tool_id(4),'deal','updated','Updated an old fake deal',now()-interval '91 days');
select pg_temp.sign_in(1);
set local role authenticated;
select is(public.run_personal_data_retention(pg_temp.tool_id(10),true)->'agent_tool_calls','1'::jsonb,'the dry run counts the expired tool-call row');
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='agent_tool'),2::bigint,'the dry run removes nothing');
select is(public.run_personal_data_retention(pg_temp.tool_id(10),false)->'agent_tool_calls','1'::jsonb,'the run removes the expired tool-call row');
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='agent_tool'),1::bigint,'the tool-call row inside the period is kept');
reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(10) and entity='deal'),2::bigint,'other audit rows are never removed by retention');
select is((select count(*) from public.audit_log where org_id=pg_temp.tool_id(20) and entity='agent_tool'),1::bigint,'another workspace keeps its tool-call rows');
select is((select meta from public.audit_log where org_id=pg_temp.tool_id(10) and entity='privacy_personal_data' and action='agent_tool_calls_purged'),'{"agent_tool_calls":1}'::jsonb,'the purge is recorded with a count only');

reset role;
select * from finish();
rollback;
