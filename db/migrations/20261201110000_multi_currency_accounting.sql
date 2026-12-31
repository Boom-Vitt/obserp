-- Foreign-currency accounting evidence annotates retained operational documents.
-- Existing tax lines and the journal remain denominated in THB satang.
create table public.fx_documents (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  invoice_id uuid,
  cost_id uuid,
  reference text not null,
  document_date date not null check(isfinite(document_date)),
  currency text not null check(currency in ('USD','EUR','GBP','SGD')),
  amount_minor bigint not null check(amount_minor between 1 and 9007199254740991),
  base_satang bigint not null check(base_satang between 1 and 9007199254740991),
  rate_date date not null check(isfinite(rate_date) and rate_date<=document_date),
  rate_micros bigint not null check(rate_micros between 1 and 999999999999),
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique(org_id,id), unique(org_id,invoice_id), unique(org_id,cost_id),
  check((invoice_id is null) <> (cost_id is null)),
  foreign key(org_id,invoice_id) references public.invoices(org_id,id),
  foreign key(org_id,cost_id) references public.costs(org_id,id)
);
create index fx_documents_creator_idx on public.fx_documents(created_by);
alter table public.costs add column fx_document_id uuid;
alter table public.costs add column fx_settled_satang bigint not null default 0 check(fx_settled_satang between 0 and greatest(amount_satang,0));
alter table public.costs add constraint costs_fx_document_fkey foreign key(org_id,fx_document_id) references public.fx_documents(org_id,id) deferrable initially deferred;
create unique index costs_fx_document_idx on public.costs(org_id,fx_document_id);


create table public.fx_settlements (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  document_id uuid not null,
  request_key uuid not null,
  request jsonb not null,
  settled_on date not null check(isfinite(settled_on)),
  amount_minor bigint not null check(amount_minor<>0 and abs(amount_minor)<=9007199254740991),
  carrying_satang bigint not null check(abs(carrying_satang)<=9007199254740991),
  cash_satang bigint not null check(cash_satang<>0 and abs(cash_satang)<=9007199254740991),
  rate_date date not null check(isfinite(rate_date) and rate_date<=settled_on),
  rate_micros bigint not null check(rate_micros between 1 and 999999999999),
  reference text not null check(length(btrim(reference)) between 3 and 200),
  reversal_of uuid,
  payment_id uuid,
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique(org_id,id), unique(org_id,request_key), unique(org_id,reversal_of), unique(org_id,payment_id),
  foreign key(org_id,document_id) references public.fx_documents(org_id,id),
  foreign key(org_id,reversal_of) references public.fx_settlements(org_id,id),
  foreign key(org_id,payment_id) references public.payments(org_id,id) deferrable initially deferred,
  check((reversal_of is null and amount_minor>0 and carrying_satang>=0 and cash_satang>0)
    or (reversal_of is not null and amount_minor<0 and carrying_satang<=0 and cash_satang<0))
);
create index fx_settlements_document_idx on public.fx_settlements(org_id,document_id,settled_on);
create index fx_settlements_creator_idx on public.fx_settlements(created_by);
alter table public.payments add column fx_settlement_id uuid;
alter table public.payments add constraint payments_fx_settlement_fkey foreign key(org_id,fx_settlement_id)
  references public.fx_settlements(org_id,id) deferrable initially deferred;
create unique index payments_fx_settlement_idx on public.payments(org_id,fx_settlement_id);

create table public.fx_revaluations (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  document_id uuid not null,
  period_end date not null check(isfinite(period_end) and period_end=(date_trunc('month',period_end)+interval '1 month - 1 day')::date),
  outstanding_minor bigint not null check(outstanding_minor>=0),
  carrying_satang bigint not null check(carrying_satang>=0),
  closing_satang bigint not null check(closing_satang between 0 and 9007199254740991),
  rate_micros bigint not null check(rate_micros between 1 and 999999999999),
  created_at timestamptz not null default now(),
  unique(org_id,id), unique(org_id,document_id,period_end),
  foreign key(org_id,document_id) references public.fx_documents(org_id,id)
);
create table public.fx_postings (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  document_id uuid not null,
  settlement_id uuid,
  revaluation_id uuid,
  kind text not null check(kind in ('document','settlement','revaluation','revaluation_reversal')),
  entry_id uuid not null,
  created_at timestamptz not null default now(),
  foreign key(org_id,document_id) references public.fx_documents(org_id,id),
  foreign key(org_id,settlement_id) references public.fx_settlements(org_id,id),
  foreign key(org_id,revaluation_id) references public.fx_revaluations(org_id,id),
  foreign key(org_id,entry_id) references public.journal_entries(org_id,id),
  check((kind='document' and settlement_id is null and revaluation_id is null)
    or (kind='settlement' and settlement_id is not null and revaluation_id is null)
    or (kind in ('revaluation','revaluation_reversal') and settlement_id is null and revaluation_id is not null))
);
create index fx_postings_document_idx on public.fx_postings(org_id,document_id);
create index fx_postings_entry_idx on public.fx_postings(org_id,entry_id);
create unique index fx_postings_document_once on public.fx_postings(org_id,document_id) where kind='document';
create unique index fx_postings_settlement_once on public.fx_postings(org_id,settlement_id);
create unique index fx_postings_revaluation_once on public.fx_postings(org_id,revaluation_id,kind);

