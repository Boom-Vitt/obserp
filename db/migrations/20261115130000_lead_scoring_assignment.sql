-- Lead scoring and auto-assignment rules (#320).
-- Extends public.deals, public.activities and public.org_departments/org_positions with
-- configurable scoring rules (source, activity, deal size), auto-assignment rules
-- (round-robin, team, territory), owner inactivity reassignment, and immutable lead assignment history.

begin;

alter table public.deals
  add column territory text check (territory is null or (territory = btrim(territory) and length(territory) between 1 and 80)),
  add column lead_score integer not null default 0 check (lead_score between 0 and 1000),
  add column owner_assigned_at timestamptz;

alter table public.deals disable trigger set_updated_at;
update public.deals set owner_assigned_at = created_at where owner is not null and owner_assigned_at is null;
alter table public.deals enable trigger set_updated_at;

create index deals_open_owner_assigned_idx
  on public.deals (org_id, owner, owner_assigned_at)
  where stage not in ('won', 'lost') and owner is not null;

create table public.lead_scoring_rules (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  name text not null check (name = btrim(name) and length(name) between 1 and 120),
  factor text not null check (factor in ('source', 'activity', 'deal_size')),
  source_match text check (source_match is null or (source_match = btrim(source_match) and length(source_match) between 1 and 80)),
  activity_type public.activity_type,
  min_activities integer check (min_activities is null or min_activities between 1 and 100),
  min_value_satang bigint check (min_value_satang is null or min_value_satang >= 0),
  max_value_satang bigint check (max_value_satang is null or max_value_satang >= 0),
  points integer not null check (points between -100 and 500 and points <> 0),
  active boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  check (
    case factor
      when 'source' then
        source_match is not null
        and activity_type is null
        and min_activities is null
        and min_value_satang is null
        and max_value_satang is null
      when 'activity' then
        min_activities is not null
        and source_match is null
        and min_value_satang is null
        and max_value_satang is null
      when 'deal_size' then
        min_value_satang is not null
        and (max_value_satang is null or max_value_satang >= min_value_satang)
        and source_match is null
        and activity_type is null
        and min_activities is null
    end
  )
);

create table public.lead_assignment_rules (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  name text not null check (name = btrim(name) and length(name) between 1 and 120),
  strategy text not null check (strategy in ('round_robin', 'team', 'territory')),
  priority integer not null default 100 check (priority between 1 and 1000),
  territory text check (territory is null or (territory = btrim(territory) and length(territory) between 1 and 80)),
  source_match text check (source_match is null or (source_match = btrim(source_match) and length(source_match) between 1 and 80)),
  min_score integer not null default 0 check (min_score between 0 and 1000),
  department_id uuid,
  assignee_ids uuid[] not null default '{}' check (cardinality(assignee_ids) <= 50 and array_position(assignee_ids, null) is null),
  last_assigned_user_id uuid references auth.users(id) on delete set null,
  active boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, department_id) references public.org_departments(org_id, id) on delete set null (department_id),
  check (
    case strategy
      when 'territory' then territory is not null and department_id is null and cardinality(assignee_ids) >= 1
      when 'round_robin' then department_id is null and cardinality(assignee_ids) >= 1
      when 'team' then department_id is not null or cardinality(assignee_ids) >= 1
    end
  )
);

create index lead_assignment_rules_department_fk_idx
  on public.lead_assignment_rules (org_id, department_id);
create index lead_assignment_rules_last_user_fk_idx
  on public.lead_assignment_rules (last_assigned_user_id);
create index lead_assignment_rules_priority_idx
  on public.lead_assignment_rules (org_id, active, priority, created_at, id);

create table public.lead_routing_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  auto_assign_enabled boolean not null default true,
  inactivity_enabled boolean not null default false,
  inactivity_days integer not null default 7 check (inactivity_days between 1 and 365),
  updated_at timestamptz not null default now()
);

create table public.lead_assignment_history (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  deal_id uuid not null,
  previous_owner uuid references auth.users(id) on delete set null,
  new_owner uuid references auth.users(id) on delete set null,
  reason text not null check (reason in ('manual', 'round_robin', 'team', 'territory', 'inactivity', 'web_form')),
  rule_id uuid,
  actor_id uuid references auth.users(id) on delete set null,
  lead_score integer not null default 0 check (lead_score between 0 and 1000),
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, deal_id) references public.deals(org_id, id) on delete cascade,
  foreign key (org_id, rule_id) references public.lead_assignment_rules(org_id, id) on delete set null (rule_id)
);

create index lead_assignment_history_deal_idx
  on public.lead_assignment_history (org_id, deal_id, created_at desc, id);
create index lead_assignment_history_rule_fk_idx
  on public.lead_assignment_history (org_id, rule_id);
create index lead_assignment_history_prev_owner_fk_idx
  on public.lead_assignment_history (previous_owner);
create index lead_assignment_history_new_owner_fk_idx
  on public.lead_assignment_history (new_owner);
create index lead_assignment_history_actor_fk_idx
  on public.lead_assignment_history (actor_id);

do $$
declare
  t text;
begin
  foreach t in array array['lead_scoring_rules', 'lead_assignment_rules', 'lead_routing_settings', 'lead_assignment_history'] loop
    execute format('alter table public.%I enable row level security', t);
    execute format('alter table public.%I force row level security', t);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', t);
    execute format('grant select on public.%I to authenticated, service_role', t);
    execute format(
      'create policy %I on public.%I for select to authenticated using (private.is_org_member(org_id) and (''deals:access'' = any(public.my_permissions(org_id))))',
      t || '_read',
      t
    );
  end loop;
end $$;

create trigger guard_tenant_identity before update on public.lead_scoring_rules
  for each row execute function private.guard_tenant_identity();
