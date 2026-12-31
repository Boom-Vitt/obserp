-- Item #334 Slice 1A: pgTAP verification for Obserp Custom Bot Agent Harness
-- Proves private/shared bot governance, role/branch/department ACLs, bot_shared vs user_private
-- memory separation, hard DB non-escalation invariants, audit_log emission, and cross-org isolation.

begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

select ok((select relrowsecurity and relforcerowsecurity from pg_class
           where oid = 'public.stored_attachments'::regclass), 'stored_attachments enforces RLS for the table owner');
select ok((select relrowsecurity and relforcerowsecurity from pg_class
           where oid = 'public.ocr_templates'::regclass), 'ocr_templates enforces RLS for the table owner');

create function pg_temp.bot_id(n integer) returns uuid language sql immutable as $$
  select ('b3341000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.bot_sign_in(n integer) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role','authenticated','aal','aal2','sub',pg_temp.bot_id(n))::text, true);
$$;

-- Users:
-- 1 = Owner of Org A
-- 2 = Member A of Org A (sales, branch 00001, dept 501)
-- 3 = Member B of Org A (warehouse, branch 00002, dept 502)
-- 4 = Owner of Org B (cross-tenant)
insert into auth.users(id) values
  (pg_temp.bot_id(1)), (pg_temp.bot_id(2)), (pg_temp.bot_id(3)), (pg_temp.bot_id(4));
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select gen_random_uuid(), id, 'totp', 'verified', now(), now()
  from auth.users where id in (pg_temp.bot_id(1), pg_temp.bot_id(2), pg_temp.bot_id(3), pg_temp.bot_id(4));

insert into public.organizations(id, name, slug) values
  (pg_temp.bot_id(10), 'Synthetic Bot Org A', 'synthetic-bot-org-a'),
  (pg_temp.bot_id(20), 'Synthetic Bot Org B', 'synthetic-bot-org-b');

insert into public.memberships(org_id, user_id, role) values
  (pg_temp.bot_id(10), pg_temp.bot_id(1), 'owner'),
  (pg_temp.bot_id(10), pg_temp.bot_id(2), 'member'),
  (pg_temp.bot_id(10), pg_temp.bot_id(3), 'member'),
  (pg_temp.bot_id(20), pg_temp.bot_id(4), 'owner');

-- Assign distinct roles in Org A
delete from public.user_roles where org_id in (pg_temp.bot_id(10), pg_temp.bot_id(20));
insert into public.user_roles(org_id, user_id, role_key) values
  (pg_temp.bot_id(10), pg_temp.bot_id(1), 'owner'),
  (pg_temp.bot_id(10), pg_temp.bot_id(2), 'sales'),
  (pg_temp.bot_id(10), pg_temp.bot_id(3), 'warehouse'),
  (pg_temp.bot_id(20), pg_temp.bot_id(4), 'owner');

-- Departments and positions in Org A
insert into public.org_departments(id, org_id, name) values
  (pg_temp.bot_id(501), pg_temp.bot_id(10), 'Sales Dept'),
  (pg_temp.bot_id(502), pg_temp.bot_id(10), 'Warehouse Dept');
insert into public.org_positions(id, org_id, department_id, title, user_id) values
  (pg_temp.bot_id(511), pg_temp.bot_id(10), pg_temp.bot_id(501), 'Sales Rep', pg_temp.bot_id(2)),
  (pg_temp.bot_id(512), pg_temp.bot_id(10), pg_temp.bot_id(502), 'Warehouse Staff', pg_temp.bot_id(3));

-- Branches and employee home_branch in Org A
insert into public.org_branches(org_id, branch_code, name, active) values
  (pg_temp.bot_id(10), '00001', 'สาขา 1', true),
  (pg_temp.bot_id(10), '00002', 'สาขา 2', true);
insert into public.hr_ssf_employees(id, org_id, member_id, employee_code, full_name, ssf_number, hire_date, home_branch) values
  (pg_temp.bot_id(521), pg_temp.bot_id(10), pg_temp.bot_id(2), 'SYN-001', 'Synthetic Employee 2', '0000000000001', date '2025-01-01', '00001'),
  (pg_temp.bot_id(522), pg_temp.bot_id(10), pg_temp.bot_id(3), 'SYN-002', 'Synthetic Employee 3', '0000000000002', date '2025-01-01', '00002');

-- ── 1. Privileges, privacy classification, and schema constraints ───────────────────────────────

select ok(not has_table_privilege('anon', 'public.ai_bots', 'SELECT'), 'anon cannot read ai_bots');
select ok(not has_table_privilege('service_role', 'public.ai_bots', 'SELECT'), 'service_role has no direct select on ai_bots');
select ok(not has_table_privilege('service_role', 'public.ai_bot_acl', 'SELECT'), 'service_role has no direct select on ai_bot_acl');
select ok(not has_table_privilege('service_role', 'public.ai_bot_memories', 'SELECT'), 'service_role has no direct select on ai_bot_memories');
select ok(not has_table_privilege('service_role', 'public.ai_bot_user_prefs', 'SELECT'), 'service_role has no direct select on ai_bot_user_prefs');

