-- Knowledge notes (#368): linked Markdown notes, automatic backlinks and ghost links,
-- shared daily logs, weekly digest source tables, and anchored comments.

create function private.knowledge_note_writer(target_org uuid)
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
revoke all on function private.knowledge_note_writer(uuid) from public, anon, service_role;
grant execute on function private.knowledge_note_writer(uuid) to authenticated;

create table public.knowledge_notes (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  slug text not null check (
    length(btrim(slug)) between 1 and 120
    and slug = lower(btrim(slug))
    and slug !~ '[[:space:]/\\?#]'
  ),
  title text not null check (length(btrim(title)) between 1 and 200),
  body text not null default '' check (length(body) <= 50000),
  kind text not null default 'note' check (kind in ('note', 'daily')),
  visibility text not null default 'workspace' check (visibility in ('workspace', 'staff', 'private')),
  log_date date check (log_date is null or isfinite(log_date)),
  author_id uuid not null default auth.uid() references auth.users(id),
  updated_by uuid not null default auth.uid() references auth.users(id),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, id),
  unique (org_id, slug),
  unique (org_id, log_date),
  check ((kind = 'daily') = (log_date is not null)),
  check (kind <> 'daily' or visibility in ('workspace', 'staff'))
);
create index knowledge_notes_org_kind_updated_idx
  on public.knowledge_notes(org_id, kind, updated_at desc, id);
create index knowledge_notes_author_id_fk_idx
  on public.knowledge_notes(author_id);
create index knowledge_notes_updated_by_fk_idx
  on public.knowledge_notes(updated_by);

create function private.can_read_knowledge_note(target_org uuid, target_note uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select private.is_org_member(target_org) and exists (
    select 1 from public.knowledge_notes n
    where n.org_id = target_org
      and n.id = target_note
      and (
        n.visibility = 'workspace'
        or (n.visibility = 'staff' and private.is_org_staff(target_org))
        or (n.visibility = 'private' and n.author_id = (select auth.uid()))
      )
  );
$$;
revoke all on function private.can_read_knowledge_note(uuid, uuid) from public, anon, service_role;
grant execute on function private.can_read_knowledge_note(uuid, uuid) to authenticated;

create table public.knowledge_note_links (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  source_note_id uuid not null,
  target_kind text not null check (target_kind in ('note', 'objective', 'task', 'ticket', 'customer')),
  target_id uuid,
  target_ref text not null check (length(btrim(target_ref)) between 1 and 200),
  display_label text not null check (length(btrim(display_label)) between 1 and 200),
  created_at timestamptz not null default now(),
  unique (org_id, source_note_id, target_kind, target_ref),
  foreign key (org_id, source_note_id) references public.knowledge_notes(org_id, id) on delete cascade
);
create index knowledge_note_links_target_ref_idx
  on public.knowledge_note_links(org_id, target_kind, target_ref);
create index knowledge_note_links_target_id_idx
  on public.knowledge_note_links(org_id, target_kind, target_id);

create table public.knowledge_daily_entries (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  note_id uuid not null,
  log_date date not null check (isfinite(log_date)),
  author_id uuid not null default auth.uid() references auth.users(id),
  body text not null check (length(btrim(body)) between 1 and 10000),
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, note_id) references public.knowledge_notes(org_id, id) on delete cascade
);
create index knowledge_daily_entries_note_idx
  on public.knowledge_daily_entries(org_id, note_id, created_at asc, id);
create index knowledge_daily_entries_org_date_idx
  on public.knowledge_daily_entries(org_id, log_date desc, created_at asc, id);
create index knowledge_daily_entries_author_id_fk_idx
  on public.knowledge_daily_entries(author_id);

create table public.knowledge_note_comments (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  note_id uuid not null,
  author_id uuid not null default auth.uid() references auth.users(id),
  anchor_heading text check (anchor_heading is null or length(btrim(anchor_heading)) between 1 and 120),
  anchor_quote text check (anchor_quote is null or length(btrim(anchor_quote)) between 1 and 300),
  body text not null check (length(btrim(body)) between 1 and 4000),
  resolved_at timestamptz,
  resolved_by uuid references auth.users(id),
  created_at timestamptz not null default now(),
  unique (org_id, id),
  check (anchor_heading is not null or anchor_quote is not null),
  check ((resolved_at is null) = (resolved_by is null)),
  foreign key (org_id, note_id) references public.knowledge_notes(org_id, id) on delete cascade
);
create index knowledge_note_comments_note_idx
  on public.knowledge_note_comments(org_id, note_id, created_at asc, id);
