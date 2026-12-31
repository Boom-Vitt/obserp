-- Mirror trusted command events, including direct RPC calls, in the shared read trail.
create function private.bridge_privacy_access() returns trigger
language plpgsql security definer set search_path='' as $$
declare target text; fields jsonb; event_name text; target_id text;
begin
  if tg_table_name='audit_log' then
    if new.entity='privacy_vault' and new.action='read' then
      target:='privacy_vault'; target_id:=new.entity_id::text; fields:='["value"]'; event_name:='field_revealed';
    elsif new.entity='clinic_patient' and new.action='read' then
      target:='clinic_patient'; target_id:=new.entity_id::text;
      fields:=case when (new.meta->>'health_access')::boolean then '["profile","health"]'::jsonb else '["profile"]'::jsonb end;
      event_name:=case when (new.meta->>'health_access')::boolean then 'field_revealed' else 'record_viewed' end;
    else return new;
    end if;
  else
    target:='health_record'; target_id:=new.record_id::text; fields:='["chart"]'; event_name:='field_revealed';
  end if;
  perform private.log_security_event(new.org_id,'data_access',event_name,'success',new.actor_id,
    target,target_id,jsonb_build_object('fields',fields),null,null);
  return new;
end $$;
revoke all on function private.bridge_privacy_access() from public,anon,authenticated,service_role;
create trigger privacy_access_bridge after insert on public.audit_log
  for each row when (new.action='read' and new.entity in ('privacy_vault','clinic_patient'))
  execute function private.bridge_privacy_access();
create trigger clinical_access_bridge after insert on public.personal_access_log
  for each row execute function private.bridge_privacy_access();

create function private.health_access_audit_floor() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.business_type in ('clinic','hospital') then
    if tg_op='UPDATE' and old.business_type in ('clinic','hospital') and new.data_access_log_scope<>'all'
      and new.data_access_log_scope is distinct from old.data_access_log_scope then
      raise exception 'Health profiles require all personal-data read events' using errcode='22023';
    end if;
    new.data_access_log_scope:='all';
  end if;
  return new;
end $$;
revoke all on function private.health_access_audit_floor() from public,anon,authenticated,service_role;
create trigger health_access_audit_floor before insert or update on public.org_settings
  for each row execute function private.health_access_audit_floor();
create function private.log_health_access_audit_floor() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.business_type in ('clinic','hospital') and (tg_op='INSERT' or old.data_access_log_scope is distinct from new.data_access_log_scope) then
    perform private.log_security_event(new.org_id,'data_access','scope_changed','success',auth.uid(),null,null,
      jsonb_build_object('scope','all','reason','health_profile'),null,null);
  end if;
  return new;
end $$;
revoke all on function private.log_health_access_audit_floor() from public,anon,authenticated,service_role;
create trigger log_health_access_audit_floor after insert or update on public.org_settings
  for each row execute function private.log_health_access_audit_floor();
-- Existing health workspaces receive the same floor without changing non-health preferences.
update public.org_settings set data_access_log_scope='all' where business_type in ('clinic','hospital') and data_access_log_scope<>'all';

create function public.reschedule_privacy_retention(p_org uuid,p_purpose text,p_review_ref text,p_limit integer default 100)
returns integer language plpgsql security definer set search_path='' as $$
declare policy public.privacy_retention; changed integer;
begin
  if not private.is_org_staff(p_org) then raise exception 'Privacy access denied' using errcode='42501'; end if;
  if p_purpose is null or p_purpose !~ '^[a-z][a-z0-9_.-]{0,79}$'
    or coalesce(length(btrim(p_review_ref)),0) not between 1 and 200 or p_limit is null or p_limit not between 1 and 500 then
    raise exception 'Reviewed retention batch required' using errcode='22023';
  end if;
  perform 1 from public.memberships where org_id=p_org and user_id=auth.uid() for share;
  perform 1 from public.organizations where id=p_org for update;
  if not private.is_org_staff(p_org) then raise exception 'Privacy access denied' using errcode='42501'; end if;
  select * into policy from public.privacy_retention where org_id=p_org and purpose=p_purpose;
  if policy.org_id is null or (not policy.health_reviewed and (
    exists(select 1 from public.org_settings where org_id=p_org and business_type in ('clinic','hospital'))
    or exists(select 1 from public.privacy_vault where org_id=p_org and purpose=p_purpose and classification='health'))) then
    raise exception 'Approved retention policy required' using errcode='22023';
  end if;
  with due as (
    select id from public.privacy_vault where org_id=p_org and purpose=p_purpose
      and erase_after>created_at+make_interval(days=>policy.days)
    order by id limit p_limit for update
  ) update public.privacy_vault v set erase_after=v.created_at+make_interval(days=>policy.days)
    from due where v.org_id=p_org and v.id=due.id;
  get diagnostics changed=row_count;
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org,auth.uid(),'privacy_retention','rescheduled','Shortened approved encrypted-record retention',
      jsonb_build_object('purpose',p_purpose,'reviewRef',p_review_ref,'days',policy.days,'count',changed));
  return changed;