select is((
  select count(*) from information_schema.columns c
  left join public.privacy_classification p on p.table_name = c.table_name and p.column_name = c.column_name
  where c.table_schema = 'public'
    and (c.table_name in ('ai_bots','ai_bot_acl','ai_bot_memories','ai_bot_user_prefs','ocr_templates','stored_attachments')
      or (c.table_name in ('agent_conversations','kb_conversations') and c.column_name = 'bot_id'))
    and p.table_name is null
), 0::bigint, 'every new bot harness table/column has a privacy_classification row');

select ok(not has_table_privilege('anon','public.ocr_templates','SELECT')
  and not has_table_privilege('service_role','public.stored_attachments','SELECT'), 'no public or service file/template reads');
-- ── 2. Member A allowlisted access & non-escalation ────────────────────────────────────────

select pg_temp.bot_sign_in(2);
set local role authenticated;

-- Lazy seed default bots works for member (idempotent)
select is(public.seed_default_ai_bots(pg_temp.bot_id(10)), 3, 'seed_default_ai_bots seeds 3 built-in bots');
select is(public.seed_default_ai_bots(pg_temp.bot_id(10)), 0, 'seed_default_ai_bots is idempotent');
select is((select count(*) from public.ai_bots where org_id = pg_temp.bot_id(10) and is_system_default), 3::bigint, 'member sees all 3 org-default bots');

select is((select string_agg(avatar_key, ',' order by slug) from public.ai_bots where is_system_default),
  'kora-fox,luma-owl,orbi-eye', 'fresh defaults have distinct mascots');
select pg_temp.bot_sign_in(1);
select throws_ok($$
  insert into public.ai_bots(org_id,name,avatar_key,visibility,owner_user_id)
  values(pg_temp.bot_id(10),'Bad mascot','unknown','private',pg_temp.bot_id(1))
$$, '23514', null, 'avatar allowlist');
select pg_temp.bot_sign_in(2);
insert into public.ocr_templates(org_id,user_id,name,fields_json,is_shared) values
  (pg_temp.bot_id(10),pg_temp.bot_id(2),'Mine','["total"]',false),
  (pg_temp.bot_id(10),pg_temp.bot_id(2),'Shared','["amount"]',true);
insert into public.stored_attachments(org_id,user_id,filename,mime_type,size_bytes,cas_manifest,blake3,sha256,scan_status,scan_engine)
  values (pg_temp.bot_id(10),pg_temp.bot_id(2),'ok.txt','text/plain',1,'att/test','b','s','clean','test');
select is((select count(*) from public.stored_attachments),1::bigint,'uploader sees metadata');
select throws_ok($$insert into public.stored_attachments(org_id,user_id,filename,mime_type,size_bytes,cas_manifest,blake3,sha256,scan_status,scan_engine)
 values(pg_temp.bot_id(10),pg_temp.bot_id(3),'spoof.txt','text/plain',1,'att/x','b','s','clean','test')$$,
 '42501',null,'uploader cannot spoof owner');
select throws_ok($$insert into public.stored_attachments(org_id,user_id,filename,mime_type,size_bytes,cas_manifest,blake3,sha256,scan_status,scan_engine)
 values(pg_temp.bot_id(10),pg_temp.bot_id(2),'big.txt','text/plain',26214401,'att/x','b','s','clean','test')$$,
 '23514',null,'size over 25 MiB rejected');
select throws_ok($$insert into public.stored_attachments(org_id,user_id,filename,mime_type,size_bytes,cas_manifest,blake3,sha256,scan_status,scan_engine)
 values(pg_temp.bot_id(10),pg_temp.bot_id(2),'dirty.txt','text/plain',1,'att/x','b','s','pending','test')$$,
 '23514',null,'unscanned attachments rejected');
select throws_ok($$update public.ocr_templates set user_id=pg_temp.bot_id(3)$$,
 '42501',null,'template owner immutable');
select lives_ok($$update public.ocr_templates set description='Mine' where not is_shared$$,'owner edits own template');
select throws_ok($$insert into public.ocr_templates(org_id,user_id,name,fields_json)
  values(pg_temp.bot_id(10),pg_temp.bot_id(3),'Spoof','["amount"]')$$,'42501',null,'cannot spoof uploader');
select throws_ok($$insert into public.ocr_templates(org_id,user_id,name,fields_json)
  values(pg_temp.bot_id(10),pg_temp.bot_id(2),'Empty','[]')$$,'23514',null,'fields required');
select pg_temp.bot_sign_in(3);
select is((select count(*) from public.stored_attachments),0::bigint,'peer sees no private attachments');
select is((select string_agg(name, ',') from public.ocr_templates),'Shared','only shared visible to peer');
select is_empty($$delete from public.ocr_templates returning id$$,'peer cannot remove shared template');
select pg_temp.bot_sign_in(4);
select is((select count(*) from public.ocr_templates),0::bigint,'no cross-org shared templates');
select is((select count(*) from public.stored_attachments),0::bigint,'no cross-org files');
select pg_temp.bot_sign_in(1);
select is((select count(*) from public.stored_attachments),1::bigint,'admin can manage files');
delete from public.ocr_templates;
select pg_temp.bot_sign_in(2);
select is((select string_agg(name, ',') from public.ocr_templates),'Mine','admin can only delete shared templates');
delete from public.ocr_templates;
delete from public.stored_attachments;

