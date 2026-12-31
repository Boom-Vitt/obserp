begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.fx(n integer) returns uuid language sql immutable as $$select ('b2990000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.fx_today() returns date language sql stable as $$select (now() at time zone 'Asia/Bangkok')::date$$;
create function pg_temp.fx_bill(n integer) returns uuid language sql stable as $$select id from public.fx_documents where cost_id=pg_temp.fx(n)$$;
create function pg_temp.fx_event(n integer) returns uuid language sql stable as $$select id from public.fx_settlements where request_key=pg_temp.fx(n)$$;

select is(private.fx_convert(1,1499999),1::bigint,'below half satang rounds down');
select is(private.fx_convert(1,1500000),2::bigint,'half satang rounds up');
select is(private.fx_convert(9007199254740991,1000000),9007199254740991::bigint,'safe integer boundary remains exact');
select throws_ok($$select private.fx_convert(9007199254740991,1000001)$$,'P0001','Converted amount exceeds safe satang bounds','conversion overflow is refused');

insert into auth.users(id) values(pg_temp.fx(1)),(pg_temp.fx(2)),(pg_temp.fx(3)),(pg_temp.fx(4));
insert into public.organizations(id,name,slug) values(pg_temp.fx(10),'Synthetic FX accounting','synthetic-fx-accounting'),(pg_temp.fx(11),'Synthetic foreign workspace','synthetic-fx-other');
insert into public.memberships(org_id,user_id,role) values(pg_temp.fx(10),pg_temp.fx(1),'owner'),(pg_temp.fx(10),pg_temp.fx(2),'accountant'),(pg_temp.fx(10),pg_temp.fx(3),'member'),(pg_temp.fx(11),pg_temp.fx(4),'owner');
insert into public.clients(id,org_id,name) values(pg_temp.fx(20),pg_temp.fx(10),'Synthetic customer');
insert into public.vendors(id,org_id,name) values(pg_temp.fx(21),pg_temp.fx(10),'Synthetic supplier');
insert into public.purchase_orders(id,org_id,number,vendor_id,status) values(pg_temp.fx(22),pg_temp.fx(10),'FX-PO',pg_temp.fx(21),'confirmed');
insert into public.vendor_bill_matches(id,org_id,vendor_id,purchase_order_id,vendor_reference,kind,bill_date,due_date,tolerance_bps)
select pg_temp.fx(n),pg_temp.fx(10),pg_temp.fx(21),pg_temp.fx(22),'FX-BILL-'||n,'bill','2020-01-01','2020-02-01',100 from generate_series(30,33) n;
insert into public.costs(id,org_id,category,amount_satang,incurred_on,vendor,vendor_id,purchase_order_id,vendor_bill_match_id,bill_number,bill_date,due_date,purchase_cost_kind)
select pg_temp.fx(n),pg_temp.fx(10),'other',case when n=43 then 1 else 10000 end,'2020-01-01','Synthetic supplier',pg_temp.fx(21),pg_temp.fx(22),pg_temp.fx(n-10),'FX-COST-'||n,'2020-01-01','2020-02-01','bill' from generate_series(40,43) n;

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(1),'aal','aal2')::text,true);
set local role authenticated;
select public.install_thai_sme_chart(pg_temp.fx(10));
select public.save_exchange_rate(pg_temp.fx(10),'USD','2020-01-01',3333333333,'Synthetic original rate','');
select public.save_exchange_rate(pg_temp.fx(10),'USD','2020-01-10',3500000000,'Synthetic settlement rate','');
select public.save_exchange_rate(pg_temp.fx(10),'EUR','2020-01-01',1000000,'Synthetic original rate','');
select public.save_exchange_rate(pg_temp.fx(10),'EUR','2020-01-10',1100000,'Synthetic settlement rate','');
select public.save_exchange_rate(pg_temp.fx(10),'EUR','2020-01-31',1200000,'Synthetic closing rate','');
select public.save_exchange_rate(pg_temp.fx(10),'GBP','2020-01-01',1000000,'Synthetic original rate','');
select public.save_exchange_rate(pg_temp.fx(10),'GBP','2020-01-31',900000,'Synthetic closing rate','');
select public.save_exchange_rate(pg_temp.fx(10),'SGD','2020-01-01',10000,'Synthetic small rate','');
select lives_ok($$select public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(40),'USD',3,'2020-01-01')$$,'bind retained bill currency evidence');
select is(public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(40),'USD',3,'2020-01-01'),pg_temp.fx_bill(40),'identical bind retry returns the same document');
select throws_ok($$select public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(40),'USD',4,'2020-01-01')$$,'P0001','Document currency is already frozen','bound currency cannot be replaced');
select throws_ok($$select public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(41),'EUR',9999,'2020-01-01')$$,'P0001','Document currency conversion must equal the retained THB amount','mismatched base evidence is refused');
select public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(41),'EUR',10000,'2020-01-01');
select public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(42),'GBP',10000,'2020-01-01');
select public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(43),'SGD',100,'2020-01-01');
select throws_ok($$select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(43),'2020-01-10',49,'2020-01-01','Synthetic tiny slice',pg_temp.fx(99))$$,'P0001','Partial settlement must consume and leave at least one satang; settle the full remainder instead','sub-satang partials are refused without trapping final closure');
select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(43),'2020-01-10',100,'2020-01-01','Synthetic final residue',pg_temp.fx(98));

