-- Extend the existing POS command; old posted request identities remain unchanged.
alter table public.clients add column member_code text check (member_code is null or member_code ~ '^[A-Z0-9][A-Z0-9-]{0,39}$');
create unique index clients_member_code on public.clients(org_id, member_code) where member_code is not null;
alter table public.org_settings
  add column pos_promptpay_kind text check (pos_promptpay_kind in ('taxId','phone')),
  add column pos_promptpay_proxy text,
  add column pos_promptpay_name text,
  add constraint pos_promptpay_config check (
    (pos_promptpay_kind is null and pos_promptpay_proxy is null and pos_promptpay_name is null)
    or (pos_promptpay_kind is not null and pos_promptpay_proxy is not null and pos_promptpay_name is not null
      and length(btrim(pos_promptpay_name)) between 1 and 100
      and ((pos_promptpay_kind = 'taxId' and pos_promptpay_proxy ~ '^[0-9]{13}$')
        or (pos_promptpay_kind = 'phone' and pos_promptpay_proxy ~ '^0[0-9]{9}$'))));
alter table public.pos_checkout_requests
  add column state text not null default 'posted' check (state in ('pending','posted','rejected')),
  add column reviewed_by uuid references auth.users(id),
  add column created_at timestamptz not null default now();
create index pos_checkout_requests_reviewer on public.pos_checkout_requests(reviewed_by);
create index pos_checkout_requests_pending on public.pos_checkout_requests(org_id, state, created_at, key);
alter table public.journal_entries add column source_stock_move_id uuid;
alter table public.journal_entries add foreign key(org_id, source_stock_move_id) references public.stock_moves(org_id, id) on delete cascade;
create unique index journal_entries_one_stock_move on public.journal_entries(org_id, source_stock_move_id);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
 ('clients','member_code','personal','unverified',true),
 ('org_settings','pos_promptpay_kind','internal','unverified',true),
 ('org_settings','pos_promptpay_proxy','personal','unverified',true),
 ('org_settings','pos_promptpay_name','personal','unverified',true),
 ('pos_checkout_requests','state','internal','unverified',true),
 ('pos_checkout_requests','reviewed_by','personal','unverified',true),
 ('pos_checkout_requests','created_at','internal','unverified',true),
 ('journal_entries','source_stock_move_id','internal','unverified',true);

create function public.configure_pos_promptpay(p_org_id uuid, p_kind text, p_proxy text, p_name text) returns void
language plpgsql security definer set search_path = '' as $$
begin
  perform private.assert_pos_access(p_org_id);
  if p_kind is not null and (p_kind not in ('taxId','phone') or p_proxy is null or p_name is null
    or length(btrim(p_name)) not between 1 and 100
    or (p_kind = 'taxId' and p_proxy !~ '^[0-9]{13}$') or (p_kind = 'phone' and p_proxy !~ '^0[0-9]{9}$')) then
    raise exception 'Invalid PromptPay recipient';
  end if;
  update public.org_settings set pos_promptpay_kind = p_kind, pos_promptpay_proxy = case when p_kind is null then null else p_proxy end,
    pos_promptpay_name = case when p_kind is null then null else btrim(p_name) end where org_id = p_org_id;
  if not found then raise exception 'Complete seller profile required'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'organization',p_org_id,'pos_promptpay_configured','Updated POS PromptPay recipient');
end;
$$;
revoke all on function public.configure_pos_promptpay(uuid,text,text,text) from public,anon,service_role;
grant execute on function public.configure_pos_promptpay(uuid,text,text,text) to authenticated;

