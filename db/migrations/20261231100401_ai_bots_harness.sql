-- Item #334 Slice 1A: Obserp Custom Bot Agent Harness Backend.
-- Creates public.ai_bots, public.ai_bot_acl, public.ai_bot_memories, and public.ai_bot_user_prefs
-- with InitPlan RLS, hard non-escalation invariants, audit triggers, privacy classifications,
-- and nullable bot_id links on agent_conversations and kb_conversations.
-- Legacy public.agent_definitions and agent_conversations.agent_id remain untouched.

begin;

-- Extend credential guard to read either content (memories/proposals) or soul_md (ai_bots).
create or replace function private.validate_agent_memory_content()
returns trigger language plpgsql set search_path = '' as $$
declare
  payload jsonb := to_jsonb(new);
  checked text := coalesce(payload->>'content', payload->>'soul_md', '');
begin
  if checked ~* '(api[_ -]?key|password|secret|token|cookie|รหัสผ่าน|รหัสลับ|-----BEGIN [A-Z ]*PRIVATE KEY-----|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{20,})' then
    raise exception 'Do not store credentials in agent memory' using errcode = '22023';
  end if;
  return new;
end $$;
revoke all on function private.validate_agent_memory_content() from public, anon, authenticated, service_role;

-- ── Core tables ─────────────────────────────────────────────────────────────────────────────────

create table public.ai_bots (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  slug text check (slug is null or (length(btrim(slug)) between 1 and 80 and slug ~ '^[a-z0-9][a-z0-9_-]*$')),
  name text not null check (length(btrim(name)) between 1 and 80),
  description text not null default '' check (length(description) <= 500),
  icon_key text not null default 'bot' check (icon_key in (
    'bot','sparkles','book-open','briefcase','building-2','shield',
    'calculator','package','users','stethoscope','database','cpu','file-text','monogram'
  )),
  color_hex text not null default '#2563EB' check (color_hex ~ '^#[0-9A-Fa-f]{6}$'),
  soul_md text not null default '' check (length(soul_md) <= 16000),
  model_id text check (model_id is null or length(btrim(model_id)) between 1 and 200),
  visibility text not null default 'private' check (visibility in ('private','roles','branches','org')),
  owner_user_id uuid references auth.users(id) on delete set null,
  is_system_default boolean not null default false,
  tools_json jsonb not null default '[]'::jsonb check (jsonb_typeof(tools_json) = 'array' and jsonb_array_length(tools_json) <= 64),
  rag_scope_json jsonb not null default '{}'::jsonb check (jsonb_typeof(rag_scope_json) = 'object' and octet_length(rag_scope_json::text) <= 8192),
  memory_enabled boolean not null default true,
  archived_at timestamptz,
  revision integer not null default 0 check (revision >= 0),
  created_by uuid default auth.uid() references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  check (visibility <> 'private' or owner_user_id is not null),
  check (not is_system_default or visibility = 'org')
);
create unique index ai_bots_org_slug_uidx on public.ai_bots(org_id, slug) where slug is not null;
create index ai_bots_org_visibility_idx on public.ai_bots(org_id, visibility, updated_at desc) where archived_at is null;
create index ai_bots_owner_user_id_idx on public.ai_bots(owner_user_id);
create index ai_bots_created_by_idx on public.ai_bots(created_by);
create trigger set_updated_at before update on public.ai_bots for each row execute function public.set_updated_at();
create trigger ai_bots_soul_guard before insert or update of soul_md on public.ai_bots
  for each row execute function private.validate_agent_memory_content();

-- Prevent non-publishers from changing visibility/ownership and forbid mutating is_system_default.
create or replace function private.guard_ai_bot_governance()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if (select auth.uid()) is null or (select auth.role()) = 'service_role'
     or current_setting('role', true) is distinct from 'authenticated' then
    return new;
  end if;
  if new.is_system_default is distinct from old.is_system_default then
    raise exception 'System default status cannot be changed' using errcode = '42501';
  end if;
  if new.visibility is distinct from old.visibility
     or new.owner_user_id is distinct from old.owner_user_id then
    if not (private.is_org_staff(old.org_id) or private.has_module_action(old.org_id, 'assistant', 'approve')) then
      raise exception 'Bot publisher permission required to change visibility or ownership' using errcode = '42501';
    end if;
  end if;
  return new;
end $$;
revoke all on function private.guard_ai_bot_governance() from public, anon, authenticated, service_role;
create trigger ai_bots_governance_guard before update on public.ai_bots
  for each row execute function private.guard_ai_bot_governance();

create table public.ai_bot_acl (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  bot_id uuid not null,
  subject_type text not null check (subject_type in ('role','branch','department','user')),
  subject_id text not null check (length(btrim(subject_id)) between 1 and 120),
  access_level text not null default 'use' check (access_level in ('use','manage')),
  created_by uuid default auth.uid() references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique (org_id, bot_id, subject_type, subject_id),
  foreign key (org_id, bot_id) references public.ai_bots(org_id, id) on delete cascade
);
create index ai_bot_acl_org_bot_idx on public.ai_bot_acl(org_id, bot_id);
create index ai_bot_acl_subject_idx on public.ai_bot_acl(org_id, subject_type, subject_id);
create index ai_bot_acl_created_by_idx on public.ai_bot_acl(created_by);

create table public.ai_bot_memories (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  bot_id uuid not null,
  scope text not null check (scope in ('bot_shared','user_private')),
  user_id uuid references auth.users(id) on delete cascade,
  content text not null check (length(btrim(content)) between 1 and 1000),
  kind text not null default 'fact' check (kind in ('fact','preference','decision')),
  source text not null default 'manual' check (source in ('manual','auto')),
  subject_key text not null default '' check (length(subject_key) <= 120),
  confidence numeric not null default 1 check (confidence between 0 and 1),
  valid_to timestamptz,
  superseded_by uuid,
  revision integer not null default 0 check (revision >= 0),
  created_by uuid default auth.uid() references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  check ((scope = 'user_private' and user_id is not null) or (scope = 'bot_shared' and user_id is null)),
  check (source <> 'auto' or scope = 'user_private'),
  foreign key (org_id, bot_id) references public.ai_bots(org_id, id) on delete cascade,
  foreign key (org_id, superseded_by) references public.ai_bot_memories(org_id, id) on delete set null (superseded_by)
);
create index ai_bot_memories_org_bot_scope_idx on public.ai_bot_memories(org_id, bot_id, scope, updated_at desc);
create index ai_bot_memories_user_id_idx on public.ai_bot_memories(user_id);
create index ai_bot_memories_created_by_idx on public.ai_bot_memories(created_by);
create index ai_bot_memories_org_superseded_by_idx on public.ai_bot_memories(org_id, superseded_by);
create trigger set_updated_at before update on public.ai_bot_memories for each row execute function public.set_updated_at();
create trigger ai_bot_memory_content_guard before insert or update of content on public.ai_bot_memories
  for each row execute function private.validate_agent_memory_content();

