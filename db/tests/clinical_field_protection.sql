-- #349: legacy clinical plaintext protection, CRM consent in the shared records, clinical retention
-- and cross-module erasure. Synthetic workspaces, people and chart text only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.pc(n int) returns uuid language sql immutable as $$
  select ('c3490000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.pc_as(n int) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pc(n),'role','authenticated','aal','aal2')::text,true);
$$;
-- Shapes of an installation envelope and a keyed digest; only the ERP server can make real ones.
create function pg_temp.env(c text default 'A') returns text language sql immutable as $$
  select 'p2.1.'||repeat(c,16)||'.'||repeat(c,22)||'.'||repeat(c,24);
$$;
create function pg_temp.digest(c text) returns text language sql immutable as $$ select repeat(c,64)||'.'||repeat(c,64) $$;
create function pg_temp.notes() returns jsonb language sql as $$
  select public.list_clinic_visit_notes(pg_temp.pc(10),pg_temp.pc(30),0,'')->'notes'
$$;

insert into auth.users(id) select pg_temp.pc(n) from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.pc(10),'Synthetic Protected Clinic','synthetic-protected-clinic'),
  (pg_temp.pc(11),'Synthetic General Workspace','synthetic-protected-general');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.pc(10),pg_temp.pc(1),'owner'),(pg_temp.pc(10),pg_temp.pc(2),'member'),(pg_temp.pc(10),pg_temp.pc(3),'admin'),
  (pg_temp.pc(10),pg_temp.pc(4),'member'),(pg_temp.pc(11),pg_temp.pc(5),'owner');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.pc(10),pg_temp.pc(2),'practitioner');
insert into public.org_settings(org_id,business_type) values(pg_temp.pc(10),'clinic'),(pg_temp.pc(11),'general');
insert into public.health_records(org_id,id,hn,display_name,summary) values
  (pg_temp.pc(11),pg_temp.pc(39),'HN-000391','Synthetic General Patient','Synthetic general chart');

select ok(not has_table_privilege('authenticated','public.protected_clinical_values','select,insert,update,delete'),'protected clinical values have no session access');
select ok(not has_table_privilege('service_role','public.protected_clinical_values','select'),'nor direct service access');
select is((select count(*) from pg_catalog.pg_attribute a left join public.privacy_classification p on p.table_name='protected_clinical_values' and p.column_name=a.attname
  where a.attrelid='public.protected_clinical_values'::regclass and a.attnum>0 and not a.attisdropped and p.table_name is null),0::bigint,'every protected column is classified');
select ok(not has_function_privilege('authenticated','public.clinical_protect_batch(uuid,uuid,jsonb,integer)','execute')
  and not has_function_privilege('authenticated','public.clinical_protect_commit(uuid,uuid,text,uuid,integer,jsonb,text,text,text)','execute')
  and not has_function_privilege('authenticated','public.clinical_pending_files(integer,uuid)','execute')
  and not has_function_privilege('authenticated','public.clinical_file_released(uuid,uuid)','execute'),'encryption and cleanup commands are service-only');
select ok(not has_function_privilege('anon','public.amend_clinic_visit_note(uuid,uuid,text,text,text,text,text,text)','execute'),'anonymous callers cannot amend');

-- Writers keep sending plaintext; it never stays in a readable column.
set local role authenticated;
select pg_temp.pc_as(1);
select set_config('pc.chart',public.register_health_record(pg_temp.pc(10),'HN-000349','Synthetic Protected Patient','Synthetic protected chart text')::text,true);
reset role;
update public.health_records set id=pg_temp.pc(30) where id=current_setting('pc.chart')::uuid;
update public.protected_clinical_values set record_id=pg_temp.pc(30),chart_id=pg_temp.pc(30) where chart_id=current_setting('pc.chart')::uuid;
insert into public.health_care_team(org_id,record_id,user_id) values(pg_temp.pc(10),pg_temp.pc(30),pg_temp.pc(2));
select is((select row(display_name,summary)::text from public.health_records where id=pg_temp.pc(30)),'(,)','the chart row keeps no name or text');
select is((select legacy->>'displayName' from public.protected_clinical_values where source='chart_name' and record_id=pg_temp.pc(30)),'Synthetic Protected Patient','the name waits as a server-only legacy value');
select throws_ok($$update public.health_records set summary='Synthetic plaintext' where id=pg_temp.pc(30)$$,'23514',null,'plaintext cannot return to the chart row');

