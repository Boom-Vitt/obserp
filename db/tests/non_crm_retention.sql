begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select set_config('storage.allow_delete_query','true',true);

create function pg_temp.nr(n integer) returns uuid language sql immutable as $$
  select ('a2560000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.nr_as(n integer) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.nr(n),'role','authenticated','aal','aal1')::text,true);
end $$;

insert into auth.users(id) values(pg_temp.nr(1)),(pg_temp.nr(2)),(pg_temp.nr(3));
insert into public.organizations(id,name,slug) values
  (pg_temp.nr(10),'Synthetic retention workspace','synthetic-non-crm-retention'),
  (pg_temp.nr(11),'Synthetic separate workspace','synthetic-non-crm-separate');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.nr(10),pg_temp.nr(1),'owner'),(pg_temp.nr(10),pg_temp.nr(2),'member'),(pg_temp.nr(11),pg_temp.nr(3),'owner');
insert into public.clients(id,org_id,name) values(pg_temp.nr(15),pg_temp.nr(10),'Example Staff 01');
insert into public.projects(id,org_id,client_id,name) values(pg_temp.nr(20),pg_temp.nr(10),pg_temp.nr(15),'Synthetic project');
insert into public.invoices(id,org_id,client_id,number) values(pg_temp.nr(21),pg_temp.nr(10),pg_temp.nr(15),'SYN-RETENTION-256');
insert into public.invoice_snapshots(id,org_id,invoice_id,source_version,number,snapshot,issued_by) values
  (pg_temp.nr(22),pg_temp.nr(10),pg_temp.nr(21),1,'SYN-RETENTION-256','{"customer":"Example Staff 01"}',pg_temp.nr(1));
update public.invoices set issued_snapshot_id=pg_temp.nr(22),status='sent' where id=pg_temp.nr(21);
insert into public.expense_claims(id,org_id,number,employee,title) values
  (pg_temp.nr(23),pg_temp.nr(10),'SYN-RETENTION-EXP-256',pg_temp.nr(1),'Synthetic blank receipt');

insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by,created_at)
select pg_temp.nr(n),pg_temp.nr(10),case when n=33 then 'invoice'::public.record_type else 'project'::public.record_type end,
  pg_temp.nr(case when n=33 then 21 else 20 end),
  pg_temp.nr(10)::text||'/'||case when n=33 then 'invoice' else 'project' end||'/'||pg_temp.nr(case when n=33 then 21 else 20 end)::text||'/'||pg_temp.nr(n)::text,
  'synthetic-blank.png',5,'image/png',pg_temp.nr(1),case when n=32 then now() else now()-interval '400 days' end
from generate_series(30,36) n;
insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
values(pg_temp.nr(37),pg_temp.nr(10),'expense_claim',pg_temp.nr(23),pg_temp.nr(35),pg_temp.nr(36),1,1,
  repeat('a',64),repeat('b',64),'{}','{}','{}','synthetic-fixture','[]',pg_temp.nr(1),pg_temp.nr(38));
-- 34 is kept as a second free project attachment to exercise bounded batches.
insert into public.agent_conversations(id,org_id,user_id,title,messages,updated_at) values
  (pg_temp.nr(40),pg_temp.nr(10),pg_temp.nr(2),'Synthetic expired thread','[{"role":"user","content":"Example Staff 01"}]',now()-interval '400 days'),
  (pg_temp.nr(41),pg_temp.nr(10),pg_temp.nr(2),'Synthetic held thread','[]',now()-interval '400 days'),
  (pg_temp.nr(42),pg_temp.nr(10),pg_temp.nr(2),'Synthetic fresh thread','[]',now()),
  (pg_temp.nr(43),pg_temp.nr(11),pg_temp.nr(3),'Synthetic separate thread','[]',now()-interval '400 days');
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content) values
  (pg_temp.nr(50),pg_temp.nr(10),pg_temp.nr(2),pg_temp.nr(40),'Synthetic proposed preference');

select ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.retention_attachment_queue'::regclass),'cleanup queue enforces RLS');
select ok(exists(select 1 from pg_policy where polrelid='public.retention_attachment_queue'::regclass
  and polname='guardrail_session' and not polpermissive and polcmd='*'
  and polroles=array[(select oid from pg_roles where rolname='authenticated')]
  and pg_get_expr(polqual,polrelid) like '%session_assurance_allowed%'
  and pg_get_expr(polwithcheck,polrelid) like '%session_assurance_allowed%'),'cleanup queue has the restrictive session assurance policy');