do $$ declare t text; begin
  foreach t in array array['fx_documents','fx_settlements','fx_revaluations','fx_postings'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy finance_read on public.%I for select to authenticated using(private.is_org_finance(org_id))',t);
    insert into private.guardrail_table_rules values
      ('public',t,'module','{finance}','{finance}','Finance-only FX evidence with command-only writes');
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (private.has_any_module(org_id,%L::text[]))',t,'{finance}');
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (private.has_any_module(org_id,%L::text[]))',t,'{finance}');
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (private.has_any_module(org_id,%L::text[])) with check (private.has_any_module(org_id,%L::text[]))',t,'{finance}','{finance}');
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (private.has_any_module(org_id,%L::text[]))',t,'{finance}');
  end loop;
end $$;

-- Backend source guards need evidence reads; FX mutations still require authenticated commands.
grant select on public.fx_documents,public.fx_settlements to service_role;

create function private.fx_convert(p_minor bigint,p_rate bigint)
returns bigint language plpgsql immutable set search_path='' as $$
declare n numeric;
begin
  if p_minor is null or p_minor not between 0 and 9007199254740991 or p_rate is null or p_rate not between 1 and 999999999999 then
    raise exception 'Invalid foreign amount or exchange rate';
  end if;
  n:=round(p_minor::numeric*p_rate/1000000);
  if n>9007199254740991 then raise exception 'Converted amount exceeds safe satang bounds';end if;
  return n::bigint;
end $$;

create function public.bind_fx_document(p_org_id uuid,p_invoice_id uuid,p_cost_id uuid,p_currency text,p_amount_minor bigint,p_rate_date date)
returns uuid language plpgsql security definer set search_path='' as $$
declare i public.invoices;c public.costs;d public.fx_documents;r bigint;b bigint;dt date;ref text;result uuid:=gen_random_uuid();
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance workspace membership required';end if;
  if (p_invoice_id is null)=(p_cost_id is null) then raise exception 'Choose one existing invoice or bill';end if;
  perform 1 from public.organizations where id=p_org_id for no key update;
  select * into d from public.fx_documents where org_id=p_org_id and (invoice_id=p_invoice_id or cost_id=p_cost_id);
  if found then
    if d.currency is distinct from p_currency or d.amount_minor is distinct from p_amount_minor or d.rate_date is distinct from p_rate_date then raise exception 'Document currency is already frozen';end if;
    return d.id;
  end if;
  if p_invoice_id is not null then
    perform private.lock_finance_customer(p_org_id,p_invoice_id);
    select * into i from public.invoices where org_id=p_org_id and id=p_invoice_id for update;
    if not found or i.issued_snapshot_id is null or i.status::text not in ('sent','overdue') or i.quote_invoice_kind<>'lines'
      or i.quote_deposit_satang<>0 or i.quote_deposit_deduction_satang<>0 or i.wht_satang<>0 or i.wht_rate_bps<>0
      or exists(select 1 from public.payment_allocations where org_id=p_org_id and invoice_id=i.id)
      or exists(select 1 from public.payments where org_id=p_org_id and invoice_id=i.id)
      or not exists(select 1 from public.invoice_snapshots where org_id=p_org_id and id=i.issued_snapshot_id and snapshot->>'kind'='operational_invoice')
      or exists(select 1 from public.credit_notes where org_id=p_org_id and invoice_id=i.id)
      or exists(select 1 from public.payment_claims where org_id=p_org_id and status='pending' and (invoice_id=i.id or requested_allocations @> jsonb_build_array(jsonb_build_object('invoice_id',i.id))))
    then raise exception 'Unpaid plain issued invoice without claims, deposits, withholding or corrections required';end if;
    b:=i.amount_satang;dt:=i.issue_date;ref:=i.number;
  else
    select * into c from public.costs where org_id=p_org_id and id=p_cost_id;
    if not found then raise exception 'Vendor bill unavailable';end if;
    perform 1 from public.purchase_orders where org_id=p_org_id and id=c.purchase_order_id for update;
    select * into c from public.costs where org_id=p_org_id and id=p_cost_id for update;
    if not found or c.vendor_bill_match_id is null or c.purchase_cost_kind<>'bill' or c.amount_satang<=0 or c.paid_at is not null or c.category::text='inventory'
      or exists(select 1 from public.purchase_withholdings where org_id=p_org_id and cost_id=c.id and cancelled_at is null)
      or exists(select 1 from public.vendor_bill_matches where org_id=p_org_id and id=c.vendor_bill_match_id and match_status='variance' and approved_at is null)
      or exists(select 1 from public.costs where org_id=p_org_id and purchase_order_id=c.purchase_order_id and amount_satang<0)
    then raise exception 'Unpaid matched noninventory vendor bill without withholding required';end if;
    b:=c.amount_satang;dt:=c.bill_date;ref:=c.bill_number;
  end if;
  perform private.assert_finance_date_open(p_org_id,dt);
  select thb_per_unit_micros into r from public.exchange_rates where org_id=p_org_id and currency=p_currency and rate_date=p_rate_date;
  if r is null or p_rate_date>dt then raise exception 'Choose a saved rate on or before the document date';end if;
  if private.fx_convert(p_amount_minor,r) is distinct from b then raise exception 'Document currency conversion must equal the retained THB amount';end if;
  if p_cost_id is not null then update public.costs set fx_document_id=result where org_id=p_org_id and id=p_cost_id;end if;
  insert into public.fx_documents(id,org_id,invoice_id,cost_id,reference,document_date,currency,amount_minor,base_satang,rate_date,rate_micros,created_by)
    values(result,p_org_id,p_invoice_id,p_cost_id,ref,dt,p_currency,p_amount_minor,b,p_rate_date,r,auth.uid()) returning id into result;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'organization',p_org_id,'fx_document_bound','Retained document currency evidence',jsonb_build_object('fxDocumentId',result,'invoiceId',p_invoice_id,'costId',p_cost_id));
  return result;
