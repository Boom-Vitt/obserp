-- Item 268 (F7), owner decision 2026-12-12: the purchasing manager (procurement_mgr) adds and edits products in its own
-- organisation. Deleting stays owner and admin; marketing, clinic_staff, buyer and custom roles gain nothing.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id, email, email_confirmed_at) values
  ('f7000000-0000-4000-8000-000000000001', 'synthetic-f7-owner@example.invalid', now()),
  ('f7000000-0000-4000-8000-000000000002', 'synthetic-f7-purchasing@example.invalid', now()),
  ('f7000000-0000-4000-8000-000000000003', 'synthetic-f7-marketing@example.invalid', now()),
  ('f7000000-0000-4000-8000-000000000004', 'synthetic-f7-clinic@example.invalid', now()),
  ('f7000000-0000-4000-8000-000000000005', 'synthetic-f7-buyer@example.invalid', now()),
  ('f7000000-0000-4000-8000-000000000006', 'synthetic-f7-custom@example.invalid', now()),
  ('f7000000-0000-4000-8000-000000000007', 'synthetic-f7-left@example.invalid', now());
insert into public.organizations(id, name, slug) values
  ('f7000000-0000-4000-8000-000000000010', 'Synthetic F7 hospital', 'synthetic-f7-home'),
  ('f7000000-0000-4000-8000-000000000011', 'Synthetic F7 sister org', 'synthetic-f7-sister'),
  ('f7000000-0000-4000-8000-000000000012', 'Synthetic F7 stranger org', 'synthetic-f7-stranger');
insert into public.memberships(org_id, user_id, role) values
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000001', 'owner'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000002', 'member'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000003', 'member'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000004', 'member'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000005', 'member'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000006', 'member'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000007', 'member'),
  ('f7000000-0000-4000-8000-000000000011', 'f7000000-0000-4000-8000-000000000002', 'member');
update public.memberships set deactivated_at = now() where user_id = 'f7000000-0000-4000-8000-000000000007';
-- A custom role holding every product key except delete: the write rule is the purchasing manager's, not the key's.
insert into public.roles(key, name_en, name_th, base_role, position, org_id)
  select 'custom_f70000000001', 'Synthetic product editor', 'ผู้แก้สินค้าทดสอบ', 'member', max(position) + 1,
    'f7000000-0000-4000-8000-000000000010' from public.roles;
insert into public.role_permissions(role_key, permission_key) values
  ('custom_f70000000001', 'products:access'), ('custom_f70000000001', 'products:create'), ('custom_f70000000001', 'products:edit');
insert into public.user_roles(org_id, user_id, role_key) values
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000002', 'procurement_mgr'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000003', 'marketing'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000004', 'clinic_staff'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000005', 'buyer'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000006', 'custom_f70000000001'),
  ('f7000000-0000-4000-8000-000000000010', 'f7000000-0000-4000-8000-000000000007', 'procurement_mgr'),
  ('f7000000-0000-4000-8000-000000000011', 'f7000000-0000-4000-8000-000000000002', 'sales');
insert into public.products(id, org_id, sku, name, unit, list_price_satang) values
  ('f7000000-0000-4000-8000-000000000020', 'f7000000-0000-4000-8000-000000000010', 'F7-GLOVE', 'Exam gloves', 'box', 15000),
  ('f7000000-0000-4000-8000-000000000021', 'f7000000-0000-4000-8000-000000000011', 'F7-SISTER', 'Sister org mask', 'box', 9000),
  ('f7000000-0000-4000-8000-000000000022', 'f7000000-0000-4000-8000-000000000012', 'F7-STRANGER', 'Stranger org gown', 'piece', 7000);

create function pg_temp.act_as(p_user uuid) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', p_user)::text, true);
$$;

-- The purchasing manager writes in its own organisation.
select pg_temp.act_as('f7000000-0000-4000-8000-000000000002');
set local role authenticated;
select lives_ok($$insert into public.products(org_id, sku, name, unit, list_price_satang)
    values ('f7000000-0000-4000-8000-000000000010', 'F7-SYRINGE', 'Syringe 5 ml', 'piece', 1200)$$,
  'procurement_mgr adds a product in its own organisation');
select is((select count(*)::int from public.products where sku = 'F7-SYRINGE'), 1,
  'procurement_mgr sees the product it added');
with changed as (update public.products set name = 'Exam gloves (nitrile)', list_price_satang = 16000
    where id = 'f7000000-0000-4000-8000-000000000020' returning id)
  select is((select count(*)::int from changed), 1, 'procurement_mgr edits a product in its own organisation');
