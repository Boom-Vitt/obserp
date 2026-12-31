begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- public.session_context() (perf F3) replaces a render's getUser plus four serial reads (memberships and
-- profiles, organizations, my_permissions, required_workspace_sso). It must say exactly what those separate
-- reads say, for every kind of caller, and it must refuse a session that was deleted in the very next call.

create function pg_temp.sc_id(n int) returns uuid language sql immutable as $$
  select ('61000000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
-- A token for `actor` and its session `sid` (null: a legacy token without session_id).
create function pg_temp.sc_as(actor int, sid int default null, aal text default 'aal1') returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_strip_nulls(jsonb_build_object('sub',pg_temp.sc_id(actor),'role','authenticated',
    'session_id',case when sid is null then null else pg_temp.sc_id(sid) end,'aal',aal))::text, true);
$$;
-- The body of private.session_assurance_allowed() before it called private.account_session_live()
-- (20261201190000_strong_authentication.sql), kept verbatim to prove the split changed nothing except that a
-- banned or deleted account is now refused.
create function pg_temp.sc_gate_before() returns boolean language plpgsql stable security definer set search_path = '' as $$
declare actor_id uuid; claims jsonb;
begin
  if session_user in ('postgres', 'boombignose')
    and pg_catalog.current_setting('role', true) in ('none', 'postgres', 'boombignose') then return true; end if;
  actor_id := auth.uid();
  if actor_id is null then return false; end if;
  claims := auth.jwt();
  if exists (
    select 1 from auth.identities g join auth.users u on u.id = g.user_id
    where g.user_id = actor_id and g.provider = 'google' and (
      u.email is null or btrim(u.email) = ''
      or g.identity_data -> 'email_verified' is distinct from 'true'::jsonb
      or jsonb_typeof(g.identity_data -> 'email') is distinct from 'string'
      or lower(btrim(g.identity_data ->> 'email')) is distinct from lower(btrim(u.email))
      or exists (select 1 from auth.identities e where e.user_id = g.user_id and e.provider = 'email' and (
        e.identity_data -> 'email_verified' is distinct from 'true'::jsonb
        or jsonb_typeof(e.identity_data -> 'email') is distinct from 'string'
        or lower(btrim(e.identity_data ->> 'email')) is distinct from lower(btrim(u.email))
      ))
    )
  ) then return false; end if;
  if not (claims ? 'session_id') and exists (
    select 1 from private.native_session_accounts a where a.user_id=actor_id
  ) then return false; end if;
  if claims ? 'session_id' and not exists (
    select 1 from auth.sessions s where s.user_id = actor_id
      and s.id::text = (claims ->> 'session_id')
      and (s.not_after is null or s.not_after > now())
  ) then return false; end if;
  if coalesce((select totp_required from private.authentication_policy where singleton), true) then
    return coalesce(claims ->> 'aal' = 'aal2' and exists (
      select 1 from auth.mfa_factors f where f.user_id = actor_id
        and f.factor_type = 'totp' and f.status = 'verified'
    ), false);
  end if;
  if claims ->> 'aal' = 'aal2' then return true; end if;
  if claims ->> 'aal' = 'aal1' then
    return not exists (select 1 from auth.mfa_factors f where f.user_id = actor_id and f.status = 'verified');
  end if;
  return false;
end;
$$;

-- One caller, one set of expectations. `want_*` are written out by hand from the rules the app applied before
-- (lib/auth.ts); everything else is read the old way, as the same caller under row level security, and compared.
-- `gate` also compares with private.session_assurance_allowed(): with the app's flag equal to the database
-- policy, "valid and allowed" and the row security gate must be the same answer. `retired` marks a banned or
-- deleted account: the previous gate let it through, the gate now refuses it.
create function pg_temp.sc_check(label text, actor int, sid int, aal text, preferred uuid, required boolean,
  want_valid boolean, want_assurance text, want_org uuid, gate boolean default true, retired boolean default false)
