-- POS returns reuse the credit note, customer refund and stock return commands in one transaction.
create table public.pos_returns (
  org_id uuid not null references public.organizations(id) on delete cascade,
  key uuid not null,
  actor_id uuid not null references auth.users(id),
  invoice_id uuid not null,
  shift_id uuid,
  request jsonb not null,
  result jsonb not null,
  created_at timestamptz not null default now(),
  primary key (org_id, key),
  foreign key (org_id, invoice_id) references public.invoices(org_id, id) on delete cascade,
  foreign key (org_id, shift_id) references public.pos_shifts(org_id, id)
);
create index pos_returns_actor on public.pos_returns(actor_id);
create index pos_returns_invoice on public.pos_returns(org_id, invoice_id);
create index pos_returns_shift on public.pos_returns(org_id, shift_id);
alter table public.pos_returns enable row level security;
alter table public.pos_returns force row level security;
create policy no_direct_access on public.pos_returns for all to authenticated using (false) with check (false);
revoke all on public.pos_returns from public, anon, authenticated, service_role;
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select 'pos_returns', c.column_name, case when c.column_name in ('actor_id', 'request', 'result') then 'personal' else 'internal' end, 'unverified', true
from information_schema.columns c where c.table_schema = 'public' and c.table_name = 'pos_returns';

-- Finance corrections of a POS sale stay blocked unless the POS return command opened this transaction for that sale.
create or replace function private.guard_pos_correction() returns trigger language plpgsql security definer set search_path = '' as $$
declare invoice_id uuid;
begin
  if tg_table_name = 'payments' then
    select p.invoice_id into invoice_id from public.payments p
      where p.org_id = new.org_id and p.id = coalesce(new.reversal_of, new.refund_of);
  elsif tg_table_name = 'credit_notes' then invoice_id := new.invoice_id;
  elsif tg_table_name = 'stock_moves' then
    if new.kind::text <> 'customer_return' or new.source_type <> 'invoice' then return new; end if;
    invoice_id := new.source_id;
  else
    if new.status::text <> 'cancelled' then return new; end if;
    invoice_id := new.id;
  end if;
  if tg_table_name <> 'invoices' and invoice_id::text = nullif(current_setting('bbn.pos_return', true), '') then return new; end if;
  if exists(select 1 from public.pos_checkout_requests r where r.org_id = new.org_id and r.result->>'invoiceId' = invoice_id::text) then
    raise exception 'POS sale corrections must use POS returns';
  end if;
  return new;
end;
$$;

-- The refund for returned quantities, with the bill discount and VAT prorated exactly as the credit note will be.
create function private.pos_return_quote(p_org_id uuid, p_invoice_id uuid, p_lines jsonb) returns bigint
language plpgsql stable security definer set search_path = '' as $$
declare line jsonb; item public.invoice_items; quantity numeric; used_quantity numeric; used_raw numeric; chosen jsonb := '[]';
begin
  for line in select value from jsonb_array_elements(p_lines) loop
    select * into item from public.invoice_items where org_id = p_org_id and invoice_id = p_invoice_id and id = (line->>'invoice_item_id')::uuid;
    if not found then raise exception 'Return line unavailable'; end if;
    select coalesce(sum(c.quantity), 0), coalesce(sum(c.raw_satang), 0) into used_quantity, used_raw
      from public.credit_note_lines c where c.org_id = p_org_id and c.invoice_item_id = item.id;
    quantity := (line->>'quantity')::numeric;
    if quantity > item.quantity - used_quantity then raise exception 'Return exceeds the quantity sold'; end if;
    chosen := chosen || jsonb_build_array(jsonb_build_object('invoice_item_id', item.id,
      'raw_satang', round((used_quantity + quantity) * item.unit_price_satang) - used_raw));
  end loop;
  return (private.credit_note_totals(p_org_id, p_invoice_id, chosen)->>'amountDueSatang')::bigint;
end;
$$;
revoke all on function private.pos_return_quote(uuid, uuid, jsonb) from public, anon, authenticated, service_role;

