-- Item 72 W15: knowledge-base capabilities, article ACL and the draft -> in_review ->
-- published -> archived lifecycle. docs/security/kb-assistant-rbac.md is the matrix.
begin;
create extension if not exists pgtap with schema extensions;
select plan(116);

insert into auth.users(id, email, email_confirmed_at) values
  ('c7300000-0000-4000-8000-000000000001', 'synthetic-kbr-owner@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000002', 'synthetic-kbr-admin@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000003', 'synthetic-kbr-employee@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000004', 'synthetic-kbr-hr@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000005', 'synthetic-kbr-author@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000006', 'synthetic-kbr-author-it@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000007', 'synthetic-kbr-approver@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000008', 'synthetic-kbr-auditor@example.invalid', now()),
  ('c7300000-0000-4000-8000-000000000009', 'synthetic-kbr-outsider@example.invalid', now()),
  ('c7300000-0000-4000-8000-00000000000a', 'synthetic-kbr-custom-only@example.invalid', now()),
  ('c7300000-0000-4000-8000-00000000000b', 'synthetic-kbr-hr-staff@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('c7300000-0000-4000-8000-000000000010', 'Synthetic KB RBAC', 'synthetic-kb-rbac'),
  ('c7300000-0000-4000-8000-000000000011', 'Synthetic KB RBAC other', 'synthetic-kb-rbac-other');
insert into public.memberships(org_id, user_id, role) values
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000001', 'owner'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000002', 'admin'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000003', 'member'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000004', 'accountant'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000005', 'member'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000006', 'member'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000007', 'member'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000008', 'member'),
  ('c7300000-0000-4000-8000-000000000011', 'c7300000-0000-4000-8000-000000000009', 'owner'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-00000000000a', 'member'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-00000000000b', 'member');
insert into public.org_departments(id, org_id, name) values
  ('c7300000-0000-4000-8000-000000000020', 'c7300000-0000-4000-8000-000000000010', 'HR'),
  ('c7300000-0000-4000-8000-000000000021', 'c7300000-0000-4000-8000-000000000010', 'IT');
-- The custom-only member sits in IT; the HR staff member in HR, at the head office.
insert into public.org_positions(org_id, department_id, title, user_id) values
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000021', 'Support', 'c7300000-0000-4000-8000-00000000000a'),
  ('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000020', 'HR officer', 'c7300000-0000-4000-8000-00000000000b');
insert into public.org_branches(org_id, branch_code, name) values
  ('c7300000-0000-4000-8000-000000000010', '00001', 'Head office');
insert into public.hr_ssf_employees(id, org_id, member_id, employee_code, full_name, ssf_number, hire_date, home_branch) values
  ('c7300000-0000-4000-8000-000000000030', 'c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-00000000000b', 'KBR-1', 'Synthetic HR officer', '1000000000011', '2024-01-01', '00001');

create function pg_temp.act(p_user text) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal1', 'sub', p_user)::text, true);
  select set_config('role', 'authenticated', true);
$$;
create function pg_temp.perms(p_user text) returns text language plpgsql as $$
declare v text;
begin
  perform pg_temp.act(p_user);
  select string_agg(p, ',' order by p) into v from unnest(public.my_permissions('c7300000-0000-4000-8000-000000000010')) p where p like 'kb:%';
  reset role;
  return coalesce(v, '');
end $$;
-- Published titles the user reads, and every article id the user can see at all.
create function pg_temp.sees(p_user text, p_id uuid) returns boolean language plpgsql as $$
declare v boolean;
begin
  perform pg_temp.act(p_user);
  select exists(select 1 from public.kb_articles where id = p_id) into v;
  reset role;
  return v;
end $$;
create function pg_temp.cmd(p_user text, p_command text, p_id uuid, p_payload jsonb default '{}', p_reason text default null) returns jsonb language plpgsql as $$
declare v jsonb;
begin
  perform pg_temp.act(p_user);
  v := public.kb_article_command('c7300000-0000-4000-8000-000000000010', p_command, p_id, p_payload, p_reason);
  reset role;
  return v;
end $$;
-- Article names (from ids) among the caller's suggested questions.
create function pg_temp.suggests(p_user text) returns text language plpgsql as $$
declare v text;
begin
  perform pg_temp.act(p_user);
  select string_agg(i.name, ',' order by i.name) into v
    from public.kb_suggestions('c7300000-0000-4000-8000-000000000010', 20) s join ids i on i.id = s.article_id;
  reset role;
  return coalesce(v, '');
end $$;
create temp table ids(name text primary key, id uuid);
grant all on ids to authenticated;

