begin;

alter table public.org_settings add column bill_price_tolerance_bps integer not null default 100 check(bill_price_tolerance_bps between 0 and 10000);
update public.org_settings set bill_price_tolerance_bps=bill_variance_tolerance_bps;
comment on column public.org_settings.bill_variance_tolerance_bps is 'Quantity variance tolerance in basis points; price uses bill_price_tolerance_bps.';
grant insert(bill_price_tolerance_bps),update(bill_price_tolerance_bps) on public.org_settings to authenticated;

alter table public.vendor_bill_matches
  add column price_tolerance_bps integer not null default 100 check(price_tolerance_bps between 0 and 10000),
  add column receipt_evidence_status text not null default 'legacy' check(receipt_evidence_status in ('legacy','allocated','reconciled'));
update public.vendor_bill_matches set price_tolerance_bps=tolerance_bps;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
 ('org_settings','bill_price_tolerance_bps','internal','unverified',true),
 ('vendor_bill_matches','price_tolerance_bps','internal','unverified',true),
 ('vendor_bill_matches','receipt_evidence_status','internal','unverified',true);

create or replace function private.snapshot_three_way_match()
returns trigger language plpgsql set search_path='' as $$
declare line jsonb; item public.purchase_order_items; receipt record; snapshot jsonb:='[]'; allocations jsonb;
  previous_expected numeric; skip_returns numeric; remaining numeric; take numeric;
begin
  if new.kind<>'bill' then return new;end if;
  new.match_status:=case
    when jsonb_array_length(new.variances)>0 then 'variance'
    when exists(select 1 from public.purchase_order_items where org_id=new.org_id and purchase_order_id=new.purchase_order_id and received_quantity-returned_quantity<quantity) then 'partial'
    else 'matched' end;
  for line in select value from jsonb_array_elements(new.lines) loop
    select * into strict item from public.purchase_order_items where org_id=new.org_id and purchase_order_id=new.purchase_order_id and id=(line->>'id')::uuid;
    if exists(select 1 from public.vendor_bill_matches m cross join lateral jsonb_array_elements(m.lines) l
      where m.org_id=new.org_id and m.purchase_order_id=new.purchase_order_id and m.kind='bill' and (l->>'id')::uuid=item.id and m.receipt_evidence_status='legacy') then
      raise exception 'Reconcile historical bill receipt evidence before billing this line';
    end if;
    select coalesce(sum((l->>'expected_quantity')::numeric),0) into previous_expected
      from public.vendor_bill_matches m cross join lateral jsonb_array_elements(m.lines) l
      where m.org_id=new.org_id and m.purchase_order_id=new.purchase_order_id and m.kind='bill' and (l->>'id')::uuid=item.id;
    if previous_expected<item.billed_quantity then raise exception 'Historical billed quantities need receipt evidence reconciliation';end if;
    -- Returns of billed goods retain their original allocations; skip only returns of unbilled goods.
    skip_returns:=greatest(item.returned_quantity-(previous_expected-item.billed_quantity),0);
    remaining:=(line->>'expected_quantity')::numeric; allocations:='[]';
    for receipt in
      select d.id, sum(l.quantity)-coalesce((
        select sum((a->>'quantity')::numeric) from public.vendor_bill_matches m
        cross join lateral jsonb_array_elements(m.lines) ml cross join lateral jsonb_array_elements(ml->'receipt_allocations') a
        where m.org_id=new.org_id and m.purchase_order_id=new.purchase_order_id and m.kind='bill'
          and (ml->>'id')::uuid=item.id and (a->>'receipt_document_id')::uuid=d.id
      ),0) capacity
      from public.stock_document_lines l join public.stock_documents d on d.org_id=l.org_id and d.id=l.document_id
      where l.org_id=new.org_id and d.kind='receipt' and d.purchase_order_id=new.purchase_order_id and l.source_line_id=item.id
      group by d.id,d.created_at order by d.created_at,d.id
    loop
      if receipt.capacity<0 then raise exception 'Receipt allocation exceeds document quantity';end if;
      take:=least(skip_returns,receipt.capacity); skip_returns:=skip_returns-take; receipt.capacity:=receipt.capacity-take;
      take:=least(remaining,receipt.capacity);
      if take>0 then
        allocations:=allocations||jsonb_build_array(jsonb_build_object('receipt_document_id',receipt.id,'quantity',take));
        remaining:=remaining-take;
      end if;
      exit when remaining=0;
    end loop;
    if remaining>0 then raise exception 'Receipt documents do not cover the unbilled quantity; reconcile source evidence';end if;
    snapshot:=snapshot||jsonb_build_array(line||jsonb_build_object('receipt_allocations',allocations,'receipt_document_ids',
      (select jsonb_agg(a->'receipt_document_id' order by a->>'receipt_document_id') from jsonb_array_elements(allocations) a)));
  end loop;
  new.lines:=snapshot;
  new.receipt_evidence_status:='allocated';
  return new;
