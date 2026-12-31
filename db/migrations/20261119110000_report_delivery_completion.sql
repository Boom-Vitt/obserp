-- Extend existing saved definitions and invalidate queued work after any user edit.
-- The shared accountant loader reads replacements after live report authorization.
grant select(org_id,invoice_id,number,snapshot,issued_at) on public.invoice_tax_replacements to service_role;

alter table public.report_schedules drop constraint report_schedules_report_kind_check;
alter table public.report_schedules add constraint report_schedules_report_kind_check
  check (report_kind in ('operational','financial','vat','wht','accountant_pack','year_end','support'));
alter table public.report_schedules
  add column attachment_format text not null default 'csv' check (attachment_format in ('csv','pdf')),
  add column report_filters jsonb not null default '{"period":{"mode":"rolling","months":6,"offset":0}}',
  add column revision integer not null default 1,
  add column archived_at timestamptz;
alter table public.report_deliveries
  add column schedule_revision integer not null default 1,
  add column report_on date not null default (now() at time zone 'Asia/Bangkok')::date;

create function private.valid_report_filters(p_kind text,p_filters jsonb)
returns boolean language plpgsql immutable set search_path='' as $$
declare p jsonb; n integer; start_day date; end_day date; monthly boolean;
begin
  if p_kind is null or p_kind not in ('operational','financial','vat','wht','accountant_pack','year_end','support')
    or p_filters is null or jsonb_typeof(p_filters)<>'object'
    or exists(select 1 from jsonb_object_keys(p_filters) k where k not in ('period','form','creditSatang')) then return false; end if;
  p:=p_filters->'period';
  if p is null or jsonb_typeof(p)<>'object' then return false; end if;
  monthly:=p_kind in ('vat','wht','accountant_pack','support');
  if p->>'mode'='rolling' then
    if exists(select 1 from jsonb_object_keys(p) k where k not in ('mode','months','offset'))
      or jsonb_typeof(p->'months') is distinct from 'number' or coalesce(p->>'months','')!~'^[0-9]+$'
      or jsonb_typeof(p->'offset') is distinct from 'number' or coalesce(p->>'offset','') not in ('0','1') then return false; end if;
    n:=(p->>'months')::integer;
    if n not between 1 and 36 or monthly and n<>1 or p_kind='year_end' and n<>12 or p_kind='financial' and n not in (1,3,12) then return false; end if;
  elsif p->>'mode'='fixed' then
    if exists(select 1 from jsonb_object_keys(p) k where k not in ('mode','from','to'))
      or jsonb_typeof(p->'from') is distinct from 'string' or jsonb_typeof(p->'to') is distinct from 'string'
      or coalesce(p->>'from','')!~'^[0-9]{4}-[0-9]{2}-[0-9]{2}$' or coalesce(p->>'to','')!~'^[0-9]{4}-[0-9]{2}-[0-9]{2}$' then return false; end if;
    start_day:=(p->>'from')::date; end_day:=(p->>'to')::date;
    if start_day>end_day or extract(year from end_day)-extract(year from start_day)>3 then return false; end if;
    if p_kind='financial' and (start_day<'1900-01-01'::date or end_day>'2999-12-31'::date) then return false; end if;
    if (monthly or p_kind in ('operational','year_end')) and (extract(day from start_day)<>1 or end_day<>(date_trunc('month',end_day)+interval '1 month - 1 day')::date) then return false; end if;
    if monthly and date_trunc('month',start_day)<>date_trunc('month',end_day) then return false; end if;
    if p_kind='year_end' and start_day<>(date_trunc('month',end_day)-interval '11 months')::date then return false; end if;
  else return false; end if;
  if p_filters ? 'form' and (p_kind<>'wht' or jsonb_typeof(p_filters->'form') is distinct from 'string' or p_filters->>'form' not in ('all','pnd3','pnd53')) then return false; end if;
  if p_filters ? 'creditSatang' and (p_kind<>'vat' or jsonb_typeof(p_filters->'creditSatang') is distinct from 'number' or p_filters->>'creditSatang'!~'^[0-9]+$' or (p_filters->>'creditSatang')::numeric>999999999999) then return false; end if;
  return true;
