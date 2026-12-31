begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.tkt_id(n integer) returns uuid language sql immutable as $$
  select ('b3590000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;

insert into auth.users(id, email_confirmed_at) values
  (pg_temp.tkt_id(1), now()),
  (pg_temp.tkt_id(2), now()),
  (pg_temp.tkt_id(3), now()),
  (pg_temp.tkt_id(4), now());

insert into public.organizations(id, name, slug) values
  (pg_temp.tkt_id(10), 'Synthetic studio alpha', 'synthetic-studio-alpha'),
  (pg_temp.tkt_id(20), 'Synthetic studio beta', 'synthetic-studio-beta');

insert into public.memberships(org_id, user_id, role) values
  (pg_temp.tkt_id(10), pg_temp.tkt_id(1), 'owner'),
  (pg_temp.tkt_id(10), pg_temp.tkt_id(2), 'member'),
  (pg_temp.tkt_id(10), pg_temp.tkt_id(3), 'accountant'),
  (pg_temp.tkt_id(20), pg_temp.tkt_id(4), 'owner');

insert into public.projects(id, org_id, name, status) values
  (pg_temp.tkt_id(100), pg_temp.tkt_id(10), 'Portal rollout', 'in_progress'),
  (pg_temp.tkt_id(101), pg_temp.tkt_id(10), 'Warehouse scanner', 'not_started'),
  (pg_temp.tkt_id(200), pg_temp.tkt_id(20), 'Beta project', 'in_progress');

select ok((
  select bool_and(relrowsecurity and relforcerowsecurity)
  from pg_class
  where oid in (
    'public.ticket_counters'::regclass,
    'public.ticket_board_columns'::regclass,
    'public.ticket_sprints'::regclass,
    'public.tickets'::regclass,
    'public.ticket_comments'::regclass,
    'public.ticket_attachments'::regclass,
    'public.ticket_events'::regclass,
    'public.ticket_notifications'::regclass,
    'public.ticket_time_links'::regclass
  )
), 'all ticket board tables enable and force RLS');

select is((select public from storage.buckets where id = 'ticket-attachments'), false, 'ticket attachment bucket is private');

-- Owner configures custom columns and sprint
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.tkt_id(1))::text, true);
set local role authenticated;

select lives_ok($$
  insert into public.ticket_board_columns(id, org_id, key, label, position, is_done, wip_limit) values
    (pg_temp.tkt_id(301), pg_temp.tkt_id(10), 'todo', 'To do', 0, false, null),
    (pg_temp.tkt_id(302), pg_temp.tkt_id(10), 'building', 'Building', 1, false, 3),
    (pg_temp.tkt_id(303), pg_temp.tkt_id(10), 'qa', 'QA check', 2, false, 2),
    (pg_temp.tkt_id(304), pg_temp.tkt_id(10), 'shipped', 'Shipped', 3, true, null)
$$, 'owner can configure custom board columns');

select lives_ok($$
  insert into public.ticket_sprints(id, org_id, project_id, name, goal, start_date, end_date, status)
  values (pg_temp.tkt_id(401), pg_temp.tkt_id(10), pg_temp.tkt_id(100), 'Sprint 1', 'Core board flow', '2026-11-01', '2026-11-14', 'active')
$$, 'owner can create active sprint');

-- Member creates ticket assigned to owner, comments with mention, logs time
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.tkt_id(2))::text, true);
set local role authenticated;

select throws_ok($$
  insert into public.ticket_board_columns(org_id, key, label, position)
  values (pg_temp.tkt_id(10), 'blocked', 'Blocked', 4)
$$, '42501', null, 'member cannot alter board columns');

select lives_ok($$
  insert into public.tickets(id, org_id, project_id, sprint_id, title, description, ticket_type, priority, status, assignee, labels, due_date, estimate)
  values (
    pg_temp.tkt_id(501),
    pg_temp.tkt_id(10),
    pg_temp.tkt_id(100),
    pg_temp.tkt_id(401),
    'Build sprint velocity summary',
    'Show planned vs completed points',
    'feature',
    'high',
    'building',
    pg_temp.tkt_id(1),
    array['  Frontend ', 'BOARD', 'frontend'],
    '2026-11-12',
    5
  )
$$, 'member can create ticket in configured column');

select is((select ticket_number from public.tickets where id = pg_temp.tkt_id(501)), 1, 'sequential ticket number assigned');
select is((select labels from public.tickets where id = pg_temp.tkt_id(501)), array['frontend', 'board'], 'labels normalized and deduplicated');
select is((select done from public.tickets where id = pg_temp.tkt_id(501)), false, 'non-done column keeps done false');