create function private.assert_pos_return_lines(p_lines jsonb) returns void language plpgsql immutable set search_path = '' as $$
begin
  if p_lines is null or jsonb_typeof(p_lines) <> 'array' or jsonb_array_length(p_lines) not between 1 and 50
    or exists(select 1 from jsonb_array_elements(p_lines) e where jsonb_typeof(e) <> 'object'
      or e->>'invoice_item_id' is null or e->>'quantity' is null
      or (e->>'quantity')::numeric not between 1 and 999
      or (e->>'quantity')::numeric <> trunc((e->>'quantity')::numeric))
    or (select count(*) <> count(distinct (e->>'invoice_item_id')::uuid) from jsonb_array_elements(p_lines) e) then
    raise exception 'Invalid return lines';
  end if;
end;
$$;
revoke all on function private.assert_pos_return_lines(jsonb) from public, anon, authenticated, service_role;

create function public.find_pos_receipt(p_org_id uuid, p_number text) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare sale public.invoices; receipt jsonb;
begin
  perform private.assert_pos_access(p_org_id);
  if p_number is null or length(btrim(p_number)) not between 1 and 80 then raise exception 'Invalid receipt number'; end if;
  select i.* into sale from public.invoices i where i.org_id = p_org_id and i.number = btrim(p_number);
  if found then
    select r.result into receipt from public.pos_checkout_requests r where r.org_id = p_org_id and r.result->>'invoiceId' = sale.id::text;
  end if;
  if receipt is null then return null; end if;
  return jsonb_build_object('invoiceId', sale.id, 'number', sale.number, 'issueDate', sale.issue_date, 'totalSatang', sale.amount_satang,
    'customer', (select c.name from public.clients c where c.org_id = p_org_id and c.id = sale.client_id),
    'method', (select p.method from public.payments p where p.org_id = p_org_id and p.id = (receipt->>'paymentId')::uuid),
    'refundedSatang', (select coalesce(sum(n.amount_satang), 0) from public.credit_notes n where n.org_id = p_org_id and n.invoice_id = sale.id),
    'lines', (select jsonb_agg(jsonb_build_object('id', l.id, 'description', l.description, 'unit', l.unit, 'quantity', l.quantity,
        'unitPriceSatang', l.unit_price_satang, 'stockable', l.is_stockable,
        'returnedQuantity', (select coalesce(sum(c.quantity), 0) from public.credit_note_lines c where c.org_id = p_org_id and c.invoice_item_id = l.id))
        order by l.position, l.id)
      from public.invoice_stock_lines l where l.org_id = p_org_id and l.invoice_id = sale.id));
end;
$$;

create function public.quote_pos_return(p_org_id uuid, p_invoice_id uuid, p_lines jsonb) returns bigint
language plpgsql stable security definer set search_path = '' as $$
begin
  perform private.assert_pos_access(p_org_id);
  perform private.assert_pos_return_lines(p_lines);
  if p_invoice_id is null or not exists(select 1 from public.pos_checkout_requests r where r.org_id = p_org_id and r.result->>'invoiceId' = p_invoice_id::text) then
    raise exception 'POS receipt unavailable';
  end if;
  return private.pos_return_quote(p_org_id, p_invoice_id, p_lines);
end;
$$;

create function public.return_pos_sale(p_org_id uuid, p_key uuid, p_invoice_id uuid, p_lines jsonb,
  p_restock boolean, p_reason text, p_expected_refund_satang bigint)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  s public.pos_shifts; command public.pos_returns; sale jsonb; receipt public.payments; note public.credit_notes;
  request jsonb; line jsonb; move record; outcome jsonb;
  refund bigint; base bigint; vat bigint; credit_id uuid; refund_id uuid; entry_id uuid;
  need numeric; take numeric; restocked numeric := 0; line_no integer := 1;
  today date := (now() at time zone 'Asia/Bangkok')::date;
