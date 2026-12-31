begin;
-- Keep sign-ins from falling between the history backfill and trigger replacement.
lock table auth.sessions in share row exclusive mode;

create table private.native_session_accounts (
  user_id uuid primary key references auth.users(id) on delete cascade
);
insert into private.native_session_accounts(user_id) select distinct user_id from auth.sessions on conflict do nothing;
insert into private.native_session_accounts(user_id) select id from auth.users where last_sign_in_at is not null on conflict do nothing;

create table private.account_devices (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references auth.users(id) on delete cascade,
  device_hash text not null check(device_hash ~ '^[a-f0-9]{64}$'),
  last_seen_at timestamptz not null default now(),
  unique(user_id,device_hash),
  unique(id,user_id)
);
create table private.account_session_devices (
  session_id uuid primary key references auth.sessions(id) on delete cascade,
  device_id uuid not null,
  user_id uuid not null,
  foreign key(device_id,user_id) references private.account_devices(id,user_id) on delete cascade
);
create index account_session_devices_device on private.account_session_devices(device_id,user_id);

create table private.sign_in_email_deliveries (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references auth.users(id) on delete cascade,
  source_session uuid not null,
  available_at timestamptz not null default now(),
  expires_at timestamptz not null default now()+interval '1 day',
  attempts integer not null default 0,
  lease_token uuid,
  unique(user_id,source_session)
);
create index sign_in_email_deliveries_due on private.sign_in_email_deliveries(available_at);
do $$
declare t text;
begin
  foreach t in array array['native_session_accounts','account_devices','account_session_devices','sign_in_email_deliveries'] loop
    execute format('alter table private.%I enable row level security',t);
    execute format('alter table private.%I force row level security',t);
    execute format('revoke all on private.%I from public,anon,authenticated,service_role',t);
  end loop;
end;
$$;

create or replace function private.session_assurance_allowed()
returns boolean language sql stable security definer set search_path='' as $$
  select case
    when session_user in ('postgres','boombignose') and pg_catalog.current_setting('role',true) in ('none','postgres','boombignose') then true
    when (select auth.uid()) is null then false
    when not ((select auth.jwt()) ? 'session_id') and exists(
      select 1 from private.native_session_accounts a where a.user_id=(select auth.uid())
    ) then false
    when (select auth.jwt()) ? 'session_id' and not exists(
      select 1 from auth.sessions s where s.user_id=(select auth.uid()) and s.id::text=(select auth.jwt()->>'session_id')
        and (s.not_after is null or s.not_after>now())
    ) then false
    when (select auth.jwt()->>'aal')='aal2' then true
    when (select auth.jwt()->>'aal')='aal1' then not exists(
      select 1 from auth.mfa_factors f where f.user_id=(select auth.uid()) and f.status='verified'
    )
    else false
  end;
$$;

create function public.register_my_session_device(p_device_hash text)
returns void language plpgsql security definer set search_path='' as $$
declare current_id uuid:=private.require_account_session(); installation uuid;
begin
  if p_device_hash is null or p_device_hash !~ '^[a-f0-9]{64}$' then
    raise exception 'Invalid installation identifier' using errcode='22023';
  end if;
  perform 1 from auth.sessions where id=current_id and user_id=auth.uid() for update;
  if not found then raise exception 'A live verified account session is required' using errcode='42501'; end if;
  if exists(select 1 from private.account_session_devices where session_id=current_id) then return; end if;
  delete from private.account_devices d where d.user_id=auth.uid() and d.last_seen_at<now()-interval '1 year'
    and not exists(select 1 from private.account_session_devices s where s.device_id=d.id);
  insert into private.account_devices(user_id,device_hash) values(auth.uid(),p_device_hash)
    on conflict(user_id,device_hash) do update set last_seen_at=now() returning id into installation;
  insert into private.account_session_devices(session_id,device_id,user_id) values(current_id,installation,auth.uid());
end;
$$;
revoke all on function public.register_my_session_device(text) from public,anon,service_role;
grant execute on function public.register_my_session_device(text) to authenticated;

drop function public.list_my_sessions();
create function public.list_my_sessions()
returns table(id uuid,created_at timestamptz,refreshed_at timestamptz,device_type text,is_current boolean,device_id uuid,device_session_count integer)
language plpgsql stable security definer set search_path='' as $$
declare current_id uuid:=private.require_account_session();
begin
  return query select s.id,s.created_at,coalesce(s.refreshed_at at time zone 'UTC',s.updated_at,s.created_at),
    case when coalesce(s.user_agent,'') ~* '(android|iphone|ipad|mobile|dart)' then 'mobile'
      when coalesce(s.user_agent,'') ~* '(windows|macintosh|linux|desktop)' then 'desktop' else 'browser' end,
    s.id=current_id,d.device_id,
    (count(*) over(partition by coalesce(d.device_id,s.id)))::integer
  from auth.sessions s left join private.account_session_devices d on d.session_id=s.id and d.user_id=s.user_id
  where s.user_id=auth.uid() and (s.not_after is null or s.not_after>now())
  order by s.created_at desc nulls last,s.id;
end;
$$;
revoke all on function public.list_my_sessions() from public,anon,service_role;
grant execute on function public.list_my_sessions() to authenticated;