select throws_ok($$
  insert into public.tickets(org_id, project_id, title, reporter)
  values (pg_temp.tkt_id(10), pg_temp.tkt_id(100), 'Forged reporter', pg_temp.tkt_id(1))
$$, '42501', null, 'reporter cannot be forged');

select throws_ok($$
  insert into public.tickets(org_id, project_id, sprint_id, title, status)
  values (pg_temp.tkt_id(10), pg_temp.tkt_id(101), pg_temp.tkt_id(401), 'Mismatched sprint', 'todo')
$$, '23514', null, 'sprint tied to another project is rejected');

select lives_ok($$
  delete from public.tickets where id = pg_temp.tkt_id(501)
$$, 'member delete affects zero rows under staff-only delete policy');
select is((select count(*) from public.tickets where id = pg_temp.tkt_id(501)), 1::bigint, 'ticket remains intact after member delete attempt');

select lives_ok($$
  insert into public.ticket_comments(id, org_id, ticket_id, body, mentioned_user_ids)
  values (pg_temp.tkt_id(601), pg_temp.tkt_id(10), pg_temp.tkt_id(501), 'Ready for review @Owner', array[pg_temp.tkt_id(1), pg_temp.tkt_id(4)])
$$, 'member can comment with mentions');

select is(
  (select mentioned_user_ids from public.ticket_comments where id = pg_temp.tkt_id(601)),
  array[pg_temp.tkt_id(1)],
  'foreign workspace user stripped from mentions'
);

-- Move ticket to shipped column
select lives_ok($$
  update public.tickets set status = 'shipped' where id = pg_temp.tkt_id(501)
$$, 'member can move ticket to shipped column');
select is((select done from public.tickets where id = pg_temp.tkt_id(501)), true, 'done column marks ticket done');
select ok((select completed_at is not null from public.tickets where id = pg_temp.tkt_id(501)), 'completed_at recorded');

-- Link timesheet entry
select lives_ok($$
  insert into public.time_entries(id, org_id, project_id, user_id, work_date, minutes, billable, notes)
  values (pg_temp.tkt_id(701), pg_temp.tkt_id(10), pg_temp.tkt_id(100), pg_temp.tkt_id(2), '2026-11-12', 90, true, 'TKT-1 implementation')
$$, 'member logs project time entry');

select lives_ok($$
  insert into public.ticket_time_links(id, org_id, ticket_id, time_entry_id)
  values (pg_temp.tkt_id(702), pg_temp.tkt_id(10), pg_temp.tkt_id(501), pg_temp.tkt_id(701))
$$, 'member links time entry to ticket');

select is((select count(*) from public.ticket_events where ticket_id = pg_temp.tkt_id(501)), 4::bigint, 'activity history records created, commented, status_changed, and time_logged');

-- Accountant is read-only on tickets
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.tkt_id(3))::text, true);
set local role authenticated;

select is((select count(*) from public.tickets where org_id = pg_temp.tkt_id(10)), 1::bigint, 'accountant can read workspace tickets');
select throws_ok($$
  insert into public.tickets(org_id, project_id, title, status)
  values (pg_temp.tkt_id(10), pg_temp.tkt_id(100), 'Accountant write', 'todo')
$$, '42501', null, 'accountant cannot create tickets');

-- Owner sees notifications for assign, mention, and status_changed, and cannot delete populated column
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.tkt_id(1))::text, true);
set local role authenticated;

select is((select count(*) from public.ticket_notifications where org_id = pg_temp.tkt_id(10)), 3::bigint, 'owner receives assigned, mentioned, and status_changed notifications');
select lives_ok($$
  update public.ticket_notifications set read_at = now() where org_id = pg_temp.tkt_id(10)
$$, 'recipient can mark notifications read');
select throws_ok($$
  delete from public.ticket_board_columns where id = pg_temp.tkt_id(304)
$$, '23514', null, 'populated board column cannot be deleted');

-- Outsider workspace isolation
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.tkt_id(4))::text, true);
set local role authenticated;

select is((select count(*) from public.tickets where org_id = pg_temp.tkt_id(10)), 0::bigint, 'foreign workspace sees zero tickets');
select is((select count(*) from public.ticket_notifications), 0::bigint, 'foreign workspace sees zero notifications');

select * from finish();
rollback;
