begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.dc_id(n integer) returns uuid language sql immutable as $$
  select ('d5c00000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.dc_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.dc_id(n),'role','authenticated','aal','aal1')::text,true);
$$;
create function pg_temp.dc_request(kind text) returns uuid language sql as $$
  select (public.dsr_command(pg_temp.dc_id(10),'create',jsonb_build_object('type',kind,'receivedOn','2027-03-01','channel','Synthetic intake',
    'subject',jsonb_build_object('name','Suda Sample','email','suda@example.com')))->>'id')::uuid;
$$;
create function pg_temp.dc_patient(n integer) returns jsonb language sql as $$
  select jsonb_build_object('id',pg_temp.dc_id(n),'explicitConsent',true,'noticeRef','synthetic-notice',
    'profileCiphertext','p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24));
$$;
insert into auth.users(id) select pg_temp.dc_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.dc_id(10),'Synthetic DSR clinic','synthetic-dsr-clinic'),(pg_temp.dc_id(11),'Synthetic other clinic','synthetic-dsr-other-clinic');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.dc_id(10),pg_temp.dc_id(1),'owner'),(pg_temp.dc_id(10),pg_temp.dc_id(2),'member'),
  (pg_temp.dc_id(10),pg_temp.dc_id(3),'member'),(pg_temp.dc_id(11),pg_temp.dc_id(4),'owner');
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.dc_id(10),pg_temp.dc_id(2),'clinic_staff'),(pg_temp.dc_id(11),pg_temp.dc_id(4),'clinic_staff');
insert into public.org_settings(org_id,business_type) values (pg_temp.dc_id(10),'clinic'),(pg_temp.dc_id(11),'clinic')
  on conflict(org_id) do update set business_type=excluded.business_type;
insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by) values
  (pg_temp.dc_id(10),'clinic_care',365,true,'synthetic-policy',pg_temp.dc_id(1)),
  (pg_temp.dc_id(11),'clinic_care',365,true,'synthetic-policy',pg_temp.dc_id(4));

select ok(not has_function_privilege('authenticated','private.dsr_command_core(uuid,text,jsonb)','execute'),'core command is reachable only through the public boundary');
select ok(not has_function_privilege('anon','public.dsr_command(uuid,text,jsonb)','execute'),'anonymous callers stay denied');
select ok(not has_function_privilege('service_role','public.dsr_command(uuid,text,jsonb)','execute'),'service role stays denied');
select is((select count(*) from public.privacy_classification where table_name='dsr_requests' and column_name='clinic_patients'),1::bigint,'link column is classified');

set local role authenticated;
select pg_temp.dc_as(2);
select is(public.clinic_patient_command(pg_temp.dc_id(10),'create',pg_temp.dc_patient(21))->>'hn','1','synthetic patient HN 1');
select is(public.clinic_patient_command(pg_temp.dc_id(10),'create',pg_temp.dc_patient(22))->>'hn','2','synthetic patient HN 2');
select pg_temp.dc_as(4);
select is(public.clinic_patient_command(pg_temp.dc_id(11),'create',pg_temp.dc_patient(23))->>'hn','1','other workspace reuses HN 1');
select is(public.clinic_patient_command(pg_temp.dc_id(11),'create',pg_temp.dc_patient(24))->>'hn','2','other workspace HN 2');
select is(public.clinic_patient_command(pg_temp.dc_id(11),'create',pg_temp.dc_patient(25))->>'hn','3','other workspace HN 3');

select pg_temp.dc_as(1);
select set_config('test.dc_access',pg_temp.dc_request('access')::text,true);
select set_config('test.dc_erasure',pg_temp.dc_request('erasure')::text,true);
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','1'))$$,
  '42501','Verified identity is required','linking needs a verified subject');
select lives_ok($$select public.dsr_command(pg_temp.dc_id(10),'verify',jsonb_build_object('id',current_setting('test.dc_access'),'status','verified','method','Synthetic check'))$$,'verify access request');
select lives_ok($$select public.dsr_command(pg_temp.dc_id(10),'verify',jsonb_build_object('id',current_setting('test.dc_erasure'),'status','verified','method','Synthetic check'))$$,'verify erasure request');
select is(public.dsr_command(pg_temp.dc_id(10),'find',jsonb_build_object('id',current_setting('test.dc_access')))#>'{modules,clinic_patients}','[]'::jsonb,'search lists no patient before linking');
select is(public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','1'))->'clinic_patients',
  jsonb_build_array(jsonb_build_object('id',pg_temp.dc_id(21),'hn','1')),'owner links a patient by HN');
select is(jsonb_array_length(public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','1'))->'clinic_patients'),1,'repeating a link does not duplicate it');
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','3'))$$,
  'P0002','Patient unavailable','another workspace''s HN cannot be linked');
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','1 or 1=1'))$$,
  '22023','Invalid DSR command','malformed HN is rejected');
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','1','patientId',pg_temp.dc_id(23)))$$,
  '22023','Invalid DSR command','callers cannot supply a patient ID');
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id','not-a-uuid','hn','1'))$$,
  '22023','Invalid DSR command value','malformed request ID is rejected');
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'unlink_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','2'))$$,
  'P0002','Patient is not linked','unlinking an unlinked HN fails');
