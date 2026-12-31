-- 20261231000100_erp_crm_29roles_rbac_sod_rag_acl.sql wrote the SSO, member, module and module_view policies of its
-- new tables in the per-row helper form, which supabase/tests/rls_initplan_parity.sql rejects. Rewrite them in the
-- once-per-statement form of 20261205010000_rls_initplan_helpers.sql (accepted spellings in supabase/audit/guardrails.sql).
-- alter policy keeps each policy's kind, command and role; only the expressions change, and each answers as before.
do $$
declare t text;
begin
  foreach t in array array['org_sites','hospital_department_catalog','staff_role_bindings','department_budgets',
                           'knowledge_document_acls','dms_document_versions'] loop
    execute format('alter policy workspace_sso_session on public.%I using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))', t);
  end loop;
  foreach t in array array['org_sites','hospital_department_catalog'] loop
    execute format('alter policy member_read on public.%I using (org_id = any ((select private.member_org_ids())::uuid[]))', t);
  end loop;
end $$;
alter policy guardrail_module_read on public.dms_document_versions using (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));
alter policy guardrail_module_insert on public.dms_document_versions with check (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));
alter policy guardrail_module_update on public.dms_document_versions using (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[])) with check (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));
alter policy guardrail_module_delete on public.dms_document_versions using (org_id = any ((select private.module_org_ids('{dms}'::text[]))::uuid[]));
alter policy module_view on public.dms_document_versions using (org_id = any ((select private.module_action_org_ids('dms','access'))::uuid[]));
alter policy dms_read on public.dms_document_versions using (org_id = any ((select private.module_action_org_ids('dms','access'))::uuid[]));
