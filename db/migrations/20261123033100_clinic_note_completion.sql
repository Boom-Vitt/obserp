-- The source snapshot survives registry erasure without preventing that erasure.
alter table public.clinic_visit_notes
  add column appointment_id uuid,
  add column source_patient_id uuid,
  add constraint clinic_visit_notes_source_patient_check check((appointment_id is null)=(source_patient_id is null)),
  add constraint clinic_visit_notes_appointment_fkey foreign key (org_id, appointment_id)
    references public.clinic_appointments(org_id, id);
create index clinic_visit_notes_appointment_idx on public.clinic_visit_notes(org_id, appointment_id);
alter table public.clinic_visit_notes drop constraint clinic_visit_notes_template_check;
alter table public.clinic_visit_notes add constraint clinic_visit_notes_template_check
  check (template ~ '^[a-z][a-z_]{0,39}$' or template ~ '^workspace_[a-z][a-z0-9_]{0,29}$');

create table public.clinic_note_templates (
  org_id uuid not null references public.organizations(id) on delete cascade,
  key text not null check(key ~ '^workspace_[a-z][a-z0-9_]{0,29}$'),
  name_th text not null check(length(btrim(name_th)) between 1 and 100),
  name_en text not null check(length(btrim(name_en)) between 1 and 100),
  subjective text not null check(length(subjective)<=4000),
  objective text not null check(length(objective)<=4000),
  assessment text not null check(length(assessment)<=4000),
  plan text not null check(length(plan)<=4000),
  active boolean not null default true,
  updated_by uuid not null references auth.users(id),
  updated_at timestamptz not null default clock_timestamp(),
  primary key(org_id,key)
);
create index clinic_note_templates_updated_by_idx on public.clinic_note_templates(updated_by);
alter table public.clinic_note_templates enable row level security;
alter table public.clinic_note_templates force row level security;
revoke all on public.clinic_note_templates from public,anon,authenticated,service_role;
create policy clinic_note_templates_command_only on public.clinic_note_templates
  as restrictive for all to public using(false) with check(false);
create policy guardrail_session on public.clinic_note_templates as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));

create function public.list_clinic_note_templates(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare staff boolean := private.is_org_staff(p_org); result jsonb;
begin
  if not private.records_module(p_org) or (not staff and not exists(
    select 1 from public.user_roles where org_id=p_org and user_id=auth.uid() and role_key='practitioner'
  )) then raise exception 'Visit note template access denied' using errcode='42501'; end if;
  select coalesce(jsonb_agg(jsonb_build_object('key',key,'th',name_th,'en',name_en,
    'body',jsonb_build_object('subjective',subjective,'objective',objective,'assessment',assessment,'plan',plan),
    'active',active) order by key),'[]') into result from public.clinic_note_templates
    where org_id=p_org and (staff or active);
  return result;
end $$;

create function public.save_clinic_note_template(p_org uuid,p_key text,p_th text,p_en text,p_body jsonb,p_active boolean)
returns text language plpgsql security definer set search_path='' as $$
begin
  if not private.records_module(p_org) or not private.is_org_staff(p_org) then
    raise exception 'Template administration denied' using errcode='42501';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  if not private.records_module(p_org) or not private.is_org_staff(p_org) then
    raise exception 'Template administration denied' using errcode='42501';
  end if;
  if p_key is null or p_key !~ '^workspace_[a-z][a-z0-9_]{0,29}$' or p_th is null or p_en is null
    or length(btrim(p_th)) not between 1 and 100 or length(btrim(p_en)) not between 1 and 100
    or p_active is null or p_body is null or jsonb_typeof(p_body)<>'object'
    or octet_length(p_body::text)>100000
    or (select count(*) from jsonb_object_keys(p_body))<>4
    or exists(select 1 from jsonb_each(p_body) e where e.key not in ('subjective','objective','assessment','plan')
      or jsonb_typeof(e.value)<>'string')
    or greatest(length(p_body->>'subjective'),length(p_body->>'objective'),length(p_body->>'assessment'),length(p_body->>'plan'))>4000 then
    raise exception 'Invalid note template' using errcode='22023';
  end if;
  if not exists(select 1 from public.clinic_note_templates where org_id=p_org and key=p_key)
    and (select count(*) from public.clinic_note_templates where org_id=p_org)>=100 then
    raise exception 'At most 100 workspace note templates' using errcode='22023';
  end if;
  insert into public.clinic_note_templates(org_id,key,name_th,name_en,subjective,objective,assessment,plan,active,updated_by)
    values(p_org,p_key,btrim(p_th),btrim(p_en),p_body->>'subjective',p_body->>'objective',p_body->>'assessment',p_body->>'plan',p_active,auth.uid())
    on conflict(org_id,key) do update set name_th=excluded.name_th,name_en=excluded.name_en,
      subjective=excluded.subjective,objective=excluded.objective,assessment=excluded.assessment,plan=excluded.plan,
      active=excluded.active,updated_by=excluded.updated_by,updated_at=clock_timestamp();
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org,auth.uid(),'clinic_note_template','template_saved','Saved a workspace note template',jsonb_build_object('key',p_key,'active',p_active));
  return p_key;