select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(40),'2020-01-10',1,'2020-01-10','Synthetic first transfer',pg_temp.fx(50));
select is((select carrying_satang from public.fx_settlements where id=pg_temp.fx_event(50)),3333::bigint,'first third rounds to 3333 satang');
select is((select cash_satang from public.fx_settlements where id=pg_temp.fx_event(50)),3500::bigint,'actual cash is separate from carrying amount');
select is((select fx_settled_satang from public.costs where id=pg_temp.fx(40)),3333::bigint,'partial bill outstanding is reduced before final paid status');
select ok((select paid_at is null from public.costs where id=pg_temp.fx(40)),'partial bill stays open');
select is(public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(40),'2020-01-10',1,'2020-01-10','Synthetic first transfer',pg_temp.fx(50)),pg_temp.fx_event(50),'settlement retry does not duplicate bank cash');
select throws_ok($$select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(40),'2020-01-10',2,'2020-01-10','Synthetic first transfer',pg_temp.fx(50))$$,'P0001','Idempotency conflict','changed retry is refused');
select throws_ok($$select public.run_vendor_payment(pg_temp.fx(10),pg_temp.fx(95),'2020-01-10',jsonb_build_array(jsonb_build_object('cost_id',pg_temp.fx(40))))$$,'P0001','Use the foreign currency settlement command','legacy bill payment cannot bypass currency accounting');
select throws_ok($$update public.costs set paid_at='2020-01-10' where id=pg_temp.fx(40)$$,'P0001',null,'direct mark paid is refused');
select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(40),'2020-01-11',1,'2020-01-10','Synthetic second transfer',pg_temp.fx(51));
select is((select carrying_satang from public.fx_settlements where id=pg_temp.fx_event(51)),3334::bigint,'residual allocation rounds the next third');
select public.reverse_fx_settlement(pg_temp.fx(10),pg_temp.fx_event(50),'2020-01-12','Synthetic non-LIFO reversal',pg_temp.fx(52));
select is((select carrying_satang from public.fx_settlements where id=pg_temp.fx_event(52)),-3333::bigint,'non-LIFO reversal retains exact original carrying value');
select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(40),'2020-01-13',1,'2020-01-10','Synthetic replacement transfer',pg_temp.fx(53));
select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(40),'2020-01-14',1,'2020-01-10','Synthetic final transfer',pg_temp.fx(54));
select is((select sum(carrying_satang)::bigint from public.fx_settlements where document_id=pg_temp.fx_bill(40)),10000::bigint,'full settlement after arbitrary reversal consumes exactly original base');
select ok((select paid_at is not null from public.costs where id=pg_temp.fx(40)),'fully settled vendor bill is marked paid');
select throws_ok($$select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(40),'2020-01-15',1,'2020-01-10','Synthetic excess transfer',pg_temp.fx(55))$$,'P0001','Settlement exceeds document balance','overpayment is refused');

