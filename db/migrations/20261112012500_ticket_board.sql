-- Built-in ticket and sprint board for assigning and tracking project delivery work.

create function private.ticket_writer(target_org uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select private.is_org_member(target_org) and exists (
    select 1 from public.memberships
    where org_id = target_org
      and user_id = (select auth.uid())
      and role in ('owner', 'admin', 'member')
  );
$$;
revoke all on function private.ticket_writer(uuid) from public, anon, service_role;
grant execute on function private.ticket_writer(uuid) to authenticated;

create table public.ticket_counters (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  last_number integer not null default 0 check (last_number >= 0)
);

create table public.ticket_board_columns (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  key text not null check (key ~ '^[a-z][a-z0-9_]{0,39}$'),
  label text not null check (length(btrim(label)) between 1 and 60),
  position integer not null default 0 check (position between 0 and 100),
  is_done boolean not null default false,
  wip_limit integer check (wip_limit is null or (wip_limit between 1 and 500)),
  created_at timestamptz not null default now(),
  unique (org_id, id),
  unique (org_id, key)
);
create index ticket_board_columns_org_pos_idx
  on public.ticket_board_columns(org_id, position, created_at, id);

create table public.ticket_sprints (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  project_id uuid,
  name text not null check (length(btrim(name)) between 1 and 120),
  goal text not null default '' check (length(goal) <= 1000),
  start_date date not null,
  end_date date not null,
  status text not null default 'planned' check (status in ('planned', 'active', 'completed')),
  completed_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  check (end_date >= start_date),
  foreign key (org_id, project_id) references public.projects(org_id, id) on delete cascade
);
create index ticket_sprints_org_status_idx
  on public.ticket_sprints(org_id, status, start_date desc, id);
create index ticket_sprints_org_project_fk_idx
  on public.ticket_sprints(org_id, project_id);

create table public.tickets (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  project_id uuid not null,
  sprint_id uuid,
  ticket_number integer not null default 0 check (ticket_number >= 1),
  title text not null check (length(btrim(title)) between 1 and 240),
  description text not null default '' check (length(description) <= 20000),
  ticket_type text not null default 'task' check (ticket_type in ('task', 'bug', 'feature', 'chore')),
  priority text not null default 'medium' check (priority in ('low', 'medium', 'high', 'urgent')),
  status text not null default 'todo' check (status ~ '^[a-z][a-z0-9_]{0,39}$'),
  position integer not null default 0 check (position between 0 and 1000000),
  assignee uuid,
  reporter uuid not null default auth.uid() references auth.users(id),
  labels text[] not null default '{}' check (cardinality(labels) <= 12 and array_position(labels, null) is null),
  due_date date,
  estimate integer check (estimate is null or (estimate between 0 and 500)),
  done boolean not null default false,
  completed_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  unique (org_id, ticket_number),
  foreign key (org_id, project_id) references public.projects(org_id, id) on delete cascade,
  foreign key (org_id, sprint_id) references public.ticket_sprints(org_id, id) on delete set null (sprint_id),
  foreign key (org_id, assignee) references public.memberships(org_id, user_id) on delete set null (assignee)
);
create index tickets_org_status_pos_idx on public.tickets(org_id, status, position, id);
create index tickets_org_project_idx on public.tickets(org_id, project_id, status, id);
create index tickets_org_sprint_idx on public.tickets(org_id, sprint_id, position, id);
create index tickets_org_assignee_idx on public.tickets(org_id, assignee, done, due_date);
create index tickets_reporter_fk_idx on public.tickets(reporter);

create table public.ticket_comments (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  ticket_id uuid not null,
  author_id uuid not null default auth.uid() references auth.users(id),
  body text not null check (length(btrim(body)) between 1 and 10000),
  mentioned_user_ids uuid[] not null default '{}' check (cardinality(mentioned_user_ids) <= 25 and array_position(mentioned_user_ids, null) is null),
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, ticket_id) references public.tickets(org_id, id) on delete cascade
);
create index ticket_comments_ticket_idx
  on public.ticket_comments(org_id, ticket_id, created_at asc, id);