-- Bot memory scope, bot_id, and user_id are immutable after creation.
create or replace function private.guard_ai_bot_memory_immutable()
returns trigger language plpgsql set search_path = '' as $$
begin
  if new.scope is distinct from old.scope
     or new.bot_id is distinct from old.bot_id
     or new.user_id is distinct from old.user_id then
    raise exception 'Bot memory scope, bot_id, and user_id are immutable' using errcode = '22023';
  end if;
  return new;
end $$;
revoke all on function private.guard_ai_bot_memory_immutable() from public, anon, authenticated, service_role;
create trigger ai_bot_memory_immutable_guard before update on public.ai_bot_memories
  for each row execute function private.guard_ai_bot_memory_immutable();

create table public.ai_bot_user_prefs (
  org_id uuid not null references public.organizations(id) on delete cascade,
  bot_id uuid not null,
  user_id uuid not null default auth.uid() references auth.users(id) on delete cascade,
  pinned boolean not null default false,
  sort_order integer not null default 0,
  updated_at timestamptz not null default now(),
  primary key (org_id, bot_id, user_id),
  foreign key (org_id, bot_id) references public.ai_bots(org_id, id) on delete cascade
);
create index ai_bot_user_prefs_org_bot_idx on public.ai_bot_user_prefs(org_id, bot_id);
create index ai_bot_user_prefs_user_id_idx on public.ai_bot_user_prefs(user_id);
create trigger set_updated_at before update on public.ai_bot_user_prefs for each row execute function public.set_updated_at();

-- Nullable bot_id bindings on conversation tables (legacy agent_id remains untouched).
alter table public.agent_conversations add column bot_id uuid;
alter table public.agent_conversations add constraint agent_conversations_org_bot_fkey
  foreign key (org_id, bot_id) references public.ai_bots(org_id, id) on delete set null (bot_id);
create index agent_conversations_org_bot_idx on public.agent_conversations(org_id, bot_id);

alter table public.kb_conversations add column bot_id uuid;
alter table public.kb_conversations add constraint kb_conversations_org_bot_fkey
  foreign key (org_id, bot_id) references public.ai_bots(org_id, id) on delete set null (bot_id);
create index kb_conversations_org_bot_idx on public.kb_conversations(org_id, bot_id);

-- ── InitPlan RLS helpers ────────────────────────────────────────────────────────────────────────

create or replace function private.ai_bot_publisher_org_ids()
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(o.org_id), '{}'::uuid[])
  from unnest(private.member_org_ids()) o(org_id)
  where private.is_org_staff(o.org_id)
     or private.has_module_action(o.org_id, 'assistant', 'approve');
$$;
revoke all on function private.ai_bot_publisher_org_ids() from public, anon, service_role;
grant execute on function private.ai_bot_publisher_org_ids() to authenticated;

create or replace function private.ai_bot_access_ids(p_mode text default 'read')
returns uuid[] language sql stable security definer set search_path = '' as $$
  with my_orgs as (
    select unnest(private.member_org_ids()) as org_id
  ),
  my_pub_orgs as (
    select unnest(private.ai_bot_publisher_org_ids()) as org_id
  ),
  my_subjects as (
    select o.org_id, 'user'::text as subject_type, (select auth.uid())::text as subject_id
    from my_orgs o where (select auth.uid()) is not null
    union
    select m.org_id, 'role'::text, m.role::text
    from public.memberships m
    join my_orgs o on o.org_id = m.org_id
    where m.user_id = (select auth.uid()) and m.deactivated_at is null
    union
    select ur.org_id, 'role'::text, ur.role_key
    from public.user_roles ur
    join my_orgs o on o.org_id = ur.org_id
    where ur.user_id = (select auth.uid())
      and not exists (
        select 1 from public.staff_role_bindings sb
        where sb.org_id = ur.org_id and sb.user_id = ur.user_id and sb.role_key = ur.role_key and sb.active is false
      )
    union
    select e.org_id, 'branch'::text, e.home_branch
    from public.hr_ssf_employees e
    join my_orgs o on o.org_id = e.org_id
    where e.member_id = (select auth.uid())
      and (e.termination_date is null or e.termination_date > current_date)
      and e.home_branch is not null
    union
    select sb.org_id, 'branch'::text, sc
    from public.staff_role_bindings sb
    join my_orgs o on o.org_id = sb.org_id
    cross join lateral unnest(sb.site_codes) sc
    where sb.user_id = (select auth.uid()) and sb.active
    union
    select p.org_id, 'department'::text, p.department_id::text
    from public.org_positions p
    join my_orgs o on o.org_id = p.org_id
    where p.user_id = (select auth.uid()) and p.department_id is not null
    union
    select sb.org_id, 'department'::text, dc
    from public.staff_role_bindings sb
    join my_orgs o on o.org_id = sb.org_id
    cross join lateral unnest(sb.department_codes) dc
    where sb.user_id = (select auth.uid()) and sb.active
  )
  select coalesce(array_agg(b.id), '{}'::uuid[])
  from public.ai_bots b
  join my_orgs o on o.org_id = b.org_id
  where case p_mode
    when 'read' then
      (b.visibility = 'private' and b.owner_user_id = (select auth.uid()))
      or (b.visibility = 'org')
      or (b.visibility in ('roles', 'branches') and (
        b.org_id in (select org_id from my_pub_orgs)
        or exists (
          select 1 from public.ai_bot_acl a
          join my_subjects s on s.org_id = a.org_id and s.subject_type = a.subject_type and s.subject_id = a.subject_id
          where a.org_id = b.org_id and a.bot_id = b.id
        )
      ))
    when 'manage' then
      (b.visibility = 'private' and b.owner_user_id = (select auth.uid()))
      or (b.visibility <> 'private' and (
        b.org_id in (select org_id from my_pub_orgs)
        or (not b.is_system_default and exists (
          select 1 from public.ai_bot_acl a
          join my_subjects s on s.org_id = a.org_id and s.subject_type = a.subject_type and s.subject_id = a.subject_id
          where a.org_id = b.org_id and a.bot_id = b.id and a.access_level = 'manage'
        ))
      ))
    when 'manage_private' then
      b.visibility = 'private' and b.owner_user_id = (select auth.uid())
    when 'manage_roles' then
      b.visibility = 'roles' and not b.is_system_default and (
        b.org_id in (select org_id from my_pub_orgs)
        or exists (
          select 1 from public.ai_bot_acl a
          join my_subjects s on s.org_id = a.org_id and s.subject_type = a.subject_type and s.subject_id = a.subject_id
          where a.org_id = b.org_id and a.bot_id = b.id and a.access_level = 'manage'
        )
      )
    when 'manage_branches' then
      b.visibility = 'branches' and not b.is_system_default and (
        b.org_id in (select org_id from my_pub_orgs)
        or exists (
          select 1 from public.ai_bot_acl a
          join my_subjects s on s.org_id = a.org_id and s.subject_type = a.subject_type and s.subject_id = a.subject_id
          where a.org_id = b.org_id and a.bot_id = b.id and a.access_level = 'manage'
        )
      )
    when 'manage_org' then
      b.visibility = 'org' and not b.is_system_default and (
        b.org_id in (select org_id from my_pub_orgs)
        or exists (
          select 1 from public.ai_bot_acl a
          join my_subjects s on s.org_id = a.org_id and s.subject_type = a.subject_type and s.subject_id = a.subject_id
          where a.org_id = b.org_id and a.bot_id = b.id and a.access_level = 'manage'
        )
      )
    when 'curate_shared' then
      b.visibility <> 'private' and b.org_id in (select org_id from my_pub_orgs)
    else false
  end;
