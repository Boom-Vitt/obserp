begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.wr_id(n integer) returns uuid language sql immutable as $$
  select ('d3110000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;

insert into auth.users(id) values
  (pg_temp.wr_id(1)),
  (pg_temp.wr_id(2)),
  (pg_temp.wr_id(3)),
  (pg_temp.wr_id(4));

insert into public.organizations(id, name, slug) values
  (pg_temp.wr_id(10), 'Synthetic Reorder Org', 'synthetic-reorder-org'),
  (pg_temp.wr_id(11), 'Synthetic Other Org', 'synthetic-reorder-other');

insert into public.memberships(org_id, user_id, role) values
  (pg_temp.wr_id(10), pg_temp.wr_id(1), 'owner'),
  (pg_temp.wr_id(10), pg_temp.wr_id(2), 'member'),
  (pg_temp.wr_id(10), pg_temp.wr_id(3), 'member'),
  (pg_temp.wr_id(11), pg_temp.wr_id(4), 'owner');

insert into public.org_settings(org_id) values
  (pg_temp.wr_id(10)),
  (pg_temp.wr_id(11));

-- Assign wr_id(3) to sales role (which lacks inventory:access).
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.wr_id(1))::text, true);
set local role authenticated;
select public.set_member_roles(pg_temp.wr_id(10), pg_temp.wr_id(3), array['sales']);
reset role;

insert into public.vendors(id, org_id, name) values
  (pg_temp.wr_id(20), pg_temp.wr_id(10), 'Synthetic Vendor Alpha'),
  (pg_temp.wr_id(21), pg_temp.wr_id(10), 'Synthetic Vendor Beta'),
  (pg_temp.wr_id(22), pg_temp.wr_id(11), 'Synthetic Foreign Vendor');

insert into public.products(id, org_id, name, type, unit, is_stockable, cost_satang, reorder_min, reorder_qty, default_vendor_id) values
  (pg_temp.wr_id(30), pg_temp.wr_id(10), 'Synthetic Bolt Pack', 'goods', 'box', true, 25000, 100, 100, pg_temp.wr_id(20)),
  (pg_temp.wr_id(31), pg_temp.wr_id(10), 'Synthetic Cable Roll', 'goods', 'roll', true, 80000, 5, 12, pg_temp.wr_id(20)),
  (pg_temp.wr_id(32), pg_temp.wr_id(10), 'Synthetic Consulting', 'service', 'hour', false, 0, 0, 0, null);

insert into public.product_vendor_lead_times(org_id, product_id, vendor_id, lead_days) values
  (pg_temp.wr_id(10), pg_temp.wr_id(31), pg_temp.wr_id(20), 6);

select set_config(
  'test.main_wh',
  (select id::text from public.warehouses where org_id = pg_temp.wr_id(10) and is_default),
  true
);

insert into public.warehouses(id, org_id, code, name, is_default, active) values
  (pg_temp.wr_id(41), pg_temp.wr_id(10), 'BRANCH', 'Branch Warehouse', false, true);

-- RLS and force row level security checks
select ok(
  (select relrowsecurity and relforcerowsecurity from pg_class where oid = 'public.warehouse_reorder_rules'::regclass),
  'warehouse_reorder_rules enables and forces RLS'
);
select ok(
  (select relrowsecurity and relforcerowsecurity from pg_class where oid = 'public.purchase_item_warehouses'::regclass),
  'purchase_item_warehouses enables and forces RLS'
);

-- Sales member without inventory:access is denied server-side
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.wr_id(3))::text, true);
set local role authenticated;
select throws_ok(
  $$select * from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12')$$,
  'P0001', 'Inventory access required',
  'member without inventory:access cannot read replenishment plan'
);
select throws_ok(
  $$select public.save_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(30), current_setting('test.main_wh')::uuid, 10, 30, 5, pg_temp.wr_id(20), 4, true)$$,
  'P0001', 'Only owners and admins may manage inventory',
  'sales member cannot save warehouse reorder rule'
);
reset role;

