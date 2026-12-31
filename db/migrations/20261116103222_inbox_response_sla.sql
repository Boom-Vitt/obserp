create table public.inbox_sla_policies (
  org_id uuid not null references public.organizations(id) on delete cascade,
  channel text not null check(channel in ('line','meta','shopee','tiktok','lazada')),
  enabled boolean not null default false,
  first_response_minutes integer not null check(first_response_minutes between 1 and 43200),
  resolution_minutes integer not null check(resolution_minutes between 1 and 43200),
  weekdays integer[] not null default array[1,2,3,4,5]
    check(cardinality(weekdays) between 1 and 7 and weekdays <@ array[1,2,3,4,5,6,7] and array_position(weekdays,null) is null),
  opens_at time not null default '09:00', closes_at time not null default '17:00',
  primary key(org_id,channel), check(opens_at<closes_at)
);
alter table public.inbox_sla_policies enable row level security;
alter table public.inbox_sla_policies force row level security;
revoke all on public.inbox_sla_policies from public,anon,authenticated,service_role,bbn_inbox_worker;
grant select on public.inbox_sla_policies to authenticated;
create policy inbox_sla_read on public.inbox_sla_policies for select to authenticated using(private.inbox_agent(org_id));

alter table public.inbox_threads add column sla_started_at timestamptz, add column closed_at timestamptz;
update public.inbox_threads set closed_at=updated_at where status='closed';
alter table public.inbox_messages add column delivered_at timestamptz;
update public.inbox_messages set delivered_at=happened_at where direction='out' and delivery='sent';
alter table public.inbox_messages alter column created_at set default clock_timestamp();
create function private.inbox_delivery_time() returns trigger language plpgsql set search_path='' as $$
begin
  if new.direction='out' and new.delivery='sent' and old.delivery<>'sent' then new.delivered_at:=clock_timestamp(); end if;
  return new;
end $$;
create trigger inbox_delivery_time before update of delivery on public.inbox_messages for each row execute function private.inbox_delivery_time();
revoke all on function private.inbox_delivery_time() from public,anon,authenticated,service_role,bbn_inbox_worker;
create function private.inbox_sla_lifecycle() returns trigger language plpgsql set search_path='' as $$
begin
  if new.status='closed' and old.status<>'closed' then new.closed_at:=clock_timestamp(); end if;
  if old.status='closed' and new.status<>'closed' then
    if new.sla_started_at is not distinct from old.sla_started_at then new.sla_started_at:=clock_timestamp(); end if;
    new.closed_at:=null;
  end if;
  return new;
end $$;
create trigger inbox_sla_lifecycle before update of status on public.inbox_threads for each row execute function private.inbox_sla_lifecycle();
revoke all on function private.inbox_sla_lifecycle() from public,anon,authenticated,service_role,bbn_inbox_worker;

create function private.inbox_business_minutes(p_start timestamptz,p_end timestamptz,p_weekdays integer[],p_opens time,p_closes time)
returns numeric language sql stable set search_path='' as $$
  select coalesce(sum(greatest(0,extract(epoch from (
    least(p_end,(day::date+p_closes) at time zone 'Asia/Bangkok')-
    greatest(p_start,(day::date+p_opens) at time zone 'Asia/Bangkok')))/60)),0)
  from generate_series((p_start at time zone 'Asia/Bangkok')::date::timestamp,
    (p_end at time zone 'Asia/Bangkok')::date::timestamp,interval '1 day') day
  where extract(isodow from day)::integer=any(p_weekdays) and p_end>p_start;
$$;
revoke all on function private.inbox_business_minutes(timestamptz,timestamptz,integer[],time,time) from public,anon,authenticated,service_role,bbn_inbox_worker;

