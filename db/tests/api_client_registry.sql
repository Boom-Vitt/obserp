-- API client registry (#358). Synthetic clients only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.ac_id(n int) returns uuid language sql immutable as $$
  select ('a3580000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.ac_hash(tag text) returns text language sql immutable as $$
  select encode(pg_catalog.sha256(pg_catalog.convert_to('synthetic-api-client-' || tag, 'UTF8')), 'hex');
$$;
create function pg_temp.ac_key(tag text) returns text language sql immutable as $$
  select 'apc_' || left(pg_temp.ac_hash(tag), 32);
$$;
create function pg_temp.ac_actor(n int) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims', json_build_object('sub', pg_temp.ac_id(n), 'role', 'authenticated', 'aal', 'aal1')::text, true);
  perform set_config('request.jwt.claim.sub', pg_temp.ac_id(n)::text, true);
end;
$$;
grant execute on function pg_temp.ac_id(int), pg_temp.ac_hash(text), pg_temp.ac_key(text), pg_temp.ac_actor(int) to authenticated, service_role;

insert into auth.users (id, email, email_confirmed_at) values
  (pg_temp.ac_id(1), 'api-client-owner@example.invalid', now()),
  (pg_temp.ac_id(2), 'api-client-admin@example.invalid', now()),
  (pg_temp.ac_id(3), 'api-client-member@example.invalid', now()),
  (pg_temp.ac_id(4), 'api-client-accountant@example.invalid', now()),
  (pg_temp.ac_id(5), 'api-client-other-owner@example.invalid', now());

insert into public.organizations (id, name, slug) values
  (pg_temp.ac_id(10), 'Synthetic API Client Org A', 'synthetic-api-client-a'),
  (pg_temp.ac_id(20), 'Synthetic API Client Org B', 'synthetic-api-client-b');

insert into public.memberships (org_id, user_id, role) values
  (pg_temp.ac_id(10), pg_temp.ac_id(1), 'owner'),
  (pg_temp.ac_id(10), pg_temp.ac_id(2), 'admin'),
  (pg_temp.ac_id(10), pg_temp.ac_id(3), 'member'),
  (pg_temp.ac_id(10), pg_temp.ac_id(4), 'accountant'),
  (pg_temp.ac_id(20), pg_temp.ac_id(5), 'owner');

select is(
  private.api_client_filter_scopes(
    array['patient/Appointment.read']::text[],
    array['patient/Appointment.read', 'patient/*.read', 'system/Bulk.export']::text[],
    'user'
  ),
  array['patient/Appointment.read']::text[],
  'user grants keep only allowed non-system scopes'
);
select is(
  private.api_client_filter_scopes(
    array['patient/Appointment.read', 'system/Bulk.export']::text[],
    array['patient/Appointment.read', 'system/Bulk.export']::text[],
    'system'
  ),
  array['system/Bulk.export']::text[],
  'service tokens keep only allowed system scopes'
);
select is(
  cardinality(private.api_client_filter_scopes(array['patient/Appointment.read'], array['system/Bulk.export'], 'user')),
  0,
  'a request outside the allow-list intersects to nothing'
);

select ok(not has_table_privilege('anon', 'public.api_clients', 'SELECT'), 'anon cannot read API clients');
select ok(not has_table_privilege('authenticated', 'public.api_client_tokens', 'SELECT'), 'authenticated cannot read token digests');
select ok(not has_table_privilege('service_role', 'public.api_client_tokens', 'SELECT'), 'service role cannot read token tables directly');
select ok(not has_column_privilege('authenticated', 'public.api_clients', 'secret_hash', 'SELECT'), 'secret digests are not a selectable column');
select ok(not has_function_privilege('authenticated', 'public.exchange_api_client_code(text,text,text,text,text,text,text)', 'EXECUTE'), 'members cannot mint tokens directly');
select ok(not has_function_privilege('anon', 'public.register_api_client(uuid,text,text,text,text,text[],text,text,text,boolean,text,text[],boolean)', 'EXECUTE'), 'anonymous users cannot register clients');
select ok(not has_function_privilege('service_role', 'public.register_api_client(uuid,text,text,text,text,text[],text,text,text,boolean,text,text[],boolean)', 'EXECUTE'), 'service role cannot skip owner registration');
select ok(not has_function_privilege('authenticated', 'private.api_client_filter_scopes(text[],text[],text)', 'EXECUTE'), 'scope filtering stays on the server');

select throws_ok(
  $$insert into public.api_clients (
      org_id, client_key, name, client_type, operator_name, redirect_uris, contact, data_location,
      public_client, allowed_scopes, owner_confirmed
    ) values (
      pg_temp.ac_id(10), pg_temp.ac_key('trigger-wild'), 'Trigger App', 'patient_app', 'Example Health Partner',
      array['https://app.example.com/callback'], 'Example scheduling desk', 'Thailand', true,
      array['patient/*.read'], false
    )$$,
  '22023', 'Wildcard scopes require explicit owner confirmation',
  'a wildcard allow-list cannot be stored without owner confirmation'
);
select throws_ok(
  $$insert into public.api_clients (
      org_id, client_key, name, client_type, operator_name, redirect_uris, contact, data_location,
      public_client, allowed_scopes, owner_confirmed, owner_confirmed_by, owner_confirmed_at
    ) values (
      pg_temp.ac_id(10), pg_temp.ac_key('trigger-member'), 'Trigger App', 'patient_app', 'Example Health Partner',
      array['https://app.example.com/callback'], 'Example scheduling desk', 'Thailand', true,
      array['patient/*.read'], true, pg_temp.ac_id(3), now()
    )$$,
  '42501', 'Only an owner can confirm wildcard scopes',
  'a member cannot be recorded as the wildcard confirmer'
);
select throws_ok(
  $$insert into public.api_clients (
      org_id, client_key, name, client_type, operator_name, redirect_uris, contact, data_location,
      public_client, allowed_scopes
    ) values (
      pg_temp.ac_id(10), pg_temp.ac_key('trigger-bulk'), 'Trigger App', 'patient_app', 'Example Health Partner',
      array['https://app.example.com/callback'], 'Example scheduling desk', 'Thailand', true,
      array['system/Bulk.export']
    )$$,
  '22023', 'Bulk and system scopes require a backend client',
  'bulk export cannot be attached to a patient app'
);

set local role authenticated;
select pg_temp.ac_actor(2);
select throws_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(10), pg_temp.ac_key('scheduling'), 'Example Scheduling App', 'patient_app',
      'Example Health Partner', array['http://app.example.com/callback'], 'Example scheduling desk',
      'Thailand', 'DPA-EXAMPLE-001', true, null, array['patient/Appointment.read'], false
    )$$,
  '22023', 'Redirect URI must use https or loopback http without fragments',
  'remote http redirects are rejected'
);
select throws_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(10), pg_temp.ac_key('scheduling'), 'Example Scheduling App', 'patient_app',
      'Example Health Partner', array['https://app.example.com/callback'], 'Example scheduling desk',
      'Thailand', null, true, null, array['system/Bulk.export'], false
    )$$,
  '22023', 'Bulk and system scopes require a backend client',
  'an admin cannot grant bulk export to a patient app'
);
select lives_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(10), pg_temp.ac_key('scheduling'), 'Example Scheduling App', 'patient_app',
      'Example Health Partner', array['https://app.example.com/callback'], 'Example scheduling desk',
      'Thailand', 'DPA-EXAMPLE-001', true, null, array['patient/Appointment.read'], false
    )$$,
  'admin registers Example Scheduling App'
);
select pg_temp.ac_actor(4);
select throws_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(10), pg_temp.ac_key('accountant'), 'Accountant App', 'patient_app',
      'Example Health Partner', array['https://app.example.com/callback'], 'Example scheduling desk',
      'Thailand', null, true, null, array['patient/Appointment.read'], false
    )$$,
  '42501', 'Only an owner or admin can manage API clients',
  'an accountant cannot register clients'
);
select pg_temp.ac_actor(3);
select is((select count(*)::int from public.api_clients), 0, 'a member cannot read a pending client');
select throws_ok(
  $$select public.approve_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('scheduling')), false)$$,
  '42501', 'Only an owner or admin can manage API clients',
  'a member cannot approve clients'
);
select pg_temp.ac_actor(2);
select is((select count(*)::int from public.api_clients where status = 'pending'), 1, 'an admin can read the pending client');
select lives_ok(
  $$select public.approve_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('scheduling')), false)$$,
  'an admin approves a client without wildcard scopes'
);
select lives_ok(
  $$select public.suspend_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('scheduling')))$$,
  'an admin can suspend an approved client'
);
select throws_ok(
  $$select public.issue_api_client_grant(pg_temp.ac_id(10), pg_temp.ac_key('scheduling'), array['patient/Appointment.read'])$$,
  '22023', 'API client is not approved',
  'a suspended client cannot receive a grant'
);
select pg_temp.ac_actor(2);
select lives_ok(
  $$select public.approve_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('scheduling')), false)$$,
  'an admin can approve the client again'
);
select is(
  (select next_review_at - reviewed_at from public.api_clients where client_key = pg_temp.ac_key('scheduling')),
  interval '365 days',
  'a general workspace reviews clients yearly'
);

