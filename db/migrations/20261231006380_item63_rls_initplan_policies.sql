-- Item 63 follow-up: the item 63 migrations (20261231000100 onwards) created policies in the per-row form that
-- 20261205010000_rls_initplan_helpers.sql converted everywhere else. Rewrite them in the same once-per-statement
-- forms, expression for expression as that migration's initplan_rewrite produces them. Who sees or writes which
-- row does not change: every org_id here is NOT NULL, and workspace_sso_allowed(NULL) stays allowed.
-- Unrelated to the Local AI Home change that shipped beside it on the same branch.
begin;

-- Workspace SSO restriction: private.workspace_sso_allowed(org_id).
alter policy workspace_sso_session on public.department_budgets
  using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
alter policy workspace_sso_session on public.dms_document_versions
  using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
alter policy workspace_sso_session on public.hospital_department_catalog
  using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
alter policy workspace_sso_session on public.knowledge_document_acls
  using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
alter policy workspace_sso_session on public.org_sites
  using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
alter policy workspace_sso_session on public.staff_role_bindings
  using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));

-- Membership: private.is_org_member(org_id).
alter policy member_read on public.hospital_department_catalog
  using (org_id = any ((select private.member_org_ids())::uuid[]));
alter policy member_read on public.org_sites
  using (org_id = any ((select private.member_org_ids())::uuid[]));
alter policy own_binding on public.staff_role_bindings
  using (user_id = (select auth.uid()) and (org_id = any ((select private.member_org_ids())::uuid[])));

-- DMS read access: private.has_module_action(org_id, 'dms', 'access').
alter policy dms_read on public.dms_document_versions
  using (org_id = any ((select private.module_action_org_ids('dms'::text, 'access'::text))::uuid[]));
alter policy module_view on public.dms_document_versions
  using (org_id = any ((select private.module_action_org_ids('dms'::text, 'access'::text))::uuid[]));

-- DMS module guardrails: private.has_any_module(org_id, '{dms}').
alter policy guardrail_module_read on public.dms_document_versions
  using (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));
alter policy guardrail_module_insert on public.dms_document_versions
  with check (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));
alter policy guardrail_module_update on public.dms_document_versions
  using (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]))
  with check (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));
alter policy guardrail_module_delete on public.dms_document_versions
  using (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));

-- Nothing in the converted families may be left on the per-row form (same check as 20261205010000).
do $$
declare remaining integer;
begin
  select count(*) into remaining
  from pg_policy pol join pg_class c on c.oid = pol.polrelid join pg_namespace n on n.oid = c.relnamespace
  cross join lateral unnest(array[pg_get_expr(pol.polqual, pol.polrelid), pg_get_expr(pol.polwithcheck, pol.polrelid)]) e(expr)
  where n.nspname = 'public' and c.relkind = 'r' and (
    e.expr ~ '^private\.(has_any_module\(org_id, (''\{|ARRAY\[\s*CASE)|workspace_sso_allowed\(|is_org_member\(org_id\)$|record_module_allowed\()'
    or e.expr ~ '^private\.has_module_action\(org_id, (''[a-z0-9_]+''::text, ''access''::text|private\.module_for_table\()'
    or e.expr ~ '^\(\(record_type IS NULL\) OR private\.record_module_allowed\(');
  if remaining <> 0 then
    raise exception '% policy expressions still call a per-row helper', remaining;
  end if;
end;
$$;

commit;
