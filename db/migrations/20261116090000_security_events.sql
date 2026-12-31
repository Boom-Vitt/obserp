-- Security event audit trail (issue #243).
--
-- 20261115100000_break_glass.sql created public.security_events for one
-- workflow (source = 'break_glass', workspace required). This migration
-- generalises that table in place into the one append-only trail for
-- security-relevant events: sign-in, two-step verification, role,
-- machine-operator and backup events. Break-glass rows, their writer and their
-- read rule are unchanged. The business feed stays in public.audit_log.
--
-- Column names are kept from the existing table:
--   source  = event category        event = action
--   meta    = structured context    outcome, actor_id, org_id, created_at
-- New columns: target_type, target_id, ip, user_agent. Later work (read-access
-- logging for personal data, source 'data_access') can reuse the table without
-- a schema change.
--
-- Write paths:
--   * database triggers record sign-in, two-step verification and membership
--     events, so they commit with the change they describe;
--   * public.set_member_roles records a role change in its own transaction;
--   * public.record_security_event lets a workspace owner or admin session
--     record host events the database cannot observe (backup, operator gate);
--   * public.record_login_event and public.sync_operator_allowlist are for the
--     database administrator only (the native server calls them).
-- No API role can insert, update, delete or truncate the table directly.

alter table public.security_events
  -- Account-level and host-level events belong to no single workspace.
  drop constraint security_events_pkey,
  add primary key (id),
  alter column org_id drop not null,
  alter column outcome set default 'success',
  drop constraint security_events_event_check,
  drop constraint security_events_outcome_check,
  drop constraint security_events_source_check,
  add constraint security_events_source_check
    check (source in ('auth','mfa','role','operator','backup','update','data_access','break_glass')),
  add constraint security_events_event_check check (event ~ '^[a-z][a-z0-9_]{1,62}$'),
  -- 'granted', 'reviewed' and 'updated' are the existing break-glass outcomes.
  add constraint security_events_outcome_check
    check (outcome in ('success','failure','denied','granted','reviewed','updated')),
  add column target_type text check (target_type ~ '^[a-z][a-z0-9_]{0,62}$'),
  add column target_id   text check (length(target_id) <= 200),
  -- Network prefix only (/24 for IPv4, /48 for IPv6); see private.mask_ip.
  add column ip          text check (length(ip) <= 64),
  add column user_agent  text check (length(user_agent) <= 300);
comment on table public.security_events is
  'Append-only security event trail. Written only through definer functions and triggers; API roles can read (owner/admin) but never change rows.';
comment on column public.security_events.actor_id is
  'Who acted, when the database knows. Null when the actor is unknown (a failed sign-in) or is the host.';

-- security_events_recent_idx (org_id, created_at desc, id) and
-- security_events_actor_idx (actor_id) already cover both foreign keys.
create index security_events_org_source_idx on public.security_events (org_id, source, created_at desc);
-- "What happened to this record or account".
create index security_events_target_idx on public.security_events (target_type, target_id, created_at desc)
  where target_id is not null;

-- ── Append-only protection ──────────────────────────────────────────────────
-- Row level security stays enabled and forced, and API roles keep SELECT only
-- (20261115100000). The previous trigger refused every change, which also
-- refused the table's own foreign-key actions: once sign-in events exist, no
-- account or workspace could be removed. This guard still refuses every direct
-- UPDATE, DELETE and TRUNCATE for every role, including the database owner, and
-- lets through only:
--   * a foreign-key action (it runs inside a system trigger): removing a
--     workspace removes its events, removing an account clears actor_id;
--   * public.purge_security_events, which sets a transaction-local flag.
create function private.guard_security_events()
returns trigger language plpgsql set search_path = '' as $$
begin
  if tg_op = 'DELETE' then
    if pg_trigger_depth() > 1 or current_setting('security_events.purge', true) = 'on' then return old; end if;
  elsif tg_op = 'UPDATE' then
    if pg_trigger_depth() > 1 and new.actor_id is null
       and (to_jsonb(new) - 'actor_id') = (to_jsonb(old) - 'actor_id') then return new; end if;
  end if;
  raise exception 'Security events are append-only' using errcode = '42501';
end;
$$;
revoke all on function private.guard_security_events() from public, anon, authenticated, service_role;
drop trigger security_events_append_only on public.security_events;
create trigger security_events_append_only
  before update or delete on public.security_events
  for each row execute function private.guard_security_events();
create trigger security_events_no_truncate
  before truncate on public.security_events
  for each statement execute function private.guard_security_events();

-- ── Read access: workspace owners and admins only ───────────────────────────
-- A workspace event is visible to that workspace's owner/admin. An event with
-- no workspace is visible when its actor or its target account is a member of a
-- workspace the reader owns or administers. Other host events stay with the
-- database administrator.
create function private.security_event_visible(p_org uuid, p_actor uuid, p_target_type text, p_target_id text)
returns boolean language sql stable security definer set search_path = '' as $$
  select case
    when p_org is not null then private.is_org_staff(p_org)
    else exists (
      select 1 from public.memberships m
      where (m.user_id = p_actor or (p_target_type = 'user' and m.user_id::text = p_target_id))
        and private.is_org_staff(m.org_id)
    )
  end;
$$;
revoke all on function private.security_event_visible(uuid, uuid, text, text) from public, anon, service_role;
grant execute on function private.security_event_visible(uuid, uuid, text, text) to authenticated;

-- Break-glass rows keep their rule: an owner or admin who also holds the records module.
drop policy security_events_read on public.security_events;
create policy security_events_read on public.security_events
  for select to authenticated
  using (case
    when source = 'break_glass' then private.records_module(org_id) and private.is_org_staff(org_id)
    else private.security_event_visible(org_id, actor_id, target_type, target_id)
  end);

-- ── Minimisation helpers ────────────────────────────────────────────────────
-- Full client addresses are not stored: keep the network prefix only.
create function private.mask_ip(p_ip text)
returns text language plpgsql immutable set search_path = '' as $$
declare addr inet;
begin
  if p_ip is null or btrim(p_ip) = '' then return null; end if;
  addr := btrim(p_ip)::inet;
  return text(network(set_masklen(addr, case when family(addr) = 4 then 24 else 48 end)));
exception when others then
  return null;
end;
$$;
revoke all on function private.mask_ip(text) from public, anon, authenticated, service_role;

-- Defence in depth: callers must not pass secrets, and this drops them anyway.
-- Values under secret-looking keys and token-shaped strings are replaced.
create function private.redact_security_metadata(p_value jsonb)
returns jsonb language plpgsql immutable set search_path = '' as $$
begin
  case jsonb_typeof(p_value)
    when 'object' then
      return coalesce((
        select jsonb_object_agg(e.key,
          case when e.key ~* '(pass|secret|token|otp|credential|authorization|cookie|api_?key|private_?key|session)'
            then to_jsonb('[redacted]'::text)
            else private.redact_security_metadata(e.value) end)
        from jsonb_each(p_value) as e), '{}'::jsonb);
    when 'array' then
      return coalesce((
        select jsonb_agg(private.redact_security_metadata(e.value))
        from jsonb_array_elements(p_value) as e), '[]'::jsonb);
    when 'string' then
      if (p_value #>> '{}') ~* '(^|\s)(bearer\s+\S|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.)' then
        return to_jsonb('[redacted]'::text);
      end if;
      return p_value;
    else
      return p_value;
  end case;
end;
$$;
revoke all on function private.redact_security_metadata(jsonb) from public, anon, authenticated, service_role;

-- ── Single insert path ──────────────────────────────────────────────────────
-- Every writer goes through this function. It is not callable by API roles.
create function private.log_security_event(
  p_org uuid, p_source text, p_event text, p_outcome text, p_actor uuid,
  p_target_type text, p_target_id text, p_meta jsonb, p_ip text, p_user_agent text)
returns uuid language plpgsql security definer set search_path = '' as $$
declare event_id uuid;
begin
  -- A workspace that is being removed takes its events with it; do not add more.
  if p_org is not null and not exists (select 1 from public.organizations o where o.id = p_org) then
    return null;
  end if;
  insert into public.security_events(org_id, source, event, outcome, actor_id, target_type, target_id, meta, ip, user_agent)
  values (
    p_org, p_source, p_event, coalesce(p_outcome, 'success'),
    -- An account that is being removed cannot be referenced any more.
    (select u.id from auth.users u where u.id = p_actor),
    p_target_type, left(p_target_id, 200),
    private.redact_security_metadata(coalesce(p_meta, '{}'::jsonb)),
    private.mask_ip(p_ip),
    nullif(left(btrim(coalesce(p_user_agent, '')), 300), ''))
  returning id into event_id;
  return event_id;
end;
$$;
revoke all on function private.log_security_event(uuid, text, text, text, uuid, text, text, jsonb, text, text)
  from public, anon, authenticated, service_role;

-- ── Host events recorded by a signed-in owner or admin ──────────────────────
-- Only sources the database cannot observe itself. Sign-in, two-step
-- verification and role events come from triggers and cannot be written here,
-- so a session cannot forge them. The actor is always the caller.
create function public.record_security_event(
  p_org uuid, p_source text, p_event text, p_outcome text default 'success',
  p_target_type text default null, p_target_id text default null,
  p_meta jsonb default '{}'::jsonb, p_ip text default null, p_user_agent text default null)
returns uuid language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid();
begin
  if actor is null or p_org is null or not private.is_org_staff(p_org) then
    raise exception 'Only an owner or admin can record a security event' using errcode = '42501';
  end if;
  if p_source is null or p_source not in ('operator', 'backup', 'update') then
    raise exception 'Unsupported security event source' using errcode = '22023';
  end if;
  return private.log_security_event(p_org, p_source, p_event, p_outcome, actor,
    p_target_type, p_target_id, p_meta, p_ip, p_user_agent);
end;
$$;
revoke all on function public.record_security_event(uuid, text, text, text, text, text, jsonb, text, text)
  from public, anon, service_role;
grant execute on function public.record_security_event(uuid, text, text, text, text, text, jsonb, text, text)
  to authenticated;

-- ── Failed sign-in and lockout (native sign-in gateway) ─────────────────────
-- Database administrator only. The typed identifier is used to find the
-- account and is never stored; an unknown identifier leaves no identity at all.
create function public.record_login_event(
  p_event text, p_identity text, p_scope text default 'account',
  p_ip text default null, p_user_agent text default null)
returns uuid language plpgsql security definer set search_path = '' as $$
declare subject uuid; ident text := lower(btrim(coalesce(p_identity, '')));
begin
  if p_event is null or p_event not in ('sign_in_failed', 'lockout') then
    raise exception 'Unsupported sign-in event' using errcode = '22023';
  end if;
  if p_scope is null or p_scope not in ('account', 'ip') then
    raise exception 'Unsupported lockout scope' using errcode = '22023';
  end if;
  if ident like 'email:_%' then
    select u.id into subject from auth.users u where lower(u.email) = substr(ident, 7) limit 1;
  elsif ident like 'phone:_%' then
    select u.id into subject from auth.users u where u.phone = substr(ident, 7) limit 1;
  end if;
  return private.log_security_event(null, 'auth', p_event,
    case when p_event = 'lockout' then 'denied' else 'failure' end, null,
    case when subject is null then null else 'user' end, subject::text,
    jsonb_build_object('known_account', subject is not null, 'scope', p_scope),
    p_ip, p_user_agent);
end;
$$;
revoke all on function public.record_login_event(text, text, text, text, text)
  from public, anon, authenticated, service_role;

-- ── Machine-operator allowlist changes ──────────────────────────────────────
-- The allowlist is host configuration, applied when the server starts. The
-- server reports the applied list; this records one event per account that was
-- added or removed since the last report, and nothing when the list is unchanged.
create function public.sync_operator_allowlist(p_operators uuid[])
returns integer language plpgsql security definer set search_path = '' as $$
declare wanted text[]; current_ids text[]; changed integer := 0; item text;
begin
  perform pg_advisory_xact_lock(hashtext('security_events.operator_allowlist'));
  select coalesce(array_agg(distinct o::text), '{}') into wanted from unnest(coalesce(p_operators, '{}'::uuid[])) o;
  select coalesce(array_agg(latest.target_id), '{}') into current_ids from (
    select distinct on (e.target_id) e.target_id, e.event
    from public.security_events e
    where e.org_id is null and e.source = 'operator' and e.event in ('operator_granted', 'operator_revoked')
    order by e.target_id, e.created_at desc, e.id desc
  ) latest where latest.event = 'operator_granted';
  foreach item in array wanted loop
    if item <> all(current_ids) then
      perform private.log_security_event(null, 'operator', 'operator_granted', 'success', null, 'user', item, '{}'::jsonb, null, null);
      changed := changed + 1;
    end if;
  end loop;
  foreach item in array current_ids loop
    if item <> all(wanted) then
      perform private.log_security_event(null, 'operator', 'operator_revoked', 'success', null, 'user', item, '{}'::jsonb, null, null);
      changed := changed + 1;
    end if;
  end loop;
  return changed;
end;
$$;
revoke all on function public.sync_operator_allowlist(uuid[]) from public, anon, authenticated, service_role;

-- ── Retention ───────────────────────────────────────────────────────────────
-- Database administrator only (run manually or from a scheduler). Events
-- younger than one year are never removed here.
create function public.purge_security_events(p_keep_days integer default 730)
returns bigint language plpgsql security definer set search_path = '' as $$
declare removed bigint;
begin
  if p_keep_days is null or p_keep_days < 365 then
    raise exception 'Security events are kept for at least 365 days' using errcode = '22023';
  end if;
  perform set_config('security_events.purge', 'on', true);
  delete from public.security_events where created_at < now() - make_interval(days => p_keep_days);
  get diagnostics removed = row_count;
  perform set_config('security_events.purge', 'off', true);
  return removed;
end;
$$;
revoke all on function public.purge_security_events(integer) from public, anon, authenticated, service_role;

-- ── Membership events ───────────────────────────────────────────────────────
-- Fail closed: the membership change and its event commit together.
create function private.log_membership_event()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if tg_op = 'INSERT' then
    perform private.log_security_event(new.org_id, 'role', 'member_added', 'success', auth.uid(),
      'user', new.user_id::text, jsonb_build_object('role', new.role), null, null);
  else
    perform private.log_security_event(old.org_id, 'role', 'member_removed', 'success', auth.uid(),
      'user', old.user_id::text, jsonb_build_object('role', old.role), null, null);
  end if;
  return null;
end;
$$;
revoke all on function private.log_membership_event() from public, anon, authenticated, service_role;
create trigger log_membership_event
  after insert or delete on public.memberships
  for each row execute function private.log_membership_event();

-- Role changes go through this command only (API roles cannot update
-- memberships or user_roles directly). Same body as 20261112120000 plus the
-- security event, written in the same transaction as the change.
create or replace function public.set_member_roles(p_org_id uuid,p_user_id uuid,p_roles text[])
returns void language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); actor_role public.role_enum; target_role public.role_enum; new_base public.role_enum; keys text[];
begin
  if actor is null or p_org_id is null or p_user_id is null then raise exception 'Invalid role assignment'; end if;
  if not private.is_org_staff(p_org_id) then raise exception 'Only an owner or admin can assign roles'; end if;
  select array_agg(distinct k order by k) into keys from unnest(p_roles) k;
  if keys is null or cardinality(keys)>16 or exists(select 1 from unnest(keys) k where not exists(select 1 from public.roles r where r.key=k)) then
    raise exception 'Choose at least one known role';
  end if;
  -- Serialize role changes in a workspace so the last-owner check cannot race.
  perform 1 from public.memberships where org_id=p_org_id order by id for update;
  select role into actor_role from public.memberships where org_id=p_org_id and user_id=actor;
  -- Re-read after the lock: the caller may have been demoted while waiting for it.
  if actor_role is null or actor_role not in ('owner','admin') then raise exception 'Only an owner or admin can assign roles'; end if;
  select role into target_role from public.memberships where org_id=p_org_id and user_id=p_user_id;
  if target_role is null then raise exception 'Member not found in this workspace'; end if;
  new_base:=private.base_role_for(keys);
  if (target_role='owner' or new_base='owner') and actor_role is distinct from 'owner' then
    raise exception 'Only an owner can grant or change an owner role';
  end if;
  if target_role='owner' and new_base<>'owner'
    and not exists(select 1 from public.memberships where org_id=p_org_id and role='owner' and user_id<>p_user_id) then
    raise exception 'A workspace must keep at least one owner';
  end if;
  delete from public.user_roles where org_id=p_org_id and user_id=p_user_id and role_key<>all(keys);
  insert into public.user_roles(org_id,user_id,role_key,assigned_by)
    select p_org_id,p_user_id,k,actor from unnest(keys) k on conflict do nothing;
  update public.memberships set role=new_base where org_id=p_org_id and user_id=p_user_id and role<>new_base;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,actor,'membership',p_user_id,'roles_changed','Member roles set to '||array_to_string(keys,', '),
      jsonb_build_object('roles',keys,'previous_base_role',target_role));
  perform private.log_security_event(p_org_id,'role','roles_changed','success',actor,'user',p_user_id::text,
    jsonb_build_object('roles',keys,'base_role',new_base,'previous_base_role',target_role),null,null);
