-- Team work-tracking MCP connector (#371).
-- OAuth 2.1 public-client registration (PKCE S256 mandatory), single-use
-- authorization codes, revocable per-member grants, owner-visible auditability,
-- and own-task command execution bounded by live workspace RBAC permissions.

create function private.valid_mcp_redirect_uri(p_uri text)
returns boolean
language sql
immutable
set search_path = ''
as $$
  select p_uri is not null
    and length(btrim(p_uri)) between 10 and 512
    and p_uri = btrim(p_uri)
    and p_uri !~ '[\s\x00-\x1f\x7f]'
    and position('#' in p_uri) = 0
    and split_part(regexp_replace(p_uri, '^https?://', ''), '/', 1) not like '%@%'
    and (
      p_uri ~ '^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/.*)?$'
      or p_uri ~ '^http://(127\.0\.0\.1|localhost|\[::1\])(:[0-9]{1,5})?(/.*)?$'
    );
$$;
revoke all on function private.valid_mcp_redirect_uri(text) from public, anon, authenticated, service_role;

create function private.mcp_activity_allowed(p_record_type public.record_type, p_perms text[])
returns boolean
language sql
immutable
set search_path = ''
as $$
  select case
    when p_record_type is null then true
    when p_record_type = 'client' then 'clients:access' = any(p_perms)
    when p_record_type = 'deal' then 'deals:access' = any(p_perms)
    when p_record_type = 'quote' then 'quotes:access' = any(p_perms)
    when p_record_type in ('invoice', 'subscription') then 'finance:access' = any(p_perms)
    when p_record_type = 'project' then 'projects:access' = any(p_perms)
    when p_record_type = 'vendor' then 'vendors:access' = any(p_perms)
    when p_record_type = 'purchase_order' then 'purchases:access' = any(p_perms)
    when p_record_type = 'expense_claim' then 'expenses:access' = any(p_perms)
    else false
  end;
$$;
revoke all on function private.mcp_activity_allowed(public.record_type, text[]) from public, anon, authenticated, service_role;

create function private.member_effective_mcp_scopes(
  p_org_id uuid,
  p_user_id uuid,
  p_requested text[]
)
returns text[]
language plpgsql
stable
security definer
set search_path = ''
as $$
declare
  v_role public.role_enum;
  v_requested text[];
  v_result text[] := '{}'::text[];
begin
  select role into v_role
  from public.memberships
  where org_id = p_org_id and user_id = p_user_id;

  if v_role is null then
    return '{}'::text[];
  end if;

  if p_requested is null or cardinality(p_requested) = 0 then
    v_requested := array['tasks:read'];
  else
    v_requested := p_requested;
  end if;

  if 'tasks:read' = any(v_requested) or 'tasks:write' = any(v_requested) then
    v_result := array_append(v_result, 'tasks:read');
  end if;

  if 'tasks:write' = any(v_requested)
     and v_role in ('owner', 'admin', 'accountant', 'member') then
    v_result := array_append(v_result, 'tasks:write');
  end if;

  return v_result;
end;
$$;
revoke all on function private.member_effective_mcp_scopes(uuid, uuid, text[]) from public, anon, authenticated, service_role;

create table public.mcp_work_clients (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_id text not null unique check (client_id ~ '^[a-z0-9][a-z0-9_-]{7,79}$'),
  client_name text not null check (length(btrim(client_name)) between 1 and 120),
  redirect_uris text[] not null check (
    cardinality(redirect_uris) between 1 and 10
    and array_position(redirect_uris, null) is null
  ),
  grant_types text[] not null default array['authorization_code', 'refresh_token'] check (
    cardinality(grant_types) between 1 and 2
    and grant_types <@ array['authorization_code', 'refresh_token']::text[]
    and 'authorization_code' = any(grant_types)
    and array_position(grant_types, null) is null
  ),
  registration_source text not null check (registration_source in ('owner', 'member', 'dynamic')),
  registered_by uuid references auth.users(id) on delete set null,
  revoked_at timestamptz,
  revoked_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id)
);

create index mcp_work_clients_org_created_idx
  on public.mcp_work_clients (org_id, created_at desc, id);
create index mcp_work_clients_registered_by_fk_idx
  on public.mcp_work_clients (registered_by);
create index mcp_work_clients_revoked_by_fk_idx
  on public.mcp_work_clients (revoked_by);

create table public.mcp_work_codes (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_record_id uuid not null,
  user_id uuid not null,
  code_hash text not null unique check (code_hash ~ '^[0-9a-f]{64}$'),
  redirect_uri text not null check (private.valid_mcp_redirect_uri(redirect_uri)),
  scopes text[] not null check (
    cardinality(scopes) between 1 and 2
    and scopes <@ array['tasks:read', 'tasks:write']::text[]
    and array_position(scopes, null) is null
  ),
  code_challenge text not null check (code_challenge ~ '^[A-Za-z0-9_-]{43,128}$'),
  code_challenge_method text not null default 'S256' check (code_challenge_method = 'S256'),
  expires_at timestamptz not null,
  consumed_at timestamptz,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, client_record_id) references public.mcp_work_clients(org_id, id) on delete cascade,
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create index mcp_work_codes_org_client_fk_idx
  on public.mcp_work_codes (org_id, client_record_id);
create index mcp_work_codes_org_user_fk_idx
  on public.mcp_work_codes (org_id, user_id, created_at desc);
create index mcp_work_codes_expires_idx
  on public.mcp_work_codes (expires_at);

create table public.mcp_work_grants (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_record_id uuid not null,
  user_id uuid not null,
  scopes text[] not null check (
    cardinality(scopes) between 1 and 2
    and scopes <@ array['tasks:read', 'tasks:write']::text[]
    and array_position(scopes, null) is null
  ),
  access_token_hash text not null unique check (access_token_hash ~ '^[0-9a-f]{64}$'),
  access_expires_at timestamptz not null,
  refresh_token_hash text unique check (refresh_token_hash is null or refresh_token_hash ~ '^[0-9a-f]{64}$'),
  refresh_expires_at timestamptz,
  last_used_at timestamptz,
  revoked_at timestamptz,
  revoked_by uuid references auth.users(id) on delete set null,
  revoke_reason text check (revoke_reason is null or length(revoke_reason) <= 240),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, client_record_id) references public.mcp_work_clients(org_id, id) on delete cascade,
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create index mcp_work_grants_org_client_fk_idx
  on public.mcp_work_grants (org_id, client_record_id, created_at desc);
