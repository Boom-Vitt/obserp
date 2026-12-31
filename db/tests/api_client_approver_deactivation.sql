-- Synthetic fixtures on an isolated fully migrated database only.
-- #764: a client's approval pauses while the admin who approved it is
-- deactivated. Issuance, refresh and presented tokens all stop; reactivating
-- the approver or another admin's approval restores the client.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.d764(n int) returns uuid language sql immutable as $$
  select ('a7640000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.d764_hash(tag text) returns text language sql immutable as $$
  select encode(pg_catalog.sha256(pg_catalog.convert_to('synthetic-api-approver-' || tag, 'UTF8')), 'hex');
$$;
create function pg_temp.d764_key(tag text) returns text language sql immutable as $$
  select 'apc_' || left(pg_temp.d764_hash(tag), 32);
$$;
-- Signs in without a session row, as in workspace_user_lifecycle.sql.
create function pg_temp.d764_as(n int) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('sub', pg_temp.d764(n), 'role', 'authenticated', 'aal', 'aal1')::text, true);
$$;
create function pg_temp.d764_client(tag text) returns uuid language sql stable as $$
  select id from public.api_clients where client_key = pg_temp.d764_key(tag);
$$;
-- Service role calls: a fresh client_credentials token, a refresh, and a presented token.
create function pg_temp.d764_service(tag text) returns jsonb language sql as $$
  select public.issue_api_client_service_token(
    pg_temp.d764_key('lab'), pg_temp.d764_hash('lab-secret'), array['system/Patient.read'],
    pg_temp.d764_hash(tag || '-access'), pg_temp.d764_hash(tag || '-refresh'));
$$;
create function pg_temp.d764_refresh(client text, secret text, old_tag text, new_tag text) returns boolean language sql as $$
  select (public.rotate_api_client_refresh(
    pg_temp.d764_key(client), pg_temp.d764_hash(old_tag || '-refresh'),
    case when secret is null then null else pg_temp.d764_hash(secret) end,
    pg_temp.d764_hash(new_tag || '-access'), pg_temp.d764_hash(new_tag || '-refresh'))->>'ok')::boolean;
$$;
create function pg_temp.d764_live(tag text) returns boolean language sql as $$
  select (public.resolve_api_client_access(pg_temp.d764_hash(tag || '-access'))->>'ok')::boolean;
$$;
grant execute on function pg_temp.d764(int), pg_temp.d764_hash(text), pg_temp.d764_key(text), pg_temp.d764_as(int),
  pg_temp.d764_client(text), pg_temp.d764_service(text), pg_temp.d764_refresh(text, text, text, text), pg_temp.d764_live(text)
  to authenticated, service_role;

-- 1 owner, 2 admin who approves and is deactivated, 3 admin who approves again, 4 member.
insert into auth.users (id, email, email_confirmed_at) values
  (pg_temp.d764(1), 'api-approver-owner' || chr(64) || 'example.invalid', now()),
  (pg_temp.d764(2), 'api-approver-admin' || chr(64) || 'example.invalid', now()),
  (pg_temp.d764(3), 'api-approver-peer' || chr(64) || 'example.invalid', now()),
  (pg_temp.d764(4), 'api-approver-member' || chr(64) || 'example.invalid', now());
insert into public.organizations (id, name, slug) values
  (pg_temp.d764(10), 'Synthetic API approver org', 'synthetic-api-approver');
insert into public.memberships (org_id, user_id, role) values
  (pg_temp.d764(10), pg_temp.d764(1), 'owner'),
  (pg_temp.d764(10), pg_temp.d764(2), 'admin'),
  (pg_temp.d764(10), pg_temp.d764(3), 'admin'),
  (pg_temp.d764(10), pg_temp.d764(4), 'member');

select ok(not has_function_privilege('authenticated', 'private.api_client_grant_live(public.api_client_grants)', 'EXECUTE'), 'the live-grant check is not callable by members');
select ok(not has_function_privilege('service_role', 'private.api_client_grant_live(public.api_client_grants)', 'EXECUTE'), 'the live-grant check is not an API');

-- Admin 2 registers and approves a backend lab and a patient app.
set local role authenticated;
select pg_temp.d764_as(2);
select lives_ok(
  $$select public.register_api_client(
      pg_temp.d764(10), pg_temp.d764_key('lab'), 'Example Lab System', 'backend', 'Example Health Partner',
      array[]::text[], 'Example lab desk', 'Thailand', null, false, pg_temp.d764_hash('lab-secret'),
      array['system/Patient.read', 'patient/Appointment.read'], false)$$,
  'admin registers the backend lab');
