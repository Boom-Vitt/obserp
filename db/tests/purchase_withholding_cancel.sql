begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.pc_id(n integer) returns uuid language sql immutable as $$
  select ('c4b00000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;

insert into auth.users(id, email, email_confirmed_at) values
  (pg_temp.pc_id(1), 'synthetic-whtc-owner@example.invalid', now()),
  (pg_temp.pc_id(2), 'synthetic-whtc-accountant@example.invalid', now()),
  (pg_temp.pc_id(3), 'synthetic-whtc-other@example.invalid', now());
insert into public.organizations(id, name, slug) values
  (pg_temp.pc_id(10), 'Synthetic WHT Cancel', 'synthetic-wht-cancel'),
  (pg_temp.pc_id(11), 'Synthetic WHT Other', 'synthetic-wht-other');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.pc_id(10), pg_temp.pc_id(1), 'owner'),
  (pg_temp.pc_id(10), pg_temp.pc_id(2), 'accountant'),
  (pg_temp.pc_id(11), pg_temp.pc_id(3), 'owner');
insert into public.costs(id, org_id, category, amount_satang, input_vat_satang, incurred_on) values
  (pg_temp.pc_id(21), pg_temp.pc_id(10), 'other', 107000, 7000, '2026-10-05'),
  (pg_temp.pc_id(22), pg_temp.pc_id(10), 'other', 50000, 0, '2026-09-06');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.pc_id(1))::text, true);
set local role authenticated;
select lives_ok(
  $$select public.record_purchase_withholding(pg_temp.pc_id(10), pg_temp.pc_id(21), '2026-10-31', 'pnd53', 'service_40_8', 500)$$,
  'owner records a withholding at the wrong rate');
select lives_ok(
  $$select public.record_purchase_withholding(pg_temp.pc_id(10), pg_temp.pc_id(22), '2026-09-30', 'pnd3', 'professional_40_6', 300)$$,
  'owner records a September withholding');
reset role;

create temp table pc_ids on commit drop as
  select cost_id, id from public.purchase_withholdings where org_id = pg_temp.pc_id(10);
grant select on pc_ids to authenticated;

-- An accountant reads the lists but does not cancel.
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.pc_id(2))::text, true);
set local role authenticated;
select throws_ok(
  $$select public.cancel_purchase_withholding(pg_temp.pc_id(10), (select id from pc_ids where cost_id = pg_temp.pc_id(21)), 'Wrong rate')$$,
  'P0001', 'Only owners and admins may cancel withholding', 'an accountant cannot cancel');
reset role;

-- Another workspace's owner cannot reach the record through their own workspace.
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.pc_id(3))::text, true);
set local role authenticated;
select throws_ok(
  $$select public.cancel_purchase_withholding(pg_temp.pc_id(11), (select id from pc_ids where cost_id = pg_temp.pc_id(21)), 'Wrong rate')$$,
  'P0001', 'Withholding record unavailable', 'a record of another workspace is not found');
select throws_ok(
  $$select public.cancel_purchase_withholding(pg_temp.pc_id(10), (select id from pc_ids where cost_id = pg_temp.pc_id(21)), 'Wrong rate')$$,
  'P0001', 'Only owners and admins may cancel withholding', 'an outsider cannot cancel in a workspace they do not belong to');
reset role;

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.pc_id(1))::text, true);
set local role authenticated;
select throws_ok(
  $$select public.cancel_purchase_withholding(pg_temp.pc_id(10), (select id from pc_ids where cost_id = pg_temp.pc_id(21)), ' x ')$$,
  'P0001', 'Give a cancellation reason of 3 to 200 characters', 'a reason is required');
select throws_ok(
  $$update public.purchase_withholdings set cancelled_at = now(), cancel_reason = 'direct'$$,
  '42501', null, 'a client cannot cancel by a direct update');
select lives_ok(
  $$select public.cancel_purchase_withholding(pg_temp.pc_id(10), (select id from pc_ids where cost_id = pg_temp.pc_id(21)), '  Wrong rate  ')$$,
  'owner cancels with a reason');
select is((select cancel_reason from public.purchase_withholdings where cost_id = pg_temp.pc_id(21)), 'Wrong rate', 'reason is stored trimmed');
select is((select cancelled_by from public.purchase_withholdings where cost_id = pg_temp.pc_id(21)), pg_temp.pc_id(1), 'actor is stored');
select is((select certificate_no from public.purchase_withholdings where cost_id = pg_temp.pc_id(21)), 'WHT-00000-2026-000001', 'the number stays on the cancelled record');
select throws_ok(
  $$select public.cancel_purchase_withholding(pg_temp.pc_id(10), (select id from pc_ids where cost_id = pg_temp.pc_id(21)), 'Again')$$,
  'P0001', 'Withholding record is already cancelled', 'a record is cancelled once');
select lives_ok(
  $$select public.record_purchase_withholding(pg_temp.pc_id(10), pg_temp.pc_id(21), '2026-10-31', 'pnd53', 'service_40_8', 300)$$,
  'the cost takes a corrected record after the cancel');
select is(
  (select array_agg(certificate_no order by certificate_no) from public.purchase_withholdings where cost_id = pg_temp.pc_id(21) and cancelled_at is null),
  array['WHT-00000-2026-000003'], 'the corrected record gets the next number; the cancelled number is not reused');
select throws_ok(
  $$select public.record_purchase_withholding(pg_temp.pc_id(10), pg_temp.pc_id(21), '2026-10-31', 'pnd53', 'service_40_8', 300)$$,
  '23505', null, 'a cost still carries one active withholding');
select lives_ok(
  $$select public.record_support_export(pg_temp.pc_id(10), 'wht_efiling_txt', '2026-10', repeat('ab', 32), 10)$$,
  'transfer text checksum can be recorded');
select lives_ok(
  $$select public.record_support_export(pg_temp.pc_id(10), 'wht_support_csv', '2026-10', repeat('cd', 32), 10)$$,
  'the earlier support kinds still record');
reset role;

-- A locked month keeps its lists.
insert into public.org_settings(org_id, lock_date) values (pg_temp.pc_id(10), '2026-09-30')
  on conflict(org_id) do update set lock_date = excluded.lock_date;
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.pc_id(1))::text, true);
set local role authenticated;
select throws_ok(
  $$select public.cancel_purchase_withholding(pg_temp.pc_id(10), (select id from pc_ids where cost_id = pg_temp.pc_id(22)), 'Late change')$$,
  'P0001', 'Finance period is locked', 'a withholding paid in a locked month cannot be cancelled');
reset role;
select is((select count(*) from public.purchase_withholdings where org_id = pg_temp.pc_id(10) and cancelled_at is not null), 1::bigint, 'only the one record is cancelled');
select is((select count(*) from public.audit_log where org_id = pg_temp.pc_id(10) and action = 'purchase_withholding_cancelled'), 1::bigint, 'the cancel is in the audit log');
select * from finish();
rollback;
