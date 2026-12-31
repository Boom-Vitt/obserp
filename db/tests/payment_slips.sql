begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.s(n integer) returns uuid language sql immutable as $$
  select ('33900000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.s(1)),(pg_temp.s(2)),(pg_temp.s(3)),(pg_temp.s(4));
insert into public.organizations(id,name,slug) values
  (pg_temp.s(10),'Synthetic slip workspace','synthetic-slips'),
  (pg_temp.s(11),'Foreign synthetic slip workspace','synthetic-slips-foreign');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.s(10),pg_temp.s(1),'owner'),(pg_temp.s(10),pg_temp.s(2),'accountant'),
  (pg_temp.s(10),pg_temp.s(3),'member'),(pg_temp.s(11),pg_temp.s(4),'owner');
insert into public.clients(id,org_id,name) values (pg_temp.s(20),pg_temp.s(10),'Synthetic slip buyer');
select ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.payment_slips'::regclass),'slip reviews force RLS');
select is((select count(*) from public.privacy_classification where table_name='payment_slips'),19::bigint,'every slip column is classified (incl. home_branch, 20261225000000)');
select ok(not has_table_privilege('anon','public.payment_slips','select'),'anonymous cannot read slips');
select ok(not has_table_privilege('authenticated','public.payment_slips','update'),'slip reviews cannot be edited');
select ok(not has_table_privilege('authenticated','public.payment_slips','delete'),'slip fingerprints cannot be deleted');
select ok(not has_function_privilege('anon','public.payment_slip_invoice_suggestions(uuid,bigint)','execute'),'anonymous cannot suggest invoices');
select ok(not has_function_privilege('service_role','public.payment_slip_invoice_suggestions(uuid,bigint)','execute'),'service role has no suggestion bypass');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(1))::text,true);
set local role authenticated;
select public.update_business_profile(pg_temp.s(10),'Synthetic seller','Synthetic address',null,'not_registered');
insert into public.invoices(id,org_id,client_id,number,issue_date)
select pg_temp.s(n),pg_temp.s(10),pg_temp.s(20),'SYNTHETIC-'||n,(now() at time zone 'Asia/Bangkok')::date from generate_series(30,42) n;
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang)
select pg_temp.s(10),pg_temp.s(n),'Synthetic service',10000 from generate_series(30,42) n;
select public.issue_invoice(org_id,id,version,gen_random_uuid()) from public.invoices where org_id=pg_temp.s(10);
insert into public.invoices(id,org_id,client_id,number) values(pg_temp.s(90),pg_temp.s(10),pg_temp.s(20),'SYNTHETIC-DRAFT');
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values(pg_temp.s(10),pg_temp.s(90),'Synthetic draft',11000);
insert into public.invoices(id,org_id,client_id,number) values(pg_temp.s(91),pg_temp.s(10),pg_temp.s(20),'SYNTHETIC-CANCELLED');
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values(pg_temp.s(10),pg_temp.s(91),'Synthetic cancelled draft',12000);
select public.cancel_draft_invoice(pg_temp.s(10),pg_temp.s(91));
select is((select count(*) from public.payment_slip_invoice_suggestions(pg_temp.s(10),10000)),11::bigint,'suggestions are bounded with one extra row to signal more');
select is((select count(*) from public.payment_slip_invoice_suggestions(pg_temp.s(10),11000)),0::bigint,'unissued draft invoice is excluded independently of result limit');
select is((select count(*) from public.payment_slip_invoice_suggestions(pg_temp.s(10),12000)),0::bigint,'cancelled invoice is excluded');
select is((select count(*) from public.payment_slip_invoice_suggestions(pg_temp.s(10),1)),0::bigint,'different amounts are not guessed');
select is((select count(*) from public.payments where org_id=pg_temp.s(10)),0::bigint,'suggestions never create a receipt');
select is((select count(*) from public.journal_entries where org_id=pg_temp.s(10)),0::bigint,'suggestions never post a journal');

select lives_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(1),pg_temp.s(100),repeat('a',64),repeat('b',64),10000,'2026-11-12','FAKE-REF-1')$$,'finance owner saves a review');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(1),pg_temp.s(101),repeat('c',64),repeat('b',64),20000,'2026-11-13','FAKE-REF-2')$$,'23505',null,'same server-hashed raster rejected even with changed source and reviewed fields');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(1),pg_temp.s(102),repeat('c',64),repeat('d',64),10000,'2026-11-12',' fake-ref-1 ')$$,'23505',null,'alternate rendering with same normalized transfer tuple rejected');
select is((select count(*) from public.payment_slips),1::bigint,'duplicate rejection leaves one review');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(2),pg_temp.s(103),repeat('a',64),repeat('d',64),10000,'2026-11-12','FAKE-REF-3')$$,'42501',null,'cannot forge another author');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(11),pg_temp.s(1),pg_temp.s(104),repeat('a',64),repeat('d',64),10000,'2026-11-12','FAKE-REF-3')$$,'42501',null,'cannot insert into a foreign workspace');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(1),pg_temp.s(105),repeat('a',64),repeat('d',64),0,'2026-11-12','FAKE-REF-3')$$,'23514',null,'zero amount rejected by database');

