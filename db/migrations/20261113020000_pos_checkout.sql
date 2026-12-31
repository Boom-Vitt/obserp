-- POS uses the existing document, payment and stock commands in one transaction.
create table public.pos_checkout_requests (
  org_id uuid not null references public.organizations(id) on delete cascade,
  key uuid not null,
  actor_id uuid not null references auth.users(id),
  request jsonb not null,
  result jsonb,
  primary key (org_id, key)
);
create index pos_checkout_requests_actor on public.pos_checkout_requests(actor_id);
create policy no_direct_access on public.pos_checkout_requests for all to authenticated using (false) with check (false);
alter table public.pos_checkout_requests enable row level security;
alter table public.pos_checkout_requests force row level security;
revoke all on public.pos_checkout_requests from public, anon, authenticated, service_role;
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('pos_checkout_requests', 'org_id', 'internal', 'unverified', true),
  ('pos_checkout_requests', 'key', 'internal', 'unverified', true),
  ('pos_checkout_requests', 'actor_id', 'personal', 'unverified', true),
  ('pos_checkout_requests', 'request', 'personal', 'unverified', true),
  ('pos_checkout_requests', 'result', 'personal', 'unverified', true);

create function public.checkout_pos(
  p_org_id uuid, p_key uuid, p_client_id uuid, p_lines jsonb,
  p_discount_satang bigint, p_expected_total_satang bigint, p_cash_satang bigint
) returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  command public.pos_checkout_requests;
  request jsonb;
  profile public.org_settings;
  product public.products;
  line jsonb;
  invoice public.invoices;
  sale_id uuid := gen_random_uuid();
  payment_id uuid;
  claim_id uuid;
  entry_id uuid;
  position integer := 0;
  taxable boolean := false;
  today date := (now() at time zone 'Asia/Bangkok')::date;
  receipt_result jsonb;
