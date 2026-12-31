insert into public.permissions(key,name_en,name_th) values
  ('hr:access','HR self-service','บริการตนเองฝ่ายบุคคล');
insert into public.role_permissions(role_key,permission_key) values
  ('owner','hr:access'),('admin','hr:access'),('accountant','hr:access'),('sales','hr:access'),('telesale','hr:access'),('warehouse','hr:access'),('hr','hr:access'),('clinic_staff','hr:access'),('practitioner','hr:access'),('member','hr:access');
