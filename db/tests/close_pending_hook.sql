begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- Synthetic data only. The close hook of 20261224020000 counts the documents-not-yet-posted list
-- of 20261224010003 (wired in 20261224040000): an unposted vendor bill in the month blocks the
-- close for whoever approves; posting it clears the blocker and the month closes.
-- Owner 1, accountant 2, member 3 share workspace 10; owner 4 runs workspace 11.

create function pg_temp.ph(n integer) returns uuid language sql immutable as $$select ('c1050000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.as_user(n integer) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.ph(n))::text, true);
$$;
create function pg_temp.m_start() returns date language sql stable as $$select (date_trunc('month', now() at time zone 'Asia/Bangkok') - interval '1 month')::date$$;
create function pg_temp.month() returns text language sql stable as $$select to_char(pg_temp.m_start(), 'YYYY-MM')$$;
create function pg_temp.status() returns text language sql stable as $$
  select status from public.accounting_periods where org_id = pg_temp.ph(10) and period_start = pg_temp.m_start()
$$;
grant execute on function pg_temp.ph(integer), pg_temp.m_start(), pg_temp.month(), pg_temp.status() to authenticated;

select ok(not has_function_privilege('authenticated', 'private.unposted_document_count(uuid,date,date)', 'execute'), 'the hook count is not callable by a session');
select ok(not has_function_privilege('authenticated', 'private.pending_posting_rows(uuid,date,date)', 'execute'), 'the unchecked list is not callable by a session');

insert into auth.users(id, email, email_confirmed_at) select pg_temp.ph(n), 'synthetic-hook-' || n || '@example.invalid', now() from generate_series(1, 4) n;
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at)
  select pg_temp.ph(100 + n), pg_temp.ph(n), 'totp', 'verified', now(), now() from generate_series(1, 4) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.ph(10), 'Synthetic hook workspace', 'synthetic-hook-c105'),
  (pg_temp.ph(11), 'Synthetic other hook workspace', 'synthetic-hook-other-c105');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.ph(10), pg_temp.ph(1), 'owner'),
  (pg_temp.ph(10), pg_temp.ph(2), 'accountant'),
  (pg_temp.ph(10), pg_temp.ph(3), 'member'),
  (pg_temp.ph(11), pg_temp.ph(4), 'owner');
insert into public.vendors(id, org_id, name) values (pg_temp.ph(20), pg_temp.ph(10), 'Synthetic supplier');
insert into public.costs(id, org_id, category, amount_satang, input_vat_satang, input_vat_rate, incurred_on, vendor, vendor_id, bill_number, bill_date, due_date, purchase_cost_kind) values
  (pg_temp.ph(31), pg_temp.ph(10), 'other', 107000, 7000, 7, pg_temp.m_start() + 4, 'Synthetic supplier', pg_temp.ph(20), 'HOOK-B1', pg_temp.m_start() + 4, pg_temp.m_start() + 20, 'bill');

select pg_temp.as_user(1);
set local role authenticated;
select public.install_thai_sme_chart(pg_temp.ph(10));
select public.start_month_end_checklist(pg_temp.ph(10), pg_temp.month());
select public.update_month_end_task(pg_temp.ph(10), pg_temp.month(), t.task_key, pg_temp.ph(1), true)
  from public.month_end_tasks t where t.org_id = pg_temp.ph(10) and t.period = pg_temp.m_start();
select lives_ok($$select public.close_completed_month(pg_temp.ph(10), pg_temp.month())$$, 'the owner locks the month (closed_only posting)');

-- One list, one count.
select is((select count(*)::int from public.pending_postings(pg_temp.ph(10), pg_temp.month())), 1, 'the bill is listed as not yet posted');
select ok((select b::text like '%1 เอกสารในงวดนี้ยังไม่ลงบัญชี%' from jsonb_array_elements_text(public.accounting_period_blockers(pg_temp.ph(10), pg_temp.month())) b limit 1),
  'the close blockers count the same bill');

select pg_temp.as_user(2);
select lives_ok($$select public.submit_accounting_period(pg_temp.ph(10), pg_temp.month(), null)$$, 'the accountant sends the month for review');
select pg_temp.as_user(1);
select throws_like($$select public.approve_accounting_period(pg_temp.ph(10), pg_temp.month(), null)$$, '%ยังไม่ลงบัญชี%', 'the owner cannot close with a document not posted');
select is(pg_temp.status(), 'in_review', 'the month stays in review');

-- Members and other workspaces still cannot read the list.
select pg_temp.as_user(3);
select throws_like($$select * from public.pending_postings(pg_temp.ph(10), pg_temp.month())$$, '%Only owners, admins, and accountants%', 'a member cannot list documents not yet posted');
select pg_temp.as_user(4);
select throws_like($$select * from public.pending_postings(pg_temp.ph(10), pg_temp.month())$$, '%Only owners, admins, and accountants%', 'another workspace cannot list them');
select throws_like($$select public.accounting_period_blockers(pg_temp.ph(10), pg_temp.month())$$, '%Only owners, admins, and accountants%', 'another workspace cannot read the blockers');

-- Posted: nothing left, and the approval closes the month.
select pg_temp.as_user(2);
select lives_ok($$select public.post_purchase_document(pg_temp.ph(10), 'vendor_bill', pg_temp.ph(31))$$, 'the accountant posts the bill');
select is((select count(*)::int from public.pending_postings(pg_temp.ph(10), pg_temp.month())), 0, 'nothing is waiting to post');
select is(jsonb_array_length(public.accounting_period_blockers(pg_temp.ph(10), pg_temp.month())), 0, 'nothing blocks the close');
select pg_temp.as_user(1);
select is(public.approve_accounting_period(pg_temp.ph(10), pg_temp.month(), null)->>'status', 'closed', 'the owner approves and the month closes');

select * from finish();
rollback;
