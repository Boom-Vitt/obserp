-- Complete clinic scheduling and reminder delivery (#329).
alter table public.clinic_appointments drop constraint clinic_appointments_status_check;
alter table public.clinic_appointments add constraint clinic_appointments_status_check
  check (status in ('booked','cancelled','completed','no_show'));
alter table public.clinic_appointments
  add column series_id uuid,
  add column reminder_contact_id uuid references public.contacts(id) on delete set null,
  add column reminder_language text not null default 'th' check (reminder_language in ('th','en'));
create index clinic_appointments_reminder_contact_idx on public.clinic_appointments(reminder_contact_id);

create table public.clinic_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  reminder_minutes integer not null default 1440 check (reminder_minutes between 5 and 10080)
);
create table public.clinic_days_off (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  practitioner_id uuid references auth.users(id) on delete cascade,
  room_id uuid,
  day date not null,
  primary key(org_id,id),
  foreign key(org_id,room_id) references public.clinic_rooms(org_id,id) on delete cascade,
  check (num_nonnulls(practitioner_id,room_id)<=1)
);
create index clinic_days_off_practitioner_idx on public.clinic_days_off(practitioner_id);
create index clinic_days_off_room_idx on public.clinic_days_off(org_id,room_id);
create table public.clinic_waitlist (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  client_id uuid not null,
  service_id uuid not null,
  practitioner_id uuid references auth.users(id) on delete set null,
  status text not null default 'waiting' check(status in ('waiting','booked','removed')),
  appointment_id uuid,
  created_at timestamptz not null default now(),
  primary key(org_id,id),
  foreign key(org_id,client_id) references public.clients(org_id,id) on delete cascade,
  foreign key(org_id,service_id) references public.clinic_services(org_id,id) on delete cascade,
  foreign key(org_id,appointment_id) references public.clinic_appointments(org_id,id) on delete cascade
);
create index clinic_waitlist_client_idx on public.clinic_waitlist(org_id,client_id);
create index clinic_waitlist_service_idx on public.clinic_waitlist(org_id,service_id);
create index clinic_waitlist_practitioner_idx on public.clinic_waitlist(practitioner_id);
create index clinic_waitlist_appointment_idx on public.clinic_waitlist(org_id,appointment_id);
create unique index clinic_waitlist_pending_idx on public.clinic_waitlist(org_id,client_id,service_id) where status='waiting';
do $$ declare t text; begin
  foreach t in array array['clinic_settings','clinic_days_off','clinic_waitlist'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('create policy clinic_rpc_only on public.%I for all to authenticated using(false) with check(false)',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
  end loop;
end $$;

create table private.clinic_reminder_deliveries (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  appointment_id uuid not null,
  starts_at timestamptz not null,
  contact_id uuid not null references public.contacts(id) on delete cascade,
  status text not null default 'sending' check(status in ('sending','sent','failed')),
  lease_token uuid not null default gen_random_uuid(),
  lease_until timestamptz not null default now()+interval '10 minutes',
  unique(org_id,appointment_id,starts_at),
  foreign key(org_id,appointment_id) references public.clinic_appointments(org_id,id) on delete cascade
);
create index clinic_reminder_deliveries_contact_idx on private.clinic_reminder_deliveries(contact_id);
alter table private.clinic_reminder_deliveries enable row level security;
alter table private.clinic_reminder_deliveries force row level security;
revoke all on private.clinic_reminder_deliveries from public,anon,authenticated,service_role;

create function private.claim_clinic_reminders(p_org uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare result jsonb;
begin
  with due as (
    select a.org_id,a.id,a.starts_at,a.reminder_contact_id,a.reminder_language,c.email
    from public.clinic_appointments a join public.contacts c on c.org_id=a.org_id and c.client_id=a.client_id and c.id=a.reminder_contact_id
    where (p_org is null or a.org_id=p_org) and a.status='booked' and a.starts_at>now()
      and a.starts_at<=now()+make_interval(mins=>coalesce((select reminder_minutes from public.clinic_settings where org_id=a.org_id),1440))
      and nullif(btrim(c.email),'') is not null
      and not exists(select 1 from private.clinic_reminder_deliveries d where d.org_id=a.org_id and d.appointment_id=a.id and d.starts_at=a.starts_at)
    order by a.starts_at,a.id limit 10 for update of a skip locked
  ), claimed as (
    insert into private.clinic_reminder_deliveries(org_id,appointment_id,starts_at,contact_id)
      select org_id,id,starts_at,reminder_contact_id from due on conflict do nothing returning *
  ) select coalesce(jsonb_agg(jsonb_build_object('id',d.id,'orgId',d.org_id,'leaseToken',d.lease_token,'leaseUntil',d.lease_until,
    'startsAt',d.starts_at,'email',btrim(c.email),'language',c.reminder_language)),'[]'::jsonb) into result
    from claimed d join due c on c.org_id=d.org_id and c.id=d.appointment_id;
  return result;
end $$;
revoke all on function private.claim_clinic_reminders(uuid) from public,anon,authenticated,service_role;

create function private.finish_clinic_reminder(p_org uuid,p_id uuid,p_lease uuid,p_sent boolean)
returns boolean language plpgsql security definer set search_path='' as $$
begin
  if p_sent is null then raise exception 'Delivery outcome required' using errcode='22023'; end if;
  update private.clinic_reminder_deliveries set status=case when p_sent then 'sent' else 'failed' end
    where id=p_id and (p_org is null or org_id=p_org) and lease_token=p_lease and status='sending' and lease_until>now();
  return found;
end $$;
revoke all on function private.finish_clinic_reminder(uuid,uuid,uuid,boolean) from public,anon,authenticated,service_role;

create function public.claim_clinic_reminders() returns jsonb language sql security definer set search_path='' as $$
  select private.claim_clinic_reminders(null);
$$;
create function public.finish_clinic_reminder(p_id uuid,p_lease uuid,p_sent boolean) returns boolean language sql security definer set search_path='' as $$
  select private.finish_clinic_reminder(null,p_id,p_lease,p_sent);
$$;
revoke all on function public.claim_clinic_reminders(),public.finish_clinic_reminder(uuid,uuid,boolean) from public,anon,authenticated;
grant execute on function public.claim_clinic_reminders(),public.finish_clinic_reminder(uuid,uuid,boolean) to service_role;

create or replace function private.clinic_place_appointment(
  p_org uuid, p_self uuid, p_practitioner uuid, p_room uuid, p_start timestamptz, p_end timestamptz
) returns void language plpgsql security definer set search_path = '' as $$
declare
  local_start timestamp := p_start at time zone 'Asia/Bangkok';
  local_day smallint;
  from_minute integer;
  to_minute integer;
  lock_key text;
begin
  if p_start is null or p_end is null or not isfinite(p_start) or p_start <> date_trunc('minute', p_start)
     or p_start < now() or p_start > now() + interval '2 years' then
    raise exception 'Choose a future start time on a whole minute' using errcode = '22023';
  end if;
  local_day := extract(dow from local_start);
  from_minute := extract(hour from local_start)::integer * 60 + extract(minute from local_start)::integer;
  to_minute := from_minute + (extract(epoch from (p_end - p_start)) / 60)::integer;
  if to_minute > 1440 then
    raise exception 'An appointment must end on the day it starts' using errcode = '22023';
  end if;
  if not exists (select 1 from public.user_roles where org_id = p_org and user_id = p_practitioner and role_key = 'practitioner' and private.is_org_member_user(p_org,p_practitioner)) then
    raise exception 'Practitioner unavailable' using errcode = 'P0002';
  end if;
  if p_room is not null and not exists (select 1 from public.clinic_rooms where org_id = p_org and id = p_room and active) then
    raise exception 'Room unavailable' using errcode = 'P0002';
  end if;

  -- One lock per practitioner and per room, always in the same order, so two
  -- requests for the same slot run one after the other and the second one
  -- sees the first booking.
  for lock_key in
    select k from unnest(array[p_org::text || ':practitioner:' || p_practitioner::text, p_org::text || ':room:' || p_room::text]) k
    where k is not null order by k
  loop
    perform pg_advisory_xact_lock(hashtextextended(lock_key, 0));
  end loop;

  if exists (select 1 from public.clinic_days_off d where d.org_id=p_org and d.day=local_start::date
    and ((d.practitioner_id is null and d.room_id is null) or d.practitioner_id=p_practitioner or d.room_id=p_room)) then
    raise exception 'Clinic or resource is closed that day' using errcode='23514';
  end if;

  if exists (select 1 from public.clinic_schedule_hours where org_id = p_org and practitioner_id = p_practitioner)
     and not exists (
       select 1 from public.clinic_schedule_hours
       where org_id = p_org and practitioner_id = p_practitioner and weekday = local_day
         and start_minute <= from_minute and end_minute >= to_minute
     ) then
    raise exception 'Outside practitioner hours' using errcode = '23514';
  end if;
  if p_room is not null and exists (select 1 from public.clinic_schedule_hours where org_id = p_org and room_id = p_room)
     and not exists (
       select 1 from public.clinic_schedule_hours
       where org_id = p_org and room_id = p_room and weekday = local_day
         and start_minute <= from_minute and end_minute >= to_minute
     ) then
    raise exception 'Outside room hours' using errcode = '23514';
  end if;

  -- Back-to-back bookings are allowed: a slot that ends at 10:00 does not
  -- overlap one that starts at 10:00.
  if exists (
    select 1 from public.clinic_appointments a
    where a.org_id = p_org and a.status = 'booked' and a.id is distinct from p_self
      and a.starts_at < p_end and a.ends_at > p_start
      and (a.practitioner_id = p_practitioner or (p_room is not null and a.room_id = p_room))
  ) then
    raise exception 'Time slot already booked' using errcode = '23P01';
  end if;
end;
$$;
revoke all on function private.clinic_place_appointment(uuid, uuid, uuid, uuid, timestamptz, timestamptz)
  from public, anon, authenticated, service_role;

create or replace function public.clinic_appointment_command(p_org uuid, p_command text, p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  actor uuid := (select auth.uid());
  manager boolean;
  repetitions integer;
  occurrence integer;
  series uuid;
  ids jsonb := '[]';
  base_start timestamptz;
  wait_entry public.clinic_waitlist;
  contact uuid;
  appointment public.clinic_appointments;
  service public.clinic_services;
  target uuid;
  practitioner uuid;
  room uuid;
  start_at timestamptz;
  end_at timestamptz;
  from_at timestamptz;
  to_at timestamptz;
begin
  if actor is null or not private.clinic_appointments_module(p_org) then
    raise exception 'Appointments access required' using errcode = '42501';
  end if;
  manager := private.is_org_staff(p_org);

  if p_command <> 'workspace' and p_command <> 'search_clients' then
    perform pg_advisory_xact_lock(hashtextextended(p_org::text || ':clinic',0));
  end if;

  if p_command in ('queue_reminders','claim_reminders','finish_reminder') then
    if not manager then raise exception 'Reminder worker requires owner or admin' using errcode='42501'; end if;
    if p_command='queue_reminders' then return private.queue_clinic_reminders(p_org,clock_timestamp()); end if;
    if p_command='claim_reminders' then return private.claim_clinic_reminders(p_org); end if;
    return to_jsonb(private.finish_clinic_reminder(p_org,(p_data->>'id')::uuid,(p_data->>'lease_token')::uuid,(p_data->>'sent')::boolean));
  end if;

  if p_command = 'search_clients' then
    if length(coalesce(p_data->>'query',''))>120 then raise exception 'Search too long' using errcode='22023'; end if;
    return coalesce((select jsonb_agg(jsonb_build_object('id',c.id,'name',c.name,'contacts',
      coalesce((select jsonb_agg(jsonb_build_object('id',x.id,'name',x.name) order by x.created_at,x.id)
        from public.contacts x where x.org_id=p_org and x.client_id=c.id and nullif(btrim(x.email),'') is not null),'[]'::jsonb)) order by c.name,c.id)
      from (select id,name from public.clients where org_id=p_org
        and position(lower(coalesce(p_data->>'query','')) in lower(name))>0 order by name,id limit 50) c),'[]'::jsonb);
  end if;

  if p_command = 'workspace' then
    from_at := (p_data->>'from')::timestamptz;
    to_at := (p_data->>'to')::timestamptz;
    if from_at is null or to_at is null or to_at <= from_at or to_at - from_at > interval '32 days' then
      raise exception 'Invalid calendar window' using errcode = '22023';
    end if;
    return jsonb_build_object(
      'manager', manager,
      'reminderMinutes', coalesce((select reminder_minutes from public.clinic_settings where org_id=p_org),1440),
      'daysOff', coalesce((select jsonb_agg(jsonb_build_object('id',id,'practitionerId',practitioner_id,'roomId',room_id,'day',day) order by day,id)
        from public.clinic_days_off where org_id=p_org and day between (from_at at time zone 'Asia/Bangkok')::date and (to_at at time zone 'Asia/Bangkok')::date),'[]'::jsonb),
      'waitlist', coalesce((select jsonb_agg(jsonb_build_object('id',w.id,'clientId',w.client_id,'clientName',c.name,
        'serviceId',w.service_id,'serviceName',s.name,'practitionerId',w.practitioner_id) order by w.created_at,w.id)
        from public.clinic_waitlist w join public.clients c on c.org_id=w.org_id and c.id=w.client_id
        join public.clinic_services s on s.org_id=w.org_id and s.id=w.service_id where w.org_id=p_org and w.status='waiting'),'[]'::jsonb),
      'services', coalesce((
        select jsonb_agg(jsonb_build_object('id', id, 'name', name, 'slotMinutes', slot_minutes, 'active', active) order by name, id)
        from public.clinic_services where org_id = p_org), '[]'::jsonb),
      'rooms', coalesce((
        select jsonb_agg(jsonb_build_object('id', id, 'name', name, 'active', active) order by name, id)
        from public.clinic_rooms where org_id = p_org), '[]'::jsonb),
      'practitioners', coalesce((
        select jsonb_agg(jsonb_build_object('id', u.user_id, 'name', coalesce(nullif(btrim(p.full_name), ''), 'Practitioner')) order by p.full_name, u.user_id)
        from public.user_roles u left join public.profiles p on p.id = u.user_id
        where u.org_id = p_org and u.role_key = 'practitioner' and private.is_org_member_user(p_org,u.user_id)), '[]'::jsonb),
      'clients', coalesce((
        select jsonb_agg(jsonb_build_object('id', c.id, 'name', c.name, 'contacts',
          coalesce((select jsonb_agg(jsonb_build_object('id',x.id,'name',x.name) order by x.created_at,x.id)
            from public.contacts x where x.org_id=p_org and x.client_id=c.id and nullif(btrim(x.email),'') is not null),'[]'::jsonb)) order by c.name, c.id)
        from (select id, name from public.clients where org_id = p_org order by name, id limit 500) c), '[]'::jsonb),
      'hours', coalesce((
        select jsonb_agg(jsonb_build_object('id', id, 'practitionerId', practitioner_id, 'roomId', room_id, 'weekday', weekday,
          'startMinute', start_minute, 'endMinute', end_minute) order by weekday, start_minute, id)
        from public.clinic_schedule_hours where org_id = p_org), '[]'::jsonb),
      'appointments', coalesce((
        select jsonb_agg(jsonb_build_object('id', a.id, 'clientId', a.client_id, 'clientName', c.name,
          'practitionerId', a.practitioner_id, 'roomId', a.room_id, 'serviceId', a.service_id, 'serviceName', s.name,
          'startsAt', a.starts_at, 'endsAt', a.ends_at, 'reminderQueued', a.reminder_queued_at is not null,
          'status',a.status,'seriesId',a.series_id,'reminderContactId',a.reminder_contact_id,'reminderLanguage',a.reminder_language,
          'deliveryStatus',(select case when d.status='sending' and d.lease_until<now() then 'uncertain' else d.status end
            from private.clinic_reminder_deliveries d where d.org_id=a.org_id and d.appointment_id=a.id and d.starts_at=a.starts_at)) order by a.starts_at, a.id)
        from public.clinic_appointments a
          join public.clients c on c.org_id = a.org_id and c.id = a.client_id
          join public.clinic_services s on s.org_id = a.org_id and s.id = a.service_id
        where a.org_id = p_org and a.status <> 'cancelled' and a.starts_at < to_at and a.ends_at > from_at), '[]'::jsonb)
    );
  end if;

  if p_command in ('save_settings','add_day_off','delete_day_off') then
    if not manager then raise exception 'Clinic setup requires owner or admin' using errcode='42501'; end if;
    if p_command='save_settings' then
      if p_data->>'reminder_minutes' is null then raise exception 'Lead time required' using errcode='22023'; end if;
      insert into public.clinic_settings(org_id,reminder_minutes) values(p_org,(p_data->>'reminder_minutes')::integer)
        on conflict(org_id) do update set reminder_minutes=excluded.reminder_minutes;
    elsif p_command='delete_day_off' then
      delete from public.clinic_days_off where org_id=p_org and id=(p_data->>'id')::uuid;
      if not found then raise exception 'Closure unavailable' using errcode='P0002'; end if;
    else
      practitioner := nullif(p_data->>'practitioner_id','')::uuid;
      room := nullif(p_data->>'room_id','')::uuid;
      if p_data->>'day' is null or (practitioner is not null and room is not null) then raise exception 'Invalid closure' using errcode='22023'; end if;
      if practitioner is not null and not exists(select 1 from public.user_roles where org_id=p_org and user_id=practitioner and role_key='practitioner' and private.is_org_member_user(p_org,practitioner)) then
        raise exception 'Practitioner unavailable' using errcode='P0002';
      end if;
      if exists(select 1 from public.clinic_appointments where org_id=p_org and status='booked'
        and (starts_at at time zone 'Asia/Bangkok')::date=(p_data->>'day')::date
        and ((practitioner is null and room is null) or practitioner_id=practitioner or room_id=room)) then
        raise exception 'Move or cancel bookings before closing a day' using errcode='23P01';
      end if;
      insert into public.clinic_days_off(org_id,practitioner_id,room_id,day) values(p_org,practitioner,room,(p_data->>'day')::date);
    end if;
    return '{}';
  end if;

  if p_command='join_waitlist' then
    practitioner := nullif(p_data->>'practitioner_id','')::uuid;
    if practitioner is not null and not exists(select 1 from public.user_roles where org_id=p_org and user_id=practitioner and role_key='practitioner' and private.is_org_member_user(p_org,practitioner)) then
      raise exception 'Practitioner unavailable' using errcode='P0002';
    end if;
    if not exists(select 1 from public.clinic_services where org_id=p_org and id=(p_data->>'service_id')::uuid and active) then
      raise exception 'Service unavailable' using errcode='P0002';
    end if;
    insert into public.clinic_waitlist(org_id,client_id,service_id,practitioner_id)
      values(p_org,(p_data->>'client_id')::uuid,(p_data->>'service_id')::uuid,practitioner)
      on conflict(org_id,client_id,service_id) where status='waiting' do nothing;
    return '{}';
  elsif p_command='remove_waitlist' then
    update public.clinic_waitlist set status='removed' where org_id=p_org and id=(p_data->>'id')::uuid and status='waiting';
    if not found then raise exception 'Waiting entry unavailable' using errcode='P0002'; end if;
    return '{}';
  end if;

  if p_command in ('save_service', 'save_room', 'add_hours', 'delete_hours') then
    if not manager then
      raise exception 'Only an owner or admin can change the clinic setup' using errcode = '42501';
    end if;
    target := nullif(p_data->>'id', '')::uuid;
    if p_command = 'save_service' then
      if target is null then
        insert into public.clinic_services (org_id, name, slot_minutes, active)
          values (p_org, btrim(p_data->>'name'), (p_data->>'slot_minutes')::integer, coalesce((p_data->>'active')::boolean, true));
      else
        update public.clinic_services set name = btrim(p_data->>'name'), slot_minutes = (p_data->>'slot_minutes')::integer,
          active = coalesce((p_data->>'active')::boolean, true) where org_id = p_org and id = target;
        if not found then raise exception 'Service unavailable' using errcode = 'P0002'; end if;
      end if;
    elsif p_command = 'save_room' then
      if target is null then
        insert into public.clinic_rooms (org_id, name, active)
          values (p_org, btrim(p_data->>'name'), coalesce((p_data->>'active')::boolean, true));
      else
        update public.clinic_rooms set name = btrim(p_data->>'name'), active = coalesce((p_data->>'active')::boolean, true)
          where org_id = p_org and id = target;
        if not found then raise exception 'Room unavailable' using errcode = 'P0002'; end if;
      end if;
    elsif p_command = 'add_hours' then
      practitioner := nullif(p_data->>'practitioner_id', '')::uuid;
      room := nullif(p_data->>'room_id', '')::uuid;
      if practitioner is not null and not exists (
        select 1 from public.user_roles where org_id = p_org and user_id = practitioner and role_key = 'practitioner' and private.is_org_member_user(p_org,practitioner)) then
        raise exception 'Practitioner unavailable' using errcode = 'P0002';
      end if;
      insert into public.clinic_schedule_hours (org_id, practitioner_id, room_id, weekday, start_minute, end_minute)
        values (p_org, practitioner, room, (p_data->>'weekday')::smallint, (p_data->>'start_minute')::integer, (p_data->>'end_minute')::integer);
    else
      delete from public.clinic_schedule_hours where org_id = p_org and id = target;
      if not found then raise exception 'Hours unavailable' using errcode = 'P0002'; end if;
    end if;
    return '{}'::jsonb;
  end if;

  if p_command = 'book' then
    select * into service from public.clinic_services
      where org_id = p_org and id = (p_data->>'service_id')::uuid and active;
    if not found then raise exception 'Service unavailable' using errcode = 'P0002'; end if;
    if not exists (select 1 from public.clients where org_id = p_org and id = (p_data->>'client_id')::uuid) then
      raise exception 'Client unavailable' using errcode = 'P0002';
    end if;
    repetitions := coalesce((p_data->>'repeat_count')::integer,1);
    if repetitions not between 1 and 12 then raise exception 'Repeat count must be 1 to 12' using errcode='22023'; end if;
    contact := nullif(p_data->>'reminder_contact_id','')::uuid;
    if contact is not null and not exists(select 1 from public.contacts where org_id=p_org and client_id=(p_data->>'client_id')::uuid and id=contact and nullif(btrim(email),'') is not null) then
      raise exception 'Reminder contact unavailable' using errcode='P0002';
    end if;
    if p_data->>'waitlist_id' is not null then
      select * into wait_entry from public.clinic_waitlist where org_id=p_org and id=(p_data->>'waitlist_id')::uuid and status='waiting' for update;
      if not found or wait_entry.client_id<>(p_data->>'client_id')::uuid or wait_entry.service_id<>service.id or repetitions<>1
        or (wait_entry.practitioner_id is not null and wait_entry.practitioner_id<>(p_data->>'practitioner_id')::uuid) then
        raise exception 'Waiting entry does not match booking' using errcode='22023';
      end if;
    end if;
    practitioner := (p_data->>'practitioner_id')::uuid;
    room := nullif(p_data->>'room_id', '')::uuid;
    base_start := (p_data->>'starts_at')::timestamptz;
    if repetitions>1 then series:=gen_random_uuid(); end if;
    for occurrence in 0..repetitions-1 loop
    start_at := base_start + make_interval(days=>7*occurrence);
    end_at := start_at + make_interval(mins => service.slot_minutes);
    perform private.clinic_place_appointment(p_org, null, practitioner, room, start_at, end_at);
    insert into public.clinic_appointments (org_id, client_id, practitioner_id, room_id, service_id, starts_at, ends_at, created_by,series_id,reminder_contact_id,reminder_language)
      values (p_org, (p_data->>'client_id')::uuid, practitioner, room, service.id, start_at, end_at, actor,series,contact,coalesce(p_data->>'reminder_language','th'))
      returning id into target;
    insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary)
      values (p_org, actor, 'clinic_appointment', target, 'created', 'Booked clinic appointment');
    ids:=ids||jsonb_build_array(target);
    end loop;
    if wait_entry.id is not null then
      update public.clinic_waitlist set status='booked',appointment_id=target where org_id=p_org and id=wait_entry.id;
    end if;
    return jsonb_build_object('id',target,'ids',ids);
  elsif p_command in ('reschedule', 'cancel','complete','no_show') then
    select * into appointment from public.clinic_appointments
      where org_id = p_org and id = (p_data->>'id')::uuid and status = 'booked' for update;
    if not found then raise exception 'Appointment unavailable' using errcode = 'P0002'; end if;
    if exists(select 1 from private.clinic_reminder_deliveries where org_id=p_org and appointment_id=appointment.id
      and starts_at=appointment.starts_at and status='sending' and lease_until>now()) then
      raise exception 'Reminder is being delivered; retry shortly' using errcode='55P03';
    end if;
    if p_command in ('complete','no_show') then
      if appointment.starts_at>now() then raise exception 'Visit has not started' using errcode='22023'; end if;
      update public.clinic_appointments set status=case when p_command='complete' then 'completed' else 'no_show' end,updated_at=now()
        where org_id=p_org and id=appointment.id;
      delete from public.outbound_events where org_id=p_org and event_type='appointment.reminder' and status<>'delivered'
        and (lease_expires_at is null or lease_expires_at<=now()) and payload->>'appointmentId'=appointment.id::text;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org,actor,'clinic_appointment',appointment.id,'updated','Recorded clinic attendance');
      return jsonb_build_object('id',appointment.id);
    end if;
    -- A reminder that is still waiting in the outbox would announce the old time.
    delete from public.outbound_events
      where org_id = p_org and event_type = 'appointment.reminder' and status <> 'delivered'
        and (lease_expires_at is null or lease_expires_at <= now()) and payload->>'appointmentId' = appointment.id::text;
    if p_command = 'cancel' then
      update public.clinic_appointments set status = 'cancelled', cancelled_by = actor, cancelled_at = now(), updated_at = now()
        where org_id = p_org and id = appointment.id;
      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary)
        values (p_org, actor, 'clinic_appointment', appointment.id, 'cancelled', 'Cancelled clinic appointment');
      return jsonb_build_object('id', appointment.id);
    end if;
    practitioner := (p_data->>'practitioner_id')::uuid;
    room := nullif(p_data->>'room_id', '')::uuid;
    start_at := (p_data->>'starts_at')::timestamptz;
    -- The slot keeps the length it was booked with.
    end_at := start_at + (appointment.ends_at - appointment.starts_at);
    perform private.clinic_place_appointment(p_org, appointment.id, practitioner, room, start_at, end_at);
    -- A moved appointment gets a new reminder.
    update public.clinic_appointments set practitioner_id = practitioner, room_id = room, starts_at = start_at, ends_at = end_at,
      reminder_queued_at = null, updated_at = now() where org_id = p_org and id = appointment.id;
    insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary)
      values (p_org, actor, 'clinic_appointment', appointment.id, 'updated', 'Rescheduled clinic appointment');
    return jsonb_build_object('id', appointment.id);
  end if;

  raise exception 'Invalid appointment command' using errcode = '22023';