select lives_ok(
  $$select public.register_api_client(
      pg_temp.d764(10), pg_temp.d764_key('sched'), 'Example Scheduling App', 'patient_app', 'Example Health Partner',
      array['https://app.example.com/callback'], 'Example scheduling desk', 'Thailand', null, true, null,
      array['patient/Appointment.read'], false)$$,
  'admin registers the patient app');
select lives_ok($$select public.approve_api_client(pg_temp.d764(10), pg_temp.d764_client('lab'), false)$$, 'admin approves the lab');
select lives_ok($$select public.approve_api_client(pg_temp.d764(10), pg_temp.d764_client('sched'), false)$$, 'admin approves the patient app');
select pg_temp.d764_as(3);
select throws_ok(
  $$select public.approve_api_client(pg_temp.d764(10), pg_temp.d764_client('lab'), false)$$,
  '22023', 'API client is not awaiting approval',
  'a client whose approver is active cannot be approved again');

-- The member authorizes the patient app; the backend takes a service token.
select pg_temp.d764_as(4);
select lives_ok(
  $$select public.issue_api_client_code(
      pg_temp.d764(10), pg_temp.d764_key('sched'), 'https://app.example.com/callback',
      array['patient/Appointment.read'], pg_temp.d764_hash('user-code'), 'synthetic_pkce_challenge_example_sched_000764')$$,
  'the member starts a PKCE authorization');
reset role;
set local role service_role;
select is((public.exchange_api_client_code(
    pg_temp.d764_key('sched'), 'https://app.example.com/callback', pg_temp.d764_hash('user-code'),
    'synthetic_pkce_challenge_example_sched_000764', null,
    pg_temp.d764_hash('user1-access'), pg_temp.d764_hash('user1-refresh'))->>'ok')::boolean,
  true, 'the member''s app receives a user token');
select is((pg_temp.d764_service('svc1')->>'ok')::boolean, true, 'the backend receives a service token');
select ok(pg_temp.d764_live('svc1') and pg_temp.d764_live('user1'), 'both tokens authenticate while the approver is active');

-- The owner deactivates the approving admin.
reset role;
set local role authenticated;
select pg_temp.d764_as(1);
select lives_ok(format('select public.set_member_active(%L,%L,false)', pg_temp.d764(10), pg_temp.d764(2)), 'the owner deactivates the approving admin');

reset role;
set local role service_role;
select is(pg_temp.d764_service('svc-paused')->>'error', 'invalid_grant', 'issuance: no client_credentials token while the approver is deactivated');
reset role;
select is((select count(*)::int from public.api_client_grants where org_id = pg_temp.d764(10) and grant_kind = 'service'), 1, 'a refused issuance writes no service grant');
set local role service_role;
select is(pg_temp.d764_refresh('lab', 'lab-secret', 'svc1', 'svc-paused-r'), false, 'refresh: the service refresh token is refused');
select is(pg_temp.d764_refresh('sched', null, 'user1', 'user-paused-r'), false, 'refresh: the user refresh token is refused');
select is(pg_temp.d764_live('svc1'), false, 'existing tokens: the service access token stops authenticating');
select is(pg_temp.d764_live('user1'), false, 'existing tokens: the user access token stops authenticating');
reset role;
select is((select count(*)::int from public.api_client_tokens where org_id = pg_temp.d764(10) and revoked_at is not null), 0, 'tokens are suspended, not revoked');
select is((select count(*)::int from public.api_client_tokens where org_id = pg_temp.d764(10)), 2, 'refused refreshes mint no tokens');

set local role authenticated;
select pg_temp.d764_as(4);
select is((select count(*)::int from public.api_clients), 0, 'a member no longer sees the paused clients');
select throws_ok(
  $$select public.issue_api_client_grant(pg_temp.d764(10), pg_temp.d764_key('sched'), array['patient/Appointment.read'])$$,
  '22023', 'API client is not approved', 'a member cannot connect a paused client');
select pg_temp.d764_as(3);
select is((select count(*)::int from public.api_clients where status = 'approved'), 2, 'another admin still sees the paused clients');