select pg_temp.ac_actor(3);
select is((select count(*)::int from public.api_clients where status = 'approved'), 1, 'a member can read an approved client');
select is(
  public.issue_api_client_grant(
    pg_temp.ac_id(10), pg_temp.ac_key('scheduling'),
    array['patient/Appointment.read', 'patient/*.read', 'system/Bulk.export']
  )->'scopes',
  '["patient/Appointment.read"]'::jsonb,
  'a request outside the allow-list receives only the allowed scope'
);
select throws_ok(
  $$select public.issue_api_client_grant(pg_temp.ac_id(10), pg_temp.ac_key('scheduling'), array['patient/*.read'])$$,
  '22023', 'No requested scope is allowed for this client',
  'a request with no allowed scope is refused'
);
select lives_ok(
  $$select public.issue_api_client_code(
      pg_temp.ac_id(10), pg_temp.ac_key('scheduling'), 'https://app.example.com/callback',
      array['patient/Appointment.read'], pg_temp.ac_hash('sched-code-bad'),
      'synthetic_pkce_challenge_example_sched_000001'
    )$$,
  'a member can start a PKCE authorization'
);

reset role;
set local role service_role;
select is(
  (public.exchange_api_client_code(
    pg_temp.ac_key('scheduling'), 'https://app.example.com/callback', pg_temp.ac_hash('sched-code-bad'),
    'not-the-challenge', null, pg_temp.ac_hash('sched-access-bad'), pg_temp.ac_hash('sched-refresh-bad')
  )->>'error'),
  'invalid_grant',
  'PKCE mismatch is refused'
);
select is(
  (public.exchange_api_client_code(
    pg_temp.ac_key('scheduling'), 'https://app.example.com/callback', pg_temp.ac_hash('sched-code-bad'),
    'synthetic_pkce_challenge_example_sched_000001', null,
    pg_temp.ac_hash('sched-access-bad'), pg_temp.ac_hash('sched-refresh-bad')
  )->>'error'),
  'invalid_grant',
  'a presented authorization code cannot be replayed'
);

