begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.vc(n int) returns uuid language sql immutable as $$
  select ('c3320000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.vc_as(n int) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',json_build_object('sub',pg_temp.vc(n),'role','authenticated','aal','aal1')::text,true);
end $$;
create function pg_temp.vc_date() returns date language sql stable as $$
  select (now() at time zone 'Asia/Bangkok')::date-1;
$$;
create function pg_temp.vc_note(a uuid default null,t text default 'general') returns uuid language sql as $$
  select public.create_clinic_visit_note(pg_temp.vc(10),pg_temp.vc(30),pg_temp.vc_date(),null,t,'linked-note-needle','','','',a);
$$;
insert into auth.users(id) select pg_temp.vc(n) from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.vc(10),'Synthetic SOAP Completion Clinic','synthetic-soap-completion'),
  (pg_temp.vc(11),'Synthetic Other SOAP Clinic','synthetic-other-soap');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.vc(10),pg_temp.vc(1),'owner'),(pg_temp.vc(10),pg_temp.vc(2),'member'),
  (pg_temp.vc(10),pg_temp.vc(3),'member'),(pg_temp.vc(10),pg_temp.vc(4),'member'),
  (pg_temp.vc(10),pg_temp.vc(5),'admin'),(pg_temp.vc(11),pg_temp.vc(6),'owner');
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.vc(10),pg_temp.vc(2),'practitioner'),(pg_temp.vc(10),pg_temp.vc(3),'clinic_staff'),(pg_temp.vc(10),pg_temp.vc(4),'practitioner');
insert into public.org_settings(org_id,business_type) values(pg_temp.vc(10),'clinic');
insert into public.health_records(org_id,id,hn,display_name,summary) values
  (pg_temp.vc(10),pg_temp.vc(30),'HN-000332','Synthetic SOAP Patient','Synthetic chart'),
  (pg_temp.vc(10),pg_temp.vc(31),'HN-000333','Synthetic Other Patient','Synthetic other chart');
insert into public.health_care_team(org_id,record_id,user_id) values(pg_temp.vc(10),pg_temp.vc(30),pg_temp.vc(2));
insert into public.clients(org_id,id,name) values
  (pg_temp.vc(10),pg_temp.vc(40),'Synthetic linked patient'),(pg_temp.vc(10),pg_temp.vc(41),'Synthetic different patient'),
  (pg_temp.vc(11),pg_temp.vc(42),'Synthetic foreign patient');
