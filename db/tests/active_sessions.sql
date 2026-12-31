begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.ac_id(n int) returns uuid language sql immutable as $$
  select ('34100000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.ac_as(actor int, sid int, assurance text default 'aal1') returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('sub',pg_temp.ac_id(actor),'role','authenticated',
    'session_id',pg_temp.ac_id(sid),'aal',assurance)::text,true);
$$;
insert into auth.users(id) values (pg_temp.ac_id(1)),(pg_temp.ac_id(2));
insert into public.organizations(id,name,slug) values (pg_temp.ac_id(10),'Example sessions','example-sessions');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ac_id(10),pg_temp.ac_id(1),'member'),(pg_temp.ac_id(10),pg_temp.ac_id(2),'member');
insert into auth.sessions(id,user_id,created_at,updated_at,user_agent,not_after) values
  (pg_temp.ac_id(101),pg_temp.ac_id(1),now(),now(),'Example Desktop',null),
  (pg_temp.ac_id(102),pg_temp.ac_id(1),now(),now(),'Example Mobile',null),
  (pg_temp.ac_id(103),pg_temp.ac_id(1),now(),now(),'Example Browser',now()-interval '1 minute'),
  (pg_temp.ac_id(201),pg_temp.ac_id(2),now(),now(),'Private foreign device',null);
insert into auth.refresh_tokens(user_id,session_id) values (pg_temp.ac_id(1)::text,pg_temp.ac_id(102));

select ok(not has_function_privilege('anon','public.list_my_sessions()','execute'),'anonymous cannot list');
select ok(not has_function_privilege('anon','public.revoke_my_sessions(uuid)','execute'),'anonymous cannot revoke');
select ok(not has_function_privilege('service_role','public.revoke_my_sessions(uuid)','execute'),'service role has no session revocation capability');
select ok(not has_function_privilege('authenticated','private.require_account_session()','execute'),'session guard stays private');
select is((select count(*) from public.notifications where recipient_id=pg_temp.ac_id(1) and event='new_sign_in'),3::bigint,'every new sign-in notifies the owner');
select is((select count(*) from public.notifications where recipient_id=pg_temp.ac_id(2) and event='new_sign_in'),1::bigint,'foreign user receives only their sign-in');
select is((select count(*) from public.notifications where event='new_sign_in' and (link is distinct from '/settings/security' or actor_id is not null)),0::bigint,'notification points to security without exposing another actor');
update auth.sessions set updated_at=now() where id=pg_temp.ac_id(101);
select is((select count(*) from public.notifications where recipient_id=pg_temp.ac_id(1) and event='new_sign_in'),3::bigint,'refresh does not create duplicate alerts');

set local role authenticated;
select pg_temp.ac_as(1,101);
select is((select count(*) from public.list_my_sessions()),2::bigint,'only own live sessions are listed');
select is((select count(*) from public.list_my_sessions() where is_current),1::bigint,'current session is marked');
select is((select device_type from public.list_my_sessions() where id=pg_temp.ac_id(102)),'mobile','mobile category is coarse');
select is((select count(*) from public.list_my_sessions() where id=pg_temp.ac_id(201)),0::bigint,'foreign session metadata is hidden');
select is((select revoked_count from public.revoke_my_sessions(pg_temp.ac_id(201))),0,'cannot revoke foreign user');
select is((select count(*) from public.organizations where id=pg_temp.ac_id(10)),1::bigint,'live session reads its workspace');
select is((select revoked_count from public.revoke_my_sessions(pg_temp.ac_id(102))),1,'one own session is revoked');
select is((select count(*) from public.list_my_sessions()),1::bigint,'revoked session leaves the active list');
reset role;
select is((select count(*) from auth.refresh_tokens where session_id=pg_temp.ac_id(102)),0::bigint,'native refresh records cascade with revoked session');
select is((select count(*) from auth.sessions where id=pg_temp.ac_id(201)),1::bigint,'foreign session stays active');

