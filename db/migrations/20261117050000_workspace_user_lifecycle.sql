-- Workspace user lifecycle (#342): deactivate a member without deleting their
-- history, and transfer workspace ownership with a typed confirmation.
--
-- A deactivated membership row stays in place, so everything that references
-- the member (documents, payroll, commissions, audit entries) is untouched.
-- Access ends because the shared membership gates below stop matching the row,
-- and the member can no longer read it to open the workspace.

alter table public.memberships
  add column deactivated_at timestamptz,
  add column deactivated_by uuid references auth.users(id) on delete set null,
  -- An owner is never deactivated: the last-owner rule in set_member_roles
  -- counts owner rows, so every owner row must be a working one.
  add constraint memberships_owner_stays_active check (role <> 'owner' or deactivated_at is null);
create index memberships_deactivated_by_fk_idx on public.memberships (deactivated_by);

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('memberships','deactivated_at','internal','unverified',true),
  ('memberships','deactivated_by','personal','unverified',true)
on conflict do nothing;

-- ── Membership gates: a deactivated row no longer counts ────────────────────
-- Bodies as in 20261111090000_org_membership_mfa.sql plus the active check.
create or replace function private.is_org_member(target_org uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.memberships
    where org_id = target_org and user_id = (select auth.uid()) and deactivated_at is null
  ) and (select private.session_assurance_allowed());
$$;

create or replace function private.is_org_staff(target_org uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.memberships
    where org_id = target_org and user_id = (select auth.uid())
      and role in ('owner', 'admin') and deactivated_at is null
  ) and (select private.session_assurance_allowed());
$$;

create or replace function private.is_org_finance(target_org uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.memberships
    where org_id = target_org and user_id = (select auth.uid())
      and role in ('owner', 'admin', 'accountant') and deactivated_at is null
  ) and (select private.session_assurance_allowed());
$$;

-- New work is not assigned to a deactivated member.
create or replace function private.is_org_member_user(target_org uuid, target_user uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select exists(select 1 from public.memberships
    where org_id=target_org and user_id=target_user and deactivated_at is null);
$$;

-- Teammate profiles are visible through a working membership only.
create or replace function private.shares_org(target_user uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select exists (
    select 1
    from public.memberships m1
    join public.memberships m2 on m1.org_id = m2.org_id
    where m1.user_id = (select auth.uid()) and m1.deactivated_at is null
      and m2.user_id = target_user
  );
$$;

-- The member cannot read their own deactivated row, so the app finds no
-- workspace to open for it. Owners and admins still see it to reactivate.
create policy memberships_active_self on public.memberships as restrictive for select to authenticated
  using (deactivated_at is null or user_id <> (select auth.uid()));

-- Lets the sign-in flow tell a deactivated member why no workspace opens.
create function public.has_deactivated_membership()
returns boolean language sql stable security definer set search_path = '' as $$
  select exists(select 1 from public.memberships
    where user_id = (select auth.uid()) and deactivated_at is not null);
$$;
revoke all on function public.has_deactivated_membership() from public, anon, service_role;
grant execute on function public.has_deactivated_membership() to authenticated;

-- ── Deactivate or reactivate a member ───────────────────────────────────────
-- Owner or admin only; only an owner changes an admin. Deactivating also ends
-- the member's connector and API access, which does not come back on
-- reactivation: the member connects again.
create function public.set_member_active(p_org_id uuid, p_user_id uuid, p_active boolean)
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

-- ── Transfer ownership ──────────────────────────────────────────────────────
-- The caller must be an owner and must type the workspace name. The new owner
-- gains the owner role and the caller steps down to admin, in one transaction
-- with the audit entry and the security event.
create function public.transfer_workspace_ownership(p_org_id uuid, p_user_id uuid, p_confirm text)
returns void language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); actor_role public.role_enum; target public.memberships; workspace_name text;
begin
  if actor is null or p_org_id is null or p_user_id is null then raise exception 'Invalid ownership transfer'; end if;
  if not private.is_org_staff(p_org_id) then
    raise exception 'Only an owner can transfer ownership' using errcode = '42501';
  end if;
  if p_user_id = actor then raise exception 'You already own this workspace'; end if;
  perform 1 from public.memberships where org_id = p_org_id order by id for update;
  -- Re-read after the lock: the caller may have been demoted while waiting for it.
  select role into actor_role from public.memberships
    where org_id = p_org_id and user_id = actor and deactivated_at is null;
  if actor_role is distinct from 'owner' then
    raise exception 'Only an owner can transfer ownership' using errcode = '42501';
  end if;
  select name into workspace_name from public.organizations where id = p_org_id;
  if btrim(p_confirm) is distinct from btrim(workspace_name) then
    raise exception 'Type the workspace name to confirm the transfer';
  end if;
  select * into target from public.memberships where org_id = p_org_id and user_id = p_user_id;
  if not found then raise exception 'Member not found in this workspace'; end if;
  if target.deactivated_at is not null then raise exception 'Reactivate this member before transferring ownership'; end if;

  -- Roles first, then the base role, so the membership role trigger finds them in step.
  insert into public.user_roles(org_id, user_id, role_key, assigned_by)
    values (p_org_id, p_user_id, 'owner', actor) on conflict do nothing;
  update public.memberships set role = 'owner' where id = target.id and role <> 'owner';
  delete from public.user_roles where org_id = p_org_id and user_id = actor and role_key = 'owner';
  insert into public.user_roles(org_id, user_id, role_key, assigned_by)
    values (p_org_id, actor, 'admin', actor) on conflict do nothing;
  update public.memberships set role = 'admin' where org_id = p_org_id and user_id = actor;

  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org_id, actor, 'workspace', p_org_id, 'ownership_transferred',
      'Workspace ownership transferred; the previous owner is now an admin',
      jsonb_build_object('from_user', actor, 'to_user', p_user_id, 'previous_base_role', target.role));
  perform private.log_security_event(p_org_id, 'role', 'ownership_transferred', 'success', actor,
    'user', p_user_id::text, jsonb_build_object('from_user', actor, 'previous_base_role', target.role), null, null);
end;
$$;
revoke all on function public.transfer_workspace_ownership(uuid, uuid, text) from public, anon, service_role;
grant execute on function public.transfer_workspace_ownership(uuid, uuid, text) to authenticated;
