begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
grant usage on schema extensions to bbn_audit_reader;

create function pg_temp.ocr_id(n integer) returns uuid language sql immutable as $$
  select ('a0c00000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.ocr_id(1),'ocr-owner@example.invalid',now()),
  (pg_temp.ocr_id(2),'ocr-accountant@example.invalid',now()),
  (pg_temp.ocr_id(3),'ocr-member@example.invalid',now()),
  (pg_temp.ocr_id(4),'ocr-outsider@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.ocr_id(10),'Synthetic OCR workspace','synthetic-ocr-a'),
  (pg_temp.ocr_id(20),'Other synthetic OCR workspace','synthetic-ocr-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ocr_id(10),pg_temp.ocr_id(1),'owner'),
  (pg_temp.ocr_id(10),pg_temp.ocr_id(2),'accountant'),
  (pg_temp.ocr_id(10),pg_temp.ocr_id(3),'member'),
  (pg_temp.ocr_id(20),pg_temp.ocr_id(4),'owner');
insert into public.expense_claims(id,org_id,number,employee,title) values
  (pg_temp.ocr_id(30),pg_temp.ocr_id(10),'OCR-EXP-A',pg_temp.ocr_id(1),'Synthetic OCR review'),
  (pg_temp.ocr_id(31),pg_temp.ocr_id(10),'OCR-EXP-MEMBER',pg_temp.ocr_id(3),'Member synthetic OCR review'),
  (pg_temp.ocr_id(40),pg_temp.ocr_id(20),'OCR-EXP-B',pg_temp.ocr_id(4),'Other synthetic OCR review');
insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at,decided_by,decided_at) values
  (pg_temp.ocr_id(32),pg_temp.ocr_id(10),'OCR-EXP-MEMBER-APPROVED',pg_temp.ocr_id(3),'Previously approved synthetic claim','approved',now(),pg_temp.ocr_id(1),now());
insert into public.costs(id,org_id,category,amount_satang,incurred_on) values
  (pg_temp.ocr_id(50),pg_temp.ocr_id(10),'other',107000,'2026-11-11'),
  (pg_temp.ocr_id(60),pg_temp.ocr_id(20),'other',107000,'2026-11-11');

create function pg_temp.ocr_doc() returns jsonb language sql as $$
  select jsonb_build_object(
    'id',pg_temp.ocr_id(100),'record_type','expense_claim','record_id',pg_temp.ocr_id(30),'attachment_id',pg_temp.ocr_id(101),'raster_attachment_id',pg_temp.ocr_id(103),
    'page',1,'total_pages',1,'source_sha256',repeat('a',64),'raster_sha256',repeat('b',64),
    'original_fields',jsonb_build_object('vendor','obserp','date','2026-11-11','taxId','0105551234562','subtotalSatang',100000,'vatSatang',7000,'totalSatang',107000,'currency','THB'),
    'confirmed_fields',jsonb_build_object('vendor','obserp','date','2026-11-11','taxId','0105551234562','subtotalSatang',100000,'vatSatang',7000,'totalSatang',107000,'currency','THB'),
    'field_meta',jsonb_build_object('totalSatang',jsonb_build_object('confidence',0.75,'source','standard')),
    'model','local-vision','warnings','[]'::jsonb,'review_key',pg_temp.ocr_id(102));
$$;
create function pg_temp.ocr_attachment() returns jsonb language sql as $$
  select jsonb_build_object('id',pg_temp.ocr_id(101),
    'path',pg_temp.ocr_id(10)||'/expense_claim/'||pg_temp.ocr_id(30)||'/'||pg_temp.ocr_id(101),
    'filename','synthetic.png','size',1024,'content_type','image/png',
    'raster',jsonb_build_object('id',pg_temp.ocr_id(103),
      'path',pg_temp.ocr_id(10)||'/expense_claim/'||pg_temp.ocr_id(30)||'/'||pg_temp.ocr_id(103),
      'filename','synthetic-page.png','size',1024,'content_type','image/png'));
$$;
create function pg_temp.member_ocr_doc(target_id uuid default pg_temp.ocr_id(31)) returns jsonb language sql as $$
  select pg_temp.ocr_doc()||jsonb_build_object('id',pg_temp.ocr_id(200),'record_id',target_id,
    'attachment_id',pg_temp.ocr_id(201),'raster_attachment_id',pg_temp.ocr_id(203),'review_key',pg_temp.ocr_id(202));
$$;
create function pg_temp.member_ocr_attachment(target_id uuid default pg_temp.ocr_id(31)) returns jsonb language sql as $$
  select pg_temp.ocr_attachment()||jsonb_build_object('id',pg_temp.ocr_id(201),
    'path',pg_temp.ocr_id(10)||'/expense_claim/'||target_id||'/'||pg_temp.ocr_id(201),
    'raster',jsonb_build_object('id',pg_temp.ocr_id(203),
      'path',pg_temp.ocr_id(10)||'/expense_claim/'||target_id||'/'||pg_temp.ocr_id(203),
      'filename','synthetic-member-page.png','size',1024,'content_type','image/png'));
$$;
create function pg_temp.ocr_finding(fingerprint text default repeat('c',64)) returns jsonb language sql as $$
  select jsonb_build_array(jsonb_build_object('key','synthetic-amount-check','kind','amount_mismatch','severity','high',
    'document_id',pg_temp.ocr_id(100),'counterpart_type','cost','counterpart_id',pg_temp.ocr_id(50),
    'evidence',jsonb_build_object('expectedSatang',107000,'actualSatang',108000),'fingerprint',fingerprint));
$$;

select ok((select bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in ('public.ocr_documents'::regclass,'public.audit_crosschecks'::regclass)),'both tables enable and force RLS');
select ok(private.valid_ocr_fields(jsonb_build_object('branch',repeat('ก',100)),true),'review accepts a branch of one hundred characters');
select ok(not private.valid_ocr_fields(jsonb_build_object('branch',repeat('ก',101)),true),'review rejects an oversized branch');
select ok(private.valid_ocr_fields(jsonb_build_object('vendor',repeat('ก',200)),true),'review accepts the vendor text limit');
select ok(not private.valid_ocr_fields(jsonb_build_object('vendor',repeat('ก',201)),true),'review rejects an oversized vendor');
select ok(private.valid_ocr_fields(jsonb_build_object('documentNumber',repeat('A',200)),true),'review accepts the document number limit');
select ok(not private.valid_ocr_fields(jsonb_build_object('documentNumber',repeat('A',201)),true),'review rejects an oversized document number');
select ok(private.valid_ocr_fields(jsonb_build_object('description',repeat('ก',1000)),true),'review accepts the description text limit');
select ok(not private.valid_ocr_fields(jsonb_build_object('description',repeat('ก',1001)),true),'review rejects an oversized description');
select ok(private.valid_ocr_fields('{"lineItems":[{"description":"สินค้า","quantity":1.5,"unitPriceSatang":10000,"totalSatang":15000}]}'::jsonb,true),'normalized line item allows positive quantity and integer satang');
select ok(private.valid_ocr_fields('{"lineItems":[{"description":"สินค้า","quantity":null,"unitPriceSatang":null,"totalSatang":null}]}'::jsonb,false),'unknown line item numbers remain null');
select ok(not private.valid_ocr_fields('{"lineItems":[{"description":"สินค้า","quantity":-1,"unitPriceSatang":10000,"totalSatang":15000}]}'::jsonb,true),'negative quantity rejected');
select ok(not private.valid_ocr_fields('{"lineItems":[{"description":"สินค้า","quantity":1000000001,"unitPriceSatang":10000,"totalSatang":15000}]}'::jsonb,true),'over-limit quantity rejected');
select ok(not private.valid_ocr_fields('{"lineItems":[{"description":"สินค้า","quantity":1,"unitPriceSatang":1.5,"totalSatang":1.5}]}'::jsonb,true),'fractional line satang rejected');
select ok(not private.valid_ocr_fields('{"lineItems":[{"description":"สินค้า","quantity":1,"unitPriceSatang":9007199254740992,"totalSatang":null}]}'::jsonb,true),'unsafe line money rejected');
select ok(not private.valid_ocr_fields('{"lineItems":[{"description":"","quantity":1,"unitPriceSatang":0,"totalSatang":0}]}'::jsonb,true),'empty item description rejected');
select ok(not private.valid_ocr_fields('{"lineItems":[{"description":"สินค้า","quantity":1,"unitPriceSatang":0,"totalSatang":0,"extra":true}]}'::jsonb,true),'unrecognized line item fields rejected');

select ok(not has_table_privilege('authenticated','public.ocr_documents','INSERT,UPDATE,DELETE'),'human sessions cannot directly mutate OCR provenance');
select ok(not has_table_privilege('authenticated','public.audit_crosschecks','INSERT,UPDATE,DELETE'),'human sessions cannot directly mutate worklist rows');
select ok(not has_function_privilege('anon','public.confirm_ocr_document(uuid,jsonb,jsonb)','EXECUTE'),'anonymous users cannot confirm OCR');
select ok(not has_function_privilege('service_role','public.confirm_ocr_document(uuid,jsonb,jsonb)','EXECUTE'),'service identity cannot invoke human confirmation');
select ok(not has_function_privilege('bbn_audit_reader','public.confirm_ocr_document(uuid,jsonb,jsonb)','EXECUTE'),'API reader cannot confirm OCR');
select ok(not has_function_privilege('bbn_audit_reader','public.audit_ocr_attachment(uuid,uuid)','EXECUTE'),'API reader needs separate administrator provisioning for original attachment access');
select ok(not has_function_privilege('bbn_audit_reader','public.save_audit_crosschecks(uuid,jsonb)','EXECUTE'),'API reader cannot persist findings');
select ok(not has_function_privilege('bbn_audit_reader','public.update_audit_crosscheck(uuid,uuid,text,text,uuid,text)','EXECUTE'),'API reader cannot resolve findings');
select ok(not has_table_privilege('bbn_audit_reader','public.audit_crosschecks','INSERT,UPDATE,DELETE'),'API reader cannot directly mutate findings');
select ok((select not rolcanlogin and not rolsuper and not rolcreatedb and not rolcreaterole and not rolreplication and not rolbypassrls and not rolinherit from pg_roles where rolname='bbn_audit_reader'),'reader role cannot log in, bypass RLS, inherit or administer');
select is((select count(*) from pg_auth_members m join pg_roles r on r.oid=m.member where r.rolname='bbn_audit_reader'),0::bigint,'reader role inherits no other roles');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.ocr_id(3),'aal','aal1')::text,true);
set local role authenticated;
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),pg_temp.ocr_attachment())$$,'P0001','Own draft expense claim required for OCR confirmation','member cannot confirm evidence on another claimant record');
select throws_ok($$select public.save_audit_crosschecks(pg_temp.ocr_id(10),pg_temp.ocr_finding())$$,'P0001','Accounting workspace membership required','member cannot persist accounting findings');
reset role;

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.ocr_id(1),'aal','aal1')::text,true);
set local role authenticated;
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('record_id',pg_temp.ocr_id(40)),pg_temp.ocr_attachment())$$,'P0001','OCR target unavailable','foreign target is refused');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),pg_temp.ocr_attachment()||jsonb_build_object('size',10485761))$$,'P0001','Invalid OCR attachment','oversized retained file is refused');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),pg_temp.ocr_attachment()||jsonb_build_object('path','foreign/path'))$$,'P0001','Invalid OCR attachment','metadata path must match tenant record and file');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('source_sha256','invalid'),pg_temp.ocr_attachment())$$,'P0001','Invalid OCR confirmation','invalid source hash refused');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('page',13,'total_pages',13),pg_temp.ocr_attachment())$$,'P0001','Invalid OCR confirmation','page limit enforced');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('confirmed_fields',jsonb_build_object('totalSatang',1.5)),pg_temp.ocr_attachment())$$,'P0001','Invalid OCR confirmation','fractional satang refused');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('confirmed_fields',jsonb_build_object('date','2026-02-31')),pg_temp.ocr_attachment())$$,'P0001','Invalid OCR confirmation','invalid calendar date refused');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('confirmed_fields',jsonb_build_object('taxId','123')),pg_temp.ocr_attachment())$$,'P0001','Invalid OCR confirmation','confirmed tax identifier needs thirteen digits');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('field_meta',jsonb_build_object('totalSatang',jsonb_build_object('confidence',1.1,'source','standard'))),pg_temp.ocr_attachment())$$,'P0001','Invalid OCR field confidence','invalid confidence score refused');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),jsonb_set(pg_temp.ocr_attachment(),'{raster,size}','3145729'::jsonb))$$,'P0001','Invalid OCR raster attachment','raster has a three MiB size limit');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),jsonb_set(pg_temp.ocr_attachment(),'{raster,id}',to_jsonb(pg_temp.ocr_id(101))))$$,'P0001','Invalid OCR raster attachment','raster metadata must match its separate identity');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),pg_temp.ocr_attachment()-'raster')$$,'P0001','Invalid OCR raster attachment','exact engine raster retention is required');
select is((select count(*) from public.record_attachments where org_id=pg_temp.ocr_id(10)),0::bigint,'invalid confirmations leave no attachment metadata');
select is(public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),pg_temp.ocr_attachment()),pg_temp.ocr_id(100),'owner confirms OCR evidence');
select is(public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),pg_temp.ocr_attachment()),pg_temp.ocr_id(100),'retry returns same confirmation');
select is((select count(*) from public.ocr_documents where org_id=pg_temp.ocr_id(10)),1::bigint,'retry retains one evidence row');
select is((select count(*) from public.record_attachments where org_id=pg_temp.ocr_id(10)),2::bigint,'retry retains original and raster attachments');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc()||jsonb_build_object('confirmed_fields',jsonb_build_object('totalSatang',108000)),pg_temp.ocr_attachment())$$,'P0001','OCR review key was already used for different evidence','review key cannot replace original confirmation');
select is((select original_fields->>'totalSatang' from public.ocr_documents where id=pg_temp.ocr_id(100)),'107000','original OCR value retained');
select is((select status::text from public.expense_claims where id=pg_temp.ocr_id(30)),'draft','OCR confirmation does not approve or post the expense');
select throws_ok($$update public.ocr_documents set model='changed'$$,'42501',null,'provenance cannot be edited');
select throws_ok($$delete from public.ocr_documents$$,'42501',null,'provenance cannot be deleted');
select throws_ok($$select public.save_audit_crosschecks(pg_temp.ocr_id(10),jsonb_set(pg_temp.ocr_finding(),'{0,counterpart_id}',to_jsonb(pg_temp.ocr_id(60))))$$,'P0001','Audit counterpart unavailable','foreign counterpart is refused');
select throws_ok($$select public.save_audit_crosschecks(pg_temp.ocr_id(10),pg_temp.ocr_finding()||pg_temp.ocr_finding())$$,'P0001','Duplicate audit crosscheck key','one batch cannot contain duplicate finding keys');
select is(public.save_audit_crosschecks(pg_temp.ocr_id(10),pg_temp.ocr_finding()),1,'persist deterministic finding');
select is(public.save_audit_crosschecks(pg_temp.ocr_id(10),pg_temp.ocr_finding()),1,'repeated batch is idempotent');
select is((select count(*) from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),1::bigint,'repeated batch retains one finding');
reset role;

insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by) values
  (pg_temp.ocr_id(301),pg_temp.ocr_id(10),'expense_claim',pg_temp.ocr_id(30),pg_temp.ocr_id(10)||'/expense_claim/'||pg_temp.ocr_id(30)||'/'||pg_temp.ocr_id(301),'unrelated.png',10,'image/png',pg_temp.ocr_id(1)),
  (pg_temp.ocr_id(401),pg_temp.ocr_id(20),'expense_claim',pg_temp.ocr_id(40),pg_temp.ocr_id(20)||'/expense_claim/'||pg_temp.ocr_id(40)||'/'||pg_temp.ocr_id(401),'foreign.png',10,'image/png',pg_temp.ocr_id(4));
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.ocr_id(2),'aal','aal1')::text,true);
set local role authenticated;
select is((select count(*) from public.ocr_documents where org_id=pg_temp.ocr_id(10)),1::bigint,'accountant reads accounting evidence');
select is((select count(*) from public.record_attachments where id=pg_temp.ocr_id(101)),0::bigint,'ordinary expense attachment read remains claimant-private for accountant');
select is((select count(*) from public.audit_ocr_attachment(pg_temp.ocr_id(10),pg_temp.ocr_id(101))),1::bigint,'accountant can retrieve metadata for an OCR-linked original on another claim');
select is((select count(*) from public.audit_ocr_attachment(pg_temp.ocr_id(10),pg_temp.ocr_id(103))),1::bigint,'accountant can retrieve metadata for the exact engine raster');
select is((select count(*) from public.audit_ocr_attachment(pg_temp.ocr_id(10),pg_temp.ocr_id(301))),0::bigint,'narrow OCR retrieval does not expose other attachments on the same claim');
select is((select count(*) from public.audit_ocr_attachment(pg_temp.ocr_id(10),pg_temp.ocr_id(401))),0::bigint,'narrow OCR retrieval excludes foreign metadata');
select throws_ok($$select * from public.audit_ocr_attachment(pg_temp.ocr_id(20),pg_temp.ocr_id(401))$$,'P0001','Accounting workspace membership required','accountant cannot retrieve metadata for a foreign workspace');