create index knowledge_note_comments_author_id_fk_idx
  on public.knowledge_note_comments(author_id);
create index knowledge_note_comments_resolved_by_fk_idx
  on public.knowledge_note_comments(resolved_by);

create trigger set_updated_at before update on public.knowledge_notes
  for each row execute function public.set_updated_at();

create trigger guard_tenant_identity before update on public.knowledge_notes
  for each row execute function private.guard_tenant_identity();
create trigger guard_tenant_identity before update on public.knowledge_note_comments
  for each row execute function private.guard_tenant_identity();

create function private.guard_knowledge_note_update()
returns trigger
language plpgsql
set search_path = ''
as $$
begin
  if new.author_id is distinct from old.author_id
     or new.kind is distinct from old.kind
     or new.log_date is distinct from old.log_date
     or new.created_at is distinct from old.created_at then
    raise exception 'Knowledge note identity fields are immutable' using errcode = '23514';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_knowledge_note_update() from public, anon, authenticated, service_role;
create trigger guard_knowledge_note_update
  before update on public.knowledge_notes
  for each row execute function private.guard_knowledge_note_update();

create function private.guard_knowledge_daily_entry()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare
  note_kind text;
  note_date date;
begin
  select kind, log_date into note_kind, note_date
  from public.knowledge_notes
  where org_id = new.org_id and id = new.note_id;

  if note_kind is distinct from 'daily' or note_date is distinct from new.log_date then
    raise exception 'Daily log entries must attach to the matching daily log note' using errcode = '23514';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_knowledge_daily_entry() from public, anon, authenticated, service_role;
create trigger guard_knowledge_daily_entry
  before insert on public.knowledge_daily_entries
  for each row execute function private.guard_knowledge_daily_entry();

create function private.after_knowledge_daily_entry()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  update public.knowledge_notes
  set updated_at = now(), updated_by = new.author_id
  where org_id = new.org_id and id = new.note_id;
  return null;
end;
$$;
revoke all on function private.after_knowledge_daily_entry() from public, anon, authenticated, service_role;
create trigger after_knowledge_daily_entry
  after insert on public.knowledge_daily_entries
  for each row execute function private.after_knowledge_daily_entry();

create function private.guard_knowledge_comment_update()
returns trigger
language plpgsql
set search_path = ''
as $$
begin
  if new.note_id is distinct from old.note_id
     or new.author_id is distinct from old.author_id
     or new.anchor_heading is distinct from old.anchor_heading
     or new.anchor_quote is distinct from old.anchor_quote
     or new.body is distinct from old.body
     or new.created_at is distinct from old.created_at then
    raise exception 'Anchored comment text and target are immutable' using errcode = '23514';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_knowledge_comment_update() from public, anon, authenticated, service_role;
create trigger guard_knowledge_comment_update
  before update on public.knowledge_note_comments
  for each row execute function private.guard_knowledge_comment_update();

do $$
declare
  target text;
begin
  foreach target in array array[
    'knowledge_notes',
    'knowledge_note_links',
    'knowledge_daily_entries',
    'knowledge_note_comments'
  ] loop
    execute format('alter table public.%I enable row level security', target);
    execute format('alter table public.%I force row level security', target);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', target);
  end loop;
end $$;

grant select, insert, update, delete on public.knowledge_notes to authenticated;
grant select, insert, delete on public.knowledge_note_links to authenticated;
grant select, insert, delete on public.knowledge_daily_entries to authenticated;
grant select, insert, update, delete on public.knowledge_note_comments to authenticated;

