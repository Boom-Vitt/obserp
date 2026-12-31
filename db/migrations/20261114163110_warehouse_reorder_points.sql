-- Per-product-and-warehouse min/max reorder points and one-click vendor-grouped draft POs (#311).
-- Extends existing replenishment rules and draft RFQ creation without auto-sending any PO.

begin;

create table public.warehouse_reorder_rules (
  org_id uuid not null references public.organizations(id) on delete cascade,
  product_id uuid not null,
  warehouse_id uuid not null,
  reorder_min numeric(12,3) not null check(reorder_min >= 0 and reorder_min <> 'NaN'::numeric),
  reorder_max numeric(12,3) not null check(reorder_max >= reorder_min and reorder_max <> 'NaN'::numeric),
  reorder_qty numeric(12,3) not null default 0 check(reorder_qty >= 0 and reorder_qty <> 'NaN'::numeric),
  preferred_vendor_id uuid,
  lead_days integer not null default 0 check(lead_days between 0 and 3650),
  active boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (org_id, product_id, warehouse_id),
  check(not active or reorder_max > 0 or reorder_qty > 0),
  foreign key (org_id, product_id) references public.products(org_id, id) on delete cascade,
  foreign key (org_id, warehouse_id) references public.warehouses(org_id, id) on delete cascade,
  foreign key (org_id, preferred_vendor_id) references public.vendors(org_id, id) on delete set null (preferred_vendor_id)
);

create index warehouse_reorder_rules_warehouse_fk_idx
  on public.warehouse_reorder_rules (org_id, warehouse_id);
create index warehouse_reorder_rules_vendor_fk_idx
  on public.warehouse_reorder_rules (org_id, preferred_vendor_id);

alter table public.warehouse_reorder_rules enable row level security;
alter table public.warehouse_reorder_rules force row level security;
revoke all on public.warehouse_reorder_rules from public, anon, authenticated, service_role;
grant select on public.warehouse_reorder_rules to authenticated, service_role;
create policy tenant_read on public.warehouse_reorder_rules
  for select to authenticated using (private.is_org_member(org_id));
create trigger guard_tenant_identity before update on public.warehouse_reorder_rules
  for each row execute function private.guard_tenant_identity();
create trigger set_updated_at before update on public.warehouse_reorder_rules
  for each row execute function public.set_updated_at();

create table public.purchase_item_warehouses (
  org_id uuid not null references public.organizations(id) on delete cascade,
  line_id uuid not null,
  warehouse_id uuid not null,
  primary key (org_id, line_id),
  foreign key (org_id, line_id) references public.purchase_order_items(org_id, id) on delete cascade,
  foreign key (org_id, warehouse_id) references public.warehouses(org_id, id) on delete cascade
);

create index purchase_item_warehouses_warehouse_fk_idx
  on public.purchase_item_warehouses (org_id, warehouse_id);

alter table public.purchase_item_warehouses enable row level security;
alter table public.purchase_item_warehouses force row level security;
revoke all on public.purchase_item_warehouses from public, anon, authenticated, service_role;
grant select on public.purchase_item_warehouses to authenticated, service_role;
create policy tenant_read on public.purchase_item_warehouses
  for select to authenticated using (private.is_org_member(org_id));
create trigger guard_tenant_identity before update on public.purchase_item_warehouses
  for each row execute function private.guard_tenant_identity();

create view public.warehouse_inventory_forecast with (security_invoker = true) as
select
  i.org_id,
  i.product_id,
  coalesce(iw.warehouse_id, dw.id) as warehouse_id,
  sum(greatest(i.quantity - i.received_quantity, 0)) as on_order
from public.purchase_order_items i
join public.purchase_orders o
  on o.org_id = i.org_id and o.id = i.purchase_order_id
left join public.purchase_item_warehouses iw
  on iw.org_id = i.org_id and iw.line_id = i.id
left join public.warehouses dw
  on dw.org_id = i.org_id and dw.is_default and dw.active and iw.warehouse_id is null
where i.product_id is not null
  and o.status::text in ('draft', 'sent', 'confirmed')
  and i.quantity > i.received_quantity
  and coalesce(iw.warehouse_id, dw.id) is not null
group by i.org_id, i.product_id, coalesce(iw.warehouse_id, dw.id);

revoke all on public.warehouse_inventory_forecast from public, anon;
grant select on public.warehouse_inventory_forecast to authenticated, service_role;

create function public.save_warehouse_reorder_rule(
  p_org_id uuid,
  p_product_id uuid,
  p_warehouse_id uuid,
  p_min numeric,
  p_max numeric,
  p_quantity numeric default 0,
  p_vendor_id uuid default null,
  p_lead_days integer default 0,
  p_active boolean default true
)
returns void language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) or not ('inventory:access' = any(public.my_permissions(p_org_id))) then
    raise exception 'Only owners and admins may manage inventory';
  end if;
  if p_min is null or p_min = 'NaN'::numeric or p_min < 0 or p_min > 999999999.999 or p_min <> round(p_min, 3)
    or p_max is null or p_max = 'NaN'::numeric or p_max < p_min or p_max > 999999999.999 or p_max <> round(p_max, 3)
    or p_quantity is null or p_quantity = 'NaN'::numeric or p_quantity < 0 or p_quantity > 999999999.999 or p_quantity <> round(p_quantity, 3)
    or p_lead_days is null or p_lead_days not between 0 and 3650
    or p_active is null or (p_active and p_max <= 0 and p_quantity <= 0) then
    raise exception 'Valid replenishment rule required';
  end if;
  if p_vendor_id is not null and not exists(
    select 1 from public.vendors where org_id = p_org_id and id = p_vendor_id and active for share
  ) then
    raise exception 'Active workspace vendor required';
  end if;
  perform id from public.products where org_id = p_org_id and id = p_product_id and is_stockable for no key update;
  if not found then
    raise exception 'Stockable product unavailable';
  end if;
  perform id from public.warehouses
    where org_id = p_org_id and id = p_warehouse_id and (not p_active or active)
    for share;
  if not found then
    raise exception 'Active workspace warehouse required';
  end if;
  insert into public.warehouse_reorder_rules(
    org_id, product_id, warehouse_id, reorder_min, reorder_max, reorder_qty, preferred_vendor_id, lead_days, active
  )
  values (
    p_org_id, p_product_id, p_warehouse_id, p_min, p_max, p_quantity, p_vendor_id, p_lead_days, p_active
  )
  on conflict (org_id, product_id, warehouse_id) do update set
    reorder_min = excluded.reorder_min,
    reorder_max = excluded.reorder_max,
    reorder_qty = excluded.reorder_qty,
    preferred_vendor_id = excluded.preferred_vendor_id,
    lead_days = excluded.lead_days,
    active = excluded.active;
  if p_vendor_id is not null then
    insert into public.product_vendor_lead_times(org_id, product_id, vendor_id, lead_days)
    values (p_org_id, p_product_id, p_vendor_id, p_lead_days)
    on conflict (org_id, product_id, vendor_id) do update set lead_days = excluded.lead_days;
  end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id, auth.uid(), 'product', p_product_id, 'warehouse_reorder_updated', 'Updated warehouse reorder rule',
    jsonb_build_object(
      'warehouseId', p_warehouse_id, 'vendorId', p_vendor_id,
      'min', p_min, 'max', p_max, 'reorderQty', p_quantity,
      'leadDays', p_lead_days, 'active', p_active
    )
  );
