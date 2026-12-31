-- Administrator/CI regression in a disposable, fully migrated PostgreSQL database.
-- Use a real postgres/boombignose admin login; all fixtures roll back.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
set local role none;

select ok(session_user in ('postgres', 'boombignose'), 'fixture uses an explicitly trusted database login');
select is(pg_catalog.current_setting('role', true), 'none', 'fixture starts outside any SET ROLE request context');
select ok(not has_function_privilege('anon', 'private.session_assurance_allowed()', 'EXECUTE'), 'anonymous role has no assurance helper execution');
select ok(not has_function_privilege('service_role', 'private.session_assurance_allowed()', 'EXECUTE'), 'API machine role is not a trusted administration identity');

insert into auth.users(id, email, email_confirmed_at) values
  ('e2300000-0000-4000-8000-000000000001', 'ci-context-owner@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('e2300000-0000-4000-8000-000000000010', 'Synthetic CI context', 'synthetic-ci-context');
insert into public.memberships(org_id, user_id, role) values
  ('e2300000-0000-4000-8000-000000000010', 'e2300000-0000-4000-8000-000000000001', 'owner');
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at, secret) values
  ('e2300000-0000-4000-8000-000000000050', 'e2300000-0000-4000-8000-000000000001', 'totp', 'verified', now(), now(), 'SYNTHETICCIASSURANCETEST');

select set_config('request.jwt.claims', '{}', true);
select ok(private.session_assurance_allowed(), 'raw administrator does not require a browser JWT');
select is(array[private.is_org_member('e2300000-0000-4000-8000-000000000010'), private.is_org_staff('e2300000-0000-4000-8000-000000000010'), private.is_org_finance('e2300000-0000-4000-8000-000000000010')], array[false,false,false], 'administrative assurance exemption does not invent a tenant actor');

-- Same shape used by seed.sql: synthetic actor and JWT role, deliberately no aal.
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2300000-0000-4000-8000-000000000001"}', true);
select ok(private.session_assurance_allowed(), 'trusted seed context ignores missing browser assurance even for an enrolled actor');
select is(array[private.is_org_member('e2300000-0000-4000-8000-000000000010'), private.is_org_staff('e2300000-0000-4000-8000-000000000010'), private.is_org_finance('e2300000-0000-4000-8000-000000000010')], array[true,true,true], 'seed actor keeps its actual member staff and finance roles');
select lives_ok($$select public.update_business_profile('e2300000-0000-4000-8000-000000000010', 'Synthetic seed seller', 'Synthetic seed address', null, 'not_registered')$$, 'exact seed business-profile RPC accepts trusted non-request context');

-- Even an admin LOGIN must lose the exemption when it emulates an API role.
-- Inside SECURITY DEFINER the helper owner becomes current_user; role GUC and
-- session_user still identify this caller context, so an owner-name bypass fails.
set local role authenticated;
select ok(session_user in ('postgres', 'boombignose'), 'negative test retains the admin session identity');
select is(pg_catalog.current_setting('role', true), 'authenticated', 'effective request role is visible despite the definer call');
select ok(not private.session_assurance_allowed(), 'same partial seed claims fail closed under authenticated request role');
select is(array[private.is_org_member('e2300000-0000-4000-8000-000000000010'), private.is_org_staff('e2300000-0000-4000-8000-000000000010'), private.is_org_finance('e2300000-0000-4000-8000-000000000010')], array[false,false,false], 'SECURITY DEFINER owner never exempts API membership gates');
select throws_ok($$select public.update_business_profile('e2300000-0000-4000-8000-000000000010', 'Denied API seller', 'Synthetic address', null, 'not_registered')$$, 'P0001', 'Only staff may edit business profile', 'API role cannot use trusted seed business-profile context');

select set_config('request.jwt.claims', '{"role":"postgres","sub":"e2300000-0000-4000-8000-000000000001"}', true);
select ok(not private.session_assurance_allowed(), 'JWT role text cannot grant trusted SQL administration');
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2300000-0000-4000-8000-000000000001","aal":"aal1"}', true);
select ok(not private.session_assurance_allowed(), 'enrolled AAL1 API request remains denied');
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2300000-0000-4000-8000-000000000001","aal":"aal2"}', true);
select ok(private.session_assurance_allowed(), 'valid enrolled AAL2 API request remains permitted');
select ok(private.is_org_staff('e2300000-0000-4000-8000-000000000010'), 'AAL2 preserves actual owner scope');
select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal2"}', true);
select ok(not private.session_assurance_allowed(), 'missing API actor remains denied even with aal2');
select set_config('request.jwt.claims', 'not-json', true);
select throws_ok($$select private.session_assurance_allowed()$$, '22P02', null, 'malformed API claims fail rather than qualify as trusted SQL');

reset role;
select set_config('request.jwt.claims', '{}', true);
select ok(private.session_assurance_allowed(), 'resetting the SQL role restores genuine administration context');
set local role anon;
select throws_ok($$select private.session_assurance_allowed()$$, '42501', null, 'anonymous request role cannot execute the trusted helper');
select throws_ok($$select private.is_org_staff('e2300000-0000-4000-8000-000000000010')$$, '42501', null, 'anonymous request cannot use a definer owner to edit staff data');
reset role;

-- Changing session authorization needs an initial superuser login. Managed
-- administrators may lack it; the SET ROLE negative cases above still run.
select rolsuper as can_change_session_authorization from pg_catalog.pg_roles where rolname=session_user \gset
\if :can_change_session_authorization
set session authorization authenticated;
set local role none;
select set_config('request.jwt.claims', '{"role":"postgres","sub":"e2300000-0000-4000-8000-000000000001"}', true);
select is(session_user::text, 'authenticated', 'negative test has a non-admin session identity');
select is(pg_catalog.current_setting('role', true), 'none', 'non-admin login has no selected API role');
select ok(not private.session_assurance_allowed(), 'non-admin login cannot acquire trust with role NONE or JWT admin text');
select is(array[private.is_org_member('e2300000-0000-4000-8000-000000000010'), private.is_org_staff('e2300000-0000-4000-8000-000000000010'), private.is_org_finance('e2300000-0000-4000-8000-000000000010')], array[false,false,false], 'non-admin session cannot use definer ownership to exempt membership gates');
reset session authorization;
reset role;
\else
select skip(4, 'initial database administrator is not a superuser; cannot change session authorization');
\endif

select * from finish();
rollback;
