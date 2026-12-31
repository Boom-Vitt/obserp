-- Fake clinic only. Example Doctor A and Example Doctor B are practitioners, Example Clerk is clinic staff,
-- Example Staff holds no appointments access. Clients are Somsri Example and Somchai Example.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.ca(n int) returns uuid language sql immutable as $$
  select ('c3290000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.ca_as(n int) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims', json_build_object('sub', pg_temp.ca(n), 'role', 'authenticated', 'aal', 'aal1')::text, true);
end $$;
-- A Bangkok clock time on the Monday two weeks from now, plus `d` days.
create function pg_temp.ca_at(d int, clock time) returns timestamptz language sql stable as $$
  select ((date_trunc('week', now() at time zone 'Asia/Bangkok')::date + 14 + d) + clock) at time zone 'Asia/Bangkok';
$$;
create function pg_temp.ca_book(practitioner int, room int, service int, d int, clock time, client int default 21) returns text language sql as $$
  select format('select public.clinic_appointment_command(%L, ''book'', %L)', pg_temp.ca(10), jsonb_build_object(
    'client_id', pg_temp.ca(client), 'practitioner_id', pg_temp.ca(practitioner), 'room_id', case when room is null then '' else pg_temp.ca(room)::text end,
    'service_id', pg_temp.ca(service), 'starts_at', pg_temp.ca_at(d, clock)));
$$;
create function pg_temp.ca_move(appointment uuid, practitioner int, room int, d int, clock time) returns text language sql as $$
  select format('select public.clinic_appointment_command(%L, ''reschedule'', %L)', pg_temp.ca(10), jsonb_build_object(
    'id', appointment, 'practitioner_id', pg_temp.ca(practitioner), 'room_id', case when room is null then '' else pg_temp.ca(room)::text end,
    'starts_at', pg_temp.ca_at(d, clock)));
$$;
create function pg_temp.ca_cmd(command text, data jsonb, org int default 10) returns text language sql as $$
  select format('select public.clinic_appointment_command(%L, %L, %L)', pg_temp.ca(org), command, data);
$$;
create function pg_temp.ca_window(org int default 10) returns jsonb language sql as $$
  select public.clinic_appointment_command(pg_temp.ca(org), 'workspace', jsonb_build_object('from', pg_temp.ca_at(0, '00:00'), 'to', pg_temp.ca_at(7, '00:00')));
$$;
-- The booked appointment of a practitioner at a time, read through the command like the app does.
create function pg_temp.ca_find(practitioner int, d int, clock time) returns uuid language sql as $$
  select (item->>'id')::uuid from jsonb_array_elements(pg_temp.ca_window()->'appointments') item
  where item->>'practitionerId' = pg_temp.ca(practitioner)::text and (item->>'startsAt')::timestamptz = pg_temp.ca_at(d, clock);
$$;

insert into auth.users(id) select pg_temp.ca(n) from generate_series(1, 6) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.ca(10), 'Example Clinic Co., Ltd.', 'example-clinic-ca'),
  (pg_temp.ca(11), 'Example Shop Co., Ltd.', 'example-shop-ca');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.ca(10), pg_temp.ca(1), 'owner'),
  (pg_temp.ca(10), pg_temp.ca(2), 'member'),
  (pg_temp.ca(10), pg_temp.ca(3), 'member'),
  (pg_temp.ca(10), pg_temp.ca(4), 'member'),
  (pg_temp.ca(10), pg_temp.ca(5), 'member'),
  (pg_temp.ca(11), pg_temp.ca(6), 'owner');
insert into public.profiles(id, full_name) values (pg_temp.ca(2), 'Example Doctor A'), (pg_temp.ca(4), 'Example Doctor B')
  on conflict (id) do update set full_name = excluded.full_name;
insert into public.clients(id, org_id, name) values
  (pg_temp.ca(21), pg_temp.ca(10), 'Somsri Example'),
  (pg_temp.ca(22), pg_temp.ca(10), 'Somchai Example'),
  (pg_temp.ca(23), pg_temp.ca(11), 'Other Workspace Example');
insert into public.clinic_services(org_id, id, name, slot_minutes, active) values
  (pg_temp.ca(10), pg_temp.ca(31), 'Example check-up', 30, true),
  (pg_temp.ca(10), pg_temp.ca(32), 'Example treatment', 60, true),
  (pg_temp.ca(10), pg_temp.ca(33), 'Example retired service', 30, false);
insert into public.clinic_rooms(org_id, id, name, active) values
  (pg_temp.ca(10), pg_temp.ca(41), 'Example Room 1', true),
  (pg_temp.ca(10), pg_temp.ca(42), 'Example Room 2', true),
  (pg_temp.ca(10), pg_temp.ca(43), 'Example closed room', false);

select is((select count(*) from pg_catalog.pg_class c
  join pg_catalog.pg_namespace n on n.oid = c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
  left join public.privacy_classification p on p.table_name = c.relname and p.column_name = a.attname
  where n.nspname = 'public' and c.relname in ('clinic_services','clinic_rooms','clinic_schedule_hours','clinic_appointments')
    and p.table_name is null), 0::bigint, 'every appointment column is classified');
