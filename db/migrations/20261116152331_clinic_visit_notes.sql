-- Clinic visit notes (SOAP) with attachments (#331).
-- A visit note hangs on the restricted chart from 20261115100000_break_glass.sql
-- and follows the same access rule: the practitioner role, and either the
-- chart's care team or an open emergency grant. Owners and admins register
-- charts but cannot read notes. Notes, versions and attachment rows are
-- append-only: an amendment adds a version and nothing is deleted. Direct
-- table access is revoked; every read and write goes through the functions
-- below, and every read is written to the access log.

create table public.clinic_visit_notes (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  record_id uuid not null,
  visit_date date not null,
  encounter_ref text check (encounter_ref ~ '^[A-Za-z0-9][A-Za-z0-9-]{0,39}$'),
  template text not null check (template ~ '^[a-z][a-z_]{0,39}$'),
  created_at timestamptz not null default clock_timestamp(),
  primary key (org_id, id),
  foreign key (org_id, record_id) references public.health_records (org_id, id)
);
create index clinic_visit_notes_record_idx on public.clinic_visit_notes (org_id, record_id, visit_date desc, created_at desc);

-- Version 1 is the note as first written. Each amendment adds a version with a reason.
create table public.clinic_visit_note_versions (
  org_id uuid not null,
  note_id uuid not null,
  version integer not null check (version >= 1),
  subjective text not null check (length(subjective) <= 4000),
  objective text not null check (length(objective) <= 4000),
  assessment text not null check (length(assessment) <= 4000),
  plan text not null check (length(plan) <= 4000),
  amendment_reason text check (length(btrim(amendment_reason)) between 1 and 500),
  author_id uuid not null references auth.users(id),
  created_at timestamptz not null default clock_timestamp(),
  primary key (org_id, note_id, version),
  foreign key (org_id, note_id) references public.clinic_visit_notes (org_id, id),
  check ((version = 1) = (amendment_reason is null)),
  check (length(btrim(subjective || objective || assessment || plan)) > 0)
);
create index clinic_visit_note_versions_author_idx on public.clinic_visit_note_versions (author_id);

create table public.clinic_visit_note_attachments (
  org_id uuid not null,
  id uuid not null,
  note_id uuid not null,
  path text not null unique,
  filename text not null check (length(btrim(filename)) between 1 and 255 and filename !~ '[[:cntrl:]/\\]'),
  size bigint not null check (size between 1 and 10485760),
  content_type text not null check (content_type in ('application/pdf','image/jpeg','image/png','image/webp')),
  uploaded_by uuid not null references auth.users(id),
  created_at timestamptz not null default clock_timestamp(),
  primary key (org_id, id),
  foreign key (org_id, note_id) references public.clinic_visit_notes (org_id, id),
  check (path = org_id::text || '/' || note_id::text || '/' || id::text)
);
create index clinic_visit_note_attachments_note_idx on public.clinic_visit_note_attachments (org_id, note_id, created_at, id);
create index clinic_visit_note_attachments_uploader_idx on public.clinic_visit_note_attachments (uploaded_by);

-- Rows never change and are never deleted, so authorship and history stay intact.
create function private.reject_clinic_note_mutation() returns trigger
language plpgsql set search_path = '' as $$
begin
  raise exception 'Visit notes are append-only' using errcode = '42501';
end $$;
revoke all on function private.reject_clinic_note_mutation() from public, anon, authenticated, service_role;
create trigger clinic_visit_notes_append_only before update or delete on public.clinic_visit_notes
  for each row execute function private.reject_clinic_note_mutation();
create trigger clinic_visit_note_versions_append_only before update or delete on public.clinic_visit_note_versions
  for each row execute function private.reject_clinic_note_mutation();
create trigger clinic_visit_note_attachments_append_only before update or delete on public.clinic_visit_note_attachments
  for each row execute function private.reject_clinic_note_mutation();

do $$ declare t text; begin
  foreach t in array array['clinic_visit_notes','clinic_visit_note_versions','clinic_visit_note_attachments'] loop
    execute format('alter table public.%I enable row level security', t);
    execute format('alter table public.%I force row level security', t);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', t);
    -- Readable only through the functions below. The restrictive policy records that choice for the RLS audit.
    execute format('create policy %I on public.%I as restrictive for all to public using (false) with check (false)', t || '_server_only', t);
  end loop;
end $$;

-- The one access rule. Returns 'care_team' or 'break_glass', or refuses.
-- p_view adds an access-log row (a reference and a reason code, no note text).
create function private.clinic_note_gate(p_org uuid, p_record uuid, p_view boolean) returns text
language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); kind text; grant_id uuid; purpose text;
begin
  if actor is null or not private.records_module(p_org) or not exists(
    select 1 from public.user_roles where org_id = p_org and user_id = actor and role_key = 'practitioner'
  ) then
    raise exception 'Visit notes need a clinical role' using errcode = '42501';
  end if;
  if exists(select 1 from public.health_care_team where org_id = p_org and record_id = p_record and user_id = actor) then
    kind := 'care_team'; purpose := 'care_team';
  else
    select id, reason_code into grant_id, purpose
      from public.break_glass_grants
      where org_id = p_org and record_id = p_record and grantee_id = actor and starts_at <= now() and ends_at > now()
      order by ends_at desc, id desc limit 1;
    if grant_id is not null then kind := 'break_glass'; end if;
  end if;
  if kind is null then raise exception 'Visit note access denied' using errcode = '42501'; end if;
  if p_view then
    insert into public.personal_access_log(org_id, actor_id, record_type, record_id, view, purpose_code, grant_id)
      values (p_org, actor, 'health_record', p_record, kind, purpose, grant_id);
  end if;
  return kind;