select pg_temp.bot_sign_in(1);
-- Reject emoji icon_key
select throws_ok($$
  insert into public.ai_bots(org_id, name, icon_key, visibility, owner_user_id)
  values (pg_temp.bot_id(10), 'Emoji Bot', '🤖', 'private', pg_temp.bot_id(1))
$$, '23514', null, 'emoji icon_key is rejected by DB check constraint');

-- Reject credential in soul_md
select throws_ok($$
  insert into public.ai_bots(org_id, name, soul_md, visibility, owner_user_id)
  values (pg_temp.bot_id(10), 'Secret Bot', 'Use ' || 'api_key=' || 'sk-' || repeat('a', 24), 'private', pg_temp.bot_id(1))
$$, '22023', null, 'credential in soul_md is blocked by trigger');

select pg_temp.bot_sign_in(2);
select throws_ok($$insert into public.ai_bots(org_id,name,visibility,owner_user_id)
  values(pg_temp.bot_id(10),'Denied','private',pg_temp.bot_id(2))$$,'42501',null,'member cannot create private bot');
select pg_temp.bot_sign_in(1);
insert into public.ai_bots(id,org_id,name,owner_user_id) values(pg_temp.bot_id(100),pg_temp.bot_id(10),'Assigned',pg_temp.bot_id(1));
insert into public.ai_bot_acl(org_id,bot_id,subject_type,subject_id,access_level)
  values(pg_temp.bot_id(10),pg_temp.bot_id(100),'user',pg_temp.bot_id(2)::text,'use');
select pg_temp.bot_sign_in(2);

-- Member CANNOT publish org/roles/branches bot or set is_system_default
select throws_ok($$
  insert into public.ai_bots(org_id, name, visibility, owner_user_id)
  values (pg_temp.bot_id(10), 'Unauthorized Org Bot', 'org', pg_temp.bot_id(2))
$$, '42501', null, 'member cannot create visibility=org bot');

select throws_ok($$
  insert into public.ai_bots(org_id, name, visibility, owner_user_id)
  values (pg_temp.bot_id(10), 'Unauthorized Role Bot', 'roles', pg_temp.bot_id(2))
$$, '42501', null, 'member cannot create visibility=roles bot');

select throws_ok($$
  update public.ai_bots set visibility = 'org' where id = pg_temp.bot_id(100)
$$, '42501', null, 'member cannot escalate assigned bot to visibility=org');

select throws_ok($$
  insert into public.ai_bot_acl(org_id, bot_id, subject_type, subject_id, access_level)
  values (pg_temp.bot_id(10), pg_temp.bot_id(100), 'role', 'sales', 'use')
$$, '42501', null, 'member cannot insert into ai_bot_acl');

-- Member cannot edit an assigned bot, but pins it, saves & deletes own user_private memory
select throws_ok($$
  update public.ai_bots set name = 'บอทส่วนตัว A (แก้ไข)', revision = revision + 1 where id = pg_temp.bot_id(100)
$$, '42501', null, 'member cannot edit assigned bot');

select lives_ok($$
  insert into public.ai_bot_user_prefs(org_id, bot_id, user_id, pinned, sort_order)
  values (pg_temp.bot_id(10), pg_temp.bot_id(100), pg_temp.bot_id(2), true, 1)
$$, 'member pins assigned bot');

select lives_ok($$
  insert into public.ai_bot_memories(id, org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(200), pg_temp.bot_id(10), pg_temp.bot_id(100), 'user_private', pg_temp.bot_id(2), 'ชอบสรุปแบบหัวข้อย่อย', 'preference', 'auto')
$$, 'member saves auto user_private memory on assigned bot');

select throws_ok($$
  insert into public.ai_bot_memories(org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(10), pg_temp.bot_id(100), 'user_private', pg_temp.bot_id(2), 'password = mysecret', 'fact', 'manual')
$$, '22023', null, 'credential in ai_bot_memories is blocked by trigger');

-- Member CANNOT write bot_shared memory on system default org bot
select throws_ok($$
  insert into public.ai_bot_memories(org_id, bot_id, scope, user_id, content, kind, source)
  select pg_temp.bot_id(10), id, 'bot_shared', null, 'Unauthorized shared memory', 'fact', 'manual'
  from public.ai_bots where org_id = pg_temp.bot_id(10) and slug = 'obserp-general'
$$, '42501', null, 'member cannot insert bot_shared memory on org bot');

-- Member deletes own user_private memory and own pref (via guard_module_action narrow edit mapping)
select lives_ok($$
  delete from public.ai_bot_memories where id = pg_temp.bot_id(200)
$$, 'member deletes own user_private memory without assistant:delete');

