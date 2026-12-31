begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.rs_id(n integer) returns uuid language sql immutable as $$
  select ('c7b00000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.as_user(n integer) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.rs_id(n))::text, true);
$$;
create function pg_temp.template() returns uuid language sql as $$
  select current_setting('rs.monthly')::uuid;
$$;
create function pg_temp.lines(debit integer, account text default '6100') returns jsonb language sql immutable as $$
  select jsonb_build_array(
    jsonb_build_object('accountCode', account, 'debitSatang', debit, 'creditSatang', 0),
    jsonb_build_object('accountCode', '1110', 'debitSatang', 0, 'creditSatang', debit)
  );
$$;
create function pg_temp.edit(memo text, end_date date, lines jsonb) returns void language sql as $$
  select public.update_recurring_journal(pg_temp.rs_id(10), pg_temp.template(), memo, end_date, lines);
$$;
create function pg_temp.entry_figures(p_date date) returns text language sql as $$
  select string_agg(e.memo || '|' || l.account_code || ':' || l.debit_satang || '/' || l.credit_satang, ',' order by l.line_no)
  from public.journal_entries e join public.journal_lines l on l.entry_id = e.id
  where e.org_id = pg_temp.rs_id(10) and e.entry_date = p_date;
$$;

insert into auth.users(id, email, email_confirmed_at) values
  (pg_temp.rs_id(1), 'synthetic-schedule-owner@example.invalid', now()),
  (pg_temp.rs_id(2), 'synthetic-schedule-member@example.invalid', now()),
  (pg_temp.rs_id(3), 'synthetic-schedule-outsider@example.invalid', now());
insert into public.organizations(id, name, slug) values
  (pg_temp.rs_id(10), 'Synthetic recurring schedule', 'synthetic-recurring-schedule'),
  (pg_temp.rs_id(11), 'Synthetic other workspace', 'synthetic-recurring-other');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.rs_id(10), pg_temp.rs_id(1), 'owner'),
  (pg_temp.rs_id(10), pg_temp.rs_id(2), 'member'),
  (pg_temp.rs_id(11), pg_temp.rs_id(3), 'owner');

-- The date rule lives in one function
select is(private.recurring_journal_date_status(null, null, '2020-01-31'), 'waiting', 'without a finance lock every date waits');
select is(private.recurring_journal_date_status('2020-01-31', null, '2020-02-01'), 'waiting', 'a date after the lock waits');
select is(private.recurring_journal_date_status('2020-01-31', null, '2020-01-31'), 'due', 'a date the lock covers is due');
select is(private.recurring_journal_date_status('2020-03-31', '2020-02-29', '2020-02-29'), 'closed', 'a date on an accepted close is closed');
select is(private.recurring_journal_date_status('2020-03-31', '2020-02-29', '2020-03-01'), 'due', 'the day after an accepted close is due');

select pg_temp.as_user(1);
set local role authenticated;
select lives_ok($$select public.install_thai_sme_chart(pg_temp.rs_id(10))$$, 'the owner installs the chart');
select lives_ok(
  $$select public.create_recurring_journal(pg_temp.rs_id(10), 'ค่าเช่าค้างจ่าย', 'monthly', '2020-01-31', null, true, pg_temp.lines(5000))$$,
  'the owner saves a monthly accrual'
);
select set_config('rs.monthly', (select id::text from public.recurring_journals where org_id = pg_temp.rs_id(10)), true);
select lives_ok($$select public.update_finance_lock_date(pg_temp.rs_id(10), '2020-02-29')$$, 'the owner locks through February');
select is(
  public.post_recurring_journal(pg_temp.rs_id(10), pg_temp.template()),
  '{"posted":2,"reversed":1,"skippedClosed":0}'::jsonb,
  'January and February post, and January reverses'
);

