-- VAT filing records (issue #312).
-- 1. A debit note is an invoice that raises the value of an earlier issued invoice.
-- 2. vat_filings keeps one frozen PP.30 worksheet per filed month, carries credit to the next month,
--    and keeps the finance lock on every filed month.

alter table public.invoices
  add column debit_note_of uuid,
  add column debit_note_reason text,
  add constraint invoices_debit_note_fk foreign key (org_id, debit_note_of) references public.invoices(org_id, id),
  add constraint invoices_debit_note_check check (
    (debit_note_of is null and debit_note_reason is null)
    or (debit_note_of is not null and debit_note_of <> id and debit_note_reason is not null and length(btrim(debit_note_reason)) between 3 and 1000)
  );
create index invoices_debit_note_of_idx on public.invoices(org_id, debit_note_of);

create function private.guard_debit_note() returns trigger
language plpgsql set search_path = '' as $$
declare original record;
begin
  if tg_op = 'UPDATE' and old.issued_snapshot_id is not null
    and (new.debit_note_of is distinct from old.debit_note_of or new.debit_note_reason is distinct from old.debit_note_reason) then
    raise exception 'Issued content is frozen; use linked correction';
  end if;
  if new.debit_note_of is null then return new; end if;
  select i.client_id, i.issued_snapshot_id, i.status, i.debit_note_of into original
    from public.invoices i where i.org_id = new.org_id and i.id = new.debit_note_of;
  if not found or original.issued_snapshot_id is null or original.status = 'cancelled' then
    raise exception 'A debit note needs an issued invoice';
  end if;
  if original.debit_note_of is not null then raise exception 'A debit note cannot adjust another debit note'; end if;
  if original.client_id <> new.client_id then raise exception 'A debit note keeps the customer of its invoice'; end if;
  return new;
end;
$$;
create trigger guard_debit_note before insert or update of debit_note_of, debit_note_reason, client_id on public.invoices
  for each row execute function private.guard_debit_note();

create table public.vat_filings (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  period date not null check (period = date_trunc('month', period)::date),
  output_base_satang bigint not null check (output_base_satang between -9007199254740991 and 9007199254740991),
  output_vat_satang bigint not null check (output_vat_satang between -9007199254740991 and 9007199254740991),
  input_base_satang bigint not null check (input_base_satang between -9007199254740991 and 9007199254740991),
  input_vat_satang bigint not null check (input_vat_satang between -9007199254740991 and 9007199254740991),
  brought_forward_satang bigint not null check (brought_forward_satang between 0 and 9007199254740991),
  payable_satang bigint not null check (payable_satang between 0 and 9007199254740991),
  excess_satang bigint not null check (excess_satang between 0 and 9007199254740991),
  refund_requested boolean not null default false,
  carry_forward_satang bigint not null,
  filed_on date not null,
  reference text check (reference is null or length(btrim(reference)) between 1 and 100),
  snapshot jsonb not null,
  filed_by uuid not null references auth.users(id) on delete restrict,
  created_at timestamptz not null default now(),
  voided_at timestamptz,
  voided_by uuid references auth.users(id) on delete restrict,
  void_reason text,
  check (payable_satang = 0 or excess_satang = 0),
  check (carry_forward_satang = case when refund_requested then 0 else excess_satang end),
  check (
    (voided_at is null and voided_by is null and void_reason is null)
    or (voided_at is not null and voided_by is not null and void_reason is not null and length(btrim(void_reason)) between 3 and 500)
  )
);
-- One live filing per month; a voided filing stays as history.
create unique index vat_filings_live_period on public.vat_filings(org_id, period) where voided_at is null;
create index vat_filings_org_period_idx on public.vat_filings(org_id, period);
create index vat_filings_filed_by_idx on public.vat_filings(filed_by);
create index vat_filings_voided_by_idx on public.vat_filings(voided_by);

alter table public.vat_filings enable row level security;
alter table public.vat_filings force row level security;
revoke all on public.vat_filings from public, anon, authenticated, service_role;
grant select on public.vat_filings to authenticated;
create policy finance_read on public.vat_filings for select to authenticated using (private.is_org_finance(org_id));

create function private.retain_vat_filing() returns trigger
language plpgsql set search_path = '' as $$
begin
  if tg_op = 'DELETE' then
    if exists(select 1 from public.organizations where id = old.org_id) then raise exception 'VAT filings are retained'; end if;
    return old;
  end if;
  -- The only change a filing accepts is the one-time void stamp.
  if old.voided_at is not null or new.voided_at is null
    or (to_jsonb(new) - 'voided_at' - 'voided_by' - 'void_reason') <> (to_jsonb(old) - 'voided_at' - 'voided_by' - 'void_reason') then
    raise exception 'VAT filings are immutable; void the filing instead';
  end if;
  return new;
end;
$$;
create trigger retain_vat_filing before update or delete on public.vat_filings
  for each row execute function private.retain_vat_filing();

-- The amounts are read from the frozen worksheet itself, so the row and its snapshot cannot disagree.
create function public.record_vat_filing(
  p_org_id uuid,
  p_month text,
  p_refund_requested boolean,
  p_filed_on date,
  p_reference text,
  p_snapshot jsonb
) returns uuid
language plpgsql security definer set search_path = '' as $$
declare
  period_start date;
  period_end date;
  today date := (now() at time zone 'Asia/Bangkok')::date;
  locked date;
  latest date;
  previous_credit bigint;
  report jsonb;
  amounts numeric[];
  after_credit numeric;
  payable bigint;
  excess bigint;
  reference text := nullif(btrim(coalesce(p_reference, '')), '');
  filing_id uuid;
  actor text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can record a VAT filing';
  end if;
  if p_month is null or p_month !~ '^\d{4}-(0[1-9]|1[0-2])$' then raise exception 'Choose a month as YYYY-MM'; end if;
  period_start := (p_month || '-01')::date;
  period_end := (period_start + interval '1 month - 1 day')::date;
  if p_refund_requested is null then raise exception 'VAT filing amounts are not valid'; end if;
  if p_filed_on is null or p_filed_on <= period_end or p_filed_on > today then
    raise exception 'The filing date must be after the tax month and not in the future';
  end if;
  if reference is not null and length(reference) > 100 then raise exception 'The filing reference is too long'; end if;
  if p_snapshot is null or jsonb_typeof(p_snapshot) <> 'object' or octet_length(p_snapshot::text) > 10000000
    or p_snapshot->'version' is distinct from '1'::jsonb or jsonb_typeof(p_snapshot->'report') is distinct from 'object'
    or p_snapshot->'report'->>'month' is distinct from p_month then
    raise exception 'The VAT worksheet snapshot is not valid';
  end if;
  report := p_snapshot->'report';
  -- output base, output VAT, input base, input VAT, brought-forward credit, net payable, net excess
  select array_agg(case when jsonb_typeof(v) = 'number' and v::text ~ '^-?\d{1,16}$' then v::text::numeric end order by n) into amounts
    from unnest(array[report->'outputBaseSatang', report->'outputVatSatang', report->'inputBaseSatang', report->'inputVatSatang',
      report->'worksheet'->'broughtForwardCreditSatang', report->'worksheet'->'estimatedPayableSatang',
      report->'worksheet'->'estimatedCarryForwardSatang']) with ordinality as t(v, n);
  if exists(select 1 from unnest(amounts) a where a is null or abs(a) > 9007199254740991) or amounts[5] < 0 then
    raise exception 'VAT filing amounts are not valid';
  end if;
  after_credit := amounts[2] - amounts[4] - amounts[5];
  if abs(after_credit) > 9007199254740991 then raise exception 'VAT filing amounts are not valid'; end if;
  payable := greatest(after_credit, 0);
  excess := greatest(-after_credit, 0);
  if amounts[6] <> payable or amounts[7] <> excess then raise exception 'The VAT worksheet snapshot is not valid'; end if;

  perform 1 from public.organizations where id = p_org_id for update;
  select lock_date into locked from public.org_settings where org_id = p_org_id for share;
  if locked is null or locked < period_end then raise exception 'Close the month before recording its VAT filing'; end if;
  select max(f.period) into latest from public.vat_filings f where f.org_id = p_org_id and f.voided_at is null;
  if latest >= period_start then raise exception 'This month or a later month already has a VAT filing'; end if;
  -- Months are filed without a gap, so the credit always comes from the month before.
  if latest is not null then
    if latest <> (period_start - interval '1 month')::date then raise exception 'File the earlier month first'; end if;
    select f.carry_forward_satang into previous_credit from public.vat_filings f
      where f.org_id = p_org_id and f.voided_at is null and f.period = latest;
    if amounts[5] <> previous_credit then
      raise exception 'Brought-forward credit must equal the credit carried from the previous filed month';
    end if;
  end if;

  insert into public.vat_filings(org_id, period, output_base_satang, output_vat_satang, input_base_satang, input_vat_satang,
      brought_forward_satang, payable_satang, excess_satang, refund_requested, carry_forward_satang, filed_on, reference, snapshot, filed_by)
    values (p_org_id, period_start, amounts[1], amounts[2], amounts[3], amounts[4],
      amounts[5], payable, excess, p_refund_requested and excess > 0,
      case when p_refund_requested then 0 else excess end, p_filed_on, reference, p_snapshot, auth.uid())
    returning id into filing_id;

  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), actor, 'vat_filing', filing_id, 'vat_filing_recorded', 'Recorded VAT filing for ' || p_month,
      jsonb_build_object('month', p_month, 'filedOn', p_filed_on, 'payableSatang', payable, 'excessSatang', excess,
        'broughtForwardSatang', amounts[5], 'refundRequested', p_refund_requested and excess > 0,
        'snapshotSha256', encode(sha256(convert_to(p_snapshot::text, 'UTF8')), 'hex')));
  return filing_id;
