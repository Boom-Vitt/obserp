-- The staff list shows each person's department and position to everyone who may open it, and nothing else from the
-- HR records (owner decision, 2026-12-07). hr_employee_records stays RPC-only: this read returns exactly those two
-- fields, only for the staff rows the caller can already list (the hr_ssf_employees_read rule), and records no PDPA
-- data access because it opens no personal record.
create function public.hr_staff_roles(p_org uuid)
returns table(employee_id uuid, department text, "position" text)
language sql stable security definer set search_path='' as $$
  select r.employee_id, r.department, r.position
  from public.hr_employee_records r
  join public.hr_ssf_employees e on e.org_id = r.org_id and e.id = r.employee_id
  where r.org_id = p_org and (select private.hr_ssf_viewer(p_org))
    and (e.ssf_number is not null or (select private.hr_ssf_manager(p_org)))
$$;
revoke all on function public.hr_staff_roles(uuid) from public, anon, service_role;
grant execute on function public.hr_staff_roles(uuid) to authenticated;