$$;
revoke all on function private.ai_bot_access_ids(text) from public, anon, service_role;
grant execute on function private.ai_bot_access_ids(text) to authenticated;

-- Minimal org-scoped ACL subject validation helper for AI bot publishers (staff or assistant:approve).
-- Returns valid subject IDs (no names/emails/PII) matching private.ai_bot_access_ids subject sources.
create or replace function public.ai_bot_acl_subjects(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
begin
  if (select auth.uid()) is null or p_org_id is null
     or not private.session_assurance_allowed()
     or p_org_id = any(private.sso_blocked_org_ids())
     or not private.is_org_member(p_org_id)
     or not (private.is_org_staff(p_org_id) or private.has_module_action(p_org_id, 'assistant', 'approve')) then
    raise exception 'Bot publisher permission required' using errcode = '42501';
  end if;

  return jsonb_build_object(
    'users', coalesce((
      select jsonb_agg(distinct m.user_id::text order by m.user_id::text)
      from public.memberships m
      where m.org_id = p_org_id and m.deactivated_at is null
    ), '[]'::jsonb),
    'roles', coalesce((
      select jsonb_agg(distinct r.key order by r.key)
      from public.roles r
      where r.org_id is null or r.org_id = p_org_id
    ), '[]'::jsonb),
    'branches', coalesce((
      select jsonb_agg(distinct b.code order by b.code)
      from (
        select ob.branch_code as code
        from public.org_branches ob
        where ob.org_id = p_org_id and ob.branch_code is not null and btrim(ob.branch_code) <> ''
        union
        select os.site_code as code
        from public.org_sites os
        where os.org_id = p_org_id and os.site_code is not null and btrim(os.site_code) <> ''
        union
        select sc as code
        from public.staff_role_bindings sb
        cross join lateral unnest(sb.site_codes) sc
        where sb.org_id = p_org_id and sb.active and sc is not null and btrim(sc) <> ''
      ) b
    ), '[]'::jsonb),
    'departments', coalesce((
      select jsonb_agg(distinct d.code order by d.code)
      from (
        select od.id::text as code
        from public.org_departments od
        where od.org_id = p_org_id
        union
        select hdc.department_code as code
        from public.hospital_department_catalog hdc
        where hdc.org_id = p_org_id and hdc.department_code is not null and btrim(hdc.department_code) <> ''
        union
        select dc as code
        from public.staff_role_bindings sb
        cross join lateral unnest(sb.department_codes) dc
        where sb.org_id = p_org_id and sb.active and dc is not null and btrim(dc) <> ''
      ) d
    ), '[]'::jsonb)
  );
end $$;
revoke all on function public.ai_bot_acl_subjects(uuid) from public, anon, service_role;
grant execute on function public.ai_bot_acl_subjects(uuid) to authenticated;

-- Idempotent lazy seeder for the 3 built-in system default bots per workspace.
create or replace function public.seed_default_ai_bots(p_org_id uuid)
returns integer language plpgsql security definer set search_path = '' as $$
declare
  inserted_count integer := 0;
begin
  if (select auth.uid()) is null or p_org_id is null
     or not private.is_org_member(p_org_id)
     or not private.has_module_action(p_org_id, 'assistant', 'access') then
    raise exception 'Assistant access required' using errcode = '42501';
  end if;

  with seeded as (
    insert into public.ai_bots (
      org_id, slug, name, description, icon_key, color_hex, soul_md,
      visibility, owner_user_id, is_system_default, tools_json, rag_scope_json, memory_enabled, created_by
    ) values
      (
        p_org_id,
        'obserp-general',
        'ผู้ช่วยกลาง obserp',
        'ผู้ช่วย AI ประจำองค์กรสำหรับคำถามทั่วไป สรุปเอกสาร และค้นหาข้อมูลตามสิทธิ์ผู้ใช้',
        'sparkles',
        '#2563EB',
        'ช่วยตอบคำถามทั่วไปขององค์กร สรุปเอกสาร และช่วยงานประจำวันอย่างกระชับ ชัดเจน และอ้างอิงเฉพาะข้อมูลที่ผู้ใช้มีสิทธิ์เข้าถึง',
        'org',
        null,
        true,
        '["search_knowledge_rag","recall_memory","save_memory","forget_memory","think","propose_reminder"]'::jsonb,
        '{"include_kb":true,"include_erp":true,"include_graph_hops":1}'::jsonb,
        true,
        null
      ),
      (
        p_org_id,
        'knowledge-sop',
        'คลังความรู้ & SOP',
        'ผู้ช่วยค้นหาคู่มือ นโยบาย และ SOP ที่เผยแพร่ในองค์กรพร้อมอ้างอิงแหล่งที่มา',
        'book-open',
        '#0D9488',
        'เน้นค้นหาและตอบคำถามจากคู่มือ นโยบาย และ SOP ที่เผยแพร่ในองค์กรเท่านั้น หากไม่พบข้อมูลในคลังความรู้ให้แจ้งอย่างตรงไปตรงมา',
        'org',
        null,
        true,
        '["search_knowledge_rag","search_hospital_sop","recall_memory","save_memory","forget_memory","think"]'::jsonb,
        '{"include_kb":true,"include_erp":false,"p_source_kinds":["kb_article","note"],"include_graph_hops":0}'::jsonb,
        true,
        null
      ),
      (
        p_org_id,
        'erp-assistant',
        'ผู้ช่วยงาน ERP',
        'ผู้ช่วยตรวจสอบตัวเลขการเงิน คลังสินค้า การจัดซื้อ และงานประจำวันตามสิทธิ์ที่ได้รับ',
        'briefcase',
        '#4F46E5',
        'ช่วยตรวจสอบตัวเลขและสถานะงาน ERP เช่น การเงิน ใบแจ้งหนี้ สต็อกสินค้า การจัดซื้อ และช่วยร่างรายการเพื่อรอผู้มีอำนาจยืนยันตามสิทธิ์ของผู้ใช้เท่านั้น',
        'org',
        null,
        true,
        '["get_finance_overview","list_invoices","list_expenses","list_purchase_orders","list_purchase_requisitions","list_vendors","list_leave_requests","observe_sales_team","observe_crm_inbox","list_team_activity","list_inventory_products","search_knowledge_rag","get_erp_suite_overview","get_dynamic_orm_overview","propose_erp_action","propose_reminder","recall_memory","save_memory","forget_memory","think"]'::jsonb,
        '{"include_kb":true,"include_erp":true,"include_graph_hops":1}'::jsonb,
        true,
        null
      )
    on conflict (org_id, slug) where slug is not null do nothing
    returning id
  )
  select count(*)::integer into inserted_count from seeded;
  return inserted_count;
end $$;
revoke all on function public.seed_default_ai_bots(uuid) from public, anon, service_role;
grant execute on function public.seed_default_ai_bots(uuid) to authenticated;

-- ── Audit triggers for ACL changes and bot_shared memory curation ───────────────────────────────

create or replace function private.audit_ai_bot_change()
returns trigger language plpgsql security definer set search_path = '' as $$
declare
  v_org uuid;
  v_entity text;
  v_entity_id uuid;
  v_action text := lower(tg_op);
  v_summary text;
  v_meta jsonb;
begin
  if (select auth.uid()) is null then
    if tg_op = 'DELETE' then return old; end if;
    return new;
  end if;

  if tg_table_name = 'ai_bot_acl' then
    v_entity := 'ai_bot_acl';
    if tg_op = 'DELETE' then
      v_org := old.org_id;
      v_entity_id := old.bot_id;
      v_summary := 'Removed bot ACL entry (' || old.subject_type || ')';
      v_meta := jsonb_build_object('bot_id', old.bot_id, 'subject_type', old.subject_type, 'subject_id', old.subject_id, 'access_level', old.access_level);
    else
      v_org := new.org_id;
      v_entity_id := new.bot_id;
      v_summary := 'Updated bot ACL entry (' || new.subject_type || ':' || new.access_level || ')';
      v_meta := jsonb_build_object('bot_id', new.bot_id, 'subject_type', new.subject_type, 'subject_id', new.subject_id, 'access_level', new.access_level);
    end if;
    insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (v_org, (select auth.uid()), v_entity, v_entity_id, v_action, v_summary, v_meta);
  elsif tg_table_name = 'ai_bot_memories' then
    if (tg_op = 'DELETE' and old.scope = 'bot_shared')
       or (tg_op = 'INSERT' and new.scope = 'bot_shared')
       or (tg_op = 'UPDATE' and (old.scope = 'bot_shared' or new.scope = 'bot_shared')) then
      v_entity := 'ai_bot_memory';
      if tg_op = 'DELETE' then
        v_org := old.org_id;
        v_entity_id := old.id;
        v_summary := 'Deleted shared bot memory';
        v_meta := jsonb_build_object('bot_id', old.bot_id, 'scope', old.scope, 'kind', old.kind);
      else
        v_org := new.org_id;
        v_entity_id := new.id;
        v_summary := case when tg_op = 'INSERT' then 'Added shared bot memory' else 'Updated shared bot memory' end;
        v_meta := jsonb_build_object('bot_id', new.bot_id, 'scope', new.scope, 'kind', new.kind, 'revision', new.revision);
        if tg_op = 'UPDATE' and old.scope is distinct from new.scope then
          v_meta := v_meta || jsonb_build_object('old_scope', old.scope);
        end if;
      end if;
      insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
      values (v_org, (select auth.uid()), v_entity, v_entity_id, v_action, v_summary, v_meta);
    end if;
  end if;

  if tg_op = 'DELETE' then return old; end if;
  return new;
end $$;
revoke all on function private.audit_ai_bot_change() from public, anon, authenticated, service_role;

create trigger ai_bot_acl_audit after insert or update or delete on public.ai_bot_acl
  for each row execute function private.audit_ai_bot_change();
create trigger ai_bot_shared_memory_audit after insert or update or delete on public.ai_bot_memories
  for each row execute function private.audit_ai_bot_change();

-- ── Row Level Security & Grants ─────────────────────────────────────────────────────────────────

do $$
declare t text;
begin
  foreach t in array array['ai_bots', 'ai_bot_acl', 'ai_bot_memories', 'ai_bot_user_prefs'] loop
    execute format('alter table public.%I enable row level security', t);
    execute format('alter table public.%I force row level security', t);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', t);
    execute format('grant select, insert, update, delete on public.%I to authenticated', t);
  end loop;
end $$;

-- ai_bots permissive policies
create policy ai_bots_read on public.ai_bots for select to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and id = any((select private.ai_bot_access_ids('read'))::uuid[])
  );