select is((select count(*) from public.audit_crosscheck_assignees(pg_temp.ocr_id(10))),2::bigint,'assignment choices include owner/accountant and exclude member');
select throws_ok($$select public.update_audit_crosscheck(pg_temp.ocr_id(10),(select id from public.audit_crosschecks limit 1),'resolved','',null,repeat('c',64))$$,'P0001','Choose a status and enter a resolution note','resolution requires a note');
select throws_ok($$select public.update_audit_crosscheck(pg_temp.ocr_id(10),(select id from public.audit_crosschecks limit 1),'open','',pg_temp.ocr_id(4),repeat('c',64))$$,'P0001','Choose an accounting member from this workspace','foreign assignee refused');
select throws_ok($$select public.update_audit_crosscheck(pg_temp.ocr_id(10),(select id from public.audit_crosschecks limit 1),'open','',pg_temp.ocr_id(3),repeat('c',64))$$,'P0001','Choose an accounting member from this workspace','nonaccounting assignee refused');
select lives_ok($$select public.update_audit_crosscheck(pg_temp.ocr_id(10),(select id from public.audit_crosschecks limit 1),'resolved','Checked against the original',pg_temp.ocr_id(2),repeat('c',64))$$,'accountant resolves with a note and assignment');
select is((select status from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),'resolved','accountant resolution persisted');
select is(public.save_audit_crosschecks(pg_temp.ocr_id(10),pg_temp.ocr_finding()),1,'unchanged finding can be refreshed');
select is((select status from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),'resolved','unchanged evidence preserves resolution');
select is((select note from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),'Checked against the original','unchanged evidence preserves note');
select is(public.save_audit_crosschecks(pg_temp.ocr_id(10),jsonb_set(pg_temp.ocr_finding(),'{0,evidence,actualSatang}','108001'::jsonb)),1,'changed evidence accepted even if caller reuses a fingerprint');
select is((select status from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),'open','actual evidence change reopens despite a forged unchanged fingerprint');
select lives_ok($$select public.update_audit_crosscheck(pg_temp.ocr_id(10),(select id from public.audit_crosschecks limit 1),'resolved','Checked updated evidence',pg_temp.ocr_id(2),repeat('c',64))$$,'updated evidence can be reviewed');
select is(public.save_audit_crosschecks(pg_temp.ocr_id(10),'[]'::jsonb),0,'empty complete scan succeeds');
select is((select is_current from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),false,'finding absent from latest run is marked historical');
select is((select status from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),'resolved','absence preserves human resolution');

