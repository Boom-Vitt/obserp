begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.fh(n int) returns uuid language sql immutable as $$
  select ('c3500000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.fh_as(n int) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',json_build_object('sub',pg_temp.fh(n),'role','authenticated','aal','aal1')::text,true);
end $$;
create function pg_temp.fh_cipher() returns text language sql immutable as $$
  select 'p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24);
$$;
create function pg_temp.fh_import(k text default 'a',b text default 'b',id text default 'obs-1') returns jsonb language sql as $$
  select jsonb_build_object('keyHash',repeat(k,64),'bodyHash',repeat(b,64),'resources',jsonb_build_array(
    jsonb_build_object('type','Observation','id',id,'ciphertext',pg_temp.fh_cipher(),'date','2026-01-01T00:00:00Z')));
$$;
insert into auth.users(id) select pg_temp.fh(n) from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.fh(10),'Synthetic FHIR Clinic','synthetic-fhir-clinic'),(pg_temp.fh(11),'Synthetic Other FHIR Clinic','synthetic-other-fhir');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.fh(10),pg_temp.fh(1),'owner'),(pg_temp.fh(10),pg_temp.fh(2),'member'),
  (pg_temp.fh(10),pg_temp.fh(3),'member'),(pg_temp.fh(10),pg_temp.fh(4),'member'),
  (pg_temp.fh(11),pg_temp.fh(5),'member'),(pg_temp.fh(10),pg_temp.fh(6),'admin');
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.fh(10),pg_temp.fh(2),'practitioner'),(pg_temp.fh(10),pg_temp.fh(3),'clinic_staff'),
  (pg_temp.fh(10),pg_temp.fh(4),'practitioner'),(pg_temp.fh(11),pg_temp.fh(5),'practitioner');
insert into public.org_settings(org_id,business_type) values(pg_temp.fh(10),'clinic') on conflict(org_id) do update set business_type='clinic';
insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by)
  values(pg_temp.fh(10),'clinic_care',365,true,'synthetic-fhir-policy',pg_temp.fh(1));
select ok(not has_table_privilege('authenticated','public.clinic_fhir_resources','select'),'no unaudited FHIR table read');
select ok(not has_table_privilege('service_role','public.clinic_fhir_resources','select'),'service role has no FHIR table read');
select ok(not has_table_privilege('authenticated','public.clinic_fhir_permissions','update'),'no self-granted FHIR permission');
select ok(not has_function_privilege('anon','public.clinic_fhir_command(uuid,uuid,text,jsonb)','execute'),'anonymous FHIR denied');
select ok(not has_function_privilege('service_role','public.clinic_fhir_command(uuid,uuid,text,jsonb)','execute'),'service role FHIR denied');
select ok(not has_function_privilege('service_role','public.set_clinic_fhir_permissions(uuid,uuid,boolean,boolean)','execute'),'service role cannot grant FHIR access');
set local role authenticated;
select pg_temp.fh_as(2);
select lives_ok($$select public.clinic_patient_command(pg_temp.fh(10),'create',jsonb_build_object('id',pg_temp.fh(20),'explicitConsent',true,'noticeRef','synthetic-notice','profileCiphertext',pg_temp.fh_cipher()))$$,'existing clinical registry creates the synthetic patient');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'42501',null,'practitioner needs explicit export permission');
select throws_ok($$select public.set_clinic_fhir_permissions(pg_temp.fh(10),pg_temp.fh(2),true,true)$$,'42501',null,'practitioner cannot self-grant');
select pg_temp.fh_as(1);
select lives_ok($$select public.set_clinic_fhir_permissions(pg_temp.fh(10),pg_temp.fh(2),true,true)$$,'owner explicitly grants import and export');
select lives_ok($$select public.set_clinic_fhir_permissions(pg_temp.fh(10),pg_temp.fh(1),true,true)$$,'owner can configure own permissions');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'42501',null,'owner still needs practitioner role');
select lives_ok($$select public.set_clinic_fhir_permissions(pg_temp.fh(10),pg_temp.fh(3),true,true)$$,'owner can configure clerk permissions');
select pg_temp.fh_as(3);
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',pg_temp.fh_import())$$,'42501',null,'clinic staff still cannot import health data');
select pg_temp.fh_as(5);
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'42501',null,'foreign practitioner denied');
select pg_temp.fh_as(2);
select is(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'patient'->>'hn','1','read uses existing audited patient envelope');
select is(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',pg_temp.fh_import()),'{"replayed":false,"count":1}'::jsonb,'initial import stores one resource');
select is(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',pg_temp.fh_import()),'{"replayed":true,"count":1}'::jsonb,'identical retry replays');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',pg_temp.fh_import('a','c'))$$,'23505',null,'different body cannot reuse idempotency key');
select is(jsonb_array_length(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'resources'),1,'retry has no duplicate resources');
select is(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',pg_temp.fh_import('c','d')),
  '{"replayed":false,"count":1}'::jsonb,'new key upserts same resource identity');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',jsonb_set(pg_temp.fh_import('d','e'),'{resources}',(pg_temp.fh_import()->'resources')||(pg_temp.fh_import()->'resources')))$$,
  '22023',null,'duplicate resource identities rejected atomically');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',jsonb_set(pg_temp.fh_import('d','e'),'{resources,0,type}','"Unsupported"'))$$,
  '23514',null,'unsupported resource type rejected');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',jsonb_set(pg_temp.fh_import('d','e'),'{resources,0,ciphertext}','"plaintext"'))$$,
  '23514',null,'plaintext import rejected');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',jsonb_set(jsonb_set(pg_temp.fh_import('d','e'),'{resources,0,type}','"Patient"'),'{resources,0,id}',to_jsonb(pg_temp.fh(21)::text)))$$,
  '23514',null,'Patient identity cannot point at another patient');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read','{"extra":true}')$$,'22023',null,'database read boundary rejects unknown input');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'link',jsonb_build_object('recordId',pg_temp.fh(90)))$$,
  '42501',null,'linking an inaccessible chart fails');