-- 1. Capabilities in the role catalog.
select is((select count(*)::int from public.permissions where key like 'kb:%'), 6, 'six kb capabilities are in the catalog');
select is((select string_agg(key || '=' || base_role::text, ',' order by key) from public.roles where key in ('knowledge_author', 'knowledge_approver', 'kb_auditor')),
  'kb_auditor=member,knowledge_approver=member,knowledge_author=member', 'author, approver and auditor roles are assignable member roles');
select is((select count(*)::int from public.role_permissions where permission_key in ('kb:read', 'kb:ask')), 0,
  'read and ask come with the membership, not from role rows');

select pg_temp.act('c7300000-0000-4000-8000-000000000001');
select lives_ok($$ select public.set_member_roles('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000005', array['member', 'knowledge_author']) $$, 'owner makes a member a knowledge author');
select lives_ok($$ select public.set_member_roles('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000006', array['member', 'knowledge_author']) $$, 'owner makes a second knowledge author');
select lives_ok($$ select public.set_member_roles('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000007', array['member', 'knowledge_approver']) $$, 'owner makes a knowledge approver');
select lives_ok($$ select public.set_member_roles('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000008', array['member', 'kb_auditor']) $$, 'owner makes a knowledge auditor');
reset role;

select is(pg_temp.perms('c7300000-0000-4000-8000-000000000003'), 'kb:ask,kb:read', 'general employee: read and ask only');
select is(pg_temp.perms('c7300000-0000-4000-8000-000000000004'), 'kb:ask,kb:read', 'accountant: read and ask only');
select is(pg_temp.perms('c7300000-0000-4000-8000-000000000005'), 'kb:ask,kb:author,kb:read', 'knowledge author: adds author');
select is(pg_temp.perms('c7300000-0000-4000-8000-000000000007'), 'kb:ask,kb:publish,kb:read', 'knowledge approver: adds publish');
select is(pg_temp.perms('c7300000-0000-4000-8000-000000000008'), 'kb:ask,kb:audit,kb:read', 'knowledge auditor: adds audit');
select is(pg_temp.perms('c7300000-0000-4000-8000-000000000002'), 'kb:admin,kb:ask,kb:author,kb:publish,kb:read', 'admin: manages but does not audit');
select is(pg_temp.perms('c7300000-0000-4000-8000-000000000001'), 'kb:admin,kb:ask,kb:audit,kb:author,kb:publish,kb:read', 'owner: every capability');

-- 2. Author department assignments belong to kb:admin.
select pg_temp.act('c7300000-0000-4000-8000-000000000005');
select throws_ok($$ select public.kb_set_author_departments('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000005', array['c7300000-0000-4000-8000-000000000021']) $$,
  '42501', null, 'an author cannot widen their own departments');
reset role;
select pg_temp.act('c7300000-0000-4000-8000-000000000001');
select lives_ok($$ select public.kb_set_author_departments('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000005', array['c7300000-0000-4000-8000-000000000020']) $$, 'owner assigns the author to HR');
select lives_ok($$ select public.kb_set_author_departments('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000006', array['c7300000-0000-4000-8000-000000000021']) $$, 'owner assigns the second author to IT');
select throws_ok($$ select public.kb_set_author_departments('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-000000000003', array['c7300000-0000-4000-8000-000000000020']) $$,
  '23514', null, 'only knowledge authors get department assignments');
reset role;

-- 3. Drafts.
select throws_ok($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000003', 'save', null, '{"title":"x","body":"y","department_id":"c7300000-0000-4000-8000-000000000020"}') $$,
  '42501', null, 'a general employee cannot write a draft');
select throws_ok($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'save', null, '{"title":"x","body":"y","department_id":"c7300000-0000-4000-8000-000000000020"}') $$,
  '42501', null, 'an approver cannot write a draft');
select throws_ok($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null, '{"title":"x","body":"y","department_id":"c7300000-0000-4000-8000-000000000021"}') $$,
  '42501', null, 'an author cannot write in a department they are not assigned to');
select throws_ok($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null, '{"title":"x","body":"y","department_id":"c7300000-0000-4000-8000-000000000020","confidentiality":"internal"}') $$,
  '23514', null, 'an internal article needs a named audience');
insert into ids select 'leave', (pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null,
  '{"title":"ลาคลอดได้กี่วัน","body":"พนักงานลาคลอดได้ 98 วัน","category":"ฝ่ายบุคคล","tags":["ลา"],"department_id":"c7300000-0000-4000-8000-000000000020"}') ->> 'id')::uuid;
select is((select status || '/' || confidentiality || '/' || audience_everyone::text from public.kb_articles where id = (select id from ids where name = 'leave')),
  'draft/general/true', 'a new draft is general and for everyone by default');