reset role;
select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select lives_ok($$insert into public.costs(id,org_id,category,amount_satang,incurred_on) values(pg_temp.fx(96),pg_temp.fx(10),'other',100,pg_temp.fx_today())$$,'backend can insert ordinary THB cost');
select lives_ok($$update public.costs set amount_satang=101 where id=pg_temp.fx(96)$$,'backend can update ordinary THB cost without FX table access');
select throws_ok($$update public.costs set fx_settled_satang=1 where id=pg_temp.fx(96)$$,'P0001','Use the foreign currency document command','backend cannot forge FX metadata on an ordinary cost');
select lives_ok($$delete from public.costs where id=pg_temp.fx(96)$$,'backend can delete ordinary THB cost without FX table access');
select throws_ok($$delete from public.costs where id=pg_temp.fx(40)$$,'P0001','Foreign currency source evidence must be retained','backend cannot delete bound FX cost');
select throws_ok($$update public.costs set fx_settled_satang=1 where id=pg_temp.fx(40)$$,'P0001','Use the foreign currency settlement command','backend cannot forge a bound settlement');
select lives_ok($$select id from public.fx_documents limit 1$$,'backend may read document evidence for source guards');
select lives_ok($$select id from public.fx_settlements limit 1$$,'backend may read settlement evidence for source guards');
select throws_ok($$update public.fx_documents set rate_micros=1$$,'42501',null,'backend cannot directly mutate FX evidence');
select lives_ok($$insert into public.invoices(id,org_id,client_id,number,amount_satang) values(pg_temp.fx(96),pg_temp.fx(10),pg_temp.fx(20),'SYNTHETIC-BACKEND-INVOICE',100)$$,'backend can insert ordinary THB invoice');
select lives_ok($$update public.invoices set notes='Synthetic backend note' where id=pg_temp.fx(96)$$,'backend can update ordinary THB invoice');
select lives_ok($$delete from public.invoices where id=pg_temp.fx(96)$$,'backend can delete ordinary THB invoice');
reset role;
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(1),'aal','aal2')::text,true);
set local role authenticated;

select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(41),'2020-01-10',4000,'2020-01-10','Synthetic partial payable',pg_temp.fx(60));
select public.reverse_fx_settlement(pg_temp.fx(10),pg_temp.fx_event(60),'2020-02-05','Synthetic later reversal',pg_temp.fx(61));
select public.save_exchange_rate(pg_temp.fx(10),'EUR','2020-01-10',1300000,'Synthetic corrected source','Synthetic correction');
select is((select rate_micros from public.fx_settlements where id=pg_temp.fx_event(60)),1100000::bigint,'rate register corrections cannot rewrite settlement snapshots');
select is((select cash_satang from public.fx_settlements where id=pg_temp.fx_event(61)),-4400::bigint,'reversal uses original cash regardless of rate changes');

