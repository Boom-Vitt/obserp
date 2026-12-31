-- Private assistant OCR only. No real accounts, model, media or business records.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select has_column('public','agent_ocr_results','site_code','scans retain the site of capture');

create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('05240000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(n),
    'aal','aal2','session_id',pg_temp.k(n+100))::text,true)
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,3) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,3) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,3) n;
insert into public.organizations(id,name,slug) values(pg_temp.k(10),'OCR site test','ocr-site-test');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.k(10),pg_temp.k(1),'owner'),(pg_temp.k(10),pg_temp.k(2),'admin'),(pg_temp.k(10),pg_temp.k(3),'member');
insert into public.org_sites(org_id,site_code,name) values
  (pg_temp.k(10),'00001','North'),(pg_temp.k(10),'00002','South');
insert into public.hospital_department_catalog values(pg_temp.k(10),'IPD','Ward');
-- Simulate an existing, unclassified row without assigning it today's site.
insert into public.agent_ocr_results(id,org_id,user_id,result,site_code)
  values(pg_temp.k(20),pg_temp.k(10),pg_temp.k(1),'{"raw_text":"legacy"}',null);
insert into public.agent_ocr_results(id,org_id,user_id,result,site_code,created_at)
  values(pg_temp.k(25),pg_temp.k(10),pg_temp.k(3),'{"raw_text":"legacy staff"}',null,now()-interval '40 days'),
        (pg_temp.k(26),pg_temp.k(10),pg_temp.k(3),'{"raw_text":"held"}',null,now()-interval '40 days'),
        (pg_temp.k(27),pg_temp.k(10),pg_temp.k(3),'{"raw_text":"scoped"}','00001',now()-interval '40 days');

insert into public.stored_attachments(id,org_id,user_id,site_code,filename,mime_type,size_bytes,cas_manifest,blake3,sha256,scan_status,scan_engine)
  values(pg_temp.k(30),pg_temp.k(10),pg_temp.k(3),null,'prior.txt','text/plain',1,'att/old','b','s','clean','test');
create function pg_temp.attach(n integer, site text, bot integer default null, room integer default null) returns void language sql as $$
  insert into public.stored_attachments(id,org_id,user_id,site_code,bot_id,conversation_id,filename,mime_type,size_bytes,cas_manifest,blake3,sha256,scan_status,scan_engine)
  values(pg_temp.k(n),pg_temp.k(10),auth.uid(),site,pg_temp.k(bot),pg_temp.k(room),'paper.txt','text/plain',1,'att/'||n,'b','s','clean','test')
$$;
set local role authenticated;
select pg_temp.act(1);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),'{clinic_staff,ward_nurse}');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes)
  values(pg_temp.k(10),pg_temp.k(3),'clinic_staff','{00001}','{IPD}'),
        (pg_temp.k(10),pg_temp.k(3),'ward_nurse','{00001}','{IPD}');
insert into public.ai_bots(id,org_id,name,visibility,created_by)
  values(pg_temp.k(40),pg_temp.k(10),'Files','org',auth.uid());
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where user_id=pg_temp.k(3);
select pg_temp.act(3);
select pg_temp.attach(31,'00001');
select is((select count(*) from public.stored_attachments),2::bigint,'uploader can open their prior file and current file');
select throws_ok($$select pg_temp.attach(32,'00002')$$,'42501',null,'upload must use the selected branch');
select throws_ok($$select pg_temp.attach(32,null)$$,'42501',null,'no new file with unknown site');
select pg_temp.attach(33,'00001',40);
select is(private.memory_site(pg_temp.k(10)),'00001','sole active site is selected without a preference');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(25)),1::bigint,
  'own prior history stays accessible without assigning a branch');
insert into public.agent_ocr_results(id,org_id,user_id,result,site_code)
  values(pg_temp.k(21),pg_temp.k(10),auth.uid(),'{"raw_text":"typed"}','00001');
select is((select site_code from public.agent_ocr_results where id=pg_temp.k(21)),'00001','staff read their own receipt');
select throws_ok($$insert into public.agent_ocr_results(org_id,user_id,result,site_code)
  values(pg_temp.k(10),auth.uid(),'{}','00002')$$,'42501',null,'no forged branch');
select throws_ok($$insert into public.agent_ocr_results(org_id,user_id,result,site_code)
  values(pg_temp.k(10),auth.uid(),'{}',null)$$,'42501',null,'cannot create another legacy row');
select throws_ok($$insert into public.agent_ocr_results(org_id,user_id,result,site_code)
  values(pg_temp.k(10),auth.uid(),'{}','')$$,'42501',null,'no empty scope from a selected site');
