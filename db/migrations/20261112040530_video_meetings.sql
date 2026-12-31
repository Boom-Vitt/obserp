-- Self-hosted WebRTC video meetings: scheduling, waiting-room admission,
-- backend signalling, in-call chat, private-network TURN/STUN/SFU settings,
-- and consent-gated local recordings stored in the workspace file drive.

create table public.video_meeting_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  stun_urls text[] not null default array[]::text[] check (cardinality(stun_urls) <= 10),
  turn_urls text[] not null default array[]::text[] check (cardinality(turn_urls) <= 10),
  turn_username text not null default '' check (length(turn_username) <= 255),
  sfu_url text not null default '' check (length(sfu_url) <= 512),
  mesh_max_peers integer not null default 6 check (mesh_max_peers between 2 and 16),
  updated_at timestamptz not null default now()
);

create table public.video_meeting_turn_secrets (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  turn_credential text not null check (length(turn_credential) between 1 and 1024),
  updated_at timestamptz not null default now()
);

create table public.video_meetings (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  title text not null check (length(btrim(title)) between 1 and 200),
  agenda text not null default '' check (length(agenda) <= 10000),
  scheduled_start timestamptz not null,
  scheduled_end timestamptz not null,
  scheduled_date date not null,
  status text not null default 'scheduled' check (status in ('scheduled', 'live', 'ended', 'cancelled')),
  organizer_id uuid not null,
  activity_id uuid,
  client_id uuid,
  project_id uuid,
  allow_recording boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  check (scheduled_end > scheduled_start),
  foreign key (org_id, organizer_id) references public.memberships(org_id, user_id),
  foreign key (org_id, activity_id) references public.activities(org_id, id) on delete set null (activity_id),
  foreign key (org_id, client_id) references public.clients(org_id, id) on delete set null (client_id),
  foreign key (org_id, project_id) references public.projects(org_id, id) on delete set null (project_id)
);

create index video_meetings_org_date_idx
  on public.video_meetings(org_id, scheduled_date, scheduled_start);

