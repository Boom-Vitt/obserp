-- The same tenant-scoped posting transaction changes the budget and appends the ERP event.
grant select, update(committed_satang,spent_satang) on public.department_budgets to boombignose_app;
create policy erp_posting_budget_read on public.department_budgets for select to boombignose_app
using (org_id::text = current_setting('app.organization_id',true));
create policy erp_posting_budget_update on public.department_budgets for update to boombignose_app
using (org_id::text = current_setting('app.organization_id',true))
with check (org_id::text = current_setting('app.organization_id',true));

-- Department requesters need one item's purchasing reference without catalog-wide access.
create function public.erp_requisition_item(p_org_id uuid,p_site text,p_department text,p_sku text)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare item jsonb;
begin
  if p_site is null or p_department is null or not private.workspace_sso_allowed(p_org_id)
    or not private.session_assurance_allowed() or not private.erp_scope_allows(p_org_id,'{requisitions}','create',array[p_site],array[p_department])
    then raise insufficient_privilege; end if;
  select jsonb_build_object('sku',sku,'name',name,'uom',unit,'unit_cost_satang',cost_satang) into item
    from public.products where org_id=p_org_id and sku=p_sku and active and is_stockable;
  return item;
end $$;
revoke all on function public.erp_requisition_item(uuid,text,text,text) from public,anon,service_role;
grant execute on function public.erp_requisition_item(uuid,text,text,text) to authenticated;

-- The CFO is the final financial approver for requisitions. The same binding
-- must grant the requisition action, cost centre, and sufficient spending limit.
insert into public.role_permissions(role_key,permission_key)
values ('grp_cfo','requisitions:access'),('grp_cfo','requisitions:approve') on conflict do nothing;