end $$;

create function public.list_clinic_note_appointments(p_org uuid,p_record uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb;
begin
  perform private.clinic_note_gate(p_org,p_record,false);
  if not private.clinic_appointments_module(p_org) then return '[]'; end if;
  select coalesce(jsonb_agg(jsonb_build_object('id',a.id,'startsAt',a.starts_at,'endsAt',a.ends_at,'status',a.status)
    order by a.starts_at desc,a.id),'[]') into result
    from public.clinic_appointments a join public.clinic_fhir_links l on l.org_id=a.org_id and l.client_id=a.client_id
    where l.org_id=p_org and l.record_id=p_record and a.status in ('booked','completed')
      and (a.starts_at at time zone 'Asia/Bangkok')::date<=(now() at time zone 'Asia/Bangkok')::date;
  return result;
end $$;

create function public.create_clinic_visit_note(
  p_org uuid,p_record uuid,p_visit_date date,p_encounter text,p_template text,
  p_subjective text,p_objective text,p_assessment text,p_plan text,p_appointment uuid
) returns uuid language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); note uuid; source_patient uuid; encounter text:=nullif(btrim(p_encounter),'');
begin
  perform private.clinic_note_gate(p_org,p_record,false);
  if p_visit_date is null or p_visit_date<date '1900-01-01' or p_visit_date>(now() at time zone 'Asia/Bangkok')::date then
    raise exception 'A visit date is required and cannot be in the future' using errcode='22023';
  end if;
  if encounter is not null and encounter !~ '^[A-Za-z0-9][A-Za-z0-9-]{0,39}$' then
    raise exception 'Encounter reference is invalid' using errcode='22023';
  end if;
  if p_template is null or (p_template not in ('blank','general','follow_up','procedure') and not exists(
    select 1 from public.clinic_note_templates where org_id=p_org and key=p_template and active
  )) then raise exception 'A note template is required' using errcode='22023'; end if;
  if p_appointment is not null then
    -- The same row locks order linking against a concurrent appointment or source-link change.
    select patient_id into source_patient from public.clinic_fhir_links where org_id=p_org and record_id=p_record for share;
    if not found then raise exception 'Appointment does not match this chart and visit' using errcode='22023'; end if;
    perform 1 from public.clinic_appointments where org_id=p_org and id=p_appointment for share;
    if not private.clinic_appointments_module(p_org) or not exists(
      select 1 from public.clinic_appointments a join public.clinic_fhir_links l on l.org_id=a.org_id and l.client_id=a.client_id
      where a.org_id=p_org and a.id=p_appointment and l.record_id=p_record
        and a.status in ('booked','completed') and (a.starts_at at time zone 'Asia/Bangkok')::date=p_visit_date
    ) then raise exception 'Appointment does not match this chart and visit' using errcode='22023'; end if;
  end if;
  perform private.clinic_note_sections(p_subjective,p_objective,p_assessment,p_plan);
  insert into public.clinic_visit_notes(org_id,record_id,visit_date,encounter_ref,template,appointment_id,source_patient_id)
    values(p_org,p_record,p_visit_date,encounter,p_template,p_appointment,source_patient) returning id into note;
  insert into public.clinic_visit_note_versions(org_id,note_id,version,subjective,objective,assessment,plan,author_id)
    values(p_org,note,1,p_subjective,p_objective,p_assessment,p_plan,actor);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,actor,'clinic_visit_note',note,'clinic_visit_note_created','Recorded a visit note',
      jsonb_build_object('noteId',note,'recordId',p_record,'appointmentId',p_appointment));
  return note;
end $$;

