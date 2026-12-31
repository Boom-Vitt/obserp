begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.cert_id(n integer) returns uuid language sql immutable as $$select ('c3070000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.cert_day() returns date language sql stable as $$select (now() at time zone 'Asia/Bangkok')::date$$;
create function pg_temp.cert_actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.cert_id(n),'role','authenticated','aal','aal1')::text,true);
$$;
-- A synthetic single pixel, never a person's signature.
create function pg_temp.cert_png() returns text language sql immutable as $$select 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNgAAAAAgABSK+kcQAAAABJRU5ErkJggg=='::text$$;
create function pg_temp.cert_check(png text, actor uuid, age interval default '0') returns uuid language plpgsql security definer as $$
declare validation uuid:=gen_random_uuid();
begin
  insert into public.vendor_signature_checks(id,org_id,run_id,actor_id,signature_sha256,created_at)
    values(validation,pg_temp.cert_id(10),pg_temp.cert_id(50),actor,encode(extensions.digest(png,'sha256'),'hex'),now()-age);
  return validation;
end;
$$;
create function pg_temp.issue_cert(png text default pg_temp.cert_png(), authorized boolean default true, descriptions jsonb default '{}') returns uuid language sql as $$
  select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),pg_temp.cert_id(50),'Synthetic signer',png,authorized,descriptions,pg_temp.cert_check(png,auth.uid()));
$$;

insert into auth.users(id) select pg_temp.cert_id(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.cert_id(10),'Synthetic certificate workspace','synthetic-cert-307'),(pg_temp.cert_id(11),'Synthetic foreign workspace','synthetic-cert-foreign-307');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.cert_id(10),pg_temp.cert_id(1),'owner'),(pg_temp.cert_id(10),pg_temp.cert_id(2),'admin'),
  (pg_temp.cert_id(10),pg_temp.cert_id(3),'accountant'),(pg_temp.cert_id(10),pg_temp.cert_id(4),'member'),(pg_temp.cert_id(11),pg_temp.cert_id(5),'owner');
insert into public.vendors(id,org_id,name,tax_id) values(pg_temp.cert_id(20),pg_temp.cert_id(10),'Synthetic payee','0000000000002');
insert into public.costs(id,org_id,category,amount_satang,incurred_on,vendor_id,purchase_cost_kind)
  select pg_temp.cert_id(n),pg_temp.cert_id(10),'other',case n when 31 then 100000 when 32 then 33333 else 20000 end,pg_temp.cert_day(),pg_temp.cert_id(20),'bill' from generate_series(31,36) n;
insert into public.vendor_payment_runs(id,org_id,request_key,run_year,run_seq,run_no,paid_on,bill_count,gross_satang,wht_satang,net_satang)
  values(pg_temp.cert_id(50),pg_temp.cert_id(10),pg_temp.cert_id(51),2026,1,'PAY-SYNTHETIC',pg_temp.cert_day(),3,153333,4867,148466);
set local role authenticated;
select pg_temp.cert_actor(1);
select public.record_purchase_withholding(pg_temp.cert_id(10),pg_temp.cert_id(31),pg_temp.cert_day(),'pnd53','service_40_8',300);
select public.record_purchase_withholding(pg_temp.cert_id(10),pg_temp.cert_id(32),pg_temp.cert_day(),'pnd3','rent_40_5',500);
select public.record_purchase_withholding(pg_temp.cert_id(10),pg_temp.cert_id(33),pg_temp.cert_day(),'pnd53','other',100);
reset role;
insert into public.vendor_payment_run_items(org_id,run_id,cost_id,vendor_id,vendor_name,vendor_tax_id,position,gross_satang,wht_satang,net_satang,withholding_id)
  select w.org_id,pg_temp.cert_id(50),w.cost_id,pg_temp.cert_id(20),'Synthetic payee','0000000000002',row_number() over(order by w.cost_id),w.base_satang,w.wht_satang,w.base_satang-w.wht_satang,w.id
  from public.purchase_withholdings w where w.org_id=pg_temp.cert_id(10);
create function pg_temp.other_income() returns jsonb language sql as $$select jsonb_object_agg(id::text,'Synthetic income description') from public.purchase_withholdings where org_id=pg_temp.cert_id(10) and income_type='other'$$;