create index mcp_work_grants_org_user_fk_idx
  on public.mcp_work_grants (org_id, user_id, created_at desc);
create index mcp_work_grants_revoked_by_fk_idx
  on public.mcp_work_grants (revoked_by);

create trigger set_updated_at before update on public.mcp_work_clients
  for each row execute function public.set_updated_at();
create trigger set_updated_at before update on public.mcp_work_grants
  for each row execute function public.set_updated_at();

do $$
declare target text;
begin
  foreach target in array array['mcp_work_clients', 'mcp_work_codes', 'mcp_work_grants'] loop
    execute format('alter table public.%I enable row level security', target);
    execute format('alter table public.%I force row level security', target);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', target);
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()', target);
  end loop;
end $$;

-- Clients: owner/admin see all workspace client registrations (including revoked and dynamic);
-- regular members see active workspace clients (needed for consent screen) and ones they registered.
grant select (
  id, org_id, client_id, client_name, redirect_uris, grant_types,
  registration_source, registered_by, revoked_at, revoked_by, created_at, updated_at
) on public.mcp_work_clients to authenticated;

create policy mcp_work_clients_read on public.mcp_work_clients
  for select to authenticated
  using (
    private.is_org_member(org_id)
    and (
      private.is_org_staff(org_id)
      or revoked_at is null
      or registered_by = (select auth.uid())
    )
  );

-- Grants: token hashes are NEVER selectable via table privileges.
-- Members see their own grants & revocations; owner/admin see all workspace grants & revocations.
grant select (
  id, org_id, client_record_id, user_id, scopes,
  access_expires_at, refresh_expires_at, last_used_at,
  revoked_at, revoked_by, revoke_reason, created_at, updated_at
) on public.mcp_work_grants to authenticated;

create policy mcp_work_grants_read on public.mcp_work_grants
  for select to authenticated
  using (
    private.is_org_member(org_id)
    and (
      user_id = (select auth.uid())
      or private.is_org_staff(org_id)
    )
  );

-- Authorization codes are single-use secrets exchanged only via security-definer RPCs.
create policy server_only on public.mcp_work_codes
  as restrictive for all to public
  using (false) with check (false);

-- Prevent authenticated callers from forging mcp_work_* audit rows directly.
create policy mcp_work_audit_trusted on public.audit_log
  as restrictive for insert to authenticated
  with check (left(entity, 9) <> 'mcp_work_');

-- ── Authenticated workspace session commands ───────────────────────────────

create function public.register_mcp_work_client(
  p_org_id uuid,
  p_client_id text,
  p_client_name text,
  p_redirect_uris text[]
)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_source text;
  v_clean_uris text[] := '{}'::text[];
  v_uri text;
  v_id uuid;
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode = '42501';
  end if;

  if p_client_id is null or p_client_id !~ '^[a-z0-9][a-z0-9_-]{7,79}$' then
    raise exception 'Invalid client identifier' using errcode = '22023';
  end if;

  if p_client_name is null or length(btrim(p_client_name)) not between 1 and 120 then
    raise exception 'Client name must be 1 to 120 characters' using errcode = '22023';
  end if;

  if p_redirect_uris is null or cardinality(p_redirect_uris) not between 1 and 10 then
    raise exception 'Provide 1 to 10 redirect URIs' using errcode = '22023';
  end if;

  foreach v_uri in array p_redirect_uris loop
    v_uri := btrim(coalesce(v_uri, ''));
    if not private.valid_mcp_redirect_uri(v_uri) then
      raise exception 'Redirect URI must use https or loopback http without fragments' using errcode = '22023';
    end if;
    if not (v_uri = any(v_clean_uris)) then
      v_clean_uris := array_append(v_clean_uris, v_uri);
    end if;
  end loop;

  v_source := case when private.is_org_staff(p_org_id) then 'owner' else 'member' end;

  insert into public.mcp_work_clients (
    org_id, client_id, client_name, redirect_uris, registration_source, registered_by
  )
  values (
    p_org_id, p_client_id, btrim(p_client_name), v_clean_uris, v_source, v_actor
  )
  returning id into v_id;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'mcp_work_client',
    v_id,
    'client_registered',
    'Registered MCP client ' || btrim(p_client_name),
    jsonb_build_object('client_id', p_client_id, 'source', v_source, 'redirect_uris', v_clean_uris)
  );

  return v_id;
end;
$$;
revoke all on function public.register_mcp_work_client(uuid, text, text, text[]) from public, anon, service_role;
grant execute on function public.register_mcp_work_client(uuid, text, text, text[]) to authenticated;

create function public.issue_mcp_work_code(
  p_org_id uuid,
  p_client_id text,
  p_redirect_uri text,
  p_scopes text[],
  p_code_hash text,
  p_code_challenge text
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_client public.mcp_work_clients;
  v_scopes text[];
  v_code_id uuid;
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode = '42501';
  end if;

  if p_code_hash is null or p_code_hash !~ '^[0-9a-f]{64}$' then
    raise exception 'Invalid code digest' using errcode = '22023';
  end if;

  if p_code_challenge is null or p_code_challenge !~ '^[A-Za-z0-9_-]{43,128}$' then
    raise exception 'PKCE S256 code_challenge is required' using errcode = '22023';
  end if;

  select * into v_client
  from public.mcp_work_clients
  where org_id = p_org_id
    and client_id = p_client_id
    and revoked_at is null;

  if not found then
    raise exception 'Active MCP client not found in this workspace' using errcode = '22023';
  end if;

  if p_redirect_uri is null or not (p_redirect_uri = any(v_client.redirect_uris)) then
    raise exception 'Redirect URI does not match registered client' using errcode = '22023';
  end if;

  v_scopes := private.member_effective_mcp_scopes(p_org_id, v_actor, p_scopes);
  if cardinality(v_scopes) = 0 then
    raise exception 'No eligible scopes for member' using errcode = '42501';
  end if;

  insert into public.mcp_work_codes (
    org_id, client_record_id, user_id, code_hash, redirect_uri,
    scopes, code_challenge, code_challenge_method, expires_at
  )
  values (
    p_org_id, v_client.id, v_actor, p_code_hash, p_redirect_uri,
    v_scopes, p_code_challenge, 'S256', now() + interval '5 minutes'
  )
  returning id into v_code_id;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'mcp_work_grant',
    v_code_id,
    'authorization_code_issued',
    'Authorized MCP code for ' || v_client.client_name,
    jsonb_build_object('client_id', v_client.client_id, 'scopes', v_scopes)
  );

  return jsonb_build_object(
    'code_record_id', v_code_id,
    'client_record_id', v_client.id,
    'scopes', v_scopes,
    'redirect_uri', p_redirect_uri
  );
