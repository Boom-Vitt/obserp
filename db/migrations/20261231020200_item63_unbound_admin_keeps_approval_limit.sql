-- Item 63 follow-up to 20261231006400: an unbound owner or admin stays org-wide for site and department, but only an
-- unbound owner (the top of the org) may approve any amount. An unbound admin keeps the approval-limit check, so
-- without a signed binding that sets a limit its approval is refused (separation of duties for money). The only
-- caller that passes an amount is reserve_department_budget (cost-centre commitments). erpwire authorizeBinding
-- applies the same rule, so the API never refuses what the database allows. supabase/tests/erp_scope_owner_org_wide.sql
-- and boombignose/internal/erpwire/access_test.go pin it.
create or replace function private.erp_scope_allows(p_org uuid, p_modules text[], p_action text, p_sites text[],
  p_departments text[], p_amount bigint default null) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and exists (
    select from public.user_roles u
    left join public.staff_role_bindings b using(org_id,user_id,role_key)
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
    cross join lateral (select b.role_key is null and u.role_key in ('owner','admin') as org_wide) w
    where u.org_id=p_org and u.user_id=(select auth.uid()) and (b.role_key is null or b.active)
      and (cardinality(p_modules)=0 or exists (
        select from unnest(p_modules) m
        join public.role_permissions v on v.role_key=u.role_key and v.permission_key=m||':access'
        join public.role_permissions g on g.role_key=u.role_key and g.permission_key=m||':'||p_action))
      and (cardinality(p_sites)=0 or w.org_wide or b.site_codes && p_sites)
      and (cardinality(p_departments)=0 or w.org_wide or b.department_codes && p_departments)
      and (p_amount is null or (w.org_wide and u.role_key='owner' and p_amount>=0) or (b.active and p_amount between 0 and b.approval_limit_satang)))
$$;