select is(public.save_audit_crosschecks(pg_temp.ocr_id(10),pg_temp.ocr_finding(repeat('d',64))),1,'changed evidence can be refreshed');
select is((select status from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),'open','changed evidence reopens finding');
select is((select is_current from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),true,'reappearing finding is current');
select throws_ok($$select public.update_audit_crosscheck(pg_temp.ocr_id(10),(select id from public.audit_crosschecks limit 1),'resolved','Stale review',null,repeat('c',64))$$,'P0001','Audit finding changed; reload before review','review cannot close a changed finding using a stale fingerprint');

select is((select note from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),'','changed evidence clears obsolete resolution note');
select is((select assigned_to from public.audit_crosschecks where org_id=pg_temp.ocr_id(10)),pg_temp.ocr_id(2),'reopened finding retains assignment');
reset role;

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.ocr_id(3),'aal','aal1')::text,true);
set local role authenticated;
select is((select count(*) from public.ocr_documents),0::bigint,'plain member cannot read OCR accounting evidence');
select throws_ok($$select * from public.audit_ocr_attachment(pg_temp.ocr_id(10),pg_temp.ocr_id(101))$$,'P0001','Accounting workspace membership required','member cannot use the accounting attachment RPC');
select is((select count(*) from public.audit_crosschecks),0::bigint,'plain member cannot read audit worklist');
select throws_ok($$select * from public.audit_crosscheck_assignees(pg_temp.ocr_id(10))$$,'P0001','Accounting workspace membership required','member cannot read accounting assignment choices');
select throws_ok($$select public.update_audit_crosscheck(pg_temp.ocr_id(10),pg_temp.ocr_id(999),'resolved','Checked',null,repeat('c',64))$$,'P0001','Accounting workspace membership required','member cannot resolve a finding');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.member_ocr_doc(pg_temp.ocr_id(32)),pg_temp.member_ocr_attachment(pg_temp.ocr_id(32)))$$,'P0001','Own draft expense claim required for OCR confirmation','member cannot confirm against an approved own claim');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.member_ocr_doc(pg_temp.ocr_id(40)),pg_temp.member_ocr_attachment(pg_temp.ocr_id(40)))$$,'P0001','Own draft expense claim required for OCR confirmation','member cannot confirm against a foreign claim');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.member_ocr_doc()||jsonb_build_object('record_type','purchase_order'),pg_temp.member_ocr_attachment())$$,'P0001','Own draft expense claim required for OCR confirmation','member cannot confirm purchase documents');
select is(public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.member_ocr_doc(),pg_temp.member_ocr_attachment()),pg_temp.ocr_id(200),'member can retain OCR evidence for an own draft claim');
select is((select count(*) from public.ocr_documents),1::bigint,'member sees only own claim evidence');
select is((select count(*) from public.ocr_documents where id=pg_temp.ocr_id(100)),0::bigint,'member cannot read another claimant OCR evidence');
select is((select status::text from public.expense_claims where id=pg_temp.ocr_id(31)),'draft','member OCR review leaves claim unapproved');
select is((select count(*) from public.costs where expense_claim_id=pg_temp.ocr_id(31)),0::bigint,'member OCR confirmation creates no accounting costs');

