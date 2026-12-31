begin;
create extension if not exists pgtap with schema extensions;
select plan(1);
do $$
<<pos_checkout>>
declare
  org uuid := gen_random_uuid(); owner_id uuid := gen_random_uuid(); member_id uuid := gen_random_uuid(); foreign_id uuid := gen_random_uuid();
  buyer uuid := gen_random_uuid(); product_id uuid := gen_random_uuid(); service_id uuid := gen_random_uuid(); warehouse_id uuid; unpaid_invoice uuid;
  key uuid := gen_random_uuid(); result jsonb; replay jsonb; failed boolean; before_count integer; lines jsonb; total bigint;
begin
  insert into auth.users(id) values(owner_id), (member_id), (foreign_id);
  insert into public.organizations(id, name, slug) values(org, 'Synthetic POS shop', 'pos-' || org);
  insert into public.memberships(org_id, user_id, role) values(org, owner_id, 'owner'), (org, member_id, 'member');
  insert into public.clients(id, org_id, name, credit_limit_satang, credit_policy)
    values(buyer, org, 'Synthetic POS customer', 0, 'block');
  insert into public.products(id, org_id, name, sku, type, unit, list_price_satang, tax_rate_bps, is_stockable, cost_satang)
    values(product_id, org, 'Synthetic POS item', 'POS-FAKE', 'goods', 'piece', 10700, 700, true, 2500),
      (service_id, org, 'Synthetic POS service', 'POS-SERVICE', 'service', 'unit', 2000, 0, false, 0);
  select w.id into warehouse_id from public.warehouses w where w.org_id = org and w.is_default;
  if warehouse_id is null then
    insert into public.warehouses(org_id, code, name, is_default) values(org, 'POS', 'Synthetic POS warehouse', true) returning id into warehouse_id;
  end if;
  insert into public.org_settings(org_id, legal_name, business_address, tax_id, tax_status, prices_include_vat, tax_invoice_template, allow_negative_stock)
    values(org, 'Synthetic POS seller', 'Synthetic shop address', '1111111111119', 'registered', true, '{"branch_code":"00000"}', false)
    on conflict(org_id) do update set legal_name = excluded.legal_name, business_address = excluded.business_address,
      tax_id = excluded.tax_id, tax_status = excluded.tax_status, prices_include_vat = true,
      tax_invoice_template = excluded.tax_invoice_template, allow_negative_stock = false;
  perform set_config('request.jwt.claims', jsonb_build_object('sub', owner_id, 'aal', 'aal1', 'role', 'authenticated')::text, true);
  set local role authenticated;
  perform public.install_thai_sme_chart(org);
  perform public.save_org_branch(org,'00001','Synthetic retail branch','Synthetic branch address','SYNTHETIC-POS',true);
  perform public.set_branch_abb_eligibility(org,'00001',true);
  perform public.save_org_branch(org,'00000','Synthetic head office',null,null,true);
  perform public.set_branch_abb_eligibility(org,'00000',true);
  perform public.adjust_stock(org, product_id, warehouse_id, 5, 'Synthetic POS opening count', gen_random_uuid(), 2500);
  lines := jsonb_build_array(jsonb_build_object('product_id', product_id, 'quantity', 2));
  perform set_config('bbn.defer_credit_check','off',true);
  result := public.checkout_pos(org, key, buyer, lines, 1070, 20330, 30000, null, '00001');
  assert current_setting('bbn.defer_credit_check',true)='off','Successful POS posting restores the prior credit-check state';
  assert (result->>'totalSatang')::bigint = 20330 and (result->>'changeSatang')::bigint = 9670, 'Exact discount, VAT and change';
  assert current_setting('bbn.defer_credit_check',true) is distinct from 'on', 'Cash checkout restores the credit-check boundary';
  assert result->>'number' like 'ABB-00001-%' and result->>'branchCode'='00001', 'VAT checkout issues ABB in selected branch';
  replay := public.checkout_pos(org, key, buyer, lines, 1070, 20330, 30000, null, '00001');
  assert replay = result, 'Same command replays frozen result';
  begin perform public.checkout_pos(org, key, buyer, lines, 1070, 20330, 30000, null, '00000'); failed := false; exception when others then failed := sqlerrm = 'Idempotency conflict'; end;
  assert failed, 'Same checkout key cannot change branch';
  reset role;
  assert (select count(*) = 1 from public.payments where org_id = org and id = (result->>'paymentId')::uuid and verification_state = 'verified' and method = 'cash' and amount_satang = 20330), 'One verified cash receipt';
  assert (select status::text = 'paid' from public.invoices where id = (result->>'invoiceId')::uuid), 'Invoice fully paid';
  assert not exists(select 1 from public.credit_overrides where org_id = org), 'Cash-only customer needs no credit override for a fully paid POS sale';
  assert not exists(select 1 from private.transaction_credit_checks), 'Checkout completes its deferred credit check';
  assert current_setting('bbn.defer_credit_check', true) is distinct from 'on', 'Checkout restores credit enforcement';
  set local role authenticated;
  begin
    insert into public.invoices(org_id,client_id,number) values(org,buyer,'DRAFT-UNPAID-'||gen_random_uuid()) returning id into unpaid_invoice;
    insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values(org,unpaid_invoice,'Synthetic unpaid service',1);
    failed:=false;
  exception when raise_exception then failed:=sqlerrm like 'Customer is on credit hold%'; end;
  assert failed,'POS deferral does not permit ordinary unpaid invoice changes';
  reset role;

  assert (select quantity = 3 from public.stock_balances b where b.org_id = org and b.product_id = pos_checkout.product_id and b.warehouse_id = pos_checkout.warehouse_id), 'Stock reduced exactly once';
  assert (select count(*) = 3 from public.journal_entries where org_id = org), 'Sales, cash and COGS journal posted once';
  assert (select sum(l.debit_satang) = 20330 from public.journal_lines l where l.org_id = org and l.account_code = '1110'), 'Cash debit';
  assert (select sum(l.credit_satang) = 19000 from public.journal_lines l where l.org_id = org and l.account_code = '4100'), 'Net sales credit';
  assert (select sum(l.credit_satang) = 1330 from public.journal_lines l where l.org_id = org and l.account_code = '2130'), 'VAT credit';
  assert (select sum(l.debit_satang - l.credit_satang) = 0 from public.journal_lines l where l.org_id = org), 'Balanced GL';
  assert (select sum(l.debit_satang - l.credit_satang) = 0 from public.journal_lines l where l.org_id = org and l.account_code = '1130'), 'Receivable cleared';
  select count(*) into before_count from public.invoices where org_id = org;
  set local role authenticated;
  begin
    insert into public.invoices(org_id,client_id,number,amount_satang) values(org,buyer,'SYNTHETIC-CREDIT-REFUSED',1);
    failed := false;
  exception when others then failed := sqlerrm like 'Customer is on credit hold%'; end;
  assert failed, 'A paid checkout cannot bypass credit enforcement on later invoices';
  begin perform public.checkout_pos(org, key, buyer, lines, 1070, 20330, 40000); failed := false; exception when others then failed := sqlerrm = 'Idempotency conflict'; end;
  assert failed, 'Changed command conflicts';
  begin perform public.checkout_pos(org, gen_random_uuid(), buyer, lines, 0, 1, 10000); failed := false; exception when others then failed := sqlerrm like 'Prices or tax settings changed%'; end;
  assert failed, 'Stale or forged price refused';
  begin perform public.checkout_pos(org, gen_random_uuid(), buyer, jsonb_build_array(jsonb_build_object('product_id', product_id, 'quantity', 4)), 0, 42800, 50000); failed := false; exception when others then failed := sqlerrm ilike '%stock%'; end;
  assert failed, 'Insufficient stock refuses full checkout';
  assert current_setting('bbn.defer_credit_check',true)='off','Late stock failure restores the prior credit-check state';
  begin perform public.checkout_pos(org, gen_random_uuid(), buyer, lines, 0, 21400, 1); failed := false; exception when others then failed := sqlerrm = 'Invalid checkout'; end;
  assert failed, 'Underpayment refused';
  begin perform public.reverse_payment(org, (result->>'paymentId')::uuid, 'Synthetic reversal test', (now() at time zone 'Asia/Bangkok')::date, gen_random_uuid()); failed := false; exception when others then failed := sqlerrm like 'POS sale corrections%'; end;
  assert failed, 'Cash reversal cannot orphan GL';
  perform public.update_payment_review_policy(org, true);
  replay := public.checkout_pos(org, gen_random_uuid(), buyer, lines, 0, 21400, 30000);
  assert replay->>'pendingReview' = 'true', 'Reviewer separation stages the command without a sale';
  perform public.update_payment_review_policy(org, false);
  perform public.update_finance_lock_date(org, (now() at time zone 'Asia/Bangkok')::date);
  begin perform public.checkout_pos(org, gen_random_uuid(), buyer, lines, 0, 21400, 30000); failed := false; exception when others then failed := sqlerrm = 'Finance period is locked'; end;
  assert failed, 'Closed sale date refused';
  perform public.update_finance_lock_date(org, null);
  reset role;
  assert (select count(*) = before_count from public.invoices where org_id = org), 'Refusals roll back invoices';
  assert (select coalesce(sum(value),0)=1 from public.document_counters where org_id=org and kind like 'ABB-%'), 'Failed POS transaction must roll back branch allocation';
  assert (select count(*) = 1 from public.pos_checkout_requests where org_id = org and state='posted') and (select count(*) = 1 from public.pos_checkout_requests where org_id=org and state='pending'), 'Refusals roll back retry records; pending review remains separate';
  perform set_config('request.jwt.claims', jsonb_build_object('sub', member_id, 'aal', 'aal1', 'role', 'authenticated')::text, true);
  set local role authenticated;
  begin perform public.checkout_pos(org, gen_random_uuid(), buyer, lines, 0, 21400, 30000); failed := false; exception when others then failed := sqlerrm like 'Only owners and admins%'; end;
  assert failed, 'Member denied';
  reset role;
  perform set_config('request.jwt.claims', jsonb_build_object('sub', foreign_id, 'aal', 'aal1', 'role', 'authenticated')::text, true);
  set local role authenticated;
  begin perform public.checkout_pos(org, gen_random_uuid(), buyer, lines, 0, 21400, 30000); failed := false; exception when others then failed := sqlerrm like 'Only owners and admins%'; end;
  assert failed, 'Foreign actor denied';
  reset role;
  perform set_config('request.jwt.claims', jsonb_build_object('sub', owner_id, 'aal', 'aal1', 'role', 'authenticated')::text, true);
  set local role authenticated;
  result := public.checkout_pos(org, gen_random_uuid(), buyer, jsonb_build_array(jsonb_build_object('product_id', service_id, 'quantity', 1)), 0, 2000, 2000);
  assert result->>'number' like 'INV-%', 'Service without VAT uses operational invoice';
  reset role;
  assert not has_function_privilege('anon', 'public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text,text,text,text)', 'execute'), 'Anonymous checkout denied';
  assert not has_function_privilege('service_role', 'public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text,text,text,text)', 'execute'), 'Service role checkout denied';
  assert not exists(select 1 from pg_roles r where r.rolname in ('anon','authenticated','service_role') and
    (has_function_privilege(r.oid,'private.post_pos_checkout(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,text,uuid,text,text)'::regprocedure,'EXECUTE')
      or has_function_privilege(r.oid,'private.credit_pos_completion_base(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,text,uuid,text,text)'::regprocedure,'EXECUTE'))),'Neither private posting boundary is directly callable by API roles';

end $$;
select pass('POS checkout, stock, GL, rollback, replay and permissions');
select * from finish();
rollback;