select ok(not has_table_privilege('authenticated', 'public.clinic_appointments', 'SELECT'), 'appointments are not directly readable');
select ok(not has_table_privilege('authenticated', 'public.clinic_appointments', 'INSERT'), 'appointments cannot be inserted directly');
select ok(not has_table_privilege('authenticated', 'public.clinic_appointments', 'UPDATE'), 'appointments cannot be edited directly');
select ok(not has_table_privilege('service_role', 'public.clinic_appointments', 'INSERT'), 'the service role cannot insert appointments');
select ok(not has_table_privilege('authenticated', 'public.clinic_schedule_hours', 'INSERT'), 'hours cannot be inserted directly');
select ok(not has_table_privilege('anon', 'public.clinic_services', 'SELECT'), 'anonymous cannot read services');
select ok(not has_function_privilege('anon', 'public.clinic_appointment_command(uuid,text,jsonb)', 'execute'), 'anonymous cannot run commands');
select ok(not has_function_privilege('service_role', 'public.clinic_appointment_command(uuid,text,jsonb)', 'execute'), 'the service role cannot run commands');
select ok(not has_function_privilege('authenticated', 'public.queue_clinic_appointment_reminders(timestamptz)', 'execute'), 'members cannot run the reminder worker');
select ok(not has_function_privilege('authenticated', 'private.clinic_place_appointment(uuid,uuid,uuid,uuid,timestamptz,timestamptz)', 'execute'), 'the slot check is internal');
select is((select array_agg(role_key order by role_key) from public.role_permissions where permission_key = 'appointments:access'),
  -- 29-role matrix (plans/master-erp-crm-ai-rag-implementation-spec.md 1.1): contact_center line 52 and pos_clinic_desk line 57 hold appointments:RCE.
  array['admin','clinic_staff','contact_center','owner','pos_clinic_desk','practitioner'], 'only clinic, front-desk and contact-centre roles, owners and admins hold appointments access');

select pg_temp.ca_as(1);
set local role authenticated;
select lives_ok($$select public.set_member_roles(pg_temp.ca(10), pg_temp.ca(2), array['practitioner'])$$, 'owner assigns Example Doctor A');
select lives_ok($$select public.set_member_roles(pg_temp.ca(10), pg_temp.ca(4), array['practitioner'])$$, 'owner assigns Example Doctor B');
select lives_ok($$select public.set_member_roles(pg_temp.ca(10), pg_temp.ca(3), array['clinic_staff'])$$, 'owner assigns Example Clerk');
select is(jsonb_array_length(pg_temp.ca_window()->'practitioners'), 2, 'the workspace lists both practitioners');
select is(pg_temp.ca_window()->'practitioners'->0->>'name', 'Example Doctor A', 'practitioners carry their names');
select is((pg_temp.ca_window()->>'manager')::boolean, true, 'the owner manages the clinic setup');

-- Double booking.
select pg_temp.ca_as(3);
select is((pg_temp.ca_window()->>'manager')::boolean, false, 'clinic staff do not manage the setup');
select lives_ok(pg_temp.ca_book(2, 41, 31, 0, '09:00'), 'Example Clerk books Doctor A in Room 1 at 09:00');
select throws_ok(pg_temp.ca_book(2, 42, 31, 0, '09:15'), '23P01', 'Time slot already booked', 'the same practitioner cannot overlap, even in another room');
select throws_ok(pg_temp.ca_book(2, null, 31, 0, '09:00', 22), '23P01', 'Time slot already booked', 'the same practitioner cannot take a second client at the same time');
select throws_ok(pg_temp.ca_book(4, 41, 31, 0, '09:00'), '23P01', 'Time slot already booked', 'another practitioner cannot use the same room at the same time');
select throws_ok(pg_temp.ca_book(4, 41, 31, 0, '09:29'), '23P01', 'Time slot already booked', 'one shared minute is an overlap');
select throws_ok(pg_temp.ca_book(2, null, 32, 0, '08:30'), '23P01', 'Time slot already booked', 'a 60 minute service that runs into the next booking is refused');
select lives_ok(pg_temp.ca_book(4, 42, 31, 0, '09:00', 22), 'another practitioner in another room is free at the same time');
select lives_ok(pg_temp.ca_book(2, 41, 31, 0, '09:30'), 'a back-to-back booking in the same room is allowed');
select lives_ok(pg_temp.ca_book(2, null, 32, 0, '08:00'), 'a 60 minute service that ends as the next one starts is allowed');
select lives_ok(pg_temp.ca_book(2, null, 31, 0, '11:00'), 'Doctor A books without a room at 11:00');
select lives_ok(pg_temp.ca_book(4, null, 31, 0, '11:00', 22), 'two bookings without a room do not block each other');
select is(jsonb_array_length(pg_temp.ca_window()->'appointments'), 6, 'the week shows every booking');
select is((select (item->>'endsAt')::timestamptz from jsonb_array_elements(pg_temp.ca_window()->'appointments') item where (item->>'startsAt')::timestamptz = pg_temp.ca_at(0, '08:00')),
  pg_temp.ca_at(0, '09:00'), 'the slot length comes from the service');

-- Bad input.
select throws_ok(format('select public.clinic_appointment_command(%L, ''book'', %L)', pg_temp.ca(10), jsonb_build_object('client_id', pg_temp.ca(21), 'practitioner_id', pg_temp.ca(2), 'room_id', '', 'service_id', pg_temp.ca(31), 'starts_at', now() - interval '1 hour')),
  '22023', 'Choose a future start time on a whole minute', 'a past time is refused');
