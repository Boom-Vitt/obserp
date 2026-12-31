-- Item 63 (20261231006399): an owner or admin without a site binding converts a site-coded quote or deal (matrix
-- line 80, exec_platform group/system scope, as the quote list already allows); a site-bound role still cannot
-- convert a source outside its sites.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('5c0e0000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.k(n),
    'session_id',pg_temp.k(n+100),'aal','aal2','role','authenticated')::text,true)::text;
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,3) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,3) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,3) n;
insert into public.organizations(id,name,slug) values (pg_temp.k(10),'Synthetic conversion scope','synthetic-conversion-scope');
insert into public.memberships(org_id,user_id,role)
select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum
from generate_series(1,3) n;
insert into public.org_sites values (pg_temp.k(10),'N','North'),(pg_temp.k(10),'S','South');
insert into public.org_branches(org_id,branch_code,name) values
  (pg_temp.k(10),'00001','First branch'),(pg_temp.k(10),'00002','Second branch');
insert into public.clients(id,org_id,name,site_code) values (pg_temp.k(20),pg_temp.k(10),'Synthetic south client','S');
insert into public.quotes(id,org_id,client_id,number)
  select pg_temp.k(n),pg_temp.k(10),pg_temp.k(20),'Q-SOUTH-'||(n-29) from generate_series(30,34) n;
insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang)
  select pg_temp.k(10),pg_temp.k(n),'Synthetic service',1,10000 from generate_series(30,34) n;
update public.quotes set status='sent' where org_id=pg_temp.k(10);
update public.quotes set status='accepted',accepted_by_name='Synthetic buyer' where org_id=pg_temp.k(10);
insert into public.deals(id,org_id,client_id,title,value_satang,stage,currency,site_code,home_branch)
  values (pg_temp.k(40),pg_temp.k(10),pg_temp.k(20),'Synthetic south deal',20000,'won','THB','S','00002'),
         (pg_temp.k(41),pg_temp.k(10),pg_temp.k(20),'Synthetic shared deal',20000,'won','THB','S',null);

set local role authenticated;
select pg_temp.act(1);
select public.update_business_profile(pg_temp.k(10),'Synthetic conversion seller','Synthetic address',null,'not_registered');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),'{accountant}');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,approval_limit_satang)
  values (pg_temp.k(10),pg_temp.k(3),'accountant','{N}','{}',0);
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where user_id=pg_temp.k(3);

select pg_temp.act(1);
select is((select invoice from public.erp_sale_documents where kind='quote' and id=pg_temp.k(30)), '"absent"'::jsonb,
  'confirmed unissued quote');
select is((select longstay from public.erp_sale_documents where kind='deal' and id=pg_temp.k(40)), '"absent"'::jsonb,
  'confirmed unissued contract');
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'quote',pg_temp.k(30),'invoice')$$,
  'an owner without a site binding converts a quote from a site-coded client');
select pg_temp.act(2);
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'deal',pg_temp.k(40),'invoice')$$,
  'an admin without a site binding converts a site-coded deal');
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'deal',pg_temp.k(40),'longstay')$$,'independent deal contract');
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'quote',pg_temp.k(30),'longstay')$$,'independent quote contract');
select is((select count(*)::int from public.erp_sale_documents s
  join public.erp_sale_documents i on (i.org_id,i.kind,i.id)=(s.org_id,'invoice',(s.invoice->>'id')::uuid)
  join public.erp_sale_documents l on (l.org_id,l.kind,l.id)=(s.org_id,'longstay',(s.longstay->>'id')::uuid)
  where s.kind in ('deal','quote') and s.org_id=pg_temp.k(10)
    and i.source=l.source and i.source->>'kind'=s.kind and i.source->>'id'=s.id::text and i.source->>'number'=s.number),2,
  'all four links round trip by tenant and typed id');
select is((select longstay->>'number' from public.erp_sale_documents where kind='deal' and id=pg_temp.k(40)),
  'LS-deal-'||pg_temp.k(40), 'a permitted contract returns the exact stored reference');
select is((select invoice from public.erp_sale_documents where kind='quote' and id=pg_temp.k(31)), '"absent"'::jsonb,
  'another quote for the same client and amount remains unissued');
update public.hospital_longstay_contracts set status='cancelled' where source_deal_id=pg_temp.k(40);
select is((select longstay->>'status' from public.erp_sale_documents where kind='deal' and id=pg_temp.k(40)), 'cancelled',
  'cancelled contract still occupies its original slot');
select lives_ok($$select public.cancel_quote_invoice(pg_temp.k(10),
  (select converted_invoice_id from public.quotes where id=pg_temp.k(30)))$$,'cancel the full invoice draft');
