-- Knowledge document site codes are signed access scopes. A saved selection
-- narrows a document's allowed sites before either ranking leg or indexing.
-- The owner-private and single-assignment module/department checks still apply.
create function private.knowledge_document_allows(p_org uuid,p_kind text,p_source uuid,p_retrieval boolean)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org)
    and (not p_retrieval or choice.site is null or p_kind not in ('memory','ocr') or exists (
      select from public.knowledge_document_acls a where (a.org_id,a.source_kind,a.source_id)=(p_org,p_kind,p_source)))
    and not exists (
    select from public.knowledge_document_acls a
    where (a.org_id,a.source_kind,a.source_id)=(p_org,p_kind,p_source) and not (
      (a.visibility<>'owner_private' or a.owner_user_id=auth.uid())
      and (choice.site is null or cardinality(a.site_codes)=0 or choice.site=any(a.site_codes))
      and case when choice.site is null then
        private.erp_scope_allows(a.org_id,a.allowed_modules,'access',a.site_codes,a.department_codes)
      else
        private.erp_scope_allows(a.org_id,a.allowed_modules,'access',array[choice.site],a.department_codes)
        -- bindAccess retains unbound legacy grants for module-only documents.
        or (cardinality(a.site_codes)=0 and cardinality(a.department_codes)=0 and exists (
          select from public.user_roles u join public.roles r
            on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
          where u.org_id=p_org and u.user_id=(select auth.uid())
            and not exists(select from public.staff_role_bindings b
              where (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key))
            and (cardinality(a.allowed_modules)=0 or exists (
              select from unnest(a.allowed_modules) m join public.role_permissions rp
                on rp.role_key=u.role_key and rp.permission_key=m||':access'))))
      end))
  from (select private.effective_operating_site(p_org) as site) choice
$$;

revoke all on function private.knowledge_document_allows(uuid,text,uuid,boolean) from public,anon,service_role;
grant execute on function private.knowledge_document_allows(uuid,text,uuid,boolean) to authenticated;

create or replace function private.knowledge_acl_allows(p_org uuid,p_kind text,p_source uuid)
returns boolean language sql stable security invoker set search_path='' as $$
  select private.knowledge_document_allows(p_org,p_kind,p_source,true)
$$;

-- Ordinary Notes, assistant memory/attachments and graph edges must enter their
-- result sets under the same ACL as the derived knowledge chunks.
create policy knowledge_note_document_scope on public.knowledge_notes
  as restrictive for select to authenticated using (private.knowledge_acl_allows(org_id,'note',id));
create policy knowledge_link_document_scope on public.knowledge_note_links
  as restrictive for select to authenticated using (
    exists(select from public.knowledge_notes n where n.org_id=knowledge_note_links.org_id and n.id=source_note_id)
    and (target_kind<>'note' or exists(select from public.knowledge_notes n
      where n.org_id=knowledge_note_links.org_id and n.id=target_id)));
create policy knowledge_memory_document_scope on public.agent_memories
  as restrictive for select to authenticated using (private.knowledge_document_allows(org_id,'memory',id,false));
create policy knowledge_ocr_result_document_scope on public.agent_ocr_results
  as restrictive for select to authenticated using (private.knowledge_document_allows(org_id,'ocr',id,false));
