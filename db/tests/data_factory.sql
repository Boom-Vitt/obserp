begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
-- Fictional companies only: the #750 Data Factory lineage store on the #216 import pipeline.
create function pg_temp.did(n int) returns uuid language sql immutable as $$
  select ('df750000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,raw_user_meta_data) values
 (pg_temp.did(1),'{"full_name":"Synthetic factory owner"}'),
 (pg_temp.did(2),'{"full_name":"Synthetic factory member"}'),
 (pg_temp.did(3),'{"full_name":"Synthetic factory accountant"}'),
 (pg_temp.did(4),'{"full_name":"Synthetic factory admin"}'),
 (pg_temp.did(5),'{"full_name":"Synthetic factory sales"}'),
 (pg_temp.did(6),'{"full_name":"Synthetic other owner"}');
insert into public.organizations(id,name,slug) values
 (pg_temp.did(10),'Synthetic factory company','synthetic-factory-750'),
 (pg_temp.did(20),'Synthetic other company','synthetic-factory-other-750');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.did(10),pg_temp.did(1),'owner'),(pg_temp.did(10),pg_temp.did(2),'member'),
 (pg_temp.did(10),pg_temp.did(3),'accountant'),(pg_temp.did(10),pg_temp.did(4),'admin'),
 (pg_temp.did(10),pg_temp.did(5),'member'),(pg_temp.did(20),pg_temp.did(6),'owner');
-- The sales role has no import module.
delete from public.user_roles where org_id=pg_temp.did(10) and user_id=pg_temp.did(5);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.did(10),pg_temp.did(5),'sales');
-- Import belongs to the accountant job role, not the base member role (item 184); user 2 stays a member, not staff.
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.did(10),pg_temp.did(2),'accountant');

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
create function pg_temp.message(n int,key text,sent text,author text,body text) returns jsonb language sql as $$
  select jsonb_build_object('row',n,'key',key,'raw',jsonb_build_object('time',sent,'from',author,'text',body),
    'cleaned',jsonb_build_object('sent_at',sent,'author',author,'text',body),'issues','[]'::jsonb);
$$;
create function pg_temp.pick(result jsonb,run text,n int) returns jsonb language sql as $$
  select r from jsonb_array_elements(result->'rows') r where r->>'run'=run and (r->>'row')::int=n;
$$;
create function pg_temp.vendors() returns jsonb language sql as $$
  select jsonb_build_object('dataset','vendor','parser','csv',
    'file',jsonb_build_object('name','synthetic-vendors.csv','sha256',repeat('a',64),'bytes',180),
    'rows','[{"row":2,"raw":["V-001","Synthetic Paper Supply","paper@example.invalid","30"]},
             {"row":3,"raw":["V-002","Synthetic Ink Works","","45"]}]'::jsonb,
    'approve',jsonb_build_object('source','synthetic-factory','profile','{"headers":["id","name","email","terms"],"mapping":{},"options":{"amount_unit":"baht","as_of":null}}'::jsonb,
      'rows','[{"row":2,"source_key":"V-001","name":"Synthetic Paper Supply","tax_id":null,"email":"paper@example.invalid","phone":null,"address":null,"payment_terms_days":30},
               {"row":3,"source_key":"V-002","name":"Synthetic Ink Works","tax_id":null,"email":null,"phone":null,"address":null,"payment_terms_days":45}]'::jsonb));
$$;

-- Boundaries
select ok(not has_table_privilege('authenticated','public.data_factory_runs','INSERT,UPDATE,DELETE'),'lineage cannot be forged with raw writes');
select ok(not has_table_privilege('service_role','public.data_factory_runs','INSERT,UPDATE,DELETE'),'machine API cannot write lineage');
select ok(not has_function_privilege('anon','public.data_factory(uuid,text,jsonb)','EXECUTE'),'anonymous RPC denied');
select ok(not has_function_privilege('service_role','public.data_factory(uuid,text,jsonb)','EXECUTE'),'service role cannot run Data Factory commands');
select ok(not has_function_privilege('authenticated','private.data_factory_rows(uuid,uuid[],boolean,integer)','EXECUTE'),'dataset helper is not callable directly');
select ok(exists(select 1 from pg_catalog.pg_trigger where tgrelid='public.data_factory_runs'::regclass and tgname='guard_module_action'),'module action guard is installed');
select ok(exists(select 1 from pg_catalog.pg_policy where polrelid='public.data_factory_runs'::regclass and polname='workspace_sso_session'),'workspace SSO policy is installed');
select is((select count(*)::int from information_schema.columns c left join public.privacy_classification p on p.table_name=c.table_name and p.column_name=c.column_name
  where c.table_schema='public' and c.table_name='data_factory_runs' and p.table_name is null),0,'every column is classified');
