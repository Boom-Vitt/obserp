begin;
create extension if not exists pgtap with schema extensions;
select plan(15);

\ir ../rls.sql

create function pg_temp.gaps(target text) returns text language sql as $$
  select coalesce(string_agg(gap, '; ' order by gap), '')
  from schema_audit_rls_gaps where schema_name = 'public' and relation_name = target;
$$;

select is((select count(*) from schema_audit_rls_gaps), 0::bigint, 'every exposed relation is covered after migrations');

create table public.rls_audit_fixture (id int primary key, org_id uuid);
select is(pg_temp.gaps('rls_audit_fixture'), 'no policy states who may use this table; row level security is disabled', 'a new table without row level security is rejected');
alter table public.rls_audit_fixture enable row level security;
select is(pg_temp.gaps('rls_audit_fixture'), 'no policy states who may use this table', 'enabled row level security without a policy is rejected');
create policy server_only on public.rls_audit_fixture as restrictive for all to public using (false) with check (false);
select is(pg_temp.gaps('rls_audit_fixture'), '', 'an explicit server-only policy is accepted');
create policy tenant_read on public.rls_audit_fixture for select to authenticated using (private.is_org_member(org_id));
select is(pg_temp.gaps('rls_audit_fixture'), '', 'a workspace-scoped policy is accepted');
create policy open_read on public.rls_audit_fixture for select to authenticated using (true);
select is(pg_temp.gaps('rls_audit_fixture'), 'policy open_read is unconditional', 'an unconditional read of a workspace table is rejected');
drop policy open_read on public.rls_audit_fixture;
create policy anon_read on public.rls_audit_fixture for select to anon using (org_id is not null);
select is(pg_temp.gaps('rls_audit_fixture'), 'policy anon_read admits anonymous or PUBLIC callers', 'a policy for anonymous callers is rejected');
drop policy anon_read on public.rls_audit_fixture;
create policy public_read on public.rls_audit_fixture for select using (org_id is not null);
select is(pg_temp.gaps('rls_audit_fixture'), 'policy public_read admits anonymous or PUBLIC callers', 'a policy without a role list is rejected');

create table public.rls_audit_catalog (key text primary key);
alter table public.rls_audit_catalog enable row level security;
create policy catalog_read on public.rls_audit_catalog for select to authenticated using (true);
select is(pg_temp.gaps('rls_audit_catalog'), '', 'reading a global catalog may be unconditional');
create policy catalog_write on public.rls_audit_catalog for insert to authenticated with check (true);
select is(pg_temp.gaps('rls_audit_catalog'), 'policy catalog_write is unconditional', 'an unconditional write is rejected');

create view public.rls_audit_view as select id from public.rls_audit_fixture;
select is(pg_temp.gaps('rls_audit_view'), 'view does not set security_invoker', 'a view that bypasses the caller''s policies is rejected');
alter view public.rls_audit_view set (security_invoker = true);
select is(pg_temp.gaps('rls_audit_view'), '', 'a security_invoker view is accepted');

-- The native migration journal is exempt only while it stays owner-only.
create table if not exists public.erp_schema_migrations (filename text primary key, applied_at timestamptz not null default now());
revoke all on public.erp_schema_migrations from public, anon, authenticated;
select is(pg_temp.gaps('erp_schema_migrations'), '', 'the owner-only native migration journal is not exposed');
grant select on public.erp_schema_migrations to authenticated;
select is(pg_temp.gaps('erp_schema_migrations'), 'no policy states who may use this table; row level security is disabled', 'the migration journal is rejected once an API role can read it');
revoke select on public.erp_schema_migrations from authenticated;
grant select (filename) on public.erp_schema_migrations to authenticated;
select is(pg_temp.gaps('erp_schema_migrations'), 'no policy states who may use this table; row level security is disabled', 'a column grant also exposes the native migration journal');

select * from finish(true);
rollback;
