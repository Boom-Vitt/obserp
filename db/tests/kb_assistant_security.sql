-- Item 72: knowledge-assistant article audience and ask audit.
begin;
create extension if not exists pgtap with schema extensions;
select plan(14);

insert into auth.users(id, email, email_confirmed_at) values
  ('c7200000-0000-4000-8000-000000000001', 'synthetic-kb-owner@example.invalid', now()),
  ('c7200000-0000-4000-8000-000000000002', 'synthetic-kb-accountant@example.invalid', now()),
  ('c7200000-0000-4000-8000-000000000003', 'synthetic-kb-nurse@example.invalid', now()),
  ('c7200000-0000-4000-8000-000000000004', 'synthetic-kb-clerk@example.invalid', now()),
  ('c7200000-0000-4000-8000-000000000005', 'synthetic-kb-outsider@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('c7200000-0000-4000-8000-000000000010', 'Synthetic KB', 'synthetic-kb'),
  ('c7200000-0000-4000-8000-000000000011', 'Synthetic KB other', 'synthetic-kb-other');
insert into public.memberships(org_id, user_id, role) values
  ('c7200000-0000-4000-8000-000000000010', 'c7200000-0000-4000-8000-000000000001', 'owner'),
  ('c7200000-0000-4000-8000-000000000010', 'c7200000-0000-4000-8000-000000000002', 'accountant'),
  ('c7200000-0000-4000-8000-000000000010', 'c7200000-0000-4000-8000-000000000003', 'member'),
  ('c7200000-0000-4000-8000-000000000010', 'c7200000-0000-4000-8000-000000000004', 'member'),
  ('c7200000-0000-4000-8000-000000000011', 'c7200000-0000-4000-8000-000000000005', 'owner');
insert into public.org_departments(id, org_id, name) values
  ('c7200000-0000-4000-8000-000000000020', 'c7200000-0000-4000-8000-000000000010', 'Nursing');
insert into public.org_positions(org_id, department_id, title, user_id) values
  ('c7200000-0000-4000-8000-000000000010', 'c7200000-0000-4000-8000-000000000020', 'Nurse', 'c7200000-0000-4000-8000-000000000003');
insert into public.org_branches(org_id, branch_code, name) values
  ('c7200000-0000-4000-8000-000000000010', '00001', 'Head office'),
  ('c7200000-0000-4000-8000-000000000010', '00002', 'Clinic');
insert into public.hr_ssf_employees(id, org_id, member_id, employee_code, full_name, ssf_number, hire_date, home_branch) values
  ('c7200000-0000-4000-8000-000000000030', 'c7200000-0000-4000-8000-000000000010', 'c7200000-0000-4000-8000-000000000003', 'KB-1', 'Synthetic nurse', '1000000000001', '2024-01-01', '00001'),
  ('c7200000-0000-4000-8000-000000000031', 'c7200000-0000-4000-8000-000000000010', 'c7200000-0000-4000-8000-000000000004', 'KB-2', 'Synthetic clerk', '1000000000002', '2024-01-01', '00002');
-- The published article the ask below cites; the audit keeps only articles the asker reads.
insert into public.kb_articles(id, org_id, title, body, status) values
  ('c7200000-0000-4000-8000-000000000040', 'c7200000-0000-4000-8000-000000000010', 'ลาป่วย', 'ลาป่วยเกิน 3 วันต้องมีใบรับรองแพทย์', 'published');

-- Stand-in for public.kb_articles audience columns: everyone, accountants,
-- the nursing department, head-office branch.
create temp table kb_fixture(name text, roles text[], departments uuid[], branches text[]);
insert into kb_fixture values
  ('everyone', '{}', '{}', '{}'),
  ('finance', '{accountant}', '{}', '{}'),
  ('nursing', '{}', '{c7200000-0000-4000-8000-000000000020}', '{}'),
  ('head-office', '{}', '{}', '{00001}');
grant select on kb_fixture to authenticated;

create function pg_temp.visible() returns text language sql as $$
  select coalesce(string_agg(name, ',' order by name), '')
  from kb_fixture
  where private.kb_audience_allows('c7200000-0000-4000-8000-000000000010', roles, departments, branches)
$$;
grant execute on function pg_temp.visible() to authenticated;

select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal1","sub":"c7200000-0000-4000-8000-000000000001"}', true);
set local role authenticated;
select is(pg_temp.visible(), 'everyone,finance,head-office,nursing', 'owner reads every article');
reset role;

select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal1","sub":"c7200000-0000-4000-8000-000000000002"}', true);
set local role authenticated;
select is(pg_temp.visible(), 'everyone,finance', 'accountant reads everyone and role articles only');
reset role;

select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal1","sub":"c7200000-0000-4000-8000-000000000003"}', true);
set local role authenticated;
select is(pg_temp.visible(), 'everyone,head-office,nursing', 'nurse reads department and home-branch articles, not finance');
reset role;

select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal1","sub":"c7200000-0000-4000-8000-000000000004"}', true);
set local role authenticated;
select is(pg_temp.visible(), 'everyone', 'general employee reads only articles for everyone');
select lives_ok(
  $$select public.kb_record_ask_audit('c7200000-0000-4000-8000-000000000010', 'ลาป่วยต้องใช้ใบรับรองแพทย์ไหม [ปกปิด]', 'ใช้เมื่อลาเกิน 3 วัน', '{c7200000-0000-4000-8000-000000000040}', false)$$,
  'employee records an ask audit row'
);
select throws_ok(
  $$select public.kb_record_ask_audit('c7200000-0000-4000-8000-000000000010', 'เลข 1103702071811', '', '{}', true)$$,
  '22023', null, 'unredacted identifiers are refused'
);
select throws_ok($$select * from private.kb_ask_audit$$, '42501', null, 'staff cannot read the audit table directly');
reset role;

-- Terminated employees lose their branch audience.
update public.hr_ssf_employees set termination_date = current_date - 1, termination_reason = 'resigned'
where id = 'c7200000-0000-4000-8000-000000000030';
select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal1","sub":"c7200000-0000-4000-8000-000000000003"}', true);
set local role authenticated;
select is(pg_temp.visible(), 'everyone,nursing', 'a former branch employee loses the branch article');
reset role;

select set_config('request.jwt.claims', '{"role":"authenticated","aal":"aal1","sub":"c7200000-0000-4000-8000-000000000005"}', true);
set local role authenticated;
select is(pg_temp.visible(), '', 'a non-member reads nothing, not even articles for everyone');
select throws_ok(
  $$select public.kb_record_ask_audit('c7200000-0000-4000-8000-000000000010', 'hello', '', '{}', false)$$,
  '42501', null, 'a non-member cannot write the workspace audit'
);
reset role;

select set_config('request.jwt.claims', '{"role":"anon"}', true);
select ok(not private.kb_audience_allows('c7200000-0000-4000-8000-000000000010', '{}', '{}', '{}'), 'no session reads nothing');

select is(
  (select user_id from private.kb_ask_audit where org_id = 'c7200000-0000-4000-8000-000000000010'),
  'c7200000-0000-4000-8000-000000000004'::uuid,
  'audit user comes from the session'
);
select is(
  (select question_sha256 from private.kb_ask_audit where org_id = 'c7200000-0000-4000-8000-000000000010'),
  encode(sha256(convert_to('ลาป่วยต้องใช้ใบรับรองแพทย์ไหม [ปกปิด]', 'UTF8')), 'hex'),
  'audit stores the redacted question hash'
);
select is(
  (select cited_article_ids::text || refused::text from private.kb_ask_audit where org_id = 'c7200000-0000-4000-8000-000000000010'),
  '{c7200000-0000-4000-8000-000000000040}false',
  'audit stores cited article ids and the refused flag'
);

select * from finish();
rollback;
