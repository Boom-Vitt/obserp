-- Item 270 (G2), the owner's access answers of 2026-12-12:
--   1. buyer and procurement_mgr add and edit vendors of their own organisation;
--   2. acct_manager, ap_accountant, ar_claims_acct, tax_accountant and treasury_asset save invoices (draft and lines);
--   3. hr and hr_manager do not edit departments; only owner and admin do (org_departments already allows only them).
-- Each widening follows 20261231099700: a helper needs both the module action and a built-in role row, so a custom
-- role or another built-in role with the same grant gains nothing. private.is_org_staff and is_org_finance gate other
-- tables and stay as they are. Deletes, issuing, voiding, paying and the restrictive branch and site policies stay.
-- Owner rule 2026-12-10: a branch-bound finance user works only in their own branch, so an invoice line now passes the
-- operating-site rule of its invoice (20261231020450) on insert and update, for every role.
-- The organization module's create/edit/approve/delete gate only org_departments and org_positions (module_for_table),
-- both refused to hr by row security, so hr and hr_manager lose those grants and keep organization:access.
begin;

create function private.is_vendor_purchaser(p_org_id uuid, p_action text)
returns boolean language sql stable security definer set search_path = '' as $$
  select private.has_module_action(p_org_id, 'vendors', p_action)
    and exists (select 1 from public.user_roles
      where org_id = p_org_id and user_id = (select auth.uid()) and role_key in ('procurement_mgr', 'buyer'));
$$;
revoke all on function private.is_vendor_purchaser(uuid, text) from public, anon, service_role;
grant execute on function private.is_vendor_purchaser(uuid, text) to authenticated;

create function private.is_invoice_clerk(p_org_id uuid, p_action text)
returns boolean language sql stable security definer set search_path = '' as $$
  select private.has_module_action(p_org_id, 'finance', p_action)
    and exists (select 1 from public.user_roles
      where org_id = p_org_id and user_id = (select auth.uid())
        and role_key in ('acct_manager', 'ap_accountant', 'ar_claims_acct', 'tax_accountant', 'treasury_asset'));
$$;
revoke all on function private.is_invoice_clerk(uuid, text) from public, anon, service_role;
grant execute on function private.is_invoice_clerk(uuid, text) to authenticated;

drop policy if exists tenant_insert on public.vendors;
create policy tenant_insert on public.vendors for insert to authenticated
  with check (private.is_org_staff(org_id) or private.is_vendor_purchaser(org_id, 'create'));
drop policy if exists tenant_update on public.vendors;
create policy tenant_update on public.vendors for update to authenticated
  using (private.is_org_staff(org_id) or private.is_vendor_purchaser(org_id, 'edit'))
  with check (private.is_org_staff(org_id) or private.is_vendor_purchaser(org_id, 'edit'));

do $$
declare t text;
begin
  foreach t in array array['invoices', 'invoice_items'] loop
    execute format('drop policy if exists tenant_insert on public.%I', t);
    execute format('drop policy if exists tenant_update on public.%I', t);
    execute format('create policy tenant_insert on public.%I for insert to authenticated
      with check (private.is_org_finance(org_id) or private.is_invoice_clerk(org_id, ''create''))', t);
    execute format('create policy tenant_update on public.%I for update to authenticated
      using (private.is_org_finance(org_id) or private.is_invoice_clerk(org_id, ''edit''))
      with check (private.is_org_finance(org_id) or private.is_invoice_clerk(org_id, ''edit''))', t);
  end loop;
end $$;

-- exists() runs under the caller's row security: a parent invoice it cannot read refuses the line. A scalar subquery
-- for the site would return null there, which catalog_site_allows treats as a shared invoice and allows.
create policy operating_site_insert on public.invoice_items as restrictive for insert to authenticated
  with check (exists (select from public.invoices i where i.org_id = invoice_items.org_id
    and i.id = invoice_items.invoice_id and private.catalog_site_allows(i.org_id, i.operating_site_code, 'finance', 'create')));
create policy operating_site_update on public.invoice_items as restrictive for update to authenticated
  using (exists (select from public.invoices i where i.org_id = invoice_items.org_id
    and i.id = invoice_items.invoice_id and private.catalog_site_allows(i.org_id, i.operating_site_code, 'finance', 'edit')))
  with check (exists (select from public.invoices i where i.org_id = invoice_items.org_id
    and i.id = invoice_items.invoice_id and private.catalog_site_allows(i.org_id, i.operating_site_code, 'finance', 'edit')));

alter table public.role_permissions disable trigger guard_role_permissions;
insert into public.role_permissions(role_key, permission_key) values
  ('buyer', 'vendors:create'), ('buyer', 'vendors:edit'),
  ('procurement_mgr', 'vendors:create'), ('procurement_mgr', 'vendors:edit')
on conflict do nothing;
delete from public.role_permissions
  where role_key in ('hr', 'hr_manager')
    and permission_key in ('organization:approve', 'organization:create', 'organization:delete', 'organization:edit');
alter table public.role_permissions enable trigger guard_role_permissions;

commit;

-- Down (restores the policies of 20261024090000 and 20261028130100 and exactly the grants changed above):
-- begin;
-- drop policy if exists tenant_insert on public.vendors;
-- create policy tenant_insert on public.vendors for insert to authenticated with check (private.is_org_staff(org_id));
-- drop policy if exists tenant_update on public.vendors;
-- create policy tenant_update on public.vendors for update to authenticated
--   using (private.is_org_staff(org_id)) with check (private.is_org_staff(org_id));
-- do $$
-- declare t text;
-- begin
--   foreach t in array array['invoices', 'invoice_items'] loop
--     execute format('drop policy if exists tenant_insert on public.%I', t);
--     execute format('drop policy if exists tenant_update on public.%I', t);
--     execute format('create policy tenant_insert on public.%I for insert to authenticated
--       with check (private.is_org_finance(org_id))', t);
--     execute format('create policy tenant_update on public.%I for update to authenticated
--       using (private.is_org_finance(org_id)) with check (private.is_org_finance(org_id))', t);
--   end loop;
-- end $$;
-- drop policy if exists operating_site_insert on public.invoice_items;
-- drop policy if exists operating_site_update on public.invoice_items;
-- drop function private.is_vendor_purchaser(uuid, text);
-- drop function private.is_invoice_clerk(uuid, text);
-- alter table public.role_permissions disable trigger guard_role_permissions;
-- delete from public.role_permissions
--   where (role_key, permission_key) in (('buyer', 'vendors:create'), ('buyer', 'vendors:edit'),
--     ('procurement_mgr', 'vendors:create'), ('procurement_mgr', 'vendors:edit'));
-- insert into public.role_permissions(role_key, permission_key) values
--   ('hr', 'organization:approve'), ('hr', 'organization:create'), ('hr', 'organization:delete'),
--   ('hr', 'organization:edit'), ('hr_manager', 'organization:approve'), ('hr_manager', 'organization:create'),
--   ('hr_manager', 'organization:edit')
-- on conflict do nothing;
-- alter table public.role_permissions enable trigger guard_role_permissions;
-- commit;
