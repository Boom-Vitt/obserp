begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
update private.authentication_policy set totp_required = true;
create function pg_temp.sa_id(n int) returns uuid language sql immutable as $$
  select ('f3560000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.sa_as(n int, level text default 'aal2', sid int default null) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_strip_nulls(jsonb_build_object('sub',pg_temp.sa_id(n),
    'role','authenticated','aal',level,'session_id',case when sid is null then null else pg_temp.sa_id(sid) end))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.sa_id(1),'owner-one@example.test',now()),
  (pg_temp.sa_id(2),'owner-two@example.test',now()),
  (pg_temp.sa_id(3),'member@example.test',now()),
  (pg_temp.sa_id(4),'joining@example.test',now()),
  (pg_temp.sa_id(5),'unverified@example.test',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.sa_id(10),'Example workspace one','strong-auth-one'),
  (pg_temp.sa_id(20),'Example workspace two','strong-auth-two');
insert into public.org_settings(org_id) values(pg_temp.sa_id(10)),(pg_temp.sa_id(20));
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.sa_id(10),pg_temp.sa_id(1),'owner'),
  (pg_temp.sa_id(20),pg_temp.sa_id(2),'owner'),
  (pg_temp.sa_id(10),pg_temp.sa_id(3),'admin');
insert into auth.sessions(id,user_id,aal,created_at,updated_at) values
  (pg_temp.sa_id(101),pg_temp.sa_id(1),'aal2',now(),now()),
  (pg_temp.sa_id(102),pg_temp.sa_id(2),'aal2',now(),now()),
  (pg_temp.sa_id(103),pg_temp.sa_id(3),'aal2',now(),now()),
  (pg_temp.sa_id(104),pg_temp.sa_id(4),'aal2',now(),now());

select ok(not has_table_privilege('authenticated','private.authentication_policy','select'),'workspace users cannot read installation policy');
select ok(not has_table_privilege('authenticated','private.authentication_policy','update'),'workspace owners cannot change installation policy');
select ok(not has_function_privilege('anon','public.set_workspace_admission(uuid,boolean)','execute'),'anonymous cannot change workspace admission');
select ok(not has_function_privilege('authenticated','public.take_mobile_auth_handoff(text,text,text)','execute'),'handoff consumption is server only');

set local role authenticated;
select pg_temp.sa_as(1,'aal1',101);
select is(private.session_assurance_allowed(),false,'no-factor AAL1 must enroll');
select pg_temp.sa_as(1,'aal2',101);
select is(private.session_assurance_allowed(),false,'AAL2 without TOTP must enroll');
reset role;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) values
  (pg_temp.sa_id(301),pg_temp.sa_id(1),'webauthn','verified',now(),now());
set local role authenticated;
select pg_temp.sa_as(1,'aal2',101);
select is(private.session_assurance_allowed(),false,'passkey-only AAL2 must enroll TOTP');
reset role;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) values
  (pg_temp.sa_id(201),pg_temp.sa_id(1),'totp','verified',now(),now()),
  (pg_temp.sa_id(202),pg_temp.sa_id(2),'totp','verified',now(),now()),
  (pg_temp.sa_id(203),pg_temp.sa_id(3),'totp','verified',now(),now()),
  (pg_temp.sa_id(204),pg_temp.sa_id(4),'totp','verified',now(),now());
