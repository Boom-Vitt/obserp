-- Purchase requisitions module (#306): the roles that already reach Purchases raise requisitions too.
insert into public.permissions(key,name_en,name_th) values
  ('requisitions:access','Purchase requisitions','ใบขอซื้อ');
insert into public.role_permissions(role_key,permission_key) values
  ('owner','requisitions:access'),('admin','requisitions:access'),('accountant','requisitions:access'),('warehouse','requisitions:access'),('member','requisitions:access');
