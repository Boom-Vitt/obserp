-- Item 268 (F6): clinic_staff kept products:create, edit, approve and delete from the blanket :access expansion
-- (20261201140000_custom_role_actions), so a nurse was offered the product form, yet products rows are written
-- only by an owner or admin membership (products.tenant_insert/update/delete use private.is_org_staff) and the
-- save failed with 403. The owner rules do not cover product create; the narrower side wins: clinic_staff views
-- products (billing and stock lookups) and writes none. The server rule is unchanged.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;

delete from public.role_permissions
where role_key = 'clinic_staff'
  and permission_key in ('products:create', 'products:edit', 'products:approve', 'products:delete');

alter table public.role_permissions enable trigger guard_role_permissions;

commit;
