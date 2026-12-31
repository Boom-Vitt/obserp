-- Session-local row level security facts for every relation the REST API can serve.
-- Exposed schemas: the API-facing schemas the pgTAP stack creates (pg-shape.sql).
create or replace temp view schema_audit_rls_exposed as
select c.oid as relation_oid, n.nspname as schema_name, c.relname as relation_name,
  c.relkind, c.relrowsecurity, c.reloptions
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
where n.nspname in ('public', 'graphql_public')
  and c.relkind in ('r', 'p', 'v', 'm', 'f')
  and not exists (
    select 1 from pg_catalog.pg_depend d
    where d.classid = 'pg_catalog.pg_class'::regclass
      and d.objid = c.oid and d.deptype = 'e'
  )
  -- The native installation's migration journal (packaging/postgres/prelude-after-auth.sql) is owner-only;
  -- it counts as exposed again the moment an API role can touch it.
  and not (n.nspname = 'public' and c.relname = 'erp_schema_migrations' and c.relkind = 'r'
    and not exists (
      select 1 from pg_catalog.pg_roles r
      where r.rolname in ('anon', 'authenticated')
        and (
          pg_catalog.has_table_privilege(r.oid, c.oid, 'select, insert, update, delete, truncate, references, trigger')
          or pg_catalog.has_any_column_privilege(r.oid, c.oid, 'select, insert, update, references')
        )
    ));

create or replace temp view schema_audit_rls_gaps as
with policies as (
  select e.*, p.polname, p.polcmd, p.polroles,
    pg_catalog.pg_get_expr(p.polqual, p.polrelid) as using_expr,
    pg_catalog.pg_get_expr(p.polwithcheck, p.polrelid) as check_expr
  from schema_audit_rls_exposed e
  join pg_catalog.pg_policy p on p.polrelid = e.relation_oid
  -- A restrictive policy can only remove access, so only permissive policies can open a table.
  where p.polpermissive
)
select schema_name, relation_name, 'row level security is disabled' as gap
from schema_audit_rls_exposed where relkind in ('r', 'p') and not relrowsecurity
union all
-- Foreign tables cannot enforce PostgreSQL row security at the API boundary.
select schema_name, relation_name, 'foreign table cannot enforce row level security'
from schema_audit_rls_exposed where relkind = 'f'
union all
select schema_name, relation_name, 'no policy states who may use this table'
from schema_audit_rls_exposed e
where relkind in ('r', 'p')
  and not exists (select 1 from pg_catalog.pg_policy p where p.polrelid = e.relation_oid)
union all
-- A view runs with its owner's rights unless security_invoker is set, which skips the caller's policies.
select schema_name, relation_name, 'view does not set security_invoker'
from schema_audit_rls_exposed
where relkind = 'v'
  and not exists (select 1 from unnest(reloptions) o where o ~* '^security_invoker=(true|on|1)$')
union all
select schema_name, relation_name, 'materialized view cannot enforce row level security'
from schema_audit_rls_exposed where relkind = 'm'
union all
select schema_name, relation_name, format('policy %I admits anonymous or PUBLIC callers', polname)
from policies
where 0 = any(polroles)
  or exists (select 1 from pg_catalog.pg_roles r where r.oid = any(polroles) and r.rolname = 'anon')
union all
-- "true" is acceptable only for reading a global catalog: a table with no workspace column.
select schema_name, relation_name, format('policy %I is unconditional', polname)
from policies
where 'true' in (using_expr, check_expr)
  and (polcmd <> 'r' or exists (
    select 1 from pg_catalog.pg_attribute a
    where a.attrelid = relation_oid and a.attname = 'org_id' and not a.attisdropped
  ));
