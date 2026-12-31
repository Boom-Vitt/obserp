-- Synthetic database tests for knowledge notes (#368).
-- Fake accounts and workspace names only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.kn_id(n integer) returns uuid language sql immutable as $$
  select ('b3680000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;

insert into auth.users(id, email_confirmed_at) values
  (pg_temp.kn_id(1), now()),
  (pg_temp.kn_id(2), now()),
  (pg_temp.kn_id(3), now()),
  (pg_temp.kn_id(4), now());

insert into public.organizations(id, name, slug) values
  (pg_temp.kn_id(10), 'Synthetic Note Studio Alpha', 'synthetic-note-alpha'),
  (pg_temp.kn_id(20), 'Synthetic Note Studio Beta', 'synthetic-note-beta');

insert into public.memberships(org_id, user_id, role) values
  (pg_temp.kn_id(10), pg_temp.kn_id(1), 'owner'),
  (pg_temp.kn_id(10), pg_temp.kn_id(2), 'member'),
  (pg_temp.kn_id(10), pg_temp.kn_id(3), 'accountant'),
  (pg_temp.kn_id(20), pg_temp.kn_id(4), 'owner');

select ok((
  select bool_and(relrowsecurity and relforcerowsecurity)
  from pg_class
  where oid in (
    'public.knowledge_notes'::regclass,
    'public.knowledge_note_links'::regclass,
    'public.knowledge_daily_entries'::regclass,
    'public.knowledge_note_comments'::regclass
  )
), 'all knowledge note tables enable and force RLS');

-- Owner creates a workspace note, a staff-only note, and a daily log note.
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.kn_id(1))::text, true);
set local role authenticated;

select lives_ok($$
  insert into public.knowledge_notes(id, org_id, slug, title, body, kind, visibility)
  values
    (pg_temp.kn_id(101), pg_temp.kn_id(10), 'delivery-playbook', 'Delivery Playbook', '# Checklist\nReview [[Ghost Roadmap]] before release.', 'note', 'workspace'),
    (pg_temp.kn_id(102), pg_temp.kn_id(10), 'leadership-retro', 'Leadership Retro', 'Internal review linking [[Delivery Playbook]].', 'note', 'staff')
$$, 'owner creates workspace and staff notes');

select lives_ok($$
  insert into public.knowledge_note_links(org_id, source_note_id, target_kind, target_id, target_ref, display_label)
  values
    (pg_temp.kn_id(10), pg_temp.kn_id(101), 'note', null, 'ghost-roadmap', 'Ghost Roadmap'),
    (pg_temp.kn_id(10), pg_temp.kn_id(102), 'note', null, 'delivery-playbook', 'Delivery Playbook'),
    (pg_temp.kn_id(10), pg_temp.kn_id(101), 'note', pg_temp.kn_id(102), 'leadership-retro', 'Leadership Retro')
$$, 'owner records outgoing wiki links');

select lives_ok($$
  insert into public.knowledge_notes(id, org_id, slug, title, body, kind, visibility, log_date)
  values (pg_temp.kn_id(103), pg_temp.kn_id(10), 'daily-2026-11-12', 'Daily Log 2026-11-12', '', 'daily', 'workspace', '2026-11-12')
$$, 'owner creates daily shared log note');

-- Member sees workspace and daily notes, NOT staff notes or staff backlinks; creates private note, daily entry, and anchored comment.
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.kn_id(2))::text, true);
set local role authenticated;

select is((select count(*)::int from public.knowledge_notes where org_id = pg_temp.kn_id(10)), 2, 'member sees workspace and daily notes but not staff notes');
select is((select count(*)::int from public.knowledge_note_links where org_id = pg_temp.kn_id(10) and target_ref = 'delivery-playbook'), 0, 'backlinks from staff notes do not leak to non-staff members');
select is((select count(*)::int from public.knowledge_note_links where org_id = pg_temp.kn_id(10) and target_ref = 'leadership-retro'), 0, 'a workspace note link to a staff note stays hidden from non-staff members');
select is((select count(*)::int from public.knowledge_note_links where org_id = pg_temp.kn_id(10) and target_ref = 'ghost-roadmap'), 1, 'member sees a wiki link to a note not written yet');