select lives_ok($$
  delete from public.ai_bot_user_prefs where org_id = pg_temp.bot_id(10) and bot_id = pg_temp.bot_id(100) and user_id = pg_temp.bot_id(2)
$$, 'member deletes assigned bot user pref without assistant:delete');

-- Re-insert one user_private memory to test cross-user isolation
insert into public.ai_bot_memories(id, org_id, bot_id, scope, user_id, content, kind, source)
values (pg_temp.bot_id(201), pg_temp.bot_id(10), pg_temp.bot_id(100), 'user_private', pg_temp.bot_id(2), 'สรุปยอดขายเป็นรายสัปดาห์', 'preference', 'manual');

-- ── 3. Owner sees every bot but private memory remains private ─────────────────

reset role;
select pg_temp.bot_sign_in(3);
set local role authenticated;
select is((select count(*) from public.ai_bots where id = pg_temp.bot_id(100)), 0::bigint, 'member B cannot read assigned bot');
select is((select count(*) from public.ai_bot_memories where id = pg_temp.bot_id(201)), 0::bigint, 'member B cannot read member A private memory');

reset role;
select pg_temp.bot_sign_in(1);
set local role authenticated;
select is((select count(*) from public.ai_bots where id = pg_temp.bot_id(100)), 1::bigint, 'owner sees assigned bot');
select is((select count(*) from public.ai_bot_memories where id = pg_temp.bot_id(201)), 0::bigint, 'owner cannot read member A user_private memory');

-- ── 4. Owner publishes role, branch, and department scoped bots + ACL + bot_shared memory ─────

-- Hard DB invariant: auto memory can NEVER land in bot_shared even by owner
select lives_ok($$
  insert into public.ai_bots(id, org_id, name, icon_key, soul_md, visibility, owner_user_id)
  values
    (pg_temp.bot_id(101), pg_temp.bot_id(10), 'บอททีมขาย', 'briefcase', 'ช่วยทีมขายตรวจใบเสนอราคา', 'roles', pg_temp.bot_id(1)),
    (pg_temp.bot_id(102), pg_temp.bot_id(10), 'บอทสาขา 1', 'building-2', 'ช่วยงานสาขา 00001', 'branches', pg_temp.bot_id(1)),
    (pg_temp.bot_id(103), pg_temp.bot_id(10), 'บอทแผนกขาย', 'users', 'ช่วยงานแผนกขาย', 'roles', pg_temp.bot_id(1))
$$, 'owner publishes role, branch, and department scoped bots');

select lives_ok($$
  insert into public.ai_bot_acl(org_id, bot_id, subject_type, subject_id, access_level) values
    (pg_temp.bot_id(10), pg_temp.bot_id(101), 'role', 'sales', 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(102), 'branch', '00001', 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(103), 'department', pg_temp.bot_id(501)::text, 'use')
$$, 'owner assigns role, branch, and department ACL entries');

select throws_ok($$
  insert into public.ai_bot_memories(org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(10), pg_temp.bot_id(101), 'bot_shared', null, 'Auto shared forbidden', 'fact', 'auto')
$$, '42501', null, 'RLS blocks source=auto on scope=bot_shared');

reset role;
select throws_ok($$
  insert into public.ai_bot_memories(org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(10), pg_temp.bot_id(101), 'bot_shared', null, 'Auto shared forbidden', 'fact', 'auto')
$$, '23514', null, 'DB check constraint forbids source=auto on scope=bot_shared even bypassing RLS');
select pg_temp.bot_sign_in(1);
set local role authenticated;

select lives_ok($$
  insert into public.ai_bot_memories(id, org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(210), pg_temp.bot_id(10), pg_temp.bot_id(101), 'bot_shared', null, 'เงื่อนไขเครดิตมาตรฐาน 30 วัน', 'fact', 'manual')
$$, 'owner curates manual bot_shared memory');

-- Verify audit_log entries were recorded for ACL and bot_shared memory
reset role;
select cmp_ok((select count(*) from public.audit_log where org_id = pg_temp.bot_id(10) and entity = 'ai_bot_acl'), '>=', 3::bigint, 'ACL writes emit audit_log rows');
select cmp_ok((select count(*) from public.audit_log where org_id = pg_temp.bot_id(10) and entity = 'ai_bot_memory' and entity_id = pg_temp.bot_id(210)), '=', 1::bigint, 'bot_shared memory writes emit audit_log rows');

-- Owner cannot delete system default bots
select pg_temp.bot_sign_in(1);
set local role authenticated;
delete from public.ai_bots where org_id = pg_temp.bot_id(10) and is_system_default;
select is((select count(*) from public.ai_bots where org_id = pg_temp.bot_id(10) and is_system_default), 3::bigint, 'system default bots cannot be deleted');