reset role;
insert into public.health_records(org_id,id,hn,display_name,summary) values(pg_temp.fh(10),pg_temp.fh(30),'HN-000350','Synthetic FHIR Patient','Synthetic chart');
insert into public.health_care_team(org_id,record_id,user_id) values(pg_temp.fh(10),pg_temp.fh(30),pg_temp.fh(2));
insert into public.clinic_visit_notes(org_id,id,record_id,visit_date,template) values(pg_temp.fh(10),pg_temp.fh(31),pg_temp.fh(30),current_date,'general');
insert into public.clinic_visit_note_versions(org_id,note_id,version,subjective,objective,assessment,plan,author_id)
  values(pg_temp.fh(10),pg_temp.fh(31),1,'Synthetic text never exported','','','',pg_temp.fh(4));
update public.memberships set deactivated_at=now(),deactivated_by=pg_temp.fh(1) where org_id=pg_temp.fh(10) and user_id=pg_temp.fh(4);
insert into public.clients(org_id,id,name) values(pg_temp.fh(10),pg_temp.fh(40),'Synthetic linked patient');
insert into public.clinic_services(org_id,id,name,slot_minutes) values(pg_temp.fh(10),pg_temp.fh(41),'Synthetic service',30);
insert into public.clinic_appointments(org_id,id,client_id,practitioner_id,service_id,starts_at,ends_at)
  values(pg_temp.fh(10),pg_temp.fh(42),pg_temp.fh(40),pg_temp.fh(2),pg_temp.fh(41),'2026-01-01T01:00:00Z','2026-01-01T01:30:00Z');
set local role authenticated;
select pg_temp.fh_as(2);
select is(jsonb_array_length(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'sources'->'notes'),0,'notes are not linked by inferred HN');
select lives_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'link',jsonb_build_object('recordId',pg_temp.fh(30),'clientId',pg_temp.fh(40)))$$,
  'authorized practitioner links source chart and appointment identity');
select is(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'sources'->'notes'->0->>'id',pg_temp.fh(31)::text,'linked native visit metadata is exported');
select is(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'sources'->'appointments'->0->>'id',pg_temp.fh(42)::text,'linked native appointment is exported');
select ok(not (public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'sources'->'notes'->0 ? 'subjective'),'SOAP prose is never inferred into structured clinical resources');
select is(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'sources'->'notes'->0->>'authorId',null,'deactivated note author is not disclosed as a current practitioner');
select is(jsonb_array_length(public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')->'practitioners'),1,'deactivated practitioner metadata is excluded');
reset role;
delete from public.health_care_team where org_id=pg_temp.fh(10) and record_id=pg_temp.fh(30);
set local role authenticated;
select pg_temp.fh_as(2);
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'42501',null,'source chart authorization is rechecked on every export');
select lives_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'link','{"recordId":null,"clientId":null}')$$,'authorized importer can unlink unavailable sources');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',jsonb_set(pg_temp.fh_import('d','e'),'{resources,0,id}','"native-spoof"'))$$,
  '23514',null,'reserved native identities cannot be overwritten');
