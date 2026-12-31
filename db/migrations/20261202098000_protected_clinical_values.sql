-- #349: field protection for the legacy clinical plaintext: the emergency chart's name (an
-- identity copy) and summary, every SOAP note version with its amendment reason, and note
-- attachments (file name and bytes). Same design as protected tax IDs (#257,
-- 20261202090000_protected_tax_ids.sql): the readable columns hold nothing, and the values live in
-- a server-only table, first as legacy plaintext and then as installation-key envelopes written by
-- the ERP server. This migration needs no key. Readers return the legacy value or the envelope,
-- which only the ERP server can decrypt. Clinic and Hospital (any profile with the Field
-- encryption control) encrypt every new write in the same request; other profiles, and every
-- value stored before this migration, wait for the owner-run `migrate_clinical` command.

create table public.protected_clinical_values (
  org_id uuid not null references public.organizations(id) on delete cascade,
  source text not null check (source in ('chart_name','chart_summary','note_version','attachment')),
  -- The chart (chart_name, chart_summary), note (note_version) or attachment.
  record_id uuid not null,
  version integer not null default 0,
  chart_id uuid not null,
  legacy jsonb check (legacy is null or (jsonb_typeof(legacy) = 'object' and octet_length(legacy::text) <= 100000)),
  ciphertext text check (ciphertext is null or (octet_length(ciphertext) <= 400000
    and ciphertext ~ '^p2\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$')),
  -- Attachment bytes.
  document text check (document is null or (octet_length(document) <= 14000000
    and document ~ '^p2\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$')),
  -- Keyed digest of an encrypted note version's sections, for the "an amendment must change the note" check.
  digest text check (digest is null or digest ~ '^[0-9a-f]{64}\.[0-9a-f]{64}$'),
  -- Plaintext attachment bytes may still be in the install's file store.
  stored_bytes boolean not null default false,
  erased_at timestamptz,
  updated_at timestamptz not null default now(),
  primary key (org_id, source, record_id, version),
  check ((source = 'note_version') = (version > 0)),
  check (stored_bytes = false or source = 'attachment'),
  constraint protected_clinical_values_state check (
    (erased_at is null and legacy is not null and ciphertext is null and document is null and digest is null)
    or (erased_at is null and legacy is null and ciphertext is not null and (document is not null) = (source = 'attachment')
      and (digest is not null) = (source = 'note_version'))
    or (erased_at is not null and legacy is null and ciphertext is null and document is null and digest is null))
);
create index protected_clinical_values_chart on public.protected_clinical_values(org_id, chart_id);
create index protected_clinical_values_pending on public.protected_clinical_values(org_id) where legacy is not null or stored_bytes;
alter table public.protected_clinical_values enable row level security;
revoke all on public.protected_clinical_values from public, anon, authenticated, service_role;
insert into private.guardrail_table_rules values
  ('public','protected_clinical_values','server_only','{}','{}','Protected clinical values: no direct API access; clinical commands, audited reads and service-only encryption');
create policy guardrail_session on public.protected_clinical_values as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.protected_clinical_values as restrictive for all to authenticated
  using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id));

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('protected_clinical_values','org_id','internal','metadata',false),
  ('protected_clinical_values','source','internal','metadata',false),
  ('protected_clinical_values','record_id','internal','metadata',false),
  ('protected_clinical_values','version','internal','metadata',false),
  ('protected_clinical_values','chart_id','personal','metadata',false),
  ('protected_clinical_values','legacy','health','unverified',true),
  ('protected_clinical_values','ciphertext','health','application_encrypted',false),
  ('protected_clinical_values','document','health','application_encrypted',false),
  ('protected_clinical_values','digest','health','metadata',false),
  ('protected_clinical_values','stored_bytes','internal','metadata',false),
  ('protected_clinical_values','erased_at','internal','metadata',false),
  ('protected_clinical_values','updated_at','internal','metadata',false);