select ok(not exists(select 1 from pg_policy where polrelid='public.retention_attachment_queue'::regclass and polpermissive),'cleanup queue has no permissive access policy');
select ok(not has_table_privilege('authenticated','public.retention_attachment_queue','SELECT,INSERT,UPDATE,DELETE'),'sessions cannot access cleanup queue');
select ok(not has_table_privilege('service_role','public.retention_attachment_queue','SELECT,INSERT,UPDATE,DELETE'),'service role uses cleanup commands only');
select ok(not has_function_privilege('authenticated','public.pending_non_crm_attachments(integer,uuid)','execute'),'sessions cannot enumerate pending files');
select ok(not has_function_privilege('authenticated','public.ack_non_crm_attachment(uuid,uuid)','execute'),'sessions cannot acknowledge erased bytes');
select ok(not has_function_privilege('anon','public.set_non_crm_retention_hold(uuid,text,uuid,boolean)','execute'),'anonymous cannot set holds');
select ok(to_regprocedure('private.retention_attachment_claimed(uuid,uuid)') is null,'no callable queue-membership oracle exists');
select ok(not has_function_privilege('authenticated','private.guard_retention_attachment_claim()','execute'),'sessions cannot invoke the queue guard');
select is((select count(*) from pg_attribute a left join public.privacy_classification c
  on c.table_name='retention_attachment_queue' and c.column_name=a.attname
  where a.attrelid='public.retention_attachment_queue'::regclass and a.attnum>0 and not a.attisdropped and c.table_name is null),0::bigint,'queue columns are classified');

select pg_temp.nr_as(2);
set local role authenticated;
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.nr(10),'assistant_threads',pg_temp.nr(41),true)$$,'42501',null,'members cannot set holds');
select throws_ok($$update public.agent_conversations set retention_hold=true where id=pg_temp.nr(41)$$,'42501',null,'authors cannot bypass the hold command');
reset role;
select pg_temp.nr_as(1);
set local role authenticated;
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.nr(11),'assistant_threads',pg_temp.nr(43),true)$$,'42501',null,'holds cannot cross workspaces');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.nr(10),'invoice',pg_temp.nr(33),true)$$,'22023',null,'financial holds are not accepted by the slice');
select is(public.run_personal_data_retention(pg_temp.nr(10),false)->>'assistant_threads','0','assistant retention defaults off');
select is(public.run_personal_data_retention(pg_temp.nr(10),false)->>'project_attachments','0','project attachment retention defaults off');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.nr(10),'assistant_threads',pg_temp.nr(41),true)$$,'owner holds the expired thread');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.nr(10),'project_attachments',pg_temp.nr(31),true)$$,'owner holds the expired file');
select public.set_personal_data_retention(pg_temp.nr(10),'assistant_threads',30);
select public.set_personal_data_retention(pg_temp.nr(10),'project_attachments',30);
reset role;
select set_config('test.nr_audit_before',(select count(*)::text from public.audit_log where org_id=pg_temp.nr(10)),true);
set local role authenticated;
select set_config('test.nr_preview',public.run_personal_data_retention(pg_temp.nr(10),true)::text,true);
select is(current_setting('test.nr_preview')::jsonb->>'assistant_threads','1','preview counts the expired unheld thread');
select is(current_setting('test.nr_preview')::jsonb->>'project_attachments','2','preview counts only expired unheld project files');
select is(current_setting('test.nr_preview')::jsonb->>'held_records','2','preview reports held expired records');
select is(current_setting('test.nr_preview')::jsonb->>'kept_accounting_attachments','3','issued invoice and both OCR attachments are kept');
reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.nr(10)),current_setting('test.nr_audit_before')::bigint,'preview writes no audit');
select is((select count(*) from public.retention_attachment_queue),0::bigint,'preview makes no cleanup claims');
select is((select count(*) from public.agent_conversations),4::bigint,'preview deletes no threads');
select is((select count(*) from public.record_attachments),7::bigint,'preview deletes no attachments');

