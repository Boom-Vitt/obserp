-- Stock access (item 184, owner rule 12-07): one stockable product, one warehouse and one lot expiring in 30 days.
-- Users: 10 owner, 11 plain member, 12 member+dpo, 13 +warehouse, 14 +drug_store, 15 internal_audit only,
-- 16 +production_planner, 17 +dept_manager, 18 admin, 19 +sales.
update private.authentication_policy set totp_required=false where singleton;
create function pg_temp.sa_id(n int) returns uuid language sql immutable as $$
  select ('c1842000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.sa_id(1),'Stock access test','stock-access-test');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.sa_id(n),'r184s'||n||'@synthetic.invalid',now() from generate_series(10,19) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.sa_id(1),pg_temp.sa_id(n),
  (case n when 10 then 'owner' when 18 then 'admin' else 'member' end)::public.role_enum from generate_series(10,19) n;
-- An auditor may hold no mutating grant, so 15 holds internal_audit without the member role.
delete from public.user_roles where user_id=pg_temp.sa_id(15);
insert into public.user_roles(org_id,user_id,role_key)
  select pg_temp.sa_id(1),pg_temp.sa_id(n),k from (values (12,'dpo'),(13,'warehouse'),(14,'drug_store'),(15,'internal_audit'),
    (16,'production_planner'),(17,'dept_manager'),(19,'sales')) v(n,k)
on conflict do nothing;
-- Job roles reach a branch-owned warehouse through a binding on its branch (as in inventory_on_hand.sql).
alter table public.staff_role_bindings disable trigger user;
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,active,requested_by,approved_by)
  select pg_temp.sa_id(1),pg_temp.sa_id(n),k,'{00001}',true,pg_temp.sa_id(18),pg_temp.sa_id(10) from (values (13,'warehouse'),(14,'drug_store'),
    (15,'internal_audit'),(16,'production_planner'),(17,'dept_manager')) v(n,k);
alter table public.staff_role_bindings enable trigger user;
insert into auth.sessions(id,user_id,aal,not_after) select pg_temp.sa_id(n+100),pg_temp.sa_id(n),'aal1',now()+interval '1 hour' from generate_series(10,19) n;
select set_config('session_replication_role','replica',true);
insert into public.products(org_id,id,sku,name,type,is_stockable) values (pg_temp.sa_id(1),pg_temp.sa_id(20),'SKU-R184-N95','N95 mask R184','goods',true);
-- The demo inventory list reads stock_on_hand per branch-owned warehouse (erp_inventory_item_directory).
insert into public.org_branches(org_id,branch_code,name) values (pg_temp.sa_id(1),'00001','Main');
insert into public.warehouses(org_id,id,code,name,home_branch) values (pg_temp.sa_id(1),pg_temp.sa_id(21),'WH-R184','Stock access warehouse','00001');
insert into public.stock_lots(org_id,id,product_id,warehouse_id,lot_number,expiry_date,quantity)
  values (pg_temp.sa_id(1),pg_temp.sa_id(22),pg_temp.sa_id(20),pg_temp.sa_id(21),'LOT-N95-30D',current_date+30,100);
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity,average_cost)
  values (pg_temp.sa_id(1),pg_temp.sa_id(20),pg_temp.sa_id(21),100,1500);
select set_config('session_replication_role','origin',true);