select public.submit_internal_payment_claim(pg_temp.s(10),pg_temp.s(42),4000,'Synthetic partial transfer',pg_temp.s(200));
select public.review_payment_claim_with_evidence(pg_temp.s(10),(select id from public.payment_claims where idempotency_key=pg_temp.s(200)),4000,'Synthetic evidence',pg_temp.s(201),'verified',(now() at time zone 'Asia/Bangkok')::date,'transfer');
select is((select invoice_id from public.payment_slip_invoice_suggestions(pg_temp.s(10),6000)),pg_temp.s(42),'suggestion uses outstanding balance after verified allocation');
select ok(not exists(select 1 from public.payment_slip_invoice_suggestions(pg_temp.s(10),10000) where invoice_id=pg_temp.s(42)),'partially paid invoice is not suggested by its original amount');
select public.submit_internal_payment_claim(pg_temp.s(10),pg_temp.s(41),10000,'Synthetic full transfer',pg_temp.s(202));
select public.review_payment_claim_with_evidence(pg_temp.s(10),(select id from public.payment_claims where idempotency_key=pg_temp.s(202)),10000,'Synthetic evidence',pg_temp.s(203),'verified',(now() at time zone 'Asia/Bangkok')::date,'transfer');
select ok(not exists(select 1 from public.payment_slip_invoice_suggestions(pg_temp.s(10),10000) where invoice_id=pg_temp.s(41)),'fully settled invoice is excluded');
select public.issue_credit_note(pg_temp.s(10),pg_temp.s(40),jsonb_build_array(jsonb_build_object('invoice_item_id',(select id from public.invoice_items where invoice_id=pg_temp.s(40)),'amount_satang',2000)),'Synthetic correction',pg_temp.s(204));
select is((select invoice_id from public.payment_slip_invoice_suggestions(pg_temp.s(10),8000)),pg_temp.s(40),'suggestion uses credit-adjusted outstanding balance');


