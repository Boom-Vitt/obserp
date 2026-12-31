begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.vf_id(n integer) returns uuid language sql immutable as $$
  select ('a3120000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.vf_snapshot(month text, output_vat bigint, input_vat bigint, credit bigint) returns jsonb language sql immutable as $$
  select jsonb_build_object('version', 1, 'report', jsonb_build_object('month', month, 'output', '[]'::jsonb, 'input', '[]'::jsonb,
    'outputBaseSatang', output_vat * 100 / 7, 'outputVatSatang', output_vat, 'inputBaseSatang', input_vat * 100 / 7, 'inputVatSatang', input_vat,
    'worksheet', jsonb_build_object('broughtForwardCreditSatang', credit,
      'estimatedPayableSatang', greatest(output_vat - input_vat - credit, 0), 'estimatedCarryForwardSatang', greatest(input_vat + credit - output_vat, 0))));
$$;
create function pg_temp.vf_file(month text, output_vat bigint, input_vat bigint, credit bigint, refund boolean default false) returns uuid language sql as $$
  select public.record_vat_filing(pg_temp.vf_id(10), month, refund, ((month || '-01')::date + interval '1 month 14 days')::date,
    'SYNTHETIC-' || month, pg_temp.vf_snapshot(month, output_vat, input_vat, credit));
$$;
create function pg_temp.vf_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.vf_id(n))::text,true);
$$;

-- Fake workspaces and users only.
insert into auth.users(id) values (pg_temp.vf_id(1)),(pg_temp.vf_id(2)),(pg_temp.vf_id(3)),(pg_temp.vf_id(4));
insert into public.organizations(id,name,slug) values (pg_temp.vf_id(10),'Synthetic VAT workshop','synthetic-vat-312'),(pg_temp.vf_id(11),'Synthetic other workshop','synthetic-vat-other-312');
insert into public.memberships(org_id,user_id,role) values
(pg_temp.vf_id(10),pg_temp.vf_id(1),'owner'),(pg_temp.vf_id(10),pg_temp.vf_id(2),'accountant'),
(pg_temp.vf_id(10),pg_temp.vf_id(3),'member'),(pg_temp.vf_id(11),pg_temp.vf_id(4),'owner');
insert into public.clients(id,org_id,name) values (pg_temp.vf_id(20),pg_temp.vf_id(10),'Synthetic buyer'),(pg_temp.vf_id(21),pg_temp.vf_id(10),'Synthetic other buyer');
insert into public.invoices(id,org_id,client_id,number) values
(pg_temp.vf_id(30),pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-1'),(pg_temp.vf_id(31),pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-2');
insert into public.invoice_items(org_id,invoice_id,description,quantity,unit_price_satang) values (pg_temp.vf_id(10),pg_temp.vf_id(30),'Synthetic service',1,10000);

select pg_temp.vf_as(1);
set local role authenticated;
select public.update_tax_business_profile(pg_temp.vf_id(10),'Synthetic seller','Synthetic head office','1111111111119','registered',700,false,'Head office');

