-- Retain historical numbers. New operational documents share the tax-series branch convention.
create function private.document_branch(p_org_id uuid, p_branch text default null, p_require_active boolean default true)
returns text language plpgsql security definer set search_path = '' as $$
declare branch text; configured text; active boolean;
begin
  select nullif(btrim(tax_invoice_template->>'branch_code'), '') into configured
    from public.org_settings where org_id = p_org_id for share;
  branch := coalesce(nullif(btrim(p_branch), ''), configured, '00000');
  if branch !~ '^[0-9]{5}$' then raise exception 'A 5-digit branch code is required'; end if;
  select b.active into active from public.org_branches b where b.org_id = p_org_id and b.branch_code = branch for share;
  if p_require_active then
    if active = false then raise exception 'Branch % is inactive', branch; end if;
    if active is null and branch is distinct from configured and branch <> '00000' then
      raise exception 'Branch % is not registered on the business profile', branch;
    end if;
  end if;
  return branch;
end;
$$;
revoke all on function private.document_branch(uuid,text,boolean) from public, anon, authenticated, service_role;

create function private.allocate_branch_document_number(p_org_id uuid, p_kind text, p_year integer, p_branch text default null, p_require_active boolean default true)
returns text language plpgsql security definer set search_path = '' as $$
declare branch text; counter bigint; num text; prefix text;
begin
  if p_kind is null or p_kind not in ('INV','TX','ABB','QUO','PO','EXP','CN','GRN','DO','WHT50','PAYRUN')
    or p_year is null or p_year not between 2000 and 9999 then raise exception 'Invalid document series'; end if;
  branch := private.document_branch(p_org_id,p_branch,p_require_active);
  prefix := case p_kind when 'WHT50' then 'WHT' when 'PAYRUN' then 'PAY' else p_kind end;
  loop
    insert into public.document_counters(org_id,kind,year,value) values(p_org_id,p_kind||'-'||branch,p_year,1)
      on conflict(org_id,kind,year) do update set value = document_counters.value + 1 returning value into counter;
    num := prefix||'-'||branch||'-'||p_year::text||'-'||lpad(counter::text,greatest(6,length(counter::text)),'0');
    exit when not exists(select 1 from public.invoices where org_id=p_org_id and number=num)
      and not exists(select 1 from public.invoice_snapshots where org_id=p_org_id and number=num)
      and not exists(select 1 from public.quotes where org_id=p_org_id and number=num)
      and not exists(select 1 from public.purchase_orders where org_id=p_org_id and number=num)
      and not exists(select 1 from public.expense_claims where org_id=p_org_id and number=num)
      and not exists(select 1 from public.credit_notes where org_id=p_org_id and number=num)
      and not exists(select 1 from public.stock_documents where org_id=p_org_id and number=num)
      and not exists(select 1 from public.purchase_withholdings where org_id=p_org_id and certificate_no=num)
      and not exists(select 1 from public.vendor_payment_runs where org_id=p_org_id and run_no=num);
  end loop;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'org_settings',p_org_id,'document_number_allocated','Allocated document number '||num,
      jsonb_build_object('kind',p_kind,'branchCode',branch,'number',num));
  return num;
exception when numeric_value_out_of_range then raise exception 'Document number counter exhausted';
end;
$$;
revoke all on function private.allocate_branch_document_number(uuid,text,integer,text,boolean) from public, anon, authenticated, service_role;

alter table public.quotes add column branch_code text generated always as
  (substring(number from '^[A-Z]+-([0-9]{5})-[0-9]{4}-[0-9]+$')) stored;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('quotes','branch_code','internal','unverified',true);

alter table public.purchase_orders add column branch_code text generated always as
  (substring(number from '^[A-Z]+-([0-9]{5})-[0-9]{4}-[0-9]+$')) stored;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('purchase_orders','branch_code','internal','unverified',true);

alter table public.expense_claims add column branch_code text generated always as
  (substring(number from '^[A-Z]+-([0-9]{5})-[0-9]{4}-[0-9]+$')) stored;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('expense_claims','branch_code','internal','unverified',true);

alter table public.credit_notes add column branch_code text generated always as
  (substring(number from '^[A-Z]+-([0-9]{5})-[0-9]{4}-[0-9]+$')) stored;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('credit_notes','branch_code','internal','unverified',true);