end;
$$;
revoke all on function public.issue_mcp_work_code(uuid, text, text, text[], text, text) from public, anon, service_role;
grant execute on function public.issue_mcp_work_code(uuid, text, text, text[], text, text) to authenticated;

create function public.revoke_mcp_work_grant(
  p_org_id uuid,
  p_grant_id uuid,
  p_reason text default null
)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_grant public.mcp_work_grants;
  v_clean_reason text := nullif(left(btrim(coalesce(p_reason, '')), 240), '');
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode = '42501';
  end if;

  select * into v_grant
  from public.mcp_work_grants
  where org_id = p_org_id and id = p_grant_id
  for update;

  if not found then
    raise exception 'Grant not found in workspace' using errcode = 'P0002';
  end if;

  if v_grant.user_id is distinct from v_actor and not private.is_org_staff(p_org_id) then
    raise exception 'Only the grant owner or a workspace owner/admin can revoke this grant' using errcode = '42501';
  end if;

  if v_grant.revoked_at is not null then
    return false;
  end if;

  update public.mcp_work_grants
  set revoked_at = now(),
      revoked_by = v_actor,
      revoke_reason = coalesce(v_clean_reason, case when v_grant.user_id = v_actor then 'member_revoked' else 'owner_revoked' end),
      refresh_token_hash = null
  where org_id = p_org_id and id = p_grant_id;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'mcp_work_grant',
    p_grant_id,
    'grant_revoked',
    'Revoked MCP grant',
    jsonb_build_object('grant_user_id', v_grant.user_id, 'reason', coalesce(v_clean_reason, 'manual'))
  );

  return true;
end;
$$;
revoke all on function public.revoke_mcp_work_grant(uuid, uuid, text) from public, anon, service_role;
grant execute on function public.revoke_mcp_work_grant(uuid, uuid, text) to authenticated;

create function public.revoke_mcp_work_client(
  p_org_id uuid,
  p_client_record_id uuid
)
returns integer
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_client public.mcp_work_clients;
  v_revoked_grants integer := 0;
begin
  if p_org_id is null or not private.is_org_staff(p_org_id) then
    raise exception 'Only a workspace owner or admin can revoke client registrations' using errcode = '42501';
  end if;

  select * into v_client
  from public.mcp_work_clients
  where org_id = p_org_id and id = p_client_record_id
  for update;

  if not found then
    raise exception 'Client registration not found in workspace' using errcode = 'P0002';
  end if;

  update public.mcp_work_clients
  set revoked_at = coalesce(revoked_at, now()),
      revoked_by = coalesce(revoked_by, v_actor)
  where org_id = p_org_id and id = p_client_record_id;

  update public.mcp_work_codes
  set consumed_at = now()
  where org_id = p_org_id
    and client_record_id = p_client_record_id
    and consumed_at is null;

  update public.mcp_work_grants
  set revoked_at = now(),
      revoked_by = v_actor,
      revoke_reason = 'client_revoked',
      refresh_token_hash = null
  where org_id = p_org_id
    and client_record_id = p_client_record_id
    and revoked_at is null;
  get diagnostics v_revoked_grants = row_count;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'mcp_work_client',
    p_client_record_id,
    'client_revoked',
    'Revoked MCP client ' || v_client.client_name,
    jsonb_build_object('client_id', v_client.client_id, 'revoked_grants', v_revoked_grants)
  );

  return v_revoked_grants;
end;
$$;
revoke all on function public.revoke_mcp_work_client(uuid, uuid) from public, anon, service_role;
grant execute on function public.revoke_mcp_work_client(uuid, uuid) to authenticated;

-- ── Transport / Token server commands (service_role only) ──────────────────

create function public.register_dynamic_mcp_work_client(
  p_org_id uuid,
  p_client_id text,
  p_client_name text,
  p_redirect_uris text[]
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_org_id uuid := p_org_id;
  v_org_count integer;
  v_recent_count integer;
  v_clean_uris text[] := '{}'::text[];
  v_uri text;
  v_id uuid;
begin
  if v_org_id is not null then
    if not exists (select 1 from public.organizations where id = v_org_id) then
      raise exception 'Workspace not found' using errcode = '22023';
    end if;
  else
    select count(*)::int, max(id::text)::uuid
    into v_org_count, v_org_id
    from public.organizations;

    if v_org_count <> 1 or v_org_id is null then
      raise exception 'Specify org_id when registering a client on a multi-workspace server' using errcode = '22023';
    end if;
  end if;

  select count(*)::int into v_recent_count
  from public.mcp_work_clients
  where org_id = v_org_id
    and registration_source = 'dynamic'
    and created_at > now() - interval '1 hour';

  if v_recent_count >= 30 then
    raise exception 'Dynamic client registration rate limit exceeded' using errcode = 'P0001';
  end if;

  if p_client_id is null or p_client_id !~ '^[a-z0-9][a-z0-9_-]{7,79}$' then
    raise exception 'Invalid client identifier' using errcode = '22023';
  end if;

  if p_client_name is null or length(btrim(p_client_name)) not between 1 and 120 then
    raise exception 'Client name must be 1 to 120 characters' using errcode = '22023';
  end if;

  if p_redirect_uris is null or cardinality(p_redirect_uris) not between 1 and 10 then
    raise exception 'Provide 1 to 10 redirect URIs' using errcode = '22023';
  end if;

  foreach v_uri in array p_redirect_uris loop
    v_uri := btrim(coalesce(v_uri, ''));
    if not private.valid_mcp_redirect_uri(v_uri) then
      raise exception 'Redirect URI must use https or loopback http without fragments' using errcode = '22023';
    end if;
    if not (v_uri = any(v_clean_uris)) then
      v_clean_uris := array_append(v_clean_uris, v_uri);
    end if;
  end loop;

  insert into public.mcp_work_clients (
    org_id, client_id, client_name, redirect_uris, registration_source, registered_by
  )
  values (
    v_org_id, p_client_id, btrim(p_client_name), v_clean_uris, 'dynamic', null
  )
  returning id into v_id;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    v_org_id,
    null,
    'mcp_work_client',
    v_id,
    'dynamic_client_registered',
    'Dynamically registered MCP client ' || btrim(p_client_name),
    jsonb_build_object('client_id', p_client_id, 'redirect_uris', v_clean_uris)
  );

  return jsonb_build_object(
    'id', v_id,
    'org_id', v_org_id,
    'client_id', p_client_id,
    'client_name', btrim(p_client_name),
    'redirect_uris', v_clean_uris,
    'grant_types', array['authorization_code', 'refresh_token']
  );
