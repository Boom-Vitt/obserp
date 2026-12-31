begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- Synthetic workspace: one owner, one member, one outsider.
insert into auth.users(id) values
  ('cc000000-0000-4000-8000-000000000001'),
  ('cc000000-0000-4000-8000-000000000002'),
  ('cc000000-0000-4000-8000-000000000003');
insert into organizations(id,name,slug) values('cc000000-0000-4000-8000-000000000010','Synthetic credit','synthetic-credit');
insert into memberships(org_id,user_id,role) values
  ('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000001','owner'),
  ('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000002','member');
insert into clients(id,org_id,name,credit_limit_satang,payment_terms_days,credit_overdue_days,credit_policy) values
  ('cc000000-0000-4000-8000-000000000011','cc000000-0000-4000-8000-000000000010','Held customer',100000,30,7,'warn'),
  ('cc000000-0000-4000-8000-000000000012','cc000000-0000-4000-8000-000000000010','No terms customer',null,null,null,'warn');
insert into invoices(id,org_id,client_id,number,status,amount_satang,due_date) values
  ('cc000000-0000-4000-8000-000000000021','cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','CR-1','draft',80000,(now() at time zone 'Asia/Bangkok')::date-10),
  ('cc000000-0000-4000-8000-000000000022','cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','CR-2','draft',50000,(now() at time zone 'Asia/Bangkok')::date+20),
  ('cc000000-0000-4000-8000-000000000023','cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','CR-3','draft',999900,(now() at time zone 'Asia/Bangkok')::date-90);
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"cc000000-0000-4000-8000-000000000001"}',true);
select public.update_business_profile('cc000000-0000-4000-8000-000000000010','Synthetic credit seller','Synthetic address',null,'not_registered');
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang)
  select org_id,id,'Synthetic service',amount_satang from public.invoices where id in ('cc000000-0000-4000-8000-000000000021','cc000000-0000-4000-8000-000000000022');
select public.issue_invoice(org_id,id,version,gen_random_uuid()) from public.invoices where id in ('cc000000-0000-4000-8000-000000000021','cc000000-0000-4000-8000-000000000022');
insert into payments(org_id,invoice_id,amount_satang,verification_state,verified_by,verification_reference,command_key) values
  ('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000021',30000,'verified','cc000000-0000-4000-8000-000000000001','bank slip',gen_random_uuid());
insert into public.payment_allocations(org_id,payment_id,invoice_id,amount_satang) select org_id,id,invoice_id,amount_satang from public.payments where org_id='cc000000-0000-4000-8000-000000000010';
update public.clients set credit_policy='block' where id='cc000000-0000-4000-8000-000000000011';

-- Owner: status reads terms, the open receivable and the oldest overdue invoice.
set local role authenticated;
select is(public.client_credit_status('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011'),
  '{"creditLimitSatang":100000,"paymentTermsDays":30,"overdueLimitDays":7,"policy":"block","outstandingSatang":100000,"oldestOverdueDays":10}'::jsonb,
  'issued invoices net of verified receipts count; the draft does not');
select is(public.client_credit_status('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000012'),
  '{"creditLimitSatang":null,"paymentTermsDays":null,"overdueLimitDays":null,"policy":"warn","outstandingSatang":0,"oldestOverdueDays":0}'::jsonb,
  'a customer without terms reports no limit');
select lives_ok($$update public.clients set credit_limit_satang=200000 where id='cc000000-0000-4000-8000-000000000012'$$,'owner sets credit terms');
select throws_ok($$insert into public.credit_overrides(org_id,client_id,document_kind,document_id,reason)
  values('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','invoice',gen_random_uuid(),'no')$$,
  '23514',null,'an override needs a real reason');
select lives_ok($$insert into public.credit_overrides(id,org_id,client_id,document_kind,document_id,reason,snapshot)
  values('cc000000-0000-4000-8000-000000000031','cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','invoice',
    'cc000000-0000-4000-8000-000000000041','Deposit received by transfer today','{"outstandingSatang":100000,"amountSatang":1}')$$,'owner overrides a hold with a reason');
select results_eq($$select actor_id,action,summary,meta->>'documentId',meta->>'outstandingSatang' from public.audit_log
  where org_id='cc000000-0000-4000-8000-000000000010' and entity='client' and entity_id='cc000000-0000-4000-8000-000000000011'$$,
  $$values('cc000000-0000-4000-8000-000000000001'::uuid,'credit_override','Overrode credit hold for invoice: Deposit received by transfer today',
    'cc000000-0000-4000-8000-000000000041','100000')$$,'the override is written to the customer history');
