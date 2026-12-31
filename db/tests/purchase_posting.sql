begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- Synthetic data only. Posting rules, posting settings, purchase-side draft journal and the
-- pending-postings list (20261224010001..3). Amounts in satang.
--   bill B1   107000 incl. 7000 VAT        -> Dr expense 100000, Dr VAT input 7000, Cr AP 107000
--   bill B2    53500 incl. 3500 VAT, stock -> Dr inventory 50000, Dr VAT input 3500, Cr AP 53500
--   credit C1 -10700 incl. -700 VAT        -> Dr AP 10700, Cr expense 10000, Cr VAT input 700
--   cost K1     5000 no vendor             -> Dr expense 5000, Cr AP 5000
--   run 1 pays B1 with 3% withholding      -> Dr AP 107000, Cr WHT payable 3000, Cr bank 104000
--   claim      25050                       -> Dr expense 25050, Cr accrued 25050
create function pg_temp.pp_id(n integer) returns uuid language sql immutable as $$select ('a5240000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.today() returns date language sql stable as $$select (now() at time zone 'Asia/Bangkok')::date$$;
-- Last completed month: every date in it is before today, so the finance lock can cover it.
create function pg_temp.m_start() returns date language sql stable as $$select (date_trunc('month', pg_temp.today()) - interval '1 month')::date$$;
create function pg_temp.m_end() returns date language sql stable as $$select (date_trunc('month', pg_temp.today()) - interval '1 day')::date$$;
create function pg_temp.month() returns text language sql stable as $$select to_char(pg_temp.m_start(), 'YYYY-MM')$$;
create function pg_temp.act_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('sub', pg_temp.pp_id(n), 'role', 'authenticated', 'aal', 'aal2')::text, true);
$$;
create function pg_temp.entry_of(doc uuid) returns uuid language sql stable as $$
  select entry_id from public.document_postings where doc_id = doc and reversal_entry_id is null
$$;
create function pg_temp.lines_of(entry uuid) returns text language sql stable as $$
  select string_agg(account_code || case when debit_satang > 0 then ' Dr ' || debit_satang else ' Cr ' || credit_satang end, ', ' order by line_no)
  from public.journal_lines where entry_id = entry
$$;
grant execute on function pg_temp.pp_id(integer), pg_temp.today(), pg_temp.m_start(), pg_temp.m_end(), pg_temp.month(), pg_temp.entry_of(uuid), pg_temp.lines_of(uuid) to authenticated;

-- Catalog checks.
select is((select count(*)::int from pg_catalog.pg_attribute a join pg_catalog.pg_class c on c.oid = a.attrelid join pg_catalog.pg_namespace n on n.oid = c.relnamespace
  left join public.privacy_classification p on p.table_name = c.relname and p.column_name = a.attname
  where n.nspname = 'public' and c.relname in ('posting_rules', 'posting_settings', 'document_postings') and a.attnum > 0 and not a.attisdropped and p.table_name is null), 0,
  'every new posting column is classified');
select ok((select bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in ('public.posting_rules'::regclass, 'public.posting_settings'::regclass, 'public.document_postings'::regclass)),
  'posting tables force row level security');
select ok(not has_function_privilege('anon', 'public.post_purchase_document(uuid,text,uuid)', 'execute'), 'anonymous callers cannot post');
select ok(not has_function_privilege('anon', 'public.pending_postings(uuid,text)', 'execute'), 'anonymous callers cannot list pending postings');
select ok(not has_function_privilege('authenticated', 'private.post_purchase_document(uuid,text,uuid)', 'execute'), 'the unchecked posting core is not callable');

insert into auth.users(id, email, email_confirmed_at) select pg_temp.pp_id(n), 'synthetic-posting-' || n || '@example.invalid', now() from generate_series(1, 5) n;
-- Two-step sign-in is required by default; the synthetic users carry a verified factor.
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at)
  select pg_temp.pp_id(100 + n), pg_temp.pp_id(n), 'totp', 'verified', now(), now() from generate_series(1, 5) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.pp_id(10), 'Synthetic posting workspace', 'synthetic-posting-a524'),
  (pg_temp.pp_id(11), 'Synthetic other workspace', 'synthetic-posting-other-a524');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.pp_id(10), pg_temp.pp_id(1), 'owner'),
  (pg_temp.pp_id(10), pg_temp.pp_id(2), 'accountant'),
  (pg_temp.pp_id(10), pg_temp.pp_id(3), 'member'),
  (pg_temp.pp_id(11), pg_temp.pp_id(4), 'owner'),
  (pg_temp.pp_id(10), pg_temp.pp_id(5), 'member');
