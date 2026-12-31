-- Item 72 W15: who may read, ask, write, publish, administer and audit the staff knowledge base.
-- Capabilities live in the existing role catalog (public.permissions / role_permissions) and reach
-- obserpd through public.my_permissions; there is no second permission system. Readers still pass
-- private.kb_audience_allows. Drafts are written only through public.kb_article_command, which
-- records every change in private.kb_article_versions. docs/security/kb-assistant-rbac.md.

insert into public.permissions(key, name_en, name_th) values
  ('kb:read', 'Knowledge base · Read', 'คลังความรู้ · อ่าน'),
  ('kb:ask', 'Knowledge base · Ask AI', 'คลังความรู้ · ถาม AI'),
  ('kb:author', 'Knowledge base · Write drafts', 'คลังความรู้ · เขียนร่าง'),
  ('kb:publish', 'Knowledge base · Review and publish', 'คลังความรู้ · ตรวจและเผยแพร่'),
  ('kb:admin', 'Knowledge base · Manage', 'คลังความรู้ · ดูแลคลัง'),
  ('kb:audit', 'Knowledge base · Audit', 'คลังความรู้ · ตรวจสอบ')
on conflict do nothing;

-- Job roles held next to a base role, like technology_ops: module access comes from the other role.
insert into public.roles(key, name_en, name_th, base_role, position)
select v.key, v.en, v.th, 'member', (select max(position) from public.roles) + v.n
from (values
  ('knowledge_author', 'Knowledge author', 'ผู้เขียนคลังความรู้', 1),
  ('knowledge_approver', 'Knowledge approver', 'ผู้อนุมัติคลังความรู้', 2),
  ('kb_auditor', 'Knowledge auditor', 'ผู้ตรวจสอบคลังความรู้', 3)) v(key, en, th, n)
on conflict (key) do nothing;

-- kb:read and kb:ask come with every active membership (my_permissions and permission_org_ids below), so
-- a member who holds only custom roles reads and asks too; custom roles themselves only take module
-- actions. The rest is least privilege on the built-in and KB job roles.
insert into public.role_permissions(role_key, permission_key)
select v.role_key, v.permission_key from (values
  ('owner', 'kb:author'), ('admin', 'kb:author'), ('knowledge_author', 'kb:author'),
  ('owner', 'kb:publish'), ('admin', 'kb:publish'), ('knowledge_approver', 'kb:publish'),
  ('owner', 'kb:admin'), ('admin', 'kb:admin'),
  ('owner', 'kb:audit'), ('kb_auditor', 'kb:audit')) v(role_key, permission_key)
on conflict do nothing;

-- Membership baseline: every active member reads and asks the knowledge base. The audience rule
-- still decides per article.
create or replace function public.my_permissions(p_org_id uuid)
returns text[] language sql stable security definer set search_path='' as $$
  select coalesce(array_agg(distinct p order by p),'{}'::text[]) from (
    select rp.permission_key
    from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key
    where ur.org_id=p_org_id and ur.user_id=(select auth.uid()) and (select private.is_org_member(p_org_id))
    union all
    select b from unnest(array['kb:ask','kb:read']) b where (select private.is_org_member(p_org_id))) x(p);
$$;

-- Workspaces where the caller holds any of the permissions: the once-per-statement form for policies.
-- Reads the same rows as private.module_action_org_ids (a system role or this workspace's own role),
-- plus the membership baseline of my_permissions.
create function private.permission_org_ids(p_permissions text[])
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(o.org_id), '{}'::uuid[])
  from unnest(private.member_org_ids()) o(org_id)
  where p_permissions && array['kb:ask', 'kb:read'] or exists (
    select 1 from public.user_roles ur join public.roles r on r.key = ur.role_key
      join public.role_permissions rp on rp.role_key = ur.role_key
    where ur.org_id = o.org_id and ur.user_id = (select auth.uid()) and (r.org_id is null or r.org_id = o.org_id)
      and rp.permission_key = any (p_permissions));
$$;
revoke all on function private.permission_org_ids(text[]) from public, anon, service_role;
grant execute on function private.permission_org_ids(text[]) to authenticated;

create function private.has_permission(p_org_id uuid, p_permission text)
returns boolean language sql stable security definer set search_path = '' as $$
  select p_org_id is not null and p_org_id = any (private.permission_org_ids(array[p_permission]));
$$;
revoke all on function private.has_permission(uuid, text) from public, anon, service_role;
grant execute on function private.has_permission(uuid, text) to authenticated;

-- Departments a knowledge author writes for. kb:admin assigns them; they count only while the
-- member still holds kb:author.
create table private.kb_author_departments (
  org_id uuid not null,
  user_id uuid not null,
  department_id uuid not null,
  created_at timestamptz not null default now(),
  primary key (org_id, user_id, department_id),
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade,
  foreign key (org_id, department_id) references public.org_departments(org_id, id) on delete cascade
);
create index kb_author_departments_department_idx on private.kb_author_departments(org_id, department_id);
alter table private.kb_author_departments enable row level security;
alter table private.kb_author_departments force row level security;
revoke all on private.kb_author_departments from public, anon, authenticated, service_role;