reset role;
set local role authenticated;
select pg_temp.ac_actor(3);
select lives_ok(
  $$select public.issue_api_client_code(
      pg_temp.ac_id(10), pg_temp.ac_key('scheduling'), 'https://app.example.com/callback',
      array['patient/Appointment.read'], pg_temp.ac_hash('sched-code-ok'),
      'synthetic_pkce_challenge_example_sched_000001'
    )$$,
  'a fresh PKCE code can be issued'
);
reset role;
set local role service_role;
select is(
  (public.exchange_api_client_code(
    pg_temp.ac_key('scheduling'), 'https://app.example.com/callback', pg_temp.ac_hash('sched-code-ok'),
    'synthetic_pkce_challenge_example_sched_000001', null,
    pg_temp.ac_hash('sched-access-1'), pg_temp.ac_hash('sched-refresh-1')
  )->>'expires_in')::int,
  900,
  'standard access tokens last fifteen minutes'
);
select is((public.resolve_api_client_access(pg_temp.ac_hash('sched-access-1'))->>'ok')::boolean, true, 'a fresh access token resolves');
select is(
  (public.rotate_api_client_refresh(
    pg_temp.ac_key('scheduling'), pg_temp.ac_hash('sched-refresh-1'), null,
    pg_temp.ac_hash('sched-access-2'), pg_temp.ac_hash('sched-refresh-2')
  )->>'ok')::boolean,
  true,
  'refresh tokens rotate'
);
select is((public.resolve_api_client_access(pg_temp.ac_hash('sched-access-1'))->>'ok')::boolean, false, 'rotation invalidates the previous access token');
select is(
  (public.rotate_api_client_refresh(
    pg_temp.ac_key('scheduling'), pg_temp.ac_hash('sched-refresh-1'), null,
    pg_temp.ac_hash('sched-access-3'), pg_temp.ac_hash('sched-refresh-3')
  )->>'ok')::boolean,
  false,
  'a rotated refresh token cannot be reused'
);
select is((public.resolve_api_client_access(pg_temp.ac_hash('sched-access-2'))->>'ok')::boolean, true, 'the replacement access token resolves');