-- Editing
select throws_ok(
  $$select pg_temp.edit('ค่าเช่าใหม่', null, pg_temp.lines(6000, '9999'))$$,
  'P0001', 'Journal line account is not on the chart.', 'an edit uses the same line rules'
);
select throws_ok($$select pg_temp.edit('   ', null, pg_temp.lines(6000))$$, 'P0001', 'Enter a memo of at most 170 characters.', 'an edit needs a memo');
select throws_ok($$select pg_temp.edit('ค่าเช่าใหม่', '2020-01-30', pg_temp.lines(6000))$$, 'P0001', 'The end date cannot be before the start date.', 'the end date cannot precede the start date');
select throws_ok(
  $$select pg_temp.edit('ค่าเช่าใหม่', '2020-02-28', pg_temp.lines(6000))$$,
  'P0001', 'The end date cannot be before an entry that is already posted.', 'the end date cannot drop a posted entry and its owed reversal'
);
select throws_ok(
  $$update public.recurring_journals set memo = 'direct' where org_id = pg_temp.rs_id(10)$$,
  '42501', null, 'a signed-in user still cannot edit a template directly'
);
select pg_temp.as_user(2);
select throws_ok(
  $$select pg_temp.edit('สมาชิก', null, pg_temp.lines(6000))$$,
  'P0001', 'Only owners, admins, and accountants can manage recurring journals', 'a member cannot edit a template'
);
select pg_temp.as_user(3);
select throws_ok(
  $$select public.update_recurring_journal(pg_temp.rs_id(10), 'c7b00000-0000-4000-8000-000000000099', 'x', null, pg_temp.lines(6000))$$,
  'P0001', 'Only owners, admins, and accountants can manage recurring journals', 'another workspace owner cannot edit it'
);
select pg_temp.as_user(1);
select lives_ok($$select pg_temp.edit('  ค่าเช่าใหม่  ', '2020-12-31', pg_temp.lines(6000, '5100'))$$, 'the owner edits memo, end date and lines');
select is(
  (select memo || '|' || end_date::text || '|' || (lines->0->>'accountCode') from public.recurring_journals where id = pg_temp.template()),
  'ค่าเช่าใหม่|2020-12-31|5100',
  'the template holds the new values'
);
select is(
  (select count(*) from public.audit_log where org_id = pg_temp.rs_id(10) and action = 'recurring_journal_updated' and entity_id = pg_temp.template()),
  1::bigint,
  'the edit is in the audit log'
);

-- Posted entries are not rewritten
select is(pg_temp.entry_figures('2020-01-31'), 'ค่าเช่าค้างจ่าย|6100:5000/0,ค่าเช่าค้างจ่าย|1110:0/5000', 'the January entry keeps its memo and lines');
select is(pg_temp.entry_figures('2020-02-29'), 'ค่าเช่าค้างจ่าย|6100:5000/0,ค่าเช่าค้างจ่าย|1110:0/5000', 'the February entry keeps its memo and lines');
select is(
  pg_temp.entry_figures('2020-02-01'),
  'กลับรายการ / Reversal: ค่าเช่าค้างจ่าย|6100:0/5000,กลับรายการ / Reversal: ค่าเช่าค้างจ่าย|1110:5000/0',
  'the posted reversal keeps its memo and lines'
);
select is(public.post_recurring_journal(pg_temp.rs_id(10), pg_temp.template()), '{"posted":0,"reversed":0,"skippedClosed":0}'::jsonb, 'an edit alone posts nothing');