begin
  perform private.assert_pos_access(p_org_id);
  if p_key is null or p_invoice_id is null or p_restock is null or p_reason is null or length(btrim(p_reason)) not between 3 and 200
    or p_expected_refund_satang is null or p_expected_refund_satang not between 1 and 9007199254740991 then
    raise exception 'Invalid return';
  end if;
  perform private.assert_pos_return_lines(p_lines);
  -- Same lock order as checkout and close: the cashier's open shift, then the command key.
  select * into s from public.pos_shifts where org_id = p_org_id and cashier_id = auth.uid() and closed_at is null for update;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org_id::text || ':' || p_key::text, 0));
  request := jsonb_build_object('invoice', p_invoice_id, 'lines', p_lines, 'restock', p_restock, 'reason', btrim(p_reason), 'refund', p_expected_refund_satang);
  select * into command from public.pos_returns where org_id = p_org_id and key = p_key;
  if found then
    if command.request <> request or command.actor_id <> auth.uid() then raise exception 'Idempotency conflict'; end if;
    return command.result;
  end if;
  select r.result into sale from public.pos_checkout_requests r where r.org_id = p_org_id and r.result->>'invoiceId' = p_invoice_id::text;
  if sale is null then raise exception 'POS receipt unavailable'; end if;
  perform private.lock_finance_customer(p_org_id, p_invoice_id);
  perform 1 from public.invoices where org_id = p_org_id and id = p_invoice_id for update;
  select * into receipt from public.payments where org_id = p_org_id and id = (sale->>'paymentId')::uuid;
  -- ponytail: the register only takes cash today; add the matching account per method when POS accepts others.
  if receipt.method::text <> 'cash' then raise exception 'Only cash POS sales can be refunded at the register'; end if;
  perform private.assert_finance_date_open(p_org_id, today);
  if (select count(*) from public.gl_accounts where org_id = p_org_id and code in ('1110','1130','4100','2130')) <> 4 then
    raise exception 'Configure the standard cash, receivable, sales and VAT accounts in Settings / Chart of accounts before a return';
  end if;
  refund := private.pos_return_quote(p_org_id, p_invoice_id, p_lines);
  if refund <= 0 then raise exception 'Nothing to refund for this return'; end if;
  if refund <> p_expected_refund_satang then raise exception 'Refund amount changed. Find the receipt again and review the return.'; end if;

  perform set_config('bbn.pos_return', p_invoice_id::text, true);
  credit_id := public.issue_credit_note(p_org_id, p_invoice_id,
    (select jsonb_agg(jsonb_build_object('invoice_item_id', e->>'invoice_item_id', 'quantity', (e->>'quantity')::numeric)) from jsonb_array_elements(p_lines) e),
    btrim(p_reason), gen_random_uuid());
  select * into note from public.credit_notes where org_id = p_org_id and id = credit_id;
  base := (note.snapshot->'document'->>'baseSatang')::bigint;
  vat := (note.snapshot->'document'->>'vatSatang')::bigint;
  if note.amount_satang <> refund or base + vat <> refund then raise exception 'Refund amount changed. Find the receipt again and review the return.'; end if;
  refund_id := public.refund_customer_credit(p_org_id, receipt.id, refund, 'POS return ' || note.number, today, receipt.method, gen_random_uuid());
  if p_restock then
    for line in select value from jsonb_array_elements(p_lines) loop
      need := (line->>'quantity')::numeric;
      for move in select m.id, m.quantity, coalesce((select sum(r.quantity) from public.stock_moves r
            where r.org_id = p_org_id and r.return_of_move_id = m.id and r.kind::text = 'customer_return'), 0) as returned
          from public.stock_moves m where m.org_id = p_org_id and m.source_type = 'invoice' and m.source_id = p_invoice_id
            and m.source_line_id = (line->>'invoice_item_id')::uuid and m.kind::text = 'delivery' order by m.sequence loop
        take := least(need, move.quantity - move.returned);
        continue when take <= 0;
        perform public.return_invoice_delivery(p_org_id, p_invoice_id, move.id, move.returned + take);
        need := need - take;
        restocked := restocked + take;
        exit when need = 0;
      end loop;
    end loop;
  end if;
  perform set_config('bbn.pos_return', '', true);

  -- Like checkout, the reversal posts on the open return date.
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_credit_note_id)
    values(p_org_id, today, 'POS return credit note ' || note.number, auth.uid(), credit_id) returning id into entry_id;
  if base > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values(p_org_id, entry_id, line_no, '4100', base, 0);
    line_no := line_no + 1;
  end if;
  if vat > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values(p_org_id, entry_id, line_no, '2130', vat, 0);
    line_no := line_no + 1;
  end if;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, line_no, '1130', 0, refund);
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_payment_id)
    values(p_org_id, today, 'POS cash refund ' || note.number, auth.uid(), refund_id) returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, 1, '1130', refund, 0), (p_org_id, entry_id, 2, '1110', 0, refund);

  outcome := jsonb_build_object('invoiceId', p_invoice_id, 'creditNoteId', credit_id, 'number', note.number,
    'refundPaymentId', refund_id, 'refundSatang', refund, 'method', receipt.method, 'restockedQuantity', restocked);
  insert into public.pos_returns(org_id, key, actor_id, invoice_id, shift_id, request, result)
    values(p_org_id, p_key, auth.uid(), p_invoice_id, s.id, request, outcome);
  if s.id is not null then perform public.pos_shift_report(p_org_id, s.id); end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'invoice', p_invoice_id, 'pos_returned', 'Returned POS sale with credit note, cash refund and journal reversal', outcome);
  return outcome;
