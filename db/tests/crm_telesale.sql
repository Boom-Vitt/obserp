-- Human administrator: run on a disposable migrated database with the exact runtime roles.
begin;
-- Allow the disposable runner to assume the reader; ROLLBACK restores its membership options.
do $$
begin
  execute format('grant telesale_ingest_reader to %I%s',session_user,
    case when current_setting('server_version_num')::integer>=160000 then ' with set true' else '' end);
end;
$$;
create extension if not exists pgtap with schema extensions;
grant usage on schema extensions to telesale_ingest_reader;
select no_plan();
create function pg_temp.telesale_id(n integer) returns uuid language sql immutable as $$
  select ('7e1e0000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.telesale_id(1),'telesale-owner@example.invalid',now()),
  (pg_temp.telesale_id(2),'telesale-agent@example.invalid',now()),
  (pg_temp.telesale_id(3),'telesale-teammate@example.invalid',now()),
  (pg_temp.telesale_id(4),'telesale-outsider@example.invalid',now()),
  (pg_temp.telesale_id(5),'telesale-accountant@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.telesale_id(10),'Telesale workspace','telesale-test-a'),
  (pg_temp.telesale_id(20),'Other telesale workspace','telesale-test-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.telesale_id(10),pg_temp.telesale_id(1),'owner'),
  (pg_temp.telesale_id(10),pg_temp.telesale_id(2),'member'),
  (pg_temp.telesale_id(10),pg_temp.telesale_id(3),'member'),
  (pg_temp.telesale_id(20),pg_temp.telesale_id(4),'owner'),
  (pg_temp.telesale_id(10),pg_temp.telesale_id(5),'accountant');
update public.user_roles set role_key='telesale' where org_id=pg_temp.telesale_id(10) and user_id in (pg_temp.telesale_id(2), pg_temp.telesale_id(3));
insert into public.clients(id,org_id,name,owner) values
  (pg_temp.telesale_id(100),pg_temp.telesale_id(10),'Existing CRM client',null),
  (pg_temp.telesale_id(101),pg_temp.telesale_id(10),'Second CRM client',null),
  (pg_temp.telesale_id(102),pg_temp.telesale_id(10),'Assigned CRM client',pg_temp.telesale_id(2)),
  (pg_temp.telesale_id(200),pg_temp.telesale_id(20),'Other CRM client',null);
insert into public.contacts(id,org_id,client_id,name,phone) values
  (pg_temp.telesale_id(110),pg_temp.telesale_id(10),pg_temp.telesale_id(100),'Existing CRM contact','02 123 4567'),
  (pg_temp.telesale_id(111),pg_temp.telesale_id(10),pg_temp.telesale_id(101),'Second CRM contact','0812345678'),
  (pg_temp.telesale_id(210),pg_temp.telesale_id(20),pg_temp.telesale_id(200),'Other CRM contact','029876543');
select ok((select count(*)=7 and bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in
  ('public.telesale_scripts'::regclass,'public.telesale_campaigns'::regclass,'public.telesale_queue'::regclass,'public.telesale_calls'::regclass,'public.telesale_devices'::regclass,'public.telesale_recordings'::regclass,'public.telesale_settings'::regclass)),
  'all seven telesale tables enable and force RLS');
select ok(not exists(select 1 from pg_roles where rolname='telesale_ingest_reader' and (rolsuper or rolcanlogin or rolinherit or rolbypassrls or rolcreaterole or rolcreatedb)),
  'ingestion role cannot login, inherit, manage roles or bypass RLS');

select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(1))::text,true);
set local role authenticated;
select is(private.telesale_number('02 123 4567'),'+6621234567','Thai landline numbers normalize');
select is(private.telesale_number('+66 (81) 234-5678'),'+66812345678','international Thai numbers normalize');
select is(private.telesale_number('0066812345678'),'+66812345678','international access prefix normalizes');
select is(private.telesale_number('66812345678'),'+66812345678','bare Thai country code normalizes consistently with the desk');
select is(private.telesale_number('call me'),null::text,'invalid phone text is rejected');
insert into public.telesale_scripts(id,org_id,name,body_th,body_en) values(pg_temp.telesale_id(300),pg_temp.telesale_id(10),'Opening','สวัสดี {contact_name}','Hello {contact_name}');
insert into public.telesale_campaigns(id,org_id,name,script_id) values(pg_temp.telesale_id(301),pg_temp.telesale_id(10),'Call list',pg_temp.telesale_id(300));
insert into public.telesale_queue(id,org_id,campaign_id,contact_id,agent_id) values
  (pg_temp.telesale_id(310),pg_temp.telesale_id(10),pg_temp.telesale_id(301),pg_temp.telesale_id(110),pg_temp.telesale_id(2)),
  (pg_temp.telesale_id(311),pg_temp.telesale_id(10),pg_temp.telesale_id(301),pg_temp.telesale_id(111),pg_temp.telesale_id(3));
insert into public.telesale_settings(org_id,retention_days) values(pg_temp.telesale_id(10),90);
insert into public.telesale_devices(id,org_id,user_id,name,token_hash,expires_at) values
  (pg_temp.telesale_id(320),pg_temp.telesale_id(10),pg_temp.telesale_id(2),'USB line input',repeat('a',64),now()+interval '30 days'),
  (pg_temp.telesale_id(321),pg_temp.telesale_id(10),pg_temp.telesale_id(3),'Other line input',repeat('b',64),now()+interval '30 days');
select throws_ok($$select token_hash from public.telesale_devices$$,'42501',null,'even administrators cannot read stored device token hashes through their session');
select throws_ok($$insert into public.telesale_devices(org_id,user_id,name,token_hash,expires_at) values(pg_temp.telesale_id(10),pg_temp.telesale_id(5),'Invalid agent',repeat('a',64),now()+interval '1 day')$$,'23514',null,'accountants cannot be enrolled as telesale agents');
select throws_ok($$insert into public.telesale_devices(org_id,user_id,name,token_hash,expires_at) values(pg_temp.telesale_id(10),pg_temp.telesale_id(2),'Expired input',repeat('a',64),now()-interval '1 day')$$,'23514',null,'expired device enrollment is rejected');
select throws_ok($$update public.telesale_settings set retention_days=7 where org_id=pg_temp.telesale_id(10)$$,'23514',null,'retention accepts only the documented periods');
update public.telesale_settings set retention_days=null where org_id=pg_temp.telesale_id(10);
select is((select retention_days from public.telesale_settings),null::integer,'null retention means keep');
reset role;

-- 29-role matrix line 51 and the R2-C note at line 129: the team queue belongs to crm_manager (20261231006390).
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.telesale_id(10),pg_temp.telesale_id(3),'crm_manager');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(3))::text,true);
set local role authenticated;
select is((select count(*)::int from public.telesale_queue),2,'a crm_manager reads the whole team queue');
reset role;
delete from public.user_roles where org_id=pg_temp.telesale_id(10) and user_id=pg_temp.telesale_id(3) and role_key='crm_manager';

