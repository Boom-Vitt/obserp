-- A cycle keeps the policy that was in force when its first inbound arrived.
alter table public.inbox_sla_policies
  drop constraint inbox_sla_policies_check,
  add constraint inbox_sla_hours check(opens_at<>closes_at and opens_at<'24:00'::time),
  add column timezone text not null default 'Asia/Bangkok',
  add column holidays date[] not null default '{}'
    check(cardinality(holidays)<=366 and array_position(holidays,null) is null);

create function private.inbox_business_minutes(p_start timestamptz,p_end timestamptz,p_weekdays integer[],p_opens time,p_closes time,p_timezone text,p_holidays date[])
returns numeric language sql stable set search_path='' as $$
  with shifts as (
    select day::date as day,
      (day::date+p_opens) at time zone p_timezone as opens,
      (day::date+(case when p_closes<p_opens then 1 else 0 end)+p_closes) at time zone p_timezone as closes
    from generate_series(((p_start at time zone p_timezone)::date-1)::timestamp,
      (p_end at time zone p_timezone)::date::timestamp,interval '1 day') day
    where extract(isodow from day)::integer=any(p_weekdays) and p_end>p_start
  ), portions as (
    select s.opens,s.closes,d::date as local_day
    from shifts s cross join lateral generate_series(s.day::timestamp,(s.day+1)::timestamp,interval '1 day') d
    where not d::date=any(p_holidays)
  )
  select coalesce(sum(greatest(0,extract(epoch from (
    least(p_end,closes,(local_day+1)::timestamp at time zone p_timezone)-
    greatest(p_start,opens,local_day::timestamp at time zone p_timezone)))/60)),0) from portions;
$$;
create or replace function private.inbox_business_minutes(p_start timestamptz,p_end timestamptz,p_weekdays integer[],p_opens time,p_closes time)
returns numeric language sql stable set search_path='' as $$
  select private.inbox_business_minutes(p_start,p_end,p_weekdays,p_opens,p_closes,'Asia/Bangkok','{}');
$$;
revoke all on function private.inbox_business_minutes(timestamptz,timestamptz,integer[],time,time,text,date[]) from public,anon,authenticated,service_role,bbn_inbox_worker;

create table public.inbox_sla_cycles (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  identity_id uuid not null,
  channel text not null check(channel in ('line','meta','shopee','tiktok','lazada')),
  started_at timestamptz not null,
  responded_at timestamptz,
  resolved_at timestamptz,
  first_response_minutes integer not null check(first_response_minutes between 1 and 43200),
  resolution_minutes integer not null check(resolution_minutes between 1 and 43200),
  weekdays integer[] not null check(cardinality(weekdays) between 1 and 7 and weekdays<@array[1,2,3,4,5,6,7] and array_position(weekdays,null) is null),
  opens_at time not null, closes_at time not null check(opens_at<>closes_at and opens_at<'24:00'::time),
  timezone text not null,
  holidays date[] not null,
  estimated boolean not null default false,
  unique(org_id,id),
  foreign key(org_id,identity_id) references public.inbox_identities(org_id,id) on delete cascade,
  check(responded_at is null or responded_at>=started_at),
  check(resolved_at is null or resolved_at>=started_at)
);
create index inbox_sla_cycles_identity on public.inbox_sla_cycles(org_id,identity_id,started_at desc,id);
create unique index inbox_sla_cycles_open on public.inbox_sla_cycles(org_id,identity_id) where resolved_at is null;
alter table public.inbox_sla_cycles enable row level security;
alter table public.inbox_sla_cycles force row level security;
revoke all on public.inbox_sla_cycles from public,anon,authenticated,service_role,bbn_inbox_worker;
grant select on public.inbox_sla_cycles to authenticated;
create policy inbox_sla_cycles_read on public.inbox_sla_cycles for select to authenticated using(private.inbox_agent(org_id));
insert into private.guardrail_table_rules values
  ('public','inbox_sla_cycles','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Immutable channel policy and cycle history');
create policy guardrail_session on public.inbox_sla_cycles as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.inbox_sla_cycles as restrictive for select to authenticated
  using(private.has_any_module(org_id,'{crm_inbox}'::text[]));