end;
$$;

-- Owners and admins only, and only the newest live filing, so the credit chain stays whole.
create function public.void_vat_filing(p_org_id uuid, p_month text, p_reason text) returns void
language plpgsql security definer set search_path = '' as $$
declare
  period_start date;
  filing_id uuid;
  reason text := btrim(coalesce(p_reason, ''));
  actor text;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins can void a VAT filing'; end if;
  if p_month is null or p_month !~ '^\d{4}-(0[1-9]|1[0-2])$' then raise exception 'Choose a month as YYYY-MM'; end if;
  if length(reason) not between 3 and 500 then raise exception 'Give a reason of 3 to 500 characters'; end if;
  period_start := (p_month || '-01')::date;
  perform 1 from public.organizations where id = p_org_id for update;
  select f.id into filing_id from public.vat_filings f
    where f.org_id = p_org_id and f.voided_at is null and f.period = period_start for update;
  if not found then raise exception 'This month has no VAT filing to void'; end if;
  if exists(select 1 from public.vat_filings f where f.org_id = p_org_id and f.voided_at is null and f.period > period_start) then
    raise exception 'Void the later VAT filing first';
  end if;
  update public.vat_filings set voided_at = now(), voided_by = auth.uid(), void_reason = reason where id = filing_id;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), actor, 'vat_filing', filing_id, 'vat_filing_voided', 'Voided VAT filing for ' || p_month,
      jsonb_build_object('month', p_month, 'reason', reason));
