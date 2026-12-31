-- Break-glass emergency access (#353).
-- A practitioner can open one restricted chart for a short window, with a
-- reason, a security event and an access-log row. Owners and admins review
-- the grant afterwards. This is not a hospital module, a privacy-vault bypass,
-- or a certification. Clinic and hospital presets enable it; an owner can also
-- turn it on. Direct table writes are revoked.

create table public.health_records (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  hn text not null check (hn ~ '^HN-[0-9]{6}$'),
  display_name text not null check (length(btrim(display_name)) between 1 and 80 and display_name !~ '[@[:cntrl:]]'),
  summary text not null check (length(btrim(summary)) between 1 and 2000),
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  primary key (org_id, id),
  unique (org_id, hn)
);
create index health_records_created_by_idx on public.health_records (created_by);

create table public.health_care_team (
  org_id uuid not null,
  record_id uuid not null,
  user_id uuid not null,
  created_at timestamptz not null default now(),
  primary key (org_id, record_id, user_id),
  foreign key (org_id, record_id) references public.health_records (org_id, id) on delete cascade,
  foreign key (org_id, user_id) references public.memberships (org_id, user_id) on delete cascade
);
create index health_care_team_member_idx on public.health_care_team (org_id, user_id);

create table public.break_glass_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  manually_enabled boolean not null default false,
  grant_minutes integer not null default 240 check (grant_minutes between 15 and 720),
  review_due_hours integer not null default 24 check (review_due_hours between 1 and 72),
  updated_by uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now()
);
create index break_glass_settings_updated_by_idx on public.break_glass_settings (updated_by);

create table public.break_glass_grants (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  record_id uuid not null,
  grantee_id uuid references auth.users(id) on delete set null,
  hn text not null check (hn ~ '^HN-[0-9]{6}$'),
  reason_code text not null check (reason_code in ('life_threatening','unconscious_patient','urgent_treatment','public_health_duty','other')),
  reason text not null check (length(btrim(reason)) between 1 and 500),
  encounter_ref text check (encounter_ref ~ '^[A-Za-z0-9][A-Za-z0-9-]{0,39}$'),
  department text not null check (department ~ '^[A-Za-z0-9][A-Za-z0-9 -]{0,39}$'),
  starts_at timestamptz not null,
  ends_at timestamptz not null,
  review_due_at timestamptz not null,
  created_at timestamptz not null default clock_timestamp(),
  primary key (org_id, id),
  foreign key (org_id, record_id) references public.health_records (org_id, id),
  check (ends_at > starts_at and review_due_at > starts_at)
);
create index break_glass_grants_record_idx on public.break_glass_grants (org_id, record_id);
create index break_glass_grants_grantee_id_idx on public.break_glass_grants (grantee_id);
create index break_glass_grants_grantee_idx on public.break_glass_grants (org_id, grantee_id, ends_at);
create index break_glass_grants_open_idx on public.break_glass_grants (org_id, grantee_id, record_id, starts_at, ends_at);

create table public.break_glass_reviews (
  org_id uuid not null,
  id uuid not null default gen_random_uuid(),
  grant_id uuid not null,
  reviewer_id uuid references auth.users(id) on delete set null,
  decision text not null check (decision in ('justified','not_justified')),
  notes text not null check (length(btrim(notes)) between 1 and 1000),
  created_at timestamptz not null default clock_timestamp(),
  primary key (org_id, id),
  foreign key (org_id, grant_id) references public.break_glass_grants (org_id, id)
);
create index break_glass_reviews_grant_idx on public.break_glass_reviews (org_id, grant_id, created_at, id);
create index break_glass_reviews_reviewer_idx on public.break_glass_reviews (reviewer_id);

