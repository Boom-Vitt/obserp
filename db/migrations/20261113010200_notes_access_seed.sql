-- Knowledge notes module access (#368). Adds the notes module to the RBAC catalog seeded in
-- 20261112120000_rbac_roles.sql. Every built-in role holds it, as lib/rbac/modules.ts declares:
-- visibility, write authority and linked-record modules still govern access inside the module.
insert into public.permissions(key,name_en,name_th) values ('notes:access','Knowledge notes','คลังความรู้')
on conflict do nothing;
insert into public.role_permissions(role_key,permission_key) values
  ('owner','notes:access'),('admin','notes:access'),('accountant','notes:access'),('sales','notes:access'),
  ('telesale','notes:access'),('warehouse','notes:access'),('hr','notes:access'),('clinic_staff','notes:access'),
  ('practitioner','notes:access'),('member','notes:access')
on conflict do nothing;