end;
$$;

-- A filed month stays locked: the finance lock cannot move back before it while the filing is live.
create function private.guard_vat_filing_lock() returns trigger
language plpgsql security definer set search_path = '' as $$
begin
  if exists(
    select 1 from public.vat_filings f
    where f.org_id = new.org_id and f.voided_at is null
      and (new.lock_date is null or (f.period + interval '1 month - 1 day')::date > new.lock_date)
  ) then raise exception 'Void the VAT filing before reopening its month'; end if;
  return new;
end;
$$;
create trigger guard_vat_filing_lock before update of lock_date on public.org_settings
  for each row execute function private.guard_vat_filing_lock();

revoke all on function private.guard_debit_note(), private.retain_vat_filing(), private.guard_vat_filing_lock() from public, anon, authenticated, service_role;
revoke all on function public.record_vat_filing(uuid, text, boolean, date, text, jsonb), public.void_vat_filing(uuid, text, text) from public, anon, service_role;
grant execute on function public.record_vat_filing(uuid, text, boolean, date, text, jsonb), public.void_vat_filing(uuid, text, text) to authenticated;

-- The spreadsheet download uses the same checksum command as the other support downloads.
do $$
declare def text;
begin
  select pg_get_functiondef('public.record_support_export(uuid,text,text,text,integer)'::regprocedure) into def;
  -- Anchored on one kind, so a migration that adds a kind elsewhere in the list still applies in either order.
  if position('''accountant_pack_csv'',' in def) = 0 then raise exception 'record_support_export kind list changed; update this migration'; end if;
  def := replace(def, '''accountant_pack_csv'',', '''vat_support_xlsx'', ''accountant_pack_csv'',');
  execute def;
end;
$$;

-- The frozen worksheet copies party names and tax IDs from the month's documents.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case when c.column_name in ('snapshot', 'filed_by', 'voided_by') then 'personal' else 'internal' end,
  'unverified', true
from information_schema.columns c
where c.table_schema = 'public'
  and (c.table_name = 'vat_filings' or (c.table_name = 'invoices' and c.column_name in ('debit_note_of', 'debit_note_reason')))
on conflict do nothing;