create or replace function public.install_thai_sme_chart(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only staff may install the chart of accounts'; end if;
  insert into public.gl_accounts(org_id, code, name_th, name_en, kind)
  select p_org_id, v.code, v.name_th, v.name_en, v.kind
  from (values
    ('1210','สินทรัพย์ถาวร','Fixed assets','asset'),
    ('1290','ค่าเสื่อมราคาสะสม','Accumulated depreciation','asset'),
    ('4200','กำไรจากการจำหน่ายสินทรัพย์','Gain on asset disposal','income'),
    ('6200','ค่าเสื่อมราคา','Depreciation expense','expense'),
    ('6201','ขาดทุนจากการจำหน่ายสินทรัพย์','Loss on asset disposal','expense'),
    ('1110','เงินสด','Cash','asset'),
    ('1120','เงินฝากธนาคาร','Bank','asset'),
    ('1130','ลูกหนี้การค้า','Accounts receivable','asset'),
    ('1140','ภาษีซื้อ','VAT input','asset'),
    ('1150','ภาษีถูกหัก ณ ที่จ่าย','Withholding receivable','asset'),
    ('2110','เจ้าหนี้การค้า','Accounts payable','liability'),
    ('2120','เงินรับล่วงหน้า','Customer deposits','liability'),
    ('2130','ภาษีขาย','VAT output','liability'),
    ('2140','ภาษีหัก ณ ที่จ่ายค้างจ่าย','Withholding payable','liability'),
    ('3100','ทุน','Owner equity','equity'),
    ('4100','รายได้จากการขาย','Sales','income'),
    ('5100','ต้นทุนขาย','Cost of goods sold','expense'),
    ('6100','ค่าใช้จ่ายในการดำเนินงาน','Operating expense','expense')
  ) as v(code, name_th, name_en, kind)
  where not exists (select 1 from public.gl_accounts existing where existing.org_id = p_org_id and existing.code = v.code);
  insert into public.gl_accounts(org_id,code,name_th,name_en,kind,statement_line)
    values(p_org_id,'1160','สินค้าคงเหลือ','Inventory','asset','asset_other_current') on conflict do nothing;
end;
$$;
revoke all on function public.install_thai_sme_chart(uuid) from public, anon, service_role;
grant execute on function public.install_thai_sme_chart(uuid) to authenticated;

insert into public.gl_accounts(org_id,code,name_th,name_en,kind,statement_line)
  select org_id,'1160','สินค้าคงเหลือ','Inventory','asset','asset_other_current' from public.gl_accounts where code='5100' on conflict do nothing;

create function private.post_pos_stock(p_org_id uuid, p_move_id uuid) returns void
language plpgsql security definer set search_path = '' as $$
declare m public.stock_moves; entry_id uuid; today date := (now() at time zone 'Asia/Bangkok')::date;
begin
  select * into m from public.stock_moves where org_id=p_org_id and id=p_move_id and kind::text in ('delivery','customer_return');
  if not found or m.stock_value_satang = 0 then return; end if;
  -- Legacy POS deliveries have no COGS journal to reverse.
  if m.kind::text='customer_return' and not exists(select 1 from public.journal_entries
    where org_id=p_org_id and source_stock_move_id=m.return_of_move_id) then return; end if;
  perform private.assert_finance_date_open(p_org_id,today);
  if not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='1160' and kind='asset')
    or not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='5100' and kind='expense') then
    raise exception 'Configure inventory1160 and COGS5100 accounts before POS checkout';
  end if;
  insert into public.journal_entries(org_id,entry_date,memo,created_by,source_stock_move_id)
    values(p_org_id,today,case when m.kind::text='delivery' then 'POS cost of goods sold' else 'POS returned inventory' end,auth.uid(),m.id)
    on conflict(org_id,source_stock_move_id) where source_stock_move_id is not null do nothing returning id into entry_id;
  if entry_id is null then return; end if;
  insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
    values(p_org_id,entry_id,1,case when m.kind::text='delivery' then '5100' else '1160' end,m.stock_value_satang,0),
      (p_org_id,entry_id,2,case when m.kind::text='delivery' then '1160' else '5100' end,0,m.stock_value_satang);
end;
$$;
revoke all on function private.post_pos_stock(uuid,uuid) from public,anon,authenticated,service_role;

create function private.post_pos_stock_return() returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if new.kind::text='customer_return' and new.source_type='invoice' and exists(select 1 from public.pos_checkout_requests
    where org_id=new.org_id and result->>'invoiceId'=new.source_id::text) then
    perform private.post_pos_stock(new.org_id,new.id);
  end if;
  return new;
end;
$$;
revoke all on function private.post_pos_stock_return() from public,anon,authenticated,service_role;
create trigger post_pos_stock_return after insert on public.stock_moves for each row execute function private.post_pos_stock_return();