end;
$$;
revoke all on function public.set_member_roles(uuid,uuid,text[]) from public,anon,service_role;
grant execute on function public.set_member_roles(uuid,uuid,text[]) to authenticated;

-- ── Sign-in and two-step verification events (sign-in service tables) ───────
-- These fire inside the sign-in service's own transactions. A recording
-- failure must not lock every account out, so it is raised as a database
-- warning (visible in the server log) instead of aborting the sign-in.
-- Rows are read through to_jsonb so a column added or renamed by a newer
-- sign-in service does not break the trigger.
create function private.log_auth_session_event()
returns trigger language plpgsql security definer set search_path = '' as $$
declare fresh jsonb := to_jsonb(new);
begin
  if tg_op = 'INSERT' then
    perform private.log_security_event(null, 'auth', 'sign_in', 'success', new.user_id,
      'user', new.user_id::text, jsonb_build_object('aal', coalesce(fresh->>'aal', 'aal1')),
      fresh->>'ip', fresh->>'user_agent');
  elsif fresh->>'aal' = 'aal2' and to_jsonb(old)->>'aal' is distinct from 'aal2' then
    perform private.log_security_event(null, 'mfa', 'step_up', 'success', new.user_id,
      'user', new.user_id::text, '{}'::jsonb, fresh->>'ip', fresh->>'user_agent');
  end if;
  return null;