create policy ai_bots_insert on public.ai_bots for insert to authenticated
  with check (
    org_id = any((select private.member_org_ids())::uuid[])
    and not is_system_default
    and (
      (visibility = 'private' and owner_user_id = (select auth.uid()))
      or (
        org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
        and (owner_user_id is null or owner_user_id = (select auth.uid()))
      )
    )
  );
create policy ai_bots_update on public.ai_bots for update to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and id = any((select private.ai_bot_access_ids('manage'))::uuid[])
  )
  with check (
    org_id = any((select private.member_org_ids())::uuid[])
    and (
      (
        org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
        and (visibility <> 'private' or (not is_system_default and owner_user_id = (select auth.uid())))
      )
      or (
        not is_system_default
        and (
          (visibility = 'private' and owner_user_id = (select auth.uid()) and id = any((select private.ai_bot_access_ids('manage_private'))::uuid[]))
          or (visibility = 'roles' and id = any((select private.ai_bot_access_ids('manage_roles'))::uuid[]))
          or (visibility = 'branches' and id = any((select private.ai_bot_access_ids('manage_branches'))::uuid[]))
          or (visibility = 'org' and id = any((select private.ai_bot_access_ids('manage_org'))::uuid[]))
        )
      )
    )
  );
create policy ai_bots_delete on public.ai_bots for delete to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and not is_system_default
    and id = any((select private.ai_bot_access_ids('manage'))::uuid[])
  );

