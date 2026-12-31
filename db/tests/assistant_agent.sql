-- Run only in a disposable database after all migrations.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id,email,email_confirmed_at) values
  ('e2400000-0000-4000-8000-000000000001','agent-owner@example.invalid',now()),
  ('e2400000-0000-4000-8000-000000000002','agent-peer@example.invalid',now());
insert into public.organizations(id,name,slug) values
  ('e2400000-0000-4000-8000-000000000010','Synthetic agent A','synthetic-agent-a'),
  ('e2400000-0000-4000-8000-000000000020','Synthetic agent B','synthetic-agent-b');
insert into public.memberships(org_id,user_id,role) values
  ('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000001','owner'),
  ('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000002','member');

select ok(not has_table_privilege('anon','public.agent_conversations','SELECT'),'anonymous has no agent history grant');
select ok(not has_table_privilege('authenticated','public.agent_memories','INSERT'),'memory insertion requires confirmation RPC');
select ok(not has_function_privilege('service_role','public.confirm_agent_memory(uuid,uuid)','EXECUTE'),'machine role has no memory confirmation grant');
select ok((select relforcerowsecurity from pg_class where oid='public.agent_memories'::regclass),'owner-only memories force RLS');

select set_config('request.jwt.claims','{"role":"authenticated","sub":"e2400000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
insert into public.agent_conversations(id,org_id,user_id,title) values
  ('e2400000-0000-4000-8000-000000000030','e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000001','Synthetic conversation');
insert into public.agent_ocr_results(id,org_id,user_id,result) values
  ('e2400000-0000-4000-8000-000000000040','e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000001','{"text":"Synthetic receipt"}');
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content) values
  ('e2400000-0000-4000-8000-000000000050','e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000001','e2400000-0000-4000-8000-000000000030','Use Thai');
select is((select count(*)::int from public.agent_memories),0,'proposal does not materialize a memory');
select is(public.confirm_agent_memory('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000050'),'e2400000-0000-4000-8000-000000000050'::uuid,'separate confirmation saves own memory');
select is(public.confirm_agent_memory('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000050'),'e2400000-0000-4000-8000-000000000050'::uuid,'confirmation replay is idempotent');
select is((select count(*)::int from public.agent_memories),1,'replay creates no duplicate memory');
with changed as (update public.agent_conversations set revision=1,messages='[{"role":"user","content":"hello"}]' where id='e2400000-0000-4000-8000-000000000030' and revision=0 returning id)
select is((select count(*)::int from changed),1,'first revision update succeeds');
with changed as (update public.agent_conversations set revision=1,messages='[]' where id='e2400000-0000-4000-8000-000000000030' and revision=0 returning id)
select is((select count(*)::int from changed),0,'stale turn cannot overwrite history');
select throws_ok($$insert into public.agent_conversations(org_id,user_id,title) values('e2400000-0000-4000-8000-000000000020','e2400000-0000-4000-8000-000000000001','foreign')$$,'42501',null,'owner cannot write a foreign workspace');

reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"e2400000-0000-4000-8000-000000000002","aal":"aal1"}',true);
set local role authenticated;
select is((select count(*)::int from public.agent_conversations),0,'peer cannot read private conversation');
select is((select count(*)::int from public.agent_ocr_results),0,'peer cannot read private scans');
select is((select count(*)::int from public.agent_memories),0,'peer cannot read private preferences');
select is((select count(*)::int from public.agent_memory_proposals),0,'peer cannot read private proposals');
select throws_ok($$select public.confirm_agent_memory('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000050')$$,'P0002',null,'peer cannot confirm owner proposal');
with deleted as (delete from public.agent_conversations returning id)
select is((select count(*)::int from deleted),0,'peer cannot delete private conversation');
select throws_ok($$insert into public.agent_memory_proposals(org_id,user_id,conversation_id,content) values('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000002','e2400000-0000-4000-8000-000000000030','foreign conversation')$$,'23503',null,'proposal cannot attach to another owner conversation');

reset role;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at,secret) values
  ('e2400000-0000-4000-8000-000000000060','e2400000-0000-4000-8000-000000000001','totp','verified',now(),now(),'SYNTHETICAGENTMFATEST');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"e2400000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
select is((select count(*)::int from public.agent_conversations),0,'enrolled AAL1 cannot read history');
select is((select count(*)::int from public.agent_ocr_results),0,'enrolled AAL1 cannot read scans');
select is((select count(*)::int from public.agent_memories),0,'enrolled AAL1 cannot read memories');
select throws_ok($$select public.confirm_agent_memory('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000050')$$,'42501',null,'confirmation enforces live MFA');

reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"e2400000-0000-4000-8000-000000000001","aal":"aal2"}',true);
set local role authenticated;
select is((select count(*)::int from public.agent_conversations),1,'AAL2 restores owner history');
delete from public.agent_memories where id='e2400000-0000-4000-8000-000000000050';
select is(public.confirm_agent_memory('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000050'),null::uuid,'replay cannot resurrect a deleted memory');
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content) values
  ('e2400000-0000-4000-8000-000000000070','e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000001','e2400000-0000-4000-8000-000000000030','Expired');
reset role;
update public.agent_memory_proposals set expires_at=now()-interval '1 second' where id='e2400000-0000-4000-8000-000000000070';
set local role authenticated;
select throws_ok($$select public.confirm_agent_memory('e2400000-0000-4000-8000-000000000010','e2400000-0000-4000-8000-000000000070')$$,'22023',null,'expired proposal requires a new user confirmation');
delete from public.agent_conversations where id='e2400000-0000-4000-8000-000000000030';
select is((select count(*)::int from public.agent_memory_proposals),0,'deleting conversation cascades proposals');
select is((select count(*)::int from public.agent_conversations),0,'owner can delete history');

select * from finish();
rollback;