create trigger set_updated_at before update on public.lead_scoring_rules
  for each row execute function public.set_updated_at();

create trigger guard_tenant_identity before update on public.lead_assignment_rules
  for each row execute function private.guard_tenant_identity();
create trigger set_updated_at before update on public.lead_assignment_rules
  for each row execute function public.set_updated_at();

create trigger set_updated_at before update on public.lead_routing_settings
  for each row execute function public.set_updated_at();

-- True when p_user_id is an active member of p_org_id who holds deals:access.
create function private.lead_assignee_eligible(p_org_id uuid, p_user_id uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select p_org_id is not null and p_user_id is not null and exists (
    select 1
    from public.memberships m
    join public.user_roles ur on ur.org_id = m.org_id and ur.user_id = m.user_id
    join public.role_permissions rp on rp.role_key = ur.role_key
    where m.org_id = p_org_id
      and m.user_id = p_user_id
      and rp.permission_key = 'deals:access'
  );
$$;
revoke all on function private.lead_assignee_eligible(uuid, uuid) from public, anon, authenticated, service_role;

create function private.lead_rules_admin_allowed(p_org_id uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select p_org_id is not null
    and private.is_org_staff(p_org_id)
    and ('deals:access' = any(public.my_permissions(p_org_id)));
$$;
revoke all on function private.lead_rules_admin_allowed(uuid) from public, anon, authenticated, service_role;

-- Pure score calculation from active workspace scoring rules (source, activity, deal_size).
create function private.compute_deal_score(
  p_org_id uuid,
  p_deal_id uuid,
  p_source text,
  p_value_satang bigint
)
returns integer language plpgsql stable security definer set search_path = '' as $$
declare
  norm_source text := lower(btrim(coalesce(p_source, '')));
  deal_value bigint := coalesce(p_value_satang, 0);
  total_points bigint := 0;
  r public.lead_scoring_rules;
  act_count bigint;
begin
  if p_org_id is null then
    return 0;
  end if;

  for r in
    select *
    from public.lead_scoring_rules
    where org_id = p_org_id and active
    order by created_at, id
  loop
    if r.factor = 'source' then
      if norm_source <> '' and norm_source = lower(btrim(r.source_match)) then
        total_points := total_points + r.points;
      end if;
    elsif r.factor = 'deal_size' then
      if deal_value >= r.min_value_satang and (r.max_value_satang is null or deal_value <= r.max_value_satang) then
        total_points := total_points + r.points;
      end if;
    elsif r.factor = 'activity' and p_deal_id is not null then
      select count(*) into act_count
      from public.activities a
      where a.org_id = p_org_id
        and a.deal_id = p_deal_id
        and (r.activity_type is null or a.type = r.activity_type);
      if act_count >= r.min_activities then
        total_points := total_points + r.points;
      end if;
    end if;
  end loop;

  return greatest(0, least(1000, total_points))::integer;
end;
$$;
revoke all on function private.compute_deal_score(uuid, uuid, text, bigint) from public, anon, authenticated, service_role;

create function private.refresh_deal_lead_score(p_org_id uuid, p_deal_id uuid)
returns void language plpgsql security definer set search_path = '' as $$
declare
  d public.deals;
  computed integer;
begin
  if p_org_id is null or p_deal_id is null then
    return;
  end if;
  select * into d from public.deals where org_id = p_org_id and id = p_deal_id for no key update;
  if not found then
    return;
  end if;
  computed := private.compute_deal_score(d.org_id, d.id, d.source, d.value_satang);
  if d.lead_score is distinct from computed then
    perform pg_catalog.set_config('crm.score_refresh_only', d.id::text, true);
    update public.deals set lead_score = computed where org_id = p_org_id and id = p_deal_id;
    perform pg_catalog.set_config('crm.score_refresh_only', '', true);
  end if;
end;
$$;
revoke all on function private.refresh_deal_lead_score(uuid, uuid) from public, anon, authenticated, service_role;

create function private.refresh_org_lead_scores(p_org_id uuid)
returns void language plpgsql security definer set search_path = '' as $$
declare
  deal_row record;
  computed integer;
begin
  for deal_row in
    select id, source, value_satang, lead_score
    from public.deals
    where org_id = p_org_id
    for no key update
  loop
    computed := private.compute_deal_score(p_org_id, deal_row.id, deal_row.source, deal_row.value_satang);
    if deal_row.lead_score is distinct from computed then
      perform pg_catalog.set_config('crm.score_refresh_only', deal_row.id::text, true);
      update public.deals set lead_score = computed where org_id = p_org_id and id = deal_row.id;
      perform pg_catalog.set_config('crm.score_refresh_only', '', true);
    end if;
  end loop;
end;
$$;
revoke all on function private.refresh_org_lead_scores(uuid) from public, anon, authenticated, service_role;

-- Resolve ordered eligible workspace members for one assignment rule, then rotate after last_assigned_user_id.
create function private.pick_next_lead_assignee(
  p_rule public.lead_assignment_rules,
  p_exclude_owner uuid default null
)
returns uuid language plpgsql stable security definer set search_path = '' as $$
declare
  raw_pool uuid[] := '{}';
  eligible_pool uuid[] := '{}';
  rotated uuid[] := '{}';
  candidate uuid;
  last_pos integer;
  n integer;
begin
  if p_rule.strategy = 'team' and p_rule.department_id is not null then
    select coalesce(array_agg(p.user_id order by p.created_at, p.id), '{}')
    into raw_pool
    from public.org_positions p
    where p.org_id = p_rule.org_id
      and p.department_id = p_rule.department_id
      and p.user_id is not null;
  end if;

  foreach candidate in array p_rule.assignee_ids loop
    if candidate is not null and not (candidate = any(raw_pool)) then
      raw_pool := array_append(raw_pool, candidate);
    end if;
  end loop;

  foreach candidate in array raw_pool loop
    if private.lead_assignee_eligible(p_rule.org_id, candidate) and not (candidate = any(eligible_pool)) then
      eligible_pool := array_append(eligible_pool, candidate);
    end if;
  end loop;

  n := cardinality(eligible_pool);
  if n = 0 then
    return null;
  end if;

  last_pos := coalesce(pg_catalog.array_position(eligible_pool, p_rule.last_assigned_user_id), 0);
  if last_pos > 0 and last_pos < n then
    rotated := eligible_pool[last_pos + 1 : n] || eligible_pool[1 : last_pos];
  else
    rotated := eligible_pool;
  end if;

  foreach candidate in array rotated loop
    if p_exclude_owner is null or candidate <> p_exclude_owner then
      return candidate;
    end if;
  end loop;

  return null;
end;
$$;
revoke all on function private.pick_next_lead_assignee(public.lead_assignment_rules, uuid) from public, anon, authenticated, service_role;

-- Atomically evaluates active assignment rules in priority order and advances the winning rule's round-robin cursor.
create function private.match_and_assign_lead(
  p_org_id uuid,
  p_source text,
  p_territory text,
  p_score integer,
  p_exclude_owner uuid default null,
  out chosen_owner uuid,
  out chosen_rule_id uuid,
  out chosen_strategy text
)
language plpgsql security definer set search_path = '' as $$
declare
  norm_source text := lower(btrim(coalesce(p_source, '')));
  norm_territory text := lower(btrim(coalesce(p_territory, '')));
  r public.lead_assignment_rules;
  picked uuid;
begin
  if p_org_id is null then
    return;
  end if;

  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org_id::text || ':lead_assign', 0));

  for r in
    select *
    from public.lead_assignment_rules
    where org_id = p_org_id and active
    order by priority asc, created_at asc, id asc
    for update
  loop
    if coalesce(p_score, 0) < r.min_score then
      continue;
    end if;
    if r.source_match is not null and (norm_source = '' or norm_source <> lower(btrim(r.source_match))) then
      continue;
    end if;
    if (r.strategy = 'territory' or r.territory is not null)
      and (norm_territory = '' or norm_territory <> lower(btrim(coalesce(r.territory, '')))) then
      continue;
    end if;

    picked := private.pick_next_lead_assignee(r, p_exclude_owner);
    if picked is not null then
      update public.lead_assignment_rules
      set last_assigned_user_id = picked
      where org_id = p_org_id and id = r.id;

      chosen_owner := picked;
      chosen_rule_id := r.id;
      chosen_strategy := r.strategy;
      return;
    end if;
  end loop;