select ok(not has_function_privilege('anon','public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid)','execute'),'anonymous issuance is closed');
select ok(not has_function_privilege('service_role','public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid)','execute'),'issuance requires a user actor');
set local role authenticated;
select pg_temp.cert_actor(4);
select throws_ok($$select pg_temp.issue_cert()$$,'P0001','Only owners and admins may issue certificates','member cannot sign');
select pg_temp.cert_actor(3);
select throws_ok($$select pg_temp.issue_cert()$$,'P0001','Only owners and admins may issue certificates','accountant cannot sign');
select pg_temp.cert_actor(5);
select throws_ok($$select pg_temp.issue_cert()$$,'P0001','Only owners and admins may issue certificates','foreign owner cannot sign');
select pg_temp.cert_actor(1);
select throws_ok($$select pg_temp.issue_cert(pg_temp.cert_png(),false)$$,'P0001','Confirm authority to use the signature','authorization is mandatory');
select throws_ok($$select pg_temp.issue_cert('data:image/svg+xml;base64,PHN2Zy8+')$$,'P0001','Use a PNG signature up to 128 KiB','active image formats are refused');
select throws_ok($$select pg_temp.issue_cert('data:image/png;base64,'||repeat('A',180000))$$,'P0001','Use a PNG signature up to 128 KiB','oversized signatures are refused');
select throws_ok($$select pg_temp.issue_cert('data:image/png;base64,'||encode(substring(decode(substring(pg_temp.cert_png() from 23),'base64') from 1 for 33),'base64'))$$,'P0001','Invalid PNG signature','a header with no pixel data or IEND cannot issue a permanent batch');
select throws_ok($$select pg_temp.issue_cert()$$,'P0001','Complete the payer business name, address and 13-digit tax ID in Finance settings','missing payer details refuse issuance');
reset role;
insert into public.org_settings(org_id,legal_name,business_address,tax_id) values(pg_temp.cert_id(10),'Synthetic payer','1 Example Road','0000000000001')
  on conflict(org_id) do update set legal_name=excluded.legal_name,business_address=excluded.business_address,tax_id=excluded.tax_id;
set local role authenticated;
select pg_temp.cert_actor(1);
select throws_ok($$select pg_temp.issue_cert()$$,'P0001','Complete every payee address and 13-digit tax ID before issuance','missing payee details refuse the whole batch');
select is((select count(*)::int from public.vendor_payment_certificates),0,'refused issuance leaves no partial certificate batch');
reset role;
update public.vendors set address='2 Example Road' where id=pg_temp.cert_id(20);
update public.vendor_payment_run_items set vendor_tax_id=null where cost_id=pg_temp.cert_id(33);
set local role authenticated;
select pg_temp.cert_actor(1);
select throws_ok($$select pg_temp.issue_cert()$$,'P0001','Describe other income for each withholding','other income needs an explicit description');
select throws_ok($$insert into public.vendor_signature_checks(id,org_id,run_id,actor_id,signature_sha256)
  values(pg_temp.cert_id(90),pg_temp.cert_id(10),pg_temp.cert_id(50),pg_temp.cert_id(1),repeat('a',64))$$,'42501',null,'users cannot mint native-validation receipts');
select throws_ok($$select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),pg_temp.cert_id(50),'Synthetic signer',pg_temp.cert_png(),true,pg_temp.other_income())$$,
  'P0001','Signature must be validated by the server before issuance','direct RPC cannot bypass full server raster decoding');
select throws_ok($$select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),pg_temp.cert_id(50),'Synthetic signer',pg_temp.cert_png(),true,pg_temp.other_income(),pg_temp.cert_check('different image',auth.uid()))$$,
  'P0001','Signature must be validated by the server before issuance','receipt must match the exact signature bytes');
select throws_ok($$select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),pg_temp.cert_id(50),'Synthetic signer',pg_temp.cert_png(),true,pg_temp.other_income(),pg_temp.cert_check(pg_temp.cert_png(),pg_temp.cert_id(2)))$$,
  'P0001','Signature must be validated by the server before issuance','receipt cannot be used by a different actor');
select throws_ok($$select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),pg_temp.cert_id(50),'Synthetic signer',pg_temp.cert_png(),true,pg_temp.other_income(),pg_temp.cert_check(pg_temp.cert_png(),auth.uid(),'10 minutes'))$$,
  'P0001','Signature must be validated by the server before issuance','expired receipt cannot sign a batch');