insert into public.clinic_patients(org_id,id,hn,profile_ciphertext,erase_after)
  values(pg_temp.vc(10),pg_temp.vc(20),1,'p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24),now()+interval '1 year'),
    (pg_temp.vc(10),pg_temp.vc(21),2,'p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24),now()+interval '1 year');
insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by)
  values(pg_temp.vc(10),'clinic_care',365,true,'synthetic-soap-policy',pg_temp.vc(1));
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
  values(pg_temp.vc(10),pg_temp.vc(20),'clinic_care',true,true,'synthetic-soap-notice');
insert into public.clinic_fhir_permissions(org_id,user_id,can_export,can_import)
  values(pg_temp.vc(10),pg_temp.vc(2),true,true);
insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values(pg_temp.vc(10),pg_temp.vc(20),pg_temp.vc(30),pg_temp.vc(40));
insert into public.clinic_services(org_id,id,name,slot_minutes) values
  (pg_temp.vc(10),pg_temp.vc(50),'Synthetic consultation',30),(pg_temp.vc(11),pg_temp.vc(51),'Synthetic foreign consultation',30);
insert into public.clinic_appointments(org_id,id,client_id,practitioner_id,service_id,starts_at,ends_at,status) values
  (pg_temp.vc(10),pg_temp.vc(60),pg_temp.vc(40),pg_temp.vc(2),pg_temp.vc(50),(pg_temp.vc_date()+time '09:00') at time zone 'Asia/Bangkok',(pg_temp.vc_date()+time '09:30') at time zone 'Asia/Bangkok','completed'),
  (pg_temp.vc(10),pg_temp.vc(61),pg_temp.vc(41),pg_temp.vc(2),pg_temp.vc(50),(pg_temp.vc_date()+time '10:00') at time zone 'Asia/Bangkok',(pg_temp.vc_date()+time '10:30') at time zone 'Asia/Bangkok','booked'),
  (pg_temp.vc(10),pg_temp.vc(62),pg_temp.vc(40),pg_temp.vc(2),pg_temp.vc(50),(pg_temp.vc_date()+time '11:00') at time zone 'Asia/Bangkok',(pg_temp.vc_date()+time '11:30') at time zone 'Asia/Bangkok','cancelled'),
  (pg_temp.vc(11),pg_temp.vc(63),pg_temp.vc(42),pg_temp.vc(6),pg_temp.vc(51),(pg_temp.vc_date()+time '12:00') at time zone 'Asia/Bangkok',(pg_temp.vc_date()+time '12:30') at time zone 'Asia/Bangkok','booked');

select ok(not has_table_privilege('authenticated','public.clinic_note_templates','select'),'templates have no direct table access');
select ok(not has_function_privilege('authenticated','public.attest_clinic_native_attachment(uuid,uuid,uuid,uuid,bigint,text,boolean)','execute'),'practitioners cannot attest a native file');
select ok(not has_function_privilege('anon','public.list_clinic_visit_notes(uuid,uuid,integer,text)','execute'),'anonymous callers cannot use paged search');
select ok(not has_function_privilege('service_role','public.list_clinic_visit_notes(uuid,uuid,integer,text)','execute'),'the storage service cannot read notes');
select is((select count(*) from pg_catalog.pg_attribute a left join public.privacy_classification p on p.table_name='clinic_note_templates' and p.column_name=a.attname
  where a.attrelid='public.clinic_note_templates'::regclass and a.attnum>0 and not a.attisdropped and p.table_name is null),0::bigint,'template columns are classified');

set local role authenticated;
select pg_temp.vc_as(1);
select is(public.save_clinic_note_template(pg_temp.vc(10),'workspace_synthetic','แม่แบบทดสอบ','Synthetic template',
  '{"subjective":"Synthetic template prompt","objective":"","assessment":"","plan":""}',true),'workspace_synthetic','owner creates bilingual template');
select throws_ok($$select public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'')$$,'42501','Visit notes need a clinical role','template administration does not grant owner note access');
select pg_temp.vc_as(2);
select is(jsonb_array_length(public.list_clinic_note_templates(pg_temp.vc(10))),1,'practitioner sees active workspace templates');
select throws_ok($$select public.save_clinic_note_template(pg_temp.vc(10),'workspace_synthetic','ทดสอบ','Synthetic','{}',true)$$,'42501',null,'practitioner cannot manage workspace templates');
select is(jsonb_array_length(public.list_clinic_note_appointments(pg_temp.vc(10),pg_temp.vc(30))),1,'only linked attended or booked appointments are offered');
select throws_ok($$select pg_temp.vc_note(pg_temp.vc(61))$$,'22023','Appointment does not match this chart and visit','an appointment for a different client is refused');
select throws_ok($$select pg_temp.vc_note(pg_temp.vc(63))$$,'22023','Appointment does not match this chart and visit','an appointment from another workspace is refused');
select throws_ok($$select pg_temp.vc_note(pg_temp.vc(62))$$,'22023','Appointment does not match this chart and visit','a cancelled appointment is refused');
select throws_ok($$select public.create_clinic_visit_note(pg_temp.vc(10),pg_temp.vc(30),pg_temp.vc_date()-1,null,'general','Synthetic','','','',pg_temp.vc(60))$$,'22023',null,'the visit date must match the appointment date');
select set_config('vc.note',pg_temp.vc_note(pg_temp.vc(60),'workspace_synthetic')::text,true);
select lives_ok($$select public.clinic_fhir_command(pg_temp.vc(10),pg_temp.vc(20),'link',jsonb_build_object('recordId',pg_temp.vc(30)))$$,'repeating a partial chart link preserves the appointment client');
select lives_ok($$select public.clinic_fhir_command(pg_temp.vc(10),pg_temp.vc(20),'link',jsonb_build_object('clientId',pg_temp.vc(40)))$$,'repeating a partial client link preserves the chart');
select throws_ok($$select public.clinic_fhir_command(pg_temp.vc(10),pg_temp.vc(20),'link',jsonb_build_object('clientId',pg_temp.vc(41)))$$,'22023',null,'partial source updates cannot reassign a linked note client');
select is(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'linked-note-needle')->'notes'->0->>'appointmentId',pg_temp.vc(60)::text,'the selected appointment stays on the note');
select pg_temp.vc_as(4);
select throws_ok($$select public.list_clinic_note_appointments(pg_temp.vc(10),pg_temp.vc(30))$$,'42501',null,'an unrelated practitioner cannot inspect chart appointments');
select pg_temp.vc_as(3);
select throws_ok($$select public.list_clinic_note_templates(pg_temp.vc(10))$$,'42501',null,'clinic staff cannot read note templates');
select throws_ok($$select public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'needle')$$,'42501',null,'clinic staff cannot search notes');
select pg_temp.vc_as(5);
select is(public.save_clinic_note_template(pg_temp.vc(10),'workspace_synthetic','แม่แบบทดสอบ','Synthetic changed',
  '{"subjective":"Changed prompt","objective":"","assessment":"","plan":""}',false),'workspace_synthetic','admin can edit and retire a workspace template');
