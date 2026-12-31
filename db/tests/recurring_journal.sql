begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.rj_id(n integer) returns uuid language sql immutable as $$
  select ('c7a00000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.as_user(n integer) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.rj_id(n))::text, true);
$$;
create function pg_temp.run() returns jsonb language sql as $$
  select public.post_recurring_journal(pg_temp.rj_id(10), (select id from public.recurring_journals where org_id = pg_temp.rj_id(10)));
$$;

insert into auth.users(id, email, email_confirmed_at) values
  (pg_temp.rj_id(1), 'synthetic-recurring-owner@example.invalid', now()),
  (pg_temp.rj_id(2), 'synthetic-recurring-accountant@example.invalid', now()),
  (pg_temp.rj_id(3), 'synthetic-recurring-member@example.invalid', now());
insert into public.organizations(id, name, slug) values
  (pg_temp.rj_id(10), 'Synthetic recurring journal', 'synthetic-recurring-journal');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.rj_id(10), pg_temp.rj_id(1), 'owner'),
  (pg_temp.rj_id(10), pg_temp.rj_id(2), 'accountant'),
  (pg_temp.rj_id(10), pg_temp.rj_id(3), 'member');

select pg_temp.as_user(1);
set local role authenticated;
select lives_ok($$select public.install_thai_sme_chart(pg_temp.rj_id(10))$$, 'the owner installs the chart');

-- Templates
select throws_ok(
  $$select public.create_recurring_journal(pg_temp.rj_id(10), 'ไม่สมดุล', 'monthly', '2020-01-31', null, true, '[{"accountCode":"6100","debitSatang":5000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":4000}]'::jsonb)$$,
  'P0001', 'Journal debits and credits do not balance.', 'an unbalanced template is refused'
);
select throws_ok(
  $$select public.create_recurring_journal(pg_temp.rj_id(10), 'รายสัปดาห์', 'weekly', '2020-01-31', null, true, '[{"accountCode":"6100","debitSatang":5000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":5000}]'::jsonb)$$,
  'P0001', 'Choose monthly, quarterly, or yearly.', 'only monthly, quarterly, and yearly are offered'
);
select throws_ok(
  $$select public.create_recurring_journal(pg_temp.rj_id(10), 'วันที่ผิด', 'monthly', '2020-01-31', '2020-01-30', true, '[{"accountCode":"6100","debitSatang":5000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":5000}]'::jsonb)$$,
  'P0001', 'The end date cannot be before the start date.', 'the end date cannot precede the start date'
);
select throws_ok(
  $$select public.create_recurring_journal(pg_temp.rj_id(10), 'ไม่มีบัญชี', 'monthly', '2020-01-31', null, true, '[{"accountCode":"9999","debitSatang":5000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":5000}]'::jsonb)$$,
  'P0001', 'Journal line account is not on the chart.', 'an unknown account is refused'
);
select pg_temp.as_user(3);
select throws_ok(
  $$select public.create_recurring_journal(pg_temp.rj_id(10), 'สมาชิก', 'monthly', '2020-01-31', null, true, '[{"accountCode":"6100","debitSatang":5000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":5000}]'::jsonb)$$,
  'P0001', 'Only owners, admins, and accountants can manage recurring journals', 'a member cannot create a template'
);
select pg_temp.as_user(1);
select lives_ok(
  $$select public.create_recurring_journal(pg_temp.rj_id(10), '  ค่าเช่าค้างจ่าย  ', 'monthly', '2020-01-31', null, true, '[{"accountCode":"6100","debitSatang":5000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":5000}]'::jsonb)$$,
  'the owner saves a monthly accrual template'
);
select is((select memo from public.recurring_journals where org_id = pg_temp.rj_id(10)), 'ค่าเช่าค้างจ่าย', 'the memo is trimmed');
select throws_ok(
  $$insert into public.recurring_journals(org_id, memo, frequency, start_date, lines) values (pg_temp.rj_id(10), 'direct', 'monthly', '2020-01-31', '[]'::jsonb)$$,
  '42501', null, 'a signed-in user cannot write a template directly'
);
select throws_ok(
  $$update public.recurring_journals set active = false where org_id = pg_temp.rj_id(10)$$,
  '42501', null, 'a signed-in user cannot edit a template directly'
);

-- Scheduler: exactly one entry per due period
select is(pg_temp.run(), '{"posted":0,"reversed":0,"skippedClosed":0}'::jsonb, 'nothing is due without a finance lock');
select lives_ok($$select public.update_finance_lock_date(pg_temp.rj_id(10), '2020-02-29')$$, 'the owner locks through February');
select is(pg_temp.run(), '{"posted":2,"reversed":1,"skippedClosed":0}'::jsonb, 'January and February post, and January reverses on 1 February');
select is(pg_temp.run(), '{"posted":0,"reversed":0,"skippedClosed":0}'::jsonb, 'a second run posts nothing');
select is(
  (select array_agg(entry_date::text order by entry_date) from public.journal_entries where org_id = pg_temp.rj_id(10)),
  array['2020-01-31', '2020-02-01', '2020-02-29'],
  'one entry per due period, on the month-end anchor, plus the reversal on the first day of the next month'
);
select is(
  (select count(*) from public.recurring_journal_postings where org_id = pg_temp.rj_id(10) and kind = 'entry' group by period_date having count(*) > 1),
  null,
  'no period has two entries'
);

