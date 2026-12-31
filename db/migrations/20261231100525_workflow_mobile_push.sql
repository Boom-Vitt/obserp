-- An iPhone may opt in to work without granting notifications:edit to every
-- ward role. The three-argument register_mobile_push replaces the account's
-- all-channel device, and claim_mobile_push leases every channel. Keep those
-- registrations, delivery leases and notification settings untouched.
create table private.workflow_push_devices (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  user_id uuid not null,
  session_id uuid not null unique references auth.sessions(id) on delete cascade,
  device_token text not null unique check (device_token ~ '^([a-f0-9]{2}){32,100}$'),
  language text not null check (language in ('th','en')),
  environment text not null check (environment in ('sandbox','production')),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create index workflow_push_member on private.workflow_push_devices(org_id,user_id);
create table private.workflow_push_deliveries (
  id uuid primary key default gen_random_uuid(),
  device_id uuid not null references private.workflow_push_devices(id) on delete cascade,
  work_item_id uuid not null references public.work_items(id) on delete cascade,
  event text not null check(event in ('work_queued','work_assigned','work_moved','work_cancelled','work_late')),
  available_at timestamptz not null default now(),
  expires_at timestamptz not null default now()+interval '1 day',
  attempts integer not null default 0,
  lease_token uuid,
  unique(device_id,work_item_id,event)
);
create index workflow_push_due on private.workflow_push_deliveries(available_at,id);
create index workflow_push_item on private.workflow_push_deliveries(work_item_id);
alter table private.workflow_push_devices enable row level security;
alter table private.workflow_push_devices force row level security;
alter table private.workflow_push_deliveries enable row level security;
alter table private.workflow_push_deliveries force row level security;
revoke all on private.workflow_push_devices,private.workflow_push_deliveries from public,anon,authenticated,service_role,ai_action_worker;

-- Native logout expires the session in place. A foreign key also handles
-- physical deletion. End consent on deactivation, even if later reactivated.
create function private.end_workflow_push() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if tg_table_name='sessions' then
    delete from private.workflow_push_devices where session_id=new.id;
  else
    delete from private.workflow_push_devices where (org_id,user_id)=(new.org_id,new.user_id);
  end if;
  return null;
end $$;
revoke all on function private.end_workflow_push() from public,anon,authenticated,service_role,ai_action_worker;
create trigger end_workflow_push after update of not_after,aal on auth.sessions for each row
  when (new.not_after<=now() or new.aal is distinct from 'aal2') execute function private.end_workflow_push();
create trigger end_workflow_push after update of deactivated_at on public.memberships for each row
  when (new.deactivated_at is not null) execute function private.end_workflow_push();

-- A pending staff binding cannot supply either permission. Work views allow
-- all current sites when no branch is selected.
create function private.workflow_push_access(o uuid,u uuid,site text) returns boolean
language sql stable security definer set search_path='' as $$
  select private.mobile_push_allowed(o,u,'work_queued')
    and coalesce(array_agg(p.permission_key::text) @> array['work:access','notifications:access']::text[],false)
  from public.user_roles r join public.role_permissions p using(role_key)
  join public.roles k on k.key=r.role_key and (k.org_id is null or k.org_id=o)
  left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(r.org_id,r.user_id,r.role_key)
  where r.org_id=o and r.user_id=u and b.active is not false
    and (site is null or b.role_key is null or site=any(b.site_codes))
    and p.permission_key in ('work:access','notifications:access')
$$;
create function private.workflow_push_session(o uuid,removing boolean) returns uuid
language plpgsql stable security definer set search_path='' as $$
declare sid uuid:=private.require_account_session();
begin
  if auth.jwt()->>'aal' is distinct from 'aal2' or not private.is_org_member(o)
    or not exists(select from auth.sessions where id=sid and user_id=auth.uid() and aal='aal2')
    or (not removing and (not private.workflow_push_access(o,auth.uid(),private.memory_site(o))
      or exists(select from private.mobile_push_workspaces where session_id=sid and org_id is distinct from o))) then
    raise exception 'work_forbidden' using errcode='42501';
  end if;
  return sid;
end $$;
revoke all on function private.workflow_push_access(uuid,uuid,text), private.workflow_push_session(uuid,boolean)
  from public,anon,authenticated,service_role,ai_action_worker;

create function public.workflow_push_registered(p_org_id uuid,p_environment text) returns boolean
language plpgsql stable security definer set search_path='' as $$
declare sid uuid:=private.workflow_push_session(p_org_id,false);
begin
  return exists(select from private.workflow_push_devices where org_id=p_org_id and user_id=auth.uid()
    and session_id=sid and (p_environment='' or environment=p_environment));
end $$;
create function public.register_mobile_push(p_org_id uuid,p_device_token text,p_language text,p_environment text) returns boolean
language plpgsql security definer set search_path='' as $$
declare sid uuid:=private.workflow_push_session(p_org_id,false);
begin
  if p_device_token is null or p_device_token !~ '^([a-f0-9]{2}){32,100}$'
    or p_language is null or p_language not in ('th','en')
    or p_environment is null or p_environment not in ('sandbox','production') then
    raise exception 'Invalid workflow push settings' using errcode='22023';
  end if;
  perform 1 from auth.sessions where id=sid and user_id=auth.uid() and aal='aal2'
    and (not_after is null or not_after>now()) for update;
  if not found then raise exception 'work_forbidden' using errcode='42501'; end if;
  perform 1 from public.memberships where org_id=p_org_id and user_id=auth.uid() and deactivated_at is null for update;
  if not found then raise exception 'work_forbidden' using errcode='42501'; end if;
  update private.workflow_push_devices set language=p_language where session_id=sid and org_id=p_org_id
    and user_id=auth.uid() and device_token=p_device_token and environment=p_environment;
  if found then return true; end if;
  -- Never transfer another live user's device. A rotation starts with an
  -- empty queue and a new device id, so old leases cannot revoke its token.
  delete from private.workflow_push_devices d where
    (d.user_id=auth.uid() and (d.session_id=sid or d.device_token=p_device_token))
    or (d.device_token=p_device_token and not exists(select from auth.sessions s where s.id=d.session_id
      and s.user_id=d.user_id and s.aal='aal2' and (s.not_after is null or s.not_after>now())));
  if exists(select from private.workflow_push_devices where device_token=p_device_token) then
    raise exception 'Device already registered' using errcode='23505';
  end if;
  insert into private.workflow_push_devices(org_id,user_id,session_id,device_token,language,environment)
    values(p_org_id,auth.uid(),sid,p_device_token,p_language,p_environment);
  return true;
exception when unique_violation then
  raise exception 'Device already registered' using errcode='23505';
end $$;
create function public.unregister_workflow_push(p_org_id uuid) returns boolean
language plpgsql security definer set search_path='' as $$
declare sid uuid:=private.workflow_push_session(p_org_id,true);
begin
  delete from private.workflow_push_devices where org_id=p_org_id and user_id=auth.uid() and session_id=sid;
  return false;
end $$;
revoke all on function public.workflow_push_registered(uuid,text),public.register_mobile_push(uuid,text,text,text),
  public.unregister_workflow_push(uuid) from public,anon,service_role,ai_action_worker;
grant execute on function public.workflow_push_registered(uuid,text),public.register_mobile_push(uuid,text,text,text),
  public.unregister_workflow_push(uuid) to authenticated;

-- Explicit device consent supplies a default only when neither the member
-- nor the workspace configured this event. A stored opt-out still wins.
create function private.workflow_push_choice(o uuid,u uuid,e text) returns boolean
language sql stable security definer set search_path='' as $$
  select private.notification_choice(o,u,e,'push')
    or (not exists(select from public.notification_preferences where org_id=o and user_id=u and event=e)
      and not exists(select from public.notification_defaults where org_id=o and event=e))
$$;
revoke all on function private.workflow_push_choice(uuid,uuid,text) from public,anon,authenticated,service_role,ai_action_worker;

-- Keep the original emission and the private delivery in the same transaction,
-- including when the recipient has in-app alerts turned off.
alter function private.notification_emit(uuid,uuid,uuid,text,text,text,uuid,uuid,text,uuid) rename to notification_emit_channels;
create function private.notification_emit(p_org uuid,p_recipient uuid,p_actor uuid,p_event text,p_message text,p_link text,
  p_ticket uuid default null,p_invitation uuid default null,p_source text default null,p_work_item uuid default null)
returns void language plpgsql security definer set search_path='' as $$
begin
  perform private.notification_emit_channels(p_org,p_recipient,p_actor,p_event,p_message,p_link,p_ticket,p_invitation,p_source,p_work_item);
  if p_work_item is not null and p_event in ('work_queued','work_assigned','work_moved','work_cancelled','work_late') then
    insert into private.workflow_push_deliveries(device_id,work_item_id,event)
      select d.id,i.id,p_event from private.workflow_push_devices d
      join public.work_items i on i.org_id=d.org_id and i.id=p_work_item
      join public.workflow_cases c on c.org_id=i.org_id and c.id=i.case_id
      where d.org_id=p_org and d.user_id=p_recipient and not c.is_test
        and private.workflow_push_access(p_org,p_recipient,i.site_code)
        and private.workflow_push_choice(p_org,p_recipient,p_event)
      on conflict(device_id,work_item_id,event) do nothing;
  end if;
end $$;
revoke all on function private.notification_emit(uuid,uuid,uuid,text,text,text,uuid,uuid,text,uuid)
  from public,anon,authenticated,service_role,ai_action_worker;

-- Mirror work_alerts_read at the transition, including a handover before
-- notification_emit queues the new holder's alert.
create function private.cancel_workflow_push() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  delete from private.workflow_push_deliveries q using private.workflow_push_devices d
    where q.device_id=d.id and d.org_id=new.org_id and q.work_item_id=new.work_item_id and
    case when new.kind='seen' then d.user_id=new.actor_id
      when q.event='work_moved' then new.kind in ('cancelled','superseded','withdrawn')
        or d.user_id=case new.kind when 'taken' then new.actor_id else new.to_user end
      else new.to_status<>'queued' or q.event in ('work_queued','work_assigned') end;
  return null;
end $$;
revoke all on function private.cancel_workflow_push() from public,anon,authenticated,service_role,ai_action_worker;
create trigger cancel_workflow_push after insert on public.work_item_events for each row
  when (new.kind not in ('queued','skipped','late')) execute function private.cancel_workflow_push();

-- Only the server worker can lease. Match the original two-minute,
-- five-attempt queue without consuming another channel or APNs environment.
create function public.claim_workflow_push(p_environment text) returns table(id uuid,lease_token uuid)
language plpgsql security definer set search_path='' as $$
begin
  delete from private.workflow_push_devices d where d.environment=p_environment and not exists(
    select from auth.sessions s where s.id=d.session_id and s.user_id=d.user_id and s.aal='aal2'
      and (s.not_after is null or s.not_after>now()));
  delete from private.workflow_push_deliveries q using private.workflow_push_devices d
    where d.id=q.device_id and d.environment=p_environment and q.available_at<=now()
      and (q.expires_at<=now() or q.attempts>=5);
  return query with due as (
    select q.id from private.workflow_push_deliveries q join private.workflow_push_devices d on d.id=q.device_id
    where d.environment=p_environment and q.available_at<=now() and q.expires_at>now() and q.attempts<5
    order by q.available_at,q.id for update of q skip locked limit 1)
  update private.workflow_push_deliveries q set attempts=q.attempts+1,available_at=now()+interval '2 minutes',
    lease_token=gen_random_uuid() from due where q.id=due.id returning q.id,q.lease_token;
end $$;

-- Only a live lease can resolve a token. Scope the session settings to this
-- function so the same MFA, SSO, account and branch checks as a user read
-- run on the verified device owner and cannot escape to the worker.
create function public.workflow_push_destination(p_id uuid,p_lease_token uuid,p_environment text)
returns table(device_token text,language text,event text)
language plpgsql security definer set search_path='' as $$
declare target record; d private.workflow_push_devices; w public.work_items; e text; site text; allowed boolean;
  prior_sub text:=current_setting('request.jwt.claim.sub',true);
  prior_claims text:=current_setting('request.jwt.claims',true);
begin
  select x as device,i as item,q.event into target
    from private.workflow_push_deliveries q join private.workflow_push_devices x on x.id=q.device_id
    join auth.sessions s on s.id=x.session_id and s.user_id=x.user_id
    join public.work_items i on i.id=q.work_item_id and i.org_id=x.org_id
    join public.workflow_cases c on c.org_id=i.org_id and c.id=i.case_id
    where q.id=p_id and q.lease_token=p_lease_token and q.available_at>now() and q.expires_at>now()
      and x.environment=p_environment and s.aal='aal2' and (s.not_after is null or s.not_after>now()) and not c.is_test;
  if not found then return; end if;
  d:=target.device; w:=target.item; e:=target.event;
  perform set_config('request.jwt.claim.sub',d.user_id::text,true);
  perform set_config('request.jwt.claims',json_build_object('sub',d.user_id,'role','authenticated',
    'aal','aal2','session_id',d.session_id)::text,true);
  allowed:=private.account_session_live() and private.is_org_member(d.org_id);
  site:=private.memory_site(d.org_id);
  perform set_config('request.jwt.claim.sub',prior_sub,true);
  perform set_config('request.jwt.claims',prior_claims,true);
  if allowed is not true
    or exists(select from private.mobile_push_workspaces where session_id=d.session_id and org_id is distinct from d.org_id)
    or not private.workflow_push_access(d.org_id,d.user_id,w.site_code)
    or not private.workflow_push_choice(d.org_id,d.user_id,e) then return; end if;
  if site is not null and w.site_code is not null and site<>w.site_code then return; end if;
  if (case e
    when 'work_queued' then (w.status='queued' or (w.status='taken' and w.assignee=d.user_id))
      and (private.work_can_act(w,d.user_id) or (w.triage and private.work_can_watch(w,d.user_id)))
    when 'work_assigned' then w.status='taken' and w.assignee=d.user_id and private.work_can_act(w,d.user_id)
    when 'work_late' then w.due_at<=now() and private.work_can_watch(w,d.user_id)
      and d.user_id in (select private.work_supervisors(w))
    when 'work_moved' then private.work_eligible(w,d.user_id) and exists(
      select from private.work_moved(w.org_id,d.user_id) m where m.id=w.id)
    when 'work_cancelled' then w.tell_user=d.user_id and private.work_eligible(w,d.user_id)
    else false end) then
    return query select d.device_token,d.language,e;
  end if;
end $$;

create function public.finish_workflow_push(p_id uuid,p_lease_token uuid,p_outcome text) returns boolean
language plpgsql security definer set search_path='' as $$
declare device uuid;
begin
  if p_outcome is null or p_outcome not in ('delivered','retry','invalid_device','cancelled') then
    raise exception 'Invalid delivery outcome' using errcode='22023';
  end if;
  select device_id into device from private.workflow_push_deliveries
    where id=p_id and lease_token=p_lease_token and available_at>now() for update;
  if not found then return false; end if;
  if p_outcome='invalid_device' then
    delete from private.workflow_push_devices where id=device;
  elsif p_outcome='retry' then
    update private.workflow_push_deliveries set lease_token=null where id=p_id;
  else
    delete from private.workflow_push_deliveries where id=p_id;
  end if;
  return true;
end $$;
revoke all on function public.claim_workflow_push(text),public.workflow_push_destination(uuid,uuid,text),
  public.finish_workflow_push(uuid,uuid,text) from public,anon,authenticated,service_role;
grant execute on function public.claim_workflow_push(text),public.workflow_push_destination(uuid,uuid,text),
  public.finish_workflow_push(uuid,uuid,text) to ai_action_worker;