set local role authenticated;
select pg_temp.pc_as(2);
select is(public.read_health_record(pg_temp.pc(10),pg_temp.pc(30))->>'summary','Synthetic protected chart text','the chart reader keeps legacy text');
select set_config('pc.note',public.create_clinic_visit_note(pg_temp.pc(10),pg_temp.pc(30),(now() at time zone 'Asia/Bangkok')::date-1,null,'general',
  'Synthetic needle cough','Synthetic exam','Synthetic cold','Synthetic rest')::text,true);
select is(pg_temp.notes()->0->'versions'->0->>'subjective','Synthetic needle cough','the note reader keeps legacy text');
select is(public.list_clinic_visit_notes(pg_temp.pc(10),pg_temp.pc(30),0,'')->'chart'->>'displayName','Synthetic Protected Patient','the note page keeps the chart name');
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.pc(10),pg_temp.pc(30),0,'NEEDLE')->'notes'),1,'database search still matches legacy text');
select throws_ok(format($$select public.amend_clinic_visit_note(%L,%L,'Synthetic reason','Synthetic needle cough','Synthetic exam','Synthetic cold','Synthetic rest')$$,
  pg_temp.pc(10),current_setting('pc.note')),'22023','An amendment must change the note','an unchanged legacy note is refused');
reset role;
select is((select count(*) from public.clinic_visit_note_versions where note_id=current_setting('pc.note')::uuid and subjective is null and plan is null),1::bigint,'version rows keep no note text');
insert into public.clinic_visit_note_attachments(org_id,id,note_id,path,filename,size,content_type,uploaded_by)
  values(pg_temp.pc(10),pg_temp.pc(40),current_setting('pc.note')::uuid,pg_temp.pc(10)::text||'/'||current_setting('pc.note')||'/'||pg_temp.pc(40)::text,'synthetic-result.pdf',1200,'application/pdf',pg_temp.pc(2));
select is((select row(legacy->>'filename',stored_bytes)::text from public.protected_clinical_values where source='attachment' and record_id=pg_temp.pc(40)),'(synthetic-result.pdf,t)','the file name moves and the stored bytes are tracked');

select set_config('pc.legacy',(select legacy::text from public.protected_clinical_values where source='note_version' and record_id=current_setting('pc.note')::uuid),true);
-- The Clinic profile encrypts writes in the same request; other profiles wait for the owner migration.
set local role service_role;
select is((select count(*) from public.clinical_protect_batch(pg_temp.pc(10),pg_temp.pc(2),
  jsonb_build_array(jsonb_build_object('source','note_version','id',current_setting('pc.note'),'version',1)),10)),1::bigint,'a clinic write is handed to the server for encryption');
select is((select count(*) from public.clinical_protect_batch(pg_temp.pc(11),pg_temp.pc(5),jsonb_build_array(jsonb_build_object('source','chart_name','id',pg_temp.pc(39))),10)),0::bigint,
  'a general workspace keeps its written value until the owner migration');
select is((select count(*) from public.clinical_protect_batch(pg_temp.pc(11),pg_temp.pc(5),null,10)),2::bigint,'the owner migration covers every profile');
select throws_ok($$select * from public.clinical_protect_batch(pg_temp.pc(10),pg_temp.pc(2),null,10)$$,'42501',null,'the migration needs a current owner or admin');
select is((select array_agg(source order by source='attachment',source) from public.clinical_protect_batch(pg_temp.pc(10),pg_temp.pc(3),null,10)),
  array['chart_name','chart_summary','note_version','attachment'],'the migration lists attachments last');
select is(public.clinical_protect_commit(pg_temp.pc(10),pg_temp.pc(2),'note_version',current_setting('pc.note')::uuid,1,'{"subjective":"Changed"}',pg_temp.env(),null,pg_temp.digest('a')),
  false,'a changed value is a conflict');