create policy guardrail_module_insert on public.inbox_sla_cycles as restrictive for insert to authenticated
  with check(private.has_any_module(org_id,'{crm_inbox}'::text[]));
create policy guardrail_module_update on public.inbox_sla_cycles as restrictive for update to authenticated
  using(private.has_any_module(org_id,'{crm_inbox}'::text[])) with check(private.has_any_module(org_id,'{crm_inbox}'::text[]));
create policy guardrail_module_delete on public.inbox_sla_cycles as restrictive for delete to authenticated
  using(private.has_any_module(org_id,'{crm_inbox}'::text[]));

-- Existing records have no policy history. Only their latest cycle can be estimated.
create function private.inbox_sla_backfill(p_org uuid,p_channel text)
returns void language sql security definer set search_path='' as $$
  insert into public.inbox_sla_cycles(org_id,identity_id,channel,started_at,responded_at,resolved_at,
    first_response_minutes,resolution_minutes,weekdays,opens_at,closes_at,timezone,holidays,estimated)
  select i.org_id,i.id,c.channel,s.started,r.responded,case when t.closed_at is not null then greatest(t.closed_at,s.started) end,
    p.first_response_minutes,p.resolution_minutes,p.weekdays,p.opens_at,p.closes_at,p.timezone,p.holidays,true
  from public.inbox_identities i
  join public.inbox_connections c on c.org_id=i.org_id and c.id=i.connection_id
  join public.inbox_threads t on t.org_id=i.org_id and t.id=i.thread_id
  join public.inbox_sla_policies p on p.org_id=i.org_id and p.channel=c.channel and p.enabled
  cross join lateral (select min(greatest(least(m.happened_at,m.created_at),t.sla_started_at)) as started
    from public.inbox_messages m where m.org_id=i.org_id and m.identity_id=i.id and m.direction='in'
      and (t.sla_started_at is null or m.created_at>=t.sla_started_at)) s
  cross join lateral (select min(m.delivered_at) as responded
    from public.inbox_messages m join public.inbox_identities ri on ri.org_id=m.org_id and ri.id=m.identity_id
    join public.inbox_connections rc on rc.org_id=ri.org_id and rc.id=ri.connection_id
    where ri.org_id=i.org_id and ri.thread_id=i.thread_id and rc.channel=c.channel and m.direction='out' and m.delivery='sent'
      and m.delivered_at>=s.started and (t.closed_at is null or m.delivered_at<=t.closed_at)) r
  where i.org_id=p_org and c.channel=p_channel and s.started is not null
    and not exists(select 1 from public.inbox_sla_cycles x where x.org_id=i.org_id and x.identity_id=i.id
      and (t.sla_started_at is null or x.started_at>=t.sla_started_at))
  on conflict do nothing;
$$;
revoke all on function private.inbox_sla_backfill(uuid,text) from public,anon,authenticated,service_role,bbn_inbox_worker;
select private.inbox_sla_backfill(org_id,channel) from public.inbox_sla_policies where enabled;

drop function public.save_inbox_sla_policy(uuid,text,boolean,integer,integer,integer[],time,time);
create function public.save_inbox_sla_policy(p_org uuid,p_channel text,p_enabled boolean,p_first_response integer,p_resolution integer,p_weekdays integer[],p_opens time,p_closes time,p_timezone text default 'Asia/Bangkok',p_holidays date[] default '{}')
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) or not private.is_org_staff(p_org) or not private.has_any_module(p_org,array['crm_inbox']) then
    raise exception 'Not permitted' using errcode='42501';
  end if;
  if p_timezone is null or length(p_timezone)>100 or not exists(select 1 from pg_catalog.pg_timezone_names where name=p_timezone
    and (name='UTC' or name like '%/%') and name not like 'posix/%' and name not like 'right/%')
    or p_holidays is null or cardinality(p_holidays)>366 or array_position(p_holidays,null) is not null
    or exists(select 1 from unnest(p_holidays) d where not isfinite(d)) then
    raise exception 'Invalid business calendar' using errcode='23514';
  end if;
  insert into public.inbox_sla_policies(org_id,channel,enabled,first_response_minutes,resolution_minutes,weekdays,opens_at,closes_at,timezone,holidays)
    values(p_org,p_channel,p_enabled,p_first_response,p_resolution,p_weekdays,p_opens,p_closes,p_timezone,p_holidays)
    on conflict(org_id,channel) do update set enabled=excluded.enabled,first_response_minutes=excluded.first_response_minutes,
      resolution_minutes=excluded.resolution_minutes,weekdays=excluded.weekdays,opens_at=excluded.opens_at,closes_at=excluded.closes_at,
      timezone=excluded.timezone,holidays=excluded.holidays;
  perform private.inbox_sla_backfill(p_org,p_channel);
