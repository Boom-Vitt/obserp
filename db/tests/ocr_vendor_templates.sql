begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
insert into auth.users(id) values
  ('33700000-0000-4000-8000-000000000001'),
  ('33700000-0000-4000-8000-000000000002'),
  ('33700000-0000-4000-8000-000000000003');
insert into public.organizations(id,name,slug) values
  ('33700000-0000-4000-8000-000000000010','Synthetic template workspace','fake-ocr-template-a'),
  ('33700000-0000-4000-8000-000000000020','Other synthetic workspace','fake-ocr-template-b');
insert into public.memberships(org_id,user_id,role) values
  ('33700000-0000-4000-8000-000000000010','33700000-0000-4000-8000-000000000001','owner'),
  ('33700000-0000-4000-8000-000000000010','33700000-0000-4000-8000-000000000002','member'),
  ('33700000-0000-4000-8000-000000000020','33700000-0000-4000-8000-000000000003','owner');
select ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.ocr_vendor_templates'::regclass),'vendor templates force RLS');
select ok(not has_table_privilege('anon','public.ocr_vendor_templates','select'),'anonymous cannot read templates');
select ok(has_table_privilege('authenticated','public.ocr_vendor_templates','delete'),'authenticated can delete own templates under RLS');
select is((select count(*)::integer from public.privacy_classification where table_name='ocr_vendor_templates'),5,'all template columns have privacy classifications');
set local role authenticated;
select set_config('request.jwt.claims','{"sub":"33700000-0000-4000-8000-000000000002","role":"authenticated","aal":"aal1"}',true);
select lives_ok($$insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values ('33700000-0000-4000-8000-000000000010','33700000-0000-4000-8000-000000000002','fake vendor ocr','Fake vendor')$$,'member can save a personal template');
select lives_ok($$insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values ('33700000-0000-4000-8000-000000000010','33700000-0000-4000-8000-000000000002','fake vendor ocr','Corrected fake vendor') on conflict (org_id,created_by,vendor_key) do update set vendor=excluded.vendor$$,'member can correct own template again');
select throws_ok($$insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values ('33700000-0000-4000-8000-000000000020','33700000-0000-4000-8000-000000000002','fake','Fake')$$,'42501',null,'cannot write in another workspace');
select throws_ok($$insert into public.ocr_vendor_templates(org_id,created_by,vendor_key,vendor) values ('33700000-0000-4000-8000-000000000010','33700000-0000-4000-8000-000000000001','fake','Fake')$$,'42501',null,'cannot author another user template');
select set_config('request.jwt.claims','{"sub":"33700000-0000-4000-8000-000000000001","role":"authenticated","aal":"aal1"}',true);
select is((select count(*)::integer from public.ocr_vendor_templates),0,'same-workspace owner cannot read another user template');
select set_config('request.jwt.claims','{"sub":"33700000-0000-4000-8000-000000000003","role":"authenticated","aal":"aal1"}',true);
select is((select count(*)::integer from public.ocr_vendor_templates),0,'other workspace cannot read template');
reset role;
select * from finish();
rollback;