select public.update_tax_business_profile(pg_temp.fx(10),'Synthetic seller','Synthetic address','1234567890123',false,0,false,'Head office');
insert into public.invoices(id,org_id,client_id,number) values(pg_temp.fx(70),pg_temp.fx(10),pg_temp.fx(20),'SYNTHETIC-FX-INVOICE');
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps) values(pg_temp.fx(10),pg_temp.fx(70),'Synthetic foreign service',350000,0);
select public.issue_invoice(pg_temp.fx(10),pg_temp.fx(70),(select version from public.invoices where id=pg_temp.fx(70)),pg_temp.fx(71));
select lives_ok($$select public.submit_internal_payment_claim(pg_temp.fx(10),pg_temp.fx(70),1,'Synthetic ordinary claim',pg_temp.fx(9001))$$,'ordinary THB claims remain usable before binding');
select public.review_payment_claim_with_evidence(pg_temp.fx(10),(select id from public.payment_claims where idempotency_key=pg_temp.fx(9001)),0,'Synthetic rejected report',pg_temp.fx(9002),'rejected',pg_temp.fx_today(),'transfer');
select public.save_exchange_rate(pg_temp.fx(10),'USD',pg_temp.fx_today(),35000000,'Synthetic invoice rate','');
select public.bind_fx_document(pg_temp.fx(10),pg_temp.fx(70),null,'USD',10000,pg_temp.fx_today());
select throws_ok($$select public.submit_internal_payment_claim(pg_temp.fx(10),pg_temp.fx(70),1,'Synthetic bound claim',pg_temp.fx(9003))$$,'P0001','Use the foreign currency settlement command','FX sources refuse ordinary claim creation');
select public.save_exchange_rate(pg_temp.fx(10),'USD',pg_temp.fx_today(),36000000,'Synthetic bank rate','Synthetic intraday correction');
select public.record_fx_settlement(pg_temp.fx(10),(select id from public.fx_documents where invoice_id=pg_temp.fx(70)),pg_temp.fx_today(),10000,pg_temp.fx_today(),'Synthetic incoming bank transfer',pg_temp.fx(72));
select is((select p.amount_satang from public.payments p join public.fx_settlements s on s.payment_id=p.id where s.request_key=pg_temp.fx(72)),360000::bigint,'existing payment stores actual bank THB');
select is((select paid_satang from public.invoice_balances where invoice_id=pg_temp.fx(70)),350000::bigint,'existing invoice balance settles historical THB');
select is((select credit_satang from public.client_balances where client_id=pg_temp.fx(20)),0::bigint,'FX gain never becomes spendable customer credit');
select is((select available_satang from public.customer_receipt_balances where payment_id=(select payment_id from public.fx_settlements where request_key=pg_temp.fx(72))),0::bigint,'FX receipt has no unallocated THB residual');
select throws_ok($$select public.reverse_payment(pg_temp.fx(10),(select payment_id from public.fx_settlements where request_key=pg_temp.fx(72)),'Synthetic wrong path',pg_temp.fx_today(),pg_temp.fx(73))$$,'P0001','Use the foreign currency settlement command','legacy reversal cannot lose FX evidence');
select throws_ok($$select public.issue_credit_note(pg_temp.fx(10),pg_temp.fx(70),'[]','Synthetic credit',pg_temp.fx(74))$$,'P0001',null,'unsupported credit correction is refused');

