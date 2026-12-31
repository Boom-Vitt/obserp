-- Item 271 (E chat r2): leave rows name the employee by user id (hr_leave_requests.employee_id), the directory by its
-- own row id, so the assistant's branch filter for leave matched nothing and showed a false zero. This maps directory
-- ids to leave rows on the server: no new column or row reaches an API reader. The directory's view and function are
-- unchanged; the user id stays inside the private function.
begin;

-- Only employees the caller's own directory read returns (HR role, branch scope); no user id leaves the server.
create function private.erp_hr_directory_member_ids(p_org uuid, p_employees uuid[])
returns setof uuid language sql stable security definer set search_path='' as $$
  select e.member_id from public.hr_ssf_employees e
  where e.org_id=p_org and e.id=any(p_employees) and e.member_id is not null
    and e.id in (select d.id from private.erp_hr_employee_directory(p_org) d)
$$;
revoke all on function private.erp_hr_directory_member_ids(uuid,uuid[]) from public,anon,service_role;
grant execute on function private.erp_hr_directory_member_ids(uuid,uuid[]) to authenticated;

-- Invoker: the leave table's own row security still decides which of these the caller may read.
create function public.erp_hr_leave_request_ids(p_org uuid, p_employees text[])
returns setof uuid language sql stable security invoker set search_path='' as $$
  select l.id from public.hr_leave_requests l
  where l.org_id=p_org
    and l.employee_id in (select private.erp_hr_directory_member_ids(p_org,p_employees::uuid[]))
$$;
revoke all on function public.erp_hr_leave_request_ids(uuid,text[]) from public,anon,service_role;
grant execute on function public.erp_hr_leave_request_ids(uuid,text[]) to authenticated;

commit;
