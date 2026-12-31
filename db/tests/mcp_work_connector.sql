-- Isolated pgTAP suite for the Team Work-Tracking MCP connector (#371).
-- Uses synthetic fake accounts and workspaces only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.mw_id(n int) returns uuid language sql immutable as $$
  select ('d3710000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.mw_hash(tag text) returns text language sql immutable as $$
  select encode(pg_catalog.sha256(pg_catalog.convert_to('synthetic-mcp-work-' || tag, 'UTF8')), 'hex');
$$;
grant execute on function pg_temp.mw_id(int), pg_temp.mw_hash(text) to authenticated, service_role;

insert into auth.users (id, email, email_confirmed_at) values
  (pg_temp.mw_id(1), 'mcp-owner@example.invalid', now()),
  (pg_temp.mw_id(2), 'mcp-sales@example.invalid', now()),
  (pg_temp.mw_id(3), 'mcp-accountant@example.invalid', now()),
  (pg_temp.mw_id(4), 'mcp-other-owner@example.invalid', now());

insert into public.organizations (id, name, slug) values
  (pg_temp.mw_id(10), 'Synthetic Work Org A', 'synthetic-work-org-a'),
  (pg_temp.mw_id(20), 'Synthetic Work Org B', 'synthetic-work-org-b');

insert into public.memberships (org_id, user_id, role) values
  (pg_temp.mw_id(10), pg_temp.mw_id(1), 'owner'),
  (pg_temp.mw_id(10), pg_temp.mw_id(2), 'member'),
  (pg_temp.mw_id(10), pg_temp.mw_id(3), 'accountant'),
  (pg_temp.mw_id(20), pg_temp.mw_id(4), 'owner');

-- Narrow member 2 to the built-in 'sales' role (holds tickets:access + deals:access, NOT projects:access or finance:access).
set local role authenticated;
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.mw_id(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.mw_id(1)::text, true);
select public.set_member_roles(pg_temp.mw_id(10), pg_temp.mw_id(2), array['sales']);
reset role;

-- Seed fake project, tickets, project_tasks, client, invoice, and activities in Org A.
insert into public.projects (id, org_id, name, status, owner) values
  (pg_temp.mw_id(100), pg_temp.mw_id(10), 'Synthetic Delivery Project', 'in_progress', pg_temp.mw_id(1));

insert into public.tickets (id, org_id, project_id, ticket_number, title, priority, status, assignee, reporter) values
  (pg_temp.mw_id(201), pg_temp.mw_id(10), pg_temp.mw_id(100), 1, 'Sales own ticket', 'high', 'todo', pg_temp.mw_id(2), pg_temp.mw_id(1)),
  (pg_temp.mw_id(202), pg_temp.mw_id(10), pg_temp.mw_id(100), 2, 'Owner private ticket', 'medium', 'todo', pg_temp.mw_id(1), pg_temp.mw_id(1)),
  (pg_temp.mw_id(203), pg_temp.mw_id(10), pg_temp.mw_id(100), 3, 'Accountant assigned ticket', 'low', 'todo', pg_temp.mw_id(3), pg_temp.mw_id(1));

insert into public.project_tasks (id, org_id, project_id, title, status, assignee, done) values
  (pg_temp.mw_id(301), pg_temp.mw_id(10), pg_temp.mw_id(100), 'Sales hidden project task', 'todo', pg_temp.mw_id(2), false),
  (pg_temp.mw_id(302), pg_temp.mw_id(10), pg_temp.mw_id(100), 'Accountant project checklist', 'todo', pg_temp.mw_id(3), false);

insert into public.clients (id, org_id, name) values
  (pg_temp.mw_id(401), pg_temp.mw_id(10), 'Synthetic Customer Co., Ltd.');

insert into public.activities (id, org_id, client_id, record_type, record_id, type, body, owner, done) values
  (pg_temp.mw_id(501), pg_temp.mw_id(10), pg_temp.mw_id(401), 'client', pg_temp.mw_id(401), 'follow_up', 'Call synthetic customer', pg_temp.mw_id(2), false);

insert into public.activities (id, org_id, record_type, record_id, type, body, owner, done) values
  (pg_temp.mw_id(502), pg_temp.mw_id(10), 'project', pg_temp.mw_id(100), 'note', 'Restricted project activity', pg_temp.mw_id(2), false);

-- 1. Privilege boundaries & hash non-exposure.
select ok(not has_table_privilege('anon', 'public.mcp_work_clients', 'SELECT'), 'anon cannot read mcp_work_clients');
select ok(not has_table_privilege('authenticated', 'public.mcp_work_codes', 'SELECT'), 'authenticated cannot read one-use authorization codes');
select ok(not has_column_privilege('authenticated', 'public.mcp_work_grants', 'access_token_hash', 'SELECT'), 'access_token_hash is hidden from authenticated');
select ok(not has_column_privilege('authenticated', 'public.mcp_work_grants', 'refresh_token_hash', 'SELECT'), 'refresh_token_hash is hidden from authenticated');
select ok(not has_function_privilege('authenticated', 'public.exchange_mcp_work_code(text,text,text,text,text,text)', 'EXECUTE'), 'authenticated cannot invoke service token exchange directly');
select ok(not has_function_privilege('authenticated', 'public.mcp_work_task_command(text,text,jsonb)', 'EXECUTE'), 'authenticated cannot invoke raw bearer task command directly');

-- 2. Owner and dynamic client registration + redirect URI checks.
set local role authenticated;
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.mw_id(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.mw_id(1)::text, true);

select throws_ok(
  $$select public.register_mcp_work_client(pg_temp.mw_id(10), 'mcpc_badhttp01', 'Unsafe HTTP Client', array['http://remote.example.test/cb'])$$,
  '22023', null, 'non-loopback http redirect_uri is rejected'
);

select lives_ok(
  $$select public.register_mcp_work_client(pg_temp.mw_id(10), 'mcpc_ownercli01', 'Owner Registered Agent', array['http://127.0.0.1:54321/callback'])$$,
  'owner registers loopback public client'
);

select throws_ok(
  $$insert into public.audit_log(org_id, actor_id, entity, action, summary) values (pg_temp.mw_id(10), pg_temp.mw_id(1), 'mcp_work_grant', 'forged', 'Forged')$$,
  '42501', null, 'mcp_work_* audit events cannot be forged by authenticated sessions'
);

reset role;
set local role service_role;
select set_config('request.jwt.claims', '{"role":"service_role"}', true);
select is(
  (public.register_dynamic_mcp_work_client(pg_temp.mw_id(10), 'mcpc_dynamic01', 'Dynamic Agent', array['https://agent.example.test/cb'])->>'client_id'),
  'mcpc_dynamic01',
  'service_role dynamic client registration succeeds'
);
reset role;

-- 3. Member & Accountant issue PKCE S256 authorization codes; token exchange enforces single-use.
set local role authenticated;
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.mw_id(2), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.mw_id(2)::text, true);

select lives_ok(
  $$select public.issue_mcp_work_code(
      pg_temp.mw_id(10),
      'mcpc_ownercli01',
      'http://127.0.0.1:54321/callback',
      array['tasks:read', 'tasks:write'],
      pg_temp.mw_hash('code-sales-1'),
      'synthetic_pkce_challenge_sales_member_00000001'
    )$$,
  'sales member issues PKCE S256 authorization code'
);

select lives_ok(
  $$select public.issue_mcp_work_code(
      pg_temp.mw_id(10),
      'mcpc_ownercli01',
      'http://127.0.0.1:54321/callback',
      array['tasks:read', 'tasks:write'],
      pg_temp.mw_hash('code-sales-bad-pkce'),
      'synthetic_pkce_challenge_sales_member_00000002'
    )$$,
  'sales member issues second code to test PKCE burn on failure'
);

select set_config('request.jwt.claims', json_build_object('sub', pg_temp.mw_id(3), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.mw_id(3)::text, true);

select lives_ok(
  $$select public.issue_mcp_work_code(
      pg_temp.mw_id(10),
      'mcpc_ownercli01',
      'http://127.0.0.1:54321/callback',
      array['tasks:read', 'tasks:write'],
      pg_temp.mw_hash('code-acct-1'),
      'synthetic_pkce_challenge_accountant_0000000001'
    )$$,
  'accountant issues PKCE S256 authorization code'
);

reset role;
set local role service_role;
select set_config('request.jwt.claims', '{"role":"service_role"}', true);

-- Wrong PKCE verifier fails AND burns the single-use code.
select is(
  (public.exchange_mcp_work_code(
    'mcpc_ownercli01',
    'http://127.0.0.1:54321/callback',
    pg_temp.mw_hash('code-sales-bad-pkce'),
    'wrong_pkce_verifier_digest_0000000000000000000000',
    pg_temp.mw_hash('unused-at'),
    pg_temp.mw_hash('unused-rt')
  )->>'ok')::boolean,
  false,
  'mismatched PKCE verifier is rejected'
);
select is(
  (public.exchange_mcp_work_code(
    'mcpc_ownercli01',
    'http://127.0.0.1:54321/callback',
    pg_temp.mw_hash('code-sales-bad-pkce'),
    'synthetic_pkce_challenge_sales_member_00000002',
    pg_temp.mw_hash('unused-at'),
    pg_temp.mw_hash('unused-rt')
  )->>'error'),
  'invalid_grant',
  'code burned by failed PKCE attempt cannot be retried even with matching challenge'
);

-- Valid exchanges for sales and accountant.
select is(
  (public.exchange_mcp_work_code(
    'mcpc_ownercli01',
    'http://127.0.0.1:54321/callback',
    pg_temp.mw_hash('code-sales-1'),
    'synthetic_pkce_challenge_sales_member_00000001',
    pg_temp.mw_hash('sales-at-1'),
    pg_temp.mw_hash('sales-rt-1')
  )->>'ok')::boolean,
  true,
  'sales code exchanges into active grant'
);

select is(
  (public.exchange_mcp_work_code(
    'mcpc_ownercli01',
    'http://127.0.0.1:54321/callback',
    pg_temp.mw_hash('code-sales-1'),
    'synthetic_pkce_challenge_sales_member_00000001',
    pg_temp.mw_hash('sales-at-replay'),
    pg_temp.mw_hash('sales-rt-replay')
  )->>'ok')::boolean,
  false,
  'replayed authorization code is rejected'
);

select is(
  (public.exchange_mcp_work_code(
    'mcpc_ownercli01',
    'http://127.0.0.1:54321/callback',
    pg_temp.mw_hash('code-acct-1'),
    'synthetic_pkce_challenge_accountant_0000000001',
    pg_temp.mw_hash('acct-at-1'),
    pg_temp.mw_hash('acct-rt-1')
  )->>'ok')::boolean,
  true,
  'accountant code exchanges into active grant'
);

-- 4. Own-task and RBAC module/role guardrails on mcp_work_task_command.
-- Sales member sees TKT-1 and client activity (2 items), NOT owner's TKT-2, NOT project_task (no projects:access), NOT invoice activity (no finance:access).
select is(
  jsonb_array_length(public.mcp_work_task_command(pg_temp.mw_hash('sales-at-1'), 'list_my_tasks', '{}'::jsonb)->'items'),
  2,
  'sales member lists only own permitted tasks (ticket + client activity)'
);

select throws_ok(
  $$select public.mcp_work_task_command(pg_temp.mw_hash('sales-at-1'), 'list_my_tasks', '{"kind":"project_task"}'::jsonb)$$,
  '42501', null, 'sales member without projects:access is denied project_task queries'
);

select throws_ok(
  $$select public.mcp_work_task_command(pg_temp.mw_hash('sales-at-1'), 'get_my_task', jsonb_build_object('kind', 'ticket', 'id', pg_temp.mw_id(202)))$$,
  '42501', null, 'sales member cannot read owner ticket TKT-2'
);

select throws_ok(
  $$select public.mcp_work_task_command(pg_temp.mw_hash('sales-at-1'), 'get_my_task', jsonb_build_object('kind', 'activity', 'id', pg_temp.mw_id(502)))$$,
  '42501', null, 'sales member cannot read own activity linked to restricted project module'
);

select throws_ok(
  $$select public.mcp_work_task_command(pg_temp.mw_hash('sales-at-1'), 'update_my_task', jsonb_build_object('kind', 'ticket', 'id', pg_temp.mw_id(201), 'assignee', pg_temp.mw_id(1)))$$,
  '22023', null, 'reassigning task ownership is forbidden'
);

select is(
  public.mcp_work_task_command(
    pg_temp.mw_hash('sales-at-1'),
    'update_my_task',
    jsonb_build_object('kind', 'ticket', 'id', pg_temp.mw_id(201), 'status', 'in_progress')
  )->'task'->>'status',
  'in_progress',
  'sales member updates status on own assigned ticket'
);

select lives_ok(
  $$select public.mcp_work_task_command(
      pg_temp.mw_hash('sales-at-1'),
      'add_my_task_comment',
      jsonb_build_object('ticket_id', pg_temp.mw_id(201), 'body', 'Progress update from synthetic agent')
    )$$,
  'sales member adds comment on own assigned ticket'
);

-- Accountant can read own ticket and update own project_task, but CANNOT update or comment on tickets!
select is(
  public.mcp_work_task_command(
    pg_temp.mw_hash('acct-at-1'),
    'get_my_task',
    jsonb_build_object('kind', 'ticket', 'id', pg_temp.mw_id(203))
  )->'task'->>'code',
  'TKT-3',
  'accountant reads own assigned ticket'
);

select throws_ok(
  $$select public.mcp_work_task_command(
      pg_temp.mw_hash('acct-at-1'),
      'update_my_task',
      jsonb_build_object('kind', 'ticket', 'id', pg_temp.mw_id(203), 'status', 'done')
    )$$,
  '42501', null, 'accountant cannot write tickets via MCP'
);

select is(
  (public.mcp_work_task_command(
    pg_temp.mw_hash('acct-at-1'),
    'update_my_task',
    jsonb_build_object('kind', 'project_task', 'id', pg_temp.mw_id(302), 'done', true)
  )->'task'->>'done')::boolean,
  true,
  'accountant updates own assigned project_task'
);

reset role;

-- 5. RLS visibility & owner revocation authority.
set local role authenticated;
-- Sales member sees only their 1 grant, cannot see or revoke accountant's grant.
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.mw_id(2), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.mw_id(2)::text, true);
select is((select count(*)::int from public.mcp_work_grants), 1, 'regular member sees only their own grant');

-- Cross-org owner sees 0 clients and 0 grants from Org A.
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.mw_id(4), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.mw_id(4)::text, true);
select is((select count(*)::int from public.mcp_work_clients), 0, 'other workspace sees zero Org A clients');
select is((select count(*)::int from public.mcp_work_grants), 0, 'other workspace sees zero Org A grants');

