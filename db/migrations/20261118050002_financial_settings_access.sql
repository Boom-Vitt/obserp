-- Shared workspace metadata must not expose the manual finance inputs (#352).
-- Explicit column grants also keep future settings fields closed until reviewed.
revoke select,insert,update on public.org_settings from public,anon,authenticated;
revoke select(cash_balance_satang,monthly_burn_satang),insert(cash_balance_satang,monthly_burn_satang),update(cash_balance_satang,monthly_burn_satang) on public.org_settings from public,anon,authenticated;
grant select(
  id,org_id,created_at,updated_at,legal_name,business_address,tax_id,tax_status,
  vat_rate_bps,prices_include_vat,branch_label,vat_registered,allow_negative_stock,
  lock_date,wht_rate_bps,require_different_payment_reviewer,bill_variance_tolerance_bps,
  over_receipt_tolerance_percent,purchase_approval_threshold_satang,scheduled_replenishment_enabled,
  tax_invoice_template,public_document_refs_enabled,close_chain_head,close_chain_seq,
  business_type,bill_price_tolerance_bps
) on public.org_settings to authenticated;
-- Preserve the existing command-only lock, seller, reviewer, business-type and close-chain fields.
grant insert(
  org_id,public_document_refs_enabled,allow_negative_stock,bill_variance_tolerance_bps,
  over_receipt_tolerance_percent,purchase_approval_threshold_satang,scheduled_replenishment_enabled,
  bill_price_tolerance_bps
), update(
  org_id,public_document_refs_enabled,allow_negative_stock,bill_variance_tolerance_bps,
  over_receipt_tolerance_percent,purchase_approval_threshold_satang,scheduled_replenishment_enabled,
  bill_price_tolerance_bps
) on public.org_settings to authenticated;

create or replace function public.read_financial_settings(p_org_id uuid)
returns table(cash_balance_satang bigint,monthly_burn_satang bigint)
language plpgsql stable security definer set search_path='' as $$
begin
  if p_org_id is null then raise exception 'Workspace is required' using errcode='22023'; end if;
  -- SET ROLE is an actual database privilege; a JWT's role text grants nothing.
  if not (
    pg_catalog.current_setting('role',true)='service_role'
    or (session_user='service_role' and pg_catalog.current_setting('role',true)='none')
    or (session_user in ('postgres','boombignose') and pg_catalog.current_setting('role',true) in ('none','postgres','boombignose'))
    or private.has_any_module(p_org_id,array['finance'])
  ) then
    raise exception 'Finance access required' using errcode='42501';
  end if;
  return query select s.cash_balance_satang,s.monthly_burn_satang
    from public.org_settings s where s.org_id=p_org_id;
end;
$$;
revoke all on function public.read_financial_settings(uuid) from public,anon,service_role;
grant execute on function public.read_financial_settings(uuid) to authenticated,service_role;

-- ON CONFLICT's excluded money columns require SELECT, so the former direct
-- upsert cannot remain after the column revoke. Keep settings and name atomic.
create or replace function public.update_financial_settings(p_org_id uuid,p_org_name text,
  p_cash_balance_satang bigint,p_monthly_burn_satang bigint default null)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) or not private.has_any_module(p_org_id,array['finance']) then
    raise exception 'Only an owner or admin with finance access can update settings' using errcode='42501';
  end if;
  if p_org_name is null or length(btrim(p_org_name))=0
    or p_cash_balance_satang is null or p_cash_balance_satang not between 0 and 9007199254740991
    or (p_monthly_burn_satang is not null and p_monthly_burn_satang not between 0 and 9007199254740991) then
    raise exception 'Invalid financial settings' using errcode='22023';
  end if;
  insert into public.org_settings(org_id,cash_balance_satang,monthly_burn_satang)
    values(p_org_id,p_cash_balance_satang,p_monthly_burn_satang)
    on conflict(org_id) do update set cash_balance_satang=excluded.cash_balance_satang,
      monthly_burn_satang=excluded.monthly_burn_satang;
  update public.organizations set name=p_org_name where id=p_org_id;