-- Authorized Member A (sales, branch 00001, dept 501) sees all 3 scoped bots + bot_shared memory, can pin & chat
reset role;
select pg_temp.bot_sign_in(2);
set local role authenticated;
select is((select count(*) from public.ai_bots where id in (pg_temp.bot_id(101), pg_temp.bot_id(102), pg_temp.bot_id(103))), 3::bigint, 'authorized role/branch/dept member sees all 3 scoped bots');
select is((select count(*) from public.ai_bot_memories where id = pg_temp.bot_id(210)), 1::bigint, 'authorized member reads bot_shared memory');
select lives_ok($$
  insert into public.ai_bot_user_prefs(org_id, bot_id, user_id, pinned)
  values (pg_temp.bot_id(10), pg_temp.bot_id(101), pg_temp.bot_id(2), true)
$$, 'non-editor can pin shared bot via ai_bot_user_prefs');
select lives_ok($$
  insert into public.agent_conversations(id, org_id, user_id, bot_id, title, messages)
  values (pg_temp.bot_id(300), pg_temp.bot_id(10), pg_temp.bot_id(2), pg_temp.bot_id(101), 'แชทกับบอทขาย', '[]'::jsonb)
$$, 'member binds agent_conversations.bot_id to authorized bot');
select lives_ok($$
  insert into public.kb_conversations(id, org_id, user_id, bot_id, title)
  values (pg_temp.bot_id(301), pg_temp.bot_id(10), pg_temp.bot_id(2), pg_temp.bot_id(101), 'KB แชทกับบอทขาย')
$$, 'member binds kb_conversations.bot_id to authorized bot');

-- Unauthorized Member B (warehouse, branch 00002, dept 502) gets 0 rows on all 3 scoped bots & their memories
reset role;
select pg_temp.bot_sign_in(3);
set local role authenticated;
select is((select count(*) from public.ai_bots where id in (pg_temp.bot_id(101), pg_temp.bot_id(102), pg_temp.bot_id(103))), 0::bigint, 'unauthorized role/branch/dept member gets 0 rows on scoped bots');
select is((select count(*) from public.ai_bot_memories where id = pg_temp.bot_id(210)), 0::bigint, 'unauthorized member gets 0 rows on scoped bot_shared memory');
select throws_ok($$
  insert into public.ai_bot_user_prefs(org_id, bot_id, user_id, pinned)
  values (pg_temp.bot_id(10), pg_temp.bot_id(101), pg_temp.bot_id(3), true)
$$, '42501', null, 'unauthorized member cannot pin inaccessible bot');

-- ── 5. Cross-org isolation ────────────────────────────────────────────────────────────────────

reset role;
select pg_temp.bot_sign_in(4);
set local role authenticated;
select is((select count(*) from public.ai_bots where org_id = pg_temp.bot_id(10)), 0::bigint, 'foreign-org owner sees 0 rows of Org A bots');
select is((select count(*) from public.ai_bot_acl where org_id = pg_temp.bot_id(10)), 0::bigint, 'foreign-org owner sees 0 rows of Org A ACLs');
select is((select count(*) from public.ai_bot_memories where org_id = pg_temp.bot_id(10)), 0::bigint, 'foreign-org owner sees 0 rows of Org A memories');
select is((select count(*) from public.ai_bot_user_prefs where org_id = pg_temp.bot_id(10)), 0::bigint, 'foreign-org owner sees 0 rows of Org A prefs');
select throws_ok($$
  insert into public.agent_conversations(org_id, user_id, bot_id, title)
  values (pg_temp.bot_id(20), pg_temp.bot_id(4), pg_temp.bot_id(101), 'Cross-org bot bind')
$$, '23503', null, 'composite FK blocks binding foreign org conversation to Org A bot');

-- ── 6. Block #1: non-publisher manage ACL cannot escalate/hijack or curate bot_shared ──────────

reset role;
-- Grant Member A (non-publisher) manage ACL on roles bot 101
insert into public.ai_bot_acl(org_id, bot_id, subject_type, subject_id, access_level)
values (pg_temp.bot_id(10), pg_temp.bot_id(101), 'user', pg_temp.bot_id(2)::text, 'manage');

select pg_temp.bot_sign_in(2);
set local role authenticated;

-- Manage ACL no longer delegates editing.
select throws_ok($$
  update public.ai_bots set name = 'บอททีมขาย (ปรับชื่อ)', revision = revision + 1 where id = pg_temp.bot_id(101)
$$, '42501', null, 'non-publisher with manage ACL cannot edit metadata on roles bot');

-- Cannot escalate roles bot to visibility=org
select throws_ok($$
  update public.ai_bots set visibility = 'org' where id = pg_temp.bot_id(101)
$$, '42501', null, 'non-publisher with manage ACL cannot escalate roles bot to visibility=org');

-- Cannot hijack roles bot to visibility=private with self as owner
select throws_ok($$
  update public.ai_bots set visibility = 'private', owner_user_id = pg_temp.bot_id(2) where id = pg_temp.bot_id(101)
$$, '42501', null, 'non-publisher with manage ACL cannot hijack roles bot to visibility=private');

