-- Generic idempotency keys for write APIs and server actions (#214).
-- Postgres only, by owner decision on #213: no Redis and no new bundled service.
-- A key is scoped to (workspace, actor, route, key). The first request records `in_progress`,
-- the handler runs, and a successful response is stored as `done` for 24 hours. The same key and
-- fingerprint replays that response; a different fingerprint or an unfinished request is refused.
-- Money commands keep their permanent payment_command_results rows; this table does not replace them.
-- The table lives in `private`: no REST path, no session grant. Only the commands below touch it.

create table private.idempotency_keys (
  org_id uuid not null references public.organizations(id) on delete cascade,
  actor_id uuid not null references auth.users(id) on delete cascade,
  route text not null check (route ~ '^[a-z0-9][a-z0-9/_.:-]{0,119}$'),
  key uuid not null,
  fingerprint text not null check (fingerprint ~ '^[0-9a-f]{64}$'),
  state text not null default 'in_progress' check (state in ('in_progress', 'done')),
  response_status integer check (response_status between 200 and 299),
  response_body jsonb,
  created_at timestamptz not null default now(),
  expires_at timestamptz not null default now() + interval '24 hours',
  primary key (org_id, actor_id, route, key),
  check ((state = 'done') = (response_status is not null and response_body is not null))
);
create index idempotency_keys_actor_fk on private.idempotency_keys(actor_id);
create index idempotency_keys_expiry on private.idempotency_keys(expires_at);
alter table private.idempotency_keys enable row level security;
alter table private.idempotency_keys force row level security;
revoke all on private.idempotency_keys from public, anon, authenticated, service_role;

-- Returns {"state":"started"}, {"state":"replay","status":...,"body":...}, {"state":"in_progress"}
-- or {"state":"mismatch"}. An expired key is removed first, so it starts a new write.
create function public.idempotency_begin(p_org_id uuid, p_route text, p_key uuid, p_fingerprint text)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  actor uuid := auth.uid();
  existing private.idempotency_keys;
  inserted integer;
begin
  if actor is null or not private.is_org_member(p_org_id) then
    raise exception 'Idempotency scope denied' using errcode = '42501';
  end if;
  if p_key is null or p_route is null or p_route !~ '^[a-z0-9][a-z0-9/_.:-]{0,119}$'
     or p_fingerprint is null or p_fingerprint !~ '^[0-9a-f]{64}$' then
    raise exception 'Invalid idempotency request' using errcode = '22023';
  end if;
  delete from private.idempotency_keys k
  where k.org_id = p_org_id and k.actor_id = actor and k.route = p_route and k.key = p_key and k.expires_at <= now();
  insert into private.idempotency_keys(org_id, actor_id, route, key, fingerprint)
  values (p_org_id, actor, p_route, p_key, p_fingerprint)
  on conflict do nothing;
  get diagnostics inserted = row_count;
  if inserted = 1 then
    return jsonb_build_object('state', 'started');
  end if;
  select * into existing from private.idempotency_keys k
  where k.org_id = p_org_id and k.actor_id = actor and k.route = p_route and k.key = p_key;
  -- A concurrent release removed the row after our insert waited on it: the first request is
  -- not finished from this caller's view, so it must retry.
  if not found then
    return jsonb_build_object('state', 'in_progress');
  end if;
  if existing.fingerprint <> p_fingerprint then
    return jsonb_build_object('state', 'mismatch');
  end if;
  if existing.state = 'in_progress' then
    return jsonb_build_object('state', 'in_progress');
  end if;
  return jsonb_build_object('state', 'replay', 'status', existing.response_status, 'body', existing.response_body);
end;
$$;

-- Stores a 2xx response. The actor alone scopes the row, so a member whose session lapsed
-- mid-request can still finish (or release) their own key.
create function public.idempotency_finish(p_org_id uuid, p_route text, p_key uuid, p_fingerprint text, p_status integer, p_body jsonb)
returns boolean language plpgsql security definer set search_path = '' as $$
declare changed integer;
begin
  if auth.uid() is null then
    raise exception 'Idempotency scope denied' using errcode = '42501';
  end if;
  if p_status is null or p_status not between 200 and 299 or p_body is null or octet_length(p_body::text) > 4194304 then
    raise exception 'Invalid idempotent response' using errcode = '22023';
  end if;
  update private.idempotency_keys k
  set state = 'done', response_status = p_status, response_body = p_body
  where k.org_id = p_org_id and k.actor_id = auth.uid() and k.route = p_route and k.key = p_key
    and k.fingerprint = p_fingerprint and k.state = 'in_progress';
  get diagnostics changed = row_count;
  return changed = 1;
end;
$$;

-- A request that failed without writing releases its key so the client may retry it.
create function public.idempotency_release(p_org_id uuid, p_route text, p_key uuid, p_fingerprint text)
returns boolean language plpgsql security definer set search_path = '' as $$
declare changed integer;
begin
  if auth.uid() is null then
    raise exception 'Idempotency scope denied' using errcode = '42501';
  end if;
  delete from private.idempotency_keys k
  where k.org_id = p_org_id and k.actor_id = auth.uid() and k.route = p_route and k.key = p_key
    and k.fingerprint = p_fingerprint and k.state = 'in_progress';
  get diagnostics changed = row_count;
  return changed = 1;
end;
$$;

-- Bulk cleanup for the existing secret-gated /api/cron/outbox maintenance pass. No new scheduler.
create function public.purge_idempotency_keys(p_limit integer default 10000)
returns integer language plpgsql security definer set search_path = '' as $$
declare removed integer;
begin
  if current_setting('role', true) is distinct from 'service_role' then
    raise exception 'Scheduled maintenance access denied' using errcode = '42501';
  end if;
  if p_limit is null or p_limit not between 1 and 10000 then
    raise exception 'Invalid cleanup batch size' using errcode = '22023';
  end if;
  delete from private.idempotency_keys k
  where (k.org_id, k.actor_id, k.route, k.key) in (
    select e.org_id, e.actor_id, e.route, e.key from private.idempotency_keys e
    where e.expires_at <= now() order by e.expires_at limit p_limit
  );
  get diagnostics removed = row_count;
  return removed;
end;
$$;

revoke all on function public.idempotency_begin(uuid, text, uuid, text),
  public.idempotency_finish(uuid, text, uuid, text, integer, jsonb),
  public.idempotency_release(uuid, text, uuid, text) from public, anon, service_role;
grant execute on function public.idempotency_begin(uuid, text, uuid, text),
  public.idempotency_finish(uuid, text, uuid, text, integer, jsonb),
  public.idempotency_release(uuid, text, uuid, text) to authenticated;
revoke all on function public.purge_idempotency_keys(integer) from public, anon, authenticated;
grant execute on function public.purge_idempotency_keys(integer) to service_role;
