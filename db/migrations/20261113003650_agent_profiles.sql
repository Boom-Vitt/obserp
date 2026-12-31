-- Per-member AI agent profiles, monthly budgets in satang and human approvals (#365).
-- Nothing an agent produces takes effect until an authorized person approves it.

create table public.agent_profiles (
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  autonomy_level text not null default 'read_only_auto'
    check (autonomy_level in ('suggest', 'draft', 'read_only_auto', 'write_with_approval', 'full_auto_within_budget')),
  granted_tools text[] not null default '{}'
    check (cardinality(granted_tools) <= 64),
  standing_instructions text not null default ''
    check (length(standing_instructions) <= 4000 and position(chr(0) in standing_instructions) = 0),
  monthly_budget_satang bigint not null default 0
    check (monthly_budget_satang >= 0 and monthly_budget_satang <= 9007199254740991),
  updated_by_id uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (org_id, user_id),
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create index agent_profiles_user_id_fk_idx on public.agent_profiles (user_id);
create index agent_profiles_updated_by_id_fk_idx on public.agent_profiles (updated_by_id);

create table public.agent_approvals (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  conversation_id uuid references public.agent_conversations(id) on delete set null,
  kind text not null check (kind in ('draft', 'action')),
  tool_name text not null check (length(btrim(tool_name)) between 1 and 80 and tool_name ~ '^[a-z][a-z0-9_]{1,63}$'),
  title text not null check (length(btrim(title)) between 1 and 200 and position(chr(0) in title) = 0),
  payload jsonb not null default '{}'::jsonb
    check (jsonb_typeof(payload) = 'object' and octet_length(payload::text) <= 64000),
  estimated_cost_satang bigint not null default 0
    check (estimated_cost_satang >= 0 and estimated_cost_satang <= 9007199254740991),
  budget_month date not null default date_trunc('month', timezone('Asia/Bangkok', now()))::date
    check (isfinite(budget_month) and extract(day from budget_month) = 1),
  autonomy_snapshot text not null
    check (autonomy_snapshot in ('suggest', 'draft', 'read_only_auto', 'write_with_approval', 'full_auto_within_budget')),
  status text not null default 'pending'
    check (status in ('pending', 'approved', 'rejected')),
  decided_by_id uuid references auth.users(id) on delete set null,
  decided_at timestamptz,
  decision_note text
    check (decision_note is null or (length(btrim(decision_note)) between 1 and 1000 and position(chr(0) in decision_note) = 0)),
  created_at timestamptz not null default now(),
  check (
    (status = 'pending' and decided_at is null and decided_by_id is null)
    or (status in ('approved', 'rejected') and decided_at is not null)
  ),
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create index agent_approvals_org_user_month_idx on public.agent_approvals (org_id, user_id, budget_month, created_at desc);
create index agent_approvals_org_status_idx on public.agent_approvals (org_id, status, created_at desc);
create index agent_approvals_user_id_fk_idx on public.agent_approvals (user_id);
create index agent_approvals_conversation_id_fk_idx on public.agent_approvals (conversation_id);
create index agent_approvals_decided_by_id_fk_idx on public.agent_approvals (decided_by_id);

alter table public.agent_profiles enable row level security;
alter table public.agent_profiles force row level security;
alter table public.agent_approvals enable row level security;
alter table public.agent_approvals force row level security;

revoke all on public.agent_profiles, public.agent_approvals from public, anon, authenticated, service_role;
grant select on public.agent_profiles, public.agent_approvals to authenticated;

create policy agent_profiles_read on public.agent_profiles
  for select to authenticated
  using (private.is_org_member(org_id) and (user_id = (select auth.uid()) or private.is_org_staff(org_id)));

create policy agent_approvals_read on public.agent_approvals
  for select to authenticated
  using (private.is_org_member(org_id) and (user_id = (select auth.uid()) or private.is_org_staff(org_id)));

-- Staff (owner/admin) configure any workspace member's profile; members may edit only their own standing instructions.
create function public.upsert_agent_profile(
  p_org_id uuid,
  p_user_id uuid,
  p_autonomy_level text,
  p_granted_tools text[],
  p_standing_instructions text,
  p_monthly_budget_satang bigint
)
returns public.agent_profiles
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := auth.uid();
  v_is_staff boolean;
  v_tools text[];
  v_instructions text := coalesce(btrim(p_standing_instructions), '');
  v_existing public.agent_profiles;
  v_saved public.agent_profiles;
begin
  if v_actor is null or p_org_id is null or p_user_id is null then
    raise exception 'Invalid agent profile request' using errcode = '22023';
  end if;
  if not private.is_org_member(p_org_id) then
    raise exception 'Workspace access denied' using errcode = '42501';
  end if;
  if p_autonomy_level is null or p_autonomy_level not in ('suggest', 'draft', 'read_only_auto', 'write_with_approval', 'full_auto_within_budget') then
    raise exception 'Invalid autonomy level' using errcode = '22023';
  end if;
  if p_monthly_budget_satang is null or p_monthly_budget_satang < 0 or p_monthly_budget_satang > 9007199254740991 then
    raise exception 'Invalid monthly budget in satang' using errcode = '22023';
  end if;
  if length(v_instructions) > 4000 or position(chr(0) in v_instructions) > 0 then
    raise exception 'Standing instructions exceed bounds' using errcode = '22023';
  end if;
  if v_instructions ~* '(api[_ -]?key|password|secret|token|cookie|รหัสผ่าน|รหัสลับ)' then
    raise exception 'Do not store credentials in standing instructions' using errcode = '22023';
  end if;

  select coalesce(array_agg(distinct t order by t), '{}'::text[])
    into v_tools
    from unnest(coalesce(p_granted_tools, '{}'::text[])) t
    where t is not null and btrim(t) <> '';

  if cardinality(v_tools) > 64 or exists (
    select 1 from unnest(v_tools) t where t !~ '^[a-z][a-z0-9_]{1,63}$'
  ) then
    raise exception 'Invalid granted tool list' using errcode = '22023';
  end if;

  perform 1 from public.memberships where org_id = p_org_id and user_id = p_user_id for update;
  if not found then
    raise exception 'Member not found in this workspace' using errcode = 'P0002';
  end if;

  v_is_staff := private.is_org_staff(p_org_id);
  if not v_is_staff then
    if p_user_id <> v_actor or not ('assistant:access' = any(public.my_permissions(p_org_id))) then
      raise exception 'Only an owner or admin can manage another member''s agent profile' using errcode = '42501';
    end if;
    select * into v_existing from public.agent_profiles where org_id = p_org_id and user_id = v_actor;
    if found then
      if p_autonomy_level <> v_existing.autonomy_level
        or v_tools <> v_existing.granted_tools
        or p_monthly_budget_satang <> v_existing.monthly_budget_satang then
        raise exception 'Only an owner or admin can change autonomy, granted tools or budget' using errcode = '42501';
      end if;
    else
      if p_autonomy_level <> 'read_only_auto'
        or v_tools <> '{}'::text[]
        or p_monthly_budget_satang <> 0 then
        raise exception 'Only an owner or admin can change autonomy, granted tools or budget' using errcode = '42501';
      end if;
    end if;
  end if;

  insert into public.agent_profiles (
    org_id, user_id, autonomy_level, granted_tools, standing_instructions, monthly_budget_satang, updated_by_id, updated_at
  )
  values (
    p_org_id, p_user_id, p_autonomy_level, v_tools, v_instructions, p_monthly_budget_satang, v_actor, now()
  )
  on conflict (org_id, user_id) do update set
    autonomy_level = excluded.autonomy_level,
    granted_tools = excluded.granted_tools,
    standing_instructions = excluded.standing_instructions,
    monthly_budget_satang = excluded.monthly_budget_satang,
    updated_by_id = excluded.updated_by_id,
    updated_at = now()
  returning * into v_saved;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'agent_profile',
    p_user_id,
    'agent_profile_updated',
    'Updated AI agent profile (' || p_autonomy_level || ')',
    jsonb_build_object(
      'autonomy_level', p_autonomy_level,
      'monthly_budget_satang', p_monthly_budget_satang,
      'tool_count', cardinality(v_tools)
    )
  );

  return v_saved;
end;
$$;

revoke all on function public.upsert_agent_profile(uuid, uuid, text, text[], text, bigint) from public, anon, service_role;
grant execute on function public.upsert_agent_profile(uuid, uuid, text, text[], text, bigint) to authenticated;

-- Queues an agent-produced draft or proposed action. Status always starts as pending.
create function public.propose_agent_approval(
  p_org_id uuid,
  p_kind text,
  p_tool_name text,
  p_title text,
  p_payload jsonb,
  p_estimated_cost_satang bigint,
  p_conversation_id uuid default null
)
returns public.agent_approvals
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := auth.uid();
  v_profile public.agent_profiles;
  v_has_profile boolean := false;
  v_autonomy text := 'read_only_auto';
  v_budget bigint := 0;
  v_month date := date_trunc('month', timezone('Asia/Bangkok', now()))::date;
  v_reserved bigint := 0;
  v_clean_title text := btrim(coalesce(p_title, ''));
  v_clean_tool text := btrim(coalesce(p_tool_name, ''));
  v_created public.agent_approvals;
begin
  if v_actor is null or p_org_id is null then
    raise exception 'Invalid approval proposal' using errcode = '22023';
  end if;
  if not private.is_org_member(p_org_id) or not ('assistant:access' = any(public.my_permissions(p_org_id))) then
    raise exception 'Agent access denied' using errcode = '42501';
  end if;
  if p_kind is null or p_kind not in ('draft', 'action') then
    raise exception 'Invalid proposal kind' using errcode = '22023';
  end if;
  if length(v_clean_title) < 1 or length(v_clean_title) > 200 or position(chr(0) in v_clean_title) > 0 then
    raise exception 'Invalid proposal title' using errcode = '22023';
  end if;
  if v_clean_tool !~ '^[a-z][a-z0-9_]{1,63}$' then
    raise exception 'Invalid tool name' using errcode = '22023';
  end if;
  if p_payload is null or jsonb_typeof(p_payload) <> 'object' or octet_length(p_payload::text) > 64000 then
    raise exception 'Invalid proposal payload' using errcode = '22023';
  end if;
  if p_estimated_cost_satang is null or p_estimated_cost_satang < 0 or p_estimated_cost_satang > 9007199254740991 then
    raise exception 'Invalid estimated cost in satang' using errcode = '22023';
  end if;

  -- Serialize budget checks per workspace member.
  perform 1 from public.memberships where org_id = p_org_id and user_id = v_actor for update;
  if not found then
    raise exception 'Member not found in this workspace' using errcode = '42501';
  end if;

  if p_conversation_id is not null and not exists (
    select 1 from public.agent_conversations c
    where c.id = p_conversation_id and c.org_id = p_org_id and c.user_id = v_actor
  ) then
    raise exception 'Conversation not found' using errcode = 'P0002';
  end if;

  select * into v_profile from public.agent_profiles where org_id = p_org_id and user_id = v_actor;
  if found then
    v_has_profile := true;
    v_autonomy := v_profile.autonomy_level;
    v_budget := v_profile.monthly_budget_satang;
    if not (v_clean_tool = any(v_profile.granted_tools) or 'propose_agent_output' = any(v_profile.granted_tools)) then
      raise exception 'Tool is not granted in this member''s agent profile' using errcode = '42501';
    end if;
  end if;

  if v_autonomy = 'suggest' then
    raise exception 'Agent profile is set to suggest only; proposals are disabled' using errcode = '42501';
  end if;
  if v_autonomy in ('draft', 'read_only_auto') and (p_kind <> 'draft' or p_estimated_cost_satang > 0) then
    raise exception 'Autonomy level allows zero-cost drafts only' using errcode = '42501';
  end if;

  if p_estimated_cost_satang > 0 then
    select coalesce(sum(estimated_cost_satang), 0)
      into v_reserved
      from public.agent_approvals
      where org_id = p_org_id
        and user_id = v_actor
        and budget_month = v_month
        and status in ('pending', 'approved');

    if v_reserved > 9007199254740991 - p_estimated_cost_satang or v_reserved + p_estimated_cost_satang > v_budget then
      raise exception 'Agent proposal exceeds monthly budget' using errcode = '22023';
    end if;
  end if;

  insert into public.agent_approvals (
    org_id, user_id, conversation_id, kind, tool_name, title, payload,
    estimated_cost_satang, budget_month, autonomy_snapshot, status
  )
  values (
    p_org_id, v_actor, p_conversation_id, p_kind, v_clean_tool, v_clean_title, p_payload,
    p_estimated_cost_satang, v_month, v_autonomy, 'pending'
  )
  returning * into v_created;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'agent_approval',
    v_created.id,
    'agent_approval_proposed',
    'Queued AI agent ' || p_kind || ' for human approval',
    jsonb_build_object(
      'kind', p_kind,
      'tool_name', v_clean_tool,
      'estimated_cost_satang', p_estimated_cost_satang,
      'autonomy_snapshot', v_autonomy,
      'has_custom_profile', v_has_profile
    )
  );

  return v_created;
end;
$$;

revoke all on function public.propose_agent_approval(uuid, text, text, text, jsonb, bigint, uuid) from public, anon, service_role;
grant execute on function public.propose_agent_approval(uuid, text, text, text, jsonb, bigint, uuid) to authenticated;

-- Human review gate: approves or rejects a pending agent output, re-checking current budget.
create function public.decide_agent_approval(
  p_org_id uuid,
  p_approval_id uuid,
  p_decision text,
  p_note text default null
)
returns public.agent_approvals
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := auth.uid();
  v_is_staff boolean;
  v_row public.agent_approvals;
  v_updated public.agent_approvals;
  v_budget bigint := 0;
  v_approved bigint := 0;
  v_clean_note text := nullif(btrim(coalesce(p_note, '')), '');
begin
  if v_actor is null or p_org_id is null or p_approval_id is null then
    raise exception 'Invalid approval decision' using errcode = '22023';
  end if;
  if not private.is_org_member(p_org_id) then
    raise exception 'Workspace access denied' using errcode = '42501';
  end if;
  if p_decision is null or p_decision not in ('approved', 'rejected') then
    raise exception 'Decision must be approved or rejected' using errcode = '22023';
  end if;
  if v_clean_note is not null and (length(v_clean_note) > 1000 or position(chr(0) in v_clean_note) > 0) then
    raise exception 'Decision note exceeds bounds' using errcode = '22023';
  end if;

  select * into v_row
    from public.agent_approvals
    where id = p_approval_id and org_id = p_org_id
    for update;
  if not found then
    raise exception 'Approval request not found' using errcode = 'P0002';
  end if;
  if v_row.status <> 'pending' then
    raise exception 'Approval request has already been decided' using errcode = '22023';
  end if;

  perform 1 from public.memberships where org_id = p_org_id and user_id = v_row.user_id for update;
  v_is_staff := private.is_org_staff(p_org_id);

  if p_decision = 'rejected' then
    if not v_is_staff and (v_row.user_id <> v_actor or not ('assistant:access' = any(public.my_permissions(p_org_id)))) then
      raise exception 'Not authorized to reject this approval request' using errcode = '42501';
    end if;
  else
    if v_row.autonomy_snapshot = 'write_with_approval' and (v_row.kind = 'action' or v_row.estimated_cost_satang > 0) then
      if not v_is_staff then
        raise exception 'Workspace owner or admin approval is required' using errcode = '42501';
      end if;
    elsif not v_is_staff and (v_row.user_id <> v_actor or not ('assistant:access' = any(public.my_permissions(p_org_id)))) then
      raise exception 'Not authorized to approve this request' using errcode = '42501';
    end if;

    if v_row.estimated_cost_satang > 0 then
      select coalesce(monthly_budget_satang, 0)
        into v_budget
        from public.agent_profiles
        where org_id = p_org_id and user_id = v_row.user_id;
      if not found then
        v_budget := 0;
      end if;

      select coalesce(sum(estimated_cost_satang), 0)
        into v_approved
        from public.agent_approvals
        where org_id = p_org_id
          and user_id = v_row.user_id
          and budget_month = v_row.budget_month
          and status = 'approved';

      if v_approved > 9007199254740991 - v_row.estimated_cost_satang or v_approved + v_row.estimated_cost_satang > v_budget then
        raise exception 'Approving this item would exceed the member''s monthly budget' using errcode = '22023';
      end if;
    end if;
  end if;

  update public.agent_approvals
    set status = p_decision,
        decided_by_id = v_actor,
        decided_at = now(),
        decision_note = v_clean_note
    where id = v_row.id
    returning * into v_updated;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'agent_approval',
    v_row.id,
    'agent_approval_' || p_decision,
    'AI agent output ' || p_decision || ' by reviewer',
    jsonb_build_object(
      'target_user_id', v_row.user_id,
      'kind', v_row.kind,
      'tool_name', v_row.tool_name,
      'estimated_cost_satang', v_row.estimated_cost_satang,
      'decision', p_decision
    )
  );

  return v_updated;
end;
$$;

revoke all on function public.decide_agent_approval(uuid, uuid, text, text) from public, anon, service_role;
grant execute on function public.decide_agent_approval(uuid, uuid, text, text) to authenticated;

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required)
select c.relname, a.attname, 'personal', 'unverified', true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public'
  and c.relkind = 'r'
  and c.relname in ('agent_profiles', 'agent_approvals')
on conflict do nothing;
