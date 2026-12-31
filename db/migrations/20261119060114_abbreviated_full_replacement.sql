-- A replacement is another tax document for the same sale, never another receivable or journal entry.
create table public.invoice_tax_replacements (
  org_id uuid not null references public.organizations(id) on delete cascade,
  invoice_id uuid not null,
  original_snapshot_id uuid not null,
  key uuid not null,
  number text not null,
  snapshot jsonb not null,
  original_retained boolean not null check(original_retained),
  issued_by uuid not null references auth.users(id),
  issued_at timestamptz not null default now(),
  primary key(org_id,invoice_id),
  unique(org_id,key), unique(org_id,number),
  foreign key(org_id,invoice_id) references public.invoices(org_id,id),
  foreign key(org_id,original_snapshot_id) references public.invoice_snapshots(org_id,id)
);
create index invoice_tax_replacement_snapshot_idx on public.invoice_tax_replacements(org_id,original_snapshot_id);
create index invoice_tax_replacement_issued_by_idx on public.invoice_tax_replacements(issued_by);
create index invoice_tax_replacement_issued_at_idx on public.invoice_tax_replacements(org_id,issued_at,invoice_id);
alter table public.invoice_tax_replacements enable row level security;
alter table public.invoice_tax_replacements force row level security;
revoke all on public.invoice_tax_replacements from public,anon,authenticated,service_role;
grant select on public.invoice_tax_replacements to authenticated;
create policy tenant_read on public.invoice_tax_replacements for select to authenticated using(private.is_org_member(org_id));
insert into private.guardrail_table_rules values
  ('public','invoice_tax_replacements','module','{finance}','{finance}','Frozen financial replacement documents; command-only writes');
