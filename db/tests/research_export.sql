begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.rx_id(n int) returns uuid language sql immutable as $$
  select ('b3550000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.rx_profile() returns jsonb language sql as $$
  select '{"fields":[{"field":"name","transform":"drop"}],"smallestGroup":5,"smallestGroupAfter":5,"suppressedRows":0,"warnings":["still_personal"],"birth":"age_band","pseudonymise":true,"threshold":5,"keyVersion":1}'::jsonb;
$$;
create function pg_temp.rx_file() returns text language sql as $$
  select 'r1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('B',32);
$$;
create function pg_temp.rx_store(n int) returns jsonb language sql as $$
  select jsonb_build_object('id',pg_temp.rx_id(n),'module','clients','purpose','example_research','from','2026-01-01','to','2026-01-31',
    'rowCount',5,'retainDays',7,'ciphertext',pg_temp.rx_file(),'profile',pg_temp.rx_profile());
$$;
insert into auth.users(id) select pg_temp.rx_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.rx_id(10),'Example Research A','example-research-a'),
  (pg_temp.rx_id(11),'Example Research B','example-research-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.rx_id(10),pg_temp.rx_id(1),'owner'),
  (pg_temp.rx_id(10),pg_temp.rx_id(2),'admin'),
  (pg_temp.rx_id(10),pg_temp.rx_id(3),'member'),
  (pg_temp.rx_id(11),pg_temp.rx_id(4),'owner');
-- Owner decision Q2 (2026-12-11): exports keep the records:create requirement, so the approved non-admin user is a practitioner.
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.rx_id(10),pg_temp.rx_id(3),'practitioner');

select is((select count(*) from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  left join public.privacy_classification r on r.table_name=c.relname and r.column_name=a.attname
  where n.nspname='public' and c.relname in ('research_exports','research_export_grants','research_field_registry') and r.table_name is null),0::bigint,
  'every research export column is classified');
select is((select transform from public.research_field_registry where module='cohort' and field='name'),'drop','names are dropped');
select is((select transform from public.research_field_registry where module='cohort' and field='national_id'),'drop','national ids are dropped');
select is((select transform from public.research_field_registry where module='cohort' and field='phone'),'drop','phone numbers are dropped');
select is((select transform from public.research_field_registry where module='cohort' and field='note'),'free_text','free text is excluded by default');
select is((select transform from public.research_field_registry where module='cohort' and field='subject_id'),'pseudonym','record keys are pseudonymised');
select ok(not has_function_privilege('anon','public.research_export_command(uuid,text,jsonb)','execute'),'anonymous command access denied');
select ok(not has_function_privilege('service_role','public.research_export_command(uuid,text,jsonb)','execute'),'service role cannot run an export');
select ok(not has_function_privilege('authenticated','public.purge_research_exports(integer)','execute'),'scheduled purge is not a user capability');

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select transform from public.research_field_registry where module='clients' and field='tax_id'),'drop','registry is readable and tax identifiers are dropped');
select throws_ok($$select * from public.research_exports$$,'42501',null,'export files have no direct read');
select throws_ok($$select * from public.research_export_grants$$,'42501',null,'role approvals have no direct read');
select is(jsonb_array_length(public.research_export_command(pg_temp.rx_id(10),'ropa')),0,'ROPA lists no research export before one exists');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(3),'role','authenticated','aal','aal1')::text,true);
select is(public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(30))->>'denied','true','a role without the permission is denied');
-- Code, not an owner rule: policy audit_log_select = private.is_org_finance (migration-defined), and export files have no direct read; check as the test owner.
reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.rx_id(10) and entity='research_export' and action='denied'),1::bigint,'the denial is logged');
select is((select count(*) from public.research_exports where org_id=pg_temp.rx_id(10)),0::bigint,'a denied export stores nothing');
set local role authenticated;
select is(public.research_export_command(pg_temp.rx_id(10),'grant','{"roleKey":"member","granted":true}')->>'denied','true','a member cannot approve roles');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(2),'role','authenticated','aal','aal1')::text,true);
select is(public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(31))->>'denied','true','an admin is denied until the owner approves that role');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(4),'role','authenticated','aal','aal1')::text,true);
select is(public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(32))->>'denied','true','another workspace cannot export here');
select is(jsonb_array_length(public.research_export_command(pg_temp.rx_id(10),'status')->'exports'),0,'a denied caller does not receive the export list');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(1),'role','authenticated')::text,true);
select is(public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(33))->>'denied','true','a session without a known assurance level is denied');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(1),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.research_export_command(pg_temp.rx_id(10),'grant','{"roleKey":"owner","granted":true}')$$,'22023',null,'the owner role is not granted separately');
select throws_ok($$select public.research_export_command(pg_temp.rx_id(10),'grant','{"roleKey":"superuser","granted":true}')$$,'22023',null,'an unknown role is rejected');
select is(public.research_export_command(pg_temp.rx_id(10),'grant','{"roleKey":"member","granted":true}')->>'granted','true','the owner approves a role');
select is(public.research_export_command(pg_temp.rx_id(10),'grant','{"roleKey":"admin","granted":true}')->>'roleKey','admin','the owner approves a second role');

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(3),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(30)||jsonb_build_object('ciphertext','Example Person 0001'))$$,'22023',null,'plaintext identifiers are not stored');
select is(public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(30))->>'status','pending','an approved role can prepare an export');
-- Stored-content check, not a row-rule check: direct reads are refused at line 46, so inspect as the test owner as lines 106-109 do.
reset role;
select ok(not exists(select 1 from public.research_exports where ciphertext like '%Example Person%'),'the stored file does not contain a direct identifier');
set local role authenticated;
select throws_ok($$select public.research_export_command(pg_temp.rx_id(10),'download',jsonb_build_object('id',pg_temp.rx_id(30)))$$,'P0002',null,'an unconfirmed export cannot be downloaded');
select throws_ok($$select public.research_export_command(pg_temp.rx_id(10),'confirm',jsonb_build_object('id',pg_temp.rx_id(30),'acceptPersonalData',false))$$,'22023',null,'confirmation requires the personal-data acknowledgement');
select is(public.research_export_command(pg_temp.rx_id(10),'confirm',jsonb_build_object('id',pg_temp.rx_id(30),'acceptPersonalData',true))->>'status','ready','acknowledgement releases the file');
select is(public.research_export_command(pg_temp.rx_id(10),'confirm',jsonb_build_object('id',pg_temp.rx_id(30),'acceptPersonalData',true))->>'status','ready','confirmation is idempotent');
select is(left(public.research_export_command(pg_temp.rx_id(10),'download',jsonb_build_object('id',pg_temp.rx_id(30)))->>'ciphertext',4),'r1.1','an approved role can download the encrypted file');
select is(jsonb_array_length(public.research_export_command(pg_temp.rx_id(10),'ropa')),1,'ROPA lists the research export when one exists');
select is((public.research_export_command(pg_temp.rx_id(10),'ropa')->0->>'personalData')::boolean,true,'the ROPA entry says the output is still personal data');
select is(jsonb_typeof(public.research_export_command(pg_temp.rx_id(10),'status')->'exports'->0->'birth'),'string','the status report keeps the generalisation mode as a label');
-- Audit-content checks: the practitioner cannot read audit_log (policy audit_log_select), which would make these vacuous, so read as the test owner.
reset role;
select ok(not exists(select 1 from public.audit_log where org_id=pg_temp.rx_id(10) and entity='research_export' and meta::text like '%r1.1%'),'audit metadata omits the file and the key');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.rx_id(10) and entity='research_export' and action='preview'),'preparation is logged');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.rx_id(10) and entity='research_export' and action='confirm'),'confirmation is logged');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.rx_id(10) and entity='research_export' and action='download'),'download is logged');
set local role authenticated;

