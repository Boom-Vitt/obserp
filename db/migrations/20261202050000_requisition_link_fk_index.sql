-- Issue #351: purchase_order_items_requisition_item_fkey had only a partial unique index, which
-- supabase/audit/check_fk_indexes.sql rejects. Add only the index; keys, rows, grants and RLS stay intact.
-- Normal index builds take a write-blocking lock. Schedule large-table upgrades.

create index if not exists purchase_order_items_org_id_requisition_item_id_fk_idx
  on public.purchase_order_items (org_id, requisition_item_id);