reset role;
set local role authenticated;
select pg_temp.ac_actor(3);
select lives_ok(
  $$select public.revoke_api_client_grant(
      pg_temp.ac_id(10),
      (select id from public.api_client_grants where org_id = pg_temp.ac_id(10) and user_id = pg_temp.ac_id(3) and revoked_at is null),
      'member revoked'
    )$$,
  'the grant holder can revoke the grant'
);
reset role;
set local role service_role;
select is((public.resolve_api_client_access(pg_temp.ac_hash('sched-access-2'))->>'ok')::boolean, false, 'revoking a grant invalidates its token on the next request');

reset role;
set local role authenticated;
select pg_temp.ac_actor(2);
select throws_ok(
  $$select public.set_api_client_scopes(
      pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('scheduling')),
      array['patient/*.read'], true
    )$$,
  '42501', 'Only an owner can confirm wildcard scopes',
  'an admin cannot confirm a wildcard scope'
);
select pg_temp.ac_actor(1);
select throws_ok(
  $$select public.set_api_client_scopes(
      pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('scheduling')),
      array['patient/*.read'], false
    )$$,
  '22023', 'Wildcard scopes require explicit owner confirmation',
  'the owner must confirm a wildcard scope explicitly'
);
select lives_ok(
  $$select public.set_api_client_scopes(
      pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('scheduling')),
      array['patient/Appointment.read', 'patient/*.read'], true
    )$$,
  'the owner can confirm a wildcard scope'
);

