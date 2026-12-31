-- #256 second slice: former members, ticket and expense files, OCR artefacts, telesale call notes.
-- Synthetic people and blank files only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select set_config('storage.allow_delete_query','true',true);

create function pg_temp.rc(n integer) returns uuid language sql immutable as $$
  select ('a2561000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.rc_as(n integer) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.rc(n),'role','authenticated','aal','aal1')::text,true);
end $$;
create function pg_temp.old() returns timestamptz language sql stable as $$ select now()-interval '4000 days' $$;

-- 1 owner; 2 due former member (only workspace); 3 recently deactivated; 4 due but held;
-- 5 due here but active in workspace 11; 6 active member; 7 owner of workspace 11.
insert into auth.users(id) select pg_temp.rc(n) from generate_series(1,7) n;
insert into public.profiles(id,full_name) select pg_temp.rc(n),'Example Staff 0'||n from generate_series(1,7) n
  on conflict(id) do update set full_name=excluded.full_name;
insert into public.organizations(id,name,slug) values
  (pg_temp.rc(10),'Synthetic retention workspace','synthetic-retention-256b'),
  (pg_temp.rc(11),'Synthetic separate workspace','synthetic-retention-256b-other');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.rc(10),pg_temp.rc(1),'owner'),(pg_temp.rc(10),pg_temp.rc(2),'member'),(pg_temp.rc(10),pg_temp.rc(3),'member'),
  (pg_temp.rc(10),pg_temp.rc(4),'member'),(pg_temp.rc(10),pg_temp.rc(5),'member'),(pg_temp.rc(10),pg_temp.rc(6),'member'),
  (pg_temp.rc(11),pg_temp.rc(7),'owner'),(pg_temp.rc(11),pg_temp.rc(5),'member');
insert into public.mobile_devices(org_id,user_id,name,token_hash)
  select pg_temp.rc(10),pg_temp.rc(n),'Synthetic phone '||n,'synthetic-token-'||n from unnest(array[2,3,4,5,6]) n;
insert into public.mobile_devices(org_id,user_id,name,token_hash) values(pg_temp.rc(11),pg_temp.rc(5),'Synthetic phone other','synthetic-token-other');
select pg_temp.rc_as(1);
insert into public.telesale_devices(org_id,user_id,name,token_hash,expires_at) values
  (pg_temp.rc(10),pg_temp.rc(2),'Synthetic desk phone',repeat('c',64),now()+interval '30 days');
insert into private.mobile_push_devices(org_id,user_id,device_token,language) values(pg_temp.rc(10),pg_temp.rc(2),repeat('ab',32),'th');
update public.memberships set deactivated_at=now()-interval '400 days' where org_id=pg_temp.rc(10) and user_id in(pg_temp.rc(2),pg_temp.rc(4),pg_temp.rc(5));
update public.memberships set deactivated_at=now()-interval '10 days' where org_id=pg_temp.rc(10) and user_id=pg_temp.rc(3);
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) values
  (pg_temp.rc(90),pg_temp.rc(2),'totp','verified',now(),now()),(pg_temp.rc(91),pg_temp.rc(5),'totp','verified',now(),now());
insert into auth.sessions(id,user_id,created_at,updated_at) values(pg_temp.rc(92),pg_temp.rc(2),now(),now()),(pg_temp.rc(93),pg_temp.rc(5),now(),now());
insert into private.account_devices(user_id,device_hash) values(pg_temp.rc(2),repeat('d',64)),(pg_temp.rc(5),repeat('e',64));

insert into public.projects(id,org_id,name) values(pg_temp.rc(20),pg_temp.rc(10),'Synthetic project'),(pg_temp.rc(21),pg_temp.rc(11),'Synthetic other project');
insert into public.tickets(id,org_id,project_id,reporter,title) values
  (pg_temp.rc(22),pg_temp.rc(10),pg_temp.rc(20),pg_temp.rc(1),'Synthetic ticket');