set local role authenticated;
select pg_temp.sa_as(1,'aal1',101);
select is(private.session_assurance_allowed(),false,'verified TOTP still requires challenge');
select pg_temp.sa_as(1,'aal2',101);
select is(private.session_assurance_allowed(),true,'TOTP plus live AAL2 succeeds');
select pg_temp.sa_as(1,'unknown',101);
select is(private.session_assurance_allowed(),false,'unknown assurance fails closed');
select pg_temp.sa_as(1,'aal2',102);
select is(private.session_assurance_allowed(),false,'another account session cannot validate the caller');
select pg_temp.sa_as(1,'aal2',999);
select is(private.session_assurance_allowed(),false,'missing session cannot validate the caller');
select pg_temp.sa_as(1,'aal2',101);
select lives_ok(format('select public.rename_my_passkey(%L,%L)',pg_temp.sa_id(301),'  Work key  '),'own verified passkey can be renamed');
select throws_ok(format('select public.rename_my_passkey(%L,%L)',pg_temp.sa_id(201),'Not a passkey'),'42501',null,'TOTP cannot be renamed as a passkey');
select throws_ok(format('select public.rename_my_passkey(%L,%L)',pg_temp.sa_id(301),' '),'22023',null,'blank passkey names fail');
select pg_temp.sa_as(2,'aal2',102);
select throws_ok(format('select public.rename_my_passkey(%L,%L)',pg_temp.sa_id(301),'Foreign key'),'42501',null,'foreign passkeys cannot be renamed');
reset role;
select is((select friendly_name from auth.mfa_factors where id=pg_temp.sa_id(301)),'Work key','rename only changes the selected friendly name');

set local role authenticated;
select pg_temp.sa_as(1,'aal2',101);
select is(public.workspace_admission(pg_temp.sa_id(10)),true,'workspace admission defaults to invited-only');
select lives_ok(format('select public.set_workspace_admission(%L,false)',pg_temp.sa_id(10)),'owner opens only their workspace');
select throws_ok(format('select public.set_workspace_admission(%L,false)',pg_temp.sa_id(20)),'42501',null,'owner cannot change another workspace');
select pg_temp.sa_as(3,'aal2',103);
select throws_ok(format('select public.set_workspace_admission(%L,true)',pg_temp.sa_id(10)),'42501',null,'admin cannot change owner admission policy');
select pg_temp.sa_as(4,'aal2',104);
select throws_ok(format('select public.join_open_workspace(%L)',pg_temp.sa_id(20)),'42501',null,'closed workspace refuses an uninvited account');
select is(public.join_open_workspace(pg_temp.sa_id(10)),pg_temp.sa_id(10),'open workspace admits a verified account');
select pg_temp.sa_as(1,'aal2',101);
select lives_ok(format('select public.set_workspace_admission(%L,true)',pg_temp.sa_id(10)),'owner closes their workspace again');
select pg_temp.sa_as(4,'aal2',104);
select is(public.join_open_workspace(pg_temp.sa_id(10)),pg_temp.sa_id(10),'closing preserves existing membership');
select pg_temp.sa_as(2,'aal2',102);
select is(public.workspace_admission(pg_temp.sa_id(20)),true,'other workspace policy is unchanged');
select is(private.session_assurance_allowed(),true,'other workspace sign-in is unaffected');
reset role;
select is((select role::text from public.memberships where org_id=pg_temp.sa_id(10) and user_id=pg_temp.sa_id(4)),'member','open admission grants only member');
select is((select count(*) from public.audit_log where action='admission_changed' and org_id=pg_temp.sa_id(10)),2::bigint,'policy changes are audited in their workspace');
update public.memberships set deactivated_at=now() where org_id=pg_temp.sa_id(10) and user_id=pg_temp.sa_id(4);
set local role authenticated;
select pg_temp.sa_as(4,'aal2',104);
select throws_ok(format('select public.join_open_workspace(%L)',pg_temp.sa_id(10)),'42501',null,'join never reactivates a deactivated member');
reset role;

insert into auth.identities(id,user_id,provider_id,provider,identity_data) values
  (pg_temp.sa_id(401),pg_temp.sa_id(1),'verified-local','email','{"email":"owner-one@example.test","email_verified":true}'),
  (pg_temp.sa_id(405),pg_temp.sa_id(5),'unverified-local','email','{"email":"unverified@example.test","email_verified":false}');
select lives_ok(format('insert into auth.identities(id,user_id,provider_id,provider,identity_data) values(%L,%L,%L,%L,%L)',
  pg_temp.sa_id(501),pg_temp.sa_id(1),'verified-google','google','{"email":"owner-one@example.test","email_verified":true}'),'verified matching identities link');