create function private.kb_author_department_ids()
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(a.department_id), '{}'::uuid[])
  from private.kb_author_departments a
  where a.user_id = (select auth.uid()) and a.org_id = any (private.permission_org_ids(array['kb:author']));
$$;
revoke all on function private.kb_author_department_ids() from public, anon, service_role;
grant execute on function private.kb_author_department_ids() to authenticated;

-- kb:admin writes in any department; a knowledge author only in an assigned one.
create function private.kb_can_author(p_org_id uuid, p_department_id uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select private.has_permission(p_org_id, 'kb:author')
    and (private.has_permission(p_org_id, 'kb:admin') or coalesce(p_department_id = any (private.kb_author_department_ids()), false));
$$;
revoke all on function private.kb_can_author(uuid, uuid) from public, anon, service_role;
grant execute on function private.kb_can_author(uuid, uuid) to authenticated;

-- Article ACL: lifecycle, owning department, confidentiality, the reviewer assigned to a confidential
-- article in review, and an explicit "everyone" flag derived from the three audience lists (all empty).
-- Only 'general' may target everyone; 'internal' and 'confidential' always name an audience.
alter table public.kb_articles drop constraint kb_articles_status_check;
alter table public.kb_articles add constraint kb_articles_status_check check (status in ('draft', 'in_review', 'published', 'archived'));
alter table public.kb_articles
  add column department_id uuid,
  add column confidentiality text not null default 'general' check (confidentiality in ('general', 'internal', 'confidential')),
  add column reviewer_id uuid,
  add column audience_everyone boolean not null generated always as
    (cardinality(audience_roles) = 0 and cardinality(audience_department_ids) = 0 and cardinality(audience_branch_codes) = 0) stored,
  add column review_note text check (review_note is null or length(btrim(review_note)) between 1 and 1000),
  add column version integer not null default 1 check (version > 0),
  add foreign key (org_id, department_id) references public.org_departments(org_id, id);
alter table public.kb_articles add constraint kb_articles_named_audience_check check (confidentiality = 'general'
  or cardinality(audience_roles) > 0 or cardinality(audience_department_ids) > 0 or cardinality(audience_branch_codes) > 0);
create index kb_articles_department_idx on public.kb_articles(org_id, department_id);

-- The audience lists alone: the caller's membership role, org-chart department or employee home branch.
-- Unlike kb_audience_allows there is no owner/admin pass and no "everyone"; 'confidential' uses this.
create function private.kb_in_audience(p_org uuid, p_roles text[], p_department_ids uuid[], p_branch_codes text[])
returns boolean language sql stable security definer set search_path = '' as $$
  select coalesce(private.is_org_member(p_org) and (
    exists (select 1 from public.memberships m
      where m.org_id = p_org and m.user_id = (select auth.uid()) and m.deactivated_at is null and m.role::text = any (p_roles))
    or exists (select 1 from public.org_positions p
      where p.org_id = p_org and p.user_id = (select auth.uid()) and p.department_id = any (p_department_ids))
    or exists (select 1 from public.hr_ssf_employees e
      where e.org_id = p_org and e.member_id = (select auth.uid())
        and (e.termination_date is null or e.termination_date > current_date) and e.home_branch = any (p_branch_codes))), false)
$$;
revoke all on function private.kb_in_audience(uuid, text[], uuid[], text[]) from public, anon, service_role;
grant execute on function private.kb_in_audience(uuid, text[], uuid[], text[]) to authenticated;

-- Whether the caller is in an article's audience at its confidentiality level, whatever its status.
create function private.kb_reads(a public.kb_articles)
returns boolean language sql stable security definer set search_path = '' as $$
  select case when a.confidentiality = 'confidential'
    then private.kb_in_audience(a.org_id, a.audience_roles, a.audience_department_ids, a.audience_branch_codes)
    else private.kb_audience_allows(a.org_id, a.audience_roles, a.audience_department_ids, a.audience_branch_codes) end;
$$;
revoke all on function private.kb_reads(public.kb_articles) from public, anon, service_role;
grant execute on function private.kb_reads(public.kb_articles) to authenticated;

-- Published articles for kb:read members in the audience; every article but a confidential one for
-- approvers and admins (a confidential one only in its audience, or as its assigned reviewer); unpublished
-- articles of their departments for knowledge authors. Nobody writes rows directly.
drop policy kb_articles_read on public.kb_articles;
drop policy kb_articles_insert on public.kb_articles;
drop policy kb_articles_update on public.kb_articles;
drop policy kb_articles_delete on public.kb_articles;
revoke insert, update, delete on public.kb_articles from authenticated;
create policy kb_articles_read on public.kb_articles for select to authenticated
  using ((status = 'published' and org_id = any ((select private.permission_org_ids(array['kb:read']))::uuid[])
      and case when confidentiality = 'confidential'
        then private.kb_in_audience(org_id, audience_roles, audience_department_ids, audience_branch_codes)
        else private.kb_audience_allows(org_id, audience_roles, audience_department_ids, audience_branch_codes) end)
    or (org_id = any ((select private.permission_org_ids(array['kb:publish', 'kb:admin']))::uuid[])
      and (confidentiality <> 'confidential' or reviewer_id = (select auth.uid())
        or private.kb_in_audience(org_id, audience_roles, audience_department_ids, audience_branch_codes)))
    or (status <> 'published' and department_id = any ((select private.kb_author_department_ids())::uuid[])));

-- Every change to an article, with who, when, what and why. Bodies stay in the snapshot; audit
-- and history readers get field names only.
create table private.kb_article_versions (
  id bigint generated always as identity primary key,
  org_id uuid not null,
  article_id uuid not null,
  version integer not null,
  action text not null check (action in ('create', 'edit', 'submit', 'send_back', 'publish', 'unpublish', 'archive', 'audience', 'widen')),
  actor_id uuid not null,
  status text not null,
  reason text check (reason is null or length(reason) <= 1000),
  changed_fields text[] not null default '{}',
  snapshot jsonb not null,
  created_at timestamptz not null default clock_timestamp(),
  unique (org_id, article_id, version),
  foreign key (org_id, article_id) references public.kb_articles(org_id, id) on delete cascade
);
create index kb_article_versions_org_time_idx on private.kb_article_versions(org_id, created_at desc);
alter table private.kb_article_versions enable row level security;
alter table private.kb_article_versions force row level security;
revoke all on private.kb_article_versions from public, anon, authenticated, service_role;

create function private.kb_article_snapshot(a public.kb_articles)
returns jsonb language sql immutable set search_path = '' as $$
  select jsonb_build_object('title', a.title, 'body', a.body, 'category', a.category, 'tags', a.tags,
    'suggested_question', a.suggested_question, 'department_id', a.department_id, 'confidentiality', a.confidentiality,
    'reviewer_id', a.reviewer_id, 'audience_everyone', a.audience_everyone, 'audience_roles', a.audience_roles,
    'audience_department_ids', a.audience_department_ids, 'audience_branch_codes', a.audience_branch_codes);
$$;
revoke all on function private.kb_article_snapshot(public.kb_articles) from public, anon, authenticated, service_role;

-- The one write path for articles. Commands: save (create or edit a draft), submit (optionally naming a
-- reviewer), send_back, publish, unpublish, archive and audience. The definer skips row security, so it
-- repeats the membership and read rules the table policies apply. Widening an audience (a larger audience
-- or a lower confidentiality) is recorded as 'widen' and sends a published article back to review; whoever
-- created, edited, submitted or widened an article cannot publish it. Narrowing stays direct.
create function public.kb_article_command(p_org_id uuid, p_command text, p_article_id uuid default null,
  p_payload jsonb default '{}'::jsonb, p_reason text default null)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  actor uuid := auth.uid();
  a public.kb_articles;
  before jsonb;
  reason text := nullif(btrim(coalesce(p_reason, '')), '');
  body jsonb := coalesce(p_payload, '{}'::jsonb);
  can_publish boolean;
  prior public.kb_articles;
  widened boolean := false;
  roles text[]; departments uuid[]; branches text[];
begin
  if actor is null or p_org_id is null or p_command is null or jsonb_typeof(body) <> 'object' then
    raise exception 'Invalid knowledge base command' using errcode = '23514';
  end if;
  if not private.is_org_member(p_org_id) then
    raise exception 'Knowledge base permission required' using errcode = '42501';
  end if;
  can_publish := private.has_permission(p_org_id, 'kb:publish');
  if p_article_id is not null then
    select * into a from public.kb_articles where org_id = p_org_id and id = p_article_id for update;
    if not found then raise exception 'Knowledge base permission required' using errcode = '42501'; end if;
    -- Outside a confidential article's audience only its reviewer, or an author of its department before
    -- publication, may act on it.
    if a.confidentiality = 'confidential' and not (a.reviewer_id = actor
        or private.kb_in_audience(p_org_id, a.audience_roles, a.audience_department_ids, a.audience_branch_codes)
        or (a.status <> 'published' and a.department_id = any (private.kb_author_department_ids()))) then
      raise exception 'Knowledge base permission required' using errcode = '42501';
    end if;
    prior := a;
    before := private.kb_article_snapshot(a);
  elsif p_command <> 'save' then
    raise exception 'Invalid knowledge base command' using errcode = '23514';
  end if;

  if p_command in ('save', 'audience') then
    if p_command = 'save' then
      if p_article_id is not null and (not private.kb_can_author(p_org_id, a.department_id)) then
        raise exception 'Knowledge base permission required' using errcode = '42501';
      end if;
      if p_article_id is not null and a.status <> 'draft' then
        raise exception 'Only drafts can be edited' using errcode = '23514';
      end if;
      if not private.kb_can_author(p_org_id, (body ->> 'department_id')::uuid) then
        raise exception 'Knowledge base permission required' using errcode = '42501';
      end if;
      a.org_id := p_org_id;
      a.title := body ->> 'title';
      a.body := body ->> 'body';
      a.category := coalesce(body ->> 'category', '');
      a.tags := case when jsonb_typeof(body -> 'tags') = 'array' then array(select jsonb_array_elements_text(body -> 'tags')) else '{}' end;
      a.suggested_question := nullif(btrim(coalesce(body ->> 'suggested_question', '')), '');
      a.department_id := (body ->> 'department_id')::uuid;
    elsif not can_publish or a.status = 'archived' then
      raise exception 'Knowledge base permission required' using errcode = '42501';
    end if;
    roles := case when jsonb_typeof(body -> 'audience_roles') = 'array' then array(select jsonb_array_elements_text(body -> 'audience_roles')) else '{}' end;
    departments := case when jsonb_typeof(body -> 'audience_department_ids') = 'array' then array(select jsonb_array_elements_text(body -> 'audience_department_ids'))::uuid[] else '{}' end;
    branches := case when jsonb_typeof(body -> 'audience_branch_codes') = 'array' then array(select jsonb_array_elements_text(body -> 'audience_branch_codes')) else '{}' end;
    a.audience_roles := roles; a.audience_department_ids := departments; a.audience_branch_codes := branches;
    a.confidentiality := coalesce(body ->> 'confidentiality', 'general');
    if p_command = 'audience' then
      widened := array_position(array['general', 'internal', 'confidential'], a.confidentiality)
          < array_position(array['general', 'internal', 'confidential'], prior.confidentiality)
        or (not prior.audience_everyone and (cardinality(roles) + cardinality(departments) + cardinality(branches) = 0
          or not (roles <@ prior.audience_roles and departments <@ prior.audience_department_ids and branches <@ prior.audience_branch_codes)));
      if widened and a.status = 'published' then a.status := 'in_review'; a.reviewer_id := null; end if;
    end if;
    if p_article_id is null then
      insert into public.kb_articles(org_id, title, body, category, tags, suggested_question, department_id, confidentiality,
          audience_roles, audience_department_ids, audience_branch_codes, created_by)
        values (a.org_id, a.title, a.body, a.category, a.tags, a.suggested_question, a.department_id, a.confidentiality,
          a.audience_roles, a.audience_department_ids, a.audience_branch_codes, actor)
        returning * into a;
    else
      update public.kb_articles set title = a.title, body = a.body, category = a.category, tags = a.tags,
          suggested_question = a.suggested_question, department_id = a.department_id, confidentiality = a.confidentiality,
          audience_roles = a.audience_roles, status = a.status, reviewer_id = a.reviewer_id,
          audience_department_ids = a.audience_department_ids, audience_branch_codes = a.audience_branch_codes,
          version = a.version + 1
        where id = a.id returning * into a;
    end if;
  else
    case p_command
      when 'submit' then
        if not private.kb_can_author(p_org_id, a.department_id) then raise exception 'Knowledge base permission required' using errcode = '42501'; end if;
        if a.status <> 'draft' then raise exception 'Only drafts can be submitted' using errcode = '23514'; end if;
        a.reviewer_id := nullif(body ->> 'reviewer_id', '')::uuid;
        if a.reviewer_id is not null and (a.reviewer_id in (actor, a.created_by) or not exists (
            select 1 from public.memberships m join public.user_roles ur on ur.org_id = m.org_id and ur.user_id = m.user_id
              join public.role_permissions rp on rp.role_key = ur.role_key and rp.permission_key = 'kb:publish'
            where m.org_id = p_org_id and m.user_id = a.reviewer_id and m.deactivated_at is null)) then
          raise exception 'Choose an approver who did not write the article' using errcode = '23514';
        end if;
        a.status := 'in_review';
      when 'send_back' then
        if not can_publish then raise exception 'Knowledge base permission required' using errcode = '42501'; end if;
        if a.status <> 'in_review' or reason is null then raise exception 'Send back needs an article in review and a reason' using errcode = '23514'; end if;
        a.status := 'draft';
      when 'publish' then
        if not can_publish then raise exception 'Knowledge base permission required' using errcode = '42501'; end if;
        if a.status <> 'in_review' then raise exception 'Only articles in review can be published' using errcode = '23514'; end if;
        -- Separation of duties: whoever wrote or submitted any revision cannot approve it.
        if a.created_by = actor or exists (select 1 from private.kb_article_versions v
            where v.org_id = p_org_id and v.article_id = a.id and v.actor_id = actor and v.action in ('create', 'edit', 'submit', 'widen')) then
          raise exception 'Authors cannot approve their own article' using errcode = '42501';
        end if;
        a.status := 'published';
      when 'unpublish' then
        if not can_publish then raise exception 'Knowledge base permission required' using errcode = '42501'; end if;
        if a.status <> 'published' or reason is null then raise exception 'Unpublish needs a published article and a reason' using errcode = '23514'; end if;
        a.status := 'draft';
      when 'archive' then
        if not can_publish then raise exception 'Knowledge base permission required' using errcode = '42501'; end if;
        if a.status = 'archived' then raise exception 'Article is already archived' using errcode = '23514'; end if;
        a.status := 'archived';
      else
        raise exception 'Invalid knowledge base command' using errcode = '23514';
    end case;
    -- A reviewer is assigned only while the article is in review.
    update public.kb_articles set status = a.status, version = a.version + 1, reviewer_id = case when p_command = 'submit' then a.reviewer_id end,
        review_note = case when p_command in ('send_back', 'unpublish') then reason when p_command = 'submit' then null else review_note end
      where id = a.id returning * into a;
  end if;

  insert into private.kb_article_versions(org_id, article_id, version, action, actor_id, status, reason, changed_fields, snapshot)
  select p_org_id, a.id, a.version, case when p_article_id is null then 'create' when p_command = 'save' then 'edit' when widened then 'widen' else p_command end,
    actor, a.status, reason,
    coalesce((select array_agg(n.key order by n.key) from jsonb_each(private.kb_article_snapshot(a)) n
      where before is null or n.value is distinct from before -> n.key), '{}'),
    private.kb_article_snapshot(a);
  return to_jsonb(a);
end;
$$;
revoke all on function public.kb_article_command(uuid, text, uuid, jsonb, text) from public, anon, service_role;
grant execute on function public.kb_article_command(uuid, text, uuid, jsonb, text) to authenticated;

-- kb:admin replaces a knowledge author's departments.
create function public.kb_set_author_departments(p_org_id uuid, p_user_id uuid, p_department_ids text[])
returns void language plpgsql security definer set search_path = '' as $$
begin
  if not private.has_permission(p_org_id, 'kb:admin') then
    raise exception 'Knowledge base permission required' using errcode = '42501';
  end if;
  if p_user_id is null or cardinality(coalesce(p_department_ids, '{}')) > 50 or not exists (
      select 1 from public.user_roles ur join public.role_permissions rp on rp.role_key = ur.role_key
      where ur.org_id = p_org_id and ur.user_id = p_user_id and rp.permission_key = 'kb:author') then
    raise exception 'Choose a knowledge author' using errcode = '23514';
  end if;
  delete from private.kb_author_departments where org_id = p_org_id and user_id = p_user_id
    and department_id::text <> all (coalesce(p_department_ids, '{}'));
  insert into private.kb_author_departments(org_id, user_id, department_id)
    select p_org_id, p_user_id, d::uuid from unnest(coalesce(p_department_ids, '{}')) d on conflict do nothing;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), 'membership', p_user_id, 'kb_author_departments_set', 'Knowledge author departments set',
      jsonb_build_object('departments', coalesce(p_department_ids, '{}')));