end;
$$;

create or replace function public.bill_purchase_order(p_org_id uuid,p_order_id uuid,p_bill jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
declare
  po public.purchase_orders; vendor public.vendors; item public.purchase_order_items; line jsonb; bucket record;
  ref text:=btrim(p_bill->>'vendor_reference'); bill_date date:=(p_bill->>'bill_date')::date; due_date date;
  rate numeric:=(p_bill->>'input_vat_rate')::numeric; vat numeric:=(p_bill->>'input_vat_satang')::numeric;
  total numeric:=(p_bill->>'vendor_total_satang')::numeric; tolerance integer; price_tolerance integer; reason text:=nullif(btrim(p_bill->>'variance_reason'),'');
  lines jsonb:=p_bill->'lines'; snapshot jsonb:='[]'; variances jsonb:='[]'; qty numeric; price numeric; expected numeric; amount numeric;
  base numeric:=0; cumulative numeric:=0; allocated_base numeric:=0; allocated_vat numeric:=0; next_base numeric; next_vat numeric;
  match_id uuid; result uuid; bill_no text; category text;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage purchases';end if;
  if ref is null or length(ref) not between 1 and 200 or bill_date is null or not isfinite(bill_date) or rate is null or rate not between 0 and 100 or rate<>round(rate,2)
    or vat is null or vat not between 0 and 9007199254740991 or vat<>round(vat) or total is null or total not between vat and 9007199254740991 or total<>round(total)
    or length(reason)>2000 then raise exception 'Valid vendor reference, dates, VAT and total required';end if;
  select * into po from public.purchase_orders where org_id=p_org_id and id=p_order_id for no key update;
  if not found or po.status::text not in ('confirmed','received','closed','billed') then raise exception 'Received purchase quantities required';end if;
  if exists(select 1 from public.vendor_bill_matches where org_id=p_org_id and vendor_id=po.vendor_id and lower(btrim(vendor_reference))=lower(ref)) then raise exception 'Duplicate vendor invoice reference';end if;
  select * into vendor from public.vendors where org_id=p_org_id and id=po.vendor_id;
  due_date:=coalesce(nullif(p_bill->>'due_date','')::date,bill_date+vendor.payment_terms_days);
  if not isfinite(due_date) or due_date<bill_date then raise exception 'Due date must be on or after bill date';end if;
  perform private.assert_finance_date_open(p_org_id,bill_date);
  select bill_variance_tolerance_bps,bill_price_tolerance_bps into tolerance,price_tolerance from public.org_settings where org_id=p_org_id for share;
  tolerance:=coalesce(tolerance,100); price_tolerance:=coalesce(price_tolerance,100);
  perform id from public.purchase_order_items where org_id=p_org_id and purchase_order_id=po.id order by id for update;
  if lines is null then
    select jsonb_agg(jsonb_build_object('id',id,'quantity',received_quantity-returned_quantity-billed_quantity,'expected_quantity',received_quantity-returned_quantity-billed_quantity,'unit_cost_satang',unit_cost_satang) order by id)
      into lines from public.purchase_order_items where org_id=p_org_id and purchase_order_id=po.id and received_quantity-returned_quantity>billed_quantity;
  end if;
  if lines is null or jsonb_typeof(lines)<>'array' or jsonb_array_length(lines)=0 then raise exception 'Receive quantities before creating a bill';end if;
  if jsonb_array_length(lines)<>(select count(*) from public.purchase_order_items where org_id=p_org_id and purchase_order_id=po.id and received_quantity-returned_quantity>billed_quantity)
    or (select count(*)<>count(distinct (value->>'id')::uuid) from jsonb_array_elements(lines)) or exists(select id from public.purchase_order_items where org_id=p_org_id and purchase_order_id=po.id and received_quantity-returned_quantity>billed_quantity except select (value->>'id')::uuid from jsonb_array_elements(lines)) then raise exception 'Match every unbilled received line once';end if;
  for line in select value from jsonb_array_elements(lines) loop
    select * into item from public.purchase_order_items where org_id=p_org_id and purchase_order_id=po.id and id=(line->>'id')::uuid;
    if not found then raise exception 'Bill line unavailable';end if;
    expected:=item.received_quantity-item.returned_quantity-item.billed_quantity;
    if expected<=0 or (line->>'expected_quantity')::numeric is distinct from expected then raise exception 'Receipt changed, reload';end if;
    qty:=(line->>'quantity')::numeric; price:=(line->>'unit_cost_satang')::numeric;
    if qty is null or qty not between 0.001 and 999999999.999 or qty<>round(qty,3) or price is null or price not between 0 and 9007199254740991 or price<>round(price) then raise exception 'Invalid vendor bill line';end if;
    if abs(qty-expected)*10000>expected*tolerance then variances:=variances||jsonb_build_array('Quantity: '||item.id);end if;
    if abs(price-item.unit_cost_satang)*10000>item.unit_cost_satang*price_tolerance then variances:=variances||jsonb_build_array('Price: '||item.id);end if;
    amount:=case when qty=expected and price=item.unit_cost_satang then round((item.billed_quantity+qty)*price)-round(item.billed_quantity*price) else round(qty*price) end;
    base:=base+amount;
    if base>9007199254740991 then raise exception 'Bill amount within safe satang bounds required';end if;
    category:='other';
    if exists(select 1 from public.products where org_id=p_org_id and id=item.product_id and is_stockable) then category:='inventory';end if;
    snapshot:=snapshot||jsonb_build_array(jsonb_build_object('id',item.id,'quantity',qty,'expected_quantity',expected,'unit_cost_satang',price,'po_unit_cost_satang',item.unit_cost_satang,'amount_satang',amount,'category',category));
  end loop;
  if vat>base or (rate=0 and vat<>0) or abs(vat-round(base*rate/100))>least(base,3*jsonb_array_length(lines)) then raise exception 'Input VAT contradicts matched base and rate';end if;
  if total<>base+vat then raise exception 'Vendor total must equal matched base plus VAT';end if;
  if jsonb_array_length(variances)>0 and reason is null then raise exception 'Variance reason required';end if;
  insert into public.vendor_bill_matches(org_id,vendor_id,purchase_order_id,vendor_reference,kind,bill_date,due_date,lines,variances,variance_reason,tolerance_bps,price_tolerance_bps)
    values(p_org_id,vendor.id,po.id,ref,'bill',bill_date,due_date,snapshot,variances,reason,tolerance,price_tolerance) returning id into match_id;
  for bucket in select value->>'category' as category,sum((value->>'amount_satang')::numeric) as amount from jsonb_array_elements(snapshot) group by 1 order by 1 loop
    cumulative:=cumulative+bucket.amount;
    next_base:=case when base=0 then total-vat else div(2*(total-vat)*cumulative+base,2*base) end;
    next_vat:=case when base=0 then vat else div(2*vat*cumulative+base,2*base) end;
    select po.number||'-B'||(count(*)+1)::text into bill_no from public.costs where org_id=p_org_id and purchase_order_id=po.id;
    insert into public.costs(org_id,category,amount_satang,incurred_on,vendor,vendor_id,purchase_order_id,bill_number,bill_date,due_date,notes,purchase_cost_kind,vendor_bill_match_id,vendor_invoice_reference,input_vat_rate,input_vat_satang)
      values(p_org_id,bucket.category::public.cost_category,next_base-allocated_base+next_vat-allocated_vat,bill_date,vendor.name,vendor.id,po.id,bill_no,bill_date,due_date,'Vendor invoice '||ref,'bill',match_id,ref,rate,next_vat-allocated_vat) returning id into result;
    allocated_base:=next_base; allocated_vat:=next_vat;
  end loop;
  update public.purchase_order_items set billed_quantity=received_quantity-returned_quantity where org_id=p_org_id and purchase_order_id=po.id;
  if po.status::text<>'closed' and not exists(select 1 from public.purchase_order_items where org_id=p_org_id and purchase_order_id=po.id and received_quantity<quantity) then
    update public.purchase_orders set status='billed' where org_id=p_org_id and id=po.id;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'purchase_order',po.id,'bill_created','Matched vendor invoice '||ref,jsonb_build_object('matchId',match_id,'total_satang',total,'input_vat_satang',vat,'variances',variances,'reason',reason));
  return result;
