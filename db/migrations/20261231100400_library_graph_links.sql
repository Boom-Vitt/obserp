-- Item #334 Slice 2: PostgreSQL RLS-backed knowledge graph links.
-- Hard zero-leakage invariant: an edge is visible to a caller ONLY when BOTH endpoints are
-- visible to that caller under live PostgreSQL RLS, and medical/health records are never exposed.

create table public.knowledge_graph_links (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  src_kind text not null check (src_kind in ('kb_article', 'knowledge_note', 'ocr_document', 'erp_record')),
  src_id uuid not null,
  dst_kind text not null check (dst_kind in ('kb_article', 'knowledge_note', 'ocr_document', 'erp_record')),
  dst_id uuid not null,
  relation text not null default 'related' check (relation in ('related', 'references', 'supersedes', 'derived_from', 'applies_to')),
  created_by uuid default auth.uid() references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique (org_id, src_kind, src_id, dst_kind, dst_id, relation),
  check (not (src_kind = dst_kind and src_id = dst_id))
);

create index knowledge_graph_links_dst_idx on public.knowledge_graph_links(org_id, dst_kind, dst_id);
create index knowledge_graph_links_created_by_idx on public.knowledge_graph_links(created_by);

-- Extend caller-invoker visibility helper across KB articles, notes, OCR documents, and
-- permitted ERP records (invoices, quotes, purchase orders, data factory runs).
-- Medical/health records are deliberately excluded so they are never exposed in the graph.
create or replace function private.knowledge_source_visible(p_kind text, p_id uuid)
returns boolean language sql stable security invoker set search_path = '' as $$
  select case p_kind
    when 'note' then exists (select 1 from public.knowledge_notes n where n.id = p_id)
    when 'knowledge_note' then exists (select 1 from public.knowledge_notes n where n.id = p_id)
    when 'memory' then exists (select 1 from public.agent_memories m where m.id = p_id and m.agent_id is null)
    when 'ocr' then exists (select 1 from public.ocr_documents o where o.id = p_id)
    when 'ocr_document' then exists (select 1 from public.ocr_documents o where o.id = p_id)
    when 'invoice' then exists (select 1 from public.invoices i where i.id = p_id)
    when 'quote' then exists (select 1 from public.quotes q where q.id = p_id)
    when 'purchase_order' then exists (select 1 from public.purchase_orders p where p.id = p_id)
    when 'erp_record' then
      exists (select 1 from public.invoices i where i.id = p_id)
      or exists (select 1 from public.quotes q where q.id = p_id)
      or exists (select 1 from public.purchase_orders p where p.id = p_id)
      or exists (select 1 from public.data_factory_runs r where r.id = p_id)
    when 'kb_article' then exists (select 1 from public.kb_articles a where a.id = p_id and a.status = 'published')
    else false end;
$$;
revoke all on function private.knowledge_source_visible(text, uuid) from public, anon, service_role;
grant execute on function private.knowledge_source_visible(text, uuid) to authenticated;

-- Same caller-invoker visibility check pinned to a single workspace, preventing cross-org links
-- even when the caller belongs to more than one workspace.
create or replace function private.knowledge_source_visible_in_org(p_org_id uuid, p_kind text, p_id uuid)
returns boolean language sql stable security invoker set search_path = '' as $$
  select p_org_id is not null and case p_kind
    when 'kb_article' then exists (select 1 from public.kb_articles a where a.org_id = p_org_id and a.id = p_id and a.status = 'published')
    when 'knowledge_note' then exists (select 1 from public.knowledge_notes n where n.org_id = p_org_id and n.id = p_id)
    when 'ocr_document' then exists (select 1 from public.ocr_documents o where o.org_id = p_org_id and o.id = p_id)
    when 'erp_record' then
      exists (select 1 from public.invoices i where i.org_id = p_org_id and i.id = p_id)
      or exists (select 1 from public.quotes q where q.org_id = p_org_id and q.id = p_id)
      or exists (select 1 from public.purchase_orders p where p.org_id = p_org_id and p.id = p_id)
      or exists (select 1 from public.data_factory_runs r where r.org_id = p_org_id and r.id = p_id)
    else false end;
$$;
revoke all on function private.knowledge_source_visible_in_org(uuid, text, uuid) from public, anon, service_role;
grant execute on function private.knowledge_source_visible_in_org(uuid, text, uuid) to authenticated;