select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(2),'role','authenticated','aal','aal1')::text,true);
select is(public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(34))->>'status','pending','an approved admin can prepare an export');
select is(jsonb_array_length(public.research_export_command(pg_temp.rx_id(10),'ropa')),1,'a pending preview is not a ROPA activity');

reset role;
update public.research_exports set expires_at=now()-interval '1 minute' where id in (pg_temp.rx_id(30), pg_temp.rx_id(34));
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(1),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.research_export_command(pg_temp.rx_id(10),'download',jsonb_build_object('id',pg_temp.rx_id(30)))$$,'P0002',null,'an expired file cannot be downloaded');
reset role;
set local role service_role;
select set_config('request.jwt.claims','{"role":"service_role"}',true);
select is(public.purge_research_exports(100),2,'scheduled purge clears the expired file and the abandoned preview');
select is(public.purge_research_exports(100),0,'scheduled purge is idempotent');
reset role;
select is((select status from public.research_exports where id=pg_temp.rx_id(30)),'expired','the expired record remains for the ROPA');
select is((select ciphertext from public.research_exports where id=pg_temp.rx_id(30)),null,'the expired ciphertext is gone');
select is((select count(*) from public.research_exports where id=pg_temp.rx_id(34)),0::bigint,'an unconfirmed preview is deleted rather than published');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(1),'role','authenticated','aal','aal1')::text,true);
select is(jsonb_array_length(public.research_export_command(pg_temp.rx_id(10),'ropa')),1,'ROPA still lists the expired research export');
select is(public.research_export_command(pg_temp.rx_id(10),'grant','{"roleKey":"admin","granted":false}')->>'granted','false','the owner can revoke a role');

reset role;
create function pg_temp.reject_research_audit() returns trigger language plpgsql as $$ begin raise exception 'Synthetic research audit failure' using errcode='P0001'; end $$;
create trigger synthetic_research_audit_failure before insert on public.audit_log for each row execute function pg_temp.reject_research_audit();
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.rx_id(1),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.research_export_command(pg_temp.rx_id(10),'store',pg_temp.rx_store(35))$$,'P0001','Synthetic research audit failure','a failed audit stores no file');
reset role;
select is((select count(*) from public.research_exports where id=pg_temp.rx_id(35)),0::bigint,'the export row rolls back with the audit');
select * from finish();
rollback;