-- Reversals net to zero
select is(
  (select count(*) from (
    select l.account_code
    from public.recurring_journal_postings p
    join public.journal_lines l on l.entry_id = p.entry_id
    where p.org_id = pg_temp.rj_id(10) and p.period_date = '2020-01-31'
    group by l.account_code
    having sum(l.debit_satang) - sum(l.credit_satang) <> 0
  ) open_accounts),
  0::bigint,
  'the accrual and its reversal net to zero on every account'
);
select is(
  (select e.memo from public.journal_entries e join public.recurring_journal_postings p on p.entry_id = e.id where p.org_id = pg_temp.rj_id(10) and p.kind = 'reversal'),
  'กลับรายการ / Reversal: ค่าเช่าค้างจ่าย',
  'the reversal memo names the accrual'
);
select is(
  (select count(*) from public.audit_log where org_id = pg_temp.rj_id(10) and action = 'journal_draft_posted' and meta->>'source' in ('recurring_entry', 'recurring_reversal')),
  3::bigint,
  'each posted entry is in the audit log'
);
select is((public.verify_close_activity_chain(pg_temp.rj_id(10))->>'ok')::boolean, true, 'recurring entries join the close chain');

-- Closed periods are never posted into
select lives_ok($$select public.update_finance_lock_date(pg_temp.rj_id(10), '2020-03-31')$$, 'the owner locks through March');
select lives_ok($$select public.propose_draft_close_acceptance(pg_temp.rj_id(10), '2020-03-31')$$, 'the owner asks to accept the draft close through March');
select pg_temp.as_user(2);
select lives_ok(
  $$select public.confirm_draft_close_acceptance(pg_temp.rj_id(10), (select id from public.draft_close_acceptance_requests where org_id = pg_temp.rj_id(10) and status = 'pending'))$$,
  'the accountant confirms the acceptance'
);
select is(pg_temp.run(), '{"posted":0,"reversed":0,"skippedClosed":2}'::jsonb, 'the March entry and the 1 March reversal are skipped');
select pg_temp.as_user(1);
select lives_ok($$select public.update_finance_lock_date(pg_temp.rj_id(10), '2020-04-30')$$, 'the owner locks through April');
select is(pg_temp.run(), '{"posted":1,"reversed":0,"skippedClosed":2}'::jsonb, 'April posts and the accepted period stays skipped');
select is(
  (select count(*) from public.journal_entries where org_id = pg_temp.rj_id(10) and entry_date between '2020-03-01' and '2020-03-31'),
  0::bigint,
  'nothing was posted into the accepted period'
);
select is(
  (select count(*) from public.recurring_journal_postings where org_id = pg_temp.rj_id(10) and period_date = '2020-03-31'),
  0::bigint,
  'a skipped accrual is not reversed'
);

-- Permissions
select throws_ok(
  $$select public.post_recurring_journal(pg_temp.rj_id(10), pg_temp.rj_id(99))$$,
  'P0001', 'Recurring journal not found', 'an unknown template is refused'
);
select pg_temp.as_user(3);
select throws_ok($$select pg_temp.run()$$, 'P0001', 'Only owners, admins, and accountants can post a draft journal', 'a member cannot post');
select throws_ok(
  $$select public.stop_recurring_journal(pg_temp.rj_id(10), pg_temp.rj_id(99))$$,
  'P0001', 'Only owners, admins, and accountants can manage recurring journals', 'a member cannot stop a template'
);
select is((select count(*) from public.recurring_journals), 0::bigint, 'a member cannot read templates');
select is((select count(*) from public.recurring_journal_postings), 0::bigint, 'a member cannot read postings');

-- Stopping ends new entries; an owed reversal still posts
select pg_temp.as_user(2);
select lives_ok(
  $$select public.stop_recurring_journal(pg_temp.rj_id(10), (select id from public.recurring_journals where org_id = pg_temp.rj_id(10)))$$,
  'the accountant stops the template'
);
select pg_temp.as_user(1);
select lives_ok($$select public.update_finance_lock_date(pg_temp.rj_id(10), '2020-05-31')$$, 'the owner locks through May');
select is(pg_temp.run(), '{"posted":0,"reversed":1,"skippedClosed":1}'::jsonb, 'a stopped template posts no May entry and still reverses April');
select is(
  (select e.entry_date::text from public.journal_entries e join public.recurring_journal_postings p on p.entry_id = e.id where p.org_id = pg_temp.rj_id(10) and p.kind = 'reversal' and p.period_date = '2020-04-30'),
  '2020-05-01',
  'the April accrual reverses on 1 May'
);
select is(
  (select sum(debit_satang) - sum(credit_satang) from public.journal_lines where org_id = pg_temp.rj_id(10)),
  0::numeric,
  'the ledger still balances'
);
select is((public.verify_close_activity_chain(pg_temp.rj_id(10))->>'ok')::boolean, true, 'the close chain still holds');

select * from finish();
rollback;