select throws_ok(format('select public.clinic_appointment_command(%L, ''book'', %L)', pg_temp.ca(10), jsonb_build_object('client_id', pg_temp.ca(21), 'practitioner_id', pg_temp.ca(2), 'room_id', '', 'service_id', pg_temp.ca(31), 'starts_at', pg_temp.ca_at(0, '14:00:30'))),
  '22023', 'Choose a future start time on a whole minute', 'a time with seconds is refused');
select throws_ok(pg_temp.ca_book(2, null, 32, 0, '23:30'), '22023', 'An appointment must end on the day it starts', 'a booking cannot cross midnight');
select throws_ok(pg_temp.ca_book(2, null, 33, 0, '14:00'), 'P0002', 'Service unavailable', 'a retired service cannot be booked');
select throws_ok(pg_temp.ca_book(2, 43, 31, 0, '14:00'), 'P0002', 'Room unavailable', 'a closed room cannot be booked');
select throws_ok(pg_temp.ca_book(3, null, 31, 0, '14:00'), 'P0002', 'Practitioner unavailable', 'only a practitioner can be booked');
select throws_ok(pg_temp.ca_book(2, null, 31, 0, '14:00', 23), 'P0002', 'Client unavailable', 'a client of another workspace cannot be booked');
select throws_ok(pg_temp.ca_cmd('erase', '{}'), '22023', 'Invalid appointment command', 'unknown commands are refused');

-- Setup is for owners and admins.
select throws_ok(pg_temp.ca_cmd('save_service', '{"name":"Example extra","slot_minutes":20}'), '42501', 'Only an owner or admin can change the clinic setup', 'clinic staff cannot add a service');
select pg_temp.ca_as(2);
select throws_ok(pg_temp.ca_cmd('add_hours', jsonb_build_object('practitioner_id', pg_temp.ca(2), 'weekday', 1, 'start_minute', 540, 'end_minute', 720)),
  '42501', 'Only an owner or admin can change the clinic setup', 'a practitioner cannot change hours');
select pg_temp.ca_as(1);
select lives_ok(pg_temp.ca_cmd('save_service', '{"name":"Example extra","slot_minutes":20}'), 'the owner adds a service');
select lives_ok(pg_temp.ca_cmd('save_service', jsonb_build_object('id', pg_temp.ca(31), 'name', 'Example check-up', 'slot_minutes', 30, 'active', true)), 'the owner edits a service');
select throws_ok(pg_temp.ca_cmd('save_service', '{"name":"Example too short","slot_minutes":4}'), '23514', null, 'a slot shorter than five minutes is refused');
select lives_ok(pg_temp.ca_cmd('save_room', '{"name":"Example Room 3"}'), 'the owner adds a room');
select throws_ok(pg_temp.ca_cmd('add_hours', jsonb_build_object('practitioner_id', pg_temp.ca(3), 'weekday', 1, 'start_minute', 540, 'end_minute', 720)),
  'P0002', 'Practitioner unavailable', 'hours need a practitioner');
select throws_ok(pg_temp.ca_cmd('add_hours', jsonb_build_object('practitioner_id', pg_temp.ca(2), 'room_id', pg_temp.ca(41), 'weekday', 1, 'start_minute', 540, 'end_minute', 720)),
  '23514', null, 'hours belong to a practitioner or a room, not both');
select throws_ok(pg_temp.ca_cmd('add_hours', jsonb_build_object('room_id', pg_temp.ca(41), 'weekday', 1, 'start_minute', 720, 'end_minute', 540)),
  '23514', null, 'hours must end after they start');
select lives_ok(pg_temp.ca_cmd('add_hours', jsonb_build_object('practitioner_id', pg_temp.ca(2), 'weekday', 1, 'start_minute', 480, 'end_minute', 720)), 'the owner sets Doctor A to Monday 08:00-12:00');
select lives_ok(pg_temp.ca_cmd('add_hours', jsonb_build_object('room_id', pg_temp.ca(42), 'weekday', 1, 'start_minute', 540, 'end_minute', 660)), 'the owner opens Room 2 on Monday 09:00-11:00');
select is(jsonb_array_length(pg_temp.ca_window()->'hours'), 2, 'the workspace lists the hours');

-- Hours.
select pg_temp.ca_as(3);
select throws_ok(pg_temp.ca_book(2, null, 31, 0, '13:00'), '23514', 'Outside practitioner hours', 'a time after the practitioner''s hours is refused');
select throws_ok(pg_temp.ca_book(2, null, 31, 0, '11:45'), '23514', 'Outside practitioner hours', 'a slot that runs past the end of the hours is refused');
select throws_ok(pg_temp.ca_book(2, null, 31, 1, '09:00'), '23514', 'Outside practitioner hours', 'a weekday without hours is refused');
select lives_ok(pg_temp.ca_book(2, null, 31, 0, '11:30'), 'a slot that ends exactly when the hours end is allowed');
select throws_ok(pg_temp.ca_book(4, 42, 31, 0, '12:00'), '23514', 'Outside room hours', 'a time outside the room''s hours is refused');
select lives_ok(pg_temp.ca_book(4, 42, 31, 0, '10:00'), 'a practitioner without hours books inside the room''s hours');
select lives_ok(pg_temp.ca_book(4, null, 31, 1, '20:00'), 'a practitioner without hours is open at any time');

