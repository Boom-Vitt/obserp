create table private.guardrail_limits (
  scope text not null,
  key_hash text not null check (key_hash ~ '^[a-f0-9]{64}$'),
  requests integer not null,
  resets_at timestamptz not null,
  primary key (scope, key_hash)
);
create index guardrail_limits_expiry on private.guardrail_limits (resets_at);
alter table private.guardrail_limits enable row level security;
create policy server_only on private.guardrail_limits as restrictive for all to public using (false) with check (false);
revoke all on private.guardrail_limits from public, anon, authenticated, service_role;

create function public.consume_guardrail_limit(p_scope text, p_key_hash text, p_org uuid default null, p_actor uuid default null)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare allowed integer; moment timestamptz := clock_timestamp(); bucket private.guardrail_limits; first_refusal boolean;
begin
  allowed := case p_scope when 'api' then 600 when 'agent' then 60 when 'pairing' then 30 when 'webhook' then 300 when 'oauth' then 60 when 'public_aggregate' then 6000 end;
  if allowed is null or p_key_hash is null or p_key_hash !~ '^[a-f0-9]{64}$' then
    raise exception 'Invalid request limit scope or key' using errcode = '22023';
  end if;
  if (p_org is null) <> (p_actor is null) or (p_org is not null and not exists (
    select 1 from public.memberships where org_id = p_org and user_id = p_actor
  )) then raise exception 'Invalid request limit actor' using errcode = '22023'; end if;
  delete from private.guardrail_limits where resets_at <= moment;
  insert into private.guardrail_limits(scope, key_hash, requests, resets_at)
    values (p_scope, p_key_hash, 1, moment + interval '1 minute')
    on conflict (scope, key_hash) do update
      set requests = least(private.guardrail_limits.requests + 1, allowed + 2)
    returning * into bucket;
  if bucket.requests <= allowed then return jsonb_build_object('ok', true); end if;
  first_refusal := bucket.requests = allowed + 1;
  if first_refusal then
    perform private.log_security_event(p_org, 'guardrail', 'rate_limited', 'denied', p_actor,
      null, null, jsonb_build_object('scope', p_scope), null, null);
  end if;
  return jsonb_build_object('ok', false, 'first', first_refusal,
    'retryAfterSeconds', greatest(1, ceil(extract(epoch from bucket.resets_at - moment))::integer));
end;
$$;
revoke all on function public.consume_guardrail_limit(text,text,uuid,uuid) from public, anon, authenticated;
grant execute on function public.consume_guardrail_limit(text,text,uuid,uuid) to service_role;

create function public.record_mfa_attempt(p_factor uuid, p_event text, p_scope text, p_ip text default null, p_user_agent text default null)
returns uuid language plpgsql security definer set search_path = '' as $$
declare subject uuid;
begin
  if p_event is null or p_event not in ('verify_failed','lockout') or p_scope is null or p_scope not in ('account','ip') then
    raise exception 'Unsupported second-factor event' using errcode = '22023';
  end if;
  select user_id into subject from auth.mfa_factors where id = p_factor;
  return private.log_security_event(null, 'mfa', p_event,
    case when p_event = 'lockout' then 'denied' else 'failure' end, null,
    case when subject is null then null else 'user' end, subject::text,
    jsonb_build_object('known_account', subject is not null, 'scope', p_scope), p_ip, p_user_agent);
end;
$$;
revoke all on function public.record_mfa_attempt(uuid,text,text,text,text) from public, anon, authenticated, service_role;
