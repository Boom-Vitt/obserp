begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.d(n integer) returns uuid language sql immutable as $$
  select ('d3010000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.payment(n integer) returns uuid language sql stable as $$
  select id from public.payments where org_id = pg_temp.d(10) and command_key = pg_temp.d(n + 1000);
$$;
create function pg_temp.allocation(n integer) returns uuid language sql stable as $$
  select id from public.payment_allocations where payment_id = pg_temp.payment(50) and invoice_id = pg_temp.d(n) and amount_satang > 0;
$$;
insert into auth.users(id) values (pg_temp.d(1)), (pg_temp.d(2)), (pg_temp.d(3));
insert into public.organizations(id, name, slug) values (pg_temp.d(10), 'Synthetic deposit tests', 'synthetic-deposit-applications');
insert into public.memberships(org_id, user_id, role) values (pg_temp.d(10), pg_temp.d(1), 'owner'), (pg_temp.d(10), pg_temp.d(2), 'member');
insert into public.clients(id, org_id, name) values (pg_temp.d(20), pg_temp.d(10), 'Synthetic buyer'), (pg_temp.d(21), pg_temp.d(10), 'Other synthetic buyer');
select set_config('request.jwt.claims', jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.d(1))::text, true);
set local role authenticated;
select public.update_business_profile(pg_temp.d(10), 'Synthetic seller', 'Synthetic address', null, 'not_registered');
select public.install_thai_sme_chart(pg_temp.d(10));
insert into public.invoices(id, org_id, client_id, number, issue_date)
select pg_temp.d(n), pg_temp.d(10), case when n = 33 then pg_temp.d(21) else pg_temp.d(20) end, 'SYNTHETIC-' || n, (now() at time zone 'Asia/Bangkok')::date - 2 from generate_series(30,34) n;
insert into public.invoice_items(org_id, invoice_id, description, unit_price_satang)
select pg_temp.d(10), pg_temp.d(n), 'Synthetic service', 10000 from generate_series(30,34) n;
select public.issue_invoice(org_id, id, version, pg_temp.d(100+n)) from public.invoices cross join lateral (select substring(id::text from 25)::integer n) k where org_id = pg_temp.d(10);

select public.submit_customer_payment_claim(pg_temp.d(10), pg_temp.d(20), 25000, '[]', 'Synthetic advance', pg_temp.d(50));
select public.review_payment_claim_with_evidence(pg_temp.d(10), (select id from public.payment_claims where idempotency_key = pg_temp.d(50)), 25000, 'Synthetic bank evidence', pg_temp.d(1050), 'verified', (now() at time zone 'Asia/Bangkok')::date - 2, 'transfer');
select is((select credit_satang from public.client_balances where client_id = pg_temp.d(20)), 25000::bigint, 'unallocated advance becomes customer credit');
select lives_ok($$select public.apply_customer_credit(pg_temp.d(10), pg_temp.d(20), jsonb_build_array(jsonb_build_object('invoice_id',pg_temp.d(30),'amount_satang',6000),jsonb_build_object('invoice_id',pg_temp.d(31),'amount_satang',10000)), pg_temp.d(60))$$, 'one deposit partially pays one invoice and settles another');
select lives_ok($$select public.apply_customer_credit(pg_temp.d(10), pg_temp.d(20), jsonb_build_array(jsonb_build_object('invoice_id',pg_temp.d(30),'amount_satang',6000),jsonb_build_object('invoice_id',pg_temp.d(31),'amount_satang',10000)), pg_temp.d(60))$$, 'application retry does not duplicate allocations');
select is((select paid_satang from public.invoice_balances where invoice_id = pg_temp.d(30)), 6000::bigint, 'invoice records applied deposit');
select is((select outstanding_satang from public.invoice_balances where invoice_id = pg_temp.d(30)), 4000::bigint, 'invoice retains partial outstanding balance');
select is((select outstanding_satang from public.invoice_balances where invoice_id = pg_temp.d(31)), 0::bigint, 'second invoice is fully paid');
select is((select credit_satang from public.client_balances where client_id = pg_temp.d(20)), 9000::bigint, 'credit remainder sums exactly');
select is((select amount_satang from public.invoice_receipts where invoice_id = pg_temp.d(30)), 6000::bigint, 'history shows the invoice allocation rather than total receipt');
select is((select receipt_amount_satang from public.invoice_receipts where invoice_id = pg_temp.d(30)), 25000::bigint, 'history preserves original receipt total');
select throws_ok($$select public.apply_customer_credit(pg_temp.d(10),pg_temp.d(20),jsonb_build_array(jsonb_build_object('invoice_id',pg_temp.d(30),'amount_satang',4001)),pg_temp.d(61))$$, 'P0001', 'Allocation exceeds unreserved invoice balance', 'invoice cannot be overpaid');
select throws_ok($$select public.apply_customer_credit(pg_temp.d(10),pg_temp.d(20),jsonb_build_array(jsonb_build_object('invoice_id',pg_temp.d(32),'amount_satang',9001)),pg_temp.d(62))$$, 'P0001', 'Insufficient customer credit', 'applications cannot exceed available deposit');
select throws_ok($$select public.apply_customer_credit(pg_temp.d(10),pg_temp.d(20),jsonb_build_array(jsonb_build_object('invoice_id',pg_temp.d(33),'amount_satang',1)),pg_temp.d(63))$$, 'P0001', 'Issued invoice for receipt customer required', 'cross-customer application is refused');

