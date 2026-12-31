-- Run only against an isolated test database; all fixtures roll back.
-- Fake people only: Somchai Example, Malee Example, Wichai Example, Suda Example, Anan Example.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.pd(n integer) returns uuid language sql immutable as $$
  select ('d2450000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.pd_as(n integer) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims', json_build_object('sub', pg_temp.pd(n), 'role', 'authenticated', 'aal', 'aal1')::text, true);
end $$;
create function pg_temp.pd_audit(p_action text) returns setof public.audit_log language sql as $$
  select * from public.audit_log where org_id=pg_temp.pd(10) and entity='privacy_personal_data' and action=p_action;
$$;

insert into auth.users(id) values (pg_temp.pd(1)),(pg_temp.pd(2)),(pg_temp.pd(3));
insert into public.organizations(id,name,slug) values
  (pg_temp.pd(10),'Synthetic retention','synthetic-retention'),
  (pg_temp.pd(11),'Synthetic other retention','synthetic-other-retention');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.pd(10),pg_temp.pd(1),'owner'),
  (pg_temp.pd(10),pg_temp.pd(2),'member'),
  (pg_temp.pd(11),pg_temp.pd(3),'owner');
-- The sales job role edits contacts; the base member role no longer reads them (item 184).
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.pd(10),pg_temp.pd(2),'sales');

-- 101 expired lead, 102 fresh lead, 103 customer with an issued invoice,
-- 104 old customer record without deals, 105 expired lead in another workspace.
insert into public.clients(id,org_id,name,notes,billing_address,tax_id,created_at,updated_at) values
  (pg_temp.pd(101),pg_temp.pd(10),'Somchai Example','Synthetic lead note',null,null,now()-interval '400 days',now()-interval '400 days'),
  (pg_temp.pd(102),pg_temp.pd(10),'Suda Example','Synthetic fresh note',null,null,now(),now()),
  (pg_temp.pd(103),pg_temp.pd(10),'Example Trading Co., Ltd.','Synthetic customer note','99 Example Road','0105500000001',now()-interval '400 days',now()-interval '400 days'),
  (pg_temp.pd(104),pg_temp.pd(10),'Example Supplies Co., Ltd.',null,null,null,now()-interval '400 days',now()-interval '400 days'),
  (pg_temp.pd(105),pg_temp.pd(11),'Anan Example','Synthetic other note',null,null,now()-interval '400 days',now()-interval '400 days');
insert into public.contacts(id,org_id,client_id,name,email,phone,role,created_at,updated_at) values
  (pg_temp.pd(201),pg_temp.pd(10),pg_temp.pd(101),'Somchai Example','somchai@example.invalid','0800000001','Buyer',now()-interval '400 days',now()-interval '400 days'),
  (pg_temp.pd(202),pg_temp.pd(10),pg_temp.pd(102),'Suda Example','suda@example.invalid','0800000002',null,now(),now()),
  (pg_temp.pd(203),pg_temp.pd(10),pg_temp.pd(103),'Malee Example','malee@example.invalid','0800000003','Accountant',now()-interval '400 days',now()-interval '400 days'),
  (pg_temp.pd(204),pg_temp.pd(10),pg_temp.pd(104),'Wichai Example','wichai@example.invalid','0800000004',null,now()-interval '400 days',now()-interval '400 days'),
  (pg_temp.pd(205),pg_temp.pd(11),pg_temp.pd(105),'Anan Example','anan@example.invalid','0800000005',null,now()-interval '400 days',now()-interval '400 days');
insert into public.deals(id,org_id,client_id,title,stage,notes,created_at,updated_at) values
  (pg_temp.pd(301),pg_temp.pd(10),pg_temp.pd(101),'Web form: Somchai Example','lead','Synthetic deal note',now()-interval '400 days',now()-interval '400 days'),
  (pg_temp.pd(302),pg_temp.pd(10),pg_temp.pd(102),'Web form: Suda Example','lead',null,now(),now()),
  (pg_temp.pd(305),pg_temp.pd(11),pg_temp.pd(105),'Web form: Anan Example','lead',null,now()-interval '400 days',now()-interval '400 days');