-- #243 security event for this workflow. Append-only. No chart text and no free-text reason.
create table public.security_events (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  actor_id uuid references auth.users(id) on delete set null,
  event text not null check (event in ('break_glass_granted','break_glass_reviewed','break_glass_settings_changed')),
  outcome text not null check (outcome in ('granted','reviewed','updated')),
  source text not null check (source = 'break_glass'),
  meta jsonb not null default '{}'::jsonb check (jsonb_typeof(meta) = 'object' and octet_length(meta::text) <= 2000),
  created_at timestamptz not null default clock_timestamp(),
  primary key (org_id, id)
);
create index security_events_actor_idx on public.security_events (actor_id);
create index security_events_recent_idx on public.security_events (org_id, created_at desc, id);

-- #258-shaped access log for chart views. References only; no chart text.
create table public.personal_access_log (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  actor_id uuid references auth.users(id) on delete set null,
  record_type text not null check (record_type = 'health_record'),
  record_id uuid not null,
  view text not null check (view in ('care_team','break_glass')),
  purpose_code text not null check (purpose_code in ('life_threatening','unconscious_patient','urgent_treatment','public_health_duty','other','care_team')),
  grant_id uuid,
  created_at timestamptz not null default clock_timestamp(),
  primary key (org_id, id),
  foreign key (org_id, record_id) references public.health_records (org_id, id),
  foreign key (org_id, grant_id) references public.break_glass_grants (org_id, id)
);
create index personal_access_log_record_idx on public.personal_access_log (org_id, record_id, created_at desc, id);
create index personal_access_log_actor_idx on public.personal_access_log (actor_id);
create index personal_access_log_grant_idx on public.personal_access_log (org_id, grant_id);

create function private.reject_break_glass_mutation() returns trigger
language plpgsql set search_path = '' as $$
begin
  raise exception 'Break-glass audit rows are append-only' using errcode = '42501';
end $$;
revoke all on function private.reject_break_glass_mutation() from public, anon, authenticated, service_role;
create trigger break_glass_reviews_append_only before update or delete on public.break_glass_reviews
  for each row execute function private.reject_break_glass_mutation();
create trigger security_events_append_only before update or delete on public.security_events
  for each row execute function private.reject_break_glass_mutation();
create trigger personal_access_log_append_only before update or delete on public.personal_access_log
  for each row execute function private.reject_break_glass_mutation();

do $$ declare t text; begin
  foreach t in array array['health_records','health_care_team','break_glass_settings','break_glass_grants','break_glass_reviews','security_events','personal_access_log'] loop
    execute format('alter table public.%I enable row level security', t);
    execute format('alter table public.%I force row level security', t);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', t);
  end loop;
end $$;
-- Charts are readable only through read_health_record. The restrictive policy records that choice for the RLS audit.
create policy health_records_server_only on public.health_records
  as restrictive for all to public using (false) with check (false);

create function private.records_module(p_org uuid) returns boolean
language sql stable security definer set search_path = '' as $$
  select 'records:access' = any(public.my_permissions(p_org));
$$;
revoke all on function private.records_module(uuid) from public, anon;
grant execute on function private.records_module(uuid) to authenticated;

create function private.break_glass_enabled(p_org uuid) returns boolean
language sql stable security definer set search_path = '' as $$
  select coalesce((select manually_enabled from public.break_glass_settings where org_id = p_org), false)
    or 'break_glass' = any(public.business_type_controls(coalesce(
         (select business_type from public.org_settings where org_id = p_org), 'general')));
$$;
revoke all on function private.break_glass_enabled(uuid) from public, anon, authenticated, service_role;

grant select on public.break_glass_settings, public.break_glass_grants, public.break_glass_reviews,
  public.security_events, public.personal_access_log, public.health_care_team to authenticated;

create policy break_glass_settings_read on public.break_glass_settings for select to authenticated
  using (private.records_module(org_id));
create policy health_care_team_read on public.health_care_team for select to authenticated
  using (private.records_module(org_id) and (private.is_org_staff(org_id) or user_id = (select auth.uid())));
create policy break_glass_grants_read on public.break_glass_grants for select to authenticated
  using (private.records_module(org_id) and (private.is_org_staff(org_id) or grantee_id = (select auth.uid())));
