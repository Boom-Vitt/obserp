-- Perf F1b: harden the once-per-statement row level security helpers added by 20261205010000_rls_initplan_helpers.sql
-- against drift in later migrations. Who may see or write which row does not change. The supporting changes are
-- in supabase/audit/guardrails.sql (pins and the row-module check) and supabase/tests/rls_initplan_parity.sql.
--
-- Correction to the header of 20261205010000 (an applied migration is never edited, so the correction is here).
-- That file says private.member_org_ids is "the one place member is spelled out". It is not. The member condition
-- (active membership, session assurance, workspace SSO) is written in private.is_org_member and again in
-- private.member_org_ids. Likewise the module permission query exists as public.my_permissions (behind
-- private.has_any_module), private.module_org_ids and private.module_permission_pairs; the module action query as
-- private.has_module_action, private.module_action_org_ids and private.module_access_pairs; the record type to
-- module mapping as private.record_module_allowed, private.record_module_name and private.module_for_table. The
-- forms cannot be derived from one another (a set-returning helper cannot call the per-row helper per row without
-- giving the cost back), so the audit pins every member of each family. supabase/audit/guardrails.sql compares the
-- live definition of each (md5 of the body, SECURITY DEFINER, SET options, volatility, EXECUTE grantees) with the
-- reviewed pin, and a change to any one form fails the audit until every form of that family has been reviewed and
-- re-pinned. Where the forms can share code they now do:
--   * the record type to module mapping is written once (private.record_key_module), and
--     private.record_module_allowed, private.record_module_name, private.record_permission_pairs and
--     private.module_for_table all use it;
--   * the list of tables whose module comes from the row is written once (private.row_module_tables), and
--     private.module_for_table ignores the row for every table that is not on it, so a table that is not on the list
--     can never need the per-row form. The audit requires the per-row pairs form for every table that is on it.
--
-- private.record_module_name now pins its search path like its siblings. A function with a SET clause is never
-- inlined into a policy, so calling it per row would cost about 4 microseconds a row (measured on activities); the
-- four policies that called it therefore look (workspace, record type) up in a once-per-statement set instead
-- (private.record_permission_pairs), the same shape as every other helper of 20261205010000. The two pure helpers
-- that must be inlined into private.module_for_table (record_key_module, row_module_tables) reference no object,
-- have no SET clause for that reason, and are pinned by the audit like the rest.

-- The module a record type belongs to, for the nine record_type labels that have one, given as text; null for
-- any other key. It maps nothing that is not a record_type label (the document kinds 'receipt' and 'delivery',
-- which private.module_for_table also sees on document rows, are answered there), so adding a label to the enum
-- can never change what private.record_module_allowed allows without a reviewed change to this function.
-- supabase/audit/tests/guardrail_coverage.sql checks that it answers for exactly the enum labels it maps.
-- Pure, and without a SET clause so that PostgreSQL inlines it into its callers.
create function private.record_key_module(p_key text)
returns text language sql immutable parallel safe as $$
  select case p_key
    when 'client' then 'clients' when 'deal' then 'deals' when 'quote' then 'quotes'
    when 'invoice' then 'finance' when 'project' then 'projects' when 'subscription' then 'finance'
    when 'vendor' then 'vendors' when 'purchase_order' then 'purchases' when 'expense_claim' then 'expenses'
    else null end;
$$;
revoke all on function private.record_key_module(text) from public,anon,service_role;
grant execute on function private.record_key_module(text) to authenticated;

-- The module of a record type. No policy calls it per row any more (see record_permission_pairs), so it can pin
-- its search path like every other helper.
create or replace function private.record_module_name(p_type public.record_type)
returns text language sql immutable parallel safe set search_path = '' as $$
  select private.record_key_module(p_type::text);
$$;
revoke all on function private.record_module_name(public.record_type) from public,anon,service_role;
grant execute on function private.record_module_name(public.record_type) to authenticated;

-- Same answer as before (has_any_module over the one module of the record type), now through the shared mapping.
create or replace function private.record_module_allowed(p_org uuid,p_type public.record_type)
returns boolean language sql stable security definer set search_path = '' as $$
  select private.has_any_module(p_org, array[private.record_module_name(p_type)]);
