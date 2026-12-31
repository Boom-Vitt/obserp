-- Saved operational report definitions and bounded, per-member email delivery.
create table public.report_schedules (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  created_by uuid not null references auth.users(id),
  name text not null check (length(btrim(name)) between 1 and 100),
  report_kind text not null default 'operational' check (report_kind = 'operational'),
  cadence text not null check (cadence in ('daily','weekly','monthly')),
  starts_on date not null,
  next_run_on date not null,
  recipient_ids uuid[] not null check (cardinality(recipient_ids) between 1 and 20),
  lang text not null check (lang in ('th','en')),
  enabled boolean not null default true,
  created_at timestamptz not null default now()
);
create index report_schedules_due on public.report_schedules(next_run_on) where enabled;
create index report_schedules_org on public.report_schedules(org_id);
create index report_schedules_creator on public.report_schedules(created_by);
create table public.report_deliveries (
  id uuid primary key default gen_random_uuid(),
  schedule_id uuid not null references public.report_schedules(id) on delete cascade,
  org_id uuid not null references public.organizations(id) on delete cascade,
  -- Historical identity must survive account deletion so revoked deliveries can be logged.
  recipient_id uuid not null,
  occurrence date not null,
  status text not null default 'pending' check (status in ('pending','sending','retry','sent','skipped','failed')),
  attempts integer not null default 0,
  next_attempt_at timestamptz not null default now(),
  first_attempt_at timestamptz,
  lease_token uuid,
  lease_until timestamptz,
  payload jsonb,
  recipient_address text,
  last_error text,
  sent_at timestamptz,
  unique(schedule_id, occurrence, recipient_id)
);
create index report_deliveries_due on public.report_deliveries(next_attempt_at) where status in ('pending','sending','retry');
create index report_deliveries_org on public.report_deliveries(org_id);
create index report_deliveries_recipient on public.report_deliveries(recipient_id);

create function private.report_member(p_org uuid,p_user uuid,p_manager boolean default false)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships m
    join public.user_roles ur on ur.org_id=m.org_id and ur.user_id=m.user_id
    join public.role_permissions rp on rp.role_key=ur.role_key and rp.permission_key='reports:access'
    where m.org_id=p_org and m.user_id=p_user and (not p_manager or m.role in ('owner','admin')));
$$;
revoke all on function private.report_member(uuid,uuid,boolean) from public,anon,authenticated,service_role;

alter table public.report_schedules enable row level security;
alter table public.report_deliveries enable row level security;
create policy report_schedules_read on public.report_schedules for select to authenticated
  using(private.is_org_staff(org_id) and 'reports:access'=any(public.my_permissions(org_id)));
create policy report_deliveries_read on public.report_deliveries for select to authenticated
  using(private.is_org_staff(org_id) and 'reports:access'=any(public.my_permissions(org_id)));
revoke all on public.report_schedules,public.report_deliveries from anon,authenticated;
grant select on public.report_schedules to authenticated;
-- Report bytes and delivery addresses are private worker state, not history UI data.
grant select(id,schedule_id,org_id,recipient_id,occurrence,status,attempts,last_error,sent_at) on public.report_deliveries to authenticated;
grant all on public.report_schedules,public.report_deliveries to service_role;

create function public.save_report_schedule(p_org_id uuid,p_name text,p_cadence text,p_starts_on date,p_recipient_ids uuid[],p_lang text)
returns uuid language plpgsql security definer set search_path='' as $$
declare result uuid; recipients uuid[];
begin
  if not private.is_org_staff(p_org_id) or not ('reports:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Report scheduling requires workspace administration and report access';
  end if;
  select array_agg(distinct u) into recipients from unnest(p_recipient_ids) u;
  if p_name is null or length(btrim(p_name)) not between 1 and 100
    or p_cadence is null or p_cadence not in ('daily','weekly','monthly')
    or p_lang is null or p_lang not in ('th','en')
    or p_starts_on is null or p_starts_on < (now() at time zone 'Asia/Bangkok')::date
    or p_starts_on > (now() at time zone 'Asia/Bangkok')::date+366
    or recipients is null or cardinality(recipients) not between 1 and 20
    or exists(select 1 from unnest(recipients) u where u is null or not private.report_member(p_org_id,u)) then
    raise exception 'Invalid schedule or recipients without report access';
  end if;
  insert into public.report_schedules(org_id,created_by,name,cadence,starts_on,next_run_on,recipient_ids,lang)
    values(p_org_id,auth.uid(),btrim(p_name),p_cadence,p_starts_on,p_starts_on,recipients,p_lang) returning id into result;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'report_schedule',result,'created','Saved an operational report email schedule');
  return result;
end;
$$;
revoke all on function public.save_report_schedule(uuid,text,text,date,uuid[],text) from public,anon,service_role;
grant execute on function public.save_report_schedule(uuid,text,text,date,uuid[],text) to authenticated;