insert into public.hr_leave_allowances(org_id, employee_id, year, manager_id, quota_days)
  values (pg_temp.pp_id(10), pg_temp.pp_id(5), extract(year from now() at time zone 'Asia/Bangkok'), pg_temp.pp_id(1), 0);
insert into public.vendors(id, org_id, name) values (pg_temp.pp_id(20), pg_temp.pp_id(10), 'Synthetic supplier');
insert into public.costs(id, org_id, category, amount_satang, input_vat_satang, input_vat_rate, incurred_on, vendor, vendor_id, bill_number, bill_date, due_date, purchase_cost_kind) values
  (pg_temp.pp_id(31), pg_temp.pp_id(10), 'other', 107000, 7000, 7, pg_temp.m_start() + 4, 'Synthetic supplier', pg_temp.pp_id(20), 'POST-B1', pg_temp.m_start() + 4, pg_temp.today(), 'bill'),
  (pg_temp.pp_id(32), pg_temp.pp_id(10), 'inventory', 53500, 3500, 7, pg_temp.m_start() + 5, 'Synthetic supplier', pg_temp.pp_id(20), 'POST-B2', pg_temp.m_start() + 5, pg_temp.today(), 'bill'),
  (pg_temp.pp_id(33), pg_temp.pp_id(10), 'other', -10700, -700, 7, pg_temp.m_start() + 6, 'Synthetic supplier', pg_temp.pp_id(20), 'POST-C1', pg_temp.m_start() + 6, pg_temp.today(), 'credit'),
  (pg_temp.pp_id(35), pg_temp.pp_id(10), 'other', 21400, 1400, 7, pg_temp.today(), 'Synthetic supplier', pg_temp.pp_id(20), 'POST-B3', pg_temp.today(), pg_temp.today(), 'bill'),
  (pg_temp.pp_id(36), pg_temp.pp_id(10), 'other', 9900, 0, 0, pg_temp.m_start() + 7, 'Synthetic supplier', pg_temp.pp_id(20), 'POST-B4', pg_temp.m_start() + 7, pg_temp.today(), 'bill');
insert into public.costs(id, org_id, category, amount_satang, incurred_on, vendor) values
  (pg_temp.pp_id(34), pg_temp.pp_id(10), 'software', 5000, pg_temp.m_start() + 8, 'Synthetic SaaS');

set local role authenticated;

-- Defaults come from the Thai SME chart; nothing is automatic until someone turns it on.
select pg_temp.act_as(1);
select lives_ok($$select public.install_thai_sme_chart(pg_temp.pp_id(10))$$, 'the owner installs the chart');
select is((select name_en from public.gl_accounts where org_id = pg_temp.pp_id(10) and code = '2180'), 'Accrued expenses', 'the chart now carries accrued expenses');
select is(public.posting_setup(pg_temp.pp_id(10))->>'periodRule', 'closed_only', 'the default period rule is the closed-period rule');
select is(public.posting_setup(pg_temp.pp_id(10))->'modes', '{"vendor_bill": "manual", "expense_claim": "manual", "vendor_payment": "manual"}'::jsonb, 'every document type starts manual');
select is((select r->>'accountCode' from jsonb_array_elements(public.posting_setup(pg_temp.pp_id(10))->'rules') r where r->>'docType' = 'expense_claim' and r->>'lineRole' = 'payable'), '2180', 'an approved claim credits accrued expenses by default');
select is(jsonb_array_length(public.posting_setup(pg_temp.pp_id(10))->'rules'), 9, 'nine rules are listed');

