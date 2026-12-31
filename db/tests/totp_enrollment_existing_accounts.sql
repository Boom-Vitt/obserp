begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.te_id(n int) returns uuid language sql immutable as $$
  select ('f3570000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.te_as(n int, level text) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.te_id(n),'role','authenticated',
    'aal',level,'session_id',pg_temp.te_id(n+100))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.te_id(1),'existing-owner@example.test',now()),
  (pg_temp.te_id(2),'enrolled-member@example.test',now());
insert into public.organizations(id,name,slug) values(pg_temp.te_id(10),'Example enrollment workspace','totp-enroll-one');
insert into public.org_settings(org_id) values(pg_temp.te_id(10));
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.te_id(10),pg_temp.te_id(1),'owner'),
  (pg_temp.te_id(10),pg_temp.te_id(2),'member');
insert into auth.sessions(id,user_id,aal,created_at,updated_at) values
  (pg_temp.te_id(101),pg_temp.te_id(1),'aal1',now(),now()),
  (pg_temp.te_id(102),pg_temp.te_id(2),'aal1',now(),now());
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) values
  (pg_temp.te_id(202),pg_temp.te_id(2),'totp','verified',now(),now());

-- The sign-in role reads the policy flag through one function, and workspace users cannot.
update private.authentication_policy set totp_required = true;
select is(public.installation_totp_required(),true,'policy reader reports TOTP required');
update private.authentication_policy set totp_required = false;
select is(public.installation_totp_required(),false,'policy reader follows the installation policy');
update private.authentication_policy set totp_required = true;
select ok(not has_function_privilege('authenticated','public.installation_totp_required()','execute'),'workspace users cannot call the policy reader');
select ok(not has_function_privilege('anon','public.installation_totp_required()','execute'),'anonymous cannot call the policy reader');
select ok(has_function_privilege('service_role','public.installation_totp_required()','execute'),'server role can call the policy reader');
select ok(not exists (select from pg_roles where rolname='boombignose_auth')
  or has_function_privilege('boombignose_auth','public.installation_totp_required()','execute'),'native auth role can call the policy reader');

-- An existing owner without a factor owes enrollment and reads nothing at aal1.
set local role authenticated;
select pg_temp.te_as(1,'aal1');
select is((select assurance from public.session_context(null,true)),'enroll','existing owner without a factor must enroll');
select is((select org_id from public.session_context(null,true)),null::uuid,'enrollment-pending session sees no workspace');
select is((select count(*) from public.organizations where id=pg_temp.te_id(10)),0::bigint,'enrollment-pending session reads no workspace rows');
-- The enrolled member keeps the ordinary code step.
select pg_temp.te_as(2,'aal1');
select is((select assurance from public.session_context(null,true)),'step-up','enrolled member gets the code step');
select pg_temp.te_as(2,'aal2');
select is((select assurance from public.session_context(null,true)),'allowed','enrolled member passes after the code');
reset role;

-- Recovery codes hang off the TOTP factor and go with it.
insert into auth.mfa_recovery_code_sets(id,user_id,mfa_factor_id) values(pg_temp.te_id(602),pg_temp.te_id(2),pg_temp.te_id(202));
insert into auth.mfa_recovery_codes(id,mfa_recovery_code_set_id,code_hash) values
  (pg_temp.te_id(701),pg_temp.te_id(602),'synthetic-noncredential-hash-1'),
  (pg_temp.te_id(702),pg_temp.te_id(602),'synthetic-noncredential-hash-2');
select ok(not has_table_privilege('authenticated','auth.mfa_recovery_codes','select'),'workspace users cannot read recovery code hashes');
delete from auth.mfa_factors where id=pg_temp.te_id(202);
select is((select count(*) from auth.mfa_recovery_codes where mfa_recovery_code_set_id=pg_temp.te_id(602)),0::bigint,'deleting the factor deletes its recovery codes');
select * from finish();
rollback;