reset role;
select throws_ok($$insert into public.costs(org_id,category,amount_satang,incurred_on,vendor_id,purchase_order_id,purchase_cost_kind) values(pg_temp.fx(10),'other',-100,'2020-01-15',pg_temp.fx(21),pg_temp.fx(22),'credit')$$,'P0001','Foreign currency vendor credits are not supported','legacy return credit cannot bypass FX exposure');
select throws_ok($$insert into public.vendor_bill_matches(org_id,vendor_id,purchase_order_id,vendor_reference,kind,bill_date,due_date,tolerance_bps,original_bill_id) values(pg_temp.fx(10),pg_temp.fx(21),pg_temp.fx(22),'SYNTHETIC-CREDIT','credit','2020-01-15','2020-01-15',100,pg_temp.fx(30))$$,'P0001','Foreign currency vendor credits are not supported','linked vendor credit cannot bypass FX exposure');
set local role authenticated;
select public.update_finance_lock_date(pg_temp.fx(10),'2020-01-31');
select public.post_fx_document(pg_temp.fx(10),id) from public.fx_documents where cost_id is not null;
select public.post_fx_settlement(pg_temp.fx(10),id) from public.fx_settlements where settled_on<='2020-01-31' and reversal_of is null;
select public.post_fx_settlement(pg_temp.fx(10),id) from public.fx_settlements where settled_on<='2020-01-31' and reversal_of is not null;
select public.revalue_fx_document(pg_temp.fx(10),pg_temp.fx_bill(41),'2020-01-31');
select throws_ok($$select public.reverse_fx_revaluation(pg_temp.fx(10),(select id from public.fx_revaluations where document_id=pg_temp.fx_bill(41)))$$,'P0001','Post a journal only into a closed period.','next-day reversal waits until that day is locked');
select public.update_finance_lock_date(pg_temp.fx(10),pg_temp.fx_today());
select public.reverse_fx_revaluation(pg_temp.fx(10),id) from public.fx_revaluations;
select public.post_fx_document(pg_temp.fx(10),id) from public.fx_documents;
select public.post_fx_settlement(pg_temp.fx(10),id) from public.fx_settlements where reversal_of is null;
select public.post_fx_settlement(pg_temp.fx(10),id) from public.fx_settlements where reversal_of is not null;
select is((select sum(l.credit_satang)::bigint from public.fx_postings p join public.journal_lines l on l.entry_id=p.entry_id where p.settlement_id=pg_temp.fx_event(72) and l.account_code='4300'),10000::bigint,'receivable settlement posts realized gain');
select is((select sum(l.debit_satang)::bigint from public.fx_postings p join public.journal_lines l on l.entry_id=p.entry_id where p.settlement_id=pg_temp.fx_event(50) and l.account_code='6300'),167::bigint,'payable higher cash posts realized loss');
select results_eq($$select l.account_code,l.debit_satang,l.credit_satang from public.fx_postings p join public.journal_lines l on l.entry_id=p.entry_id where p.settlement_id=pg_temp.fx_event(52) order by l.line_no$$,
  $$select l.account_code,l.credit_satang,l.debit_satang from public.fx_postings p join public.journal_lines l on l.entry_id=p.entry_id where p.settlement_id=pg_temp.fx_event(50) order by l.line_no$$,'settlement reversal journal is the exact original opposite');
select lives_ok($$select public.revalue_fx_document(pg_temp.fx(10),pg_temp.fx_bill(41),'2020-01-31')$$,'month-end revaluation posts');
select is((select outstanding_minor from public.fx_revaluations where document_id=pg_temp.fx_bill(41)),6000::bigint,'historical exposure excludes a later reversal');
select is((select closing_satang-carrying_satang from public.fx_revaluations where document_id=pg_temp.fx_bill(41)),1200::bigint,'closing rate revalues only historical outstanding');
select is(public.revalue_fx_document(pg_temp.fx(10),pg_temp.fx_bill(41),'2020-01-31'),(select id from public.fx_revaluations where document_id=pg_temp.fx_bill(41)),'revaluation retry does not duplicate journals');
select public.revalue_fx_document(pg_temp.fx(10),pg_temp.fx_bill(42),'2020-01-31');
select is((select l.credit_satang from public.fx_postings p join public.journal_lines l on l.entry_id=p.entry_id where p.document_id=pg_temp.fx_bill(42) and p.kind='revaluation' and l.account_code='4300'),1000::bigint,'payable decrease posts unrealized gain');
select throws_ok($$select public.revalue_fx_document(pg_temp.fx(10),pg_temp.fx_bill(42),'2020-02-29')$$,'P0001','Reverse the previous revaluation first','next revaluation waits for previous exact reversal');
reset role;
insert into public.draft_close_acceptance_requests(id,org_id,requested_by,through_date,debit_satang,credit_satang,line_count,figures_sha256,status,confirmed_by,confirmed_at)
values(pg_temp.fx(901),pg_temp.fx(10),pg_temp.fx(1),'2020-02-29',0,0,0,repeat('a',64),'confirmed',pg_temp.fx(2),now());
set local role authenticated;
select throws_ok($$select public.revalue_fx_document(pg_temp.fx(10),pg_temp.fx_bill(42),'2020-02-29')$$,'P0001','An accepted draft close cannot be changed','accepted close refuses a new revaluation');
select throws_ok($$select public.reverse_fx_revaluation(pg_temp.fx(10),(select id from public.fx_revaluations where document_id=pg_temp.fx_bill(42)))$$,'P0001','An accepted draft close cannot be changed','accepted close refuses a new next-day reversal');
reset role;
delete from public.draft_close_acceptance_requests where id=pg_temp.fx(901);
set local role authenticated;
select public.reverse_fx_revaluation(pg_temp.fx(10),id) from public.fx_revaluations;
select is((select e.entry_date from public.fx_postings p join public.journal_entries e on e.id=p.entry_id where p.document_id=pg_temp.fx_bill(41) and p.kind='revaluation_reversal'),'2020-02-01'::date,'revaluation reversal uses exactly the next day');
select results_eq($$select l.account_code,l.debit_satang,l.credit_satang from public.fx_postings p join public.journal_lines l on l.entry_id=p.entry_id where p.document_id=pg_temp.fx_bill(41) and p.kind='revaluation_reversal' order by l.line_no$$,
  $$select l.account_code,l.credit_satang,l.debit_satang from public.fx_postings p join public.journal_lines l on l.entry_id=p.entry_id where p.document_id=pg_temp.fx_bill(41) and p.kind='revaluation' order by l.line_no$$,'revaluation reversal exactly offsets posted lines');
