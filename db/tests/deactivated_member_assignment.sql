-- An administrator runs this only in an isolated database with all migrations.
-- Fake accounts only. A deactivated member gets no new work, automatic or
-- manual, while work they already hold stays visible and editable (#342).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.da_id(n int) returns uuid language sql immutable as $$
  select ('f3420100-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.da_as(n int) returns void language sql as $$
  select set_config('request.jwt.claims', jsonb_build_object('sub', pg_temp.da_id(n), 'session_id', pg_temp.da_id(n+50), 'role', 'authenticated', 'aal', 'aal2')::text, true);
$$;
grant execute on function pg_temp.da_id(int), pg_temp.da_as(int) to authenticated;

-- 1 owner, 2 admin, 3 member who leaves, 4 active member, 5 accountant who leaves, 6 active accountant.
insert into auth.users(id) select pg_temp.da_id(n) from generate_series(1, 6) n;
insert into auth.sessions(id, user_id, created_at, updated_at) select pg_temp.da_id(n+50), pg_temp.da_id(n), now(), now() from generate_series(1, 6) n;
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at) select pg_temp.da_id(n+70), pg_temp.da_id(n), 'totp', 'verified', now(), now() from generate_series(1, 6) n;
insert into public.organizations(id, name, slug) values (pg_temp.da_id(10), 'Synthetic Assignment Workspace', 'synthetic-deactivated-assignment');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.da_id(10), pg_temp.da_id(1), 'owner'),
  (pg_temp.da_id(10), pg_temp.da_id(2), 'admin'),
  (pg_temp.da_id(10), pg_temp.da_id(3), 'member'),
  (pg_temp.da_id(10), pg_temp.da_id(4), 'member'),
  (pg_temp.da_id(10), pg_temp.da_id(5), 'accountant'),
  (pg_temp.da_id(10), pg_temp.da_id(6), 'accountant');
-- Leads go to people with the sales job role; the base member role holds no CRM (item 184).
insert into public.user_roles(org_id, user_id, role_key) values (pg_temp.da_id(10), pg_temp.da_id(3), 'sales'), (pg_temp.da_id(10), pg_temp.da_id(4), 'sales');
insert into public.profiles(id, full_name) select pg_temp.da_id(n), 'Synthetic Person ' || n from generate_series(1, 6) n
  on conflict (id) do update set full_name = excluded.full_name;

-- Work that members 3 and 5 hold before they are deactivated.
insert into public.clients(id, org_id, name) values (pg_temp.da_id(100), pg_temp.da_id(10), 'Synthetic Client');
insert into public.contacts(id, org_id, client_id, name, email, phone) values
  (pg_temp.da_id(105), pg_temp.da_id(10), pg_temp.da_id(100), 'Synthetic Contact', 'synthetic-lead@example.invalid', '02 123 4567');
insert into public.deals(id, org_id, client_id, title, stage, owner) values
  (pg_temp.da_id(101), pg_temp.da_id(10), pg_temp.da_id(100), 'Held deal', 'lead', pg_temp.da_id(3)),
  (pg_temp.da_id(102), pg_temp.da_id(10), pg_temp.da_id(100), 'Active deal', 'won', pg_temp.da_id(4));
insert into public.projects(id, org_id, name, owner) values (pg_temp.da_id(110), pg_temp.da_id(10), 'Held project', pg_temp.da_id(3));
insert into public.project_tasks(id, org_id, project_id, title, assignee) values
  (pg_temp.da_id(111), pg_temp.da_id(10), pg_temp.da_id(110), 'Held task', pg_temp.da_id(3)),
  (pg_temp.da_id(112), pg_temp.da_id(10), pg_temp.da_id(110), 'Active task', pg_temp.da_id(4));
insert into public.tickets(id, org_id, project_id, reporter, title, assignee) values
  (pg_temp.da_id(120), pg_temp.da_id(10), pg_temp.da_id(110), pg_temp.da_id(1), 'Held ticket', pg_temp.da_id(3)),
  (pg_temp.da_id(121), pg_temp.da_id(10), pg_temp.da_id(110), pg_temp.da_id(1), 'Active ticket', pg_temp.da_id(4));
insert into public.activities(id, org_id, owner, body) values (pg_temp.da_id(130), pg_temp.da_id(10), pg_temp.da_id(3), 'Held activity');
insert into public.inbox_threads(id, org_id, title, assigned_to) values (pg_temp.da_id(140), pg_temp.da_id(10), 'Held conversation', pg_temp.da_id(3));
insert into public.month_end_tasks(org_id, period, task_key, title_th, title_en, owner_id) values
  (pg_temp.da_id(10), '2020-01-01', 'vat', 'ภาษี', 'VAT', pg_temp.da_id(5)),
  (pg_temp.da_id(10), '2020-01-01', 'payroll', 'เงินเดือน', 'Payroll', pg_temp.da_id(6));