end;
$$;
revoke all on function private.match_and_assign_lead(uuid, text, text, integer, uuid) from public, anon, authenticated, service_role;

create function private.apply_deal_lead_rules()
returns trigger language plpgsql security definer set search_path = '' as $$
declare
  auto_enabled boolean := true;
  matched record;
  custom_ts text;
begin
  new.territory := nullif(btrim(coalesce(new.territory, '')), '');

  if tg_op = 'UPDATE' and pg_catalog.current_setting('crm.score_refresh_only', true) = new.id::text then
    return new;
  end if;

  if current_user = 'authenticated' and tg_op = 'UPDATE' and new.owner is distinct from old.owner then
    if not private.is_org_member(new.org_id) or not ('deals:access' = any(public.my_permissions(new.org_id))) then
      raise exception 'Deals access required' using errcode = '42501';
    end if;
    if old.owner is not null and old.owner <> (select auth.uid()) and not private.is_org_staff(new.org_id) then
      raise exception 'Only workspace owners and admins may reassign another member''s lead' using errcode = '42501';
    end if;
    if new.owner is not null
      and coalesce(pg_catalog.current_setting('crm.assign_reason', true), '') = ''
      and not private.lead_assignee_eligible(new.org_id, new.owner) then
      raise exception 'Assignee must be a workspace member with Deals access' using errcode = '23514';
    end if;
  end if;

  new.lead_score := private.compute_deal_score(
    new.org_id,
    case when tg_op = 'UPDATE' then new.id else null end,
    new.source,
    new.value_satang
  );

  if tg_op = 'INSERT' and new.owner is null and new.stage not in ('won', 'lost') then
    select s.auto_assign_enabled into auto_enabled
    from public.lead_routing_settings s
    where s.org_id = new.org_id;

    if coalesce(auto_enabled, true) then
      select * into matched
      from private.match_and_assign_lead(new.org_id, new.source, new.territory, new.lead_score, null);
      if matched.chosen_owner is not null then
        new.owner := matched.chosen_owner;
        perform pg_catalog.set_config(
          'crm.auto_assign_map',
          (
            coalesce(nullif(pg_catalog.current_setting('crm.auto_assign_map', true), ''), '{}')::jsonb
            || jsonb_build_object(
              new.id::text,
              jsonb_build_object('reason', matched.chosen_strategy, 'ruleId', matched.chosen_rule_id)
            )
          )::text,
          true
        );
      end if;
    end if;
  end if;

  custom_ts := nullif(pg_catalog.current_setting('crm.assign_timestamp', true), '');
  if new.owner is null then
    new.owner_assigned_at := null;
  elsif tg_op = 'INSERT' then
    if current_user <> 'authenticated' and new.owner_assigned_at is not null then
      new.owner_assigned_at := new.owner_assigned_at;
    else
      new.owner_assigned_at := coalesce(custom_ts::timestamptz, now());
    end if;
  elsif new.owner is distinct from old.owner then
    new.owner_assigned_at := coalesce(custom_ts::timestamptz, now());
  elsif current_user <> 'authenticated' and new.owner_assigned_at is distinct from old.owner_assigned_at and new.owner_assigned_at is not null then
    new.owner_assigned_at := new.owner_assigned_at;
  else
    new.owner_assigned_at := coalesce(old.owner_assigned_at, old.created_at, now());
  end if;

  return new;
