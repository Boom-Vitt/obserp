begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.asset_id(n integer) returns uuid language sql immutable as $$
  select ('a2970000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;

select results_eq(
  $$select depreciation_satang from private.asset_schedule(100,0,3,'straight_line','2020-01-19')$$,
  array[33,34,33]::bigint[], 'straight-line rounds cumulative thirds to exact satang');
select results_eq(
  $$select depreciation_satang from private.asset_schedule(120000,20000,4,'declining_balance','2020-01-19')$$,
  array[60000,30000,10000,0]::bigint[], 'double declining respects salvage floor');
select results_eq(
  $$select depreciation_satang from private.asset_schedule(120000,0,4,'declining_balance','2020-01-19')$$,
  array[60000,30000,15000,15000]::bigint[], 'double declining true-up in final month');
select results_eq(
  $$select depreciation_satang from private.asset_schedule(120000,20000,4,'straight_line','2020-01-19')$$,
  array[25000,25000,25000,25000]::bigint[], 'straight-line hand-calculated fixture');
select results_eq(
  $$select book_satang from private.asset_schedule(120000,120000,2,'straight_line','2020-01-19')$$,
  array[120000,120000]::bigint[], 'no depreciation when cost equals salvage');
select is((select sum(depreciation_satang) from private.asset_schedule(4503599627370495,7,1200,'straight_line','2020-01-01')),4503599627370488::numeric,'maximum safe cost stays exact');
select throws_ok($$select * from private.asset_schedule(100,101,3,'straight_line','2020-01-01')$$,'P0001','Invalid asset terms.','invalid salvage rejected');
select throws_ok($$select * from private.asset_schedule(100,0,0,'straight_line','2020-01-01')$$,'P0001','Invalid asset terms.','zero life rejected');

insert into auth.users(id) values (pg_temp.asset_id(1)),(pg_temp.asset_id(2)),(pg_temp.asset_id(3)),(pg_temp.asset_id(4));
insert into public.organizations(id,name,slug) values (pg_temp.asset_id(10),'Synthetic asset workshop','synthetic-assets-297'),(pg_temp.asset_id(11),'Synthetic other workshop','synthetic-assets-other-297');
insert into public.memberships(org_id,user_id,role) values
(pg_temp.asset_id(10),pg_temp.asset_id(1),'owner'),(pg_temp.asset_id(10),pg_temp.asset_id(2),'accountant'),
(pg_temp.asset_id(10),pg_temp.asset_id(3),'member'),(pg_temp.asset_id(11),pg_temp.asset_id(4),'owner');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.asset_id(1))::text,true);
set local role authenticated;
select lives_ok($$select public.install_thai_sme_chart(pg_temp.asset_id(10))$$,'owner installs chart');
select lives_ok($$select public.update_finance_lock_date(pg_temp.asset_id(10),'2020-12-31')$$,'owner closes synthetic year');
select lives_ok($$select public.register_fixed_asset(pg_temp.asset_id(10),'{"code":"FA-1","name":"Synthetic machine","category":"Equipment","location":"Workshop A","cost_satang":120000,"salvage_satang":20000,"acquired_on":"2020-01-19","useful_life_months":4,"method":"straight_line"}')$$,'register asset');
select lives_ok($$select public.register_fixed_asset(pg_temp.asset_id(10),'{"code":"FA-2","name":"Synthetic machine B","category":"Equipment","location":"Workshop B","cost_satang":120000,"salvage_satang":0,"acquired_on":"2020-01-19","useful_life_months":4,"method":"declining_balance"}')$$,'register declining asset');
select throws_ok($$select public.run_asset_depreciation(pg_temp.asset_id(10),'2020-02-01')$$,'P0001','Run earlier depreciation months first.','skipped month fails atomically');
select is((select count(*) from public.fixed_asset_postings),0::bigint,'failed run leaves no postings');
select throws_ok($$select public.run_asset_depreciation(pg_temp.asset_id(10),'2021-01-01')$$,'P0001','Post a journal only into a closed period.','open period rejected');
select throws_ok($$select public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-02')$$,'P0001','Select the first day of a month.','non-month boundary rejected');
select is(public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01'),2,'two January assets posted');
select is(public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01'),0,'same period replay is a no-op');
select is((select count(*) from public.journal_entries where org_id=pg_temp.asset_id(10)),2::bigint,'retry creates no duplicate journal');
select is((select sum(debit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10) and account_code='6200'),85000::numeric,'expense equals hand-calculated January charges');
select is((select sum(credit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10) and account_code='1290'),85000::numeric,'accumulated depreciation credited');
select is((select count(*) from public.journal_entries where entry_date='2020-01-31' and org_id=pg_temp.asset_id(10)),2::bigint,'acquisition month posts at month end');
select is((select count(*) from public.fixed_asset_schedule(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-1'))),4::bigint,'schedule available to finance');
select throws_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-1'),'2020-01-25',100000)$$,'P0001','Dispose before running depreciation for the disposal month.','disposal cannot invalidate posted depreciation');
select throws_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-1'),'2020-03-15',100000)$$,'P0001','Run earlier depreciation months first.','disposal requires prior periods');
select lives_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-1'),'2020-02-15',100000)$$,'sale posts gain on 95000 carrying amount');
select lives_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-1'),'2020-02-15',100000)$$,'identical sale retry succeeds');
select throws_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-1'),'2020-02-15',100001)$$,'P0001','Asset already disposed.','changed retry rejected');
select is((select sum(credit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10) and account_code='4200'),5000::numeric,'sale gain correct');
select lives_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-2'),'2020-02-15',0)$$,'write off declining asset');
select is((select sum(debit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10) and account_code='6201'),60000::numeric,'write-off loss equals carrying amount');
select is((select sum(credit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10) and account_code='1210'),240000::numeric,'disposal removes both original costs');
select is((select sum(debit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10) and account_code='1290'),85000::numeric,'disposal clears accumulated depreciation');
select is(public.run_asset_depreciation(pg_temp.asset_id(10),'2020-02-01'),0,'disposed assets get no depreciation in disposal month');
select is((select sum(debit_satang)-sum(credit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10)),0::numeric,'all journals balance');
select is((public.verify_close_activity_chain(pg_temp.asset_id(10))->>'ok')::boolean,true,'asset journals join existing audit chain');
select throws_ok($$delete from public.fixed_assets where org_id=pg_temp.asset_id(10)$$,'42501',null,'direct asset delete denied');
select throws_ok($$update public.fixed_assets set cost_satang=1 where org_id=pg_temp.asset_id(10)$$,'42501',null,'terms cannot change after posting');
select throws_ok($$delete from public.fixed_asset_postings where org_id=pg_temp.asset_id(10)$$,'42501',null,'posting deletion denied');

select lives_ok($$select public.register_fixed_asset(pg_temp.asset_id(10),'{"code":"FA-3","name":"Synthetic zero charge","category":"Equipment","location":"A","cost_satang":100,"salvage_satang":100,"acquired_on":"2020-01-01","useful_life_months":1,"method":"straight_line"}')$$,'register zero-depreciation asset');
select is(public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01'),1,'rerun includes newly registered asset');
select is((select amount_satang from public.fixed_asset_postings where asset_id=(select id from public.fixed_assets where code='FA-3')),0::bigint,'zero charge records completed period');
select ok((select journal_entry_id is null from public.fixed_asset_postings where asset_id=(select id from public.fixed_assets where code='FA-3')),'zero charge does not create unbalanced empty journal');
select lives_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-3'),'2020-02-01',50)$$,'sale below book value posts loss');
select is((select sum(debit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10) and account_code='6201'),60050::numeric,'sale loss correct');
select lives_ok($$select public.register_fixed_asset(pg_temp.asset_id(10),'{"code":"FA-4","name":"Synthetic fully depreciated","category":"Equipment","location":"A","cost_satang":100,"salvage_satang":0,"acquired_on":"2020-01-01","useful_life_months":1,"method":"declining_balance"}')$$,'register one-month asset');
select is(public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01'),1,'one-month declining fully depreciates');
select lives_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),(select id from public.fixed_assets where code='FA-4'),'2020-02-01',0)$$,'fully depreciated write-off still balances');
select is((select sum(debit_satang)-sum(credit_satang) from public.journal_lines where org_id=pg_temp.asset_id(10)),0::numeric,'edge-case disposals balance');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.asset_id(1))::text,true);
select throws_ok($$select public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01')$$,'P0001','Finance access required.','missing assurance fails closed');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.asset_id(2))::text,true);
select is((select count(*) from public.fixed_assets),4::bigint,'accountant can read assets');
select is(public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01'),0,'accountant can run safely');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.asset_id(3))::text,true);
select is((select count(*) from public.fixed_assets),0::bigint,'member cannot read assets');
select is((select count(*) from public.fixed_asset_postings),0::bigint,'member cannot read postings');
select throws_ok($$select public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01')$$,'P0001','Finance access required.','member command denied');
select throws_ok($$select public.register_fixed_asset(pg_temp.asset_id(10),'{}')$$,'P0001','Finance access required.','member registration denied');
select throws_ok($$select public.dispose_fixed_asset(pg_temp.asset_id(10),pg_temp.asset_id(99),'2020-01-01',0)$$,'P0001','Finance access required.','member disposal denied');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.asset_id(4))::text,true);
select is((select count(*) from public.fixed_assets),0::bigint,'foreign owner sees no assets');
select throws_ok($$select public.run_asset_depreciation(pg_temp.asset_id(10),'2020-01-01')$$,'P0001','Finance access required.','foreign owner cannot post');
select throws_ok($$select * from public.fixed_asset_schedule(pg_temp.asset_id(10),pg_temp.asset_id(99))$$,'P0001','Finance access required.','foreign owner cannot query schedule');
reset role;
select ok(not has_function_privilege('anon','public.run_asset_depreciation(uuid,date)','execute'),'anonymous cannot run');
select ok(not has_function_privilege('service_role','public.dispose_fixed_asset(uuid,uuid,date,bigint)','execute'),'service role cannot bypass commands');
set constraints all immediate;
select * from finish();
rollback;