insert into public.audit_crosschecks(id, org_id, key, kind, severity, counterpart_type, counterpart_id, evidence, fingerprint, assigned_to) values
  (pg_temp.da_id(160), pg_temp.da_id(10), 'held', 'missing_document', 'low', 'bank', pg_temp.da_id(161), '{}', repeat('a', 64), pg_temp.da_id(5)),
  (pg_temp.da_id(162), pg_temp.da_id(10), 'active', 'missing_document', 'low', 'bank', pg_temp.da_id(163), '{}', repeat('b', 64), pg_temp.da_id(6));
insert into public.lead_forms(id, org_id, token, name, default_owner) values
  (pg_temp.da_id(170), pg_temp.da_id(10), repeat('d', 43), 'Held form', pg_temp.da_id(3)),
  (pg_temp.da_id(171), pg_temp.da_id(10), repeat('e', 43), 'Active form', pg_temp.da_id(4));
insert into public.payroll_pay_setups(org_id, employee_id, salary_satang) values (pg_temp.da_id(10), pg_temp.da_id(3), 3000000);
insert into public.lead_assignment_rules(id, org_id, name, strategy, assignee_ids) values
  (pg_temp.da_id(200), pg_temp.da_id(10), 'Synthetic pool', 'round_robin', array[pg_temp.da_id(3), pg_temp.da_id(4)]);
-- Telesale queue entries are written by a signed-in administrator.
set local role authenticated;
select pg_temp.da_as(1);
insert into public.telesale_queue(id, org_id, contact_id, agent_id) values (pg_temp.da_id(210), pg_temp.da_id(10), pg_temp.da_id(105), pg_temp.da_id(3));
reset role;

select ok(private.lead_assignee_eligible(pg_temp.da_id(10), pg_temp.da_id(3)), 'an active member is a lead assignee');
select ok(private.routing_assignee_allowed(pg_temp.da_id(10), pg_temp.da_id(3)), 'an active member can receive routed work');

-- Members 3 and 5 are deactivated.
update public.memberships set deactivated_at = now() where org_id = pg_temp.da_id(10) and user_id in (pg_temp.da_id(3), pg_temp.da_id(5));

-- Automatic and manual eligibility.
select ok(not private.lead_assignee_eligible(pg_temp.da_id(10), pg_temp.da_id(3)), 'a deactivated member is not a lead assignee');
select ok(private.lead_assignee_eligible(pg_temp.da_id(10), pg_temp.da_id(4)), 'an active member stays a lead assignee');
select is(private.pick_next_lead_assignee((select r from public.lead_assignment_rules r where id = pg_temp.da_id(200))), pg_temp.da_id(4),
  'a lead pool skips the deactivated member');
select ok(not private.routing_assignee_allowed(pg_temp.da_id(10), pg_temp.da_id(3)), 'work held by a deactivated member stays human-only');
select ok(private.routing_assignee_allowed(pg_temp.da_id(10), pg_temp.da_id(4)), 'an active member can still receive routed work');
select is((select count(*)::int from pg_trigger where tgname = 'zz_guard_active_assignee' and tgrelid in (
  'public.project_tasks'::regclass, 'public.tickets'::regclass, 'public.activities'::regclass, 'public.deals'::regclass,
  'public.projects'::regclass, 'public.inbox_threads'::regclass, 'public.month_end_tasks'::regclass, 'public.audit_crosschecks'::regclass,
  'public.lead_forms'::regclass, 'public.kpis'::regclass, 'public.okr_objectives'::regclass)), 11, 'every assignee column is guarded');

-- Existing work stays as it is and remains editable.
select lives_ok(format('update public.project_tasks set title = %L, assignee = assignee where id = %L', 'Held task, renamed', pg_temp.da_id(111)), 'a deactivated member''s task can still be edited');
select lives_ok(format('update public.tickets set title = %L where id = %L', 'Held ticket, renamed', pg_temp.da_id(120)), 'a deactivated member''s ticket can still be edited');
select lives_ok(format('update public.activities set body = %L, owner = owner where id = %L', 'Held activity, renamed', pg_temp.da_id(130)), 'a deactivated member''s activity can still be edited');
select lives_ok(format('update public.deals set title = %L where id = %L', 'Held deal, renamed', pg_temp.da_id(101)), 'a deactivated member''s deal can still be edited');
select lives_ok(format('update public.inbox_threads set title = %L where id = %L', 'Held conversation, renamed', pg_temp.da_id(140)), 'a deactivated member''s conversation can still be edited');
select lives_ok(format('update public.month_end_tasks set owner_id = owner_id where org_id = %L and task_key = %L', pg_temp.da_id(10), 'vat'), 'a deactivated owner''s month-end task can be saved unchanged');
select is((select assignee from public.project_tasks where id = pg_temp.da_id(111)), pg_temp.da_id(3), 'existing assignments stay visible');

