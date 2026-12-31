begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
insert into auth.users(id) values
 ('c3100000-0000-4000-8000-000000000001'),('c3100000-0000-4000-8000-000000000002'),('c3100000-0000-4000-8000-000000000003');
insert into public.organizations(id,name,slug) values
 ('c3100000-0000-4000-8000-000000000010','Synthetic lot shop','synthetic-lot-shop'),
 ('c3100000-0000-4000-8000-000000000011','Synthetic other shop','synthetic-lot-other');
insert into public.memberships(org_id,user_id,role) values
 ('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000001','owner'),
 ('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000002','member'),
 ('c3100000-0000-4000-8000-000000000011','c3100000-0000-4000-8000-000000000003','owner');
insert into public.org_settings(org_id) values('c3100000-0000-4000-8000-000000000010');
insert into public.vendors(id,org_id,name) values('c3100000-0000-4000-8000-000000000020','c3100000-0000-4000-8000-000000000010','Synthetic lot supplier');
insert into public.products(id,org_id,name,type,is_stockable,cost_satang) values
 ('c3100000-0000-4000-8000-000000000030','c3100000-0000-4000-8000-000000000010','Synthetic perishable','goods',true,100);
insert into public.clients(id,org_id,name) values('c3100000-0000-4000-8000-000000000040','c3100000-0000-4000-8000-000000000010','Synthetic lot buyer');
insert into public.invoices(id,org_id,client_id,number) values
 ('c3100000-0000-4000-8000-000000000051','c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000040','INV-LOT-1'),
 ('c3100000-0000-4000-8000-000000000052','c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000040','INV-LOT-2'),
 ('c3100000-0000-4000-8000-000000000053','c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000040','INV-LOT-3');
insert into public.invoice_items(org_id,invoice_id,product_id,description,quantity,unit,unit_price_satang) values
 ('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000051','c3100000-0000-4000-8000-000000000030','Goods',7,'piece',200),
 ('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000052','c3100000-0000-4000-8000-000000000030','Goods',4,'piece',200),
 ('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000053','c3100000-0000-4000-8000-000000000030','Goods',3,'piece',200);
select set_config('test.main',(select id::text from public.warehouses where org_id='c3100000-0000-4000-8000-000000000010' and is_default),true);
select set_config('test.today',((now() at time zone 'Asia/Bangkok')::date)::text,true);

create function pg_temp.lot(p_lot text,p_warehouse text default 'test.main') returns numeric language sql as $$
  select quantity from public.stock_lots where org_id='c3100000-0000-4000-8000-000000000010' and lot_number=p_lot and warehouse_id=current_setting(p_warehouse)::uuid $$;
create function pg_temp.picked(p_invoice uuid) returns text language sql as $$
  select string_agg(l.lot_number||'x'||a.quantity::text,',' order by l.lot_number) from public.stock_moves m
    join public.stock_lot_moves a on a.move_id=m.id join public.stock_lots l on l.id=a.lot_id
  where m.source_id=p_invoice and m.kind='delivery' $$;
create function pg_temp.receive(p_previous numeric,p_total numeric,p_lot text,p_days integer) returns void language sql as $$
  select public.receive_purchase_order_lots('c3100000-0000-4000-8000-000000000010',current_setting('test.po')::uuid,
    jsonb_build_array(jsonb_build_object('id','c3100000-0000-4000-8000-000000000060','previous_received_quantity',p_previous,'received_quantity',p_total)
      ||case when p_lot is null then '{}'::jsonb else jsonb_build_object('lot_number',p_lot) end
      ||case when p_days is null then '{}'::jsonb else jsonb_build_object('expiry_date',current_setting('test.today')::date+p_days) end)) $$;

select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"c3100000-0000-4000-8000-000000000001"}',true);
select public.update_business_profile('c3100000-0000-4000-8000-000000000010','Synthetic lot seller','Synthetic address',null,'unknown');
set local role authenticated;
select set_config('test.po',public.create_purchase_order('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000020','2026-10-23')::text,true);
insert into public.purchase_order_items(id,org_id,purchase_order_id,product_id,description,quantity,unit_cost_satang)
values('c3100000-0000-4000-8000-000000000060','c3100000-0000-4000-8000-000000000010',current_setting('test.po')::uuid,'c3100000-0000-4000-8000-000000000030','Synthetic perishable',40,100);
select public.transition_purchase_order('c3100000-0000-4000-8000-000000000010',current_setting('test.po')::uuid,'confirmed');

-- Receipts: the later-expiring lot arrives first, so receipt order and FEFO order differ.
select pg_temp.receive(0,5,' LOT-B ',60);
select pg_temp.receive(5,10,'LOT-A',10);
select pg_temp.receive(10,14,'LOT-X',-1);
select is(pg_temp.lot('LOT-B'),5::numeric,'receipt records a trimmed lot number and its quantity');
select is((select expiry_date from public.stock_lots where lot_number='LOT-A'),current_setting('test.today')::date+10,'receipt records the expiry date');
select throws_ok($$select pg_temp.receive(14,15,'LOT-B',61)$$,'P0001','Lot LOT-B already exists with a different expiry date','one lot number keeps one expiry date');
select throws_ok($$select pg_temp.receive(14,15,null,5)$$,'P0001','Lot number required with an expiry date','expiry needs a lot number');
select is((select received_quantity from public.purchase_order_items where id='c3100000-0000-4000-8000-000000000060'),14::numeric,'a refused lot rolls back its receipt');

