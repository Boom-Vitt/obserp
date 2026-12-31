-- Sample-stock part 2 (commander ruling 2026-12-08): the ERP suite stock panel, the hospital pharmacy panel and the
-- AI overview read the organisation's own stock from the /inventory directory, under the same stock rights. They also
-- need each row's unit, stock value (stock_on_hand.value_satang) and how many lots with stock it holds, so the
-- directory adds those three columns. Scope, gates and every other column are unchanged from 20261231094300.
-- The lot recall trace reads the real lot and its stock moves (receipts and issues by date, quantity and source type;
-- no document or patient identifiers) through erp_lot_trace, which returns a lot only when the caller sees that
-- product and warehouse in the directory, so it carries exactly the directory's stock rights.
begin;

drop view public.erp_inventory_item_directory;
drop function private.erp_inventory_directory(uuid);
create function private.erp_inventory_directory(p_org uuid)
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

create function private.erp_lot_trace(p_org uuid, p_lot text)
returns jsonb language sql stable security definer set search_path='' as $$
  select coalesce(jsonb_agg(jsonb_build_object('lot_number',l.lot_number,'sku',d.sku,'name',d.name,
      'warehouse_code',d.warehouse_code,'warehouse_name',d.warehouse_name,'expiry_date',l.expiry_date,
      'quantity',l.quantity,'unit',d.unit,
      'moves',(select coalesce(jsonb_agg(jsonb_build_object('moved_at',m.moved_at,'kind',m.kind,'quantity',lm.quantity,
          'source_type',m.source_type) order by m.moved_at,m.sequence),'[]'::jsonb)
        from public.stock_lot_moves lm join public.stock_moves m on m.org_id=lm.org_id and m.id=lm.move_id
        where lm.org_id=l.org_id and lm.lot_id=l.id))
    order by d.warehouse_code,d.sku),'[]'::jsonb)
  from public.stock_lots l
  join private.erp_inventory_directory(p_org) d on d.product_id=l.product_id and d.warehouse_id=l.warehouse_id
  where l.org_id=p_org and l.lot_number=btrim(p_lot)
$$;
revoke all on function private.erp_lot_trace(uuid,text) from public,anon,service_role;
grant execute on function private.erp_lot_trace(uuid,text) to authenticated;
create function public.erp_lot_trace(p_org_id uuid, p_lot_number text) returns jsonb
language sql stable set search_path='' as $$
  select private.erp_lot_trace(p_org_id,p_lot_number) where private.is_org_member(p_org_id)
$$;
revoke all on function public.erp_lot_trace(uuid,text) from public,anon,service_role;
grant execute on function public.erp_lot_trace(uuid,text) to authenticated;

commit;