create function public.set_report_schedule_enabled(p_org_id uuid,p_id uuid,p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) or not ('reports:access'=any(public.my_permissions(p_org_id))) or p_enabled is null then
    raise exception 'Report scheduling requires workspace administration and report access';
  end if;
  update public.report_schedules set enabled=p_enabled where id=p_id and org_id=p_org_id;
  if not found then raise exception 'Report schedule not found'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'report_schedule',p_id,'updated','Changed report schedule enabled state');
end;
$$;
revoke all on function public.set_report_schedule_enabled(uuid,uuid,boolean) from public,anon,service_role;
grant execute on function public.set_report_schedule_enabled(uuid,uuid,boolean) to authenticated;

create function private.next_report_date(p_start date,p_cadence text,p_after date)
returns date language plpgsql immutable set search_path='' as $$
declare d date; month_start date;
begin
  if p_cadence='daily' then return p_after+1; end if;
  if p_cadence='weekly' then return p_start+(((p_after-p_start)/7)+1)*7; end if;
  month_start:=date_trunc('month',p_after)::date;
  d:=month_start+least(extract(day from p_start)::integer,extract(day from month_start+interval '1 month - 1 day')::integer)-1;
  if d>p_after then return d; end if;
  month_start:=(month_start+interval '1 month')::date;
  d:=month_start+least(extract(day from p_start)::integer,extract(day from month_start+interval '1 month - 1 day')::integer)-1;
  return d;
end;
$$;
revoke all on function private.next_report_date(date,text,date) from public,anon,authenticated,service_role;

create function public.claim_report_deliveries()
returns jsonb language plpgsql security definer set search_path='' as $$
declare s public.report_schedules; d public.report_deliveries; today date:=(now() at time zone 'Asia/Bangkok')::date; result jsonb:='[]';
begin
  for s in select * from public.report_schedules where enabled and next_run_on<=today
    and now() >= (next_run_on+time '09:00') at time zone 'Asia/Bangkok'
    order by next_run_on,id limit 50 for update skip locked
  loop
    insert into public.report_deliveries(schedule_id,org_id,recipient_id,occurrence)
      select s.id,s.org_id,u,s.next_run_on from unnest(s.recipient_ids) u on conflict do nothing;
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
    if not s.enabled or not private.report_member(s.org_id,s.created_by,true) or not private.report_member(s.org_id,d.recipient_id) then
      update public.report_deliveries set status='skipped',payload=null,recipient_address=null,last_error='Schedule paused or report access revoked',lease_token=null,lease_until=null where id=d.id;
      continue;
    end if;
    update public.report_deliveries set status='sending',attempts=attempts+1,first_attempt_at=coalesce(first_attempt_at,now()),
      lease_token=gen_random_uuid(),lease_until=now()+interval '5 minutes' where id=d.id returning * into d;
    result:=result||jsonb_build_array(jsonb_build_object('id',d.id,'orgId',d.org_id,'leaseToken',d.lease_token,'occurrence',d.occurrence,'name',s.name,'lang',s.lang,'hasPayload',d.payload is not null));
  end loop;
  return result;
end;
$$;
revoke all on function public.claim_report_deliveries() from public,anon,authenticated;
grant execute on function public.claim_report_deliveries() to service_role;

create function public.prepare_report_delivery(p_id uuid,p_lease uuid,p_payload jsonb)
returns jsonb language plpgsql security definer set search_path='' as $$
declare d public.report_deliveries; s public.report_schedules; address text;
begin
  select * into d from public.report_deliveries where id=p_id and lease_token=p_lease and status='sending' and lease_until>now() for update;
  if not found then return null; end if;
  select * into s from public.report_schedules where id=d.schedule_id;
  select email into address from auth.users where id=d.recipient_id and email_confirmed_at is not null and (banned_until is null or banned_until<=now());
  if not s.enabled or not private.report_member(s.org_id,s.created_by,true) or not private.report_member(s.org_id,d.recipient_id)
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

create function public.finish_report_delivery(p_id uuid,p_lease uuid,p_success boolean)
returns boolean language plpgsql security definer set search_path='' as $$
begin
  update public.report_deliveries set status=case when p_success then 'sent' when attempts<3 and first_attempt_at>now()-interval '23 hours' then 'retry' else 'failed' end,
    sent_at=case when p_success then now() else null end,
    payload=case when not p_success and attempts<3 and first_attempt_at>now()-interval '23 hours' then payload else null end,
    recipient_address=case when not p_success and attempts<3 and first_attempt_at>now()-interval '23 hours' then recipient_address else null end,
    last_error=case when p_success then null else 'Delivery unsuccessful or uncertain' end,
    next_attempt_at=now()+interval '10 minutes',lease_token=null,lease_until=null
    where id=p_id and lease_token=p_lease and status='sending';
  return found;
end;
$$;
revoke all on function public.finish_report_delivery(uuid,uuid,boolean) from public,anon,authenticated;
grant execute on function public.finish_report_delivery(uuid,uuid,boolean) to service_role;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,
  case when column_name in ('payload','recipient_address','lease_token') then 'sensitive' else 'personal' end,
  'unverified',true
from information_schema.columns
where table_schema='public' and table_name in ('report_schedules','report_deliveries');