end;
$$;
revoke all on function private.apply_deal_lead_rules() from public, anon, authenticated, service_role;

create trigger apply_deal_lead_rules
  before insert or update on public.deals
  for each row execute function private.apply_deal_lead_rules();

create function private.record_deal_assignment_history()
returns trigger language plpgsql security definer set search_path = '' as $$
declare
  auto_map jsonb := coalesce(nullif(pg_catalog.current_setting('crm.auto_assign_map', true), ''), '{}')::jsonb;
  auto_entry jsonb;
  explicit_reason text := nullif(pg_catalog.current_setting('crm.assign_reason', true), '');
  explicit_rule text := nullif(pg_catalog.current_setting('crm.assign_rule_id', true), '');
  custom_ts text := nullif(pg_catalog.current_setting('crm.assign_timestamp', true), '');
  resolved_reason text := 'manual';
  resolved_rule uuid := null;
  prev_owner uuid := null;
begin
  if tg_op = 'INSERT' and new.owner is null then
    return null;
  end if;
  if tg_op = 'UPDATE' and new.owner is not distinct from old.owner then
    return null;
  end if;
  if tg_op = 'UPDATE' then
    prev_owner := old.owner;
  end if;

  auto_entry := auto_map -> (new.id::text);
  if auto_entry is not null then
    resolved_reason := coalesce(auto_entry->>'reason', 'manual');
    resolved_rule := nullif(coalesce(auto_entry->>'ruleId', ''), '')::uuid;
    perform pg_catalog.set_config('crm.auto_assign_map', (auto_map - (new.id::text))::text, true);
  elsif explicit_reason is not null then
    resolved_reason := explicit_reason;
    if explicit_rule is not null then
      resolved_rule := explicit_rule::uuid;
    end if;
  elsif tg_op = 'INSERT' and (select auth.uid()) is null and new.source = 'Web form' then
    resolved_reason := 'web_form';
  end if;

  insert into public.lead_assignment_history (
    org_id, deal_id, previous_owner, new_owner, reason, rule_id, actor_id, lead_score, created_at
  ) values (
    new.org_id,
    new.id,
    prev_owner,
    new.owner,
    resolved_reason,
    resolved_rule,
    (select auth.uid()),
    new.lead_score,
    coalesce(custom_ts::timestamptz, clock_timestamp())
  );

  return null;
end;
$$;
revoke all on function private.record_deal_assignment_history() from public, anon, authenticated, service_role;

create trigger record_deal_assignment_history
  after insert or update of owner on public.deals
  for each row execute function private.record_deal_assignment_history();

create function private.sync_activity_lead_score()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if tg_op in ('UPDATE', 'DELETE') and old.deal_id is not null then
    perform private.refresh_deal_lead_score(old.org_id, old.deal_id);
  end if;
  if tg_op in ('INSERT', 'UPDATE') and new.deal_id is not null
    and (tg_op = 'INSERT' or new.deal_id is distinct from old.deal_id or new.type is distinct from old.type) then
    perform private.refresh_deal_lead_score(new.org_id, new.deal_id);
  end if;
  return null;
end;
$$;
revoke all on function private.sync_activity_lead_score() from public, anon, authenticated, service_role;

create trigger sync_activity_lead_score
  after insert or update or delete on public.activities
  for each row execute function private.sync_activity_lead_score();

-- Admin RPCs for scoring rules, assignment rules, routing settings, and manual/auto/inactivity assignment.

create function public.save_lead_scoring_rule(
  p_org_id uuid,
  p_rule_id uuid default null,
  p_name text default null,
  p_factor text default null,
  p_source_match text default null,
  p_activity_type public.activity_type default null,
  p_min_activities integer default null,
  p_min_value_satang bigint default null,
  p_max_value_satang bigint default null,
  p_points integer default null,
  p_active boolean default true
)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  clean_name text := btrim(coalesce(p_name, ''));
  clean_source text := nullif(btrim(coalesce(p_source_match, '')), '');
  saved_id uuid;
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may manage lead rules' using errcode = '42501';
  end if;
  if length(clean_name) not between 1 and 120
    or p_factor is null or p_factor not in ('source', 'activity', 'deal_size')
    or p_points is null or p_points = 0 or p_points not between -100 and 500
    or p_active is null then
    raise exception 'Valid lead scoring rule required' using errcode = '23514';
  end if;

  if p_factor = 'source' then
    if clean_source is null or length(clean_source) > 80 then
      raise exception 'Source match of 1 to 80 characters required' using errcode = '23514';
    end if;
    p_activity_type := null;
    p_min_activities := null;
    p_min_value_satang := null;
    p_max_value_satang := null;
  elsif p_factor = 'activity' then
    if p_min_activities is null or p_min_activities not between 1 and 100 then
      raise exception 'Minimum activity count between 1 and 100 required' using errcode = '23514';
    end if;
    clean_source := null;
    p_min_value_satang := null;
    p_max_value_satang := null;
  else
    if p_min_value_satang is null or p_min_value_satang < 0
      or (p_max_value_satang is not null and p_max_value_satang < p_min_value_satang) then
      raise exception 'Valid deal size range required' using errcode = '23514';
    end if;
    clean_source := null;
    p_activity_type := null;
    p_min_activities := null;
  end if;

  if p_rule_id is null then
    insert into public.lead_scoring_rules (
      org_id, name, factor, source_match, activity_type, min_activities, min_value_satang, max_value_satang, points, active
    ) values (
      p_org_id, clean_name, p_factor, clean_source, p_activity_type, p_min_activities, p_min_value_satang, p_max_value_satang, p_points, p_active
    ) returning id into saved_id;
  else
    update public.lead_scoring_rules
    set name = clean_name,
        factor = p_factor,
        source_match = clean_source,
        activity_type = p_activity_type,
        min_activities = p_min_activities,
        min_value_satang = p_min_value_satang,
        max_value_satang = p_max_value_satang,
        points = p_points,
        active = p_active
    where org_id = p_org_id and id = p_rule_id
    returning id into saved_id;
    if saved_id is null then
      raise exception 'Scoring rule not found' using errcode = 'P0002';
    end if;
  end if;

  perform private.refresh_org_lead_scores(p_org_id);
  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    (select auth.uid()),
    'lead_scoring_rule',
    saved_id,
    case when p_rule_id is null then 'created' else 'updated' end,
    'Saved lead scoring rule "' || clean_name || '"',
    jsonb_build_object('factor', p_factor, 'points', p_points, 'active', p_active)
  );
  return saved_id;
