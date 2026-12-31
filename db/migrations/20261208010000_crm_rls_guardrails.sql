-- Follow-up to KAN-149 (#827, #831), owner decision 2026-11-19: bring the CRM tables in line with the row level
-- security audit, and move the notification source policy to the once-per-statement form. Who may see or write which
-- row does not change. Nothing here edits an applied migration.
--
-- 1. Foreign keys. Each CRM table has a composite foreign key (org_id, connection_id) to inbox_connections(org_id, id)
--    with no index that leads with both columns (the jobs table is indexed by (org_id, scheduled_at), the audience
--    tables by their primary keys, which lead with connection_id). Deleting a connection scanned every child table, and
--    supabase/audit/check_fk_indexes.sql failed.
-- 2. Policies. The four CRM tables were written with the per-row helper calls (has_any_module, has_module_action,
--    workspace_sso_allowed) that perf F1 (20261205010000) replaced everywhere else. Measured as an authenticated owner
--    on 300 rows: the scheduled posts list took 364 ms and the audience posts list 353 ms, about 1.2 ms a row.
--    Each policy is rewritten to the form 20261205010000 gave the same expression on every other table, and the
--    expression it replaces is checked first, so nothing else can be altered by mistake. The restrictive delete guard
--    (guardrail_module_delete) that supabase/audit/guardrails.sql requires for every module table already exists on
--    all four tables (20261206030000 and 20261207020000); this migration asserts it.
-- 3. notification_source_access. Its helper, private.notification_source_allowed(org, event), ran once per
--    notification row (about 0.1 ms a row, 15 ms for the 126 rows of one member, on every 5 second poll of the
--    notification stream). The decision depends only on the caller, the workspace and the event, and the event is one
--    of the 25 values of notifications_event_check, so private.notification_source_pairs() answers it for all of them
--    at once and the policy looks the (workspace, event) pair up in a hashed subplan, the same shape as
--    private.record_permission_pairs() (20261205020000). supabase/tests/rls_initplan_parity.sql compares the two forms
--    for every caller, workspace and event; supabase/audit/guardrails.sql pins the whole family.

-- 1. Foreign key indexes. Plain index builds: the tables are small (worker-written audience rows, a queue of posts).
create index if not exists crm_audience_posts_org_id_connection_id_fk_idx on public.crm_audience_posts (org_id, connection_id);
create index if not exists crm_audience_snapshots_org_id_connection_id_fk_idx on public.crm_audience_snapshots (org_id, connection_id);
create index if not exists crm_audience_sync_org_id_connection_id_fk_idx on public.crm_audience_sync (org_id, connection_id);
create index if not exists crm_publishing_jobs_org_id_connection_id_fk_idx on public.crm_publishing_jobs (org_id, connection_id);

-- 2. CRM policies: per-row helper calls to once-per-statement forms.
do $$
declare
  crm_tables constant text[] := array['crm_publishing_jobs','crm_audience_snapshots','crm_audience_posts','crm_audience_sync'];
  sso_old constant text := 'private.workspace_sso_allowed(org_id)';
  sso_new constant text := 'org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[])';
  any_old constant text := 'private.has_any_module(org_id, ''{crm_inbox}''::text[])';
  any_new constant text := 'org_id = any ((select private.module_org_ids(''{crm_inbox}''::text[]))::uuid[])';
  view_old constant text := 'private.has_module_action(org_id, ''crm_inbox''::text, ''access''::text)';
  view_new constant text := 'org_id = any ((select private.module_action_org_ids(''crm_inbox''::text, ''access''::text))::uuid[])';
  t text; item record; current_using text; current_check text; rewritten integer := 0; remaining integer;
begin
  foreach t in array crm_tables loop
    for item in select * from (values
        ('workspace_sso_session', sso_old, sso_old, sso_new, sso_new),
        ('guardrail_module_read', any_old, null, any_new, null),
        ('guardrail_module_insert', null, any_old, null, any_new),
        ('guardrail_module_update', any_old, any_old, any_new, any_new),
        ('guardrail_module_delete', any_old, null, any_new, null),
        ('module_view', view_old, null, view_new, null)
      ) v(policy, old_using, old_check, new_using, new_check) loop
      select pg_get_expr(p.polqual, p.polrelid), pg_get_expr(p.polwithcheck, p.polrelid)
        into current_using, current_check
      from pg_policy p
      where p.polrelid = ('public.' || t)::regclass and p.polname = item.policy and not p.polpermissive
        and p.polroles = array['authenticated'::regrole::oid];
      -- A missing policy is the gap the audit reports (a missing delete guard on a module table); never create one here
      -- from a guess, and never rewrite an expression this migration was not written for.
      if not found then
        raise exception 'public.%: restrictive policy % for authenticated is missing', t, item.policy;
      end if;
      if current_using is distinct from item.old_using or current_check is distinct from item.old_check then
        raise exception 'policy % on public.% is not the expected per-row form (using %, check %); refusing to rewrite it',
          item.policy, t, current_using, current_check;
      end if;
      execute format('alter policy %I on public.%I%s%s', item.policy, t,
        case when item.new_using is not null then format(' using (%s)', item.new_using) else '' end,
        case when item.new_check is not null then format(' with check (%s)', item.new_check) else '' end);
      rewritten := rewritten + 1;
    end loop;
  end loop;

  select count(*) into remaining
  from pg_policy p cross join lateral unnest(array[pg_get_expr(p.polqual, p.polrelid), pg_get_expr(p.polwithcheck, p.polrelid)]) e(expr)
  where p.polrelid = any (select ('public.' || c)::regclass from unnest(crm_tables) c)
    and e.expr ~ 'private\.(has_any_module|has_module_action|workspace_sso_allowed)\(';
  if remaining <> 0 then
    raise exception '% CRM policy expressions still call a per-row helper', remaining;
  end if;
  raise notice 'crm rls guardrails: % policies rewritten', rewritten;
end;
$$;

-- 3. notification_source_access.
-- The (workspace, event) pairs where private.notification_source_allowed(org, event) is true for the caller. Same
-- conditions as private.mobile_push_allowed(org, auth.uid(), event), which it replaces row by row: an active
-- membership (an owner or admin for the five events a member may not receive), the notifications module, and the
-- module the event comes from (private.notification_event_permission, called here rather than restated). An event that
-- is not listed has no permission, so the per-row form denied it and this set leaves it out.
create function private.notification_source_pairs()
returns table(org_id uuid, event text) language sql stable security definer set search_path = '' rows 30 as $$
  select m.org_id, e.event
  from (
    select mm.org_id, mm.user_id, mm.role from public.memberships mm
    where mm.user_id = (select auth.uid()) and mm.deactivated_at is null
      and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key = u.role_key
        where u.org_id = mm.org_id and u.user_id = mm.user_id and r.permission_key = 'notifications:access')
  ) m
  cross join unnest(array['ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in',
    'approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached',
    'telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested',
    'hr_request_changed','hr_employee_due','invitation_expiring','meeting_invited','ticket_due','inbox_assigned',
    'work_approval_requested','chat_mentioned','work_assigned']::text[]) e(event)
  where (e.event <> all ('{approval_requested,work_approval_requested,invitation_accepted,invitation_expiring,hr_employee_due}'::text[])
      or m.role in ('owner', 'admin'))
    and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key = u.role_key
      where u.org_id = m.org_id and u.user_id = m.user_id and r.permission_key = private.notification_event_permission(e.event));
