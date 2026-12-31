-- An administrator runs this only in an isolated database with all migrations.
-- Fake accounts only. Covers member deactivation (the member can no longer open
-- the workspace, their history stays) and ownership transfer (#342).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.lc_id(n int) returns uuid language sql immutable as $$
  select ('f3420000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
-- 1 owner, 2 admin, 3 staff, 4 accountant, 6 second admin; 5 owns another workspace.
insert into auth.users(id) select pg_temp.lc_id(n) from generate_series(1, 6) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.lc_id(10), 'Synthetic Lifecycle A', 'synthetic-lifecycle-a'),
  (pg_temp.lc_id(20), 'Synthetic Lifecycle B', 'synthetic-lifecycle-b');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.lc_id(10), pg_temp.lc_id(1), 'owner'),
  (pg_temp.lc_id(10), pg_temp.lc_id(2), 'admin'),
  (pg_temp.lc_id(10), pg_temp.lc_id(3), 'member'),
  (pg_temp.lc_id(10), pg_temp.lc_id(4), 'accountant'),
  (pg_temp.lc_id(10), pg_temp.lc_id(6), 'admin'),
  (pg_temp.lc_id(20), pg_temp.lc_id(5), 'owner');
-- A connector grant held by the staff member, to prove deactivation ends it.
insert into public.mcp_work_clients(id, org_id, client_id, client_name, redirect_uris, registration_source)
  values (pg_temp.lc_id(30), pg_temp.lc_id(10), 'synthetic-lifecycle-client', 'Synthetic client', array['https://client.example.invalid/callback'], 'owner');
insert into public.mcp_work_grants(org_id, client_record_id, user_id, scopes, access_token_hash, access_expires_at)
  values (pg_temp.lc_id(10), pg_temp.lc_id(30), pg_temp.lc_id(3), array['tasks:read'], repeat('a', 64), now() + interval '1 hour');

create function pg_temp.lc_as(n int) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('sub', pg_temp.lc_id(n), 'role', 'authenticated', 'aal', 'aal1')::text, true);
$$;
create function pg_temp.lc_member(n int) returns public.memberships language sql as $$
  select m from public.memberships m where org_id = pg_temp.lc_id(10) and user_id = pg_temp.lc_id(n);
$$;
create function pg_temp.lc_roles(n int) returns text language sql as $$
  select coalesce(string_agg(role_key, ',' order by role_key), '') from public.user_roles
  where org_id = pg_temp.lc_id(10) and user_id = pg_temp.lc_id(n);
$$;
grant execute on function pg_temp.lc_id(int), pg_temp.lc_as(int) to authenticated;

select ok(not has_function_privilege('anon', 'public.set_member_active(uuid,uuid,boolean)', 'EXECUTE'), 'anonymous cannot change member status');
select ok(not has_function_privilege('anon', 'public.transfer_workspace_ownership(uuid,uuid,text)', 'EXECUTE'), 'anonymous cannot transfer ownership');
select ok(not has_function_privilege('service_role', 'public.transfer_workspace_ownership(uuid,uuid,text)', 'EXECUTE'), 'ownership transfer needs a signed-in owner');
select throws_ok(
  format('update public.memberships set deactivated_at = now() where org_id = %L and user_id = %L', pg_temp.lc_id(10), pg_temp.lc_id(1)),
  '23514', null, 'an owner row can never be deactivated');

-- Before deactivation the staff member works normally.
set local role authenticated;
select pg_temp.lc_as(3);
select ok(private.is_org_member(pg_temp.lc_id(10)), 'an active member passes the workspace gate');
select is((select count(*)::int from public.organizations where id = pg_temp.lc_id(10)), 1, 'an active member reads the workspace');
select ok(not public.has_deactivated_membership(), 'an active member has no deactivated workspace');
select throws_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(4)),
  '42501', null, 'staff cannot deactivate a teammate');

-- Authority: outsiders, self, owners and admin-on-admin are refused.
select pg_temp.lc_as(5);
select throws_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(3)),
  '42501', null, 'another workspace''s owner cannot deactivate here');