-- The reporter check answers only a caller inside the workspace (20261231099400), so file workspace 11's ticket as its owner.
select pg_temp.rc_as(7);
insert into public.tickets(id,org_id,project_id,reporter,title) values
  (pg_temp.rc(23),pg_temp.rc(11),pg_temp.rc(21),pg_temp.rc(7),'Synthetic other ticket');
select pg_temp.rc_as(1);
-- 50 due, 51 fresh, 52 held, 55 old in a workspace without a period.
insert into public.ticket_attachments(id,org_id,ticket_id,path,filename,size,content_type,uploaded_by,created_at)
select pg_temp.rc(n),pg_temp.rc(o),pg_temp.rc(t),pg_temp.rc(o)::text||'/'||pg_temp.rc(t)::text||'/'||pg_temp.rc(n)::text,
  'synthetic-blank.png',5,'image/png',pg_temp.rc(u),case when n=51 then now() else pg_temp.old() end
from (values(50,10,22,1),(51,10,22,1),(52,10,22,1),(55,11,23,7)) v(n,o,t,u);

insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at,decided_by,decided_at,paid_at) values
  (pg_temp.rc(30),pg_temp.rc(10),'SYN-256-PAID',pg_temp.rc(6),'Synthetic paid claim','paid',pg_temp.old(),pg_temp.rc(1),pg_temp.old(),pg_temp.old()),
  (pg_temp.rc(31),pg_temp.rc(10),'SYN-256-OPEN',pg_temp.rc(6),'Synthetic open claim','submitted',pg_temp.old(),null,null,null);
-- 60 due, 61 open claim, 62 fresh upload, 63 held, 64 OCR evidence; 65 old project file outside the category.
insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by,created_at)
select pg_temp.rc(n),pg_temp.rc(10),t::public.record_type,pg_temp.rc(r),pg_temp.rc(10)::text||'/'||t||'/'||pg_temp.rc(r)::text||'/'||pg_temp.rc(n)::text,
  'synthetic-blank.png',5,'image/png',pg_temp.rc(6),case when n=62 then now() else pg_temp.old() end
from (values(60,'expense_claim',30),(61,'expense_claim',31),(62,'expense_claim',30),(63,'expense_claim',30),(64,'expense_claim',30),(66,'expense_claim',30),(65,'project',20)) v(n,t,r);
insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
values(pg_temp.rc(67),pg_temp.rc(10),'expense_claim',pg_temp.rc(30),pg_temp.rc(64),pg_temp.rc(66),1,1,repeat('a',64),repeat('b',64),'{}','{}','{}','synthetic-fixture','[]',pg_temp.rc(6),pg_temp.rc(68));

-- 70 due review page, 71 fresh, 72 held; 75 due assistant OCR result, 76 fresh.
insert into public.ocr_review_queue(id,org_id,created_by,created_at,name,page,source_object,source_size,source_mime,raster_object,raster_size,raster_mime)
select pg_temp.rc(n),pg_temp.rc(10),pg_temp.rc(6),case when n=71 then now() else now()-interval '400 days' end,'synthetic-blank.png',
  jsonb_build_object('page',1,'totalPages',1,'fields',jsonb_build_object('vendor','Example Staff 06','date',null,'documentNumber',null,'description',null,'subtotalSatang',null,'vatSatang',null,'totalSatang',null),
  'text','Synthetic evidence','model','synthetic-test-model','warnings','[]'::jsonb,'sourceSha256',repeat('a',64),'rasterSha256',repeat('b',64)),
  pg_temp.rc(n+100),1,'image/png',pg_temp.rc(n+200),1,'image/png'
from unnest(array[70,71,72]) n;
insert into public.agent_ocr_results(id,org_id,user_id,result,created_at) values
  (pg_temp.rc(75),pg_temp.rc(10),pg_temp.rc(6),'{"text":"Example Staff 06"}',now()-interval '400 days'),
  (pg_temp.rc(76),pg_temp.rc(10),pg_temp.rc(6),'{"text":"Example Staff 06"}',now());