begin
  if not private.is_org_staff(p_org_id) or not (array['finance:access','inventory:access','products:access','clients:access'] <@ public.my_permissions(p_org_id)) then
    raise exception 'Only owners and admins with finance access may check out';
  end if;
  if p_key is null or p_client_id is null or p_lines is null
    or jsonb_typeof(p_lines) <> 'array' or jsonb_array_length(p_lines) not between 1 and 50
    or p_discount_satang is null or p_discount_satang not between 0 and 9007199254740991
    or p_expected_total_satang is null or p_expected_total_satang not between 1 and 9007199254740991
    or p_cash_satang is null or p_cash_satang not between p_expected_total_satang and 9007199254740991 then
    raise exception 'Invalid checkout';
  end if;
  if exists (select 1 from jsonb_array_elements(p_lines) e where jsonb_typeof(e) <> 'object'
    or e->>'product_id' is null or e->>'quantity' is null
    or (e->>'quantity')::numeric not between 1 and 999
    or (e->>'quantity')::numeric <> trunc((e->>'quantity')::numeric))
    or (select count(*) <> count(distinct (e->>'product_id')::uuid) from jsonb_array_elements(p_lines) e) then
    raise exception 'Invalid checkout lines';
  end if;
  request := jsonb_build_object('client', p_client_id, 'lines', p_lines, 'discount', p_discount_satang,
    'total', p_expected_total_satang, 'cash', p_cash_satang);
  insert into public.pos_checkout_requests(org_id, key, actor_id, request)
    values(p_org_id, p_key, auth.uid(), request) on conflict do nothing;
  select * into command from public.pos_checkout_requests where org_id = p_org_id and key = p_key for update;
  if command.request <> request or command.actor_id <> auth.uid() then raise exception 'Idempotency conflict'; end if;
  if command.result is not null then return command.result; end if;
  perform 1 from public.clients where org_id = p_org_id and id = p_client_id for update;
  if not found then raise exception 'Customer unavailable'; end if;
  select * into profile from public.org_settings where org_id = p_org_id for share;
  if not found then raise exception 'Complete seller profile required'; end if;
  if profile.require_different_payment_reviewer then raise exception 'POS cash checkout requires a different receipt reviewer in this workspace. Use the finance receipt workflow.'; end if;
  perform private.assert_finance_date_open(p_org_id, today);
  if (select count(*) from public.gl_accounts where org_id = p_org_id and code in ('1110','1130','4100','2130')) <> 4 then
    raise exception 'Configure the standard cash, receivable, sales and VAT accounts in Settings / Chart of accounts before checkout';
  end if;
  insert into public.invoices(id, org_id, client_id, number, issue_date, due_date, prices_include_vat, discount_satang, notes)
    values(sale_id, p_org_id, p_client_id, 'DRAFT-' || sale_id, today, today, profile.prices_include_vat, 0, 'POS cash sale');
  for line in select value from jsonb_array_elements(p_lines) order by value->>'product_id' loop
    select * into product from public.products where org_id = p_org_id and id = (line->>'product_id')::uuid and active for share;
    if not found then raise exception 'Active product unavailable'; end if;
    taxable := taxable or (profile.vat_registered and product.tax_rate_bps > 0);
    insert into public.invoice_items(org_id, invoice_id, product_id, description, quantity, unit, unit_price_satang, tax_rate_bps, position)
      values(p_org_id, sale_id, product.id, product.name, (line->>'quantity')::integer, product.unit,
        product.list_price_satang, case when profile.vat_registered then product.tax_rate_bps else 0 end, position);
    position := position + 1;
  end loop;
  update public.invoices set discount_satang = p_discount_satang where id = sale_id and org_id = p_org_id;
  select * into invoice from public.invoices where id = sale_id and org_id = p_org_id;
  if invoice.amount_satang is distinct from p_expected_total_satang then raise exception 'Prices or tax settings changed. Reload products and review the total.'; end if;
  if taxable then
    perform public.issue_tax_invoice(p_org_id, sale_id, invoice.version, gen_random_uuid(), 'ABB');
  else
    perform public.issue_invoice(p_org_id, sale_id, invoice.version, gen_random_uuid());
  end if;
  if exists(select 1 from public.invoice_stock_lines where org_id = p_org_id and invoice_id = invoice.id and is_stockable) then
    perform public.deliver_invoice(p_org_id, sale_id);
  end if;
  claim_id := public.submit_internal_payment_claim(p_org_id, sale_id, invoice.amount_satang, 'POS cash sale', gen_random_uuid());
  payment_id := public.review_payment_claim_with_evidence(p_org_id, claim_id, invoice.amount_satang, 'POS cash received', gen_random_uuid(), 'verified', today, 'cash');

  -- POS posts on the open sale date; historical draft posting remains unchanged.
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_invoice_id)
    values(p_org_id, today, 'POS sales invoice', auth.uid(), sale_id) returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, 1, '1130', invoice.total_satang, 0);
  if invoice.total_satang > invoice.vat_satang then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values(p_org_id, entry_id, 2, '4100', 0, invoice.total_satang - invoice.vat_satang);
  end if;
  if invoice.vat_satang > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values(p_org_id, entry_id, 3, '2130', 0, invoice.vat_satang);
  end if;
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_payment_id)
    values(p_org_id, today, 'POS cash receipt', auth.uid(), payment_id) returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, 1, '1110', invoice.amount_satang, 0),
      (p_org_id, entry_id, 2, '1130', 0, invoice.amount_satang);
  select jsonb_build_object('invoiceId', i.id, 'number', i.number, 'paymentId', payment_id,
    'totalSatang', i.amount_satang, 'cashSatang', p_cash_satang, 'changeSatang', p_cash_satang - i.amount_satang)
    into receipt_result from public.invoices i where i.id = sale_id and i.org_id = p_org_id;
  update public.pos_checkout_requests set result = receipt_result where org_id = p_org_id and key = p_key;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'invoice', sale_id, 'pos_checked_out', 'Completed POS cash sale with stock and journal postings', receipt_result);
  return receipt_result;
end;
$$;
revoke all on function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint) from public, anon, service_role;
grant execute on function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint) to authenticated;

create function private.guard_pos_correction() returns trigger language plpgsql security definer set search_path = '' as $$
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
  if exists(select 1 from public.pos_checkout_requests r where r.org_id = new.org_id and r.result->>'invoiceId' = invoice_id::text) then
    raise exception 'POS sale corrections require the POS reversal workflow, which is not available yet';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_pos_correction() from public, anon, authenticated, service_role;
create trigger guard_pos_payment_correction before insert on public.payments for each row execute function private.guard_pos_correction();
create trigger guard_pos_credit_correction before insert on public.credit_notes for each row execute function private.guard_pos_correction();
create trigger guard_pos_stock_correction before insert on public.stock_moves for each row execute function private.guard_pos_correction();
create trigger guard_pos_cancellation before update on public.invoices for each row execute function private.guard_pos_correction();
