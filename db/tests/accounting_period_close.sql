begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- Accounting period status, the close policy, opening balances and automatic reversal.
-- Owner 1, admin 2, accountant 3 and member 4 share workspace 10; owner 5 alone runs workspace 11.

create function pg_temp.ap(n integer) returns uuid language sql immutable as $$
  select ('ca900000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.as_user(n integer) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.ap(n))::text, true);
$$;
create function pg_temp.period_status(org integer, month date) returns text language sql as $$
  select status from public.accounting_periods where org_id = pg_temp.ap(org) and period_start = month;
$$;
create function pg_temp.lock_of(org integer) returns date language sql as $$
  select lock_date from public.org_settings where org_id = pg_temp.ap(org);
$$;
create function pg_temp.lines(account text, other text, amount bigint) returns jsonb language sql immutable as $$
  select jsonb_build_array(
    jsonb_build_object('accountCode', account, 'debitSatang', amount, 'creditSatang', 0),
    jsonb_build_object('accountCode', other, 'debitSatang', 0, 'creditSatang', amount)
  );
$$;
-- Start a month's checklist and tick every task, so close_completed_month may move the lock.
create function pg_temp.finish_checklist(org integer, month text) returns void language plpgsql as $$
declare k text;
begin
  perform public.start_month_end_checklist(pg_temp.ap(org), month);
  for k in select task_key from public.month_end_tasks where org_id = pg_temp.ap(org) and period = (month || '-01')::date loop
    perform public.update_month_end_task(pg_temp.ap(org), month, k, pg_temp.ap(case when org = 11 then 5 else 1 end), true);
  end loop;
end;
$$;

insert into auth.users(id, email, email_confirmed_at) values
  (pg_temp.ap(1), 'synthetic-period-owner@example.invalid', now()),
  (pg_temp.ap(2), 'synthetic-period-admin@example.invalid', now()),
  (pg_temp.ap(3), 'synthetic-period-accountant@example.invalid', now()),
  (pg_temp.ap(4), 'synthetic-period-member@example.invalid', now()),
  (pg_temp.ap(5), 'synthetic-period-solo@example.invalid', now());
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at)
  select pg_temp.ap(100 + n), pg_temp.ap(n), 'totp', 'verified', now(), now() from generate_series(1, 5) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.ap(10), 'Synthetic period close', 'synthetic-period-close'),
  (pg_temp.ap(11), 'Synthetic solo close', 'synthetic-solo-close');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.ap(10), pg_temp.ap(1), 'owner'),
  (pg_temp.ap(10), pg_temp.ap(2), 'admin'),
  (pg_temp.ap(10), pg_temp.ap(3), 'accountant'),
  (pg_temp.ap(10), pg_temp.ap(4), 'member'),
  (pg_temp.ap(11), pg_temp.ap(5), 'owner');
insert into public.clients(id, org_id, name) values (pg_temp.ap(20), pg_temp.ap(10), 'Synthetic buyer');

select pg_temp.as_user(1);
set local role authenticated;
select public.install_thai_sme_chart(pg_temp.ap(10));

-- A document, posted: one issued sales invoice dated today, posted into the journal.
select public.update_tax_business_profile(pg_temp.ap(10), 'Synthetic seller', 'Seller address', '1234567890123', true, 700, false, 'Head office');
insert into public.invoices(id, org_id, client_id, number) values (pg_temp.ap(30), pg_temp.ap(10), pg_temp.ap(20), 'PERIOD-1');
insert into public.invoice_items(org_id, invoice_id, description, unit_price_satang, tax_rate_bps) values
  (pg_temp.ap(10), pg_temp.ap(30), 'Taxable service', 100000, 700);
select lives_ok(
  $$select public.issue_invoice(pg_temp.ap(10), pg_temp.ap(30), (select version from public.invoices where id = pg_temp.ap(30)), pg_temp.ap(31))$$,
  'the owner issues a sales invoice'
);
select lives_ok(format('select public.update_finance_lock_date(%L, (now() at time zone ''Asia/Bangkok'')::date)', pg_temp.ap(10)), 'the owner locks through today');
select lives_ok($$select public.post_issued_sales_invoice(pg_temp.ap(10), pg_temp.ap(30))$$, 'the invoice posts to the journal');
select is(
  (select string_agg(l.account_code || ':' || l.debit_satang || '/' || l.credit_satang, ',' order by l.account_code)
   from public.journal_lines l join public.journal_entries e on e.id = l.entry_id
   where e.org_id = pg_temp.ap(10) and e.source_invoice_id = pg_temp.ap(30)),
  '1130:107000/0,2130:0/7000,4100:0/100000',
  'the posted rows debit receivables and credit sales and output VAT'
);
select is(
  (select sum(debit_satang) = sum(credit_satang) from public.journal_lines where org_id = pg_temp.ap(10)),
  true,
  'the trial balance through today balances'
);

