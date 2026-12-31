create table private.guardrail_table_rules (
  schema_name text not null,
  table_name text not null,
  access_kind text not null check (access_kind in ('module','shared','server_only')),
  read_modules text[] not null,
  write_modules text[] not null,
  reason text not null,
  primary key(schema_name, table_name),
  check ((access_kind = 'module') = (cardinality(read_modules) > 0)),
  check ((access_kind = 'module') = (cardinality(write_modules) > 0))
);
revoke all on private.guardrail_table_rules from public, anon, authenticated, service_role;

insert into private.guardrail_table_rules values
  ('public','accounting_connections','shared',array[]::text[],array[]::text[],'Staff-only integration settings'),
  ('public','accounting_sync_map','shared',array[]::text[],array[]::text[],'Staff-only integration mapping'),
  ('public','activities','shared',array[]::text[],array[]::text[],'Shared unlinked activity feed; linked rows use their record module'),
  ('public','agent_approvals','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','agent_conversations','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','agent_definitions','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','agent_memories','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','agent_memory_proposals','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','agent_ocr_results','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','agent_profiles','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','ai_outputs','module',array['deals','intake']::text[],array['deals','intake']::text[],'Owning module of each row is enforced by guardrail_row_module'),
  ('public','api_client_codes','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','api_client_grants','shared',array[]::text[],array[]::text[],'Own connected clients and staff settings'),
  ('public','api_client_tokens','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','api_clients','shared',array[]::text[],array[]::text[],'API client approval settings'),
  ('public','audit_crosschecks','module',array['audit']::text[],array['audit']::text[],'Module boundary with shared lookup consumers'),
  ('public','audit_log','shared',array[]::text[],array[]::text[],'Shared append-only business feed; existing finance read and actor insert policies remain'),
  ('public','automation_templates','module',array['templates']::text[],array['templates']::text[],'Module boundary with shared lookup consumers'),
  ('public','bank_accounts','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','bank_lines','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','bank_statements','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','break_glass_grants','module',array['records']::text[],array['records']::text[],'Module boundary with shared lookup consumers'),
  ('public','break_glass_reviews','module',array['records']::text[],array['records']::text[],'Module boundary with shared lookup consumers'),
  ('public','break_glass_settings','module',array['records']::text[],array['records']::text[],'Module boundary with shared lookup consumers'),
  ('public','chat_channel_members','module',array['chat']::text[],array['chat']::text[],'Module boundary with shared lookup consumers'),
  ('public','chat_channels','module',array['chat']::text[],array['chat']::text[],'Module boundary with shared lookup consumers'),
  ('public','chat_messages','module',array['chat']::text[],array['chat']::text[],'Module boundary with shared lookup consumers'),
  ('public','chat_reactions','module',array['chat']::text[],array['chat']::text[],'Module boundary with shared lookup consumers'),
  ('public','clients','module',array['clients']::text[],array['clients']::text[],'Full rows require their owning module'),
  ('public','clinic_appointments','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','clinic_patients','server_only',array[]::text[],array[]::text[],'Encrypted patient records are available only through authorized clinical commands'),
  ('public','clinic_rooms','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','clinic_schedule_hours','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','clinic_services','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','clinic_visit_note_attachments','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','clinic_visit_note_versions','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','clinic_visit_notes','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','commission_plans','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','company_game_sessions','module',array['company_games']::text[],array['company_games']::text[],'Module boundary with shared lookup consumers'),
  ('public','company_game_solutions','module',array['company_games']::text[],array['company_games']::text[],'Module boundary with shared lookup consumers'),
  ('public','company_points_ledger','module',array['company_games']::text[],array['company_games']::text[],'Module boundary with shared lookup consumers'),
  ('public','company_quiz_answers','module',array['company_games']::text[],array['company_games']::text[],'Module boundary with shared lookup consumers'),
  ('public','company_quiz_questions','module',array['company_games']::text[],array['company_games']::text[],'Module boundary with shared lookup consumers'),
  ('public','company_ranking_opt_out','module',array['company_games']::text[],array['company_games']::text[],'Module boundary with shared lookup consumers'),
  ('public','company_ranking_settings','module',array['company_games']::text[],array['company_games']::text[],'Module boundary with shared lookup consumers'),
  ('public','contacts','module',array['clients']::text[],array['clients']::text[],'Full rows require their owning module'),
  ('public','costs','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','credit_note_lines','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','credit_notes','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','credit_overrides','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','customer_reminder_preferences','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','customer_segments','module',array['clients']::text[],array['clients']::text[],'Full rows require their owning module'),
  ('public','deal_lost_reasons','module',array['deals']::text[],array['deals']::text[],'Module boundary with shared lookup consumers'),
  ('public','deals','module',array['deals']::text[],array['deals']::text[],'Full rows require their owning module'),
  ('public','document_counters','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','document_public_refs','module',array['finance','inventory','purchases','quotes']::text[],array['finance','inventory','purchases','quotes']::text[],'Owning module of each row is enforced by guardrail_row_module'),
  ('public','document_sections','module',array['finance','purchases','quotes']::text[],array['finance','purchases','quotes']::text[],'Owning module of each row is enforced by guardrail_row_module'),
  ('public','draft_close_acceptance_requests','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','drive_access_log','module',array['drive']::text[],array['drive']::text[],'Module boundary with shared lookup consumers'),
  ('public','drive_file_versions','module',array['drive']::text[],array['drive']::text[],'Module boundary with shared lookup consumers'),
  ('public','drive_files','module',array['drive']::text[],array['drive']::text[],'Module boundary with shared lookup consumers'),
  ('public','drive_folders','module',array['drive']::text[],array['drive']::text[],'Module boundary with shared lookup consumers'),
  ('public','drive_settings','module',array['drive']::text[],array['drive']::text[],'Module boundary with shared lookup consumers'),
  ('public','drive_shares','module',array['drive']::text[],array['drive']::text[],'Module boundary with shared lookup consumers'),
  ('public','exchange_rates','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','expense_claims','module',array['expenses']::text[],array['expenses']::text[],'Module boundary with shared lookup consumers'),
  ('public','expense_lines','module',array['expenses']::text[],array['expenses']::text[],'Module boundary with shared lookup consumers'),
  ('public','finance_lock_reopen_requests','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','fixed_asset_postings','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','fixed_assets','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','gl_accounts','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','gl_budgets','module',array['finance']::text[],array['finance']::text[],'Finance-only budget comparisons'),
  ('public','health_care_team','module',array['records']::text[],array['records']::text[],'Module boundary with shared lookup consumers'),
  ('public','health_records','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','hr_employee_documents','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','hr_employee_records','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','hr_leave_allowances','module',array['hr']::text[],array['hr']::text[],'Module boundary with shared lookup consumers'),
  ('public','hr_leave_requests','module',array['hr']::text[],array['hr']::text[],'Module boundary with shared lookup consumers'),
  ('public','hr_ssf_employees','module',array['hr']::text[],array['hr']::text[],'Module boundary with shared lookup consumers'),
  ('public','hr_ssf_monthly_wages','module',array['hr']::text[],array['hr']::text[],'Module boundary with shared lookup consumers'),
  ('public','hr_ssf_policies','module',array['hr']::text[],array['hr']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_connections','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_credentials','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_identities','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_messages','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_notes','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_oauth_states','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_quick_replies','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_raw_events','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_reads','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_sla_policies','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','inbox_threads','module',array['crm_inbox']::text[],array['crm_inbox']::text[],'Module boundary with shared lookup consumers'),
  ('public','integration_receipts','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','invitations','shared',array[]::text[],array[]::text[],'Staff-only workspace onboarding'),
  ('public','invoice_commission_assignments','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','invoice_issue_requests','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','invoice_items','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','invoice_line_stock','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','invoice_snapshots','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','invoices','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','journal_entries','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','journal_lines','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','knowledge_daily_entries','module',array['notes']::text[],array['notes']::text[],'Module boundary with shared lookup consumers'),
  ('public','knowledge_note_comments','module',array['notes']::text[],array['notes']::text[],'Module boundary with shared lookup consumers'),
  ('public','knowledge_note_links','module',array['notes']::text[],array['notes']::text[],'Module boundary with shared lookup consumers'),
  ('public','knowledge_notes','module',array['notes']::text[],array['notes']::text[],'Module boundary with shared lookup consumers'),
  ('public','kpi_readings','module',array['okrs']::text[],array['okrs']::text[],'Module boundary with shared lookup consumers'),
  ('public','kpis','module',array['okrs']::text[],array['okrs']::text[],'Module boundary with shared lookup consumers'),
  ('public','lead_assignment_history','module',array['deals']::text[],array['deals']::text[],'Module boundary with shared lookup consumers'),
  ('public','lead_assignment_rules','module',array['deals']::text[],array['deals']::text[],'Module boundary with shared lookup consumers'),
  ('public','lead_forms','shared',array[]::text[],array[]::text[],'Staff-only intake settings'),
  ('public','lead_routing_settings','module',array['deals']::text[],array['deals']::text[],'Module boundary with shared lookup consumers'),
  ('public','lead_scoring_rules','module',array['deals']::text[],array['deals']::text[],'Module boundary with shared lookup consumers'),
  ('public','lead_submissions','shared',array[]::text[],array[]::text[],'Staff-only intake settings'),
  ('public','mcp_work_clients','shared',array[]::text[],array[]::text[],'Connected client settings'),
  ('public','mcp_work_codes','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','mcp_work_grants','shared',array[]::text[],array[]::text[],'Own connected grants and staff settings'),
  ('public','member_cost_rates','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','memberships','shared',array[]::text[],array[]::text[],'Membership lookup before a module is selected'),
  ('public','milestones','module',array['projects']::text[],array['projects']::text[],'Full rows require their owning module'),
  ('public','mobile_devices','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','mobile_pairings','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','month_end_tasks','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','month_end_templates','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','network_devices','module',array['network']::text[],array['network']::text[],'Module boundary with shared lookup consumers'),
  ('public','network_policy','module',array['network']::text[],array['network']::text[],'Module boundary with shared lookup consumers'),
  ('public','notification_preferences','module',array['notifications']::text[],array['notifications']::text[],'Module boundary with shared lookup consumers'),
  ('public','notifications','module',array['notifications']::text[],array['notifications']::text[],'Module boundary with shared lookup consumers'),
  ('public','ocr_documents','module',array['expenses','purchases']::text[],array['expenses','purchases']::text[],'Owning module of each row is enforced by guardrail_row_module'),
  ('public','ocr_vendor_templates','module',array['documents']::text[],array['documents']::text[],'Module boundary with shared lookup consumers'),
  ('public','okr_check_ins','module',array['okrs']::text[],array['okrs']::text[],'Module boundary with shared lookup consumers'),
  ('public','okr_key_results','module',array['okrs']::text[],array['okrs']::text[],'Module boundary with shared lookup consumers'),
  ('public','okr_objectives','module',array['okrs']::text[],array['okrs']::text[],'Module boundary with shared lookup consumers'),
  ('public','ops_agent_runs','module',array['assistant']::text[],array['assistant']::text[],'Module boundary with shared lookup consumers'),
  ('public','org_branches','shared',array[]::text[],array[]::text[],'Shared branch lookup'),
  ('public','org_departments','module',array['organization']::text[],array['organization']::text[],'Full rows require their owning module'),
  ('public','org_positions','module',array['organization']::text[],array['organization']::text[],'Module boundary with shared lookup consumers'),
  ('public','org_settings','shared',array[]::text[],array[]::text[],'Shared workspace configuration and document defaults'),
  ('public','organizations','shared',array[]::text[],array[]::text[],'Workspace bootstrap and switcher'),
  ('public','outbound_events','module',array['automation']::text[],array['automation']::text[],'Module boundary with shared lookup consumers'),
  ('public','payment_allocations','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','payment_claims','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','payment_command_results','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','payment_reminder_deliveries','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','payment_reminder_settings','shared',array[]::text[],array[]::text[],'Staff-only finance settings'),
  ('public','payment_slips','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','payments','module',array['finance']::text[],array['finance']::text[],'Sensitive finance data requires the finance module'),
  ('public','payroll_pay_setups','module',array['payroll']::text[],array['payroll']::text[],'Module boundary with shared lookup consumers'),
  ('public','payroll_payslips','module',array['payroll']::text[],array['payroll']::text[],'Module boundary with shared lookup consumers'),
  ('public','payroll_runs','module',array['payroll']::text[],array['payroll']::text[],'Module boundary with shared lookup consumers'),
  ('public','payroll_tax_profiles','module',array['payroll']::text[],array['payroll']::text[],'Module boundary with shared lookup consumers'),
  ('public','permissions','shared',array[]::text[],array[]::text[],'Global permission catalog'),
  ('public','personal_access_log','module',array['records']::text[],array['records']::text[],'Module boundary with shared lookup consumers'),
  ('public','portal_claim_requests','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','pos_cash_movements','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','pos_checkout_requests','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','pos_returns','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','pos_shifts','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','privacy_classification','shared',array[]::text[],array[]::text[],'Global data classification catalog'),
  ('public','privacy_consents','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','privacy_processors','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','privacy_retention','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','privacy_vault','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','product_vendor_lead_times','module',array['inventory']::text[],array['inventory']::text[],'Module boundary with shared lookup consumers'),
  ('public','products','module',array['products']::text[],array['products']::text[],'Full rows require their owning module'),
  ('public','profiles','shared',array[]::text[],array[]::text[],'Account setup and shared teammate display'),
  ('public','project_tasks','module',array['projects']::text[],array['projects']::text[],'Module boundary with shared lookup consumers'),
  ('public','projects','module',array['projects']::text[],array['projects']::text[],'Full rows require their owning module'),
  ('public','purchase_item_warehouses','module',array['purchases']::text[],array['purchases']::text[],'Module boundary with shared lookup consumers'),
  ('public','purchase_order_items','module',array['purchases']::text[],array['purchases']::text[],'Full rows require their owning module'),
  ('public','purchase_orders','module',array['purchases']::text[],array['purchases']::text[],'Full rows require their owning module'),
  ('public','purchase_withholdings','module',array['purchases']::text[],array['purchases']::text[],'Full rows require their owning module'),
  ('public','quote_conversion_requests','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','quote_items','module',array['quotes']::text[],array['quotes']::text[],'Module boundary with shared lookup consumers'),
  ('public','quotes','module',array['quotes']::text[],array['quotes']::text[],'Full rows require their owning module'),
  ('public','record_attachments','shared',array[]::text[],array[]::text[],'Record-specific module policy plus shared attachment metadata'),
  ('public','record_notes','shared',array[]::text[],array[]::text[],'Record-specific module policy plus shared timeline'),
  ('public','reminders','module',array['automation']::text[],array['automation']::text[],'Module boundary with shared lookup consumers'),
  ('public','recurring_journal_postings','module',array['finance']::text[],array['finance']::text[],'Finance-only recurring journal postings'),
  ('public','recurring_journals','module',array['finance']::text[],array['finance']::text[],'Finance-only recurring journal templates'),
  ('public','report_deliveries','module',array['reports']::text[],array['reports']::text[],'Module boundary with shared lookup consumers'),
  ('public','report_schedules','module',array['reports']::text[],array['reports']::text[],'Module boundary with shared lookup consumers'),
  ('public','research_export_grants','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','research_exports','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','research_field_registry','shared',array[]::text[],array[]::text[],'Global export field catalog'),
  ('public','role_permissions','shared',array[]::text[],array[]::text[],'Permission lookup'),
  ('public','roles','shared',array[]::text[],array[]::text[],'Built-in and workspace role catalog'),
  ('public','saved_views','shared',array[]::text[],array[]::text[],'Own saved views across modules'),
  ('public','scheduled_replenishment_runs','module',array['inventory']::text[],array['inventory']::text[],'Module boundary with shared lookup consumers'),
  ('public','security_events','shared',array[]::text[],array[]::text[],'Staff-only security settings and cross-workspace account events'),
  ('public','stock_balances','module',array['inventory']::text[],array['inventory']::text[],'Full rows require their owning module'),
  ('public','stock_counts','module',array['inventory']::text[],array['inventory']::text[],'Module boundary with shared lookup consumers'),
  ('public','stock_document_lines','module',array['inventory']::text[],array['inventory']::text[],'Full rows require their owning module'),
  ('public','stock_documents','module',array['inventory']::text[],array['inventory']::text[],'Full rows require their owning module'),
  ('public','stock_lot_moves','module',array['inventory']::text[],array['inventory']::text[],'Full rows require their owning module'),
  ('public','stock_lots','module',array['inventory']::text[],array['inventory']::text[],'Full rows require their owning module'),
  ('public','stock_moves','module',array['inventory']::text[],array['inventory']::text[],'Full rows require their owning module'),
  ('public','stock_transfers','module',array['inventory']::text[],array['inventory']::text[],'Module boundary with shared lookup consumers'),
  ('public','subscription_occurrences','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','subscriptions','module',array['finance']::text[],array['finance']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_calls','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_campaigns','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_devices','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_dispositions','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_queue','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_recordings','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_scripts','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_settings','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','telesale_targets','module',array['telesale']::text[],array['telesale']::text[],'Module boundary with shared lookup consumers'),
  ('public','template_categories','module',array['templates']::text[],array['templates']::text[],'Module boundary with shared lookup consumers'),
  ('public','ticket_attachments','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','ticket_board_columns','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','ticket_comments','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','ticket_counters','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','ticket_events','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','ticket_notifications','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','ticket_sprints','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','ticket_time_links','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','tickets','module',array['tickets']::text[],array['tickets']::text[],'Module boundary with shared lookup consumers'),
  ('public','time_billing_requests','module',array['timesheets']::text[],array['timesheets']::text[],'Module boundary with shared lookup consumers'),
  ('public','time_entries','module',array['timesheets']::text[],array['timesheets']::text[],'Full rows require their owning module'),
  ('public','user_roles','shared',array[]::text[],array[]::text[],'Current role lookup'),
  ('public','vat_filings','module',array['finance']::text[],array['finance']::text[],'Finance-only filed tax worksheets'),
  ('public','vendor_bill_matches','module',array['purchases']::text[],array['purchases']::text[],'Module boundary with shared lookup consumers'),
  ('public','vendor_payment_run_items','module',array['purchases']::text[],array['purchases']::text[],'Module boundary with shared lookup consumers'),
  ('public','vendor_payment_runs','module',array['purchases']::text[],array['purchases']::text[],'Module boundary with shared lookup consumers'),
  ('public','vendor_return_credit_sources','module',array['purchases']::text[],array['purchases']::text[],'Module boundary with shared lookup consumers'),
  ('public','vendors','module',array['vendors']::text[],array['vendors']::text[],'Full rows require their owning module'),
  ('public','video_meeting_messages','module',array['meetings']::text[],array['meetings']::text[],'Module boundary with shared lookup consumers'),
  ('public','video_meeting_participants','module',array['meetings']::text[],array['meetings']::text[],'Module boundary with shared lookup consumers'),
  ('public','video_meeting_recordings','module',array['meetings']::text[],array['meetings']::text[],'Module boundary with shared lookup consumers'),
  ('public','video_meeting_settings','module',array['meetings']::text[],array['meetings']::text[],'Module boundary with shared lookup consumers'),
  ('public','video_meeting_signals','module',array['meetings']::text[],array['meetings']::text[],'Module boundary with shared lookup consumers'),
  ('public','video_meeting_turn_secrets','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','video_meetings','module',array['meetings']::text[],array['meetings']::text[],'Full rows require their owning module'),
  ('public','warehouse_reorder_rules','module',array['inventory']::text[],array['inventory']::text[],'Module boundary with shared lookup consumers'),
  ('public','warehouses','module',array['inventory']::text[],array['inventory']::text[],'Full rows require their owning module'),
  ('public','work_proposals','module',array['work']::text[],array['work']::text[],'Module boundary with shared lookup consumers'),
  ('public','work_routing','module',array['projects']::text[],array['projects']::text[],'Module boundary with shared lookup consumers'),
  ('public','work_routing_budgets','module',array['projects']::text[],array['projects']::text[],'Module boundary with shared lookup consumers'),
  ('public','work_routing_overrides','module',array['projects']::text[],array['projects']::text[],'Module boundary with shared lookup consumers'),
  ('public','workspace_requests','server_only',array[]::text[],array[]::text[],'No direct API access; existing RPC or server-only policies remain'),
  ('public','workspace_sso','shared',array[]::text[],array[]::text[],'Owner-only sign-in settings');

create function private.has_any_module(p_org uuid, p_modules text[])
returns boolean language sql stable security definer set search_path = '' as $$
  select private.is_org_member(p_org) and exists (
    select 1 from unnest(public.my_permissions(p_org)) permission
    where permission = any (select module || ':access' from unnest(p_modules) module)
  );
$$;
revoke all on function private.has_any_module(uuid,text[]) from public,anon,service_role;
grant execute on function private.has_any_module(uuid,text[]) to authenticated;

do $$
declare rule record; relation regclass;
begin
  for rule in select * from private.guardrail_table_rules loop
    relation := format('%I.%I', rule.schema_name, rule.table_name)::regclass;
    execute format('create policy guardrail_session on %s as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', relation);
    if rule.access_kind = 'module' then
      execute format('create policy guardrail_module_read on %s as restrictive for select to authenticated using (private.has_any_module(org_id,%L::text[]))', relation,rule.read_modules);
      execute format('create policy guardrail_module_insert on %s as restrictive for insert to authenticated with check (private.has_any_module(org_id,%L::text[]))', relation,rule.write_modules);
      execute format('create policy guardrail_module_update on %s as restrictive for update to authenticated using (private.has_any_module(org_id,%L::text[])) with check (private.has_any_module(org_id,%L::text[]))', relation,rule.write_modules,rule.write_modules);
      execute format('create policy guardrail_module_delete on %s as restrictive for delete to authenticated using (private.has_any_module(org_id,%L::text[]))', relation,rule.write_modules);
    end if;
  end loop;
end;
$$;

create function private.record_module_allowed(p_org uuid,p_type public.record_type)
returns boolean language sql stable security definer set search_path = '' as $$
  select private.has_any_module(p_org, array[case p_type
    when 'client' then 'clients' when 'deal' then 'deals' when 'quote' then 'quotes'
    when 'invoice' then 'finance' when 'project' then 'projects' when 'subscription' then 'finance'
    when 'vendor' then 'vendors' when 'purchase_order' then 'purchases' when 'expense_claim' then 'expenses'
    else null end]);
$$;
revoke all on function private.record_module_allowed(uuid,public.record_type) from public,anon,service_role;
grant execute on function private.record_module_allowed(uuid,public.record_type) to authenticated;
create policy guardrail_record_module on public.record_notes as restrictive for all to authenticated
  using(private.record_module_allowed(org_id,record_type)) with check(private.record_module_allowed(org_id,record_type));
create policy guardrail_record_module on public.record_attachments as restrictive for all to authenticated
  using(private.record_module_allowed(org_id,record_type)) with check(private.record_module_allowed(org_id,record_type));
create policy guardrail_record_module on public.activities as restrictive for all to authenticated
  using(record_type is null or private.record_module_allowed(org_id,record_type))
  with check(record_type is null or private.record_module_allowed(org_id,record_type));

create policy guardrail_row_module on public.ai_outputs as restrictive for all to authenticated
  using(private.has_any_module(org_id,array[case
    when entity='deal' then 'deals'
    when entity='meeting' and kind='meeting_intake' then 'intake'
    else null end]))
  with check(private.has_any_module(org_id,array[case
    when entity='deal' then 'deals'
    when entity='meeting' and kind='meeting_intake' then 'intake'
    else null end]));
create policy guardrail_row_module on public.document_sections as restrictive for all to authenticated
  using(private.has_any_module(org_id,array[case
    when quote_id is not null then 'quotes' when invoice_id is not null then 'finance'
    when purchase_order_id is not null then 'purchases' else null end]))
  with check(private.has_any_module(org_id,array[case
    when quote_id is not null then 'quotes' when invoice_id is not null then 'finance'
    when purchase_order_id is not null then 'purchases' else null end]));
create policy guardrail_row_module on public.document_public_refs as restrictive for all to authenticated
  using(private.has_any_module(org_id,array[case kind
    when 'quote' then 'quotes' when 'invoice' then 'finance' when 'purchase_order' then 'purchases'
    when 'receipt' then 'inventory' when 'delivery' then 'inventory' else null end]))
  with check(private.has_any_module(org_id,array[case kind
    when 'quote' then 'quotes' when 'invoice' then 'finance' when 'purchase_order' then 'purchases'
    when 'receipt' then 'inventory' when 'delivery' then 'inventory' else null end]));
create policy guardrail_row_module on public.ocr_documents as restrictive for all to authenticated
  using(private.record_module_allowed(org_id,record_type)) with check(private.record_module_allowed(org_id,record_type));