select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(2))::text,true);
set local role authenticated;
select is((select count(*)::int from public.telesale_queue),1,'agents read only their assigned queue');
select is((select count(*)::int from public.telesale_devices),1,'agents read only their own safe device metadata');
select throws_ok($$select token_hash from public.telesale_devices$$,'42501',null,'agents cannot read token hashes');
select throws_ok($$insert into public.telesale_scripts(org_id,name,body_th,body_en) values(pg_temp.telesale_id(10),'Agent script','ไทย','English')$$,'42501',null,'agents cannot author administrator scripts');
select throws_ok($$insert into public.telesale_queue(org_id,contact_id,agent_id) values(pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(3))$$,'42501',null,'agents cannot assign queue items to teammates');
-- Item 63 (20261231006350 telesale_queue_operating_site) rejects a contact outside the caller's site before the foreign key.
select throws_ok($$insert into public.telesale_queue(org_id,contact_id,agent_id) values(pg_temp.telesale_id(10),pg_temp.telesale_id(210),pg_temp.telesale_id(2))$$,'42501',null,'queue contacts from another tenant are refused');
select is(public.create_telesale_lead(pg_temp.telesale_id(10),'Existing contact','+6621234567'),pg_temp.telesale_id(110),'lead creation reuses an existing normalized CRM phone');
insert into public.contacts(id,org_id,client_id,name,phone) values(pg_temp.telesale_id(112),pg_temp.telesale_id(10),pg_temp.telesale_id(102),'Shared telephone contact','+6621234567');
select throws_ok($$select public.create_telesale_lead(pg_temp.telesale_id(10),'Shared number','+6621234567')$$,'23514','Several contacts match; select a client or resolve duplicate phone numbers','ambiguous caller ID cannot choose an arbitrary CRM contact');
select is(public.create_telesale_lead(pg_temp.telesale_id(10),'Existing contact','+6621234567',pg_temp.telesale_id(100)),pg_temp.telesale_id(110),'a selected client narrows a shared number to a unique contact');
select lives_ok($$select public.create_telesale_lead(pg_temp.telesale_id(10),'New lead','0822222222')$$,'lead creation atomically creates a client and contact');
select is((select count(*)::int from public.contacts where name='New lead'),1,'the new lead is an ordinary CRM contact');
select throws_ok($$select public.create_telesale_lead(pg_temp.telesale_id(20),'Foreign lead','0833333333')$$,'42501',null,'lead creation denies other workspaces');
insert into public.telesale_calls(id,org_id,contact_id,queue_id,agent_id,number,started_at) values
  (pg_temp.telesale_id(400),pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(310),pg_temp.telesale_id(2),'02-123-4567','2026-11-11T00:00:00Z');