exception when others then return false;
end;
$$;
revoke all on function private.valid_report_filters(text,jsonb) from public,anon,authenticated,service_role;
alter table public.report_schedules add constraint report_schedules_filters_check check(private.valid_report_filters(report_kind,report_filters));

create or replace function private.report_member(p_org uuid,p_user uuid,p_manager boolean default false)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships m
    join auth.users u on u.id=m.user_id
    join public.user_roles ur on ur.org_id=m.org_id and ur.user_id=m.user_id
    join public.role_permissions rp on rp.role_key=ur.role_key and rp.permission_key='reports:access'
    where m.org_id=p_org and m.user_id=p_user and m.deactivated_at is null
      and (u.banned_until is null or u.banned_until<=now()) and u.deleted_at is null
      and (not p_manager or m.role in ('owner','admin')));
$$;

create function private.report_definition_member(p_org uuid,p_user uuid,p_kind text,p_manager boolean default false)
returns boolean language sql stable security definer set search_path='' as $$
  select private.report_member(p_org,p_user,p_manager)
    and (p_kind='operational' or exists(select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user and m.role in ('owner','admin','accountant')))
    and not exists(
      select 1 from unnest(case
        when p_kind='operational' then array['finance','inventory','purchases','timesheets','clients','projects']
        when p_kind in ('vat','wht','accountant_pack') then array['finance','purchases','clients','vendors']
        when p_kind='support' then array['finance','inventory']
        else array['finance'] end) required(module)
      where not exists(select 1 from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key
        where ur.org_id=p_org and ur.user_id=p_user and rp.permission_key=required.module||':access'));
$$;
revoke all on function private.report_definition_member(uuid,uuid,text,boolean) from public,anon,authenticated,service_role;

create function private.report_schedule_revision()
returns trigger language plpgsql set search_path='' as $$
begin
  if row(new.created_by,new.name,new.report_kind,new.report_filters,new.attachment_format,new.cadence,new.starts_on,new.recipient_ids,new.lang,new.enabled,new.archived_at)
    is distinct from row(old.created_by,old.name,old.report_kind,old.report_filters,old.attachment_format,old.cadence,old.starts_on,old.recipient_ids,old.lang,old.enabled,old.archived_at) then
    new.revision:=old.revision+1;
  end if;
  return new;
end;
$$;
revoke all on function private.report_schedule_revision() from public,anon,authenticated,service_role;
create trigger report_schedule_revision before update on public.report_schedules for each row execute function private.report_schedule_revision();

