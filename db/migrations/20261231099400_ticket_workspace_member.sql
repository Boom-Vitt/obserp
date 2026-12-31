-- Ticket board coworker check (owner answer of 2026-12-11 on item 266, reading A): staff may @mention, or name as
-- reporter, a coworker they cannot otherwise see. guard_ticket and guard_ticket_comment run as the caller, and a member
-- reads only their own memberships row, so they now ask private.is_workspace_member, a security-definer helper that
-- answers yes or no for one user in a workspace the caller belongs to and exposes no list. The tickets insert policy
-- still requires reporter = auth.uid(), so a forged reporter is refused with 42501.
-- Both triggers start from their latest definitions (20261112012500); the only change in each:
--   guard_ticket:         not exists (select 1 from public.memberships where org_id = new.org_id and user_id = new.reporter)
--                      -> not private.is_workspace_member(new.org_id, new.reporter)
--   guard_ticket_comment: exists (select 1 from public.memberships where org_id = new.org_id and user_id = candidate)
--                      -> private.is_workspace_member(new.org_id, candidate)
-- The helper also counts only active members (deactivated_at is null): a deactivated coworker can no longer be
-- @mentioned or named as reporter, which the old caller-visible lookup did not check.
begin;

create or replace function private.is_workspace_member(p_org uuid, p_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  -- A signed-in caller must belong to the workspace; a trusted server session (no auth.uid()) is not asked.
  select ((select auth.uid()) is null or private.is_org_member(p_org)) and exists(
    select 1 from public.memberships where org_id=p_org and user_id=p_user and deactivated_at is null)
$$;
revoke all on function private.is_workspace_member(uuid,uuid) from public, anon;
grant execute on function private.is_workspace_member(uuid,uuid) to authenticated;

create or replace function private.guard_ticket()
 RETURNS trigger
 LANGUAGE plpgsql
 SET search_path TO ''
AS $function$
declare
  custom_columns boolean;
  col_done boolean;
  sprint_project uuid;
  clean_labels text[] := '{}';
  lbl text;
  trimmed text;
begin
  if tg_op = 'INSERT' then
    if new.reporter is null then
      new.reporter := (select auth.uid());
    end if;
    if new.reporter is null or not private.is_workspace_member(new.org_id, new.reporter) then
      raise exception 'Reporter must belong to workspace' using errcode = '23514';
    end if;
    if new.ticket_number is null or new.ticket_number <= 0 then
      new.ticket_number := private.next_ticket_number(new.org_id);
    else
      perform private.bump_ticket_counter(new.org_id, new.ticket_number);
    end if;
    new.created_at := coalesce(new.created_at, now());
  else
    if (new.ticket_number, new.reporter, new.created_at) is distinct from (old.ticket_number, old.reporter, old.created_at) then
      raise exception 'Ticket provenance is immutable' using errcode = '23514';
    end if;
  end if;

  if new.sprint_id is not null then
    select project_id into sprint_project
    from public.ticket_sprints
    where org_id = new.org_id and id = new.sprint_id;
    if not found then
      raise exception 'Sprint unavailable in workspace' using errcode = '23514';
    end if;
    if sprint_project is not null and sprint_project <> new.project_id then
      raise exception 'Sprint belongs to a different project' using errcode = '23514';
    end if;
  end if;

  select exists (
    select 1 from public.ticket_board_columns where org_id = new.org_id
  ) into custom_columns;

  if custom_columns then
    select is_done into col_done
    from public.ticket_board_columns
    where org_id = new.org_id and key = new.status;
    if not found then
      raise exception 'Unknown board column status' using errcode = '23514';
    end if;
    new.done := col_done;
  else
    if new.status not in ('todo', 'in_progress', 'in_review', 'done') then
      raise exception 'Unknown board column status' using errcode = '23514';
    end if;
    new.done := (new.status = 'done');
  end if;

  if new.labels is not null then
    foreach lbl in array new.labels loop
      trimmed := lower(btrim(lbl));
      if trimmed = '' or length(trimmed) > 40 then
        raise exception 'Each label must be 1 to 40 characters' using errcode = '23514';
      end if;
      if not (trimmed = any(clean_labels)) then
        clean_labels := array_append(clean_labels, trimmed);
      end if;
    end loop;
  end if;
  new.labels := clean_labels;

  if tg_op = 'INSERT' then
    new.completed_at := (case when new.done then now() else null end);
  elsif new.done is distinct from old.done then
    new.completed_at := (case when new.done then now() else null end);
  else
    new.completed_at := old.completed_at;
  end if;

  return new;
end;
$function$;

create or replace function private.guard_ticket_comment()
 RETURNS trigger
 LANGUAGE plpgsql
 SET search_path TO ''
AS $function$
declare
  deduped uuid[] := '{}';
  candidate uuid;
begin
  if new.author_id is null then
    new.author_id := (select auth.uid());
  end if;
  if new.mentioned_user_ids is not null then
    foreach candidate in array new.mentioned_user_ids loop
      if not (candidate = any(deduped)) and private.is_workspace_member(new.org_id, candidate) then
        deduped := array_append(deduped, candidate);
      end if;
    end loop;
  end if;
  new.mentioned_user_ids := deduped;
  return new;
end;
$function$;

commit;