select is((select classification from public.privacy_classification where table_name='data_factory_runs' and column_name='rows'),'sensitive','raw rows are sensitive');

select pg_temp.as_user(1);
set local role authenticated;

-- Chat export: raw, cleaned and modeled layers, rejected rows and row lineage.
select is(pg_temp.df('record',pg_temp.chat('synthetic-chat-1.json',jsonb_build_array(
  pg_temp.message(1,'k-1','2026-10-01T23:30:00Z','Synthetic A','Order five boxes'),
  pg_temp.message(2,'k-2','2026-10-02T02:00:00Z','Synthetic B','Delivered'),
  jsonb_build_object('row',3,'raw',jsonb_build_object('time','soon'),'cleaned',null,'issues',jsonb_build_array('Time is not a date.')))))->'counts',
  '{"raw":3,"cleaned":2,"rejected":1,"duplicates":0}'::jsonb,'chat run counts raw, cleaned and rejected rows');
select set_config('test.chat1',(select id::text from public.data_factory_runs where file_name='synthetic-chat-1.json'),true);
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat1')))->'rows'->0->'modeled',
  '{"on":"2026-10-02","segment":"Synthetic A"}'::jsonb,'modeled date is the Bangkok date of the message time');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat1')))->'rows'->2->'raw','{"time":"soon"}'::jsonb,'rejected row keeps its raw layer');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat1')))->'rows'->2->'cleaned','null'::jsonb,'rejected row has no cleaned layer');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat1')))->'undo_log'->0->>'action','data_factory_recorded','record is in the undo log');
