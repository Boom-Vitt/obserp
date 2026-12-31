-- Cross-tenant isolation of the obserpd book store and the high-transaction hospital tables.
-- Workspace A must not read, change, remove or forge a row of workspace B in any of them, and
-- every one of them, each doctor fee ledger partition included, must keep forced row security.
-- Run with psql -v ON_ERROR_STOP=1 on a disposable database after every migration. Rolls back.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
-- pgTAP runs inside each switched role below; the grant is rolled back with everything else.
grant usage on schema extensions to boombignose_app, authenticated, anon;

-- Rows changed by one statement, run with the caller's rights and row security.
create function pg_temp.affected(statement text) returns bigint language plpgsql as $$
declare n bigint;
begin
  execute statement;
  get diagnostics n = row_count;
  return n;
end;
$$;

-- ── Forced row security on every relation, partitions included ────────────────────────────────────
select is_empty($$
  select c.oid::regclass::text from pg_catalog.pg_class c
  where c.oid in ('public.erp_book_events'::regclass, 'public.erp_journal_entries'::regclass,
      'public.erp_journal_lines'::regclass, 'public.erp_closed_periods'::regclass, 'public.hospital_his_events'::regclass,
      'public.hospital_his_charge_queue'::regclass, 'public.hospital_mixed_vat_periods'::regclass,
      'public.hospital_pharmacy_lot_fefo'::regclass, 'public.hospital_longstay_contracts'::regclass,
      'private.hospital_doctor_fee_ledger'::regclass, 'private.hospital_workflow_events'::regclass,
      'public.org_sites'::regclass, 'public.hospital_department_catalog'::regclass, 'public.staff_role_bindings'::regclass,
      'public.rbac_sod_conflicts'::regclass, 'public.department_budgets'::regclass, 'public.dms_document_versions'::regclass,
      'public.knowledge_document_acls'::regclass)
    and not (c.relrowsecurity and c.relforcerowsecurity)
$$, 'every tenant table enables and forces row security');
select cmp_ok((select count(*) from pg_catalog.pg_inherits where inhparent = 'private.hospital_doctor_fee_ledger'::regclass), '>=', 26::bigint,
  'the doctor fee ledger has its default and monthly partitions');
select is_empty($$
  select i.inhrelid::regclass::text from pg_catalog.pg_inherits i join pg_catalog.pg_class c on c.oid = i.inhrelid
  where i.inhparent = 'private.hospital_doctor_fee_ledger'::regclass and not (c.relrowsecurity and c.relforcerowsecurity)
$$, 'every doctor fee ledger partition enables and forces row security');
select is_empty($$
  select i.inhrelid::regclass::text || ' ' || r.rolname from pg_catalog.pg_inherits i
  cross join pg_catalog.pg_roles r
  where i.inhparent = 'private.hospital_doctor_fee_ledger'::regclass
    and r.rolname in ('anon', 'authenticated', 'service_role', 'boombignose_app')
    and (pg_catalog.has_table_privilege(r.oid, i.inhrelid, 'select, insert, update, delete, truncate')
      or pg_catalog.has_any_column_privilege(r.oid, i.inhrelid, 'select, insert, update, references'))
$$, 'no API role can reach a doctor fee ledger partition directly');
select is_empty($$
  select t || ' ' || r.rolname from unnest(array['public.erp_book_events', 'public.erp_journal_entries',
      'public.erp_journal_lines', 'public.erp_closed_periods', 'public.hospital_his_events', 'private.hospital_workflow_events']) t
  cross join pg_catalog.pg_roles r
  where r.rolname in ('anon', 'authenticated', 'service_role')
    and (pg_catalog.has_table_privilege(r.oid, t::regclass, 'select, insert, update, delete, truncate')
      or pg_catalog.has_any_column_privilege(r.oid, t::regclass, 'select, insert, update, references'))
$$, 'no API role holds a grant on the obserpd book store');
select is_empty($$
  select t || ' ' || p from unnest(array['public.erp_book_events', 'public.erp_journal_entries',
      'public.erp_journal_lines', 'public.erp_closed_periods', 'public.hospital_his_events', 'private.hospital_workflow_events']) t
  cross join unnest(array['update', 'delete', 'truncate']) p
  where pg_catalog.has_table_privilege('boombignose_app', t::regclass, p)
$$, 'the daemon role may only read and append the book store');

