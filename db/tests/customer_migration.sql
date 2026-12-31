begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.mid(n int) returns uuid language sql immutable as $$
  select ('bc216000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,raw_user_meta_data) values
 (pg_temp.mid(1),'{"full_name":"Synthetic migration owner"}'),
 (pg_temp.mid(2),'{"full_name":"Synthetic migration member"}'),
 (pg_temp.mid(3),'{"full_name":"Synthetic foreign owner"}'),
 (pg_temp.mid(4),'{"full_name":"Synthetic migration admin"}');
insert into public.organizations(id,name,slug) values
 (pg_temp.mid(10),'Synthetic migration company','synthetic-migration-216'),
 (pg_temp.mid(20),'Synthetic foreign company','synthetic-migration-foreign-216');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.mid(10),pg_temp.mid(1),'owner'),(pg_temp.mid(10),pg_temp.mid(2),'member'),
 (pg_temp.mid(20),pg_temp.mid(3),'owner'),(pg_temp.mid(10),pg_temp.mid(4),'admin');
insert into public.clients(id,org_id,name) values(pg_temp.mid(30),pg_temp.mid(10),'Synthetic preexisting customer');
create function pg_temp.payload() returns jsonb language sql as $$
 select '{"source":"synthetic-v1","profile":{"headers":["customer_id","customer_name","tax_id","address"],"mapping":{"source_key":0,"name":1,"tax_id":2,"billing_address":3}},"rows":[
 {"row":2,"source_key":"FAKE-001","name":"Synthetic Lotus Shop","tax_id":"1234567890123","billing_address":"Sample Road 1"},
 {"row":3,"source_key":"FAKE-002","name":"Synthetic River Shop","tax_id":null,"billing_address":"Sample Road 2"}]}'::jsonb;
$$;
create function pg_temp.command(cmd text,data jsonb default '{}') returns jsonb language sql as $$
 select public.customer_migration(pg_temp.mid(10),cmd,data);
$$;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(1),'role','authenticated','aal','aal2')::text,true);
set local role authenticated;
select is(pg_temp.command('preview',pg_temp.payload())->'errors','[]'::jsonb,'valid fake rows pass real transactional preview');
select is((select count(*)::int from public.clients where org_id=pg_temp.mid(10)),1,'dry-run rolls back all inserted customers');
select is((select count(*)::int from public.customer_migration_batches),0,'preview persists no mapping or customer data');
select is(pg_temp.command('preview',jsonb_set(pg_temp.payload(),'{rows,1,name}','""'))->'errors'->0->>'row','3','broken row is numbered');
select alike(pg_temp.command('preview',jsonb_set(pg_temp.payload(),'{rows,1,name}','""'))->'errors'->0->>'message','%name is required%','broken row has a clear reason');
select is(pg_temp.command('preview',jsonb_set(pg_temp.payload(),'{rows}','[null]'))->'errors'->0->>'row','2','scalar rows are rejected without crashing preview');
select is((pg_temp.command('preview',pg_temp.payload())->>'before')::int,1,'preview reports baseline');
select is((pg_temp.command('preview',pg_temp.payload())->>'after')::int,3,'preview reports projected customer count');
select set_config('test.migration_batch',pg_temp.command('approve',pg_temp.payload())->>'id',true);
select is((select count(*)::int from public.clients where org_id=pg_temp.mid(10)),1,'approval saves no ERP customer');
select is(pg_temp.command('approve',pg_temp.payload())->>'id',current_setting('test.migration_batch'),'repeated approval reuses batch');
select is((select count(*)::int from public.customer_migration_batches),1,'one approved profile retained');
select is((pg_temp.command('import',jsonb_build_object('id',current_setting('test.migration_batch')))->>'inserted')::int,2,'approved batch inserts customers');
select is((pg_temp.command('import',jsonb_build_object('id',current_setting('test.migration_batch')))->>'inserted')::int,0,'retry creates no duplicates');
select is((select count(*)::int from public.clients where org_id=pg_temp.mid(10)),3,'exact customer count after retries');
select is((pg_temp.command('report',jsonb_build_object('id',current_setting('test.migration_batch')))->>'differences')::int,0,'persisted customers reconcile with source rows');
select is((select count(*)::int from public.audit_log where org_id=pg_temp.mid(10) and entity='customer_migration'),2,'approval and import audit once');
select is((pg_temp.command('preview',pg_temp.payload())->>'duplicates')::int,2,'preview identifies existing source rows');
select alike(pg_temp.command('preview',jsonb_set(pg_temp.payload(),'{rows,0,name}','"Changed source"'))->'errors'->0->>'message','%different values%','changed source identity is a conflict');
select is(pg_temp.command('preview',jsonb_set(pg_temp.payload(),'{rows,1,source_key}','"FAKE-001"'))->'errors'->0->>'message','Source key is repeated in this file.','duplicate source keys rejected');
select throws_ok($$select pg_temp.command('import',jsonb_build_object('id',pg_temp.mid(999)))$$,'P0001','Migration batch not found','unapproved identity cannot import');
select ok(not has_table_privilege('authenticated','public.customer_migration_batches','INSERT,UPDATE,DELETE'),'approval cannot be bypassed with raw writes');
select ok(not has_table_privilege('authenticated','public.customer_migration_records','INSERT,UPDATE,DELETE'),'source tracking cannot be forged');
select ok(not has_table_privilege('service_role','public.customer_migration_batches','INSERT,UPDATE,DELETE'),'machine API cannot forge human approvals');
select ok(not has_table_privilege('service_role','public.customer_migration_records','INSERT,UPDATE,DELETE'),'machine API cannot forge source tracking');
select ok(not has_function_privilege('anon','public.customer_migration(uuid,text,jsonb)','EXECUTE'),'anonymous RPC denied');
select ok(not has_function_privilege('service_role','public.customer_migration(uuid,text,jsonb)','EXECUTE'),'service role cannot invoke approval');