end $$;

create function public.record_fx_settlement(p_org_id uuid,p_document_id uuid,p_settled_on date,p_amount_minor bigint,p_rate_date date,p_reference text,p_key uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare d public.fx_documents;s public.fx_settlements;r bigint;used bigint;carried bigint;part bigint;cash bigint;result uuid:=gen_random_uuid();pid uuid;req jsonb;i public.invoices;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance workspace membership required';end if;
  perform 1 from public.organizations where id=p_org_id for no key update;
  req:=jsonb_build_object('document',p_document_id,'date',p_settled_on,'minor',p_amount_minor,'rateDate',p_rate_date,'reference',btrim(p_reference));
  select * into s from public.fx_settlements where org_id=p_org_id and request_key=p_key;
  if found then if s.request is distinct from req then raise exception 'Idempotency conflict';end if;return s.id;end if;
  select * into d from public.fx_documents where org_id=p_org_id and id=p_document_id;
  if not found then raise exception 'Foreign currency document unavailable';end if;
  if p_key is null or p_settled_on is null or not isfinite(p_settled_on) or p_settled_on<d.document_date or p_settled_on>(now() at time zone 'Asia/Bangkok')::date
    or p_amount_minor is null or p_amount_minor not between 1 and d.amount_minor or p_reference is null or length(btrim(p_reference)) not between 3 and 200
  then raise exception 'Invalid foreign settlement evidence';end if;
  perform private.assert_finance_date_open(p_org_id,p_settled_on);
  if exists(select 1 from public.fx_settlements where org_id=p_org_id and document_id=d.id and settled_on>p_settled_on)
    or exists(select 1 from public.fx_revaluations where org_id=p_org_id and document_id=d.id and period_end>=p_settled_on)
  then raise exception 'Settlement would change retained historical FX evidence';end if;
  select coalesce(sum(amount_minor),0),coalesce(sum(carrying_satang),0) into used,carried from public.fx_settlements where org_id=p_org_id and document_id=d.id;
  if p_amount_minor>d.amount_minor-used then raise exception 'Settlement exceeds document balance';end if;
  part:=round((d.base_satang-carried)::numeric*p_amount_minor/(d.amount_minor-used))::bigint;
  if part<=0 or (used+p_amount_minor<d.amount_minor and part>=d.base_satang-carried) then
    raise exception 'Partial settlement must consume and leave at least one satang; settle the full remainder instead';
  end if;
  select thb_per_unit_micros into r from public.exchange_rates where org_id=p_org_id and currency=d.currency and rate_date=p_rate_date;
  if r is null or p_rate_date>p_settled_on then raise exception 'Choose a saved rate on or before settlement';end if;
  cash:=private.fx_convert(p_amount_minor,r);
  if cash=0 then raise exception 'Settlement must convert to positive bank cash';end if;
  if d.invoice_id is not null then
    perform private.lock_finance_customer(p_org_id,d.invoice_id);
    select * into i from public.invoices where org_id=p_org_id and id=d.invoice_id for update;
    pid:=gen_random_uuid();
  else
    perform 1 from public.costs where org_id=p_org_id and id=d.cost_id for update;
  end if;
  insert into public.fx_settlements(id,org_id,document_id,request_key,request,settled_on,amount_minor,carrying_satang,cash_satang,rate_date,rate_micros,reference,payment_id,created_by)
    values(result,p_org_id,d.id,p_key,req,p_settled_on,p_amount_minor,part,cash,p_rate_date,r,btrim(p_reference),pid,auth.uid());
  if pid is not null then
    insert into public.payments(id,org_id,invoice_id,client_id,amount_satang,paid_at,method,verification_state,verified_by,verification_reference,command_key,fx_settlement_id)
      values(pid,p_org_id,i.id,i.client_id,cash,p_settled_on::timestamp at time zone 'Asia/Bangkok','transfer','verified',auth.uid(),btrim(p_reference),p_key,result);
    if part<>0 then insert into public.payment_allocations(org_id,payment_id,invoice_id,amount_satang) values(p_org_id,pid,i.id,part);end if;
    perform private.refresh_invoice_status(p_org_id,i.id);
  else
    update public.costs set fx_settled_satang=carried+part,paid_at=case when used+p_amount_minor=d.amount_minor then p_settled_on::timestamp at time zone 'Asia/Bangkok' else null end where org_id=p_org_id and id=d.cost_id;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'organization',p_org_id,'fx_settlement_recorded','Recorded foreign currency bank settlement',jsonb_build_object('settlementId',result,'fxDocumentId',d.id,'cashSatang',cash,'carryingSatang',part));
  return result;