create index ticket_comments_author_id_fk_idx
  on public.ticket_comments(author_id);

create table public.ticket_attachments (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  ticket_id uuid not null,
  path text not null unique,
  filename text not null check (length(filename) between 1 and 255),
  size bigint not null check (size between 1 and 10485760),
  content_type text not null check (content_type in ('application/pdf', 'image/jpeg', 'image/png', 'image/webp', 'text/plain', 'text/csv')),
  uploaded_by uuid not null default auth.uid() references auth.users(id),
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, ticket_id) references public.tickets(org_id, id) on delete cascade,
  check (path = org_id::text || '/' || ticket_id::text || '/' || id::text)
);
create index ticket_attachments_ticket_idx
  on public.ticket_attachments(org_id, ticket_id, created_at desc, id);
create index ticket_attachments_uploaded_by_fk_idx
  on public.ticket_attachments(uploaded_by);

create table public.ticket_events (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  ticket_id uuid not null,
  actor_id uuid references auth.users(id) on delete set null,
  event_type text not null check (event_type in ('created', 'status_changed', 'assigned', 'sprint_changed', 'commented', 'updated', 'time_logged')),
  summary text not null check (length(btrim(summary)) between 1 and 500),
  meta jsonb not null default '{}'::jsonb,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, ticket_id) references public.tickets(org_id, id) on delete cascade
);
create index ticket_events_ticket_idx
  on public.ticket_events(org_id, ticket_id, created_at desc, id);
create index ticket_events_actor_id_fk_idx
  on public.ticket_events(actor_id);

create table public.ticket_notifications (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  recipient_id uuid not null,
  actor_id uuid references auth.users(id) on delete set null,
  ticket_id uuid not null,
  kind text not null check (kind in ('assigned', 'mentioned', 'status_changed')),
  message text not null check (length(btrim(message)) between 1 and 500),
  read_at timestamptz,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, recipient_id) references public.memberships(org_id, user_id) on delete cascade,
  foreign key (org_id, ticket_id) references public.tickets(org_id, id) on delete cascade
);
create index ticket_notifications_recipient_idx
  on public.ticket_notifications(org_id, recipient_id, read_at nulls first, created_at desc, id);
create index ticket_notifications_org_ticket_fk_idx
  on public.ticket_notifications(org_id, ticket_id);
create index ticket_notifications_actor_id_fk_idx
  on public.ticket_notifications(actor_id);

create table public.ticket_time_links (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  ticket_id uuid not null,
  time_entry_id uuid not null,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  unique (org_id, time_entry_id),
  foreign key (org_id, ticket_id) references public.tickets(org_id, id) on delete cascade,
  foreign key (org_id, time_entry_id) references public.time_entries(org_id, id) on delete cascade
);
create index ticket_time_links_ticket_idx
  on public.ticket_time_links(org_id, ticket_id, created_at desc, id);

create trigger set_updated_at before update on public.ticket_sprints
  for each row execute function public.set_updated_at();
create trigger set_updated_at before update on public.tickets
  for each row execute function public.set_updated_at();

do $$
declare target text;
begin
  foreach target in array array[
    'ticket_counters',
    'ticket_board_columns',
    'ticket_sprints',
    'tickets',
    'ticket_comments',
    'ticket_attachments',
    'ticket_events',
    'ticket_notifications',
    'ticket_time_links'
  ] loop
    execute format('alter table public.%I enable row level security', target);
    execute format('alter table public.%I force row level security', target);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', target);
    if target <> 'ticket_counters' then
      execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()', target);
    end if;
  end loop;
end $$;

-- Board columns: readable by all workspace members; managed by workspace staff (owner/admin).
grant select, insert, delete on public.ticket_board_columns to authenticated;
grant update (label, position, is_done, wip_limit) on public.ticket_board_columns to authenticated;
create policy ticket_board_columns_read on public.ticket_board_columns
  for select to authenticated using (private.is_org_member(org_id));
create policy ticket_board_columns_insert on public.ticket_board_columns
  for insert to authenticated with check (private.is_org_staff(org_id));
