-- Item 268 (F7), owner decision 2026-12-12: the purchasing manager (procurement_mgr) adds and edits products in its
-- own organisation, as its products:create and products:edit grants already promise. Only that built-in role gains,
-- so a custom role holding the same keys does not; deleting stays owner and admin (tenant_delete is unchanged).
-- Marketing keeps view only and loses the product grants it could not use, as clinic_staff did in 20261231099650.
begin;

create or replace function private.is_products_purchaser(p_org_id uuid, p_action text)
returns boolean language sql stable security definer set search_path = '' as $$
  select private.has_module_action(p_org_id, 'products', p_action)
    and exists (select 1 from public.user_roles
      where org_id = p_org_id and user_id = (select auth.uid()) and role_key = 'procurement_mgr');
$$;
revoke all on function private.is_products_purchaser(uuid, text) from public, anon, service_role;
grant execute on function private.is_products_purchaser(uuid, text) to authenticated;

drop policy if exists tenant_insert on public.products;
create policy tenant_insert on public.products for insert to authenticated
  with check (private.is_org_staff(org_id) or private.is_products_purchaser(org_id, 'create'));
drop policy if exists tenant_update on public.products;
create policy tenant_update on public.products for update to authenticated
  using (private.is_org_staff(org_id) or private.is_products_purchaser(org_id, 'edit'))
  with check (private.is_org_staff(org_id) or private.is_products_purchaser(org_id, 'edit'));

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions
where role_key = 'marketing'
  and permission_key in ('products:create', 'products:edit', 'products:approve', 'products:delete');
alter table public.role_permissions enable trigger guard_role_permissions;

commit;