alter table private.mobile_push_deliveries drop constraint mobile_push_deliveries_event_check,
  add constraint mobile_push_deliveries_event_check check(event in ('approval_requested','agent_completed','ocr_completed','chat_message','appointment_booked','appointment_rescheduled','appointment_cancelled','new_sign_in'));
create or replace function private.mobile_push_allowed(p_org uuid,p_user uuid,p_event text)
returns boolean language sql stable security definer set search_path='' as $$
  select exists (select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user
    and m.deactivated_at is null and (p_event<>'approval_requested' or m.role in ('owner','admin')))
    and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key='notifications:access')
    and (p_event='new_sign_in' or exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key=
        case when p_event='chat_message' then 'chat:access' when p_event like 'appointment_%' then 'appointments:access' when p_event='ocr_completed' then 'documents:access' else 'assistant:access' end))
    and p_event in ('approval_requested','agent_completed','ocr_completed','chat_message','appointment_booked','appointment_rescheduled','appointment_cancelled','new_sign_in');
$$;

create function private.sign_in_email_allowed(p_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.notification_preferences p
    join public.memberships m on m.org_id=p.org_id and m.user_id=p.user_id and m.deactivated_at is null
    join public.user_roles u on u.org_id=m.org_id and u.user_id=m.user_id
    join public.role_permissions r on r.role_key=u.role_key and r.permission_key='notifications:access'
    where p.user_id=p_user and p.event='new_sign_in' and p.email);
$$;
revoke all on function private.sign_in_email_allowed(uuid) from public,anon,authenticated,service_role;

create or replace function private.notify_account_sign_in()
returns trigger language plpgsql security definer set search_path='' as $$
declare workspace uuid;
begin
  insert into private.native_session_accounts(user_id) values(new.user_id) on conflict do nothing;
  for workspace in select m.org_id from public.memberships m where m.user_id=new.user_id loop
    perform private.notify(workspace,new.user_id,null,'new_sign_in',
      'ตรวจสอบเซสชัน หากคุณไม่ได้เข้าสู่ระบบ / Review your sessions if you did not sign in.','/settings/security');
    if private.mobile_push_allowed(workspace,new.user_id,'new_sign_in') then
      insert into private.mobile_push_deliveries(device_id,event,source_key)
        select d.id,'new_sign_in',new.id::text from private.mobile_push_devices d
        join public.notification_preferences p on p.org_id=d.org_id and p.user_id=d.user_id and p.event='new_sign_in' and p.push
        where d.org_id=workspace and d.user_id=new.user_id on conflict do nothing;
    end if;
  end loop;
  if private.sign_in_email_allowed(new.user_id) then
    insert into private.sign_in_email_deliveries(user_id,source_session) values(new.user_id,new.id) on conflict do nothing;
  end if;
  return null;
end;
$$;

create function public.claim_sign_in_emails()
returns table(id uuid,lease_token uuid) language plpgsql security definer set search_path='' as $$
begin
  delete from private.sign_in_email_deliveries d where d.expires_at<=now()
    or (d.available_at<=now() and d.attempts>=5) or not private.sign_in_email_allowed(d.user_id);
  return query with due as(
    select d.id from private.sign_in_email_deliveries d where d.available_at<=now()
    order by d.available_at,d.id for update skip locked limit 10
  ) update private.sign_in_email_deliveries d set attempts=d.attempts+1,available_at=now()+interval '2 minutes',lease_token=gen_random_uuid()
    from due where d.id=due.id returning d.id,d.lease_token;
end;
$$;
create function public.prepare_sign_in_email(p_id uuid,p_lease uuid)
returns text language plpgsql security definer set search_path='' as $$
declare delivery private.sign_in_email_deliveries; address text;
begin
  select * into delivery from private.sign_in_email_deliveries
    where id=p_id and lease_token=p_lease and available_at>now() and expires_at>now() for update;
  if not found then return null; end if;
  select email into address from auth.users where id=delivery.user_id and email_confirmed_at is not null
    and (banned_until is null or banned_until<=now());
  if not private.sign_in_email_allowed(delivery.user_id) or address is null or length(address)>320 or position(chr(64) in address)<2 then
    delete from private.sign_in_email_deliveries where id=p_id;
    return null;
  end if;
  return address;
end;
$$;
create function public.finish_sign_in_email(p_id uuid,p_lease uuid,p_success boolean)
returns boolean language plpgsql security definer set search_path='' as $$
begin
  if p_success is null then raise exception 'Delivery outcome required'; end if;
  if p_success then
    delete from private.sign_in_email_deliveries where id=p_id and lease_token=p_lease and available_at>now();
  else
    update private.sign_in_email_deliveries set lease_token=null where id=p_id and lease_token=p_lease and available_at>now();
  end if;
  return found;
end;
$$;
revoke all on function public.claim_sign_in_emails(),public.prepare_sign_in_email(uuid,uuid),public.finish_sign_in_email(uuid,uuid,boolean) from public,anon,authenticated;
grant execute on function public.claim_sign_in_emails(),public.prepare_sign_in_email(uuid,uuid),public.finish_sign_in_email(uuid,uuid,boolean) to service_role;

commit;