create policy ticket_board_columns_update on public.ticket_board_columns
  for update to authenticated
  using (private.is_org_staff(org_id))
  with check (private.is_org_staff(org_id));
create policy ticket_board_columns_delete on public.ticket_board_columns
  for delete to authenticated using (private.is_org_staff(org_id));

-- Sprints: readable by members; created/updated by ticket writers; deleted by staff.
grant select, insert, delete on public.ticket_sprints to authenticated;
grant update (project_id, name, goal, start_date, end_date, status, completed_at) on public.ticket_sprints to authenticated;
create policy ticket_sprints_read on public.ticket_sprints
  for select to authenticated using (private.is_org_member(org_id));
create policy ticket_sprints_insert on public.ticket_sprints
  for insert to authenticated with check (private.ticket_writer(org_id));
create policy ticket_sprints_update on public.ticket_sprints
  for update to authenticated
  using (private.ticket_writer(org_id))
  with check (private.ticket_writer(org_id));
create policy ticket_sprints_delete on public.ticket_sprints
  for delete to authenticated using (private.is_org_staff(org_id));

-- Tickets: readable by members; created/updated by ticket writers; deleted by staff.
grant select, delete on public.tickets to authenticated;
grant insert (id, org_id, project_id, sprint_id, title, description, ticket_type, priority, status, position, assignee, reporter, labels, due_date, estimate)
  on public.tickets to authenticated;
grant update (project_id, sprint_id, title, description, ticket_type, priority, status, position, assignee, labels, due_date, estimate)
  on public.tickets to authenticated;
create policy tickets_read on public.tickets
  for select to authenticated using (private.is_org_member(org_id));
create policy tickets_insert on public.tickets
  for insert to authenticated
  with check (private.ticket_writer(org_id) and reporter = (select auth.uid()));
create policy tickets_update on public.tickets
  for update to authenticated
  using (private.ticket_writer(org_id))
  with check (private.ticket_writer(org_id));
create policy tickets_delete on public.tickets
  for delete to authenticated using (private.is_org_staff(org_id));

-- Comments: readable by members; created by author with ticket_writer; deleted by author or staff.
grant select, insert, delete on public.ticket_comments to authenticated;
create policy ticket_comments_read on public.ticket_comments
  for select to authenticated using (private.is_org_member(org_id));
create policy ticket_comments_insert on public.ticket_comments
  for insert to authenticated
  with check (private.ticket_writer(org_id) and author_id = (select auth.uid()));
create policy ticket_comments_delete on public.ticket_comments
  for delete to authenticated
  using (private.ticket_writer(org_id) and (author_id = (select auth.uid()) or private.is_org_staff(org_id)));

-- Attachments: readable by members; uploaded by ticket writers.
grant select, insert on public.ticket_attachments to authenticated;
create policy ticket_attachments_read on public.ticket_attachments
  for select to authenticated using (private.is_org_member(org_id));
create policy ticket_attachments_insert on public.ticket_attachments
  for insert to authenticated
  with check (private.ticket_writer(org_id) and uploaded_by = (select auth.uid()));

-- Events (activity history): read-only to workspace members; written via triggers.
grant select on public.ticket_events to authenticated;
create policy ticket_events_read on public.ticket_events
  for select to authenticated using (private.is_org_member(org_id));

-- Notifications: recipient-scoped read and mark-as-read; written via triggers.
grant select on public.ticket_notifications to authenticated;
grant update (read_at) on public.ticket_notifications to authenticated;
create policy ticket_notifications_read on public.ticket_notifications
  for select to authenticated
  using (private.is_org_member(org_id) and recipient_id = (select auth.uid()));
create policy ticket_notifications_update on public.ticket_notifications
  for update to authenticated
  using (private.is_org_member(org_id) and recipient_id = (select auth.uid()))
  with check (private.is_org_member(org_id) and recipient_id = (select auth.uid()));

-- Time links: readable by members; created/deleted by ticket writers.
grant select, insert, delete on public.ticket_time_links to authenticated;
create policy ticket_time_links_read on public.ticket_time_links
  for select to authenticated using (private.is_org_member(org_id));
