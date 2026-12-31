-- API clients pause while the admin who approved them is deactivated (#764, owner option 2).
--
-- A client's approval belongs to the owner or admin who gave it
-- (api_clients.reviewer_id), and a backend client's service grant is held by
-- that person. While the approver's membership is deactivated the approval is
-- paused: no grant, code, token or refresh is issued, and tokens already issued
-- stop authenticating. Nothing is revoked, so either way back restores it:
--   * the approver is reactivated: the same grants and unexpired tokens work again;
--   * another active owner or admin approves the client again: they become its
--     approver, and the previous approver's service grant and tokens are retired
--     (a backend asks for a new client_credentials token held by the new approver).
-- "Is the approver active?" is private.is_org_member_user(org_id, reviewer_id)
-- (20261117050000_workspace_user_lifecycle.sql), read on every request, so no
-- deactivation path has to remember to update the clients.

-- ── Helper ──────────────────────────────────────────────────────────────────
-- A grant can mint or present tokens only while its client is approved, the
-- approver is active, and (for a service grant) the grant is held by that approver.
create function private.api_client_grant_live(p_grant public.api_client_grants)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select p_grant.id is not null and p_grant.revoked_at is null and exists (
    select 1 from public.api_clients c
    where c.org_id = p_grant.org_id
      and c.id = p_grant.client_record_id
      and c.status = 'approved'
      and private.is_org_member_user(c.org_id, c.reviewer_id)
      and (p_grant.grant_kind = 'user' or p_grant.user_id = c.reviewer_id)
  );
$$;
revoke all on function private.api_client_grant_live(public.api_client_grants) from public, anon, authenticated, service_role;

-- ── Members see only clients they can connect ───────────────────────────────
-- Owners and admins still see every client, including paused ones to approve again.
drop policy api_clients_read on public.api_clients;
create policy api_clients_read on public.api_clients
  for select to authenticated
  using (
    private.is_org_member(org_id)
    and (
      private.is_org_staff(org_id)
      or (status = 'approved' and private.is_org_member_user(org_id, reviewer_id))
    )
  );

-- ── Token issue: one gate for code exchange, refresh and client credentials ─
-- Body as in 20261114180000_api_client_registry.sql plus the live-grant check.
create or replace function private.api_client_issue_token(
  p_grant public.api_client_grants,
  p_scopes text[],
  p_access_hash text,
  p_refresh_hash text,
  p_via text
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_policy jsonb;
  v_access integer;
  v_refresh integer;
  v_now timestamptz := pg_catalog.now();
  v_id uuid;
  v_action text := case when p_via = 'refresh_token' then 'token_rotated' else 'token_issued' end;
begin
  if p_access_hash !~ '^[0-9a-f]{64}$' or p_refresh_hash !~ '^[0-9a-f]{64}$' or p_access_hash = p_refresh_hash then
    return jsonb_build_object('ok', false, 'error', 'invalid_request');
  end if;
  if not private.api_client_grant_live(p_grant) then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  v_policy := private.api_client_policy(p_grant.org_id);
  v_access := (v_policy->>'access_seconds')::integer;
  v_refresh := (v_policy->>'refresh_seconds')::integer;
  insert into public.api_client_tokens (
    org_id, grant_id, client_record_id, user_id, scopes,
    access_token_hash, access_expires_at, refresh_token_hash, refresh_expires_at
  ) values (
    p_grant.org_id, p_grant.id, p_grant.client_record_id, p_grant.user_id, p_scopes,
    p_access_hash, v_now + make_interval(secs => v_access),
    p_refresh_hash, v_now + make_interval(secs => v_refresh)
  ) returning id into v_id;
  perform private.api_client_audit(
    p_grant.org_id, 'api_client_token', v_id, v_action,
    case when v_action = 'token_rotated' then 'Rotated an API client token' else 'Issued an API client token' end,
    jsonb_build_object(
      'grant_id', p_grant.id,
      'via', p_via,
      'scopes', p_scopes,
      'expires_in', v_access,
      'refresh_expires_in', v_refresh,
      'preset', v_policy->>'preset'
    )
  );
  return jsonb_build_object(
    'ok', true,
    'token_id', v_id,
    'scopes', to_jsonb(p_scopes),
    'expires_in', v_access,
    'refresh_expires_in', v_refresh
  );
exception
  when unique_violation then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
end;
$$;
revoke all on function private.api_client_issue_token(public.api_client_grants, text[], text, text, text) from public, anon, authenticated, service_role;

-- ── Client credentials: refuse before a service grant is written ────────────
-- Body as in 20261114180000_api_client_registry.sql; the approver must be active.
create or replace function public.issue_api_client_service_token(
  p_client_key text,
  p_secret_hash text,
  p_scopes text[],
  p_access_hash text,
  p_refresh_hash text
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_client public.api_clients;
  v_scopes text[];
  v_grant public.api_client_grants;
begin
  if p_client_key is null or p_client_key !~ '^apc_[a-f0-9]{32}$' then
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  select * into v_client from public.api_clients where client_key = p_client_key for update;
  if not found then
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  if v_client.public_client or v_client.client_type <> 'backend' or not private.api_client_secret_ok(v_client, p_secret_hash) then
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  if v_client.status <> 'approved' or v_client.reviewer_id is null then
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  if not private.is_org_member_user(v_client.org_id, v_client.reviewer_id) then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  v_scopes := private.api_client_filter_scopes(v_client.allowed_scopes, p_scopes, 'system');
  if cardinality(v_scopes) < 1 then
    return jsonb_build_object('ok', false, 'error', 'invalid_scope');
  end if;
  v_grant := private.api_client_upsert_grant(
    v_client.org_id, v_client.id, v_client.reviewer_id, 'service', v_scopes
  );
  return private.api_client_issue_token(v_grant, v_scopes, p_access_hash, p_refresh_hash, 'client_credentials');
end;
$$;
revoke all on function public.issue_api_client_service_token(text, text, text[], text, text) from public, anon, authenticated;
grant execute on function public.issue_api_client_service_token(text, text, text[], text, text) to service_role;

-- ── User grants and PKCE codes ──────────────────────────────────────────────
-- Body as in 20261114180000_api_client_registry.sql; a paused client is not approved.
create or replace function private.api_client_prepare_user_grant(
  p_org_id uuid,
  p_client_key text,
  p_scopes text[]
)
returns public.api_client_grants
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_client public.api_clients;
  v_allowed text[];
begin
  if p_org_id is null or v_actor is null or not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode = '42501';
  end if;
  select * into v_client
  from public.api_clients
  where org_id = p_org_id and client_key = p_client_key
  for update;
  if not found then
    raise exception 'API client not found' using errcode = 'P0002';
  end if;
  if v_client.status <> 'approved' or not private.is_org_member_user(p_org_id, v_client.reviewer_id) then
    raise exception 'API client is not approved' using errcode = '22023';
  end if;
  v_allowed := private.api_client_filter_scopes(v_client.allowed_scopes, p_scopes, 'user');
  if cardinality(v_allowed) < 1 then
    raise exception 'No requested scope is allowed for this client' using errcode = '22023';
  end if;
  return private.api_client_upsert_grant(p_org_id, v_client.id, v_actor, 'user', v_allowed);
end;
$$;
revoke all on function private.api_client_prepare_user_grant(uuid, text, text[]) from public, anon, authenticated, service_role;

-- ── Presented tokens ────────────────────────────────────────────────────────
-- Body as in 20261122150000_workspace_sso_policy.sql plus the live-grant check.
create or replace function public.resolve_api_client_access(p_access_hash text)
returns jsonb language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.api_client_tokens t join public.api_client_grants g on g.id=t.grant_id and g.org_id=t.org_id
    join public.workspace_sso w on w.org_id=t.org_id and w.require_sso where t.access_token_hash=p_access_hash and g.grant_kind='user'
      and not exists(select 1 from public.memberships m where m.org_id=t.org_id and m.user_id=t.user_id and m.role='owner' and m.deactivated_at is null)) then
    return jsonb_build_object('ok',false);
  end if;
  if exists(select 1 from public.api_client_tokens t join public.api_client_grants g on g.id=t.grant_id and g.org_id=t.org_id
    where t.access_token_hash=p_access_hash and not private.api_client_grant_live(g)) then
    return jsonb_build_object('ok',false);
  end if;
  return private.resolve_api_client_access(p_access_hash);
end;
$$;
revoke all on function public.resolve_api_client_access(text) from public,anon,authenticated;
grant execute on function public.resolve_api_client_access(text) to service_role;

-- ── Approve again ───────────────────────────────────────────────────────────
-- Body as in 20261114180000_api_client_registry.sql. An approved client whose
-- approver is deactivated can be approved again by another owner or admin; the
-- previous approver's service grant and its tokens are retired.
create or replace function public.approve_api_client(p_org_id uuid, p_client_record_id uuid, p_confirm_wildcards boolean)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid;
  v_client public.api_clients;
  v_now timestamptz := pg_catalog.now();
  v_days integer;
  v_paused boolean;
  v_tokens integer := 0;
  v_grants integer := 0;
begin
  v_actor := private.api_client_assert_staff(p_org_id);
  v_client := private.api_client_lock(p_org_id, p_client_record_id);
  if v_client.status = 'revoked' then
    raise exception 'Revoked API clients cannot be changed' using errcode = '22023';
  end if;
  v_paused := v_client.status = 'approved' and not private.is_org_member_user(p_org_id, v_client.reviewer_id);
  if v_client.status not in ('pending', 'suspended') and not v_paused then
    raise exception 'API client is not awaiting approval' using errcode = '22023';
  end if;
  perform private.api_client_validate_allow_list(
    p_org_id, v_client.allowed_scopes, v_client.client_type, p_confirm_wildcards
  );
  v_days := (private.api_client_policy(p_org_id)->>'review_days')::integer;
  update public.api_client_tokens t
  set revoked_at = v_now, revoked_by = v_actor, revoke_reason = 'client_reapproved'
  from public.api_client_grants g
  where g.org_id = t.org_id and g.id = t.grant_id
    and g.grant_kind = 'service' and g.user_id <> v_actor
    and t.org_id = p_org_id and t.client_record_id = v_client.id and t.revoked_at is null;
  get diagnostics v_tokens = row_count;
  update public.api_client_grants
  set revoked_at = v_now, revoked_by = v_actor, revoke_reason = 'client_reapproved'
  where org_id = p_org_id and client_record_id = v_client.id
    and grant_kind = 'service' and user_id <> v_actor and revoked_at is null;
  get diagnostics v_grants = row_count;
  update public.api_clients
  set status = 'approved',
      reviewer_id = v_actor,
      reviewed_at = v_now,
      next_review_at = v_now + make_interval(days => v_days)
  where id = v_client.id;
  perform private.api_client_audit(
    p_org_id, 'api_client_registry', v_client.id, 'approved',
    'Approved API client ' || v_client.name,
    jsonb_build_object(
      'client_key', v_client.client_key,
      'scopes', v_client.allowed_scopes,
      'review_days', v_days,
      'owner_confirmed', coalesce(p_confirm_wildcards, false) and private.api_client_is_owner(p_org_id),
      'approver_deactivated', v_paused,
      'service_grants_retired', v_grants,
      'tokens_revoked', v_tokens
    )
  );
end;
$$;
revoke all on function public.approve_api_client(uuid, uuid, boolean) from public, anon, service_role;
grant execute on function public.approve_api_client(uuid, uuid, boolean) to authenticated;