-- 80 due, 81 fresh, 82 held. Calls are written as the owner, as the telesale screen would.
select pg_temp.rc_as(1);
insert into public.telesale_calls(id,org_id,agent_id,number,started_at,notes)
select pg_temp.rc(n),pg_temp.rc(10),pg_temp.rc(1),'021234567',case when n=81 then now() else now()-interval '400 days' end,'Synthetic note about Example Staff 06'
from unnest(array[80,81,82]) n;
insert into public.agent_conversations(id,org_id,user_id,title,messages,updated_at) values
  (pg_temp.rc(85),pg_temp.rc(10),pg_temp.rc(6),'Synthetic old thread','[]',pg_temp.old());

select ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.retention_ticket_attachment_queue'::regclass),'ticket cleanup queue enforces RLS');
select ok(not exists(select 1 from pg_policy where polrelid='public.retention_ticket_attachment_queue'::regclass and polpermissive),'ticket cleanup queue has no permissive policy');
select ok(not has_table_privilege('authenticated','public.retention_ticket_attachment_queue','SELECT,INSERT,UPDATE,DELETE'),'sessions cannot access the ticket queue');
select ok(not has_table_privilege('service_role','public.retention_ticket_attachment_queue','SELECT,INSERT,UPDATE,DELETE'),'service role uses ticket cleanup commands only');
select ok(not has_function_privilege('authenticated','public.pending_ticket_retention_files(integer,uuid)','execute'),'sessions cannot enumerate ticket files');
select ok(not has_function_privilege('authenticated','public.ack_ticket_retention_file(uuid,uuid)','execute'),'sessions cannot acknowledge ticket files');
select ok(not has_function_privilege('authenticated','public.pending_ocr_retention_files(integer,uuid)','execute'),'sessions cannot enumerate OCR files');
select ok(not has_function_privilege('authenticated','public.ack_ocr_retention_file(uuid,uuid)','execute'),'sessions cannot acknowledge OCR files');
select ok(not has_function_privilege('authenticated','private.erase_former_member_identity(uuid[])','execute'),'sessions cannot erase identities');
select is((select count(*) from pg_attribute a left join public.privacy_classification c
  on c.table_name='retention_ticket_attachment_queue' and c.column_name=a.attname
  where a.attrelid='public.retention_ticket_attachment_queue'::regclass and a.attnum>0 and not a.attisdropped and c.table_name is null),0::bigint,'ticket queue columns are classified');

-- Holds and settings: owners and admins only; the expense floor holds.
select pg_temp.rc_as(6);
set local role authenticated;
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'former_members',pg_temp.rc(4),true)$$,'42501',null,'members cannot set holds');
select throws_ok($$select public.set_personal_data_retention(pg_temp.rc(10),'former_members',30)$$,'42501',null,'members cannot set periods');
reset role;
select pg_temp.rc_as(1);
set local role authenticated;
select throws_ok($$update public.ticket_attachments set retention_hold=true where id=pg_temp.rc(52)$$,'42501',null,'sessions cannot bypass the hold command');
select throws_ok($$select public.set_personal_data_retention(pg_temp.rc(10),'expense_attachments',3649)$$,'22023',null,'expense receipts keep a 3650-day floor');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(11),'ticket_attachments',pg_temp.rc(55),true)$$,'42501',null,'holds cannot cross workspaces');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'expense_attachments',pg_temp.rc(65),true)$$,'P0002',null,'an expense hold does not reach a project file');
select set_config('test.rc_default',public.run_personal_data_retention(pg_temp.rc(10),false)::text,true);
select is(current_setting('test.rc_default')::jsonb->>'former_members','0','former members default off');
select is(current_setting('test.rc_default')::jsonb->>'ticket_attachments','0','ticket files default off');
select is(current_setting('test.rc_default')::jsonb->>'expense_attachments','0','expense receipts default off');
select is(current_setting('test.rc_default')::jsonb->>'ocr_artifacts','0','OCR artefacts default off');
select is(current_setting('test.rc_default')::jsonb->>'telesale_call_notes','0','call notes default off');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'former_members',pg_temp.rc(4),true)$$,'owner holds a former member');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'ticket_attachments',pg_temp.rc(52),true)$$,'owner holds a ticket file');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'expense_attachments',pg_temp.rc(63),true)$$,'owner holds a receipt');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'ocr_artifacts',pg_temp.rc(72),true)$$,'owner holds a review page');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'telesale_call_notes',pg_temp.rc(82),true)$$,'owner holds a call note');
select public.set_personal_data_retention(pg_temp.rc(10),c,d) from (values('former_members',30),('ticket_attachments',30),
  ('expense_attachments',3650),('ocr_artifacts',30),('telesale_call_notes',30)) v(c,d);
