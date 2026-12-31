alter table private.mobile_push_devices add column session_id uuid references auth.sessions(id) on delete cascade;
create index mobile_push_devices_session on private.mobile_push_devices(session_id);

create table private.mobile_push_workspaces (
  session_id uuid primary key references auth.sessions(id) on delete cascade,
  org_id uuid references public.organizations(id) on delete cascade
);
create index mobile_push_workspaces_org on private.mobile_push_workspaces(org_id);
alter table private.mobile_push_workspaces enable row level security;
alter table private.mobile_push_workspaces force row level security;
revoke all on private.mobile_push_workspaces from public,anon,authenticated,service_role;

create function public.set_mobile_push_workspace(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare current_session uuid;
begin
  select id into current_session from auth.sessions where user_id=auth.uid()
    and id::text=auth.jwt()->>'session_id' for update;
  if not found then return; end if;
  if p_org_id is not null and not private.is_org_member(p_org_id) then
    raise exception 'Workspace access denied' using errcode='42501';
  end if;
  insert into private.mobile_push_workspaces(session_id,org_id) values(current_session,p_org_id)
    on conflict(session_id) do update set org_id=excluded.org_id;
  delete from private.mobile_push_devices where user_id=auth.uid()
    and (session_id=current_session or session_id is null);
end;
$$;
revoke all on function public.set_mobile_push_workspace(uuid) from public,anon,authenticated,service_role;
grant execute on function public.set_mobile_push_workspace(uuid) to anon,authenticated;

create or replace function public.register_mobile_push(p_org_id uuid,p_device_token text,p_language text)
returns void language plpgsql security definer set search_path='' as $$
declare current_session uuid := private.require_account_session();
begin
  perform 1 from auth.sessions where id=current_session for update;
  if not found or exists(select 1 from private.mobile_push_workspaces
    where session_id=current_session and org_id is distinct from p_org_id) then
    raise exception 'Notification workspace changed' using errcode='42501';
  end if;
  if not private.is_org_member(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Notification access denied' using errcode='42501';
  end if;
  perform 1 from public.memberships where org_id=p_org_id and user_id=auth.uid() for update;
  delete from private.mobile_push_devices d where d.session_id is null or not exists (
    select 1 from auth.sessions s where s.id=d.session_id and (s.not_after is null or s.not_after>now()));
  update private.mobile_push_devices set language=p_language
    where org_id=p_org_id and user_id=auth.uid() and device_token=p_device_token and session_id=current_session;
  if found then return; end if;
  delete from private.mobile_push_devices where org_id=p_org_id and user_id=auth.uid();
  insert into private.mobile_push_devices(org_id,user_id,device_token,language,session_id)
    values(p_org_id,auth.uid(),p_device_token,p_language,current_session);
end;
$$;

create function public.mobile_push_registered(p_org_id uuid)
returns boolean language plpgsql stable security definer set search_path='' as $$
declare current_session uuid := private.require_account_session();
begin
  if not private.is_org_member(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Notification access denied' using errcode='42501';
  end if;
  return exists(select 1 from private.mobile_push_devices
    where org_id=p_org_id and user_id=auth.uid() and session_id=current_session);
end;
$$;

create function public.refresh_mobile_push(p_org_id uuid,p_device_token text,p_language text)
returns boolean language plpgsql security definer set search_path='' as $$
declare current_session uuid := private.require_account_session(); device private.mobile_push_devices;
begin
  if not private.is_org_member(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Notification access denied' using errcode='42501';
  end if;
  select * into device from private.mobile_push_devices where org_id=p_org_id and user_id=auth.uid()
    and session_id=current_session for update;
  if not found then return false; end if;
  if device.device_token<>p_device_token then
    delete from private.mobile_push_deliveries where device_id=device.id;
  end if;
  update private.mobile_push_devices set device_token=p_device_token,language=p_language where id=device.id;
  return true;
end;
$$;
revoke all on function public.refresh_mobile_push(uuid,text,text) from public,anon,service_role;
grant execute on function public.refresh_mobile_push(uuid,text,text) to authenticated;

create function public.clear_session_mobile_push()
returns void language sql security definer set search_path='' as $$
  delete from private.mobile_push_devices where user_id=auth.uid()
    and (session_id::text=auth.jwt()->>'session_id' or session_id is null);
$$;
revoke all on function public.mobile_push_registered(uuid),public.clear_session_mobile_push() from public,anon,authenticated,service_role;
grant execute on function public.mobile_push_registered(uuid) to authenticated;
-- Self-revocation must also work during sign-out without workspace access or MFA.
grant execute on function public.clear_session_mobile_push() to anon,authenticated;

create or replace function public.unregister_mobile_push(p_org_id uuid)
returns void language sql security definer set search_path='' as $$
  delete from private.mobile_push_devices where org_id=p_org_id and user_id=auth.uid()
    and (session_id::text=auth.jwt()->>'session_id' or session_id is null);
$$;

create or replace function public.claim_mobile_push()
returns table(id uuid,lease_token uuid,device_token text,language text,event text)
language plpgsql security definer set search_path='' as $$
begin
  delete from private.mobile_push_devices d where d.session_id is null or not exists (
    select 1 from auth.sessions s where s.id=d.session_id and s.user_id=d.user_id and (s.not_after is null or s.not_after>now()));
  delete from private.mobile_push_deliveries q using private.mobile_push_devices d
    where q.device_id=d.id and ((q.available_at<=now() and (q.expires_at<=now() or q.attempts>=5))
      or not private.mobile_push_allowed(d.org_id,d.user_id,q.event)
      or not exists(select 1 from public.notification_preferences p where p.org_id=d.org_id and p.user_id=d.user_id and p.event=q.event and p.push)
      or (q.event='chat_message' and not exists(select 1 from public.chat_messages m join public.chat_channel_members cm on cm.channel_id=m.channel_id
        where m.id::text=q.source_key and m.org_id=d.org_id and m.deleted_at is null and cm.user_id=d.user_id and not cm.muted)));
  return query
    with due as (select q.id from private.mobile_push_deliveries q where q.available_at<=now()
      order by q.available_at,q.id for update skip locked limit 10),
    leased as (update private.mobile_push_deliveries q set attempts=q.attempts+1,available_at=now()+interval '2 minutes',lease_token=gen_random_uuid()
      from due where q.id=due.id returning q.*)
    select q.id,q.lease_token,d.device_token,d.language,q.event from leased q join private.mobile_push_devices d on d.id=q.device_id;
end;
$$;