end $$;
revoke all on function public.reschedule_privacy_retention(uuid,text,text,integer) from public,anon,service_role;
grant execute on function public.reschedule_privacy_retention(uuid,text,text,integer) to authenticated;

-- A closed inventory of the p1/p2 envelope consumers; no plaintext or independent key domains.
create view private.privacy_encrypted_fields as
select 'vault'::text as source,org_id,id::text as id,subject_id as subject_id,purpose as purpose,classification as classification,ciphertext as ciphertext from public.privacy_vault where ciphertext is not null
union all
select 'clinic_profile'::text as source,org_id,id::text as id,id as subject_id,'clinic_care.profile' as purpose,'health' as classification,profile_ciphertext as ciphertext from public.clinic_patients where profile_ciphertext is not null
union all
select 'clinic_health'::text as source,org_id,id::text as id,id as subject_id,'clinic_care.health' as purpose,'health' as classification,health_ciphertext as ciphertext from public.clinic_patients where health_ciphertext is not null
union all
select 'fhir'::text as source,org_id,resource_id as id,patient_id as subject_id,'clinic_fhir.'||resource_type as purpose,'health' as classification,ciphertext as ciphertext from public.clinic_fhir_resources where ciphertext is not null
union all
select 'employee_metadata'::text as source,org_id,id::text as id,employee_id as subject_id,'employee_document_metadata' as purpose,'sensitive' as classification,metadata as ciphertext from public.hr_employee_documents where metadata is not null
union all
select 'employee_document'::text as source,org_id,id::text as id,employee_id as subject_id,'employee_document' as purpose,'sensitive' as classification,ciphertext as ciphertext from public.hr_employee_documents where ciphertext is not null;
revoke all on private.privacy_encrypted_fields from public,anon,authenticated,service_role;

create function public.privacy_rotation_batch(p_org uuid,p_actor uuid,p_version text,p_limit integer default 10)
returns jsonb language plpgsql security definer set search_path='' as $$
declare result jsonb;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin') and deactivated_at is null for share;
  if not found then raise exception 'Current workspace administrator required' using errcode='42501'; end if;
  if p_org is null or p_version is null or p_version !~ '^[1-9][0-9]{0,3}$' or p_limit is null or p_limit not between 1 and 10 then
    raise exception 'Invalid rotation batch' using errcode='22023';
  end if;
  select coalesce(jsonb_agg(to_jsonb(r) order by source,id,purpose),'[]') into result from (
    select * from private.privacy_encrypted_fields where org_id=p_org and split_part(ciphertext,'.',2)<>p_version
      order by source,id,purpose limit p_limit
  ) r;
  return result;
end $$;
revoke all on function public.privacy_rotation_batch(uuid,uuid,text,integer) from public,anon,authenticated;
grant execute on function public.privacy_rotation_batch(uuid,uuid,text,integer) to service_role;

create function public.privacy_rotation_commit(p_org uuid,p_actor uuid,p_item jsonb,p_ciphertext text,p_version text)
returns boolean language plpgsql security definer set search_path='' as $$
declare item record; changed integer;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin') and deactivated_at is null for share;
  if not found then raise exception 'Current workspace administrator required' using errcode='42501'; end if;
  if p_org is null or p_item is null or jsonb_typeof(p_item)<>'object' or octet_length(p_item::text)>1500000
    or p_version is null or p_version !~ '^[1-9][0-9]{0,3}$' or p_ciphertext is null
    or octet_length(p_ciphertext)>1400000 or p_ciphertext !~ '^p[12]\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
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
  else raise exception 'Unknown encrypted source' using errcode='22023';
  end case;
  get diagnostics changed=row_count;
  if changed=0 then return false; end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org,p_actor,'privacy_rotation','rotated','Re-encrypted installation payload',
      jsonb_build_object('source',item.source,'recordId',item.id,'fromVersion',split_part(item.ciphertext,'.',2),'toVersion',p_version));
  return true;
end $$;
revoke all on function public.privacy_rotation_commit(uuid,uuid,jsonb,text,text) from public,anon,authenticated;
grant execute on function public.privacy_rotation_commit(uuid,uuid,jsonb,text,text) to service_role;

create function public.privacy_key_inventory(p_org uuid,p_actor uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin') and deactivated_at is null for share;
  if not found then raise exception 'Current workspace administrator required' using errcode='42501'; end if;
  if p_org is null then raise exception 'Workspace required' using errcode='22023'; end if;
  return coalesce((select jsonb_agg(to_jsonb(i) order by source,version) from (
    select source,split_part(ciphertext,'.',2) as version,count(*) as records
      from private.privacy_encrypted_fields where org_id=p_org group by source,split_part(ciphertext,'.',2)
  ) i),'[]');
end $$;
revoke all on function public.privacy_key_inventory(uuid,uuid) from public,anon,authenticated;
grant execute on function public.privacy_key_inventory(uuid,uuid) to service_role;