select is(jsonb_array_length(public.list_clinic_note_templates(pg_temp.vc(10))),1,'admin can still manage retired templates');
select pg_temp.vc_as(2);
select is(public.list_clinic_note_templates(pg_temp.vc(10)),'[]'::jsonb,'retired templates are not offered to practitioners');
select throws_ok($$select pg_temp.vc_note(null,'workspace_synthetic')$$,'22023',null,'retired templates cannot be used for new notes');
select is(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'linked-note-needle')->'notes'->0->'versions'->0->>'subjective','linked-note-needle','template edits never rewrite stored note text');
select throws_ok($$select public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),-1,'')$$,'22023',null,'negative page offsets are rejected');
select throws_ok($$select public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,repeat('x',201))$$,'22023',null,'oversized search input is rejected');
select is(public.amend_clinic_visit_note(pg_temp.vc(10),current_setting('vc.note')::uuid,'Synthetic correction','amended-note-needle','','',''),2,'an amendment adds a version');
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'linked-note-needle')->'notes'),1,'search finds historical SOAP text');
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'amended-note-needle')->'notes'),1,'search finds current SOAP text');
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'%')->'notes'),0,'search treats wildcard characters literally');

reset role;
select throws_ok($$update public.clinic_fhir_links set client_id=pg_temp.vc(41) where org_id=pg_temp.vc(10)$$,'22023','A linked note keeps its patient identity','the patient link cannot reassign a historical note');
select throws_ok($$update public.clinic_fhir_links set record_id=pg_temp.vc(31) where org_id=pg_temp.vc(10)$$,'22023',null,'the chart link cannot reassign a historical note');
select throws_ok($$update public.clinic_fhir_links set patient_id=pg_temp.vc(21) where org_id=pg_temp.vc(10)$$,'22023',null,'the registry link cannot reassign a historical note');
select lives_ok($$delete from public.clinic_fhir_links where org_id=pg_temp.vc(10)$$,'source mapping deletion remains available for registry erasure');
select throws_ok($$insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values(pg_temp.vc(10),pg_temp.vc(21),pg_temp.vc(30),pg_temp.vc(40))$$,'22023',null,'delete and relink cannot assign historical notes to a different registry patient');
select throws_ok($$insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values(pg_temp.vc(10),pg_temp.vc(20),pg_temp.vc(30),pg_temp.vc(41))$$,'22023',null,'delete and relink cannot assign historical notes to a different appointment client');
select throws_ok($$insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values(pg_temp.vc(10),pg_temp.vc(21),pg_temp.vc(31),pg_temp.vc(40))$$,'22023',null,'a different chart cannot export the original client appointments for another patient');
select throws_ok($$insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values(pg_temp.vc(10),pg_temp.vc(21),null,pg_temp.vc(40))$$,'22023',null,'omitting a chart cannot export the original client appointments for another patient');
select lives_ok($$insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values(pg_temp.vc(10),pg_temp.vc(20),pg_temp.vc(30),pg_temp.vc(40))$$,'an identical source mapping can be restored');
select throws_ok($$update public.clinic_appointments set client_id=pg_temp.vc(41) where org_id=pg_temp.vc(10) and id=pg_temp.vc(60)$$,'22023',null,'an appointment client cannot change after note linkage');
select throws_ok($$update public.clinic_appointments set starts_at=starts_at+interval '1 day',ends_at=ends_at+interval '1 day' where org_id=pg_temp.vc(10) and id=pg_temp.vc(60)$$,'22023',null,'a linked appointment cannot move to another visit day');
select lives_ok($$update public.clinic_appointments set starts_at=starts_at+interval '1 hour',ends_at=ends_at+interval '1 hour' where org_id=pg_temp.vc(10) and id=pg_temp.vc(60)$$,'same-day appointment corrections preserve the note date');
select ok(not exists(select 1 from public.audit_log where org_id=pg_temp.vc(10) and (summary like '%needle%' or meta::text like '%needle%')),'audit entries omit note and search text');