end;
$$;
revoke all on function public.save_lead_scoring_rule(uuid, uuid, text, text, text, public.activity_type, integer, bigint, bigint, integer, boolean) from public, anon, service_role;
grant execute on function public.save_lead_scoring_rule(uuid, uuid, text, text, text, public.activity_type, integer, bigint, bigint, integer, boolean) to authenticated;

create function public.set_lead_scoring_rule_active(p_org_id uuid, p_rule_id uuid, p_active boolean)
returns void language plpgsql security definer set search_path = '' as $$
declare
  rule_name text;
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may manage lead rules' using errcode = '42501';
  end if;
  if p_rule_id is null or p_active is null then
    raise exception 'Valid rule status required' using errcode = '23514';
  end if;
  update public.lead_scoring_rules
  set active = p_active
  where org_id = p_org_id and id = p_rule_id
  returning name into rule_name;
  if rule_name is null then
    raise exception 'Scoring rule not found' using errcode = 'P0002';
  end if;
  perform private.refresh_org_lead_scores(p_org_id);
  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (p_org_id, (select auth.uid()), 'lead_scoring_rule', p_rule_id, 'status_changed', 'Updated scoring rule "' || rule_name || '"', jsonb_build_object('active', p_active));
end;
$$;
revoke all on function public.set_lead_scoring_rule_active(uuid, uuid, boolean) from public, anon, service_role;
grant execute on function public.set_lead_scoring_rule_active(uuid, uuid, boolean) to authenticated;

create function public.delete_lead_scoring_rule(p_org_id uuid, p_rule_id uuid)
returns void language plpgsql security definer set search_path = '' as $$
declare
  rule_name text;
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may manage lead rules' using errcode = '42501';
  end if;
  delete from public.lead_scoring_rules
  where org_id = p_org_id and id = p_rule_id
  returning name into rule_name;
  if rule_name is null then
    raise exception 'Scoring rule not found' using errcode = 'P0002';
  end if;
  perform private.refresh_org_lead_scores(p_org_id);
  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary)
  values (p_org_id, (select auth.uid()), 'lead_scoring_rule', p_rule_id, 'deleted', 'Deleted scoring rule "' || rule_name || '"');
end;
$$;
revoke all on function public.delete_lead_scoring_rule(uuid, uuid) from public, anon, service_role;
grant execute on function public.delete_lead_scoring_rule(uuid, uuid) to authenticated;

create function public.save_lead_assignment_rule(
  p_org_id uuid,
  p_rule_id uuid default null,
  p_name text default null,
  p_strategy text default null,
  p_priority integer default 100,
  p_territory text default null,
  p_source_match text default null,
  p_min_score integer default 0,
  p_department_id uuid default null,
  p_assignee_ids uuid[] default '{}',
  p_active boolean default true
)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  clean_name text := btrim(coalesce(p_name, ''));
  clean_territory text := nullif(btrim(coalesce(p_territory, '')), '');
  clean_source text := nullif(btrim(coalesce(p_source_match, '')), '');
  clean_assignees uuid[] := '{}';
  candidate uuid;
  saved_id uuid;
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may manage lead rules' using errcode = '42501';
  end if;
  if length(clean_name) not between 1 and 120
    or p_strategy is null or p_strategy not in ('round_robin', 'team', 'territory')
    or p_priority is null or p_priority not between 1 and 1000
    or p_min_score is null or p_min_score not between 0 and 1000
    or p_active is null then
    raise exception 'Valid lead assignment rule required' using errcode = '23514';
  end if;
  if clean_territory is not null and length(clean_territory) > 80 then
    raise exception 'Territory must be 1 to 80 characters' using errcode = '23514';
  end if;
  if clean_source is not null and length(clean_source) > 80 then
    raise exception 'Source match must be 1 to 80 characters' using errcode = '23514';
  end if;

  if p_assignee_ids is not null then
    foreach candidate in array p_assignee_ids loop
      if candidate is null or not private.lead_assignee_eligible(p_org_id, candidate) then
        raise exception 'Every assignee must be a workspace member with Deals access' using errcode = '23514';
      end if;
      if not (candidate = any(clean_assignees)) then
        clean_assignees := array_append(clean_assignees, candidate);
      end if;
    end loop;
  end if;
  if cardinality(clean_assignees) > 50 then
    raise exception 'At most 50 assignees per rule' using errcode = '23514';
  end if;

  if p_strategy = 'territory' then
    if clean_territory is null or cardinality(clean_assignees) < 1 then
      raise exception 'Territory rule requires a territory and at least one assignee' using errcode = '23514';
    end if;
    p_department_id := null;
  elsif p_strategy = 'round_robin' then
    if cardinality(clean_assignees) < 1 then
      raise exception 'Round-robin rule requires at least one assignee' using errcode = '23514';
    end if;
    p_department_id := null;
  else
    if p_department_id is not null and not exists (
      select 1 from public.org_departments where org_id = p_org_id and id = p_department_id
    ) then
      raise exception 'Department not found in workspace' using errcode = '23514';
    end if;
    if p_department_id is null and cardinality(clean_assignees) < 1 then
      raise exception 'Team rule requires a department or at least one assignee' using errcode = '23514';
    end if;
  end if;

  if p_rule_id is null then
    insert into public.lead_assignment_rules (
      org_id, name, strategy, priority, territory, source_match, min_score, department_id, assignee_ids, active
    ) values (
      p_org_id, clean_name, p_strategy, p_priority, clean_territory, clean_source, p_min_score, p_department_id, clean_assignees, p_active
    ) returning id into saved_id;
  else
    update public.lead_assignment_rules
    set name = clean_name,
        strategy = p_strategy,
        priority = p_priority,
        territory = clean_territory,
        source_match = clean_source,
        min_score = p_min_score,
        department_id = p_department_id,
        assignee_ids = clean_assignees,
        active = p_active
    where org_id = p_org_id and id = p_rule_id
    returning id into saved_id;
    if saved_id is null then
      raise exception 'Assignment rule not found' using errcode = 'P0002';
    end if;
  end if;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    (select auth.uid()),
    'lead_assignment_rule',
    saved_id,
    case when p_rule_id is null then 'created' else 'updated' end,
    'Saved lead assignment rule "' || clean_name || '"',
    jsonb_build_object('strategy', p_strategy, 'priority', p_priority, 'active', p_active)
  );
  return saved_id;