select throws_ok(format($$select public.clinical_protect_commit(%L,%L,'note_version',%L,1,'{}',%L,null,null)$$,pg_temp.pc(10),pg_temp.pc(2),current_setting('pc.note'),pg_temp.env()),
  '22023',null,'a note envelope needs its digest');
select ok(public.clinical_protect_commit(pg_temp.pc(10),pg_temp.pc(2),'note_version',current_setting('pc.note')::uuid,1,
  current_setting('pc.legacy')::jsonb,pg_temp.env(),null,pg_temp.digest('a')),
  'the verified envelope replaces the legacy value');
select ok(public.clinical_protect_commit(pg_temp.pc(10),pg_temp.pc(2),'attachment',pg_temp.pc(40),0,'{"filename":"synthetic-result.pdf"}',pg_temp.env('B'),pg_temp.env('C'),null),
  'an attachment envelope carries its bytes');
select is((select count(*) from public.clinical_pending_files(100,pg_temp.pc(10))),1::bigint,'the plaintext file waits for removal');
reset role;
select ok(not exists(select 1 from public.audit_log where entity='clinical_value' and (meta::text like '%Synthetic%' or summary like '%Synthetic%'))
  and exists(select 1 from public.audit_log where entity='clinical_value' and action='encrypted'),'encryption is audited without clinical text');
insert into storage.objects(bucket_id,name,owner_id) values('clinic-note-attachments',pg_temp.pc(10)::text||'/'||current_setting('pc.note')||'/'||pg_temp.pc(40)::text,pg_temp.pc(2)::text);
set local role service_role;
select throws_ok($$select public.clinical_file_released(pg_temp.pc(10),pg_temp.pc(40))$$,'55000',null,'a file still in object storage is not confirmed');
reset role;
select set_config('storage.allow_delete_query','true',true);
delete from storage.objects where bucket_id='clinic-note-attachments';
set local role service_role;
select ok(public.clinical_file_released(pg_temp.pc(10),pg_temp.pc(40)),'removal is confirmed once the object is gone');
select is((select count(*) from public.clinical_pending_files(100,null)),0::bigint,'no plaintext file remains');
reset role;
select is((select count(*) from private.privacy_encrypted_fields where org_id=pg_temp.pc(10) and source in ('clinical','clinical_document')),3::bigint,'clinical envelopes join the key inventory');
select set_config('pc.item',(select to_jsonb(f)::text from private.privacy_encrypted_fields f where org_id=pg_temp.pc(10) and source='clinical_document'),true);
set local role service_role;
select ok(public.privacy_rotation_commit(pg_temp.pc(10),pg_temp.pc(1),current_setting('pc.item')::jsonb,'p2.2.'||repeat('D',16)||'.'||repeat('D',22)||'.'||repeat('D',24),'2'),
  'rotation replaces an attachment envelope');

-- Readers receive envelopes, and the amendment check uses the server's digest.
reset role;
set local role authenticated;
select pg_temp.pc_as(2);
select ok(pg_temp.notes()->0->'versions'->0 ? 'ciphertext' and not pg_temp.notes()->0->'versions'->0 ? 'subjective','readers receive the note envelope');
select ok(public.read_clinic_note_attachment(pg_temp.pc(10),pg_temp.pc(40)) @> jsonb_build_object('chartId',pg_temp.pc(30),'ciphertext',pg_temp.env('B')),'the file read carries its envelopes');
select throws_ok(format($$select public.amend_clinic_visit_note(%L,%L,'Synthetic reason','x','x','x','x',%L)$$,pg_temp.pc(10),current_setting('pc.note'),pg_temp.digest('a')),
  '22023','An amendment must change the note','an unchanged encrypted note is refused');
select is(public.amend_clinic_visit_note(pg_temp.pc(10),current_setting('pc.note')::uuid,'Synthetic reason','Synthetic better','','','',pg_temp.digest('b')),2,'a changed note is amended');
select is(pg_temp.notes()->0->'versions'->0->>'reason','Synthetic reason','the amendment history keeps legacy text until encrypted');

