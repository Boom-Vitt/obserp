-- Item 251 (roles 184, chain C). Owner decision 2026-12-10: a finance user tied to a branch sees only that branch;
-- whole-organisation figures are only for group-level finance roles. So an unbound grp_cfo now reads the whole
-- organisation like an unbound owner or admin, for reads only ('access'); its approvals and amounts keep the binding
-- rules. Finance rows that carry a branch follow the catalog_site_allows rule, as invoices already did for their
-- operating site: an unbound accountant sees only rows without a branch, a bound one also sees its branches.
-- Rows of an invoice (items, snapshots, payments, claims, deliveries) follow their invoice; the cash balance and
-- the assistant snapshot follow the same rule. Ledger entries follow their branch and the invoice, payment, credit
-- note or allocation they post; their lines follow the entry. Policies read the caller's site keys once per
-- statement (private.site_scope_keys), not per row.
-- erpwire authorizeBinding and erpcore roleGrantsSQL mirror the grp_cfo rule; cmd/obserpd
-- roles184_branch_finance_pg_test.go and supabase/tests/erp_scope_owner_org_wide.sql pin it.

-- From 20261231020200; only the org_wide lateral changes.
create or replace function private.erp_scope_allows(p_org uuid, p_modules text[], p_action text, p_sites text[],
  p_departments text[], p_amount bigint default null) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and exists (
    select from public.user_roles u
    left join public.staff_role_bindings b using(org_id,user_id,role_key)
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
    cross join lateral (select b.role_key is null
      and (u.role_key in ('owner','admin') or (u.role_key='grp_cfo' and p_action='access')) as org_wide) w
    where u.org_id=p_org and u.user_id=(select auth.uid()) and (b.role_key is null or b.active)
      and (cardinality(p_modules)=0 or exists (
        select from unnest(p_modules) m
        join public.role_permissions v on v.role_key=u.role_key and v.permission_key=m||':access'
        join public.role_permissions g on g.role_key=u.role_key and g.permission_key=m||':'||p_action))
      and (cardinality(p_sites)=0 or w.org_wide or b.site_codes && p_sites)
      and (cardinality(p_departments)=0 or w.org_wide or b.department_codes && p_departments)
      and (p_amount is null or (w.org_wide and u.role_key='owner' and p_amount>=0) or (b.active and p_amount between 0 and b.approval_limit_satang)))
$$;

-- The caller's readable sites, once per statement: catalog_site_allows per row cost ~0.7 ms a row (14 s for 20k
-- invoices). Same answer for each organisation: its effective operating site when one is chosen, else every site
-- for an organisation-wide grant (key "org") or each bound site that passes (key "org:site"). '' is no site code,
-- so, as in read_financial_settings, only an organisation-wide grant passes it.
create function private.site_scope_keys(p_module text,p_action text) returns text[]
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
      and private.erp_scope_allows(o.org_id,array[p_module],p_action,array[c],'{}')) k
$$;
revoke all on function private.site_scope_keys(text,text) from public,anon;
grant execute on function private.site_scope_keys(text,text) to authenticated,service_role;

-- Each table already has a restrictive guard on the same module, so these only add the branch.
create policy branch_read on public.invoices as restrictive for select to authenticated
  using(branch_code is null or array[org_id::text,org_id::text||':'||branch_code]&&(select private.site_scope_keys('finance','access')));
create policy branch_read on public.costs as restrictive for select to authenticated
  using(home_branch is null or array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access')));
-- A payment's own branch comes from the viewed branch, which native clients never send, so it also follows its invoice.
create policy branch_read on public.payments as restrictive for select to authenticated
  using((home_branch is null or array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access')))
    and (invoice_id is null or exists(select from public.invoices i where i.org_id=payments.org_id and i.id=payments.invoice_id)));
create policy branch_read on public.credit_notes as restrictive for select to authenticated
  using(branch_code is null or array[org_id::text,org_id::text||':'||branch_code]&&(select private.site_scope_keys('finance','access')));
create policy branch_read on public.subscriptions as restrictive for select to authenticated
  using(home_branch is null or array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access')));
create policy branch_read on public.purchase_orders as restrictive for select to authenticated
  using(branch_code is null or array[org_id::text,org_id::text||':'||branch_code]&&(select private.site_scope_keys('purchases','access')));
-- The ledger follows its own branch and the document it posts (posting writes no branch); entries without a source
-- document (purchases, payroll, stock, closing, manual) stay as before.
create policy branch_read on public.journal_entries as restrictive for select to authenticated
  using((home_branch is null or array[org_id::text,org_id::text||':'||home_branch]&&(select private.site_scope_keys('finance','access')))
    and (source_invoice_id is null or exists(select from public.invoices i where i.org_id=journal_entries.org_id and i.id=journal_entries.source_invoice_id))
    and (source_payment_id is null or exists(select from public.payments p where p.org_id=journal_entries.org_id and p.id=journal_entries.source_payment_id))
    and (source_credit_note_id is null or exists(select from public.credit_notes c where c.org_id=journal_entries.org_id and c.id=journal_entries.source_credit_note_id))
    and (source_allocation_id is null or exists(select from public.payment_allocations a where a.org_id=journal_entries.org_id and a.id=journal_entries.source_allocation_id)));
create policy branch_read on public.journal_lines as restrictive for select to authenticated
  using(exists(select from public.journal_entries e where e.org_id=journal_lines.org_id and e.id=journal_lines.entry_id));
-- Rows of an invoice carry no branch of their own, so they follow their invoice: the subquery reads invoices under
-- their own policies. Rows without an invoice (an advance payment claim) stay as before.
do $$ declare t text; begin
  foreach t in array array['payment_claims','invoice_items','invoice_snapshots','invoice_tax_replacements',
    'invoice_issue_requests','invoice_line_stock','payment_allocations','etax_email_deliveries','payment_reminder_deliveries'] loop
    execute format('create policy branch_read on public.%I as restrictive for select to authenticated
      using(invoice_id is null or exists(select from public.invoices i where i.org_id=%I.org_id and i.id=%I.invoice_id))',t,t,t);
  end loop;
end $$;
create policy branch_read on public.credit_note_lines as restrictive for select to authenticated
  using(exists(select from public.credit_notes c where c.org_id=credit_note_lines.org_id and c.id=credit_note_lines.credit_note_id));

-- From 20261118050002; the cash balance is a whole-organisation figure, so a member without an organisation-wide
-- finance grant now gets no row instead of the balance.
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
      and ((select auth.uid()) is null
        -- '' is no branch code, so only an organisation-wide grant passes.
        or private.erp_scope_allows(p_org_id,array['finance'],'access',array[''],'{}'));
end;
$$;
revoke all on function public.read_financial_settings(uuid) from public,anon,service_role;
grant execute on function public.read_financial_settings(uuid) to authenticated,service_role;

-- From 20261118050002; quotes are a sales table, so only the finance snapshot narrows them to the finance branches.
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
      and (branch_code is null or (select auth.uid()) is null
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