end;
$$;
revoke all on function public.update_financial_settings(uuid,text,bigint,bigint) from public,anon,service_role;
grant execute on function public.update_financial_settings(uuid,text,bigint,bigint) to authenticated;

-- Keep one stable invoker statement and its full existing evidence/grant contract.
create or replace function public.assistant_finance_snapshot(
  p_org_id uuid,
  p_as_of timestamptz default statement_timestamp()
) returns jsonb
language sql stable security invoker set search_path = '' as $$
  with issued as materialized (
    select i.total_satang,i.amount_satang,b.outstanding_satang
    from public.invoices i join public.invoice_balances b on b.org_id=i.org_id and b.invoice_id=i.id
    where i.org_id=p_org_id and i.status::text not in ('draft','cancelled')
  ), settings as (
    select cash_balance_satang,monthly_burn_satang from public.read_financial_settings(p_org_id)
  ), cost_totals as (
    select coalesce(sum(amount_satang),0) as total,
      coalesce(sum(amount_satang) filter(where category::text<>'inventory'
        and incurred_on>=date_trunc('month',p_as_of at time zone 'Asia/Bangkok')::date
        and incurred_on<(date_trunc('month',p_as_of at time zone 'Asia/Bangkok')+interval '1 month')::date),0) as monthly
    from public.costs where org_id=p_org_id
  ), open_quotes as (
    select count(*) as count,coalesce(sum(total_satang),0) as total from public.quotes
    where org_id=p_org_id and status::text in ('draft','sent','accepted')
  ), pending_claims as (
    select count(*) as count,coalesce(sum(amount_satang),0) as total from public.payment_claims
    where org_id=p_org_id and status::text='pending'
  )
  select jsonb_build_object(
    'cash_balance_known',(select cash_balance_satang is not null from settings) is true,
    'cash_balance_satang',(select cash_balance_satang::text from settings),
    'monthly_burn_satang',coalesce((select monthly_burn_satang from settings),(select monthly from cost_totals))::text,
    'invoiced_total_satang',((select coalesce(sum(coalesce(total_satang,amount_satang)),0) from issued)
      -(select coalesce(sum(total_satang),0) from public.credit_note_revenue where org_id=p_org_id))::text,
    'verified_paid_satang',(select coalesce(sum(amount_satang),0)::text from public.payments where org_id=p_org_id and verification_state='verified'),
    'unpaid_satang',(select coalesce(sum(outstanding_satang),0)::text from issued),
    'unpaid_invoice_count',(select count(*) filter(where outstanding_satang>0)::text from issued),
    'costs_total_satang',(select total::text from cost_totals),
    'mrr_satang',(select div(coalesce(sum(amount_satang::numeric*case interval::text
      when 'weekly' then 52 when 'monthly' then 12 when 'quarterly' then 4 when 'yearly' then 1 else 0 end),0)+6,12)::text
      from public.subscriptions where org_id=p_org_id and status::text='active' and amount_satang>0),
    'open_quotes_count',(select count::text from open_quotes),
    'open_quotes_satang',(select total::text from open_quotes),
    'pipeline_satang',(select coalesce(sum(value_satang),0)::text from public.deals where org_id=p_org_id and stage::text not in ('won','lost')),
    'pending_claims_count',(select count::text from pending_claims),
    'pending_claims_satang',(select total::text from pending_claims)
  ) where exists(select 1 from public.organizations where id=p_org_id
    and (current_user='service_role' or (select auth.uid()) is not null));
$$;

revoke all on function public.assistant_finance_snapshot(uuid,timestamptz) from public,anon;
grant execute on function public.assistant_finance_snapshot(uuid,timestamptz) to authenticated,service_role;
notify pgrst,'reload schema';