create function private.pos_checkout_total(p_org_id uuid,p_lines jsonb,p_discount bigint) returns bigint
language plpgsql security definer set search_path = '' as $$
declare profile public.org_settings; line jsonb; product public.products; tax_lines jsonb := '[]'; amount numeric; totals jsonb; reduction bigint;
begin
  if p_lines is null or jsonb_typeof(p_lines)<>'array' or jsonb_array_length(p_lines) not between 1 and 50
    or p_discount is null or p_discount not between 0 and 9007199254740991 then raise exception 'Invalid checkout'; end if;
  if (select count(*)<>count(distinct (e->>'product_id')::uuid) from jsonb_array_elements(p_lines) e) then raise exception 'Invalid checkout lines'; end if;
  select * into profile from public.org_settings where org_id=p_org_id for share;
  if not found then raise exception 'Complete seller profile required'; end if;
  for line in select value from jsonb_array_elements(p_lines) order by value->>'product_id' loop
    if jsonb_typeof(line)<>'object' or line->>'quantity' is null or line->>'product_id' is null
      or (line->>'quantity')::numeric not between 1 and 999 or (line->>'quantity')::numeric<>trunc((line->>'quantity')::numeric)
      or exists(select 1 from jsonb_object_keys(line) k where k not in ('product_id','quantity','discount_satang')) then raise exception 'Invalid checkout lines'; end if;
    select * into product from public.products where org_id=p_org_id and id=(line->>'product_id')::uuid and active for share;
    if not found then raise exception 'Active product unavailable'; end if;
    if line ? 'discount_satang' and (jsonb_typeof(line->'discount_satang')<>'number'
      or (line->>'discount_satang')::numeric<>trunc((line->>'discount_satang')::numeric)) then raise exception 'Invalid line discount'; end if;
    reduction := coalesce((line->>'discount_satang')::bigint,0);
    if reduction not between 0 and product.list_price_satang then raise exception 'Invalid line discount'; end if;
    amount := (line->>'quantity')::numeric * (product.list_price_satang-reduction);
    if amount>9007199254740991 then raise exception 'Unsafe subtotal'; end if;
    tax_lines := tax_lines || jsonb_build_array(jsonb_build_object('amount_satang',amount,'tax_rate_bps',case when profile.vat_registered then product.tax_rate_bps else 0 end));
  end loop;
  totals := private.document_tax_totals(tax_lines,p_discount,profile.prices_include_vat,0);
  if p_discount>(totals->>'subtotalSatang')::bigint then raise exception 'Discount exceeds subtotal'; end if;
  return (totals->>'totalSatang')::bigint;
end;
$$;
revoke all on function private.pos_checkout_total(uuid,jsonb,bigint) from public,anon,authenticated,service_role;

create function private.post_pos_checkout(
  p_org_id uuid,
  p_key uuid,
  p_client_id uuid,
  p_lines jsonb,
  p_discount_satang bigint,
  p_expected_total_satang bigint,
  p_cash_satang bigint,
  p_branch_code text, p_cashier uuid, p_method text, p_reference text
) returns jsonb language plpgsql security definer set search_path = '' as $$
declare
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
  clean_branch text := nullif(btrim(coalesce(p_branch_code, '')), '');
  receipt_result jsonb;
  movement record;
