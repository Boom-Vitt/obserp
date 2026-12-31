-- Multi-branch demo data: 3 branches (00000 head office, 00001, 00002) with their own customers, vendors,
-- products, warehouses, projects, bank accounts, employees and documents, plus shared rows (home_branch NULL).
-- TEST / DEMO DATABASES ONLY. Never a migration, never a real customer's workspace.
--
--   psql ... -v org=<workspace uuid> -v owner=<owner user uuid> -v demo_db=yes -f scripts/branch-demo-seed.sql
--
-- Needs migration 20261225000000_branch_scoped_data.sql, a complete seller profile (legal name, address) and an
-- owner who has signed in with MFA once (invoices are issued as that owner). Re-running it is a no-op.
\set ON_ERROR_STOP on
select case when :'demo_db' = 'yes' then 'seeding demo branches' else 1/0 || ' pass -v demo_db=yes (test databases only)' end;
begin;
select set_config('demo.org', :'org', false);
create function pg_temp.id(kind text, n int) returns uuid language sql stable as $$
  select md5(current_setting('demo.org') || ':' || kind || ':' || n)::uuid
$$;
-- Fail early when the owner is not the workspace's owner.
select 1 / (select count(*)::int from memberships where org_id = :'org' and user_id = :'owner' and role = 'owner');

insert into org_branches(org_id, branch_code, name, address, active) values
  (:'org', '00000', 'สำนักงานใหญ่', '99 ถนนสุขุมวิท แขวงคลองตัน เขตวัฒนา กรุงเทพฯ 10110', true),
  (:'org', '00001', 'สาขาเชียงใหม่', '12 ถนนนิมมานเหมินท์ ต.สุเทพ อ.เมือง เชียงใหม่ 50200', true),
  (:'org', '00002', 'สาขาภูเก็ต', '45 ถนนถลาง ต.ตลาดใหญ่ อ.เมือง ภูเก็ต 83000', true)
on conflict do nothing;
update org_settings set tax_invoice_template = jsonb_set(coalesce(tax_invoice_template, '{}'), '{branch_code}', '"00000"') where org_id = :'org';

-- Master data: (n, name, branch); branch NULL = shared by every branch.
insert into clients(id, org_id, name, owner, home_branch)
select pg_temp.id('client', n), :'org', name, :'owner', b from (values
  (1, 'บริษัท สยามคาเฟ่ จำกัด', '00000'), (2, 'ห้างหุ้นส่วน ดอยสุเทพ', '00001'), (3, 'อันดามัน รีสอร์ท', '00002'),
  (4, 'ร้านนิมมานบุ๊คส์', '00001'), (5, 'ลูกค้ากลาง (ใช้ร่วมทุกสาขา)', null), (6, 'ภูเก็ตมารีน ทัวร์', '00002'),
  (7, 'กรุงเทพออฟฟิศ ซัพพลาย', '00000')) v(n, name, b)
on conflict do nothing;
insert into contacts(id, org_id, client_id, name, home_branch)
select pg_temp.id('contact', n), :'org', pg_temp.id('client', n), 'คุณ' || split_part(name, ' ', 1), home_branch
from clients c, generate_series(1, 7) n where c.id = pg_temp.id('client', n)
on conflict do nothing;
insert into vendors(id, org_id, name, home_branch)
select pg_temp.id('vendor', n), :'org', name, b from (values
  (1, 'บริษัท กาแฟไทย ซัพพลาย', null), (2, 'โรงคั่วล้านนา', '00001'), (3, 'อันดามันซีฟู้ด', '00002')) v(n, name, b)
on conflict do nothing;
insert into products(id, org_id, name, home_branch)
select pg_temp.id('product', n), :'org', name, b from (values
  (1, 'กาแฟดริปซอง (ใช้ร่วมทุกสาขา)', null), (2, 'ชุดของขวัญกรุงเทพ', '00000'), (3, 'กาแฟดอยช้าง คั่วเข้ม', '00001'),
  (4, 'ชาไทยลำปาง', '00001'), (5, 'กาแฟมะพร้าวภูเก็ต', '00002'), (6, 'ขนมเต้าส้อ', '00002')) v(n, name, b)
on conflict do nothing;
update warehouses set home_branch = '00000' where org_id = :'org' and home_branch is null;
insert into warehouses(id, org_id, code, name, home_branch) values
  (pg_temp.id('warehouse', 1), :'org', 'CNX', 'คลังเชียงใหม่', '00001'), (pg_temp.id('warehouse', 2), :'org', 'HKT', 'คลังภูเก็ต', '00002')
on conflict do nothing;
insert into projects(id, org_id, name, home_branch)
select pg_temp.id('project', n), :'org', name, b from (values
  (1, 'เปิดร้านป๊อปอัพสยาม', '00000'), (2, 'งานแฟร์นิมมาน', '00001'), (3, 'บูธท่าเรือภูเก็ต', '00002')) v(n, name, b)
on conflict do nothing;
insert into bank_accounts(id, org_id, label, home_branch)
select pg_temp.id('bank', n), :'org', label, b from (values
  (1, 'กสิกร สำนักงานใหญ่', '00000'), (2, 'กรุงไทย เชียงใหม่', '00001'), (3, 'ไทยพาณิชย์ ภูเก็ต', '00002')) v(n, label, b)
on conflict do nothing;
insert into hr_ssf_employees(id, org_id, employee_code, full_name, hire_date, home_branch)
select pg_temp.id('employee', n), :'org', code, name, date '2025-01-06', b from (values
  (1, 'E001', 'สมชาย ใจดี', '00000'), (2, 'E002', 'สุดา แสงทอง', '00000'), (3, 'E101', 'บุญมี ดอยคำ', '00001'),
  (4, 'E102', 'แก้ว ล้านนา', '00001'), (5, 'E201', 'อันดา ทะเลงาม', '00002'), (6, 'E202', 'ภูมิ ป่าตอง', '00002')) v(n, code, name, b)