alter table public.stock_documents add column branch_code text generated always as
  (substring(number from '^[A-Z]+-([0-9]{5})-[0-9]{4}-[0-9]+$')) stored;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('stock_documents','branch_code','internal','unverified',true);

alter table public.purchase_withholdings add column branch_code text generated always as
  (substring(certificate_no from '^[A-Z]+-([0-9]{5})-[0-9]{4}-[0-9]+$')) stored;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('purchase_withholdings','branch_code','internal','unverified',true);

alter table public.vendor_payment_runs add column branch_code text generated always as
  (substring(run_no from '^[A-Z]+-([0-9]{5})-[0-9]{4}-[0-9]+$')) stored;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('vendor_payment_runs','branch_code','internal','unverified',true);

insert into public.document_counters(org_id,kind,year,value)
select dc.org_id, dc.kind||'-'||private.document_branch(dc.org_id,null,false), dc.year, dc.value
from public.document_counters dc where dc.kind in ('INV','QUO','PO','EXP','CN','GRN','DO','WHT50','PAYRUN')
on conflict(org_id,kind,year) do update set value=greatest(document_counters.value,excluded.value);
-- Old counters remain as upgrade evidence; no historical number or snapshot is rewritten.

create or replace function private.allocate_invoice_number(p_org_id uuid,p_year integer)
returns text language sql security definer set search_path = '' as $$
  select private.allocate_branch_document_number(p_org_id,'INV',p_year);
$$;

alter table public.org_branches add column abb_eligible boolean not null default false;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('org_branches','abb_eligible','internal','unverified',true);
create function public.set_branch_abb_eligibility(p_org_id uuid,p_branch_code text,p_eligible boolean)
returns void language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage company branches'; end if;
  if p_eligible is null then raise exception 'Confirm branch eligibility'; end if;
  update public.org_branches set abb_eligible=p_eligible,updated_at=now() where org_id=p_org_id and branch_code=p_branch_code;
  if not found then raise exception 'Registered branch required'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'org_settings',p_org_id,'branch_abb_eligibility','Changed abbreviated invoice eligibility',
      jsonb_build_object('branchCode',p_branch_code,'eligible',p_eligible));
end;
$$;
revoke all on function public.set_branch_abb_eligibility(uuid,text,boolean) from public,anon,service_role;
grant execute on function public.set_branch_abb_eligibility(uuid,text,boolean) to authenticated;