begin
  if not private.is_org_staff(p_org_id) or not (array['finance:access','inventory:access','products:access','clients:access'] <@ public.my_permissions(p_org_id)) then
    raise exception 'Only owners and admins with finance access may check out';
  end if;
  if clean_branch is not null and clean_branch !~ '^[0-9]{5}$' then
    raise exception 'Save a 5-digit branch code (00000 for head office) before issuing a tax invoice';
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
  perform 1 from public.clients where org_id = p_org_id and id = p_client_id for update;
  if not found then raise exception 'Customer unavailable'; end if;
  select * into profile from public.org_settings where org_id = p_org_id for share;
  if not found then raise exception 'Complete seller profile required'; end if;
  perform private.assert_finance_date_open(p_org_id, today);
  if (select count(*) from public.gl_accounts where org_id = p_org_id and code in ('1110','1130','4100','2130')) <> 4 then
    raise exception 'Configure the standard cash, receivable, sales and VAT accounts in Settings / Chart of accounts before checkout';
  end if;
  insert into public.invoices(id, org_id, client_id, number, branch_code, issue_date, due_date, prices_include_vat, discount_satang, notes)
    values(sale_id, p_org_id, p_client_id, 'DRAFT-' || sale_id, clean_branch, today, today, profile.prices_include_vat, 0, 'POS ' || p_method || ' sale');
  for line in select value from jsonb_array_elements(p_lines) order by value->>'product_id' loop
    select * into product from public.products where org_id = p_org_id and id = (line->>'product_id')::uuid and active for share;
    if not found then raise exception 'Active product unavailable'; end if;
    taxable := taxable or (profile.vat_registered and product.tax_rate_bps > 0);
    insert into public.invoice_items(org_id, invoice_id, product_id, description, quantity, unit, unit_price_satang, tax_rate_bps, position)
      values(p_org_id, sale_id, product.id, product.name, (line->>'quantity')::integer, product.unit,
        product.list_price_satang-coalesce((line->>'discount_satang')::bigint,0), case when profile.vat_registered then product.tax_rate_bps else 0 end, position);
    position := position + 1;
  end loop;
  update public.invoices set discount_satang = p_discount_satang where id = sale_id and org_id = p_org_id;
  select * into invoice from public.invoices where id = sale_id and org_id = p_org_id;
  if invoice.amount_satang is distinct from p_expected_total_satang then raise exception 'Prices or tax settings changed. Reload products and review the total.'; end if;
  if taxable then
    perform public.issue_tax_invoice(p_org_id, sale_id, invoice.version, gen_random_uuid(), 'ABB', clean_branch);
  else
    perform public.issue_invoice(p_org_id, sale_id, invoice.version, gen_random_uuid());
  end if;
  if exists(select 1 from public.invoice_stock_lines where org_id = p_org_id and invoice_id = invoice.id and is_stockable) then
    perform public.deliver_invoice(p_org_id, sale_id);
  end if;
  insert into public.payment_claims(org_id,client_id,invoice_id,amount_satang,reference,idempotency_key,source,submitted_by)
    values(p_org_id,p_client_id,sale_id,invoice.amount_satang,coalesce(p_reference,'POS cash sale'),gen_random_uuid(),'staff',p_cashier) returning id into claim_id;
  payment_id := public.review_payment_claim_with_evidence(p_org_id,claim_id,invoice.amount_satang,
    coalesce(p_reference,'POS cash received'),gen_random_uuid(),'verified',today,p_method::public.payment_method);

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
    values(p_org_id, today, 'POS ' || p_method || ' receipt', auth.uid(), payment_id) returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, 1, case when p_method='cash' then '1110' else '1120' end, invoice.amount_satang, 0),
      (p_org_id, entry_id, 2, '1130', 0, invoice.amount_satang);
  select jsonb_build_object('invoiceId', i.id, 'number', i.number, 'paymentId', payment_id,
    'totalSatang', i.amount_satang, 'cashSatang', p_cash_satang, 'changeSatang', p_cash_satang - i.amount_satang, 'method', p_method)
    || case when i.branch_code is not null then jsonb_build_object('branchCode', i.branch_code) else '{}'::jsonb end
    into receipt_result from public.invoices i where i.id = sale_id and i.org_id = p_org_id;
  for movement in select id from public.stock_moves where org_id=p_org_id and source_type='invoice' and source_id=sale_id and kind::text='delivery' loop
    perform private.post_pos_stock(p_org_id,movement.id);
  end loop;
  update public.pos_checkout_requests set state='posted', result = receipt_result where org_id = p_org_id and key = p_key;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'invoice', sale_id, 'pos_checked_out', 'Completed POS sale with stock and journal postings', receipt_result || jsonb_build_object('cashierId',p_cashier));
  return receipt_result;
end;
$$;
revoke all on function private.post_pos_checkout(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,text,uuid,text,text) from public,anon,authenticated,service_role;

create unique index pos_promptpay_reference on public.pos_checkout_requests(org_id,(request->>'reference'))
  where request->>'method'='promptpay' and state<>'rejected';

create function public.quote_pos_promptpay(p_org_id uuid,p_lines jsonb,p_discount_satang bigint,p_expected_total_satang bigint) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare profile public.org_settings; total bigint;
begin
  perform private.assert_pos_access(p_org_id);
  total := private.pos_checkout_total(p_org_id,p_lines,p_discount_satang);
  if total<=0 or total is distinct from p_expected_total_satang then raise exception 'Prices or tax settings changed. Reload products and review the total.'; end if;
  select * into profile from public.org_settings where org_id=p_org_id;
  if profile.pos_promptpay_kind is null then raise exception 'Configure the PromptPay recipient before checkout'; end if;
  return jsonb_build_object('kind',profile.pos_promptpay_kind,'proxy',profile.pos_promptpay_proxy,'name',profile.pos_promptpay_name,
    'payee',profile.pos_promptpay_kind || ':' || profile.pos_promptpay_proxy,'totalSatang',total);