end;
$$;
revoke all on function public.register_dynamic_mcp_work_client(uuid, text, text, text[]) from public, anon, authenticated;
grant execute on function public.register_dynamic_mcp_work_client(uuid, text, text, text[]) to service_role;

create function public.exchange_mcp_work_code(
  p_client_id text,
  p_redirect_uri text,
  p_code_hash text,
  p_verifier_s256 text,
  p_access_hash text,
  p_refresh_hash text
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_code public.mcp_work_codes;
  v_client public.mcp_work_clients;
  v_scopes text[];
  v_grant_id uuid;
begin
  if p_code_hash is null or p_code_hash !~ '^[0-9a-f]{64}$'
     or p_access_hash is null or p_access_hash !~ '^[0-9a-f]{64}$'
     or p_refresh_hash is null or p_refresh_hash !~ '^[0-9a-f]{64}$' then
    return jsonb_build_object('ok', false, 'error', 'invalid_request', 'error_description', 'Malformed token digest.');
  end if;

  select * into v_code
  from public.mcp_work_codes
  where code_hash = p_code_hash
  for update;

  if not found then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Authorization code is unknown.');
  end if;

  if v_code.consumed_at is not null then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Authorization code has already been used.');
  end if;

  -- Burn single-use code immediately, even if verification below fails.
  update public.mcp_work_codes
  set consumed_at = now()
  where id = v_code.id;

  if v_code.expires_at <= now() then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Authorization code has expired.');
  end if;

  select * into v_client
  from public.mcp_work_clients
  where org_id = v_code.org_id and id = v_code.client_record_id;

  if not found or v_client.revoked_at is not null or v_client.client_id is distinct from p_client_id then
    return jsonb_build_object('ok', false, 'error', 'invalid_client', 'error_description', 'Client is invalid or revoked.');
  end if;

  if v_code.redirect_uri is distinct from p_redirect_uri then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Redirect URI mismatch.');
  end if;

  if p_verifier_s256 is null or v_code.code_challenge is distinct from p_verifier_s256 then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'PKCE code_verifier check failed.');
  end if;

  v_scopes := private.member_effective_mcp_scopes(v_code.org_id, v_code.user_id, v_code.scopes);
  if cardinality(v_scopes) = 0 then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Member no longer holds workspace access.');
  end if;

  insert into public.mcp_work_grants (
    org_id, client_record_id, user_id, scopes,
    access_token_hash, access_expires_at,
    refresh_token_hash, refresh_expires_at
  )
  values (
    v_code.org_id, v_client.id, v_code.user_id, v_scopes,
    p_access_hash, now() + interval '1 hour',
    p_refresh_hash, now() + interval '30 days'
  )
  returning id into v_grant_id;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    v_code.org_id,
    v_code.user_id,
    'mcp_work_grant',
    v_grant_id,
    'grant_issued',
    'Issued MCP grant for ' || v_client.client_name,
    jsonb_build_object('client_id', v_client.client_id, 'scopes', v_scopes)
  );

  return jsonb_build_object(
    'ok', true,
    'grant_id', v_grant_id,
    'org_id', v_code.org_id,
    'user_id', v_code.user_id,
    'scopes', v_scopes,
    'expires_in', 3600
  );
end;
$$;
revoke all on function public.exchange_mcp_work_code(text, text, text, text, text, text) from public, anon, authenticated;
grant execute on function public.exchange_mcp_work_code(text, text, text, text, text, text) to service_role;

create function public.rotate_mcp_work_grant(
  p_client_id text,
  p_refresh_hash text,
  p_new_access_hash text,
  p_new_refresh_hash text
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_grant public.mcp_work_grants;
  v_client public.mcp_work_clients;
  v_scopes text[];
begin
  if p_refresh_hash is null or p_refresh_hash !~ '^[0-9a-f]{64}$'
     or p_new_access_hash is null or p_new_access_hash !~ '^[0-9a-f]{64}$'
     or p_new_refresh_hash is null or p_new_refresh_hash !~ '^[0-9a-f]{64}$' then
    return jsonb_build_object('ok', false, 'error', 'invalid_request', 'error_description', 'Malformed token digest.');
  end if;

  select * into v_grant
  from public.mcp_work_grants
  where refresh_token_hash = p_refresh_hash
  for update;

  if not found then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Refresh token is invalid or rotated.');
  end if;

  if v_grant.revoked_at is not null or v_grant.refresh_expires_at is null or v_grant.refresh_expires_at <= now() then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Grant is expired or revoked.');
  end if;

  select * into v_client
  from public.mcp_work_clients
  where org_id = v_grant.org_id and id = v_grant.client_record_id;

  if not found or v_client.revoked_at is not null or v_client.client_id is distinct from p_client_id then
    return jsonb_build_object('ok', false, 'error', 'invalid_client', 'error_description', 'Client is invalid or revoked.');
  end if;

  v_scopes := private.member_effective_mcp_scopes(v_grant.org_id, v_grant.user_id, v_grant.scopes);
  if cardinality(v_scopes) = 0 then
    update public.mcp_work_grants
    set revoked_at = now(),
        revoke_reason = 'membership_removed',
        refresh_token_hash = null
    where id = v_grant.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_grant', 'error_description', 'Member no longer holds workspace access.');
  end if;

  update public.mcp_work_grants
  set scopes = v_scopes,
      access_token_hash = p_new_access_hash,
      access_expires_at = now() + interval '1 hour',
      refresh_token_hash = p_new_refresh_hash,
      refresh_expires_at = now() + interval '30 days'
  where id = v_grant.id;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    v_grant.org_id,
    v_grant.user_id,
    'mcp_work_grant',
    v_grant.id,
    'grant_refreshed',
    'Rotated MCP grant tokens for ' || v_client.client_name,
    jsonb_build_object('client_id', v_client.client_id, 'scopes', v_scopes)
  );

  return jsonb_build_object(
    'ok', true,
    'grant_id', v_grant.id,
    'org_id', v_grant.org_id,
    'user_id', v_grant.user_id,
    'scopes', v_scopes,
    'expires_in', 3600
  );
end;
$$;
revoke all on function public.rotate_mcp_work_grant(text, text, text, text) from public, anon, authenticated;
grant execute on function public.rotate_mcp_work_grant(text, text, text, text) to service_role;