end;
$$;
revoke all on function public.save_lead_assignment_rule(uuid, uuid, text, text, integer, text, text, integer, uuid, uuid[], boolean) from public, anon, service_role;
grant execute on function public.save_lead_assignment_rule(uuid, uuid, text, text, integer, text, text, integer, uuid, uuid[], boolean) to authenticated;

create function public.set_lead_assignment_rule_active(p_org_id uuid, p_rule_id uuid, p_active boolean)
returns void language plpgsql security definer set search_path = '' as $$
declare
  rule_name text;
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may manage lead rules' using errcode = '42501';
  end if;
  if p_rule_id is null or p_active is null then
    raise exception 'Valid rule status required' using errcode = '23514';
  end if;
  update public.lead_assignment_rules
  set active = p_active
  where org_id = p_org_id and id = p_rule_id
  returning name into rule_name;
  if rule_name is null then
    raise exception 'Assignment rule not found' using errcode = 'P0002';
  end if;
  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (p_org_id, (select auth.uid()), 'lead_assignment_rule', p_rule_id, 'status_changed', 'Updated assignment rule "' || rule_name || '"', jsonb_build_object('active', p_active));
end;
$$;
revoke all on function public.set_lead_assignment_rule_active(uuid, uuid, boolean) from public, anon, service_role;
grant execute on function public.set_lead_assignment_rule_active(uuid, uuid, boolean) to authenticated;

create function public.delete_lead_assignment_rule(p_org_id uuid, p_rule_id uuid)
returns void language plpgsql security definer set search_path = '' as $$
declare
  rule_name text;
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may manage lead rules' using errcode = '42501';
  end if;
  delete from public.lead_assignment_rules
  where org_id = p_org_id and id = p_rule_id
  returning name into rule_name;
  if rule_name is null then
    raise exception 'Assignment rule not found' using errcode = 'P0002';
  end if;
  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary)
  values (p_org_id, (select auth.uid()), 'lead_assignment_rule', p_rule_id, 'deleted', 'Deleted assignment rule "' || rule_name || '"');
end;
$$;
revoke all on function public.delete_lead_assignment_rule(uuid, uuid) from public, anon, service_role;
grant execute on function public.delete_lead_assignment_rule(uuid, uuid) to authenticated;

create function public.save_lead_routing_settings(
  p_org_id uuid,
  p_auto_assign_enabled boolean,
  p_inactivity_enabled boolean,
  p_inactivity_days integer
)
returns void language plpgsql security definer set search_path = '' as $$
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may manage lead rules' using errcode = '42501';
  end if;
  if p_auto_assign_enabled is null or p_inactivity_enabled is null
    or p_inactivity_days is null or p_inactivity_days not between 1 and 365 then
    raise exception 'Inactivity window must be between 1 and 365 days' using errcode = '23514';
  end if;

  insert into public.lead_routing_settings (
    org_id, auto_assign_enabled, inactivity_enabled, inactivity_days
  ) values (
    p_org_id, p_auto_assign_enabled, p_inactivity_enabled, p_inactivity_days
  )
  on conflict (org_id) do update
  set auto_assign_enabled = excluded.auto_assign_enabled,
      inactivity_enabled = excluded.inactivity_enabled,
      inactivity_days = excluded.inactivity_days;

  insert into public.audit_log (org_id, actor_id, entity, action, summary, meta)
  values (
    p_org_id,
    (select auth.uid()),
    'lead_routing_settings',
    'updated',
    'Updated lead routing settings',
    jsonb_build_object(
      'autoAssignEnabled', p_auto_assign_enabled,
      'inactivityEnabled', p_inactivity_enabled,
      'inactivityDays', p_inactivity_days
    )
  );