select throws_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(10), pg_temp.ac_key('lab'), 'Example Lab System', 'backend',
      'Example Health Partner', array[]::text[], 'Example lab desk', 'Thailand', 'DPA-EXAMPLE-001',
      false, pg_temp.ac_hash('lab-secret'),
      array['patient/Appointment.read', 'system/Patient.read', 'system/Bulk.export', 'system/*.read'],
      false
    )$$,
  '22023', 'Wildcard scopes require explicit owner confirmation',
  'lab wildcard scopes are refused without confirmation'
);
select pg_temp.ac_actor(2);
select throws_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(10), pg_temp.ac_key('lab'), 'Example Lab System', 'backend',
      'Example Health Partner', array[]::text[], 'Example lab desk', 'Thailand', 'DPA-EXAMPLE-001',
      false, pg_temp.ac_hash('lab-secret'),
      array['patient/Appointment.read', 'system/Patient.read', 'system/Bulk.export', 'system/*.read'],
      true
    )$$,
  '42501', 'Only an owner can confirm wildcard scopes',
  'an admin cannot confirm the lab wildcard'
);
select pg_temp.ac_actor(1);
select lives_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(10), pg_temp.ac_key('lab'), 'Example Lab System', 'backend',
      'Example Health Partner', array[]::text[], 'Example lab desk', 'Thailand', 'DPA-EXAMPLE-001',
      false, pg_temp.ac_hash('lab-secret'),
      array['patient/Appointment.read', 'system/Patient.read', 'system/Bulk.export', 'system/*.read'],
      true
    )$$,
  'the owner registers Example Lab System with an explicit wildcard confirmation'
);
select throws_ok(
  $$select public.set_api_client_scopes(
      pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('lab')),
      array['*.*'], false
    )$$,
  '22023', 'Wildcard scopes require explicit owner confirmation',
  'the global wildcard still requires confirmation'
);
select lives_ok(
  $$select public.set_api_client_scopes(
      pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('lab')),
      array['*.*'], true
    )$$,
  'the owner can confirm the global wildcard on a general workspace'
);
select lives_ok(
  $$select public.set_api_client_scopes(
      pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('lab')),
      array['patient/Appointment.read', 'system/Patient.read', 'system/Bulk.export', 'system/*.read'], true
    )$$,
  'the owner can return the lab allow-list to named system scopes'
);

reset role;
set local role service_role;
select is(
  (public.issue_api_client_service_token(
    pg_temp.ac_key('lab'), pg_temp.ac_hash('lab-secret'), array['system/Bulk.export'],
    pg_temp.ac_hash('lab-access-early'), pg_temp.ac_hash('lab-refresh-early')
  )->>'error'),
  'invalid_client',
  'bulk export is refused before the backend client is approved'
);

reset role;
set local role authenticated;
select pg_temp.ac_actor(1);
select throws_ok(
  $$select public.issue_api_client_grant(pg_temp.ac_id(10), pg_temp.ac_key('lab'), array['patient/Appointment.read'])$$,
  '22023', 'API client is not approved',
  'a pending lab client cannot receive a user grant'
);
select pg_temp.ac_actor(2);
select throws_ok(
  $$select public.approve_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('lab')), true)$$,
  '42501', 'Only an owner can confirm wildcard scopes',
  'an admin cannot approve a wildcard client'
);
select pg_temp.ac_actor(1);
select throws_ok(
  $$select public.approve_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('lab')), false)$$,
  '22023', 'Wildcard scopes require explicit owner confirmation',
  'approval of a wildcard client requires the confirmation step'
);
select lives_ok(
  $$select public.approve_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('lab')), true)$$,
  'the owner approves the lab client with confirmation'
);
select pg_temp.ac_actor(3);
select is(
  public.issue_api_client_grant(
    pg_temp.ac_id(10), pg_temp.ac_key('lab'),
    array['patient/Appointment.read', 'system/Bulk.export', 'system/*.read']
  )->'scopes',
  '["patient/Appointment.read"]'::jsonb,
  'a user grant drops system and bulk scopes'
);

reset role;
set local role service_role;
select is(
  (public.issue_api_client_service_token(
    pg_temp.ac_key('lab'), pg_temp.ac_hash('wrong'), array['system/Bulk.export'],
    pg_temp.ac_hash('lab-access-wrong'), pg_temp.ac_hash('lab-refresh-wrong')
  )->>'ok')::boolean,
  false,
  'a wrong client secret is refused'
);
select set_config('api_client.lab_token', public.issue_api_client_service_token(
  pg_temp.ac_key('lab'), pg_temp.ac_hash('lab-secret'),
  array['patient/Appointment.read', 'system/Bulk.export', 'system/*.read'],
  pg_temp.ac_hash('lab-access'), pg_temp.ac_hash('lab-refresh')
)::text, true);
select is((current_setting('api_client.lab_token')::jsonb->'scopes'), '["system/Bulk.export","system/*.read"]'::jsonb, 'an approved backend receives only its system scopes');
select is((current_setting('api_client.lab_token')::jsonb->>'expires_in')::int, 900, 'backend access tokens stay short-lived');
select is((public.resolve_api_client_access(pg_temp.ac_hash('lab-access'))->>'ok')::boolean, true, 'the lab access token resolves');

