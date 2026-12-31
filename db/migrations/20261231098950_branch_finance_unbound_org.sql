-- Item 184 (roles, chain C), owner decision 2026-12-11: staff not tied to any branch see the whole organisation in
-- purchasing and finance, as before chain C; the branch limit applies only to bound users. 20261231098940 left an
-- unbound accountant, buyer, warehouse, procurement_mgr or internal_audit with no rows at all. grp_exec and site_exec
-- are not finance roles: unbound, they still get no organisation finance (purchasing yes). A bound user keeps its
-- branch; owner, admin and grp_cfo keep the whole organisation, bound or not.
-- cmd/obserpd roles184_branch_finance_pg_test.go pins it.

-- From 20261231098940; only the last arm changes: it also admits an unbound grant holding the module's access right.
create or replace function private.site_scope_keys(p_module text,p_action text) returns text[]
language sql stable security definer set search_path='' as $$
  with o as (
    select u.org_id,private.effective_operating_site(u.org_id) eff,
      array_agg(c) filter(where c is not null) codes
    from public.user_roles u
    left join public.staff_role_bindings b using(org_id,user_id,role_key)
    left join lateral unnest(b.site_codes) c on true
    where u.user_id=(select auth.uid())
    group by u.org_id)
  select coalesce(array_agg(k.key),'{}') from o cross join lateral (
    select o.org_id::text||':'||o.eff as key
      where o.eff is not null and private.erp_scope_allows(o.org_id,array[p_module],p_action,array[o.eff],'{}')
    union
    select o.org_id::text where o.eff is null
      and private.erp_scope_allows(o.org_id,array[p_module],p_action,array[''],'{}')
    union
    select o.org_id::text||':'||c from unnest(o.codes) c where o.eff is null
      and private.erp_scope_allows(o.org_id,array[p_module],p_action,array[c],'{}')
    union
    select o.org_id::text where p_action='access' and private.is_org_member(o.org_id) and exists (
      select from public.user_roles u
      left join public.staff_role_bindings b using(org_id,user_id,role_key)
      join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
      join public.role_permissions v on v.role_key=u.role_key and v.permission_key=p_module||':access'
      where u.org_id=o.org_id and u.user_id=(select auth.uid()) and (
        u.role_key in ('owner','admin','grp_cfo') and (b.role_key is null or b.active)
        or b.role_key is null and p_module in ('finance','purchases')
          and not (p_module='finance' and u.role_key in ('grp_exec','site_exec'))))) k
$$;
revoke all on function private.site_scope_keys(text,text) from public,anon;
grant execute on function private.site_scope_keys(text,text) to authenticated,service_role;
