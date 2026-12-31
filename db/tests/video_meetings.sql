-- Run only against an isolated test database; all fixtures roll back.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.meeting_id(n integer) returns uuid language sql immutable as $$
  select ('bb363000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;

insert into auth.users (id, email, email_confirmed_at) values
  (pg_temp.meeting_id(1), 'synthetic-host@example.invalid', now()),
  (pg_temp.meeting_id(2), 'synthetic-invited@example.invalid', now()),
  (pg_temp.meeting_id(3), 'synthetic-uninvited@example.invalid', now()),
  (pg_temp.meeting_id(4), 'synthetic-foreign@example.invalid', now());

insert into public.organizations (id, name, slug) values
  (pg_temp.meeting_id(10), 'Synthetic Video Org', 'synthetic-video-org'),
  (pg_temp.meeting_id(11), 'Synthetic Foreign Org', 'synthetic-foreign-org');

insert into public.memberships (org_id, user_id, role) values
  (pg_temp.meeting_id(10), pg_temp.meeting_id(1), 'owner'),
  (pg_temp.meeting_id(10), pg_temp.meeting_id(2), 'member'),
  (pg_temp.meeting_id(10), pg_temp.meeting_id(3), 'member'),
  (pg_temp.meeting_id(11), pg_temp.meeting_id(4), 'owner')
  on conflict (org_id, user_id) do update set role = excluded.role;

select ok(c.relrowsecurity and c.relforcerowsecurity, c.relname || ' enforces forced RLS')
from pg_class c
join pg_namespace n on n.oid = c.relnamespace
where n.nspname = 'public' and c.relkind = 'r' and c.relname like 'video_meeting%';

select ok(not has_table_privilege('anon', c.oid, 'SELECT,INSERT,UPDATE,DELETE'), 'anon has no privileges on ' || c.relname)
from pg_class c
join pg_namespace n on n.oid = c.relnamespace
where n.nspname = 'public' and c.relkind = 'r' and c.relname like 'video_meeting%';

select ok(not has_table_privilege('authenticated', 'public.video_meeting_turn_secrets', 'SELECT,INSERT,UPDATE,DELETE'),
  'authenticated has no direct table privilege on video_meeting_turn_secrets');

set local role authenticated;

-- Host schedules a meeting, configures TURN/STUN, and invites user 2 (leaving user 3 uninvited).
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.meeting_id(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);

select lives_ok($$
  select public.save_video_meeting_network_settings(
    pg_temp.meeting_id(10),
    array['stun:stun.internal.example:3478'],
    array['turn:turn.internal.example:3478?transport=udp'],
    'turn-user',
    'fake-turn-secret-363',
    false,
    'https://sfu.internal.example/whip',
    6
  )
$$, 'owner saves private network TURN/STUN/SFU settings');

select is(
  (public.get_video_meeting_ice_config(pg_temp.meeting_id(10), null) ->> 'turn_credential'),
  'fake-turn-secret-363',
  'workspace staff can load the TURN credential for a connectivity check'
);

insert into public.video_meetings (
  id, org_id, title, agenda, scheduled_start, scheduled_end, scheduled_date, organizer_id
) values (
  pg_temp.meeting_id(20),
  pg_temp.meeting_id(10),
  'Quarterly Engineering Sync',
  'Review architecture and milestones',
  '2026-11-15T03:00:00Z',
  '2026-11-15T04:00:00Z',
  '2026-11-15',
  pg_temp.meeting_id(1)
);

insert into public.video_meeting_participants (org_id, meeting_id, user_id, role, invited, admission_status) values
  (pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(1), 'host', true, 'admitted'),
  (pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(2), 'attendee', true, 'admitted');

-- Uninvited signed-in member (user 3) cannot join presence, read/send signals, chat, or read meeting ICE secrets.
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.meeting_id(3), 'role', 'authenticated', 'aal', 'aal1')::text, true);

select throws_ok($$
  select public.save_video_meeting_network_settings(
    pg_temp.meeting_id(10), array[]::text[], array[]::text[], '', null, false, '', 6
  )
$$, '42501', 'Not permitted', 'non-staff member cannot modify TURN/STUN settings');