-- Cannot switch roles bot to visibility=branches or change owner_user_id
select throws_ok($$
  update public.ai_bots set visibility = 'branches' where id = pg_temp.bot_id(101)
$$, '42501', null, 'non-publisher with manage ACL cannot switch roles bot to visibility=branches');

select throws_ok($$
  update public.ai_bots set owner_user_id = pg_temp.bot_id(2) where id = pg_temp.bot_id(101)
$$, '42501', null, 'non-publisher with manage ACL cannot change owner_user_id');

-- Non-publisher with manage ACL CANNOT curate bot_shared memories on shared bot
select throws_ok($$
  insert into public.ai_bot_memories(org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(10), pg_temp.bot_id(101), 'bot_shared', null, 'Non-publisher shared memory attempt', 'fact', 'manual')
$$, '42501', null, 'non-publisher with manage ACL cannot insert bot_shared memory');

-- Non-publisher with manage ACL CANNOT update or delete existing bot_shared memory
update public.ai_bot_memories set content = 'Tampered shared memory' where id = pg_temp.bot_id(210);
delete from public.ai_bot_memories where id = pg_temp.bot_id(210);
select is((select content from public.ai_bot_memories where id = pg_temp.bot_id(210)), 'เงื่อนไขเครดิตมาตรฐาน 30 วัน',
  'non-publisher with manage ACL cannot update or delete existing bot_shared memory');

-- Private bot owner CANNOT write bot_shared memory on assigned bot
select throws_ok($$
  insert into public.ai_bot_memories(org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(10), pg_temp.bot_id(100), 'bot_shared', null, 'Shared memory on private bot forbidden', 'fact', 'manual')
$$, '42501', null, 'private bot owner cannot insert bot_shared memory on private bot');

-- Publisher cannot mutate bot_shared memory scope to user_private (immutable scope)
reset role;
select pg_temp.bot_sign_in(1);
set local role authenticated;
select throws_ok($$
  update public.ai_bot_memories set scope = 'user_private', user_id = pg_temp.bot_id(1) where id = pg_temp.bot_id(210)
$$, '22023', null, 'updating ai_bot_memories.scope is forbidden');

-- Publisher CAN transition shared bot to visibility=private cleanly and back to roles
select lives_ok($$
  update public.ai_bots set visibility = 'private', owner_user_id = pg_temp.bot_id(1) where id = pg_temp.bot_id(101)
$$, 'publisher can transition shared bot to private with self as owner');
select lives_ok($$
  update public.ai_bots set visibility = 'roles' where id = pg_temp.bot_id(101)
$$, 'publisher can transition bot back to roles');

-- ── 7. Block #6: assistant:create-only member & assistant:access-only member rights ───────────

reset role;
insert into auth.users(id) values (pg_temp.bot_id(5)), (pg_temp.bot_id(6)), (pg_temp.bot_id(7));
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select gen_random_uuid(), id, 'totp', 'verified', now(), now()
  from auth.users where id in (pg_temp.bot_id(5), pg_temp.bot_id(6), pg_temp.bot_id(7));

insert into public.organizations(id, name, slug) values
  (pg_temp.bot_id(30), 'Synthetic Bot Org C', 'synthetic-bot-org-c');

insert into public.roles(key, name_en, name_th, base_role, position, org_id) values
  ('custom_bot_create_only', 'Bot Create Only', 'สร้างบอทเท่านั้น', 'member', 31001, pg_temp.bot_id(10)),
  ('custom_bot_access_only', 'Bot Access Only', 'เข้าใช้บอทเท่านั้น', 'member', 31002, pg_temp.bot_id(30)),
  ('custom_bot_approver', 'Bot Approver', 'ผู้อนุมัติบอท', 'member', 31003, pg_temp.bot_id(10));

insert into public.role_permissions(role_key, permission_key) values
  ('custom_bot_create_only', 'assistant:access'),
  ('custom_bot_create_only', 'assistant:create'),
  ('custom_bot_access_only', 'assistant:access'),
  ('custom_bot_approver', 'assistant:access'),
  ('custom_bot_approver', 'assistant:create'),
  ('custom_bot_approver', 'assistant:approve');

insert into public.memberships(org_id, user_id, role) values
  (pg_temp.bot_id(10), pg_temp.bot_id(5), 'member'),
  (pg_temp.bot_id(30), pg_temp.bot_id(6), 'member'),
  (pg_temp.bot_id(10), pg_temp.bot_id(7), 'member');

delete from public.user_roles where user_id in (pg_temp.bot_id(5), pg_temp.bot_id(6), pg_temp.bot_id(7));
insert into public.user_roles(org_id, user_id, role_key) values
  (pg_temp.bot_id(10), pg_temp.bot_id(5), 'custom_bot_create_only'),
  (pg_temp.bot_id(30), pg_temp.bot_id(6), 'custom_bot_access_only'),
  (pg_temp.bot_id(10), pg_temp.bot_id(7), 'custom_bot_approver');