-- ── The obserpd book store: tenancy by app.organization_id ────────────────────────────────────────
insert into public.erp_book_events (organization_id, seq, kind, payload, created_at)
select o, s, 'open', '{}', now() from unnest(array['iso-tenant-a', 'iso-tenant-b']) o, generate_series(1, 2) s;
insert into public.erp_journal_entries (organization_id, entry_id, entry_date, total_satang, posted_at, event_seq)
select o, 'JE-000001', date '2027-01-15', 10000, now(), 2 from unnest(array['iso-tenant-a', 'iso-tenant-b']) o;
insert into public.erp_journal_lines (organization_id, entry_id, line_no, account, debit_satang, credit_satang)
select o, 'JE-000001', l, case l when 1 then '1110' else '4110' end, case l when 1 then 10000 else 0 end, case l when 1 then 0 else 10000 end
from unnest(array['iso-tenant-a', 'iso-tenant-b']) o, generate_series(1, 2) l;
insert into public.erp_closed_periods (organization_id, period_ym, lock_date, closed_at, event_seq)
select o, '2027-01', date '2027-01-31', now(), 2 from unnest(array['iso-tenant-a', 'iso-tenant-b']) o;
insert into public.hospital_his_events (organization_id, seq, kind, payload, created_at)
select o, 1, 'open', '{}', now() from unnest(array['iso-tenant-a', 'iso-tenant-b']) o;
insert into private.hospital_workflow_events (organization_id, seq, kind, record_ref, payload, record, created_at)
select o, 1, 'mixed_vat', 'isolation-test', '{}', '{}', now() from unnest(array['iso-tenant-a', 'iso-tenant-b']) o;

set local role boombignose_app;
select set_config('app.organization_id', 'iso-tenant-a', true);
select is((select count(*) from public.erp_book_events), 2::bigint, 'store: A reads its own book events');
select is((select count(*) from public.erp_book_events where organization_id <> 'iso-tenant-a'), 0::bigint, 'store: A reads no book event of B');
select is((select count(*) from public.erp_journal_entries where organization_id <> 'iso-tenant-a'), 0::bigint, 'store: A reads no journal entry of B');
select is((select count(*) from public.erp_journal_lines where organization_id <> 'iso-tenant-a'), 0::bigint, 'store: A reads no journal line of B');
select is((select count(*) from public.erp_closed_periods where organization_id <> 'iso-tenant-a'), 0::bigint, 'store: A reads no closed period of B');
select is((select count(*) from public.hospital_his_events where organization_id <> 'iso-tenant-a'), 0::bigint, 'store: A reads no HIS event of B');
select is((select count(*) from private.hospital_workflow_events), 1::bigint, 'store: A reads only its own hospital workflow event');
select is((select count(*) from private.hospital_workflow_events where organization_id = 'iso-tenant-b'), 0::bigint, 'store: A reads no hospital workflow event of B');
select is((select sum(debit_satang) - sum(credit_satang) from public.erp_journal_lines), 0::numeric, 'store: A''s own lines balance');

select throws_ok($$ update public.erp_book_events set kind = 'tampered' where organization_id = 'iso-tenant-b' $$, '42501', null, 'store: A cannot update a book event of B');
select throws_ok($$ update public.erp_journal_lines set debit_satang = 1 where organization_id = 'iso-tenant-b' $$, '42501', null, 'store: A cannot update a journal line of B');
select throws_ok($$ update public.erp_closed_periods set lock_date = date '2000-01-31' where organization_id = 'iso-tenant-b' $$, '42501', null, 'store: A cannot reopen a period of B');
select throws_ok($$ delete from public.erp_journal_entries where organization_id = 'iso-tenant-b' $$, '42501', null, 'store: A cannot delete a journal entry of B');
select throws_ok($$ delete from public.hospital_his_events where organization_id = 'iso-tenant-b' $$, '42501', null, 'store: A cannot delete a HIS event of B');
select throws_ok($$ truncate public.erp_book_events $$, '42501', null, 'store: A cannot truncate the book');
select throws_ok($$ insert into public.erp_book_events (organization_id, seq, kind, payload, created_at) values ('iso-tenant-b', 3, 'forged', '{}', now()) $$,
  '42501', null, 'store: A cannot append a book event to B');