select throws_ok($$insert into public.invoices(org_id,client_id,number,amount_satang)
  values('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','CR-BLOCK',1)$$,
  'P0001',null,'direct invoice insert needs an override');
select lives_ok($$insert into public.invoices(id,org_id,client_id,number,amount_satang)
  values('cc000000-0000-4000-8000-000000000041','cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','CR-OVERRIDE',1)$$,
  'the logged owner override permits its exact invoice');
select throws_ok($$insert into public.quotes(org_id,client_id,number)
  values('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','CR-QUOTE-BLOCK')$$,
  'P0001',null,'direct quote insert cannot bypass an overdue hold');
select lives_ok($$update public.clients set credit_policy='warn' where id='cc000000-0000-4000-8000-000000000011'$$,
  'owner switches to warning policy');
select lives_ok($$insert into public.invoices(org_id,client_id,number,amount_satang)
  values('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','CR-WARN',1)$$,
  'warning policy permits an over-limit or overdue invoice');
select lives_ok($$update public.clients set credit_policy='block' where id='cc000000-0000-4000-8000-000000000011'$$,
  'owner restores block policy');
select throws_ok($$update public.credit_overrides set reason='Rewritten afterwards' where id='cc000000-0000-4000-8000-000000000031'$$,
  '42501',null,'an override cannot be edited');
select throws_ok($$delete from public.credit_overrides where id='cc000000-0000-4000-8000-000000000031'$$,
  '42501',null,'an override cannot be deleted');
reset role;

-- Sales role (clients:RCE): reads status, edits the profile, and cannot touch credit terms or overrides.
insert into public.user_roles(org_id,user_id,role_key)
  values('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000002','sales')
  on conflict do nothing;
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"cc000000-0000-4000-8000-000000000002"}',true);
set local role authenticated;
select is((public.client_credit_status('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011')->>'outstandingSatang')::bigint,
  100000::bigint,'a member can read the credit status');
select lives_ok($$update public.clients set notes='Called about the open balance' where id='cc000000-0000-4000-8000-000000000011'$$,'a member still edits the customer profile');
select throws_ok($$update public.clients set credit_limit_satang=900000000 where id='cc000000-0000-4000-8000-000000000011'$$,
  'P0001','Only owners and admins may set credit terms','a member cannot raise a credit limit');
select throws_ok($$insert into public.clients(org_id,name,credit_policy) values('cc000000-0000-4000-8000-000000000010','Member made','block')$$,
  'P0001','Only owners and admins may set credit terms','a member cannot create a customer with credit terms');
select throws_ok($$insert into public.credit_overrides(org_id,client_id,document_kind,document_id,reason)
  values('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011','quote',gen_random_uuid(),'Member tries to override')$$,
  '42501',null,'a member cannot override a credit hold');
reset role;
delete from public.user_roles
  where org_id='cc000000-0000-4000-8000-000000000010' and user_id='cc000000-0000-4000-8000-000000000002' and role_key='sales';

-- Outsider and anon learn nothing.
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"cc000000-0000-4000-8000-000000000003"}',true);
set local role authenticated;
select is(public.client_credit_status('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011'),null,'a non-member gets no credit status');
reset role;
set local role anon;
select throws_ok($$select public.client_credit_status('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000011')$$,
  '42501',null,'anon cannot read credit status');
reset role;

-- The lifecycle fixtures use only synthetic identities and commercial content.
create function pg_temp.credit_id(n integer) returns uuid language sql immutable as $$
  select ('cd000000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.credit_line(n integer, price bigint) returns jsonb language sql immutable as $$
  select jsonb_build_object('kind','line','id',pg_temp.credit_id(n),'description','Synthetic service',
    'quantity','1','unit_price_satang',price,'tax_rate_bps',0);
$$;
create function pg_temp.deferred_credit_edit() returns void language plpgsql as $$
begin
  perform set_config('bbn.defer_credit_check','on',true);
  update public.invoices set amount_satang=44000 where id=pg_temp.credit_id(12);
  set constraints all immediate;
end;
$$;
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"cc000000-0000-4000-8000-000000000001"}',true);
set local role authenticated;
insert into public.clients(id,org_id,name,credit_limit_satang,credit_policy) values
  (pg_temp.credit_id(1),'cc000000-0000-4000-8000-000000000010','Lifecycle customer',100000,'block');