-- Org A owner sees both registered clients (owner + dynamic) and both member grants, and cascade-revokes client!
select set_config('request.jwt.claims', json_build_object('sub', pg_temp.mw_id(1), 'role', 'authenticated', 'aal', 'aal1')::text, true);
select set_config('request.jwt.claim.sub', pg_temp.mw_id(1)::text, true);
select is((select count(*)::int from public.mcp_work_clients), 2, 'workspace owner sees all static and dynamic client registrations');
select is((select count(*)::int from public.mcp_work_grants), 2, 'workspace owner sees all member grants');

select is(
  public.revoke_mcp_work_client(
    pg_temp.mw_id(10),
    (select id from public.mcp_work_clients where org_id = pg_temp.mw_id(10) and client_id = 'mcpc_ownercli01')
  ),
  2,
  'owner client revocation cascades to all active grants for that client'
);

reset role;
set local role service_role;
select set_config('request.jwt.claims', '{"role":"service_role"}', true);
select is(public.resolve_mcp_work_actor(pg_temp.mw_hash('sales-at-1')), null::jsonb, 'revoked grant token immediately resolves to null');
select throws_ok(
  $$select public.mcp_work_task_command(pg_temp.mw_hash('sales-at-1'), 'list_my_tasks', '{}'::jsonb)$$,
  '28000', null, 'revoked grant token cannot execute MCP commands'
);

reset role;
select * from finish();
rollback;
