-- Access audit log for reads of personal data (issue #258).
--
-- Reads and exports of personal data are recorded in public.security_events
-- (20261116090000) with source = 'data_access'. That table is already
-- append-only, readable by workspace owners and admins only, and has a
-- retention command (public.purge_security_events). This migration adds:
--   * a per-workspace scope: off / sensitive (default) / all;
--   * public.record_data_access, the only way a member session can add a row;
--   * public.set_data_access_log_scope for owners and admins;
--   * public.data_access_bulk_actors, the unusual-volume check.
--
-- A row holds references only: who, which record type and id, which view,
-- field NAMES, a record count and an optional purpose code. No field value is
-- accepted by any parameter.
--
--   event              view            written when scope is
--   record_viewed      detail          all
--   field_revealed     reveal          sensitive, all
--   records_exported   export          sensitive, all
--   assistant_read     assistant_read  sensitive, all
--   scope_changed      (setting)       always

alter table public.org_settings
  add column data_access_log_scope text not null default 'sensitive'
    check (data_access_log_scope in ('off', 'sensitive', 'all'));
comment on column public.org_settings.data_access_log_scope is
  'Which reads of personal data are logged: off, sensitive (reveals, exports, assistant reads) or all (also record detail views).';

-- "Who read personal data in this workspace, newest first" and the per-actor filter.
create index security_events_data_access_actor_idx
  on public.security_events (org_id, actor_id, created_at desc)
  where source = 'data_access';
-- "Who read this person's record".
create index security_events_data_access_target_idx
  on public.security_events (org_id, target_id, created_at desc)
  where source = 'data_access' and target_id is not null;

-- ── Scope setting ───────────────────────────────────────────────────────────
-- Changing the scope is recorded in the trail itself, so turning logging off
-- leaves a row that says who did it and what the scope was before.
create function public.set_data_access_log_scope(p_org uuid, p_scope text)
returns void language plpgsql security definer set search_path = '' as $$
declare actor uuid := auth.uid(); previous text;
begin
  if actor is null or p_org is null or not private.is_org_staff(p_org) then
    raise exception 'Only an owner or admin can change access logging' using errcode = '42501';
  end if;
  if p_scope is null or p_scope not in ('off', 'sensitive', 'all') then
    raise exception 'Unsupported access logging scope' using errcode = '22023';
  end if;
  select s.data_access_log_scope into previous from public.org_settings s where s.org_id = p_org for update;
  previous := coalesce(previous, 'sensitive');
  if previous = p_scope then return; end if;
  insert into public.org_settings(org_id, data_access_log_scope) values (p_org, p_scope)
    on conflict (org_id) do update set data_access_log_scope = excluded.data_access_log_scope;
  perform private.log_security_event(p_org, 'data_access', 'scope_changed', 'success', actor,
    null, null, jsonb_build_object('scope', p_scope, 'previous_scope', previous), null, null);
end;
$$;
revoke all on function public.set_data_access_log_scope(uuid, text) from public, anon, service_role;
grant execute on function public.set_data_access_log_scope(uuid, text) to authenticated;

-- ── Recording a read ────────────────────────────────────────────────────────
-- Any member records their own reads; the actor is always the caller. Returns
-- the number of rows written (0 when the workspace scope excludes the view).
--   detail / reveal / assistant_read: one row per distinct record id (1..100,
--   the assistant reader's page size).
--   export: exactly one row for the whole file. target_id is set only when the
--   file covers a single record; meta.records carries the record count.
create function public.record_data_access(
  p_org uuid, p_view text, p_target_type text, p_target_ids text[] default null,
  p_fields text[] default null, p_purpose text default null, p_record_count integer default null)
returns integer language plpgsql security definer set search_path = '' as $$
declare
  actor uuid := auth.uid();
  scope text;
  ids text[];
  meta jsonb;
  written integer;
begin
  if actor is null or p_org is null or not private.is_org_member(p_org) then
    raise exception 'Only a workspace member can record data access' using errcode = '42501';
  end if;
  if p_view is null or p_view not in ('detail', 'reveal', 'export', 'assistant_read') then
    raise exception 'Unsupported data access view' using errcode = '22023';
  end if;
  if p_target_type is null or p_target_type !~ '^[a-z][a-z0-9_]{0,62}$' then
    raise exception 'Invalid record type' using errcode = '22023';
  end if;
  -- Names only: a value (an email address, a phone number) does not match.
  if cardinality(p_fields) > 50 or exists (select 1 from unnest(p_fields) f where f is null or f !~ '^[a-z][a-z0-9_]{0,62}$') then
    raise exception 'Invalid field names' using errcode = '22023';
  end if;
  if p_purpose is not null and p_purpose !~ '^[a-z][a-z0-9_]{0,62}$' then
    raise exception 'Invalid purpose code' using errcode = '22023';
  end if;
  if p_record_count is not null and p_record_count not between 0 and 10000000 then
    raise exception 'Invalid record count' using errcode = '22023';
  end if;
  select coalesce(array_agg(distinct i), '{}') into ids from unnest(p_target_ids) i where i is not null;
  if cardinality(ids) > 100 or exists (select 1 from unnest(ids) i where i !~ '^[A-Za-z0-9][A-Za-z0-9_:.-]{0,199}$') then
    raise exception 'Invalid record ids' using errcode = '22023';
  end if;
  if p_view <> 'export' and cardinality(ids) = 0 then
    raise exception 'A record id is required' using errcode = '22023';
  end if;

  select s.data_access_log_scope into scope from public.org_settings s where s.org_id = p_org;
  scope := coalesce(scope, 'sensitive');
  if scope = 'off' or (scope = 'sensitive' and p_view = 'detail') then return 0; end if;

  meta := jsonb_strip_nulls(jsonb_build_object('fields', to_jsonb(p_fields), 'purpose', p_purpose));
  if p_view = 'export' then
    perform private.log_security_event(p_org, 'data_access', 'records_exported', 'success', actor, p_target_type,
      case when cardinality(ids) = 1 then ids[1] end,
      meta || jsonb_build_object('records', coalesce(p_record_count, cardinality(ids))), null, null);
    return 1;
  end if;
  select count(private.log_security_event(p_org, 'data_access',
      case p_view when 'detail' then 'record_viewed' when 'reveal' then 'field_revealed' else 'assistant_read' end,
      'success', actor, p_target_type, i,
      meta || case when p_record_count is null then '{}'::jsonb else jsonb_build_object('records', p_record_count) end,
      null, null))
    into written from unnest(ids) i;
  return written;
end;
$$;
revoke all on function public.record_data_access(uuid, text, text, text[], text[], text, integer) from public, anon, service_role;
grant execute on function public.record_data_access(uuid, text, text, text[], text[], text, integer) to authenticated;

-- ── Unusual volume ──────────────────────────────────────────────────────────
-- Actors who touched at least p_threshold records in the last p_hours. An
-- export counts its record count; every other row counts one record. Owners
-- and admins only; the check runs once here instead of once per row.
create function public.data_access_bulk_actors(p_org uuid, p_hours integer default 24, p_threshold integer default 200)
returns table (actor_id uuid, records bigint, events bigint)
language plpgsql stable security definer set search_path = '' as $$
begin
  if auth.uid() is null or p_org is null or not private.is_org_staff(p_org) then return; end if;
  return query
    select e.actor_id,
      sum(case when e.event = 'records_exported' then greatest(coalesce((e.meta->>'records')::bigint, 1), 1) else 1 end)::bigint,
      count(*)
    from public.security_events e
    where e.org_id = p_org and e.source = 'data_access' and e.event <> 'scope_changed'
      and e.created_at >= now() - make_interval(hours => least(greatest(coalesce(p_hours, 24), 1), 720))
    group by e.actor_id
    having sum(case when e.event = 'records_exported' then greatest(coalesce((e.meta->>'records')::bigint, 1), 1) else 1 end)
      >= greatest(coalesce(p_threshold, 200), 1)
    order by 2 desc, 1;
end;
$$;
revoke all on function public.data_access_bulk_actors(uuid, integer, integer) from public, anon, service_role;
grant execute on function public.data_access_bulk_actors(uuid, integer, integer) to authenticated;

-- ── Data classification register ────────────────────────────────────────────
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('org_settings', 'data_access_log_scope', 'internal', 'unverified', true)
on conflict do nothing;