exception when others then
  raise warning 'security event not recorded for %: %', tg_table_name, sqlerrm;
  return null;
end;
$$;
revoke all on function private.log_auth_session_event() from public, anon, authenticated, service_role;

-- A factor counts once it is verified. The secret column is never read.
-- Removal has no actor here: the sign-in service removes a factor both for the
-- account holder and for an owner reset (the reset also writes `mfa_reset` to
-- audit_log with the owner as actor).
create function private.log_mfa_factor_event()
returns trigger language plpgsql security definer set search_path = '' as $$
declare fresh jsonb; previous jsonb;
begin
  if tg_op = 'DELETE' then
    previous := to_jsonb(old);
    if previous->>'status' = 'verified' then
      perform private.log_security_event(null, 'mfa', 'factor_removed', 'success', null,
        'user', old.user_id::text, jsonb_build_object('factor_type', previous->>'factor_type'), null, null);
    end if;
    return null;
  end if;
  fresh := to_jsonb(new);
  if fresh->>'status' = 'verified' and (tg_op = 'INSERT' or to_jsonb(old)->>'status' is distinct from 'verified') then
    perform private.log_security_event(null, 'mfa', 'factor_enrolled', 'success', new.user_id,
      'user', new.user_id::text, jsonb_build_object('factor_type', fresh->>'factor_type'), null, null);
  end if;
  return null;