end;
$$;
revoke all on function public.quote_pos_promptpay(uuid,jsonb,bigint,bigint) from public,anon,service_role;
grant execute on function public.quote_pos_promptpay(uuid,jsonb,bigint,bigint) to authenticated;

drop function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text);
create function public.checkout_pos(p_org_id uuid,p_key uuid,p_client_id uuid,p_lines jsonb,p_discount_satang bigint,
  p_expected_total_satang bigint,p_cash_satang bigint,p_shift_id uuid default null,p_branch_code text default null,
  p_method text default 'cash',p_reference text default null,p_payee text default null) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare command public.pos_checkout_requests; s public.pos_shifts; request jsonb; profile public.org_settings; total bigint; outcome jsonb;
begin
  perform private.assert_pos_access(p_org_id);
  if p_key is null or p_client_id is null or p_method is null or p_method not in ('cash','promptpay')
    or p_expected_total_satang is null or p_expected_total_satang not between 1 and 9007199254740991
    or p_cash_satang is null or p_cash_satang not between p_expected_total_satang and 9007199254740991
    or (p_branch_code is not null and p_branch_code !~ '^[0-9]{5}$')
    or (p_method='cash' and (p_reference is not null or p_payee is not null))
    or (p_method='promptpay' and (p_cash_satang<>p_expected_total_satang or p_reference is null or length(btrim(p_reference)) not between 3 and 100 or p_payee is null)) then
    raise exception 'Invalid checkout';
  end if;
  if p_shift_id is not null then
    select * into s from public.pos_shifts where org_id=p_org_id and id=p_shift_id and cashier_id=auth.uid() for update;
    if not found then raise exception 'Shift unavailable'; end if;
  end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org_id::text || ':' || p_key::text,0));
  request := jsonb_build_object('client',p_client_id,'lines',p_lines,'discount',p_discount_satang,'total',p_expected_total_satang,'cash',p_cash_satang)
    || case when p_branch_code is not null then jsonb_build_object('branch',p_branch_code) else '{}'::jsonb end
    || case when p_method='promptpay' then jsonb_build_object('method',p_method,'reference',upper(btrim(p_reference)),'payee',p_payee) else '{}'::jsonb end;
  select * into command from public.pos_checkout_requests where org_id=p_org_id and key=p_key for update;
  if found then
    if command.request<>request or command.actor_id<>auth.uid() or command.shift_id is distinct from p_shift_id then raise exception 'Idempotency conflict'; end if;
    if command.state='posted' then return command.result; end if;
    if command.state='rejected' then raise exception 'Checkout rejected by reviewer'; end if;
    return jsonb_build_object('pendingReview',true,'key',p_key,'totalSatang',p_expected_total_satang);
  end if;
  if p_shift_id is null then
    if exists(select 1 from public.pos_shifts where org_id=p_org_id and cashier_id=auth.uid() and closed_at is null) then raise exception 'Choose the active POS shift'; end if;
  elsif s.closed_at is not null then raise exception 'Shift is closed'; end if;
  perform 1 from public.clients where org_id=p_org_id and id=p_client_id for update;
  if not found then raise exception 'Customer unavailable'; end if;
  total := private.pos_checkout_total(p_org_id,p_lines,p_discount_satang);
  if total is distinct from p_expected_total_satang then raise exception 'Prices or tax settings changed. Reload products and review the total.'; end if;
  select * into profile from public.org_settings where org_id=p_org_id for share;
  if p_method='promptpay' and (profile.pos_promptpay_kind is null or p_payee is distinct from profile.pos_promptpay_kind || ':' || profile.pos_promptpay_proxy) then
    raise exception 'PromptPay recipient changed. Generate a new QR before confirming payment';
  end if;
  perform private.assert_finance_date_open(p_org_id,(now() at time zone 'Asia/Bangkok')::date);
  insert into public.pos_checkout_requests(org_id,key,actor_id,request,shift_id,state)
    values(p_org_id,p_key,auth.uid(),request,p_shift_id,'pending');
  if profile.require_different_payment_reviewer then
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,auth.uid(),'pos_checkout',p_key,'pos_review_requested','POS checkout awaits a different reviewer; no sale has been posted');
    return jsonb_build_object('pendingReview',true,'key',p_key,'totalSatang',p_expected_total_satang);
  end if;
  outcome := private.post_pos_checkout(p_org_id,p_key,p_client_id,p_lines,p_discount_satang,p_expected_total_satang,p_cash_satang,p_branch_code,auth.uid(),p_method,p_reference);
  if p_shift_id is not null then perform public.pos_shift_report(p_org_id,p_shift_id); end if;
  return outcome;