create function public.save_inbox_sla_policy(p_org uuid,p_channel text,p_enabled boolean,p_first_response integer,p_resolution integer,p_weekdays integer[],p_opens time,p_closes time)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) or not private.is_org_staff(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  insert into public.inbox_sla_policies(org_id,channel,enabled,first_response_minutes,resolution_minutes,weekdays,opens_at,closes_at)
    values(p_org,p_channel,p_enabled,p_first_response,p_resolution,p_weekdays,p_opens,p_closes)
    on conflict(org_id,channel) do update set enabled=excluded.enabled,first_response_minutes=excluded.first_response_minutes,
      resolution_minutes=excluded.resolution_minutes,weekdays=excluded.weekdays,opens_at=excluded.opens_at,closes_at=excluded.closes_at;
end $$;

create function public.inbox_sla_status(p_org uuid,p_threads uuid[] default null)
returns table(thread_id uuid,channel text,first_inbound_at timestamptz,first_response_at timestamptz,resolved_at timestamptz,
  first_response_minutes integer,resolution_minutes integer,response_elapsed numeric,resolution_elapsed numeric,response_status text,resolution_status text,breached boolean)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  return query with starts as (
    select t.id,t.status,t.closed_at,p.*,min(greatest(least(m.happened_at,m.created_at),t.sla_started_at)) as started
    from public.inbox_threads t
    join public.inbox_identities i on i.org_id=t.org_id and i.thread_id=t.id
    join public.inbox_connections c on c.org_id=i.org_id and c.id=i.connection_id
    join public.inbox_sla_policies p on p.org_id=c.org_id and p.channel=c.channel and p.enabled
    join public.inbox_messages m on m.org_id=i.org_id and m.identity_id=i.id and m.direction='in'
      and (t.sla_started_at is null or m.created_at>=t.sla_started_at)
    where t.org_id=p_org and (p_threads is null or t.id=any(p_threads))
    group by t.id,p.org_id,p.channel
  ), responses as (
    select s.*,(
      select min(m.delivered_at) from public.inbox_messages m
      join public.inbox_identities i on i.org_id=m.org_id and i.id=m.identity_id
      join public.inbox_connections c on c.org_id=i.org_id and c.id=i.connection_id
      where i.org_id=p_org and i.thread_id=s.id and c.channel=s.channel and m.direction='out' and m.delivery='sent'
        and m.delivered_at>=s.started and (s.closed_at is null or m.delivered_at<=s.closed_at)
    ) as responded from starts s
  ), elapsed as (
    select r.*,
      private.inbox_business_minutes(r.started,coalesce(r.responded,r.closed_at,now()),r.weekdays,r.opens_at,r.closes_at) as response_time,
      private.inbox_business_minutes(r.started,coalesce(r.closed_at,now()),r.weekdays,r.opens_at,r.closes_at) as resolution_time
    from responses r
  )
  select e.id,e.channel,e.started,e.responded,e.closed_at,e.first_response_minutes,e.resolution_minutes,e.response_time,e.resolution_time,
    case when e.response_time>=e.first_response_minutes then 'breached' when e.responded is not null then 'met'
      when e.status='closed' then 'stopped' when e.response_time>=e.first_response_minutes*0.8 then 'warning' else 'running' end,
    case when e.resolution_time>=e.resolution_minutes then 'breached' when e.status='closed' then 'met'
      when e.resolution_time>=e.resolution_minutes*0.8 then 'warning' else 'running' end,
    e.status<>'closed' and (e.response_time>=e.first_response_minutes or e.resolution_time>=e.resolution_minutes)
  from elapsed e;
end $$;

create function public.inbox_breached_threads(p_org uuid)
returns setof public.inbox_threads language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  return query select t.* from public.inbox_threads t where t.org_id=p_org and exists(
    select 1 from public.inbox_sla_status(p_org) s where s.thread_id=t.id and s.breached)
    order by t.updated_at desc,t.id limit 100;
end $$;
revoke all on function public.save_inbox_sla_policy(uuid,text,boolean,integer,integer,integer[],time,time),public.inbox_sla_status(uuid,uuid[]),public.inbox_breached_threads(uuid) from public,anon,service_role,bbn_inbox_worker;
grant execute on function public.save_inbox_sla_policy(uuid,text,boolean,integer,integer,integer[],time,time),public.inbox_sla_status(uuid,uuid[]),public.inbox_breached_threads(uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('inbox_sla_policies','org_id','internal','unverified',true),
  ('inbox_sla_policies','channel','internal','unverified',true),
  ('inbox_sla_policies','enabled','internal','unverified',true),
  ('inbox_sla_policies','first_response_minutes','internal','unverified',true),
  ('inbox_sla_policies','resolution_minutes','internal','unverified',true),
  ('inbox_sla_policies','weekdays','internal','unverified',true),
  ('inbox_sla_policies','opens_at','internal','unverified',true),
  ('inbox_sla_policies','closes_at','internal','unverified',true),
  ('inbox_threads','sla_started_at','internal','unverified',true),
  ('inbox_threads','closed_at','internal','unverified',true),
  ('inbox_messages','delivered_at','internal','unverified',true);

create or replace function public.ingest_inbox_events(p_connection uuid,p_channel text,p_digest text,p_ciphertext text,p_events jsonb)
returns integer language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections; e jsonb; identity_row public.inbox_identities; thread uuid; inserted integer:=0; happened timestamptz; arrived timestamptz;
begin
  select * into c from public.inbox_connections where id=p_connection and channel=p_channel and enabled and status='connected' for update;
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  if p_events is null or jsonb_typeof(p_events)<>'array' then raise exception 'Invalid event batch'; end if;
  if jsonb_array_length(p_events)>1000 or octet_length(p_events::text)>262144 or p_ciphertext is null or octet_length(p_ciphertext)>1500000 or p_digest is null or p_digest !~ '^[a-f0-9]{64}$' then raise exception 'Invalid event batch'; end if;
  if exists(select 1 from public.inbox_raw_events where connection_id=c.id and digest=p_digest) then return 0; end if;
  insert into public.inbox_raw_events(org_id,connection_id,digest,ciphertext) values(c.org_id,c.id,p_digest,p_ciphertext);
  for e in select value from jsonb_array_elements(p_events) loop
    if jsonb_typeof(e)<>'object' or e->>'id' is null or e->>'userId' is null or e->>'conversationId' is null or e->>'kind' is null or e->>'text' is null or e->>'timestamp' is null then raise exception 'Missing event fields'; end if;
    if length(e->>'id') not between 1 and 512 or length(e->>'userId') not between 1 and 512 or length(e->>'conversationId') not between 1 and 512 or e->>'kind' not in ('text','image','unsupported') or length(e->>'text')>16000 then raise exception 'Invalid event'; end if;
    if exists(select 1 from public.inbox_messages where connection_id=c.id and platform_id=e->>'id') then continue; end if;
    happened:=to_timestamp((e->>'timestamp')::numeric/1000);
    if happened<now()-interval '7 days' or happened>now()+interval '5 minutes' then raise exception 'Event outside replay window'; end if;
    select * into identity_row from public.inbox_identities where connection_id=c.id and user_id=e->>'userId' and conversation_id=e->>'conversationId';
    if not found then
      select thread_id into thread from public.inbox_identities where org_id=c.org_id and connection_id=c.id and user_id=e->>'userId' order by id limit 1;
      if not found then insert into public.inbox_threads(org_id,title) values(c.org_id,left(e->>'userId',200)) returning id into thread; end if;
      insert into public.inbox_identities(org_id,connection_id,thread_id,user_id,conversation_id,display_name)
        values(c.org_id,c.id,thread,e->>'userId',e->>'conversationId',left(coalesce(e->>'displayName',''),200)) returning * into identity_row;
    end if;
    insert into public.inbox_messages(org_id,identity_id,connection_id,platform_id,direction,kind,body,delivery,happened_at)
      values(c.org_id,identity_row.id,c.id,e->>'id','in',e->>'kind',e->>'text','received',happened) returning created_at into arrived;
    update public.inbox_threads set updated_at=greatest(updated_at,happened),last_inbound_at=greatest(last_inbound_at,happened),
      sla_started_at=case when status='closed' then arrived else sla_started_at end,
      status=case when status='closed' then 'open' else status end where org_id=c.org_id and id=identity_row.thread_id;
    inserted:=inserted+1;
  end loop;
  delete from public.inbox_raw_events where connection_id=c.id and expires_at<=now();
  return inserted;
end $$;
