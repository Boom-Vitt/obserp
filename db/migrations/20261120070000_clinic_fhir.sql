-- FHIR storage stays behind the same consent and retention gate as the registry.
create table public.clinic_fhir_permissions (
  org_id uuid not null,
  user_id uuid not null,
  can_export boolean not null default false,
  can_import boolean not null default false,
  primary key(org_id,user_id),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create table public.clinic_fhir_resources (
  org_id uuid not null,
  patient_id uuid not null,
  resource_type text not null check(resource_type in ('Patient','Practitioner','Organization','Encounter','Observation','Condition','AllergyIntolerance','MedicationStatement','Appointment')),
  resource_id text not null check(resource_id ~ '^[A-Za-z0-9.-]{1,64}$' and resource_id not like 'native-%'),
  ciphertext text not null check(octet_length(ciphertext)<=65536 and ciphertext ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'),
  search_date timestamptz check(search_date is null or isfinite(search_date)),
  updated_at timestamptz not null default clock_timestamp(),
  primary key(org_id,patient_id,resource_type,resource_id),
  foreign key(org_id,patient_id) references public.clinic_patients(org_id,id) on delete cascade,
  check(resource_type<>'Patient' or resource_id=patient_id::text)
);
create table public.clinic_fhir_imports (
  org_id uuid not null,
  actor_id uuid not null,
  patient_id uuid not null,
  key_hash text not null check(key_hash ~ '^[a-f0-9]{64}$'),
  body_hash text not null check(body_hash ~ '^[a-f0-9]{64}$'),
  resource_count integer not null check(resource_count between 1 and 100),
  created_at timestamptz not null default clock_timestamp(),
  primary key(org_id,actor_id,patient_id,key_hash),
  foreign key(org_id,actor_id) references public.memberships(org_id,user_id) on delete cascade,
  foreign key(org_id,patient_id) references public.clinic_patients(org_id,id) on delete cascade
);
create index clinic_fhir_imports_patient_idx on public.clinic_fhir_imports(org_id,patient_id);
create table public.clinic_fhir_links (
  org_id uuid not null,
  patient_id uuid not null,
  record_id uuid,
  client_id uuid,
  primary key(org_id,patient_id),
  unique(org_id,record_id),
  unique(org_id,client_id),
  foreign key(org_id,patient_id) references public.clinic_patients(org_id,id) on delete cascade,
  foreign key(org_id,record_id) references public.health_records(org_id,id),
  foreign key(org_id,client_id) references public.clients(org_id,id)
);
do $$ declare t text; begin
  foreach t in array array['clinic_fhir_permissions','clinic_fhir_resources','clinic_fhir_imports','clinic_fhir_links'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('create policy %I on public.%I as restrictive for all to public using(false) with check(false)',t||'_command_only',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
  end loop;
end $$;

create function public.set_clinic_fhir_permissions(p_org uuid,p_user uuid,p_export boolean,p_import boolean)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'FHIR permission administration denied' using errcode='42501'; end if;
  perform 1 from public.memberships where org_id=p_org order by id for update;
  perform 1 from public.organizations where id=p_org for update;
  if not private.is_org_staff(p_org) then raise exception 'FHIR permission administration denied' using errcode='42501'; end if;
  if p_export is null or p_import is null or not exists(select 1 from public.memberships where org_id=p_org and user_id=p_user) then
    raise exception 'Invalid FHIR permission assignment' using errcode='22023';
  end if;
  insert into public.clinic_fhir_permissions(org_id,user_id,can_export,can_import) values(p_org,p_user,p_export,p_import)
    on conflict(org_id,user_id) do update set can_export=excluded.can_export,can_import=excluded.can_import;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'clinic_fhir_permission',p_user,'permissions_changed','FHIR permissions changed',jsonb_build_object('export',p_export,'import',p_import));
  perform private.log_security_event(p_org,'role','fhir_permissions_changed','success',auth.uid(),'user',p_user::text,
    jsonb_build_object('export',p_export,'import',p_import),null,null);
end $$;
revoke all on function public.set_clinic_fhir_permissions(uuid,uuid,boolean,boolean) from public,anon,service_role;
grant execute on function public.set_clinic_fhir_permissions(uuid,uuid,boolean,boolean) to authenticated;

create function public.clinic_fhir_command(p_org uuid,p_patient uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  patient jsonb; result jsonb; resources jsonb; practitioners jsonb; notes jsonb:='[]'; appointments jsonb:='[]';
  links public.clinic_fhir_links; previous public.clinic_fhir_imports; item jsonb; count_resources integer;
  created timestamptz; changed timestamptz; replayed boolean:=false;
begin
  if not private.is_org_member(p_org) then raise exception 'FHIR access denied' using errcode='42501'; end if;
  if p_command is null or p_command not in ('read','import_context','import','link') or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>7000000 then
    raise exception 'Invalid FHIR command' using errcode='22023';
  end if;
  perform 1 from public.memberships where org_id=p_org and user_id=auth.uid() for share;
  perform 1 from public.organizations where id=p_org for update;
  if not private.is_org_member(p_org) or not exists(select 1 from public.user_roles where org_id=p_org and user_id=auth.uid() and role_key='practitioner')
    or not exists(select 1 from public.clinic_fhir_permissions where org_id=p_org and user_id=auth.uid()
      and case when p_command='read' then can_export else can_import end) then
    raise exception 'FHIR permission required' using errcode='42501';
  end if;
  patient:=public.clinic_patient_command(p_org,'read',jsonb_build_object('id',p_patient));
  select created_at into created from public.clinic_patients where org_id=p_org and id=p_patient;
  select greatest(created,coalesce(max(updated_at),created)) into changed from public.clinic_fhir_resources
    where org_id=p_org and patient_id=p_patient and resource_type='Patient';
  if p_command='read' then
    if p_data<>'{}'::jsonb then raise exception 'Invalid FHIR read command' using errcode='22023'; end if;
    if (select count(*) from public.clinic_fhir_resources where org_id=p_org and patient_id=p_patient)>500
      or (select count(*) from public.user_roles where org_id=p_org and role_key='practitioner')>500 then
      raise exception 'FHIR export exceeds the patient resource limit' using errcode='54000';
    end if;
    select coalesce(jsonb_agg(jsonb_build_object('type',resource_type,'id',resource_id,'ciphertext',ciphertext,'date',search_date)
      order by resource_type,resource_id),'[]') into resources from public.clinic_fhir_resources where org_id=p_org and patient_id=p_patient;
    select coalesce(jsonb_agg(jsonb_build_object('id',ur.user_id,'name',nullif(p.full_name,'')) order by ur.user_id),'[]') into practitioners
      from public.user_roles ur join public.memberships m on m.org_id=ur.org_id and m.user_id=ur.user_id
      left join public.profiles p on p.id=ur.user_id where ur.org_id=p_org and ur.role_key='practitioner' and m.deactivated_at is null;
    select * into links from public.clinic_fhir_links where org_id=p_org and patient_id=p_patient;
    if links.record_id is not null then
      perform private.clinic_note_gate(p_org,links.record_id,true);
      if (select count(*) from public.clinic_visit_notes where org_id=p_org and record_id=links.record_id)>500 then
        raise exception 'FHIR export exceeds the patient resource limit' using errcode='54000';
      end if;
      select coalesce(jsonb_agg(jsonb_build_object('id',n.id,'visitDate',n.visit_date,'createdAt',n.created_at,'authorId',
        case when exists(select 1 from public.user_roles ur join public.memberships m on m.org_id=ur.org_id and m.user_id=ur.user_id
          where ur.org_id=p_org and ur.user_id=v.author_id and ur.role_key='practitioner' and m.deactivated_at is null) then v.author_id else null end) order by n.id),'[]')
        into notes from public.clinic_visit_notes n join public.clinic_visit_note_versions v on v.org_id=n.org_id and v.note_id=n.id and v.version=1
        where n.org_id=p_org and n.record_id=links.record_id;
    end if;
    if links.client_id is not null then
      if not private.clinic_appointments_module(p_org) then raise exception 'Appointment access denied' using errcode='42501'; end if;
      if (select count(*) from public.clinic_appointments where org_id=p_org and client_id=links.client_id)>500 then
        raise exception 'FHIR export exceeds the patient resource limit' using errcode='54000';
      end if;
      select coalesce(jsonb_agg(jsonb_build_object('id',a.id,'practitionerId',a.practitioner_id,'status',a.status,
        'startsAt',a.starts_at,'endsAt',a.ends_at,'updatedAt',a.updated_at) order by a.id),'[]') into appointments
        from public.clinic_appointments a where a.org_id=p_org and a.client_id=links.client_id;
    end if;
    result:=jsonb_build_object('patient',patient,'createdAt',created,'updatedAt',changed,'resources',resources,
      'organization',(select jsonb_build_object('id',id,'name',name) from public.organizations where id=p_org),
      'practitioners',practitioners,'sources',jsonb_build_object('notes',notes,'appointments',appointments));
    count_resources:=jsonb_array_length(resources)+jsonb_array_length(notes)+jsonb_array_length(appointments)+jsonb_array_length(practitioners)+2;
  elsif p_command='import_context' then
    if p_data<>'{}'::jsonb then raise exception 'Invalid FHIR context command' using errcode='22023'; end if;
    result:=jsonb_build_object('patient',patient,'createdAt',created,'updatedAt',changed); count_resources:=1;
  elsif p_command='link' then
    if exists(select 1 from jsonb_object_keys(p_data) k where k not in ('recordId','clientId')) or p_data='{}'::jsonb then
      raise exception 'Invalid FHIR source link' using errcode='22023';
    end if;
    if p_data->>'recordId' is not null then perform private.clinic_note_gate(p_org,(p_data->>'recordId')::uuid,true); end if;
    if p_data->>'clientId' is not null and (not private.clinic_appointments_module(p_org)
      or not exists(select 1 from public.clients where org_id=p_org and id=(p_data->>'clientId')::uuid)) then
      raise exception 'Appointment access denied' using errcode='42501';
    end if;
    insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id)
      values(p_org,p_patient,(p_data->>'recordId')::uuid,(p_data->>'clientId')::uuid)
      on conflict(org_id,patient_id) do update set
        record_id=case when p_data ? 'recordId' then excluded.record_id else clinic_fhir_links.record_id end,
        client_id=case when p_data ? 'clientId' then excluded.client_id else clinic_fhir_links.client_id end;
    result:='{"linked":true}'::jsonb; count_resources:=1;
  else
    if exists(select 1 from jsonb_object_keys(p_data) k where k not in ('keyHash','bodyHash','resources','profileCiphertext'))
      or coalesce(p_data->>'keyHash','') !~ '^[a-f0-9]{64}$' or coalesce(p_data->>'bodyHash','') !~ '^[a-f0-9]{64}$'
      or jsonb_typeof(p_data->'resources') is distinct from 'array' then
      raise exception 'Invalid FHIR import' using errcode='22023';
    end if;
    count_resources:=jsonb_array_length(p_data->'resources');
    if count_resources not between 1 and 100 then raise exception 'Invalid FHIR import size' using errcode='22023'; end if;
    select * into previous from public.clinic_fhir_imports where org_id=p_org and actor_id=auth.uid() and patient_id=p_patient and key_hash=p_data->>'keyHash';
    if previous.key_hash is not null then
      if previous.body_hash<>p_data->>'bodyHash' then raise exception 'FHIR idempotency key conflict' using errcode='23505'; end if;
      count_resources:=previous.resource_count; replayed:=true;
    else
      if exists(select 1 from jsonb_array_elements(p_data->'resources') r group by r->>'type',r->>'id' having count(*)>1) then
        raise exception 'Duplicate FHIR identity' using errcode='22023';
      end if;
      for item in select value from jsonb_array_elements(p_data->'resources') loop
        if jsonb_typeof(item)<>'object' or exists(select 1 from jsonb_object_keys(item) k where k not in ('type','id','ciphertext','date'))
          or item->>'type' is null or item->>'id' is null or item->>'ciphertext' is null or not item ? 'date'
          or jsonb_typeof(item->'date') not in ('string','null') then
          raise exception 'Invalid FHIR import resource' using errcode='22023';
        end if;
        insert into public.clinic_fhir_resources(org_id,patient_id,resource_type,resource_id,ciphertext,search_date)
          values(p_org,p_patient,item->>'type',item->>'id',item->>'ciphertext',(item->>'date')::timestamptz)
          on conflict(org_id,patient_id,resource_type,resource_id) do update
            set ciphertext=excluded.ciphertext,search_date=excluded.search_date,updated_at=clock_timestamp();
      end loop;
      if (select count(*) from public.clinic_fhir_resources where org_id=p_org and patient_id=p_patient)>500 then
        raise exception 'FHIR patient resource limit exceeded' using errcode='54000';
      end if;
      if p_data ? 'profileCiphertext' then
        if p_data->>'profileCiphertext' is null or not exists(select 1 from jsonb_array_elements(p_data->'resources') r where r->>'type'='Patient' and r->>'id'=p_patient::text) then
          raise exception 'Patient resource required for profile update' using errcode='22023';
        end if;
        update public.clinic_patients set profile_ciphertext=p_data->>'profileCiphertext' where org_id=p_org and id=p_patient;
      end if;
      insert into public.clinic_fhir_imports(org_id,actor_id,patient_id,key_hash,body_hash,resource_count)
        values(p_org,auth.uid(),p_patient,p_data->>'keyHash',p_data->>'bodyHash',count_resources);
    end if;
    result:=jsonb_build_object('replayed',replayed,'count',count_resources);
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'clinic_fhir',p_patient,p_command,'FHIR interoperability command',
      jsonb_build_object('health_access',true,'count',count_resources,'replayed',replayed));
  perform private.log_security_event(p_org,'data_access',case when p_command='read' then 'fhir_export' else 'fhir_'||p_command end,
    'success',auth.uid(),'clinic_patient',p_patient::text,jsonb_build_object('records',count_resources,'health_access',true,'replayed',replayed),null,null);
  return result;
exception when invalid_text_representation or invalid_datetime_format or datetime_field_overflow or numeric_value_out_of_range then
  raise exception 'Invalid FHIR command value' using errcode='22023';
end $$;
revoke all on function public.clinic_fhir_command(uuid,uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.clinic_fhir_command(uuid,uuid,text,jsonb) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select t.relname,a.attname,
  case when a.attname in ('ciphertext','search_date') then 'health' when a.attname in ('can_export','can_import','key_hash','body_hash','resource_count','resource_type') then 'internal' else 'personal' end,
  case when a.attname='ciphertext' then 'application_encrypted' else 'metadata' end,false
from pg_catalog.pg_class t join pg_catalog.pg_namespace ns on ns.oid=t.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=t.oid and a.attnum>0 and not a.attisdropped
where ns.nspname='public' and t.relname in ('clinic_fhir_permissions','clinic_fhir_resources','clinic_fhir_imports','clinic_fhir_links');

insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason)
select 'public',t,'server_only','{}','{}','FHIR commands enforce clinical roles, explicit grants, consent, retention and mandatory access audit'
from unnest(array['clinic_fhir_permissions','clinic_fhir_resources','clinic_fhir_imports','clinic_fhir_links']) t;
