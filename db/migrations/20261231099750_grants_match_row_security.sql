-- Item 268 (G1), coordinator decision option B, 2026-12-12: built-in roles stop being offered saves that the row
-- security of the table refuses (db/tests/role_grants_vs_policies.sql). No policy is widened; each role keeps view
-- access and loses the write grants it could not use, as in 20261231099650 and 20261231099700.
--   vendors: buyer and procurement_mgr (vendors insert/update need private.is_org_finance).
--   notes: accountant (knowledge_note_writer admits owner, admin and member memberships, not accountant).
--   intake, templates, okrs: lead_forms, template_categories and okr_objectives writes need private.is_org_staff;
--     no route in ui/src and no obserpd handler writes them for these roles.
-- Telesale keeps its grants: they gate call logging and queue moves in obserpd, which its row security allows.
-- The finance roles on invoices and hr/hr_manager on org_departments stay, awaiting owner rule, item 270.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions p
using (values
  ('accountant', 'intake:approve'), ('accountant', 'intake:create'), ('accountant', 'intake:delete'),
  ('accountant', 'intake:edit'), ('accountant', 'notes:create'), ('accountant', 'notes:edit'),
  ('buyer', 'vendors:create'), ('buyer', 'vendors:edit'),
  ('clinic_staff', 'intake:approve'), ('clinic_staff', 'intake:create'), ('clinic_staff', 'intake:delete'),
  ('clinic_staff', 'intake:edit'),
  ('crm_manager', 'templates:approve'), ('crm_manager', 'templates:create'), ('crm_manager', 'templates:edit'),
  ('marketing', 'templates:create'), ('marketing', 'templates:edit'),
  ('procurement_mgr', 'vendors:approve'), ('procurement_mgr', 'vendors:create'), ('procurement_mgr', 'vendors:edit'),
  ('project_manager', 'okrs:approve'), ('project_manager', 'okrs:create'), ('project_manager', 'okrs:edit'),
  ('sales', 'intake:approve'), ('sales', 'intake:create'), ('sales', 'intake:delete'), ('sales', 'intake:edit')
) as g(role_key, permission_key)
where p.role_key = g.role_key and p.permission_key = g.permission_key;
alter table public.role_permissions enable trigger guard_role_permissions;

commit;

-- Down (re-inserts exactly the 27 grants removed above):
-- begin;
-- insert into public.role_permissions(role_key, permission_key) values
--   ('accountant', 'intake:approve'), ('accountant', 'intake:create'), ('accountant', 'intake:delete'),
--   ('accountant', 'intake:edit'), ('accountant', 'notes:create'), ('accountant', 'notes:edit'),
--   ('buyer', 'vendors:create'), ('buyer', 'vendors:edit'),
--   ('clinic_staff', 'intake:approve'), ('clinic_staff', 'intake:create'), ('clinic_staff', 'intake:delete'),
--   ('clinic_staff', 'intake:edit'),
--   ('crm_manager', 'templates:approve'), ('crm_manager', 'templates:create'), ('crm_manager', 'templates:edit'),
--   ('marketing', 'templates:create'), ('marketing', 'templates:edit'),
--   ('procurement_mgr', 'vendors:approve'), ('procurement_mgr', 'vendors:create'), ('procurement_mgr', 'vendors:edit'),
--   ('project_manager', 'okrs:approve'), ('project_manager', 'okrs:create'), ('project_manager', 'okrs:edit'),
--   ('sales', 'intake:approve'), ('sales', 'intake:create'), ('sales', 'intake:delete'), ('sales', 'intake:edit')
-- on conflict do nothing;
-- commit;