select throws_ok($$insert into public.agent_ocr_results(org_id,user_id,result,site_code)
  values(pg_temp.k(10),pg_temp.k(1),'{}','00001')$$,'42501',null,'no write to another account');
select is((select count(*) from public.knowledge_index_candidates(pg_temp.k(10),50,'{ocr}')),0::bigint,
  'private scans are not ERP documents');
select pg_temp.act(1);
insert into public.agent_ocr_results(id,org_id,user_id,result,site_code)
  values(pg_temp.k(22),pg_temp.k(10),auth.uid(),'{"raw_text":"no branch"}','');
select public.select_operating_site(pg_temp.k(10),'00001');
insert into public.agent_conversations(id,org_id,user_id,title,site_code,bot_id)
  values(pg_temp.k(41),pg_temp.k(10),auth.uid(),'Papers','00001',pg_temp.k(40));
insert into public.kb_conversations(id,org_id,user_id,title,bot_id)
  values(pg_temp.k(42),pg_temp.k(10),auth.uid(),'Guides',pg_temp.k(40));
insert into public.agent_conversations(id,org_id,user_id,title,site_code)
  values(pg_temp.k(43),pg_temp.k(10),auth.uid(),'General','00001');
select public.seed_default_ai_bots(pg_temp.k(10));
insert into public.stored_attachments(id,org_id,user_id,site_code,bot_id,conversation_id,filename,mime_type,size_bytes,cas_manifest,blake3,sha256,scan_status,scan_engine)
  select pg_temp.k(37),pg_temp.k(10),auth.uid(),'00001',id,pg_temp.k(43),'old.txt','text/plain',1,'att/37','b','s','clean','test'
  from public.ai_bots where slug='obserp-general';
select is((select count(*) from public.stored_attachments where id=pg_temp.k(37)),1::bigint,'general bot can continue legacy rooms');
select throws_ok($$select pg_temp.attach(36,'00001',40,43)$$,'42501',null,'unrelated bot cannot target a legacy room');
select pg_temp.attach(34,'00001',40,41);
select pg_temp.attach(35,'00001',40,42);
select is((select count(*) from public.stored_attachments where id in (pg_temp.k(34),pg_temp.k(35))),2::bigint,
  'both ERP and KB attachments retain their original room');
select throws_ok($$select pg_temp.attach(36,'00001',null,41)$$,'42501',null,'room bot must match the file');
select is((select count(*) from public.agent_ocr_results where id in (pg_temp.k(21),pg_temp.k(22))),0::bigint,
  'same-site owner cannot read another user or own unselected receipt');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(20) and site_code is null),1::bigint,
  'ordinary history keeps the legacy row without assigning a site');
insert into public.agent_ocr_results(id,org_id,user_id,result,site_code)
  values(pg_temp.k(23),pg_temp.k(10),auth.uid(),'{"raw_text":"image"}','00001');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(23)),1::bigint,'owner reads their north scan');
select public.select_operating_site(pg_temp.k(10),'00002');
select is((select count(*) from public.stored_attachments where id in (pg_temp.k(31),pg_temp.k(34),pg_temp.k(35))),0::bigint,
  'even an owner cannot open files from the other site');
select throws_ok($$select pg_temp.attach(36,'00002',40,41)$$,'42501',null,'ERP room is from another site');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(23)),0::bigint,'other site hides an exact ID');
with gone as (delete from public.agent_ocr_results where id=pg_temp.k(23) returning id)
select is((select count(*) from gone),0::bigint,'owner cannot delete from another branch');
select public.select_operating_site(pg_temp.k(10),null);
select is((select array_agg(id order by id) from public.agent_ocr_results),array[pg_temp.k(20),pg_temp.k(22)],
  'clearing selection never widens access to a selected-site scan');
select public.select_operating_site(pg_temp.k(10),'00001');
with gone as (delete from public.agent_ocr_results where id=pg_temp.k(23) returning id)
select is((select count(*) from gone),1::bigint,'existing delete rights work at the original site');
delete from public.kb_conversations where id=pg_temp.k(42);
select is((select count(*) from public.stored_attachments where id=pg_temp.k(35)),0::bigint,'a removed KB room hides its original file');
update public.ai_bots set archived_at=now() where id=pg_temp.k(40);
select is((select count(*) from public.stored_attachments where id=pg_temp.k(34)),0::bigint,'an archived bot hides its file');
update public.ai_bots set archived_at=null,visibility='private',owner_user_id=auth.uid() where id=pg_temp.k(40);
select pg_temp.act(3);
select is((select count(*) from public.stored_attachments where id=pg_temp.k(33)),0::bigint,'staff lose preview after bot access is revoked');
select pg_temp.act(1);
select is((select count(*) from public.stored_attachments where id=pg_temp.k(34)),1::bigint,'owner retains access after unarchiving');
delete from public.ai_bots where id=pg_temp.k(40);
select is((select count(*) from public.stored_attachments where id in (pg_temp.k(33),pg_temp.k(34))),0::bigint,
  'deleting a bot cannot convert its files into general uploads');