set local role authenticated;
select pg_temp.vc_as(2);
select throws_ok($$select public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(70),'synthetic-scan.pdf',8,'application/pdf')$$,'22023','The stored attachment is missing or does not match','metadata alone cannot certify a missing object');
select throws_ok($$select public.attest_clinic_native_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(70),pg_temp.vc(2),8,'application/pdf',true)$$,'42501',null,'an authenticated caller cannot forge native publication proof');
insert into storage.objects(bucket_id,name,owner_id,metadata) values
  ('clinic-note-attachments',pg_temp.vc(10)::text||'/'||current_setting('vc.note')||'/'||pg_temp.vc(70)::text,pg_temp.vc(2)::text,'{"size":9,"mimetype":"application/pdf"}');
select throws_ok($$select public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(70),'synthetic-scan.pdf',8,'application/pdf')$$,'22023',null,'the stored size must match');
reset role;
update storage.objects set metadata='{"size":8,"mimetype":"image/png"}' where bucket_id='clinic-note-attachments' and name like '%/'||pg_temp.vc(70)::text;
set local role authenticated;
select throws_ok($$select public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(70),'synthetic-scan.pdf',8,'application/pdf')$$,'22023',null,'the stored MIME type must match');
reset role;
update storage.objects set metadata='{"size":8,"mimetype":"application/pdf"}',owner_id=pg_temp.vc(4)::text where bucket_id='clinic-note-attachments' and name like '%/'||pg_temp.vc(70)::text;
set local role authenticated;
select throws_ok($$select public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(70),'synthetic-scan.pdf',8,'application/pdf')$$,'22023',null,'the stored owner must match');
reset role;
update storage.objects set owner_id=pg_temp.vc(2)::text where bucket_id='clinic-note-attachments' and name like '%/'||pg_temp.vc(70)::text;
set local role authenticated;
select is(public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(70),'synthetic-scan.pdf',8,'application/pdf'),pg_temp.vc(70),'matching stored object registers successfully');
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'synthetic-scan')->'notes'),1,'search includes attachment filenames');
set local role service_role;
select lives_ok($$select public.attest_clinic_native_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(71),pg_temp.vc(2),8,'application/pdf',true)$$,'server attests verified native bytes');
set local role authenticated;
select is(public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(71),'synthetic-native.pdf',8,'application/pdf'),pg_temp.vc(71),'native proof supports registration without an object-storage row');
reset role;
select is((select count(*) from private.clinic_native_attachment_proofs where org_id=pg_temp.vc(10)),0::bigint,'successful native registration consumes its proof');

set local role service_role;
select public.attest_clinic_native_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(72),pg_temp.vc(4),8,'application/pdf',true);
set local role authenticated;
select throws_ok($$select public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(72),'synthetic-native.pdf',8,'application/pdf')$$,'22023',null,'native proof is bound to the verified actor');
reset role;
update private.clinic_native_attachment_proofs set actor_id=pg_temp.vc(2),created_at=now()-interval '11 minutes' where org_id=pg_temp.vc(10) and id=pg_temp.vc(72);
set local role authenticated;
select throws_ok($$select public.add_clinic_note_attachment(pg_temp.vc(10),current_setting('vc.note')::uuid,pg_temp.vc(72),'synthetic-native.pdf',8,'application/pdf')$$,'22023',null,'expired native proof cannot certify a file');

select public.create_clinic_visit_note(pg_temp.vc(10),pg_temp.vc(30),pg_temp.vc_date(),null,'general','pagination-needle','','','') from generate_series(1,101);
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'pagination-needle')->'notes'),100,'search returns the first bounded page');
select is((public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),0,'pagination-needle')->>'nextOffset')::int,100,'search exposes the next page');
select is(jsonb_array_length(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),100,'pagination-needle')->'notes'),1,'the next page contains the final note');
select is(public.list_clinic_visit_notes(pg_temp.vc(10),pg_temp.vc(30),100,'pagination-needle')->'nextOffset','null'::jsonb,'the final page explicitly ends pagination');

select * from finish();
rollback;