-- Reschedule.
select throws_ok(pg_temp.ca_move(pg_temp.ca_find(2, 0, '09:00'), 2, 41, 0, '09:20'), '23P01', 'Time slot already booked', 'a move onto the practitioner''s next booking is refused');
select throws_ok(pg_temp.ca_move(pg_temp.ca_find(2, 0, '09:00'), 4, 41, 0, '09:00'), '23P01', 'Time slot already booked', 'a move to a practitioner who is busy is refused');
select throws_ok(pg_temp.ca_move(pg_temp.ca_find(2, 0, '09:00'), 2, 41, 0, '13:00'), '23514', 'Outside practitioner hours', 'a move outside the hours is refused');
select lives_ok(pg_temp.ca_move(pg_temp.ca_find(2, 0, '09:00'), 2, 41, 0, '09:00'), 'saving an appointment in its own slot is not a clash');
select lives_ok(pg_temp.ca_move(pg_temp.ca_find(2, 0, '09:00'), 2, 41, 0, '10:00'), 'a move to a free time works');
select ok(pg_temp.ca_find(2, 0, '09:00') is null and pg_temp.ca_find(2, 0, '10:00') is not null, 'the appointment left its old slot');
select lives_ok(pg_temp.ca_book(2, 41, 31, 0, '09:00', 22), 'the freed slot can be booked again');
select lives_ok(pg_temp.ca_move(pg_temp.ca_find(4, 1, '20:00'), 4, 42, 0, '10:30'), 'a move can change the day and the room');

-- Cancel.
select pg_temp.ca_as(2);
create temp table ca_cancelled on commit drop as select pg_temp.ca_find(2, 0, '11:00') as id;
grant select on ca_cancelled to authenticated;
select lives_ok(pg_temp.ca_cmd('cancel', jsonb_build_object('id', (select id from ca_cancelled))), 'a practitioner cancels a booking');
select throws_ok(pg_temp.ca_cmd('cancel', jsonb_build_object('id', (select id from ca_cancelled))), 'P0002', 'Appointment unavailable', 'a cancelled booking cannot be cancelled again');
select throws_ok(pg_temp.ca_move((select id from ca_cancelled), 2, null, 0, '10:30'), 'P0002', 'Appointment unavailable', 'a cancelled booking cannot be moved');
select ok(pg_temp.ca_find(2, 0, '11:00') is null, 'a cancelled booking leaves the calendar');
select lives_ok(pg_temp.ca_book(2, null, 31, 0, '11:00', 22), 'a cancelled slot can be booked again');

-- Access.
select pg_temp.ca_as(5);
select throws_ok($$select pg_temp.ca_window()$$, '42501', 'Appointments access required', 'staff without the module cannot read the calendar');
select throws_ok(pg_temp.ca_book(2, null, 31, 0, '10:30'), '42501', 'Appointments access required', 'staff without the module cannot book');
select throws_ok(pg_temp.ca_cmd('cancel', jsonb_build_object('id', (select id from ca_cancelled))), '42501', 'Appointments access required', 'staff without the module cannot cancel');
select throws_ok($$insert into public.audit_log(org_id, actor_id, entity, action, summary) values (pg_temp.ca(10), pg_temp.ca(5), 'clinic_appointment', 'created', 'Forged')$$,
  '42501', null, 'appointment audit rows cannot be forged');
select pg_temp.ca_as(6);
select throws_ok($$select pg_temp.ca_window()$$, '42501', 'Appointments access required', 'an owner of another workspace cannot read this calendar');
select throws_ok(pg_temp.ca_book(2, null, 31, 0, '10:30'), '42501', 'Appointments access required', 'an owner of another workspace cannot book here');
select is(jsonb_array_length(pg_temp.ca_window(11)->'appointments'), 0, 'another workspace sees none of these bookings');
select is(jsonb_array_length(pg_temp.ca_window(11)->'clients'), 1, 'another workspace sees only its own clients');
select throws_ok(pg_temp.ca_cmd('workspace', jsonb_build_object('from', now(), 'to', now() + interval '90 days'), 11), '22023', 'Invalid calendar window', 'the calendar window is bounded');

-- Audit and reminders.
reset role;
select is((select count(*) from public.audit_log where org_id = pg_temp.ca(10) and entity = 'clinic_appointment' and action = 'created'), 11::bigint, 'every booking is audited');
select is((select count(*) from public.audit_log where org_id = pg_temp.ca(10) and entity = 'clinic_appointment' and action = 'updated'), 3::bigint, 'every move is audited');
select is((select count(*) from public.audit_log where org_id = pg_temp.ca(10) and entity = 'clinic_appointment' and action = 'cancelled'), 1::bigint, 'every cancellation is audited');
select is((select count(*) from public.clinic_appointments a join public.clinic_appointments b
  on a.org_id = b.org_id and a.id < b.id and a.status = 'booked' and b.status = 'booked' and a.starts_at < b.ends_at and b.starts_at < a.ends_at
  and (a.practitioner_id = b.practitioner_id or a.room_id = b.room_id)), 0::bigint, 'no two live bookings share a practitioner or a room at one time');