select throws_ok($$
  insert into public.knowledge_notes(org_id, slug, title, body, visibility)
  values (pg_temp.kn_id(10), 'member-staff-attempt', 'Forbidden Staff Note', 'Body', 'staff')
$$, '42501', null, 'member cannot create staff-only note');

select lives_ok($$
  insert into public.knowledge_notes(id, org_id, slug, title, body, visibility)
  values (pg_temp.kn_id(104), pg_temp.kn_id(10), 'member-scratchpad', 'Member Scratchpad', 'Personal draft', 'private')
$$, 'member creates private note');

select lives_ok($$
  insert into public.knowledge_daily_entries(id, org_id, note_id, log_date, body)
  values (pg_temp.kn_id(201), pg_temp.kn_id(10), pg_temp.kn_id(103), '2026-11-12', 'Completed handoff for [[Delivery Playbook]]')
$$, 'member appends entry to shared daily log');

select throws_ok($$
  insert into public.knowledge_daily_entries(org_id, note_id, log_date, body)
  values (pg_temp.kn_id(10), pg_temp.kn_id(101), '2026-11-12', 'Attached to non-daily note')
$$, '23514', null, 'daily entry rejects non-daily target note');

select lives_ok($$
  insert into public.knowledge_note_comments(id, org_id, note_id, anchor_heading, anchor_quote, body)
  values (pg_temp.kn_id(301), pg_temp.kn_id(10), pg_temp.kn_id(101), 'checklist', 'Review [[Ghost Roadmap]]', 'Should we split this into two milestones?')
$$, 'member adds anchored comment');

select throws_ok($$
  update public.knowledge_note_comments set body = 'Tampered body' where id = pg_temp.kn_id(301)
$$, '23514', null, 'anchored comment body is immutable on update');

select lives_ok($$
  update public.knowledge_note_comments
  set resolved_at = now(), resolved_by = pg_temp.kn_id(2)
  where id = pg_temp.kn_id(301)
$$, 'contributor resolves anchored comment');

-- Owner does not see member private note, but sees staff backlinks.
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.kn_id(1))::text, true);
set local role authenticated;

select is((select count(*)::int from public.knowledge_notes where id = pg_temp.kn_id(104)), 0, 'private note stays private to its author');
select is((select count(*)::int from public.knowledge_note_links where org_id = pg_temp.kn_id(10) and target_ref = 'delivery-playbook'), 1, 'staff member sees backlink from staff note');
select is((select count(*)::int from public.knowledge_note_links where org_id = pg_temp.kn_id(10) and target_ref = 'leadership-retro'), 1, 'staff member sees the link to the staff note');

-- Accountant has read-only access to workspace notes and cannot write.
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.kn_id(3))::text, true);
set local role authenticated;

select is((select count(*)::int from public.knowledge_notes where org_id = pg_temp.kn_id(10)), 2, 'accountant reads workspace and daily notes');
select throws_ok($$
  insert into public.knowledge_notes(org_id, slug, title, body)
  values (pg_temp.kn_id(10), 'accountant-write', 'Accountant Write', 'Denied')
$$, '42501', null, 'accountant cannot create knowledge notes');

-- Outsider workspace sees zero rows.
reset role;
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', pg_temp.kn_id(4))::text, true);
set local role authenticated;

select is((select count(*)::int from public.knowledge_notes where org_id = pg_temp.kn_id(10)), 0, 'foreign workspace sees zero notes');
select is((select count(*)::int from public.knowledge_daily_entries where org_id = pg_temp.kn_id(10)), 0, 'foreign workspace sees zero daily entries');
select is((select count(*)::int from public.knowledge_note_comments where org_id = pg_temp.kn_id(10)), 0, 'foreign workspace sees zero comments');

select * from finish();
rollback;
