-- Pending claims on the finance overview are submitted expense claims awaiting approval, not payment_claims.
-- Invoker evaluation keeps expense_claims_read (owner/admin see all, managers see direct reports, staff see their own)
-- and branch visibility in sync with /expenses.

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
    select count(*) as count,coalesce(sum(claim_totals.total_satang),0) as total
    from (
      select (
        select coalesce(sum(l.amount_satang),0)
        from public.expense_lines l
        where l.org_id=c.org_id and l.claim_id=c.id
      ) as total_satang
      from public.expense_claims c
      where c.org_id=p_org_id and c.status='submitted' and c.archived_at is null
    ) claim_totals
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