exception when unique_violation then raise exception 'Duplicate vendor invoice reference';
end;
$$;
revoke all on function public.bill_purchase_order(uuid,uuid,jsonb) from public,anon;
grant execute on function public.bill_purchase_order(uuid,uuid,jsonb) to authenticated;


create function public.reconcile_vendor_bill_receipts(p_org_id uuid,p_match_id uuid,p_allocations jsonb,p_reason text)
returns void language plpgsql security definer set search_path='' as $$
declare bill public.vendor_bill_matches; order_id uuid; line jsonb; allocation jsonb; receipt_qty numeric; used_qty numeric;
  snapshot jsonb:='[]'; normalized jsonb; reason text:=btrim(p_reason);
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may reconcile receipt evidence';end if;
  if reason is null or length(reason) not between 1 and 2000 or p_allocations is null or jsonb_typeof(p_allocations)<>'array' or jsonb_array_length(p_allocations)=0 then
    raise exception 'Receipt allocations and reconciliation reason required';
  end if;
  select purchase_order_id into order_id from public.vendor_bill_matches where org_id=p_org_id and id=p_match_id and kind='bill';
  if not found then raise exception 'Vendor bill unavailable';end if;
  perform id from public.purchase_orders where org_id=p_org_id and id=order_id for no key update;
  select * into bill from public.vendor_bill_matches where org_id=p_org_id and id=p_match_id for update;
  if jsonb_array_length(bill.lines)=0 then raise exception 'Historical bill has no line evidence to reconcile';end if;
  if (select count(*)<>count(distinct ((a->>'id')::uuid,(a->>'receipt_document_id')::uuid)) from jsonb_array_elements(p_allocations) a)
    or exists(select 1 from jsonb_array_elements(p_allocations) a where not exists(select 1 from jsonb_array_elements(bill.lines) l where (l->>'id')::uuid=(a->>'id')::uuid)) then
    raise exception 'Match each receipt and bill line once';
  end if;
  for allocation in select value from jsonb_array_elements(p_allocations) loop
    if (allocation->>'quantity')::numeric is null or (allocation->>'quantity')::numeric not between 0.001 and 999999999.999
      or (allocation->>'quantity')::numeric<>round((allocation->>'quantity')::numeric,3) then raise exception 'Invalid receipt allocation quantity';end if;
    select sum(l.quantity) into receipt_qty from public.stock_document_lines l
      join public.stock_documents d on d.org_id=l.org_id and d.id=l.document_id
      where l.org_id=p_org_id and d.id=(allocation->>'receipt_document_id')::uuid and d.kind='receipt'
        and d.purchase_order_id=bill.purchase_order_id and l.source_line_id=(allocation->>'id')::uuid and d.created_at<=bill.created_at;
    if receipt_qty is null then raise exception 'Receipt must belong to this bill line and predate the bill';end if;
    select coalesce(sum((a->>'quantity')::numeric),0) into used_qty from public.vendor_bill_matches m
      cross join lateral jsonb_array_elements(m.lines) l cross join lateral jsonb_array_elements(l->'receipt_allocations') a
      where m.org_id=p_org_id and m.purchase_order_id=bill.purchase_order_id and m.kind='bill' and m.id<>bill.id
        and (l->>'id')::uuid=(allocation->>'id')::uuid and (a->>'receipt_document_id')::uuid=(allocation->>'receipt_document_id')::uuid;
    if used_qty+(allocation->>'quantity')::numeric>receipt_qty then raise exception 'Receipt allocation exceeds document quantity';end if;
  end loop;
  for line in select value from jsonb_array_elements(bill.lines) loop
    if (line->>'expected_quantity')::numeric is null or (line->>'expected_quantity')::numeric is distinct from
      (select sum((a->>'quantity')::numeric) from jsonb_array_elements(p_allocations) a where (a->>'id')::uuid=(line->>'id')::uuid) then
      raise exception 'Receipt allocations must equal each original expected quantity';
    end if;
    select jsonb_agg(jsonb_build_object('receipt_document_id',(a->>'receipt_document_id')::uuid,'quantity',(a->>'quantity')::numeric) order by (a->>'receipt_document_id')::uuid)
      into normalized from jsonb_array_elements(p_allocations) a where (a->>'id')::uuid=(line->>'id')::uuid;
    snapshot:=snapshot||jsonb_build_array(line||jsonb_build_object('receipt_allocations',normalized,'receipt_document_ids',
      (select jsonb_agg(a->'receipt_document_id' order by a->>'receipt_document_id') from jsonb_array_elements(normalized) a)));
  end loop;
  if bill.receipt_evidence_status<>'legacy' then
    if bill.receipt_evidence_status='reconciled' and snapshot=bill.lines then return;end if;
    raise exception 'Receipt evidence already allocated';
  end if;
  update public.vendor_bill_matches set lines=snapshot,receipt_evidence_status='reconciled' where org_id=p_org_id and id=bill.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'purchase_order',bill.purchase_order_id,'vendor_bill_receipts_reconciled','Reconciled historical vendor bill receipt evidence',
      jsonb_build_object('matchId',bill.id,'reason',reason,'allocations',p_allocations));
end;
$$;
revoke all on function public.reconcile_vendor_bill_receipts(uuid,uuid,jsonb,text) from public,anon;
grant execute on function public.reconcile_vendor_bill_receipts(uuid,uuid,jsonb,text) to authenticated;

commit;