-- FEFO: earliest unexpired expiry first; the expired lot is skipped.
select public.issue_invoice('c3100000-0000-4000-8000-000000000010',id,version,gen_random_uuid()) from public.invoices where org_id='c3100000-0000-4000-8000-000000000010';
select public.deliver_invoice('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000051');
select is(pg_temp.picked('c3100000-0000-4000-8000-000000000051'),'LOT-Ax5.000,LOT-Bx2.000','sale picks the earliest unexpired lot first');
select is(pg_temp.lot('LOT-X'),4::numeric,'sale leaves the expired lot untouched');

-- Expired stock: refused without the override, allowed with an audited one.
select throws_ok($$select public.deliver_invoice('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000052')$$,'P0001','Expired lots cannot be sold without an override','expired lot cannot be sold');
select is(pg_temp.lot('LOT-B'),3::numeric,'refused sale leaves lots unchanged');
select throws_ok($$select public.deliver_invoice_expired_override('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000052',' ')$$,'P0001','Override reason required','override needs a reason');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"c3100000-0000-4000-8000-000000000002"}',true);
set local role authenticated;
select throws_ok($$select public.deliver_invoice_expired_override('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000052','Synthetic clearance')$$,'P0001','Only owners and admins may sell expired lots','member cannot override');
select throws_ok($$select pg_temp.receive(14,15,'LOT-C',5)$$,'P0001','Only owners and admins may manage purchases','member cannot receive lots');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"c3100000-0000-4000-8000-000000000001"}',true);
set local role authenticated;
select public.deliver_invoice_expired_override('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000052','Synthetic clearance');
select is(pg_temp.picked('c3100000-0000-4000-8000-000000000052'),'LOT-Xx4.000','override sells the expired lot first');
select is((select meta->>'reason' from public.audit_log where entity_id='c3100000-0000-4000-8000-000000000052' and action='expired_lot_override'),'Synthetic clearance','override reason is audited');
select is(coalesce(current_setting('bbn.expired_lot_override',true),''),'','override flag is cleared');

-- Returns go back to the lot they left; transfers carry lot and expiry.
select public.return_invoice_delivery('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000051',
  (select id from public.stock_moves where source_id='c3100000-0000-4000-8000-000000000051' and kind='delivery'),2);
select is(pg_temp.lot('LOT-A'),2::numeric,'customer return restores the earliest lot of the delivery');
select set_config('test.second',public.save_warehouse('c3100000-0000-4000-8000-000000000010',null,'LOT2','Synthetic second store',null,false,true)::text,true);
select public.transfer_stock('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000030',current_setting('test.main')::uuid,current_setting('test.second')::uuid,3,'Synthetic rebalance',gen_random_uuid());
select is(pg_temp.lot('LOT-A','test.second'),2::numeric,'transfer carries the earliest lot');
select is(pg_temp.lot('LOT-B','test.second'),1::numeric,'transfer continues with the next lot');
select is((select expiry_date from public.stock_lots where lot_number='LOT-B' and warehouse_id=current_setting('test.second')::uuid),current_setting('test.today')::date+60,'transfer keeps the expiry date');
select is(pg_temp.lot('LOT-B'),2::numeric,'transfer reduces the source lot');

-- Stock without a lot is untracked and leaves before any lot.
select pg_temp.receive(14,16,null,null);
select public.deliver_invoice('c3100000-0000-4000-8000-000000000010','c3100000-0000-4000-8000-000000000053');
select is(pg_temp.picked('c3100000-0000-4000-8000-000000000053'),'LOT-Bx1.000','untracked stock leaves before lots');
select is((select sum(l.quantity) from public.stock_lots l where l.warehouse_id=current_setting('test.main')::uuid),
  (select quantity from public.stock_balances where product_id='c3100000-0000-4000-8000-000000000030' and warehouse_id=current_setting('test.main')::uuid),'lots reconcile to the stock balance');
select throws_ok($$update public.stock_lots set expiry_date=null$$,'42501',null,'lots are changed only by stock commands');
reset role;

select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"c3100000-0000-4000-8000-000000000003"}',true);
set local role authenticated;
select is((select count(*)::int from public.stock_lots),0,'another workspace cannot read lots');
select is((select count(*)::int from public.stock_lot_moves),0,'another workspace cannot read lot moves');
reset role;
select ok(not has_function_privilege('anon','public.receive_purchase_order_lots(uuid,uuid,jsonb,uuid,date)','execute'),'anonymous lot receipt denied');
select ok(not has_function_privilege('anon','public.deliver_invoice_expired_override(uuid,uuid,text,uuid,jsonb,date)','execute'),'anonymous override denied');
select ok(not has_function_privilege('authenticated','private.fefo_allocation(uuid,uuid,uuid,numeric,boolean)','execute'),'allocation helper is not a user capability');
select * from finish();rollback;