CREATE OR REPLACE FUNCTION private.issue_invoice_document(p_org_id uuid, p_invoice_id uuid, p_expected_version integer, p_key uuid)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  i public.invoices;
  profile public.org_settings;
  branch_row public.org_branches;
  buyer public.clients;
  cmd public.invoice_issue_requests;
  target uuid;
  lines jsonb;
  subtotal numeric;
  totals jsonb;
  yr integer;
  num text;
  doc jsonb;
  today date := (now() at time zone 'Asia/Bangkok')::date;
  doc_type text := nullif(current_setting('bbn.tax_doc_type', true), '');
  req_branch text := nullif(btrim(current_setting('bbn.tax_branch_code', true)), '');
  counter bigint;
  branch text;
  template_branch text;
  seller_branch_label text;
  seller_address text;
  pos_reg_no text;
  buyer_json jsonb;
  tax_json jsonb;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only staff may issue invoices';
  end if;
  if p_key is null or p_expected_version is null or p_expected_version < 1 then
    raise exception 'Invalid issue command';
  end if;
  if doc_type is not null and doc_type not in ('TX', 'ABB') then
    raise exception 'Invalid tax invoice type';
  end if;
  if req_branch is not null and req_branch !~ '^[0-9]{5}$' then
    raise exception 'Save a 5-digit branch code (00000 for head office) before issuing a tax invoice';
  end if;

  select * into i from public.invoices where org_id = p_org_id and id = p_invoice_id for no key update;
  if not found then
    raise exception 'Invoice unavailable';
  end if;

  insert into public.invoice_issue_requests(org_id, key, invoice_id, source_version)
    values (p_org_id, p_key, i.id, p_expected_version)
    on conflict do nothing;
  select * into cmd from public.invoice_issue_requests where org_id = p_org_id and key = p_key for update;
  if cmd.invoice_id <> i.id or cmd.source_version <> p_expected_version then
    raise exception 'Idempotency conflict';
  end if;
  if cmd.snapshot_id is not null then
    return cmd.snapshot_id;
  end if;
  if i.issued_snapshot_id is not null then
    if (select source_version from public.invoice_snapshots where org_id = p_org_id and id = i.issued_snapshot_id) <> p_expected_version then
      raise exception 'Stale invoice version';
    end if;
    update public.invoice_issue_requests set snapshot_id = i.issued_snapshot_id where org_id = p_org_id and key = p_key;
    return i.issued_snapshot_id;
  end if;
  if i.status <> 'draft' or i.version <> p_expected_version then
    raise exception 'Draft at expected version required';
  end if;

  select * into profile from public.org_settings where org_id = p_org_id for share;
  if not found
    or profile.legal_name is null or length(btrim(profile.legal_name)) not between 1 and 200
    or profile.business_address is null or length(btrim(profile.business_address)) not between 1 and 1000
    or (profile.vat_registered and profile.tax_id is null) then
    raise exception 'Complete seller profile required';
  end if;

  perform private.assert_finance_date_open(p_org_id, today);

  if not profile.vat_registered and exists(
    select 1 from public.invoice_items where org_id = p_org_id and invoice_id = i.id and tax_rate_bps > 0
  ) then
    raise exception 'VAT registration required for taxable lines';
  end if;

  select * into buyer from public.clients where org_id = p_org_id and id = i.client_id for share;
  if not found or length(btrim(buyer.name)) < 1 then
    raise exception 'Buyer required';
  end if;

  seller_branch_label := profile.branch_label;
  seller_address := profile.business_address;
  pos_reg_no := null;
  buyer_json := jsonb_build_object(
    'id', buyer.id,
    'name', buyer.name,
    'address', buyer.billing_address,
    'taxId', buyer.tax_id,
    'branchLabel', buyer.branch_label
  ) || case when buyer.branch_code is not null then jsonb_build_object('branchCode', buyer.branch_code) else '{}'::jsonb end;

  if doc_type is not null then
    if not profile.vat_registered or profile.tax_id is null or profile.tax_id !~ '^[0-9]{13}$' then
      raise exception 'VAT registration and a 13-digit seller tax ID required for a tax invoice';
    end if;
  end if;

    template_branch := nullif(btrim(profile.tax_invoice_template->>'branch_code'), '');
    branch := coalesce(req_branch, i.branch_code, (select q.branch_code from public.quotes q where q.org_id=p_org_id and q.id=i.source_quote_id), template_branch, case when doc_type is null then '00000' end);
    if branch is null or branch !~ '^[0-9]{5}$' then
      raise exception 'Save a 5-digit branch code (00000 for head office) before issuing a tax invoice';
    end if;

    select * into branch_row from public.org_branches
      where org_id = p_org_id and branch_code = branch
      for share;
    if found then
      if not branch_row.active then
        raise exception 'Branch % is inactive', branch;
      end if;
      seller_branch_label := branch_row.name;
      seller_address := coalesce(nullif(btrim(branch_row.address), ''), profile.business_address);
      pos_reg_no := nullif(btrim(branch_row.pos_registration_no), '');
    else
      if branch is distinct from template_branch and not (doc_type is null and branch='00000') then
        raise exception 'Branch % is not registered on the business profile', branch;
      end if;
      seller_branch_label := coalesce(
        nullif(btrim(profile.branch_label), ''),
        case when branch = '00000' then 'สำนักงานใหญ่' else 'สาขาที่ ' || branch end
      );
    end if;

  if doc_type is not null then


    if not exists(
      select 1 from public.invoice_items where org_id = p_org_id and invoice_id = i.id and tax_rate_bps > 0
    ) then
      raise exception 'A tax invoice needs at least one VAT line';
    end if;

    if doc_type = 'TX' then
      if buyer.billing_address is null or length(btrim(buyer.billing_address)) < 1 then
        raise exception 'Buyer address required for a full tax invoice';
      end if;
      if buyer.tax_id is not null and buyer.tax_id !~ '^[0-9]{13}$' then
        raise exception 'Buyer tax ID must be 13 digits';
      end if;
      if buyer.branch_code is not null and buyer.branch_code !~ '^[0-9]{5}$' then
        raise exception 'Buyer branch code must be 5 digits';
      end if;
    else
      if not i.prices_include_vat then
        raise exception 'ABB requires VAT-inclusive prices';
      end if;
      if not coalesce(branch_row.abb_eligible,false) then
        raise exception 'Confirm branch eligibility for abbreviated tax invoices before issuing ABB';
      end if;
      buyer_json := jsonb_build_object(
        'id', buyer.id,
        'name', buyer.name,
        'address', null,
        'taxId', null,
        'branchLabel', null,
        'branchCode', null
      );
    end if;
  end if;

  if exists(
    select 1 from public.invoice_items
    where org_id = p_org_id and invoice_id = i.id
      and (description is null or length(btrim(description)) < 1 or quantity <= 0)
  ) then
    raise exception 'Valid complete priced lines required';
  end if;

  select coalesce(sum(amount_satang), 0),
         jsonb_agg(
           jsonb_build_object(
             'description', description,
             'quantity', quantity,
             'unit', unit,
             'unitPriceSatang', unit_price_satang,
             'amountSatang', amount_satang,
             'position', position,
             'taxRateBps', tax_rate_bps
           ) order by position, id
         )
    into subtotal, lines
    from public.invoice_items
    where org_id = p_org_id and invoice_id = i.id;

  select private.document_tax_totals(
           jsonb_agg(jsonb_build_object('amount_satang', amount_satang, 'tax_rate_bps', tax_rate_bps)),
           i.discount_satang,
           i.prices_include_vat,
           i.wht_rate_bps
         )
    into totals
    from public.invoice_items
    where org_id = p_org_id and invoice_id = i.id;

  if lines is null
    or subtotal > 9007199254740991
    or i.discount_satang > subtotal
    or i.amount_satang <= 0
    or i.amount_satang <> (totals->>'amountDueSatang')::bigint then
    raise exception 'Valid complete priced lines required';
  end if;

  i.issue_date := today;
  yr := extract(year from today);
  num := private.allocate_branch_document_number(p_org_id,coalesce(doc_type,'INV'),yr,branch);

  doc := jsonb_build_object(
    'version', 1,
    'kind', 'operational_invoice',
    'seller', jsonb_build_object(
      'legalName', profile.legal_name,
      'address', seller_address,
      'taxId', profile.tax_id,
      'taxStatus', profile.tax_status,
      'vatRegistered', profile.vat_registered,
      'branchCode', branch,
      'branchLabel', seller_branch_label
    ),
    'buyer', buyer_json,
    'document', jsonb_build_object(
      'number', num,
      'issueDate', i.issue_date,
      'dueDate', i.due_date,
      'notes', i.notes,
      'subtotalSatang', subtotal,
      'discountSatang', i.discount_satang,
      'totalSatang', i.total_satang,
      'vatSatang', i.vat_satang,
      'whtSatang', i.wht_satang,
      'whtRateBps', i.wht_rate_bps,
      'amountDueSatang', i.amount_satang,
      'pricesIncludeVat', i.prices_include_vat,
      'vatByRate', i.tax_breakdown
    ),
    'lines', lines
  );

  if doc_type is not null then
    tax_json := jsonb_build_object(
      'docType', doc_type,
      'branchCode', branch,
      'copyLabel', coalesce(nullif(btrim(profile.tax_invoice_template->>'copy_label'), ''), 'ต้นฉบับ')
    ) || case when pos_reg_no is not null then jsonb_build_object('posRegistrationNo', pos_reg_no) else '{}'::jsonb end;
    doc := doc || jsonb_build_object('taxInvoice', tax_json);
  end if;

  insert into public.invoice_snapshots(org_id, invoice_id, source_version, number, snapshot, issued_by)
    values (p_org_id, i.id, i.version, num, doc, auth.uid())
    returning id into target;

  update public.invoices
    set number = num,
        branch_code = coalesce(branch, i.branch_code),
        issue_date = today,
        status = 'sent',
        issued_snapshot_id = target
    where org_id = p_org_id and id = i.id;

  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      auth.uid(),
      'invoice',
      i.id,
      'invoice_issued',
      case when doc_type is null then 'Issued frozen operational invoice' else 'Issued frozen tax invoice (' || doc_type || '); not an e-Tax Invoice' end,
      jsonb_build_object('snapshotId', target, 'sourceVersion', i.version, 'number', num)
        || case when doc_type is null then '{}'::jsonb else jsonb_build_object('docType', doc_type, 'branchCode', branch) end
    );

  update public.invoice_issue_requests set snapshot_id = target where org_id = p_org_id and key = p_key;
  return target;