insert into public.record_notes(org_id,record_type,record_id,author,body) values
  (pg_temp.pd(10),'deal',pg_temp.pd(301),pg_temp.pd(1),'Web form submission'||E'\nName: Somchai Example'||E'\nEmail: somchai@example.invalid');
insert into public.lead_forms(id,org_id,token,name) values (pg_temp.pd(401),pg_temp.pd(10),repeat('a',43),'Synthetic form');
insert into public.lead_submissions(id,org_id,form_id,client_id,deal_id,ip_hash,created_at) values
  (pg_temp.pd(411),pg_temp.pd(10),pg_temp.pd(401),pg_temp.pd(101),pg_temp.pd(301),repeat('a',64),now()-interval '400 days'),
  (pg_temp.pd(412),pg_temp.pd(10),pg_temp.pd(401),pg_temp.pd(102),pg_temp.pd(302),repeat('b',64),now());
insert into public.inbox_connections(id,org_id,channel) values (pg_temp.pd(501),pg_temp.pd(10),'line');
insert into public.inbox_threads(id,org_id,title,contact_id) values (pg_temp.pd(511),pg_temp.pd(10),'Malee Example',pg_temp.pd(203));
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id,display_name,email,phone) values
  (pg_temp.pd(521),pg_temp.pd(10),pg_temp.pd(501),pg_temp.pd(511),'synthetic-user-1','synthetic-conversation-1','Malee Example','malee@example.invalid','0800000003');
insert into public.inbox_messages(id,org_id,identity_id,connection_id,platform_id,direction,kind,body,delivery,happened_at) values
  (pg_temp.pd(531),pg_temp.pd(10),pg_temp.pd(521),pg_temp.pd(501),'synthetic-old','in','text','Synthetic old message from Malee Example','received',now()-interval '200 days'),
  (pg_temp.pd(532),pg_temp.pd(10),pg_temp.pd(521),pg_temp.pd(501),'synthetic-new','in','text','Synthetic recent message','received',now());
insert into public.inbox_notes(org_id,thread_id,body,created_by) values (pg_temp.pd(10),pg_temp.pd(511),'Synthetic note about Malee Example',pg_temp.pd(1));

insert into public.invoices(id,org_id,client_id,number,status,amount_satang) values
  (pg_temp.pd(601),pg_temp.pd(10),pg_temp.pd(103),'PD-1','draft',80000);
select pg_temp.pd_as(1);
select public.update_business_profile(pg_temp.pd(10),'Synthetic retention seller','Synthetic address',null,'not_registered');
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values (pg_temp.pd(10),pg_temp.pd(601),'Synthetic service',80000);
select public.issue_invoice(org_id,id,version,gen_random_uuid()) from public.invoices where id=pg_temp.pd(601);
-- Issuing touched nothing on the customer record, so it still looks old.
select ok((select issued_snapshot_id is not null from public.invoices where id=pg_temp.pd(601)),'the fixture invoice is issued');

select is((select count(*) from pg_catalog.pg_class c
  join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  left join public.privacy_classification r on r.table_name=c.relname and r.column_name=a.attname
  where n.nspname='public' and c.relname in ('personal_data_retention','clients','contacts') and r.table_name is null),0::bigint,
  'retention settings and erasure markers are classified');
select ok(c.relrowsecurity and c.relforcerowsecurity,'retention settings enforce RLS') from pg_class c where c.oid='public.personal_data_retention'::regclass;
select ok(not has_table_privilege('authenticated','public.personal_data_retention','INSERT,UPDATE,DELETE'),'sessions cannot write retention settings directly');
select ok(not has_table_privilege('anon','public.personal_data_retention','SELECT'),'anonymous cannot read retention settings');
select ok(not has_function_privilege('anon','public.erase_person(uuid,text,uuid)','execute'),'anonymous cannot erase');
select ok(not has_function_privilege('anon','public.export_person(uuid,text,uuid)','execute'),'anonymous cannot export');
select ok(not has_function_privilege('authenticated','public.purge_personal_data(integer,boolean)','execute'),'sessions cannot run the scheduled purge');
select ok(not has_function_privilege('service_role','public.erase_person(uuid,text,uuid)','execute'),'the service role cannot erase a named person');
select ok(not has_function_privilege('authenticated','private.anonymise_client(uuid,uuid)','execute'),'the internal erasure step is not callable');