end $$;
revoke all on function public.save_inbox_sla_policy(uuid,text,boolean,integer,integer,integer[],time,time,text,date[]) from public,anon,service_role,bbn_inbox_worker;
grant execute on function public.save_inbox_sla_policy(uuid,text,boolean,integer,integer,integer[],time,time,text,date[]) to authenticated;

create function private.inbox_sla_message()
returns trigger language plpgsql security definer set search_path='' as $$
declare ident public.inbox_identities; thread public.inbox_threads; policy public.inbox_sla_policies; chan text; started timestamptz;
begin
  select * into ident from public.inbox_identities where org_id=new.org_id and id=new.identity_id;
  select * into thread from public.inbox_threads where org_id=ident.org_id and id=ident.thread_id for update;
  select channel into chan from public.inbox_connections where org_id=ident.org_id and id=ident.connection_id;
  if tg_op='INSERT' and new.direction='in' then
    select * into policy from public.inbox_sla_policies where org_id=new.org_id and channel=chan and enabled;
    if found then
      started:=greatest(least(new.happened_at,new.created_at),case when thread.status='closed' or exists(
        select 1 from public.inbox_sla_cycles c where c.org_id=new.org_id and c.identity_id=new.identity_id and c.resolved_at is not null
      ) then new.created_at else thread.sla_started_at end);
      insert into public.inbox_sla_cycles(org_id,identity_id,channel,started_at,first_response_minutes,resolution_minutes,weekdays,opens_at,closes_at,timezone,holidays)
        values(new.org_id,new.identity_id,chan,started,policy.first_response_minutes,policy.resolution_minutes,policy.weekdays,policy.opens_at,policy.closes_at,policy.timezone,policy.holidays)
        on conflict(org_id,identity_id) where resolved_at is null do nothing;
    end if;
  end if;
  if new.direction='out' and new.delivery='sent' and new.delivered_at is not null and thread.status<>'closed' then
    update public.inbox_sla_cycles s set responded_at=least(s.responded_at,new.delivered_at)
    from public.inbox_identities i
    where i.org_id=ident.org_id and i.thread_id=ident.thread_id and s.org_id=i.org_id and s.identity_id=i.id
      and s.channel=chan and s.resolved_at is null and s.started_at<=new.delivered_at;
  end if;
  return null;
end $$;
create trigger inbox_sla_message after insert or update of delivery,delivered_at on public.inbox_messages
  for each row execute function private.inbox_sla_message();
revoke all on function private.inbox_sla_message() from public,anon,authenticated,service_role,bbn_inbox_worker;

create function private.inbox_sla_close()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if new.status='closed' and old.status<>'closed' then
    update public.inbox_sla_cycles c set resolved_at=greatest(new.closed_at,c.started_at)
    from public.inbox_identities i where i.org_id=new.org_id and i.thread_id=new.id
      and c.org_id=i.org_id and c.identity_id=i.id and c.resolved_at is null;
  end if;
  return null;
end $$;
create trigger inbox_sla_close after update of status on public.inbox_threads for each row execute function private.inbox_sla_close();
revoke all on function private.inbox_sla_close() from public,anon,authenticated,service_role,bbn_inbox_worker;

create function private.inbox_sla_move()
returns trigger language plpgsql security definer set search_path='' as $$
declare closed timestamptz;
begin
  select closed_at into closed from public.inbox_threads where org_id=new.org_id and id=new.thread_id and status='closed';
  if found then
    update public.inbox_sla_cycles set resolved_at=greatest(clock_timestamp(),started_at)
      where org_id=new.org_id and identity_id=new.id and resolved_at is null;
  end if;
  return null;
end $$;
create trigger inbox_sla_move after update of thread_id on public.inbox_identities
  for each row when(old.thread_id is distinct from new.thread_id) execute function private.inbox_sla_move();