reset role;
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.ocr_id(4),'aal','aal1')::text,true);
set local role authenticated;
select is((select count(*) from public.ocr_documents),0::bigint,'foreign owner cannot read OCR evidence');
select is((select count(*) from public.audit_crosschecks),0::bigint,'foreign owner cannot read audit worklist');
select throws_ok($$select public.save_audit_crosschecks(pg_temp.ocr_id(10),pg_temp.ocr_finding())$$,'P0001','Accounting workspace membership required','foreign owner cannot mutate findings');
reset role;

-- The non-superuser test connection may only SET ROLE to a role it belongs to; the grant rolls back with the test.
grant bbn_audit_reader to current_user;
select set_config('request.jwt.claims',jsonb_build_object('role','bbn_audit_reader','sub',pg_temp.ocr_id(1),'aal','aal1')::text,true);
set local role bbn_audit_reader;
select is((select count(*) from public.ocr_documents),2::bigint,'read identity sees only actor finance workspace');
select throws_ok($$select public.confirm_ocr_document(pg_temp.ocr_id(10),pg_temp.ocr_doc(),pg_temp.ocr_attachment())$$,'42501',null,'API reader cannot call mutation command');
select throws_ok($$delete from public.audit_crosschecks$$,'42501',null,'API reader cannot delete worklist');
reset role;
select set_config('request.jwt.claims',jsonb_build_object('role','bbn_audit_reader','sub',pg_temp.ocr_id(4),'aal','aal1')::text,true);
set local role bbn_audit_reader;
select is((select count(*) from public.ocr_documents),0::bigint,'read identity respects foreign organization RLS');
reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.ocr_id(10) and actor_id=pg_temp.ocr_id(1) and action='ocr_confirmed'),1::bigint,'idempotent confirmation appends one audit entry');
select * from finish();
rollback;