end $$;
revoke all on function private.clinic_note_gate(uuid, uuid, boolean) from public, anon, authenticated, service_role;

create function private.clinic_note_sections(p_subjective text, p_objective text, p_assessment text, p_plan text) returns void
language plpgsql set search_path = '' as $$
begin
  if p_subjective is null or p_objective is null or p_assessment is null or p_plan is null
     or greatest(length(p_subjective), length(p_objective), length(p_assessment), length(p_plan)) > 4000
     or length(btrim(p_subjective || p_objective || p_assessment || p_plan)) = 0 then
    raise exception 'A visit note needs text in at least one section, up to 4000 characters each' using errcode = '22023';
  end if;
end $$;
revoke all on function private.clinic_note_sections(text, text, text, text) from public, anon, authenticated, service_role;

-- Charts the caller can write notes on right now. Hospital numbers only.
create function public.list_clinic_charts(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare actor uuid := auth.uid(); result jsonb;
begin
  if actor is null or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  if not exists(select 1 from public.user_roles where org_id = p_org and user_id = actor and role_key = 'practitioner') then
    return '[]'::jsonb;
  end if;
  select coalesce(jsonb_agg(jsonb_build_object('id', id, 'hn', hn, 'access', access) order by hn), '[]'::jsonb) into result
  from (
    select rec.id, rec.hn, case when team.user_id is not null then 'care_team' else 'break_glass' end as access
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

-- One chart's notes, newest visit first, each with its full version history and attachment list.
create function public.list_clinic_visit_notes(p_org uuid, p_record uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare kind text; rec public.health_records; notes jsonb;
begin
  kind := private.clinic_note_gate(p_org, p_record, true);
  select * into rec from public.health_records where org_id = p_org and id = p_record;
  select coalesce(jsonb_agg(item order by visit_date desc, created_at desc, id), '[]'::jsonb) into notes from (
    select n.visit_date, n.created_at, n.id, jsonb_build_object(
      'id', n.id, 'visitDate', n.visit_date, 'encounterRef', n.encounter_ref, 'template', n.template, 'createdAt', n.created_at,
      'versions', (
        select jsonb_agg(jsonb_build_object(
          'version', v.version, 'subjective', v.subjective, 'objective', v.objective, 'assessment', v.assessment, 'plan', v.plan,
          'reason', v.amendment_reason, 'authorName', coalesce(p.full_name, ''), 'createdAt', v.created_at
        ) order by v.version desc)
        from public.clinic_visit_note_versions v
        left join public.profiles p on p.id = v.author_id
        where v.org_id = n.org_id and v.note_id = n.id
      ),
      'attachments', (
        select coalesce(jsonb_agg(jsonb_build_object(
          'id', a.id, 'filename', a.filename, 'size', a.size, 'contentType', a.content_type, 'createdAt', a.created_at
        ) order by a.created_at, a.id), '[]'::jsonb)
        from public.clinic_visit_note_attachments a
        where a.org_id = n.org_id and a.note_id = n.id
      )
    ) as item
    from public.clinic_visit_notes n
    where n.org_id = p_org and n.record_id = p_record
    order by n.visit_date desc, n.created_at desc, n.id
    limit 100
  ) listed;
  return jsonb_build_object(
    'chart', jsonb_build_object('id', rec.id, 'hn', rec.hn, 'displayName', rec.display_name, 'access', kind),
    'notes', notes
  );
end $$;

create function public.create_clinic_visit_note(
  p_org uuid, p_record uuid, p_visit_date date, p_encounter text, p_template text,
  p_subjective text, p_objective text, p_assessment text, p_plan text
) returns uuid language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); note uuid; encounter text := nullif(btrim(p_encounter), '');
begin
  perform private.clinic_note_gate(p_org, p_record, false);
  if p_visit_date is null or p_visit_date < date '1900-01-01' or p_visit_date > (now() at time zone 'Asia/Bangkok')::date then
    raise exception 'A visit date is required and cannot be in the future' using errcode = '22023';
  end if;
  if encounter is not null and encounter !~ '^[A-Za-z0-9][A-Za-z0-9-]{0,39}$' then
    raise exception 'Encounter reference is invalid' using errcode = '22023';
  end if;
  if p_template is null or p_template !~ '^[a-z][a-z_]{0,39}$' then
    raise exception 'A note template is required' using errcode = '22023';
  end if;
  perform private.clinic_note_sections(p_subjective, p_objective, p_assessment, p_plan);
  insert into public.clinic_visit_notes(org_id, record_id, visit_date, encounter_ref, template)
    values (p_org, p_record, p_visit_date, encounter, p_template) returning id into note;
  insert into public.clinic_visit_note_versions(org_id, note_id, version, subjective, objective, assessment, plan, author_id)
    values (p_org, note, 1, p_subjective, p_objective, p_assessment, p_plan, actor);
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, actor, 'clinic_visit_note', note, 'clinic_visit_note_created', 'Recorded a visit note',
      jsonb_build_object('noteId', note, 'recordId', p_record));
  return note;
end $$;

-- An amendment keeps every earlier version. Returns the new version number.
create function public.amend_clinic_visit_note(
  p_org uuid, p_note uuid, p_reason text, p_subjective text, p_objective text, p_assessment text, p_plan text
) returns integer language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); chart uuid; latest public.clinic_visit_note_versions; next_version integer;
begin
  if actor is null or not private.records_module(p_org) then
    raise exception 'Visit notes need a clinical role' using errcode = '42501';
  end if;
  -- The row lock orders concurrent amendments, so version numbers have no gaps or collisions.
  select record_id into chart from public.clinic_visit_notes where org_id = p_org and id = p_note for update;
  if not found then raise exception 'Visit note access denied' using errcode = '42501'; end if;
  perform private.clinic_note_gate(p_org, chart, false);
  if p_reason is null or length(btrim(p_reason)) not between 1 and 500 then
    raise exception 'An amendment needs a reason' using errcode = '22023';
  end if;
  perform private.clinic_note_sections(p_subjective, p_objective, p_assessment, p_plan);
  select * into latest from public.clinic_visit_note_versions
    where org_id = p_org and note_id = p_note order by version desc limit 1;
  if (latest.subjective, latest.objective, latest.assessment, latest.plan) = (p_subjective, p_objective, p_assessment, p_plan) then
    raise exception 'An amendment must change the note' using errcode = '22023';
  end if;
  next_version := latest.version + 1;
  insert into public.clinic_visit_note_versions(org_id, note_id, version, subjective, objective, assessment, plan, amendment_reason, author_id)
    values (p_org, p_note, next_version, p_subjective, p_objective, p_assessment, p_plan, btrim(p_reason), actor);
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, actor, 'clinic_visit_note', p_note, 'clinic_visit_note_amended', 'Amended a visit note',
      jsonb_build_object('noteId', p_note, 'recordId', chart, 'version', next_version));
  return next_version;
