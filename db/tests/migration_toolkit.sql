begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
-- Fictional company only: rollback, large opening balances, open AR/AP, stock on hand,
-- reconciliation and cutover of #216.
create function pg_temp.mid(n int) returns uuid language sql immutable as $$
  select ('dc216100-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,raw_user_meta_data) values
 (pg_temp.mid(1),'{"full_name":"Synthetic toolkit owner"}'),
 (pg_temp.mid(2),'{"full_name":"Synthetic toolkit member"}'),
 (pg_temp.mid(3),'{"full_name":"Synthetic toolkit accountant"}'),
 (pg_temp.mid(4),'{"full_name":"Synthetic toolkit admin"}');
insert into public.organizations(id,name,slug) values
 (pg_temp.mid(10),'Synthetic toolkit company','synthetic-toolkit-216'),
 (pg_temp.mid(20),'Synthetic large ledger company','synthetic-toolkit-large-216');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.mid(10),pg_temp.mid(1),'owner'),(pg_temp.mid(10),pg_temp.mid(2),'member'),
 (pg_temp.mid(10),pg_temp.mid(3),'accountant'),(pg_temp.mid(10),pg_temp.mid(4),'admin'),
 (pg_temp.mid(20),pg_temp.mid(1),'owner');
insert into public.warehouses(id,org_id,code,name) values(pg_temp.mid(30),pg_temp.mid(10),'SYN-MAIN','Synthetic main store');

create function pg_temp.as_user(n int) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.mid(n),'role','authenticated','aal','aal2')::text,true);
$$;
create function pg_temp.run(entity text,cmd text,data jsonb default '{}',org int default 10) returns jsonb language sql as $$
  select public.data_migration(pg_temp.mid(org),entity,cmd,data);
$$;
create function pg_temp.approve(entity text,data jsonb,org int default 10) returns jsonb language sql as $$
  select jsonb_build_object('id',pg_temp.run(entity,'approve',data,org)->>'id');
$$;
create function pg_temp.batch(name text) returns jsonb language sql as $$
  select jsonb_build_object('id',current_setting('test.'||name));
$$;
create function pg_temp.payload(rows jsonb,options jsonb default '{"amount_unit":"baht","as_of":null}') returns jsonb language sql as $$
  select jsonb_build_object('source','synthetic-toolkit','profile',jsonb_build_object('headers','["a"]'::jsonb,'mapping','{}'::jsonb,'options',options),'rows',rows);
$$;
create function pg_temp.accounts() returns jsonb language sql as $$
 select pg_temp.payload('[
 {"row":2,"code":"1111","name_th":"เงินสดตัวอย่าง","name_en":"Synthetic cash","kind":"asset"},
 {"row":3,"code":"1130","name_th":"ลูกหนี้ตัวอย่าง","name_en":"Synthetic receivables","kind":"asset"},
 {"row":4,"code":"1150","name_th":"สินค้าตัวอย่าง","name_en":"Synthetic inventory","kind":"asset"},
 {"row":5,"code":"2111","name_th":"เจ้าหนี้ตัวอย่าง","name_en":"Synthetic payables","kind":"liability"},
 {"row":6,"code":"3101","name_th":"ทุนตัวอย่าง","name_en":"Synthetic capital","kind":"equity"}]');
$$;
create function pg_temp.vendors() returns jsonb language sql as $$
 select pg_temp.payload('[
 {"row":2,"source_key":"V-001","name":"Synthetic Paper Supply","tax_id":null,"email":"paper@example.invalid","phone":null,"address":null,"payment_terms_days":30},
 {"row":3,"source_key":"V-002","name":"Synthetic Ink Works","tax_id":null,"email":null,"phone":null,"address":null,"payment_terms_days":45}]');
$$;
create function pg_temp.products() returns jsonb language sql as $$
 select pg_temp.payload('[
 {"row":2,"source_key":"P-001","sku":"SYN-TK-A4","name":"Synthetic A4 paper","unit":"ream","type":"goods","list_price_satang":125000,"cost_satang":90000,"tax_rate_bps":700,"wht_rate_bps":null,"is_stockable":true},
 {"row":3,"source_key":"P-002","sku":null,"name":"Synthetic install service","unit":"job","type":"service","list_price_satang":300000,"cost_satang":0,"tax_rate_bps":0,"wht_rate_bps":300,"is_stockable":false}]');
