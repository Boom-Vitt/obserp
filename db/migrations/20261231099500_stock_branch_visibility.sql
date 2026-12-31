-- Stock visibility by branch (owner answer of 2026-12-11 on item 266, reading B; item 184). Reverses the merge choice
-- in 20261231099100: a stock reader bound to a branch sees only its own branches' warehouses and never a warehouse
-- without a branch; staff not bound to a branch (an unbound grant with inventory:access) still see the whole
-- organisation. One rule, private.inventory_warehouse_visible, decides it for the inventory directory (and so
-- erp_inventory_item_directory and erp_lot_trace), and for the warehouses, stock_balances (stock_on_hand), stock_lots
-- and stock_moves row policies. The Go list filter (rpcutil.restrictBusinessBranches) applies the same rule.
-- erp_inventory_directory starts from its latest definition (20261231099100); only the warehouse clause changes:
--   -    and (w.home_branch is null
--   -      or private.erp_scope_allows(p_org,'{inventory}','access',array[w.home_branch],'{}')
--   -      or exists(<unbound user_roles row with inventory:access>))
--   +    and private.inventory_warehouse_visible(p_org,w.home_branch)
begin;

create or replace function private.inventory_warehouse_visible(p_org uuid, p_branch text)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and (
    (p_branch is not null and private.erp_scope_allows(p_org,'{inventory}','access',array[p_branch],'{}'))
    or exists(
      select from public.user_roles u
      join public.roles ro on ro.key=u.role_key and (ro.org_id is null or ro.org_id=u.org_id)
      join public.role_permissions v on v.role_key=u.role_key and v.permission_key='inventory:access'
      left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
      where u.org_id=p_org and u.user_id=(select auth.uid()) and b.role_key is null))
$$;

-- The caller's visible warehouses in every workspace they belong to, for row policies (one call per statement).
create or replace function private.inventory_visible_warehouse_ids()
returns uuid[] language sql stable security definer set search_path='' as $$
  select coalesce(array_agg(w.id),'{}') from public.warehouses w
  where w.org_id=any(private.member_org_ids()) and private.inventory_warehouse_visible(w.org_id,w.home_branch)
$$;

revoke all on function private.inventory_warehouse_visible(uuid,text) from public, anon;
revoke all on function private.inventory_visible_warehouse_ids() from public, anon;
grant execute on function private.inventory_warehouse_visible(uuid,text) to authenticated;
grant execute on function private.inventory_visible_warehouse_ids() to authenticated;

drop policy if exists warehouses_branch_scope on public.warehouses;
create policy warehouses_branch_scope on public.warehouses as restrictive for select to authenticated
  using (id = any((select private.inventory_visible_warehouse_ids())::uuid[]));
-- Every stock table: rows keyed on a warehouse follow that warehouse; a transfer shows when either end does; a line or
-- lot move follows its parent row, whose own policy applies inside the subquery. A stock document with no warehouse
-- keeps its existing branch rule (stock_documents_viewed_branch).
do $$
declare t text; q text;
begin
  foreach t in array array['stock_balances','stock_lots','stock_moves','stock_counts','stocktake_sessions',
    'warehouse_reorder_rules','stock_documents','stock_transfers','stock_lot_moves','stock_document_lines','stocktake_lines'] loop
    q := case t
      when 'stock_documents' then 'warehouse_id is null or warehouse_id = any((select private.inventory_visible_warehouse_ids())::uuid[])'
      when 'stock_transfers' then 'from_warehouse_id = any((select private.inventory_visible_warehouse_ids())::uuid[])'
        || ' or to_warehouse_id = any((select private.inventory_visible_warehouse_ids())::uuid[])'
      when 'stock_lot_moves' then 'exists(select 1 from public.stock_moves m where m.org_id=stock_lot_moves.org_id and m.id=stock_lot_moves.move_id)'
      when 'stock_document_lines' then 'exists(select 1 from public.stock_documents d where d.org_id=stock_document_lines.org_id and d.id=stock_document_lines.document_id)'
      when 'stocktake_lines' then 'exists(select 1 from public.stocktake_sessions s where s.org_id=stocktake_lines.org_id and s.id=stocktake_lines.session_id)'
      else 'warehouse_id = any((select private.inventory_visible_warehouse_ids())::uuid[])' end;
    execute format('drop policy if exists %I on public.%I', t||'_branch_scope', t);
    execute format('create policy %I on public.%I as restrictive for select to authenticated using (%s)', t||'_branch_scope', t, q);
  end loop;
end $$;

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
    and private.inventory_warehouse_visible(p_org,w.home_branch)
    and private.is_org_member(p_org)
    and private.in_viewed_branch(p_org,w.home_branch)
    and private.catalog_site_allows(p_org,p.operating_site_code,'inventory','access')
$$;

commit;