select throws_ok($$ insert into public.erp_closed_periods (organization_id, period_ym, lock_date, closed_at, event_seq) values ('iso-tenant-b', '2027-02', date '2027-02-28', now(), 2) $$,
  '42501', null, 'store: A cannot close a period of B');
select throws_ok($$ insert into public.hospital_his_events (organization_id, seq, kind, payload, created_at) values ('iso-tenant-b', 2, 'rejected', null, now()) $$,
  '42501', null, 'store: A cannot append a HIS event to B');
select throws_ok($$ insert into private.hospital_workflow_events
  (organization_id, seq, kind, record_ref, payload, record, created_at) values ('iso-tenant-b', 2, 'mixed_vat', 'other', '{}', '{}', now()) $$,
  '42501', null, 'store: A cannot append a hospital workflow event to B');

select set_config('app.organization_id', '', true);
select is((select count(*) from public.erp_book_events) + (select count(*) from public.erp_journal_lines)
  + (select count(*) from public.hospital_his_events) + (select count(*) from private.hospital_workflow_events),
  0::bigint, 'store: a transaction that names no organisation reads nothing');
reset role;

-- ── The high-transaction hospital tables: tenancy by workspace membership ─────────────────────────
-- Two owners, each with a live session and a verified TOTP factor, so the aal2 claim passes the session
-- guard whatever the installation's TOTP policy.
insert into auth.users (id) values ('15000000-0000-4000-8000-0000000000a1'), ('15000000-0000-4000-8000-0000000000b1');
insert into auth.sessions (id, user_id, created_at, updated_at) values
  ('15000000-0000-4000-8000-0000000000a2', '15000000-0000-4000-8000-0000000000a1', now(), now()),
  ('15000000-0000-4000-8000-0000000000b2', '15000000-0000-4000-8000-0000000000b1', now(), now());
insert into auth.mfa_factors (id, user_id, factor_type, status, created_at, updated_at) values
  ('15000000-0000-4000-8000-0000000000a3', '15000000-0000-4000-8000-0000000000a1', 'totp', 'verified', now(), now()),
  ('15000000-0000-4000-8000-0000000000b3', '15000000-0000-4000-8000-0000000000b1', 'totp', 'verified', now(), now());
insert into public.organizations (id, name, slug) values
  ('15000000-0000-4000-8000-00000000000a', 'Synthetic isolation A', 'synthetic-isolation-a'),
  ('15000000-0000-4000-8000-00000000000b', 'Synthetic isolation B', 'synthetic-isolation-b');
insert into public.memberships (org_id, user_id, role) values
  ('15000000-0000-4000-8000-00000000000a', '15000000-0000-4000-8000-0000000000a1', 'owner'),
  ('15000000-0000-4000-8000-00000000000b', '15000000-0000-4000-8000-0000000000b1', 'owner');

create temp table iso_orgs (tag text primary key, org_id uuid not null) on commit drop;
insert into iso_orgs values ('a', '15000000-0000-4000-8000-00000000000a'), ('b', '15000000-0000-4000-8000-00000000000b');
grant select on iso_orgs to authenticated;

insert into public.org_sites select org_id,'HQ','Head office' from iso_orgs;
insert into public.hospital_department_catalog select org_id,'OPS','Operations' from iso_orgs;
insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang)
  select org_id,'HQ','OPS',2027,100 from iso_orgs;
insert into public.knowledge_document_acls(org_id,source_kind,source_id,visibility)
  select org_id,'note',gen_random_uuid(),'org_public' from iso_orgs;

insert into public.products (id, org_id, name, type, is_stockable, cost_satang)
select ('15000000-0000-4000-8000-0000000000' || tag || '4')::uuid, org_id, 'Synthetic drug', 'goods', true, 100 from iso_orgs;
insert into public.stock_lots (id, org_id, product_id, warehouse_id, lot_number, expiry_date, quantity)
select ('15000000-0000-4000-8000-0000000000' || o.tag || '5')::uuid, o.org_id, ('15000000-0000-4000-8000-0000000000' || o.tag || '4')::uuid,
  (select w.id from public.warehouses w where w.org_id = o.org_id order by w.is_default desc limit 1), 'LOT-1', date '2028-06-30', 10