-- Close policy defaults and who may change them.
select pg_temp.as_user(3);
select is(public.accounting_close_policy(pg_temp.ap(10))->'approve_roles', '["owner", "admin"]'::jsonb, 'approvers default to owners and admins');
select is((public.accounting_close_policy(pg_temp.ap(10))->>'min_approvals')::integer, 1, 'one approval by default');
select is((public.accounting_close_policy(pg_temp.ap(10))->>'allow_final_unlock')::boolean, false, 'a final lock stays locked by default');
select throws_like($$select public.update_accounting_close_policy(pg_temp.ap(10), '{"minApprovals":2}')$$, '%Only owners and admins can change the close policy.%', 'an accountant cannot change the policy');
select pg_temp.as_user(4);
select throws_like($$select public.accounting_close_policy(pg_temp.ap(10))$$, '%Only owners, admins, and accountants%', 'a member cannot read the policy');
select is((select count(*) from public.accounting_close_policies where org_id = pg_temp.ap(10)), 0::bigint, 'a member sees no policy row');
select pg_temp.as_user(1);
select throws_like($$select public.update_accounting_close_policy(pg_temp.ap(10), '{"approveRoles":["accountant"]}')$$, '%Approvers must be owners or admins%', 'an accountant cannot be an approver');
select throws_like($$select public.update_accounting_close_policy(pg_temp.ap(10), '{"minApprovals":9}')$$, '%Minimum approvals must be 1 to 5.%', 'the minimum is 1 to 5');
select throws_like($$select public.update_accounting_close_policy(pg_temp.ap(10), '{"autoPost":true}')$$, '%Unknown close policy setting.%', 'an unknown setting is refused');

-- January and February 2020: draft journals, an accrual with a reversal date, completed checklists.
select lives_ok($$select public.update_finance_lock_date(pg_temp.ap(10), '2020-01-20')$$, 'the lock moves back to 20 January 2020');
select public.post_draft_journal(pg_temp.ap(10), '2020-01-15', 'ขายเงินสด', pg_temp.lines('1110', '4100', 300000));
select public.post_draft_journal(pg_temp.ap(10), '2020-01-10', 'ค่าเช่าค้างจ่าย', pg_temp.lines('6100', '2110', 5000));
select set_config('ap.accrual', (select id::text from public.journal_entries where org_id = pg_temp.ap(10) and memo = 'ค่าเช่าค้างจ่าย'), true);
select pg_temp.finish_checklist(10, '2020-01');
select pg_temp.finish_checklist(10, '2020-02');

-- Automatic reversal is scheduled by finance users only, after the journal date, once.
select pg_temp.as_user(4);
select throws_like(format('select public.schedule_journal_reversal(%L, %L, ''2020-02-01'')', pg_temp.ap(10), current_setting('ap.accrual')), '%Only owners, admins, and accountants%', 'a member cannot schedule a reversal');
select pg_temp.as_user(3);
select throws_like(format('select public.schedule_journal_reversal(%L, %L, ''2020-01-10'')', pg_temp.ap(10), current_setting('ap.accrual')), '%must be after the journal date%', 'the reversal date is after the journal');
select lives_ok(format('select public.schedule_journal_reversal(%L, %L, ''2020-02-01'')', pg_temp.ap(10), current_setting('ap.accrual')), 'the accountant schedules the reversal for 1 February');
select throws_like(format('select public.schedule_journal_reversal(%L, %L, ''2020-02-02'')', pg_temp.ap(10), current_setting('ap.accrual')), '%already has a reversal date%', 'one reversal per journal');
select is(public.post_due_journal_reversals(pg_temp.ap(10)), '{"posted": 0, "waiting": 1, "skippedClosed": 0}'::jsonb, 'the reversal waits until the lock covers its date');