create policy break_glass_reviews_read on public.break_glass_reviews for select to authenticated
  using (private.records_module(org_id) and (
    private.is_org_staff(org_id) or exists (
      select 1 from public.break_glass_grants g
      where g.org_id = break_glass_reviews.org_id and g.id = break_glass_reviews.grant_id
        and g.grantee_id = (select auth.uid())
    )
  ));
create policy security_events_read on public.security_events for select to authenticated
  using (private.records_module(org_id) and private.is_org_staff(org_id));
create policy personal_access_log_read on public.personal_access_log for select to authenticated
  using (private.records_module(org_id) and private.is_org_staff(org_id));

create function private.break_glass_event(
  p_org uuid, p_actor uuid, p_event text, p_outcome text, p_meta jsonb, p_audit_action text, p_summary text
) returns void language plpgsql security definer set search_path = '' as $$
begin
  if p_meta is null or jsonb_typeof(p_meta) <> 'object' then
    raise exception 'Invalid security event' using errcode = '22023';
  end if;
  insert into public.security_events(org_id, actor_id, event, outcome, source, meta)
    values (p_org, p_actor, p_event, p_outcome, 'break_glass', p_meta);
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, p_actor, 'break_glass', nullif(p_meta->>'grantId','')::uuid, p_audit_action, p_summary, p_meta);
end $$;
revoke all on function private.break_glass_event(uuid, uuid, text, text, jsonb, text, text) from public, anon, authenticated, service_role;

create function public.break_glass_status(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare minutes integer := 240; due_hours integer := 24; manual boolean := false; actor uuid := auth.uid();
begin
  if not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  select manually_enabled, grant_minutes, review_due_hours into manual, minutes, due_hours
    from public.break_glass_settings where org_id = p_org;
  return jsonb_build_object(
    'enabled', private.break_glass_enabled(p_org),
    'manuallyEnabled', coalesce(manual, false),
    'grantMinutes', coalesce(minutes, 240),
    'reviewDueHours', coalesce(due_hours, 24),
    'eligible', exists(select 1 from public.user_roles where org_id = p_org and user_id = actor and role_key = 'practitioner')
  );
end $$;

create function public.register_health_record(p_org uuid, p_hn text, p_name text, p_summary text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); record_id uuid;
begin
  if not private.is_org_staff(p_org) or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  if p_hn is null or p_hn !~ '^HN-[0-9]{6}$' then
    raise exception 'Hospital number must look like HN-000001' using errcode = '22023';
  end if;
  if p_name is null or length(btrim(p_name)) not between 1 and 80 or btrim(p_name) ~ '[@[:cntrl:]]' then
    raise exception 'A chart name is required' using errcode = '22023';
  end if;
  if p_summary is null or length(btrim(p_summary)) not between 1 and 2000 then
    raise exception 'A chart summary is required' using errcode = '22023';
  end if;
  begin
    insert into public.health_records(org_id, hn, display_name, summary, created_by)
      values (p_org, p_hn, btrim(p_name), btrim(p_summary), actor)
      returning id into record_id;
  exception when unique_violation then
    raise exception 'Hospital number already registered' using errcode = '23505';
  end;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, actor, 'health_record', record_id, 'health_record_registered', 'Registered a restricted chart',
      jsonb_build_object('recordId', record_id));
  return record_id;
end $$;

create function public.set_health_care_team(p_org uuid, p_record uuid, p_user uuid, p_member boolean) returns void
language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid();
begin
  if not private.is_org_staff(p_org) or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  if p_member is null or p_record is null or p_user is null then
    raise exception 'A care-team change is invalid' using errcode = '22023';
  end if;
  if not exists(select 1 from public.health_records where org_id = p_org and id = p_record) then
    raise exception 'Record unavailable' using errcode = 'P0002';
  end if;
  if p_member and not exists(select 1 from public.user_roles where org_id = p_org and user_id = p_user and role_key = 'practitioner') then
    raise exception 'Only a practitioner can be on a care team' using errcode = '42501';
  end if;
  if p_member then
    insert into public.health_care_team(org_id, record_id, user_id) values (p_org, p_record, p_user)
      on conflict do nothing;
  else
    delete from public.health_care_team where org_id = p_org and record_id = p_record and user_id = p_user;
  end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, actor, 'health_record', p_record, 'health_care_team_changed', 'Changed standing chart access',
      jsonb_build_object('recordId', p_record, 'userId', p_user, 'member', p_member));