set local role authenticated;
select pg_temp.ac_as(1,102);
select throws_ok('select public.list_my_sessions()','42501',null,'revoked caller fails the next session request');
select throws_ok('select public.revoke_my_sessions(null)','42501',null,'revoked caller cannot revoke remaining sessions');
select is(private.session_assurance_allowed(),false,'revoked signed native context fails RLS assurance');
select is((select count(*) from public.organizations where id=pg_temp.ac_id(10)),0::bigint,'revoked context cannot read workspace');
select is((select count(*) from public.profiles where id=pg_temp.ac_id(1)),0::bigint,'revoked context cannot read own profile');
select is((select count(*) from public.memberships where user_id=pg_temp.ac_id(1)),0::bigint,'revoked context cannot read membership');
select pg_temp.ac_as(1,103);
select throws_ok('select public.list_my_sessions()','42501',null,'expired native session cannot manage sessions');
select pg_temp.ac_as(1,201);
select throws_ok('select public.list_my_sessions()','42501',null,'another user session cannot validate the caller');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.ac_id(1),'role','authenticated','aal','aal1')::text,true);
select throws_ok('select public.list_my_sessions()','42501',null,'legacy sid-less context cannot manage account sessions');
reset role;

insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  values (pg_temp.ac_id(301),pg_temp.ac_id(1),'totp','verified',now(),now());
set local role authenticated;
select pg_temp.ac_as(1,101);
select throws_ok('select public.revoke_my_sessions(null)','42501',null,'enrolled account must step up before revoking');
select pg_temp.ac_as(1,101,'aal2');
select is((select signed_out from public.revoke_my_sessions(pg_temp.ac_id(101))),true,'revoking current session signs this caller out');
select throws_ok('select public.list_my_sessions()','42501',null,'current session revocation applies to next request');
reset role;

insert into auth.sessions(id,user_id,aal,created_at,updated_at) values
  (pg_temp.ac_id(104),pg_temp.ac_id(1),'aal2',now(),now()),
  (pg_temp.ac_id(105),pg_temp.ac_id(1),'aal2',now(),now());
set local role authenticated;
select pg_temp.ac_as(1,104,'aal2');
select is((select signed_out from public.revoke_my_sessions(null)),true,'all sessions includes current');
select throws_ok('select public.list_my_sessions()','42501',null,'all revocation immediately rejects caller');
reset role;
select is((select count(*) from auth.sessions where user_id=pg_temp.ac_id(1)),0::bigint,'all own native sessions are gone');
select is((select count(*) from auth.sessions where user_id=pg_temp.ac_id(2)),1::bigint,'all revocation keeps foreign sessions');

insert into public.notification_preferences(org_id,user_id,event,in_app) values (pg_temp.ac_id(10),pg_temp.ac_id(2),'new_sign_in',false);
insert into auth.sessions(id,user_id,created_at) values (pg_temp.ac_id(202),pg_temp.ac_id(2),now());
select is((select count(*) from public.notifications where recipient_id=pg_temp.ac_id(2) and event='new_sign_in'),1::bigint,'sign-in alert respects the existing in-app preference');

insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.ac_id(5),'synthetic-native'||chr(64)||'example.invalid',now()),
  (pg_temp.ac_id(6),'synthetic-unverified'||chr(64)||'example.invalid',null),
  (pg_temp.ac_id(7),null,null);
insert into public.organizations(id,name,slug) values
  (pg_temp.ac_id(30),'Synthetic device workspace','synthetic-device-workspace'),
  (pg_temp.ac_id(40),'Synthetic second device workspace','synthetic-second-device-workspace');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ac_id(30),pg_temp.ac_id(5),'member'),
  (pg_temp.ac_id(40),pg_temp.ac_id(5),'member'),
  (pg_temp.ac_id(30),pg_temp.ac_id(6),'member'),
  (pg_temp.ac_id(30),pg_temp.ac_id(7),'member');
insert into public.notification_preferences(org_id,user_id,event,in_app,email,push) values
  (pg_temp.ac_id(30),pg_temp.ac_id(5),'new_sign_in',false,true,true),
  (pg_temp.ac_id(40),pg_temp.ac_id(5),'new_sign_in',false,true,false),
  (pg_temp.ac_id(30),pg_temp.ac_id(6),'new_sign_in',false,true,false);
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
  ('custom_341000000005','Synthetic notifications','การแจ้งเตือนทดสอบ','member',100,pg_temp.ac_id(30));
insert into public.role_permissions(role_key,permission_key) values('custom_341000000005','notifications:access');
delete from public.user_roles where org_id=pg_temp.ac_id(30) and user_id=pg_temp.ac_id(5);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.ac_id(30),pg_temp.ac_id(5),'custom_341000000005');
insert into auth.sessions(id,user_id,created_at,updated_at) values
  (pg_temp.ac_id(501),pg_temp.ac_id(5),now(),now());