create policy knowledge_notes_read on public.knowledge_notes
  for select to authenticated
  using (
    private.is_org_member(org_id)
    and (
      visibility = 'workspace'
      or (visibility = 'staff' and private.is_org_staff(org_id))
      or (visibility = 'private' and author_id = (select auth.uid()))
    )
  );

create policy knowledge_notes_insert on public.knowledge_notes
  for insert to authenticated
  with check (
    private.knowledge_note_writer(org_id)
    and author_id = (select auth.uid())
    and updated_by = (select auth.uid())
    and (visibility <> 'staff' or private.is_org_staff(org_id))
  );

create policy knowledge_notes_update on public.knowledge_notes
  for update to authenticated
  using (
    private.knowledge_note_writer(org_id)
    and (
      visibility = 'workspace'
      or (visibility = 'staff' and private.is_org_staff(org_id))
      or (visibility = 'private' and author_id = (select auth.uid()))
    )
  )
  with check (
    private.knowledge_note_writer(org_id)
    and updated_by = (select auth.uid())
    and (visibility <> 'staff' or private.is_org_staff(org_id))
    and (visibility <> 'private' or author_id = (select auth.uid()))
  );

create policy knowledge_notes_delete on public.knowledge_notes
  for delete to authenticated
  using (
    private.knowledge_note_writer(org_id)
    and (author_id = (select auth.uid()) or (visibility <> 'private' and private.is_org_staff(org_id)))
  );

create policy knowledge_note_links_read on public.knowledge_note_links
  for select to authenticated
  using (private.can_read_knowledge_note(org_id, source_note_id));

create policy knowledge_note_links_insert on public.knowledge_note_links
  for insert to authenticated
  with check (
    private.knowledge_note_writer(org_id)
    and private.can_read_knowledge_note(org_id, source_note_id)
  );

create policy knowledge_note_links_delete on public.knowledge_note_links
  for delete to authenticated
  using (
    private.knowledge_note_writer(org_id)
    and private.can_read_knowledge_note(org_id, source_note_id)
  );

create policy knowledge_daily_entries_read on public.knowledge_daily_entries
  for select to authenticated
  using (private.can_read_knowledge_note(org_id, note_id));

create policy knowledge_daily_entries_insert on public.knowledge_daily_entries
  for insert to authenticated
  with check (
    private.knowledge_note_writer(org_id)
    and author_id = (select auth.uid())
    and private.can_read_knowledge_note(org_id, note_id)
  );

create policy knowledge_daily_entries_delete on public.knowledge_daily_entries
  for delete to authenticated
  using (
    private.knowledge_note_writer(org_id)
    and private.can_read_knowledge_note(org_id, note_id)
    and (author_id = (select auth.uid()) or private.is_org_staff(org_id))
  );

create policy knowledge_note_comments_read on public.knowledge_note_comments
  for select to authenticated
  using (private.can_read_knowledge_note(org_id, note_id));

create policy knowledge_note_comments_insert on public.knowledge_note_comments
  for insert to authenticated
  with check (
    private.knowledge_note_writer(org_id)
    and author_id = (select auth.uid())
    and resolved_at is null
    and resolved_by is null
    and private.can_read_knowledge_note(org_id, note_id)
  );

create policy knowledge_note_comments_update on public.knowledge_note_comments
  for update to authenticated
  using (
    private.knowledge_note_writer(org_id)
    and private.can_read_knowledge_note(org_id, note_id)
  )
  with check (
    private.knowledge_note_writer(org_id)
    and private.can_read_knowledge_note(org_id, note_id)
    and (resolved_by is null or resolved_by = (select auth.uid()))
  );

create policy knowledge_note_comments_delete on public.knowledge_note_comments
  for delete to authenticated
  using (
    private.knowledge_note_writer(org_id)
    and private.can_read_knowledge_note(org_id, note_id)
    and (author_id = (select auth.uid()) or private.is_org_staff(org_id))
  );

-- Register every new public column in the privacy classification register as conservative personal/unverified.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.relname, a.attname, 'personal', 'unverified', true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public'
  and c.relkind = 'r'
  and c.relname in (
    'knowledge_notes',
    'knowledge_note_links',
    'knowledge_daily_entries',
    'knowledge_note_comments'
  )
on conflict do nothing;