set local role service_role;
select is(public.queue_clinic_appointment_reminders(pg_temp.ca_at(0, '00:00') - interval '2 days'), '{"queued": 0}'::jsonb, 'nothing is queued more than 24 hours ahead');
select is(public.queue_clinic_appointment_reminders(pg_temp.ca_at(-1, '09:30')), '{"queued": 4}'::jsonb, 'bookings in the next 24 hours get a reminder');
select is(public.queue_clinic_appointment_reminders(pg_temp.ca_at(-1, '09:30')), '{"queued": 0}'::jsonb, 'a reminder is queued once');
select is(public.queue_clinic_appointment_reminders(pg_temp.ca_at(0, '10:15')), '{"queued": 4}'::jsonb, 'later bookings join as their day comes, and started or cancelled ones never do');
reset role;
select is((select count(*) from public.outbound_events where org_id = pg_temp.ca(10) and event_type = 'appointment.reminder'), 8::bigint, 'each reminder is one outbox event');
select ok((select bool_and(payload ? 'appointmentId' and payload ? 'clientId' and payload->>'messageEn' like 'Appointment reminder: Example %' and payload->>'messageTh' like 'แจ้งเตือนนัดหมาย: Example %')
  from public.outbound_events where org_id = pg_temp.ca(10) and event_type = 'appointment.reminder'), 'the reminder carries ids and a Thai and an English message');
select ok(not exists(select 1 from public.outbound_events where org_id = pg_temp.ca(10) and event_type = 'appointment.reminder' and payload::text ~ 'Somsri|Somchai'), 'the reminder carries no client name');
select is((select payload->>'messageEn' from public.outbound_events where org_id = pg_temp.ca(10) and event_type = 'appointment.reminder' and (payload->>'startsAt')::timestamptz = pg_temp.ca_at(0, '08:00')),
  'Appointment reminder: Example treatment on ' || to_char(pg_temp.ca_at(0, '08:00') at time zone 'Asia/Bangkok', 'YYYY-MM-DD') || ' at 08:00 (Bangkok time).', 'the message shows Bangkok time');

-- A moved booking is reminded again, and its waiting reminder is withdrawn.
create temp table ca_moved on commit drop as
  select id from public.clinic_appointments where org_id = pg_temp.ca(10) and practitioner_id = pg_temp.ca(2) and status = 'booked' and starts_at = pg_temp.ca_at(0, '09:30');
grant select on ca_moved to authenticated;
select is((select count(*) from public.outbound_events where event_type = 'appointment.reminder' and payload->>'appointmentId' = (select id::text from ca_moved)), 1::bigint, 'the booking has a waiting reminder');
select pg_temp.ca_as(3);
set local role authenticated;
select lives_ok(pg_temp.ca_move(pg_temp.ca_find(2, 0, '09:30'), 2, null, 0, '10:30'), 'a reminded booking is moved');
select is((select (item->>'reminderQueued')::boolean from jsonb_array_elements(pg_temp.ca_window()->'appointments') item where (item->>'startsAt')::timestamptz = pg_temp.ca_at(0, '10:30') and item->>'practitionerId' = pg_temp.ca(2)::text),
  false, 'the move clears its reminder');
reset role;
select is((select count(*) from public.outbound_events where event_type = 'appointment.reminder' and payload->>'appointmentId' = (select id::text from ca_moved)), 0::bigint, 'the move withdraws the waiting reminder for the old time');
set local role service_role;
select is(public.queue_clinic_appointment_reminders(pg_temp.ca_at(0, '10:15')), '{"queued": 1}'::jsonb, 'the moved booking gets a new reminder');
reset role;
select is((select payload->>'startsAt' from public.outbound_events where event_type = 'appointment.reminder' and payload->>'appointmentId' = (select id::text from ca_moved)),
  to_jsonb(pg_temp.ca_at(0, '10:30'))#>>'{}', 'the new reminder carries the new time');
update public.outbound_events set status = 'delivered' where event_type = 'appointment.reminder' and payload->>'appointmentId' = (select id::text from ca_moved);
select pg_temp.ca_as(3);
set local role authenticated;
select lives_ok(pg_temp.ca_cmd('cancel', jsonb_build_object('id', (select id from ca_moved))), 'a reminded booking is cancelled');
reset role;
select is((select count(*) from public.outbound_events where event_type = 'appointment.reminder' and payload->>'appointmentId' = (select id::text from ca_moved)), 1::bigint, 'a reminder that was already delivered stays on record');

-- A second synthetic clinic exercises the continuation without relying on earlier booking state.
reset role;
insert into public.organizations(id,name,slug) values(pg_temp.ca(60),'Synthetic follow-up clinic','synthetic-followup-clinic');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ca(60),pg_temp.ca(1),'owner'),(pg_temp.ca(60),pg_temp.ca(2),'member'),
  (pg_temp.ca(60),pg_temp.ca(3),'member'),(pg_temp.ca(60),pg_temp.ca(4),'member'),(pg_temp.ca(60),pg_temp.ca(5),'member');