select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000005', (select id from ids where name = 'leave')), 'the author sees their draft');
select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000007', (select id from ids where name = 'leave')), 'an approver sees the draft');
select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000002', (select id from ids where name = 'leave')), 'an admin sees the draft');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000003', (select id from ids where name = 'leave')), 'a general employee never sees a draft');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000006', (select id from ids where name = 'leave')), 'an author of another department does not see the draft');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000008', (select id from ids where name = 'leave')), 'an auditor does not see the draft');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000006', 'save', %L, '{"title":"x","body":"y","department_id":"c7300000-0000-4000-8000-000000000021"}') $$, (select id from ids where name = 'leave')),
  '42501', null, 'an author outside the department cannot edit the draft');
select is((select count(*)::int from public.knowledge_index_candidates('c7300000-0000-4000-8000-000000000010', 50, array['kb_article'])), 0, 'drafts are never indexing candidates');

select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', %L, '{"title":"ลาคลอดได้กี่วัน","body":"พนักงานลาคลอดได้ 98 วัน รับค่าจ้าง 45 วัน","category":"ฝ่ายบุคคล","tags":["ลา"],"department_id":"c7300000-0000-4000-8000-000000000020"}') $$, (select id from ids where name = 'leave')),
  'the author edits their draft');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'submit', %L) $$, (select id from ids where name = 'leave')), 'the author submits the draft for review');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', %L, '{"title":"x","body":"y","department_id":"c7300000-0000-4000-8000-000000000020"}') $$, (select id from ids where name = 'leave')),
  '23514', null, 'an article in review is not editable');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'publish', %L) $$, (select id from ids where name = 'leave')),
  '42501', null, 'an author cannot publish');

-- 4. Review: send back with a reason, then publish by someone who did not write it.
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'send_back', %L) $$, (select id from ids where name = 'leave')),
  '23514', null, 'sending back needs a reason');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'send_back', %L, '{}', 'เพิ่มเงื่อนไขการรับค่าจ้าง') $$, (select id from ids where name = 'leave')),
  'the approver sends the draft back with a reason');
select is((select status || '/' || review_note from public.kb_articles where id = (select id from ids where name = 'leave')), 'draft/เพิ่มเงื่อนไขการรับค่าจ้าง', 'the reason is kept on the draft');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'submit', %L) $$, (select id from ids where name = 'leave')), 'the author resubmits');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'publish', %L) $$, (select id from ids where name = 'leave')), 'the approver publishes');
select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000003', (select id from ids where name = 'leave')), 'a general employee reads the published article');
select is((select count(*)::int from public.knowledge_index_candidates('c7300000-0000-4000-8000-000000000010', 50, array['kb_article'])), 1, 'the published article becomes an indexing candidate');

-- Separation of duties: the owner holds kb:publish but cannot approve what they wrote.
insert into ids select 'own', (pg_temp.cmd('c7300000-0000-4000-8000-000000000001', 'save', null,
  '{"title":"ตั้งค่าเครื่องพิมพ์","body":"ติดตั้งไดรเวอร์จากศูนย์ซอฟต์แวร์","department_id":"c7300000-0000-4000-8000-000000000021"}') ->> 'id')::uuid;
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000001', 'submit', %L) $$, (select id from ids where name = 'own')), 'the owner submits their own draft');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000001', 'publish', %L) $$, (select id from ids where name = 'own')),
  '42501', null, 'nobody approves their own draft, not even the owner');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000002', 'publish', %L) $$, (select id from ids where name = 'own')), 'another approver publishes it');

-- 5. Audience and confidentiality on a published article.
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'audience', %L, '{"confidentiality":"internal","audience_roles":["accountant"]}') $$, (select id from ids where name = 'leave')),
  'the approver narrows the article to accountants');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000003', (select id from ids where name = 'leave')), 'the internal article is hidden from a general employee');
select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000004', (select id from ids where name = 'leave')), 'an accountant still reads it');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'audience', %L, '{"confidentiality":"general","audience_everyone":true}') $$, (select id from ids where name = 'leave')),
  '42501', null, 'an author cannot change the audience of a published article');

-- 6. Auditor: read-only history and redacted ask audit.
select pg_temp.act('c7300000-0000-4000-8000-000000000003');
select public.kb_record_ask_audit('c7300000-0000-4000-8000-000000000010', 'ลาคลอดได้กี่วัน', 'ได้ 98 วัน [1]', array[(select id::text from ids where name = 'leave')], false);
select throws_ok($$ select public.kb_audit_feed('c7300000-0000-4000-8000-000000000010', 50) $$, '42501', null, 'a general employee cannot read the KB audit');
reset role;
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000008', 'archive', %L) $$, (select id from ids where name = 'leave')),
  '42501', null, 'an auditor cannot archive');