end $$;

-- Records a file the server has already stored at <org>/<note>/<id>.
create function public.add_clinic_note_attachment(
  p_org uuid, p_note uuid, p_id uuid, p_filename text, p_size bigint, p_content_type text
) returns uuid language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); chart uuid;
begin
  if actor is null or not private.records_module(p_org) then
    raise exception 'Visit notes need a clinical role' using errcode = '42501';
  end if;
  select record_id into chart from public.clinic_visit_notes where org_id = p_org and id = p_note for update;
  if not found then raise exception 'Visit note access denied' using errcode = '42501'; end if;
  perform private.clinic_note_gate(p_org, chart, false);
  if p_id is null or p_filename is null or length(btrim(p_filename)) not between 1 and 255 or p_filename ~ '[[:cntrl:]/\\]'
     or p_size is null or p_size not between 1 and 10485760
     or p_content_type is null or p_content_type not in ('application/pdf','image/jpeg','image/png','image/webp') then
    raise exception 'The attachment is invalid' using errcode = '22023';
  end if;
  if (select count(*) from public.clinic_visit_note_attachments where org_id = p_org and note_id = p_note) >= 20 then
    raise exception 'A visit note holds at most 20 attachments' using errcode = '22023';
  end if;
  insert into public.clinic_visit_note_attachments(org_id, id, note_id, path, filename, size, content_type, uploaded_by)
    values (p_org, p_id, p_note, p_org::text || '/' || p_note::text || '/' || p_id::text, btrim(p_filename), p_size, p_content_type, actor);
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, actor, 'clinic_visit_note', p_note, 'clinic_visit_note_file_attached', 'Attached a file to a visit note',
      jsonb_build_object('noteId', p_note, 'recordId', chart, 'attachmentId', p_id));
  return p_id;
