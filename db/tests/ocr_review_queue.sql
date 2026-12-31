begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
insert into auth.users(id) values
 ('33710000-0000-4000-8000-000000000001'),('33710000-0000-4000-8000-000000000002'),
 ('33710000-0000-4000-8000-000000000003'),('33710000-0000-4000-8000-000000000004');
insert into public.organizations(id,name,slug) values
 ('33710000-0000-4000-8000-000000000010','Synthetic queue workspace','fake-queue-a'),
 ('33710000-0000-4000-8000-000000000020','Other synthetic workspace','fake-queue-b');
insert into public.memberships(org_id,user_id,role) values
 ('33710000-0000-4000-8000-000000000010','33710000-0000-4000-8000-000000000001','owner'),
 ('33710000-0000-4000-8000-000000000010','33710000-0000-4000-8000-000000000002','member'),
 ('33710000-0000-4000-8000-000000000010','33710000-0000-4000-8000-000000000003','member'),
 ('33710000-0000-4000-8000-000000000020','33710000-0000-4000-8000-000000000004','owner');
select ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.ocr_review_queue'::regclass),'queue forces RLS');
select ok(not has_table_privilege('anon','public.ocr_review_queue','select'),'anonymous cannot read queue');
select is((select count(*)::integer from public.privacy_classification where table_name='ocr_review_queue'),
  (select count(*)::integer from information_schema.columns where table_schema='public' and table_name='ocr_review_queue'),'all queue columns classified');
set local role authenticated;
select set_config('request.jwt.claims','{"sub":"33710000-0000-4000-8000-000000000002","role":"authenticated","aal":"aal1"}',true);
reset role;
select lives_ok($$insert into public.ocr_review_queue(id,org_id,created_by,name,page,source_object,source_size,source_mime,raster_object,raster_size,raster_mime) values (
 '33710000-0000-4000-8000-000000000100','33710000-0000-4000-8000-000000000010','33710000-0000-4000-8000-000000000002','synthetic-'||repeat('x',241)||'.png',
 jsonb_build_object('page',1,'totalPages',1,'fields',jsonb_build_object('vendor','ร้านจำลอง','date',null,'documentNumber',null,'description',null,'subtotalSatang',null,'vatSatang',null,'totalSatang',null),'text','ลายมือจำลองเท่านั้น','model','fake','warnings','[]'::jsonb,'sourceSha256',repeat('a',64),'rasterSha256',repeat('b',64)),
 '33710000-0000-4000-8000-000000000101',20,'image/png','33710000-0000-4000-8000-000000000102',20,'image/png')$$,'server persists synthetic OCR evidence');
set local role authenticated;
select throws_ok($$insert into public.ocr_review_queue(id) values (gen_random_uuid())$$,'42501',null,'direct authenticated raw evidence forgery rejected');
select throws_ok($$update public.ocr_review_queue set draft='{"vendor":"ร้านแก้ไข","date":"","documentNumber":"","description":"","total":"","vat":"","subtotal":"","taxId":"","branch":"","currency":"","wht":""}',status='reviewed',revision=2 where id='33710000-0000-4000-8000-000000000100' and revision=1$$,'42501','Module action permission required','member cannot approve OCR review without documents:approve');
select lives_ok($$update public.ocr_review_queue set draft='{"vendor":"ร้านแก้ไข","date":"","documentNumber":"","description":"","total":"","vat":"","subtotal":"","taxId":"","branch":"","currency":"","wht":""}',status='pending',revision=2 where id='33710000-0000-4000-8000-000000000100' and revision=1$$,'member saves pending draft');
select throws_ok($$update public.ocr_review_queue set draft='{"vendor":"invalid"}',revision=3 where id='33710000-0000-4000-8000-000000000100'$$,'22023','Invalid draft','incomplete shared drafts rejected');
select is((select length(name) from public.ocr_review_queue),255,'existing attachment filename boundary retained');
select is((select page->'fields'->>'vendor' from public.ocr_review_queue),'ร้านจำลอง','raw OCR remains unchanged');
with changed as (update public.ocr_review_queue set revision=2 where id='33710000-0000-4000-8000-000000000100' and revision=1 returning id) select is(count(*)::integer,0,'stale revision cannot overwrite another review') from changed;
select throws_ok($$update public.ocr_review_queue set page='{}' where id='33710000-0000-4000-8000-000000000100'$$,'42501',null,'raw evidence update denied');
select throws_ok($$update public.ocr_review_queue set source_object=gen_random_uuid() where id='33710000-0000-4000-8000-000000000100'$$,'42501',null,'object references immutable');
select throws_ok($$delete from public.ocr_review_queue$$,'42501',null,'authenticated clients cannot bypass pending-file cleanup');
select set_config('request.jwt.claims','{"sub":"33710000-0000-4000-8000-000000000003","role":"authenticated","aal":"aal1"}',true);
select is((select count(*)::integer from public.ocr_review_queue),0,'other member cannot read scan');
with changed as (update public.ocr_review_queue set revision=3 returning id) select is(count(*)::integer,0,'other member cannot edit scan') from changed;
select set_config('request.jwt.claims','{"sub":"33710000-0000-4000-8000-000000000004","role":"authenticated","aal":"aal1"}',true);
select is((select count(*)::integer from public.ocr_review_queue),0,'other workspace cannot read scan');
select set_config('request.jwt.claims','{"sub":"33710000-0000-4000-8000-000000000001","role":"authenticated","aal":"aal1"}',true);
select is((select count(*)::integer from public.ocr_review_queue),1,'finance shares workspace queue');
select lives_ok($$update public.ocr_review_queue set draft='{"vendor":"Finance reviewed","date":"","documentNumber":"","description":"","total":"","vat":"","subtotal":"","taxId":"","branch":"","currency":"","wht":""}',status='reviewed',revision=3 where id='33710000-0000-4000-8000-000000000100' and revision=2$$,'finance marks shared review reviewed');
select lives_ok($$update public.ocr_review_queue set draft='{"vendor":"Finance correction","date":"","documentNumber":"","description":"","total":"","vat":"","subtotal":"","taxId":"","branch":"","currency":"","wht":""}',status='pending',revision=4 where id='33710000-0000-4000-8000-000000000100' and revision=3$$,'finance reopens shared review');
select lives_ok($$update public.ocr_review_queue set status='discarded',revision=5 where id='33710000-0000-4000-8000-000000000100' and revision=4$$,'finance tombstones before cleanup');
select throws_ok($$update public.ocr_review_queue set status='pending',revision=5 where id='33710000-0000-4000-8000-000000000100'$$,'40001','Queue changed or discarded','discarded evidence cannot be restored during cleanup');
select throws_ok($$delete from public.ocr_review_queue$$,'42501',null,'discarded metadata also requires trusted cleanup');
reset role;
select lives_ok($$delete from public.ocr_review_queue where id='33710000-0000-4000-8000-000000000100' and status='discarded'$$,'metadata can be deleted after cleanup');
select is((select count(*)::integer from public.ocr_review_queue where id='33710000-0000-4000-8000-000000000100'),0,'discard removes queue entry');
reset role;
select * from finish();
rollback;