select pg_temp.act('c7300000-0000-4000-8000-000000000008');
select is((select jsonb_array_length(f -> 'asks') || '/' || (f -> 'asks' -> 0 ->> 'question') || '/' || ((f -> 'asks' -> 0 ->> 'asker') <> 'c7300000-0000-4000-8000-000000000003')::text
    from public.kb_audit_feed('c7300000-0000-4000-8000-000000000010', 50) f),
  '1/ลาคลอดได้กี่วัน/true', 'the auditor reads asks with a pseudonymous asker');
select is((select string_agg(e ->> 'action', ',' order by e ->> 'at', e ->> 'action') from jsonb_array_elements((select f -> 'publishing' from public.kb_audit_feed('c7300000-0000-4000-8000-000000000010', 50) f)) e
    where e ->> 'article_id' = (select id::text from ids where name = 'leave')),
  'send_back,publish,audience', 'the auditor reads the publish history of the article');
select is((select string_agg(h.action, ',' order by h.version) from public.kb_article_history('c7300000-0000-4000-8000-000000000010', (select id from ids where name = 'leave')) h),
  'create,edit,submit,send_back,submit,publish,audience', 'version history records who did what, in order');
reset role;
select pg_temp.act('c7300000-0000-4000-8000-000000000003');
select throws_ok(format($$ select * from public.kb_article_history('c7300000-0000-4000-8000-000000000010', %L) $$, (select id from ids where name = 'leave')),
  '42501', null, 'a general employee cannot read version history');
reset role;

-- 7. Archive removes the article from readers and from retrieval.
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'archive', %L) $$, (select id from ids where name = 'own')), 'the approver archives an article');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000003', (select id from ids where name = 'own')), 'an archived article is gone for employees');

-- 8. Nothing bypasses the commands.
select pg_temp.act('c7300000-0000-4000-8000-000000000001');
select throws_ok($$ update public.kb_articles set status = 'published' $$, '42501', null, 'not even the owner updates articles directly');
reset role;
select pg_temp.act('c7300000-0000-4000-8000-000000000009');
select throws_ok(format($$ select public.kb_article_command('c7300000-0000-4000-8000-000000000010', 'archive', %L, '{}', null) $$, (select id from ids where name = 'leave')),
  '42501', null, 'another workspace cannot touch the article');
reset role;

-- 9. Every member reads and asks, custom roles included; the audience still decides per article.
select pg_temp.act('c7300000-0000-4000-8000-000000000001');
select lives_ok($$ select public.set_member_roles('c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-00000000000a',
  array[public.save_custom_role('c7300000-0000-4000-8000-000000000010', null, 'Synthetic client viewer', 'ผู้ดูลูกค้าทดสอบ', array['clients:access'])]) $$,
  'the owner gives a member only a custom role');
reset role;
select is((select string_agg(role_key, ',') from public.user_roles where org_id = 'c7300000-0000-4000-8000-000000000010'
  and user_id = 'c7300000-0000-4000-8000-00000000000a' and role_key not like 'custom_%'), null, 'that member holds no built-in role');
select is(pg_temp.perms('c7300000-0000-4000-8000-00000000000a'), 'kb:ask,kb:read', 'a custom-only member still reads and asks');

insert into ids select 'general', (pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null,
  '{"title":"ลาพักร้อน","body":"ลาพักร้อนได้ปีละ 6 วัน","department_id":"c7300000-0000-4000-8000-000000000020"}') ->> 'id')::uuid;
insert into ids select 'hr_only', (pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null,
  '{"title":"ขั้นตอนสอบสวนวินัย","body":"เฉพาะฝ่ายบุคคล","department_id":"c7300000-0000-4000-8000-000000000020","confidentiality":"internal","audience_department_ids":["c7300000-0000-4000-8000-000000000020"]}') ->> 'id')::uuid;
insert into ids select 'pending', (pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null,
  '{"title":"ร่างระเบียบใหม่","body":"ยังไม่อนุมัติ","department_id":"c7300000-0000-4000-8000-000000000020"}') ->> 'id')::uuid;
select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'submit', id) from ids where name in ('general', 'hr_only', 'pending');
select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'publish', id) from ids where name in ('general', 'hr_only');

select ok(pg_temp.sees('c7300000-0000-4000-8000-00000000000a', (select id from ids where name = 'general')), 'a custom-only member reads a general article');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-00000000000a', (select id from ids where name = 'hr_only')), 'a custom-only member outside HR is denied an internal HR article');
select ok(pg_temp.sees('c7300000-0000-4000-8000-00000000000b', (select id from ids where name = 'hr_only')), 'an HR staff member reads the internal HR article');

