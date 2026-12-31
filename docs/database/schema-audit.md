# Schema audit and FK index enforcement

Issue #351 first slice, audited on 2026-11-12 against a disposable PostgreSQL 15 database. The migration set ends with `20261112010000_foreign_key_indexes.sql`.

The first slice covered 111 application tables and 290 foreign keys. The [catalog inventory](schema-inventory.md) is regenerated from the current migrations by `db/audit/inventory.sh`. It lists every application table with its logical domain, primary-key constraint, foreign keys and supporting indexes, and records the naming review and the domain-schema options. On 2026-11-18 it covered 335 tables and 824 foreign keys, all with primary keys, domains and index support.

`20261202050000_requisition_link_fk_index.sql` adds the index for `purchase_order_items_requisition_item_fkey`. That foreign key from the purchase requisitions module had only a partial unique index, which the rule below rejects.

The [baseline gap report](schema-fk-index-gaps.md) records the 170 foreign keys that lacked support before this migration. The migration adds 168 indexes. Two new composite indexes also cover separate foreign keys on their leading `org_id` column. It retains existing indexes, including partial indexes that may support other queries.

## Catalog scope and index rule

`db/audit/catalog.sql` reads `pg_catalog`, including tables in `public`, `private`, and future application schemas. It excludes PostgreSQL system schemas, extension-owned tables, and the explicitly named platform schemas in that file. Auth, Storage, platform migration bookkeeping, and platform function hooks remain owned by their platform. Their foreign keys are outside this application check. Application foreign keys that reference Auth are included.

Native installations additionally create `public.erp_schema_migrations` in `packaging/postgres/prelude-after-auth.sql`. It has the `filename` primary-key constraint and no foreign keys. The Supabase replay does not create that native bookkeeping table. The report includes it automatically when run on a native schema.

For a foreign key with N columns, at least one index must meet all these conditions:

- It belongs to the referencing table and uses B-tree.
- It is valid, ready, live, and has no partial predicate.
- Its first N search keys contain exactly the FK columns, in any order.
- INCLUDE columns and expression slots do not replace required search keys.

Trailing search keys, expressions, or INCLUDE columns are allowed after the complete prefix. PRIMARY KEY and UNIQUE indexes count when they match. A composite FK on `(org_id, client_id)` needs a complete prefix. An index on `(org_id, client_id)` does not support a separate FK on `client_id` alone. This conservative rule does not depend on skip scans or planner estimates. Nullable and NOT VALID foreign keys are included. Partitioned tables and attached partitions are checked too.

