create table public.agent_definitions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  user_id uuid not null,
  name text not null check (length(btrim(name)) between 1 and 80),
  icon text not null check (icon in ('initial', 'eye', 'spark', 'briefcase')),
  instructions text not null default '' check (length(instructions) <= 4000),
  granted_tools text[] not null default '{}' check (cardinality(granted_tools) <= 64),
  model text check (length(model) between 1 and 200),
  updated_at timestamptz not null default now(),
  unique (id, org_id, user_id),
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

alter table public.agent_definitions enable row level security;
alter table public.agent_definitions force row level security;
revoke all on public.agent_definitions from public, anon, authenticated, service_role;
grant select, insert, update, delete on public.agent_definitions to authenticated;
create policy agent_definition_owner on public.agent_definitions for all to authenticated
  using (user_id = (select auth.uid()) and private.is_org_member(org_id)
    and 'assistant:access' = any(public.my_permissions(org_id)))
  with check (user_id = (select auth.uid()) and private.is_org_member(org_id)
    and 'assistant:access' = any(public.my_permissions(org_id)));
create index agent_definitions_owner on public.agent_definitions(org_id, user_id, updated_at desc);

alter table public.agent_conversations add column agent_id uuid;
alter table public.agent_conversations add constraint agent_conversation_definition_owner
  foreign key (agent_id, org_id, user_id) references public.agent_definitions(id, org_id, user_id) on delete cascade;
create unique index agent_definition_conversation on public.agent_conversations(agent_id, org_id, user_id);

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select table_name, column_name, 'personal', 'unverified', true
from information_schema.columns
where table_schema = 'public'
  and (table_name = 'agent_definitions' or (table_name = 'agent_conversations' and column_name = 'agent_id'));