reset role;
set local role authenticated;
select pg_temp.ac_actor(1);
select lives_ok(
  $$select public.revoke_api_client(pg_temp.ac_id(10), (select id from public.api_clients where client_key = pg_temp.ac_key('lab')))$$,
  'the owner can revoke the lab client'
);
reset role;
set local role service_role;
select is((public.resolve_api_client_access(pg_temp.ac_hash('lab-access'))->>'ok')::boolean, false, 'revoking a client invalidates its token on the next request');
select is(
  (public.rotate_api_client_refresh(
    pg_temp.ac_key('lab'), pg_temp.ac_hash('lab-refresh'), pg_temp.ac_hash('lab-secret'),
    pg_temp.ac_hash('lab-access-after'), pg_temp.ac_hash('lab-refresh-after')
  )->>'ok')::boolean,
  false,
  'a revoked client cannot refresh'
);

reset role;
set local role authenticated;
select pg_temp.ac_actor(5);
select lives_ok($$select public.set_business_type(pg_temp.ac_id(20), 'clinic', 'general', false)$$, 'owner saves the clinic preset');
select throws_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(20), pg_temp.ac_key('clinic-star'), 'Example Global App', 'backend',
      'Example Health Partner', array[]::text[], 'Example lab desk', 'Thailand', null,
      false, pg_temp.ac_hash('clinic-secret'), array['*.*'], true
    )$$,
  '22023', 'This workspace preset does not allow the global wildcard scope',
  'a clinic preset rejects the global wildcard even with confirmation'
);
select throws_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(20), pg_temp.ac_key('clinic-lab'), 'Example Clinic Lab', 'backend',
      'Example Health Partner', array[]::text[], 'Example lab desk', 'Thailand', null,
      false, pg_temp.ac_hash('clinic-secret'), array['system/Patient.read'], false
    )$$,
  '22023', 'Health workspace presets require owner confirmation for system scopes',
  'clinic system scopes require an explicit confirmation'
);
select lives_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(20), pg_temp.ac_key('clinic-lab'), 'Example Clinic Lab', 'backend',
      'Example Health Partner', array[]::text[], 'Example lab desk', 'Thailand', null,
      false, pg_temp.ac_hash('clinic-secret'), array['system/Patient.read'], true
    )$$,
  'the clinic owner confirms the system scope'
);
select lives_ok(
  $$select public.approve_api_client(pg_temp.ac_id(20), (select id from public.api_clients where client_key = pg_temp.ac_key('clinic-lab')), true)$$,
  'the clinic owner approves the lab'
);
select is(
  (select next_review_at - reviewed_at from public.api_clients where client_key = pg_temp.ac_key('clinic-lab')),
  interval '90 days',
  'a clinic workspace reviews clients every ninety days'
);
select lives_ok(
  $$select public.register_api_client(
      pg_temp.ac_id(20), pg_temp.ac_key('clinic-app'), 'Example Clinic Scheduling App', 'patient_app',
      'Example Health Partner', array['https://app.example.com/callback'], 'Example scheduling desk',
      'Thailand', null, true, null, array['patient/*.read'], true
    )$$,
  'a clinic patient app can use a named wildcard after owner confirmation'
);
select lives_ok(
  $$select public.approve_api_client(pg_temp.ac_id(20), (select id from public.api_clients where client_key = pg_temp.ac_key('clinic-app')), true)$$,
  'the clinic owner approves the patient app'
);
select lives_ok(
  $$select public.issue_api_client_code(
      pg_temp.ac_id(20), pg_temp.ac_key('clinic-app'), 'https://app.example.com/callback',
      array['patient/*.read'], pg_temp.ac_hash('clinic-code'),
      'synthetic_pkce_challenge_example_sched_000001'
    )$$,
  'the clinic owner can authorize the patient app'
);

