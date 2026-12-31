-- Item 184 G10 (chain B), port of #1004 (was 20261231091500). Replaces public.erp_requisition_item from its latest
-- definition (20261231006340_catalog_operating_sites); the function diff is in the chain B report.
-- Unbound staff requisitions resolve the creator's effective operating site and department
-- instead of failing the binding-only scope check, while refusing unplaced accounts with a
-- clear Thai message and omitting catalog unit_cost_satang from the stored event payload.
create or replace function public.erp_requisition_item(p_org_id uuid, p_site text, p_department text, p_sku text)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare
  site text := nullif(btrim(p_site), '');
  dept text := nullif(btrim(p_department), '');
  item jsonb;
begin
  if p_org_id is null
    or not private.workspace_sso_allowed(p_org_id)
    or not private.session_assurance_allowed()
    or not private.is_org_member(p_org_id)
  then
    raise insufficient_privilege;
  end if;

  if site is not null and dept is not null
    and private.erp_scope_allows(p_org_id, '{requisitions}', 'create', array[site], array[dept])
  then
    if site <> coalesce(private.effective_operating_site(p_org_id), site) then
      raise insufficient_privilege;
    end if;
  elsif exists (
    select from public.user_roles u
    join public.roles r on r.key = u.role_key and (r.org_id is null or r.org_id = u.org_id)
    join public.role_permissions v on v.role_key = u.role_key and v.permission_key = 'requisitions:access'
    join public.role_permissions g on g.role_key = u.role_key and g.permission_key = 'requisitions:create'
    where u.org_id = p_org_id and u.user_id = (select auth.uid())
      and u.role_key not in ('owner', 'admin')
      and not exists (
        select from public.staff_role_bindings b
        where (b.org_id, b.user_id, b.role_key) = (u.org_id, u.user_id, u.role_key)
      )
  ) then
    select coalesce(
      private.effective_operating_site(p_org_id),
      (
        select case when count(distinct s.site_code) = 1 then min(s.site_code) end
        from public.hr_ssf_employees e
        join public.org_sites s on s.org_id = e.org_id and s.site_code = e.home_branch
        where e.org_id = p_org_id and e.member_id = (select auth.uid())
          and (e.termination_date is null or e.termination_date > (now() at time zone 'Asia/Bangkok')::date)
      )
    ) into site;

    select coalesce(
      (
        select case when count(distinct c.department_code) = 1 then min(c.department_code) end
        from public.org_positions p
        join public.org_departments d on (d.org_id, d.id) = (p.org_id, p.department_id)
        join public.hospital_department_catalog c on c.org_id = p.org_id
          and (
            c.name in (nullif(btrim(d.name_th), ''), btrim(d.name))
            or c.department_code in (btrim(d.name), nullif(btrim(d.name_th), ''))
          )
        where p.org_id = p_org_id and p.user_id = (select auth.uid())
      ),
      (
        select case when count(distinct c.department_code) = 1 then min(c.department_code) end
        from public.hr_ssf_employees e
        join public.hr_employee_records r on (r.org_id, r.employee_id) = (e.org_id, e.id)
        join public.hospital_department_catalog c on c.org_id = e.org_id
          and (c.department_code = btrim(r.department) or c.name = btrim(r.department))
        where e.org_id = p_org_id and e.member_id = (select auth.uid())
          and (e.termination_date is null or e.termination_date > (now() at time zone 'Asia/Bangkok')::date)
      ),
      (
        select case when count(distinct x.code) = 1 then min(x.code) end
        from public.staff_role_bindings b
        cross join lateral unnest(b.department_codes) x(code)
        where b.org_id = p_org_id and b.user_id = (select auth.uid()) and b.active
          and (site is null or site = any (b.site_codes))
      )
    ) into dept;

    if site is null and dept is null then
      raise exception 'บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงานและแผนกสังกัด จึงยังส่งใบขอซื้อไม่ได้' using errcode = 'P0001';
    elsif site is null then
      raise exception 'บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงาน จึงยังส่งใบขอซื้อไม่ได้' using errcode = 'P0001';
    elsif dept is null then
      raise exception 'บัญชีนี้ยังไม่ได้กำหนดแผนกสังกัด จึงยังส่งใบขอซื้อไม่ได้' using errcode = 'P0001';
    end if;
  else
    raise insufficient_privilege;
  end if;

  select jsonb_build_object(
    'sku', sku,
    'name', name,
    'uom', unit,
    'site_code', site,
    'department_code', dept
  ) into item
  from public.products
  where org_id = p_org_id and sku = p_sku and active and is_stockable
    and (operating_site_code is null or operating_site_code = site);

  return item;
end $$;

revoke all on function public.erp_requisition_item(uuid, text, text, text) from public, anon, service_role;
grant execute on function public.erp_requisition_item(uuid, text, text, text) to authenticated;
