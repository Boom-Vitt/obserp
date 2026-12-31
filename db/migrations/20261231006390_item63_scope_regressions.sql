-- Item 63 follow-up: two scope regressions found when its pgTAP suites first ran. Unrelated to the Local AI Home
-- change that shipped beside it on the same branch.
--
-- 1. Telesale team view. 20261231001000 gave the team queue and call history to any caller holding telesale:approve.
--    The built-in member role still holds that action from 20261201140000, so every plain member could read and
--    assign the whole team's queue, where before they saw only their own (private.telesale_actor). The 29-role
--    matrix (plans/master-erp-crm-ai-rag-implementation-spec.md section 1.1, line 51 and the R2-C note at line 129)
--    gives the team view to crm_manager. Owners and admins keep theirs through private.telesale_actor.
-- 2. Quote scope. The matrix (line 53) grants telesale quotes:RC limited to its own leads and customers, but quotes
--    had no row ownership, so a telesale user read every seller's quotes. Quotes now follow the clients and deals rule
--    of 20261231001000 (line 129: own rows plus the unassigned queue; crm_manager sees the team): the quote's owner,
--    an unowned quote, or a quotes approver (crm_manager, sales and the built-in owner, admin and member roles) within
--    its bound sites. Quote lines and quote sections follow their quote.
begin;

create function private.telesale_team_org_ids()
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(distinct o.org_id), '{}')
  from unnest(private.member_org_ids()) o(org_id)
  where exists (
    select from public.user_roles ur
      join public.role_permissions g on g.role_key = ur.role_key and g.permission_key = 'telesale:approve'
      left join public.staff_role_bindings b on (b.org_id, b.user_id, b.role_key) = (ur.org_id, ur.user_id, ur.role_key)
    where ur.org_id = o.org_id and ur.user_id = (select auth.uid()) and ur.role_key = 'crm_manager'
      and (b.role_key is null or b.active));
$$;
revoke all on function private.telesale_team_org_ids() from public, anon, service_role;
grant execute on function private.telesale_team_org_ids() to authenticated;
comment on function private.telesale_team_org_ids() is
  'Workspaces where the caller is an active crm_manager with telesale:approve: the telesale team view.';

alter policy telesale_team_read on public.telesale_queue
  using (org_id = any ((select private.telesale_team_org_ids())::uuid[]));
alter policy telesale_team_insert on public.telesale_queue
  with check (org_id = any ((select private.telesale_team_org_ids())::uuid[]));
alter policy telesale_team_update on public.telesale_queue
  using (org_id = any ((select private.telesale_team_org_ids())::uuid[]))
  with check (org_id = any ((select private.telesale_team_org_ids())::uuid[]));
alter policy telesale_team_read on public.telesale_calls
  using (org_id = any ((select private.telesale_team_org_ids())::uuid[]));

create policy quotes_row_owner on public.quotes as restrictive for all to authenticated
  using (owner is null or owner = (select auth.uid())
    or (org_id, coalesce(branch_code, '')) in (select p.org_id, p.site_code from private.crm_scope_pairs('quotes') p)
    or (org_id, '*') in (select p.org_id, p.site_code from private.crm_scope_pairs('quotes') p))
  with check (owner is null or owner = (select auth.uid())
    or (org_id, coalesce(branch_code, '')) in (select p.org_id, p.site_code from private.crm_scope_pairs('quotes') p)
    or (org_id, '*') in (select p.org_id, p.site_code from private.crm_scope_pairs('quotes') p));

-- The quote subquery runs under the caller's own quote policies.
create policy quote_items_quote_visible on public.quote_items as restrictive for all to authenticated
  using (exists (select from public.quotes q where (q.org_id, q.id) = (quote_items.org_id, quote_items.quote_id)))
  with check (exists (select from public.quotes q where (q.org_id, q.id) = (quote_items.org_id, quote_items.quote_id)));
create policy document_sections_quote_visible on public.document_sections as restrictive for all to authenticated
  using (quote_id is null
    or exists (select from public.quotes q where (q.org_id, q.id) = (document_sections.org_id, document_sections.quote_id)))
  with check (quote_id is null
    or exists (select from public.quotes q where (q.org_id, q.id) = (document_sections.org_id, document_sections.quote_id)));

commit;