reset role;
set local role service_role;
select is(
  (public.issue_api_client_service_token(
    pg_temp.ac_key('clinic-lab'), pg_temp.ac_hash('clinic-secret'), array['system/Patient.read'],
    pg_temp.ac_hash('clinic-access'), pg_temp.ac_hash('clinic-refresh')
  )->>'expires_in')::int,
  300,
  'clinic access tokens last five minutes'
);
select is(
  (public.exchange_api_client_code(
    pg_temp.ac_key('clinic-app'), 'https://app.example.com/callback', pg_temp.ac_hash('clinic-code'),
    'synthetic_pkce_challenge_example_sched_000001', null,
    pg_temp.ac_hash('clinic-app-access'), pg_temp.ac_hash('clinic-app-refresh')
  )->>'expires_in')::int,
  300,
  'clinic user tokens use the shorter health lifetime'
);

reset role;
set local role authenticated;
select pg_temp.ac_actor(1);
select ok(exists(
  select 1 from public.audit_log
  where org_id = pg_temp.ac_id(10) and entity = 'api_client_registry' and action = 'approved'
), 'approval writes a security event');
select ok(exists(
  select 1 from public.audit_log
  where org_id = pg_temp.ac_id(10) and entity = 'api_client_registry' and action = 'scopes_changed'
), 'a scope change writes a security event');
select ok(exists(
  select 1 from public.audit_log
  where org_id = pg_temp.ac_id(10) and entity = 'api_client_registry' and action = 'revoked'
), 'revocation writes a security event');
select ok(exists(
  select 1 from public.audit_log
  where org_id = pg_temp.ac_id(10) and entity = 'api_client_grant' and action = 'grant_revoked'
), 'grant revocation writes a security event');
select ok(exists(
  select 1 from public.audit_log
  where org_id = pg_temp.ac_id(10) and entity = 'api_client_token' and action = 'token_issued'
), 'token issue writes a security event');
select ok(exists(
  select 1 from public.audit_log
  where org_id = pg_temp.ac_id(10) and entity = 'api_client_token' and action = 'token_rotated'
), 'token rotation writes a security event');
select throws_ok(
  $$insert into public.audit_log(org_id, actor_id, entity, action, summary)
    values (pg_temp.ac_id(10), pg_temp.ac_id(1), 'api_client_registry', 'forged', 'Forged')$$,
  '42501', null,
  'api client security events cannot be forged'
);
select throws_ok($$select secret_hash from public.api_clients$$, '42501', null, 'authenticated sessions cannot read secret digests');
select pg_temp.ac_actor(5);
select is((select count(*)::int from public.api_clients where org_id = pg_temp.ac_id(10)), 0, 'another workspace cannot read these clients');

reset role;
select is(
  (select secret_hash from public.api_clients where client_key = pg_temp.ac_key('lab')),
  pg_temp.ac_hash('lab-secret'),
  'the lab secret is stored only as a digest'
);
select ok(
  (select secret_hash is null from public.api_clients where client_key = pg_temp.ac_key('scheduling')),
  'a public client has no secret'
);
select ok(
  not exists (
    select 1 from public.api_clients
    where secret_hash = 'synthetic-api-client-lab-secret'
       or contact like '%@%'
       or operator_name like '%@%'
  ),
  'client rows do not keep a plaintext secret or an email address'
);
select ok(
  not exists (
    select 1 from public.audit_log
    where org_id in (pg_temp.ac_id(10), pg_temp.ac_id(20))
      and meta::text like '%synthetic-api-client-%'
  ),
  'security events do not include secret material'
);

select * from finish();
rollback;