-- Move existing plaintext to the server-only table before any reader changes.
insert into public.protected_clinical_values(org_id, source, record_id, chart_id, legacy)
  select org_id, 'chart_name', id, id, jsonb_build_object('displayName', display_name) from public.health_records
  union all
  select org_id, 'chart_summary', id, id, jsonb_build_object('summary', summary) from public.health_records;
insert into public.protected_clinical_values(org_id, source, record_id, version, chart_id, legacy)
  select v.org_id, 'note_version', v.note_id, v.version, n.record_id, jsonb_build_object('subjective', v.subjective,
    'objective', v.objective, 'assessment', v.assessment, 'plan', v.plan, 'reason', v.amendment_reason)
  from public.clinic_visit_note_versions v join public.clinic_visit_notes n on n.org_id = v.org_id and n.id = v.note_id;
insert into public.protected_clinical_values(org_id, source, record_id, chart_id, legacy, stored_bytes)
  select a.org_id, 'attachment', a.id, n.record_id, jsonb_build_object('filename', a.filename), true
  from public.clinic_visit_note_attachments a join public.clinic_visit_notes n on n.org_id = a.org_id and n.id = a.note_id;

alter table public.health_records alter column display_name drop not null, alter column summary drop not null;
alter table public.clinic_visit_note_versions drop constraint clinic_visit_note_versions_check,
  alter column subjective drop not null, alter column objective drop not null,
  alter column assessment drop not null, alter column plan drop not null;
alter table public.clinic_visit_note_attachments alter column filename drop not null;
-- Notes and attachment rows stay append-only for every other change.
alter table public.clinic_visit_note_versions disable trigger clinic_visit_note_versions_append_only;
alter table public.clinic_visit_note_attachments disable trigger clinic_visit_note_attachments_append_only;
update public.health_records set display_name = null, summary = null;
update public.clinic_visit_note_versions set subjective = null, objective = null, assessment = null, plan = null, amendment_reason = null;
update public.clinic_visit_note_attachments set filename = null;
alter table public.clinic_visit_note_versions enable trigger clinic_visit_note_versions_append_only;
alter table public.clinic_visit_note_attachments enable trigger clinic_visit_note_attachments_append_only;
alter table public.health_records add constraint health_records_protected check (display_name is null and summary is null);
alter table public.clinic_visit_note_versions add constraint clinic_visit_note_versions_protected
  check (subjective is null and objective is null and assessment is null and plan is null and amendment_reason is null);
alter table public.clinic_visit_note_attachments add constraint clinic_visit_note_attachments_protected check (filename is null);

-- Existing writers keep sending plaintext; it moves before the row is written.
create function private.capture_clinical_value() returns trigger
language plpgsql security definer set search_path='' as $$
declare chart uuid;
begin
  if tg_table_name = 'health_records' then
    insert into public.protected_clinical_values(org_id, source, record_id, chart_id, legacy) values
      (new.org_id, 'chart_name', new.id, new.id, jsonb_build_object('displayName', new.display_name)),
      (new.org_id, 'chart_summary', new.id, new.id, jsonb_build_object('summary', new.summary));
    new.display_name := null; new.summary := null;
    return new;
  end if;
  select record_id into chart from public.clinic_visit_notes where org_id = new.org_id and id = new.note_id;
  if tg_table_name = 'clinic_visit_note_versions' then
    insert into public.protected_clinical_values(org_id, source, record_id, version, chart_id, legacy)
      values (new.org_id, 'note_version', new.note_id, new.version, chart, jsonb_build_object('subjective', new.subjective,
        'objective', new.objective, 'assessment', new.assessment, 'plan', new.plan, 'reason', new.amendment_reason));
    new.subjective := null; new.objective := null; new.assessment := null; new.plan := null; new.amendment_reason := null;
  else
    insert into public.protected_clinical_values(org_id, source, record_id, chart_id, legacy, stored_bytes)
      values (new.org_id, 'attachment', new.id, chart, jsonb_build_object('filename', new.filename), true);
    new.filename := null;
  end if;
  return new;