-- Staff member (base role member) with inventory:access can read plan but cannot mutate rules or create POs
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.wr_id(2))::text, true);
set local role authenticated;
select throws_ok(
  $$select public.save_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(30), current_setting('test.main_wh')::uuid, 10, 30, 5, pg_temp.wr_id(20), 4, true)$$,
  'P0001', 'Only owners and admins may manage inventory',
  'non-admin member cannot save warehouse reorder rule'
);
select throws_ok(
  $$select * from public.create_replenishment_pos(pg_temp.wr_id(10))$$,
  'P0001', 'Only owners and admins may manage inventory',
  'non-admin member cannot create suggested purchase orders'
);
select throws_ok(
  $$insert into public.warehouse_reorder_rules(org_id, product_id, warehouse_id, reorder_min, reorder_max, reorder_qty)
    values (pg_temp.wr_id(10), pg_temp.wr_id(30), current_setting('test.main_wh')::uuid, 5, 10, 5)$$,
  '42501', null,
  'direct table insert into warehouse_reorder_rules is denied'
);
reset role;

-- Owner configures per-warehouse min/max rules and initial stock
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.wr_id(1))::text, true);
set local role authenticated;

select throws_ok(
  $$select public.save_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(30), current_setting('test.main_wh')::uuid, 25, 20, 5, pg_temp.wr_id(20), 4, true)$$,
  'P0001', 'Valid replenishment rule required',
  'reorder_max below reorder_min is rejected'
);
select throws_ok(
  $$select public.save_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(32), current_setting('test.main_wh')::uuid, 5, 10, 5, pg_temp.wr_id(20), 4, true)$$,
  'P0001', 'Stockable product unavailable',
  'non-stockable service product is rejected'
);
select throws_ok(
  $$select public.save_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(30), current_setting('test.main_wh')::uuid, 5, 10, 5, pg_temp.wr_id(22), 4, true)$$,
  'P0001', 'Active workspace vendor required',
  'cross-workspace vendor is rejected'
);

select lives_ok(
  $$select public.save_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(30), current_setting('test.main_wh')::uuid, 10, 30, 5, pg_temp.wr_id(20), 4, true)$$,
  'owner saves main warehouse min/max rule'
);
select lives_ok(
  $$select public.save_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(30), pg_temp.wr_id(41), 8, 20, 15, pg_temp.wr_id(21), 9, true)$$,
  'owner saves branch warehouse min/max rule with distinct preferred vendor'
);

-- Stock in MAIN = 6 (< min 10 -> order max(5, 30 - 6) = 24); Stock in BRANCH = 8 (== min 8 -> no order yet)
select public.adjust_stock(pg_temp.wr_id(10), pg_temp.wr_id(30), current_setting('test.main_wh')::uuid, 6, 'Synthetic opening stock main', gen_random_uuid(), 25000);
select public.adjust_stock(pg_temp.wr_id(10), pg_temp.wr_id(30), pg_temp.wr_id(41), 8, 'Synthetic opening stock branch', gen_random_uuid(), 25000);

