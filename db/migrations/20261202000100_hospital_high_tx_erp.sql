-- High-transaction hospital back-office ERP: HIS charge intake, doctor fees, mixed VAT, pharmacy lots
-- and longstay contracts. Sized for 30k-150k charge lines a day (1M-4.5M rows a month).
--
-- Scope. Back-office accounting only (not a medical device, no clinical decision or dosing data). The
-- tables hold billing references and integer satang: no patient name, national ID, diagnosis, note or
-- raw HIS message, and no card number. Every reference column is a short code without spaces.
--
-- Money. Every amount is a bigint of satang inside the JavaScript safe-integer range and every rate is
-- an integer of basis points. No floating-point or decimal money type is used.
--
-- Additive and re-runnable. Nothing existing is altered or dropped, and every statement can run twice:
-- the native runner records a file only after it succeeds, so a crash in between replays it.
--
-- Access. Members of the workspace read under row level security and write with INSERT (and UPDATE of
-- the few lifecycle columns granted below) when their role holds the module's create or edit action.
-- Grants are by column: a client cannot choose an id, a server timestamp, a status or an author.
-- There is no DELETE or TRUNCATE grant and triggers keep posted facts immutable.
--
-- Scale. The charge queue stays one table because its idempotency key must be unique across all time,
-- which a partitioned table cannot enforce. The doctor fee ledger is partitioned by month; it is stored
-- in the private schema and read and written through the view public.hospital_doctor_fee_ledger.

-- ── Immutability guards ─────────────────────────────────────────────────────────────────────────────
create or replace function private.hospital_reject_change()
returns trigger language plpgsql set search_path = '' as $fn$
begin
  -- Deleting a workspace or a stock lot cascades through a foreign key (trigger depth 2).
  if tg_op = 'DELETE' and pg_trigger_depth() > 1 then return old; end if;
  raise exception '% rows are immutable: % refused', tg_table_name, lower(tg_op) using errcode = '42501';
end;
$fn$;

-- The trigger arguments name the only columns an UPDATE may change.
create or replace function private.hospital_guard_columns()
returns trigger language plpgsql set search_path = '' as $fn$
begin
  if to_jsonb(old) - tg_argv is distinct from to_jsonb(new) - tg_argv then
    raise exception '% rows are immutable outside their lifecycle columns', tg_table_name using errcode = '42501';
  end if;
  return new;
end;
$fn$;

-- When a line is posted or a lot recalled, the time and the caller are recorded here, not by the client.
create or replace function private.hospital_stamp_posted()
returns trigger language plpgsql set search_path = '' as $fn$
begin
  new.posted_at := now();
  return new;
end;
$fn$;
create or replace function private.hospital_stamp_recall()
returns trigger language plpgsql set search_path = '' as $fn$
begin
  new.recalled_at := now();
  new.recalled_by := auth.uid();
  return new;
end;
$fn$;
revoke all on function private.hospital_reject_change(), private.hospital_guard_columns(),
  private.hospital_stamp_posted(), private.hospital_stamp_recall() from public, anon, authenticated, service_role;