end $$;
revoke all on function private.capture_clinical_value() from public, anon, authenticated, service_role;
create trigger capture_clinical_value before insert on public.health_records
  for each row execute function private.capture_clinical_value();
create trigger capture_clinical_value before insert on public.clinic_visit_note_versions
  for each row execute function private.capture_clinical_value();
create trigger capture_clinical_value before insert on public.clinic_visit_note_attachments
  for each row execute function private.capture_clinical_value();

-- A reader's view of one value: the legacy fields, the envelope under p_key, or {"erased": true}.
create function private.clinical_fields(p_org uuid, p_source text, p_record uuid, p_version integer, p_key text) returns jsonb
language sql stable security definer set search_path='' as $$
  select coalesce((select case when v.erased_at is not null then '{"erased":true}'::jsonb
      when v.legacy is not null then v.legacy else jsonb_build_object(p_key, v.ciphertext) end
    from public.protected_clinical_values v
    where v.org_id = p_org and v.source = p_source and v.record_id = p_record and v.version = p_version), '{}'::jsonb)
$$;
revoke all on function private.clinical_fields(uuid,text,uuid,integer,text) from public, anon, authenticated, service_role;

-- As in 20261115100000_break_glass.sql; the chart's name and summary come from the protected values.
create or replace function public.read_health_record(p_org uuid, p_record uuid) returns jsonb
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
  return jsonb_build_object('id', rec.id, 'hn', rec.hn, 'access', kind, 'grantId', grant_id, 'endsAt', ending)
    || private.clinical_fields(p_org, 'chart_name', rec.id, 0, 'nameCiphertext')
    || private.clinical_fields(p_org, 'chart_summary', rec.id, 0, 'summaryCiphertext');
end $$;

