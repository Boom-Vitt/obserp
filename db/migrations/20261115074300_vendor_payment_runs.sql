-- Vendor payment run: pay a batch of due vendor bills in one command, deduct withholding tax
-- per bill, and keep one record of what was paid. The withholding rows are the same
-- purchase_withholdings working copies as /reports/wht (internal numbers, not a filed 50 ทวิ).
-- Nothing here moves money at a bank or posts a journal.
--
-- A bill is paid at most once: the run locks each cost row, refuses one that is already paid,
-- and unique(org_id, cost_id) keeps a bill out of a second run. Sending the same request key
-- again returns the first run instead of paying again.

create table public.vendor_payment_runs (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  request_key uuid not null,
  run_year integer not null,
  run_seq bigint not null check(run_seq > 0),
  run_no text not null,
  paid_on date not null check(isfinite(paid_on)),
  bill_count integer not null check(bill_count > 0),
  gross_satang bigint not null check(gross_satang > 0 and gross_satang <= 9007199254740991),
  wht_satang bigint not null check(wht_satang >= 0),
  net_satang bigint not null check(net_satang >= 0),
  created_by uuid,
  created_at timestamptz not null default now(),
  unique(org_id, id),
  unique(org_id, request_key),
  unique(org_id, run_no),
  check(net_satang = gross_satang - wht_satang)
);

create table public.vendor_payment_run_items (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  run_id uuid not null,
  cost_id uuid not null,
  vendor_id uuid not null,
  vendor_name text not null,
  vendor_tax_id text,
  bill_number text,
  vendor_invoice_reference text,
  position integer not null check(position > 0),
  gross_satang bigint not null check(gross_satang > 0),
  wht_satang bigint not null check(wht_satang >= 0),
  net_satang bigint not null check(net_satang >= 0),
  withholding_id uuid,
  unique(org_id, cost_id),
  unique(org_id, run_id, position),
  foreign key(org_id, run_id) references public.vendor_payment_runs(org_id, id),
  foreign key(org_id, cost_id) references public.costs(org_id, id),
  foreign key(org_id, withholding_id) references public.purchase_withholdings(org_id, id),
  check(net_satang = gross_satang - wht_satang),
  check((wht_satang = 0) = (withholding_id is null))
);
create index vendor_payment_run_items_withholding_idx on public.vendor_payment_run_items(org_id, withholding_id);

alter table public.vendor_payment_runs enable row level security;
alter table public.vendor_payment_runs force row level security;
alter table public.vendor_payment_run_items enable row level security;
alter table public.vendor_payment_run_items force row level security;
revoke all on public.vendor_payment_runs, public.vendor_payment_run_items from public, anon, authenticated;
grant select on public.vendor_payment_runs, public.vendor_payment_run_items to authenticated;
create policy finance_read on public.vendor_payment_runs for select to authenticated using(private.is_org_finance(org_id));
create policy finance_read on public.vendor_payment_run_items for select to authenticated using(private.is_org_finance(org_id));

comment on table public.vendor_payment_runs is 'One batch of vendor bills marked paid together. A record of the decision to pay; the bank transfer itself happens outside the app.';
comment on table public.vendor_payment_run_items is 'One paid vendor bill in a run, with the withholding deducted from the transfer.';

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.relname, a.attname, case when a.attname in ('created_by', 'vendor_name', 'vendor_tax_id') then 'personal' else 'internal' end, 'unverified', true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public' and c.relkind = 'r' and c.relname in ('vendor_payment_runs', 'vendor_payment_run_items')
on conflict do nothing;