-- Suggestions read kb_articles under its row security, not a definer's own copy of the rules.
select is((select prosecdef from pg_proc where oid = 'public.kb_suggestions(uuid,integer)'::regprocedure), false, 'kb_suggestions runs as the caller');
select is(pg_temp.suggests('c7300000-0000-4000-8000-00000000000a'), 'general', 'a custom-only member is suggested the general article only');
select is(pg_temp.suggests('c7300000-0000-4000-8000-00000000000b'), 'general,hr_only', 'HR staff are suggested the internal HR article too');
select is(pg_temp.suggests('c7300000-0000-4000-8000-000000000007'), 'general,hr_only,leave', 'an approver reads every published article but is never suggested the one in review');
select is(pg_temp.suggests('c7300000-0000-4000-8000-000000000009'), '', 'another workspace gets no suggestions');

-- Audience choices for the editor: org-chart departments, branches and membership roles.
select pg_temp.act('c7300000-0000-4000-8000-000000000005');
select is((select concat_ws('|',
    (select string_agg(e ->> 'name', ',' order by e ->> 'name') from jsonb_array_elements(c -> 'audience' -> 'departments') e),
    (select string_agg(e ->> 'code', ',' order by e ->> 'code') from jsonb_array_elements(c -> 'audience' -> 'branches') e),
    (select string_agg(e, ',' order by e) from jsonb_array_elements_text(c -> 'audience' -> 'roles') e))
  from public.kb_manage_context('c7300000-0000-4000-8000-000000000010') c),
  'HR,IT|00001|accountant,admin,member,owner', 'an author gets every department, branch and role to choose from');
reset role;
select pg_temp.act('c7300000-0000-4000-8000-000000000003');
select is((select c -> 'audience' from public.kb_manage_context('c7300000-0000-4000-8000-000000000010') c), null, 'a reader gets no audience choices');
reset role;

-- 10. Security review of #920 (findings 1-7). pg_temp.q runs one query as a user; pg_temp.index_article
-- writes an article's chunk the way obserpd does, as the kb_indexer role.
create function pg_temp.q(p_user text, p_sql text) returns text language plpgsql as $$
declare v text;
begin
  perform pg_temp.act(p_user);
  execute p_sql into v;
  reset role;
  return v;
end $$;
create function pg_temp.index_article(p_id uuid) returns integer language plpgsql as $$
declare v integer; src text;
begin
  select a.title || E'\n\n' || coalesce(nullif(btrim(a.category), '') || E'\n\n', '') || a.body into src from public.kb_articles a where a.id = p_id;
  perform set_config('role', 'kb_indexer', true);
  v := public.kb_index_article('c7300000-0000-4000-8000-000000000010', p_id, encode(sha256(convert_to(coalesce(src, ''), 'UTF8')), 'hex'),
    jsonb_build_array(jsonb_build_object('ordinal', 0, 'span_start', 0, 'span_end', greatest(char_length(src), 1))));
  reset role;
  return v;
end $$;
create function pg_temp.feed(p_user text, p_path text) returns text language sql as $$
  select pg_temp.q(p_user, format($q$select %s from public.kb_audit_feed('c7300000-0000-4000-8000-000000000010', 500) f$q$, p_path));
$$;

-- Finding 1: widening the audience or lowering confidentiality goes back through review by someone else.
insert into ids select 'pay', (pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null,
  '{"title":"เงินเดือนผู้บริหาร","body":"ตารางเงินเดือน","department_id":"c7300000-0000-4000-8000-000000000020","confidentiality":"internal","audience_department_ids":["c7300000-0000-4000-8000-000000000020"]}') ->> 'id')::uuid;
select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'submit', (select id from ids where name = 'pay'));
select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'publish', (select id from ids where name = 'pay'));
select is(pg_temp.cmd('c7300000-0000-4000-8000-000000000002', 'audience', (select id from ids where name = 'pay'), '{"confidentiality":"general"}') ->> 'status',
  'in_review', 'widening a published article to everyone sends it back to review');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000003', (select id from ids where name = 'pay')), 'the widened article stays hidden until someone else approves it');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000002', 'publish', %L) $$, (select id from ids where name = 'pay')),
  '42501', null, 'whoever widened the audience cannot approve it');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'publish', %L) $$, (select id from ids where name = 'pay')), 'another approver publishes the wider audience');
select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000003', (select id from ids where name = 'pay')), 'after that approval everyone reads it');
select is(pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'audience', (select id from ids where name = 'pay'),
  '{"confidentiality":"internal","audience_department_ids":["c7300000-0000-4000-8000-000000000020"]}') ->> 'status', 'published', 'narrowing stays direct');
select is(pg_temp.cmd('c7300000-0000-4000-8000-000000000002', 'audience', (select id from ids where name = 'pay'),
  '{"confidentiality":"general","audience_department_ids":["c7300000-0000-4000-8000-000000000020"]}') ->> 'status', 'in_review', 'lowering confidentiality alone also goes back to review');