from iso_orgs o;

insert into public.hospital_his_charge_queue (org_id, his_message_id, sending_app, source_format, payload_sha256, cost_center,
  encounter_ref, patient_class, payer_type, charge_code, service_date, vat_treatment, gross_satang, net_satang)
select org_id, 'HIS-' || tag || '-1', 'HIS', 'hl7_dft_p03', repeat('a', 64), 'OPD', 'ENC-' || tag, 'OPD', 'SELF_PAY', 'LAB01',
  date '2027-01-15', 'exempt_medical', 50000, 50000 from iso_orgs;
insert into public.hospital_mixed_vat_periods (org_id, tax_month, exempt_revenue_satang, vatable_revenue_satang,
  common_input_vat_satang, creditable_input_vat_satang, disallowed_input_vat_satang, rule_applied)
select org_id, date '2027-01-01', 950, 50, 100, 0, 100, 'exempt_90_all_disallowed' from iso_orgs;
insert into public.hospital_pharmacy_lot_fefo (org_id, lot_id, tmt_code, expiry_date)
select org_id, ('15000000-0000-4000-8000-0000000000' || tag || '5')::uuid, repeat('1', 24), date '2028-06-30' from iso_orgs;
insert into public.hospital_longstay_contracts (org_id, contract_no, resident_ref, unit_ref, package_code, start_date, vatable_monthly_satang)
select org_id, 'LS-' || tag, 'RES-' || tag, 'UNIT-1', 'PKG-1', date '2027-01-01', 3000000 from iso_orgs;
-- One row in a monthly partition and one in the default partition per workspace.
insert into private.hospital_doctor_fee_ledger (org_id, period_month, physician_ref, income_category, wht_form, entry_kind,
  fee_state, source_ref, cost_center, fee_satang, wht_satang, net_satang)
select org_id, m, 'DR-' || tag, '40(6)', 'PND3', 'accrual', 'ACCRUED', 'HIS-' || tag || '-1', 'OPD', 1000, 30, 970
from iso_orgs, unnest(array[date '2027-01-01', date '2031-01-01']) m;
select is((select count(distinct tableoid) from private.hospital_doctor_fee_ledger where org_id in (select org_id from iso_orgs)), 2::bigint,
  'fixture fee rows sit in a monthly and the default partition');

-- Workspace A's owner.
set local role authenticated;
select set_config('request.jwt.claims', '{"sub":"15000000-0000-4000-8000-0000000000a1","role":"authenticated","aal":"aal2","session_id":"15000000-0000-4000-8000-0000000000a2"}', true);

select lives_ok($$insert into public.org_sites(org_id,site_code,name) select org_id,'SITE','Local site' from iso_orgs where tag='a'$$,
  'RBAC: owner can register a site in own workspace');
select throws_ok($$insert into public.org_sites(org_id,site_code,name) select org_id,'SITE','Foreign site' from iso_orgs where tag='b'$$,
  '42501',null,'RBAC: owner cannot register a site in another workspace');
select throws_ok($$insert into public.hospital_department_catalog select org_id,'B2','Other cost center' from iso_orgs where tag='b'$$,
  '42501',null,'RBAC: owner cannot register a foreign cost center');
select throws_ok($$insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang)
  select org_id,'HQ','OPS',2028,50 from iso_orgs where tag='b'$$,
  '42501',null,'RBAC: owner cannot create a foreign budget');
select throws_ok($$insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  select org_id,'15000000-0000-4000-8000-0000000000b1','owner','{HQ}' from iso_orgs where tag='b'$$,
  '42501',null,'RBAC: owner cannot bind a role in another workspace');
select throws_ok($$insert into public.knowledge_document_acls(org_id,source_kind,source_id,visibility)
  select org_id,'note',gen_random_uuid(),'org_public' from iso_orgs where tag='b'$$,
  '42501',null,'RAG: owner cannot set another workspace document ACL');
select throws_ok($$insert into public.dms_document_versions(org_id,document_code,version,content_sha256)
  select org_id,'SOP',1,repeat('0',64) from iso_orgs where tag='b'$$,
  '42501',null,'DMS: owner cannot sign a foreign document version');