returns setof text language plpgsql as $$
declare c record; orgs uuid[]; roles public.role_enum[]; pick int; org_name text; perms text[]; sso uuid; p record;
begin
  perform pg_temp.sc_as(actor, sid, aal);
  select * into c from public.session_context(preferred, required);
  return next is(c.session_valid, want_valid, label || ': session validity');
  if retired then
    return next is(pg_temp.sc_gate_before(), true, label || ': the previous gate let it through');
    return next is(private.session_assurance_allowed(), false, label || ': the row security gate now refuses it');
  else
    return next is(pg_temp.sc_gate_before(), private.session_assurance_allowed(), label || ': the row security gate is unchanged by the split');
  end if;
  if not want_valid then
    return next is(private.session_assurance_allowed(), false, label || ': the row security gate refuses an invalid session');
    return next is(to_jsonb(c) - 'session_valid' - 'assurance', jsonb_build_object('user_id',null,'session_id',null,'email',null,
      'has_verified_totp',false,'org_id',null,'org_name',null,'role',null,'permissions',null,'segment',null,'locale',null,
      'display_mode',null,'sso_org_id',null), label || ': nothing but the refusal is returned');
    return next is(c.assurance, 'unavailable', label || ': an invalid session is never allowed');
    return;
  end if;
  return next is(c.assurance, want_assurance, label || ': assurance state');
  return next is(c.org_id, want_org, label || ': active workspace');
  return next is(c.user_id, pg_temp.sc_id(actor), label || ': user');
  return next is(c.email, ('sc' || actor || '@example.test'), label || ': email is the account email');
  return next is(c.session_id, case when sid is null then null else pg_temp.sc_id(sid)::text end, label || ': the session that was checked');
  -- The memberships read of getOrgContext: own rows under row security, oldest first, the chosen one if it is among them.
  select array_agg(m.org_id order by m.created_at, m.org_id), array_agg(m.role order by m.created_at, m.org_id) into orgs, roles
    from public.memberships m where m.user_id = auth.uid();
  pick := coalesce(array_position(orgs, preferred), 1);
  return next is(c.org_id, orgs[pick], label || ': workspace equals the membership read');
  return next is(c.role, roles[pick], label || ': role equals the membership read');
  select o.name into org_name from public.organizations o where o.id = orgs[pick];
  return next is(c.org_name, org_name, label || ': workspace name equals the organizations read');
  perms := case when orgs[pick] is null then null else public.my_permissions(orgs[pick]) end;
  return next is(c.permissions, perms, label || ': permissions equal my_permissions');
  select pr.segment, pr.locale, pr.display_mode into p from public.profiles pr where pr.id = auth.uid();
  return next is(c.segment, p.segment, label || ': segment equals the profile read');
  return next is(c.locale, p.locale, label || ': locale equals the profile read');
  return next is(c.display_mode, p.display_mode, label || ': display mode equals the profile read');
  sso := case when orgs[pick] is null then public.required_workspace_sso() end;
  return next is(c.sso_org_id, sso, label || ': required SSO workspace equals required_workspace_sso');
  if gate then
    return next is(c.assurance = 'allowed', private.session_assurance_allowed(), label || ': allowed agrees with the row security gate');
  end if;
end;
$$;

-- ── Fixtures ────────────────────────────────────────────────────────────────
update private.authentication_policy set totp_required = false;
insert into auth.users(id, email) select pg_temp.sc_id(n), 'sc' || n || '@example.test' from generate_series(1, 30) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.sc_id(1001), 'Example A', 'sc-a'), (pg_temp.sc_id(1002), 'Example B', 'sc-b'),
  (pg_temp.sc_id(1003), 'Example SSO', 'sc-sso'), (pg_temp.sc_id(1004), 'Example C', 'sc-c');