-- Finding 2: KB article chunks come only from the server indexer.
select throws_ok(format($$ select pg_temp.q('c7300000-0000-4000-8000-00000000000a', $x$insert into public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end, embedding, embedding_model)
  values ('c7300000-0000-4000-8000-000000000010', 'kb_article', %L, %L, 0, 0, 3, array_fill(1::real, array[16]), 'nomic-embed-text') returning 'x'$x$) $$, (select id from ids where name = 'general'), (select encode(sha256(convert_to(concat_ws(E'\n\n', title, nullif(btrim(category), ''), body), 'UTF8')), 'hex') from public.kb_articles where id = (select id from ids where name = 'general'))),
  '42501', null, 'a member cannot write a KB article chunk');
select throws_ok(format($$ select pg_temp.q('c7300000-0000-4000-8000-000000000001', $x$insert into public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
  values ('c7300000-0000-4000-8000-000000000010', 'kb_article', %L, %L, 0, 0, 3) returning 'x'$x$) $$, (select id from ids where name = 'general'), (select encode(sha256(convert_to(concat_ws(E'\n\n', title, nullif(btrim(category), ''), body), 'UTF8')), 'hex') from public.kb_articles where id = (select id from ids where name = 'general'))),
  '42501', null, 'not even the owner writes KB article chunks directly');
select throws_ok(format($$ select pg_temp.q('c7300000-0000-4000-8000-00000000000a', $x$select public.kb_index_article('c7300000-0000-4000-8000-000000000010', %L, repeat('0', 64), '[]')::text$x$) $$, (select id from ids where name = 'general')),
  '42501', null, 'members cannot call the server indexer');
select is(pg_temp.index_article((select id from ids where name = 'hr_only')), 1, 'the server indexer writes the published article chunk');
select throws_ok(format($$ select pg_temp.index_article(%L) $$, (select id from ids where name = 'pending')), '42501', null, 'the indexer refuses an unpublished article');
select is(pg_temp.q('c7300000-0000-4000-8000-00000000000a', $q$select count(*)::text from public.knowledge_search('c7300000-0000-4000-8000-000000000010', array['สอบสวน'], null, null, 24, array['kb_article'])$q$),
  '0', 'a member outside HR retrieves no chunk of the HR article');
select is(pg_temp.q('c7300000-0000-4000-8000-00000000000b', $q$select count(*)::text from public.knowledge_search('c7300000-0000-4000-8000-000000000010', array['สอบสวน'], null, null, 24, array['kb_article'])$q$),
  '1', 'HR staff retrieve it');
select is(pg_temp.q('c7300000-0000-4000-8000-000000000009', $q$select count(*)::text from public.knowledge_chunks$q$), '0', 'another workspace reads no chunks');
insert into public.knowledge_notes(id, org_id, slug, title, body, author_id, updated_by) values
  ('c7300000-0000-4000-8000-0000000000e1', 'c7300000-0000-4000-8000-000000000010', 'kbr-note', 'Synthetic note', 'synthetic note body',
   'c7300000-0000-4000-8000-000000000001', 'c7300000-0000-4000-8000-000000000001');
insert into public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
  select 'c7300000-0000-4000-8000-000000000010', 'note', 'c7300000-0000-4000-8000-0000000000e1', encode(sha256(convert_to(s.body, 'UTF8')), 'hex'), 0, 0, char_length(s.body)
  from private.knowledge_source('note', 'c7300000-0000-4000-8000-0000000000e1') s;
select is(pg_temp.q('c7300000-0000-4000-8000-00000000000a', $q$select count(*)::text from public.knowledge_chunks where source_kind = 'note'$q$), '0', 'a custom-only member still cannot read a note chunk');
select throws_ok($$ select pg_temp.q('c7300000-0000-4000-8000-00000000000a', $x$insert into public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
  values ('c7300000-0000-4000-8000-000000000010', 'note', 'c7300000-0000-4000-8000-0000000000e1', repeat('0', 64), 1, 0, 3) returning 'x'$x$) $$, '42501', null, 'a custom-only member still cannot index a note');

-- Findings 3 and 7: suggestions rank by distinct askers in the server's ask audit; counts stay with readers.
insert into ids select 'wifi', (pg_temp.cmd('c7300000-0000-4000-8000-000000000006', 'save', null,
  '{"title":"รหัสไวไฟ","body":"ขอรหัสไวไฟที่ฝ่ายไอที","department_id":"c7300000-0000-4000-8000-000000000021"}') ->> 'id')::uuid;