-- Clinical retention: off by default, holds respected, payloads erased with references kept.
reset role;
-- Age the synthetic chart; the append-only guards are paused only for this fixture change.
alter table public.clinic_visit_note_versions disable trigger clinic_visit_note_versions_append_only;
alter table public.clinic_visit_note_attachments disable trigger clinic_visit_note_attachments_append_only;
update public.clinic_visit_note_versions set created_at=now()-interval '400 days' where org_id=pg_temp.pc(10);
update public.clinic_visit_note_attachments set created_at=now()-interval '400 days' where org_id=pg_temp.pc(10);
alter table public.clinic_visit_note_versions enable trigger clinic_visit_note_versions_append_only;
alter table public.clinic_visit_note_attachments enable trigger clinic_visit_note_attachments_append_only;
update public.health_records set created_at=now()-interval '400 days' where org_id=pg_temp.pc(10);
set local role authenticated;
select pg_temp.pc_as(1);
select is((public.run_personal_data_retention(pg_temp.pc(10),true)->>'clinical_records')::integer,0,'nothing is due before a period is set');
select lives_ok($$select public.set_personal_data_retention(pg_temp.pc(10),'clinical_records',365)$$,'an owner sets a clinical period');
select is((public.run_personal_data_retention(pg_temp.pc(10),true)->>'clinical_records')::integer,1,'the dry run counts the inactive chart');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.pc(10),'clinical_records',pg_temp.pc(30),true)$$,'an owner holds the chart');
select is((public.run_personal_data_retention(pg_temp.pc(10),false)->>'clinical_records')::integer,0,'a held chart is skipped');
select throws_ok($$select public.erase_person(pg_temp.pc(10),'patient',pg_temp.pc(20))$$,'P0002',null,'an unknown patient is unavailable');
reset role;
insert into public.clinic_patients(org_id,id,hn,profile_ciphertext,health_ciphertext,erase_after)
  values(pg_temp.pc(10),pg_temp.pc(20),1,'p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24),null,now()+interval '1 year');
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref) values(pg_temp.pc(10),pg_temp.pc(20),'clinic_care',true,true,'synthetic-notice');
insert into public.clients(org_id,id,name) values(pg_temp.pc(10),pg_temp.pc(50),'Synthetic Scheduling Client');
insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values(pg_temp.pc(10),pg_temp.pc(20),pg_temp.pc(30),pg_temp.pc(50));
set local role authenticated;
select pg_temp.pc_as(1);
select throws_ok($$select public.erase_person(pg_temp.pc(10),'client',pg_temp.pc(50))$$,'55000',null,'erasing a customer refuses a held linked chart');
select lives_ok($$select public.set_non_crm_retention_hold(pg_temp.pc(10),'clinical_records',pg_temp.pc(30),false)$$,'the hold is released');
select is((public.run_personal_data_retention(pg_temp.pc(10),false)->>'clinical_records')::integer,1,'the real run erases the inactive chart');
select is((public.run_personal_data_retention(pg_temp.pc(10),true)->>'clinical_records')::integer,0,'a second run finds nothing');
reset role;
select is((select count(*) from public.protected_clinical_values where chart_id=pg_temp.pc(30) and erased_at is null),0::bigint,'every chart payload is erased');
select is((select count(*) from public.clinic_visit_note_versions where note_id=current_setting('pc.note')::uuid),2::bigint,'note history references stay');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.pc(10) and action='clinical_retention_run' and meta=jsonb_build_object('clinical_records',1)),'the run is audited by count');
set local role authenticated;
select pg_temp.pc_as(2);
select ok(public.read_health_record(pg_temp.pc(10),pg_temp.pc(30))->'erased'='true'::jsonb and not public.read_health_record(pg_temp.pc(10),pg_temp.pc(30)) ? 'summary','an erased chart reads as erased');
select ok(pg_temp.notes()->0->'versions'->0 @> '{"erased":true}','an erased version reads as erased');