create policy guardrail_session on public.invoice_tax_replacements as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.invoice_tax_replacements as restrictive for select to authenticated
  using(private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_insert on public.invoice_tax_replacements as restrictive for insert to authenticated
  with check(private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_update on public.invoice_tax_replacements as restrictive for update to authenticated
  using(private.has_any_module(org_id,'{finance}'::text[])) with check(private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_delete on public.invoice_tax_replacements as restrictive for delete to authenticated
  using(private.has_any_module(org_id,'{finance}'::text[]));


create function private.retain_invoice_tax_replacement()
returns trigger language plpgsql set search_path = '' as $$
begin
  if tg_op='DELETE' and not exists(select 1 from public.organizations where id=old.org_id) then return old; end if;
  raise exception 'Full tax invoice replacements are immutable';
end;
$$;
revoke all on function private.retain_invoice_tax_replacement() from public,anon,authenticated,service_role;
create trigger retain_invoice_tax_replacement before update or delete on public.invoice_tax_replacements
  for each row execute function private.retain_invoice_tax_replacement();

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'invoice_tax_replacements',column_name,
  case when column_name in ('snapshot','issued_by') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns where table_schema='public' and table_name='invoice_tax_replacements';

create function public.replace_abbreviated_tax_invoice(
  p_org_id uuid,p_invoice_id uuid,p_original_snapshot_id uuid,p_key uuid,
  p_buyer_name text,p_buyer_address text,p_original_retained boolean,p_buyer_tax_id text default null,p_buyer_branch_code text default null
) returns text language plpgsql security definer set search_path = '' as $$
declare
  i public.invoices; existing public.invoice_tax_replacements; original jsonb; doc jsonb; buyer jsonb;
  branch text; num text; today date:=(now() at time zone 'Asia/Bangkok')::date;
  buyer_name text:=btrim(p_buyer_name); buyer_address text:=btrim(p_buyer_address);
  buyer_tax text:=nullif(btrim(p_buyer_tax_id),''); buyer_branch text:=nullif(btrim(p_buyer_branch_code),'');
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only staff may issue invoices'; end if;
  if p_original_retained is distinct from true then raise exception 'Confirm the cancelled original ABB is retained'; end if;
  if p_key is null or p_original_snapshot_id is null or buyer_name is null or length(buyer_name) not between 1 and 200
    or buyer_address is null or length(buyer_address) not between 1 and 1000
    or (buyer_tax is not null and buyer_tax !~ '^[0-9]{13}$') or (buyer_branch is not null and buyer_branch !~ '^[0-9]{5}$') then
    raise exception 'Buyer name, address and valid tax details required';
  end if;
  perform private.lock_finance_customer(p_org_id,p_invoice_id);
  select * into i from public.invoices where org_id=p_org_id and id=p_invoice_id for no key update;
  if not found or i.issued_snapshot_id is distinct from p_original_snapshot_id then raise exception 'Original issued invoice required'; end if;
  buyer:=jsonb_build_object('id',i.client_id,'name',buyer_name,'address',buyer_address,'taxId',buyer_tax,
    'branchCode',buyer_branch,'branchLabel',case when buyer_branch='00000' then 'สำนักงานใหญ่' when buyer_branch is not null then 'สาขาที่ '||buyer_branch end);
  select * into existing from public.invoice_tax_replacements where org_id=p_org_id and invoice_id=p_invoice_id;
  if found then
    if existing.key is distinct from p_key or existing.snapshot->'buyer' is distinct from buyer then raise exception 'Idempotency conflict'; end if;
    return existing.number;
  end if;
  if exists(select 1 from public.invoice_tax_replacements where org_id=p_org_id and key=p_key) then raise exception 'Idempotency conflict'; end if;
  if i.status in ('draft','cancelled') then raise exception 'Issued abbreviated tax invoice required'; end if;
  select snapshot into original from public.invoice_snapshots where org_id=p_org_id and id=p_original_snapshot_id and invoice_id=i.id;
  if original->'taxInvoice'->>'docType' is distinct from 'ABB' then raise exception 'Issued abbreviated tax invoice required'; end if;
  perform private.assert_finance_date_open(p_org_id,today);
  branch:=original->'taxInvoice'->>'branchCode';
  num:=private.allocate_branch_document_number(p_org_id,'TX',extract(year from today)::integer,branch,false);
  doc:=jsonb_set(original,'{buyer}',buyer);
  doc:=jsonb_set(doc,'{taxInvoice,docType}','"TX"');
  doc:=jsonb_set(doc,'{document,number}',to_jsonb(num));
  doc:=jsonb_set(doc,'{document,notes}',to_jsonb(concat_ws(E'\n',nullif(original->'document'->>'notes',''),
    'ออกแทนใบกำกับภาษีอย่างย่อเลขที่ / Replaces abbreviated tax invoice '||i.number||' ('||(original->'document'->>'issueDate')||')')));
  doc:=doc||jsonb_build_object('replaces',jsonb_build_object('snapshotId',p_original_snapshot_id,'number',i.number,'issueDate',original->'document'->>'issueDate'));
  insert into public.invoice_tax_replacements(org_id,invoice_id,original_snapshot_id,key,number,snapshot,original_retained,issued_by)
    values(p_org_id,i.id,p_original_snapshot_id,p_key,num,doc,true,auth.uid());
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'invoice',i.id,'abbreviated_tax_replaced','Issued full tax document for the same sale',
      jsonb_build_object('originalNumber',i.number,'replacementNumber',num,'originalSnapshotId',p_original_snapshot_id));
  return num;
end;
$$;
revoke all on function public.replace_abbreviated_tax_invoice(uuid,uuid,uuid,uuid,text,text,boolean,text,text) from public,anon,service_role;
grant execute on function public.replace_abbreviated_tax_invoice(uuid,uuid,uuid,uuid,text,text,boolean,text,text) to authenticated;

CREATE OR REPLACE FUNCTION private.allocate_branch_document_number(p_org_id uuid, p_kind text, p_year integer, p_branch text DEFAULT NULL::text, p_require_active boolean DEFAULT true)
 RETURNS text
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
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
      and not exists(select 1 from public.invoice_tax_replacements where org_id=p_org_id and number=num)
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
$function$;

create or replace function private.reconcile_document_counters()
returns void language plpgsql security definer set search_path = '' as $$
begin
  insert into public.document_counters(org_id,kind,year,value)
  select org_id,case parts[1] when 'WHT' then 'WHT50' when 'PAY' then 'PAYRUN' else parts[1] end,parts[2]::integer,max(parts[3]::numeric)::bigint from (
    select org_id,regexp_match(number,'^(INV|TX|ABB|QUO|PO|EXP|CN|GRN|DO|WHT|PAY)-([0-9]{4})-([0-9]+)$') as parts
    from (select org_id,number from public.invoices union all select org_id,number from public.invoice_snapshots
      union all select org_id,number from public.quotes union all select org_id,number from public.purchase_orders
      union all select org_id,number from public.expense_claims union all select org_id,number from public.credit_notes
      union all select org_id,number from public.stock_documents
      union all select org_id,certificate_no from public.purchase_withholdings
      union all select org_id,run_no from public.vendor_payment_runs) documents
  ) historical where parts is not null group by org_id,parts[1],parts[2]
  on conflict(org_id,kind,year) do update set value=greatest(document_counters.value,excluded.value);
  insert into public.document_counters(org_id,kind,year,value)
  select org_id,
    (case parts[1] when 'WHT' then 'WHT50' when 'PAY' then 'PAYRUN' else parts[1] end)||'-'||parts[2],
    parts[3]::integer,max(parts[4]::numeric)::bigint
  from (
    select org_id,regexp_match(number,'^(INV|TX|ABB|QUO|PO|EXP|CN|GRN|DO|WHT|PAY)-([0-9]{5})-([0-9]{4})-([0-9]+)$') as parts
    from (
      select org_id,number as number from public.invoices
      union all select org_id,number as number from public.invoice_snapshots
      union all select org_id,number as number from public.invoice_tax_replacements
      union all select org_id,number as number from public.quotes
      union all select org_id,number as number from public.purchase_orders
      union all select org_id,number as number from public.expense_claims
      union all select org_id,number as number from public.credit_notes
      union all select org_id,number as number from public.stock_documents
      union all select org_id,certificate_no as number from public.purchase_withholdings
      union all select org_id,run_no as number from public.vendor_payment_runs
    ) documents
  ) historical where parts is not null group by org_id,parts[1],parts[2],parts[3]
  on conflict(org_id,kind,year) do update set value=greatest(document_counters.value,excluded.value);
exception when numeric_value_out_of_range then raise exception 'Historical document number exceeds counter capacity';
end;
$$;
select private.reconcile_document_counters();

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
  select coalesce(r.snapshot,s.snapshot) into original from public.invoice_snapshots s
    left join public.invoice_tax_replacements r on r.org_id=s.org_id and r.invoice_id=s.invoice_id
    where s.org_id=p_org_id and s.id=i.issued_snapshot_id;
  num := private.allocate_branch_document_number(p_org_id,'CN',extract(year from today)::integer,i.branch_code,false);
  insert into public.credit_notes(org_id,invoice_id,number,issue_date,reason,amount_satang,snapshot,issued_by)
    values(p_org_id,i.id,num,today,btrim(p_reason),(totals->>'amountDueSatang')::bigint,
      jsonb_build_object('version',1,'kind','credit_note','seller',original->'seller','buyer',original->'buyer','originalNumber',original->'document'->>'number','originalAbbreviatedNumber',case when original ? 'replaces' then i.number end,'originalInvoiceId',i.id,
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