create policy ticket_time_links_insert on public.ticket_time_links
  for insert to authenticated with check (private.ticket_writer(org_id));
create policy ticket_time_links_delete on public.ticket_time_links
  for delete to authenticated using (private.ticket_writer(org_id));

-- Storage bucket and object policies for non-native attachment storage.
insert into storage.buckets (id, name, public, file_size_limit, allowed_mime_types)
values (
  'ticket-attachments',
  'ticket-attachments',
  false,
  10485760,
  array['application/pdf', 'image/jpeg', 'image/png', 'image/webp', 'text/plain', 'text/csv']
)
on conflict (id) do nothing;

create function private.can_access_ticket_attachment(object_name text, write_mode boolean default false)
returns boolean
language plpgsql
stable
set search_path = ''
as $$
declare parts text[] := string_to_array(object_name, '/');
begin
  if array_length(parts, 1) <> 3 then
    return false;
  end if;
  if parts[3]::uuid is null then
    return false;
  end if;
  if write_mode then
    if not private.ticket_writer(parts[1]::uuid) then
      return false;
    end if;
  else
    if not private.is_org_member(parts[1]::uuid) then
      return false;
    end if;
  end if;
  return exists (
    select 1 from public.tickets
    where org_id = parts[1]::uuid and id = parts[2]::uuid
  );
exception when invalid_text_representation then
  return false;
end;
$$;
revoke all on function private.can_access_ticket_attachment(text, boolean) from public, anon, service_role;
grant execute on function private.can_access_ticket_attachment(text, boolean) to authenticated;

create policy ticket_attachments_storage_read on storage.objects
  for select to authenticated
  using (bucket_id = 'ticket-attachments' and private.can_access_ticket_attachment(name, false));
create policy ticket_attachments_storage_insert on storage.objects
  for insert to authenticated
  with check (
    bucket_id = 'ticket-attachments'
    and owner_id = (select auth.uid())::text
    and private.can_access_ticket_attachment(name, true)
  );
create policy ticket_attachments_storage_cleanup on storage.objects
  for delete to authenticated
  using (
    bucket_id = 'ticket-attachments'
    and owner_id = (select auth.uid())::text
    and private.can_access_ticket_attachment(name, true)
    and not exists (select 1 from public.ticket_attachments a where a.path = name)
  );

-- Sequential per-org ticket numbering and integrity triggers.
create function private.next_ticket_number(target_org uuid)
returns integer
language plpgsql
security definer
set search_path = ''
as $$
declare next_num integer;
begin
  if not (
    (session_user in ('postgres', 'boombignose') and pg_catalog.current_setting('role', true) in ('none', 'postgres', 'boombignose'))
    or private.ticket_writer(target_org)
  ) then
    raise exception 'Ticket write permission required' using errcode = '42501';
  end if;
  insert into public.ticket_counters (org_id, last_number)
  values (target_org, 1)
  on conflict (org_id) do update
    set last_number = public.ticket_counters.last_number + 1
  returning last_number into next_num;
  return next_num;
end;
$$;
revoke all on function private.next_ticket_number(uuid) from public, anon, service_role;
grant execute on function private.next_ticket_number(uuid) to authenticated;

create function private.bump_ticket_counter(target_org uuid, supplied integer)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if supplied is null or supplied < 1 then
    return;
  end if;
  insert into public.ticket_counters (org_id, last_number)
  values (target_org, supplied)
  on conflict (org_id) do update
    set last_number = greatest(public.ticket_counters.last_number, excluded.last_number);
end;
$$;
revoke all on function private.bump_ticket_counter(uuid, integer) from public, anon, service_role;
grant execute on function private.bump_ticket_counter(uuid, integer) to authenticated;

create function private.guard_ticket_board_column_delete()
returns trigger
language plpgsql
set search_path = ''
as $$
begin
  if exists (
    select 1 from public.tickets
    where org_id = old.org_id and status = old.key
  ) then
    raise exception 'Move tickets out of column before deleting it' using errcode = '23514';
  end if;
  return old;