$$;
revoke all on function private.record_module_allowed(uuid,public.record_type) from public,anon,service_role;
grant execute on function private.record_module_allowed(uuid,public.record_type) to authenticated;

-- (workspace, record type) pairs where private.record_module_allowed(org, type) is true for the caller: the
-- permission pairs of private.module_permission_pairs joined to the record types that map to the module.
create function private.record_permission_pairs()
returns table(org_id uuid, record_type public.record_type) language sql stable security definer set search_path = '' rows 20 as $$
  select p.org_id, t.type
  from private.module_permission_pairs() p
    join (select e as type from unnest(enum_range(null::public.record_type)) e) t
      on private.record_key_module(t.type::text) = p.module;
$$;
revoke all on function private.record_permission_pairs() from public,anon,service_role;
grant execute on function private.record_permission_pairs() to authenticated;

-- The four policies that called private.record_module_name per row. Same decision: a NULL record type is denied
-- (the lookup is NULL), and activities without a record type stay open to this policy.
do $$
declare
  pair_lookup constant text := '(org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p)';
  old_lookup constant text := '((org_id, private.record_module_name(record_type)) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module)))';
  item record; current_using text; current_check text;
begin
  for item in select * from (values
      ('record_notes','guardrail_record_module',old_lookup,pair_lookup),
      ('record_attachments','guardrail_record_module',old_lookup,pair_lookup),
      ('ocr_documents','guardrail_row_module',old_lookup,pair_lookup),
      ('activities','guardrail_record_module','((record_type IS NULL) OR ' || old_lookup || ')','record_type is null or ' || pair_lookup)
    ) v(relation,policy,old_expr,new_expr) loop
    select regexp_replace(pg_get_expr(p.polqual,p.polrelid),'\s+',' ','g'), regexp_replace(pg_get_expr(p.polwithcheck,p.polrelid),'\s+',' ','g')
      into current_using, current_check
    from pg_policy p where p.polrelid = ('public.'||item.relation)::regclass and p.polname = item.policy and not p.polpermissive;
    if current_using is distinct from item.old_expr or current_check is distinct from item.old_expr then
      raise exception 'policy % on % is not the expected per-row-name form; refusing to rewrite it', item.policy, item.relation;
    end if;
    execute format('alter policy %I on public.%I using (%s) with check (%s)', item.policy, item.relation, item.new_expr, item.new_expr);
  end loop;
end;
$$;

-- The tables whose module is read from the row (private.module_for_table(table, to_jsonb(row))). Their module_view
-- policy must look the module up per row, in the private.module_access_pairs() set. Every other table has a
-- module that does not depend on the row, and its module_view policy passes private.module_for_table(table, '{}').
-- This list is the only place that decides which is which: private.module_for_table reads the row only for these
-- tables, and supabase/audit/guardrails.sql fails when one of them is not on the per-row pairs form. Pure and
-- without a SET clause so that PostgreSQL inlines it into private.module_for_table.
create function private.row_module_tables()
returns text[] language sql immutable parallel safe as $$
  select array['activities','ai_outputs','document_public_refs','document_sections','ocr_documents','record_attachments','record_notes','saved_views']::text[];
$$;
revoke all on function private.row_module_tables() from public,anon,service_role;

