-- Item 63 follow-up: 20261231006360 hid every note link whose target_id is null, so wiki links kept by slug only
-- (target_ref, how backlinks are found) and links to notes not written yet vanished for everyone. Such a link names
-- no note row, and its source note must still be readable, so it reveals nothing beyond that note. A link to a note
-- row stays visible only when the reader can read that note too.
alter policy knowledge_link_document_scope on public.knowledge_note_links using (
  exists(select from public.knowledge_notes n where n.org_id=knowledge_note_links.org_id and n.id=source_note_id)
  and (target_kind<>'note' or target_id is null or exists(select from public.knowledge_notes n
    where n.org_id=knowledge_note_links.org_id and n.id=target_id)));