end;
$$;

-- Cash refunds leave the drawer of the shift that paid them out.
create or replace function public.pos_shift_report(p_org_id uuid, p_shift_id uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; sales numeric; cash_in numeric; cash_out numeric; refunds numeric; expected numeric; sales_count bigint;
begin
  perform private.assert_pos_access(p_org_id);
  select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id and cashier_id = auth.uid() for update;
  if not found then raise exception 'Shift unavailable'; end if;
  if s.closed_at is not null then return s.z_report; end if;
  select coalesce(sum((r.result->>'totalSatang')::numeric),0), count(*) into sales, sales_count
    from public.pos_checkout_requests r where r.org_id = p_org_id and r.shift_id = s.id and r.result is not null;
  select coalesce(sum(m.amount_satang) filter(where m.kind = 'in'),0), coalesce(sum(m.amount_satang) filter(where m.kind = 'out'),0)
    into cash_in, cash_out from public.pos_cash_movements m where m.org_id = p_org_id and m.shift_id = s.id;
  select coalesce(sum((r.result->>'refundSatang')::numeric),0) into refunds
    from public.pos_returns r where r.org_id = p_org_id and r.shift_id = s.id;
  expected := s.opening_satang + sales + cash_in - cash_out - refunds;
  if greatest(sales, cash_in, cash_out, refunds, abs(expected)) > 9007199254740991 then raise exception 'Shift totals exceed safe money range'; end if;
  return jsonb_build_object('shiftId', s.id, 'register', s.register, 'openedAt', s.opened_at, 'closedAt', null,
    'kind', 'X', 'openingSatang', s.opening_satang, 'salesSatang', sales, 'salesCount', sales_count,
    'cashInSatang', cash_in, 'cashOutSatang', cash_out, 'refundsSatang', refunds, 'expectedSatang', expected, 'countedSatang', null, 'overShortSatang', null);
end;
$$;

revoke all on function public.find_pos_receipt(uuid,text), public.quote_pos_return(uuid,uuid,jsonb),
  public.return_pos_sale(uuid,uuid,uuid,jsonb,boolean,text,bigint) from public, anon, service_role;
grant execute on function public.find_pos_receipt(uuid,text), public.quote_pos_return(uuid,uuid,jsonb),
  public.return_pos_sale(uuid,uuid,uuid,jsonb,boolean,text,bigint) to authenticated;