-- A member has no access to any command.
select pg_temp.pd_as(2);
set local role authenticated;
select throws_ok($$select public.set_personal_data_retention(pg_temp.pd(10),'leads',365)$$,'42501',null,'a member cannot set retention');
select throws_ok($$select public.run_personal_data_retention(pg_temp.pd(10),true)$$,'42501',null,'a member cannot run retention');
select throws_ok($$select public.erase_person(pg_temp.pd(10),'client',pg_temp.pd(102))$$,'42501',null,'a member cannot erase');
select throws_ok($$select public.export_person(pg_temp.pd(10),'client',pg_temp.pd(102))$$,'42501',null,'a member cannot export');
select is((select count(*) from public.personal_data_retention),0::bigint,'a member reads no retention settings');
select throws_ok($$update public.contacts set anonymised_at=now() where id=pg_temp.pd(202)$$,'42501',null,'a session cannot set the erasure marker');
reset role;

-- The owner configures the four categories.
select pg_temp.pd_as(1);
set local role authenticated;
select throws_ok($$select public.set_personal_data_retention(pg_temp.pd(10),'invoices',365)$$,'22023',null,'unknown categories are rejected');
select throws_ok($$select public.set_personal_data_retention(pg_temp.pd(10),'leads',0)$$,'22023',null,'zero days is rejected');
select throws_ok($$select public.set_personal_data_retention(pg_temp.pd(11),'leads',365)$$,'42501',null,'another workspace is denied');
select is(public.run_personal_data_retention(pg_temp.pd(10),false),
  '{"dryRun":false,"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0,"clinical_records":0}'::jsonb,'nothing is purged before a period is set');
select lives_ok($$select public.set_personal_data_retention(pg_temp.pd(10),'leads',365)$$,'owner sets the lead period');
select lives_ok($$select public.set_personal_data_retention(pg_temp.pd(10),'lead_submissions',30)$$,'owner sets the submission period');
select lives_ok($$select public.set_personal_data_retention(pg_temp.pd(10),'contacts',365)$$,'owner sets the contact period');
select lives_ok($$select public.set_personal_data_retention(pg_temp.pd(10),'channel_messages',90)$$,'owner sets the message period');
select is((select count(*) from public.personal_data_retention where org_id=pg_temp.pd(10)),4::bigint,'owner reads the four settings');

-- Dry run: the report matches the real run and changes nothing.
select is(public.run_personal_data_retention(pg_temp.pd(10),true),
  '{"dryRun":true,"leads":1,"lead_submissions":1,"contacts":1,"channel_messages":1,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0,"clinical_records":0}'::jsonb,'the dry run reports what is due');
reset role;
select is((select name from public.clients where id=pg_temp.pd(101)),'Somchai Example','the dry run keeps the expired lead');
select is((select email from public.contacts where id=pg_temp.pd(201)),'somchai@example.invalid','the dry run keeps the lead contact');
select is((select email from public.contacts where id=pg_temp.pd(204)),'wichai@example.invalid','the dry run keeps the old contact');
select is((select count(*) from public.lead_submissions where org_id=pg_temp.pd(10)),2::bigint,'the dry run keeps submissions');
select is((select body from public.inbox_messages where id=pg_temp.pd(531)),'Synthetic old message from Malee Example','the dry run keeps messages');
select is((select count(*) from public.record_notes where org_id=pg_temp.pd(10)),1::bigint,'the dry run keeps notes');
select is((select count(*) from pg_temp.pd_audit('retention_purged')),0::bigint,'the dry run records no purge');
select is((select count(*) from public.clients where org_id=pg_temp.pd(10) and anonymised_at is not null)
  +(select count(*) from public.contacts where org_id=pg_temp.pd(10) and anonymised_at is not null),0::bigint,'the dry run marks nothing');