insert into public.invoices(id,org_id,client_id,number,amount_satang) values
  (pg_temp.credit_id(10),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(1),'SYNTHETIC-CREDIT-A',0),
  (pg_temp.credit_id(11),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(1),'SYNTHETIC-CREDIT-B',0);
insert into public.invoice_items(id,org_id,invoice_id,description,unit_price_satang) values
  (pg_temp.credit_id(20),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(10),'Synthetic service A',60000),
  (pg_temp.credit_id(21),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(11),'Synthetic service B',60000);
select is((select sum(amount_satang)::bigint from public.invoices where id in (pg_temp.credit_id(10),pg_temp.credit_id(11))),
  120000::bigint,'drafts are individually checked and do not reserve credit');
select throws_ok($$update public.invoice_items set unit_price_satang=100001 where id=pg_temp.credit_id(20)$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','direct invoice line changes recheck the computed amount');
select is((select amount_satang from public.invoices where id=pg_temp.credit_id(10)),60000::bigint,
  'a rejected line edit leaves the previous amount intact');
select lives_ok($$select public.issue_invoice('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(10),
  (select version from public.invoices where id=pg_temp.credit_id(10)),pg_temp.credit_id(100))$$,
  'the first draft issues within the customer credit limit');
select throws_ok($$select public.issue_invoice('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(11),
  (select version from public.invoices where id=pg_temp.credit_id(11)),pg_temp.credit_id(101))$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','issuance rechecks exposure after another draft has issued');
select is((select status::text from public.invoices where id=pg_temp.credit_id(11)),'draft',
  'blocked issuance retains its draft and does not create a snapshot');
select lives_ok($$select public.save_document_lines('invoice',pg_temp.credit_id(11),
  jsonb_build_array(pg_temp.credit_line(21,40000)),'{}')$$,'the batch uses final recalculated invoice totals');
select is((select amount_satang from public.invoices where id=pg_temp.credit_id(11)),40000::bigint,
  'an invoice edit at the exact remaining limit succeeds');

insert into public.invoices(id,org_id,client_id,number,amount_satang) values
  (pg_temp.credit_id(12),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(1),'SYNTHETIC-CREDIT-HEADER',10000);
select throws_ok($$update public.invoices set amount_satang=40001 where id=pg_temp.credit_id(12)$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','direct invoice header amounts cannot bypass credit');
select lives_ok($$select public.update_credit_document('cc000000-0000-4000-8000-000000000010','invoice',pg_temp.credit_id(12),'{"amount_satang":45000}',
  'Synthetic manager approval')$$,'an owner can approve the actual recomputed header amount');
select is((select (snapshot->>'amountSatang')::bigint from public.credit_overrides where document_id=pg_temp.credit_id(12)),
  45000::bigint,'the header override records the actual amount in customer history');
select ok((select consumed_txid is not null from public.credit_overrides where document_id=pg_temp.credit_id(12)),
  'the header override is consumed by its document transaction');
select throws_ok($$select public.update_credit_document('cc000000-0000-4000-8000-000000000010','invoice',pg_temp.credit_id(12),'{"status":"sent"}',
  'Synthetic manager approval')$$,'P0001','Invalid invoice changes','the header command cannot change protected lifecycle fields');
reset role;
update public.credit_overrides set consumed_txid=txid_current()-1 where document_id=pg_temp.credit_id(12);
set local role authenticated;
select throws_ok($$update public.invoices set amount_satang=44000 where id=pg_temp.credit_id(12)$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','an override from a previous transaction cannot be reused');
select throws_ok($$select pg_temp.deferred_credit_edit()$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','deferring a direct edit cannot bypass the mandatory transaction-end check');
select lives_ok($$update public.invoices set notes='Synthetic follow-up' where id=pg_temp.credit_id(12)$$,
  'unrelated draft notes do not need a new credit override');
update public.clients set credit_policy='warn' where id=pg_temp.credit_id(1);
select lives_ok($$update public.invoices set amount_satang=44000 where id=pg_temp.credit_id(12)$$,
  'warning policy permits a later over-limit invoice edit');
update public.clients set credit_policy='block' where id=pg_temp.credit_id(1);

insert into public.quotes(id,org_id,client_id,number) values
  (pg_temp.credit_id(30),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(1),'SYNTHETIC-CREDIT-Q');
select throws_ok($$insert into public.quote_items(id,org_id,quote_id,description,unit_price_satang)
  values(pg_temp.credit_id(31),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(30),'Synthetic quote line',40001)$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','priced quote creation checks the final amount');
select lives_ok($$select public.save_document_lines('quote',pg_temp.credit_id(30),
  jsonb_build_array(pg_temp.credit_line(31,10000),pg_temp.credit_line(32,30000)),'{}')$$,'a quote at the exact remaining limit is allowed');
select lives_ok($$select public.save_document_lines('quote',pg_temp.credit_id(30),
  jsonb_build_array(pg_temp.credit_line(31,30000),pg_temp.credit_line(32,10000)),'{}')$$,
  'batch line updates assess the final total rather than an intermediate over-limit total');
select throws_ok($$select public.save_document_lines('quote',pg_temp.credit_id(30),
  jsonb_build_array(pg_temp.credit_line(31,30001),pg_temp.credit_line(32,10000)),'{}')$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','a final batch amount above the limit is rejected');
select lives_ok($$select public.save_document_lines('quote',pg_temp.credit_id(30),
  jsonb_build_array(pg_temp.credit_line(31,30001),pg_temp.credit_line(32,10000)),'{}','Synthetic quote approval')$$,
  'an explicit owner reason approves a held line batch');
select is((select (snapshot->>'amountSatang')::bigint from public.credit_overrides where document_id=pg_temp.credit_id(30)),
  40001::bigint,'the batch override logs only the final quote amount');
select throws_ok($$select public.update_credit_document('cc000000-0000-4000-8000-000000000010','quote',pg_temp.credit_id(30),
  '{"client_id":"cc000000-0000-4000-8000-000000000011"}',null)$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','changing the quote customer checks the destination credit hold');
select lives_ok($$select public.save_document_lines('quote',pg_temp.credit_id(30),
  jsonb_build_array(pg_temp.credit_line(31,30000),pg_temp.credit_line(32,10000)),'{}')$$,'a within-limit quote remains editable');
update public.quotes set status='sent' where id=pg_temp.credit_id(30);
update public.quotes set status='accepted',accepted_by_name='Synthetic buyer' where id=pg_temp.credit_id(30);
update public.clients set credit_limit_satang=90000 where id=pg_temp.credit_id(1);
select throws_ok($$select public.convert_accepted_quote('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(30),pg_temp.credit_id(110))$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','conversion checks the computed invoice after all lines and discounts');
select is((select count(*)::integer from public.invoices where source_quote_id=pg_temp.credit_id(30)),0,
  'a blocked conversion rolls back its invoice and source quantities');
select lives_ok($$select public.convert_accepted_quote('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(30),pg_temp.credit_id(110),
  null,null,null,'Synthetic conversion approval')$$,'conversion accepts an owner reason atomically');
select is((select count(*)::integer from public.credit_overrides o join public.invoices i on i.id=o.document_id
  where i.source_quote_id=pg_temp.credit_id(30)),1,'conversion logs one final invoice override');
select lives_ok($$select public.convert_accepted_quote('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(30),pg_temp.credit_id(110),
  null,null,null,'Synthetic conversion approval')$$,'conversion retries keep the same command result');
select is((select count(*)::integer from public.credit_overrides o join public.invoices i on i.id=o.document_id
  where i.source_quote_id=pg_temp.credit_id(30)),1,'a conversion retry does not duplicate the override history');

insert into public.subscriptions(id,org_id,client_id,name,amount_satang,start_date,next_run_date) values
  (pg_temp.credit_id(40),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(1),'Synthetic held subscription',40000,
    (now() at time zone 'Asia/Bangkok')::date,(now() at time zone 'Asia/Bangkok')::date),
  (pg_temp.credit_id(41),'cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(1),'Synthetic automated subscription',40000,
    (now() at time zone 'Asia/Bangkok')::date,(now() at time zone 'Asia/Bangkok')::date);
select throws_ok($$select public.generate_subscription_occurrence('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(40),
  (now() at time zone 'Asia/Bangkok')::date)$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','recurring generation checks the actual priced invoice');
select is((select last_generated_on from public.subscriptions where id=pg_temp.credit_id(40)),null::date,
  'a held recurring occurrence does not advance its schedule');
select lives_ok($$select public.generate_subscription_occurrence('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(40),
  (now() at time zone 'Asia/Bangkok')::date,'Synthetic recurring approval')$$,'recurring generation accepts an explicit owner approval');
select is((select count(*)::integer from public.credit_overrides o join public.invoices i on i.id=o.document_id
  where i.source_subscription_id=pg_temp.credit_id(40)),1,'recurring approval is logged against its generated invoice');
reset role;
select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select throws_ok($$select public.generate_subscription_occurrence('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(41),
  (now() at time zone 'Asia/Bangkok')::date)$$,
  'P0001','Customer is on credit hold. An owner or admin must give an override reason.','automated service-role generation cannot bypass a credit hold');
reset role;
select is((select count(*)::integer from public.subscription_occurrences where subscription_id=pg_temp.credit_id(41)),0,
  'a held automated occurrence is rolled back');
select is((select count(*)::integer from private.transaction_credit_checks),0,'successful and rejected batches leave no pending credit checks');

select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"cc000000-0000-4000-8000-000000000001"}',true);
set local role authenticated;
insert into public.quotes(id,org_id,client_id,number) values
  (pg_temp.credit_id(50),'cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000012','SYNTHETIC-MEMBER-Q');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"cc000000-0000-4000-8000-000000000002"}',true);
set local role authenticated;
select is(public.update_credit_document('cc000000-0000-4000-8000-000000000010','quote',pg_temp.credit_id(50),'{"notes":"Synthetic note"}',
  'Synthetic member approval'),null::uuid,'a plain member without quotes access cannot edit a quote header');
reset role;
insert into public.user_roles(org_id,user_id,role_key)
  values('cc000000-0000-4000-8000-000000000010','cc000000-0000-4000-8000-000000000002','sales');
set local role authenticated;
select throws_ok($$select public.save_document_lines('quote',pg_temp.credit_id(30),'[]','{}','Synthetic member approval')$$,
  'P0001','Only owners and admins can override a credit hold.','a member cannot authorize a line-grid credit override');
select throws_ok($$select public.update_credit_document('cc000000-0000-4000-8000-000000000010','quote',pg_temp.credit_id(50),'{"notes":"Synthetic note"}',
  'Synthetic member approval')$$,'P0001','Only owners and admins can override a credit hold.',
  'a member cannot authorize a header credit override');
reset role;
delete from public.user_roles
  where org_id='cc000000-0000-4000-8000-000000000010' and user_id='cc000000-0000-4000-8000-000000000002' and role_key='sales';

-- The actor can belong to both workspaces; the supplied active workspace still scopes edits.
insert into public.organizations(id,name,slug)
  values(pg_temp.credit_id(99),'Synthetic second workspace','synthetic-credit-second');
insert into public.memberships(org_id,user_id,role)
  values(pg_temp.credit_id(99),'cc000000-0000-4000-8000-000000000001','owner');
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"cc000000-0000-4000-8000-000000000001"}',true);
set local role authenticated;
select is(public.update_credit_document(pg_temp.credit_id(99),'invoice',pg_temp.credit_id(12),
  '{"notes":"Wrong active workspace"}','Synthetic approval'),null::uuid,
  'an actor belonging to both workspaces cannot edit a document through the wrong active workspace');
select is((select notes from public.invoices where id=pg_temp.credit_id(12)),'Synthetic follow-up',
  'wrong-workspace header approval leaves the document unchanged');
reset role;

insert into auth.users(id) values(pg_temp.credit_id(98));
insert into public.memberships(org_id,user_id,role)
  values('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(98),'accountant');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.credit_id(98))::text,true);
set local role authenticated;
select throws_ok($$select public.issue_invoice('cc000000-0000-4000-8000-000000000010',pg_temp.credit_id(11),
  (select version from public.invoices where id=pg_temp.credit_id(11)),pg_temp.credit_id(120),'Synthetic accountant approval')$$,
  'P0001','Only owners and admins can override a credit hold.','an accountant can issue invoices but cannot override a hold');
select throws_ok($$select public.update_credit_document('cc000000-0000-4000-8000-000000000010','invoice',pg_temp.credit_id(12),
  '{"notes":"Synthetic accountant edit"}','Synthetic accountant approval')$$,
  'P0001','Only owners and admins can override a credit hold.','an accountant cannot attach a header override');
reset role;

select * from finish();
rollback;