-- New or changed assignments to a deactivated member are refused.
select throws_ok(format('insert into public.project_tasks(org_id, project_id, title, assignee) values (%L, %L, %L, %L)', pg_temp.da_id(10), pg_temp.da_id(110), 'New task', pg_temp.da_id(3)),
  '23514', 'This member is deactivated. Choose an active workspace member.', 'a new task cannot go to a deactivated member');
select throws_ok(format('update public.project_tasks set assignee = %L where id = %L', pg_temp.da_id(3), pg_temp.da_id(112)),
  '23514', null, 'a task cannot be reassigned to a deactivated member');
select throws_ok(format('update public.tickets set assignee = %L where id = %L', pg_temp.da_id(3), pg_temp.da_id(121)),
  '23514', null, 'a ticket cannot be reassigned to a deactivated member');
select throws_ok(format('insert into public.activities(org_id, owner, body) values (%L, %L, %L)', pg_temp.da_id(10), pg_temp.da_id(3), 'New activity'),
  '23514', null, 'an activity cannot be scheduled for a deactivated member');
select throws_ok(format('update public.deals set owner = %L where id = %L', pg_temp.da_id(3), pg_temp.da_id(102)),
  '23514', null, 'a deal cannot be reassigned to a deactivated member');
select throws_ok(format('insert into public.projects(org_id, name, owner) values (%L, %L, %L)', pg_temp.da_id(10), 'New project', pg_temp.da_id(3)),
  '23514', null, 'a project cannot be owned by a deactivated member');
select throws_ok(format('insert into public.inbox_threads(org_id, title, assigned_to) values (%L, %L, %L)', pg_temp.da_id(10), 'New conversation', pg_temp.da_id(3)),
  '23514', null, 'a conversation cannot go to a deactivated member');
select throws_ok(format('update public.month_end_tasks set owner_id = %L where org_id = %L and task_key = %L', pg_temp.da_id(5), pg_temp.da_id(10), 'payroll'),
  '23514', null, 'a month-end task cannot go to a deactivated accountant');
select throws_ok(format('update public.audit_crosschecks set assigned_to = %L where id = %L', pg_temp.da_id(5), pg_temp.da_id(162)),
  '23514', null, 'an audit finding cannot go to a deactivated accountant');
select throws_ok(format('insert into public.lead_forms(org_id, token, name, default_owner) values (%L, %L, %L, %L)', pg_temp.da_id(10), repeat('f', 43), 'New form', pg_temp.da_id(3)),
  '23514', null, 'a lead form cannot default to a deactivated member');
select throws_ok(format('insert into public.kpis(org_id, name, direction, target, cadence, created_by, owner) values (%L, %L, %L, 1, %L, %L, %L)', pg_temp.da_id(10), 'New KPI', 'higher', 'monthly', pg_temp.da_id(1), pg_temp.da_id(3)),
  '23514', null, 'a KPI cannot be owned by a deactivated member');
select throws_ok(format('insert into public.okr_objectives(org_id, title, period_start, period_end, created_by, owner) values (%L, %L, %L, %L, %L, %L)', pg_temp.da_id(10), 'New objective', '2026-01-01', '2026-03-31', pg_temp.da_id(1), pg_temp.da_id(3)),
  '23514', null, 'an objective cannot be owned by a deactivated member');
select lives_ok(format('update public.project_tasks set assignee = %L where id = %L', pg_temp.da_id(4), pg_temp.da_id(111)), 'held work can move to an active member');
select lives_ok(format('update public.audit_crosschecks set assigned_to = %L where id = %L', pg_temp.da_id(6), pg_temp.da_id(160)), 'a held audit finding can move to an active accountant');

-- Web forms: a deactivated owner makes the form unavailable; an open deal's follow-up goes to an active owner.
select is(public.submit_lead_form(repeat('d', 43), repeat('1', 64), 'Synthetic Visitor', '', 'visitor@example.invalid', '', 'Hello', ''), 'unavailable',
  'a form owned by a deactivated member takes no leads');
select is(public.submit_lead_form(repeat('e', 43), repeat('2', 64), 'Synthetic Contact', '', 'synthetic-lead@example.invalid', '', 'Hello again', ''), 'success',
  'a form with an active owner still takes leads');