-- Unchanged answers for every (table, row). The body is that of 20261201140000_custom_role_actions.sql with two
-- edits. First, the branches that read the row (p_row) are gathered into one block that is entered only for a
-- table on private.row_module_tables(); every other table is answered without the row, so a table that is not on
-- the list cannot have a module that depends on the row. Second, the nine record types come from
-- private.record_key_module (the two document kinds receipt and delivery stay here). Neither edit changes an answer: the old and the new function were compared for
-- every table name in the schema, the guardrail registry and the old function's own text, against 336 probe
-- rows, and agreed on all 313,152 combinations.
create or replace function private.module_for_table(p_table text,p_row jsonb default '{}'::jsonb)
returns text language sql stable security definer set search_path='' as $$
  select case
    when p_table = any (private.row_module_tables()) then
      case
        when p_table='ai_outputs' then case when p_row->>'entity'='deal' then 'deals' when p_row->>'entity'='meeting' and p_row->>'kind'='meeting_intake' then 'intake' end
        when p_table='saved_views' then case when p_row->>'module' in ('deals','finance','clients','quotes','timesheets','projects','purchases','vendors','inventory') then p_row->>'module' end
        when p_table='activities' and p_row->>'record_type' is null and p_row->>'client_id' is null and p_row->>'deal_id' is null then null
        when p_table in ('activities','record_notes','record_attachments','document_public_refs','document_sections','ocr_documents') and p_row='{}'::jsonb then null
        when p_table in ('activities','record_notes','record_attachments','document_public_refs','document_sections','ocr_documents') then
          coalesce(private.record_key_module(coalesce(p_row->>'record_type',case when p_table='document_public_refs' then p_row->>'kind' end,p_row->>'entity',case when p_row->>'deal_id' is not null then 'deal' when p_row->>'client_id' is not null then 'client' when p_row->>'quote_id' is not null then 'quote' when p_row->>'invoice_id' is not null then 'invoice' when p_row->>'purchase_order_id' is not null then 'purchase_order' end)), case coalesce(p_row->>'record_type',case when p_table='document_public_refs' then p_row->>'kind' end,p_row->>'entity',case when p_row->>'deal_id' is not null then 'deal' when p_row->>'client_id' is not null then 'client' when p_row->>'quote_id' is not null then 'quote' when p_row->>'invoice_id' is not null then 'invoice' when p_row->>'purchase_order_id' is not null then 'purchase_order' end) when 'receipt' then 'inventory' when 'delivery' then 'inventory' else 'calendar' end)
      end
    when p_table in ('clinic_patients','clinic_fhir_resources','clinic_fhir_imports','clinic_fhir_links') then 'clinic'
    when p_table='payroll_tax_certificates' then 'payroll'
    when p_table='inbox_sla_cycles' then 'crm_inbox'
    when p_table in ('clients','contacts','crm_tags','crm_tag_links') then 'clients'
    when p_table in ('inbox_connections','inbox_credentials','inbox_threads','inbox_identities','inbox_messages','inbox_notes','inbox_reads','inbox_quick_replies','inbox_sla_policies','zaapi_connections','zaapi_conversation_links') then 'crm_inbox'
    when p_table in ('deals','deal_lost_reasons','lead_scoring_rules','lead_assignment_rules','lead_routing_settings','lead_assignment_history') then 'deals'
    when p_table in ('telesale_scripts','telesale_campaigns','telesale_queue','telesale_calls','telesale_devices','telesale_recordings','telesale_settings','telesale_dispositions','telesale_targets') then 'telesale'
    when p_table in ('quotes','quote_items') then 'quotes'
    when p_table in ('warehouses','stock_moves','stock_counts','stock_lots','stock_lot_moves','stock_transfers','stock_balances','stock_documents','stock_document_lines','warehouse_reorder_rules','product_vendor_lead_times','scheduled_replenishment_runs') then 'inventory'
    when p_table in ('purchase_orders','purchase_order_items','purchase_item_warehouses','vendor_bill_matches','vendor_return_credit_sources','vendor_payment_runs','vendor_payment_run_items','purchase_withholdings') then 'purchases'
    when p_table in ('vendors') then 'vendors'
    when p_table in ('products') then 'products'
    when p_table in ('projects','project_tasks','milestones','work_routing','work_routing_budgets','work_routing_overrides') then 'projects'
    when p_table in ('time_entries','time_billing_requests') then 'timesheets'
    when p_table in ('invoices','invoice_items','invoice_line_stock','invoice_snapshots','invoice_issue_requests','payments','payment_allocations','payment_claims','payment_slips','portal_claim_requests','costs','subscriptions','subscription_occurrences','credit_notes','credit_note_lines','finance_lock_reopen_requests','journal_entries','journal_lines','gl_accounts','fixed_assets','fixed_asset_postings','bank_lines','bank_accounts','bank_statements','exchange_rates','org_branches','payment_reminder_settings','customer_reminder_preferences','draft_close_acceptance_requests','credit_overrides','accounting_connections','accounting_sync_map','pos_shifts','pos_cash_movements','pos_returns','pos_checkout_requests','month_end_templates','month_end_tasks','commission_plans','invoice_commission_assignments','member_cost_rates','payment_reminder_deliveries') then 'finance'
    when p_table in ('expense_claims','expense_lines') then 'expenses'
    when p_table in ('report_schedules') then 'reports'
    when p_table in ('template_categories','automation_templates') then 'templates'
    when p_table in ('agent_conversations','agent_ocr_results','agent_memory_proposals','agent_memories','agent_profiles','agent_approvals') then 'assistant'
    when p_table in ('ocr_vendor_templates') then 'documents'
    when p_table in ('lead_forms','lead_submissions') then 'intake'
    when p_table in ('outbound_events','reminders') then 'automation'
    when p_table in ('company_ranking_settings','company_ranking_opt_out','company_quiz_questions','company_quiz_answers','company_game_sessions','company_game_solutions','company_points_ledger') then 'company_games'
    when p_table in ('org_departments','org_positions') then 'organization'
    when p_table in ('network_devices','network_policy') then 'network'
    when p_table in ('video_meeting_settings','video_meeting_turn_secrets','video_meetings','video_meeting_participants','video_meeting_signals','video_meeting_messages','video_meeting_recordings') then 'meetings'
    when p_table in ('chat_channels','chat_channel_members','chat_messages','chat_reactions') then 'chat'
    when p_table in ('drive_folders','drive_files','drive_file_versions','drive_shares','drive_settings') then 'drive'
    when p_table in ('okr_objectives','okr_key_results','okr_check_ins','kpis','kpi_readings') then 'okrs'
    when p_table in ('ticket_board_columns','ticket_sprints','tickets','ticket_comments','ticket_attachments','ticket_time_links') then 'tickets'
    when p_table in ('work_proposals') then 'work'
    when p_table in ('notification_preferences') then 'notifications'
    when p_table in ('hr_leave_allowances','hr_leave_requests','hr_ssf_policies','hr_ssf_employees','hr_ssf_monthly_wages','hr_employee_records','hr_employee_documents') then 'hr'
    when p_table in ('knowledge_notes','knowledge_note_links','knowledge_daily_entries','knowledge_note_comments') then 'notes'
    when p_table in ('payroll_pay_setups','payroll_runs','payroll_payslips','payroll_tax_profiles') then 'payroll'
    when p_table in ('health_records','health_care_team','break_glass_settings','break_glass_grants','break_glass_reviews','research_export_grants','research_exports','clinic_visit_notes','clinic_visit_note_versions','clinic_visit_note_attachments') then 'records'
    when p_table in ('clinic_services','clinic_rooms','clinic_schedule_hours','clinic_appointments','clinic_settings','clinic_days_off','clinic_waitlist') then 'appointments'
    when p_table='audit_crosschecks' then 'audit'
    when p_table='notifications' then 'notifications'
    when p_table='ticket_notifications' then 'tickets'
    when p_table='drive_access_log' then 'drive'
    when p_table='ticket_events' then 'tickets'
    when p_table in ('report_deliveries') then 'reports'
    else (select r.write_modules[1] from private.guardrail_table_rules r where r.schema_name='public' and r.table_name=p_table and r.access_kind='module' and cardinality(r.write_modules)=1) end;
