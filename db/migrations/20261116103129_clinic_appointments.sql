-- Clinic appointment booking (#329).
-- Services carry a slot length; practitioners and rooms carry weekly hours in
-- Bangkok time; a booking cannot overlap another booking of the same
-- practitioner or room. Every read and write goes through
-- clinic_appointment_command, which checks the appointments module. Direct
-- table access is revoked, so that command is the only writer.

create table public.clinic_services (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  name text not null check (length(btrim(name)) between 1 and 120),
  slot_minutes integer not null check (slot_minutes between 5 and 480),
  active boolean not null default true,
  created_at timestamptz not null default now(),
  primary key (org_id, id)
);

create table public.clinic_rooms (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  name text not null check (length(btrim(name)) between 1 and 120),
  active boolean not null default true,
  created_at timestamptz not null default now(),
  primary key (org_id, id)
);

-- One weekly window for a practitioner or a room. Weekday 0 is Sunday. A
-- resource with no windows at all is bookable at any time.
create table public.clinic_schedule_hours (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  practitioner_id uuid references auth.users(id) on delete cascade,
  room_id uuid,
  weekday smallint not null check (weekday between 0 and 6),
  start_minute integer not null check (start_minute between 0 and 1439),
  end_minute integer not null check (end_minute between 1 and 1440),
  created_at timestamptz not null default now(),
  primary key (org_id, id),
  foreign key (org_id, room_id) references public.clinic_rooms (org_id, id) on delete cascade,
  check (num_nonnulls(practitioner_id, room_id) = 1),
  check (start_minute < end_minute)
);
create index clinic_schedule_hours_practitioner_idx on public.clinic_schedule_hours (practitioner_id);
create index clinic_schedule_hours_room_idx on public.clinic_schedule_hours (org_id, room_id);

create table public.clinic_appointments (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  client_id uuid not null,
  practitioner_id uuid not null references auth.users(id) on delete cascade,
  room_id uuid,
  service_id uuid not null,
  starts_at timestamptz not null,
  ends_at timestamptz not null,
  status text not null default 'booked' check (status in ('booked', 'cancelled')),
  reminder_queued_at timestamptz,
  created_by uuid references auth.users(id) on delete set null,
  cancelled_by uuid references auth.users(id) on delete set null,
  cancelled_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (org_id, id),
  foreign key (org_id, client_id) references public.clients (org_id, id) on delete cascade,
  foreign key (org_id, room_id) references public.clinic_rooms (org_id, id) on delete restrict,
  foreign key (org_id, service_id) references public.clinic_services (org_id, id) on delete restrict,
  check (ends_at > starts_at)
);
create index clinic_appointments_client_idx on public.clinic_appointments (org_id, client_id);
create index clinic_appointments_practitioner_idx on public.clinic_appointments (practitioner_id, starts_at);
create index clinic_appointments_room_idx on public.clinic_appointments (org_id, room_id, starts_at);
create index clinic_appointments_service_idx on public.clinic_appointments (org_id, service_id);
create index clinic_appointments_window_idx on public.clinic_appointments (org_id, starts_at);
create index clinic_appointments_created_by_idx on public.clinic_appointments (created_by);
create index clinic_appointments_cancelled_by_idx on public.clinic_appointments (cancelled_by);
create index clinic_appointments_reminder_idx on public.clinic_appointments (starts_at)
  where status = 'booked' and reminder_queued_at is null;

alter table public.clinic_services enable row level security;
alter table public.clinic_services force row level security;
alter table public.clinic_rooms enable row level security;
alter table public.clinic_rooms force row level security;
alter table public.clinic_schedule_hours enable row level security;
alter table public.clinic_schedule_hours force row level security;
alter table public.clinic_appointments enable row level security;
alter table public.clinic_appointments force row level security;
create policy clinic_services_rpc_only on public.clinic_services for all to authenticated using (false) with check (false);
create policy clinic_rooms_rpc_only on public.clinic_rooms for all to authenticated using (false) with check (false);
create policy clinic_schedule_hours_rpc_only on public.clinic_schedule_hours for all to authenticated using (false) with check (false);
create policy clinic_appointments_rpc_only on public.clinic_appointments for all to authenticated using (false) with check (false);
revoke all on public.clinic_services, public.clinic_rooms, public.clinic_schedule_hours, public.clinic_appointments
  from public, anon, authenticated, service_role;

create policy clinic_appointment_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check (entity <> 'clinic_appointment');

create function private.clinic_appointments_module(p_org uuid) returns boolean
language sql stable security definer set search_path = '' as $$
  select private.is_org_member(p_org) and 'appointments:access' = any(public.my_permissions(p_org));
$$;
revoke all on function private.clinic_appointments_module(uuid) from public, anon, service_role;
grant execute on function private.clinic_appointments_module(uuid) to authenticated;

-- Checks one slot and takes the locks that make the check safe. Raises 23P01
-- when the practitioner or room is already booked, 23514 when the slot is
-- outside their hours.
create function private.clinic_place_appointment(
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
  if not exists (select 1 from public.user_roles where org_id = p_org and user_id = p_practitioner and role_key = 'practitioner') then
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

create function public.clinic_appointment_command(p_org uuid, p_command text, p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  actor uuid := (select auth.uid());
  manager boolean;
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

  if p_command = 'workspace' then
    from_at := (p_data->>'from')::timestamptz;
    to_at := (p_data->>'to')::timestamptz;
    if from_at is null or to_at is null or to_at <= from_at or to_at - from_at > interval '32 days' then
      raise exception 'Invalid calendar window' using errcode = '22023';
    end if;
    return jsonb_build_object(
      'manager', manager,
      'services', coalesce((
        select jsonb_agg(jsonb_build_object('id', id, 'name', name, 'slotMinutes', slot_minutes, 'active', active) order by name, id)
        from public.clinic_services where org_id = p_org), '[]'::jsonb),
      'rooms', coalesce((
        select jsonb_agg(jsonb_build_object('id', id, 'name', name, 'active', active) order by name, id)
        from public.clinic_rooms where org_id = p_org), '[]'::jsonb),
      'practitioners', coalesce((
        select jsonb_agg(jsonb_build_object('id', u.user_id, 'name', coalesce(nullif(btrim(p.full_name), ''), 'Practitioner')) order by p.full_name, u.user_id)
        from public.user_roles u left join public.profiles p on p.id = u.user_id
        where u.org_id = p_org and u.role_key = 'practitioner'), '[]'::jsonb),
      -- The picker lists the first 500 clients by name; larger clinics need a search box here.
      'clients', coalesce((
        select jsonb_agg(jsonb_build_object('id', c.id, 'name', c.name) order by c.name, c.id)
        from (select id, name from public.clients where org_id = p_org order by name, id limit 500) c), '[]'::jsonb),
      'hours', coalesce((
        select jsonb_agg(jsonb_build_object('id', id, 'practitionerId', practitioner_id, 'roomId', room_id, 'weekday', weekday,
          'startMinute', start_minute, 'endMinute', end_minute) order by weekday, start_minute, id)
        from public.clinic_schedule_hours where org_id = p_org), '[]'::jsonb),
      'appointments', coalesce((
        select jsonb_agg(jsonb_build_object('id', a.id, 'clientId', a.client_id, 'clientName', c.name,
          'practitionerId', a.practitioner_id, 'roomId', a.room_id, 'serviceId', a.service_id, 'serviceName', s.name,
          'startsAt', a.starts_at, 'endsAt', a.ends_at, 'reminderQueued', a.reminder_queued_at is not null) order by a.starts_at, a.id)
        from public.clinic_appointments a
          join public.clients c on c.org_id = a.org_id and c.id = a.client_id
          join public.clinic_services s on s.org_id = a.org_id and s.id = a.service_id
        where a.org_id = p_org and a.status = 'booked' and a.starts_at < to_at and a.ends_at > from_at), '[]'::jsonb)
    );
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
        select 1 from public.user_roles where org_id = p_org and user_id = practitioner and role_key = 'practitioner') then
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
    practitioner := (p_data->>'practitioner_id')::uuid;
    room := nullif(p_data->>'room_id', '')::uuid;
    start_at := (p_data->>'starts_at')::timestamptz;
    end_at := start_at + make_interval(mins => service.slot_minutes);
    perform private.clinic_place_appointment(p_org, null, practitioner, room, start_at, end_at);
    insert into public.clinic_appointments (org_id, client_id, practitioner_id, room_id, service_id, starts_at, ends_at, created_by)
      values (p_org, (p_data->>'client_id')::uuid, practitioner, room, service.id, start_at, end_at, actor)
      returning id into target;
    insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary)
      values (p_org, actor, 'clinic_appointment', target, 'created', 'Booked clinic appointment');
    return jsonb_build_object('id', target);
  elsif p_command in ('reschedule', 'cancel') then
    select * into appointment from public.clinic_appointments
      where org_id = p_org and id = (p_data->>'id')::uuid and status = 'booked' for update;
    if not found then raise exception 'Appointment unavailable' using errcode = 'P0002'; end if;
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

-- Reminder worker. Queues one outbox event for every booking that starts in
-- the next 24 hours and has no reminder yet. The payload carries no client
-- name: the receiver looks the client up by id.
create function public.queue_clinic_appointment_reminders(p_now timestamptz default clock_timestamp())
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  effective_now timestamptz := coalesce(p_now, clock_timestamp());
  queued integer;
begin
  with due as (
    select a.org_id, a.id from public.clinic_appointments a
    where a.status = 'booked' and a.reminder_queued_at is null
      and a.starts_at > effective_now and a.starts_at <= effective_now + interval '24 hours'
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
revoke all on function public.queue_clinic_appointment_reminders(timestamptz) from public, anon, authenticated;
grant execute on function public.queue_clinic_appointment_reminders(timestamptz) to service_role;

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required)
select c.relname, a.attname,
  case
    when c.relname = 'clinic_appointments' and a.attname in ('client_id', 'service_id', 'starts_at', 'ends_at') then 'health'
    when a.attname in ('practitioner_id', 'created_by', 'cancelled_by') then 'personal'
    else 'internal'
  end, 'unverified', true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid = c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public' and c.relkind = 'r'
  and c.relname in ('clinic_services', 'clinic_rooms', 'clinic_schedule_hours', 'clinic_appointments')
on conflict do nothing;

-- Appointments module access. Owners, admins, clinic staff and practitioners
-- hold it, as lib/rbac/modules.ts declares.
insert into public.permissions(key, name_en, name_th) values
  ('appointments:access','Appointments','นัดหมาย');
insert into public.role_permissions(role_key, permission_key) values
  ('owner','appointments:access'),('admin','appointments:access'),('clinic_staff','appointments:access'),('practitioner','appointments:access');