insert into public.memberships(org_id, user_id, role, created_at, deactivated_at) values
  (pg_temp.sc_id(1001), pg_temp.sc_id(1), 'owner', '2026-01-01', null),    -- owner
  (pg_temp.sc_id(1001), pg_temp.sc_id(2), 'member', '2026-01-02', null),   -- member without the finance module
  (pg_temp.sc_id(1001), pg_temp.sc_id(3), 'member', '2026-01-03', null),   -- view only
  (pg_temp.sc_id(1001), pg_temp.sc_id(4), 'member', '2026-01-04', now()),  -- deactivated
  (pg_temp.sc_id(1002), pg_temp.sc_id(6), 'member', '2026-01-06', null),   -- other workspace only
  (pg_temp.sc_id(1003), pg_temp.sc_id(7), 'member', '2026-01-07', null),   -- SSO required, password session
  (pg_temp.sc_id(1003), pg_temp.sc_id(8), 'member', '2026-01-08', null),   -- SSO required, provider session
  (pg_temp.sc_id(1003), pg_temp.sc_id(9), 'owner', '2026-01-09', null),    -- SSO owner keeps the password break-glass
  (pg_temp.sc_id(1001), pg_temp.sc_id(10), 'member', '2026-01-10', null),  -- verified factor, aal1
  (pg_temp.sc_id(1001), pg_temp.sc_id(11), 'member', '2026-01-11', null),  -- verified factor, aal2
  (pg_temp.sc_id(1001), pg_temp.sc_id(12), 'member', '2026-01-12', null),  -- no factor
  (pg_temp.sc_id(1001), pg_temp.sc_id(13), 'member', '2026-01-13', null),  -- signed out
  (pg_temp.sc_id(1001), pg_temp.sc_id(14), 'member', '2026-01-14', null),  -- signed out everywhere
  (pg_temp.sc_id(1001), pg_temp.sc_id(15), 'member', '2026-01-15', null),  -- banned
  (pg_temp.sc_id(1001), pg_temp.sc_id(16), 'member', '2026-01-16', null),  -- deleted
  (pg_temp.sc_id(1001), pg_temp.sc_id(17), 'member', '2026-01-17', null),  -- expired session
  (pg_temp.sc_id(1001), pg_temp.sc_id(18), 'member', '2026-01-18', null),  -- native account
  (pg_temp.sc_id(1001), pg_temp.sc_id(19), 'member', '2026-01-19', null),  -- ban that has ended
  (pg_temp.sc_id(1001), pg_temp.sc_id(21), 'member', '2026-01-21', null),  -- never had a session (legacy token)
  (pg_temp.sc_id(1001), pg_temp.sc_id(20), 'member', '2026-01-20', null),  -- member of two workspaces: older A ...
  (pg_temp.sc_id(1002), pg_temp.sc_id(20), 'admin', '2026-02-20', null),   -- ... newer B
  (pg_temp.sc_id(1004), pg_temp.sc_id(20), 'member', '2026-03-20', now());  -- deactivated C
-- u5 had a membership that was revoked: it is gone.
insert into public.memberships(org_id, user_id, role) values (pg_temp.sc_id(1001), pg_temp.sc_id(5), 'member');
delete from public.memberships where user_id = pg_temp.sc_id(5);

-- Module roles: sales has no finance module; the view-only role may only open clients.
delete from public.user_roles where user_id = pg_temp.sc_id(2) and org_id = pg_temp.sc_id(1001);
insert into public.user_roles(org_id, user_id, role_key) values
  (pg_temp.sc_id(1001), pg_temp.sc_id(2), 'sales'),
  (pg_temp.sc_id(1001), pg_temp.sc_id(19), 'sales')
  on conflict do nothing;
insert into public.roles(key, name_en, name_th, base_role, position, org_id)
  values ('custom_610000000003', 'Synthetic view only', 'ดูอย่างเดียว', 'member', 32000, pg_temp.sc_id(1001));
insert into public.role_permissions(role_key, permission_key) values ('custom_610000000003', 'clients:access');
delete from public.user_roles where user_id = pg_temp.sc_id(3) and org_id = pg_temp.sc_id(1001);
insert into public.user_roles(org_id, user_id, role_key) values (pg_temp.sc_id(1001), pg_temp.sc_id(3), 'custom_610000000003');

insert into public.clients(id, org_id, name) values (pg_temp.sc_id(4001), pg_temp.sc_id(1001), 'Example client');
update public.profiles set segment = 'sme', locale = 'en', display_mode = '3d' where id = pg_temp.sc_id(1);
update public.profiles set segment = 'startup', locale = 'th' where id = pg_temp.sc_id(2);
update public.profiles set segment = 'individual' where id = pg_temp.sc_id(20);

