-- Isolated pgTAP suite for per-member AI agent profiles, budgets and approvals (#365).
-- Uses synthetic accounts and fake workspace data only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('f3650000-0000-4000-8000-000000000001', 'agent-owner@example.invalid', now()),
  ('f3650000-0000-4000-8000-000000000002', 'agent-admin@example.invalid', now()),
  ('f3650000-0000-4000-8000-000000000003', 'agent-sales@example.invalid', now()),
  ('f3650000-0000-4000-8000-000000000004', 'agent-outsider@example.invalid', now());

insert into public.organizations(id, name, slug) values
  ('f3650000-0000-4000-8000-000000000010', 'Synthetic Agent Co., Ltd.', 'synthetic-agent-a'),
  ('f3650000-0000-4000-8000-000000000020', 'Synthetic Other Co., Ltd.', 'synthetic-agent-b');

insert into public.memberships(org_id, user_id, role) values
  ('f3650000-0000-4000-8000-000000000010', 'f3650000-0000-4000-8000-000000000001', 'owner'),
  ('f3650000-0000-4000-8000-000000000010', 'f3650000-0000-4000-8000-000000000002', 'admin'),
  ('f3650000-0000-4000-8000-000000000010', 'f3650000-0000-4000-8000-000000000003', 'member'),
  ('f3650000-0000-4000-8000-000000000020', 'f3650000-0000-4000-8000-000000000004', 'owner');

insert into public.user_roles(org_id, user_id, role_key)
values ('f3650000-0000-4000-8000-000000000010', 'f3650000-0000-4000-8000-000000000003', 'project_manager')
on conflict do nothing;

insert into public.projects(id, org_id, name) values ('f3650000-0000-4000-8000-000000000011', 'f3650000-0000-4000-8000-000000000010', 'Synthetic Agent Project');

-- Privileges and RLS posture
select ok(not has_table_privilege('anon', 'public.agent_profiles', 'SELECT'), 'anon cannot read agent_profiles');
select ok(not has_table_privilege('anon', 'public.agent_approvals', 'SELECT'), 'anon cannot read agent_approvals');
select ok(not has_table_privilege('authenticated', 'public.agent_profiles', 'INSERT,UPDATE,DELETE'), 'members cannot write agent_profiles directly');
select ok(not has_table_privilege('authenticated', 'public.agent_approvals', 'INSERT,UPDATE,DELETE'), 'members cannot write agent_approvals directly');

-- Admin configures a sales member profile with write_with_approval and a 50,000 satang (500 THB) budget
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3650000-0000-4000-8000-000000000002","aal":"aal1"}', true);
set local role authenticated;

select lives_ok(
  $$select public.upsert_agent_profile(
    'f3650000-0000-4000-8000-000000000010',
    'f3650000-0000-4000-8000-000000000003',
    'write_with_approval',
    array['list_clients', 'propose_agent_output', 'list_clients'],
    'ตอบเป็นภาษาไทยกระชับเสมอ',
    50000
  )$$,
  'admin configures member agent profile'
);

select is(
  (select granted_tools from public.agent_profiles where org_id = 'f3650000-0000-4000-8000-000000000010' and user_id = 'f3650000-0000-4000-8000-000000000003'),
  array['list_clients', 'propose_agent_output'],
  'granted_tools are deduplicated and sorted'
);

-- Non-staff member can read own profile and update standing instructions, but cannot raise budget or autonomy
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3650000-0000-4000-8000-000000000003","aal":"aal1"}', true);
set local role authenticated;

select is((select count(*)::int from public.agent_profiles), 1, 'member sees own agent profile');
select throws_ok(
  $$select public.upsert_agent_profile(
    'f3650000-0000-4000-8000-000000000010',
    'f3650000-0000-4000-8000-000000000003',
    'full_auto_within_budget',
    array['list_clients', 'propose_agent_output'],
    'Updated note',
    900000
  )$$,
  '42501',
  null,
  'member cannot self-escalate autonomy or monthly budget'
);

select lives_ok(
  $$select public.upsert_agent_profile(
    'f3650000-0000-4000-8000-000000000010',
    'f3650000-0000-4000-8000-000000000003',
    'write_with_approval',
    array['list_clients', 'propose_agent_output'],
    'สรุปประเด็นสำคัญเป็นข้อย่อยเสมอ',
    50000
  )$$,
  'member updates own standing instructions while preserving governance settings'
);

-- Proposals start as pending, reserve budget, block over-budget items, and require staff approval for write_with_approval actions
select is(
  (select status from public.propose_agent_approval(
    'f3650000-0000-4000-8000-000000000010',
    'action',
    'propose_agent_output',
    'Synthetic follow-up task',
    '{"action":"create_project_task","projectId":"f3650000-0000-4000-8000-000000000011"}'::jsonb,
    30000
  )),
  'pending',
  'agent proposal starts as pending and does not take effect automatically'
);

select throws_ok(
  $$select public.propose_agent_approval(
    'f3650000-0000-4000-8000-000000000010',
    'action',
    'propose_agent_output',
    'Synthetic second task exceeding cap',
    '{"summary":"Exceeds 50,000 satang monthly cap"}'::jsonb,
    25000
  )$$,
  '22023',
  'Agent proposal exceeds monthly budget',
  'pending + new proposal cannot exceed monthly satang budget'
);

select throws_ok(
  $$select public.decide_agent_approval(
    'f3650000-0000-4000-8000-000000000010',
    (select id from public.agent_approvals where user_id = 'f3650000-0000-4000-8000-000000000003' limit 1),
    'approved',
    'Attempt self-approve'
  )$$,
  '42501',
  'Workspace owner or admin approval is required',
  'member cannot self-approve a write_with_approval action'
);

-- Owner approves the pending item; outsider in another org sees zero rows
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3650000-0000-4000-8000-000000000004","aal":"aal1"}', true);
set local role authenticated;
select is((select count(*)::int from public.agent_profiles), 0, 'cross-workspace profiles are invisible');
select is((select count(*)::int from public.agent_approvals), 0, 'cross-workspace approvals are invisible');

reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3650000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select is(
  (select status from public.decide_agent_approval(
    'f3650000-0000-4000-8000-000000000010',
    (select id from public.agent_approvals where user_id = 'f3650000-0000-4000-8000-000000000003' limit 1),
    'approved',
    'Reviewed against synthetic client record'
  )),
  'approved',
  'owner approves the pending agent action'
);

reset role;
select ok(
  exists(select 1 from public.audit_log where org_id = 'f3650000-0000-4000-8000-000000000010' and entity = 'agent_approval' and action = 'agent_approval_approved'),
  'approval decision is recorded in audit_log'
);

select * from finish();
rollback;