$$;
-- AR 12,000.00, AP 8,000.00 and stock 9,500.00 are carried by the opening balances.
create function pg_temp.balances() returns jsonb language sql as $$
 select pg_temp.payload('[
 {"row":2,"account_code":"1111","debit_satang":5000000,"credit_satang":0},
 {"row":3,"account_code":"1130","debit_satang":1200000,"credit_satang":0},
 {"row":4,"account_code":"1150","debit_satang":950000,"credit_satang":0},
 {"row":5,"account_code":"2111","debit_satang":0,"credit_satang":800000},
 {"row":6,"account_code":"3101","debit_satang":0,"credit_satang":6350000}]','{"amount_unit":"baht","as_of":"2025-12-31"}');
$$;
create function pg_temp.receivables() returns jsonb language sql as $$
 select pg_temp.payload('[
 {"row":2,"source_key":"INV-9001","party_key":"C-001","document_date":"2025-11-15","due_date":"2025-12-15","open_satang":700000,"account_code":"1130"},
 {"row":3,"source_key":"INV-9002","party_key":"C-002","document_date":"2025-12-20","due_date":"2026-01-19","open_satang":500000,"account_code":"1130"}]','{"amount_unit":"baht","as_of":"2025-12-31"}');
$$;
create function pg_temp.payables() returns jsonb language sql as $$
 select pg_temp.payload('[
 {"row":2,"source_key":"BILL-77","party_key":"V-001","document_date":"2025-09-01","due_date":"2025-09-30","open_satang":800000,"account_code":"2111"}]','{"amount_unit":"baht","as_of":"2025-12-31"}');
$$;
create function pg_temp.stock() returns jsonb language sql as $$
 select pg_temp.payload('[
 {"row":2,"source_key":"P-001 @ SYN-MAIN","product_key":"P-001","warehouse_code":"SYN-MAIN","quantity":10,"unit_cost_satang":95000,"value_satang":950000}]');
$$;

select pg_temp.as_user(1);
set local role authenticated;

-- Master data rollback
select set_config('test.accounts',pg_temp.approve('gl_account',pg_temp.accounts())->>'id',true);
select is((pg_temp.run('gl_account','import',pg_temp.batch('accounts'))->>'inserted')::int,5,'chart imports');
select set_config('test.vendors',pg_temp.approve('vendor',pg_temp.vendors())->>'id',true);
select is((pg_temp.run('vendor','import',pg_temp.batch('vendors'))->>'inserted')::int,2,'vendors import');
select set_config('test.products',pg_temp.approve('product',pg_temp.products())->>'id',true);
select is((pg_temp.run('product','import',pg_temp.batch('products'))->>'inserted')::int,2,'products import');
select is((select wht_rate_bps from public.products where org_id=pg_temp.mid(10) and name='Synthetic install service'),300,'mapped WHT rate is imported');
select is((pg_temp.run('product','report',pg_temp.batch('products'))->>'differences')::int,0,'products with tax rates reconcile');
select throws_ok($$select pg_temp.run('vendor','rollback',pg_temp.batch('accounts'))$$,'P0001','Migration batch not found','rollback stays within its entity');

reset role;
update public.vendors set phone='020000999' where org_id=pg_temp.mid(10) and name='Synthetic Ink Works';
set local role authenticated;
select throws_like($$select pg_temp.run('vendor','rollback',pg_temp.batch('vendors'))$$,'%V-002 changed or is missing%','rollback refuses a vendor edited after import');
select is((select count(*)::int from public.vendors where org_id=pg_temp.mid(10)),2,'refused rollback removes nothing');
reset role;
update public.vendors set phone=null where org_id=pg_temp.mid(10) and name='Synthetic Ink Works';
-- Take the current rows as the import baseline, then link a note to the other vendor.
update public.migration_records r set snapshot=(select to_jsonb(v) from public.vendors v where v.org_id=r.org_id and v.id::text=r.target_id)
  where r.org_id=pg_temp.mid(10) and r.entity='vendor';
