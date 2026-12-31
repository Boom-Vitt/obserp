-- OKRs and KPIs module access (#364). Adds the okrs module to the RBAC catalog seeded in
-- 20261112120000_rbac_roles.sql. Every built-in role holds it, as lib/rbac/modules.ts declares:
-- members see only the objectives and KPIs they own, and staff manage the rest.
insert into public.permissions(key,name_en,name_th) values ('okrs:access','OKRs and KPIs','OKR และ KPI')
on conflict do nothing;
insert into public.role_permissions(role_key,permission_key) values
  ('owner','okrs:access'),('admin','okrs:access'),('accountant','okrs:access'),('sales','okrs:access'),
  ('telesale','okrs:access'),('warehouse','okrs:access'),('hr','okrs:access'),('clinic_staff','okrs:access'),
  ('practitioner','okrs:access'),('member','okrs:access')
on conflict do nothing;
