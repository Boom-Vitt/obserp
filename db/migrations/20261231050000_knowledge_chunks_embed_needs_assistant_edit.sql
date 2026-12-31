-- Re-embedding an index chunk needs the assistant module and assistant:edit again.
-- 20261231000300_knowledge_vector.sql (#921) let members update embedding columns and left the assistant
-- check to the guard_module_action trigger and guardrail_module_update policy, which
-- 20261231030000_kb_assistant_rbac.sql (#920) dropped from knowledge_chunks. Together, any member who
-- could read a chunk could replace its vector. KB article chunks stay with kb_indexer
-- (knowledge_chunks_kb_indexer_only, 20261231040000_kb_vector_search.sql).
create function private.knowledge_chunk_update_guard()
returns trigger language plpgsql security invoker set search_path = '' as $$
begin
  -- Member requests run as authenticated; definer commands and the server's own roles keep their authority.
  if current_setting('role', true) = 'authenticated' and auth.uid() is not null and pg_trigger_depth() = 1 then
    if not private.has_any_module(old.org_id, '{assistant}'::text[]) then
      raise exception 'Module access required' using errcode = '42501';
    end if;
    perform private.require_module_action(old.org_id, 'assistant', 'edit');
  end if;
  return new;
end $$;
revoke all on function private.knowledge_chunk_update_guard() from public, anon, service_role;
grant execute on function private.knowledge_chunk_update_guard() to authenticated;
create trigger knowledge_chunks_update_needs_assistant_edit before update on public.knowledge_chunks
  for each row when (old.source_kind <> 'kb_article') execute function private.knowledge_chunk_update_guard();
