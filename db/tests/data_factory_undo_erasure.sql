-- #796 Data Factory edge cases: undoing a run of an approved, unimported batch blocks its import, and
-- erasing a person erases them from imported chat exports. Fictional people and companies only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.did(n int) returns uuid language sql immutable as $$
  select ('df796000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) values(pg_temp.did(1)),(pg_temp.did(2));
insert into public.organizations(id,name,slug) values
 (pg_temp.did(10),'Synthetic undo company','synthetic-factory-796'),(pg_temp.did(20),'Synthetic other company','synthetic-factory-other-796');
insert into public.memberships(org_id,user_id,role) values(pg_temp.did(10),pg_temp.did(1),'owner'),(pg_temp.did(20),pg_temp.did(2),'owner');
create function pg_temp.as_user(n int) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.did(n),'role','authenticated','aal','aal2')::text,true);
$$;
create function pg_temp.df(cmd text,data jsonb default '{}',org int default 10) returns jsonb language sql as $$
  select public.data_factory(pg_temp.did(org),cmd,data);
$$;
create function pg_temp.chat(name text,rows jsonb) returns jsonb language sql as $$
  select jsonb_build_object('dataset','chat_message','parser','chat_json',
    'file',jsonb_build_object('name',name,'sha256',encode(sha256(convert_to(name,'UTF8')),'hex'),'bytes',512),'rows',rows);
$$;
create function pg_temp.message(n int,key text,author text,body text) returns jsonb language sql as $$
  select jsonb_build_object('row',n,'key',key,'raw',jsonb_build_object('time','2026-10-01T03:00:00Z','from',jsonb_build_object('name',author),'text',body),
    'cleaned',jsonb_build_object('sent_at','2026-10-01T03:00:00Z','author',author,'text',body),'issues','[]'::jsonb);
$$;
create function pg_temp.line(run text,n int) returns jsonb language sql stable as $$
  select e from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e where r.id=run::uuid and (e->>'row')::int=n;
$$;
create function pg_temp.vendors() returns jsonb language sql as $$
  select jsonb_build_object('dataset','vendor','parser','csv',
    'file',jsonb_build_object('name','synthetic-vendors-796.csv','sha256',repeat('b',64),'bytes',120),
    'rows','[{"row":2,"raw":["V-796","Synthetic Undo Supply","30"]}]'::jsonb,
    'approve',jsonb_build_object('source','synthetic-factory-796','profile','{"headers":["id","name","terms"],"mapping":{},"options":{"amount_unit":"baht","as_of":null}}'::jsonb,
      'rows','[{"row":2,"source_key":"V-796","name":"Synthetic Undo Supply","tax_id":null,"email":null,"phone":null,"address":null,"payment_terms_days":30}]'::jsonb));
$$;

select ok(not has_function_privilege('authenticated',f,'EXECUTE'),f||' is not callable directly') from unnest(array[
  'private.erase_data_factory_chat(uuid,text[])','private.person_identifiers(uuid,text,uuid)','private.data_factory_row_mentions(jsonb,text[],text[])']) f;

select pg_temp.as_user(1);
set local role authenticated;

-- 1. Undo of a run whose batch is approved but not imported
select is(pg_temp.df('record',pg_temp.vendors())->>'state','approved','the spreadsheet run approves its batch');
select set_config('test.run',(select id::text from public.data_factory_runs where dataset='vendor'),true);
select set_config('test.batch',(select batch_id::text from public.data_factory_runs where dataset='vendor'),true);
select is(pg_temp.df('undo',jsonb_build_object('id',current_setting('test.run')))->'undo'->'batch',jsonb_build_object('id',current_setting('test.batch'),'state','reverted','removed',0),
  'undo reports the approved batch as reverted');
select is((select state||' '||(reverted_by=pg_temp.did(1))::text||' '||(reverted_at is not null)::text from public.migration_batches where id=current_setting('test.batch')::uuid),
  'reverted true true','the approved batch is reverted with its run');
select throws_ok(format('select public.data_migration(%L,''vendor'',''import'',jsonb_build_object(''id'',%L))',pg_temp.did(10),current_setting('test.batch')),
  'P0001','Reverted batches cannot be imported; approve a new source version','a later import of the undone batch is refused');
