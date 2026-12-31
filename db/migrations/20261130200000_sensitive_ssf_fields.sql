alter table public.hr_ssf_employees
  drop constraint hr_ssf_employees_ssf_number_check,
  drop constraint hr_ssf_employees_org_id_ssf_number_key,
  add column ssf_ciphertext text,
  add column ssf_lookup text,
  add constraint hr_ssf_number_storage check (
    (ssf_ciphertext is null and ssf_lookup is null and ssf_number ~ '^[0-9]{13}$') or
    (ssf_ciphertext is not null and ssf_lookup is not null and ssf_number ~ '^x{10}[0-9]{3}$'
      and octet_length(ssf_ciphertext)<=65536
      and ssf_ciphertext ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
      and ssf_lookup ~ '^[0-9a-f]{64}\.[0-9a-f]{64}$'));
create unique index hr_ssf_lookup_unique on public.hr_ssf_employees(org_id,ssf_lookup) where ssf_lookup is not null;
revoke all on public.hr_ssf_employees from public,anon,authenticated,service_role;
grant select(id,org_id,member_id,employee_code,title_prefix,full_name,hire_date,termination_date,termination_reason,hospital_note,created_at,updated_at,filing_identity)
  on public.hr_ssf_employees to authenticated;
revoke all on function public.hr_upsert_ssf_employee(uuid,uuid,text,text,text,date,uuid,text,date,text,text) from public,anon,authenticated,service_role;

create function private.ssf_maintenance_actor(p_org uuid,p_actor uuid) returns void
language plpgsql security definer set search_path='' as $$
begin
  perform 1 from public.memberships where org_id=p_org and user_id=p_actor
    and role in ('owner','admin') and deactivated_at is null for share;
  if not found then raise exception 'HR administrator access required' using errcode='42501'; end if;
end $$;
create function private.validate_ssf_protected(p_mask text,p_cipher text,p_lookup text) returns void
language plpgsql set search_path='' as $$
begin
  if p_mask is null or p_mask !~ '^x{10}[0-9]{3}$' or p_cipher is null or octet_length(p_cipher)>65536
    or p_cipher !~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
    or p_lookup is null or p_lookup !~ '^[0-9a-f]{64}\.[0-9a-f]{64}$' then
    raise exception 'Invalid protected insured number' using errcode='22023';
  end if;
end $$;
create function private.check_ssf_lookup_key(p_org uuid,p_lookup text) returns void
language plpgsql set search_path='' as $$
begin
  if exists(select 1 from public.hr_ssf_employees where org_id=p_org and ssf_lookup is not null
    and split_part(ssf_lookup,'.',1)<>split_part(p_lookup,'.',1)) then
    raise exception 'Original insured lookup key required' using errcode='55000';
  end if;
end $$;
revoke all on function private.ssf_maintenance_actor(uuid,uuid),private.validate_ssf_protected(text,text,text),private.check_ssf_lookup_key(uuid,text)
  from public,anon,authenticated,service_role;

create function public.hr_ssf_private_access(p_org uuid) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
end $$;
revoke all on function public.hr_ssf_private_access(uuid) from public,anon,service_role;
grant execute on function public.hr_ssf_private_access(uuid) to authenticated;

create function public.hr_list_ssf_employees(p_org uuid)
returns table(id uuid,org_id uuid,member_id uuid,employee_code text,title_prefix text,full_name text,ssf_number text,
  hire_date date,termination_date date,termination_reason text,hospital_note text,created_at timestamptz,updated_at timestamptz,filing_identity jsonb)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.hr_ssf_viewer(p_org) then raise exception 'Social Security report access required' using errcode='42501'; end if;
  return query select e.id,e.org_id,e.member_id,e.employee_code,e.title_prefix,e.full_name,
    'xxxxxxxxxx'||right(e.ssf_number,3),e.hire_date,e.termination_date,e.termination_reason,e.hospital_note,e.created_at,e.updated_at,e.filing_identity
    from public.hr_ssf_employees e where e.org_id=p_org;
end $$;
revoke all on function public.hr_list_ssf_employees(uuid) from public,anon,service_role;
grant execute on function public.hr_list_ssf_employees(uuid) to authenticated;