end $$;

-- Authorizes one download and writes the access-log row for it.
create function public.read_clinic_note_attachment(p_org uuid, p_attachment uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare file public.clinic_visit_note_attachments; chart uuid;
begin
  if auth.uid() is null or not private.records_module(p_org) then
    raise exception 'Visit notes need a clinical role' using errcode = '42501';
  end if;
  select a.* into file from public.clinic_visit_note_attachments a where a.org_id = p_org and a.id = p_attachment;
  if not found then raise exception 'Visit note access denied' using errcode = '42501'; end if;
  select record_id into chart from public.clinic_visit_notes where org_id = p_org and id = file.note_id;
  perform private.clinic_note_gate(p_org, chart, true);
  return jsonb_build_object('id', file.id, 'noteId', file.note_id, 'path', file.path, 'filename', file.filename,
    'size', file.size, 'contentType', file.content_type);
end $$;

revoke all on function
  public.list_clinic_charts(uuid),
  public.list_clinic_visit_notes(uuid, uuid),
  public.create_clinic_visit_note(uuid, uuid, date, text, text, text, text, text, text),
  public.amend_clinic_visit_note(uuid, uuid, text, text, text, text, text),
  public.add_clinic_note_attachment(uuid, uuid, uuid, text, bigint, text),
  public.read_clinic_note_attachment(uuid, uuid)
from public, anon, service_role;
grant execute on function
  public.list_clinic_charts(uuid),
  public.list_clinic_visit_notes(uuid, uuid),
  public.create_clinic_visit_note(uuid, uuid, date, text, text, text, text, text, text),
  public.amend_clinic_visit_note(uuid, uuid, text, text, text, text, text),
  public.add_clinic_note_attachment(uuid, uuid, uuid, text, bigint, text),
  public.read_clinic_note_attachment(uuid, uuid)
to authenticated;

-- Activity rows for visit notes come only from the functions above.
create policy clinic_visit_note_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check (entity <> 'clinic_visit_note');

-- Private bucket for installs that keep files in object storage. A signed-in
-- practitioner may only add an object for a note they can write on. There is
-- no read or delete policy: the server reads the bytes after
-- read_clinic_note_attachment has authorized and logged the download, so a
-- file cannot be fetched or turned into a shareable link around the access log.
insert into storage.buckets (id, name, public, file_size_limit, allowed_mime_types)
values ('clinic-note-attachments', 'clinic-note-attachments', false, 10485760,
  array['application/pdf', 'image/jpeg', 'image/png', 'image/webp'])
on conflict (id) do nothing;

create function private.can_add_clinic_note_attachment(object_name text) returns boolean
language plpgsql security definer set search_path = '' as $$
declare parts text[] := string_to_array(object_name, '/'); chart uuid;
begin
  if array_length(parts, 1) is distinct from 3 or parts[3]::uuid is null then return false; end if;
  select record_id into chart from public.clinic_visit_notes where org_id = parts[1]::uuid and id = parts[2]::uuid;
  if chart is null then return false; end if;
  perform private.clinic_note_gate(parts[1]::uuid, chart, false);
  return true;
exception when invalid_text_representation or insufficient_privilege then
  return false;
end $$;
revoke all on function private.can_add_clinic_note_attachment(text) from public, anon, service_role;
grant execute on function private.can_add_clinic_note_attachment(text) to authenticated;

create policy clinic_note_attachments_storage_insert on storage.objects
  for insert to authenticated
  with check (bucket_id = 'clinic-note-attachments' and owner_id = (select auth.uid())::text
    and private.can_add_clinic_note_attachment(name));

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('clinic_visit_notes','org_id','internal','unverified',true),
  ('clinic_visit_notes','id','internal','unverified',true),
  ('clinic_visit_notes','record_id','personal','unverified',true),
  ('clinic_visit_notes','visit_date','health','unverified',true),
  ('clinic_visit_notes','encounter_ref','personal','unverified',true),
  ('clinic_visit_notes','template','internal','unverified',true),
  ('clinic_visit_notes','created_at','internal','unverified',true),
  ('clinic_visit_note_versions','org_id','internal','unverified',true),
  ('clinic_visit_note_versions','note_id','personal','unverified',true),
  ('clinic_visit_note_versions','version','internal','unverified',true),
  ('clinic_visit_note_versions','subjective','health','unverified',true),
  ('clinic_visit_note_versions','objective','health','unverified',true),
  ('clinic_visit_note_versions','assessment','health','unverified',true),
  ('clinic_visit_note_versions','plan','health','unverified',true),
  ('clinic_visit_note_versions','amendment_reason','health','unverified',true),
  ('clinic_visit_note_versions','author_id','personal','unverified',true),
  ('clinic_visit_note_versions','created_at','internal','unverified',true),
  ('clinic_visit_note_attachments','org_id','internal','unverified',true),
  ('clinic_visit_note_attachments','id','internal','unverified',true),
  ('clinic_visit_note_attachments','note_id','personal','unverified',true),
  ('clinic_visit_note_attachments','path','internal','unverified',true),
  ('clinic_visit_note_attachments','filename','health','unverified',true),
  ('clinic_visit_note_attachments','size','internal','unverified',true),
  ('clinic_visit_note_attachments','content_type','internal','unverified',true),
  ('clinic_visit_note_attachments','uploaded_by','personal','unverified',true),
  ('clinic_visit_note_attachments','created_at','internal','unverified',true);