on conflict do nothing;

-- Documents with explicit branch-series numbers; numbering and guard triggers are skipped for the seed rows only.
set local session_replication_role = replica;
-- invoices start as drafts: (n, branch, client, baht, days ago). 3 and 6 stay drafts; the rest are issued below.
insert into invoices(id, org_id, client_id, number, status, issue_date, due_date, amount_satang, subtotal_satang, total_satang, branch_code)
select pg_temp.id('invoice', n), :'org', pg_temp.id('client', c), 'DRAFT-INV-2026-' || pg_temp.id('invoice', n), 'draft',
  current_date - ago, current_date - ago + 30, amt * 100, amt * 100, amt * 100, b
from (values
  (1, '00000', 1, 48000, 40), (2, '00000', 7, 12500, 10), (3, '00000', 7, 9000, 1),
  (4, '00001', 2, 23500, 45), (5, '00001', 4, 8800, 5), (6, '00001', 2, 4200, 0),
  (7, '00002', 3, 67000, 20), (8, '00002', 6, 15000, 3)
) v(n, b, c, amt, ago)
on conflict do nothing;
insert into invoice_items(org_id, invoice_id, description, quantity, unit_price_satang, amount_satang)
select org_id, id, 'สินค้าและบริการ', 1, amount_satang, amount_satang from invoices i
where org_id = :'org' and id = any (array(select pg_temp.id('invoice', n) from generate_series(1, 8) n))
  and not exists (select 1 from invoice_items x where x.invoice_id = i.id);
insert into quotes(id, org_id, client_id, number, status, issue_date, valid_until, subtotal_satang, total_satang, owner)
select pg_temp.id('quote', n), :'org', pg_temp.id('client', c), 'QUO-' || b || '-2026-' || lpad(k::text, 6, '0'), s::quote_status,
  current_date - 3, current_date + 27, amt * 100, amt * 100, :'owner'
from (values
  (1, '00000', 1, 1, 'sent', 30000), (2, '00000', 2, 7, 'draft', 5500), (3, '00001', 1, 2, 'sent', 18000),
  (4, '00001', 2, 4, 'draft', 2600), (5, '00002', 1, 3, 'sent', 42000)
) v(n, b, k, c, s, amt)
on conflict do nothing;
insert into purchase_orders(id, org_id, number, vendor_id, status, order_date, created_by)
select pg_temp.id('po', n), :'org', 'PO-' || b || '-2026-' || lpad(k::text, 6, '0'), pg_temp.id('vendor', v), s::purchase_status, current_date - 4, :'owner'
from (values (1, '00000', 1, 1, 'sent'), (2, '00001', 1, 2, 'draft'), (3, '00001', 2, 2, 'sent'), (4, '00002', 1, 3, 'draft')) x(n, b, k, v, s)
on conflict do nothing;
insert into purchase_order_items(org_id, purchase_order_id, description, quantity, unit, unit_cost_satang)
select :'org', p.id, 'เมล็ดกาแฟคั่วกลาง 1 กก.', 10, 'kg', 45000 from purchase_orders p
where p.id = any (array(select pg_temp.id('po', n) from generate_series(1, 4) n))
  and not exists (select 1 from purchase_order_items x where x.purchase_order_id = p.id);
set local session_replication_role = origin;

-- New documents continue each branch's series after the seeded numbers.
insert into document_counters(org_id, kind, year, value) values
  (:'org', 'QUO-00000', 2026, 2), (:'org', 'QUO-00001', 2026, 2), (:'org', 'QUO-00002', 2026, 1),
  (:'org', 'PO-00000', 2026, 1), (:'org', 'PO-00001', 2026, 2), (:'org', 'PO-00002', 2026, 1)
on conflict (org_id, kind, year) do update set value = greatest(document_counters.value, excluded.value);
commit;

-- Issue the "sent" invoices the normal way (number per branch, snapshot), as the owner.
begin;
select set_config('demo.issue', array(select pg_temp.id('invoice', n) from unnest(array[1, 2, 4, 5, 7, 8]) n)::text, true);
-- Uses the owner's latest MFA (aal2) session: sign in once as the owner before seeding.
select set_config('request.jwt.claims', json_build_object('sub', :'owner', 'role', 'authenticated', 'aal', 'aal2',
  'session_id', (select id from auth.sessions where user_id = :'owner' and aal = 'aal2' order by created_at desc limit 1))::text, true);
set local role authenticated;
select i.branch_code, public.issue_invoice(i.org_id, i.id, i.version, gen_random_uuid(), i.branch_code, null)
from invoices i where i.org_id = :'org' and i.issued_snapshot_id is null
  and i.id = any (current_setting('demo.issue')::uuid[])
order by i.branch_code, i.issue_date;
reset role;
-- All six must be issued now (needs the owner's MFA session and a complete seller profile).
select 1 / (count(*) = 6)::int as all_issued from invoices
where org_id = :'org' and issued_snapshot_id is not null and id = any (current_setting('demo.issue')::uuid[]);
commit;

select 'clients' as data, coalesce(home_branch, 'shared') as branch, count(*) from clients where org_id = :'org' group by 2
union all select 'employees', home_branch, count(*) from hr_ssf_employees where org_id = :'org' group by 2
union all select 'invoices', branch_code, count(*) from invoices where org_id = :'org' group by 2
order by 1, 2;
