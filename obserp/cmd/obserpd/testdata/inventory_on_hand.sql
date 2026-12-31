-- Inventory list fixture (20261231094300): 10 owner, 11 a warehouse role bound to branch 00001, 12 a plain member,
-- 13 a caller with no stock grant, 14 a warehouse role bound to branch 00003, which has no warehouse,
-- 15 a drug_store role bound to 00001 (stock rights, no finance or purchases access, so no stock value). P1 (home branch 00002, product reorder_min 999) has stock in W1 (00001) and
-- W2 (00002); P2 sits in W3, which has no branch.
create function pg_temp.ivid(n int) returns uuid language sql immutable as $$
  select ('c0943000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.ivid(1),'Inventory test','inventory-on-hand-test');
insert into public.org_branches(org_id,branch_code,name) values (pg_temp.ivid(1),'00001','North'),(pg_temp.ivid(1),'00002','South'),
  (pg_temp.ivid(1),'00003','East');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.ivid(n),'invoh'||n||'@synthetic.invalid',now() from generate_series(10,15) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.ivid(1),pg_temp.ivid(n),
  (case n when 10 then 'owner' else 'member' end)::public.role_enum from generate_series(10,15) n;
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.ivid(1),pg_temp.ivid(11),'warehouse'),
  (pg_temp.ivid(1),pg_temp.ivid(14),'warehouse'),(pg_temp.ivid(1),pg_temp.ivid(15),'drug_store');
-- The binding's maker-checker approval is not under test here.
alter table public.staff_role_bindings disable trigger user;
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,active,requested_by,approved_by)
  values (pg_temp.ivid(1),pg_temp.ivid(11),'warehouse','{00001}',true,pg_temp.ivid(13),pg_temp.ivid(10)),
  (pg_temp.ivid(1),pg_temp.ivid(14),'warehouse','{00003}',true,pg_temp.ivid(13),pg_temp.ivid(10)),
  (pg_temp.ivid(1),pg_temp.ivid(15),'drug_store','{00001}',true,pg_temp.ivid(13),pg_temp.ivid(10));
alter table public.staff_role_bindings enable trigger user;
delete from public.user_roles where org_id=pg_temp.ivid(1) and user_id=pg_temp.ivid(13);
-- 15 holds drug_store alone, like a branch drug store account: no member-wide role with finance access.
delete from public.user_roles where org_id=pg_temp.ivid(1) and user_id=pg_temp.ivid(15) and role_key<>'drug_store';
-- sales carries no inventory key; crm_manager now holds inventory:access (20261231098900), and unbound it reaches every warehouse.
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.ivid(1),pg_temp.ivid(13),'sales');
insert into public.products(id,org_id,sku,name,type,is_stockable,home_branch,reorder_min) values
  (pg_temp.ivid(20),pg_temp.ivid(1),'P1','Product one','goods',true,'00002',999),
  (pg_temp.ivid(21),pg_temp.ivid(1),'P2','Product two','goods',true,null,0);
insert into public.warehouses(id,org_id,code,name,home_branch) values
  (pg_temp.ivid(30),pg_temp.ivid(1),'W1','North store','00001'),
  (pg_temp.ivid(31),pg_temp.ivid(1),'W2','South store','00002'),
  (pg_temp.ivid(32),pg_temp.ivid(1),'W3','Unassigned store',null);
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity,average_cost) values
  (pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(30),7,1000),
  (pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(31),40,1000),
  (pg_temp.ivid(1),pg_temp.ivid(21),pg_temp.ivid(32),3,300);
insert into public.warehouse_reorder_rules(org_id,product_id,warehouse_id,reorder_min,reorder_max,reorder_qty,active) values
  (pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(30),10,50,20,true),
  (pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(31),5,50,20,true);
insert into public.stock_lots(id,org_id,product_id,warehouse_id,lot_number,expiry_date,quantity) values
  (pg_temp.ivid(40),pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(30),'LOT-NEAR',current_date+30,2),
  (pg_temp.ivid(41),pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(30),'LOT-FAR',current_date+200,3),
  (pg_temp.ivid(42),pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(30),'LOT-EMPTY',current_date+10,0),
  (pg_temp.ivid(43),pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(31),'LOT-OLD',current_date-5,1);
-- LOT-NEAR's recall trace: one receipt and one issue. The ledger's valuation and lot triggers are not under test;
-- the issue's note stands in for a patient reference that the trace must not carry.
alter table public.stock_moves disable trigger user;
alter table public.stock_lot_moves disable trigger user;
insert into public.stock_moves(id,org_id,product_id,warehouse_id,kind,quantity,unit_cost_satang,source_type,
    source_id,note,moved_at,balance_after,average_cost_after,stock_value_satang) values
  (pg_temp.ivid(50),pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(30),'receipt',5,1000,'purchase_order',pg_temp.ivid(60),
    null,'2026-11-01 09:00+07',5,1000,5000),
  (pg_temp.ivid(51),pg_temp.ivid(1),pg_temp.ivid(20),pg_temp.ivid(30),'delivery',3,1000,'invoice',pg_temp.ivid(61),
    'HN-PATIENT-0042','2026-11-05 09:00+07',2,1000,2000);
insert into public.stock_lot_moves(org_id,move_id,lot_id,quantity) values
  (pg_temp.ivid(1),pg_temp.ivid(50),pg_temp.ivid(40),5),(pg_temp.ivid(1),pg_temp.ivid(51),pg_temp.ivid(40),3);
alter table public.stock_moves enable trigger user;
alter table public.stock_lot_moves enable trigger user;
