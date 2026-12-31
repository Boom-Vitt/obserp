begin;
create extension if not exists pgtap with schema extensions;
select plan(1);
do $$
<<pos_returns>>
declare
  org uuid := gen_random_uuid(); owner_id uuid := gen_random_uuid(); member_id uuid := gen_random_uuid(); foreign_id uuid := gen_random_uuid();
  buyer uuid := gen_random_uuid(); product_id uuid := gen_random_uuid(); service_id uuid := gen_random_uuid(); warehouse_id uuid;
  shift uuid := gen_random_uuid(); key uuid := gen_random_uuid(); today date := (now() at time zone 'Asia/Bangkok')::date;
  sale jsonb; service_sale jsonb; found jsonb; outcome jsonb; replay jsonb; report jsonb; failed boolean;
  invoice uuid; item uuid; service_item uuid; one jsonb; two jsonb;
begin
  insert into auth.users(id) values(owner_id), (member_id), (foreign_id);
  insert into public.organizations(id, name, slug) values(org, 'Synthetic returns shop', 'pos-returns-' || org);
  insert into public.memberships(org_id, user_id, role) values(org, owner_id, 'owner'), (org, member_id, 'member');
  insert into public.clients(id, org_id, name) values(buyer, org, 'Synthetic returns customer');
  insert into public.products(id, org_id, name, sku, type, unit, list_price_satang, tax_rate_bps, is_stockable, cost_satang)
    values(product_id, org, 'Synthetic returned item', 'RET-FAKE', 'goods', 'piece', 10700, 700, true, 2500),
      (service_id, org, 'Synthetic returned service', 'RET-SERVICE', 'service', 'unit', 2000, 0, false, 0);
  select w.id into warehouse_id from public.warehouses w where w.org_id = org and w.is_default;
  if warehouse_id is null then
    insert into public.warehouses(org_id, code, name, is_default) values(org, 'RET', 'Synthetic returns warehouse', true) returning id into warehouse_id;
  end if;
  insert into public.org_settings(org_id, legal_name, business_address, tax_id, tax_status, prices_include_vat, tax_invoice_template, allow_negative_stock)
    values(org, 'Synthetic returns seller', 'Synthetic shop address', '1111111111119', 'registered', true, '{"branch_code":"00000"}', false)
    on conflict(org_id) do update set legal_name = excluded.legal_name, business_address = excluded.business_address,
      tax_id = excluded.tax_id, tax_status = excluded.tax_status, prices_include_vat = true,
      tax_invoice_template = excluded.tax_invoice_template, allow_negative_stock = false;
  perform set_config('request.jwt.claims', jsonb_build_object('sub', owner_id, 'aal', 'aal1', 'role', 'authenticated')::text, true);
  set local role authenticated;
  perform public.install_thai_sme_chart(org);
  perform public.save_org_branch(org,'00001','Synthetic returns branch','Synthetic returns address',null,true);
  perform public.set_branch_abb_eligibility(org,'00001',true);
  perform public.adjust_stock(org, product_id, warehouse_id, 5, 'Synthetic returns opening count', gen_random_uuid(), 2500);
  perform public.open_pos_shift(org, shift, 'Synthetic returns till', 10000);
  -- 3 x 107.00 VAT-inclusive less a 16.05 gross discount = 304.95 (base 285.00, VAT 19.95).
  sale := public.checkout_pos(org, gen_random_uuid(), buyer, jsonb_build_array(jsonb_build_object('product_id', product_id, 'quantity', 3)), 1605, 30495, 30495, shift, '00001');
  assert sale->>'number' like 'ABB-00001-%' and sale->>'branchCode'='00001', 'Return source is a selected-branch ABB receipt';
  service_sale := public.checkout_pos(org, gen_random_uuid(), buyer, jsonb_build_array(jsonb_build_object('product_id', service_id, 'quantity', 1)), 0, 2000, 2000, shift);
  invoice := (sale->>'invoiceId')::uuid;

  found := public.find_pos_receipt(org, '  ' || (sale->>'number') || ' ');
  assert found->>'invoiceId' = invoice::text and found->>'method' = 'cash' and (found->>'refundedSatang')::bigint = 0, 'Receipt found by its number';
  assert jsonb_array_length(found->'lines') = 1 and (found->'lines'->0->>'quantity')::numeric = 3
    and (found->'lines'->0->>'returnedQuantity')::numeric = 0 and (found->'lines'->0->>'stockable')::boolean, 'Receipt lines show what can still be returned';
  assert public.find_pos_receipt(org, 'ABB-0000-UNKNOWN') is null, 'Unknown receipt is not found';
  item := (found->'lines'->0->>'id')::uuid;
  service_item := (public.find_pos_receipt(org, service_sale->>'number')->'lines'->0->>'id')::uuid;
  one := jsonb_build_array(jsonb_build_object('invoice_item_id', item, 'quantity', 1));
  two := jsonb_build_array(jsonb_build_object('invoice_item_id', item, 'quantity', 2));

  assert public.quote_pos_return(org, invoice, one) = 10165, 'Quote prorates the bill discount and VAT';
  begin perform public.quote_pos_return(org, invoice, jsonb_build_array(jsonb_build_object('invoice_item_id', item, 'quantity', 4))); failed := false;
  exception when others then failed := sqlerrm = 'Return exceeds the quantity sold'; end;
  assert failed, 'Quote refuses more than sold';
  begin perform public.return_pos_sale(org, gen_random_uuid(), invoice, jsonb_build_array(jsonb_build_object('invoice_item_id', item, 'quantity', 4)), true, 'Synthetic over return', 40660); failed := false;
  exception when others then failed := sqlerrm = 'Return exceeds the quantity sold'; end;
  assert failed, 'Cannot refund more than sold';
  begin perform public.return_pos_sale(org, gen_random_uuid(), invoice, one, true, 'Synthetic forged refund', 30495); failed := false;
  exception when others then failed := sqlerrm like 'Refund amount changed%'; end;
  assert failed, 'Forged refund amount refused';
  begin perform public.return_pos_sale(org, gen_random_uuid(), gen_random_uuid(), one, true, 'Synthetic unknown sale', 10165); failed := false;
  exception when others then failed := sqlerrm = 'POS receipt unavailable'; end;
  assert failed, 'Only POS receipts can be returned';
  begin perform public.return_pos_sale(org, gen_random_uuid(), invoice, jsonb_build_array(jsonb_build_object('invoice_item_id', service_item, 'quantity', 1)), true, 'Synthetic foreign line', 2000); failed := false;
  exception when others then failed := sqlerrm = 'Return line unavailable'; end;
  assert failed, 'Lines of another receipt refused';
  perform public.update_finance_lock_date(org, today);
  begin perform public.return_pos_sale(org, gen_random_uuid(), invoice, one, true, 'Synthetic locked period', 10165); failed := false;
  exception when others then failed := sqlerrm = 'Finance period is locked'; end;
  assert failed, 'Closed return date refused';
  perform public.update_finance_lock_date(org, null);

  -- Partial return with restock.
  outcome := public.return_pos_sale(org, key, invoice, one, true, '  Synthetic changed mind ', 10165);
  assert (outcome->>'refundSatang')::bigint = 10165 and (outcome->>'restockedQuantity')::numeric = 1
    and outcome->>'number' like 'CN-%' and outcome->>'method' = 'cash', 'Partial return refunds cash and issues a credit note';
  replay := public.return_pos_sale(org, key, invoice, one, true, 'Synthetic changed mind', 10165);
  assert replay = outcome, 'Same command replays the frozen result';
  begin perform public.return_pos_sale(org, key, invoice, one, false, 'Synthetic changed mind', 10165); failed := false;
  exception when others then failed := sqlerrm = 'Idempotency conflict'; end;
  assert failed, 'Changed command conflicts';
  begin perform public.issue_credit_note(org, invoice, one, 'Synthetic direct credit', gen_random_uuid()); failed := false;
  exception when others then failed := sqlerrm = 'POS sale corrections must use POS returns'; end;
  assert failed, 'Finance credit notes stay blocked after a POS return';
  report := public.pos_shift_report(org, shift);
  assert (report->>'refundsSatang')::bigint = 10165 and (report->>'expectedSatang')::bigint = 10000 + 30495 + 2000 - 10165, 'Cash refund leaves the open drawer';
  reset role;
  assert (select count(*) = 1 from public.credit_notes where org_id = org and invoice_id = invoice and amount_satang = 10165 and reason = 'Synthetic changed mind'), 'One credit note linked to the receipt';
  assert (select n.snapshot->>'originalNumber'=sale->>'number'
    and n.snapshot->'seller'=snap.snapshot->'seller'
    and snap.snapshot->'taxInvoice'->>'branchCode'='00001'
    from public.credit_notes n join public.invoices i on i.org_id=n.org_id and i.id=n.invoice_id
    join public.invoice_snapshots snap on snap.org_id=i.org_id and snap.id=i.issued_snapshot_id
    where n.org_id=org and n.id=(outcome->>'creditNoteId')::uuid), 'Return keeps the original branch seller and ABB reference';
  assert (select count(*) = 1 from public.payments where org_id = org and id = (outcome->>'refundPaymentId')::uuid
    and refund_of = (sale->>'paymentId')::uuid and amount_satang = -10165 and method = 'cash' and verification_state = 'verified'), 'One cash refund against the original receipt';
  assert (select quantity = 3 from public.stock_balances b where b.org_id = org and b.product_id = pos_returns.product_id and b.warehouse_id = pos_returns.warehouse_id), 'Restock adds the returned unit once';
  assert (select count(*) = 1 from public.stock_moves m where m.org_id = org and m.source_id = invoice and m.kind::text = 'customer_return' and m.quantity = 1), 'One customer return move';
  assert (select sum(l.debit_satang - l.credit_satang) = 30495 + 2000 - 10165 from public.journal_lines l where l.org_id = org and l.account_code = '1110'), 'Cash reversed';
  assert (select sum(l.credit_satang - l.debit_satang) = 28500 + 2000 - 9500 from public.journal_lines l where l.org_id = org and l.account_code = '4100'), 'Sales reversed';
  assert (select sum(l.credit_satang - l.debit_satang) = 1995 - 665 from public.journal_lines l where l.org_id = org and l.account_code = '2130'), 'VAT reversed';
  assert (select sum(l.debit_satang - l.credit_satang) = 0 from public.journal_lines l where l.org_id = org and l.account_code = '1130'), 'Receivable stays cleared';
  assert (select bool_and(t.net = 0) from (select sum(l.debit_satang - l.credit_satang) net from public.journal_lines l where l.org_id = org group by l.entry_id) t), 'Every journal entry balances';
  assert (select count(*) = 1 from public.journal_entries where org_id = org and source_credit_note_id = (outcome->>'creditNoteId')::uuid)
    and (select count(*) = 1 from public.journal_entries where org_id = org and source_payment_id = (outcome->>'refundPaymentId')::uuid), 'Credit note and refund each post once';

  -- The rest comes back damaged: refunded, not restocked.
  set local role authenticated;
  assert (public.find_pos_receipt(org, sale->>'number')->'lines'->0->>'returnedQuantity')::numeric = 1, 'Receipt shows the earlier return';
  outcome := public.return_pos_sale(org, gen_random_uuid(), invoice, two, false, 'Synthetic damaged goods', 20330);
  assert (outcome->>'refundSatang')::bigint = 20330 and (outcome->>'restockedQuantity')::numeric = 0, 'Full remainder refunded without restock';
  begin perform public.return_pos_sale(org, gen_random_uuid(), invoice, one, true, 'Synthetic extra return', 10165); failed := false;
  exception when others then failed := sqlerrm = 'Return exceeds the quantity sold'; end;
  assert failed, 'Nothing left to return';
  outcome := public.return_pos_sale(org, gen_random_uuid(), (service_sale->>'invoiceId')::uuid,
    jsonb_build_array(jsonb_build_object('invoice_item_id', service_item, 'quantity', 1)), true, 'Synthetic service refund', 2000);
  assert (outcome->>'refundSatang')::bigint = 2000 and (outcome->>'restockedQuantity')::numeric = 0, 'Service refund has nothing to restock';
  report := public.close_pos_shift(org, shift, 10000);
  assert (report->>'refundsSatang')::bigint = 32495 and (report->>'expectedSatang')::bigint = 10000 and (report->>'overShortSatang')::bigint = 0, 'Z report nets all refunds';
  -- With the shift closed the next refund is unshifted and the frozen Z report is untouched.
  service_sale := public.checkout_pos(org, gen_random_uuid(), buyer, jsonb_build_array(jsonb_build_object('product_id', service_id, 'quantity', 1)), 0, 2000, 2000);
  perform public.return_pos_sale(org, gen_random_uuid(), (service_sale->>'invoiceId')::uuid,
    jsonb_build_array(jsonb_build_object('invoice_item_id', (public.find_pos_receipt(org, service_sale->>'number')->'lines'->0->>'id')::uuid, 'quantity', 1)), false, 'Synthetic unshifted refund', 2000);
  assert public.pos_shift_report(org, shift) = report, 'Closed Z report is unchanged by later refunds';
  reset role;
  assert (select sum(amount_satang) = 30495 from public.credit_notes where org_id = org and invoice_id = invoice), 'Credits equal the original receipt exactly';
  assert (select quantity = 3 from public.stock_balances b where b.org_id = org and b.product_id = pos_returns.product_id and b.warehouse_id = pos_returns.warehouse_id), 'Damaged goods are not restocked';
  assert (select sum(l.debit_satang - l.credit_satang) = 0 from public.journal_lines l where l.org_id = org and l.account_code in ('1110', '4100', '2130', '1130')), 'Fully returned sales leave no balance';
  assert (select count(*) = 4 from public.pos_returns where org_id = org) and (select count(*) = 1 from public.pos_returns where org_id = org and shift_id is null), 'One record per completed return';

  perform set_config('request.jwt.claims', jsonb_build_object('sub', member_id, 'aal', 'aal1', 'role', 'authenticated')::text, true);
  set local role authenticated;
  begin perform public.find_pos_receipt(org, sale->>'number'); failed := false; exception when others then failed := sqlerrm like 'Only owners and admins%'; end;
  assert failed, 'Member cannot look up receipts';
  begin perform public.quote_pos_return(org, invoice, one); failed := false; exception when others then failed := sqlerrm like 'Only owners and admins%'; end;
  assert failed, 'Member cannot quote';
  begin perform public.return_pos_sale(org, gen_random_uuid(), invoice, one, true, 'Synthetic member return', 10165); failed := false; exception when others then failed := sqlerrm like 'Only owners and admins%'; end;
  assert failed, 'Member cannot return';
  reset role;
  perform set_config('request.jwt.claims', jsonb_build_object('sub', foreign_id, 'aal', 'aal1', 'role', 'authenticated')::text, true);
  set local role authenticated;
  begin perform public.return_pos_sale(org, gen_random_uuid(), invoice, one, true, 'Synthetic foreign return', 10165); failed := false; exception when others then failed := sqlerrm like 'Only owners and admins%'; end;
  assert failed, 'Foreign actor denied';
  begin perform 1 from public.pos_returns; failed := false; exception when insufficient_privilege then failed := true; end;
  assert failed, 'Return records have no direct access';
  reset role;
  assert not has_function_privilege('anon', 'public.return_pos_sale(uuid,uuid,uuid,jsonb,boolean,text,bigint,text)', 'execute')
    and not has_function_privilege('service_role', 'public.return_pos_sale(uuid,uuid,uuid,jsonb,boolean,text,bigint,text)', 'execute')
    and not has_function_privilege('anon', 'public.find_pos_receipt(uuid,text)', 'execute')
    and not has_function_privilege('anon', 'public.quote_pos_return(uuid,uuid,jsonb)', 'execute'), 'Anonymous and service role denied';
end $$;
select pass('POS returns: over-return, credit note, cash refund, restock, GL reversal, shift drawer, replay and permissions');
select * from finish();
rollback;
