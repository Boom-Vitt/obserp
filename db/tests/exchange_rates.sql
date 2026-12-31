begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

select is((select count(*) from pg_catalog.pg_attribute a
  left join public.privacy_classification c on c.table_name = 'exchange_rates' and c.column_name = a.attname
  where a.attrelid = 'public.exchange_rates'::regclass and a.attnum > 0 and not a.attisdropped and c.column_name is null),
  0::bigint, 'every rate column is registered in the data classification catalog');
select is((select classification from public.privacy_classification where table_name = 'exchange_rates' and column_name = 'created_by'),
  'personal', 'the rate creator identifier is classified as personal');

create function pg_temp.fx_id(n integer) returns uuid language sql immutable as $$
  select ('c2990000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.fx_id(1)), (pg_temp.fx_id(2)), (pg_temp.fx_id(3)), (pg_temp.fx_id(4));
insert into public.organizations(id, name, slug) values
  (pg_temp.fx_id(10), 'Synthetic FX workspace', 'synthetic-fx-workspace'),
  (pg_temp.fx_id(11), 'Synthetic foreign FX workspace', 'synthetic-foreign-fx-workspace');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.fx_id(10), pg_temp.fx_id(1), 'owner'),
  (pg_temp.fx_id(10), pg_temp.fx_id(2), 'accountant'),
  (pg_temp.fx_id(10), pg_temp.fx_id(3), 'member'),
  (pg_temp.fx_id(11), pg_temp.fx_id(4), 'owner');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.fx_id(1), 'aal', 'aal2')::text, true);
set local role authenticated;
select lives_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'USD', '2026-01-15', 35123456, 'Synthetic daily source', '')$$, 'owner saves an exact rate');
select is((select thb_per_unit_micros from public.exchange_rates where org_id = pg_temp.fx_id(10)), 35123456::bigint, 'micros are stored exactly');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'USD', '2026-01-15', 35000000, 'Synthetic source', '')$$, 'P0001', 'A correction reason is required', 'duplicate date requires a correction reason');
select lives_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'USD', '2026-01-15', 35000000, 'Corrected synthetic source', 'Corrected transcription')$$, 'correction saves atomically');
select is((select count(*) from public.exchange_rates where org_id = pg_temp.fx_id(10)), 1::bigint, 'correction replaces only the dated rate');
select is((select meta->>'previousRateMicros' from public.audit_log where org_id = pg_temp.fx_id(10) and action = 'exchange_rate_saved' and meta->>'reason' = 'Corrected transcription'), '35123456', 'audit retains the previous exact rate');
select is((select meta->>'rateMicros' from public.audit_log where org_id = pg_temp.fx_id(10) and action = 'exchange_rate_saved' and meta->>'reason' = 'Corrected transcription'), '35000000', 'audit retains the replacement exact rate');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'USD', '2026-01-15', 0, 'Synthetic source', 'Invalid replacement')$$, '23514', null, 'invalid correction is refused');
select is((select thb_per_unit_micros from public.exchange_rates where org_id = pg_temp.fx_id(10) and currency = 'USD'), 35000000::bigint, 'failed correction preserves the previous rate');
select is((select count(*) from public.audit_log where org_id = pg_temp.fx_id(10) and action = 'exchange_rate_saved'), 2::bigint, 'failed correction leaves no success audit');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'JPY', '2026-01-15', 35000000, 'Synthetic source', '')$$, '23514', null, 'unsupported currency is refused');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'EUR', 'infinity', 35000000, 'Synthetic source', '')$$, '23514', null, 'infinite dates are refused');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'EUR', '2026-01-15', 0, 'Synthetic source', '')$$, '23514', null, 'zero rate is refused');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'EUR', '2026-01-15', 1000000000000, 'Synthetic source', '')$$, '23514', null, 'rate overflow is refused');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'EUR', '2026-01-15', 35000000, '', '')$$, '23514', null, 'empty source is refused');
select throws_ok($$insert into public.exchange_rates(org_id,currency,rate_date,thb_per_unit_micros,source) values (pg_temp.fx_id(10),'EUR','2026-01-15',1,'Synthetic')$$, '42501', null, 'direct insert is refused');
select throws_ok($$update public.exchange_rates set thb_per_unit_micros = 1$$, '42501', null, 'direct update is refused');
select throws_ok($$delete from public.exchange_rates$$, '42501', null, 'direct delete is refused');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(pg_temp.fx_id(10),pg_temp.fx_id(1),'organization',pg_temp.fx_id(10),'exchange_rate_saved','Counterfeit synthetic audit')$$, 'P0001', 'Reserved audit action requires its command', 'audit command cannot be forged');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.fx_id(2), 'aal', 'aal2')::text, true);
select lives_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'EUR', '2026-01-15', 38000000, 'Synthetic accountant source', '')$$, 'accountant can save rates');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.fx_id(3), 'aal', 'aal2')::text, true);
select is((select count(*) from public.exchange_rates), 0::bigint, 'member cannot read rates');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'GBP', '2026-01-15', 40000000, 'Synthetic source', '')$$, 'P0001', 'Finance workspace membership required', 'member cannot write rates');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.fx_id(4), 'aal', 'aal2')::text, true);
select is((select count(*) from public.exchange_rates), 0::bigint, 'foreign owner cannot read another workspace');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'GBP', '2026-01-15', 40000000, 'Synthetic source', '')$$, 'P0001', 'Finance workspace membership required', 'foreign owner cannot write another workspace');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'sub', pg_temp.fx_id(1), 'aal', 'unknown')::text, true);
select is((select count(*) from public.exchange_rates), 0::bigint, 'unusable assurance cannot read rates');
select throws_ok($$select public.save_exchange_rate(pg_temp.fx_id(10), 'GBP', '2026-01-15', 40000000, 'Synthetic source', '')$$, 'P0001', 'Finance workspace membership required', 'unusable assurance cannot write rates');
reset role;
select ok(not has_function_privilege('anon', 'public.save_exchange_rate(uuid,text,date,bigint,text,text)', 'execute'), 'anon cannot execute rate command');
select ok(not has_function_privilege('service_role', 'public.save_exchange_rate(uuid,text,date,bigint,text,text)', 'execute'), 'service role cannot execute rate command');
select ok(not has_table_privilege('service_role', 'public.exchange_rates', 'select'), 'service role has no rate table grant');
select * from finish();
rollback;