-- Reactivation restores the same grants and unexpired tokens.
select pg_temp.d764_as(1);
select lives_ok(format('select public.set_member_active(%L,%L,true)', pg_temp.d764(10), pg_temp.d764(2)), 'the owner reactivates the approving admin');
reset role;
set local role service_role;
select ok(pg_temp.d764_live('svc1') and pg_temp.d764_live('user1'), 'reactivation: existing tokens authenticate again');
select is(pg_temp.d764_refresh('lab', 'lab-secret', 'svc1', 'svc2'), true, 'reactivation: the service refresh token rotates again');
select is(pg_temp.d764_refresh('sched', null, 'user1', 'user2'), true, 'reactivation: the user refresh token rotates again');
select is((pg_temp.d764_service('svc3')->>'ok')::boolean, true, 'reactivation: client_credentials issues again');
reset role;
set local role authenticated;
select pg_temp.d764_as(4);
select is((select count(*)::int from public.api_clients), 2, 'reactivation: the member sees the clients again');

-- Deactivated again, then another admin approves both clients.
select pg_temp.d764_as(1);
select lives_ok(format('select public.set_member_active(%L,%L,false)', pg_temp.d764(10), pg_temp.d764(2)), 'the owner deactivates the approving admin again');
select pg_temp.d764_as(4);
select throws_ok(
  $$select public.approve_api_client(pg_temp.d764(10), (select id from public.api_clients limit 1), false)$$,
  '42501', 'Only an owner or admin can manage API clients', 'a member cannot approve a paused client');
select pg_temp.d764_as(3);
select lives_ok($$select public.approve_api_client(pg_temp.d764(10), pg_temp.d764_client('lab'), false)$$, 're-approval: another admin approves the lab');
select lives_ok($$select public.approve_api_client(pg_temp.d764(10), pg_temp.d764_client('sched'), false)$$, 're-approval: another admin approves the patient app');
select is((select count(*)::int from public.api_clients where reviewer_id = pg_temp.d764(3)), 2, 're-approval: the new admin is the approver of both');
select ok(exists(
  select 1 from public.audit_log where org_id = pg_temp.d764(10) and entity = 'api_client_registry' and action = 'approved'
    and actor_id = pg_temp.d764(3) and (meta->>'approver_deactivated')::boolean and (meta->>'service_grants_retired')::int = 1
), 're-approval writes a security event naming the paused approval');
reset role;
select is(
  (select string_agg(revoke_reason, ',') from public.api_client_grants where org_id = pg_temp.d764(10) and grant_kind = 'service' and user_id = pg_temp.d764(2)),
  'client_reapproved', 're-approval retires the previous approver''s service grant');

set local role service_role;
select is(pg_temp.d764_live('svc3'), false, 're-approval: the previous approver''s service token stays off');
select is(pg_temp.d764_refresh('lab', 'lab-secret', 'svc3', 'svc-retired'), false, 're-approval: the previous approver''s service refresh is refused');
select is((pg_temp.d764_service('svc4')->>'ok')::boolean, true, 're-approval: client_credentials issues a token held by the new approver');
select is(pg_temp.d764_live('svc4'), true, 're-approval: the new service token authenticates');
select ok(pg_temp.d764_live('user2'), 're-approval: the member''s existing user token authenticates again');
select is(pg_temp.d764_refresh('sched', null, 'user2', 'user3'), true, 're-approval: the member''s refresh token rotates');
reset role;
select is(
  (select user_id from public.api_client_grants where org_id = pg_temp.d764(10) and grant_kind = 'service' and revoked_at is null),
  pg_temp.d764(3), 'the live service grant is held by the new approver');

-- Reactivating the previous approver later does not bring their retired grant back.
set local role authenticated;
select pg_temp.d764_as(1);
select lives_ok(format('select public.set_member_active(%L,%L,true)', pg_temp.d764(10), pg_temp.d764(2)), 'the owner reactivates the previous approver');
reset role;
set local role service_role;
select is(pg_temp.d764_live('svc3'), false, 'the retired service token stays off after reactivation');
select is(pg_temp.d764_live('svc4'), true, 'the new approver''s service token keeps working');

reset role;
select ok(not exists(
  select 1 from public.audit_log where org_id = pg_temp.d764(10) and meta::text like '%synthetic-api-approver-%'
), 'security events do not include secret material');

select * from finish();
rollback;
