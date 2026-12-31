-- Installation policy is an OS/database-operator boundary, never a workspace setting.
create table private.authentication_policy (
  singleton boolean primary key default true check (singleton),
  totp_required boolean not null default true
);
insert into private.authentication_policy default values;
revoke all on private.authentication_policy from public, anon, authenticated, service_role;

-- Keep per-row access checks in separate cached plans and read the session claims once.
create or replace function private.session_assurance_allowed()
returns boolean language plpgsql stable security definer set search_path = '' as $$
declare actor_id uuid; claims jsonb;
begin
  if session_user in ('postgres', 'boombignose')
    and pg_catalog.current_setting('role', true) in ('none', 'postgres', 'boombignose') then return true; end if;
  actor_id := auth.uid();
  if actor_id is null then return false; end if;
  claims := auth.jwt();
  if exists (
    select 1 from auth.identities g join auth.users u on u.id = g.user_id
    where g.user_id = actor_id and g.provider = 'google' and (
      u.email is null or btrim(u.email) = ''
      or g.identity_data -> 'email_verified' is distinct from 'true'::jsonb
      or jsonb_typeof(g.identity_data -> 'email') is distinct from 'string'
      or lower(btrim(g.identity_data ->> 'email')) is distinct from lower(btrim(u.email))
      or exists (select 1 from auth.identities e where e.user_id = g.user_id and e.provider = 'email' and (
        e.identity_data -> 'email_verified' is distinct from 'true'::jsonb
        or jsonb_typeof(e.identity_data -> 'email') is distinct from 'string'
        or lower(btrim(e.identity_data ->> 'email')) is distinct from lower(btrim(u.email))
      ))
    )
  ) then return false; end if;
  if not (claims ? 'session_id') and exists (
    select 1 from private.native_session_accounts a where a.user_id=actor_id
  ) then return false; end if;
  if claims ? 'session_id' and not exists (
    select 1 from auth.sessions s where s.user_id = actor_id
      and s.id::text = (claims ->> 'session_id')
      and (s.not_after is null or s.not_after > now())
  ) then return false; end if;
  if coalesce((select totp_required from private.authentication_policy where singleton), true) then
    return coalesce(claims ->> 'aal' = 'aal2' and exists (
      select 1 from auth.mfa_factors f where f.user_id = actor_id
        and f.factor_type = 'totp' and f.status = 'verified'
    ), false);
  end if;
  if claims ->> 'aal' = 'aal2' then return true; end if;
  if claims ->> 'aal' = 'aal1' then
    return not exists (select 1 from auth.mfa_factors f where f.user_id = actor_id and f.status = 'verified');
  end if;
  return false;
end;
$$;

-- Definer onboarding/invitation commands must not bypass enrollment when admitting a member.
create function private.guard_membership_authentication()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if (select auth.uid()) is not null and not private.session_assurance_allowed() then
    raise exception 'Verified account session required for workspace admission' using errcode = '42501';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_membership_authentication() from public,anon,authenticated,service_role;
create trigger guard_membership_authentication before insert on public.memberships
  for each row execute function private.guard_membership_authentication();

-- Autoconfirm timestamps do not prove email ownership. Guard before Auth links identities.
create function private.guard_google_identity()
returns trigger language plpgsql security definer set search_path = '' as $$
declare account_email text;
begin
  if new.provider <> 'google' then return new; end if;
  select lower(btrim(email)) into account_email from auth.users where id = new.user_id for update;
  if new.identity_data -> 'email_verified' is distinct from 'true'::jsonb
    or account_email is null or account_email = ''
    or jsonb_typeof(new.identity_data -> 'email') is distinct from 'string'
    or lower(btrim(new.identity_data ->> 'email')) is distinct from account_email
    or exists (select 1 from auth.identities i where i.user_id = new.user_id and i.provider = 'email'
      and (i.identity_data -> 'email_verified' is distinct from 'true'::jsonb
        or jsonb_typeof(i.identity_data -> 'email') is distinct from 'string'
        or lower(btrim(i.identity_data ->> 'email')) is distinct from account_email)) then
    raise exception 'Verified email identities are required for Google sign-in' using errcode = '42501';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_google_identity() from public, anon, authenticated, service_role;