-- Export before erasure returns the person's data and is logged.
set local role authenticated;
select is(public.export_person(pg_temp.pd(10),'client',pg_temp.pd(103))->'contacts'->0->>'email','malee@example.invalid','the export holds the contact details');
select is(jsonb_array_length(public.export_person(pg_temp.pd(10),'contact',pg_temp.pd(203))->'channelMessages'),2,'a contact export holds their messages');
select is(public.export_person(pg_temp.pd(10),'contact',pg_temp.pd(203))->'client','null'::jsonb,'a contact export leaves out the customer record');
select is(public.export_person(pg_temp.pd(10),'client',pg_temp.pd(103))->'invoices'->0->>'id',pg_temp.pd(601)::text,'the export lists the invoice');
select throws_ok($$select public.export_person(pg_temp.pd(10),'client',pg_temp.pd(105))$$,'P0002',null,'another workspace''s person is not exported');
select throws_ok($$select public.export_person(pg_temp.pd(10),'deal',pg_temp.pd(301))$$,'22023',null,'unknown kinds are rejected');

-- Real run.
select is(public.run_personal_data_retention(pg_temp.pd(10),false),
  '{"dryRun":false,"leads":1,"lead_submissions":1,"contacts":1,"channel_messages":1,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0,"clinical_records":0}'::jsonb,'the run processes what the dry run reported');
select is(public.run_personal_data_retention(pg_temp.pd(10),false),
  '{"dryRun":false,"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0,"clinical_records":0}'::jsonb,'a second run finds nothing');
reset role;
select is((select count(*) from pg_temp.pd_audit('exported')),4::bigint,'each export is logged');
select is((select name from public.clients where id=pg_temp.pd(101)),'Erased person','the expired lead is anonymised');
select ok((select notes is null and anonymised_at is not null from public.clients where id=pg_temp.pd(101)),'the expired lead loses its notes and is marked');
select ok((select name='Erased person' and email is null and phone is null and role is null from public.contacts where id=pg_temp.pd(201)),'the lead contact is anonymised');
select ok((select title='Erased lead' and notes is null from public.deals where id=pg_temp.pd(301)),'the lead deal is anonymised');
select is((select count(*) from public.record_notes where org_id=pg_temp.pd(10)),0::bigint,'the web form note is removed');
select is((select array_agg(id) from public.lead_submissions where org_id=pg_temp.pd(10)),array[pg_temp.pd(412)],'only the old submission is removed');
select is((select name from public.clients where id=pg_temp.pd(102)),'Suda Example','the fresh lead is kept');
select is((select email from public.contacts where id=pg_temp.pd(202)),'suda@example.invalid','the fresh lead contact is kept');
select ok((select name='Erased person' and email is null from public.contacts where id=pg_temp.pd(204)),'the old contact without transactions is anonymised');
select is((select name from public.clients where id=pg_temp.pd(104)),'Example Supplies Co., Ltd.','its company record is kept');
select is((select body from public.inbox_messages where id=pg_temp.pd(531)),'','the old channel message is cleared');
select is((select body from public.inbox_messages where id=pg_temp.pd(532)),'Synthetic recent message','the recent channel message is kept');
select is((select email from public.contacts where id=pg_temp.pd(203)),'malee@example.invalid','a customer with an invoice is not purged by retention');
select is((select name from public.clients where id=pg_temp.pd(105)),'Anan Example','another workspace is untouched');
select is((select count(*) from pg_temp.pd_audit('retention_purged')),1::bigint,'one purge is logged');
select is((select actor_id from pg_temp.pd_audit('retention_purged')),pg_temp.pd(1),'the purge names the actor');
select ok((select created_at is not null from pg_temp.pd_audit('retention_purged')),'the purge records the time');
select is((select meta from pg_temp.pd_audit('retention_purged')),
  '{"leads":1,"lead_submissions":1,"contacts":1,"channel_messages":1}'::jsonb,'the purge records counts only');

-- Erase one person who belongs to a customer with an issued invoice.
set local role authenticated;
select is(public.erase_person(pg_temp.pd(10),'contact',pg_temp.pd(203)),
  '{"records":5,"keptAccountingRecords":true}'::jsonb,'erasing a contact reports the record count');
