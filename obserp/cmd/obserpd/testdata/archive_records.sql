-- Archive fixture: one workspace with two vendors, two products and three expense claims. 10 is the
-- owner; 11 holds only hr (expenses:delete), 12 only buyer (vendors edit, no delete), 13 only a custom role
-- with products edit and delete (not an admin, so only erp_archive_record's owner-or-admin check refuses it),
-- 14 only accountant (expenses without delete).
create function pg_temp.aid(n int) returns uuid language sql immutable as $$
  select ('c0600000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.aid(1),'Archive test','archive-test');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.aid(n),'archive'||n||'@synthetic.invalid',now() from generate_series(10,14) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.aid(1),pg_temp.aid(n),
  (case n when 10 then 'owner' else 'member' end)::public.role_enum from generate_series(10,14) n;
delete from public.user_roles where org_id=pg_temp.aid(1) and user_id<>pg_temp.aid(10);
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  select 'custom_c06000000013','Archive product remover','ผู้เก็บสินค้าทดสอบ','member',max(position)+1,pg_temp.aid(1) from public.roles;
insert into public.role_permissions(role_key,permission_key) values
  ('custom_c06000000013','products:access'),('custom_c06000000013','products:edit'),
  ('custom_c06000000013','products:delete');
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.aid(1),pg_temp.aid(11),'hr'),(pg_temp.aid(1),pg_temp.aid(12),'buyer'),
  (pg_temp.aid(1),pg_temp.aid(13),'custom_c06000000013'),(pg_temp.aid(1),pg_temp.aid(14),'accountant');
insert into public.vendors(id,org_id,name) values
  (pg_temp.aid(101),pg_temp.aid(1),'ผู้ขายทดสอบ-1'),(pg_temp.aid(102),pg_temp.aid(1),'ผู้ขายทดสอบ-2');
insert into public.products(id,org_id,sku,name) values
  (pg_temp.aid(201),pg_temp.aid(1),'ARC-1','ถุงมือทดสอบ'),(pg_temp.aid(202),pg_temp.aid(1),'ARC-2','หน้ากากทดสอบ');
insert into public.expense_claims(id,org_id,number,employee,title) values
  (pg_temp.aid(301),pg_temp.aid(1),'EXP-ARC-1',pg_temp.aid(10),'ค่าเดินทางทดสอบ'),
  (pg_temp.aid(302),pg_temp.aid(1),'EXP-ARC-2',pg_temp.aid(11),'ค่าอบรมทดสอบ'),
  (pg_temp.aid(303),pg_temp.aid(1),'EXP-ARC-3',pg_temp.aid(14),'ค่าเอกสารทดสอบ');
