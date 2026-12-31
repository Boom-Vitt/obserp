begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.memory_id(n integer) returns uuid language sql immutable as $$
  select ('a6520000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.memory_id(1)),(pg_temp.memory_id(2));
insert into public.organizations(id,name,slug) values (pg_temp.memory_id(10),'Synthetic memory workspace','synthetic-memory-652');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.memory_id(10),pg_temp.memory_id(1),'owner'),(pg_temp.memory_id(10),pg_temp.memory_id(2),'member');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.memory_id(1))::text,true);
set local role authenticated;
insert into public.agent_definitions(id,org_id,user_id,name,icon) values
  (pg_temp.memory_id(20),pg_temp.memory_id(10),pg_temp.memory_id(1),'Synthetic agent','initial');
insert into public.agent_conversations(id,org_id,user_id,agent_id,title) values
  (pg_temp.memory_id(30),pg_temp.memory_id(10),pg_temp.memory_id(1),pg_temp.memory_id(20),'Synthetic source');
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content) values
  (pg_temp.memory_id(40),pg_temp.memory_id(10),pg_temp.memory_id(1),pg_temp.memory_id(30),'Prefer Thai');
select is(public.confirm_agent_memory(pg_temp.memory_id(10),pg_temp.memory_id(40)),pg_temp.memory_id(40),'human confirmation writes memory');
select is((select agent_id from public.agent_memories where id=pg_temp.memory_id(40)),pg_temp.memory_id(20),'agent is derived from source conversation');
select is((select source_conversation_id from public.agent_memories where id=pg_temp.memory_id(40)),pg_temp.memory_id(30),'source is retained');
select is(public.edit_agent_memory(pg_temp.memory_id(10),pg_temp.memory_id(40),0,'Review weekly','decision',0.8),pg_temp.memory_id(40),'owner edits with current revision');
select is((select kind from public.agent_memories where id=pg_temp.memory_id(40)),'decision','type edit persists');
select is((select confidence from public.agent_memories where id=pg_temp.memory_id(40)),0.8::numeric,'confidence persists');
select throws_ok($$select public.edit_agent_memory(pg_temp.memory_id(10),pg_temp.memory_id(40),0,'Stale','fact',1)$$,'40001',null,'stale edit cannot overwrite');
select throws_ok($$select public.edit_agent_memory(pg_temp.memory_id(10),pg_temp.memory_id(40),1,'password synthetic','fact',1)$$,'22023',null,'edit rejects apparent credentials');
select throws_ok($$insert into public.agent_memory_proposals(org_id,user_id,conversation_id,content) values(pg_temp.memory_id(10),pg_temp.memory_id(1),pg_temp.memory_id(30),'-----BEGIN PRIVATE KEY-----')$$,'22023',null,'proposal rejects apparent credentials');
select ok(not has_table_privilege('authenticated','public.agent_memories','UPDATE'),'direct edits remain forbidden');
select ok(not has_function_privilege('service_role','public.edit_agent_memory(uuid,uuid,integer,text,text,numeric)','EXECUTE'),'machine role cannot edit');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.memory_id(2))::text,true);
set local role authenticated;
select is((select count(*) from public.agent_memories),0::bigint,'peer cannot recall private memory');
select throws_ok($$select public.edit_agent_memory(pg_temp.memory_id(10),pg_temp.memory_id(40),1,'Peer overwrite','fact',1)$$,'40001',null,'peer cannot edit');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.memory_id(1))::text,true);
set local role authenticated;
delete from public.agent_conversations where id=pg_temp.memory_id(30);
select is((select source_conversation_id from public.agent_memories where id=pg_temp.memory_id(40)),null::uuid,'source deletion leaves confirmed memory with no dangling link');
select is((select agent_id from public.agent_memories where id=pg_temp.memory_id(40)),pg_temp.memory_id(20),'source deletion does not broaden memory scope');
delete from public.agent_memories where id=pg_temp.memory_id(40);
select is((select count(*) from public.agent_memories),0::bigint,'owner deletes confirmed memory');
select * from finish();
rollback;