-- Existence check used only to distinguish genuinely orphaned links (target row deleted or
-- unpublished) from live restricted records during link cleanup. Always returns true (fail-closed)
-- for callers who are not authorized link editors so ordinary members get no existence oracle.
create or replace function private.knowledge_source_exists_in_org(p_org_id uuid, p_kind text, p_id uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select case
    when p_org_id is null or not (
      p_org_id = any (private.permission_org_ids(array['kb:author', 'kb:admin']))
      or private.is_org_staff(p_org_id)
    ) then true
    when p_kind = 'kb_article' then exists (select 1 from public.kb_articles a where a.org_id = p_org_id and a.id = p_id and a.status = 'published')
    when p_kind = 'knowledge_note' then exists (select 1 from public.knowledge_notes n where n.org_id = p_org_id and n.id = p_id)
    when p_kind = 'ocr_document' then exists (select 1 from public.ocr_documents o where o.org_id = p_org_id and o.id = p_id)
    when p_kind = 'erp_record' then
      exists (select 1 from public.invoices i where i.org_id = p_org_id and i.id = p_id)
      or exists (select 1 from public.quotes q where q.org_id = p_org_id and q.id = p_id)
      or exists (select 1 from public.purchase_orders p where p.org_id = p_org_id and p.id = p_id)
      or exists (select 1 from public.data_factory_runs r where r.org_id = p_org_id and r.id = p_id)
    else false end;
$$;
revoke all on function private.knowledge_source_exists_in_org(uuid, text, uuid) from public, anon, service_role;
grant execute on function private.knowledge_source_exists_in_org(uuid, text, uuid) to authenticated;

alter table public.knowledge_graph_links enable row level security;
alter table public.knowledge_graph_links force row level security;
revoke all on public.knowledge_graph_links from public, anon, authenticated, service_role;
grant select, insert, delete on public.knowledge_graph_links to authenticated;

create policy guardrail_session on public.knowledge_graph_links as restrictive for all to authenticated
  using ((select private.session_assurance_allowed()))
  with check ((select private.session_assurance_allowed()));

create policy workspace_sso_session on public.knowledge_graph_links as restrictive for all to authenticated
  using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
  with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));

-- SELECT: caller must be an active member of the workspace AND able to read BOTH endpoints in that org.
-- Authorized authors/admins/staff may also match genuinely orphaned links (endpoint deleted/unpublished)
-- so PostgreSQL DELETE ... WHERE / RETURNING can remove orphans without exposing live restricted rows.
create policy knowledge_graph_links_read on public.knowledge_graph_links for select to authenticated
  using (
    org_id = any ((select private.member_org_ids())::uuid[])
    and (
      private.knowledge_source_visible_in_org(org_id, src_kind, src_id)
      or (
        (org_id = any ((select private.permission_org_ids(array['kb:author', 'kb:admin']))::uuid[])
          or (select private.is_org_staff(org_id)))
        and not private.knowledge_source_exists_in_org(org_id, src_kind, src_id)
      )
    )
    and (
      private.knowledge_source_visible_in_org(org_id, dst_kind, dst_id)
      or (
        (org_id = any ((select private.permission_org_ids(array['kb:author', 'kb:admin']))::uuid[])
          or (select private.is_org_staff(org_id)))
        and not private.knowledge_source_exists_in_org(org_id, dst_kind, dst_id)
      )
    )
  );

-- INSERT: kb:author, kb:admin, or org staff, and both endpoints must be visible to the writer in the same org.
create policy knowledge_graph_links_insert on public.knowledge_graph_links for insert to authenticated
  with check (
    (org_id = any ((select private.permission_org_ids(array['kb:author', 'kb:admin']))::uuid[])
      or (select private.is_org_staff(org_id)))
    and (created_by is null or created_by = (select auth.uid()))
    and private.knowledge_source_visible_in_org(org_id, src_kind, src_id)
    and private.knowledge_source_visible_in_org(org_id, dst_kind, dst_id)
  );

-- DELETE: kb:author, kb:admin, or org staff; each endpoint must be visible to the deleter in the same org
-- OR no longer exist (allowing cleanup of orphaned links while protecting live restricted edges).
create policy knowledge_graph_links_delete on public.knowledge_graph_links for delete to authenticated
  using (
    (org_id = any ((select private.permission_org_ids(array['kb:author', 'kb:admin']))::uuid[])
      or (select private.is_org_staff(org_id)))
    and (
      private.knowledge_source_visible_in_org(org_id, src_kind, src_id)
      or not private.knowledge_source_exists_in_org(org_id, src_kind, src_id)
    )
    and (
      private.knowledge_source_visible_in_org(org_id, dst_kind, dst_id)
      or not private.knowledge_source_exists_in_org(org_id, dst_kind, dst_id)
    )
  );

insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason)
values (
  'public',
  'knowledge_graph_links',
  'shared',
  '{}',
  '{}',
  'Cross-source knowledge graph edges; SELECT requires both endpoints visible via caller RLS, INSERT/DELETE require kb:author, kb:admin, or org staff'
)
on conflict (schema_name, table_name) do nothing;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case when c.column_name = 'created_by' then 'personal' else 'internal' end,
  case when c.column_name in ('id', 'org_id', 'src_kind', 'src_id', 'dst_kind', 'dst_id', 'relation', 'created_at') then 'metadata' else 'unverified' end,
  c.column_name = 'created_by'
from information_schema.columns c
where c.table_schema = 'public' and c.table_name = 'knowledge_graph_links'
on conflict do nothing;
