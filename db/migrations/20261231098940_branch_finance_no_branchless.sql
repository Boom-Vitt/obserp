-- Item 251 (roles 184, chain C), review fix. Owner rule 2026-12-10: a finance user tied to a branch sees only that
-- branch; whole-organisation figures are only for group-level finance roles. 20261231098930 let every finance reader
-- see rows without a branch, so accountants and grp_exec, bound or not, read organisation-wide rows. A row now passes
-- on its own branch, or, when it has none, on the document it follows (an invoice its operating site; a payment,
-- credit note or claim its invoice; a ledger entry the invoice, payment, credit note or allocation it posts). Anything
-- else is organisation-wide (key "org"), so only an organisation-wide reader sees it. Owner 2026-12-11: grp_cfo, owner
-- and admin see the whole organisation read-only, so a binding (which narrows their writes and approvals) no longer
-- narrows these reads or the cash balance; 20261231098930 cut a bound owner to its branch.
-- cmd/obserpd roles184_branch_finance_pg_test.go pins it.

-- From 20261231098930; adds the last arm: an owner, admin or grp_cfo reads the whole organisation, bound or not. For
-- them the keys are wider than catalog_site_allows, which keeps main's per operating site rule for catalog rows.
create or replace function private.site_scope_keys(p_module text,p_action text) returns text[]
language sql stable security definer set search_path='' as $$
  with o as (
    select u.org_id,private.effective_operating_site(u.org_id) eff,
      array_agg(c) filter(where c is not null) codes
    from public.user_roles u
    left join public.staff_role_bindings b using(org_id,user_id,role_key)
    left join lateral unnest(b.site_codes) c on true
    where u.user_id=(select auth.uid())
    group by u.org_id)
  select coalesce(array_agg(k.key),'{}') from o cross join lateral (
    select o.org_id::text||':'||o.eff as key
      where o.eff is not null and private.erp_scope_allows(o.org_id,array[p_module],p_action,array[o.eff],'{}')
    union
    select o.org_id::text where o.eff is null
      and private.erp_scope_allows(o.org_id,array[p_module],p_action,array[''],'{}')
    union
    select o.org_id::text||':'||c from unnest(o.codes) c where o.eff is null
      and private.erp_scope_allows(o.org_id,array[p_module],p_action,array[c],'{}')
    union
    select o.org_id::text where p_action='access' and private.is_org_member(o.org_id) and exists (
      select from public.user_roles u
      left join public.staff_role_bindings b using(org_id,user_id,role_key)
      join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
      join public.role_permissions v on v.role_key=u.role_key and v.permission_key=p_module||':access'
      where u.org_id=o.org_id and u.user_id=(select auth.uid()) and u.role_key in ('owner','admin','grp_cfo')
        and (b.role_key is null or b.active))) k
$$;
revoke all on function private.site_scope_keys(text,text) from public,anon;
grant execute on function private.site_scope_keys(text,text) to authenticated,service_role;

drop policy branch_read on public.invoices;
create policy branch_read on public.invoices as restrictive for select to authenticated
  using(array[org_id::text,org_id::text||':'||coalesce(branch_code,operating_site_code)]&&(select private.site_scope_keys('finance','access')));
drop policy branch_read on public.costs;
create policy branch_read on public.costs as restrictive for select to authenticated
  using(array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access')));
drop policy branch_read on public.subscriptions;
create policy branch_read on public.subscriptions as restrictive for select to authenticated
  using(array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access')));
drop policy branch_read on public.purchase_orders;
create policy branch_read on public.purchase_orders as restrictive for select to authenticated
  using(array[org_id::text,org_id::text||':'||branch_code]&&(select private.site_scope_keys('purchases','access')));
drop policy branch_read on public.credit_notes;
create policy branch_read on public.credit_notes as restrictive for select to authenticated
  using(array[org_id::text,org_id::text||':'||branch_code]&&(select private.site_scope_keys('finance','access'))
    or branch_code is null and exists(select from public.invoices i where i.org_id=credit_notes.org_id and i.id=credit_notes.invoice_id));
drop policy branch_read on public.payments;
create policy branch_read on public.payments as restrictive for select to authenticated
  using((array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access'))
      or home_branch is null and invoice_id is not null)
    and (invoice_id is null or exists(select from public.invoices i where i.org_id=payments.org_id and i.id=payments.invoice_id)));
drop policy branch_read on public.journal_entries;
create policy branch_read on public.journal_entries as restrictive for select to authenticated
  using((array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access'))
      or home_branch is null and num_nonnulls(source_invoice_id,source_payment_id,source_credit_note_id,source_allocation_id)>0)
    and (source_invoice_id is null or exists(select from public.invoices i where i.org_id=journal_entries.org_id and i.id=journal_entries.source_invoice_id))
    and (source_payment_id is null or exists(select from public.payments p where p.org_id=journal_entries.org_id and p.id=journal_entries.source_payment_id))
    and (source_credit_note_id is null or exists(select from public.credit_notes c where c.org_id=journal_entries.org_id and c.id=journal_entries.source_credit_note_id))
    and (source_allocation_id is null or exists(select from public.payment_allocations a where a.org_id=journal_entries.org_id and a.id=journal_entries.source_allocation_id)));
-- An advance claim has no invoice, so it is organisation-wide.
drop policy branch_read on public.payment_claims;
create policy branch_read on public.payment_claims as restrictive for select to authenticated
  using(invoice_id is null and array[org_id::text]&&(select private.site_scope_keys('finance','access'))
    or exists(select from public.invoices i where i.org_id=payment_claims.org_id and i.id=payment_claims.invoice_id));

-- From 20261231098930; only the organisation-wide test changes, to the organisation key above, so a bound owner,
-- admin or grp_cfo reads the cash balance too (the assistant snapshot reads it here).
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
    from public.org_settings s where s.org_id=p_org_id
      and ((select auth.uid()) is null or p_org_id::text=any(private.site_scope_keys('finance','access')));
end;
$$;
revoke all on function public.read_financial_settings(uuid) from public,anon,service_role;
grant execute on function public.read_financial_settings(uuid) to authenticated,service_role;

-- From 20261231098930; only open_quotes changes: a quote without a branch is organisation-wide.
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
      and ((select auth.uid()) is null
        or array[org_id::text,org_id::text||':'||branch_code]&&(select private.site_scope_keys('finance','access')))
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