insert into public.record_notes(org_id,record_type,record_id,body,author)
  select org_id,'vendor',id,'Synthetic vendor note',pg_temp.mid(1) from public.vendors where org_id=pg_temp.mid(10) and name='Synthetic Paper Supply';
set local role authenticated;
select throws_like($$select pg_temp.run('vendor','rollback',pg_temp.batch('vendors'))$$,'%V-001 is in use%','rollback refuses a vendor with notes');
reset role;
delete from public.record_notes where org_id=pg_temp.mid(10);
set local role authenticated;

-- Opening balances, open items and stock
select lives_ok($$select public.update_finance_lock_date(pg_temp.mid(10),'2025-12-31')$$,'books locked through the opening date');
select set_config('test.balances',pg_temp.approve('opening_balance',pg_temp.balances())->>'id',true);
select is((pg_temp.run('opening_balance','import',pg_temp.batch('balances'))->>'inserted')::int,5,'opening balances import');
select is(jsonb_array_length(pg_temp.run('opening_balance','report',pg_temp.batch('balances'))->'trial_balance'),5,'trial balance lists every account');
select is((pg_temp.run('opening_balance','report',pg_temp.batch('balances'))->>'differences')::int,0,'legacy trial balance equals the ERP trial balance');

select alike(pg_temp.run('open_ar','preview',pg_temp.receivables())->'errors'->0->>'message','%Customer C-001 is not imported from this source%','open AR needs its customers');
select is(pg_temp.run('open_ar','preview',pg_temp.receivables())->'errors'->0->>'row','2','the missing customer names its row');
select lives_ok($$select public.customer_migration(pg_temp.mid(10),'import',jsonb_build_object('id',public.customer_migration(pg_temp.mid(10),'approve',
  '{"source":"synthetic-toolkit","profile":{"headers":["id","name"],"mapping":{"source_key":0,"name":1,"tax_id":-1,"billing_address":-1}},"rows":[
   {"row":2,"source_key":"C-001","name":"Synthetic Lotus Shop","tax_id":null,"billing_address":null},
   {"row":3,"source_key":"C-002","name":"Synthetic River Shop","tax_id":null,"billing_address":null}]}'::jsonb)->>'id'))$$,'customers import from the same source');
select is(pg_temp.run('open_ar','preview',pg_temp.receivables())->'errors','[]'::jsonb,'open AR passes the dry run');
select is((pg_temp.run('open_ar','preview',pg_temp.receivables())->>'after')::int,2,'dry run projects two open items');
select is((select count(*)::int from public.migration_open_items),0,'dry run keeps no open item');
select alike(pg_temp.run('open_ar','preview',jsonb_set(pg_temp.receivables(),'{rows,1,account_code}','"9999"'))->'errors'->0->>'message','%Control account is not on the chart%','control account must exist');
select set_config('test.receivables',pg_temp.approve('open_ar',pg_temp.receivables())->>'id',true);
select is((pg_temp.run('open_ar','import',pg_temp.batch('receivables'))->>'inserted')::int,2,'open AR imports');
select is((pg_temp.run('open_ar','import',pg_temp.batch('receivables'))->>'inserted')::int,0,'open AR retry is idempotent');
select is(pg_temp.run('open_ar','report',pg_temp.batch('receivables'))->'aging'->'erp',
  '{"current":500000,"days1to30":700000,"days31to60":0,"days61to90":0,"days91plus":0}'::jsonb,'ERP AR aging on the as-of date');
select is(pg_temp.run('open_ar','report',pg_temp.batch('receivables'))->'aging'->'source',pg_temp.run('open_ar','report',pg_temp.batch('receivables'))->'aging'->'erp','legacy and ERP AR aging agree');
select is(pg_temp.run('open_ar','report',pg_temp.batch('receivables'))->'control'->0,
  '{"account_code":"1130","gl_satang":1200000,"open_items_satang":1200000,"matches":true,"source_rows":[2,3]}'::jsonb,'open AR equals the receivables control account');
select is((pg_temp.run('open_ar','report',pg_temp.batch('receivables'))->>'differences')::int,0,'open AR reconciles');
select throws_like($$select public.customer_migration(pg_temp.mid(10),'rollback',jsonb_build_object('id',(select id from public.customer_migration_batches where org_id=pg_temp.mid(10))))$$,
  '%dependent records%','customers with open items cannot be rolled back');

select set_config('test.payables',pg_temp.approve('open_ap',pg_temp.payables())->>'id',true);
select is((pg_temp.run('open_ap','import',pg_temp.batch('payables'))->>'inserted')::int,1,'open AP imports');
select is(pg_temp.run('open_ap','report',pg_temp.batch('payables'))->'aging'->'erp'->'days91plus','800000'::jsonb,'overdue payable ages past 90 days');
select is((pg_temp.run('open_ap','report',pg_temp.batch('payables'))->>'differences')::int,0,'open AP reconciles with the payables control account');
select throws_like($$select pg_temp.run('vendor','rollback',pg_temp.batch('vendors'))$$,'%V-001 is in use%','vendors with open items cannot be rolled back');

select alike(pg_temp.run('stock_on_hand','preview',jsonb_set(pg_temp.stock(),'{rows,0,warehouse_code}','"NOPE"'))->'errors'->0->>'message','%Warehouse NOPE does not exist%','unknown warehouse rejected');
select alike(pg_temp.run('stock_on_hand','preview',jsonb_set(pg_temp.stock(),'{rows,0,value_satang}','1'))->'errors'->0->>'message','%quantity times unit cost%','stock value must agree');
select is(pg_temp.run('stock_on_hand','preview',pg_temp.stock())->'errors','[]'::jsonb,'stock passes the dry run');
select is((select count(*)::int from public.stock_moves where org_id=pg_temp.mid(10)),0,'dry run moves no stock');
select set_config('test.stock',pg_temp.approve('stock_on_hand',pg_temp.stock())->>'id',true);
select is((pg_temp.run('stock_on_hand','import',pg_temp.batch('stock'))->>'inserted')::int,1,'stock imports');
select is((select quantity from public.stock_on_hand where org_id=pg_temp.mid(10) and warehouse_id=pg_temp.mid(30)),10.000,'warehouse holds the legacy quantity');
select is(pg_temp.run('stock_on_hand','report',pg_temp.batch('stock'))->'warehouses'->0,
  '{"warehouse_code":"SYN-MAIN","source":{"quantity":10,"value_satang":950000},"erp":{"quantity":10.000,"value_satang":950000},"matches":true,"source_rows":[2]}'::jsonb,'stock per warehouse reconciles');
select is((pg_temp.run('stock_on_hand','report',pg_temp.batch('stock'))->>'differences')::int,0,'stock rows reconcile');
select is((select cost_satang from public.products where org_id=pg_temp.mid(10) and sku='SYN-TK-A4'),95000::bigint,'opening stock sets the average cost');
select throws_like($$select pg_temp.run('product','rollback',pg_temp.batch('products'))$$,'%Rollback refused%P-001%','products with stock cannot be rolled back');

-- Stock and open item rollback
select lives_ok($$select public.adjust_stock(pg_temp.mid(10),(select id from public.products where org_id=pg_temp.mid(10) and sku='SYN-TK-A4'),pg_temp.mid(30),9,'Synthetic later count','dc216100-0000-4000-8000-000000000099')$$,'a later count moves stock');
select throws_like($$select pg_temp.run('stock_on_hand','rollback',pg_temp.batch('stock'))$$,'%moved after the import%','rollback refuses moved stock');
select lives_ok($$select public.adjust_stock(pg_temp.mid(10),(select id from public.products where org_id=pg_temp.mid(10) and sku='SYN-TK-A4'),pg_temp.mid(30),10,'Synthetic recount','dc216100-0000-4000-8000-000000000098',95000)$$,'recount back to the imported quantity');
select is((pg_temp.run('stock_on_hand','rollback',pg_temp.batch('stock'))->>'removed')::int,1,'stock rollback');
select is((select quantity from public.stock_on_hand where org_id=pg_temp.mid(10) and warehouse_id=pg_temp.mid(30)),0.000,'opening stock counted back to zero');
select is((select cost_satang from public.products where org_id=pg_temp.mid(10) and sku='SYN-TK-A4'),90000::bigint,'product keeps its cost from before the stock import');
select is((pg_temp.run('stock_on_hand','rollback',pg_temp.batch('stock'))->>'removed')::int,0,'repeated rollback is a no-op');
select throws_ok($$select pg_temp.run('stock_on_hand','import',pg_temp.batch('stock'))$$,'P0001','Reverted batches cannot be imported; approve a new source version','reverted batch cannot be re-imported');
select is((pg_temp.run('open_ap','rollback',pg_temp.batch('payables'))->>'removed')::int,1,'open AP rollback');
select is((select count(*)::int from public.migration_open_items where kind='ap'),0,'open AP items removed');
select ok((pg_temp.run('open_ap','report',pg_temp.batch('payables'))->>'differences')::int>0,'a reverted batch no longer reconciles');

-- Master data rollback once unused
select throws_like($$select pg_temp.run('gl_account','rollback',pg_temp.batch('accounts'))$$,'%1111 is in use%','accounts with journals cannot be rolled back');
reset role;
update public.migration_records r set snapshot=(select to_jsonb(v) from public.vendors v where v.org_id=r.org_id and v.id::text=r.target_id)
  where r.org_id=pg_temp.mid(10) and r.entity='vendor';
set local role authenticated;
select is((pg_temp.run('vendor','rollback',pg_temp.batch('vendors'))->>'removed')::int,2,'unchanged unused vendors roll back');
select is((select count(*)::int from public.vendors where org_id=pg_temp.mid(10)),0,'rollback restores the prior vendor count');
select is((select count(*)::int from public.migration_records where org_id=pg_temp.mid(10) and entity='vendor'),0,'source identity released');
select is((pg_temp.run('vendor','preview',jsonb_set(pg_temp.vendors(),'{source}','"synthetic-toolkit-2"'))->>'after')::int,2,'a new source version can import again');

-- Opening balance reversal
select is((pg_temp.run('opening_balance','rollback',pg_temp.batch('balances'))->>'removed')::int,5,'opening balance rollback');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.mid(10)),2,'reversal is posted, nothing is deleted');
select is((select sum(debit_satang-credit_satang)::bigint from public.journal_lines where org_id=pg_temp.mid(10) and account_code='1111'),0::bigint,'cash nets to zero after reversal');
select is((select memo from public.journal_entries where org_id=pg_temp.mid(10) order by memo limit 1),'Opening balances · synthetic-toolkit','opening journal kept');
select is((select count(*)::int from public.audit_log where org_id=pg_temp.mid(10) and action='migration_reverted'),4,'each rollback is audited once');

