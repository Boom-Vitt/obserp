-- An administrator runs this only in an isolated database with all migrations.
-- Fake accounts only. Covers the role catalog, role assignment authority, the
-- caller's module permissions and roles granted through an invitation (#354).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('f3540000-0000-4000-8000-000000000001', 'rbac-owner@example.invalid', now()),
  ('f3540000-0000-4000-8000-000000000002', 'rbac-admin@example.invalid', now()),
  ('f3540000-0000-4000-8000-000000000003', 'rbac-staff@example.invalid', now()),
  ('f3540000-0000-4000-8000-000000000005', 'rbac-outsider@example.invalid', now()),
  ('f3540000-0000-4000-8000-000000000006', 'rbac-invitee@example.invalid', now());
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
select gen_random_uuid(),id,'totp','verified',now(),now() from auth.users where id::text like 'f3540000-%';
insert into public.organizations(id, name, slug) values
  ('f3540000-0000-4000-8000-000000000010', 'Synthetic RBAC A', 'synthetic-rbac-a'),
  ('f3540000-0000-4000-8000-000000000020', 'Synthetic RBAC B', 'synthetic-rbac-b');
insert into public.memberships(org_id, user_id, role) values
  ('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000001', 'owner'),
  ('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000002', 'admin'),
  ('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', 'member'),
  ('f3540000-0000-4000-8000-000000000020', 'f3540000-0000-4000-8000-000000000005', 'owner');

create function pg_temp.roles_of(p_user text) returns text language sql as $$
  select coalesce(string_agg(role_key, ',' order by role_key), '') from public.user_roles
  where org_id = 'f3540000-0000-4000-8000-000000000010' and user_id = ('f3540000-0000-4000-8000-00000000000' || p_user)::uuid;
$$;
create function pg_temp.base_of(p_user text) returns text language sql as $$
  select role::text from public.memberships
  where org_id = 'f3540000-0000-4000-8000-000000000010' and user_id = ('f3540000-0000-4000-8000-00000000000' || p_user)::uuid;
$$;
grant execute on function pg_temp.roles_of(text), pg_temp.base_of(text) to authenticated;

-- Catalog and defaults.
-- 40 from the role matrix (#917) and the three knowledge base job roles of #920 (knowledge_author,
-- knowledge_approver, kb_auditor; 20261231030000_kb_assistant_rbac.sql) and the six hospital workflow roles
-- (20261231100516_workflow_engine.sql).
select is((select count(*)::int from public.roles where org_id is null), 49, 'forty-nine built-in roles are seeded');
-- 61 modules with the executive planner (20261231005800, 20261231070200), and workflows (20261231100516).
select is((select count(*)::int from public.permissions where key not like 'kb:%'), 305, 'five permissions per module are seeded besides the six knowledge-base capabilities');
select is((select count(*)::int from public.role_permissions where role_key = 'owner' and permission_key like '%:access'), 60, 'owner holds every nonclinical registry module');
select ok(not exists(select 1 from public.role_permissions where role_key = 'member' and permission_key in ('audit:access', 'finance:access', 'purchases:access', 'quotes:access', 'network:access', 'payroll:access', 'records:access', 'appointments:access')), 'staff keep no audit, finance, purchases, quotes, network, payroll, emergency-record or appointment access');
select ok(not exists(select 1 from public.role_permissions where role_key in ('sales', 'telesale', 'warehouse', 'hr', 'clinic_staff', 'practitioner') and permission_key in ('finance:access', 'reports:access', 'audit:access', 'network:access')), 'job roles hold no finance, reports, audit or network access');
select is(pg_temp.roles_of('1'), 'owner', 'a new owner membership gets the owner role');
select is(pg_temp.roles_of('3'), 'member', 'a new staff membership gets the staff role');
select ok(not has_table_privilege('anon', 'public.user_roles', 'SELECT'), 'anonymous cannot read role assignments');
select ok(not has_table_privilege('authenticated', 'public.user_roles', 'INSERT,UPDATE,DELETE'), 'members cannot write role assignments directly');
select ok(not has_table_privilege('authenticated', 'public.role_permissions', 'INSERT,UPDATE,DELETE'), 'members cannot edit the built-in matrix');
select ok(not has_function_privilege('anon', 'public.set_member_roles(uuid,uuid,text[])', 'EXECUTE'), 'anonymous cannot assign roles');
select ok(not has_function_privilege('anon', 'public.my_permissions(uuid)', 'EXECUTE'), 'anonymous cannot read permissions');
select ok(
  pg_get_functiondef('public.set_member_roles(uuid,uuid,text[])'::regprocedure) like '%for update;%actor_role not in (''owner'',''admin'')%',
  'role assignment re-checks the caller after taking the workspace lock'
);

