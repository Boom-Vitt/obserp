-- Commander ruling 2026-12-07: /inventory on PostgreSQL showed the product's reorder minimum as stock on hand and its
-- home branch as the warehouse. The directory now returns one row per product and warehouse from stock_on_hand, under
-- the field names the /inventory page, the 3D figure and the AI stock tool already read: qty_on_hand, the warehouse's
-- code and name, that warehouse's active reorder minimum, under_reorder, near_expiry (a lot with stock expiring within
-- 90 days), expired (a lot with stock past expiry) and expiring_lots (those lots, expired ones included, with lot
-- number, expiry date and quantity). Lot numbers go only to a caller who holds stock rights on that warehouse, because
-- the row itself is shown only to such a caller. A row follows its warehouse's branch, not the product's home branch.
-- A warehouse with no branch is shown only to an organisation-wide stock grant: owner or admin with no branch binding,
-- as erp_scope_allows defines org-wide (no binding type is org-wide), never to a branch-bound viewer and not to an
-- unbound member grant. Same inventory:access, viewed-branch and catalog-site gates.
begin;

drop view public.erp_inventory_item_directory;
drop function private.erp_inventory_directory(uuid);
create function private.erp_inventory_directory(p_org uuid)
returns table(id text, org_id uuid, product_id uuid, sku text, name text, warehouse_id uuid, warehouse_code text,
  warehouse_name text, branch_code text, qty_on_hand numeric, reorder_min numeric, under_reorder boolean,
  near_expiry boolean, expired boolean, expiring_lots jsonb)
language sql stable security definer set search_path='' as $$
  select s.product_id::text||':'||s.warehouse_id::text,s.org_id,s.product_id,p.sku,p.name,w.id,w.code,w.name,w.home_branch,
    s.quantity::numeric,r.reorder_min::numeric,coalesce(r.reorder_min>0 and s.quantity<r.reorder_min,false),
    coalesce(x.near,false),coalesce(x.expired,false),coalesce(x.lots,'[]'::jsonb)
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
    and case when w.home_branch is null then exists(
        select from public.user_roles u
        join public.roles ro on ro.key=u.role_key and (ro.org_id is null or ro.org_id=u.org_id)
        join public.role_permissions v on v.role_key=u.role_key and v.permission_key='inventory:access'
        left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
        where u.org_id=p_org and u.user_id=(select auth.uid()) and b.role_key is null and u.role_key in ('owner','admin'))
      else private.erp_scope_allows(p_org,'{inventory}','access',array[w.home_branch],'{}') end
    and private.is_org_member(p_org)
    and private.in_viewed_branch(p_org,w.home_branch)
    and private.catalog_site_allows(p_org,p.operating_site_code,'inventory','access')
$$;
revoke all on function private.erp_inventory_directory(uuid) from public,anon,service_role;
grant execute on function private.erp_inventory_directory(uuid) to authenticated;
create view public.erp_inventory_item_directory with(security_invoker=true) as
  select d.* from public.memberships m cross join lateral private.erp_inventory_directory(m.org_id) d
  where m.user_id=(select auth.uid());
revoke all on public.erp_inventory_item_directory from public,anon,authenticated,service_role;
grant select on public.erp_inventory_item_directory to authenticated;

commit;