-- A member and another workspace cannot read or change any of it.
select pg_temp.act_as(3);
select throws_ok($$select public.posting_setup(pg_temp.pp_id(10))$$, 'P0001', 'Only owners, admins, and accountants can read posting rules', 'a member cannot read posting rules');
select throws_ok($$select public.set_posting_rule(pg_temp.pp_id(10), 'vendor_bill', 'expense', '5100')$$, 'P0001', 'Only owners, admins, and accountants can change posting rules', 'a member cannot change a rule');
select throws_ok($$select public.set_posting_settings(pg_temp.pp_id(10), 'open_only', 'manual', 'manual', 'manual')$$, 'P0001', 'Only owners, admins, and accountants can change posting settings', 'a member cannot change settings');
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(31))$$, 'P0001', 'Only owners, admins, and accountants can post a draft journal', 'a member cannot post');
select throws_ok($$select * from public.pending_postings(pg_temp.pp_id(10), pg_temp.month())$$, 'P0001', 'Only owners, admins, and accountants can review postings', 'a member cannot list pending postings');
select pg_temp.act_as(4);
select throws_ok($$select public.set_posting_rule(pg_temp.pp_id(10), 'vendor_bill', 'expense', '5100')$$, 'P0001', 'Only owners, admins, and accountants can change posting rules', 'another workspace owner cannot change a rule here');
select throws_ok($$select * from public.pending_postings(pg_temp.pp_id(10), pg_temp.month())$$, 'P0001', 'Only owners, admins, and accountants can review postings', 'another workspace owner cannot list pending postings here');

-- The accountant changes a rule; the account must exist and be of the right kind.
select pg_temp.act_as(2);
select throws_ok($$select public.set_posting_rule(pg_temp.pp_id(10), 'vendor_bill', 'payable', '6100')$$, 'P0001', 'This line needs an account of kind liability.', 'a payable line refuses an expense account');
select throws_ok($$select public.set_posting_rule(pg_temp.pp_id(10), 'vendor_bill', 'expense', '6999')$$, 'P0001', 'Journal line account is not on the chart.', 'an account that is not on the chart is refused');
select throws_ok($$select public.set_posting_rule(pg_temp.pp_id(10), 'vendor_bill', 'discount', '6100')$$, 'P0001', 'Unknown posting rule.', 'an unknown line role is refused');
select lives_ok($$select public.set_posting_rule(pg_temp.pp_id(10), 'vendor_bill', 'expense', '5100')$$, 'the accountant points vendor-bill expense at cost of goods sold');
select is((select account_code from public.posting_rules where org_id = pg_temp.pp_id(10) and doc_type = 'vendor_bill' and line_role = 'expense'), '5100', 'the rule is stored');
select is((select count(*)::int from public.audit_log where org_id = pg_temp.pp_id(10) and action = 'posting_rule_updated'), 1, 'the change is in the activity log');
select throws_ok($$select public.set_posting_settings(pg_temp.pp_id(10), 'closed_only', 'auto', 'manual', 'manual')$$, 'P0001', 'Automatic posting needs the open-period rule.', 'auto posting is refused under the closed-period rule');
select throws_ok($$update public.posting_rules set account_code = '6100'$$, '42501', null, 'rules change only through the command');

select pg_temp.act_as(4);
select is((select count(*)::int from public.posting_rules where org_id = pg_temp.pp_id(10)), 0, 'another workspace reads no rules here');

-- Manual posting under the closed-period rule: nothing posts until the month is locked.
select pg_temp.act_as(1);
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(31))$$, 'P0001', 'Post a journal only into a closed period.', 'an open month does not post under the default rule');
select lives_ok($$select public.update_finance_lock_date(pg_temp.pp_id(10), pg_temp.m_end())$$, 'the owner locks last month');
select lives_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(31))$$, 'the vendor bill posts into the locked month');
select is(pg_temp.lines_of(pg_temp.entry_of(pg_temp.pp_id(31))), '5100 Dr 100000, 1140 Dr 7000, 2110 Cr 107000', 'the bill uses the stored rule, input VAT and payables');
select is((select entry_date from public.journal_entries where id = pg_temp.entry_of(pg_temp.pp_id(31))), pg_temp.m_start() + 4, 'the entry is dated on the bill date');
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(31))$$, 'P0001', 'This document is already posted.', 'a document posts once');
select lives_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(32))$$, 'a stock bill posts');
select is(pg_temp.lines_of(pg_temp.entry_of(pg_temp.pp_id(32))), '1160 Dr 50000, 1140 Dr 3500, 2110 Cr 53500', 'a stock bill debits inventory');
select lives_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(33))$$, 'a vendor credit posts');
select is(pg_temp.lines_of(pg_temp.entry_of(pg_temp.pp_id(33))), '5100 Cr 10000, 1140 Cr 700, 2110 Dr 10700', 'a vendor credit mirrors the bill');
select pg_temp.act_as(2);
select lives_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(34))$$, 'the accountant posts a recorded cost');
select is(pg_temp.lines_of(pg_temp.entry_of(pg_temp.pp_id(34))), '5100 Dr 5000, 2110 Cr 5000', 'a cost without VAT has two lines');
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(99))$$, 'P0001', 'Only a vendor bill or a recorded cost can post here.', 'an unknown cost is refused');
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'sales_invoice', pg_temp.pp_id(31))$$, 'P0001', 'Unknown posting document type.', 'sales documents keep their own commands');