exception when others then
  raise warning 'security event not recorded for %: %', tg_table_name, sqlerrm;
  return null;
end;
$$;
revoke all on function private.log_mfa_factor_event() from public, anon, authenticated, service_role;

-- A managed database may refuse triggers on sign-in service tables. Then the
-- migration still applies and says so; see docs/SECURITY_EVENTS.md.
do $$
begin
  if to_regclass('auth.sessions') is null or to_regclass('auth.mfa_factors') is null then
    raise warning 'security_events: sign-in service tables are missing; sign-in and two-step events are not recorded';
    return;
  end if;
  drop trigger if exists log_security_session_event on auth.sessions;
  create trigger log_security_session_event
    after insert or update on auth.sessions
    for each row execute function private.log_auth_session_event();
  drop trigger if exists log_security_factor_event on auth.mfa_factors;
  create trigger log_security_factor_event
    after insert or update or delete on auth.mfa_factors
    for each row execute function private.log_mfa_factor_event();
exception when insufficient_privilege then
  raise warning 'security_events: no privilege to add triggers on sign-in service tables; sign-in and two-step events are not recorded';
end;
$$;

-- ── Data classification register ────────────────────────────────────────────
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('security_events','target_type','internal','unverified',true),
  ('security_events','target_id','personal','unverified',true),
  ('security_events','ip','personal','unverified',true),
  ('security_events','user_agent','personal','unverified',true)
on conflict do nothing;
