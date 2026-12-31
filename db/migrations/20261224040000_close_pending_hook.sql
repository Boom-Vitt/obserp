-- Wires the close hook of 20261224020000 (private.close_pending_documents looks for
-- private.unposted_document_count) to the documents-not-yet-posted list of 20261224010003.
-- The list moves into private.pending_posting_rows(org, from, to) with no role check, so the
-- close command counts it for whoever approves; public.pending_postings keeps its signature,
-- its finance-role check and its rows. Depreciation is listed per month of the range, dated on
-- that month's last day (the same date the one-month list used).
-- Not signed statutory books, not a ภ.พ.30 or e-Tax filing.

create function private.pending_posting_rows(p_org_id uuid, p_from date, p_to date)
returns table(doc_type text, doc_id uuid, doc_number text, doc_date date, amount_satang bigint, action text, href text)
language sql stable security definer set search_path = '' as $$
  with active as (
    select d.doc_type, d.doc_id from public.document_postings d where d.org_id = p_org_id and d.reversal_entry_id is null
  )
  select q.doc_type, q.doc_id, q.doc_number, q.doc_date, q.amount_satang, q.action, q.href from (
    select case when i.quote_invoice_kind = 'deposit' then 'deposit' else 'sales_invoice' end as doc_type,
      i.id as doc_id, i.number as doc_number, i.issue_date as doc_date, i.total_satang::bigint as amount_satang, 'post' as action,
      '/finance/invoices/' || i.id as href
    from public.invoices i
    where i.org_id = p_org_id and i.issued_snapshot_id is not null and i.status::text not in ('draft', 'cancelled')
      and i.issue_date between p_from and p_to
      and not exists (select 1 from public.journal_entries j where j.org_id = p_org_id and j.source_invoice_id = i.id)
    union all
    select 'credit_note', cn.id, cn.number, cn.issue_date, cn.amount_satang::bigint, 'post', '/finance/credit-notes/' || cn.id
    from public.credit_notes cn
    where cn.org_id = p_org_id and cn.issue_date between p_from and p_to
      and not exists (select 1 from public.journal_entries j where j.org_id = p_org_id and j.source_credit_note_id = cn.id)
    union all
    select 'receipt', p.id, coalesce(nullif(btrim(p.verification_reference), ''), left(p.id::text, 8)), (p.paid_at at time zone 'Asia/Bangkok')::date,
      p.amount_satang::bigint, 'post', case when p.invoice_id is null then '/finance/receipts' else '/finance/invoices/' || p.invoice_id end
    from public.payments p
    where p.org_id = p_org_id and p.verification_state = 'verified' and p.reversal_of is null and p.refund_of is null
      and p.fx_settlement_id is null and p.amount_satang > 0
      and (p.paid_at at time zone 'Asia/Bangkok')::date between p_from and p_to
      and not exists (select 1 from public.journal_entries j where j.org_id = p_org_id and j.source_payment_id = p.id)
    union all
    select 'vendor_bill', c.id, coalesce(c.bill_number, c.vendor, 'Cost'), coalesce(c.bill_date, c.incurred_on), c.amount_satang::bigint, 'post', '/finance?tab=costs'
    from public.costs c
    where c.org_id = p_org_id and c.expense_claim_id is null and c.fx_document_id is null
      and c.purchase_cost_kind is distinct from 'return_adjustment' and c.amount_satang <> 0
      and coalesce(c.bill_date, c.incurred_on) between p_from and p_to
      and not exists (select 1 from active a where a.doc_type = 'vendor_bill' and a.doc_id = c.id)
    union all
    select 'vendor_payment', r.id, r.run_no, r.paid_on, r.gross_satang::bigint, 'post', '/purchases/payment-runs/' || r.id
    from public.vendor_payment_runs r
    where r.org_id = p_org_id and r.paid_on between p_from and p_to
      and not exists (select 1 from active a where a.doc_type = 'vendor_payment' and a.doc_id = r.id)
    union all
    select 'expense_claim', e.id, e.number, (e.decided_at at time zone 'Asia/Bangkok')::date,
      (select coalesce(sum(l.amount_satang), 0) from public.expense_lines l where l.org_id = p_org_id and l.claim_id = e.id)::bigint,
      case when e.status::text in ('approved', 'paid') then 'post' else 'reverse' end, '/expenses/' || e.id
    from public.expense_claims e
    where e.org_id = p_org_id and e.decided_at is not null
      and (e.decided_at at time zone 'Asia/Bangkok')::date between p_from and p_to
      and ((e.status::text in ('approved', 'paid') and not exists (select 1 from active a where a.doc_type = 'expense_claim' and a.doc_id = e.id))
        or (e.status::text not in ('approved', 'paid') and exists (select 1 from active a where a.doc_type = 'expense_claim' and a.doc_id = e.id)))
    union all
    select 'payroll', pr.id, 'Payroll ' || to_char(pr.period_month, 'YYYY-MM'), pr.pay_date,
      (select coalesce(sum(ps.gross_satang + ps.employer_satang), 0) from public.payroll_payslips ps where ps.org_id = p_org_id and ps.run_id = pr.id)::bigint,
      'post', '/payroll/runs/' || pr.id
    from public.payroll_runs pr
    where pr.org_id = p_org_id and pr.status = 'approved' and pr.pay_date between p_from and p_to
    union all
    select 'depreciation', fa.id, fa.code, (s.period + interval '1 month - 1 day')::date, s.depreciation_satang, 'post', '/finance/assets'
    from public.fixed_assets fa
    cross join lateral private.asset_schedule(fa.cost_satang, fa.salvage_satang, fa.useful_life_months, fa.method, fa.acquired_on) s
    where fa.org_id = p_org_id and s.period between p_from and p_to and s.depreciation_satang > 0
      and (fa.disposed_on is null or fa.disposed_on >= (s.period + interval '1 month')::date)
      and not exists (select 1 from public.fixed_asset_postings fp where fp.org_id = p_org_id and fp.asset_id = fa.id and fp.kind = 'depreciation' and fp.period = s.period)
  ) q
$$;

create or replace function public.pending_postings(p_org_id uuid, p_month text)
returns table(doc_type text, doc_id uuid, doc_number text, doc_date date, amount_satang bigint, action text, href text)
language plpgsql stable security definer set search_path = '' as $$
declare m_start date;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can review postings'; end if;
  if p_month is null or p_month !~ '^[0-9]{4}-(0[1-9]|1[0-2])$' then raise exception 'Enter a month as YYYY-MM.'; end if;
  m_start := (p_month || '-01')::date;
  return query select r.* from private.pending_posting_rows(p_org_id, m_start, (m_start + interval '1 month - 1 day')::date) r
    order by r.doc_date, r.doc_type, r.doc_number, r.doc_id;
end;
$$;

create function private.unposted_document_count(p_org_id uuid, p_from date, p_to date)
returns integer
language sql stable security definer set search_path = '' as $$
  select count(*)::integer from private.pending_posting_rows(p_org_id, p_from, p_to);
$$;

revoke all on function private.pending_posting_rows(uuid, date, date), private.unposted_document_count(uuid, date, date) from public, anon, authenticated, service_role;