end;
$$;
revoke all on function public.save_lead_routing_settings(uuid, boolean, boolean, integer) from public, anon, service_role;
grant execute on function public.save_lead_routing_settings(uuid, boolean, boolean, integer) to authenticated;

create function public.update_deal_territory(p_org_id uuid, p_deal_id uuid, p_territory text)
returns void language plpgsql security definer set search_path = '' as $$
declare
  clean_territory text := nullif(btrim(coalesce(p_territory, '')), '');
  found_id uuid;
begin
  if not private.is_org_member(p_org_id) or not ('deals:access' = any(public.my_permissions(p_org_id))) then
    raise exception 'Deals access required' using errcode = '42501';
  end if;
  if clean_territory is not null and length(clean_territory) > 80 then
    raise exception 'Territory must be at most 80 characters' using errcode = '23514';
  end if;
  update public.deals
  set territory = clean_territory
  where org_id = p_org_id and id = p_deal_id
  returning id into found_id;
  if found_id is null then
    raise exception 'Deal not found' using errcode = 'P0002';
  end if;
end;
$$;
revoke all on function public.update_deal_territory(uuid, uuid, text) from public, anon, service_role;
grant execute on function public.update_deal_territory(uuid, uuid, text) to authenticated;

create function public.assign_deal_owner(
  p_org_id uuid,
  p_deal_id uuid,
  p_owner_id uuid default null,
  p_auto boolean default false
)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  d public.deals;
  matched record;
  next_owner uuid := p_owner_id;
  assign_reason text := 'manual';
  assign_rule uuid := null;
begin
  if not private.is_org_member(p_org_id) or not ('deals:access' = any(public.my_permissions(p_org_id))) then
    raise exception 'Deals access required' using errcode = '42501';
  end if;
  if p_deal_id is null or p_auto is null then
    raise exception 'Valid deal assignment required' using errcode = '23514';
  end if;

  select * into d from public.deals where org_id = p_org_id and id = p_deal_id for update;
  if not found then
    raise exception 'Deal not found' using errcode = 'P0002';
  end if;

  if d.owner is not null and d.owner <> (select auth.uid()) and not private.is_org_staff(p_org_id) then
    raise exception 'Only workspace owners and admins may reassign another member''s lead' using errcode = '42501';
  end if;

  if p_auto then
    select * into matched
    from private.match_and_assign_lead(
      d.org_id,
      d.source,
      d.territory,
      private.compute_deal_score(d.org_id, d.id, d.source, d.value_satang),
      null
    );
    if matched.chosen_owner is null then
      raise exception 'No active assignment rule matched this lead' using errcode = '23514';
    end if;
    next_owner := matched.chosen_owner;
    assign_reason := matched.chosen_strategy;
    assign_rule := matched.chosen_rule_id;
  elsif next_owner is not null and not private.lead_assignee_eligible(p_org_id, next_owner) then
    raise exception 'Assignee must be a workspace member with Deals access' using errcode = '23514';
  end if;

  if d.owner is distinct from next_owner then
    perform pg_catalog.set_config('crm.assign_reason', assign_reason, true);
    perform pg_catalog.set_config('crm.assign_rule_id', coalesce(assign_rule::text, ''), true);
    update public.deals set owner = next_owner where org_id = p_org_id and id = p_deal_id;
    perform pg_catalog.set_config('crm.assign_reason', '', true);
    perform pg_catalog.set_config('crm.assign_rule_id', '', true);

    insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      (select auth.uid()),
      'deal',
      p_deal_id,
      'owner_assigned',
      'Updated lead owner for "' || d.title || '"',
      jsonb_build_object('previousOwner', d.owner, 'newOwner', next_owner, 'reason', assign_reason, 'ruleId', assign_rule)
    );
  end if;

  return next_owner;
end;
$$;
revoke all on function public.assign_deal_owner(uuid, uuid, uuid, boolean) from public, anon, service_role;
grant execute on function public.assign_deal_owner(uuid, uuid, uuid, boolean) to authenticated;

-- Internal helper: scans one workspace for open deals whose owner has been inactive for >= inactivity_days.
create function private.reassign_org_inactive_leads(p_org_id uuid, p_now timestamptz)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  cfg public.lead_routing_settings;
  d public.deals;
  last_act timestamptz;
  last_note timestamptz;
  last_touch timestamptz;
  cutoff interval;
  matched record;
  scanned_count integer := 0;
  reassigned_count integer := 0;
  reassigned_ids uuid[] := '{}';