end;
$$;
create trigger guard_ticket_board_column_delete
  before delete on public.ticket_board_columns
  for each row execute function private.guard_ticket_board_column_delete();

create function private.guard_ticket()
returns trigger
language plpgsql
set search_path = ''
as $$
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
    if new.reporter is null or not exists (
      select 1 from public.memberships
      where org_id = new.org_id and user_id = new.reporter
    ) then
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
$$;
create trigger guard_ticket
  before insert or update on public.tickets
  for each row execute function private.guard_ticket();

create function private.after_ticket_change()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare
  actor uuid := (select auth.uid());
  recipient uuid;
  short_title text := left(btrim(new.title), 140);
begin
  if tg_op = 'INSERT' then
    insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
    values (
      new.org_id,
      new.id,
      coalesce(actor, new.reporter),
      'created',
      format('Created TKT-%s in %s', new.ticket_number, new.status),
      jsonb_build_object('status', new.status, 'priority', new.priority, 'ticketType', new.ticket_type)
    );
    if new.assignee is not null and new.assignee is distinct from coalesce(actor, new.reporter) then
      insert into public.ticket_notifications (org_id, recipient_id, actor_id, ticket_id, kind, message)
      values (
        new.org_id,
        new.assignee,
        coalesce(actor, new.reporter),
        new.id,
        'assigned',
        format('Assigned TKT-%s: %s', new.ticket_number, short_title)
      );
    end if;
    return null;
  end if;

  if new.status is distinct from old.status then
    insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
    values (
      new.org_id,
      new.id,
      actor,
      'status_changed',
      format('Moved from %s to %s', old.status, new.status),
      jsonb_build_object('from', old.status, 'to', new.status)
    );
    for recipient in
      select distinct candidate
      from unnest(array[new.assignee, new.reporter]) as candidate
      where candidate is not null
        and candidate is distinct from actor
        and exists (
          select 1 from public.memberships m
          where m.org_id = new.org_id and m.user_id = candidate
        )
    loop
      insert into public.ticket_notifications (org_id, recipient_id, actor_id, ticket_id, kind, message)
      values (
        new.org_id,
        recipient,
        actor,
        new.id,
        'status_changed',
        format('TKT-%s moved from %s to %s: %s', new.ticket_number, old.status, new.status, short_title)
      );
    end loop;
  end if;

  if new.assignee is distinct from old.assignee then
    insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
    values (
      new.org_id,
      new.id,
      actor,
      'assigned',
      (case when new.assignee is null then 'Cleared assignee' else 'Updated assignee' end),
      jsonb_build_object('assignee', new.assignee)
    );
    if new.assignee is not null and new.assignee is distinct from actor then
      insert into public.ticket_notifications (org_id, recipient_id, actor_id, ticket_id, kind, message)
      values (
        new.org_id,
        new.assignee,
        actor,
        new.id,
        'assigned',
        format('Assigned TKT-%s: %s', new.ticket_number, short_title)
      );
    end if;
  end if;

  if new.sprint_id is distinct from old.sprint_id then
    insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
    values (
      new.org_id,
      new.id,
      actor,
      'sprint_changed',
      (case when new.sprint_id is null then 'Moved to backlog' else 'Assigned to sprint' end),
      jsonb_build_object('sprintId', new.sprint_id)
    );
  end if;

  if new.status is not distinct from old.status
    and new.assignee is not distinct from old.assignee
    and new.sprint_id is not distinct from old.sprint_id
    and (new.title, new.description, new.ticket_type, new.priority, new.labels, new.due_date, new.estimate, new.project_id)
      is distinct from (old.title, old.description, old.ticket_type, old.priority, old.labels, old.due_date, old.estimate, old.project_id)
  then
    insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
    values (new.org_id, new.id, actor, 'updated', 'Updated ticket details', '{}'::jsonb);
  end if;

  return null;
