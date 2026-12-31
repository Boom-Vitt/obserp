-- Third-party API client registry (#358).
-- Owners and admins register clients. Client secrets and tokens are stored only
-- as SHA-256 hex digests. Allow-lists are applied when a grant or token is
-- issued and again when that token is presented. Wildcard scopes, and system
-- scopes on a clinic or hospital workspace, stay off until the owner confirms
-- them on that command. Revoking a client or a grant stamps its live tokens.

create function private.api_client_catalog()
returns text[]
language sql
immutable
set search_path = ''
as $$
  select array[
    'patient/Appointment.read',
    'patient/Patient.read',
    'user/Appointment.read',
    'user/Patient.read',
    'system/Patient.read',
    'system/Bulk.export',
    'patient/*.read',
    'user/*.*',
    'system/*.read',
    '*.*'
  ]::text[];
$$;
revoke all on function private.api_client_catalog() from public, anon, authenticated, service_role;

create function private.api_client_is_owner(p_org_id uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select exists (
    select 1 from public.memberships
    where org_id = p_org_id
      and user_id = (select auth.uid())
      and role = 'owner'
  ) and (select private.session_assurance_allowed());
$$;
revoke all on function private.api_client_is_owner(uuid) from public, anon, authenticated, service_role;

create function private.api_client_policy(p_org_id uuid)
returns jsonb
language sql
stable
security definer
set search_path = ''
as $$
  select case
    when coalesce((select business_type from public.org_settings where org_id = p_org_id), 'general') in ('clinic', 'hospital')
    then jsonb_build_object(
      'preset', 'health',
      'access_seconds', 300,
      'refresh_seconds', 28800,
      'review_days', 90,
      'deny_global_wildcard', true
    )
    else jsonb_build_object(
      'preset', 'standard',
      'access_seconds', 900,
      'refresh_seconds', 604800,
      'review_days', 365,
      'deny_global_wildcard', false
    )
  end;
$$;
revoke all on function private.api_client_policy(uuid) from public, anon, authenticated, service_role;

-- 'wildcard' wins over 'health_system'. 'none' needs no owner confirmation.
create function private.api_client_confirmation_kind(p_org_id uuid, p_scopes text[])
returns text
language sql
stable
security definer
set search_path = ''
as $$
  select case
    when exists (
      select 1 from unnest(coalesce(p_scopes, '{}'::text[])) as scope(value)
      where position('*' in value) > 0
    ) then 'wildcard'
    when (private.api_client_policy(p_org_id)->>'preset') = 'health'
      and exists (
        select 1 from unnest(coalesce(p_scopes, '{}'::text[])) as scope(value)
        where value like 'system/%'
      ) then 'health_system'
    else 'none'
  end;
$$;
revoke all on function private.api_client_confirmation_kind(uuid, text[]) from public, anon, authenticated, service_role;

create function private.api_client_filter_scopes(p_allowed text[], p_requested text[], p_mode text)
returns text[]
language sql
immutable
set search_path = ''
as $$
  select coalesce((
    select array_agg(picked.scope order by picked.ord)
    from (
      select requested.scope, min(requested.ord) as ord
      from unnest(coalesce(p_requested, '{}'::text[])) with ordinality as requested(scope, ord)
      where requested.scope = any(coalesce(p_allowed, '{}'::text[]))
        and requested.scope = any(private.api_client_catalog())
        and (
          (p_mode = 'system' and requested.scope like 'system/%')
          or (p_mode = 'user' and requested.scope not like 'system/%')
        )
      group by requested.scope
    ) as picked
  ), '{}'::text[]);
$$;
revoke all on function private.api_client_filter_scopes(text[], text[], text) from public, anon, authenticated, service_role;

create function private.api_client_clean_redirects(p_client_type text, p_uris text[])
returns text[]
language plpgsql
immutable
set search_path = ''
as $$
declare
  v_clean text[] := '{}'::text[];
  v_uri text;
  v_input text[] := coalesce(p_uris, '{}'::text[]);
begin
  if p_client_type not in ('patient_app', 'clinician_app', 'backend') then
    raise exception 'Invalid client type' using errcode = '22023';
  end if;
  if cardinality(v_input) > 10 then
    raise exception 'Provide 1 to 10 redirect URIs' using errcode = '22023';
  end if;
  foreach v_uri in array v_input loop
    v_uri := btrim(coalesce(v_uri, ''));
    if not private.valid_mcp_redirect_uri(v_uri) then
      raise exception 'Redirect URI must use https or loopback http without fragments' using errcode = '22023';
    end if;
    if array_position(v_clean, v_uri) is null then
      v_clean := array_append(v_clean, v_uri);
    end if;
  end loop;
  if p_client_type in ('patient_app', 'clinician_app') and cardinality(v_clean) < 1 then
    raise exception 'Patient and clinician apps require a redirect URI' using errcode = '22023';
  end if;
  return v_clean;
end;
$$;
revoke all on function private.api_client_clean_redirects(text, text[]) from public, anon, authenticated, service_role;

create function private.api_client_validate_allow_list(
  p_org_id uuid,
  p_scopes text[],
  p_client_type text,
  p_confirm boolean,
  out scopes text[],
  out confirmed boolean
)
language plpgsql
stable
security definer
set search_path = ''
as $$
declare
  v_scope text;
  v_kind text;
begin
  if p_scopes is null or cardinality(p_scopes) < 1 or cardinality(p_scopes) > 12 then
    raise exception 'Choose between 1 and 12 scopes' using errcode = '22023';
  end if;
  scopes := '{}'::text[];
  foreach v_scope in array p_scopes loop
    if v_scope is null or not (v_scope = any(private.api_client_catalog())) then
      raise exception 'Unknown API client scope' using errcode = '22023';
    end if;
    if v_scope like 'system/%' and p_client_type <> 'backend' then
      raise exception 'Bulk and system scopes require a backend client' using errcode = '22023';
    end if;
    if array_position(scopes, v_scope) is null then
      scopes := array_append(scopes, v_scope);
    end if;
  end loop;
  if (private.api_client_policy(p_org_id)->>'deny_global_wildcard')::boolean and '*.*' = any(scopes) then
    raise exception 'This workspace preset does not allow the global wildcard scope' using errcode = '22023';
  end if;
  v_kind := private.api_client_confirmation_kind(p_org_id, scopes);
  if v_kind = 'none' then
    confirmed := false;
    return;
  end if;
  if not coalesce(p_confirm, false) then
    if v_kind = 'health_system' then
      raise exception 'Health workspace presets require owner confirmation for system scopes' using errcode = '22023';
    end if;
    raise exception 'Wildcard scopes require explicit owner confirmation' using errcode = '22023';
  end if;
  if not private.api_client_is_owner(p_org_id) then
    if v_kind = 'health_system' then
      raise exception 'Only an owner can confirm health-workspace system scopes' using errcode = '42501';
    end if;
    raise exception 'Only an owner can confirm wildcard scopes' using errcode = '42501';
  end if;
  confirmed := true;
end;
$$;
revoke all on function private.api_client_validate_allow_list(uuid, text[], text, boolean) from public, anon, authenticated, service_role;

create table public.api_clients (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_key text not null unique check (client_key ~ '^apc_[a-f0-9]{32}$'),
  name text not null check (length(btrim(name)) between 1 and 120),
  client_type text not null check (client_type in ('patient_app', 'clinician_app', 'backend')),
  operator_name text not null check (length(btrim(operator_name)) between 1 and 160),
  redirect_uris text[] not null default '{}'::text[] check (
    cardinality(redirect_uris) between 0 and 10
    and array_position(redirect_uris, null) is null
  ),
  contact text not null check (length(btrim(contact)) between 1 and 160),
  data_location text not null check (length(btrim(data_location)) between 1 and 120),
  dpa_reference text check (dpa_reference is null or length(btrim(dpa_reference)) between 1 and 200),
  status text not null default 'pending' check (status in ('pending', 'approved', 'suspended', 'revoked')),
  public_client boolean not null,
  secret_hash text,
  allowed_scopes text[] not null check (
    cardinality(allowed_scopes) between 1 and 12
    and array_position(allowed_scopes, null) is null
    and allowed_scopes <@ private.api_client_catalog()
  ),
  owner_confirmed boolean not null default false,
  owner_confirmed_by uuid references auth.users(id) on delete set null,
  owner_confirmed_at timestamptz,
  reviewer_id uuid references auth.users(id) on delete set null,
  reviewed_at timestamptz,
  next_review_at timestamptz,
  created_by uuid references auth.users(id) on delete set null,
  revoked_at timestamptz,
  revoked_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  check (
    (public_client and secret_hash is null and client_type <> 'backend')
    or (not public_client and secret_hash ~ '^[0-9a-f]{64}$')
  ),
  check (
    (owner_confirmed and owner_confirmed_by is not null and owner_confirmed_at is not null)
    or (not owner_confirmed and owner_confirmed_by is null and owner_confirmed_at is null)
  ),
  check (
    (status = 'revoked' and revoked_at is not null)
    or (status <> 'revoked' and revoked_at is null)
  ),
  check (
    status not in ('approved', 'suspended')
    or (reviewer_id is not null and reviewed_at is not null and next_review_at is not null)
  )
);

comment on column public.api_clients.secret_hash is
  'SHA-256 hex digest of the client secret. The secret itself is never stored.';
comment on column public.api_clients.operator_name is
  'Name of the third-party operator. This is not the workspace organization.';

create table public.api_client_grants (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_record_id uuid not null,
  user_id uuid not null,
  grant_kind text not null check (grant_kind in ('user', 'service')),
  scopes text[] not null check (
    cardinality(scopes) between 1 and 12
    and array_position(scopes, null) is null
    and scopes <@ private.api_client_catalog()
  ),
  revoked_at timestamptz,
  revoked_by uuid references auth.users(id) on delete set null,
  revoke_reason text check (revoke_reason is null or length(revoke_reason) <= 240),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, client_record_id) references public.api_clients(org_id, id) on delete cascade,
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create unique index api_client_grants_one_active
  on public.api_client_grants (org_id, client_record_id, user_id, grant_kind)
  where revoked_at is null;

create table public.api_client_tokens (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  grant_id uuid not null,
  client_record_id uuid not null,
  user_id uuid not null,
  scopes text[] not null check (
    cardinality(scopes) between 1 and 12
    and array_position(scopes, null) is null
    and scopes <@ private.api_client_catalog()
  ),
  access_token_hash text not null unique check (access_token_hash ~ '^[0-9a-f]{64}$'),
  access_expires_at timestamptz not null,
  refresh_token_hash text unique,
  refresh_expires_at timestamptz,
  revoked_at timestamptz,
  revoked_by uuid references auth.users(id) on delete set null,
  revoke_reason text check (revoke_reason is null or length(revoke_reason) <= 240),
  last_used_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  check (
    (refresh_token_hash is null and refresh_expires_at is null)
    or (refresh_token_hash ~ '^[0-9a-f]{64}$' and refresh_expires_at is not null)
  ),
  foreign key (org_id, grant_id) references public.api_client_grants(org_id, id) on delete cascade,
  foreign key (org_id, client_record_id) references public.api_clients(org_id, id) on delete cascade,
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

comment on column public.api_client_tokens.access_token_hash is
  'SHA-256 hex digest of the access token. The token itself is never stored.';
comment on column public.api_client_tokens.refresh_token_hash is
  'SHA-256 hex digest of the refresh token. The token itself is never stored.';

create table public.api_client_codes (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_record_id uuid not null,
  grant_id uuid not null,
  user_id uuid not null,
  code_hash text not null unique check (code_hash ~ '^[0-9a-f]{64}$'),
  redirect_uri text not null check (private.valid_mcp_redirect_uri(redirect_uri)),
  scopes text[] not null check (
    cardinality(scopes) between 1 and 12
    and array_position(scopes, null) is null
    and scopes <@ private.api_client_catalog()
  ),
  code_challenge text not null check (code_challenge ~ '^[A-Za-z0-9_-]{43,128}$'),
  code_challenge_method text not null default 'S256' check (code_challenge_method = 'S256'),
  expires_at timestamptz not null,
  consumed_at timestamptz,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, client_record_id) references public.api_clients(org_id, id) on delete cascade,
  foreign key (org_id, grant_id) references public.api_client_grants(org_id, id) on delete cascade,
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create index api_clients_org_created_idx on public.api_clients (org_id, created_at desc, id);
create index api_clients_created_by_fk_idx on public.api_clients (created_by);
create index api_clients_reviewer_id_fk_idx on public.api_clients (reviewer_id);
create index api_clients_revoked_by_fk_idx on public.api_clients (revoked_by);
create index api_clients_owner_confirmed_by_fk_idx on public.api_clients (owner_confirmed_by);
create index api_client_grants_org_client_idx on public.api_client_grants (org_id, client_record_id, created_at desc);
create index api_client_grants_org_user_idx on public.api_client_grants (org_id, user_id, created_at desc);
create index api_client_grants_revoked_by_fk_idx on public.api_client_grants (revoked_by);
create index api_client_tokens_org_grant_idx on public.api_client_tokens (org_id, grant_id, created_at desc);
create index api_client_tokens_org_client_idx on public.api_client_tokens (org_id, client_record_id);
create index api_client_tokens_org_user_idx on public.api_client_tokens (org_id, user_id);
create index api_client_tokens_revoked_by_fk_idx on public.api_client_tokens (revoked_by);
create index api_client_tokens_access_expires_idx on public.api_client_tokens (access_expires_at);
create index api_client_codes_org_client_idx on public.api_client_codes (org_id, client_record_id);
create index api_client_codes_org_user_idx on public.api_client_codes (org_id, user_id);
create index api_client_codes_org_grant_idx on public.api_client_codes (org_id, grant_id);
create index api_client_codes_expires_idx on public.api_client_codes (expires_at);

create trigger set_updated_at before update on public.api_clients
  for each row execute function public.set_updated_at();
create trigger set_updated_at before update on public.api_client_grants
  for each row execute function public.set_updated_at();
create trigger set_updated_at before update on public.api_client_tokens
  for each row execute function public.set_updated_at();

create function private.api_client_guard_scopes()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_kind text;
begin
  if tg_op = 'UPDATE'
     and new.allowed_scopes is not distinct from old.allowed_scopes
     and new.owner_confirmed is not distinct from old.owner_confirmed
     and new.owner_confirmed_by is not distinct from old.owner_confirmed_by
     and new.client_type is not distinct from old.client_type
     and new.org_id is not distinct from old.org_id then
    return new;
  end if;
  if new.allowed_scopes is null then
    raise exception 'Choose between 1 and 12 scopes' using errcode = '22023';
  end if;
  if new.client_type <> 'backend' and exists (
    select 1 from unnest(new.allowed_scopes) as scope(value) where value like 'system/%'
  ) then
    raise exception 'Bulk and system scopes require a backend client' using errcode = '22023';
  end if;
  if '*.*' = any(new.allowed_scopes)
     and (private.api_client_policy(new.org_id)->>'deny_global_wildcard')::boolean then
    raise exception 'This workspace preset does not allow the global wildcard scope' using errcode = '22023';
  end if;
  v_kind := private.api_client_confirmation_kind(new.org_id, new.allowed_scopes);
  if v_kind = 'none' then
    return new;
  end if;
  if not new.owner_confirmed or new.owner_confirmed_by is null then
    if v_kind = 'health_system' then
      raise exception 'Health workspace presets require owner confirmation for system scopes' using errcode = '22023';
    end if;
    raise exception 'Wildcard scopes require explicit owner confirmation' using errcode = '22023';
  end if;
  if not exists (
    select 1 from public.memberships
    where org_id = new.org_id and user_id = new.owner_confirmed_by and role = 'owner'
  ) then
    if v_kind = 'health_system' then
      raise exception 'Only an owner can confirm health-workspace system scopes' using errcode = '42501';
    end if;
    raise exception 'Only an owner can confirm wildcard scopes' using errcode = '42501';
  end if;
  return new;
end;
$$;
revoke all on function private.api_client_guard_scopes() from public, anon, authenticated, service_role;

create trigger api_clients_guard_scopes
  before insert or update on public.api_clients
  for each row execute function private.api_client_guard_scopes();

do $$
declare target text;
begin
  foreach target in array array['api_clients', 'api_client_grants', 'api_client_tokens', 'api_client_codes'] loop
    execute format('alter table public.%I enable row level security', target);
    execute format('alter table public.%I force row level security', target);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', target);
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()', target);
  end loop;
end $$;

grant select (
  id, org_id, client_key, name, client_type, operator_name, redirect_uris, contact,
  data_location, dpa_reference, status, public_client, allowed_scopes, owner_confirmed,
  owner_confirmed_by, owner_confirmed_at, reviewer_id, reviewed_at, next_review_at,
  created_by, revoked_at, revoked_by, created_at, updated_at
) on public.api_clients to authenticated;

create policy api_clients_read on public.api_clients
  for select to authenticated
  using (
    private.is_org_member(org_id)
    and (private.is_org_staff(org_id) or status = 'approved')
  );

grant select (
  id, org_id, client_record_id, user_id, grant_kind, scopes,
  revoked_at, revoked_by, revoke_reason, created_at, updated_at
) on public.api_client_grants to authenticated;

create policy api_client_grants_read on public.api_client_grants
  for select to authenticated
  using (
    private.is_org_member(org_id)
    and (user_id = (select auth.uid()) or private.is_org_staff(org_id))
  );

create policy api_client_tokens_server on public.api_client_tokens
  as restrictive for all to public
  using (false) with check (false);

create policy api_client_codes_server on public.api_client_codes
  as restrictive for all to public
  using (false) with check (false);

create policy api_client_audit_trusted on public.audit_log
  as restrictive for insert to authenticated
  with check (left(entity, 11) <> 'api_client_');

create function private.api_client_audit(
  p_org_id uuid,
  p_entity text,
  p_entity_id uuid,
  p_action text,
  p_summary text,
  p_meta jsonb
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if left(coalesce(p_entity, ''), 11) <> 'api_client_' then
    raise exception 'Invalid security event' using errcode = '22023';
  end if;
  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    (select auth.uid()),
    p_entity,
    p_entity_id,
    p_action,
    p_summary,
    coalesce(p_meta, '{}'::jsonb)
  );
end;
$$;
revoke all on function private.api_client_audit(uuid, text, uuid, text, text, jsonb) from public, anon, authenticated, service_role;

create function private.api_client_assert_staff(p_org_id uuid)
returns uuid
language plpgsql
stable
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
begin
  if p_org_id is null or v_actor is null or not private.is_org_staff(p_org_id) then
    raise exception 'Only an owner or admin can manage API clients' using errcode = '42501';
  end if;
  return v_actor;
end;
$$;
revoke all on function private.api_client_assert_staff(uuid) from public, anon, authenticated, service_role;

create function private.api_client_lock(p_org_id uuid, p_client_record_id uuid)
returns public.api_clients
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_client public.api_clients;
begin
  select * into v_client
  from public.api_clients
  where org_id = p_org_id and id = p_client_record_id
  for update;
  if not found then
    raise exception 'API client not found' using errcode = 'P0002';
  end if;
  return v_client;
end;
$$;
revoke all on function private.api_client_lock(uuid, uuid) from public, anon, authenticated, service_role;

create function private.api_client_revoke_tokens(
  p_org_id uuid,
  p_client_record_id uuid,
  p_grant_id uuid,
  p_reason text
)
returns integer
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_count integer;
begin
  update public.api_client_tokens
  set revoked_at = pg_catalog.now(),
      revoked_by = (select auth.uid()),
      revoke_reason = left(p_reason, 240)
  where org_id = p_org_id
    and client_record_id = p_client_record_id
    and (p_grant_id is null or grant_id = p_grant_id)
    and revoked_at is null;
  get diagnostics v_count = row_count;
  return v_count;
end;
$$;
revoke all on function private.api_client_revoke_tokens(uuid, uuid, uuid, text) from public, anon, authenticated, service_role;

create function private.api_client_upsert_grant(
  p_org_id uuid,
  p_client_record_id uuid,
  p_user_id uuid,
  p_kind text,
  p_scopes text[]
)
returns public.api_client_grants
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_grant public.api_client_grants;
begin
  if p_kind not in ('user', 'service') or cardinality(p_scopes) < 1 then
    raise exception 'No requested scope is allowed for this client' using errcode = '22023';
  end if;
  select * into v_grant
  from public.api_client_grants
  where org_id = p_org_id
    and client_record_id = p_client_record_id
    and user_id = p_user_id
    and grant_kind = p_kind
    and revoked_at is null
  for update;

  if found then
    if v_grant.scopes is distinct from p_scopes then
      update public.api_client_grants
      set scopes = p_scopes
      where id = v_grant.id
      returning * into v_grant;
      perform private.api_client_audit(
        p_org_id, 'api_client_grant', v_grant.id, 'scopes_changed',
        'Narrowed or replaced scopes on an API client grant',
        jsonb_build_object('scopes', p_scopes, 'grant_kind', p_kind)
      );
    end if;
    return v_grant;
  end if;

  insert into public.api_client_grants (org_id, client_record_id, user_id, grant_kind, scopes)
  values (p_org_id, p_client_record_id, p_user_id, p_kind, p_scopes)
  returning * into v_grant;
  perform private.api_client_audit(
    p_org_id, 'api_client_grant', v_grant.id, 'grant_issued',
    'Issued an API client grant',
    jsonb_build_object('scopes', p_scopes, 'grant_kind', p_kind, 'user_id', p_user_id)
  );
  return v_grant;
end;
$$;
revoke all on function private.api_client_upsert_grant(uuid, uuid, uuid, text, text[]) from public, anon, authenticated, service_role;

create function private.api_client_issue_token(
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

create function public.api_client_access_policy(p_org_id uuid)
returns jsonb
language plpgsql
stable
security definer
set search_path = ''
as $$
begin
  if p_org_id is null or not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode = '42501';
  end if;
  return private.api_client_policy(p_org_id);
end;
$$;
revoke all on function public.api_client_access_policy(uuid) from public, anon, service_role;
grant execute on function public.api_client_access_policy(uuid) to authenticated;

create function public.register_api_client(
  p_org_id uuid,
  p_client_key text,
  p_name text,
  p_client_type text,
  p_operator_name text,
  p_redirect_uris text[],
  p_contact text,
  p_data_location text,
  p_dpa_reference text,
  p_public_client boolean,
  p_secret_hash text,
  p_scopes text[],
  p_confirm_wildcards boolean
)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid;
  v_name text := btrim(coalesce(p_name, ''));
  v_operator text := btrim(coalesce(p_operator_name, ''));
  v_contact text := btrim(coalesce(p_contact, ''));
  v_location text := btrim(coalesce(p_data_location, ''));
  v_dpa text := nullif(btrim(coalesce(p_dpa_reference, '')), '');
  v_redirects text[];
  v_scopes text[];
  v_confirmed boolean;
  v_id uuid;
  v_now timestamptz;
begin
  v_actor := private.api_client_assert_staff(p_org_id);
  if p_client_key is null or p_client_key !~ '^apc_[a-f0-9]{32}$' then
    raise exception 'Invalid client identifier' using errcode = '22023';
  end if;
  if v_name = '' or length(v_name) > 120 or v_name ~ '[\x00-\x1f\x7f]' then
    raise exception 'Invalid client name' using errcode = '22023';
  end if;
  if p_client_type not in ('patient_app', 'clinician_app', 'backend') then
    raise exception 'Invalid client type' using errcode = '22023';
  end if;
  if v_operator = '' or length(v_operator) > 160 or v_operator ~ '[\x00-\x1f\x7f]' then
    raise exception 'Invalid operator name' using errcode = '22023';
  end if;
  if v_contact = '' or length(v_contact) > 160 or v_contact ~ '[\x00-\x1f\x7f]' then
    raise exception 'Invalid contact' using errcode = '22023';
  end if;
  if v_location = '' or length(v_location) > 120 or v_location ~ '[\x00-\x1f\x7f]' then
    raise exception 'Invalid data location' using errcode = '22023';
  end if;
  if v_dpa is not null and (length(v_dpa) > 200 or v_dpa ~ '[\x00-\x1f\x7f]') then
    raise exception 'Invalid DPA reference' using errcode = '22023';
  end if;
  if p_client_type = 'backend' and p_public_client then
    raise exception 'Backend clients must keep a secret' using errcode = '22023';
  end if;
  if p_public_client and p_secret_hash is not null then
    raise exception 'Public clients cannot keep a client secret' using errcode = '22023';
  end if;
  if not p_public_client and (p_secret_hash is null or p_secret_hash !~ '^[0-9a-f]{64}$') then
    raise exception 'Confidential clients require a secret digest' using errcode = '22023';
  end if;
  v_redirects := private.api_client_clean_redirects(p_client_type, p_redirect_uris);
  select decision.scopes, decision.confirmed
  into v_scopes, v_confirmed
  from private.api_client_validate_allow_list(p_org_id, p_scopes, p_client_type, p_confirm_wildcards) as decision;
  v_now := pg_catalog.now();
  insert into public.api_clients (
    org_id, client_key, name, client_type, operator_name, redirect_uris, contact,
    data_location, dpa_reference, public_client, secret_hash, allowed_scopes,
    owner_confirmed, owner_confirmed_by, owner_confirmed_at, created_by
  ) values (
    p_org_id, p_client_key, v_name, p_client_type, v_operator, v_redirects, v_contact,
    v_location, v_dpa, p_public_client, p_secret_hash, v_scopes,
    v_confirmed, case when v_confirmed then v_actor else null end,
    case when v_confirmed then v_now else null end, v_actor
  ) returning id into v_id;
  perform private.api_client_audit(
    p_org_id, 'api_client_registry', v_id, 'registered',
    'Registered API client ' || v_name,
    jsonb_build_object(
      'client_key', p_client_key,
      'client_type', p_client_type,
      'public_client', p_public_client,
      'scopes', v_scopes,
      'owner_confirmed', v_confirmed,
      'data_location', v_location
    )
  );
  return v_id;
exception
  when unique_violation then
    raise exception 'API client identifier already exists' using errcode = '22023';
end;
$$;
revoke all on function public.register_api_client(uuid, text, text, text, text, text[], text, text, text, boolean, text, text[], boolean) from public, anon, service_role;
grant execute on function public.register_api_client(uuid, text, text, text, text, text[], text, text, text, boolean, text, text[], boolean) to authenticated;

create function public.approve_api_client(p_org_id uuid, p_client_record_id uuid, p_confirm_wildcards boolean)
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
begin
  v_actor := private.api_client_assert_staff(p_org_id);
  v_client := private.api_client_lock(p_org_id, p_client_record_id);
  if v_client.status = 'revoked' then
    raise exception 'Revoked API clients cannot be changed' using errcode = '22023';
  end if;
  if v_client.status not in ('pending', 'suspended') then
    raise exception 'API client is not awaiting approval' using errcode = '22023';
  end if;
  perform private.api_client_validate_allow_list(
    p_org_id, v_client.allowed_scopes, v_client.client_type, p_confirm_wildcards
  );
  v_days := (private.api_client_policy(p_org_id)->>'review_days')::integer;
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
      'owner_confirmed', coalesce(p_confirm_wildcards, false) and private.api_client_is_owner(p_org_id)
    )
  );
end;
$$;
revoke all on function public.approve_api_client(uuid, uuid, boolean) from public, anon, service_role;
grant execute on function public.approve_api_client(uuid, uuid, boolean) to authenticated;

create function public.suspend_api_client(p_org_id uuid, p_client_record_id uuid)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_client public.api_clients;
  v_tokens integer;
begin
  perform private.api_client_assert_staff(p_org_id);
  v_client := private.api_client_lock(p_org_id, p_client_record_id);
  if v_client.status <> 'approved' then
    raise exception 'Only an approved API client can be suspended' using errcode = '22023';
  end if;
  v_tokens := private.api_client_revoke_tokens(p_org_id, v_client.id, null, 'client_suspended');
  update public.api_clients set status = 'suspended' where id = v_client.id;
  perform private.api_client_audit(
    p_org_id, 'api_client_registry', v_client.id, 'suspended',
    'Suspended API client ' || v_client.name,
    jsonb_build_object('client_key', v_client.client_key, 'tokens_revoked', v_tokens)
  );
end;
$$;
revoke all on function public.suspend_api_client(uuid, uuid) from public, anon, service_role;
grant execute on function public.suspend_api_client(uuid, uuid) to authenticated;

create function public.revoke_api_client(p_org_id uuid, p_client_record_id uuid)
returns integer
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid;
  v_client public.api_clients;
  v_grants integer;
  v_tokens integer;
begin
  v_actor := private.api_client_assert_staff(p_org_id);
  v_client := private.api_client_lock(p_org_id, p_client_record_id);
  if v_client.status = 'revoked' then
    raise exception 'Revoked API clients cannot be changed' using errcode = '22023';
  end if;
  update public.api_client_grants
  set revoked_at = pg_catalog.now(), revoked_by = v_actor, revoke_reason = 'client_revoked'
  where org_id = p_org_id and client_record_id = v_client.id and revoked_at is null;
  get diagnostics v_grants = row_count;
  v_tokens := private.api_client_revoke_tokens(p_org_id, v_client.id, null, 'client_revoked');
  update public.api_clients
  set status = 'revoked', revoked_at = pg_catalog.now(), revoked_by = v_actor
  where id = v_client.id;
  perform private.api_client_audit(
    p_org_id, 'api_client_registry', v_client.id, 'revoked',
    'Revoked API client ' || v_client.name,
    jsonb_build_object(
      'client_key', v_client.client_key,
      'grants_revoked', v_grants,
      'tokens_revoked', v_tokens
    )
  );
  return v_grants;
end;
$$;
revoke all on function public.revoke_api_client(uuid, uuid) from public, anon, service_role;
grant execute on function public.revoke_api_client(uuid, uuid) to authenticated;

create function public.set_api_client_scopes(
  p_org_id uuid,
  p_client_record_id uuid,
  p_scopes text[],
  p_confirm_wildcards boolean
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid;
  v_client public.api_clients;
  v_scopes text[];
  v_confirmed boolean;
  v_now timestamptz := pg_catalog.now();
begin
  v_actor := private.api_client_assert_staff(p_org_id);
  v_client := private.api_client_lock(p_org_id, p_client_record_id);
  if v_client.status = 'revoked' then
    raise exception 'Revoked API clients cannot be changed' using errcode = '22023';
  end if;
  select decision.scopes, decision.confirmed
  into v_scopes, v_confirmed
  from private.api_client_validate_allow_list(
    p_org_id, p_scopes, v_client.client_type, p_confirm_wildcards
  ) as decision;
  if v_client.allowed_scopes is not distinct from v_scopes
     and v_client.owner_confirmed is not distinct from v_confirmed then
    return;
  end if;
  update public.api_clients
  set allowed_scopes = v_scopes,
      owner_confirmed = v_confirmed,
      owner_confirmed_by = case when v_confirmed then v_actor else null end,
      owner_confirmed_at = case when v_confirmed then v_now else null end
  where id = v_client.id;
  perform private.api_client_audit(
    p_org_id, 'api_client_registry', v_client.id, 'scopes_changed',
    'Changed API client scope allow-list for ' || v_client.name,
    jsonb_build_object(
      'client_key', v_client.client_key,
      'previous', v_client.allowed_scopes,
      'scopes', v_scopes,
      'owner_confirmed', v_confirmed
    )
  );
end;
$$;
revoke all on function public.set_api_client_scopes(uuid, uuid, text[], boolean) from public, anon, service_role;
grant execute on function public.set_api_client_scopes(uuid, uuid, text[], boolean) to authenticated;

create function private.api_client_prepare_user_grant(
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
  if v_client.status <> 'approved' then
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

create function public.issue_api_client_grant(p_org_id uuid, p_client_key text, p_scopes text[])
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_grant public.api_client_grants;
begin
  v_grant := private.api_client_prepare_user_grant(p_org_id, p_client_key, p_scopes);
  return jsonb_build_object(
    'grant_id', v_grant.id,
    'scopes', to_jsonb(v_grant.scopes),
    'requested', to_jsonb(coalesce(p_scopes, '{}'::text[]))
  );
end;
$$;
revoke all on function public.issue_api_client_grant(uuid, text, text[]) from public, anon, service_role;
grant execute on function public.issue_api_client_grant(uuid, text, text[]) to authenticated;

create function public.issue_api_client_code(
  p_org_id uuid,
  p_client_key text,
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
  v_grant public.api_client_grants;
  v_client public.api_clients;
  v_id uuid;
begin
  if p_code_hash is null or p_code_hash !~ '^[0-9a-f]{64}$' then
    raise exception 'Invalid code digest' using errcode = '22023';
  end if;
  if p_code_challenge is null or p_code_challenge !~ '^[A-Za-z0-9_-]{43,128}$' then
    raise exception 'PKCE S256 code_challenge is required' using errcode = '22023';
  end if;
  v_grant := private.api_client_prepare_user_grant(p_org_id, p_client_key, p_scopes);
  select * into v_client from public.api_clients where id = v_grant.client_record_id;
  if p_redirect_uri is null or not (p_redirect_uri = any(v_client.redirect_uris)) then
    raise exception 'Redirect URI does not match registered client' using errcode = '22023';
  end if;
  insert into public.api_client_codes (
    org_id, client_record_id, grant_id, user_id, code_hash, redirect_uri,
    scopes, code_challenge, code_challenge_method, expires_at
  ) values (
    p_org_id, v_client.id, v_grant.id, v_grant.user_id, p_code_hash, p_redirect_uri,
    v_grant.scopes, p_code_challenge, 'S256', pg_catalog.now() + interval '5 minutes'
  ) returning id into v_id;
  perform private.api_client_audit(
    p_org_id, 'api_client_grant', v_grant.id, 'code_issued',
    'Issued a PKCE authorization code',
    jsonb_build_object('client_key', v_client.client_key, 'scopes', v_grant.scopes)
  );
  return jsonb_build_object(
    'code_record_id', v_id,
    'grant_id', v_grant.id,
    'scopes', to_jsonb(v_grant.scopes),
    'redirect_uri', p_redirect_uri
  );
end;
$$;
revoke all on function public.issue_api_client_code(uuid, text, text, text[], text, text) from public, anon, service_role;
grant execute on function public.issue_api_client_code(uuid, text, text, text[], text, text) to authenticated;

create function public.revoke_api_client_grant(p_org_id uuid, p_grant_id uuid, p_reason text)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_grant public.api_client_grants;
  v_reason text := nullif(left(btrim(coalesce(p_reason, '')), 240), '');
begin
  if p_org_id is null or v_actor is null or not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode = '42501';
  end if;
  select * into v_grant
  from public.api_client_grants
  where org_id = p_org_id and id = p_grant_id
  for update;
  if not found then
    raise exception 'Grant not found' using errcode = 'P0002';
  end if;
  if v_grant.user_id <> v_actor and not private.is_org_staff(p_org_id) then
    raise exception 'Only the grant holder or an owner or admin can revoke this grant' using errcode = '42501';
  end if;
  if v_grant.revoked_at is not null then
    return true;
  end if;
  update public.api_client_grants
  set revoked_at = pg_catalog.now(), revoked_by = v_actor, revoke_reason = coalesce(v_reason, 'grant_revoked')
  where id = v_grant.id;
  perform private.api_client_revoke_tokens(p_org_id, v_grant.client_record_id, v_grant.id, 'grant_revoked');
  perform private.api_client_audit(
    p_org_id, 'api_client_grant', v_grant.id, 'grant_revoked',
    'Revoked an API client grant',
    jsonb_build_object('grant_kind', v_grant.grant_kind, 'scopes', v_grant.scopes)
  );
  return true;
end;
$$;
revoke all on function public.revoke_api_client_grant(uuid, uuid, text) from public, anon, service_role;
grant execute on function public.revoke_api_client_grant(uuid, uuid, text) to authenticated;

create function private.api_client_secret_ok(p_client public.api_clients, p_secret_hash text)
returns boolean
language sql
immutable
set search_path = ''
as $$
  select case
    when p_client.public_client then p_secret_hash is null
    else p_secret_hash ~ '^[0-9a-f]{64}$' and p_secret_hash = p_client.secret_hash
  end;
$$;
revoke all on function private.api_client_secret_ok(public.api_clients, text) from public, anon, authenticated, service_role;

create function public.exchange_api_client_code(
  p_client_key text,
  p_redirect_uri text,
  p_code_hash text,
  p_verifier_s256 text,
  p_secret_hash text,
  p_access_hash text,
  p_refresh_hash text
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_code public.api_client_codes;
  v_client public.api_clients;
  v_grant public.api_client_grants;
  v_scopes text[];
  v_issued jsonb;
begin
  if p_code_hash is null or p_code_hash !~ '^[0-9a-f]{64}$'
     or p_access_hash is null or p_refresh_hash is null then
    return jsonb_build_object('ok', false, 'error', 'invalid_request');
  end if;
  select * into v_code from public.api_client_codes where code_hash = p_code_hash for update;
  if not found or v_code.consumed_at is not null then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  if v_code.expires_at <= pg_catalog.now() then
    update public.api_client_codes set consumed_at = pg_catalog.now() where id = v_code.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  select * into v_client from public.api_clients where id = v_code.client_record_id for update;
  if not found or v_client.client_key is distinct from p_client_key then
    update public.api_client_codes set consumed_at = pg_catalog.now() where id = v_code.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  if p_redirect_uri is distinct from v_code.redirect_uri
     or p_verifier_s256 is null
     or p_verifier_s256 !~ '^[A-Za-z0-9_-]{43,128}$'
     or p_verifier_s256 is distinct from v_code.code_challenge then
    update public.api_client_codes set consumed_at = pg_catalog.now() where id = v_code.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  if not private.api_client_secret_ok(v_client, p_secret_hash) then
    update public.api_client_codes set consumed_at = pg_catalog.now() where id = v_code.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  select * into v_grant from public.api_client_grants where id = v_code.grant_id for update;
  if not found or v_client.status <> 'approved' or v_grant.revoked_at is not null or v_grant.grant_kind is distinct from 'user' then
    update public.api_client_codes set consumed_at = pg_catalog.now() where id = v_code.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  v_scopes := private.api_client_filter_scopes(v_client.allowed_scopes, v_code.scopes, 'user');
  if cardinality(v_scopes) < 1 then
    update public.api_client_codes set consumed_at = pg_catalog.now() where id = v_code.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_scope');
  end if;
  v_issued := private.api_client_issue_token(v_grant, v_scopes, p_access_hash, p_refresh_hash, 'authorization_code');
  if coalesce((v_issued->>'ok')::boolean, false) then
    update public.api_client_codes set consumed_at = pg_catalog.now() where id = v_code.id;
  end if;
  return v_issued;
end;
$$;
revoke all on function public.exchange_api_client_code(text, text, text, text, text, text, text) from public, anon, authenticated;
grant execute on function public.exchange_api_client_code(text, text, text, text, text, text, text) to service_role;

create function public.rotate_api_client_refresh(
  p_client_key text,
  p_refresh_hash text,
  p_secret_hash text,
  p_access_hash text,
  p_refresh_hash_new text
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_token public.api_client_tokens;
  v_client public.api_clients;
  v_grant public.api_client_grants;
  v_scopes text[];
  v_mode text;
  v_issued jsonb;
begin
  if p_refresh_hash is null or p_refresh_hash !~ '^[0-9a-f]{64}$' then
    return jsonb_build_object('ok', false, 'error', 'invalid_request');
  end if;
  select * into v_token from public.api_client_tokens where refresh_token_hash = p_refresh_hash for update;
  if not found or v_token.revoked_at is not null or v_token.refresh_expires_at is null or v_token.refresh_expires_at <= pg_catalog.now() then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  select * into v_client from public.api_clients where id = v_token.client_record_id for update;
  if not found or v_client.client_key is distinct from p_client_key then
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  select * into v_grant from public.api_client_grants where id = v_token.grant_id for update;
  if not found then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  if not private.api_client_secret_ok(v_client, p_secret_hash) then
    return jsonb_build_object('ok', false, 'error', 'invalid_client');
  end if;
  if p_access_hash is null or p_refresh_hash_new is null
     or p_access_hash = v_token.access_token_hash
     or p_refresh_hash_new = v_token.refresh_token_hash
     or p_access_hash = p_refresh_hash_new then
    return jsonb_build_object('ok', false, 'error', 'invalid_request');
  end if;
  if v_client.status <> 'approved' or v_grant.revoked_at is not null then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  v_mode := case when v_grant.grant_kind = 'service' then 'system' else 'user' end;
  if v_mode = 'system' and v_client.client_type <> 'backend' then
    return jsonb_build_object('ok', false, 'error', 'invalid_grant');
  end if;
  v_scopes := private.api_client_filter_scopes(v_client.allowed_scopes, v_token.scopes, v_mode);
  if cardinality(v_scopes) < 1 then
    update public.api_client_tokens
    set revoked_at = pg_catalog.now(), revoke_reason = 'rotated'
    where id = v_token.id;
    return jsonb_build_object('ok', false, 'error', 'invalid_scope');
  end if;
  v_issued := private.api_client_issue_token(v_grant, v_scopes, p_access_hash, p_refresh_hash_new, 'refresh_token');
  if coalesce((v_issued->>'ok')::boolean, false) then
    update public.api_client_tokens
    set revoked_at = pg_catalog.now(), revoke_reason = 'rotated'
    where id = v_token.id;
  end if;
  return v_issued;
end;
$$;
revoke all on function public.rotate_api_client_refresh(text, text, text, text, text) from public, anon, authenticated;
grant execute on function public.rotate_api_client_refresh(text, text, text, text, text) to service_role;

create function public.issue_api_client_service_token(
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
  if not exists (
    select 1 from public.memberships
    where org_id = v_client.org_id and user_id = v_client.reviewer_id
  ) then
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

create function public.resolve_api_client_access(p_access_hash text)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_token public.api_client_tokens;
  v_client public.api_clients;
  v_grant public.api_client_grants;
  v_scopes text[];
  v_mode text;
begin
  if p_access_hash is null or p_access_hash !~ '^[0-9a-f]{64}$' then
    return jsonb_build_object('ok', false);
  end if;
  select * into v_token from public.api_client_tokens where access_token_hash = p_access_hash for update;
  if not found or v_token.revoked_at is not null or v_token.access_expires_at <= pg_catalog.now() then
    return jsonb_build_object('ok', false);
  end if;
  select * into v_client from public.api_clients where id = v_token.client_record_id;
  if not found then
    return jsonb_build_object('ok', false);
  end if;
  select * into v_grant from public.api_client_grants where id = v_token.grant_id;
  if not found or v_client.status <> 'approved' or v_grant.revoked_at is not null then
    return jsonb_build_object('ok', false);
  end if;
  v_mode := case when v_grant.grant_kind = 'service' then 'system' else 'user' end;
  if v_mode = 'system' and v_client.client_type <> 'backend' then
    return jsonb_build_object('ok', false);
  end if;
  v_scopes := private.api_client_filter_scopes(v_client.allowed_scopes, v_token.scopes, v_mode);
  if cardinality(v_scopes) < 1 then
    return jsonb_build_object('ok', false);
  end if;
  update public.api_client_tokens set last_used_at = pg_catalog.now() where id = v_token.id;
  return jsonb_build_object(
    'ok', true,
    'org_id', v_token.org_id,
    'client_id', v_client.client_key,
    'client_type', v_client.client_type,
    'user_id', v_token.user_id,
    'grant_id', v_grant.id,
    'scopes', to_jsonb(v_scopes)
  );
end;
$$;
revoke all on function public.resolve_api_client_access(text) from public, anon, authenticated;
grant execute on function public.resolve_api_client_access(text) to service_role;

-- Every new column must be in the privacy catalog. Hashes are sensitive; people and contacts are personal.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.relname, a.attname,
  case
    when a.attname ~ '(secret_hash|token_hash|code_hash|code_challenge)$' then 'sensitive'
    when a.attname in ('user_id', 'created_by', 'reviewer_id', 'revoked_by', 'owner_confirmed_by', 'contact', 'operator_name') then 'personal'
    else 'internal'
  end,
  'unverified',
  true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public'
  and c.relkind = 'r'
  and c.relname in ('api_clients', 'api_client_grants', 'api_client_tokens', 'api_client_codes')
on conflict (table_name, column_name) do nothing;