end;
$$;
revoke all on function public.clinic_appointment_command(uuid, text, jsonb) from public, anon, service_role;
grant execute on function public.clinic_appointment_command(uuid, text, jsonb) to authenticated;

create function private.queue_clinic_reminders(p_org uuid,p_now timestamptz)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  effective_now timestamptz := coalesce(p_now, clock_timestamp());
  queued integer;
begin
  with due as (
    select a.org_id, a.id from public.clinic_appointments a
    where (p_org is null or a.org_id=p_org) and a.status = 'booked' and a.reminder_contact_id is null and a.reminder_queued_at is null
      and a.starts_at > effective_now and a.starts_at <= effective_now + make_interval(mins=>coalesce((select reminder_minutes from public.clinic_settings where org_id=a.org_id),1440))
    order by a.starts_at limit 500
    for update skip locked
  ), marked as (
    update public.clinic_appointments a set reminder_queued_at = effective_now
    from due where a.org_id = due.org_id and a.id = due.id
    returning a.org_id, a.id, a.client_id, a.practitioner_id, a.service_id, a.starts_at
  ), sent as (
    insert into public.outbound_events (org_id, event_type, payload)
    select m.org_id, 'appointment.reminder', jsonb_build_object(
      'appointmentId', m.id, 'clientId', m.client_id, 'practitionerId', m.practitioner_id,
      'service', s.name, 'startsAt', m.starts_at,
      'messageTh', 'แจ้งเตือนนัดหมาย: ' || s.name || ' วันที่ ' || to_char(m.starts_at at time zone 'Asia/Bangkok', 'DD/MM/YYYY')
        || ' เวลา ' || to_char(m.starts_at at time zone 'Asia/Bangkok', 'HH24:MI') || ' น.',
      'messageEn', 'Appointment reminder: ' || s.name || ' on ' || to_char(m.starts_at at time zone 'Asia/Bangkok', 'YYYY-MM-DD')
        || ' at ' || to_char(m.starts_at at time zone 'Asia/Bangkok', 'HH24:MI') || ' (Bangkok time).')
    from marked m join public.clinic_services s on s.org_id = m.org_id and s.id = m.service_id
    returning 1
  )
  select count(*) into queued from sent;
  return jsonb_build_object('queued', queued);