select throws_ok($$select public.erase_person(pg_temp.pd(10),'contact',pg_temp.pd(205))$$,'P0002',null,'another workspace''s person is not erased');
reset role;
select ok((select name='Erased person' and email is null and phone is null and role is null and anonymised_at is not null
  from public.contacts where id=pg_temp.pd(203)),'the contact loses its personal fields');
select ok((select display_name='' and email is null and phone is null and user_id like 'erased:%' and conversation_id like 'erased:%'
  from public.inbox_identities where id=pg_temp.pd(521)),'the channel identity is cleared');
select is((select count(*) from public.inbox_messages where identity_id=pg_temp.pd(521) and body<>''),0::bigint,'the channel messages are cleared');
select is((select count(*) from public.inbox_notes where thread_id=pg_temp.pd(511)),0::bigint,'the conversation notes are removed');
select is((select title from public.inbox_threads where id=pg_temp.pd(511)),'Erased person','the conversation title is cleared');
select ok((select status<>'draft' and issued_snapshot_id is not null and amount_satang=80000 from public.invoices where id=pg_temp.pd(601)),'the issued invoice is kept');
select ok((select name='Example Trading Co., Ltd.' and tax_id='xxxxxxxxxx001' and billing_address='99 Example Road'
  from public.clients where id=pg_temp.pd(103)),'the invoice customer details are kept');

-- Erase the whole customer record: required fields stay, the rest goes.
set local role authenticated;
select is(public.erase_person(pg_temp.pd(10),'client',pg_temp.pd(103)),
  '{"records":1,"keptAccountingRecords":true}'::jsonb,'erasing an invoiced customer keeps its documents');
select is(public.erase_person(pg_temp.pd(10),'client',pg_temp.pd(102))->>'keptAccountingRecords','false','a lead has nothing to keep');
select is(public.erase_person(pg_temp.pd(10),'client',pg_temp.pd(102))->>'records','0','erasing twice changes nothing');
reset role;
select ok((select name='Example Trading Co., Ltd.' and tax_id='xxxxxxxxxx001' and billing_address='99 Example Road'
  and notes is null and anonymised_at is not null from public.clients where id=pg_temp.pd(103)),'the invoiced customer keeps required fields and loses notes');
select is((select legacy from public.protected_tax_ids where source='client' and record_id=pg_temp.pd(103)),'0105500000001','the invoiced customer keeps its protected tax ID');
select is((select count(*) from public.invoices where id=pg_temp.pd(601) and issued_snapshot_id is not null),1::bigint,'the issued invoice is still kept');
select ok((select name='Erased person' and notes is null from public.clients where id=pg_temp.pd(102)),'the lead is anonymised on request');
select ok((select name='Erased person' and email is null from public.contacts where id=pg_temp.pd(202)),'the lead contact is anonymised on request');

-- The erasure log holds actor, time and counts, and none of the erased values.
select is((select count(*) from pg_temp.pd_audit('erased')),4::bigint,'each erasure is logged');
select is((select count(*) from pg_temp.pd_audit('erased') where actor_id=pg_temp.pd(1) and created_at is not null
  and (meta->>'records') ~ '^[0-9]+$' and meta ? 'kind' and meta ? 'keptAccountingRecords'),4::bigint,'each entry has actor, time and record count');
select is((select count(*) from public.audit_log where org_id=pg_temp.pd(10) and entity='privacy_personal_data'
  and (summary||meta::text) ~* 'malee|suda|somchai|wichai|example\.invalid|080000000|synthetic'),0::bigint,'no erased value is stored in the log');
set local role authenticated;
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.pd(10),pg_temp.pd(1),'privacy_personal_data','erased','forged')$$,
  '42501',null,'a session cannot forge an erasure entry');
reset role;

-- Scheduled path: service role only, dry run available.
insert into public.clients(id,org_id,name,created_at,updated_at) values
  (pg_temp.pd(106),pg_temp.pd(10),'Wichai Example',now()-interval '400 days',now()-interval '400 days');
insert into public.deals(id,org_id,client_id,title,stage,created_at,updated_at) values
  (pg_temp.pd(306),pg_temp.pd(10),pg_temp.pd(106),'Web form: Wichai Example','lead',now()-interval '400 days',now()-interval '400 days');
