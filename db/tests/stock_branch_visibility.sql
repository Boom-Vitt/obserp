-- Stock visibility by branch (owner answer of 2026-12-11 on item 266, reading B; 20261231099500): a stock reader bound
-- to a branch sees only that branch's warehouses, never one without a branch; staff not bound to a branch see the
-- whole organisation (item 184). Synthetic rows only.
begin;
create extension if not exists pgtap with schema extensions;
select plan(11);
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('26600500-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(n),
    'aal','aal2','session_id',pg_temp.k(n+100))::text,true)
$$;
-- Warehouse codes a table shows the caller, through each row's own warehouse column.
create function pg_temp.seen(q text) returns text language plpgsql as $$
declare r text;
begin
  execute 'select coalesce(string_agg(distinct w.code,'','' order by w.code),'''') from ('||q||') x(wid)'
    ||' join public.warehouses w on w.id=x.wid' into r;
  return r;
end $$;

-- 1 owner (unbound), 2 admin (approves bindings), 3 reader bound to 00001, 4 reader bound to nothing.
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,4) n;
insert into auth.sessions(id,user_id,created_at,updated_at) select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,4) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values (pg_temp.k(10),'Stock branch test','stock-branch-visibility-test');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum
  from generate_series(1,4) n;
insert into public.org_branches(org_id,branch_code,name) values (pg_temp.k(10),'00001','B1'),(pg_temp.k(10),'00002','B2')
  on conflict do nothing;
insert into public.org_sites(org_id,site_code,name) values (pg_temp.k(10),'00001','B1') on conflict do nothing;
insert into public.products(id,org_id,sku,name,is_stockable) values (pg_temp.k(20),pg_temp.k(10),'P','P',true);
insert into public.warehouses(id,org_id,code,name,home_branch) values
  (pg_temp.k(31),pg_temp.k(10),'W1','W1','00001'),(pg_temp.k(32),pg_temp.k(10),'W2','W2','00002'),
  (pg_temp.k(33),pg_temp.k(10),'W3','W3',null);
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity)
  select pg_temp.k(10),pg_temp.k(20),pg_temp.k(n),5 from generate_series(31,33) n;
insert into public.stock_lots(org_id,product_id,warehouse_id,lot_number,quantity)
  select pg_temp.k(10),pg_temp.k(20),pg_temp.k(n),'L'||n,5 from generate_series(31,33) n;
insert into public.warehouse_reorder_rules(org_id,product_id,warehouse_id,reorder_min,reorder_max)
  select pg_temp.k(10),pg_temp.k(20),pg_temp.k(n),1,9 from generate_series(31,33) n;
-- W2 to W1 shows from the 00001 end; W2 to W3 touches no 00001 warehouse.
insert into public.stock_transfers(org_id,key,product_id,from_warehouse_id,to_warehouse_id,quantity,reason) values
  (pg_temp.k(10),pg_temp.k(41),pg_temp.k(20),pg_temp.k(32),pg_temp.k(31),1,'synthetic'),
  (pg_temp.k(10),pg_temp.k(42),pg_temp.k(20),pg_temp.k(32),pg_temp.k(33),1,'synthetic');

select is((select count(*)::int from pg_policies where schemaname='public' and permissive='RESTRICTIVE' and cmd='SELECT'
    and policyname=tablename||'_branch_scope' and tablename in ('warehouses','stock_balances','stock_lots','stock_moves',
    'stock_counts','stocktake_sessions','warehouse_reorder_rules','stock_documents','stock_transfers','stock_lot_moves',
    'stock_document_lines','stocktake_lines')),12,'every stock table carries the branch rule');

set local role authenticated;
select pg_temp.actor(1);
select public.save_custom_role(pg_temp.k(10),null,'Stock reader','Stock reader','{inventory:access}') as reader \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),array[:'reader']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),array[:'reader']);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values(pg_temp.k(10),pg_temp.k(3),:'reader','{00001}');
select pg_temp.actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10);

select pg_temp.actor(3);
select is(pg_temp.seen('select id from public.warehouses'),'W1','bound reader: warehouses of its branch only, never MAIN or W3 without a branch');
select is(pg_temp.seen('select warehouse_id from public.stock_balances'),'W1','bound reader: balances of its branch only');
select is(pg_temp.seen('select warehouse_id from public.stock_lots'),'W1','bound reader: lots of its branch only');
select is(pg_temp.seen('select warehouse_id from public.warehouse_reorder_rules'),'W1','bound reader: reorder rules of its branch only');
select is((select string_agg(key::text,',') from public.stock_transfers),pg_temp.k(41)::text,'bound reader: a transfer shows only with an end in its branch');
select is(pg_temp.seen('select warehouse_id from public.stock_on_hand'),'W1','bound reader: the on-hand view follows the rule');

select pg_temp.actor(4);
select is(pg_temp.seen('select id from public.warehouses'),'MAIN,W1,W2,W3','unbound reader: the whole organisation, the default MAIN warehouse included');
select is(pg_temp.seen('select warehouse_id from public.stock_lots'),'W1,W2,W3','unbound reader: every lot');
select is((select count(*)::int from public.stock_transfers),2,'unbound reader: every transfer');

select pg_temp.actor(1);
select is(pg_temp.seen('select warehouse_id from public.stock_balances'),'W1,W2,W3','owner: every balance');

select * from finish();
rollback;
