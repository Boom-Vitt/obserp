begin;
create extension if not exists pgtap with schema extensions;
select plan(19);

create schema schema_audit_fixture;
create table schema_audit_fixture.parents (org_id int, id int, primary key (org_id, id));
create table schema_audit_fixture.children (
  org_id int, parent_id int, other_id int,
  foreign key (org_id, parent_id) references schema_audit_fixture.parents
);
create table schema_audit_fixture.parents_single (id int primary key);
create table schema_audit_fixture.single_key (
  id int primary key references schema_audit_fixture.parents_single(id)
);

\ir ../catalog.sql

create function pg_temp.fk_covered(target regclass) returns boolean language sql as $$
  select bool_and(cardinality(supporting_indexes) > 0)
  from schema_audit_foreign_keys where table_oid = target;
$$;

select ok(not pg_temp.fk_covered('schema_audit_fixture.children'), 'missing composite index is rejected');
create index test_idx on schema_audit_fixture.children (other_id, org_id, parent_id);
select ok(not pg_temp.fk_covered('schema_audit_fixture.children'), 'unrelated leading key is rejected');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (org_id, parent_id) where parent_id is not null;
select ok(not pg_temp.fk_covered('schema_audit_fixture.children'), 'partial index is conservatively rejected');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (org_id) include (parent_id);
select ok(not pg_temp.fk_covered('schema_audit_fixture.children'), 'INCLUDE columns are not search keys');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (org_id, (parent_id + 1));
select ok(not pg_temp.fk_covered('schema_audit_fixture.children'), 'expression in the required prefix is rejected');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (org_id, parent_id);
select ok(pg_temp.fk_covered('schema_audit_fixture.children'), 'complete composite B-tree prefix is accepted');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (parent_id, org_id);
select ok(pg_temp.fk_covered('schema_audit_fixture.children'), 'reordered equality prefix is accepted');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (org_id, parent_id, other_id);
select ok(pg_temp.fk_covered('schema_audit_fixture.children'), 'extra trailing search key is accepted');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (org_id, parent_id, (other_id + 1));
select ok(pg_temp.fk_covered('schema_audit_fixture.children'), 'expression after the complete prefix is accepted');
drop index schema_audit_fixture.test_idx;
create index test_idx on schema_audit_fixture.children (org_id, parent_id) include (other_id);
select ok(pg_temp.fk_covered('schema_audit_fixture.children'), 'extra INCLUDE column after the prefix is accepted');

select ok(pg_temp.fk_covered('schema_audit_fixture.single_key'), 'primary-key index supplies FK coverage');
alter table schema_audit_fixture.single_key drop constraint single_key_pkey;
create index single_hash on schema_audit_fixture.single_key using hash (id);
select ok(not pg_temp.fk_covered('schema_audit_fixture.single_key'), 'non-B-tree index is conservatively rejected');
create unique index single_unique on schema_audit_fixture.single_key (id);
select ok(pg_temp.fk_covered('schema_audit_fixture.single_key'), 'unique B-tree index supplies FK coverage');
alter table schema_audit_fixture.children add foreign key (parent_id) references schema_audit_fixture.parents_single(id) not valid;
select ok(not pg_temp.fk_covered('schema_audit_fixture.children'), 'composite prefix does not cover a standalone FK on its second column');
create index child_parent on schema_audit_fixture.children (parent_id);
select ok(pg_temp.fk_covered('schema_audit_fixture.children'), 'NOT VALID foreign keys are checked too');

create table schema_audit_fixture.partitioned (
  org_id int, parent_id int,
  foreign key (org_id, parent_id) references schema_audit_fixture.parents
) partition by range (org_id);
create table schema_audit_fixture.partition_1 partition of schema_audit_fixture.partitioned for values from (0) to (10);
select ok(not pg_temp.fk_covered('schema_audit_fixture.partitioned'), 'partitioned parent needs index coverage');
create index partitioned_fk_idx on only schema_audit_fixture.partitioned (org_id, parent_id);
select ok((select not indisvalid from pg_index where indexrelid = 'schema_audit_fixture.partitioned_fk_idx'::regclass) and not pg_temp.fk_covered('schema_audit_fixture.partitioned'), 'invalid unattached partitioned index is rejected');
create index partition_1_fk_idx on schema_audit_fixture.partition_1 (org_id, parent_id);
alter index schema_audit_fixture.partitioned_fk_idx attach partition schema_audit_fixture.partition_1_fk_idx;
select ok(pg_temp.fk_covered('schema_audit_fixture.partitioned') and pg_temp.fk_covered('schema_audit_fixture.partition_1'), 'partitioned index covers parent and attached leaf');
select is((select count(*) from schema_audit_foreign_keys where schema_name <> 'schema_audit_fixture' and cardinality(supporting_indexes) = 0), 0::bigint, 'every application FK has index coverage after migrations');

select * from finish(true);
rollback;
