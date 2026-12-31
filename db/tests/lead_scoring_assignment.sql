-- Fake accounts and synthetic workspaces only.
-- Covers lead scoring rules (source, activity, deal_size), auto-assignment rules
-- (round_robin, team, territory), owner inactivity reassignment, assignment history, and RLS/RBAC (#320).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('f3200000-0000-4000-8000-000000000001', 'lead-owner@example.invalid', now()),
  ('f3200000-0000-4000-8000-000000000002', 'lead-rep-a@example.invalid', now()),
  ('f3200000-0000-4000-8000-000000000003', 'lead-rep-b@example.invalid', now()),
  ('f3200000-0000-4000-8000-000000000004', 'lead-warehouse@example.invalid', now()),
  ('f3200000-0000-4000-8000-000000000005', 'lead-other-owner@example.invalid', now());

insert into public.organizations(id, name, slug) values
  ('f3200000-0000-4000-8000-000000000010', 'Synthetic Lead Workspace A', 'synthetic-lead-ws-a'),
  ('f3200000-0000-4000-8000-000000000020', 'Synthetic Lead Workspace B', 'synthetic-lead-ws-b');

insert into public.memberships(org_id, user_id, role) values
  ('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000001', 'owner'),
  ('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000002', 'member'),
  ('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000003', 'member'),
  ('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000004', 'member'),
  ('f3200000-0000-4000-8000-000000000020', 'f3200000-0000-4000-8000-000000000005', 'owner');

insert into public.user_roles(org_id, user_id, role_key) values
  ('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000002', 'sales'),
  ('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000003', 'sales');

insert into public.clients(id, org_id, name) values
  ('f3200000-0000-4000-8000-000000000030', 'f3200000-0000-4000-8000-000000000010', 'Synthetic Client Alpha'),
  ('f3200000-0000-4000-8000-000000000031', 'f3200000-0000-4000-8000-000000000020', 'Synthetic Client Beta');

insert into public.org_departments(id, org_id, name, name_th) values
  ('f3200000-0000-4000-8000-000000000040', 'f3200000-0000-4000-8000-000000000010', 'Enterprise Team', 'ทีมองค์กร');

insert into public.org_positions(id, org_id, department_id, title, title_th, user_id) values
  ('f3200000-0000-4000-8000-000000000041', 'f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000040', 'Account Executive', 'เจ้าหน้าที่ดูแลลูกค้า', 'f3200000-0000-4000-8000-000000000003');

-- Restrict user 4 to warehouse role only (no deals:access).
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3200000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select lives_ok(
  $$select public.set_member_roles('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000004', array['warehouse'])$$,
  'owner restricts warehouse user out of deals:access'
);
reset role;

-- 1. RLS & table privilege checks
select ok(
  (select bool_and(relrowsecurity and relforcerowsecurity)
   from pg_class
   where oid in (
     'public.lead_scoring_rules'::regclass,
     'public.lead_assignment_rules'::regclass,
     'public.lead_routing_settings'::regclass,
     'public.lead_assignment_history'::regclass
   )),
  'RLS enabled and forced on all four lead scoring/assignment tables'
);
select ok(not has_table_privilege('anon', 'public.lead_scoring_rules', 'SELECT'), 'anonymous cannot read scoring rules');
select ok(not has_table_privilege('authenticated', 'public.lead_scoring_rules', 'INSERT,UPDATE,DELETE'), 'authenticated cannot write scoring rules directly');
select ok(not has_table_privilege('authenticated', 'public.lead_assignment_history', 'INSERT,UPDATE,DELETE'), 'assignment history is append-only through guarded triggers');
select ok(not has_function_privilege('authenticated', 'public.reassign_inactive_leads_all(timestamptz)', 'EXECUTE'), 'authenticated cannot invoke cross-workspace inactivity worker');

-- 2. Non-admin member & non-deals role enforcement
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3200000-0000-4000-8000-000000000002","aal":"aal1"}', true);
set local role authenticated;
select throws_ok(
  $$select public.save_lead_scoring_rule('f3200000-0000-4000-8000-000000000010', null, 'Member rule', 'source', 'Referral', null, null, null, null, 20, true)$$,
  '42501', null, 'regular member cannot create scoring rules'
);
select throws_ok(
  $$select public.save_lead_routing_settings('f3200000-0000-4000-8000-000000000010', true, true, 7)$$,
  '42501', null, 'regular member cannot modify routing policy'
);
reset role;

-- 3. Owner configures scoring rules (source, activity, deal_size) and assignment rules (territory, team, round_robin)
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3200000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;

select lives_ok(
  $$select public.save_lead_scoring_rule('f3200000-0000-4000-8000-000000000010', null, 'Referral bonus', 'source', 'Referral', null, null, null, null, 30, true)$$,
  'owner creates source scoring rule'
);
select lives_ok(
  $$select public.save_lead_scoring_rule('f3200000-0000-4000-8000-000000000010', null, 'Discovery call', 'activity', null, 'call', 1, null, null, 25, true)$$,
  'owner creates activity scoring rule'
);
select lives_ok(
  $$select public.save_lead_scoring_rule('f3200000-0000-4000-8000-000000000010', null, 'High value deal', 'deal_size', null, null, null, 5000000, null, 45, true)$$,
  'owner creates deal_size scoring rule in satang'
);

-- Reject assigning to warehouse user who lacks deals:access
select throws_ok(
  $$select public.save_lead_assignment_rule('f3200000-0000-4000-8000-000000000010', null, 'Invalid pool', 'round_robin', 100, null, null, 0, null, array['f3200000-0000-4000-8000-000000000004'::uuid], true)$$,
  '23514', null, 'cannot add member without deals:access to assignment rule'
);

-- Priority 10: Territory rule ('North' -> owner)
select lives_ok(
  $$select public.save_lead_assignment_rule('f3200000-0000-4000-8000-000000000010', null, 'North territory', 'territory', 10, 'North', null, 0, null, array['f3200000-0000-4000-8000-000000000001'::uuid], true)$$,
  'owner creates territory assignment rule'
);
-- Priority 20: Team rule (min_score 70 -> Enterprise Team department = rep B)
select lives_ok(
  $$select public.save_lead_assignment_rule('f3200000-0000-4000-8000-000000000010', null, 'Enterprise team', 'team', 20, null, null, 70, 'f3200000-0000-4000-8000-000000000040', '{}'::uuid[], true)$$,
  'owner creates team assignment rule'
);
-- Priority 50: Round-robin rule (rep A, rep B)
select lives_ok(
  $$select public.save_lead_assignment_rule('f3200000-0000-4000-8000-000000000010', null, 'General rotation', 'round_robin', 50, null, null, 0, null, array['f3200000-0000-4000-8000-000000000002'::uuid, 'f3200000-0000-4000-8000-000000000003'::uuid], true)$$,
  'owner creates round-robin assignment rule'
);

-- 4. Insert leads and verify score calculation + auto-assignment + history
insert into public.deals(id, org_id, client_id, title, stage, value_satang, source, territory) values
  ('f3200000-0000-4000-8000-000000000101', 'f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000030', 'Northern Deal', 'lead', 1000000, 'Website', ' north '),
  ('f3200000-0000-4000-8000-000000000102', 'f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000030', 'Enterprise Referral', 'lead', 6000000, 'referral', null),
  ('f3200000-0000-4000-8000-000000000103', 'f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000030', 'Standard Inbound 1', 'lead', 1000000, 'Organic', null),
  ('f3200000-0000-4000-8000-000000000104', 'f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000030', 'Standard Inbound 2', 'lead', 1000000, 'Organic', null);

select is(
  (select owner::text || ':' || territory || ':' || lead_score::text from public.deals where id = 'f3200000-0000-4000-8000-000000000101'),
  'f3200000-0000-4000-8000-000000000001:north:0',
  'territory lead trims territory and assigns to territory owner'
);
select is(
  (select owner::text || ':' || lead_score::text from public.deals where id = 'f3200000-0000-4000-8000-000000000102'),
  'f3200000-0000-4000-8000-000000000003:75',
  'high-score referral+deal_size lead scores 75 and routes to Enterprise department rep B'
);
select is(
  (select owner from public.deals where id = 'f3200000-0000-4000-8000-000000000103'),
  'f3200000-0000-4000-8000-000000000002'::uuid,
  'first general lead routes to round-robin rep A'
);
select is(
  (select owner from public.deals where id = 'f3200000-0000-4000-8000-000000000104'),
  'f3200000-0000-4000-8000-000000000003'::uuid,
  'second general lead rotates to round-robin rep B'
);

-- Logging a call activity refreshes lead_score (+25 -> 100)
insert into public.activities(org_id, client_id, deal_id, type, body, owner) values
  ('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000030', 'f3200000-0000-4000-8000-000000000102', 'call', 'Discovery call completed', 'f3200000-0000-4000-8000-000000000003');

select is(
  (select lead_score from public.deals where id = 'f3200000-0000-4000-8000-000000000102'),
  100,
  'activity insert refreshes deal lead_score automatically'
);

-- Assignment history recorded initial assignments
select is(
  (select count(*)::int from public.lead_assignment_history where org_id = 'f3200000-0000-4000-8000-000000000010'),
  4,
  'each auto-assigned lead appends an assignment history row'
);
select is(
  (select reason from public.lead_assignment_history where deal_id = 'f3200000-0000-4000-8000-000000000102'),
  'team',
  'history records team strategy reason'
);

-- 5. Cross-member reassignment blocked for regular member
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3200000-0000-4000-8000-000000000002","aal":"aal1"}', true);
set local role authenticated;
select throws_ok(
  $$select public.assign_deal_owner('f3200000-0000-4000-8000-000000000010', 'f3200000-0000-4000-8000-000000000104', 'f3200000-0000-4000-8000-000000000002', false)$$,
  '42501', null, 'rep A cannot take over rep B''s lead'
);

-- Cross-tenant isolation: workspace B owner sees zero rules and zero history from workspace A
reset role;
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3200000-0000-4000-8000-000000000005","aal":"aal1"}', true);
set local role authenticated;
select is((select count(*)::int from public.lead_scoring_rules), 0, 'other workspace sees no scoring rules');
select is((select count(*)::int from public.lead_assignment_history), 0, 'other workspace sees no assignment history');
reset role;

-- Warehouse member without deals:access cannot read lead rules or history even in own workspace
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3200000-0000-4000-8000-000000000004","aal":"aal1"}', true);
set local role authenticated;
select is((select count(*)::int from public.lead_scoring_rules), 0, 'member without deals:access cannot read scoring rules');
select is((select count(*)::int from public.lead_assignment_history), 0, 'member without deals:access cannot read assignment history');
reset role;

-- 6. Owner inactivity reassignment
select set_config('request.jwt.claims', '{"role":"authenticated","sub":"f3200000-0000-4000-8000-000000000001","aal":"aal1"}', true);
set local role authenticated;
select lives_ok(
  $$select public.save_lead_routing_settings('f3200000-0000-4000-8000-000000000010', true, true, 7)$$,
  'owner enables 7-day inactivity reassignment'
);
reset role;

-- Age Standard Inbound 1 (owned by rep A) by 10 days with no activity; keep others fresh
update public.deals
set owner_assigned_at = now() - interval '10 days'
where id = 'f3200000-0000-4000-8000-000000000103';

set local role service_role;
select is(
  (public.reassign_inactive_leads_all(clock_timestamp())->>'reassigned')::int,
  1,
  'service_role inactivity worker reassigns only the single stale open lead'
);
reset role;

select is(
  (select owner from public.deals where id = 'f3200000-0000-4000-8000-000000000103'),
  'f3200000-0000-4000-8000-000000000003'::uuid,
  'stale lead rotates away from inactive rep A to rep B'
);
select is(
  (select previous_owner::text || '->' || new_owner::text || ':' || reason
   from public.lead_assignment_history
   where deal_id = 'f3200000-0000-4000-8000-000000000103'
   order by created_at desc, id desc
   limit 1),
  'f3200000-0000-4000-8000-000000000002->f3200000-0000-4000-8000-000000000003:inactivity',
  'inactivity reassignment records previous_owner, new_owner, and inactivity reason in history'
);

select * from finish();
rollback;