create function public.revoke_mcp_work_token(p_token_hash text)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_grant public.mcp_work_grants;
begin
  if p_token_hash is null or p_token_hash !~ '^[0-9a-f]{64}$' then
    return false;
  end if;

  select * into v_grant
  from public.mcp_work_grants
  where (access_token_hash = p_token_hash or refresh_token_hash = p_token_hash)
    and revoked_at is null
  for update;

  if not found then
    return true;
  end if;

  update public.mcp_work_grants
  set revoked_at = now(),
      revoke_reason = 'token_revocation_endpoint',
      refresh_token_hash = null
  where id = v_grant.id;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    v_grant.org_id,
    v_grant.user_id,
    'mcp_work_grant',
    v_grant.id,
    'grant_revoked',
    'Revoked MCP grant via OAuth revocation endpoint',
    jsonb_build_object('grant_user_id', v_grant.user_id)
  );

  return true;
end;
$$;
revoke all on function public.revoke_mcp_work_token(text) from public, anon, authenticated;
grant execute on function public.revoke_mcp_work_token(text) to service_role;

create function public.resolve_mcp_work_actor(p_access_hash text)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_grant public.mcp_work_grants;
  v_client public.mcp_work_clients;
  v_org_name text;
  v_role public.role_enum;
  v_perms text[];
  v_scopes text[];
begin
  if p_access_hash is null or p_access_hash !~ '^[0-9a-f]{64}$' then
    return null;
  end if;

  select * into v_grant
  from public.mcp_work_grants
  where access_token_hash = p_access_hash;

  if not found or v_grant.revoked_at is not null or v_grant.access_expires_at <= now() then
    return null;
  end if;

  select * into v_client
  from public.mcp_work_clients
  where org_id = v_grant.org_id and id = v_grant.client_record_id;

  if not found or v_client.revoked_at is not null then
    return null;
  end if;

  select o.name, m.role
  into v_org_name, v_role
  from public.organizations o
  join public.memberships m on m.org_id = o.id and m.user_id = v_grant.user_id
  where o.id = v_grant.org_id;

  if v_role is null then
    return null;
  end if;

  select coalesce(array_agg(distinct rp.permission_key order by rp.permission_key), '{}'::text[])
  into v_perms
  from public.user_roles ur
  join public.role_permissions rp on rp.role_key = ur.role_key
  where ur.org_id = v_grant.org_id and ur.user_id = v_grant.user_id;

  v_scopes := private.member_effective_mcp_scopes(v_grant.org_id, v_grant.user_id, v_grant.scopes);
  if cardinality(v_scopes) = 0 then
    return null;
  end if;

  update public.mcp_work_grants
  set last_used_at = now()
  where id = v_grant.id;

  return jsonb_build_object(
    'grant_id', v_grant.id,
    'org_id', v_grant.org_id,
    'org_name', v_org_name,
    'user_id', v_grant.user_id,
    'role', v_role,
    'scopes', v_scopes,
    'permissions', v_perms,
    'client_id', v_client.client_id,
    'client_name', v_client.client_name
  );
end;
$$;
revoke all on function public.resolve_mcp_work_actor(text) from public, anon, authenticated;
grant execute on function public.resolve_mcp_work_actor(text) to service_role;

