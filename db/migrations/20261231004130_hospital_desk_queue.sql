-- e613. A room's site is an administrative location, independent of the
-- patient's home branch and the practitioner's other placements. Unmapped
-- rooms do not contribute appointments to the desk queue.
alter table public.clinic_rooms add column site_code text,
  add foreign key (org_id, site_code) references public.org_sites(org_id, site_code);
create index clinic_rooms_desk_site_idx on public.clinic_rooms(org_id, site_code);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values ('clinic_rooms','site_code','internal','unverified',true);

-- Trusted scheduling input. Cashier shifts do not describe hospital duty.
create table private.hospital_desk_shifts (
  org_id uuid not null,
  user_id uuid not null,
  site_code text not null,
  starts_at timestamptz not null,
  ends_at timestamptz not null,
  primary key (org_id,user_id,starts_at),
  foreign key (org_id,user_id) references public.memberships(org_id,user_id) on delete cascade,
  foreign key (org_id,site_code) references public.org_sites(org_id,site_code),
  check (isfinite(starts_at) and isfinite(ends_at) and starts_at < ends_at)
);
create index hospital_desk_shifts_site_idx on private.hospital_desk_shifts(org_id,site_code);
alter table private.hospital_desk_shifts enable row level security;
alter table private.hospital_desk_shifts force row level security;
revoke all on private.hospital_desk_shifts from public, anon, authenticated, service_role;

create function public.hospital_desk_queue(p_org uuid, p_queue_ref uuid default null)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare duty private.hospital_desk_shifts; result jsonb;
begin
  if not private.is_org_member(p_org) or not private.has_module_action(p_org,'clinic','access') then
    raise exception 'Desk assignment required' using errcode='42501';
  end if;
  begin
    select s.* into strict duty from private.hospital_desk_shifts s
    join public.staff_role_bindings b on (b.org_id,b.user_id)=(s.org_id,s.user_id)
    where s.org_id=p_org and s.user_id=auth.uid() and b.role_key='pos_clinic_desk'
      and b.active and s.site_code=any(b.site_codes)
      and s.starts_at <= statement_timestamp() and statement_timestamp() < s.ends_at;
  exception when no_data_found or too_many_rows then
    raise exception 'Desk assignment required' using errcode='42501';
  end;
  select coalesce(jsonb_agg(jsonb_build_object('queue_ref',a.id,'scheduled_at',a.starts_at,
    'destination',svc.name,'status',a.status) order by a.starts_at,a.id),'[]'::jsonb)
    into result from public.clinic_appointments a
    join public.clinic_rooms room on (room.org_id,room.id)=(a.org_id,a.room_id)
    join public.clinic_services svc on (svc.org_id,svc.id)=(a.org_id,a.service_id)
    where a.org_id=duty.org_id and room.site_code=duty.site_code
      and a.starts_at>=duty.starts_at and a.starts_at<duty.ends_at
      and (p_queue_ref is null or a.id=p_queue_ref);
  return result;
end $$;
revoke all on function public.hospital_desk_queue(uuid,uuid) from public,anon,service_role;
grant execute on function public.hospital_desk_queue(uuid,uuid) to authenticated;