$$;
revoke all on function private.module_for_table(text,jsonb) from public,anon,service_role;
grant execute on function private.module_for_table(text,jsonb) to authenticated;

-- Workspaces where private.workspace_sso_allowed(org) is false for the caller: the require_sso workspaces the caller
-- is not allowed into. Same set as before this migration, computed differently. Before, it called
-- workspace_sso_allowed for every require_sso workspace of the installation on every statement (about 0.2 ms each).
-- workspace_sso_allowed can be true for a workspace only through an active owner membership or a valid SSO session,
-- and each of those needs a row of the caller's own: a memberships row (unique (user_id, org_id)) or a
-- private.workspace_sso_sessions row (workspace_sso_sessions_user_idx). So the caller's tied workspaces are read
-- from those two indexes and workspace_sso_allowed decides only those, while every other require_sso workspace is
-- blocked without asking, which is exactly what workspace_sso_allowed would answer there. The decision itself is
-- never restated. The set still names SSO workspaces the caller does not belong to, as it always did: the
-- restrictive SSO policy must block a row of such a workspace even if some permissive policy were to admit it
-- without a membership check, so the set cannot be limited to the caller's own workspaces.
create or replace function private.sso_blocked_org_ids()
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(w.org_id), '{}'::uuid[])
  from public.workspace_sso w
    left join (
      select m.org_id from public.memberships m where m.user_id = (select auth.uid())
      union
      select g.org_id from private.workspace_sso_sessions g where g.user_id = (select auth.uid())
    ) tied on tied.org_id = w.org_id
  where w.require_sso
    and (tied.org_id is null or not private.workspace_sso_allowed(w.org_id));
