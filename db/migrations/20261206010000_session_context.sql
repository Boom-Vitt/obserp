-- Perf F3: one database call answers what a page render needs before its first page query.
--
-- A page render verifies the access token locally (supabase.auth.getClaims) instead of asking the Auth
-- server, so everything the token cannot prove is checked here, in the same call that loads the workspace:
-- the session row still exists and has not expired, the account is not banned or deleted, the second-step
-- state, the active workspace with role and permissions, and the account segment and preferences.
-- Nothing is cached between calls, so a session deleted in Auth is refused by the very next call.
-- Server actions and route handlers keep asking the Auth server (getUser); this function is for renders.

-- The session half of session_assurance_allowed(), moved out so that one definition decides "is this
-- session live" both for the row security gate and for session_context() below. Besides the checks the gate
-- always made, it now refuses a banned or deleted account. A ban does not end the account's sessions and
-- PostgREST checks only the signature and expiry of an access token, so without this a banned account kept
-- reading and writing through its token until it expired. A lapsed ban no longer counts. The gate runs once
-- per statement, so the extra primary-key lookup is not paid per row.
create function private.account_session_live()
returns boolean language plpgsql stable security definer set search_path = '' as $$
declare actor_id uuid; claims jsonb;
begin
  actor_id := auth.uid();
  if actor_id is null then return false; end if;
  if not exists (
    select 1 from auth.users u where u.id = actor_id and u.deleted_at is null
      and (u.banned_until is null or u.banned_until <= now())
  ) then return false; end if;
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
  return true;
end;
$$;
revoke all on function private.account_session_live() from public, anon, authenticated, service_role;

-- Same rules as before (20261201190000_strong_authentication.sql); only the session half calls the helper above,
-- which is where a banned or deleted account is now refused.
create or replace function private.session_assurance_allowed()
returns boolean language plpgsql stable security definer set search_path = '' as $$
declare actor_id uuid; claims jsonb;
begin
  if session_user in ('postgres', 'boombignose')
    and pg_catalog.current_setting('role', true) in ('none', 'postgres', 'boombignose') then return true; end if;
  if not private.account_session_live() then return false; end if;
  actor_id := auth.uid();
  claims := auth.jwt();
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

-- lib/auth/totp.ts mfaStep(), as a pure function: what a signed-in session still owes before it may use
-- the workspace. 'unavailable' is a token whose assurance level is neither aal1 nor aal2.
create function private.assurance_step(p_required boolean, p_has_totp boolean, p_has_factor boolean, p_aal text)
returns text language sql immutable set search_path = '' as $$
  select case
    when p_aal is null or p_aal not in ('aal1', 'aal2') then 'unavailable'
    when p_required and not p_has_totp then case when p_has_factor and p_aal <> 'aal2' then 'step-up' else 'enroll' end
    when p_has_factor then case when p_aal = 'aal2' then 'allowed' else 'step-up' end
    when p_required then 'enroll'
    else 'allowed'
  end;
$$;
revoke all on function private.assurance_step(boolean, boolean, boolean, text) from public, anon, authenticated, service_role;

-- The caller's session, second-step state, active workspace and account profile, in one call.
--   p_org_id        the workspace the caller last chose (the active_org cookie); used only when the caller
--                   is a working member of it, otherwise the earliest membership is active
--   p_mfa_required  whether the app requires a second step (BOOMBIGNOSE_MFA_OPTIONAL is not "1"). It only changes
--                   the returned `assurance` label, which the app acts on. What a session may read is enforced
--                   by row security from private.authentication_policy and never depends on this argument.
-- session_valid is false for a session that was deleted or has expired, and for a banned or deleted account
-- (all of it decided by private.account_session_live()); every other column is then empty. Membership, workspace, permissions and the profile are read only when
-- the row security gate would let the caller read them, so a step-up session sees no workspace, exactly as
-- the separate reads behave. Membership and permissions come from the pinned helpers, not from a copy.
create function public.session_context(p_org_id uuid default null, p_mfa_required boolean default true)
returns table (
  session_valid boolean,
  user_id uuid,
  session_id text,
  email text,
  assurance text,
  has_verified_totp boolean,
  org_id uuid,
  org_name text,
  role public.role_enum,
  permissions text[],
  segment text,
  locale text,
  display_mode text,
  sso_org_id uuid
)
language plpgsql stable security definer set search_path = '' as $$
declare
  v_uid uuid := auth.uid();
  v_claims jsonb := auth.jwt();
  v_email text;
  v_aal text;
  v_factor boolean;
  v_totp boolean;
  v_orgs uuid[];
  v_org uuid;
  v_org_name text;
  v_role public.role_enum;
  v_permissions text[];
  v_segment text;
  v_locale text;
  v_display_mode text;
  v_sso uuid;
begin
  if v_uid is null then return; end if;
  if not private.account_session_live() then
    return query select false, null::uuid, null::text, null::text, 'unavailable'::text, false,
      null::uuid, null::text, null::public.role_enum, null::text[], null::text, null::text, null::text, null::uuid;
    return;
  end if;
  v_aal := v_claims ->> 'aal';
  select count(*) > 0, coalesce(bool_or(f.factor_type = 'totp'), false) into v_factor, v_totp
    from auth.mfa_factors f where f.user_id = v_uid and f.status = 'verified';
  if private.session_assurance_allowed() then
    v_orgs := private.member_org_ids();
    select m.org_id, m.role into v_org, v_role from public.memberships m
      where m.user_id = v_uid and m.org_id = any (v_orgs)
      order by (m.org_id = p_org_id) desc nulls last, m.created_at, m.org_id limit 1;
    if v_org is not null then
      select o.name into v_org_name from public.organizations o where o.id = v_org;
      v_permissions := public.my_permissions(v_org);
    end if;
    select p.segment, p.locale, p.display_mode into v_segment, v_locale, v_display_mode
      from public.profiles p where p.id = v_uid;
  end if;
  if v_org is null then v_sso := public.required_workspace_sso(); end if;
  select u.email::text into v_email from auth.users u where u.id = v_uid;
  return query select true, v_uid, v_claims ->> 'session_id', v_email,
    private.assurance_step(coalesce(p_mfa_required, true), v_totp, v_factor, v_aal), v_totp,
    v_org, v_org_name, v_role, v_permissions, v_segment, v_locale, v_display_mode, v_sso;
end;
$$;
revoke all on function public.session_context(uuid, boolean) from public, anon, service_role;
grant execute on function public.session_context(uuid, boolean) to authenticated;