insert into public.clients(org_id,id,name) values(pg_temp.ca(60),pg_temp.ca(63),'Synthetic recipient');
insert into public.contacts(org_id,id,client_id,name,email) values
  (pg_temp.ca(60),pg_temp.ca(65),pg_temp.ca(63),'Synthetic reminder contact',concat('synthetic',chr(64),'example.invalid')),
  (pg_temp.ca(11),pg_temp.ca(66),pg_temp.ca(23),'Foreign reminder contact',concat('foreign',chr(64),'example.invalid'));
insert into public.clinic_services(org_id,id,name,slot_minutes) values(pg_temp.ca(60),pg_temp.ca(61),'Synthetic service',30);
insert into public.clinic_rooms(org_id,id,name) values(pg_temp.ca(60),pg_temp.ca(62),'Synthetic room');
create function pg_temp.cx(command text,data jsonb default '{}') returns jsonb language sql as $$
  select public.clinic_appointment_command(pg_temp.ca(60),command,data);
$$;
create function pg_temp.cx_sql(command text,data jsonb default '{}') returns text language sql as $$
  select format('select pg_temp.cx(%L,%L)',command,data);
$$;
create function pg_temp.cx_book(d int,clock time,extra jsonb default '{}') returns jsonb language sql as $$
  select jsonb_build_object('client_id',pg_temp.ca(63),'service_id',pg_temp.ca(61),'practitioner_id',pg_temp.ca(2),
    'room_id',pg_temp.ca(62),'starts_at',pg_temp.ca_at(d,clock)) || extra;
$$;
select pg_temp.ca_as(1);
set local role authenticated;
select public.set_member_roles(pg_temp.ca(60),pg_temp.ca(2),array['practitioner']);
select public.set_member_roles(pg_temp.ca(60),pg_temp.ca(4),array['practitioner']);
select public.set_member_roles(pg_temp.ca(60),pg_temp.ca(3),array['clinic_staff']);
select lives_ok(pg_temp.cx_sql('save_settings','{"reminder_minutes":60}'),'owner configures reminder lead time');
select throws_ok(pg_temp.cx_sql('save_settings','{"reminder_minutes":4}'),'23514',null,'database bounds reminder lead time');
select is(jsonb_array_length(pg_temp.cx('book',pg_temp.cx_book(0,'09:00','{"repeat_count":3}'))->'ids'),3,'weekly series has three occurrences');
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(1,'09:00','{"repeat_count":13}')),'22023',null,'database bounds repeat count');
select lives_ok(pg_temp.cx_sql('book',pg_temp.cx_book(7,'10:00')),'a later conflicting occurrence exists');
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(0,'10:00','{"repeat_count":3}')),'23P01',null,'late series overlap refuses whole series');
reset role;
select is((select count(*) from public.clinic_appointments where org_id=pg_temp.ca(60)),4::bigint,'failed recurring series leaves no partial bookings');
select is((select count(distinct series_id) from public.clinic_appointments where org_id=pg_temp.ca(60) and series_id is not null),1::bigint,'recurring appointments share one series id');
select is((select count(*) from public.notifications where org_id=pg_temp.ca(60) and event='appointment_booked' and recipient_id=pg_temp.ca(2)),4::bigint,'practitioner gets in-app booking notices');
select ok(not exists(select 1 from public.notifications where org_id=pg_temp.ca(60) and message like '%Synthetic recipient%'),'notifications contain no client name');
insert into public.notification_preferences(org_id,user_id,event,push) values(pg_temp.ca(60),pg_temp.ca(2),'appointment_rescheduled',true);
insert into private.mobile_push_devices(org_id,user_id,device_token,language) values(pg_temp.ca(60),pg_temp.ca(2),repeat('bc',32),'th');
select ok(private.mobile_push_allowed(pg_temp.ca(60),pg_temp.ca(2),'appointment_rescheduled'),'practitioner push uses clinic permission');
select ok(not private.mobile_push_allowed(pg_temp.ca(60),pg_temp.ca(5),'appointment_rescheduled'),'member without clinic permission cannot receive clinic push');
select pg_temp.ca_as(1);
set local role authenticated;
select lives_ok(pg_temp.cx_sql('reschedule',jsonb_build_object('id',(select item->>'id' from jsonb_array_elements(pg_temp.cx('workspace',jsonb_build_object('from',pg_temp.ca_at(0,'00:00'),'to',pg_temp.ca_at(1,'00:00')))->'appointments') item limit 1),
  'practitioner_id',pg_temp.ca(2),'room_id',pg_temp.ca(62),'starts_at',pg_temp.ca_at(0,'09:30'))),'reschedule creates a practitioner update');