$$;
revoke all on function private.sso_blocked_org_ids() from public,anon,service_role;
grant execute on function private.sso_blocked_org_ids() to authenticated;

-- Each family is pinned in supabase/audit/guardrails.sql; the comments say who the partners are.
comment on function private.member_org_ids() is
  'Per-statement form of private.is_org_member (active membership, session assurance, workspace SSO). Pinned with is_org_member, workspace_sso_allowed and sso_blocked_org_ids in supabase/audit/guardrails.sql: change one and the audit fails until all are reviewed.';
comment on function private.sso_blocked_org_ids() is
  'Per-statement form of private.workspace_sso_allowed: the require_sso workspaces it is false for. It asks workspace_sso_allowed only about workspaces the caller has a membership or SSO session row in. Pinned with its family in supabase/audit/guardrails.sql.';
comment on function private.module_org_ids(text[]) is
  'Per-statement form of private.has_any_module (which reads public.my_permissions). Pinned with has_any_module, my_permissions and module_permission_pairs in supabase/audit/guardrails.sql.';
comment on function private.module_permission_pairs() is
  'Per-statement (workspace, module) form of private.has_any_module. Pinned with module_org_ids in supabase/audit/guardrails.sql.';
comment on function private.module_action_org_ids(text,text) is
  'Per-statement form of private.has_module_action. A module_view policy passes private.module_for_table(table, ''{}'') for a table that is not on private.row_module_tables(); a table on that list uses private.module_access_pairs per row instead. supabase/audit/guardrails.sql requires exactly that, and pins this function with has_module_action and module_access_pairs.';
comment on function private.module_access_pairs() is
  'Per-statement (workspace, module) form of private.has_module_action(org, module, ''access''). Pinned with module_action_org_ids in supabase/audit/guardrails.sql.';
comment on function private.record_key_module(text) is
  'The one record type to module mapping. private.record_module_name, private.record_module_allowed, private.record_permission_pairs and private.module_for_table all use it. Pinned with them in supabase/audit/guardrails.sql.';
comment on function private.record_permission_pairs() is
  'Per-statement (workspace, record type) form of private.record_module_allowed. Pinned with record_module_allowed, record_module_name and record_key_module in supabase/audit/guardrails.sql.';
comment on function private.row_module_tables() is
  'The one list of tables whose module comes from the row. private.module_for_table reads the row only for these, and supabase/audit/guardrails.sql requires their module_view policy to use the per-row private.module_access_pairs form.';

-- Migration-time guard, the same rule as the audit: the tables whose module_view is on the per-row pairs form are
-- exactly the tables on private.row_module_tables(), and none of them passes a constant module.
do $$
declare listed text[]; paired text[]; constant_on_listed text[];
begin
  listed := private.row_module_tables();
  select coalesce(array_agg(distinct c.relname::text order by c.relname::text), '{}') into paired
  from pg_policy p join pg_class c on c.oid = p.polrelid
  where p.polname = 'module_view' and pg_get_expr(p.polqual, p.polrelid) like '%module_access_pairs()%';
  if paired is distinct from (select coalesce(array_agg(t order by t), '{}') from unnest(listed) t) then
    raise exception 'tables with a per-row module_view (%) differ from private.row_module_tables() (%)', paired, listed;
  end if;
  select coalesce(array_agg(distinct c.relname::text order by c.relname::text), '{}') into constant_on_listed
  from pg_policy p join pg_class c on c.oid = p.polrelid
  where p.polname = 'module_view' and c.relname::text = any (listed) and pg_get_expr(p.polqual, p.polrelid) like '%''{}''::jsonb%';
  if constant_on_listed <> '{}' then
    raise exception 'module_view passes a constant module for a table whose module depends on the row: %', constant_on_listed;
  end if;
end;
$$;
