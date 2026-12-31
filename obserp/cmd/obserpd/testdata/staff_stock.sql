-- Staff stock fixture: 10 owner, 11 a plain member (the default role every staff login holds), 12-17 the six manager
-- roles, 18 warehouse, 19 drug_store, 20 grp_exec and 21 site_exec. Every non-owner keeps the member role the
-- membership trigger adds. One warehouse, one stockable product with 37 on hand and one lot with an expiry date.
-- Commander ruling 2026-12-08: stock is read through an active branch binding (#1010 scopes a stock row by its
-- warehouse's branch). WSTK sits at 00001, where 12-19 and 21 are bound; 20 (grp_exec) is bound to 00001 and 00002.
-- W2 at 00002 holds STK-7732 (12) and W3 at 00003 holds STK-7733 (5), for the two-site case.
create function pg_temp.ssid(n int) returns uuid language sql immutable as $$
  select ('c0910000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.ssid(1),'Staff stock test','staff-stock-test');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.ssid(n),'staffstock'||n||'@synthetic.invalid',now() from generate_series(10,21) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.ssid(1),pg_temp.ssid(n),
  (case n when 10 then 'owner' else 'member' end)::public.role_enum from generate_series(10,21) n;
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.ssid(1),pg_temp.ssid(12),'dept_manager'),(pg_temp.ssid(1),pg_temp.ssid(13),'procurement_mgr'),
  (pg_temp.ssid(1),pg_temp.ssid(14),'acct_manager'),(pg_temp.ssid(1),pg_temp.ssid(15),'crm_manager'),
  (pg_temp.ssid(1),pg_temp.ssid(16),'hr_manager'),(pg_temp.ssid(1),pg_temp.ssid(17),'project_manager'),
  (pg_temp.ssid(1),pg_temp.ssid(18),'warehouse'),(pg_temp.ssid(1),pg_temp.ssid(19),'drug_store'),
  (pg_temp.ssid(1),pg_temp.ssid(20),'grp_exec'),(pg_temp.ssid(1),pg_temp.ssid(21),'site_exec');
insert into public.org_branches(org_id,branch_code,name) values
  (pg_temp.ssid(1),'00001','Branch 1'),(pg_temp.ssid(1),'00002','Branch 2'),(pg_temp.ssid(1),'00003','Branch 3');
insert into public.warehouses(id,org_id,code,name,home_branch) values (pg_temp.ssid(30),pg_temp.ssid(1),'WSTK','คลังทดสอบ','00001'),
  (pg_temp.ssid(33),pg_temp.ssid(1),'W2','คลังสาขา 2','00002'),(pg_temp.ssid(34),pg_temp.ssid(1),'W3','คลังสาขา 3','00003');
-- The binding's maker-checker approval is not under test here.
alter table public.staff_role_bindings disable trigger user;
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,active,requested_by,approved_by)
  select pg_temp.ssid(1),u.user_id,u.role_key,case u.role_key when 'grp_exec' then '{00001,00002}'::text[] else '{00001}' end,
    true,pg_temp.ssid(11),pg_temp.ssid(10)
  from public.user_roles u where u.org_id=pg_temp.ssid(1) and u.role_key not in ('owner','admin','member');
alter table public.staff_role_bindings enable trigger user;
insert into public.products(id,org_id,sku,name,unit,is_stockable,cost_satang)
  values (pg_temp.ssid(31),pg_temp.ssid(1),'STK-7731','ยาทดสอบสต็อก','box',true,1000),
    (pg_temp.ssid(35),pg_temp.ssid(1),'STK-7732','ยาสาขาสอง','box',true,2000),
    (pg_temp.ssid(36),pg_temp.ssid(1),'STK-7733','ยาสาขาสาม','box',true,3000);
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity,average_cost)
  values (pg_temp.ssid(1),pg_temp.ssid(31),pg_temp.ssid(30),37,1000),(pg_temp.ssid(1),pg_temp.ssid(35),pg_temp.ssid(33),12,2000),
    (pg_temp.ssid(1),pg_temp.ssid(36),pg_temp.ssid(34),5,3000);
insert into public.stock_lots(id,org_id,product_id,warehouse_id,lot_number,expiry_date,quantity)
  values (pg_temp.ssid(32),pg_temp.ssid(1),pg_temp.ssid(31),pg_temp.ssid(30),'LOT-7731',current_date+20,37);