-- Staff member: own permissions only, no authority.
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3540000-0000-4000-8000-000000000003","aal":"aal2"}', true);
set local role authenticated;
select ok('notes:access' = any(public.my_permissions('f3540000-0000-4000-8000-000000000010')), 'staff hold the notes module');
select ok(not ('clients:access' = any(public.my_permissions('f3540000-0000-4000-8000-000000000010'))), 'staff do not hold the clients module');
select ok(not ('audit:access' = any(public.my_permissions('f3540000-0000-4000-8000-000000000010'))), 'staff do not hold the audit module');
select is(public.my_permissions('f3540000-0000-4000-8000-000000000020'), '{}'::text[], 'no permissions in a workspace the caller is not in');
select throws_ok($$select public.workspace_acl('f3540000-0000-4000-8000-000000000010')$$, '42501', null, 'staff cannot read the workspace ACL');
select is((select count(*)::int from public.user_roles), 1, 'staff see only their own role assignment');
select throws_ok(
  $$insert into public.user_roles(org_id, user_id, role_key) values ('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', 'owner')$$,
  '42501', null, 'staff cannot grant themselves a role by direct insert');
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', array['admin'])$$,
  'P0001', 'Only an owner or admin can assign roles', 'staff cannot assign roles');

-- A session that must still step up holds nothing.
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3540000-0000-4000-8000-000000000003"}', true);
set local role authenticated;
select is(public.my_permissions('f3540000-0000-4000-8000-000000000010'), '{}'::text[], 'a session without a known assurance level holds no permissions');

-- Admin: assigns job roles, never owner.
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3540000-0000-4000-8000-000000000002","aal":"aal2"}', true);
set local role authenticated;
select throws_ok($$select public.workspace_acl('f3540000-0000-4000-8000-000000000020')$$, '42501', null, 'admin cannot read another workspace ACL');
select is(jsonb_array_length(public.workspace_acl('f3540000-0000-4000-8000-000000000010')->'members'), 3, 'ACL lists only this workspace membership');
select ok((public.workspace_acl('f3540000-0000-4000-8000-000000000010')->'roles') @> '[{"key":"technology_ops"}]', 'unassigned technology role is visible');
select is((select base_role::text from public.roles where key='technology_ops'), 'member', 'technology operations has no administrative base role');
select is((select count(*)::int from public.user_roles), 3, 'an admin sees every assignment in the workspace and none outside it');
select lives_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', array['warehouse', 'sales', 'sales'])$$,
  'admin assigns two job roles');
select is(pg_temp.roles_of('3'), 'sales,warehouse', 'the member now holds exactly the assigned roles');
select is(pg_temp.base_of('3'), 'member', 'job roles keep the staff base role');
select lives_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', array['telesale', 'accountant'])$$,
  'admin adds the accountant role');
select is(pg_temp.base_of('3'), 'accountant', 'the base role follows the highest assigned role');
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', array['owner'])$$,
  'P0001', 'Only an owner can grant or change an owner role', 'admin cannot grant owner');
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000001', array['member'])$$,
  'P0001', 'Only an owner can grant or change an owner role', 'admin cannot change an owner');
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', array['superuser'])$$,
  'P0001', 'Choose at least one known role', 'an unknown role is refused');
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', array[]::text[])$$,
  'P0001', 'Choose at least one known role', 'an empty role list is refused');
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000020', 'f3540000-0000-4000-8000-000000000005', array['member'])$$,
  'P0001', 'Only an owner or admin can assign roles', 'admin has no authority in another workspace');
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000005', array['member'])$$,
  'P0001', 'Member not found in this workspace', 'a user outside the workspace cannot be given a role');
