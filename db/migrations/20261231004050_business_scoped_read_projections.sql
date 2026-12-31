-- The HR directory filters on branch before counting or paging. The SSF field
-- allowlist predates this branch column. All row policies still apply.
grant select(home_branch) on public.hr_ssf_employees to authenticated;

-- Inventory may identify stockable items without opening the product catalog.
-- Keep the legacy inventory list columns; price, tax and vendor data stay out.
create function private.erp_inventory_directory(p_org uuid)
returns table(id uuid, org_id uuid, sku text, name text, home_branch text, reorder_min numeric)
language sql stable security definer set search_path='' as $$
  select p.id,p.org_id,p.sku,p.name,p.home_branch,p.reorder_min::numeric
  from public.products p
  where p.org_id=p_org and p.is_stockable
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org)
    and private.erp_scope_allows(p_org,'{inventory}','access',array_remove(array[p.home_branch],null),'{}')
    and private.in_viewed_branch(p_org,p.home_branch)
$$;
revoke all on function private.erp_inventory_directory(uuid) from public,anon,service_role;
grant execute on function private.erp_inventory_directory(uuid) to authenticated;
create view public.erp_inventory_item_directory with(security_invoker=true) as
  select p.* from public.memberships m cross join lateral private.erp_inventory_directory(m.org_id) p
  where m.user_id=(select auth.uid());
revoke all on public.erp_inventory_item_directory from public,anon,authenticated,service_role;
grant select on public.erp_inventory_item_directory to authenticated;

-- The scheduler administration policy remains staff-only. Return only the
-- creator's display metadata to a reports reader. Delivery settings stay private.
create function private.erp_own_report_schedules(p_org uuid)
returns table(id uuid,org_id uuid,created_by uuid,name text,report_kind text,cadence text)
language sql stable security definer set search_path='' as $$
  select s.id,s.org_id,s.created_by,s.name,s.report_kind,s.cadence from public.report_schedules s
  where s.org_id=p_org and s.created_by=(select auth.uid())
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org)
    and private.erp_scope_allows(p_org,'{reports}','access','{}','{}')
$$;
revoke all on function private.erp_own_report_schedules(uuid) from public,anon,service_role;
grant execute on function private.erp_own_report_schedules(uuid) to authenticated;
create view public.erp_own_report_schedules with(security_invoker=true) as
  select s.* from public.memberships m cross join lateral private.erp_own_report_schedules(m.org_id) s
  where m.user_id=(select auth.uid());
revoke all on public.erp_own_report_schedules from public,anon,authenticated,service_role;
grant select on public.erp_own_report_schedules to authenticated;
