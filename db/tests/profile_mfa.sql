-- An administrator runs this only in a disposable database with all migrations.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('e2200000-0000-4000-8000-000000000001', 'profile-owner@example.invalid', now()),
  ('e2200000-0000-4000-8000-000000000002', 'profile-peer@example.invalid', now()),
  ('e2200000-0000-4000-8000-000000000003', 'profile-onboarding@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('e2200000-0000-4000-8000-000000000010', 'Synthetic profile MFA', 'synthetic-profile-mfa');
insert into public.memberships(org_id, user_id, role) values
  ('e2200000-0000-4000-8000-000000000010', 'e2200000-0000-4000-8000-000000000001', 'owner'),
  ('e2200000-0000-4000-8000-000000000010', 'e2200000-0000-4000-8000-000000000002', 'member');

select is((select polpermissive from pg_catalog.pg_policy where polrelid='public.profiles'::regclass and polname='profiles_mfa_assurance'), false, 'profile assurance restricts existing permissive policies');
select ok(not has_function_privilege('anon', 'private.session_assurance_allowed()', 'EXECUTE'), 'anonymous callers cannot execute assurance helper');
select ok(not has_function_privilege('service_role', 'private.session_assurance_allowed()', 'EXECUTE'), 'machine role receives no assurance helper grant');

select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2200000-0000-4000-8000-000000000003","aal":"aal1"}', true);
set local role authenticated;
select ok(private.session_assurance_allowed(), 'AAL1 without factors is allowed before workspace onboarding');
select is((select count(*)::int from public.profiles where id in ('e2200000-0000-4000-8000-000000000001','e2200000-0000-4000-8000-000000000002','e2200000-0000-4000-8000-000000000003')), 1, 'onboarding actor sees only own profile');
with changed as (update public.profiles set display_mode='3d' where id='e2200000-0000-4000-8000-000000000003' returning id)
select is((select count(*)::int from changed), 1, 'onboarding actor can update own display preference without a workspace');
with changed as (update public.profiles set display_mode='3d' where id='e2200000-0000-4000-8000-000000000001' returning id)
select is((select count(*)::int from changed), 0, 'onboarding does not permit cross-user preference updates');

reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2200000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select is((select count(*)::int from public.profiles where id in ('e2200000-0000-4000-8000-000000000001','e2200000-0000-4000-8000-000000000002','e2200000-0000-4000-8000-000000000003')), 2, 'valid assurance preserves own and shared-workspace profile reads');
with changed as (update public.profiles set display_mode='2d' where id='e2200000-0000-4000-8000-000000000002' returning id)
select is((select count(*)::int from changed), 0, 'shared-workspace visibility does not permit another profile update');

reset role;
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at, secret) values
  ('e2200000-0000-4000-8000-000000000050', 'e2200000-0000-4000-8000-000000000001', 'totp', 'unverified', now(), now(), 'SYNTHETICPROFILEMFATEST');
set local role authenticated;
select ok(private.session_assurance_allowed(), 'an unverified factor does not require profile step-up');
reset role;
update auth.mfa_factors set status='verified', updated_at=now() where id='e2200000-0000-4000-8000-000000000050';
set local role authenticated;
select ok(not private.session_assurance_allowed(), 'live verification denies the existing AAL1 session');
select is((select count(*)::int from public.profiles), 0, 'enrolled AAL1 cannot read own or shared profiles');
with changed as (update public.profiles set display_mode='3d' where id='e2200000-0000-4000-8000-000000000001' returning id)
select is((select count(*)::int from changed), 0, 'enrolled AAL1 cannot update its own display preference');
select throws_ok($$select user_id,status from auth.mfa_factors$$, '42501', null, 'assurance helper does not expose factor enrollment');

reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2200000-0000-4000-8000-000000000001","aal":"aal2"}', true);
set local role authenticated;
select ok(private.session_assurance_allowed(), 'enrolled AAL2 may access profile scope');
select is((select count(*)::int from public.profiles where id in ('e2200000-0000-4000-8000-000000000001','e2200000-0000-4000-8000-000000000002','e2200000-0000-4000-8000-000000000003')), 2, 'AAL2 restores existing profile visibility without exposing an unrelated actor');
with changed as (update public.profiles set display_mode='3d' where id='e2200000-0000-4000-8000-000000000001' returning id)
select is((select count(*)::int from changed), 1, 'enrolled AAL2 can update own display preference');
with changed as (update public.profiles set display_mode='3d' where id='e2200000-0000-4000-8000-000000000002' returning id)
select is((select count(*)::int from changed), 0, 'AAL2 does not allow another actor preference update');

reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2200000-0000-4000-8000-000000000001"}', true);
set local role authenticated;
select ok(not private.session_assurance_allowed(), 'missing assurance fails closed');
select is((select count(*)::int from public.profiles), 0, 'missing assurance does not read profile data');
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2200000-0000-4000-8000-000000000001","aal":"aal3"}', true);
set local role authenticated;
select ok(not private.session_assurance_allowed(), 'unknown assurance fails closed');
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal2"}', true);
set local role authenticated;
select ok(not private.session_assurance_allowed(), 'a missing actor fails closed at AAL2');

reset role;
delete from auth.mfa_factors where id='e2200000-0000-4000-8000-000000000050';
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2200000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select ok(private.session_assurance_allowed(), 'live unenrollment restores AAL1 profile access');

select * from finish();
rollback;