select is((select number from public.telesale_calls where id=pg_temp.telesale_id(400)),'+6621234567','call provenance stores a normalized number');
select is((select client_id from public.telesale_calls where id=pg_temp.telesale_id(400)),pg_temp.telesale_id(100),'calls reuse the contact client link');
select throws_ok($$insert into public.telesale_calls(org_id,contact_id,client_id,agent_id,number) values(pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(101),pg_temp.telesale_id(2),'021234567')$$,'23514',null,'call contact and client must agree');
select throws_ok($$insert into public.telesale_calls(org_id,contact_id,agent_id,number) values(pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(2),'0899999999')$$,'23514','Call number and contact phone must match','a call cannot dial a different number than its linked contact');
select throws_ok($$insert into public.telesale_calls(org_id,contact_id,agent_id,number) values(pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(3),'021234567')$$,'42501',null,'an agent cannot impersonate a teammate');
select throws_ok($$insert into public.telesale_recordings(org_id,call_id,sha256,mime_type,size_bytes,duration_seconds,source) values(pg_temp.telesale_id(10),pg_temp.telesale_id(400),repeat('c',64),'audio/wav',44,1,'manual')$$,'42501',null,'pending consent cannot accept recording metadata');
update public.telesale_calls set consent='given' where id=pg_temp.telesale_id(400);
select throws_ok($$update public.telesale_calls set consent='pending' where id=pg_temp.telesale_id(400)$$,'23514','A consent decision cannot return to pending','a recorded consent decision cannot be reset to an ambiguous pending state');
insert into public.telesale_recordings(id,org_id,call_id,sha256,mime_type,size_bytes,duration_seconds,source,device_id) values
  (pg_temp.telesale_id(410),pg_temp.telesale_id(10),pg_temp.telesale_id(400),repeat('c',64),'audio/wav',44,1,'usb',pg_temp.telesale_id(320));