end;
$function$;

CREATE OR REPLACE FUNCTION public.create_purchase_order(p_org_id uuid, p_vendor_id uuid, p_order_date date, p_expected_date date DEFAULT NULL::date, p_notes text DEFAULT NULL::text)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare result uuid; counter bigint; num text; yr integer;
begin
  if not private.is_org_staff(p_org_id) and not (coalesce(auth.role(),'')='service_role' and exists(select 1 from public.org_settings where org_id=p_org_id and scheduled_replenishment_enabled)) then raise exception 'Only owners and admins may manage purchases';end if;
  if not exists(select 1 from public.vendors where org_id=p_org_id and id=p_vendor_id and active) then raise exception 'Active workspace vendor required';end if;
  yr:=extract(year from p_order_date);
  loop
    num := private.allocate_branch_document_number(p_org_id,'PO',yr,null,true);
    exit when not exists(select 1 from public.purchase_orders where org_id=p_org_id and number=num);
  end loop;
  insert into public.purchase_orders(org_id,number,vendor_id,order_date,expected_date,notes,created_by)
    values(p_org_id,num,p_vendor_id,p_order_date,p_expected_date,p_notes,auth.uid()) returning id into result;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'purchase_order',result,'created','Created purchase order '||num);
  return result;
end;
$function$;