-- ai_bot_acl permissive policies
create policy ai_bot_acl_read on public.ai_bot_acl for select to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and bot_id = any((select private.ai_bot_access_ids('read'))::uuid[])
  );
create policy ai_bot_acl_insert on public.ai_bot_acl for insert to authenticated
  with check (
    org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
    and bot_id = any((select private.ai_bot_access_ids('manage'))::uuid[])
  );
create policy ai_bot_acl_update on public.ai_bot_acl for update to authenticated
  using (
    org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
    and bot_id = any((select private.ai_bot_access_ids('manage'))::uuid[])
  )
  with check (
    org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
    and bot_id = any((select private.ai_bot_access_ids('manage'))::uuid[])
  );
create policy ai_bot_acl_delete on public.ai_bot_acl for delete to authenticated
  using (
    org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
    and bot_id = any((select private.ai_bot_access_ids('manage'))::uuid[])
  );

-- ai_bot_memories permissive policies
create policy ai_bot_memories_read on public.ai_bot_memories for select to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and bot_id = any((select private.ai_bot_access_ids('read'))::uuid[])
    and (
      scope = 'bot_shared'
      or (scope = 'user_private' and user_id = (select auth.uid()))
    )
  );
create policy ai_bot_memories_insert on public.ai_bot_memories for insert to authenticated
  with check (
    org_id = any((select private.member_org_ids())::uuid[])
    and (
      (scope = 'user_private' and user_id = (select auth.uid()) and bot_id = any((select private.ai_bot_access_ids('read'))::uuid[]))
      or (
        scope = 'bot_shared'
        and user_id is null
        and source = 'manual'
        and org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
        and bot_id = any((select private.ai_bot_access_ids('curate_shared'))::uuid[])
      )
    )
  );
create policy ai_bot_memories_update on public.ai_bot_memories for update to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and (
      (scope = 'user_private' and user_id = (select auth.uid()) and bot_id = any((select private.ai_bot_access_ids('read'))::uuid[]))
      or (
        scope = 'bot_shared'
        and org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
        and bot_id = any((select private.ai_bot_access_ids('curate_shared'))::uuid[])
      )
    )
  )
  with check (
    org_id = any((select private.member_org_ids())::uuid[])
    and (
      (scope = 'user_private' and user_id = (select auth.uid()) and bot_id = any((select private.ai_bot_access_ids('read'))::uuid[]))
      or (
        scope = 'bot_shared'
        and user_id is null
        and source = 'manual'
        and org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
        and bot_id = any((select private.ai_bot_access_ids('curate_shared'))::uuid[])
      )
    )
  );
create policy ai_bot_memories_delete on public.ai_bot_memories for delete to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and (
      (scope = 'user_private' and user_id = (select auth.uid()) and bot_id = any((select private.ai_bot_access_ids('read'))::uuid[]))
      or (
        scope = 'bot_shared'
        and org_id = any((select private.ai_bot_publisher_org_ids())::uuid[])
        and bot_id = any((select private.ai_bot_access_ids('curate_shared'))::uuid[])
      )
    )
  );

-- ai_bot_user_prefs permissive policy
create policy ai_bot_user_prefs_own on public.ai_bot_user_prefs for all to authenticated
  using (
    org_id = any((select private.member_org_ids())::uuid[])
    and user_id = (select auth.uid())
  )
  with check (
    org_id = any((select private.member_org_ids())::uuid[])
    and user_id = (select auth.uid())
    and bot_id = any((select private.ai_bot_access_ids('read'))::uuid[])
  );

-- ── Extend private.guard_module_action with narrow own-row delete clauses ───────────────────────

create or replace function private.guard_module_action()
 returns trigger
 language plpgsql
 security definer
 set search_path to ''