end;
$$;
revoke all on function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text,text,text,text) from public,anon,service_role;
grant execute on function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text,text,text,text) to authenticated;

create function public.list_pos_reviews(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
begin
  perform private.assert_pos_access(p_org_id);
  return coalesce((select jsonb_agg(to_jsonb(r) order by (r.state='pending') desc, case when r.state='pending' then r.created_at end, r.created_at desc,r.key) from
    (select c.key,c.state,c.created_at,c.actor_id=auth.uid() as own,c.request->>'method' as method,
      (c.request->>'total')::bigint as total_satang,b.name as customer,c.request->>'reference' as reference,c.result
      from public.pos_checkout_requests c left join public.clients b on b.org_id=c.org_id and b.id=(c.request->>'client')::uuid
      where c.org_id=p_org_id and (c.state='pending' or (c.reviewed_by is not null and c.actor_id=auth.uid()))
      order by (c.state='pending') desc, case when c.state='pending' then c.created_at end, c.created_at desc,c.key limit 100) r),'[]'::jsonb);
end;
$$;
revoke all on function public.list_pos_reviews(uuid) from public,anon,service_role;
grant execute on function public.list_pos_reviews(uuid) to authenticated;

create function public.review_pos_checkout(p_org_id uuid,p_key uuid,p_approve boolean) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare command public.pos_checkout_requests; s public.pos_shifts; request jsonb; original public.memberships; grants text[]; profile public.org_settings; total bigint; outcome jsonb;
begin
  perform private.assert_pos_access(p_org_id);
  if p_key is null or p_approve is null then raise exception 'Invalid POS review'; end if;
  select * into command from public.pos_checkout_requests where org_id=p_org_id and key=p_key;
  if not found then raise exception 'Checkout unavailable'; end if;
  if command.actor_id=auth.uid() then raise exception 'A different staff member must verify this reported receipt'; end if;
  if command.shift_id is not null then
    select * into s from public.pos_shifts where org_id=p_org_id and id=command.shift_id for update;
  end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org_id::text || ':' || p_key::text,0));
  select * into command from public.pos_checkout_requests where org_id=p_org_id and key=p_key for update;
  if command.state='posted' then
    if not p_approve then raise exception 'Checkout was already approved'; end if;
    return command.result;
  end if;
  if command.state='rejected' then
    if p_approve then raise exception 'Checkout was rejected'; end if;
    return jsonb_build_object('rejected',true,'key',p_key);
  end if;
  if not p_approve then
    update public.pos_checkout_requests set state='rejected',reviewed_by=auth.uid() where org_id=p_org_id and key=p_key;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,auth.uid(),'pos_checkout',p_key,'pos_review_rejected','Rejected POS checkout without posting a sale');
    return jsonb_build_object('rejected',true,'key',p_key);
  end if;
  select * into original from public.memberships where org_id=p_org_id and user_id=command.actor_id for share;
  select array_agg(distinct rp.permission_key) into grants from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key
    where ur.org_id=p_org_id and ur.user_id=command.actor_id;
  if original.user_id is null or original.deactivated_at is not null or original.role not in ('owner','admin')
    or not coalesce(array['finance:access','inventory:access','products:access','clients:access']<@grants,false) then
    raise exception 'Original cashier no longer has POS access';
  end if;
  if command.shift_id is not null and (s.id is null or s.cashier_id<>command.actor_id or s.closed_at is not null) then raise exception 'Shift is closed or unavailable'; end if;
  request := command.request;
  total := private.pos_checkout_total(p_org_id,request->'lines',(request->>'discount')::bigint);
  if total is distinct from (request->>'total')::bigint then raise exception 'Prices or tax settings changed. Reject this command and review a new sale.'; end if;
  select * into profile from public.org_settings where org_id=p_org_id for share;
  if request->>'method'='promptpay' and (profile.pos_promptpay_kind is null or request->>'payee' is distinct from profile.pos_promptpay_kind || ':' || profile.pos_promptpay_proxy) then
    raise exception 'PromptPay recipient changed. Reject this command and verify the payment';
  end if;
  update public.pos_checkout_requests set reviewed_by=auth.uid() where org_id=p_org_id and key=p_key;
  outcome := private.post_pos_checkout(p_org_id,p_key,(request->>'client')::uuid,request->'lines',(request->>'discount')::bigint,
    total,(request->>'cash')::bigint,request->>'branch',command.actor_id,coalesce(request->>'method','cash'),request->>'reference');
  if command.shift_id is not null then perform private.pos_shift_report(p_org_id,command.shift_id); end if;
  return outcome;