end;
$$;
revoke all on function private.queue_clinic_reminders(uuid,timestamptz) from public,anon,authenticated,service_role;
create or replace function public.queue_clinic_appointment_reminders(p_now timestamptz default clock_timestamp())
returns jsonb language sql security definer set search_path='' as $$
  select private.queue_clinic_reminders(null,coalesce(p_now,clock_timestamp()));
$$;
revoke all on function public.queue_clinic_appointment_reminders(timestamptz) from public,anon,authenticated;
grant execute on function public.queue_clinic_appointment_reminders(timestamptz) to service_role;

create function public.clinic_reminder_command(p_org_id uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
begin
  if p_command not in ('queue_reminders','claim_reminders','finish_reminder') or p_command is null then
    raise exception 'Invalid reminder command' using errcode='22023';
  end if;
  return public.clinic_appointment_command(p_org_id,p_command,p_data);
end $$;
revoke all on function public.clinic_reminder_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.clinic_reminder_command(uuid,text,jsonb) to authenticated;

alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled'));
alter table private.mobile_push_deliveries drop constraint mobile_push_deliveries_event_check;
alter table private.mobile_push_deliveries add constraint mobile_push_deliveries_event_check check(event in ('approval_requested','agent_completed','ocr_completed','chat_message','appointment_booked','appointment_rescheduled','appointment_cancelled'));

create or replace function private.mobile_push_allowed(p_org uuid,p_user uuid,p_event text)
returns boolean language sql stable security definer set search_path='' as $$
  select exists (select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user
    and m.deactivated_at is null and (p_event<>'approval_requested' or m.role in ('owner','admin')))
    and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key='notifications:access')
    and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key=
        case when p_event='chat_message' then 'chat:access' when p_event like 'appointment_%' then 'appointments:access' when p_event='ocr_completed' then 'documents:access' else 'assistant:access' end)
    and p_event in ('approval_requested','agent_completed','ocr_completed','chat_message','appointment_booked','appointment_rescheduled','appointment_cancelled');