as $function$
declare row_data jsonb; old_data jsonb:='{}'::jsonb; target_org uuid; module_key text; action_key text; field text;
begin
  if auth.uid() is null or auth.role()='service_role' or current_setting('role',true) is distinct from 'authenticated' or pg_trigger_depth()>1
      or (tg_op='INSERT' and tg_table_name in ('notifications','ticket_notifications','chat_message_history','personal_access_log')) then
    if tg_op='DELETE' then return old; end if;
    return new;
  end if;
  row_data:=case when tg_op='DELETE' then to_jsonb(old) else to_jsonb(new) end;
  if tg_op='UPDATE' then old_data:=to_jsonb(old); end if;
  target_org:=(row_data->>'org_id')::uuid;
  module_key:=private.module_for_table(tg_table_name,row_data);
  action_key:=case tg_op when 'INSERT' then 'create' when 'UPDATE' then 'edit' else 'delete' end;
  if tg_table_name='costs' and coalesce(row_data->>'expense_claim_id',old_data->>'expense_claim_id') is not null then module_key:='expenses'; action_key:='approve'; end if;
  if tg_table_name='activities' and row_data->>'record_type' is null
      and row_data->>'client_id' is null and row_data->>'deal_id' is null then
    if tg_op='UPDATE' and (old_data->>'record_type' is not null or old_data->>'client_id' is not null or old_data->>'deal_id' is not null) then
      perform private.require_module_action(old.org_id,private.module_for_table(tg_table_name,old_data),'edit');
    end if;
    if not private.has_module_action(target_org,'calendar','approve')
        and (row_data->>'owner' is distinct from auth.uid()::text
          or (tg_op='UPDATE' and old_data->>'record_type' is null and old_data->>'client_id' is null and old_data->>'deal_id' is null
            and old_data->>'owner' is distinct from auth.uid()::text)) then
      raise exception 'Module action permission required' using errcode='42501';
    end if;
    if tg_op='DELETE' then return old; end if;
    return new;
  end if;
  if tg_table_name in ('quote_items','invoice_items','purchase_order_items','purchase_requisition_items','expense_lines','journal_lines','credit_note_lines','stock_document_lines','document_sections','clinic_visit_note_versions','drive_file_versions','commission_plan_members','commission_plan_excluded_products') then
    if tg_op='INSERT' and not private.has_module_action(target_org,module_key,'create') then action_key:='edit'; end if;
    if tg_op='DELETE' and not private.has_module_action(target_org,module_key,'delete') then action_key:='edit'; end if;
  end if;
  if tg_table_name in ('drive_shares','notification_preferences','inbox_reads','inbox_quick_replies','company_ranking_opt_out','payment_slip_corrections','year_end_preferences','clinic_settings','clinic_fhir_links','etax_email_settings','etax_email_deliveries','posting_rules','posting_settings') then action_key:='edit'; end if;
  if tg_table_name in ('chat_reminders','chat_channel_members','chat_reactions','chat_saved_messages','chat_sections') and tg_op='DELETE' and row_data->>'user_id'=auth.uid()::text then action_key:='edit'; end if;
  if tg_table_name='chat_scheduled_messages' and tg_op='DELETE' and row_data->>'author_id'=auth.uid()::text then action_key:='edit'; end if;
  if tg_table_name='ocr_vendor_templates' and tg_op='INSERT' and exists(
      select 1 from public.ocr_vendor_templates t where t.org_id=target_org
        and t.created_by=(row_data->>'created_by')::uuid and t.vendor_key=row_data->>'vendor_key') then action_key:='edit'; end if;
  if tg_table_name='ocr_review_queue' and tg_op='UPDATE' then
    if row_data->>'status'='reviewed' then action_key:='approve';
    elsif row_data->>'status'='discarded' then
      action_key:='delete';
      if row_data-array['status','revision'] is distinct from old_data-array['status','revision'] then
        perform private.require_module_action(target_org,module_key,'edit');
      end if;
    end if;
  end if;
  if tg_table_name='knowledge_note_links' then action_key:=case when private.has_module_action(target_org,module_key,'edit') then 'edit' else 'create' end; end if;
  if tg_table_name='clinic_waitlist' and tg_op='UPDATE' then
    if row_data->>'status'='removed' and row_data->>'status' is distinct from old_data->>'status' then
      action_key:='delete';
      if row_data-'status' is distinct from old_data-'status' then perform private.require_module_action(target_org,module_key,'edit'); end if;
    elsif old_data->>'status'='waiting' and row_data->>'status'='booked' and row_data->>'appointment_id' is not null
        and row_data-array['status','appointment_id']=old_data-array['status','appointment_id'] then action_key:='create';
    end if;
  end if;
  if tg_table_name='video_meeting_participants' and tg_op='INSERT'
      and row_data->>'user_id'=auth.uid()::text and row_data->>'admission_status'='admitted'
      and private.is_meeting_admitted(target_org,(row_data->>'meeting_id')::uuid)
      and private.has_module_action(target_org,module_key,'edit') then action_key:='edit'; end if;
  if tg_table_name='video_meeting_signals' and tg_op='DELETE'
      and (row_data->>'created_at')::timestamptz<now()-interval '10 minutes'
      and private.is_meeting_admitted(target_org,(row_data->>'meeting_id')::uuid)
      and private.has_module_action(target_org,module_key,'edit') then action_key:='edit'; end if;
  if tg_table_name in ('drive_files','drive_folders') and tg_op='UPDATE'
      and old_data->>'trashed_at' is null and row_data->>'trashed_at' is not null then
    action_key:='delete';
    if row_data-array['trashed_at','updated_at'] is distinct from old_data-array['trashed_at','updated_at'] then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  if tg_table_name='clinic_appointments' and tg_op='UPDATE'
      and ((row_data->>'status'='cancelled' and old_data->>'status' is distinct from row_data->>'status')
        or (row_data->>'cancelled_at' is not null and old_data->>'cancelled_at' is distinct from row_data->>'cancelled_at')) then
    action_key:='delete';
    if row_data-array['status','cancelled_at','cancelled_by','updated_at'] is distinct from old_data-array['status','cancelled_at','cancelled_by','updated_at'] then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  if tg_table_name='video_meeting_participants' and tg_op in ('INSERT','UPDATE')
      and row_data->>'user_id' is distinct from auth.uid()::text
      and row_data->>'admission_status' in ('admitted','denied')
      and private.is_meeting_host(target_org,(row_data->>'meeting_id')::uuid) then
    action_key:='approve';
    if (tg_op='UPDATE' and row_data-array['admission_status','invited','updated_at'] is distinct from old_data-array['admission_status','invited','updated_at'])
        or (tg_op='INSERT' and (row_data->>'role'<>'attendee' or row_data->>'recording_consent'<>'pending'
          or row_data->>'peer_session_id' is not null or row_data->>'joined_at' is not null or row_data->>'last_seen_at' is not null
          or row_data->>'audio_enabled'<>'true' or row_data->>'video_enabled'<>'true' or row_data->>'screen_sharing'<>'false')) then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  if tg_table_name='outbound_events' and tg_op='DELETE' and row_data->>'event_type'='appointment.reminder'
      and exists(select 1 from public.clinic_appointments a where a.org_id=target_org and a.id::text=row_data->'payload'->>'appointmentId')
      and (private.has_module_action(target_org,'appointments','edit') or private.has_module_action(target_org,'appointments','delete')) then
    module_key:='appointments';
    action_key:=case when private.has_module_action(target_org,'appointments','delete') then 'delete' else 'edit' end;
  end if;
  if tg_table_name='chat_channels' and tg_op='UPDATE'
      and row_data-'activity_seq'=old_data-'activity_seq'
      and (row_data->>'activity_seq')::bigint=(old_data->>'activity_seq')::bigint+1
      and not private.has_module_action(target_org,module_key,'edit') then
    action_key:=case when private.has_module_action(target_org,module_key,'delete') then 'delete' else 'create' end;
  end if;
  if tg_table_name in ('chat_typing','chat_presence','chat_feed_reads','chat_thread_reads') then action_key:='edit'; end if;
  if tg_table_name='chat_messages' and tg_op='UPDATE' and row_data->>'deleted_at' is not null
      and row_data->>'deleted_at' is distinct from old_data->>'deleted_at' then action_key:='delete'; end if;
  if tg_table_name='knowledge_notes' and tg_op='UPDATE' and row_data->>'kind'='daily'
      and row_data->>'updated_by'=auth.uid()::text
      and row_data-array['updated_by','updated_at']=old_data-array['updated_by','updated_at']
      and private.has_module_action(target_org,module_key,'create') then action_key:='create'; end if;
  if tg_table_name='agent_conversations' and tg_op='UPDATE' and jsonb_typeof(row_data->'messages')='array' then
    if not private.has_module_action(target_org,module_key,'edit')
        and jsonb_array_length(row_data->'messages')>jsonb_array_length(old_data->'messages')
        and (row_data->>'revision')::integer=(old_data->>'revision')::integer+1
        and row_data-array['messages','revision','updated_at']=old_data-array['messages','revision','updated_at']
        and not exists(select 1 from jsonb_array_elements(old_data->'messages') with ordinality m(value,position)
          where (row_data->'messages')->(m.position::integer-1) is distinct from m.value) then
      action_key:='create';
    end if;
  end if;
  if tg_op='UPDATE' and tg_table_name in ('purchase_orders','vendor_bill_matches')
      and (coalesce(row_data->>'approved_at',old_data->>'approved_at') is not null
        or coalesce(row_data->>'rejected_at',old_data->>'rejected_at') is not null)
      and row_data-array['approval_note','approved_by','approved_at','approval_snapshot','rejected_by','rejected_at','rejection_note','rejection_snapshot','updated_at','branch_code']
        =old_data-array['approval_note','approved_by','approved_at','approval_snapshot','rejected_by','rejected_at','rejection_note','rejection_snapshot','updated_at','branch_code'] then action_key:='approve'; end if;
  if tg_op='UPDATE' and tg_table_name='expense_claims' and row_data->>'status' in ('approved','paid')
      and row_data->>'decision_note' is distinct from old_data->>'decision_note' then
    action_key:='approve';
    if row_data-array['decision_note','updated_at','branch_code'] is distinct from old_data-array['decision_note','updated_at','branch_code'] then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  if tg_op<>'DELETE' then
    if (row_data->>'status' is distinct from old_data->>'status' and row_data->>'status' in
      ('approved','rejected','declined','verified','posted','issued','confirmed','accepted','signed','finalized'))
      or (tg_table_name in ('journal_entries','break_glass_reviews','agent_memories','recurring_journal_postings','vendor_payment_certificates','payroll_tax_certificates','vat_filings') and tg_op='INSERT')
      or (tg_table_name='payment_reminder_deliveries' and row_data->>'reconciliation_reference' is not null
        and row_data->>'reconciliation_reference' is distinct from old_data->>'reconciliation_reference')
      or (tg_table_name='agent_memory_proposals' and row_data->>'confirmed_at' is not null
        and row_data->>'confirmed_at' is distinct from old_data->>'confirmed_at') then
      action_key:='approve';
    end if;
    foreach field in array array['approved_at','approved_by','reviewed_at','reviewed_by','decided_at','decided_by','issued_at','posted_at','signed_at','finalized_at','voided_at','rejected_at','rejected_by','discount_decided_at','discount_decided_by'] loop
      if row_data->>field is not null and row_data->>field is distinct from old_data->>field then action_key:='approve'; end if;
    end loop;
  end if;
  if tg_table_name in ('agent_memories','agent_memory_proposals') and action_key='approve'
      and row_data->>'user_id'=auth.uid()::text and (tg_op='INSERT' or old_data->>'user_id'=row_data->>'user_id')
      and not private.has_module_action(target_org,module_key,'approve') then
    action_key:='edit';
  end if;
  if tg_table_name='agent_memories' and tg_op='DELETE' and row_data->>'user_id'=auth.uid()::text
      and not private.has_module_action(target_org,module_key,'delete') then
    action_key:='edit';
  end if;
  -- System default bot seeding runs under SECURITY DEFINER for any active member with assistant:access.
  if tg_table_name='ai_bots' and tg_op='INSERT'
      and row_data->>'is_system_default'='true'
      and row_data->>'slug' in ('obserp-general','knowledge-sop','erp-assistant')
      and row_data->>'created_by' is null
      and not private.has_module_action(target_org,module_key,'create') then
    action_key:='access';
  end if;
  -- Publisher ACL management maps to assistant:approve when caller lacks assistant:create/edit/delete.
  if tg_table_name='ai_bot_acl'
      and not private.has_module_action(target_org,module_key,action_key)
      and private.has_module_action(target_org,module_key,'approve') then
    action_key:='approve';
  end if;
  -- Own personal bot pin/sort prefs map insert/update/delete to assistant:access.
  if tg_table_name='ai_bot_user_prefs'
      and row_data->>'user_id'=auth.uid()::text
      and (tg_op<>'UPDATE' or old_data->>'user_id'=auth.uid()::text) then
    action_key:='access';
  end if;
  -- Own private custom bots and own user_private bot memories allow update/delete with assistant:create (or edit).
  if tg_op='UPDATE' and not private.has_module_action(target_org,module_key,'edit') then
    if (tg_table_name='ai_bots'
          and old_data->>'visibility'='private' and old_data->>'owner_user_id'=auth.uid()::text
          and row_data->>'visibility'='private' and row_data->>'owner_user_id'=auth.uid()::text
          and row_data->>'is_system_default'='false')
        or (tg_table_name='ai_bot_memories'
          and old_data->>'scope'='user_private' and old_data->>'user_id'=auth.uid()::text
          and row_data->>'scope'='user_private' and row_data->>'user_id'=auth.uid()::text) then
      action_key:='create';
    end if;
  end if;
  if tg_op='DELETE' and not private.has_module_action(target_org,module_key,'delete') then
    if (tg_table_name='ai_bots'
          and row_data->>'visibility'='private' and row_data->>'owner_user_id'=auth.uid()::text
          and row_data->>'is_system_default'='false')
        or (tg_table_name='ai_bot_memories'
          and row_data->>'scope'='user_private' and row_data->>'user_id'=auth.uid()::text) then
      action_key:=case when private.has_module_action(target_org,module_key,'edit') then 'edit' else 'create' end;
    end if;
  end if;
  if tg_table_name='agent_approvals' and tg_op='UPDATE'
      and old_data->>'org_id' is not distinct from row_data->>'org_id'
      and old_data->>'status'='pending'
      and old_data->>'user_id'=auth.uid()::text and row_data->>'user_id'=auth.uid()::text then
    if row_data->>'status'='rejected' then
      action_key:='edit';
    elsif row_data->>'status'='approved' and row_data->>'tool_name'='propose_ocr_draft' then
      module_key:='finance';
      action_key:='approve';
    elsif row_data->>'status'='approved'
        and (row_data->>'autonomy_snapshot' is distinct from 'write_with_approval'
          or (row_data->>'kind'<>'action' and coalesce((row_data->>'estimated_cost_satang')::bigint,0)=0)) then
      action_key:='edit';
    end if;
  end if;
  if tg_table_name in ('customer_migration_batches','migration_batches','data_factory_runs') and tg_op<>'DELETE' then
    action_key:=case row_data->>'state' when 'approved' then 'approve' when 'imported' then 'create' when 'reverted' then 'delete' else action_key end;
  end if;
  if tg_table_name='telesale_queue' and tg_op='UPDATE' and action_key='edit'
      and old_data->>'org_id' is not distinct from row_data->>'org_id'
      and not private.has_module_action(target_org,module_key,'edit')
      and old_data->>'agent_id'=auth.uid()::text and row_data->>'agent_id'=auth.uid()::text
      and row_data-array['done','next_call_at']=old_data-array['done','next_call_at'] then
    action_key:='create';
  end if;
  if tg_op<>'INSERT' and action_key<>'create' and tg_table_name in ('knowledge_notes','tickets')
      and not private.has_module_action(target_org,module_key,'approve') then
    if tg_table_name='knowledge_notes' and (case when tg_op='UPDATE' then old_data else row_data end)->>'author_id' is distinct from auth.uid()::text then
      raise exception 'Module action permission required' using errcode='42501';
    end if;
    if tg_table_name='tickets' and not coalesce(auth.uid()::text = any(array[
        (case when tg_op='UPDATE' then old_data else row_data end)->>'reporter',
        (case when tg_op='UPDATE' then old_data else row_data end)->>'assignee']), false) then
      raise exception 'Module action permission required' using errcode='42501';
    end if;
  end if;
  perform private.require_module_action(target_org,module_key,action_key);
  if tg_op='UPDATE' and (new.org_id is distinct from old.org_id or private.module_for_table(tg_table_name,old_data) is distinct from module_key)
      and not (tg_table_name='activities' and old_data->>'record_type' is null and old_data->>'client_id' is null and old_data->>'deal_id' is null)
      and not (tg_table_name='agent_approvals' and old_data->>'tool_name'='propose_ocr_draft' and row_data->>'tool_name'='propose_ocr_draft') then
    perform private.require_module_action(old.org_id,private.module_for_table(tg_table_name,old_data),action_key);
  end if;
  if tg_op='DELETE' then return old; end if;
  return new;
