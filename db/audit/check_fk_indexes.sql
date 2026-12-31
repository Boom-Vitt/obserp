\set ON_ERROR_STOP on
\ir catalog.sql

select schema_name, table_name, constraint_name, columns
from schema_audit_foreign_keys
where cardinality(supporting_indexes) = 0
order by schema_name, table_name, constraint_name;

do $$
begin
  if exists (select 1 from schema_audit_foreign_keys where cardinality(supporting_indexes) = 0) then
    raise exception 'Foreign keys lack supporting indexes; see the catalog rows above';
  end if;
end;
$$;
