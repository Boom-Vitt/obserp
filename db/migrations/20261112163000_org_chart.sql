-- Organisation chart: departments, positions and reporting lines. Files only; administrator applies.
create table public.org_departments (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  name text not null check (length(btrim(name)) between 1 and 120),
  name_th text not null default '' check (length(name_th) <= 120),
  created_at timestamptz not null default now(),
  unique(org_id,id)
);

-- A position is one box on the chart. `user_id` is the member holding it (null = vacant) and
-- `reports_to` is the reporting line. `contact` is an internal extension or handle typed by the owner.
create table public.org_positions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  department_id uuid,
  title text not null check (length(btrim(title)) between 1 and 120),
  title_th text not null default '' check (length(title_th) <= 120),
  user_id uuid,
  contact text not null default '' check (length(contact) <= 200),
  reports_to uuid,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique(org_id,id),
  check (reports_to is distinct from id),
  foreign key(org_id,department_id) references public.org_departments(org_id,id) on delete set null (department_id),
  foreign key(user_id,org_id) references public.memberships(user_id,org_id) on delete set null (user_id),
  foreign key(org_id,reports_to) references public.org_positions(org_id,id) on delete set null (reports_to)
);
-- One seat per member keeps "who is this person's manager" a single answer for approval routing.
create unique index org_positions_one_seat on public.org_positions(org_id,user_id) where user_id is not null;
create index org_positions_reports_to on public.org_positions(org_id,reports_to);
create trigger set_updated_at before update on public.org_positions for each row execute function public.set_updated_at();

create function private.guard_org_reporting_line()
returns trigger language plpgsql set search_path = '' as $$
begin
  if new.reports_to is null then return new; end if;
  -- Serialize moves per workspace so two concurrent re-parents cannot close a loop.
  perform pg_advisory_xact_lock(hashtextextended('org_positions:'||new.org_id::text, 0));
  if exists (
    with recursive chain(id, reports_to) as (
      select p.id, p.reports_to from public.org_positions p where p.org_id = new.org_id and p.id = new.reports_to
      union
      select p.id, p.reports_to from public.org_positions p join chain c on p.id = c.reports_to where p.org_id = new.org_id
    )
    select 1 from chain where id = new.id
  ) then
    raise exception 'Reporting line would create a loop' using errcode = '23514';
  end if;
  return new;
end;
$$;
create trigger guard_org_reporting_line after insert or update of reports_to on public.org_positions
  for each row execute function private.guard_org_reporting_line();

do $$ declare t text; begin
  foreach t in array array['org_departments','org_positions'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select,insert,update,delete on public.%I to authenticated',t);
    -- Every member views the chart; only owner and admin edit it.
    execute format('create policy %I on public.%I for select to authenticated using(private.is_org_member(org_id))',t||'_read',t);
    execute format('create policy %I on public.%I for all to authenticated using(private.is_org_member(org_id) and private.is_org_staff(org_id)) with check(private.is_org_member(org_id) and private.is_org_staff(org_id))',t||'_manage',t);
  end loop;
end $$;

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required) values
  ('org_departments', 'id', 'internal', 'unverified', true),
  ('org_departments', 'org_id', 'internal', 'unverified', true),
  ('org_departments', 'name', 'internal', 'unverified', true),
  ('org_departments', 'name_th', 'internal', 'unverified', true),
  ('org_departments', 'created_at', 'internal', 'unverified', true),
  ('org_positions', 'id', 'internal', 'unverified', true),
  ('org_positions', 'org_id', 'internal', 'unverified', true),
  ('org_positions', 'department_id', 'internal', 'unverified', true),
  ('org_positions', 'title', 'personal', 'unverified', true),
  ('org_positions', 'title_th', 'personal', 'unverified', true),
  ('org_positions', 'user_id', 'personal', 'unverified', true),
  ('org_positions', 'contact', 'personal', 'unverified', true),
  ('org_positions', 'reports_to', 'internal', 'unverified', true),
  ('org_positions', 'created_at', 'internal', 'unverified', true),
  ('org_positions', 'updated_at', 'internal', 'unverified', true);
