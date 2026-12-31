-- Private agent context is separate from confirmed business records.
create table public.agent_conversations (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  title text not null check (length(title) between 1 and 120),
  messages jsonb not null default '[]' check (jsonb_typeof(messages) = 'array' and jsonb_array_length(messages) <= 100 and octet_length(messages::text) <= 1000000),
  revision integer not null default 0 check (revision >= 0),
  updated_at timestamptz not null default now(),
  unique(id, org_id, user_id)
);
create table public.agent_ocr_results (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  result jsonb not null check (jsonb_typeof(result) = 'object' and octet_length(result::text) <= 120000),
  created_at timestamptz not null default now()
);
create table public.agent_memory_proposals (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  conversation_id uuid not null,
  content text not null check (length(btrim(content)) between 1 and 1000),
  expires_at timestamptz not null default (now() + interval '1 day'),
  confirmed_at timestamptz,
  foreign key(conversation_id, org_id, user_id) references public.agent_conversations(id, org_id, user_id) on delete cascade
);
create table public.agent_memories (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  content text not null check (length(btrim(content)) between 1 and 1000),
  created_at timestamptz not null default now()
);

do $$ declare t text; begin
  foreach t in array array['agent_conversations','agent_ocr_results','agent_memory_proposals','agent_memories'] loop
    execute format('alter table public.%I enable row level security', t);
    execute format('alter table public.%I force row level security', t);
    execute format('revoke all on public.%I from public, anon, authenticated, service_role', t);
    execute format('grant select, delete on public.%I to authenticated', t);
    execute format('create policy agent_owner_read on public.%I for select to authenticated using (user_id = (select auth.uid()) and private.is_org_member(org_id))', t);
    execute format('create policy agent_owner_delete on public.%I for delete to authenticated using (user_id = (select auth.uid()) and private.is_org_member(org_id))', t);
    execute format('create index on public.%I (org_id, user_id)', t);
    if t <> 'agent_memories' then
      execute format('grant insert on public.%I to authenticated', t);
      execute format('create policy agent_owner_insert on public.%I for insert to authenticated with check (user_id = (select auth.uid()) and private.is_org_member(org_id))', t);
    end if;
  end loop;
end $$;
grant update on public.agent_conversations to authenticated;
create policy agent_owner_update on public.agent_conversations for update to authenticated
  using (user_id = (select auth.uid()) and private.is_org_member(org_id))
  with check (user_id = (select auth.uid()) and private.is_org_member(org_id));
create index agent_conversations_recent on public.agent_conversations(org_id, user_id, updated_at desc);
create index agent_ocr_recent on public.agent_ocr_results(org_id, user_id, created_at desc);

-- Only the separate confirmation command can materialize a proposed memory.
create function public.confirm_agent_memory(p_org_id uuid, p_proposal_id uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
declare proposal public.agent_memory_proposals; memory_id uuid;
begin
  if not private.is_org_member(p_org_id) then raise exception 'Agent access denied' using errcode='42501'; end if;
  select * into proposal from public.agent_memory_proposals
    where id=p_proposal_id and org_id=p_org_id and user_id=auth.uid() for update;
  if not found then raise exception 'Memory proposal not found' using errcode='P0002'; end if;
  if proposal.confirmed_at is not null then
    select id into memory_id from public.agent_memories where id=proposal.id and user_id=auth.uid() and org_id=p_org_id;
    return memory_id;
  end if;
  if proposal.expires_at <= now() then raise exception 'Memory proposal expired' using errcode='22023'; end if;
  insert into public.agent_memories(id,org_id,user_id,content) values(proposal.id,p_org_id,auth.uid(),proposal.content);
  update public.agent_memory_proposals set confirmed_at=now() where id=proposal.id;
  return proposal.id;
end $$;
revoke all on function public.confirm_agent_memory(uuid,uuid) from public, anon, service_role;
grant execute on function public.confirm_agent_memory(uuid,uuid) to authenticated;