revoke all on function private.inbox_sla_move() from public,anon,authenticated,service_role,bbn_inbox_worker;

create view private.inbox_sla_clock as
with elapsed as (
  select c.*,i.thread_id,t.status,
    c.id=(select x.id from public.inbox_sla_cycles x where x.org_id=c.org_id and x.identity_id=c.identity_id order by (x.resolved_at is null) desc,x.started_at desc,x.id desc limit 1)
      and (t.status='closed' or c.resolved_at is null) as current_cycle,
    private.inbox_business_minutes(c.started_at,coalesce(c.responded_at,c.resolved_at,now()),c.weekdays,c.opens_at,c.closes_at,c.timezone,c.holidays) as response_elapsed,
    private.inbox_business_minutes(c.started_at,coalesce(c.resolved_at,now()),c.weekdays,c.opens_at,c.closes_at,c.timezone,c.holidays) as resolution_elapsed
  from public.inbox_sla_cycles c join public.inbox_identities i on i.org_id=c.org_id and i.id=c.identity_id
  join public.inbox_threads t on t.org_id=i.org_id and t.id=i.thread_id
)
select e.*,
  case when e.response_elapsed>=e.first_response_minutes then 'breached' when e.responded_at is not null then 'met'
    when e.resolved_at is not null then 'stopped' when e.response_elapsed>=e.first_response_minutes*0.8 then 'warning' else 'running' end as response_status,
  case when e.resolution_elapsed>=e.resolution_minutes then 'breached' when e.resolved_at is not null then 'met'
    when e.resolution_elapsed>=e.resolution_minutes*0.8 then 'warning' else 'running' end as resolution_status,
  e.resolved_at is null and e.status<>'closed' and (e.response_elapsed>=e.first_response_minutes or e.resolution_elapsed>=e.resolution_minutes) as breached
from elapsed e;
revoke all on private.inbox_sla_clock from public,anon,authenticated,service_role,bbn_inbox_worker;

create or replace function public.inbox_sla_status(p_org uuid,p_threads uuid[] default null)
returns table(thread_id uuid,channel text,first_inbound_at timestamptz,first_response_at timestamptz,resolved_at timestamptz,
  first_response_minutes integer,resolution_minutes integer,response_elapsed numeric,resolution_elapsed numeric,response_status text,resolution_status text,breached boolean)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) or not private.has_any_module(p_org,array['crm_inbox']) then raise exception 'Not permitted' using errcode='42501'; end if;
  return query select distinct on(c.thread_id,c.channel) c.thread_id,c.channel,c.started_at,c.responded_at,c.resolved_at,
    c.first_response_minutes,c.resolution_minutes,c.response_elapsed,c.resolution_elapsed,c.response_status,c.resolution_status,c.breached
    from private.inbox_sla_clock c where c.org_id=p_org and c.current_cycle and (p_threads is null or c.thread_id=any(p_threads))
    order by c.thread_id,c.channel,c.breached desc,
      greatest(c.response_elapsed/c.first_response_minutes,c.resolution_elapsed/c.resolution_minutes) desc,c.started_at,c.id;
end $$;

create function public.inbox_sla_history(p_org uuid,p_thread uuid)
returns table(cycle_id uuid,identity_id uuid,thread_id uuid,channel text,first_inbound_at timestamptz,first_response_at timestamptz,resolved_at timestamptz,
  first_response_minutes integer,resolution_minutes integer,response_elapsed numeric,resolution_elapsed numeric,response_status text,resolution_status text,breached boolean,
  weekdays integer[],opens_at time,closes_at time,timezone text,holidays date[],estimated boolean)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) or not private.has_any_module(p_org,array['crm_inbox']) then raise exception 'Not permitted' using errcode='42501'; end if;
  return query select c.id,c.identity_id,c.thread_id,c.channel,c.started_at,c.responded_at,c.resolved_at,
    c.first_response_minutes,c.resolution_minutes,c.response_elapsed,c.resolution_elapsed,c.response_status,c.resolution_status,c.breached,
    c.weekdays,c.opens_at,c.closes_at,c.timezone,c.holidays,c.estimated
    from private.inbox_sla_clock c where c.org_id=p_org and c.thread_id=p_thread order by c.started_at desc,c.id limit 100;