create trigger guard_google_identity before insert or update of identity_data, provider, user_id on auth.identities
  for each row execute function private.guard_google_identity();

create function public.rename_my_passkey(p_factor_id uuid, p_name text)
returns void language plpgsql security definer set search_path = '' as $$
begin
  if (select auth.uid()) is null or (select auth.jwt() ->> 'aal') is distinct from 'aal2'
    or not private.session_assurance_allowed() then
    raise exception 'Verified session required' using errcode = '42501';
  end if;
  perform private.require_account_session();
  if p_name is null or length(btrim(p_name)) not between 1 and 60 then
    raise exception 'Passkey name must contain 1 to 60 characters' using errcode = '22023';
  end if;
  update auth.mfa_factors set friendly_name = btrim(p_name), updated_at = now()
    where id = p_factor_id and user_id = (select auth.uid()) and factor_type = 'webauthn' and status = 'verified';
  if not found then raise exception 'Passkey not found' using errcode = '42501'; end if;
end;
$$;
revoke all on function public.rename_my_passkey(uuid,text) from public, anon, service_role;
grant execute on function public.rename_my_passkey(uuid,text) to authenticated;

alter table public.org_settings add column invited_users_only boolean not null default true;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values ('org_settings','invited_users_only','internal','metadata',false);

create function public.workspace_admission(p_org_id uuid)
returns boolean language plpgsql stable security definer set search_path = '' as $$
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required' using errcode = '42501'; end if;
  return coalesce((select invited_users_only from public.org_settings where org_id = p_org_id), true);
end;
$$;
revoke all on function public.workspace_admission(uuid) from public, anon, service_role;
grant execute on function public.workspace_admission(uuid) to authenticated;

create function public.set_workspace_admission(p_org_id uuid, p_invited_only boolean)
returns void language plpgsql security definer set search_path = '' as $$
begin
  if p_invited_only is null or not private.is_org_member(p_org_id) or not exists (
    select 1 from public.memberships where org_id = p_org_id and user_id = (select auth.uid())
      and role = 'owner' and deactivated_at is null
  ) then raise exception 'Workspace owner required' using errcode = '42501'; end if;
  insert into public.org_settings(org_id) values (p_org_id) on conflict (org_id) do nothing;
  perform 1 from public.org_settings where org_id = p_org_id for update;
  perform 1 from public.memberships where org_id = p_org_id and user_id = (select auth.uid())
    and role = 'owner' and deactivated_at is null for update;
  if not found then raise exception 'Workspace owner required' using errcode = '42501'; end if;
  update public.org_settings set invited_users_only = p_invited_only where org_id = p_org_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'settings',p_org_id,'admission_changed',
      case when p_invited_only then 'Restricted workspace admission to invitations' else 'Opened workspace admission by join link' end);
end;
$$;
revoke all on function public.set_workspace_admission(uuid,boolean) from public, anon, service_role;
grant execute on function public.set_workspace_admission(uuid,boolean) to authenticated;

create function public.join_open_workspace(p_org_id uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
declare target public.memberships; closed boolean;
begin
  if (select auth.uid()) is null or not private.session_assurance_allowed() then
    raise exception 'Verified session required' using errcode = '42501';
  end if;
  select invited_users_only into closed from public.org_settings where org_id = p_org_id for update;
  select * into target from public.memberships where org_id = p_org_id and user_id = (select auth.uid()) for update;
  if found then
    if target.deactivated_at is not null then raise exception 'Workspace access is deactivated' using errcode = '42501'; end if;
    return p_org_id;
  end if;
  if closed is distinct from false then raise exception 'An invitation is required for this workspace' using errcode = '42501'; end if;
  insert into public.memberships(org_id,user_id,role) values(p_org_id,auth.uid(),'member');
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'membership',auth.uid(),'workspace_joined','Joined workspace through its open admission link');
  return p_org_id;
end;
$$;
revoke all on function public.join_open_workspace(uuid) from public, anon, service_role;
grant execute on function public.join_open_workspace(uuid) to authenticated;