reset role;

-- Dry run: counts only.
create temp table rc_before as select
  (select count(*) from public.audit_log where org_id=pg_temp.rc(10)) audit,
  (select count(*) from public.mobile_devices) phones, (select count(*) from auth.mfa_factors where user_id in(pg_temp.rc(2),pg_temp.rc(5))) factors,
  (select count(*) from public.ticket_attachments) tickets, (select count(*) from public.record_attachments) files,
  (select count(*) from public.agent_ocr_results) results, (select count(*) from public.ocr_review_queue where status='discarded') discarded,
  (select count(*) from public.telesale_calls where notes<>'') notes;
set local role authenticated;
select set_config('test.rc_preview',public.run_personal_data_retention(pg_temp.rc(10),true)::text,true);
reset role;
select is(current_setting('test.rc_preview')::jsonb->>'former_members','2','preview counts due unheld former members');
select is(current_setting('test.rc_preview')::jsonb->>'ticket_attachments','1','preview counts the due ticket file');
select is(current_setting('test.rc_preview')::jsonb->>'expense_attachments','1','preview counts only the decided, old, unreferenced receipt');
select is(current_setting('test.rc_preview')::jsonb->>'ocr_artifacts','2','preview counts the due review page and OCR result');
select is(current_setting('test.rc_preview')::jsonb->>'telesale_call_notes','1','preview counts the due call note');
select is(current_setting('test.rc_preview')::jsonb->>'held_records','5','preview reports each held due record');
select is(current_setting('test.rc_preview')::jsonb->>'project_attachments','0','categories without a period stay untouched');
select ok((select audit=(select count(*) from public.audit_log where org_id=pg_temp.rc(10))
  and phones=(select count(*) from public.mobile_devices)
  and factors=(select count(*) from auth.mfa_factors where user_id in(pg_temp.rc(2),pg_temp.rc(5)))
  and tickets=(select count(*) from public.ticket_attachments) and files=(select count(*) from public.record_attachments)
  and results=(select count(*) from public.agent_ocr_results)
  and discarded=(select count(*) from public.ocr_review_queue where status='discarded')
  and notes=(select count(*) from public.telesale_calls where notes<>'') from rc_before),'preview changes nothing and writes no audit');
select is((select count(*) from public.retention_ticket_attachment_queue)+(select count(*) from public.retention_attachment_queue),0::bigint,'preview makes no cleanup claims');
select is((select count(*) from public.memberships where retention_erased_at is not null),0::bigint,'preview marks no member erased');

-- Real run.
set local role authenticated;
select set_config('test.rc_run',public.run_personal_data_retention(pg_temp.rc(10),false)::text,true);
reset role;
select is(current_setting('test.rc_run')::jsonb-'kept_accounting_attachments'-'pending_attachments'-'dryRun',
  current_setting('test.rc_preview')::jsonb-'kept_accounting_attachments'-'pending_attachments'-'dryRun','the run processes what the preview reported');
select is(current_setting('test.rc_run')::jsonb->>'pending_attachments','3','ticket, receipt and review files wait for byte cleanup');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.rc(10) and action='non_crm_retention_run'),'the run is audited');