end;
$$;
revoke all on function public.save_warehouse_reorder_rule(uuid, uuid, uuid, numeric, numeric, numeric, uuid, integer, boolean) from public, anon, service_role;
grant execute on function public.save_warehouse_reorder_rule(uuid, uuid, uuid, numeric, numeric, numeric, uuid, integer, boolean) to authenticated;

create function public.delete_warehouse_reorder_rule(
  p_org_id uuid,
  p_product_id uuid,
  p_warehouse_id uuid
)
returns void language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) or not ('inventory:access' = any(public.my_permissions(p_org_id))) then
    raise exception 'Only owners and admins may manage inventory';
  end if;
  delete from public.warehouse_reorder_rules
  where org_id = p_org_id and product_id = p_product_id and warehouse_id = p_warehouse_id;
  if found then
    insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), 'product', p_product_id, 'warehouse_reorder_deleted', 'Deleted warehouse reorder rule',
      jsonb_build_object('warehouseId', p_warehouse_id)
    );
  end if;
end;
$$;
revoke all on function public.delete_warehouse_reorder_rule(uuid, uuid, uuid) from public, anon, service_role;
grant execute on function public.delete_warehouse_reorder_rule(uuid, uuid, uuid) to authenticated;

drop function public.replenishment_plan(uuid, date);
create function public.replenishment_plan(
  p_org_id uuid,
  p_date date default (now() at time zone 'Asia/Bangkok')::date
)
returns table(
  product_id uuid,
  vendor_id uuid,
  product_name text,
  unit text,
  order_quantity numeric,
  unit_cost_satang bigint,
  lead_days integer,
  expected_date date,
  warehouse_id uuid,
  warehouse_code text,
  warehouse_name text,
  on_hand numeric,
  on_order numeric,
  reorder_min numeric,
  reorder_max numeric
)
language plpgsql stable security definer set search_path = '' as $$
begin
  if coalesce(auth.role(), '') <> 'service_role' then
    if not private.is_org_member(p_org_id) then
      raise exception 'Workspace membership required';
    end if;
    if not ('inventory:access' = any(public.my_permissions(p_org_id))) then
      raise exception 'Inventory access required';
    end if;
  end if;
  if p_date is null or not isfinite(p_date) then
    raise exception 'Valid replenishment date required';
  end if;
  return query
  select
    q.product_id, q.vendor_id, q.product_name, q.unit, q.order_quantity, q.unit_cost_satang,
    q.lead_days, q.expected_date, q.warehouse_id, q.warehouse_code, q.warehouse_name,
    q.on_hand, q.on_order, q.reorder_min, q.reorder_max
  from (
    select
      p.id as product_id,
      v.id as vendor_id,
      p.name as product_name,
      p.unit as unit,
      greatest(r.reorder_qty, r.reorder_max - coalesce(s.quantity, 0) - coalesce(wf.on_order, 0)) as order_quantity,
      p.cost_satang as unit_cost_satang,
      case when r.preferred_vendor_id is not null or r.lead_days > 0 then r.lead_days else coalesce(l.lead_days, 0) end as lead_days,
      p_date + (case when r.preferred_vendor_id is not null or r.lead_days > 0 then r.lead_days else coalesce(l.lead_days, 0) end) as expected_date,
      w.id as warehouse_id,
      w.code as warehouse_code,
      w.name as warehouse_name,
      coalesce(s.quantity, 0) as on_hand,
      coalesce(wf.on_order, 0) as on_order,
      r.reorder_min as reorder_min,
      r.reorder_max as reorder_max
    from public.warehouse_reorder_rules r
    join public.products p
      on p.org_id = r.org_id and p.id = r.product_id and p.active and p.is_stockable
    join public.warehouses w
      on w.org_id = r.org_id and w.id = r.warehouse_id and w.active
    join public.vendors v
      on v.org_id = r.org_id and v.id = coalesce(r.preferred_vendor_id, p.default_vendor_id) and v.active
    left join public.stock_on_hand s
      on s.org_id = r.org_id and s.product_id = r.product_id and s.warehouse_id = r.warehouse_id
    left join public.warehouse_inventory_forecast wf
      on wf.org_id = r.org_id and wf.product_id = r.product_id and wf.warehouse_id = r.warehouse_id
    left join public.product_vendor_lead_times l
      on l.org_id = r.org_id and l.product_id = r.product_id and l.vendor_id = v.id
    where r.org_id = p_org_id
      and r.active
      and coalesce(s.quantity, 0) + coalesce(wf.on_order, 0) < r.reorder_min
      and (r.reorder_max > 0 or r.reorder_qty > 0)

    union all

    select
      p.id as product_id,
      p.default_vendor_id as vendor_id,
      p.name as product_name,
      p.unit as unit,
      greatest(p.reorder_qty, p.reorder_min - s.quantity - f.on_order) as order_quantity,
      p.cost_satang as unit_cost_satang,
      coalesce(l.lead_days, 0) as lead_days,
      p_date + coalesce(l.lead_days, 0) as expected_date,
      null::uuid as warehouse_id,
      null::text as warehouse_code,
      null::text as warehouse_name,
      s.quantity as on_hand,
      f.on_order as on_order,
      p.reorder_min as reorder_min,
      null::numeric as reorder_max
    from public.products p
    join public.inventory_totals s
      on s.org_id = p.org_id and s.product_id = p.id
    join public.inventory_forecast f
      on f.org_id = p.org_id and f.product_id = p.id
    join public.vendors v
      on v.org_id = p.org_id and v.id = p.default_vendor_id and v.active
    left join public.product_vendor_lead_times l
      on l.org_id = p.org_id and l.product_id = p.id and l.vendor_id = p.default_vendor_id
    where p.org_id = p_org_id
      and p.active
      and p.is_stockable
      and s.quantity + f.on_order < p.reorder_min
      and p.reorder_qty > 0
      and not exists (
        select 1 from public.warehouse_reorder_rules wr
        where wr.org_id = p.org_id and wr.product_id = p.id and wr.active
      )
  ) q
  order by q.vendor_id, q.product_id, q.warehouse_id nulls first;
