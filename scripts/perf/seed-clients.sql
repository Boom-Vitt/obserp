-- Synthetic client rows for the click harness's data-size sets (docs/archive/perf/BASELINE.md), lane stack only.
-- Tops the demo workspace up to `total` clients with "Scale client N" rows (the five seed clients count). It only adds
-- rows, so run it with a larger `total` to grow the set; remove them with
--   delete from public.clients where name like 'Scale client %';
--
--   .local-stack/bin/psql -X -q -U postgres -d postgres \
--     -v ON_ERROR_STOP=1 -v total=225 < scripts/perf/seed-clients.sql
--
-- The harness only deletes the "Perf client %" rows it creates, so these stay in place for every round.
with have as (
  select count(*)::int as n from public.clients where org_id = 'a0000000-0000-0000-0000-000000000001'
), made as (
  select count(*)::int as n from public.clients where name like 'Scale client %'
)
insert into public.clients (org_id, name, industry, source, notes, owner)
select 'a0000000-0000-0000-0000-000000000001', 'Scale client ' || g, 'Synthetic', 'Perf seed',
  'Synthetic row for the click harness. Not a real customer.', 'b0000000-0000-0000-0000-000000000001'
from have, made, generate_series(made.n + 1, made.n + greatest(:total - have.n, 0)) as g
where exists (select 1 from auth.users where email = 'demo@boombignose.org' and id = 'b0000000-0000-0000-0000-000000000001');
