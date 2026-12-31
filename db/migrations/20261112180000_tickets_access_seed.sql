-- Tickets board module access (#359). Adds the tickets module to the RBAC catalog seeded in
-- 20261112120000_rbac_roles.sql. Every built-in role holds it, as lib/rbac/modules.ts declares:
-- base roles still govern write, read-only and board-settings authority inside the module.
insert into public.permissions(key,name_en,name_th) values ('tickets:access','Tickets','บอร์ดงาน')
on conflict do nothing;
insert into public.role_permissions(role_key,permission_key) values
  ('owner','tickets:access'),('admin','tickets:access'),('accountant','tickets:access'),('sales','tickets:access'),
  ('telesale','tickets:access'),('warehouse','tickets:access'),('hr','tickets:access'),('clinic_staff','tickets:access'),
  ('practitioner','tickets:access'),('member','tickets:access')
on conflict do nothing;
