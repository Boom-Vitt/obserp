begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.mid(n int) returns uuid language sql immutable as $$
  select ('dc216000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,raw_user_meta_data) values
 (pg_temp.mid(1),'{"full_name":"Synthetic data migration owner"}'),
 (pg_temp.mid(2),'{"full_name":"Synthetic data migration member"}'),
 (pg_temp.mid(3),'{"full_name":"Synthetic foreign owner"}');
insert into public.organizations(id,name,slug) values
 (pg_temp.mid(10),'Synthetic data migration company','synthetic-data-migration-216'),
 (pg_temp.mid(20),'Synthetic foreign company','synthetic-data-migration-foreign-216');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.mid(10),pg_temp.mid(1),'owner'),(pg_temp.mid(10),pg_temp.mid(2),'member'),(pg_temp.mid(20),pg_temp.mid(3),'owner');

create function pg_temp.accounts() returns jsonb language sql as $$
 select '{"source":"synthetic-ledger","profile":{"headers":["code","name","type"],"mapping":{"code":0,"name_th":1,"name_en":-1,"kind":2},"options":{"amount_unit":"baht","as_of":null}},"rows":[
 {"row":2,"code":"1111","name_th":"เงินสดย่อยตัวอย่าง","name_en":"Synthetic petty cash","kind":"asset"},
 {"row":3,"code":"2111","name_th":"เจ้าหนี้อื่นตัวอย่าง","name_en":"Synthetic other payables","kind":"liability"},
 {"row":4,"code":"3101","name_th":"ทุนตัวอย่าง","name_en":"Synthetic registered capital","kind":"equity"}]}'::jsonb;
$$;
create function pg_temp.vendors() returns jsonb language sql as $$
 select '{"source":"synthetic-ledger","profile":{"headers":["id","name"],"mapping":{"source_key":0,"name":1},"options":{"amount_unit":"baht","as_of":null}},"rows":[
 {"row":2,"source_key":"V-001","name":"Synthetic Paper Supply","tax_id":"0105559000018","email":"paper@example.invalid","phone":"020000001","address":"Sample Road 10","payment_terms_days":45},
 {"row":3,"source_key":"V-002","name":"Synthetic Ink Works","tax_id":null,"email":null,"phone":null,"address":null,"payment_terms_days":30}]}'::jsonb;
$$;
create function pg_temp.products() returns jsonb language sql as $$
 select '{"source":"synthetic-ledger","profile":{"headers":["id","name"],"mapping":{"source_key":0,"name":1},"options":{"amount_unit":"baht","as_of":null}},"rows":[
 {"row":2,"source_key":"P-001","sku":"SYN-A4","name":"Synthetic A4 paper","unit":"ream","type":"goods","list_price_satang":125050,"cost_satang":90000,"tax_rate_bps":700,"is_stockable":true},
 {"row":3,"source_key":"P-002","sku":null,"name":"Synthetic setup service","unit":"job","type":"service","list_price_satang":300000,"cost_satang":0,"tax_rate_bps":700,"is_stockable":false}]}'::jsonb;
$$;
create function pg_temp.balances() returns jsonb language sql as $$
 select '{"source":"synthetic-ledger","profile":{"headers":["code","debit","credit"],"mapping":{"account_code":0,"debit_satang":1,"credit_satang":2},"options":{"amount_unit":"baht","as_of":"2025-12-31"}},"rows":[
 {"row":2,"account_code":"1111","debit_satang":5000000,"credit_satang":0},
 {"row":3,"account_code":"2111","debit_satang":0,"credit_satang":2000000},
 {"row":4,"account_code":"3101","debit_satang":0,"credit_satang":3000000}]}'::jsonb;
$$;
create function pg_temp.run(entity text,cmd text,data jsonb default '{}') returns jsonb language sql as $$
 select public.data_migration(pg_temp.mid(10),entity,cmd,data);
$$;
create function pg_temp.id(entity text,data jsonb) returns jsonb language sql as $$
 select jsonb_build_object('id',pg_temp.run(entity,'approve',data)->>'id');
$$;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(1),'role','authenticated','aal','aal2')::text,true);
set local role authenticated;

