-- Run with psql on a disposable database, before the index migration or to test replay.
\set ON_ERROR_STOP on
begin;
insert into public.organizations(id, name, slug)
values ('00000000-0000-4000-8000-000000003510', 'Schema fixture', 'schema-index-fixture');
insert into public.clients(id, org_id, name)
values ('00000000-0000-4000-8000-000000003511', '00000000-0000-4000-8000-000000003510', 'Fixture client');
insert into public.contacts(id, org_id, client_id, name)
values ('00000000-0000-4000-8000-000000003512', '00000000-0000-4000-8000-000000003510', '00000000-0000-4000-8000-000000003511', 'Fixture contact');

\ir ../catalog.sql
create temp table before_counts (table_oid oid primary key, row_count bigint);
do $$
declare t record; total bigint;
begin
  for t in select * from schema_audit_tables loop
    execute format('select count(*) from %I.%I', t.schema_name, t.table_name) into total;
    insert into before_counts values (t.table_oid, total);
  end loop;
end;
$$;
create temp table before_constraints as
select c.oid, pg_get_constraintdef(c.oid) as definition
from pg_constraint c join schema_audit_tables t on t.table_oid = c.conrelid;

\ir ../../migrations/20261112010000_foreign_key_indexes.sql

do $$
declare t record; total bigint;
begin
  for t in select * from schema_audit_tables loop
    execute format('select count(*) from %I.%I', t.schema_name, t.table_name) into total;
    if total <> (select row_count from before_counts where table_oid = t.table_oid) then
      raise exception 'Row count changed for %.%', t.schema_name, t.table_name;
    end if;
  end loop;
  if exists (
    (select oid, definition from before_constraints except
     select c.oid, pg_get_constraintdef(c.oid) from pg_constraint c join schema_audit_tables audited on audited.table_oid = c.conrelid)
    union all
    (select c.oid, pg_get_constraintdef(c.oid) from pg_constraint c join schema_audit_tables audited on audited.table_oid = c.conrelid except
     select oid, definition from before_constraints)
  ) then
    raise exception 'Migration changed existing constraints';
  end if;
end;
$$;
\ir ../check_fk_indexes.sql
rollback;