-- Member 6 (ONLY assistant:access): can lazy-seed defaults in Org C and pin/unpin own prefs
select pg_temp.bot_sign_in(6);
set local role authenticated;
select is(public.seed_default_ai_bots(pg_temp.bot_id(30)), 3, 'assistant:access-only member can lazy-seed default bots');
select lives_ok($$
  insert into public.ai_bot_user_prefs(org_id, bot_id, user_id, pinned, sort_order)
  select pg_temp.bot_id(30), id, pg_temp.bot_id(6), true, 1
  from public.ai_bots where org_id = pg_temp.bot_id(30) and slug = 'obserp-general'
$$, 'assistant:access-only member can pin readable bot');
select lives_ok($$
  update public.ai_bot_user_prefs set pinned = false where org_id = pg_temp.bot_id(30) and user_id = pg_temp.bot_id(6)
$$, 'assistant:access-only member can update assigned bot pin pref');
select lives_ok($$
  delete from public.ai_bot_user_prefs where org_id = pg_temp.bot_id(30) and user_id = pg_temp.bot_id(6)
$$, 'assistant:access-only member can delete assigned bot pin pref');

-- Member 5 (ONLY assistant:access + assistant:create, NO edit/delete): full own private lifecycle
reset role;
select pg_temp.bot_sign_in(5);
set local role authenticated;

select ok(not private.has_module_action(pg_temp.bot_id(10), 'assistant', 'edit'), 'create-only member lacks assistant:edit');
select ok(not private.has_module_action(pg_temp.bot_id(10), 'assistant', 'delete'), 'create-only member lacks assistant:delete');

select throws_ok($$
  insert into public.ai_bots(id, org_id, name, icon_key, soul_md, visibility, owner_user_id)
  values (pg_temp.bot_id(105), pg_temp.bot_id(10), 'บอทส่วนตัว CreateOnly', 'bot', 'ช่วยสรุปงาน', 'private', pg_temp.bot_id(5))
$$, '42501', null, 'create-only member cannot create private bots');

select pg_temp.bot_sign_in(1);
insert into public.ai_bots(id,org_id,name,visibility) values(pg_temp.bot_id(105),pg_temp.bot_id(10),'Assigned','org');
select pg_temp.bot_sign_in(5);
select lives_ok($$
  insert into public.ai_bot_memories(id, org_id, bot_id, scope, user_id, content, kind, source)
  values (pg_temp.bot_id(205), pg_temp.bot_id(10), pg_temp.bot_id(105), 'user_private', pg_temp.bot_id(5), 'จำว่าตอบสั้น ๆ ไม่เกิน 3 ข้อ', 'preference', 'manual')
$$, 'create-only member inserts own user_private memory');

select lives_ok($$
  update public.ai_bot_memories set content = 'จำว่าตอบสั้น ๆ ไม่เกิน 5 ข้อ', revision = revision + 1 where id = pg_temp.bot_id(205)
$$, 'create-only member updates own user_private memory without assistant:edit');

select lives_ok($$
  insert into public.ai_bot_user_prefs(org_id, bot_id, user_id, pinned, sort_order)
  values (pg_temp.bot_id(10), pg_temp.bot_id(105), pg_temp.bot_id(5), true, 1)
$$, 'create-only member inserts assigned bot pin pref');

select lives_ok($$
  update public.ai_bot_user_prefs set pinned = false where org_id = pg_temp.bot_id(10) and bot_id = pg_temp.bot_id(105) and user_id = pg_temp.bot_id(5)
$$, 'create-only member updates assigned bot pin pref without assistant:edit');

select lives_ok($$
  delete from public.ai_bot_user_prefs where org_id = pg_temp.bot_id(10) and bot_id = pg_temp.bot_id(105) and user_id = pg_temp.bot_id(5)
$$, 'create-only member deletes assigned bot pin pref without assistant:delete');

select lives_ok($$
  delete from public.ai_bot_memories where id = pg_temp.bot_id(205)
$$, 'create-only member deletes own user_private memory without assistant:delete');

select throws_ok($$
  delete from public.ai_bots where id = pg_temp.bot_id(105)
$$, '42501',null,'create-only member cannot delete assigned bot');

-- ── 8. Block #5: authorized IT + ai_bot_acl_subjects RPC ─────────────

reset role;
insert into public.org_sites(org_id, site_code, name)
values (pg_temp.bot_id(10), 'SITE-BKK', 'Bangkok Site');
insert into public.hospital_department_catalog(org_id, department_code, name)
values (pg_temp.bot_id(10), 'DEPT-OPS', 'Operations Dept');
select pg_temp.bot_sign_in(1);
insert into public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes)
values (pg_temp.bot_id(10), pg_temp.bot_id(2), 'sales', array['SITE-BKK'], array['DEPT-OPS']);
select pg_temp.bot_sign_in(3);
update public.staff_role_bindings set active = true, approved_by = auth.uid()
where org_id = pg_temp.bot_id(10) and user_id = pg_temp.bot_id(2) and role_key = 'sales';

-- Non-publisher member 2 cannot call ai_bot_acl_subjects
select pg_temp.bot_sign_in(2);
set local role authenticated;
select throws_ok($$
  select public.ai_bot_acl_subjects(pg_temp.bot_id(10))
$$, '42501', null, 'non-publisher cannot call ai_bot_acl_subjects');