-- Chart of accounts
select is(pg_temp.run('gl_account','preview',pg_temp.accounts())->'errors','[]'::jsonb,'fake chart passes the transactional dry run');
select is((pg_temp.run('gl_account','preview',pg_temp.accounts())->>'after')::int,3,'dry run projects the new account count');
select is((select count(*)::int from public.gl_accounts where org_id=pg_temp.mid(10)),0,'dry run rolls back every account');
select is((select count(*)::int from public.migration_batches),0,'dry run saves no batch');
select alike(pg_temp.run('gl_account','preview',jsonb_set(pg_temp.accounts(),'{rows,0,kind}','"other"'))->'errors'->0->>'message','%gl_accounts_kind_check%','destination constraint failure is reported');
select is(pg_temp.run('gl_account','preview',jsonb_set(pg_temp.accounts(),'{rows,0,kind}','"other"'))->'errors'->0->>'row','2','failure names its source row');
select set_config('test.accounts',pg_temp.id('gl_account',pg_temp.accounts())->>'id',true);
select is((select count(*)::int from public.gl_accounts where org_id=pg_temp.mid(10)),0,'approval creates no account');
select is((pg_temp.run('gl_account','import',jsonb_build_object('id',current_setting('test.accounts')))->>'inserted')::int,3,'approved chart imports');
select is((pg_temp.run('gl_account','import',jsonb_build_object('id',current_setting('test.accounts')))->>'inserted')::int,0,'retry imports nothing');
select is((pg_temp.run('gl_account','report',jsonb_build_object('id',current_setting('test.accounts')))->>'differences')::int,0,'chart reconciles');
select is((pg_temp.run('gl_account','preview',jsonb_set(pg_temp.accounts(),'{source}','"another-ledger"'))->>'duplicates')::int,3,'identical existing accounts are duplicates, not errors');
select alike(pg_temp.run('gl_account','preview',jsonb_set(jsonb_set(pg_temp.accounts(),'{source}','"another-ledger"'),'{rows,0,name_th}','"ชื่ออื่น"'))->'errors'->0->>'message','%different name or type%','a differing existing account code is a conflict');

-- Vendors and products
select set_config('test.vendors',pg_temp.id('vendor',pg_temp.vendors())->>'id',true);
select is((pg_temp.run('vendor','import',jsonb_build_object('id',current_setting('test.vendors')))->>'inserted')::int,2,'vendors import');
select is((pg_temp.run('vendor','import',jsonb_build_object('id',current_setting('test.vendors')))->>'inserted')::int,0,'vendor retry is idempotent');
select is((select count(*)::int from public.vendors where org_id=pg_temp.mid(10)),2,'exact vendor count');
select is((pg_temp.run('vendor','preview',pg_temp.vendors())->>'duplicates')::int,2,'preview recognises imported source keys');
select alike(pg_temp.run('vendor','preview',jsonb_set(pg_temp.vendors(),'{rows,0,name}','"Changed"'))->'errors'->0->>'message','%different values%','changed source values conflict');
select is(pg_temp.run('vendor','preview',jsonb_set(pg_temp.vendors(),'{rows,1,source_key}','"V-001"'))->'errors'->0->>'message','Source key is repeated in this file.','repeated keys rejected');
select set_config('test.products',pg_temp.id('product',pg_temp.products())->>'id',true);
select is((pg_temp.run('product','import',jsonb_build_object('id',current_setting('test.products')))->>'inserted')::int,2,'products import');
select is(pg_temp.run('product','report',jsonb_build_object('id',current_setting('test.products')))->'totals',
  '{"source":{"cost_satang":90000,"list_price_satang":425050},"imported":{"cost_satang":90000,"list_price_satang":425050}}'::jsonb,'product price and cost totals reconcile');
select is(pg_temp.run('product','report',jsonb_build_object('id',current_setting('test.products')))->'counts','{"source":2,"imported":2}'::jsonb,'product counts reconcile');

reset role;
update public.vendors set name='Synthetic later rename' where org_id=pg_temp.mid(10) and name='Synthetic Ink Works';
set local role authenticated;
select is((pg_temp.run('vendor','report',jsonb_build_object('id',current_setting('test.vendors')))->>'differences')::int,1,'reconciliation shows an edited vendor');
select alike(pg_temp.run('vendor','preview',pg_temp.vendors())->'errors'->0->>'message','%changed or is missing%','retry refuses an edited destination');