-- More than 20 accounts: forty debits against one credit split over several balanced journals,
-- each within the 20-line limit.
reset role;
insert into public.gl_accounts(org_id,code,name_th,name_en,kind)
  select pg_temp.mid(20),(5000+n)::text,'บัญชีตัวอย่าง '||n,'Synthetic account '||n,case when n<=40 then 'asset' else 'equity' end from generate_series(1,41) n;
set local role authenticated;
select lives_ok($$select public.update_finance_lock_date(pg_temp.mid(20),'2025-12-31')$$,'large ledger books locked');
create function pg_temp.large() returns jsonb language sql as $$
  select pg_temp.payload((select jsonb_agg(jsonb_build_object('row',n+1,'account_code',(5000+n)::text,
      'debit_satang',case when n<=40 then 10000 else 0 end,'credit_satang',case when n<=40 then 0 else 400000 end) order by n)
    from generate_series(1,41) n),'{"amount_unit":"baht","as_of":"2025-12-31"}');
$$;
select is(pg_temp.run('opening_balance','preview',pg_temp.large(),20)->'errors','[]'::jsonb,'41 accounts pass the dry run');
select is((pg_temp.run('opening_balance','preview',pg_temp.large(),20)->>'after')::int,3,'dry run projects three journals');
select alike(pg_temp.run('opening_balance','preview',jsonb_set(pg_temp.large(),'{rows,40,credit_satang}','400001'),20)->'errors'->0->>'message','%do not balance%','a large unbalanced file is rejected');
select set_config('test.large',pg_temp.approve('opening_balance',pg_temp.large(),20)->>'id',true);
select is((pg_temp.run('opening_balance','import',pg_temp.batch('large'),20)->>'inserted')::int,41,'41 opening balances import');
select is((pg_temp.run('opening_balance','import',pg_temp.batch('large'),20)->>'inserted')::int,0,'large retry posts nothing');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.mid(20)),3,'three journals posted');
select ok((select bool_and(n<=20) from (select count(*) n from public.journal_lines where org_id=pg_temp.mid(20) group by entry_id) x),'no journal exceeds 20 lines');
select ok((select bool_and(d=c) from (select sum(debit_satang) d,sum(credit_satang) c from public.journal_lines where org_id=pg_temp.mid(20) group by entry_id) x),'every journal balances');
select is((select count(distinct entry_id)::int from public.journal_lines where org_id=pg_temp.mid(20) and account_code='5041'),3,'the one credit continues across journals');
select is((select sum(debit_satang)::bigint from public.journal_lines where org_id=pg_temp.mid(20)),400000::bigint,'total debits equal the source');
select is((pg_temp.run('opening_balance','report',pg_temp.batch('large'),20)->>'differences')::int,0,'every account balance and the trial balance reconcile');
select is((pg_temp.run('opening_balance','rollback',pg_temp.batch('large'),20)->>'removed')::int,41,'large rollback');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.mid(20)),6,'one reversal per journal');
select is((select count(*)::int from (select account_code from public.journal_lines where org_id=pg_temp.mid(20) group by 1 having sum(debit_satang-credit_satang)<>0) x),0,'every account nets to zero');

