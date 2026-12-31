-- #256 third slice: confirmed assistant memories and AI agent approval records.
-- Synthetic people and synthetic text only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.ar(n integer) returns uuid language sql immutable as $$
  select ('a2562000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.ar_as(n integer) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.ar(n),'role','authenticated','aal','aal1')::text,true);
end $$;
create function pg_temp.old() returns timestamptz language sql stable as $$ select now()-interval '400 days' $$;

-- 1 owner and 2 member of workspace 10; 7 owner of workspace 11.
insert into auth.users(id) select pg_temp.ar(n) from unnest(array[1,2,7]) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.ar(10),'Synthetic assistant retention workspace','synthetic-retention-256c'),
  (pg_temp.ar(11),'Synthetic separate workspace','synthetic-retention-256c-other');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ar(10),pg_temp.ar(1),'owner'),(pg_temp.ar(10),pg_temp.ar(2),'member'),(pg_temp.ar(11),pg_temp.ar(7),'owner');
insert into public.agent_conversations(id,org_id,user_id,title,messages,updated_at) values
  (pg_temp.ar(20),pg_temp.ar(10),pg_temp.ar(2),'Synthetic thread','[]',now()),
  (pg_temp.ar(21),pg_temp.ar(11),pg_temp.ar(7),'Synthetic other thread','[]',now());

-- Memories: 30 due (with its confirmed proposal), 31 edited recently, 32 due but held, 33 another workspace.
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content,confirmed_at) values
  (pg_temp.ar(30),pg_temp.ar(10),pg_temp.ar(2),pg_temp.ar(20),'Synthetic preference of Example Staff 02',pg_temp.old());
insert into public.agent_memories(id,org_id,user_id,content,source_conversation_id,created_at,updated_at)
select pg_temp.ar(n),pg_temp.ar(case when n=33 then 11 else 10 end),pg_temp.ar(case when n=33 then 7 else 2 end),
  'Synthetic preference of Example Staff 02',pg_temp.ar(case when n=33 then 21 else 20 end),pg_temp.old(),
  case when n=31 then now() else pg_temp.old() end
from unnest(array[30,31,32,33]) n;

-- Approvals: 40 rejected and 41 approved long ago (due), 42 decided recently, 43 still pending,
-- 44 approved OCR accounting draft, 45 due but held, 46 rejected OCR draft (due), 47 another workspace.
select pg_temp.ar_as(1);
insert into public.agent_approvals(id,org_id,user_id,conversation_id,kind,tool_name,title,payload,budget_month,autonomy_snapshot,status,decided_at,created_at)
select pg_temp.ar(n),pg_temp.ar(case when n=47 then 11 else 10 end),pg_temp.ar(case when n=47 then 7 when n in (44,46) then 1 else 2 end),
  case when n=47 then null else pg_temp.ar(20) end,'draft',case when n in (44,46) then 'propose_ocr_draft' else 'propose_agent_output' end,
  'Synthetic proposal for Example Staff 02','{"note":"Synthetic"}',date_trunc('month',pg_temp.old())::date,'draft',
  case when n in (41,42) then 'approved' when n in (43,44) then 'pending' else 'rejected' end,
  case when n=42 then now()-interval '10 days' when n in (43,44) then null else pg_temp.old() end,pg_temp.old()
from unnest(array[40,41,42,43,44,45,46,47]) n;
update public.agent_approvals set status='approved',decided_at=pg_temp.old(),decided_by_id=pg_temp.ar(1),
  payload=payload||'{"confirmedRecord":{"kind":"bill","recordId":"a2562000-0000-4000-8000-000000000090"}}'
  where id=pg_temp.ar(44);

select is((select count(*) from pg_attribute a left join public.privacy_classification c on c.table_name=a.attrelid::regclass::text and c.column_name=a.attname
  where a.attrelid in ('public.agent_memories'::regclass,'public.agent_approvals'::regclass) and a.attnum>0 and not a.attisdropped and c.table_name is null),
  0::bigint,'memory and approval columns are classified');
select ok(exists(select 1 from pg_trigger where tgrelid='public.agent_memories'::regclass and tgname='guard_retention_source')
  and exists(select 1 from pg_trigger where tgrelid='public.agent_approvals'::regclass and tgname='guard_retention_source'),'memory and approval holds are guarded');
-- obserp stores no profile pictures: former-member erasure clears the free-text link and has no
-- picture bytes to remove. If a picture bucket is ever added, retention must erase it first.
select is((select count(*) from storage.buckets where id ~* '(avatar|profile|picture|photo)'),0::bigint,'no storage bucket holds profile pictures');