insert into auth.sessions(id, user_id, created_at, updated_at, not_after) select pg_temp.sc_id(100 + n), pg_temp.sc_id(n), now(), now(), null
  from generate_series(1, 20) n where n not in (5, 13, 17);
insert into auth.sessions(id, user_id, created_at, updated_at, not_after) values
  (pg_temp.sc_id(105), pg_temp.sc_id(5), now(), now(), null),
  (pg_temp.sc_id(117), pg_temp.sc_id(17), now(), now(), now() - interval '1 minute'),
  (pg_temp.sc_id(214), pg_temp.sc_id(14), now(), now(), null);
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at) values
  (pg_temp.sc_id(2010), pg_temp.sc_id(10), 'totp', 'verified', now(), now()),
  (pg_temp.sc_id(2011), pg_temp.sc_id(11), 'totp', 'verified', now(), now()),
  (pg_temp.sc_id(2003), pg_temp.sc_id(3), 'totp', 'unverified', now(), now());
update auth.users set banned_until = now() + interval '1 day' where id = pg_temp.sc_id(15);
update auth.users set deleted_at = now() where id = pg_temp.sc_id(16);
update auth.users set banned_until = now() - interval '1 hour' where id = pg_temp.sc_id(19);
-- Every account that ever had a session is a native account (account_device_alerts): its tokens must carry session_id.

-- Workspace SSO: required in "Example SSO"; user 8 holds a live provider session, user 9 is its owner.
insert into auth.custom_oauth_providers(provider_type, identifier, name, client_id, client_secret, issuer, cached_discovery)
  values ('oidc', 'custom:ws-' || pg_temp.sc_id(1003)::text, 'Synthetic OIDC', 'synthetic-client', '', 'https://identity.example.test',
    '{"issuer":"https://identity.example.test","authorization_endpoint":"https://identity.example.test/authorize"}');
insert into public.workspace_sso(org_id, enabled, require_sso, provider_issuer, provider_registration_id)
  select pg_temp.sc_id(1003), true, true, p.issuer, p.id from auth.custom_oauth_providers p
  where p.identifier = 'custom:ws-' || pg_temp.sc_id(1003)::text;
insert into auth.identities(id, user_id, provider, provider_id, identity_data, created_at, updated_at)
  values (pg_temp.sc_id(3008), pg_temp.sc_id(8), 'custom:ws-' || pg_temp.sc_id(1003)::text, 'synthetic-subject-8', '{"sub":"synthetic-subject-8"}', now(), now());
insert into private.workspace_sso_sessions(org_id, session_id, user_id, identity_id, provider_subject)
  values (pg_temp.sc_id(1003), pg_temp.sc_id(108), pg_temp.sc_id(8), pg_temp.sc_id(3008), 'synthetic-subject-8');

-- ── Second-step rules, written out from lib/auth/totp.ts mfaStep (required, verified TOTP, any verified factor, aal) ──
select is(private.assurance_step(r, t, f, a), want, format('assurance_step(required=%s totp=%s factor=%s aal=%s)', r, t, f, a))
from (values
  (true,  false, false, 'aal1', 'enroll'),  (true,  false, false, 'aal2', 'enroll'),
  (true,  false, true,  'aal1', 'step-up'), (true,  false, true,  'aal2', 'enroll'),
  (true,  true,  true,  'aal1', 'step-up'), (true,  true,  true,  'aal2', 'allowed'),
  (false, false, false, 'aal1', 'allowed'), (false, false, false, 'aal2', 'allowed'),
  (false, false, true,  'aal1', 'step-up'), (false, false, true,  'aal2', 'allowed'),
  (false, true,  true,  'aal1', 'step-up'), (false, true,  true,  'aal2', 'allowed'),
  (true,  true,  true,  null,   'unavailable'), (false, false, false, 'aal3', 'unavailable'), (false, false, false, '', 'unavailable')
) v(r, t, f, a, want);

