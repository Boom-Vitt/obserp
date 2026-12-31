-- Owner decision 2026-11-18: obserp no longer syncs invoices to an external
-- accounting system. Remove the sync scaffold from 20260701090000 and every
-- registry row that names it. Older migrations keep their original text.
--
-- private.module_for_table still lists both table names in its finance case.
-- The names are inert once the tables are gone, and removing them would mean
-- copying that large function here, so it is left unchanged.

delete from private.guardrail_table_rules
where schema_name = 'public' and table_name in ('accounting_connections', 'accounting_sync_map');

delete from public.privacy_classification
where table_name in ('accounting_connections', 'accounting_sync_map');

-- Their policies, triggers, indexes and grants go with the tables.
drop table public.accounting_sync_map;
drop table public.accounting_connections;

-- These enums were used only by the two tables above.
drop type public.accounting_provider;
drop type public.accounting_conn_status;
drop type public.accounting_sync_status;