insert into private.mobile_push_devices(org_id,user_id,device_token,language,session_id) values
  (pg_temp.ac_id(30),pg_temp.ac_id(5),repeat('ab',32),'th',pg_temp.ac_id(501));
insert into auth.sessions(id,user_id,created_at,updated_at) values
  (pg_temp.ac_id(502),pg_temp.ac_id(5),now(),now()),
  (pg_temp.ac_id(503),pg_temp.ac_id(5),now(),now()),
  (pg_temp.ac_id(601),pg_temp.ac_id(6),now(),now());
select is((select count(*) from private.sign_in_email_deliveries where user_id=pg_temp.ac_id(5)),3::bigint,'email deduplicates the same sign-in across workspaces');
select is((select count(*) from private.mobile_push_deliveries where event='new_sign_in'),2::bigint,'opted-in sign-in push queues independently of in-app');
select is((select count(*) from public.notifications where recipient_id=pg_temp.ac_id(5)),0::bigint,'external delivery does not override in-app opt-out');
select ok(private.mobile_push_allowed(pg_temp.ac_id(30),pg_temp.ac_id(5),'new_sign_in'),'sign-in push needs no assistant or document permission');
select ok(not private.mobile_push_allowed(pg_temp.ac_id(30),pg_temp.ac_id(5),'agent_completed'),'sign-in access does not grant agent push access');
select ok(not has_function_privilege('authenticated','public.claim_sign_in_emails()','execute'),'members cannot claim delivery recipients');
select ok(not has_function_privilege('anon','public.register_my_session_device(text)','execute'),'anonymous cannot register installation');
select ok(not has_table_privilege('authenticated','private.account_devices','select'),'members cannot read installation hashes');
select ok(not has_table_privilege('service_role','private.sign_in_email_deliveries','select'),'delivery queue is RPC-only');

set local role authenticated;
select pg_temp.ac_as(5,501);
select throws_ok($$select public.register_my_session_device('invalid')$$,'22023',null,'rejects invalid installation identifiers');
select lives_ok($$select public.register_my_session_device(repeat('a',64))$$,'registers an owned live session');
select lives_ok($$select public.register_my_session_device(repeat('b',64))$$,'repeated registration cannot reassign the session');
select pg_temp.ac_as(5,502);
select public.register_my_session_device(repeat('a',64));
select pg_temp.ac_as(5,503);
select public.register_my_session_device(repeat('b',64));
select is((select count(distinct device_id) from public.list_my_sessions()),2::bigint,'multiple sessions on the same installation share one device');
select is((select device_session_count from public.list_my_sessions() where id=pg_temp.ac_id(501)),2,'recognized device counts its live sessions');
select is((select device_session_count from public.list_my_sessions() where id=pg_temp.ac_id(503)),1,'another installation stays separate');
select pg_temp.ac_as(6,601);
select public.register_my_session_device(repeat('a',64));
select is((select count(*) from public.list_my_sessions()),1::bigint,'same browser identifier does not expose another account');
select pg_temp.ac_as(1,103);
select throws_ok($$select public.register_my_session_device(repeat('c',64))$$,'42501',null,'expired native session cannot register installation');
select pg_temp.ac_as(5,601);
select throws_ok($$select public.register_my_session_device(repeat('c',64))$$,'42501',null,'foreign session cannot register installation');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.ac_id(5),'role','authenticated','aal','aal1')::text,true);
select is(private.session_assurance_allowed(),false,'native account cannot drop its session claim');
select is((select count(*) from public.memberships where user_id=pg_temp.ac_id(5)),0::bigint,'sessionless native account is denied by RLS');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.ac_id(7),'role','authenticated','aal','aal1')::text,true);
select is(private.session_assurance_allowed(),true,'external-only identity keeps its explicit compatibility boundary');
select is((select count(*) from public.memberships where user_id=pg_temp.ac_id(7)),1::bigint,'external-only member retains workspace access');
select throws_ok($$select public.register_my_session_device(repeat('c',64))$$,'42501',null,'external-only identity cannot register native sessions');
reset role;
select is((select count(*) from private.account_devices where user_id=pg_temp.ac_id(5)),2::bigint,'immutable session binding does not create unused installations');
select is((select count(distinct device_id) from private.account_session_devices where session_id in (pg_temp.ac_id(501),pg_temp.ac_id(601))),2::bigint,'device identifiers are isolated per account');
set local role service_role;
create temp table sign_in_push_claims as select * from public.claim_mobile_push();
select is((select count(*) from sign_in_push_claims),2::bigint,'live session-bound device receives new sign-in push');
select ok((select bool_and(event='new_sign_in') from sign_in_push_claims),'push claims contain only the fixed sign-in event');
reset role;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) values
  (pg_temp.ac_id(551),pg_temp.ac_id(5),'totp','verified',now(),now());
