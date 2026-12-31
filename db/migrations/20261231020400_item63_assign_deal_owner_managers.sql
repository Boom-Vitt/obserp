-- Item 63: assign_deal_owner is a definer command, so it bypasses the assigned-only rule of 20261231020300 unless it
-- checks the caller itself. Only a crm_manager, owner or admin placed at the deal's site assigns or reassigns a deal
-- (an unbound owner or admin is org-wide, as in private.erp_scope_allows; a deal without a site is in every placement).
-- Any other member may only take an unassigned deal for itself, and only through a role that may already update the
-- unassigned queue directly (private.crm_queue_org_ids: never telesale) at a site it works (private.crm_site_allowed).
-- No definer command sets the owner of a client or quote, and telesale_queue inserts stay under RLS, where the queue
-- item's contact must already be visible to the agent.

create function private.crm_assigner_allowed(p_org uuid, p_site text) returns boolean
language sql stable security definer set search_path = '' as $$
  select private.is_org_member(p_org) and exists (
    select from public.user_roles u
    left join public.staff_role_bindings b using (org_id, user_id, role_key)
    where u.org_id = p_org and u.user_id = (select auth.uid()) and u.role_key in ('crm_manager', 'owner', 'admin')
      and (b.role_key is null or b.active)
      and (p_site is null or (b.role_key is null and u.role_key in ('owner', 'admin')) or p_site = any (b.site_codes)));
$$;
revoke all on function private.crm_assigner_allowed(uuid, text) from public, anon, authenticated, service_role;

create or replace function public.assign_deal_owner(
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

  if not private.crm_assigner_allowed(p_org_id, d.site_code)
    and not (d.owner is null and not p_auto and next_owner = (select auth.uid())
      and p_org_id = any (private.crm_queue_org_ids('deals'))
      and private.crm_site_allowed(p_org_id, 'deals', d.site_code)) then
    raise exception 'Only a CRM manager, owner or admin at this site may assign a lead' using errcode = '42501';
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