-- Later entries use the new values
select lives_ok($$select public.update_finance_lock_date(pg_temp.rs_id(10), '2020-03-31')$$, 'the owner locks through March');
select is(
  public.post_recurring_journal(pg_temp.rs_id(10), pg_temp.template()),
  '{"posted":1,"reversed":1,"skippedClosed":0}'::jsonb,
  'March posts and February reverses'
);
select is(pg_temp.entry_figures('2020-03-31'), 'ค่าเช่าใหม่|5100:6000/0,ค่าเช่าใหม่|1110:0/6000', 'the March entry uses the new memo and lines');
select is(
  pg_temp.entry_figures('2020-03-01'),
  'กลับรายการ / Reversal: ค่าเช่าใหม่|6100:0/5000,กลับรายการ / Reversal: ค่าเช่าใหม่|1110:5000/0',
  'the February reversal mirrors the posted February lines, not the edited template'
);
select is(
  (select count(*) from (
    select l.account_code
    from public.recurring_journal_postings p
    join public.journal_lines l on l.entry_id = p.entry_id
    where p.org_id = pg_temp.rs_id(10) and p.period_date = '2020-02-29'
    group by l.account_code
    having sum(l.debit_satang) <> sum(l.credit_satang)
  ) open_accounts),
  0::bigint,
  'the pre-edit accrual and its post-edit reversal still net to zero'
);
select lives_ok($$select pg_temp.edit('ค่าเช่าใหม่', '2020-03-31', pg_temp.lines(6000, '5100'))$$, 'the end date can sit on the last posted entry');
select lives_ok(
  $$select public.stop_recurring_journal(pg_temp.rs_id(10), pg_temp.template())$$,
  'the owner stops the template'
);
select throws_ok($$select pg_temp.edit('หยุดแล้ว', null, pg_temp.lines(6000))$$, 'P0001', 'Recurring journal not found', 'a stopped template cannot be edited');
select lives_ok(
  $$select public.create_recurring_journal(pg_temp.rs_id(10), 'ค่าบริการรายไตรมาส', 'quarterly', '2020-01-15', null, false, pg_temp.lines(3000, '5100'))$$,
  'the owner saves a quarterly template'
);
select set_config('rs.quarterly', (select id::text from public.recurring_journals where org_id = pg_temp.rs_id(10) and frequency = 'quarterly'), true);

-- The scheduler: the server service role runs the same command without a member session
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'anon')::text, true);
set local role anon;
select throws_ok(
  $$select public.post_recurring_journal(pg_temp.rs_id(10), pg_temp.rs_id(99))$$,
  '42501', null, 'an anonymous caller cannot post'
);
reset role;
select set_config('request.jwt.claims', jsonb_build_object('role', 'service_role')::text, true);
set local role service_role;
select is(
  public.post_recurring_journal(pg_temp.rs_id(10), current_setting('rs.quarterly')::uuid),
  '{"posted":1,"reversed":0,"skippedClosed":0}'::jsonb,
  'the scheduler posts the due January quarter'
);
select is(
  public.post_recurring_journal(pg_temp.rs_id(10), current_setting('rs.quarterly')::uuid),
  '{"posted":0,"reversed":0,"skippedClosed":0}'::jsonb,
  'a repeated scheduled run posts nothing twice'
);
select throws_ok(
  $$select public.post_recurring_journal(pg_temp.rs_id(11), current_setting('rs.quarterly')::uuid)$$,
  'P0001', 'Recurring journal not found', 'the scheduler cannot post a template under another workspace'
);
select is(
  (select created_by from public.journal_entries where org_id = pg_temp.rs_id(10) and entry_date = '2020-01-15'),
  null,
  'a scheduled entry names no member as its author'
);
select is(
  (select count(*) from public.audit_log where org_id = pg_temp.rs_id(10) and action = 'journal_draft_posted' and entity_id = (select id from public.journal_entries where org_id = pg_temp.rs_id(10) and entry_date = '2020-01-15') and actor_id is null),
  1::bigint,
  'the scheduled entry is on the close-activity chain'
);
select throws_ok(
  $$select public.update_recurring_journal(pg_temp.rs_id(10), pg_temp.template(), 'x', null, pg_temp.lines(6000))$$,
  '42501', null, 'the service role cannot edit a template'
);
select is(
  (select array_agg(id order by id) from public.recurring_journals where org_id = pg_temp.rs_id(10)),
  (select array_agg(id order by id) from (values (pg_temp.template()), (current_setting('rs.quarterly')::uuid)) v(id)),
  'the scheduler can list template identities'
);
select throws_ok($$select memo from public.recurring_journals$$, '42501', null, 'the scheduler cannot read template contents directly');
reset role;
select pg_temp.as_user(1);
set local role authenticated;
select is((public.verify_close_activity_chain(pg_temp.rs_id(10))->>'ok')::boolean, true, 'the close chain still holds');
select is(
  (select sum(debit_satang) - sum(credit_satang) from public.journal_lines where org_id = pg_temp.rs_id(10)),
  0::numeric,
  'the ledger still balances'
);

select * from finish();
rollback;