-- A posted cost keeps its amounts.
select pg_temp.act_as(1);
select throws_ok($$update public.costs set amount_satang = 6000 where id = pg_temp.pp_id(34)$$, 'P0001', 'This cost is posted to the draft journal. Reverse the posting before changing its amount, date, or category.', 'a posted cost amount cannot change');
select throws_ok($$delete from public.costs where id = pg_temp.pp_id(34)$$, 'P0001', 'This cost is posted to the draft journal. Reverse the posting before deleting it.', 'a posted cost cannot be deleted');
select lives_ok($$update public.costs set notes = 'Synthetic note' where id = pg_temp.pp_id(34)$$, 'a note on a posted cost can still change');

-- The pending list for last month: B4 is the only purchase document left.
select pg_temp.act_as(2);
select is((select string_agg(doc_type || ':' || doc_number || ':' || amount_satang || ':' || action, ' ' order by doc_number) from public.pending_postings(pg_temp.pp_id(10), pg_temp.month())),
  'vendor_bill:POST-B4:9900:post', 'only the unposted bill is pending');
select is((select href from public.pending_postings(pg_temp.pp_id(10), pg_temp.month())), '/finance?tab=costs', 'the row links to the document list');
select throws_ok($$select * from public.pending_postings(pg_temp.pp_id(10), '2026-13')$$, 'P0001', 'Enter a month as YYYY-MM.', 'a bad month is refused');

-- Vendor payment with withholding, under the open-period rule.
select pg_temp.act_as(1);
create temp table pp_runs(label text, run_id uuid);
grant all on pp_runs to authenticated;
insert into pp_runs select 'run1', public.run_vendor_payment(pg_temp.pp_id(10), pg_temp.pp_id(90), pg_temp.today(),
  jsonb_build_array(jsonb_build_object('cost_id', pg_temp.pp_id(31), 'rate_bps', 300, 'form', 'pnd53', 'income_type', 'service_40_8')));
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_payment', (select run_id from pp_runs where label = 'run1'))$$, 'P0001', 'Post a journal only into a closed period.', 'today does not post under the closed-period rule');
select lives_ok($$select public.set_posting_settings(pg_temp.pp_id(10), 'open_only', 'manual', 'manual', 'manual')$$, 'the owner switches to the open-period rule');
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(36))$$, 'P0001', 'Finance period is locked', 'a locked date is refused under the open-period rule');
select lives_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_payment', (select run_id from pp_runs where label = 'run1'))$$, 'the payment run posts');
select is(pg_temp.lines_of(pg_temp.entry_of((select run_id from pp_runs where label = 'run1'))), '2110 Dr 107000, 2140 Cr 3000, 1120 Cr 104000', 'payables clear, withholding payable and bank are credited');
select throws_ok($$select public.cancel_purchase_withholding(pg_temp.pp_id(10), (select id from public.purchase_withholdings where cost_id = pg_temp.pp_id(31)), 'Synthetic wrong rate')$$,
  'P0001', 'Reverse the vendor payment posting before cancelling this withholding.', 'a posted withholding cannot be cancelled underneath the journal');
insert into pp_runs select 'run2', public.run_vendor_payment(pg_temp.pp_id(10), pg_temp.pp_id(91), pg_temp.today(), jsonb_build_array(jsonb_build_object('cost_id', pg_temp.pp_id(35))));
select throws_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_payment', (select run_id from pp_runs where label = 'run2'))$$, 'P0001', 'Post the vendor bills in this payment run first.', 'a payment waits for its bills');