-- Erasing a customer also erases the linked registry patient, under the clinic module's action matrix.
select pg_temp.pc_as(1);
select throws_ok($$select public.erase_person(pg_temp.pc(10),'client',pg_temp.pc(50))$$,'42501',null,'registry erasure needs the clinic module delete action');
reset role;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.pc(10),pg_temp.pc(1),'clinic_staff');
set local role authenticated;
select pg_temp.pc_as(1);
select ok((public.erase_person(pg_temp.pc(10),'client',pg_temp.pc(50))->>'records')::integer>0,'customer erasure covers the linked clinical records');
reset role;
select is((select row(profile_ciphertext,erased_at is not null)::text from public.clinic_patients where id=pg_temp.pc(20)),'(,t)','the registry patient keeps its row without payloads');
select is((select granted from public.privacy_consents where subject_id=pg_temp.pc(20) and purpose='clinic_care'),false,'clinic care consent is withdrawn');
select is((select count(*) from public.clinic_fhir_links where patient_id=pg_temp.pc(20)),0::bigint,'the source link is erased');
set local role authenticated;
select pg_temp.pc_as(1);
select is(public.erase_person(pg_temp.pc(10),'patient',pg_temp.pc(20))->>'records','0','patient erasure is idempotent');
select pg_temp.pc_as(4);
select throws_ok($$select public.erase_person(pg_temp.pc(10),'patient',pg_temp.pc(20))$$,'42501',null,'a member cannot erase a patient');

-- Versioned CRM consent shows in the shared records, and withdrawal travels both ways.
reset role;
insert into public.clients(org_id,id,name) values(pg_temp.pc(10),pg_temp.pc(60),'Synthetic Consent Customer');
insert into public.contacts(org_id,id,client_id,name) values(pg_temp.pc(10),pg_temp.pc(61),pg_temp.pc(60),'Synthetic Consent Contact');
insert into public.consent_purposes(org_id,id,key,name) values(pg_temp.pc(10),pg_temp.pc(70),'newsletter','Synthetic newsletter');
insert into public.consent_notice_versions(org_id,id,purpose_id,version,notice_text,created_by)
  values(pg_temp.pc(10),pg_temp.pc(71),pg_temp.pc(70),1,'Synthetic newsletter notice',pg_temp.pc(1));
select ok(private.append_consent(pg_temp.pc(10),pg_temp.pc(61),pg_temp.pc(71),'granted','manual','subject','synthetic evidence',pg_temp.pc(1)) is not null,'a CRM grant is recorded');
select is((select row(granted,explicit,notice_ref)::text from public.privacy_consents where subject_id=pg_temp.pc(61) and purpose='newsletter'),
  format('(t,t,%s)',pg_temp.pc(71)),'the shared consent record shows the CRM grant and its notice');
update public.privacy_consents set granted=false where subject_id=pg_temp.pc(61) and purpose='newsletter';
select is((select event from public.consent_events where contact_id=pg_temp.pc(61) order by sequence desc limit 1),'withdrawn','a shared withdrawal becomes a CRM withdrawal');
select throws_ok($$update public.privacy_consents set granted=true where subject_id=pg_temp.pc(61) and purpose='newsletter'$$,'22023',null,'a shared re-grant needs versioned evidence');
select ok(private.append_consent(pg_temp.pc(10),pg_temp.pc(61),pg_temp.pc(71),'granted','manual','subject','synthetic evidence again',pg_temp.pc(1)) is not null,'a new CRM grant');
select ok(private.append_consent(pg_temp.pc(10),pg_temp.pc(61),pg_temp.pc(71),'withdrawn','manual','subject',null,pg_temp.pc(1)) is not null,'a CRM withdrawal');
select is((select granted from public.privacy_consents where subject_id=pg_temp.pc(61) and purpose='newsletter'),false,'a CRM withdrawal reaches the shared record');
select ok(private.append_consent(pg_temp.pc(10),pg_temp.pc(61),pg_temp.pc(71),'granted','manual','subject','synthetic evidence third',pg_temp.pc(1)) is not null,'granted once more');
update public.contacts set anonymised_at=now() where id=pg_temp.pc(61);
select is((select granted from public.privacy_consents where subject_id=pg_temp.pc(61) and purpose='newsletter'),false,'contact erasure withdraws the shared record');
select lives_ok(format($$insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref) values(%L,%L,'newsletter',true,true,'synthetic other module')$$,
  pg_temp.pc(10),pg_temp.pc(62)),'a subject outside CRM keeps its own consent flow');

select * from finish();
rollback;
