-- Item 63, owner decision on matrix line 53: a telesale reads and edits only the clients, deals and quotes assigned
-- to it (owner = the caller). The unassigned central queue (owner is null) stays visible to crm_manager, owner and
-- admin, who assign work, and to the other CRM roles as before (sales, contact_center, longstay_crm, marketing);
-- a member who also holds one of those roles keeps it through that role. Quote lines (quote_items_quote_visible) and
-- quote sections (document_sections_quote_visible) already follow their quote.
--
-- The assignee of a deal or quote may READ that work's client, for every role (a seller can see another seller's client
-- behind a deal assigned to them), and the agent of a telesale call-queue item may read its client while that client
-- is unassigned (a telesale needs the name and phone to call; a queue item still does not open another member's
-- client, as TestCRMOperatingSiteNative pins). Editing the client record stays with its own assignee plus the
-- managers, so the clients policy is split by command.
--
-- New work reaches a telesale only by assignment: a manager sets the owner, lead routing (assign_deal_owner,
-- private.match_and_assign_lead) runs as definer commands, and create_telesale_lead stamps the caller as owner. A
-- telesale can no longer claim an unassigned row by a direct update, because it cannot see it. obserpd applies the
-- same rule (erpwire Actor.HoldsModuleBeyond, commercial ownerScope and public.crm_assigned_client_ids in readOwned).
-- supabase/tests/telesale_assigned_only.sql and boombignose/internal/modules/commercial/ownership_test.go pin it.

-- Workspaces where the caller holds p_module:access through a role other than telesale (a live binding or none).
-- Once per statement, like private.module_action_org_ids.
create function private.crm_queue_org_ids(p_module text) returns uuid[]
language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(distinct o.org_id), '{}'::uuid[])
  from unnest(private.member_org_ids()) o(org_id)
    join public.user_roles ur on ur.org_id = o.org_id and ur.user_id = (select auth.uid()) and ur.role_key <> 'telesale'
    join public.roles r on r.key = ur.role_key and (r.org_id is null or r.org_id = o.org_id)
    join public.role_permissions rp on rp.role_key = ur.role_key and rp.permission_key = p_module || ':access'
    left join public.staff_role_bindings b on (b.org_id, b.user_id, b.role_key) = (ur.org_id, ur.user_id, ur.role_key)
  where b.role_key is null or b.active;
$$;
revoke all on function private.crm_queue_org_ids(text) from public, anon, service_role;
grant execute on function private.crm_queue_org_ids(text) to authenticated;

-- Clients behind the caller's own deals, quotes and call-queue items. Definer, because those tables' policies read
-- clients (deals_operating_site; telesale_queue through private.crm_contact_at_site).
create function private.crm_assigned_client_ids(p_org uuid default null) returns uuid[]
language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(distinct x.client_id), '{}'::uuid[]) from (
    select d.client_id from public.deals d where d.owner = (select auth.uid())
      and d.org_id = any (private.member_org_ids()) and (p_org is null or d.org_id = p_org)
    union all
    select q.client_id from public.quotes q where q.owner = (select auth.uid())
      and q.org_id = any (private.member_org_ids()) and (p_org is null or q.org_id = p_org)
    union all
    select ct.client_id from public.telesale_queue t join public.contacts ct on (ct.org_id, ct.id) = (t.org_id, t.contact_id)
      join public.clients c on (c.org_id, c.id) = (ct.org_id, ct.client_id) and c.owner is null
    where t.agent_id = (select auth.uid())
      and t.org_id = any (private.member_org_ids()) and (p_org is null or t.org_id = p_org)) x;
$$;
revoke all on function private.crm_assigned_client_ids(uuid) from public, anon, service_role;
grant execute on function private.crm_assigned_client_ids(uuid) to authenticated;

-- obserpd's read of the same list (internal/modules/commercial readOwned).
create function public.crm_assigned_client_ids(p_org_id uuid) returns uuid[]
language sql stable set search_path = '' as $$
  select private.crm_assigned_client_ids(p_org_id) where private.is_org_member(p_org_id);
$$;
revoke all on function public.crm_assigned_client_ids(uuid) from public, anon, service_role;
grant execute on function public.crm_assigned_client_ids(uuid) to authenticated;

do $$
declare
  spec record;
  owned text;
begin
  for spec in select * from (values ('clients', 'crm_row_owner', 'site_code', 'clients'),
      ('deals', 'crm_row_owner', 'site_code', 'deals'), ('quotes', 'quotes_row_owner', 'branch_code', 'quotes')) v(tbl, pol, site_col, module) loop
    owned := format($e$((owner is null and org_id = any ((select private.crm_queue_org_ids(%2$L))::uuid[]))
          or owner = (select auth.uid())
          or (org_id, coalesce(%1$I, '')) in (select p.org_id, p.site_code from private.crm_scope_pairs(%2$L) p)
          or (org_id, '*') in (select p.org_id, p.site_code from private.crm_scope_pairs(%2$L) p))$e$, spec.site_col, spec.module);
    if spec.tbl = 'clients' then
      execute 'drop policy crm_row_owner on public.clients';
      execute format('create policy crm_row_owner_read on public.clients as restrictive for select to authenticated using (%s or id = any ((select private.crm_assigned_client_ids())::uuid[]))', owned);
      execute format('create policy crm_row_owner_insert on public.clients as restrictive for insert to authenticated with check %s', owned);
      execute format('create policy crm_row_owner_update on public.clients as restrictive for update to authenticated using %s with check %s', owned, owned);
      execute format('create policy crm_row_owner_delete on public.clients as restrictive for delete to authenticated using %s', owned);
    else
      execute format('alter policy %I on public.%I using %s with check %s', spec.pol, spec.tbl, owned, owned);
    end if;
  end loop;
end $$;

-- 20261231006350's clients_operating_site gates the owner too (private.crm_row_visible), so it is split the same way:
-- the read policy adds the assigned-client leg, still inside the caller's sites.
drop policy clients_operating_site on public.clients;
create policy clients_operating_site_read on public.clients as restrictive for select to authenticated
  using (private.crm_row_visible(org_id, 'clients', site_code, owner)
    or (id = any ((select private.crm_assigned_client_ids())::uuid[]) and private.crm_site_allowed(org_id, 'clients', site_code)));
create policy clients_operating_site_insert on public.clients as restrictive for insert to authenticated
  with check (private.crm_row_visible(org_id, 'clients', site_code, owner));
create policy clients_operating_site_update on public.clients as restrictive for update to authenticated
  using (private.crm_row_visible(org_id, 'clients', site_code, owner))
  with check (private.crm_row_visible(org_id, 'clients', site_code, owner));
create policy clients_operating_site_delete on public.clients as restrictive for delete to authenticated
  using (private.crm_row_visible(org_id, 'clients', site_code, owner));