end $$;

create function public.reverse_fx_settlement(p_org_id uuid,p_settlement_id uuid,p_reversed_on date,p_reason text,p_key uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare d public.fx_documents;s public.fx_settlements;prior public.fx_settlements;result uuid:=gen_random_uuid();pid uuid;original public.payments;req jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance workspace membership required';end if;
  perform 1 from public.organizations where id=p_org_id for no key update;
  req:=jsonb_build_object('reversal',p_settlement_id,'date',p_reversed_on,'reason',btrim(p_reason));
  select * into prior from public.fx_settlements where org_id=p_org_id and request_key=p_key;
  if found then if prior.request is distinct from req then raise exception 'Idempotency conflict';end if;return prior.id;end if;
  select * into s from public.fx_settlements where org_id=p_org_id and id=p_settlement_id;
  if not found or s.reversal_of is not null or exists(select 1 from public.fx_settlements where org_id=p_org_id and reversal_of=s.id)
    then raise exception 'Unreversed foreign settlement required';end if;
  select * into d from public.fx_documents where org_id=p_org_id and id=s.document_id;
  if p_key is null or p_reversed_on is null or not isfinite(p_reversed_on) or p_reversed_on<s.settled_on or p_reversed_on>(now() at time zone 'Asia/Bangkok')::date
    or p_reason is null or length(btrim(p_reason)) not between 3 and 200 then raise exception 'Invalid foreign reversal evidence';end if;
  perform private.assert_finance_date_open(p_org_id,p_reversed_on);
  if exists(select 1 from public.fx_settlements where org_id=p_org_id and document_id=d.id and settled_on>p_reversed_on)
    or exists(select 1 from public.fx_revaluations where org_id=p_org_id and document_id=d.id and period_end>=p_reversed_on)
  then raise exception 'Reversal would change retained historical FX evidence';end if;
  if d.invoice_id is not null then
    perform private.lock_finance_customer(p_org_id,d.invoice_id);
    perform 1 from public.invoices where org_id=p_org_id and id=d.invoice_id for update;
    select * into original from public.payments where org_id=p_org_id and id=s.payment_id;
    pid:=gen_random_uuid();
  else
    perform 1 from public.costs where org_id=p_org_id and id=d.cost_id for update;
  end if;
  insert into public.fx_settlements(id,org_id,document_id,request_key,request,settled_on,amount_minor,carrying_satang,cash_satang,rate_date,rate_micros,reference,reversal_of,payment_id,created_by)
    values(result,p_org_id,d.id,p_key,req,p_reversed_on,-s.amount_minor,-s.carrying_satang,-s.cash_satang,s.rate_date,s.rate_micros,btrim(p_reason),s.id,pid,auth.uid());
  if pid is not null then
    insert into public.payments(id,org_id,invoice_id,client_id,amount_satang,paid_at,method,verification_state,verified_by,verification_reference,command_key,reversal_of,fx_settlement_id)
      values(pid,p_org_id,d.invoice_id,original.client_id,-s.cash_satang,p_reversed_on::timestamp at time zone 'Asia/Bangkok','transfer','verified',auth.uid(),btrim(p_reason),p_key,original.id,result);
    if s.carrying_satang<>0 then insert into public.payment_allocations(org_id,payment_id,invoice_id,amount_satang) values(p_org_id,pid,d.invoice_id,-s.carrying_satang);end if;
    perform private.refresh_invoice_status(p_org_id,d.invoice_id);
  else
    update public.costs set fx_settled_satang=fx_settled_satang-s.carrying_satang,paid_at=null where org_id=p_org_id and id=d.cost_id;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'organization',p_org_id,'fx_settlement_reversed','Retained offsetting foreign settlement',jsonb_build_object('settlementId',result,'originalId',s.id));
  return result;
end $$;

create function private.fx_journal_date(p_org uuid,p_date date)
returns void language plpgsql set search_path='' as $$
begin
  if p_date is null or not isfinite(p_date) or not exists(select 1 from public.org_settings where org_id=p_org and lock_date>=p_date) then raise exception 'Post a journal only into a closed period.';end if;
  if exists(select 1 from public.draft_close_acceptance_requests where org_id=p_org and status='confirmed' and through_date>=p_date) then raise exception 'An accepted draft close cannot be changed';end if;
end $$;

create function private.fx_accounts(p_org uuid)
returns void language plpgsql set search_path='' as $$
begin
  insert into public.gl_accounts(org_id,code,name_th,name_en,kind,statement_line) values
    (p_org,'4300','กำไรจากอัตราแลกเปลี่ยน','Foreign exchange gain','income','income_other'),
    (p_org,'6300','ขาดทุนจากอัตราแลกเปลี่ยน','Foreign exchange loss','expense','expense_finance_costs') on conflict(org_id,code) do nothing;
  if not exists(select 1 from public.gl_accounts where org_id=p_org and code='4300' and kind='income')
    or not exists(select 1 from public.gl_accounts where org_id=p_org and code='6300' and kind='expense') then raise exception 'FX account codes have incompatible kinds';end if;