-- As in 20261115100000_break_glass.sql; reviewers see the chart name, never its summary.
create or replace function public.break_glass_queue(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare result jsonb;
begin
  if not private.is_org_staff(p_org) or not private.records_module(p_org) then
    raise exception 'Emergency records access is required' using errcode = '42501';
  end if;
  select coalesce(jsonb_agg(item order by review_due_at, created_at, id), '[]'::jsonb) into result from (
    select g.review_due_at, g.created_at, g.id,
      jsonb_build_object(
        'id', g.id, 'recordId', g.record_id, 'hn', g.hn,
        'granteeId', g.grantee_id, 'department', g.department, 'reasonCode', g.reason_code,
        'reason', g.reason, 'encounterRef', g.encounter_ref, 'startsAt', g.starts_at,
        'endsAt', g.ends_at, 'reviewDueAt', g.review_due_at, 'overdue', g.review_due_at <= now()
      ) || private.clinical_fields(g.org_id, 'chart_name', g.record_id, 0, 'nameCiphertext') as item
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

-- As in 20261123033100_clinic_note_completion.sql. Values come from the protected table; the
-- database search matches only values not yet encrypted, so the ERP server searches decrypted pages.
create or replace function public.list_clinic_visit_notes(p_org uuid, p_record uuid, p_offset integer, p_query text) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare kind text; rec public.health_records; notes jsonb; next_offset integer;
begin
  kind := private.clinic_note_gate(p_org, p_record, true);
  if p_offset is null or p_offset < 0 or p_query is null or length(p_query)>200 then raise exception 'Invalid note page' using errcode='22023'; end if;
  select * into rec from public.health_records where org_id = p_org and id = p_record;
  select coalesce(jsonb_agg(item order by visit_date desc, created_at desc, id), '[]'::jsonb) into notes from (
    select n.visit_date, n.created_at, n.id, jsonb_build_object(
      'id', n.id, 'appointmentId', n.appointment_id, 'visitDate', n.visit_date, 'encounterRef', n.encounter_ref, 'template', n.template, 'createdAt', n.created_at,
      'versions', (
        select jsonb_agg(jsonb_build_object('version', v.version, 'authorName', coalesce(p.full_name, ''), 'createdAt', v.created_at)
          || private.clinical_fields(v.org_id, 'note_version', v.note_id, v.version, 'ciphertext') order by v.version desc)
        from public.clinic_visit_note_versions v
        left join public.profiles p on p.id = v.author_id
        where v.org_id = n.org_id and v.note_id = n.id
      ),
      'attachments', (
        select coalesce(jsonb_agg(jsonb_build_object('id', a.id, 'size', a.size, 'contentType', a.content_type, 'createdAt', a.created_at)
          || private.clinical_fields(a.org_id, 'attachment', a.id, 0, 'ciphertext') order by a.created_at, a.id), '[]'::jsonb)
        from public.clinic_visit_note_attachments a
        where a.org_id = n.org_id and a.note_id = n.id
      )
    ) as item
    from public.clinic_visit_notes n
    where n.org_id = p_org and n.record_id = p_record and (btrim(p_query)=''
      or strpos(lower(concat_ws(' ',n.visit_date::text,n.encounter_ref)),lower(btrim(p_query)))>0
      or exists(select 1 from public.protected_clinical_values pv where pv.org_id=n.org_id and pv.source='note_version' and pv.record_id=n.id
        and strpos(lower(concat_ws(' ',pv.legacy->>'subjective',pv.legacy->>'objective',pv.legacy->>'assessment',pv.legacy->>'plan',pv.legacy->>'reason')),lower(btrim(p_query)))>0)
      or exists(select 1 from public.clinic_visit_note_attachments a
        join public.protected_clinical_values pv on pv.org_id=a.org_id and pv.source='attachment' and pv.record_id=a.id
        where a.org_id=n.org_id and a.note_id=n.id and strpos(lower(pv.legacy->>'filename'),lower(btrim(p_query)))>0))
    order by n.visit_date desc, n.created_at desc, n.id
    limit 101 offset p_offset
  ) listed;
  if jsonb_array_length(notes)>100 then
    notes:=notes-100; next_offset:=p_offset+100;
  end if;
  return jsonb_build_object(
    'chart', jsonb_build_object('id', rec.id, 'hn', rec.hn, 'access', kind)
      || private.clinical_fields(p_org, 'chart_name', rec.id, 0, 'nameCiphertext'),
    'notes', notes, 'nextOffset', next_offset
  );
end $$;

-- An amendment keeps every earlier version. The ERP server sends the keyed digest of the new
-- sections, which is compared with an encrypted latest version. Returns the new version number.
create function public.amend_clinic_visit_note(
  p_org uuid, p_note uuid, p_reason text, p_subjective text, p_objective text, p_assessment text, p_plan text, p_digest text
) returns integer language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); chart uuid; latest public.clinic_visit_note_versions; stored public.protected_clinical_values; next_version integer;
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
  select * into stored from public.protected_clinical_values
    where org_id = p_org and source = 'note_version' and record_id = p_note and version = latest.version;
  if (stored.legacy is not null and (stored.legacy->>'subjective', stored.legacy->>'objective', stored.legacy->>'assessment', stored.legacy->>'plan')
      = (p_subjective, p_objective, p_assessment, p_plan))
    or (stored.ciphertext is not null and stored.digest = p_digest) then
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
revoke all on function public.amend_clinic_visit_note(uuid,uuid,text,text,text,text,text,text) from public, anon, service_role;
grant execute on function public.amend_clinic_visit_note(uuid,uuid,text,text,text,text,text,text) to authenticated;

create or replace function public.amend_clinic_visit_note(
  p_org uuid, p_note uuid, p_reason text, p_subjective text, p_objective text, p_assessment text, p_plan text
) returns integer language sql security definer set search_path = '' as $$
  select public.amend_clinic_visit_note(p_org, p_note, p_reason, p_subjective, p_objective, p_assessment, p_plan, null::text);
$$;

-- As in 20261116152331_clinic_visit_notes.sql; an encrypted file's bytes come with the authorized read.
create or replace function public.read_clinic_note_attachment(p_org uuid, p_attachment uuid) returns jsonb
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
  return jsonb_build_object('id', file.id, 'noteId', file.note_id, 'chartId', chart, 'path', file.path,
      'size', file.size, 'contentType', file.content_type)
    || private.clinical_fields(p_org, 'attachment', file.id, 0, 'ciphertext')
    || coalesce((select jsonb_build_object('document', v.document) from public.protected_clinical_values v
      where v.org_id = p_org and v.source = 'attachment' and v.record_id = file.id and v.document is not null), '{}'::jsonb);
end $$;

-- Encryption of legacy values by the ERP server: the rows a write just captured (`p_refs`), or with
-- `p_refs` null the owner-run migration. Written rows are encrypted only in profiles with the Field
-- encryption control (Clinic and Hospital), so other profiles keep them until that migration.
create function public.clinical_protect_batch(p_org uuid, p_actor uuid, p_refs jsonb, p_limit integer default 10)
returns table(source text, record_id uuid, version integer, chart_id uuid, legacy jsonb, path text, size bigint, content_type text)
language plpgsql security definer set search_path='' as $$
#variable_conflict use_column
begin
  if current_setting('role', true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode = '42501'; end if;
  if p_limit is null or p_limit not between 1 and 50 then raise exception 'Invalid clinical batch' using errcode = '22023'; end if;
  perform 1 from public.memberships m where m.org_id = p_org and m.user_id = p_actor and m.deactivated_at is null
    and (p_refs is not null or m.role in ('owner', 'admin')) for share;
  if not found then raise exception 'Current workspace member required' using errcode = '42501'; end if;
  if p_refs is not null and (jsonb_typeof(p_refs) <> 'array' or jsonb_array_length(p_refs) > 50) then
    raise exception 'Invalid clinical batch' using errcode = '22023';
  end if;
  if p_refs is not null and not 'field_encryption' = any(public.business_type_controls(
    coalesce((select business_type from public.org_settings where org_id = p_org), 'general'))) then return; end if;
  return query select v.source, v.record_id, v.version, v.chart_id, v.legacy, a.path, a.size, a.content_type
    from public.protected_clinical_values v
    left join public.clinic_visit_note_attachments a on v.source = 'attachment' and a.org_id = v.org_id and a.id = v.record_id
    where v.org_id = p_org and v.legacy is not null and (p_refs is null or exists(select 1 from jsonb_array_elements(p_refs) r
      where r->>'source' = v.source and r->>'id' = v.record_id::text and coalesce(r->>'version', '0') = v.version::text))
    -- Attachments go last, so a missing file cannot hold back the other values.
    order by v.source = 'attachment', v.source, v.record_id, v.version limit p_limit;
end $$;

-- Compare-and-swap: only the exact legacy value the server encrypted and verified is replaced.
create function public.clinical_protect_commit(p_org uuid, p_actor uuid, p_source text, p_record uuid, p_version integer,
  p_previous jsonb, p_ciphertext text, p_document text, p_digest text)
returns boolean language plpgsql security definer set search_path='' as $$
declare changed integer;
begin
  if current_setting('role', true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode = '42501'; end if;
  perform 1 from public.memberships where org_id = p_org and user_id = p_actor and deactivated_at is null for share;
  if not found then raise exception 'Current workspace member required' using errcode = '42501'; end if;
  if p_source is null or p_previous is null or p_ciphertext is null
    or (p_document is not null) <> (p_source = 'attachment') or (p_digest is not null) <> (p_source = 'note_version') then
    raise exception 'Invalid protected clinical value' using errcode = '22023';
  end if;
  update public.protected_clinical_values set legacy = null, ciphertext = p_ciphertext, document = p_document, digest = p_digest, updated_at = now()
    where org_id = p_org and source = p_source and record_id = p_record and version = coalesce(p_version, 0)
      and legacy = p_previous and erased_at is null;
  get diagnostics changed = row_count;
  if changed = 0 then return false; end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, p_actor, 'clinical_value', p_record, 'encrypted', 'Encrypted a stored clinical value', jsonb_build_object('source', p_source));
  return true;
end $$;

-- Plaintext attachment bytes left in the file store after encryption or erasure. The server removes
-- them and then confirms; object storage must no longer hold the file.
create function public.clinical_pending_files(p_limit integer default 100, p_org uuid default null)
returns table(org_id uuid, id uuid, note_id uuid, path text, size bigint)
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role', true) is distinct from 'service_role' then raise exception 'Clinical file cleanup denied' using errcode = '42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid cleanup batch' using errcode = '22023'; end if;
  return query select a.org_id, a.id, a.note_id, a.path, a.size
    from public.protected_clinical_values v join public.clinic_visit_note_attachments a on a.org_id = v.org_id and a.id = v.record_id
    where v.source = 'attachment' and v.stored_bytes and v.legacy is null and (p_org is null or v.org_id = p_org)
    order by v.org_id, v.record_id limit p_limit;
end $$;

create function public.clinical_file_released(p_org uuid, p_id uuid) returns boolean
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role', true) is distinct from 'service_role' then raise exception 'Clinical file cleanup denied' using errcode = '42501'; end if;
  if exists(select 1 from storage.objects o join public.clinic_visit_note_attachments a on o.bucket_id = 'clinic-note-attachments' and o.name = a.path
    where a.org_id = p_org and a.id = p_id) then
    raise exception 'Clinical file cleanup is not confirmed' using errcode = '55000';
  end if;
  update public.protected_clinical_values set stored_bytes = false, updated_at = now()
    where org_id = p_org and source = 'attachment' and record_id = p_id and stored_bytes and legacy is null;
  return found;
end $$;
revoke all on function public.clinical_protect_batch(uuid,uuid,jsonb,integer), public.clinical_protect_commit(uuid,uuid,text,uuid,integer,jsonb,text,text,text),
  public.clinical_pending_files(integer,uuid), public.clinical_file_released(uuid,uuid) from public, anon, authenticated;
grant execute on function public.clinical_protect_batch(uuid,uuid,jsonb,integer), public.clinical_protect_commit(uuid,uuid,text,uuid,integer,jsonb,text,text,text),
  public.clinical_pending_files(integer,uuid), public.clinical_file_released(uuid,uuid) to service_role;

-- As in 20261202090000_protected_tax_ids.sql: clinical envelopes join the bounded key rotation,
-- and document envelopes keep their full 14,000,000-byte limit.
CREATE OR REPLACE FUNCTION public.privacy_rotation_commit(p_org uuid, p_actor uuid, p_item jsonb, p_ciphertext text, p_version text)
 RETURNS boolean
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare item record; changed integer;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin') and deactivated_at is null for share;
  if not found then raise exception 'Current workspace administrator required' using errcode='42501'; end if;
  if p_org is null or p_item is null or jsonb_typeof(p_item)<>'object' or octet_length(p_item::text)>14100000
    or p_version is null or p_version !~ '^[1-9][0-9]{0,3}$' or p_ciphertext is null
    or octet_length(p_ciphertext)>14000000 or p_ciphertext !~ '^p[12]\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
    or split_part(p_ciphertext,'.',2)<>p_version then
    raise exception 'Invalid rotated envelope' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  select * into item from private.privacy_encrypted_fields where org_id=p_org
    and source=p_item->>'source' and id=p_item->>'id' and subject_id::text=p_item->>'subject_id'
    and purpose=p_item->>'purpose' and classification=p_item->>'classification' and ciphertext=p_item->>'ciphertext';
  if item.id is null then return false; end if;
  if split_part(p_ciphertext,'.',1)<>split_part(item.ciphertext,'.',1)
    or (split_part(p_ciphertext,'.',1)='p1' and octet_length(p_ciphertext)>65536) then
    raise exception 'Envelope format must be preserved' using errcode='22023';
  end if;
  case item.source
  when 'vault' then
    update public.privacy_vault set ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and subject_id=item.subject_id and purpose=item.purpose and ciphertext=item.ciphertext;
  when 'clinic_profile' then
    update public.clinic_patients set profile_ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and id=item.subject_id and 'clinic_care.profile'=item.purpose and profile_ciphertext=item.ciphertext;
  when 'clinic_health' then
    update public.clinic_patients set health_ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and id=item.subject_id and 'clinic_care.health'=item.purpose and health_ciphertext=item.ciphertext;
  when 'fhir' then
    update public.clinic_fhir_resources set ciphertext=p_ciphertext where org_id=p_org and resource_id=item.id and patient_id=item.subject_id and 'clinic_fhir.'||resource_type=item.purpose and ciphertext=item.ciphertext;
  when 'employee_metadata' then
    update public.hr_employee_documents set metadata=p_ciphertext where org_id=p_org and id::text=item.id and employee_id=item.subject_id and 'employee_document_metadata'=item.purpose and metadata=item.ciphertext;
  when 'employee_document' then
    update public.hr_employee_documents set ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and employee_id=item.subject_id and 'employee_document'=item.purpose and ciphertext=item.ciphertext;
  when 'tax_id' then
    update public.protected_tax_ids set ciphertext=p_ciphertext where org_id=p_org and record_id=item.subject_id
      and record_id::text||case when record_year<>0 then ':'||record_year::text else '' end=item.id and 'tax_id.'||source=item.purpose and ciphertext=item.ciphertext;
  when 'ssf_number' then
    update public.hr_ssf_employees set ssf_ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and id=item.subject_id and item.purpose='hr_ssf.number' and ssf_ciphertext=item.ciphertext;
  when 'clinical' then
    update public.protected_clinical_values set ciphertext=p_ciphertext where org_id=p_org and chart_id=item.subject_id
      and record_id::text||case when version<>0 then ':'||version::text else '' end=item.id and 'clinical.'||source=item.purpose and ciphertext=item.ciphertext;
  when 'clinical_document' then
    update public.protected_clinical_values set document=p_ciphertext where org_id=p_org and chart_id=item.subject_id and source='attachment'
      and record_id::text=item.id and item.purpose='clinical.attachment_file' and document=item.ciphertext;
  else raise exception 'Unknown encrypted source' using errcode='22023';
  end case;
  get diagnostics changed=row_count;
  if changed=0 then return false; end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org,p_actor,'privacy_rotation','rotated','Re-encrypted installation payload',
      jsonb_build_object('source',item.source,'recordId',item.id,'fromVersion',split_part(item.ciphertext,'.',2),'toVersion',p_version));
  return true;
end $function$;

-- As in 20261202090000_protected_tax_ids.sql, plus protected clinical values and attachment bytes.
create or replace view private.privacy_encrypted_fields as
 SELECT 'vault'::text AS source,
    privacy_vault.org_id,
    (privacy_vault.id)::text AS id,
    privacy_vault.subject_id,
    privacy_vault.purpose,
    privacy_vault.classification,
    privacy_vault.ciphertext
   FROM public.privacy_vault
  WHERE (privacy_vault.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'clinic_profile'::text AS source,
    clinic_patients.org_id,
    (clinic_patients.id)::text AS id,
    clinic_patients.id AS subject_id,
    'clinic_care.profile'::text AS purpose,
    'health'::text AS classification,
    clinic_patients.profile_ciphertext AS ciphertext
   FROM public.clinic_patients
  WHERE (clinic_patients.profile_ciphertext IS NOT NULL)
UNION ALL
 SELECT 'clinic_health'::text AS source,
    clinic_patients.org_id,
    (clinic_patients.id)::text AS id,
    clinic_patients.id AS subject_id,
    'clinic_care.health'::text AS purpose,
    'health'::text AS classification,
    clinic_patients.health_ciphertext AS ciphertext
   FROM public.clinic_patients
  WHERE (clinic_patients.health_ciphertext IS NOT NULL)
UNION ALL
 SELECT 'fhir'::text AS source,
    clinic_fhir_resources.org_id,
    clinic_fhir_resources.resource_id AS id,
    clinic_fhir_resources.patient_id AS subject_id,
    ('clinic_fhir.'::text || clinic_fhir_resources.resource_type) AS purpose,
    'health'::text AS classification,
    clinic_fhir_resources.ciphertext
   FROM public.clinic_fhir_resources
  WHERE (clinic_fhir_resources.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'employee_metadata'::text AS source,
    hr_employee_documents.org_id,
    (hr_employee_documents.id)::text AS id,
    hr_employee_documents.employee_id AS subject_id,
    'employee_document_metadata'::text AS purpose,
    'sensitive'::text AS classification,
    hr_employee_documents.metadata AS ciphertext
   FROM public.hr_employee_documents
  WHERE (hr_employee_documents.metadata IS NOT NULL)
UNION ALL
 SELECT 'employee_document'::text AS source,
    hr_employee_documents.org_id,
    (hr_employee_documents.id)::text AS id,
    hr_employee_documents.employee_id AS subject_id,
    'employee_document'::text AS purpose,
    'sensitive'::text AS classification,
    hr_employee_documents.ciphertext
   FROM public.hr_employee_documents
  WHERE (hr_employee_documents.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'ssf_number'::text AS source,
    hr_ssf_employees.org_id,
    (hr_ssf_employees.id)::text AS id,
    hr_ssf_employees.id AS subject_id,
    'hr_ssf.number'::text AS purpose,
    'sensitive'::text AS classification,
    hr_ssf_employees.ssf_ciphertext AS ciphertext
   FROM public.hr_ssf_employees
  WHERE (hr_ssf_employees.ssf_ciphertext IS NOT NULL)
UNION ALL
 SELECT 'tax_id'::text AS source,
    protected_tax_ids.org_id,
    (protected_tax_ids.record_id)::text || CASE WHEN protected_tax_ids.record_year <> 0 THEN ':'::text || protected_tax_ids.record_year::text ELSE ''::text END AS id,
    protected_tax_ids.record_id AS subject_id,
    'tax_id.'::text || protected_tax_ids.source AS purpose,
    'sensitive'::text AS classification,
    protected_tax_ids.ciphertext
   FROM public.protected_tax_ids
  WHERE (protected_tax_ids.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'clinical'::text AS source,
    protected_clinical_values.org_id,
    (protected_clinical_values.record_id)::text || CASE WHEN protected_clinical_values.version <> 0 THEN ':'::text || protected_clinical_values.version::text ELSE ''::text END AS id,
    protected_clinical_values.chart_id AS subject_id,
    'clinical.'::text || protected_clinical_values.source AS purpose,
    'health'::text AS classification,
    protected_clinical_values.ciphertext
   FROM public.protected_clinical_values
  WHERE (protected_clinical_values.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'clinical_document'::text AS source,
    protected_clinical_values.org_id,
    (protected_clinical_values.record_id)::text AS id,
    protected_clinical_values.chart_id AS subject_id,
    'clinical.attachment_file'::text AS purpose,
    'health'::text AS classification,
    protected_clinical_values.document AS ciphertext
   FROM public.protected_clinical_values
  WHERE (protected_clinical_values.document IS NOT NULL);