select is(
  (select count(*)::int from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12') where product_id = pg_temp.wr_id(30)),
  1,
  'only warehouse strictly below reorder_min appears (exact min boundary does not trigger) and product fallback is suppressed'
);
select is(
  (select order_quantity from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12') where product_id = pg_temp.wr_id(30) and warehouse_id = current_setting('test.main_wh')::uuid),
  24::numeric,
  'main warehouse tops up to reorder_max (30 - 6 = 24 > reorder_qty 5)'
);
select is(
  (select expected_date::text from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12') where product_id = pg_temp.wr_id(30) and warehouse_id = current_setting('test.main_wh')::uuid),
  '2026-11-16',
  'main warehouse suggestion uses 4-day lead time'
);

-- Reduce BRANCH stock from 8 down to counted 7 (< min 8 -> shortfall to max is 20 - 7 = 13, but reorder_qty = 15 wins)
select public.adjust_stock(pg_temp.wr_id(10), pg_temp.wr_id(30), pg_temp.wr_id(41), 7, 'Synthetic recount branch', gen_random_uuid());

select is(
  (select order_quantity from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12') where product_id = pg_temp.wr_id(30) and warehouse_id = pg_temp.wr_id(41)),
  15::numeric,
  'branch warehouse respects minimum reorder_qty (15 > 20 - 7)'
);
select is(
  (select expected_date::text from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12') where product_id = pg_temp.wr_id(30) and warehouse_id = pg_temp.wr_id(41)),
  '2026-11-21',
  'branch warehouse suggestion uses 9-day lead time'
);
select is(
  (select order_quantity from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12') where product_id = pg_temp.wr_id(31) and warehouse_id is null),
  12::numeric,
  'product without warehouse rules still uses product-level fallback rule'
);

-- Cross-workspace isolation check
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.wr_id(4))::text, true);
set local role authenticated;
select is(
  (select count(*)::int from public.warehouse_reorder_rules where org_id = pg_temp.wr_id(10)),
  0,
  'other workspace owner cannot read warehouse_reorder_rules'
);
reset role;

-- One-click draft PO creation grouped by preferred vendor
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.wr_id(1))::text, true);
set local role authenticated;

select is(
  (select count(*)::int from public.create_replenishment_pos(pg_temp.wr_id(10))),
  2,
  'one-click replenishment creates one draft PO per preferred vendor'
);

select is(
  (select array_agg(distinct status::text) from public.purchase_orders where org_id = pg_temp.wr_id(10)),
  array['draft'],
  'created POs remain in draft status and are never auto-sent'
);
select is(
  (select count(*)::int from public.purchase_orders where org_id = pg_temp.wr_id(10) and (rfq_delivery_key is not null or rfq_delivered_at is not null)),
  0,
  'draft POs have no RFQ delivery claim or sent timestamp'
);
select is(
  (select expected_date from public.purchase_orders where org_id = pg_temp.wr_id(10) and vendor_id = pg_temp.wr_id(20)),
  (now() at time zone 'Asia/Bangkok')::date + 6,
  'Vendor Alpha draft PO uses longest line lead time (max of 4 and 6 days)'
);
select is(
  (select expected_date from public.purchase_orders where org_id = pg_temp.wr_id(10) and vendor_id = pg_temp.wr_id(21)),
  (now() at time zone 'Asia/Bangkok')::date + 9,
  'Vendor Beta draft PO uses 9-day lead time'
);
select is(
  (select count(*)::int from public.purchase_item_warehouses where org_id = pg_temp.wr_id(10)),
  2,
  'warehouse-scoped PO lines record destination warehouse in purchase_item_warehouses'
);

-- Now on_order covers all shortfalls, so replenishment_plan is empty and second click is refused
select is(
  (select count(*)::int from public.replenishment_plan(pg_temp.wr_id(10))),
  0,
  'open draft POs count as on_order per warehouse and satisfy all suggestions'
);
select throws_ok(
  $$select * from public.create_replenishment_pos(pg_temp.wr_id(10))$$,
  'P0001', 'No products require replenishment',
  'second one-click run creates no duplicate draft POs when on_order covers shortfalls'
);

-- Cancelling Vendor Beta PO re-exposes ONLY BRANCH shortfall while MAIN stays covered by Vendor Alpha PO
select public.transition_purchase_order(
  pg_temp.wr_id(10),
  (select id from public.purchase_orders where org_id = pg_temp.wr_id(10) and vendor_id = pg_temp.wr_id(21)),
  'cancelled'
);
select is(
  (select array_agg(warehouse_code) from public.replenishment_plan(pg_temp.wr_id(10), '2026-11-12')),
  array['BRANCH'],
  'per-warehouse on_order tracking isolates BRANCH shortfall from MAIN open draft PO'
);

-- Delete warehouse rule works and logs audit event
select lives_ok(
  $$select public.delete_warehouse_reorder_rule(pg_temp.wr_id(10), pg_temp.wr_id(30), pg_temp.wr_id(41))$$,
  'owner deletes branch warehouse reorder rule'
);
select is(
  (select count(*)::int from public.warehouse_reorder_rules where org_id = pg_temp.wr_id(10) and warehouse_id = pg_temp.wr_id(41)),
  0,
  'deleted warehouse rule is removed'
);
reset role;

select is(
  (select count(*)::int from public.outbound_events where org_id = pg_temp.wr_id(10)),
  0,
  'no outbound email or webhook events are queued by draft PO creation'
);

select * from finish(true);
rollback;
