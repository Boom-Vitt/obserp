-- Item 72 knowledge assistant: article audience rule and the ask audit log.
-- Runs after 20261231010000_kb_assistant.sql (public.kb_articles), whose RLS
-- policy and retrieval queries call private.kb_audience_allows; this file
-- replaces its basic body with the full rule. docs/security/kb-assistant-jci-ha.md.

-- True only for an active member of p_org (non-members get false even for an
-- article meant for everyone). Owners and admins read every article. Anyone
-- else reads an article whose three audience lists are all empty, or one that
-- lists their role, their org-chart department or their employee home branch.
-- shortcut: security definer + search_path blocks inlining (about 4 us a row);
-- fine for a few hundred articles, move to a once-per-statement set if the KB
-- grows past a few thousand rows.
create or replace function private.kb_audience_allows(
  p_org uuid,
  p_roles text[],
  p_department_ids uuid[],
  p_branch_codes text[]
)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select coalesce(private.is_org_member(p_org) and (
    private.is_org_staff(p_org)
    or (coalesce(cardinality(p_roles), 0) = 0
        and coalesce(cardinality(p_department_ids), 0) = 0
        and coalesce(cardinality(p_branch_codes), 0) = 0)
    or exists (
      select 1 from public.memberships m
      where m.org_id = p_org and m.user_id = (select auth.uid()) and m.deactivated_at is null
        and m.role::text = any (p_roles))
    or exists (
      select 1 from public.org_positions p
      where p.org_id = p_org and p.user_id = (select auth.uid())
        and p.department_id = any (p_department_ids))
    or exists (
      select 1 from public.hr_ssf_employees e
      where e.org_id = p_org and e.member_id = (select auth.uid())
        and (e.termination_date is null or e.termination_date > current_date)
        and e.home_branch = any (p_branch_codes))
  ), false)
$$;

revoke all on function private.kb_audience_allows(uuid, text[], uuid[], text[]) from public, anon, service_role;
grant execute on function private.kb_audience_allows(uuid, text[], uuid[], text[]) to authenticated;

-- One row per question. Text is redacted by obserpd (internal/kbsec) before it
-- arrives; nothing here is ever updated or deleted by the application.
create table private.kb_ask_audit (
  id bigint generated always as identity primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null,
  asked_at timestamptz not null default now(),
  question_redacted text not null check (length(question_redacted) <= 2000),
  question_sha256 text not null check (question_sha256 ~ '^[0-9a-f]{64}$'),
  answer_redacted text not null default '' check (length(answer_redacted) <= 2000),
  cited_article_ids uuid[] not null default '{}',
  refused boolean not null
);
create index kb_ask_audit_org_time_idx on private.kb_ask_audit (org_id, asked_at desc);

alter table private.kb_ask_audit enable row level security;
alter table private.kb_ask_audit force row level security;
revoke all on private.kb_ask_audit from public, anon, authenticated, service_role;

-- The caller and time come from the session, never from arguments. A long
-- unbroken digit run means redaction was skipped, so the row is refused.
create or replace function public.kb_record_ask_audit(
  p_org_id uuid,
  p_question text,
  p_answer text,
  p_article_ids text[],
  p_refused boolean
)
returns bigint
language plpgsql
security definer
set search_path = ''
as $$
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
  insert into private.kb_ask_audit (org_id, user_id, question_redacted, question_sha256, answer_redacted, cited_article_ids, refused)
  values (
    p_org_id, (select auth.uid()), p_question,
    encode(pg_catalog.sha256(convert_to(p_question, 'UTF8')), 'hex'),
    coalesce(p_answer, ''), coalesce(p_article_ids, '{}')::uuid[], p_refused)
  returning id into v_id;
  return v_id;
end;
$$;

revoke all on function public.kb_record_ask_audit(uuid, text, text, text[], boolean) from public, anon, service_role;
grant execute on function public.kb_record_ask_audit(uuid, text, text, text[], boolean) to authenticated;