select is((select count(*)::int from public.telesale_recordings),1,'given consent accepts an assigned live device recording');
select throws_ok($$update public.telesale_calls set consent='declined' where id=pg_temp.telesale_id(400)$$,'23514','Delete recordings before withdrawing consent','consent withdrawal cannot leave recording rows behind');
select throws_ok($$update public.telesale_recordings set duration_seconds=2 where id=pg_temp.telesale_id(410)$$,'42501',null,'recording provenance is immutable');
select throws_ok($$insert into public.telesale_recordings(org_id,call_id,sha256,mime_type,size_bytes,duration_seconds,source,device_id) values(pg_temp.telesale_id(10),pg_temp.telesale_id(400),repeat('d',64),'audio/wav',44,1,'usb',pg_temp.telesale_id(321))$$,'42501',null,'an agent cannot import another agent device recording');
select throws_ok($$insert into public.telesale_recordings(org_id,call_id,sha256,mime_type,size_bytes,duration_seconds,source) values(pg_temp.telesale_id(10),pg_temp.telesale_id(400),repeat('d',64),'audio/wav',44,14401,'manual')$$,'23514',null,'recording duration is bounded');
select throws_ok($$insert into public.telesale_recordings(org_id,call_id,sha256,mime_type,size_bytes,duration_seconds,source) values(pg_temp.telesale_id(10),pg_temp.telesale_id(400),repeat('d',64),'audio/wav',134217729,1,'manual')$$,'23514',null,'recording byte size is bounded');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(1))::text,true);
delete from public.telesale_recordings where id=pg_temp.telesale_id(410);
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(2))::text,true);
update public.telesale_calls set consent='declined' where id=pg_temp.telesale_id(400);
select is((select consent from public.telesale_calls where id=pg_temp.telesale_id(400)),'declined','consent withdrawal succeeds after the recording deletion workflow');
select throws_ok($$insert into public.telesale_recordings(org_id,call_id,sha256,mime_type,size_bytes,duration_seconds,source) values(pg_temp.telesale_id(10),pg_temp.telesale_id(400),repeat('c',64),'audio/wav',44,1,'manual')$$,'42501',null,'declined consent rejects new recordings');
update public.telesale_calls set ended_at='2026-11-11T00:10:00Z',outcome='callback',follow_up_at='2026-11-20T17:30:00Z' where id=pg_temp.telesale_id(400);
select is((select count(*)::int from public.activities where type='follow_up'),1,'a callback automatically creates one existing CRM activity');
select is((select due_date::text from public.activities where type='follow_up'),'2026-11-21','callback activity dates use Asia/Bangkok');
update public.telesale_calls set follow_up_at='2026-11-21T17:30:00Z',notes='Call later' where id=pg_temp.telesale_id(400);
select is((select count(*)::int from public.activities where type='follow_up'),1,'editing a callback reuses its activity');
select is((select due_date::text from public.activities where type='follow_up'),'2026-11-22','editing a callback updates its due date');
update public.activities set done=true where type='follow_up';
update public.telesale_calls set notes='Consent was declined' where id=pg_temp.telesale_id(400);
select ok((select done from public.activities where type='follow_up'),'unrelated call edits do not reopen completed follow-ups');
select ok((select not done and next_call_at='2026-11-21T17:30:00Z'::timestamptz from public.telesale_queue where id=pg_temp.telesale_id(310)),'callbacks reschedule the existing queue item');
select throws_ok($$update public.telesale_calls set agent_id=pg_temp.telesale_id(3) where id=pg_temp.telesale_id(400)$$,'42501',null,'the original call agent cannot be rewritten');
update public.telesale_calls set outcome='dnc' where id=pg_temp.telesale_id(400);
select ok((select do_not_call and lead_status='closed' from public.contacts where id=pg_temp.telesale_id(110)),'do-not-call disposition updates the existing contact');
select ok((select done from public.telesale_queue where id=pg_temp.telesale_id(310)),'do-not-call closes the assigned queue item');
select throws_ok($$insert into public.telesale_calls(org_id,contact_id,agent_id,number) values(pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(2),'+6621234567')$$,'23514','Number is do-not-call','new outgoing calls reject do-not-call');
select throws_ok($$update public.contacts set do_not_call=false where id=pg_temp.telesale_id(110)$$,'42501',null,'agents cannot clear do-not-call');
select lives_ok($$insert into public.telesale_calls(org_id,contact_id,agent_id,number,direction) values(pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(2),'+6621234567','incoming')$$,'inbound calls may be logged without dialing do-not-call numbers');
select throws_ok($$insert into public.telesale_calls(org_id,agent_id,number,direction,outcome,ended_at) values(pg_temp.telesale_id(10),pg_temp.telesale_id(2),'+6622222222','incoming','dnc',now())$$,'23514','Create or link a lead before marking do-not-call','unmatched DNC requires a durable CRM contact flag');
reset role;