select ok(exists(select 1 from public.payment_slip_match_groups(pg_temp.s(10),4000) where kind='partial' and outstanding_satang>4000 and applied_satang=4000),'partial transfers use current unpaid balances');
select ok(exists(select 1 from public.payment_slip_match_groups(pg_temp.s(10),16000) where kind='combined' and cardinality(invoice_ids)=2 and outstanding_satang=16000),'combined transfers match two unpaid invoices');
select ok(exists(select 1 from public.payment_slip_match_groups(pg_temp.s(10),26000) where kind='combined' and cardinality(invoice_ids)=3),'combined transfers match three unpaid invoices');
select is((select kind from public.payment_slip_match_groups(pg_temp.s(10),6000) limit 1),'exact','exact current balances rank before partial candidates');
insert into public.clients(id,org_id,name) values(pg_temp.s(21),pg_temp.s(10),'Synthetic other buyer');
insert into public.invoices(id,org_id,client_id,number,issue_date) values(pg_temp.s(93),pg_temp.s(10),pg_temp.s(21),'SYNTHETIC-OTHER',(now() at time zone 'Asia/Bangkok')::date);
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values(pg_temp.s(10),pg_temp.s(93),'Synthetic other service',7000);
select public.issue_invoice(org_id,id,version,gen_random_uuid()) from public.invoices where id=pg_temp.s(93);
select ok(not exists(select 1 from public.payment_slip_match_groups(pg_temp.s(10),13000) where kind='combined'),'combined candidates never mix customers');
select is((select count(*) from public.payment_slip_match_groups(pg_temp.s(10),0)),0::bigint,'invalid transfer amounts return no candidates');
select ok(not has_function_privilege('anon','public.payment_slip_match_groups(uuid,bigint)','execute'),'anonymous cannot access advanced matching');
select ok(not has_table_privilege('authenticated','public.payment_slip_corrections','insert'),'corrections require controlled RPC');
select ok(not has_table_privilege('authenticated','public.payment_slip_corrections','update'),'correction audit cannot be edited');
select ok(not has_table_privilege('authenticated','public.payment_slip_corrections','delete'),'correction audit cannot be deleted');
select is(public.correct_payment_slip(pg_temp.s(10),(select id from public.payment_slips where review_key=pg_temp.s(100)),0,12000,'2026-11-13','FAKE-CORRECTED','Synthetic reading correction'),1,'first correction appends revision one');
select is((select reference from public.payment_slips where review_key=pg_temp.s(100)),'FAKE-REF-1','original review is preserved');
select is((select reference from public.payment_slip_current where id=(select id from public.payment_slips where review_key=pg_temp.s(100))),'FAKE-CORRECTED','latest review uses corrected fields');
select throws_ok($$select public.correct_payment_slip(pg_temp.s(10),(select id from public.payment_slips where review_key=pg_temp.s(100)),0,13000,'2026-11-13','FAKE-STALE','Synthetic stale correction')$$,'40001',null,'stale revision rejected');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(1),pg_temp.s(109),repeat('a',64),repeat('f',64),12000,'2026-11-13',' fake-corrected ')$$,'23505',null,'corrected identity also rejects another raster');
select is(public.correct_payment_slip(pg_temp.s(10),(select id from public.payment_slips where review_key=pg_temp.s(100)),1,12500,'2026-11-14','FAKE-CORRECTED-2','Synthetic second correction'),2,'second correction is append-only');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(1),pg_temp.s(110),repeat('a',64),repeat('f',64),12000,'2026-11-13','FAKE-CORRECTED')$$,'23505',null,'older corrected identities remain reserved');
select is((select count(*) from public.payment_slip_corrections),2::bigint,'all correction history remains visible to finance');
select throws_ok($$select public.correct_payment_slip(pg_temp.s(11),(select id from public.payment_slips where review_key=pg_temp.s(100)),0,10000,'2026-11-12','FAKE-REF-1','Synthetic foreign attempt')$$,'42501',null,'correction rejects foreign workspace');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(2))::text,true);
select is((select count(*) from public.payment_slips),1::bigint,'accountant can review workspace slips');
select lives_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(2),pg_temp.s(106),repeat('a',64),repeat('e',64),10000,'2026-11-12','FAKE-REF-3')$$,'accountant can save a slip');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(3))::text,true);
select is((select count(*) from public.payment_slip_corrections),0::bigint,'ordinary member cannot read correction history');
select is((select count(*) from public.payment_slip_current),0::bigint,'current review view preserves RLS');
select is((select count(*) from public.payment_slip_match_groups(pg_temp.s(10),4000)),0::bigint,'ordinary member cannot read advanced matches');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(3),pg_temp.s(111),repeat('a',64),repeat('f',64),12000,'2026-11-13','FAKE-CORRECTED')$$,'42501',null,'unauthorized duplicate probe reveals no identity');
select throws_ok($$select public.correct_payment_slip(pg_temp.s(10),pg_temp.s(999),0,10000,'2026-11-12','FAKE-REF-1','Synthetic unauthorized attempt')$$,'42501',null,'ordinary member cannot correct any review');
select is((select count(*) from public.payment_slips),0::bigint,'ordinary member cannot read slips');
select is((select count(*) from public.payment_slip_invoice_suggestions(pg_temp.s(10),10000)),0::bigint,'ordinary member cannot read suggestions');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(3),pg_temp.s(107),repeat('a',64),repeat('f',64),10000,'2026-11-12','FAKE-REF-4')$$,'42501',null,'ordinary member cannot save slips');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(4))::text,true);
select is((select count(*) from public.payment_slips),0::bigint,'foreign owner cannot read slips');
select is((select count(*) from public.payment_slip_invoice_suggestions(pg_temp.s(10),10000)),0::bigint,'foreign owner cannot read invoice suggestions');
select lives_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(11),pg_temp.s(4),pg_temp.s(108),repeat('a',64),repeat('b',64),10000,'2026-11-12','FAKE-REF-1')$$,'duplicate fingerprints are isolated by workspace');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','unknown','sub',pg_temp.s(1))::text,true);
select is((select count(*) from public.payment_slips),0::bigint,'unknown assurance cannot read slips');
select is((select count(*) from public.payment_slip_invoice_suggestions(pg_temp.s(10),10000)),0::bigint,'unknown assurance cannot read invoice suggestions');
reset role;
select is((select count(*) from public.payments where org_id=pg_temp.s(10)),2::bigint,'saving slips did not add to the explicit test receipts');
select is((select count(*) from public.payment_allocations where org_id=pg_temp.s(10)),2::bigint,'saving slips did not create allocations');
select is((select count(*) from public.journal_entries where org_id=pg_temp.s(10)),0::bigint,'saving slips never posts journals');
delete from public.user_roles where org_id=pg_temp.s(10) and user_id=pg_temp.s(1);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.s(10),pg_temp.s(1),'sales');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(1))::text,true);
set local role authenticated;
select is((select count(*) from public.payment_slip_corrections),0::bigint,'privileged base role without finance module cannot read corrections');
select is((select count(*) from public.payment_slip_match_groups(pg_temp.s(10),4000)),0::bigint,'privileged base role cannot bypass match module gate');
select throws_ok($$select public.correct_payment_slip(pg_temp.s(10),pg_temp.s(999),0,10000,'2026-11-12','FAKE-REF-1','Synthetic missing-module attempt')$$,'42501',null,'definer correction command enforces finance module');
select throws_ok($$insert into public.payment_slips(org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values(pg_temp.s(10),pg_temp.s(1),pg_temp.s(112),repeat('a',64),repeat('f',64),12000,'2026-11-13','FAKE-CORRECTED')$$,'42501',null,'missing finance module cannot probe duplicate identities');
reset role;
select * from finish();
rollback;