create function public.mcp_work_task_command(
  p_access_hash text,
  p_action text,
  p_args jsonb default '{}'::jsonb
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor jsonb;
  v_grant_id uuid;
  v_org_id uuid;
  v_user_id uuid;
  v_role text;
  v_scopes text[];
  v_perms text[];
  v_client_id text;
  v_kind text;
  v_done_filter boolean;
  v_limit integer;
  v_task_id uuid;
  v_ticket public.tickets;
  v_ptask public.project_tasks;
  v_activity public.activities;
  v_status text;
  v_done boolean;
  v_due_date date;
  v_title text;
  v_description text;
  v_priority text;
  v_estimate integer;
  v_body text;
  v_comment_id uuid;
  v_allowed_kinds text[] := array['activity'];
  v_writable_kinds text[] := '{}'::text[];
  v_items jsonb;
  v_columns jsonb;
  v_comments jsonb;
  v_project_name text;
begin
  if p_args is null or jsonb_typeof(p_args) <> 'object' or octet_length(p_args::text) > 32768 then
    raise exception 'Invalid task command arguments' using errcode = '22023';
  end if;

  v_actor := public.resolve_mcp_work_actor(p_access_hash);
  if v_actor is null then
    raise exception 'Invalid, expired, or revoked access token' using errcode = '28000';
  end if;

  v_grant_id := (v_actor->>'grant_id')::uuid;
  v_org_id := (v_actor->>'org_id')::uuid;
  v_user_id := (v_actor->>'user_id')::uuid;
  v_role := v_actor->>'role';
  v_client_id := v_actor->>'client_id';
  select coalesce(array_agg(x), '{}'::text[]) into v_scopes from jsonb_array_elements_text(v_actor->'scopes') x;
  select coalesce(array_agg(x), '{}'::text[]) into v_perms from jsonb_array_elements_text(v_actor->'permissions') x;

  -- Bind verified member identity to transaction-local JWT claims so audit/event triggers record auth.uid().
  perform pg_catalog.set_config(
    'request.jwt.claims',
    json_build_object('sub', v_user_id::text, 'role', 'authenticated', 'aal', 'aal2')::text,
    true
  );
  perform pg_catalog.set_config('request.jwt.claim.sub', v_user_id::text, true);

  if 'tickets:access' = any(v_perms) then
    v_allowed_kinds := array_prepend('ticket', v_allowed_kinds);
    if 'tasks:write' = any(v_scopes) and v_role in ('owner', 'admin', 'member') then
      v_writable_kinds := array_append(v_writable_kinds, 'ticket');
    end if;
  end if;

  if 'projects:access' = any(v_perms) then
    v_allowed_kinds := array_append(v_allowed_kinds, 'project_task');
    if 'tasks:write' = any(v_scopes) and v_role in ('owner', 'admin', 'accountant', 'member') then
      v_writable_kinds := array_append(v_writable_kinds, 'project_task');
    end if;
  end if;

  if 'tasks:write' = any(v_scopes) and v_role in ('owner', 'admin', 'accountant', 'member') then
    v_writable_kinds := array_append(v_writable_kinds, 'activity');
  end if;

  if p_action = 'list_my_tasks' then
    if not ('tasks:read' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:read scope' using errcode = '42501';
    end if;

    v_kind := coalesce(nullif(p_args->>'kind', ''), 'all');
    if v_kind not in ('all', 'ticket', 'project_task', 'activity') then
      raise exception 'Unknown task kind' using errcode = '22023';
    end if;
    if v_kind <> 'all' and not (v_kind = any(v_allowed_kinds)) then
      raise exception 'Module access denied for requested task kind' using errcode = '42501';
    end if;

    if p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then
      v_done_filter := (p_args->>'done')::boolean;
    else
      v_done_filter := null;
    end if;

    v_limit := coalesce((p_args->>'limit')::int, 25);
    if v_limit < 1 or v_limit > 50 then
      raise exception 'Limit must be between 1 and 50' using errcode = '22023';
    end if;

    with combined as (
      select
        'ticket'::text as kind,
        t.id,
        'TKT-' || t.ticket_number::text as code,
        t.title,
        t.status,
        t.priority,
        t.done,
        t.due_date,
        p.name as project_name,
        null::text as record_type,
        t.updated_at
      from public.tickets t
      join public.projects p on p.org_id = t.org_id and p.id = t.project_id
      where 'ticket' = any(v_allowed_kinds)
        and (v_kind in ('all', 'ticket'))
        and t.org_id = v_org_id
        and t.assignee = v_user_id
        and (v_done_filter is null or t.done = v_done_filter)

      union all

      select
        'project_task'::text as kind,
        pt.id,
        null::text as code,
        pt.title,
        pt.status::text as status,
        null::text as priority,
        pt.done,
        pt.due_date,
        p.name as project_name,
        null::text as record_type,
        pt.updated_at
      from public.project_tasks pt
      join public.projects p on p.org_id = pt.org_id and p.id = pt.project_id
      where 'project_task' = any(v_allowed_kinds)
        and (v_kind in ('all', 'project_task'))
        and pt.org_id = v_org_id
        and pt.assignee = v_user_id
        and (v_done_filter is null or pt.done = v_done_filter)

      union all

      select
        'activity'::text as kind,
        a.id,
        null::text as code,
        coalesce(nullif(left(btrim(coalesce(a.body, '')), 240), ''), a.type::text) as title,
        case when a.done then 'done' else 'todo' end as status,
        null::text as priority,
        a.done,
        a.due_date,
        null::text as project_name,
        a.record_type::text as record_type,
        a.updated_at
      from public.activities a
      where (v_kind in ('all', 'activity'))
        and a.org_id = v_org_id
        and a.owner = v_user_id
        and private.mcp_activity_allowed(a.record_type, v_perms)
        and (v_done_filter is null or a.done = v_done_filter)
    ),
    ordered as (
      select *
      from combined
      order by done asc, due_date asc nulls last, updated_at desc, id asc
      limit v_limit
    )
    select coalesce(jsonb_agg(to_jsonb(ordered)), '[]'::jsonb)
    into v_items
    from ordered;

    return jsonb_build_object(
      'items', v_items,
      'allowed_kinds', v_allowed_kinds,
      'writable_kinds', v_writable_kinds
    );

  elsif p_action = 'get_my_task' then
    if not ('tasks:read' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:read scope' using errcode = '42501';
    end if;

    v_kind := p_args->>'kind';
    v_task_id := (p_args->>'id')::uuid;
    if v_kind is null or v_task_id is null or v_kind not in ('ticket', 'project_task', 'activity') then
      raise exception 'Task kind and id are required' using errcode = '22023';
    end if;
    if not (v_kind = any(v_allowed_kinds)) then
      raise exception 'Module access denied for requested task kind' using errcode = '42501';
    end if;

    if v_kind = 'ticket' then
      select t.* into v_ticket
      from public.tickets t
      where t.org_id = v_org_id and t.id = v_task_id and t.assignee = v_user_id;
      if not found then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      select name into v_project_name
      from public.projects
      where org_id = v_org_id and id = v_ticket.project_id;

      select coalesce(
        jsonb_agg(jsonb_build_object('key', key, 'label', label, 'is_done', is_done) order by position, created_at, id),
        jsonb_build_array(
          jsonb_build_object('key', 'todo', 'label', 'To do', 'is_done', false),
          jsonb_build_object('key', 'in_progress', 'label', 'In progress', 'is_done', false),
          jsonb_build_object('key', 'in_review', 'label', 'In review', 'is_done', false),
          jsonb_build_object('key', 'done', 'label', 'Done', 'is_done', true)
        )
      )
      into v_columns
      from public.ticket_board_columns
      where org_id = v_org_id;

      select coalesce(jsonb_agg(to_jsonb(c)), '[]'::jsonb)
      into v_comments
      from (
        select id, author_id, body, created_at
        from public.ticket_comments
        where org_id = v_org_id and ticket_id = v_ticket.id
        order by created_at desc, id desc
        limit 10
      ) c;

      return jsonb_build_object(
        'kind', 'ticket',
        'writable', ('ticket' = any(v_writable_kinds)),
        'task', jsonb_build_object(
          'id', v_ticket.id,
          'code', 'TKT-' || v_ticket.ticket_number::text,
          'title', v_ticket.title,
          'description', v_ticket.description,
          'ticket_type', v_ticket.ticket_type,
          'priority', v_ticket.priority,
          'status', v_ticket.status,
          'done', v_ticket.done,
          'due_date', v_ticket.due_date,
          'estimate', v_ticket.estimate,
          'labels', v_ticket.labels,
          'project_id', v_ticket.project_id,
          'project_name', v_project_name,
          'updated_at', v_ticket.updated_at
        ),
        'board_columns', v_columns,
        'comments', v_comments
      );

    elsif v_kind = 'project_task' then
      select pt.* into v_ptask
      from public.project_tasks pt
      where pt.org_id = v_org_id and pt.id = v_task_id and pt.assignee = v_user_id;
      if not found then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      select name into v_project_name
      from public.projects
      where org_id = v_org_id and id = v_ptask.project_id;

      return jsonb_build_object(
        'kind', 'project_task',
        'writable', ('project_task' = any(v_writable_kinds)),
        'task', jsonb_build_object(
          'id', v_ptask.id,
          'title', v_ptask.title,
          'status', v_ptask.status,
          'done', v_ptask.done,
          'due_date', v_ptask.due_date,
          'project_id', v_ptask.project_id,
          'project_name', v_project_name,
          'updated_at', v_ptask.updated_at
        )
      );

    else
      select a.* into v_activity
      from public.activities a
      where a.org_id = v_org_id and a.id = v_task_id and a.owner = v_user_id;
      if not found or not private.mcp_activity_allowed(v_activity.record_type, v_perms) then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      return jsonb_build_object(
        'kind', 'activity',
        'writable', ('activity' = any(v_writable_kinds)),
        'task', jsonb_build_object(
          'id', v_activity.id,
          'activity_type', v_activity.type,
          'body', coalesce(v_activity.body, ''),
          'done', v_activity.done,
          'due_date', v_activity.due_date,
          'record_type', v_activity.record_type,
          'record_id', v_activity.record_id,
          'updated_at', v_activity.updated_at
        )
      );
    end if;

  elsif p_action = 'update_my_task' then
    if not ('tasks:write' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:write scope' using errcode = '42501';
    end if;

    if p_args ?| array['assignee', 'owner', 'org_id', 'reporter', 'user_id'] then
      raise exception 'Reassigning task ownership is not permitted' using errcode = '22023';
    end if;

    v_kind := p_args->>'kind';
    v_task_id := (p_args->>'id')::uuid;
    if v_kind is null or v_task_id is null or v_kind not in ('ticket', 'project_task', 'activity') then
      raise exception 'Task kind and id are required' using errcode = '22023';
    end if;
    if not (v_kind = any(v_allowed_kinds)) then
      raise exception 'Module access denied for requested task kind' using errcode = '42501';
    end if;
    if not (v_kind = any(v_writable_kinds)) then
      raise exception 'Write permission denied for requested task kind' using errcode = '42501';
    end if;

    if v_kind = 'ticket' then
      select * into v_ticket
      from public.tickets
      where org_id = v_org_id and id = v_task_id
      for update;

      if not found or v_ticket.assignee is distinct from v_user_id then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      v_title := case when p_args ? 'title' then btrim(coalesce(p_args->>'title', '')) else v_ticket.title end;
      v_description := case when p_args ? 'description' then coalesce(p_args->>'description', '') else v_ticket.description end;
      v_priority := case when p_args ? 'priority' then p_args->>'priority' else v_ticket.priority end;
      v_due_date := case
        when not (p_args ? 'due_date') then v_ticket.due_date
        when jsonb_typeof(p_args->'due_date') = 'null' or nullif(p_args->>'due_date', '') is null then null
        else (p_args->>'due_date')::date
      end;
      v_estimate := case
        when not (p_args ? 'estimate') then v_ticket.estimate
        when jsonb_typeof(p_args->'estimate') = 'null' then null
        else (p_args->>'estimate')::int
      end;

      if p_args ? 'status' and nullif(p_args->>'status', '') is not null then
        v_status := p_args->>'status';
      elsif p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then
        v_done := (p_args->>'done')::boolean;
        if v_done then
          select key into v_status
          from public.ticket_board_columns
          where org_id = v_org_id and is_done = true
          order by position asc, created_at asc, id asc
          limit 1;
          v_status := coalesce(v_status, 'done');
        elsif v_ticket.done then
          select key into v_status
          from public.ticket_board_columns
          where org_id = v_org_id and is_done = false
          order by position asc, created_at asc, id asc
          limit 1;
          v_status := coalesce(v_status, 'todo');
        else
          v_status := v_ticket.status;
        end if;
      else
        v_status := v_ticket.status;
      end if;

      update public.tickets
      set title = v_title,
          description = v_description,
          priority = v_priority,
          status = v_status,
          due_date = v_due_date,
          estimate = v_estimate
      where org_id = v_org_id and id = v_task_id
      returning * into v_ticket;

      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
      values (
        v_org_id,
        v_user_id,
        'mcp_work_task',
        v_ticket.id,
        'ticket_updated',
        'Updated own ticket TKT-' || v_ticket.ticket_number::text || ' via MCP',
        jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'status', v_ticket.status, 'done', v_ticket.done)
      );

      return jsonb_build_object(
        'kind', 'ticket',
        'task', jsonb_build_object(
          'id', v_ticket.id,
          'code', 'TKT-' || v_ticket.ticket_number::text,
          'title', v_ticket.title,
          'priority', v_ticket.priority,
          'status', v_ticket.status,
          'done', v_ticket.done,
          'due_date', v_ticket.due_date,
          'estimate', v_ticket.estimate,
          'updated_at', v_ticket.updated_at
        )
      );

    elsif v_kind = 'project_task' then
      select * into v_ptask
      from public.project_tasks
      where org_id = v_org_id and id = v_task_id
      for update;

      if not found or v_ptask.assignee is distinct from v_user_id then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      v_title := case when p_args ? 'title' then btrim(coalesce(p_args->>'title', '')) else v_ptask.title end;
      if length(v_title) not between 1 and 240 then
        raise exception 'Task title must be 1 to 240 characters' using errcode = '22023';
      end if;

      v_due_date := case
        when not (p_args ? 'due_date') then v_ptask.due_date
        when jsonb_typeof(p_args->'due_date') = 'null' or nullif(p_args->>'due_date', '') is null then null
        else (p_args->>'due_date')::date
      end;

      if p_args ? 'status' and nullif(p_args->>'status', '') is not null then
        v_status := p_args->>'status';
        if v_status not in ('todo', 'in_progress', 'done') then
          raise exception 'Project task status must be todo, in_progress, or done' using errcode = '22023';
        end if;
        v_done := (v_status = 'done');
      elsif p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then
        v_done := (p_args->>'done')::boolean;
        v_status := case
          when v_done then 'done'
          when v_ptask.status = 'done' then 'todo'
          else v_ptask.status::text
        end;
      else
        v_status := v_ptask.status::text;
        v_done := v_ptask.done;
      end if;

      update public.project_tasks
      set title = v_title,
          status = v_status::public.task_status,
          done = v_done,
          due_date = v_due_date
      where org_id = v_org_id and id = v_task_id
      returning * into v_ptask;

      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
      values (
        v_org_id,
        v_user_id,
        'mcp_work_task',
        v_ptask.id,
        'project_task_updated',
        'Updated own project task via MCP',
        jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'status', v_ptask.status, 'done', v_ptask.done)
      );

      return jsonb_build_object(
        'kind', 'project_task',
        'task', jsonb_build_object(
          'id', v_ptask.id,
          'title', v_ptask.title,
          'status', v_ptask.status,
          'done', v_ptask.done,
          'due_date', v_ptask.due_date,
          'updated_at', v_ptask.updated_at
        )
      );

    else
      select * into v_activity
      from public.activities
      where org_id = v_org_id and id = v_task_id
      for update;

      if not found or v_activity.owner is distinct from v_user_id or not private.mcp_activity_allowed(v_activity.record_type, v_perms) then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      v_done := case
        when p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then (p_args->>'done')::boolean
        else v_activity.done
      end;
      v_due_date := case
        when not (p_args ? 'due_date') then v_activity.due_date
        when jsonb_typeof(p_args->'due_date') = 'null' or nullif(p_args->>'due_date', '') is null then null
        else (p_args->>'due_date')::date
      end;
      v_body := case
        when p_args ? 'body' then left(btrim(coalesce(p_args->>'body', '')), 4000)
        when p_args ? 'description' then left(btrim(coalesce(p_args->>'description', '')), 4000)
        else v_activity.body
      end;

      update public.activities
      set done = v_done,
          due_date = v_due_date,
          body = v_body
      where org_id = v_org_id and id = v_task_id
      returning * into v_activity;

      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
      values (
        v_org_id,
        v_user_id,
        'mcp_work_task',
        v_activity.id,
        'activity_updated',
        'Updated own follow-up activity via MCP',
        jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'done', v_activity.done)
      );

      return jsonb_build_object(
        'kind', 'activity',
        'task', jsonb_build_object(
          'id', v_activity.id,
          'activity_type', v_activity.type,
          'body', coalesce(v_activity.body, ''),
          'done', v_activity.done,
          'due_date', v_activity.due_date,
          'updated_at', v_activity.updated_at
        )
      );
    end if;

  elsif p_action = 'add_my_task_comment' then
    if not ('tasks:write' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:write scope' using errcode = '42501';
    end if;

    if not ('ticket' = any(v_writable_kinds)) then
      raise exception 'Ticket write permission required' using errcode = '42501';
    end if;

    v_task_id := (p_args->>'ticket_id')::uuid;
    v_body := btrim(coalesce(p_args->>'body', ''));
    if v_task_id is null or length(v_body) not between 1 and 10000 then
      raise exception 'Ticket id and comment body (1..10000 chars) are required' using errcode = '22023';
    end if;

    select * into v_ticket
    from public.tickets
    where org_id = v_org_id and id = v_task_id;

    if not found or v_ticket.assignee is distinct from v_user_id then
      raise exception 'Ticket not found or not assigned to this member' using errcode = '42501';
    end if;

    insert into public.ticket_comments (org_id, ticket_id, author_id, body)
    values (v_org_id, v_ticket.id, v_user_id, v_body)
    returning id into v_comment_id;

    insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      v_org_id,
      v_user_id,
      'mcp_work_task',
      v_ticket.id,
      'ticket_comment_added',
      'Added comment on TKT-' || v_ticket.ticket_number::text || ' via MCP',
      jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'comment_id', v_comment_id)
    );

    return jsonb_build_object(
      'comment_id', v_comment_id,
      'ticket_id', v_ticket.id,
      'code', 'TKT-' || v_ticket.ticket_number::text
    );

  else
    raise exception 'Unknown MCP task command' using errcode = '22023';
  end if;
