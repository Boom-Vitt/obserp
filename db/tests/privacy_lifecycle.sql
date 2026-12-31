begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.pl_id(n int) returns uuid language sql immutable as $$
  select ('bc349100-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.pl_cipher(v int default 1) returns text language sql immutable as $$
  select 'p1.'||v||'.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24);
$$;
insert into auth.users(id) select pg_temp.pl_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.pl_id(10),'Synthetic Lifecycle Clinic','synthetic-lifecycle-clinic'),
  (pg_temp.pl_id(11),'Synthetic Other Workspace','synthetic-lifecycle-other');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.pl_id(10),pg_temp.pl_id(1),'owner'),(pg_temp.pl_id(10),pg_temp.pl_id(2),'admin'),
  (pg_temp.pl_id(10),pg_temp.pl_id(3),'member'),(pg_temp.pl_id(11),pg_temp.pl_id(4),'owner');
insert into public.org_settings(org_id,business_type,data_access_log_scope) values(pg_temp.pl_id(10),'general','off')
  on conflict(org_id) do update set business_type='general',data_access_log_scope='off';
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.pl_id(10),pg_temp.pl_id(3),'practitioner');

insert into public.health_records(org_id,id,hn,display_name,summary) values
  (pg_temp.pl_id(10),pg_temp.pl_id(50),'HN-000001','Synthetic Patient','Synthetic chart');
insert into public.health_care_team(org_id,record_id,user_id) values(pg_temp.pl_id(10),pg_temp.pl_id(50),pg_temp.pl_id(3));
insert into public.hr_ssf_employees(org_id,id,employee_code,full_name,ssf_number,hire_date) values
  (pg_temp.pl_id(10),pg_temp.pl_id(60),'SYNTHETIC-01','Synthetic Employee','0000000000001','2090-01-01');
insert into public.hr_employee_documents(org_id,id,employee_id,metadata,ciphertext) values
  (pg_temp.pl_id(10),pg_temp.pl_id(61),pg_temp.pl_id(60),pg_temp.pl_cipher(),replace(pg_temp.pl_cipher(),'p1.','p2.'));