set local role authenticated;
select set_config('test.nr_run',public.run_personal_data_retention(pg_temp.nr(10),false)::text,true);
select is(current_setting('test.nr_run')::jsonb->>'assistant_threads','1','real run deletes the same expired thread');
select is(current_setting('test.nr_run')::jsonb->>'project_attachments','2','real run claims the same project files');
select is(current_setting('test.nr_run')::jsonb->>'pending_attachments','2','files are pending until bytes have been removed');
select throws_ok($$select public.set_non_crm_retention_hold(pg_temp.nr(10),'project_attachments',pg_temp.nr(30),true)$$,'55000',null,'a committed deletion claim cannot acquire a new hold');
select public.set_personal_data_retention(pg_temp.nr(10),'project_attachments',null);
reset role;
select is((select count(*) from public.agent_conversations where id=pg_temp.nr(40)),0::bigint,'expired conversation is removed');
select is((select count(*) from public.agent_memory_proposals where id=pg_temp.nr(50)),0::bigint,'expired thread proposals cascade');
select is((select count(*) from public.agent_conversations where id in(pg_temp.nr(41),pg_temp.nr(42),pg_temp.nr(43))),3::bigint,'held fresh and separate workspace threads remain');
select is((select count(*) from public.record_attachments),7::bigint,'metadata remains while byte cleanup is pending');
select throws_ok($$update public.record_attachments set filename='changed.png' where id=pg_temp.nr(30)$$,'55000',null,'claimed attachment metadata is frozen');
select throws_ok($$update public.ocr_documents set attachment_id=pg_temp.nr(30) where id=pg_temp.nr(37)$$,'55000',null,'new OCR references cannot race committed cleanup');
select throws_ok($$delete from public.agent_conversations where id=pg_temp.nr(41)$$,'55000',null,'holds also protect direct or DSR deletion');
select is((select issued_snapshot_id from public.invoices where id=pg_temp.nr(21)),pg_temp.nr(22),'issued document is preserved');

select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select is((select count(*) from public.pending_non_crm_attachments(200,pg_temp.nr(10))),2::bigint,'cleanup resumes claims even after the category was disabled');
select is((select count(*) from public.pending_non_crm_attachments(200,pg_temp.nr(11))),0::bigint,'manual cleanup is workspace scoped');
select throws_ok($$select public.pending_non_crm_attachments(0)$$,'22023',null,'cleanup batches are bounded');
select is(public.purge_personal_data(200,true)->>'pending_attachments','2','scheduled preview reports existing claims without draining them');
reset role;
select is((select count(*) from public.retention_attachment_queue),2::bigint,'scheduled preview leaves claims unchanged');
insert into storage.objects(bucket_id,name) values('record-attachments',pg_temp.nr(10)::text||'/project/'||pg_temp.nr(20)::text||'/'||pg_temp.nr(30)::text);
set local role service_role;
select throws_ok($$select public.ack_non_crm_attachment(pg_temp.nr(10),pg_temp.nr(30))$$,'55000',null,'metadata is kept while hosted storage still holds bytes');
reset role;
delete from storage.objects where bucket_id='record-attachments' and name=pg_temp.nr(10)::text||'/project/'||pg_temp.nr(20)::text||'/'||pg_temp.nr(30)::text;
set local role service_role;
select is(public.ack_non_crm_attachment(pg_temp.nr(11),pg_temp.nr(30)),false,'acknowledgement cannot cross workspaces');
select is(public.ack_non_crm_attachment(pg_temp.nr(10),pg_temp.nr(30)),true,'successful byte deletion permits metadata acknowledgement');
select is(public.ack_non_crm_attachment(pg_temp.nr(10),pg_temp.nr(30)),false,'acknowledgement retry is idempotent');
select is(public.count_pending_non_crm_attachments(pg_temp.nr(10)),1,'failed or unprocessed cleanup remains pending');
reset role;
select is((select count(*) from public.record_attachments where id=pg_temp.nr(30)),0::bigint,'acknowledged attachment metadata is removed');
select is((select count(*) from public.record_attachments where id in(pg_temp.nr(31),pg_temp.nr(32),pg_temp.nr(33),pg_temp.nr(35),pg_temp.nr(36))),5::bigint,'held fresh issued invoice and OCR attachments remain');
select ok(not exists(select 1 from public.audit_log where org_id=pg_temp.nr(10) and action in('non_crm_retention_run','retention_attachment_erased','retention_hold_updated') and meta::text like '%Example Staff%'),'retention audit contains no personal values');

select * from finish();
rollback;