select throws_ok(format('insert into auth.identities(id,user_id,provider_id,provider,identity_data) values(%L,%L,%L,%L,%L)',
  pg_temp.sa_id(505),pg_temp.sa_id(5),'unsafe-link','google','{"email":"unverified@example.test","email_verified":true}'),'42501',null,'autoconfirmed local identity does not qualify for linking');
select throws_ok(format('insert into auth.identities(id,user_id,provider_id,provider,identity_data) values(%L,%L,%L,%L,%L)',
  pg_temp.sa_id(502),pg_temp.sa_id(2),'string-claim','google','{"email":"owner-two@example.test","email_verified":"true"}'),'42501',null,'string verification claim is not proof');
select throws_ok(format('insert into auth.identities(id,user_id,provider_id,provider,identity_data) values(%L,%L,%L,%L,%L)',
  pg_temp.sa_id(502),pg_temp.sa_id(2),'wrong-email','google','{"email":"other@example.test","email_verified":true}'),'42501',null,'Google identity email must match account');

-- Model a legacy unsafe pairing through an email-identity change; keep the Google guard enabled.
update auth.identities set identity_data=jsonb_set(identity_data,'{email_verified}','true') where id=pg_temp.sa_id(405);
insert into auth.identities(id,user_id,provider_id,provider,identity_data)
  values(pg_temp.sa_id(505),pg_temp.sa_id(5),'legacy-unverified-link','google','{"email":"unverified@example.test","email_verified":true}');
update auth.identities set identity_data=jsonb_set(identity_data,'{email_verified}','false') where id=pg_temp.sa_id(405);
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  values(pg_temp.sa_id(205),pg_temp.sa_id(5),'totp','verified',now(),now());
set local role authenticated;
select pg_temp.sa_as(5,'aal2');
select is(private.session_assurance_allowed(),false,'already-linked unverified local identity is denied even with TOTP and AAL2');
reset role;

select lives_ok(format('select public.save_mobile_auth_handoff(%L,%L,%L,%L,%L,%L)',repeat('a',64),repeat('b',43),'https://erp.example.test',pg_temp.sa_id(1),pg_temp.sa_id(101),'encrypted-fixture'),'verified account can create a handoff');
select is(public.take_mobile_auth_handoff(repeat('a',64),repeat('c',43),'https://erp.example.test'),null,'wrong proof cannot consume handoff');
select is(public.take_mobile_auth_handoff(repeat('a',64),repeat('b',43),'https://other.example.test'),null,'wrong origin cannot consume handoff');
select is(public.take_mobile_auth_handoff(repeat('a',64),repeat('b',43),'https://erp.example.test'),'encrypted-fixture','correct proof consumes one handoff');
select is(public.take_mobile_auth_handoff(repeat('a',64),repeat('b',43),'https://erp.example.test'),null,'handoff cannot replay');
select public.save_mobile_auth_handoff(repeat('d',64),repeat('b',43),'https://erp.example.test',pg_temp.sa_id(1),pg_temp.sa_id(101),'expired-fixture');
update private.mobile_auth_handoffs set expires_at=now()-interval '1 second';
select is(public.take_mobile_auth_handoff(repeat('d',64),repeat('b',43),'https://erp.example.test'),null,'expired handoff fails');
delete from auth.mfa_factors where id=pg_temp.sa_id(201);
set local role authenticated;
select pg_temp.sa_as(1,'aal2',101);
select is(private.session_assurance_allowed(),false,'removing TOTP immediately invalidates AAL2 access');
reset role;
-- Raw definer invitation admission obeys the same enrollment boundary.
insert into public.invitations(id,org_id,email,role,token,invited_by)
  values(pg_temp.sa_id(80),pg_temp.sa_id(20),'joining@example.test','member','strong-auth-invitation',pg_temp.sa_id(2));