-- p_items: [{"cost_id": uuid, "rate_bps"?: 100|200|300|500, "form"?: "pnd3"|"pnd53", "income_type"?: text}]
-- An item with rate_bps records a withholding through record_purchase_withholding, so the rate,
-- rounding, lock date and gap-free numbering are the same as a withholding recorded by hand.
create function public.run_vendor_payment(p_org_id uuid, p_request_key uuid, p_paid_on date, p_items jsonb)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  existing uuid; ids uuid[]; item record; c public.costs; w public.purchase_withholdings; v public.vendors;
  wid uuid; wht bigint; gross bigint := 0; withheld bigint := 0; paid jsonb := '[]'; n integer := 0;
  yr integer; counter bigint; num text; run uuid;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may pay vendor bills'; end if;
  if p_request_key is null then raise exception 'Request key required'; end if;
  -- Organization row first: the same lock order as record_purchase_withholding, and it makes
  -- two runs in one workspace wait for each other.
  perform 1 from public.organizations where id = p_org_id for update;
  select id into existing from public.vendor_payment_runs where org_id = p_org_id and request_key = p_request_key;
  if found then return existing; end if;
  if p_paid_on is null or not isfinite(p_paid_on) or p_paid_on > (now() at time zone 'Asia/Bangkok')::date then
    raise exception 'Payment date must be today or earlier';
  end if;
  perform private.assert_finance_date_open(p_org_id, p_paid_on);
  if p_items is null or jsonb_typeof(p_items) <> 'array' or jsonb_array_length(p_items) not between 1 and 500 then
    raise exception 'Select between 1 and 500 bills';
  end if;
  select array_agg((value->>'cost_id')::uuid) into ids from jsonb_array_elements(p_items);
  if (select count(*) <> count(distinct id) or count(*) <> count(id) from unnest(ids) id) then raise exception 'Select each bill once'; end if;
  perform id from public.costs where org_id = p_org_id and id = any(ids) order by id for update;
  for item in select value, ordinality from jsonb_array_elements(p_items) with ordinality loop
    select * into c from public.costs where org_id = p_org_id and id = (item.value->>'cost_id')::uuid;
    if not found or c.vendor_id is null or c.purchase_cost_kind is distinct from 'bill' or c.amount_satang <= 0 then
      raise exception 'Payable vendor bill required';
    end if;
    if c.paid_at is not null then raise exception 'Bill % is already paid', coalesce(c.bill_number, c.id::text); end if;
    -- Freeze payee details so later vendor edits cannot change a historical transfer export.
    select * into v from public.vendors where org_id = p_org_id and id = c.vendor_id for share;
    if not found then raise exception 'Payable vendor bill required'; end if;
    wht := 0; wid := null;
    select * into w from public.purchase_withholdings where org_id = p_org_id and cost_id = c.id and cancelled_at is null;
    if found then
      -- Withholding recorded before payment: deduct that amount, never issue a second number.
      if item.value->>'rate_bps' is not null then raise exception 'Bill % already has a withholding record', coalesce(c.bill_number, c.id::text); end if;
      wht := w.wht_satang; wid := w.id;
    elsif item.value->>'rate_bps' is not null then
      wid := public.record_purchase_withholding(p_org_id, c.id, p_paid_on, item.value->>'form', item.value->>'income_type', (item.value->>'rate_bps')::integer);
      select wht_satang into wht from public.purchase_withholdings where org_id = p_org_id and id = wid;
    end if;
    -- A bill held for approval is refused here by the guard_vendor_bill_hold trigger.
    update public.costs set paid_at = p_paid_on::timestamp at time zone 'Asia/Bangkok' where org_id = p_org_id and id = c.id;
    n := n + 1; gross := gross + c.amount_satang; withheld := withheld + wht;
    paid := paid || jsonb_build_array(jsonb_build_object('cost_id', c.id, 'position', n, 'gross', c.amount_satang, 'wht', wht, 'withholding_id', wid,
      'vendor_id', v.id, 'vendor_name', v.name, 'vendor_tax_id', v.tax_id, 'bill_number', c.bill_number, 'vendor_invoice_reference', c.vendor_invoice_reference));
    insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
      values(p_org_id, auth.uid(), 'purchase_order', c.purchase_order_id, 'bill_paid', 'Marked bill ' || coalesce(c.bill_number, '') || ' paid in a payment run',
        jsonb_build_object('costId', c.id, 'whtSatang', wht, 'withholdingId', wid));
  end loop;
  if gross > 9007199254740991 then raise exception 'Run total within safe satang bounds required'; end if;
  yr := extract(year from p_paid_on);
  insert into public.document_counters(org_id, kind, year, value) values(p_org_id, 'PAYRUN', yr, 1)
    on conflict(org_id, kind, year) do update set value = document_counters.value + 1 returning value into counter;
  num := 'PAY-' || yr::text || '-' || case when length(counter::text) < 6 then lpad(counter::text, 6, '0') else counter::text end;
  insert into public.vendor_payment_runs(org_id, request_key, run_year, run_seq, run_no, paid_on, bill_count, gross_satang, wht_satang, net_satang, created_by)
    values(p_org_id, p_request_key, yr, counter, num, p_paid_on, n, gross, withheld, gross - withheld, auth.uid()) returning id into run;
  insert into public.vendor_payment_run_items(org_id, run_id, cost_id, position, gross_satang, wht_satang, net_satang, withholding_id,
    vendor_id, vendor_name, vendor_tax_id, bill_number, vendor_invoice_reference)
    select p_org_id, run, r.cost_id, r.position, r.gross, r.wht, r.gross - r.wht, r.withholding_id,
      r.vendor_id, r.vendor_name, r.vendor_tax_id, r.bill_number, r.vendor_invoice_reference
    from jsonb_to_recordset(paid) as r(cost_id uuid, position integer, gross bigint, wht bigint, withholding_id uuid,
      vendor_id uuid, vendor_name text, vendor_tax_id text, bill_number text, vendor_invoice_reference text);
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'vendor_payment_run', run, 'vendor_payment_run_created', 'Paid ' || n::text || ' vendor bills in run ' || num,
      jsonb_build_object('runNo', num, 'paidOn', p_paid_on, 'billCount', n, 'grossSatang', gross, 'whtSatang', withheld, 'netSatang', gross - withheld));
  return run;
end;
$$;
revoke all on function public.run_vendor_payment(uuid, uuid, date, jsonb) from public, anon, service_role;
grant execute on function public.run_vendor_payment(uuid, uuid, date, jsonb) to authenticated;