select ok((select invoice is null and related_invoices->0->>'status'='cancelled' and longstay->>'kind'='longstay'
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(30)),
  'reset quote status does not authorize reissue or erase the cancelled reference');
select is(public.erp_convert_sale(pg_temp.k(10),'quote',pg_temp.k(30),'invoice')->>'record_ref',
  (select id::text from public.invoices where source_quote_id=pg_temp.k(30) and status='cancelled'),
  'the consumed full key still returns the cancelled reference');
select is((select count(*)::int from public.invoices where source_quote_id=pg_temp.k(30)),1,'no replacement draft');
select lives_ok($$select public.convert_accepted_quote(pg_temp.k(10),pg_temp.k(31),pg_temp.k(90),null,3000,null)$$,
  'a distinct deposit intent remains valid');
select ok((select status='converted' and invoice='"remaining"'::jsonb and related_invoices->0->>'kind'='invoice' and longstay='"absent"'::jsonb
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(31)),
  'a deposit is a related document, not a completed full conversion');
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'quote',pg_temp.k(31),'invoice')$$,
  'the existing final conversion after a distinct deposit is preserved');
select ok((select invoice->>'kind'='invoice' and related_invoices->0->>'kind'='invoice'
    and invoice->>'id'<>related_invoices->0->>'id'
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(31)),
  'the final invoice is current and the deposit remains separately linked');

-- A shared source stays visible in either branch. Create each contract first.
select set_config('request.headers',jsonb_build_object('x-bbn-branch',pg_temp.k(10)::text||':00002')::text,true) is not null;
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'deal',pg_temp.k(41),'longstay')$$,'deal contract first');
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'quote',pg_temp.k(32),'longstay')$$,'quote contract first');
select is((select count(*)::int from public.erp_sale_documents where id in (pg_temp.k(41),pg_temp.k(32))
  and kind in ('deal','quote') and longstay->>'kind'='longstay' and invoice='"absent"'::jsonb),2,
  'both contracts leave the invoice intent free');
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'deal',pg_temp.k(41),'invoice')$$,'deal invoice second');
select set_config('test.partial',public.convert_accepted_quote(pg_temp.k(10),pg_temp.k(32),pg_temp.k(91),
  (select jsonb_agg(jsonb_build_object('quote_item_id',id,'quantity',0.5)) from public.quote_items where quote_id=pg_temp.k(32)))::text,true) is not null;
select is((select count(*)::int from public.invoices where branch_code='00002'
  and (converted_deal_id=pg_temp.k(41) or id=current_setting('test.partial')::uuid)),2,'both invoices exist in branch two');
select ok((select invoiced_quantity=0.5 and quantity=1 from public.quote_items where quote_id=pg_temp.k(32)),
  'the line really is partially billed');
select ok((select status='converted' and invoice='"remaining"'::jsonb and related_invoices->0->>'id'=current_setting('test.partial')
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(32)),'visible partial permits a distinct final intent');
select set_config('test.hidden',public.convert_accepted_quote(pg_temp.k(10),pg_temp.k(34),pg_temp.k(95),null,1000,null)::text,true) is not null;
select set_config('request.headers',jsonb_build_object('x-bbn-branch',pg_temp.k(10)::text||':00001')::text,true) is not null;
select ok(private.has_module_action(pg_temp.k(10),'finance','create')
  and private.erp_scope_allows(pg_temp.k(10),'{finance}','create','{S}','{}')
  and exists(select from public.clients where id=pg_temp.k(20)), 'viewer can create at source site and read client');
select is((select count(*)::int from public.invoices where converted_deal_id=pg_temp.k(41) or source_quote_id=pg_temp.k(32)),0,
  'branch one cannot read those existing invoices');
select is((select count(*)::int from public.erp_sale_documents where id in (pg_temp.k(41),pg_temp.k(32))
  and kind in ('deal','quote') and invoice is null and related_invoices is null),2,
  'visible sources with invisible targets expose neither a reference nor absence nor remaining intent');
select set_config('test.visible',public.convert_accepted_quote(pg_temp.k(10),pg_temp.k(34),pg_temp.k(96),null,null,1000)::text,true) is not null;
select ok((select invoice is null and jsonb_array_length(related_invoices)=1 and related_invoices->0->>'id'=current_setting('test.visible')
  and position(current_setting('test.hidden') in to_jsonb(d)::text)=0
  from public.erp_sale_documents d where kind='quote' and id=pg_temp.k(34)),
  'even a visible current deposit cannot authorize a final when older history is hidden');