set local role authenticated;
select pg_temp.sa_as(4,'aal1',104);
select throws_ok('select public.accept_workspace_invitation(''strong-auth-invitation'')','42501',null,'valid invitation cannot admit an AAL1 account');
reset role;
select is((select status::text from public.invitations where id=pg_temp.sa_id(80)),'pending','failed admission leaves invitation pending');
select is((select count(*) from public.memberships where org_id=pg_temp.sa_id(20) and user_id=pg_temp.sa_id(4)),0::bigint,'failed admission creates no membership');
set local role authenticated;
select pg_temp.sa_as(4,'aal2',104);
select is(public.accept_workspace_invitation('strong-auth-invitation'),pg_temp.sa_id(20),'verified TOTP and AAL2 can accept the invitation');
reset role;

-- Exercise the same private command the OS-owned launcher invokes.
select ok(not has_function_privilege('authenticated','private.reset_account_two_step(uuid)','execute'),'workspace owner has no operator-reset capability');
select ok(not has_function_privilege('service_role','private.reset_account_two_step(uuid)','execute'),'service credential has no operator-reset capability');
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  values(pg_temp.sa_id(302),pg_temp.sa_id(2),'recovery_code','verified',now(),now());
insert into auth.mfa_recovery_code_sets(id,user_id,mfa_factor_id)
  values(pg_temp.sa_id(602),pg_temp.sa_id(2),pg_temp.sa_id(302));
insert into auth.mfa_recovery_codes(id,mfa_recovery_code_set_id,code_hash)
  values(pg_temp.sa_id(702),pg_temp.sa_id(602),'synthetic-noncredential-hash');
insert into auth.refresh_tokens(user_id,session_id) values(pg_temp.sa_id(2)::text,pg_temp.sa_id(102));
create function pg_temp.reject_reset_audit() returns trigger language plpgsql as $$
begin
  if new.action='mfa_reset' then raise exception 'Test audit storage failure'; end if;
  return new;
end;
$$;
create trigger test_reset_audit before insert on public.audit_log for each row execute function pg_temp.reject_reset_audit();
select throws_ok(format('select private.reset_account_two_step(%L)',pg_temp.sa_id(2)),'P0001','Test audit storage failure','audit failure aborts operator recovery');
select is((select count(*) from auth.mfa_factors where user_id=pg_temp.sa_id(2)),2::bigint,'audit failure retains all factors');
select is((select count(*) from auth.sessions where user_id=pg_temp.sa_id(2)),1::bigint,'audit failure retains sessions');
select is((select count(*) from auth.mfa_recovery_codes where id=pg_temp.sa_id(702)),1::bigint,'audit failure retains recovery codes');
drop trigger test_reset_audit on public.audit_log;
select lives_ok(format('select private.reset_account_two_step(%L)',pg_temp.sa_id(2)),'operator recovery succeeds atomically');
select is((select count(*) from auth.mfa_factors where user_id=pg_temp.sa_id(2)),0::bigint,'operator removes every factor');
select is((select count(*) from auth.mfa_recovery_code_sets where user_id=pg_temp.sa_id(2)),0::bigint,'recovery sets cascade');
select is((select count(*) from auth.mfa_recovery_codes where id=pg_temp.sa_id(702)),0::bigint,'recovery codes cascade');
select is((select count(*) from auth.sessions where user_id=pg_temp.sa_id(2)),0::bigint,'operator revokes sessions');
select is((select count(*) from auth.refresh_tokens where user_id=pg_temp.sa_id(2)::text),0::bigint,'operator revokes refresh tokens');
select is((select count(*) from public.security_events where source='operator' and event='mfa_reset' and target_id=pg_temp.sa_id(2)::text),1::bigint,'successful reset has one strict operator audit');
select throws_ok(format('select private.reset_account_two_step(%L)',pg_temp.sa_id(999)),'22023','Account not found','missing target is refused');
select * from finish();
rollback;