select lives_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000003', array['warehouse', 'sales'])$$,
  'admin returns the member to job roles');
select is(pg_temp.base_of('3'), 'member', 'removing accountant lowers the base role again');

-- The member's permissions are the union of their roles.
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3540000-0000-4000-8000-000000000003","aal":"aal2"}', true);
set local role authenticated;
select ok(public.my_permissions('f3540000-0000-4000-8000-000000000010') @> array['inventory:access', 'deals:access', 'dashboard:access'], 'permissions are the union of the assigned roles');
select ok(not (public.my_permissions('f3540000-0000-4000-8000-000000000010') && array['finance:access', 'timesheets:access', 'audit:access']), 'modules outside the assigned roles stay closed');

-- Owner: invitations with roles, owner grants, last-owner protection.
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3540000-0000-4000-8000-000000000001","aal":"aal2"}', true);
set local role authenticated;
select throws_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000001', array['admin'])$$,
  'P0001', 'A workspace must keep at least one owner', 'the last owner cannot be demoted');
select lives_ok(
  $$insert into public.invitations(org_id, email, role, role_keys, token, invited_by) values ('f3540000-0000-4000-8000-000000000010', 'rbac-invitee@example.invalid', 'member', array['clinic_staff', 'practitioner'], 'rbac-invite-token', 'f3540000-0000-4000-8000-000000000001')$$,
  'owner invites with two roles');
select throws_ok(
  $$insert into public.invitations(org_id, email, role, role_keys, token) values ('f3540000-0000-4000-8000-000000000010', 'rbac-mismatch@example.invalid', 'member', array['admin'], 'rbac-mismatch-token')$$,
  'P0001', 'Invitation roles do not match the base role', 'invitation roles cannot outrank the invitation base role');
select throws_ok(
  $$insert into public.invitations(org_id, email, role, role_keys, token) values ('f3540000-0000-4000-8000-000000000010', 'rbac-unknown@example.invalid', 'member', array['superuser'], 'rbac-unknown-token')$$,
  'P0001', 'Unknown invitation role', 'an unknown invitation role is refused');
select lives_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000002', array['owner'])$$,
  'owner grants owner to the admin');
select is(pg_temp.base_of('2'), 'owner', 'the new owner has the owner base role');
select lives_ok(
  $$select public.set_member_roles('f3540000-0000-4000-8000-000000000010', 'f3540000-0000-4000-8000-000000000001', array['admin', 'hr'])$$,
  'an owner can step down once another owner exists');
select is(pg_temp.base_of('1'), 'admin', 'the former owner is now an admin');

-- Invitee: starts with the invited roles.
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3540000-0000-4000-8000-000000000006","aal":"aal2"}', true);
set local role authenticated;
select is(public.accept_workspace_invitation('rbac-invite-token'), 'f3540000-0000-4000-8000-000000000010'::uuid, 'the invitee accepts');
select is(pg_temp.roles_of('6'), 'clinic_staff,practitioner', 'the invitee holds exactly the invited roles');
select ok(public.my_permissions('f3540000-0000-4000-8000-000000000010') @> array['clients:access', 'projects:access', 'intake:access'], 'the invitee reaches the invited modules');
select ok(not ('deals:access' = any(public.my_permissions('f3540000-0000-4000-8000-000000000010'))), 'and nothing beyond them');

-- Role changes are audited; a base role changed elsewhere re-syncs.
reset role;
select is((select count(*)::int from public.audit_log where org_id = 'f3540000-0000-4000-8000-000000000010' and action = 'roles_changed'), 5, 'every role change is in the audit log');
update public.memberships set role = 'admin' where org_id = 'f3540000-0000-4000-8000-000000000010' and user_id = 'f3540000-0000-4000-8000-000000000003';
select is(pg_temp.roles_of('3'), 'admin', 'a base role changed outside the command resets the member to that built-in role');

select * from finish();
rollback;