end;
$$;
revoke all on function public.kb_set_author_departments(uuid, uuid, text[]) from public, anon, service_role;
grant execute on function public.kb_set_author_departments(uuid, uuid, text[]) to authenticated;

-- What the management page may offer the caller: their kb capabilities, the departments they write for and,
-- for authors, approvers and admins, the audience choices private.kb_audience_allows checks: org-chart
-- departments (org_positions), branches (the employee record's home_branch) and membership roles.
create function public.kb_manage_context(p_org_id uuid)
returns jsonb language sql stable security definer set search_path = '' as $$
  select jsonb_build_object(
    'permissions', to_jsonb(array(select p from unnest(public.my_permissions(p_org_id)) p where p like 'kb:%' order by p)),
    'departments', coalesce((select jsonb_agg(jsonb_build_object('id', d.id, 'name', coalesce(nullif(d.name_th, ''), d.name)) order by d.name)
      from public.org_departments d where d.org_id = p_org_id and private.kb_can_author(p_org_id, d.id)), '[]'::jsonb))
  || case when p_org_id = any (private.permission_org_ids(array['kb:author', 'kb:publish', 'kb:admin'])) then jsonb_build_object('audience', jsonb_build_object(
    'departments', coalesce((select jsonb_agg(jsonb_build_object('id', d.id, 'name', coalesce(nullif(d.name_th, ''), d.name)) order by d.name)
      from public.org_departments d where d.org_id = p_org_id), '[]'::jsonb),
    'branches', coalesce((select jsonb_agg(jsonb_build_object('code', b.branch_code, 'name', b.name) order by b.branch_code)
      from public.org_branches b where b.org_id = p_org_id and b.active), '[]'::jsonb),
    'roles', to_jsonb(enum_range(null::public.role_enum)::text[]),
    'reviewers', coalesce((select jsonb_agg(jsonb_build_object('id', r.user_id, 'name', r.name) order by r.name, r.user_id) from (
      select distinct m.user_id, coalesce(nullif(p.full_name, ''), m.user_id::text) as name
      from public.memberships m join public.user_roles ur on ur.org_id = m.org_id and ur.user_id = m.user_id
        join public.role_permissions rp on rp.role_key = ur.role_key and rp.permission_key = 'kb:publish'
        left join public.profiles p on p.id = m.user_id
      where m.org_id = p_org_id and m.deactivated_at is null and m.user_id <> (select auth.uid())) r), '[]'::jsonb)))
  else '{}'::jsonb end;
$$;
revoke all on function public.kb_manage_context(uuid) from public, anon, service_role;
grant execute on function public.kb_manage_context(uuid) to authenticated;

-- Version history of one article for those who may manage it, an author of its department, or kb:audit.
create function public.kb_article_history(p_org_id uuid, p_article_id uuid)
returns table(version integer, action text, actor_id uuid, actor_name text, status text, reason text, changed_fields text[], created_at timestamptz)
language plpgsql stable security definer set search_path = '' as $$
begin
  if not exists (select 1 from public.kb_articles a where a.org_id = p_org_id and a.id = p_article_id
      and (private.has_permission(p_org_id, 'kb:publish') or private.has_permission(p_org_id, 'kb:admin')
        or private.has_permission(p_org_id, 'kb:audit') or private.kb_can_author(p_org_id, a.department_id))) then
    raise exception 'Knowledge base permission required' using errcode = '42501';
  end if;
  return query select v.version, v.action, v.actor_id, coalesce(p.full_name, ''), v.status, v.reason, v.changed_fields, v.created_at
    from private.kb_article_versions v left join public.profiles p on p.id = v.actor_id
    where v.org_id = p_org_id and v.article_id = p_article_id order by v.version;
end;
$$;
revoke all on function public.kb_article_history(uuid, uuid) from public, anon, service_role;
grant execute on function public.kb_article_history(uuid, uuid) to authenticated;

-- Asker pseudonyms are HMAC-SHA256(per-workspace key, user id): stable per workspace, not reversible from
-- user ids. The key is made with the workspace's first ask and nothing outside these definers reads it.
create table private.kb_audit_secrets (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  secret bytea not null default (uuid_send(gen_random_uuid()) || uuid_send(gen_random_uuid())),
  created_at timestamptz not null default now()
);
alter table private.kb_audit_secrets enable row level security;
alter table private.kb_audit_secrets force row level security;
revoke all on private.kb_audit_secrets from public, anon, authenticated, service_role;
insert into private.kb_audit_secrets(org_id) select distinct org_id from private.kb_ask_audit on conflict do nothing;

-- RFC 2104 HMAC over the built-in sha256, so it does not depend on where pgcrypto is installed.
create function private.kb_hmac_sha256(p_key bytea, p_message bytea)
returns bytea language plpgsql immutable strict set search_path = '' as $$
declare
  k bytea := case when length(p_key) > 64 then pg_catalog.sha256(p_key) else p_key end;
  ipad bytea; opad bytea;
begin
  k := k || decode(repeat('00', 64 - length(k)), 'hex');
  ipad := k; opad := k;
  for i in 0..63 loop
    ipad := set_byte(ipad, i, get_byte(k, i) # 54);
    opad := set_byte(opad, i, get_byte(k, i) # 92);
  end loop;
  return pg_catalog.sha256(opad || pg_catalog.sha256(ipad || p_message));
end $$;
revoke all on function private.kb_hmac_sha256(bytea, bytea) from public, anon, authenticated, service_role;

-- The ask log now keeps only cited articles the asker reads, and makes the workspace's pseudonym key.
create or replace function public.kb_record_ask_audit(p_org_id uuid, p_question text, p_answer text, p_article_ids text[], p_refused boolean)
returns bigint language plpgsql security definer set search_path = '' as $$
declare
  v_id bigint;
begin
  if p_org_id is null or p_question is null or p_refused is null then
    raise exception 'invalid kb audit arguments' using errcode = '22023';
  end if;
  if not private.is_org_member(p_org_id) then
    raise exception 'unauthorized organization for kb audit' using errcode = '42501';
  end if;
  if p_question ~ '[0-9๐-๙]{9,}' or coalesce(p_answer, '') ~ '[0-9๐-๙]{9,}' then
    raise exception 'kb audit text must be redacted' using errcode = '22023';
  end if;
  insert into private.kb_audit_secrets(org_id) values (p_org_id) on conflict do nothing;
  insert into private.kb_ask_audit (org_id, user_id, question_redacted, question_sha256, answer_redacted, cited_article_ids, refused)
  values (
    p_org_id, (select auth.uid()), p_question,
    encode(pg_catalog.sha256(convert_to(p_question, 'UTF8')), 'hex'),
    coalesce(p_answer, ''),
    coalesce((select array_agg(a.id order by array_position(p_article_ids, a.id::text)) from public.kb_articles a
      where a.org_id = p_org_id and a.id::text = any (p_article_ids) and a.status = 'published' and private.kb_reads(a)), '{}'),
    p_refused)
  returning id into v_id;
  return v_id;
end;
$$;

-- kb:audit reads the redacted ask log (asker as a pseudonym) and the review and publish history. Titles and
-- answer excerpts appear only for articles the auditor reads; a confidential article's answer never does.
create function public.kb_audit_feed(p_org_id uuid, p_limit integer default 100)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare
  lim integer := least(greatest(coalesce(p_limit, 100), 1), 500);
  key bytea;
begin
  if not private.has_permission(p_org_id, 'kb:audit') then
    raise exception 'Knowledge base permission required' using errcode = '42501';
  end if;
  select s.secret into key from private.kb_audit_secrets s where s.org_id = p_org_id;
  return jsonb_build_object(
    'asks', coalesce((select jsonb_agg(jsonb_build_object('at', q.asked_at,
        'asker', left(encode(private.kb_hmac_sha256(key, convert_to(q.user_id::text, 'UTF8')), 'hex'), 12),
        'question', q.question_redacted,
        'answer', case when not exists (select 1 from public.kb_articles a where a.org_id = p_org_id and a.id = any (q.cited_article_ids)
            and (a.confidentiality = 'confidential' or not private.kb_reads(a))) then left(q.answer_redacted, 300) end,
        'cited_article_ids', q.cited_article_ids, 'refused', q.refused) order by q.asked_at desc, q.id desc)
      from (select * from private.kb_ask_audit where org_id = p_org_id order by asked_at desc, id desc limit lim) q), '[]'::jsonb),
    'publishing', coalesce((select jsonb_agg(jsonb_build_object('at', v.created_at, 'article_id', v.article_id,
        'title', case when private.kb_reads(a) then v.snapshot ->> 'title' end, 'confidentiality', a.confidentiality,
        'action', v.action, 'actor_id', v.actor_id, 'actor_name', coalesce(p.full_name, ''), 'reason', v.reason, 'status', v.status) order by v.created_at desc, v.id desc)
      from (select * from private.kb_article_versions where org_id = p_org_id and action in ('send_back', 'publish', 'unpublish', 'archive', 'audience', 'widen')
        order by created_at desc, id desc limit lim) v
      join public.kb_articles a on a.org_id = v.org_id and a.id = v.article_id
      left join public.profiles p on p.id = v.actor_id), '[]'::jsonb));
end;
$$;
revoke all on function public.kb_audit_feed(uuid, integer) from public, anon, service_role;
grant execute on function public.kb_audit_feed(uuid, integer) to authenticated;

-- Every member asks: the knowledge base leaves the assistant module. Its tables become 'shared' (session and
-- SSO restrictions stay): articles answer to kb_articles_read (kb:read, the audience, the lifecycle), and
-- conversations, messages and feedback to their own-row policies (kb:ask is every member's baseline). Article
-- writes go through kb_article_command only, so the module write trigger has nothing left to guard.
update private.guardrail_table_rules set access_kind = 'shared', read_modules = '{}', write_modules = '{}', reason = case table_name
    when 'kb_articles' then 'Staff knowledge base: kb:read, the article audience and the publishing lifecycle in kb_articles_read; writes only through kb_article_command'
    when 'kb_conversations' then 'Own knowledge base conversations; every member holds kb:ask'
    when 'kb_messages' then 'Own knowledge base questions and answers; every member holds kb:ask'
    when 'kb_message_feedback' then 'Own feedback on knowledge base answers; every member holds kb:ask'
    else 'Search index of notes, memory, OCR, documents and KB articles: knowledge_chunks_read/insert require the source module and the assistant module, except KB article chunks, which follow the article' end
  where schema_name = 'public' and table_name in ('kb_articles', 'kb_conversations', 'kb_messages', 'kb_message_feedback', 'knowledge_chunks');
do $$
declare t text;
begin
  foreach t in array array['kb_articles', 'kb_conversations', 'kb_messages', 'kb_message_feedback', 'knowledge_chunks'] loop
    execute format('drop policy guardrail_module_read on public.%I', t);
    execute format('drop policy guardrail_module_insert on public.%I', t);
    execute format('drop policy guardrail_module_update on public.%I', t);
    execute format('drop policy guardrail_module_delete on public.%I', t);
    execute format('drop policy module_view on public.%I', t);
    execute format('drop trigger guard_module_action on public.%I', t);
  end loop;
end $$;
-- The index keeps its rules for every other source: the source module, assistant access to read, assistant
-- create to write. A KB article chunk is readable by whoever reads the published article, and written only by
-- obserpd's indexer (kb_index_article as kb_indexer): no member chooses the spans or embeddings others retrieve.
drop policy knowledge_chunks_read on public.knowledge_chunks;
drop policy knowledge_chunks_insert on public.knowledge_chunks;
create policy knowledge_chunks_read on public.knowledge_chunks for select to authenticated
  using (private.is_org_member(org_id) and private.knowledge_source_visible(source_kind, source_id)
    and (source_kind = 'kb_article' or (private.has_module_action(org_id, module, 'access')
      and org_id = any ((select private.module_org_ids('{assistant}'::text[]))::uuid[])
      and org_id = any ((select private.module_action_org_ids('assistant', 'access'))::uuid[]))));
create policy knowledge_chunks_insert on public.knowledge_chunks for insert to authenticated
  with check (source_kind <> 'kb_article' and private.is_org_member(org_id) and private.knowledge_source_visible(source_kind, source_id)
    and private.has_module_action(org_id, module, 'access')
    and org_id = any ((select private.module_org_ids('{assistant}'::text[]))::uuid[])
    and org_id = any ((select private.module_action_org_ids('assistant', 'create'))::uuid[]));

-- obserpd switches to this role (like ops_runtime_writer) for one call; no API identity is granted it.
do $$ begin
  if not exists (select 1 from pg_roles where rolname = 'kb_indexer') then
    create role kb_indexer nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls;
  end if;
  if exists (select 1 from pg_roles where rolname = 'boombignose_rest') then grant kb_indexer to boombignose_rest; end if;
end $$;
grant usage on schema public to kb_indexer;

-- Chunks of one published article. Text, title and link still come from the article through
-- knowledge_chunk_from_source; the sha256 must match its current text.
create function public.kb_index_article(p_org_id uuid, p_article_id uuid, p_source_sha256 text, p_chunks jsonb)
returns integer language plpgsql security definer set search_path = '' as $$
declare written integer;
begin
  if p_org_id is null or p_article_id is null or jsonb_typeof(p_chunks) is distinct from 'array' or jsonb_array_length(p_chunks) > 64 then
    raise exception 'Invalid knowledge chunks' using errcode = '22023';
  end if;
  if not exists (select 1 from public.kb_articles a where a.org_id = p_org_id and a.id = p_article_id and a.status = 'published') then
    raise exception 'Knowledge source is not readable' using errcode = '42501';
  end if;
  insert into public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end, embedding, embedding_model)
  select p_org_id, 'kb_article', p_article_id, p_source_sha256, (c ->> 'ordinal')::smallint, (c ->> 'span_start')::integer, (c ->> 'span_end')::integer,
    case when jsonb_typeof(c -> 'embedding') = 'array'
      then array(select e.v::real from jsonb_array_elements_text(c -> 'embedding') with ordinality e(v, n) order by e.n) end,
    nullif(c ->> 'embedding_model', '')
  from jsonb_array_elements(p_chunks) c
  on conflict (org_id, source_kind, source_id, ordinal) do nothing;
  get diagnostics written = row_count;
  return written;
end;
$$;
revoke all on function public.kb_index_article(uuid, uuid, text, jsonb) from public, anon, authenticated, service_role;
grant execute on function public.kb_index_article(uuid, uuid, text, jsonb) to kb_indexer;

-- Suggested questions run as the caller, so kb_articles_read decides which articles appear; kb:ask is checked
-- like the ask endpoint. Popularity is the number of distinct askers the server's ask audit records citing the
-- article (one member cannot outvote two), returned only for a published article the caller reads.
-- shortcut: scans the workspace's ask audit per article; add a GIN index on cited_article_ids past ~100k asks.
create function private.kb_article_citations(p_org_id uuid, p_article_id uuid)
returns bigint language sql stable security definer set search_path = '' as $$
  select (select count(distinct q.user_id) from private.kb_ask_audit q where q.org_id = p_org_id and p_article_id = any (q.cited_article_ids))
  from public.kb_articles a
  where a.org_id = p_org_id and a.id = p_article_id and a.status = 'published' and private.kb_reads(a);
$$;
revoke all on function private.kb_article_citations(uuid, uuid) from public, anon, service_role;
grant execute on function private.kb_article_citations(uuid, uuid) to authenticated;
create or replace function public.kb_suggestions(p_org_id uuid, p_limit integer default 6)
returns table(question text, article_id uuid)
language sql stable security invoker set search_path = '' as $$
  select coalesce(a.suggested_question, a.title), a.id
  from public.kb_articles a
  where a.org_id = p_org_id and a.status = 'published' and private.has_permission(p_org_id, 'kb:ask')
  order by private.kb_article_citations(a.org_id, a.id) desc, a.updated_at desc, a.id
  limit least(greatest(coalesce(p_limit, 6), 1), 20);
$$;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name, 'internal', 'unverified', true
from information_schema.columns c
where c.table_schema = 'public' and c.table_name = 'kb_articles'
  and c.column_name in ('department_id', 'confidentiality', 'reviewer_id', 'audience_everyone', 'review_note', 'version')
on conflict do nothing;
