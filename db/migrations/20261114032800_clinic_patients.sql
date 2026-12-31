insert into public.permissions(key,name_en,name_th) values ('clinic:access','Patient registry','ทะเบียนผู้ป่วย');
insert into public.role_permissions(role_key,permission_key) values ('clinic_staff','clinic:access'),('practitioner','clinic:access');

create table public.clinic_patients (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  hn bigint not null check(hn>0),
  profile_ciphertext text not null,
  health_ciphertext text,
  created_at timestamptz not null default now(),
  erase_after timestamptz not null,
  primary key(org_id,id), unique(org_id,hn),
  check(octet_length(profile_ciphertext)<=65536 and profile_ciphertext ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'),
  check(health_ciphertext is null or (octet_length(health_ciphertext)<=65536 and health_ciphertext ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'))
);
alter table public.clinic_patients enable row level security;
alter table public.clinic_patients force row level security;
revoke all on public.clinic_patients from public,anon,authenticated,service_role;
create policy clinic_patients_command_only on public.clinic_patients for all to authenticated using(false) with check(false);
create policy clinic_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check(left(entity,7)<>'clinic_');

create function public.clinic_patient_command(p_org uuid,p_command text,p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path='' as $$
declare
  clinical boolean; practitioner boolean; policy public.privacy_retention;
  item public.clinic_patients; record_id uuid; next_hn bigint; result jsonb;
begin
  if not private.is_org_member(p_org) then raise exception 'Clinic access denied' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>140000 then
    raise exception 'Invalid clinic command' using errcode='22023';
  end if;
  perform 1 from public.memberships where org_id=p_org and user_id=auth.uid() for share;
  perform 1 from public.organizations where id=p_org for update;
  if not private.is_org_member(p_org) then raise exception 'Clinic access denied' using errcode='42501'; end if;
  select coalesce(bool_or(role_key in ('clinic_staff','practitioner')),false),coalesce(bool_or(role_key='practitioner'),false)
    into clinical,practitioner from public.user_roles where org_id=p_org and user_id=auth.uid();
  if not clinical then raise exception 'Clinical role required' using errcode='42501'; end if;
  if not exists(select 1 from public.org_settings where org_id=p_org and business_type in ('clinic','hospital')) then
    raise exception 'Clinic profile required' using errcode='42501';
  end if;
  if p_command='access' then return jsonb_build_object('healthAccess',practitioner); end if;
  select * into policy from public.privacy_retention where org_id=p_org and purpose='clinic_care';
  if policy.org_id is null or not policy.health_reviewed then raise exception 'Reviewed clinic retention required' using errcode='42501'; end if;
  case p_command
  when 'create' then
    record_id:=(p_data->>'id')::uuid;
    if record_id is null or p_data->>'profileCiphertext' is null
      or p_data->'explicitConsent' is distinct from 'true'::jsonb
      or coalesce(length(btrim(p_data->>'noticeRef')),0) not between 1 and 200 then
      raise exception 'Explicit consent and encrypted profile required' using errcode='22023';
    end if;
    if p_data->>'healthCiphertext' is not null and not practitioner then raise exception 'Practitioner role required' using errcode='42501'; end if;
    -- shortcut: no deletion command; use a durable HN counter before adding erasure.
    select coalesce(max(hn),0)+1 into next_hn from public.clinic_patients where org_id=p_org;
    insert into public.clinic_patients(org_id,id,hn,profile_ciphertext,health_ciphertext,erase_after)
      values(p_org,record_id,next_hn,p_data->>'profileCiphertext',p_data->>'healthCiphertext',now()+make_interval(days=>policy.days));
    insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
      values(p_org,record_id,'clinic_care',true,true,p_data->>'noticeRef');
    result:=jsonb_build_object('id',record_id,'hn',next_hn::text);
  when 'list' then
    if coalesce(p_data->>'after','0') !~ '^[0-9]{1,15}$' then raise exception 'Invalid HN cursor' using errcode='22023'; end if;
    select coalesce(jsonb_agg(jsonb_build_object('id',p.id,'hn',p.hn::text) order by p.hn),'[]'::jsonb) into result
      from (select cp.id,cp.hn from public.clinic_patients cp
        join public.privacy_consents c on c.org_id=cp.org_id and c.subject_id=cp.id and c.purpose='clinic_care'
        where cp.org_id=p_org and cp.hn>coalesce(p_data->>'after','0')::bigint and c.granted and c.explicit
          and cp.erase_after>now() and cp.created_at+make_interval(days=>policy.days)>now()
        order by cp.hn limit 50) p;
  when 'read' then
    record_id:=(p_data->>'id')::uuid;
    select cp.* into item from public.clinic_patients cp
      join public.privacy_consents c on c.org_id=cp.org_id and c.subject_id=cp.id and c.purpose='clinic_care'
      where cp.org_id=p_org and cp.id=record_id and c.granted and c.explicit
        and cp.erase_after>now() and cp.created_at+make_interval(days=>policy.days)>now();
    if item.id is null then raise exception 'Patient unavailable' using errcode='P0002'; end if;
    result:=jsonb_build_object('orgId',p_org,'id',item.id,'hn',item.hn::text,'profileCiphertext',item.profile_ciphertext,
      'healthCiphertext',case when practitioner then item.health_ciphertext else null end,'healthAccess',practitioner);
  else raise exception 'Unknown clinic command' using errcode='22023';
  end case;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'clinic_patient',record_id,p_command,'Patient registry command',
      jsonb_build_object('health_access',p_command='read' and practitioner,
        'count',case when p_command='list' then jsonb_array_length(result) else 1 end,
        'patient_ids',case when p_command='list' then (select coalesce(jsonb_agg(r->'id'),'[]'::jsonb) from jsonb_array_elements(result) r) else null end));
  return result;
end $$;
revoke all on function public.clinic_patient_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.clinic_patient_command(uuid,text,jsonb) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'clinic_patients',a.attname,
  case when a.attname in ('profile_ciphertext','health_ciphertext') then 'health' else 'personal' end,
  case when a.attname in ('profile_ciphertext','health_ciphertext') then 'application_encrypted' else 'metadata' end,false
from pg_catalog.pg_attribute a where a.attrelid='public.clinic_patients'::regclass and a.attnum>0 and not a.attisdropped;
