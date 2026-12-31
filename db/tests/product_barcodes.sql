begin;
create extension if not exists pgtap with schema extensions;
select plan(17);
select is((select classification||':'||protection||':'||review_required::text
  from public.privacy_classification where table_name='products' and column_name='barcode'),
  'internal:unverified:true','barcode column has a conservative classification pending review');

insert into auth.users(id) values
  ('b3080000-0000-4000-8000-000000000001'),
  ('b3080000-0000-4000-8000-000000000002');
insert into public.organizations(id,name,slug) values
  ('b3080000-0000-4000-8000-000000000010','Synthetic barcode workspace','synthetic-barcode-308'),
  ('b3080000-0000-4000-8000-000000000011','Other barcode workspace','synthetic-barcode-other-308');
insert into public.memberships(org_id,user_id,role) values
  ('b3080000-0000-4000-8000-000000000010','b3080000-0000-4000-8000-000000000001','owner'),
  ('b3080000-0000-4000-8000-000000000010','b3080000-0000-4000-8000-000000000002','member');
insert into public.products(id,org_id,name,barcode) values
  ('b3080000-0000-4000-8000-000000000020','b3080000-0000-4000-8000-000000000010','Synthetic stock','0012345678905'),
  ('b3080000-0000-4000-8000-000000000021','b3080000-0000-4000-8000-000000000011','Other stock','0012345678905');

select is((select count(*)::int from public.products where barcode='0012345678905'),2,'same code allowed across workspaces');
select throws_ok($$insert into public.products(org_id,name,barcode) values ('b3080000-0000-4000-8000-000000000010','Duplicate','0012345678905')$$,'23505',null,'duplicate code rejected within workspace');
update public.products set active=false where id='b3080000-0000-4000-8000-000000000020';
select throws_ok($$insert into public.products(org_id,name,barcode) values ('b3080000-0000-4000-8000-000000000010','Reused','0012345678905')$$,'23505',null,'archived codes remain reserved');
select lives_ok($$insert into public.products(org_id,name) values ('b3080000-0000-4000-8000-000000000010','No code one'),('b3080000-0000-4000-8000-000000000010','No code two')$$,'multiple unassigned codes allowed');
select throws_ok($$update public.products set barcode='' where id='b3080000-0000-4000-8000-000000000020'$$,'23514',null,'empty code rejected');
select throws_ok($$update public.products set barcode=' padded ' where id='b3080000-0000-4000-8000-000000000020'$$,'23514',null,'padded code rejected');
select throws_ok($$update public.products set barcode=E'bad\ncode' where id='b3080000-0000-4000-8000-000000000020'$$,'23514',null,'embedded control character rejected');
select throws_ok($$update public.products set barcode=repeat('A',201) where id='b3080000-0000-4000-8000-000000000020'$$,'23514',null,'oversized code rejected');
select lives_ok($$update public.products set barcode='FAKE-Code128-01' where id='b3080000-0000-4000-8000-000000000020'$$,'Code128 payload accepted');
select lives_ok($$update public.products set barcode='urn:stock:FAKE-01' where id='b3080000-0000-4000-8000-000000000020'$$,'QR text accepted');

select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"b3080000-0000-4000-8000-000000000001"}',true);
set local role authenticated;
select is((select barcode from public.products where id='b3080000-0000-4000-8000-000000000020'),'urn:stock:FAKE-01','owner can read own barcode');
select lives_ok($$update public.products set barcode='OWNER-FAKE-01' where id='b3080000-0000-4000-8000-000000000020'$$,'owner can update own barcode');
select is((select count(*)::int from public.products where barcode='0012345678905'),0,'other-workspace barcode hidden by RLS');
with changed as (update public.products set barcode='FORGED' where id='b3080000-0000-4000-8000-000000000021' returning id)
select is((select count(*)::int from changed),0,'owner cannot change another-workspace barcode');
select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"b3080000-0000-4000-8000-000000000002"}',true);
with changed as (update public.products set barcode='FORGED' where id='b3080000-0000-4000-8000-000000000020' returning id)
select is((select count(*)::int from changed),0,'member cannot change barcode');
reset role;
set local role anon;
select throws_ok($$select barcode from public.products$$,'42501',null,'anonymous barcode access denied');
reset role;
select * from finish();
rollback;