CREATE OR REPLACE FUNCTION public.create_expense_claim(p_org_id uuid, p_title text)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare result uuid; counter bigint; num text; yr integer:=extract(year from (now() at time zone 'Asia/Bangkok'));
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required';end if;
  loop
    num := private.allocate_branch_document_number(p_org_id,'EXP',yr,null,true);
    exit when not exists(select 1 from public.expense_claims where org_id=p_org_id and number=num);
  end loop;
  insert into public.expense_claims(org_id,number,employee,title) values(p_org_id,num,auth.uid(),btrim(p_title)) returning id into result;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'expense_claim',result,'created','Created expense claim '||num);
  return result;
end;
$function$;

CREATE OR REPLACE FUNCTION public.issue_credit_note(p_org_id uuid, p_invoice_id uuid, p_lines jsonb, p_reason text, p_key uuid)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare i public.invoices;l public.invoice_items;line_input jsonb;raw numeric;used numeric;qty numeric;used_qty numeric;used_qty_raw numeric;chosen jsonb:='[]';lines jsonb:='[]';
  source uuid;legacy boolean;limit_raw numeric;
  cmd public.payment_command_results;req jsonb;target uuid;totals jsonb;original jsonb;counter bigint;num text;today date:=(now() at time zone 'Asia/Bangkok')::date;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only staff may issue credit notes';end if;
  if p_key is null or p_reason is null or length(btrim(p_reason)) not between 3 and 1000
    or p_lines is null or jsonb_typeof(p_lines)<>'array' or jsonb_array_length(p_lines)=0 then raise exception 'Invalid credit note';end if;
  select source_quote_id into source from public.invoices where org_id=p_org_id and id=p_invoice_id;
  if source is not null then perform 1 from public.quotes where org_id=p_org_id and id=source for no key update;end if;
  perform private.lock_finance_customer(p_org_id,p_invoice_id);
  select * into i from public.invoices where org_id=p_org_id and id=p_invoice_id for update;
  if not found then raise exception 'Invoice unavailable';end if;
  req:=jsonb_build_object('operation','credit_note','invoice',i.id,'lines',p_lines,'reason',btrim(p_reason));
  insert into public.payment_command_results(org_id,key,request) values(p_org_id,p_key,req) on conflict do nothing;
  select * into cmd from public.payment_command_results where org_id=p_org_id and key=p_key for update;
  if cmd.request<>req then raise exception 'Idempotency conflict';end if;
  if cmd.result is not null then return cmd.result;end if;
  if i.issued_snapshot_id is null or i.status in ('draft','cancelled') then raise exception 'Issued invoice required';end if;
  if i.quote_invoice_kind='deposit' and exists(select 1 from public.invoices where org_id=p_org_id and source_quote_id=i.source_quote_id and quote_invoice_kind='lines' and status<>'cancelled' and issued_snapshot_id is null and quote_deposit_deduction_satang>0) then raise exception 'Deposit is reserved by a final invoice; cancel the final draft or correct the final invoice';end if;
  perform private.assert_finance_date_open(p_org_id,today);
  if private.invoice_pending_satang(p_org_id,i.id)>0 then raise exception 'Resolve pending payment claims before crediting';end if;
  select snapshot->>'kind'='legacy_operational_invoice' into legacy from public.invoice_snapshots where org_id=p_org_id and id=i.issued_snapshot_id;
  if exists(select 1 from jsonb_array_elements(p_lines) e group by e->>'invoice_item_id' having count(*)>1) then raise exception 'Duplicate credit line';end if;
  for line_input in select value from jsonb_array_elements(p_lines) loop
    if legacy and not (line_input ? 'invoice_item_id') and not exists(select 1 from public.invoice_items where org_id=p_org_id and invoice_id=i.id) then
      if jsonb_array_length(p_lines)<>1 or not (line_input ? 'amount_satang') or line_input ? 'quantity' then raise exception 'Legacy amount correction required';end if;
      raw:=(line_input->>'amount_satang')::numeric;
      select coalesce(sum(c.raw_satang),0) into used from public.credit_note_lines c join public.credit_notes n on n.org_id=c.org_id and n.id=c.credit_note_id where n.org_id=p_org_id and n.invoice_id=i.id;
      if raw is null or raw<>trunc(raw) or raw<=0 or raw>i.amount_satang-used then raise exception 'Credit exceeds remaining line amount';end if;
      chosen:=chosen||jsonb_build_array(jsonb_build_object('invoice_item_id',null,'raw_satang',raw));
      continue;
    end if;
    select * into l from public.invoice_items where org_id=p_org_id and invoice_id=i.id and id=(line_input->>'invoice_item_id')::uuid;
    if not found or (line_input ? 'quantity')=(line_input ? 'amount_satang') then raise exception 'Specify source line and either quantity or amount';end if;
    select coalesce(sum(raw_satang),0),coalesce(sum(quantity),0),coalesce(sum(raw_satang) filter(where quantity is not null),0)
      into used,used_qty,used_qty_raw from public.credit_note_lines where org_id=p_org_id and invoice_item_id=l.id;
    if line_input ? 'quantity' then
      qty:=(line_input->>'quantity')::numeric;
      if qty is null or qty<=0 or qty<>round(qty,3) or qty>l.quantity-used_qty then raise exception 'Invalid credit quantity';end if;
      -- Subtract actual prior quantity credits to absorb pre-migration rounding drift too.
      raw:=round((used_qty+qty)*l.unit_price_satang)-used_qty_raw;
    else raw:=(line_input->>'amount_satang')::numeric;qty:=1;end if;
    if raw is null or raw<>trunc(raw) or raw<=0 or raw>l.amount_satang-used then raise exception 'Credit exceeds remaining line amount';end if;
    chosen:=chosen||jsonb_build_array(jsonb_build_object('invoice_item_id',l.id,'raw_satang',raw,'quantity',case when line_input ? 'quantity' then qty else null end));
    lines:=lines||jsonb_build_array(jsonb_build_object('description',l.description,'quantity',qty,'unit',l.unit,'unitPriceSatang',case when line_input ? 'quantity' then l.unit_price_satang else raw end,'amountSatang',raw,'taxRateBps',l.tax_rate_bps));
  end loop;
  totals:=private.credit_note_totals(p_org_id,i.id,chosen);
  if legacy then
    lines:=jsonb_build_array(jsonb_build_object('description','Historical invoice amount correction','quantity',1,'unit',null,'unitPriceSatang',totals->'amountDueSatang','amountSatang',totals->'amountDueSatang','taxRateBps',0));
  end if;
  if (totals->>'amountDueSatang')::numeric<0 or (totals->>'amountDueSatang')::numeric>i.amount_satang-coalesce((select sum(amount_satang) from public.credit_notes where org_id=p_org_id and invoice_id=i.id),0) then raise exception 'Credit exceeds original invoice';end if;
  select snapshot into original from public.invoice_snapshots where org_id=p_org_id and id=i.issued_snapshot_id;
  num := private.allocate_branch_document_number(p_org_id,'CN',extract(year from today)::integer,i.branch_code,false);
  insert into public.credit_notes(org_id,invoice_id,number,issue_date,reason,amount_satang,snapshot,issued_by)
    values(p_org_id,i.id,num,today,btrim(p_reason),(totals->>'amountDueSatang')::bigint,
      jsonb_build_object('version',1,'kind','credit_note','seller',original->'seller','buyer',original->'buyer','originalNumber',i.number,'originalInvoiceId',i.id,
      'document',totals||jsonb_build_object('number',num,'issueDate',today,'reason',btrim(p_reason),'pricesIncludeVat',i.prices_include_vat,'whtRateBps',i.wht_rate_bps),'lines',lines),auth.uid()) returning id into target;
  insert into public.credit_note_lines(org_id,credit_note_id,invoice_item_id,raw_satang,quantity)
    select p_org_id,target,(e->>'invoice_item_id')::uuid,(e->>'raw_satang')::bigint,(e->>'quantity')::numeric from jsonb_array_elements(chosen) e;
  perform private.release_credited_allocations(p_org_id,i.id);
  perform private.refresh_invoice_status(p_org_id,i.id);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta) values(p_org_id,auth.uid(),'invoice',i.id,'credit_note_issued','Issued linked credit note',jsonb_build_object('creditNoteId',target,'number',num,'reason',btrim(p_reason),'amountSatang',totals->'amountDueSatang'));
  update public.payment_command_results set result=target where org_id=p_org_id and key=p_key;
  return target;
