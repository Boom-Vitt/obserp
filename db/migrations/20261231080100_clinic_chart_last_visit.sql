-- The clinic chart list carries each chart's latest visit date (#935) for the Visit Date column of /clinic-charts.
-- Same gate, rows and order as 20261116152331_clinic_visit_notes.sql; create or replace keeps the grants.
create or replace function public.list_clinic_charts(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare actor uuid := auth.uid(); result jsonb;
begin
  if actor is null or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  if not exists(select 1 from public.user_roles where org_id = p_org and user_id = actor and role_key = 'practitioner') then
    return '[]'::jsonb;
  end if;
  select coalesce(jsonb_agg(jsonb_build_object('id', id, 'hn', hn, 'access', access, 'lastVisit', last_visit) order by hn), '[]'::jsonb) into result
  from (
    select rec.id, rec.hn, case when team.user_id is not null then 'care_team' else 'break_glass' end as access,
      (select max(n.visit_date) from public.clinic_visit_notes n where n.org_id = rec.org_id and n.record_id = rec.id) as last_visit
    from public.health_records rec
    left join public.health_care_team team on team.org_id = rec.org_id and team.record_id = rec.id and team.user_id = actor
    where rec.org_id = p_org and (team.user_id is not null or exists(
      select 1 from public.break_glass_grants g
      where g.org_id = rec.org_id and g.record_id = rec.id and g.grantee_id = actor and g.starts_at <= now() and g.ends_at > now()
    ))
    order by rec.hn limit 200
  ) charts;
  return result;
end $$;