select is((select owner from public.activities where record_type = 'deal' and record_id = pg_temp.da_id(101) and type = 'follow_up'), pg_temp.da_id(4),
  'the follow-up on a deactivated member''s deal goes to the form owner');

-- Telesale: the held queue entry can be closed; new entries need an active agent.
set local role authenticated;
select pg_temp.da_as(1);
select lives_ok(format('update public.telesale_queue set done = true where id = %L', pg_temp.da_id(210)), 'a deactivated agent''s queue entry can be closed');
select throws_ok(format('insert into public.telesale_queue(org_id, contact_id, agent_id) values (%L, %L, %L)', pg_temp.da_id(10), pg_temp.da_id(105), pg_temp.da_id(3)),
  '23514', 'Telesale agent unavailable in workspace', 'a deactivated member gets no telesale queue');
select lives_ok(format('update public.telesale_queue set agent_id = %L where id = %L', pg_temp.da_id(4), pg_temp.da_id(210)), 'the queue entry can move to an active agent');
select throws_ok(format('update public.telesale_queue set agent_id = %L where id = %L', pg_temp.da_id(3), pg_temp.da_id(210)),
  '23514', 'Telesale agent unavailable in workspace', 'a queue entry cannot move back to a deactivated agent');
select throws_ok(format('select public.save_lead_assignment_rule(%L, null, %L, %L, 100, null, null, 0, null, array[%L]::uuid[], true)', pg_temp.da_id(10), 'New pool', 'round_robin', pg_temp.da_id(3)),
  '23514', null, 'a lead rule cannot name a deactivated member');

-- Pickers: lists keep deactivated names for history but flag them inactive.
select pg_temp.da_as(4);
select is((select active from public.record_activity_assignees(pg_temp.da_id(10)) where user_id = pg_temp.da_id(3)), false, 'the assignee list flags a deactivated member');
select is((select active from public.record_activity_assignees(pg_temp.da_id(10)) where user_id = pg_temp.da_id(4)), true, 'the assignee list flags an active member');
select pg_temp.da_as(6);
select is((select active from public.audit_crosscheck_assignees(pg_temp.da_id(10)) where user_id = pg_temp.da_id(5)), false, 'audit assignment choices flag a deactivated accountant');
select is((select count(*)::int from public.audit_crosscheck_assignees(pg_temp.da_id(10)) where active), 3, 'audit assignment choices offer the active finance members');
select is((select o->>'active' from jsonb_array_elements(public.month_end_checklist(pg_temp.da_id(10), '2020-01')->'owners') o where o->>'id' = pg_temp.da_id(5)::text), 'false',
  'month-end owners flag a deactivated accountant');
-- The accountant holds no payroll key (20261231098850); the admin is the payroll staff here.
select is((select count(*)::int from public.payroll_employees(pg_temp.da_id(10))), 0, 'the accountant sees no payroll list');
select pg_temp.da_as(2);
select is((select active from public.payroll_employees(pg_temp.da_id(10)) where employee_id = pg_temp.da_id(3)), false, 'the payroll list flags a deactivated employee');
select is((select count(*)::int from public.payroll_employees(pg_temp.da_id(10))), 6, 'payroll staff still see every employee for tax and corrections');
select throws_ok(format('select public.payroll_set_pay_setup(%L, %L, 2000000, 0, 0, true, true, %L)', pg_temp.da_id(10), pg_temp.da_id(5), '[]'),
  'P0001', 'This member is deactivated. Reactivate them before setting up their pay.', 'a deactivated member gets no new pay setup');
select lives_ok(format('select public.payroll_set_pay_setup(%L, %L, 3000000, 0, 0, true, false, %L)', pg_temp.da_id(10), pg_temp.da_id(3), '[]'),
  'an existing pay setup can still be settled and taken out of runs');
reset role;

-- Reactivation restores eligibility.
update public.memberships set deactivated_at = null where org_id = pg_temp.da_id(10) and user_id = pg_temp.da_id(3);
select ok(private.lead_assignee_eligible(pg_temp.da_id(10), pg_temp.da_id(3)), 'a reactivated member is a lead assignee again');
select lives_ok(format('update public.project_tasks set assignee = %L where id = %L', pg_temp.da_id(3), pg_temp.da_id(112)), 'a reactivated member can receive tasks again');
select is(public.submit_lead_form(repeat('d', 43), repeat('3', 64), 'Synthetic Visitor', '', 'visitor@example.invalid', '', 'Hello', ''), 'success',
  'a reactivated owner''s form takes leads again');

select * from finish();
rollback;