create table public.video_meeting_participants (
  org_id uuid not null,
  meeting_id uuid not null,
  user_id uuid not null,
  role text not null default 'attendee' check (role in ('host', 'attendee')),
  invited boolean not null default true,
  admission_status text not null default 'admitted' check (admission_status in ('admitted', 'waiting', 'denied')),
  recording_consent text not null default 'pending' check (recording_consent in ('pending', 'granted', 'declined')),
  peer_session_id uuid,
  joined_at timestamptz,
  last_seen_at timestamptz,
  audio_enabled boolean not null default true,
  video_enabled boolean not null default true,
  screen_sharing boolean not null default false,
  created_at timestamptz not null default now(),
  primary key (meeting_id, user_id),
  unique (org_id, meeting_id, user_id),
  foreign key (org_id, meeting_id) references public.video_meetings(org_id, id) on delete cascade,
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create index video_meeting_participants_org_meeting_idx
  on public.video_meeting_participants(org_id, meeting_id);

create table public.video_meeting_signals (
  id bigserial primary key,
  org_id uuid not null,
  meeting_id uuid not null,
  sender_id uuid not null,
  sender_session_id uuid not null,
  recipient_id uuid,
  recipient_session_id uuid,
  kind text not null check (kind in ('offer', 'answer', 'ice-candidate', 'bye', 'renegotiate', 'recording-state')),
  payload jsonb not null check (octet_length(payload::text) <= 65536),
  created_at timestamptz not null default now(),
  foreign key (org_id, meeting_id) references public.video_meetings(org_id, id) on delete cascade,
  foreign key (org_id, sender_id) references public.memberships(org_id, user_id) on delete cascade,
  foreign key (org_id, recipient_id) references public.memberships(org_id, user_id) on delete cascade
);

create index video_meeting_signals_poll_idx
  on public.video_meeting_signals(org_id, meeting_id, id);

create table public.video_meeting_messages (
  id bigserial primary key,
  org_id uuid not null,
  meeting_id uuid not null,
  sender_id uuid not null,
  body text not null check (length(btrim(body)) between 1 and 4000),
  created_at timestamptz not null default now(),
  foreign key (org_id, meeting_id) references public.video_meetings(org_id, id) on delete cascade,
  foreign key (org_id, sender_id) references public.memberships(org_id, user_id) on delete cascade
);

create index video_meeting_messages_meeting_idx
  on public.video_meeting_messages(org_id, meeting_id, id);

create table public.video_meeting_recordings (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  meeting_id uuid not null,
  recorded_by uuid not null,
  path text not null unique,
  filename text not null check (length(filename) between 1 and 255),
  content_type text not null check (content_type in ('video/webm', 'audio/webm', 'video/mp4')),
  size_bytes bigint not null check (size_bytes between 1 and 52428800),
  duration_seconds integer not null check (duration_seconds between 0 and 28800),
  sha256 text not null check (sha256 ~ '^[a-f0-9]{64}$'),
  consent_confirmed boolean not null check (consent_confirmed = true),
  created_at timestamptz not null default now(),
  unique (org_id, id),
  check (path = org_id::text || '/meetings/' || meeting_id::text || '/' || id::text),
  foreign key (org_id, meeting_id) references public.video_meetings(org_id, id) on delete cascade,
  foreign key (org_id, recorded_by) references public.memberships(org_id, user_id)
);

create index video_meeting_recordings_meeting_idx
  on public.video_meeting_recordings(org_id, meeting_id, created_at desc);

create trigger guard_tenant_identity
  before update on public.video_meetings
  for each row execute function private.guard_tenant_identity();

create trigger guard_tenant_identity
  before update on public.video_meeting_recordings
  for each row execute function private.guard_tenant_identity();

create or replace function private.guard_meeting_org_immutable()
returns trigger
language plpgsql
set search_path = ''
as $$
begin
  if new.org_id <> old.org_id then
    raise exception 'Tenant identity is immutable';
  end if;
  return new;
end;
$$;

create trigger guard_meeting_org_immutable
  before update on public.video_meeting_settings
  for each row execute function private.guard_meeting_org_immutable();

create trigger guard_meeting_org_immutable
  before update on public.video_meeting_participants
  for each row execute function private.guard_meeting_org_immutable();

create or replace function private.is_meeting_host(p_org uuid, p_meeting uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select private.is_org_member(p_org) and (
    private.is_org_staff(p_org)
    or exists (
      select 1 from public.video_meetings m
      where m.org_id = p_org
        and m.id = p_meeting
        and m.organizer_id = (select auth.uid())
    )
    or exists (
      select 1 from public.video_meeting_participants p
      where p.org_id = p_org
        and p.meeting_id = p_meeting
        and p.user_id = (select auth.uid())
        and p.role = 'host'
        and p.admission_status = 'admitted'
    )
  );
$$;
revoke all on function private.is_meeting_host(uuid, uuid) from public, anon, service_role;
grant execute on function private.is_meeting_host(uuid, uuid) to authenticated;

create or replace function private.is_meeting_admitted(p_org uuid, p_meeting uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select private.is_org_member(p_org) and (
    exists (
      select 1 from public.video_meetings m
      where m.org_id = p_org
        and m.id = p_meeting
        and m.organizer_id = (select auth.uid())
    )
    or exists (
      select 1 from public.video_meeting_participants p
      where p.org_id = p_org
        and p.meeting_id = p_meeting
        and p.user_id = (select auth.uid())
        and p.admission_status = 'admitted'
    )
  );
$$;
revoke all on function private.is_meeting_admitted(uuid, uuid) from public, anon, service_role;
grant execute on function private.is_meeting_admitted(uuid, uuid) to authenticated;

do $$
declare t text;
begin
  foreach t in array array[
    'video_meeting_settings',
    'video_meeting_turn_secrets',
    'video_meetings',
    'video_meeting_participants',
    'video_meeting_signals',
    'video_meeting_messages',
    'video_meeting_recordings'
  ] loop
    execute format('alter table public.%I enable row level security', t);
    execute format('alter table public.%I force row level security', t);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', t);
  end loop;
end $$;

grant select on
  public.video_meeting_settings,
  public.video_meetings,
  public.video_meeting_participants,
  public.video_meeting_signals,
  public.video_meeting_messages,
  public.video_meeting_recordings
  to authenticated;

grant insert, update on public.video_meetings to authenticated;
grant insert, delete on public.video_meeting_participants to authenticated;
grant insert on public.video_meeting_signals, public.video_meeting_messages, public.video_meeting_recordings to authenticated;
grant usage, select on sequence public.video_meeting_signals_id_seq, public.video_meeting_messages_id_seq to authenticated;

create policy video_meeting_settings_read
  on public.video_meeting_settings
  for select to authenticated
  using (private.is_org_member(org_id));

create policy video_meetings_read
  on public.video_meetings
  for select to authenticated
  using (private.is_org_member(org_id));

create policy video_meetings_insert
  on public.video_meetings
  for insert to authenticated
  with check (
    private.is_org_member(org_id)
    and organizer_id = (select auth.uid())
  );

create policy video_meetings_update
  on public.video_meetings
  for update to authenticated
  using (private.is_meeting_host(org_id, id))
  with check (private.is_meeting_host(org_id, id));

create policy video_meeting_participants_read
  on public.video_meeting_participants
  for select to authenticated
  using (
    private.is_meeting_admitted(org_id, meeting_id)
    or private.is_meeting_host(org_id, meeting_id)
    or (private.is_org_member(org_id) and user_id = (select auth.uid()))
  );

create policy video_meeting_participants_host_insert
  on public.video_meeting_participants
  for insert to authenticated
  with check (private.is_meeting_host(org_id, meeting_id));

create policy video_meeting_participants_host_delete
  on public.video_meeting_participants
  for delete to authenticated
  using (private.is_meeting_host(org_id, meeting_id));

create policy video_meeting_signals_read
  on public.video_meeting_signals
  for select to authenticated
  using (
    private.is_meeting_admitted(org_id, meeting_id)
    and (
      recipient_id is null
      or recipient_id = (select auth.uid())
      or sender_id = (select auth.uid())
    )
  );

create policy video_meeting_signals_insert
  on public.video_meeting_signals
  for insert to authenticated
  with check (
    private.is_meeting_admitted(org_id, meeting_id)
    and sender_id = (select auth.uid())
  );

create policy video_meeting_messages_read
  on public.video_meeting_messages
  for select to authenticated
  using (private.is_meeting_admitted(org_id, meeting_id));

create policy video_meeting_messages_insert
  on public.video_meeting_messages
  for insert to authenticated
  with check (
    private.is_meeting_admitted(org_id, meeting_id)
    and sender_id = (select auth.uid())
  );

create policy video_meeting_recordings_read
  on public.video_meeting_recordings
  for select to authenticated
  using (
    private.is_meeting_admitted(org_id, meeting_id)
    or private.is_org_staff(org_id)
  );

create policy video_meeting_recordings_insert
  on public.video_meeting_recordings
  for insert to authenticated
  with check (
    private.is_meeting_admitted(org_id, meeting_id)
    and recorded_by = (select auth.uid())
    and consent_confirmed = true
    and exists (
      select 1 from public.video_meetings m
      where m.org_id = video_meeting_recordings.org_id
        and m.id = video_meeting_recordings.meeting_id
        and m.allow_recording = true
    )
    and not exists (
      select 1 from public.video_meeting_participants p
      where p.org_id = video_meeting_recordings.org_id
        and p.meeting_id = video_meeting_recordings.meeting_id
        and p.admission_status = 'admitted'
        and p.recording_consent = 'declined'
    )
  );

create or replace function public.save_video_meeting_network_settings(
  p_org uuid,
  p_stun_urls text[],
  p_turn_urls text[],
  p_turn_username text,
  p_turn_credential text default null,
  p_clear_credential boolean default false,
  p_sfu_url text default '',
  p_mesh_max_peers integer default 6
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if not private.is_org_member(p_org) or not private.is_org_staff(p_org) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;

  insert into public.video_meeting_settings (
    org_id, stun_urls, turn_urls, turn_username, sfu_url, mesh_max_peers, updated_at
  ) values (
    p_org,
    coalesce(p_stun_urls, array[]::text[]),
    coalesce(p_turn_urls, array[]::text[]),
    coalesce(p_turn_username, ''),
    coalesce(p_sfu_url, ''),
    coalesce(p_mesh_max_peers, 6),
    now()
  )
  on conflict (org_id) do update set
    stun_urls = excluded.stun_urls,
    turn_urls = excluded.turn_urls,
    turn_username = excluded.turn_username,
    sfu_url = excluded.sfu_url,
    mesh_max_peers = excluded.mesh_max_peers,
    updated_at = now();

  if p_clear_credential then
    delete from public.video_meeting_turn_secrets where org_id = p_org;
  elsif p_turn_credential is not null and length(p_turn_credential) > 0 then
    insert into public.video_meeting_turn_secrets (org_id, turn_credential, updated_at)
    values (p_org, p_turn_credential, now())
    on conflict (org_id) do update set
      turn_credential = excluded.turn_credential,
      updated_at = now();
  end if;
end;
$$;
revoke all on function public.save_video_meeting_network_settings(uuid, text[], text[], text, text, boolean, text, integer) from public, anon, service_role;
grant execute on function public.save_video_meeting_network_settings(uuid, text[], text[], text, text, boolean, text, integer) to authenticated;

create or replace function public.get_video_meeting_ice_config(
  p_org uuid,
  p_meeting uuid default null
)
returns jsonb
language plpgsql
stable
security definer
set search_path = ''
as $$
declare
  s public.video_meeting_settings;
  cred text;
begin
  if not private.is_org_member(p_org) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;
  if p_meeting is not null and not private.is_meeting_admitted(p_org, p_meeting) then
    raise exception 'Meeting admission required' using errcode = '42501';
  end if;

  select * into s from public.video_meeting_settings where org_id = p_org;
  select turn_credential into cred from public.video_meeting_turn_secrets where org_id = p_org;

  return jsonb_build_object(
    'stun_urls', coalesce(to_jsonb(s.stun_urls), '[]'::jsonb),
    'turn_urls', coalesce(to_jsonb(s.turn_urls), '[]'::jsonb),
    'turn_username', coalesce(s.turn_username, ''),
    'turn_credential', coalesce(cred, ''),
    'has_turn_credential', (cred is not null and length(cred) > 0),
    'sfu_url', coalesce(s.sfu_url, ''),
    'mesh_max_peers', coalesce(s.mesh_max_peers, 6)
  );
end;
$$;
revoke all on function public.get_video_meeting_ice_config(uuid, uuid) from public, anon, service_role;
grant execute on function public.get_video_meeting_ice_config(uuid, uuid) to authenticated;

create or replace function public.request_video_meeting_admission(
  p_org uuid,
  p_meeting uuid
)
returns text
language plpgsql
security definer
set search_path = ''
as $$
declare
  actor uuid := (select auth.uid());
  m public.video_meetings;
  existing public.video_meeting_participants;
begin
  if actor is null or not private.is_org_member(p_org) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;

  select * into m
  from public.video_meetings
  where org_id = p_org and id = p_meeting
  for share;

  if not found then
    raise exception 'Meeting not found' using errcode = 'P0002';
  end if;
  if m.status in ('cancelled', 'ended') then
    raise exception 'Meeting is no longer active' using errcode = 'P0001';
  end if;

  if m.organizer_id = actor then
    insert into public.video_meeting_participants (org_id, meeting_id, user_id, role, invited, admission_status)
    values (p_org, p_meeting, actor, 'host', true, 'admitted')
    on conflict (meeting_id, user_id) do update set
      role = 'host',
      admission_status = 'admitted';
    return 'admitted';
  end if;

  select * into existing
  from public.video_meeting_participants
  where org_id = p_org and meeting_id = p_meeting and user_id = actor
  for update;

  if found then
    return existing.admission_status;
  end if;

  insert into public.video_meeting_participants (
    org_id, meeting_id, user_id, role, invited, admission_status
  ) values (
    p_org, p_meeting, actor, 'attendee', false, 'waiting'
  );
  return 'waiting';
end;
$$;
revoke all on function public.request_video_meeting_admission(uuid, uuid) from public, anon, service_role;
grant execute on function public.request_video_meeting_admission(uuid, uuid) to authenticated;

create or replace function public.decide_video_meeting_admission(
  p_org uuid,
  p_meeting uuid,
  p_user uuid,
  p_decision text
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if not private.is_meeting_host(p_org, p_meeting) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;
  if p_decision not in ('admitted', 'denied') then
    raise exception 'Invalid admission decision' using errcode = '22023';
  end if;
  if not exists (select 1 from public.memberships where org_id = p_org and user_id = p_user) then
    raise exception 'Participant is not a workspace member' using errcode = '22023';
  end if;

  insert into public.video_meeting_participants (
    org_id, meeting_id, user_id, role, invited, admission_status
  ) values (
    p_org, p_meeting, p_user, 'attendee', (p_decision = 'admitted'), p_decision
  )
  on conflict (meeting_id, user_id) do update set
    admission_status = p_decision;
end;
$$;
revoke all on function public.decide_video_meeting_admission(uuid, uuid, uuid, text) from public, anon, service_role;
grant execute on function public.decide_video_meeting_admission(uuid, uuid, uuid, text) to authenticated;

create or replace function public.update_video_meeting_presence(
  p_org uuid,
  p_meeting uuid,
  p_session uuid,
  p_joined boolean,
  p_audio boolean default true,
  p_video boolean default true,
  p_screen boolean default false,
  p_consent text default null
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  actor uuid := (select auth.uid());
  m public.video_meetings;
begin
  if actor is null or not private.is_meeting_admitted(p_org, p_meeting) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;
  if p_consent is not null and p_consent not in ('pending', 'granted', 'declined') then
    raise exception 'Invalid recording consent' using errcode = '22023';
  end if;

  select * into m
  from public.video_meetings
  where org_id = p_org and id = p_meeting
  for update;

  if not found then
    raise exception 'Meeting not found' using errcode = 'P0002';
  end if;
  if p_joined and m.status in ('cancelled', 'ended') then
    raise exception 'Meeting has ended' using errcode = 'P0001';
  end if;

  insert into public.video_meeting_participants (
    org_id,
    meeting_id,
    user_id,
    role,
    invited,
    admission_status,
    recording_consent,
    peer_session_id,
    joined_at,
    last_seen_at,
    audio_enabled,
    video_enabled,
    screen_sharing
  ) values (
    p_org,
    p_meeting,
    actor,
    case when m.organizer_id = actor then 'host' else 'attendee' end,
    true,
    'admitted',
    coalesce(p_consent, 'pending'),
    case when p_joined then p_session else null end,
    case when p_joined then now() else null end,
    case when p_joined then now() else null end,
    p_audio,
    p_video,
    case when p_joined then p_screen else false end
  )
  on conflict (meeting_id, user_id) do update set
    peer_session_id = case when p_joined then p_session else null end,
    joined_at = case
      when p_joined then coalesce(public.video_meeting_participants.joined_at, now())
      else public.video_meeting_participants.joined_at
    end,
    last_seen_at = case when p_joined then now() else null end,
    audio_enabled = p_audio,
    video_enabled = p_video,
    screen_sharing = case when p_joined then p_screen else false end,
    recording_consent = coalesce(p_consent, public.video_meeting_participants.recording_consent);

  if p_joined and m.status = 'scheduled' then
    update public.video_meetings
    set status = 'live', updated_at = now()
    where org_id = p_org and id = p_meeting and status = 'scheduled';
  end if;

  delete from public.video_meeting_signals
  where org_id = p_org
    and meeting_id = p_meeting
    and created_at < now() - interval '10 minutes';
end;
$$;
revoke all on function public.update_video_meeting_presence(uuid, uuid, uuid, boolean, boolean, boolean, boolean, text) from public, anon, service_role;
grant execute on function public.update_video_meeting_presence(uuid, uuid, uuid, boolean, boolean, boolean, boolean, text) to authenticated;

insert into storage.buckets (id, name, public, file_size_limit, allowed_mime_types)
values (
  'meeting-recordings',
  'meeting-recordings',
  false,
  52428800,
  array['video/webm', 'audio/webm', 'video/mp4']
)
on conflict (id) do nothing;

create or replace function private.can_access_meeting_recording(object_name text)
returns boolean
language plpgsql
stable
security definer
set search_path = ''
as $$
declare
  parts text[] := string_to_array(object_name, '/');
begin
  if array_length(parts, 1) <> 4 or parts[2] <> 'meetings' then
    return false;
  end if;
  return parts[4]::uuid is not null
    and (
      private.is_meeting_admitted(parts[1]::uuid, parts[3]::uuid)
      or private.is_org_staff(parts[1]::uuid)
    );
exception when invalid_text_representation then
  return false;
end;
$$;
revoke all on function private.can_access_meeting_recording(text) from public, anon, service_role;
grant execute on function private.can_access_meeting_recording(text) to authenticated;

create policy meeting_recordings_storage_read
  on storage.objects
  for select to authenticated
  using (bucket_id = 'meeting-recordings' and private.can_access_meeting_recording(name));

create policy meeting_recordings_storage_insert
  on storage.objects
  for insert to authenticated
  with check (
    bucket_id = 'meeting-recordings'
    and owner_id = (select auth.uid())::text
    and private.can_access_meeting_recording(name)
  );

create policy meeting_recordings_storage_cleanup
  on storage.objects
  for delete to authenticated
  using (
    bucket_id = 'meeting-recordings'
    and owner_id = (select auth.uid())::text
    and private.can_access_meeting_recording(name)
    and not exists (
      select 1 from public.video_meeting_recordings r
      where r.path = name
    )
  );

-- Register video meeting table columns in the privacy classification catalog.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.relname, a.attname,
  case when a.attname ~ '(secret|token|credential|password)' then 'sensitive' else 'personal' end,
  'unverified',
  true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public'
  and c.relkind in ('r', 'p')
  and c.relname in (
    'video_meeting_settings',
    'video_meeting_turn_secrets',
    'video_meetings',
    'video_meeting_participants',
    'video_meeting_signals',
    'video_meeting_messages',
    'video_meeting_recordings'
  )
on conflict (table_name, column_name) do nothing;