-- January: the accountant prepares, the owner approves, the month closes through the finance lock.
select throws_like($$select public.submit_accounting_period(pg_temp.ap(10), to_char(now() at time zone 'Asia/Bangkok', 'YYYY-MM'))$$, '%current month stays open%', 'the current month cannot be submitted');
select pg_temp.as_user(4);
select throws_like($$select public.submit_accounting_period(pg_temp.ap(10), '2020-01')$$, '%Only owners, admins, and accountants%', 'a member cannot submit');
select pg_temp.as_user(3);
select is(public.submit_accounting_period(pg_temp.ap(10), '2020-01', 'January ready')->>'status', 'in_review', 'the accountant sends January for review');
select throws_like($$select public.approve_accounting_period(pg_temp.ap(10), '2020-01')$$, '%Your role cannot approve%', 'an accountant cannot approve by default');
select is(public.accounting_period_blockers(pg_temp.ap(10), '2020-01'), '[]'::jsonb, 'nothing blocks January');
select pg_temp.as_user(1);
select is(public.approve_accounting_period(pg_temp.ap(10), '2020-01')->>'status', 'closed', 'one owner approval closes January');
select is(pg_temp.period_status(10, '2020-01-01'), 'closed', 'January is closed');
select is(pg_temp.lock_of(10), '2020-01-31'::date, 'closing moved the existing finance lock to the month end');
select is((select count(*) from public.audit_log where org_id = pg_temp.ap(10) and action = 'period_closed' and meta->>'month' = '2020-01'), 1::bigint, 'the existing month close wrote its row');
select is(
  (select string_agg(action, ',' order by close_chain_seq) from public.audit_log where org_id = pg_temp.ap(10) and action like 'accounting_period_%'),
  'accounting_period_submitted,accounting_period_approved,accounting_period_closed',
  'each status change is on the close chain'
);
select is((select meta->>'filing' from public.audit_log where org_id = pg_temp.ap(10) and action = 'accounting_period_closed'), 'false', 'a period close is not a filing');

-- February: the owner prepares, so the owner cannot approve while an admin can.
select is(public.submit_accounting_period(pg_temp.ap(10), '2020-02')->>'status', 'in_review', 'the owner sends February for review');
select throws_like($$select public.approve_accounting_period(pg_temp.ap(10), '2020-02')$$, '%A different person must approve%', 'the preparer does not approve');
select pg_temp.as_user(2);
select is(public.approve_accounting_period(pg_temp.ap(10), '2020-02')->>'status', 'closed', 'the admin closes February');
select is(pg_temp.lock_of(10), '2020-02-29'::date, 'February closes on the 29th');

-- The reversal posts once the lock covers 1 February, with debit and credit swapped, and only once.
select is(public.post_due_journal_reversals(pg_temp.ap(10)), '{"posted": 1, "waiting": 0, "skippedClosed": 0}'::jsonb, 'the reversal posts');
select is(public.post_due_journal_reversals(pg_temp.ap(10)), '{"posted": 0, "waiting": 0, "skippedClosed": 0}'::jsonb, 'a second run posts nothing');
select is(
  (select string_agg(l.account_code || ':' || l.debit_satang || '/' || l.credit_satang, ',' order by l.line_no)
   from public.journal_reversals r join public.journal_entries e on e.id = r.reversal_entry_id join public.journal_lines l on l.entry_id = e.id
   where r.org_id = pg_temp.ap(10) and e.entry_date = '2020-02-01'),
  '6100:0/5000,2110:5000/0',
  'the reversal swaps debit and credit on 1 February'
);
select is(
  (select sum(l.debit_satang) - sum(l.credit_satang) from public.journal_lines l join public.journal_entries e on e.id = l.entry_id
   where e.org_id = pg_temp.ap(10) and l.account_code = '2110' and e.entry_date between '2020-01-01' and '2020-02-29'),
  0::numeric,
  'the accrual and its reversal net to zero'
);

-- Final lock: January takes no new journal and cannot be reopened.
select pg_temp.as_user(3);
select throws_like($$select public.final_lock_accounting_period(pg_temp.ap(10), '2020-01')$$, '%cannot final-lock%', 'an accountant cannot final-lock');
select pg_temp.as_user(2);
select is(public.final_lock_accounting_period(pg_temp.ap(10), '2020-01')->>'status', 'final_locked', 'the admin final-locks January');
select throws_like($$select public.post_draft_journal(pg_temp.ap(10), '2020-01-20', 'Late', pg_temp.lines('6100', '1110', 100))$$, '%final-locked%', 'a journal cannot post into a final-locked month');
select pg_temp.as_user(1);
select throws_like($$select public.propose_finance_lock(pg_temp.ap(10), '2020-01-15', 'Fix January')$$, '%final-locked accounting period cannot be reopened%', 'a reopen request into a final-locked month is refused at once');
select throws_like($$select public.update_finance_lock_date(pg_temp.ap(10), null)$$, '%final-locked accounting period cannot be reopened%', 'the older lock command cannot reopen it either');