end;
$$;
revoke all on function public.mcp_work_task_command(text, text, jsonb) from public, anon, authenticated;
grant execute on function public.mcp_work_task_command(text, text, jsonb) to service_role;

-- Register all columns in the privacy classification catalog.
insert into public.privacy_classification (table_name, column_name, classification, protection, review_required) values
  ('mcp_work_clients', 'id', 'internal', 'unverified', true),
  ('mcp_work_clients', 'org_id', 'internal', 'unverified', true),
  ('mcp_work_clients', 'client_id', 'internal', 'unverified', true),
  ('mcp_work_clients', 'client_name', 'internal', 'unverified', true),
  ('mcp_work_clients', 'redirect_uris', 'internal', 'unverified', true),
  ('mcp_work_clients', 'grant_types', 'internal', 'unverified', true),
  ('mcp_work_clients', 'registration_source', 'internal', 'unverified', true),
  ('mcp_work_clients', 'registered_by', 'personal', 'unverified', true),
  ('mcp_work_clients', 'revoked_at', 'internal', 'unverified', true),
  ('mcp_work_clients', 'revoked_by', 'personal', 'unverified', true),
  ('mcp_work_clients', 'created_at', 'internal', 'unverified', true),
  ('mcp_work_clients', 'updated_at', 'internal', 'unverified', true),
  ('mcp_work_codes', 'id', 'internal', 'unverified', true),
  ('mcp_work_codes', 'org_id', 'internal', 'unverified', true),
  ('mcp_work_codes', 'client_record_id', 'internal', 'unverified', true),
  ('mcp_work_codes', 'user_id', 'personal', 'unverified', true),
  ('mcp_work_codes', 'code_hash', 'sensitive', 'unverified', true),
  ('mcp_work_codes', 'redirect_uri', 'internal', 'unverified', true),
  ('mcp_work_codes', 'scopes', 'internal', 'unverified', true),
  ('mcp_work_codes', 'code_challenge', 'sensitive', 'unverified', true),
  ('mcp_work_codes', 'code_challenge_method', 'internal', 'unverified', true),
  ('mcp_work_codes', 'expires_at', 'internal', 'unverified', true),
  ('mcp_work_codes', 'consumed_at', 'internal', 'unverified', true),
  ('mcp_work_codes', 'created_at', 'internal', 'unverified', true),
  ('mcp_work_grants', 'id', 'internal', 'unverified', true),
  ('mcp_work_grants', 'org_id', 'internal', 'unverified', true),
  ('mcp_work_grants', 'client_record_id', 'internal', 'unverified', true),
  ('mcp_work_grants', 'user_id', 'personal', 'unverified', true),
  ('mcp_work_grants', 'scopes', 'internal', 'unverified', true),
  ('mcp_work_grants', 'access_token_hash', 'sensitive', 'unverified', true),
  ('mcp_work_grants', 'access_expires_at', 'internal', 'unverified', true),
  ('mcp_work_grants', 'refresh_token_hash', 'sensitive', 'unverified', true),
  ('mcp_work_grants', 'refresh_expires_at', 'internal', 'unverified', true),
  ('mcp_work_grants', 'last_used_at', 'internal', 'unverified', true),
  ('mcp_work_grants', 'revoked_at', 'internal', 'unverified', true),
  ('mcp_work_grants', 'revoked_by', 'personal', 'unverified', true),
  ('mcp_work_grants', 'revoke_reason', 'internal', 'unverified', true),
  ('mcp_work_grants', 'created_at', 'internal', 'unverified', true),
  ('mcp_work_grants', 'updated_at', 'internal', 'unverified', true)
on conflict (table_name, column_name) do nothing;