end;
$$;
revoke all on function public.review_pos_checkout(uuid,uuid,boolean) from public,anon,service_role;
grant execute on function public.review_pos_checkout(uuid,uuid,boolean) to authenticated;

create unique index pos_promptpay_refund_reference on public.pos_returns(org_id,upper(btrim(request->>'reference')))
  where result->>'method'='promptpay';

drop function public.return_pos_sale(uuid,uuid,uuid,jsonb,boolean,text,bigint);
create function public.return_pos_sale(p_org_id uuid, p_key uuid, p_invoice_id uuid, p_lines jsonb,
  p_restock boolean, p_reason text, p_expected_refund_satang bigint,p_reference text default null)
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
  request := jsonb_build_object('invoice', p_invoice_id, 'lines', p_lines, 'restock', p_restock, 'reason', btrim(p_reason), 'refund', p_expected_refund_satang) || case when p_reference is not null then jsonb_build_object('reference',btrim(p_reference)) else '{}'::jsonb end;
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
  if receipt.method::text not in ('cash','promptpay') then raise exception 'Unsupported POS refund method'; end if;
  if receipt.method::text='promptpay' and (p_reference is null or length(btrim(p_reference)) not between 3 and 100) then raise exception 'Confirm the bank refund and enter its reference'; end if;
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
  refund_id := public.refund_customer_credit(p_org_id, receipt.id, refund, coalesce(nullif(btrim(p_reference),''),'POS return ' || note.number), today, receipt.method, gen_random_uuid());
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
    values(p_org_id, today, 'POS refund ' || note.number, auth.uid(), refund_id) returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, 1, '1130', refund, 0), (p_org_id, entry_id, 2, case when receipt.method::text='cash' then '1110' else '1120' end, 0, refund);

  outcome := jsonb_build_object('invoiceId', p_invoice_id, 'creditNoteId', credit_id, 'number', note.number,
    'refundPaymentId', refund_id, 'refundSatang', refund, 'method', receipt.method, 'restockedQuantity', restocked);
  insert into public.pos_returns(org_id, key, actor_id, invoice_id, shift_id, request, result)
    values(p_org_id, p_key, auth.uid(), p_invoice_id, s.id, request, outcome);
  if s.id is not null then perform public.pos_shift_report(p_org_id, s.id); end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'invoice', p_invoice_id, 'pos_returned', 'Returned POS sale with credit note, refund and journal reversal', outcome);
  return outcome;
end;
$$;

revoke all on function public.return_pos_sale(uuid,uuid,uuid,jsonb,boolean,text,bigint,text) from public,anon,service_role;
grant execute on function public.return_pos_sale(uuid,uuid,uuid,jsonb,boolean,text,bigint,text) to authenticated;

