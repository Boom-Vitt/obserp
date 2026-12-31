# Baseline FK index gaps

Snapshot: migration set ending `20261111120100_crm_inbox_runtime.sql`, base revision `929b1e35`. Captured from an isolated PostgreSQL 15 replay on 2026-11-12.

The catalog found 170 FK constraints without qualifying indexes. Migration `20261112010000_foreign_key_indexes.sql` adds 168 indexes. A longer index also supplies the leading `org_id` prefix for `lead_submissions` and `vendor_return_credit_sources`.

| Table | FK constraint | FK columns | Added supporting index |
| --- | --- | --- | --- |
| `public.activities` | `activities_client_id_fkey_tenant` | `org_id, client_id` | `activities_org_id_client_id_fk_idx` |
| `public.activities` | `activities_completed_by_fkey` | `completed_by` | `activities_completed_by_fk_idx` |
| `public.activities` | `activities_deal_id_fkey_tenant` | `org_id, deal_id` | `activities_org_id_deal_id_fk_idx` |
| `public.activities` | `activities_owner_fkey` | `owner` | `activities_owner_fk_idx` |
| `public.agent_conversations` | `agent_conversations_user_id_fkey` | `user_id` | `agent_conversations_user_id_fk_idx` |
| `public.agent_memories` | `agent_memories_user_id_fkey` | `user_id` | `agent_memories_user_id_fk_idx` |
| `public.agent_memory_proposals` | `agent_memory_proposals_conversation_id_org_id_user_id_fkey` | `conversation_id, org_id, user_id` | `agent_memory_proposals_conversation_id_org_id_user_id_fk_idx` |
| `public.agent_memory_proposals` | `agent_memory_proposals_user_id_fkey` | `user_id` | `agent_memory_proposals_user_id_fk_idx` |
| `public.agent_ocr_results` | `agent_ocr_results_user_id_fkey` | `user_id` | `agent_ocr_results_user_id_fk_idx` |
| `public.ai_outputs` | `ai_outputs_created_by_fkey` | `created_by` | `ai_outputs_created_by_fk_idx` |
| `public.audit_crosschecks` | `audit_crosschecks_assigned_to_fkey` | `assigned_to` | `audit_crosschecks_assigned_to_fk_idx` |
| `public.audit_crosschecks` | `audit_crosschecks_org_id_document_id_fkey` | `org_id, document_id` | `audit_crosschecks_org_id_document_id_fk_idx` |
| `public.audit_log` | `audit_log_actor_id_fkey` | `actor_id` | `audit_log_actor_id_fk_idx` |
| `public.automation_templates` | `automation_templates_category_id_fkey_tenant` | `org_id, category_id` | `automation_templates_org_id_category_id_fk_idx` |
| `public.clients` | `clients_owner_fkey` | `owner` | `clients_owner_fk_idx` |
| `public.company_game_sessions` | `company_game_sessions_user_id_fkey` | `user_id` | `company_game_sessions_user_id_fk_idx` |
| `public.company_game_solutions` | `company_game_solutions_org_id_session_id_fkey` | `org_id, session_id` | `company_game_solutions_org_id_session_id_fk_idx` |
| `public.company_points_ledger` | `company_points_ledger_org_id_session_id_fkey` | `org_id, session_id` | `company_points_ledger_org_id_session_id_fk_idx` |
| `public.company_points_ledger` | `company_points_ledger_user_id_fkey` | `user_id` | `company_points_ledger_user_id_fk_idx` |
| `public.company_quiz_answers` | `company_quiz_answers_org_id_question_id_fkey` | `org_id, question_id` | `company_quiz_answers_org_id_question_id_fk_idx` |
| `public.company_ranking_opt_out` | `company_ranking_opt_out_user_id_fkey` | `user_id` | `company_ranking_opt_out_user_id_fk_idx` |
| `public.contacts` | `contacts_client_id_fkey_tenant` | `org_id, client_id` | `contacts_org_id_client_id_fk_idx` |
| `public.costs` | `costs_expense_claim_tenant_fkey` | `org_id, expense_claim_id` | `costs_org_id_expense_claim_id_fk_idx` |
| `public.costs` | `costs_project_id_fkey_tenant` | `org_id, project_id` | `costs_org_id_project_id_fk_idx` |
| `public.costs` | `costs_vendor_match_fkey` | `org_id, vendor_bill_match_id, vendor_id, purchase_order_id` | `costs_org_id_vendor_bill_match_id_vendor_id_purchase_afb5b8621b` |
| `public.costs` | `costs_vendor_tenant_fkey` | `org_id, vendor_id` | `costs_org_id_vendor_id_fk_idx` |
| `public.credit_note_lines` | `credit_note_lines_org_id_invoice_item_id_fkey` | `org_id, invoice_item_id` | `credit_note_lines_org_id_invoice_item_id_fk_idx` |
| `public.credit_notes` | `credit_notes_issued_by_fkey` | `issued_by` | `credit_notes_issued_by_fk_idx` |
| `public.credit_notes` | `credit_notes_org_id_invoice_id_fkey` | `org_id, invoice_id` | `credit_notes_org_id_invoice_id_fk_idx` |
| `public.deals` | `deals_client_id_fkey_tenant` | `org_id, client_id` | `deals_org_id_client_id_fk_idx` |
| `public.deals` | `deals_lost_reason_tenant_fkey` | `org_id, lost_reason_id` | `deals_org_id_lost_reason_id_fk_idx` |
| `public.deals` | `deals_owner_fkey` | `owner` | `deals_owner_fk_idx` |
| `public.document_public_refs` | `document_public_refs_created_by_fkey` | `created_by` | `document_public_refs_created_by_fk_idx` |
| `public.document_sections` | `document_sections_org_id_invoice_id_fkey` | `org_id, invoice_id` | `document_sections_org_id_invoice_id_fk_idx` |
| `public.document_sections` | `document_sections_org_id_purchase_order_id_fkey` | `org_id, purchase_order_id` | `document_sections_org_id_purchase_order_id_fk_idx` |
| `public.document_sections` | `document_sections_org_id_quote_id_fkey` | `org_id, quote_id` | `document_sections_org_id_quote_id_fk_idx` |
| `public.draft_close_acceptance_requests` | `draft_close_acceptance_requests_org_id_fkey` | `org_id` | `draft_close_acceptance_requests_org_id_fk_idx` |
| `public.expense_claims` | `expense_claims_decided_by_fkey` | `decided_by` | `expense_claims_decided_by_fk_idx` |
| `public.expense_claims` | `expense_claims_employee_fkey` | `employee` | `expense_claims_employee_fk_idx` |
| `public.expense_lines` | `expense_lines_org_id_project_id_fkey` | `org_id, project_id` | `expense_lines_org_id_project_id_fk_idx` |
| `public.finance_lock_reopen_requests` | `finance_lock_reopen_requests_org_id_fkey` | `org_id` | `finance_lock_reopen_requests_org_id_fk_idx` |
| `public.inbox_credentials` | `inbox_credentials_org_id_id_fkey` | `org_id, id` | `inbox_credentials_org_id_id_fk_idx` |
| `public.inbox_identities` | `inbox_identities_org_id_connection_id_fkey` | `org_id, connection_id` | `inbox_identities_org_id_connection_id_fk_idx` |
| `public.inbox_messages` | `inbox_messages_created_by_fkey` | `created_by` | `inbox_messages_created_by_fk_idx` |
| `public.inbox_messages` | `inbox_messages_org_id_identity_id_connection_id_fkey` | `org_id, identity_id, connection_id` | `inbox_messages_org_id_identity_id_connection_id_fk_idx` |
| `public.inbox_notes` | `inbox_notes_created_by_fkey` | `created_by` | `inbox_notes_created_by_fk_idx` |
| `public.inbox_notes` | `inbox_notes_org_id_thread_id_fkey` | `org_id, thread_id` | `inbox_notes_org_id_thread_id_fk_idx` |
| `public.inbox_oauth_states` | `inbox_oauth_states_actor_id_fkey` | `actor_id` | `inbox_oauth_states_actor_id_fk_idx` |
| `public.inbox_oauth_states` | `inbox_oauth_states_org_id_connection_id_fkey` | `org_id, connection_id` | `inbox_oauth_states_org_id_connection_id_fk_idx` |
| `public.inbox_raw_events` | `inbox_raw_events_org_id_connection_id_fkey` | `org_id, connection_id` | `inbox_raw_events_org_id_connection_id_fk_idx` |
| `public.inbox_reads` | `inbox_reads_org_id_thread_id_fkey` | `org_id, thread_id` | `inbox_reads_org_id_thread_id_fk_idx` |
| `public.inbox_reads` | `inbox_reads_org_id_user_id_fkey` | `org_id, user_id` | `inbox_reads_org_id_user_id_fk_idx` |
| `public.inbox_threads` | `inbox_threads_org_id_assigned_to_fkey` | `org_id, assigned_to` | `inbox_threads_org_id_assigned_to_fk_idx` |
| `public.inbox_threads` | `inbox_threads_org_id_contact_id_fkey` | `org_id, contact_id` | `inbox_threads_org_id_contact_id_fk_idx` |
| `public.inbox_threads` | `inbox_threads_org_id_deal_id_fkey` | `org_id, deal_id` | `inbox_threads_org_id_deal_id_fk_idx` |
| `public.inbox_threads` | `inbox_threads_org_id_invoice_id_fkey` | `org_id, invoice_id` | `inbox_threads_org_id_invoice_id_fk_idx` |
| `public.inbox_threads` | `inbox_threads_org_id_quote_id_fkey` | `org_id, quote_id` | `inbox_threads_org_id_quote_id_fk_idx` |
| `public.invitations` | `invitations_accepted_by_fkey` | `accepted_by` | `invitations_accepted_by_fk_idx` |
| `public.invitations` | `invitations_invited_by_fkey` | `invited_by` | `invitations_invited_by_fk_idx` |
| `public.invoice_issue_requests` | `invoice_issue_requests_org_id_invoice_id_fkey` | `org_id, invoice_id` | `invoice_issue_requests_org_id_invoice_id_fk_idx` |
| `public.invoice_issue_requests` | `invoice_issue_requests_org_id_snapshot_id_fkey` | `org_id, snapshot_id` | `invoice_issue_requests_org_id_snapshot_id_fk_idx` |
| `public.invoice_items` | `invoice_items_invoice_tenant_fkey` | `org_id, invoice_id` | `invoice_items_org_id_invoice_id_fk_idx` |
| `public.invoice_items` | `invoice_items_product_tenant_fkey` | `org_id, product_id` | `invoice_items_org_id_product_id_fk_idx` |
| `public.invoice_items` | `invoice_items_quote_item_tenant` | `org_id, quote_item_id` | `invoice_items_org_id_quote_item_id_fk_idx` |
| `public.invoice_line_stock` | `invoice_line_stock_org_id_invoice_id_fkey` | `org_id, invoice_id` | `invoice_line_stock_org_id_invoice_id_fk_idx` |
| `public.invoice_snapshots` | `invoice_snapshots_issued_by_fkey` | `issued_by` | `invoice_snapshots_issued_by_fk_idx` |
| `public.invoices` | `invoice_snapshot_tenant` | `org_id, issued_snapshot_id` | `invoices_org_id_issued_snapshot_id_fk_idx` |
| `public.invoices` | `invoices_client_tenant_fkey` | `org_id, client_id` | `invoices_org_id_client_id_fk_idx` |
| `public.invoices` | `invoices_project_id_fkey_tenant` | `org_id, project_id` | `invoices_org_id_project_id_fk_idx` |
| `public.invoices` | `invoices_source_milestone_tenant` | `org_id, source_milestone_id` | `invoices_org_id_source_milestone_id_fk_idx` |
| `public.invoices` | `invoices_source_quote_tenant` | `org_id, source_quote_id` | `invoices_org_id_source_quote_id_fk_idx` |
| `public.invoices` | `invoices_subscription_tenant` | `org_id, source_subscription_id` | `invoices_org_id_source_subscription_id_fk_idx` |
| `public.journal_entries` | `journal_entries_created_by_fkey` | `created_by` | `journal_entries_created_by_fk_idx` |
| `public.journal_entries` | `journal_entries_source_credit` | `org_id, source_credit_note_id` | `journal_entries_org_id_source_credit_note_id_fk_idx` |
| `public.journal_entries` | `journal_entries_source_invoice` | `org_id, source_invoice_id` | `journal_entries_org_id_source_invoice_id_fk_idx` |
| `public.journal_entries` | `journal_entries_source_payment` | `org_id, source_payment_id` | `journal_entries_org_id_source_payment_id_fk_idx` |
| `public.journal_lines` | `journal_lines_org_id_entry_id_fkey` | `org_id, entry_id` | `journal_lines_org_id_entry_id_fk_idx` |
| `public.lead_forms` | `lead_forms_default_owner_org_id_fkey` | `default_owner, org_id` | `lead_forms_default_owner_org_id_fk_idx` |
| `public.lead_submissions` | `lead_submissions_org_id_client_id_fkey` | `org_id, client_id` | `lead_submissions_org_id_client_id_fk_idx` |
| `public.lead_submissions` | `lead_submissions_org_id_deal_id_fkey` | `org_id, deal_id` | `lead_submissions_org_id_deal_id_fk_idx` |
| `public.lead_submissions` | `lead_submissions_org_id_fkey` | `org_id` | `lead_submissions_org_id_client_id_fk_idx` |
| `public.lead_submissions` | `lead_submissions_org_id_form_id_fkey` | `org_id, form_id` | `lead_submissions_org_id_form_id_fk_idx` |
| `public.milestones` | `milestones_project_id_fkey_tenant` | `org_id, project_id` | `milestones_org_id_project_id_fk_idx` |
| `public.milestones` | `milestones_source_quote_tenant` | `org_id, source_quote_id` | `milestones_org_id_source_quote_id_fk_idx` |
| `public.mobile_devices` | `mobile_devices_user_id_fkey` | `user_id` | `mobile_devices_user_id_fk_idx` |
| `public.mobile_pairings` | `mobile_pairings_created_by_fkey` | `created_by` | `mobile_pairings_created_by_fk_idx` |
| `public.mobile_pairings` | `mobile_pairings_org_id_fkey` | `org_id` | `mobile_pairings_org_id_fk_idx` |
| `public.network_devices` | `network_devices_created_by_fkey` | `created_by` | `network_devices_created_by_fk_idx` |
| `public.network_policy` | `network_policy_updated_by_fkey` | `updated_by` | `network_policy_updated_by_fk_idx` |
| `public.ocr_documents` | `ocr_documents_created_by_fkey` | `created_by` | `ocr_documents_created_by_fk_idx` |
| `public.ocr_documents` | `ocr_documents_org_id_attachment_id_fkey` | `org_id, attachment_id` | `ocr_documents_org_id_attachment_id_fk_idx` |
| `public.ocr_documents` | `ocr_documents_org_id_raster_attachment_id_fkey` | `org_id, raster_attachment_id` | `ocr_documents_org_id_raster_attachment_id_fk_idx` |
| `public.outbound_events` | `outbound_reminder_tenant` | `org_id, reminder_id` | `outbound_events_org_id_reminder_id_fk_idx` |
| `public.payment_claims` | `payment_claims_org_id_client_id_fkey` | `org_id, client_id` | `payment_claims_org_id_client_id_fk_idx` |
| `public.payment_claims` | `payment_claims_org_id_invoice_id_fkey` | `org_id, invoice_id` | `payment_claims_org_id_invoice_id_fk_idx` |
| `public.payment_claims` | `payment_claims_org_id_payment_id_fkey` | `org_id, payment_id` | `payment_claims_org_id_payment_id_fk_idx` |
| `public.payment_claims` | `payment_claims_reviewed_by_fkey` | `reviewed_by` | `payment_claims_reviewed_by_fk_idx` |
| `public.payment_claims` | `payment_claims_submitted_by_fkey` | `submitted_by` | `payment_claims_submitted_by_fk_idx` |
| `public.payments` | `payment_refund_tenant` | `org_id, refund_of` | `payments_org_id_refund_of_fk_idx` |
| `public.payments` | `payment_reversal_tenant` | `org_id, reversal_of` | `payments_org_id_reversal_of_fk_idx` |
| `public.payments` | `payments_invoice_tenant_fkey` | `org_id, invoice_id` | `payments_org_id_invoice_id_fk_idx` |
| `public.payments` | `payments_reconciled_tenant` | `org_id, reconciled_payment_id` | `payments_org_id_reconciled_payment_id_fk_idx` |
| `public.payments` | `payments_verified_by_fkey` | `verified_by` | `payments_verified_by_fk_idx` |
| `public.portal_claim_requests` | `portal_claim_requests_org_id_result_fkey` | `org_id, result` | `portal_claim_requests_org_id_result_fk_idx` |
| `public.product_vendor_lead_times` | `product_vendor_lead_times_org_id_vendor_id_fkey` | `org_id, vendor_id` | `product_vendor_lead_times_org_id_vendor_id_fk_idx` |
| `public.products` | `products_default_vendor_tenant_fkey` | `org_id, default_vendor_id` | `products_org_id_default_vendor_id_fk_idx` |
| `public.project_tasks` | `project_tasks_assignee_fkey` | `assignee` | `project_tasks_assignee_fk_idx` |
| `public.project_tasks` | `project_tasks_project_id_fkey_tenant` | `org_id, project_id` | `project_tasks_org_id_project_id_fk_idx` |
| `public.projects` | `projects_client_id_fkey_tenant` | `org_id, client_id` | `projects_org_id_client_id_fk_idx` |
| `public.projects` | `projects_deal_id_fkey_tenant` | `org_id, deal_id` | `projects_org_id_deal_id_fk_idx` |
| `public.projects` | `projects_owner_fkey` | `owner` | `projects_owner_fk_idx` |
| `public.projects` | `projects_source_quote_tenant` | `org_id, source_quote_id` | `projects_org_id_source_quote_id_fk_idx` |
| `public.purchase_order_items` | `purchase_order_items_org_id_product_id_fkey` | `org_id, product_id` | `purchase_order_items_org_id_product_id_fk_idx` |
| `public.purchase_orders` | `purchase_orders_approved_by_fkey` | `approved_by` | `purchase_orders_approved_by_fk_idx` |
| `public.purchase_orders` | `purchase_orders_created_by_fkey` | `created_by` | `purchase_orders_created_by_fk_idx` |
| `public.quote_conversion_requests` | `quote_conversion_requests_org_id_invoice_id_fkey` | `org_id, invoice_id` | `quote_conversion_requests_org_id_invoice_id_fk_idx` |
| `public.quote_conversion_requests` | `quote_conversion_requests_org_id_quote_id_fkey` | `org_id, quote_id` | `quote_conversion_requests_org_id_quote_id_fk_idx` |
| `public.quote_items` | `quote_items_product_tenant_fkey` | `org_id, product_id` | `quote_items_org_id_product_id_fk_idx` |
| `public.quote_items` | `quote_items_quote_id_fkey_tenant` | `org_id, quote_id` | `quote_items_org_id_quote_id_fk_idx` |
| `public.quotes` | `quotes_client_id_fkey_tenant` | `org_id, client_id` | `quotes_org_id_client_id_fk_idx` |
| `public.quotes` | `quotes_converted_invoice_tenant` | `org_id, converted_invoice_id` | `quotes_org_id_converted_invoice_id_fk_idx` |
| `public.quotes` | `quotes_deal_client_fkey` | `org_id, deal_id, client_id` | `quotes_org_id_deal_id_client_id_fk_idx` |
| `public.quotes` | `quotes_owner_fkey` | `owner` | `quotes_owner_fk_idx` |
| `public.quotes` | `quotes_project_id_fkey_tenant` | `org_id, project_id` | `quotes_org_id_project_id_fk_idx` |
| `public.record_attachments` | `record_attachments_uploaded_by_fkey` | `uploaded_by` | `record_attachments_uploaded_by_fk_idx` |
| `public.record_notes` | `record_notes_author_fkey` | `author` | `record_notes_author_fk_idx` |
| `public.saved_views` | `saved_views_user_id_fkey` | `user_id` | `saved_views_user_id_fk_idx` |
| `public.scheduled_replenishment_runs` | `scheduled_replenishment_runs_org_id_purchase_order_id_fkey` | `org_id, purchase_order_id` | `scheduled_replenishment_runs_org_id_purchase_order_id_fk_idx` |
| `public.scheduled_replenishment_runs` | `scheduled_replenishment_runs_org_id_vendor_id_fkey` | `org_id, vendor_id` | `scheduled_replenishment_runs_org_id_vendor_id_fk_idx` |
| `public.stock_balances` | `stock_balances_org_id_warehouse_id_fkey` | `org_id, warehouse_id` | `stock_balances_org_id_warehouse_id_fk_idx` |
| `public.stock_counts` | `stock_counts_org_id_product_id_fkey` | `org_id, product_id` | `stock_counts_org_id_product_id_fk_idx` |
| `public.stock_counts` | `stock_counts_org_id_warehouse_id_fkey` | `org_id, warehouse_id` | `stock_counts_org_id_warehouse_id_fk_idx` |
| `public.stock_document_lines` | `stock_document_lines_org_id_product_id_fkey` | `org_id, product_id` | `stock_document_lines_org_id_product_id_fk_idx` |
| `public.stock_documents` | `stock_documents_created_by_fkey` | `created_by` | `stock_documents_created_by_fk_idx` |
| `public.stock_documents` | `stock_documents_org_id_warehouse_id_fkey` | `org_id, warehouse_id` | `stock_documents_org_id_warehouse_id_fk_idx` |
| `public.stock_moves` | `stock_moves_created_by_fkey` | `created_by` | `stock_moves_created_by_fk_idx` |
| `public.stock_moves` | `stock_moves_document_tenant_fkey` | `org_id, document_id` | `stock_moves_org_id_document_id_fk_idx` |
| `public.stock_moves` | `stock_moves_org_id_warehouse_id_fkey` | `org_id, warehouse_id` | `stock_moves_org_id_warehouse_id_fk_idx` |
| `public.stock_moves` | `stock_moves_return_tenant_fkey` | `org_id, return_of_move_id` | `stock_moves_org_id_return_of_move_id_fk_idx` |
| `public.stock_transfers` | `stock_transfers_created_by_fkey` | `created_by` | `stock_transfers_created_by_fk_idx` |
| `public.stock_transfers` | `stock_transfers_org_id_from_warehouse_id_fkey` | `org_id, from_warehouse_id` | `stock_transfers_org_id_from_warehouse_id_fk_idx` |
| `public.stock_transfers` | `stock_transfers_org_id_product_id_fkey` | `org_id, product_id` | `stock_transfers_org_id_product_id_fk_idx` |
| `public.stock_transfers` | `stock_transfers_org_id_to_warehouse_id_fkey` | `org_id, to_warehouse_id` | `stock_transfers_org_id_to_warehouse_id_fk_idx` |
| `public.subscriptions` | `subscriptions_client_id_fkey_tenant` | `org_id, client_id` | `subscriptions_org_id_client_id_fk_idx` |
| `public.subscriptions` | `subscriptions_product_tenant` | `org_id, product_id` | `subscriptions_org_id_product_id_fk_idx` |
| `public.subscriptions` | `subscriptions_project_id_fkey_tenant` | `org_id, project_id` | `subscriptions_org_id_project_id_fk_idx` |
| `public.telesale_calls` | `telesale_calls_agent_id_fkey` | `agent_id` | `telesale_calls_agent_id_fk_idx` |
| `public.telesale_calls` | `telesale_calls_org_id_client_id_fkey` | `org_id, client_id` | `telesale_calls_org_id_client_id_fk_idx` |
| `public.telesale_calls` | `telesale_calls_org_id_contact_id_fkey` | `org_id, contact_id` | `telesale_calls_org_id_contact_id_fk_idx` |
| `public.telesale_calls` | `telesale_calls_org_id_deal_id_fkey` | `org_id, deal_id` | `telesale_calls_org_id_deal_id_fk_idx` |
| `public.telesale_calls` | `telesale_calls_org_id_follow_up_activity_id_fkey` | `org_id, follow_up_activity_id` | `telesale_calls_org_id_follow_up_activity_id_fk_idx` |
| `public.telesale_calls` | `telesale_calls_org_id_queue_id_fkey` | `org_id, queue_id` | `telesale_calls_org_id_queue_id_fk_idx` |
| `public.telesale_campaigns` | `telesale_campaigns_org_id_script_id_fkey` | `org_id, script_id` | `telesale_campaigns_org_id_script_id_fk_idx` |
| `public.telesale_devices` | `telesale_devices_org_id_user_id_fkey` | `org_id, user_id` | `telesale_devices_org_id_user_id_fk_idx` |
| `public.telesale_queue` | `telesale_queue_org_id_campaign_id_fkey` | `org_id, campaign_id` | `telesale_queue_org_id_campaign_id_fk_idx` |
| `public.telesale_queue` | `telesale_queue_org_id_contact_id_fkey` | `org_id, contact_id` | `telesale_queue_org_id_contact_id_fk_idx` |
| `public.telesale_recordings` | `telesale_recordings_org_id_device_id_fkey` | `org_id, device_id` | `telesale_recordings_org_id_device_id_fk_idx` |
| `public.time_billing_requests` | `time_billing_requests_org_id_invoice_id_fkey` | `org_id, invoice_id` | `time_billing_requests_org_id_invoice_id_fk_idx` |
| `public.time_billing_requests` | `time_billing_requests_org_id_project_id_fkey` | `org_id, project_id` | `time_billing_requests_org_id_project_id_fk_idx` |
| `public.time_entries` | `time_entries_invoice_item_tenant_fkey` | `org_id, invoice_item_id` | `time_entries_org_id_invoice_item_id_fk_idx` |
| `public.time_entries` | `time_entries_invoice_tenant_fkey` | `org_id, invoice_id` | `time_entries_org_id_invoice_id_fk_idx` |
| `public.time_entries` | `time_entries_project_id_fkey_tenant` | `org_id, project_id` | `time_entries_org_id_project_id_fk_idx` |
| `public.time_entries` | `time_entries_task_id_fkey_tenant` | `org_id, task_id` | `time_entries_org_id_task_id_fk_idx` |
| `public.time_entries` | `time_entries_user_id_fkey` | `user_id` | `time_entries_user_id_fk_idx` |
| `public.vendor_bill_matches` | `vendor_bill_matches_org_id_original_bill_id_vendor_id_purc_fkey` | `org_id, original_bill_id, vendor_id, purchase_order_id` | `vendor_bill_matches_org_id_original_bill_id_vendor_i_81ec3c70c1` |
| `public.vendor_bill_matches` | `vendor_bill_matches_org_id_purchase_order_id_fkey` | `org_id, purchase_order_id` | `vendor_bill_matches_org_id_purchase_order_id_fk_idx` |
| `public.vendor_return_credit_sources` | `vendor_return_credit_sources_org_id_cost_id_fkey` | `org_id, cost_id` | `vendor_return_credit_sources_org_id_cost_id_fk_idx` |
| `public.vendor_return_credit_sources` | `vendor_return_credit_sources_org_id_fkey` | `org_id` | `vendor_return_credit_sources_org_id_cost_id_fk_idx` |
| `public.vendor_return_credit_sources` | `vendor_return_credit_sources_org_id_purchase_order_item_id_fkey` | `org_id, purchase_order_item_id` | `vendor_return_credit_sources_org_id_purchase_order_i_539b250431` |
| `public.workspace_requests` | `workspace_requests_org_id_fkey` | `org_id` | `workspace_requests_org_id_fk_idx` |
