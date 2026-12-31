-- #652 second slice: persisted rolling working-memory summaries for agent conversations, and a
-- keyset index for paginated memory recall and the Knowledge page.
--
-- A summary is untrusted model or extractive text describing stored messages [0, through) of one
-- conversation. Writers only insert: inserting a newer summary replaces the previous one, so a
-- member who may chat (assistant create) needs no edit right. A summary is dropped as soon as a
-- message it covers changes or disappears (edit-turn truncation, DSR redaction), so it never
-- outlives the text it was made from. Deleting the conversation deletes its summary.

create table public.agent_conversation_summaries (
  conversation_id uuid primary key,
  org_id uuid not null,
  user_id uuid not null,
  through integer not null check (through between 1 and 100),
  summary text not null check (length(btrim(summary)) between 1 and 4000),
  summarizer text not null check (length(summarizer) between 1 and 200),
  created_at timestamptz not null default now(),
  foreign key (conversation_id, org_id, user_id) references public.agent_conversations(id, org_id, user_id) on delete cascade
);
create index agent_conversation_summaries_owner_idx on public.agent_conversation_summaries(conversation_id, org_id, user_id);

alter table public.agent_conversation_summaries enable row level security;
alter table public.agent_conversation_summaries force row level security;
revoke all on public.agent_conversation_summaries from public, anon, authenticated, service_role;
grant select, insert, delete on public.agent_conversation_summaries to authenticated;
create policy agent_owner_read on public.agent_conversation_summaries for select to authenticated
  using (user_id = (select auth.uid()) and private.is_org_member(org_id));
create policy agent_owner_insert on public.agent_conversation_summaries for insert to authenticated
  with check (user_id = (select auth.uid()) and private.is_org_member(org_id));
create policy agent_owner_delete on public.agent_conversation_summaries for delete to authenticated
  using (user_id = (select auth.uid()) and private.is_org_member(org_id));
create policy guardrail_session on public.agent_conversation_summaries as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.agent_conversation_summaries as restrictive for select to authenticated using (private.has_any_module(org_id, '{assistant}'::text[]));
create policy guardrail_module_insert on public.agent_conversation_summaries as restrictive for insert to authenticated with check (private.has_any_module(org_id, '{assistant}'::text[]));
create policy guardrail_module_update on public.agent_conversation_summaries as restrictive for update to authenticated
  using (private.has_any_module(org_id, '{assistant}'::text[])) with check (private.has_any_module(org_id, '{assistant}'::text[]));
create policy guardrail_module_delete on public.agent_conversation_summaries as restrictive for delete to authenticated using (private.has_any_module(org_id, '{assistant}'::text[]));
create policy module_view on public.agent_conversation_summaries as restrictive for select to authenticated
  using (private.has_module_action(org_id, 'assistant', 'access'));
create policy workspace_sso_session on public.agent_conversation_summaries as restrictive for all to authenticated
  using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id));
create trigger guard_module_action before insert or update or delete on public.agent_conversation_summaries
  for each row execute function private.guard_module_action();
insert into private.guardrail_table_rules values
  ('public', 'agent_conversation_summaries', 'module', '{assistant}', '{assistant}', 'Rolling working-memory summary of the owner''s own conversation');

-- A new summary must cover stored messages only, and replaces the conversation's previous one.
-- The replacement delete runs as a nested trigger statement, so it needs no delete right.
create function private.replace_agent_conversation_summary()
returns trigger language plpgsql security definer set search_path = '' as $$
declare stored integer;
begin
  select jsonb_array_length(c.messages) into stored from public.agent_conversations c
    where c.id = new.conversation_id and c.org_id = new.org_id and c.user_id = new.user_id;
  if stored is null or new.through > stored then
    raise exception 'Summary covers messages that are not stored' using errcode = '22023';
  end if;
  delete from public.agent_conversation_summaries where conversation_id = new.conversation_id;
  return new;
end $$;
revoke all on function private.replace_agent_conversation_summary() from public, anon, authenticated, service_role;
create trigger agent_summary_replace before insert on public.agent_conversation_summaries
  for each row execute function private.replace_agent_conversation_summary();

-- Appending turns keeps the summary; changing or removing a covered message drops it.
create function private.drop_stale_agent_conversation_summary()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  delete from public.agent_conversation_summaries s
    where s.conversation_id = new.id
      and (s.through > jsonb_array_length(new.messages)
        or exists (select 1 from generate_series(0, s.through - 1) i where new.messages -> i is distinct from old.messages -> i));
  return null;
end $$;
revoke all on function private.drop_stale_agent_conversation_summary() from public, anon, authenticated, service_role;
create trigger agent_summary_stale after update of messages on public.agent_conversations
  for each row execute function private.drop_stale_agent_conversation_summary();

-- Knowledge pages and recall read memories newest first with an (updated_at, id) keyset cursor.
create index agent_memories_recent_idx on public.agent_memories(org_id, user_id, updated_at desc, id desc);

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('agent_conversation_summaries', 'conversation_id', 'personal', 'unverified', true),
  ('agent_conversation_summaries', 'org_id', 'personal', 'unverified', true),
  ('agent_conversation_summaries', 'user_id', 'personal', 'unverified', true),
  ('agent_conversation_summaries', 'through', 'personal', 'unverified', true),
  ('agent_conversation_summaries', 'summary', 'personal', 'unverified', true),
  ('agent_conversation_summaries', 'summarizer', 'internal', 'metadata', false),
  ('agent_conversation_summaries', 'created_at', 'personal', 'unverified', true)
on conflict do nothing;
