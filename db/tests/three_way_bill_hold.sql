begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select is((select classification from public.privacy_classification where table_name='vendor_bill_matches' and column_name='approved_by'),'personal','approver identity is classified as personal');
select is((select count(*)::int from public.privacy_classification where table_name='vendor_bill_matches' and column_name in ('match_status','approved_at','approved_by') and protection='unverified' and review_required),3,'new matching columns have explicit classifications requiring review');
create function pg_temp.match_id(n integer) returns uuid language sql immutable as $$select ('a3050000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
insert into auth.users(id) select pg_temp.match_id(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.match_id(10),'Synthetic matching workspace','synthetic-match-305'),(pg_temp.match_id(11),'Synthetic foreign workspace','synthetic-match-foreign-305');
insert into public.memberships(org_id,user_id,role) values
(pg_temp.match_id(10),pg_temp.match_id(1),'owner'),(pg_temp.match_id(10),pg_temp.match_id(2),'admin'),
(pg_temp.match_id(10),pg_temp.match_id(3),'accountant'),(pg_temp.match_id(10),pg_temp.match_id(4),'member'),
(pg_temp.match_id(11),pg_temp.match_id(5),'owner');
insert into public.org_settings(org_id,bill_variance_tolerance_bps) values(pg_temp.match_id(10),100) on conflict(org_id) do update set bill_variance_tolerance_bps=100;
insert into public.vendors(id,org_id,name) values(pg_temp.match_id(20),pg_temp.match_id(10),'Synthetic supplier');
insert into public.purchase_orders(id,org_id,number,vendor_id,status)
select pg_temp.match_id(n),pg_temp.match_id(10),'MATCH-'||n,pg_temp.match_id(20),'confirmed' from generate_series(101,106) n;
insert into public.purchase_order_items(id,org_id,purchase_order_id,description,quantity,unit_cost_satang)
select pg_temp.match_id(n+100),pg_temp.match_id(10),pg_temp.match_id(n),'Synthetic service',10,100 from generate_series(101,106) n;
create function pg_temp.make_bill(n integer,price integer default 100,qty numeric default 10,expected numeric default 10) returns uuid language sql as $$
select public.bill_purchase_order(pg_temp.match_id(10),pg_temp.match_id(n),jsonb_build_object('vendor_reference','MATCH-BILL-'||n,'bill_date','2026-11-01','input_vat_rate',0,'input_vat_satang',0,'vendor_total_satang',round(price*qty),'variance_reason','Synthetic variance for review','lines',jsonb_build_array(jsonb_build_object('id',pg_temp.match_id(n+100),'quantity',qty,'expected_quantity',expected,'unit_cost_satang',price))))$$;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.match_id(1),'role','authenticated','aal','aal1')::text,true);
set local role authenticated;
select public.receive_purchase_order(pg_temp.match_id(10),pg_temp.match_id(n),jsonb_build_array(jsonb_build_object('id',pg_temp.match_id(n+100),'received_quantity',case when n=102 then 5 else 10 end,'previous_received_quantity',0)),null,'2026-11-01') from generate_series(101,106) n;
select pg_temp.make_bill(101);
select pg_temp.make_bill(102,100,5,5);
select pg_temp.make_bill(103,102);
select pg_temp.make_bill(104,101);
select pg_temp.make_bill(105,100,11);
select pg_temp.make_bill(106,98);
select is((select match_status from public.vendor_bill_matches where vendor_reference='MATCH-BILL-101'),'matched','full receipt matches');
select is((select match_status from public.vendor_bill_matches where vendor_reference='MATCH-BILL-102'),'partial','partial receipt is recorded separately');
select is((select match_status from public.vendor_bill_matches where vendor_reference='MATCH-BILL-103'),'variance','price above tolerance is a variance');
select is((select match_status from public.vendor_bill_matches where vendor_reference='MATCH-BILL-104'),'matched','exact tolerance boundary passes');
select is((select match_status from public.vendor_bill_matches where vendor_reference='MATCH-BILL-105'),'variance','quantity above tolerance is a variance');
select is((select match_status from public.vendor_bill_matches where vendor_reference='MATCH-BILL-106'),'variance','price below tolerance is a variance');
select is((select jsonb_array_length(lines->0->'receipt_document_ids') from public.vendor_bill_matches where vendor_reference='MATCH-BILL-101'),1,'bill snapshot links its goods receipt');
select ok((select exists(select 1 from public.stock_documents d where d.org_id=m.org_id and d.purchase_order_id=m.purchase_order_id and d.id=(m.lines->0->'receipt_document_ids'->>0)::uuid) from public.vendor_bill_matches m where vendor_reference='MATCH-BILL-101'),'receipt link belongs to the same workspace and PO');
select public.receive_purchase_order(pg_temp.match_id(10),pg_temp.match_id(102),jsonb_build_array(jsonb_build_object('id',pg_temp.match_id(202),'received_quantity',10,'previous_received_quantity',5)),null,'2026-11-02');
select is((select match_status from public.vendor_bill_matches where vendor_reference='MATCH-BILL-102'),'partial','later receipt does not rewrite matching evidence');
select is((select jsonb_array_length(lines->0->'receipt_document_ids') from public.vendor_bill_matches where vendor_reference='MATCH-BILL-102'),1,'later receipt does not rewrite receipt links');
select lives_ok($$update public.costs set paid_at=now() where vendor_invoice_reference='MATCH-BILL-101'$$,'matched bill is payable');
select lives_ok($$update public.costs set paid_at=now() where vendor_invoice_reference='MATCH-BILL-102'$$,'partial receipt bill within tolerance is payable');
select throws_ok($$update public.costs set paid_at=now() where vendor_invoice_reference='MATCH-BILL-103'$$,'P0001','Vendor bill held for approval','variance reason alone cannot authorize payment');
select throws_ok($$update public.vendor_bill_matches set approved_at=now(),approved_by=pg_temp.match_id(1) where vendor_reference='MATCH-BILL-103'$$,'42501',null,'direct approval update is denied');
select throws_ok($$select public.approve_vendor_bill(pg_temp.match_id(10),(select id from public.vendor_bill_matches where vendor_reference='MATCH-BILL-101'))$$,'P0001','Only variance bills need approval','matched bill needs no approval');
select set_config('test.match', (select id::text from public.vendor_bill_matches where vendor_reference='MATCH-BILL-103'),true);
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.match_id(3),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.approve_vendor_bill(pg_temp.match_id(10),current_setting('test.match')::uuid)$$,'P0001','Only owners and admins may approve vendor bills','accountant cannot approve');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.match_id(4),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.approve_vendor_bill(pg_temp.match_id(10),current_setting('test.match')::uuid)$$,'P0001','Only owners and admins may approve vendor bills','member cannot approve');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.match_id(5),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.approve_vendor_bill(pg_temp.match_id(10),current_setting('test.match')::uuid)$$,'P0001','Only owners and admins may approve vendor bills','foreign owner cannot approve');
select throws_ok($$select public.approve_vendor_bill(pg_temp.match_id(11),current_setting('test.match')::uuid)$$,'P0001','Vendor bill unavailable','scoped lookup cannot approve foreign bill');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.match_id(2),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.approve_vendor_bill(pg_temp.match_id(10),current_setting('test.match')::uuid)$$,'admin explicitly approves held bill');
select lives_ok($$select public.approve_vendor_bill(pg_temp.match_id(10),current_setting('test.match')::uuid)$$,'approval retry is idempotent');
select is((select approved_by from public.vendor_bill_matches where id=current_setting('test.match')::uuid),pg_temp.match_id(2),'approver is retained');
select is((select count(*)::int from public.audit_log where action='vendor_bill_approved' and meta->>'matchId'=current_setting('test.match')),1,'approval audit is written once');
select lives_ok($$update public.costs set paid_at=now() where vendor_invoice_reference='MATCH-BILL-103'$$,'approved variance bill can be paid');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.match_id(1),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.approve_vendor_bill(pg_temp.match_id(10),(select id from public.vendor_bill_matches where vendor_reference='MATCH-BILL-105'))$$,'owner can approve quantity variance');
reset role;
select throws_ok($$update public.costs set paid_at=now() where vendor_invoice_reference='MATCH-BILL-106'$$,'P0001','Vendor bill held for approval','hold also guards privileged payment callers');
select ok(not has_function_privilege('anon','public.approve_vendor_bill(uuid,uuid)','execute'),'anonymous approval is denied');
select * from finish();
rollback;
