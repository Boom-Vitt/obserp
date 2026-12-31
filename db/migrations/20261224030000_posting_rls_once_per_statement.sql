-- 20261224010001_posting_rules.sql and 20261224010002_purchase_journal.sql wrote the module, module_view and SSO
-- policies of posting_rules, posting_settings and document_postings in the per-row helper form, which
-- supabase/tests/rls_initplan_parity.sql rejects. Rewrite them in the once-per-statement form of
-- 20261205010000_rls_initplan_helpers.sql (accepted spellings in supabase/audit/guardrails.sql).
-- alter policy keeps each policy restrictive, its command and its role; only the expressions change.
do $$
declare t text;
begin
  foreach t in array array['posting_rules','posting_settings','document_postings'] loop
    execute format('alter policy workspace_sso_session on public.%I using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))', t);
    execute format('alter policy guardrail_module_read on public.%I using (org_id = any ((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('alter policy guardrail_module_insert on public.%I with check (org_id = any ((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('alter policy guardrail_module_update on public.%I using (org_id = any ((select private.module_org_ids(''{finance}''::text[]))::uuid[])) with check (org_id = any ((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('alter policy guardrail_module_delete on public.%I using (org_id = any ((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('alter policy module_view on public.%I using (org_id = any ((select private.module_action_org_ids(''finance'',''access''))::uuid[]))', t);
  end loop;
end $$;