create function public.hr_save_ssf_employee(p_org uuid,p_actor uuid,p_data jsonb) returns uuid
language plpgsql security definer set search_path='' as $$
declare
  p_org_id uuid := p_org;
  p_id uuid := (p_data->>'id')::uuid;
  p_employee_code text := p_data->>'employee_code';
  p_full_name text := p_data->>'full_name';
  p_ssf_number text := p_data->>'ssf_number';
  p_hire_date date := (p_data->>'hire_date')::date;
  p_member_id uuid := (p_data->>'member_id')::uuid;
  p_title_prefix text := p_data->>'title_prefix';
  p_termination_date date := (p_data->>'termination_date')::date;
  p_termination_reason text := p_data->>'termination_reason';
  p_hospital_note text := p_data->>'hospital_note';
  protected_cipher text := p_data->>'ssf_ciphertext';
  protected_lookup text := p_data->>'ssf_lookup';
  current_row public.hr_ssf_employees;
  existing_org uuid;
  clean_code text := btrim(p_employee_code);
  clean_name text := btrim(p_full_name);
  clean_ssf text := btrim(p_ssf_number);
  clean_title text := nullif(btrim(p_title_prefix), '');
  clean_reason text := nullif(btrim(p_termination_reason), '');
  clean_hospital text := nullif(btrim(p_hospital_note), '');
begin
  perform private.ssf_maintenance_actor(p_org,p_actor);
  if p_id is null or clean_code is null or clean_code = '' or clean_name is null or clean_name = '' or p_hire_date is null or not isfinite(p_hire_date) then
    raise exception 'Invalid Social Security employee details';
  end if;
  if p_termination_date is not null and (not isfinite(p_termination_date) or p_termination_date < p_hire_date) then
    raise exception 'Termination date cannot precede hire date';
  end if;
  if (p_termination_date is null) <> (clean_reason is null) then
    raise exception 'Termination date and reason must be provided together';
  end if;
  perform 1 from public.organizations where id=p_org_id for update;
  perform private.ssf_maintenance_actor(p_org,p_actor);
  select * into current_row from public.hr_ssf_employees where org_id=p_org and id=p_id;
  if protected_cipher is null and protected_lookup is null and clean_ssf is null then
    if current_row.id is null then raise exception 'Insured number required' using errcode='22023'; end if;
    clean_ssf:=current_row.ssf_number; protected_cipher:=current_row.ssf_ciphertext; protected_lookup:=current_row.ssf_lookup;
  else
    perform private.validate_ssf_protected(clean_ssf,protected_cipher,protected_lookup);
    if exists(select 1 from public.hr_ssf_employees where org_id=p_org and ssf_ciphertext is null) then
      raise exception 'Complete insured number migration before changing numbers' using errcode='55000';
    end if;
    perform private.check_ssf_lookup_key(p_org,protected_lookup);
  end if;
  select org_id into existing_org from public.hr_ssf_employees where id=p_id;
  if found and existing_org <> p_org_id then
    raise exception 'Employee identifier conflict';
  end if;
  if exists (
    select 1 from public.hr_ssf_monthly_wages w
    where w.org_id=p_org_id and w.employee_id=p_id
      and (
        p_hire_date >= (private.ssf_month_start(w.month) + interval '1 month')::date
        or (p_termination_date is not null and p_termination_date < private.ssf_month_start(w.month))
      )
  ) then
    raise exception 'Recorded monthly wages exist outside the employment dates';
  end if;
  insert into public.hr_ssf_employees(
    id,org_id,member_id,employee_code,title_prefix,full_name,ssf_number,ssf_ciphertext,ssf_lookup,hire_date,termination_date,termination_reason,hospital_note,updated_at
  ) values (
    p_id,p_org_id,p_member_id,clean_code,clean_title,clean_name,clean_ssf,protected_cipher,protected_lookup,p_hire_date,p_termination_date,clean_reason,clean_hospital,now()
  ) on conflict(id) do update set
    member_id=excluded.member_id,
    employee_code=excluded.employee_code,
    title_prefix=excluded.title_prefix,
    full_name=excluded.full_name,
    ssf_number=excluded.ssf_number,
    ssf_ciphertext=excluded.ssf_ciphertext,
    ssf_lookup=excluded.ssf_lookup,
    hire_date=excluded.hire_date,
    termination_date=excluded.termination_date,
    termination_reason=excluded.termination_reason,
    hospital_note=excluded.hospital_note,
    updated_at=now()
    where hr_ssf_employees.org_id=excluded.org_id;
  if not found then raise exception 'Employee identifier conflict'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,p_actor,'hr_ssf_employee',p_id,'updated','Updated Social Security employee record');
  return p_id;
end;
$$;


revoke all on function public.hr_save_ssf_employee(uuid,uuid,jsonb) from public,anon,authenticated;
grant execute on function public.hr_save_ssf_employee(uuid,uuid,jsonb) to service_role;

