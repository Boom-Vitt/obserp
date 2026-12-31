-- NULL is existing history of unknown origin. An empty string is a new scan
-- made without an operating site. Never infer a site from the current user.
alter table public.agent_ocr_results add column site_code text;
alter table public.agent_ocr_results alter column site_code set default '';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values ('agent_ocr_results','site_code','internal','metadata',false);
insert into public.rls_table_registry(table_name) values ('agent_ocr_results') on conflict do nothing;

-- As for assistant memory, memory_site matches the request's sole or chosen
-- site, including an unbound owner's. Owner, module and document ACLs still
-- apply. Old NULL rows require a live module grant without adding a site.
create policy ocr_source_site on public.agent_ocr_results as restrictive for all to authenticated
  using ((site_code is null or site_code=coalesce(private.memory_site(org_id),''))
    and private.erp_scope_allows(org_id,'{assistant}','access',array_remove(array[coalesce(site_code,'')],''),'{}'))
  with check (site_code=coalesce(private.memory_site(org_id),'')
    and private.erp_scope_allows(org_id,'{assistant}','create',array_remove(array[site_code],''),'{}'));
create policy ocr_source_delete on public.agent_ocr_results as restrictive for delete to authenticated
  using (private.erp_scope_allows(org_id,'{assistant}','delete',array_remove(array[coalesce(site_code,'')],''),'{}'));

-- A room can be absent when uploading before the first turn. The original
-- still belongs to the upload site, even if no OCR result is ever created.
alter table public.stored_attachments add column site_code text,
  add column bot_removed boolean not null default false;
alter table public.stored_attachments alter column site_code set default '';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values ('stored_attachments','site_code','internal','metadata',false),
         ('stored_attachments','bot_removed','internal','metadata',false);
insert into public.rls_table_registry(table_name) values ('stored_attachments') on conflict do nothing;

-- 402 uses ON DELETE SET NULL. A deleted bot must never create a reusable
-- unbound upload, including for legacy files whose site is unknown.
create function private.remember_attachment_bot_removal() returns trigger
language plpgsql set search_path='' as $$
begin
  new.bot_removed:=true;
  return new;
end $$;
revoke all on function private.remember_attachment_bot_removal() from public,anon,authenticated,service_role;
create trigger remember_attachment_bot_removal before update of bot_id on public.stored_attachments
  for each row when (old.bot_id is not null and new.bot_id is null)
  execute function private.remember_attachment_bot_removal();

create policy attachment_source_site on public.stored_attachments as restrictive for all to authenticated
  using ((site_code is null or site_code=coalesce(private.memory_site(org_id),''))
    and private.erp_scope_allows(org_id,'{assistant}','access',array_remove(array[coalesce(site_code,'')],''),'{}'))
  with check (site_code=coalesce(private.memory_site(org_id),'')
    and private.erp_scope_allows(org_id,'{assistant}','create',array_remove(array[site_code],''),'{}'));

-- Evaluate through the caller's existing bot and room RLS. USING applies
-- to inserts as well. KB rooms have no site of their own.
create policy attachment_source_room on public.stored_attachments as restrictive for all to authenticated
  using (not bot_removed
    and (bot_id is null or exists (select from public.ai_bots b
      where (b.org_id,b.id)=(stored_attachments.org_id,stored_attachments.bot_id) and b.archived_at is null))
    and (conversation_id is null or exists (
      select from (
        select c.bot_id from public.agent_conversations c
          where (c.org_id,c.user_id,c.id)=(stored_attachments.org_id,stored_attachments.user_id,stored_attachments.conversation_id)
            and c.site_code=coalesce(private.memory_site(c.org_id),'')
        union all
        select c.bot_id from public.kb_conversations c
          where (c.org_id,c.user_id,c.id)=(stored_attachments.org_id,stored_attachments.user_id,stored_attachments.conversation_id)
      ) room
      where room.bot_id is not distinct from stored_attachments.bot_id
        or (room.bot_id is null and exists (select from public.ai_bots b
          where (b.org_id,b.id)=(stored_attachments.org_id,stored_attachments.bot_id)
            and b.is_system_default and b.slug='obserp-general')))));
