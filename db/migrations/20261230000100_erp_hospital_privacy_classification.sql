-- Register the durable ERP and HIS book columns individually so a later schema
-- change still requires a privacy review. The event bodies are not encrypted by
-- the application. HIS bodies may contain linkable billing and encounter data.
insert into public.privacy_classification
  (table_name, column_name, classification, protection, review_required)
select table_name, column_name, classification, 'unverified', true
from (values
  ('erp_book_events', 'id', 'internal'),
  ('erp_book_events', 'organization_id', 'internal'),
  ('erp_book_events', 'seq', 'internal'),
  ('erp_book_events', 'kind', 'internal'),
  ('erp_book_events', 'idempotency_key', 'internal'),
  ('erp_book_events', 'payload', 'sensitive'),
  ('erp_book_events', 'created_at', 'internal'),
  ('erp_closed_periods', 'organization_id', 'internal'),
  ('erp_closed_periods', 'period_ym', 'internal'),
  ('erp_closed_periods', 'lock_date', 'internal'),
  ('erp_closed_periods', 'closed_at', 'internal'),
  ('erp_closed_periods', 'event_seq', 'internal'),
  ('erp_journal_entries', 'organization_id', 'internal'),
  ('erp_journal_entries', 'entry_id', 'internal'),
  ('erp_journal_entries', 'entry_date', 'internal'),
  ('erp_journal_entries', 'memo', 'personal'),
  ('erp_journal_entries', 'total_satang', 'internal'),
  ('erp_journal_entries', 'posted_at', 'internal'),
  ('erp_journal_entries', 'reversal_of', 'internal'),
  ('erp_journal_entries', 'event_seq', 'internal'),
  ('erp_journal_lines', 'organization_id', 'internal'),
  ('erp_journal_lines', 'entry_id', 'internal'),
  ('erp_journal_lines', 'line_no', 'internal'),
  ('erp_journal_lines', 'account', 'internal'),
  ('erp_journal_lines', 'debit_satang', 'internal'),
  ('erp_journal_lines', 'credit_satang', 'internal'),
  ('hospital_his_events', 'id', 'internal'),
  ('hospital_his_events', 'organization_id', 'internal'),
  ('hospital_his_events', 'seq', 'internal'),
  ('hospital_his_events', 'kind', 'internal'),
  ('hospital_his_events', 'hospital_id', 'internal'),
  ('hospital_his_events', 'sending_app', 'internal'),
  ('hospital_his_events', 'message_control_id', 'personal'),
  ('hospital_his_events', 'business_date', 'internal'),
  ('hospital_his_events', 'entry_ref', 'internal'),
  ('hospital_his_events', 'net_satang', 'internal'),
  ('hospital_his_events', 'payload', 'health'),
  ('hospital_his_events', 'created_at', 'internal')
) as columns(table_name, column_name, classification)
on conflict (table_name, column_name) do nothing;
