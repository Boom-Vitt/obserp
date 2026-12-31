-- Item 63 follow-up: the built-in sales, telesale, accountant and warehouse roles have a line in the 29-role matrix
-- (20261231000100), but they kept every action from 20261201140000_custom_role_actions.sql, because the matrix insert
-- only adds grants. 20261231001000 and 20261231006395 withdrew part of that. Withdraw the rest of what each built-in
-- holds beyond its line on a business module, as those two migrations did.
--
-- Kept on purpose (listed for the owner, the matrix line is what looks short):
-- * Workspace modules no matrix line assigns, which every built-in staff role holds and the shell relies on
--   (dashboard, assistant, meetings, chat and the others below). documents is OCR receipt review, which the mobile
--   quick actions offer to every role; intake is lead forms, which no matrix line covers.
-- * Accountant extras that shipped features depend on: client, quote and expense create (mobile quick actions,
--   ui/src/components/MobileTabBar.tsx), finance approve/delete (journal, VAT and year-end close), payroll
--   (approval and social security reconciliation), import (cutover signing), audit (OCR cross-check resolution),
--   purchases and requisitions (vendor payment runs, purchase decisions), projects (MCP task updates).
-- supabase/tests/builtin_role_matrix.sql pins the result. Unrelated to the Local AI Home change on the same branch.
begin;

create temporary table item63_allowed on commit drop as
with lines(role_key, grants) as (values
  -- matrix lines, verbatim
  ('telesale', 'telesale:RCE clients:RCE deals:RCE quotes:RC crm_inbox:R'),
  ('sales', 'clients:RCE deals:RCE quotes:RCE crm_inbox:RC products:R'),
  ('accountant', 'finance:RCE hospital_finance:RCE reports:R'),
  ('warehouse', 'inventory:RCE requisitions:R purchases:R'),
  -- relied-upon accountant extras
  ('accountant', 'clients:RC quotes:RC expenses:RC finance:AD payroll:RCEAD import:RCEAD audit:RCEAD'),
  ('accountant', 'purchases:RCEAD requisitions:RCEAD projects:RCEAD')
), actions(code, action) as (values ('R', 'access'), ('C', 'create'), ('E', 'edit'), ('A', 'approve'), ('D', 'delete'))
select role_key, split_part(spec, ':', 1) || ':' || action as permission_key
from lines cross join lateral unnest(string_to_array(grants, ' ')) spec
join actions on strpos(split_part(spec, ':', 2), code) > 0;

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions rp
where rp.role_key in ('telesale', 'sales', 'accountant', 'warehouse')
  and split_part(rp.permission_key, ':', 1) not in ('assistant', 'calendar', 'chat', 'company_games', 'company_world',
    'dashboard', 'documents', 'drive', 'hr', 'intake', 'meetings', 'notes', 'notifications', 'okrs', 'tickets', 'work')
  and not exists (select from item63_allowed a where (a.role_key, a.permission_key) = (rp.role_key, rp.permission_key));
alter table public.role_permissions enable trigger guard_role_permissions;

commit;