select is((select count(*)::int from public.erp_sale_documents where kind='deal' and id=pg_temp.k(40)),0,
  'a different branch hides the deal');
select ok((select source is null and number='' from public.erp_sale_documents where kind='longstay'
    and id=(select id from public.hospital_longstay_contracts where source_deal_id=pg_temp.k(40))),
  'the visible contract masks its reference and reverse link when the source is hidden');
select set_config('request.headers','{}',true) is not null;
select ok((select invoice='"remaining"'::jsonb and jsonb_array_length(related_invoices)=2
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(34)),'both separately keyed deposits are visible again');
-- Simulate a pre-payload request on this isolated fixture. No policy is changed.
reset role;
update public.quote_conversion_requests set request_payload=null where org_id=pg_temp.k(10) and key=pg_temp.k(95);
set local role authenticated;
select ok((select invoice is null and jsonb_array_length(related_invoices)=2
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(34)),'legacy request with unknown intent stays closed');
select public.issue_invoice(org_id,id,version,pg_temp.k(92)) is not null from public.invoices where id=current_setting('test.partial')::uuid;
select public.submit_customer_payment_claim(pg_temp.k(10),pg_temp.k(20),5000,
  jsonb_build_array(jsonb_build_object('invoice_id',current_setting('test.partial'),'amount_satang',5000)),
  'Synthetic partial payment',pg_temp.k(93)) is not null;
select public.review_payment_claim_with_evidence(pg_temp.k(10),(select id from public.payment_claims where idempotency_key=pg_temp.k(93)),
  5000,'Synthetic evidence',pg_temp.k(94),'verified',(now() at time zone 'Asia/Bangkok')::date,'transfer') is not null;
select ok((select invoice='"remaining"'::jsonb and related_invoices->0->>'status'='paid'
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(32)),'paid partial history still leaves open lines');
select lives_ok($$select public.erp_convert_sale(pg_temp.k(10),'quote',pg_temp.k(32),'invoice')$$,'bill remaining lines');
select ok((select invoice->>'kind'='invoice' and invoice->>'id'<>current_setting('test.partial')
  and related_invoices->0->>'id'=current_setting('test.partial') and related_invoices->0->>'status'='paid'
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(32)),'paid history remains separate after final');
select is((select count(*)::int from public.erp_sale_documents s
  join public.erp_sale_documents i on (i.org_id,i.kind,i.id)=(s.org_id,'invoice',(s.invoice->>'id')::uuid)
  join public.erp_sale_documents l on (l.org_id,l.kind,l.id)=(s.org_id,'longstay',(s.longstay->>'id')::uuid)
  where (s.kind,s.id) in (('deal',pg_temp.k(41)),('quote',pg_temp.k(32)))
    and i.source=l.source and i.source->>'kind'=s.kind and i.source->>'id'=s.id::text),2,
  'contract-first links round trip for both typed sources');
select is(public.erp_convert_sale(pg_temp.k(10),kind,id,t.target)->>'record_ref',
  (case t.target when 'invoice' then invoice else longstay end)->>'id',kind||' replay returns the same '||t.target)
  from public.erp_sale_documents cross join (values ('invoice'),('longstay')) t(target)
  where (kind,id) in (('deal',pg_temp.k(41)),('quote',pg_temp.k(32)));
select is((select count(*)::int from public.invoices where converted_deal_id=pg_temp.k(41) or source_quote_id in (pg_temp.k(31),pg_temp.k(32))),5,
  'only one deal invoice and two finals with one earlier invoice each');
select is((select count(*)::int from public.hospital_longstay_contracts where org_id=pg_temp.k(10)),4,'one contract per converted source');
select public.convert_accepted_quote(pg_temp.k(10),pg_temp.k(33),pg_temp.k(33),null,3000,null) is not null;
select ok((select invoice is null and related_invoices->0->>'kind'='invoice'
  from public.erp_sale_documents where kind='quote' and id=pg_temp.k(33)), 'a deposit using the full key prevents final submission');
select pg_temp.act(3);
select is((select count(*)::int from public.erp_sale_documents where kind in ('deal','longstay')
  or source is not null or invoice is not null or longstay is not null or related_invoices is not null),0,
  'North can read shared quotes but not South links or false absence');
select ok((select active from public.staff_role_bindings where user_id=pg_temp.k(3)),'the accountant holds an active North binding');
select throws_ok($$select public.erp_convert_sale(pg_temp.k(10),'quote',pg_temp.k(31),'invoice')$$,'42501',null,
  'an accountant bound to North cannot convert a South quote');

select * from finish();
rollback;
