begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
-- Fake data only. One workspace, two members and an outsider.
create function pg_temp.ik(n int) returns uuid language sql immutable as $$
  select ('b2140000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.ik_as(actor int) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('sub', pg_temp.ik(actor), 'role', 'authenticated', 'aal', 'aal2')::text, true);
$$;
create function pg_temp.fp(c text) returns text language sql immutable as $$ select repeat(c, 64) $$;
insert into auth.users(id, email, email_confirmed_at) values
  (pg_temp.ik(1), 'idempotency-owner@example.invalid', now()),
  (pg_temp.ik(2), 'idempotency-member@example.invalid', now()),
  (pg_temp.ik(3), 'idempotency-outsider@example.invalid', now());
insert into public.organizations(id, name, slug) values
  (pg_temp.ik(10), 'Idempotency test', 'idempotency-test'),
  (pg_temp.ik(11), 'Other idempotency test', 'idempotency-other');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.ik(10), pg_temp.ik(1), 'owner'),
  (pg_temp.ik(10), pg_temp.ik(2), 'member'),
  (pg_temp.ik(11), pg_temp.ik(3), 'owner');

-- No direct access: the table is private and only the commands reach it.
select ok(not has_table_privilege('authenticated', 'private.idempotency_keys', 'select'), 'sessions cannot read the store');
select ok(not has_table_privilege('service_role', 'private.idempotency_keys', 'select'), 'service role has no direct store access');
select ok(not has_function_privilege('anon', 'public.idempotency_begin(uuid,text,uuid,text)', 'execute'), 'anonymous cannot begin');
select ok(not has_function_privilege('anon', 'public.idempotency_finish(uuid,text,uuid,text,integer,jsonb)', 'execute'), 'anonymous cannot finish');
select ok(not has_function_privilege('authenticated', 'public.purge_idempotency_keys(integer)', 'execute'), 'members cannot purge');
select ok(has_function_privilege('service_role', 'public.purge_idempotency_keys(integer)', 'execute'), 'scheduled maintenance can purge');

set local role authenticated;
select pg_temp.ik_as(3);
select throws_ok($$select public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'))$$,
  '42501', 'Idempotency scope denied', 'a non-member cannot open a key in another workspace');

select pg_temp.ik_as(1);
select throws_ok($$select public.idempotency_begin(pg_temp.ik(10), 'Bad Route', pg_temp.ik(100), pg_temp.fp('a'))$$,
  '22023', 'Invalid idempotency request', 'routes are lower-case path names');
select throws_ok($$select public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), 'short')$$,
  '22023', 'Invalid idempotency request', 'fingerprints are sha256 hex');

-- The helper's flow around a real write: begin, write, finish; a retry replays without writing.
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'))->>'state', 'started', 'first request starts');
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'))->>'state', 'in_progress', 'same key while running is in progress (409)');
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('b'))->>'state', 'mismatch', 'same key with another body is a mismatch (422)');
select set_config('test.claim', public.create_expense_claim(pg_temp.ik(10), 'Synthetic taxi')::text, true);
select ok(public.idempotency_finish(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'), 200,
  jsonb_build_object('id', current_setting('test.claim'))), 'the response is stored');
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a')),
  jsonb_build_object('state', 'replay', 'status', 200, 'body', jsonb_build_object('id', current_setting('test.claim'))), 'same key replays the stored response');
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('b'))->>'state', 'mismatch', 'a finished key still refuses another body');
select ok(not public.idempotency_finish(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'), 201, '{}'), 'a finished key is not overwritten');
select ok(not public.idempotency_release(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a')), 'a finished key is not released');
select is((select count(*)::int from public.expense_claims where org_id = pg_temp.ik(10) and title = 'Synthetic taxi'), 1, 'same key twice wrote one row');

select throws_ok($$select public.idempotency_finish(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(101), pg_temp.fp('a'), 500, '{}')$$,
  '22023', 'Invalid idempotent response', 'only 2xx responses are stored');

-- Scope: another actor, route or workspace never sees this key.
select pg_temp.ik_as(2);
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'))->>'state', 'started', 'another actor has their own key space');
select ok(not public.idempotency_finish(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('b'), 200, '{}'), 'finish needs the same fingerprint');
select ok(public.idempotency_release(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a')), 'a failed request releases its key');
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('b'))->>'state', 'started', 'a released key can be retried, even with a corrected body');
select pg_temp.ik_as(1);
select is(public.idempotency_begin(pg_temp.ik(10), 'finance/journal/post', pg_temp.ik(100), pg_temp.fp('a'))->>'state', 'started', 'another route has its own key space');

-- Expiry: after 24 hours the same key starts a new write.
reset role;
select is((select count(*)::int from private.idempotency_keys where expires_at between now() + interval '23 hours 59 minutes' and now() + interval '24 hours'), 3, 'keys expire after 24 hours');
update private.idempotency_keys set expires_at = now() - interval '1 second' where actor_id = pg_temp.ik(1) and route = 'expenses/create-claim';
set local role authenticated;
select pg_temp.ik_as(1);
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'))->>'state', 'started', 'an expired key starts a new write');
select set_config('test.claim2', public.create_expense_claim(pg_temp.ik(10), 'Synthetic taxi')::text, true);
select ok(public.idempotency_finish(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'), 201, jsonb_build_object('id', current_setting('test.claim2'))), 'the new write is stored');
select is(public.idempotency_begin(pg_temp.ik(10), 'expenses/create-claim', pg_temp.ik(100), pg_temp.fp('a'))->'body'->>'id', current_setting('test.claim2'), 'replay returns the new response, not the expired one');
select is((select count(*)::int from public.expense_claims where org_id = pg_temp.ik(10) and title = 'Synthetic taxi'), 2, 'the expired key wrote exactly one new row');

-- Cleanup through the existing maintenance pass.
select throws_ok($$select public.purge_idempotency_keys(10)$$, '42501', null, 'members cannot purge');
reset role;
update private.idempotency_keys set expires_at = now() - interval '1 second' where route = 'finance/journal/post';
set local role service_role;
select throws_ok($$select public.purge_idempotency_keys(0)$$, '22023', 'Invalid cleanup batch size', 'purge batches are bounded');
select is(public.purge_idempotency_keys(100), 1, 'purge removes only expired keys');
reset role;
select is((select count(*)::int from private.idempotency_keys), 2, 'unexpired keys remain');
delete from auth.users where id = pg_temp.ik(2);
select is((select count(*)::int from private.idempotency_keys where actor_id = pg_temp.ik(2)), 0, 'erasing a user removes their keys');

select * from finish();
rollback;
