-- #216 migration evidence: retention periods and subject erasure. Synthetic people only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.me(n int) returns uuid language sql immutable as $$
  select ('dc216200-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.as_user(n int) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.me(n),'role','authenticated','aal','aal2')::text,true);
$$;
insert into auth.users(id,raw_user_meta_data) values
 (pg_temp.me(1),'{"full_name":"Synthetic evidence owner"}'),(pg_temp.me(2),'{"full_name":"Synthetic evidence member"}');
insert into public.organizations(id,name,slug) values(pg_temp.me(10),'Synthetic evidence company','synthetic-evidence-216');
insert into public.memberships(org_id,user_id,role) values(pg_temp.me(10),pg_temp.me(1),'owner'),(pg_temp.me(10),pg_temp.me(2),'member');
create function pg_temp.vendors(source text,rows jsonb) returns jsonb language sql as $$
  select jsonb_build_object('source',source,'profile','{"headers":["id","name"],"mapping":{},"options":{"amount_unit":"baht","as_of":null}}'::jsonb,'rows',rows);
$$;
create function pg_temp.vendor(key text,name text) returns jsonb language sql as $$
  select jsonb_build_array(jsonb_build_object('row',2,'source_key',key,'name',name,'tax_id',null,'email','evidence@example.invalid','phone',null,'address',null,'payment_terms_days',30));
$$;

select pg_temp.as_user(1);
set local role authenticated;
-- Customers: C-001 is erased below; C-002 stays.
select set_config('test.customers',public.customer_migration(pg_temp.me(10),'approve','{"source":"synthetic-evidence","profile":{"headers":["id","name"],"mapping":{"source_key":0,"name":1,"tax_id":-1,"billing_address":-1}},"rows":[
 {"row":2,"source_key":"C-001","name":"Synthetic Erased Person","tax_id":null,"billing_address":"Sample Lane 9"},
 {"row":3,"source_key":"C-002","name":"Synthetic Kept Shop","tax_id":null,"billing_address":null}]}'::jsonb)->>'id',true);
select is((public.customer_migration(pg_temp.me(10),'import',jsonb_build_object('id',current_setting('test.customers')))->>'inserted')::int,2,'customers import');
-- Vendors: one imported, one reverted, one approved and never imported.
select set_config('test.imported',public.data_migration(pg_temp.me(10),'vendor','approve',pg_temp.vendors('synthetic-evidence',pg_temp.vendor('V-001','Synthetic Imported Vendor')))->>'id',true);
select is((public.data_migration(pg_temp.me(10),'vendor','import',jsonb_build_object('id',current_setting('test.imported')))->>'inserted')::int,1,'vendor imports');
select set_config('test.reverted',public.data_migration(pg_temp.me(10),'vendor','approve',pg_temp.vendors('synthetic-evidence-b',pg_temp.vendor('V-101','Synthetic Reverted Vendor')))->>'id',true);
select is((public.data_migration(pg_temp.me(10),'vendor','import',jsonb_build_object('id',current_setting('test.reverted')))->>'inserted')::int,1,'second vendor imports');
select is((public.data_migration(pg_temp.me(10),'vendor','rollback',jsonb_build_object('id',current_setting('test.reverted')))->>'removed')::int,1,'second vendor reverted');
select set_config('test.approved',public.data_migration(pg_temp.me(10),'vendor','approve',pg_temp.vendors('synthetic-evidence-c',pg_temp.vendor('V-201','Synthetic Unused Vendor')))->>'id',true);

-- Subject erasure
select is((public.erase_person(pg_temp.me(10),'client',(select id from public.clients where org_id=pg_temp.me(10) and name='Synthetic Erased Person'))->>'records')::int,3,
  'erasure counts the anonymised customer, its batch row and its import snapshot');
select is((select r from public.customer_migration_batches b,jsonb_array_elements(b.rows) r where b.org_id=pg_temp.me(10) and r->>'source_key'='C-001'),
  '{"row":2,"source_key":"C-001","erased":true}'::jsonb,'the legacy row keeps only its source key');
select is((select r->>'name' from public.customer_migration_batches b,jsonb_array_elements(b.rows) r where b.org_id=pg_temp.me(10) and r->>'source_key'='C-002'),
  'Synthetic Kept Shop','other customers keep their evidence');
select is((select snapshot from public.customer_migration_records where org_id=pg_temp.me(10) and source_key='C-001'),'{"erased":true}'::jsonb,'the import snapshot is erased');
select is((public.customer_migration(pg_temp.me(10),'report',jsonb_build_object('id',current_setting('test.customers')))->>'differences')::int,1,'reconciliation shows the erased row');
select throws_like($$select public.customer_migration(pg_temp.me(10),'rollback',jsonb_build_object('id',current_setting('test.customers')))$$,'%changed or is missing%','rollback cannot restore an erased person');
select is((public.erase_person(pg_temp.me(10),'client',(select id from public.clients where org_id=pg_temp.me(10) and name='Erased person'))->>'records')::int,0,'a repeated erasure changes nothing');

-- Retention
select throws_ok($$select public.set_personal_data_retention(pg_temp.me(10),'migration_evidence',0)$$,'22023',null,'period must be at least one day');
select throws_ok($$select public.set_personal_data_retention(pg_temp.me(10),'migration_evidence',1824)$$,'22023',null,'the period keeps the five-year minimum (#790)');
select lives_ok($$select public.set_personal_data_retention(pg_temp.me(10),'migration_evidence',null)$$,'no period keeps the evidence');
select lives_ok($$select public.set_personal_data_retention(pg_temp.me(10),'migration_evidence',1825)$$,'owner sets the five-year evidence period');
reset role;
select throws_ok($$update public.personal_data_retention set retain_days=30 where org_id=pg_temp.me(10) and category='migration_evidence'$$,'23514',null,
  'even a direct write keeps the five-year minimum');
set local role authenticated;
select is((public.run_personal_data_retention(pg_temp.me(10),true)->>'migration_evidence')::int,0,'recent batches are not due');
reset role;
update public.migration_batches set approved_at=now()-interval '1830 days',imported_at=case when imported_at is not null then now()-interval '1828 days' end,
  reverted_at=case when reverted_at is not null then now()-interval '1820 days' end where org_id=pg_temp.me(10);
update public.customer_migration_batches set approved_at=now()-interval '1830 days',imported_at=now()-interval '1828 days' where org_id=pg_temp.me(10);
set local role authenticated;
select is((public.run_personal_data_retention(pg_temp.me(10),true)->>'migration_evidence')::int,1,'evidence younger than five years is kept');
reset role;
update public.migration_batches set reverted_at=now()-interval '1826 days' where org_id=pg_temp.me(10) and reverted_at is not null;
set local role authenticated;
select is((public.run_personal_data_retention(pg_temp.me(10),true)->>'migration_evidence')::int,2,'dry run counts the reverted and the never-imported batch only');
select is((select count(*)::int from public.migration_batches where org_id=pg_temp.me(10)),3,'dry run changes nothing');
select is((public.run_personal_data_retention(pg_temp.me(10),false)->>'migration_evidence')::int,2,'real run erases two batches');
select is((select count(*)::int from public.migration_batches where org_id=pg_temp.me(10) and id=current_setting('test.approved')::uuid),0,'never-imported batch is deleted');
select is((select rows from public.migration_batches where id=current_setting('test.reverted')::uuid),'[]'::jsonb,'reverted batch keeps no legacy rows');
select ok((select evidence_erased_at is not null and state='reverted' from public.migration_batches where id=current_setting('test.reverted')::uuid),'reverted batch keeps its metadata');
select is(jsonb_array_length((select rows from public.migration_batches where id=current_setting('test.imported')::uuid)),1,'imported batch stays reconcilable before cutover');
select ok((select count(*)=1 from public.audit_log where org_id=pg_temp.me(10) and action='migration_retention_run' and meta->>'migration_evidence'='2'),'the real run is audited with counts');
select is((public.run_personal_data_retention(pg_temp.me(10),false)->>'migration_evidence')::int,0,'a second run finds nothing');

reset role;
insert into public.migration_cutovers(org_id,freeze_date,set_by,owner_signed_by,owner_signed_at,accountant_signed_by,accountant_signed_at,locked_at)
  values(pg_temp.me(10),'2025-12-31',pg_temp.me(1),pg_temp.me(1),now(),pg_temp.me(1),now(),now());
set local role authenticated;
select is((public.run_personal_data_retention(pg_temp.me(10),true)->>'migration_evidence')::int,2,'after cutover the imported vendor and customer batches are due');
reset role;
set local role service_role;
select is(public.purge_personal_data(200,true)->>'migration_evidence','2','the scheduled preview counts them');
select is(public.purge_personal_data(200,false)->>'migration_evidence','2','the scheduler erases them');
reset role;
select is((select rows from public.migration_batches where id=current_setting('test.imported')::uuid),'[]'::jsonb,'imported vendor rows erased');
select is((select snapshot from public.migration_records where batch_id=current_setting('test.imported')::uuid),null,'vendor import snapshot erased');
select is((select rows from public.customer_migration_batches where id=current_setting('test.customers')::uuid),'[]'::jsonb,'customer rows erased');
select is((select count(*)::int from public.customer_migration_records where org_id=pg_temp.me(10) and snapshot='{}'),2,'customer snapshots erased');
select pg_temp.as_user(1);
set local role authenticated;
select is((public.data_migration(pg_temp.me(10),'vendor','preview',pg_temp.vendors('synthetic-evidence',pg_temp.vendor('V-001','Synthetic Imported Vendor')))->>'duplicates')::int,1,
  'source identity remains, so a re-run still imports nothing twice');
select ok(not (public.data_migration(pg_temp.me(10),'vendor','list')->0 ? 'rows'),'batch list never returns legacy rows');
select pg_temp.as_user(2);
select throws_ok($$select public.set_personal_data_retention(pg_temp.me(10),'migration_evidence',1825)$$,'42501',null,'a member cannot set the period');
select * from finish();
rollback;
