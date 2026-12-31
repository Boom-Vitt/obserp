begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.summary_id(n integer) returns uuid language sql immutable as $$
  select ('a6520100-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.summary_id(1)),(pg_temp.summary_id(2));
insert into public.organizations(id,name,slug) values (pg_temp.summary_id(10),'Synthetic summary workspace','synthetic-summary-652');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.summary_id(10),pg_temp.summary_id(1),'owner'),(pg_temp.summary_id(10),pg_temp.summary_id(2),'member');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.summary_id(1))::text,true);
set local role authenticated;
insert into public.agent_conversations(id,org_id,user_id,title,messages) values
  (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),'Synthetic thread',
   '[{"role":"user","content":"one"},{"role":"assistant","content":"two"},{"role":"user","content":"three"},{"role":"assistant","content":"four"}]');

insert into public.agent_conversation_summaries(conversation_id,org_id,user_id,through,summary,summarizer)
  values (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),2,'First synthetic summary','extractive');
select is((select summary from public.agent_conversation_summaries),'First synthetic summary','owner stores a rolling summary');
insert into public.agent_conversation_summaries(conversation_id,org_id,user_id,through,summary,summarizer)
  values (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),4,'Newer synthetic summary','local:synthetic');
select is((select count(*) from public.agent_conversation_summaries),1::bigint,'a newer summary replaces the previous one');
select is((select through from public.agent_conversation_summaries),4,'the newest coverage is kept');
select throws_ok($$insert into public.agent_conversation_summaries(conversation_id,org_id,user_id,through,summary,summarizer)
  values (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),5,'Too far','extractive')$$,'22023',null,'a summary cannot cover messages that are not stored');
select ok(not has_table_privilege('authenticated','public.agent_conversation_summaries','UPDATE'),'summaries are insert-only for members');

update public.agent_conversations set messages=messages||'[{"role":"user","content":"five"}]'::jsonb,revision=revision+1 where id=pg_temp.summary_id(30);
select is((select count(*) from public.agent_conversation_summaries),1::bigint,'appending a turn keeps the summary');
update public.agent_conversations set messages=jsonb_set(messages,'{1,content}','"[redacted]"'),revision=revision+1 where id=pg_temp.summary_id(30);
select is((select count(*) from public.agent_conversation_summaries),0::bigint,'changing a covered message drops the summary');

insert into public.agent_conversation_summaries(conversation_id,org_id,user_id,through,summary,summarizer)
  values (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),3,'Third synthetic summary','extractive');
update public.agent_conversations set messages=messages-4,revision=revision+1 where id=pg_temp.summary_id(30);
select is((select count(*) from public.agent_conversation_summaries),1::bigint,'removing an uncovered turn keeps the summary');
update public.agent_conversations set messages=messages-3-2,revision=revision+1 where id=pg_temp.summary_id(30);
select is((select count(*) from public.agent_conversation_summaries),0::bigint,'truncating a covered turn drops the summary');
-- A chat rewind stamps superseded_at on the dropped entries; a summary covering them must go.
insert into public.agent_conversation_summaries(conversation_id,org_id,user_id,through,summary,summarizer)
  values (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),1,'Rewind synthetic summary','extractive');
update public.agent_conversations set revision=revision+1 where id=pg_temp.summary_id(30);
select is((select count(*) from public.agent_conversation_summaries),1::bigint,'a revision-only write keeps the summary');
update public.agent_conversations set messages=jsonb_set(messages,'{1,superseded_at}','"2026-12-10T00:00:00Z"'),revision=revision+1 where id=pg_temp.summary_id(30);
select is((select count(*) from public.agent_conversation_summaries),1::bigint,'stamping an uncovered entry keeps the summary');
update public.agent_conversations set messages=jsonb_set(messages,'{0,superseded_at}','"2026-12-10T00:00:00Z"'),revision=revision+1 where id=pg_temp.summary_id(30);
select is((select count(*) from public.agent_conversation_summaries),0::bigint,'stamping a covered entry drops the summary');
insert into public.agent_conversation_summaries(conversation_id,org_id,user_id,through,summary,summarizer)
  values (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),1,'Peer must not see this','extractive');

reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.summary_id(2))::text,true);
set local role authenticated;
select is((select count(*) from public.agent_conversation_summaries),0::bigint,'peer cannot read another member''s summary');
select throws_ok($$insert into public.agent_conversation_summaries(conversation_id,org_id,user_id,through,summary,summarizer)
  values (pg_temp.summary_id(30),pg_temp.summary_id(10),pg_temp.summary_id(1),1,'Forged','extractive')$$,'42501',null,'peer cannot write another member''s summary');

reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.summary_id(1))::text,true);
set local role authenticated;
delete from public.agent_conversations where id=pg_temp.summary_id(30);
reset role;
select is((select count(*) from public.agent_conversation_summaries),0::bigint,'deleting the conversation deletes its summary');
select ok(exists(select 1 from pg_indexes where indexname='agent_memories_recent_idx'),'keyset index backs paginated recall');
select * from finish();
rollback;