end;
$function$;

CREATE OR REPLACE FUNCTION public.record_purchase_withholding(p_org_id uuid, p_cost_id uuid, p_paid_on date, p_form text, p_income_type text, p_rate_bps integer)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare c public.costs;base bigint;wht bigint;yr integer;counter bigint;num text;target uuid;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may record withholding';end if;
  -- Same lock order as record_support_export (organization row first), so the two cannot deadlock.
  perform 1 from public.organizations where id=p_org_id for no key update;
  if p_form is null or p_form not in ('pnd3','pnd53') then raise exception 'Choose ภ.ง.ด.3 or ภ.ง.ด.53';end if;
  if p_rate_bps is null or p_rate_bps not in (100,200,300,500) then raise exception 'Invalid withholding rate';end if;
  if p_income_type is null or p_income_type not in ('service_40_8','professional_40_6','contract_40_7','rent_40_5','royalty_40_3','other') then raise exception 'Invalid income type';end if;
  select * into c from public.costs where org_id=p_org_id and id=p_cost_id for share;
  if not found then raise exception 'Cost unavailable';end if;
  if c.amount_satang<=0 then raise exception 'Withholding applies to a positive payment, not a credit';end if;
  perform private.assert_finance_date_open(p_org_id,p_paid_on);
  -- Base is the payment before input VAT. Half-up on the satang, same rule as sales invoices.
  base:=c.amount_satang-c.input_vat_satang;
  if base<=0 then raise exception 'Nothing to withhold on';end if;
  wht:=div(2*base*p_rate_bps+10000,20000);
  if wht<=0 then raise exception 'Withholding rounds to zero';end if;
  yr:=extract(year from p_paid_on);
  num := private.allocate_branch_document_number(p_org_id,'WHT50',yr,(select branch_code from public.purchase_orders where org_id=p_org_id and id=c.purchase_order_id),true);
  counter := split_part(num,'-',4)::bigint;
  insert into public.purchase_withholdings(org_id,cost_id,paid_on,form,income_type,rate_bps,base_satang,wht_satang,certificate_year,certificate_seq,certificate_no,created_by)
    values(p_org_id,p_cost_id,p_paid_on,p_form,p_income_type,p_rate_bps,base,wht,yr,counter,num,auth.uid()) returning id into target;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'cost',p_cost_id,'purchase_withholding_recorded','Recorded purchase withholding '||num||'; working copy, not a filed 50 ทวิ',
      jsonb_build_object('withholdingId',target,'certificateNo',num,'form',p_form,'rateBps',p_rate_bps,'whtSatang',wht));
  return target;
