-- Item 72 W12: each member's pinned "เมนูของฉัน" shortcuts on the phone เมนู page.
-- A pin is a desktop sidebar route key. It grants nothing: the page still hides an entry the
-- member's role may not open, and every route keeps its own server checks.

create table public.menu_pins (
  org_id uuid not null,
  user_id uuid not null default auth.uid(),
  route_key text not null check (route_key ~ '^[a-z][a-z0-9-]{0,39}$'),
  created_at timestamptz not null default now(),
  primary key (org_id, user_id, route_key),
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

alter table public.menu_pins enable row level security;
alter table public.menu_pins force row level security;
revoke all on public.menu_pins from public, anon, authenticated, service_role;
grant select, insert, delete on public.menu_pins to authenticated;
create policy menu_pins_own on public.menu_pins for all to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid()))
  with check (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid()));
create policy guardrail_session on public.menu_pins as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.menu_pins as restrictive for all to authenticated
  using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]));

insert into private.guardrail_table_rules (schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'menu_pins', 'shared', array[]::text[], array[]::text[], 'Own pinned menu shortcuts; every member, own rows only');

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case when c.column_name = 'user_id' then 'personal' else 'internal' end,
  case when c.column_name in ('org_id', 'created_at') then 'metadata' else 'unverified' end,
  c.column_name not in ('org_id', 'created_at')
from information_schema.columns c
where c.table_schema = 'public' and c.table_name = 'menu_pins'
on conflict do nothing;
