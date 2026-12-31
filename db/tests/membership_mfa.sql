-- An administrator runs this only in an isolated database with all migrations.
-- Requires real GoTrue auth.mfa_factors and request-aware auth.uid()/auth.jwt().
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('e2100000-0000-4000-8000-000000000001', 'mfa-owner@example.invalid', now()),
  ('e2100000-0000-4000-8000-000000000002', 'mfa-admin@example.invalid', now()),
  ('e2100000-0000-4000-8000-000000000003', 'mfa-accountant@example.invalid', now()),
  ('e2100000-0000-4000-8000-000000000004', 'mfa-member@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('e2100000-0000-4000-8000-000000000010', 'Synthetic MFA A', 'synthetic-mfa-a'),
  ('e2100000-0000-4000-8000-000000000020', 'Synthetic MFA B', 'synthetic-mfa-b');
insert into public.memberships(org_id, user_id, role) values
  ('e2100000-0000-4000-8000-000000000010', 'e2100000-0000-4000-8000-000000000001', 'owner'),
  ('e2100000-0000-4000-8000-000000000010', 'e2100000-0000-4000-8000-000000000002', 'admin'),
  ('e2100000-0000-4000-8000-000000000010', 'e2100000-0000-4000-8000-000000000003', 'accountant'),
  ('e2100000-0000-4000-8000-000000000010', 'e2100000-0000-4000-8000-000000000004', 'member');
insert into public.clients(id, org_id, name) values
  ('e2100000-0000-4000-8000-000000000030', 'e2100000-0000-4000-8000-000000000010', 'Synthetic MFA buyer A'),
  ('e2100000-0000-4000-8000-000000000040', 'e2100000-0000-4000-8000-000000000020', 'Synthetic MFA buyer B');

select ok(not has_function_privilege('anon', 'private.is_org_member(uuid)', 'EXECUTE'), 'anonymous member helper stays denied');
select ok(not has_function_privilege('anon', 'private.is_org_staff(uuid)', 'EXECUTE'), 'anonymous staff helper stays denied');
select ok(not has_function_privilege('anon', 'private.is_org_finance(uuid)', 'EXECUTE'), 'anonymous finance helper stays denied');
select ok(not has_function_privilege('service_role', 'private.is_org_finance(uuid)', 'EXECUTE'), 'service role finance helper stays denied');

select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[true,true,true], 'AAL1 owner without factors keeps normal first-run access');
select is((select count(id)::int from public.clients), 1, 'AAL1 without enrollment reads own workspace only');
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000020'), private.is_org_staff('e2100000-0000-4000-8000-000000000020'), private.is_org_finance('e2100000-0000-4000-8000-000000000020')], array[false,false,false], 'assurance does not grant another workspace');

reset role;
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at, secret) values
  ('e2100000-0000-4000-8000-000000000050', 'e2100000-0000-4000-8000-000000000001', 'totp', 'unverified', now(), now(), 'SYNTHETICMFATESTSECRET');
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[true,true,true], 'unverified factor does not require step-up');

reset role;
update auth.mfa_factors set status='verified', updated_at=now() where id='e2100000-0000-4000-8000-000000000050';
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[false,false,false], 'live verification immediately denies all AAL1 helpers');
select is((select count(id)::int from public.clients), 0, 'enrolled AAL1 session cannot read tenant rows directly');
select throws_ok($$insert into public.clients(org_id,name) values('e2100000-0000-4000-8000-000000000010','Denied MFA buyer')$$, '42501', null, 'enrolled AAL1 session cannot write tenant rows directly');
select throws_ok($$select public.record_purchase_withholding('e2100000-0000-4000-8000-000000000010','e2100000-0000-4000-8000-000000000099',current_date,'pnd3','service_40_8',300)$$, 'P0001', 'Only owners and admins may record withholding', 'financial RPC denies enrolled AAL1 before processing');
select throws_ok($$select user_id,status from auth.mfa_factors$$, '42501', null, 'membership helpers do not disclose enrollment rows');

reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000001","aal":"aal2"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[true,true,true], 'enrolled AAL2 owner passes all helpers');
select is((select count(id)::int from public.clients), 1, 'enrolled AAL2 session reads own tenant rows');

reset role;
delete from auth.mfa_factors where id='e2100000-0000-4000-8000-000000000050';
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[true,true,true], 'live unenrollment restores AAL1 access');

reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000001"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[false,false,false], 'missing assurance fails closed even without enrollment');
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000001","aal":"aal3"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[false,false,false], 'unknown assurance fails closed even without enrollment');
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal2"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[false,false,false], 'missing actor is denied even at AAL2');

reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000002","aal":"aal1"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[true,true,true], 'admin keeps member staff and finance access');
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000003","aal":"aal2"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[true,false,true], 'AAL2 never elevates accountant to staff');
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"e2100000-0000-4000-8000-000000000004","aal":"aal2"}', true);
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[true,false,false], 'AAL2 never elevates member to staff or finance');

reset role;
delete from public.memberships where org_id='e2100000-0000-4000-8000-000000000010' and user_id='e2100000-0000-4000-8000-000000000004';
set local role authenticated;
select is(array[private.is_org_member('e2100000-0000-4000-8000-000000000010'), private.is_org_staff('e2100000-0000-4000-8000-000000000010'), private.is_org_finance('e2100000-0000-4000-8000-000000000010')], array[false,false,false], 'membership removal denies even an AAL2 session');

select * from finish();
rollback;