select pg_temp.cmd('c7300000-0000-4000-8000-000000000006', 'submit', (select id from ids where name = 'wifi'));
select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'publish', (select id from ids where name = 'wifi'));
select pg_temp.q(u, format($x$select public.kb_record_ask_audit('c7300000-0000-4000-8000-000000000010', 'ไวไฟ', 'ที่ฝ่ายไอที [1]', array[%L], false)::text$x$, (select id from ids where name = 'wifi')))
  from unnest(array['c7300000-0000-4000-8000-000000000003', 'c7300000-0000-4000-8000-00000000000b']) u;
select pg_temp.q('c7300000-0000-4000-8000-00000000000a', format($x$select count(public.kb_record_ask_audit('c7300000-0000-4000-8000-000000000010', 'ลา', 'ลา [1]', array[%L], false))::text from generate_series(1, 50)$x$, (select id from ids where name = 'general')));
select pg_temp.q('c7300000-0000-4000-8000-00000000000a', $x$insert into public.kb_conversations(id, org_id, user_id, title) values ('c7300000-0000-4000-8000-0000000000c1', 'c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-00000000000a', 'x') returning 'x'$x$);
select pg_temp.q('c7300000-0000-4000-8000-00000000000a', format($x$with x as (insert into public.kb_messages(org_id, conversation_id, user_id, role, content, cited_article_ids)
  select 'c7300000-0000-4000-8000-000000000010', 'c7300000-0000-4000-8000-0000000000c1', 'c7300000-0000-4000-8000-00000000000a', 'assistant', 'fake', array[%L::uuid] from generate_series(1, 50) returning 1) select count(*)::text from x$x$, (select id from ids where name = 'general')));
select is(pg_temp.q('c7300000-0000-4000-8000-000000000003', $q$select i.name from public.kb_suggestions('c7300000-0000-4000-8000-000000000010', 1) s join ids i on i.id = s.article_id$q$),
  'wifi', 'fifty asks and fake answers from one member do not outrank two members asking');
select pg_temp.q('c7300000-0000-4000-8000-00000000000a', format($x$select public.kb_record_ask_audit('c7300000-0000-4000-8000-000000000010', 'สอบสวน', 'x', array[%L], false)::text$x$, (select id from ids where name = 'hr_only')));
select is((select cited_article_ids::text from private.kb_ask_audit where user_id = 'c7300000-0000-4000-8000-00000000000a' and question_redacted = 'สอบสวน'), '{}',
  'the ask audit keeps only articles the asker can read');
select is(pg_temp.q('c7300000-0000-4000-8000-00000000000a', format($q$select private.kb_article_citations('c7300000-0000-4000-8000-000000000010', %L)::text$q$, (select id from ids where name = 'hr_only'))),
  null, 'the citation counter says nothing about an article the caller cannot read');
select is(pg_temp.q('c7300000-0000-4000-8000-000000000003', format($q$select private.kb_article_citations('c7300000-0000-4000-8000-000000000010', %L)::text$q$, (select id from ids where name = 'wifi'))),
  '2', 'it counts distinct askers of an article the caller reads');

-- Finding 4: the asker pseudonym is an HMAC under a per-workspace key nobody reads.
select ok(pg_temp.feed('c7300000-0000-4000-8000-000000000008', $p$(select e ->> 'asker' from jsonb_array_elements(f -> 'asks') e where e ->> 'question' = 'ลาคลอดได้กี่วัน')$p$)
    <> left(encode(sha256(convert_to('c7300000-0000-4000-8000-000000000010' || 'c7300000-0000-4000-8000-000000000003', 'UTF8')), 'hex'), 12),
  'the asker pseudonym is not a plain hash of the ids');
select is(pg_temp.feed('c7300000-0000-4000-8000-000000000008', $p$(select count(distinct e ->> 'asker')::text from jsonb_array_elements(f -> 'asks') e where e ->> 'question' in ('ลาคลอดได้กี่วัน', 'ไวไฟ'))$p$),
  '2', 'one asker keeps one pseudonym and two askers get two');
select ok(not has_table_privilege('authenticated', 'private.kb_audit_secrets', 'select'), 'members cannot read the pseudonym key');
select is(encode(private.kb_hmac_sha256(convert_to('Jefe', 'UTF8'), convert_to('what do ya want for nothing?', 'UTF8')), 'hex'),
  '5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843', 'the pseudonym HMAC matches RFC 4231 test case 2');

-- Finding 5: an auditor outside an article's audience gets its id and level only.
select pg_temp.q('c7300000-0000-4000-8000-00000000000b', format($x$select public.kb_record_ask_audit('c7300000-0000-4000-8000-000000000010', 'สอบสวนอย่างไร', 'เฉพาะฝ่ายบุคคล [1]', array[%L], false)::text$x$, (select id from ids where name = 'hr_only')));
select is(pg_temp.feed('c7300000-0000-4000-8000-000000000008', format($p$(select string_agg(distinct coalesce(e ->> 'title', '-') || '/' || (e ->> 'confidentiality'), ',') from jsonb_array_elements(f -> 'publishing') e where e ->> 'article_id' = %L)$p$, (select id from ids where name = 'hr_only'))),
  '-/internal', 'an auditor outside the audience gets the id and confidentiality, no title');