select pg_temp.lc_as(2);
update public.memberships set deactivated_at = now() where org_id = pg_temp.lc_id(10) and user_id = pg_temp.lc_id(4);
reset role;
select ok((pg_temp.lc_member(4)).deactivated_at is null, 'an admin cannot edit membership status by direct update');
set local role authenticated;
select throws_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(2)),
  'P0001', 'You cannot deactivate your own access', 'nobody deactivates themselves');
select throws_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(1)),
  'P0001', 'Transfer ownership or remove the owner role before deactivating this member', 'an owner is not deactivated');
select throws_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(6)),
  '42501', null, 'an admin cannot deactivate another admin');
select throws_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(5)),
  'P0001', 'Member not found in this workspace', 'a non-member cannot be deactivated');

-- An admin deactivates the staff member.
select lives_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(3)), 'an admin deactivates a staff member');
select lives_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(3)), 'deactivating twice is a no-op');
select is((select count(*)::int from public.memberships where org_id = pg_temp.lc_id(10) and deactivated_at is not null), 1, 'an admin still sees the deactivated member');
reset role;
select ok((pg_temp.lc_member(3)).deactivated_at is not null and (pg_temp.lc_member(3)).deactivated_by = pg_temp.lc_id(2), 'the row records when and by whom');
select is(pg_temp.lc_roles(3), 'member', 'the member''s roles are kept for reactivation');
select is((select count(*)::int from public.audit_log where org_id = pg_temp.lc_id(10) and action = 'member_deactivated' and entity_id = pg_temp.lc_id(3) and actor_id = pg_temp.lc_id(2)), 1, 'deactivation is audited once');
select is((select count(*)::int from public.security_events where org_id = pg_temp.lc_id(10) and event = 'member_deactivated' and target_id = pg_temp.lc_id(3)::text), 1, 'deactivation is a security event');
select ok((select revoked_at is not null and revoke_reason = 'Member deactivated' from public.mcp_work_grants where user_id = pg_temp.lc_id(3)), 'the member''s connector grant is revoked');

-- The deactivated member cannot sign in to the workspace.
set local role authenticated;
select pg_temp.lc_as(3);
select is((select count(*)::int from public.memberships where user_id = pg_temp.lc_id(3)), 0, 'a deactivated member finds no workspace to open');
select ok(not private.is_org_member(pg_temp.lc_id(10)), 'a deactivated member fails the workspace gate');
select is(public.my_permissions(pg_temp.lc_id(10)), '{}'::text[], 'a deactivated member holds no module permissions');
select is((select count(*)::int from public.organizations where id = pg_temp.lc_id(10)), 0, 'a deactivated member cannot read the workspace');
select is((select count(*)::int from public.profiles where id <> pg_temp.lc_id(3)), 0, 'a deactivated member cannot read teammate profiles');
select ok(public.has_deactivated_membership(), 'the sign-in flow can tell the member they were deactivated');
select throws_ok(format('select public.set_member_active(%L, %L, true)', pg_temp.lc_id(10), pg_temp.lc_id(3)),
  '42501', null, 'a deactivated member cannot reactivate themselves');

-- Reactivation restores access with the same roles.
select pg_temp.lc_as(2);
select lives_ok(format('select public.set_member_active(%L, %L, true)', pg_temp.lc_id(10), pg_temp.lc_id(3)), 'an admin reactivates the member');
select pg_temp.lc_as(3);
select ok(private.is_org_member(pg_temp.lc_id(10)), 'a reactivated member passes the workspace gate again');
select ok('notes:access' = any(public.my_permissions(pg_temp.lc_id(10))), 'a reactivated member has their permissions back');
reset role;
select ok((pg_temp.lc_member(3)).deactivated_at is null and (pg_temp.lc_member(3)).deactivated_by is null, 'reactivation clears the status');
select is((select count(*)::int from public.audit_log where org_id = pg_temp.lc_id(10) and action = 'member_reactivated' and entity_id = pg_temp.lc_id(3)), 1, 'reactivation is audited');
select ok((select revoked_at is not null from public.mcp_work_grants where user_id = pg_temp.lc_id(3)), 'a revoked grant stays revoked after reactivation');