select ok(not has_function_privilege('authenticated','public.privacy_rotation_batch(uuid,uuid,text,integer)','execute'),'sessions cannot obtain installation maintenance batches');
select ok(not has_function_privilege('authenticated','public.privacy_rotation_commit(uuid,uuid,jsonb,text,text)','execute'),'sessions cannot replace encrypted records');
select ok(not has_function_privilege('anon','public.privacy_key_inventory(uuid,uuid)','execute'),'anonymous key inventory denied');
select ok(not has_table_privilege('service_role','private.privacy_encrypted_fields','select'),'service role cannot bypass the bounded maintenance API');

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pl_id(1),'role','authenticated','aal','aal1')::text,true);
select public.privacy_command(pg_temp.pl_id(10),'consent',jsonb_build_object('subjectId',pg_temp.pl_id(20),'purpose','example_care','granted',true,'explicit',true,'noticeRef','synthetic-notice'));
select public.privacy_command(pg_temp.pl_id(10),'retention','{"purpose":"example_care","days":30,"healthReviewed":true,"reviewRef":"synthetic-policy"}');
select public.privacy_command(pg_temp.pl_id(10),'write',jsonb_build_object('id',pg_temp.pl_id(30),'subjectId',pg_temp.pl_id(20),'purpose','example_care','classification','health','ciphertext',pg_temp.pl_cipher()));
select public.privacy_command(pg_temp.pl_id(10),'write',jsonb_build_object('id',pg_temp.pl_id(31),'subjectId',pg_temp.pl_id(20),'purpose','example_care','classification','health','ciphertext',pg_temp.pl_cipher()));
select public.privacy_command(pg_temp.pl_id(10),'hold',jsonb_build_object('id',pg_temp.pl_id(31),'held',true,'reviewRef','synthetic-hold'));
select public.privacy_command(pg_temp.pl_id(10),'read',jsonb_build_object('id',pg_temp.pl_id(30)));
select is((select count(*) from public.security_events where org_id=pg_temp.pl_id(10) and source='data_access' and target_type='privacy_vault'),1::bigint,'vault read reaches shared trail even when general workspace logging is off');
select is((select meta from public.security_events where org_id=pg_temp.pl_id(10) and target_type='privacy_vault'),'{"fields":["value"]}'::jsonb,'vault trail contains field names only');
select public.set_business_type(pg_temp.pl_id(10),'clinic','general',false);
select is((select data_access_log_scope from public.org_settings where org_id=pg_temp.pl_id(10)),'all','selecting Clinic enables all read logging');
select throws_ok($$select public.set_data_access_log_scope(pg_temp.pl_id(10),'off')$$,'22023',null,'Clinic cannot disable read audit');
select throws_ok($$select public.set_data_access_log_scope(pg_temp.pl_id(10),'sensitive')$$,'22023',null,'Clinic cannot exclude personal reads');
select public.set_business_type(pg_temp.pl_id(10),'hospital','clinic',false);
select is((select data_access_log_scope from public.org_settings where org_id=pg_temp.pl_id(10)),'all','Hospital preserves the all-read floor');
select public.privacy_command(pg_temp.pl_id(10),'retention','{"purpose":"clinic_care","days":30,"healthReviewed":true,"reviewRef":"synthetic-clinic-policy"}');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pl_id(3),'role','authenticated','aal','aal1')::text,true);
select public.clinic_patient_command(pg_temp.pl_id(10),'create',jsonb_build_object('id',pg_temp.pl_id(40),'explicitConsent',true,'noticeRef','synthetic-notice','profileCiphertext',pg_temp.pl_cipher(),'healthCiphertext',pg_temp.pl_cipher()));
select public.clinic_patient_command(pg_temp.pl_id(10),'read',jsonb_build_object('id',pg_temp.pl_id(40)));
select public.clinic_patient_command(pg_temp.pl_id(10),'create',jsonb_build_object('id',pg_temp.pl_id(41),'explicitConsent',true,'noticeRef','synthetic-notice','profileCiphertext',pg_temp.pl_cipher()));
select lives_ok($$select public.read_health_record(pg_temp.pl_id(10),pg_temp.pl_id(50))$$,'care-team chart read uses its original authorization');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pl_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select count(*) from public.security_events where org_id=pg_temp.pl_id(10) and target_type='clinic_patient'),1::bigint,'direct clinical RPC writes exactly one shared reveal event');
select is((select meta from public.security_events where org_id=pg_temp.pl_id(10) and target_type='clinic_patient'),'{"fields":["profile","health"]}'::jsonb,'clinical reveal records no field values');
select is((select count(*) from public.security_events where org_id=pg_temp.pl_id(10) and target_type='health_record'),1::bigint,'emergency chart source reaches the shared audit trail');

reset role;
insert into public.clinic_fhir_resources(org_id,patient_id,resource_type,resource_id,ciphertext) values
  (pg_temp.pl_id(10),pg_temp.pl_id(40),'Observation','synthetic-shared-id',pg_temp.pl_cipher()),
  (pg_temp.pl_id(10),pg_temp.pl_id(41),'Observation','synthetic-shared-id',pg_temp.pl_cipher()),
  (pg_temp.pl_id(10),pg_temp.pl_id(40),'Condition','synthetic-shared-id',pg_temp.pl_cipher());
