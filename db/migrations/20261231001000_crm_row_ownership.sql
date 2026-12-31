-- CRM row ownership (wave 2, R2-C). Sales and telesale staff read and write their own clients, deals and inbox
-- threads plus the unassigned queue (no owner); crm_manager sees the team. obserpd applies the same rule in Go
-- (internal/modules/commercial/ownership.go, cmd/obserpd/crm_inbox_handlers.go); these policies keep every other
-- authenticated path (reports, assistants, the web client) to it.
--
-- Owners reuse existing columns: clients.owner, deals.owner, inbox_threads.assigned_to, telesale_queue.agent_id and
-- telesale_calls.agent_id. New: site_code on clients, deals and inbox_threads, a branch of public.org_sites.
--
-- "Team" means the caller holds <module>:approve through a role that also has <module>:access (crm_manager has it;
-- sales and telesale do not; the built-in owner, admin and member roles keep their earlier whole-workspace view).
-- A role with an active public.staff_role_bindings row sees rows of its bound sites and rows without a site; a role
-- with no binding sees every site; an inactive binding grants nothing, as in private.erp_scope_allows.

-- The built-in sales and telesale roles predate the 29-role matrix (20261231000100) and received approve (and delete)
-- on every module they could open from 20261201140000_custom_role_actions.sql. The matrix gives them RCE on these CRM
-- modules, and approve is what separates crm_manager's team view from a seller's own book, so it is withdrawn here.
-- Nothing else checks approve on these four modules.
alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key in ('sales', 'telesale')
  and permission_key in ('clients:approve', 'deals:approve', 'crm_inbox:approve', 'telesale:approve');
alter table public.role_permissions enable trigger guard_role_permissions;

alter table public.clients add column site_code text, add constraint clients_site_code_fkey
  foreign key (org_id, site_code) references public.org_sites (org_id, site_code) on delete set null (site_code);
alter table public.deals add column site_code text, add constraint deals_site_code_fkey
  foreign key (org_id, site_code) references public.org_sites (org_id, site_code) on delete set null (site_code);
alter table public.inbox_threads add column site_code text, add constraint inbox_threads_site_code_fkey
  foreign key (org_id, site_code) references public.org_sites (org_id, site_code) on delete set null (site_code);
create index clients_org_site_code_idx on public.clients (org_id, site_code);
create index deals_org_site_code_idx on public.deals (org_id, site_code);
create index inbox_threads_org_site_code_idx on public.inbox_threads (org_id, site_code);
create index if not exists clients_org_owner_idx on public.clients (org_id, owner);
create index if not exists deals_org_owner_idx on public.deals (org_id, owner);
create index if not exists inbox_threads_org_assigned_idx on public.inbox_threads (org_id, assigned_to);

-- (workspace, site) pairs where the caller manages p_module: '' = rows without a site, '*' = every site.
-- Once per statement, like private.module_access_pairs (20261205010000).
create function private.crm_scope_pairs(p_module text)
returns table(org_id uuid, site_code text) language sql stable security definer set search_path = '' rows 10 as $$
  select distinct o.org_id, s.code
  from unnest(private.member_org_ids()) o(org_id)
    join public.user_roles ur on ur.org_id = o.org_id and ur.user_id = (select auth.uid())
    join public.roles r on r.key = ur.role_key and (r.org_id is null or r.org_id = o.org_id)
    join public.role_permissions a on a.role_key = ur.role_key and a.permission_key = p_module || ':access'
    join public.role_permissions g on g.role_key = ur.role_key and g.permission_key = p_module || ':approve'
    left join public.staff_role_bindings b on (b.org_id, b.user_id, b.role_key) = (ur.org_id, ur.user_id, ur.role_key)
    cross join lateral unnest(case when b.role_key is null then array['*', ''] else array[''] || b.site_codes end) s(code)
  where b.role_key is null or b.active;
$$;
revoke all on function private.crm_scope_pairs(text) from public, anon, service_role;
grant execute on function private.crm_scope_pairs(text) to authenticated;

do $$
declare
  spec record;
begin
  for spec in select * from (values ('clients', 'owner', 'clients'), ('deals', 'owner', 'deals'),
      ('inbox_threads', 'assigned_to', 'crm_inbox')) v(tbl, owner_col, module) loop
    execute format($p$
      create policy crm_row_owner on public.%1$I as restrictive for all to authenticated
        using (%2$I is null or %2$I = (select auth.uid())
          or (org_id, coalesce(site_code, '')) in (select p.org_id, p.site_code from private.crm_scope_pairs(%3$L) p)
          or (org_id, '*') in (select p.org_id, p.site_code from private.crm_scope_pairs(%3$L) p))
        with check (%2$I is null or %2$I = (select auth.uid())
          or (org_id, coalesce(site_code, '')) in (select p.org_id, p.site_code from private.crm_scope_pairs(%3$L) p)
          or (org_id, '*') in (select p.org_id, p.site_code from private.crm_scope_pairs(%3$L) p))$p$,
      spec.tbl, spec.owner_col, spec.module);
  end loop;
end $$;

-- Telesale rows were already per agent (private.telesale_actor: the agent, or an owner or admin). crm_manager reads,
-- assigns and reschedules the team's queue and reads the team's calls.
create policy telesale_team_read on public.telesale_queue for select to authenticated
  using (org_id = any ((select private.module_action_org_ids('telesale', 'approve'))::uuid[]));
create policy telesale_team_insert on public.telesale_queue for insert to authenticated
  with check (org_id = any ((select private.module_action_org_ids('telesale', 'approve'))::uuid[]));
create policy telesale_team_update on public.telesale_queue for update to authenticated
  using (org_id = any ((select private.module_action_org_ids('telesale', 'approve'))::uuid[]))
  with check (org_id = any ((select private.module_action_org_ids('telesale', 'approve'))::uuid[]));
create policy telesale_team_read on public.telesale_calls for select to authenticated
  using (org_id = any ((select private.module_action_org_ids('telesale', 'approve'))::uuid[]));

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required) values
  ('clients', 'site_code', 'internal', 'unverified', true),
  ('deals', 'site_code', 'internal', 'unverified', true),
  ('inbox_threads', 'site_code', 'internal', 'unverified', true)
on conflict do nothing;
