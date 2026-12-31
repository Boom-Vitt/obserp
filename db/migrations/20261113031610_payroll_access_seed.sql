insert into public.permissions(key,name_en,name_th) values
  ('payroll:access','Payroll','เงินเดือน');
insert into public.role_permissions(role_key,permission_key) values
  ('owner','payroll:access'),('admin','payroll:access'),('accountant','payroll:access'),('hr','payroll:access');