select is((pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat1'),'row',3,'limit',2))->>'offset')::int,2,'a cited row opens the page that holds it');

-- Dedupe by source key across runs and within a file.
select is(pg_temp.df('record',pg_temp.chat('synthetic-chat-2.json',jsonb_build_array(
  pg_temp.message(1,'k-2','2026-10-02T02:00:00Z','Synthetic B','Delivered'),
  pg_temp.message(2,'k-3','2026-10-03T02:00:00Z','Synthetic B','Invoice sent'),
  pg_temp.message(3,'k-3','2026-10-03T02:00:00Z','Synthetic B','Invoice sent'))))->'counts',
  '{"raw":3,"cleaned":1,"rejected":0,"duplicates":2}'::jsonb,'a key already imported or repeated in the file is not imported again');
select set_config('test.chat2',(select id::text from public.data_factory_runs where file_name='synthetic-chat-2.json'),true);
select ok(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat2')))->'rows'->0->'issues'->>0 like 'Already imported in run %, row 2.','duplicate row cites the run and row it repeats');
select is((select array_agg(k order by k) from jsonb_array_elements_text(pg_temp.df('keys','{"dataset":"chat_message"}')) k),array['k-1','k-2','k-3'],'keys lists what is already imported');
select throws_ok($$select pg_temp.df('record',pg_temp.chat('synthetic-bad.json','[{"row":1,"key":"x","raw":{},"cleaned":{"sender":"Synthetic"},"issues":[]}]'))$$,
  'P0001','Row 1: cleaned values do not match the chat_message dataset','unknown cleaned fields are refused');
select throws_ok($$select pg_temp.df('record',pg_temp.chat('synthetic-bad.json','[{"row":1,"raw":{},"cleaned":null,"issues":[]}]'))$$,
  'P0001',null,'a rejected row needs its reason');
select throws_ok($$select pg_temp.df('record',jsonb_set(pg_temp.chat('synthetic-bad.json','[{"row":1,"raw":{},"cleaned":null,"issues":["x"]}]'),'{parser}','"ocr_review"'))$$,
  'P0001',null,'parser and dataset must agree');

-- PII tags follow public.privacy_classification at read time.
select is((select t->>'classification' from jsonb_array_elements(pg_temp.df('dataset')->'fields'->'chat_message') t where t->>'field'='author'),'personal','author is tagged from chat_messages.author_id');
select is(pg_temp.pick(pg_temp.df('dataset'),current_setting('test.chat1'),1)->'data','{}'::jsonb,'without the PII choice personal fields are dropped');
select is(pg_temp.pick(pg_temp.df('dataset',jsonb_build_object('include_pii',true)),current_setting('test.chat1'),1)->'data'->>'author','Synthetic A','owners can include personal data');
reset role;
update public.privacy_classification set classification='internal' where table_name='chat_messages' and column_name in ('created_at','body');
select pg_temp.as_user(2);
set local role authenticated;
select is(pg_temp.pick(pg_temp.df('dataset'),current_setting('test.chat1'),1)->'data','{"sent_at":"2026-10-01T23:30:00Z","text":"Order five boxes"}'::jsonb,'members get non-personal fields only');
select is(pg_temp.pick(pg_temp.df('dataset'),current_setting('test.chat1'),1)->'modeled','{"on":"2026-10-02"}'::jsonb,'modeled values taken from personal fields are dropped too');
select is((select t->>'included' from jsonb_array_elements(pg_temp.df('dataset')->'fields'->'chat_message') t where t->>'field'='author'),'false','field tags say what was left out');
select is(jsonb_array_length(pg_temp.df('dataset')->'rows'),3,'dataset holds cleaned rows of every active run');
select throws_ok($$select pg_temp.df('dataset','{"include_pii":true}')$$,'42501','Your role cannot include personal data','members cannot include personal data');
select is(jsonb_array_length(pg_temp.df('list')),2,'members with the import module list runs');
select is(pg_temp.df('list')->0->'file_name','null'::jsonb,'members do not see file names');
select throws_ok($$select pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.chat1')))$$,'42501',null,'members cannot read raw lineage');
select throws_ok($$select pg_temp.df('keys','{"dataset":"chat_message"}')$$,'42501',null,'members cannot list source keys');
select throws_ok($$select pg_temp.df('record',pg_temp.chat('synthetic-member.json','[{"row":1,"raw":{},"cleaned":null,"issues":["x"]}]'))$$,'42501',null,'members cannot record runs');
select throws_ok($$select pg_temp.df('undo',jsonb_build_object('id',current_setting('test.chat1')))$$,'42501',null,'members cannot undo runs');
select is((select count(*)::int from public.data_factory_runs),0,'members cannot read raw rows directly');
select pg_temp.df('export');
select pg_temp.as_user(5);
select throws_ok($$select pg_temp.df('list')$$,'42501','Data Factory import access required','a role without the import module is refused');
select pg_temp.as_user(6);
select throws_ok($$select pg_temp.df('list')$$,'42501','Data Factory import access required','another workspace owner cannot list runs');
select is(pg_temp.df('list','{}',20),'[]'::jsonb,'another workspace has its own empty store');
select is((select count(*)::int from public.data_factory_runs),0,'another workspace owner cannot read rows directly');
select pg_temp.as_user(1);
select is((select count(*)::int from public.data_factory_runs),2,'owners read their workspace runs');
reset role;
select is((select meta->>'include_pii' from public.audit_log where org_id=pg_temp.did(10) and action='data_factory_exported'),'false','export is audited with its PII choice');
select is((select (meta->>'rows')::int from public.audit_log where org_id=pg_temp.did(10) and action='data_factory_exported'),3,'export audit counts rows');
select pg_temp.as_user(1);
set local role authenticated;

-- Spreadsheet run: approved with its #216 batch, joins the dataset once imported, undo rolls back.
select is(pg_temp.df('record',pg_temp.vendors())->>'state','approved','recording a spreadsheet run approves its batch');
select set_config('test.vendor_run',(select id::text from public.data_factory_runs where dataset='vendor'),true);
select set_config('test.vendor_batch',(select batch_id::text from public.data_factory_runs where dataset='vendor'),true);
select is(pg_temp.df('record',pg_temp.vendors())->>'existing','true','the same approval returns the same run');
select throws_ok($$select pg_temp.df('record',jsonb_set(jsonb_set(pg_temp.vendors(),'{approve,source}','"synthetic-other"'),'{rows}','[{"row":2,"raw":["V-001"]}]'))$$,
  'P0001','The file rows do not match the approved batch rows','raw rows must be the batch rows');
select is((select count(*)::int from jsonb_array_elements(pg_temp.df('dataset')->'rows') r where r->>'dataset'='vendor'),0,'an approved batch is not in the dataset yet');
select is(public.data_migration(pg_temp.did(10),'vendor','import',jsonb_build_object('id',current_setting('test.vendor_batch')))->>'inserted','2','batch imports through #216');
select is((select count(*)::int from jsonb_array_elements(pg_temp.df('dataset')->'rows') r where r->>'dataset'='vendor'),2,'imported batch rows join the dataset');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.vendor_run')))->'rows'->0->'raw','["V-001", "Synthetic Paper Supply", "paper@example.invalid", "30"]'::jsonb,'row lineage keeps the verbatim cells');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.vendor_run')))->'rows'->0->'cleaned'->>'name','Synthetic Paper Supply','cleaned layer is the batch row');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.vendor_run')))->'rows'->0->'target'->>'id',
  (select v.id::text from public.vendors v where v.org_id=pg_temp.did(10) and v.name='Synthetic Paper Supply'),'row lineage reaches the ERP record');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.vendor_run')))->'rows'->1->'modeled','{"ref":"V-002","segment":"45"}'::jsonb,'modeled layer uses the dataset roles');
