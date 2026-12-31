-- The org chart (/org-chart, GET /api/v2/ops/org-chart) showed every department with no head and 0 people: the API
-- had no source for either. This gives each department its seated headcount and its head: the seated member whose
-- seat others in the department report to, and who reports to no one in it. No reporting line, no head.
-- Security invoker: the caller's own RLS on org_departments, org_positions (every member reads the chart) and
-- profiles (members who share a workspace) decides what it returns. It grants no new read.
create or replace function public.org_unit_staff(p_org uuid)
returns table(department_id uuid, headcount integer, manager_name text)
language sql stable security invoker set search_path='' as $$
  select d.id,
    (select count(*)::integer from public.org_positions p
      where p.org_id=d.org_id and p.department_id=d.id and p.user_id is not null),
    (select pr.full_name from public.org_positions h join public.profiles pr on pr.id=h.user_id
      where h.org_id=d.org_id and h.department_id=d.id
        and exists(select 1 from public.org_positions s where s.org_id=h.org_id and s.reports_to=h.id and s.department_id=d.id)
        and not exists(select 1 from public.org_positions b where b.org_id=h.org_id and b.id=h.reports_to and b.department_id=d.id)
      order by h.created_at, h.id limit 1)
  from public.org_departments d
  where d.org_id=p_org;
$$;
revoke all on function public.org_unit_staff(uuid) from public, anon, service_role;
grant execute on function public.org_unit_staff(uuid) to authenticated;
