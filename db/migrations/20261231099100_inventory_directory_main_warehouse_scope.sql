-- Inventory directory warehouse visibility, aligned with main (commander ruling on task_9dda7f155e01, 2026-12-11; owner
-- item 184, 2026-12-11: staff not tied to a branch see the whole organisation). Starts from the latest definition
-- (20261231094400); only the warehouse rule changes. Before: a warehouse with no home_branch was for unbound owner and
-- admin only, a branch warehouse for erp_scope_allows on its branch. Now, as main's inventory list routes:
-- anyone with inventory:access sees warehouses with no branch; a branch warehouse needs a binding on that branch or an
-- unbound grant with inventory:access. Bound users still see no other branch's warehouse. erp_lot_trace and the
-- erp_inventory_item_directory view read this function, so they follow. Same signature, so the view is kept.
begin;

create or replace function private.erp_inventory_directory(p_org uuid)
returns table(id text, org_id uuid, product_id uuid, sku text, name text, warehouse_id uuid, warehouse_code text,
  warehouse_name text, branch_code text, qty_on_hand numeric, reorder_min numeric, under_reorder boolean,
  near_expiry boolean, expired boolean, expiring_lots jsonb, unit text, value_satang bigint, lots_in_stock integer)
language sql stable security definer set search_path='' as $$
  select s.product_id::text||':'||s.warehouse_id::text,s.org_id,s.product_id,p.sku,p.name,w.id,w.code,w.name,w.home_branch,
    s.quantity::numeric,r.reorder_min::numeric,coalesce(r.reorder_min>0 and s.quantity<r.reorder_min,false),
    coalesce(x.near,false),coalesce(x.expired,false),coalesce(x.lots,'[]'::jsonb),p.unit,s.value_satang::bigint,
    (select count(*)::integer from public.stock_lots l where l.org_id=s.org_id and l.product_id=s.product_id
      and l.warehouse_id=s.warehouse_id and l.quantity>0)
  from public.stock_on_hand s
  join public.products p on p.org_id=s.org_id and p.id=s.product_id and p.is_stockable
  join public.warehouses w on w.org_id=s.org_id and w.id=s.warehouse_id
  left join public.warehouse_reorder_rules r on r.org_id=s.org_id and r.product_id=s.product_id
    and r.warehouse_id=s.warehouse_id and r.active
  cross join lateral (select (now() at time zone 'Asia/Bangkok')::date as today) t
  left join lateral (
    select bool_or(l.expiry_date>=t.today) near,bool_or(l.expiry_date<t.today) expired,
      jsonb_agg(jsonb_build_object('lot_number',l.lot_number,'expiry_date',l.expiry_date,'quantity',l.quantity,
        'expired',l.expiry_date<t.today) order by l.expiry_date,l.lot_number) lots
    from public.stock_lots l
    where l.org_id=s.org_id and l.product_id=s.product_id and l.warehouse_id=s.warehouse_id and l.quantity>0
      and l.expiry_date<=t.today+90
  ) x on true
  where s.org_id=p_org
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org)
    and private.erp_scope_allows(p_org,'{inventory}','access','{}','{}')
    and (w.home_branch is null
      or private.erp_scope_allows(p_org,'{inventory}','access',array[w.home_branch],'{}')
      or exists(
        select from public.user_roles u
        join public.roles ro on ro.key=u.role_key and (ro.org_id is null or ro.org_id=u.org_id)
        join public.role_permissions v on v.role_key=u.role_key and v.permission_key='inventory:access'
        left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
        where u.org_id=p_org and u.user_id=(select auth.uid()) and b.role_key is null))
    and private.is_org_member(p_org)
    and private.in_viewed_branch(p_org,w.home_branch)
    and private.catalog_site_allows(p_org,p.operating_site_code,'inventory','access')
$$;

commit;