end;
$function$;

CREATE OR REPLACE FUNCTION public.run_vendor_payment(p_org_id uuid, p_request_key uuid, p_paid_on date, p_items jsonb)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  existing uuid; ids uuid[]; item record; c public.costs; w public.purchase_withholdings; v public.vendors;
  wid uuid; wht bigint; gross bigint := 0; withheld bigint := 0; paid jsonb := '[]'; n integer := 0;
  yr integer; counter bigint; num text; run uuid;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may pay vendor bills'; end if;
  if p_request_key is null then raise exception 'Request key required'; end if;
  -- Organization row first: the same lock order as record_purchase_withholding, and it makes
  -- two runs in one workspace wait for each other.
  perform 1 from public.organizations where id = p_org_id for no key update;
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
  num := private.allocate_branch_document_number(p_org_id,'PAYRUN',yr,null,true);
  counter := split_part(num,'-',4)::bigint;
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
$function$;

CREATE OR REPLACE FUNCTION private.create_stock_document(p_org_id uuid, p_kind text, p_date date, p_warehouse_id uuid, p_parent_id uuid)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare counter bigint; prefix text; result uuid; branch text; num text;
begin
 if p_date is null or not isfinite(p_date) then raise exception 'Valid stock document date required';end if;
 prefix:=case when p_kind='receipt' then 'GRN' when p_kind='delivery' then 'DO' end;
 if prefix is null then raise exception 'Invalid stock document kind';end if;
 if p_kind='delivery' then
   select branch_code into branch from public.invoices where org_id=p_org_id and id=p_parent_id;
 else
   select branch_code into branch from public.purchase_orders where org_id=p_org_id and id=p_parent_id;
 end if;
 num := private.allocate_branch_document_number(p_org_id,prefix,extract(year from p_date)::int,branch,false);
 insert into public.stock_documents(org_id,kind,number,document_date,warehouse_id,purchase_order_id,invoice_id,created_by)
 values(p_org_id,p_kind,num,p_date,p_warehouse_id,
 case when p_kind='receipt' then p_parent_id end,case when p_kind='delivery' then p_parent_id end,auth.uid()) returning id into result;
 return result;