-- Reopening February uses the existing reopen flow: a reason and a second owner or admin.
select is((public.propose_finance_lock(pg_temp.ap(10), '2020-02-10', 'Missing bill')->>'pending')::boolean, true, 'the owner asks to reopen February');
select is(pg_temp.period_status(10, '2020-02-01'), 'closed', 'February stays closed until confirmed');
select pg_temp.as_user(2);
select lives_ok(
  $$select public.confirm_finance_lock_reopen(pg_temp.ap(10), (public.list_finance_lock_reopen_requests(pg_temp.ap(10))->0->>'id')::uuid)$$,
  'the admin confirms the reopen'
);
select is(pg_temp.period_status(10, '2020-02-01'), 'open', 'February is open again');
select is((select cycle from public.accounting_periods where org_id = pg_temp.ap(10) and period_start = '2020-02-01'), 2, 'its earlier approval no longer counts');
select is(pg_temp.period_status(10, '2020-01-01'), 'final_locked', 'January stays final-locked');
select is(
  (select meta->>'previousStatus' || '>' || (meta->>'lockDate') from public.audit_log where org_id = pg_temp.ap(10) and action = 'accounting_period_reopened'),
  'closed>2020-02-10',
  'the reopen is on the close chain with the new lock'
);

-- Sending back needs a reason and starts a new cycle.
select pg_temp.as_user(3);
select is(public.submit_accounting_period(pg_temp.ap(10), '2020-02')->>'status', 'in_review', 'the accountant resubmits February');
select pg_temp.as_user(1);
select throws_like($$select public.return_accounting_period(pg_temp.ap(10), '2020-02', ' ')$$, '%A reason is required.%', 'a return needs a reason');
select is(public.return_accounting_period(pg_temp.ap(10), '2020-02', 'Attach the bank statement')->>'status', 'open', 'the owner sends February back');

-- A policy that needs a review first and two approvals.
select lives_ok($$select public.update_accounting_close_policy(pg_temp.ap(10), '{"requireReview":true,"minApprovals":2}')$$, 'the owner requires a review and two approvals');
select is((select count(*) from public.audit_log where org_id = pg_temp.ap(10) and action = 'close_policy_updated' and close_chain_sha256 is not null), 1::bigint, 'the policy change is on the close chain');
select pg_temp.as_user(3);
select is(public.submit_accounting_period(pg_temp.ap(10), '2020-02')->>'status', 'in_review', 'February is in review again');
select pg_temp.as_user(1);
select throws_like($$select public.approve_accounting_period(pg_temp.ap(10), '2020-02')$$, '%Review this period before approving it.%', 'approval waits for a review');
select pg_temp.as_user(3);
select throws_like($$select public.review_accounting_period(pg_temp.ap(10), '2020-02')$$, '%A different person must review%', 'the preparer does not review');
select pg_temp.as_user(2);
select is((public.review_accounting_period(pg_temp.ap(10), '2020-02')->>'reviewed')::boolean, true, 'the admin reviews February');
select is(public.approve_accounting_period(pg_temp.ap(10), '2020-02')->>'status', 'in_review', 'one of two approvals keeps February in review');
select throws_like($$select public.approve_accounting_period(pg_temp.ap(10), '2020-02')$$, '%already approved%', 'the same person cannot approve twice');
select pg_temp.as_user(1);
select is(public.approve_accounting_period(pg_temp.ap(10), '2020-02')->>'status', 'closed', 'the second approval closes February');
select is(pg_temp.lock_of(10), '2020-02-29'::date, 'the lock is back at the end of February');

-- Opening balances come from the migration import; the period rules apply to that batch.
reset role;
insert into public.migration_batches(id, org_id, entity, source, digest, profile, rows, approved_by) values
  (pg_temp.ap(40), pg_temp.ap(10), 'opening_balance', 'legacy', repeat('a', 64), '{"options":{"as_of":"2020-01-01"}}', '[]', pg_temp.ap(1)),
  (pg_temp.ap(41), pg_temp.ap(10), 'opening_balance', 'legacy', repeat('b', 64), '{"options":{"as_of":"2020-01-01"}}', '[]', pg_temp.ap(1));