-- Holds and settings: owners and admins only; approvals keep the 90-day floor.
select pg_temp.ar_as(2);
set local role authenticated;
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.ar(10),'assistant_memories',pg_temp.ar(31),true)$$,'42501',null,'members cannot hold memories');
select throws_ok($$select public.set_personal_data_retention(pg_temp.ar(10),'assistant_approvals',90)$$,'42501',null,'members cannot set approval periods');
select throws_ok($$update public.agent_memories set retention_hold=true where id=pg_temp.ar(31)$$,'42501',null,'authors cannot bypass the hold command');
reset role;
select pg_temp.ar_as(1);
set local role authenticated;
select throws_ok($$select public.set_personal_data_retention(pg_temp.ar(10),'assistant_approvals',89)$$,'22023',null,'approval records keep a 90-day floor');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.ar(11),'assistant_memories',pg_temp.ar(33),true)$$,'42501',null,'memory holds cannot cross workspaces');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.ar(10),'assistant_approvals',pg_temp.ar(47),true)$$,'P0002',null,'an approval of another workspace is unavailable');
select set_config('test.ar_default',public.run_personal_data_retention(pg_temp.ar(10),false)::text,true);
select is(current_setting('test.ar_default')::jsonb->>'assistant_memories','0','memories default off');
select is(current_setting('test.ar_default')::jsonb->>'assistant_approvals','0','approvals default off');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.ar(10),'assistant_memories',pg_temp.ar(32),true)$$,'owner holds a memory');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.ar(10),'assistant_approvals',pg_temp.ar(45),true)$$,'owner holds an approval');
select public.set_personal_data_retention(pg_temp.ar(10),'assistant_memories',30);
select public.set_personal_data_retention(pg_temp.ar(10),'assistant_approvals',90);
reset role;
select throws_ok($$delete from public.agent_memories where id=pg_temp.ar(32)$$,'55000',null,'a held memory cannot be deleted directly or by a DSR erasure');
select throws_ok($$delete from public.agent_approvals where id=pg_temp.ar(45)$$,'55000',null,'a held approval cannot be deleted directly');

-- Dry run: counts only.
create temp table ar_before as select
  (select count(*) from public.audit_log where org_id=pg_temp.ar(10)) audit,
  (select count(*) from public.agent_memories) memories, (select count(*) from public.agent_memory_proposals) proposals,
  (select count(*) from public.agent_approvals) approvals;
set local role authenticated;
select set_config('test.ar_preview',public.run_personal_data_retention(pg_temp.ar(10),true)::text,true);
reset role;
select is(current_setting('test.ar_preview')::jsonb->>'assistant_memories','1','preview counts the due unheld memory');
select is(current_setting('test.ar_preview')::jsonb->>'assistant_approvals','3','preview counts decided, old approvals except the approved OCR draft');
select is(current_setting('test.ar_preview')::jsonb->>'held_records','2','preview reports the held memory and approval');
select is(current_setting('test.ar_preview')::jsonb->>'assistant_threads','0','categories without a period stay untouched');
select ok((select audit=(select count(*) from public.audit_log where org_id=pg_temp.ar(10))
  and memories=(select count(*) from public.agent_memories) and proposals=(select count(*) from public.agent_memory_proposals)
  and approvals=(select count(*) from public.agent_approvals) from ar_before),'preview changes nothing and writes no audit');

-- Real run.
set local role authenticated;
select set_config('test.ar_run',public.run_personal_data_retention(pg_temp.ar(10),false)::text,true);
reset role;
select is(current_setting('test.ar_run')::jsonb-'kept_accounting_attachments'-'pending_attachments'-'dryRun',
  current_setting('test.ar_preview')::jsonb-'kept_accounting_attachments'-'pending_attachments'-'dryRun','the run processes what the preview reported');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.ar(10) and action='non_crm_retention_run'
  and meta->>'assistant_memories'='1' and meta->>'assistant_approvals'='3'),'the run is audited with counts');
select is((select array_agg(id order by id) from public.agent_memories),array[pg_temp.ar(31),pg_temp.ar(32),pg_temp.ar(33)],'only the due memory is deleted');
select is((select count(*) from public.agent_memory_proposals where id=pg_temp.ar(30)),0::bigint,'its confirmed proposal goes with it');
select is((select count(*) from public.agent_conversations where id=pg_temp.ar(20)),1::bigint,'the source thread stays');
select is((select array_agg(id order by id) from public.agent_approvals),
  array[pg_temp.ar(42),pg_temp.ar(43),pg_temp.ar(44),pg_temp.ar(45),pg_temp.ar(47)],'recent, pending, approved OCR, held and other-workspace approvals remain');

set local role authenticated;
select set_config('test.ar_again',public.run_personal_data_retention(pg_temp.ar(10),false)::text,true);
reset role;
select is((current_setting('test.ar_again')::jsonb->>'assistant_memories')||'/'||(current_setting('test.ar_again')::jsonb->>'assistant_approvals'),'0/0','a second run finds nothing new');

-- Scheduled path: releasing a hold makes the held memory due again.
select pg_temp.ar_as(1);
set local role authenticated;
select public.set_non_crm_retention_hold(pg_temp.ar(10),'assistant_memories',pg_temp.ar(32),false);
reset role;
insert into public.agent_memories(id,org_id,user_id,content,created_at,updated_at)
  values(pg_temp.ar(34),pg_temp.ar(10),pg_temp.ar(2),'Synthetic scheduled preference',pg_temp.old(),pg_temp.old());
select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select is(public.purge_personal_data(200,true)->>'assistant_memories','2','the scheduled preview counts the released and the new memory');
select is(public.purge_personal_data(200,false)->>'assistant_memories','2','the scheduler deletes them');
reset role;
select is((select array_agg(id order by id) from public.agent_memories),array[pg_temp.ar(31),pg_temp.ar(33)],'the fresh and other-workspace memories remain');
select ok(not exists(select 1 from public.audit_log where org_id=pg_temp.ar(10) and entity='privacy_personal_data'
  and (meta::text like '%Example Staff%' or meta::text like '%Synthetic%')),'retention audit holds counts only');

select * from finish();
rollback;