create function pg_temp.pl_reject_access() returns trigger language plpgsql as $$
begin if new.source='data_access' then raise exception 'Synthetic shared audit failure'; end if; return new; end $$;
create trigger synthetic_shared_audit_failure before insert on public.security_events for each row execute function pg_temp.pl_reject_access();
set local role authenticated;
select throws_ok($$select public.privacy_command(pg_temp.pl_id(10),'read',jsonb_build_object('id',pg_temp.pl_id(30)))$$,'P0001','Synthetic shared audit failure','shared audit failure blocks vault RPC response');
select is((select count(*) from public.audit_log where org_id=pg_temp.pl_id(10) and entity='privacy_vault' and action='read'),1::bigint,'failed shared audit rolls back original read event');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pl_id(3),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.clinic_patient_command(pg_temp.pl_id(10),'read',jsonb_build_object('id',pg_temp.pl_id(40)))$$,'P0001','Synthetic shared audit failure','shared audit failure also blocks clinical RPC');
select throws_ok($$select public.read_health_record(pg_temp.pl_id(10),pg_temp.pl_id(50))$$,'P0001','Synthetic shared audit failure','shared audit failure blocks the independent chart-read source');
reset role;
select is((select count(*) from public.personal_access_log where org_id=pg_temp.pl_id(10)),1::bigint,'shared audit failure rolls back the original chart log');
drop trigger synthetic_shared_audit_failure on public.security_events;

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pl_id(1),'role','authenticated','aal','aal1')::text,true);
select public.privacy_command(pg_temp.pl_id(10),'retention','{"purpose":"example_care","days":1,"healthReviewed":true,"reviewRef":"synthetic-short-policy"}');
select is(public.reschedule_privacy_retention(pg_temp.pl_id(10),'example_care','synthetic-reschedule',1),1,'reviewed rescheduling respects batch size');
select is(public.reschedule_privacy_retention(pg_temp.pl_id(10),'example_care','synthetic-reschedule',1),1,'second batch resumes remaining rows');
select is(public.reschedule_privacy_retention(pg_temp.pl_id(10),'example_care','synthetic-reschedule',1),0,'rescheduling is idempotent');
select throws_ok($$select public.reschedule_privacy_retention(pg_temp.pl_id(11),'example_care','synthetic-review')$$,'42501',null,'rescheduling cannot cross workspaces');
select throws_ok($$select public.reschedule_privacy_retention(pg_temp.pl_id(10),'example_care','',100)$$,'22023',null,'rescheduling requires approval evidence');
select public.privacy_command(pg_temp.pl_id(10),'retention','{"purpose":"example_care","days":60,"healthReviewed":true,"reviewRef":"synthetic-long-policy"}');
select is(public.reschedule_privacy_retention(pg_temp.pl_id(10),'example_care','synthetic-no-extension',100),0,'later policies never extend retained data');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pl_id(3),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.reschedule_privacy_retention(pg_temp.pl_id(10),'example_care','synthetic-review')$$,'42501',null,'members cannot approve expiry changes');
reset role;
select is((select count(*) from public.privacy_vault where org_id=pg_temp.pl_id(10) and legal_hold),1::bigint,'rescheduling preserves the hold');
select ok((select bool_and(erase_after=created_at+interval '1 day') from public.privacy_vault where org_id=pg_temp.pl_id(10)),'each shortened expiry uses its own collection timestamp');