The catalog fields follow the PostgreSQL 15 [`pg_index` reference](https://www.postgresql.org/docs/15/catalog-pg-index.html). The prefix rule follows its [multicolumn B-tree documentation](https://www.postgresql.org/docs/15/indexes-multicolumn.html).

`check_fk_indexes.sql` prints every uncovered table, constraint, and column list, then raises an exception. `ON_ERROR_STOP` makes `psql` return a failing exit status. The catalog views exist only in the current session. They create no application API, grant, or persistent database object.

The existing `ERP core flows` CI job runs the check immediately after its unseeded migration replay. It also runs the catalog regression cases and the upgrade replay test. These checks use the job's isolated database container and do not require a remote account.

## Writing a new workspace table so the audit passes

Every table with an `org_id` needs these, and the audit and tests fail without them. The CRM tables of KAN-149 are the worked example (`20261206020000_crm_publishing.sql` shows the shape; `20261208010000_crm_rls_guardrails.sql` shows the policy forms below).

1. A row in `private.guardrail_table_rules` (`'module'`, with the table's module for reads and writes), and the restrictive policies `guardrail_session`, `workspace_sso_session`, `guardrail_module_read`, `guardrail_module_insert`, `guardrail_module_update`, `guardrail_module_delete` and `module_view`. The delete guard is required even if the API role has no DELETE privilege.
2. Write each restrictive policy in the once-per-statement form, never as a per-row helper call (a per-row call cost about 1.2 ms a row on the CRM tables):
   - `workspace_sso_session`: `org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[])`
   - `guardrail_module_*`: `org_id = any ((select private.module_org_ids('{module}'::text[]))::uuid[])`
   - `module_view`: `org_id = any ((select private.module_action_org_ids('module'::text, 'access'::text))::uuid[])`
   - a membership test in a permissive policy: `org_id = any ((select private.member_org_ids())::uuid[])`
3. An index that leads with every foreign key's columns (`<table>_<columns>_fk_idx`), and the table in `db/audit/domains.sql`.
4. `db/tests/rls_initplan_parity.sql` fails when a policy calls `has_any_module`, `has_module_action`, `workspace_sso_allowed` or `record_module_allowed` per row. `check_rls.sql` still accepts the per-row spelling, so this test is the one that catches it. Run these before pushing, especially while hosted CI is unavailable: `rls_initplan_parity.sql`, `crm_guardrails.sql` (copy it for a new table), `rls_module_matrix.sql`, `check_rls.sql`, `check_fk_indexes.sql`, `tests/table_domains.sql`, `tests/guardrail_coverage.sql`, then `sh db/audit/inventory.sh` (native, needs OBSERP_PG_BIN).

Known remaining per-row call: the permissive read policy of the inbox and CRM tables, `private.inbox_agent(org_id)`, costs about 0.35 ms a row. It has no once-per-statement form yet.

## Naming convention and compatibility exceptions

New tables and columns use `snake_case`. Tables use plural names. Foreign keys use `<entity>_id`, including `org_id` for tenant scope. Mutable records use `created_at` and `updated_at`; immutable events and join tables may intentionally omit an update timestamp. New FK indexes use `<table>_<columns>_fk_idx`. Long index names use a deterministic hash suffix within PostgreSQL's 63-byte identifier limit.

Existing names remain stable in this slice. The inventory lists legacy FK columns without an `_id` suffix, including `owner`, `employee`, `assignee`, and `author`. `profiles.id` intentionally shares an Auth identity. Existing singular table names such as `audit_log` and `network_policy` are compatibility exceptions. No timestamp backfill or table or column rename is included.

## Compatible step toward domain schemas

`db/audit/domains.sql` assigns every application table one logical owner. `db/audit/tests/table_domains.sql` fails the `ERP core flows` CI job when an application table has no domain or no primary-key constraint, when a table has two domains, or when the map names a table that no longer exists. These assignments are an audit classification, not a new REST schema or a data move. The current `public` and `private` tables remain the source of truth. Existing callers use public table names, RPC definitions, grants, and RLS policies, so a physical move needs a separate compatibility review.

A follow-up can move one domain at a time after checking RPC references, policies, triggers, generated types, API exposure, and native migrations. Any public compatibility view must preserve invoker RLS, required write behavior, grants, and relationship discovery. Read-only report views must preserve tenant and capability boundaries. Domain classification alone does not establish those guarantees.

The safe-rename review found no qualifying rename, so no rename migration is included. Whether to move tables into physical domain schemas is still an owner decision. The inventory lists the reasons and the options.

## Read-only report views

| Report | View | Grant | Notes |
| --- | --- | --- | --- |
| Customers with balances | `client_balances` | `authenticated` | Existing view; invoiced, paid and outstanding per client. |
| Open documents | `open_invoices` | `authenticated` | New in `20261121120000_open_invoices_report_view.sql`; invoices with outstanding balance, excluding drafts and cancelled invoices. |
| Stock on hand | `stock_on_hand` | `authenticated` | Existing view; quantity and value per product and warehouse. |

All three use `security_invoker = true`, so RLS on the base tables decides which rows a caller sees. `db/tests/open_invoices.sql` covers the new view: fake data, excluded statuses, non-member rows, and anon and authenticated grants.

## Migration and zero-data-loss evidence

The migration contains only `CREATE INDEX IF NOT EXISTS` statements. It does not update rows, replace constraints, change grants, or alter RLS. Normal index builds block writes while building each index and consume disk space. Large installations need an operator-scheduled maintenance window. This work does not apply migrations to a real installation.

Local validation replayed all 115 baseline ERP migrations without seeds. Before the new migration, `check_fk_indexes.sql` exited with code 3 and identified the expected missing indexes. `fk_index_upgrade.sql` then inserted fake organization, client, and contact rows, captured row counts for every application table and the existing constraint definitions, applied the new migration, compared them, and checked FK coverage. Its transaction rolled back. The new migration was then applied outside that test, and the same test verified idempotent replay.

The upgrade fixture has nonempty related data in three tables. Empty-table counts are checked too. It does not establish production-scale build duration, disk usage, or native Auth compatibility. Fresh Supabase replay is the PostgreSQL 15 CI validation; packaged PostgreSQL 16 and real installations require their own upgrade acceptance.

The catalog regression suite covers missing, composite, reordered, nonleading, partial, INCLUDE, expression, hash, unique, primary-key, NOT VALID, and partitioned cases. An intentionally false assertion was also run locally to confirm that `finish(true)` makes the regression command fail.

Rollback removes only the indexes added by this migration, after checking that no later change depends on them. Keep the indexes unless a measured operational problem warrants removal. Do not remove primary-key or unique constraints. A database backup and an operator-approved rollback are still required for a real upgrade.

## Reproduce on a throwaway native database

No container is used. `OBSERP_PG_BIN=<postgres bin dir> sh .github/scripts/pgtap-all.sh db/audit/check_fk_indexes.sql db/audit/tests/fk_indexes.sql db/audit/tests/fk_index_upgrade.sql db/audit/tests/table_domains.sql` builds an empty database on a random free port, replays every migration, runs the files and removes the database on exit. Then regenerate the inventory (it starts its own throwaway database):

```sh
OBSERP_PG_BIN=<postgres bin dir> sh db/audit/inventory.sh
```

The generated inventory describes the database at execution time. The baseline gap report is a retained snapshot before the index migration, not a report of remaining gaps. It can be cross-checked by running `report.sql` on the baseline migration set and comparing the missing rows with the additive migration.