select is(pg_temp.feed('c7300000-0000-4000-8000-000000000008', $p$(select coalesce(e ->> 'answer', '-') from jsonb_array_elements(f -> 'asks') e where e ->> 'question' = 'สอบสวนอย่างไร')$p$),
  '-', 'and no answer excerpt from it');
select is(pg_temp.feed('c7300000-0000-4000-8000-000000000001', $p$(select e ->> 'answer' from jsonb_array_elements(f -> 'asks') e where e ->> 'question' = 'สอบสวนอย่างไร')$p$),
  'เฉพาะฝ่ายบุคคล [1]', 'an auditor inside the audience still reads the excerpt');

-- Finding 6: confidentiality levels. general may be everyone; internal and confidential name an audience;
-- confidential is read only by its audience, plus its assigned reviewer while in review.
select throws_ok($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null, '{"title":"x","body":"y","department_id":"c7300000-0000-4000-8000-000000000020","confidentiality":"confidential"}') $$,
  '23514', null, 'a confidential article needs a named audience');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'audience', %L, '{"confidentiality":"internal"}') $$, (select id from ids where name = 'wifi')),
  '23514', null, 'an internal article cannot target everyone');
insert into ids select 'secret', (pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'save', null,
  '{"title":"แผนปรับโครงสร้าง","body":"รายชื่อตำแหน่งที่จะยุบ","department_id":"c7300000-0000-4000-8000-000000000020","confidentiality":"confidential","audience_department_ids":["c7300000-0000-4000-8000-000000000020"]}') ->> 'id')::uuid;
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'submit', %L, '{"reviewer_id":"c7300000-0000-4000-8000-000000000003"}') $$, (select id from ids where name = 'secret')),
  '23514', null, 'the assigned reviewer must be an approver');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000005', 'submit', %L, '{"reviewer_id":"c7300000-0000-4000-8000-000000000007"}') $$, (select id from ids where name = 'secret')),
  'the author submits the confidential article to a named reviewer');
select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000007', (select id from ids where name = 'secret')), 'the assigned reviewer reads it while it is in review');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000002', (select id from ids where name = 'secret')), 'an admin outside the audience who is not the reviewer does not');
select throws_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000002', 'publish', %L) $$, (select id from ids where name = 'secret')),
  '42501', null, 'nor can that admin publish it');
select lives_ok(format($$ select pg_temp.cmd('c7300000-0000-4000-8000-000000000007', 'publish', %L) $$, (select id from ids where name = 'secret')), 'the reviewer publishes it');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000007', (select id from ids where name = 'secret')), 'once published the reviewer outside the audience loses access');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-000000000001', (select id from ids where name = 'secret')), 'the owner outside the audience does not read it');
select ok(pg_temp.sees('c7300000-0000-4000-8000-00000000000b', (select id from ids where name = 'secret')), 'HR staff read the confidential HR article');
select ok(not pg_temp.sees('c7300000-0000-4000-8000-00000000000a', (select id from ids where name = 'secret')), 'a member outside HR does not');
select ok(pg_temp.sees('c7300000-0000-4000-8000-000000000002', (select id from ids where name = 'hr_only')), 'an admin reads an internal article outside its audience');
select ok(pg_temp.sees('c7300000-0000-4000-8000-00000000000a', (select id from ids where name = 'wifi')), 'every member reads a general article for everyone');
select pg_temp.q('c7300000-0000-4000-8000-00000000000b', format($x$select public.kb_record_ask_audit('c7300000-0000-4000-8000-000000000010', 'ยุบตำแหน่งไหน', 'รายชื่อตำแหน่ง [1]', array[%L], false)::text$x$, (select id from ids where name = 'secret')));
select is(pg_temp.feed('c7300000-0000-4000-8000-000000000001', $p$(select coalesce(e ->> 'answer', '-') from jsonb_array_elements(f -> 'asks') e where e ->> 'question' = 'ยุบตำแหน่งไหน')$p$),
  '-', 'a confidential article never reaches an audit excerpt, even the owner''s');
select is(pg_temp.feed('c7300000-0000-4000-8000-000000000001', format($p$(select string_agg(distinct coalesce(e ->> 'title', '-') || '/' || (e ->> 'confidentiality'), ',') from jsonb_array_elements(f -> 'publishing') e where e ->> 'article_id' = %L)$p$, (select id from ids where name = 'secret'))),
  '-/confidential', 'nor its title, for an auditor outside its audience');

select * from finish();
rollback;