select is((select count(*) from public.mobile_devices where org_id=pg_temp.rc(10) and user_id in(pg_temp.rc(2),pg_temp.rc(5))),0::bigint,'due former members lose workspace devices');
select is((select count(*) from public.telesale_devices where user_id=pg_temp.rc(2))+(select count(*) from private.mobile_push_devices where user_id=pg_temp.rc(2)),0::bigint,'telesale and push devices are erased');
select is((select count(*) from public.mobile_devices where user_id in(pg_temp.rc(3),pg_temp.rc(4),pg_temp.rc(6))),3::bigint,'recent, held and active members keep devices');
select is((select count(*) from public.mobile_devices where org_id=pg_temp.rc(11)),1::bigint,'another workspace keeps its devices');
select is((select count(*) from auth.mfa_factors where user_id=pg_temp.rc(2))+(select count(*) from auth.sessions where user_id=pg_temp.rc(2))
  +(select count(*) from private.account_devices where user_id=pg_temp.rc(2)),0::bigint,'an identity no workspace keeps loses factors, sessions and devices');
select is((select full_name from public.profiles where id=pg_temp.rc(2)),null,'the erased profile name is cleared');
select is((select count(*) from auth.mfa_factors where user_id=pg_temp.rc(5))+(select count(*) from auth.sessions where user_id=pg_temp.rc(5)),2::bigint,'a person active elsewhere keeps two-step and sessions');
select is((select full_name from public.profiles where id=pg_temp.rc(5)),'Example Staff 05','a person active elsewhere keeps the profile');
select is((select count(*) from public.memberships where user_id=pg_temp.rc(2)),1::bigint,'the membership row and its history stay');
select is((select count(*) from public.memberships where org_id=pg_temp.rc(10) and retention_erased_at is not null),2::bigint,'only due former members are marked erased');
select pg_temp.rc_as(1);
set local role authenticated;
select throws_ok($$select public.set_member_active(pg_temp.rc(10),pg_temp.rc(2),true)$$,'55000',null,'an erased former member cannot be reactivated');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'ticket_attachments',pg_temp.rc(50),true)$$,'55000',null,'a claimed ticket file cannot acquire a hold');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.rc(10),'ocr_artifacts',pg_temp.rc(70),true)$$,'55000',null,'a claimed review page cannot acquire a hold');
reset role;
select throws_ok($$update public.ticket_attachments set filename='changed.png' where id=pg_temp.rc(50)$$,'55000',null,'claimed ticket metadata is frozen');

select is((select array_agg(id order by id) from public.retention_ticket_attachment_queue),array[pg_temp.rc(50)],'only the due ticket file is claimed');
select is((select array_agg(id order by id) from public.retention_attachment_queue),array[pg_temp.rc(60)],'only the due receipt is claimed');
select is((select count(*) from public.record_attachments where id in(pg_temp.rc(61),pg_temp.rc(62),pg_temp.rc(63),pg_temp.rc(64),pg_temp.rc(65),pg_temp.rc(66))),6::bigint,'open, fresh, held, OCR and project files remain');
select is((select status from public.ocr_review_queue where id=pg_temp.rc(70)),'discarded','the due review page is claimed');
select is((select count(*) from public.ocr_review_queue where id in(pg_temp.rc(71),pg_temp.rc(72)) and status='pending'),2::bigint,'fresh and held review pages remain');
select is((select array_agg(id) from public.agent_ocr_results),array[pg_temp.rc(76)],'the due OCR result is deleted and the fresh one kept');
select is((select notes||'|'||number from public.telesale_calls where id=pg_temp.rc(80)),'|+6621234567','the due call note is cleared and the number kept');
select is((select count(*) from public.telesale_calls where id in(pg_temp.rc(81),pg_temp.rc(82)) and notes<>''),2::bigint,'fresh and held call notes remain');
select is((select count(*) from public.agent_conversations where id=pg_temp.rc(85)),1::bigint,'an old thread without a period remains');
select is((select count(*) from public.ticket_attachments where id=pg_temp.rc(55)),1::bigint,'another workspace keeps its old ticket file');