begin
  select * into cfg from public.lead_routing_settings where org_id = p_org_id;
  if not found or not cfg.inactivity_enabled then
    return jsonb_build_object('scanned', 0, 'reassigned', 0, 'dealIds', '[]'::jsonb);
  end if;

  cutoff := make_interval(days => cfg.inactivity_days);

  for d in
    select *
    from public.deals
    where org_id = p_org_id
      and stage not in ('won', 'lost')
      and owner is not null
    order by coalesce(owner_assigned_at, created_at) asc, id asc
    for update skip locked
  loop
    scanned_count := scanned_count + 1;

    select max(greatest(a.created_at, coalesce(a.completed_at, a.created_at)))
    into last_act
    from public.activities a
    where a.org_id = p_org_id
      and a.deal_id = d.id
      and (a.owner = d.owner or a.created_at >= coalesce(d.owner_assigned_at, d.created_at));

    select max(n.created_at)
    into last_note
    from public.record_notes n
    where n.org_id = p_org_id
      and n.record_type = 'deal'
      and n.record_id = d.id
      and n.author = d.owner;

    last_touch := greatest(
      coalesce(d.owner_assigned_at, d.created_at),
      coalesce(last_act, '-infinity'::timestamptz),
      coalesce(last_note, '-infinity'::timestamptz)
    );

    if p_now - last_touch < cutoff then
      continue;
    end if;

    select * into matched
    from private.match_and_assign_lead(
      d.org_id,
      d.source,
      d.territory,
      private.compute_deal_score(d.org_id, d.id, d.source, d.value_satang),
      d.owner
    );

    if matched.chosen_owner is not null and matched.chosen_owner <> d.owner then
      perform pg_catalog.set_config('crm.assign_reason', 'inactivity', true);
      perform pg_catalog.set_config('crm.assign_rule_id', matched.chosen_rule_id::text, true);
      perform pg_catalog.set_config('crm.assign_timestamp', p_now::text, true);
      update public.deals set owner = matched.chosen_owner where org_id = p_org_id and id = d.id;
      perform pg_catalog.set_config('crm.assign_reason', '', true);
      perform pg_catalog.set_config('crm.assign_rule_id', '', true);
      perform pg_catalog.set_config('crm.assign_timestamp', '', true);

      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
      values (
        p_org_id,
        (select auth.uid()),
        'deal',
        d.id,
        'lead_reassigned_inactive',
        'Reassigned inactive lead "' || d.title || '"',
        jsonb_build_object(
          'previousOwner', d.owner,
          'newOwner', matched.chosen_owner,
          'ruleId', matched.chosen_rule_id,
          'inactivityDays', cfg.inactivity_days
        )
      );

      reassigned_count := reassigned_count + 1;
      reassigned_ids := array_append(reassigned_ids, d.id);
    end if;
  end loop;

  return jsonb_build_object(
    'scanned', scanned_count,
    'reassigned', reassigned_count,
    'dealIds', to_jsonb(reassigned_ids)
  );
end;
$$;
revoke all on function private.reassign_org_inactive_leads(uuid, timestamptz) from public, anon, authenticated, service_role;

create function public.reassign_inactive_leads(p_org_id uuid, p_now timestamptz default clock_timestamp())
returns jsonb language plpgsql security definer set search_path = '' as $$
begin
  if not private.lead_rules_admin_allowed(p_org_id) then
    raise exception 'Only workspace owners and admins may run inactivity reassignment' using errcode = '42501';
  end if;
  return private.reassign_org_inactive_leads(p_org_id, coalesce(p_now, clock_timestamp()));
end;
$$;
revoke all on function public.reassign_inactive_leads(uuid, timestamptz) from public, anon, service_role;
grant execute on function public.reassign_inactive_leads(uuid, timestamptz) to authenticated;

create function public.reassign_inactive_leads_all(p_now timestamptz default clock_timestamp())
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  effective_now timestamptz := coalesce(p_now, clock_timestamp());
  s record;
  res jsonb;
  orgs_scanned integer := 0;
  leads_scanned integer := 0;
  leads_reassigned integer := 0;
begin
  for s in
    select org_id from public.lead_routing_settings where inactivity_enabled order by org_id
  loop
    orgs_scanned := orgs_scanned + 1;
    res := private.reassign_org_inactive_leads(s.org_id, effective_now);
    leads_scanned := leads_scanned + coalesce((res->>'scanned')::integer, 0);
    leads_reassigned := leads_reassigned + coalesce((res->>'reassigned')::integer, 0);
  end loop;

  return jsonb_build_object(
    'orgsScanned', orgs_scanned,
    'scanned', leads_scanned,
    'reassigned', leads_reassigned
  );
end;
$$;
revoke all on function public.reassign_inactive_leads_all(timestamptz) from public, anon, authenticated;
grant execute on function public.reassign_inactive_leads_all(timestamptz) to service_role;

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required) values
  ('deals', 'territory', 'internal', 'unverified', true),
  ('deals', 'lead_score', 'internal', 'unverified', true),
  ('deals', 'owner_assigned_at', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'id', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'org_id', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'name', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'factor', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'source_match', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'activity_type', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'min_activities', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'min_value_satang', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'max_value_satang', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'points', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'active', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'created_at', 'internal', 'unverified', true),
  ('lead_scoring_rules', 'updated_at', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'id', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'org_id', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'name', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'strategy', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'priority', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'territory', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'source_match', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'min_score', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'department_id', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'assignee_ids', 'personal', 'unverified', true),
  ('lead_assignment_rules', 'last_assigned_user_id', 'personal', 'unverified', true),
  ('lead_assignment_rules', 'active', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'created_at', 'internal', 'unverified', true),
  ('lead_assignment_rules', 'updated_at', 'internal', 'unverified', true),
  ('lead_routing_settings', 'org_id', 'internal', 'unverified', true),
  ('lead_routing_settings', 'auto_assign_enabled', 'internal', 'unverified', true),
  ('lead_routing_settings', 'inactivity_enabled', 'internal', 'unverified', true),
  ('lead_routing_settings', 'inactivity_days', 'internal', 'unverified', true),
  ('lead_routing_settings', 'updated_at', 'internal', 'unverified', true),
  ('lead_assignment_history', 'id', 'internal', 'unverified', true),
  ('lead_assignment_history', 'org_id', 'internal', 'unverified', true),
  ('lead_assignment_history', 'deal_id', 'internal', 'unverified', true),
  ('lead_assignment_history', 'previous_owner', 'personal', 'unverified', true),
  ('lead_assignment_history', 'new_owner', 'personal', 'unverified', true),
  ('lead_assignment_history', 'reason', 'internal', 'unverified', true),
  ('lead_assignment_history', 'rule_id', 'internal', 'unverified', true),
  ('lead_assignment_history', 'actor_id', 'personal', 'unverified', true),
  ('lead_assignment_history', 'lead_score', 'internal', 'unverified', true),
  ('lead_assignment_history', 'created_at', 'internal', 'unverified', true);

commit;