select throws_like($$update public.migration_batches set state = 'imported' where id = pg_temp.ap(40)$$, '%is closed. Reopen it first.%', 'opening balances are refused while a later period is closed');
update public.accounting_close_policies set allow_final_unlock = true where org_id = pg_temp.ap(10);
update public.accounting_periods set status = 'open' where org_id = pg_temp.ap(10);
select lives_ok($$update public.migration_batches set state = 'imported' where id = pg_temp.ap(40)$$, 'one opening balance set imports while the periods are open');
select throws_like($$update public.migration_batches set state = 'imported' where id = pg_temp.ap(41)$$, '%already imported%', 'a second set for the same date is refused');
update public.accounting_periods set status = 'closed' where org_id = pg_temp.ap(10);
select throws_like($$update public.migration_batches set state = 'reverted' where id = pg_temp.ap(40)$$, '%is closed. Reopen it first.%', 'rolling opening balances back also needs the period open');
update public.accounting_periods set status = 'final_locked' where org_id = pg_temp.ap(10) and period_start = '2020-01-01';

-- A policy that allows it can reopen a final-locked month through the same flow.
select pg_temp.as_user(1);
set local role authenticated;
select is((public.propose_finance_lock(pg_temp.ap(10), '2019-12-31', 'Restate opening')->>'pending')::boolean, true, 'with the policy switch, a final-locked reopen can be requested');
select pg_temp.as_user(2);
select lives_ok(
  $$select public.confirm_finance_lock_reopen(pg_temp.ap(10), (public.list_finance_lock_reopen_requests(pg_temp.ap(10))->0->>'id')::uuid)$$,
  'the admin confirms it'
);
select is(pg_temp.period_status(10, '2020-01-01'), 'open', 'January is open');

-- A tracked earlier month that is still open blocks a later close.
select pg_temp.as_user(1);
select lives_ok($$select public.update_accounting_close_policy(pg_temp.ap(10), '{"requireReview":false,"minApprovals":1}')$$, 'back to one approval without review');
select pg_temp.as_user(3);
select is(public.submit_accounting_period(pg_temp.ap(10), '2020-02')->>'status', 'in_review', 'February is submitted while January is open');
select pg_temp.as_user(1);
select throws_like($$select public.approve_accounting_period(pg_temp.ap(10), '2020-02')$$, '%Close the earlier accounting period first.%', 'February waits for January');

-- A workspace with one owner: the owner prepares and approves, and the activity row says so.
select pg_temp.as_user(5);
select public.install_thai_sme_chart(pg_temp.ap(11));
select public.update_finance_lock_date(pg_temp.ap(11), '2020-01-20');
select public.post_draft_journal(pg_temp.ap(11), '2020-01-05', 'ทุนเริ่มต้น', pg_temp.lines('1110', '3100', 1000000));
select pg_temp.finish_checklist(11, '2020-01');
select public.submit_accounting_period(pg_temp.ap(11), '2020-01');
select is(public.approve_accounting_period(pg_temp.ap(11), '2020-01')->>'status', 'closed', 'a single owner closes their own month');
select is((select solo from public.accounting_period_approvals where org_id = pg_temp.ap(11)), true, 'the approval is marked as the preparer''s own');
select is((select meta->>'solo' from public.audit_log where org_id = pg_temp.ap(11) and action = 'accounting_period_approved'), 'true', 'the activity row records it');

-- Reads stay inside the workspace and the finance roles.
select is((select count(*) from public.accounting_periods where org_id = pg_temp.ap(10)), 0::bigint, 'another workspace owner cannot read the periods');
select is((select count(*) from public.journal_reversals where org_id = pg_temp.ap(10)), 0::bigint, 'nor the reversals');
select throws_like($$select public.submit_accounting_period(pg_temp.ap(10), '2020-03')$$, '%Only owners, admins, and accountants%', 'nor act on them');
select pg_temp.as_user(4);
select is((select count(*) from public.accounting_periods where org_id = pg_temp.ap(10)), 0::bigint, 'a member cannot read the periods');
select is((select count(*) from public.accounting_period_approvals where org_id = pg_temp.ap(10)), 0::bigint, 'nor the approvals');
select pg_temp.as_user(3);
select ok((select count(*) from public.accounting_periods where org_id = pg_temp.ap(10)) >= 2, 'an accountant reads the periods');
select throws_like(
  $$insert into public.audit_log(org_id, entity, entity_id, action, summary) values (pg_temp.ap(10), 'organization', pg_temp.ap(10), 'accounting_period_closed', 'forged')$$,
  '%Reserved audit action requires its command%',
  'a period close row cannot be typed in'
);
select throws_like(
  $$update public.accounting_periods set status = 'closed' where org_id = pg_temp.ap(10)$$,
  '%permission denied%',
  'the status cannot be written directly'
);
select is((public.verify_close_activity_chain(pg_temp.ap(10))->>'ok')::boolean, true, 'the close chain verifies');

select * from finish();
rollback;