select lives_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',jsonb_set(jsonb_set(pg_temp.fh_import('d','e','provider-1'),'{resources,0,type}','"Practitioner"'),'{resources,0,date}','null'))$$,
  'R4 resources without clinical dates retain null search date');
reset role;
delete from public.clinic_fhir_resources where org_id=pg_temp.fh(10) and resource_id='provider-1';
delete from public.clinic_fhir_imports where org_id=pg_temp.fh(10) and key_hash=repeat('d',64);
select is((select count(*) from public.clinic_fhir_resources where org_id=pg_temp.fh(10)),1::bigint,'invalid imports roll back without changing storage');
select is((select count(*) from public.clinic_fhir_imports where org_id=pg_temp.fh(10)),2::bigint,'failed imports do not consume keys');
select ok(exists(select 1 from public.security_events where org_id=pg_temp.fh(10) and source='data_access' and event='fhir_export'),'FHIR exports enter access audit log');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.fh(10) and entity='clinic_fhir' and action='import' and meta->>'replayed'='true'),'replays are audited too');
select throws_ok($$update public.org_settings set data_access_log_scope='off' where org_id=pg_temp.fh(10)$$,
  '22023','Health profiles require all personal-data read events','health profile rejects disabling access logging');
set local role authenticated;
select pg_temp.fh_as(2);
select lives_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'FHIR audit cannot be disabled by generic access-log scope');
reset role;
select ok(exists(select 1 from public.security_events where org_id=pg_temp.fh(10) and source='data_access' and event='fhir_export'),'mandatory FHIR access audit remains');
update public.privacy_consents set granted=false where org_id=pg_temp.fh(10) and subject_id=pg_temp.fh(20);
set local role authenticated;
select pg_temp.fh_as(2);
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'P0002',null,'withdrawn consent blocks export');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',pg_temp.fh_import())$$,'P0002',null,'withdrawn consent blocks even replay');
reset role;
update public.privacy_consents set granted=true where org_id=pg_temp.fh(10) and subject_id=pg_temp.fh(20);
set local role authenticated;
select pg_temp.fh_as(1);
select public.set_clinic_fhir_permissions(pg_temp.fh(10),pg_temp.fh(2),false,true);
select pg_temp.fh_as(2);
select lives_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import_context')$$,'import-only grant can validate patient context');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'42501',null,'revoked export permission applies immediately');
select pg_temp.fh_as(1);
select public.set_clinic_fhir_permissions(pg_temp.fh(10),pg_temp.fh(2),true,true);
reset role;
create function pg_temp.fh_reject_audit() returns trigger language plpgsql as $$begin raise exception 'Synthetic FHIR audit failure'; end$$;
create trigger synthetic_fhir_audit_failure before insert on public.security_events for each row execute function pg_temp.fh_reject_audit();
set local role authenticated;
select pg_temp.fh_as(2);
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'read')$$,'P0001','Synthetic FHIR audit failure','audit failure blocks export');
select throws_ok($$select public.clinic_fhir_command(pg_temp.fh(10),pg_temp.fh(20),'import',pg_temp.fh_import('e','f','obs-2'))$$,'P0001','Synthetic FHIR audit failure','audit failure rolls back import');
reset role;
drop trigger synthetic_fhir_audit_failure on public.security_events;
select is((select count(*) from public.clinic_fhir_resources where org_id=pg_temp.fh(10)),1::bigint,'audit failure leaves no imported row');
select is((select count(*) from public.clinic_fhir_imports where org_id=pg_temp.fh(10)),2::bigint,'audit failure leaves no consumed key');
select is((select count(*) from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  left join public.privacy_classification p on p.table_name=c.relname and p.column_name=a.attname
  where n.nspname='public' and c.relname in ('clinic_fhir_permissions','clinic_fhir_resources','clinic_fhir_imports','clinic_fhir_links') and p.table_name is null),
  0::bigint,'all FHIR columns classified');
select is((select classification from public.privacy_classification where table_name='clinic_fhir_resources' and column_name='search_date'),'health','clinical search dates classified as health');
select * from finish();
rollback;