reset role;
select is((select count(*) from private.mobile_push_deliveries where event='appointment_rescheduled'),1::bigint,'opted-in practitioner gets a queued push');
set local role authenticated;
select lives_ok(pg_temp.cx_sql('add_day_off',jsonb_build_object('day',(pg_temp.ca_at(3,'00:00') at time zone 'Asia/Bangkok')::date,'room_id',pg_temp.ca(62))),'room day off added');
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(3,'09:00')),'23514',null,'room closure blocks booking');
select lives_ok(pg_temp.cx_sql('book',pg_temp.cx_book(3,'09:00',jsonb_build_object('room_id',null))),'room closure does not close other resources');
select lives_ok(pg_temp.cx_sql('add_day_off',jsonb_build_object('day',(pg_temp.ca_at(4,'00:00') at time zone 'Asia/Bangkok')::date,'practitioner_id',pg_temp.ca(2))),'practitioner day off added');
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(4,'09:00')),'23514',null,'practitioner closure blocks booking');
select lives_ok(pg_temp.cx_sql('add_day_off',jsonb_build_object('day',(pg_temp.ca_at(5,'00:00') at time zone 'Asia/Bangkok')::date)),'clinic holiday added');
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(5,'09:00',jsonb_build_object('practitioner_id',pg_temp.ca(4)))),'23514',null,'clinic holiday blocks all practitioners');
select throws_ok(pg_temp.cx_sql('add_day_off',jsonb_build_object('day',(pg_temp.ca_at(0,'00:00') at time zone 'Asia/Bangkok')::date)),'23P01',null,'closing an already booked day is refused');
select lives_ok(pg_temp.cx_sql('join_waitlist',jsonb_build_object('client_id',pg_temp.ca(63),'service_id',pg_temp.ca(61),'practitioner_id',pg_temp.ca(2))),'client joins waiting list');
select lives_ok(pg_temp.cx_sql('join_waitlist',jsonb_build_object('client_id',pg_temp.ca(63),'service_id',pg_temp.ca(61))),'repeated join is idempotent');
reset role;
select is((select count(*) from public.clinic_waitlist where org_id=pg_temp.ca(60) and status='waiting'),1::bigint,'no duplicate waiting entry');
select id as waiting_id from public.clinic_waitlist where org_id=pg_temp.ca(60) and status='waiting' \gset
set local role authenticated;
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(6,'09:00',jsonb_build_object('waitlist_id',:'waiting_id','practitioner_id',pg_temp.ca(4)))),'22023',null,'waiting-list practitioner preference enforced');
select lives_ok(pg_temp.cx_sql('book',pg_temp.cx_book(6,'09:00',jsonb_build_object('waitlist_id',:'waiting_id'))),'waiting client books through normal overlap check');
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(6,'10:00',jsonb_build_object('waitlist_id',:'waiting_id'))),'22023',null,'waiting entry cannot be booked twice');
reset role;
select ok((select status='booked' and appointment_id is not null from public.clinic_waitlist where id=:'waiting_id'),'waiting entry links its booking');
insert into public.clients(org_id,id,name) select pg_temp.ca(60),pg_temp.ca(1000+n),'Synthetic bulk '||lpad(n::text,4,'0') from generate_series(1,501)n;
insert into public.clients(org_id,id,name) values(pg_temp.ca(60),pg_temp.ca(2000),'Z Synthetic searchable');
set local role authenticated;
select is(jsonb_array_length(pg_temp.cx('search_clients','{"query":"searchable"}')),1,'server search reaches past first 500 clients');
select is(pg_temp.cx('search_clients','{"query":"searchable"}')->0->>'id',pg_temp.ca(2000)::text,'search returns the matched client');
select is(jsonb_array_length(pg_temp.cx('search_clients','{"query":""}')),50,'search result is bounded');
select is(jsonb_array_length(pg_temp.cx('search_clients','{"query":"Foreign"}')),0,'search excludes foreign clients');
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(1,'09:00',jsonb_build_object('reminder_contact_id',pg_temp.ca(66)))),'P0002',null,'foreign reminder recipient refused');
select pg_temp.ca_as(3);
select throws_ok(pg_temp.cx_sql('save_settings','{"reminder_minutes":30}'),'42501',null,'clinic staff cannot change lead time');
select throws_ok(pg_temp.cx_sql('add_day_off',jsonb_build_object('day',current_date)),'42501',null,'clinic staff cannot set closures');
select throws_ok(pg_temp.cx_sql('claim_reminders'),'42501',null,'clinic staff cannot claim delivery recipients');
select pg_temp.ca_as(5);
select throws_ok(pg_temp.cx_sql('search_clients','{"query":"Synthetic"}'),'42501',null,'ordinary member cannot search clinic clients');
select throws_ok(pg_temp.cx_sql('join_waitlist',jsonb_build_object('client_id',pg_temp.ca(63),'service_id',pg_temp.ca(61))),'42501',null,'ordinary member cannot join waiting list');
reset role;
select ok(not has_table_privilege('authenticated','public.clinic_waitlist','SELECT'),'waiting list is RPC-only');
select ok(not has_table_privilege('authenticated','public.clinic_days_off','INSERT'),'closures cannot bypass database command');
select ok(not has_function_privilege('authenticated','public.claim_clinic_reminders()','EXECUTE'),'global recipient claim is service-role only');
select ok(not has_function_privilege('anon','public.finish_clinic_reminder(uuid,uuid,boolean)','EXECUTE'),'anonymous caller cannot acknowledge deliveries');
-- Synthetic due bookings bypass future-slot UI validation to exercise the worker clock.
insert into public.clinic_appointments(org_id,id,client_id,practitioner_id,service_id,starts_at,ends_at,reminder_contact_id,reminder_language) values
 (pg_temp.ca(60),pg_temp.ca(71),pg_temp.ca(63),pg_temp.ca(2),pg_temp.ca(61),now()+interval '30 minutes',now()+interval '1 hour',pg_temp.ca(65),'en'),
 (pg_temp.ca(60),pg_temp.ca(72),pg_temp.ca(63),pg_temp.ca(2),pg_temp.ca(61),now()+interval '2 hours',now()+interval '3 hours',pg_temp.ca(65),'th'),
 (pg_temp.ca(60),pg_temp.ca(73),pg_temp.ca(63),pg_temp.ca(2),pg_temp.ca(61),now()-interval '2 hours',now()-interval '1 hour',pg_temp.ca(65),'en');