select public.reverse_fx_revaluation(pg_temp.fx(10),id) from public.fx_revaluations;
select is((select count(*) from public.fx_postings where kind='revaluation_reversal'),2::bigint,'repeated reversal creates no duplicate entry');
select is((select sum(debit_satang)-sum(credit_satang) from public.journal_lines where org_id=pg_temp.fx(10)),0::numeric,'all FX source, settlement and revaluation journals balance');
-- Year-end closing includes FX income/expense and its reversal restores their exact balances.
create temp table fx_before_closing as
  select l.account_code,sum(l.debit_satang-l.credit_satang) as net
  from public.journal_lines l join public.journal_entries e on e.org_id=l.org_id and e.id=l.entry_id
  where l.org_id=pg_temp.fx(10) and e.entry_date<='2020-12-31' and l.account_code in ('4300','6300') group by l.account_code;
select lives_ok($$select public.post_year_end_closing(pg_temp.fx(10),'2020-12-31')$$,'year-end closing includes posted FX journals');
select is((select count(*) from (select l.account_code from public.journal_lines l join public.journal_entries e on e.org_id=l.org_id and e.id=l.entry_id
  where l.org_id=pg_temp.fx(10) and e.entry_date<='2020-12-31' and l.account_code in ('4300','6300') group by l.account_code having sum(l.debit_satang-l.credit_satang)<>0) remaining),0::bigint,'year-end closing clears each FX income and expense account');
select lives_ok($$select public.reverse_year_end_closing(pg_temp.fx(10),'2020-12-31')$$,'year-end closing can reverse after FX revaluation');
select results_eq($$select l.account_code,sum(l.debit_satang-l.credit_satang) from public.journal_lines l join public.journal_entries e on e.org_id=l.org_id and e.id=l.entry_id
  where l.org_id=pg_temp.fx(10) and e.entry_date<='2020-12-31' and l.account_code in ('4300','6300') group by l.account_code order by l.account_code$$,
  $$select account_code,net from fx_before_closing order by account_code$$,'year-end reversal restores each FX account exactly');