end;
$function$;

-- ── Guardrail table rules & 7 restrictive InitPlan policies ─────────────────────────────────────

insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'ai_bots', 'module', '{assistant}', '{assistant}', 'Custom AI bots; own private bots or published org/role/branch bots with non-escalation'),
  ('public', 'ai_bot_acl', 'module', '{assistant}', '{assistant}', 'Role/branch/department/user ACL entries for shared AI bots; publisher-managed'),
  ('public', 'ai_bot_memories', 'module', '{assistant}', '{assistant}', 'Per-bot memories split between curator-managed bot_shared and own user_private'),
  ('public', 'ai_bot_user_prefs', 'module', '{assistant}', '{assistant}', 'Per-user bot pin and sort preferences');

do $$
declare t text;
begin
  foreach t in array array['ai_bots', 'ai_bot_acl', 'ai_bot_memories', 'ai_bot_user_prefs'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[])) with check (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using (org_id = any((select private.module_action_org_ids(''assistant'', ''access''))::uuid[]))', t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))', t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()', t);
  end loop;
end $$;

-- ── Privacy classification coverage ─────────────────────────────────────────────────────────────

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case
    when c.column_name in ('owner_user_id','user_id','created_by','subject_id','soul_md','content') then 'personal'
    else 'internal'
  end,
  'unverified',
  true
from information_schema.columns c
where c.table_schema = 'public'
  and (
    c.table_name in ('ai_bots','ai_bot_acl','ai_bot_memories','ai_bot_user_prefs')
    or (c.table_name in ('agent_conversations','kb_conversations') and c.column_name = 'bot_id')
  )
on conflict (table_name, column_name) do nothing;

commit;