-- Auto mode: the approval and the posting are one transaction.
-- The auto-posting triggers are deferred to commit; this test never commits, so fire them per statement.
set constraints auto_post_vendor_bill, auto_post_vendor_payment, auto_post_expense_claim immediate;
select lives_ok($$select public.set_posting_settings(pg_temp.pp_id(10), 'open_only', 'auto', 'auto', 'auto')$$, 'the owner turns on automatic posting');
select pg_temp.act_as(5);
create temp table pp_claims(label text, claim_id uuid);
grant all on pp_claims to authenticated;
-- Existing typed stock lines keep their category through correction, including mixed claims.
savepoint stock;
insert into pp_claims select 'stock',claim_id from public.capture_expense_claim(
  pg_temp.pp_id(10),gen_random_uuid(),'Stock',pg_temp.today(),'inventory','Synthetic stock',4200);
select public.save_expense_receipt(pg_temp.pp_id(10),(select claim_id from pp_claims where label='stock'),
  null,null,'Supplies',pg_temp.today(),5200);
insert into pp_claims select 'mixed', public.create_expense_claim(pg_temp.pp_id(10),'Mixed claim');
insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang)
  select pg_temp.pp_id(10),claim_id,pg_temp.today(),kind::public.cost_category,'Synthetic',amount
  from pp_claims cross join (values ('inventory',2010),('marketing',3800),('inventory',990),('other',201)) v(kind,amount)
  where label='mixed';
select public.transition_expense_claim(pg_temp.pp_id(10),claim_id,'submitted') from pp_claims;
select pg_temp.act_as(1);
create temp table burn_before as select (public.assistant_finance_snapshot(pg_temp.pp_id(10))->>'monthly_burn_satang')::bigint as amount;
select public.transition_expense_claim(pg_temp.pp_id(10),claim_id,'approved') from pp_claims where label='stock';
select is((select pg_temp.lines_of(pg_temp.entry_of(claim_id)) from pp_claims where label='stock'),
  '1160 Dr 5200, 2180 Cr 5200','correcting a typed stock receipt does not expense it');
select public.set_posting_rule(pg_temp.pp_id(10),'vendor_bill','inventory','1130');
select public.set_posting_rule(pg_temp.pp_id(10),'expense_claim','expense','5100');
select public.transition_expense_claim(pg_temp.pp_id(10),claim_id,'approved') from pp_claims where label='mixed';
select is((select pg_temp.lines_of(pg_temp.entry_of(claim_id)) from pp_claims where label='mixed'),
  '5100 Dr 4001, 1130 Dr 3000, 2180 Cr 7001','mixed claim takes the configured expense and inventory accounts and credits all lines once');
select is((public.assistant_finance_snapshot(pg_temp.pp_id(10))->>'monthly_burn_satang')::bigint-(select amount from burn_before),
  4001::bigint,'operational burn counts only non-stock expenses');
select public.transition_expense_claim(pg_temp.pp_id(10),claim_id,'rejected','Return mixed') from pp_claims where label='mixed';
select is((select pg_temp.lines_of(reversal_entry_id) from public.document_postings where doc_id=(select claim_id from pp_claims where label='mixed')),
  '5100 Cr 4001, 1130 Cr 3000, 2180 Dr 7001','returning the mixed claim reverses both debits exactly');
rollback to stock;
insert into pp_claims select 'claim', public.create_expense_claim(pg_temp.pp_id(10), 'Synthetic taxi');
insert into public.expense_lines(org_id, claim_id, spent_on, category, description, amount_satang, position)
  values (pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), pg_temp.today(), 'other', 'Synthetic taxi', 25050, 0);
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), 'submitted')$$, 'the employee submits');
select pg_temp.act_as(1);
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), 'approved')$$, 'the manager approves');
select is(pg_temp.lines_of(pg_temp.entry_of((select claim_id from pp_claims where label = 'claim'))), '6100 Dr 25050, 2180 Cr 25050', 'approval posted the claim to accrued expenses');
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), 'rejected', 'Synthetic duplicate')$$, 'the manager takes the approval back');
select is((select count(*)::int from public.document_postings where doc_id = (select claim_id from pp_claims where label = 'claim') and reversal_entry_id is not null), 1, 'rejection reversed the posting');
select is(pg_temp.lines_of((select reversal_entry_id from public.document_postings where doc_id = (select claim_id from pp_claims where label = 'claim'))), '6100 Cr 25050, 2180 Dr 25050', 'the reversal mirrors the posting');
select pg_temp.act_as(5);
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), 'draft')$$, 'the employee reopens');
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), 'submitted')$$, 'and submits again');
select pg_temp.act_as(1);
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), 'approved')$$, 'the manager approves again');
select is((select count(*)::int from public.document_postings where doc_id = (select claim_id from pp_claims where label = 'claim')), 2, 'a second approval posts again after the reversal');
select lives_ok($$insert into public.costs(id, org_id, category, amount_satang, incurred_on, vendor) values (pg_temp.pp_id(37), pg_temp.pp_id(10), 'marketing', 8000, pg_temp.today(), 'Synthetic ads')$$, 'a new cost is recorded');
select is(pg_temp.lines_of(pg_temp.entry_of(pg_temp.pp_id(37))), '5100 Dr 8000, 2110 Cr 8000', 'the new cost posted itself with the stored expense rule');
select lives_ok($$select public.post_purchase_document(pg_temp.pp_id(10), 'vendor_bill', pg_temp.pp_id(35))$$, 'the older bill is posted by hand');
insert into pp_runs select 'run3', public.run_vendor_payment(pg_temp.pp_id(10), pg_temp.pp_id(92), pg_temp.today(), jsonb_build_array(jsonb_build_object('cost_id', pg_temp.pp_id(32))));
select is(pg_temp.lines_of(pg_temp.entry_of((select run_id from pp_runs where label = 'run3'))), '2110 Dr 53500, 1120 Cr 53500', 'the payment run posted itself');