select throws_ok($$select public.record_fx_settlement(pg_temp.fx(10),pg_temp.fx_bill(41),'2020-01-20',100,'2020-01-10','Synthetic locked date',pg_temp.fx(80))$$,'P0001','Finance period is locked','closed period refuses operational changes');
select throws_ok($$delete from public.fx_documents$$,'42501',null,'direct FX deletion is denied');
select throws_ok($$update public.fx_settlements set rate_micros=1$$,'42501',null,'direct evidence mutation is denied');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(2),'aal','aal2')::text,true);
select lives_ok($$select public.reverse_fx_revaluation(pg_temp.fx(10),(select id from public.fx_revaluations limit 1))$$,'accountant has command access');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(3),'aal','aal2')::text,true);
select is((select count(*) from public.fx_documents),0::bigint,'ordinary member cannot read currency accounting');
reset role;
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(1),'aal','aal2')::text,true);
set local role authenticated;
select public.save_custom_role(pg_temp.fx(10),null,'Synthetic FX source writer','ผู้เขียนเอกสารทดสอบ',array['finance:access']);
select public.set_member_roles(pg_temp.fx(10),pg_temp.fx(3),array[(select key from public.roles where org_id=pg_temp.fx(10) and name_en='Synthetic FX source writer')]);
reset role;
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(3),'aal','aal2')::text,true);
set local role authenticated;
select is((select count(*) from public.fx_documents),0::bigint,'finance-module member still cannot read protected FX evidence');
select lives_ok($$update public.invoices set status='cancelled' where id=pg_temp.fx(70)$$,'finance-module member cannot reach a finance-only invoice update');
select throws_matching($$update public.costs set paid_at='2020-01-10' where id=pg_temp.fx(41)$$,'^(Only owners and admins may pay vendor bills|Module action permission required)$','nonstaff cannot mutate a linked vendor bill even when FX rows are hidden');
select throws_ok($$insert into public.payment_claims(org_id,client_id,invoice_id,amount_satang,reference,idempotency_key,source,submitted_by) values(pg_temp.fx(10),pg_temp.fx(20),pg_temp.fx(70),1,'Synthetic hidden FX claim',pg_temp.fx(97),'staff',pg_temp.fx(3))$$,'42501',null,'finance-module member cannot insert a raw payment claim');
reset role;
select isnt((select status::text from public.invoices where id=pg_temp.fx(70)),'cancelled','denied invoice update leaves source unchanged');
set local role authenticated;

select throws_ok($$select public.post_fx_document(pg_temp.fx(10),pg_temp.fx(90))$$,'P0001','Finance workspace membership required','member cannot execute finance command');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(1),'aal','unknown')::text,true);
select is((select count(*) from public.fx_documents),0::bigint,'unusable assurance cannot read FX documents');
select throws_ok($$select public.post_fx_document(pg_temp.fx(10),pg_temp.fx(90))$$,'P0001','Finance workspace membership required','unusable assurance cannot post FX');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.fx(4),'aal','aal2')::text,true);
select is((select count(*) from public.fx_settlements),0::bigint,'foreign workspace cannot read settlements');
select throws_ok($$select public.bind_fx_document(pg_temp.fx(10),null,pg_temp.fx(40),'USD',3,'2020-01-01')$$,'P0001','Finance workspace membership required','foreign owner cannot bind another workspace');
reset role;
select ok(not has_function_privilege('anon','public.post_fx_document(uuid,uuid)','execute'),'anonymous execution denied');
select ok(not has_function_privilege('service_role','public.record_fx_settlement(uuid,uuid,date,bigint,date,text,uuid)','execute'),'service role execution denied');
select is((select count(*) from pg_catalog.pg_attribute a join pg_catalog.pg_class c on c.oid=a.attrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  left join public.privacy_classification p on p.table_name=c.relname and p.column_name=a.attname
  where n.nspname='public' and c.relname in ('fx_documents','fx_settlements','fx_revaluations','fx_postings') and a.attnum>0 and not a.attisdropped and p.table_name is null),0::bigint,'all FX table columns are classified');
set constraints all immediate;
select * from finish();
rollback;
