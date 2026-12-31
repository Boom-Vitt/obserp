begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- Synthetic data only. Fixture (satang): gross 215233, withholding 4867, transfer 210366.
--   bill 1: 107000 incl. 7000 VAT, 3%  -> 3000
--   bill 2:  53500 incl. 3500 VAT, none -> 0
--   bill 3:  33333 no VAT, 5%           -> 1667 (1666.65 half-up)
--   bill 4:  21400 incl. 1400 VAT, 1% recorded before the run -> 200
create function pg_temp.pr_id(n integer) returns uuid language sql immutable as $$select ('a3070000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.pay_day() returns date language sql stable as $$select (now() at time zone 'Asia/Bangkok')::date$$;
create function pg_temp.act_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.pr_id(n),'role','authenticated','aal','aal1')::text,true);
$$;
create function pg_temp.item(n integer,rate integer default null,form text default 'pnd53',income text default 'service_40_8') returns jsonb language sql as $$
  select case when rate is null then jsonb_build_object('cost_id',pg_temp.pr_id(n))
    else jsonb_build_object('cost_id',pg_temp.pr_id(n),'rate_bps',rate,'form',form,'income_type',income) end;
$$;

select is((select count(*)::int from pg_catalog.pg_attribute a join pg_catalog.pg_class c on c.oid=a.attrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  left join public.privacy_classification p on p.table_name=c.relname and p.column_name=a.attname
  where n.nspname='public' and c.relname in ('vendor_payment_runs','vendor_payment_run_items') and a.attnum>0 and not a.attisdropped and p.table_name is null),0,'every payment run column is classified');
select ok(not has_function_privilege('anon','public.run_vendor_payment(uuid,uuid,date,jsonb)','execute'),'anonymous callers cannot run a payment');

insert into auth.users(id) select pg_temp.pr_id(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.pr_id(10),'Synthetic payment run workspace','synthetic-payrun-307'),(pg_temp.pr_id(11),'Synthetic foreign workspace','synthetic-payrun-foreign-307');
insert into public.memberships(org_id,user_id,role) values
(pg_temp.pr_id(10),pg_temp.pr_id(1),'owner'),(pg_temp.pr_id(10),pg_temp.pr_id(2),'admin'),
(pg_temp.pr_id(10),pg_temp.pr_id(3),'accountant'),(pg_temp.pr_id(10),pg_temp.pr_id(4),'member'),
(pg_temp.pr_id(11),pg_temp.pr_id(5),'owner');
insert into public.vendors(id,org_id,name) values
(pg_temp.pr_id(20),pg_temp.pr_id(10),'Synthetic supplier A'),(pg_temp.pr_id(21),pg_temp.pr_id(10),'Synthetic supplier B'),(pg_temp.pr_id(22),pg_temp.pr_id(11),'Synthetic foreign supplier');
insert into public.costs(id,org_id,category,amount_satang,input_vat_satang,input_vat_rate,incurred_on,vendor,vendor_id,bill_number,bill_date,due_date,purchase_cost_kind) values
(pg_temp.pr_id(31),pg_temp.pr_id(10),'other',107000,7000,7,pg_temp.pay_day(),'Synthetic supplier A',pg_temp.pr_id(20),'PAYRUN-B1',pg_temp.pay_day(),pg_temp.pay_day(),'bill'),
(pg_temp.pr_id(32),pg_temp.pr_id(10),'other',53500,3500,7,pg_temp.pay_day(),'Synthetic supplier A',pg_temp.pr_id(20),'PAYRUN-B2',pg_temp.pay_day(),pg_temp.pay_day(),'bill'),
(pg_temp.pr_id(33),pg_temp.pr_id(10),'other',33333,0,0,pg_temp.pay_day(),'Synthetic supplier B',pg_temp.pr_id(21),'PAYRUN-B3',pg_temp.pay_day(),pg_temp.pay_day(),'bill'),
(pg_temp.pr_id(34),pg_temp.pr_id(10),'other',21400,1400,7,pg_temp.pay_day(),'Synthetic supplier B',pg_temp.pr_id(21),'PAYRUN-B4',pg_temp.pay_day(),pg_temp.pay_day(),'bill'),
(pg_temp.pr_id(35),pg_temp.pr_id(10),'other',10000,0,0,pg_temp.pay_day(),'Synthetic supplier B',pg_temp.pr_id(21),'PAYRUN-B5',pg_temp.pay_day(),pg_temp.pay_day(),'bill'),
(pg_temp.pr_id(36),pg_temp.pr_id(10),'other',-5000,0,0,pg_temp.pay_day(),'Synthetic supplier B',pg_temp.pr_id(21),'PAYRUN-C1',pg_temp.pay_day(),pg_temp.pay_day(),'credit'),
(pg_temp.pr_id(37),pg_temp.pr_id(11),'other',9000,0,0,pg_temp.pay_day(),'Synthetic foreign supplier',pg_temp.pr_id(22),'PAYRUN-F1',pg_temp.pay_day(),pg_temp.pay_day(),'bill');
-- A bill held for approval: its match carries an unapproved variance.
insert into public.purchase_orders(id,org_id,number,vendor_id,status) values(pg_temp.pr_id(40),pg_temp.pr_id(10),'PAYRUN-PO',pg_temp.pr_id(20),'confirmed');
insert into public.vendor_bill_matches(id,org_id,vendor_id,purchase_order_id,vendor_reference,kind,bill_date,due_date,variances,variance_reason,tolerance_bps)
  values(pg_temp.pr_id(41),pg_temp.pr_id(10),pg_temp.pr_id(20),pg_temp.pr_id(40),'PAYRUN-HELD','bill',pg_temp.pay_day(),pg_temp.pay_day(),'["Price: synthetic"]','Synthetic variance',100);