-- A deactivated admin loses staff and finance authority.
set local role authenticated;
select pg_temp.lc_as(1);
select lives_ok(format('select public.set_member_active(%L, %L, false)', pg_temp.lc_id(10), pg_temp.lc_id(6)), 'an owner deactivates an admin');
select pg_temp.lc_as(6);
select ok(not private.is_org_staff(pg_temp.lc_id(10)) and not private.is_org_finance(pg_temp.lc_id(10)), 'a deactivated admin fails the staff and finance gates');
select throws_ok(format('select public.set_member_roles(%L, %L, array[''member''])', pg_temp.lc_id(10), pg_temp.lc_id(4)),
  'P0001', 'Only an owner or admin can assign roles', 'a deactivated admin cannot assign roles');
select pg_temp.lc_as(1);
select throws_ok(format('select public.set_member_roles(%L, %L, array[''owner''])', pg_temp.lc_id(10), pg_temp.lc_id(6)),
  '23514', null, 'a deactivated member cannot be made an owner');

-- Ownership transfer: owner only, typed confirmation, active target.
select pg_temp.lc_as(2);
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(3), 'Synthetic Lifecycle A'),
  '42501', null, 'an admin cannot transfer ownership');
select pg_temp.lc_as(5);
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(3), 'Synthetic Lifecycle A'),
  '42501', null, 'another workspace''s owner cannot transfer this one');
select pg_temp.lc_as(1);
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(3), 'wrong name'),
  'P0001', 'Type the workspace name to confirm the transfer', 'the workspace name must be typed');
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, null)', pg_temp.lc_id(10), pg_temp.lc_id(3)),
  'P0001', 'Type the workspace name to confirm the transfer', 'a missing confirmation is refused');
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(1), 'Synthetic Lifecycle A'),
  'P0001', 'You already own this workspace', 'an owner cannot transfer to themselves');
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(6), 'Synthetic Lifecycle A'),
  'P0001', 'Reactivate this member before transferring ownership', 'a deactivated member cannot receive ownership');
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(5), 'Synthetic Lifecycle A'),
  'P0001', 'Member not found in this workspace', 'a non-member cannot receive ownership');
reset role;
select is((select count(*)::int from public.audit_log where org_id = pg_temp.lc_id(10) and action = 'ownership_transferred'), 0, 'refused transfers leave no audit entry');
select is((pg_temp.lc_member(1)).role::text, 'owner', 'refused transfers change nothing');

set local role authenticated;
select pg_temp.lc_as(1);
select lives_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(3), ' Synthetic Lifecycle A '),
  'an owner transfers ownership with the typed workspace name');
select throws_ok(format('select public.transfer_workspace_ownership(%L, %L, %L)', pg_temp.lc_id(10), pg_temp.lc_id(4), 'Synthetic Lifecycle A'),
  '42501', null, 'the previous owner can no longer transfer');
reset role;
select is((pg_temp.lc_member(3)).role::text, 'owner', 'the new owner holds the owner base role');
select is(pg_temp.lc_roles(3), 'member,owner', 'the new owner keeps their other roles');
select is((pg_temp.lc_member(1)).role::text, 'admin', 'the previous owner steps down to admin');
select is(pg_temp.lc_roles(1), 'admin', 'the previous owner holds the admin role only');
select is((select count(*)::int from public.memberships where org_id = pg_temp.lc_id(10) and role = 'owner'), 1, 'the workspace has exactly one owner');
select is((select meta from public.audit_log where org_id = pg_temp.lc_id(10) and action = 'ownership_transferred' and actor_id = pg_temp.lc_id(1)),
  jsonb_build_object('from_user', pg_temp.lc_id(1), 'to_user', pg_temp.lc_id(3), 'previous_base_role', 'member'),
  'the transfer is logged with both parties');
select is((select count(*)::int from public.security_events where org_id = pg_temp.lc_id(10) and event = 'ownership_transferred' and actor_id = pg_temp.lc_id(1) and target_id = pg_temp.lc_id(3)::text), 1, 'the transfer is a security event');

select * from finish();
rollback;