select is((select count(*) from public.department_budgets),1::bigint,'RBAC: owner reads only the local budget');
select is((select count(*) from public.knowledge_document_acls),1::bigint,'RAG: owner reads only local document ACL metadata');
select is((select count(*) from public.hospital_his_charge_queue), 1::bigint, 'hospital: A reads its own charge line');
select is((select count(*) from public.hospital_his_charge_queue where org_id = (select org_id from iso_orgs where tag = 'b')), 0::bigint, 'hospital: A reads no charge line of B');
select is((select count(*) from public.hospital_mixed_vat_periods where org_id = (select org_id from iso_orgs where tag = 'b')), 0::bigint, 'hospital: A reads no VAT period of B');
select is((select count(*) from public.hospital_pharmacy_lot_fefo where org_id = (select org_id from iso_orgs where tag = 'b')), 0::bigint, 'hospital: A reads no drug lot of B');
select is((select count(*) from public.hospital_longstay_contracts where org_id = (select org_id from iso_orgs where tag = 'b')), 0::bigint, 'hospital: A reads no longstay contract of B');
select is((select count(*) from public.hospital_doctor_fee_ledger), 2::bigint, 'hospital: A reads its own doctor fees through the view');
select is((select count(*) from public.hospital_doctor_fee_ledger where org_id = (select org_id from iso_orgs where tag = 'b')), 0::bigint, 'hospital: A reads no doctor fee of B');

select is(pg_temp.affected($$ update public.hospital_his_charge_queue set status = 'rejected', rejection_code = 'tampered'
  where org_id = '15000000-0000-4000-8000-00000000000b' $$), 0::bigint, 'hospital: A cannot reject a charge line of B');
select is(pg_temp.affected($$ update public.hospital_pharmacy_lot_fefo set recall_status = 'recalled', recall_ref = 'TAMPERED'
  where org_id = '15000000-0000-4000-8000-00000000000b' $$), 0::bigint, 'hospital: A cannot recall a drug lot of B');
select is(pg_temp.affected($$ update public.hospital_longstay_contracts set status = 'cancelled'
  where org_id = '15000000-0000-4000-8000-00000000000b' $$), 0::bigint, 'hospital: A cannot cancel a longstay contract of B');
select is(pg_temp.affected($$ update public.hospital_longstay_contracts set status = 'active'
  where org_id = '15000000-0000-4000-8000-00000000000a' $$), 1::bigint, 'hospital: A can activate its own contract (control)');
select throws_ok($$ update public.hospital_mixed_vat_periods set revision = 2 where org_id = '15000000-0000-4000-8000-00000000000b' $$,
  '42501', null, 'hospital: A cannot rewrite a VAT period of B');
select throws_ok($$ update public.hospital_doctor_fee_ledger set fee_satang = 1 where org_id = '15000000-0000-4000-8000-00000000000b' $$,
  '42501', null, 'hospital: A cannot rewrite a doctor fee of B');
select throws_ok($$ delete from public.hospital_his_charge_queue where org_id = '15000000-0000-4000-8000-00000000000b' $$,
  '42501', null, 'hospital: A cannot delete a charge line of B');
select throws_ok($$ delete from public.hospital_longstay_contracts where org_id = '15000000-0000-4000-8000-00000000000b' $$,
  '42501', null, 'hospital: A cannot delete a longstay contract of B');
select throws_ok($$ delete from public.hospital_doctor_fee_ledger where org_id = '15000000-0000-4000-8000-00000000000b' $$,
  '42501', null, 'hospital: A cannot delete a doctor fee of B');
select throws_ok($$ select count(*) from private.hospital_doctor_fee_ledger_y2027m01 $$,
  '42501', null, 'hospital: A cannot read a ledger partition directly');
select throws_ok($$ select count(*) from private.hospital_doctor_fee_ledger_default $$,
  '42501', null, 'hospital: A cannot read the default ledger partition directly');

select throws_ok($$ insert into public.hospital_his_charge_queue (org_id, his_message_id, sending_app, source_format, payload_sha256,
    cost_center, encounter_ref, patient_class, payer_type, charge_code, service_date, vat_treatment, gross_satang, net_satang)
  values ('15000000-0000-4000-8000-00000000000b', 'HIS-forged', 'HIS', 'hl7_dft_p03', repeat('b', 64), 'OPD', 'ENC-x', 'OPD',
    'SELF_PAY', 'LAB01', date '2027-01-15', 'exempt_medical', 1, 1) $$,
  '42501', null, 'hospital: A cannot queue a charge line for B');