drop function public.save_report_schedule(uuid,text,text,date,uuid[],text);
create function public.save_report_schedule(p_org_id uuid,p_name text,p_cadence text,p_starts_on date,p_recipient_ids uuid[],p_lang text,
  p_report_kind text default 'operational',p_filters jsonb default '{"period":{"mode":"rolling","months":6,"offset":0}}',p_format text default 'csv',p_id uuid default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare result uuid; recipients uuid[];
begin
  if not private.session_assurance_allowed() or not private.is_org_staff(p_org_id) or not ('reports:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Report scheduling requires workspace administration and report access';
  end if;
  select array_agg(distinct u) into recipients from unnest(p_recipient_ids) u;
  if p_name is null or length(btrim(p_name)) not between 1 and 100
    or p_cadence is null or p_cadence not in ('daily','weekly','monthly')
    or p_lang is null or p_lang not in ('th','en')
    or p_format is null or p_format not in ('csv','pdf') or not private.valid_report_filters(p_report_kind,p_filters)
    or p_starts_on is null or (p_starts_on < (now() at time zone 'Asia/Bangkok')::date and not exists(select 1 from public.report_schedules where id=p_id and org_id=p_org_id and starts_on=p_starts_on and cadence=p_cadence and archived_at is null))
    or p_starts_on > (now() at time zone 'Asia/Bangkok')::date+366
    or recipients is null or cardinality(recipients) not between 1 and 20
    or not private.report_definition_member(p_org_id,auth.uid(),p_report_kind,true)
    or exists(select 1 from unnest(recipients) u where u is null or not private.report_definition_member(p_org_id,u,p_report_kind)) then
    raise exception 'Invalid schedule or recipients without report access';
  end if;
  if p_id is null then
    insert into public.report_schedules(org_id,created_by,name,report_kind,report_filters,attachment_format,cadence,starts_on,next_run_on,recipient_ids,lang)
      values(p_org_id,auth.uid(),btrim(p_name),p_report_kind,p_filters,p_format,p_cadence,p_starts_on,p_starts_on,recipients,p_lang) returning id into result;
  else
    update public.report_schedules set created_by=auth.uid(),name=btrim(p_name),report_kind=p_report_kind,report_filters=p_filters,attachment_format=p_format,
      next_run_on=case when cadence=p_cadence and starts_on=p_starts_on then next_run_on else p_starts_on end,cadence=p_cadence,starts_on=p_starts_on,recipient_ids=recipients,lang=p_lang
      where id=p_id and org_id=p_org_id and archived_at is null returning id into result;
    if not found then raise exception 'Report schedule not found'; end if;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'report_schedule',result,case when p_id is null then 'created' else 'updated' end,'Saved a report email definition and schedule');
  return result;
end;
$$;
revoke all on function public.save_report_schedule(uuid,text,text,date,uuid[],text,text,jsonb,text,uuid) from public,anon,service_role;
grant execute on function public.save_report_schedule(uuid,text,text,date,uuid[],text,text,jsonb,text,uuid) to authenticated;

create or replace function public.set_report_schedule_enabled(p_org_id uuid,p_id uuid,p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.session_assurance_allowed() or not private.is_org_staff(p_org_id) or not ('reports:access'=any(public.my_permissions(p_org_id))) or p_enabled is null then
    raise exception 'Report scheduling requires workspace administration and report access';
  end if;
  update public.report_schedules set enabled=p_enabled where id=p_id and org_id=p_org_id and archived_at is null;
  if not found then raise exception 'Report schedule not found'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'report_schedule',p_id,'updated','Changed report schedule enabled state');
end;
$$;

create function public.archive_report_schedule(p_org_id uuid,p_id uuid)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.session_assurance_allowed() or not private.is_org_staff(p_org_id) or not ('reports:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Report scheduling requires workspace administration and report access';
  end if;
  update public.report_schedules set enabled=false,archived_at=now() where id=p_id and org_id=p_org_id and archived_at is null;
  if not found then raise exception 'Report schedule not found'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'report_schedule',p_id,'updated','Archived a report email schedule; retained delivery history');
end;
$$;
revoke all on function public.archive_report_schedule(uuid,uuid) from public,anon,service_role;
grant execute on function public.archive_report_schedule(uuid,uuid) to authenticated;

create or replace function public.claim_report_deliveries()
returns jsonb language plpgsql security definer set search_path='' as $$
declare s public.report_schedules; d public.report_deliveries; today date:=(now() at time zone 'Asia/Bangkok')::date; result jsonb:='[]';
begin
  for s in select * from public.report_schedules where enabled and archived_at is null and next_run_on<=today
    and now() >= (next_run_on+time '09:00') at time zone 'Asia/Bangkok'
    order by next_run_on,id limit 50 for update skip locked
  loop
    insert into public.report_deliveries(schedule_id,org_id,recipient_id,occurrence,schedule_revision)
      select s.id,s.org_id,u,s.next_run_on,s.revision from unnest(s.recipient_ids) u on conflict do nothing;
    -- Missed periods coalesce into one current report, not an email backlog.
    update public.report_schedules set next_run_on=private.next_report_date(s.starts_on,s.cadence,today) where id=s.id;
  end loop;
  for d in select * from public.report_deliveries where status in ('pending','sending','retry')
    and next_attempt_at<=now() and (lease_until is null or lease_until<=now())
    order by next_attempt_at,id limit 20 for update skip locked
  loop
    if d.attempts>=3 or d.first_attempt_at<=now()-interval '23 hours' then
      update public.report_deliveries set status='failed',payload=null,recipient_address=null,last_error='Retry limit or safe retry window reached',lease_token=null,lease_until=null where id=d.id;
      continue;
    end if;
    select * into s from public.report_schedules where id=d.schedule_id;
    if not s.enabled or s.archived_at is not null or d.schedule_revision<>s.revision or not(d.recipient_id=any(s.recipient_ids)) or not private.report_definition_member(s.org_id,s.created_by,s.report_kind,true) or not private.report_definition_member(s.org_id,d.recipient_id,s.report_kind) then
      update public.report_deliveries set status='skipped',payload=null,recipient_address=null,last_error='Schedule paused or report access revoked',lease_token=null,lease_until=null where id=d.id;
      continue;
    end if;
    update public.report_deliveries set status='sending',attempts=attempts+1,first_attempt_at=coalesce(first_attempt_at,now()),
      lease_token=gen_random_uuid(),lease_until=now()+interval '5 minutes' where id=d.id returning * into d;
    result:=result||jsonb_build_array(jsonb_build_object('id',d.id,'orgId',d.org_id,'leaseToken',d.lease_token,'occurrence',d.occurrence,'name',s.name,'lang',s.lang,'hasPayload',d.payload is not null,'orgName',(select name from public.organizations where id=s.org_id),'reportOn',d.report_on,'reportKind',s.report_kind,'format',s.attachment_format,'filters',s.report_filters));
  end loop;
  return result;
end;
$$;
revoke all on function public.claim_report_deliveries() from public,anon,authenticated;
grant execute on function public.claim_report_deliveries() to service_role;

create or replace function public.prepare_report_delivery(p_id uuid,p_lease uuid,p_payload jsonb)
returns jsonb language plpgsql security definer set search_path='' as $$
declare d public.report_deliveries; s public.report_schedules; address text;
begin
  select * into d from public.report_deliveries where id=p_id and lease_token=p_lease and status='sending' and lease_until>now() for update;
  if not found then return null; end if;
  select * into s from public.report_schedules where id=d.schedule_id;
  select email into address from auth.users where id=d.recipient_id and email_confirmed_at is not null and (banned_until is null or banned_until<=now());
  if not s.enabled or s.archived_at is not null or d.schedule_revision<>s.revision or not(d.recipient_id=any(s.recipient_ids)) or not private.report_definition_member(s.org_id,s.created_by,s.report_kind,true) or not private.report_definition_member(s.org_id,d.recipient_id,s.report_kind)
    or address is null or length(address)>320 or position(chr(64) in address)<2
    or (d.recipient_address is not null and d.recipient_address<>address) then
    update public.report_deliveries set status='skipped',payload=null,recipient_address=null,last_error='Report access or verified delivery address changed',lease_token=null,lease_until=null where id=d.id;
    return null;
  end if;
  if d.payload is null then
    if p_payload is null or jsonb_typeof(p_payload)<>'object' or octet_length(p_payload::text)>6000000 then raise exception 'Invalid report payload'; end if;
    update public.report_deliveries set payload=p_payload,recipient_address=address where id=d.id returning * into d;
  end if;
  return jsonb_build_object('to',address,'payload',d.payload);
end;
$$;
revoke all on function public.prepare_report_delivery(uuid,uuid,jsonb) from public,anon,authenticated;
grant execute on function public.prepare_report_delivery(uuid,uuid,jsonb) to service_role;


insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,'personal','unverified',true
from information_schema.columns c
where c.table_schema='public' and c.table_name in ('report_schedules','report_deliveries')
  and not exists(select 1 from public.privacy_classification p where p.table_name=c.table_name and p.column_name=c.column_name);