-- Cutover checklist and lock
select pg_temp.as_user(3);
select throws_ok($$select public.migration_cutover(pg_temp.mid(10),'freeze','{"freeze_date":"2025-12-31"}')$$,'42501','Only an owner or admin sets the freeze date','accountant cannot set the freeze date');
select throws_ok($$select public.migration_cutover(pg_temp.mid(10),'sign')$$,'P0001','Set the freeze date first','signing needs a freeze date');
select pg_temp.as_user(1);
select is(public.migration_cutover(pg_temp.mid(10),'freeze','{"freeze_date":"2025-12-31"}')->'cutover'->>'freeze_date','2025-12-31','owner sets the freeze date');
select is((public.migration_cutover(pg_temp.mid(10),'status')->'checklist'->>'ready')::boolean,false,'reverted opening balances leave the checklist incomplete');
select ok(jsonb_array_length(public.migration_cutover(pg_temp.mid(10),'status')->'checklist'->'unreconciled')>0,'checklist lists unreconciled batches');
select throws_ok($$select public.migration_cutover(pg_temp.mid(10),'sign')$$,'P0001','Complete the cutover checklist before signing','incomplete checklist cannot be signed');
-- A fresh fake ledger: new source versions of what was reverted.
create function pg_temp.v2(data jsonb) returns jsonb language sql as $$ select jsonb_set(data,'{source}','"synthetic-toolkit-v2"'); $$;
select set_config('test.vendors2',pg_temp.approve('vendor',pg_temp.v2(pg_temp.vendors()))->>'id',true);
select is((pg_temp.run('vendor','import',pg_temp.batch('vendors2'))->>'inserted')::int,2,'second vendor source imports');
select set_config('test.balances2',pg_temp.approve('opening_balance',pg_temp.v2(pg_temp.payload('[
 {"row":2,"account_code":"1111","debit_satang":5900000,"credit_satang":0},
 {"row":3,"account_code":"1130","debit_satang":1200000,"credit_satang":0},
 {"row":4,"account_code":"2111","debit_satang":0,"credit_satang":800000},
 {"row":5,"account_code":"3101","debit_satang":0,"credit_satang":6300000}]','{"amount_unit":"baht","as_of":"2025-12-31"}')))->>'id',true);
select is((pg_temp.run('opening_balance','import',pg_temp.batch('balances2'))->>'inserted')::int,4,'second opening balances import');
select is((pg_temp.run('opening_balance','report',pg_temp.batch('balances2'))->>'differences')::int,0,'second trial balance reconciles after the reversal');
select set_config('test.payables2',pg_temp.approve('open_ap',pg_temp.v2(pg_temp.payables()))->>'id',true);
select is((pg_temp.run('open_ap','import',pg_temp.batch('payables2'))->>'inserted')::int,1,'second open AP imports');
select is(public.migration_cutover(pg_temp.mid(10),'status')->'checklist'->'unreconciled','[]'::jsonb,'every imported batch reconciles');
select is((public.migration_cutover(pg_temp.mid(10),'status')->'checklist'->>'ready')::boolean,true,'checklist is complete');
select pg_temp.as_user(4);
select throws_ok($$select public.migration_cutover(pg_temp.mid(10),'sign')$$,'42501','Only the owner or an accountant signs the cutover','admin does not sign');
select pg_temp.as_user(2);
select throws_ok($$select public.migration_cutover(pg_temp.mid(10),'status')$$,'42501','Owner, admin or accountant import access required','member cannot open the cutover');
select pg_temp.as_user(1);
select ok(public.migration_cutover(pg_temp.mid(10),'sign')->'cutover'->>'owner_signed_at' is not null,'owner signs');
select is(public.migration_cutover(pg_temp.mid(10),'status')->'cutover'->>'locked_at',null,'one signature does not lock');
select pg_temp.as_user(3);
select ok(public.migration_cutover(pg_temp.mid(10),'sign')->'cutover'->>'locked_at' is not null,'accountant signature locks the opening balances');
select pg_temp.as_user(1);
select throws_like($$select pg_temp.run('vendor','rollback',pg_temp.batch('vendors2'))$$,'%Cutover is signed off%','no rollback after cutover');
select throws_like($$select pg_temp.run('opening_balance','preview',pg_temp.balances())$$,'%opening balances are locked%','opening balances are locked');
select throws_like($$select pg_temp.run('stock_on_hand','approve',pg_temp.stock())$$,'%opening balances are locked%','opening stock is locked');
select throws_like($$select public.customer_migration(pg_temp.mid(10),'rollback',jsonb_build_object('id',(select id from public.customer_migration_batches where org_id=pg_temp.mid(10))))$$,
  '%Cutover is signed off%','customer rollback follows the lock');
select throws_like($$select public.migration_cutover(pg_temp.mid(10),'freeze','{"freeze_date":"2026-01-31"}')$$,'%Cutover is signed off%','freeze date is final');
select is(pg_temp.run('vendor','preview',pg_temp.payload('[{"row":2,"source_key":"V-009","name":"Synthetic later vendor","tax_id":null,"email":null,"phone":null,"address":null,"payment_terms_days":30}]'))->'errors','[]'::jsonb,'master data still imports after cutover');
select is((select count(*)::int from public.audit_log where org_id=pg_temp.mid(10) and action like 'migration_cutover_%'),4,'freeze, two signatures and the lock are audited');

-- Boundaries
select ok(not has_table_privilege('authenticated','public.migration_open_items','INSERT,UPDATE,DELETE'),'open items are written only by the command');
select ok(not has_table_privilege('authenticated','public.migration_cutovers','INSERT,UPDATE,DELETE'),'sign-off cannot be forged');
select ok(not has_function_privilege('anon','public.migration_cutover(uuid,text,jsonb)','EXECUTE'),'anonymous cutover denied');
select ok(not has_function_privilege('authenticated','private.migration_rollback(uuid,public.migration_batches)','EXECUTE'),'rollback helper is not callable directly');
reset role;
alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key='owner' and permission_key='import:delete';
select pg_temp.as_user(1);
set local role authenticated;
select throws_ok($$select pg_temp.run('product','rollback',pg_temp.batch('products'))$$,'42501','Module action permission required','rollback follows the role matrix');
select * from finish();
rollback;
