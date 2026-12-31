-- Read projections used by the public inventory, HR directory and reports APIs.
begin;
select plan(9);
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('d6420000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.k(n),'role','authenticated',
    'session_id',pg_temp.k(n+100),'aal','aal2')::text,true)
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,4) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,4) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values(pg_temp.k(10),'Read test','r6-read-test'),(pg_temp.k(11),'Peer','r6-read-peer');
insert into public.memberships(org_id,user_id,role) select pg_temp.k(10),pg_temp.k(n),
  (case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum from generate_series(1,4) n;
insert into public.org_sites values(pg_temp.k(10),'00001','North');
insert into public.org_branches(org_id,branch_code,name) values(pg_temp.k(10),'00001','North'),(pg_temp.k(10),'00002','South');
insert into public.products(id,org_id,name,sku,type,is_stockable,home_branch)
  select pg_temp.k(n),pg_temp.k(o),'Item '||n,'SKU-'||n,'goods',stock,branch from (values
    (20,10,true,null),(21,10,true,'00001'),(22,10,true,'00002'),(23,11,true,null),(24,10,false,null)) r(n,o,stock,branch);
-- Stock follows the warehouse branch, not the product's home branch: 40 has no branch, 41 is 00001, 42 is 00002.
insert into public.warehouses(id,org_id,code,name,home_branch) select pg_temp.k(n),pg_temp.k(o),'W'||n,'Warehouse '||n,branch
  from (values (40,10,null),(41,10,'00001'),(42,10,'00002'),(43,11,null)) w(n,o,branch);
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity) select pg_temp.k(o),pg_temp.k(p),pg_temp.k(w),5
  from (values (10,20,40),(10,20,41),(10,21,42),(10,22,41),(10,24,41),(11,23,43)) b(o,p,w);
insert into public.report_schedules(id,org_id,created_by,name,cadence,starts_on,next_run_on,recipient_ids,lang)
  select pg_temp.k(n),pg_temp.k(o),pg_temp.k(u),'Schedule','daily',current_date,current_date,array[pg_temp.k(u)],'en'
  from (values (30,10,4),(31,10,1),(32,11,4)) s(n,o,u);

set local role authenticated;
select pg_temp.act(1);
select is((select count(*) from public.erp_inventory_item_directory),4::bigint,'the owner gets every stockable row, warehouses without a branch included');
select public.save_custom_role(pg_temp.k(10),null,'Inventory reader','Inventory reader','{inventory:access}') as reader \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),array[:'reader']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),'{tax_accountant}');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.k(10),pg_temp.k(3),:'reader','{00001}');
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10) and user_id=pg_temp.k(3);
select pg_temp.act(3);
select results_eq('select id from public.erp_inventory_item_directory order by id',
  $$values (pg_temp.k(20)::text||':'||pg_temp.k(41)::text), (pg_temp.k(22)::text||':'||pg_temp.k(41)::text)$$,
  'a stock reader bound to 00001 gets stockable rows in its branch''s warehouses, whatever the product home branch, and no warehouse without a branch');
select is((select count(*) from public.products where org_id=pg_temp.k(10)),0::bigint,'full product list requires its own grant');
select is((select count(*) from private.erp_inventory_directory(pg_temp.k(11))),0::bigint,'an explicit peer organization returns no items');
select pg_temp.act(4);
select results_eq('select id from public.erp_own_report_schedules','select pg_temp.k(30)',
  'a reports-only member gets their own schedule in their organization');
select is((select count(*) from public.erp_inventory_item_directory),0::bigint,'reports do not grant inventory visibility');
select ok(has_column_privilege('authenticated','public.hr_ssf_employees','home_branch','select'),'HR branch predicates are readable');
select ok(not has_column_privilege('authenticated','public.hr_ssf_employees','ssf_number','select') and
  not has_column_privilege('authenticated','public.hr_ssf_employees','ssf_ciphertext','select') and
  not has_column_privilege('authenticated','public.hr_ssf_employees','ssf_lookup','select'),'SSF protected columns remain restricted');
select ok(not has_table_privilege('authenticated','public.erp_inventory_item_directory','insert') and
  not has_table_privilege('authenticated','public.erp_own_report_schedules','update'),'both projections are read-only');
select * from finish(true);
rollback;