select is(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.vendor_run')))->'run'->>'status','imported','run status follows its batch');
reset role;
-- Test-only matrix change, rolled back with the transaction.
alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key='owner' and permission_key='import:delete';
set local role authenticated;
select throws_ok($$select pg_temp.df('undo',jsonb_build_object('id',current_setting('test.vendor_run')))$$,'42501','Module action permission required','undo follows the role matrix');
reset role;
insert into public.role_permissions(role_key,permission_key) values('owner','import:delete');
alter table public.role_permissions enable trigger guard_role_permissions;
set local role authenticated;
select is(pg_temp.df('undo',jsonb_build_object('id',current_setting('test.vendor_run')))->'undo'->'batch'->>'state','reverted','undo rolls the imported batch back');
select is((select count(*)::int from public.vendors where org_id=pg_temp.did(10)),0,'rolled back vendors are removed');
select is((select count(*)::int from jsonb_array_elements(pg_temp.df('dataset')->'rows') r where r->>'dataset'='vendor'),0,'reverted rows leave the dataset');
select is(pg_temp.df('undo',jsonb_build_object('id',current_setting('test.vendor_run')))->>'state','reverted','undo is idempotent');
select is((select array_agg(e->>'action' order by e->>'action') from jsonb_array_elements(pg_temp.df('lineage',jsonb_build_object('id',current_setting('test.vendor_run')))->'undo_log') e),
  array['data_factory_recorded','data_factory_reverted','migration_approved','migration_imported','migration_reverted'],'undo log shows the batch and run history');
select is(pg_temp.df('undo',jsonb_build_object('id',current_setting('test.chat1')))->'undo'->>'excluded_rows','2','undo of a file run excludes its rows');
select is(jsonb_array_length(pg_temp.df('dataset')->'rows'),1,'only the remaining run is in the dataset');
select is(pg_temp.df('record',pg_temp.chat('synthetic-chat-3.json',jsonb_build_array(pg_temp.message(1,'k-1','2026-10-01T23:30:00Z','Synthetic A','Order five boxes'))))->'counts'->>'cleaned','1','a reverted run frees its keys');

-- Retention erases run rows with migration evidence; metadata stays as lineage.
select public.set_personal_data_retention(pg_temp.did(10),'migration_evidence',1825);
reset role;
update public.data_factory_runs set created_at=now()-interval '1830 days' where file_name='synthetic-chat-2.json';
set local role authenticated;
select ok((public.run_personal_data_retention(pg_temp.did(10),true)->>'migration_evidence')::int>=1,'dry run counts the due run');
select is((select jsonb_array_length(rows) from public.data_factory_runs where file_name='synthetic-chat-2.json'),3,'dry run changes nothing');
select public.run_personal_data_retention(pg_temp.did(10),false);
select is((select jsonb_array_length(rows) from public.data_factory_runs where file_name='synthetic-chat-2.json'),0,'due run rows are erased');
select ok((select evidence_erased_at is not null from public.data_factory_runs where file_name='synthetic-chat-2.json'),'erasure is recorded on the run');
select is((select jsonb_array_length(rows) from public.data_factory_runs where file_name='synthetic-chat-3.json'),1,'a run within the period keeps its rows');
select * from finish();
rollback;