set local role authenticated;
select set_config('test.rc_again',public.run_personal_data_retention(pg_temp.rc(10),false)::text,true);
reset role;
select is((select sum(value::text::integer) from jsonb_each(current_setting('test.rc_again')::jsonb)
  where key in('former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes'))::bigint,0::bigint,'a second run finds nothing new');

-- Scheduled path, including telesale calls written by a session.
select pg_temp.rc_as(1);
insert into public.telesale_calls(id,org_id,agent_id,number,started_at,notes)
  values(pg_temp.rc(83),pg_temp.rc(10),pg_temp.rc(1),'021234567',now()-interval '400 days','Synthetic scheduled note');
select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select is(public.purge_personal_data(200,false)->>'telesale_call_notes','1','the scheduler clears due call notes');
reset role;
select is((select notes from public.telesale_calls where id=pg_temp.rc(83)),'','the scheduled call note is cleared');

-- Byte cleanup.
insert into storage.objects(bucket_id,name) values('ticket-attachments',pg_temp.rc(10)::text||'/'||pg_temp.rc(22)::text||'/'||pg_temp.rc(50)::text);
set local role service_role;
select is((select count(*) from public.pending_ticket_retention_files(200,pg_temp.rc(10))),1::bigint,'the ticket file is pending');
select is((select count(*) from public.pending_ticket_retention_files(200,pg_temp.rc(11))),0::bigint,'ticket cleanup is workspace scoped');
select throws_ok($$select public.ack_ticket_retention_file(pg_temp.rc(10),pg_temp.rc(50))$$,'55000',null,'ticket metadata stays while storage holds bytes');
reset role;
delete from storage.objects where bucket_id='ticket-attachments' and name=pg_temp.rc(10)::text||'/'||pg_temp.rc(22)::text||'/'||pg_temp.rc(50)::text;
set local role service_role;
select is(public.ack_ticket_retention_file(pg_temp.rc(11),pg_temp.rc(50)),false,'ticket acknowledgement cannot cross workspaces');
select is(public.ack_ticket_retention_file(pg_temp.rc(10),pg_temp.rc(50)),true,'ticket metadata goes after its bytes');
select is(public.ack_ticket_retention_file(pg_temp.rc(10),pg_temp.rc(50)),false,'ticket acknowledgement is idempotent');
select is((select count(*) from public.pending_non_crm_attachments(200,pg_temp.rc(10)) where record_type='expense_claim'),1::bigint,'the receipt is pending');
select is(public.ack_non_crm_attachment(pg_temp.rc(10),pg_temp.rc(60)),true,'receipt metadata goes after its bytes');
select is((select count(*) from public.pending_ocr_retention_files(200,pg_temp.rc(10))),1::bigint,'the review page files are pending');
select is(public.ack_ocr_retention_file(pg_temp.rc(10),pg_temp.rc(71)),false,'a live review page cannot be acknowledged');
select is(public.ack_ocr_retention_file(pg_temp.rc(10),pg_temp.rc(70)),true,'the review page goes after its files');
select is(public.count_pending_non_crm_attachments(pg_temp.rc(10)),0,'nothing remains pending');
reset role;
select is((select count(*) from public.ticket_attachments where id in(pg_temp.rc(51),pg_temp.rc(52),pg_temp.rc(55))),3::bigint,'fresh, held and other-workspace ticket files remain');
select is((select count(*) from public.record_attachments where id=pg_temp.rc(60))+(select count(*) from public.ocr_review_queue where id=pg_temp.rc(70)),0::bigint,'acknowledged receipt and review page are removed');
select is((select count(*) from public.audit_log where org_id=pg_temp.rc(10) and action='retention_attachment_erased'),3::bigint,'each acknowledged deletion is audited');
select ok(not exists(select 1 from public.audit_log where org_id=pg_temp.rc(10) and entity='privacy_personal_data'
  and (meta::text like '%Example Staff%' or meta::text like '%Synthetic%' or meta::text like '%021234567%')),'retention audit holds counts only');

select * from finish();
rollback;
