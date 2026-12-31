-- The front-desk queue needed a desk shift, which only pos_clinic_desk staff are given, so an owner or admin who
-- holds clinic access (the demo owner is a practitioner) always got 403 on /clinic (feature sweep 2026-12-05).
-- Workspace staff now see the whole day's queue (Asia/Bangkok) for every room mapped to a site; desk staff keep
-- their shift view. Owners and admins still need clinic:access: they gain no clinic module through their role.
create or replace function public.hospital_desk_queue(p_org uuid, p_queue_ref uuid default null)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare v_site text; v_from timestamptz; v_to timestamptz; result jsonb;
begin
  if not private.is_org_member(p_org) or not private.has_module_action(p_org,'clinic','access') then
    raise exception 'Desk assignment required' using errcode='42501';
  end if;
  if private.is_org_staff(p_org) then
    v_from := date_trunc('day', statement_timestamp() at time zone 'Asia/Bangkok') at time zone 'Asia/Bangkok';
    v_to := (date_trunc('day', statement_timestamp() at time zone 'Asia/Bangkok') + interval '1 day') at time zone 'Asia/Bangkok';
  else
    begin
      select s.site_code, s.starts_at, s.ends_at into strict v_site, v_from, v_to from private.hospital_desk_shifts s
      join public.staff_role_bindings b on (b.org_id,b.user_id)=(s.org_id,s.user_id)
      where s.org_id=p_org and s.user_id=auth.uid() and b.role_key='pos_clinic_desk'
        and b.active and s.site_code=any(b.site_codes)
        and s.starts_at <= statement_timestamp() and statement_timestamp() < s.ends_at;
    exception when no_data_found or too_many_rows then
      raise exception 'Desk assignment required' using errcode='42501';
    end;
  end if;
  select coalesce(jsonb_agg(jsonb_build_object('queue_ref',a.id,'scheduled_at',a.starts_at,
    'destination',svc.name,'status',a.status) order by a.starts_at,a.id),'[]'::jsonb)
    into result from public.clinic_appointments a
    join public.clinic_rooms room on (room.org_id,room.id)=(a.org_id,a.room_id)
    join public.clinic_services svc on (svc.org_id,svc.id)=(a.org_id,a.service_id)
    where a.org_id=p_org and room.site_code=coalesce(v_site,room.site_code)
      and a.starts_at>=v_from and a.starts_at<v_to
      and (p_queue_ref is null or a.id=p_queue_ref);
  return result;
end $$;