-- The ward role keeps North selected but cannot authorize assistant access on its own.
update public.staff_role_bindings set active=false,approved_by=null,requested_by=auth.uid()
  where user_id=pg_temp.k(3) and role_key='clinic_staff';
select pg_temp.act(3);
select is((select count(*) from public.stored_attachments),0::bigint,'inactive assistant role hides current and legacy files');
select is(private.memory_site(pg_temp.k(10)),'00001','the ward role still selects the original branch');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(21)),0::bigint,
  'a disabled assistant grant cannot be combined with an active ward grant');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(25)),0::bigint,
  'a disabled assistant grant also hides unclassified history');
select throws_ok($$insert into public.agent_ocr_results(org_id,user_id,result,site_code)
  values(pg_temp.k(10),auth.uid(),'{}','00001')$$,'42501',null,'inactive assistant grant cannot save more receipts');
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid()
  where user_id=pg_temp.k(3) and role_key='clinic_staff';
insert into public.knowledge_document_acls(org_id,source_kind,source_id,visibility,site_codes,owner_user_id)
  values(pg_temp.k(10),'ocr',pg_temp.k(21),'owner_private','{00002}',pg_temp.k(3));
select pg_temp.act(3);
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(21)),0::bigint,
  'existing document restrictions still apply after the grant is restored');
-- Use a different receipt so its invisibility cannot be explained by the ACL above.
insert into public.agent_ocr_results(id,org_id,user_id,result,site_code)
  values(pg_temp.k(24),pg_temp.k(10),auth.uid(),'{"raw_text":"north"}','00001');
select pg_temp.act(1);
update public.staff_role_bindings set active=false,approved_by=null,requested_by=auth.uid(),site_codes='{00001,00002}'
  where user_id=pg_temp.k(3);
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where user_id=pg_temp.k(3);
select pg_temp.act(3);
select public.select_operating_site(pg_temp.k(10),'00001');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(24)),1::bigint,
  'staff with two branches can still retrieve a receipt from the selected branch');
select is((select count(*) from public.stored_attachments where id=pg_temp.k(31)),1::bigint,'selected staff site permits file access');
select public.select_operating_site(pg_temp.k(10),'00002');
select is((select count(*) from public.stored_attachments where id=pg_temp.k(31)),0::bigint,'other eligible staff site hides a file');
select public.select_operating_site(pg_temp.k(10),'00001');
select pg_temp.act(1);
update public.staff_role_bindings set active=false,approved_by=null,requested_by=auth.uid(),site_codes='{00002}'
  where user_id=pg_temp.k(3);
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where user_id=pg_temp.k(3);
select pg_temp.act(3);
select is(private.memory_site(pg_temp.k(10)),'00002','the sole remaining branch overrides the old preference');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(24)),0::bigint,
  'a former branch is inaccessible even when it was selected before the grant change');
select is((select count(*) from public.agent_ocr_results where id=pg_temp.k(25) and site_code is null),1::bigint,
  'restoring access does not classify earlier history');
with gone as (delete from public.agent_ocr_results where id=pg_temp.k(25) returning id)
select is((select count(*) from gone),0::bigint,'read access alone does not permit deleting a legacy scan');
select pg_temp.act(1);
with gone as (delete from public.agent_ocr_results where id=pg_temp.k(20) returning id)
select is((select count(*) from gone),1::bigint,'the authorized author can still remove a legacy scan');
select public.set_personal_data_retention(pg_temp.k(10),'ocr_artifacts',30);
select pg_temp.act(2);
select public.set_non_crm_retention_hold(pg_temp.k(10),'ocr_artifacts',pg_temp.k(26),true);
select is(public.run_personal_data_retention(pg_temp.k(10),false)->>'ocr_artifacts','2',
  'admin retention still removes expired scans across staff scopes');
reset role;
select is((select count(*) from public.stored_attachments where bot_removed and bot_id is null),3::bigint,'deletion preserved all original file records');
select is((select count(*) from public.stored_attachments where id=pg_temp.k(30) and site_code is null),1::bigint,'legacy file stays unclassified');
select is((select array_agg(id) from public.agent_ocr_results where id in (pg_temp.k(25),pg_temp.k(26),pg_temp.k(27))),
  array[pg_temp.k(26)],'only the held scan survives retention');
select * from finish();
rollback;