create or replace function public.create_clinic_visit_note(
  p_org uuid,p_record uuid,p_visit_date date,p_encounter text,p_template text,
  p_subjective text,p_objective text,p_assessment text,p_plan text
) returns uuid language sql security definer set search_path='' as $$
  select public.create_clinic_visit_note(p_org,p_record,p_visit_date,p_encounter,p_template,p_subjective,p_objective,p_assessment,p_plan,null);
$$;

create function private.keep_clinic_note_identity() returns trigger
language plpgsql set search_path='' as $$
begin
  if tg_table_name='clinic_fhir_links' then
    if tg_op='INSERT' then
      -- ON CONFLICT merges omitted fields later; hold the existing row until its UPDATE guard runs.
      perform 1 from public.clinic_fhir_links where org_id=new.org_id and patient_id=new.patient_id for update;
      if found then return new; end if;
    end if;
    if exists(select 1 from public.clinic_visit_notes n join public.clinic_appointments a on a.org_id=n.org_id and a.id=n.appointment_id
      where n.org_id=new.org_id and (
        (n.record_id=new.record_id and (n.source_patient_id is distinct from new.patient_id or a.client_id is distinct from new.client_id))
        or (a.client_id=new.client_id and n.source_patient_id is distinct from new.patient_id))) then
      raise exception 'A linked note keeps its patient identity' using errcode='22023';
    end if;
    if tg_op='UPDATE' and (new.record_id,new.client_id,new.patient_id) is distinct from (old.record_id,old.client_id,old.patient_id) and exists(
      select 1 from public.clinic_visit_notes where org_id=old.org_id and record_id=old.record_id and appointment_id is not null
    ) then raise exception 'A linked note keeps its patient identity' using errcode='22023'; end if;
  elsif (new.client_id is distinct from old.client_id
    or (new.starts_at at time zone 'Asia/Bangkok')::date is distinct from (old.starts_at at time zone 'Asia/Bangkok')::date) and exists(
    select 1 from public.clinic_visit_notes where org_id=old.org_id and appointment_id=old.id
  ) then raise exception 'A linked note keeps its patient identity' using errcode='22023'; end if;
  return new;
end $$;
revoke all on function private.keep_clinic_note_identity() from public,anon,authenticated,service_role;
create trigger clinic_note_source_identity before insert or update on public.clinic_fhir_links
  for each row execute function private.keep_clinic_note_identity();
create trigger clinic_note_appointment_identity before update on public.clinic_appointments
  for each row execute function private.keep_clinic_note_identity();

create table private.clinic_native_attachment_proofs (
  org_id uuid not null,
  note_id uuid not null,
  id uuid not null,
  actor_id uuid not null references auth.users(id),
  size bigint not null check(size between 1 and 10485760),
  content_type text not null check(content_type in ('application/pdf','image/jpeg','image/png','image/webp')),
  created_at timestamptz not null default clock_timestamp(),
  primary key(org_id,id),
  foreign key(org_id,note_id) references public.clinic_visit_notes(org_id,id)
);
create index clinic_native_attachment_proofs_note_idx on private.clinic_native_attachment_proofs(org_id,note_id);
create index clinic_native_attachment_proofs_actor_idx on private.clinic_native_attachment_proofs(actor_id);
alter table private.clinic_native_attachment_proofs enable row level security;
alter table private.clinic_native_attachment_proofs force row level security;
revoke all on private.clinic_native_attachment_proofs from public,anon,authenticated,service_role;

create function public.attest_clinic_native_attachment(
  p_org uuid,p_note uuid,p_id uuid,p_actor uuid,p_size bigint,p_content_type text,p_present boolean
) returns void language plpgsql security definer set search_path='' as $$
begin
  if p_present is null then raise exception 'Invalid publication proof' using errcode='22023'; end if;
  if p_present then
    insert into private.clinic_native_attachment_proofs(org_id,note_id,id,actor_id,size,content_type)
      values(p_org,p_note,p_id,p_actor,p_size,p_content_type);
  else
    delete from private.clinic_native_attachment_proofs
      where org_id=p_org and note_id=p_note and id=p_id and actor_id=p_actor;
  end if;
end $$;
revoke all on function public.attest_clinic_native_attachment(uuid,uuid,uuid,uuid,bigint,text,boolean) from public,anon,authenticated;
grant execute on function public.attest_clinic_native_attachment(uuid,uuid,uuid,uuid,bigint,text,boolean) to service_role;