end $$;

create function public.post_fx_document(p_org_id uuid,p_document_id uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare d public.fx_documents;e uuid;c public.costs;lines jsonb:='[]';
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance workspace membership required';end if;
  perform 1 from public.organizations where id=p_org_id for no key update;
  select entry_id into e from public.fx_postings where org_id=p_org_id and document_id=p_document_id and kind='document';
  if found then return e;end if;
  select * into d from public.fx_documents where org_id=p_org_id and id=p_document_id;
  if not found then raise exception 'Foreign currency document unavailable';end if;
  perform private.fx_journal_date(p_org_id,d.document_date);
  perform private.fx_accounts(p_org_id);
  if d.invoice_id is not null then
    select id into e from public.journal_entries where org_id=p_org_id and source_invoice_id=d.invoice_id;
    if e is null then e:=public.post_issued_sales_invoice(p_org_id,d.invoice_id);end if;
  else
    select * into c from public.costs where org_id=p_org_id and id=d.cost_id;
    if c.amount_satang>c.input_vat_satang then lines:=lines||jsonb_build_array(jsonb_build_object('accountCode','6100','debitSatang',c.amount_satang-c.input_vat_satang,'creditSatang',0));end if;
    if c.input_vat_satang>0 then lines:=lines||jsonb_build_array(jsonb_build_object('accountCode','1140','debitSatang',c.input_vat_satang,'creditSatang',0));end if;
    lines:=lines||jsonb_build_array(jsonb_build_object('accountCode','2110','debitSatang',0,'creditSatang',c.amount_satang));
    e:=public.post_draft_journal(p_org_id,d.document_date,'FX vendor bill '||left(d.reference,150),lines);
  end if;
  insert into public.fx_postings(org_id,document_id,kind,entry_id) values(p_org_id,d.id,'document',e);
  return e;
end $$;

create function public.post_fx_settlement(p_org_id uuid,p_settlement_id uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare s public.fx_settlements;d public.fx_documents;e uuid;original uuid;gain bigint;lines jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance workspace membership required';end if;
  perform 1 from public.organizations where id=p_org_id for no key update;
  select entry_id into e from public.fx_postings where org_id=p_org_id and settlement_id=p_settlement_id;
  if found then return e;end if;
  select * into s from public.fx_settlements where org_id=p_org_id and id=p_settlement_id;
  if not found then raise exception 'Foreign settlement unavailable';end if;
  select * into d from public.fx_documents where org_id=p_org_id and id=s.document_id;
  perform private.fx_journal_date(p_org_id,s.settled_on);
  if not exists(select 1 from public.fx_postings where org_id=p_org_id and document_id=d.id and kind='document') then raise exception 'Post the source document first';end if;
  if exists(select 1 from public.fx_revaluations r where r.org_id=p_org_id and r.document_id=d.id and r.period_end<s.settled_on and r.closing_satang<>r.carrying_satang
    and not exists(select 1 from public.fx_postings p where p.org_id=r.org_id and p.revaluation_id=r.id and p.kind='revaluation_reversal')) then raise exception 'Reverse the previous revaluation first';end if;
  if s.reversal_of is not null then
    select entry_id into original from public.fx_postings where org_id=p_org_id and settlement_id=s.reversal_of;
    if original is null then raise exception 'Post the original settlement first';end if;
    select jsonb_agg(jsonb_build_object('accountCode',account_code,'debitSatang',credit_satang,'creditSatang',debit_satang) order by line_no) into lines from public.journal_lines where org_id=p_org_id and entry_id=original;
  else
    gain:=case when d.invoice_id is not null then s.cash_satang-s.carrying_satang else s.carrying_satang-s.cash_satang end;
    lines:=jsonb_build_array(jsonb_build_object('accountCode','1120','debitSatang',case when d.invoice_id is not null then s.cash_satang else 0 end,'creditSatang',case when d.cost_id is not null then s.cash_satang else 0 end));
    if s.carrying_satang>0 then lines:=lines||jsonb_build_array(jsonb_build_object('accountCode',case when d.invoice_id is not null then '1130' else '2110' end,'debitSatang',case when d.cost_id is not null then s.carrying_satang else 0 end,'creditSatang',case when d.invoice_id is not null then s.carrying_satang else 0 end));end if;
    if gain<>0 then lines:=lines||jsonb_build_array(jsonb_build_object('accountCode',case when gain>0 then '4300' else '6300' end,'debitSatang',greatest(-gain,0),'creditSatang',greatest(gain,0)));end if;
  end if;
  e:=public.post_draft_journal(p_org_id,s.settled_on,case when s.reversal_of is null then 'FX settlement ' else 'FX settlement reversal ' end||left(d.reference,140),lines);
  insert into public.fx_postings(org_id,document_id,settlement_id,kind,entry_id) values(p_org_id,d.id,s.id,'settlement',e);
  return e;
end $$;

create function public.revalue_fx_document(p_org_id uuid,p_document_id uuid,p_period_end date)
returns uuid language plpgsql security definer set search_path='' as $$
declare d public.fx_documents;units bigint;carrying bigint;closing bigint;rate bigint;delta bigint;gain bigint;e uuid;result uuid;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance workspace membership required';end if;
  perform 1 from public.organizations where id=p_org_id for no key update;
  select id into result from public.fx_revaluations where org_id=p_org_id and document_id=p_document_id and period_end=p_period_end;
  if found then return result;end if;
  select * into d from public.fx_documents where org_id=p_org_id and id=p_document_id;
  if not found or p_period_end is null or not isfinite(p_period_end) or p_period_end<d.document_date
    or p_period_end<>(date_trunc('month',p_period_end)+interval '1 month - 1 day')::date then raise exception 'Choose a month end on or after the document date';end if;
  perform private.fx_journal_date(p_org_id,p_period_end);
  if not exists(select 1 from public.fx_postings where org_id=p_org_id and document_id=d.id and kind='document') then raise exception 'Post the source document first';end if;
  if exists(select 1 from public.fx_settlements s where s.org_id=p_org_id and s.document_id=d.id and s.settled_on<=p_period_end
    and not exists(select 1 from public.fx_postings p where p.org_id=s.org_id and p.settlement_id=s.id)) then raise exception 'Post settlements through period end first';end if;
  if exists(select 1 from public.fx_revaluations r where r.org_id=p_org_id and r.document_id=d.id and (r.period_end>p_period_end or
    (r.closing_satang<>r.carrying_satang and not exists(select 1 from public.fx_postings p where p.org_id=r.org_id and p.revaluation_id=r.id and p.kind='revaluation_reversal')))) then raise exception 'Reverse the previous revaluation first';end if;
  select d.amount_minor-coalesce(sum(amount_minor),0),d.base_satang-coalesce(sum(carrying_satang),0) into units,carrying from public.fx_settlements where org_id=p_org_id and document_id=d.id and settled_on<=p_period_end;
  select thb_per_unit_micros into rate from public.exchange_rates where org_id=p_org_id and currency=d.currency and rate_date=p_period_end;
  if rate is null then raise exception 'Save an exact month-end closing rate first';end if;
  closing:=private.fx_convert(units,rate);delta:=closing-carrying;
  insert into public.fx_revaluations(org_id,document_id,period_end,outstanding_minor,carrying_satang,closing_satang,rate_micros)
    values(p_org_id,d.id,p_period_end,units,carrying,closing,rate) returning id into result;
  if delta<>0 then
    gain:=case when d.invoice_id is not null then delta else -delta end;
    e:=public.post_draft_journal(p_org_id,p_period_end,'FX revaluation '||left(d.reference,150),jsonb_build_array(
      jsonb_build_object('accountCode',case when d.invoice_id is not null then '1130' else '2110' end,'debitSatang',greatest(gain,0),'creditSatang',greatest(-gain,0)),
      jsonb_build_object('accountCode',case when gain>0 then '4300' else '6300' end,'debitSatang',greatest(-gain,0),'creditSatang',greatest(gain,0))));
    insert into public.fx_postings(org_id,document_id,revaluation_id,kind,entry_id) values(p_org_id,d.id,result,'revaluation',e);
  end if;
  return result;
end $$;

create function public.reverse_fx_revaluation(p_org_id uuid,p_revaluation_id uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare r public.fx_revaluations;e uuid;original uuid;lines jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance workspace membership required';end if;
  perform 1 from public.organizations where id=p_org_id for no key update;
  select entry_id into e from public.fx_postings where org_id=p_org_id and revaluation_id=p_revaluation_id and kind='revaluation_reversal';
  if found then return e;end if;
  select * into r from public.fx_revaluations where org_id=p_org_id and id=p_revaluation_id;
  if not found then raise exception 'Revaluation unavailable';end if;
  if r.closing_satang=r.carrying_satang then return null;end if;
  perform private.fx_journal_date(p_org_id,r.period_end+1);
  select entry_id into original from public.fx_postings where org_id=p_org_id and revaluation_id=r.id and kind='revaluation';
  select jsonb_agg(jsonb_build_object('accountCode',account_code,'debitSatang',credit_satang,'creditSatang',debit_satang) order by line_no) into lines from public.journal_lines where org_id=p_org_id and entry_id=original;
  e:=public.post_draft_journal(p_org_id,r.period_end+1,'FX revaluation reversal '||r.period_end::text,lines);
  insert into public.fx_postings(org_id,document_id,revaluation_id,kind,entry_id) values(p_org_id,r.document_id,r.id,'revaluation_reversal',e);
  return e;
end $$;

create function private.guard_fx_audit()
returns trigger language plpgsql set search_path='' as $$
begin
  if current_user in ('authenticated','service_role') and new.action in ('fx_document_bound','fx_settlement_recorded','fx_settlement_reversed') then raise exception 'Reserved audit action requires its command';end if;
  return new;
end $$;
revoke all on function private.guard_fx_audit() from public,anon,authenticated,service_role;
create trigger guard_fx_audit before insert on public.audit_log for each row execute function private.guard_fx_audit();

-- Guards apply inside older security-definer commands as well as direct writes.
create function private.guard_fx_source()
returns trigger language plpgsql set search_path='' as $$
declare d public.fx_documents;s public.fx_settlements;
begin
  if tg_op='DELETE' and not exists(select 1 from public.organizations where id=old.org_id) then return old;end if;
  if tg_table_name='payment_allocations' then
    select * into d from public.fx_documents where org_id=new.org_id and invoice_id=new.invoice_id;
    select * into s from public.fx_settlements where org_id=new.org_id and payment_id=new.payment_id;
    if d.id is not null or s.id is not null then
      if d.id is null or s.document_id is distinct from d.id or s.carrying_satang is distinct from new.amount_satang
        or exists(select 1 from public.payment_allocations where org_id=new.org_id and payment_id=new.payment_id) then raise exception 'Use the foreign currency settlement command';end if;
    end if;
  elsif tg_table_name='payments' then
    if tg_op<>'INSERT' then
      if old.fx_settlement_id is not null or (tg_op='UPDATE' and new.fx_settlement_id is not null) then raise exception 'Foreign settlement evidence is immutable';end if;
      if tg_op='DELETE' then return old;end if;
      return new;
    end if;
    if new.fx_settlement_id is not null then
      select * into s from public.fx_settlements where org_id=new.org_id and id=new.fx_settlement_id and payment_id=new.id;
      if s.id is null or s.cash_satang is distinct from new.amount_satang then raise exception 'Use the foreign currency settlement command';end if;
    elsif exists(select 1 from public.fx_documents where org_id=new.org_id and invoice_id=new.invoice_id)
      or exists(select 1 from public.payments where org_id=new.org_id and id in(new.reversal_of,new.refund_of) and fx_settlement_id is not null)
    then raise exception 'Use the foreign currency settlement command';end if;
  elsif tg_table_name='journal_entries' then
    if exists(select 1 from public.payments where org_id=new.org_id and id=new.source_payment_id and fx_settlement_id is not null) then raise exception 'Use the foreign currency journal command';end if;
  elsif tg_table_name='vendor_bill_matches' then
    if new.kind='credit' and exists(select 1 from public.costs where org_id=new.org_id and purchase_order_id=new.purchase_order_id and fx_document_id is not null) then raise exception 'Foreign currency vendor credits are not supported';end if;
  elsif tg_table_name='costs' then
    if tg_op='INSERT' then
      if new.amount_satang<0 and exists(select 1 from public.costs where org_id=new.org_id and purchase_order_id=new.purchase_order_id and fx_document_id is not null) then raise exception 'Foreign currency vendor credits are not supported';end if;
      if current_user in ('authenticated','service_role') and (new.fx_document_id is not null or new.fx_settled_satang<>0) then raise exception 'Use the foreign currency document command';end if;
      return new;
    end if;
    select * into d from public.fx_documents where org_id=old.org_id and cost_id=old.id;
    if d.id is null and tg_op='UPDATE' and current_user in ('authenticated','service_role') and
      (new.fx_document_id is distinct from old.fx_document_id or new.fx_settled_satang is distinct from old.fx_settled_satang) then raise exception 'Use the foreign currency document command';end if;
    if d.id is not null then
      if tg_op='DELETE' then raise exception 'Foreign currency source evidence must be retained';end if;
      if (to_jsonb(new)-'paid_at'-'updated_at'-'fx_settled_satang') is distinct from (to_jsonb(old)-'paid_at'-'updated_at'-'fx_settled_satang') then raise exception 'Foreign currency source evidence must be retained';end if;
      if (new.paid_at is distinct from old.paid_at or new.fx_settled_satang is distinct from old.fx_settled_satang) and (current_user in ('authenticated','service_role') or new.fx_settled_satang is distinct from (select coalesce(sum(carrying_satang),0)::bigint from public.fx_settlements where org_id=d.org_id and document_id=d.id) or
        (new.paid_at is not null and (select coalesce(sum(amount_minor),0) from public.fx_settlements where org_id=d.org_id and document_id=d.id)<>d.amount_minor)) then raise exception 'Use the foreign currency settlement command';end if;
    end if;
  elsif tg_table_name='invoices' then
    if exists(select 1 from public.fx_documents where org_id=old.org_id and invoice_id=old.id) then
      if tg_op='DELETE' then raise exception 'Foreign currency source evidence must be retained';end if;
      if new.status::text='cancelled' or new.amount_satang is distinct from old.amount_satang then raise exception 'Foreign currency source evidence must be retained';end if;
    end if;
  elsif tg_table_name='payment_claims' then
    if exists(select 1 from public.fx_documents fx_doc where fx_doc.org_id=new.org_id and (fx_doc.invoice_id=new.invoice_id or new.requested_allocations @> jsonb_build_array(jsonb_build_object('invoice_id',fx_doc.invoice_id)))) then raise exception 'Use the foreign currency settlement command';end if;
  elsif tg_table_name='credit_notes' then
    if exists(select 1 from public.fx_documents where org_id=new.org_id and invoice_id=new.invoice_id) then raise exception 'Foreign currency credit notes are not supported; reverse settlements before correcting the source';end if;
  elsif tg_table_name='purchase_withholdings' then
    if exists(select 1 from public.fx_documents where org_id=new.org_id and cost_id=new.cost_id) then raise exception 'Foreign currency withholding is not supported';end if;
  end if;
  if tg_op='DELETE' then return old;end if;
  return new;
end $$;
create trigger guard_fx_source before insert on public.payment_allocations for each row execute function private.guard_fx_source();
create trigger guard_fx_source before insert or update or delete on public.payments for each row execute function private.guard_fx_source();
create trigger guard_fx_source before insert on public.journal_entries for each row execute function private.guard_fx_source();
create trigger guard_fx_source before insert or update or delete on public.costs for each row execute function private.guard_fx_source();
create trigger guard_fx_source before insert on public.vendor_bill_matches for each row execute function private.guard_fx_source();
create trigger guard_fx_source before update or delete on public.invoices for each row execute function private.guard_fx_source();
create trigger guard_fx_source before insert on public.payment_claims for each row execute function private.guard_fx_source();
create trigger guard_fx_source before insert on public.credit_notes for each row execute function private.guard_fx_source();
create trigger guard_fx_source before insert on public.purchase_withholdings for each row execute function private.guard_fx_source();

create or replace function private.receipt_available_satang(p_org uuid,p_payment uuid) returns bigint language sql stable security definer set search_path='' as $$
  select case when p.fx_settlement_id is not null then 0 else (p.amount_satang-coalesce((select sum(amount_satang) from public.payment_allocations where org_id=p_org and payment_id=p.id),0)
    +coalesce((select sum(amount_satang) from public.payments where org_id=p_org and refund_of=p.id and verification_state='verified'),0))::bigint end
  from public.payments p where p.org_id=p_org and p.id=p_payment and p.amount_satang>0 and p.reversal_of is null and p.verification_state='verified'
    and not exists(select 1 from public.payments r where r.org_id=p.org_id and r.reversal_of=p.id);
$$;
create or replace view public.customer_receipt_balances with(security_invoker=true) as
select p.org_id,p.id payment_id,p.client_id,p.amount_satang,p.paid_at,
  case when p.fx_settlement_id is not null then 0 else (p.amount_satang-coalesce(a.amount,0)+coalesce(refunds.amount,0))::bigint end available_satang
from public.payments p
left join lateral(select sum(amount_satang) amount from public.payment_allocations where org_id=p.org_id and payment_id=p.id) a on true
left join lateral(select sum(amount_satang) amount from public.payments where org_id=p.org_id and refund_of=p.id and verification_state='verified') refunds on true
where p.verification_state='verified' and p.amount_satang>0 and p.reversal_of is null and not exists(select 1 from public.payments r where r.org_id=p.org_id and r.reversal_of=p.id);
create or replace view public.client_balances with(security_invoker=true) as
select c.org_id,c.id client_id,coalesce(i.invoiced,0)::bigint invoiced_satang,coalesce(i.paid,0)::bigint paid_satang,coalesce(i.outstanding,0)::bigint outstanding_satang,
  (coalesce(cash.amount,0)-coalesce(i.paid,0))::bigint credit_satang
from public.clients c
left join lateral(select sum(collectible_satang) invoiced,sum(paid_satang) paid,sum(outstanding_satang) outstanding from public.invoice_balances where org_id=c.org_id and client_id=c.id and status not in ('draft','cancelled')) i on true
left join lateral(select sum(case when p.fx_settlement_id is null then p.amount_satang else coalesce((select sum(a.amount_satang) from public.payment_allocations a where a.org_id=p.org_id and a.payment_id=p.id),0) end) amount from public.payments p where p.org_id=c.org_id and p.client_id=c.id and p.verification_state='verified') cash on true;

do $$ declare sig regprocedure;begin
  for sig in select p.oid::regprocedure from pg_catalog.pg_proc p join pg_catalog.pg_namespace n on n.oid=p.pronamespace
    where (n.nspname='public' and p.proname in ('bind_fx_document','record_fx_settlement','reverse_fx_settlement','post_fx_document','post_fx_settlement','revalue_fx_document','reverse_fx_revaluation'))
       or (n.nspname='private' and p.proname in ('fx_convert','fx_journal_date','fx_accounts','guard_fx_source')) loop
    execute format('revoke all on function %s from public,anon,authenticated,service_role',sig);
    if sig::text not like 'private.%' then execute format('grant execute on function %s to authenticated',sig);end if;
  end loop;
end $$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,case when a.attname in ('created_by','reference','request') then 'personal' else 'internal' end,'unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and (c.relname in ('fx_documents','fx_settlements','fx_revaluations','fx_postings') or (c.relname='payments' and a.attname='fx_settlement_id') or (c.relname='costs' and a.attname in ('fx_document_id','fx_settled_satang'))) on conflict do nothing;

-- This migration now runs after 20261122150000_workspace_sso_policy, whose one-time
-- loop gave every existing workspace table this restrictive policy.
do $$ declare t text; begin
  foreach t in array array['fx_documents','fx_settlements','fx_revaluations','fx_postings'] loop
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
  end loop;
end $$;