-- In manual mode a rejected claim is listed for reversal, and the accountant reverses it.
select lives_ok($$select public.set_posting_settings(pg_temp.pp_id(10), 'open_only', 'auto', 'auto', 'manual')$$, 'claims go back to manual');
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'claim'), 'rejected', 'Synthetic second thoughts')$$, 'the approval is taken back again');
select pg_temp.act_as(2);
select is((select action from public.pending_postings(pg_temp.pp_id(10), to_char(pg_temp.today(), 'YYYY-MM')) where doc_type = 'expense_claim'), 'reverse', 'the rejected claim waits for a reversal');
savepoint correcting;
select pg_temp.act_as(5);
select throws_ok($$select public.save_expense_receipt(pg_temp.pp_id(10),(select claim_id from pp_claims where label='claim'),null,null,'Taxi',pg_temp.today(),29050)$$,
  'P0001','Reverse the previous posting before changing this claim','cannot edit the amount waiting for manual reversal');
select throws_ok($$select public.transition_expense_claim(pg_temp.pp_id(10),(select claim_id from pp_claims where label='claim'),'draft')$$,
  'P0001','Reverse the previous posting before changing this claim','cannot hide an active posting by clearing the decision date');
select pg_temp.act_as(2);
select is((select amount_satang from public.pending_postings(pg_temp.pp_id(10),to_char(pg_temp.today(),'YYYY-MM')) where doc_type='expense_claim'),
  25050::bigint,'the reversal still lists the posted amount');
rollback to correcting;
select throws_ok($$select public.reverse_purchase_document(pg_temp.pp_id(10), 'expense_claim', (select claim_id from pp_claims where label = 'claim'), pg_temp.today(), 'no')$$, 'P0001', 'Give a reversal reason of 3 to 200 characters', 'a reversal needs a reason');
select lives_ok($$select public.reverse_purchase_document(pg_temp.pp_id(10), 'expense_claim', (select claim_id from pp_claims where label = 'claim'), pg_temp.today(), 'Claim rejected')$$, 'the accountant reverses it');
select is((select count(*)::int from public.pending_postings(pg_temp.pp_id(10), to_char(pg_temp.today(), 'YYYY-MM')) where doc_type = 'expense_claim'), 0, 'nothing is left for the claim');
select throws_ok($$select public.reverse_purchase_document(pg_temp.pp_id(10), 'expense_claim', (select claim_id from pp_claims where label = 'claim'), pg_temp.today(), 'Again')$$, 'P0001', 'This document has no posting to reverse.', 'a reversal happens once');
select pg_temp.act_as(5);
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10),(select claim_id from pp_claims where label='claim'),'draft')$$,
  'a reversed claim can be corrected and sent again');

