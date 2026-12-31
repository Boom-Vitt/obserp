-- Session-local catalog facts shared by the CI check and audit report.
create or replace temp view schema_audit_tables as
select c.oid as table_oid, n.nspname as schema_name, c.relname as table_name
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
where c.relkind in ('r', 'p')
  and n.nspname !~ '^pg_'
  and n.nspname not in (
    'information_schema', 'auth', 'storage', 'extensions', 'supabase_migrations', 'supabase_functions',
    'realtime', '_realtime', 'graphql', 'graphql_public', 'vault',
    'pgsodium', 'pgsodium_masks', 'net', 'pgbouncer'
  )
  and not exists (
    select 1 from pg_catalog.pg_depend d
    where d.classid = 'pg_catalog.pg_class'::regclass
      and d.objid = c.oid and d.deptype = 'e'
  );

create or replace temp view schema_audit_foreign_keys as
select t.*, fk.oid as constraint_oid, fk.conname as constraint_name,
  fk.conkey as column_numbers,
  pg_catalog.pg_get_constraintdef(fk.oid) as definition,
  array(
    select a.attname::text from unnest(fk.conkey) with ordinality k(attnum, position)
    join pg_catalog.pg_attribute a on a.attrelid = t.table_oid and a.attnum = k.attnum
    order by k.position
  ) as columns,
  array(
    select ic.relname::text
    from pg_catalog.pg_index i
    join pg_catalog.pg_class ic on ic.oid = i.indexrelid
    join pg_catalog.pg_am am on am.oid = ic.relam
    where i.indrelid = t.table_oid
      and am.amname = 'btree'
      and i.indisvalid and i.indisready and i.indislive
      and i.indpred is null
      and i.indnkeyatts >= cardinality(fk.conkey)
      -- FK lookups constrain every column by equality, so prefix order may differ.
      and (i.indkey::smallint[])[0:cardinality(fk.conkey)-1] @> fk.conkey
    order by ic.relname
  ) as supporting_indexes
from schema_audit_tables t
join pg_catalog.pg_constraint fk on fk.conrelid = t.table_oid and fk.contype = 'f';