-- Cross-org owner 4 cannot call ai_bot_acl_subjects for Org A
reset role;
select pg_temp.bot_sign_in(4);
set local role authenticated;
select throws_ok($$
  select public.ai_bot_acl_subjects(pg_temp.bot_id(10))
$$, '42501', null, 'foreign-org owner cannot call ai_bot_acl_subjects for Org A');

-- Approval alone does not delegate governance. Authorized IT can manage bots.
reset role;
select pg_temp.bot_sign_in(7);
set local role authenticated;

select ok(not private.is_org_staff(pg_temp.bot_id(10)), 'approver 7 is not org staff');
select throws_ok($$select public.ai_bot_acl_subjects(pg_temp.bot_id(10))$$,'42501',null,'approval does not grant ACL access');
reset role;
select pg_temp.bot_sign_in(1);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.bot_id(10),pg_temp.bot_id(7),'technology_ops');
select pg_temp.bot_sign_in(7);
set local role authenticated;
select lives_ok($$
  insert into public.ai_bots(id, org_id, name, icon_key, soul_md, visibility, owner_user_id)
  values (pg_temp.bot_id(107), pg_temp.bot_id(10), 'บอทอนุมัติโดย Approver', 'shield', 'ช่วยตรวจเอกสารตามสิทธิ์', 'roles', pg_temp.bot_id(7))
$$, 'authorized IT can publish a roles bot');

select ok(
  (public.ai_bot_acl_subjects(pg_temp.bot_id(10))->'users') @> to_jsonb(pg_temp.bot_id(2)::text)
  and (public.ai_bot_acl_subjects(pg_temp.bot_id(10))->'roles') @> '"sales"'::jsonb
  and (public.ai_bot_acl_subjects(pg_temp.bot_id(10))->'branches') @> '"00001"'::jsonb
  and (public.ai_bot_acl_subjects(pg_temp.bot_id(10))->'branches') @> '"SITE-BKK"'::jsonb
  and (public.ai_bot_acl_subjects(pg_temp.bot_id(10))->'departments') @> to_jsonb(pg_temp.bot_id(501)::text)
  and (public.ai_bot_acl_subjects(pg_temp.bot_id(10))->'departments') @> '"DEPT-OPS"'::jsonb,
  'authorized IT reads valid user/role/branch/department subjects via ai_bot_acl_subjects'
);

select throws_ok($$
  insert into public.ai_bot_acl(org_id, bot_id, subject_type, subject_id, access_level) values
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'user', pg_temp.bot_id(2)::text, 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'role', 'sales', 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'branch', 'SITE-BKK', 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'department', 'DEPT-OPS', 'use')
$$, '42501', null, 'IT cannot grant ACL entries even when it created the draft');
select pg_temp.bot_sign_in(1);
select lives_ok($$
  insert into public.ai_bot_acl(org_id, bot_id, subject_type, subject_id, access_level) values
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'user', pg_temp.bot_id(2)::text, 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'role', 'sales', 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'branch', 'SITE-BKK', 'use'),
    (pg_temp.bot_id(10), pg_temp.bot_id(107), 'department', 'DEPT-OPS', 'use')
$$, 'owner writes ACL entries for user/role/branch/department');

select pg_temp.bot_sign_in(7);
select is_empty($$delete from public.ai_bot_acl where org_id=pg_temp.bot_id(10) and bot_id=pg_temp.bot_id(107) returning id$$,'IT cannot withdraw owner grants');
select pg_temp.bot_sign_in(1);
select lives_ok($$
  delete from public.ai_bot_acl where org_id = pg_temp.bot_id(10) and bot_id = pg_temp.bot_id(107)
$$, 'owner removes ACL entries');

-- ── 9. Deleting assigned bot & ON DELETE SET NULL (bot_id) preserves conversations ─────────

reset role;
select pg_temp.bot_sign_in(1);
set local role authenticated;
select lives_ok($$
  delete from public.ai_bots where id = pg_temp.bot_id(100)
$$, 'owner deletes assigned bot');
select is((select count(*) from public.ai_bot_memories where id = pg_temp.bot_id(201)), 0::bigint, 'deleting bot cascades its memories');

reset role;
select pg_temp.bot_sign_in(1);
set local role authenticated;
select lives_ok($$
  delete from public.ai_bots where id = pg_temp.bot_id(101)
$$, 'owner deletes non-system shared bot');

reset role;
select is((select count(*) from public.agent_conversations where id = pg_temp.bot_id(300) and org_id = pg_temp.bot_id(10) and bot_id is null), 1::bigint,
  'deleting bot sets agent_conversations.bot_id null while keeping org_id and row');
select is((select count(*) from public.kb_conversations where id = pg_temp.bot_id(301) and org_id = pg_temp.bot_id(10) and bot_id is null), 1::bigint,
  'deleting bot sets kb_conversations.bot_id null while keeping org_id and row');

select * from finish();
rollback;