select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(3))::text,true);
set local role authenticated;
select is((select count(*)::int from public.telesale_calls),0,'teammates cannot read another agent call history');
select is((select count(*)::int from public.telesale_recordings),0,'teammates cannot read another agent recording metadata');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(5))::text,true);
set local role authenticated;
select is((select count(*)::int from public.telesale_calls),0,'accountants cannot read telesale call records');
select is((select count(*)::int from public.telesale_scripts),0,'accountants cannot read telesale scripts');
select throws_ok($$select public.create_telesale_lead(pg_temp.telesale_id(10),'Accounting lead','0844444444')$$,'42501',null,'accountants cannot create telesale leads');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(4))::text,true);
set local role authenticated;
select is((select count(*)::int from public.telesale_calls),0,'other workspace owners cannot read calls');
select is((select count(*)::int from public.telesale_devices),0,'other workspace owners cannot read devices');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.telesale_id(1))::text,true);
set local role authenticated;
select is((select count(*)::int from public.audit_log where entity='telesale_recording' and action='delete'),1,'recording row deletion appends an audit entry');
select ok((select count(*)>0 from public.audit_log where entity='telesale_call' and action='update'),'call disposition changes append audit entries');
update public.contacts set do_not_call=false where id=pg_temp.telesale_id(110);
update public.telesale_calls set notes='Archived call note' where id=pg_temp.telesale_id(400);
select ok((select not do_not_call from public.contacts where id=pg_temp.telesale_id(110)),'unrelated edits do not restore an administrator-cleared do-not-call flag');
insert into public.telesale_queue(id,org_id,contact_id,agent_id) values(pg_temp.telesale_id(312),pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(2));
insert into public.telesale_calls(id,org_id,contact_id,queue_id,agent_id,number,started_at) values(pg_temp.telesale_id(402),pg_temp.telesale_id(10),pg_temp.telesale_id(110),pg_temp.telesale_id(312),pg_temp.telesale_id(2),'+6621234567','2026-11-11T00:00:00Z');
update public.telesale_queue set agent_id=pg_temp.telesale_id(3) where id=pg_temp.telesale_id(312);
select lives_ok($$update public.telesale_calls set consent='declined',outcome='answered',ended_at='2026-11-11T00:10:00Z' where id=pg_temp.telesale_id(402)$$,'reassigning a queue does not invalidate an existing call lifecycle');
select ok((select not done from public.telesale_queue where id=pg_temp.telesale_id(312)),'an old call does not close a reassigned teammate queue');
insert into public.telesale_calls(id,org_id,agent_id,number,consent) values(pg_temp.telesale_id(401),pg_temp.telesale_id(10),pg_temp.telesale_id(3),'+66811111111','given');
update public.telesale_devices set revoked_at=now() where id=pg_temp.telesale_id(320);
reset role;

select set_config('request.jwt.claims',json_build_object('role','telesale_ingest_reader','sub',pg_temp.telesale_id(3),'org_id',pg_temp.telesale_id(10))::text,true);
set local role telesale_ingest_reader;
select is((select count(*)::int from public.telesale_devices),0,'ingestion without an assurance claim cannot read devices');
select is((select count(id)::int from public.telesale_calls),0,'ingestion without an assurance claim cannot read call consent');
reset role;

select set_config('request.jwt.claims',json_build_object('role','telesale_ingest_reader','aal','aal1','sub',pg_temp.telesale_id(3),'org_id',pg_temp.telesale_id(10))::text,true);
set local role telesale_ingest_reader;
select is((select count(*)::int from public.telesale_devices),1,'the ingestion identity reads only its assigned active device');
select is((select token_hash from public.telesale_devices),repeat('b',64),'only the restricted reader retrieves a device verifier');
select throws_ok($$select name from public.telesale_devices$$,'42501',null,'ingestion cannot read unnecessary device columns');
select is((select count(id)::int from public.telesale_calls),1,'ingestion reads only its assigned agent call identifiers');
select is((select consent from public.telesale_calls where id=pg_temp.telesale_id(401)),'given','ingestion reads current consent before staging audio');
select throws_ok($$select notes from public.telesale_calls$$,'42501',null,'ingestion cannot read call notes');
select throws_ok($$select outcome from public.telesale_calls$$,'42501',null,'ingestion cannot read unrelated call fields');
select throws_ok($$select * from public.telesale_recordings$$,'42501',null,'ingestion cannot read recording metadata');
select throws_ok($$update public.telesale_devices set revoked_at=now()$$,'42501',null,'ingestion cannot update database data');
select throws_ok($$insert into public.telesale_calls(org_id,agent_id,number) values(pg_temp.telesale_id(10),pg_temp.telesale_id(3),'+6621234567')$$,'42501',null,'ingestion cannot insert calls');
select throws_ok($$select public.create_telesale_lead(pg_temp.telesale_id(10),'Forbidden API lead','0855555555')$$,'42501',null,'ingestion cannot execute a data-changing lead command');
reset role;
select set_config('request.jwt.claims',json_build_object('role','telesale_ingest_reader','aal','aal1','sub',pg_temp.telesale_id(2),'org_id',pg_temp.telesale_id(10))::text,true);
set local role telesale_ingest_reader;
select is((select count(*)::int from public.telesale_devices),0,'revoked devices are hidden from ingestion');
reset role;
select set_config('request.jwt.claims',json_build_object('role','telesale_ingest_reader','aal','aal1','sub',pg_temp.telesale_id(3),'org_id',pg_temp.telesale_id(20))::text,true);
set local role telesale_ingest_reader;
select is((select count(*)::int from public.telesale_devices),0,'a mismatched signed workspace claim is denied');
reset role;
select * from finish();
rollback;