-- An overlapping delta skips existing source keys but protects shared batch ownership.
select set_config('test.overlap',pg_temp.command('approve',jsonb_set(pg_temp.payload(),'{profile,label}','"Synthetic delta"'))->>'id',true);
select is((pg_temp.command('import',jsonb_build_object('id',current_setting('test.overlap')))->>'inserted')::int,0,'overlapping batch creates no duplicate customers');
select throws_ok($$select pg_temp.command('rollback',jsonb_build_object('id',current_setting('test.migration_batch')))$$,'P0001','Rollback refused: another imported batch uses this customer','shared imported customers protected');
select lives_ok($$select pg_temp.command('rollback',jsonb_build_object('id',current_setting('test.overlap')))$$,'rollback of overlap deletes no original customer');
select is((select count(*)::int from public.clients where org_id=pg_temp.mid(10)),3,'overlap rollback preserves original batch');

reset role;
update public.clients set notes='Synthetic later edit' where id=(select client_id from public.customer_migration_records where source_key='FAKE-001' and org_id=pg_temp.mid(10));
set local role authenticated;
select is((pg_temp.command('report',jsonb_build_object('id',current_setting('test.migration_batch')))->>'differences')::int,0,'reconciliation compares migrated fields, not unrelated notes');
select throws_ok($$select pg_temp.command('rollback',jsonb_build_object('id',current_setting('test.migration_batch')))$$,'P0001','Rollback refused: imported customer changed or is missing','any later customer edit blocks destructive rollback');
reset role;
update public.clients c set notes=null where id=(select client_id from public.customer_migration_records where source_key='FAKE-001' and org_id=pg_temp.mid(10));
-- Restore the complete original synthetic snapshot after exercising the edit guard.
update public.clients c set updated_at=(r.snapshot->>'updated_at')::timestamptz from public.customer_migration_records r where c.id=r.client_id and r.org_id=pg_temp.mid(10);
-- Timestamp trigger uses transaction time, equal to the original snapshot in this test.
insert into public.contacts(org_id,client_id,name) select org_id,client_id,'Synthetic later contact' from public.customer_migration_records where org_id=pg_temp.mid(10) and source_key='FAKE-001';
set local role authenticated;
select throws_ok($$select pg_temp.command('rollback',jsonb_build_object('id',current_setting('test.migration_batch')))$$,'P0001','Rollback refused: imported customer has dependent records','cascade dependents protected');
reset role;
delete from public.contacts where org_id=pg_temp.mid(10);
insert into public.record_notes(org_id,record_type,record_id,body,author) select org_id,'client',client_id,'Synthetic later note',pg_temp.mid(1) from public.customer_migration_records where org_id=pg_temp.mid(10) and source_key='FAKE-001';
set local role authenticated;
select throws_ok($$select pg_temp.command('rollback',jsonb_build_object('id',current_setting('test.migration_batch')))$$,'P0001','Rollback refused: imported customer has dependent records','polymorphic notes protected');
reset role;
delete from public.record_notes where org_id=pg_temp.mid(10);
update public.clients set name='Synthetic changed name' where id=(select client_id from public.customer_migration_records where source_key='FAKE-001' and org_id=pg_temp.mid(10));
set local role authenticated;
select is((pg_temp.command('report',jsonb_build_object('id',current_setting('test.migration_batch')))->>'differences')::int,1,'reconciliation identifies a changed persisted customer');
select alike(pg_temp.command('preview',pg_temp.payload())->'errors'->0->>'message','%changed or is missing%','retry refuses edited destination');
reset role;
update public.clients c set name=r.snapshot->>'name' from public.customer_migration_records r where c.id=r.client_id and r.org_id=pg_temp.mid(10);
set local role authenticated;
select is((pg_temp.command('rollback',jsonb_build_object('id',current_setting('test.migration_batch')))->>'removed')::int,2,'rollback removes only owned unchanged customers');
select is((select count(*)::int from public.clients where org_id=pg_temp.mid(10)),1,'rollback restores exact prior customer count');
select is((select count(*)::int from public.customer_migration_records),0,'rollback releases source identities');
select is((pg_temp.command('rollback',jsonb_build_object('id',current_setting('test.migration_batch')))->>'removed')::int,0,'rollback retries are idempotent');
select throws_ok($$select pg_temp.command('import',jsonb_build_object('id',current_setting('test.migration_batch')))$$,'P0001','Reverted batches cannot be imported; approve a new source version','reverted approval cannot be replayed');
select is((select count(*)::int from public.customer_migration_batches where state='reverted'),2,'batch audit history retained');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(2),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select pg_temp.command('approve',pg_temp.payload())$$,'42501','Module action permission required','member cannot approve');
select is((select count(*)::int from public.customer_migration_batches),0,'member cannot read mapping profiles');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(3),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select pg_temp.command('list')$$,'42501','Owner/admin import access required','foreign owner cannot read workspace batches');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(1),'role','authenticated','aal','unknown')::text,true);
select throws_matching($$select pg_temp.command('approve',pg_temp.payload())$$,'^(Owner/admin import access required|Module action permission required)$','unknown assurance cannot approve');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(4),'role','authenticated','aal','aal2')::text,true);
select lives_ok($$select pg_temp.command('preview',pg_temp.payload())$$,'admin can preview');
select * from finish();
rollback;