end $$;

create function public.list_health_record_refs(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare result jsonb;
begin
  if not private.is_org_staff(p_org) or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  select coalesce(jsonb_agg(jsonb_build_object('id', id, 'hn', hn) order by hn), '[]'::jsonb) into result
    from (select id, hn from public.health_records where org_id = p_org order by hn limit 200) refs;
  return result;
end $$;

create function public.set_break_glass_settings(
  p_org uuid, p_enabled boolean, p_grant_minutes integer, p_review_due_hours integer
) returns void language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid();
begin
  if actor is null or not private.records_module(p_org) or not exists(
    select 1 from public.memberships where org_id = p_org and user_id = actor and role = 'owner'
  ) then
    raise exception 'Only the owner can change emergency access settings' using errcode = '42501';
  end if;
  if p_enabled is null or p_grant_minutes is null or p_grant_minutes not between 15 and 720
     or p_review_due_hours is null or p_review_due_hours not between 1 and 72 then
    raise exception 'Emergency access settings are invalid' using errcode = '22023';
  end if;
  perform 1 from public.organizations where id = p_org for update;
  insert into public.break_glass_settings(org_id, manually_enabled, grant_minutes, review_due_hours, updated_by)
    values (p_org, p_enabled, p_grant_minutes, p_review_due_hours, actor)
    on conflict (org_id) do update set manually_enabled = excluded.manually_enabled,
      grant_minutes = excluded.grant_minutes, review_due_hours = excluded.review_due_hours,
      updated_by = excluded.updated_by, updated_at = now();
  perform private.break_glass_event(p_org, actor, 'break_glass_settings_changed', 'updated',
    jsonb_build_object('manuallyEnabled', p_enabled, 'grantMinutes', p_grant_minutes, 'reviewDueHours', p_review_due_hours),
    'break_glass_settings_changed', 'Changed emergency access settings');
end $$;

create function public.grant_break_glass(
  p_org uuid, p_hn text, p_reason_code text, p_reason text, p_encounter text, p_department text
) returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  actor uuid := auth.uid(); chart_id uuid; grant_id uuid; minutes integer := 240; due_hours integer := 24;
  started timestamptz; ending timestamptz; due timestamptz; encounter text := nullif(btrim(p_encounter), '');
begin
  if not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  if not exists(select 1 from public.user_roles where org_id = p_org and user_id = actor and role_key = 'practitioner') then
    raise exception 'This role cannot grant emergency access' using errcode = '42501';
  end if;
  perform 1 from public.organizations where id = p_org for update;
  if not private.break_glass_enabled(p_org) then
    raise exception 'Emergency access is not enabled for this workspace' using errcode = '42501';
  end if;
  if p_hn is null or p_hn !~ '^HN-[0-9]{6}$' then
    raise exception 'Hospital number must look like HN-000001' using errcode = '22023';
  end if;
  if p_reason_code is null or p_reason_code not in ('life_threatening','unconscious_patient','urgent_treatment','public_health_duty','other') then
    raise exception 'A reason code is required' using errcode = '22023';
  end if;
  if p_reason is null or length(btrim(p_reason)) not between 1 and 500 then
    raise exception 'A reason is required' using errcode = '22023';
  end if;
  if encounter is not null and encounter !~ '^[A-Za-z0-9][A-Za-z0-9-]{0,39}$' then
    raise exception 'Encounter reference is invalid' using errcode = '22023';
  end if;
  if p_department is null or btrim(p_department) !~ '^[A-Za-z0-9][A-Za-z0-9 -]{0,39}$' then
    raise exception 'A department is required' using errcode = '22023';
  end if;
  select id into chart_id from public.health_records where org_id = p_org and hn = p_hn for update;
  if not found then raise exception 'Record unavailable' using errcode = 'P0002'; end if;
  if exists(select 1 from public.health_care_team where org_id = p_org and health_care_team.record_id = chart_id and user_id = actor) then
    raise exception 'Standing care-team access does not need emergency access' using errcode = '22023';
  end if;
  if exists(select 1 from public.break_glass_grants where org_id = p_org and break_glass_grants.record_id = chart_id and grantee_id = actor
      and starts_at <= now() and ends_at > now()) then
    raise exception 'An emergency grant for this record is already open' using errcode = '22023';
  end if;
  select grant_minutes, review_due_hours into minutes, due_hours from public.break_glass_settings where org_id = p_org;
  minutes := coalesce(minutes, 240);
  due_hours := coalesce(due_hours, 24);
  started := now();
  ending := started + make_interval(mins => minutes);
  due := started + make_interval(hours => due_hours);
  insert into public.break_glass_grants(
    org_id, record_id, grantee_id, hn, reason_code, reason, encounter_ref, department, starts_at, ends_at, review_due_at
  ) values (
    p_org, chart_id, actor, p_hn, p_reason_code, btrim(p_reason), encounter, btrim(p_department), started, ending, due
  ) returning id into grant_id;
  perform private.break_glass_event(p_org, actor, 'break_glass_granted', 'granted',
    jsonb_build_object('grantId', grant_id, 'recordId', chart_id, 'reasonCode', p_reason_code,
      'department', btrim(p_department), 'endsAt', ending),
    'break_glass_granted', 'Emergency access granted');
  return jsonb_build_object('id', grant_id, 'recordId', chart_id, 'hn', p_hn,
    'startsAt', started, 'endsAt', ending, 'reviewDueAt', due);
end $$;

create function public.read_health_record(p_org uuid, p_record uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  actor uuid := auth.uid(); rec public.health_records; grant_id uuid; purpose text; ending timestamptz; kind text;
begin
  if not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  select * into rec from public.health_records where org_id = p_org and id = p_record for update;
  if not found then raise exception 'Record access denied' using errcode = '42501'; end if;
  if exists(select 1 from public.user_roles where org_id = p_org and user_id = actor and role_key = 'practitioner')
     and exists(select 1 from public.health_care_team where org_id = p_org and record_id = p_record and user_id = actor) then
    kind := 'care_team'; purpose := 'care_team';
  else
    select id, reason_code, ends_at into grant_id, purpose, ending
      from public.break_glass_grants
      where org_id = p_org and record_id = p_record and grantee_id = actor and starts_at <= now() and ends_at > now()
      order by ends_at desc, id desc limit 1;
    if grant_id is not null then kind := 'break_glass'; end if;
  end if;
  if kind is null then raise exception 'Record access denied' using errcode = '42501'; end if;
  insert into public.personal_access_log(org_id, actor_id, record_type, record_id, view, purpose_code, grant_id)
    values (p_org, actor, 'health_record', p_record, kind, purpose, grant_id);
  return jsonb_build_object('id', rec.id, 'hn', rec.hn, 'displayName', rec.display_name, 'summary', rec.summary,
    'access', kind, 'grantId', grant_id, 'endsAt', ending);
end $$;

create function public.review_break_glass(p_org uuid, p_grant uuid, p_decision text, p_notes text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); grantee uuid; review_id uuid;
begin
  if not private.is_org_staff(p_org) or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  if p_decision is null or p_decision not in ('justified','not_justified') then
    raise exception 'A review decision is required' using errcode = '22023';
  end if;
  if p_notes is null or length(btrim(p_notes)) not between 1 and 1000 then
    raise exception 'A review note is required' using errcode = '22023';
  end if;
  select grantee_id into grantee from public.break_glass_grants where org_id = p_org and id = p_grant for update;
  if not found then raise exception 'Emergency grant unavailable' using errcode = 'P0002'; end if;
  if grantee = actor then raise exception 'You cannot review your own emergency access' using errcode = '42501'; end if;
  insert into public.break_glass_reviews(org_id, grant_id, reviewer_id, decision, notes)
    values (p_org, p_grant, actor, p_decision, btrim(p_notes)) returning id into review_id;
  perform private.break_glass_event(p_org, actor, 'break_glass_reviewed', 'reviewed',
    jsonb_build_object('grantId', p_grant, 'reviewId', review_id, 'decision', p_decision),
    'break_glass_reviewed', 'Reviewed emergency access');
  return review_id;
end $$;

create function public.break_glass_queue(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare result jsonb;
begin
  if not private.is_org_staff(p_org) or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  select coalesce(jsonb_agg(item order by review_due_at, created_at, id), '[]'::jsonb) into result from (
    select g.review_due_at, g.created_at, g.id,
      jsonb_build_object(
        'id', g.id, 'recordId', g.record_id, 'hn', g.hn, 'displayName', rec.display_name,
        'granteeId', g.grantee_id, 'department', g.department, 'reasonCode', g.reason_code,
        'reason', g.reason, 'encounterRef', g.encounter_ref, 'startsAt', g.starts_at,
        'endsAt', g.ends_at, 'reviewDueAt', g.review_due_at, 'overdue', g.review_due_at <= now()
      ) as item
    from public.break_glass_grants g
    join public.health_records rec on rec.org_id = g.org_id and rec.id = g.record_id
    where g.org_id = p_org and not exists (
      select 1 from public.break_glass_reviews r where r.org_id = g.org_id and r.grant_id = g.id
    )
    order by g.review_due_at, g.created_at, g.id
    limit 100
  ) pending;
  return result;
end $$;

create function public.break_glass_summary(p_org uuid, p_month date) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare result jsonb; month_start date; month_end date;
begin
  if not private.is_org_staff(p_org) or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  if p_month is null then p_month := (now() at time zone 'Asia/Bangkok')::date; end if;
  month_start := date_trunc('month', p_month)::date;
  month_end := (date_trunc('month', p_month) + interval '1 month')::date;
  select coalesce(jsonb_agg(jsonb_build_object(
    'department', department, 'grants', grants, 'justified', justified,
    'notJustified', not_justified, 'unreviewed', unreviewed
  ) order by department), '[]'::jsonb) into result
  from (
    select g.department,
      count(*)::int as grants,
      count(*) filter (where latest.decision = 'justified')::int as justified,
      count(*) filter (where latest.decision = 'not_justified')::int as not_justified,
      count(*) filter (where latest.decision is null)::int as unreviewed
    from public.break_glass_grants g
    left join lateral (
      select r.decision from public.break_glass_reviews r
      where r.org_id = g.org_id and r.grant_id = g.id
      order by r.created_at desc, r.id desc limit 1
    ) latest on true
    where g.org_id = p_org
      and (g.starts_at at time zone 'Asia/Bangkok')::date >= month_start
      and (g.starts_at at time zone 'Asia/Bangkok')::date < month_end
    group by g.department
  ) counts;
  return result;
end $$;

revoke all on function
  public.break_glass_status(uuid),
  public.register_health_record(uuid, text, text, text),
  public.set_health_care_team(uuid, uuid, uuid, boolean),
  public.list_health_record_refs(uuid),
  public.set_break_glass_settings(uuid, boolean, integer, integer),
  public.grant_break_glass(uuid, text, text, text, text, text),
  public.read_health_record(uuid, uuid),
  public.review_break_glass(uuid, uuid, text, text),
  public.break_glass_queue(uuid),
  public.break_glass_summary(uuid, date)
from public, anon, service_role;
grant execute on function
  public.break_glass_status(uuid),
  public.register_health_record(uuid, text, text, text),
  public.set_health_care_team(uuid, uuid, uuid, boolean),
  public.list_health_record_refs(uuid),
  public.set_break_glass_settings(uuid, boolean, integer, integer),
  public.grant_break_glass(uuid, text, text, text, text, text),
  public.read_health_record(uuid, uuid),
  public.review_break_glass(uuid, uuid, text, text),
  public.break_glass_queue(uuid),
  public.break_glass_summary(uuid, date)
to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('health_records','org_id','internal','unverified',true),
  ('health_records','id','internal','unverified',true),
  ('health_records','hn','health','unverified',true),
  ('health_records','display_name','health','unverified',true),
  ('health_records','summary','health','unverified',true),
  ('health_records','created_by','personal','unverified',true),
  ('health_records','created_at','internal','unverified',true),
  ('health_care_team','org_id','internal','unverified',true),
  ('health_care_team','record_id','personal','unverified',true),
  ('health_care_team','user_id','personal','unverified',true),
  ('health_care_team','created_at','internal','unverified',true),
  ('break_glass_settings','org_id','internal','unverified',true),
  ('break_glass_settings','manually_enabled','internal','unverified',true),
  ('break_glass_settings','grant_minutes','internal','unverified',true),
  ('break_glass_settings','review_due_hours','internal','unverified',true),
  ('break_glass_settings','updated_by','personal','unverified',true),
  ('break_glass_settings','updated_at','internal','unverified',true),
  ('break_glass_grants','org_id','internal','unverified',true),
  ('break_glass_grants','id','internal','unverified',true),
  ('break_glass_grants','record_id','personal','unverified',true),
  ('break_glass_grants','grantee_id','personal','unverified',true),
  ('break_glass_grants','hn','health','unverified',true),
  ('break_glass_grants','reason_code','internal','unverified',true),
  ('break_glass_grants','reason','health','unverified',true),
  ('break_glass_grants','encounter_ref','personal','unverified',true),
  ('break_glass_grants','department','personal','unverified',true),
  ('break_glass_grants','starts_at','internal','unverified',true),
  ('break_glass_grants','ends_at','internal','unverified',true),
  ('break_glass_grants','review_due_at','internal','unverified',true),
  ('break_glass_grants','created_at','internal','unverified',true),
  ('break_glass_reviews','org_id','internal','unverified',true),
  ('break_glass_reviews','id','internal','unverified',true),
  ('break_glass_reviews','grant_id','internal','unverified',true),
  ('break_glass_reviews','reviewer_id','personal','unverified',true),
  ('break_glass_reviews','decision','internal','unverified',true),
  ('break_glass_reviews','notes','health','unverified',true),
  ('break_glass_reviews','created_at','internal','unverified',true),
  ('security_events','org_id','internal','unverified',true),
  ('security_events','id','internal','unverified',true),
  ('security_events','actor_id','personal','unverified',true),
  ('security_events','event','internal','unverified',true),
  ('security_events','outcome','internal','unverified',true),
  ('security_events','source','internal','unverified',true),
  ('security_events','meta','personal','unverified',true),
  ('security_events','created_at','internal','unverified',true),
  ('personal_access_log','org_id','internal','unverified',true),
  ('personal_access_log','id','internal','unverified',true),
  ('personal_access_log','actor_id','personal','unverified',true),
  ('personal_access_log','record_type','internal','unverified',true),
  ('personal_access_log','record_id','personal','unverified',true),
  ('personal_access_log','view','internal','unverified',true),
  ('personal_access_log','purpose_code','internal','unverified',true),
  ('personal_access_log','grant_id','internal','unverified',true),
  ('personal_access_log','created_at','internal','unverified',true);

insert into public.permissions(key, name_en, name_th) values
  ('records:access','Emergency records','เวชระเบียนฉุกเฉิน');
insert into public.role_permissions(role_key, permission_key) values
  ('owner','records:access'),('admin','records:access'),('practitioner','records:access');