revoke all on function
  public.list_clinic_note_templates(uuid),public.save_clinic_note_template(uuid,text,text,text,jsonb,boolean),
  public.list_clinic_note_appointments(uuid,uuid),
  public.create_clinic_visit_note(uuid,uuid,date,text,text,text,text,text,text,uuid)
from public,anon,service_role;
grant execute on function
  public.list_clinic_note_templates(uuid),public.save_clinic_note_template(uuid,text,text,text,jsonb,boolean),
  public.list_clinic_note_appointments(uuid,uuid),
  public.create_clinic_visit_note(uuid,uuid,date,text,text,text,text,text,text,uuid)
to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'clinic_note_templates',a.attname,
  case when a.attname in ('subjective','objective','assessment','plan') then 'health'
    when a.attname='updated_by' then 'personal' else 'internal' end,'unverified',true
from pg_catalog.pg_attribute a where a.attrelid='public.clinic_note_templates'::regclass and a.attnum>0 and not a.attisdropped;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('clinic_visit_notes','appointment_id','health','unverified',true),
    ('clinic_visit_notes','source_patient_id','health','unverified',true);
insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason)
  values('public','clinic_note_templates','server_only','{}','{}','Workspace note templates are available only through authorized clinical commands');

create function public.list_clinic_visit_notes(p_org uuid, p_record uuid, p_offset integer, p_query text) returns jsonb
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
    where n.org_id = p_org and n.record_id = p_record and (btrim(p_query)=''
      or strpos(lower(concat_ws(' ',n.visit_date::text,n.encounter_ref)),lower(btrim(p_query)))>0
      or exists(select 1 from public.clinic_visit_note_versions v where v.org_id=n.org_id and v.note_id=n.id
        and strpos(lower(concat_ws(' ',v.subjective,v.objective,v.assessment,v.plan,v.amendment_reason)),lower(btrim(p_query)))>0)
      or exists(select 1 from public.clinic_visit_note_attachments a where a.org_id=n.org_id and a.note_id=n.id
        and strpos(lower(a.filename),lower(btrim(p_query)))>0))
    order by n.visit_date desc, n.created_at desc, n.id
    limit 101 offset p_offset
  ) listed;
  if jsonb_array_length(notes)>100 then
    notes:=notes-100; next_offset:=p_offset+100;
  end if;
  return jsonb_build_object(
    'chart', jsonb_build_object('id', rec.id, 'hn', rec.hn, 'displayName', rec.display_name, 'access', kind),
    'notes', notes, 'nextOffset', next_offset
  );
end $$;

create or replace function public.list_clinic_visit_notes(p_org uuid,p_record uuid) returns jsonb
language sql security definer set search_path='' as $$
  select public.list_clinic_visit_notes(p_org,p_record,0,'');
$$;
create function public.list_clinic_visit_notes(p_org uuid,p_record uuid,p_offset integer) returns jsonb
language sql security definer set search_path='' as $$
  select public.list_clinic_visit_notes(p_org,p_record,p_offset,'');
$$;
revoke all on function public.list_clinic_visit_notes(uuid,uuid,integer),public.list_clinic_visit_notes(uuid,uuid,integer,text) from public,anon,service_role;
grant execute on function public.list_clinic_visit_notes(uuid,uuid,integer),public.list_clinic_visit_notes(uuid,uuid,integer,text) to authenticated;

create or replace function public.add_clinic_note_attachment(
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
  if not exists(
    select 1 from storage.objects where bucket_id='clinic-note-attachments'
      and name=p_org::text || '/' || p_note::text || '/' || p_id::text and owner_id=actor::text
      and metadata->>'mimetype'=p_content_type and metadata->>'size'=p_size::text
  ) then
    delete from private.clinic_native_attachment_proofs
      where org_id=p_org and note_id=p_note and id=p_id and actor_id=actor and size=p_size and content_type=p_content_type
        and created_at>clock_timestamp()-interval '10 minutes';
    if not found then raise exception 'The stored attachment is missing or does not match' using errcode='22023'; end if;
  end if;
  insert into public.clinic_visit_note_attachments(org_id, id, note_id, path, filename, size, content_type, uploaded_by)
    values (p_org, p_id, p_note, p_org::text || '/' || p_note::text || '/' || p_id::text, btrim(p_filename), p_size, p_content_type, actor);
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, actor, 'clinic_visit_note', p_note, 'clinic_visit_note_file_attached', 'Attached a file to a visit note',
      jsonb_build_object('noteId', p_note, 'recordId', chart, 'attachmentId', p_id));
  return p_id;
end $$;