-- Sales documents and depreciation are listed too; they post through their own commands.
select pg_temp.act_as(1);
select public.update_tax_business_profile(pg_temp.pp_id(10), 'Synthetic seller', 'Seller address', '1234567890123', true, 700, false, 'Head office');
insert into public.clients(id, org_id, name) values (pg_temp.pp_id(40), pg_temp.pp_id(10), 'Synthetic buyer');
insert into public.invoices(id, org_id, client_id, number) values (pg_temp.pp_id(41), pg_temp.pp_id(10), pg_temp.pp_id(40), 'POST-SALE');
insert into public.invoice_items(org_id, invoice_id, description, unit_price_satang, tax_rate_bps) values (pg_temp.pp_id(10), pg_temp.pp_id(41), 'Synthetic service', 100000, 700);
select lives_ok($$select public.issue_invoice(pg_temp.pp_id(10), pg_temp.pp_id(41), (select version from public.invoices where id = pg_temp.pp_id(41)), pg_temp.pp_id(42))$$, 'a sales invoice issues today');
select lives_ok(format($$select public.register_fixed_asset(%L, %L)$$, pg_temp.pp_id(10), jsonb_build_object('code', 'POST-FA', 'name', 'Synthetic laptop', 'category', 'Equipment', 'location', 'Office',
  'cost_satang', 120000, 'salvage_satang', 0, 'acquired_on', pg_temp.m_start(), 'useful_life_months', 12, 'method', 'straight_line')), 'an asset bought last month is registered');
select pg_temp.act_as(2);
select is((select doc_type || ':' || amount_satang || ':' || href from public.pending_postings(pg_temp.pp_id(10), to_char(pg_temp.today(), 'YYYY-MM')) where doc_id = pg_temp.pp_id(41)),
  'sales_invoice:107000:/finance/invoices/' || pg_temp.pp_id(41), 'the unposted sales invoice is listed with its link');
select is((select doc_type || ':' || doc_number || ':' || amount_satang || ':' || doc_date from public.pending_postings(pg_temp.pp_id(10), pg_temp.month()) where doc_type = 'depreciation'),
  'depreciation:POST-FA:10000:' || pg_temp.m_end(), 'last month''s depreciation is listed on the month end');

-- An automatic posting that cannot post refuses the command instead of skipping it.
select pg_temp.act_as(5);
insert into pp_claims select 'late', public.create_expense_claim(pg_temp.pp_id(10), 'Synthetic parking');
insert into public.expense_lines(org_id, claim_id, spent_on, category, description, amount_satang, position)
  values (pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'late'), pg_temp.today(), 'other', 'Synthetic parking', 4000, 0);
select lives_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'late'), 'submitted')$$, 'a second claim is submitted');
select pg_temp.act_as(1);
select lives_ok($$select public.set_posting_settings(pg_temp.pp_id(10), 'open_only', 'auto', 'auto', 'auto')$$, 'claims are automatic again');
select lives_ok($$select public.update_finance_lock_date(pg_temp.pp_id(10), pg_temp.today())$$, 'the owner locks through today');
select throws_ok($$select public.transition_expense_claim(pg_temp.pp_id(10), (select claim_id from pp_claims where label = 'late'), 'approved')$$,
  'P0001', 'Finance period is locked', 'an approval whose posting is refused is refused too');
select is((select status::text from public.expense_claims where id = (select claim_id from pp_claims where label = 'late')), 'submitted', 'the claim stays submitted');
reset role;

-- Ledger checks on what was posted.
select is((select sum(debit_satang) - sum(credit_satang) from public.journal_lines where org_id = pg_temp.pp_id(10)), 0::numeric, 'the draft trial balance balances');
select is((select sum(credit_satang) - sum(debit_satang) from public.journal_lines where org_id = pg_temp.pp_id(10) and account_code = '2110'), 23700::numeric,
  'payables left: B1 107000 + B2 53500 + B3 21400 - C1 10700 + K1 5000 + ads 8000 - run1 107000 - run3 53500');
select is((select sum(credit_satang) - sum(debit_satang) from public.journal_lines where org_id = pg_temp.pp_id(10) and account_code = '2140'), 3000::numeric, 'withholding payable is the 3% deducted');
select is((select sum(credit_satang) - sum(debit_satang) from public.journal_lines where org_id = pg_temp.pp_id(10) and account_code = '2180'), 0::numeric, 'accrued expenses net to zero after two reversals');
select is((select count(*)::int from public.audit_log where org_id = pg_temp.pp_id(10) and action = 'journal_draft_posted' and close_chain_sha256 is not null), (select count(*)::int from public.journal_entries where org_id = pg_temp.pp_id(10)),
  'every posting and reversal joined the close chain');
select * from finish();
rollback;