create function public.hr_reveal_ssf_numbers(p_org uuid,p_ids uuid[])
returns table(org_id uuid,id uuid,ciphertext text)
language plpgsql security definer set search_path='' as $$
begin
  if not private.hr_ssf_manager(p_org) then raise exception 'Insured number reveal denied' using errcode='42501'; end if;
  if p_ids is null or cardinality(p_ids) not between 1 and 500 or array_position(p_ids,null) is not null then
    raise exception 'Bounded insured identifiers required' using errcode='22023';
  end if;
  perform 1 from public.memberships where memberships.org_id=p_org and user_id=auth.uid() for share;
  perform 1 from public.organizations where organizations.id=p_org for update;
  if not private.hr_ssf_manager(p_org) then raise exception 'Insured number reveal denied' using errcode='42501'; end if;
  if (select count(*) from public.hr_ssf_employees e where e.org_id=p_org and e.id=any(p_ids) and e.ssf_ciphertext is not null)<>cardinality(p_ids) then
    raise exception 'Complete insured number migration before reveal' using errcode='55000';
  end if;
  perform private.log_security_event(p_org,'data_access','field_revealed','success',auth.uid(),'employee',null,
    jsonb_build_object('fields',jsonb_build_array('ssf_number'),'count',cardinality(p_ids)),null,null);
  return query select e.org_id,e.id,e.ssf_ciphertext from public.hr_ssf_employees e where e.org_id=p_org and e.id=any(p_ids);
end $$;
revoke all on function public.hr_reveal_ssf_numbers(uuid,uuid[]) from public,anon,service_role;
grant execute on function public.hr_reveal_ssf_numbers(uuid,uuid[]) to authenticated;

create function public.hr_ssf_migration_batch(p_org uuid,p_actor uuid,p_limit integer default 100)
returns table(org_id uuid,id uuid,ssf_number text)
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform private.ssf_maintenance_actor(p_org,p_actor);
  if p_limit is null or p_limit not between 1 and 100 then raise exception 'Invalid migration batch' using errcode='22023'; end if;
  return query select e.org_id,e.id,e.ssf_number from public.hr_ssf_employees e where e.org_id=p_org and e.ssf_ciphertext is null order by e.id limit p_limit;
end $$;
create function public.hr_ssf_migration_commit(p_org uuid,p_actor uuid,p_id uuid,p_previous text,p_ciphertext text,p_lookup text,p_mask text)
returns boolean language plpgsql security definer set search_path='' as $$
declare changed integer;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform private.ssf_maintenance_actor(p_org,p_actor);
  perform private.validate_ssf_protected(p_mask,p_ciphertext,p_lookup);
  perform 1 from public.organizations where id=p_org for update;
  perform private.check_ssf_lookup_key(p_org,p_lookup);
  update public.hr_ssf_employees set ssf_number=p_mask,ssf_ciphertext=p_ciphertext,ssf_lookup=p_lookup
    where hr_ssf_employees.org_id=p_org and id=p_id and ssf_ciphertext is null and ssf_number=p_previous;
  get diagnostics changed=row_count;
  if changed=0 then return false; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org,p_actor,'hr_ssf_employee',p_id,'encrypted','Encrypted legacy insured number');
  return true;
end $$;
revoke all on function public.hr_ssf_migration_batch(uuid,uuid,integer),public.hr_ssf_migration_commit(uuid,uuid,uuid,text,text,text,text) from public,anon,authenticated;
grant execute on function public.hr_ssf_migration_batch(uuid,uuid,integer),public.hr_ssf_migration_commit(uuid,uuid,uuid,text,text,text,text) to service_role;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('hr_ssf_employees','ssf_ciphertext','sensitive','application_encrypted',false),
  ('hr_ssf_employees','ssf_lookup','sensitive','metadata',false)
on conflict(table_name,column_name) do update set classification=excluded.classification,protection=excluded.protection,review_required=excluded.review_required;
-- The legacy column remains unverified until each installation completes its server-side migration.

create or replace view private.privacy_encrypted_fields as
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
select 'employee_document'::text as source,org_id,id::text as id,employee_id as subject_id,'employee_document' as purpose,'sensitive' as classification,ciphertext as ciphertext from public.hr_employee_documents where ciphertext is not null
union all
select 'ssf_number',org_id,id::text,id,'hr_ssf.number','sensitive',ssf_ciphertext from public.hr_ssf_employees where ssf_ciphertext is not null;
create or replace function public.privacy_rotation_commit(p_org uuid,p_actor uuid,p_item jsonb,p_ciphertext text,p_version text)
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
  when 'ssf_number' then
    update public.hr_ssf_employees set ssf_ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and id=item.subject_id and item.purpose='hr_ssf.number' and ssf_ciphertext=item.ciphertext;
  else raise exception 'Unknown encrypted source' using errcode='22023';
  end case;
  get diagnostics changed=row_count;
  if changed=0 then return false; end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org,p_actor,'privacy_rotation','rotated','Re-encrypted installation payload',
      jsonb_build_object('source',item.source,'recordId',item.id,'fromVersion',split_part(item.ciphertext,'.',2),'toVersion',p_version));
  return true;
end $$;