set local role authenticated;
select pg_temp.ac_as(5,501);
select throws_ok($$select public.register_my_session_device(repeat('c',64))$$,'42501',null,'recognition requires current MFA assurance');
select pg_temp.ac_as(5,501,'aal2');
select is((select revoked_count from public.revoke_my_sessions(null)),3,'all recognized sessions can be revoked');
select throws_ok($$select public.register_my_session_device(repeat('c',64))$$,'42501',null,'revoked session cannot register installation');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.ac_id(5),'role','authenticated','aal','aal2')::text,true);
select is(private.session_assurance_allowed(),false,'revoke-all cannot restore sessionless native access');
reset role;
select is((select count(*) from private.account_session_devices where user_id=pg_temp.ac_id(5)),0::bigint,'revocation cascades session bindings');
select is((select count(*) from private.mobile_push_devices where user_id=pg_temp.ac_id(5)),0::bigint,'revoke-all also removes session-bound push registrations');
select is((select count(*) from private.mobile_push_deliveries),0::bigint,'revoked sessions retain no pending push deliveries');

set local role service_role;
create temp table email_claims as select * from public.claim_sign_in_emails();
select is((select count(*) from email_claims),4::bigint,'service worker claims eligible events once per account and session');
select is((select count(*) from public.claim_sign_in_emails()),0::bigint,'live leases prevent overlapping claims');
select is(public.prepare_sign_in_email((select id from email_claims limit 1),pg_temp.ac_id(999)),null::text,'wrong lease cannot resolve a recipient');
reset role;
select is(public.prepare_sign_in_email((select c.id from email_claims c join private.sign_in_email_deliveries d on d.id=c.id where d.user_id=pg_temp.ac_id(6)),
  (select c.lease_token from email_claims c join private.sign_in_email_deliveries d on d.id=c.id where d.user_id=pg_temp.ac_id(6))),null::text,'unverified destination is discarded');
select is((select count(*) from private.sign_in_email_deliveries where user_id=pg_temp.ac_id(6)),0::bigint,'unverified destination is not retained');
select is((select public.prepare_sign_in_email(c.id,c.lease_token) from email_claims c join private.sign_in_email_deliveries d on d.id=c.id where d.source_session=pg_temp.ac_id(501)),
  'synthetic-native'||chr(64)||'example.invalid','recipient resolves from current verified account');
update public.notification_preferences set email=false where user_id=pg_temp.ac_id(5);
select is((select public.prepare_sign_in_email(c.id,c.lease_token) from email_claims c join private.sign_in_email_deliveries d on d.id=c.id where d.source_session=pg_temp.ac_id(501)),null::text,'prepare rechecks opt-out after claiming');
update public.notification_preferences set email=true where user_id=pg_temp.ac_id(5);
select is((select public.finish_sign_in_email(c.id,pg_temp.ac_id(999),true) from email_claims c join private.sign_in_email_deliveries d on d.id=c.id limit 1),false,'stale acknowledgement cannot alter delivery');
select is((select public.finish_sign_in_email(c.id,c.lease_token,false) from email_claims c join private.sign_in_email_deliveries d on d.id=c.id where d.source_session=pg_temp.ac_id(502)),true,'provider failure releases the lease for bounded retry');
update private.sign_in_email_deliveries set available_at=now()-interval '1 minute';
set local role service_role;
create temp table email_retries as select * from public.claim_sign_in_emails();
select is((select count(*) from email_retries),2::bigint,'retry reclaims pending deliveries');
reset role;
select isnt((select c.lease_token from email_retries c join private.sign_in_email_deliveries d on d.id=c.id where d.source_session=pg_temp.ac_id(502)),
  (select c.lease_token from email_claims c join private.sign_in_email_deliveries d on d.id=c.id where d.source_session=pg_temp.ac_id(502)),'retry rotates its lease while retaining the idempotency identity');
