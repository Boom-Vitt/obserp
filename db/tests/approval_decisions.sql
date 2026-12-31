begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.a(n integer) returns uuid language sql immutable as $$select ('34400000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.as_user(n integer) returns text language sql as $$select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.a(n),'role','authenticated','aal','aal1')::text,true)$$;

select is((select count(*)::int from public.privacy_classification where (table_name,column_name) in (
  ('purchase_orders','approval_note'),('purchase_orders','rejected_by'),('purchase_orders','rejected_at'),('purchase_orders','rejection_note'),('purchase_orders','rejection_snapshot'),
  ('vendor_bill_matches','approval_note'),('vendor_bill_matches','rejected_by'),('vendor_bill_matches','rejected_at'),('vendor_bill_matches','rejection_note'),
  ('org_settings','discount_approval_threshold_bps'),('quotes','discount_decision'),('quotes','discount_decided_by'),('quotes','discount_decided_at'),
  ('quotes','discount_decision_note'),('quotes','discount_decided_satang'),('quotes','discount_decided_subtotal_satang'))),16,'every decision column is classified');
select ok(not has_function_privilege('anon','public.decide_purchase_order(uuid,uuid,text,text)','execute'),'anonymous cannot decide purchase orders');
select ok(not has_function_privilege('anon','public.decide_vendor_bill(uuid,uuid,text,text)','execute'),'anonymous cannot decide vendor bills');
select ok(not has_function_privilege('anon','public.decide_quote_discount(uuid,uuid,text,text)','execute'),'anonymous cannot decide discounts');
select ok(not has_function_privilege('anon','public.approve_expense_claim(uuid,uuid,text)','execute'),'anonymous cannot approve expense claims');
select ok(not has_function_privilege('anon','public.set_discount_approval_threshold(uuid,integer)','execute'),'anonymous cannot set the discount policy');
select ok(not has_column_privilege('authenticated','public.org_settings','discount_approval_threshold_bps','UPDATE'),'the discount policy is command-only');

insert into auth.users(id) select pg_temp.a(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values(pg_temp.a(10),'Synthetic approvals workspace','synthetic-approvals-344');
insert into public.memberships(org_id,user_id,role) values(pg_temp.a(10),pg_temp.a(1),'owner'),(pg_temp.a(10),pg_temp.a(2),'admin'),(pg_temp.a(10),pg_temp.a(3),'accountant'),(pg_temp.a(10),pg_temp.a(4),'member');
insert into public.org_settings(org_id,bill_variance_tolerance_bps) values(pg_temp.a(10),100) on conflict(org_id) do update set bill_variance_tolerance_bps=100;
insert into public.vendors(id,org_id,name) values(pg_temp.a(20),pg_temp.a(10),'Synthetic supplier');
insert into public.purchase_orders(id,org_id,number,vendor_id,status) values
  (pg_temp.a(101),pg_temp.a(10),'APPROVAL-101',pg_temp.a(20),'draft'),
  (pg_temp.a(102),pg_temp.a(10),'APPROVAL-102',pg_temp.a(20),'confirmed'),
  (pg_temp.a(103),pg_temp.a(10),'APPROVAL-103',pg_temp.a(20),'confirmed');
insert into public.purchase_order_items(id,org_id,purchase_order_id,description,quantity,unit_cost_satang)
  select pg_temp.a(n+100),pg_temp.a(10),pg_temp.a(n),'Synthetic service',10,100 from generate_series(101,103) n;
insert into public.clients(id,org_id,name) values(pg_temp.a(30),pg_temp.a(10),'Synthetic buyer');
insert into public.quotes(id,org_id,client_id,number,discount_satang) values
  (pg_temp.a(40),pg_temp.a(10),pg_temp.a(30),'APPROVAL-Q-40',20000),
  (pg_temp.a(41),pg_temp.a(10),pg_temp.a(30),'APPROVAL-Q-41',5000);
insert into public.quote_items(id,org_id,quote_id,description,quantity,unit_price_satang) values
  (pg_temp.a(50),pg_temp.a(10),pg_temp.a(40),'Synthetic quoted work',1,100000),
  (pg_temp.a(51),pg_temp.a(10),pg_temp.a(41),'Synthetic quoted work',1,100000);
create function pg_temp.make_bill(n integer,price integer) returns uuid language sql as $$
select public.bill_purchase_order(pg_temp.a(10),pg_temp.a(n),jsonb_build_object('vendor_reference','APPROVAL-BILL-'||n,'bill_date','2026-11-01','input_vat_rate',0,'input_vat_satang',0,'vendor_total_satang',price*10,'variance_reason','Synthetic variance for review','lines',jsonb_build_array(jsonb_build_object('id',pg_temp.a(n+100),'quantity',10,'expected_quantity',10,'unit_cost_satang',price))))$$;

select pg_temp.as_user(1);
set local role authenticated;

-- Purchase orders
select throws_ok($$select public.decide_purchase_order(pg_temp.a(10),pg_temp.a(101),'reject','  ')$$,'P0001','Rejection reason required','a purchase rejection needs a reason');
select throws_ok($$select public.decide_purchase_order(pg_temp.a(10),pg_temp.a(101),'maybe','Synthetic')$$,'P0001','Invalid decision','unknown decisions are refused');
select lives_ok($$select public.decide_purchase_order(pg_temp.a(10),pg_temp.a(101),'reject',' Synthetic budget exceeded ')$$,'an owner rejects a purchase order');
select is((select rejection_note from public.purchase_orders where id=pg_temp.a(101)),'Synthetic budget exceeded','the rejection reason is stored trimmed');
select ok((select rejected_at is not null and rejected_by=pg_temp.a(1) and rejection_snapshot is not null and approved_at is null from public.purchase_orders where id=pg_temp.a(101)),'the rejection records who, when and which content');
select lives_ok($$select public.decide_purchase_order(pg_temp.a(10),pg_temp.a(101),'approve','Synthetic revised quote accepted')$$,'an owner approves with a comment');
select ok((select approved_at is not null and approval_note='Synthetic revised quote accepted' and rejected_at is null and rejection_note is null and rejection_snapshot is null from public.purchase_orders where id=pg_temp.a(101)),'approval stores the comment and clears the rejection');
select throws_ok($$select public.decide_purchase_order(pg_temp.a(10),pg_temp.a(102),'reject','Synthetic late')$$,'P0001','Draft or sent purchase order required','a confirmed order cannot be rejected');
select pg_temp.as_user(3);
select throws_ok($$select public.decide_purchase_order(pg_temp.a(10),pg_temp.a(101),'reject','Synthetic')$$,'P0001','Only owners and admins may approve purchases','an accountant cannot decide a purchase order');

-- Held vendor bills
select pg_temp.as_user(1);
select public.receive_purchase_order(pg_temp.a(10),pg_temp.a(n),jsonb_build_array(jsonb_build_object('id',pg_temp.a(n+100),'received_quantity',10,'previous_received_quantity',0)),null,'2026-11-01') from generate_series(102,103) n;
select pg_temp.make_bill(102,100);
select pg_temp.make_bill(103,102);
select set_config('test.matched',(select id::text from public.vendor_bill_matches where vendor_reference='APPROVAL-BILL-102'),true);
select set_config('test.held',(select id::text from public.vendor_bill_matches where vendor_reference='APPROVAL-BILL-103'),true);
select throws_ok($$select public.decide_vendor_bill(pg_temp.a(10),current_setting('test.matched')::uuid,'reject','Synthetic')$$,'P0001','Only variance bills need approval','a matched bill has nothing to reject');
select throws_ok($$select public.decide_vendor_bill(pg_temp.a(10),current_setting('test.held')::uuid,'reject',null)$$,'P0001','Rejection reason required','a bill rejection needs a reason');
select pg_temp.as_user(4);
select throws_ok($$select public.decide_vendor_bill(pg_temp.a(10),current_setting('test.held')::uuid,'reject','Synthetic')$$,'42501','Module action permission required','a member without purchases access cannot decide a held bill');
select pg_temp.as_user(3);
select throws_ok($$select public.decide_vendor_bill(pg_temp.a(10),current_setting('test.held')::uuid,'reject','Synthetic')$$,'P0001','Only owners and admins may approve vendor bills','an accountant cannot decide a held bill');
select pg_temp.as_user(2);
select lives_ok($$select public.decide_vendor_bill(pg_temp.a(10),current_setting('test.held')::uuid,'reject','Synthetic price differs from the order')$$,'an admin rejects a held bill');
select ok((select rejected_at is not null and rejected_by=pg_temp.a(2) and rejection_note='Synthetic price differs from the order' and approved_at is null from public.vendor_bill_matches where id=current_setting('test.held')::uuid),'a rejected bill stays on hold with its reason');
select throws_ok($$update public.costs set paid_at=now() where vendor_invoice_reference='APPROVAL-BILL-103'$$,'P0001','Vendor bill held for approval','a rejected bill is still not payable');
select lives_ok($$select public.decide_vendor_bill(pg_temp.a(10),current_setting('test.held')::uuid,'approve','Synthetic vendor confirmed the price')$$,'an admin approves the bill later with a comment');
select ok((select approved_at is not null and approval_note='Synthetic vendor confirmed the price' and rejected_at is null and rejection_note is null from public.vendor_bill_matches where id=current_setting('test.held')::uuid),'approval stores the comment and clears the rejection');
select throws_ok($$select public.decide_vendor_bill(pg_temp.a(10),current_setting('test.held')::uuid,'reject','Synthetic')$$,'P0001','An approved bill cannot be rejected','an approved bill cannot be rejected');

-- Expense claims
select pg_temp.as_user(1);
select public.hr_set_leave_allowance(pg_temp.a(10),pg_temp.a(4),extract(year from now() at time zone 'Asia/Bangkok')::integer,pg_temp.a(1),0);
select pg_temp.as_user(4);
select set_config('test.claim',(select claim_id::text from public.capture_expense_claim(pg_temp.a(10),pg_temp.a(60),'Synthetic taxi','2026-11-12','other','Synthetic taxi',12050)),true);
select public.transition_expense_claim(pg_temp.a(10),current_setting('test.claim')::uuid,'submitted');
select throws_ok($$select public.approve_expense_claim(pg_temp.a(10),current_setting('test.claim')::uuid,'Synthetic')$$,'P0001','Only the assigned manager may decide expense claims','a claimant cannot approve their own claim');
select pg_temp.as_user(1);
select lives_ok($$select public.approve_expense_claim(pg_temp.a(10),current_setting('test.claim')::uuid,' Synthetic within travel policy ')$$,'an owner approves a claim with a comment');
select is((select status::text||':'||decision_note from public.expense_claims where id=current_setting('test.claim')::uuid),'approved:Synthetic within travel policy','the approval comment is stored trimmed');
select lives_ok($$select public.transition_expense_claim(pg_temp.a(10),current_setting('test.claim')::uuid,'paid')$$,'the commented claim is paid');
select is((select status::text||':'||decision_note from public.expense_claims where id=current_setting('test.claim')::uuid),'paid:Synthetic within travel policy','a paid claim keeps the approval comment');
select pg_temp.as_user(4);
select set_config('test.plain',(select claim_id::text from public.capture_expense_claim(pg_temp.a(10),pg_temp.a(61),'Synthetic paper','2026-11-12','other','Synthetic paper',4500)),true);
select public.transition_expense_claim(pg_temp.a(10),current_setting('test.plain')::uuid,'submitted');
select pg_temp.as_user(1);
select lives_ok($$select public.approve_expense_claim(pg_temp.a(10),current_setting('test.plain')::uuid)$$,'approval without a comment still works');
select is((select decision_note from public.expense_claims where id=current_setting('test.plain')::uuid),null,'no comment is stored when none is given');
select throws_ok($$select public.transition_expense_claim(pg_temp.a(10),current_setting('test.plain')::uuid,'rejected','  ')$$,'P0001','Rejection reason required','a rejection still needs a reason');

-- Quote discounts
select lives_ok($$update public.quotes set notes='Synthetic note' where id=pg_temp.a(40)$$,'without a policy a discounted quote is edited freely');
select pg_temp.as_user(4);
select throws_ok($$select public.set_discount_approval_threshold(pg_temp.a(10),1000)$$,'P0001','Only owners and admins may change the discount policy','a member cannot set the discount policy');
select pg_temp.as_user(1);
select throws_ok($$select public.set_discount_approval_threshold(pg_temp.a(10),10001)$$,'P0001','Invalid discount threshold','the threshold is at most 100%');
select lives_ok($$select public.set_discount_approval_threshold(pg_temp.a(10),1000)$$,'an owner sets a 10% discount threshold');
select is((select discount_approval_threshold_bps from public.org_settings where org_id=pg_temp.a(10)),1000,'the threshold is stored');
select lives_ok($$update public.quotes set status='sent' where id=pg_temp.a(41)$$,'a 5% discount is sent without approval');
select throws_ok($$update public.quotes set status='sent' where id=pg_temp.a(40)$$,'P0001','Owner/admin discount approval required before this quote is sent or accepted','a 20% discount cannot be sent without approval');
select throws_ok($$update public.quotes set discount_decision='approved',discount_decided_satang=20000,discount_decided_subtotal_satang=100000 where id=pg_temp.a(40)$$);
select is((select discount_decision from public.quotes where id=pg_temp.a(40)),null,'a decision cannot be written directly');
select pg_temp.as_user(4);
-- Item 63 (20261231002040 decide_quote_discount): besides owners and admins, only a site-bound crm_manager may decide
-- another seller's discount; anyone else is refused before the decision is read.
select throws_ok($$select public.decide_quote_discount(pg_temp.a(10),pg_temp.a(40),'approve',null)$$,'42501',null,'a member cannot approve a discount');
select pg_temp.as_user(1);
select throws_ok($$select public.decide_quote_discount(pg_temp.a(10),pg_temp.a(40),'reject','')$$,'P0001','Rejection reason required','a discount rejection needs a reason');
select lives_ok($$select public.decide_quote_discount(pg_temp.a(10),pg_temp.a(40),'reject','Synthetic margin too low')$$,'an owner rejects the discount');
select is((select discount_decision||':'||discount_decision_note from public.quotes where id=pg_temp.a(40)),'rejected:Synthetic margin too low','the rejection and its reason are stored');
select throws_ok($$update public.quotes set status='sent' where id=pg_temp.a(40)$$,'P0001','Owner/admin discount approval required before this quote is sent or accepted','a rejected discount still blocks sending');
select lives_ok($$select public.decide_quote_discount(pg_temp.a(10),pg_temp.a(40),'approve','Synthetic strategic customer')$$,'an owner approves the discount with a comment');
select ok((select discount_decision='approved' and discount_decided_by=pg_temp.a(1) and discount_decided_satang=20000 and discount_decided_subtotal_satang=100000 and discount_decision_note='Synthetic strategic customer' from public.quotes where id=pg_temp.a(40)),'the approval records who decided and for which amounts');
select lives_ok($$update public.quotes set status='sent' where id=pg_temp.a(40)$$,'an approved discount can be sent');
select lives_ok($$update public.quotes set discount_satang=30000 where id=pg_temp.a(40)$$,'the discount is still editable while sent');
select throws_ok($$update public.quotes set status='accepted' where id=pg_temp.a(40)$$,'P0001','Owner/admin discount approval required before this quote is sent or accepted','a changed discount needs approval again');
select lives_ok($$select public.decide_quote_discount(pg_temp.a(10),pg_temp.a(40),'approve',null)$$,'the new discount is approved without a comment');
select lives_ok($$update public.quotes set status='accepted' where id=pg_temp.a(40)$$,'the quote is accepted after the new approval');
select throws_ok($$select public.decide_quote_discount(pg_temp.a(10),pg_temp.a(40),'reject','Synthetic late')$$,'P0001','Draft or sent quote required','an accepted quote is no longer decided');

select * from finish();
rollback;