select set_config('request.jwt.claims','{"role":"service_role"}',true);
select throws_ok($$select public.purge_personal_data(200,false)$$,'42501',null,'the scheduled purge needs the service role');
set local role service_role;
select throws_ok($$select public.purge_personal_data(0,false)$$,'22023',null,'the batch size is bounded');
select is(public.purge_personal_data(200,true),
  '{"dryRun":true,"leads":1,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0,"clinical_records":0}'::jsonb,'the scheduled dry run reports what is due');
reset role;
select is((select name from public.clients where id=pg_temp.pd(106)),'Wichai Example','the scheduled dry run changes nothing');
set local role service_role;
select is(public.purge_personal_data(200,false),
  '{"dryRun":false,"leads":1,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0,"clinical_records":0}'::jsonb,'the scheduled run anonymises the expired lead');
reset role;
select is((select name from public.clients where id=pg_temp.pd(106)),'Erased person','the scheduled run changed the lead');
select is((select name from public.clients where id=pg_temp.pd(105)),'Anan Example','a workspace without settings is never purged');
select is((select count(*) from pg_temp.pd_audit('retention_purged') where actor_id is null),1::bigint,'the scheduled purge is logged without a user');

select set_config('request.jwt.claims', json_build_object('sub', pg_temp.pd(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);
set local role authenticated;
update public.clients set name='Suda Example', notes='Synthetic restored note', portal_enabled=true where id=pg_temp.pd(102);
update public.contacts set name='Suda Example', email='suda@example.invalid', phone='0800000002' where id=pg_temp.pd(202);
select ok((public.erase_person(pg_temp.pd(10),'client',pg_temp.pd(102))->>'records')::integer>0,'erasing again removes reintroduced personal fields');
reset role;
select ok((select name='Erased person' and notes is null and not portal_enabled from public.clients where id=pg_temp.pd(102)),'reintroduced customer fields are cleared');
select ok((select name='Erased person' and email is null and phone is null from public.contacts where id=pg_temp.pd(202)),'reintroduced contact fields are cleared');
update public.inbox_threads set title='Malee Example' where id=pg_temp.pd(511);
update public.inbox_identities set display_name='Malee Example', email='malee@example.invalid', conversation_id='synthetic-returned' where id=pg_temp.pd(521);
update public.inbox_messages set body='Synthetic returned message' where id=pg_temp.pd(532);
insert into public.inbox_notes(org_id,thread_id,body,created_by) values (pg_temp.pd(10),pg_temp.pd(511),'Synthetic returned note',pg_temp.pd(1));
set local role authenticated;
select is(public.erase_person(pg_temp.pd(10),'contact',pg_temp.pd(203))->>'records','4','an erased contact still clears and counts new conversation data');
select is(public.erase_person(pg_temp.pd(10),'contact',pg_temp.pd(203))->>'records','0','unchanged contact erasure is idempotent');
select is(public.erase_person(pg_temp.pd(10),'client',pg_temp.pd(102))->>'records','0','unchanged customer erasure is idempotent');
reset role;
select ok((select display_name='' and email is null and conversation_id='erased:'||id::text from public.inbox_identities where id=pg_temp.pd(521)),'the returning identity is cleared');
select is((select body from public.inbox_messages where id=pg_temp.pd(532)),'','the returning message is cleared');
select is((select count(*) from public.inbox_notes where thread_id=pg_temp.pd(511)),0::bigint,'the returning conversation note is removed');
select is((select title from public.inbox_threads where id=pg_temp.pd(511)),'Erased person','the returning conversation title is cleared');
select is((select count(*) from public.invoices where id=pg_temp.pd(601) and issued_snapshot_id is not null),1::bigint,'repeat erasure preserves the issued invoice');
select is((select count(*) from public.audit_log where org_id=pg_temp.pd(10) and entity='privacy_personal_data'
  and (summary||meta::text) ~* 'malee|suda|somchai|wichai|example\.invalid|080000000|synthetic'),0::bigint,'repeat erasure never logs erased values');

select * from finish();
rollback;