select is(pg_temp.issue_cert(pg_temp.cert_png(),true,pg_temp.other_income()),pg_temp.cert_id(50),'owner issues the signed batch');
select is((select jsonb_array_length(documents) from public.vendor_payment_certificates),3,'one certificate for every withheld bill');
select is((select sum((doc->>'whtSatang')::bigint)::bigint from public.vendor_payment_certificates,jsonb_array_elements(documents) doc),4867::bigint,'certificate withholding total matches the batch fixture');
select is((select sum((doc->>'baseSatang')::bigint)::bigint from public.vendor_payment_certificates,jsonb_array_elements(documents) doc),153333::bigint,'certificate bases match the bill fixtures');
select is((select documents->2->>'payeeTaxId' from public.vendor_payment_certificates),'0000000000002','a missing historical tax ID is completed from the current vendor at issuance');
select is((select count(*)::int from public.audit_log where org_id=pg_temp.cert_id(10) and action='withholding_certificates_issued'),1,'issuance records one audit event');
select throws_ok($$update public.vendor_payment_certificates set signer_name='Changed'$$,'42501',null,'issued documents cannot be edited directly');
select throws_ok($$delete from public.vendor_payment_certificates$$,'42501',null,'issued documents cannot be deleted directly');
reset role;
update public.org_settings set legal_name='Changed payer',business_address='Changed payer address' where org_id=pg_temp.cert_id(10);
update public.vendors set name='Changed payee',address='Changed payee address',tax_id='0000000000003' where id=pg_temp.cert_id(20);
set local role authenticated;
select pg_temp.cert_actor(2);
select is(public.issue_vendor_payment_certificates(pg_temp.cert_id(10),pg_temp.cert_id(50),'Changed signer','invalid',false),pg_temp.cert_id(50),'admin retry returns the same batch, even if new input differs');
select is((select signer_name||'/'||(documents->0->>'payerName')||'/'||(documents->0->>'payeeAddress') from public.vendor_payment_certificates),'Synthetic signer/Synthetic payer/2 Example Road','retries and profile edits preserve the signed snapshot');
select is((select count(*)::int from public.vendor_payment_certificates),1,'retries do not duplicate a certificate batch');
select throws_ok($$select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),
  public.run_vendor_payment(pg_temp.cert_id(10),pg_temp.cert_id(61),pg_temp.cert_day(),jsonb_build_array(jsonb_build_object('cost_id',pg_temp.cert_id(35)))),
  'Synthetic signer',pg_temp.cert_png(),true)$$,'P0001','No active withholding to certify','a zero-withholding run cannot issue certificates');
select public.record_purchase_withholding(pg_temp.cert_id(10),pg_temp.cert_id(36),pg_temp.cert_day()+1,'pnd53','service_40_8',300);
select throws_ok($$select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),
  public.run_vendor_payment(pg_temp.cert_id(10),pg_temp.cert_id(62),pg_temp.cert_day(),jsonb_build_array(jsonb_build_object('cost_id',pg_temp.cert_id(36)))),
  'Synthetic signer',pg_temp.cert_png(),true)$$,'P0001','Withholding payment date must be today or earlier','a future-dated withholding cannot be certified early');
create temp table cancelled_cert_run(run_id uuid);
insert into cancelled_cert_run select public.run_vendor_payment(pg_temp.cert_id(10),pg_temp.cert_id(63),pg_temp.cert_day(),
  jsonb_build_array(jsonb_build_object('cost_id',pg_temp.cert_id(34),'rate_bps',300,'form','pnd53','income_type','service_40_8')));
select public.cancel_purchase_withholding(pg_temp.cert_id(10),(select id from public.purchase_withholdings where cost_id=pg_temp.cert_id(34)),'Synthetic cancellation before issuance');
select throws_ok($$select public.issue_vendor_payment_certificates(pg_temp.cert_id(10),(select run_id from cancelled_cert_run),'Synthetic signer',pg_temp.cert_png(),true)$$,
  'P0001','No active withholding to certify','a cancelled withholding is excluded before issuance');
select lives_ok($$select public.cancel_purchase_withholding(pg_temp.cert_id(10),(select id from public.purchase_withholdings where cost_id=pg_temp.cert_id(31)),'Synthetic cancellation')$$,'withholding can be cancelled without rewriting signed history');
select is((select jsonb_array_length(documents) from public.vendor_payment_certificates),3,'cancellation preserves the immutable issued history');
select pg_temp.cert_actor(3);
select is((select count(*)::int from public.vendor_payment_certificates),0,'accountants cannot read reusable signature images');
select pg_temp.cert_actor(4);
select is((select count(*)::int from public.vendor_payment_certificates),0,'members cannot read signed batches');
select pg_temp.cert_actor(5);
select is((select count(*)::int from public.vendor_payment_certificates),0,'foreign owners cannot read signed batches');
reset role;
select is((select count(*)::int from public.vendor_signature_checks),0,'issuance consumes its validation receipt');
select is((select count(*)::int from pg_catalog.pg_attribute a left join public.privacy_classification p on p.table_name='vendor_payment_certificates' and p.column_name=a.attname
  where a.attrelid='public.vendor_payment_certificates'::regclass and a.attnum>0 and not a.attisdropped and p.table_name is null),0,'every certificate column is classified');
select * from finish();
rollback;