create function private.pos_shift_report(p_org_id uuid, p_shift_id uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; sales numeric; cash_in numeric; cash_out numeric; refunds numeric; cash_sales numeric; cash_refunds numeric; expected numeric; sales_count bigint;
begin
  select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id for update;
  if not found then raise exception 'Shift unavailable'; end if;
  if s.closed_at is not null then return s.z_report; end if;
  select coalesce(sum((r.result->>'totalSatang')::numeric),0), count(*) into sales, sales_count
    from public.pos_checkout_requests r where r.org_id = p_org_id and r.shift_id = s.id and r.state='posted' and r.result is not null;
  select coalesce(sum((r.result->>'totalSatang')::numeric),0) into cash_sales from public.pos_checkout_requests r
    where r.org_id=p_org_id and r.shift_id=s.id and r.state='posted' and coalesce(r.result->>'method','cash')='cash';
  select coalesce(sum(m.amount_satang) filter(where m.kind = 'in'),0), coalesce(sum(m.amount_satang) filter(where m.kind = 'out'),0)
    into cash_in, cash_out from public.pos_cash_movements m where m.org_id = p_org_id and m.shift_id = s.id;
  select coalesce(sum((r.result->>'refundSatang')::numeric),0) into refunds
    from public.pos_returns r where r.org_id = p_org_id and r.shift_id = s.id;
  select coalesce(sum((r.result->>'refundSatang')::numeric),0) into cash_refunds
    from public.pos_returns r where r.org_id=p_org_id and r.shift_id=s.id and coalesce(r.result->>'method','cash')='cash';
  expected := s.opening_satang + cash_sales + cash_in - cash_out - cash_refunds;
  if greatest(sales, cash_in, cash_out, refunds, abs(expected)) > 9007199254740991 then raise exception 'Shift totals exceed safe money range'; end if;
  return jsonb_build_object('shiftId', s.id, 'register', s.register, 'openedAt', s.opened_at, 'closedAt', null,
    'kind', 'X', 'openingSatang', s.opening_satang, 'salesSatang', sales, 'salesCount', sales_count,
    'cashInSatang', cash_in, 'cashOutSatang', cash_out, 'refundsSatang', refunds, 'expectedSatang', expected, 'countedSatang', null, 'overShortSatang', null);
end;
$$;


revoke all on function private.pos_shift_report(uuid,uuid) from public,anon,authenticated,service_role;
create or replace function public.pos_shift_report(p_org_id uuid,p_shift_id uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
begin
  perform private.assert_pos_access(p_org_id);
  if not exists(select 1 from public.pos_shifts where org_id=p_org_id and id=p_shift_id and cashier_id=auth.uid()) then raise exception 'Shift unavailable'; end if;
  return private.pos_shift_report(p_org_id,p_shift_id);
end;
$$;

create or replace function public.close_pos_shift(p_org_id uuid, p_shift_id uuid, p_counted_satang bigint) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; report jsonb; difference numeric;
begin
  perform private.assert_pos_access(p_org_id);
  select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id and cashier_id = auth.uid() for update;
  if not found then raise exception 'Shift unavailable'; end if;
  if p_counted_satang is null or p_counted_satang not between 0 and 9007199254740991 then raise exception 'Invalid counted cash'; end if;
  if s.closed_at is not null then
    if (s.z_report->>'countedSatang')::bigint <> p_counted_satang then raise exception 'Shift is closed'; end if;
    return s.z_report;
  end if;
  if exists(select 1 from public.pos_checkout_requests where org_id=p_org_id and shift_id=s.id and state='pending') then raise exception 'Resolve pending POS reviews before closing the shift'; end if;
  report := public.pos_shift_report(p_org_id, s.id);
  difference := p_counted_satang - (report->>'expectedSatang')::numeric;
  if abs(difference) > 9007199254740991 then raise exception 'Shift totals exceed safe money range'; end if;
  report := report || jsonb_build_object('kind','Z','closedAt',now(),'countedSatang',p_counted_satang,'overShortSatang',difference);
  update public.pos_shifts set closed_at = now(), z_report = report where id = s.id;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'pos_shift', s.id, 'pos_shift_closed', 'Closed POS shift with drawer count', report);
  return report;
end;
$$;


create function public.pos_receipt_delivery(p_org_id uuid,p_invoice_id uuid) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare i public.invoices; snapshot jsonb; balance record; recipient text;
begin
  perform private.assert_pos_access(p_org_id);
  select v.* into i from public.invoices v join public.pos_checkout_requests r
    on r.org_id=v.org_id and r.result->>'invoiceId'=v.id::text and r.state='posted'
    join public.payments p on p.org_id=r.org_id and p.id=(r.result->>'paymentId')::uuid
      and p.verification_state='verified' and p.amount_satang>0
    where v.org_id=p_org_id and v.id=p_invoice_id;
  if not found or i.issued_snapshot_id is null then raise exception 'Verified POS receipt unavailable'; end if;
  select s.snapshot into snapshot from public.invoice_snapshots s where s.org_id=p_org_id and s.invoice_id=i.id and s.id=i.issued_snapshot_id;
  select paid_satang,credited_satang into balance from public.invoice_balances where org_id=p_org_id and invoice_id=i.id;
  select c.email into recipient from public.contacts c where c.org_id=p_org_id and c.client_id=i.client_id and nullif(btrim(c.email),'') is not null
    order by c.created_at,c.id limit 1;
  if snapshot is null or balance is null then raise exception 'Receipt evidence unavailable'; end if;
  return jsonb_build_object('snapshot',snapshot,'paidSatang',balance.paid_satang,'creditedSatang',balance.credited_satang,'recipient',recipient);
end;
$$;
revoke all on function public.pos_receipt_delivery(uuid,uuid) from public,anon,service_role;
grant execute on function public.pos_receipt_delivery(uuid,uuid) to authenticated;