end;
$$;
revoke all on function private.after_ticket_change() from public, anon, authenticated, service_role;
create trigger after_ticket_change
  after insert or update on public.tickets
  for each row execute function private.after_ticket_change();

create function private.guard_ticket_comment()
returns trigger
language plpgsql
set search_path = ''
as $$
declare
  deduped uuid[] := '{}';
  candidate uuid;
begin
  if new.author_id is null then
    new.author_id := (select auth.uid());
  end if;
  if new.mentioned_user_ids is not null then
    foreach candidate in array new.mentioned_user_ids loop
      if not (candidate = any(deduped)) and exists (
        select 1 from public.memberships
        where org_id = new.org_id and user_id = candidate
      ) then
        deduped := array_append(deduped, candidate);
      end if;
    end loop;
  end if;
  new.mentioned_user_ids := deduped;
  return new;
end;
$$;
create trigger guard_ticket_comment
  before insert on public.ticket_comments
  for each row execute function private.guard_ticket_comment();

create function private.after_ticket_comment()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare
  parent_ticket public.tickets;
  mentioned uuid;
begin
  select * into parent_ticket
  from public.tickets
  where org_id = new.org_id and id = new.ticket_id;

  insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
  values (
    new.org_id,
    new.ticket_id,
    new.author_id,
    'commented',
    'Added a comment',
    jsonb_build_object('commentId', new.id)
  );

  foreach mentioned in array new.mentioned_user_ids loop
    if mentioned is distinct from new.author_id then
      insert into public.ticket_notifications (org_id, recipient_id, actor_id, ticket_id, kind, message)
      values (
        new.org_id,
        mentioned,
        new.author_id,
        new.ticket_id,
        'mentioned',
        format('Mentioned you on TKT-%s: %s', parent_ticket.ticket_number, left(btrim(parent_ticket.title), 140))
      );
    end if;
  end loop;

  return null;
end;
$$;
revoke all on function private.after_ticket_comment() from public, anon, authenticated, service_role;
create trigger after_ticket_comment
  after insert on public.ticket_comments
  for each row execute function private.after_ticket_comment();

create function private.after_ticket_attachment()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
  values (
    new.org_id,
    new.ticket_id,
    new.uploaded_by,
    'updated',
    format('Attached %s', left(new.filename, 120)),
    jsonb_build_object('attachmentId', new.id)
  );
  return null;
end;
$$;
revoke all on function private.after_ticket_attachment() from public, anon, authenticated, service_role;
create trigger after_ticket_attachment
  after insert on public.ticket_attachments
  for each row execute function private.after_ticket_attachment();

create function private.guard_ticket_time_link()
returns trigger
language plpgsql
set search_path = ''
as $$
declare
  ticket_project uuid;
  entry_project uuid;
begin
  select project_id into ticket_project
  from public.tickets
  where org_id = new.org_id and id = new.ticket_id;

  select project_id into entry_project
  from public.time_entries
  where org_id = new.org_id and id = new.time_entry_id;

  if ticket_project is null or entry_project is null or ticket_project <> entry_project then
    raise exception 'Ticket and time entry must belong to the same project' using errcode = '23514';
  end if;
  return new;
end;
$$;
create trigger guard_ticket_time_link
  before insert on public.ticket_time_links
  for each row execute function private.guard_ticket_time_link();

create function private.after_ticket_time_link()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare entry_minutes integer;
begin
  select minutes into entry_minutes
  from public.time_entries
  where org_id = new.org_id and id = new.time_entry_id;

  insert into public.ticket_events (org_id, ticket_id, actor_id, event_type, summary, meta)
  values (
    new.org_id,
    new.ticket_id,
    (select auth.uid()),
    'time_logged',
    format('Logged %s min on timesheet', coalesce(entry_minutes, 0)),
    jsonb_build_object('timeEntryId', new.time_entry_id, 'minutes', coalesce(entry_minutes, 0))
  );
  return null;
end;
$$;
revoke all on function private.after_ticket_time_link() from public, anon, authenticated, service_role;
create trigger after_ticket_time_link
  after insert on public.ticket_time_links
  for each row execute function private.after_ticket_time_link();