select throws_ok($$ insert into public.hospital_mixed_vat_periods (org_id, tax_month, revision, exempt_revenue_satang, vatable_revenue_satang,
    common_input_vat_satang, creditable_input_vat_satang, disallowed_input_vat_satang, rule_applied)
  values ('15000000-0000-4000-8000-00000000000b', date '2027-01-01', 2, 0, 1000, 100, 100, 0, 'vatable_90_all_creditable') $$,
  '42501', null, 'hospital: A cannot file a VAT revision for B');
select throws_ok($$ insert into public.hospital_pharmacy_lot_fefo (org_id, lot_id, tmt_code, expiry_date)
  values ('15000000-0000-4000-8000-00000000000b', '15000000-0000-4000-8000-0000000000a5', repeat('2', 24), date '2028-01-01') $$,
  '42501', null, 'hospital: A cannot register a drug lot for B');
select throws_ok($$ insert into public.hospital_longstay_contracts (org_id, contract_no, resident_ref, unit_ref, package_code, start_date, vatable_monthly_satang)
  values ('15000000-0000-4000-8000-00000000000b', 'LS-forged', 'RES-x', 'UNIT-1', 'PKG-1', date '2027-01-01', 1) $$,
  '42501', null, 'hospital: A cannot open a longstay contract for B');
select throws_ok($$ insert into public.hospital_doctor_fee_ledger (org_id, period_month, physician_ref, income_category, wht_form, entry_kind,
    fee_state, source_ref, cost_center, fee_satang, wht_satang, net_satang)
  values ('15000000-0000-4000-8000-00000000000b', date '2027-01-01', 'DR-x', '40(6)', 'PND3', 'accrual', 'ACCRUED', 'HIS-forged', 'OPD', 1, 0, 1) $$,
  '42501', null, 'hospital: A cannot accrue a doctor fee for B');

-- Workspace B's owner sees the mirror image, and none of A's attempts reached B.
select set_config('request.jwt.claims', '{"sub":"15000000-0000-4000-8000-0000000000b1","role":"authenticated","aal":"aal2","session_id":"15000000-0000-4000-8000-0000000000b2"}', true);
select is((select count(*) from public.hospital_his_charge_queue where status = 'queued'), 1::bigint, 'hospital: B''s charge line is still queued');
select is((select count(*) from public.hospital_pharmacy_lot_fefo where recall_status = 'none'), 1::bigint, 'hospital: B''s drug lot is not recalled');
select is((select string_agg(status, ',') from public.hospital_longstay_contracts), 'draft', 'hospital: B''s contract is untouched');
select is((select count(*) from public.hospital_mixed_vat_periods), 1::bigint, 'hospital: B has one VAT revision');
select is((select sum(fee_satang) from public.hospital_doctor_fee_ledger), 2000::numeric, 'hospital: B''s doctor fees are its own two rows');
select is((select count(*) from public.hospital_his_charge_queue where org_id = (select org_id from iso_orgs where tag = 'a'))
  + (select count(*) from public.hospital_doctor_fee_ledger where org_id = (select org_id from iso_orgs where tag = 'a')), 0::bigint,
  'hospital: B reads nothing of A');

-- A session that is no longer live reads nothing, even of its own workspace.
select set_config('request.jwt.claims', '{"sub":"15000000-0000-4000-8000-0000000000b1","role":"authenticated","aal":"aal2","session_id":"15000000-0000-4000-8000-0000000000ff"}', true);
select is((select count(*) from public.hospital_his_charge_queue) + (select count(*) from public.hospital_doctor_fee_ledger), 0::bigint,
  'hospital: an unknown session reads nothing');
reset role;

-- Anonymous callers reach none of it.
set local role anon;
select throws_ok($$ select count(*) from public.hospital_his_charge_queue $$, '42501', null, 'anon cannot read charge lines');
select throws_ok($$ select count(*) from public.hospital_doctor_fee_ledger $$, '42501', null, 'anon cannot read doctor fees');
select throws_ok($$ select count(*) from public.erp_journal_lines $$, '42501', null, 'anon cannot read the book store');
reset role;

select * from finish(true);
rollback;