with removed as (delete from public.products where id = 'f7000000-0000-4000-8000-000000000020' returning id)
  select is((select count(*)::int from removed), 0, 'procurement_mgr cannot delete a product');
select is((select count(*)::int from public.products where id = 'f7000000-0000-4000-8000-000000000020'), 1,
  'the product procurement_mgr tried to delete is still there');

-- Another organisation stays out of reach, both one it only views (sales there) and one it does not belong to.
select throws_ok($$insert into public.products(org_id, name) values ('f7000000-0000-4000-8000-000000000011', 'Forged sister')$$,
  '42501', null, 'procurement_mgr of one organisation cannot add products in another it only views');
with changed as (update public.products set name = 'Forged' where id = 'f7000000-0000-4000-8000-000000000021' returning id)
  select is((select count(*)::int from changed), 0, 'procurement_mgr cannot edit another organisation''s product it can view');
select throws_ok($$insert into public.products(org_id, name) values ('f7000000-0000-4000-8000-000000000012', 'Forged stranger')$$,
  '42501', null, 'procurement_mgr cannot add products in an organisation it does not belong to');
with changed as (update public.products set name = 'Forged' where id = 'f7000000-0000-4000-8000-000000000022' returning id)
  select is((select count(*)::int from changed), 0, 'procurement_mgr cannot edit a stranger organisation''s product');
reset role;

-- Nobody else gains: marketing, clinic_staff, buyer, a custom role holding the keys, and a deactivated purchasing manager.
create function pg_temp.insert_refused(p_user uuid, p_label text) returns text language plpgsql as $$
declare out text;
begin
  perform pg_temp.act_as(p_user);
  set local role authenticated;
  select throws_ok(format($q$insert into public.products(org_id, name) values ('f7000000-0000-4000-8000-000000000010', %L)$q$, p_label),
    '42501', null, p_label || ' cannot add a product') into out;
  reset role;
  return out;
end $$;
create function pg_temp.edits(p_user uuid) returns int language plpgsql as $$
declare n int;
begin
  perform pg_temp.act_as(p_user);
  set local role authenticated;
  with changed as (update public.products set name = 'Forged' where id = 'f7000000-0000-4000-8000-000000000020' returning id)
    select count(*)::int into n from changed;
  reset role;
  return n;
end $$;
select pg_temp.insert_refused(u, l) from (values
  ('f7000000-0000-4000-8000-000000000003'::uuid, 'marketing'),
  ('f7000000-0000-4000-8000-000000000004'::uuid, 'clinic_staff'),
  ('f7000000-0000-4000-8000-000000000005'::uuid, 'buyer'),
  ('f7000000-0000-4000-8000-000000000006'::uuid, 'a custom role with products:create'),
  ('f7000000-0000-4000-8000-000000000007'::uuid, 'a deactivated procurement_mgr')) v(u, l);
select is(pg_temp.edits(u), 0, l || ' cannot edit a product') from (values
  ('f7000000-0000-4000-8000-000000000003'::uuid, 'marketing'),
  ('f7000000-0000-4000-8000-000000000004'::uuid, 'clinic_staff'),
  ('f7000000-0000-4000-8000-000000000005'::uuid, 'buyer'),
  ('f7000000-0000-4000-8000-000000000006'::uuid, 'a custom role with products:edit'),
  ('f7000000-0000-4000-8000-000000000007'::uuid, 'a deactivated procurement_mgr')) v(u, l);

-- The owner still deletes.
select pg_temp.act_as('f7000000-0000-4000-8000-000000000001');
set local role authenticated;
with removed as (delete from public.products where sku = 'F7-SYRINGE' returning id)
  select is((select count(*)::int from removed), 1, 'the owner still deletes a product');
reset role;

-- The grant list per built-in role matches what the database lets each role do.
select set_eq($$select rp.role_key, rp.permission_key from public.role_permissions rp join public.roles r on r.key = rp.role_key
    where r.org_id is null and rp.permission_key in ('products:create', 'products:edit')$$,
  $$select r, k from unnest(array['owner', 'admin', 'procurement_mgr']) r, unnest(array['products:create', 'products:edit']) k$$,
  'among built-in roles only owner, admin and procurement_mgr hold products:create and products:edit');
select set_eq($$select rp.role_key from public.role_permissions rp join public.roles r on r.key = rp.role_key
    where r.org_id is null and rp.permission_key = 'products:delete'$$,
  $$values ('owner'), ('admin')$$,
  'among built-in roles only owner and admin hold products:delete');

select * from finish();
rollback;