$$;

create function private.notify_clinic_booking() returns trigger language plpgsql security definer set search_path='' as $$
declare event_key text; source text; link text;
begin
  link:='/appointments?view=day&date='||to_char(new.starts_at at time zone 'Asia/Bangkok','YYYY-MM-DD')||'&edit='||new.id::text||'#edit';
  if tg_op='INSERT' then event_key:='appointment_booked';
  elsif new.status='cancelled' and old.status='booked' then event_key:='appointment_cancelled';
  elsif new.status='booked' and (new.starts_at<>old.starts_at or new.practitioner_id<>old.practitioner_id or new.room_id is distinct from old.room_id) then
    event_key:='appointment_rescheduled';
  else return new; end if;
  source:=new.id::text||':'||new.updated_at::text;
  if tg_op='UPDATE' and old.practitioner_id<>new.practitioner_id then
    perform private.notify_mobile_result(new.org_id,old.practitioner_id,'appointment_rescheduled',source||':old',link);
  end if;
  perform private.notify_mobile_result(new.org_id,new.practitioner_id,event_key,source,link);
  return new;
end $$;
revoke all on function private.notify_clinic_booking() from public,anon,authenticated,service_role;
create trigger clinic_booking_notification after insert or update on public.clinic_appointments
  for each row execute function private.notify_clinic_booking();

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,case when c.relname='clinic_settings' then 'internal' else 'health' end,'unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r'
  and c.relname in ('clinic_settings','clinic_days_off','clinic_waitlist','clinic_appointments') on conflict do nothing;

insert into private.guardrail_table_rules values
  ('public','clinic_settings','server_only','{}','{}','Clinic setup is owner/admin command-only'),
  ('public','clinic_days_off','server_only','{}','{}','Clinic closures are owner/admin command-only'),
  ('public','clinic_waitlist','server_only','{}','{}','Clinic waiting entries are appointment-module command-only');
do $$ declare target text; begin
  foreach target in array array['clinic_settings','clinic_days_off','clinic_waitlist'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',target);
  end loop;
end $$;