$$;
revoke all on function private.notification_source_pairs() from public, anon, service_role;
grant execute on function private.notification_source_pairs() to authenticated;
comment on function private.notification_source_pairs() is
  'Per-statement form of private.notification_source_allowed (which is private.mobile_push_allowed for the caller): the (workspace, event) pairs the caller may read. The event list is the notifications_event_check list, and the migration that added this function refuses to run if the two differ. Pinned with notification_source_allowed, mobile_push_allowed and notification_event_permission in supabase/audit/guardrails.sql: change one and the audit fails until all are reviewed.';
comment on function private.notification_source_allowed(uuid, text) is
  'The per-row form of the notification_source_access policy, kept as the reference that supabase/tests/rls_initplan_parity.sql compares private.notification_source_pairs() with. Pinned with its family in supabase/audit/guardrails.sql.';

do $$
declare
  listed text[]; checked text[]; unmapped text[]; current_using text; current_check text;
  per_row constant text := 'private.notification_source_allowed(org_id, event)';
  pairs constant text := '(org_id, event) in (select p.org_id, p.event from private.notification_source_pairs() p)';
begin
  -- Fail the migration, not the poll, if the event list and the table constraint have drifted apart: an event the
  -- constraint allows but the list misses would be denied by the pairs form and allowed by the per-row form.
  select array_agg(distinct m[1] order by m[1]) into checked
  from pg_constraint c cross join lateral regexp_matches(pg_get_constraintdef(c.oid), '''([a-z_]+)''::text', 'g') m
  where c.conrelid = 'public.notifications'::regclass and c.conname = 'notifications_event_check';
  select array_agg(m[1] order by m[1]) into listed
  from regexp_matches(substring(pg_get_functiondef('private.notification_source_pairs()'::regprocedure) from 'unnest\(array\[(.*?)\]::text\[\]\)'),
    '''([a-z_]+)''', 'g') m;
  if listed is distinct from checked then
    raise exception 'notification_source_pairs lists % but notifications_event_check allows %', listed, checked;
  end if;
  select array_agg(e order by e) into unmapped from unnest(checked) e where private.notification_event_permission(e) is null;
  if unmapped is not null then
    raise exception 'events without a source permission would be denied by both forms: %', unmapped;
  end if;

  select pg_get_expr(p.polqual, p.polrelid), pg_get_expr(p.polwithcheck, p.polrelid) into current_using, current_check
  from pg_policy p
  where p.polrelid = 'public.notifications'::regclass and p.polname = 'notification_source_access'
    and not p.polpermissive and p.polcmd = '*' and p.polroles = array['authenticated'::regrole::oid];
  if current_using is distinct from per_row or current_check is distinct from per_row then
    raise exception 'notification_source_access is not the expected per-row form (using %, check %); refusing to rewrite it', current_using, current_check;
  end if;
  execute format('alter policy notification_source_access on public.notifications using (%s) with check (%s)', pairs, pairs);
end;
$$;