update public.memberships set deactivated_at=now() where org_id=pg_temp.pl_id(10) and user_id=pg_temp.pl_id(2);
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.pl_id(2),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.reschedule_privacy_retention(pg_temp.pl_id(10),'example_care','synthetic-review')$$,'42501',null,'inactive administrators cannot reschedule expiry');
reset role;
set local role service_role;
select set_config('request.jwt.claims','{"role":"service_role"}',true);
select throws_ok($$select public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(2),'2',10)$$,'42501',null,'inactive administrators cannot start rotation');
select throws_ok($$select public.privacy_key_inventory(pg_temp.pl_id(10),pg_temp.pl_id(2))$$,'42501',null,'inactive administrators cannot obtain inventory');
select throws_ok($$select public.privacy_rotation_commit(pg_temp.pl_id(10),pg_temp.pl_id(2),'{}',pg_temp.pl_cipher(2),'2')$$,'42501',null,'deactivation before commit blocks ciphertext replacement');
select throws_ok($$select public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(1),'../2',10)$$,'22023',null,'rotation key versions cannot contain paths');
select throws_ok($$select public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(1),'2',11)$$,'22023',null,'rotation batches are bounded');
select is(jsonb_array_length(public.privacy_rotation_batch(pg_temp.pl_id(11),pg_temp.pl_id(4),'2',10)),0,'rotation batch is workspace scoped');
select is(jsonb_array_length(public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(1),'2',1)),1,'rotation obeys requested limit');
select set_config('test.rotation_item',(public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(1),'2',1)->0)::text,true);
select is(public.privacy_rotation_commit(pg_temp.pl_id(10),pg_temp.pl_id(1),current_setting('test.rotation_item')::jsonb,pg_temp.pl_cipher(2),'2'),true,'verified envelope replacement succeeds');
select is(public.privacy_rotation_commit(pg_temp.pl_id(10),pg_temp.pl_id(1),current_setting('test.rotation_item')::jsonb,pg_temp.pl_cipher(2),'2'),false,'stale compare-and-swap cannot overwrite another rotation');
select throws_ok($$select public.privacy_rotation_commit(pg_temp.pl_id(10),pg_temp.pl_id(1),current_setting('test.rotation_item')::jsonb,pg_temp.pl_cipher(2),'3')$$,'22023',null,'commit refuses a mismatched key version');
select throws_ok($$select public.privacy_rotation_commit(pg_temp.pl_id(10),pg_temp.pl_id(1),
  (select value from jsonb_array_elements(public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(1),'2',10)) where value->>'source'='employee_document'),pg_temp.pl_cipher(2),'2')$$,'22023',null,'binary document rotation must preserve p2 format');
select ok((select bool_and(public.privacy_rotation_commit(pg_temp.pl_id(10),pg_temp.pl_id(1),value,
  case when value->>'source'='employee_document' then replace(pg_temp.pl_cipher(2),'p1.','p2.') else pg_temp.pl_cipher(2) end,'2'))
  from jsonb_array_elements(public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(1),'2',10))), 'every encrypted source uses its own matching compare-and-swap');
select is(jsonb_array_length(public.privacy_rotation_batch(pg_temp.pl_id(10),pg_temp.pl_id(1),'2',10)),0,'all six encrypted source kinds rotate without leaving old rows');
select ok(not (public.privacy_key_inventory(pg_temp.pl_id(10),pg_temp.pl_id(1))::text like '%ciphertext%'),'key inventory exposes counts without encrypted payloads');
reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.pl_id(10) and entity='privacy_rotation'),10::bigint,'rotation adds a payload-free event');
select is((select count(*) from public.clinic_fhir_resources where org_id=pg_temp.pl_id(10) and ciphertext=pg_temp.pl_cipher(2)),3::bigint,'same FHIR resource id across subjects and types rotates each distinct binding');
select is((select split_part(ciphertext,'.',1) from public.hr_employee_documents where id=pg_temp.pl_id(61)),'p2','employee document keeps its binary envelope format');
select is((select count(*) from public.audit_log where org_id=pg_temp.pl_id(10) and entity='privacy_rotation' and actor_id=pg_temp.pl_id(1)),10::bigint,'each rotation records the initiating administrator');
select ok(not exists(select 1 from public.audit_log where org_id=pg_temp.pl_id(10) and entity='privacy_rotation' and meta::text like '%p1.%'),'rotation audit never copies envelopes');

update public.privacy_vault set erase_after=now()-interval '1 day' where org_id=pg_temp.pl_id(10);
set local role service_role;
select is(public.purge_privacy_vault(100),1,'scheduled erase removes due unheld fake payload after rescheduling');
select is(public.purge_privacy_vault(100),0,'scheduled erase remains idempotent');
reset role;
select is((select count(*) from public.privacy_vault where org_id=pg_temp.pl_id(10)),1::bigint,'held fake payload remains retained');
select * from finish();
rollback;