select pg_temp.ca_as(1);
set local role authenticated;
select throws_ok(pg_temp.cx_sql('complete',jsonb_build_object('id',pg_temp.ca(71))),'22023',null,'future appointment cannot be completed');
select lives_ok(pg_temp.cx_sql('complete',jsonb_build_object('id',pg_temp.ca(73))),'past appointment can be completed');
select throws_ok(pg_temp.cx_sql('no_show',jsonb_build_object('id',pg_temp.ca(73))),'P0002',null,'completed appointment cannot change attendance again');
select is(jsonb_array_length(pg_temp.cx('claim_reminders')),1,'only opted-in appointment inside clinic lead time is claimed');
select is(jsonb_array_length(pg_temp.cx('claim_reminders')),0,'claimed reminders are not automatically resent');
select throws_ok(pg_temp.cx_sql('cancel',jsonb_build_object('id',pg_temp.ca(71))),'55P03',null,'cancellation waits for in-flight email delivery');
select throws_ok(pg_temp.cx_sql('reschedule',jsonb_build_object('id',pg_temp.ca(71),'starts_at',pg_temp.ca_at(1,'10:00'),'practitioner_id',pg_temp.ca(2))),'55P03',null,'reschedule waits for in-flight email delivery');
reset role;
select id as delivery_id,lease_token as delivery_lease from private.clinic_reminder_deliveries where appointment_id=pg_temp.ca(71) \gset
set local role service_role;
select is(public.finish_clinic_reminder(:'delivery_id',gen_random_uuid(),true),false,'wrong delivery lease is refused');
select is(public.finish_clinic_reminder(:'delivery_id',:'delivery_lease',true),true,'matching delivery lease records success');
select is(public.finish_clinic_reminder(:'delivery_id',:'delivery_lease',true),false,'delivery acknowledgement is single use');
reset role;
select is((select status from private.clinic_reminder_deliveries where id=:'delivery_id'),'sent','delivery status is durable');
select pg_temp.ca_as(1);
set local role authenticated;
select lives_ok(pg_temp.cx_sql('cancel',jsonb_build_object('id',pg_temp.ca(71))),'cancellation succeeds after delivery acknowledgement');
select lives_ok(pg_temp.cx_sql('save_settings','{"reminder_minutes":180}'),'lead time can be extended');
select is(jsonb_array_length(pg_temp.cx('claim_reminders')),1,'extended lead time reaches later booking');
reset role;
update private.clinic_reminder_deliveries set lease_until=now()-interval '1 second' where appointment_id=pg_temp.ca(72);
select pg_temp.ca_as(1);
set local role authenticated;
select is(jsonb_array_length(pg_temp.cx('claim_reminders')),0,'uncertain delivery is not automatically resent');
select lives_ok(pg_temp.cx_sql('reschedule',jsonb_build_object('id',pg_temp.ca(72),'starts_at',pg_temp.ca_at(1,'10:00'),'practitioner_id',pg_temp.ca(2))),'expired delivery no longer blocks a booking change');
reset role;
insert into public.clinic_appointments(org_id,id,client_id,practitioner_id,service_id,starts_at,ends_at) values
 (pg_temp.ca(60),pg_temp.ca(74),pg_temp.ca(63),pg_temp.ca(2),pg_temp.ca(61),now()-interval '3 hours',now()-interval '2 hours');
select pg_temp.ca_as(1);
set local role authenticated;
select lives_ok(pg_temp.cx_sql('no_show',jsonb_build_object('id',pg_temp.ca(74))),'past appointment can be marked no-show');
select is((select count(*) from jsonb_array_elements(pg_temp.cx('workspace',jsonb_build_object('from',now()-interval '1 day','to',now()+interval '1 day'))->'appointments') item where item->>'status' in ('completed','no_show')),2::bigint,'attendance history remains on calendar');
reset role;
select is((select count(*) from public.notifications where org_id=pg_temp.ca(60) and event='appointment_cancelled' and recipient_id=pg_temp.ca(2)),1::bigint,'practitioner receives cancellation notice');

update public.memberships set deactivated_at=now() where org_id=pg_temp.ca(60) and user_id=pg_temp.ca(4);
select ok(not private.mobile_push_allowed(pg_temp.ca(60),pg_temp.ca(4),'appointment_booked'),'deactivated practitioner cannot receive clinic notifications');
select pg_temp.ca_as(1);
set local role authenticated;
select throws_ok(pg_temp.cx_sql('book',pg_temp.cx_book(6,'12:00',jsonb_build_object('practitioner_id',pg_temp.ca(4)))),'P0002',null,'deactivated practitioner cannot be booked');
reset role;
select lives_ok(format('delete from public.organizations where id=%L',pg_temp.ca(60)),'synthetic clinic with booked waiting entries can be removed through normal cascade');
select is((select count(*) from public.clinic_waitlist where org_id=pg_temp.ca(60)),0::bigint,'clinic removal also removes waiting entries');

select * from finish();
rollback;
