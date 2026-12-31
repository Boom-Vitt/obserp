create table public.privacy_classification (
  table_name text not null,
  column_name text not null,
  classification text not null check(classification in ('public','internal','personal','sensitive','health')),
  protection text not null check(protection in ('unverified','application_encrypted','metadata')),
  review_required boolean not null default true,
  primary key(table_name,column_name)
);
alter table public.privacy_classification enable row level security;
alter table public.privacy_classification force row level security;
revoke all on public.privacy_classification from public,anon,authenticated,service_role;
grant select on public.privacy_classification to authenticated;
-- This catalog contains column names and policy labels, never record values.
create policy privacy_catalog_read on public.privacy_classification for select to authenticated using(true);

create table public.privacy_consents (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  subject_id uuid not null,
  purpose text not null check(purpose ~ '^[a-z][a-z0-9_.-]{0,79}$'),
  granted boolean not null,
  explicit boolean not null,
  notice_ref text not null check(length(btrim(notice_ref)) between 1 and 200),
  changed_at timestamptz not null default now(),
  primary key(org_id,id), unique(org_id,subject_id,purpose)
);
create table public.privacy_retention (
  org_id uuid not null references public.organizations(id) on delete cascade,
  purpose text not null check(purpose ~ '^[a-z][a-z0-9_.-]{0,79}$'),
  days integer not null check(days between 1 and 36500),
  health_reviewed boolean not null default false,
  review_ref text not null check(length(btrim(review_ref)) between 1 and 200),
  approved_by uuid not null references auth.users(id),
  approved_at timestamptz not null default now(),
  primary key(org_id,purpose)
);
create table public.privacy_vault (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  subject_id uuid not null,
  purpose text not null,
  classification text not null check(classification in ('personal','sensitive','health')),
  ciphertext text not null check(octet_length(ciphertext)<=65536 and ciphertext ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'),
  consent_id uuid not null,
  erase_after timestamptz not null,
  legal_hold boolean not null default false,
  created_at timestamptz not null default now(),
  primary key(org_id,id),
  foreign key(org_id,consent_id) references public.privacy_consents(org_id,id),
  foreign key(org_id,purpose) references public.privacy_retention(org_id,purpose)
);
create index privacy_vault_due on public.privacy_vault(erase_after,org_id) where not legal_hold;
create index privacy_vault_consent on public.privacy_vault(org_id,consent_id);
create index privacy_vault_purpose on public.privacy_vault(org_id,purpose);
create table public.privacy_processors (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null default gen_random_uuid(),
  processor_ref text not null check(length(btrim(processor_ref)) between 1 and 120),
  purpose text not null check(purpose ~ '^[a-z][a-z0-9_.-]{0,79}$'),
  legal_basis_ref text not null check(length(btrim(legal_basis_ref)) between 1 and 200),
  agreement_ref text not null check(length(btrim(agreement_ref)) between 1 and 200),
  data_classes text[] not null check(cardinality(data_classes) between 1 and 5 and data_classes <@ array['public','internal','personal','sensitive','health']::text[] and array_position(data_classes,null) is null),
  updated_at timestamptz not null default now(),
  primary key(org_id,id), unique(org_id,processor_ref,purpose)
);

do $$ declare t text; begin
  foreach t in array array['privacy_consents','privacy_retention','privacy_vault','privacy_processors'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
  end loop;
end $$;
create policy privacy_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check(left(entity,8)<>'privacy_');

create function private.erase_privacy_vault(p_org uuid,p_limit integer) returns integer
language plpgsql set search_path='' as $$
declare removed integer;
begin
  delete from public.privacy_vault where org_id=p_org and id in (
    select id from public.privacy_vault where org_id=p_org and not legal_hold and erase_after<=now()
      order by erase_after,id limit p_limit for update skip locked
  );
  get diagnostics removed=row_count;
  if removed>0 then
    insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
      values(p_org,auth.uid(),'privacy_vault','erased','Erased expired encrypted payloads',jsonb_build_object('count',removed));
  end if;
  return removed;
end $$;
revoke all on function private.erase_privacy_vault(uuid,integer) from public,anon,authenticated,service_role;

create function public.privacy_command(p_org uuid,p_command text,p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path='' as $$
declare
  controls text[]; target_purpose text; subject uuid; record_id uuid; event_id uuid;
  consent public.privacy_consents; policy public.privacy_retention; item public.privacy_vault;
  explicit_required boolean; result jsonb; previous_consent boolean;
begin
  if not private.is_org_staff(p_org) then raise exception 'Privacy access denied' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>100000 then
    raise exception 'Invalid privacy command' using errcode='22023';
  end if;
  -- Serialize the consent, profile and retention decisions for this workspace.
  perform 1 from public.organizations where id=p_org for update;
  select public.business_type_controls(coalesce((select business_type from public.org_settings where org_id=p_org),'general')) into controls;
  target_purpose:=p_data->>'purpose';
  if p_command in ('consent','retention','write','processor') and (target_purpose is null or target_purpose !~ '^[a-z][a-z0-9_.-]{0,79}$') then
    raise exception 'Invalid processing purpose' using errcode='22023';
  end if;
  case p_command
  when 'profile' then return jsonb_build_object('requirements',controls,'scope','shared_vault_only');
  when 'consent' then
    subject:=(p_data->>'subjectId')::uuid;
    if subject is null or jsonb_typeof(p_data->'granted') is distinct from 'boolean'
      or jsonb_typeof(p_data->'explicit') is distinct from 'boolean'
      or coalesce(length(btrim(p_data->>'noticeRef')),0) not between 1 and 200 then
      raise exception 'Invalid consent record' using errcode='22023';
    end if;
    select granted into previous_consent from public.privacy_consents where org_id=p_org and subject_id=subject and privacy_consents.purpose=target_purpose;
    insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
      values(p_org,subject,target_purpose,(p_data->>'granted')::boolean,(p_data->>'explicit')::boolean,p_data->>'noticeRef')
      on conflict(org_id,subject_id,purpose) do update set granted=excluded.granted,explicit=excluded.explicit,notice_ref=excluded.notice_ref,changed_at=now()
      returning id into event_id;
    result:=jsonb_build_object('id',event_id,'previousGranted',previous_consent,'granted',p_data->'granted','explicit',p_data->'explicit','noticeRef',p_data->>'noticeRef');
  when 'retention' then
    if coalesce(length(btrim(p_data->>'reviewRef')),0) not between 1 and 200
      or jsonb_typeof(p_data->'healthReviewed') is distinct from 'boolean'
      or (p_data->>'days') is null or (p_data->>'days')::integer not between 1 and 36500 then
      raise exception 'An approved retention policy is required' using errcode='22023';
    end if;
    insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by)
      values(p_org,target_purpose,(p_data->>'days')::integer,(p_data->>'healthReviewed')::boolean,p_data->>'reviewRef',auth.uid())
      on conflict(org_id,purpose) do update set days=excluded.days,health_reviewed=excluded.health_reviewed,review_ref=excluded.review_ref,approved_by=excluded.approved_by,approved_at=now();
    result:=jsonb_build_object('approved',true,'purpose',target_purpose,'days',p_data->'days','healthReviewed',p_data->'healthReviewed','reviewRef',p_data->>'reviewRef');
  when 'write' then
    subject:=(p_data->>'subjectId')::uuid; record_id:=(p_data->>'id')::uuid;
    if subject is null or record_id is null or p_data->>'classification' is null
      or p_data->>'classification' not in ('personal','sensitive','health') or p_data->>'ciphertext' is null then
      raise exception 'Invalid encrypted record' using errcode='22023';
    end if;
    select * into consent from public.privacy_consents c where c.org_id=p_org and c.subject_id=subject and c.purpose=target_purpose;
    explicit_required:=p_data->>'classification' in ('sensitive','health') or 'explicit_consent'=any(controls);
    if consent.id is null or not consent.granted or (explicit_required and not consent.explicit) then
      raise exception 'Current purpose consent is required' using errcode='42501';
    end if;
    select * into policy from public.privacy_retention r where r.org_id=p_org and r.purpose=target_purpose;
    if policy.org_id is null or ((p_data->>'classification'='health' or 'strict_retention'=any(controls)) and not policy.health_reviewed) then
      raise exception 'Reviewed retention policy is required' using errcode='22023';
    end if;
    insert into public.privacy_vault(org_id,id,subject_id,purpose,classification,ciphertext,consent_id,erase_after)
      values(p_org,record_id,subject,target_purpose,p_data->>'classification',p_data->>'ciphertext',consent.id,now()+policy.days*interval '1 day');
    event_id:=record_id; result:=jsonb_build_object('id',record_id);
  when 'read' then
    record_id:=(p_data->>'id')::uuid;
    select * into item from public.privacy_vault where org_id=p_org and id=record_id;
    if item.id is null then raise exception 'Record unavailable' using errcode='P0002'; end if;
    select * into consent from public.privacy_consents where org_id=p_org and id=item.consent_id;
    explicit_required:=item.classification in ('sensitive','health') or 'explicit_consent'=any(controls);
    select * into policy from public.privacy_retention r where r.org_id=p_org and r.purpose=item.purpose;
    if not consent.granted or (explicit_required and not consent.explicit) or item.erase_after<=now()
      or ((item.classification='health' or 'strict_retention'=any(controls)) and not policy.health_reviewed) then
      raise exception 'Record access denied' using errcode='42501';
    end if;
    event_id:=record_id; result:=to_jsonb(item);
  when 'hold' then
    if jsonb_typeof(p_data->'held') is distinct from 'boolean' or coalesce(length(btrim(p_data->>'reviewRef')),0) not between 1 and 200 then
      raise exception 'A hold review reference is required' using errcode='22023';
    end if;
    record_id:=(p_data->>'id')::uuid;
    update public.privacy_vault set legal_hold=(p_data->>'held')::boolean where org_id=p_org and id=record_id;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    event_id:=record_id; result:=jsonb_build_object('held',p_data->'held','reviewRef',p_data->>'reviewRef');
  when 'erase' then return jsonb_build_object('erased',private.erase_privacy_vault(p_org,100));
  when 'processor' then
    if coalesce(length(btrim(p_data->>'processorRef')),0) not between 1 and 120
      or coalesce(length(btrim(p_data->>'legalBasisRef')),0) not between 1 and 200
      or coalesce(length(btrim(p_data->>'agreementRef')),0) not between 1 and 200
      or jsonb_typeof(p_data->'dataClasses') is distinct from 'array' then
      raise exception 'Invalid processor record' using errcode='22023';
    end if;
    insert into public.privacy_processors(org_id,processor_ref,purpose,legal_basis_ref,agreement_ref,data_classes)
      values(p_org,p_data->>'processorRef',target_purpose,p_data->>'legalBasisRef',p_data->>'agreementRef',array(select jsonb_array_elements_text(p_data->'dataClasses')))
      on conflict(org_id,processor_ref,purpose) do update set legal_basis_ref=excluded.legal_basis_ref,agreement_ref=excluded.agreement_ref,data_classes=excluded.data_classes,updated_at=now()
      returning id into event_id;
    result:=jsonb_build_object('id',event_id);
  when 'export_processors' then
    select coalesce(jsonb_agg(to_jsonb(p) order by processor_ref,purpose),'[]') into result from
      (select * from public.privacy_processors where org_id=p_org order by processor_ref,purpose limit 1001) p;
    if jsonb_array_length(result)>1000 then raise exception 'Processor export exceeds the batch limit' using errcode='22023'; end if;
  else raise exception 'Unknown privacy command' using errcode='22023';
  end case;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'privacy_'||case when p_command in ('write','read','hold') then 'vault' when p_command='export_processors' then 'processor' else p_command end,
      event_id,p_command,'Privacy data-layer command',case when p_command in ('consent','hold','retention') then result when p_command='export_processors' then jsonb_build_object('count',jsonb_array_length(result)) else '{}' end);
  return result;
end $$;
revoke all on function public.privacy_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.privacy_command(uuid,text,jsonb) to authenticated;

create function public.purge_privacy_vault(p_limit integer default 100) returns integer
language plpgsql security definer set search_path='' as $$
declare workspace uuid; removed integer:=0;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled privacy access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid erasure batch size' using errcode='22023'; end if;
  for workspace in select id from public.organizations o where exists(select 1 from public.privacy_vault v where v.org_id=o.id and not v.legal_hold and v.erase_after<=now()) order by id limit 100 for update skip locked loop
    removed:=removed+private.erase_privacy_vault(workspace,p_limit);
  end loop;
  return removed;
end $$;
revoke all on function public.purge_privacy_vault(integer) from public,anon,authenticated;
grant execute on function public.purge_privacy_vault(integer) to service_role;

-- Conservative starting classifications require review before module integration.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,
  case when c.relname='privacy_classification' then 'internal'
       when c.relname='privacy_vault' and a.attname='ciphertext' then 'health'
       when a.attname ~ '(secret|token|credential|tax_id|national_id|passport|bank|password)' then 'sensitive'
       else 'personal' end,
  case when c.relname='privacy_classification' then 'metadata'
       when c.relname='privacy_vault' and a.attname='ciphertext' then 'application_encrypted' else 'unverified' end,
  c.relname<>'privacy_classification' and not(c.relname='privacy_vault' and a.attname='ciphertext')
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind in ('r','p');