insert into public.costs(id,org_id,category,amount_satang,incurred_on,vendor,vendor_id,purchase_order_id,vendor_bill_match_id,bill_number,bill_date,due_date,purchase_cost_kind)
  values(pg_temp.pr_id(38),pg_temp.pr_id(10),'other',7000,pg_temp.pay_day(),'Synthetic supplier A',pg_temp.pr_id(20),pg_temp.pr_id(40),pg_temp.pr_id(41),'PAYRUN-B8',pg_temp.pay_day(),pg_temp.pay_day(),'bill');

set local role authenticated;

-- Permissions are enforced in the database, whatever the caller sends.
select pg_temp.act_as(4);
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(32)))$$,'P0001','Only owners and admins may pay vendor bills','a member cannot run a payment');
select pg_temp.act_as(3);
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(32)))$$,'P0001','Only owners and admins may pay vendor bills','an accountant cannot run a payment');
select pg_temp.act_as(5);
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(32)))$$,'P0001','Only owners and admins may pay vendor bills','another workspace owner cannot run a payment here');

select pg_temp.act_as(1);
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day()+1,jsonb_build_array(pg_temp.item(32)))$$,'P0001','Payment date must be today or earlier','a future payment date is refused');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),'[]')$$,'P0001','Select between 1 and 500 bills','an empty run is refused');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(32),pg_temp.item(32)))$$,'P0001','Select each bill once','a bill listed twice in one run is refused');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(36)))$$,'P0001','Payable vendor bill required','a vendor credit is not payable');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(37)))$$,'P0001','Payable vendor bill required','a bill from another workspace is not payable');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(35),pg_temp.item(38)))$$,'P0001','Vendor bill held for approval','a held bill stops the whole run');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(35,700)))$$,'P0001','Invalid withholding rate','an unknown withholding rate is refused');

-- Bill 4 already carries a withholding recorded by hand; the run must deduct it, not add a second one.
select lives_ok($$select public.record_purchase_withholding(pg_temp.pr_id(10),pg_temp.pr_id(34),pg_temp.pay_day(),'pnd53','service_40_8',100)$$,'withholding recorded before the run');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(90),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(34,300)))$$,'P0001','Bill PAYRUN-B4 already has a withholding record','a second withholding on one bill is refused');

create temp table pr_result(run_id uuid);
grant all on pr_result to authenticated;
insert into pr_result select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(91),pg_temp.pay_day(),
  jsonb_build_array(pg_temp.item(31,300),pg_temp.item(32),pg_temp.item(33,500,'pnd3','rent_40_5'),pg_temp.item(34)));

select is((select row(bill_count,gross_satang,wht_satang,net_satang)::text from public.vendor_payment_runs where id=(select run_id from pr_result)),'(4,215233,4867,210366)','batch totals match the fixture');
select is((select run_no from public.vendor_payment_runs where id=(select run_id from pr_result)),'PAY-00000-'||extract(year from pg_temp.pay_day())::text||'-000001','run number is the first of the year');
select is((select string_agg(gross_satang||'/'||wht_satang||'/'||net_satang,' ' order by position) from public.vendor_payment_run_items where run_id=(select run_id from pr_result)),
  '107000/3000/104000 53500/0/53500 33333/1667/31666 21400/200/21200','per-bill withholding and transfer amounts match the fixture');
select is((select string_agg(w.certificate_no||':'||w.form||':'||w.rate_bps,' ' order by w.certificate_seq) from public.purchase_withholdings w where w.org_id=pg_temp.pr_id(10)),
  format('WHT-00000-%1$s-000001:pnd53:100 WHT-00000-%1$s-000002:pnd53:300 WHT-00000-%1$s-000003:pnd3:500',extract(year from pg_temp.pay_day())::text),'certificates are numbered without gaps in the batch');