-- ── 1. HIS charge queue ─────────────────────────────────────────────────────────────────────────────
-- One row per charge line the HIS sent (HL7 v2 DFT^P03 FT1 segment, or one line of a JSON batch).
-- his_message_id is the idempotency key: the bridge builds it from the sender and the HL7 control ID
-- (plus the FT1 set ID when a message carries several lines), so a replay inserts nothing with
-- ON CONFLICT (org_id, his_message_id) DO NOTHING. payload_sha256 lets the bridge tell a true replay
-- from a different message that reuses the key. A void or credit note is a new row with negative
-- amounts that names the charge it reverses, so SUM(net_satang) is the HIS control total.
create table if not exists public.hospital_his_charge_queue (
  org_id uuid not null references public.organizations(id) on delete cascade,
  his_message_id text not null check (his_message_id ~ '^[!-~]{1,200}$'),
  sending_app text not null check (sending_app ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
  source_format text not null check (source_format in ('hl7_dft_p03', 'json_batch')),
  payload_sha256 text not null check (payload_sha256 ~ '^[0-9a-f]{64}$'),
  event_kind text not null default 'charge' check (event_kind in ('charge', 'void', 'credit_note')),
  reverses_message_id text check (reverses_message_id ~ '^[!-~]{1,200}$'),
  branch_code text not null default '00000' check (branch_code ~ '^[0-9]{5}$'),
  cost_center text not null check (cost_center ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$'),
  encounter_ref text not null check (encounter_ref ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$'),
  patient_class text not null check (patient_class in ('OPD', 'IPD')),
  payer_type text not null check (payer_type in ('SELF_PAY', 'INSURER_GOP', 'SSO', 'NHSO_UCEP', 'CSMBS', 'CORPORATE')),
  charge_code text not null check (charge_code ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$'),
  tmt_code text check (tmt_code ~ '^[0-9]{24}$'),
  service_date date not null check (isfinite(service_date)),
  vat_treatment text not null check (vat_treatment in ('exempt_medical', 'vatable')),
  gross_satang bigint not null check (gross_satang between -9007199254740991 and 9007199254740991),
  discount_satang bigint not null default 0 check (discount_satang between -9007199254740991 and 9007199254740991),
  net_satang bigint not null check (net_satang between -9007199254740991 and 9007199254740991),
  -- VAT inside net_satang; zero for an exempt medical service (Revenue Code section 81).
  vat_satang bigint not null default 0 check (vat_satang between -9007199254740991 and 9007199254740991),
  status text not null default 'queued' check (status in ('queued', 'posted', 'rejected')),
  posted_at timestamptz,
  journal_entry_id uuid,
  rejection_code text check (rejection_code ~ '^[a-z][a-z0-9_]{0,59}$'),
  received_at timestamptz not null default now(),
  primary key (org_id, his_message_id),
  foreign key (org_id, journal_entry_id) references public.journal_entries (org_id, id),
  check (net_satang = gross_satang - discount_satang),
  check ((event_kind = 'charge') = (reverses_message_id is null)),
  check (case when event_kind = 'charge'
    then gross_satang >= 0 and discount_satang between 0 and gross_satang and vat_satang between 0 and net_satang
    else gross_satang <= 0 and discount_satang between gross_satang and 0 and vat_satang between net_satang and 0 end),
  check (vat_treatment = 'vatable' or vat_satang = 0),
  check (num_nulls(posted_at, journal_entry_id) in (0, 2)),
  check ((status = 'posted') = (posted_at is not null)),
  check ((status = 'rejected') = (rejection_code is not null))
);
-- The poster's work list: the oldest unposted lines of a workspace. It stays small however large the table grows.
create index if not exists hospital_his_charge_queue_pending_idx
  on public.hospital_his_charge_queue (org_id, received_at) where status = 'queued';
-- Daily HIS-to-ledger tie-out and month-end IPD accrual, answered from the index alone.
create index if not exists hospital_his_charge_queue_tieout_idx
  on public.hospital_his_charge_queue (org_id, service_date, branch_code, payer_type)
  include (patient_class, status, net_satang, vat_satang);
-- All lines of one encounter, for billing enquiries and matching a void to its charge.
create index if not exists hospital_his_charge_queue_encounter_idx
  on public.hospital_his_charge_queue (org_id, encounter_ref, service_date);
-- Drill-down from a journal entry to the charges it posted; also supports the foreign key.
create index if not exists hospital_his_charge_queue_journal_idx
  on public.hospital_his_charge_queue (org_id, journal_entry_id) include (net_satang);
create index if not exists hospital_his_charge_queue_reversal_idx
  on public.hospital_his_charge_queue (org_id, reverses_message_id) where reverses_message_id is not null;
-- Arrival order follows the heap, so a block range index serves time-range scans at a few kilobytes.
create index if not exists hospital_his_charge_queue_received_brin
  on public.hospital_his_charge_queue using brin (received_at) with (pages_per_range = 32);

create or replace trigger guard_module_action before insert or update or delete on public.hospital_his_charge_queue
  for each row execute function private.guard_module_action();
create or replace trigger hospital_columns before update on public.hospital_his_charge_queue
  for each row execute function private.hospital_guard_columns('status', 'posted_at', 'journal_entry_id', 'rejection_code');
create or replace trigger hospital_frozen before update on public.hospital_his_charge_queue
  for each row when (old.status <> 'queued') execute function private.hospital_reject_change();
create or replace trigger hospital_no_delete before delete on public.hospital_his_charge_queue
  for each row execute function private.hospital_reject_change();
create or replace trigger hospital_stamp before update on public.hospital_his_charge_queue
  for each row when (old.status = 'queued' and new.status = 'posted') execute function private.hospital_stamp_posted();

-- ── 2. Doctor fee ledger ────────────────────────────────────────────────────────────────────────────
-- Append-only. A correction is a new row; the balance of a fee state is SUM(fee_satang). Moving a fee
-- between states (accrued, held until the insurer pays, payable, paid) is two rows of opposite sign.
-- income_category is the Revenue Code section 40 paragraph the payment falls under: 40(1) employment
-- and 40(2) hire of work are withheld on PND.1, 40(6) independent medical practice on PND.3 (or PND.53
-- when the payee is a company). The unique key makes a recomputation of a period idempotent.
-- The partitioned table and its partitions live in the private schema, which the API never serves;
-- members use the view public.hospital_doctor_fee_ledger created under "Tenant isolation" below.
create table if not exists private.hospital_doctor_fee_ledger (
  id uuid not null default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  period_month date not null check (isfinite(period_month) and extract(day from period_month) = 1),
  physician_ref text not null check (physician_ref ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
  income_category text not null check (income_category in ('40(1)', '40(2)', '40(6)')),
  wht_form text not null check (wht_form in ('PND1', 'PND3', 'PND53')),
  entry_kind text not null check (entry_kind in ('accrual', 'guarantee_top_up', 'hold', 'release', 'payment', 'reversal')),
  fee_state text not null check (fee_state in ('ACCRUED', 'HELD_INSURANCE', 'PAYABLE', 'PAID')),
  -- What this row was computed from: a charge's his_message_id, a payment run, a guarantee period.
  source_ref text not null check (source_ref ~ '^[!-~]{1,200}$'),
  branch_code text not null default '00000' check (branch_code ~ '^[0-9]{5}$'),
  cost_center text not null check (cost_center ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$'),
  base_satang bigint not null default 0 check (base_satang between -9007199254740991 and 9007199254740991),
  share_bps integer not null default 0 check (share_bps between 0 and 10000),
  fee_satang bigint not null check (fee_satang between -9007199254740991 and 9007199254740991),
  wht_satang bigint not null default 0 check (wht_satang between -9007199254740991 and 9007199254740991),
  net_satang bigint not null check (net_satang between -9007199254740991 and 9007199254740991),
  created_at timestamptz not null default now(),
  primary key (org_id, period_month, id),
  constraint hospital_doctor_fee_ledger_source_key
    unique (org_id, period_month, physician_ref, source_ref, entry_kind, fee_state),
  check (net_satang = fee_satang - wht_satang),
  check (wht_satang between least(fee_satang, 0) and greatest(fee_satang, 0)),
  check ((income_category in ('40(1)', '40(2)')) = (wht_form = 'PND1'))
) partition by range (period_month);
-- Withholding returns and the 50 Tawi certificate of a period, answered from the index alone.
create index if not exists hospital_doctor_fee_ledger_tax_idx
  on private.hospital_doctor_fee_ledger (org_id, period_month, income_category, wht_form)
  include (branch_code, physician_ref, fee_satang, wht_satang, net_satang);
-- What is still accrued, held or payable to each doctor.
create index if not exists hospital_doctor_fee_ledger_state_idx
  on private.hospital_doctor_fee_ledger (org_id, fee_state, physician_ref) include (fee_satang);
create index if not exists hospital_doctor_fee_ledger_created_brin
  on private.hospital_doctor_fee_ledger using brin (created_at) with (pages_per_range = 32);

create or replace trigger hospital_append_only before update or delete on private.hospital_doctor_fee_ledger
  for each row execute function private.hospital_reject_change();

-- Rows of a month without its own partition land here, so a late partition never loses a fee.
create table if not exists private.hospital_doctor_fee_ledger_default
  partition of private.hospital_doctor_fee_ledger default;
alter table private.hospital_doctor_fee_ledger_default enable row level security;
alter table private.hospital_doctor_fee_ledger_default force row level security;
revoke all on private.hospital_doctor_fee_ledger_default from public, anon, authenticated, service_role;

-- ── 3. Mixed VAT periods ────────────────────────────────────────────────────────────────────────────
-- The input VAT a hospital shares between exempt medical revenue and VAT-able revenue (Revenue Code
-- section 82/6) for one VAT branch and tax month. Append-only: a recomputation is the next revision
-- and the highest revision is the current one. The 90% rule is checked in whole satang, so 89.99% and
-- 90.00% never depend on rounding: exempt * 10 >= total * 9.
create table if not exists public.hospital_mixed_vat_periods (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  branch_code text not null default '00000' check (branch_code ~ '^[0-9]{5}$'),
  tax_month date not null check (isfinite(tax_month) and extract(day from tax_month) = 1),
  revision integer not null default 1 check (revision between 1 and 9999),
  exempt_revenue_satang bigint not null check (exempt_revenue_satang between 0 and 9007199254740991),
  vatable_revenue_satang bigint not null check (vatable_revenue_satang between 0 and 9007199254740991),
  common_input_vat_satang bigint not null check (common_input_vat_satang between 0 and 9007199254740991),
  creditable_input_vat_satang bigint not null check (creditable_input_vat_satang between 0 and 9007199254740991),
  -- Not claimable on PP.30; it becomes a deductible expense for corporate income tax.
  disallowed_input_vat_satang bigint not null check (disallowed_input_vat_satang between 0 and 9007199254740991),
  rule_applied text not null check (rule_applied in ('apportioned', 'exempt_90_all_disallowed', 'vatable_90_all_creditable')),
  created_by uuid default auth.uid() references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  constraint hospital_mixed_vat_periods_revision_key unique (org_id, branch_code, tax_month, revision),
  check (creditable_input_vat_satang + disallowed_input_vat_satang = common_input_vat_satang),
  check (rule_applied <> 'exempt_90_all_disallowed' or (creditable_input_vat_satang = 0
    and exempt_revenue_satang > 0
    and exempt_revenue_satang * 10 >= (exempt_revenue_satang + vatable_revenue_satang) * 9)),
  check (rule_applied <> 'vatable_90_all_creditable' or (disallowed_input_vat_satang = 0
    and vatable_revenue_satang > 0
    and vatable_revenue_satang * 10 >= (exempt_revenue_satang + vatable_revenue_satang) * 9))
);
create index if not exists hospital_mixed_vat_periods_created_by_idx
  on public.hospital_mixed_vat_periods (created_by);

create or replace trigger guard_module_action before insert or update or delete on public.hospital_mixed_vat_periods
  for each row execute function private.guard_module_action();
-- Removing an account clears created_by through its foreign key; nothing else may change.
create or replace trigger hospital_columns before update on public.hospital_mixed_vat_periods
  for each row execute function private.hospital_guard_columns('created_by');
create or replace trigger hospital_no_delete before delete on public.hospital_mixed_vat_periods
  for each row execute function private.hospital_reject_change();

-- ── 4. Pharmacy lots (first expired, first out) ─────────────────────────────────────────────────────
-- What a hospital pharmacy adds to a stock lot: the 24-digit standard drug code, the label expiry the
-- pharmacy verified at receipt, whether the lot must stay at 2-8 °C, and a recall. Quantities and
-- movements stay in stock_lots and the stock ledger, so there is one source of truth for stock.
-- A lot is picked in expiry order while it is not recalled and has no recorded temperature excursion.
create table if not exists public.hospital_pharmacy_lot_fefo (
  org_id uuid not null references public.organizations(id) on delete cascade,
  lot_id uuid not null,
  tmt_code text not null check (tmt_code ~ '^[0-9]{24}$'),
  expiry_date date not null check (isfinite(expiry_date)),
  cold_chain_2_8c boolean not null default false,
  -- When the lot was first recorded outside 2-8 °C.
  excursion_at timestamptz,
  recall_status text not null default 'none' check (recall_status in ('none', 'recalled')),
  recall_ref text check (recall_ref ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,119}$'),
  recalled_at timestamptz,
  recalled_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  primary key (org_id, lot_id),
  foreign key (org_id, lot_id) references public.stock_lots (org_id, id) on delete cascade,
  check (num_nulls(recalled_at, recall_ref) in (0, 2)),
  check ((recall_status = 'recalled') = (recalled_at is not null and recall_ref is not null)),
  check (excursion_at is null or (cold_chain_2_8c and isfinite(excursion_at)))
);
-- The pick list of one drug, in expiry order, from the index alone.
create index if not exists hospital_pharmacy_lot_fefo_pick_idx
  on public.hospital_pharmacy_lot_fefo (org_id, tmt_code, expiry_date) include (lot_id, cold_chain_2_8c)
  where recall_status = 'none' and excursion_at is null;
-- Lots expiring soon, across all drugs.
create index if not exists hospital_pharmacy_lot_fefo_expiry_idx
  on public.hospital_pharmacy_lot_fefo (org_id, expiry_date) include (tmt_code, lot_id, recall_status);
create index if not exists hospital_pharmacy_lot_fefo_recalled_by_idx
  on public.hospital_pharmacy_lot_fefo (recalled_by);

create or replace trigger guard_module_action before insert or update or delete on public.hospital_pharmacy_lot_fefo
  for each row execute function private.guard_module_action();
create or replace trigger hospital_columns before update on public.hospital_pharmacy_lot_fefo
  for each row execute function private.hospital_guard_columns('excursion_at', 'recall_status', 'recall_ref', 'recalled_at', 'recalled_by');
-- A recall and a recorded excursion are never undone.
create or replace trigger hospital_frozen before update on public.hospital_pharmacy_lot_fefo
  for each row when ((old.recall_status = 'recalled'
      and (new.recall_status <> 'recalled' or new.recall_ref is distinct from old.recall_ref or new.recalled_at is distinct from old.recalled_at))
    or (old.excursion_at is not null and new.excursion_at is distinct from old.excursion_at))
  execute function private.hospital_reject_change();
create or replace trigger hospital_no_delete before delete on public.hospital_pharmacy_lot_fefo
  for each row execute function private.hospital_reject_change();
create or replace trigger hospital_stamp before update on public.hospital_pharmacy_lot_fefo
  for each row when (old.recall_status = 'none' and new.recall_status = 'recalled') execute function private.hospital_stamp_recall();

-- ── 5. Longstay contracts ───────────────────────────────────────────────────────────────────────────
-- A recurring monthly package for one unit. The fee is split into its VAT-able part (accommodation,
-- services) and its exempt medical part, which is what the mixed VAT periods above are computed from.
-- Commercial terms never change; a new price is a new contract. Only status and end_date move.
create table if not exists public.hospital_longstay_contracts (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  contract_no text not null check (contract_no ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,59}$'),
  branch_code text not null default '00000' check (branch_code ~ '^[0-9]{5}$'),
  resident_ref text not null check (resident_ref ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
  unit_ref text not null check (unit_ref ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$'),
  package_code text not null check (package_code ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$'),
  start_date date not null check (isfinite(start_date)),
  end_date date check (isfinite(end_date)),
  billing_day smallint not null default 1 check (billing_day between 1 and 28),
  vatable_monthly_satang bigint not null check (vatable_monthly_satang between 0 and 9007199254740991),
  exempt_monthly_satang bigint not null default 0 check (exempt_monthly_satang between 0 and 9007199254740991),
  deposit_satang bigint not null default 0 check (deposit_satang between 0 and 9007199254740991),
  status text not null default 'draft' check (status in ('draft', 'active', 'suspended', 'ended', 'cancelled')),
  created_at timestamptz not null default now(),
  constraint hospital_longstay_contracts_number_key unique (org_id, contract_no),
  check (end_date is null or end_date >= start_date),
  check (status <> 'ended' or end_date is not null),
  check (vatable_monthly_satang + exempt_monthly_satang <= 9007199254740991)
);
-- The monthly billing run: active contracts due on a day, from the index alone.
create index if not exists hospital_longstay_contracts_billing_idx
  on public.hospital_longstay_contracts (org_id, billing_day)
  include (branch_code, contract_no, vatable_monthly_satang, exempt_monthly_satang) where status = 'active';
-- Occupancy of a unit over time.
create index if not exists hospital_longstay_contracts_unit_idx
  on public.hospital_longstay_contracts (org_id, branch_code, unit_ref, start_date) include (end_date, status);

create or replace trigger guard_module_action before insert or update or delete on public.hospital_longstay_contracts
  for each row execute function private.guard_module_action();
create or replace trigger hospital_columns before update on public.hospital_longstay_contracts
  for each row execute function private.hospital_guard_columns('status', 'end_date');
create or replace trigger hospital_frozen before update on public.hospital_longstay_contracts
  for each row when (old.status in ('ended', 'cancelled')) execute function private.hospital_reject_change();
create or replace trigger hospital_no_delete before delete on public.hospital_longstay_contracts
  for each row execute function private.hospital_reject_change();

-- ── Tenant isolation ────────────────────────────────────────────────────────────────────────────────
alter table public.hospital_his_charge_queue enable row level security;
alter table public.hospital_his_charge_queue force row level security;
alter table public.hospital_mixed_vat_periods enable row level security;
alter table public.hospital_mixed_vat_periods force row level security;
alter table public.hospital_pharmacy_lot_fefo enable row level security;
alter table public.hospital_pharmacy_lot_fefo force row level security;
alter table public.hospital_longstay_contracts enable row level security;
alter table public.hospital_longstay_contracts force row level security;
alter table private.hospital_doctor_fee_ledger enable row level security;
alter table private.hospital_doctor_fee_ledger force row level security;

revoke all on public.hospital_his_charge_queue, public.hospital_mixed_vat_periods,
  public.hospital_pharmacy_lot_fefo, public.hospital_longstay_contracts from public, anon, authenticated;
grant select on public.hospital_his_charge_queue, public.hospital_mixed_vat_periods,
  public.hospital_pharmacy_lot_fefo, public.hospital_longstay_contracts to authenticated;
-- INSERT and UPDATE name their columns. Left out: ids, server timestamps, authors and, on insert, the
-- lifecycle columns, so a row always starts queued, unrecalled or in draft.
grant insert (org_id, his_message_id, sending_app, source_format, payload_sha256, event_kind, reverses_message_id,
    branch_code, cost_center, encounter_ref, patient_class, payer_type, charge_code, tmt_code, service_date,
    vat_treatment, gross_satang, discount_satang, net_satang, vat_satang),
  update (status, journal_entry_id, rejection_code) on public.hospital_his_charge_queue to authenticated;
grant insert (org_id, branch_code, tax_month, revision, exempt_revenue_satang, vatable_revenue_satang,
    common_input_vat_satang, creditable_input_vat_satang, disallowed_input_vat_satang, rule_applied)
  on public.hospital_mixed_vat_periods to authenticated;
grant insert (org_id, lot_id, tmt_code, expiry_date, cold_chain_2_8c),
  update (excursion_at, recall_status, recall_ref) on public.hospital_pharmacy_lot_fefo to authenticated;
grant insert (org_id, contract_no, branch_code, resident_ref, unit_ref, package_code, start_date, end_date,
    billing_day, vatable_monthly_satang, exempt_monthly_satang, deposit_satang),
  update (status, end_date) on public.hospital_longstay_contracts to authenticated;

insert into private.guardrail_table_rules (schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'hospital_his_charge_queue', 'module', '{finance}', '{finance}', 'HIS charge lines awaiting posting; billing references and satang only'),
  ('public', 'hospital_mixed_vat_periods', 'module', '{finance}', '{finance}', 'Append-only input VAT apportionment revisions'),
  ('public', 'hospital_pharmacy_lot_fefo', 'module', '{inventory}', '{inventory}', 'Drug code, expiry, cold chain and recall of a stock lot'),
  ('public', 'hospital_longstay_contracts', 'module', '{finance}', '{finance}', 'Recurring longstay package contracts')
on conflict (schema_name, table_name) do nothing;

-- The four ordinary tables carry the standard policies of a module table (member, session, workspace
-- SSO, module, module view); their guard_module_action triggers add the create and edit actions.
-- Each test compares the row with a set computed once per statement, because a helper called per row
-- costs about 0.6 ms a row (docs/perf/BASELINE.md, F1). Those set helpers arrive in
-- 20261205010000_rls_initplan_helpers.sql: on an ordered replay this file runs first and spells the
-- per-row helpers exactly as that migration expects, and it rewrites them; on a database that already
-- has the helpers this file spells the final form itself. Both ways end with the same policies.
do $policies$
declare
  fast constant boolean := to_regprocedure('private.member_org_ids()') is not null
    and to_regprocedure('private.sso_blocked_org_ids()') is not null
    and to_regprocedure('private.module_org_ids(text[])') is not null
    and to_regprocedure('private.module_action_org_ids(text,text)') is not null;
  t record;
  p record;
  q_member text;
  q_sso text;
  q_module text;
  q_view text;
begin
  for t in select * from (values
    ('hospital_his_charge_queue', 'finance', true),
    ('hospital_mixed_vat_periods', 'finance', false),
    ('hospital_pharmacy_lot_fefo', 'inventory', true),
    ('hospital_longstay_contracts', 'finance', true)) v(tbl, mod, updatable)
  loop
    if fast then
      q_member := 'org_id = any ((select private.member_org_ids())::uuid[])';
      q_sso := '(org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))';
      q_module := format('org_id = any ((select private.module_org_ids(%L::text[]))::uuid[])', '{' || t.mod || '}');
      q_view := format('org_id = any ((select private.module_action_org_ids(%L::text, ''access''::text))::uuid[])', t.mod);
    else
      q_member := 'private.is_org_member(org_id)';
      q_sso := 'private.workspace_sso_allowed(org_id)';
      q_module := format('private.has_any_module(org_id, %L::text[])', '{' || t.mod || '}');
      q_view := format('private.has_module_action(org_id, %L::text, ''access''::text)', t.mod);
    end if;
    for p in select * from (values
      ('tenant_read', false, format('for select to authenticated using (%s)', q_member)),
      ('tenant_insert', false, format('for insert to authenticated with check (%s)', q_member)),
      ('tenant_update', true, format('for update to authenticated using (%1$s) with check (%1$s)', q_member)),
      ('guardrail_session', false, 'as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))'),
      ('workspace_sso_session', false, format('as restrictive for all to authenticated using (%1$s) with check (%1$s)', q_sso)),
      ('guardrail_module_read', false, format('as restrictive for select to authenticated using (%s)', q_module)),
      ('guardrail_module_insert', false, format('as restrictive for insert to authenticated with check (%s)', q_module)),
      ('guardrail_module_update', false, format('as restrictive for update to authenticated using (%1$s) with check (%1$s)', q_module)),
      ('guardrail_module_delete', false, format('as restrictive for delete to authenticated using (%s)', q_module)),
      ('module_view', false, format('as restrictive for select to authenticated using (%s)', q_view))
    ) v(policy, only_updatable, clause)
    loop
      if t.updatable or not p.only_updatable then
        execute format('drop policy if exists %I on public.%I', p.policy, t.tbl);
        execute format('create policy %I on public.%I %s', p.policy, t.tbl, p.clause);
      end if;
    end loop;
  end loop;
end;
$policies$;

-- The fee ledger. A later migration rewrites per-row policies only on ordinary tables, so a partitioned
-- table in the public schema would keep the slow form on every fresh install. The ledger is therefore
-- stored outside the API schema and carries one self-contained rule: the workspaces where the caller is
-- a member who passes workspace SSO and holds the finance module with the named action. It asks the
-- same reviewed helpers the standard policies use, once per workspace of the caller and once per
-- statement, so it needs nothing from a later migration.
create or replace function private.hospital_finance_org_ids(p_action text)
returns uuid[] language sql stable security definer set search_path = '' as $fn$
  select coalesce(array_agg(m.org_id), '{}'::uuid[])
  from public.memberships m
  where m.user_id = (select auth.uid())
    and m.deactivated_at is null
    and private.workspace_sso_allowed(m.org_id)
    and private.has_any_module(m.org_id, '{finance}'::text[])
    and private.has_module_action(m.org_id, 'finance', p_action);
$fn$;
revoke all on function private.hospital_finance_org_ids(text) from public, anon, service_role;
grant execute on function private.hospital_finance_org_ids(text) to authenticated;

drop policy if exists tenant_read on private.hospital_doctor_fee_ledger;
create policy tenant_read on private.hospital_doctor_fee_ledger for select to authenticated
  using (org_id = any ((select private.hospital_finance_org_ids('access'))::uuid[]));
drop policy if exists tenant_insert on private.hospital_doctor_fee_ledger;
create policy tenant_insert on private.hospital_doctor_fee_ledger for insert to authenticated
  with check (org_id = any ((select private.hospital_finance_org_ids('create'))::uuid[]));
drop policy if exists guardrail_session on private.hospital_doctor_fee_ledger;
create policy guardrail_session on private.hospital_doctor_fee_ledger as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));

revoke all on private.hospital_doctor_fee_ledger from public, anon, authenticated, service_role;
grant select, insert on private.hospital_doctor_fee_ledger to service_role;
grant select, insert (org_id, period_month, physician_ref, income_category, wht_form, entry_kind, fee_state, source_ref,
    branch_code, cost_center, base_satang, share_bps, fee_satang, wht_satang, net_satang)
  on private.hospital_doctor_fee_ledger to authenticated;

-- The view runs with the caller's rights, so the policies above decide every row it shows or accepts.
create or replace view public.hospital_doctor_fee_ledger with (security_invoker = true) as
  select id, org_id, period_month, physician_ref, income_category, wht_form, entry_kind, fee_state, source_ref,
    branch_code, cost_center, base_satang, share_bps, fee_satang, wht_satang, net_satang, created_at
  from private.hospital_doctor_fee_ledger;
revoke all on public.hospital_doctor_fee_ledger from public, anon, authenticated;
grant select, insert (org_id, period_month, physician_ref, income_category, wht_form, entry_kind, fee_state, source_ref,
    branch_code, cost_center, base_satang, share_bps, fee_satang, wht_satang, net_satang)
  on public.hospital_doctor_fee_ledger to authenticated;

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required)
select c.relname, a.attname,
  case when a.attname in ('encounter_ref', 'physician_ref', 'resident_ref', 'created_by', 'recalled_by') then 'personal' else 'internal' end,
  'unverified', true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public' and c.relname in ('hospital_his_charge_queue', 'hospital_doctor_fee_ledger',
  'hospital_mixed_vat_periods', 'hospital_pharmacy_lot_fefo', 'hospital_longstay_contracts')
on conflict do nothing;

-- ── Monthly partitions of the doctor fee ledger ─────────────────────────────────────────────────────
-- Creates the partitions of p_months months starting at the month of p_from; existing ones are kept.
-- A partition has no grant of its own: every read and write goes through the parent table and its
-- policies. Run it from the scheduler before each month begins.
-- shortcut: a month whose rows already sit in the default partition cannot get its own partition
-- (PostgreSQL refuses it); move those rows first if the scheduler was ever left unwired past 2028-12.
create or replace function private.hospital_ensure_month_partitions(p_from date default current_date, p_months integer default 3)
returns integer language plpgsql security definer set search_path = '' as $fn$
declare
  first_month date;
  lo date;
  child text;
  created integer := 0;
begin
  if p_from is null or p_from < date '2000-01-01' or p_from >= date '2200-01-01'
     or p_months is null or p_months not between 1 and 120 then
    raise exception 'Invalid partition range' using errcode = '22023';
  end if;
  -- Two schedulers at once would both find a month missing; the second waits here and then sees it.
  perform pg_advisory_xact_lock(hashtextextended('private.hospital_doctor_fee_ledger partitions', 0));
  first_month := date_trunc('month', p_from::timestamp)::date;
  for i in 0 .. p_months - 1 loop
    lo := (first_month + make_interval(months => i))::date;
    child := 'hospital_doctor_fee_ledger_' || to_char(lo, '"y"YYYY"m"MM');
    if to_regclass(format('private.%I', child)) is null then
      execute format('create table private.%I partition of private.hospital_doctor_fee_ledger for values from (%L) to (%L)',
        child, lo, (lo + make_interval(months => 1))::date);
      execute format('alter table private.%I enable row level security', child);
      execute format('alter table private.%I force row level security', child);
      execute format('revoke all on private.%I from public, anon, authenticated, service_role', child);
      created := created + 1;
    end if;
  end loop;
  return created;
end;
$fn$;
revoke all on function private.hospital_ensure_month_partitions(date, integer) from public, anon, authenticated;
grant execute on function private.hospital_ensure_month_partitions(date, integer) to service_role;
-- A fixed first range, so a replay builds the same schema on any date: 2026-12 through 2028-12.
select private.hospital_ensure_month_partitions(date '2026-12-01', 25);

comment on table public.hospital_his_charge_queue is
  'HIS charge lines awaiting posting. Idempotent on (org_id, his_message_id). Billing references and integer satang only: no clinical data, no patient identity, no card number.';
comment on table private.hospital_doctor_fee_ledger is
  'Append-only doctor fee ledger by Revenue Code section 40 category, partitioned by month. Integer satang. Used through the view public.hospital_doctor_fee_ledger.';
comment on view public.hospital_doctor_fee_ledger is
  'Doctor fee ledger: read and append only, under the caller''s row level security.';
comment on table public.hospital_mixed_vat_periods is
  'Append-only revisions of the input VAT apportionment of a tax month, with the 90% rule of section 82/6 checked in integer satang.';
comment on table public.hospital_pharmacy_lot_fefo is
  'Hospital attributes of a stock lot: 24-digit drug code, expiry, 2-8 °C cold chain and recall. Stock quantities stay in stock_lots.';
comment on table public.hospital_longstay_contracts is
  'Recurring longstay package contracts, split into VAT-able and exempt monthly satang.';