select throws_ok($$
  select public.get_video_meeting_ice_config(pg_temp.meeting_id(10), pg_temp.meeting_id(20))
$$, '42501', 'Meeting admission required', 'uninvited member cannot obtain meeting ICE credentials');

select is(
  (public.get_video_meeting_ice_config(pg_temp.meeting_id(10), null) ->> 'turn_credential'),
  '',
  'omitting the meeting id does not reveal the TURN credential to a non-staff member'
);

select is(
  (public.get_video_meeting_ice_config(pg_temp.meeting_id(10), null) ->> 'has_turn_credential'),
  'true',
  'non-staff members can see that a TURN credential exists without receiving it'
);

select throws_ok($$
  select public.update_video_meeting_presence(pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(90), true, true, true, false, null)
$$, '42501', 'Not permitted', 'uninvited member cannot join active presence');

select throws_ok($$
  insert into public.video_meeting_messages (org_id, meeting_id, sender_id, body)
  values (pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(3), 'hello from outside')
$$, '42501', null, 'uninvited member cannot send meeting chat');

select is(
  public.request_video_meeting_admission(pg_temp.meeting_id(10), pg_temp.meeting_id(20)),
  'waiting',
  'uninvited signed-in member enters the waiting room'
);

select throws_ok($$
  insert into public.video_meeting_signals (org_id, meeting_id, sender_id, sender_session_id, kind, payload)
  values (pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(3), pg_temp.meeting_id(90), 'offer', '{"sdp":"v=0"}')
$$, '42501', null, 'waiting-room member still cannot send WebRTC signals before admission');

-- Foreign tenant cannot see or request admission to the meeting.
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.meeting_id(4), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select is((select count(*)::integer from public.video_meetings), 0, 'foreign tenant cannot read meetings');
select throws_matching($$
  select public.request_video_meeting_admission(pg_temp.meeting_id(10), pg_temp.meeting_id(20))
$$, '^(Not permitted|Module action permission required)$', 'foreign tenant cannot enter waiting room');

select throws_ok($$
  select public.get_video_meeting_ice_config(pg_temp.meeting_id(10), null)
$$, '42501', 'Not permitted', 'foreign tenant cannot read workspace TURN configuration');

-- Host admits user 3 from the waiting room.
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.meeting_id(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select lives_ok($$
  select public.decide_video_meeting_admission(pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(3), 'admitted')
$$, 'host admits waiting participant');

-- Admitted user 3 can now fetch ICE config, join presence, signal, and chat.
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.meeting_id(3), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select is(
  (public.get_video_meeting_ice_config(pg_temp.meeting_id(10), pg_temp.meeting_id(20)) ->> 'turn_credential'),
  'fake-turn-secret-363',
  'admitted participant receives configured TURN credential for the call'
);
select lives_ok($$
  select public.update_video_meeting_presence(pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(93), true, true, true, false, 'granted')
$$, 'admitted participant updates presence and grants recording consent');
select lives_ok($$
  insert into public.video_meeting_messages (org_id, meeting_id, sender_id, body)
  values (pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(3), 'Joined from waiting room')
$$, 'admitted participant posts chat message');

-- If an admitted participant declines recording consent, recording metadata insert is rejected.
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.meeting_id(2), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select lives_ok($$
  select public.update_video_meeting_presence(pg_temp.meeting_id(10), pg_temp.meeting_id(20), pg_temp.meeting_id(92), true, true, true, false, 'declined')
$$, 'invited participant declines recording consent');

select set_config('request.jwt.claims', json_build_object('sub', pg_temp.meeting_id(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select throws_ok($$
  insert into public.video_meeting_recordings (
    id, org_id, meeting_id, recorded_by, path, filename, content_type, size_bytes, duration_seconds, sha256, consent_confirmed
  ) values (
    pg_temp.meeting_id(50),
    pg_temp.meeting_id(10),
    pg_temp.meeting_id(20),
    pg_temp.meeting_id(1),
    pg_temp.meeting_id(10)::text || '/meetings/' || pg_temp.meeting_id(20)::text || '/' || pg_temp.meeting_id(50)::text,
    'sync-recording.webm',
    'video/webm',
    4096,
    30,
    repeat('a', 64),
    true
  )
$$, '42501', null, 'recording metadata insert is blocked when a participant declined consent');

reset role;
select * from finish();
rollback;
