begin;
create table if not exists public.erp_schema_migrations(filename text primary key);
insert into public.erp_schema_migrations(filename) values('20261118050000_commission_teams_exclusions.sql') on conflict do nothing;
create temp table commission_upgrade_before as
  select 'public.commission_plan_members'::regclass::oid members_oid,
    'public.commission_plan_excluded_products'::regclass::oid exclusions_oid,
    pg_get_functiondef('public.commission_report(uuid,date,date)'::regprocedure) report_definition;
\ir ../migrations/20261119043001_commission_teams_exclusions.sql

do $$
begin
  if not exists(select 1 from commission_upgrade_before
    where members_oid='public.commission_plan_members'::regclass::oid
      and exclusions_oid='public.commission_plan_excluded_products'::regclass::oid
      and report_definition=pg_get_functiondef('public.commission_report(uuid,date,date)'::regprocedure)) then
    raise exception 'Legacy filename replay changed existing commission schema';
  end if;
end;
$$;

delete from public.erp_schema_migrations where filename='20261118050000_commission_teams_exclusions.sql';
create schema if not exists supabase_migrations;
create table if not exists supabase_migrations.schema_migrations(version text primary key,name text);
insert into supabase_migrations.schema_migrations(version,name)
  values('20261118050000','commission_teams_exclusions')
  on conflict(version) do update set name=excluded.name;
\ir ../migrations/20261119043001_commission_teams_exclusions.sql

do $$
begin
  if not exists(select 1 from commission_upgrade_before
    where members_oid='public.commission_plan_members'::regclass::oid
      and exclusions_oid='public.commission_plan_excluded_products'::regclass::oid
      and report_definition=pg_get_functiondef('public.commission_report(uuid,date,date)'::regprocedure)) then
    raise exception 'Supabase version replay changed existing commission schema';
  end if;
end;
$$;

create temp table credit_upgrade_before as select 'private.transaction_credit_checks'::regclass::oid credit_oid;
update supabase_migrations.schema_migrations set name='customer_credit_lifecycle' where version='20261118050000';
\ir ../migrations/20261118050001_customer_credit_lifecycle.sql
do $$
begin
  if not exists(select 1 from credit_upgrade_before where credit_oid='private.transaction_credit_checks'::regclass::oid) then
    raise exception 'Supabase version replay changed existing credit schema';
  end if;
end;
$$;
rollback;
