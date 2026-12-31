-- Backend first slice for #345. Native device enrollment follows separately.
alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed'));

create table private.mobile_push_devices (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  user_id uuid not null,
  device_token text not null unique check (device_token ~ '^[a-f0-9]{64,200}$'),
  language text not null check (language in ('th','en')),
  created_at timestamptz not null default now(),
  unique(org_id,user_id),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
alter table private.mobile_push_devices enable row level security;
alter table private.mobile_push_devices force row level security;
revoke all on private.mobile_push_devices from public,anon,authenticated,service_role;

create table private.mobile_push_deliveries (
  id uuid primary key default gen_random_uuid(),
  device_id uuid not null references private.mobile_push_devices(id) on delete cascade,
  event text not null check (event in ('approval_requested','agent_completed','ocr_completed')),
  source_key text not null,
  available_at timestamptz not null default now(),
  expires_at timestamptz not null default now() + interval '1 day',
  attempts integer not null default 0,
  lease_token uuid,
  unique(device_id,event,source_key)
);
create index mobile_push_deliveries_due on private.mobile_push_deliveries(available_at);
revoke all on private.mobile_push_deliveries from public,anon,authenticated,service_role;

create function private.mobile_push_allowed(p_org uuid,p_user uuid,p_event text)
returns boolean language sql stable security definer set search_path='' as $$
  select exists (select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user
    and (p_event<>'approval_requested' or m.role in ('owner','admin')))
    and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key='notifications:access')
    and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key=
        case when p_event='ocr_completed' then 'documents:access' else 'assistant:access' end)
    and p_event in ('approval_requested','agent_completed','ocr_completed');
$$;
revoke all on function private.mobile_push_allowed(uuid,uuid,text) from public,anon,authenticated,service_role;

create function public.register_mobile_push(p_org_id uuid,p_device_token text,p_language text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Notification access denied' using errcode='42501';
  end if;
  perform 1 from public.memberships where org_id=p_org_id and user_id=auth.uid() for update;
  update private.mobile_push_devices set language=p_language
    where org_id=p_org_id and user_id=auth.uid() and device_token=p_device_token;
  if found then return; end if;
  delete from private.mobile_push_devices where org_id=p_org_id and user_id=auth.uid();
  insert into private.mobile_push_devices(org_id,user_id,device_token,language)
    values(p_org_id,auth.uid(),p_device_token,p_language);
end;
$$;
create function public.unregister_mobile_push(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace access denied' using errcode='42501'; end if;
  delete from private.mobile_push_devices where org_id=p_org_id and user_id=auth.uid();
end;
$$;
revoke all on function public.register_mobile_push(uuid,text,text),public.unregister_mobile_push(uuid) from public,anon,service_role;
grant execute on function public.register_mobile_push(uuid,text,text),public.unregister_mobile_push(uuid) to authenticated;

create function private.notify_mobile_result(p_org uuid,p_user uuid,p_event text,p_source text,p_link text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.mobile_push_allowed(p_org,p_user,p_event) then return; end if;
  perform private.notify(p_org,p_user,null,p_event,'Open obserp to review the update.',p_link);
  insert into private.mobile_push_deliveries(device_id,event,source_key)
    select d.id,p_event,p_source from private.mobile_push_devices d
    join public.notification_preferences p on p.org_id=d.org_id and p.user_id=d.user_id and p.event=p_event and p.push
    where d.org_id=p_org and d.user_id=p_user on conflict do nothing;
end;
$$;
revoke all on function private.notify_mobile_result(uuid,uuid,text,text,text) from public,anon,authenticated,service_role;

create function private.notify_agent_mobile_event()
returns trigger language plpgsql security definer set search_path='' as $$
declare recipient uuid;
begin
  if tg_table_name='agent_approvals' then
    if new.status='pending' then
      for recipient in select user_id from public.memberships where org_id=new.org_id and role in ('owner','admin') loop
        perform private.notify_mobile_result(new.org_id,recipient,'approval_requested',new.id::text,'/assistant/profiles');
      end loop;
    end if;
  elsif tg_table_name='agent_conversations' then
    if new.revision>old.revision and new.messages->-1->>'role'='assistant' then
      perform private.notify_mobile_result(new.org_id,new.user_id,'agent_completed',new.id::text||':'||new.revision::text,'/assistant');
    end if;
  else
    perform private.notify_mobile_result(new.org_id,new.user_id,'ocr_completed',new.id::text,'/documents/ocr');
  end if;
  return null;
end;
$$;
revoke all on function private.notify_agent_mobile_event() from public,anon,authenticated,service_role;
create trigger notify_agent_approval after insert on public.agent_approvals for each row execute function private.notify_agent_mobile_event();
create trigger notify_agent_completion after update of revision on public.agent_conversations for each row execute function private.notify_agent_mobile_event();
create trigger notify_ocr_completion after insert on public.agent_ocr_results for each row execute function private.notify_agent_mobile_event();

create function public.claim_mobile_push()
returns table(id uuid,lease_token uuid,device_token text,language text,event text)
language plpgsql security definer set search_path='' as $$
begin
  delete from private.mobile_push_deliveries q using private.mobile_push_devices d
    where q.device_id=d.id and ((q.available_at<=now() and (q.expires_at<=now() or q.attempts>=5))
      or not private.mobile_push_allowed(d.org_id,d.user_id,q.event)
      or not exists(select 1 from public.notification_preferences p where p.org_id=d.org_id and p.user_id=d.user_id and p.event=q.event and p.push));
  return query
    with due as (select q.id from private.mobile_push_deliveries q where q.available_at<=now()
      order by q.available_at,q.id for update skip locked limit 10),
    leased as (update private.mobile_push_deliveries q set attempts=q.attempts+1,available_at=now()+interval '2 minutes',lease_token=gen_random_uuid()
      from due where q.id=due.id returning q.*)
    select q.id,q.lease_token,d.device_token,d.language,q.event from leased q join private.mobile_push_devices d on d.id=q.device_id;
end;
$$;
create function public.finish_mobile_push(p_id uuid,p_lease_token uuid,p_outcome text)
returns boolean language plpgsql security definer set search_path='' as $$
declare device uuid;
begin
  if p_outcome not in ('delivered','retry','invalid_device') then raise exception 'Invalid delivery outcome'; end if;
  select device_id into device from private.mobile_push_deliveries
    where id=p_id and lease_token=p_lease_token and available_at>now() for update;
  if not found then return false; end if;
  if p_outcome='invalid_device' then
    delete from private.mobile_push_devices where id=device;
  elsif p_outcome='delivered' then
    delete from private.mobile_push_deliveries where id=p_id;
  else
    update private.mobile_push_deliveries set lease_token=null where id=p_id;
  end if;
  return true;
end;
$$;
revoke all on function public.claim_mobile_push(),public.finish_mobile_push(uuid,uuid,text) from public,anon,authenticated;
grant execute on function public.claim_mobile_push(),public.finish_mobile_push(uuid,uuid,text) to service_role;
