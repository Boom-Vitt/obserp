-- Demo only: spread a workspace's EXISTING unassigned master data (home_branch NULL = shared) over its active
-- branches, round-robin by name, so each branch shows different customers, vendors, products, employees, ...
-- TEST / DEMO DATABASES ONLY. In real use the business decides each row's branch; NULL stays "shared".
--
--   psql ... -v org=<workspace uuid> -v demo_db=yes -v keep_shared=4 -f scripts/branch-demo-assign.sql
--
-- keep_shared: every Nth row stays shared (0 = none). Needs migration 20261225000000_branch_scoped_data.sql.
\set ON_ERROR_STOP on
select case when :'demo_db' = 'yes' then 'assigning demo branches' else 1/0 || ' pass -v demo_db=yes (test databases only)' end;
\if :{?keep_shared}
\else
  \set keep_shared 0
\endif
select set_config('demo.org', :'org', false), set_config('demo.keep', :'keep_shared', false);
begin;
create temp table demo_branches on commit drop as
  select branch_code, row_number() over (order by branch_code) - 1 as slot from org_branches where org_id = :'org' and active;
select 1 / (count(*) > 1)::int as has_branches from demo_branches;
do $$
declare t text; label text; n int; keep int := nullif(current_setting('demo.keep', true), '')::int;
begin
  foreach t in array array['clients','contacts','vendors','products','projects','warehouses','hr_ssf_employees','bank_accounts'] loop
    label := case t when 'hr_ssf_employees' then 'full_name' when 'bank_accounts' then 'label' else 'name' end;
    execute format($q$
      with ranked as (
        select id, row_number() over (order by %1$I, id) as rn from public.%2$I where org_id = %3$L and home_branch is null)
      update public.%2$I x set home_branch = b.branch_code
      from ranked r join pg_temp.demo_branches b on b.slot = r.rn %% (select count(*) from pg_temp.demo_branches)
      where x.id = r.id and (%4$s = 0 or r.rn %% %4$s <> 0)$q$, label, t, current_setting('demo.org'), coalesce(keep, 0));
    get diagnostics n = row_count;
    raise notice '% rows assigned in %', n, t;
  end loop;
end $$;
commit;