end $$;
revoke all on function public.inbox_sla_history(uuid,uuid) from public,anon,service_role,bbn_inbox_worker;
grant execute on function public.inbox_sla_history(uuid,uuid) to authenticated;

alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check(event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check(event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached'));

create table private.inbox_sla_notifications (
  org_id uuid not null,cycle_id uuid not null,recipient_id uuid not null,
  metric text not null check(metric in ('response','resolution')),
  threshold text not null check(threshold in ('warning','breached')),
  emitted_at timestamptz not null default now(),
  primary key(cycle_id,metric,threshold,recipient_id),
  foreign key(org_id,cycle_id) references public.inbox_sla_cycles(org_id,id) on delete cascade,
  foreign key(org_id,recipient_id) references public.memberships(org_id,user_id) on delete cascade
);
create index inbox_sla_notifications_cycle on private.inbox_sla_notifications(org_id,cycle_id);
create index inbox_sla_notifications_recipient on private.inbox_sla_notifications(org_id,recipient_id);
alter table private.inbox_sla_notifications enable row level security;
alter table private.inbox_sla_notifications force row level security;
revoke all on private.inbox_sla_notifications from public,anon,authenticated,service_role,bbn_inbox_worker;

create function private.inbox_sla_recipient_allowed(p_org uuid,p_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user and m.deactivated_at is null and m.role in ('owner','admin','member'))
    and not exists(select 1 from unnest(array['crm_inbox:access','notifications:access']) needed where not exists(
      select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key=needed));
$$;
revoke all on function private.inbox_sla_recipient_allowed(uuid,uuid) from public,anon,authenticated,service_role,bbn_inbox_worker;

create function public.dispatch_inbox_sla_notifications()
returns integer language plpgsql security definer set search_path='' as $$
declare due record; emitted integer:=0;
begin
  if not pg_try_advisory_xact_lock(hashtextextended('inbox-sla-notifications',0)) then return 0; end if;
  for due in select c.*,m.user_id as recipient,v.metric,v.threshold,'inbox_sla_'||v.threshold as event
    from private.inbox_sla_clock c
    join public.inbox_threads t on t.org_id=c.org_id and t.id=c.thread_id
    cross join lateral (values
      ('response',case when c.responded_at is null then c.response_status end),
      ('resolution',c.resolution_status)) v(metric,threshold)
    join public.memberships m on m.org_id=c.org_id and private.inbox_sla_recipient_allowed(m.org_id,m.user_id)
      and (m.user_id=t.assigned_to or (not private.inbox_sla_recipient_allowed(c.org_id,t.assigned_to) and m.role in ('owner','admin')))
    where c.current_cycle and c.resolved_at is null and t.status<>'closed'
      and v.threshold in ('warning','breached')
      and not exists(select 1 from public.notification_preferences p
        where p.org_id=m.org_id and p.user_id=m.user_id and p.event='inbox_sla_'||v.threshold and not p.in_app)
      and not exists(select 1 from private.inbox_sla_notifications n where n.cycle_id=c.id and n.recipient_id=m.user_id
        and n.metric=v.metric and n.threshold=v.threshold)
    order by c.started_at,c.id,m.user_id,v.metric limit 500
  loop
    insert into private.inbox_sla_notifications(org_id,cycle_id,recipient_id,metric,threshold)
      values(due.org_id,due.id,due.recipient,due.metric,due.threshold) on conflict do nothing;
    if found then
      perform private.notify(due.org_id,due.recipient,null,due.event,
        due.channel||' · '||case when due.metric='response' then 'First response / ตอบครั้งแรก' else 'Resolution / แก้ไขสำเร็จ' end,
        '/crm/inbox?thread='||due.thread_id);
      emitted:=emitted+1;
    end if;
  end loop;
  return emitted;
end $$;
revoke all on function public.dispatch_inbox_sla_notifications() from public,anon,authenticated,service_role;
grant execute on function public.dispatch_inbox_sla_notifications() to bbn_inbox_worker;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'inbox_sla_cycles',column_name,'internal','unverified',true from information_schema.columns
where table_schema='public' and table_name='inbox_sla_cycles';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('inbox_sla_policies','timezone','internal','unverified',true),
  ('inbox_sla_policies','holidays','internal','unverified',true);
