begin;
create extension if not exists pgtap with schema extensions;
select plan(8);

\ir ../catalog.sql
\ir ../domains.sql

create temp view schema_audit_table_gaps as
select t.table_oid, t.schema_name, t.table_name, 'no logical domain in db/audit/domains.sql' as gap
from schema_audit_tables t
where not exists (select 1 from schema_audit_domains d where d.table_name = t.table_name)
union all
select t.table_oid, t.schema_name, t.table_name, 'no primary-key constraint'
from schema_audit_tables t
where not exists (select 1 from pg_catalog.pg_constraint p where p.conrelid = t.table_oid and p.contype = 'p');

create function pg_temp.gaps(target regclass) returns text language sql as $$
  select coalesce(string_agg(gap, '; ' order by gap), '') from schema_audit_table_gaps where table_oid = target;
$$;

select is_empty($$ select format('%I.%I: %s', schema_name, table_name, gap) from schema_audit_table_gaps $$,
  'every application table has a logical domain and a primary key after migrations');
select is_empty($$ select table_name from schema_audit_domains group by table_name having count(*) > 1 $$,
  'each table has exactly one logical domain');
-- The native-only bookkeeping table is absent from a Supabase replay.
select is_empty($$ select table_name from schema_audit_domains d where table_name <> 'erp_schema_migrations'
  and not exists (select 1 from schema_audit_tables t where t.table_name = d.table_name) $$,
  'the domain map names no table that is missing from the schema');

create table public.domain_audit_fixture (id int);
select is(pg_temp.gaps('public.domain_audit_fixture'), 'no logical domain in db/audit/domains.sql; no primary-key constraint',
  'a new public table without a domain or primary key is rejected');
alter table public.domain_audit_fixture add primary key (id);
select is(pg_temp.gaps('public.domain_audit_fixture'), 'no logical domain in db/audit/domains.sql',
  'a primary key alone does not classify a table');

create table private.domain_audit_fixture (id int primary key);
select is(pg_temp.gaps('private.domain_audit_fixture'), 'no logical domain in db/audit/domains.sql',
  'private application tables need a domain too');

create schema domain_audit_fixture;
create table domain_audit_fixture.clients (id int);
select is(pg_temp.gaps('domain_audit_fixture.clients'), 'no primary-key constraint', 'a classified table without a primary key is rejected');
alter table domain_audit_fixture.clients add constraint clients_id_key unique (id);
select is(pg_temp.gaps('domain_audit_fixture.clients'), 'no primary-key constraint', 'a unique constraint does not replace the primary key');

select * from finish(true);
rollback;