select is(public.dsr_command(pg_temp.dc_id(10),'export',jsonb_build_object('id',current_setting('test.dc_access')))#>'{modules,clinic_patients}',
  jsonb_build_array(jsonb_build_object('id',pg_temp.dc_id(21),'hn','1')),'export lists linked record IDs only, never ciphertext');
select ok(public.dsr_command(pg_temp.dc_id(10),'export',jsonb_build_object('id',current_setting('test.dc_access')))::text !~ 'p1\.1\.','export carries no encrypted patient payload');
select is((select count(*) from public.dsr_events where request_id=current_setting('test.dc_access')::uuid and action='link_patient' and detail=jsonb_build_object('patientId',pg_temp.dc_id(21))),2::bigint,'each link writes request history without the HN');
select is((select count(*) from public.audit_log where entity='dsr_request' and entity_id=current_setting('test.dc_access')::uuid and action='link_patient'),2::bigint,'each link writes an audit entry');
select is(public.dsr_command(pg_temp.dc_id(10),'unlink_patient',jsonb_build_object('id',current_setting('test.dc_access'),'hn','1'))->'clinic_patients','[]'::jsonb,'owner unlinks a patient');
select is((select detail from public.dsr_events where request_id=current_setting('test.dc_access')::uuid and action='unlink_patient'),jsonb_build_object('patientId',pg_temp.dc_id(21)),'unlink history names the record');

select pg_temp.dc_as(3);
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_erasure'),'hn','1'))$$,
  '42501','DSR access denied','members cannot link patients');
select pg_temp.dc_as(2);
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_erasure'),'hn','1'))$$,
  '42501','DSR access denied','clinic staff without owner or admin cannot link patients');
select pg_temp.dc_as(4);
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_erasure'),'hn','1'))$$,
  '42501','DSR access denied','another workspace''s owner cannot link patients');

select pg_temp.dc_as(1);
select lives_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_erasure'),'hn','2'))$$,'link a patient to the erasure request');
select set_config('test.dc_report',public.dsr_command(pg_temp.dc_id(10),'erase',jsonb_build_object('id',current_setting('test.dc_erasure'),'confirmed',true))::text,true);
select is((select jsonb_build_object('action',value->'action','count',value->'count') from jsonb_array_elements(current_setting('test.dc_report')::jsonb->'modules') where value->>'module'='clinic_patients'),
  '{"action":"kept","count":1}'::jsonb,'erasure reports the registry record as kept');
select ok((select value->>'reason' from jsonb_array_elements(current_setting('test.dc_report')::jsonb->'modules') where value->>'module'='clinic_patients') like '%retention policy%','kept record states why');
select is((select erasure_result from public.dsr_requests where id=current_setting('test.dc_erasure')::uuid),current_setting('test.dc_report')::jsonb,'kept reason is stored with the erasure result');
select is(public.dsr_command(pg_temp.dc_id(10),'erase',jsonb_build_object('id',current_setting('test.dc_erasure'),'confirmed',true)),current_setting('test.dc_report')::jsonb,'repeating erasure does not duplicate the kept entry');
select is((select count(*) from public.dsr_events where request_id=current_setting('test.dc_erasure')::uuid and action='clinic_retained'),1::bigint,'retention is recorded once in history');
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'link_patient',jsonb_build_object('id',current_setting('test.dc_erasure'),'hn','1'))$$,
  '22023','Erasure report is already recorded','links cannot change after the erasure report');
select lives_ok($$select public.dsr_command(pg_temp.dc_id(10),'close',jsonb_build_object('id',current_setting('test.dc_erasure'),'outcome','partly_fulfilled','reason','Synthetic registry retention'))$$,'close the erasure request');
select throws_ok($$select public.dsr_command(pg_temp.dc_id(10),'unlink_patient',jsonb_build_object('id',current_setting('test.dc_erasure'),'hn','2'))$$,
  '22023','DSR request is closed','closed requests keep their links');
reset role;
select is((select count(*) from public.clinic_patients where org_id=pg_temp.dc_id(10)),2::bigint,'erasure leaves registry rows in place');
select * from finish();
rollback;