select is((select public.finish_sign_in_email(c.id,c.lease_token,true) from email_retries c join private.sign_in_email_deliveries d on d.id=c.id where d.source_session=pg_temp.ac_id(502)),true,'success removes pending delivery');
update private.sign_in_email_deliveries set expires_at=now()-interval '1 minute';
set local role service_role;
select is((select count(*) from public.claim_sign_in_emails()),0::bigint,'expired deliveries are discarded');
reset role;
select is((select count(*) from private.sign_in_email_deliveries),0::bigint,'queue retains no expired recipient state');
update public.notification_preferences set email=false where user_id=pg_temp.ac_id(5);
insert into auth.sessions(id,user_id,created_at,aal) values(pg_temp.ac_id(508),pg_temp.ac_id(5),now(),'aal2');
insert into private.mobile_push_devices(org_id,user_id,device_token,language,session_id) values
  (pg_temp.ac_id(30),pg_temp.ac_id(5),repeat('ab',32),'th',pg_temp.ac_id(508));
insert into auth.sessions(id,user_id,created_at,aal) values(pg_temp.ac_id(509),pg_temp.ac_id(5),now(),'aal2');
select is((select count(*) from private.mobile_push_deliveries where event='new_sign_in'),1::bigint,'another live installation can queue sign-in alerts after re-enrollment');
update public.notification_preferences set email=true where user_id=pg_temp.ac_id(5);
update public.notification_preferences set push=false where user_id=pg_temp.ac_id(5);
set local role service_role;
select is((select count(*) from public.claim_mobile_push()),0::bigint,'push sign-in claims recheck current opt-out');
reset role;
select is((select count(*) from private.mobile_push_deliveries where event='new_sign_in'),0::bigint,'opted-out sign-in push is discarded');

update public.notification_preferences set push=true where user_id=pg_temp.ac_id(5);
insert into auth.sessions(id,user_id,created_at) values(pg_temp.ac_id(505),pg_temp.ac_id(5),now());
update auth.users set banned_until=now()+interval '1 hour' where id=pg_temp.ac_id(5);
set local role service_role;
create temp table banned_email as select * from public.claim_sign_in_emails();
select is((select public.prepare_sign_in_email(id,lease_token) from banned_email),null::text,'banned account cannot receive a queued email');
reset role;
update auth.users set banned_until=null where id=pg_temp.ac_id(5);
update public.memberships set deactivated_at=now() where user_id=pg_temp.ac_id(5);
insert into auth.sessions(id,user_id,created_at) values(pg_temp.ac_id(507),pg_temp.ac_id(5),now());
select is((select count(*) from private.sign_in_email_deliveries where user_id=pg_temp.ac_id(5)),0::bigint,'deactivated memberships cannot enqueue sign-in email');
select is(private.mobile_push_allowed(pg_temp.ac_id(30),pg_temp.ac_id(5),'new_sign_in'),false,'deactivated membership cannot receive sign-in push');
set local role service_role;
select is((select count(*) from public.claim_mobile_push()),0::bigint,'push claim discards deactivated recipients');
reset role;
update public.memberships set deactivated_at=null where user_id=pg_temp.ac_id(5);
insert into auth.sessions(id,user_id,created_at) values(pg_temp.ac_id(506),pg_temp.ac_id(5),now());
delete from public.memberships where user_id=pg_temp.ac_id(5);
set local role service_role;
select is((select count(*) from public.claim_sign_in_emails()),0::bigint,'email claim discards revoked memberships');
select is((select count(*) from public.claim_mobile_push()),0::bigint,'push claim discards revoked memberships');
reset role;
select is((select count(*) from private.sign_in_email_deliveries where user_id=pg_temp.ac_id(5)),0::bigint,'revoked recipient queue is discarded');
insert into private.sign_in_email_deliveries(user_id,source_session,attempts,available_at)
  values(pg_temp.ac_id(6),pg_temp.ac_id(699),5,now()-interval '1 minute');
set local role service_role;
select is((select count(*) from public.claim_sign_in_emails()),0::bigint,'retry limit prevents a sixth attempt');
reset role;
select * from finish();
rollback;