select public.submit_customer_payment_claim(pg_temp.d(10),pg_temp.d(20),2000,'[]','Synthetic cash deposit',pg_temp.d(51));
select public.review_payment_claim_with_evidence(pg_temp.d(10),(select id from public.payment_claims where idempotency_key=pg_temp.d(51)),2000,'Synthetic cash evidence',pg_temp.d(1051),'verified',(now() at time zone 'Asia/Bangkok')::date-2,'cash');
select public.submit_customer_payment_claim(pg_temp.d(10),pg_temp.d(20),1000,'[]','Synthetic refunded deposit',pg_temp.d(52));
select public.review_payment_claim_with_evidence(pg_temp.d(10),(select id from public.payment_claims where idempotency_key=pg_temp.d(52)),1000,'Synthetic bank evidence',pg_temp.d(1052),'verified',(now() at time zone 'Asia/Bangkok')::date-2,'transfer');
select public.refund_customer_credit(pg_temp.d(10),pg_temp.payment(52),100,'Synthetic refund',(now() at time zone 'Asia/Bangkok')::date,'transfer',pg_temp.d(70));
select public.submit_customer_payment_claim(pg_temp.d(10),pg_temp.d(20),1000,'[]','Synthetic restored deposit',pg_temp.d(53));
select public.review_payment_claim_with_evidence(pg_temp.d(10),(select id from public.payment_claims where idempotency_key=pg_temp.d(53)),1000,'Synthetic bank evidence',pg_temp.d(1053),'verified',(now() at time zone 'Asia/Bangkok')::date-2,'transfer');
select public.refund_customer_credit(pg_temp.d(10),pg_temp.payment(53),100,'Synthetic historical refund',(now() at time zone 'Asia/Bangkok')::date,'transfer',pg_temp.d(71));
select public.reverse_payment(pg_temp.d(10),(select id from public.payments where command_key=pg_temp.d(71)),'Synthetic historical refund reversal',(now() at time zone 'Asia/Bangkok')::date,pg_temp.d(72));
select public.update_finance_lock_date(pg_temp.d(10),(now() at time zone 'Asia/Bangkok')::date-1);
select lives_ok($$select public.post_customer_deposit_receipt(pg_temp.d(10),pg_temp.payment(50))$$, 'bank advance posts to deposit liability');
select lives_ok($$select public.post_customer_deposit_receipt(pg_temp.d(10),pg_temp.payment(51))$$, 'cash advance posts to deposit liability');
select lives_ok($$select public.post_customer_deposit_receipt(pg_temp.d(10),pg_temp.payment(52))$$,'already-refunded advance posts with its historical offset');
select lives_ok($$select public.post_customer_deposit_receipt(pg_temp.d(10),pg_temp.payment(53))$$,'historical refund and its reversal replay in causal order');
select is((select count(*) from public.journal_entries where source_payment_id in(select id from public.payments where org_id=pg_temp.d(10) and (id=pg_temp.payment(53) or refund_of=pg_temp.payment(53)))),3::bigint,'receipt and both historical cash corrections each have a journal');
select public.update_finance_lock_date(pg_temp.d(10),(now() at time zone 'Asia/Bangkok')::date);
select public.post_issued_sales_invoice(pg_temp.d(10),id) from public.invoices where org_id=pg_temp.d(10);
reset role;
update public.payment_allocations set created_at=now()+interval '1 day' where id=pg_temp.allocation(30);
set local role authenticated;
select throws_ok($$select public.post_deposit_application(pg_temp.d(10),pg_temp.allocation(30))$$,'P0001','Post a journal only into a closed period.','application cannot post before its actual allocation date');
reset role;
update public.payment_allocations set created_at=now() where id=pg_temp.allocation(30);
set local role authenticated;
select lives_ok($$select public.post_deposit_application(pg_temp.d(10),pg_temp.allocation(30))$$,'partial deposit application posts');
select lives_ok($$select public.post_deposit_application(pg_temp.d(10),pg_temp.allocation(31))$$,'remaining deposit applies to a second invoice');
select is((select entry_date from public.journal_entries where source_allocation_id=pg_temp.allocation(30)),(now() at time zone 'Asia/Bangkok')::date,'application GL date includes actual allocation date');
select throws_ok($$select public.post_deposit_application(pg_temp.d(10),pg_temp.allocation(30))$$,'P0001','This deposit application is already posted.','application cannot post twice');
select throws_ok($$select public.post_customer_deposit_receipt(pg_temp.d(10),pg_temp.payment(50))$$,'P0001','This receipt is already posted.','deposit cannot post twice');
select is((select credit_satang from public.journal_lines l join public.journal_entries j on j.id=l.entry_id where j.source_payment_id=pg_temp.payment(50) and l.account_code='2120'),25000::bigint,'deposit credits liability for received funds');
select is((select debit_satang from public.journal_lines l join public.journal_entries j on j.id=l.entry_id where j.source_payment_id=pg_temp.payment(51) and l.account_code='1110'),2000::bigint,'cash deposit debits cash');
select is((select sum(l.debit_satang-l.credit_satang)::bigint from public.journal_lines l where l.org_id=pg_temp.d(10)),0::bigint,'all journal postings balance');
select is((select sum(l.credit_satang-l.debit_satang)::bigint from public.journal_lines l where l.org_id=pg_temp.d(10) and l.account_code='2120'),12900::bigint,'remaining deposit liability equals posted unapplied funds');
select is((select count(*) from (select entry_id from public.journal_lines where org_id=pg_temp.d(10) group by entry_id having sum(debit_satang)<>sum(credit_satang)) unbalanced),0::bigint,'each individual journal is balanced');
select is((public.verify_close_activity_chain(pg_temp.d(10))->>'ok')::boolean,true,'deposit posting audit chain verifies');
reset role;
select is(private.close_chain_meta(jsonb_build_object('allocationId','allocation','source','deposit_application','paymentId','receipt','depositSatang',3000)), 'paymentId=receipt;source=deposit_application;depositSatang=3000;allocationId=allocation','SQL metadata agrees with TypeScript canonical metadata');

reset role;
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.d(2))::text,true);
set local role authenticated;
select throws_ok($$select public.post_customer_deposit_receipt(pg_temp.d(10),pg_temp.payment(50))$$,'P0001','Only owners, admins, and accountants can post a draft journal','member cannot post a deposit');
select throws_ok($$select public.post_deposit_application(pg_temp.d(10),pg_temp.allocation(30))$$,'P0001','Only owners, admins, and accountants can post a draft journal','member cannot post an application');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.d(3))::text,true);
select throws_ok($$select public.post_customer_deposit_receipt(pg_temp.d(10),pg_temp.d(50))$$,'P0001','Only owners, admins, and accountants can post a draft journal','foreign actor cannot post another workspace deposit');
select throws_ok($$select public.post_deposit_application(pg_temp.d(10),pg_temp.d(50))$$,'P0001','Only owners, admins, and accountants can post a draft journal','foreign actor cannot post another workspace application');
select * from finish();
rollback;
