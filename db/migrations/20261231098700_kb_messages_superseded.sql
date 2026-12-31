-- An edit or rewind in the AI chat drops the later turns from the thread, but the hospital audit needs what
-- the assistant said: the rows stay and get superseded_at; reads of the thread skip them. The owner may only
-- stamp the column on their own live messages, never re-stamp or clear it or touch anything else.
alter table public.kb_messages add column superseded_at timestamptz;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values ('kb_messages','superseded_at','internal','metadata',false);
grant update (superseded_at) on public.kb_messages to authenticated;
create policy kb_messages_own_supersede on public.kb_messages for update to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid())
    and superseded_at is null)
  with check (org_id = any((select private.member_org_ids())::uuid[]) and user_id = (select auth.uid())
    and superseded_at is not null);