end;
$function$;

-- Quote reservation returns a draft token; the insert allocates atomically, so abandoned forms consume no number.
create or replace function public.reserve_document_number(p_org_id uuid,p_kind text,p_year integer)
returns text language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_member(p_org_id) then raise exception 'Organization membership required'; end if;
  if p_kind is distinct from 'quote' or p_year is null or p_year not between 2000 and 9999 then raise exception 'Invalid quote counter'; end if;
  return 'DRAFT-QUO-'||p_year::text||'-'||gen_random_uuid()::text;
end;
$$;
create function private.number_quote_on_insert()
returns trigger language plpgsql security definer set search_path = '' as $$
declare yr integer;
begin
  if new.number is null or btrim(new.number)='' or new.number ~ '^DRAFT-QUO-[0-9]{4}-' then
    yr := case when new.number ~ '^DRAFT-QUO-[0-9]{4}-' then split_part(new.number,'-',3)::integer
      else extract(year from coalesce(new.issue_date,(now() at time zone 'Asia/Bangkok')::date))::integer end;
    new.number := private.allocate_branch_document_number(new.org_id,'QUO',yr);
  end if;
  return new;
end;
$$;
revoke all on function private.number_quote_on_insert() from public,anon,authenticated,service_role;
create trigger number_quote_on_insert before insert on public.quotes for each row execute function private.number_quote_on_insert();

create function public.issue_invoice(p_org_id uuid,p_invoice_id uuid,p_expected_version integer,p_key uuid,p_branch_code text,p_credit_override_reason text)
returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; clean_branch text:=nullif(btrim(p_branch_code),''); doc jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only staff may issue invoices'; end if;
  if clean_branch is not null and clean_branch !~ '^[0-9]{5}$' then raise exception 'A 5-digit branch code is required'; end if;
  perform set_config('bbn.tax_branch_code',coalesce(clean_branch,''),true);
  target:=public.issue_invoice(p_org_id,p_invoice_id,p_expected_version,p_key,p_credit_override_reason);
  perform set_config('bbn.tax_branch_code','',true);
  select snapshot into doc from public.invoice_snapshots where org_id=p_org_id and id=target;
  if doc ? 'taxInvoice' or (clean_branch is not null and doc->'seller'->>'branchCode' is distinct from clean_branch) then
    raise exception 'Idempotency conflict';
  end if;
  return target;
end;
$$;
revoke all on function public.issue_invoice(uuid,uuid,integer,uuid,text,text) from public,anon,service_role;
grant execute on function public.issue_invoice(uuid,uuid,integer,uuid,text,text) to authenticated;
