-- Deactivated members get no notifications (#765, follow-up to #342 and #766).
--
-- The recipient check already refuses them: private.mobile_push_allowed needs
-- an active membership (deactivated_at is null), and private.notify and
-- private.notification_emit go through it, as do the email and push claims
-- (20261201150000_notification_completion.sql). This migration adds what that
-- check leaves behind on deactivation: mail and push still waiting in the
-- queues, and the member's paired devices.
--
-- Deactivating a member drops their queued email and push and suspends their
-- push registrations. Reactivating restores the registrations, so delivery
-- resumes on the same devices; nothing skipped or dropped is sent afterwards.

alter table private.mobile_push_devices add column suspended_at timestamptz;

-- Body as in 20261117050000_workspace_user_lifecycle.sql plus the notification block.
create or replace function public.set_member_active(p_org_id uuid, p_user_id uuid, p_active boolean)
returns void language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); actor_role public.role_enum; target public.memberships;
begin
  if actor is null or p_org_id is null or p_user_id is null or p_active is null then
    raise exception 'Invalid member status change';
  end if;
  if not private.is_org_staff(p_org_id) then
    raise exception 'Only an owner or admin can deactivate or reactivate a member' using errcode = '42501';
  end if;
  if p_user_id = actor then raise exception 'You cannot deactivate your own access'; end if;
  -- Same workspace lock as set_member_roles, so role and status changes cannot race.
  perform 1 from public.memberships where org_id = p_org_id order by id for update;
  select role into actor_role from public.memberships
    where org_id = p_org_id and user_id = actor and deactivated_at is null;
  if actor_role is null or actor_role not in ('owner', 'admin') then
    raise exception 'Only an owner or admin can deactivate or reactivate a member' using errcode = '42501';
  end if;
  select * into target from public.memberships where org_id = p_org_id and user_id = p_user_id;
  if not found then raise exception 'Member not found in this workspace'; end if;
  if target.role = 'owner' then
    raise exception 'Transfer ownership or remove the owner role before deactivating this member';
  end if;
  if target.role = 'admin' and actor_role <> 'owner' then
    raise exception 'Only an owner can deactivate or reactivate an admin' using errcode = '42501';
  end if;
  if p_active = (target.deactivated_at is null) then return; end if;

  update public.memberships
    set deactivated_at = case when p_active then null else now() end,
        deactivated_by = case when p_active then null else actor end
    where id = target.id;
  if not p_active then
    update public.mcp_work_grants set revoked_at = now(), revoked_by = actor, revoke_reason = 'Member deactivated'
      where org_id = p_org_id and user_id = p_user_id and revoked_at is null;
    update public.api_client_tokens t set revoked_at = now(), revoked_by = actor, revoke_reason = 'Member deactivated'
      from public.api_client_grants g
      where g.org_id = t.org_id and g.id = t.grant_id and g.grant_kind = 'user'
        and t.org_id = p_org_id and t.user_id = p_user_id and t.revoked_at is null;
    update public.api_client_grants set revoked_at = now(), revoked_by = actor, revoke_reason = 'Member deactivated'
      where org_id = p_org_id and user_id = p_user_id and grant_kind = 'user' and revoked_at is null;
    delete from public.mcp_work_codes where org_id = p_org_id and user_id = p_user_id;
    delete from public.api_client_codes where org_id = p_org_id and user_id = p_user_id;
    -- Notifications (#765): queued mail and push are dropped, not held for
    -- reactivation, and the member's devices are suspended while deactivated.
    delete from private.notification_email_deliveries where org_id = p_org_id and recipient_id = p_user_id;
    delete from private.mobile_push_deliveries q using private.mobile_push_devices d
      where d.id = q.device_id and d.org_id = p_org_id and d.user_id = p_user_id;
    update private.mobile_push_devices set suspended_at = now()
      where org_id = p_org_id and user_id = p_user_id and suspended_at is null;
  else
    -- Delivery resumes on the same devices.
    update private.mobile_push_devices set suspended_at = null
      where org_id = p_org_id and user_id = p_user_id and suspended_at is not null;
  end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org_id, actor, 'membership', p_user_id,
      case when p_active then 'member_reactivated' else 'member_deactivated' end,
      case when p_active then 'Member reactivated' else 'Member deactivated' end,
      jsonb_build_object('base_role', target.role));
  perform private.log_security_event(p_org_id, 'role',
    case when p_active then 'member_reactivated' else 'member_deactivated' end, 'success', actor,
    'user', p_user_id::text, jsonb_build_object('base_role', target.role), null, null);
end;
$$;
revoke all on function public.set_member_active(uuid, uuid, boolean) from public, anon, service_role;
grant execute on function public.set_member_active(uuid, uuid, boolean) to authenticated;

-- Body as in 20261201150000_notification_completion.sql; a suspended device gets no push.
create or replace function private.notification_emit(p_org uuid,p_recipient uuid,p_actor uuid,p_event text,p_message text,p_link text,
 p_ticket uuid default null,p_invitation uuid default null,p_source text default null)
returns void language plpgsql security definer set search_path='' as $$
declare source uuid:=gen_random_uuid();
begin
 if not private.mobile_push_allowed(p_org,p_recipient,p_event) then return; end if;
 if private.notification_choice(p_org,p_recipient,p_event,'in_app') then
  insert into public.notifications(id,org_id,recipient_id,actor_id,event,message,link,ticket_notification_id,invitation_id)
  values(source,p_org,p_recipient,p_actor,p_event,left(btrim(p_message),500),p_link,p_ticket,p_invitation);
 end if;
 if p_event not like 'hr\_%' and p_event<>'new_sign_in' and private.notification_choice(p_org,p_recipient,p_event,'email') then
  insert into private.notification_email_deliveries(id,org_id,recipient_id,event,source_key)
  values(source,p_org,p_recipient,p_event,coalesce(p_source,source::text)) on conflict do nothing;
 end if;
 if p_event not like 'hr\_%' and private.notification_choice(p_org,p_recipient,p_event,'push') then
  insert into private.mobile_push_deliveries(device_id,event,source_key)
  select d.id,p_event,coalesce(p_source,source::text) from private.mobile_push_devices d
  where d.org_id=p_org and d.user_id=p_recipient and d.suspended_at is null on conflict do nothing;
 end if;
end $$;
revoke all on function private.notification_emit(uuid,uuid,uuid,text,text,text,uuid,uuid,text) from public,anon,authenticated,service_role;