select ok(not has_function_privilege('anon', 'public.session_context(uuid,boolean)', 'execute'), 'anonymous cannot read a session context');
select ok(not has_function_privilege('service_role', 'public.session_context(uuid,boolean)', 'execute'), 'the service role cannot read a session context');
select ok(has_function_privilege('authenticated', 'public.session_context(uuid,boolean)', 'execute'), 'signed-in callers can read their own session context');
select ok(not has_function_privilege('authenticated', 'private.account_session_live()', 'execute'), 'the session predicate stays private');
select ok(not has_function_privilege('authenticated', 'private.assurance_step(boolean,boolean,boolean,text)', 'execute'), 'the step rule stays private');
select is((select prosecdef and proconfig = array['search_path=""'] and provolatile = 's' from pg_proc where oid = 'public.session_context(uuid,boolean)'::regprocedure),
  true, 'session_context is a stable security definer with an empty search path');

-- ── Caller matrix (second step off in the database, as on a demo stack) ─────────────────────────────────────
set local role authenticated;
select * from pg_temp.sc_check('owner', 1, 101, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('member without the finance module', 2, 102, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('view only', 3, 103, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('deactivated member', 4, 104, 'aal1', null, false, true, 'allowed', null);
select * from pg_temp.sc_check('revoked membership', 5, 105, 'aal1', null, false, true, 'allowed', null);
select * from pg_temp.sc_check('member of another workspace only', 6, 106, 'aal1', pg_temp.sc_id(1001), false, true, 'allowed', pg_temp.sc_id(1002));
select * from pg_temp.sc_check('SSO required, password session', 7, 107, 'aal1', null, false, true, 'allowed', null);
select * from pg_temp.sc_check('SSO required, provider session', 8, 108, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1003));
select * from pg_temp.sc_check('SSO owner on a password session (break-glass)', 9, 109, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1003));
select * from pg_temp.sc_check('verified factor on an aal1 session', 10, 110, 'aal1', null, false, true, 'step-up', null);
select * from pg_temp.sc_check('verified factor on an aal2 session', 11, 111, 'aal2', null, false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('aal2 without any factor', 12, 112, 'aal2', null, false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('token without an assurance level', 12, 112, null, null, false, true, 'unavailable', null);
select * from pg_temp.sc_check('unknown assurance level', 12, 112, 'aal3', null, false, true, 'unavailable', null);
select * from pg_temp.sc_check('legacy token, account that never had a session', 21, null, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('token without session_id, account with sessions', 1, null, 'aal1', null, false, false, 'unavailable', null);
select * from pg_temp.sc_check('signed out (no session row)', 13, 113, 'aal1', null, false, false, 'unavailable', null);
select * from pg_temp.sc_check('signed out (session of another user)', 13, 101, 'aal1', null, false, false, 'unavailable', null);
select * from pg_temp.sc_check('expired session', 17, 117, 'aal1', null, false, false, 'unavailable', null);
select * from pg_temp.sc_check('banned account', 15, 115, 'aal1', null, false, false, 'unavailable', null, true, true);
select * from pg_temp.sc_check('deleted account', 16, 116, 'aal1', null, false, false, 'unavailable', null, true, true);
select * from pg_temp.sc_check('ended ban', 19, 119, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1001));
-- The active workspace: the chosen one only while it is a working membership, else the oldest.
select * from pg_temp.sc_check('two workspaces, none chosen', 20, 120, 'aal1', null, false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('two workspaces, newer chosen', 20, 120, 'aal1', pg_temp.sc_id(1002), false, true, 'allowed', pg_temp.sc_id(1002));
select * from pg_temp.sc_check('two workspaces, deactivated one chosen', 20, 120, 'aal1', pg_temp.sc_id(1004), false, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('two workspaces, stranger chosen', 20, 120, 'aal1', pg_temp.sc_id(1003), false, true, 'allowed', pg_temp.sc_id(1001));
-- Content spot checks, so the comparison above cannot agree about nothing.
select pg_temp.sc_as(1, 101);
select is((select permissions @> array['finance:access'] from public.session_context()), true, 'owner holds the finance module');
select pg_temp.sc_as(2, 102);
select is((select permissions @> array['finance:access'] from public.session_context()), false, 'a sales member does not hold the finance module');
select is((select permissions @> array['clients:access'] from public.session_context()), true, 'a sales member holds the clients module');
select pg_temp.sc_as(3, 103);
select is((select permissions from public.session_context()), array['clients:access','kb:ask','kb:read']::text[], 'a view-only member holds exactly the module of the role, plus the knowledge-base baseline every member has');
select pg_temp.sc_as(1, 101);
select is((select role::text from public.session_context()), 'owner', 'owner context: role');
select is((select org_name from public.session_context()), 'Example A', 'owner context: workspace name');
select is((select segment from public.session_context()), 'sme', 'owner context: segment');
select is((select locale from public.session_context()), 'en', 'owner context: locale');
select is((select display_mode from public.session_context()), '3d', 'owner context: display mode');
select is((select email from public.session_context()), 'sc1@example.test', 'owner context: email');
select is((select has_verified_totp from public.session_context()), false, 'owner context: no authenticator yet');
select pg_temp.sc_as(7, 107);
select is((select sso_org_id from public.session_context()), pg_temp.sc_id(1003), 'a password session names the workspace that requires SSO');
select pg_temp.sc_as(10, 110);
select is((select has_verified_totp from public.session_context()), true, 'a verified authenticator is reported');
select pg_temp.sc_as(12, 112);
select is((select count(*) from public.session_context()), 1::bigint, 'one row per caller');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated')::text, true);
select is((select count(*) from public.session_context()), 0::bigint, 'a token without a user gets no row');
reset role;

-- ── A banned or deleted account sees nothing through row security, whatever its token still says ────────────────
set local role authenticated;
select pg_temp.sc_as(1, 101);
select is((select count(*) from public.clients where org_id = pg_temp.sc_id(1001)), 1::bigint, 'a working owner reads its workspace''s clients');
select lives_ok(format($q$insert into public.clients(org_id, name) values (%L, 'Written by a working owner')$q$, pg_temp.sc_id(1001)), 'a working owner writes to its workspace');
select pg_temp.sc_as(2, 102);
select is((select count(*) from public.clients where org_id = pg_temp.sc_id(1001)), 2::bigint, 'a working member reads its workspace''s clients');
select pg_temp.sc_as(19, 119);
select is((select count(*) from public.clients where org_id = pg_temp.sc_id(1001)), 2::bigint, 'an account whose ban ended reads as before');
select pg_temp.sc_as(15, 115);
select is((select count(*) from public.clients where org_id = pg_temp.sc_id(1001)), 0::bigint, 'a banned account reads no clients');
select is((select count(*) from public.organizations where id = pg_temp.sc_id(1001)), 0::bigint, 'a banned account reads no workspace');
select is((select count(*) from public.memberships where user_id = pg_temp.sc_id(15)), 0::bigint, 'a banned account reads no membership');
select is((select count(*) from public.profiles where id = pg_temp.sc_id(15)), 0::bigint, 'a banned account reads no profile');
select throws_ok(format($q$insert into public.clients(org_id, name) values (%L, 'Written by a banned account')$q$, pg_temp.sc_id(1001)), '42501', null, 'a banned account cannot write');
select is(public.my_permissions(pg_temp.sc_id(1001)), '{}'::text[], 'a banned account holds no permissions');
select pg_temp.sc_as(16, 116);
select is((select count(*) from public.clients where org_id = pg_temp.sc_id(1001)), 0::bigint, 'a deleted account reads no clients');
select is((select count(*) from public.organizations where id = pg_temp.sc_id(1001)), 0::bigint, 'a deleted account reads no workspace');
select is((select count(*) from public.memberships where user_id = pg_temp.sc_id(16)), 0::bigint, 'a deleted account reads no membership');
select is((select count(*) from public.profiles where id = pg_temp.sc_id(16)), 0::bigint, 'a deleted account reads no profile');
select throws_ok(format($q$insert into public.clients(org_id, name) values (%L, 'Written by a deleted account')$q$, pg_temp.sc_id(1001)), '42501', null, 'a deleted account cannot write');
reset role;
select is((select count(*) from public.clients where org_id = pg_temp.sc_id(1001) and name like 'Written by a %' and name <> 'Written by a working owner'), 0::bigint, 'nothing was written by the banned or deleted account');

-- ── Second step required in the database and in the app ────────────────────────────────────────────────────
update private.authentication_policy set totp_required = true;
set local role authenticated;
select * from pg_temp.sc_check('required, no factor (enroll)', 12, 112, 'aal1', null, true, true, 'enroll', null);
select * from pg_temp.sc_check('required, aal2 without a factor (enroll)', 12, 112, 'aal2', null, true, true, 'enroll', null);
select * from pg_temp.sc_check('required, factor on aal1 (step-up)', 10, 110, 'aal1', null, true, true, 'step-up', null);
select * from pg_temp.sc_check('required, factor on aal2', 11, 111, 'aal2', null, true, true, 'allowed', pg_temp.sc_id(1001));
select * from pg_temp.sc_check('required, owner without a factor', 1, 101, 'aal2', null, true, true, 'enroll', null);
-- The app's flag decides only the step; the rows a session may read still follow the database policy.
select * from pg_temp.sc_check('optional in the app, required in the database', 12, 112, 'aal1', null, false, true, 'allowed', null, false);
reset role;
update private.authentication_policy set totp_required = false;

-- ── A deleted session is refused by the very next call ───────────────────────────────────────────────────────
set local role authenticated;
select pg_temp.sc_as(1, 101);
select is((select session_valid from public.session_context()), true, 'before sign-out: the session is live');
select is((select count(*) from public.organizations where id = pg_temp.sc_id(1001)), 1::bigint, 'before sign-out: the workspace is readable');
reset role;
delete from auth.sessions where id = pg_temp.sc_id(101);
set local role authenticated;
select is((select session_valid from public.session_context()), false, 'sign-out: the very next call refuses the session');
select is((select org_id from public.session_context()), null::uuid, 'sign-out: no workspace is returned');
select is(private.session_assurance_allowed(), false, 'sign-out: the row security gate refuses it as well');
select is((select count(*) from public.organizations where id = pg_temp.sc_id(1001)), 0::bigint, 'sign-out: the workspace is no longer readable');
-- The same account on a second session is untouched by deleting the first.
reset role;
insert into auth.sessions(id, user_id, created_at, updated_at) values (pg_temp.sc_id(301), pg_temp.sc_id(1), now(), now());
set local role authenticated;
select pg_temp.sc_as(1, 301);
select is((select session_valid from public.session_context()), true, 'another session of the same account stays live');
reset role;

-- Sign out everywhere through the real command: a live aal2 session revokes them all and is refused afterwards.
set local role authenticated;
select pg_temp.sc_as(14, 114, 'aal2');
select is((select session_valid from public.session_context()), true, 'before signing out everywhere: live');
select is((select revoked_count from public.revoke_my_sessions(null)), 2, 'sign out everywhere removes every session of the account');
select is((select session_valid from public.session_context()), false, 'signed out everywhere: refused in the very next call');
select pg_temp.sc_as(14, 214, 'aal2');
select is((select session_valid from public.session_context()), false, 'signed out everywhere: the account''s other session is refused too');
reset role;

-- Banning or deleting the account closes a session that is otherwise live, in the very next call.
set local role authenticated;
select pg_temp.sc_as(19, 119);
select is((select session_valid from public.session_context()), true, 'before the ban: live');
reset role;
update auth.users set banned_until = now() + interval '1 hour' where id = pg_temp.sc_id(19);
set local role authenticated;
select is((select session_valid from public.session_context()), false, 'a ban refuses the live session in the very next call');
select is((select count(*) from public.clients where org_id = pg_temp.sc_id(1001)), 0::bigint, 'a ban closes row security for the live token in the very next call');
reset role;
update auth.users set banned_until = null, deleted_at = now() where id = pg_temp.sc_id(19);
set local role authenticated;
select is((select session_valid from public.session_context()), false, 'a deleted account is refused in the very next call');
reset role;

select * from finish();
rollback;