-- Debit notes: an invoice that raises an issued invoice of the same customer.
select throws_ok($$insert into public.invoices(org_id,client_id,number,debit_note_of,debit_note_reason) values (pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-DN0',pg_temp.vf_id(31),'Price increase')$$,'P0001','A debit note needs an issued invoice','draft invoice cannot be raised');
select lives_ok($$select public.issue_invoice(pg_temp.vf_id(10),pg_temp.vf_id(30),(select version from public.invoices where id=pg_temp.vf_id(30)),pg_temp.vf_id(40))$$,'original invoice issued');
select throws_ok($$insert into public.invoices(org_id,client_id,number,debit_note_of,debit_note_reason) values (pg_temp.vf_id(10),pg_temp.vf_id(21),'DRAFT-VF-DN1',pg_temp.vf_id(30),'Price increase')$$,'P0001','A debit note keeps the customer of its invoice','other customer rejected');
select throws_ok($$insert into public.invoices(org_id,client_id,number,debit_note_of,debit_note_reason) values (pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-DN2',pg_temp.vf_id(30),' ')$$,'23514',null,'reason required');
select throws_ok($$insert into public.invoices(org_id,client_id,number,debit_note_reason) values (pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-DN3','Reason without invoice')$$,'23514',null,'reason needs an invoice');
select throws_ok($$insert into public.invoices(org_id,client_id,number,debit_note_of) values (pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-DN7',pg_temp.vf_id(30))$$,'23514',null,'missing reason rejected');
select lives_ok($$insert into public.invoices(id,org_id,client_id,number,debit_note_of,debit_note_reason) values (pg_temp.vf_id(32),pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-DN4',pg_temp.vf_id(30),'Price increase')$$,'debit note drafted');
select throws_ok($$insert into public.invoices(org_id,client_id,number,debit_note_of,debit_note_reason) values (pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-DN5',pg_temp.vf_id(32),'Second level')$$,'P0001','A debit note needs an issued invoice','draft debit note cannot be raised');
insert into public.invoice_items(org_id,invoice_id,description,quantity,unit_price_satang) values (pg_temp.vf_id(10),pg_temp.vf_id(32),'Price increase',1,2000);
select lives_ok($$select public.issue_invoice(pg_temp.vf_id(10),pg_temp.vf_id(32),(select version from public.invoices where id=pg_temp.vf_id(32)),pg_temp.vf_id(41))$$,'debit note issued through the invoice command');
select throws_ok($$update public.invoices set debit_note_reason='Changed reason' where id=pg_temp.vf_id(32)$$,'P0001','Issued content is frozen; use linked correction','issued debit note reason frozen');
select throws_ok($$update public.invoices set debit_note_of=pg_temp.vf_id(32), debit_note_reason='Late link' where id=pg_temp.vf_id(30)$$,'P0001','Issued content is frozen; use linked correction','issued invoice cannot become a debit note');
select throws_ok($$insert into public.invoices(org_id,client_id,number,debit_note_of,debit_note_reason) values (pg_temp.vf_id(10),pg_temp.vf_id(20),'DRAFT-VF-DN6',pg_temp.vf_id(32),'Second level')$$,'P0001','A debit note cannot adjust another debit note','debit note of a debit note rejected');

-- Recording a filing.
select pg_temp.vf_as(2);
select throws_ok($$select pg_temp.vf_file('2020-01',7000,10000,0)$$,'P0001','Close the month before recording its VAT filing','open month rejected');
select pg_temp.vf_as(1);
select lives_ok($$select public.update_finance_lock_date(pg_temp.vf_id(10),'2020-03-31')$$,'owner closes three synthetic months');
select pg_temp.vf_as(3);
select throws_ok($$select pg_temp.vf_file('2020-01',7000,10000,0)$$,'P0001','Only owners, admins, and accountants can record a VAT filing','member cannot file');
select pg_temp.vf_as(4);
select throws_ok($$select pg_temp.vf_file('2020-01',7000,10000,0)$$,'P0001','Only owners, admins, and accountants can record a VAT filing','other workspace owner cannot file');
select pg_temp.vf_as(2);
select throws_ok($$select public.record_vat_filing(pg_temp.vf_id(10),'2020-13',false,'2020-02-15','SYNTHETIC',pg_temp.vf_snapshot('2020-13',7000,10000,0))$$,'P0001','Choose a month as YYYY-MM','bad month rejected');
select throws_ok($$select pg_temp.vf_file('2020-01',7000,10000,-1)$$,'P0001','VAT filing amounts are not valid','negative credit rejected');
select throws_ok($$select public.record_vat_filing(pg_temp.vf_id(10),'2020-01',false,'2020-01-31','SYNTHETIC',pg_temp.vf_snapshot('2020-01',7000,10000,0))$$,'P0001','The filing date must be after the tax month and not in the future','filing date inside the month rejected');
select throws_ok($$select public.record_vat_filing(pg_temp.vf_id(10),'2020-01',false,'2020-02-15','SYNTHETIC','[]')$$,'P0001','The VAT worksheet snapshot is not valid','non-object snapshot rejected');
select throws_ok($$select public.record_vat_filing(pg_temp.vf_id(10),'2020-01',false,'2020-02-15','SYNTHETIC','{"x":1}')$$,'P0001','The VAT worksheet snapshot is not valid','snapshot without a worksheet rejected');
select throws_ok($$select public.record_vat_filing(pg_temp.vf_id(10),'2020-01',false,'2020-02-15','SYNTHETIC',pg_temp.vf_snapshot('2020-02',7000,10000,0))$$,'P0001','The VAT worksheet snapshot is not valid','snapshot of another month rejected');
select throws_ok($$select public.record_vat_filing(pg_temp.vf_id(10),'2020-01',false,'2020-02-15','SYNTHETIC',jsonb_set(pg_temp.vf_snapshot('2020-01',7000,10000,0),'{report,worksheet,estimatedCarryForwardSatang}','1'))$$,'P0001','The VAT worksheet snapshot is not valid','snapshot whose result does not follow its amounts rejected');
select throws_ok($$select public.record_vat_filing(pg_temp.vf_id(10),'2020-01',false,'2020-02-15','SYNTHETIC',jsonb_set(pg_temp.vf_snapshot('2020-01',7000,10000,0),'{report,outputVatSatang}','7000.5'))$$,'P0001','VAT filing amounts are not valid','fractional satang rejected');
select lives_ok($$select pg_temp.vf_file('2020-01',7000,10000,0)$$,'accountant files January');
select is((select array[output_vat_satang,input_vat_satang,payable_satang,excess_satang,carry_forward_satang] from public.vat_filings where org_id=pg_temp.vf_id(10) and period='2020-01-01'),array[7000,10000,0,3000,3000]::bigint[],'January amounts come from the snapshot and the excess is carried forward');
select throws_ok($$select pg_temp.vf_file('2020-03',10000,2000,0)$$,'P0001','File the earlier month first','a month cannot be skipped');
select throws_ok($$select pg_temp.vf_file('2020-01',7000,10000,0)$$,'P0001','This month or a later month already has a VAT filing','second January filing rejected');
select throws_ok($$select pg_temp.vf_file('2020-02',10000,2000,0)$$,'P0001','Brought-forward credit must equal the credit carried from the previous filed month','credit must follow the previous filing');
select lives_ok($$select pg_temp.vf_file('2020-02',10000,2000,3000)$$,'accountant files February with the carried credit');
select is((select array[brought_forward_satang,payable_satang,excess_satang,carry_forward_satang] from public.vat_filings where org_id=pg_temp.vf_id(10) and period='2020-02-01'),array[3000,5000,0,0]::bigint[],'February uses the credit');
select is((select count(*) from public.vat_filings where org_id=pg_temp.vf_id(10)),2::bigint,'accountant reads the filings');

-- Frozen records and the lock.
select throws_ok($$update public.vat_filings set payable_satang=1 where org_id=pg_temp.vf_id(10)$$,'42501',null,'direct update denied');
select throws_ok($$delete from public.vat_filings where org_id=pg_temp.vf_id(10)$$,'42501',null,'direct delete denied');
select throws_ok($$insert into public.vat_filings(org_id,period,output_base_satang,output_vat_satang,input_base_satang,input_vat_satang,brought_forward_satang,payable_satang,excess_satang,carry_forward_satang,filed_on,snapshot,filed_by) values (pg_temp.vf_id(10),'2020-03-01',0,0,0,0,0,0,0,0,'2020-04-15','{}',pg_temp.vf_id(2))$$,'42501',null,'direct insert denied');
select pg_temp.vf_as(3);
select is((select count(*) from public.vat_filings),0::bigint,'member reads no filing');
select pg_temp.vf_as(4);
select is((select count(*) from public.vat_filings),0::bigint,'other workspace reads no filing');
select pg_temp.vf_as(1);
select throws_ok($$select public.propose_finance_lock(pg_temp.vf_id(10),'2020-01-31','Synthetic reopen')$$,'P0001','Void the VAT filing before reopening its month','filed month cannot be reopened');
select throws_ok($$select public.propose_finance_lock(pg_temp.vf_id(10),null,'Synthetic reopen')$$,'P0001','Void the VAT filing before reopening its month','lock cannot be cleared over a filing');

-- Voiding.
select pg_temp.vf_as(2);
select throws_ok($$select public.void_vat_filing(pg_temp.vf_id(10),'2020-02','Synthetic mistake')$$,'P0001','Only owners and admins can void a VAT filing','accountant cannot void');
select pg_temp.vf_as(1);
select throws_ok($$select public.void_vat_filing(pg_temp.vf_id(10),'2020-01','Synthetic mistake')$$,'P0001','Void the later VAT filing first','only the newest filing can be voided');
select throws_ok($$select public.void_vat_filing(pg_temp.vf_id(10),'2020-02','x')$$,'P0001','Give a reason of 3 to 500 characters','void needs a reason');
select throws_ok($$select public.void_vat_filing(pg_temp.vf_id(10),'2020-03','Synthetic mistake')$$,'P0001','This month has no VAT filing to void','unfiled month cannot be voided');
select lives_ok($$select public.void_vat_filing(pg_temp.vf_id(10),'2020-02','Synthetic mistake')$$,'owner voids February');
select lives_ok($$select public.propose_finance_lock(pg_temp.vf_id(10),'2020-01-31','Synthetic reopen')$$,'February reopens after the void');
select throws_ok($$select pg_temp.vf_file('2020-02',1000,5000,3000,true)$$,'P0001','Close the month before recording its VAT filing','reopened month cannot be filed');
select lives_ok($$select public.update_finance_lock_date(pg_temp.vf_id(10),'2020-03-31')$$,'owner closes the months again');
select lives_ok($$select pg_temp.vf_file('2020-02',1000,5000,3000,true)$$,'February is filed again with a refund request');
select is((select array[excess_satang,carry_forward_satang] from public.vat_filings where org_id=pg_temp.vf_id(10) and period='2020-02-01' and voided_at is null),array[7000,0]::bigint[],'a refund request carries no credit');
select is((select refund_requested from public.vat_filings where org_id=pg_temp.vf_id(10) and period='2020-02-01' and voided_at is null),true,'refund request stored');
select lives_ok($$select pg_temp.vf_file('2020-03',500,0,0)$$,'March starts without credit after the refund');
select is((select count(*) from public.vat_filings where org_id=pg_temp.vf_id(10)),4::bigint,'the voided filing stays as history');

select lives_ok($$select public.record_support_export(pg_temp.vf_id(10),'vat_support_xlsx','2020-01',repeat('a',64),10)$$,'spreadsheet checksum kind accepted');

reset role;
select throws_ok($$update public.vat_filings set payable_satang=1 where org_id=pg_temp.vf_id(10) and period='2020-01-01'$$,'P0001','VAT filings are immutable; void the filing instead','even privileged edits keep the filing');
select throws_ok($$update public.vat_filings set void_reason='Changed reason' where org_id=pg_temp.vf_id(10) and voided_at is not null$$,'P0001','VAT filings are immutable; void the filing instead','a void stamp is final');
select throws_ok($$delete from public.vat_filings where org_id=pg_temp.vf_id(10)$$,'P0001','VAT filings are retained','filings are retained');
select is((select count(*) from public.audit_log where org_id=pg_temp.vf_id(10) and action='vat_filing_recorded'),4::bigint,'each filing is logged');
select is((select count(*) from public.audit_log where org_id=pg_temp.vf_id(10) and action='vat_filing_voided'),1::bigint,'the void is logged');
select ok((select meta->>'snapshotSha256' ~ '^[a-f0-9]{64}$' from public.audit_log where org_id=pg_temp.vf_id(10) and action='vat_filing_recorded' limit 1),'the log keeps the snapshot checksum');
select is((select count(*) from information_schema.columns c where c.table_schema='public' and (c.table_name='vat_filings' or (c.table_name='invoices' and c.column_name like 'debit_note%'))
  and not exists(select 1 from public.privacy_classification p where p.table_name=c.table_name and p.column_name=c.column_name)),0::bigint,'every new column is classified');

select * from finish();
rollback;