select is((select count(*)::int from public.vendors where org_id=pg_temp.did(10)),0,'nothing reached the ERP');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.run')))->'run'->>'status','reverted','the run shows as reverted');
select ok(exists(select 1 from jsonb_array_elements(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.run')))->'undo_log') e where e->>'action'='migration_reverted'),
  'the undo log shows the batch reverted');
select is(pg_temp.df('undo',jsonb_build_object('id',current_setting('test.run')))->>'state','reverted','undo stays idempotent');

-- 2. Erasure reaches imported chat exports
reset role;
insert into public.clients(id,org_id,name) values(pg_temp.did(30),pg_temp.did(10),'Synthetic Somchai Example'),(pg_temp.did(31),pg_temp.did(10),'Synthetic Kept Customer');
insert into public.contacts(id,org_id,client_id,name,email,phone) values
  (pg_temp.did(40),pg_temp.did(10),pg_temp.did(30),'Malee Example','malee@example.invalid','081-234-5678'),
  (pg_temp.did(41),pg_temp.did(10),pg_temp.did(30),'Al',null,null),
  (pg_temp.did(42),pg_temp.did(10),pg_temp.did(31),'Narin Example','narin@example.invalid',null);
insert into public.inbox_connections(id,org_id,channel) values(pg_temp.did(50),pg_temp.did(10),'line');
insert into public.inbox_threads(id,org_id,title,contact_id) values(pg_temp.did(51),pg_temp.did(10),'Synthetic LINE thread',pg_temp.did(40));
insert into public.inbox_identities(org_id,connection_id,thread_id,user_id,conversation_id,display_name)
  values(pg_temp.did(10),pg_temp.did(50),pg_temp.did(51),'synthetic-line-user','synthetic-line-chat','Malee LINE Shop');
set local role authenticated;
select is(pg_temp.df('record',pg_temp.chat('synthetic-erase-1.json',jsonb_build_array(
  pg_temp.message(1,'e-1','Malee Example','Five boxes please'),
  pg_temp.message(2,'e-2','Synthetic Shop','Call back on 0812345678'),
  pg_temp.message(3,'e-3','Synthetic Shop','Receipt sent to MALEE@example.invalid'),
  pg_temp.message(4,'e-4','Synthetic Shop','Order ready for Synthetic Kept Customer'),
  pg_temp.message(5,'e-5','Malee LINE Shop','Thank you'),
  pg_temp.message(6,'e-6','Synthetic Shop','Also delivered to the warehouse'),
  pg_temp.message(7,'e-7','Synthetic Shop','Invoice for synthetic somchai example is ready'))))->'counts'->>'cleaned','7','the chat export is imported');
select set_config('test.chat',(select id::text from public.data_factory_runs where file_name='synthetic-erase-1.json'),true);
select is(pg_temp.df('record',pg_temp.chat('synthetic-erase-2.json',jsonb_build_array(
  pg_temp.message(1,'n-1','Narin Example','A message from another customer'))))->'counts'->>'cleaned','1','a second export names another person');
select set_config('test.other',(select id::text from public.data_factory_runs where file_name='synthetic-erase-2.json'),true);
select pg_temp.as_user(2);
select is(pg_temp.df('record',pg_temp.chat('synthetic-erase-other.json',jsonb_build_array(pg_temp.message(1,'o-1','Malee Example','Another workspace')))
  ,20)->'counts'->>'cleaned','1','another workspace imports a message with the same name');
select pg_temp.as_user(1);

select ok((public.erase_person(pg_temp.did(10),'client',pg_temp.did(30))->>'records')::int>=5,'erasing the customer counts the erased chat rows');
select is((select array_agg((e->>'row')::int order by (e->>'row')::int) from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
  where r.id=current_setting('test.chat')::uuid and e->>'erased'='true'),array[1,2,3,5,7],
  'messages by or about the person are erased: name, phone digits, e-mail in any case, inbox display name and customer name');
select is(pg_temp.line(current_setting('test.chat'),1),
  '{"row":1,"key":"e-1","raw":null,"cleaned":null,"modeled":null,"issues":["Erased at a person''s request."],"erased":true}'::jsonb,'an erased row keeps only its row number and key');
select is(pg_temp.line(current_setting('test.chat'),4)->'cleaned'->>'text','Order ready for Synthetic Kept Customer','a message about someone else is kept');
select is(pg_temp.line(current_setting('test.chat'),6)->'cleaned'->>'text','Also delivered to the warehouse','an identifier shorter than three characters erases nothing');
select is((select counts->>'erased' from public.data_factory_runs where id=current_setting('test.chat')::uuid),'5','the run counts its erased rows');
select is((select rows from public.data_factory_runs where id=current_setting('test.other')::uuid)->0->'cleaned'->>'author','Narin Example','another customer''s export is untouched');
select is(position('Malee' in (select rows::text from public.data_factory_runs where id=current_setting('test.chat')::uuid)),0,'no trace of the name stays in the run');
select is((select count(*)::int from jsonb_array_elements(pg_temp.df('dataset',jsonb_build_object('include_pii',true))->'rows') r where r->>'run'=current_setting('test.chat')),2,
  'erased rows leave the dataset');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat')))->'rows'->0->'raw','null'::jsonb,'lineage shows no raw message for an erased row');
select pg_temp.as_user(2);
select is((select rows->0->'cleaned'->>'author' from public.data_factory_runs where file_name='synthetic-erase-other.json'),'Malee Example','another workspace is not searched');
select pg_temp.as_user(1);

-- The same export cannot bring an erased message back, even after its run is undone
select is(pg_temp.df('record',pg_temp.chat('synthetic-erase-again.json',jsonb_build_array(
  pg_temp.message(1,'e-1','Malee Example','Five boxes please'),pg_temp.message(4,'e-4','Synthetic Shop','Order ready for Synthetic Kept Customer'))))->'counts',
  '{"raw":2,"cleaned":0,"rejected":0,"duplicates":2}'::jsonb,'a re-import imports neither the erased nor the kept message again');
select ok((select e->'issues'->>0 from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
  where r.file_name='synthetic-erase-again.json' and (e->>'row')::int=1) like 'Erased at a person''s request in run %, row 1; not imported again.','the erased key is named as erased');
select is((select e->'raw' from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
  where r.file_name='synthetic-erase-again.json' and (e->>'row')::int=1),'null'::jsonb,'the re-imported copy of an erased message keeps no raw message');
select is((select e->'raw'->>'text' from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
  where r.file_name='synthetic-erase-again.json' and (e->>'row')::int=4),'Order ready for Synthetic Kept Customer','an ordinary duplicate keeps its raw message');
select pg_temp.df('undo',jsonb_build_object('id',current_setting('test.chat')));
select is(pg_temp.df('record',pg_temp.chat('synthetic-erase-third.json',jsonb_build_array(
  pg_temp.message(1,'e-1','Malee Example','Five boxes please'),pg_temp.message(4,'e-4','Synthetic Shop','Order ready for Synthetic Kept Customer'))))->'counts',
  '{"raw":2,"cleaned":1,"rejected":0,"duplicates":1}'::jsonb,'after undo the kept message frees its key, the erased one does not');

-- Erasing a contact, and a repeated erasure
select is(pg_temp.df('record',pg_temp.chat('synthetic-erase-contact.json',jsonb_build_array(
  pg_temp.message(1,'c-1','Narin Example','Please call me'),pg_temp.message(2,'c-2','Synthetic Shop','Quote sent to narin@example.invalid'))))->'counts'->>'cleaned','2','an export names the contact');
select ok((public.erase_person(pg_temp.did(10),'contact',pg_temp.did(42))->>'records')::int>=3,'erasing a contact counts its erased chat rows');
select is((select count(*)::int from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e where r.file_name in ('synthetic-erase-contact.json','synthetic-erase-2.json') and e->>'erased'='true'),3,
  'the contact is erased from every export');
select is((select sum((counts->>'erased')::int)::int from public.data_factory_runs where org_id=pg_temp.did(10) and dataset='chat_message'),8,'erased counts add up across runs');
select is((public.erase_person(pg_temp.did(10),'contact',pg_temp.did(42))->>'records')::int,0,'a repeated erasure changes nothing');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.did(10) and action='erased' and entity_id=pg_temp.did(42)),'the erasure is audited');

reset role;
select * from finish();
rollback;