-- Opening balances
select alike(pg_temp.run('opening_balance','preview',pg_temp.balances())->'errors'->0->>'message','%closed period%','opening balances need the books locked through their date');
select lives_ok($$select public.update_finance_lock_date(pg_temp.mid(10),'2025-12-31')$$,'owner locks the books through the opening date');
select is(pg_temp.run('opening_balance','preview',pg_temp.balances())->'errors','[]'::jsonb,'balanced opening journal passes the dry run');
select is(pg_temp.run('opening_balance','preview',pg_temp.balances())->'totals','{"debit_satang":5000000,"credit_satang":5000000}'::jsonb,'dry run reports debit and credit totals');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.mid(10)),0,'dry run posts no journal');
select alike(pg_temp.run('opening_balance','preview',jsonb_set(pg_temp.balances(),'{rows,2,credit_satang}','2999999'))->'errors'->0->>'message','%do not balance%','unbalanced opening balances are rejected');
select alike(pg_temp.run('opening_balance','preview',jsonb_set(pg_temp.balances(),'{rows,2,account_code}','"9999"'))->'errors'->0->>'message','%not on the chart%','accounts must exist on the chart');
select throws_ok($$select pg_temp.run('opening_balance','preview',jsonb_set(pg_temp.balances(),'{profile,options,as_of}','"soon"'))$$,'P0001','Choose the opening balance date','opening date required');
select set_config('test.balances',pg_temp.id('opening_balance',pg_temp.balances())->>'id',true);
select is((pg_temp.run('opening_balance','import',jsonb_build_object('id',current_setting('test.balances')))->>'inserted')::int,3,'opening balances import');
select is((pg_temp.run('opening_balance','import',jsonb_build_object('id',current_setting('test.balances')))->>'inserted')::int,0,'opening balance retry posts nothing');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.mid(10)),1,'exactly one opening journal');
select is((select sum(debit_satang)::bigint from public.journal_lines where org_id=pg_temp.mid(10)),5000000::bigint,'journal carries the source debits');
select is(pg_temp.run('opening_balance','report',jsonb_build_object('id',current_setting('test.balances')))->'totals',
  '{"source":{"debit_satang":5000000,"credit_satang":5000000},"imported":{"debit_satang":5000000,"credit_satang":5000000}}'::jsonb,'opening balance totals reconcile');
select is((pg_temp.run('opening_balance','report',jsonb_build_object('id',current_setting('test.balances')))->>'differences')::int,0,'every account balance matches');
select is((pg_temp.run('opening_balance','preview',pg_temp.balances())->>'after')::int,1,'re-checking the imported file projects no new journal');
select is((select count(*)::int from public.audit_log where org_id=pg_temp.mid(10) and entity='data_migration'),8,'each approval and import is audited once');
select is(jsonb_array_length(pg_temp.run('vendor','list')),1,'batches are listed per entity');
select throws_ok($$select pg_temp.run('vendor','import',jsonb_build_object('id','not-a-uuid'))$$,'P0001','Migration batch not found','malformed batch ID is not found');
select throws_ok($$select pg_temp.run('product','import',jsonb_build_object('id',current_setting('test.vendors')))$$,'P0001','Migration batch not found','batch IDs do not cross entities');

-- Boundaries
select ok(not has_table_privilege('authenticated','public.migration_batches','INSERT,UPDATE,DELETE'),'approval cannot be bypassed with raw writes');
select ok(not has_table_privilege('authenticated','public.migration_records','INSERT,UPDATE,DELETE'),'source tracking cannot be forged');
select ok(not has_table_privilege('service_role','public.migration_batches','INSERT,UPDATE,DELETE'),'machine API cannot forge approvals');
select ok(not has_function_privilege('anon','public.data_migration(uuid,text,text,jsonb)','EXECUTE'),'anonymous RPC denied');
select ok(not has_function_privilege('service_role','public.data_migration(uuid,text,text,jsonb)','EXECUTE'),'service role cannot approve');
select ok(not has_function_privilege('authenticated','private.migration_apply(uuid,text,text,jsonb,uuid,date)','EXECUTE'),'apply helper is not callable directly');
select throws_ok($$select pg_temp.run('customer','list')$$,'P0001','Invalid migration command','unknown entity rejected');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(2),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select pg_temp.run('vendor','approve',pg_temp.vendors())$$,'42501','Owner/admin import access required','member cannot approve');
select is((select count(*)::int from public.migration_batches),0,'member cannot read batches');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(3),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select pg_temp.run('vendor','list')$$,'42501','Owner/admin import access required','foreign owner cannot read workspace batches');
reset role;
-- Test-only matrix change, rolled back with the transaction.
alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key='owner' and permission_key='import:approve';
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(1),'role','authenticated','aal','aal2')::text,true);
set local role authenticated;
select throws_ok($$select pg_temp.run('vendor','approve',jsonb_set(pg_temp.vendors(),'{source}','"rbac-check"'))$$,'42501','Module action permission required','approval follows the role matrix');
select * from finish();
rollback;