select is((select count(*)::int from public.vendor_payment_run_items i join public.purchase_withholdings w on w.org_id=i.org_id and w.id=i.withholding_id and w.cost_id=i.cost_id and w.wht_satang=i.wht_satang where i.run_id=(select run_id from pr_result)),3,'each withheld bill links its certificate');
select is((select count(*)::int from public.costs where org_id=pg_temp.pr_id(10) and id in (pg_temp.pr_id(31),pg_temp.pr_id(32),pg_temp.pr_id(33),pg_temp.pr_id(34)) and (paid_at at time zone 'Asia/Bangkok')::date=pg_temp.pay_day()),4,'every bill in the run is marked paid on the payment date');
select is((select count(*)::int from public.costs where org_id=pg_temp.pr_id(10) and id in (pg_temp.pr_id(35),pg_temp.pr_id(38)) and paid_at is null),2,'refused runs left their bills unpaid');

update public.vendors set name='Synthetic renamed supplier',tax_id='0000000000000' where id=pg_temp.pr_id(20);
select is((select vendor_name||'/'||coalesce(vendor_tax_id,'none')||'/'||bill_number from public.vendor_payment_run_items where cost_id=pg_temp.pr_id(31)),
  'Synthetic supplier A/none/PAYRUN-B1','payee identity and bill references remain frozen after vendor edits');

-- Re-running never pays a bill twice.
select is(public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(91),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(31,300),pg_temp.item(32),pg_temp.item(33,500,'pnd3','rent_40_5'),pg_temp.item(34))),
  (select run_id from pr_result),'the same request returns the first run');
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(92),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(35),pg_temp.item(31,300)))$$,'P0001','Bill PAYRUN-B1 is already paid','a new run refuses a bill that is already paid');
select is((select count(*)::int from public.vendor_payment_runs where org_id=pg_temp.pr_id(10)),1,'no second run was created');
select is((select count(*)::int from public.vendor_payment_run_items where org_id=pg_temp.pr_id(10)),4,'no bill was added twice');
select is((select count(*)::int from public.purchase_withholdings where org_id=pg_temp.pr_id(10)),3,'no certificate number was used by a refused run');
select is((select paid_at from public.costs where id=pg_temp.pr_id(35)),null,'a bill sharing a refused run stays unpaid');

-- Direct writes are closed; reads follow the finance roles.
select throws_ok($$insert into public.vendor_payment_run_items(org_id,run_id,cost_id,position,gross_satang,wht_satang,net_satang) values(pg_temp.pr_id(10),(select run_id from pr_result),pg_temp.pr_id(35),9,10000,0,10000)$$,'42501',null,'items cannot be inserted directly');
select throws_ok($$update public.vendor_payment_runs set net_satang=0$$,'42501',null,'runs cannot be edited directly');
select pg_temp.act_as(3);
select is((select count(*)::int from public.vendor_payment_runs),1,'an accountant can read the run');
select is((select count(*)::int from public.vendor_payment_run_items),4,'an accountant can read its items');
select pg_temp.act_as(4);
select is((select count(*)::int from public.vendor_payment_runs)+(select count(*)::int from public.vendor_payment_run_items),0,'a member cannot read payment runs');
select pg_temp.act_as(5);
select is((select count(*)::int from public.vendor_payment_runs)+(select count(*)::int from public.vendor_payment_run_items),0,'another workspace cannot read payment runs');

-- A cancelled withholding does not count: the run issues a new number at the chosen rate.
select pg_temp.act_as(1);
select lives_ok($$select public.cancel_purchase_withholding(pg_temp.pr_id(10),public.record_purchase_withholding(pg_temp.pr_id(10),pg_temp.pr_id(35),pg_temp.pay_day(),'pnd53','service_40_8',300),'Synthetic wrong rate')$$,'withholding recorded and cancelled before the run');
select lives_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(94),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(35,200)))$$,'a bill with only a cancelled withholding can be paid');
select is((select i.wht_satang||'/'||i.net_satang||'/'||w.rate_bps from public.vendor_payment_run_items i join public.purchase_withholdings w on w.org_id=i.org_id and w.id=i.withholding_id where i.cost_id=pg_temp.pr_id(35)),'200/9800/200','the run deducts the new withholding, not the cancelled one');

-- A locked period refuses the run.
reset role;
insert into public.org_settings(org_id,lock_date) values(pg_temp.pr_id(10),pg_temp.pay_day()) on conflict(org_id) do update set lock_date=excluded.lock_date;
set local role authenticated;
select pg_temp.act_as(2);
select throws_ok($$select public.run_vendor_payment(pg_temp.pr_id(10),pg_temp.pr_id(93),pg_temp.pay_day(),jsonb_build_array(pg_temp.item(35)))$$,'P0001','Finance period is locked','a payment date in a locked period is refused');

select * from finish();
rollback;
