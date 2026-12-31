-- An administrator runs this only in an isolated database with all migrations.
-- Fake accounts only. Covers custom role creation, the built-in guards, member
-- assignment and deletion (#340, first slice).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('f3400000-0000-4000-8000-000000000001', 'custom-owner@example.invalid', now()),
  ('f3400000-0000-4000-8000-000000000003', 'custom-staff@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('f3400000-0000-4000-8000-000000000010', 'Synthetic custom roles A', 'synthetic-custom-roles-a');
insert into public.memberships(org_id, user_id, role) values
  ('f3400000-0000-4000-8000-000000000010', 'f3400000-0000-4000-8000-000000000001', 'owner'),
  ('f3400000-0000-4000-8000-000000000010', 'f3400000-0000-4000-8000-000000000003', 'member');

create function pg_temp.key_of(p_name text) returns text language sql as $$
  select key from public.roles where name_en = p_name;
$$;
grant execute on function pg_temp.key_of(text) to authenticated;

-- Built-in roles cannot change, whatever the caller.
select throws_ok($$update public.roles set name_en = 'Changed' where key = 'owner'$$, 'P0001', 'Built-in roles cannot be changed', 'a built-in role cannot be renamed');
select throws_ok($$delete from public.roles where key = 'member'$$, 'P0001', 'Built-in roles cannot be changed', 'a built-in role cannot be deleted');
select throws_ok($$delete from public.role_permissions where role_key = 'member'$$, 'P0001', 'Built-in role matrix cannot be changed', 'the built-in matrix cannot be edited');
select ok(not has_function_privilege('anon', 'public.save_custom_role(uuid,text,text,text,text[])', 'EXECUTE'), 'anonymous cannot save custom roles');
select ok(has_function_privilege('authenticated', 'public.delete_custom_role(uuid,text)', 'EXECUTE'), 'signed-in users may call the custom role command, which checks the caller');

-- Owner creates, validates and re-areas a custom role.
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3400000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select isnt(public.save_custom_role('f3400000-0000-4000-8000-000000000010', null, 'Auditor', 'ผู้ตรวจสอบ', array['clients:access', 'hr:access']), null, 'owner creates a custom role');
select ok(pg_temp.key_of('Auditor') ~ '^custom_[0-9a-f]{12}$', 'the new role gets a generated custom key');
select is(
  (select string_agg(permission_key, ',' order by permission_key) from public.role_permissions where role_key = pg_temp.key_of('Auditor')),
  'clients:access,hr:access', 'the matrix holds exactly the areas chosen');
select throws_ok($$select public.save_custom_role('f3400000-0000-4000-8000-000000000010', null, 'Bad', 'Bad', array['no_such:access'])$$, 'P0001', 'Choose known module permissions with view access', 'unknown areas are refused');
select throws_ok($$select public.save_custom_role('f3400000-0000-4000-8000-000000000010', null, 'Bad', 'Bad', array['clients:create'])$$, 'P0001', 'Choose known module permissions with view access', 'action permissions require view access');
select throws_ok($$select public.save_custom_role('f3400000-0000-4000-8000-000000000010', null, '', 'Bad', array['clients:access'])$$, 'P0001', 'Role names need 1 to 60 characters', 'a custom role needs a name');
select lives_ok($$select public.save_custom_role('f3400000-0000-4000-8000-000000000010', pg_temp.key_of('Auditor'), 'Auditor', 'ผู้ตรวจสอบ', array['clients:access'])$$, 'owner re-areas a custom role');
select is(
  (select string_agg(permission_key, ',' order by permission_key) from public.role_permissions where role_key = pg_temp.key_of('Auditor')),
  'clients:access', 're-areaing replaces the matrix');
select lives_ok($$select public.set_member_roles('f3400000-0000-4000-8000-000000000010', 'f3400000-0000-4000-8000-000000000003', array[pg_temp.key_of('Auditor')])$$, 'owner assigns a custom role to staff');

-- The matrix trigger still refuses unknown actions, whatever runs the write.
reset role;
select throws_ok(
  $$insert into public.role_permissions(role_key, permission_key) values (pg_temp.key_of('Auditor'), 'clients:unknown')$$,
  'P0001', 'Choose known module permissions', 'a custom role cannot hold an unknown action');
set local role authenticated;

-- Staff member: the custom role opens its area and nothing else; staff cannot manage roles.
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3400000-0000-4000-8000-000000000003","aal":"aal1"}', true);
select ok('clients:access' = any(public.my_permissions('f3400000-0000-4000-8000-000000000010')), 'the custom role opens its area for the member');
select ok(not ('hr:access' = any(public.my_permissions('f3400000-0000-4000-8000-000000000010'))), 'areas outside the custom role stay closed');
select throws_ok($$select public.save_custom_role('f3400000-0000-4000-8000-000000000010', null, 'Mine', 'ของฉัน', array['clients:access'])$$, 'P0001', 'Only an owner or admin can manage custom roles', 'a member cannot create a custom role');
select throws_ok($$select public.delete_custom_role('f3400000-0000-4000-8000-000000000010', pg_temp.key_of('Auditor'))$$, 'P0001', 'Only an owner or admin can manage custom roles', 'a member cannot delete a custom role');

-- Owner deletes the role: its assignments and matrix go, built-in roles stay.
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3400000-0000-4000-8000-000000000001","aal":"aal1"}', true);
select lives_ok($$select public.delete_custom_role('f3400000-0000-4000-8000-000000000010', pg_temp.key_of('Auditor'))$$, 'owner deletes a custom role');
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3400000-0000-4000-8000-000000000003","aal":"aal1"}', true);
select ok(not ('clients:access' = any(public.my_permissions('f3400000-0000-4000-8000-000000000010'))), 'deleting the role closes its area for the member');
select is((select count(*)::int from public.roles where org_id is not null), 0, 'no custom role remains in the workspace');
-- Owners hold every permission, including the modules of the 29-role matrix (20261231000100); only the clinical
-- clinic module stays with clinic_staff and practitioner (20261114032800). Knowledge-base capabilities are checked separately.
select is((select count(*)::int from public.role_permissions where role_key = 'owner' and permission_key not like 'kb:%'),
  (select count(*)::int from public.permissions where split_part(key, ':', 1) not in ('clinic', 'kb')), 'the owner built-in role keeps every module');

select * from finish();
rollback;