end;
$$;
revoke all on function public.replenishment_plan(uuid, date) from public, anon;
grant execute on function public.replenishment_plan(uuid, date) to authenticated, service_role;

create or replace function public.create_replenishment_rfq(p_org_id uuid, p_vendor_id uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  result uuid;
  line_id uuid;
  item record;
  pos integer := 0;
  expected date;
  today date := (now() at time zone 'Asia/Bangkok')::date;
  scheduled boolean := coalesce(auth.role(), '') = 'service_role';
begin
  if scheduled then
    if not exists(select 1 from public.org_settings where org_id = p_org_id and scheduled_replenishment_enabled) then
      raise exception 'Only owners and admins may manage inventory';
    end if;
  elsif not private.is_org_staff(p_org_id)
    or not (array['inventory:access', 'purchases:access'] <@ public.my_permissions(p_org_id)) then
    raise exception 'Only owners and admins may manage inventory';
  end if;
  perform id from public.vendors where org_id = p_org_id and id = p_vendor_id for no key update;
  if not found then
    raise exception 'Active workspace vendor required';
  end if;
  if scheduled then
    select purchase_order_id into result
    from public.scheduled_replenishment_runs
    where org_id = p_org_id and run_date = today and vendor_id = p_vendor_id;
    if found then
      return result;
    end if;
  end if;
  if not exists(select 1 from public.vendors where org_id = p_org_id and id = p_vendor_id and active) then
    raise exception 'Active workspace vendor required';
  end if;
  perform p.id
  from public.products p
  where p.org_id = p_org_id
    and (
      p.default_vendor_id = p_vendor_id
      or exists(
        select 1 from public.warehouse_reorder_rules wr
        where wr.org_id = p_org_id and wr.product_id = p.id and wr.preferred_vendor_id = p_vendor_id
      )
    )
  order by p.id for share;
  select max(expected_date) into expected
  from public.replenishment_plan(p_org_id, today)
  where vendor_id = p_vendor_id;
  for item in
    select r.*, p.description
    from public.replenishment_plan(p_org_id, today) r
    join public.products p on p.org_id = p_org_id and p.id = r.product_id
    where r.vendor_id = p_vendor_id
    order by r.product_id, r.warehouse_id nulls first
  loop
    if result is null then
      result := public.create_purchase_order(p_org_id, p_vendor_id, today, expected, 'Inventory replenishment');
    end if;
    insert into public.purchase_order_items(
      org_id, purchase_order_id, product_id, description, quantity, unit, unit_cost_satang, position
    )
    values (
      p_org_id,
      result,
      item.product_id,
      case
        when item.warehouse_code is not null then coalesce(item.description, item.product_name) || ' (' || item.warehouse_code || ')'
        else coalesce(item.description, item.product_name)
      end,
      item.order_quantity,
      item.unit,
      item.unit_cost_satang,
      pos
    )
    returning id into line_id;
    if item.warehouse_id is not null then
      insert into public.purchase_item_warehouses(org_id, line_id, warehouse_id)
      values (p_org_id, line_id, item.warehouse_id);
    end if;
    pos := pos + 1;
  end loop;
  if result is null then
    raise exception 'No products require replenishment';
  end if;
  if scheduled then
    insert into public.scheduled_replenishment_runs(org_id, run_date, vendor_id, purchase_order_id)
    values (p_org_id, today, p_vendor_id, result);
  end if;
  return result;
end;
$$;
revoke all on function public.create_replenishment_rfq(uuid, uuid) from public, anon;
grant execute on function public.create_replenishment_rfq(uuid, uuid) to authenticated, service_role;

create function public.create_replenishment_pos(p_org_id uuid)
returns table(id uuid, number text, vendor_id uuid)
language plpgsql security definer set search_path = '' as $$
declare
  v_id uuid;
  po_id uuid;
  po_num text;
  today date := (now() at time zone 'Asia/Bangkok')::date;
  created_count integer := 0;
begin
  if not private.is_org_staff(p_org_id) or not (array['inventory:access', 'purchases:access'] <@ public.my_permissions(p_org_id)) then
    raise exception 'Only owners and admins may manage inventory';
  end if;
  for v_id in
    select distinct r.vendor_id
    from public.replenishment_plan(p_org_id, today) r
    where r.vendor_id is not null
    order by r.vendor_id
  loop
    begin
      po_id := public.create_replenishment_rfq(p_org_id, v_id);
      select p.number into po_num from public.purchase_orders p where p.org_id = p_org_id and p.id = po_id;
      id := po_id;
      number := po_num;
      vendor_id := v_id;
      created_count := created_count + 1;
      return next;
    exception when others then
      if sqlerrm = 'No products require replenishment' then
        continue;
      end if;
      raise;
    end;
  end loop;
  if created_count = 0 then
    raise exception 'No products require replenishment';
  end if;
end;
$$;
revoke all on function public.create_replenishment_pos(uuid) from public, anon, service_role;
grant execute on function public.create_replenishment_pos(uuid) to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.relname, a.attname, 'internal', 'unverified', true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public'
  and c.relkind = 'r'
  and c.relname in ('warehouse_reorder_rules', 'purchase_item_warehouses')
on conflict do nothing;

commit;
